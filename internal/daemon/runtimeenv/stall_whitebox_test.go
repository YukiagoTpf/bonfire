package runtimeenv

import (
	"testing"
	"time"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/stall"
)

func TestRuntimeStallChecksEachSessionForInteractions(t *testing.T) {
	start := time.Unix(1000, 0)
	e := &Env{
		now:          func() time.Time { return start.Add(20 * time.Minute) },
		sessions:     map[string]*rtSession{},
		interactions: map[string]*pendingInteraction{"card": {sessionID: "answering", state: ixResolving}},
	}
	for _, id := range []string{"answering", "blocked", "running"} {
		s := &rtSession{id: id, runner: &wbRunner{}, turnActive: true, hostStatus: pb.HostStatus_HOST_STATUS_WORKING, stall: stall.New(nil)}
		s.stall.TurnStarted(start)
		e.sessions[id] = s
	}
	// A send can set WORKING while its card is still resolving. A host can
	// also be BLOCKED between a card's removal and the turn-end report.
	e.sessions["blocked"].hostStatus = pb.HostStatus_HOST_STATUS_BLOCKED
	e.CheckIdleOnce(t.Context())
	for id, want := range map[string]uint32{"answering": 0, "blocked": 0, "running": 1} {
		if _, got := e.sessions[id].stall.State(); got != want {
			t.Errorf("%s: got step %d, want %d", id, got, want)
		}
	}
}

func TestReloadedTurnDeliversInteractionClose(t *testing.T) {
	var e Env
	s := &rtSession{reloadedTurns: map[string]bool{"t:t1": true}}
	meta := runtime.EventMeta{TurnID: "t1"}
	if !e.skipReloadedEvent(s, runtime.TurnStartedEvent{EventMeta: meta}) {
		t.Fatal("expected to skip the turn already in history")
	}
	if e.skipReloadedEvent(s, runtime.InteractionClosedEvent{EventMeta: meta, ID: "card", Reason: runtime.IxResolved}) {
		t.Fatal("discarded the live close of a card in a reloaded turn")
	}
}
