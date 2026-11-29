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

func limiterPair(t *testing.T, h http.Handler, ip, body string) int {
	t.Helper()
	r := httptest.NewRequest("POST", "/v1/pair", bytes.NewReader([]byte(body)))
	r.RemoteAddr = "127.0.0.1:1"
	r.Header.Set("CF-Connecting-IP", ip)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w.Code
}

func limiterCodeJSON(code string) string {
	b, _ := json.Marshal(pairing.Request{Code: code, Platform: "ios"})
	return string(b)
}

// One source flooding unauthenticated/malformed pairings must not 429 everyone.
func TestLimiterMalformedFloodDoesNotLockOthers(t *testing.T) {
	th := newTestHub(t)
	th.BehindProxy("CF-Connecting-IP")
	h := th.Handler()
	for i := 0; i < failsGlobal; i++ {
		ip := "198.51.100." + strconv.Itoa(i+1)
		if status := limiterPair(t, h, ip, `{`); status != http.StatusBadRequest {
			t.Fatalf("malformed from %s: %d", ip, status)
		}
	}
	code, _ := th.store.CreatePairCode(pb.DeviceRole_DEVICE_ROLE_OWNER, "phone", time.Minute)
	if status := limiterPair(t, h, "203.0.113.20", limiterCodeJSON(code)); status != http.StatusOK {
		t.Fatalf("another address after a malformed flood: %d", status)
	}
}

// Distributed guesses still trip the global guard, but an address that
// already authenticated in this window keeps working.
func TestLimiterGuessFloodSparesRecentAuth(t *testing.T) {
	th := newTestHub(t)
	th.BehindProxy("CF-Connecting-IP")
	h := th.Handler()
	code, _ := th.store.CreatePairCode(pb.DeviceRole_DEVICE_ROLE_OWNER, "phone", time.Minute)
	if status := limiterPair(t, h, "203.0.113.20", limiterCodeJSON(code)); status != http.StatusOK {
		t.Fatalf("prior auth: %d", status)
	}
	for i := 0; i < failsGlobal; i++ {
		ip := "198.51.100." + strconv.Itoa(i+1)
		if status := limiterPair(t, h, ip, limiterCodeJSON("guess"+strconv.Itoa(i))); status != http.StatusUnauthorized {
			t.Fatalf("guess from %s: %d", ip, status)
		}
	}
	code, _ = th.store.CreatePairCode(pb.DeviceRole_DEVICE_ROLE_OWNER, "phone", time.Minute)
	if status := limiterPair(t, h, "203.0.113.20", limiterCodeJSON(code)); status != http.StatusOK {
		t.Fatalf("recently-good address under a guess flood: %d", status)
	}
	code, _ = th.store.CreatePairCode(pb.DeviceRole_DEVICE_ROLE_OWNER, "phone", time.Minute)
	if status := limiterPair(t, h, "203.0.113.30", limiterCodeJSON(code)); status != http.StatusTooManyRequests {
		t.Fatalf("unknown address under a guess flood: %d", status)
	}
}

func TestLimiterPerIPStillLocks(t *testing.T) {
	th := newTestHub(t)
	th.BehindProxy("CF-Connecting-IP")
	h := th.Handler()
	for i := 0; i < failsPerIP; i++ {
		if status := limiterPair(t, h, "198.51.100.66", limiterCodeJSON("wrong")); status != http.StatusUnauthorized {
			t.Fatalf("attempt %d: %d", i, status)
		}
	}
	if status := limiterPair(t, h, "198.51.100.66", limiterCodeJSON("wrong")); status != http.StatusTooManyRequests {
		t.Fatalf("same address after %d failures: %d", failsPerIP, status)
	}
	code, _ := th.store.CreatePairCode(pb.DeviceRole_DEVICE_ROLE_OWNER, "phone", time.Minute)
	if status := limiterPair(t, h, "203.0.113.20", limiterCodeJSON(code)); status != http.StatusOK {
		t.Fatalf("other address: %d", status)
	}
}
