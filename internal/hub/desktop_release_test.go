package hub

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/dist"
	"github.com/YukiagoTpf/bonfire/internal/dist/disttest"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func TestDesktopReleases(t *testing.T) {
	s := newAppTestServer(t)
	owner := s.tokens[pb.DeviceRole_DEVICE_ROLE_OWNER]
	code, err := s.hub.store.CreatePairCode(pb.DeviceRole_DEVICE_ROLE_LIMITED, "desktop", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	_, desktop, err := s.hub.store.RedeemPairCode(code, "desktop")
	if err != nil {
		t.Fatal(err)
	}
	pkg := []byte("installer")
	manifest := []byte(`{"version":"v23","build":23,"commit":"abc1234","desktop_version":"0.4.2"}`)
	key := disttest.Key(t)
	for _, platform := range dist.DesktopPlatforms {
		file := dist.PlatformFile(platform)
		sums, sig := disttest.Signed(key, map[string][]byte{file: pkg, "dist.json": manifest})
		meta := func() map[string]any {
			return map[string]any{"platform": platform, "build": 23, "version": "0.4.2", "commit": "abc1234",
				"sums": sums, "sums_sig": sig, "dist_manifest": manifest}
		}
		s.hub.AllowDaemonUploads(false)
		if status, b := s.publish(t, owner, meta(), pkg); status != http.StatusForbidden {
			t.Fatalf("%s uploaded with uploads off: %d %s", platform, status, b)
		}
		s.hub.AllowDaemonUploads(true)
		if status, b := s.publish(t, desktop, meta(), pkg); status != http.StatusForbidden {
			t.Fatalf("%s uploaded by limited device: %d %s", platform, status, b)
		}

		unsigned, relabeled, changedManifest := meta(), meta(), meta()
		delete(unsigned, "sums_sig")
		relabeled["build"] = 24
		changedManifest["dist_manifest"] = []byte(`{"build":23,"desktop_version":"0.4.2"}`)
		for _, bad := range []map[string]any{unsigned, relabeled, changedManifest} {
			if status, b := s.publish(t, owner, bad, pkg); status != http.StatusBadRequest {
				t.Fatalf("%s uploaded invalid release: %d %s", platform, status, b)
			}
		}
		if status, b := s.publish(t, owner, meta(), []byte("different installer")); status != http.StatusBadRequest {
			t.Fatalf("%s uploaded mismatched package: %d %s", platform, status, b)
		}
		if status, b := s.publish(t, owner, meta(), pkg); status != http.StatusCreated {
			t.Fatalf("publishing %s: %d %s", platform, status, b)
		}
		for _, token := range []string{desktop, owner, s.tokens[pb.DeviceRole_DEVICE_ROLE_MACHINE]} {
			resp, b := s.do(t, "GET", "/v1/app/latest?platform="+platform, token, nil, nil)
			var rel Release
			if err := json.Unmarshal(b, &rel); resp.StatusCode != http.StatusOK || err != nil || rel.Build != 23 ||
				!bytes.Equal(rel.Sums, sums) || !bytes.Equal(rel.SumsSig, sig) || !bytes.Equal(rel.DistManifest, manifest) {
				t.Fatalf("%s latest: %d %s", platform, resp.StatusCode, b)
			}
			resp, b = s.do(t, "GET", "/v1/app/"+platform+"/23/package", token, nil, nil)
			if resp.StatusCode != http.StatusOK || !bytes.Equal(b, pkg) || !strings.Contains(resp.Header.Get("Content-Disposition"), file) {
				t.Fatalf("%s package: %d %v", platform, resp.StatusCode, resp.Header)
			}
		}
	}
}
