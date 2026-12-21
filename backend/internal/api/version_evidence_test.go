package api

import (
	"encoding/json"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"yaji/internal/db"
	"yaji/internal/model"
)

func TestVersionEvidenceUnavailable(t *testing.T) {
	// A closed pool deterministically fails the evidence query before any connection.
	pool, err := pgxpool.New(t.Context(), "postgres://localhost/yaji_test?pool_min_conns=0")
	if err != nil {
		t.Fatal(err)
	}
	pool.Close()
	s := &Server{Store: &db.Store{Pool: pool}}
	v := &model.WorkVersion{ID: "ver_test", WorkID: "wk_test", Status: "published"}
	view, err := s.buildVersionView(t.Context(), nil, &model.Work{ID: v.WorkID}, v, false)
	if err != nil {
		t.Fatal(err)
	}
	var payload map[string]any
	if err := json.Unmarshal(mustJSON(view), &payload); err != nil {
		t.Fatal(err)
	}
	records, ok := payload["evidence"].([]any)
	if payload["id"] != v.ID || payload["evidenceUnavailable"] != true || !ok || len(records) != 0 {
		t.Fatal(payload)
	}
}
