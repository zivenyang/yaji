package mcp

import (
	"bytes"
	"encoding/json"
	"regexp"

	"yaji/internal/auth"
	"yaji/internal/platform"
)

// DelegationTool is independent of discovery profiles and client hints.
// A change to an approved tool's security metadata must fail closed too.
func DelegationTool(t *Tool) bool {
	return t != nil && (t.Name == "yaji_whoami" || t.Name == "yaji_list_my_works") && t.Scope == auth.ScopeRead && t.ReadOnly && !t.AdminOnly && !t.Sensitive && !t.HostOnly && !t.Destructive && t.Feature == ""
}

type Page struct {
	Limit  int    `json:"limit"`
	Cursor string `json:"cursor"`
}

var cursorPattern = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

func DelegationArgs(name string, raw json.RawMessage) (Page, bool) {
	p := Page{Limit: 50}
	switch name {
	case "yaji_whoami":
		return p, platform.ClosedObject(bytes.NewReader(raw), &p) == nil
	case "yaji_list_my_works":
		var fields map[string]json.RawMessage
		if platform.ClosedObject(bytes.NewReader(raw), &fields, "limit", "cursor") != nil || json.Unmarshal(raw, &p) != nil {
			return p, false
		}
		return p, p.Limit >= 1 && p.Limit <= 100 && (fields["cursor"] == nil || len(p.Cursor) <= 1024 && cursorPattern.MatchString(p.Cursor))
	}
	return p, false
}

func validRPCID(id json.RawMessage) bool {
	return len(id) > 0 && (id[0] == '"' || id[0] == '-' || id[0] >= '0' && id[0] <= '9')
}

// Validate the original wire bytes before JSON decoding can collapse
// duplicate keys or the external OAuth handler can normalize null to {}.
func validDelegationRequest(body []byte, req *rpcRequest) bool {
	if platform.ClosedObject(bytes.NewReader(body), req, "jsonrpc", "id", "method", "params") != nil || req.JSONRPC != "2.0" {
		return false
	}
	if req.Method == "notifications/initialized" {
		return len(req.ID) == 0
	}
	if !validRPCID(req.ID) {
		return false
	}
	switch req.Method {
	case "initialize", "ping", "tools/list":
		return true
	case "tools/call":
		var params struct {
			Name      string                     `json:"name"`
			Arguments json.RawMessage            `json:"arguments"`
			Meta      map[string]json.RawMessage `json:"_meta"`
		}
		if platform.ClosedObject(bytes.NewReader(req.Params), &params, "name", "arguments", "_meta") != nil || params.Meta["idempotency_key"] != nil {
			return false
		}
		_, ok := DelegationArgs(params.Name, params.Arguments)
		return ok
	}
	return false
}
