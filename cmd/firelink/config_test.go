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

func TestExampleConfigLoads(t *testing.T) {
	if _, err := loadConfig("../../deploy/firelink/config.example.toml"); err != nil {
		t.Fatal(err)
	}
}
