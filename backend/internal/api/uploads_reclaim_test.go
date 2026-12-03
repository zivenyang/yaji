package api_test

// AR-3 上传对象回收确定性回归：把「回收认领 / 写入登记 / Blob.Delete」的顺序固定下来，
// 断言两种顺序的最终语义：
//   A. 写入方先提交槽位登记：对象不得被删，槽位与对象保持可消费；
//   B. 回收先持久认领：迟到写入不得登记 slot/不得成为可消费引用，迟到对象最终由
//      有界复扫删除；删除明确失败/结果不明时责任保留、队列可继续推进；
//   C. dry-run 零写；无前台请求时后台复扫仍可推进。
//
// 顺序控制只用测试侧可注入的 storage.Store 包装器（阻塞 Put/Delete）与上传行锁，
// 不改产品代码路径；对象读写走隔离 RustFS。

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"yaji/internal/storage"
	"yaji/internal/uploadgc"
)

// ---------- 可控对象存储 ----------

type reclaimBlob struct {
	storage.Store

	mu         sync.Mutex
	puts       []string
	deletes    map[string]int
	failDelete map[string]error

	putGate    bool
	putEntered chan string
	putRelease chan struct{}
	putDone    chan string

	deleteGate    bool
	deleteEntered chan string
	deleteRelease chan struct{}
	deleteDone    chan string
}

func newReclaimBlob(base storage.Store) *reclaimBlob {
	return &reclaimBlob{
		Store:         base,
		deletes:       map[string]int{},
		failDelete:    map[string]error{},
		putEntered:    make(chan string, 4),
		putRelease:    make(chan struct{}, 1),
		putDone:       make(chan string, 4),
		deleteEntered: make(chan string, 4),
		deleteRelease: make(chan struct{}, 1),
		deleteDone:    make(chan string, 4),
	}
}

