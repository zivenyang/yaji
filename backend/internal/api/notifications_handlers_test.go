package api_test

// P2 通知 HTTP 契约集成测试（一次性隔离 PG+RustFS；docs/api-contract.md §6.3）：
//   GET  /api/me/notifications   → {items,nextCursor,unreadCount}
//   POST /api/me/notifications/read → {updated,unreadCount}
// 覆盖：未登录 401、只能读/标记自己的通知、unreadOnly、游标、payload 白名单、
// private,no-store + Vary 响应头、严格 JSON。

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"yaji/internal/notifications"
)

func TestNotificationsHTTPListAndMarkRead(t *testing.T) {
	e := getEnv(t)
	alice := e.register(t, "通知用户 Alice")
	bob := e.register(t, "通知用户 Bob")
	anon := e.newClient()
	anon.t = t

	// 未登录：两个入口都必须 401（不能通过响应区分是否存在通知）。
	if status, _, _ := anon.json(http.MethodGet, "/api/me/notifications", nil, nil); status != http.StatusUnauthorized {
		t.Fatalf("匿名读通知期望 401，实际 %d", status)
	}
	if status, _, _ := anon.json(http.MethodPost, "/api/me/notifications/read", map[string]any{"all": true}, nil); status != http.StatusUnauthorized {
		t.Fatalf("匿名标记通知期望 401，实际 %d", status)
	}

	// 空列表形状 + 私有缓存头。
	status, empty, hdr := alice.json(http.MethodGet, "/api/me/notifications", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("空通知列表期望 200，实际 %d %+v", status, empty)
	}
	if items, ok := empty["items"].([]any); !ok || len(items) != 0 {
		t.Fatalf("空列表 items 应为 []，实际 %+v", empty["items"])
	}
	if empty["unreadCount"] != float64(0) {
		t.Fatalf("空列表 unreadCount 应为 0，实际 %+v", empty["unreadCount"])
	}
	if cc := hdr.Get("Cache-Control"); cc != "private, no-store" {
		t.Fatalf("通知响应必须 private,no-store，实际 %q", cc)
	}
	if vary := hdr.Get("Vary"); !strings.Contains(vary, "Cookie") || !strings.Contains(vary, "Authorization") {
		t.Fatalf("通知响应 Vary 必须包含 Cookie, Authorization，实际 %q", vary)
	}

	// 直接经服务投递：Alice 两条（不同 dedupe_key）、Bob 一条；payload 混入禁用字段。
	ctx := context.Background()
	workID := alice.createWork("通知作品", "site")
	now := time.Now().UTC()
	emit := func(userID, key string, payload map[string]any) {
		t.Helper()
		if err := notifications.Emit(ctx, e.store, notifications.Event{
			UserID: userID, Type: notifications.TypeIssueOpened,
			WorkID: &workID, Payload: payload, DedupeKey: key,
		}); err != nil {
			t.Fatalf("Emit %s 失败: %v", key, err)
		}
	}
	emit(alice.userID, "issue_opened:iss_a", map[string]any{
		"workId": workID, "issueNumber": 1, "title": "第一条",
		"reporterId": "usr_reporter", "internalReason": "内部理由",
	})
	emit(alice.userID, "issue_opened:iss_b", map[string]any{"workId": workID, "issueNumber": 2, "title": "第二条"})
	emit(bob.userID, "issue_opened:iss_c", map[string]any{"workId": workID, "issueNumber": 3})
	_ = now

	// dedupe 重试不重复。
	emit(alice.userID, "issue_opened:iss_a", map[string]any{"workId": workID, "title": "重复"})

	status, list, _ := alice.json(http.MethodGet, "/api/me/notifications", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("Alice 通知列表期望 200，实际 %d %+v", status, list)
	}
	items := list["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("Alice 应只有自己的 2 条通知（去重后），实际 %d: %+v", len(items), items)
	}
	if list["unreadCount"] != float64(2) {
		t.Fatalf("Alice 未读数应为 2，实际 %+v", list["unreadCount"])
	}
	first := items[0].(map[string]any)
	work := first["work"].(map[string]any)
	if work["id"] != workID || work["title"] != "通知作品" {
		t.Fatalf("通知应带 work{id,title}: %+v", work)
	}
	if _, ok := first["payload"].(map[string]any)["reporterId"]; ok {
		t.Fatalf("通知 payload 不得含 reporterId: %+v", first["payload"])
	}
	if _, ok := first["payload"].(map[string]any)["internalReason"]; ok {
		t.Fatalf("通知 payload 不得含 internalReason: %+v", first["payload"])
	}

	// unreadOnly 过滤。
	status, unread, _ := alice.json(http.MethodGet, "/api/me/notifications?unreadOnly=1&limit=1", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("unreadOnly 列表期望 200，实际 %d", status)
	}
	if got := unread["items"].([]any); len(got) != 1 {
		t.Fatalf("limit=1 应返回 1 条，实际 %d", len(got))
	}
	if cursor, _ := unread["nextCursor"].(string); cursor == "" {
		t.Fatalf("limit=1 且有更多时应返回 nextCursor: %+v", unread)
	}

	// 只能标记自己的通知：Bob 用 Alice 的 ID 标记 → updated=0。
	aliceIDs := []string{
		items[0].(map[string]any)["id"].(string),
		items[1].(map[string]any)["id"].(string),
	}
	status, out, _ := bob.json(http.MethodPost, "/api/me/notifications/read",
		map[string]any{"ids": aliceIDs[:1]}, nil)
	if status != http.StatusOK || out["updated"] != float64(0) {
		t.Fatalf("不得标记他人通知: %d %+v", status, out)
	}
	if bobUnread, _ := notifications.UnreadCount(ctx, e.store, bob.userID); bobUnread != 1 {
		t.Fatalf("Bob 未读应仍为 1，实际 %d", bobUnread)
	}

	// 标记自己的 1 条 → updated=1、unreadCount=1。
	status, out, _ = alice.json(http.MethodPost, "/api/me/notifications/read",
		map[string]any{"ids": aliceIDs[:1]}, nil)
	if status != http.StatusOK || out["updated"] != float64(1) || out["unreadCount"] != float64(1) {
		t.Fatalf("标记 1 条已读结果错误: %d %+v", status, out)
	}
	// 再标记同一 ID 幂等：updated=0。
	status, out, _ = alice.json(http.MethodPost, "/api/me/notifications/read",
		map[string]any{"ids": aliceIDs[:1]}, nil)
	if status != http.StatusOK || out["updated"] != float64(0) {
		t.Fatalf("重复标记同一通知应更新 0: %d %+v", status, out)
	}
	// 全部已读 → updated=1、unreadCount=0。
	status, out, _ = alice.json(http.MethodPost, "/api/me/notifications/read", map[string]any{"all": true}, nil)
	if status != http.StatusOK || out["updated"] != float64(1) || out["unreadCount"] != float64(0) {
		t.Fatalf("全部已读结果错误: %d %+v", status, out)
	}

	// 参数校验：ids 与 all 至少一个、不能同时给、严格 JSON。
	for _, body := range []map[string]any{
		{},
		{"ids": []string{}, "all": false},
		{"ids": []string{aliceIDs[0]}, "all": true},
	} {
		if status, _, _ := alice.json(http.MethodPost, "/api/me/notifications/read", body, nil); status != http.StatusBadRequest {
			t.Fatalf("非法参数 %+v 期望 400，实际 %d", body, status)
		}
	}
	if status, _, _ := alice.json(http.MethodPost, "/api/me/notifications/read",
		map[string]any{"unknownField": true}, nil); status != http.StatusBadRequest {
		t.Fatalf("严格 JSON：未知字段期望 400，实际 %d", status)
	}
}
