package api_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"yaji/internal/db"
	"yaji/internal/dist"
	"yaji/internal/model"
	"yaji/internal/registry"
)

// ---------- P1 上传与下载测试辅助 ----------

func shaHex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func shaPrefixed(data []byte) string { return "sha256:" + shaHex(data) }

func errorCode(out map[string]any) string {
	e, _ := out["error"].(map[string]any)
	code, _ := e["code"].(string)
	return code
}

func errorDetails(out map[string]any) map[string]any {
	e, _ := out["error"].(map[string]any)
	d, _ := e["details"].(map[string]any)
	return d
}

// mcpObject 从 MCP 工具成功结果中取 object。
func mcpObject(t *testing.T, out map[string]any) map[string]any {
	t.Helper()
	obj, _ := out["object"].(map[string]any)
	if obj == nil {
		t.Fatalf("MCP 工具结果缺少 object: %+v", out)
	}
	return obj
}

// putRaw 用当前 Cookie 会话 PUT 单文件原始字节。
func (c *testClient) putRaw(rawURL string, data []byte) (int, map[string]any) {
	c.t.Helper()
	status, _, body := c.do(http.MethodPut, rawURL, data, "application/octet-stream", nil)
	out := map[string]any{}
	_ = json.Unmarshal(body, &out)
	return status, out
}

// putPart 用当前 Cookie 会话 PUT 分片原始字节并携带 X-Part-Sha256。
func (c *testClient) putPart(uploadID string, partNo int, data []byte, sha string) (int, map[string]any) {
	c.t.Helper()
	status, _, body := c.do(http.MethodPut,
		"/api/transfers/uploads/"+uploadID+"/parts/"+fmt.Sprint(partNo), data, "application/octet-stream",
		map[string]string{"X-Part-Sha256": sha})
	out := map[string]any{}
	_ = json.Unmarshal(body, &out)
	return status, out
}

// transferRaw 用 Bearer 或 Cookie 客户端之外的裸 HTTP 请求传输字节（模拟传输适配器）。
func transferRaw(t *testing.T, method, rawURL, bearer string, body []byte, headers map[string]string) (int, http.Header, []byte) {
	t.Helper()
	req, err := http.NewRequest(method, rawURL, bytes.NewReader(body))
	if err != nil {
		t.Fatalf("构造传输请求失败: %v", err)
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s 失败: %v", method, rawURL, err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	return resp.StatusCode, resp.Header, data
}

type testDist struct {
	DistSHA256    string
	DistSize      int64
	OwnerUsername string
	Slug          string
}

// persistVersionDist 确保版本已有确定性 tarball，并返回 dist 摘要与下载文件名构成。
//
// task-17 之后 create_version 已真实生成 dist_*；若已有 dist 直接读取（不重复写入，
// 也避免与 PersistVersionArtifacts 的「摘要不可变」冲突）。仅当历史版本缺少 dist 时，
// 才复用 registry 的真实落库原语补生成（不是伪造断言）。
func persistVersionDist(t *testing.T, e *testEnv, workID, versionID string, files map[string][]byte) testDist {
	t.Helper()
	ctx := context.Background()
	work, err := db.One[model.Work](ctx, e.store, `select * from works where id=$1`, workID)
	if err != nil {
		t.Fatalf("读取作品失败: %v", err)
	}
	version, err := db.One[model.WorkVersion](ctx, e.store, `select * from work_versions where id=$1`, versionID)
	if err != nil {
		t.Fatalf("读取版本失败: %v", err)
	}
	// 回填前置：create_work 尚未接入 slug/kind 时（task-17 之前）给测试作品补最小标识，
	// 保证走真实的包名/清单生成路径；已有值不覆盖。
	if work.Slug == nil || strings.TrimSpace(*work.Slug) == "" {
		slug := "it-" + strings.TrimPrefix(versionID, "ver_")
		if len(slug) > 40 {
			slug = slug[:40]
		}
		if _, err := e.store.Exec(ctx, `update works set slug=$2 where id=$1`, workID, slug); err != nil {
			t.Fatalf("回填测试 slug 失败: %v", err)
		}
		work.Slug = &slug
	}
	if work.Kind == nil || strings.TrimSpace(*work.Kind) == "" {
		kind := "doc"
		if _, err := e.store.Exec(ctx, `update works set kind=$2 where id=$1`, workID, kind); err != nil {
			t.Fatalf("回填测试 kind 失败: %v", err)
		}
		work.Kind = &kind
	}
	distSHA := ""
	if version.DistSHA256 != nil {
		distSHA = *version.DistSHA256
	}
	distSize := int64(0)
	if version.DistSize != nil {
		distSize = *version.DistSize
	}
	if distSHA == "" {
		distFiles := make([]dist.File, 0, len(files))
		for path, data := range files {
			distFiles = append(distFiles, dist.File{Path: path, Data: data})
		}
		svc := registry.New(e.cfg, e.store, e.blob)
		var art *registry.VersionArtifacts
		err = e.store.WithTx(ctx, func(tx pgx.Tx) error {
			var perr error
			art, perr = svc.PersistVersionArtifacts(ctx, tx, work, version, distFiles)
			return perr
		})
		if err != nil {
			t.Fatalf("生成确定性 tarball 失败: %v", err)
		}
		distSHA = art.DistSHA256
		distSize = art.DistSize
	}
	var ownerUsername string
	if err := e.store.QueryRow(ctx, `select username from users where id=$1`, work.OwnerID).Scan(&ownerUsername); err != nil {
		t.Fatalf("读取所有者用户名失败: %v", err)
	}
	return testDist{DistSHA256: distSHA, DistSize: distSize, OwnerUsername: ownerUsername, Slug: *work.Slug}
}

// readTarballFile 解出确定性 tarball 中的单个文件内容。
func readTarballFile(t *testing.T, data []byte, path string) []byte {
	t.Helper()
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("下载内容不是 gzip: %v", err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("读取 tarball 失败: %v", err)
		}
		if strings.TrimPrefix(hdr.Name, "./") == path {
			body, _ := io.ReadAll(tr)
			return body
		}
	}
	t.Fatalf("tarball 中缺少文件 %s", path)
	return nil
}

