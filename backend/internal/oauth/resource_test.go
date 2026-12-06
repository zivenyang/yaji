package oauth

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"yaji/internal/config"
)

func testServer() *Server {
	return &Server{Cfg: &config.Config{PublicOrigin: "https://yaji.example.com"}}
}

func TestCanonicalResource(t *testing.T) {
	s := testServer()
	cases := []struct {
		raw  string
		want string
		ok   bool
	}{
		{"", "https://yaji.example.com", true},
		{"https://yaji.example.com", "https://yaji.example.com", true},
		{"https://yaji.example.com/", "https://yaji.example.com", true},
		{"https://yaji.example.com/mcp", "https://yaji.example.com/mcp", true},
		{"https://yaji.example.com/mcp/", "https://yaji.example.com/mcp", true},
		{"https://evil.example.com/mcp", "", false},
		{"https://yaji.example.com/other", "", false},
		{"http://yaji.example.com/mcp", "", false},
	}
	for _, tc := range cases {
		got, ok := s.canonicalResource(tc.raw)
		if ok != tc.ok || (tc.ok && got != tc.want) {
			t.Fatalf("canonicalResource(%q) = (%q,%v)，期望 (%q,%v)", tc.raw, got, ok, tc.want, tc.ok)
		}
	}
}

func TestProtectedResourceMetadataBoundary(t *testing.T) {
	s := testServer()
	for _, tc := range []struct {
		path     string
		resource string
		handler  http.HandlerFunc
	}{
		{"/.well-known/oauth-protected-resource", "https://yaji.example.com", s.handleProtectedResourceMetadata},
		{"/.well-known/oauth-protected-resource/mcp", "https://yaji.example.com/mcp", s.handleMCPProtectedResourceMetadata},
	} {
		rec := httptest.NewRecorder()
		s.requestWithPath(tc.handler, tc.path, rec)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s 期望 200，实际 %d", tc.path, rec.Code)
		}
		var body map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &body)
		if body["resource"] != tc.resource {
			t.Fatalf("%s resource=%v，期望 %q", tc.path, body["resource"], tc.resource)
		}
		if body["authorization_servers"] == nil {
			t.Fatalf("%s 缺少 authorization_servers", tc.path)
		}
	}
}

func (s *Server) requestWithPath(h http.HandlerFunc, path string, rec *httptest.ResponseRecorder) {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	h(rec, req)
}

func TestRequestResourceRejectsForeignAndMultiple(t *testing.T) {
	s := testServer()
	cases := []struct {
		name     string
		values   []string
		wantOK   bool
		wantExpl bool
	}{
		{"缺省", nil, true, false},
		{"空值", []string{""}, true, false},
		{"实例资源", []string{"https://yaji.example.com"}, true, true},
		{"MCP 资源", []string{"https://yaji.example.com/mcp"}, true, true},
		{"外来资源", []string{"https://evil.example.com/mcp"}, false, false},
		{"多值", []string{"https://yaji.example.com", "https://yaji.example.com/mcp"}, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			form := url.Values{}
			for _, v := range tc.values {
				form.Add("resource", v)
			}
			req := httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader(form.Encode()))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			if err := req.ParseForm(); err != nil {
				t.Fatal(err)
			}
			rec := httptest.NewRecorder()
			resource, explicit, ok := requestResource(rec, req, s)
			if ok != tc.wantOK || explicit != tc.wantExpl {
				t.Fatalf("requestResource = (%q,%v,%v)，期望 ok=%v explicit=%v body=%s",
					resource, explicit, ok, tc.wantOK, tc.wantExpl, rec.Body.String())
			}
		})
	}
}

func TestTokenExchangeErrorLayering(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want int
		code string
	}{
		{"无效授权码", errInvalidGrant, 400, "invalid_grant"},
		{"资源不一致", errInvalidTarget, 400, "invalid_target"},
		{"依赖故障", errors.New("db down"), 500, "server_error"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			writeTokenExchangeError(rec, testServer(), tc.err, "无效")
			if rec.Code != tc.want {
				t.Fatalf("期望 %d，实际 %d", tc.want, rec.Code)
			}
			var body map[string]any
			_ = json.Unmarshal(rec.Body.Bytes(), &body)
			if body["error"] != tc.code {
				t.Fatalf("错误码期望 %s，实际 %v", tc.code, body["error"])
			}
		})
	}
}
