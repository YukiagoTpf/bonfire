package runtimeenv_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protojson"

	"github.com/YukiagoTpf/bonfire/internal/daemon"
	"github.com/YukiagoTpf/bonfire/internal/daemon/runtimeenv"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

// TestHelperProcess serves as a cross-platform subprocess for DaemonHost.Exec
// and ProcessHolderManager integration tests.
func TestHelperProcess(t *testing.T) {
	mode := os.Getenv("BONFIRE_TEST_HELPER_MODE")
	if mode == "" {
		return
	}
	switch mode {
	case "exec-echo":
		// Emit >200 KiB to stderr to prove continuous stderr draining never deadlocks stdout.
		stderrChunk := strings.Repeat("E", 4096) + "\n"
		for i := 0; i < 60; i++ {
			_, _ = os.Stderr.WriteString(stderrChunk)
		}
		// Echo every stdin line back to stdout prefixed with "ECHO:".
		// Also emit one line with env check when requested.
		br := bufio.NewReaderSize(os.Stdin, 256<<10)
		for {
			line, err := br.ReadString('\n')
			if len(line) > 0 {
				trimmed := strings.TrimRight(line, "\r\n")
				if trimmed == "CHECK_ENV" {
					fmt.Fprintf(os.Stdout, "ENV:CLAUDECODE=%q:ANTHROPIC_BASE_URL=%q\n",
						os.Getenv("CLAUDECODE"), os.Getenv("ANTHROPIC_BASE_URL"))
				} else {
					fmt.Fprintf(os.Stdout, "ECHO:%s\n", trimmed)
				}
			}
			if err != nil {
				break
			}
		}
		os.Exit(0)

	case "exec-hang":
		fmt.Fprintln(os.Stdout, "READY")
		// Actually sleep until killed by ctx cancellation or Close() (unlike
		// select{}, which triggers Go's deadlock detector and exits immediately).
		time.Sleep(10 * time.Minute)
		os.Exit(0)

	case "holder-agent":
		// Simple line-oriented agent for real bonfire-holder integration test.
		br := bufio.NewReader(os.Stdin)
		fmt.Fprintln(os.Stdout, `{"type":"ready"}`)
		for {
			line, err := br.ReadString('\n')
			if len(line) > 0 {
				trimmed := strings.TrimSpace(line)
				if trimmed == "EXIT" {
					fmt.Fprintln(os.Stdout, `{"type":"bye"}`)
					os.Exit(0)
				}
				fmt.Fprintf(os.Stdout, "{\"type\":\"echo\",\"data\":%q}\n", trimmed)
			}
			if err != nil {
				os.Exit(0)
			}
		}

	case "holder-wire-crash":
		// Speaks fakeAdapter wireMsg JSON lines and crashes with exit code 2 on
		// receiving a "send" with text "CRASH".
		br := bufio.NewReader(os.Stdin)
		for {
			line, err := br.ReadString('\n')
			if len(line) > 0 {
				var msg map[string]any
				if json.Unmarshal([]byte(strings.TrimSpace(line)), &msg) == nil {
					text, _ := msg["text"].(string)
					if text == "START_TURN" {
						fmt.Fprintln(os.Stdout, `{"type":"turn_start","turn_id":"t-crash-1","prompt":"run task"}`)
						fmt.Fprintln(os.Stdout, `{"type":"tool_start","turn_id":"t-crash-1","id":"tool-1","name":"Bash","kind":"command","summary":"ls"}`)
						fmt.Fprintln(os.Stdout, `{"type":"perm_req","turn_id":"t-crash-1","native_key":"perm-1","tool":"Bash","summary":"Run rm?"}`)
					} else if text == "CRASH" {
						os.Exit(2)
					}
				}
			}
			if err != nil {
				os.Exit(0)
			}
		}

	case "holder-wire-busy":
		// Speaks fakeAdapter wireMsg JSON lines for busy mid-turn steer overflow tests:
		// "BEGIN_TURN" opens turn t-busy-1, "FINISH_TURN" outputs assistant answer & closes it.
		br := bufio.NewReader(os.Stdin)
		for {
			line, err := br.ReadString('\n')
			if len(line) > 0 {
				var msg map[string]any
				if json.Unmarshal([]byte(strings.TrimSpace(line)), &msg) == nil {
					text, _ := msg["text"].(string)
					switch text {
					case "BEGIN_TURN":
						fmt.Fprintln(os.Stdout, `{"type":"turn_start","turn_id":"t-busy-1","prompt":"long work"}`)
					case "FINISH_TURN":
						fmt.Fprintln(os.Stdout, `{"type":"message","turn_id":"t-busy-1","role":"assistant","text":"turn-finished-cleanly"}`)
						fmt.Fprintln(os.Stdout, `{"type":"turn_end","turn_id":"t-busy-1","status":"completed"}`)
					}
				}
			}
			if err != nil {
				os.Exit(0)
			}
		}
	}
}

func helperArgv(t *testing.T) []string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return []string{exe, "-test.run=^TestHelperProcess$"}
}

// --- B1: Buffered-channel shutdown drains events before persisting final CheckpointEvent ---

