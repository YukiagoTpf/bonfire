package runtimeenv_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/daemon/runtimeenv"
	holderclient "github.com/YukiagoTpf/bonfire/internal/holder/client"
	"github.com/YukiagoTpf/bonfire/internal/holder/discovery"
	"github.com/YukiagoTpf/bonfire/internal/holder/holderbin"
	holderproto "github.com/YukiagoTpf/bonfire/internal/holder/protocol"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

// --- Review #1 (High): Unexpected CloseDetached Preserves Record, Does Not Ack, Reconnects ---

func TestReview2DetachedOutsideShutdownPreservesAndReconnects(t *testing.T) {
	ctx := context.Background()

	t.Run("backoff_reconnect_recovers_live_holder", func(t *testing.T) {
		tmp := t.TempDir()
		stateDir := filepath.Join(tmp, "runtime")
		holders := newFakeHolderManager()
		ad := newFakeAdapter(runtime.KindClaude)

		env, err := runtimeenv.New(runtimeenv.Config{
			HomeDir:          tmp,
			StateDir:         stateDir,
			Holders:          holders,
			Adapters:         []runtime.Adapter{ad},
			ReconnectBackoff: []time.Duration{20 * time.Millisecond, 40 * time.Millisecond, 80 * time.Millisecond},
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

		seq1 := pushWire(h.tr, wireMsg{Type: "turn_start", TurnID: "t1", Prompt: "long job"})
		up.waitFor(t, "working", func(evs []*pb.Envelope) bool {
			for _, ev := range evs {
				for _, ds := range ev.GetSessionsReport().GetSessions() {
					if ds.SessionId == sid && ds.HostStatus == pb.HostStatus_HOST_STATUS_WORKING {
						return true
					}
				}
			}
			return false
		})

		// Temporarily fail Connect once so we observe degraded state + record preservation,
		// then allow backoff reconnect to succeed.
		holders.mu.Lock()
		holders.connectErr = errors.New("socket temporarily busy")
		holders.mu.Unlock()

		if err := holders.detachLive(h.holderID); err != nil {
			t.Fatal(err)
		}
		up.waitFor(t, "degraded unknown on unexpected detach", func(evs []*pb.Envelope) bool {
			for _, ev := range evs {
				for _, ds := range ev.GetSessionsReport().GetSessions() {
					if ds.SessionId == sid && ds.HostStatus == pb.HostStatus_HOST_STATUS_UNKNOWN {
						return true
					}
				}
			}
			return false
		})
		matches, _ := filepath.Glob(filepath.Join(stateDir, "sessions", "*.json"))
		if len(matches) != 1 {
			t.Fatalf("review #1 violated: expected session record preserved on unexpected detach, got %d", len(matches))
		}
		if h.tr.AckedSeq() > seq1 {
			t.Fatalf("unexpected detach Acked past last checkpoint (%d > %d)", h.tr.AckedSeq(), seq1)
		}

		// Allow reconnect -> session returns to WORKING and receives subsequent frames!
		holders.mu.Lock()
		holders.connectErr = nil
		holders.mu.Unlock()

		pushWire(h.tr, wireMsg{Type: "message", TurnID: "t1", Role: "assistant", Text: "after-reconnect"})
		pushWire(h.tr, wireMsg{Type: "turn_end", TurnID: "t1", Status: "completed"})

		up.waitFor(t, "post-reconnect answer delivered", func(evs []*pb.Envelope) bool {
			for _, ev := range evs {
				for _, it := range ev.GetItemsReport().GetItems() {
					if it.Text == "after-reconnect" {
						return true
					}
				}
			}
			return false
		})
	})

	t.Run("unreachable_until_next_start_not_terminated", func(t *testing.T) {
		// Ported from zz_probe_test.go: holder drops while unreachable; record stays
		// on disk so next Start re-attaches instead of terminating holder as untracked!
		tmp := t.TempDir()
		stateDir := filepath.Join(tmp, "runtime")
		holders := newFakeHolderManager()
		ad := newFakeAdapter(runtime.KindClaude)

		env1, err := runtimeenv.New(runtimeenv.Config{
			HomeDir:          tmp,
			StateDir:         stateDir,
			Holders:          holders,
			Adapters:         []runtime.Adapter{ad},
			ReconnectBackoff: []time.Duration{15 * time.Millisecond},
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
			Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{EnvId: "runtime", Cwd: tmp, Launcher: "claude"}},
		})
		if err != nil {
			t.Fatal(err)
		}
		sid := rep.GetSessionSummary().GetRef().GetSessionId()
		h := holders.latest()

		pushWire(h.tr, wireMsg{Type: "turn_start", TurnID: "t1", Prompt: "long job"})
		up1.waitFor(t, "working", func(evs []*pb.Envelope) bool {
			for _, ev := range evs {
				for _, ds := range ev.GetSessionsReport().GetSessions() {
					if ds.SessionId == sid && ds.HostStatus == pb.HostStatus_HOST_STATUS_WORKING {
						return true
					}
				}
			}
			return false
		})

		holders.mu.Lock()
		holders.connectErr = errors.New("still unreachable")
		holders.mu.Unlock()
		if err := holders.detachLive(h.holderID); err != nil {
			t.Fatal(err)
		}
		time.Sleep(100 * time.Millisecond)

		matches, _ := filepath.Glob(filepath.Join(stateDir, "sessions", "*.json"))
		if len(matches) != 1 {
			t.Fatalf("expected 1 session record after drop, got %d", len(matches))
		}
		env1.Shutdown(ctx)

		// Restart with holder reachable again -> Start MUST reattach, NEVER terminate!
		holders.mu.Lock()
		holders.connectErr = nil
		holders.mu.Unlock()
		env2, err := runtimeenv.New(runtimeenv.Config{
			HomeDir:           tmp,
			StateDir:          stateDir,
			Holders:           holders,
			Adapters:          []runtime.Adapter{ad},
			CloseGraceTimeout: 300 * time.Millisecond,
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := env2.Start(ctx); err != nil {
			t.Fatal(err)
		}
		defer env2.Shutdown(ctx)

		if term, _ := h.tr.Terminated(); term || holders.wasCleaned(h.holderID) {
			t.Fatalf("review #1 violated: surviving holder was terminated/cleaned after restart (term=%v cleaned=%v)",
				term, holders.wasCleaned(h.holderID))
		}
	})
}

// --- Review #3 (Medium): Stale Runner & Canceled Request Context Do Not Delete Session ---

func TestReview2StaleRunnerAndCanceledRequestCtxDoNotDeleteSession(t *testing.T) {
	ctx := context.Background()

	t.Run("release_idle_canceled_req_ctx_still_transitions_to_sleeping", func(t *testing.T) {
		tmp := t.TempDir()
		stateDir := filepath.Join(tmp, "runtime")
		holders := newFakeHolderManager()
		ad := newFakeAdapter(runtime.KindClaude)

		env, err := runtimeenv.New(runtimeenv.Config{
			HomeDir:           tmp,
			StateDir:          stateDir,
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

		// Hold Close(false) behind a gate with closeRespectsCtx=true, cancel the
		// inbound request ctx (hub disconnect), then let the runner exit ->
		// session MUST become sleeping, NOT fail or be deleted!
		gate := make(chan struct{})
		ad.mu.Lock()
		ad.delayCloseGate = gate
		ad.closeRespectsCtx = true
		ad.mu.Unlock()

		reqCtx, reqCancel := context.WithCancel(ctx)
		doneCh := make(chan error, 1)
		go func() {
			_, rerr := env.HandleRequest(reqCtx, &pb.Envelope{
				Body: &pb.Envelope_ReleaseSession{ReleaseSession: &pb.ReleaseSession{Session: ref}},
			})
			doneCh <- rerr
		}()
		time.Sleep(50 * time.Millisecond)
		reqCancel()
		time.Sleep(50 * time.Millisecond)
		close(gate)

		select {
		case err := <-doneCh:
			if err != nil {
				t.Fatalf("ReleaseSession returned error: %v", err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("ReleaseSession timed out")
		}

		up.waitFor(t, "sleeping preserved after canceled req ctx", func(evs []*pb.Envelope) bool {
			for _, ev := range evs {
				for _, ds := range ev.GetSessionsReport().GetSessions() {
					if ds.SessionId == sid && ds.Sleeping {
						return true
					}
				}
			}
			return false
		})
		matches, _ := filepath.Glob(filepath.Join(stateDir, "sessions", "*.json"))
		if len(matches) != 1 {
			t.Fatalf("review #3 violated: session record deleted when request ctx canceled during release; files=%v", matches)
		}
	})

	t.Run("set_options_restart_canceled_req_ctx_does_not_delete_session", func(t *testing.T) {
		tmp := t.TempDir()
		stateDir := filepath.Join(tmp, "runtime")
		holders := newFakeHolderManager()
		ad := newFakeAdapter(runtime.KindClaude)
		ad.reconfigRestart = true

		env, err := runtimeenv.New(runtimeenv.Config{
			HomeDir:           tmp,
			StateDir:          stateDir,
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

		gate := make(chan struct{})
		ad.mu.Lock()
		ad.delayCloseGate = gate
		ad.closeRespectsCtx = true
		ad.mu.Unlock()

		reqCtx, reqCancel := context.WithCancel(ctx)
		doneCh := make(chan error, 1)
		go func() {
			_, rerr := env.HandleRequest(reqCtx, &pb.Envelope{
				Body: &pb.Envelope_SetSessionOptions{SetSessionOptions: &pb.SetSessionOptions{
					Session: ref,
					Model:   "model-next",
				}},
			})
			doneCh <- rerr
		}()
		time.Sleep(50 * time.Millisecond)
		reqCancel()
		time.Sleep(50 * time.Millisecond)
		ad.mu.Lock()
		ad.delayCloseGate = nil
		ad.mu.Unlock()
		close(gate)

		select {
		case err := <-doneCh:
			if err != nil {
				t.Fatalf("SetSessionOptions restart failed: %v", err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("SetSessionOptions restart timed out")
		}

		// Session MUST still be alive and restarted (not deleted!).
		if _, err := env.HandleRequest(ctx, &pb.Envelope{
			Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{Session: ref, Text: "still alive"}},
		}); err != nil {
			t.Fatalf("review #3 violated: session deleted after canceled restart request ctx: %v", err)
		}
	})

	t.Run("late_close_from_timed_out_stale_runner_does_not_delete_new_runner", func(t *testing.T) {
		tmp := t.TempDir()
		stateDir := filepath.Join(tmp, "runtime")
		holders := newFakeHolderManager()
		ad := newFakeAdapter(runtime.KindClaude)
		ad.interruptUnconfirmed = true

		env, err := runtimeenv.New(runtimeenv.Config{
			HomeDir:           tmp,
			StateDir:          stateDir,
			Holders:           holders,
			Adapters:          []runtime.Adapter{ad},
			CloseGraceTimeout: 100 * time.Millisecond,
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

		// Make old runner block its Close(true) well past CloseGraceTimeout + 1s fallback
		// by intercepting via hangImportAttach-like delay on a custom runner? Even simpler:
		// let recycle complete with a slow old runner, then emit a late CloseNormal on oldRunner!
		ad.mu.Lock()
		oldRunner := ad.activeRunner
		ad.mu.Unlock()

		// Trigger recycle so a replacement runner becomes s.runner.
		if _, err := env.HandleRequest(ctx, &pb.Envelope{
			Body: &pb.Envelope_Interrupt{Interrupt: &pb.Interrupt{Session: ref}},
		}); err != nil {
			t.Fatal(err)
		}
		deadline := time.After(3 * time.Second)
		for {
			ad.mu.Lock()
			cur := ad.activeRunner
			ad.mu.Unlock()
			if cur != oldRunner {
				break
			}
			select {
			case <-deadline:
				t.Fatal("replacement runner never opened")
			case <-time.After(15 * time.Millisecond):
			}
		}

		// Verify new session is alive & unaffected; also test timed-out releaseSessionIdle
		// where old runner closes late after s.sleeping = true.
		gate := make(chan struct{})
		ad.mu.Lock()
		ad.hangGracefulClose = true
		ad.delayCloseGate = gate // holds Close(true) too until released after sleep!
		ad.mu.Unlock()

		if _, err := env.HandleRequest(ctx, &pb.Envelope{
			Body: &pb.Envelope_ReleaseSession{ReleaseSession: &pb.ReleaseSession{Session: ref}},
		}); err != nil {
			t.Fatalf("ReleaseSession: %v", err)
		}
		// Session is now sleeping with s.runner == nil; now release the stale runner's StreamExit!
		ad.mu.Lock()
		ad.hangGracefulClose = false
		ad.delayCloseGate = nil
		ad.mu.Unlock()
		close(gate)
		time.Sleep(150 * time.Millisecond)

		// Sleeping session and its disk record MUST still exist and wake cleanly!
		matches, _ := filepath.Glob(filepath.Join(stateDir, "sessions", "*.json"))
		if len(matches) != 1 {
			t.Fatalf("review #3 violated: late stale runner exit deleted sleeping session record; files=%v", matches)
		}
		// Also verify a stale runner emitting CloseNormal AFTER a replacement
		// runner is already active does NOT delete the active session (kills r3-no-stale-check)!
		staleAd := &staleExitAdapter{fakeAdapter: newFakeAdapter(runtime.KindClaude), staleEmitCh: make(chan struct{})}
		staleAd.interruptUnconfirmed = true
		staleHolders := newFakeHolderManager()
		staleState := filepath.Join(t.TempDir(), "runtime")
		staleEnv, err := runtimeenv.New(runtimeenv.Config{
			HomeDir:           tmp,
			StateDir:          staleState,
			Holders:           staleHolders,
			Adapters:          []runtime.Adapter{staleAd},
			CloseGraceTimeout: 80 * time.Millisecond,
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := staleEnv.Start(ctx); err != nil {
			t.Fatal(err)
		}
		var closeStaleOnce sync.Once
		closeStale := func() { closeStaleOnce.Do(func() { close(staleAd.staleEmitCh) }) }
		defer staleEnv.Shutdown(ctx)
		defer closeStale()
		sRep, err := staleEnv.HandleRequest(ctx, &pb.Envelope{
			Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{EnvId: "runtime", Cwd: tmp, Launcher: "claude"}},
		})
		if err != nil {
			t.Fatal(err)
		}
		sRef := sRep.GetSessionSummary().GetRef()
		// Trigger recycle: first runner refuses to close within CloseGraceTimeout,
		// so a replacement runner is opened while first runner's consumeEvents is still alive.
		if _, err := staleEnv.HandleRequest(ctx, &pb.Envelope{
			Body: &pb.Envelope_Interrupt{Interrupt: &pb.Interrupt{Session: sRef}},
		}); err != nil {
			t.Fatal(err)
		}
		waitNew := time.After(4 * time.Second)
		for {
			staleAd.mu.Lock()
			opens := staleAd.openCount
			staleAd.mu.Unlock()
			if opens >= 2 {
				break
			}
			select {
			case <-waitNew:
				t.Fatal("timed out waiting for replacement runner to open")
			case <-time.After(15 * time.Millisecond):
			}
		}
		// Send one message first to guarantee recycleSession has finished and
		// cleared s.restarting (releasing s.sendMu) before the stale runner closes!
		if _, err := staleEnv.HandleRequest(ctx, &pb.Envelope{
			Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{Session: sRef, Text: "confirm replacement active"}},
		}); err != nil {
			t.Fatalf("replacement runner not active after recycle: %v", err)
		}
		// Now emit CloseNormal on the STALE first runner -> active session MUST survive!
		closeStale()
		time.Sleep(100 * time.Millisecond)
		if _, err := staleEnv.HandleRequest(ctx, &pb.Envelope{
			Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{Session: sRef, Text: "active after stale CloseNormal"}},
		}); err != nil {
			t.Fatalf("review #3 violated: stale runner CloseNormal deleted active session: %v", err)
		}
	})
}

// staleExitAdapter keeps the first opened runner's Events() channel open even
// after Close/Detach until staleEmitCh is closed, then emits CloseNormal to
// verify handleSessionClosed ignores terminal events from stale runners.
type staleExitAdapter struct {
	*fakeAdapter
	staleEmitCh chan struct{}
}

type staleExitRunner struct {
	*fakeRunner
	ch chan runtime.Event
}

func (a *staleExitAdapter) Open(ctx context.Context, host runtime.Host, req runtime.OpenReq) (runtime.Runner, error) {
	base, err := a.fakeAdapter.Open(ctx, host, req)
	if err != nil {
		return nil, err
	}
	a.mu.Lock()
	isFirst := a.openCount == 1
	a.mu.Unlock()
	if !isFirst {
		return base, nil
	}
	fr := base.(*fakeRunner)
	ch := make(chan runtime.Event, 8)
	go func() {
		<-a.staleEmitCh
		ch <- runtime.SessionClosedEvent{Reason: runtime.CloseNormal}
		close(ch)
	}()
	return &staleExitRunner{fakeRunner: fr, ch: ch}, nil
}

func (r *staleExitRunner) Events() <-chan runtime.Event      { return r.ch }
func (r *staleExitRunner) Close(context.Context, bool) error { return nil }

// --- Review #4 (Medium): Panic Recovery in consumeEvents and Start ---

type panickingUplink struct {
	*recordingUplink
	mu          sync.Mutex
	panicSubstr string
	panicked    bool
}

func (u *panickingUplink) Notify(ctx context.Context, ev *pb.Envelope) error {
	if ir := ev.GetItemsReport(); ir != nil {
		for _, it := range ir.Items {
			u.mu.Lock()
			match := !u.panicked && u.panicSubstr != "" && strings.Contains(it.Text, u.panicSubstr)
			if match {
				u.panicked = true
			}
			u.mu.Unlock()
			if match {
				panic("injected poison frame panic")
			}
		}
	}
	return u.recordingUplink.Notify(ctx, ev)
}

func TestReview2PanicRecoveryIsolatesSessionAndSurvivesRestart(t *testing.T) {
	ctx := context.Background()

	t.Run("consume_events_panic_isolates_without_ack_and_survives_restart", func(t *testing.T) {
		tmp := t.TempDir()
		stateDir := filepath.Join(tmp, "runtime")
		holders := newFakeHolderManager()
		ad := newFakeAdapter(runtime.KindClaude)

		env1, err := runtimeenv.New(runtimeenv.Config{
			HomeDir:  tmp,
			StateDir: stateDir,
			Holders:  holders,
			Adapters: []runtime.Adapter{ad},
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := env1.Start(ctx); err != nil {
			t.Fatal(err)
		}
		up1 := &panickingUplink{
			recordingUplink: newRecordingUplink(),
			panicSubstr:     "POISON_FRAME",
		}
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
		ref := &pb.SessionRef{EnvId: "runtime", SessionId: sid}
		h := holders.latest()

		seqGood := pushWire(h.tr, wireMsg{Type: "turn_start", TurnID: "t1", Prompt: "ok"})
		up1.waitFor(t, "working", func(evs []*pb.Envelope) bool {
			for _, ev := range evs {
				for _, ds := range ev.GetSessionsReport().GetSessions() {
					if ds.SessionId == sid && ds.HostStatus == pb.HostStatus_HOST_STATUS_WORKING {
						return true
					}
				}
			}
			return false
		})
		// Inject poison frame -> panics inside consumeEvents -> recovered, detached without Ack, marked faulted!
		seqPoison := pushWire(h.tr, wireMsg{Type: "message", TurnID: "t1", Role: "assistant", Text: "POISON_FRAME"})

		up1.waitFor(t, "session isolated with HOST_STATUS_UNKNOWN", func(evs []*pb.Envelope) bool {
			for _, ev := range evs {
				for _, ds := range ev.GetSessionsReport().GetSessions() {
					if ds.SessionId == sid && ds.HostStatus == pb.HostStatus_HOST_STATUS_UNKNOWN {
						return true
					}
				}
			}
			return false
		})
		if h.tr.AckedSeq() >= seqPoison {
			t.Fatalf("review #4 violated: poison frame seq=%d was Acked (AckedSeq=%d)", seqPoison, h.tr.AckedSeq())
		}
		rec := readOnlySessionRecord(t, stateDir)
		if !rec.Faulted || rec.State.LastSeq != seqGood {
			t.Fatalf("expected Faulted=true LastSeq=%d, got Faulted=%v LastSeq=%d", seqGood, rec.Faulted, rec.State.LastSeq)
		}
		env1.Shutdown(ctx)

		// Restart env2 -> MUST NOT replay poison frame (attachCount unchanged); session stays visible
		// as HOST_STATUS_UNKNOWN and user can manually EndSession to terminate holder and clean up!
		ad.mu.Lock()
		attachesBefore := ad.attachCount
		ad.mu.Unlock()

		env2, err := runtimeenv.New(runtimeenv.Config{
			HomeDir:  tmp,
			StateDir: stateDir,
			Holders:  holders,
			Adapters: []runtime.Adapter{ad},
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := env2.Start(ctx); err != nil {
			t.Fatal(err)
		}
		defer env2.Shutdown(ctx)
		ad.mu.Lock()
		attachesAfter := ad.attachCount
		ad.mu.Unlock()
		if attachesAfter != attachesBefore {
			t.Fatalf("faulted session was re-attached on restart (crash-loop risk): attaches %d->%d", attachesBefore, attachesAfter)
		}

		up2 := newRecordingUplink()
		if err := env2.Attach(ctx, up2, nil); err != nil {
			t.Fatal(err)
		}
		foundVisible := false
		for _, ev := range up2.snapshot() {
			for _, ds := range ev.GetSessionsReport().GetSessions() {
				if ds.SessionId == sid && ds.HostStatus == pb.HostStatus_HOST_STATUS_UNKNOWN {
					foundVisible = true
				}
			}
		}
		if !foundVisible {
			t.Fatal("faulted session not visible in UI after restart")
		}
		if _, err := env2.HandleRequest(ctx, &pb.Envelope{
			Body: &pb.Envelope_EndSession{EndSession: &pb.EndSession{Session: ref, Force: true}},
		}); err != nil {
			t.Fatalf("manual EndSession on faulted session failed: %v", err)
		}
		if !holders.wasCleaned(h.holderID) {
			t.Fatal("manual EndSession on faulted session did not clean up surviving holder")
		}
	})

	t.Run("start_attach_panic_recovered_and_visible", func(t *testing.T) {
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

		ad.attachPanic = true
		env2, _ := runtimeenv.New(runtimeenv.Config{HomeDir: tmp, StateDir: stateDir, Holders: holders, Adapters: []runtime.Adapter{ad}})
		if err := env2.Start(ctx); err != nil {
			t.Fatalf("Start failed on Attach panic: %v", err)
		}
		defer env2.Shutdown(ctx)
		up2 := newRecordingUplink()
		if err := env2.Attach(ctx, up2, nil); err != nil {
			t.Fatal(err)
		}
		visible := false
		for _, ev := range up2.snapshot() {
			for _, ds := range ev.GetSessionsReport().GetSessions() {
				if ds.SessionId == sid && ds.HostStatus == pb.HostStatus_HOST_STATUS_UNKNOWN {
					visible = true
				}
			}
		}
		if !visible {
			t.Fatal("Attach-panicked session not visible in SessionsReport")
		}
	})
}

// --- Review #5 (Medium): Start Attach Failure Visible & Retryable + Machine Reboot Restores Sleeping ---

func TestReview2StartAttachFailureVisibleRetryableAndRebootResumesSleeping(t *testing.T) {
	ctx := context.Background()

	t.Run("start_attach_failure_visible_and_retryable", func(t *testing.T) {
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
		ref := &pb.SessionRef{EnvId: "runtime", SessionId: sid}
		env1.Shutdown(ctx)

		// Fail Attach on Start -> session MUST enter memory as HOST_STATUS_UNKNOWN!
		ad.attachErr = errors.New("temporary attach failure")
		env2, _ := runtimeenv.New(runtimeenv.Config{
			HomeDir:          tmp,
			StateDir:         stateDir,
			Holders:          holders,
			Adapters:         []runtime.Adapter{ad},
			ReconnectBackoff: []time.Duration{5 * time.Second}, // slow so we test manual retry
		})
		if err := env2.Start(ctx); err != nil {
			t.Fatal(err)
		}
		defer env2.Shutdown(ctx)
		up2 := newRecordingUplink()
		if err := env2.Attach(ctx, up2, nil); err != nil {
			t.Fatal(err)
		}
		visible := false
		for _, ev := range up2.snapshot() {
			for _, ds := range ev.GetSessionsReport().GetSessions() {
				if ds.SessionId == sid && ds.HostStatus == pb.HostStatus_HOST_STATUS_UNKNOWN {
					visible = true
				}
			}
		}
		if !visible {
			t.Fatal("review #5 violated: Start Attach-failed session missing from SessionsReport")
		}

		// Clear attachErr -> SendMessage retries Attach on demand and succeeds!
		ad.mu.Lock()
		ad.attachErr = nil
		ad.mu.Unlock()
		if _, err := env2.HandleRequest(ctx, &pb.Envelope{
			Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{Session: ref, Text: "retry now"}},
		}); err != nil {
			t.Fatalf("SendMessage retry on attach-failed session failed: %v", err)
		}
	})

	t.Run("start_attach_failure_auto_reconnects_in_background", func(t *testing.T) {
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

		// Fail initial Start Attach, then clear attachErr WITHOUT calling SendMessage:
		// background startReconnect MUST automatically recover the session to IDLE!
		ad.mu.Lock()
		ad.attachErr = errors.New("transient startup attach error")
		ad.mu.Unlock()
		env2, _ := runtimeenv.New(runtimeenv.Config{
			HomeDir:          tmp,
			StateDir:         stateDir,
			Holders:          holders,
			Adapters:         []runtime.Adapter{ad},
			ReconnectBackoff: []time.Duration{25 * time.Millisecond, 50 * time.Millisecond, 100 * time.Millisecond},
		})
		if err := env2.Start(ctx); err != nil {
			t.Fatal(err)
		}
		defer env2.Shutdown(ctx)
		up2 := newRecordingUplink()
		if err := env2.Attach(ctx, up2, nil); err != nil {
			t.Fatal(err)
		}
		ad.mu.Lock()
		ad.attachErr = nil
		ad.mu.Unlock()

		up2.waitFor(t, "background reconnect recovered degraded Start session to IDLE", func(evs []*pb.Envelope) bool {
			for _, ev := range evs {
				for _, ds := range ev.GetSessionsReport().GetSessions() {
					if ds.SessionId == sid && ds.HostStatus == pb.HostStatus_HOST_STATUS_IDLE && !ds.Sleeping {
						return true
					}
				}
			}
			return false
		})
	})

	t.Run("machine_reboot_terminated_and_vanished_holders_restore_sleeping", func(t *testing.T) {
		tmp := t.TempDir()
		stateDir := filepath.Join(tmp, "runtime")
		if err := os.MkdirAll(filepath.Join(stateDir, "sessions"), 0o700); err != nil {
			t.Fatal(err)
		}
		holders := newFakeHolderManager()
		ad := newFakeAdapter(runtime.KindClaude) // Caps.Resume = true

		// Case 1: Holder metadata marked StatusTerminated after machine reboot.
		spool := runtimetest.NewManualTransport()
		pushWire(spool, wireMsg{Type: "message", TurnID: "t1", Role: "assistant", Text: "before-reboot"})
		spool.PushExit(0, "")
		holders.holders["h-term"] = &fakeHolderEntry{
			holderID:         "h-term",
			sessionKey:       "s_term",
			tr:               spool,
			alive:            false,
			completedUnacked: true,
			terminated:       true,
		}
		recTerm := runtimeenv.SessionRecord{
			Version:    1,
			SessionKey: "s_term",
			SessionID:  "claude:reboot-term-1",
			State: runtime.RunnerState{
				Version:  1,
				Ref:      runtime.SessionRef{Agent: runtime.KindClaude, NativeID: "reboot-term-1"},
				HolderID: "h-term",
				Launcher: runtime.LauncherConfig{Name: "claude", Agent: runtime.KindClaude, Command: []string{"claude"}},
				Cwd:      tmp,
			},
		}
		bTerm, _ := json.Marshal(recTerm)
		_ = os.WriteFile(filepath.Join(stateDir, "sessions", "s_term.json"), bTerm, 0o600)

		// Case 2: Holder vanished completely after machine reboot.
		recVanish := runtimeenv.SessionRecord{
			Version:    1,
			SessionKey: "s_vanish",
			SessionID:  "claude:reboot-vanish-1",
			State: runtime.RunnerState{
				Version:  1,
				Ref:      runtime.SessionRef{Agent: runtime.KindClaude, NativeID: "reboot-vanish-1"},
				HolderID: "h-gone",
				Launcher: runtime.LauncherConfig{Name: "claude", Agent: runtime.KindClaude, Command: []string{"claude"}},
				Cwd:      tmp,
			},
		}
		bVanish, _ := json.Marshal(recVanish)
		_ = os.WriteFile(filepath.Join(stateDir, "sessions", "s_vanish.json"), bVanish, 0o600)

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
		sleeping := map[string]bool{}
		for _, ev := range up.snapshot() {
			for _, ds := range ev.GetSessionsReport().GetSessions() {
				if ds.Sleeping && ds.HostStatus == pb.HostStatus_HOST_STATUS_IDLE {
					sleeping[ds.SessionId] = true
				}
			}
		}
		if !sleeping["claude:reboot-term-1"] || !sleeping["claude:reboot-vanish-1"] {
			t.Fatalf("review #5 violated: expected both post-reboot resumable sessions sleeping, got %v", sleeping)
		}
		// Both can be woken by SendMessage!
		for _, sid := range []string{"claude:reboot-term-1", "claude:reboot-vanish-1"} {
			if _, err := env.HandleRequest(ctx, &pb.Envelope{
				Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{
					Session: &pb.SessionRef{EnvId: "runtime", SessionId: sid},
					Text:    "hello after reboot",
				}},
			}); err != nil {
				t.Fatalf("wake %s after reboot failed: %v", sid, err)
			}
		}
	})
}

// --- Review #6 (Low): Out-of-Band Persist Never Mixes Stale AdapterState with Newer LastSeq ---

func TestReview2PersistNeverMixesStaleAdapterStateWithNewerLastSeq(t *testing.T) {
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
	ref := &pb.SessionRef{EnvId: "runtime", SessionId: sid}
	h := holders.latest()

	// Open a pending interaction so AdapterState contains OpenIx at seqPerm,
	// wait for its CheckpointEvent to be persisted/acked, then run out-of-band
	// SetSessionOptions concurrently with more checkpoints and verify disk never
	// mixes a newer LastSeq with a stale/empty AdapterState.
	waitForCheckpointAck := func(seq uint64) {
		deadline := time.After(3 * time.Second)
		for h.tr.AckedSeq() < seq {
			select {
			case <-deadline:
				t.Fatalf("timed out waiting for checkpoint Ack >= %d (got %d)", seq, h.tr.AckedSeq())
			case <-time.After(10 * time.Millisecond):
			}
		}
	}
	pushWire(h.tr, wireMsg{Type: "turn_start", TurnID: "t1", Prompt: "race"})
	seqPerm := pushWire(h.tr, wireMsg{Type: "perm_req", TurnID: "t1", NativeKey: "perm-race", Tool: "Bash", Summary: "Run ls"})
	waitForCheckpointAck(seqPerm)

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 10; i++ {
			_, _ = env.HandleRequest(ctx, &pb.Envelope{
				Body: &pb.Envelope_SetSessionOptions{SetSessionOptions: &pb.SetSessionOptions{
					Session: ref,
					Model:   "model-1",
				}},
			})
		}
	}()
	var seqLast uint64
	for i := 0; i < 10; i++ {
		seqLast = pushWire(h.tr, wireMsg{Type: "tool_start", TurnID: "t1", ID: "tool-race", Name: "Bash", Kind: "command", Summary: "ls"})
	}
	wg.Wait()
	// Shutdown detaches the transport. Make sure the tool frames reached
	// the durable checkpoint before they can be left for the next attach.
	waitForCheckpointAck(seqLast)
	env.Shutdown(ctx)

	rec := readOnlySessionRecord(t, stateDir)
	if rec.State.LastSeq != seqLast {
		t.Fatalf("expected final LastSeq=%d, got %d", seqLast, rec.State.LastSeq)
	}
	var as fakeAdapterState
	if err := json.Unmarshal(rec.State.AdapterState, &as); err != nil || len(as.OpenIx) != 1 || !as.OpenTools["tool-race"] {
		t.Fatalf("review #6 violated: out-of-band persist lost AdapterState OpenIx/OpenTools: raw=%s", string(rec.State.AdapterState))
	}
}

// --- Review #7 (Low): Spool Import Timeout Preserves LastCP Seq & Attach Waits for ItemsAck ---

func TestReview2SpoolTimeoutLastSeqAndAttachWaitsForItemsAck(t *testing.T) {
	ctx := context.Background()

	t.Run("import_timeout_does_not_advance_last_seq_to_seen_seq", func(t *testing.T) {
		tmp := t.TempDir()
		stateDir := filepath.Join(tmp, "runtime")
		if err := os.MkdirAll(filepath.Join(stateDir, "sessions"), 0o700); err != nil {
			t.Fatal(err)
		}
		spool := runtimetest.NewManualTransport()
		seq1 := pushWire(spool, wireMsg{Type: "message", TurnID: "t1", Role: "assistant", Text: "frame-1"})
		pushWire(spool, wireMsg{Type: "message", TurnID: "t1", Role: "assistant", Text: "frame-2"})
		seq3 := pushWire(spool, wireMsg{Type: "message", TurnID: "t1", Role: "assistant", Text: "frame-3"})

		holders := newFakeHolderManager()
		holders.holders["h-to"] = &fakeHolderEntry{
			holderID:         "h-to",
			sessionKey:       "s_to",
			tr:               spool,
			alive:            false,
			completedUnacked: true,
		}
		rec := runtimeenv.SessionRecord{
			Version:    1,
			SessionKey: "s_to",
			SessionID:  "claude:to-1",
			State: runtime.RunnerState{
				Version:  1,
				Ref:      runtime.SessionRef{Agent: runtime.KindClaude, NativeID: "to-1"},
				HolderID: "h-to",
				Cwd:      tmp,
			},
		}
		b, _ := json.Marshal(rec)
		_ = os.WriteFile(filepath.Join(stateDir, "sessions", "s_to.json"), b, 0o600)

		ad := newFakeAdapter(runtime.KindClaude)
		ad.hangAfterFirstFrame = true // processes seq1, hangs before seq2/seq3 even though dt.SeenSeq() == seq3!

		env, err := runtimeenv.New(runtimeenv.Config{
			HomeDir:       tmp,
			StateDir:      stateDir,
			Holders:       holders,
			Adapters:      []runtime.Adapter{ad},
			ImportTimeout: 150 * time.Millisecond,
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := env.Start(ctx); err != nil {
			t.Fatal(err)
		}
		defer env.Shutdown(ctx)

		got := readOnlySessionRecord(t, stateDir)
		if got.State.LastSeq != seq1 || got.State.LastSeq >= seq3 {
			t.Fatalf("review #7 violated: timed-out import persisted LastSeq=%d (SeenSeq=%d), want last checkpoint %d",
				got.State.LastSeq, seq3, seq1)
		}
	})

	t.Run("attach_waits_for_items_ack_before_deleting_imported_record", func(t *testing.T) {
		tmp := t.TempDir()
		stateDir := filepath.Join(tmp, "runtime")
		if err := os.MkdirAll(filepath.Join(stateDir, "sessions"), 0o700); err != nil {
			t.Fatal(err)
		}
		spool := runtimetest.NewManualTransport()
		pushWire(spool, wireMsg{Type: "message", TurnID: "t1", Role: "assistant", Text: "must-wait-ack"})
		spool.PushExit(0, "")

		holders := newFakeHolderManager()
		holders.holders["h-ackwait"] = &fakeHolderEntry{
			holderID:         "h-ackwait",
			sessionKey:       "s_ackwait",
			tr:               spool,
			alive:            false,
			completedUnacked: true,
		}
		rec := runtimeenv.SessionRecord{
			Version:    1,
			SessionKey: "s_ackwait",
			SessionID:  "claude:ackwait-1",
			HistoryID:  "h-ackwait",
			State: runtime.RunnerState{
				Version:   1,
				Ref:       runtime.SessionRef{Agent: runtime.KindClaude, NativeID: "ackwait-1"},
				HolderID:  "h-ackwait",
				HistoryID: "h-ackwait",
				Cwd:       tmp,
			},
		}
		b, _ := json.Marshal(rec)
		_ = os.WriteFile(filepath.Join(stateDir, "sessions", "s_ackwait.json"), b, 0o600)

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

		up := newRecordingUplink()
		if err := env.Attach(ctx, up, nil); err != nil {
			t.Fatal(err)
		}
		// Record MUST still exist on disk right after Attach (before hub sends ItemsAck)!
		matchesBefore, _ := filepath.Glob(filepath.Join(stateDir, "sessions", "*.json"))
		if len(matchesBefore) != 1 {
			t.Fatalf("review #7 violated: imported record deleted before ItemsAck arrived; files=%v", matchesBefore)
		}

		// Extract reported cursor and send ItemsAck -> now record MUST be deleted!
		var reportedCur, reportedHist string
		for _, ev := range up.snapshot() {
			if ir := ev.GetItemsReport(); ir != nil && ir.SessionId == "claude:ackwait-1" {
				reportedCur = ir.Cursor
				reportedHist = ir.History
			}
		}
		env.HandleEvent(ctx, &pb.Envelope{Body: &pb.Envelope_ItemsAck{ItemsAck: &pb.ItemsAck{
			EnvId:     "runtime",
			SessionId: "claude:ackwait-1",
			History:   reportedHist,
			Cursor:    reportedCur,
		}}})

		matchesAfter, _ := filepath.Glob(filepath.Join(stateDir, "sessions", "*.json"))
		if len(matchesAfter) != 0 {
			t.Fatalf("expected imported record deleted after ItemsAck, found %v", matchesAfter)
		}
	})
}

// --- Review #8 (Low): ItemsAck History Guard & ReadHistory ItemCursor Bump ---

func TestReview2CursorHistoryGuardAndReadHistoryItemCursorBump(t *testing.T) {
	ctx := context.Background()

	t.Run("items_ack_ignores_stale_history", func(t *testing.T) {
		tmp := t.TempDir()
		holders := newFakeHolderManager()
		ad := newFakeAdapter(runtime.KindClaude)
		env, _ := runtimeenv.New(runtimeenv.Config{HomeDir: tmp, Holders: holders, Adapters: []runtime.Adapter{ad}})
		_ = env.Start(ctx)
		defer env.Shutdown(ctx)
		up := newRecordingUplink()
		_ = env.Attach(ctx, up, nil)

		rep, err := env.HandleRequest(ctx, &pb.Envelope{
			Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{EnvId: "runtime", Cwd: tmp, Launcher: "claude"}},
		})
		if err != nil {
			t.Fatal(err)
		}
		sid := rep.GetSessionSummary().GetRef().GetSessionId()
		h := holders.latest()

		pushWire(h.tr, wireMsg{Type: "message", TurnID: "t1", Role: "assistant", Text: "old-hist-msg"})
		up.waitFor(t, "old-hist-msg", func(evs []*pb.Envelope) bool {
			for _, ev := range evs {
				for _, it := range ev.GetItemsReport().GetItems() {
					if it.Text == "old-hist-msg" {
						return true
					}
				}
			}
			return false
		})
		var oldHist string
		for _, ev := range up.snapshot() {
			if ir := ev.GetItemsReport(); ir != nil && ir.SessionId == sid {
				oldHist = ir.History
			}
		}

		// Trigger full rewrite into a new history namespace, then emit a new item.
		ad.mu.Lock()
		r := ad.activeRunner
		ad.mu.Unlock()
		r.emit(runtime.HistoryRewrittenEvent{
			EventMeta:   r.nextMeta(""),
			FullRewrite: true,
			NewHistory:  "hist-v2",
		})
		pushWire(h.tr, wireMsg{Type: "message", TurnID: "t2", Role: "assistant", Text: "new-hist-msg"})
		up.waitFor(t, "new-hist-msg", func(evs []*pb.Envelope) bool {
			for _, ev := range evs {
				if ir := ev.GetItemsReport(); ir != nil && ir.History == "hist-v2" {
					for _, it := range ir.Items {
						if it.Text == "new-hist-msg" {
							return true
						}
					}
				}
			}
			return false
		})

		// Send stale ItemsAck for oldHist with huge cursor -> MUST NOT prune "new-hist-msg"!
		env.HandleEvent(ctx, &pb.Envelope{Body: &pb.Envelope_ItemsAck{ItemsAck: &pb.ItemsAck{
			EnvId:     "runtime",
			SessionId: sid,
			History:   oldHist,
			Cursor:    "999",
		}}})

		// Re-attach at cursor "" -> "new-hist-msg" MUST still be present in buffer!
		up2 := newRecordingUplink()
		if err := env.Attach(ctx, up2, nil); err != nil {
			t.Fatal(err)
		}
		foundNew := false
		for _, ev := range up2.snapshot() {
			for _, it := range ev.GetItemsReport().GetItems() {
				if it.Text == "new-hist-msg" {
					foundNew = true
				}
			}
		}
		if !foundNew {
			t.Fatal("review #8 violated: stale ItemsAck from old history pruned new history items")
		}
	})

	t.Run("read_history_fallback_bumps_item_cursor", func(t *testing.T) {
		tmp := t.TempDir()
		stateDir := filepath.Join(tmp, "runtime")
		if err := os.MkdirAll(filepath.Join(stateDir, "sessions"), 0o700); err != nil {
			t.Fatal(err)
		}
		holders := newFakeHolderManager()
		ad := newFakeAdapter(runtime.KindClaude)
		// ReadHistory returns 5 events while persisted ItemCursor is only 2 (with buffer gap).
		for i := 1; i <= 5; i++ {
			ad.readHistoryEvents = append(ad.readHistoryEvents, runtime.MessageEvent{
				EventMeta: runtime.EventMeta{Seq: uint64(i)},
				Role:      runtime.RoleAssistant,
				Text:      "native-hist-item",
			})
		}
		tr := runtimetest.NewManualTransport()
		holders.holders["h-rh"] = &fakeHolderEntry{
			holderID:   "h-rh",
			sessionKey: "s_rh",
			tr:         tr,
			liveTr:     tr,
			alive:      true,
		}
		rec := runtimeenv.SessionRecord{
			Version:    1,
			SessionKey: "s_rh",
			SessionID:  "claude:rh-1",
			HistoryID:  "h-rh",
			ItemCursor: 2, // empty BufferedItems -> triggers gap -> ReadHistory returns 5 items -> cursor "5"
			State: runtime.RunnerState{
				Version:   1,
				Ref:       runtime.SessionRef{Agent: runtime.KindClaude, NativeID: "rh-1"},
				HolderID:  "h-rh",
				HistoryID: "h-rh",
				Cwd:       tmp,
			},
		}
		b, _ := json.Marshal(rec)
		_ = os.WriteFile(filepath.Join(stateDir, "sessions", "s_rh.json"), b, 0o600)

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
		// Now emit a live message -> its cursor MUST be "6" (> "5"), NOT "3"!
		pushWire(tr, wireMsg{Type: "message", TurnID: "t2", Role: "assistant", Text: "live-after-rh"})
		var liveCur string
		up.waitFor(t, "live-after-rh cursor > 5", func(evs []*pb.Envelope) bool {
			for _, ev := range evs {
				if ir := ev.GetItemsReport(); ir != nil {
					for _, it := range ir.Items {
						if it.Text == "live-after-rh" {
							liveCur = ir.Cursor
							return true
						}
					}
				}
			}
			return false
		})
		if liveCur != "6" {
			t.Fatalf("review #8 violated: post-ReadHistory live cursor = %q, want %q", liveCur, "6")
		}
	})
}

// --- Review #9 (Low): Exec.Close & RunOnce Bounded Wait with Escaped setsid Grandchild ---

func TestReview2ExecCloseAndRunOnceWithEscapedGrandchild(t *testing.T) {
	if goruntime.GOOS == "windows" {
		t.Skip("POSIX setsid grandchild test is Unix-only")
	}
	perlPath, err := exec.LookPath("perl")
	if err != nil {
		t.Skip("perl not installed")
	}
	h := runtimeenv.NewDaemonHost(runtimeenv.HostOptions{HomeDir: t.TempDir()})
	script := `use POSIX; if (fork()==0) { POSIX::setsid(); sleep 6; exit 0 } $|=1; print "hi\n"; sleep 30`

	// 1. Ported from zz_exec_probe_test.go: Exec.Close MUST return within bounded wait (< 2.5s), NOT 6s!
	// Cancelled only after "hi": a fixed timeout could fire before perl
	// printed it on a slow runner.
	ctx1, cancel1 := context.WithCancel(context.Background())
	defer cancel1()
	st, err := h.Exec(ctx1, runtime.LaunchSpec{Argv: []string{perlPath, "-e", script}})
	if err != nil {
		t.Fatalf("Host.Exec: %v", err)
	}
	line, err := st.ReadLine(context.Background())
	if err != nil || string(line) != "hi" {
		t.Fatalf("ReadLine = (%q, %v), want (\"hi\", nil)", string(line), err)
	}
	cancel1()
	start := time.Now()
	_ = st.Close()
	if elapsed := time.Since(start); elapsed > 2500*time.Millisecond {
		t.Fatalf("review #9 violated: Exec.Close blocked for %v waiting on escaped setsid grandchild", elapsed)
	}

	// 2. RunOnce with canceled ctx MUST also kill process group & return within bounded wait (< 2.5s)!
	ctx2, cancel2 := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel2()
	start2 := time.Now()
	_, _, _, runErr := h.RunOnce(ctx2, runtime.LaunchSpec{Argv: []string{perlPath, "-e", script}})
	elapsed2 := time.Since(start2)
	if runErr == nil {
		t.Fatal("expected context error from RunOnce")
	}
	if elapsed2 > 2500*time.Millisecond {
		t.Fatalf("review #9 violated: RunOnce blocked for %v waiting on escaped setsid grandchild", elapsed2)
	}
}

// --- Review #10c (Low): Shutdown Rejects New Sessions Without WaitGroup Race ---

func TestReview2ShutdownRejectsNewSessionsWithoutWgRace(t *testing.T) {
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

	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = env.HandleRequest(ctx, &pb.Envelope{
				Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{
					EnvId:    "runtime",
					Cwd:      tmp,
					Launcher: "claude",
				}},
			})
		}()
	}
	env.Shutdown(ctx)
	wg.Wait()

	// After Shutdown, StartSession MUST be rejected cleanly with REFUSAL_ENV_OFFLINE
	// BEFORE calling adapter.Open (kills r10c-no-shutdown-check)!
	ad.mu.Lock()
	opensBefore := ad.openCount
	ad.mu.Unlock()
	_, err = env.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{
			EnvId:    "runtime",
			Cwd:      tmp,
			Launcher: "claude",
		}},
	})
	if protocol.CodeOf(err) != protocol.CodeRefused {
		t.Fatalf("review #10c violated: StartSession after Shutdown err = %v (code %v), want CodeRefused", err, protocol.CodeOf(err))
	}
	ad.mu.Lock()
	opensAfter := ad.openCount
	ad.mu.Unlock()
	if opensAfter != opensBefore {
		t.Fatalf("review #10c violated: StartSession after Shutdown still invoked adapter.Open (%d -> %d)", opensBefore, opensAfter)
	}
}

// --- Review #11a (Low): openNewSession Rule 3 Collision Acks & Cleans Aborted Holder ---

func TestReview2OpenRule3CollisionAcksAndCleansAbortedHolder(t *testing.T) {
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

	sameRef := runtime.SessionRef{Agent: runtime.KindClaude, NativeID: "same-native-1"}
	ad.overrideOpenRef = &sameRef

	if _, err := env.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{EnvId: "runtime", Cwd: tmp, Launcher: "claude"}},
	}); err != nil {
		t.Fatalf("first StartSession: %v", err)
	}
	h1 := holders.latest()

	// Second StartSession returns the SAME native ID -> rejected with ErrSessionInUse
	// AND its newly spawned holder MUST be terminated, Acked, and cleaned up!
	var abortedHolder *fakeHolderEntry
	holders.onSpawn = func(entry *fakeHolderEntry) {
		abortedHolder = entry
	}
	_, err = env.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{EnvId: "runtime", Cwd: tmp, Launcher: "claude"}},
	})
	if protocol.CodeOf(err) != protocol.CodeRefused {
		t.Fatalf("expected Rule 3 collision CodeRefused on second StartSession, got %v", err)
	}
	if abortedHolder == nil || abortedHolder.holderID == h1.holderID {
		t.Fatal("expected second holder to be spawned before collision check")
	}
	if term, force := abortedHolder.tr.Terminated(); !term || !force {
		t.Fatalf("review #11a violated: aborted holder not force-terminated (term=%v force=%v)", term, force)
	}
	if abortedHolder.tr.AckedSeq() == 0 {
		t.Fatalf("review #11a violated: aborted colliding holder exit frame was NOT Acked (AckedSeq=0)")
	}
	if !holders.wasCleaned(abortedHolder.holderID) {
		t.Fatalf("review #11a violated: aborted colliding holder was NOT cleaned up")
	}
}

// --- Review #12 (Low): Shutdown Flushes Each Session Once (Not Twice) ---

func TestReview2ShutdownSinglePersistPerSession(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	stateDir := filepath.Join(tmp, "runtime")
	holders := newFakeHolderManager()
	ad := newFakeAdapter(runtime.KindClaude)

	env, err := runtimeenv.New(runtimeenv.Config{
		HomeDir:         tmp,
		StateDir:        stateDir,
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
	up := newRecordingUplink()
	_ = env.Attach(ctx, up, nil)

	rep, err := env.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{EnvId: "runtime", Cwd: tmp, Launcher: "claude"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	sid := rep.GetSessionSummary().GetRef().GetSessionId()
	h := holders.latest()

	pushWire(h.tr, wireMsg{Type: "turn_start", TurnID: "t1", Prompt: "once"})
	up.waitFor(t, "working", func(evs []*pb.Envelope) bool {
		for _, ev := range evs {
			for _, ds := range ev.GetSessionsReport().GetSessions() {
				if ds.SessionId == sid && ds.HostStatus == pb.HostStatus_HOST_STATUS_WORKING {
					return true
				}
			}
		}
		return false
	})
	seqLast := pushWire(h.tr, wireMsg{Type: "text_delta", TurnID: "t1", Delta: "tail"})
	time.Sleep(50 * time.Millisecond)

	// Record modtime/content before Shutdown, then verify Shutdown flushes seqLast cleanly.
	env.Shutdown(ctx)
	rec := readOnlySessionRecord(t, stateDir)
	if rec.State.LastSeq != seqLast {
		t.Fatalf("Shutdown persisted LastSeq=%d, want %d", rec.State.LastSeq, seqLast)
	}
	// Verify no stray temp files remain in sessions dir (only .json and optional .turns.jsonl).
	entries, err := os.ReadDir(filepath.Join(stateDir, "sessions"))
	if err != nil {
		t.Fatal(err)
	}
	jsonCount := 0
	for _, e := range entries {
		name := e.Name()
		if strings.HasSuffix(name, ".tmp") {
			t.Fatalf("stray temp file after Shutdown: %s", name)
		}
		if strings.HasSuffix(name, ".json") {
			jsonCount++
		} else if !strings.HasSuffix(name, ".turns.jsonl") {
			t.Fatalf("unexpected file after Shutdown: %s", name)
		}
	}
	if jsonCount != 1 {
		t.Fatalf("expected 1 session .json file after Shutdown, got %d", jsonCount)
	}
}

// --- Review #2 (High): ProcessHolderManager Resolves Versioned InstalledPath, Never Unversioned PATH ---

func TestReview2ResolveHolderBinaryPriorityAndError(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()

	// Put a decoy unversioned "bonfire-holder" on PATH to prove resolveBinary
	// NEVER falls back to an unversioned PATH binary!
	decoyDir := filepath.Join(tmp, "pathbin")
	if err := os.MkdirAll(decoyDir, 0o755); err != nil {
		t.Fatal(err)
	}
	decoyName := "bonfire-holder"
	if goruntime.GOOS == "windows" {
		decoyName += ".exe"
	}
	if err := os.WriteFile(filepath.Join(decoyDir, decoyName), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", decoyDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	// With no installed versioned binary and nothing beside the test executable,
	// Spawn MUST fail with the concise Chinese error telling the user to run `bonfire update`.
	homeEmpty := filepath.Join(tmp, "home-empty")
	mgrMissing := runtimeenv.NewProcessHolderManager(homeEmpty, "")
	_, err := mgrMissing.Spawn(ctx, "s_missing", runtime.LaunchSpec{
		Argv: helperArgv(t),
		Cwd:  tmp,
	})
	if err == nil {
		t.Fatal("review #2 violated: expected Spawn to fail when versioned holder is missing (must not use unversioned PATH)")
	}
	if !strings.Contains(err.Error(), "缺少 bonfire 的组件") || !strings.Contains(err.Error(), "bonfire update") {
		t.Fatalf("review #2 / R3 #5 violated: missing-holder error should be concise Chinese mentioning bonfire update, got: %v", err)
	}
}

// --- Review #14 (Appended): Never Call Runner.Close/Interrupt Synchronously From Events() Consumer ---

// lockHoldingEventsAdapter reproduces the Claude adapter locking pattern: its
// readLoop holds emitMu while sending into a tiny Events() channel, and Close()
// acquires that same emitMu. Calling Close() synchronously from the Events()
// consumer (or before draining Events()) deadlocks whenever Events() is full.
type lockHoldingEventsAdapter struct {
	*fakeAdapter
	mu             sync.Mutex
	fillOnOpen     bool
	lockHoldingRun *lockHoldingEventsRunner
}

type lockHoldingEventsRunner struct {
	*fakeRunner
	emitMu     sync.Mutex
	smallCh    chan runtime.Event
	closeCalls int
	closedDone chan struct{}
}

func (a *lockHoldingEventsAdapter) Open(ctx context.Context, host runtime.Host, req runtime.OpenReq) (runtime.Runner, error) {
	base, err := a.fakeAdapter.Open(ctx, host, req)
	if err != nil {
		return nil, err
	}
	fr := base.(*fakeRunner)
	a.mu.Lock()
	fill := a.fillOnOpen
	a.mu.Unlock()
	if !fill {
		return fr, nil
	}
	r := &lockHoldingEventsRunner{
		fakeRunner: fr,
		smallCh:    make(chan runtime.Event, 2),
		closedDone: make(chan struct{}),
	}
	// Pre-fill smallCh to capacity and start a goroutine holding emitMu blocked
	// trying to send one more event — simulating a full 256-event buffer!
	r.smallCh <- runtime.SessionMetaEvent{EventMeta: runtime.EventMeta{Seq: 1}, Title: "buf-1"}
	r.smallCh <- runtime.SessionMetaEvent{EventMeta: runtime.EventMeta{Seq: 2}, Title: "buf-2"}
	go func() {
		r.emitMu.Lock()
		r.smallCh <- runtime.SessionMetaEvent{EventMeta: runtime.EventMeta{Seq: 3}, Title: "buf-3-blocked"}
		r.emitMu.Unlock()
	}()
	// Wait briefly until goroutine has acquired emitMu and is blocked on smallCh.
	time.Sleep(30 * time.Millisecond)
	a.mu.Lock()
	a.lockHoldingRun = r
	a.mu.Unlock()
	return r, nil
}

func (r *lockHoldingEventsRunner) Events() <-chan runtime.Event { return r.smallCh }

func (r *lockHoldingEventsRunner) Close(ctx context.Context, force bool) error {
	// Acquire the SAME lock held by the blocked event sender!
	r.emitMu.Lock()
	r.closeCalls++
	r.emitMu.Unlock()
	_ = r.fakeRunner.Close(ctx, force)
	select {
	case <-r.closedDone:
	default:
		close(r.closedDone)
		close(r.smallCh)
	}
	return nil
}

func TestReview2NeverDeadlocksWhenCloseNeedsEventLockAndBufferFull(t *testing.T) {
	ctx := context.Background()

	// Case A: openNewSession Rule 3 collision (abortUnregisteredRunner) with full
	// Events() buffer and Close() needing the event-emitting mutex -> MUST NOT deadlock!
	t.Run("abort_unregistered_runner_full_buffer", func(t *testing.T) {
		tmp := t.TempDir()
		holders := newFakeHolderManager()
		baseAd := newFakeAdapter(runtime.KindClaude)
		sameRef := runtime.SessionRef{Agent: runtime.KindClaude, NativeID: "same-lock-1"}
		baseAd.overrideOpenRef = &sameRef
		ad := &lockHoldingEventsAdapter{fakeAdapter: baseAd}

		env, err := runtimeenv.New(runtimeenv.Config{
			HomeDir:           tmp,
			Holders:           holders,
			Adapters:          []runtime.Adapter{ad},
			CloseGraceTimeout: 2 * time.Second,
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

		ad.mu.Lock()
		ad.fillOnOpen = true
		ad.mu.Unlock()

		done := make(chan error, 1)
		go func() {
			_, rerr := env.HandleRequest(ctx, &pb.Envelope{
				Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{EnvId: "runtime", Cwd: tmp, Launcher: "claude"}},
			})
			done <- rerr
		}()
		select {
		case err := <-done:
			if protocol.CodeOf(err) != protocol.CodeRefused {
				t.Fatalf("expected Rule 3 CodeRefused, got %v", err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("review #14 violated: abortUnregisteredRunner deadlocked calling Close() before draining full Events()")
		}
		ad.mu.Lock()
		lr := ad.lockHoldingRun
		ad.mu.Unlock()
		if lr == nil {
			t.Fatal("expected lock-holding runner to be created")
		}
		lr.emitMu.Lock()
		calls := lr.closeCalls
		lr.emitMu.Unlock()
		if calls == 0 {
			t.Fatal("expected Close() to complete on lock-holding runner")
		}
	})

	// Case B: handleSessionBound Rule 3 collision inside consumeEvents while the
	// adapter holds emitMu blocked sending into a full Events() buffer -> MUST NOT deadlock!
	t.Run("handle_session_bound_collision_full_buffer", func(t *testing.T) {
		tmp := t.TempDir()
		holders := newFakeHolderManager()
		baseAd := newFakeAdapter(runtime.KindClaude)
		ad := &lockHoldingEventsAdapter{fakeAdapter: baseAd}

		env, err := runtimeenv.New(runtimeenv.Config{
			HomeDir:           tmp,
			Holders:           holders,
			Adapters:          []runtime.Adapter{ad},
			CloseGraceTimeout: 2 * time.Second,
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := env.Start(ctx); err != nil {
			t.Fatal(err)
		}
		defer env.Shutdown(ctx)

		// Open owner session claude:sess-1.
		if _, err := env.HandleRequest(ctx, &pb.Envelope{
			Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{EnvId: "runtime", Cwd: tmp, Launcher: "claude"}},
		}); err != nil {
			t.Fatal(err)
		}

		// Open second session with lock-holding runner whose buffer fills immediately
		// right behind a colliding SessionBoundEvent targeting claude:sess-1!
		ad.mu.Lock()
		ad.fillOnOpen = true
		ad.mu.Unlock()
		if _, err := env.HandleRequest(ctx, &pb.Envelope{
			Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{EnvId: "runtime", Cwd: tmp, Launcher: "claude"}},
		}); err != nil {
			t.Fatal(err)
		}
		ad.mu.Lock()
		lr := ad.lockHoldingRun
		ad.mu.Unlock()

		// Hold emitMu while stuffing a colliding SessionBoundEvent + overflow events into smallCh.
		go func() {
			lr.emitMu.Lock()
			defer lr.emitMu.Unlock()
			lr.smallCh <- runtime.SessionBoundEvent{
				EventMeta: runtime.EventMeta{Seq: 10},
				Ref:       runtime.SessionRef{Agent: runtime.KindClaude, NativeID: "sess-1"},
			}
			for i := 11; i <= 15; i++ {
				select {
				case lr.smallCh <- runtime.SessionMetaEvent{EventMeta: runtime.EventMeta{Seq: uint64(i)}, Title: "flood"}:
				case <-lr.closedDone:
					return
				}
			}
		}()

		select {
		case <-lr.closedDone:
		case <-time.After(3 * time.Second):
			t.Fatal("review #14 violated: handleSessionBound deadlocked calling Close() on Events() consumer goroutine")
		}
	})
}

// --- Review #2 + #15 (End-to-End): Installed Versioned Holder & >8 MiB Write Rejection Verbatim ---

func TestReview2InstalledHolderAndWriteRejectionPropagatesVerbatim(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()

	// Use short /tmp home dir on Unix to stay under macOS 104-byte sun_path limit.
	baseTmp := ""
	if goruntime.GOOS != "windows" {
		baseTmp = "/tmp"
	}
	homeDir, err := os.MkdirTemp(baseTmp, "bfh2")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(homeDir) })

	// Build real cmd/bonfire-holder directly into holderbin.InstalledPath(homeDir, Version, GOOS)
	// so ProcessHolderManager(homeDir, "") resolves it via InstalledPath (verifies Review #2 too!).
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
		t.Fatalf("build versioned bonfire-holder at %s: %v\n%s", installedBin, err, string(out))
	}

	// Empty holderBinary override forces ProcessHolderManager.resolveBinary() to find
	// holderbin.InstalledPath(homeDir, protocol.Version, GOOS)!
	mgr := runtimeenv.NewProcessHolderManager(homeDir, "")
	host := runtimeenv.NewDaemonHost(runtimeenv.HostOptions{
		EnvID:   "runtime",
		HomeDir: homeDir,
		Holders: mgr,
	})

	spawnRes, err := host.Spawn(ctx, "s_write_rej", runtime.LaunchSpec{
		Argv: helperArgv(t),
		Cwd:  tmp,
		Env: map[string]string{
			"PATH":                     os.Getenv("PATH"),
			"BONFIRE_TEST_HELPER_MODE": "holder-agent",
		},
	})
	if err != nil {
		t.Fatalf("Spawn via InstalledPath(%s) failed: %v", installedBin, err)
	}
	// Capture real holder metadata so Cleanup can stop it cleanly and verify zero leak (#14).
	var spawnedMeta discovery.Metadata
	if hs, serr := mgr.Scan(ctx); serr == nil && len(hs) == 1 {
		spawnedMeta, _ = discovery.Load(discovery.Path(hs[0].SessionDir))
	}
	t.Cleanup(func() {
		_ = spawnRes.Transport.Detach()
		if err := mgr.StopHolder(context.Background(), spawnRes.HolderID, true); err != nil {
			t.Errorf("StopHolder cleanup failed: %v", err)
		}
		if spawnedMeta.PID > 0 && discovery.ProcessMatches(spawnedMeta) {
			t.Errorf("R3 #14 violated: bonfire-holder pid %d leaked after test", spawnedMeta.PID)
		}
		if rem, serr := mgr.Scan(context.Background()); serr == nil && len(rem) > 0 {
			t.Errorf("R3 #14 violated: surviving holders left after cleanup: %+v", rem)
		}
	})

	// Write a payload exceeding holder's 8 MiB input queue limit through durableTransport ->
	// holderClientTransport -> holderclient.Client.Write: MUST synchronously return
	// *holderclient.WriteError{Kind: input_queue_overflow} verbatim (NEVER nil / swallowed)!
	oversized := append(bytes.Repeat([]byte("A"), (8<<20)+1024), '\n')
	writeErr := spawnRes.Transport.Write(ctx, oversized)
	if writeErr == nil {
		t.Fatal("review #15 violated: >8 MiB Write returned nil instead of holder input_queue_overflow error")
	}
	var holderErr *holderclient.WriteError
	if !errors.As(writeErr, &holderErr) {
		t.Fatalf("review #15 violated: expected *holderclient.WriteError verbatim, got %T (%v)", writeErr, writeErr)
	}
	if holderErr.Kind != holderproto.ErrorInputQueueOverflow {
		t.Fatalf("review #15 violated: WriteError.Kind = %q, want %q (msg=%q)",
			holderErr.Kind, holderproto.ErrorInputQueueOverflow, holderErr.Message)
	}
}

// --- Review #16 & Holder3: Pre-Send Size Guard, Non-Fatal Overflow, & ErrAnswerBehindOutput ---

func TestReview2OversizedSendGuardAndOverflowHolderRecovery(t *testing.T) {
	ctx := context.Background()

	// Path A: Pre-send size estimation rejects oversized text or attachments BEFORE
	// writing to holder, keeping the live holder healthy for subsequent messages.
	t.Run("pre_send_size_guard_keeps_holder_healthy", func(t *testing.T) {
		tmp := t.TempDir()
		holders := newFakeHolderManager()
		ad := newFakeAdapter(runtime.KindClaude)

		env, err := runtimeenv.New(runtimeenv.Config{
			HomeDir:  tmp,
			Holders:  holders,
			Adapters: []runtime.Adapter{ad},
			// Default MaxSendBytes is 6 MiB.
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
		ref := rep.GetSessionSummary().GetRef()
		h1 := holders.latest()

		// 1. Oversized text (> 6 MiB) rejected pre-send without touching adapter/holder.
		_, err = env.HandleRequest(ctx, &pb.Envelope{
			Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{
				Session: ref,
				Text:    strings.Repeat("x", (6<<20)+1024),
			}},
		})
		if protocol.CodeOf(err) != protocol.CodeInvalid || !strings.Contains(err.Error(), "太长") || strings.Contains(err.Error(), "图片") || strings.Contains(err.Error(), "bytes") {
			t.Fatalf("review #16 / R4 violated: expected concise pure-text Chinese CodeInvalid without images or byte counts for >6 MiB text, got %v", err)
		}

		// 2. Oversized image attachments (5 MiB raw -> ~6.67 MiB base64 > 6 MiB) also rejected pre-send.
		_, err = env.HandleRequest(ctx, &pb.Envelope{
			Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{
				Session: ref,
				Text:    "check this image",
				Attachments: []*pb.Attachment{{
					BlobId: "blob-big",
					Name:   "huge.png",
					Mime:   "image/png",
					Size:   5 << 20, // base64 expands to ~6.67 MiB > 6 MiB limit
				}},
			}},
		})
		if protocol.CodeOf(err) != protocol.CodeInvalid || !strings.Contains(err.Error(), "太大") || strings.Contains(err.Error(), "bytes") {
			t.Fatalf("review #16 / R3 #5 violated: expected concise Chinese CodeInvalid without byte counts for oversized image, got %v", err)
		}

		// Adapter MUST NOT have been called for either rejected message.
		ad.mu.Lock()
		sendsBefore := ad.sendCount
		ad.mu.Unlock()
		if sendsBefore != 0 {
			t.Fatalf("review #16 violated: pre-send guard let %d oversized sends reach adapter", sendsBefore)
		}

		// Normal follow-up message works immediately on the SAME live holder!
		if _, err := env.HandleRequest(ctx, &pb.Envelope{
			Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{
				Session: ref,
				Text:    "normal message works",
			}},
		}); err != nil {
			t.Fatalf("follow-up normal SendMessage failed: %v", err)
		}
		if holders.latest().holderID != h1.holderID {
			t.Fatalf("expected same healthy holder %s after pre-send rejection, got %s", h1.holderID, holders.latest().holderID)
		}
	})

	// Path B (holder3): When a real bonfire-holder rejects an oversized Write
	// with input_queue_overflow, it rejects ONLY that Write and leaves the queue
	// healthy. RuntimeEnv MUST NOT retire/replace the holder; it reports that
	// this message was not sent (and does not cache client_msg_id), and the next
	// message round-trips cleanly through the EXACT SAME real bonfire-holder.
	t.Run("real_holder_input_queue_overflow_keeps_same_holder_usable", func(t *testing.T) {
		tmp := t.TempDir()
		stateDir := filepath.Join(tmp, "runtime")

		baseTmp := ""
		if goruntime.GOOS != "windows" {
			baseTmp = "/tmp"
		}
		homeDir, err := os.MkdirTemp(baseTmp, "bf16")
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
				"BONFIRE_TEST_HELPER_MODE": "holder-wire-crash",
			},
		}
		ad := newFakeAdapter(runtime.KindClaude)
		env, err := runtimeenv.New(runtimeenv.Config{
			HomeDir:      homeDir,
			StateDir:     stateDir,
			Holders:      realMgr,
			Adapters:     []runtime.Adapter{ad},
			Launchers:    []runtime.LauncherConfig{launcher},
			MaxSendBytes: 16 << 20, // raise pre-send cap above holder's 8 MiB to reach real holder overflow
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
			t.Fatalf("StartSession: %v", err)
		}
		sid := rep.GetSessionSummary().GetRef().GetSessionId()
		ref := &pb.SessionRef{EnvId: "runtime", SessionId: sid}

		ad.mu.Lock()
		firstHolderID := ad.activeRunner.HolderID()
		firstOpenCount := ad.openCount
		ad.mu.Unlock()
		if firstHolderID == "" {
			t.Fatal("missing initial real holder ID")
		}
		var firstMeta discovery.Metadata
		if hs, serr := realMgr.Scan(ctx); serr == nil {
			for _, h := range hs {
				if h.HolderID == firstHolderID {
					firstMeta, _ = discovery.Load(discovery.Path(h.SessionDir))
				}
			}
		}
		t.Cleanup(func() {
			if rem, serr := realMgr.Scan(context.Background()); serr == nil {
				for _, h := range rem {
					_ = realMgr.StopHolder(context.Background(), h.HolderID, true)
				}
			}
			if firstMeta.PID > 0 && discovery.ProcessMatches(firstMeta) {
				t.Errorf("R3 #14 violated: bonfire-holder pid %d leaked after real_holder overflow test", firstMeta.PID)
			}
		})

		// Send >8 MiB payload so real bonfire-holder rejects with input_queue_overflow!
		_, err = env.HandleRequest(ctx, &pb.Envelope{
			Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{
				Session:     ref,
				ClientMsgId: "oversized-1",
				Text:        strings.Repeat("B", (8<<20)+1024),
			}},
		})
		var pe *protocol.Error
		if !errors.As(err, &pe) || pe.Code() != protocol.CodeInvalid || !strings.Contains(pe.Msg.GetMessage(), "没发出去") {
			t.Fatalf("holder3 overflow violated: expected Chinese CodeInvalid '没发出去', got %v", err)
		}
		if pe.Msg.GetInFlight() || pe.Msg.GetRefusal().GetDelivery() == pb.Delivery_DELIVERY_UNKNOWN {
			t.Fatalf("holder3 overflow must report definite non-delivery, got in_flight=%v refusal=%+v",
				pe.Msg.GetInFlight(), pe.Msg.GetRefusal())
		}

		// The EXACT SAME real bonfire-holder MUST remain alive (NOT retired or cleaned up)!
		surviving, err := realMgr.Scan(ctx)
		if err != nil {
			t.Fatal(err)
		}
		foundFirst := false
		for _, h := range surviving {
			if h.HolderID == firstHolderID && h.Alive {
				foundFirst = true
			}
		}
		if !foundFirst {
			t.Fatalf("holder3 overflow violated: holder %s should remain alive, got scan=%+v", firstHolderID, surviving)
		}

		// Follow-up normal message (even reusing ClientMsgId after trimming) MUST
		// succeed immediately and round-trip through the EXACT SAME real bonfire-holder!
		sendRep, err := env.HandleRequest(ctx, &pb.Envelope{
			Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{
				Session:     ref,
				ClientMsgId: "oversized-1",
				Text:        "START_TURN",
			}},
		})
		if err != nil {
			t.Fatalf("holder3 overflow violated: follow-up SendMessage failed on same holder: %v", err)
		}
		if sendRep.GetSendResult().GetDelivery() != pb.Delivery_DELIVERY_YES {
			t.Fatalf("follow-up delivery = %v, want DELIVERY_YES", sendRep.GetSendResult().GetDelivery())
		}

		// Verify the child process inside the SAME holder received "START_TURN" and
		// emitted its turn back through the SAME holder!
		up.waitFor(t, "turn from same holder after overflow", func(evs []*pb.Envelope) bool {
			for _, ev := range evs {
				if ir := ev.GetItemsReport(); ir != nil && ir.SessionId == sid {
					for _, it := range ir.Items {
						if it.Kind == pb.ItemKind_ITEM_KIND_TEXT && it.Role == pb.Role_ROLE_USER && it.Text == "run task" {
							return true
						}
					}
				}
			}
			return false
		})

		ad.mu.Lock()
		secondHolderID := ad.activeRunner.HolderID()
		secondOpenCount := ad.openCount
		ad.mu.Unlock()
		if secondHolderID != firstHolderID {
			t.Fatalf("holder3 overflow violated: expected SAME holder %s, got %s", firstHolderID, secondHolderID)
		}
		if secondOpenCount != firstOpenCount {
			t.Fatalf("holder3 overflow violated: unexpected session reopen (%d -> %d)", firstOpenCount, secondOpenCount)
		}
		for _, ev := range up.snapshot() {
			for _, ds := range ev.GetSessionsReport().GetSessions() {
				if ds.SessionId == sid && ds.Sleeping {
					t.Fatalf("holder3 overflow violated: session transitioned to sleeping")
				}
			}
		}

		// Cleanly end the live session and wait for the real bonfire-holder to
		// receive final Ack and exit BEFORE env.Shutdown detaches (#14).
		if _, err := env.HandleRequest(ctx, &pb.Envelope{
			Body: &pb.Envelope_EndSession{EndSession: &pb.EndSession{Session: ref, Force: true}},
		}); err != nil {
			t.Fatalf("EndSession: %v", err)
		}
		exitDeadline := time.After(5 * time.Second)
		for {
			rem, serr := realMgr.Scan(ctx)
			if serr == nil && len(rem) == 0 && (firstMeta.PID == 0 || !discovery.ProcessMatches(firstMeta)) {
				break
			}
			select {
			case <-exitDeadline:
				t.Fatalf("R3 #14 violated: real bonfire-holder did not exit after EndSession (rem=%+v pidAlive=%v)",
					rem, firstMeta.PID > 0 && discovery.ProcessMatches(firstMeta))
			case <-time.After(50 * time.Millisecond):
			}
		}
	})

	// Path C (holder3): When Write returns holderclient.ErrAnswerBehindOutput
	// (outcome unknown after 64 MiB of unread frames), RuntimeEnv tells the user
	// the message may not have been sent (DELIVERY_UNKNOWN + InFlight), does NOT
	// auto-retry, does NOT retire the holder, and caches under client_msg_id so
	// a resend with the same ID does not duplicate the prompt.
	t.Run("answer_behind_output_reports_uncertain_without_auto_retry", func(t *testing.T) {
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

		rep, err := env.HandleRequest(ctx, &pb.Envelope{
			Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{EnvId: "runtime", Cwd: tmp, Launcher: "claude"}},
		})
		if err != nil {
			t.Fatal(err)
		}
		ref := rep.GetSessionSummary().GetRef()
		h1 := holders.latest()

		ad.mu.Lock()
		ad.sendErr = fmt.Errorf("adapter write: %w", holderclient.ErrAnswerBehindOutput)
		ad.mu.Unlock()

		// 1. SendMessage gets ErrAnswerBehindOutput -> DELIVERY_UNKNOWN + InFlight,
		//    clear "may not have been sent" text, zero auto-retry, holder untouched.
		_, err = env.HandleRequest(ctx, &pb.Envelope{
			Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{
				Session:     ref,
				ClientMsgId: "uncertain-1",
				Text:        "did this land?",
				Delivery:    string(runtime.WhenSteer),
			}},
		})
		var pe *protocol.Error
		if !errors.As(err, &pe) {
			t.Fatalf("expected *protocol.Error on ErrAnswerBehindOutput, got %T (%v)", err, err)
		}
		if pe.Code() != protocol.CodeRefused {
			t.Fatalf("code = %q, want %q (err=%v)", pe.Code(), protocol.CodeRefused, err)
		}
		if !pe.Msg.GetInFlight() {
			t.Fatalf("expected InFlight=true on ErrAnswerBehindOutput, got false")
		}
		if pe.Msg.GetRefusal().GetDelivery() != pb.Delivery_DELIVERY_UNKNOWN {
			t.Fatalf("refusal delivery = %v, want DELIVERY_UNKNOWN", pe.Msg.GetRefusal().GetDelivery())
		}
		if !strings.Contains(pe.Msg.GetMessage(), "可能没发出去") {
			t.Fatalf("message = %q, expected concise Chinese '可能没发出去'", pe.Msg.GetMessage())
		}

		ad.mu.Lock()
		attemptsAfterFirst := ad.sendAttempts
		opensAfterFirst := ad.openCount
		ad.mu.Unlock()
		if attemptsAfterFirst != 1 {
			t.Fatalf("holder3 violated: expected exactly 1 Send attempt (no auto-retry), got %d", attemptsAfterFirst)
		}
		if opensAfterFirst != 1 || holders.latest().holderID != h1.holderID || holders.wasCleaned(h1.holderID) {
			t.Fatalf("holder3 violated: holder was unexpectedly retired/replaced (opens=%d latest=%s cleaned=%v)",
				opensAfterFirst, holders.latest().holderID, holders.wasCleaned(h1.holderID))
		}
		if term, _ := h1.tr.Terminated(); term {
			t.Fatalf("holder3 violated: holder was unexpectedly terminated on ErrAnswerBehindOutput")
		}

		// 2. Retrying with the SAME client_msg_id (even after sendErr clears) MUST
		//    return the cached uncertain-delivery error WITHOUT re-invoking runner.Send!
		ad.mu.Lock()
		ad.sendErr = nil
		ad.mu.Unlock()

		_, retryErr := env.HandleRequest(ctx, &pb.Envelope{
			Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{
				Session:     ref,
				ClientMsgId: "uncertain-1",
				Text:        "did this land?",
			}},
		})
		var retryPE *protocol.Error
		if !errors.As(retryErr, &retryPE) || !retryPE.Msg.GetInFlight() ||
			retryPE.Msg.GetRefusal().GetDelivery() != pb.Delivery_DELIVERY_UNKNOWN {
			t.Fatalf("same client_msg_id retry should return cached DELIVERY_UNKNOWN error, got %v", retryErr)
		}
		ad.mu.Lock()
		attemptsAfterRetry := ad.sendAttempts
		ad.mu.Unlock()
		if attemptsAfterRetry != 1 {
			t.Fatalf("holder3 violated: same client_msg_id retry re-sent to adapter (%d attempts, want 1)", attemptsAfterRetry)
		}

		// 3. A brand-new message with a new client_msg_id succeeds on the SAME holder!
		res, err := env.HandleRequest(ctx, &pb.Envelope{
			Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{
				Session:     ref,
				ClientMsgId: "fresh-2",
				Text:        "next message works",
			}},
		})
		if err != nil {
			t.Fatalf("new message after ErrAnswerBehindOutput failed: %v", err)
		}
		if res.GetSendResult().GetDelivery() != pb.Delivery_DELIVERY_YES {
			t.Fatalf("delivery = %v, want DELIVERY_YES", res.GetSendResult().GetDelivery())
		}
		ad.mu.Lock()
		attemptsAfterNew := ad.sendAttempts
		ad.mu.Unlock()
		if attemptsAfterNew != 2 {
			t.Fatalf("sendAttempts = %d, want 2", attemptsAfterNew)
		}
		if holders.latest().holderID != h1.holderID {
			t.Fatalf("expected same holder %s, got %s", h1.holderID, holders.latest().holderID)
		}
	})
}
