package api_test

// P1 集成测试（真实 PostgreSQL + RustFS；qa 维护）。
//
// 覆盖 docs/api-contract.md §10 与设计 §8.2 中现有测试未覆盖或需要加强的场景：
//   - 默认/最新/预发布指针与 @latest/@next/精确版解析
//   - 类型自动识别（doc/collection、site、bundle）
//   - 版权协议自动发现、自定义、冲突手选优先
//   - 确定性 tarball / dist_sha256 下载 / 只读 Registry（公开、私有边界）
//   - 分片上传 complete 与错误路径
//   - 下架/申诉/恢复/单版隔离与审计
//   - 作品级收藏随版本/可见性变化保留
//   - 包标识拼音 slug、同 owner 重名 -2、首次发布后锁定、availability
//   - 事件采集去重与 owner 排除、公开 stats 返回聚合 views
//
// 本文件用 p1 前缀的自定义 helper，避免与 integration_test.go 的既有 helper 冲突；
// 依赖：YAJI_TEST_DATABASE_URL / YAJI_TEST_S3_ENDPOINT（缺失时整体跳过，不冒充通过）。

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"
)

// ---------- P1 测试 helper ----------

func p1JSONPath(v any, path ...string) any {
	cur := v
	for _, p := range path {
		mm, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur, ok = mm[p]
		if !ok {
			return nil
		}
	}
	return cur
}

func p1Str(v any, path ...string) string {
	s, _ := p1JSONPath(v, path...).(string)
	return s
}

func p1Bool(v any, path ...string) bool {
	b, _ := p1JSONPath(v, path...).(bool)
	return b
}

func p1Map(v any, path ...string) map[string]any {
	mm, _ := p1JSONPath(v, path...).(map[string]any)
	return mm
}

func p1List(v any, path ...string) []any {
	aa, _ := p1JSONPath(v, path...).([]any)
	return aa
}

// p1Work 取详情/创建响应中的 WorkCard（兼容 {work:{...}} 与直接卡片）。
func p1Work(out map[string]any) map[string]any {
	if w := p1Map(out, "work"); w != nil {
		return w
	}
	return out
}

// p1Version 取创建版本响应中的 VersionView。
func p1Version(out map[string]any) map[string]any {
	if v := p1Map(out, "version"); v != nil {
		return v
	}
	return out
}

// p1VersionField 先查 version.<path>，再查顶层（create_version 同时返回 kind/legal 等）。
func p1VersionField(out map[string]any, path ...string) any {
	if v := p1Map(out, "version"); v != nil {
		if got := p1JSONPath(v, path...); got != nil {
			return got
		}
	}
	return p1JSONPath(out, path...)
}

func p1VersionStr(out map[string]any, path ...string) string {
	s, _ := p1VersionField(out, path...).(string)
	return s
}

func p1VersionBool(out map[string]any, path ...string) bool {
	b, _ := p1VersionField(out, path...).(bool)
	return b
}

// p1CreateWork 创建私有作品（不传 kind，验证 P1 默认行为）。
func p1CreateWork(t *testing.T, c *testClient, title string) map[string]any {
	t.Helper()
	status, out, _ := c.json(http.MethodPost, "/api/works", map[string]any{"title": title}, nil)
	if status != http.StatusCreated && status != http.StatusOK {
		t.Fatalf("创建作品 %q 失败: %d %+v", title, status, out)
	}
	if p1Str(out, "id") == "" {
		t.Fatalf("创建作品缺少 id: %+v", out)
	}
	return out
}

// p1CreateVersion 以 multipart artifact 创建版本；extra 支持 prerelease/license/copyright 等字段。
func p1CreateVersion(t *testing.T, c *testClient, workID, semver, filename string, content []byte, extra map[string]string) map[string]any {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("semver", semver)
	_ = mw.WriteField("notes", "P1 集成测试 "+semver)
	for k, v := range extra {
		_ = mw.WriteField(k, v)
	}
	fw, err := mw.CreateFormFile("artifact", filename)
	if err != nil {
		t.Fatalf("构造 multipart 失败: %v", err)
	}
	if _, err := fw.Write(content); err != nil {
		t.Fatalf("写入文件失败: %v", err)
	}
	_ = mw.Close()
	status, _, data := c.do(http.MethodPost, "/api/works/"+workID+"/versions", buf.Bytes(), mw.FormDataContentType(), nil)
	var out map[string]any
	if len(data) > 0 {
		_ = json.Unmarshal(data, &out)
	}
	if status != http.StatusCreated && status != http.StatusOK {
		t.Fatalf("创建版本 %s 失败: %d %s", semver, status, string(data))
	}
	if p1Str(p1Version(out), "id") == "" {
		t.Fatalf("创建版本响应缺少 version.id: %s", string(data))
	}
	return out
}

func p1Publish(t *testing.T, c *testClient, workID, versionID string) {
	t.Helper()
	status, out, _ := c.json(http.MethodPost, "/api/works/"+workID+"/versions/"+versionID+"/publish", map[string]any{}, nil)
	if status != http.StatusOK {
		t.Fatalf("发布版本失败: %d %+v", status, out)
	}
}

func p1Public(t *testing.T, c *testClient, workID string) map[string]any {
	t.Helper()
	status, out, _ := c.json(http.MethodPatch, "/api/works/"+workID, map[string]any{"visibility": "public"}, nil)
	if status != http.StatusOK {
		t.Fatalf("首次公开失败: %d %+v", status, out)
	}
	if p1Str(out, "visibility") != "public" {
		t.Fatalf("首次公开应即时生效: %+v", out)
	}
	return out
}

func p1Detail(t *testing.T, c *testClient, workID string) map[string]any {
	t.Helper()
	status, out, _ := c.json(http.MethodGet, "/api/works/"+workID, nil, nil)
	if status != http.StatusOK {
		t.Fatalf("读取作品详情失败: %d %+v", status, out)
	}
	return out
}

