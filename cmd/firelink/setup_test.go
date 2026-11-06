package main

import (
	"bufio"
	"cmp"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	deploy "github.com/YukiagoTpf/bonfire/deploy/firelink"
	"github.com/YukiagoTpf/bonfire/internal/certpin"
)

// fakeCloudflare is the API for one account with one or more zones.
type fakeCloudflare struct {
	t       *testing.T
	mu      sync.Mutex
	token   string
	zones   []string
	records []map[string]any
	tunnels []map[string]any
	ingress []any
	// noTunnel: the token lacks the tunnel permission.
	noTunnel bool
	n        int
}

func (f *fakeCloudflare) reply(w http.ResponseWriter, status int, result any, errs ...map[string]any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if errs == nil {
		errs = []map[string]any{}
	}
	json.NewEncoder(w).Encode(map[string]any{"success": status < 300, "result": result, "errors": errs})
}

func (f *fakeCloudflare) body(r *http.Request) map[string]any {
	var m map[string]any
	if err := json.NewDecoder(r.Body).Decode(&m); err != nil {
		f.t.Errorf("%s %s: %v", r.Method, r.URL.Path, err)
	}
	return m
}

func (f *fakeCloudflare) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer "+f.token {
		f.reply(w, 401, nil, map[string]any{"code": 1000, "message": "Invalid API Token"})
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/client/v4")
	dnsPath := "/zones/zone-0/dns_records"
	if z, _, ok := strings.Cut(strings.TrimPrefix(path, "/zones/"), "/dns_records"); ok && strings.HasPrefix(path, "/zones/") {
		dnsPath = "/zones/" + z + "/dns_records"
	}
	const tunPath = "/accounts/acc/cfd_tunnel"
	switch {
	case path == "/user/tokens/verify":
		f.reply(w, 200, map[string]string{"id": "tok", "status": "active"})
	case path == "/zones":
		var zs []map[string]any
		for i, z := range f.zones {
			zs = append(zs, map[string]any{"id": fmt.Sprint("zone-", i), "name": z, "status": "active", "account": map[string]string{"id": "acc", "name": "me"}})
		}
		f.reply(w, 200, zs)
	case path == dnsPath && r.Method == http.MethodGet:
		var out []map[string]any
		for _, rec := range f.records {
			if rec["name"] == r.URL.Query().Get("name.exact") {
				out = append(out, rec)
			}
		}
		f.reply(w, 200, out)
	case path == dnsPath && r.Method == http.MethodPost:
		m := f.body(r)
		f.n++
		m["id"] = fmt.Sprint("rec-", f.n)
		if m["ttl"] != 1.0 || m["comment"] == "" {
			f.t.Errorf("record %v", m)
		}
		f.records = append(f.records, m)
		f.reply(w, 200, m)
	case strings.HasPrefix(path, dnsPath+"/") && (r.Method == http.MethodPut || r.Method == http.MethodDelete):
		id := strings.TrimPrefix(path, dnsPath+"/")
		i := slices.IndexFunc(f.records, func(m map[string]any) bool { return m["id"] == id })
		if i < 0 {
			f.reply(w, 404, nil, map[string]any{"code": 81044, "message": "Record does not exist."})
			return
		}
		if r.Method == http.MethodDelete {
			f.records = slices.Delete(f.records, i, i+1)
		} else {
			m := f.body(r)
			m["id"] = id
			f.records[i] = m
		}
		f.reply(w, 200, map[string]string{"id": id})
	case strings.HasPrefix(path, tunPath) && f.noTunnel:
		f.reply(w, 403, nil, map[string]any{"code": 10000, "message": "Authentication error"})
	case path == tunPath && r.Method == http.MethodGet:
		var out []map[string]any
		for _, t := range f.tunnels {
			if t["name"] == r.URL.Query().Get("name") {
				out = append(out, map[string]any{"id": t["id"], "name": t["name"]})
			}
		}
		f.reply(w, 200, out)
	case path == tunPath && r.Method == http.MethodPost:
		m := f.body(r)
		if m["config_src"] != "cloudflare" {
			f.t.Errorf("tunnel %v", m)
		}
		f.n++
		t := map[string]any{"id": fmt.Sprint("tun-", f.n), "name": m["name"], "token": fmt.Sprint("tunnel-secret-", f.n)}
		f.tunnels = append(f.tunnels, t)
		f.reply(w, 200, t)
	case strings.HasPrefix(path, tunPath+"/") && strings.HasSuffix(path, "/token"):
		id := strings.TrimSuffix(strings.TrimPrefix(path, tunPath+"/"), "/token")
		f.reply(w, 200, "tunnel-secret-of-"+id)
	case strings.HasPrefix(path, tunPath+"/") && strings.HasSuffix(path, "/configurations") && r.Method == http.MethodPut:
		m := f.body(r)
		f.ingress = m["config"].(map[string]any)["ingress"].([]any)
		f.reply(w, 200, map[string]any{})
	default:
		f.t.Errorf("unexpected %s %s", r.Method, r.URL)
		f.reply(w, 404, nil, map[string]any{"code": 7003, "message": "Could not route"})
	}
}

