package runtimeenv_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protojson"

	"github.com/YukiagoTpf/bonfire/internal/daemon/runtimeenv"
	"github.com/YukiagoTpf/bonfire/internal/holder/discovery"
	"github.com/YukiagoTpf/bonfire/internal/holder/holderbin"
	holderproto "github.com/YukiagoTpf/bonfire/internal/holder/protocol"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

// closedSpoolTransport mimics ProcessHolderManager.Connect for a holder whose
// process died without an exit frame (Frames() is already closed).
type closedSpoolTransport struct{ ch chan runtime.Frame }

func newClosedSpoolTransport() *closedSpoolTransport {
	ch := make(chan runtime.Frame)
	close(ch)
	return &closedSpoolTransport{ch: ch}
}
func (t *closedSpoolTransport) Write(context.Context, []byte) error { return runtime.ErrSessionClosed }
func (t *closedSpoolTransport) CloseStdin() error                   { return nil }
func (t *closedSpoolTransport) Frames() <-chan runtime.Frame        { return t.ch }
func (t *closedSpoolTransport) Ack(uint64) error                    { return nil }
func (t *closedSpoolTransport) HolderVersion() string               { return "test" }
func (t *closedSpoolTransport) Detach() error                       { return nil }
func (t *closedSpoolTransport) Terminate(context.Context, bool) error {
	return nil
}

type deadHolderMgr struct {
	*fakeHolderManager
	dmu      sync.Mutex
	dead     map[string]bool
	connects int
}

func (m *deadHolderMgr) Connect(ctx context.Context, id string, last uint64) (runtime.Transport, error) {
	m.dmu.Lock()
	dead := m.dead[id]
	m.connects++
	m.dmu.Unlock()
	if dead {
		return newClosedSpoolTransport(), nil
	}
	return m.fakeHolderManager.Connect(ctx, id, last)
}

func (m *deadHolderMgr) connectCount() int {
	m.dmu.Lock()
	defer m.dmu.Unlock()
	return m.connects
}

// --- R3 #1 (High): Dead Holder Reconnect Stops & Transitions Resumable Session to Sleeping ---

func TestR3ReconnectToDeadHolderLoops(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	stateDir := filepath.Join(tmp, "runtime")
	holders := &deadHolderMgr{fakeHolderManager: newFakeHolderManager(), dead: map[string]bool{}}
	ad := newFakeAdapter(runtime.KindClaude)

	env, err := runtimeenv.New(runtimeenv.Config{
		HomeDir:          tmp,
		StateDir:         stateDir,
		Holders:          holders,
		Adapters:         []runtime.Adapter{ad},
		ReconnectBackoff: []time.Duration{20 * time.Millisecond, 40 * time.Millisecond},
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
		Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{EnvId: "runtime", Cwd: tmp, Launcher: "claude"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	sid := rep.GetSessionSummary().GetRef().GetSessionId()
	h := holders.latest()
	pushWire(h.tr, wireMsg{Type: "message", Role: "assistant", Text: "hi"})
	time.Sleep(50 * time.Millisecond)

	holders.dmu.Lock()
	holders.dead[h.holderID] = true
	holders.dmu.Unlock()
	if err := holders.detachLive(h.holderID); err != nil {
		t.Fatal(err)
	}

	up.waitFor(t, "resumable session transitions to sleeping after dead holder reconnect budget", func(evs []*pb.Envelope) bool {
		for _, ev := range evs {
			for _, ds := range ev.GetSessionsReport().GetSessions() {
				if ds.SessionId == sid && ds.Sleeping {
					return true
				}
			}
		}
		return false
	})

	// Wait a bit more to confirm the reconnect loop has completely stopped.
	time.Sleep(250 * time.Millisecond)
	n := holders.connectCount()
	if n > 4 {
		t.Fatalf("R3 #1 violated: reconnect loop unbounded against dead holder: %d Connect calls (backoff has 2 steps)", n)
	}

	var last *pb.DaemonSession
	for _, ev := range up.snapshot() {
		for _, ds := range ev.GetSessionsReport().GetSessions() {
			if ds.SessionId == sid {
				last = ds
			}
		}
	}
	if !last.GetSleeping() {
		t.Fatalf("R3 #1 violated: resumable session whose holder died should become sleeping, got status=%v sleeping=%v",
			last.GetHostStatus(), last.GetSleeping())
	}

	// Next SendMessage MUST wake and resume cleanly in a fresh holder!
	if _, err := env.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{
		Session: &pb.SessionRef{EnvId: "runtime", SessionId: sid},
		Text:    "are you there",
	}}}); err != nil {
		t.Fatalf("R3 #1 violated: send after holder death should resume, got %v", err)
	}
}

// --- R3 #3 (Medium): Skip Direction & TrimSpace Normalization ---
// Contract v4: a legacy prompt+skip target reaches the adapter as the
// matching turn's anchor; skip counts LATER turns with the same prompt.

