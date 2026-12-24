package api

import (
	"strings"
	"testing"
)

func TestM4MarkdownLimits(t *testing.T) {
	f := doc{"path": "周报.MD", "encoding": "utf8", "content": strings.Repeat("a", 128<<10)}
	args := doc{"semver": "v1.0.0", "publish": false, "creation": doc{}, "license": doc{"kind": "spdx", "id": "MIT"}, "files": []any{f}}
	if !validDraftFile(args) {
		t.Fatal("128 KiB")
	}
	f["content"] = strings.Repeat("a", (128<<10)+1)
	if validDraftFile(args) {
		t.Fatal("oversize")
	}
	f["content"] = "ok"
	for _, path := range []string{".hidden.md", "a/evil.md", "..\\bad.md", "a.txt", "\tfile.md"} {
		f["path"] = path
		if validDraftFile(args) {
			t.Fatal(path)
		}
	}
	f["path"] = "one.md"
	args["files"] = []any{f, f}
	if validDraftFile(args) {
		t.Fatal("extra file")
	}
}
