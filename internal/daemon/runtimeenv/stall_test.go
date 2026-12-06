package runtimeenv_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

type dropFirstStall struct {
	*recordingUplink
	mu      sync.Mutex
	dropped bool
}

func stallReports(up *recordingUplink) []*pb.DaemonSession {
	var reports []*pb.DaemonSession
	for _, ev := range up.snapshot() {
		reports = append(reports, ev.GetSessionsReport().GetSessions()...)
	}
	return reports
}

func (u *dropFirstStall) Notify(ctx context.Context, ev *pb.Envelope) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	for _, s := range ev.GetSessionsReport().GetSessions() {
		if s.GetStallStep() != 0 && !u.dropped {
			u.dropped = true
			return errors.New("report write failed")
		}
	}
	return u.recordingUplink.Notify(ctx, ev)
}

func TestRuntimeRetriesStallReport(t *testing.T) {
	clock := newFakeClock()
	r := newV4RigClock(t, runtime.KindPi, clock, nil)
	up := &dropFirstStall{recordingUplink: newRecordingUplink()}
	if err := r.env.Attach(r.ctx, up, nil); err != nil {
		t.Fatal(err)
	}
	seq := pushWire(r.h.tr, wireMsg{Type: "turn_start", TurnID: "t1", Prompt: "hello"})
	r.waitUntil("turn start checkpoint", func() bool { return r.h.tr.AckedSeq() >= seq })
	clock.Advance(12 * time.Minute)
	for range 3 {
		r.env.CheckIdleOnce(r.ctx)
	}
	var reports int
	for _, s := range stallReports(up.recordingUplink) {
		if s.GetStallStep() == 1 {
			reports++
		}
	}
	if reports != 1 {
		t.Fatalf("got %d stall reports after a failed write, want 1", reports)
	}
}

func TestRestoredTurnStall(t *testing.T) {
	clock := newFakeClock()
	r := newV4RigClock(t, runtime.KindCodex, clock, nil)
	seq := pushWire(r.h.tr, wireMsg{Type: "turn_start", TurnID: "t1", Prompt: "hello"})
	r.waitUntil("turn start checkpoint", func() bool { return r.h.tr.AckedSeq() >= seq })
	clock.Advance(5 * time.Minute)
	r.restart()
	reattached := clock.Now()
	clock.Advance(12 * time.Minute)
	r.env.CheckIdleOnce(r.ctx)
	reports := stallReports(r.up)
	if len(reports) == 0 || reports[len(reports)-1].GetStalledSinceMs() != reattached.UnixMilli() {
		t.Fatalf("restored silent turn: %v", reports)
	}
	// An empty frame emits only a checkpoint, without any visible item.
	r.holders.latest().liveTr.PushStdoutLine("")
	r.waitUntil("checkpoint cleared restored stall", func() bool {
		got := stallReports(r.up)
		return len(got) == len(reports)+1 && got[len(reports)].GetStallStep() == 0
	})
}

func requireRuntimeStall(t *testing.T, r *v4Rig, step uint32, sinceMs int64) {
	t.Helper()
	reports := stallReports(r.up)
	if len(reports) == 0 {
		t.Fatal("no session report")
	}
	got := reports[len(reports)-1]
	if got.StallStep != step || got.StalledSinceMs != sinceMs {
		t.Fatalf("%s: got stall (%d, %d), want (%d, %d)", got.HostStatus, got.StallStep, got.StalledSinceMs, step, sinceMs)
	}
}

