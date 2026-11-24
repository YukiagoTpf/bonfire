package runtimetest

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// Scenario pairs a ReplayTransport with optional launch overrides and driver logic.
type Scenario struct {
	Transport *ReplayTransport
	HolderID  string
	OpenReq   *runtime.OpenReq
	// Drive optionally pushes frames or reacts asynchronously after Open returns.
	Drive func(ctx context.Context, tr *ReplayTransport)
}

// InteractionScenario defines one interaction lifecycle test case for a specific InteractionKind.
type InteractionScenario struct {
	Name        string
	Kind        runtime.InteractionKind
	Build       func(t *testing.T, holderID string) Scenario
	Resolution  func(opened runtime.InteractionOpenedEvent) runtime.Resolution
	VerifyWrite func(t *testing.T, writes []string, opened runtime.InteractionOpenedEvent)
}

// UnknownNoiseScenario drives Contract Test #8 (unknown frame passthrough + known-noise table).
type UnknownNoiseScenario struct {
	Scenario
	InjectUnknown func(tr *ReplayTransport)
	// UnknownRawType optionally asserts the exact RawEvent.RawType produced for InjectUnknown.
	UnknownRawType string
	InjectNoise    func(tr *ReplayTransport)
	// NoiseRawTypes lists the RawType(s) for InjectNoise that MUST NOT surface with Visible=true.
	// Required whenever InjectNoise is set.
	NoiseRawTypes  []string
	InjectFollowUp func(tr *ReplayTransport)
}

// AttachScenario drives Contract Test #10 (daemon restart Detach + Attach).
type AttachScenario struct {
	Scenario
	// TriggerStart optionally sends an initial turn (defaults to Send("before restart")).
	TriggerStart func(ctx context.Context, r runtime.Runner) error
	// ReadyToDetach reports when enough first-half events have arrived to detach.
	ReadyToDetach func(ev runtime.Event) bool
	// PushSecondHalf injects remaining frames after Attach succeeds.
	PushSecondHalf func(tr *ReplayTransport)
}

// IdleWatchdogScenario drives Contract Test #11 (CanIdleRelease gate + optional watchdog).
type IdleWatchdogScenario struct {
	Scenario
	// TriggerBusy puts the runner into a non-releasable state (active turn, open card, or bg task).
	TriggerBusy func(ctx context.Context, r runtime.Runner, tr *ReplayTransport) error
	// WaitBusy reports when the runner has entered the non-releasable state.
	WaitBusy func(ev runtime.Event) bool
	// FinishBusy transitions the runner back to an idle, releasable state.
	FinishBusy func(ctx context.Context, r runtime.Runner, tr *ReplayTransport) error
	// WaitIdle reports when the runner has returned to idle.
	WaitIdle func(ev runtime.Event) bool
	// Watchdog optionally exercises Caps.WatchdogTimeout > 0 on a silent turn.
	Watchdog func(t *testing.T) Scenario
}

// SuiteConfig configures the 13-item runtime contract suite for one Adapter.
type SuiteConfig struct {
	NewAdapter  func(t *testing.T) runtime.Adapter
	Launcher    runtime.LauncherConfig
	OpenReq     func(t *testing.T) runtime.OpenReq
	PrepareHost func(t *testing.T, host *FakeHost)

	// 1. Handshake & basic turn
	BasicTurn     func(t *testing.T) Scenario
	HandshakeFail func(t *testing.T) Scenario // optional

	// 2. Agent-initiated turn
	AgentInitiatedTurn func(t *testing.T) Scenario

	// 3. Tool calls & diff
	ToolCall        func(t *testing.T) Scenario
	CheckToolEvents func(t *testing.T, evs []runtime.Event) // optional

	// 4. Interactions & HolderID collision guard
	Interactions []InteractionScenario

	// 5. Interrupt & early-stop race
	Interrupt func(t *testing.T) Scenario
	EarlyStop func(t *testing.T) Scenario // optional

	// 6. Busy delivery & queue
	BusyDelivery func(t *testing.T) Scenario

	// 7. Honest Caps guard (opens an idle runner for negative checks)
	IdleForCapsGuard func(t *testing.T) Scenario

	// 8. Unknown frames & noise table
	UnknownAndNoise func(t *testing.T) UnknownNoiseScenario

	// 9. Terminal settlement & turn-independent interactions
	CrashSettlement            func(t *testing.T) Scenario
	TurnIndependentInteraction func(t *testing.T) Scenario // required when Caps.CustomDialog

	// 10. Daemon restart Attach
	DaemonRestartAttach func(t *testing.T) AttachScenario

	// 11. Idle release gate & watchdog
	IdleAndWatchdog func(t *testing.T) IdleWatchdogScenario

	// 13. Sanitized fixtures directory (optional when an adapter has no fixture dir yet)
	FixturesDir string

	// Timeout overrides the per-subtest deadline (default 5s).
	Timeout time.Duration
}

func (c *SuiteConfig) timeout() time.Duration {
	if c.Timeout > 0 {
		return c.Timeout
	}
	return 5 * time.Second
}

func (c *SuiteConfig) defaultOpenReq(t *testing.T, ad runtime.Adapter) runtime.OpenReq {
	if c.OpenReq != nil {
		return c.OpenReq(t)
	}
	l := c.Launcher
	if l.Agent == "" {
		l.Agent = ad.Kind()
	}
	if l.Name == "" {
		l.Name = string(ad.Kind())
	}
	if len(l.Command) == 0 {
		l.Command = []string{string(ad.Kind())}
	}
	return runtime.OpenReq{
		SessionKey: "test-session",
		Cwd:        "/home/me/project",
		Launcher:   l,
	}
}

