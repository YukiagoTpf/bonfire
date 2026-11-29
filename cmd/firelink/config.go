package main

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/YukiagoTpf/bonfire/internal/certpin"
	"github.com/YukiagoTpf/bonfire/internal/hub"
	"github.com/YukiagoTpf/bonfire/internal/pairing"
	"github.com/YukiagoTpf/bonfire/internal/pluginstore"
)

// defaultConfigPath is where a packaged hub keeps its configuration
// (docs/architecture.md §14.1).
const defaultConfigPath = "/etc/firelink/config.toml"

// Config is firelink's config.toml.
type Config struct {
	// Name is shown in apps to tell hubs apart.
	Name string `toml:"name"`
	// Listen is the address to serve on, e.g. ":8443"; 127.0.0.1:8443 by
	// default with tls.mode = "proxy".
	Listen string `toml:"listen"`
	// URL is how machines and devices reach the hub, e.g.
	// "https://hub.example.com:8443". Used in pairing commands.
	URL     string `toml:"url"`
	DataDir string `toml:"data_dir"`
	// FilesMaxMB is the room for files on their way between phones and
	// machines; 0 means 2048.
	FilesMaxMB int            `toml:"files_max_mb"`
	TLS        TLSConfig      `toml:"tls"`
	Push       PushConfig     `toml:"push"`
	Releases   ReleasesConfig `toml:"releases"`
	// Newer firelink releases: the hub only says so (update.go).
	Update UpdateConfig `toml:"update"`
	// Remote hubs this hub relays to (docs/spaces.md), or (deprecated)
	// whose machines it merges (docs/architecture.md §11.2).
	Links         []LinkConfig         `toml:"links"`
	Web           WebConfig            `toml:"web"`
	PluginSources []pluginstore.Source `toml:"plugin_sources"`
	path          string
}

// WebConfig is the web client the hub serves to browsers
// (docs/deploy.md §1.6).
type WebConfig struct {
	// Dir is apps/web's build (its dist/); relative to the config file.
	// Empty serves nothing at the hub's root.
	Dir string `toml:"dir"`
	// AllowedOrigins lists exact https origins (plus http://localhost and
	// http://127.0.0.1 on any port for development; no wildcards) permitted
	// cross-origin access to this hub as an extra space (docs/spaces.md §2.3,
	// docs/protocol.md §3.7). Empty disables cross-origin access.
	AllowedOrigins []string `toml:"allowed_origins"`
}

// LinkConfig is a remote hub to chain ([[links]]). Its token comes from
// `firelink link add`, which keeps it in a file of its own: tokens are
// never written into the config or printed.
type LinkConfig struct {
	// Name is how commands name the link.
	Name string `toml:"name"`
	// URL is the remote hub's address, e.g. "https://hub.example.com:8443";
	// not used through tailcat.
	URL string `toml:"url"`
	// Pin is the remote hub's certificate pin when it is self-signed.
	Pin string `toml:"pin"`
	// TokenFile holds the hublink token; <data_dir>/links/<name>.token by
	// default.
	TokenFile string `toml:"token_file"`
	// Transport is "direct" (the default) or "tailcat": through a tailcat
	// tunnel to a hub in a private network.
	Transport string `toml:"transport"`
	// tailcat: the file with the remote side's tailcat address (a secret),
	// the port tailcat serves there (8443 by default), and the program
	// ("tailcat" in PATH by default).
	TailcatAddressFile string `toml:"tailcat_address_file"`
	TailcatPort        int    `toml:"tailcat_port"`
	TailcatBin         string `toml:"tailcat_bin"`
	// Relay: this hub offers CONNECT to the remote hub (docs/spaces.md).
	Relay bool `toml:"relay"`
}

// hub is the link as the hub runs it.
func (l LinkConfig) hub() hub.LinkConfig {
	c := hub.LinkConfig{Name: l.Name, URL: l.URL, Pin: l.Pin, TokenFile: l.TokenFile, Relay: l.Relay}
	if l.Transport == "tailcat" {
		c.Tailcat = &hub.TailcatConfig{Bin: l.TailcatBin, AddressFile: l.TailcatAddressFile, Port: l.TailcatPort}
	}
	return c
}

// link finds a [[links]] entry by name.
func (c *Config) link(name string) (LinkConfig, error) {
	for _, l := range c.Links {
		if l.Name == name {
			return l, nil
		}
	}
	return LinkConfig{}, fmt.Errorf("no [[links]] named %q in the config", name)
}

var linkName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// checkLinks fills in the links' defaults and checks them.
func (c *Config) checkLinks() error {
	seen := map[string]bool{}
	for i := range c.Links {
		l := &c.Links[i]
		if !linkName.MatchString(l.Name) {
			return fmt.Errorf("links: %q is not a name (letters, digits, '.', '_', '-')", l.Name)
		}
		if seen[l.Name] {
			return fmt.Errorf("links: %q twice", l.Name)
		}
		seen[l.Name] = true
		if l.TokenFile == "" {
			l.TokenFile = filepath.Join(c.DataDir, "links", l.Name+".token")
		}
		if l.Pin != "" && !certpin.Valid(l.Pin) {
			return fmt.Errorf("links %s: pin is not like sha256:<64 hex digits>", l.Name)
		}
		switch l.Transport {
		case "", "direct":
			l.Transport = "direct"
			if _, err := pairing.NormalizeURL(l.URL); err != nil {
				return fmt.Errorf("links %s: %w", l.Name, err)
			}
		case "tailcat":
			if l.TailcatAddressFile == "" {
				return fmt.Errorf("links %s: tailcat needs tailcat_address_file", l.Name)
			}
			if l.TailcatPort == 0 {
				l.TailcatPort = 8443
			}
		default:
			return fmt.Errorf("links %s: unknown transport %q", l.Name, l.Transport)
		}
	}
	return nil
}