func (b *reclaimBlob) Put(ctx context.Context, key string, data []byte, contentType string) error {
	b.mu.Lock()
	b.puts = append(b.puts, key)
	gate := b.putGate
	if gate {
		b.putGate = false
	}
	b.mu.Unlock()
	if gate {
		b.putEntered <- key
		select {
		case <-b.putRelease:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if err := b.Store.Put(ctx, key, data, contentType); err != nil {
		return err
	}
	select {
	case b.putDone <- key:
	default:
	}
	return nil
}

func (b *reclaimBlob) Delete(ctx context.Context, key string) error {
	b.mu.Lock()
	b.deletes[key]++
	gate := b.deleteGate
	if gate {
		b.deleteGate = false
	}
	fail := b.failDelete[key]
	if fail != nil {
		delete(b.failDelete, key)
	}
	b.mu.Unlock()
	if gate {
		b.deleteEntered <- key
		if b.deleteRelease != nil {
			select {
			case <-b.deleteRelease:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	}
	if fail != nil {
		return fail
	}
	if err := b.Store.Delete(ctx, key); err != nil {
		return err
	}
	select {
	case b.deleteDone <- key:
	default:
	}
	return nil
}

func (b *reclaimBlob) ArmPutGate() {
	b.mu.Lock()
	b.putGate = true
	b.mu.Unlock()
}

func (b *reclaimBlob) ArmDeleteGate() {
	b.mu.Lock()
	b.deleteGate = true
	b.mu.Unlock()
}

func (b *reclaimBlob) ReleasePut() {
	b.putRelease <- struct{}{}
}

func (b *reclaimBlob) ReleaseDelete() {
	b.deleteRelease <- struct{}{}
}

func (b *reclaimBlob) FailDelete(key string, err error) {
	b.mu.Lock()
	b.failDelete[key] = err
	b.mu.Unlock()
}

func (b *reclaimBlob) ClearDeleteFailure(key string) {
	b.mu.Lock()
	delete(b.failDelete, key)
	b.mu.Unlock()
}

func (b *reclaimBlob) deleteCount(key string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.deletes[key]
}

func (b *reclaimBlob) putKeys() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]string(nil), b.puts...)
}

// installReclaimBlob 把可控包装器挂到隔离 Server 上，并在测试结束恢复与清台账。
func installReclaimBlob(t *testing.T, e *testEnv) *reclaimBlob {
	t.Helper()
	base, ok := e.srv.Blob.(storage.Store)
	if !ok || base == nil {
		t.Fatal("测试 Server 缺少 Blob")
	}
	wrapped := newReclaimBlob(base)
	e.srv.Blob = wrapped
	t.Cleanup(func() {
		e.srv.Blob = base
		_, _ = e.store.Exec(context.Background(), `delete from upload_orphan_objects`)
	})
	return wrapped
}

// ---------- 原始 HTTP / MCP（可在 goroutine 中安全使用，不使用 t.Fatalf） ----------

type rawResponse struct {
	status int
	body   []byte
	err    error
}

func rawIngressPut(rawURL, token string, body []byte) rawResponse {
	req, err := http.NewRequest(http.MethodPut, rawURL, bytes.NewReader(body))
	if err != nil {
		return rawResponse{err: err}
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("X-Yaji-Transfer-Token", token)
	resp, err := (&http.Client{Timeout: 120 * time.Second}).Do(req)
	if err != nil {
		return rawResponse{err: err}
	}
	defer resp.Body.Close()
	data, rerr := io.ReadAll(resp.Body)
	return rawResponse{status: resp.StatusCode, body: data, err: rerr}
}

func rawMCPTool(origin, token, name string, args map[string]any) (bool, map[string]any, error) {
	payload := map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{"name": name, "arguments": args},
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return false, nil, err
	}
	req, err := http.NewRequest(http.MethodPost, origin+"/mcp", bytes.NewReader(body))
	if err != nil {
		return false, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := (&http.Client{Timeout: 120 * time.Second}).Do(req)
	if err != nil {
		return false, nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return false, nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return false, nil, fmt.Errorf("MCP HTTP %d: %s", resp.StatusCode, truncateRaw(string(data)))
	}
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		return false, nil, fmt.Errorf("MCP 响应无法解析: %w", err)
	}
	res, _ := out["result"].(map[string]any)
	if res == nil {
		return false, nil, fmt.Errorf("MCP 响应缺少 result: %s", truncateRaw(string(data)))
	}
	isErr, _ := res["isError"].(bool)
	structured, _ := res["structuredContent"].(map[string]any)
	if structured == nil {
		return isErr, nil, fmt.Errorf("MCP 响应缺少 structuredContent: %s", truncateRaw(string(data)))
	}
	return isErr, structured, nil
}

func truncateRaw(s string) string {
	if len(s) > 300 {
		return s[:300] + "…"
	}
	return s
}

func reclaimHTTPErrorCode(body []byte) string {
	var out struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	_ = json.Unmarshal(body, &out)
	return out.Error.Code
}

// ---------- 夹具 ----------

type putGrantGrant struct {
	uploadID string
	url      string
	token    string
}

func createPutGrantSingle(t *testing.T, e *testEnv, oauthToken string, data []byte, idem string) putGrantGrant {
	t.Helper()
	bad, created, err := rawMCPTool(e.origin, oauthToken, "yaji_create_upload", map[string]any{
		"filename": "index.html", "size": len(data), "sha256": shaPrefixed(data),
		"mode": "single", "transferMode": "put_grant",
	})
	if err != nil {
		t.Fatalf("创建 put_grant 会话失败: %v", err)
	}
	if bad {
		t.Fatalf("创建 put_grant 会话被拒: %+v", created)
	}
	obj, _ := created["object"].(map[string]any)
	uploadID, _ := obj["uploadId"].(string)
	if uploadID == "" {
		t.Fatalf("创建会话缺少 uploadId: %+v", created)
	}
	bad, grant, err := rawMCPTool(e.origin, oauthToken, "yaji_issue_upload_grant", map[string]any{
		"uploadId": uploadID, "sha256": shaPrefixed(data),
	})
	if err != nil || bad {
		t.Fatalf("签发 PUT 授权失败: err=%v out=%+v", err, grant)
	}
	g := putGrantGrant{uploadID: uploadID}
	grantObj, _ := grant["object"].(map[string]any)
	g.url, _ = grantObj["url"].(string)
	headers, _ := grantObj["headers"].(map[string]any)
	if raw, ok := headers["X-Yaji-Transfer-Token"].(string); ok {
		g.token = raw
	}
	if g.url == "" || g.token == "" {
		t.Fatalf("PUT 授权缺少 url/token: %+v", grant)
	}
	_ = idem
	return g
}

// triggerOrphanRescan 通过一次普通上传创建请求触发 API 有界复扫（与生产前台路径一致）。
func triggerOrphanRescan(e *testEnv, oauthToken string) error {
	// put_grant 创建路径与后台复扫共用同一应用服务（legacy REST 路径只做会话回收），
	// 这里用 put_grant 创建触发一次真实的有界复扫。
	bad, _, err := rawMCPTool(e.origin, oauthToken, "yaji_create_upload", map[string]any{
		"filename": "rescan-trigger.txt", "size": 1,
		"sha256": shaPrefixed([]byte("x")), "mode": "single", "transferMode": "put_grant",
	})
	if err != nil {
		return err
	}
	if bad {
		return errors.New("触发复扫的 create_upload 被业务拒绝")
	}
	return nil
}

func reclaimSlotKey(t *testing.T, e *testEnv, uploadID string) string {
	t.Helper()
	var key string
	if err := e.store.QueryRow(context.Background(),
		`select storage_key from upload_slots where upload_id=$1 and part_no=0`, uploadID).Scan(&key); err != nil {
		t.Fatalf("读取槽位 storage_key 失败: %v", err)
	}
	return key
}

type reclaimLedger struct {
	ClaimedAt  *time.Time
	ClaimToken *string
	Attempts   int
	NextAt     time.Time
	LastError  *string
}

func readReclaimLedger(t *testing.T, e *testEnv, key string) (reclaimLedger, bool) {
	t.Helper()
	var row reclaimLedger
	err := e.store.QueryRow(context.Background(),
		`select claimed_at, claim_token, attempts, next_attempt_at, last_error
		   from upload_orphan_objects where key=$1`, key).
		Scan(&row.ClaimedAt, &row.ClaimToken, &row.Attempts, &row.NextAt, &row.LastError)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return reclaimLedger{}, false
		}
		t.Fatalf("读取责任台账失败: %v", err)
	}
	return row, true
}