// fakeServer is a server setup works on: a temporary root, recorded
// commands, Cloudflare and the other web services on one httptest server.
type fakeServer struct {
	t    *testing.T
	h    *host
	root string
	cf   *fakeCloudflare
	dist string

	mu       sync.Mutex
	cmds     []command
	owners   map[string]string
	userMade bool
	active   bool
	busy     map[string]bool
	health   []healthCheck
	ipCert   []ipCertRequest
	// ipCertErr is what issuing an IP certificate returns.
	ipCertErr error
	// released are the files `firelink release` found.
	released []string
	// selfSigned: the hub makes a self-signed certificate when it starts.
	selfSigned bool
	clock      time.Time
	// systemd is the version systemctl reports; 252 by default.
	systemd string
}

func newFakeServer(t *testing.T) *fakeServer {
	t.Helper()
	root := t.TempDir()
	for _, d := range []string{"run/systemd/system", "usr/sbin"} {
		os.MkdirAll(filepath.Join(root, d), 0o755)
	}
	os.WriteFile(filepath.Join(root, "usr/sbin/nologin"), nil, 0o755)
	self := filepath.Join(t.TempDir(), "firelink")
	os.WriteFile(self, []byte("firelink program"), 0o755)

	f := &fakeServer{t: t, root: root, owners: map[string]string{}, busy: map[string]bool{},
		cf: &fakeCloudflare{t: t, token: "cf-secret", zones: []string{"example.com"}}}
	mux := http.NewServeMux()
	mux.Handle("/client/v4/", f.cf)
	mux.HandleFunc("/cdn-cgi/trace", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "fl=1\nh=1.1.1.1\nip=203.0.113.7\nts=1\n")
	})
	mux.HandleFunc("/cloudflare-main.gpg", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("apt key")) })
	mux.HandleFunc("/cloudflared/cloudflared-linux-amd64", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("cloudflared program")) })
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	f.h = &host{
		root: root, goos: "linux", arch: "amd64", euid: 0, self: self,
		urls: setupURLs{
			Cloudflare:          srv.URL + "/client/v4",
			IP:                  srv.URL + "/cdn-cgi/trace",
			CloudflaredKey:      srv.URL + "/cloudflare-main.gpg",
			CloudflaredReleases: srv.URL + "/cloudflared",
		},
		run:  f.run,
		http: srv.Client(),
		lookupUser: func(name string) (int, int, error) {
			if name == hubUser && f.userMade {
				return 990, 990, nil
			}
			return 0, 0, errors.New("unknown user " + name)
		},
		chown: func(path string, uid, gid int) error {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.owners["/"+strings.TrimPrefix(strings.TrimPrefix(path, root), "/")] = fmt.Sprintf("%d:%d", uid, gid)
			return nil
		},
		canListen: func(addr string) error {
			if f.busy[addr] {
				return errors.New("address already in use")
			}
			return nil
		},
		localIP:  func() (string, error) { return "10.0.0.5", nil },
		hostname: func() (string, error) { return "my-vps.example.net", nil },
		issueIPCert: func(ctx context.Context, r ipCertRequest) error {
			f.ipCert = append(f.ipCert, r)
			if f.ipCertErr == nil {
				os.WriteFile(filepath.Join(r.Dir, r.IP+".crt"), []byte("cert"), 0o644)
			}
			return f.ipCertErr
		},
		health: func(ctx context.Context, c healthCheck) error {
			f.health = append(f.health, c)
			if !f.active {
				return errors.New("connection refused")
			}
			return nil
		},
		now:   func() time.Time { return f.clock },
		sleep: func(d time.Duration) { f.clock = f.clock.Add(d) },
	}
	return f
}

// owner is who a file was given to ("uid:gid").
func (f *fakeServer) owner(path string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.owners[path]
}

