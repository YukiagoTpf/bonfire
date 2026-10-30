// Package certs provides the hub's TLS certificate: from files, or issued
// and renewed over ACME with a DNS-01 challenge, so no web port is needed
// (docs/architecture.md §13.1).
package certs

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-acme/lego/v4/certcrypto"
	"github.com/go-acme/lego/v4/certificate"
	"github.com/go-acme/lego/v4/lego"
	"github.com/go-acme/lego/v4/providers/dns/cloudflare"
	"github.com/go-acme/lego/v4/registration"
)

// Renewal timing.
const (
	renewBefore = 30 * 24 * time.Hour
	checkEvery  = 12 * time.Hour
	retryAfter  = time.Hour
)

// Files serves a certificate from PEM files and reloads it when they
// change (e.g. after an external renewal).
type Files struct {
	CertFile, KeyFile string

	mu      sync.Mutex
	cert    *tls.Certificate
	modTime time.Time
	checked time.Time
}

// GetCertificate is for tls.Config.
func (f *Files) GetCertificate(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.cert != nil && time.Since(f.checked) < time.Minute {
		return f.cert, nil
	}
	f.checked = time.Now()
	st, err := os.Stat(f.CertFile)
	if err != nil {
		if f.cert != nil {
			return f.cert, nil
		}
		return nil, err
	}
	if f.cert != nil && st.ModTime().Equal(f.modTime) {
		return f.cert, nil
	}
	c, err := tls.LoadX509KeyPair(f.CertFile, f.KeyFile)
	if err != nil {
		if f.cert != nil {
			return f.cert, nil // keep serving the old one mid-rotation
		}
		return nil, err
	}
	f.cert, f.modTime = &c, st.ModTime()
	return f.cert, nil
}

// ACME issues and renews a certificate with Cloudflare DNS-01.
type ACME struct {
	Domains         []string
	Email           string
	CA              string // directory URL; empty: Let's Encrypt
	Dir             string // account and certificate files
	CloudflareToken string
	Log             *slog.Logger

	cur atomic.Pointer[tls.Certificate]
}

// GetCertificate is for tls.Config.
func (a *ACME) GetCertificate(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	if c := a.cur.Load(); c != nil {
		return c, nil
	}
	return nil, errors.New("no certificate yet")
}

func (a *ACME) certPath() string { return filepath.Join(a.Dir, fileName(a.Domains[0])+".crt") }
func (a *ACME) keyPath() string  { return filepath.Join(a.Dir, fileName(a.Domains[0])+".key") }

// fileName keeps "*" out of file names.
func fileName(domain string) string { return strings.ReplaceAll(domain, "*", "_wildcard") }

// Ensure loads the stored certificate and obtains a new one when it is
// missing, for other domains, or close to expiry.
func (a *ACME) Ensure(ctx context.Context) error {
	if len(a.Domains) == 0 {
		return errors.New("no domains")
	}
	if err := os.MkdirAll(a.Dir, 0o700); err != nil {
		return err
	}
	if c, err := tls.LoadX509KeyPair(a.certPath(), a.keyPath()); err == nil && fresh(&c, a.Domains) {
		a.cur.Store(&c)
		return nil
	}
	a.log().Info("requesting a certificate", "domains", a.Domains)
	start := time.Now()
	res, err := a.obtain()
	if err != nil {
		return err
	}
	if err := writeFile(a.keyPath(), res.PrivateKey, 0o600); err != nil {
		return err
	}
	if err := writeFile(a.certPath(), res.Certificate, 0o644); err != nil {
		return err
	}
	c, err := tls.X509KeyPair(res.Certificate, res.PrivateKey)
	if err != nil {
		return err
	}
	a.cur.Store(&c)
	a.log().Info("certificate issued", "took", time.Since(start).Round(time.Second), "expires", c.Leaf.NotAfter)
	return nil
}

