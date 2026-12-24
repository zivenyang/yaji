package api

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"

	"yaji/internal/auth"
	"yaji/internal/httpx"
	"yaji/internal/mcp"
	"yaji/internal/platform"
)

// Bind the existing keyset cursor to this member, instance and purpose.
// No per-page state or business writes are needed.
func (s *Server) pageMAC(member, cursor string) string {
	mac := hmac.New(sha256.New, []byte(s.Cfg.SessionSecret))
	mac.Write([]byte("yaji-read-v2\x00" + s.Cfg.PublicOrigin + "\x00" + member + "\x00" + cursor))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// Never enter the general dispatcher, operation recorder, replay store or
// write hooks. Project only the two approved views inside a read-only tx.
func (s *Server) delegatedRead(ctx context.Context, a *auth.Actor, name string, args json.RawMessage) (map[string]any, *mcp.ToolError) {
	page, ok := mcp.DelegationArgs(name, args)
	if !ok {
		return nil, badToolArgs("只读委托参数无效")
	}
	if page.Cursor != "" {
		n := len(page.Cursor) - base64.RawURLEncoding.EncodedLen(sha256.Size)
		if n <= 0 || !hmac.Equal([]byte(page.Cursor[n:]), []byte(s.pageMAC(a.ClientID+"\x00"+a.ID(), page.Cursor[:n]))) {
			return nil, badToolArgs("请使用本人上一页的 nextCursor")
		}
		page.Cursor = page.Cursor[:n]
	}
	obj := map[string]any{}
	err := s.Store.WithReadOnlySnapshot(ctx, func(ctx context.Context) error {
		u, err := s.Auth.DelegationMember(ctx, a)
		if err != nil {
			return err
		}
		current := *a
		current.User = *u
		switch name {
		case "yaji_whoami":
			obj["user"] = u.View()
			obj["auth"] = map[string]any{"role": u.Role, "resource": a.Resource, "scopes": []string{auth.ScopeRead}, "requestableScopes": []string{}}
		case "yaji_list_my_works":
			cards, next, err := s.myWorkPage(ctx, &current, page.Limit, page.Cursor)
			if err != nil {
				return err
			}
			items := make([]map[string]any, 0, len(cards))
			for _, c := range cards {
				items = append(items, map[string]any{"id": c.ID, "packageName": c.PackageName, "title": c.Title, "kind": c.Kind, "summary": c.Summary, "visibility": c.Visibility, "state": c.State, "defaultVersionId": c.DefaultVersionID, "latestVersion": c.LatestVersion, "draftVersionCount": c.DraftVersionCount})
			}
			obj["items"] = items
			if next != "" {
				obj["nextCursor"] = next + s.pageMAC(a.ClientID+"\x00"+u.ID, next)
			}
		default:
			return platform.Denied
		}
		return nil
	})
	if err != nil {
		var ae *httpx.APIError
		if errors.As(err, &ae) {
			return nil, toolErr(ae.Code, ae.Message, nil)
		}
		return nil, toolErr("unavailable", "无法核实权限或读取本人数据", nil)
	}
	return map[string]any{"object": obj, "status": "succeeded"}, nil
}