func (f *fakeServer) run(ctx context.Context, c command) (string, error) {
	f.mu.Lock()
	f.cmds = append(f.cmds, c)
	f.mu.Unlock()
	a := c.args
	switch {
	case a[0] == "useradd":
		f.userMade = true
	case a[0] == "systemctl" && a[1] == "--version":
		return "systemd " + cmp.Or(f.systemd, "252") + " (252.39-1~deb12u1)\n+PAM +AUDIT +SELINUX\n", nil
	case a[0] == "systemctl" && a[1] == "is-active":
		if !f.active {
			return "", errors.New("exit status 3")
		}
	case a[0] == "systemctl" && a[1] == "restart" && a[2] == "firelink":
		f.active = true
		if f.selfSigned {
			f.makeSelfCert()
		}
	case a[0] == "systemctl" && a[1] == "stop" && a[2] == "firelink":
		f.active = false
	case a[0] == binPath:
		if c.user != hubUser {
			f.t.Errorf("%s not as %s", c, hubUser)
		}
		switch a[1] {
		case "init":
			return "hub abc (my-vps) ready in /var/lib/firelink\n", nil
		case "release":
			dir := a[len(a)-1]
			ents, _ := os.ReadDir(filepath.Join(f.root, dir))
			for _, e := range ents {
				f.released = append(f.released, e.Name()+" "+f.owner(filepath.Join(dir, e.Name())))
			}
			return "  bonfire-linux-amd64: build 140 (abc1234)\n", nil
		case "kindle":
			return "Scan with the app:\n\n  [QR]\n  bonfire://kindle?hub=x&code=y\n", nil
		}
	case strings.HasSuffix(a[0], "cloudflared") && a[1] == "--version":
		if !f.h.exists(a[0]) {
			return "", errors.New("no such file")
		}
		return "cloudflared version 2025.10.1 (built 2025-10-01-0000 UTC)\n", nil
	case a[0] == "env" && slices.Contains(a, "install"):
		os.WriteFile(filepath.Join(f.root, "usr/bin/cloudflared"), []byte("cloudflared program"), 0o755)
	case a[0] == "journalctl":
		return "firelink: oops\n", nil
	}
	return "", nil
}

// makeSelfCert is the hub making its self-signed certificate on start.
func (f *fakeServer) makeSelfCert() {
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "x"}, NotAfter: time.Now().Add(time.Hour)}
	der, _ := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	dir := filepath.Join(f.root, defaultData, "tls")
	os.MkdirAll(dir, 0o700)
	os.WriteFile(filepath.Join(dir, "self.crt"), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o644)
}

func (f *fakeServer) selfPin() string {
	b, _ := os.ReadFile(filepath.Join(f.root, defaultData, "tls", "self.crt"))
	blk, _ := pem.Decode(b)
	return certpin.Of(blk.Bytes)
}

// makeDist is a dist directory as install.sh leaves it.
func (f *fakeServer) makeDist() string {
	dir := f.t.TempDir()
	os.WriteFile(filepath.Join(dir, "firelink.service"), deploy.Unit, 0o644)
	os.WriteFile(filepath.Join(dir, "config.example.toml"), deploy.ExampleConfig, 0o644)
	os.WriteFile(filepath.Join(dir, "bonfire-linux-amd64"), []byte("bonfire"), 0o755)
	os.WriteFile(filepath.Join(dir, "SHA256SUMS"), []byte("sums"), 0o644)
	os.WriteFile(filepath.Join(dir, "SHA256SUMS.sig"), []byte("sig"), 0o644)
	f.dist = dir
	return dir
}

func (f *fakeServer) read(path string) string {
	b, err := os.ReadFile(filepath.Join(f.root, path))
	if err != nil {
		f.t.Fatalf("read %s: %v", path, err)
	}
	return string(b)
}

func (f *fakeServer) mode(path string) os.FileMode {
	st, err := os.Stat(filepath.Join(f.root, path))
	if err != nil {
		f.t.Fatalf("stat %s: %v", path, err)
	}
	return st.Mode().Perm()
}

func (f *fakeServer) config() *Config {
	cfg, err := loadConfig(filepath.Join(f.root, defaultConfigPath))
	if err != nil {
		f.t.Fatalf("config: %v", err)
	}
	return cfg
}

// commands are the commands run, as text, those matching the prefix.
func (f *fakeServer) commands(prefix string) []string {
	var out []string
	for _, c := range f.cmds {
		if s := c.String(); strings.HasPrefix(s, prefix) {
			out = append(out, s)
		}
	}
	return out
}

// setup runs firelink setup; input answers the questions (nil: -y).
func (f *fakeServer) setup(o setupOptions, input string, env string) (string, error) {
	f.t.Helper()
	var out strings.Builder
	if o.device == "" {
		o.device = "phone"
	}
	a := &asker{out: &out, yes: o.yes}
	if !o.yes {
		a.in = bufio.NewReader(strings.NewReader(input))
	}
	w := &wizard{h: f.h, o: &o, ask: a, out: &out, cfgPath: defaultConfigPath, envToken: env}
	f.cmds = nil
	err := w.run(context.Background())
	return out.String(), err
}

