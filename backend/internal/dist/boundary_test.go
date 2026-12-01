package dist

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"strings"
	"testing"
)

// 有效 USTAR 边界：单段 ≤100、prefix ≤155、总长 ≤255 用 USTAR；否则 GNU。
func TestFormatForBoundaries(t *testing.T) {
	mk := func(n int) string { return strings.Repeat("a", n) }
	cases := []struct {
		name string
		path string
		want tar.Format
	}{
		{"短路径", "SKILL.md", tar.FormatUSTAR},
		{"单段100", mk(100), tar.FormatUSTAR},
		{"单段101", mk(101), tar.FormatGNU},
		{"单段105", mk(105), tar.FormatGNU},
		{"目录+单段100", mk(50) + "/" + mk(100), tar.FormatUSTAR},
		{"目录+单段101", mk(50) + "/" + mk(101), tar.FormatGNU},
		{"prefix155+name100总长256", mk(155) + "/" + mk(100), tar.FormatGNU},
		{"prefix156", mk(156) + "/x", tar.FormatGNU},
		{"总长256", mk(150) + "/" + mk(105), tar.FormatGNU},
		{"中文", "文档/README.md", tar.FormatGNU},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			if got := formatFor(tt.path); got != tt.want {
				t.Fatalf("formatFor(len=%d) = %v, want %v", len(tt.path), got, tt.want)
			}
		})
	}
}

func tarNames(t *testing.T, data []byte) []string {
	t.Helper()
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("gzip: %v", err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	var names []string
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("tar: %v", err)
		}
		names = append(names, hdr.Name)
	}
	return names
}

func TestBuildLongSingleSegmentASCII(t *testing.T) {
	// P1-16 复现：105 字节 ASCII 单段名必须可打包（旧逻辑误用 USTAR 会 WriteHeader 失败）。
	name := strings.Repeat("a", 105)
	res, err := Build([]File{{Path: name, Data: []byte("x")}})
	if err != nil {
		t.Fatalf("105B ASCII 名不应失败：%v", err)
	}
	if res.Format != Format || res.Size == 0 {
		t.Fatalf("结果异常：%+v", res)
	}
	names := tarNames(t, res.Tarball)
	if len(names) != 1 || names[0] != name {
		t.Fatalf("tar 条目 = %v", names)
	}
	if len(res.SHA256) != 64 {
		t.Fatalf("sha256 = %q", res.SHA256)
	}
}

func TestBuildEmptyFile(t *testing.T) {
	files := []File{{Path: "empty.txt", Data: nil}, {Path: "README.md", Data: []byte("# hi")}}
	res, err := Build(files)
	if err != nil {
		t.Fatalf("空文件应可打包：%v", err)
	}
	if res.Size == 0 {
		t.Fatalf("tarball 不应为空")
	}
	// 清单允许 size=0，sha256 为「空字节」摘要。
	manifest, hexSum, err := BuildManifest(res, "@linjian/empty", "1.0.0", "bundle", files, nil, nil)
	if err != nil {
		t.Fatalf("BuildManifest: %v", err)
	}
	if len(manifest) == 0 || len(hexSum) != 64 {
		t.Fatalf("manifest 异常")
	}
	emptySHA := sha256.Sum256(nil)
	want := "sha256:" + hex.EncodeToString(emptySHA[:])
	if !bytes.Contains(manifest, []byte(`"size":0`)) || !bytes.Contains(manifest, []byte(want)) {
		t.Fatalf("manifest 应包含 size:0 与空字节 sha256：%s", manifest)
	}
	ref := Ref(files[0])
	if ref.Size != 0 || ref.SHA256 != hex.EncodeToString(emptySHA[:]) {
		t.Fatalf("FileRef = %+v", ref)
	}
}

func TestBuildBoundaryDeterministic(t *testing.T) {
	files := []File{
		{Path: strings.Repeat("a", 105), Data: []byte("long")},
		{Path: strings.Repeat("目录", 40) + "/README.md", Data: []byte("中文")},
		{Path: "empty.bin", Data: nil},
	}
	a, err := Build(files)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	// 输入顺序不影响字节。
	rev := []File{files[2], files[1], files[0]}
	b, err := Build(rev)
	if err != nil {
		t.Fatalf("Build rev: %v", err)
	}
	if a.SHA256 != b.SHA256 || !bytes.Equal(a.Tarball, b.Tarball) {
		t.Fatalf("字节不确定性：%s != %s", a.SHA256, b.SHA256)
	}
	names := tarNames(t, a.Tarball)
	if len(names) != 4 { // 3 个文件 + 中文目录条目
		t.Fatalf("条目数 = %d，names=%v", len(names), names)
	}
}