func TestB1ShutdownDetachFirstDrainsAndPersistsFinalCheckpoint(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	stateDir := filepath.Join(tmp, "runtime")
	holders := newFakeHolderManager()
	ad := newFakeAdapter(runtime.KindClaude)

	newEnv := func() *runtimeenv.Env {
		env, err := runtimeenv.New(runtimeenv.Config{
			HomeDir:         tmp,
			StateDir:        stateDir,
			Holders:         holders,
			Adapters:        []runtime.Adapter{ad},
			PersistInterval: 10 * time.Second, // long interval so Shutdown must flush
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
		Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{EnvId: "runtime", Cwd: tmp, Launcher: "claude"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	sid := rep.GetSessionSummary().GetRef().GetSessionId()
	h := holders.latest()

	pushWire(h.tr, wireMsg{Type: "turn_start", TurnID: "t1", Prompt: "start"})
	seqDelta := pushWire(h.tr, wireMsg{Type: "text_delta", TurnID: "t1", Delta: "part-1"})
	seqMsg := pushWire(h.tr, wireMsg{Type: "message", TurnID: "t1", Role: "assistant", Text: "before-shutdown"})

	up1.waitFor(t, "before-shutdown message", func(evs []*pb.Envelope) bool {
		for _, ev := range evs {
			for _, it := range ev.GetItemsReport().GetItems() {
				if it.Text == "before-shutdown" {
					return true
				}
			}
		}
		return false
	})

	// Shutdown detaches first, drains remaining events up through CloseDetached,
	// and persists final CheckpointEvent covering seqMsg (even though PersistInterval hasn't ticked!).
	env1.Shutdown(ctx)
	rec := readSingleSessionRecord(t, stateDir)
	if rec.State.LastSeq != seqMsg || rec.State.LastSeq <= seqDelta {
		t.Fatalf("Shutdown persisted LastSeq = %d, want %d (> %d)", rec.State.LastSeq, seqMsg, seqDelta)
	}

	// Push post-shutdown message while daemon is down, then restart and verify seamless recovery with zero duplicates.
	pushWire(h.tr, wireMsg{Type: "message", TurnID: "t1", Role: "assistant", Text: "after-restart"})
	pushWire(h.tr, wireMsg{Type: "turn_end", TurnID: "t1", Status: "completed"})

	env2 := newEnv()
	if err := env2.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer env2.Shutdown(ctx)
	up2 := newRecordingUplink()
	if err := env2.Attach(ctx, up2, []*pb.ItemCursor{{
		EnvId: "runtime", SessionId: sid, History: rec.State.HistoryID, Cursor: fmt.Sprintf("%d", rec.ItemCursor),
	}}); err != nil {
		t.Fatal(err)
	}
	evs2 := up2.waitFor(t, "after-restart message", func(evs []*pb.Envelope) bool {
		for _, ev := range evs {
			for _, it := range ev.GetItemsReport().GetItems() {
				if it.Text == "after-restart" {
					return true
				}
			}
		}
		return false
	})
	for _, ev := range evs2 {
		for _, it := range ev.GetItemsReport().GetItems() {
			if it.Text == "before-shutdown" {
				t.Fatal("duplicate pre-shutdown message re-emitted after restart")
			}
		}
	}
}

// --- B2: Final Ack + Detach on EndSession/Crash & Untracked Holder Cleanup in Start ---

func TestB2EndSessionFinalAckAndUntrackedHolderCleanup(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	stateDir := filepath.Join(tmp, "runtime")
	holders := newFakeHolderManager()
	ad := newFakeAdapter(runtime.KindClaude)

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

	pushWire(h.tr, wireMsg{Type: "turn_start", TurnID: "t1", Prompt: "bye"})
	pushWire(h.tr, wireMsg{Type: "turn_end", TurnID: "t1", Status: "completed"})
	up.waitFor(t, "turn done", func(evs []*pb.Envelope) bool {
		for _, ev := range evs {
			for _, ds := range ev.GetSessionsReport().GetSessions() {
				if ds.SessionId == sid && ds.HostStatus == pb.HostStatus_HOST_STATUS_DONE {
					return true
				}
			}
		}
		return false
	})

	// EndSession closes the agent -> StreamExit arrives -> handleSessionClosed MUST
	// Ack the final exit seq and Detach BEFORE deleting the session record!
	if _, err := env.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_EndSession{EndSession: &pb.EndSession{
			Session: &pb.SessionRef{EnvId: "runtime", SessionId: sid},
			Force:   true,
		}},
	}); err != nil {
		t.Fatalf("EndSession: %v", err)
	}

	// Wait until session disappears from SessionsReport and record is deleted.
	up.waitFor(t, "session removed after EndSession", func(evs []*pb.Envelope) bool {
		last := evs[len(evs)-1].GetSessionsReport()
		return last != nil && len(last.Sessions) == 0
	})

	// ReplayTransport pushed StreamExit on Terminate -> AckedSeq MUST cover the exit frame!
	if h.tr.AckedSeq() < 3 {
		t.Fatalf("B2 violated: expected final Ack covering exit frame (>= 3), got AckedSeq=%d", h.tr.AckedSeq())
	}
	matches, _ := filepath.Glob(filepath.Join(stateDir, "sessions", "*.json"))
	if len(matches) != 0 {
		t.Fatalf("expected session record deleted after EndSession, found %v", matches)
	}

	// Part 1b of B2 (kills M26): idle release MUST also Ack the final StreamExit frame!
	repIdle, err := env.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{EnvId: "runtime", Cwd: tmp, Launcher: "claude"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	sidIdle := repIdle.GetSessionSummary().GetRef().GetSessionId()
	hIdle := holders.latest()
	pushWire(hIdle.tr, wireMsg{Type: "turn_start", TurnID: "ti1", Prompt: "sleepy"})
	seqIdleTurnEnd := pushWire(hIdle.tr, wireMsg{Type: "turn_end", TurnID: "ti1", Status: "completed"})
	up.waitFor(t, "idle session turn done", func(evs []*pb.Envelope) bool {
		for _, ev := range evs {
			for _, ds := range ev.GetSessionsReport().GetSessions() {
				if ds.SessionId == sidIdle && ds.HostStatus == pb.HostStatus_HOST_STATUS_DONE {
					return true
				}
			}
		}
		return false
	})
	if _, err := env.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_ReleaseSession{ReleaseSession: &pb.ReleaseSession{
			Session: &pb.SessionRef{EnvId: "runtime", SessionId: sidIdle},
		}},
	}); err != nil {
		t.Fatalf("ReleaseSession: %v", err)
	}
	up.waitFor(t, "idle session sleeping", func(evs []*pb.Envelope) bool {
		for _, ev := range evs {
			for _, ds := range ev.GetSessionsReport().GetSessions() {
				if ds.SessionId == sidIdle && ds.Sleeping {
					return true
				}
			}
		}
		return false
	})
	if hIdle.tr.AckedSeq() <= seqIdleTurnEnd {
		t.Fatalf("B2 violated (M26): idle release did not Ack final StreamExit frame (> %d), got AckedSeq=%d",
			seqIdleTurnEnd, hIdle.tr.AckedSeq())
	}
	// Clean up sleeping session before testing Start untracked holder cleanup.
	if _, err := env.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_EndSession{EndSession: &pb.EndSession{
			Session: &pb.SessionRef{EnvId: "runtime", SessionId: sidIdle},
		}},
	}); err != nil {
		t.Fatal(err)
	}

	// Part 2 of B2: Start cleans up untracked dead spool AND untracked live holder.
	untrackedDead := runtimetest.NewManualTransport()
	untrackedDead.PushExit(0, "")
	holders.holders["holder-orphan-dead"] = &fakeHolderEntry{
		holderID:         "holder-orphan-dead",
		sessionKey:       "s_orphan_dead",
		tr:               untrackedDead,
		alive:            false,
		completedUnacked: true,
	}
	untrackedLive := runtimetest.NewManualTransport()
	pushWire(untrackedLive, wireMsg{Type: "turn_start", TurnID: "x", Prompt: "orphan"})
	holders.holders["holder-orphan-live"] = &fakeHolderEntry{
		holderID:   "holder-orphan-live",
		sessionKey: "s_orphan_live",
		tr:         untrackedLive,
		alive:      true,
	}

	env2, err := runtimeenv.New(runtimeenv.Config{
		HomeDir:           tmp,
		StateDir:          stateDir,
		Holders:           holders,
		Adapters:          []runtime.Adapter{ad},
		CloseGraceTimeout: 500 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := env2.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer env2.Shutdown(ctx)

	if !holders.wasCleaned("holder-orphan-dead") {
		t.Fatal("B2 violated: untracked completed spool was not cleaned up by Start")
	}
	if !holders.wasCleaned("holder-orphan-live") {
		t.Fatal("B2 violated: untracked live holder was not cleaned up by Start")
	}
	if term, _ := untrackedLive.Terminated(); !term {
		t.Fatal("B2 violated: untracked live holder was not terminated before cleanup")
	}
}

// --- B3: Throttled Delta Persistence & ItemsAck Pruning ---

func TestB3DeltaPersistThrottledAndItemsAckPruning(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	stateDir := filepath.Join(tmp, "runtime")
	holders := newFakeHolderManager()
	ad := newFakeAdapter(runtime.KindClaude)
	clk := newFakeClock()

	env, err := runtimeenv.New(runtimeenv.Config{
		HomeDir:         tmp,
		StateDir:        stateDir,
		Holders:         holders,
		Adapters:        []runtime.Adapter{ad},
		Files:           daemon.NewFiles(tmp),
		PersistInterval: 10 * time.Second,
		Now:             clk.Now,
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

	// Create a dummy PNG file mentioned in an assistant message to verify FetchFile survives pruning.
	imgPath := filepath.Join(tmp, "chart.png")
	if err := os.WriteFile(imgPath, []byte("\x89PNG\r\n\x1a\nfake"), 0o600); err != nil {
		t.Fatal(err)
	}

	seqStart := pushWire(h.tr, wireMsg{Type: "turn_start", TurnID: "t1", Prompt: "stream"})
	up.waitFor(t, "turn started", func(evs []*pb.Envelope) bool {
		for _, ev := range evs {
			for _, ds := range ev.GetSessionsReport().GetSessions() {
				if ds.SessionId == sid && ds.HostStatus == pb.HostStatus_HOST_STATUS_WORKING {
					return true
				}
			}
		}
		return false
	})
	// Wait for TurnStarted urgent checkpoint to land.
	deadline := time.After(2 * time.Second)
	for h.tr.AckedSeq() < seqStart {
		select {
		case <-deadline:
			t.Fatalf("expected Ack >= %d after TurnStarted", seqStart)
		case <-time.After(10 * time.Millisecond):
		}
	}

	// Push 30 TextDelta frames within PersistInterval (fake clock hasn't moved!).
	var lastDeltaSeq uint64
	for i := 0; i < 30; i++ {
		lastDeltaSeq = pushWire(h.tr, wireMsg{Type: "text_delta", TurnID: "t1", Delta: "x"})
	}
	// Push an assistant message naming chart.png (not urgent).
	pushWire(h.tr, wireMsg{Type: "message", TurnID: "t1", Role: "assistant", Text: "See " + imgPath})
	up.waitFor(t, "assistant message delivered", func(evs []*pb.Envelope) bool {
		for _, ev := range evs {
			for _, it := range ev.GetItemsReport().GetItems() {
				if strings.Contains(it.Text, imgPath) {
					return true
				}
			}
		}
		return false
	})

	// B3: deltas must NOT have triggered immediate per-delta fsync/Ack!
	if h.tr.AckedSeq() >= lastDeltaSeq {
		t.Fatalf("B3 violated: mid-turn deltas immediately acked (%d >= %d) despite 10s PersistInterval", h.tr.AckedSeq(), lastDeltaSeq)
	}

	// TurnEnded is an urgent boundary -> immediately persists and Acks!
	seqEnd := pushWire(h.tr, wireMsg{Type: "turn_end", TurnID: "t1", Status: "completed"})
	deadline = time.After(2 * time.Second)
	for h.tr.AckedSeq() < seqEnd {
		select {
		case <-deadline:
			t.Fatalf("expected immediate Ack >= %d on TurnEnded, got %d", seqEnd, h.tr.AckedSeq())
		case <-time.After(10 * time.Millisecond):
		}
	}

	// Find latest cursor and send ItemsAck -> buffered items MUST be pruned to 0!
	var latestCur string
	for _, ev := range up.snapshot() {
		if ir := ev.GetItemsReport(); ir != nil && ir.SessionId == sid && ir.Cursor != "" {
			latestCur = ir.Cursor
		}
	}
	env.HandleEvent(ctx, &pb.Envelope{Body: &pb.Envelope_ItemsAck{ItemsAck: &pb.ItemsAck{
		EnvId: "runtime", SessionId: sid, Cursor: latestCur,
	}}})

	// Trigger a persist (turn 2 boundary) and inspect disk BufferedItems.
	seqT2 := pushWire(h.tr, wireMsg{Type: "turn_start", TurnID: "t2", Prompt: "after ack"})
	deadline = time.After(2 * time.Second)
	for h.tr.AckedSeq() < seqT2 {
		select {
		case <-deadline:
			t.Fatalf("expected Ack >= %d", seqT2)
		case <-time.After(10 * time.Millisecond):
		}
	}
	rec := readSingleSessionRecord(t, stateDir)
	// Only the 1 new item after latestCur should remain buffered (old 3 items pruned!).
	if len(rec.BufferedItems) != 1 {
		t.Fatalf("B3 violated: expected 1 buffered item after ItemsAck(%s), got %d", latestCur, len(rec.BufferedItems))
	}

	// FetchFile must still succeed for imgPath even though its item was pruned from s.items!
	fetchRep, err := env.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_FetchFile{FetchFile: &pb.FetchFile{
			Session: &pb.SessionRef{EnvId: "runtime", SessionId: sid},
			Path:    imgPath,
		}},
	})
	if err != nil || fetchRep.GetAttachment().GetBlobId() == "" {
		t.Fatalf("FetchFile after ItemsAck pruning failed: rep=%+v err=%v", fetchRep, err)
	}
}

// --- B4: Pending Interaction Survives Daemon Restart (Detach -> Attach -> Respond) ---

func TestB4PendingInteractionSurvivesDaemonRestart(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	stateDir := filepath.Join(tmp, "runtime")
	holders := newFakeHolderManager()
	ad := newFakeAdapter(runtime.KindClaude)

	newEnv := func() *runtimeenv.Env {
		env, err := runtimeenv.New(runtimeenv.Config{
			HomeDir:  tmp,
			StateDir: stateDir,
			Holders:  holders,
			Adapters: []runtime.Adapter{ad},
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
		Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{EnvId: "runtime", Cwd: tmp, Launcher: "claude"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	sid := rep.GetSessionSummary().GetRef().GetSessionId()
	h := holders.latest()

	pushWire(h.tr, wireMsg{Type: "turn_start", TurnID: "t1", Prompt: "needs approval"})
	pushWire(h.tr, wireMsg{Type: "perm_req", TurnID: "t1", NativeKey: "perm-survive", Tool: "Bash", Summary: "Run deploy"})

	var ixID string
	up1.waitFor(t, "perm card opened before restart", func(evs []*pb.Envelope) bool {
		for _, ev := range evs {
			if io := ev.GetInteractionOpened(); io != nil {
				ixID = io.GetInteraction().GetId()
				return true
			}
		}
		return false
	})

	// Restart daemon WHILE interaction is still pending!
	env1.Shutdown(ctx)

	rec := readSingleSessionRecord(t, stateDir)
	if len(rec.PendingInteractions) != 1 || rec.PendingInteractions[0].ID != ixID {
		t.Fatalf("B4 violated: expected persisted pending interaction %q, got %+v", ixID, rec.PendingInteractions)
	}

	env2 := newEnv()
	if err := env2.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer env2.Shutdown(ctx)

	if !env2.OwnsInteraction(ixID) {
		t.Fatalf("B4 violated: env2.OwnsInteraction(%q) = false after Start", ixID)
	}

	up2 := newRecordingUplink()
	if err := env2.Attach(ctx, up2, nil); err != nil {
		t.Fatal(err)
	}

	// Hub MUST see BLOCKED status and the open card immediately on Attach!
	var sawBlocked, sawCard bool
	for _, ev := range up2.snapshot() {
		for _, ds := range ev.GetSessionsReport().GetSessions() {
			if ds.SessionId == sid && ds.HostStatus == pb.HostStatus_HOST_STATUS_BLOCKED {
				sawBlocked = true
			}
		}
		if io := ev.GetInteractionOpened(); io != nil && io.GetInteraction().GetId() == ixID {
			sawCard = true
		}
	}
	if !sawBlocked || !sawCard {
		t.Fatalf("B4 violated: after restart Attach sawBlocked=%v sawCard=%v", sawBlocked, sawCard)
	}

	// User resolves the persisted card on env2 -> writes to surviving holder & closes cleanly!
	if _, err := env2.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_ResolveInteraction{ResolveInteraction: &pb.ResolveInteraction{
			InteractionId: ixID,
			Resolution: &pb.Resolution{Decision: &pb.Resolution_Permission{Permission: &pb.PermissionDecision{
				OptionId: "opt-once",
			}}},
		}},
	}); err != nil {
		t.Fatalf("ResolveInteraction after daemon restart failed: %v", err)
	}

	up2.waitFor(t, "card resolved after restart", func(evs []*pb.Envelope) bool {
		for _, ev := range evs {
			if ic := ev.GetInteractionClosed(); ic != nil && ic.InteractionId == ixID {
				return ic.Reason == pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_RESOLVED
			}
		}
		return false
	})
}

// --- B5: Unconfirmed Interrupt -> recycleSession Waits for loopDone & Handles Wake Failure ---

func TestB5UnconfirmedInterruptRecycleAndWakeFailure(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	holders := newFakeHolderManager()
	ad := newFakeAdapter(runtime.KindClaude)
	ad.interruptUnconfirmed = true

	env, err := runtimeenv.New(runtimeenv.Config{
		HomeDir:           tmp,
		Holders:           holders,
		Adapters:          []runtime.Adapter{ad},
		CloseGraceTimeout: 500 * time.Millisecond,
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
	h1 := holders.latest()

	// 1. Unconfirmed interrupt recycles runner cleanly AND strictly waits for the old
	// runner's loopDone before spawning the replacement runner (kills M10).
	closeGate := make(chan struct{})
	ad.mu.Lock()
	ad.delayCloseGate = closeGate
	ad.mu.Unlock()

	if _, err := env.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_Interrupt{Interrupt: &pb.Interrupt{Session: ref}},
	}); err != nil {
		t.Fatalf("Interrupt: %v", err)
	}

	// While old runner has NOT exited yet (closeGate still open), recycleSession
	// MUST wait on loopDone and MUST NOT spawn the replacement runner early!
	time.Sleep(120 * time.Millisecond)
	ad.mu.Lock()
	opensWhileOldAlive := ad.openCount
	ad.delayCloseGate = nil
	ad.mu.Unlock()
	if opensWhileOldAlive != 1 {
		close(closeGate)
		t.Fatalf("B5 violated (M10): recycleSession spawned replacement runner (openCount=%d) before old loopDone closed", opensWhileOldAlive)
	}
	close(closeGate)

	deadline := time.After(3 * time.Second)
	for {
		ad.mu.Lock()
		opens := ad.openCount
		ad.mu.Unlock()
		if opens >= 2 {
			break
		}
		select {
		case <-deadline:
			t.Fatal("recycleSession never woke replacement runner")
		case <-time.After(10 * time.Millisecond):
		}
	}
	if term, force := h1.tr.Terminated(); !term || !force {
		t.Fatalf("expected old holder force-terminated on recycle, got term=%v force=%v", term, force)
	}

	// 2. Second unconfirmed interrupt where wake fails -> session marked sleeping + IDLE (not dropped).
	ad.mu.Lock()
	ad.openErr = errors.New("boom on wake")
	ad.mu.Unlock()

	if _, err := env.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_Interrupt{Interrupt: &pb.Interrupt{Session: ref}},
	}); err != nil {
		t.Fatalf("second Interrupt: %v", err)
	}
	up.waitFor(t, "sleeping after failed recycle wake", func(evs []*pb.Envelope) bool {
		for _, ev := range evs {
			for _, ds := range ev.GetSessionsReport().GetSessions() {
				if ds.SessionId == sid && ds.Sleeping && ds.HostStatus == pb.HostStatus_HOST_STATUS_IDLE {
					return true
				}
			}
		}
		return false
	})
}

// --- B6: Start Resilience (nil adapter on closed record, Scan error preserves live records, import timeout) ---

func TestB6StartResilience(t *testing.T) {
	ctx := context.Background()

	t.Run("nil_adapter_closed_buffered_record_no_panic", func(t *testing.T) {
		tmp := t.TempDir()
		stateDir := filepath.Join(tmp, "runtime")
		if err := os.MkdirAll(filepath.Join(stateDir, "sessions"), 0o700); err != nil {
			t.Fatal(err)
		}
		// Write a closed record with buffered items for an unregistered agent ("grok").
		rawItem, _ := protojson.Marshal(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_ASSISTANT, Text: "orphan msg"})
		rec := runtimeenv.SessionRecord{
			Version:    1,
			SessionKey: "s_missing_ad",
			SessionID:  "grok:old-1",
			Closed:     true,
			ItemCursor: 1,
			State: runtime.RunnerState{
				Version: 1,
				Ref:     runtime.SessionRef{Agent: runtime.KindGrok, NativeID: "old-1"},
				Cwd:     tmp,
			},
			BufferedItems: nil,
		}
		// Marshal via map so we can inject buffered_items JSON cleanly (field is unexported type).
		b, _ := json.Marshal(rec)
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		m["buffered_items"] = []map[string]any{{"cursor": 1, "item": json.RawMessage(rawItem)}}
		out, _ := json.Marshal(m)
		if err := os.WriteFile(filepath.Join(stateDir, "sessions", "s_missing_ad.json"), out, 0o600); err != nil {
			t.Fatal(err)
		}

		env, err := runtimeenv.New(runtimeenv.Config{
			HomeDir:  tmp,
			StateDir: stateDir,
			Holders:  newFakeHolderManager(),
			Adapters: []runtime.Adapter{newFakeAdapter(runtime.KindClaude)}, // NO grok adapter!
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := env.Start(ctx); err != nil {
			t.Fatalf("Start with nil adapter on closed buffered record failed: %v", err)
		}
		defer env.Shutdown(ctx)
		up := newRecordingUplink()
		if err := env.Attach(ctx, up, nil); err != nil {
			t.Fatal(err)
		}
		got := false
		for _, ev := range up.snapshot() {
			for _, it := range ev.GetItemsReport().GetItems() {
				if it.Text == "orphan msg" {
					got = true
				}
			}
		}
		if !got {
			t.Fatal("expected buffered item from removed-adapter record to still flush on Attach")
		}
	})

	t.Run("scan_error_preserves_live_records", func(t *testing.T) {
		tmp := t.TempDir()
		stateDir := filepath.Join(tmp, "runtime")
		if err := os.MkdirAll(filepath.Join(stateDir, "sessions"), 0o700); err != nil {
			t.Fatal(err)
		}
		rec := runtimeenv.SessionRecord{
			Version:    1,
			SessionKey: "s_keep",
			SessionID:  "claude:keep-1",
			State: runtime.RunnerState{
				Version:  1,
				Ref:      runtime.SessionRef{Agent: runtime.KindClaude, NativeID: "keep-1"},
				HolderID: "h-keep",
				Cwd:      tmp,
			},
		}
		b, _ := json.Marshal(rec)
		recPath := filepath.Join(stateDir, "sessions", "s_keep.json")
		if err := os.WriteFile(recPath, b, 0o600); err != nil {
			t.Fatal(err)
		}

		holders := newFakeHolderManager()
		holders.scanErr = errors.New("temporary fs failure")
		env, err := runtimeenv.New(runtimeenv.Config{
			HomeDir:  tmp,
			StateDir: stateDir,
			Holders:  holders,
			Adapters: []runtime.Adapter{newFakeAdapter(runtime.KindClaude)},
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := env.Start(ctx); err != nil {
			t.Fatal(err)
		}
		defer env.Shutdown(ctx)

		if _, err := os.Stat(recPath); err != nil {
			t.Fatalf("B6b violated: Scan error caused live session record to be deleted: %v", err)
		}
	})

	t.Run("import_completed_spool_bounded_timeout", func(t *testing.T) {
		tmp := t.TempDir()
		stateDir := filepath.Join(tmp, "runtime")
		if err := os.MkdirAll(filepath.Join(stateDir, "sessions"), 0o700); err != nil {
			t.Fatal(err)
		}
		spool := runtimetest.NewManualTransport()
		pushWire(spool, wireMsg{Type: "message", TurnID: "t1", Role: "assistant", Text: "stuck"})
		holders := newFakeHolderManager()
		holders.holders["h-hang"] = &fakeHolderEntry{
			holderID:         "h-hang",
			sessionKey:       "s_hang",
			tr:               spool,
			alive:            false,
			completedUnacked: true,
		}
		rec := runtimeenv.SessionRecord{
			Version:    1,
			SessionKey: "s_hang",
			SessionID:  "claude:hang-1",
			State: runtime.RunnerState{
				Version:  1,
				Ref:      runtime.SessionRef{Agent: runtime.KindClaude, NativeID: "hang-1"},
				HolderID: "h-hang",
				Cwd:      tmp,
			},
		}
		b, _ := json.Marshal(rec)
		if err := os.WriteFile(filepath.Join(stateDir, "sessions", "s_hang.json"), b, 0o600); err != nil {
			t.Fatal(err)
		}

		ad := newFakeAdapter(runtime.KindClaude)
		ad.hangImportAttach = true
		env, err := runtimeenv.New(runtimeenv.Config{
			HomeDir:       tmp,
			StateDir:      stateDir,
			Holders:       holders,
			Adapters:      []runtime.Adapter{ad},
			ImportTimeout: 120 * time.Millisecond,
		})
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		if err := env.Start(ctx); err != nil {
			t.Fatal(err)
		}
		defer env.Shutdown(ctx)
		if elapsed := time.Since(start); elapsed > 2*time.Second {
			t.Fatalf("B6c violated: hung spool import blocked Start for %v", elapsed)
		}
	})
}

// --- B7: Hung Idle-Release Close(false) Times Out and Escalates to Force Close ---

func TestB7IdleReleaseHungCloseTimesOutAndForceCloses(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	holders := newFakeHolderManager()
	ad := newFakeAdapter(runtime.KindClaude)
	ad.hangGracefulClose = true
	clk := newFakeClock()

	env, err := runtimeenv.New(runtimeenv.Config{
		HomeDir:           tmp,
		Holders:           holders,
		Adapters:          []runtime.Adapter{ad},
		IdleTimeout:       30 * time.Minute,
		CloseGraceTimeout: 120 * time.Millisecond,
		Now:               clk.Now,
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

	clk.Advance(31 * time.Minute)
	start := time.Now()
	env.CheckIdleOnce(ctx)
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("B7 violated: hung graceful close blocked CheckIdleOnce for %v", elapsed)
	}
	if term, force := h.tr.Terminated(); !term || !force {
		t.Fatalf("B7 violated: expected fallback Close(true), got term=%v force=%v", term, force)
	}
	up.waitFor(t, "sleeping after force-close idle release", func(evs []*pb.Envelope) bool {
		for _, ev := range evs {
			for _, ds := range ev.GetSessionsReport().GetSessions() {
				if ds.SessionId == sid && ds.Sleeping && ds.HostStatus == pb.HostStatus_HOST_STATUS_IDLE {
					return true
				}
			}
		}
		return false
	})
}

// --- B8: Rule 3 Reservation Leak, SessionBound Collision, and ContinuedFrom -> ContinuedBy ---

func TestB8Rule3ReservationCollisionAndContinuedFrom(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	holders := newFakeHolderManager()
	ad := newFakeAdapter(runtime.KindClaude)

	env, err := runtimeenv.New(runtimeenv.Config{
		HomeDir:  tmp,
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
	if err := env.Attach(ctx, up, nil); err != nil {
		t.Fatal(err)
	}

	// B8a: Resume "orig-1", but adapter returns "forked-1" -> reservation on "claude:orig-1" MUST be released!
	forkedRef := runtime.SessionRef{Agent: runtime.KindClaude, NativeID: "forked-1"}
	ad.overrideOpenRef = &forkedRef
	rep1, err := env.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{
			EnvId: "runtime", Cwd: tmp, Launcher: "claude", ResumeAgentSessionId: "claude:orig-1",
		}},
	})
	if err != nil || rep1.GetSessionSummary().GetRef().GetSessionId() != "claude:forked-1" {
		t.Fatalf("rep1 = (%+v, %v)", rep1, err)
	}

	// Now resuming "claude:orig-1" again MUST succeed (not fail with REFUSAL_OPEN_ELSEWHERE)!
	ad.overrideOpenRef = nil
	rep2, err := env.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{
			EnvId: "runtime", Cwd: tmp, Launcher: "claude", ResumeAgentSessionId: "claude:orig-1",
		}},
	})
	if err != nil || rep2.GetSessionSummary().GetRef().GetSessionId() != "claude:orig-1" {
		t.Fatalf("B8a violated: stale reservation blocked resume of claude:orig-1: (%+v, %v)", rep2, err)
	}

	// B8b / review #11b: SessionBound targeting another session's active native ID
	// ("claude:forked-1") MUST be rejected AND forcibly close the colliding runner
	// so two concurrent writers on the same native session never coexist!
	h2 := holders.latest()
	ad.mu.Lock()
	r2 := ad.activeRunner
	ad.mu.Unlock()
	r2.emit(runtime.SessionBoundEvent{
		EventMeta: r2.nextMeta(""),
		Ref:       runtime.SessionRef{Agent: runtime.KindClaude, NativeID: "forked-1"},
	})
	// Wait until colliding runner r2 is closed and removed while "claude:forked-1" stays alive.
	up.waitFor(t, "colliding runner closed while owner remains", func(evs []*pb.Envelope) bool {
		last := evs[len(evs)-1].GetSessionsReport()
		if last == nil || len(last.Sessions) != 1 {
			return false
		}
		return last.Sessions[0].SessionId == "claude:forked-1"
	})
	if term, force := h2.tr.Terminated(); !term || !force {
		t.Fatalf("review #11b violated: colliding runner was not forcibly closed (term=%v force=%v)", term, force)
	}

	// B8c: SessionBound with ContinuedFrom emits one-shot NOT_RUNNING + ContinuedBy for old session
	// and does NOT set RenamedFrom on the new session!
	rep3, err := env.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{
			EnvId: "runtime", Cwd: tmp, Launcher: "claude", ResumeAgentSessionId: "claude:orig-2",
		}},
	})
	if err != nil || rep3.GetSessionSummary().GetRef().GetSessionId() != "claude:orig-2" {
		t.Fatalf("rep3 = (%+v, %v)", rep3, err)
	}
	ad.mu.Lock()
	r3 := ad.activeRunner
	ad.mu.Unlock()
	r3.emit(runtime.SessionBoundEvent{
		EventMeta:     r3.nextMeta(""),
		Ref:           runtime.SessionRef{Agent: runtime.KindClaude, NativeID: "cleared-2"},
		ContinuedFrom: "claude:orig-2",
	})
	evs := up.waitFor(t, "ContinuedBy report", func(evs []*pb.Envelope) bool {
		for _, ev := range evs {
			for _, ds := range ev.GetSessionsReport().GetSessions() {
				if ds.SessionId == "claude:orig-2" && ds.HostStatus == pb.HostStatus_HOST_STATUS_NOT_RUNNING && ds.ContinuedBy == "claude:cleared-2" {
					return true
				}
			}
		}
		return false
	})
	for _, ev := range evs {
		for _, ds := range ev.GetSessionsReport().GetSessions() {
			if ds.SessionId == "claude:cleared-2" && ds.RenamedFrom != "" {
				t.Fatalf("B8c violated: continuation session must not set RenamedFrom: %+v", ds)
			}
		}
	}
	// Subsequent report must NOT repeat the one-shot NOT_RUNNING entry.
	r3.emit(runtime.SessionMetaEvent{EventMeta: r3.nextMeta(""), Title: "after-clear"})
	evs2 := up.waitFor(t, "after-clear report", func(evs []*pb.Envelope) bool {
		for _, ev := range evs {
			for _, ds := range ev.GetSessionsReport().GetSessions() {
				if ds.SessionId == "claude:cleared-2" && ds.Title == "after-clear" {
					return true
				}
			}
		}
		return false
	})
	lastSR := evs2[len(evs2)-1].GetSessionsReport()
	for _, ds := range lastSR.GetSessions() {
		if ds.SessionId == "claude:orig-2" {
			t.Fatalf("one-shot ContinuedBy entry should not repeat on later SessionsReport: %+v", ds)
		}
	}
}