func TestSetupDirect(t *testing.T) {
	f := newFakeServer(t)
	dist := f.makeDist()
	out, err := f.setup(setupOptions{yes: true, dist: dist}, "", "cf-secret")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}

	// The user, directories and program.
	if got := f.commands("useradd"); len(got) != 1 || got[0] != "useradd --system --user-group --home-dir /var/lib/firelink --no-create-home --shell /usr/sbin/nologin firelink" {
		t.Errorf("useradd %q", got)
	}
	if f.mode(etcDir) != 0o750 || f.owner(etcDir) != "0:990" || f.mode(defaultData) != 0o700 || f.owner(defaultData) != "990:990" {
		t.Errorf("directories %v %s %v %s", f.mode(etcDir), f.owner(etcDir), f.mode(defaultData), f.owner(defaultData))
	}
	if f.read(binPath) != "firelink program" || f.mode(binPath) != 0o755 {
		t.Error("program not installed")
	}
	if f.read(unitPath) != string(deploy.Unit) {
		t.Error("unit")
	}

	// Cloudflare: an A record to this server, not proxied; the token kept
	// for renewals, readable by firelink only.
	if len(f.cf.records) != 1 || f.cf.records[0]["type"] != "A" || f.cf.records[0]["name"] != "bonfire.example.com" ||
		f.cf.records[0]["content"] != "203.0.113.7" || f.cf.records[0]["proxied"] != false {
		t.Errorf("records %v", f.cf.records)
	}
	if f.read(cfTokenPath) != "cf-secret\n" || f.mode(cfTokenPath) != 0o640 || f.owner(cfTokenPath) != "0:990" {
		t.Errorf("token file %o %s", f.mode(cfTokenPath), f.owner(cfTokenPath))
	}

	cfg := f.config()
	if cfg.Name != "my-vps" || cfg.Listen != ":8443" || cfg.URL != "https://bonfire.example.com:8443" ||
		cfg.TLS.Mode != "acme" || cfg.TLS.CloudflareTokenFile != cfTokenPath {
		t.Errorf("config %+v", cfg)
	}
	text := f.read(defaultConfigPath)
	if !strings.Contains(text, "[push]") || !strings.Contains(text, "#[[links]]") || !strings.Contains(text, "Set by firelink setup") {
		t.Errorf("config text:\n%s", text)
	}
	if f.mode(defaultConfigPath) != 0o640 || f.owner(defaultConfigPath) != "0:990" {
		t.Errorf("config file %o %s", f.mode(defaultConfigPath), f.owner(defaultConfigPath))
	}
	if f.h.exists(dropinPath) {
		t.Error("a drop-in for port 8443")
	}

	// init, release, start, pairing code, in that order.
	var order []string
	for _, c := range f.cmds {
		if c.args[0] == binPath || (c.args[0] == "systemctl" && c.args[1] != "is-active") {
			order = append(order, c.args[1]+" "+c.args[len(c.args)-1])
		}
	}
	want := []string{"init " + defaultConfigPath, "release " + order[1][len("release "):], "daemon-reload daemon-reload", "enable firelink", "restart firelink", "kindle phone"}
	if !slices.Equal(order, want) {
		t.Errorf("commands %q", order)
	}
	slices.Sort(f.released)
	if !slices.Equal(f.released, []string{"SHA256SUMS 990:990", "SHA256SUMS.sig 990:990", "bonfire-linux-amd64 990:990", "config.example.toml 990:990", "firelink.service 990:990"}) {
		t.Errorf("released %q", f.released)
	}
	if ents, _ := os.ReadDir(filepath.Join(f.root, defaultData)); len(ents) != 0 {
		t.Errorf("left in the data directory: %v", ents)
	}

	// Checked on this machine, then by its name.
	if len(f.health) != 2 || f.health[0] != (healthCheck{URL: "https://bonfire.example.com:8443", Dial: "127.0.0.1:8443"}) ||
		f.health[1] != (healthCheck{URL: "https://bonfire.example.com:8443"}) {
		t.Errorf("health %+v", f.health)
	}
	if !strings.Contains(out, "bonfire://kindle") || !strings.HasSuffix(out, "After scanning, the app walks you through adding your first computer.\n") {
		t.Errorf("output:\n%s", out)
	}
	if !strings.Contains(out, "Open TCP 8443") {
		t.Errorf("no firewall note:\n%s", out)
	}

	// Again: kept, published and restarted; nothing asked or paired.
	before := f.read(defaultConfigPath)
	out, err = f.setup(setupOptions{yes: true, dist: dist}, "", "")
	if err != nil {
		t.Fatalf("again: %v\n%s", err, out)
	}
	if f.read(defaultConfigPath) != before || len(f.commands("useradd")) != 0 || len(f.commands("(as firelink) "+binPath+" kindle")) != 0 ||
		len(f.commands("(as firelink) "+binPath+" release")) != 1 || len(f.commands("systemctl restart firelink")) != 1 {
		t.Errorf("again: %q\n%s", f.cmds, out)
	}
	if len(f.cf.records) != 1 {
		t.Errorf("records again %v", f.cf.records)
	}
}

