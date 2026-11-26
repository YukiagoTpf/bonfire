package runtimeenv

// White-box tests for the joint review 10 fixes.

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// While a hand-back is held, a session-record write for anything else (a
// steer cancelled meanwhile) keeps the checkpoint last written; once the
// hand-back is handled the newer one goes out.
func TestJ10FixHeldHandBackKeepsTheWrittenCheckpoint(t *testing.T) {
	stateDir := filepath.Join(t.TempDir(), "runtime")
	env, err := New(Config{HomeDir: t.TempDir(), StateDir: stateDir})
	if err != nil {
		t.Fatal(err)
	}
	ref := runtime.SessionRef{Agent: runtime.KindCodex, NativeID: "j10-2"}
	s := &rtSession{
		key: "s_j10f", id: "codex:j10-2", ref: ref, holderID: "h-j10", cwd: "/tmp",
		lastCheckpoint: &runtime.RunnerState{Version: 1, Ref: ref, HolderID: "h-j10", LastSeq: 5, AdapterState: json.RawMessage(`{"at":5}`)},
		pendingPersist: true,
		sentSteers:     map[string]sentSteer{"qa": {Text: "A"}, "sb": {Text: "B"}},
	}
	env.flushPendingCheckpoint(s, nil, true)
	type record struct {
		State struct {
			LastSeq      uint64          `json:"last_seq"`
			AdapterState json.RawMessage `json:"adapter_state"`
		} `json:"state"`
		SentSteers map[string]json.RawMessage `json:"steers_sent"`
	}
	read := func() record {
		t.Helper()
		b, err := os.ReadFile(sessionRecordPath(stateDir, s.key))
		if err != nil {
			t.Fatal(err)
		}
		var rec record
		if err := json.Unmarshal(b, &rec); err != nil {
			t.Fatal(err)
		}
		return rec
	}
	if rec := read(); rec.State.LastSeq != 5 {
		t.Fatalf("first flush: last_seq %d", rec.State.LastSeq)
	}
	// The hand-back of qa is held; the checkpoint after it (seq 9) waits.
	env.mu.Lock()
	s.settling = map[string]*runtime.QueueEvent{"qa": {ClientMsgID: "qa", State: runtime.QueueDiscarded}}
	s.lastCheckpoint = &runtime.RunnerState{Version: 1, Ref: ref, HolderID: "h-j10", LastSeq: 9, AdapterState: json.RawMessage(`{"at":9}`)}
	s.pendingPersist = true
	env.mu.Unlock()
	env.requeueUntakenSteer(context.Background(), s, runtime.QueueEvent{ClientMsgID: "sb", State: runtime.QueueCancelled, When: runtime.WhenSteer})
	env.saveSentSteers(s)
	rec := read()
	if rec.State.LastSeq != 5 || string(rec.State.AdapterState) != `{"at":5}` {
		t.Fatalf("held: last_seq %d adapter state %s, want the written 5", rec.State.LastSeq, rec.State.AdapterState)
	}
	if _, ok := rec.SentSteers["sb"]; ok {
		t.Fatal("the cancelled steer is still in the record")
	}
	env.mu.Lock()
	s.settling["qa"] = nil
	env.mu.Unlock()
	env.flushPendingCheckpoint(s, nil, true)
	if rec := read(); rec.State.LastSeq != 9 {
		t.Fatalf("after the hold: last_seq %d, want 9", rec.State.LastSeq)
	}
}
