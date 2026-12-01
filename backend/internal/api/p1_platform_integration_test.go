package api_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"yaji/internal/storage"
)

// 归档作品只读：记录验证证据属于作品写操作，必须 409 work_archived。
func TestP1EvidenceArchivedGuard(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "证据归档作者")
	workID := owner.createWork("证据归档守卫", "doc")
	version := owner.createVersion(workID, "v1.0.0", "README.md", []byte("# evidence\n"))
	versionID, _ := version["id"].(string)
	if versionID == "" {
		t.Fatalf("版本 ID 缺失: %+v", version)
	}
	owner.publish(workID, versionID)
	owner.mustStatus(http.StatusOK, http.MethodPost, "/api/works/"+workID+"/archive", nil)

	status, out, _ := owner.json(http.MethodPost, "/api/works/"+workID+"/versions/"+versionID+"/evidence", map[string]any{
		"harness": "integration-test", "harnessVersion": "1", "environment": "test",
		"task": "归档后记录证据", "outcome": "passed",
	}, nil)
	if status != http.StatusConflict {
		t.Fatalf("归档作品记录证据期望 409，实际 %d：%+v", status, out)
	}
	errObj, _ := out["error"].(map[string]any)
	if code, _ := errObj["code"].(string); code != "work_archived" {
		t.Fatalf("期望 work_archived 错误码，实际 %+v", out)
	}

	// 解档后同请求应恢复 201（角色/版本仍满足）。
	owner.mustStatus(http.StatusOK, http.MethodPost, "/api/works/"+workID+"/unarchive", nil)
	owner.mustStatus(http.StatusCreated, http.MethodPost, "/api/works/"+workID+"/versions/"+versionID+"/evidence", map[string]any{
		"harness": "integration-test", "harnessVersion": "1", "environment": "test",
		"task": "解档后记录证据", "outcome": "passed",
	})
}

// 作者公开作品口径：包含仅预发布作品（无 default 正式版）、包含归档，排除私有与下架。
func TestP1UserWorksIncludesPrereleaseOnly(t *testing.T) {
	e := getEnv(t)
	ctx := context.Background()
	owner := e.register(t, "用户空间作者")
	visitor := e.register(t, "用户空间访客")

	preWork := owner.createWork("仅预发布作品", "doc")
	version := owner.createVersion(preWork, "v1.0.0-rc.1", "README.md", []byte("# rc\n"))
	versionID, _ := version["id"].(string)
	if versionID == "" {
		t.Fatalf("版本 ID 缺失: %+v", version)
	}
	owner.publish(preWork, versionID)
	// 直接置为“仅预发布 + 无正式版指针”，避免依赖 task-17 的自动预发布推导；与 0009 约束保持一致。
	if _, err := e.store.Pool.Exec(ctx, `update work_versions set prerelease=true where id=$1`, versionID); err != nil {
		t.Fatalf("置预发布失败: %v", err)
	}
	if _, err := e.store.Pool.Exec(ctx, `update works set visibility='public', issues_visibility='public',
		default_version_id=null, latest_version_id=$2 where id=$1`, preWork, versionID); err != nil {
		t.Fatalf("置公开/指针失败: %v", err)
	}

	privateWork := owner.createWork("私有作品", "doc")

	status, out, _ := visitor.json(http.MethodGet, "/api/users/"+owner.userID+"/works", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("读取作者作品期望 200，实际 %d：%+v", status, out)
	}
	items, _ := out["items"].([]any)
	foundPre, foundPrivate := false, false
	for _, raw := range items {
		card, _ := raw.(map[string]any)
		id, _ := card["id"].(string)
		if id == preWork {
			foundPre = true
			if card["defaultVersionId"] != nil {
				t.Fatalf("仅预发布作品不应有 defaultVersionId: %+v", card)
			}
			latest, _ := card["latestVersion"].(map[string]any)
			if latest == nil || latest["prerelease"] != true {
				t.Fatalf("作品卡 latestVersion 应标记预发布: %+v", card)
			}
		}
		if id == privateWork {
			foundPrivate = true
		}
	}
	if !foundPre {
		t.Fatalf("作者作品列表应包含仅预发布作品 %s: %+v", preWork, items)
	}
	if foundPrivate {
		t.Fatalf("作者作品列表不得包含私有作品 %s: %+v", privateWork, items)
	}
}

