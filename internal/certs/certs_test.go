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
	"os"
	"path/filepath"
	"testing"
	"time"
)

func selfSigned(t *testing.T, host string, notAfter time.Time) (certPEM, keyPEM []byte) {
	return selfSignedNames(t, []string{host}, notAfter)
}

func selfSignedNames(t *testing.T, names []string, notAfter time.Time) (certPEM, keyPEM []byte) {
	t.Helper()
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: names[0]}, DNSNames: names,
		NotBefore: time.Now().Add(-time.Hour), NotAfter: notAfter,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &k.PublicKey, k)
	if err != nil {
		t.Fatal(err)
	}
	kd, _ := x509.MarshalECPrivateKey(k)
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kd})
}

func TestFresh(t *testing.T) {
	c, k := selfSigned(t, "hub.example.com", time.Now().Add(60*24*time.Hour))
	cert, err := tls.X509KeyPair(c, k)
	if err != nil {
		t.Fatal(err)
	}
	if !fresh(&cert, []string{"hub.example.com"}) {
		t.Fatal("a certificate with 60 days left is fresh")
	}
	if fresh(&cert, []string{"other.example.com"}) {
		t.Fatal("a certificate for another name is not fresh")
	}
	c, k = selfSignedNames(t, []string{"*.example.com"}, time.Now().Add(60*24*time.Hour))
	cert, _ = tls.X509KeyPair(c, k)
	if !fresh(&cert, []string{"*.example.com"}) {
		t.Fatal("a wildcard certificate covers its own wildcard")
	}
	c, k = selfSigned(t, "hub.example.com", time.Now().Add(10*24*time.Hour))
	cert, _ = tls.X509KeyPair(c, k)
	if fresh(&cert, []string{"hub.example.com"}) {
		t.Fatal("a certificate with 10 days left needs renewal")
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
