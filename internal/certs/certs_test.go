package certs

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func selfSigned(t *testing.T, host string, notAfter time.Time) (certPEM, keyPEM []byte) {
	return selfSignedNames(t, []string{host}, notAfter)
}

func selfSignedNames(t *testing.T, names []string, notAfter time.Time) (certPEM, keyPEM []byte) {
	return selfSignedFor(t, names, time.Now().Add(-time.Hour), notAfter)
}

// selfSignedFor makes a certificate for names (or IP addresses) valid
// from notBefore to notAfter.
func selfSignedFor(t *testing.T, names []string, notBefore, notAfter time.Time) (certPEM, keyPEM []byte) {
	t.Helper()
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: names[0]},
		NotBefore: notBefore, NotAfter: notAfter,
	}
	for _, n := range names {
		if ip := net.ParseIP(n); ip != nil {
			tmpl.IPAddresses = append(tmpl.IPAddresses, ip)
		} else {
			tmpl.DNSNames = append(tmpl.DNSNames, n)
		}
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &k.PublicKey, k)
	if err != nil {
		t.Fatal(err)
	}
	kd, _ := x509.MarshalECPrivateKey(k)
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kd})
}

func TestFresh(t *testing.T) {
	now := time.Now()
	const day = 24 * time.Hour
	pair := func(names []string, from, to time.Time) *tls.Certificate {
		c, k := selfSignedFor(t, names, from, to)
		cert, err := tls.X509KeyPair(c, k)
		if err != nil {
			t.Fatal(err)
		}
		return &cert
	}
	name := []string{"hub.example.com"}
	ip := []string{"203.0.113.7"}
	for _, c := range []struct {
		what    string
		cert    *tls.Certificate
		domains []string
		fresh   bool
	}{
		{"90 days, 60 left", pair(name, now.Add(-30*day), now.Add(60*day)), name, true},
		{"90 days, 31 left", pair(name, now.Add(-59*day), now.Add(31*day)), name, true},
		{"90 days, 29 left", pair(name, now.Add(-61*day), now.Add(29*day)), name, false},
		{"another name", pair(name, now.Add(-time.Hour), now.Add(60*day)), []string{"other.example.com"}, false},
		{"wildcard", pair([]string{"*.example.com"}, now.Add(-time.Hour), now.Add(60*day)), []string{"*.example.com"}, true},
		// 160 hours: due with 80 left.
		{"6 days, 100 hours left", pair(ip, now.Add(-60*time.Hour), now.Add(100*time.Hour)), ip, true},
		{"6 days, 70 hours left", pair(ip, now.Add(-90*time.Hour), now.Add(70*time.Hour)), ip, false},
		{"another address", pair(ip, now.Add(-time.Hour), now.Add(159*time.Hour)), []string{"203.0.113.8"}, false},
	} {
		if got := fresh(c.cert, c.domains, now); got != c.fresh {
			t.Errorf("%s: fresh %v, want %v", c.what, got, c.fresh)
		}
	}
}

func TestRenewAt(t *testing.T) {
	from := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		life, ahead time.Duration
	}{
		{90 * 24 * time.Hour, 30 * 24 * time.Hour}, // as before: 30 days ahead
		{45 * 24 * time.Hour, 15 * 24 * time.Hour},
		{160 * time.Hour, 80 * time.Hour}, // Let's Encrypt's shortlived
	} {
		leaf := &x509.Certificate{NotBefore: from, NotAfter: from.Add(c.life)}
		if got := leaf.NotAfter.Sub(renewAt(leaf)); got != c.ahead {
			t.Errorf("%v: renews %v ahead, want %v", c.life, got, c.ahead)
		}
	}
}

func TestFilesReload(t *testing.T) {
	dir := t.TempDir()
	f := &Files{CertFile: filepath.Join(dir, "c.pem"), KeyFile: filepath.Join(dir, "k.pem")}
	write := func(host string) {
		c, k := selfSigned(t, host, time.Now().Add(90*24*time.Hour))
		os.WriteFile(f.KeyFile, k, 0o600)
		os.WriteFile(f.CertFile, c, 0o644)
	}
	write("a.example.com")
	got, err := f.GetCertificate(nil)
	if err != nil || got.Leaf.Subject.CommonName != "a.example.com" {
		t.Fatalf("got %v %v", got, err)
	}
	write("b.example.com")
	os.Chtimes(f.CertFile, time.Now().Add(time.Minute), time.Now().Add(time.Minute))
	f.checked = time.Time{} // skip the once-a-minute check
	if got, _ := f.GetCertificate(nil); got.Leaf.Subject.CommonName != "b.example.com" {
		t.Fatalf("not reloaded: %v", got.Leaf.Subject)
	}
}

func TestSelfSigned(t *testing.T) {
	dir := t.TempDir()
	s := &Self{Hosts: []string{"10.1.2.3", "hub.lan"}, Dir: dir}
	if err := s.Ensure(); err != nil {
		t.Fatal(err)
	}
	c, err := s.GetCertificate(nil)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(c.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	if len(leaf.IPAddresses) != 1 || leaf.IPAddresses[0].String() != "10.1.2.3" || len(leaf.DNSNames) != 1 || leaf.DNSNames[0] != "hub.lan" {
		t.Fatalf("names %v %v", leaf.IPAddresses, leaf.DNSNames)
	}
	if st, err := os.Stat(s.keyPath()); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("key file %v %v", st, err)
	}
	// Kept: a restart serves the same certificate, so pairings hold.
	again := &Self{Hosts: []string{"10.9.9.9"}, Dir: dir}
	if err := again.Ensure(); err != nil {
		t.Fatal(err)
	}
	if again.Pin() != s.Pin() || s.Pin() == "" {
		t.Fatalf("pin changed: %s → %s", s.Pin(), again.Pin())
	}
}