func TestRuntimeStallWaitsForAnswer(t *testing.T) {
	clock := newFakeClock()
	r := newV4RigClock(t, runtime.KindClaude, clock, nil)
	r.turnStart("t1", "", "hello")
	seq := pushWire(r.h.tr, wireMsg{Type: "perm_req", TurnID: "t1", NativeKey: "approval", Tool: "Read"})
	r.waitUntil("permission checkpoint", func() bool { return r.h.tr.AckedSeq() >= seq })
	r.waitStatus(pb.HostStatus_HOST_STATUS_BLOCKED)
	clock.Advance(20 * time.Minute)
	r.env.CheckIdleOnce(r.ctx)
	requireRuntimeStall(t, r, 0, 0)

	answered := clock.Now()
	id := runtime.InteractionID(r.ref.SessionId, r.h.holderID, "approval")
	_, err := r.env.HandleRequest(r.ctx, &pb.Envelope{Body: &pb.Envelope_ResolveInteraction{ResolveInteraction: &pb.ResolveInteraction{
		InteractionId: id,
		Resolution:    &pb.Resolution{Decision: &pb.Resolution_Permission{Permission: &pb.PermissionDecision{OptionId: "opt-once"}}},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
	// Drain the runner's reply checkpoint before advancing fake time.
	seq = r.h.tr.PushStdoutLine("")
	r.waitUntil("reply checkpoint", func() bool { return r.h.tr.AckedSeq() >= seq })
	clock.Advance(12*time.Minute - time.Second)
	r.env.CheckIdleOnce(r.ctx)
	requireRuntimeStall(t, r, 0, 0)
	clock.Advance(time.Second)
	r.env.CheckIdleOnce(r.ctx)
	requireRuntimeStall(t, r, 1, answered.UnixMilli())
}

func TestRuntimeStallWaitsForLastCardToExpire(t *testing.T) {
	clock := newFakeClock()
	r := newV4RigClock(t, runtime.KindCodex, clock, nil)
	start := clock.Now()
	seq := pushWire(r.h.tr, wireMsg{Type: "turn_start", TurnID: "t1", Prompt: "hello"})
	r.waitUntil("turn start checkpoint", func() bool { return r.h.tr.AckedSeq() >= seq })
	clock.Advance(12 * time.Minute)
	r.env.CheckIdleOnce(r.ctx)
	requireRuntimeStall(t, r, 1, start.UnixMilli())

	r.ad.mu.Lock()
	runner := r.ad.activeRunner
	r.ad.mu.Unlock()
	first := clock.Now().Add(10 * time.Minute)
	last := clock.Now().Add(time.Hour)
	runner.emit(runtime.InteractionOpenedEvent{EventMeta: runner.nextMeta("t1"), ID: "question", Kind: runtime.InteractionQuestion, ExpiresAt: &first})
	runner.emit(runtime.InteractionOpenedEvent{EventMeta: runner.nextMeta("t1"), ID: "form", Kind: runtime.InteractionForm, ExpiresAt: &last})
	r.up.waitFor(t, "second card", func(evs []*pb.Envelope) bool {
		for _, ev := range evs {
			if ev.GetInteractionOpened().GetInteraction().GetId() == "form" {
				return true
			}
		}
		return false
	})
	r.waitStatus(pb.HostStatus_HOST_STATUS_BLOCKED)
	requireRuntimeStall(t, r, 0, 0)
	clock.Advance(10 * time.Minute)
	r.env.CheckIdleOnce(r.ctx)
	clock.Advance(40 * time.Minute)
	r.env.CheckIdleOnce(r.ctx)
	requireRuntimeStall(t, r, 0, 0)

	// The last card expires locally, with no runner event to restart the clock.
	clock.Advance(10 * time.Minute)
	r.env.CheckIdleOnce(r.ctx)
	r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
	requireRuntimeStall(t, r, 0, 0)
	clock.Advance(30*time.Minute - time.Second)
	r.env.CheckIdleOnce(r.ctx)
	requireRuntimeStall(t, r, 0, 0)
	clock.Advance(time.Second)
	r.env.CheckIdleOnce(r.ctx)
	requireRuntimeStall(t, r, 2, last.UnixMilli())
}

func TestRunnerStallReports(t *testing.T) {
	for _, kind := range []runtime.Kind{runtime.KindClaude, runtime.KindCodex, runtime.KindPi, runtime.KindAgy, runtime.KindGrok} {
		t.Run(string(kind), func(t *testing.T) {
			clock := newFakeClock()
			r := newV4RigClock(t, kind, clock, nil)
			start := clock.Now()
			seq := pushWire(r.h.tr, wireMsg{Type: "turn_start", TurnID: "t1", Prompt: "hello"})
			r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
			r.waitUntil("turn start checkpoint", func() bool { return r.h.tr.AckedSeq() >= seq })
			before := len(stallReports(r.up))
			clock.Advance(12 * time.Minute)
			r.env.CheckIdleOnce(r.ctx)
			r.env.CheckIdleOnce(r.ctx)
			got := stallReports(r.up)
			if len(got) != before+1 || got[before].GetStallStep() != 1 || got[before].GetStalledSinceMs() != start.UnixMilli() {
				t.Fatalf("after 12 silent minutes: got %v", got[before:])
			}
			seq = pushWire(r.h.tr, wireMsg{Type: "text_delta", TurnID: "t1", Delta: "hello"})
			r.waitUntil("delta checkpoint", func() bool { return r.h.tr.AckedSeq() >= seq })
			got = stallReports(r.up)
			if len(got) != before+2 || got[before+1].GetStallStep() != 0 || got[before+1].GetStalledSinceMs() != 0 {
				t.Fatalf("after runner progress: got %v", got[before+1:])
			}
			clock.Advance(30 * time.Minute)
			r.env.CheckIdleOnce(r.ctx)
			got = stallReports(r.up)
			if len(got) != before+3 || got[before+2].GetStallStep() != 2 {
				t.Fatalf("after second silence: got %v", got[before+2:])
			}
			r.turnEnd("t1")
			r.waitStatus(pb.HostStatus_HOST_STATUS_DONE)
			got = stallReports(r.up)
			if len(got) != before+4 || got[before+3].GetStallStep() != 0 || got[before+3].GetStalledSinceMs() != 0 {
				t.Fatalf("after turn end: got %v", got[before+3:])
			}
		})
	}
}
