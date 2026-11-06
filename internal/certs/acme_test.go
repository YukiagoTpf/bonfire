package certs

import (
	"context"
	"io"
	stdlog "log"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	legolog "github.com/go-acme/lego/v4/log"
)

func TestMain(m *testing.M) {
	legolog.Logger = stdlog.New(io.Discard, "", 0)
	os.Exit(m.Run())
}

// issued runs Ensure against the fake CA and returns its one new order.
func issued(t *testing.T, f *fakeCA, a *ACME) *fakeOrder {
	t.Helper()
	before := len(f.ordered())
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := a.Ensure(ctx); err != nil {
		t.Fatal(err)
	}
	orders := f.ordered()
	if len(orders) != before+1 {
		t.Fatalf("%d new orders", len(orders)-before)
	}
	return orders[len(orders)-1]
}

// portFree reports whether nothing listens on addr.
func portFree(t *testing.T, addr string) bool {
	t.Helper()
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return false
	}
	ln.Close()
	return true
}

func TestACMEIPAddressHTTP01(t *testing.T) {
	f := newFakeCA(t)
	f.httpAddr = freeAddr(t)
	a := &ACME{Domains: []string{"203.0.113.7"}, CA: f.dir(), Dir: t.TempDir(), HTTPAddr: f.httpAddr}
	o := issued(t, f, a)

	// Defaults for an IP address: http-01, shortlived, no common name.
	if len(o.Identifiers) != 1 || o.Identifiers[0] != (fakeIdentifier{Type: "ip", Value: "203.0.113.7"}) {
		t.Fatalf("identifiers %+v", o.Identifiers)
	}
	if o.Profile != ShortLived || o.Solved[0] != HTTP01 {
		t.Fatalf("profile %q, challenge %q", o.Profile, o.Solved[0])
	}
	if o.CSR.Subject.CommonName != "" || len(o.CSR.IPAddresses) != 1 || o.CSR.IPAddresses[0].String() != "203.0.113.7" || len(o.CSR.DNSNames) != 0 {
		t.Fatalf("CSR cn %q ips %v names %v", o.CSR.Subject.CommonName, o.CSR.IPAddresses, o.CSR.DNSNames)
	}
	if !portFree(t, f.httpAddr) {
		t.Fatal("port 80's stand-in is still open after issuing")
	}
	c, err := a.GetCertificate(nil)
	if err != nil || c.Leaf.VerifyHostname("203.0.113.7") != nil {
		t.Fatalf("serving %v %v", c, err)
	}

	// 160 hours: due 80 hours before the end, checked by then.
	now := time.Now()
	if got := c.Leaf.NotAfter.Sub(renewAt(c.Leaf)); got != 80*time.Hour {
		t.Fatalf("renews %v ahead", got)
	}
	if got := a.nextCheck(now); got != checkEvery {
		t.Fatalf("next check in %v", got)
	}
	if got := a.nextCheck(renewAt(c.Leaf).Add(-2 * time.Hour)); got != 2*time.Hour {
		t.Fatalf("next check 2 hours before due: %v", got)
	}
	if got := a.nextCheck(renewAt(c.Leaf).Add(time.Hour)); got != time.Minute {
		t.Fatalf("next check when overdue: %v", got)
	}

	// Kept while fresh: a restart orders nothing.
	again := &ACME{Domains: a.Domains, CA: f.dir(), Dir: a.Dir, HTTPAddr: f.httpAddr}
	if err := again.Ensure(context.Background()); err != nil || len(f.ordered()) != 1 {
		t.Fatalf("restart: %v, %d orders", err, len(f.ordered()))
	}

	// Due (70 of 160 hours left): renewed.
	cert, key := selfSignedFor(t, a.Domains, now.Add(-90*time.Hour), now.Add(70*time.Hour))
	os.WriteFile(a.certPath(), cert, 0o644)
	os.WriteFile(a.keyPath(), key, 0o600)
	if o := issued(t, f, again); o.Profile != ShortLived {
		t.Fatalf("renewal profile %q", o.Profile)
	}
}

func TestACMEIPAddressTLSALPN01(t *testing.T) {
	f := newFakeCA(t)
	f.alpnAddr = freeAddr(t)
	a := &ACME{Domains: []string{"2001:db8::7"}, Challenge: TLSALPN01, CA: f.dir(), Dir: t.TempDir(), TLSALPNAddr: f.alpnAddr}
	o := issued(t, f, a)
	if o.Identifiers[0] != (fakeIdentifier{Type: "ip", Value: "2001:db8::7"}) || o.Solved[0] != TLSALPN01 || o.Profile != ShortLived {
		t.Fatalf("order %+v", o)
	}
	if !portFree(t, f.alpnAddr) {
		t.Fatal("port 443's stand-in is still open after issuing")
	}
	if c, _ := a.GetCertificate(nil); c.Leaf.VerifyHostname("2001:db8::7") != nil {
		t.Fatalf("serving %v", c.Leaf.IPAddresses)
	}
}

