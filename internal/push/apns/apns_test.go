package apns

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeAPNs stands in for Apple's service: it checks the provider token and
// records what arrives.
type fakeAPNs struct {
	t   *testing.T
	pub *ecdsa.PublicKey

	mu     sync.Mutex
	got    []*http.Request
	bodies []string
	reply  func(r *http.Request) (int, string)
}

func (f *fakeAPNs) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.ProtoMajor != 2 {
		f.t.Errorf("request over HTTP/%d", r.ProtoMajor)
	}
	if !f.validJWT(strings.TrimPrefix(r.Header.Get("authorization"), "bearer ")) {
		w.WriteHeader(http.StatusForbidden)
		w.Write([]byte(`{"reason":"InvalidProviderToken"}`))
		return
	}
	b, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	f.got = append(f.got, r)
	f.bodies = append(f.bodies, string(b))
	reply := f.reply
	f.mu.Unlock()
	code, reason := http.StatusOK, ""
	if reply != nil {
		code, reason = reply(r)
	}
	w.Header().Set("apns-id", "id")
	w.WriteHeader(code)
	if reason != "" {
		w.Write([]byte(`{"reason":"` + reason + `"}`))
	}
}

func (f *fakeAPNs) validJWT(tok string) bool {
	parts := strings.Split(tok, ".")
	if len(parts) != 3 {
		return false
	}
	var h map[string]string
	var c map[string]any
	hb, _ := base64.RawURLEncoding.DecodeString(parts[0])
	cb, _ := base64.RawURLEncoding.DecodeString(parts[1])
	sig, _ := base64.RawURLEncoding.DecodeString(parts[2])
	if json.Unmarshal(hb, &h) != nil || json.Unmarshal(cb, &c) != nil || len(sig) != 64 {
		return false
	}
	if h["alg"] != "ES256" || h["kid"] != "KEY123" || c["iss"] != "TEAM456" {
		return false
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	return ecdsa.Verify(f.pub, sum[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:]))
}

func newSender(t *testing.T) (*Sender, *fakeAPNs, *fakeAPNs) {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, _ := x509.MarshalPKCS8PrivateKey(k)
	s, err := Parse(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), "KEY123", "TEAM456")
	if err != nil {
		t.Fatal(err)
	}
	prod, sand := &fakeAPNs{t: t, pub: &k.PublicKey}, &fakeAPNs{t: t, pub: &k.PublicKey}
	ps, ss := httptest.NewUnstartedServer(prod), httptest.NewUnstartedServer(sand)
	for _, srv := range []*httptest.Server{ps, ss} {
		srv.EnableHTTP2 = true
		srv.StartTLS()
		t.Cleanup(srv.Close)
	}
	s.Production, s.Sandbox, s.Client = ps.URL, ss.URL, ps.Client()
	// Both test servers share the test CA.
	return s, prod, sand
}

func TestSend(t *testing.T) {
	s, prod, sand := newSender(t)
	exp := time.Now().Add(30 * time.Minute)
	err := s.Send(context.Background(), Notification{
		Token: "abc", Topic: "com.example.app", PushType: "alert", Priority: 10,
		CollapseID: "i:ix1", Expiration: exp, Payload: []byte(`{"aps":{}}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(prod.got) != 1 || len(sand.got) != 0 {
		t.Fatalf("production got %d, sandbox %d", len(prod.got), len(sand.got))
	}
	r := prod.got[0]
	want := map[string]string{
		"apns-topic": "com.example.app", "apns-push-type": "alert", "apns-priority": "10",
		"apns-collapse-id": "i:ix1", "apns-expiration": strconv.FormatInt(exp.Unix(), 10),
	}
	for k, v := range want {
		if r.Header.Get(k) != v {
			t.Errorf("%s = %q, want %q", k, r.Header.Get(k), v)
		}
	}
	if r.URL.Path != "/3/device/abc" || prod.bodies[0] != `{"aps":{}}` {
		t.Errorf("path %s body %s", r.URL.Path, prod.bodies[0])
	}

	// A development build's token goes to the sandbox; no expiration means
	// one try, not kept.
	if err := s.Send(context.Background(), Notification{Token: "dev", Topic: "t", Sandbox: true, PushType: "background", Priority: 5, Payload: []byte(`{}`)}); err != nil {
		t.Fatal(err)
	}
	if len(sand.got) != 1 || sand.got[0].Header.Get("apns-expiration") != "0" || sand.got[0].Header.Get("apns-collapse-id") != "" {
		t.Fatalf("sandbox got %d", len(sand.got))
	}
}

func TestDeadTokens(t *testing.T) {
	s, prod, _ := newSender(t)
	for _, reason := range []string{"Unregistered", "BadDeviceToken", "DeviceTokenNotForTopic"} {
		prod.reply = func(*http.Request) (int, string) { return http.StatusGone, reason }
		err := s.Send(context.Background(), Notification{Token: "x", Topic: "t", PushType: "alert", Priority: 10, Payload: []byte(`{}`)})
		if !errors.Is(err, ErrBadToken) {
			t.Errorf("%s: %v", reason, err)
		}
	}
	prod.reply = func(*http.Request) (int, string) { return http.StatusTooManyRequests, "TooManyRequests" }
	err := s.Send(context.Background(), Notification{Token: "x", Topic: "t", PushType: "alert", Priority: 10, Payload: []byte(`{}`)})
	if err == nil || errors.Is(err, ErrBadToken) {
		t.Errorf("busy: %v", err)
	}
}

func TestProviderTokenIsReusedAndRenewed(t *testing.T) {
	s, prod, _ := newSender(t)
	send := func() {
		if err := s.Send(context.Background(), Notification{Token: "x", Topic: "t", PushType: "alert", Priority: 10, Payload: []byte(`{}`)}); err != nil {
			t.Fatal(err)
		}
	}
	send()
	send()
	a, b := prod.got[0].Header.Get("authorization"), prod.got[1].Header.Get("authorization")
	if a != b {
		t.Fatal("a fresh token for every push")
	}
	// Apple says it expired: the next push signs a new one.
	prod.reply = func(*http.Request) (int, string) { return http.StatusForbidden, "ExpiredProviderToken" }
	if err := s.Send(context.Background(), Notification{Token: "x", Topic: "t", PushType: "alert", Priority: 10, Payload: []byte(`{}`)}); err == nil {
		t.Fatal("expected an error")
	}
	prod.reply = nil
	s.issued = s.issued.Add(-time.Second) // a different iat
	send()
	if c := prod.got[len(prod.got)-1].Header.Get("authorization"); c == a {
		t.Fatal("token not renewed")
	}
}

func TestParseRejectsOtherKeys(t *testing.T) {
	if _, err := Parse([]byte("not a key"), "k", "t"); err == nil {
		t.Error("garbage accepted")
	}
	k, _ := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	der, _ := x509.MarshalPKCS8PrivateKey(k)
	if _, err := Parse(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), "k", "t"); err == nil {
		t.Error("P-384 accepted")
	}
}