func p1DefaultVersionID(t *testing.T, c *testClient, workID string) string {
	t.Helper()
	detail := p1Detail(t, c, workID)
	if id := p1Str(p1Work(detail), "defaultVersionId"); id != "" {
		return id
	}
	return p1Str(detail, "defaultVersionId")
}

func p1LatestSemver(t *testing.T, c *testClient, workID string) string {
	t.Helper()
	detail := p1Detail(t, c, workID)
	if s := p1Str(p1Work(detail), "latestVersion", "semver"); s != "" {
		return strings.TrimPrefix(s, "v")
	}
	return strings.TrimPrefix(p1Str(detail, "latestVersion", "semver"), "v")
}

func p1PackageName(t *testing.T, c *testClient, workID string) string {
	t.Helper()
	detail := p1Detail(t, c, workID)
	pkg := p1Str(p1Work(detail), "packageName")
	if pkg == "" {
		t.Fatalf("作品缺少 packageName: %+v", p1Work(detail))
	}
	return pkg
}

func p1OwnerSlug(t *testing.T, pkg string) (owner, slug string) {
	t.Helper()
	if !strings.HasPrefix(pkg, "@") || !strings.Contains(pkg, "/") {
		t.Fatalf("packageName 格式错误: %q", pkg)
	}
	parts := strings.SplitN(strings.TrimPrefix(pkg, "@"), "/", 2)
	return parts[0], parts[1]
}

func p1EncodePath(s string) string {
	replacer := strings.NewReplacer("%", "%25", " ", "%20", "/", "%2F", "@", "%40")
	return replacer.Replace(s)
}

func p1MustZip(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	return mustZip(t, files)
}

func p1SHA(b []byte) string {
	sum := sha256.Sum256(b)
	return fmt.Sprintf("sha256:%x", sum[:])
}

// ---------- 1. 默认/最新/预发布与包解析 ----------

func TestP1DefaultLatestPrereleaseResolution(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "P1 版本作者")
	anon := e.newClient()
	anon.t = t

	work := p1CreateWork(t, owner, "P1 版本指针作品")
	workID := p1Str(work, "id")
	if got := p1Str(work, "kindStatus"); got != "pending" {
		t.Fatalf("创建时不传 kind 期望 kindStatus=pending，实际 %q", got)
	}
	pkg := p1Str(work, "packageName")
	ownerSlug, slug := p1OwnerSlug(t, pkg)

	v110 := p1CreateVersion(t, owner, workID, "1.1.0", "index.html", htmlDoc("1.1.0"), nil)
	v110ID := p1Str(p1Version(v110), "id")
	p1Publish(t, owner, workID, v110ID)
	if def := p1DefaultVersionID(t, owner, workID); def != v110ID {
		t.Fatalf("发布 1.1.0 后 defaultVersionId=%q，期望 %q", def, v110ID)
	}

	// 预发布：不改变默认/最新指针的"最新"含义是 default 不变、latestVersion 指 beta。
	beta := p1CreateVersion(t, owner, workID, "1.3.0-beta.1", "index.html", htmlDoc("beta"), map[string]string{"prerelease": "true"})
	if !p1VersionBool(beta, "prerelease") {
		t.Fatalf("1.3.0-beta.1 应为预发布: %+v", p1Version(beta))
	}
	betaID := p1Str(p1Version(beta), "id")
	p1Publish(t, owner, workID, betaID)
	if def := p1DefaultVersionID(t, owner, workID); def != v110ID {
		t.Fatalf("预发布不应改变默认版：default=%q，期望 %q", def, v110ID)
	}
	if latest := p1LatestSemver(t, owner, workID); latest != "1.3.0-beta.1" {
		t.Fatalf("latestVersion 期望 1.3.0-beta.1，实际 %q", latest)
	}
	p1Public(t, owner, workID)

	// 包解析：latest 只给正式版；next 给预发布；精确版锁定。
	status, latestOut, _ := anon.json(http.MethodGet, "/api/packages/"+ownerSlug+"/"+slug+"/latest", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("@latest 解析失败: %d %+v", status, latestOut)
	}
	if got := p1Str(latestOut, "versionId"); got != v110ID {
		t.Fatalf("@latest 应解析到 1.1.0（%q），实际 %q", v110ID, got)
	}
	status, nextOut, _ := anon.json(http.MethodGet, "/api/packages/"+ownerSlug+"/"+slug+"/next", nil, nil)
	if status != http.StatusOK || p1Str(nextOut, "versionId") != betaID {
		t.Fatalf("@next 应解析到 beta（%q），实际 %d %+v", betaID, status, nextOut)
	}
	status, exactOut, _ := anon.json(http.MethodGet, "/api/packages/"+ownerSlug+"/"+slug+"/1.1.0", nil, nil)
	if status != http.StatusOK || p1Str(exactOut, "versionId") != v110ID {
		t.Fatalf("精确版 1.1.0 解析失败: %d %+v", status, exactOut)
	}
	if p1Str(exactOut, "dist", "sha256") == "" {
		t.Fatalf("解析结果缺少 dist.sha256: %+v", exactOut)
	}
	status, _, _ = anon.json(http.MethodGet, "/api/packages/"+ownerSlug+"/"+slug+"/9.9.9", nil, nil)
	if status != http.StatusNotFound {
		t.Fatalf("不存在版本应 404，实际 %d", status)
	}

	// 发布正式版 1.3.0：默认自动切换，@latest 同。
	v130 := p1CreateVersion(t, owner, workID, "1.3.0", "index.html", htmlDoc("1.3.0"), nil)
	v130ID := p1Str(p1Version(v130), "id")
	p1Publish(t, owner, workID, v130ID)
	if def := p1DefaultVersionID(t, owner, workID); def != v130ID {
		t.Fatalf("发布 1.3.0 后 defaultVersionId=%q，期望 %q", def, v130ID)
	}
	status, latestOut, _ = anon.json(http.MethodGet, "/api/packages/"+ownerSlug+"/"+slug+"/latest", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("@latest 解析失败: %d %+v", status, latestOut)
	}
	if got := p1Str(latestOut, "versionId"); got != v130ID {
		t.Fatalf("@latest 应切到 1.3.0（%q），实际 %q", v130ID, got)
	}

	// 撤回默认正式版 → 默认回退到最高剩余正式版 1.1.0；固定链接不回退。
	owner.mustStatus(http.StatusOK, http.MethodPost, "/api/works/"+workID+"/versions/"+v130ID+"/withdraw", map[string]any{"reason": "P1 集成测试撤回默认版"})
	if def := p1DefaultVersionID(t, owner, workID); def != v110ID {
		t.Fatalf("撤回 1.3.0 后默认应回退 1.1.0（%q），实际 %q", v110ID, def)
	}
	status, fixed, _ := anon.json(http.MethodGet, "/api/works/"+workID+"?version=1.3.0", nil, nil)
	if status != http.StatusNotFound || p1Str(fixed, "error", "code") != "version_not_found" {
		t.Fatalf("撤回版固定链接期望 404 version_not_found，实际 %d %+v", status, fixed)
	}
}

