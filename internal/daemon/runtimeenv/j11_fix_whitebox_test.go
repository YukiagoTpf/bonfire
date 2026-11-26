package runtimeenv

// White-box tests for the review 11 fixes.

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// The place of the mark's last turn decides even at the first turn: the
// same turn there means the count holds, another one there may be the
// head's.
func TestJ11FixHeadAfterOneTurn(t *testing.T) {
	one := 1
	for _, c := range []struct {
		name string
		last string
		want int
	}{{"same turn", "t1", headNotTaken}, {"another turn", "t0", headTaken}} {
		s := &rtSession{
			queue: []queuedMsg{{ClientMsgID: "qa", Text: "A", State: queueStateSending, TurnsAtSend: &one, LastTurnAtSend: c.last}},
			turns: []recordedTurn{makeRecordedTurn("t1", "t1", "A")},
		}
		if _, v := headVerdictLocked(s); v != c.want {
			t.Fatalf("%s: verdict %d, want %d", c.name, v, c.want)
		}
	}
}

// The agent's later word that it read a steer it handed back takes the
// entry queued again for it out, but not one being sent, not an entry
// that is no steer, and a hand-back still held is dropped the same.
func TestJ11FixLateTakeOfAHandedBackSteer(t *testing.T) {
	env, err := New(Config{HomeDir: t.TempDir(), StateDir: filepath.Join(t.TempDir(), "runtime")})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	s := &rtSession{
		key: "s_j11", id: "pi:j11", ref: runtime.SessionRef{Agent: runtime.KindPi, NativeID: "j11"}, cwd: "/tmp",
		queue: []queuedMsg{
			{ClientMsgID: "qs", Text: "S", Steer: true, State: queueStateQueued},
			{ClientMsgID: "qn", Text: "N", State: queueStateQueued},
			{ClientMsgID: "qf", Text: "F", Steer: true, State: queueStateQueued},
			{ClientMsgID: "qx", Text: "X", Steer: true, State: queueStateSending},
		},
		steerInFlight: "qf",
	}
	for _, id := range []string{"qs", "qn", "qf", "qx"} {
		env.takeLateSteer(ctx, s, id)
	}
	var left []string
	for _, q := range s.queue {
		left = append(left, q.ClientMsgID)
	}
	if len(left) != 3 || left[0] != "qn" || left[1] != "qf" || left[2] != "qx" {
		t.Fatalf("queue after the late takes: %v", left)
	}
	// Held: its send took the entry out, the hand-back waits.
	s.queue = nil
	s.steerInFlight = ""
	s.settling = map[string]*runtime.QueueEvent{"qh": {ClientMsgID: "qh", State: runtime.QueueDiscarded, Text: "H"}}
	s.sentSteers = map[string]sentSteer{"qh": {Text: "H"}}
	env.takeLateSteer(ctx, s, "qh")
	env.finishSettled(ctx, s, queuedMsg{ClientMsgID: "qh", Text: "H", Steer: true})
	if len(s.queue) != 0 {
		t.Fatalf("a hand-back the agent took back is queued: %v", s.queue)
	}
}
