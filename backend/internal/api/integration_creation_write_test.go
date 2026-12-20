package api_test

import (
	"context"
	"testing"
	"time"
)

// Preflight sees the committed (eligible) state. Commit the competing change
// only after the version writer has actually queued on the affected row.
func TestCreativeReturnRechecksLockedSources(t *testing.T) {
	type obj = map[string]any
	e := getEnv(t)
	owner, maker := e.register(t, "方法作者"), e.register(t, "成果作者")
	authorToken, _, _ := oauthFlowMCP(t, owner, "http://127.0.0.1:53682/rc9-source", "yaji:read yaji:publish")
	makerToken, _, _ := oauthFlowMCP(t, maker, "http://127.0.0.1:53682/rc9-result", "yaji:read yaji:publish")
	args := func(work string, declaration obj) obj {
		return obj{"workId": work, "semver": "1.0.0", "creation": declaration,
			"files": []obj{{"path": "prompt.md", "content": "测试内容"}}}
	}
	publish := func(title string, declaration obj) (string, string) {
		t.Helper()
		w := owner.createWork(title, "prompt")
		v := resumeCall(t, e, authorToken, "create_version", args(w, declaration))["version"].(obj)["id"].(string)
		e.publishPublic(t, owner, nil, w, v)
		return w, v
	}
	cap := obj{"task": "编写周报", "input": "进展", "output": "周报", "usage": "按日期编排"}
	dep, dv := publish("必要依赖", obj{"capability": cap})
	method, mv := publish("周报方法", obj{"capability": cap, "relations": []obj{{"kind": "depends_on", "versionId": dv}}})
	original, ov := publish("周报示范", obj{"relations": []obj{{"kind": "created_with", "versionId": mv}}})
	result := maker.createWork("我的周报", "prompt")
	pin := obj{"origin": e.origin, "workId": original, "versionId": ov, "methodVersionId": mv}
	draft := args(result, obj{"reuse": pin})
	for _, tc := range []struct{ id, change, code string }{
		{original, `update works set visibility='private' where id=$1 returning pg_backend_pid()`, "invalid"},
		{method, `update works set allow_download=false where id=$1 returning pg_backend_pid()`, "invalid"},
		{dep, `update works set allow_download=false where id=$1 returning pg_backend_pid()`, "invalid"},
		{result, `update works set archived_at=now() where id=$1 returning pg_backend_pid()`, "work_archived"},
		{result, `update works set moderation_state='taken_down',taken_down_at=now() where id=$1 returning pg_backend_pid()`, "work_taken_down"},
	} {
		id, change := tc.id, tc.change
		tx, err := e.store.Pool.Begin(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		var holder int
		if err := tx.QueryRow(t.Context(), change, id).Scan(&holder); err != nil {
			_ = tx.Rollback(t.Context())
			t.Fatal(err)
		}
		committed := make(chan error, 1)
		go func() {
			defer tx.Rollback(context.Background())
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			for {
				var waiting bool
				err := e.store.QueryRow(ctx, `select exists(select from pg_stat_activity
                    where datname=current_database() and $1=any(pg_blocking_pids(pid)))`, holder).Scan(&waiting)
				if err != nil {
					committed <- err
					return
				}
				if waiting {
					committed <- tx.Commit(ctx)
					return
				}
				time.Sleep(10 * time.Millisecond)
			}
		}()
		bad, out := mcpCallTool(t, e.origin, makerToken, "yaji_create_version", draft, "")
		if err := waitChan(t, committed, "回流写入等待并发更新", 10*time.Second); err != nil {
			t.Fatal(id, err)
		}
		if !bad || out["code"] != tc.code {
			t.Fatalf("stale attribution accepted for %s: %v", id, out)
		}
		var rows int
		if err := e.store.QueryRow(t.Context(), `select count(*) from work_versions where work_id=$1`, result).Scan(&rows); err != nil || rows != 0 {
			t.Fatalf("stale return persisted %d versions: %v", rows, err)
		}
		reset := `update works set visibility='public', allow_download=true where id=$1`
		if id == result {
			// Git must stop before a fetch or creation of an import job, too.
			status, body, _ := maker.json("POST", "/api/works/"+result+"/git-import", obj{"semver": "1.0.0", "creation": draft["creation"]}, nil)
			if (status != 409 && status != 410) || body["error"].(obj)["code"] != tc.code {
				t.Fatal(status, body)
			}
			if err := e.store.QueryRow(t.Context(), `select count(*) from jobs where target_id=$1`, result).Scan(&rows); err != nil || rows != 0 {
				t.Fatalf("blocked return started %d import jobs: %v", rows, err)
			}
			reset = `update works set archived_at=null, moderation_state='clear', taken_down_at=null where id=$1`
		}
		if _, err := e.store.Exec(t.Context(), reset, id); err != nil {
			t.Fatal(err)
		}
	}
	// With all targets available again the same draft can be created.
	version := resumeCall(t, e, makerToken, "create_version", draft)["version"].(obj)
	recipe := resumeCall(t, e, makerToken, "get_creation_recipe", obj{"versionId": version["id"]})
	sources := recipe["sources"].([]any)
	if len(sources) != 2 || sources[0].(obj)["versionId"] != ov || sources[1].(obj)["versionId"] != mv {
		t.Fatal(recipe)
	}
}
