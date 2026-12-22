package api

// 远程 MCP 上传新模式（transferMode="put_grant"）。
//
// 设计要点（ROOT-CAUSE-AND-FIX-PLAN.md §2.2 / §2.10）：
//   - OAuth 只用于控制面（创建会话、查状态、签发 PUT 授权、完成、消费）。
//   - 字节写入使用同源限用途 PUT 授权（X-Yaji-Transfer-Token），不是 OAuth token。
//   - 字节入口在通用认证/操作/幂等中间件之外，先做来源粗限流与传输安全判定，
//     验票和声明大小通过后才读完整 body。
//   - 新模式默认关闭；关闭时创建/签发/字节/完成/消费全部拒绝，但读状态与回执保留。
//   - 旧 Web/旧 Agent 传输模式行为不变；两条路由不共享凭据选择。

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"yaji/internal/auth"
	"yaji/internal/db"
	"yaji/internal/httpx"
	"yaji/internal/ids"
	"yaji/internal/model"
	"yaji/internal/policy"
	"yaji/internal/storage"
	"yaji/internal/uploadgc"
)

const (
	transferModeLegacy   = "legacy"
	transferModePutGrant = "put_grant"

	ingressTargetSingle = "single"
	ingressTargetPart   = "part"

	// ingressTokenHeader 是新字节入口唯一接受的授权头。
	ingressTokenHeader = "X-Yaji-Transfer-Token"
)

func (s *Server) putGrantEnabled() bool {
	return s.Cfg != nil && s.Cfg.UploadPutGrantEnabled
}

// recheckUploadControlTx 在短事务内重验控制面的当前授权事实（账号/签发 token/
// 授权族/资源/功能开关），保证与换发、撤销、停用、关功能有确定先后。
// 调用方必须处于事务上下文（s.Store 绑定 tx）。
func (s *Server) recheckUploadControlTx(ctx context.Context, upload *model.Upload, actor *auth.Actor) error {
	if upload == nil || actor == nil {
		return httpx.Err(http.StatusUnauthorized, "unauthorized", "缺少控制面身份")
	}
	if !s.putGrantEnabled() {
		return httpx.Err(http.StatusConflict, "put_grant_disabled", "实例已关闭新上传模式")
	}
	var (
		status    string
		revokedAt *time.Time
		expiresAt time.Time
		familyID  string
		resource  *string
	)
	if err := s.Store.QueryRow(ctx, `select u.status, t.revoked_at, t.expires_at, t.family_id, t.resource
		from oauth_tokens t join users u on u.id=t.user_id
		where t.id=$1 and t.user_id=$2 and t.kind='access'`,
		actor.AccessTokenID, upload.OwnerID).Scan(&status, &revokedAt, &expiresAt, &familyID, &resource); err != nil {
		return httpx.Err(http.StatusNotFound, "not_found", "对象不存在")
	}
	if status != "active" || revokedAt != nil || time.Now().UTC().After(expiresAt) {
		return httpx.Err(http.StatusNotFound, "not_found", "对象不存在")
	}
	if upload.FamilyID == nil || *upload.FamilyID != familyID || upload.Resource == nil || resource == nil {
		return httpx.Err(http.StatusNotFound, "not_found", "对象不存在")
	}
	if strings.TrimRight(strings.TrimSpace(*upload.Resource), "/") != strings.TrimRight(strings.TrimSpace(*resource), "/") {
		return httpx.Err(http.StatusNotFound, "not_found", "对象不存在")
	}
	return nil
}

func transferModeOf(u *model.Upload) string {
	if u == nil || u.TransferMode == nil {
		return transferModeLegacy
	}
	if *u.TransferMode == transferModePutGrant {
		return transferModePutGrant
	}
	return transferModeLegacy
}

// ---------- 入口准入 ----------

