package platform

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"yaji/internal/httpx"
	"yaji/internal/ids"
)

const GatewayID = "ai-cloud-yaji"
const CapabilityPath = "/internal/v2/delegation-capabilities"

// ClosedObject rejects extensions, case variants, nulls and duplicate keys
// (including nested ones). The caller checks required values and ranges.
func ClosedObject(r io.Reader, dst any, allowed ...string) error {
	fields, raw, err := readObject(r)
	if err != nil {
		return err
	}
	for k, v := range fields {
		if !slices.Contains(allowed, k) || string(v) == "null" {
			return Denied
		}
	}
	if json.Unmarshal(raw, dst) != nil {
		return Denied
	}
	return nil
}

type Target struct {
	ClientID string `json:"client_id"`
	Resource string `json:"resource"`
	Purpose  string `json:"purpose"`
	Scope    string `json:"scope"`
}

func (c *Client) target() Target          { return Target{GatewayID, c.origin + "/mcp", "read", "yaji:read"} }
func (c *Client) DelegationEnabled() bool { return c != nil && len(c.gateway) > 0 }

type Capability struct {
	Issuer   string `json:"iss"`
	ClientID string `json:"client_id"`
	Resource string `json:"resource"`
	Profile  string `json:"profile"`
}

func (c *Client) Supports(cap Capability) bool {
	return c.DelegationEnabled() && cap == (Capability{c.Issuer, GatewayID, c.target().Resource, "yaji-read-v2"})
}

type Delegation struct {
	Binding
	Target
	AssertionJTI string `json:"assertion_jti"`
}
type delegationCheck struct {
	Delegation
	Stage string `json:"stage"`
}

// The service authenticates as yaji, never as the gateway. Neither JWT nor
// the bearer token is forwarded on these requests.
func (c *Client) postV2(ctx context.Context, path string, data any) (*http.Response, error) {
	raw, err := json.Marshal(data)
	if err != nil {
		return nil, Unavailable
	}
	req, err := http.NewRequestWithContext(ctx, "POST", c.internal+"/internal/v2/"+path, bytes.NewReader(raw))
	if err != nil {
		return nil, Unavailable
	}
	req.Header.Set("X-Request-ID", ids.Token(18))
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.mtls.Do(req)
	if err != nil {
		return nil, Unavailable
	}
	if resp.StatusCode != 200 || strings.Split(resp.Header.Get("Content-Type"), ";")[0] != "application/json" || !httpx.IsNoStore(resp.Header) {
		resp.Body.Close()
		if resp.StatusCode == 403 {
			return nil, Denied
		}
		return nil, Unavailable
	}
	return resp, nil
}

// At least 22 URL-safe characters are needed to encode 128 random bits.
var jtiPattern = regexp.MustCompile(`^[A-Za-z0-9._~-]{22,128}$`)

func reference(v string) bool {
	return v != "" && strings.TrimSpace(v) == v && !strings.ContainsRune(v, 0)
}

func (c *Client) CheckDelegation(ctx context.Context, d Delegation, stage string) (int64, error) {
	if !c.DelegationEnabled() || d.Issuer != c.Issuer || !Subject(d.Sub) ||
		d.Application != "yaji" || d.Mode != "delegation" || !Subject(d.SID) || d.Version < 1 || d.Policy < 1 ||
		d.Target != c.target() || !jtiPattern.MatchString(d.AssertionJTI) || (stage != "exchange" && stage != "use") {
		return 0, Denied
	}
	in := delegationCheck{d, stage}
	resp, err := c.postV2(ctx, "access-status", in)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	var out struct {
		delegationCheck
		Active  *bool `json:"active"`
		Expires int64 `json:"expires_at"`
		Checked int64 `json:"checked_at"`
	}
	err = ClosedObject(resp.Body, &out, "active", "checked_at", "expires_at", "iss", "sub", "application_id", "mode", "platform_sid", "subject_version", "policy_version", "client_id", "resource", "purpose", "scope", "assertion_jti", "stage")
	now := time.Now().Unix()
	if err != nil || out.Active == nil || out.Checked < now-5 || out.Checked > now+2 {
		return 0, Unavailable
	}
	if !*out.Active || out.delegationCheck != in || out.Expires <= max(now, out.Checked) {
		return 0, Denied
	}
	return out.Expires, nil
}