func TestSetupDirectAsked(t *testing.T) {
	f := newFakeServer(t)
	f.cf.zones = []string{"example.com", "example.org"}
	f.busy[":8443"] = true
	// name, domain on Cloudflare, token (a wrong one first), zone 2,
	// subdomain, direct, port 8443 is taken so 9443.
	input := "home\ny\nwrong\ncf-secret\n2\nhub\n1\n\n9443\n"
	out, err := f.setup(setupOptions{}, input, "")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, q := range []string{
		"Hub name, shown in the apps [my-vps]: ",
		"Is there a domain on Cloudflare for this hub? [y/N]: ",
		"Cloudflare API token (not shown): ",
		"does not take this token",
		"Which domain?\n  1) example.com\n  2) example.org\n",
		"Name for the hub in example.org (@ for example.org itself) [bonfire]: ",
		"How do apps reach hub.example.org?",
		"Port for the hub [8443]: ",
		"Port 8443 is in use",
	} {
		if !strings.Contains(out, q) {
			t.Errorf("no %q in:\n%s", q, out)
		}
	}
	cfg := f.config()
	if cfg.Name != "home" || cfg.URL != "https://hub.example.org:9443" || cfg.Listen != ":9443" {
		t.Errorf("config %+v", cfg)
	}
	if strings.Contains(out, "cf-secret") {
		t.Error("the token was printed")
	}
}

func TestSetupDNSConflict(t *testing.T) {
	f := newFakeServer(t)
	f.cf.records = []map[string]any{{"id": "old", "type": "CNAME", "name": "bonfire.example.com", "content": "tun-9.cfargotunnel.com", "proxied": true}}
	_, err := f.setup(setupOptions{yes: true, access: "direct"}, "", "cf-secret")
	if err == nil || !strings.Contains(err.Error(), "already has CNAME tun-9.cfargotunnel.com") || !strings.Contains(err.Error(), "-replace-dns") {
		t.Fatalf("conflict under -y: %v", err)
	}
	if len(f.cf.records) != 1 || f.h.exists(defaultConfigPath) {
		t.Fatal("changed things before stopping")
	}
	if _, err := f.setup(setupOptions{yes: true, access: "direct", replaceDNS: true}, "", "cf-secret"); err != nil {
		t.Fatal(err)
	}
	if len(f.cf.records) != 1 || f.cf.records[0]["type"] != "A" {
		t.Fatalf("records %v", f.cf.records)
	}
}

func TestSetupTunnelNeedsPermission(t *testing.T) {
	f := newFakeServer(t)
	f.cf.noTunnel = true
	_, err := f.setup(setupOptions{yes: true, access: "tunnel"}, "", "cf-secret")
	if err == nil || !strings.Contains(err.Error(), "Account · Cloudflare Tunnel · Edit") {
		t.Fatalf("%v", err)
	}
	if len(f.cf.records) != 0 || len(f.cf.tunnels) != 0 {
		t.Fatal("made things without the permission")
	}
}

func TestSetupTunnelNeedsSystemd248(t *testing.T) {
	f := newFakeServer(t)
	f.systemd = "247"
	_, err := f.setup(setupOptions{yes: true, access: "tunnel"}, "", "cf-secret")
	if err == nil || !strings.Contains(err.Error(), "needs systemd 248 or newer") || !strings.Contains(err.Error(), "this is systemd 247") {
		t.Fatalf("%v", err)
	}
	if len(f.cf.records) != 0 || len(f.cf.tunnels) != 0 || f.h.exists(defaultConfigPath) {
		t.Fatal("made things on a systemd too old for the tunnel")
	}
	// Direct does not mind.
	if _, err := f.setup(setupOptions{yes: true, access: "direct"}, "", "cf-secret"); err != nil {
		t.Fatal(err)
	}
	if len(f.commands("systemctl --version")) != 0 {
		t.Error("checked systemd for direct")
	}
}

func TestSetupIPFallsBackToSelfSigned(t *testing.T) {
	f := newFakeServer(t)
	f.selfSigned = true
	f.busy[":80"], f.busy[":443"] = true, true
	out, err := f.setup(setupOptions{yes: true, access: "ip"}, "", "")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if len(f.ipCert) != 0 {
		t.Error("asked for a certificate with no port for it")
	}
	cfg := f.config()
	if cfg.TLS.Mode != "self" || cfg.URL != "https://203.0.113.7:8443" || !slices.Equal(cfg.TLS.Domains, []string{"203.0.113.7"}) {
		t.Errorf("config %+v", cfg.TLS)
	}
	if !strings.Contains(out, "ports 80 and 443 are both taken") || !strings.Contains(out, "on iPhone, updating the app from inside the app may not work") {
		t.Errorf("output:\n%s", out)
	}
	// Checked by the pin of the certificate the hub made, not one setup made.
	if len(f.health) == 0 || f.health[0].Pin != f.selfPin() || f.health[0].Dial != "127.0.0.1:8443" {
		t.Errorf("health %+v", f.health)
	}
	if f.h.exists(dropinPath) {
		t.Error("drop-in")
	}
}

