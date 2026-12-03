package httpx

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDecodeJSONUnknownFieldReturnsUnknownFieldCode(t *testing.T) {
	type body struct {
		Title string `json:"title"`
	}
	req := httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(`{"title":"ok","legacyField":1}`))
	var dst body
	err := DecodeJSON(req, &dst)
	ae, ok := err.(*APIError)
	if !ok {
		t.Fatalf("期望 *APIError，实际 %T %v", err, err)
	}
	if ae.HTTPStatus != http.StatusBadRequest || ae.Code != "unknown_field" {
		t.Fatalf("期望 400 unknown_field，实际 %d %s", ae.HTTPStatus, ae.Code)
	}
	if got := ae.Details["field"]; got != "legacyField" {
		t.Fatalf("期望 details.field=legacyField，实际 %v", got)
	}
}

func TestDecodeJSONMalformedStaysInvalid(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(`{"title":`))
	var dst struct {
		Title string `json:"title"`
	}
	err := DecodeJSON(req, &dst)
	ae, ok := err.(*APIError)
	if !ok || ae.Code != "invalid" {
		t.Fatalf("格式错误应为 invalid，实际 %v", err)
	}
}

// TestWriteErrorForcesPrivateNoStore 是 AR-4 缓存语义回归：错误/拒绝响应不得
// 沿用调用方先前的公共缓存头（例如公开元数据 handler 已写 public,max-age），
// 必须统一 private,no-store，避免共享缓存缓存 404/410/500。
func TestWriteErrorForcesPrivateNoStore(t *testing.T) {
	rec := httptest.NewRecorder()
	rec.Header().Set("Cache-Control", "public, max-age=30, must-revalidate")
	rec.Header().Set("Vary", "Cookie, Authorization")
	req := httptest.NewRequest(http.MethodGet, "/api/packages/x/y/1.0.0/dist", nil)
	WriteError(rec, req, Err(http.StatusNotFound, "version_not_found", "指定版本不存在"))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status=%d", rec.Code)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "private, no-store" {
		t.Fatalf("错误响应 Cache-Control=%q，期望 private, no-store", cc)
	}
	if vary := rec.Header().Get("Vary"); vary != "Cookie, Authorization" {
		t.Fatalf("错误响应应保留 Vary，实际 %q", vary)
	}
	if strings.Contains(rec.Body.String(), "public") {
		t.Fatalf("错误响应正文不得出现 public 说明: %s", rec.Body.String())
	}
}
