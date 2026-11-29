package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeConfig(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

const baseConfig = `
url = "https://hub.example.com:8443"
data_dir = "/var/lib/firelink"
[tls]
mode = "self"
`

func TestConfigLinks(t *testing.T) {
	cfg, err := loadConfig(writeConfig(t, baseConfig+`
[[links]]
name = "work"
url = "https://10.0.0.5:8443"
pin = "sha256:`+strings.Repeat("ab", 32)+`"

[[links]]
name = "lab"
transport = "tailcat"
tailcat_address_file = "/etc/firelink/lab.tailcat"
`))
	if err != nil {
		t.Fatal(err)
	}
	work, lab := cfg.Links[0], cfg.Links[1]
	if work.Transport != "direct" || work.TokenFile != "/var/lib/firelink/links/work.token" || work.hub().Tailcat != nil {
		t.Fatalf("work %+v", work)
	}
	if tc := lab.hub().Tailcat; tc == nil || tc.Port != 8443 || tc.AddressFile != "/etc/firelink/lab.tailcat" {
		t.Fatalf("lab %+v", lab)
	}

	cfg, err = loadConfig(writeConfig(t, baseConfig+`
[[links]]
name = "co"
url = "https://co.example.com:8443"
relay = true
`))
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Links[0].Relay || !cfg.Links[0].hub().Relay {
		t.Fatalf("relay %+v", cfg.Links[0])
	}
	if _, err := cfg.link("nope"); err == nil {
		t.Fatal("unknown link")
	}

	for _, bad := range []string{
		`[[links]]` + "\n" + `name = "a/b"` + "\n" + `url = "https://x.example.com"`,
		`[[links]]` + "\n" + `name = "a"` + "\n" + `url = "x.example.com"`,
		`[[links]]` + "\n" + `name = "a"` + "\n" + `url = "https://x.example.com"` + "\n" + `pin = "abc"`,
		`[[links]]` + "\n" + `name = "a"` + "\n" + `transport = "tailcat"`,
		`[[links]]` + "\n" + `name = "a"` + "\n" + `transport = "carrier pigeon"`,
		`[[links]]` + "\n" + `name = "a"` + "\n" + `url = "https://x.example.com"` + "\n" + `[[links]]` + "\n" + `name = "a"` + "\n" + `url = "https://y.example.com"`,
	} {
		if _, err := loadConfig(writeConfig(t, baseConfig+bad)); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestConfigWeb(t *testing.T) {
	path := writeConfig(t, baseConfig+"[web]\ndir = \"web/dist\"\nallowed_origins = [\"https://hub.example.com:8443\", \"https://app.example.com\", \"http://localhost:5173\", \"http://127.0.0.1:8080\"]\n")
	cfg, err := loadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(filepath.Dir(path), "web", "dist"); cfg.Web.Dir != want {
		t.Fatalf("web dir %q, want %q", cfg.Web.Dir, want)
	}
	if len(cfg.Web.AllowedOrigins) != 4 || cfg.Web.AllowedOrigins[0] != "https://hub.example.com:8443" {
		t.Fatalf("web allowed_origins %v", cfg.Web.AllowedOrigins)
	}
	cfg, err = loadConfig(writeConfig(t, baseConfig))
	if err != nil || cfg.Web.Dir != "" || len(cfg.Web.AllowedOrigins) != 0 {
		t.Fatalf("default web %+v %v", cfg.Web, err)
	}
	for _, bad := range []string{
		`[web]` + "\n" + `allowed_origins = ["*"]`,
		`[web]` + "\n" + `allowed_origins = ["https://*.example.com"]`,
		`[web]` + "\n" + `allowed_origins = ["https://hub.example.com/path"]`,
		`[web]` + "\n" + `allowed_origins = ["http://hub.example.com:8443"]`,
		`[web]` + "\n" + `allowed_origins = ["http://192.168.1.10:8443"]`,
		`[web]` + "\n" + `allowed_origins = ["hub.example.com"]`,
		`[web]` + "\n" + `allowed_origins = ["null"]`,
	} {
		if _, err := loadConfig(writeConfig(t, baseConfig+bad)); err == nil {
			t.Errorf("accepted bad web.allowed_origins %q", bad)
		}
	}
}

func TestExampleConfigLoads(t *testing.T) {
	if _, err := loadConfig("../../deploy/firelink/config.example.toml"); err != nil {
		t.Fatal(err)
	}
}

func TestConfigProxy(t *testing.T) {
	cfg, err := loadConfig(writeConfig(t, `
url = "https://hub.example.com"
[tls]
mode = "proxy"
`))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Listen != "127.0.0.1:8443" || cfg.TLS.ClientIPHeader != "CF-Connecting-IP" || !loopbackOnly(cfg.Listen) {
		t.Fatalf("defaults: listen %q header %q", cfg.Listen, cfg.TLS.ClientIPHeader)
	}
	// Written out, both stay; a listen address beyond loopback is allowed
	// (with a warning at start).
	cfg, err = loadConfig(writeConfig(t, `
listen = "0.0.0.0:9000"
url = "https://hub.example.com"
[tls]
mode = "proxy"
client_ip_header = "X-Real-IP"
`))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Listen != "0.0.0.0:9000" || cfg.TLS.ClientIPHeader != "X-Real-IP" || loopbackOnly(cfg.Listen) {
		t.Fatalf("set: listen %q header %q", cfg.Listen, cfg.TLS.ClientIPHeader)
	}
	// Other modes keep their default listen address.
	if cfg, err := loadConfig(writeConfig(t, baseConfig)); err != nil || cfg.Listen != ":8443" {
		t.Fatalf("self: %v %q", err, cfg.Listen)
	}

	for _, bad := range []string{
		"url = \"http://hub.example.com\"\n[tls]\nmode = \"proxy\"",
		"[tls]\nmode = \"proxy\"\nclient_ip_header = \"CF Connecting IP\"",
		// The header means nothing without a proxy in front.
		"url = \"https://hub.example.com:8443\"\n[tls]\nmode = \"self\"\nclient_ip_header = \"CF-Connecting-IP\"",
	} {
		if _, err := loadConfig(writeConfig(t, bad)); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestConfigACMEChallenges(t *testing.T) {
	load := func(body string) (*Config, error) {
		return loadConfig(writeConfig(t, body))
	}
	// An IP address in url: http-01, shortlived, no Cloudflare token.
	cfg, err := load("url = \"https://203.0.113.7:8443\"\n[tls]\nmode = \"acme\"")
	if err != nil {
		t.Fatal(err)
	}
	if tc := cfg.TLS; len(tc.Domains) != 1 || tc.Domains[0] != "203.0.113.7" || tc.Challenge != "http-01" || tc.Profile != "shortlived" {
		t.Fatalf("ip: %+v", tc)
	}
	cfg, err = load("url = \"https://203.0.113.7:8443\"\n[tls]\nchallenge = \"tls-alpn-01\"\ntls_alpn_addr = \"203.0.113.7:443\"")
	if err != nil || cfg.TLS.Challenge != "tls-alpn-01" {
		t.Fatalf("tls-alpn-01: %v %+v", err, cfg)
	}
	if a, err := acmeCerts(cfg, nil); err != nil || a.ListenAddr() != "203.0.113.7:443" || a.CloudflareToken != "" {
		t.Fatalf("issuer: %v %+v", err, a)
	}
	// A name: dns-01 over Cloudflare, the CA's default profile.
	cfg, err = load("url = \"https://hub.example.com:8443\"\n[tls]\ncloudflare_token_file = \"/etc/firelink/cloudflare-token\"")
	if err != nil || cfg.TLS.Challenge != "dns-01" || cfg.TLS.Profile != "" {
		t.Fatalf("name: %v %+v", err, cfg.TLS)
	}

	for _, c := range []struct{ body, says string }{
		{"url = \"https://hub.example.com:8443\"\n[tls]\nmode = \"acme\"", "cloudflare_token_file"},
		{"url = \"https://203.0.113.7:8443\"\n[tls]\nchallenge = \"dns-01\"\ncloudflare_token_file = \"/etc/firelink/cloudflare-token\"", "can't prove an IP address"},
		{"url = \"https://hub.example.com:8443\"\n[tls]\ndomains = [\"*.example.com\"]\nchallenge = \"http-01\"", "wildcard"},
		{"url = \"https://203.0.113.7:8443\"\n[tls]\nchallenge = \"smoke-signal\"", "unknown challenge"},
		{"url = \"https://203.0.113.7:8443\"\n[tls]\nprofile = \"classic\"", "shortlived"},
		// The challenge needs its port while the hub keeps serving.
		{"listen = \":443\"\nurl = \"https://203.0.113.7\"\n[tls]\nchallenge = \"tls-alpn-01\"", `use challenge = "http-01"`},
		{"listen = \"0.0.0.0:80\"\nurl = \"http://203.0.113.7\"\n[tls]\nmode = \"acme\"", "the hub listens there"},
		{"listen = \":8443\"\nurl = \"https://203.0.113.7:8443\"\n[tls]\nhttp_addr = \":8443\"", "the hub listens there"},
	} {
		_, err := load(c.body)
		if err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%q: %v, want %q", c.body, err, c.says)
		}
	}
	// Different addresses on the same port don't clash.
	if _, err := load("listen = \"127.0.0.1:443\"\nurl = \"https://203.0.113.7\"\n[tls]\nchallenge = \"tls-alpn-01\"\ntls_alpn_addr = \"203.0.113.7:443\""); err != nil {
		t.Fatal(err)
	}
}
