package fcm

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
)

// fakeFCM is the token endpoint and the send API.
type fakeFCM struct {
	t      *testing.T
	pub    *rsa.PublicKey
	mu     sync.Mutex
	tokens int
	sent   []map[string]any
	// Next send reply; empty for 200.
	status int
	body   string
}

func (f *fakeFCM) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch r.URL.Path {
	case "/token":
		b, _ := io.ReadAll(r.Body)
		form, _ := url.ParseQuery(string(b))
		parts := strings.Split(form.Get("assertion"), ".")
		if len(parts) != 3 || form.Get("grant_type") != "urn:ietf:params:oauth:grant-type:jwt-bearer" {
			http.Error(w, `{"error":"invalid_grant"}`, 400)
			return
		}
		sig, _ := base64.RawURLEncoding.DecodeString(parts[2])
		sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
		if rsa.VerifyPKCS1v15(f.pub, crypto.SHA256, sum[:], sig) != nil {
			http.Error(w, `{"error":"invalid_grant"}`, 400)
			return
		}
		claims, _ := base64.RawURLEncoding.DecodeString(parts[1])
		var c map[string]any
		json.Unmarshal(claims, &c)
		if c["scope"] != scope || c["iss"] != "bot@p1.iam.gserviceaccount.com" {
			http.Error(w, `{"error":"invalid_scope"}`, 400)
			return
		}
		f.tokens++
		json.NewEncoder(w).Encode(map[string]any{"access_token": "at", "expires_in": 3600})
	case "/v1/projects/p1/messages:send":
		if r.Header.Get("Authorization") != "Bearer at" {
			w.WriteHeader(401)
			return
		}
		var m map[string]any
		json.NewDecoder(r.Body).Decode(&m)
		f.sent = append(f.sent, m)
		if f.status != 0 {
			w.WriteHeader(f.status)
			io.WriteString(w, f.body)
			f.status, f.body = 0, ""
		}
	default:
		w.WriteHeader(404)
	}
}

func newSender(t *testing.T) (*Sender, *fakeFCM) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, _ := x509.MarshalPKCS8PrivateKey(key)
	f := &fakeFCM{t: t, pub: &key.PublicKey}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	sa, _ := json.Marshal(map[string]string{
		"type": "service_account", "project_id": "p1", "private_key_id": "k1",
		"private_key":  string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})),
		"client_email": "bot@p1.iam.gserviceaccount.com", "token_uri": srv.URL + "/token",
	})
	s, err := Parse(sa)
	if err != nil {
		t.Fatal(err)
	}
	s.Endpoint = srv.URL
	return s, f
}

func TestSend(t *testing.T) {
	s, f := newSender(t)
	ctx := context.Background()
	for i := 0; i < 2; i++ {
		if err := s.Send(ctx, Message{Token: "dev1", Data: map[string]string{"kind": "needs_you"}, CollapseKey: "s1"}); err != nil {
			t.Fatal(err)
		}
	}
	if f.tokens != 1 {
		t.Fatalf("access token fetched %d times, want once", f.tokens)
	}
	msg := f.sent[0]["message"].(map[string]any)
	if msg["token"] != "dev1" || msg["data"].(map[string]any)["kind"] != "needs_you" {
		t.Fatalf("message %v", msg)
	}
	if a := msg["android"].(map[string]any); a["priority"] != "high" || a["collapse_key"] != "s1" {
		t.Fatalf("android %v", a)
	}
	// News that can wait does not wake a dozing phone.
	if err := s.Send(ctx, Message{Token: "dev1", Data: map[string]string{"kind": "summary"}, Normal: true}); err != nil {
		t.Fatal(err)
	}
	if a := f.sent[2]["message"].(map[string]any)["android"].(map[string]any); a["priority"] != "normal" {
		t.Fatalf("android %v", a)
	}
}

func TestSendErrors(t *testing.T) {
	s, f := newSender(t)
	ctx := context.Background()
	f.status, f.body = 404, `{"error":{"code":404,"message":"Requested entity was not found.","status":"NOT_FOUND","details":[{"@type":"type.googleapis.com/google.firebase.fcm.v1.FcmError","errorCode":"UNREGISTERED"}]}}`
	if err := s.Send(ctx, Message{Token: "gone"}); !errors.Is(err, ErrBadToken) {
		t.Fatalf("unregistered: %v", err)
	}
	f.status, f.body = 503, `{"error":{"code":503,"message":"try later","status":"UNAVAILABLE"}}`
	if err := s.Send(ctx, Message{Token: "dev1"}); err == nil || errors.Is(err, ErrBadToken) {
		t.Fatalf("unavailable: %v", err)
	}
	// A stale access token is replaced once.
	s.mu.Lock()
	s.access = "stale"
	s.mu.Unlock()
	if err := s.Send(ctx, Message{Token: "dev1"}); err != nil {
		t.Fatal(err)
	}
}