// ---------- 上传：单文件 / 分片 / 续传 / 错误码 ----------

func TestP1UploadSingleChecksumAndReplay(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "单文件上传者")
	data := htmlDoc("单文件上传")

	status, out, _ := owner.json(http.MethodPost, "/api/transfers/uploads", map[string]any{
		"filename": "index.html", "size": len(data), "sha256": shaPrefixed(data),
	}, nil)
	if status != http.StatusCreated {
		t.Fatalf("创建上传任务期望 201，实际 %d：%+v", status, out)
	}
	uploadID, _ := out["uploadId"].(string)
	putURL, _ := out["url"].(string)
	if uploadID == "" || putURL == "" {
		t.Fatalf("上传响应缺少 uploadId/url: %+v", out)
	}
	if mode, _ := out["mode"].(string); mode != "single" {
		t.Fatalf("单文件模式期望 single，实际 %q", mode)
	}
	if out["transportAuth"] != nil {
		t.Fatalf("Cookie 上传不应返回 transportAuth: %+v", out)
	}

	// 摘要不符：同长度错误字节必须 400 checksum_mismatch，且不进入 uploaded。
	wrong := append([]byte{}, data...)
	wrong[0] ^= 0xff
	status, body := owner.putRaw(putURL, wrong)
	if status != http.StatusBadRequest || errorCode(body) != "checksum_mismatch" {
		t.Fatalf("摘要不符期望 400 checksum_mismatch，实际 %d %+v", status, body)
	}
	// 大小不符：400 invalid。
	status, body = owner.putRaw(putURL, data[:len(data)-1])
	if status != http.StatusBadRequest || errorCode(body) != "invalid" {
		t.Fatalf("大小不符期望 400 invalid，实际 %d %+v", status, body)
	}
	// 正确字节：200 uploaded。
	status, body = owner.putRaw(putURL, data)
	if status != http.StatusOK || body["status"] != "uploaded" {
		t.Fatalf("正确上传期望 200 uploaded，实际 %d %+v", status, body)
	}
	if body["sha256"] != shaPrefixed(data) {
		t.Fatalf("上传响应摘要不一致: %+v", body)
	}
	// 同字节重放：200，且不重复写成功审计（§3.3「同字节重试 PUT 不重复写成功审计」）。
	status, body = owner.putRaw(putURL, data)
	if status != http.StatusOK || body["status"] != "uploaded" {
		t.Fatalf("重放上传期望 200 uploaded，实际 %d %+v", status, body)
	}
	var audits int
	if err := e.store.QueryRow(context.Background(),
		`select count(*) from audit where action='transfer.upload_complete' and target_id=$1 and result='success'`, uploadID).Scan(&audits); err != nil {
		t.Fatalf("查询审计失败: %v", err)
	}
	if audits != 1 {
		t.Fatalf("同字节重试不应重复写成功审计，实际 %d 条", audits)
	}
}

