package main

import (
	"cmp"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/YukiagoTpf/bonfire/internal/certs"
)

// Behind a proxy on this machine (tls.mode = "proxy", docs/deploy.md
// §1.5): only the proxy should reach the hub, and Cloudflare puts the
// client's address in CF-Connecting-IP.
const (
	defaultProxyListen    = "127.0.0.1:8443"
	defaultClientIPHeader = "CF-Connecting-IP"
)

// acme is the ACME issuer the [tls] table describes, without its files,
// token and log.
func (t *TLSConfig) acme() *certs.ACME {
	return &certs.ACME{
		Domains: t.Domains, Email: t.Email, CA: t.CA,
		Challenge: t.Challenge, Profile: t.Profile, HTTPAddr: t.HTTPAddr, TLSALPNAddr: t.TLSALPNAddr,
	}
}

// checkACME fills in the challenge and profile, and checks them against
// each other and the address the hub listens on.
func (c *Config) checkACME() error {
	t := &c.TLS
	a := t.acme()
	if err := a.Check(); err != nil {
		return fmt.Errorf("tls: %w", err)
	}
	t.Challenge = cmp.Or(t.Challenge, certs.DefaultChallenge(t.Domains))
	t.Profile = cmp.Or(t.Profile, certs.DefaultProfile(t.Domains))
	if t.Challenge == certs.DNS01 && t.CloudflareTokenFile == "" {
		return errors.New("tls: dns-01 needs cloudflare_token_file")
	}
	// The challenge takes its port for a minute every few days; the hub
	// can't be serving there.
	if addr := a.ListenAddr(); sameSocket(addr, c.Listen) {
		err := fmt.Errorf("tls: %s needs %s to itself while issuing and renewing, and the hub listens there (listen = %q)", t.Challenge, addr, c.Listen)
		if t.Challenge == certs.TLSALPN01 {
			err = fmt.Errorf(`%w; use challenge = "http-01" (port 80)`, err)
		}
		return err
	}
	return nil
}

// checkProxy fills in the client address header and checks url is the
// proxy's.
func (c *Config) checkProxy() error {
	h := cmp.Or(strings.TrimSpace(c.TLS.ClientIPHeader), defaultClientIPHeader)
	if strings.ContainsAny(h, " \t:") {
		return fmt.Errorf("tls: client_ip_header %q is not a header name", h)
	}
	c.TLS.ClientIPHeader = h
	if c.URL != "" {
		if u, err := url.Parse(c.URL); err != nil || u.Scheme != "https" {
			return errors.New(`tls: with mode = "proxy", url is the address the proxy serves, like "https://hub.example.com"`)
		}
	}
	return nil
}

// acmeCerts is the configured ACME issuer, ready to Ensure.
func acmeCerts(cfg *Config, log *slog.Logger) (*certs.ACME, error) {
	a := cfg.TLS.acme()
	a.Dir = filepath.Join(cfg.DataDir, "acme")
	a.Log = log
	if cfg.TLS.Challenge == certs.DNS01 {
		token, err := readSecret(cfg.TLS.CloudflareTokenFile)
		if err != nil {
			return nil, err
		}
		a.CloudflareToken = token
	}
	return a, nil
}

// proxyMode says how the hub sits behind its proxy, and warns when more
// than the proxy can reach it.
func proxyMode(cfg *Config, log *slog.Logger) {
	if !loopbackOnly(cfg.Listen) {
		log.Warn("tls.mode is proxy but the hub listens beyond this machine: connections that skip the proxy go without TLS, and client_ip_header counts only from loopback",
			"listen", cfg.Listen)
	}
	log.Info("TLS is done by the proxy in front", "client_ip_header", cfg.TLS.ClientIPHeader)
}

// loopbackOnly reports whether only this machine can reach listen.
func loopbackOnly(listen string) bool {
	host, _, err := net.SplitHostPort(listen)
	if err != nil {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip, err := netip.ParseAddr(host)
	return err == nil && ip.IsLoopback()
}

// sameSocket reports whether two listen addresses would clash.
func sameSocket(a, b string) bool {
	ha, pa, err := net.SplitHostPort(a)
	if err != nil {
		return false
	}
	hb, pb, err := net.SplitHostPort(b)
	if err != nil || pa != pb {
		return false
	}
	wild := func(h string) bool { return h == "" || h == "0.0.0.0" || h == "::" }
	return ha == hb || wild(ha) || wild(hb)
}