// ingressAdmissionMiddleware 是字节入口的专用准入：只接受 PUT、只接受可信
// HTTPS 或隔离 loopback、先做来源粗限流，绝不在此读取 body 或写业务记录。
func (s *Server) ingressAdmissionMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		httpx.SetCache(w, string(policy.CachePrivateNoStore), policy.VaryIdentity)
		if r.Method != http.MethodPut {
			w.Header().Set("Allow", "PUT")
			httpx.WriteError(w, r, httpx.Err(http.StatusMethodNotAllowed, "method_not_allowed", "字节入口只接受 PUT"))
			return
		}
		if !s.ingressTransportSecure(r) {
			httpx.WriteError(w, r, httpx.Err(http.StatusForbidden, "insecure_transport",
				"新上传字节入口只接受受信 HTTPS；直连调试口或明文入口不可用"))
			return
		}
		if s.Cfg != nil && s.Cfg.RateLimitEnabled && s.limiters.upload != nil && s.limiters.upload.Enabled() {
			if ok, retryAfter := s.limiters.upload.Allow("ingress-ip:" + s.realClientIP(r)); !ok {
				httpx.WriteRateLimited(w, r, retryAfter)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// ingressTransportSecure 判定本请求是否来自可信 HTTPS 终止点：
//   - 进程自身 TLS；
//   - 隔离 loopback 明文（仅本地验收）；
//   - 受信代理且 X-Forwarded-Proto=https（不信任客户端自报的其它转发头）。
func (s *Server) ingressTransportSecure(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	if ip == nil {
		return false
	}
	if ip.IsLoopback() {
		return true
	}
	if s.Cfg != nil && s.Cfg.IsTrustedProxy(ip) {
		return strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https")
	}
	return false
}

// ---------- ingress 处理 ----------

type ingressTarget struct {
	target string
	partNo int64
}

func (s *Server) handleIngressPutUpload(w http.ResponseWriter, r *http.Request) {
	upload, grant, aerr := s.authorizeIngressGrant(r, r.PathValue("uploadId"), ingressTarget{target: ingressTargetSingle})
	if aerr != nil {
		httpx.WriteError(w, r, aerr)
		return
	}
	if upload.Mode != uploadModeSingle {
		httpx.WriteError(w, r, httpx.Err(http.StatusBadRequest, "invalid", "该上传不是整包模式，请使用分片入口"))
		return
	}
	s.receiveIngressSlot(w, r, upload, grant, ingressTarget{target: ingressTargetSingle}, upload.ExpectedSize, upload.ExpectedSHA256)
}

func (s *Server) handleIngressPutPart(w http.ResponseWriter, r *http.Request) {
	partNo, perr := strconv.ParseInt(r.PathValue("partNo"), 10, 64)
	if perr != nil || partNo < 1 {
		httpx.WriteError(w, r, httpx.Err(http.StatusBadRequest, "invalid", "分片序号无效"))
		return
	}
	upload, grant, aerr := s.authorizeIngressGrant(r, r.PathValue("uploadId"), ingressTarget{target: ingressTargetPart, partNo: partNo})
	if aerr != nil {
		httpx.WriteError(w, r, aerr)
		return
	}
	if upload.Mode != uploadModeMultipart {
		httpx.WriteError(w, r, httpx.Err(http.StatusBadRequest, "invalid", "该上传不是分片模式"))
		return
	}
	expectedSize, ok := expectedPartSize(upload, partNo)
	if !ok || expectedSize <= 0 {
		httpx.WriteError(w, r, httpx.ErrDetails(http.StatusBadRequest, "upload_part_mismatch", "分片序号超出会话布局",
			map[string]any{"partNo": partNo, "partCount": partCountValue(upload)}))
		return
	}
	s.receiveIngressSlot(w, r, upload, grant, ingressTarget{target: ingressTargetPart, partNo: partNo}, expectedSize, grant.ExpectedSHA256)
}

// authorizeIngressGrant 在读取 body 前完成专用准入：
// 凭据哈希、目标、有效期、会话状态、账号活跃、OAuth token/授权族与资源绑定。
// 任何失败都不得读完整 body、访问 RustFS 或写业务记录。
func (s *Server) authorizeIngressGrant(r *http.Request, uploadID string, want ingressTarget) (*model.Upload, *model.UploadGrant, *httpx.APIError) {
	if !s.putGrantEnabled() {
		return nil, nil, httpx.Err(http.StatusConflict, "put_grant_disabled", "实例未启用新上传模式")
	}
	token := strings.TrimSpace(r.Header.Get(ingressTokenHeader))
	if token == "" {
		return nil, nil, httpx.Err(http.StatusUnauthorized, "invalid_transfer_token", "缺少 X-Yaji-Transfer-Token")
	}
	grant, err := db.One[model.UploadGrant](r.Context(), s.Store,
		`select * from upload_grants where token_hash=$1`, auth.HashToken(token))
	if err != nil {
		return nil, nil, httpx.Err(http.StatusUnauthorized, "invalid_transfer_token", "PUT 授权无效或已过期")
	}
	if grant.UploadID != uploadID || grant.Target != want.target || grant.PartNo != want.partNo || grant.Method != http.MethodPut {
		return nil, nil, httpx.Err(http.StatusUnauthorized, "invalid_transfer_token", "PUT 授权与目标不匹配")
	}
	now := time.Now().UTC()
	if grant.RevokedAt != nil || !now.Before(grant.ExpiresAt) {
		return nil, nil, httpx.Err(http.StatusUnauthorized, "invalid_transfer_token", "PUT 授权无效或已过期")
	}
	upload, err := s.loadUploadOr404(r.Context(), uploadID)
	if err != nil {
		return nil, nil, httpx.Err(http.StatusNotFound, "upload_not_found", "上传任务不存在")
	}
	if upload.OwnerID != grant.OwnerID || transferModeOf(upload) != transferModePutGrant {
		return nil, nil, httpx.Err(http.StatusNotFound, "upload_not_found", "上传任务不存在")
	}
	if upload.Status != "pending" || now.After(upload.ExpiresAt) {
		return nil, nil, httpx.Err(http.StatusConflict, "upload_not_pending", "上传任务不在可接收字节的状态")
	}
	// 完成代次冻结后不再接受槽位写入（同一完成代次内清单不可变）。
	var completionID *string
	var completionExpires *time.Time
	if err := s.Store.QueryRow(r.Context(), `select completion_id, completion_expires_at from uploads where id=$1`, upload.ID).
		Scan(&completionID, &completionExpires); err != nil {
		return nil, nil, httpx.Err(http.StatusInternalServerError, "internal", "读取上传状态失败")
	}
	if completionID != nil && completionExpires != nil && now.Before(*completionExpires) {
		return nil, nil, httpx.Err(http.StatusConflict, "upload_completing", "上传正在完成中，不能再写入槽位")
	}
	// 签发 token/授权族/资源绑定必须在每次接收前重验。
	var (
		familyID  string
		resource  *string
		revokedAt *time.Time
		expiresAt time.Time
		status    string
	)
	err = s.Store.QueryRow(r.Context(), `select t.family_id, t.resource, t.revoked_at, t.expires_at, u.status
		from oauth_tokens t join users u on u.id=t.user_id
		where t.id=$1 and t.user_id=$2 and t.kind='access'`,
		grant.AccessTokenID, grant.OwnerID).Scan(&familyID, &resource, &revokedAt, &expiresAt, &status)
	if err != nil || revokedAt != nil || now.After(expiresAt) || status != "active" {
		return nil, nil, httpx.Err(http.StatusUnauthorized, "invalid_transfer_token", "签发该 PUT 授权的 OAuth 凭据已失效")
	}
	if upload.FamilyID == nil || *upload.FamilyID != familyID {
		return nil, nil, httpx.Err(http.StatusForbidden, "forbidden", "PUT 授权与上传会话的授权族不匹配")
	}
	expectedResource := ""
	if s.Cfg != nil {
		expectedResource = strings.TrimRight(s.Cfg.PublicOrigin, "/") + "/mcp"
	}
	if resource == nil || strings.TrimRight(strings.TrimSpace(*resource), "/") != expectedResource {
		return nil, nil, httpx.Err(http.StatusForbidden, "forbidden", "PUT 授权不是为 MCP 资源签发的")
	}
	if _, err := s.Auth.Credential(r.Context(), "", grant.AccessTokenID); err != nil {
		return nil, nil, httpx.Err(401, "invalid_transfer_token", "无法核实平台授权")
	}
	return upload, grant, nil
}

// receiveIngressSlot 读取并校验字节，写入不可复用的暂存对象，再在短事务中登记槽位。
// 未授权请求不会到达这里；同一目标只接受同摘要重试。
func (s *Server) receiveIngressSlot(w http.ResponseWriter, r *http.Request, upload *model.Upload, grant *model.UploadGrant, want ingressTarget, expectedSize int64, expectedSHA string) {
	sha, ok := normalizeSHA256(expectedSHA)
	if !ok {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "上传会话摘要损坏"))
		return
	}
	// 已消费授权的同字节重试：仍校验实际字节，但不重复落库。
	if grant.ConsumedAt != nil {
		slot, serr := db.One[model.UploadSlot](r.Context(), s.Store,
			`select * from upload_slots where upload_id=$1 and part_no=$2`, upload.ID, want.partNo)
		if serr != nil || slot.Size != expectedSize || slot.SHA256 != sha {
			httpx.WriteError(w, r, httpx.Err(http.StatusConflict, "upload_grant_consumed", "PUT 授权已使用，需重新签发"))
			return
		}
		actual, _, aerr := s.readAndVerifyIngressBody(w, r, expectedSize)
		if aerr != nil {
			httpx.WriteError(w, r, aerr)
			return
		}
		if actual != sha {
			httpx.WriteError(w, r, httpx.Err(http.StatusBadRequest, "upload_part_mismatch", "字节摘要与声明的槽位摘要不一致"))
			return
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]any{
			"uploadId": upload.ID, "partNo": want.partNo, "size": expectedSize,
			"sha256": sha, "status": "received", "reused": true,
		})
		return
	}
	// 声明大小核对先于读 body。
	if r.ContentLength >= 0 && r.ContentLength != expectedSize {
		status := http.StatusBadRequest
		if r.ContentLength > expectedSize {
			status = http.StatusRequestEntityTooLarge
		}
		httpx.WriteError(w, r, httpx.ErrDetails(status, "upload_size_mismatch", "实际大小必须与授权声明的精确大小一致",
			map[string]any{"expectedSize": expectedSize, "contentLength": r.ContentLength}))
		return
	}
	actual, data, aerr := s.readAndVerifyIngressBody(w, r, expectedSize)
	if aerr != nil {
		httpx.WriteError(w, r, aerr)
		return
	}
	if actual != sha {
		httpx.WriteError(w, r, httpx.Err(http.StatusBadRequest, "upload_part_mismatch", "字节摘要与授权声明不一致"))
		return
	}
	stageKey := storage.TmpUploadKey(upload.ID, fmt.Sprintf("slot-%s-%06d-%s", want.target, want.partNo, ids.New("obj")))
	if err := s.trackUploadObject(r.Context(), upload.ID, stageKey); err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "登记暂存对象失败"))
		return
	}
	if err := s.Blob.Put(r.Context(), stageKey, data, "application/octet-stream"); err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "保存上传字节失败"))
		return
	}
	var oldKey string
	err := s.Store.InTransaction(r.Context(), func(ctx context.Context) error {
		var status string
		var completionID *string
		var completionExpires *time.Time
		if err := s.Store.QueryRow(ctx, `select status, completion_id, completion_expires_at from uploads where id=$1 for update`, upload.ID).
			Scan(&status, &completionID, &completionExpires); err != nil {
			return s.notFound()
		}
		if status != "pending" {
			return httpx.Err(http.StatusConflict, "upload_not_pending", "上传任务不在可接收字节的状态")
		}
		if completionID != nil && completionExpires != nil && time.Now().UTC().Before(*completionExpires) {
			return httpx.Err(http.StatusConflict, "upload_completing", "上传正在完成中，不能再写入槽位")
		}
		// 重新校验授权仍是当前授权（换发/撤销/停用有确定先后）。
		var revokedAt *time.Time
		var expiresAt time.Time
		var consumedAt *time.Time
		if err := s.Store.QueryRow(ctx, `select revoked_at, expires_at, consumed_at from upload_grants where id=$1 for update`, grant.ID).
			Scan(&revokedAt, &expiresAt, &consumedAt); err != nil {
			return httpx.Err(http.StatusUnauthorized, "invalid_transfer_token", "PUT 授权已失效")
		}
		if revokedAt != nil || !time.Now().UTC().Before(expiresAt) {
			return httpx.Err(http.StatusUnauthorized, "invalid_transfer_token", "PUT 授权已失效")
		}
		if consumedAt != nil {
			return httpx.Err(http.StatusConflict, "upload_grant_consumed", "PUT 授权已被并发使用")
		}
		// 提交登记前重验签发凭据/账号/授权族：撤销与停用先提交则迟到字节不生效。
		if err := s.recheckUploadControlTx(ctx, upload, &auth.Actor{
			User: model.User{ID: grant.OwnerID}, AuthType: auth.AuthBearer, AccessTokenID: grant.AccessTokenID,
		}); err != nil {
			return err
		}
		var existing *model.UploadSlot
		if slot, err := db.One[model.UploadSlot](ctx, s.Store,
			`select * from upload_slots where upload_id=$1 and part_no=$2 for update`, upload.ID, want.partNo); err == nil {
			existing = slot
		}
		if existing != nil && existing.SHA256 != sha {
			return httpx.ErrDetails(http.StatusConflict, "upload_part_mismatch", "该槽位已接受不同摘要的字节；新模式不允许覆盖",
				map[string]any{"partNo": want.partNo, "acceptedSha256": existing.SHA256, "receivedSha256": sha})
		}
		if _, err := s.Store.Exec(ctx, `insert into upload_slots(upload_id,part_no,size,sha256,storage_key,grant_id,created_at)
			values($1,$2,$3,$4,$5,$6,now())
			on conflict (upload_id,part_no) do update set size=excluded.size, sha256=excluded.sha256,
				storage_key=excluded.storage_key, grant_id=excluded.grant_id, created_at=excluded.created_at`,
			upload.ID, want.partNo, expectedSize, sha, stageKey, grant.ID); err != nil {
			return err
		}
		if _, err := s.Store.Exec(ctx, `update upload_grants set consumed_at=now() where id=$1 and consumed_at is null`, grant.ID); err != nil {
			return err
		}
		// 与回收器同一协调点：仅当台账行仍存在且未被持久认领时才删除/转正。
		// 回收先认领则本次登记必须回滚，迟到写入不得成为可消费引用。
		if err := uploadgc.ReleaseRegistration(ctx, s.Store, stageKey); err != nil {
			return err
		}
		if existing != nil && existing.StorageKey != stageKey {
			oldKey = existing.StorageKey
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, uploadgc.ErrReclaimed) {
			// 回收已持久认领该对象：登记事务已回滚，迟到对象责任交给有界复扫。
			s.writeUploadObjectReclaimed(w, r, upload.ID, stageKey)
			return
		}
		httpx.WriteError(w, r, httpx.AsAPIError(err))
		return
	}
	if oldKey != "" && oldKey != stageKey {
		// 替换引用而不是覆写正在被读的对象；旧对象删除失败由责任台账复扫。
		s.deleteOrphanUploadObject(context.WithoutCancel(r.Context()), upload.ID, oldKey)
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"uploadId": upload.ID, "partNo": want.partNo, "size": expectedSize, "sha256": sha, "status": "received",
	})
}