func (c *SuiteConfig) openScenario(t *testing.T, ctx context.Context, sc Scenario) (runtime.Adapter, *FakeHost, *ReplayTransport, runtime.Runner) {
	t.Helper()
	ad := c.NewAdapter(t)
	host := NewFakeHost(t)
	if c.PrepareHost != nil {
		c.PrepareHost(t, host)
	}
	tr := sc.Transport
	if tr == nil {
		tr = NewManualTransport()
	}
	host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{
			Transport: tr,
			HolderID:  sc.HolderID,
		}, nil
	}
	req := c.defaultOpenReq(t, ad)
	if sc.OpenReq != nil {
		req = *sc.OpenReq
	}
	r, err := ad.Open(ctx, host, req)
	if err != nil {
		t.Fatalf("Adapter.Open failed: %v", err)
	}
	t.Cleanup(func() {
		_ = tr.Detach()
		if errs := tr.StrictErrors(); len(errs) > 0 {
			for _, e := range errs {
				t.Errorf("strict replay violation: %v", e)
			}
		}
	})
	if sc.Drive != nil {
		go sc.Drive(ctx, tr)
	}
	return ad, host, tr, r
}

// CollectUntil drains events from ch until pred(ev) returns true (inclusive) or ctx expires.
func CollectUntil(t *testing.T, ctx context.Context, ch <-chan runtime.Event, pred func(runtime.Event) bool) []runtime.Event {
	t.Helper()
	var out []runtime.Event
	for {
		select {
		case <-ctx.Done():
			t.Fatalf("timed out waiting for event (collected %d events: %v)", len(out), eventTypes(out))
		case ev, ok := <-ch:
			if !ok {
				t.Fatalf("events channel closed before condition matched (collected %d events: %v)", len(out), eventTypes(out))
			}
			out = append(out, ev)
			if pred(ev) {
				return out
			}
		}
	}
}

// DrainAll drains all remaining events until ch closes or ctx expires.
func DrainAll(t *testing.T, ctx context.Context, ch <-chan runtime.Event) []runtime.Event {
	t.Helper()
	var out []runtime.Event
	for {
		select {
		case <-ctx.Done():
			t.Fatalf("timed out draining events channel (collected %d events: %v)", len(out), eventTypes(out))
		case ev, ok := <-ch:
			if !ok {
				return out
			}
			out = append(out, ev)
		}
	}
}

func eventTypes(evs []runtime.Event) []string {
	out := make([]string, len(evs))
	for i, e := range evs {
		out[i] = fmt.Sprintf("%T(seq=%d)", e, e.Meta().Seq)
	}
	return out
}

func assertMonotonicSeq(t *testing.T, evs []runtime.Event, startAfter uint64) uint64 {
	t.Helper()
	prev := startAfter
	for _, ev := range evs {
		seq := ev.Meta().Seq
		if seq <= prev {
			t.Fatalf("non-monotonic EventMeta.Seq: got %d after %d on %T", seq, prev, ev)
		}
		prev = seq
	}
	return prev
}

