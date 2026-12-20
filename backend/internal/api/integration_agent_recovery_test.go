package api_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"yaji/internal/db"
)

// Use a separate socket but run the real HTTP/JSON-RPC handler and the same
// PostgreSQL/RustFS. Once the handler has returned, close the connection before
// sending any headers or body to the caller, without recording a transcript.
func dropAgentReply(t *testing.T, e *testEnv, path, method, bearer, key, contentType string, raw []byte) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := httptest.NewRecorder()
		e.apiServer.Config.Handler.ServeHTTP(rec, r)
		if rec.Code >= 300 || bytes.Contains(rec.Body.Bytes(), []byte(`"isError":true`)) {
			t.Errorf("handler before disconnect: HTTP %d, response rejected", rec.Code)
		}
		conn, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		_ = conn.Close()
	}))
	defer server.Close()
	req, err := http.NewRequest(method, server.URL+path, bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Authorization", "Bearer "+bearer)
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	resp, err := server.Client().Do(req)
	if resp != nil {
		resp.Body.Close()
	}
	if err == nil {
		t.Fatal("client unexpectedly received a response")
	}
}

func TestAgentAtomicRecovery(t *testing.T) {
	e := getEnv(t)
	ctx := context.Background()
	owner := e.register(t, "续办维护者")
	admin := e.register(t, "续办审批者")
	e.promoteAdmin(t, admin)
	reporter := e.register(t, "续办使用者")
	const redirect = "http://127.0.0.1:53682/callback"
	ownerToken, _, _ := oauthFlowScope(t, owner, redirect, "yaji:read yaji:publish")
	reporterToken, _, _ := oauthFlowScope(t, reporter, redirect, "yaji:read yaji:feedback")
	ownerMCPToken, _, _ := oauthFlowMCP(t, owner, redirect, "yaji:read yaji:publish")
	reporterMCPToken, _, _ := oauthFlowMCP(t, reporter, redirect, "yaji:read yaji:feedback")
	fixedWork := owner.createWork("续办反馈源", "site")
	version := owner.createVersion(fixedWork, "v1.0.0", "index.html", htmlDoc("v1"))
	versionID := version["id"].(string)
	e.publishPublic(t, owner, admin, fixedWork, versionID)

	// Fault before the idempotency response insert, after SQL handlers wrote
	// their business state and success audit (including nested transactions).
	// A rejected transaction must leave none of those writes visible.
	if _, err := e.store.Exec(ctx, `create function yaji_test_reject_result() returns trigger language plpgsql as $$
		begin
			if new.key like 'atomic-fault-%' then raise exception 'injected result write failure'; end if;
			return new;
		end $$`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := e.store.Exec(ctx, `drop function yaji_test_reject_result() cascade`); err != nil {
			t.Error(err)
		}
	})

	for _, protocol := range []string{"HTTP", "MCP"} {
		for _, action := range []string{"work.create", "report.submit", "version.create", "version.publish"} {
			t.Run(protocol+"/"+action, func(t *testing.T) {
				key := "atomic-fault-" + protocol + "-" + action
				ownerCallToken, reporterCallToken := ownerToken, reporterToken
				if protocol == "MCP" {
					ownerCallToken, reporterCallToken = ownerMCPToken, reporterMCPToken
				}
				method, path, tool, bearer := "POST", "/api/works", "yaji_create_work", ownerCallToken
				title := "续办 " + protocol + " " + action
				args := map[string]any{"title": title, "kind": "site"}
				var stateSQL string
				var stateArg, uploadID string
				switch action {
				case "work.create":
					stateSQL, stateArg = `select id from works where title=$1`, title
				case "report.submit":
					bearer = reporterCallToken
					path, tool = "/api/works/"+fixedWork+"/reports", "yaji_submit_report"
					args = map[string]any{"versionId": versionID, "category": "other", "detail": title}
					if protocol == "MCP" {
						args["workId"] = fixedWork
					}
					stateSQL, stateArg = `select id from reports where detail=$1`, title
				case "version.create":
					w := owner.createWork(title, "site")
					data := htmlDoc(title)
					u := owner.mustStatus(201, "POST", "/api/transfers/uploads", map[string]any{
						"filename": "index.html", "size": len(data), "sha256": fmt.Sprintf("%x", sha256.Sum256(data)),
					})
					if status, _, _ := owner.do("PUT", u["url"].(string), data, "application/octet-stream", nil); status != 200 {
						t.Fatalf("fixture upload failed: HTTP %d", status)
					}
					uploadID = u["uploadId"].(string)
					path, tool = "/api/works/"+w+"/versions", "yaji_create_version"
					args = map[string]any{"semver": "v1.2.1", "notes": "fix", "uploadId": uploadID}
					if protocol == "MCP" {
						args["workId"] = w
					}
					stateSQL, stateArg = `select id from work_versions where work_id=$1`, w
				case "version.publish":
					w := owner.createWork(title, "site")
					v := owner.createVersion(w, "v1.0.0", "index.html", htmlDoc(title))["id"].(string)
					path, tool = "/api/works/"+w+"/versions/"+v+"/publish", "yaji_publish_version"
					args = map[string]any{}
					if protocol == "MCP" {
						args["workId"], args["versionId"] = w, v
					}
					stateSQL, stateArg = `select id from work_versions where id=$1 and status='published'`, v
				}
				type row struct{ ID string }
				state := func() []row {
					rows, err := db.All[row](ctx, e.store, stateSQL, stateArg)
					if err != nil {
						t.Fatal(err)
					}
					return rows
				}
				client := e.newClient()
				client.t = t
				head := map[string]string{"Authorization": "Bearer " + bearer, "Idempotency-Key": key}
				raw, _ := json.Marshal(args)
				contentType := "application/json"
				if protocol == "HTTP" && action == "version.create" {
					var body bytes.Buffer
					writer := multipart.NewWriter(&body)
					for k, v := range args {
						if err := writer.WriteField(k, v.(string)); err != nil {
							t.Fatal(err)
						}
					}
					if err := writer.Close(); err != nil {
						t.Fatal(err)
					}
					raw, contentType = body.Bytes(), writer.FormDataContentType()
				}
				httpCall := func() (int, map[string]any, http.Header) {
					status, hdr, response := client.do(method, path, raw, contentType, head)
					var out map[string]any
					if err := json.Unmarshal(response, &out); err != nil {
						t.Fatal(err)
					}
					return status, out, hdr
				}
				if _, err := e.store.Exec(ctx, `create trigger yaji_test_reject_result before insert on idempotency_keys
					for each row execute function yaji_test_reject_result()`); err != nil {
					t.Fatal(err)
				}
				if protocol == "HTTP" {
					status, out, _ := httpCall()
					if status != 500 || out["error"].(map[string]any)["code"] != "retry_same_key" {
						t.Fatalf("HTTP precommit fault: %d %+v", status, out)
					}
				} else if isErr, out := mcpCallTool(t, e.origin, bearer, tool, args, key); !isErr || out["code"] != "retry_same_key" {
					t.Fatalf("MCP precommit fault: %v %+v", isErr, out)
				}
				if _, err := e.store.Exec(ctx, `drop trigger yaji_test_reject_result on idempotency_keys`); err != nil {
					t.Fatal(err)
				}
				if len(state()) != 0 {
					t.Fatal("precommit fault left committed business state")
				}
				if uploadID != "" {
					var status string
					if err := e.store.QueryRow(ctx, `select status from uploads where id=$1`, uploadID).Scan(&status); err != nil || status != "uploaded" {
						t.Fatalf("rollback consumed upload: %q %v", status, err)
					}
				}
				if protocol == "HTTP" {
					dropAgentReply(t, e, path, method, bearer, key, contentType, raw)
				} else {
					payload := map[string]any{"jsonrpc": "2.0", "id": 117, "method": "tools/call", "params": map[string]any{
						"name": tool, "arguments": args, "_meta": map[string]any{"idempotency_key": key},
					}}
					rpc, _ := json.Marshal(payload)
					dropAgentReply(t, e, "/mcp", "POST", bearer, "", "application/json", rpc)
				}
				rows := state()
				if len(rows) != 1 {
					t.Fatalf("postcommit disconnect left %d objects, want 1", len(rows))
				}
				id := rows[0].ID
				var op string
				if err := e.store.QueryRow(ctx, `select operation_id from idempotency_keys where key=$1`, key).Scan(&op); err != nil || op == "" {
					t.Fatalf("missing atomic operation result: %v", err)
				}
				if protocol == "HTTP" {
					status, out, h := httpCall()
					obj := out
					for _, k := range []string{"version", "report"} {
						if nested, ok := out[k].(map[string]any); ok {
							obj = nested
						}
					}
					if status >= 300 || obj["id"] != id || h.Get("X-Operation-Id") != op || h.Get("Idempotent-Replayed") != "true" {
						t.Fatalf("HTTP replay lost original result: %d %+v", status, out)
					}
				} else {
					isErr, out := mcpCallTool(t, e.origin, bearer, tool, args, key)
					if isErr || out["operationId"] != op || out["idempotentReplayed"] != true || !strings.Contains(fmt.Sprint(out["object"]), id) {
						t.Fatalf("MCP replay lost original result: %v %+v", isErr, out)
					}
				}
				var audits int
				if err := e.store.QueryRow(ctx, `select count(*) from audit where action=$1 and target_id=$2 and result='success'`, action, id).Scan(&audits); err != nil || audits != 1 || len(state()) != 1 {
					t.Fatalf("duplicate or missing state/audit: audits=%d err=%v", audits, err)
				}
				var opCount int
				if err := e.store.QueryRow(ctx, `select count(*) from operations where action=(select action from operations where id=$1) and actor_id=(select actor_id from operations where id=$1) and created_at >= (select created_at from operations where id=$1)`, op).Scan(&opCount); err != nil || opCount != 1 {
					t.Fatalf("replay created another operation: count=%d err=%v", opCount, err)
				}
				var opStatus string
				if err := e.store.QueryRow(ctx, `select status from operations where id=$1`, op).Scan(&opStatus); err != nil || opStatus != "succeeded" {
					t.Fatalf("recovered operation not succeeded: %q %v", opStatus, err)
				}
				t.Logf("%s object=%s operation=%s successAudits=%d", action, id, op, audits)
			})
		}
	}
}

