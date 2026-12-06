package api

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"strings"
	"testing"
)

func TestInlineVersionFilesZip(t *testing.T) {
	zipBytes, err := inlineVersionFilesZip([]inlineVersionFile{
		{Path: "SKILL.md", Content: "# hello"},
		{Path: "assets/logo.bin", Content: base64.StdEncoding.EncodeToString([]byte{0x00, 0x01, 0xff}), Encoding: "base64"},
	})
	if err != nil {
		t.Fatalf("inlineVersionFilesZip: %v", err)
	}
	zr, err := zip.NewReader(bytes.NewReader(zipBytes), int64(len(zipBytes)))
	if err != nil {
		t.Fatalf("zip reader: %v", err)
	}
	if len(zr.File) != 2 {
		t.Fatalf("zip entries = %d, want 2", len(zr.File))
	}
	seen := map[string]bool{}
	for _, f := range zr.File {
		seen[f.Name] = true
	}
	if !seen["SKILL.md"] || !seen["assets/logo.bin"] {
		t.Fatalf("zip entries = %v", seen)
	}
}

func TestInlineVersionFilesZipRejectsUnsafe(t *testing.T) {
	cases := []struct {
		name  string
		files []inlineVersionFile
		want  string
	}{
		{name: "absolute", files: []inlineVersionFile{{Path: "/etc/passwd", Content: "x"}}, want: "相对路径"},
		{name: "traversal", files: []inlineVersionFile{{Path: "../secret", Content: "x"}}, want: "相对路径"},
		{name: "windows drive", files: []inlineVersionFile{{Path: "C:/secret", Content: "x"}}, want: "相对路径"},
		{name: "nul", files: []inlineVersionFile{{Path: "a\x00b", Content: "x"}}, want: "相对路径"},
		{name: "duplicate", files: []inlineVersionFile{{Path: "a.md", Content: "x"}, {Path: "a.md", Content: "y"}}, want: "重复"},
		{name: "bad base64", files: []inlineVersionFile{{Path: "a.bin", Content: "!!!", Encoding: "base64"}}, want: "base64"},
		{name: "too large", files: []inlineVersionFile{{Path: "a.txt", Content: strings.Repeat("x", 4<<20+1)}}, want: "4 MiB"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := inlineVersionFilesZip(tc.files); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want contains %q", err, tc.want)
			}
		})
	}
}