// readAndVerifyIngressBody 读取不超过声明大小的 body 并返回归一摘要。
// 绝不按 Content-Length 分配无上限内存。
func (s *Server) readAndVerifyIngressBody(w http.ResponseWriter, r *http.Request, expectedSize int64) (string, []byte, *httpx.APIError) {
	r.Body = http.MaxBytesReader(w, r.Body, expectedSize)
	data, err := io.ReadAll(r.Body)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			return "", nil, httpx.ErrDetails(http.StatusRequestEntityTooLarge, "upload_size_mismatch",
				"实际字节超过授权声明大小", map[string]any{"expectedSize": expectedSize})
		}
		return "", nil, httpx.Err(http.StatusBadRequest, "invalid", "读取上传字节失败")
	}
	if int64(len(data)) != expectedSize {
		return "", nil, httpx.ErrDetails(http.StatusBadRequest, "upload_size_mismatch", "实际大小与授权声明不一致",
			map[string]any{"expectedSize": expectedSize, "actualSize": len(data)})
	}
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:]), data, nil
}

// ---------- 控制面应用服务（MCP 入口调用，不经内部 HTTP） ----------

type createUploadInput struct {
	Filename     string
	Size         int64
	SHA256       string
	Mode         string
	PartSize     int64
	TransferMode string
}

// createUploadSession 是 HTTP 与 MCP 共用的上传会话创建服务。
// transferMode=put_grant 时返回无秘密的会话信息；legacy 由调用方决定如何暴露传输地址。
func (s *Server) createUploadSession(r *http.Request, actor *auth.Actor, in createUploadInput) (*model.Upload, string, int64, *httpx.APIError) {
	if actor == nil || r == nil {
		return nil, "", 0, httpx.Err(http.StatusUnauthorized, "unauthorized", "需要登录后操作")
	}
	in.Filename = normalizeMultipartFilename(in.Filename)
	if in.Filename == "" || in.Filename == "." || in.Filename == "/" {
		return nil, "", 0, httpx.Err(http.StatusBadRequest, "invalid", "filename 不能为空")
	}
	mode, ok := normalizeUploadMode(in.Mode)
	if !ok {
		return nil, "", 0, httpx.Err(http.StatusBadRequest, "invalid", "mode 只能是 single 或 multipart")
	}
	sha, ok := normalizeSHA256(in.SHA256)
	if !ok {
		return nil, "", 0, httpx.ErrDetails(http.StatusBadRequest, "invalid", "sha256 必须是 64 位十六进制或 sha256:<hex>", map[string]any{"field": "sha256"})
	}
	var partSize, partCount int64
	switch mode {
	case uploadModeSingle:
		if in.Size < 1 || in.Size > maxSingleUploadBytes {
			return nil, "", 0, httpx.ErrDetails(http.StatusRequestEntityTooLarge, "upload_too_large",
				fmt.Sprintf("单文件上传不能超过 %d MiB；更大内容请使用分片模式", maxSingleUploadBytes>>20),
				map[string]any{"maxBytes": maxSingleUploadBytes, "mode": mode})
		}
		partCount = 1
	default:
		var apiErr *httpx.APIError
		partSize, partCount, apiErr = uploadPartLayout(in.Size, in.PartSize)
		if apiErr != nil {
			return nil, "", 0, apiErr
		}
	}
	now := time.Now().UTC()
	upload := &model.Upload{
		ID: ids.New("up"), OwnerID: actor.User.ID, Filename: in.Filename,
		ExpectedSize: in.Size, ExpectedSHA256: sha, Status: "pending", Mode: mode,
		ExpiresAt: now.Add(s.Cfg.UploadTTL), CreatedAt: now,
	}
	if mode == uploadModeMultipart {
		upload.PartSize = &partSize
		upload.PartCount = &partCount
	}
	token := ids.Token(32)
	upload.TokenHash = auth.HashToken(token)
	upload.StorageKey = storage.TmpUploadKey(upload.ID, "package")
	transferMode := transferModeLegacy
	if in.TransferMode != "" {
		transferMode = in.TransferMode
	}
	upload.TransferMode = &transferMode
	if transferMode == transferModePutGrant {
		if !s.putGrantEnabled() {
			return nil, "", 0, httpx.Err(http.StatusConflict, "put_grant_disabled",
				"实例未启用新上传模式；不要静默改用需要外部字节适配器的旧模式")
		}
		if actor.AuthType != auth.AuthBearer || actor.AccessTokenID == "" || actor.ClientID == "" {
			return nil, "", 0, httpx.Err(http.StatusUnauthorized, "invalid_token", "新模式控制面需要 MCP OAuth Bearer")
		}
		clientID, family, resource := actor.ClientID, "", ""
		if err := s.Store.QueryRow(r.Context(), `select family_id, resource from oauth_tokens where id=$1 and user_id=$2
			and kind='access' and revoked_at is null and expires_at>now()`, actor.AccessTokenID, actor.User.ID).
			Scan(&family, &resource); err != nil {
			return nil, "", 0, httpx.Err(http.StatusUnauthorized, "invalid_token", "签发中的 OAuth 凭据已失效")
		}
		upload.ClientID = &clientID
		upload.FamilyID = &family
		upload.Resource = &resource
	}
	s.cleanupUploadOrphans(r.Context(), uploadCleanupBatch)
	s.cleanupUploadGrants(r.Context(), uploadCleanupBatch)
	s.cleanupUploadReceipts(r.Context(), uploadConsumedCleanupBatch)
	if err := s.insertUploadWithBudget(r.Context(), upload); err != nil {
		return nil, "", 0, httpx.AsAPIError(err)
	}
	s.audit(r, "transfer.upload_create", "upload", upload.ID, "success", "",
		map[string]any{"filename": upload.Filename, "size": upload.ExpectedSize, "mode": upload.Mode,
			"transferMode": transferMode, "partCount": partCount, "partSize": partSize})
	setOperationResult(r, map[string]any{"uploadId": upload.ID, "status": "pending", "transferMode": transferMode})
	return upload, token, partCount, nil
}

