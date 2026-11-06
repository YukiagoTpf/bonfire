// Package certs provides the hub's TLS certificate: from files,
// self-signed, or issued and renewed over ACME. ACME proves the names with
// a DNS-01 challenge over Cloudflare, so no web port is needed; an IP
// address can't be proved that way and takes http-01 (port 80) or
// tls-alpn-01 (port 443), open only while issuing (docs/architecture.md
// §13.1).
package certs

import (
	"cmp"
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
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/go-acme/lego/v4/certcrypto"
	"github.com/go-acme/lego/v4/certificate"
	"github.com/go-acme/lego/v4/challenge/http01"
	"github.com/go-acme/lego/v4/challenge/tlsalpn01"
	"github.com/go-acme/lego/v4/lego"
	"github.com/go-acme/lego/v4/providers/dns/cloudflare"
	"github.com/go-acme/lego/v4/registration"
)

// Renewal timing. A certificate is due with a third of its lifetime left,
// or half for a short-lived one, as Certbot does: a 90-day certificate 30
// days ahead, a 6-day one (160 hours) 80 hours ahead (renewAt).
const (
	shortLived = 10 * 24 * time.Hour
	// The longest wait between checks; sooner when one is due.
	checkEvery = 12 * time.Hour
	retryAfter = time.Hour
	// Failures with a short-lived certificate back off up to this: a
	// renewal that fails after the CA issued must not use up the 50
	// certificates an IP address gets a week.
	retryMax = 6 * time.Hour
)

// Challenges: how the CA checks the hub has the names.
const (
	DNS01     = "dns-01"      // a TXT record over the Cloudflare API
	HTTP01    = "http-01"     // a file on port 80
	TLSALPN01 = "tls-alpn-01" // a certificate on port 443
)

// Where http-01 and tls-alpn-01 listen while issuing, unless set.
const (
	DefaultHTTPAddr    = ":80"
	DefaultTLSALPNAddr = ":443"
)

// ShortLived is Let's Encrypt's profile for 6-day certificates, the only
// one it issues IP addresses in.
const ShortLived = "shortlived"

// HasIP reports whether one of the domains is an IP address.
func HasIP(domains []string) bool {
	return slices.ContainsFunc(domains, func(d string) bool { return net.ParseIP(d) != nil })
}

// DefaultChallenge is the challenge for domains when none is set: dns-01
// for names, http-01 when there is an IP address.
func DefaultChallenge(domains []string) string {
	if HasIP(domains) {
		return HTTP01
	}
	return DNS01
}

// DefaultProfile is the certificate profile when none is set: the CA's
// default for names, shortlived when there is an IP address.
func DefaultProfile(domains []string) string {
	if HasIP(domains) {
		return ShortLived
	}
	return ""
}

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

// ACME issues and renews a certificate.
type ACME struct {
	// Domains are names or IP addresses; the first names the files.
	Domains []string
	Email   string
	CA      string // directory URL; empty: Let's Encrypt
	Dir     string // account and certificate files
	// Challenge is DNS01, HTTP01 or TLSALPN01; empty: DefaultChallenge.
	Challenge string
	// Profile is the ACME profile to order; empty: DefaultProfile.
	Profile string
	// Where http-01 and tls-alpn-01 listen, only while issuing; empty:
	// DefaultHTTPAddr, DefaultTLSALPNAddr.
	HTTPAddr    string
	TLSALPNAddr string
	// CloudflareToken edits the DNS for dns-01; not needed otherwise.
	CloudflareToken string
	Log             *slog.Logger

	cur atomic.Pointer[tls.Certificate]
}

func (a *ACME) challenge() string {
	if a.Challenge != "" {
		return a.Challenge
	}
	return DefaultChallenge(a.Domains)
}

func (a *ACME) profile() string {
	if a.Profile != "" {
		return a.Profile
	}
	return DefaultProfile(a.Domains)
}

func (a *ACME) httpAddr() string    { return cmp.Or(a.HTTPAddr, DefaultHTTPAddr) }
func (a *ACME) tlsALPNAddr() string { return cmp.Or(a.TLSALPNAddr, DefaultTLSALPNAddr) }

// ListenAddr is where the challenge listens while issuing; empty for
// dns-01.
func (a *ACME) ListenAddr() string {
	switch a.challenge() {
	case HTTP01:
		return a.httpAddr()
	case TLSALPN01:
		return a.tlsALPNAddr()
	}
	return ""
}

// Check reports settings the CA would refuse, before asking it. The
// Cloudflare token is checked when issuing.
func (a *ACME) Check() error {
	if len(a.Domains) == 0 {
		return errors.New("no domains")
	}
	ch := a.challenge()
	switch ch {
	case DNS01, HTTP01, TLSALPN01:
	default:
		return fmt.Errorf("unknown challenge %q (%s, %s or %s)", ch, DNS01, HTTP01, TLSALPN01)
	}
	for _, d := range a.Domains {
		switch {
		case net.ParseIP(d) != nil && ch == DNS01:
			return fmt.Errorf("%s can't prove an IP address (%s): use %s (port 80) or %s (port 443)", DNS01, d, HTTP01, TLSALPN01)
		case strings.HasPrefix(d, "*.") && ch != DNS01:
			return fmt.Errorf("a wildcard (%s) needs %s", d, DNS01)
		}
	}
	if HasIP(a.Domains) && a.profile() != ShortLived && letsEncrypt(a.CA) {
		return fmt.Errorf("profile %q: Let's Encrypt has IP addresses only in %q", a.profile(), ShortLived)
	}
	if addr := a.ListenAddr(); addr != "" {
		if _, _, err := net.SplitHostPort(addr); err != nil {
			return fmt.Errorf("%s address %q: %w", ch, addr, err)
		}
	}
	return nil
}