// ---------- 2. 类型自动识别 ----------

func TestP1KindDetectionFixtures(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "P1 类型作者")

	docZip := p1MustZip(t, map[string][]byte{
		"docs/guide/01-introduction.md": []byte("# 简介\n\n多文档无主文件。\n"),
		"docs/guide/02-install.md":      []byte("# 安装\n\n步骤。\n"),
		"docs/reference/api.md":         []byte("# API\n\n说明。\n"),
	})
	siteZip := p1MustZip(t, map[string][]byte{
		"index.html":       []byte("<!doctype html><html><head><meta charset=\"utf-8\"><title>站点</title></head><body><h1>站点</h1></body></html>"),
		"assets/style.css": []byte("body{font-family:system-ui}\n"),
	})
	bundleZip := p1MustZip(t, map[string][]byte{
		"bin/run.sh":      []byte("#!/usr/bin/env bash\necho run\n"),
		"data/sample.bin": {0, 1, 2, 3, 4, 5, 6, 7},
		"config/app.toml": []byte("[app]\nmode=\"offline\"\n"),
	})

	cases := []struct {
		name        string
		filename    string
		content     []byte
		wantKind    string
		wantSubtype string
	}{
		{"多文档无主文件", "doc-collection.zip", docZip, "doc", "collection"},
		{"根 index.html", "site-root.zip", siteZip, "site", ""},
		{"混合二进制包", "mixed-bundle.zip", bundleZip, "bundle", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			work := p1CreateWork(t, owner, "P1 类型 "+tc.name)
			workID := p1Str(work, "id")
			out := p1CreateVersion(t, owner, workID, "1.0.0", tc.filename, tc.content, nil)
			if got := p1VersionStr(out, "kind"); got != tc.wantKind {
				t.Fatalf("期望 kind=%s，实际 %q（响应 %+v）", tc.wantKind, got, out)
			}
			if tc.wantSubtype != "" {
				if got := p1VersionStr(out, "docSubtype"); got != tc.wantSubtype {
					t.Fatalf("期望 docSubtype=%s，实际 %q", tc.wantSubtype, got)
				}
			}
			if got := p1VersionStr(out, "kindStatus"); got != "resolved" {
				t.Fatalf("期望 kindStatus=resolved，实际 %q", got)
			}
			if _, ok := p1VersionField(out, "kindConfidence").(string); !ok {
				t.Fatalf("缺少 kindConfidence: %+v", p1Version(out))
			}
		})
	}
}

// ---------- 3. 版权协议 ----------

func TestP1LegalDetectionAndConflict(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "P1 法务作者")

	mitZip := p1MustZip(t, map[string][]byte{
		"LICENSE":      []byte("[MIT License](https://opensource.org/licenses/MIT)\n\nCopyright (c) 2026 集成测试\n\nPermission is hereby granted, free of charge, to any person obtaining a copy of this software.\n"),
		"package.json": []byte(`{"name":"p1-mit","version":"1.0.0","license":"MIT"}` + "\n"),
		"guide.md":     []byte("# MIT 夹具\n"),
	})
	t.Run("MIT 自动发现", func(t *testing.T) {
		work := p1CreateWork(t, owner, "P1 MIT 协议")
		out := p1CreateVersion(t, owner, p1Str(work, "id"), "1.0.0", "mit.zip", mitZip, nil)
		if got := p1VersionStr(out, "license", "id"); got != "MIT" {
			t.Fatalf("license.id 期望 MIT，实际 %q（%+v）", got, p1Version(out))
		}
		if got := p1VersionStr(out, "licenseSource"); got == "" || got == "unspecified" {
			t.Fatalf("licenseSource 应来自自动发现，实际 %q", got)
		}
	})

	// 冲突：package.json MIT + LICENSE Apache-2.0。手选 MIT 后以用户选择为准，原文保留。
	conflictZip := p1MustZip(t, map[string][]byte{
		"LICENSE":      []byte("Apache License\nVersion 2.0, January 2004\nhttp://www.apache.org/licenses/\n\nCopyright 2026 集成测试\n"),
		"package.json": []byte(`{"name":"p1-conflict","version":"1.0.0","license":"MIT"}` + "\n"),
		"guide.md":     []byte("# 协议冲突夹具\n"),
	})
	work := p1CreateWork(t, owner, "P1 协议冲突")
	workID := p1Str(work, "id")
	out := p1CreateVersion(t, owner, workID, "1.0.0", "conflict.zip", conflictZip, nil)
	if !p1VersionBool(out, "licenseConflict") {
		t.Fatalf("冲突版本应 licenseConflict=true: %+v", p1Version(out))
	}
	versionID := p1Str(p1Version(out), "id")
	if !p1VersionHasFile(t, out, "LICENSE") {
		t.Fatalf("版本文件清单缺少原始 LICENSE")
	}
	// 发布前手动确认 MIT。
	status, patched, _ := owner.json(http.MethodPatch, "/api/works/"+workID+"/versions/"+versionID, map[string]any{
		"license": map[string]any{"kind": "spdx", "id": "MIT"},
	}, nil)
	if status != http.StatusOK {
		t.Fatalf("手动确认协议失败: %d %+v", status, patched)
	}
	if got := p1Str(patched, "version", "licenseSource"); got != "user" {
		t.Fatalf("手动选择后 licenseSource 期望 user，实际 %q", got)
	}
	owner.confirmLicense(workID, versionID, "MIT 与包内 Apache-2.0 冲突，按 MIT 确认")
	p1Publish(t, owner, workID, versionID)
	p1Public(t, owner, workID)
	// 发布后法务字段不可静默修改。
	status, immutable, _ := owner.json(http.MethodPatch, "/api/works/"+workID+"/versions/"+versionID, map[string]any{
		"license": map[string]any{"kind": "spdx", "id": "Apache-2.0"},
	}, nil)
	if status == http.StatusOK {
		t.Fatalf("发布后修改 license 不应成功: %+v", immutable)
	}
}

