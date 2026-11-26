package runtimeenv

// White-box tests for the review 11 fixes.

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// The place of the mark's last turn decides even at the first turn: the
// same turn there means the count holds; another one there leaves it
// unsure, and one after it with the head's words is the head's.
func TestJ11FixHeadAfterOneTurn(t *testing.T) {
	one := 1
	for _, c := range []struct {
		name, last string
		prompts    []string
		want       int
	}{
		{"same turn", "t1", []string{"A"}, headNotTaken},
		{"another turn with its words", "t0", []string{"A"}, headUnsure},
		{"another turn, other words", "t0", []string{"B"}, headUnsure},
		{"its words after another turn", "t0", []string{"B", "A"}, headTaken},
	} {
		var turns []recordedTurn
		for i, p := range c.prompts {
			id := "t" + string(rune('1'+i))
			turns = append(turns, makeRecordedTurn(id, id, p))
		}
		s := &rtSession{
			queue: []queuedMsg{{ClientMsgID: "qa", Text: "A", State: queueStateSending, TurnsAtSend: &one, LastTurnAtSend: c.last}},
			turns: turns,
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

// A steer of attachments only loses them at a turn end too.
func TestJ11FixTurnEndDropsAttachmentsOnlySteers(t *testing.T) {
	s := &rtSession{sentSteers: map[string]sentSteer{"qa": {Attachments: []runtime.Attachment{{BlobID: "b1", Name: "a.png"}}}}}
	dropSteerWordsLocked(s)
	if v, ok := s.sentSteers["qa"]; !ok || len(v.Attachments) != 0 {
		t.Fatalf("after the turn end: %v %v", v, ok)
	}
}

// While a hand-back is held, a record write keeps the checkpoint on disk
// but the session's options as they are now.
func TestJ11FixHeldWriteKeepsTheCurrentOptions(t *testing.T) {
	stateDir := filepath.Join(t.TempDir(), "runtime")
	env, err := New(Config{HomeDir: t.TempDir(), StateDir: stateDir})
	if err != nil {
		t.Fatal(err)
	}
	ref := runtime.SessionRef{Agent: runtime.KindCodex, NativeID: "j11-o"}
	s := &rtSession{
		key: "s_j11o", id: "codex:j11-o", ref: ref, holderID: "h-j11", cwd: "/tmp",
		options:        runtime.SessionOptions{Model: "m-old"},
		lastCheckpoint: &runtime.RunnerState{Version: 1, Ref: ref, HolderID: "h-j11", LastSeq: 5},
		pendingPersist: true,
	}
	env.flushPendingCheckpoint(s, nil, true)
	env.mu.Lock()
	s.settling = map[string]*runtime.QueueEvent{"qa": {ClientMsgID: "qa", State: runtime.QueueDiscarded}}
	s.lastCheckpoint = &runtime.RunnerState{Version: 1, Ref: ref, HolderID: "h-j11", LastSeq: 9}
	s.options = runtime.SessionOptions{Model: "m-new"}
	env.mu.Unlock()
	env.saveSentSteers(s)
	b, err := os.ReadFile(sessionRecordPath(stateDir, s.key))
	if err != nil {
		t.Fatal(err)
	}
	var rec struct {
		State struct {
			LastSeq uint64                 `json:"last_seq"`
			Options runtime.SessionOptions `json:"options"`
		} `json:"state"`
	}
	if err := json.Unmarshal(b, &rec); err != nil {
		t.Fatal(err)
	}
	if rec.State.LastSeq != 5 || rec.State.Options.Model != "m-new" {
		t.Fatalf("held write: last_seq %d, model %q", rec.State.LastSeq, rec.State.Options.Model)
	}
}

// With no checkpoint of this holder on disk yet, a write while a hand-back
// is held waits, and says so: its caller must not ack.
func TestJ11FixHeldWriteThatWaitsIsNoSuccess(t *testing.T) {
	stateDir := filepath.Join(t.TempDir(), "runtime")
	env, err := New(Config{HomeDir: t.TempDir(), StateDir: stateDir})
	if err != nil {
		t.Fatal(err)
	}
	ref := runtime.SessionRef{Agent: runtime.KindCodex, NativeID: "j11-w"}
	s := &rtSession{
		key: "s_j11w", id: "codex:j11-w", ref: ref, holderID: "h-j11", cwd: "/tmp",
		lastCheckpoint: &runtime.RunnerState{Version: 1, Ref: ref, HolderID: "h-j11", LastSeq: 20},
		settling:       map[string]*runtime.QueueEvent{"qa": {ClientMsgID: "qa", State: runtime.QueueDiscarded}},
	}
	env.mu.Lock()
	st := env.buildDurableStateLocked(s)
	env.mu.Unlock()
	if err := env.persistSessionStateErr(s, st); err == nil {
		t.Fatal("a write that waited reported success")
	}
	if _, err := os.Stat(sessionRecordPath(stateDir, s.key)); err == nil {
		t.Fatal("a record was written past the held hand-back")
	}
	if !s.pendingPersist {
		t.Fatal("the write that waited is not pending")
	}
}
