package runtimeenv

// Review rtenv-11 white-box repros.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// A head left "sending" by a build without last_turn_at_send (the upgrade
// itself is the restart): its text equals an earlier turn's ("继续"), no
// turn came after the mark. The old build's count said not taken; now the
// text decides over all turns and the head is dropped as taken.
func TestRV11OldHeadMatchesEarlierTurnText(t *testing.T) {
	two := 2
	s := &rtSession{
		queue: []queuedMsg{{ClientMsgID: "qa", Text: "继续", State: queueStateSending, TurnsAtSend: &two}},
		turns: []recordedTurn{
			makeRecordedTurn("t1", "t1", "继续"),
			makeRecordedTurn("t2", "t2", "q2"),
		},
	}
	if _, v := headVerdictLocked(s); v != headNotTaken {
		t.Fatalf("verdict %d (taken %d, not taken %d, unsure %d): no turn after the mark, yet an earlier same-text turn decides", v, headTaken, headNotTaken, headUnsure)
	}
}

// The same with a reload whose turn ids differ from the live ones (ACP, Pi:
// live ids random, history ids "h:..."): an earlier same-text turn counts.
func TestRV11ReloadedIDsHeadMatchesEarlierTurnText(t *testing.T) {
	two := 2
	s := &rtSession{
		queue: []queuedMsg{{ClientMsgID: "qa", Text: "继续", State: queueStateSending, TurnsAtSend: &two, LastTurnAtSend: "live-2"}},
		turns: []recordedTurn{
			makeRecordedTurn("h:1", "h:1", "继续"),
			makeRecordedTurn("h:2", "h:2", "q2"),
		},
	}
	_, v := headVerdictLocked(s)
	t.Logf("verdict %d (taken %d, not taken %d, unsure %d)", v, headTaken, headNotTaken, headUnsure)
	if v == headTaken {
		t.Fatalf("an earlier same-text turn makes the head taken; it is dropped unsent")
	}
}

// A final-state write (idle release, restart, close) while a hand-back is
// held: persistSessionStateErr returns nil, the record keeps the older
// last_seq, and the caller then CommitAck(finalSeq) past what is on disk
// (H4: Ack never exceeds the persisted LastSeq).
func TestRV11HeldFinalPersistReportsSuccessUnwritten(t *testing.T) {
	stateDir := filepath.Join(t.TempDir(), "runtime")
	env, err := New(Config{HomeDir: t.TempDir(), StateDir: stateDir})
	if err != nil {
		t.Fatal(err)
	}
	ref := runtime.SessionRef{Agent: runtime.KindCodex, NativeID: "rv11"}
	s := &rtSession{
		key: "s_rv11", id: "codex:rv11", ref: ref, holderID: "h-rv11", cwd: "/tmp",
		lastCheckpoint: &runtime.RunnerState{Version: 1, Ref: ref, HolderID: "h-rv11", LastSeq: 5},
		pendingPersist: true,
	}
	env.flushPendingCheckpoint(s, nil, true)
	env.mu.Lock()
	s.settling = map[string]*runtime.QueueEvent{"qa": {ClientMsgID: "qa", State: runtime.QueueDiscarded}}
	s.sleeping = true
	st := env.buildDurableStateLocked(s)
	st.LastSeq = 20 // finalSeq
	env.mu.Unlock()
	perr := env.persistSessionStateErr(s, st)
	b, _ := os.ReadFile(sessionRecordPath(stateDir, s.key))
	var rec struct {
		State struct {
			LastSeq uint64 `json:"last_seq"`
		} `json:"state"`
	}
	_ = json.Unmarshal(b, &rec)
	if perr == nil && rec.State.LastSeq < 20 {
		t.Fatalf("persist reported success, disk last_seq %d < 20: the caller acks 20", rec.State.LastSeq)
	}
}
