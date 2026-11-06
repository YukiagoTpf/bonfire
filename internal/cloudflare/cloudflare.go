// Package cloudflare is the little of the Cloudflare API that `firelink
// setup` uses: check a token, list its zones, point a DNS record at the hub,
// and make a Cloudflare Tunnel to it (docs/deploy.md §1.1).
package cloudflare

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// DefaultBase is the API's address.
const DefaultBase = "https://api.cloudflare.com/client/v4"

// The token permissions, as the dashboard names them.
const (
	PermDNS    = "Zone · DNS · Edit"
	PermTunnel = "Account · Cloudflare Tunnel · Edit"
)

// Client calls the API with an API token.
type Client struct {
	Token string
	// Base is the API's address; DefaultBase when empty.
	Base string
	HTTP *http.Client
}

// Error is what the API said no with.
type Error struct {
	// Op is what was being done, e.g. "list zones".
	Op     string
	Status int
	Codes  []int
	Msgs   []string
	// Need is the token permission the call takes, for telling the user
	// what to add when the token lacks it.
	Need string
}

func (e *Error) Error() string {
	msg := strings.Join(e.Msgs, "; ")
	if msg == "" {
		msg = http.StatusText(e.Status)
	}
	switch {
	case e.Invalid():
		return fmt.Sprintf("%s: Cloudflare does not take this token (%s); check it was copied whole and has not expired or been rolled", e.Op, msg)
	case e.Forbidden() && e.Need != "":
		return fmt.Sprintf("%s: the token is missing the permission %q, or the resource is outside its scope (%s)", e.Op, e.Need, msg)
	}
	return fmt.Sprintf("%s: %s (HTTP %d)", e.Op, msg, e.Status)
}

// Invalid reports whether the token itself was refused.
func (e *Error) Invalid() bool {
	if e.Status == http.StatusUnauthorized || e.has(1000) || e.has(6003) || e.has(6111) {
		return true
	}
	for _, m := range e.Msgs {
		if l := strings.ToLower(m); strings.Contains(l, "invalid api token") || strings.Contains(l, "invalid access token") {
			return true
		}
	}
	return false
}

// Forbidden reports whether the token works but may not do this.
func (e *Error) Forbidden() bool {
	return !e.Invalid() && (e.Status == http.StatusForbidden || e.has(10000) || e.has(9109))
}

func (e *Error) has(code int) bool {
	for _, c := range e.Codes {
		if c == code {
			return true
		}
	}
	return false
}

// IsForbidden reports whether err is the API refusing a token that lacks a
// permission.
func IsForbidden(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Forbidden()
}

type envelope struct {
	Success bool            `json:"success"`
	Result  json.RawMessage `json:"result"`
	Errors  []struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"errors"`
	ResultInfo *struct {
		Page       int `json:"page"`
		TotalPages int `json:"total_pages"`
	} `json:"result_info"`
}

// do sends a request and decodes the result into out; it returns the
// page count when the result is paged.
func (c *Client) do(ctx context.Context, op, need, method, path string, query url.Values, body, out any) (int, error) {
	base := c.Base
	if base == "" {
		base = DefaultBase
	}
	u := strings.TrimSuffix(base, "/") + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	hc := c.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 30 * time.Second}
	}
	resp, err := hc.Do(req)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", op, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return 0, fmt.Errorf("%s: %w", op, err)
	}
	var env envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return 0, &Error{Op: op, Status: resp.StatusCode, Msgs: []string{"not a Cloudflare API reply"}, Need: need}
	}
	if !env.Success || resp.StatusCode >= 300 {
		e := &Error{Op: op, Status: resp.StatusCode, Need: need}
		for _, m := range env.Errors {
			e.Codes = append(e.Codes, m.Code)
			e.Msgs = append(e.Msgs, m.Message)
		}
		return 0, e
	}
	if out != nil {
		if err := json.Unmarshal(env.Result, out); err != nil {
			return 0, fmt.Errorf("%s: %w", op, err)
		}
	}
	if env.ResultInfo != nil {
		return env.ResultInfo.TotalPages, nil
	}
	return 0, nil
}

// Verify checks that the token is valid and active. Tokens made under an
// account rather than a user are not known to this endpoint; Verify
// reports them as Invalid, so callers try listing zones before giving up.
func (c *Client) Verify(ctx context.Context) error {
	var r struct {
		Status string `json:"status"`
	}
	if _, err := c.do(ctx, "check the token", "", http.MethodGet, "/user/tokens/verify", nil, nil, &r); err != nil {
		return err
	}
	if r.Status != "active" {
		return fmt.Errorf("check the token: it is %s, not active", r.Status)
	}
	return nil
}

// Zone is a domain on Cloudflare.
type Zone struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Status  string `json:"status"`
	Account struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"account"`
}