func TestSetupIPCertFails(t *testing.T) {
	f := newFakeServer(t)
	f.selfSigned = true
	f.busy[":80"] = true
	f.ipCertErr = errors.New("timeout during connect (likely firewall problem)")
	out, err := f.setup(setupOptions{yes: true, access: "ip", acmeCA: "https://acme.example.com/dir"}, "", "")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if len(f.ipCert) != 1 || f.ipCert[0].Challenge != "tls-alpn-01" || f.ipCert[0].IP != "203.0.113.7" ||
		f.ipCert[0].Dir != filepath.Join(f.root, defaultData, "acme") || f.ipCert[0].CA != "https://acme.example.com/dir" {
		t.Errorf("asked %+v", f.ipCert)
	}
	if f.owner(defaultData+"/acme") != "990:990" {
		t.Error("acme directory not given to firelink")
	}
	if f.config().TLS.Mode != "self" || !strings.Contains(out, "(no certificate over port 443: timeout during connect") {
		t.Errorf("output:\n%s", out)
	}
}

func TestSetupLAN(t *testing.T) {
	f := newFakeServer(t)
	f.selfSigned = true
	// name, no domain, local network only, address, port 443.
	out, err := f.setup(setupOptions{}, "work\nn\ny\n\n443\n", "")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.Contains(out, "Address computers and phones reach this server at [10.0.0.5]: ") {
		t.Errorf("output:\n%s", out)
	}
	cfg := f.config()
	if cfg.Name != "work" || cfg.URL != "https://10.0.0.5" || cfg.Listen != ":443" || cfg.TLS.Mode != "self" {
		t.Errorf("config %+v", cfg)
	}
	// Port 443 needs the capability.
	if !strings.Contains(f.read(dropinPath), "AmbientCapabilities=CAP_NET_BIND_SERVICE") {
		t.Error("no drop-in")
	}
	if len(f.health) != 1 || f.health[0].URL != "https://10.0.0.5" || f.health[0].Dial != "127.0.0.1:443" {
		t.Errorf("health %+v", f.health)
	}

	// Set up anew on port 8443: the drop-in goes.
	out, err = f.setup(setupOptions{yes: true, reconfigure: true, access: "lan", port: 8443}, "", "")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if f.h.exists(dropinPath) || f.config().Name != "work" || f.config().Listen != ":8443" {
		t.Errorf("anew: drop-in %v, %+v", f.h.exists(dropinPath), f.config())
	}
	if !strings.Contains(f.read(defaultConfigPath+".old"), `listen = ":443"`) {
		t.Error("no config.toml.old")
	}
}

func TestSetupReleaseFails(t *testing.T) {
	f := newFakeServer(t)
	f.selfSigned = true
	run := f.h.run
	f.h.run = func(ctx context.Context, c command) (string, error) {
		if c.args[0] == binPath && c.args[1] == "release" {
			return "", errors.New("SHA256SUMS.sig is missing")
		}
		return run(ctx, c)
	}
	out, err := f.setup(setupOptions{yes: true, access: "lan", dist: f.makeDist()}, "", "")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.Contains(out, "Publishing the bonfire builds failed: SHA256SUMS.sig is missing") || len(f.commands("(as firelink) "+binPath+" kindle")) != 1 {
		t.Errorf("output:\n%s", out)
	}
}

func TestSetupHubDoesNotStart(t *testing.T) {
	f := newFakeServer(t)
	f.h.health = func(context.Context, healthCheck) error { return errors.New("connection refused") }
	out, err := f.setup(setupOptions{yes: true, access: "lan"}, "", "")
	if err == nil || !strings.Contains(err.Error(), "did not come up") || !strings.Contains(out, "firelink: oops") {
		t.Fatalf("%v\n%s", err, out)
	}
	if len(f.commands("(as firelink) "+binPath+" kindle")) != 0 {
		t.Error("paired a hub that is not up")
	}
}

func TestSetupPreflight(t *testing.T) {
	f := newFakeServer(t)
	f.h.euid = 1000
	if _, err := f.setup(setupOptions{yes: true}, "", ""); err == nil || !strings.Contains(err.Error(), "as root") {
		t.Fatalf("not root: %v", err)
	}
	f.h.euid, f.h.goos = 0, "darwin"
	if _, err := f.setup(setupOptions{yes: true}, "", ""); err == nil || !strings.Contains(err.Error(), "Linux") {
		t.Fatalf("not linux: %v", err)
	}
	f.h.goos = "linux"
	os.RemoveAll(filepath.Join(f.root, "run/systemd"))
	if _, err := f.setup(setupOptions{yes: true}, "", ""); err == nil || !strings.Contains(err.Error(), "systemd") {
		t.Fatalf("no systemd: %v", err)
	}
	if len(f.cmds) != 0 {
		t.Errorf("ran %q", f.cmds)
	}
}

func TestSetupNoTerminal(t *testing.T) {
	f := newFakeServer(t)
	var out strings.Builder
	w := &wizard{h: f.h, o: &setupOptions{device: "phone"}, ask: &asker{out: &out}, out: &out, cfgPath: defaultConfigPath}
	if err := w.run(context.Background()); !errors.Is(err, errNoTerminal) {
		t.Fatalf("%v", err)
	}
}