// RunContractSuite executes all 13 runtime contract v2 compliance subtests against an Adapter.
func RunContractSuite(t *testing.T, cfg SuiteConfig) {
	if cfg.NewAdapter == nil {
		t.Fatal("SuiteConfig.NewAdapter is required")
	}

	t.Run("01_HandshakeAndBasicTurn", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), cfg.timeout())
		defer cancel()

		if cfg.HandshakeFail != nil {
			ad := cfg.NewAdapter(t)
			host := NewFakeHost(t)
			if cfg.PrepareHost != nil {
				cfg.PrepareHost(t, host)
			}
			sc := cfg.HandshakeFail(t)
			host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
				return runtime.SpawnResult{Transport: sc.Transport, HolderID: sc.HolderID}, nil
			}
			req := cfg.defaultOpenReq(t, ad)
			if sc.OpenReq != nil {
				req = *sc.OpenReq
			}
			if _, err := ad.Open(ctx, host, req); err == nil {
				t.Fatalf("HandshakeFail scenario: expected Open error, got nil")
			}
		}

		if cfg.BasicTurn == nil {
			t.Fatal("SuiteConfig.BasicTurn is required")
		}
		_, _, _, r := cfg.openScenario(t, ctx, cfg.BasicTurn(t))
		res, err := r.Send(ctx, runtime.TurnInput{Text: "hello", When: runtime.WhenNowIfIdle, ClientMsgID: "msg-1"})
		if err != nil {
			t.Fatalf("Send(WhenNowIfIdle): %v", err)
		}
		if res == nil {
			t.Fatalf("Send returned nil SendResult")
		}
		switch res.Disposition {
		case runtime.DispositionStarted, runtime.DispositionQueued, runtime.DispositionUndecided:
		default:
			t.Fatalf("unexpected Send disposition: %q", res.Disposition)
		}

		evs := CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
			_, ok := ev.(runtime.TurnEndedEvent)
			return ok
		})
		assertMonotonicSeq(t, evs, 0)

		var sawStart, sawMsg, sawEnd bool
		for _, ev := range evs {
			switch e := ev.(type) {
			case runtime.TurnStartedEvent:
				if e.AgentInitiated {
					t.Errorf("user Send produced TurnStartedEvent with AgentInitiated=true")
				}
				sawStart = true
			case runtime.MessageEvent:
				if e.Role == runtime.RoleAssistant && e.Text != "" {
					if !sawStart {
						t.Errorf("assistant MessageEvent arrived before TurnStartedEvent")
					}
					sawMsg = true
				}
			case runtime.TurnEndedEvent:
				if e.Status != runtime.TurnCompleted {
					t.Errorf("TurnEndedEvent.Status = %q, want %q", e.Status, runtime.TurnCompleted)
				}
				sawEnd = true
			}
		}
		if !sawStart || !sawMsg || !sawEnd {
			t.Fatalf("basic turn missing expected events (start=%v msg=%v end=%v): %v", sawStart, sawMsg, sawEnd, eventTypes(evs))
		}
	})

	t.Run("02_AgentInitiatedTurn", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), cfg.timeout())
		defer cancel()
		ad := cfg.NewAdapter(t)
		caps := ad.Caps()
		if cfg.AgentInitiatedTurn == nil {
			if !caps.QueueAfterTurn && !caps.BackgroundTasks && !caps.ScheduledWake {
				t.Skip("adapter declares no agent-initiated turn triggers")
			}
			t.Fatal("SuiteConfig.AgentInitiatedTurn is required for adapters supporting queued/background/scheduled turns")
		}
		_, _, _, r := cfg.openScenario(t, ctx, cfg.AgentInitiatedTurn(t))
		evs := CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
			_, ok := ev.(runtime.TurnEndedEvent)
			return ok
		})
		assertMonotonicSeq(t, evs, 0)
		var sawAutoStart bool
		for _, ev := range evs {
			if ts, ok := ev.(runtime.TurnStartedEvent); ok && ts.AgentInitiated {
				if ts.Trigger == "" || ts.Trigger == runtime.TriggerUser {
					t.Errorf("agent-initiated turn has invalid Trigger %q", ts.Trigger)
				}
				sawAutoStart = true
			}
		}
		if !sawAutoStart {
			t.Fatalf("expected TurnStartedEvent{AgentInitiated: true}, got %v", eventTypes(evs))
		}
	})

	t.Run("03_ToolCallsAndDiff", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), cfg.timeout())
		defer cancel()
		if cfg.ToolCall == nil {
			t.Fatal("SuiteConfig.ToolCall is required")
		}
		_, _, _, r := cfg.openScenario(t, ctx, cfg.ToolCall(t))
		if _, err := r.Send(ctx, runtime.TurnInput{Text: "run tool", When: runtime.WhenNowIfIdle}); err != nil {
			t.Fatalf("Send: %v", err)
		}
		evs := CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
			_, ok := ev.(runtime.TurnEndedEvent)
			return ok
		})
		assertMonotonicSeq(t, evs, 0)

		started := map[string]bool{}
		completed := map[string]bool{}
		for _, ev := range evs {
			switch e := ev.(type) {
			case runtime.ToolStartedEvent:
				if e.ToolUseID == "" {
					t.Errorf("ToolStartedEvent missing ToolUseID")
				}
				started[e.ToolUseID] = true
			case runtime.ToolCompletedEvent:
				if !started[e.ToolUseID] {
					t.Errorf("ToolCompletedEvent(%q) without prior ToolStartedEvent", e.ToolUseID)
				}
				completed[e.ToolUseID] = true
			}
		}
		if len(started) == 0 {
			t.Fatalf("no ToolStartedEvent observed in ToolCall scenario")
		}
		for id := range started {
			if !completed[id] {
				t.Errorf("ToolStartedEvent(%q) never completed before TurnEndedEvent", id)
			}
		}
		if cfg.CheckToolEvents != nil {
			cfg.CheckToolEvents(t, evs)
		}
	})

	t.Run("04_InteractionsAndCollisionGuard", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), cfg.timeout())
		defer cancel()
		ad := cfg.NewAdapter(t)
		caps := ad.Caps()

		covered := map[runtime.InteractionKind]bool{}
		for _, isc := range cfg.Interactions {
			covered[isc.Kind] = true
			t.Run(string(isc.Kind)+"/"+isc.Name, func(t *testing.T) {
				_, _, tr1, r1 := cfg.openScenario(t, ctx, isc.Build(t, "holder-alpha"))
				evs1 := CollectUntil(t, ctx, r1.Events(), func(ev runtime.Event) bool {
					_, ok := ev.(runtime.InteractionOpenedEvent)
					return ok
				})
				opened1 := evs1[len(evs1)-1].(runtime.InteractionOpenedEvent)
				if opened1.ID == "" {
					t.Fatalf("InteractionOpenedEvent missing ID")
				}
				if opened1.Kind != isc.Kind {
					t.Fatalf("InteractionOpenedEvent.Kind = %q, want %q", opened1.Kind, isc.Kind)
				}
				if isc.Kind == runtime.InteractionPermission && (opened1.Permission == nil || len(opened1.Permission.Options) == 0) {
					t.Fatalf("PermissionReq must supply dynamic Options")
				}

				// HandBack / unsupported resolution kind must fail with ErrUnsupported.
				if err := r1.Respond(ctx, opened1.ID, runtime.Resolution{Kind: runtime.InteractionKind("hand_back")}); !errors.Is(err, runtime.ErrUnsupported) {
					t.Errorf("Respond(hand_back) err = %v, want ErrUnsupported", err)
				}

				tr1.ResetWrites()
				res := isc.Resolution(opened1)
				if err := r1.Respond(ctx, opened1.ID, res); err != nil {
					t.Fatalf("Respond: %v", err)
				}
				writes := tr1.WriteLines()
				if isc.Kind == runtime.InteractionPermission {
					if res.Permission == nil || res.Permission.OptionID == "" {
						t.Fatalf("permission Resolution must select a non-empty PermissionDecision.OptionID")
					}
					if len(writes) == 0 {
						t.Fatalf("Respond(permission) wrote nothing to transport")
					}
					if isc.VerifyWrite != nil {
						isc.VerifyWrite(t, writes, opened1)
					} else if !strings.Contains(strings.Join(writes, "\n"), res.Permission.OptionID) {
						t.Errorf("permission response writes %v did not include selected OptionID %q (provide VerifyWrite if wire format transforms OptionID)", writes, res.Permission.OptionID)
					}
				} else if isc.VerifyWrite != nil {
					isc.VerifyWrite(t, writes, opened1)
				}
				closedEvs := CollectUntil(t, ctx, r1.Events(), func(ev runtime.Event) bool {
					cl, ok := ev.(runtime.InteractionClosedEvent)
					return ok && cl.ID == opened1.ID
				})
				closed := closedEvs[len(closedEvs)-1].(runtime.InteractionClosedEvent)
				if closed.Reason != runtime.IxResolved {
					t.Errorf("InteractionClosedEvent.Reason = %q, want %q", closed.Reason, runtime.IxResolved)
				}

				// Duplicate Respond must return ErrInteractionExpired.
				if err := r1.Respond(ctx, opened1.ID, res); !errors.Is(err, runtime.ErrInteractionExpired) {
					t.Errorf("duplicate Respond err = %v, want ErrInteractionExpired", err)
				}

				// Same native request under a different HolderID must produce a distinct Interaction ID.
				_, _, _, r2 := cfg.openScenario(t, ctx, isc.Build(t, "holder-beta"))
				evs2 := CollectUntil(t, ctx, r2.Events(), func(ev runtime.Event) bool {
					_, ok := ev.(runtime.InteractionOpenedEvent)
					return ok
				})
				opened2 := evs2[len(evs2)-1].(runtime.InteractionOpenedEvent)
				if opened2.ID == opened1.ID {
					t.Fatalf("HolderID collision: same Interaction ID %q for holder-alpha and holder-beta", opened1.ID)
				}
			})
		}

		required := []struct {
			flag bool
			kind runtime.InteractionKind
		}{
			{caps.Approval, runtime.InteractionPermission},
			{caps.Questions, runtime.InteractionQuestion},
			{caps.Forms, runtime.InteractionForm},
			{caps.PlanReview, runtime.InteractionPlan},
			{caps.CustomDialog, runtime.InteractionDialog},
		}
		for _, req := range required {
			if req.flag && !covered[req.kind] {
				t.Errorf("adapter declares Caps for %q interaction, but SuiteConfig.Interactions has no scenario for it", req.kind)
			}
		}
	})

	t.Run("05_InterruptAndEarlyStop", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), cfg.timeout())
		defer cancel()
		ad := cfg.NewAdapter(t)
		if !ad.Caps().Interrupt {
			t.Skip("adapter declares Interrupt=false")
		}
		if cfg.Interrupt == nil {
			t.Fatal("SuiteConfig.Interrupt is required when Caps.Interrupt is true")
		}
		_, _, _, r := cfg.openScenario(t, ctx, cfg.Interrupt(t))
		if _, err := r.Send(ctx, runtime.TurnInput{Text: "long task", When: runtime.WhenNowIfIdle}); err != nil {
			t.Fatalf("Send: %v", err)
		}
		CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
			_, ok := ev.(runtime.TurnStartedEvent)
			return ok
		})
		if _, err := r.Interrupt(ctx); err != nil {
			t.Fatalf("Interrupt: %v", err)
		}
		evs := CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
			_, ok := ev.(runtime.TurnEndedEvent)
			return ok
		})
		end := evs[len(evs)-1].(runtime.TurnEndedEvent)
		if end.Status != runtime.TurnInterrupted && end.Status != runtime.TurnCancelled {
			t.Fatalf("after Interrupt, TurnEndedEvent.Status = %q, want interrupted or cancelled", end.Status)
		}

		if cfg.EarlyStop != nil {
			_, _, _, r2 := cfg.openScenario(t, ctx, cfg.EarlyStop(t))
			if _, err := r2.Send(ctx, runtime.TurnInput{Text: "early stop", When: runtime.WhenNowIfIdle}); err != nil {
				t.Fatalf("early stop Send: %v", err)
			}
			if _, err := r2.Interrupt(ctx); err != nil && !errors.Is(err, runtime.ErrNoActiveTurn) {
				t.Fatalf("early stop Interrupt: %v", err)
			}
			CollectUntil(t, ctx, r2.Events(), func(ev runtime.Event) bool {
				_, ok := ev.(runtime.TurnEndedEvent)
				return ok
			})
		}
	})

	t.Run("06_BusyDeliveryAndQueue", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), cfg.timeout())
		defer cancel()
		if cfg.BusyDelivery == nil {
			t.Fatal("SuiteConfig.BusyDelivery is required")
		}
		_, _, tr, r := cfg.openScenario(t, ctx, cfg.BusyDelivery(t))
		caps := r.Caps()
		if _, err := r.Send(ctx, runtime.TurnInput{Text: "turn 1", When: runtime.WhenNowIfIdle}); err != nil {
			t.Fatalf("initial Send: %v", err)
		}
		CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
			_, ok := ev.(runtime.TurnStartedEvent)
			return ok
		})

		// While busy, WhenNowIfIdle must return ErrTurnBusy without writing bytes.
		tr.ResetWrites()
		if _, err := r.Send(ctx, runtime.TurnInput{Text: "busy reject", When: runtime.WhenNowIfIdle}); !errors.Is(err, runtime.ErrTurnBusy) {
			t.Errorf("Send(WhenNowIfIdle) while busy: err = %v, want ErrTurnBusy", err)
		}
		if len(tr.Writes()) != 0 {
			t.Errorf("Send(WhenNowIfIdle) while busy wrote %d frames to transport", len(tr.Writes()))
		}

		// WhenSteer
		tr.ResetWrites()
		steerRes, err := r.Send(ctx, runtime.TurnInput{Text: "steer msg", When: runtime.WhenSteer})
		if caps.Steer {
			if err != nil {
				t.Errorf("Send(WhenSteer) with Caps.Steer=true failed: %v", err)
			}
			if steerRes == nil || (steerRes.Disposition != runtime.DispositionSteered && steerRes.Disposition != runtime.DispositionQueued && steerRes.Disposition != runtime.DispositionUndecided) {
				t.Errorf("Send(WhenSteer) unexpected result = %+v", steerRes)
			}
			if len(tr.Writes()) == 0 {
				t.Errorf("Send(WhenSteer) wrote nothing to transport")
			}
		} else {
			if !errors.Is(err, runtime.ErrUnsupported) {
				t.Errorf("Send(WhenSteer) with Caps.Steer=false: err = %v, want ErrUnsupported", err)
			}
			if len(tr.Writes()) != 0 {
				t.Errorf("Send(WhenSteer) with Caps.Steer=false wrote %d frames", len(tr.Writes()))
			}
		}

		// WhenAfterTurn + queue operations
		tr.ResetWrites()
		qRes, err := r.Send(ctx, runtime.TurnInput{Text: "follow up", When: runtime.WhenAfterTurn})
		if caps.QueueAfterTurn {
			if err != nil {
				t.Errorf("Send(WhenAfterTurn) with Caps.QueueAfterTurn=true failed: %v", err)
			}
			if len(tr.Writes()) == 0 {
				t.Errorf("Send(WhenAfterTurn) wrote nothing to transport")
			}
			msgID := ""
			if qRes != nil {
				msgID = qRes.MessageID
			}
			if caps.WithdrawQueued {
				if _, err := r.QueueAction(ctx, runtime.QueueActionReq{
					Kind:      runtime.QueueWithdraw,
					MessageID: msgID,
					Text:      "follow up",
				}); err != nil {
					t.Errorf("QueueWithdraw failed: %v", err)
				}
			}
			if caps.ClearQueue {
				if _, err := r.QueueAction(ctx, runtime.QueueActionReq{Kind: runtime.QueueClear}); err != nil {
					t.Errorf("QueueClear failed: %v", err)
				}
			}
			if caps.QueueSendNow {
				if _, err := r.QueueAction(ctx, runtime.QueueActionReq{Kind: runtime.QueueSendNow}); err != nil {
					t.Errorf("QueueSendNow failed: %v", err)
				}
			}
		} else {
			if !errors.Is(err, runtime.ErrUnsupported) {
				t.Errorf("Send(WhenAfterTurn) with Caps.QueueAfterTurn=false: err = %v, want ErrUnsupported", err)
			}
			if len(tr.Writes()) != 0 {
				t.Errorf("Send(WhenAfterTurn) with Caps.QueueAfterTurn=false wrote %d frames", len(tr.Writes()))
			}
		}
	})

	t.Run("07_HonestCapsGuard", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), cfg.timeout())
		defer cancel()
		scFn := cfg.IdleForCapsGuard
		if scFn == nil {
			scFn = cfg.BasicTurn
		}
		_, _, tr, r := cfg.openScenario(t, ctx, scFn(t))
		caps := r.Caps()

		checkUnsupported := func(name string, flag bool, call func() error) {
			if flag {
				return
			}
			tr.ResetWrites()
			err := call()
			if !errors.Is(err, runtime.ErrUnsupported) {
				t.Errorf("%s with cap=false: err = %v, want ErrUnsupported", name, err)
			}
			if ws := tr.Writes(); len(ws) != 0 {
				t.Errorf("%s with cap=false wrote %d frames to transport: %q", name, len(ws), tr.WriteLines())
			}
		}

		checkUnsupported("Send(WhenSteer)", caps.Steer, func() error {
			_, err := r.Send(ctx, runtime.TurnInput{Text: "x", When: runtime.WhenSteer})
			return err
		})
		checkUnsupported("Send(WhenAfterTurn)", caps.QueueAfterTurn, func() error {
			_, err := r.Send(ctx, runtime.TurnInput{Text: "x", When: runtime.WhenAfterTurn})
			return err
		})
		checkUnsupported("QueueAction(Withdraw)", caps.WithdrawQueued, func() error {
			_, err := r.QueueAction(ctx, runtime.QueueActionReq{Kind: runtime.QueueWithdraw, MessageID: "m1"})
			return err
		})
		checkUnsupported("QueueAction(Clear)", caps.ClearQueue, func() error {
			_, err := r.QueueAction(ctx, runtime.QueueActionReq{Kind: runtime.QueueClear})
			return err
		})
		checkUnsupported("QueueAction(SendNow)", caps.QueueSendNow, func() error {
			_, err := r.QueueAction(ctx, runtime.QueueActionReq{Kind: runtime.QueueSendNow})
			return err
		})
		checkUnsupported("Interrupt", caps.Interrupt, func() error {
			_, err := r.Interrupt(ctx)
			return err
		})
		checkUnsupported("Compact", caps.Compact, func() error {
			return r.Compact(ctx, "")
		})
		checkUnsupported("Rewind(Conversation)", caps.RewindConversation, func() error {
			_, err := r.Rewind(ctx, runtime.RewindReq{Target: runtime.TurnRef{TurnID: "t1"}})
			return err
		})
		checkUnsupported("Rewind(Files)", caps.RewindFiles, func() error {
			_, err := r.Rewind(ctx, runtime.RewindReq{Target: runtime.TurnRef{TurnID: "t1"}, RestoreCode: true})
			return err
		})
		checkUnsupported("Fork(latest)", caps.Fork, func() error {
			_, err := r.Fork(ctx, runtime.TurnRef{})
			return err
		})
		checkUnsupported("Fork(fromTurn)", caps.ForkFromTurn, func() error {
			_, err := r.Fork(ctx, runtime.TurnRef{TurnID: "t1", Anchor: "a1"})
			return err
		})
		checkUnsupported("StopTask(single)", caps.StopSingleTask, func() error {
			return r.StopTask(ctx, runtime.StopTaskReq{TaskID: "task-1"})
		})
		checkUnsupported("StopTask(all)", caps.StopAllTasks, func() error {
			return r.StopTask(ctx, runtime.StopTaskReq{All: true})
		})
		checkUnsupported("SideQuestion", caps.SideQuestion, func() error {
			_, err := r.SideQuestion(ctx, runtime.SideQuestionReq{Question: "btw?"})
			return err
		})
	})

	t.Run("08_UnknownFramesAndNoiseTable", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), cfg.timeout())
		defer cancel()
		if cfg.UnknownAndNoise == nil {
			t.Fatal("SuiteConfig.UnknownAndNoise is required")
		}
		un := cfg.UnknownAndNoise(t)
		_, _, tr, r := cfg.openScenario(t, ctx, un.Scenario)

		if un.InjectNoise != nil {
			if len(un.NoiseRawTypes) == 0 {
				t.Fatalf("UnknownNoiseScenario.NoiseRawTypes must be set when InjectNoise is provided")
			}
			un.InjectNoise(tr)
		}
		if un.InjectUnknown != nil {
			un.InjectUnknown(tr)
		}
		if un.InjectFollowUp != nil {
			un.InjectFollowUp(tr)
		}

		evs := CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
			if un.InjectFollowUp != nil {
				_, ok := ev.(runtime.TurnEndedEvent)
				return ok
			}
			raw, ok := ev.(runtime.RawEvent)
			return ok && raw.Visible
		})
		var sawVisibleUnknown bool
		for _, ev := range evs {
			raw, ok := ev.(runtime.RawEvent)
			if !ok {
				continue
			}
			if raw.Visible && slices.Contains(un.NoiseRawTypes, raw.RawType) {
				t.Errorf("known noise frame %q surfaced with Visible=true", raw.RawType)
			}
			if raw.Visible {
				if raw.RawType == "" {
					t.Errorf("visible RawEvent missing RawType")
				}
				if un.UnknownRawType == "" || raw.RawType == un.UnknownRawType {
					sawVisibleUnknown = true
				}
			}
		}
		if !sawVisibleUnknown {
			t.Fatalf("unknown frame (want RawType %q) did not produce RawEvent{Visible: true}; events=%v", un.UnknownRawType, eventTypes(evs))
		}
	})

	t.Run("09_TerminalSettlementAndTurnIndependentInteractions", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), cfg.timeout())
		defer cancel()
		if cfg.CrashSettlement == nil {
			t.Fatal("SuiteConfig.CrashSettlement is required")
		}
		_, _, _, r := cfg.openScenario(t, ctx, cfg.CrashSettlement(t))
		evs := DrainAll(t, ctx, r.Events())
		if len(evs) == 0 {
			t.Fatalf("CrashSettlement emitted no events")
		}
		assertMonotonicSeq(t, evs, 0)

		openTools := map[string]bool{}
		openIxs := map[string]bool{}
		for _, ev := range evs {
			switch e := ev.(type) {
			case runtime.ToolStartedEvent:
				openTools[e.ToolUseID] = true
			case runtime.ToolCompletedEvent:
				delete(openTools, e.ToolUseID)
			case runtime.InteractionOpenedEvent:
				openIxs[e.ID] = true
			case runtime.InteractionClosedEvent:
				delete(openIxs, e.ID)
			}
		}
		if len(openTools) != 0 {
			t.Errorf("tools left unsettled on crash: %v", openTools)
		}
		if len(openIxs) != 0 {
			t.Errorf("interactions left unsettled on crash: %v", openIxs)
		}
		last, ok := evs[len(evs)-1].(runtime.SessionClosedEvent)
		if !ok {
			t.Fatalf("final event before Events() close was %T, want SessionClosedEvent", evs[len(evs)-1])
		}
		if last.Reason != runtime.CloseCrashed {
			t.Errorf("SessionClosedEvent.Reason = %q, want %q", last.Reason, runtime.CloseCrashed)
		}

		ad := cfg.NewAdapter(t)
		if cfg.TurnIndependentInteraction != nil {
			_, _, _, r2 := cfg.openScenario(t, ctx, cfg.TurnIndependentInteraction(t))
			evs2 := CollectUntil(t, ctx, r2.Events(), func(ev runtime.Event) bool {
				_, ok := ev.(runtime.TurnEndedEvent)
				return ok
			})
			var survivingID string
			closedIDs := map[string]bool{}
			for _, ev := range evs2 {
				switch e := ev.(type) {
				case runtime.InteractionOpenedEvent:
					if e.SurvivesTurnEnd {
						survivingID = e.ID
					}
				case runtime.InteractionClosedEvent:
					closedIDs[e.ID] = true
				}
			}
			if survivingID == "" {
				t.Fatalf("TurnIndependentInteraction scenario emitted no InteractionOpenedEvent{SurvivesTurnEnd: true}")
			}
			if closedIDs[survivingID] {
				t.Fatalf("turn-independent interaction %q was closed on TurnEnded", survivingID)
			}
			end := evs2[len(evs2)-1].(runtime.TurnEndedEvent)
			if !slices.Contains(end.RetainedInteractionIDs, survivingID) {
				t.Errorf("TurnEndedEvent.RetainedInteractionIDs = %v, want %q", end.RetainedInteractionIDs, survivingID)
			}
		} else if ad.Caps().CustomDialog {
			t.Errorf("adapter declares Caps.CustomDialog=true; provide SuiteConfig.TurnIndependentInteraction")
		}
	})

	t.Run("10_DaemonRestartAttach", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), cfg.timeout())
		defer cancel()
		if cfg.DaemonRestartAttach == nil {
			t.Fatal("SuiteConfig.DaemonRestartAttach is required")
		}

		// Run the same scenario twice:
		//   1. baseline: ResumeFrom(state.LastSeq) (no replayed <= LastSeq frames)
		//   2. overlap:  ResumeFrom(min(AckedSeq, state.LastSeq-1)) (simulates crash
		//      between persisting RunnerState and calling Ack, so holder replays <= LastSeq)
		// Comparing both post-Attach event streams catches any duplicate emission without
		// false-positives on legitimate repeated delta text (such as "\n" or " the").
		runAttach := func(replayBeforeLast bool) []runtime.Event {
			asc := cfg.DaemonRestartAttach(t)
			ad, host, tr1, r1 := cfg.openScenario(t, ctx, asc.Scenario)
			if asc.TriggerStart != nil {
				if err := asc.TriggerStart(ctx, r1); err != nil {
					t.Fatalf("TriggerStart: %v", err)
				}
			} else {
				if _, err := r1.Send(ctx, runtime.TurnInput{Text: "before restart", When: runtime.WhenNowIfIdle}); err != nil {
					t.Fatalf("Send: %v", err)
				}
			}

			firstHalf := CollectUntil(t, ctx, r1.Events(), asc.ReadyToDetach)
			seqAfterFirst := assertMonotonicSeq(t, firstHalf, 0)
			state := r1.State()
			if state.HolderID == "" {
				t.Fatalf("RunnerState.HolderID is empty before Detach")
			}
			if state.LastSeq == 0 {
				t.Fatalf("RunnerState.LastSeq is 0 before Detach")
			}

			if err := tr1.Detach(); err != nil {
				t.Fatalf("Detach: %v", err)
			}
			if tr1.StdinClosed() {
				t.Fatalf("Detach must NEVER call CloseStdin")
			}
			if !tr1.Detached() {
				t.Fatalf("ReplayTransport.Detached() = false after Detach")
			}

			resumeSeq := state.LastSeq
			if replayBeforeLast {
				resumeSeq = tr1.AckedSeq()
				if resumeSeq >= state.LastSeq && state.LastSeq > 0 {
					resumeSeq = state.LastSeq - 1
				}
			}
			tr2 := tr1.ResumeFrom(resumeSeq)
			t.Cleanup(func() { _ = tr2.Detach() })
			r2, err := ad.Attach(ctx, host, tr2, state)
			if err != nil {
				t.Fatalf("Adapter.Attach: %v", err)
			}
			if asc.PushSecondHalf != nil {
				asc.PushSecondHalf(tr2)
			}
			secondHalf := CollectUntil(t, ctx, r2.Events(), func(ev runtime.Event) bool {
				_, ok := ev.(runtime.TurnEndedEvent)
				return ok
			})
			assertMonotonicSeq(t, secondHalf, seqAfterFirst)
			return secondHalf
		}

		baseline := normalizeEventTimes(runAttach(false))
		replayed := normalizeEventTimes(runAttach(true))
		if !reflect.DeepEqual(replayed, baseline) {
			t.Fatalf("Attach with replayed frames (Seq <= state.LastSeq) diverged from baseline:\nreplayed: %#v\nbaseline: %#v", replayed, baseline)
		}
	})

	t.Run("11_IdleReleaseAndWatchdog", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), cfg.timeout())
		defer cancel()
		if cfg.IdleAndWatchdog == nil {
			t.Fatal("SuiteConfig.IdleAndWatchdog is required")
		}
		iw := cfg.IdleAndWatchdog(t)
		_, _, tr, r := cfg.openScenario(t, ctx, iw.Scenario)

		if iw.TriggerBusy != nil {
			if err := iw.TriggerBusy(ctx, r, tr); err != nil {
				t.Fatalf("TriggerBusy: %v", err)
			}
		}
		if iw.WaitBusy != nil {
			CollectUntil(t, ctx, r.Events(), iw.WaitBusy)
		}
		if ok, _ := r.CanIdleRelease(); ok {
			t.Fatalf("CanIdleRelease() = true while runner has active work/interaction/task")
		}
		if iw.FinishBusy != nil {
			if err := iw.FinishBusy(ctx, r, tr); err != nil {
				t.Fatalf("FinishBusy: %v", err)
			}
		}
		if iw.WaitIdle != nil {
			CollectUntil(t, ctx, r.Events(), iw.WaitIdle)
		}
		if r.Caps().IdleRelease {
			if ok, reason := r.CanIdleRelease(); !ok {
				t.Fatalf("CanIdleRelease() = (false, %q) when idle and Caps.IdleRelease=true", reason)
			}
		}

		if r.Caps().WatchdogTimeout > 0 {
			if iw.Watchdog == nil {
				t.Fatalf("Caps.WatchdogTimeout=%v set, but IdleWatchdogScenario.Watchdog is nil", r.Caps().WatchdogTimeout)
			}
			_, _, _, rw := cfg.openScenario(t, ctx, iw.Watchdog(t))
			evs := CollectUntil(t, ctx, rw.Events(), func(ev runtime.Event) bool {
				switch e := ev.(type) {
				case runtime.SessionMetaEvent:
					return e.StatusUncertain != nil && *e.StatusUncertain
				case runtime.NoticeEvent:
					return e.NoticeKind == "stalled_uncertain"
				}
				return false
			})
			for _, ev := range evs {
				if _, ok := ev.(runtime.TurnEndedEvent); ok {
					t.Fatalf("watchdog fired TurnEndedEvent; watchdog must only mark uncertain, never completed")
				}
			}
		}
	})

	t.Run("12_PassiveDiscoveryAndEnvIsolation", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), cfg.timeout())
		defer cancel()
		ad := cfg.NewAdapter(t)
		host := NewFakeHost(t)
		if cfg.PrepareHost != nil {
			cfg.PrepareHost(t, host)
		}
		req := cfg.defaultOpenReq(t, ad)
		scope := runtime.ProbeScope{Launcher: req.Launcher, Cwd: req.Cwd}

		_, _ = ad.Probe(ctx, host, req.Launcher)
		_, _ = ad.Models(ctx, host, scope)
		_, _ = ad.Commands(ctx, host, scope)
		_, _ = ad.ListSessions(ctx, host, runtime.SessionFilter{Cwd: req.Cwd, Limit: 5})
		_, _ = ad.ReadHistory(ctx, host, runtime.SessionRef{Agent: ad.Kind(), NativeID: "probe-nonexistent"}, "", "")
		if n := host.SpawnCount(); n != 0 {
			t.Fatalf("passive discovery called Host.Spawn %d times, want 0", n)
		}

		sc := cfg.BasicTurn(t)
		_, spawnHost, _, _ := cfg.openScenario(t, ctx, sc)
		call, ok := spawnHost.LastSpawn()
		if !ok {
			t.Fatalf("Open did not call Host.Spawn")
		}
		ambient := spawnHost.AmbientEnvCopy()
		for k, v := range call.Spec.Env {
			if isForbiddenAmbientEnv(k) {
				if orig, existed := ambient[k]; existed && orig == v {
					t.Errorf("adapter re-injected forbidden ambient variable %q into LaunchSpec.Env", k)
				}
			}
		}
		for k := range call.MergedEnv {
			if _, explicitlySet := call.Spec.Env[k]; explicitlySet {
				continue
			}
			if isForbiddenAmbientEnv(k) {
				t.Errorf("Spawn merged env leaked forbidden ambient variable %q", k)
			}
		}
		for k, want := range spawnHost.BaseEnv() {
			if _, overridden := call.Spec.Env[k]; overridden {
				continue
			}
			if got := call.MergedEnv[k]; got != want {
				t.Errorf("Spawn merged env altered base variable %q: got %q, want %q", k, got, want)
			}
		}
	})

	t.Run("13_FixturesSanitizedAndCapsParity", func(t *testing.T) {
		if cfg.FixturesDir != "" {
			CheckFixturesSanitized(t, cfg.FixturesDir)
		}
		ad := cfg.NewAdapter(t)
		caps := ad.Caps()

		p := protocol.CapsToProto(caps)
		back := protocol.CapsFromProto(p)
		if !reflect.DeepEqual(back, caps) {
			t.Fatalf("Caps proto round-trip mismatch:\ngot:  %+v\nwant: %+v", back, caps)
		}

		if caps.BusyDefault != "" && !caps.SupportsWhen(caps.BusyDefault) {
			t.Errorf("Caps.BusyDefault=%q is not supported by Caps.SupportsWhen", caps.BusyDefault)
		}
		if caps.SubagentEvents && !caps.Subagents {
			t.Errorf("Caps.SubagentEvents=true requires Caps.Subagents=true")
		}
		if caps.ForkFromTurn && !caps.Fork {
			t.Errorf("Caps.ForkFromTurn=true requires Caps.Fork=true")
		}
		if caps.SteerWithAttachments && !caps.Steer {
			t.Errorf("Caps.SteerWithAttachments=true requires Caps.Steer=true")
		}
		if caps.WatchdogTimeout < 0 {
			t.Errorf("Caps.WatchdogTimeout=%v must be non-negative", caps.WatchdogTimeout)
		}

		actions := protocol.CapsToActions(caps)
		if caps.QueueSendNow != slices.Contains(actions, protocol.ActionQueueSendNow) {
			t.Errorf("CapsToActions mismatch for QueueSendNow")
		}
		if caps.WithdrawQueued != slices.Contains(actions, protocol.ActionQueueWithdraw) {
			t.Errorf("CapsToActions mismatch for WithdrawQueued")
		}
		if caps.RewindConversation != slices.Contains(actions, protocol.ActionRewind) {
			t.Errorf("CapsToActions mismatch for RewindConversation")
		}
		if caps.RewindFiles != slices.Contains(actions, protocol.ActionRewindCode) {
			t.Errorf("CapsToActions mismatch for RewindFiles")
		}
		if caps.StopSingleTask != slices.Contains(actions, protocol.ActionStopBackground) {
			t.Errorf("CapsToActions mismatch for StopSingleTask")
		}
		if caps.StopAllTasks != slices.Contains(actions, protocol.ActionStopAllBackground) {
			t.Errorf("CapsToActions mismatch for StopAllTasks")
		}
	})
}

