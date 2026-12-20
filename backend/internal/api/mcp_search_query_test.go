package api

import (
	"encoding/json"
	"testing"
)

// TestSearchWorksQueryLimitInt 回归：limit 在 inputSchema 中是 JSON 整数，
// 历史实现按字符串读取会静默丢弃显式 limit，导致搜索返回数量与请求不一致。
func TestSearchWorksQueryLimitInt(t *testing.T) {
	args := json.RawMessage(`{"q":"zzz-no-such","limit":3}`)
	q := searchWorksQuery(decodeRawObject(t, args))
	if got := q.Get("q"); got != "zzz-no-such" {
		t.Fatalf("q = %q，期望 zzz-no-such", got)
	}
	if got := q.Get("limit"); got != "3" {
		t.Fatalf("limit = %q，期望 3（JSON 整数不能被静默丢弃）", got)
	}
}

func TestSearchWorksQueryAllDeclaredFields(t *testing.T) {
	args := json.RawMessage(`{"q":"x","kind":"skill","creation":"method","environment":"offline","sort":"popular","cursor":"abc","tags":["a","b"],"limit":50}`)
	q := searchWorksQuery(decodeRawObject(t, args))
	want := map[string]string{
		"q": "x", "kind": "skill", "environment": "offline", "sort": "popular",
		"cursor": "abc", "tags": "a,b", "limit": "50", "creation": "method",
	}
	for key, value := range want {
		if got := q.Get(key); got != value {
			t.Fatalf("%s = %q，期望 %q", key, got, value)
		}
	}
}

func TestSearchWorksQueryForwardsIntegerLimitForBusinessValidation(t *testing.T) {
	// 越界/非正 limit 原样交给 /api/works，由业务返回 invalid；不能静默丢弃。
	cases := map[string]string{
		`{"limit":0}`:  "0",
		`{"limit":-1}`: "-1",
		`{"limit":99}`: "99",
	}
	for raw, want := range cases {
		q := searchWorksQuery(decodeRawObject(t, json.RawMessage(raw)))
		if got := q.Get("limit"); got != want {
			t.Fatalf("%s limit = %q，期望 %q", raw, got, want)
		}
	}
	// 非整数（schema 类型不符）在传输层已被拒绝；直接调用时不应伪造 limit。
	for _, raw := range []string{`{"limit":"3"}`, `{"limit":null}`, `{}`} {
		q := searchWorksQuery(decodeRawObject(t, json.RawMessage(raw)))
		if got := q.Get("limit"); got != "" {
			t.Fatalf("%s 不应设置 limit，实际 %q", raw, got)
		}
	}
}

func TestSearchWorksQueryEmptyArguments(t *testing.T) {
	if q := searchWorksQuery(nil); len(q) != 0 {
		t.Fatalf("空参数不应产生查询串，实际 %v", q)
	}
}

func decodeRawObject(t *testing.T, raw json.RawMessage) map[string]json.RawMessage {
	t.Helper()
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("解析参数失败：%v", err)
	}
	return m
}
