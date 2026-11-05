package certs

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"
)

// curl trusts the self-signed certificate by PublicKeyPin, and only it
// (the one-command install, docs/protocol.md §9.7).
func TestPublicKeyPinWithCurl(t *testing.T) {
	s := &Self{Hosts: []string{"127.0.0.1"}, Dir: t.TempDir()}
	if err := s.Ensure(); err != nil {
		t.Fatal(err)
	}
	pin := s.PublicKeyPin()
	if !strings.HasPrefix(pin, "sha256//") || len(pin) != len("sha256//")+44 {
		t.Fatalf("pin %q", pin)
	}
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("no curl")
	}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) }))
	c, _ := s.GetCertificate(nil)
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{*c}}
	srv.StartTLS()
	defer srv.Close()
	run := func(p string) (string, error) {
		out, err := exec.Command("curl", "-fsS", "-k", "--noproxy", "*", "--pinnedpubkey", p, srv.URL).CombinedOutput()
		return string(out), err
	}
	if out, err := run(pin); err != nil || out != "ok" {
		t.Fatalf("pinned: %v %s", err, out)
	}
	if out, err := run("sha256//AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="); err == nil {
		t.Fatalf("a wrong pin passed: %s", out)
	}
}
