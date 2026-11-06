package hub

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/pairing"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func TestClientIPBehindProxy(t *testing.T) {
	th := newTestHub(t)
	s := &server{hub: th.Hub}
	req := func(remote string, header ...string) *http.Request {
		r := httptest.NewRequest("GET", "/v1/health", nil)
		r.RemoteAddr = remote
		for i := 0; i+1 < len(header); i += 2 {
			r.Header.Add(header[i], header[i+1])
		}
		return r
	}
	// Not behind a proxy: the header is anyone's to send.
	if got := s.clientIP(req("127.0.0.1:5000", "CF-Connecting-IP", "198.51.100.7")); got != "127.0.0.1" {
		t.Fatalf("no proxy: %s", got)
	}

	if got := s.scheme(req("127.0.0.1:5000")); got != "http" {
		t.Fatalf("plain HTTP without a proxy: %s", got)
	}

	th.BehindProxy("cf-connecting-ip")
	// The proxy did the TLS: iOS install links must be https.
	if got := s.scheme(req("127.0.0.1:5000")); got != "https" {
		t.Fatalf("behind a proxy: %s", got)
	}
	for _, c := range []struct {
		remote string
		header []string
		want   string
	}{
		{"127.0.0.1:5000", []string{"CF-Connecting-IP", "198.51.100.7"}, "198.51.100.7"},
		{"[::1]:5000", []string{"CF-Connecting-IP", "2001:db8::7"}, "2001:db8::7"},
		{"[::ffff:127.0.0.1]:5000", []string{"CF-Connecting-IP", "::ffff:198.51.100.7"}, "198.51.100.7"},
		// From elsewhere the header is forged.
		{"203.0.113.9:5000", []string{"CF-Connecting-IP", "198.51.100.7"}, "203.0.113.9"},
		{"10.0.0.2:5000", []string{"CF-Connecting-IP", "127.0.0.1"}, "10.0.0.2"},
		// The proxy's own requests, and headers that aren't an address.
		{"127.0.0.1:5000", nil, "127.0.0.1"},
		{"127.0.0.1:5000", []string{"CF-Connecting-IP", "hub.example.com"}, "127.0.0.1"},
	} {
		if got := s.clientIP(req(c.remote, c.header...)); got != c.want {
			t.Errorf("%s %v: %s, want %s", c.remote, c.header, got, c.want)
		}
	}

	// A list: the entry the proxy added is the last.
	th.BehindProxy("X-Forwarded-For")
	if got := s.clientIP(req("127.0.0.1:5000", "X-Forwarded-For", "127.0.0.1, 198.51.100.8", "X-Forwarded-For", "203.0.113.1, 198.51.100.9")); got != "198.51.100.9" {
		t.Fatalf("x-forwarded-for: %s", got)
	}
}

func TestProxyLimitsPerClient(t *testing.T) {
	th := newTestHub(t)
	th.BehindProxy("CF-Connecting-IP")
	srv := httptest.NewServer(th.Handler()) // on loopback, like cloudflared
	defer srv.Close()
	pair := func(client, code string) int {
		t.Helper()
		body, _ := json.Marshal(pairing.Request{Code: code, Platform: "ios"})
		r, _ := http.NewRequest("POST", srv.URL+"/v1/pair", bytes.NewReader(body))
		r.Header.Set("CF-Connecting-IP", client)
		resp, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	for i := 0; i < failsPerIP; i++ {
		if status := pair("198.51.100.66", "wrong"); status != http.StatusUnauthorized {
			t.Fatalf("attempt %d: %d", i, status)
		}
	}
	if status := pair("198.51.100.66", "wrong"); status != http.StatusTooManyRequests {
		t.Fatalf("guesser after %d failures: %d", failsPerIP, status)
	}
	// Someone else behind the same proxy still pairs.
	code, _ := th.store.CreatePairCode(pb.DeviceRole_DEVICE_ROLE_OWNER, "phone", time.Minute)
	if status := pair("203.0.113.20", code); status != http.StatusOK {
		t.Fatalf("other client: %d", status)
	}
}

func TestProxyForgedHeaderCounts(t *testing.T) {
	th := newTestHub(t)
	th.BehindProxy("CF-Connecting-IP")
	h := th.Handler()
	// Straight from outside (a listen address that isn't loopback): a new
	// forged address each time still counts against the real one.
	for i := 0; i <= failsPerIP; i++ {
		r := httptest.NewRequest("POST", "/v1/pair", bytes.NewReader([]byte(`{"code":"wrong"}`)))
		r.RemoteAddr = "203.0.113.9:4000"
		r.Header.Set("CF-Connecting-IP", "198.51.100."+strconv.Itoa(i+1))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		want := http.StatusUnauthorized
		if i == failsPerIP {
			want = http.StatusTooManyRequests
		}
		if w.Code != want {
			t.Fatalf("attempt %d: %d, want %d", i, w.Code, want)
		}
	}
}