func p1VersionHasFile(t *testing.T, out map[string]any, name string) bool {
	t.Helper()
	for _, f := range p1List(p1Version(out), "files") {
		if p1Str(f, "path") == name {
			return true
		}
	}
	return false
}

// ---------- 4. 分片上传 ----------

func TestP1MultipartUpload(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "P1 分片作者")
	work := p1CreateWork(t, owner, "P1 分片上传作品")
	workID := p1Str(work, "id")

	// 分片要求包 > partSize（5MiB）；单文件 ≤5MiB、包 ≤10MiB：
	// 3 个 2MiB 不可压缩文件组成 ZIP（约 6MiB，2 个分片）。
	zipFiles := map[string][]byte{}
	for i := 0; i < 3; i++ {
		blob := make([]byte, 2<<20)
		if _, err := rand.Read(blob); err != nil {
			t.Fatalf("生成分片数据失败: %v", err)
		}
		zipFiles[fmt.Sprintf("data/part-%d.bin", i+1)] = blob
	}
	data := p1MustZip(t, zipFiles)
	partSize := 5 << 20
	totalSHA := p1SHA(data)

	status, out, _ := owner.json(http.MethodPost, "/api/transfers/uploads", map[string]any{
		"filename": "big.html", "size": len(data), "sha256": totalSHA, "mode": "multipart", "partSize": partSize,
	}, nil)
	if status != http.StatusCreated && status != http.StatusOK {
		t.Fatalf("创建分片上传失败: %d %+v", status, out)
	}
	uploadID := p1Str(out, "uploadId")
	if uploadID == "" {
		t.Fatalf("缺少 uploadId: %+v", out)
	}
	if mode := p1Str(out, "mode"); mode != "" && mode != "multipart" {
		t.Fatalf("mode=%q，期望 multipart", mode)
	}
	if count, ok := out["partCount"].(float64); ok && int(count) != 2 {
		t.Fatalf("partCount=%v，期望 2", count)
	}
	parts := [][]byte{data[:partSize], data[partSize:]}
	for i, part := range parts {
		path := "/api/transfers/uploads/" + uploadID + "/parts/" + fmt.Sprint(i+1)
		status, _, _ = owner.do(http.MethodPut, path, part, "application/octet-stream", map[string]string{
			"X-Part-Sha256": strings.TrimPrefix(p1SHA(part), "sha256:"),
		})
		if status != http.StatusOK {
			t.Fatalf("上传第 %d 片失败: %d", i+1, status)
		}
	}
	// 缺片时 complete 必须失败（在另一个会话上验证，避免破坏主流程）。
	status, incomplete, _ := owner.json(http.MethodPost, "/api/transfers/uploads/"+uploadID+"/complete", map[string]any{
		"sha256": totalSHA, "size": len(data),
	}, nil)
	// 分片已齐，这里应成功；若实现要求重复 complete 幂等也允许 200。
	if status != http.StatusOK {
		t.Fatalf("complete 失败: %d %+v", status, incomplete)
	}
	// 用 uploadId 创建版本（multipart 表单）。
	var form bytes.Buffer
	mw := multipart.NewWriter(&form)
	_ = mw.WriteField("semver", "1.0.0")
	_ = mw.WriteField("notes", "分片上传版本")
	_ = mw.WriteField("uploadId", uploadID)
	_ = mw.Close()
	code, _, body := owner.do(http.MethodPost, "/api/works/"+workID+"/versions", form.Bytes(), mw.FormDataContentType(), nil)
	if code != http.StatusCreated {
		t.Fatalf("分片上传创建版本失败: %d %s", code, string(body))
	}
	var created map[string]any
	_ = json.Unmarshal(body, &created)
	if got := p1Str(p1Version(created), "status"); got != "ready" {
		t.Fatalf("版本期望 ready，实际 %q", got)
	}
	if got := p1Str(p1Version(created), "dist", "sha256"); got == "" {
		t.Fatalf("分片上传版本缺少 dist.sha256")
	}

	// 缺片 complete → 409 upload_incomplete + details.missingParts。
	status, up2, _ := owner.json(http.MethodPost, "/api/transfers/uploads", map[string]any{
		"filename": "missing-part.html", "size": len(data), "sha256": totalSHA, "mode": "multipart", "partSize": partSize,
	}, nil)
	if status != http.StatusCreated && status != http.StatusOK {
		t.Fatalf("创建缺片上传失败: %d %+v", status, up2)
	}
	uploadID2 := p1Str(up2, "uploadId")
	if uploadID2 == "" {
		t.Fatalf("缺片上传缺少 uploadId: %+v", up2)
	}
	if status, _, _ = owner.do(http.MethodPut, "/api/transfers/uploads/"+uploadID2+"/parts/1", parts[0], "application/octet-stream", map[string]string{
		"X-Part-Sha256": strings.TrimPrefix(p1SHA(parts[0]), "sha256:"),
	}); status != http.StatusOK {
		t.Fatalf("缺片上传第 1 片失败: %d", status)
	}
	status, incomplete, _ = owner.json(http.MethodPost, "/api/transfers/uploads/"+uploadID2+"/complete", map[string]any{
		"sha256": totalSHA, "size": len(data),
	}, nil)
	if status != http.StatusConflict || p1Str(incomplete, "error", "code") != "upload_incomplete" {
		t.Fatalf("缺片 complete 期望 409 upload_incomplete，实际 %d %+v", status, incomplete)
	}
	if len(p1List(incomplete, "error", "details", "missingParts")) == 0 {
		t.Fatalf("缺片 409 缺少 details.missingParts: %+v", incomplete)
	}
}