func TestP1UploadMultipartResumeAndComplete(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "分片上传者")
	data := bytes.Repeat([]byte("雅集分片内容\n"), (5<<20)/len("雅集分片内容\n")+1)
	partSize := int64(5 << 20)
	part1 := data[:partSize]
	part2 := data[partSize:]

	status, out, _ := owner.json(http.MethodPost, "/api/transfers/uploads", map[string]any{
		"filename": "big.html", "size": len(data), "sha256": shaPrefixed(data),
		"mode": "multipart", "partSize": partSize,
	}, nil)
	if status != http.StatusCreated {
		t.Fatalf("创建分片上传期望 201，实际 %d：%+v", status, out)
	}
	uploadID, _ := out["uploadId"].(string)
	if mode, _ := out["mode"].(string); mode != "multipart" {
		t.Fatalf("期望 multipart，实际 %q", mode)
	}
	if got := int64(out["partCount"].(float64)); got != 2 {
		t.Fatalf("partCount 期望 2，实际 %d", got)
	}
	if got := int64(out["partSize"].(float64)); got != partSize {
		t.Fatalf("partSize 期望 %d，实际 %d", partSize, got)
	}
	tmpl, _ := out["partsUrlTemplate"].(string)
	if !strings.Contains(tmpl, "/parts/{partNo}") || !strings.Contains(tmpl, "token=") {
		t.Fatalf("Cookie 分片上传应返回带票据的分片地址模板: %q", tmpl)
	}

	// 先传第 2 片：验证乱序/断点续传。
	status, body := owner.putPart(uploadID, 2, part2, shaHex(part2))
	if status != http.StatusOK {
		t.Fatalf("上传第 2 片期望 200，实际 %d %+v", status, body)
	}
	if parts := numberList(body["receivedParts"]); len(parts) != 1 || parts[0] != 2 {
		t.Fatalf("receivedParts 期望 [2]，实际 %+v", body["receivedParts"])
	}
	// 状态查询：已收 [2]，缺 [1]。
	status, st, _ := owner.json(http.MethodGet, "/api/transfers/uploads/"+uploadID, nil, nil)
	if status != http.StatusOK {
		t.Fatalf("查询上传状态期望 200，实际 %d %+v", status, st)
	}
	if parts := numberList(st["receivedParts"]); len(parts) != 1 || parts[0] != 2 {
		t.Fatalf("状态 receivedParts 期望 [2]，实际 %+v", st["receivedParts"])
	}
	if parts := numberList(st["missingParts"]); len(parts) != 1 || parts[0] != 1 {
		t.Fatalf("状态 missingParts 期望 [1]，实际 %+v", st["missingParts"])
	}
	// 分片大小不符：400 upload_part_mismatch。
	status, body = owner.putPart(uploadID, 1, part1[:len(part1)-1], shaHex(part1[:len(part1)-1]))
	if status != http.StatusBadRequest || errorCode(body) != "upload_part_mismatch" {
		t.Fatalf("分片大小不符期望 400 upload_part_mismatch，实际 %d %+v", status, body)
	}
	// 分片摘要与头不符：400 upload_part_mismatch。
	status, body = owner.putPart(uploadID, 1, part1, shaHex(part2))
	if status != http.StatusBadRequest || errorCode(body) != "upload_part_mismatch" {
		t.Fatalf("分片摘要不符期望 400 upload_part_mismatch，实际 %d %+v", status, body)
	}
	// 补第 1 片。
	status, body = owner.putPart(uploadID, 1, part1, shaHex(part1))
	if status != http.StatusOK {
		t.Fatalf("上传第 1 片期望 200，实际 %d %+v", status, body)
	}
	// 缺片 complete：先制造缺片场景（删第 2 片记录）→ 409 upload_incomplete。
	if _, err := e.store.Exec(context.Background(), `delete from upload_parts where upload_id=$1 and part_no=2`, uploadID); err != nil {
		t.Fatalf("构造缺片失败: %v", err)
	}
	status, body, _ = owner.json(http.MethodPost, "/api/transfers/uploads/"+uploadID+"/complete",
		map[string]any{"sha256": shaPrefixed(data), "size": len(data)}, nil)
	if status != http.StatusConflict || errorCode(body) != "upload_incomplete" {
		t.Fatalf("缺片 complete 期望 409 upload_incomplete，实际 %d %+v", status, body)
	}
	if missing := numberList(errorDetails(body)["missingParts"]); len(missing) != 1 || missing[0] != 2 {
		t.Fatalf("缺片 details.missingParts 期望 [2]，实际 %+v", errorDetails(body)["missingParts"])
	}
	// 补第 2 片后 complete 总摘要不符：400 upload_part_mismatch。
	owner.putPart(uploadID, 2, part2, shaHex(part2))
	status, body, _ = owner.json(http.MethodPost, "/api/transfers/uploads/"+uploadID+"/complete",
		map[string]any{"sha256": shaPrefixed(part1), "size": len(data)}, nil)
	if status != http.StatusBadRequest || errorCode(body) != "upload_part_mismatch" {
		t.Fatalf("总摘要不符期望 400 upload_part_mismatch，实际 %d %+v", status, body)
	}
	// 正确 complete：200 uploaded。
	status, body, _ = owner.json(http.MethodPost, "/api/transfers/uploads/"+uploadID+"/complete",
		map[string]any{"sha256": shaPrefixed(data), "size": len(data)}, nil)
	if status != http.StatusOK || body["status"] != "uploaded" {
		t.Fatalf("complete 期望 200 uploaded，实际 %d %+v", status, body)
	}
	if body["sha256"] != shaPrefixed(data) {
		t.Fatalf("complete 摘要不一致: %+v", body)
	}
	// 重复 complete：200 重放且不重复写成功审计。
	status, body, _ = owner.json(http.MethodPost, "/api/transfers/uploads/"+uploadID+"/complete",
		map[string]any{"sha256": shaPrefixed(data), "size": len(data)}, nil)
	if status != http.StatusOK || body["status"] != "uploaded" {
		t.Fatalf("重复 complete 期望 200 重放，实际 %d %+v", status, body)
	}
	var audits int
	if err := e.store.QueryRow(context.Background(),
		`select count(*) from audit where action='transfer.upload_complete' and target_id=$1 and result='success'`, uploadID).Scan(&audits); err != nil {
		t.Fatalf("查询审计失败: %v", err)
	}
	if audits != 1 {
		t.Fatalf("重复 complete 不应重复写成功审计，实际 %d 条", audits)
	}
	// 合并后的临时对象必须与整包字节一致，供 create_version 消费。
	upload, err := db.One[model.Upload](context.Background(), e.store, `select * from uploads where id=$1`, uploadID)
	if err != nil {
		t.Fatalf("读取上传行失败: %v", err)
	}
	merged, err := e.blob.Get(context.Background(), upload.StorageKey)
	if err != nil {
		t.Fatalf("读取合并对象失败: %v", err)
	}
	if !bytes.Equal(merged, data) {
		t.Fatalf("合并对象与原始字节不一致")
	}
}

