package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"yaji/internal/auth"
	"yaji/internal/httpx"
	"yaji/internal/mcp"
	"yaji/internal/platform"
)

func (s *Server) M5MCP(next http.Handler, limiter *httpx.RateLimiter) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		scheme, token, _ := strings.Cut(r.Header.Get("Authorization"), " ")
		if !strings.HasPrefix(token, auth.M5Prefix) {
			next.ServeHTTP(w, r)
			return
		}
		fail := func(status int, code string) { platform.M5JSON(w, status, doc{"error": code}) }
		if scheme != "Bearer" || !platform.Reference(token) || len(r.Header.Values("Authorization")) != 1 {
			fail(401, "invalid_token")
			return
		}
		if r.Method != "POST" || r.URL.RequestURI() != "/mcp" || "https://"+r.Host != s.Cfg.PublicOrigin || !platform.M5Headers(r.Header, "application/json") ||
			len(r.Header.Values("MCP-Protocol-Version")) != 1 || r.Header.Get("MCP-Protocol-Version") != "2025-06-18" ||
			len(r.Header.Values("Accept")) != 1 || r.Header.Get("Accept") != "application/json, text/event-stream" {
			fail(403, "access_denied")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(5 * time.Second))
		body, e := io.ReadAll(io.LimitReader(r.Body, 16385))
		if e != nil || len(body) > 16384 {
			fail(413, "invalid_request")
			return
		}
		g, e := s.Auth.UseM5(ctx, token)
		if e != nil {
			if errors.Is(e, platform.Denied) {
				fail(401, "invalid_token")
			} else {
				fail(503, "temporarily_unavailable")
			}
			return
		}
		req, err := platform.ParseDoc(body)
		status := 200
		var reply doc
		e = s.Store.WithReadOnlySnapshot(ctx, func(ctx context.Context) error {
			a, e := s.Auth.M5Actor(ctx, g, false)
			if e != nil {
				return e
			}
			if err != nil {
				return platform.Denied
			}
			result, e := s.m5RPC(ctx, a, req, limiter)
			if e != nil {
				return e
			}
			if result == nil {
				status = 202
				return nil
			}
			reply = doc{"jsonrpc": "2.0", "id": req["id"], "result": result}
			return nil
		})
		if e == nil {
			e = s.Store.InTransaction(ctx, func(ctx context.Context) error { _, e := s.Auth.M5Actor(ctx, g, true); return e })
		}
		switch {
		case errors.Is(e, errM5Arguments):
			id := req["id"]
			if platform.Int(req, "id") < 1 {
				id = nil
			}
			platform.M5JSON(w, 200, doc{"jsonrpc": "2.0", "id": id, "error": doc{"code": -32602, "message": "Invalid params"}})
		case errors.Is(e, platform.Denied):
			fail(403, "access_denied")
		case e != nil:
			fail(503, "temporarily_unavailable")
		default:
			platform.M5JSON(w, status, reply)
		}
	})
}

var errM5Arguments = errors.New("M5 参数无效")

func (s *Server) m5RPC(ctx context.Context, a *auth.Actor, d doc, limiter *httpx.RateLimiter) (doc, error) {
	p := platform.Nested(d, "params")
	if d["jsonrpc"] != "2.0" || p == nil {
		return nil, errM5Arguments
	}
	if d["method"] == "notifications/initialized" && platform.Exact(d, "jsonrpc method params") && len(p) == 0 {
		return nil, nil
	}
	if !platform.Exact(d, "jsonrpc id method params") || platform.Int(d, "id") < 1 {
		return nil, errM5Arguments
	}
	switch d["method"] {
	case "initialize":
		info := platform.Nested(p, "clientInfo")
		if !platform.Exact(p, "protocolVersion capabilities clientInfo") || p["protocolVersion"] != "2025-06-18" ||
			!platform.Exact(platform.Nested(p, "capabilities"), "") || !platform.Exact(info, "name version") || str(info, "name") == "" || str(info, "version") == "" {
			return nil, errM5Arguments
		}
		return doc{"protocolVersion": "2025-06-18", "capabilities": doc{"tools": doc{}}, "serverInfo": doc{"name": "yaji", "version": "1"}}, nil
	case "ping":
		if len(p) != 0 {
			return nil, errM5Arguments
		}
		return doc{}, nil
	case "tools/list", "tools/call":
	default:
		return nil, platform.Denied
	}
	tools := []doc{}
	for _, t := range s.Tools() {
		if mcp.DelegationTool(&t) {
			tools = append(tools, doc{"name": t.Name, "description": t.Description, "inputSchema": doc{"type": "object", "properties": doc{}, "required": []string{}, "additionalProperties": false}})
		}
	}
	if len(tools) != 2 {
		return nil, platform.Unavailable
	}
	if d["method"] == "tools/list" {
		if len(p) != 0 {
			return nil, errM5Arguments
		}
		return doc{"tools": tools}, nil
	}
	if !platform.Exact(p, "name arguments") || !platform.Exact(platform.Nested(p, "arguments"), "") {
		return nil, errM5Arguments
	}
	if ok, _ := limiter.Allow(a.ID()); !ok {
		return nil, platform.Unavailable
	}
	var obj doc
	switch p["name"] {
	case "yaji_whoami":
		obj = doc{"user": doc{"id": a.ID()}}
	case "yaji_list_my_works":
		cards, _, err := s.myWorkPage(ctx, a, 50, "")
		if err != nil {
			return nil, err
		}
		items := make([]doc, 0, len(cards))
		for _, c := range cards {
			if !platform.Reference(c.ID) || c.Title == "" {
				return nil, platform.Denied
			}
			items = append(items, doc{"id": c.ID, "title": c.Title})
		}
		obj = doc{"items": items}
	default:
		return nil, platform.Denied
	}
	return doc{"content": []any{}, "isError": false, "structuredContent": doc{"status": "succeeded", "object": obj}}, nil
}