func TestR3SkipDirectionMismatch(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	holders := newFakeHolderManager()
	piAd := newFakeAdapter(runtime.KindPi)
	piAd.caps.ForkFromTurn = true
	piAd.caps.RewindConversation = true
	env, err := runtimeenv.New(runtimeenv.Config{
		HomeDir:  tmp,
		StateDir: filepath.Join(tmp, "runtime"),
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
	_ = env.Attach(ctx, up, nil)
	rep, err := env.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{EnvId: "runtime", Cwd: tmp, Launcher: "pi"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	ref := &pb.SessionRef{EnvId: "runtime", SessionId: rep.GetSessionSummary().GetRef().GetSessionId()}
	h := holders.latest()

	// Include whitespace variations to verify TrimSpace-normalized Skip matching (#3)!
	prompts := []string{"  continue  ", "fix tests", "continue\n", "continue"}
	for i, p := range prompts {
		id := "t" + string(rune('1'+i))
		pushWire(h.tr, wireMsg{Type: "turn_start", TurnID: id, NativeAnchor: "anc-" + id, Prompt: p})
		pushWire(h.tr, wireMsg{Type: "turn_end", TurnID: id, Status: "completed"})
	}
	up.waitFor(t, "4 turns", func(evs []*pb.Envelope) bool {
		n := 0
		for _, ev := range evs {
			for _, it := range ev.GetItemsReport().GetItems() {
				if it.Kind == pb.ItemKind_ITEM_KIND_TEXT && it.Role == pb.Role_ROLE_USER {
					n++
				}
			}
		}
		return n >= 4
	})
	for _, tc := range []struct {
		prompt string
		skip   uint32
		want   string
	}{
		{" continue ", 0, "t4"},
		{"continue", 1, "t3"},
		{"continue", 2, "t1"},
		{"fix tests", 0, "t2"},
	} {
		if _, err := env.HandleRequest(ctx, &pb.Envelope{
			Body: &pb.Envelope_Rewind{Rewind: &pb.Rewind{Session: ref, Prompt: tc.prompt, Skip: tc.skip, DryRun: true}},
		}); err != nil {
			t.Fatalf("Rewind(%q, skip %d): %v", tc.prompt, tc.skip, err)
		}
		piAd.mu.Lock()
		got := piAd.rewindReqs[len(piAd.rewindReqs)-1].Target
		piAd.mu.Unlock()
		if got != (runtime.TurnRef{TurnID: tc.want, Anchor: "anc-" + tc.want}) {
			t.Fatalf("R3 #3 violated: Rewind(%q, skip %d) target = %+v, want %s", tc.prompt, tc.skip, got, tc.want)
		}
	}
	// Skip past the oldest match: nothing to guess, not_found without the adapter.
	piAd.mu.Lock()
	before := piAd.rewindCount
	piAd.mu.Unlock()
	_, err = env.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_Rewind{Rewind: &pb.Rewind{Session: ref, Prompt: "continue", Skip: 3, DryRun: true}},
	})
	if protocol.CodeOf(err) != protocol.CodeNotFound {
		t.Fatalf("Rewind(continue, skip 3) err = %v, want not_found", err)
	}
	piAd.mu.Lock()
	after := piAd.rewindCount
	piAd.mu.Unlock()
	if after != before {
		t.Fatal("an unmatched legacy target reached the adapter")
	}
}

// --- R3 #9 & #10 (Medium): Prompt-Only Rewind Trims Turn Log + Separate turns.jsonl + 4 KiB Hash Cap ---

func TestR3PromptOnlyRewindLeavesStaleTurns(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	stateDir := filepath.Join(tmp, "runtime")
	holders := newFakeHolderManager()
	piAd := newFakeAdapter(runtime.KindPi)
	piAd.caps.ForkFromTurn = true
	piAd.caps.RewindConversation = true

	env1, err := runtimeenv.New(runtimeenv.Config{
		HomeDir:  tmp,
		StateDir: stateDir,
		Holders:  holders,
		Adapters: []runtime.Adapter{piAd},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := env1.Start(ctx); err != nil {
		t.Fatal(err)
	}
	up1 := newRecordingUplink()
	_ = env1.Attach(ctx, up1, nil)
	rep, err := env1.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{EnvId: "runtime", Cwd: tmp, Launcher: "pi"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	ref := &pb.SessionRef{EnvId: "runtime", SessionId: rep.GetSessionSummary().GetRef().GetSessionId()}
	h := holders.latest()

	for i, p := range []string{"a", "b", "c"} {
		id := "t" + string(rune('1'+i))
		pushWire(h.tr, wireMsg{Type: "turn_start", TurnID: id, NativeAnchor: "anc-" + id, Prompt: p})
		pushWire(h.tr, wireMsg{Type: "turn_end", TurnID: id, Status: "completed"})
	}
	up1.waitFor(t, "3 turns", func(evs []*pb.Envelope) bool {
		n := 0
		for _, ev := range evs {
			for _, it := range ev.GetItemsReport().GetItems() {
				if it.Kind == pb.ItemKind_ITEM_KIND_TEXT && it.Role == pb.Role_ROLE_USER {
					n++
				}
			}
		}
		return n >= 3
	})

	// Legacy prompt-only Rewind (no TurnID/Anchor) targeting "b" MUST trim turns to ["a"]!
	if _, err := env1.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_Rewind{Rewind: &pb.Rewind{Session: ref, Prompt: "  b  "}},
	}); err != nil {
		t.Fatalf("prompt-only Rewind: %v", err)
	}

	// Verify t2 is now gone (CodeNotFound) while t1 still resolves cleanly!
	if _, err := env1.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_Rewind{Rewind: &pb.Rewind{Session: ref, TurnId: "t2", DryRun: true}},
	}); protocol.CodeOf(err) != protocol.CodeNotFound {
		t.Fatalf("R3 #9 violated: t2 still resolvable after prompt-only Rewind to b: err=%v", err)
	}
	env1.Shutdown(ctx)

	// R3 #10: SessionRecord JSON must NOT embed Turns; turns live in separate .turns.jsonl!
	rec := readOnlySessionRecord(t, stateDir)
	if len(rec.Turns) != 0 {
		t.Fatalf("R3 #10 violated: SessionRecord JSON still embeds %d Turns instead of turns.jsonl", len(rec.Turns))
	}

	// Restart env2 and verify turns.jsonl persisted the exact trimmed 1-turn log!
	env2, err := runtimeenv.New(runtimeenv.Config{
		HomeDir:  tmp,
		StateDir: stateDir,
		Holders:  holders,
		Adapters: []runtime.Adapter{piAd},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := env2.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer env2.Shutdown(ctx)
	if _, err := env2.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_Rewind{Rewind: &pb.Rewind{Session: ref, TurnId: "t2", DryRun: true}},
	}); protocol.CodeOf(err) != protocol.CodeNotFound {
		t.Fatalf("after restart, trimmed t2 should return CodeNotFound, got %v", err)
	}
	if _, err := env2.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_Rewind{Rewind: &pb.Rewind{Session: ref, TurnId: "t1", DryRun: true}},
	}); err != nil {
		t.Fatalf("after restart, surviving t1 should still resolve, got %v", err)
	}
}