func reclaimLedgerCount(t *testing.T, e *testEnv, uploadID, key string) int {
	t.Helper()
	var n int
	if err := e.store.QueryRow(context.Background(),
		`select count(*) from upload_orphan_objects where upload_id=$1 and key=$2`, uploadID, key).Scan(&n); err != nil {
		t.Fatalf("统计责任台账失败: %v", err)
	}
	return n
}

func reclaimSlotCount(t *testing.T, e *testEnv, uploadID string) int {
	t.Helper()
	var n int
	if err := e.store.QueryRow(context.Background(),
		`select count(*) from upload_slots where upload_id=$1`, uploadID).Scan(&n); err != nil {
		t.Fatalf("统计槽位失败: %v", err)
	}
	return n
}

func reclaimObjectExists(t *testing.T, e *testEnv, key string) bool {
	t.Helper()
	_, err := e.blob.Get(context.Background(), key)
	if err == nil {
		return true
	}
	if errors.Is(err, storage.ErrNotFound) {
		return false
	}
	t.Fatalf("读取对象 %q 失败: %v", key, err)
	return false
}

func markLedgerDue(t *testing.T, e *testEnv, key string) {
	t.Helper()
	if _, err := e.store.Exec(context.Background(),
		`update upload_orphan_objects set next_attempt_at=now()-interval '1 minute' where key=$1`, key); err != nil {
		t.Fatalf("将责任台账置为到期失败: %v", err)
	}
}

func waitChan[T any](t *testing.T, ch <-chan T, what string, timeout time.Duration) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(timeout):
		var zero T
		t.Fatalf("等待 %s 超时", what)
		return zero
	}
}

func waitUntil(t *testing.T, what string, timeout time.Duration, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("等待 %s 超时", what)
}

// waitForBlockedRegistration 等待写入方的事务因测试持有 uploads 行锁而在 PG 阻塞。
func waitForBlockedRegistration(t *testing.T, e *testEnv, what string) {
	t.Helper()
	waitUntil(t, what, 15*time.Second, func() bool {
		var n int
		if err := e.store.QueryRow(context.Background(),
			`select count(*) from pg_locks where not granted`).Scan(&n); err != nil {
			return false
		}
		return n > 0
	})
}

// ---------- A：写入方先提交槽位登记，回收不得删除对象 ----------