// A name keeps what it had: no profile, a common name, renewed 30 days
// ahead and retried hourly.
func TestACMENameUnchanged(t *testing.T) {
	a := &ACME{Domains: []string{"hub.example.com"}, Dir: t.TempDir()}
	if a.challenge() != DNS01 || a.profile() != "" || a.ListenAddr() != "" {
		t.Fatalf("defaults %q %q %q", a.challenge(), a.profile(), a.ListenAddr())
	}
	if err := a.Ensure(context.Background()); err == nil || !strings.Contains(err.Error(), "Cloudflare token") {
		t.Fatalf("dns-01 without a token: %v", err)
	}

	f := newFakeCA(t)
	f.httpAddr = freeAddr(t)
	a = &ACME{Domains: []string{"hub.example.com"}, Challenge: HTTP01, CA: f.dir(), Dir: t.TempDir(), HTTPAddr: f.httpAddr}
	o := issued(t, f, a)
	if o.Identifiers[0] != (fakeIdentifier{Type: "dns", Value: "hub.example.com"}) || o.Profile != "" || o.CSR.Subject.CommonName != "hub.example.com" {
		t.Fatalf("order %+v cn %q", o, o.CSR.Subject.CommonName)
	}
	c, _ := a.GetCertificate(nil)
	if got := c.Leaf.NotAfter.Sub(renewAt(c.Leaf)); got != 30*24*time.Hour {
		t.Fatalf("renews %v ahead", got)
	}
	if a.shortLived() || a.retryIn(1) != time.Hour || a.retryIn(5) != time.Hour || a.nextCheck(time.Now()) != checkEvery {
		t.Fatalf("short %v retry %v %v check %v", a.shortLived(), a.retryIn(1), a.retryIn(5), a.nextCheck(time.Now()))
	}
}

func TestACMERetryBacksOff(t *testing.T) {
	a := &ACME{Domains: []string{"203.0.113.7"}}
	var got []time.Duration
	for fails := 1; fails <= 5; fails++ {
		got = append(got, a.retryIn(fails))
	}
	want := []time.Duration{time.Hour, 2 * time.Hour, 4 * time.Hour, 6 * time.Hour, 6 * time.Hour}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("retries %v, want %v", got, want)
		}
	}
	// A name ordered in the shortlived profile backs off too.
	if (&ACME{Domains: []string{"hub.example.com"}, Profile: ShortLived}).retryIn(3) != 4*time.Hour {
		t.Fatal("shortlived name")
	}
}

func TestACMEPortTaken(t *testing.T) {
	f := newFakeCA(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	a := &ACME{Domains: []string{"203.0.113.7"}, CA: f.dir(), Dir: t.TempDir(), HTTPAddr: ln.Addr().String()}
	err = a.Ensure(context.Background())
	if err == nil || !strings.Contains(err.Error(), "needs "+ln.Addr().String()+" free") {
		t.Fatalf("port taken: %v", err)
	}
}

func TestACMECheck(t *testing.T) {
	ip := []string{"203.0.113.7"}
	for _, c := range []struct {
		a   *ACME
		bad string // what the error says; empty: fine
	}{
		{&ACME{Domains: ip}, ""},
		{&ACME{Domains: ip, Challenge: TLSALPN01}, ""},
		{&ACME{Domains: []string{"hub.example.com"}}, ""},
		{&ACME{Domains: []string{"*.example.com"}}, ""},
		{&ACME{Domains: []string{"hub.example.com", "203.0.113.7"}}, ""}, // http-01 for both
		{&ACME{Domains: ip, Profile: "classic", CA: "https://ca.example.com/dir"}, ""},
		{&ACME{}, "no domains"},
		{&ACME{Domains: ip, Challenge: DNS01}, "can't prove an IP address"},
		{&ACME{Domains: []string{"*.example.com"}, Challenge: HTTP01}, "wildcard"},
		{&ACME{Domains: ip, Challenge: "carrier-pigeon"}, "unknown challenge"},
		{&ACME{Domains: ip, Profile: "classic"}, "only in \"shortlived\""},
		{&ACME{Domains: ip, Profile: "tlsserver", CA: "https://acme-staging-v02.api.letsencrypt.org/directory"}, "only in \"shortlived\""},
		{&ACME{Domains: ip, HTTPAddr: "80"}, "http-01 address"},
	} {
		err := c.a.Check()
		switch {
		case c.bad == "" && err != nil:
			t.Errorf("%v %q %q: %v", c.a.Domains, c.a.Challenge, c.a.Profile, err)
		case c.bad != "" && (err == nil || !strings.Contains(err.Error(), c.bad)):
			t.Errorf("%v %q %q: %v, want %q", c.a.Domains, c.a.Challenge, c.a.Profile, err, c.bad)
		}
	}
}