// ReleasesConfig is about the builds the hub hands out
// (docs/architecture.md §14).
type ReleasesConfig struct {
	// BonfireUploads lets owner devices publish bonfire builds over the
	// network (bonfire release dist). Off, only `firelink release` on the
	// hub's machine does: machines run these builds without asking.
	BonfireUploads bool `toml:"bonfire_uploads"`
}

// PushConfig holds push credentials; pushes are off without them
// (docs/architecture.md §9.2).
type PushConfig struct {
	// Firebase service account key (JSON) for Android pushes.
	FCMServiceAccountFile string `toml:"fcm_service_account_file"`
	// Apple push key (AuthKey_<key id>.p8) for iPhone and iPad, with its
	// key id and the team id of the developer account.
	APNsKeyFile string `toml:"apns_key_file"`
	APNsKeyID   string `toml:"apns_key_id"`
	APNsTeamID  string `toml:"apns_team_id"`
}

// TLSConfig picks where the certificate comes from.
type TLSConfig struct {
	// Mode is "acme" (Let's Encrypt), "files", "self" (a self-signed
	// certificate that clients trust by its pin, for a hub in a private
	// network), "proxy" (plain HTTP behind a proxy on this machine that
	// does TLS, like a Cloudflare Tunnel) or "off" (local development
	// only). See docs/deploy.md §1.5.
	Mode     string `toml:"mode"`
	CertFile string `toml:"cert_file"`
	KeyFile  string `toml:"key_file"`
	// ACME settings. Domains default to the host of URL; for "self", the
	// names and addresses the certificate covers.
	Domains []string `toml:"domains"`
	Email   string   `toml:"email"`
	CA      string   `toml:"ca"`
	// Challenge is "dns-01" (over Cloudflare, the default for names),
	// "http-01" (port 80, the default for IP addresses) or "tls-alpn-01"
	// (port 443). Profile is the certificate profile: the CA's default for
	// names, "shortlived" for IP addresses.
	Challenge string `toml:"challenge"`
	Profile   string `toml:"profile"`
	// Where http-01 and tls-alpn-01 listen while issuing: ":80", ":443".
	HTTPAddr    string `toml:"http_addr"`
	TLSALPNAddr string `toml:"tls_alpn_addr"`
	// The Cloudflare token for dns-01.
	CloudflareTokenFile string `toml:"cloudflare_token_file"`
	// ClientIPHeader is where the proxy puts the client's address
	// ("proxy" only, read from loopback connections only);
	// CF-Connecting-IP by default.
	ClientIPHeader string `toml:"client_ip_header"`
}

func loadConfig(path string) (*Config, error) {
	cfg := &Config{Listen: ":8443", DataDir: "/var/lib/firelink", Update: UpdateConfig{Check: true}, path: path}
	md, err := toml.DecodeFile(path, cfg)
	if err != nil {
		return nil, err
	}
	if extra := md.Undecoded(); len(extra) > 0 {
		return nil, fmt.Errorf("%s: unknown keys %v", path, extra)
	}
	if !filepath.IsAbs(cfg.DataDir) {
		cfg.DataDir = filepath.Join(filepath.Dir(path), cfg.DataDir)
	}
	if cfg.Web.Dir != "" && !filepath.IsAbs(cfg.Web.Dir) {
		cfg.Web.Dir = filepath.Join(filepath.Dir(path), cfg.Web.Dir)
	}
	if cfg.TLS.Mode == "" {
		cfg.TLS.Mode = "acme"
	}
	if cfg.TLS.Mode == "proxy" && !md.IsDefined("listen") {
		cfg.Listen = defaultProxyListen
	}
	if cfg.TLS.Mode != "proxy" && cfg.TLS.ClientIPHeader != "" {
		return nil, errors.New(`tls: client_ip_header is for mode = "proxy" only`)
	}
	switch cfg.TLS.Mode {
	case "acme", "self":
		if len(cfg.TLS.Domains) == 0 {
			u, err := url.Parse(cfg.URL)
			if err != nil || u.Hostname() == "" {
				return nil, fmt.Errorf("tls: %s needs domains or url", cfg.TLS.Mode)
			}
			cfg.TLS.Domains = []string{u.Hostname()}
		}
		if cfg.TLS.Mode == "self" {
			break
		}
		if err := cfg.checkACME(); err != nil {
			return nil, err
		}
	case "files":
		if cfg.TLS.CertFile == "" || cfg.TLS.KeyFile == "" {
			return nil, errors.New("tls: files needs cert_file and key_file")
		}
	case "proxy":
		if err := cfg.checkProxy(); err != nil {
			return nil, err
		}
	case "off":
	default:
		return nil, fmt.Errorf("tls: unknown mode %q", cfg.TLS.Mode)
	}
	if err := hub.ValidateAllowedOrigins(cfg.Web.AllowedOrigins); err != nil {
		return nil, fmt.Errorf("web.allowed_origins: %w", err)
	}
	if err := cfg.checkLinks(); err != nil {
		return nil, err
	}
	return cfg, nil
}

// readSecret reads a one-line secret file.
func readSecret(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	s := strings.TrimSpace(string(b))
	if s == "" {
		return "", fmt.Errorf("%s is empty", path)
	}
	return s, nil
}