// --- B9: Inbox Directory Keyed by Immutable sessionKey Across Provisional -> Canonical Rename ---

func TestB9InboxKeyedBySessionKeyAcrossRename(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	files := daemon.NewFiles(tmp)
	holders := newFakeHolderManager()
	ad := newFakeAdapter(runtime.KindClaude)
	prov := runtime.SessionRef{Agent: runtime.KindClaude, NativeID: "pending-abc123"}
	ad.overrideOpenRef = &prov

	env, err := runtimeenv.New(runtimeenv.Config{
		HomeDir:  tmp,
		Holders:  holders,
		Adapters: []runtime.Adapter{ad},
		Files:    files,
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
	provSID := rep.GetSessionSummary().GetRef().GetSessionId()

	ad.mu.Lock()
	extraDirs := ad.lastOpenReq.ExtraReadDirs
	r := ad.activeRunner
	ad.mu.Unlock()
	if len(extraDirs) != 1 {
		t.Fatalf("expected 1 ExtraReadDir, got %v", extraDirs)
	}
	allowedInbox := extraDirs[0]

	// Rename provisional -> real native ID via SessionBoundEvent.
	r.emit(runtime.SessionBoundEvent{
		EventMeta:   r.nextMeta(""),
		Ref:         runtime.SessionRef{Agent: runtime.KindClaude, NativeID: "real-99"},
		RenamedFrom: provSID,
	})
	up.waitFor(t, "renamed to claude:real-99", func(evs []*pb.Envelope) bool {
		for _, ev := range evs {
			for _, ds := range ev.GetSessionsReport().GetSessions() {
				if ds.SessionId == "claude:real-99" {
					return true
				}
			}
		}
		return false
	})

	// PutFile using the NEW canonical SessionId "claude:real-99" -> must land inside the ORIGINAL ExtraReadDirs!
	blobID := "0123456789abcdef0123456789abcdef"
	payload := []byte("hello attachment")
	if _, err := env.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_PutFile{PutFile: &pb.PutFile{
			Session: &pb.SessionRef{EnvId: "runtime", SessionId: "claude:real-99"},
			File: &pb.Attachment{
				BlobId: blobID,
				Name:   "note.txt",
				Mime:   "text/plain",
				Size:   uint64(len(payload)),
			},
			Data: payload,
			Last: true,
		}},
	}); err != nil {
		t.Fatalf("PutFile: %v", err)
	}

	// SendMessage with attachment must resolve to a path INSIDE allowedInbox!
	if _, err := env.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{
			Session: &pb.SessionRef{EnvId: "runtime", SessionId: "claude:real-99"},
			Text:    "read this",
			Attachments: []*pb.Attachment{{
				BlobId: blobID,
				Name:   "note.txt",
				Mime:   "text/plain",
				Size:   uint64(len(payload)),
			}},
		}},
	}); err != nil {
		t.Fatalf("SendMessage with attachment: %v", err)
	}

	ad.mu.Lock()
	sentAtts := ad.lastSendInput.Attachments
	ad.mu.Unlock()
	if len(sentAtts) != 1 || !strings.HasPrefix(sentAtts[0].Path, allowedInbox+string(filepath.Separator)) {
		t.Fatalf("B9 violated: attachment path %q is outside ExtraReadDirs %q", sentAtts[0].Path, allowedInbox)
	}
	if gotDir := env.Host().InboxDir("claude:real-99"); gotDir != allowedInbox {
		t.Fatalf("B9 violated: Host.InboxDir(claude:real-99) = %q, want %q", gotDir, allowedInbox)
	}
	_, gotBytes, err := env.Host().ReadBlob("claude:real-99", blobID)
	if err != nil || string(gotBytes) != string(payload) {
		t.Fatalf("B9 violated: Host.ReadBlob(claude:real-99) = (%q, %v)", string(gotBytes), err)
	}
}

