package main

import (
	"bytes"
	"fmt"
	"regexp"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/YukiagoTpf/bonfire/internal/certs"
)

// hubSettings are what `firelink setup` decides for config.toml: how the
// hub is reached and where its certificate comes from. The rest of the
// file is left as it is.
type hubSettings struct {
	Name   string
	Listen string
	URL    string
	TLS    tlsSettings
}

// tlsSettings is the [tls] table setup writes.
type tlsSettings struct {
	// Mode is "acme", "self" or "proxy".
	Mode string
	// Domains is set for an IP address certificate only; otherwise the
	// host in url.
	Domains             []string
	Challenge           string
	Profile             string
	CloudflareTokenFile string
	CA                  string
	Email               string
}

// block is the [tls] table, with comments in the style of
// config.example.toml.
func (t tlsSettings) block() string {
	var b strings.Builder
	b.WriteString("[tls]\n")
	switch {
	case t.Mode == "proxy":
		b.WriteString(`# Set by firelink setup: Cloudflare Tunnel (firelink-tunnel.service) does
# TLS in front of the hub, which speaks plain HTTP on the loopback address
# in listen. url is the address outside.
`)
	case t.Mode == "self":
		b.WriteString(`# Set by firelink setup: a self-signed certificate made on first start.
# Pairing commands carry its pin. Keep data_dir/tls: a new certificate
# means pairing every machine and phone again.
`)
	case t.Challenge == "" || t.Challenge == certs.DNS01:
		b.WriteString(`# Set by firelink setup: a Let's Encrypt certificate over Cloudflare
# DNS-01 (no web port needed), renewed by the hub.
`)
	default:
		port := "80"
		if t.Challenge == certs.TLSALPN01 {
			port = "443"
		}
		fmt.Fprintf(&b, `# Set by firelink setup: a Let's Encrypt certificate for this server's IP
# address. It lasts about 6 days; the hub renews it over %s, opening port
# %s for a moment each time (allowed by the drop-in in
# /etc/systemd/system/firelink.service.d/).
`, t.Challenge, port)
	}
	b.WriteString("# Other modes: config.example.toml, docs/deploy.md §1.5.\n")
	kv(&b, "mode", t.Mode)
	if len(t.Domains) > 0 {
		kv(&b, "domains", t.Domains)
	}
	if t.Challenge != "" {
		kv(&b, "challenge", t.Challenge)
	}
	if t.Profile != "" {
		kv(&b, "profile", t.Profile)
	}
	if t.CloudflareTokenFile != "" {
		b.WriteString("# A Cloudflare API token with Zone.DNS edit on the domain's zone.\n")
		kv(&b, "cloudflare_token_file", t.CloudflareTokenFile)
	}
	if t.Mode == "acme" {
		if t.Email != "" {
			kv(&b, "email", t.Email)
		} else {
			b.WriteString("# Optional contact address for Let's Encrypt.\n#email = \"you@example.com\"\n")
		}
		if t.CA != "" {
			kv(&b, "ca", t.CA)
		}
	}
	return b.String()
}

// kv writes key = value as TOML.
func kv(b *strings.Builder, key string, v any) {
	var buf bytes.Buffer
	if err := toml.NewEncoder(&buf).Encode(map[string]any{key: v}); err != nil {
		panic(err) // strings and string lists always encode
	}
	b.Write(buf.Bytes())
}

var (
	tomlHeader    = regexp.MustCompile(`^\s*\[\[?\s*([^\]]+?)\s*\]\]?\s*(#.*)?$`)
	tomlTopKey    = regexp.MustCompile(`^\s*(name|listen|url)\s*=`)
	tomlTLSDotted = regexp.MustCompile(`^\s*"?tls"?\s*\.`)
)

// applySettings writes s into a config.toml: the top-level name, listen
// and url, and the whole [tls] table. Everything else, comments included,
// stays: on a fresh hub src is config.example.toml, so the result reads
// like it; on a hub set up before it keeps push, links and the rest.
func applySettings(src []byte, s hubSettings) []byte {
	lines := strings.Split(strings.TrimRight(string(src), "\n"), "\n")
	first := len(lines) // the first table header
	for i, l := range lines {
		if tomlHeader.MatchString(l) {
			first = i
			break
		}
	}
	values := map[string]string{}
	for k, v := range map[string]string{"name": s.Name, "listen": s.Listen, "url": s.URL} {
		var b strings.Builder
		kv(&b, k, v)
		values[k] = strings.TrimSuffix(b.String(), "\n")
	}

	var out []string
	done := map[string]bool{}
	for _, l := range lines[:first] {
		if m := tomlTopKey.FindStringSubmatch(l); m != nil {
			if !done[m[1]] {
				out = append(out, values[m[1]])
				done[m[1]] = true
			}
			continue
		}
		if tomlTLSDotted.MatchString(l) {
			continue
		}
		out = append(out, l)
	}
	var missing []string
	for _, k := range []string{"name", "listen", "url"} {
		if !done[k] {
			missing = append(missing, values[k])
		}
	}
	if len(missing) > 0 {
		// After the keys there are, before the comments and blank lines
		// that lead into the first table.
		at := len(out)
		for at > 0 && (strings.TrimSpace(out[at-1]) == "" || strings.HasPrefix(strings.TrimSpace(out[at-1]), "#")) {
			at--
		}
		if at == 0 {
			at = len(out)
		}
		out = append(out[:at], append(missing, out[at:]...)...)
	}

	tls := strings.Split(strings.TrimRight(s.TLS.block(), "\n"), "\n")
	rest := lines[first:]
	start := -1
	for i, l := range rest {
		if m := tomlHeader.FindStringSubmatch(l); m != nil && !strings.HasPrefix(strings.TrimSpace(l), "[[") && strings.Trim(m[1], `"`) == "tls" {
			start = i
			break
		}
	}
	if start < 0 {
		if len(out) > 0 && strings.TrimSpace(out[len(out)-1]) != "" {
			out = append(out, "")
		}
		out = append(out, tls...)
		if len(rest) > 0 {
			out = append(out, "")
		}
		out = append(out, rest...)
		return []byte(strings.Join(out, "\n") + "\n")
	}
	end := len(rest)
	for i := start + 1; i < len(rest); i++ {
		if tomlHeader.MatchString(rest[i]) {
			end = i
			break
		}
	}
	// Comments right above the next table are about that table.
	keep := end
	for keep > start+1 && strings.HasPrefix(strings.TrimSpace(rest[keep-1]), "#") {
		keep--
	}
	// One blank line between the tables.
	tail := rest[keep:]
	if keep < len(rest) {
		tls = append(tls, "")
		for len(tail) > 0 && strings.TrimSpace(tail[0]) == "" {
			tail = tail[1:]
		}
	}
	out = append(out, rest[:start]...)
	out = append(out, tls...)
	out = append(out, tail...)
	return []byte(strings.Join(out, "\n") + "\n")
}
