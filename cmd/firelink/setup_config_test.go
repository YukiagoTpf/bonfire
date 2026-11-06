package main

import (
	"strings"
	"testing"

	"github.com/BurntSushi/toml"

	deploy "github.com/YukiagoTpf/bonfire/deploy/firelink"
)

func decode(t *testing.T, b []byte) *Config {
	t.Helper()
	var c Config
	md, err := toml.Decode(string(b), &c)
	if err != nil {
		t.Fatalf("%v\n%s", err, b)
	}
	if extra := md.Undecoded(); len(extra) > 0 {
		t.Fatalf("unknown keys %v\n%s", extra, b)
	}
	return &c
}

func TestApplySettingsToExample(t *testing.T) {
	s := hubSettings{Name: `my "hub"`, Listen: ":9443", URL: "https://bonfire.example.com:9443",
		TLS: tlsSettings{Mode: "acme", CloudflareTokenFile: cfTokenPath, Email: "me@example.com"}}
	out := applySettings(deploy.ExampleConfig, s)
	c := decode(t, out)
	if c.Name != `my "hub"` || c.Listen != ":9443" || c.URL != s.URL || c.DataDir != "/var/lib/firelink" ||
		c.TLS.Mode != "acme" || c.TLS.CloudflareTokenFile != cfTokenPath || c.TLS.Email != "me@example.com" {
		t.Fatalf("%+v", c)
	}
	text := string(out)
	// The example's comments stay, its [tls] alternatives go.
	for _, want := range []string{"# Shown in apps to tell hubs apart.\nname = ", "[releases]\n# Let owner devices", "\n\n[push]\n", "#[[links]]", "#tailcat_bin"} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q", want)
		}
	}
	for _, gone := range []string{`#mode = "files"`, `#cert_file`, `url = "https://hub.example.com:8443"`, `#client_ip_header`} {
		if strings.Contains(text, gone) {
			t.Errorf("%q still there", gone)
		}
	}
	if !strings.Contains(text, "#email") && strings.Count(text, "email = ") != 1 {
		t.Error("email")
	}
	if strings.Count(text, "\n\n\n") > 0 {
		t.Errorf("blank lines piled up:\n%s", text)
	}
	// Applying again changes nothing.
	if again := applySettings(out, s); string(again) != text {
		t.Errorf("not stable:\n%s", again)
	}
}

func TestApplySettingsKeepsTheRest(t *testing.T) {
	old := `# my hub
name = "old"
listen = ":443"
url = "https://old.example.com"
data_dir = "/srv/firelink"
files_max_mb = 512

[tls]
mode = "files"
cert_file = "/etc/firelink/cert.pem"
key_file = "/etc/firelink/key.pem"
# About releases:
[releases]
bonfire_uploads = true

[push]
fcm_service_account_file = "/etc/firelink/fcm.json"

[[links]]
name = "work"
url = "https://10.0.0.5:8443"
`
	out := applySettings([]byte(old), hubSettings{Name: "new", Listen: ":8443", URL: "https://10.0.0.6:8443", TLS: tlsSettings{Mode: "self"}})
	c := decode(t, out)
	if c.Name != "new" || c.Listen != ":8443" || c.URL != "https://10.0.0.6:8443" || c.DataDir != "/srv/firelink" || c.FilesMaxMB != 512 ||
		c.TLS.Mode != "self" || c.TLS.CertFile != "" || !c.Releases.BonfireUploads || c.Push.FCMServiceAccountFile == "" ||
		len(c.Links) != 1 || c.Links[0].Name != "work" {
		t.Fatalf("%+v", c)
	}
	if !strings.Contains(string(out), "# my hub\n") || !strings.Contains(string(out), "# About releases:\n[releases]") {
		t.Errorf("comments lost:\n%s", out)
	}
}

func TestApplySettingsInsertsWhatIsMissing(t *testing.T) {
	old := "# nothing yet\n\n[push]\n"
	out := applySettings([]byte(old), hubSettings{Name: "x", Listen: "127.0.0.1:8443", URL: "https://bonfire.example.com", TLS: tlsSettings{Mode: "proxy"}})
	text := string(out)
	if !strings.HasPrefix(text, "# nothing yet\n\nname = \"x\"\nlisten = \"127.0.0.1:8443\"\nurl = \"https://bonfire.example.com\"\n\n[tls]\n") ||
		!strings.HasSuffix(text, "mode = \"proxy\"\n\n[push]\n") {
		t.Errorf("got:\n%s", text)
	}
	var c map[string]any
	if _, err := toml.Decode(text, &c); err != nil {
		t.Fatal(err)
	}
	// Dotted tls keys at the top would clash with the table.
	out = applySettings([]byte("tls.mode = \"self\"\nname = \"a\"\n"), hubSettings{Name: "b", Listen: ":1", URL: "https://a.example.com:1", TLS: tlsSettings{Mode: "self"}})
	if _, err := toml.Decode(string(out), &c); err != nil || strings.Contains(string(out), "tls.mode") {
		t.Fatalf("%v\n%s", err, out)
	}
}

func TestTLSBlocks(t *testing.T) {
	ip := tlsSettings{Mode: "acme", Domains: []string{"203.0.113.7"}, Challenge: "tls-alpn-01", Profile: "shortlived"}.block()
	for _, want := range []string{"renews it over tls-alpn-01, opening port\n# 443", `domains = ["203.0.113.7"]`, `challenge = "tls-alpn-01"`, `profile = "shortlived"`} {
		if !strings.Contains(ip, want) {
			t.Errorf("no %q in\n%s", want, ip)
		}
	}
	if b := (tlsSettings{Mode: "proxy"}).block(); strings.Contains(b, "email") || !strings.Contains(b, "Cloudflare Tunnel") {
		t.Errorf("proxy:\n%s", b)
	}
}
