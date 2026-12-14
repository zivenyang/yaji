package api

import (
	"testing"

	"yaji/internal/model"
)

func TestValidCoverKey(t *testing.T) {
	for _, key := range []string{"notes", "atlas", "spectrum", "title"} {
		if !validCoverKey(key) {
			t.Fatalf("应允许封面 %q", key)
		}
	}
	for _, key := range []string{"", "upload:abc", "../x", "unknown"} {
		if validCoverKey(key) {
			t.Fatalf("应拒绝封面 %q", key)
		}
	}
}

func TestCoverURLFor(t *testing.T) {
	w := &model.Work{ID: "wk_1", Cover: "notes"}
	if got := coverURLFor(w); got != "" {
		t.Fatalf("模板封面不应返回 URL: %q", got)
	}
	w.Cover = "upload:abc"
	if got := coverURLFor(w); got != "/api/works/wk_1/cover" {
		t.Fatalf("上传封面 URL=%q", got)
	}
}

func TestPendingCoverFollowsClassifiedType(t *testing.T) {
	cover, _, _ := defaultWorkDesign("")
	if cover != "title" || !validCoverKey("files") {
		t.Fatal("pending works and file bundles need valid cover templates")
	}
}
