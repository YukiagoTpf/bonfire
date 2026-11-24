package runtimeenv_test

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/daemon/runtimeenv"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// --- 13-claude.md #2: TurnRef.Prompt & Skip Resolution (incl. Pi-style empty NativeAnchor) ---

func TestV3TurnRefPromptAndSkipResolution(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	stateDir := filepath.Join(tmp, "runtime")
	holders := newFakeHolderManager()

	// Pi-style adapter: NativeAnchor is always empty, ForkFromTurn + RewindConversation enabled.
	piAd := newFakeAdapter(runtime.KindPi)
	piAd.caps.ForkFromTurn = true
	piAd.caps.RewindConversation = true

	newEnv := func() *runtimeenv.Env {
		env, err := runtimeenv.New(runtimeenv.Config{
			HomeDir:  tmp,
			StateDir: stateDir,
			Holders:  holders,
			Adapters: []runtime.Adapter{piAd},
		})
		if err != nil {
			t.Fatal(err)
		}
		return env
	}

	env1 := newEnv()
	if err := env1.Start(ctx); err != nil {
		t.Fatal(err)
	}
	up1 := newRecordingUplink()
	if err := env1.Attach(ctx, up1, nil); err != nil {
		t.Fatal(err)
	}

	rep, err := env1.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{
			EnvId:    "runtime",
			Cwd:      tmp,
			Launcher: "pi",
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	sid := rep.GetSessionSummary().GetRef().GetSessionId()
	ref := &pb.SessionRef{EnvId: "runtime", SessionId: sid}
	h := holders.latest()

	// Emit 4 turns with empty NativeAnchor (Pi style), including repeated identical prompts.
	turns := []struct {
		id     string
		prompt string
	}{
		{"t1", "fix the flaky test"},
		{"t2", "run go test"},
		{"t3", "fix the flaky test"},
		{"t4", "fix the flaky test"},
	}
	for _, tr := range turns {
		pushWire(h.tr, wireMsg{Type: "turn_start", TurnID: tr.id, Prompt: tr.prompt})
		pushWire(h.tr, wireMsg{Type: "turn_end", TurnID: tr.id, Status: "completed"})
	}
	up1.waitFor(t, "all 4 turns observed", func(evs []*pb.Envelope) bool {
		seen := 0
		for _, ev := range evs {
			for _, it := range ev.GetItemsReport().GetItems() {
				if it.Kind == pb.ItemKind_ITEM_KIND_TEXT && it.Role == pb.Role_ROLE_USER {
					seen++
				}
			}
		}
		return seen >= 4
	})

	// 1. Rewind with only TurnID="t3" -> Prompt="fix the flaky test", Skip=1 (1 later turn t4 has same prompt; DryRun preserves turns).
	if _, err := env1.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_Rewind{Rewind: &pb.Rewind{
			Session: ref,
			TurnId:  "t3",
			DryRun:  true,
		}},
	}); err != nil {
		t.Fatalf("Rewind(t3, dry_run): %v", err)
	}
	// 2. Rewind with only TurnID="t1" -> Prompt="fix the flaky test", Skip=2 (2 later turns t3, t4 have same prompt).
	if _, err := env1.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_Rewind{Rewind: &pb.Rewind{
			Session: ref,
			TurnId:  "t1",
			DryRun:  true,
		}},
	}); err != nil {
		t.Fatalf("Rewind(t1, dry_run): %v", err)
	}
	// 3. Rewind with only TurnID="t2" -> Prompt="run go test", Skip=0.
	if _, err := env1.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_Rewind{Rewind: &pb.Rewind{
			Session: ref,
			TurnId:  "t2",
			DryRun:  true,
		}},
	}); err != nil {
		t.Fatalf("Rewind(t2, dry_run): %v", err)
	}

	piAd.mu.Lock()
	rReqs := slices.Clone(piAd.rewindReqs)
	piAd.mu.Unlock()
	if len(rReqs) != 3 {
		t.Fatalf("rewindReqs len = %d, want 3", len(rReqs))
	}
	if rReqs[0].Target.TurnID != "t3" || rReqs[0].Target.Anchor != "" || rReqs[0].Target.Prompt != "fix the flaky test" || rReqs[0].Target.Skip != 1 {
		t.Fatalf("Rewind(t3) target = %+v, want Prompt=%q Skip=1 Anchor=\"\"", rReqs[0].Target, "fix the flaky test")
	}
	if rReqs[1].Target.TurnID != "t1" || rReqs[1].Target.Prompt != "fix the flaky test" || rReqs[1].Target.Skip != 2 {
		t.Fatalf("Rewind(t1) target = %+v, want Prompt=%q Skip=2", rReqs[1].Target, "fix the flaky test")
	}
	if rReqs[2].Target.TurnID != "t2" || rReqs[2].Target.Prompt != "run go test" || rReqs[2].Target.Skip != 0 {
		t.Fatalf("Rewind(t2) target = %+v, want Prompt=%q Skip=0", rReqs[2].Target, "run go test")
	}

	// 4. ForkSession with only TurnID="t4" (newest) -> Prompt="fix the flaky test", Skip=0.
	forkRep, err := env1.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_ForkSession{ForkSession: &pb.ForkSession{
			Session: ref,
			TurnId:  "t4",
		}},
	})
	if err != nil {
		t.Fatalf("ForkSession(t4): %v", err)
	}
	forkedRef := forkRep.GetSessionSummary().GetRef()
	piAd.mu.Lock()
	fRefs := slices.Clone(piAd.forkRefs)
	piAd.mu.Unlock()
	if len(fRefs) != 1 || fRefs[0].TurnID != "t4" || fRefs[0].Anchor != "" || fRefs[0].Prompt != "fix the flaky test" || fRefs[0].Skip != 0 {
		t.Fatalf("Fork(t4) ref = %+v, want Prompt=%q Skip=0 Anchor=\"\"", fRefs, "fix the flaky test")
	}

	// Forked session inherits turns up through t4 inclusive so Rewind(t3) works on it too.
	if _, err := env1.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_Rewind{Rewind: &pb.Rewind{
			Session: forkedRef,
			TurnId:  "t3",
			DryRun:  true,
		}},
	}); err != nil {
		t.Fatalf("Rewind(t3) on forked session: %v", err)
	}
	piAd.mu.Lock()
	lastRewind := piAd.rewindReqs[len(piAd.rewindReqs)-1]
	rewindCallsBefore := piAd.rewindCount
	forkCallsBefore := piAd.forkCount
	piAd.mu.Unlock()
	if lastRewind.Target.Prompt != "fix the flaky test" || lastRewind.Target.Skip != 1 {
		t.Fatalf("forked session Rewind(t3) target = %+v, want Prompt=%q Skip=1", lastRewind.Target, "fix the flaky test")
	}

	// 5. Missing TurnID / Anchor MUST immediately return CodeNotFound WITHOUT calling adapter!
	for name, req := range map[string]*pb.Envelope{
		"rewind_missing_turn_id": {Body: &pb.Envelope_Rewind{Rewind: &pb.Rewind{Session: ref, TurnId: "t-does-not-exist"}}},
		"rewind_missing_anchor":  {Body: &pb.Envelope_Rewind{Rewind: &pb.Rewind{Session: ref, Anchor: "anc-does-not-exist"}}},
		"fork_missing_turn_id":   {Body: &pb.Envelope_ForkSession{ForkSession: &pb.ForkSession{Session: ref, TurnId: "t-does-not-exist"}}},
		"fork_missing_anchor":    {Body: &pb.Envelope_ForkSession{ForkSession: &pb.ForkSession{Session: ref, Anchor: "anc-does-not-exist"}}},
	} {
		_, err := env1.HandleRequest(ctx, req)
		if protocol.CodeOf(err) != protocol.CodeNotFound {
			t.Errorf("%s: err = %v (code %v), want CodeNotFound", name, err, protocol.CodeOf(err))
		}
	}
	piAd.mu.Lock()
	rewindCallsAfter := piAd.rewindCount
	forkCallsAfter := piAd.forkCount
	piAd.mu.Unlock()
	if rewindCallsAfter != rewindCallsBefore || forkCallsAfter != forkCallsBefore {
		t.Fatalf("missing turn called adapter! rewind %d->%d fork %d->%d",
			rewindCallsBefore, rewindCallsAfter, forkCallsBefore, forkCallsAfter)
	}

	// 6. Anchor-only lookup (when NativeAnchor is populated) also fills Prompt + Skip.
	repAnc, err := env1.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{
			EnvId:    "runtime",
			Cwd:      tmp,
			Launcher: "pi",
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	ancRef := repAnc.GetSessionSummary().GetRef()
	hAnc := holders.latest()
	pushWire(hAnc.tr, wireMsg{Type: "turn_start", TurnID: "a1", NativeAnchor: "uuid-1", Prompt: "refactor"})
	pushWire(hAnc.tr, wireMsg{Type: "turn_end", TurnID: "a1", Status: "completed"})
	pushWire(hAnc.tr, wireMsg{Type: "turn_start", TurnID: "a2", NativeAnchor: "uuid-2", Prompt: "refactor"})
	pushWire(hAnc.tr, wireMsg{Type: "turn_end", TurnID: "a2", Status: "completed"})
	up1.waitFor(t, "anchored turns observed", func(evs []*pb.Envelope) bool {
		seen := 0
		for _, ev := range evs {
			if ev.GetItemsReport().GetSessionId() != ancRef.GetSessionId() {
				continue
			}
			for _, it := range ev.GetItemsReport().GetItems() {
				if it.Kind == pb.ItemKind_ITEM_KIND_TEXT && it.Role == pb.Role_ROLE_USER {
					seen++
				}
			}
		}
		return seen >= 2
	})
	if _, err := env1.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_Rewind{Rewind: &pb.Rewind{
			Session: ancRef,
			Anchor:  "uuid-1",
			DryRun:  true,
		}},
	}); err != nil {
		t.Fatalf("Rewind(anchor=uuid-1): %v", err)
	}
	piAd.mu.Lock()
	ancRewind := piAd.rewindReqs[len(piAd.rewindReqs)-1]
	piAd.mu.Unlock()
	if ancRewind.Target.TurnID != "a1" || ancRewind.Target.Anchor != "uuid-1" || ancRewind.Target.Prompt != "refactor" || ancRewind.Target.Skip != 1 {
		t.Fatalf("Anchor-only Rewind target = %+v, want TurnID=a1 Anchor=uuid-1 Prompt=refactor Skip=1", ancRewind.Target)
	}

	// 7. Turn history survives daemon Shutdown + restart Attach, and real in-place
	// Rewind truncates turns from target onward so rewound turns become CodeNotFound.
	env1.Shutdown(ctx)

	env2 := newEnv()
	if err := env2.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer env2.Shutdown(ctx)
	up2 := newRecordingUplink()
	if err := env2.Attach(ctx, up2, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := env2.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_Rewind{Rewind: &pb.Rewind{
			Session: ref,
			TurnId:  "t3",
			DryRun:  false, // real in-place rewrite
		}},
	}); err != nil {
		t.Fatalf("post-restart Rewind(t3): %v", err)
	}
	piAd.mu.Lock()
	postRestartRewind := piAd.rewindReqs[len(piAd.rewindReqs)-1]
	callsBeforeTruncCheck := piAd.rewindCount
	piAd.mu.Unlock()
	if postRestartRewind.Target.Prompt != "fix the flaky test" || postRestartRewind.Target.Skip != 1 {
		t.Fatalf("post-restart Rewind(t3) target = %+v, want Prompt=%q Skip=1", postRestartRewind.Target, "fix the flaky test")
	}

	// After rewinding in-place to t3 (before t3's prompt), t3 and t4 are gone.
	if _, err := env2.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_Rewind{Rewind: &pb.Rewind{Session: ref, TurnId: "t3", DryRun: true}},
	}); protocol.CodeOf(err) != protocol.CodeNotFound {
		t.Fatalf("rewound turn t3 should now return CodeNotFound, got %v", err)
	}
	piAd.mu.Lock()
	callsAfterTruncCheck := piAd.rewindCount
	piAd.mu.Unlock()
	if callsAfterTruncCheck != callsBeforeTruncCheck {
		t.Fatalf("rewound turn t3 unexpectedly called adapter")
	}
}