func TestR3TurnLogAppendOnlyAnd4KiBHashCap(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	stateDir := filepath.Join(tmp, "runtime")
	holders := newFakeHolderManager()
	piAd := newFakeAdapter(runtime.KindPi)
	piAd.caps.RewindConversation = true

	env1, err := runtimeenv.New(runtimeenv.Config{
		HomeDir:  tmp,
		StateDir: stateDir,
		Holders:  holders,
		Adapters: []runtime.Adapter{piAd},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := env1.Start(ctx); err != nil {
		t.Fatal(err)
	}
	up1 := newRecordingUplink()
	_ = env1.Attach(ctx, up1, nil)
	rep, err := env1.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{EnvId: "runtime", Cwd: tmp, Launcher: "pi"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	ref := &pb.SessionRef{EnvId: "runtime", SessionId: rep.GetSessionSummary().GetRef().GetSessionId()}
	h := holders.latest()

	// Three prompts > 4 KiB sharing the exact same 4 KiB prefix:
	// t1 and t3 are identical (6 KiB ending in "AAA"); t2 differs after 4 KiB ("BBB").
	prefix := strings.Repeat("Z", 5000)
	pA := prefix + "AAA"
	pB := prefix + "BBB"
	pushWire(h.tr, wireMsg{Type: "turn_start", TurnID: "t1", NativeAnchor: "anc-t1", Prompt: pA})
	pushWire(h.tr, wireMsg{Type: "turn_end", TurnID: "t1", Status: "completed"})
	pushWire(h.tr, wireMsg{Type: "turn_start", TurnID: "t2", NativeAnchor: "anc-t2", Prompt: pB})
	pushWire(h.tr, wireMsg{Type: "turn_end", TurnID: "t2", Status: "completed"})
	pushWire(h.tr, wireMsg{Type: "turn_start", TurnID: "t3", NativeAnchor: "anc-t3", Prompt: pA})
	pushWire(h.tr, wireMsg{Type: "turn_end", TurnID: "t3", Status: "completed"})

	up1.waitFor(t, "3 long turns", func(evs []*pb.Envelope) bool {
		n := 0
		for _, ev := range evs {
			for _, it := range ev.GetItemsReport().GetItems() {
				if it.Kind == pb.ItemKind_ITEM_KIND_TEXT && it.Role == pb.Role_ROLE_USER {
					n++
				}
			}
		}
		return n >= 3
	})
	env1.Shutdown(ctx)

	// Verify turns.jsonl exists, caps each stored prompt at 4 KiB + len + sha256!
	turnFiles, err := filepath.Glob(filepath.Join(stateDir, "sessions", "*.turns.jsonl"))
	if err != nil || len(turnFiles) != 1 {
		t.Fatalf("expected 1 turns.jsonl file, got %v (err=%v)", turnFiles, err)
	}
	raw, err := os.ReadFile(turnFiles[0])
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"prompt_sha256"`) || !strings.Contains(string(raw), `"prompt_len":5003`) {
		t.Fatalf("R3 #10 violated: expected prompt_sha256 and prompt_len:5003 in turns.jsonl, got len=%d", len(raw))
	}
	// Each line must be well under 5 KiB (4 KiB cap + JSON metadata).
	for i, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if len(line) > 4600 {
			t.Fatalf("R3 #10 violated: turns.jsonl line %d is %d bytes (prompt not capped at 4 KiB)", i, len(line))
		}
	}

	// Restart env2 -> Rewind(t1) MUST NOT hand a truncated 4 KiB prefix as Prompt (R4 #8),
	// and legacy full Prompt+Skip Rewind(Prompt: pA, Skip: 1) MUST match t1 via SHA-256 hash
	// (matching t3 and excluding t2 despite identical 4 KiB prefix) and trim s.turns!
	env2, err := runtimeenv.New(runtimeenv.Config{
		HomeDir:  tmp,
		StateDir: stateDir,
		Holders:  holders,
		Adapters: []runtime.Adapter{piAd},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := env2.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer env2.Shutdown(ctx)
	if _, err := env2.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_Rewind{Rewind: &pb.Rewind{Session: ref, TurnId: "t1", DryRun: true}},
	}); err != nil {
		t.Fatalf("Rewind(t1) after restart: %v", err)
	}
	piAd.mu.Lock()
	got := piAd.rewindReqs[len(piAd.rewindReqs)-1].Target
	piAd.mu.Unlock()
	if got != (runtime.TurnRef{TurnID: "t1", Anchor: "anc-t1"}) {
		t.Fatalf("Rewind(t1) target = %+v, want TurnID t1 and its anchor only", got)
	}
	// Legacy full Prompt+Skip rewind uses stored SHA-256 hash to distinguish pA vs pB and trims turns.
	if _, err := env2.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_Rewind{Rewind: &pb.Rewind{Session: ref, Prompt: pA, Skip: 1, DryRun: false}},
	}); err != nil {
		t.Fatalf("Rewind(Prompt=pA, Skip=1) after restart: %v", err)
	}
	piAd.mu.Lock()
	got = piAd.rewindReqs[len(piAd.rewindReqs)-1].Target
	piAd.mu.Unlock()
	if got != (runtime.TurnRef{TurnID: "t1", Anchor: "anc-t1"}) {
		t.Fatalf("Rewind(Prompt=pA, Skip=1) target = %+v, want t1 by the full-text hash", got)
	}
	if _, err := env2.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_Rewind{Rewind: &pb.Rewind{Session: ref, TurnId: "t2", DryRun: true}},
	}); protocol.CodeOf(err) != protocol.CodeNotFound {
		t.Fatalf("R3 #10 violated: hash-matched Rewind(pA, Skip=1) should have trimmed t1..t3 (t2 gone), got %v", err)
	}
}

// --- R3 #5 (Medium): Size Guard Non-Image Path Pass, JSON Escape, Inbox Stat, Chinese Errors ---

type inboxStatFileStore struct {
	inboxPaths map[string]string
}

func (f *inboxStatFileStore) Put(*pb.PutFile) (bool, error)            { return false, nil }
func (f *inboxStatFileStore) Read(*pb.ReadBlob) (*pb.BlobPart, error)  { return nil, nil }
func (f *inboxStatFileStore) InboxDir(string) string                   { return "" }
func (f *inboxStatFileStore) Adopt(string, []*pb.Attachment)           {}
func (f *inboxStatFileStore) Annotate([]*pb.Item)                      {}
func (f *inboxStatFileStore) StoreBlob(string, []byte) (string, error) { return "", nil }
func (f *inboxStatFileStore) ReadBlobBytes(string, string) (string, []byte, error) {
	return "", nil, errors.New("not found")
}
func (f *inboxStatFileStore) Share(string) (*pb.Attachment, error) { return nil, nil }
func (f *inboxStatFileStore) Fetchable(string) bool                { return false }
func (f *inboxStatFileStore) Inbox(_ string, a *pb.Attachment) (string, error) {
	if p, ok := f.inboxPaths[a.GetBlobId()]; ok {
		return p, nil
	}
	return "", nil
}

func TestR3SizeGuardRejectsNonImageFilesSentByPath(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	holders := newFakeHolderManager()
	ad := newFakeAdapter(runtime.KindClaude)

	// Create a real 5 MiB PNG on disk in Inbox, while client lies and claims Size=10 bytes!
	realImgPath := filepath.Join(tmp, "real-5mb.png")
	if err := os.WriteFile(realImgPath, make([]byte, 5<<20), 0o600); err != nil {
		t.Fatal(err)
	}
	realVidPath := filepath.Join(tmp, "clip-7mb.mp4")
	if err := os.WriteFile(realVidPath, make([]byte, 7<<20), 0o600); err != nil {
		t.Fatal(err)
	}

	fs := &inboxStatFileStore{
		inboxPaths: map[string]string{
			strings.Repeat("a", 32): realVidPath,
			strings.Repeat("b", 32): realImgPath,
		},
	}
	env, err := runtimeenv.New(runtimeenv.Config{
		HomeDir:  tmp,
		StateDir: filepath.Join(tmp, "runtime"),
		Holders:  holders,
		Adapters: []runtime.Adapter{ad},
		Files:    fs,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer env.Shutdown(ctx)

	rep, err := env.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{EnvId: "runtime", Cwd: tmp, Launcher: "claude"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	ref := &pb.SessionRef{EnvId: "runtime", SessionId: rep.GetSessionSummary().GetRef().GetSessionId()}

	// 1. 7 MiB video (non-image, passed by path) MUST be allowed!
	if _, err := env.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{
			Session: ref,
			Text:    "look at this clip",
			Attachments: []*pb.Attachment{{
				BlobId: strings.Repeat("a", 32),
				Name:   "clip.mp4",
				Mime:   "video/mp4",
				Size:   7 << 20,
			}},
		}},
	}); err != nil {
		t.Fatalf("R3 #5 violated: non-image 7 MiB video refused by size guard: %v", err)
	}

	// 2. 7 MiB PDF (non-image, passed by path) MUST also be allowed!
	if _, err := env.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{
			Session: ref,
			Text:    "read this pdf",
			Attachments: []*pb.Attachment{{
				BlobId: strings.Repeat("c", 32),
				Name:   "spec.pdf",
				Mime:   "application/pdf",
				Size:   7 << 20,
			}},
		}},
	}); err != nil {
		t.Fatalf("R3 #5 violated: non-image 7 MiB PDF refused by size guard: %v", err)
	}

	// 3. 1.5 MiB of '<' expands 6x to 9 MiB in encoding/json (> 6 MiB limit) -> MUST be rejected!
	_, err = env.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{
			Session: ref,
			Text:    strings.Repeat("<", (3<<20)/2),
		}},
	})
	if protocol.CodeOf(err) != protocol.CodeInvalid || !strings.Contains(err.Error(), "太长") || strings.Contains(err.Error(), "图片") {
		t.Fatalf("R3 #5 / R4 text message violated: 1.5 MiB of '<' should be rejected as pure-text too long without mentioning images, got %v", err)
	}

	// 4. Real 5 MiB Inbox PNG with client-lied Size=10 MUST be stat'd and rejected (~6.67 MiB base64 > 6 MiB)!
	_, err = env.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{
			Session: ref,
			Text:    "check lied size image",
			Attachments: []*pb.Attachment{{
				BlobId: strings.Repeat("b", 32),
				Name:   "real-5mb.png",
				Mime:   "image/png",
				Size:   10, // client lied!
			}},
		}},
	})
	if protocol.CodeOf(err) != protocol.CodeInvalid || !strings.Contains(err.Error(), "太大") {
		t.Fatalf("R3 #5 violated: real 5 MiB Inbox PNG with lied Size=10 must be rejected via os.Stat, got %v", err)
	}
	for _, r := range err.Error() {
		if r >= '0' && r <= '9' {
			t.Fatalf("R3 #5 violated: user-facing too-large message must not expose raw byte counts: %q", err.Error())
		}
	}
}

// --- R3 #11 (Low): Sleeping Record With Unacked Exit Is Preserved On Start ---

func TestR3SleepingRecordWithUnackedExitIsDeleted(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	stateDir := filepath.Join(tmp, "runtime")
	_ = os.MkdirAll(filepath.Join(stateDir, "sessions"), 0o700)
	holders := newFakeHolderManager()
	ad := newFakeAdapter(runtime.KindClaude)
	spool := runtimetest.NewManualTransport()
	exitSeq := spool.PushExit(0, "")
	holders.holders["h-idle"] = &fakeHolderEntry{
		holderID:         "h-idle",
		sessionKey:       "s_idle",
		tr:               spool,
		completedUnacked: true,
	}
	st, _ := json.Marshal(map[string]any{"exited": true, "exit_reason": string(runtime.CloseIdleReleased)})
	rec := runtimeenv.SessionRecord{
		Version:    1,
		SessionKey: "s_idle",
		SessionID:  "claude:idle-1",
		Sleeping:   true,
		State: runtime.RunnerState{
			Version:      1,
			Ref:          runtime.SessionRef{Agent: runtime.KindClaude, NativeID: "idle-1"},
			HolderID:     "h-idle",
			LastSeq:      exitSeq,
			AdapterState: st,
			Launcher:     runtime.LauncherConfig{Name: "claude", Agent: runtime.KindClaude, Command: []string{"claude"}},
			Cwd:          tmp,
		},
	}
	b, _ := json.Marshal(rec)
	_ = os.WriteFile(filepath.Join(stateDir, "sessions", "s_idle.json"), b, 0o600)

	env, err := runtimeenv.New(runtimeenv.Config{
		HomeDir:  tmp,
		StateDir: stateDir,
		Holders:  holders,
		Adapters: []runtime.Adapter{ad},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer env.Shutdown(ctx)
	up := newRecordingUplink()
	_ = env.Attach(ctx, up, nil)

	sleeping := false
	for _, ev := range up.snapshot() {
		for _, ds := range ev.GetSessionsReport().GetSessions() {
			if ds.SessionId == "claude:idle-1" && ds.Sleeping {
				sleeping = true
			}
		}
	}
	matches, _ := filepath.Glob(filepath.Join(stateDir, "sessions", "*.json"))
	if !sleeping || len(matches) == 0 {
		t.Fatalf("R3 #11 violated: idle-released (sleeping) session lost after crash between persist and Ack (sleeping=%v records=%d)",
			sleeping, len(matches))
	}
}

// --- R3 #7 (Medium): Degraded / Faulted Sessions Hold Rule 3 activeNative ---

func TestR3DegradedSessionDoesNotHoldRule3(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	stateDir := filepath.Join(tmp, "runtime")
	holders := newFakeHolderManager()
	ad := newFakeAdapter(runtime.KindClaude)

	env1, _ := runtimeenv.New(runtimeenv.Config{HomeDir: tmp, StateDir: stateDir, Holders: holders, Adapters: []runtime.Adapter{ad}})
	_ = env1.Start(ctx)
	rep, err := env1.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{EnvId: "runtime", Cwd: tmp, Launcher: "claude"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	sid := rep.GetSessionSummary().GetRef().GetSessionId()
	env1.Shutdown(ctx)

	ad.mu.Lock()
	ad.attachErr = errors.New("attach failure")
	ad.mu.Unlock()
	env2, _ := runtimeenv.New(runtimeenv.Config{
		HomeDir:          tmp,
		StateDir:         stateDir,
		Holders:          holders,
		Adapters:         []runtime.Adapter{ad},
		ReconnectBackoff: []time.Duration{time.Hour},
	})
	_ = env2.Start(ctx)
	defer env2.Shutdown(ctx)

	holders.mu.Lock()
	before := len(holders.holders)
	holders.mu.Unlock()

	_, err = env2.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{
			EnvId:                "runtime",
			Cwd:                  tmp,
			Launcher:             "claude",
			ResumeAgentSessionId: sid,
		}},
	})
	holders.mu.Lock()
	after := len(holders.holders)
	holders.mu.Unlock()
	if err == nil || after != before {
		t.Fatalf("R3 #7 violated: second holder opened on %s while degraded session holder is alive (err=%v holders %d->%d)",
			sid, err, before, after)
	}
}

// --- R3 #4 (Medium): Cross-Process Attach Circuit Breaker, Faulted Send Retry, & Panic Drain ---

func TestR3CrossProcessAttachCircuitBreakerAndFaultedRecovery(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	stateDir := filepath.Join(tmp, "runtime")
	holders := newFakeHolderManager()
	ad := newFakeAdapter(runtime.KindClaude)

	// Start a real session and shut down cleanly to get a persisted record with AttachAttempts=0.
	env1, _ := runtimeenv.New(runtimeenv.Config{HomeDir: tmp, StateDir: stateDir, Holders: holders, Adapters: []runtime.Adapter{ad}})
	_ = env1.Start(ctx)
	rep, err := env1.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{EnvId: "runtime", Cwd: tmp, Launcher: "claude"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	sid := rep.GetSessionSummary().GetRef().GetSessionId()
	ref := &pb.SessionRef{EnvId: "runtime", SessionId: sid}
	h := holders.latest()
	env1.Shutdown(ctx)

	// Simulate 2 daemon crashes inside an adapter goroutine before any checkpoint persisted:
	// Start writes AttachAttempts=1, process dies (no Shutdown); next Start writes AttachAttempts=2,
	// process dies; 3rd Start MUST see AttachAttempts>=2 and mark Faulted WITHOUT calling ad.Attach!
	for attempt := 1; attempt <= 2; attempt++ {
		rec := readOnlySessionRecord(t, stateDir)
		rec.AttachAttempts = attempt
		b, _ := json.Marshal(rec)
		matches, _ := filepath.Glob(filepath.Join(stateDir, "sessions", "*.json"))
		if err := os.WriteFile(matches[0], b, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	ad.mu.Lock()
	attachesBefore := ad.attachCount
	ad.mu.Unlock()

	env2, _ := runtimeenv.New(runtimeenv.Config{HomeDir: tmp, StateDir: stateDir, Holders: holders, Adapters: []runtime.Adapter{ad}})
	if err := env2.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer env2.Shutdown(ctx)

	ad.mu.Lock()
	attachesAfter := ad.attachCount
	ad.mu.Unlock()
	if attachesAfter != attachesBefore {
		t.Fatalf("R3 #4 violated: Start called ad.Attach (%d->%d) despite AttachAttempts==2 circuit breaker",
			attachesBefore, attachesAfter)
	}
	recFault := readOnlySessionRecord(t, stateDir)
	if !recFault.Faulted {
		t.Fatal("R3 #4 violated: expected Faulted=true persisted once AttachAttempts reached 2")
	}

	// Faulted exit path: SendMessage retries Attach ONCE, clears Faulted on success,
	// and subsequent CheckpointEvent resets AttachAttempts to 0 on disk!
	if _, err := env2.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{Session: ref, Text: "recover me"}},
	}); err != nil {
		t.Fatalf("R3 #4 violated: SendMessage on Faulted session failed to retry Attach: %v", err)
	}
	seq := pushWire(h.tr, wireMsg{Type: "turn_start", TurnID: "t-rec", Prompt: "recover me"})
	deadline := time.After(3 * time.Second)
	for {
		rec := readOnlySessionRecord(t, stateDir)
		if !rec.Faulted && rec.AttachAttempts == 0 && rec.State.LastSeq >= seq {
			break
		}
		select {
		case <-deadline:
			t.Fatalf("R3 #4 violated: checkpoint after recovery did not clear Faulted/AttachAttempts (rec=%+v)", rec)
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// --- R3 #6 (Medium): Busy Mid-Turn Steer Overflow Keeps Running Turn Completing (Real Holder) ---

func TestR3BusySteerOverflowKeepsRunningTurnCompletingRealHolder(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	stateDir := filepath.Join(tmp, "runtime")

	baseTmp := ""
	if goruntime.GOOS != "windows" {
		baseTmp = "/tmp"
	}
	homeDir, err := os.MkdirTemp(baseTmp, "bfr3s")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(homeDir) })

	installedBin := holderbin.InstalledPath(homeDir, holderproto.Version, goruntime.GOOS)
	if err := os.MkdirAll(filepath.Dir(installedBin), 0o755); err != nil {
		t.Fatal(err)
	}
	repoRoot, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	buildCmd := exec.CommandContext(ctx, "go", "build", "-o", installedBin, "./cmd/bonfire-holder")
	buildCmd.Dir = repoRoot
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("build bonfire-holder: %v\n%s", err, string(out))
	}

	realMgr := runtimeenv.NewProcessHolderManager(homeDir, "")
	launcher := runtime.LauncherConfig{
		Name:    "claude",
		Agent:   runtime.KindClaude,
		Command: helperArgv(t),
		Env: map[string]string{
			"PATH":                     os.Getenv("PATH"),
			"BONFIRE_TEST_HELPER_MODE": "holder-wire-busy",
		},
	}
	ad := newFakeAdapter(runtime.KindClaude)
	env, err := runtimeenv.New(runtimeenv.Config{
		HomeDir:      homeDir,
		StateDir:     stateDir,
		Holders:      realMgr,
		Adapters:     []runtime.Adapter{ad},
		Launchers:    []runtime.LauncherConfig{launcher},
		MaxSendBytes: 16 << 20, // let >8 MiB reach real bonfire-holder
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
		Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{EnvId: "runtime", Cwd: tmp, Launcher: "claude"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	sid := rep.GetSessionSummary().GetRef().GetSessionId()
	ref := &pb.SessionRef{EnvId: "runtime", SessionId: sid}

	ad.mu.Lock()
	holderID := ad.activeRunner.HolderID()
	ad.mu.Unlock()
	var meta discovery.Metadata
	if hs, serr := realMgr.Scan(ctx); serr == nil {
		for _, h := range hs {
			if h.HolderID == holderID {
				meta, _ = discovery.Load(discovery.Path(h.SessionDir))
			}
		}
	}
	t.Cleanup(func() {
		if rem, serr := realMgr.Scan(context.Background()); serr == nil {
			for _, h := range rem {
				_ = realMgr.StopHolder(context.Background(), h.HolderID, true)
			}
		}
		if meta.PID > 0 && discovery.ProcessMatches(meta) {
			t.Errorf("R3 #14 violated: holder pid %d leaked after busy steer overflow test", meta.PID)
		}
	})

	// 1. Start an active turn so the session is WORKING.
	if _, err := env.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{Session: ref, Text: "BEGIN_TURN"}},
	}); err != nil {
		t.Fatalf("BEGIN_TURN: %v", err)
	}
	up.waitFor(t, "session WORKING", func(evs []*pb.Envelope) bool {
		for _, ev := range evs {
			for _, ds := range ev.GetSessionsReport().GetSessions() {
				if ds.SessionId == sid && ds.HostStatus == pb.HostStatus_HOST_STATUS_WORKING {
					return true
				}
			}
		}
		return false
	})

	// 2. While busy, send an oversized (>8 MiB) mid-turn steer -> rejected by real holder!
	_, err = env.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{
			Session:  ref,
			Text:     strings.Repeat("S", (8<<20)+1024),
			Delivery: string(runtime.WhenSteer),
		}},
	})
	if protocol.CodeOf(err) != protocol.CodeInvalid || !strings.Contains(err.Error(), "没发出去") {
		t.Fatalf("R3 #6 / R4 violated: expected Chinese overflow error while busy, got %v", err)
	}

	// 3. Tell the SAME running turn inside the SAME real holder to finish -> MUST complete cleanly!
	if _, err := env.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{
			Session:  ref,
			Text:     "FINISH_TURN",
			Delivery: string(runtime.WhenSteer),
		}},
	}); err != nil {
		t.Fatalf("R3 #6 violated: follow-up steer on SAME holder failed: %v", err)
	}
	up.waitFor(t, "running turn completed cleanly on same holder", func(evs []*pb.Envelope) bool {
		sawAnswer := false
		sawIdleAfter := false
		for _, ev := range evs {
			for _, it := range ev.GetItemsReport().GetItems() {
				if it.Text == "turn-finished-cleanly" {
					sawAnswer = true
				}
			}
			if sawAnswer {
				for _, ds := range ev.GetSessionsReport().GetSessions() {
					if ds.SessionId == sid && ds.HostStatus == pb.HostStatus_HOST_STATUS_DONE && !ds.Sleeping {
						sawIdleAfter = true
					}
				}
			}
		}
		return sawAnswer && sawIdleAfter
	})

	ad.mu.Lock()
	afterHolderID := ad.activeRunner.HolderID()
	ad.mu.Unlock()
	if afterHolderID != holderID {
		t.Fatalf("R3 #6 violated: holder changed during busy steer overflow (%s -> %s)", holderID, afterHolderID)
	}

	// Cleanly end session and wait for real holder to exit before Shutdown (#14).
	if _, err := env.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_EndSession{EndSession: &pb.EndSession{Session: ref, Force: true}},
	}); err != nil {
		t.Fatal(err)
	}
	deadline := time.After(5 * time.Second)
	for {
		rem, serr := realMgr.Scan(ctx)
		if serr == nil && len(rem) == 0 && (meta.PID == 0 || !discovery.ProcessMatches(meta)) {
			break
		}
		select {
		case <-deadline:
			t.Fatalf("R3 #14 violated: holder did not exit after EndSession (rem=%+v)", rem)
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// --- R3 #12 (Low): Unreadable Terminated Spool Restores Sleeping; No Orphan Disk Record ---

func TestR3UnreadableTerminatedSpoolRestoresSleepingAndNoOrphanRecord(t *testing.T) {
	ctx := context.Background()

	t.Run("terminated_unreadable_spool_resumable_becomes_sleeping", func(t *testing.T) {
		tmp := t.TempDir()
		stateDir := filepath.Join(tmp, "runtime")
		_ = os.MkdirAll(filepath.Join(stateDir, "sessions"), 0o700)
		holders := newFakeHolderManager()
		holders.connectErr = errors.New("corrupt spool")
		ad := newFakeAdapter(runtime.KindClaude) // Caps.Resume = true

		holders.holders["h-bad"] = &fakeHolderEntry{
			holderID:         "h-bad",
			sessionKey:       "s_bad",
			completedUnacked: true,
			terminated:       true,
		}
		rec := runtimeenv.SessionRecord{
			Version:    1,
			SessionKey: "s_bad",
			SessionID:  "claude:bad-1",
			State: runtime.RunnerState{
				Version:  1,
				Ref:      runtime.SessionRef{Agent: runtime.KindClaude, NativeID: "bad-1"},
				HolderID: "h-bad",
				Launcher: runtime.LauncherConfig{Name: "claude", Agent: runtime.KindClaude, Command: []string{"claude"}},
				Cwd:      tmp,
			},
		}
		b, _ := json.Marshal(rec)
		_ = os.WriteFile(filepath.Join(stateDir, "sessions", "s_bad.json"), b, 0o600)

		env, _ := runtimeenv.New(runtimeenv.Config{HomeDir: tmp, StateDir: stateDir, Holders: holders, Adapters: []runtime.Adapter{ad}})
		if err := env.Start(ctx); err != nil {
			t.Fatal(err)
		}
		defer env.Shutdown(ctx)
		up := newRecordingUplink()
		_ = env.Attach(ctx, up, nil)

		foundSleeping := false
		for _, ev := range up.snapshot() {
			for _, ds := range ev.GetSessionsReport().GetSessions() {
				if ds.SessionId == "claude:bad-1" && ds.Sleeping {
					foundSleeping = true
				}
			}
		}
		if !foundSleeping {
			t.Fatal("R3 #12 violated: resumable session with unreadable terminated spool did not restore as sleeping")
		}
	})

	t.Run("unreadable_spool_no_resume_no_history_removes_orphan_record", func(t *testing.T) {
		tmp := t.TempDir()
		stateDir := filepath.Join(tmp, "runtime")
		_ = os.MkdirAll(filepath.Join(stateDir, "sessions"), 0o700)
		holders := newFakeHolderManager()
		holders.connectErr = errors.New("corrupt spool")
		ad := newFakeAdapter(runtime.KindClaude)
		ad.caps.Resume = false
		ad.caps.ReadNativeHistory = false

		holders.holders["h-orphan"] = &fakeHolderEntry{
			holderID:         "h-orphan",
			sessionKey:       "s_orphan",
			completedUnacked: true,
			terminated:       true,
		}
		rec := runtimeenv.SessionRecord{
			Version:    1,
			SessionKey: "s_orphan",
			SessionID:  "claude:orphan-1",
			State: runtime.RunnerState{
				Version:  1,
				Ref:      runtime.SessionRef{Agent: runtime.KindClaude, NativeID: "orphan-1"},
				HolderID: "h-orphan",
				Launcher: runtime.LauncherConfig{Name: "claude", Agent: runtime.KindClaude, Command: []string{"claude"}},
				Cwd:      tmp,
			},
		}
		b, _ := json.Marshal(rec)
		_ = os.WriteFile(filepath.Join(stateDir, "sessions", "s_orphan.json"), b, 0o600)

		env, _ := runtimeenv.New(runtimeenv.Config{HomeDir: tmp, StateDir: stateDir, Holders: holders, Adapters: []runtime.Adapter{ad}})
		if err := env.Start(ctx); err != nil {
			t.Fatal(err)
		}
		defer env.Shutdown(ctx)

		matches, _ := filepath.Glob(filepath.Join(stateDir, "sessions", "*.json"))
		if len(matches) != 0 {
			t.Fatalf("R3 #12 violated: orphan session record left on disk when !Resume && !ReadNativeHistory: %v", matches)
		}
	})
}

// --- R3 #15 (Appended): Launcher.Env Secrets Stay 0600/0700 On Disk and Never Leak to Logs, Hub, or Doctor ---

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestR3LauncherEnvSecretNeverLeaksAndFilesAre0600(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	stateDir := filepath.Join(tmp, "runtime")
	holders := newFakeHolderManager()
	ad := newFakeAdapter(runtime.KindClaude)

	const (
		secretToken   = "sk-secret-token-r3-15-do-not-leak"
		secretGateway = "https://secret-gateway.internal.example/v1"
	)

	launcher := runtime.LauncherConfig{
		Name:        "claude-gw",
		Agent:       runtime.KindClaude,
		Command:     []string{"claude", "-p"},
		Description: "Claude custom gateway",
		Env: map[string]string{
			"ANTHROPIC_AUTH_TOKEN": secretToken,
			"ANTHROPIC_BASE_URL":   secretGateway,
		},
	}

	logBuf := &lockedBuffer{}
	logger := slog.New(slog.NewTextHandler(logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))

	newEnv := func() *runtimeenv.Env {
		env, err := runtimeenv.New(runtimeenv.Config{
			HomeDir:   tmp,
			StateDir:  stateDir,
			Holders:   holders,
			Adapters:  []runtime.Adapter{ad},
			Launchers: []runtime.LauncherConfig{launcher},
			Log:       logger,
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

	// Exercise doctor / ProbeAgents / RefreshSetup / BuildSetupCheck.
	probes := env1.ProbeAgents(ctx)
	for _, p := range probes {
		if len(p.Launcher.Env) != 0 {
			t.Fatalf("R3 #15 violated: AgentProbeSummary.Launcher.Env not redacted: %+v", p.Launcher.Env)
		}
	}
	sc := env1.RefreshSetup(ctx)

	// Exercise ListLaunchers RPC.
	llRep, err := env1.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_ListLaunchers{ListLaunchers: &pb.ListLaunchers{}}})
	if err != nil {
		t.Fatal(err)
	}

	// Open session, run a turn (writes both .json and .turns.jsonl), update options, and shut down.
	startRep, err := env1.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{
			EnvId:    "runtime",
			Cwd:      tmp,
			Launcher: "claude-gw",
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	ref := startRep.GetSessionSummary().GetRef()
	h := holders.latest()

	pushWire(h.tr, wireMsg{Type: "turn_start", TurnID: "t1", Prompt: "hello"})
	pushWire(h.tr, wireMsg{Type: "message", TurnID: "t1", Role: "assistant", Text: "world"})
	pushWire(h.tr, wireMsg{Type: "turn_end", TurnID: "t1", Status: "completed"})
	up1.waitFor(t, "turn finished", func(evs []*pb.Envelope) bool {
		for _, ev := range evs {
			for _, it := range ev.GetItemsReport().GetItems() {
				if it.Text == "world" {
					return true
				}
			}
		}
		return false
	})
	if _, err := env1.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_SetSessionOptions{SetSessionOptions: &pb.SetSessionOptions{Session: ref, Model: "model-1"}},
	}); err != nil {
		t.Fatal(err)
	}
	env1.Shutdown(ctx)

	// 1. Verify disk directory (0700) and file (0600) permissions on Unix.
	if goruntime.GOOS != "windows" {
		for _, d := range []string{stateDir, filepath.Join(stateDir, "sessions")} {
			info, err := os.Stat(d)
			if err != nil {
				t.Fatalf("stat %s: %v", d, err)
			}
			if perm := info.Mode().Perm(); perm != 0o700 {
				t.Fatalf("R3 #15 violated: dir %s perm = %#o, want 0700", d, perm)
			}
		}
		entries, err := os.ReadDir(filepath.Join(stateDir, "sessions"))
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) < 2 {
			t.Fatalf("expected .json and .turns.jsonl files, got %d", len(entries))
		}
		for _, ent := range entries {
			p := filepath.Join(stateDir, "sessions", ent.Name())
			info, err := os.Stat(p)
			if err != nil {
				t.Fatal(err)
			}
			if perm := info.Mode().Perm(); perm != 0o600 {
				t.Fatalf("R3 #15 violated: file %s perm = %#o, want 0600", p, perm)
			}
		}
	}

	// 2. Restart env2, reattach, and report to hub again.
	env2 := newEnv()
	if err := env2.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer env2.Shutdown(ctx)
	up2 := newRecordingUplink()
	if err := env2.Attach(ctx, up2, nil); err != nil {
		t.Fatal(err)
	}

	// 3. Assert secrets NEVER appear in logs, doctor outputs, RPC replies, or hub envelopes!
	checkNoSecret := func(where, content string) {
		t.Helper()
		for _, secret := range []string{secretToken, secretGateway} {
			if strings.Contains(content, secret) {
				t.Fatalf("R3 #15 violated: Launcher.Env secret %q leaked into %s", secret, where)
			}
		}
	}

	checkNoSecret("slog output", logBuf.String())
	checkNoSecret("ProbeAgents output", fmt.Sprintf("%+v", probes))
	if b, err := protojson.Marshal(sc); err == nil {
		checkNoSecret("SetupCheck", string(b))
	}
	for name, msg := range map[string]*pb.Envelope{
		"ListLaunchers": llRep,
		"StartSession":  startRep,
	} {
		if b, err := protojson.Marshal(msg); err == nil {
			checkNoSecret(name+" reply", string(b))
		}
	}
	for i, ev := range append(up1.snapshot(), up2.snapshot()...) {
		b, err := protojson.Marshal(ev)
		if err != nil {
			t.Fatal(err)
		}
		checkNoSecret(fmt.Sprintf("hub envelope #%d", i), string(b))
	}
}
