package api_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestAgentAuthenticatedTransfer(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "私有传输维护者")
	other := e.register(t, "无权使用者")
	const cb = "http://127.0.0.1:53682/callback"
	issuer, _, issuerClient := oauthFlowScope(t, owner, cb, "yaji:read yaji:social yaji:publish")
	carrier, _, carrierClient := oauthFlowScope(t, owner, cb, "yaji:read yaji:publish")
	readOnly, _, _ := oauthFlowScope(t, owner, cb, "yaji:read")
	outsider, _, _ := oauthFlowScope(t, other, cb, "yaji:read yaji:social yaji:publish")
	// Exercise the actual filesystem/transport code of the acceptance helper;
	// the interactive browser grant remains a separate on-site step.
	workspace := t.TempDir()
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Fatal("agent transfer regression requires Python 3")
	}
	adapterPath, err := filepath.Abs("../../../scripts/agent-e2e-transfer.py")
	if err != nil {
		t.Fatal(err)
	}
	localMove := func(action, id, file, sha string) {
		t.Helper()
		msg, _ := json.Marshal(map[string]any{"origin": e.origin, "token": carrier, "workspace": workspace,
			"command": map[string]string{"action": action, "id": id, "file": file, "sha256": sha}})
		cmd := exec.Command(python, "-B", "-c", `
import json, os, runpy, sys
move = runpy.run_path(sys.argv[1])["move"]
m = json.load(sys.stdin)
fd = os.open(m["workspace"], os.O_DIRECTORY)
try:
    print(json.dumps(move(m["origin"], m["token"], fd, m["command"])))
finally:
    os.close(fd)
`, adapterPath)
		cmd.Stdin = bytes.NewReader(msg) // never put a credential in argv/output
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("local byte carrier %s failed", action)
		}
		var got map[string]any
		if json.Unmarshal(out, &got) != nil || got["transferId"] != id || got["sha256"] != sha || bytes.Contains(out, []byte(carrier)) {
			t.Fatalf("local byte carrier %s returned invalid/redaction-unsafe result", action)
		}
	}
	work := owner.createWork("私有传输", "site")
	data := htmlDoc("私有传输的实际字节")
	sha := fmt.Sprintf("sha256:%x", sha256.Sum256(data))

	call := func(name string, args map[string]any, key string) map[string]any {
		t.Helper()
		bad, out := mcpCallTool(t, e.origin, issuer, name, args, key)
		if bad {
			t.Fatalf("%s 被拒绝：%+v", name, out)
		}
		return out["object"].(map[string]any)
	}
	issue := func(name, kind, key string, args map[string]any) (string, string) {
		t.Helper()
		obj := call(name, args, key)
		id, _ := obj[kind+"Id"].(string)
		path, _ := obj["url"].(string)
		u, err := url.Parse(path)
		if id == "" || err != nil || path != e.origin+u.Path || !strings.HasSuffix(u.Path, "/"+id) {
			t.Fatalf("%s 的响应不是无凭据定位符", name)
		}
		return id, u.Path
	}
	transfer := func(method, path, token string, body []byte, want int) []byte {
		t.Helper()
		client := e.newClient()
		client.t = t
		head := map[string]string{}
		if token != "" {
			head["Authorization"] = "Bearer " + token
		}
		code, _, out := client.do(method, path, body, "application/octet-stream", head)
		if code != want {
			t.Fatalf("%s %s HTTP %d, want %d", method, path, code, want)
		}
		return out
	}

	upArgs := map[string]any{"filename": "index.html", "size": len(data), "sha256": sha}
	uploadID, put := issue("yaji_create_upload", "upload", "transfer-upload-1", upArgs)
	for _, token := range []string{"", outsider, readOnly} {
		transfer(http.MethodPut, put, token, data, 404)
	}
	transfer(http.MethodPut, put, carrier, bytes.Repeat([]byte{'x'}, len(data)), 400)
	if err := os.WriteFile(filepath.Join(workspace, "index.html"), data, 0600); err != nil {
		t.Fatal(err)
	}
	localMove("put", uploadID, "index.html", sha)
	transfer(http.MethodPut, put, carrier, data, 200)
	var count int
	if err := e.store.QueryRow(context.Background(), `select count(*) from audit where action='transfer.upload_complete' and target_id=$1 and result='success'`, uploadID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("upload replay duplicated audit: %d %v", count, err)
	}
	obj := call("yaji_create_version", map[string]any{"workId": work, "semver": "v1.0.0", "notes": "测试", "uploadId": uploadID}, "transfer-version-1")
	version := obj["version"].(map[string]any)["id"].(string)
	call("yaji_publish_version", map[string]any{"workId": work, "versionId": version}, "transfer-publish-1")
	// P0-02：私有作品不提供分发字节；传输语义改在公开作品上验证。
	owner.mustStatus(http.StatusOK, http.MethodPatch, "/api/works/"+work, map[string]any{"visibility": "public"})

	// P1 下载 = 确定性 tarball：票据 sha256/size 必须是 dist_sha256/dist_size，
	// 下载字节 SHA-256 必须与之一致（原始上传字节不再是分发载体）。
	var distSHA string
	var distSize int64
	if err := e.store.QueryRow(context.Background(),
		`select coalesce(dist_sha256,''), coalesce(dist_size,0) from work_versions where id=$1`, version).Scan(&distSHA, &distSize); err != nil || distSHA == "" {
		t.Fatalf("版本缺少 dist_sha256（task-17 未接线？）: %v", err)
	}
	dlArgs := map[string]any{"workId": work, "versionId": version}
	id, get := issue("yaji_create_download_ticket", "download", "transfer-download-1", dlArgs)
	if obj := call("yaji_create_download_ticket", dlArgs, "transfer-download-1"); obj["sha256"] != distSHA || obj["downloadId"] != id || int64(obj["size"].(float64)) != distSize {
		t.Fatalf("download did not replay dist checksum or transfer ID: %+v", obj)
	}
	// 公开作品：其他登录用户可申请票据，但票据绑定签发者，换人兑换仍 404（见下方 transfer 断言）。
	for _, token := range []string{"", outsider} {
		transfer(http.MethodGet, get, token, nil, 404)
	}
	out := transfer(http.MethodGet, get, carrier, nil, 200)
	if got := "sha256:" + fmt.Sprintf("%x", sha256.Sum256(out)); got != distSHA {
		t.Fatalf("downloaded tarball sha256=%s，期望 dist_sha256=%s", got, distSHA)
	}
	if content := readTarballFile(t, out, "index.html"); !bytes.Equal(content, data) {
		t.Fatal("tarball 内 index.html 内容与原上传不一致")
	}
	localMove("get", id, "download.tgz", distSHA)
	if downloaded, err := os.ReadFile(filepath.Join(workspace, "download.tgz")); err != nil {
		t.Fatal("本地传输端未写出下载文件")
	} else if got := "sha256:" + fmt.Sprintf("%x", sha256.Sum256(downloaded)); got != distSHA {
		t.Fatalf("本地下载 tarball sha256=%s，期望 %s", got, distSHA)
	}
	ctx := context.Background()
	if _, err := e.store.Exec(ctx, `update download_tickets set expires_at=now()-interval '1 second' where id=$1`, id); err != nil {
		t.Fatal(err)
	}
	transfer(http.MethodGet, get, carrier, nil, 404)
	expiredID, expiredPut := issue("yaji_create_upload", "upload", "transfer-upload-expire", upArgs)
	if _, err := e.store.Exec(ctx, `update uploads set expires_at=now()-interval '1 second' where id=$1`, expiredID); err != nil {
		t.Fatal(err)
	}
	transfer(http.MethodPut, expiredPut, carrier, data, 409)
	_, put = issue("yaji_create_upload", "upload", "transfer-upload-revoke", upArgs)
	_, get = issue("yaji_create_download_ticket", "download", "transfer-download-revoke", dlArgs)
	if _, err := e.store.Exec(ctx, `update oauth_tokens set expires_at=now()-interval '1 second' where client_id=$1 and kind='access'`, issuerClient); err != nil {
		t.Fatal(err)
	}
	transfer(http.MethodGet, get, carrier, nil, 404)
	transfer(http.MethodPut, put, carrier, data, 404)
	if _, err := e.store.Exec(ctx, `update oauth_tokens set expires_at=now()+interval '1 minute' where client_id=$1 and kind='access'`, issuerClient); err != nil {
		t.Fatal(err)
	}
	transfer(http.MethodGet, get, carrier, nil, 200)

	for _, credential := range []struct{ token, client string }{{carrier, carrierClient}, {issuer, issuerClient}} {
		code, _, _ := postForm(t, e.origin, "/oauth/revoke", url.Values{"token": {credential.token}, "client_id": {credential.client}})
		if code != 200 {
			t.Fatalf("revoke HTTP %d", code)
		}
		transfer(http.MethodGet, get, credential.token, nil, 401)
		transfer(http.MethodPut, put, credential.token, data, 401)
	}
	transfer(http.MethodGet, get, readOnly, nil, 404)
	fresh, _, _ := oauthFlowScope(t, owner, cb, "yaji:read yaji:publish")
	transfer(http.MethodPut, put, fresh, data, 404)
	transfer(http.MethodGet, get, fresh, nil, 404)
	t.Logf("public transfer work=%s version=%s package=%s upload=%s download=%s", work, version, sha, uploadID, id)
}