func TestV3TurnRefSkipCountsLaterTurnsFromNewest(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	holders := newFakeHolderManager()
	piAd := newFakeAdapter(runtime.KindPi)
	piAd.caps.RewindConversation = true

	env, err := runtimeenv.New(runtimeenv.Config{
		HomeDir:  tmp,
		Holders:  holders,
		Adapters: []runtime.Adapter{piAd},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer env.Shutdown(ctx)

	up := newRecordingUplink()
	if err := env.Attach(ctx, up, nil); err != nil {
		t.Fatal(err)
	}
	rep, err := env.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{
			EnvId:    "runtime",
			Cwd:      tmp,
			Launcher: "pi",
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	ref := rep.GetSessionSummary().GetRef()
	h := holders.latest()

	// Three turns with the exact same prompt text.
	for _, tid := range []string{"m1", "m2", "m3"} {
		pushWire(h.tr, wireMsg{Type: "turn_start", TurnID: tid, Prompt: "same prompt"})
		pushWire(h.tr, wireMsg{Type: "turn_end", TurnID: tid, Status: "completed"})
	}
	up.waitFor(t, "3 identical turns observed", func(evs []*pb.Envelope) bool {
		seen := 0
		for _, ev := range evs {
			for _, it := range ev.GetItemsReport().GetItems() {
				if it.Kind == pb.ItemKind_ITEM_KIND_TEXT && it.Role == pb.Role_ROLE_USER {
					seen++
				}
			}
		}
		return seen >= 3
	})

	// Counting back from newest: middle turn m2 has 1 later matching turn (m3) -> Skip=1;
	// oldest turn m1 has 2 later matching turns (m2, m3) -> Skip=2; newest m3 -> Skip=0.
	cases := []struct {
		turnID   string
		wantSkip uint32
	}{
		{"m2", 1},
		{"m1", 2},
		{"m3", 0},
	}
	for _, tc := range cases {
		if _, err := env.HandleRequest(ctx, &pb.Envelope{
			Body: &pb.Envelope_Rewind{Rewind: &pb.Rewind{
				Session: ref,
				TurnId:  tc.turnID,
				DryRun:  true,
			}},
		}); err != nil {
			t.Fatalf("Rewind(%s): %v", tc.turnID, err)
		}
		piAd.mu.Lock()
		got := piAd.rewindReqs[len(piAd.rewindReqs)-1].Target
		piAd.mu.Unlock()
		if got.Prompt != "same prompt" || got.Skip != tc.wantSkip {
			t.Fatalf("Rewind(%s) target = %+v, want Prompt=%q Skip=%d", tc.turnID, got, "same prompt", tc.wantSkip)
		}
	}
}

// --- 13-claude.md #5: Duplicate TurnID Logs Warning & Never Overwrites Earlier Turn ---

type warnCaptureHandler struct {
	mu      sync.Mutex
	records []string
}

func (h *warnCaptureHandler) Enabled(_ context.Context, lvl slog.Level) bool {
	return lvl >= slog.LevelWarn
}

func (h *warnCaptureHandler) Handle(_ context.Context, r slog.Record) error {
	var b strings.Builder
	b.WriteString(r.Message)
	r.Attrs(func(a slog.Attr) bool {
		b.WriteString(" ")
		b.WriteString(a.Key)
		b.WriteString("=")
		b.WriteString(a.Value.String())
		return true
	})
	h.mu.Lock()
	h.records = append(h.records, b.String())
	h.mu.Unlock()
	return nil
}

func (h *warnCaptureHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *warnCaptureHandler) WithGroup(string) slog.Handler      { return h }

func (h *warnCaptureHandler) hasWarning(substrings ...string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, rec := range h.records {
		ok := true
		for _, sub := range substrings {
			if !strings.Contains(rec, sub) {
				ok = false
				break
			}
		}
		if ok {
			return true
		}
	}
	return false
}

func TestV3DuplicateTurnIDLogsWarningAndPreservesEarlierTurn(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	holders := newFakeHolderManager()
	ad := newFakeAdapter(runtime.KindPi)
	ad.caps.RewindConversation = true
	logCapture := &warnCaptureHandler{}

	env, err := runtimeenv.New(runtimeenv.Config{
		HomeDir:  tmp,
		Holders:  holders,
		Adapters: []runtime.Adapter{ad},
		Log:      slog.New(logCapture),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer env.Shutdown(ctx)

	up := newRecordingUplink()
	if err := env.Attach(ctx, up, nil); err != nil {
		t.Fatal(err)
	}
	rep, err := env.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{
			EnvId:    "runtime",
			Cwd:      tmp,
			Launcher: "pi",
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	ref := rep.GetSessionSummary().GetRef()
	h := holders.latest()

	pushWire(h.tr, wireMsg{Type: "turn_start", TurnID: "t1", Prompt: "original first prompt"})
	pushWire(h.tr, wireMsg{Type: "turn_end", TurnID: "t1", Status: "completed"})
	// Distinct turn with "colliding prompt" before a buggy duplicate "t1" repeats it ->
	// counting later turns from newest gives t3 Skip=1.
	pushWire(h.tr, wireMsg{Type: "turn_start", TurnID: "t3", Prompt: "colliding prompt"})
	pushWire(h.tr, wireMsg{Type: "turn_end", TurnID: "t3", Status: "completed"})
	// Buggy adapter resets TurnID to "t1" in a subsequent process / turn.
	pushWire(h.tr, wireMsg{Type: "turn_start", TurnID: "t1", Prompt: "colliding prompt"})
	pushWire(h.tr, wireMsg{Type: "turn_end", TurnID: "t1", Status: "completed"})

	up.waitFor(t, "3 turns observed", func(evs []*pb.Envelope) bool {
		seen := 0
		for _, ev := range evs {
			for _, it := range ev.GetItemsReport().GetItems() {
				if it.Kind == pb.ItemKind_ITEM_KIND_TEXT && it.Role == pb.Role_ROLE_USER {
					seen++
				}
			}
		}
		return seen >= 3
	})

	if !logCapture.hasWarning("duplicate turn_id", "turn_id=t1") {
		t.Fatalf("expected warning log for duplicate turn_id=t1; got %v", logCapture.records)
	}

	// Review R3 #9: looking up an ambiguous duplicate TurnID ("t1") MUST return
	// CodeNotFound without guessing or calling the adapter!
	if _, err := env.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_Rewind{Rewind: &pb.Rewind{Session: ref, TurnId: "t1", DryRun: true}},
	}); protocol.CodeOf(err) != protocol.CodeNotFound {
		t.Fatalf("Rewind(duplicate t1) err = %v (code %v), want CodeNotFound", err, protocol.CodeOf(err))
	}
	// Unique TurnID "t3" still resolves accurately (Skip=1 counting the later identical prompt).
	if _, err := env.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_Rewind{Rewind: &pb.Rewind{Session: ref, TurnId: "t3", DryRun: true}},
	}); err != nil {
		t.Fatalf("Rewind(t3): %v", err)
	}

	ad.mu.Lock()
	reqs := slices.Clone(ad.rewindReqs)
	ad.mu.Unlock()
	if len(reqs) != 1 {
		t.Fatalf("rewindReqs len = %d, want 1 (ambiguous t1 must not call adapter)", len(reqs))
	}
	if reqs[0].Target.Prompt != "colliding prompt" || reqs[0].Target.Skip != 1 {
		t.Fatalf("subsequent turn Skip mismatch: got %+v, want Prompt=%q Skip=1", reqs[0].Target, "colliding prompt")
	}
}

// --- 13-claude.md #3: Coalesced Checkpoint Persistence & Ack <= Disk LastSeq Invariant ---

func readOnlySessionRecord(t *testing.T, stateDir string) *runtimeenv.SessionRecord {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(stateDir, "sessions", "*.json"))
	if err != nil {
		t.Fatalf("glob sessions: %v", err)
	}
	if len(matches) != 1 {
		t.Fatalf("expected 1 session record on disk, got %d (%v)", len(matches), matches)
	}
	b, err := os.ReadFile(matches[0])
	if err != nil {
		t.Fatalf("read session record: %v", err)
	}
	var rec runtimeenv.SessionRecord
	if err := json.Unmarshal(b, &rec); err != nil {
		t.Fatalf("unmarshal session record: %v", err)
	}
	return &rec
}

func TestV3CoalescedCheckpointPersistAndAckInvariant(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	stateDir := filepath.Join(tmp, "runtime")
	clk := newFakeClock()
	holders := newFakeHolderManager()
	ad := newFakeAdapter(runtime.KindClaude)

	type ackCheck struct {
		ackSeq  uint64
		diskSeq uint64
	}
	var ackMu sync.Mutex
	var ackChecks []ackCheck
	var ackViolations []string

	// On EVERY Ack(seq) across Spawn, Connect, idle release, and EndSession,
	// read the on-disk SessionRecord immediately and verify Ack(seq) <= disk LastSeq!
	holders.onSpawn = func(entry *fakeHolderEntry) {
		entry.onAck = func(seq uint64) {
			matches, _ := filepath.Glob(filepath.Join(stateDir, "sessions", "*.json"))
			var diskSeq uint64
			for _, m := range matches {
				b, err := os.ReadFile(m)
				if err != nil {
					continue
				}
				var rec runtimeenv.SessionRecord
				if json.Unmarshal(b, &rec) == nil && rec.State.HolderID == entry.holderID {
					diskSeq = rec.State.LastSeq
				}
			}
			ackMu.Lock()
			ackChecks = append(ackChecks, ackCheck{ackSeq: seq, diskSeq: diskSeq})
			if seq > diskSeq {
				ackViolations = append(ackViolations, "Ack exceeded disk LastSeq")
			}
			ackMu.Unlock()
		}
	}

	newEnv := func() *runtimeenv.Env {
		env, err := runtimeenv.New(runtimeenv.Config{
			HomeDir:         tmp,
			StateDir:        stateDir,
			Holders:         holders,
			Adapters:        []runtime.Adapter{ad},
			PersistInterval: 10 * time.Second, // coarse interval to force coalescing
			Now:             clk.Now,
		})
		if err != nil {
			t.Fatal(err)
		}
		return env
	}

	env1 := newEnv()
	if err := env1.Start(ctx); err != nil {
		t.Fatal(err)
	}
	up1 := newRecordingUplink()
	if err := env1.Attach(ctx, up1, nil); err != nil {
		t.Fatal(err)
	}
	rep, err := env1.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{
			EnvId:    "runtime",
			Cwd:      tmp,
			Launcher: "claude",
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	sid := rep.GetSessionSummary().GetRef().GetSessionId()
	ref := &pb.SessionRef{EnvId: "runtime", SessionId: sid}
	h1 := holders.latest()

	// 1. Start turn -> urgent persist at seq1. Then stream 15 deltas within PersistInterval -> coalesced!
	seqStart := pushWire(h1.tr, wireMsg{Type: "turn_start", TurnID: "t1", Prompt: "stream"})
	up1.waitFor(t, "turn working", func(evs []*pb.Envelope) bool {
		for _, ev := range evs {
			for _, ds := range ev.GetSessionsReport().GetSessions() {
				if ds.SessionId == sid && ds.HostStatus == pb.HostStatus_HOST_STATUS_WORKING {
					return true
				}
			}
		}
		return false
	})
	// Wait until urgent checkpoint for seqStart is persisted and acked.
	deadline := time.After(3 * time.Second)
	for h1.tr.AckedSeq() < seqStart {
		select {
		case <-deadline:
			t.Fatalf("timed out waiting for initial turn Ack >= %d (got %d)", seqStart, h1.tr.AckedSeq())
		case <-time.After(10 * time.Millisecond):
		}
	}

	var lastDeltaSeq uint64
	for i := 0; i < 15; i++ {
		lastDeltaSeq = pushWire(h1.tr, wireMsg{Type: "text_delta", TurnID: "t1", Delta: "x"})
	}
	// Give consumeEvents time to consume all 15 coalesced checkpoints without advancing clock.
	time.Sleep(100 * time.Millisecond)
	recMid := readOnlySessionRecord(t, stateDir)
	if recMid.State.LastSeq >= lastDeltaSeq {
		t.Fatalf("expected mid-turn deltas to be coalesced (disk LastSeq=%d, lastDeltaSeq=%d)", recMid.State.LastSeq, lastDeltaSeq)
	}
	if h1.tr.AckedSeq() > recMid.State.LastSeq {
		t.Fatalf("Ack(%d) exceeded coalesced disk LastSeq(%d)", h1.tr.AckedSeq(), recMid.State.LastSeq)
	}

	// 2. Normal daemon Shutdown MUST flush the final coalesced checkpoint (lastDeltaSeq) to disk!
	env1.Shutdown(ctx)
	recAfterShutdown := readOnlySessionRecord(t, stateDir)
	if recAfterShutdown.State.LastSeq != lastDeltaSeq {
		t.Fatalf("Shutdown did not flush final coalesced checkpoint: disk LastSeq=%d, want %d",
			recAfterShutdown.State.LastSeq, lastDeltaSeq)
	}

	// 3. Restart env2, emit more coalesced deltas, and trigger direct transport Detach (without Shutdown)
	// -> final coalesced checkpoint MUST be flushed to disk and record preserved!
	env2 := newEnv()
	if err := env2.Start(ctx); err != nil {
		t.Fatal(err)
	}
	up2 := newRecordingUplink()
	if err := env2.Attach(ctx, up2, nil); err != nil {
		t.Fatal(err)
	}
	var detachDeltaSeq uint64
	for i := 0; i < 4; i++ {
		detachDeltaSeq = pushWire(h1.tr, wireMsg{Type: "text_delta", TurnID: "t1", Delta: "y"})
	}
	time.Sleep(80 * time.Millisecond)
	// Detach the live holder transport directly (simulating Detach / connection drop).
	if err := holders.detachLive(h1.holderID); err != nil {
		t.Fatal(err)
	}
	detachDeadline := time.After(3 * time.Second)
	for {
		rec := readOnlySessionRecord(t, stateDir)
		if rec.State.LastSeq == detachDeltaSeq {
			break
		}
		select {
		case <-detachDeadline:
			t.Fatalf("Detach did not flush final coalesced checkpoint: disk LastSeq=%d, want %d", rec.State.LastSeq, detachDeltaSeq)
		case <-time.After(15 * time.Millisecond):
		}
	}
	env2.Shutdown(ctx)

	// 4. Restart env3, finish turn, emit coalesced non-urgent raw frames, and close via
	// ReleaseSession (idle release) then wake + EndSession -> both MUST persist finalSeq
	// BEFORE calling CommitAck(finalSeq)!
	env3 := newEnv()
	if err := env3.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer env3.Shutdown(ctx)
	up3 := newRecordingUplink()
	if err := env3.Attach(ctx, up3, nil); err != nil {
		t.Fatal(err)
	}
	pushWire(h1.tr, wireMsg{Type: "turn_end", TurnID: "t1", Status: "completed"})
	up3.waitFor(t, "turn done after restart", func(evs []*pb.Envelope) bool {
		for _, ev := range evs {
			for _, ds := range ev.GetSessionsReport().GetSessions() {
				if ds.SessionId == sid && ds.HostStatus == pb.HostStatus_HOST_STATUS_DONE {
					return true
				}
			}
		}
		return false
	})
	// Emit coalesced non-urgent frames while idle (disk LastSeq lags behind).
	visFalse := false
	rawSeqIdle := pushWire(h1.tr, wireMsg{Type: "raw", RawType: "heartbeat", Visible: &visFalse})
	time.Sleep(60 * time.Millisecond)

	if _, err := env3.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_ReleaseSession{ReleaseSession: &pb.ReleaseSession{Session: ref}},
	}); err != nil {
		t.Fatalf("ReleaseSession: %v", err)
	}
	up3.waitFor(t, "session sleeping", func(evs []*pb.Envelope) bool {
		for _, ev := range evs {
			for _, ds := range ev.GetSessionsReport().GetSessions() {
				if ds.SessionId == sid && ds.Sleeping {
					return true
				}
			}
		}
		return false
	})
	recSleeping := readOnlySessionRecord(t, stateDir)
	if !recSleeping.Sleeping || recSleeping.State.LastSeq <= rawSeqIdle {
		t.Fatalf("idle release did not flush final checkpoint covering exit: sleeping=%v lastSeq=%d rawSeq=%d",
			recSleeping.Sleeping, recSleeping.State.LastSeq, rawSeqIdle)
	}

	// Wake via SendMessage, emit coalesced non-urgent raw frame, then EndSession!
	if _, err := env3.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{Session: ref, Text: "wake"}},
	}); err != nil {
		t.Fatalf("wake SendMessage: %v", err)
	}
	h2 := holders.latest()
	if h2.holderID == h1.holderID {
		t.Fatal("expected new holder on wake")
	}
	pushWire(h2.tr, wireMsg{Type: "turn_start", TurnID: "t2", Prompt: "wake"})
	seqTurnEnd := pushWire(h2.tr, wireMsg{Type: "turn_end", TurnID: "t2", Status: "completed"})
	turnEndDeadline := time.After(3 * time.Second)
	for h2.tr.AckedSeq() < seqTurnEnd {
		select {
		case <-turnEndDeadline:
			t.Fatalf("timed out waiting for woken turn_end Ack >= %d (got %d)", seqTurnEnd, h2.tr.AckedSeq())
		case <-time.After(10 * time.Millisecond):
		}
	}
	// Advance fake clock past PersistInterval AFTER turn_end persisted its
	// s.lastPersistAt so the next non-urgent frame triggers time-based due persist
	// inside handleCheckpoint (kills v3-never-due).
	clk.Advance(20 * time.Second)
	rawSeqDue := pushWire(h2.tr, wireMsg{Type: "raw", RawType: "heartbeat", Visible: &visFalse})
	dueDeadline := time.After(3 * time.Second)
	for h2.tr.AckedSeq() < rawSeqDue {
		select {
		case <-dueDeadline:
			t.Fatalf("v3 due persist violated: advancing fake clock past PersistInterval did not persist/ack non-urgent frame seq=%d (acked=%d)",
				rawSeqDue, h2.tr.AckedSeq())
		case <-time.After(10 * time.Millisecond):
		}
	}
	rawSeqEnd := pushWire(h2.tr, wireMsg{Type: "raw", RawType: "heartbeat", Visible: &visFalse})
	time.Sleep(60 * time.Millisecond)

	if _, err := env3.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_EndSession{EndSession: &pb.EndSession{Session: ref, Force: true}},
	}); err != nil {
		t.Fatalf("EndSession: %v", err)
	}
	up3.waitFor(t, "session removed after EndSession", func(evs []*pb.Envelope) bool {
		last := evs[len(evs)-1].GetSessionsReport()
		return last != nil && len(last.Sessions) == 0
	})
	if h2.tr.AckedSeq() <= rawSeqEnd {
		t.Fatalf("EndSession did not Ack final exit seq (> %d), got %d", rawSeqEnd, h2.tr.AckedSeq())
	}

	ackMu.Lock()
	defer ackMu.Unlock()
	if len(ackChecks) == 0 {
		t.Fatal("expected at least one Ack callback to be verified")
	}
	if len(ackViolations) > 0 {
		t.Fatalf("H4 invariant violated: %v (all checks: %+v)", ackViolations, ackChecks)
	}
}