// ---------- 5. tarball / Registry ----------

func TestP1TarballAndRegistry(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "P1 存储作者")
	admin := e.register(t, "P1 存储管理员")
	e.promoteAdmin(t, admin)
	anon := e.newClient()
	anon.t = t

	work := p1CreateWork(t, owner, "P1 存储作品")
	workID := p1Str(work, "id")
	content := htmlDoc("P1 确定性 tarball")
	v1 := p1CreateVersion(t, owner, workID, "1.0.0", "index.html", content, nil)
	v1ID := p1Str(p1Version(v1), "id")
	dist1 := p1VersionStr(v1, "dist", "sha256")
	if dist1 == "" {
		t.Fatalf("版本缺少 dist.sha256: %+v", p1Version(v1))
	}
	// 同文件不同版本：确定性 tarball 摘要必须一致。
	v2 := p1CreateVersion(t, owner, workID, "1.1.0", "index.html", content, nil)
	dist2 := p1VersionStr(v2, "dist", "sha256")
	if dist2 != dist1 {
		t.Fatalf("同文件两个版本 dist.sha256 不一致：%q vs %q", dist1, dist2)
	}
	p1Publish(t, owner, workID, v1ID)
	p1Public(t, owner, workID)
	pkg := p1PackageName(t, owner, workID)
	ownerSlug, slug := p1OwnerSlug(t, pkg)

	// 下载票据：sha256=dist_sha256，实际字节校验。
	status, ticket, _ := anon.json(http.MethodPost, "/api/works/"+workID+"/versions/"+v1ID+"/download-ticket", map[string]any{}, nil)
	if status != http.StatusOK {
		t.Fatalf("下载票据失败: %d %+v", status, ticket)
	}
	if got := p1Str(ticket, "sha256"); got != dist1 {
		t.Fatalf("票据 sha256=%q，期望 dist.sha256=%q", got, dist1)
	}
	code, header, data := anon.do(http.MethodGet, p1Str(ticket, "url"), nil, "", nil)
	if code != http.StatusOK || len(data) == 0 {
		t.Fatalf("tarball 下载失败: %d len=%d", code, len(data))
	}
	if got := p1SHA(data); got != dist1 {
		t.Fatalf("tarball 实际 sha256=%q，期望 %q", got, dist1)
	}
	if disp := header.Get("Content-Disposition"); !strings.Contains(disp, ".tgz") {
		t.Fatalf("tarball 文件名应含 .tgz: %q", disp)
	}

	// Registry 公开可拉。
	status, well, _ := anon.json(http.MethodGet, "/api/registry/.well-known", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("Registry .well-known 失败: %d %+v", status, well)
	}
	regBase := "/api/registry/packages/" + p1EncodePath(ownerSlug) + "/" + p1EncodePath(slug)
	status, packument, header := anon.json(http.MethodGet, regBase, nil, nil)
	if status != http.StatusOK {
		t.Fatalf("packument 失败: %d %+v", status, packument)
	}
	if header.Get("ETag") == "" {
		t.Fatalf("packument 缺少 ETag")
	}
	status, manifest, manifestHeader := anon.json(http.MethodGet, regBase+"/1.0.0", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("Registry manifest 失败: %d %+v", status, manifest)
	}
	if got := p1Str(manifest, "dist", "sha256"); got != dist1 {
		t.Fatalf("manifest dist.sha256=%q，期望 %q", got, dist1)
	}
	if manifestHeader.Get("ETag") == "" {
		t.Fatalf("manifest 缺少 ETag")
	}
	code, _, regDist := anon.do(http.MethodGet, regBase+"/1.0.0/dist", nil, "", nil)
	if code != http.StatusOK || len(regDist) == 0 {
		t.Fatalf("Registry dist 失败: %d", code)
	}
	if got := p1SHA(regDist); got != dist1 {
		t.Fatalf("Registry dist sha256=%q，期望 %q", got, dist1)
	}

	// 私有边界：私有作品 Registry/包解析 404。
	privateWork := p1CreateWork(t, owner, "P1 私有作品")
	privateID := p1Str(privateWork, "id")
	privatePkg := p1Str(privateWork, "packageName")
	privateOwner, privateSlug := p1OwnerSlug(t, privatePkg)
	privateVersion := p1CreateVersion(t, owner, privateID, "1.0.0", "index.html", htmlDoc("private"), nil)
	p1Publish(t, owner, privateID, p1Str(p1Version(privateVersion), "id"))
	status, _, _ = anon.json(http.MethodGet, "/api/packages/"+p1EncodePath(privateOwner)+"/"+p1EncodePath(privateSlug), nil, nil)
	if status != http.StatusNotFound {
		t.Fatalf("私有包解析期望 404，实际 %d", status)
	}
	status, _, _ = anon.json(http.MethodGet, "/api/registry/packages/"+p1EncodePath(privateOwner)+"/"+p1EncodePath(privateSlug), nil, nil)
	if status != http.StatusNotFound {
		t.Fatalf("私有包 Registry 期望 404，实际 %d", status)
	}

	// 下架边界：公开面 410/404、固定版 version_not_found、Registry 410/404、owner files 200 但票据不签发。
	takedownStatus := http.StatusGone
	if e.cfg.TakedownPublicStatus == "404" {
		takedownStatus = http.StatusNotFound
	}
	takedownWorkOut := admin.mustStatus(http.StatusOK, http.MethodPost, "/api/admin/works/"+workID+"/takedown", map[string]any{
		"category": "other", "internalReason": "P1 集成测试下架（不少于十个字）",
	})
	takedownActionID := p1Str(takedownWorkOut, "actionId")
	status, _, _ = anon.json(http.MethodGet, "/api/works/"+workID, nil, nil)
	if status != takedownStatus {
		t.Fatalf("下架后公开详情期望 %d，实际 %d", takedownStatus, status)
	}
	status, fixedOut, _ := anon.json(http.MethodGet, "/api/works/"+workID+"?version=1.0.0", nil, nil)
	if status != takedownStatus || p1Str(fixedOut, "error", "code") != "work_taken_down" {
		t.Fatalf("下架后固定版期望 %d work_taken_down（工作级优先），实际 %d %+v", takedownStatus, status, fixedOut)
	}
	status, _, _ = anon.json(http.MethodGet, regBase, nil, nil)
	if status != http.StatusGone && status != http.StatusNotFound {
		t.Fatalf("下架后 Registry 期望 410/404，实际 %d", status)
	}
	status, files, _ := owner.json(http.MethodGet, "/api/works/"+workID+"/versions/"+v1ID+"/files", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("下架后 owner 文件清单期望 200，实际 %d %+v", status, files)
	}
	status, _, _ = owner.json(http.MethodPost, "/api/works/"+workID+"/versions/"+v1ID+"/download-ticket", map[string]any{}, nil)
	if status >= 200 && status < 300 {
		t.Fatalf("下架后 owner 不应能签发下载票据（实际 %d）", status)
	}
	admin.mustStatus(http.StatusOK, http.MethodPost, "/api/admin/works/"+workID+"/restore", map[string]any{
		"actionId": takedownActionID, "internalReason": "P1 集成测试恢复",
	})
	if status, _ := anon.getWork(workID, ""); status != http.StatusOK {
		t.Fatalf("恢复后公开详情期望 200，实际 %d", status)
	}
}

