package main

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/BurntSushi/toml"
)

// defaultConfigPath is where a packaged hub keeps its configuration
// (docs/architecture.md §14.1).
const defaultConfigPath = "/etc/firelink/config.toml"

// Config is firelink's config.toml.
type Config struct {
	// Name is shown in apps to tell hubs apart.
	Name string `toml:"name"`
	// Listen is the address to serve on, e.g. ":8443".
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
	// Mode is "acme" (DNS-01 over Cloudflare), "files", "self" (a
	// self-signed certificate that clients trust by its pin, for a hub in a
	// private network) or "off" (local development only).
	Mode     string `toml:"mode"`
	CertFile string `toml:"cert_file"`
	KeyFile  string `toml:"key_file"`
	// ACME settings. Domains default to the host of URL; for "self", the
	// names and addresses the certificate covers.
	Domains             []string `toml:"domains"`
	Email               string   `toml:"email"`
	CA                  string   `toml:"ca"`
	CloudflareTokenFile string   `toml:"cloudflare_token_file"`
}

func loadConfig(path string) (*Config, error) {
	cfg := &Config{Listen: ":8443", DataDir: "/var/lib/firelink"}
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
	if cfg.TLS.Mode == "" {
		cfg.TLS.Mode = "acme"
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
		if cfg.TLS.CloudflareTokenFile == "" {
			return nil, errors.New("tls: acme needs cloudflare_token_file")
		}
	case "files":
		if cfg.TLS.CertFile == "" || cfg.TLS.KeyFile == "" {
			return nil, errors.New("tls: files needs cert_file and key_file")
		}
	case "off":
	default:
		return nil, fmt.Errorf("tls: unknown mode %q", cfg.TLS.Mode)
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