// insertUploadWithBudget 在同一事务内以账号级 advisory lock 原子核对预算并插入会话；
// 并发创建不能绕过有效会话数/声明字节上限。
func (s *Server) insertUploadWithBudget(ctx context.Context, upload *model.Upload) error {
	return s.Store.InTransaction(ctx, func(txCtx context.Context) error {
		if _, err := s.Store.Exec(txCtx, `select pg_advisory_xact_lock(hashtextextended($1,0))`, "upload-budget:"+upload.OwnerID); err != nil {
			return err
		}
		var active int
		var bytes int64
		if err := s.Store.QueryRow(txCtx, `select count(*), coalesce(sum(expected_size),0) from uploads
			where owner_id=$1 and expires_at>now() and status in ('pending','uploaded')`, upload.OwnerID).Scan(&active, &bytes); err != nil {
			return err
		}
		if active >= maxActiveUploadsPerOwner {
			return httpx.ErrDetails(http.StatusTooManyRequests, "rate_limited", "有效上传会话过多，请先完成或等待过期后再试",
				map[string]any{"limit": maxActiveUploadsPerOwner, "active": active,
					"nextSteps": []string{"完成已创建的上传任务或等待其过期后再创建新任务"}})
		}
		maxBytes := int64(0)
		if s.Cfg != nil {
			maxBytes = s.Cfg.UploadMaxActiveBytesPerOwner
		}
		if maxBytes > 0 && bytes+upload.ExpectedSize > maxBytes {
			return httpx.ErrDetails(http.StatusTooManyRequests, "upload_budget_exceeded", "账号有效上传声明字节超出实例预算",
				map[string]any{"limitBytes": maxBytes, "activeBytes": bytes, "requestedBytes": upload.ExpectedSize,
					"nextSteps": []string{"完成或等待现有上传过期后再试"}})
		}
		_, err := s.Store.Exec(txCtx, `insert into uploads(id,owner_id,filename,expected_size,expected_sha256,status,token_hash,storage_key,expires_at,created_at,access_token_id,mode,part_size,part_count,transfer_mode,client_id,family_id,resource,state_expires_at)
			values($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19)`,
			upload.ID, upload.OwnerID, upload.Filename, upload.ExpectedSize, upload.ExpectedSHA256, upload.Status,
			upload.TokenHash, upload.StorageKey, upload.ExpiresAt, upload.CreatedAt, upload.AccessTokenID, upload.Mode,
			upload.PartSize, upload.PartCount, upload.TransferMode, upload.ClientID, upload.FamilyID, upload.Resource,
			upload.CreatedAt.Add(s.Cfg.UploadStateTTL))
		return err
	})
}