// Git 导入必须走确定性分发：生成 dist tarball + manifest 写 blobs，不写旧 versions/<id>/... 对象。
func TestP1GitImportProducesDeterministicDist(t *testing.T) {
	e := getEnv(t)
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("需要 git 命令，跳过 Git 导入分发测试")
	}
	owner := e.register(t, "Git 分发作者")
	repo := t.TempDir()
	runGit := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
			"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	runGit("init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "index.html"), []byte("<!doctype html><title>git dist</title>"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", ".")
	runGit("commit", "-q", "-m", "init")

	workID := owner.createWork("Git 分发作品", "site")
	status, out, _ := owner.json(http.MethodPost, "/api/works/"+workID+"/git-import", map[string]any{
		"url": "file://" + filepath.ToSlash(repo), "ref": "main", "semver": "v1.0.0", "notes": "git dist",
	}, nil)
	if status != http.StatusCreated {
		t.Fatalf("Git 导入失败: %d %+v", status, out)
	}
	version, _ := out["version"].(map[string]any)
	versionID, _ := version["id"].(string)
	dist, _ := version["dist"].(map[string]any)
	if versionID == "" || dist == nil {
		t.Fatalf("Git 导入版本应返回 dist: %+v", version)
	}
	distSHA, _ := dist["sha256"].(string)
	sizeFloat, _ := dist["size"].(float64)
	if !strings.HasPrefix(distSHA, "sha256:") || sizeFloat <= 0 {
		t.Fatalf("dist 摘要/大小不正确: %+v", dist)
	}

	ctx := context.Background()
	// 旧 raw package / 旧 file 对象不得再写。
	if _, err := e.blob.Get(ctx, storage.PackageKey(versionID)); err == nil {
		t.Fatal("Git 导入不得写旧 versions/<id>/package 原始包对象")
	}
	if _, err := e.blob.Get(ctx, storage.FileKey(versionID, "index.html")); err == nil {
		t.Fatal("Git 导入不得写旧 versions/<id>/files 对象")
	}
	// DB 中 dist 四字段必须写全。
	var dbSHA, dbManifest string
	var dbSize int64
	if err := e.store.Pool.QueryRow(ctx, `select dist_sha256, dist_size, manifest_sha256 from work_versions where id=$1`, versionID).
		Scan(&dbSHA, &dbSize, &dbManifest); err != nil {
		t.Fatalf("读取版本 dist 失败: %v", err)
	}
	if dbSHA != distSHA || int64(sizeFloat) != dbSize {
		t.Fatalf("DB dist 与响应不一致: db=%s/%d resp=%s/%.0f", dbSHA, dbSize, distSHA, sizeFloat)
	}
	// tarball blob 存在且 SHA-256 与 dist_sha256 一致；manifest blob 同样可校验。
	blobKey, ok := storage.BlobKey(distSHA)
	if !ok {
		t.Fatalf("非法 digest: %s", distSHA)
	}
	tarball, err := e.blob.Get(ctx, blobKey)
	if err != nil {
		t.Fatalf("确定性 tarball blob 不存在: %v", err)
	}
	sum := sha256.Sum256(tarball)
	if "sha256:"+hex.EncodeToString(sum[:]) != distSHA {
		t.Fatal("tarball 字节 SHA-256 与 dist_sha256 不一致")
	}
	if int64(len(tarball)) != dbSize {
		t.Fatalf("tarball 大小 %d 与 dist_size %d 不一致", len(tarball), dbSize)
	}
	manifestKey, ok := storage.ManifestKey(dbManifest)
	if !ok {
		t.Fatalf("非法 manifest 摘要: %s", dbManifest)
	}
	manifest, err := e.blob.Get(ctx, manifestKey)
	if err != nil {
		t.Fatalf("版本清单 blob 不存在: %v", err)
	}
	manifestSum := sha256.Sum256(manifest)
	if "sha256:"+hex.EncodeToString(manifestSum[:]) != dbManifest {
		t.Fatal("manifest 字节 SHA-256 与 manifest_sha256 不一致")
	}
}