func TestUploadReclaimRegistrationFirstKeepsCommittedObject(t *testing.T) {
	e := getEnv(t)
	enablePutGrant(t, e, true)
	blob := installReclaimBlob(t, e)
	owner := e.register(t, "AR-3 登记先完成")
	token, _, _ := oauthFlowMCP(t, owner, "http://127.0.0.1:53682/callback", "yaji:read yaji:publish")
	data := htmlDoc("AR-3 registration first")

	g := createPutGrantSingle(t, e, token, data, "ar3-a")
	if resp := rawIngressPut(g.url, g.token, data); resp.err != nil || resp.status != http.StatusOK {
		t.Fatalf("ingress PUT 失败: status=%d err=%v body=%s", resp.status, resp.err, truncateRaw(string(resp.body)))
	}
	key := reclaimSlotKey(t, e, g.uploadID)
	if !reclaimObjectExists(t, e, key) {
		t.Fatalf("登记成功后槽位对象应存在: %s", key)
	}
	// 防御性注入：已提交槽位引用的 key 被错误台账引用且立即到期。回收必须先复核引用。
	if _, err := e.store.Exec(context.Background(),
		`insert into upload_orphan_objects(key,upload_id,created_at,next_attempt_at)
		 values($1,$2,now()-interval '1 hour',now()-interval '1 hour')
		 on conflict (key) do update set next_attempt_at=now()-interval '1 hour'`, key, g.uploadID); err != nil {
		t.Fatalf("注入错误台账失败: %v", err)
	}
	if err := triggerOrphanRescan(e, token); err != nil {
		t.Fatalf("触发复扫失败: %v", err)
	}
	if got := blob.deleteCount(key); got != 0 {
		t.Fatalf("已提交槽位登记的对象不得被回收删除，实际 Delete 调用 %d 次", got)
	}
	if !reclaimObjectExists(t, e, key) {
		t.Fatal("已提交槽位引用的对象被误删")
	}
	if n := reclaimSlotCount(t, e, g.uploadID); n != 1 {
		t.Fatalf("槽位应保持 1 条，实际 %d", n)
	}
	row, ok := readReclaimLedger(t, e, key)
	if !ok {
		t.Fatal("被槽位引用的责任台账不应被回收器销账")
	}
	if row.ClaimedAt != nil {
		t.Fatalf("被引用对象不应被持久认领: claimed_at=%v", row.ClaimedAt)
	}
}

// ---------- B1：回收已认领且 Blob.Delete 未完成时，迟到写入必须被拒 ----------

