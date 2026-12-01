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