// issueUploadGrant 签发限用途 PUT 授权。只返回一份敏感 JSON；不进入通用幂等。
func (s *Server) issueUploadGrant(r *http.Request, actor *auth.Actor, uploadID string, partNo int64, rawSHA string) (map[string]any, *httpx.APIError) {
	if !s.putGrantEnabled() {
		return nil, httpx.Err(http.StatusConflict, "put_grant_disabled", "实例未启用新上传模式")
	}
	if actor == nil || actor.AuthType != auth.AuthBearer || actor.AccessTokenID == "" {
		return nil, httpx.Err(http.StatusUnauthorized, "invalid_token", "签发 PUT 授权需要 MCP OAuth Bearer")
	}
	if !actor.HasScope(auth.ScopePublish) {
		return nil, httpx.Err(http.StatusForbidden, "insufficient_scope", "签发 PUT 授权需要 yaji:publish")
	}
	upload, err := s.loadUploadOr404(r.Context(), uploadID)
	if err != nil {
		return nil, httpx.AsAPIError(err)
	}
	if upload.OwnerID != actor.User.ID || transferModeOf(upload) != transferModePutGrant {
		return nil, httpx.Err(http.StatusNotFound, "not_found", "对象不存在")
	}
	if upload.Status != "pending" || time.Now().UTC().After(upload.ExpiresAt) {
		return nil, httpx.Err(http.StatusConflict, "upload_not_pending", "上传任务不在可签发授权的状态")
	}
	if upload.ClientID == nil || *upload.ClientID != actor.ClientID || upload.FamilyID == nil || upload.Resource == nil {
		return nil, httpx.Err(http.StatusForbidden, "forbidden", "PUT 授权只能由创建该会话的同一 OAuth 客户端/授权族签发")
	}
	var (
		family    string
		tokenExp  time.Time
		tokenRes  *string
		revokedAt *time.Time
	)
	if err := s.Store.QueryRow(r.Context(), `select family_id, expires_at, resource, revoked_at from oauth_tokens
		where id=$1 and user_id=$2 and kind='access'`, actor.AccessTokenID, actor.User.ID).
		Scan(&family, &tokenExp, &tokenRes, &revokedAt); err != nil || revokedAt != nil || time.Now().UTC().After(tokenExp) {
		return nil, httpx.Err(http.StatusUnauthorized, "invalid_token", "签发中的 OAuth 凭据已失效")
	}
	if family != *upload.FamilyID || tokenRes == nil || strings.TrimRight(strings.TrimSpace(*tokenRes), "/") != strings.TrimRight(strings.TrimSpace(*upload.Resource), "/") {
		return nil, httpx.Err(http.StatusForbidden, "forbidden", "当前 OAuth 授权族/资源与会话绑定不一致")
	}
	var (
		target       string
		expectedSize int64
		expectedSHA  string
	)
	switch upload.Mode {
	case uploadModeSingle:
		if partNo != 0 {
			return nil, badChannelArgs("整包模式不接受 partNo")
		}
		target = ingressTargetSingle
		expectedSize = upload.ExpectedSize
		expectedSHA = upload.ExpectedSHA256
		if rawSHA != "" {
			sha, ok := normalizeSHA256(rawSHA)
			if !ok || sha != expectedSHA {
				return nil, httpx.ErrDetails(http.StatusBadRequest, "invalid", "整包模式的 sha256 必须与会话声明一致",
					map[string]any{"expectedSha256": expectedSHA})
			}
		}
	default:
		if partNo < 1 {
			return nil, badChannelArgs("分片模式必须提供 partNo")
		}
		expectedSize, _ = expectedPartSize(upload, partNo)
		if expectedSize <= 0 {
			return nil, httpx.ErrDetails(http.StatusBadRequest, "invalid", "partNo 超出该上传的分片范围",
				map[string]any{"partCount": partCountValue(upload)})
		}
		target = ingressTargetPart
		sha, ok := normalizeSHA256(rawSHA)
		if !ok {
			return nil, badChannelArgs("分片模式必须提供该片 sha256（64 位十六进制）")
		}
		expectedSHA = sha
	}
	now := time.Now().UTC()
	expires := now.Add(s.Cfg.UploadGrantTTL)
	if upload.ExpiresAt.Before(expires) {
		expires = upload.ExpiresAt
	}
	if tokenExp.Before(expires) {
		expires = tokenExp
	}
	grantToken := ids.Token(32)
	grant := model.UploadGrant{
		ID: ids.New("ugr"), TokenHash: auth.HashToken(grantToken), UploadID: upload.ID,
		OwnerID: upload.OwnerID, UserID: actor.User.ID, ClientID: actor.ClientID,
		AccessTokenID: actor.AccessTokenID, Resource: *upload.Resource, Target: target, PartNo: partNo,
		Method: http.MethodPut, ExpectedSize: expectedSize, ExpectedSHA256: expectedSHA,
		ExpiresAt: expires, CreatedAt: now,
	}
	err = s.Store.InTransaction(r.Context(), func(ctx context.Context) error {
		// 换发替换目标上旧的当前授权（同一目标最多一个当前授权）。
		if _, err := s.Store.Exec(ctx, `update upload_grants set revoked_at=now()
			where upload_id=$1 and target=$2 and part_no=$3 and revoked_at is null and consumed_at is null`,
			upload.ID, target, partNo); err != nil {
			return err
		}
		_, err := s.Store.Exec(ctx, `insert into upload_grants(id,token_hash,upload_id,owner_id,user_id,client_id,access_token_id,resource,target,part_no,method,expected_size,expected_sha256,expires_at,created_at)
			values($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)`,
			grant.ID, grant.TokenHash, grant.UploadID, grant.OwnerID, grant.UserID, grant.ClientID,
			grant.AccessTokenID, grant.Resource, grant.Target, grant.PartNo, grant.Method,
			grant.ExpectedSize, grant.ExpectedSHA256, grant.ExpiresAt, grant.CreatedAt)
		return err
	})
	if err != nil {
		if db.IsUniqueViolation(err) {
			return nil, httpx.Err(http.StatusConflict, "processing", "同一目标正在换发 PUT 授权，请重新查询后重试")
		}
		return nil, httpx.Err(http.StatusInternalServerError, "internal", "签发 PUT 授权失败")
	}
	s.audit(r, "transfer.grant_issue", "upload", upload.ID, "success", "",
		map[string]any{"grantId": grant.ID, "target": target, "partNo": partNo,
			"sha256": expectedSHA, "size": expectedSize, "expiresAt": expires})
	origin := strings.TrimRight(s.Cfg.PublicOrigin, "/")
	url := origin + "/api/transfers/ingress/" + upload.ID
	headers := map[string]string{
		ingressTokenHeader: grantToken,
		"Content-Type":     "application/octet-stream",
	}
	if target == ingressTargetPart {
		url += "/parts/" + strconv.FormatInt(partNo, 10)
		bare, _ := storage.BareSHA256(expectedSHA)
		headers["X-Part-Sha256"] = bare
	}
	view := map[string]any{
		"uploadId": upload.ID, "method": http.MethodPut, "url": url, "headers": headers,
		"expiresAt": grant.ExpiresAt, "sha256": expectedSHA, "size": expectedSize,
		"transferMode": transferModePutGrant,
		"nextSteps": []string{
			"由当前客户端用 Bash/HTTP 在 5 分钟内 PUT 原始字节到 url，且只带 headers 中的头；该凭据不是 OAuth token",
			"不要记录、持久化或把该凭据写入证据；过期/撤销后需重新调用 yaji_issue_upload_grant",
		},
	}
	if target == ingressTargetPart {
		view["partNo"] = partNo
	}
	return view, nil
}

func badChannelArgs(msg string) *httpx.APIError {
	return httpx.Err(http.StatusBadRequest, "invalid_params", msg)
}

// getUploadStatus 是控制面只读状态查询：需要 publish + 会话归属；不写业务记录、
// 不使用通用幂等快照、不返回秘密。
func (s *Server) getUploadStatus(r *http.Request, actor *auth.Actor, uploadID string) (map[string]any, *httpx.APIError) {
	if actor == nil {
		return nil, httpx.Err(http.StatusUnauthorized, "unauthorized", "需要登录后操作")
	}
	upload, err := s.loadUploadOr404(r.Context(), uploadID)
	if err != nil {
		return nil, httpx.AsAPIError(err)
	}
	if upload.OwnerID != actor.User.ID {
		return nil, httpx.Err(http.StatusNotFound, "not_found", "对象不存在")
	}
	mode := transferModeOf(upload)
	if mode == transferModePutGrant {
		if !actor.HasScope(auth.ScopePublish) {
			return nil, httpx.Err(http.StatusForbidden, "insufficient_scope", "查询上传状态需要 yaji:publish")
		}
	} else if upload.AccessTokenID != nil {
		if !s.canUseAgentTransfer(r.Context(), actor, upload.OwnerID, upload.AccessTokenID, auth.ScopePublish) {
			return nil, httpx.Err(http.StatusNotFound, "not_found", "对象不存在")
		}
	}
	status := upload.Status
	now := time.Now().UTC()
	if upload.Status != "used" && now.After(upload.ExpiresAt) {
		status = "expired"
	}
	received, missing, slots := s.uploadSlotsProgress(r.Context(), upload)
	sha, size := uploadSummary(upload)
	view := map[string]any{
		"uploadId": upload.ID, "filename": upload.Filename, "transferMode": mode, "mode": upload.Mode,
		"status": status, "size": size, "sha256": sha, "expiresAt": upload.ExpiresAt,
		"partSize": upload.PartSize, "partCount": partCountValue(upload),
		"receivedParts": received, "missingParts": missing, "receivedSlots": slots,
	}
	if status == "uploaded" || upload.Status == "used" {
		completion := map[string]any{
			"sha256": ptrString(upload.CompletedSHA256), "size": ptrInt64(upload.CompletedSize),
		}
		if upload.CompletionID != nil {
			completion["completionId"] = *upload.CompletionID
		}
		view["completion"] = completion
	}
	if upload.ConsumedVersionID != nil || upload.ConsumedAt != nil {
		consumption := map[string]any{
			"consumedAt": upload.ConsumedAt, "versionId": ptrString(upload.ConsumedVersionID),
		}
		if upload.ConsumeOperationID != nil {
			consumption["operationId"] = *upload.ConsumeOperationID
		}
		view["consumption"] = consumption
	}
	return view, nil
}

