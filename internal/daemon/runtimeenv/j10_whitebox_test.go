package runtimeenv

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// L2: while a hand-back is held (settling), flushPendingCheckpoint skips,
// but every other session-record write saves s.lastCheckpoint all the
// same: here another steer's cancel (takeSentSteer). The record then has a
// LastSeq past the held hand-back, and a restart connects from there
// (Connect(rec.State.LastSeq)): a crash before finishSettled does not
// replay the hand-back.
func TestJ10HeldHandBackCheckpointSavedByAnotherWrite(t *testing.T) {
	stateDir := filepath.Join(t.TempDir(), "runtime")
	env, err := New(Config{HomeDir: t.TempDir(), StateDir: stateDir})
	if err != nil {
		t.Fatal(err)
	}
	s := &rtSession{
		key: "s_j10", id: "codex:j10-1", ref: runtime.SessionRef{Agent: runtime.KindCodex, NativeID: "j10-1"},
		holderID: "h-j10", cwd: "/tmp",
		// The checkpoint after the held hand-back (seq 7) arrived and waits.
		lastCheckpoint: &runtime.RunnerState{Version: 1, Ref: runtime.SessionRef{Agent: runtime.KindCodex, NativeID: "j10-1"}, HolderID: "h-j10", LastSeq: 9},
		pendingPersist: true,
		settling:       map[string]*runtime.QueueEvent{"qa": {ClientMsgID: "qa", State: runtime.QueueDiscarded}},
		sentSteers:     map[string]sentSteer{"qa": {Text: "A"}, "sb": {Text: "B"}},
	}
	env.flushPendingCheckpoint(s, nil, true)
	if _, err := os.Stat(sessionRecordPath(stateDir, s.key)); err == nil {
		t.Fatal("precondition: flush saved past the hold")
	}
	// Another steer is cancelled meanwhile (the event loop runs on).
	env.requeueUntakenSteer(context.Background(), s, runtime.QueueEvent{ClientMsgID: "sb", State: runtime.QueueCancelled, When: runtime.WhenSteer})
	b, err := os.ReadFile(sessionRecordPath(stateDir, s.key))
	if err != nil {
		// No record at all: with no checkpoint written for this holder yet,
		// the write waits for the next flush (persistSessionStateOpts), so
		// nothing past the held hand-back reached disk. That is the fix;
		// TestJ10FixHeldHandBackKeepsTheWrittenCheckpoint covers a holder
		// with a checkpoint on disk.
		return
	}
	var rec struct {
		State struct {
			LastSeq uint64 `json:"last_seq"`
		} `json:"state"`
	}
	_ = json.Unmarshal(b, &rec)
	var raw map[string]any
	_ = json.Unmarshal(b, &raw)
	t.Logf("record keys %v", keys(raw))
	if rec.State.LastSeq >= 9 || len(b) > 0 {
		t.Fatalf("a session record was saved while a hand-back was held (%d bytes, last_seq %d): a crash now does not replay the hand-back", len(b), rec.State.LastSeq)
	}
}

func keys(m map[string]any) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

// L3: the count still decides when a reload left as many turns as at the
// mark, or more. Marked "sending" at 3 turns (t1 t2 t3, t3 running and
// rewound away), the reload lists t1 t2 and the head's own turn t5 (Codex
// reports no clientId): 3 turns again, s.turns[3:] is empty, and the head
// counts as not taken, so a start without a live holder sends it again.
func TestJ10HeadAfterReloadToTheSameCount(t *testing.T) {
	three := 3
	s := &rtSession{
		// Marked as this build marks it (LastTurnAtSend); an entry without
		// it goes by the count (TestRV11OldHeadMatchesEarlierTurnText).
		queue: []queuedMsg{{ClientMsgID: "qa", Text: "A", State: queueStateSending, TurnsAtSend: &three, LastTurnAtSend: "t3"}},
		turns: []recordedTurn{
			makeRecordedTurn("t1", "t1", "q1"),
			makeRecordedTurn("t2", "t2", "q2"),
			makeRecordedTurn("t5", "t5", "A"), // the head's turn, read back by the reload
		},
	}
	// Taken, or unsure (review 12: the turn in the mark's place may be the
	// mark's last renamed, TestRV12RenamedSlotSameTextTakenUnsent): not
	// "not taken", which sent it again.
	if _, v := headVerdictLocked(s); v == headNotTaken {
		t.Fatalf("verdict %d (taken %d, not taken %d, unsure %d): the head's own turn is in the reloaded turns", v, headTaken, headNotTaken, headUnsure)
	}
}
