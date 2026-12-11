package daemon

import (
	"testing"
	"time"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func TestF18Rev4RestartDuringFlap(t *testing.T) {
	for _, tc := range []struct {
		name string
		ids  []string
		gap  bool
	}{
		{name: "absent", ids: []string{"y", "y"}},
		{name: "claimed twice", ids: []string{"z", "z"}},
		{name: "unknown identity before restart", ids: []string{"y", "y"}, gap: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRev1Rig(t, nil)
			now := time.Unix(1800000000, 0)
			r.env.now = func() time.Time { return now }
			r.host.instance("server-a")
			r.step(t, "z")
			r.step(t, "z", "w")
			now = now.Add(time.Second)
			r.step(t, "x", "x")
			if s := r.summary(t, "z"); s.GetHostStatus() != pb.HostStatus_HOST_STATUS_PANE_UNVERIFIED {
				t.Fatalf("z was not held during the flap: %v", s)
			}
			now = now.Add(time.Second)
			r.step(t, "z")
			if tc.gap {
				r.host.instance("")
			}
			r.step(t, "z", "w")
			if s := r.summary(t, "z"); s.GetHostStatus() != pb.HostStatus_HOST_STATUS_WORKING {
				t.Fatalf("z did not rebind before restart: %v", s)
			}
			r.host.instance("server-b")
			for i := range 2 {
				r.step(t, tc.ids...)
				s := r.summary(t, "z")
				tr := s.GetTrouble()
				if s.GetHostStatus() != pb.HostStatus_HOST_STATUS_NOT_RUNNING ||
					tr.GetKind() != pb.SessionTroubleKind_SESSION_TROUBLE_KIND_INTERRUPTED || tr.GetBatchId() == "" {
					t.Fatalf("z lost its restart interruption on snapshot %d: %v", i+1, s)
				}
			}
		})
	}
}
