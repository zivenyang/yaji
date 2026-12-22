package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"yaji/internal/db"
	"yaji/internal/oauth"
)

const firstSID = "00000000-0000-4000-8000-000000000002"
const otherSID = "00000000-0000-4000-8000-000000000004"
const firstSub = "00000000-0000-4000-8000-000000000001"
const otherSub = "00000000-0000-4000-8000-000000000003"

func (e *testEnv) checkCount(t *testing.T, query string, want int) {
	t.Helper()
	var n int
	if err := e.store.QueryRow(t.Context(), query).Scan(&n); err != nil || n != want {
		t.Fatalf("%s: %d, want %d (%v)", query, n, want, err)
	}
}
func (e *testEnv) delegatedCall(t *testing.T, token, name string, args object) object {
	t.Helper()
	bad, result := mcpCallTool(t, e.origin, token, name, args, "")
	if bad {
		t.Fatalf("tool %s rejected: %v", name, result["code"])
	}
	return result["object"].(object)
}
func (e *testEnv) ping(t *testing.T, token string, want int) {
	t.Helper()
	status, _, _ := mcpPost(t, e.origin, token, object{"jsonrpc": "2.0", "method": "ping", "id": 1})
	if status != want {
		t.Fatalf("ping got %d, want %d", status, want)
	}
}
func (e *testEnv) grant(t *testing.T, sub, sid string) string {
	t.Helper()
	return e.exchange(t, e.proofs(t, sub, sid), 200, "")["access_token"].(string)
}

func TestDelegationMCPFirst(t *testing.T) {
	e, m := delegationEnv(t)
	e.checkCount(t, "select count(*) from users", 0)
	out := e.exchange(t, e.proofs(t, firstSub, firstSID), 200, "")
	token := out["access_token"].(string)
	uses := m.uses.Load()
	me := e.delegatedCall(t, token, "yaji_whoami", object{})["user"].(object)
	if me["id"] != out["member_id"] || me["role"] != "member" || me["subject"] != nil {
		t.Fatal("wrong identity")
	}
	page := e.delegatedCall(t, token, "yaji_list_my_works", object{})
	if !reflect.DeepEqual(page["items"], []any{}) || m.uses.Load() != uses+2 {
		t.Fatal("expected verified empty list")
	}
	e.checkCount(t, "select count(*) from users", 1)
	for _, table := range []string{"sessions", "oidc_transactions", "oauth_codes", "oauth_clients", "oauth_tokens", "operations", "works", "notifications", "download_tickets", "idempotency_keys"} {
		e.checkCount(t, "select count(*) from "+table, 0)
	}
	c := e.platformUser(t, firstSub, firstSID, "新作者")
	if c.userID != out["member_id"] {
		t.Fatal("Web created a different member")
	}
	w := c.createWork("本人私稿", "site")
	v := c.createVersion(w, "v1.0.0", "index.html", htmlDoc("private"))["id"].(string)
	c.publish(w, v)
	second := c.createWork("本人另一份私稿", "site")
	other := e.platformUser(t, otherSub, otherSID, "新作者")
	other.createWork("另一作者的私稿", "site")
	b := e.grant(t, otherSub, otherSID)
	first := e.delegatedCall(t, token, "yaji_list_my_works", object{"limit": 1})
	if first["items"].([]any)[0].(object)["id"] != second {
		t.Fatal("wrong first page")
	}
	next := object{"cursor": first["nextCursor"]}
	last := e.delegatedCall(t, token, "yaji_list_my_works", next)
	cards := last["items"].([]any)
	if len(cards) != 1 || cards[0].(object)["id"] != w || cards[0].(object)["defaultVersionId"] != v || cards[0].(object)["latestVersion"].(object)["id"] != v || last["nextCursor"] != nil {
		t.Fatal("wrong pinned version, visibility or pagination")
	}
	if bad, _ := mcpCallTool(t, e.origin, b, "yaji_list_my_works", next, ""); !bad {
		t.Fatal("accepted a different member's cursor")
	}
	if got := e.delegatedCall(t, b, "yaji_list_my_works", object{})["items"].([]any); len(got) != 1 || got[0].(object)["title"] != "另一作者的私稿" {
		t.Fatal("private work isolation")
	}
	if status, _, _ := c.do("GET", "/api/me", nil, "", map[string]string{"Authorization": "Bearer " + token}); status != 401 {
		t.Fatal("API accepted MCP credential")
	}
}

