package dist

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"
)

func sampleFiles() []File {
	return []File{
		{Path: "SKILL.md", Data: []byte("# 周报速写\n\n把散落笔记整理成周报。\n")},
		{Path: "docs/guide.md", Data: []byte("使用说明\n")},
		{Path: "docs/示例/周报.md", Data: []byte("中文路径示例\n")},
		{Path: "scripts/run.sh", Data: []byte("#!/bin/sh\necho ok\n")},
	}
}

func TestBuildIsDeterministic(t *testing.T) {
	files := sampleFiles()
	first, err := Build(files)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	reversed := make([]File, 0, len(files))
	for i := len(files) - 1; i >= 0; i-- {
		reversed = append(reversed, files[i])
	}
	second, err := Build(reversed)
	if err != nil {
		t.Fatalf("Build reversed: %v", err)
	}
	if !bytes.Equal(first.Tarball, second.Tarball) {
		t.Fatal("同一组文件在不同输入顺序下 tarball 字节不同")
	}
	if first.SHA256 != second.SHA256 {
		t.Fatalf("dist_sha256 不一致: %s != %s", first.SHA256, second.SHA256)
	}
	if first.Size != int64(len(first.Tarball)) {
		t.Fatalf("size=%d 与 tarball 长度 %d 不一致", first.Size, len(first.Tarball))
	}
	if first.Format != Format {
		t.Fatalf("format=%q 期望 %q", first.Format, Format)
	}
}

func TestGoldenHash(t *testing.T) {
	got, err := Build(sampleFiles())
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	const golden = "ff7d7bf13d1532a8614fc99a443f76ce4c18a8e41c488034f94ce9ad3cc75d46"
	if got.SHA256 != golden {
		t.Fatalf("dist_sha256 漂移：got %s，golden %s（若有意变更格式须提升 dist.Format 并更新测试）", got.SHA256, golden)
	}
}

func TestTarballStructure(t *testing.T) {
	res, err := Build(sampleFiles())
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	// gzip 头固定：mtime 0、OS 255、无文件名。
	zr, err := gzip.NewReader(bytes.NewReader(res.Tarball))
	if err != nil {
		t.Fatalf("gzip.NewReader: %v", err)
	}
	if !zr.ModTime.IsZero() && zr.ModTime.Unix() != 0 {
		t.Fatalf("gzip mtime 未归一: %v", zr.ModTime)
	}
	if zr.OS != 255 {
		t.Fatalf("gzip OS=%d 期望 255", zr.OS)
	}
	tr := tar.NewReader(zr)

	var names []string
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("读取 tar: %v", err)
		}
		names = append(names, hdr.Name)
		if hdr.Uid != 0 || hdr.Gid != 0 {
			t.Fatalf("%s uid/gid 未归一: %d/%d", hdr.Name, hdr.Uid, hdr.Gid)
		}
		if hdr.Uname != "" || hdr.Gname != "" {
			t.Fatalf("%s 写入了用户名/组名", hdr.Name)
		}
		if !hdr.ModTime.Equal(time.Unix(0, 0).UTC()) {
			t.Fatalf("%s mtime 未固定为 epoch: %v", hdr.Name, hdr.ModTime)
		}
		if hdr.Typeflag == tar.TypeSymlink {
			t.Fatalf("%s 不允许符号链接", hdr.Name)
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if hdr.Mode != 0o755 {
				t.Fatalf("目录 %s 权限 %o 期望 755", hdr.Name, hdr.Mode)
			}
		case tar.TypeReg:
			if hdr.Mode != 0o644 {
				t.Fatalf("文件 %s 权限 %o 期望 644", hdr.Name, hdr.Mode)
			}
		}
	}
	// 目录必须排在子项之前，整体字典序稳定。
	if len(names) != len(sampleFiles())+3 { // docs、docs/示例、scripts 三个目录
		t.Fatalf("条目数 %d 不符合预期: %v", len(names), names)
	}
	for i := 1; i < len(names); i++ {
		if names[i-1] > names[i] {
			t.Fatalf("tar 条目未按路径排序: %v", names)
		}
	}
	// 中文路径必须可解出且不变成乱码。
	found := false
	for _, n := range names {
		if strings.HasSuffix(n, "周报.md") {
			found = true
		}
	}
	if !found {
		t.Fatalf("缺少中文路径条目: %v", names)
	}
}

