package api_test

// P2 治理通知集成测试（plan §2.3）：管理员 takedown/restore（作品与版本）、
// 版本 quarantine、申诉 appeal_decided 在事务/审计成功后产生通知，收件人为作品 owner；
// dedupe_key 以事件定位；payload 只含公开定位，不含 internalReason；自操作不通知自己。
// 需要一次性隔离 PG+RustFS（getEnv 缺环境时 skip，不冒充通过）。

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestGovernanceNotifications(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "治理通知所有者")
	admin := e.register(t, "治理通知管理员")
	e.promoteAdmin(t, admin)

	workID := owner.createWork("治理通知作品", "site")
	v := owner.createVersion(workID, "v1.0.0", "index.html", htmlDoc("gov notify v1"))
	versionID := v["id"].(string)
	e.publishPublic(t, owner, admin, workID, versionID)

	ctx := context.Background()
	countType := func(typ string) int {
		t.Helper()
		var n int
		if err := e.store.QueryRow(ctx,
			`select count(*) from notifications where user_id=$1 and type=$2`, owner.userID, typ).Scan(&n); err != nil {
			t.Fatalf("统计 %s 通知失败: %v", typ, err)
		}
		return n
	}
	latestPayload := func(typ string) (map[string]any, string) {
		t.Helper()
		var raw []byte
		var dedupe *string
		if err := e.store.QueryRow(ctx, `select payload, dedupe_key from notifications
			where user_id=$1 and type=$2 order by created_at desc limit 1`, owner.userID, typ).Scan(&raw, &dedupe); err != nil {
			t.Fatalf("读取 %s 通知失败: %v", typ, err)
		}
		// jsonb 会规范化键顺序/空白：按 map 断言而不是字符串子串。
		payload := map[string]any{}
		if err := json.Unmarshal(raw, &payload); err != nil {
			t.Fatalf("解析 %s payload 失败: %v", typ, err)
		}
		key := ""
		if dedupe != nil {
			key = *dedupe
		}
		return payload, key
	}

	// 1) 作品下架 → takedown；重复下架幂等，不重复通知。
	admin.mustStatus(http.StatusOK, http.MethodPost, "/api/admin/works/"+workID+"/takedown", map[string]any{
		"category": "malware", "internalReason": "治理通知测试：作品下架",
	})
	_ = admin.mustStatus(http.StatusOK, http.MethodPost, "/api/admin/works/"+workID+"/takedown", map[string]any{
		"category": "malware", "internalReason": "治理通知测试：重复下架",
	})
	if got := countType("takedown"); got != 1 {
		t.Fatalf("重复下架不应重复通知，takedown 通知数=%d", got)
	}
	payload, dedupe := latestPayload("takedown")
	if !strings.HasPrefix(dedupe, "takedown:wma_") || !strings.HasSuffix(dedupe, ":"+owner.userID) {
		t.Fatalf("takedown dedupe_key 应为 takedown:<actionId>:<userId>，实际 %q", dedupe)
	}
	if _, ok := payload["internalReason"]; ok {
		t.Fatalf("通知 payload 不得包含 internalReason: %+v", payload)
	}
	if fmt.Sprint(payload["workId"]) != workID || payload["status"] != "taken_down" {
		t.Fatalf("takedown payload 应含 workId/status: %+v", payload)
	}

	// 2) 恢复作品 → restored。
	admin.mustStatus(http.StatusOK, http.MethodPost, "/api/admin/works/"+workID+"/restore", map[string]any{
		"internalReason": "治理通知测试：恢复作品",
	})
	if got := countType("restored"); got != 1 {
		t.Fatalf("恢复作品应产生 1 条 restored，实际 %d", got)
	}

	// 3) 版本隔离 → quarantined；恢复版本 → restored。
	admin.mustStatus(http.StatusOK, http.MethodPost, "/api/admin/works/"+workID+"/versions/"+versionID+"/takedown", map[string]any{
		"category": "malware", "internalReason": "治理通知测试：版本隔离",
	})
	if got := countType("quarantined"); got != 1 {
		t.Fatalf("版本隔离应产生 1 条 quarantined，实际 %d", got)
	}
	qPayload, qDedupe := latestPayload("quarantined")
	if !strings.HasPrefix(qDedupe, "quarantined:"+versionID+":") {
		t.Fatalf("quarantined dedupe_key 应为 quarantined:<versionId>:<userId>，实际 %q", qDedupe)
	}
	if fmt.Sprint(qPayload["versionId"]) != versionID || qPayload["status"] != "quarantined" {
		t.Fatalf("quarantined payload 应含 versionId/status: %+v", qPayload)
	}
	admin.mustStatus(http.StatusOK, http.MethodPost, "/api/admin/works/"+workID+"/versions/"+versionID+"/restore", map[string]any{
		"internalReason": "治理通知测试：恢复版本",
	})
	if got := countType("restored"); got != 2 {
		t.Fatalf("恢复版本应再产生 1 条 restored（共 2），实际 %d", got)
	}

	// 4) 申诉决定 → appeal_decided（收件人=申诉人=作品 owner）。
	admin.mustStatus(http.StatusOK, http.MethodPost, "/api/admin/works/"+workID+"/takedown", map[string]any{
		"category": "malware", "internalReason": "治理通知测试：再次下架用于申诉",
	})
	appeal := owner.mustStatus(http.StatusCreated, http.MethodPost, "/api/works/"+workID+"/appeals", map[string]any{
		"message": "申诉说明：内容被误判，请管理员复核恢复",
	})
	appealID, _ := appeal["id"].(string)
	if appealID == "" {
		t.Fatalf("申诉响应缺少 id: %+v", appeal)
	}
	admin.mustStatus(http.StatusOK, http.MethodPost, "/api/admin/appeals/"+appealID+"/decide", map[string]any{
		"decision": "rejected", "reason": "复核维持下架",
	})
	if got := countType("appeal_decided"); got != 1 {
		t.Fatalf("申诉决定应产生 1 条 appeal_decided，实际 %d", got)
	}
	aPayload, aDedupe := latestPayload("appeal_decided")
	if !strings.HasPrefix(aDedupe, "appeal_decided:"+appealID+":") {
		t.Fatalf("appeal_decided dedupe_key 应为 appeal_decided:<appealId>:<userId>，实际 %q", aDedupe)
	}
	if fmt.Sprint(aPayload["appealId"]) != appealID || aPayload["status"] != "rejected" {
		t.Fatalf("appeal_decided payload 应含 appealId/status: %+v", aPayload)
	}
	if _, ok := aPayload["reason"]; ok {
		t.Fatalf("申诉理由不得进入通知 payload: %+v", aPayload)
	}

	// 5) 自操作不通知自己：owner 提升管理员后恢复自己的作品，不应新增 restored。
	e.promoteAdmin(t, owner)
	beforeRestored := countType("restored")
	owner.mustStatus(http.StatusOK, http.MethodPost, "/api/admin/works/"+workID+"/restore", map[string]any{
		"internalReason": "治理通知测试：自操作恢复",
	})
	if got := countType("restored"); got != beforeRestored {
		t.Fatalf("自操作不应通知自己：restored %d → %d", beforeRestored, got)
	}

	// 6) HTTP 列表能看到全部治理通知类型（仅 owner 可见）。
	list := owner.mustStatus(http.StatusOK, http.MethodGet, "/api/me/notifications?limit=100", nil)
	seen := map[string]bool{}
	for _, raw := range list["items"].([]any) {
		row, _ := raw.(map[string]any)
		seen[row["type"].(string)] = true
	}
	for _, typ := range []string{"takedown", "restored", "quarantined", "appeal_decided"} {
		if !seen[typ] {
			t.Fatalf("owner 通知列表应包含 %s: %+v", typ, seen)
		}
	}
	// 他人（admin）不应看到 owner 的治理通知。
	adminList := admin.mustStatus(http.StatusOK, http.MethodGet, "/api/me/notifications?limit=100", nil)
	if items := adminList["items"].([]any); len(items) != 0 {
		t.Fatalf("管理员不应看到他人通知: %+v", items)
	}
}