func TestAsker(t *testing.T) {
	var out strings.Builder
	a := &asker{in: bufio.NewReader(strings.NewReader("\nmaybe\nyes\nx\n9\n2\n")), out: &out}
	if s, _ := a.text("Name", "home", "-name"); s != "home" {
		t.Errorf("default %q", s)
	}
	if ok, _ := a.confirm("Sure?", false); !ok {
		t.Error("yes after a bad answer")
	}
	if i, _ := a.choose("Which?", []string{"a", "b"}, 0); i != 1 {
		t.Errorf("choose %d", i)
	}
	if _, err := a.text("More", "", "-more"); err == nil {
		t.Error("read past the end")
	}
	y := &asker{out: io.Discard, yes: true}
	if _, err := y.text("Zone", "", "-zone"); err == nil || !strings.Contains(err.Error(), "-zone") {
		t.Errorf("-y with no default: %v", err)
	}
	if _, err := y.password("Token", "-token-file"); err == nil {
		t.Error("-y asked for a secret")
	}
}

func TestCheckHealth(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/health" || r.Host != "hub.example.com:8443" {
			t.Errorf("%s %s", r.Host, r.URL)
		}
		w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()
	addr := srv.Listener.Addr().String()
	pin := certpin.Of(srv.Certificate().Raw)
	ctx := context.Background()
	if err := checkHealth(ctx, healthCheck{URL: "https://hub.example.com:8443", Dial: addr, Pin: pin}); err != nil {
		t.Fatal(err)
	}
	if err := checkHealth(ctx, healthCheck{URL: "https://hub.example.com:8443", Dial: addr, Pin: "sha256:" + strings.Repeat("0", 64)}); err == nil {
		t.Fatal("another pin passed")
	}
	if err := checkHealth(ctx, healthCheck{URL: "https://hub.example.com:8443", Dial: addr}); err == nil {
		t.Fatal("an untrusted certificate passed")
	}
}

func TestVersionAtLeast(t *testing.T) {
	for _, c := range []struct {
		v    string
		want bool
	}{{"2025.4.0", true}, {"2025.10.1", true}, {"2026.1.0", true}, {"2025.3.9", false}, {"2024.12.2", false}} {
		if versionAtLeast(c.v, minCloudflared) != c.want {
			t.Errorf("%s", c.v)
		}
	}
}