// uploadSlotsProgress 返回新模式槽位进度；旧模式使用 upload_parts。
// single 模式返回 receivedParts=[]，receivedSlots 为 0/1。
func (s *Server) uploadSlotsProgress(ctx context.Context, upload *model.Upload) ([]int64, []int64, int) {
	received := []int64{}
	missing := []int64{}
	if transferModeOf(upload) != transferModePutGrant {
		if upload.Mode == uploadModeMultipart {
			parts, err := db.All[model.UploadPart](ctx, s.Store, `select * from upload_parts where upload_id=$1 order by part_no`, upload.ID)
			if err == nil {
				for i := range parts {
					received = append(received, parts[i].PartNo)
				}
			}
		}
		return received, []int64{}, len(received)
	}
	slots, err := db.All[model.UploadSlot](ctx, s.Store, `select * from upload_slots where upload_id=$1 order by part_no`, upload.ID)
	if err != nil {
		return received, missing, 0
	}
	have := map[int64]bool{}
	for i := range slots {
		have[slots[i].PartNo] = true
		if slots[i].PartNo > 0 {
			received = append(received, slots[i].PartNo)
		}
	}
	if upload.Mode == uploadModeMultipart {
		for n := int64(1); n <= partCountValue(upload); n++ {
			if !have[n] {
				missing = append(missing, n)
			}
		}
	}
	return received, missing, len(slots)
}