// ---------- 6. 治理：下架/申诉/隔离 ----------

func TestP1GovernanceFlow(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "P1 治理作者")
	admin := e.register(t, "P1 治理管理员")
	e.promoteAdmin(t, admin)
	anon := e.newClient()
	anon.t = t

	work := p1CreateWork(t, owner, "P1 治理作品")
	workID := p1Str(work, "id")
	v1 := p1CreateVersion(t, owner, workID, "1.0.0", "index.html", htmlDoc("治理 v1"), nil)
	v1ID := p1Str(p1Version(v1), "id")
	p1Publish(t, owner, workID, v1ID)
	p1Public(t, owner, workID)

	// 后台总览默认无首次公开审批；后台列表含公开作品。
	status, overview, _ := admin.json(http.MethodGet, "/api/admin/overview", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("admin overview 失败: %d %+v", status, overview)
	}
	counts := p1Map(overview, "counts")
	if counts == nil {
		counts = overview
	}
	if pending, ok := counts["pendingApprovals"].(float64); ok && pending != 0 {
		t.Fatalf("auto 模式不应有待审批: %v", pending)
	}
	funnel := p1Map(overview, "funnel")
	if funnel == nil {
		t.Fatalf("admin overview 缺少 funnel 聚合: %+v", overview)
	}
	days, _ := funnel["days"].(float64)
	created, _ := funnel["worksCreated"].(float64)
	if days != 30 || created < 1 {
		t.Fatalf("funnel 聚合异常: %+v", funnel)
	}

	// 直接下架。
	out := admin.mustStatus(http.StatusOK, http.MethodPost, "/api/admin/works/"+workID+"/takedown", map[string]any{
		"category": "other", "internalReason": "P1 集成测试下架理由（不少于十个字）",
	})
	if p1Str(out, "actionId") == "" {
		t.Fatalf("下架响应缺少 actionId: %+v", out)
	}
	if status, _ := anon.getWork(workID, ""); status != http.StatusGone && status != http.StatusNotFound {
		t.Fatalf("下架后公开面期望 410/404，实际 %d", status)
	}
	// owner 看到下架原因与申诉入口。
	moderation := owner.mustStatus(http.StatusOK, http.MethodGet, "/api/works/"+workID+"/moderation", nil)
	if p1Str(moderation, "state") != "taken_down" {
		t.Fatalf("owner moderation 期望 taken_down: %+v", moderation)
	}
	// 申诉 → 管理员队列 → 受理恢复。
	appeal := owner.mustStatus(http.StatusCreated, http.MethodPost, "/api/works/"+workID+"/appeals", map[string]any{
		"message": "P1 集成测试申诉：作品为测试样例，请复核并恢复。",
	})
	appealID := p1Str(appeal, "id")
	if appealID == "" {
		t.Fatalf("申诉缺少 id: %+v", appeal)
	}
	queue := admin.mustStatus(http.StatusOK, http.MethodGet, "/api/admin/appeals?status=open", nil)
	found := false
	for _, item := range p1List(queue, "items") {
		if p1Str(item, "id") == appealID {
			found = true
		}
	}
	if !found {
		t.Fatalf("管理员申诉队列不含 %s: %+v", appealID, queue)
	}
	admin.mustStatus(http.StatusOK, http.MethodPost, "/api/admin/appeals/"+appealID+"/decide", map[string]any{
		"decision": "accepted", "reason": "P1 集成测试受理",
	})
	if status, _ := anon.getWork(workID, ""); status != http.StatusOK {
		t.Fatalf("申诉受理后公开面期望 200，实际 %d", status)
	}

	// 单版隔离 → 固定版 version_not_found → 恢复。
	takedownOut := admin.mustStatus(http.StatusOK, http.MethodPost, "/api/admin/works/"+workID+"/versions/"+v1ID+"/takedown", map[string]any{
		"category": "other", "internalReason": "P1 集成测试隔离版本（不少于十个字）",
	})
	versionActionID := p1Str(takedownOut, "actionId")
	status, fixed, _ := anon.json(http.MethodGet, "/api/works/"+workID+"?version=1.0.0", nil, nil)
	if status != http.StatusNotFound || p1Str(fixed, "error", "code") != "version_not_found" {
		t.Fatalf("隔离版固定链接期望 404 version_not_found，实际 %d %+v", status, fixed)
	}
	admin.mustStatus(http.StatusOK, http.MethodPost, "/api/admin/works/"+workID+"/versions/"+v1ID+"/restore", map[string]any{
		"actionId": versionActionID, "internalReason": "P1 集成测试恢复版本",
	})
	if status, _ := anon.getWork(workID, "1.0.0"); status != http.StatusOK {
		t.Fatalf("恢复隔离版后期望 200，实际 %d", status)
	}

	// 审计：治理动作有成功记录。
	var n int
	if err := e.store.Pool.QueryRow(context.Background(),
		`select count(*) from audit where target_id=$1 and result='success'`, workID).Scan(&n); err != nil {
		t.Fatalf("查询审计失败: %v", err)
	}
	if n == 0 {
		t.Fatalf("治理动作未写审计: target=%s", workID)
	}
}

