package api_test

import (
	"context"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"testing"
)

// TestS01LargeMultipartBuildAndRead 覆盖 S-01 联调终态（agent-3 已把 artifacts 上限调到
// 100/100/10MiB、storage 读取 128MiB）：>10MiB 且 >旧 32MiB 读取截断的版本包必须能
// “分片上传 → complete → 建版成功 → 发布 → Registry dist / 下载票读取完整字节”，
// 不得出现“上传成功、建版 400 / 读取截断”。
func TestS01LargeMultipartBuildAndRead(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "S-01 大包联调所有者")
	admin := e.register(t, "S-01 大包联调管理员")
	e.promoteAdmin(t, admin)
	ctx := context.Background()

	// 用不可压缩伪随机内容让 ZIP 体积接近原始大小：4×9MiB 文件（单文件 ≤10MiB、
	// 总包 >32MiB 以覆盖旧 storage 读取截断）+ index.html（site 结构要求）。
	files := map[string][]byte{"index.html": htmlDoc("S-01 大包")}
	rnd := rand.New(rand.NewSource(20261201))
	for i := 0; i < 4; i++ {
		chunk := make([]byte, 9<<20)
		if _, err := rnd.Read(chunk); err != nil {
			t.Fatal(err)
		}
		files[fmt.Sprintf("assets/blob-%02d.bin", i)] = chunk
	}
	pkg := mustZip(t, files)
	if len(pkg) <= 32<<20 {
		t.Fatalf("夹具 ZIP 体积意外过小：%d", len(pkg))
	}
	partSize := int64(10 << 20)
	status, out, _ := owner.json(http.MethodPost, "/api/transfers/uploads", map[string]any{
		"filename": "large.zip", "size": len(pkg), "sha256": shaPrefixed(pkg),
		"mode": "multipart", "partSize": partSize,
	}, nil)
	if status != http.StatusCreated {
		t.Fatalf("33MiB 分片会话创建失败（S-01 应允许 ≤100MiB）: %d %+v", status, out)
	}
	uploadID, _ := out["uploadId"].(string)
	for i := 0; int64(i)*partSize < int64(len(pkg)); i++ {
		start := int64(i) * partSize
		end := start + partSize
		if end > int64(len(pkg)) {
			end = int64(len(pkg))
		}
		chunk := pkg[start:end]
		if status, body := owner.putPart(uploadID, i+1, chunk, shaHex(chunk)); status != http.StatusOK {
			t.Fatalf("PUT 分片 %d 失败: %d %+v", i+1, status, body)
		}
	}
	status, out, _ = owner.json(http.MethodPost, "/api/transfers/uploads/"+uploadID+"/complete",
		map[string]any{"sha256": shaPrefixed(pkg), "size": len(pkg)}, nil)
	if status != http.StatusOK || out["status"] != "uploaded" {
		t.Fatalf("33MiB complete 失败: %d %+v", status, out)
	}

	workID := owner.createWork("S-01 大包作品", "site")
	status, created := owner.createVersionFromUpload(workID, "v1.0.0", uploadID)
	if status != http.StatusCreated {
		t.Fatalf("S-01：>10MiB 包建版不应 400，实际 %d %+v", status, created)
	}
	version := mcpMap(created["version"])
	versionID, _ := version["id"].(string)
	if versionID == "" {
		t.Fatalf("建版响应缺少 version.id: %+v", created)
	}
	var distSize int64
	var distSHA string
	if err := e.store.QueryRow(ctx, `select coalesce(dist_size,0), coalesce(dist_sha256,'') from work_versions where id=$1`, versionID).Scan(&distSize, &distSHA); err != nil {
		t.Fatal(err)
	}
	if distSize <= 10<<20 || distSHA == "" {
		t.Fatalf("S-01：dist_size 应 >10MiB 且带摘要，实际 %d %s", distSize, distSHA)
	}
	owner.confirmVersionLegal(workID, versionID)
	owner.publish(workID, versionID)
	e.publishPublic(t, owner, admin, workID, versionID)

	// 下载票：读取完整 >32MiB 字节（旧 storage.ReadAll 32MiB 截断会失败）。
	anon := e.newClient()
	anon.t = t
	status, dl, _ := anon.json(http.MethodPost,
		"/api/works/"+workID+"/versions/"+versionID+"/download-ticket", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("S-01：大包下载票签发失败: %d %+v", status, dl)
	}
	// testClient.do 自身按 8MiB 截断（测试辅助限制），这里用原始 HTTP 读完整字节。
	dlResp, derr := anon.hc.Get(dl["url"].(string))
	if derr != nil {
		t.Fatalf("S-01：下载请求失败: %v", derr)
	}
	data, _ := io.ReadAll(dlResp.Body)
	dlResp.Body.Close()
	if dlResp.StatusCode != http.StatusOK || int64(len(data)) != distSize {
		t.Fatalf("S-01：下载字节期望完整 %d，实际 status=%d len=%d（不得截断）", distSize, dlResp.StatusCode, len(data))
	}
	if got := shaPrefixed(data); got != distSHA {
		t.Fatalf("S-01：下载字节摘要不匹配 %s != %s", got, distSHA)
	}
	// Registry dist：匿名读取同样完整（覆盖分发读取上限统一）。
	var username, slug string
	if err := e.store.QueryRow(ctx, `select u.username, w.slug from works w join users u on u.id=w.owner_id where w.id=$1`, workID).Scan(&username, &slug); err != nil {
		t.Fatalf("读取包名失败: %v", err)
	}
	regDist := registryPackagePath(t, "@"+username+"/"+slug) + "/1.0.0/dist"
	regResp, rerr := http.Get(e.origin + regDist)
	if rerr != nil {
		t.Fatalf("S-01：Registry dist 请求失败: %v", rerr)
	}
	regBytes, _ := io.ReadAll(regResp.Body)
	regResp.Body.Close()
	if regResp.StatusCode != http.StatusOK || int64(len(regBytes)) != distSize {
		t.Fatalf("S-01：Registry dist 期望完整 %d，实际 %d len=%d", distSize, regResp.StatusCode, len(regBytes))
	}
}
