package api

import (
	"testing"

	"yaji/internal/config"
)

func TestToolLinksForWorkAndVersion(t *testing.T) {
	s := &Server{Cfg: &config.Config{PublicOrigin: "https://yaji.example/"}}

	work := map[string]any{"work": map[string]any{"id": "wk_1", "visibility": "public"}}
	links := s.toolLinks(work)
	if links["studio"] != "https://yaji.example/studio/works/wk_1" || links["public"] != "https://yaji.example/works/wk_1" {
		t.Fatalf("work links = %+v", links)
	}

	published := map[string]any{
		"work":    map[string]any{"id": "wk_1", "visibility": "public"},
		"version": map[string]any{"id": "ver_1", "workId": "wk_1", "status": "published"},
	}
	links = s.toolLinks(published)
	if links["studio"] != "https://yaji.example/studio/works/wk_1/versions/ver_1" ||
		links["public"] != "https://yaji.example/works/wk_1?version=ver_1" {
		t.Fatalf("published links = %+v", links)
	}

	ready := map[string]any{
		"work":    map[string]any{"id": "wk_1", "visibility": "private"},
		"version": map[string]any{"id": "ver_1", "workId": "wk_1", "status": "ready"},
	}
	links = s.toolLinks(ready)
	if links["studio"] != "https://yaji.example/studio/works/wk_1/versions/ver_1" {
		t.Fatalf("ready studio link = %+v", links)
	}
	if _, ok := links["public"]; ok {
		t.Fatalf("private ready version must not get public link: %+v", links)
	}

	if got := (&Server{}).toolLinks(work); got != nil {
		t.Fatalf("empty origin should not produce links: %+v", got)
	}
}
