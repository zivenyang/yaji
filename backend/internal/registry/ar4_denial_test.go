package registry_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"yaji/internal/storage"
)

// TestRegistryFileDenialPrecedesObjectRead 是 AR-4 多入口拒绝语义的确定性回归：
// Registry 文件正文必须先按当前分发策略判定，再读取对象存储。
//
// 旧实现先读对象后判策略：当版本已关下载/隔离而对象又恰好缺失时，会返回
// 500 internal（泄露对象状态）而不是策略拒绝；并且会在拒绝前从对象存储读取私有字节。
// 本用例通过删除真实对象复现该顺序问题，断言：
//  1. 关下载（allowDownload=false）→ 403 download_disabled + private,no-store，
//     即使对象缺失也不得返回 500/404/旧字节；
//  2. 重新允许下载后，对象缺失才暴露为对象错误（500 + private,no-store，不进入公共缓存）；
//  3. 版本隔离（quarantined）→ 404 version_not_found，同样先于对象读取。
func TestRegistryFileDenialPrecedesObjectRead(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	// 基线：公开可分发版本的文件正文可读。
	basePath := f.pkgPath() + "/1.0.0/files/"
	resp, body := f.get(t, basePath+"SKILL.md", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("基线文件正文状态=%d body=%s", resp.StatusCode, body)
	}
	if cc := resp.Header.Get("Cache-Control"); !strings.Contains(cc, "public") {
		t.Fatalf("基线匿名文件正文 Cache-Control=%q，期望公共短缓存", cc)
	}

	// 删除 references/format.md 的对象，模拟对象缺失/损坏；保留版本元数据。
	var targetSHA string
	for i := range f.files {
		if f.files[i].Path == "references/format.md" {
			targetSHA = f.files[i].SHA256
		}
	}
	if targetSHA == "" {
		t.Fatal("fixture 缺少 references/format.md")
	}
	key, ok := storage.BlobKey(targetSHA)
	if !ok {
		t.Fatalf("非法对象摘要 %q", targetSHA)
	}
	if err := f.blob.Delete(ctx, key); err != nil {
		t.Fatalf("删除测试对象失败: %v", err)
	}

	// 1) 关下载：策略拒绝必须优先于对象读取。
	if _, err := f.store.Exec(ctx, `update works set allow_download=false where id=$1`, f.work.ID); err != nil {
		t.Fatalf("关闭下载失败: %v", err)
	}
	resp, body = f.get(t, basePath+"references/format.md", nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("关下载且对象缺失时状态=%d body=%s，期望 403 download_disabled（策略先于对象读取）", resp.StatusCode, body)
	}
	var payload struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &payload); err != nil || payload.Error.Code != "download_disabled" {
		t.Fatalf("关下载错误码不正确: body=%s err=%v", body, err)
	}
	if cc := resp.Header.Get("Cache-Control"); !strings.Contains(cc, "private") || !strings.Contains(cc, "no-store") {
		t.Fatalf("关下载拒绝响应 Cache-Control=%q，期望 private,no-store", cc)
	}
	if strings.Contains(resp.Header.Get("Cache-Control"), "public") {
		t.Fatalf("关下载拒绝响应不得带公共缓存头: %q", resp.Header.Get("Cache-Control"))
	}

	// 2) 重新允许下载：策略通过后才暴露对象缺失错误，且仍是私有 no-store。
	if _, err := f.store.Exec(ctx, `update works set allow_download=true where id=$1`, f.work.ID); err != nil {
		t.Fatalf("恢复下载失败: %v", err)
	}
	resp, body = f.get(t, basePath+"references/format.md", nil)
	if resp.StatusCode != http.StatusInternalServerError {
		t.Fatalf("允许下载且对象缺失时状态=%d body=%s，期望 500（对象错误）", resp.StatusCode, body)
	}
	if cc := resp.Header.Get("Cache-Control"); !strings.Contains(cc, "private") || !strings.Contains(cc, "no-store") {
		t.Fatalf("对象错误 Cache-Control=%q，期望 private,no-store", cc)
	}

	// 3) 版本隔离：匿名视角 404 version_not_found（先于对象读取与对象错误）。
	if _, err := f.store.Exec(ctx, `update work_versions set status='quarantined' where id=$1`, f.version.ID); err != nil {
		t.Fatalf("隔离版本失败: %v", err)
	}
	resp, body = f.get(t, basePath+"SKILL.md", nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("隔离版本文件状态=%d body=%s，期望 404 version_not_found", resp.StatusCode, body)
	}
	if err := json.Unmarshal(body, &payload); err != nil || payload.Error.Code != "version_not_found" {
		t.Fatalf("隔离版本错误码不正确: body=%s err=%v", body, err)
	}
	if cc := resp.Header.Get("Cache-Control"); !strings.Contains(cc, "private") || !strings.Contains(cc, "no-store") {
		t.Fatalf("隔离版本拒绝 Cache-Control=%q，期望 private,no-store", cc)
	}
}

// TestRegistryAliasRedirectPrivateNoStore 是 AR-4 别名缓存语义回归：Registry 别名
// 重定向是导航响应而非公开字节/元数据表示，必须 private,no-store，不得被共享缓存
// 按其 30s 公共 TTL 缓存（与包 API 别名重定向一致）。
func TestRegistryAliasRedirectPrivateNoStore(t *testing.T) {
	f := newFixture(t)
	oldSlug := "old-" + f.nonce
	if _, err := f.store.Exec(context.Background(), `insert into work_slug_aliases(owner_id,old_slug,work_id,created_at,expires_at)
		values($1,$2,$3,now(),now()+interval '1 day')`, f.user.ID, oldSlug, f.work.ID); err != nil {
		t.Fatalf("插入别名失败: %v", err)
	}
	resp, body := f.get(t, "/api/registry/packages/"+f.user.Username+"/"+oldSlug, nil)
	if resp.StatusCode != http.StatusPermanentRedirect {
		t.Fatalf("别名 status=%d body=%s，期望 308", resp.StatusCode, body)
	}
	if cc := resp.Header.Get("Cache-Control"); cc != "private, no-store" {
		t.Fatalf("Registry 别名 308 Cache-Control=%q，期望 private, no-store", cc)
	}
	if loc := resp.Header.Get("Location"); !strings.Contains(loc, "/"+*f.work.Slug) {
		t.Fatalf("Location=%q 未指向 canonical slug %q", loc, *f.work.Slug)
	}
}
