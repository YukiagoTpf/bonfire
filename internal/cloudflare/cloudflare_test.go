package cloudflare

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const token = "test-token"

// reply writes an API envelope.
func reply(w http.ResponseWriter, status int, result any, errs ...string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	type msg struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	}
	env := map[string]any{"success": status < 300, "result": result, "errors": []msg{}, "messages": []msg{}}
	var ms []msg
	for _, e := range errs {
		var code int
		var text string
		fmt.Sscanf(e, "%d", &code)
		_, text, _ = strings.Cut(e, " ")
		ms = append(ms, msg{code, text})
	}
	if ms != nil {
		env["errors"] = ms
	}
	json.NewEncoder(w).Encode(env)
}

func fake(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			reply(w, 400, nil, "6003 Invalid request headers")
			return
		}
		h(w, r)
	}))
	t.Cleanup(srv.Close)
	return &Client{Token: token, Base: srv.URL + "/client/v4", HTTP: srv.Client()}
}

func body(t *testing.T, r *http.Request) map[string]any {
	t.Helper()
	b, _ := io.ReadAll(r.Body)
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("%s %s: body %q: %v", r.Method, r.URL.Path, b, err)
	}
	if r.Header.Get("Content-Type") != "application/json" {
		t.Errorf("%s %s: content type %q", r.Method, r.URL.Path, r.Header.Get("Content-Type"))
	}
	return m
}

func TestVerify(t *testing.T) {
	ctx := context.Background()
	c := fake(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/client/v4/user/tokens/verify" {
			t.Errorf("path %s", r.URL.Path)
		}
		reply(w, 200, map[string]string{"id": "x", "status": "active"})
	})
	if err := c.Verify(ctx); err != nil {
		t.Fatal(err)
	}

	bad := fake(t, func(w http.ResponseWriter, r *http.Request) {
		reply(w, 401, nil, "1000 Invalid API Token")
	})
	err := bad.Verify(ctx)
	var e *Error
	if !errors.As(err, &e) || !e.Invalid() || !strings.Contains(err.Error(), "copied whole") {
		t.Fatalf("an invalid token: %v", err)
	}

	off := fake(t, func(w http.ResponseWriter, r *http.Request) {
		reply(w, 200, map[string]string{"id": "x", "status": "disabled"})
	})
	if err := off.Verify(ctx); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("a disabled token: %v", err)
	}
}

func TestZonesPages(t *testing.T) {
	c := fake(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/client/v4/zones" {
			t.Errorf("path %s", r.URL.Path)
		}
		page := r.URL.Query().Get("page")
		zone := map[string]any{"id": "z" + page, "name": "example" + page + ".com", "status": "active", "account": map[string]string{"id": "acc", "name": "me"}}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"success": true, "errors": []any{}, "result": []any{zone},
			"result_info": map[string]int{"page": 1, "total_pages": 2},
		})
	})
	zs, err := c.Zones(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(zs) != 2 || zs[0].Name != "example1.com" || zs[1].ID != "z2" || zs[1].Account.ID != "acc" {
		t.Fatalf("zones %+v", zs)
	}
}

// dns is a fake zone's records.
type dns struct {
	t       *testing.T
	records []Record
	next    int
	calls   []string
}