func TestP1UploadExpiredAndCrossSubject(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "上传会话所有者")
	other := e.register(t, "上传会话旁观者")
	data := bytes.Repeat([]byte("expired-part-data"), (5<<20)/len("expired-part-data")+1)
	partSize := int64(5 << 20)

	status, out, _ := owner.json(http.MethodPost, "/api/transfers/uploads", map[string]any{
		"filename": "expired.bin", "size": len(data), "sha256": shaPrefixed(data),
		"mode": "multipart", "partSize": partSize,
	}, nil)
	if status != http.StatusCreated {
		t.Fatalf("创建上传失败: %d %+v", status, out)
	}
	uploadID, _ := out["uploadId"].(string)

	// 不同主体：ID 本身不授权，不泄露上传内容。
	status, body, _ := other.json(http.MethodGet, "/api/transfers/uploads/"+uploadID, nil, nil)
	if status != http.StatusForbidden || body["uploadId"] != nil {
		t.Fatalf("他人查询上传状态期望 403 且不泄露，实际 %d %+v", status, body)
	}
	status, body, _ = other.json(http.MethodPost, "/api/transfers/uploads/"+uploadID+"/complete",
		map[string]any{"sha256": shaPrefixed(data), "size": len(data)}, nil)
	if status != http.StatusForbidden {
		t.Fatalf("他人 complete 期望 403，实际 %d %+v", status, body)
	}
	status, body, _ = other.json(http.MethodPut, "/api/transfers/uploads/"+uploadID+"/parts/1", nil, nil)
	if status >= 200 && status < 300 {
		t.Fatalf("他人上传分片不应成功: %d %+v", status, body)
	}
	// 不存在 ID：404。
	status, body, _ = owner.json(http.MethodGet, "/api/transfers/uploads/up_missing", nil, nil)
	if status != http.StatusNotFound || errorCode(body) != "upload_not_found" {
		t.Fatalf("不存在上传期望 404 upload_not_found，实际 %d %+v", status, body)
	}

	// 过期：PUT 分片与 complete 都应 409 upload_expired。
	if _, err := e.store.Exec(context.Background(), `update uploads set expires_at=now()-interval '1 second' where id=$1`, uploadID); err != nil {
		t.Fatalf("设置过期失败: %v", err)
	}
	status, body = owner.putPart(uploadID, 1, data[:partSize], shaHex(data[:partSize]))
	if status != http.StatusConflict || errorCode(body) != "upload_expired" {
		t.Fatalf("过期上传分片期望 409 upload_expired，实际 %d %+v", status, body)
	}
	status, body, _ = owner.json(http.MethodPost, "/api/transfers/uploads/"+uploadID+"/complete",
		map[string]any{"sha256": shaPrefixed(data), "size": len(data)}, nil)
	if status != http.StatusConflict || errorCode(body) != "upload_expired" {
		t.Fatalf("过期 complete 期望 409 upload_expired，实际 %d %+v", status, body)
	}
	status, body, _ = owner.json(http.MethodGet, "/api/transfers/uploads/"+uploadID, nil, nil)
	if status != http.StatusConflict || errorCode(body) != "upload_expired" {
		t.Fatalf("过期状态查询期望 409 upload_expired，实际 %d %+v", status, body)
	}
}