// ---------- 7. 包标识 ----------

func TestP1PackageIdentity(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "P1 包名作者")
	anon := e.newClient()
	anon.t = t

	first := p1CreateWork(t, owner, "周报速写")
	firstID := p1Str(first, "id")
	firstPkg := p1Str(first, "packageName")
	pkgOwner, pkgSlug := p1OwnerSlug(t, firstPkg)
	if pkgOwner != owner.username {
		t.Fatalf("packageName owner=%q，期望 %q", pkgOwner, owner.username)
	}
	if !strings.HasPrefix(pkgSlug, "zhou-bao-su-xie") {
		t.Fatalf("中文标题应转拼音 slug，实际 %q", pkgSlug)
	}
	// 同 owner 重名 → 自动加 -2。
	second := p1CreateWork(t, owner, "周报速写")
	secondSlug := ""
	if pkg := p1Str(second, "packageName"); pkg != "" {
		_, secondSlug = p1OwnerSlug(t, pkg)
	}
	if secondSlug != pkgSlug+"-2" {
		t.Fatalf("重名 slug 期望 %q，实际 %q", pkgSlug+"-2", secondSlug)
	}
	// availability：已被占用 → 不可用并给建议。
	status, avail, _ := owner.json(http.MethodGet, "/api/packages/availability?slug="+p1EncodePath(pkgSlug), nil, nil)
	if status != http.StatusOK {
		t.Fatalf("availability 失败: %d %+v", status, avail)
	}
	if available, ok := avail["available"].(bool); !ok || available {
		t.Fatalf("已占用 slug 应 available=false: %+v", avail)
	}
	if len(p1List(avail, "suggestions")) == 0 {
		t.Fatalf("已占用 slug 应返回建议: %+v", avail)
	}

	// 首次发布前可改 slug；发布后 409 slug_locked。
	status, patched, _ := owner.json(http.MethodPatch, "/api/works/"+firstID, map[string]any{"slug": "p1-custom-slug"}, nil)
	if status != http.StatusOK {
		t.Fatalf("首次发布前改 slug 期望 200，实际 %d %+v", status, patched)
	}
	if pkg := p1Str(patched, "packageName"); !strings.HasSuffix(pkg, "/p1-custom-slug") {
		t.Fatalf("改 slug 后 packageName=%q", pkg)
	}
	v1 := p1CreateVersion(t, owner, firstID, "1.0.0", "index.html", htmlDoc("pkg id v1"), nil)
	p1Publish(t, owner, firstID, p1Str(p1Version(v1), "id"))
	p1Public(t, owner, firstID)
	status, locked, _ := owner.json(http.MethodPatch, "/api/works/"+firstID, map[string]any{"slug": "another-slug"}, nil)
	if status != http.StatusConflict || p1Str(locked, "error", "code") != "slug_locked" {
		t.Fatalf("首次发布后改 slug 期望 409 slug_locked，实际 %d %+v", status, locked)
	}
	// canonical 包名可解析到精确版本。
	status, resolved, _ := anon.json(http.MethodGet, "/api/packages/"+p1EncodePath(owner.username)+"/p1-custom-slug/1.0.0", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("canonical 包名解析失败: %d %+v", status, resolved)
	}
	if p1Str(resolved, "versionId") != p1Str(p1Version(v1), "id") {
		t.Fatalf("包解析 versionId 不匹配: %+v", resolved)
	}
}

// ---------- 8. 事件与统计 ----------