// letsEncrypt reports whether the directory is Let's Encrypt's.
func letsEncrypt(ca string) bool {
	if ca == "" {
		return true
	}
	u, err := url.Parse(ca)
	return err == nil && (u.Hostname() == "letsencrypt.org" || strings.HasSuffix(u.Hostname(), ".letsencrypt.org"))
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
	if err := a.Check(); err != nil {
		return err
	}
	if err := os.MkdirAll(a.Dir, 0o700); err != nil {
		return err
	}
	if c, err := tls.LoadX509KeyPair(a.certPath(), a.keyPath()); err == nil && fresh(&c, a.Domains, time.Now()) {
		a.cur.Store(&c)
		return nil
	}
	if a.challenge() == DNS01 && a.CloudflareToken == "" {
		return errors.New("dns-01 needs a Cloudflare token")
	}
	log := a.log().With("domains", a.Domains, "challenge", a.challenge())
	if p := a.profile(); p != "" {
		log = log.With("profile", p)
	}
	if addr := a.ListenAddr(); addr != "" {
		log = log.With("listen", addr)
	}
	log.Info("requesting a certificate")
	start := time.Now()
	res, err := a.obtain()
	if err != nil {
		return a.explain(err)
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
	log.Info("certificate issued", "took", time.Since(start).Round(time.Second), "expires", c.Leaf.NotAfter, "renews", renewAt(c.Leaf).Round(time.Minute))
	return nil
}

// explain adds what to do when the challenge couldn't take its port.
func (a *ACME) explain(err error) error {
	switch {
	case errors.Is(err, syscall.EACCES):
		return fmt.Errorf("%w (ports below 1024 need CAP_NET_BIND_SERVICE, docs/deploy.md §1.5)", err)
	case errors.Is(err, syscall.EADDRINUSE):
		return fmt.Errorf("%w (%s needs %s free while issuing)", err, a.challenge(), a.ListenAddr())
	}
	return err
}

// Run renews the certificate until ctx ends. Call it after Ensure.
func (a *ACME) Run(ctx context.Context) {
	fails := 0
	wait := a.nextCheck(time.Now())
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		if err := a.Ensure(ctx); err != nil {
			fails++
			wait = a.retryIn(fails)
			a.log().Error("certificate renewal failed", "err", err, "retry_in", wait)
			continue
		}
		fails = 0
		wait = a.nextCheck(time.Now())
	}
}

// nextCheck is how long until the certificate is due, at most checkEvery.
func (a *ACME) nextCheck(now time.Time) time.Duration {
	c := a.cur.Load()
	if c == nil || c.Leaf == nil {
		return retryAfter
	}
	return min(max(renewAt(c.Leaf).Sub(now), time.Minute), checkEvery)
}

// retryIn is the wait after the fails-th failure in a row: an hour, and
// for a short-lived certificate doubling up to retryMax.
func (a *ACME) retryIn(fails int) time.Duration {
	if !a.shortLived() {
		return retryAfter
	}
	wait := retryAfter
	for i := 1; i < fails && wait < retryMax; i++ {
		wait *= 2
	}
	return min(wait, retryMax)
}

func (a *ACME) shortLived() bool {
	if a.profile() == ShortLived {
		return true
	}
	c := a.cur.Load()
	return c != nil && c.Leaf != nil && c.Leaf.NotAfter.Sub(c.Leaf.NotBefore) <= shortLived
}

func (a *ACME) log() *slog.Logger {
	if a.Log == nil {
		return slog.Default()
	}
	return a.Log
}

// fresh reports whether a certificate covers the domains and isn't due
// for renewal yet.
func fresh(c *tls.Certificate, domains []string, now time.Time) bool {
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
	return now.Before(renewAt(leaf))
}

// renewAt is when a certificate is due: with a third of its lifetime
// left, half for one of 10 days or less.
func renewAt(leaf *x509.Certificate) time.Time {
	life := leaf.NotAfter.Sub(leaf.NotBefore)
	left := life / 3
	if life <= shortLived {
		left = life / 2
	}
	return leaf.NotAfter.Add(-left)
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
	// Certificates for IP addresses carry no common name.
	cfg.Certificate.DisableCommonName = HasIP(a.Domains)
	client, err := lego.NewClient(cfg)
	if err != nil {
		return nil, err
	}
	if err := a.setChallenge(client); err != nil {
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
	return client.Certificate.Obtain(certificate.ObtainRequest{Domains: a.Domains, Bundle: true, Profile: a.profile()})
}

// setChallenge picks the one challenge the client answers. http-01 and
// tls-alpn-01 listen only while the CA checks, and close after.
func (a *ACME) setChallenge(client *lego.Client) error {
	switch a.challenge() {
	case HTTP01:
		host, port, err := net.SplitHostPort(a.httpAddr())
		if err != nil {
			return err
		}
		return client.Challenge.SetHTTP01Provider(http01.NewProviderServer(host, port))
	case TLSALPN01:
		host, port, err := net.SplitHostPort(a.tlsALPNAddr())
		if err != nil {
			return err
		}
		return client.Challenge.SetTLSALPN01Provider(tlsalpn01.NewProviderServer(host, port))
	}
	cf := cloudflare.NewDefaultConfig()
	cf.AuthToken = a.CloudflareToken
	provider, err := cloudflare.NewDNSProviderConfig(cf)
	if err != nil {
		return err
	}
	return client.Challenge.SetDNS01Provider(provider)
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