func TestP1UploadQuotaAndExpiredObjectCleanup(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "上传配额用户")
	ctx := context.Background()

	// 清理：先成功上传一个单文件，再让它过期，然后创建新上传触发机会式清理。
	payload := htmlDoc("待清理上传")
	status, out, _ := owner.json(http.MethodPost, "/api/transfers/uploads", map[string]any{
		"filename": "cleanup.html", "size": len(payload), "sha256": shaPrefixed(payload),
	}, nil)
	if status != http.StatusCreated {
		t.Fatalf("创建清理样例上传失败: %d %+v", status, out)
	}
	cleanupID, _ := out["uploadId"].(string)
	putURL, _ := out["url"].(string)
	if status, body := owner.putRaw(putURL, payload); status != http.StatusOK {
		t.Fatalf("上传清理样例失败: %d %+v", status, body)
	}
	stored, err := db.One[model.Upload](ctx, e.store, `select * from uploads where id=$1`, cleanupID)
	if err != nil {
		t.Fatalf("读取清理样例上传失败: %v", err)
	}
	storageKey := stored.StorageKey
	if _, err := e.blob.Get(ctx, storageKey); err != nil {
		t.Fatalf("上传对象应存在: %v", err)
	}
	if _, err := e.store.Exec(ctx, `update uploads set expires_at=now()-interval '1 second' where id=$1`, cleanupID); err != nil {
		t.Fatalf("设置清理样例过期失败: %v", err)
	}
	// 触发清理：创建新上传。
	if status, out, _ := owner.json(http.MethodPost, "/api/transfers/uploads", map[string]any{
		"filename": "trigger.html", "size": len(payload), "sha256": shaPrefixed(payload),
	}, nil); status != http.StatusCreated {
		t.Fatalf("触发清理的新上传失败: %d %+v", status, out)
	}
	if _, err := e.blob.Get(ctx, storageKey); err == nil {
		t.Fatalf("过期上传的临时对象应已被清理")
	}
	// S-02：清理成功后 uploads 行也删除作为游标进度标记；之后会话为 404 upload_not_found。
	// （清理前仍返回 409 upload_expired，见 TestP1UploadExpiredAndCrossSubject。）
	status, body, _ := owner.json(http.MethodGet, "/api/transfers/uploads/"+cleanupID, nil, nil)
	if status != http.StatusNotFound || errorCode(body) != "upload_not_found" {
		t.Fatalf("S-02：清理后过期会话期望 404 upload_not_found，实际 %d %+v", status, body)
	}

	// 配额：直接写入上限数量的有效上传会话，再创建应 429 rate_limited。
	quota := e.register(t, "上传配额用户二")
	tokenHash := func(i int) string { return fmt.Sprintf("quota-hash-%d-%d", i, len(quota.username)) }
	id := func(i int) string { return fmt.Sprintf("up_quota_%d_%s", i, quota.username) }
	for i := 0; i < 50; i++ {
		if _, err := e.store.Exec(ctx, `insert into uploads(id,owner_id,filename,expected_size,expected_sha256,status,token_hash,storage_key,expires_at,created_at,mode)
			values($1,$2,'quota.bin',4,'sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa',$3,$4,$5,now()+interval '1 hour',now(),'single')`,
			id(i), quota.userID, "pending", tokenHash(i), "tmp/uploads/"+id(i)+"/package"); err != nil {
			t.Fatalf("写入配额夹具失败: %v", err)
		}
	}
	status, body, _ = quota.json(http.MethodPost, "/api/transfers/uploads", map[string]any{
		"filename": "quota.bin", "size": 4, "sha256": "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
	}, nil)
	if status != http.StatusTooManyRequests || errorCode(body) != "rate_limited" {
		t.Fatalf("超额上传期望 429 rate_limited，实际 %d %+v", status, body)
	}
}

// ---------- 下载票据兑换：P1 二次校验 + 确定性 tarball ----------

