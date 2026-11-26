package runtimeenv_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

func (r *v4Rig) recordSize() int64 {
	recs, _ := filepath.Glob(filepath.Join(r.stateDir, "sessions", "*.json"))
	size := int64(0)
	for _, p := range recs {
		if fi, err := os.Stat(p); err == nil && fi.Size() > size {
			size = fi.Size()
		}
	}
	return size
}

// M2 for the agents that never report QueueCompleted: Pi reports a steer
// it read as QueueStarted (pi/queue.go), Grok and Agy (ACP) report none.
// Their steers stay in sentSteers with their text up to the 256 / 1 MiB
// bound, and the record is rewritten with them on every checkpoint flush.
func TestJ10ReadSteersStayInTheRecordWithoutCompleted(t *testing.T) {
	for _, tc := range []struct {
		kind  runtime.Kind
		state runtime.QueueState // the last word on a steer the agent read
	}{
		{runtime.KindCodex, runtime.QueueCompleted},
		{runtime.KindPi, runtime.QueueStarted},
		{runtime.KindAgy, ""},
	} {
		t.Run(string(tc.kind), func(t *testing.T) {
			r := newV4Rig(t, tc.kind, nil)
			r.turnStart("t0", "", "work")
			r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
			big := strings.Repeat("x", 64<<10)
			for i := range 20 {
				id := fmt.Sprintf("s%02d", i)
				if _, err := r.send(big+id, "steer", id); err != nil {
					t.Fatal(err)
				}
				if tc.state != "" {
					pushWire(r.h.tr, wireMsg{Type: "queue", ClientMsgID: id, State: string(runtime.QueueQueued)})
					pushWire(r.h.tr, wireMsg{Type: "queue", ClientMsgID: id, State: string(tc.state)})
				}
			}
			r.turnEnd("t0")
			r.waitStatus(pb.HostStatus_HOST_STATUS_DONE)
			time.Sleep(1500 * time.Millisecond) // a checkpoint flush
			got := r.savedSentSteers()
			t.Logf("%s: %d read steers kept, record %d bytes", tc.kind, len(got), r.recordSize())
			if len(got) > 0 {
				t.Fatalf("%d steers the agent read still in the session record (%d bytes on disk)", len(got), r.recordSize())
			}
		})
	}
}

// M3: an Interrupt with no turn to stop is refused, yet it has already
// cancelled the reload (interrupt cancels s.reloadCancel before
// runner.Interrupt). With a slow transcript read the user gets "被打断" and
// the pre-rewrite conversation although nothing was interrupted.
func TestJ10CodexRefusedInterruptEndsTheReload(t *testing.T) {
	r := newJ10rig(t)
	for _, q := range []string{"q1", "q2"} {
		if _, err := r.send(q, "", "c-"+q); err != nil {
			t.Fatal(err)
		}
		r.mustUntil(q+" done", func() bool { return r.countText("A:"+q) >= 1 && r.status() == pb.HostStatus_HOST_STATUS_DONE })
	}
	reading := make(chan struct{}, 4)
	r.srv.beforeList = func(ctx context.Context) {
		reading <- struct{}{}
		select {
		case <-ctx.Done():
		case <-time.After(3 * time.Second): // slow, within reloadTimeout
		}
	}
	if err := r.rewindTo("q2"); err != nil {
		t.Fatal(err)
	}
	<-reading
	ierr := r.interrupt()
	t.Logf("interrupt: %v", ierr)
	r.waitUntil("reload over", 8*time.Second, func() bool {
		for _, n := range r.notices() {
			if strings.Contains(n, "被打断") {
				return true
			}
		}
		return slices.Equal(prompts(r.up.snapshot(), r.sid(), true), []string{"q1"})
	})
	t.Log(r.report(t))
	if ierr != nil {
		for _, n := range r.notices() {
			if strings.Contains(n, "被打断") {
				t.Fatalf("the interrupt was refused (%v), but the reload was cut: %v", ierr, r.notices())
			}
		}
	}
}