func (d *dns) handler(w http.ResponseWriter, r *http.Request) {
	d.calls = append(d.calls, r.Method)
	base := "/client/v4/zones/zone1/dns_records"
	switch {
	case r.Method == http.MethodGet && r.URL.Path == base:
		name := r.URL.Query().Get("name.exact")
		var out []Record
		for _, rec := range d.records {
			if rec.Name == name {
				out = append(out, rec)
			}
		}
		reply(w, 200, out)
	case r.Method == http.MethodPost && r.URL.Path == base:
		m := body(d.t, r)
		d.next++
		rec := Record{ID: fmt.Sprint("r", d.next), Type: m["type"].(string), Name: m["name"].(string), Content: m["content"].(string), Proxied: m["proxied"].(bool)}
		if _, ok := m["id"]; ok {
			d.t.Error("create sent an id")
		}
		if ttl, _ := m["ttl"].(float64); ttl != 1 {
			d.t.Errorf("ttl %v", m["ttl"])
		}
		d.records = append(d.records, rec)
		reply(w, 200, rec)
	case r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, base+"/"):
		id := strings.TrimPrefix(r.URL.Path, base+"/")
		m := body(d.t, r)
		for i := range d.records {
			if d.records[i].ID == id {
				d.records[i].Content, d.records[i].Proxied = m["content"].(string), m["proxied"].(bool)
				reply(w, 200, d.records[i])
				return
			}
		}
		reply(w, 404, nil, "81044 Record does not exist.")
	case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, base+"/"):
		id := strings.TrimPrefix(r.URL.Path, base+"/")
		for i := range d.records {
			if d.records[i].ID == id {
				d.records = append(d.records[:i], d.records[i+1:]...)
				reply(w, 200, map[string]string{"id": id})
				return
			}
		}
		reply(w, 404, nil, "81044 Record does not exist.")
	default:
		d.t.Errorf("unexpected %s %s", r.Method, r.URL)
		reply(w, 404, nil, "7003 Could not route")
	}
}

func TestPutRecord(t *testing.T) {
	ctx := context.Background()
	d := &dns{t: t, records: []Record{{ID: "old", Type: "TXT", Name: "bonfire.example.com", Content: "hello"}}}
	c := fake(t, d.handler)
	a := Record{Type: "A", Name: "bonfire.example.com", Content: "203.0.113.7", TTL: 1}

	did, err := c.PutRecord(ctx, "zone1", a, nil)
	if err != nil || did != "added bonfire.example.com A 203.0.113.7" {
		t.Fatalf("create: %q %v", did, err)
	}
	// Run again: nothing to do.
	d.calls = nil
	did, err = c.PutRecord(ctx, "zone1", a, nil)
	if err != nil || !strings.HasPrefix(did, "kept") || len(d.calls) != 1 {
		t.Fatalf("again: %q %v %v", did, err, d.calls)
	}
	// The server moved.
	a.Content = "203.0.113.8"
	did, err = c.PutRecord(ctx, "zone1", a, nil)
	if err != nil || did != "changed bonfire.example.com from A 203.0.113.7 to A 203.0.113.8" {
		t.Fatalf("update: %q %v", did, err)
	}
	if len(d.records) != 2 || d.records[1].Content != "203.0.113.8" {
		t.Fatalf("records %+v", d.records)
	}

	// Switching to a tunnel: the A record is in the way of the CNAME.
	cname := Record{Type: "CNAME", Name: "bonfire.example.com", Content: TunnelTarget("t1"), Proxied: true, TTL: 1}
	if _, err := c.PutRecord(ctx, "zone1", cname, func([]Record) bool { return false }); err == nil || !strings.Contains(err.Error(), "already has A 203.0.113.8") {
		t.Fatalf("a conflict not replaced: %v", err)
	}
	var asked []Record
	did, err = c.PutRecord(ctx, "zone1", cname, func(rs []Record) bool { asked = rs; return true })
	if err != nil || len(asked) != 1 || asked[0].Type != "A" {
		t.Fatalf("replace: %q %v %v", did, err, asked)
	}
	if len(d.records) != 2 || d.records[1].Type != "CNAME" || !d.records[1].Proxied || d.records[0].Type != "TXT" {
		t.Fatalf("records after replacing %+v", d.records)
	}

	// Two A records: setup does not pick one.
	d.records = []Record{{ID: "1", Type: "A", Name: "x.example.com", Content: "192.0.2.1"}, {ID: "2", Type: "A", Name: "x.example.com", Content: "192.0.2.2"}}
	if _, err := c.PutRecord(ctx, "zone1", Record{Type: "A", Name: "x.example.com", Content: "203.0.113.7", TTL: 1}, nil); err == nil || !strings.Contains(err.Error(), "2 A records") {
		t.Fatalf("two records: %v", err)
	}
}