func TestAgentIdempotencyActiveLock(t *testing.T) {
	e := getEnv(t)
	ctx := context.Background()
	owner := e.register(t, "进行中操作")
	token, _, _ := oauthFlowMCP(t, owner, "http://127.0.0.1:53682/callback", "yaji:read yaji:publish")
	for _, route := range []string{"POST /api/works", "mcp:yaji_create_work"} {
		const key = "active-request-lock"
		args := map[string]any{"title": route, "kind": "site"}
		err := e.store.WithTx(ctx, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, `select pg_advisory_xact_lock(hashtextextended(jsonb_build_array($1::text,$2::text,$3::text)::text, 0))`, "user:"+owner.userID, route, key); err != nil {
				return err
			}
			if route == "POST /api/works" {
				status, out, _ := owner.json("POST", "/api/works", args, map[string]string{"Idempotency-Key": key})
				if status != 409 || out["error"].(map[string]any)["code"] != "processing" {
					t.Errorf("HTTP active lock: %d %+v", status, out)
				}
			} else if bad, out := mcpCallTool(t, e.origin, token, "yaji_create_work", args, key); !bad || out["code"] != "processing" {
				t.Errorf("MCP active lock: %+v", out)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if route == "POST /api/works" {
			status, out, h := owner.json("POST", "/api/works", args, map[string]string{"Idempotency-Key": key})
			if status != 201 || h.Get("Idempotent-Replayed") != "" {
				t.Fatalf("HTTP uncommitted request did not resume: %d %+v", status, out)
			}
		} else if bad, out := mcpCallTool(t, e.origin, token, "yaji_create_work", args, key); bad || out["idempotentReplayed"] == true {
			t.Fatalf("MCP uncommitted request did not resume: %+v", out)
		}
	}
}

func TestIdempotencyLease(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "旧租约所有者")
	token, _, _ := oauthFlowMCP(t, owner, "http://127.0.0.1:53682/callback", "yaji:read yaji:publish")
	ctx := context.Background()
	for _, protocol := range []string{"HTTP", "MCP"} {
		key := "legacy-lease-" + protocol
		args := map[string]any{"title": key, "kind": "site"}
		raw, _ := json.Marshal(args)
		route := "POST /api/works"
		if protocol == "MCP" {
			route = "mcp:yaji_create_work"
		}
		oldID := owner.createWork(key, "site") // A legacy server may have already committed it.
		const oldOp = "op_legacy_missing_response"
		if _, err := e.store.Exec(ctx, `insert into idempotency_keys(principal,route,key,request_hash,operation_id,created_at,processing_at)
			values($1,$2,$3,$4,$5,now(),now())`, "user:"+owner.userID, route, key, fmt.Sprintf("%x", sha256.Sum256(raw)), oldOp); err != nil {
			t.Fatal(err)
		}
		call := func(want string) {
			t.Helper()
			var failure map[string]any
			if protocol == "HTTP" {
				status, out, _ := owner.json("POST", "/api/works", args, map[string]string{"Idempotency-Key": key})
				if status != 409 || out["error"].(map[string]any)["code"] != want {
					t.Fatalf("HTTP legacy lease: %d %+v", status, out)
				}
				failure = out["error"].(map[string]any)
			} else if isErr, out := mcpCallTool(t, e.origin, token, "yaji_create_work", args, key); !isErr || out["code"] != want {
				t.Fatalf("MCP legacy lease: %+v", out)
			} else {
				failure = out
			}
			if details, _ := failure["details"].(map[string]any); details["originalOperationId"] != nil {
				t.Fatalf("%s disclosed an unverifiable legacy operation: %+v", protocol, details)
			}
		}
		call("processing")
		if _, err := e.store.Exec(ctx, `update idempotency_keys set processing_at=now()-interval '10 minutes' where key=$1`, key); err != nil {
			t.Fatal(err)
		}
		call("outcome_unknown")
		var count int
		var id string
		if err := e.store.QueryRow(ctx, `select count(*),min(id) from works where title=$1`, key).Scan(&count, &id); err != nil || count != 1 || id != oldID {
			t.Fatalf("legacy lease repeated a write: count=%d id=%s err=%v", count, id, err)
		}
	}
}