// completePutGrantUpload 显式完成新模式上传：冻结清单 → 事务外校验/拼装 →
// 终态短事务核对完成代次并提交可消费引用。
func (s *Server) completePutGrantUpload(r *http.Request, actor *auth.Actor, uploadID, rawSHA string, size int64) (map[string]any, *httpx.APIError) {
	if !s.putGrantEnabled() {
		return nil, httpx.Err(http.StatusConflict, "put_grant_disabled", "实例未启用新上传模式")
	}
	if actor == nil {
		return nil, httpx.Err(http.StatusUnauthorized, "unauthorized", "需要登录后操作")
	}
	s.cleanupUploadOrphans(r.Context(), uploadCleanupBatch)
	s.cleanupUploadGrants(r.Context(), uploadCleanupBatch)
	upload, err := s.loadUploadOr404(r.Context(), uploadID)
	if err != nil {
		return nil, httpx.AsAPIError(err)
	}
	if upload.OwnerID != actor.User.ID || transferModeOf(upload) != transferModePutGrant {
		return nil, httpx.Err(http.StatusNotFound, "not_found", "对象不存在")
	}
	declared, ok := normalizeSHA256(rawSHA)
	if !ok {
		return nil, httpx.Err(http.StatusBadRequest, "invalid", "sha256 必须是 64 位十六进制或 sha256:<hex>")
	}
	if size < 1 {
		return nil, httpx.Err(http.StatusBadRequest, "invalid", "size 必须为正整数")
	}
	if upload.Status == "uploaded" {
		if declared != upload.ExpectedSHA256 || size != upload.ExpectedSize {
			return nil, httpx.ErrDetails(http.StatusBadRequest, "upload_part_mismatch", "重复 complete 的参数与首次不一致",
				map[string]any{"expectedSha256": upload.ExpectedSHA256, "expectedSize": upload.ExpectedSize})
		}
		return completedUploadView(upload), nil
	}
	if upload.Status != "pending" {
		return nil, httpx.Err(http.StatusConflict, "upload_not_pending", "上传任务不在可完成状态")
	}
	if time.Now().UTC().After(upload.ExpiresAt) {
		return nil, httpx.Err(http.StatusConflict, "upload_expired", "上传任务已过期")
	}
	if declared != upload.ExpectedSHA256 || size != upload.ExpectedSize {
		return nil, httpx.ErrDetails(http.StatusBadRequest, "upload_part_mismatch", "complete 声明与创建上传时不一致",
			map[string]any{"expectedSha256": upload.ExpectedSHA256, "expectedSize": upload.ExpectedSize})
	}
	// 1) 冻结完整清单并分配完成代次；缺片不冻结。
	completionID := ids.New("ucm")
	now := time.Now().UTC()
	lease := s.Cfg.UploadCompletionLease
	if lease <= 0 {
		lease = 2 * time.Minute
	}
	claimExpiry := now.Add(lease)
	claimed := false
	err = s.Store.InTransaction(r.Context(), func(ctx context.Context) error {
		var status string
		var existing *string
		var existingExp *time.Time
		if err := s.Store.QueryRow(ctx, `select status, completion_id, completion_expires_at from uploads where id=$1 for update`, upload.ID).
			Scan(&status, &existing, &existingExp); err != nil {
			return s.notFound()
		}
		if status == "uploaded" {
			return errAlreadyCompleted
		}
		if status != "pending" {
			return httpx.Err(http.StatusConflict, "upload_not_pending", "上传任务不在可完成状态")
		}
		if existing != nil && existingExp != nil && now.Before(*existingExp) {
			return httpx.Err(http.StatusConflict, "processing", "另一个 complete 正在处理中，请先查状态")
		}
		slots, err := db.All[model.UploadSlot](ctx, s.Store, `select * from upload_slots where upload_id=$1 order by part_no`, upload.ID)
		if err != nil {
			return err
		}
		have := map[int64]model.UploadSlot{}
		for i := range slots {
			have[slots[i].PartNo] = slots[i]
		}
		missing := []int64{}
		if upload.Mode == uploadModeSingle {
			if _, ok := have[0]; !ok {
				missing = append(missing, 1)
			}
		} else {
			for n := int64(1); n <= partCountValue(upload); n++ {
				if _, ok := have[n]; !ok {
					missing = append(missing, n)
				}
			}
		}
		if len(missing) > 0 {
			return httpx.ErrDetails(http.StatusConflict, "upload_incomplete", "字节未齐，不能完成上传",
				map[string]any{"missingParts": missing})
		}
		tag, err := s.Store.Exec(ctx, `update uploads set completion_id=$2, completion_expires_at=$3 where id=$1 and status='pending'`, upload.ID, completionID, claimExpiry)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return httpx.Err(http.StatusConflict, "processing", "另一个 complete 正在处理中，请先查状态")
		}
		claimed = true
		return nil
	})
	if err != nil {
		if errors.Is(err, errAlreadyCompleted) {
			latest, _ := s.loadUploadOr404(r.Context(), uploadID)
			if latest != nil && latest.Status == "uploaded" {
				return completedUploadView(latest), nil
			}
		}
		var ae *httpx.APIError
		if errors.As(err, &ae) {
			return nil, ae
		}
		return nil, httpx.Err(http.StatusInternalServerError, "internal", "冻结上传清单失败")
	}
	if !claimed {
		return nil, httpx.Err(http.StatusConflict, "processing", "无法获得完成代次")
	}
	// 失败时释放代次，允许续办（已知摘要不符建议新建会话）。
	releaseClaim := func() {
		_, _ = s.Store.Exec(context.WithoutCancel(r.Context()),
			`update uploads set completion_id=null, completion_expires_at=null where id=$1 and completion_id=$2`, upload.ID, completionID)
	}
	slots, err := db.All[model.UploadSlot](r.Context(), s.Store, `select * from upload_slots where upload_id=$1 order by part_no`, upload.ID)
	if err != nil {
		releaseClaim()
		return nil, httpx.Err(http.StatusInternalServerError, "internal", "读取槽位失败")
	}
	// 2) 事务外校验暂存对象；sha 已在接收时按授权声明校验，这里防内容损坏/迟到覆盖。
	var assembled []byte
	if upload.Mode == uploadModeMultipart {
		assembled = make([]byte, 0, upload.ExpectedSize)
	}
	finalKey := ""
	for i := range slots {
		slot := &slots[i]
		data, gerr := s.Blob.Get(r.Context(), slot.StorageKey)
		if gerr != nil {
			releaseClaim()
			return nil, httpx.ErrDetails(http.StatusConflict, "upload_incomplete", "部分已收字节缺失，请重新签发并重传",
				map[string]any{"partNo": slot.PartNo})
		}
		bare := strings.TrimPrefix(slot.SHA256, "sha256:")
		if int64(len(data)) != slot.Size || storage.SHA256Hex(data) != bare {
			releaseClaim()
			return nil, httpx.ErrDetails(http.StatusConflict, "upload_incomplete", "部分已收字节损坏，请重新签发并重传",
				map[string]any{"partNo": slot.PartNo})
		}
		if upload.Mode == uploadModeMultipart {
			assembled = append(assembled, data...)
		} else if slot.PartNo == 0 {
			finalKey = slot.StorageKey
		}
	}
	if upload.Mode == uploadModeMultipart {
		if int64(len(assembled)) != upload.ExpectedSize {
			releaseClaim()
			return nil, httpx.ErrDetails(http.StatusBadRequest, "upload_part_mismatch", "分片合计大小与声明不一致",
				map[string]any{"expectedSize": upload.ExpectedSize, "actualSize": len(assembled)})
		}
		sum := sha256.Sum256(assembled)
		if "sha256:"+hex.EncodeToString(sum[:]) != upload.ExpectedSHA256 {
			releaseClaim()
			return nil, httpx.ErrDetails(http.StatusBadRequest, "upload_part_mismatch",
				"合并后的总摘要与声明不一致；请新建上传会话并重新上传",
				map[string]any{"expectedSha256": upload.ExpectedSHA256})
		}
		finalKey = storage.TmpUploadKey(upload.ID, "complete-"+completionID)
		if err := s.trackUploadObject(r.Context(), upload.ID, finalKey); err != nil {
			releaseClaim()
			return nil, httpx.Err(http.StatusInternalServerError, "internal", "登记完成对象失败")
		}
		if err := s.Blob.Put(r.Context(), finalKey, assembled, "application/octet-stream"); err != nil {
			releaseClaim()
			return nil, httpx.Err(http.StatusInternalServerError, "internal", "拼装上传字节失败")
		}
	}
	if finalKey == "" {
		releaseClaim()
		return nil, httpx.Err(http.StatusInternalServerError, "internal", "上传内容没有任何槽位")
	}
	// 3) 终态短事务：重验账号/token/授权族/资源与完成代次，提交引用/uploaded/回执。
	var rowsAffected int64
	err = s.Store.InTransaction(r.Context(), func(txCtx context.Context) error {
		if err := s.recheckUploadControlTx(txCtx, upload, actor); err != nil {
			return err
		}
		t, xerr := s.Store.Exec(txCtx, `update uploads set status='uploaded', actual_sha256=$2, actual_size=$3,
				uploaded_at=now(), completed_sha256=$2, completed_size=$3, storage_key=$4, completion_expires_at=now()
			where id=$1 and status='pending' and completion_id=$5`, upload.ID, upload.ExpectedSHA256, upload.ExpectedSize, finalKey, completionID)
		rowsAffected = t.RowsAffected()
		if xerr != nil {
			return xerr
		}
		if rowsAffected == 1 && upload.Mode == uploadModeMultipart {
			// 拼装对象与槽位登记共用同一协调点：回收已认领则终态事务回滚，
			// 不得提交通用引用（否则 complete 成功但对象已被回收删除）。
			if err := uploadgc.ReleaseRegistration(txCtx, s.Store, finalKey); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		releaseClaim()
		if errors.Is(err, uploadgc.ErrReclaimed) {
			return nil, httpx.ErrDetails(http.StatusConflict, "upload_object_reclaimed",
				"完成对象已被回收认领，本次完成未提交；请重试 complete", map[string]any{"uploadId": upload.ID})
		}
		var ae *httpx.APIError
		if errors.As(err, &ae) {
			return nil, ae
		}
		return nil, httpx.Err(http.StatusInternalServerError, "internal", "提交上传完成失败")
	}
	if rowsAffected != 1 {
		// 迟到代次：删除自己生成的对象，返回赢家状态。
		if upload.Mode == uploadModeMultipart {
			s.deleteOrphanUploadObject(context.WithoutCancel(r.Context()), upload.ID, finalKey)
		}
		latest, _ := s.loadUploadOr404(r.Context(), uploadID)
		if latest != nil && latest.Status == "uploaded" {
			return completedUploadView(latest), nil
		}
		return nil, httpx.Err(http.StatusConflict, "processing", "完成代次已被取代，请查状态")
	}
	// 提交后清理分片对象；单包槽位就是终态对象，不删除。
	keep := map[string]bool{finalKey: true}
	for i := range slots {
		if slots[i].StorageKey != "" && !keep[slots[i].StorageKey] {
			s.deleteOrphanUploadObject(context.WithoutCancel(r.Context()), upload.ID, slots[i].StorageKey)
		}
	}
	if upload.Mode == uploadModeSingle {
		// 单包槽位行仍指向终态对象；保留台账由消费回收处理。
	}
	s.audit(r, "transfer.upload_complete", "upload", upload.ID, "success", "",
		map[string]any{"sha256": upload.ExpectedSHA256, "size": upload.ExpectedSize,
			"mode": upload.Mode, "completionId": completionID, "transferMode": transferModePutGrant})
	setOperationResult(r, map[string]any{"uploadId": upload.ID, "status": "uploaded", "sha256": upload.ExpectedSHA256})
	latest, _ := s.loadUploadOr404(r.Context(), upload.ID)
	if latest == nil {
		latest = upload
	}
	return completedUploadView(latest), nil
}

var errAlreadyCompleted = errors.New("already completed")

func completedUploadView(u *model.Upload) map[string]any {
	sha, size := uploadSummary(u)
	view := map[string]any{
		"uploadId": u.ID, "status": "uploaded", "sha256": sha, "size": size,
		"mode": u.Mode, "transferMode": transferModeOf(u),
		"nextSteps": []string{"调用 yaji_create_version（传 uploadId）创建 ready 版本；上传完成不等于已发布"},
	}
	if u.CompletionID != nil {
		view["completionId"] = *u.CompletionID
	}
	if u.UploadedAt != nil {
		view["completedAt"] = *u.UploadedAt
	}
	return view
}

func ptrString(v *string) any {
	if v == nil {
		return nil
	}
	return *v
}

func ptrInt64(v *int64) any {
	if v == nil {
		return nil
	}
	return *v
}

// ---------- 责任台账与回收 ----------

// trackUploadObject 在对象写入前登记责任台账。宽限只用于调度：真正保证正确性的是
// 登记事务中的 ReleaseRegistration 认领检查与回收器的持久认领协议。
func (s *Server) trackUploadObject(ctx context.Context, uploadID, key string) error {
	_, err := s.Store.Exec(ctx, `insert into upload_orphan_objects(key,upload_id,created_at,next_attempt_at)
		values($1,$2,now(),now()+interval '2 minutes') on conflict (key) do nothing`, key, uploadID)
	return err
}

// writeUploadObjectReclaimed 在登记事务因回收已认领而回滚后，重建迟到对象责任并返回
// 明确的领域冲突；迟到写入不得登记槽位/引用，对象最终由有界复扫删除。
func (s *Server) writeUploadObjectReclaimed(w http.ResponseWriter, r *http.Request, uploadID, key string) {
	if err := uploadgc.ReestablishLateObject(context.WithoutCancel(r.Context()), s.Store, uploadID, key); err != nil {
		s.logger.Warn("重建迟到上传对象责任失败，等待运维核查", "uploadId", uploadID, "error", err)
	}
	httpx.WriteError(w, r, httpx.ErrDetails(http.StatusConflict, "upload_object_reclaimed",
		"暂存对象已被回收认领，本次写入未登记；请重新签发上传授权并重试",
		map[string]any{"uploadId": uploadID}))
}

// uploadReclaimer 构造使用当前对象存储的回收器。API 后台复扫、替换引用后的立即
// 删除与迟到对象清理都经它，保证同一套认领/删除/退避规则；也便于测试注入 Blob。
func (s *Server) uploadReclaimer() *uploadgc.Reclaimer {
	return &uploadgc.Reclaimer{Store: s.Store, Blob: s.Blob, Logger: s.logger}
}

// deleteOrphanUploadObject 立即删除暂存对象；失败/结果不明保留责任等待有界复扫。
// 与复扫共用 uploadgc 的认领/删除/退避规则，不直接裸删责任行。
func (s *Server) deleteOrphanUploadObject(ctx context.Context, uploadID, key string) {
	if key == "" {
		return
	}
	if s.Store == nil || s.Blob == nil {
		s.logger.Warn("上传存储未初始化，跳过立即删除并保留责任", "uploadId", uploadID)
		return
	}
	if err := s.uploadReclaimer().DeleteObjectNow(ctx, uploadID, key); err != nil {
		s.logger.Warn("删除上传暂存对象失败，等待复扫", "uploadId", uploadID, "error", err)
	}
}

// cleanupUploadOrphans 有界复扫暂存对象责任台账；删除结果不明不丢责任。
// API 后台复扫、yaji-admin cleanup-uploads 与 stats 保留清理共用同一实现。
func (s *Server) cleanupUploadOrphans(ctx context.Context, limit int) {
	if limit <= 0 || s.Store == nil || s.Blob == nil {
		return
	}
	res, err := s.uploadReclaimer().Run(ctx, uploadgc.Options{Limit: limit})
	if err != nil {
		s.logger.Warn("复扫上传暂存对象未全部完成（责任已保留）", "error", err,
			"claimed", res.Claimed, "deleted", res.Deleted, "failed", res.Failed)
		return
	}
	if res.Deleted > 0 || res.Failed > 0 {
		s.logger.Info("复扫上传暂存对象", "claimed", res.Claimed, "deleted", res.Deleted,
			"failed", res.Failed, "skipped", res.Skipped, "remaining", res.Remaining)
	}
}

// RunUploadLifecycleEvery 在无前台请求时推进上传生命周期：暂存对象复扫、过期 PUT
// 授权清退与终态回执清理。ctx 取消即停止；单实例部署下与启动清退配合。
func (s *Server) RunUploadLifecycleEvery(ctx context.Context, every time.Duration) {
	if every <= 0 {
		every = 30 * time.Second
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.cleanupUploadOrphans(ctx, uploadCleanupBatch)
			s.cleanupUploadGrants(ctx, uploadCleanupBatch)
			s.cleanupUploadReceipts(ctx, uploadConsumedCleanupBatch)
		}
	}
}