// --- B12: Buffer Eviction Gap Emits Rewritten or Falls Back to ReadHistory ---

func TestB12BufferEvictionGapNeverSilentGap(t *testing.T) {
	ctx := context.Background()

	runCase := func(t *testing.T, withReadHistory bool) {
		tmp := t.TempDir()
		holders := newFakeHolderManager()
		ad := newFakeAdapter(runtime.KindClaude)
		ad.caps.ReadNativeHistory = withReadHistory
		if withReadHistory {
			ad.readHistoryEvents = []runtime.Event{
				runtime.MessageEvent{Role: runtime.RoleAssistant, Text: "from-native-history"},
			}
		}

		env, err := runtimeenv.New(runtimeenv.Config{
			HomeDir:         tmp,
			Holders:         holders,
			Adapters:        []runtime.Adapter{ad},
			PersistInterval: 10 * time.Second,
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
		sid := rep.GetSessionSummary().GetRef().GetSessionId()
		h := holders.latest()

		// Push 2005 messages while detached so cursor 1..5 are evicted from the 2000-item buffer.
		for i := 1; i <= 2005; i++ {
			pushWire(h.tr, wireMsg{Type: "message", TurnID: "t1", Role: "assistant", Text: fmt.Sprintf("m-%d", i)})
		}
		seqEnd := pushWire(h.tr, wireMsg{Type: "turn_end", TurnID: "t1", Status: "completed"})
		deadline := time.After(5 * time.Second)
		for h.tr.AckedSeq() < seqEnd {
			select {
			case <-deadline:
				t.Fatalf("timed out waiting for 2005 items + turn_end (ack=%d, want=%d)", h.tr.AckedSeq(), seqEnd)
			case <-time.After(15 * time.Millisecond):
			}
		}

		// Hub attaches with stale cursor "2" (evicted!).
		up := newRecordingUplink()
		if err := env.Attach(ctx, up, []*pb.ItemCursor{{
			EnvId: "runtime", SessionId: sid, Cursor: "2",
		}}); err != nil {
			t.Fatal(err)
		}

		var gotIR *pb.ItemsReport
		for _, ev := range up.snapshot() {
			if ir := ev.GetItemsReport(); ir != nil && ir.SessionId == sid {
				gotIR = ir
			}
		}
		if gotIR == nil {
			t.Fatal("expected replay ItemsReport")
		}
		if !gotIR.Rewritten || gotIR.PrevCursor != "" {
			t.Fatalf("B12 violated: expected Rewritten=true and PrevCursor=\"\", got Rewritten=%v PrevCursor=%q", gotIR.Rewritten, gotIR.PrevCursor)
		}
		if withReadHistory {
			if len(gotIR.Items) != 1 || gotIR.Items[0].Text != "from-native-history" {
				t.Fatalf("expected ReadHistory fallback items, got %d items", len(gotIR.Items))
			}
		} else if len(gotIR.Items) == 0 {
			t.Fatal("expected surviving buffered items in rewritten report")
		}
	}

	t.Run("rewritten_without_read_history", func(t *testing.T) { runCase(t, false) })
	t.Run("fallback_to_read_history", func(t *testing.T) { runCase(t, true) })
}

// --- B13: Interaction Expiry (ExpiresAt + ErrInteractionExpired) & No Zombie Card on Spool Import ---

func TestB13InteractionExpiryAndNoImportZombie(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	stateDir := filepath.Join(tmp, "runtime")
	clk := newFakeClock()
	holders := newFakeHolderManager()
	ad := newFakeAdapter(runtime.KindClaude)

	env, err := runtimeenv.New(runtimeenv.Config{
		HomeDir:  tmp,
		StateDir: stateDir,
		Holders:  holders,
		Adapters: []runtime.Adapter{ad},
		Now:      clk.Now,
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
	ad.mu.Lock()
	r := ad.activeRunner
	ad.mu.Unlock()

	// 1. Interaction with ExpiresAt expires via CheckIdleOnce and notifies hub EXPIRED.
	exp := clk.Now().Add(30 * time.Second)
	ixExpID := runtime.InteractionID(sid, r.HolderID(), "exp-1")
	r.emit(runtime.InteractionOpenedEvent{
		EventMeta: r.nextMeta("t1"),
		ID:        ixExpID,
		Kind:      runtime.InteractionPermission,
		Title:     "Short lived",
		ExpiresAt: &exp,
		Permission: &runtime.PermissionReq{
			ToolName: "Bash",
			Options:  []runtime.PermissionOption{{ID: "allow", Label: "Allow", Kind: runtime.PermAllowOnce}},
		},
	})
	up.waitFor(t, "exp-1 opened", func(evs []*pb.Envelope) bool {
		for _, ev := range evs {
			if io := ev.GetInteractionOpened(); io != nil && io.GetInteraction().GetId() == ixExpID {
				return true
			}
		}
		return false
	})

	clk.Advance(31 * time.Second)
	env.CheckIdleOnce(ctx)
	up.waitFor(t, "exp-1 closed EXPIRED", func(evs []*pb.Envelope) bool {
		for _, ev := range evs {
			if ic := ev.GetInteractionClosed(); ic != nil && ic.InteractionId == ixExpID {
				return ic.Reason == pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_EXPIRED
			}
		}
		return false
	})

	// 1b. B13 closedIx pruning (kills M25): within closedIxKeep (10m), resolving
	// exp-1 reports "already closed"; after >10m + CheckIdleOnce it is pruned
	// from closedIx and reports "not found".
	_, errAlready := env.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_ResolveInteraction{ResolveInteraction: &pb.ResolveInteraction{
			InteractionId: ixExpID,
			Resolution:    &pb.Resolution{Decision: &pb.Resolution_Permission{Permission: &pb.PermissionDecision{OptionId: "allow"}}},
		}},
	})
	if errAlready == nil || !strings.Contains(errAlready.Error(), "已经处理过了") {
		t.Fatalf("expected closedIx Chinese already-closed error before prune, got %v", errAlready)
	}
	clk.Advance(11 * time.Minute)
	env.CheckIdleOnce(ctx)
	_, errPruned := env.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_ResolveInteraction{ResolveInteraction: &pb.ResolveInteraction{
			InteractionId: ixExpID,
			Resolution:    &pb.Resolution{Decision: &pb.Resolution_Permission{Permission: &pb.PermissionDecision{OptionId: "allow"}}},
		}},
	})
	if errPruned == nil || !strings.Contains(errPruned.Error(), "找不到这个请求") {
		t.Fatalf("B13 violated (M25): closedIx entry was not pruned after >10m; got %v", errPruned)
	}

	// 2. Respond returning ErrInteractionExpired cleans up card and notifies hub EXPIRED.
	ixGoneID := runtime.InteractionID(sid, r.HolderID(), "gone-1")
	// Emit WITHOUT adding to r.openIx so r.Respond returns ErrInteractionExpired.
	r.emit(runtime.InteractionOpenedEvent{
		EventMeta: r.nextMeta("t1"),
		ID:        ixGoneID,
		Kind:      runtime.InteractionPermission,
		Title:     "Already expired on agent",
		Permission: &runtime.PermissionReq{
			ToolName: "Bash",
			Options:  []runtime.PermissionOption{{ID: "allow", Label: "Allow", Kind: runtime.PermAllowOnce}},
		},
	})
	up.waitFor(t, "gone-1 opened", func(evs []*pb.Envelope) bool {
		for _, ev := range evs {
			if io := ev.GetInteractionOpened(); io != nil && io.GetInteraction().GetId() == ixGoneID {
				return true
			}
		}
		return false
	})
	_, err = env.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_ResolveInteraction{ResolveInteraction: &pb.ResolveInteraction{
			InteractionId: ixGoneID,
			Resolution:    &pb.Resolution{Decision: &pb.Resolution_Permission{Permission: &pb.PermissionDecision{OptionId: "allow"}}},
		}},
	})
	if protocol.CodeOf(err) != protocol.CodeExpired {
		t.Fatalf("expected CodeExpired, got %v", err)
	}
	up.waitFor(t, "gone-1 notified EXPIRED", func(evs []*pb.Envelope) bool {
		for _, ev := range evs {
			if ic := ev.GetInteractionClosed(); ic != nil && ic.InteractionId == ixGoneID {
				return ic.Reason == pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_EXPIRED
			}
		}
		return false
	})

	// 3. completed_unacked spool containing a perm_req MUST NOT register a zombie card.
	spoolDir := t.TempDir()
	spoolHolders := newFakeHolderManager()
	spool := runtimetest.NewManualTransport()
	pushWire(spool, wireMsg{Type: "perm_req", TurnID: "t1", NativeKey: "zombie", Tool: "Bash", Summary: "Zombie"})
	pushWire(spool, wireMsg{Type: "message", TurnID: "t1", Role: "assistant", Text: "final-msg"})
	spool.PushExit(0, "")
	spoolHolders.holders["h-z"] = &fakeHolderEntry{
		holderID: "h-z", sessionKey: "s_z", tr: spool, alive: false, completedUnacked: true,
	}
	if err := os.MkdirAll(filepath.Join(spoolDir, "runtime", "sessions"), 0o700); err != nil {
		t.Fatal(err)
	}
	zrec := runtimeenv.SessionRecord{
		Version: 1, SessionKey: "s_z", SessionID: "claude:z-1",
		State: runtime.RunnerState{
			Version: 1, Ref: runtime.SessionRef{Agent: runtime.KindClaude, NativeID: "z-1"}, HolderID: "h-z", Cwd: spoolDir,
		},
	}
	zb, _ := json.Marshal(zrec)
	_ = os.WriteFile(filepath.Join(spoolDir, "runtime", "sessions", "s_z.json"), zb, 0o600)

	envZ, err := runtimeenv.New(runtimeenv.Config{
		HomeDir: spoolDir, StateDir: filepath.Join(spoolDir, "runtime"),
		Holders: spoolHolders, Adapters: []runtime.Adapter{newFakeAdapter(runtime.KindClaude)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := envZ.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer envZ.Shutdown(ctx)
	upZ := newRecordingUplink()
	if err := envZ.Attach(ctx, upZ, nil); err != nil {
		t.Fatal(err)
	}
	for _, ev := range upZ.snapshot() {
		if ev.GetInteractionOpened() != nil {
			t.Fatalf("B13d violated: zombie interaction card emitted during completed_unacked import: %+v", ev)
		}
	}
}

// --- B15: Attach Strictly Orders EnvUpdate -> Replay ItemsReport -> SessionsReport -> Open Cards ---

func TestB15AttachOrderingNoLiveInterleaving(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	holders := newFakeHolderManager()
	ad := newFakeAdapter(runtime.KindClaude)

	env, err := runtimeenv.New(runtimeenv.Config{
		HomeDir:  tmp,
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

	if _, err := env.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{EnvId: "runtime", Cwd: tmp, Launcher: "claude"}},
	}); err != nil {
		t.Fatal(err)
	}
	h := holders.latest()

	// Buffer items while detached and also emit concurrent events right during Attach.
	pushWire(h.tr, wireMsg{Type: "turn_start", TurnID: "t1", Prompt: "buffered"})
	pushWire(h.tr, wireMsg{Type: "message", TurnID: "t1", Role: "assistant", Text: "buffered-reply"})
	pushWire(h.tr, wireMsg{Type: "perm_req", TurnID: "t1", NativeKey: "p1", Tool: "Bash", Summary: "ok?"})

	// Wait until buffered items and card are registered before Attach.
	time.Sleep(50 * time.Millisecond)

	// Concurrently fire live meta/title changes during Attach to stress notifyMu serialization.
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 10; i++ {
			pushWire(h.tr, wireMsg{Type: "meta", Title: fmt.Sprintf("live-%d", i)})
			time.Sleep(2 * time.Millisecond)
		}
	}()

	up := newRecordingUplink()
	if err := env.Attach(ctx, up, nil); err != nil {
		t.Fatal(err)
	}
	wg.Wait()

	evs := up.snapshot()
	if len(evs) < 4 {
		t.Fatalf("expected >= 4 envelopes from Attach, got %d", len(evs))
	}
	if evs[0].GetEnvUpdate() == nil {
		t.Fatalf("B15 violated: evs[0] must be EnvUpdate, got %T", evs[0].Body)
	}
	firstItemIdx, firstSessIdx, firstIxIdx := -1, -1, -1
	for i, ev := range evs {
		if firstItemIdx < 0 && ev.GetItemsReport() != nil {
			firstItemIdx = i
		}
		if firstSessIdx < 0 && ev.GetSessionsReport() != nil {
			firstSessIdx = i
		}
		if firstIxIdx < 0 && ev.GetInteractionOpened() != nil {
			firstIxIdx = i
		}
	}
	if firstItemIdx < 0 || firstSessIdx < 0 || firstIxIdx < 0 || !(firstItemIdx < firstSessIdx && firstSessIdx < firstIxIdx) {
		t.Fatalf("B15 violated: Attach ordering item=%d sess=%d ix=%d (must satisfy item < sess < ix)",
			firstItemIdx, firstSessIdx, firstIxIdx)
	}
}