func TestDelegationVisibleDefaultVersion(t *testing.T) {
	e, _ := delegationEnv(t)
	token := e.grant(t, firstSub, firstSID)
	owner := e.platformUser(t, firstSub, firstSID, "")
	w := owner.createWork("公开版本回退", "site")
	first := owner.createVersion(w, "v1.0.0", "index.html", htmlDoc("v1"))["id"].(string)
	e.publishPublic(t, owner, nil, w, first)
	// Historical publication pointers can reference a version no longer eligible for public cards.
	const blocked = "ver_m3_blocked"
	insertLegacyPublished(t, e, first, blocked, "2.0.0", false, true)
	if _, err := e.store.Exec(t.Context(), `update works set default_version_id=$2,latest_version_id=$2 where id=$1`, w, blocked); err != nil {
		t.Fatal(err)
	}
	for _, page := range []object{
		e.delegatedCall(t, token, "yaji_list_my_works", object{}),
		owner.mustStatus(200, "GET", "/api/me/works", nil),
	} {
		card := page["items"].([]any)[0].(object)
		if card["defaultVersionId"] != first || card["latestVersion"].(object)["id"] != first {
			t.Fatal("expected both pointers to resolve to the visible v1")
		}
	}
}

func TestDelegationSDK(t *testing.T) {
	if os.Getenv("YAJI_TEST_MCP_SDK") != "1" {
		t.Skip("set YAJI_TEST_MCP_SDK=1 with @modelcontextprotocol/sdk available")
	}
	e, m := delegationEnv(t)
	out := e.exchange(t, e.proofs(t, firstSub, firstSID), 200, "")
	raw, _ := json.Marshal(out)
	ca := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(ca, e.op.publicCA, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "../../../scripts/agent-client-e2e/m3-read.cjs")
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "NODE_PATH=" + os.Getenv("NODE_PATH"), "NODE_EXTRA_CA_CERTS=" + ca}
	cmd.Stdin = bytes.NewReader(raw)
	uses := m.uses.Load()
	if err := cmd.Run(); err != nil || m.uses.Load()-uses < 6 {
		t.Fatalf("MCP SDK, %d use checks: %v", m.uses.Load()-uses, err)
	}
	e.checkCount(t, "select count(*) from sessions", 0)
	e.checkCount(t, "select count(*) from operations", 0)
}

func TestDelegationFirstUseAndReplay(t *testing.T) {
	e, _ := delegationEnv(t)
	c := e.platformUser(t, firstSub, firstSID, "昵称")
	e.promoteAdmin(t, c)
	form := e.proofs(t, firstSub, firstSID)
	tok := e.exchange(t, form, 200, "")
	me := e.delegatedCall(t, tok["access_token"].(string), "yaji_whoami", object{})["user"].(object)
	if me["id"] != c.userID || me["displayName"] != "昵称" || me["role"] != "admin" {
		t.Fatal("overwrote local member")
	}
	for key, code := range map[string]string{"assertion": "invalid_grant", "client_assertion": "invalid_client"} {
		replay := e.proofs(t, firstSub, firstSID)
		replay.Set(key, form.Get(key))
		e.exchange(t, replay, 400, code)
	}
	// Reconstruct the OAuth server with an independent connection pool.
	store, err := db.Open(t.Context(), e.cfg.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	req := httptest.NewRequest("POST", e.origin+"/oauth/token", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	oauth.New(e.cfg, store).Handler().ServeHTTP(rec, req)
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "invalid_client") {
		t.Fatal("proof replay after restart")
	}
	var wg sync.WaitGroup
	start := make(chan struct{})
	same := e.proofs(t, otherSub, otherSID)
	var responses [8]int
	var members [9]string
	wg.Add(1)
	go func() { defer wg.Done(); <-start; members[8] = e.platformUser(t, otherSub, otherSID, "").userID }()
	for i := range responses {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			status, out, _ := postForm(t, e.origin, "/oauth/token", same)
			responses[i] = status
			members[i], _ = out["member_id"].(string)
		}()
	}
	close(start)
	wg.Wait()
	successes := 0
	for i, status := range responses {
		if status == 200 && members[i] == members[8] && members[i] != "" {
			successes++
		} else if status != 400 {
			t.Fatalf("concurrent exchange %d or wrong identity", status)
		}
	}
	if successes != 1 {
		t.Fatalf("%d exchanges succeeded", successes)
	}
	e.checkCount(t, "select count(*) from users", 2)
	e.checkCount(t, "select count(*) from delegation_tokens", 2)
}