// cleanupUploadGrants 清退过期/已撤销的 PUT 授权行（保留审计与操作语义）。
func (s *Server) cleanupUploadGrants(ctx context.Context, limit int) {
	if limit <= 0 {
		return
	}
	_, err := s.Store.Exec(ctx, `delete from upload_grants where id in (
		select id from upload_grants where expires_at < now() - interval '1 day'
		order by expires_at limit $1)`, limit)
	if err != nil {
		s.logger.Warn("清理过期 PUT 授权失败", "error", err)
		_ = err
	}
}

// cleanupUploadReceipts 删除超过保留期的 put_grant 终态回执行；不缩短既有操作/幂等语义。
func (s *Server) cleanupUploadReceipts(ctx context.Context, limit int) {
	if limit <= 0 {
		return
	}
	rows, err := db.All[model.Upload](ctx, s.Store, `select * from uploads
		where status='used' and transfer_mode='put_grant' and state_expires_at is not null
		  and state_expires_at < now()
		order by state_expires_at limit $1`, limit)
	if err != nil {
		s.logger.Warn("扫描上传终态回执失败", "error", err)
		return
	}
	for i := range rows {
		if rows[i].StorageKey != "" {
			s.deleteOrphanUploadObject(ctx, rows[i].ID, rows[i].StorageKey)
		}
		_, _ = s.Store.Exec(ctx, `delete from uploads where id=$1 and status='used' and transfer_mode='put_grant'`, rows[i].ID)
	}
}

// consumeUploadInTx 在创建版本事务内一次性消费上传；put_grant 用完成代次 CAS，
// 并把消费回执与版本、used 状态同事务提交。
func (s *Server) consumeUploadInTx(ctx context.Context, tx pgx.Tx, actor *auth.Actor, upload *model.Upload, versionID string) error {
	if upload == nil {
		return nil
	}
	opID := httpx.OperationID(ctx)
	mode := transferModeOf(upload)
	if mode == transferModePutGrant {
		if !s.putGrantEnabled() {
			return httpx.Err(http.StatusConflict, "put_grant_disabled", "实例已关闭新上传模式，不能消费该会话")
		}
		if err := s.recheckUploadControlTx(ctx, upload, actor); err != nil {
			return err
		}
		if upload.CompletionID == nil {
			return httpx.Err(http.StatusConflict, "upload_incomplete", "上传缺少完成代次")
		}
		if actor == nil || actor.User.ID != upload.OwnerID {
			return s.notFound()
		}
		tag, err := tx.Exec(ctx, `update uploads set status='used', used_at=now(),
				consumed_version_id=$2, consumed_at=now(), consume_operation_id=nullif($3,''),
				state_expires_at=now() + ($4 || ' seconds')::interval
			where id=$1 and status='uploaded' and completion_id=$5`,
			upload.ID, versionID, opID, strconv.FormatInt(int64(s.Cfg.UploadStateTTL/time.Second), 10), *upload.CompletionID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return httpx.Err(http.StatusConflict, "upload_not_ready", "上传已被消费或完成代次已变化")
		}
		return nil
	}
	tag, err := tx.Exec(ctx, `update uploads set status='used', used_at=now() where id=$1 and status='uploaded'`, upload.ID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return errors.New("upload already used")
	}
	return nil
}

// ReleaseAllCompletionClaims 清退所有 pending 上传的完成冻结代次。仅用于进程启动：
// 单实例部署下，上一进程遗留的 claim 必然已无活跃完成请求，重启后应允许原键重试，
// 而不是等待长上传 TTL。多实例部署不具备此假设（项目当前只支持单实例）。
func (s *Server) ReleaseAllCompletionClaims(ctx context.Context) (int64, error) {
	tag, err := s.Store.Exec(ctx, `update uploads
		set completion_id=null, completion_expires_at=null
		where status='pending' and completion_id is not null`)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// ReleaseExpiredCompletionClaims 周期性清退超过短租约的完成冻结代次；用于进程未重启
// 但完成请求处理者已经消失的场景，避免同参 complete 长期返回 processing。
func (s *Server) ReleaseExpiredCompletionClaims(ctx context.Context) (int64, error) {
	tag, err := s.Store.Exec(ctx, `update uploads
		set completion_id=null, completion_expires_at=null
		where status='pending' and completion_id is not null and completion_expires_at < now()`)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// ReleaseCompletionClaimsEvery 后台清退过期冻结代次；ctx 取消即停止。
func (s *Server) ReleaseCompletionClaimsEvery(ctx context.Context, every time.Duration) {
	if every <= 0 {
		every = 30 * time.Second
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if n, err := s.ReleaseExpiredCompletionClaims(ctx); err != nil {
				s.logger.Error("清退过期上传完成代次失败", "error", err)
			} else if n > 0 {
				s.logger.Info("清退过期上传完成代次", "count", n)
			}
		}
	}
}