func TestP1DownloadTicketRevalidatesState(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "下载复核所有者")
	admin := e.register(t, "下载复核管理员")
	e.promoteAdmin(t, admin)
	other := e.register(t, "下载复核旁观者")
	anon := e.newClient()
	anon.t = t

	workID := owner.createWork("下载复核作品", "site")
	html := htmlDoc("下载复核内容")
	v1 := owner.createVersion(workID, "v1.0.0", "index.html", html)
	versionID := v1["id"].(string)
	semver, _ := v1["semver"].(string)
	if semver == "" {
		semver = "1.0.0"
	}
	owner.publish(workID, versionID)
	e.publishPublic(t, owner, admin, workID, versionID)
	d := persistVersionDist(t, e, workID, versionID, map[string][]byte{"index.html": html})
	distSHA := d.DistSHA256
	wantName := d.OwnerUsername + "-" + d.Slug + "-1.0.0.tgz"

	issueTicket := func() string {
		dl := owner.mustStatus(http.StatusOK, http.MethodPost,
			"/api/works/"+workID+"/versions/"+versionID+"/download-ticket", nil)
		if dl["sha256"] != distSHA {
			t.Fatalf("下载票据摘要应为 dist_sha256=%s，实际 %+v", distSHA, dl["sha256"])
		}
		u, _ := dl["url"].(string)
		if u == "" {
			t.Fatalf("下载票据缺少 url: %+v", dl)
		}
		return u
	}
	assertTarball := func(step string) {
		t.Helper()
		status, hdr, data := owner.do(http.MethodGet, issueTicket(), nil, "", nil)
		if status != http.StatusOK {
			t.Fatalf("%s：下载期望 200，实际 %d %s", step, status, data)
		}
		if got := hdr.Get("Content-Type"); !strings.HasPrefix(got, "application/gzip") {
			t.Fatalf("%s：Content-Type 期望 application/gzip，实际 %q", step, got)
		}
		disp := hdr.Get("Content-Disposition")
		if !strings.Contains(disp, wantName) || !strings.Contains(disp, ".tgz") {
			t.Fatalf("%s：下载文件名期望 %s，实际 %q", step, wantName, disp)
		}
		if got := shaHex(data); got != strings.TrimPrefix(distSHA, "sha256:") {
			t.Fatalf("%s：下载字节摘要与 dist_sha256 不一致（%s）", step, got)
		}
		if body := readTarballFile(t, data, "index.html"); !bytes.Equal(body, html) {
			t.Fatalf("%s：tarball 内文件内容不一致", step)
		}
	}
	// 基线：公开作品正常下载。
	assertTarball("公开正常")

	// 归档不撤票据、不禁止兑换。
	owner.mustStatus(http.StatusOK, http.MethodPost, "/api/works/"+workID+"/archive", nil)
	assertTarball("归档后")
	owner.mustStatus(http.StatusOK, http.MethodPost, "/api/works/"+workID+"/unarchive", nil)

	// 下架：旧票据兑换返回 work_taken_down（默认 410）。
	oldTicket := issueTicket()
	td := admin.mustStatus(http.StatusOK, http.MethodPost, "/api/admin/works/"+workID+"/takedown",
		map[string]any{"category": "malware", "internalReason": "下载复核：验证下架后旧票据失效"})
	actionID, _ := td["actionId"].(string)
	if actionID == "" {
		t.Fatalf("下架响应缺少 actionId: %+v", td)
	}
	status, _, data := owner.do(http.MethodGet, oldTicket, nil, "", nil)
	if status != http.StatusGone {
		t.Fatalf("下架后旧票据期望 410，实际 %d", status)
	}
	var errOut map[string]any
	_ = json.Unmarshal(data, &errOut)
	if code := errorCode(errOut); code != "work_taken_down" {
		t.Fatalf("下架后错误码期望 work_taken_down，实际 %q（%s）", code, data)
	}
	// 实例配置 404 时同样返回 work_taken_down。
	e.cfg.TakedownPublicStatus = "404"
	status, _, data = owner.do(http.MethodGet, oldTicket, nil, "", nil)
	if status != http.StatusNotFound {
		t.Fatalf("404 配置下旧票据期望 404，实际 %d", status)
	}
	_ = json.Unmarshal(data, &errOut)
	if code := errorCode(errOut); code != "work_taken_down" {
		t.Fatalf("404 配置下错误码期望 work_taken_down，实际 %q", code)
	}
	e.cfg.TakedownPublicStatus = ""

	// 恢复后旧票据恢复可用（票据未被删除，仍绑定原会话）。
	admin.mustStatus(http.StatusOK, http.MethodPost, "/api/admin/works/"+workID+"/restore",
		map[string]any{"actionId": actionID, "internalReason": "下载复核：恢复作品"})
	assertTarball("恢复后")

	// 版本撤回：旧票据兑换返回 404 version_not_found，不回退。
	owner.mustStatus(http.StatusOK, http.MethodPost,
		"/api/works/"+workID+"/versions/"+versionID+"/withdraw", map[string]any{"reason": "下载复核撤回"})
	status, _, data = owner.do(http.MethodGet, oldTicket, nil, "", nil)
	if status != http.StatusNotFound {
		t.Fatalf("撤回版本旧票据期望 404，实际 %d", status)
	}
	_ = json.Unmarshal(data, &errOut)
	if code := errorCode(errOut); code != "version_not_found" {
		t.Fatalf("撤回版本错误码期望 version_not_found，实际 %q", code)
	}

	// P0-02 分发策略：私有作品不提供分发字节——owner 签发/兑换也 403 download_disabled，
	// 非 owner 统一 404 隐藏存在性；治理读只能看元数据。
	privateWork := owner.createWork("私有下载复核", "site")
	pv := owner.createVersion(privateWork, "v1.0.0", "index.html", html)
	owner.publish(privateWork, pv["id"].(string))
	persistVersionDist(t, e, privateWork, pv["id"].(string), map[string][]byte{"index.html": html})
	status, body, _ := owner.json(http.MethodPost,
		"/api/works/"+privateWork+"/versions/"+pv["id"].(string)+"/download-ticket", nil, nil)
	if status != http.StatusForbidden || errorCode(body) != "download_disabled" {
		t.Fatalf("私有作品 owner 签发下载票据期望 403 download_disabled，实际 %d %+v", status, body)
	}
	status, body, _ = other.json(http.MethodPost,
		"/api/works/"+privateWork+"/versions/"+pv["id"].(string)+"/download-ticket", nil, nil)
	if status != http.StatusNotFound {
		t.Fatalf("私有作品他人签发下载票据期望 404，实际 %d %+v", status, body)
	}

	// allowDownload=false：公开作品对匿名/owner 均 403 download_disabled；Registry dist/files 同策略。
	// 前文已撤回 1.0.0，这里发布一个新的正式版用于分发开关验证。
	v2 := owner.createVersion(workID, "v1.1.0", "index.html", htmlDoc("allowDownload 版本"))
	v2ID, _ := v2["id"].(string)
	v2Semver, _ := v2["semver"].(string)
	if v2ID == "" || v2Semver == "" {
		t.Fatalf("创建 v1.1.0 失败: %+v", v2)
	}
	owner.confirmVersionLegal(workID, v2ID)
	owner.publish(workID, v2ID)
	owner.mustStatus(http.StatusOK, http.MethodPatch, "/api/works/"+workID, map[string]any{"allowDownload": false})
	status, body, _ = owner.json(http.MethodPost,
		"/api/works/"+workID+"/versions/"+v2ID+"/download-ticket", nil, nil)
	if status != http.StatusForbidden || errorCode(body) != "download_disabled" {
		t.Fatalf("allowDownload=false owner 签发下载票据期望 403 download_disabled，实际 %d %+v", status, body)
	}
	regBase := registryPackagePath(t, d.OwnerUsername+"/"+d.Slug) + "/" + v2Semver
	status, hdr, raw := anon.do(http.MethodGet, regBase+"/dist", nil, "", nil)
	var distErr map[string]any
	_ = json.Unmarshal(raw, &distErr)
	if status != http.StatusForbidden || errorCode(distErr) != "download_disabled" {
		t.Fatalf("allowDownload=false Registry dist 期望 403 download_disabled，实际 %d %s", status, raw)
	}
	// P0-02：分发拒绝响应必须 private,no-store（不能被共享缓存复用）。
	if cc := hdr.Get("Cache-Control"); !strings.Contains(cc, "private") || !strings.Contains(cc, "no-store") {
		t.Fatalf("Registry dist 403 Cache-Control 期望 private,no-store，实际 %q", cc)
	}
	status, hdr, raw = anon.do(http.MethodGet, regBase+"/files/index.html", nil, "", nil)
	_ = json.Unmarshal(raw, &distErr)
	if status != http.StatusForbidden || errorCode(distErr) != "download_disabled" {
		t.Fatalf("allowDownload=false Registry files 期望 403 download_disabled，实际 %d %s", status, raw)
	}
	if cc := hdr.Get("Cache-Control"); !strings.Contains(cc, "private") || !strings.Contains(cc, "no-store") {
		t.Fatalf("Registry files 403 Cache-Control 期望 private,no-store，实际 %q", cc)
	}
	owner.mustStatus(http.StatusOK, http.MethodPatch, "/api/works/"+workID, map[string]any{"allowDownload": true})
	if status, _, _ := anon.do(http.MethodGet, regBase+"/dist", nil, "", nil); status != http.StatusOK {
		t.Fatalf("恢复 allowDownload 后 Registry dist 期望 200，实际 %d", status)
	}
}