func TestP1AnalyticsDedupAndOwnerExclusion(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "P1 统计作者")
	anon := e.newClient()
	anon.t = t

	work := p1CreateWork(t, owner, "P1 统计作品")
	workID := p1Str(work, "id")
	v1 := p1CreateVersion(t, owner, workID, "1.0.0", "index.html", htmlDoc("analytics"), nil)
	v1ID := p1Str(p1Version(v1), "id")
	p1Publish(t, owner, workID, v1ID)
	p1Public(t, owner, workID)

	surface := map[string]string{
		"X-Yaji-Surface": "web",
		"Origin":         e.origin,
		"Referer":        e.origin + "/works/" + workID,
	}
	ownerStatsBefore := p1StatsViews(t, owner, workID)
	// owner 浏览不计入。
	if status, _ := owner.getWork(workID, ""); status != http.StatusOK {
		t.Fatalf("owner 读取详情失败: %d", status)
	}
	status, _, _ := owner.json(http.MethodGet, "/api/works/"+workID, nil, surface)
	if status != http.StatusOK {
		t.Fatalf("owner 带 surface 读取失败: %d", status)
	}
	if got := p1StatsViews(t, owner, workID); got != ownerStatsBefore {
		t.Fatalf("owner 浏览被计入 views: %v → %v", ownerStatsBefore, got)
	}
	// 匿名首次浏览计 1 次。
	if status, _, _ := anon.json(http.MethodGet, "/api/works/"+workID, nil, surface); status != http.StatusOK {
		t.Fatalf("匿名读取失败: %d", status)
	}
	afterFirst := p1StatsViews(t, owner, workID)
	if afterFirst != ownerStatsBefore+1 {
		t.Fatalf("匿名浏览应计 1 次：%v → %v", ownerStatsBefore, afterFirst)
	}
	// 30 分钟内重复浏览不重复计数。
	if status, _, _ := anon.json(http.MethodGet, "/api/works/"+workID, nil, surface); status != http.StatusOK {
		t.Fatalf("匿名第二次读取失败: %d", status)
	}
	if got := p1StatsViews(t, owner, workID); got != afterFirst {
		t.Fatalf("30 分钟内重复浏览被重复计数：%v → %v", afterFirst, got)
	}
	// 公开 stats 返回聚合 views（不含个体访客字段）。
	status, publicStats, _ := anon.json(http.MethodGet, "/api/works/"+workID+"/stats", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("公开 stats 失败: %d %+v", status, publicStats)
	}
	stats := p1Map(publicStats, "stats")
	if stats == nil {
		stats = publicStats
	}
	if v, ok := stats["views"].(float64); !ok || v < 0 {
		t.Fatalf("公开 stats.views 应为聚合数字，实际 %v", stats["views"])
	}
	// 事件表确实有 work.view 且没有原始 IP/UA 列。
	var events int
	if err := e.store.Pool.QueryRow(context.Background(),
		`select count(*) from analytics_events where work_id=$1 and event_type='work.view'`, workID).Scan(&events); err != nil {
		t.Fatalf("查询 analytics_events 失败: %v", err)
	}
	if events != 1 {
		t.Fatalf("work.view 事件期望 1 条（去重后），实际 %d", events)
	}
	var columns int
	if err := e.store.Pool.QueryRow(context.Background(),
		`select count(*) from information_schema.columns where table_name='analytics_events' and column_name in ('ip','ip_address','user_agent','raw_ip')`).Scan(&columns); err != nil {
		t.Fatalf("查询 analytics_events 列失败: %v", err)
	}
	if columns != 0 {
		t.Fatalf("analytics_events 不应保存原始 IP/UA 列，实际匹配 %d 列", columns)
	}
}

func p1StatsViews(t *testing.T, c *testClient, workID string) float64 {
	t.Helper()
	status, out, _ := c.json(http.MethodGet, "/api/works/"+workID+"/stats", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("读取 stats 失败: %d %+v", status, out)
	}
	stats := p1Map(out, "stats")
	if stats == nil {
		stats = out
	}
	v, _ := stats["views"].(float64)
	return v
}

// ---------- 9. 收藏随作品保留 ----------

func TestP1WorkLevelBookmarkPersistence(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "P1 收藏作者")
	viewer := e.register(t, "P1 收藏访客")

	work := p1CreateWork(t, owner, "P1 收藏作品")
	workID := p1Str(work, "id")
	v1 := p1CreateVersion(t, owner, workID, "1.0.0", "index.html", htmlDoc("bookmark v1"), nil)
	v1ID := p1Str(p1Version(v1), "id")
	p1Publish(t, owner, workID, v1ID)
	p1Public(t, owner, workID)

	viewer.mustStatus(http.StatusOK, http.MethodPut, "/api/works/"+workID+"/bookmark", nil)
	// 显式 versionId 必须 400 invalid（不忽略、不兼容）。
	status, explicit, _ := viewer.json(http.MethodPut, "/api/works/"+workID+"/bookmark", map[string]any{"versionId": v1ID}, nil)
	if status != http.StatusBadRequest || p1Str(explicit, "error", "code") != "invalid" {
		t.Fatalf("显式 versionId 期望 400 invalid，实际 %d %+v", status, explicit)
	}
	// 发新版、撤回旧版、转私再公开，收藏仍在。
	v2 := p1CreateVersion(t, owner, workID, "1.1.0", "index.html", htmlDoc("bookmark v2"), nil)
	p1Publish(t, owner, workID, p1Str(p1Version(v2), "id"))
	p1AssertBookmarked(t, viewer, workID)
	owner.mustStatus(http.StatusOK, http.MethodPost, "/api/works/"+workID+"/versions/"+v1ID+"/withdraw", map[string]any{"reason": "P1 收藏回归撤回"})
	p1AssertBookmarked(t, viewer, workID)
	owner.mustStatus(http.StatusOK, http.MethodPatch, "/api/works/"+workID, map[string]any{"visibility": "private"})
	p1AssertBookmarked(t, viewer, workID)
	owner.mustStatus(http.StatusOK, http.MethodPatch, "/api/works/"+workID, map[string]any{"visibility": "public"})
	p1AssertBookmarked(t, viewer, workID)
}

func p1AssertBookmarked(t *testing.T, c *testClient, workID string) {
	t.Helper()
	out := c.mustStatus(http.StatusOK, http.MethodGet, "/api/me/bookmarks", nil)
	for _, item := range p1List(out, "items") {
		if p1Str(item, "work", "id") == workID || p1Str(item, "id") == workID {
			return
		}
	}
	t.Fatalf("收藏列表不含作品 %s: %+v", workID, out)
}