// Run renews the certificate until ctx ends.
func (a *ACME) Run(ctx context.Context) {
	wait := checkEvery
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = checkEvery
		if err := a.Ensure(ctx); err != nil {
			a.log().Error("certificate renewal failed", "err", err, "retry_in", retryAfter)
			wait = retryAfter
		}
	}
}

func (a *ACME) log() *slog.Logger {
	if a.Log == nil {
		return slog.Default()
	}
	return a.Log
}

// fresh reports whether a certificate covers the domains and has more than
// renewBefore left.
func fresh(c *tls.Certificate, domains []string) bool {
	leaf := c.Leaf
	if leaf == nil {
		return false
	}
	for _, d := range domains {
		// A wildcard is not a host name; it must be listed as is.
		if !slices.Contains(leaf.DNSNames, d) && leaf.VerifyHostname(d) != nil {
			return false
		}
	}
	return time.Until(leaf.NotAfter) > renewBefore
}

func (a *ACME) obtain() (*certificate.Resource, error) {
	user, err := a.account()
	if err != nil {
		return nil, err
	}
	cfg := lego.NewConfig(user)
	if a.CA != "" {
		cfg.CADirURL = a.CA
	}
	cfg.Certificate.KeyType = certcrypto.EC256
	client, err := lego.NewClient(cfg)
	if err != nil {
		return nil, err
	}
	cf := cloudflare.NewDefaultConfig()
	cf.AuthToken = a.CloudflareToken
	provider, err := cloudflare.NewDNSProviderConfig(cf)
	if err != nil {
		return nil, err
	}
	if err := client.Challenge.SetDNS01Provider(provider); err != nil {
		return nil, err
	}
	if user.Registration == nil {
		reg, err := client.Registration.Register(registration.RegisterOptions{TermsOfServiceAgreed: true})
		if err != nil {
			return nil, fmt.Errorf("register: %w", err)
		}
		user.Registration = reg
		if err := a.saveAccount(user); err != nil {
			return nil, err
		}
	}
	return client.Certificate.Obtain(certificate.ObtainRequest{Domains: a.Domains, Bundle: true})
}

// user is the ACME account, stored as account.key and account.json.
type user struct {
	Email        string                 `json:"email"`
	Registration *registration.Resource `json:"registration"`
	CA           string                 `json:"ca"`
	key          crypto.PrivateKey
}

func (u *user) GetEmail() string                        { return u.Email }
func (u *user) GetRegistration() *registration.Resource { return u.Registration }
func (u *user) GetPrivateKey() crypto.PrivateKey        { return u.key }

func (a *ACME) account() (*user, error) {
	keyFile := filepath.Join(a.Dir, "account.key")
	u := &user{Email: a.Email, CA: a.CA}
	if b, err := os.ReadFile(keyFile); err == nil {
		blk, _ := pem.Decode(b)
		if blk == nil {
			return nil, fmt.Errorf("%s: not PEM", keyFile)
		}
		if u.key, err = x509.ParseECPrivateKey(blk.Bytes); err != nil {
			return nil, err
		}
		var saved user
		if b, err := os.ReadFile(filepath.Join(a.Dir, "account.json")); err == nil && json.Unmarshal(b, &saved) == nil &&
			saved.Email == a.Email && saved.CA == a.CA {
			u.Registration = saved.Registration
		}
		return u, nil
	}
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	der, err := x509.MarshalECPrivateKey(k)
	if err != nil {
		return nil, err
	}
	if err := writeFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der}), 0o600); err != nil {
		return nil, err
	}
	u.key = k
	return u, nil
}

func (a *ACME) saveAccount(u *user) error {
	b, err := json.MarshalIndent(u, "", "  ")
	if err != nil {
		return err
	}
	return writeFile(filepath.Join(a.Dir, "account.json"), b, 0o600)
}

// writeFile replaces a file atomically.
func writeFile(path string, data []byte, mode os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