// Zones lists the zones the token can see.
func (c *Client) Zones(ctx context.Context) ([]Zone, error) {
	var all []Zone
	for page := 1; ; page++ {
		var zs []Zone
		q := url.Values{"per_page": {"50"}, "page": {fmt.Sprint(page)}}
		pages, err := c.do(ctx, "list zones", PermDNS, http.MethodGet, "/zones", q, nil, &zs)
		if err != nil {
			return nil, err
		}
		all = append(all, zs...)
		if page >= pages || len(zs) == 0 {
			return all, nil
		}
	}
}

// Record is a DNS record.
type Record struct {
	ID      string `json:"id,omitempty"`
	Type    string `json:"type"`
	Name    string `json:"name"`
	Content string `json:"content"`
	Proxied bool   `json:"proxied"`
	// TTL in seconds; 1 is "automatic".
	TTL     int    `json:"ttl"`
	Comment string `json:"comment,omitempty"`
}

func (r Record) String() string { return r.Type + " " + r.Content }

// Records lists a zone's records with this exact name, of every type.
func (c *Client) Records(ctx context.Context, zoneID, name string) ([]Record, error) {
	var rs []Record
	q := url.Values{"name.exact": {name}, "per_page": {"100"}}
	_, err := c.do(ctx, "look up "+name, PermDNS, http.MethodGet, "/zones/"+url.PathEscape(zoneID)+"/dns_records", q, nil, &rs)
	return rs, err
}

// CreateRecord adds a record.
func (c *Client) CreateRecord(ctx context.Context, zoneID string, r Record) (Record, error) {
	var out Record
	r.ID = ""
	_, err := c.do(ctx, "create "+r.Type+" "+r.Name, PermDNS, http.MethodPost, "/zones/"+url.PathEscape(zoneID)+"/dns_records", nil, r, &out)
	return out, err
}

// UpdateRecord overwrites the record r.ID.
func (c *Client) UpdateRecord(ctx context.Context, zoneID string, r Record) (Record, error) {
	var out Record
	id := r.ID
	r.ID = ""
	_, err := c.do(ctx, "update "+r.Type+" "+r.Name, PermDNS, http.MethodPut, "/zones/"+url.PathEscape(zoneID)+"/dns_records/"+url.PathEscape(id), nil, r, &out)
	return out, err
}

// DeleteRecord removes a record.
func (c *Client) DeleteRecord(ctx context.Context, zoneID string, r Record) error {
	_, err := c.do(ctx, "delete "+r.Type+" "+r.Name, PermDNS, http.MethodDelete, "/zones/"+url.PathEscape(zoneID)+"/dns_records/"+url.PathEscape(r.ID), nil, nil, nil)
	return err
}

// Conflicts are the records with the name that stand in the way of want:
// a CNAME cannot share its name with anything, and the hub's name should
// lead nowhere else. Records of want's type are not in it.
func Conflicts(have []Record, want Record) []Record {
	var out []Record
	for _, r := range have {
		switch {
		case r.Type == want.Type:
		case want.Type == "CNAME" && (r.Type == "A" || r.Type == "AAAA"):
			out = append(out, r)
		case r.Type == "CNAME":
			out = append(out, r)
		}
	}
	return out
}