// --- A3: DispositionNotThisTurn Auto-Retry as WhenNowIfIdle & CollaborationMode ---

func TestA3DispositionNotThisTurnAutoRetry(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	holders := newFakeHolderManager()
	ad := newFakeAdapter(runtime.KindClaude)
	ad.firstSendDisposition = runtime.DispositionNotThisTurn

	env, err := runtimeenv.New(runtimeenv.Config{
		HomeDir:  tmp,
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

	rep, err := env.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{EnvId: "runtime", Cwd: tmp, Launcher: "claude"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	sid := rep.GetSessionSummary().GetRef().GetSessionId()

	if _, err := env.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{
			Session:  &pb.SessionRef{EnvId: "runtime", SessionId: sid},
			Text:     "steer-late",
			Delivery: "steer",
		}},
	}); err != nil {
		t.Fatalf("SendMessage: %v", err)
	}

	ad.mu.Lock()
	inputs := append([]runtime.TurnInput(nil), ad.sendInputs...)
	ad.mu.Unlock()
	if len(inputs) != 2 || inputs[0].When != runtime.WhenSteer || inputs[1].When != runtime.WhenNowIfIdle {
		t.Fatalf("A3 violated: expected [steer -> now_if_idle] retry, got %+v", inputs)
	}
}

// --- DaemonHost.Exec Short-Lived Bidirectional Process Tests ---

