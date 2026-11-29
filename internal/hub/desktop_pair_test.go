package hub

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/pairing"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func TestDesktopPair(t *testing.T) {
	hub := newTestHub(t)
	handler := hub.Handler()
	pair := func(code, platform string) *httptest.ResponseRecorder {
		body, err := json.Marshal(pairing.Request{Code: code, Platform: platform})
		if err != nil {
			t.Fatal(err)
		}
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, httptest.NewRequest(http.MethodPost, "/v1/pair", bytes.NewReader(body)))
		return res
	}
	createCode := func(role pb.DeviceRole) string {
		code, err := hub.store.CreatePairCode(role, "fixture", time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		return code
	}
	for _, role := range []pb.DeviceRole{pb.DeviceRole_DEVICE_ROLE_MACHINE, pb.DeviceRole_DEVICE_ROLE_HUBLINK} {
		code := createCode(role)
		if res := pair(code, "desktop"); res.Code != http.StatusForbidden {
			t.Fatalf("desktop redeemed %v: HTTP %d, want 403", role, res.Code)
		}
		if res := pair(code, "cli"); res.Code != http.StatusOK {
			t.Fatalf("desktop refusal consumed %v code: HTTP %d", role, res.Code)
		}
	}
	for _, role := range []pb.DeviceRole{pb.DeviceRole_DEVICE_ROLE_OWNER, pb.DeviceRole_DEVICE_ROLE_LIMITED} {
		res := pair(createCode(role), "desktop")
		if res.Code != http.StatusOK || res.Header().Get("Set-Cookie") != "" {
			t.Fatalf("desktop %v pair: HTTP %d or unexpected cookie", role, res.Code)
		}
		var out pairing.Response
		if err := json.Unmarshal(res.Body.Bytes(), &out); err != nil || out.Token == "" || out.HubID != hub.ID {
			t.Fatal("desktop pairing response lacks its token or hub identity")
		}
		dev, err := hub.store.DeviceByToken(out.Token)
		if err != nil || dev == nil || dev.Role != role || dev.Platform != "desktop" {
			t.Fatal("desktop token did not retain the device role and platform")
		}
	}
}
