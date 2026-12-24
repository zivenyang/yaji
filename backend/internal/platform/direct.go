package platform

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"
	"yaji/internal/httpx"
	"yaji/internal/ids"
)

type DirectAssertion struct {
	Proof
	Target
	Profile    string `json:"profile"`
	SID        string `json:"login_sid"`
	Version    int64  `json:"subject_version"`
	Policy     int64  `json:"policy_version"`
	Generation int64  `json:"generation"`
}

func positive(n int64) bool { return n > 0 && n <= MaxInteger }
func (r *Reader) Verify(client, user string) (Proof, DirectAssertion, error) {
	var p Proof
	var a DirectAssertion
	if verifyJWT(client, r.keys, &p) != nil || p.Issuer != r.ID || p.Sub != r.ID || !p.valid(r.Endpoint) {
		return p, a, InvalidClient
	}
	if verifyJWT(user, r.Provider.users, &a, "profile", "login_sid", "subject_version", "policy_version", "generation", "client_id", "resource", "purpose", "scope") != nil ||
		!a.valid(r.Endpoint) || a.Profile != DirectProfile || a.Issuer != r.Provider.Issuer || !slices.Contains(r.Subjects, a.Sub) || !Reference(a.SID) || !positive(a.Version) || !positive(a.Policy) || !positive(a.Generation) || a.Target != (Target{r.ID, r.Resource, "read", "yaji:read"}) || a.JTI == p.JTI {
		return p, a, Denied
	}
	return p, a, nil
}

type DirectCheck struct {
	Profile    string `json:"profile"`
	Issuer     string `json:"iss"`
	Stage      string `json:"stage"`
	Sub        string `json:"sub"`
	SID        string `json:"login_sid"`
	Version    int64  `json:"subject_version"`
	Policy     int64  `json:"policy_version"`
	ClientID   string `json:"client_id"`
	Resource   string `json:"resource"`
	Generation int64  `json:"generation,omitempty"`
	Purpose    string `json:"purpose,omitempty"`
	Scope      string `json:"scope,omitempty"`
	JTI        string `json:"assertion_jti,omitempty"`
}

func (p *Provider) post(ctx context.Context, address string, body any) ([]byte, error) {
	raw, _ := json.Marshal(body)
	req, e := http.NewRequestWithContext(ctx, "POST", address, bytes.NewReader(raw))
	if e != nil {
		return nil, Unavailable
	}
	req.Header.Set("X-Request-ID", ids.Token(18))
	req.Header.Set("Content-Type", "application/json")
	resp, e := p.internal.Do(req)
	if e != nil {
		return nil, Unavailable
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || strings.Split(resp.Header.Get("Content-Type"), ";")[0] != "application/json" || !httpx.IsNoStore(resp.Header) {
		return nil, Unavailable
	}
	raw, e = io.ReadAll(io.LimitReader(resp.Body, 16385))
	if e != nil || len(raw) > 16384 {
		return nil, Unavailable
	}
	return raw, nil
}
func (p *Provider) CheckWeb(ctx context.Context, b Binding) (int64, error) {
	return p.check(ctx, DirectCheck{Profile: DirectProfile, Issuer: p.Issuer, Stage: "web", Sub: b.Sub, SID: b.SID, Version: b.Version, Policy: b.Policy, ClientID: p.WebClient, Resource: p.origin})
}
func (r *Reader) Check(ctx context.Context, a DirectAssertion, stage string) (int64, error) {
	if !slices.Contains(r.Subjects, a.Sub) || a.ClientID != r.ID || a.Resource != r.Resource || !positive(a.Generation) || a.Purpose != "read" || a.Scope != "yaji:read" || !jtiPattern.MatchString(a.JTI) {
		return 0, Denied
	}
	return r.Provider.check(ctx, DirectCheck{DirectProfile, r.Provider.Issuer, stage, a.Sub, a.SID, a.Version, a.Policy, r.ID, r.Resource, a.Generation, a.Purpose, a.Scope, a.JTI})
}
func (p *Provider) check(ctx context.Context, in DirectCheck) (int64, error) {
	if p.Direct == nil || !p.Allows(in.Sub) || !Reference(in.SID) || !positive(in.Version) || !positive(in.Policy) {
		return 0, Denied
	}
	raw, e := p.post(ctx, p.Direct.Status, in)
	if e != nil {
		return 0, e
	}
	var out struct {
		DirectCheck
		Active  *bool `json:"active"`
		Checked int64 `json:"checked_at"`
		Expires int64 `json:"expires_at"`
	}
	fields := []string{"active", "checked_at", "expires_at", "profile", "iss", "stage", "sub", "login_sid", "subject_version", "policy_version", "client_id", "resource"}
	if in.Stage != "web" {
		fields = append(fields, "generation", "purpose", "scope", "assertion_jti")
	}
	now := time.Now().Unix()
	if ClosedObject(bytes.NewReader(raw), &out, fields...) != nil || out.Active == nil || out.Checked < now-2 || out.Checked > now+2 {
		return 0, Unavailable
	}
	if !*out.Active {
		if ClosedObject(bytes.NewReader(raw), &out, "active", "checked_at") != nil {
			return 0, Unavailable
		}
		return 0, Denied
	}
	if out.DirectCheck != in || !positive(out.Expires) || out.Expires <= max(now, out.Checked) {
		return 0, Unavailable
	}
	return out.Expires, nil
}
func (p *Provider) Head(ctx context.Context, after int64) (int64, error) {
	raw, e := p.post(ctx, p.Direct.Reconcile, map[string]any{"profile": DirectProfile, "iss": p.Issuer, "after_seq": after})
	if e != nil {
		return 0, e
	}
	var out struct {
		Profile string `json:"profile"`
		Issuer  string `json:"iss"`
		After   *int64 `json:"after_seq"`
		Head    *int64 `json:"head_seq"`
	}
	if ClosedObject(bytes.NewReader(raw), &out, "profile", "iss", "after_seq", "head_seq") != nil || out.Profile != DirectProfile || out.Issuer != p.Issuer || out.After == nil || *out.After != after || out.Head == nil || *out.Head < 0 || *out.Head > MaxInteger {
		return 0, Unavailable
	}
	return *out.Head, nil
}