// --- 13-claude.md #4: Already-Exited Attach End-to-End with Real bonfire-holder ---

// killBeforeFinalAckManager wraps a real *runtimeenv.ProcessHolderManager so the
// first daemon can simulate being SIGKILLed right after persisting the final
// CheckpointEvent covering StreamExit and right BEFORE sending Ack(exitSeq) to
// the real bonfire-holder process.
type killBeforeFinalAckManager struct {
	*runtimeenv.ProcessHolderManager
	stateDir string

	mu         sync.Mutex
	exitSeq    uint64
	snapPath   string
	snapData   []byte
	killedCh   chan struct{}
	killedOnce sync.Once
}

func (m *killBeforeFinalAckManager) Spawn(ctx context.Context, sessionKey string, spec runtime.LaunchSpec) (runtime.SpawnResult, error) {
	res, err := m.ProcessHolderManager.Spawn(ctx, sessionKey, spec)
	if err != nil {
		return res, err
	}
	return runtime.SpawnResult{
		Transport: newKillBeforeFinalAckTransport(res.Transport, m),
		HolderID:  res.HolderID,
	}, nil
}

type killBeforeFinalAckTransport struct {
	inner  runtime.Transport
	mgr    *killBeforeFinalAckManager
	frames chan runtime.Frame
}