func isForbiddenAmbientEnv(k string) bool {
	if strings.HasPrefix(k, "HERDR_") || strings.HasPrefix(k, "CLAUDE_CODE_MESSAGING_") || strings.HasPrefix(k, "PI_SESSION_") {
		return true
	}
	switch k {
	case "CLAUDECODE",
		"CLAUDE_PID",
		"CLAUDE_EFFORT",
		"CLAUDE_CODE_ENTRYPOINT",
		"CLAUDE_CODE_SESSION_ID",
		"CLAUDE_CODE_CHILD_SESSION",
		"CLAUDE_CODE_SESSION_ATTENDED",
		"CLAUDE_CODE_EXECPATH",
		"CLAUDE_CODE_SSE_PORT":
		return true
	}
	return false
}

// normalizeEventTimes returns shallow copies of events with EventMeta.At zeroed
// so baseline vs replayed Attach streams can be compared deterministically.
func normalizeEventTimes(evs []runtime.Event) []runtime.Event {
	out := make([]runtime.Event, len(evs))
	for i, ev := range evs {
		rv := reflect.ValueOf(ev)
		if rv.Kind() != reflect.Struct {
			out[i] = ev
			continue
		}
		cp := reflect.New(rv.Type()).Elem()
		cp.Set(rv)
		if metaField := cp.FieldByName("EventMeta"); metaField.IsValid() && metaField.CanSet() {
			if m, ok := metaField.Interface().(runtime.EventMeta); ok {
				m.At = time.Time{}
				metaField.Set(reflect.ValueOf(m))
			}
		}
		out[i] = cp.Interface().(runtime.Event)
	}
	return out
}