func TestDaemonHostExecStream(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	host := runtimeenv.NewDaemonHost(runtimeenv.HostOptions{
		EnvID:   "runtime",
		HomeDir: tmp,
		Environ: func() []string {
			return []string{
				"PATH=" + os.Getenv("PATH"),
				"CLAUDECODE=1",
				"ANTHROPIC_BASE_URL=https://gw.example.com",
			}
		},
	})

	// 1. Bidirectional JSONL + >128KiB line + >200KiB stderr draining + R8 env isolation + CloseStdin -> EOF.
	es, err := host.Exec(ctx, runtime.LaunchSpec{
		Argv: helperArgv(t),
		Cwd:  tmp,
		Env:  map[string]string{"BONFIRE_TEST_HELPER_MODE": "exec-echo"},
	})
	if err != nil {
		t.Fatalf("Host.Exec(exec-echo): %v", err)
	}
	defer es.Close()

	if err := es.Write(ctx, []byte("CHECK_ENV\n")); err != nil {
		t.Fatal(err)
	}
	line, err := es.ReadLine(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if string(line) != `ENV:CLAUDECODE="":ANTHROPIC_BASE_URL="https://gw.example.com"` {
		t.Fatalf("R8 env mismatch in Host.Exec: %s", string(line))
	}

	// Send a 128 KiB line (exceeding bufio.Scanner's 64 KiB limit!).
	big := strings.Repeat("a", 128<<10)
	if err := es.Write(ctx, append([]byte(big), '\n')); err != nil {
		t.Fatal(err)
	}
	gotBig, err := es.ReadLine(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if string(gotBig) != "ECHO:"+big {
		t.Fatalf("long line mismatch: got len=%d want len=%d", len(gotBig), len("ECHO:"+big))
	}

	if err := es.CloseStdin(); err != nil {
		t.Fatal(err)
	}
	if _, err := es.ReadLine(ctx); !errors.Is(err, io.EOF) {
		t.Fatalf("expected io.EOF after CloseStdin, got %v", err)
	}
	if err := es.Close(); err != nil {
		t.Fatal(err)
	}
	if len(es.Stderr()) == 0 {
		t.Fatal("expected captured stderr bytes from exec-echo")
	}

	// 2. Context cancellation kills hung child process cleanly without hanging.
	cctx, cancel := context.WithCancel(ctx)
	esHang, err := host.Exec(cctx, runtime.LaunchSpec{
		Argv: helperArgv(t),
		Cwd:  tmp,
		Env:  map[string]string{"BONFIRE_TEST_HELPER_MODE": "exec-hang"},
	})
	if err != nil {
		t.Fatalf("Host.Exec(exec-hang): %v", err)
	}
	ready, err := esHang.ReadLine(cctx)
	if err != nil || string(ready) != "READY" {
		t.Fatalf("exec-hang ready = (%q, %v)", string(ready), err)
	}
	cancel()
	if _, err := esHang.ReadLine(ctx); err == nil {
		t.Fatal("expected error/EOF after ctx cancellation")
	}
	closeDone := make(chan struct{})
	go func() {
		_ = esHang.Close()
		close(closeDone)
	}()
	select {
	case <-closeDone:
	case <-time.After(3 * time.Second):
		t.Fatal("osExecStream.Close hung after ctx cancellation")
	}
}

// --- Real ProcessHolderManager + bonfire-holder Binary End-to-End Integration Test ---

func TestProcessHolderManagerRealHolderIntegration(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()

	// Build cmd/bonfire-holder binary into t.TempDir().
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

	// Use short /tmp dir on Unix to stay well under the 104-byte sun_path limit on macOS.
	baseTmp := ""
	if goruntime.GOOS != "windows" {
		baseTmp = "/tmp"
	}
	homeDir, err := os.MkdirTemp(baseTmp, "bfh")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(homeDir) })

	mgr := runtimeenv.NewProcessHolderManager(homeDir, holderBin)
	t.Cleanup(func() {
		if rem, serr := mgr.Scan(context.Background()); serr == nil {
			for _, h := range rem {
				_ = mgr.StopHolder(context.Background(), h.HolderID, true)
			}
		}
	})
	envMap := map[string]string{
		"PATH":                     os.Getenv("PATH"),
		"BONFIRE_TEST_HELPER_MODE": "holder-agent",
	}
	res, err := mgr.Spawn(ctx, "s_real1", runtime.LaunchSpec{
		Argv: helperArgv(t),
		Cwd:  tmp,
		Env:  envMap,
	})
	if err != nil {
		t.Fatalf("ProcessHolderManager.Spawn: %v", err)
	}
	if res.HolderID == "" || res.Transport == nil {
		t.Fatalf("unexpected SpawnResult: %+v", res)
	}

	// Read ready line from live holder.
	readUntil := func(tr runtime.Transport, substr string) runtime.Frame {
		t.Helper()
		deadline := time.After(5 * time.Second)
		for {
			select {
			case f, ok := <-tr.Frames():
				if !ok {
					t.Fatalf("Frames closed before seeing %q", substr)
				}
				if f.Stream == runtime.StreamStdout && strings.Contains(string(f.Data), substr) {
					return f
				}
			case <-deadline:
				t.Fatalf("timed out waiting for %q", substr)
			}
		}
	}

	fReady := readUntil(res.Transport, `"ready"`)
	if err := res.Transport.Write(ctx, []byte("ping-real\n")); err != nil {
		t.Fatal(err)
	}
	fEcho := readUntil(res.Transport, "ping-real")
	if err := res.Transport.Ack(fReady.Seq); err != nil {
		t.Fatal(err)
	}

	// Detach -> holder MUST survive and be discovered by Scan!
	if err := res.Transport.Detach(); err != nil {
		t.Fatal(err)
	}

	surviving, err := mgr.Scan(ctx)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if len(surviving) != 1 || surviving[0].HolderID != res.HolderID || surviving[0].SessionKey != "s_real1" || !surviving[0].Alive {
		t.Fatalf("unexpected Scan result: %+v", surviving)
	}

	// Reconnect from fReady.Seq -> receives replayed fEcho, tell helper EXIT -> receives normalized StreamExit!
	tr2, err := mgr.Connect(ctx, res.HolderID, fReady.Seq)
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	fEcho2 := readUntil(tr2, "ping-real")
	if fEcho2.Seq != fEcho.Seq {
		t.Fatalf("replayed echo seq = %d, want %d", fEcho2.Seq, fEcho.Seq)
	}
	if err := tr2.Write(ctx, []byte("EXIT\n")); err != nil {
		t.Fatal(err)
	}

	var exitFrame runtime.Frame
	deadline := time.After(5 * time.Second)
	for {
		select {
		case f, ok := <-tr2.Frames():
			if !ok {
				t.Fatal("Frames closed before StreamExit")
			}
			if f.Stream == runtime.StreamExit {
				exitFrame = f
				goto gotExit
			}
		case <-deadline:
			t.Fatal("timed out waiting for StreamExit from real holder")
		}
	}
gotExit:
	// Verify holder's {"code":0} was normalized to runtime.ExitPayload{"exit_code":0}!
	var ep runtime.ExitPayload
	if err := json.Unmarshal(exitFrame.Data, &ep); err != nil {
		t.Fatalf("unmarshal ExitPayload(%q): %v", string(exitFrame.Data), err)
	}
	if ep.ExitCode != 0 || !strings.Contains(string(exitFrame.Data), `"exit_code"`) {
		t.Fatalf("expected normalized runtime.ExitPayload with exit_code=0, got %s", string(exitFrame.Data))
	}

	// Final Ack + Detach -> real bonfire-holder cleans up its session dir and exits cleanly!
	if err := tr2.Ack(exitFrame.Seq); err != nil {
		t.Fatal(err)
	}
	_ = tr2.Detach()

	cleanDeadline := time.After(5 * time.Second)
	for {
		rem, err := mgr.Scan(ctx)
		if err == nil && len(rem) == 0 {
			break
		}
		select {
		case <-cleanDeadline:
			t.Fatalf("real holder did not clean up after final Ack(exitSeq=%d); remaining=%+v", exitFrame.Seq, rem)
		case <-time.After(50 * time.Millisecond):
		}
	}
}