func TestSetupTunnel(t *testing.T) {
	f := newFakeServer(t)
	os.MkdirAll(filepath.Join(f.root, "etc"), 0o755)
	os.MkdirAll(filepath.Join(f.root, "usr/bin"), 0o755)
	os.WriteFile(filepath.Join(f.root, "etc/os-release"), []byte("PRETTY_NAME=\"Debian GNU/Linux 13\"\nID=debian\n"), 0o644)
	os.WriteFile(filepath.Join(f.root, "usr/bin/apt-get"), nil, 0o755)
	out, err := f.setup(setupOptions{yes: true, access: "tunnel", name: "home"}, "", "cf-secret")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}

	// A tunnel routed to the hub's loopback port, the name a proxied
	// CNAME to it.
	if len(f.cf.tunnels) != 1 || f.cf.tunnels[0]["name"] != "firelink-bonfire-example-com" {
		t.Fatalf("tunnels %v", f.cf.tunnels)
	}
	if len(f.cf.ingress) != 2 || f.cf.ingress[0].(map[string]any)["hostname"] != "bonfire.example.com" ||
		f.cf.ingress[0].(map[string]any)["service"] != "http://127.0.0.1:8443" || f.cf.ingress[1].(map[string]any)["service"] != "http_status:404" {
		t.Errorf("ingress %v", f.cf.ingress)
	}
	if len(f.cf.records) != 1 || f.cf.records[0]["type"] != "CNAME" || f.cf.records[0]["content"] != "tun-1.cfargotunnel.com" || f.cf.records[0]["proxied"] != true {
		t.Errorf("records %v", f.cf.records)
	}

	// cloudflared from the apt repository, run with the token in a file
	// only root reads.
	if f.read("/usr/share/keyrings/cloudflare-main.gpg") != "apt key" ||
		!strings.Contains(f.read("/etc/apt/sources.list.d/cloudflared.list"), "https://pkg.cloudflare.com/cloudflared any main") {
		t.Error("apt repository")
	}
	if got := f.commands("apt-get"); !slices.Equal(got, []string{"apt-get update"}) || len(f.commands("env DEBIAN_FRONTEND=noninteractive apt-get install -y cloudflared")) != 1 {
		t.Errorf("apt %q", f.cmds)
	}
	if f.read(tunTokenPath) != "tunnel-secret-1\n" || f.mode(tunTokenPath) != 0o600 || f.owner(tunTokenPath) != "0:0" {
		t.Errorf("tunnel token %o %s", f.mode(tunTokenPath), f.owner(tunTokenPath))
	}
	unit := f.read(tunUnitPath)
	if !strings.Contains(unit, "ExecStart=/usr/bin/cloudflared --no-autoupdate tunnel run --token-file %d/tunnel-token") ||
		!strings.Contains(unit, "LoadCredential=tunnel-token:"+tunTokenPath) || strings.Contains(unit, "tunnel-secret") {
		t.Errorf("unit:\n%s", unit)
	}
	if len(f.commands("systemctl restart firelink-tunnel")) != 1 {
		t.Error("tunnel not started")
	}
	// The API token is not kept.
	if f.h.exists(cfTokenPath) || strings.Contains(out, "cf-secret") {
		t.Error("kept the API token")
	}

	cfg := f.config()
	if cfg.TLS.Mode != "proxy" || cfg.Listen != "127.0.0.1:8443" || cfg.URL != "https://bonfire.example.com" {
		t.Errorf("config %+v", cfg)
	}
	if f.health[0].URL != "http://127.0.0.1:8443" || f.health[0].Dial != "" || f.health[1].URL != "https://bonfire.example.com" {
		t.Errorf("health %+v", f.health)
	}

	// Again, set up anew: the same tunnel, cloudflared as it is.
	out, err = f.setup(setupOptions{yes: true, reconfigure: true, access: "tunnel"}, "", "cf-secret")
	if err != nil {
		t.Fatalf("again: %v\n%s", err, out)
	}
	if len(f.cf.tunnels) != 1 || len(f.cf.records) != 1 || len(f.commands("apt-get")) != 0 || f.read(tunTokenPath) != "tunnel-secret-of-tun-1\n" {
		t.Errorf("again: tunnels %v records %v cmds %q", f.cf.tunnels, f.cf.records, f.cmds)
	}
	if !strings.Contains(out, "Using the tunnel firelink-bonfire-example-com") || !strings.Contains(out, "Using cloudflared 2025.10.1") {
		t.Errorf("again:\n%s", out)
	}

	// Direct now: the CNAME gives way to an A record, the tunnel service
	// goes.
	out, err = f.setup(setupOptions{yes: true, reconfigure: true, access: "direct", replaceDNS: true}, "", "cf-secret")
	if err != nil {
		t.Fatalf("direct: %v\n%s", err, out)
	}
	if len(f.cf.records) != 1 || f.cf.records[0]["type"] != "A" {
		t.Errorf("records %v", f.cf.records)
	}
	if f.h.exists(tunUnitPath) || f.h.exists(tunTokenPath) || len(f.commands("systemctl disable --now firelink-tunnel")) != 1 {
		t.Error("tunnel service left")
	}
	if cfg := f.config(); cfg.TLS.Mode != "acme" || cfg.Listen != ":8443" || cfg.URL != "https://bonfire.example.com:8443" {
		t.Errorf("config %+v", cfg)
	}
}

func TestSetupTunnelDownloadsCloudflared(t *testing.T) {
	f := newFakeServer(t)
	out, err := f.setup(setupOptions{yes: true, access: "tunnel"}, "", "cf-secret")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if f.read("/usr/local/bin/cloudflared") != "cloudflared program" || f.mode("/usr/local/bin/cloudflared") != 0o755 {
		t.Error("cloudflared not installed")
	}
	if !strings.Contains(f.read(tunUnitPath), "ExecStart=/usr/local/bin/cloudflared ") {
		t.Error("unit")
	}
}

func TestSetupIPCert(t *testing.T) {
	f := newFakeServer(t)
	f.active = true // a hub there already: stopped to free the ports
	out, err := f.setup(setupOptions{yes: true, access: "ip", email: "me@example.com"}, "", "")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if len(f.commands("systemctl stop firelink")) != 1 {
		t.Error("hub not stopped before trying the ports")
	}
	if len(f.ipCert) != 1 || f.ipCert[0].Challenge != "http-01" || f.ipCert[0].Email != "me@example.com" {
		t.Errorf("asked %+v", f.ipCert)
	}
	if f.owner(defaultData+"/acme/203.0.113.7.crt") != "990:990" {
		t.Error("certificate not given to firelink")
	}
	cfg := f.config()
	if cfg.TLS.Mode != "acme" || cfg.URL != "https://203.0.113.7:8443" || !slices.Equal(cfg.TLS.Domains, []string{"203.0.113.7"}) {
		t.Errorf("config %+v", cfg)
	}
	text := f.read(defaultConfigPath)
	for _, s := range []string{`challenge = "http-01"`, `profile = "shortlived"`, `email = "me@example.com"`} {
		if !strings.Contains(text, s) {
			t.Errorf("no %s in\n%s", s, text)
		}
	}
	if !strings.Contains(f.read(dropinPath), "CAP_NET_BIND_SERVICE") {
		t.Error("no drop-in: renewals need port 80")
	}
	if !strings.Contains(out, "Open TCP 8443 and 80") {
		t.Errorf("output:\n%s", out)
	}
}