func TestConflicts(t *testing.T) {
	have := []Record{{Type: "A"}, {Type: "AAAA"}, {Type: "CNAME"}, {Type: "TXT"}, {Type: "MX"}}
	got := func(want string) string {
		var s []string
		for _, r := range Conflicts(have, Record{Type: want}) {
			s = append(s, r.Type)
		}
		return strings.Join(s, ",")
	}
	if g := got("A"); g != "CNAME" {
		t.Errorf("A: %s", g)
	}
	if g := got("CNAME"); g != "A,AAAA" {
		t.Errorf("CNAME: %s", g)
	}
}

func TestTunnel(t *testing.T) {
	ctx := context.Background()
	base := "/client/v4/accounts/acc/cfd_tunnel"
	var ingress []any
	c := fake(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == base:
			q := r.URL.Query()
			if q.Get("is_deleted") != "false" {
				t.Errorf("is_deleted %q", q.Get("is_deleted"))
			}
			var out []Tunnel
			if q.Get("name") == "firelink-old" {
				out = append(out, Tunnel{ID: "t-old", Name: "firelink-old"})
			}
			reply(w, 200, out)
		case r.Method == http.MethodPost && r.URL.Path == base:
			m := body(t, r)
			if m["name"] != "firelink-new" || m["config_src"] != "cloudflare" {
				t.Errorf("create %v", m)
			}
			reply(w, 200, map[string]any{"id": "t-new", "name": m["name"], "token": "tunnel-token-new"})
		case r.Method == http.MethodGet && r.URL.Path == base+"/t-old/token":
			reply(w, 200, "tunnel-token-old")
		case r.Method == http.MethodPut && r.URL.Path == base+"/t-new/configurations":
			m := body(t, r)
			ingress = m["config"].(map[string]any)["ingress"].([]any)
			reply(w, 200, map[string]any{"tunnel_id": "t-new"})
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL)
			reply(w, 404, nil, "7003 Could not route")
		}
	})

	if tun, err := c.FindTunnel(ctx, "acc", "firelink-old"); err != nil || tun == nil || tun.ID != "t-old" {
		t.Fatalf("find: %+v %v", tun, err)
	}
	if tun, err := c.FindTunnel(ctx, "acc", "firelink-new"); err != nil || tun != nil {
		t.Fatalf("find none: %+v %v", tun, err)
	}
	tun, err := c.CreateTunnel(ctx, "acc", "firelink-new")
	if err != nil || tun.ID != "t-new" || tun.Token != "tunnel-token-new" {
		t.Fatalf("create: %+v %v", tun, err)
	}
	if tok, err := c.TunnelToken(ctx, "acc", "t-old"); err != nil || tok != "tunnel-token-old" {
		t.Fatalf("token: %q %v", tok, err)
	}
	rules := []Ingress{{Hostname: "bonfire.example.com", Service: "http://127.0.0.1:8443"}}
	if err := c.SetIngress(ctx, "acc", "t-new", rules); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(ingress)
	if string(b) != `[{"hostname":"bonfire.example.com","service":"http://127.0.0.1:8443"},{"service":"http_status:404"}]` {
		t.Fatalf("ingress %s", b)
	}
	if len(rules) != 1 {
		t.Fatal("SetIngress changed the caller's rules")
	}
}

func TestMissingPermission(t *testing.T) {
	c := fake(t, func(w http.ResponseWriter, r *http.Request) {
		reply(w, 403, nil, "10000 Authentication error")
	})
	_, err := c.FindTunnel(context.Background(), "acc", "firelink-x")
	if !IsForbidden(err) || !strings.Contains(err.Error(), `"Account · Cloudflare Tunnel · Edit"`) {
		t.Fatalf("tunnel: %v", err)
	}
	_, err = c.Records(context.Background(), "zone1", "bonfire.example.com")
	if !IsForbidden(err) || !strings.Contains(err.Error(), `"Zone · DNS · Edit"`) {
		t.Fatalf("dns: %v", err)
	}
	// Not an API reply at all (a proxy's error page).
	html := fake(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(502)
		w.Write([]byte("<html>bad gateway</html>"))
	})
	if _, err := html.Zones(context.Background()); err == nil || !strings.Contains(err.Error(), "not a Cloudflare API reply") {
		t.Fatalf("html: %v", err)
	}
}
