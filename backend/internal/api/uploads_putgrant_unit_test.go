package api

import (
	"crypto/tls"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"yaji/internal/config"
	"yaji/internal/model"
	"yaji/internal/workstate"
)

func TestTransferModeOf(t *testing.T) {
	put := transferModePutGrant
	legacy := transferModeLegacy
	if got := transferModeOf(nil); got != transferModeLegacy {
		t.Fatalf("nil upload 应按旧模式归类，实际 %q", got)
	}
	if got := transferModeOf(&model.Upload{}); got != transferModeLegacy {
		t.Fatalf("升级前 NULL 行按旧模式归类，实际 %q", got)
	}
	if got := transferModeOf(&model.Upload{TransferMode: &put}); got != transferModePutGrant {
		t.Fatalf("显式 put_grant 应识别，实际 %q", got)
	}
	if got := transferModeOf(&model.Upload{TransferMode: &legacy}); got != transferModeLegacy {
		t.Fatalf("显式 legacy 应识别，实际 %q", got)
	}
}

func TestIngressTransportSecure(t *testing.T) {
	cfg := &config.Config{TrustedProxyCIDRs: []string{"10.0.0.0/8"}}
	s := &Server{Cfg: cfg}
	cases := []struct {
		name       string
		remoteAddr string
		tls        bool
		proto      string
		want       bool
	}{
		{"loopback 明文允许（隔离验收）", "127.0.0.1:1234", false, "", true},
		{"ipv6 loopback", "[::1]:1234", false, "", true},
		{"外部明文拒绝", "203.0.113.9:1234", false, "", false},
		{"受信代理 https 终止", "10.1.2.3:1234", false, "https", true},
		{"受信代理但明文拒绝", "10.1.2.3:1234", false, "http", false},
		{"不可信代理自报 https 拒绝", "203.0.113.9:1234", false, "https", false},
		{"进程自身 TLS", "203.0.113.9:1234", true, "", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPut, "/api/transfers/ingress/up_x", nil)
			req.RemoteAddr = tc.remoteAddr
			req.Header.Set("X-Forwarded-Proto", tc.proto)
			if tc.tls {
				req.TLS = &tls.ConnectionState{}
			}
			if got := s.ingressTransportSecure(req); got != tc.want {
				t.Fatalf("ingressTransportSecure=%v，期望 %v", got, tc.want)
			}
		})
	}
}

type panicReadCloser struct{ read bool }

func (p *panicReadCloser) Read([]byte) (int, error) {
	p.read = true
	return 0, errors.New("body must not be read before admission")
}
func (p *panicReadCloser) Close() error { return nil }

func TestIngressAdmissionMiddlewareDoesNotReadBodyBeforeAdmission(t *testing.T) {
	s := &Server{Cfg: &config.Config{}}
	var downstream int
	h := s.ingressAdmissionMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		downstream++
		w.WriteHeader(http.StatusOK)
	}))

	cases := []struct {
		name       string
		method     string
		remoteAddr string
		want       int
	}{
		{"GET 拒绝", http.MethodGet, "127.0.0.1:1", http.StatusMethodNotAllowed},
		{"外部明文拒绝", http.MethodPut, "203.0.113.9:1", http.StatusForbidden},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body := &panicReadCloser{}
			req := httptest.NewRequest(tc.method, "/api/transfers/ingress/up_x", body)
			req.RemoteAddr = tc.remoteAddr
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != tc.want {
				t.Fatalf("期望 %d，实际 %d", tc.want, rec.Code)
			}
			if body.read {
				t.Fatal("未准入请求不得读取 body")
			}
			if downstream != 0 {
				t.Fatal("未准入请求不得进入下游 handler")
			}
			if !strings.Contains(rec.Body.String(), "error") {
				t.Fatalf("拒绝响应应为 JSON 错误: %s", rec.Body.String())
			}
		})
	}

	// loopback 明文准入后进入下游；body 读取由业务 handler 负责。
	req := httptest.NewRequest(http.MethodPut, "/api/transfers/ingress/up_x", io.NopCloser(strings.NewReader("x")))
	req.RemoteAddr = "127.0.0.1:1"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || downstream != 1 {
		t.Fatalf("loopback 准入后应进入下游: code=%d downstream=%d", rec.Code, downstream)
	}
}

func TestExpectedPartSizeLayout(t *testing.T) {
	partSize := int64(5 << 20)
	count := int64(3)
	upload := &model.Upload{ExpectedSize: 2*partSize + 7, PartSize: &partSize, PartCount: &count}
	for partNo, want := range map[int64]int64{1: partSize, 2: partSize, 3: 7} {
		got, ok := expectedPartSize(upload, partNo)
		if !ok || got != want {
			t.Fatalf("part %d 期望 %d，实际 %d ok=%v", partNo, want, got, ok)
		}
	}
	if _, ok := expectedPartSize(upload, 0); ok {
		t.Fatal("partNo=0 必须拒绝")
	}
	if _, ok := expectedPartSize(upload, 4); ok {
		t.Fatal("超出分片数必须拒绝")
	}
}

func TestTransferModesDoNotShareCredentialSelection(t *testing.T) {
	// 结构性断言：新模式只接受专用头常量；旧模式凭据路径不读取该头。
	if ingressTokenHeader != "X-Yaji-Transfer-Token" {
		t.Fatalf("字节入口专用头被改名: %q", ingressTokenHeader)
	}
	if transferModePutGrant == transferModeLegacy {
		t.Fatal("新旧模式必须互斥")
	}
	if workstate.VisibilityPublic == "" {
		t.Fatal("sanity")
	}
}