func newKillBeforeFinalAckTransport(inner runtime.Transport, mgr *killBeforeFinalAckManager) *killBeforeFinalAckTransport {
	t := &killBeforeFinalAckTransport{
		inner:  inner,
		mgr:    mgr,
		frames: make(chan runtime.Frame, 64),
	}
	go func() {
		defer close(t.frames)
		for f := range inner.Frames() {
			if f.Stream == runtime.StreamExit {
				mgr.mu.Lock()
				mgr.exitSeq = f.Seq
				mgr.mu.Unlock()
			}
			t.frames <- f
		}
	}()
	return t
}

func (t *killBeforeFinalAckTransport) Write(ctx context.Context, p []byte) error {
	return t.inner.Write(ctx, p)
}
func (t *killBeforeFinalAckTransport) CloseStdin() error            { return t.inner.CloseStdin() }
func (t *killBeforeFinalAckTransport) Frames() <-chan runtime.Frame { return t.frames }
func (t *killBeforeFinalAckTransport) HolderVersion() string        { return t.inner.HolderVersion() }
func (t *killBeforeFinalAckTransport) Detach() error                { return t.inner.Detach() }
func (t *killBeforeFinalAckTransport) Terminate(ctx context.Context, force bool) error {
	return t.inner.Terminate(ctx, force)
}