// ---------- MCP 上传工具：与 HTTP 同语义 ----------

func TestP1MCPUploadTools(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "MCP 上传者")
	const cb = "http://127.0.0.1:53682/callback"
	issuer, _, _ := oauthFlowMCP(t, owner, cb, "yaji:read yaji:publish")
	// 旧字节适配器使用独立实例 API Bearer；MCP token 不能进入 /api 字节入口。
	carrier, _, _ := oauthFlowScope(t, owner, cb, "yaji:read yaji:publish")

	// tools/list 必须包含三个上传工具（契约 §10.9）。
	status, listOut, _ := mcpPost(t, e.origin, issuer, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"})
	if status != http.StatusOK {
		t.Fatalf("tools/list HTTP %d", status)
	}
	result, _ := listOut["result"].(map[string]any)
	items, _ := result["tools"].([]any)
	names := map[string]bool{}
	for _, it := range items {
		if m, ok := it.(map[string]any); ok {
			if n, ok := m["name"].(string); ok {
				names[n] = true
			}
		}
	}
	for _, want := range []string{"yaji_create_upload", "yaji_upload_part", "yaji_complete_upload"} {
		if !names[want] {
			t.Fatalf("tools/list 缺少 %s", want)
		}
	}

	// 单文件：创建 → 传输端 PUT → complete 重放。
	data := htmlDoc("MCP 单文件上传")
	bad, out := mcpCallTool(t, e.origin, issuer, "yaji_create_upload", map[string]any{
		"filename": "index.html", "size": len(data), "sha256": shaPrefixed(data),
	}, "mcp-single-upload-1")
	if bad {
		t.Fatalf("yaji_create_upload 被拒绝: %+v", out)
	}
	upload := mcpObject(t, out)
	uploadID, _ := upload["uploadId"].(string)
	putURL, _ := upload["url"].(string)
	if uploadID == "" || upload["transportAuth"] != "oauth_bearer" {
		t.Fatalf("MCP 上传响应期望 uploadId + transportAuth=oauth_bearer: %+v", upload)
	}
	if !strings.HasSuffix(putURL, "/api/transfers/uploads/"+uploadID) {
		t.Fatalf("MCP 上传地址不是无凭据定位符: %s", putURL)
	}
	if status, _, body := transferRaw(t, http.MethodPut, putURL, carrier, data, map[string]string{"Content-Type": "application/octet-stream"}); status != http.StatusOK {
		t.Fatalf("Agent PUT 上传失败: %d %+v", status, body)
	}
	bad, out = mcpCallTool(t, e.origin, issuer, "yaji_complete_upload", map[string]any{
		"uploadId": uploadID, "sha256": shaPrefixed(data), "size": len(data),
	}, "")
	if bad {
		t.Fatalf("yaji_complete_upload 被拒绝: %+v", out)
	}
	if obj := mcpObject(t, out); obj["status"] != "uploaded" {
		t.Fatalf("MCP complete 期望 uploaded: %+v", obj)
	}

	// 分片：创建 → 取分片指令 → 缺片 complete 失败 → 补片后 complete 成功。
	big := bytes.Repeat([]byte("mcp-multipart-part\n"), (5<<20)/len("mcp-multipart-part\n")+1)
	partSize := int64(5 << 20)
	part1, part2 := big[:partSize], big[partSize:]
	bad, out = mcpCallTool(t, e.origin, issuer, "yaji_create_upload", map[string]any{
		"filename": "big.html", "size": len(big), "sha256": shaPrefixed(big),
		"mode": "multipart", "partSize": partSize,
	}, "mcp-multi-upload-1")
	if bad {
		t.Fatalf("分片 create_upload 被拒绝: %+v", out)
	}
	multi := mcpObject(t, out)
	multiID, _ := multi["uploadId"].(string)
	if multi["mode"] != "multipart" || int64(multi["partCount"].(float64)) != 2 {
		t.Fatalf("分片上传响应不正确: %+v", multi)
	}
	partURL := func(partNo int, chunk []byte) string {
		bad, out := mcpCallTool(t, e.origin, issuer, "yaji_upload_part", map[string]any{
			"uploadId": multiID, "partNo": partNo, "sha256": shaHex(chunk),
		}, "")
		if bad {
			t.Fatalf("yaji_upload_part(%d) 被拒绝: %+v", partNo, out)
		}
		obj := mcpObject(t, out)
		u, _ := obj["url"].(string)
		headers, _ := obj["headers"].(map[string]any)
		if u == "" || obj["transportAuth"] != "oauth_bearer" {
			t.Fatalf("分片指令缺少 url/transportAuth: %+v", obj)
		}
		if hdr, _ := headers["X-Part-Sha256"].(string); hdr != shaHex(chunk) {
			t.Fatalf("分片指令 X-Part-Sha256 期望 %s，实际 %q", shaHex(chunk), hdr)
		}
		return u
	}
	if status, _, body := transferRaw(t, http.MethodPut, partURL(2, part2), carrier, part2,
		map[string]string{"X-Part-Sha256": shaHex(part2)}); status != http.StatusOK {
		t.Fatalf("Agent 上传第 2 片失败: %d %+v", status, body)
	}
	// 缺第 1 片：complete 必须失败且带可执行 nextSteps。
	bad, out = mcpCallTool(t, e.origin, issuer, "yaji_complete_upload", map[string]any{
		"uploadId": multiID, "sha256": shaPrefixed(big), "size": len(big),
	}, "")
	if !bad {
		t.Fatalf("缺片 complete 应失败: %+v", out)
	}
	if code, _ := out["code"].(string); code != "upload_incomplete" {
		t.Fatalf("缺片错误码期望 upload_incomplete，实际 %v", out["code"])
	}
	if steps, _ := out["nextSteps"].([]any); len(steps) == 0 {
		t.Fatalf("缺片 complete 失败必须返回 nextSteps: %+v", out)
	}
	if status, _, body := transferRaw(t, http.MethodPut, partURL(1, part1), carrier, part1,
		map[string]string{"X-Part-Sha256": shaHex(part1)}); status != http.StatusOK {
		t.Fatalf("Agent 上传第 1 片失败: %d %+v", status, body)
	}
	bad, out = mcpCallTool(t, e.origin, issuer, "yaji_complete_upload", map[string]any{
		"uploadId": multiID, "sha256": shaPrefixed(big), "size": len(big),
	}, "mcp-multi-complete-1")
	if bad {
		t.Fatalf("分片 complete 被拒绝: %+v", out)
	}
	if obj := mcpObject(t, out); obj["status"] != "uploaded" {
		t.Fatalf("分片 complete 期望 uploaded: %+v", obj)
	}
	// 他人令牌不能取分片指令（ID/URL 本身不授权）。
	other := e.register(t, "MCP 上传旁观者")
	outsider, _, _ := oauthFlowMCP(t, other, cb, "yaji:read yaji:publish")
	if bad, _ := mcpCallTool(t, e.origin, outsider, "yaji_upload_part", map[string]any{
		"uploadId": multiID, "partNo": 1, "sha256": shaHex(part1),
	}, ""); !bad {
		t.Fatalf("他人取分片指令不应成功")
	}
}

// numberList 把 JSON 数字数组转为 []int64（缺失返回空）。
func numberList(v any) []int64 {
	arr, _ := v.([]any)
	out := make([]int64, 0, len(arr))
	for _, item := range arr {
		if n, ok := item.(float64); ok {
			out = append(out, int64(n))
		}
	}
	return out
}
