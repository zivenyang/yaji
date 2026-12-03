package api_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"yaji/internal/storage"
)

// TestAR4ByteErrorCacheHeadersAndObjectIntegrity 是 AR-4 多入口共享缓存的确定性回归：
//
//  1. 公开字节成功表示可公共短缓存；对象缺失/损坏时源站必须返回 500 且
//     Cache-Control: private, no-store（不能沿用此前匿名元数据的 public, max-age）；
//  2. 恢复对象后同一 URL 立即恢复 200 + 公共缓存头（不残留旧错误表示）；
//  3. works 文件正文对象损坏必须 500/private,no-store，而不是 404 + public；
//  4. 别名 308 重定向不得沿用公共缓存头（private,no-store）。
//
// 共享缓存（nginx）是否真正不缓存依赖上述源站头；矩阵脚本在真实 TLS+proxy_cache
// 夹具中另行断言实际 HIT/MISS。
func TestAR4ByteErrorCacheHeadersAndObjectIntegrity(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "AR4 所有者")
	admin := e.register(t, "AR4 管理员")
	e.promoteAdmin(t, admin)
	anon := e.newClient()
	anon.t = t

	workID := owner.createWork("AR4 缓存头作品", "site")
	version := owner.createVersion(workID, "v1.0.0", "index.html", htmlDoc("AR4 cache"))
	versionID, _ := version["id"].(string)
	e.publishPublic(t, owner, admin, workID, versionID)

	status, detail := owner.getWork(workID, versionID)
	if status != http.StatusOK {
		t.Fatalf("读取作品失败: %d", status)
	}
	work, _ := detail["work"].(map[string]any)
	versionBody, _ := detail["version"].(map[string]any)
	pkg, _ := work["packageName"].(string)
	dist, _ := versionBody["dist"].(map[string]any)
	distSHA, _ := dist["sha256"].(string)
	distSize, _ := dist["size"].(float64)
	if pkg == "" || distSHA == "" || distSize <= 0 {
		t.Fatalf("缺少 package/dist 信息: pkg=%q dist=%+v", pkg, dist)
	}
	ownerName, slug, ok := strings.Cut(strings.TrimPrefix(pkg, "@"), "/")
	if !ok {
		t.Fatalf("非法 packageName: %q", pkg)
	}
	distPath := "/api/packages/" + ownerName + "/" + slug + "/1.0.0/dist"

	// 基线：公开 dist 200 + public,max-age=60。
	status, header, distBytes := anon.do(http.MethodGet, distPath, nil, "", nil)
	if status != http.StatusOK || header.Get("Cache-Control") != "public, max-age=60, must-revalidate" {
		t.Fatalf("基线 dist status=%d cc=%q", status, header.Get("Cache-Control"))
	}
	if got := sha256Hex(distBytes); got != bareDigest(distSHA) || int64(len(distBytes)) != int64(distSize) {
		t.Fatalf("基线 dist 字节不符: %s/%d", got, len(distBytes))
	}

	key, ok := storage.BlobKey(distSHA)
	if !ok {
		t.Fatalf("非法 dist 摘要: %s", distSHA)
	}
	corrupt := append([]byte(nil), distBytes...)
	corrupt[0] ^= 0xFF
	if err := e.blob.Put(context.Background(), key, corrupt, "application/gzip"); err != nil {
		t.Fatalf("写入损坏对象失败: %v", err)
	}
	// 损坏对象 → 500 + private,no-store（重复请求也不得出现 public/旧字节）。
	for i := 0; i < 2; i++ {
		status, header, body := anon.do(http.MethodGet, distPath, nil, "", nil)
		if status != http.StatusInternalServerError {
			t.Fatalf("损坏对象 dist 第 %d 次 status=%d body=%s", i+1, status, body)
		}
		if cc := header.Get("Cache-Control"); cc != "private, no-store" {
			t.Fatalf("损坏对象 dist Cache-Control=%q，期望 private, no-store", cc)
		}
		if strings.Contains(string(body), string(distBytes[:2])) {
			t.Fatalf("错误响应不得包含旧包字节")
		}
	}
	// 恢复对象 → 立即 200 + public60 + 原字节。
	if err := e.blob.Put(context.Background(), key, distBytes, "application/gzip"); err != nil {
		t.Fatalf("恢复对象失败: %v", err)
	}
	status, header, restored := anon.do(http.MethodGet, distPath, nil, "", nil)
	if status != http.StatusOK || header.Get("Cache-Control") != "public, max-age=60, must-revalidate" {
		t.Fatalf("恢复对象后 dist status=%d cc=%q", status, header.Get("Cache-Control"))
	}
	if sha256Hex(restored) != bareDigest(distSHA) {
		t.Fatalf("恢复对象后 dist 字节不符")
	}

	// works 文件正文：对象损坏必须 500 + private,no-store（path 缺失才是 404）。
	regPath := "/api/registry/packages/" + ownerName + "/" + slug + "/1.0.0"
	status, _, manifestRaw := anon.do(http.MethodGet, regPath, nil, "", nil)
	if status != http.StatusOK {
		t.Fatalf("读取 manifest 失败: %d %s", status, manifestRaw)
	}
	var manifest struct {
		Files []struct {
			Path   string `json:"path"`
			SHA256 string `json:"sha256"`
			Size   int64  `json:"size"`
		} `json:"files"`
	}
	if err := json.Unmarshal(manifestRaw, &manifest); err != nil || len(manifest.Files) == 0 {
		t.Fatalf("解析 manifest 失败: %v %s", err, manifestRaw)
	}
	var fileSHA string
	for _, f := range manifest.Files {
		if f.Path == "index.html" {
			fileSHA = f.SHA256
		}
	}
	if fileSHA == "" {
		t.Fatalf("manifest 缺少 index.html: %s", manifestRaw)
	}
	fileKey, ok := storage.BlobKey(fileSHA)
	if !ok {
		t.Fatalf("非法文件摘要: %s", fileSHA)
	}
	fileBytes, err := e.blob.Get(context.Background(), fileKey)
	if err != nil {
		t.Fatalf("读取文件对象失败: %v", err)
	}
	badFile := append([]byte(nil), fileBytes...)
	badFile[0] ^= 0xFF
	if err := e.blob.Put(context.Background(), fileKey, badFile, "text/html; charset=utf-8"); err != nil {
		t.Fatalf("写入损坏文件对象失败: %v", err)
	}
	worksFile := "/api/works/" + workID + "/versions/" + versionID + "/file?path=index.html"
	status, header, _ = anon.do(http.MethodGet, worksFile, nil, "", nil)
	if status != http.StatusInternalServerError || header.Get("Cache-Control") != "private, no-store" {
		t.Fatalf("损坏文件对象 works 正文 status=%d cc=%q，期望 500 + private, no-store",
			status, header.Get("Cache-Control"))
	}
	if err := e.blob.Put(context.Background(), fileKey, fileBytes, "text/html; charset=utf-8"); err != nil {
		t.Fatalf("恢复文件对象失败: %v", err)
	}
	status, header, body := anon.do(http.MethodGet, worksFile, nil, "", nil)
	if status != http.StatusOK || header.Get("Cache-Control") != "public, max-age=30, must-revalidate" {
		t.Fatalf("恢复文件对象后 works 正文 status=%d cc=%q body=%s", status, header.Get("Cache-Control"), body)
	}
	if !strings.Contains(string(body), "AR4 cache") {
		t.Fatalf("恢复后 works 正文内容不符: %s", body)
	}

	// 别名 308：不沿用公共缓存头（private,no-store），避免共享缓存缓存重定向。
	oldSlug := "ar4-old-" + versionID
	if _, err := e.store.Pool.Exec(context.Background(), `insert into work_slug_aliases(owner_id,old_slug,work_id,created_at,expires_at)
		values($1,$2,$3,now(),now()+interval '1 day')`, owner.userID, oldSlug, workID); err != nil {
		t.Fatalf("插入别名失败: %v", err)
	}
	status, header, _ = anon.do(http.MethodGet, "/api/packages/"+ownerName+"/"+oldSlug, nil, "", nil)
	if status != http.StatusPermanentRedirect {
		t.Fatalf("别名 status=%d，期望 308", status)
	}
	if cc := header.Get("Cache-Control"); cc != "private, no-store" {
		t.Fatalf("别名 308 Cache-Control=%q，期望 private, no-store", cc)
	}
	if loc := header.Get("Location"); !strings.Contains(loc, "/"+slug) {
		t.Fatalf("别名 Location=%q 未指向 canonical slug %q", loc, slug)
	}
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func bareDigest(digest string) string {
	return strings.TrimPrefix(strings.ToLower(strings.TrimSpace(digest)), "sha256:")
}
