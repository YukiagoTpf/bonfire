package runtimeenv_test

// Tests for the joint review 9 fixes.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// An ordinary turn-starting send writes nothing extra to the session
// record; one the agent took as a steer (Steered) is saved before Send
// returns to the caller.
func TestJ9FixOnlySteeredSendsAreSaved(t *testing.T) {
	var savedDuring atomic.Bool
	var r *v4Rig
	r = newV4Rig(t, runtime.KindCodex, func(ad *fakeAdapter) {
		ad.sendFn = func(in runtime.TurnInput) (*runtime.SendResult, error, bool) {
			if slices.Contains(r.savedSentSteers(), in.ClientMsgID) {
				savedDuring.Store(true)
			}
			if in.ClientMsgID == "qs" {
				return &runtime.SendResult{MessageID: "qs", Disposition: runtime.DispositionSteered}, nil, true
			}
			return nil, nil, false
		}
	})
	if _, err := r.send("M", "now_if_idle", "qm"); err != nil {
		t.Fatal(err)
	}
	if savedDuring.Load() || slices.Contains(r.savedSentSteers(), "qm") {
		t.Fatal("an ordinary send was saved as a steer")
	}
	r.turnStart("t1", "qm", "M")
	r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
	r.turnEnd("t1")
	r.waitStatus(pb.HostStatus_HOST_STATUS_DONE)
	if _, err := r.send("S", "now_if_idle", "qs"); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(r.savedSentSteers(), "qs") {
		t.Fatal("a send the agent took as a steer is not in the record")
	}
}

// A record written by the build that kept steer ids only (sent_steers):
// a steer waiting across the upgrade is still known when handed back.
func TestJ9FixLegacySteerIDsLoaded(t *testing.T) {
	r := newV4Rig(t, runtime.KindClaude, nil)
	r.turnStart("t0", "", "work")
	r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
	r.env.Shutdown(r.ctx)
	recs, _ := filepath.Glob(filepath.Join(r.stateDir, "sessions", "*.json"))
	for _, p := range recs {
		b, _ := os.ReadFile(p)
		var m map[string]any
		if json.Unmarshal(b, &m) != nil || m["session_key"] == nil {
			continue
		}
		m["sent_steers"] = map[string]any{"qold": time.Now()}
		b, _ = json.Marshal(m)
		_ = os.WriteFile(p, b, 0o600)
	}
	r.startEnv()
	pushWire(r.h.tr, wireMsg{Type: "queue", ClientMsgID: "qold", State: string(runtime.QueueDiscarded), Text: "old words"})
	r.waitQueued("old words")
}