func TestBuildRejectsUnsafePaths(t *testing.T) {
	cases := []struct {
		name  string
		files []File
	}{
		{"absolute", []File{{Path: "/etc/passwd", Data: []byte("x")}}},
		{"dotdot", []File{{Path: "docs/../secret.md", Data: []byte("x")}}},
		{"backslash", []File{{Path: `docs\a.md`, Data: []byte("x")}}},
		{"empty", []File{{Path: "", Data: []byte("x")}}},
		{"duplicate", []File{{Path: "a.md", Data: []byte("1")}, {Path: "a.md", Data: []byte("2")}}},
		{"file-dir-conflict", []File{{Path: "a", Data: []byte("1")}, {Path: "a/b.md", Data: []byte("2")}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Build(tc.files); err == nil {
				t.Fatal("期望拒绝非法路径，实际通过")
			}
		})
	}
	if _, err := Build(nil); err != ErrNoFiles {
		t.Fatalf("空文件列表错误=%v 期望 ErrNoFiles", err)
	}
}

func TestManifestDeterministic(t *testing.T) {
	files := sampleFiles()
	res, err := Build(files)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	license := json.RawMessage(`{"kind":"spdx","id":"MIT"}`)
	first, sha1, err := BuildManifest(res, "@linjian/weekly-notes", "1.2.0", "doc", files, license, nil)
	if err != nil {
		t.Fatalf("BuildManifest: %v", err)
	}
	reversed := make([]File, 0, len(files))
	for i := len(files) - 1; i >= 0; i-- {
		reversed = append(reversed, files[i])
	}
	second, sha2, err := BuildManifest(res, "@linjian/weekly-notes", "1.2.0", "doc", reversed, license, nil)
	if err != nil {
		t.Fatalf("BuildManifest reversed: %v", err)
	}
	if !bytes.Equal(first, second) || sha1 != sha2 {
		t.Fatal("清单不随输入顺序稳定")
	}
	var m Manifest
	if err := json.Unmarshal(first, &m); err != nil {
		t.Fatalf("清单 JSON 非法: %v", err)
	}
	if m.Schema != ManifestSchema || m.Dist.SHA256 != "sha256:"+res.SHA256 || m.Tool != ToolVersion {
		t.Fatalf("清单字段不符: %+v", m)
	}
	if len(m.Files) != len(files) {
		t.Fatalf("清单文件数 %d != %d", len(m.Files), len(files))
	}
	for _, f := range m.Files {
		if len(f.SHA256) != len("sha256:")+64 || f.SHA256[:7] != "sha256:" {
			t.Fatalf("清单文件摘要未使用 sha256: 前缀: %+v", f)
		}
	}
	for i := 1; i < len(m.Files); i++ {
		if m.Files[i-1].Path > m.Files[i].Path {
			t.Fatal("清单文件未按路径排序")
		}
	}
	if bytes.Contains(first, []byte(`\u003c`)) {
		t.Fatal("清单不应转义 HTML 字符")
	}
}

func TestManifestValidatesRequiredFields(t *testing.T) {
	res := &Result{SHA256: "x", Size: 1, Format: Format}
	if _, _, err := BuildManifest(res, "", "1.0.0", "doc", sampleFiles(), nil, nil); err == nil {
		t.Fatal("缺少 package 时应报错")
	}
	if _, _, err := BuildManifest(res, "@a/b", "1.0.0", "", sampleFiles(), nil, nil); err == nil {
		t.Fatal("缺少 kind 时应报错")
	}
}
