package certs

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/certpin"
)

// selfValid is how long a self-signed certificate lasts. Clients trust it
// by its pin, not its dates; a new one means pairing everything again.
const selfValid = 20 * 365 * 24 * time.Hour

// Self is a self-signed certificate made once and kept in Dir, for a hub in
// a private network. Machines and apps trust it by its pin, which comes
// with their pairing code (docs/architecture.md §13.1).
type Self struct {
	// Hosts are the names and addresses the hub is reached at.
	Hosts []string
	Dir   string

	cert *tls.Certificate
}

func (s *Self) certPath() string { return filepath.Join(s.Dir, "self.crt") }
func (s *Self) keyPath() string  { return filepath.Join(s.Dir, "self.key") }

// Ensure loads the certificate, making it the first time. A kept
// certificate is used as it is even if the hosts changed: replacing it
// would break every pairing.
func (s *Self) Ensure() error {
	if len(s.Hosts) == 0 {
		return errors.New("no hosts")
	}
	if c, err := tls.LoadX509KeyPair(s.certPath(), s.keyPath()); err == nil {
		s.cert = &c
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return err
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return err
	}
	now := time.Now()
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: s.Hosts[0]},
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.Add(selfValid),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	for _, h := range s.Hosts {
		if ip := net.ParseIP(h); ip != nil {
			tmpl.IPAddresses = append(tmpl.IPAddresses, ip)
		} else if !slices.Contains(tmpl.DNSNames, h) {
			tmpl.DNSNames = append(tmpl.DNSNames, h)
		}
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return err
	}
	kb, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return err
	}
	if err := os.WriteFile(s.keyPath(), pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kb}), 0o600); err != nil {
		return err
	}
	if err := os.WriteFile(s.certPath(), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o644); err != nil {
		return err
	}
	c, err := tls.LoadX509KeyPair(s.certPath(), s.keyPath())
	if err != nil {
		return err
	}
	s.cert = &c
	return nil
}

// GetCertificate is for tls.Config.
func (s *Self) GetCertificate(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	if s.cert == nil {
		return nil, errors.New("no certificate yet")
	}
	return s.cert, nil
}

// Pin is what clients check the certificate by.
func (s *Self) PublicKeyPin() string {
	if s.cert == nil || len(s.cert.Certificate) == 0 {
		return ""
	}
	c, err := x509.ParseCertificate(s.cert.Certificate[0])
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(c.RawSubjectPublicKeyInfo)
	return "sha256//" + base64.StdEncoding.EncodeToString(sum[:])
}

// Pin is the certificate's pin, sha256:<hex of the DER's SHA-256>.
func (s *Self) Pin() string {
	if s.cert == nil || len(s.cert.Certificate) == 0 {
		return ""
	}
	return certpin.Of(s.cert.Certificate[0])
}