// PutRecord makes want the zone's only record of its type at its name:
// it updates one that is there, or creates it. Other records of the type
// are an error, as are Conflicts unless replace says to delete them first.
// It returns what it did, for telling the user.
func (c *Client) PutRecord(ctx context.Context, zoneID string, want Record, replace func([]Record) bool) (string, error) {
	have, err := c.Records(ctx, zoneID, want.Name)
	if err != nil {
		return "", err
	}
	var same []Record
	for _, r := range have {
		if r.Type == want.Type {
			same = append(same, r)
		}
	}
	if len(same) > 1 {
		return "", fmt.Errorf("%s has %d %s records; remove the extra ones in the Cloudflare dashboard or pick another name", want.Name, len(same), want.Type)
	}
	if cs := Conflicts(have, want); len(cs) > 0 {
		if replace == nil || !replace(cs) {
			return "", fmt.Errorf("%s already has %s; pick another name or let setup replace it", want.Name, joinRecords(cs))
		}
		for _, r := range cs {
			if err := c.DeleteRecord(ctx, zoneID, r); err != nil {
				return "", err
			}
		}
	}
	if len(same) == 1 {
		old := same[0]
		if old.Content == want.Content && old.Proxied == want.Proxied {
			return "kept " + want.Name + " " + want.String(), nil
		}
		want.ID = old.ID
		if _, err := c.UpdateRecord(ctx, zoneID, want); err != nil {
			return "", err
		}
		return fmt.Sprintf("changed %s from %s to %s", want.Name, old, want), nil
	}
	if _, err := c.CreateRecord(ctx, zoneID, want); err != nil {
		return "", err
	}
	return "added " + want.Name + " " + want.String(), nil
}

func joinRecords(rs []Record) string {
	s := make([]string, len(rs))
	for i, r := range rs {
		s[i] = r.String()
	}
	return strings.Join(s, ", ")
}

// Tunnel is a Cloudflare Tunnel managed from the dashboard or API
// (config_src cloudflare): cloudflared runs it with a token and fetches
// its ingress rules.
type Tunnel struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Token string `json:"token,omitempty"`
}

func tunnelsPath(accountID string) string {
	return "/accounts/" + url.PathEscape(accountID) + "/cfd_tunnel"
}

// FindTunnel returns the account's tunnel with this name that is not
// deleted, or nil.
func (c *Client) FindTunnel(ctx context.Context, accountID, name string) (*Tunnel, error) {
	var ts []Tunnel
	q := url.Values{"name": {name}, "is_deleted": {"false"}}
	if _, err := c.do(ctx, "look up tunnels", PermTunnel, http.MethodGet, tunnelsPath(accountID), q, nil, &ts); err != nil {
		return nil, err
	}
	for _, t := range ts {
		if t.Name == name {
			return &t, nil
		}
	}
	return nil, nil
}

// CreateTunnel makes a tunnel whose configuration lives on Cloudflare.
// The reply carries the token cloudflared runs it with.
func (c *Client) CreateTunnel(ctx context.Context, accountID, name string) (*Tunnel, error) {
	var t Tunnel
	body := map[string]string{"name": name, "config_src": "cloudflare"}
	if _, err := c.do(ctx, "create the tunnel", PermTunnel, http.MethodPost, tunnelsPath(accountID), nil, body, &t); err != nil {
		return nil, err
	}
	if t.ID == "" {
		return nil, errors.New("create the tunnel: no id in the reply")
	}
	return &t, nil
}

// TunnelToken is the token cloudflared runs a tunnel with.
func (c *Client) TunnelToken(ctx context.Context, accountID, tunnelID string) (string, error) {
	var tok string
	_, err := c.do(ctx, "get the tunnel's token", PermTunnel, http.MethodGet, tunnelsPath(accountID)+"/"+url.PathEscape(tunnelID)+"/token", nil, nil, &tok)
	if err == nil && tok == "" {
		err = errors.New("get the tunnel's token: empty")
	}
	return tok, err
}

// Ingress is a tunnel ingress rule: requests for Hostname go to Service.
// A rule with no hostname catches the rest and must come last.
type Ingress struct {
	Hostname string `json:"hostname,omitempty"`
	Service  string `json:"service"`
}

// SetIngress replaces the tunnel's ingress rules; a catch-all 404 is added
// at the end.
func (c *Client) SetIngress(ctx context.Context, accountID, tunnelID string, rules []Ingress) error {
	rules = append(rules[:len(rules):len(rules)], Ingress{Service: "http_status:404"})
	body := map[string]any{"config": map[string]any{"ingress": rules}}
	_, err := c.do(ctx, "set the tunnel's routes", PermTunnel, http.MethodPut, tunnelsPath(accountID)+"/"+url.PathEscape(tunnelID)+"/configurations", nil, body, nil)
	return err
}

// TunnelTarget is what a CNAME to a tunnel points at.
func TunnelTarget(tunnelID string) string { return tunnelID + ".cfargotunnel.com" }
