package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
	"yaji/internal/auth"
	"yaji/internal/httpx"
	"yaji/internal/platform"
)

// The prefix selects a closed transport. No writer is ever passed to the
// general MCP backend, resource discovery, Web or OAuth refresh handlers.
func (s *Server) ReviewedMCP(next http.Handler, limiter *httpx.RateLimiter) http.Handler {
	slots := make(chan struct{}, 6)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		scheme, raw, _ := strings.Cut(r.Header.Get("Authorization"), " ")
		if !strings.HasPrefix(raw, auth.WritePrefix) {
			next.ServeHTTP(w, r)
			return
		}
		httpx.SetCache(w, "no-store", "")
		fail := func(status int) { httpx.WriteJSON(w, status, doc{"error": http.StatusText(status)}) }
		if !strings.EqualFold(scheme, "Bearer") || len(r.Header.Values("Authorization")) != 1 || r.Method != "POST" || r.URL.RequestURI() != "/mcp" || "https://"+r.Host != s.Cfg.PublicOrigin || !platform.JSONHeader(r.Header) || len(r.Header.Values("MCP-Protocol-Version")) != 1 || r.Header.Get("MCP-Protocol-Version") != "2025-06-18" {
			fail(401)
			return
		}
		for _, h := range []string{"Cookie", "Origin", "X-Yaji-Profile", "Idempotency-Key"} {
			if r.Header.Values(h) != nil {
				fail(403)
				return
			}
		}
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		default:
			fail(503)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(5 * time.Second))
		body, e := io.ReadAll(io.LimitReader(r.Body, (1<<20)+1))
		if len(body) > 1<<20 {
			fail(413)
			return
		}
		if e != nil {
			fail(400)
			return
		}
		g, e := s.Auth.UseWrite(ctx, raw)
		if e != nil {
			if deniedReview(e) {
				fail(401)
			} else {
				fail(503)
			}
			return
		}
		d, e := platform.ParseDoc(body)
		invalid := func() {
			httpx.WriteJSON(w, 200, doc{"jsonrpc": "2.0", "id": d["id"], "error": doc{"code": -32602, "message": "参数无效"}})
		}
		if len(body) > 16<<10 && d["method"] != "tools/call" {
			fail(413)
			return
		}
		if e != nil || !platform.Exact(d, "id? method jsonrpc params?") || d["jsonrpc"] != "2.0" {
			invalid()
			return
		}
		params := obj(d, "params")
		if d["params"] != nil && params == nil {
			invalid()
			return
		}
		if d["method"] == "notifications/initialized" && d["id"] == nil && len(params) == 0 {
			w.WriteHeader(202)
			return
		}
		switch d["id"].(type) {
		case string, json.Number:
		default:
			invalid()
			return
		}
		op := platform.Operations[g.Op()]
		var result doc
		switch d["method"] {
		case "initialize":
			info := obj(params, "clientInfo")
			if !platform.Exact(params, "protocolVersion capabilities clientInfo") || params["protocolVersion"] != "2025-06-18" || !platform.Exact(obj(params, "capabilities"), "") || !platform.Exact(info, "name version") || str(info, "name") == "" || str(info, "version") == "" {
				invalid()
				return
			}
			result = doc{"protocolVersion": "2025-06-18", "capabilities": doc{"tools": doc{}}, "serverInfo": doc{"name": "yaji", "version": "1"}}
		case "ping", "tools/list":
			if len(params) != 0 {
				invalid()
				return
			}
			result = doc{}
			if d["method"] == "tools/list" {
				props := doc{}
				keys := strings.Fields(op.Arguments)
				for _, k := range keys {
					typ := "string"
					switch k {
					case "revision":
						typ = "integer"
					case "allowFork", "publish":
						typ = "boolean"
					case "files":
						typ = "array"
					case "creation", "license", "workCard":
						typ = "object"
					}
					props[k] = doc{"type": typ}
				}
				result["tools"] = []doc{{"name": op.Tool, "inputSchema": objSchema(props, keys...)}}
			}
		case "tools/call":
			if ok, delay := limiter.Allow(g.Actor.ID()); !ok {
				httpx.WriteRateLimited(w, r, delay)
				return
			}
			args := obj(params, "arguments")
			if !platform.Exact(params, "name arguments") {
				invalid()
				return
			}
			if str(params, "name") == "" {
				invalid()
				return
			}
			if params["name"] != op.Tool {
				fail(403)
				return
			}
			if !platform.Exact(args, op.Arguments) {
				invalid()
				return
			}
			out, e := s.runReview(ctx, g, args)
			switch {
			case deniedReview(e):
				fail(403)
				return
			case errors.Is(e, errReviewPending), errors.Is(e, errReviewConflict), errors.Is(e, errReviewUnknown):
				out = doc{"code": e.Error()}
			case e != nil:
				fail(503)
				return
			}
			result = doc{"content": []doc{{"type": "text", "text": string(mustJSON(out))}}, "isError": e != nil, "structuredContent": out}
		default:
			fail(403)
			return
		}
		httpx.WriteJSON(w, 200, doc{"jsonrpc": "2.0", "id": d["id"], "result": result})
	})
}