func TestUploadReclaimClaimBeforeLateRegistrationRejected(t *testing.T) {
	e := getEnv(t)
	enablePutGrant(t, e, true)
	blob := installReclaimBlob(t, e)
	owner := e.register(t, "AR-3 回收先认领")
	token, _, _ := oauthFlowMCP(t, owner, "http://127.0.0.1:53682/callback", "yaji:read yaji:publish")
	data := htmlDoc("AR-3 claim first")

	g := createPutGrantSingle(t, e, token, data, "ar3-b1")
	ctx := context.Background()
	// 持有 uploads 行锁，把写入方固定在「Blob.Put 已完成、槽位登记事务尚未提交」。
	tx, err := e.store.Pool.Begin(ctx)
	if err != nil {
		t.Fatalf("开启测试锁事务失败: %v", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var lockedID string
	if err := tx.QueryRow(ctx, `select id from uploads where id=$1 for update`, g.uploadID).Scan(&lockedID); err != nil {
		t.Fatalf("锁定上传行失败: %v", err)
	}
	// 回收器：认领后 Blob.Delete 阻塞，固定「已认领、删除未完成」窗口。
	blob.ArmDeleteGate()
	writerDone := make(chan rawResponse, 1)
	go func() { writerDone <- rawIngressPut(g.url, g.token, data) }()
	stageKey := waitChan(t, blob.putDone, "写入方 Blob.Put 完成", 30*time.Second)
	waitForBlockedRegistration(t, e, "写入方登记事务阻塞")
	markLedgerDue(t, e, stageKey)

	triggerDone := make(chan error, 1)
	go func() { triggerDone <- triggerOrphanRescan(e, token) }()
	deleteKey := waitChan(t, blob.deleteEntered, "回收器进入 Blob.Delete（认领已提交）", 30*time.Second)
	if deleteKey != stageKey {
		t.Fatalf("回收器删除对象 %q，期望 %q", deleteKey, stageKey)
	}
	// 释放上传行锁：写入方登记事务继续，必须看到持久认领并整体回滚。
	if err := tx.Rollback(ctx); err != nil {
		t.Fatalf("释放测试行锁失败: %v", err)
	}
	resp := waitChan(t, writerDone, "迟到写入响应", 60*time.Second)
	if resp.err != nil {
		t.Fatalf("迟到写入请求失败: %v", resp.err)
	}
	if resp.status != http.StatusConflict {
		t.Fatalf("回收先认领时迟到写入必须 409，实际 %d body=%s", resp.status, truncateRaw(string(resp.body)))
	}
	if code := reclaimHTTPErrorCode(resp.body); code != "upload_object_reclaimed" {
		t.Fatalf("迟到写入错误码应为 upload_object_reclaimed，实际 %q body=%s", code, truncateRaw(string(resp.body)))
	}
	if n := reclaimSlotCount(t, e, g.uploadID); n != 0 {
		t.Fatalf("迟到写入不得登记槽位，实际 %d 条", n)
	}
	var consumed *time.Time
	if err := e.store.QueryRow(ctx, `select consumed_at from upload_grants where upload_id=$1`, g.uploadID).Scan(&consumed); err != nil {
		t.Fatalf("读取 PUT 授权失败: %v", err)
	}
	if consumed != nil {
		t.Fatal("迟到写入失败后 PUT 授权不应被标记已消费（允许同授权重试/重签）")
	}
	// 放弃的写入方已把删除责任交还复扫：旧认领令牌不能销账。
	blob.ReleaseDelete()
	if err := waitChan(t, triggerDone, "回收器完成", 60*time.Second); err != nil {
		t.Fatalf("触发复扫的请求失败: %v", err)
	}
	row, ok := readReclaimLedger(t, e, stageKey)
	if !ok {
		t.Fatal("迟到对象责任应被重建，等待有界复扫")
	}
	if row.ClaimedAt != nil {
		t.Fatalf("迟到写入失败后不得保留认领: claimed_at=%v", row.ClaimedAt)
	}
	if err := triggerOrphanRescan(e, token); err != nil {
		t.Fatalf("再次触发复扫失败: %v", err)
	}
	if n := reclaimLedgerCount(t, e, g.uploadID, stageKey); n != 0 {
		t.Fatalf("迟到对象责任应由有界复扫销账，实际 %d 条", n)
	}
	if reclaimObjectExists(t, e, stageKey) {
		t.Fatal("迟到对象最终应被删除")
	}
}

// ---------- B2：迟到字节在回收完全结束之后才落盘，由有界复扫删除 ----------

func TestUploadReclaimLateObjectTrackedAndRescanned(t *testing.T) {
	e := getEnv(t)
	enablePutGrant(t, e, true)
	blob := installReclaimBlob(t, e)
	owner := e.register(t, "AR-3 迟到对象复扫")
	token, _, _ := oauthFlowMCP(t, owner, "http://127.0.0.1:53682/callback", "yaji:read yaji:publish")
	data := htmlDoc("AR-3 late object")

	g := createPutGrantSingle(t, e, token, data, "ar3-b2")
	// 写入方慢写：Blob.Put 在真正落盘前阻塞，此时责任台账已登记。
	blob.ArmPutGate()
	writerDone := make(chan rawResponse, 1)
	go func() { writerDone <- rawIngressPut(g.url, g.token, data) }()
	stageKey := waitChan(t, blob.putEntered, "写入方进入慢 Blob.Put", 30*time.Second)
	markLedgerDue(t, e, stageKey)
	// 回收先完整结束：认领、删除（对象尚未落盘）、销账。
	if err := triggerOrphanRescan(e, token); err != nil {
		t.Fatalf("触发回收失败: %v", err)
	}
	if n := reclaimLedgerCount(t, e, g.uploadID, stageKey); n != 0 {
		t.Fatalf("回收应先完成销账，实际仍剩 %d 条", n)
	}
	// 迟到字节此时才落盘；登记事务必须发现责任台账已被回收并拒绝提交引用。
	blob.ReleasePut()
	resp := waitChan(t, writerDone, "迟到写入响应", 60*time.Second)
	if resp.err != nil {
		t.Fatalf("迟到写入请求失败: %v", resp.err)
	}
	if resp.status != http.StatusConflict || reclaimHTTPErrorCode(resp.body) != "upload_object_reclaimed" {
		t.Fatalf("回收先完成后迟到写入必须 409 upload_object_reclaimed，实际 %d body=%s",
			resp.status, truncateRaw(string(resp.body)))
	}
	if n := reclaimSlotCount(t, e, g.uploadID); n != 0 {
		t.Fatalf("迟到写入不得登记槽位，实际 %d 条", n)
	}
	if !reclaimObjectExists(t, e, stageKey) {
		t.Fatal("迟到字节已落盘，应作为孤儿对象被追踪")
	}
	if n := reclaimLedgerCount(t, e, g.uploadID, stageKey); n != 1 {
		t.Fatalf("迟到对象必须重建责任行，实际 %d 条", n)
	}
	if err := triggerOrphanRescan(e, token); err != nil {
		t.Fatalf("触发迟到对象复扫失败: %v", err)
	}
	if reclaimObjectExists(t, e, stageKey) {
		t.Fatal("迟到对象最终应被有界复扫删除")
	}
	if n := reclaimLedgerCount(t, e, g.uploadID, stageKey); n != 0 {
		t.Fatalf("迟到对象责任应被销账，实际 %d 条", n)
	}
}

// ---------- B3：删除明确失败/结果不明保留责任，恢复后可继续推进 ----------

func TestUploadReclaimDeleteFailureKeepsResponsibility(t *testing.T) {
	cases := []struct {
		name   string
		delErr error
		marker string
	}{
		{name: "明确失败", delErr: errors.New("synthetic object store failure: connection reset by peer"), marker: "connection reset"},
		{name: "结果不明", delErr: fmt.Errorf("synthetic delete timeout: %w", context.DeadlineExceeded), marker: "synthetic delete timeout"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := getEnv(t)
			enablePutGrant(t, e, true)
			blob := installReclaimBlob(t, e)
			owner := e.register(t, "AR-3 删除失败 "+tc.name)
			token, _, _ := oauthFlowMCP(t, owner, "http://127.0.0.1:53682/callback", "yaji:read yaji:publish")
			data := htmlDoc("AR-3 delete failure " + tc.name)
			g := createPutGrantSingle(t, e, token, data, "ar3-b3-"+tc.name)
			key := storage.TmpUploadKey(g.uploadID, "orphan-"+tc.name)
			if err := e.blob.Put(context.Background(), key, []byte("orphan"), "application/octet-stream"); err != nil {
				t.Fatalf("写入合成孤儿对象失败: %v", err)
			}
			if _, err := e.store.Exec(context.Background(),
				`insert into upload_orphan_objects(key,upload_id,created_at,next_attempt_at)
				 values($1,$2,now()-interval '1 hour',now()-interval '1 hour')`, key, g.uploadID); err != nil {
				t.Fatalf("登记合成孤儿责任失败: %v", err)
			}
			blob.FailDelete(key, tc.delErr)
			if err := triggerOrphanRescan(e, token); err != nil {
				t.Fatalf("触发复扫失败: %v", err)
			}
			row, ok := readReclaimLedger(t, e, key)
			if !ok {
				t.Fatal("删除失败/结果不明不得销账")
			}
			if row.Attempts < 1 {
				t.Fatalf("失败后退避次数应增加，实际 attempts=%d", row.Attempts)
			}
			if row.ClaimedAt != nil || row.ClaimToken != nil {
				t.Fatalf("删除失败后应清除认领以便重试: claimed_at=%v token=%v", row.ClaimedAt, row.ClaimToken)
			}
			if !row.NextAt.After(time.Now().UTC().Add(-time.Minute)) {
				t.Fatalf("失败后应有退避时间，next_attempt_at=%v", row.NextAt)
			}
			if row.LastError == nil || !strings.Contains(*row.LastError, tc.marker) {
				t.Fatalf("失败原因应记录到台账: %v", row.LastError)
			}
			if !reclaimObjectExists(t, e, key) {
				t.Fatal("删除失败后对象仍应存在并保留责任")
			}
			// 退避期内不重复删除（避免风暴）：直接复扫时该行仍未到期。
			if err := triggerOrphanRescan(e, token); err != nil {
				t.Fatalf("退避期复扫失败: %v", err)
			}
			if row2, ok := readReclaimLedger(t, e, key); !ok || row2.Attempts != row.Attempts {
				t.Fatalf("退避期内不应再次尝试删除: before=%+v after=%+v", row, row2)
			}
			// 依赖恢复且退避到期：队列继续推进并销账。
			if _, err := e.store.Exec(context.Background(),
				`update upload_orphan_objects set next_attempt_at=now()-interval '1 minute' where key=$1`, key); err != nil {
				t.Fatalf("提前到期失败: %v", err)
			}
			if err := triggerOrphanRescan(e, token); err != nil {
				t.Fatalf("恢复后复扫失败: %v", err)
			}
			if n := reclaimLedgerCount(t, e, g.uploadID, key); n != 0 {
				t.Fatalf("恢复后责任应销账，实际 %d 条", n)
			}
			if reclaimObjectExists(t, e, key) {
				t.Fatal("恢复后孤儿对象应被删除")
			}
		})
	}
}

// ---------- C1：dry-run 全程零写 ----------

func TestUploadReclaimDryRunZeroWrite(t *testing.T) {
	e := getEnv(t)
	enablePutGrant(t, e, true)
	blob := installReclaimBlob(t, e)
	owner := e.register(t, "AR-3 dry-run")
	token, _, _ := oauthFlowMCP(t, owner, "http://127.0.0.1:53682/callback", "yaji:read yaji:publish")
	data := htmlDoc("AR-3 dry run")
	g := createPutGrantSingle(t, e, token, data, "ar3-c1")
	key := storage.TmpUploadKey(g.uploadID, "orphan-dry-run")
	if err := e.blob.Put(context.Background(), key, []byte("orphan"), "application/octet-stream"); err != nil {
		t.Fatalf("写入合成孤儿对象失败: %v", err)
	}
	if _, err := e.store.Exec(context.Background(),
		`insert into upload_orphan_objects(key,upload_id,created_at,next_attempt_at)
		 values($1,$2,now()-interval '1 hour',now()-interval '1 hour')`, key, g.uploadID); err != nil {
		t.Fatalf("登记合成孤儿责任失败: %v", err)
	}
	reclaimer := &uploadgc.Reclaimer{Store: e.store, Blob: blob}
	res, err := reclaimer.Run(context.Background(), uploadgc.Options{DryRun: true, Limit: 10})
	if err != nil {
		t.Fatalf("dry-run 失败: %v", err)
	}
	if !res.DryRun || res.Candidates < 1 {
		t.Fatalf("dry-run 应统计到候选且不执行: %+v", res)
	}
	row, ok := readReclaimLedger(t, e, key)
	if !ok || row.ClaimedAt != nil || row.Attempts != 0 {
		t.Fatalf("dry-run 不得认领/写台账: %+v ok=%v", row, ok)
	}
	if got := blob.deleteCount(key); got != 0 {
		t.Fatalf("dry-run 不得删除对象，实际 Delete %d 次", got)
	}
	if !reclaimObjectExists(t, e, key) {
		t.Fatal("dry-run 不得删除对象")
	}
	// 对照：非 dry-run 使用同一谓词，能够真正推进。
	if _, err := reclaimer.Run(context.Background(), uploadgc.Options{Limit: 10}); err != nil {
		t.Fatalf("execute 复扫失败: %v", err)
	}
	if reclaimObjectExists(t, e, key) {
		t.Fatal("execute 复扫应删除孤儿对象")
	}
	if n := reclaimLedgerCount(t, e, g.uploadID, key); n != 0 {
		t.Fatalf("execute 复扫应销账，实际 %d 条", n)
	}
}

// ---------- C2：无前台请求时后台复扫仍能推进 ----------

func TestUploadReclaimBackgroundAdvancesWithoutFrontendRequests(t *testing.T) {
	e := getEnv(t)
	enablePutGrant(t, e, true)
	installReclaimBlob(t, e)
	owner := e.register(t, "AR-3 后台推进")
	token, _, _ := oauthFlowMCP(t, owner, "http://127.0.0.1:53682/callback", "yaji:read yaji:publish")
	data := htmlDoc("AR-3 background")
	g := createPutGrantSingle(t, e, token, data, "ar3-c2")
	key := storage.TmpUploadKey(g.uploadID, "orphan-background")
	if err := e.blob.Put(context.Background(), key, []byte("orphan"), "application/octet-stream"); err != nil {
		t.Fatalf("写入合成孤儿对象失败: %v", err)
	}
	if _, err := e.store.Exec(context.Background(),
		`insert into upload_orphan_objects(key,upload_id,created_at,next_attempt_at)
		 values($1,$2,now()-interval '1 hour',now()-interval '1 hour')`, key, g.uploadID); err != nil {
		t.Fatalf("登记合成孤儿责任失败: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		e.srv.RunUploadLifecycleEvery(ctx, 50*time.Millisecond)
	}()
	// 不再发送任何前台请求：仅靠后台 ticker 推进复扫。
	waitUntil(t, "无前台请求时后台复扫推进", 10*time.Second, func() bool {
		return !reclaimObjectExists(t, e, key) && reclaimLedgerCount(t, e, g.uploadID, key) == 0
	})
	cancel()
	waitChan(t, done, "后台复扫停止", 10*time.Second)
	if n := reclaimLedgerCount(t, e, g.uploadID, key); n != 0 {
		t.Fatalf("后台复扫应销账，实际 %d 条", n)
	}
}

// hangDeleteBlob 模拟对象存储删除调用悬挂：只有 ctx 截止才返回。
type hangDeleteBlob struct {
	storage.Store
}

func (b hangDeleteBlob) Delete(ctx context.Context, key string) error {
	<-ctx.Done()
	return ctx.Err()
}

// TestUploadReclaimDeleteTimeoutBounded 覆盖「删除结果不明」的有界处理：单对象删除 I/O
// 有超时，超时后 attempts+1、认领清除、退避记录 last_error；故障解除后同一复扫推进销账，
// 不需要等 5 分钟认领租约、也不丢失责任。
func TestUploadReclaimDeleteTimeoutBounded(t *testing.T) {
	e := getEnv(t)
	enablePutGrant(t, e, true)
	owner := e.register(t, "AR-3 删除超时")
	token, _, _ := oauthFlowMCP(t, owner, "http://127.0.0.1:53682/callback", "yaji:read yaji:publish")
	data := htmlDoc("AR-3 delete timeout")
	g := createPutGrantSingle(t, e, token, data, "ar3-timeout")
	ctx := context.Background()
	key := storage.TmpUploadKey(g.uploadID, "orphan-timeout")
	if err := e.blob.Put(ctx, key, []byte("orphan"), "application/octet-stream"); err != nil {
		t.Fatalf("写入合成孤儿对象失败: %v", err)
	}
	if _, err := e.store.Exec(ctx,
		`insert into upload_orphan_objects(key,upload_id,created_at,next_attempt_at)
		 values($1,$2,now()-interval '1 hour',now()-interval '1 hour')`, key, g.uploadID); err != nil {
		t.Fatalf("登记合成孤儿责任失败: %v", err)
	}
	t.Cleanup(func() { _, _ = e.store.Exec(context.Background(), `delete from upload_orphan_objects`) })
	start := time.Now()
	res, err := (&uploadgc.Reclaimer{Store: e.store, Blob: hangDeleteBlob{Store: e.blob}}).
		Run(ctx, uploadgc.Options{Limit: 10, DeleteTimeout: 300 * time.Millisecond})
	elapsed := time.Since(start)
	if err == nil {
		t.Fatalf("删除超时必须按失败处理并保留责任，实际 res=%+v", res)
	}
	if elapsed > 15*time.Second {
		t.Fatalf("单对象删除未在注入超时附近返回，实际耗时 %v", elapsed)
	}
	row, ok := readReclaimLedger(t, e, key)
	if !ok {
		t.Fatal("删除超时不得销账")
	}
	if row.Attempts < 1 || row.ClaimedAt != nil || row.ClaimToken != nil {
		t.Fatalf("删除超时后应 attempts+1 且清除认领: %+v", row)
	}
	if row.LastError == nil || !strings.Contains(strings.ToLower(*row.LastError), "deadline") {
		t.Fatalf("last_error 应记录超时原因: %v", row.LastError)
	}
	if !row.NextAt.After(time.Now().UTC()) {
		t.Fatalf("删除超时后应退避再试，next_attempt_at=%v", row.NextAt)
	}
	if !reclaimObjectExists(t, e, key) {
		t.Fatal("删除超时（结果不明）不得假定对象已删除")
	}
	// 故障解除 + 退避到期：同一复扫规则继续推进并销账。
	if _, err := e.store.Exec(ctx,
		`update upload_orphan_objects set next_attempt_at=now()-interval '1 minute' where key=$1`, key); err != nil {
		t.Fatalf("提前到期失败: %v", err)
	}
	if _, err := (&uploadgc.Reclaimer{Store: e.store, Blob: e.blob}).Run(ctx, uploadgc.Options{Limit: 10}); err != nil {
		t.Fatalf("恢复后复扫失败: %v", err)
	}
	if reclaimObjectExists(t, e, key) {
		t.Fatal("恢复后孤儿对象应被删除")
	}
	if n := reclaimLedgerCount(t, e, g.uploadID, key); n != 0 {
		t.Fatalf("恢复后责任应销账，实际 %d 条", n)
	}
}