func (t *killBeforeFinalAckTransport) Ack(seq uint64) error {
	t.mgr.mu.Lock()
	exitSeq := t.mgr.exitSeq
	t.mgr.mu.Unlock()

	if exitSeq > 0 && seq >= exitSeq {
		// Exact SIGKILL point: final CheckpointEvent covering StreamExit is ALREADY
		// persisted on disk; snapshot it and drop socket WITHOUT Acking the real holder!
		t.mgr.killedOnce.Do(func() {
			matches, _ := filepath.Glob(filepath.Join(t.mgr.stateDir, "sessions", "*.json"))
			if len(matches) == 1 {
				if b, err := os.ReadFile(matches[0]); err == nil {
					t.mgr.mu.Lock()
					t.mgr.snapPath = matches[0]
					t.mgr.snapData = b
					t.mgr.mu.Unlock()
				}
			}
			_ = t.inner.Detach()
			close(t.mgr.killedCh)
		})
		return errors.New("simulated daemon kill before final Ack")
	}
	return t.inner.Ack(seq)
}

func TestV3AlreadyExitedAttachRealHolderEndToEnd(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	stateDir := filepath.Join(tmp, "runtime")

	// Build real cmd/bonfire-holder binary into t.TempDir().
	binName := "bonfire-holder"
	if goruntime.GOOS == "windows" {
		binName += ".exe"
	}
	holderBin := filepath.Join(tmp, binName)
	repoRoot, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	buildCmd := exec.CommandContext(ctx, "go", "build", "-o", holderBin, "./cmd/bonfire-holder")
	buildCmd.Dir = repoRoot
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("build bonfire-holder: %v\n%s", err, string(out))
	}

	// Short /tmp dir on Unix to stay under macOS 104-byte Unix socket sun_path limit.
	baseTmp := ""
	if goruntime.GOOS != "windows" {
		baseTmp = "/tmp"
	}
	homeDir, err := os.MkdirTemp(baseTmp, "bfv3")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(homeDir) })

	realMgr := runtimeenv.NewProcessHolderManager(homeDir, holderBin)
	t.Cleanup(func() {
		if rem, serr := realMgr.Scan(context.Background()); serr == nil {
			for _, h := range rem {
				_ = realMgr.StopHolder(context.Background(), h.HolderID, true)
			}
		}
	})
	killMgr := &killBeforeFinalAckManager{
		ProcessHolderManager: realMgr,
		stateDir:             stateDir,
		killedCh:             make(chan struct{}),
	}

	launcher := runtime.LauncherConfig{
		Name:    "claude",
		Agent:   runtime.KindClaude,
		Command: helperArgv(t),
		Env: map[string]string{
			"PATH":                     os.Getenv("PATH"),
			"BONFIRE_TEST_HELPER_MODE": "holder-wire-crash",
		},
	}

	// Phase 1: Daemon 1 starts session inside REAL bonfire-holder, opens a turn with
	// an active tool and permission card, then agent crashes with exit code 2.
	ad1 := newFakeAdapter(runtime.KindClaude)
	env1, err := runtimeenv.New(runtimeenv.Config{
		HomeDir:   homeDir,
		StateDir:  stateDir,
		Holders:   killMgr,
		Adapters:  []runtime.Adapter{ad1},
		Launchers: []runtime.LauncherConfig{launcher},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := env1.Start(ctx); err != nil {
		t.Fatal(err)
	}
	up1 := newRecordingUplink()
	if err := env1.Attach(ctx, up1, nil); err != nil {
		t.Fatal(err)
	}

	rep, err := env1.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{
			EnvId:    "runtime",
			Cwd:      tmp,
			Launcher: "claude",
		}},
	})
	if err != nil {
		t.Fatalf("StartSession: %v", err)
	}
	sid := rep.GetSessionSummary().GetRef().GetSessionId()
	ref := &pb.SessionRef{EnvId: "runtime", SessionId: sid}

	if _, err := env1.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{Session: ref, Text: "START_TURN"}},
	}); err != nil {
		t.Fatalf("SendMessage(START_TURN): %v", err)
	}
	up1.waitFor(t, "permission card opened before crash", func(evs []*pb.Envelope) bool {
		for _, ev := range evs {
			if ev.GetInteractionOpened() != nil {
				return true
			}
		}
		return false
	})

	// Trigger agent crash (exit code 2). Adapter settles tool + interaction + turn,
	// emits final CheckpointEvent{Exited: true, ExitReason: CloseCrashed}, env1 persists
	// it to disk, and killMgr intercepts Ack(exitSeq) to simulate daemon SIGKILL before Ack.
	if _, err := env1.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{
			Session:  ref,
			Text:     "CRASH",
			Delivery: "steer",
		}},
	}); err != nil {
		t.Fatalf("SendMessage(CRASH): %v", err)
	}

	select {
	case <-killMgr.killedCh:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for daemon 1 to persist final crash checkpoint before Ack")
	}
	// Capture hub's cursor after crash settlement items were sent to up1.
	var lastCursor string
	var lastHistory string
	for _, ev := range up1.snapshot() {
		if ir := ev.GetItemsReport(); ir != nil && ir.SessionId == sid && ir.Cursor != "" {
			lastCursor = ir.Cursor
			lastHistory = ir.History
		}
	}

	// Shut down env1 goroutines cleanly and restore the exact pre-Ack disk snapshot.
	env1.Shutdown(ctx)

	killMgr.mu.Lock()
	snapPath := killMgr.snapPath
	snapData := slices.Clone(killMgr.snapData)
	exitSeq := killMgr.exitSeq
	killMgr.mu.Unlock()
	if snapPath == "" || len(snapData) == 0 || exitSeq == 0 {
		t.Fatalf("missing crash checkpoint snapshot: path=%q len=%d exitSeq=%d", snapPath, len(snapData), exitSeq)
	}
	if err := os.MkdirAll(filepath.Dir(snapPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(snapPath, snapData, 0o600); err != nil {
		t.Fatal(err)
	}

	// Verify exact post-SIGKILL pre-restart invariants:
	// 1. Disk SessionRecord has Closed=false, LastSeq==exitSeq, AdapterState exited=true + crashed.
	var snapRec runtimeenv.SessionRecord
	if err := json.Unmarshal(snapData, &snapRec); err != nil {
		t.Fatalf("unmarshal snapRec: %v", err)
	}
	if snapRec.Closed || snapRec.State.LastSeq != exitSeq {
		t.Fatalf("unexpected pre-restart SessionRecord: closed=%v lastSeq=%d want exitSeq=%d",
			snapRec.Closed, snapRec.State.LastSeq, exitSeq)
	}
	var snapAdapterState fakeAdapterState
	if err := json.Unmarshal(snapRec.State.AdapterState, &snapAdapterState); err != nil ||
		!snapAdapterState.Exited || snapAdapterState.ExitReason != runtime.CloseCrashed || snapAdapterState.ExitCode != 2 {
		t.Fatalf("unexpected persisted AdapterState: %+v (raw=%s)", snapAdapterState, string(snapRec.State.AdapterState))
	}
	// 2. Real bonfire-holder MUST still be surviving on disk awaiting Ack(exitSeq)!
	surviving, err := realMgr.Scan(ctx)
	if err != nil {
		t.Fatalf("Scan before restart: %v", err)
	}
	if len(surviving) != 1 || surviving[0].HolderID != snapRec.State.HolderID {
		t.Fatalf("expected 1 surviving real bonfire-holder before restart, got %+v", surviving)
	}

	// Phase 2: Daemon 2 restarts against the SAME stateDir and UNWRAPPED realMgr!
	ad2 := newFakeAdapter(runtime.KindClaude)
	env2, err := runtimeenv.New(runtimeenv.Config{
		HomeDir:   homeDir,
		StateDir:  stateDir,
		Holders:   realMgr,
		Adapters:  []runtime.Adapter{ad2},
		Launchers: []runtime.LauncherConfig{launcher},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := env2.Start(ctx); err != nil {
		t.Fatalf("env2.Start: %v", err)
	}
	defer env2.Shutdown(ctx)

	// 1. Real bonfire-holder MUST receive final Ack and exit/clean up cleanly!
	cleanDeadline := time.After(5 * time.Second)
	for {
		rem, scanErr := realMgr.Scan(ctx)
		if scanErr == nil && len(rem) == 0 {
			break
		}
		select {
		case <-cleanDeadline:
			t.Fatalf("real bonfire-holder was not released after restart Attach; remaining=%+v (err=%v)", rem, scanErr)
		case <-time.After(50 * time.Millisecond):
		}
	}

	// 2. Adapter Attach MUST emit ONLY SessionClosedEvent{Reason: CloseCrashed, ExitCode: 2}
	// (original CloseReason, NOT CloseDetached, ZERO duplicate settlement events!).
	attachDeadline := time.After(5 * time.Second)
	var emitted []runtime.Event
	for {
		ad2.mu.Lock()
		emitted = slices.Clone(ad2.attachEmitted)
		ad2.mu.Unlock()
		if len(emitted) > 0 {
			break
		}
		select {
		case <-attachDeadline:
			t.Fatal("timed out waiting for ad2.Attach to emit SessionClosedEvent")
		case <-time.After(20 * time.Millisecond):
		}
	}
	var closedEv *runtime.SessionClosedEvent
	for _, ev := range emitted {
		switch e := ev.(type) {
		case runtime.SessionClosedEvent:
			cp := e
			closedEv = &cp
		case runtime.ToolCompletedEvent, runtime.TurnEndedEvent, runtime.InteractionClosedEvent, runtime.InteractionOpenedEvent:
			t.Fatalf("already-exited Attach re-emitted duplicate settlement/interaction event: %#v", e)
		}
	}
	if closedEv == nil {
		t.Fatalf("already-exited Attach did not emit SessionClosedEvent; got %#v", emitted)
	}
	if closedEv.Reason != runtime.CloseCrashed || closedEv.ExitCode != 2 {
		t.Fatalf("already-exited Attach emitted Reason=%q ExitCode=%d, want %q / 2",
			closedEv.Reason, closedEv.ExitCode, runtime.CloseCrashed)
	}

	// Wait until env2's consumeEvents finishes handling SessionClosedEvent
	// (either persisting Closed=true for offline buffered items or deleting the
	// record) before simulating hub Attach.
	settleDeadline := time.After(5 * time.Second)
	for {
		matches, _ := filepath.Glob(filepath.Join(stateDir, "sessions", "*.json"))
		if len(matches) == 0 {
			break
		}
		if b, err := os.ReadFile(matches[0]); err == nil {
			var cur runtimeenv.SessionRecord
			if json.Unmarshal(b, &cur) == nil && cur.Closed {
				break
			}
		}
		select {
		case <-settleDeadline:
			t.Fatal("timed out waiting for env2 consumeEvents to settle already-exited session")
		case <-time.After(15 * time.Millisecond):
		}
	}

	// 3. Hub connects to env2 with its pre-crash cursor -> UI sees NO detached/ghost
	// session, NO open interaction card, and NO duplicate settlement items!
	up2 := newRecordingUplink()
	var cursors []*pb.ItemCursor
	if lastCursor != "" {
		cursors = []*pb.ItemCursor{{
			EnvId:     "runtime",
			SessionId: sid,
			History:   lastHistory,
			Cursor:    lastCursor,
		}}
	}
	if err := env2.Attach(ctx, up2, cursors); err != nil {
		t.Fatalf("env2.Attach: %v", err)
	}

	// Wait briefly for any async consumeEvents work to settle, then verify hub view & disk cleanup.
	time.Sleep(100 * time.Millisecond)
	evs2 := up2.snapshot()
	for _, ev := range evs2 {
		if ir := ev.GetItemsReport(); ir != nil && len(ir.Items) > 0 {
			t.Fatalf("hub received unexpected duplicate items after already-exited restart: %+v", ir.Items)
		}
		if ix := ev.GetInteractionOpened(); ix != nil {
			t.Fatalf("hub received spurious InteractionOpened after already-exited restart: %+v", ix)
		}
		if sr := ev.GetSessionsReport(); sr != nil && len(sr.Sessions) > 0 {
			t.Fatalf("UI should not see a live or detached session after already-exited restart; got %+v", sr.Sessions)
		}
	}

	matches, _ := filepath.Glob(filepath.Join(stateDir, "sessions", "*.json"))
	if len(matches) != 0 {
		t.Fatalf("expected closed SessionRecord deleted after Attach, found %v", matches)
	}
}
