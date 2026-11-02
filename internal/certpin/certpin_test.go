package certpin

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestClientTrustsOnlyThePinned(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok")) }))
	defer srv.Close()
	pin := Of(srv.Certificate().Raw)
	if !Valid(pin) {
		t.Fatalf("pin %q", pin)
	}
	resp, err := Client(pin).Get(srv.URL)
	if err != nil {
		t.Fatalf("pinned: %v", err)
	}
	resp.Body.Close()

	other := "sha256:" + strings.Repeat("0", 64)
	if _, err := Client(other).Get(srv.URL); err == nil || !strings.Contains(err.Error(), "not the one it was paired with") {
		t.Fatalf("another pin: %v", err)
	}
	// Without a pin the self-signed certificate is not trusted at all.
	if _, err := Client("").Get(srv.URL); err == nil {
		t.Fatal("trusted a self-signed certificate without a pin")
	}
}

func TestValid(t *testing.T) {
	for _, s := range []string{"", "sha256:", "sha256:xyz", "md5:" + strings.Repeat("a", 64), "sha256:" + strings.Repeat("a", 63)} {
		if Valid(s) {
			t.Errorf("%q is not a pin", s)
		}
	}
}
