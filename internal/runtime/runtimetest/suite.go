package runtimetest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// CheckpointSizeWarnBytes is the soft size limit for CheckpointEvent.State.AdapterState.
// Checkpoints exceeding this threshold log a warning via t.Logf (static catalogs such
// as model lists or command lists should be cached separately, not embedded in AdapterState).
const CheckpointSizeWarnBytes = 8 << 10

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
	// Cancel declares how the adapter answers Resolution{Cancel: true} on this card
	// (contract: runtime.Resolution.Cancel). Required for permission cards.
	Cancel *CancelExpectation
}

// CancelExpectation is an adapter's declared handling of a dismissed card.
type CancelExpectation struct {
	// Unsupported: the agent has no native cancel for this kind. Respond must
	// return ErrUnsupported (questions, dialogs) or ErrInvalidOption (permissions,
	// forms, plans), write nothing, and leave the card open.
	Unsupported bool
	// VerifyWrite checks the native cancel written when it is supported; the card
	// then closes with IxCancelled.
	VerifyWrite func(t *testing.T, writes []string, opened runtime.InteractionOpenedEvent)
}

// UnknownNoiseScenario drives Contract Test #8 (unknown frame passthrough + known-noise table).
type UnknownNoiseScenario struct {
	Scenario
	InjectUnknown func(tr *ReplayTransport)
	// UnknownRawType optionally asserts the exact RawEvent.RawType produced for InjectUnknown.
	UnknownRawType string
	// UnknownHidden expects the unknown frame to be kept as a diagnostic only.
	UnknownHidden bool
	InjectNoise   func(tr *ReplayTransport)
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
	// MUST include at least one multi-byte UTF-8 character (e.g. "你好") inside a
	// stdout frame so mid_line_split and checkpoint_cut_utf8 verify lossless []byte
	// partial-line persistence across mid-rune splits.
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
	// WaitIdleCheckpoint waits for the last finish frame after WaitIdle matches.
	WaitIdleCheckpoint bool
	// Watchdog optionally exercises Caps.WatchdogTimeout > 0 on a silent turn.
	Watchdog func(t *testing.T) Scenario
}

// TurnIDUniquenessScenario drives Contract Test #14a (TurnID uniqueness across
// multiple turns in one process, across restart Attach, and across cross-process resume).
// Live TurnIDs are NOT required to match TurnIDs returned by Adapter.ReadHistory.
type TurnIDUniquenessScenario struct {
	// Process1 opens an initial session and runs Prompts1 (defaults to ["turn 1", "turn 2"]).
	Process1 Scenario
	Prompts1 []string
	// AttachNextTurn triggers an additional turn on Process1 after Detach -> Attach from
	// the latest checkpoint, verifying TurnIDs never collide across restart Attach.
	// Required so restart Attach TurnID uniqueness is always exercised.
	AttachNextTurn func(ctx context.Context, r runtime.Runner, tr *ReplayTransport) error
	// ResumedProcess opens the resumed session in a fresh process/holder and runs Prompts2
	// (defaults to ["turn after resume"]), verifying TurnIDs never collide across processes
	// or resumes (e.g. catching per-process counters that reset to "turn-1").
	ResumedProcess Scenario
	Prompts2       []string
}

// LateBoundAnchorScenario drives Contract Test #14b (late-bound NativeAnchor on TurnEndedEvent).
// Used for adapters whose protocol does not expose a native turn/entry anchor at TurnStartedEvent
// and instead resolves it by TurnEndedEvent (e.g. Pi user entry ID, Grok promptId).
type LateBoundAnchorScenario struct {
	Scenario
	// Trigger optionally triggers the turn (defaults to Send(WhenNowIfIdle, "late anchor")).
	Trigger func(ctx context.Context, r runtime.Runner) error
	// WantAnchor optionally asserts the exact TurnEndedEvent.NativeAnchor value.
	WantAnchor string
}

// SuiteConfig configures the 14-item runtime contract v4 suite for one Adapter.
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

	// 6. Busy delivery & steer (after_turn queueing is owned by RuntimeEnv)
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

	// 14. TurnID uniqueness (cross-process, resume, restart Attach) & late-bound NativeAnchor
	TurnIDUniqueness func(t *testing.T) TurnIDUniquenessScenario
	LateBoundAnchor  func(t *testing.T) LateBoundAnchorScenario // optional when NativeAnchor is bound at turn start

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
		if calls := tr.AckCalls(); len(calls) > 0 {
			t.Errorf("adapter called Transport.Ack(%v); Ack is owned exclusively by RuntimeEnv after persisting RunnerState (H4)", calls)
		}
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
	var lastCheckpoint runtime.CheckpointEvent
	for {
		select {
		case <-ctx.Done():
			t.Fatalf("timed out waiting for event (last checkpoint frame=%d activeTurn=%q; collected %d events: %v)",
				lastCheckpoint.State.LastSeq, lastCheckpoint.State.ActiveTurnID, len(out), eventTypes(out))
		case ev, ok := <-ch:
			if !ok {
				t.Fatalf("events channel closed before condition matched (collected %d events: %v)", len(out), eventTypes(out))
			}
			out = append(out, ev)
			if cp, ok := ev.(runtime.CheckpointEvent); ok {
				lastCheckpoint = cp
			}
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

// RunContractSuite executes all 14 runtime contract v4 compliance subtests against an Adapter.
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
		_, _, tr, r := cfg.openScenario(t, ctx, cfg.BasicTurn(t))
		res, err := r.Send(ctx, runtime.TurnInput{Text: "hello", When: runtime.WhenNowIfIdle, ClientMsgID: "msg-1"})
		if err != nil {
			t.Fatalf("Send(WhenNowIfIdle): %v", err)
		}
		if res == nil {
			t.Fatalf("Send returned nil SendResult")
		}
		switch res.Disposition {
		case runtime.DispositionStarted, runtime.DispositionUndecided:
		default:
			t.Fatalf("unexpected Send disposition: %q", res.Disposition)
		}

		evs := CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
			_, ok := ev.(runtime.TurnEndedEvent)
			return ok
		})
		// A CheckpointEvent covering the frame(s) through TurnEndedEvent must follow.
		targetSeq := tr.LastSeq()
		cpEvs := CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
			cp, ok := ev.(runtime.CheckpointEvent)
			return ok && cp.State.LastSeq >= targetSeq
		})
		evs = append(evs, cpEvs...)
		assertMonotonicSeq(t, evs, 0)
		assertTurnPairing(t, evs)
		assertCheckpointsCover(t, evs, targetSeq)

		var sawStart, sawMsg, sawEnd bool
		seenTurnIDs := map[string]bool{}
		for _, ev := range evs {
			switch e := ev.(type) {
			case runtime.TurnStartedEvent:
				if e.AgentInitiated {
					t.Errorf("user Send produced TurnStartedEvent with AgentInitiated=true")
				}
				if e.Meta().TurnID == "" {
					t.Errorf("TurnStartedEvent missing non-empty EventMeta.TurnID")
				} else if seenTurnIDs[e.Meta().TurnID] {
					t.Errorf("duplicate TurnStartedEvent.Meta().TurnID %q within session", e.Meta().TurnID)
				} else {
					seenTurnIDs[e.Meta().TurnID] = true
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

		// Off-frame Send write failure MUST NOT leave the runner stuck busy (v3 #2):
		// checkpoints and busy state must only commit AFTER writing to Transport succeeds.
		t.Run("send_write_failure_not_stuck_busy", func(t *testing.T) {
			subCtx, subCancel := context.WithTimeout(context.Background(), cfg.timeout())
			defer subCancel()
			_, _, trFail, rFail := cfg.openScenario(t, subCtx, cfg.BasicTurn(t))
			// Drain initial startup checkpoint before injecting write failure.
			CollectUntil(t, subCtx, rFail.Events(), func(ev runtime.Event) bool {
				_, ok := ev.(runtime.CheckpointEvent)
				return ok
			})

			input := runtime.TurnInput{Text: "hello", When: runtime.WhenNowIfIdle, ClientMsgID: "msg-1"}
			checkRejectedSend(t, subCtx, rFail, trFail, input)

			if rFail.Caps().IdleRelease {
				if ok, reason := rFail.CanIdleRelease(); !ok {
					t.Errorf("failed Send left CanIdleRelease() = (false, %q); runner is stuck busy", reason)
				}
			}

			// A subsequent Send on the same idle runner MUST succeed (not return ErrTurnBusy).
			retryRes, err := rFail.Send(subCtx, input)
			if err != nil {
				t.Fatalf("Send after failed write returned error %v (runner stuck busy?)", err)
			}
			if retryRes == nil {
				t.Fatalf("Send after failed write returned nil SendResult")
			}
			CollectUntil(t, subCtx, rFail.Events(), func(ev runtime.Event) bool {
				_, ok := ev.(runtime.TurnEndedEvent)
				return ok
			})
		})
	})

	t.Run("02_AgentInitiatedTurn", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), cfg.timeout())
		defer cancel()
		ad := cfg.NewAdapter(t)
		caps := ad.Caps()
		if cfg.AgentInitiatedTurn == nil {
			if !caps.BackgroundTasks && !caps.ScheduledWake {
				t.Skip("adapter declares no agent-initiated turn triggers")
			}
			t.Fatal("SuiteConfig.AgentInitiatedTurn is required for adapters supporting background/scheduled turns")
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
				if ts.Meta().TurnID == "" {
					t.Errorf("agent-initiated TurnStartedEvent missing EventMeta.TurnID")
				}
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
			t.Run(string(isc.Kind)+"/"+isc.Name+"/cancel", func(t *testing.T) {
				if isc.Cancel == nil {
					if isc.Kind == runtime.InteractionPermission {
						t.Fatal("approval fixture must declare native Cancel handling")
					}
					t.Skip("adapter declares no Cancel handling for this card")
				}
				_, _, tr, r := cfg.openScenario(t, ctx, isc.Build(t, "holder-gamma"))
				evs := CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
					_, ok := ev.(runtime.InteractionOpenedEvent)
					return ok
				})
				opened := evs[len(evs)-1].(runtime.InteractionOpenedEvent)
				tr.ResetWrites()
				err := r.Respond(ctx, opened.ID, runtime.Resolution{Kind: isc.Kind, Cancel: true})
				writes := tr.WriteLines()
				if isc.Cancel.Unsupported {
					want := runtime.ErrInvalidOption
					if isc.Kind == runtime.InteractionQuestion || isc.Kind == runtime.InteractionDialog {
						want = runtime.ErrUnsupported
					}
					if !errors.Is(err, want) {
						t.Fatalf("Respond(Cancel) on a card with no native cancel: err = %v, want %v", err, want)
					}
					if len(writes) != 0 {
						t.Fatalf("Respond(Cancel) refused but wrote %v", writes)
					}
					// The card is still open: a real answer is accepted.
					if err := r.Respond(ctx, opened.ID, isc.Resolution(opened)); err != nil {
						t.Fatalf("Respond after a refused Cancel: %v (the card must stay open)", err)
					}
					return
				}
				if err != nil {
					t.Fatalf("Respond(Cancel): %v", err)
				}
				if isc.Cancel.VerifyWrite != nil {
					isc.Cancel.VerifyWrite(t, writes, opened)
				} else if len(writes) == 0 {
					t.Fatalf("Respond(Cancel) wrote nothing")
				}
				closedEvs := CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
					cl, ok := ev.(runtime.InteractionClosedEvent)
					return ok && cl.ID == opened.ID
				})
				if cl := closedEvs[len(closedEvs)-1].(runtime.InteractionClosedEvent); cl.Reason != runtime.IxCancelled {
					t.Errorf("cancelled card closed with %q, want %q", cl.Reason, runtime.IxCancelled)
				}
			})
			// Every adapter, declared Cancel handling or not: Cancel together with an
			// answer is ErrInvalidOption from Respond itself, nothing is written, and the
			// card stays open.
			t.Run(string(isc.Kind)+"/"+isc.Name+"/cancel_with_answer", func(t *testing.T) {
				_, _, tr, r := cfg.openScenario(t, ctx, isc.Build(t, "holder-delta"))
				evs := CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
					_, ok := ev.(runtime.InteractionOpenedEvent)
					return ok
				})
				opened := evs[len(evs)-1].(runtime.InteractionOpenedEvent)
				tr.ResetWrites()
				bad := isc.Resolution(opened)
				bad.Cancel = true
				bad.Answers = append(bad.Answers, runtime.QuestionAnswer{QuestionID: "q", Text: "an answer"})
				if err := r.Respond(ctx, opened.ID, bad); !errors.Is(err, runtime.ErrInvalidOption) {
					t.Fatalf("Respond(Cancel+Answers) = %v, want ErrInvalidOption", err)
				}
				if writes := tr.WriteLines(); len(writes) != 0 {
					t.Fatalf("Respond(Cancel+Answers) was refused but wrote %v", writes)
				}
				if err := r.Respond(ctx, opened.ID, isc.Resolution(opened)); err != nil {
					t.Fatalf("Respond after a refused Cancel+Answers: %v (the card must stay open)", err)
				}
			})
			// The same with a decision but no answers: a permission, form, plan or
			// dialog decision carried with Cancel is refused just the same (a card
			// answered with answers only gets a stray decision of another kind).
			t.Run(string(isc.Kind)+"/"+isc.Name+"/cancel_with_decision", func(t *testing.T) {
				_, _, tr, r := cfg.openScenario(t, ctx, isc.Build(t, "holder-epsilon"))
				evs := CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
					_, ok := ev.(runtime.InteractionOpenedEvent)
					return ok
				})
				opened := evs[len(evs)-1].(runtime.InteractionOpenedEvent)
				bad := isc.Resolution(opened)
				bad.Answers = nil
				if bad.Permission == nil && bad.Form == nil && bad.Plan == nil && bad.Dialog == nil {
					bad.Permission = &runtime.PermissionDecision{OptionID: "allow"}
				}
				tr.ResetWrites()
				bad.Cancel = true
				if err := r.Respond(ctx, opened.ID, bad); !errors.Is(err, runtime.ErrInvalidOption) {
					t.Fatalf("Respond(Cancel with a %s decision, no answers) = %v, want ErrInvalidOption", isc.Kind, err)
				}
				if writes := tr.WriteLines(); len(writes) != 0 {
					t.Fatalf("Respond(Cancel with a decision) was refused but wrote %v", writes)
				}
				if err := r.Respond(ctx, opened.ID, isc.Resolution(opened)); err != nil {
					t.Fatalf("Respond after a refused Cancel with a decision: %v (the card must stay open)", err)
				}
			})
		}

		if covered[runtime.InteractionPermission] != caps.Approval {
			t.Errorf("permission fixture present=%t, Adapter.Caps().Approval=%t", covered[runtime.InteractionPermission], caps.Approval)
		}
		required := []struct {
			flag bool
			kind runtime.InteractionKind
		}{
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

	t.Run("06_BusyDeliveryAndSteer", func(t *testing.T) {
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

		t.Run("steer_write_failure", func(t *testing.T) {
			if !caps.Steer {
				t.Skip("runner declares Steer=false; unsupported call is checked below")
			}
			subCtx, subCancel := context.WithTimeout(context.Background(), cfg.timeout())
			defer subCancel()
			_, _, failed, busy := cfg.openScenario(t, subCtx, cfg.BusyDelivery(t))
			if _, err := busy.Send(subCtx, runtime.TurnInput{Text: "turn 1"}); err != nil {
				t.Fatalf("initial Send: %v", err)
			}
			CollectUntil(t, subCtx, busy.Events(), func(ev runtime.Event) bool {
				cp, ok := ev.(runtime.CheckpointEvent)
				return ok && cp.State.ActiveTurnID != "" && cp.State.LastSeq >= failed.LastSeq()
			})
			checkRejectedSend(t, subCtx, busy, failed, runtime.TurnInput{
				Text: "steer msg", When: runtime.WhenSteer, ClientMsgID: "failed-steer",
			})
		})

		// WhenSteer (only busy delivery mode handled by adapters in Contract v4).
		tr.ResetWrites()
		steerRes, err := r.Send(ctx, runtime.TurnInput{Text: "steer msg", When: runtime.WhenSteer})
		if caps.Steer {
			if err != nil {
				t.Errorf("Send(WhenSteer) with Caps.Steer=true failed: %v", err)
			}
			if steerRes == nil || (steerRes.Disposition != runtime.DispositionSteered && steerRes.Disposition != runtime.DispositionUndecided) {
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

		// after_turn queueing is owned by RuntimeEnv in Contract v4; adapters must reject it
		// with ErrUnsupported without writing bytes.
		tr.ResetWrites()
		if _, err := r.Send(ctx, runtime.TurnInput{Text: "follow up", When: runtime.TurnWhen("after_turn")}); !errors.Is(err, runtime.ErrUnsupported) {
			t.Errorf("Send(after_turn) must return ErrUnsupported (owned by RuntimeEnv), got %v", err)
		}
		if len(tr.Writes()) != 0 {
			t.Errorf("Send(after_turn) wrote %d frames to transport", len(tr.Writes()))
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
		checkUnsupported("Send(after_turn)", false, func() error {
			_, err := r.Send(ctx, runtime.TurnInput{Text: "x", When: runtime.TurnWhen("after_turn")})
			return err
		})
		checkUnsupported("Respond(permission)", caps.Approval, func() error {
			return r.Respond(ctx, "missing-card", runtime.Resolution{
				Kind: runtime.InteractionPermission, Permission: &runtime.PermissionDecision{OptionID: "allow"},
			})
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

		// Pitfall #7: WhenSteer called while IDLE must return DispositionNotThisTurn
		// and write nothing to Transport.
		if caps.Steer {
			tr.ResetWrites()
			res, err := r.Send(ctx, runtime.TurnInput{Text: "idle steer", When: runtime.WhenSteer})
			if err != nil {
				t.Errorf("Send(WhenSteer) while idle: unexpected err = %v (want nil + DispositionNotThisTurn)", err)
			} else if res == nil || res.Disposition != runtime.DispositionNotThisTurn {
				t.Errorf("Send(WhenSteer) while idle: res = %+v, want DispositionNotThisTurn", res)
			}
			if ws := tr.Writes(); len(ws) != 0 {
				t.Errorf("Send(WhenSteer) while idle wrote %d frames to transport: %q", len(ws), tr.WriteLines())
			}
		}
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

		wantVisible := !un.UnknownHidden
		isUnknown := func(raw runtime.RawEvent) bool {
			if un.UnknownRawType != "" {
				return raw.RawType == un.UnknownRawType
			}
			return raw.Visible == wantVisible && !slices.Contains(un.NoiseRawTypes, raw.RawType)
		}
		evs := CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
			if un.InjectFollowUp != nil {
				_, ok := ev.(runtime.TurnEndedEvent)
				return ok
			}
			raw, ok := ev.(runtime.RawEvent)
			return ok && isUnknown(raw)
		})
		var sawUnknown bool
		for _, ev := range evs {
			raw, ok := ev.(runtime.RawEvent)
			if !ok {
				continue
			}
			if raw.Visible && slices.Contains(un.NoiseRawTypes, raw.RawType) {
				t.Errorf("known noise frame %q surfaced with Visible=true", raw.RawType)
			}
			if raw.Visible && raw.RawType == "" {
				t.Errorf("visible RawEvent missing RawType")
			}
			if isUnknown(raw) && raw.Visible == wantVisible {
				sawUnknown = true
			}
		}
		if !sawUnknown {
			t.Fatalf("unknown frame (want RawType %q) did not produce RawEvent{Visible: %t}; events=%v", un.UnknownRawType, wantVisible, eventTypes(evs))
		}
	})

	t.Run("09_TerminalSettlementAndTurnIndependentInteractions", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), cfg.timeout())
		defer cancel()
		if cfg.CrashSettlement == nil {
			t.Fatal("SuiteConfig.CrashSettlement is required")
		}
		_, _, trCrash, r := cfg.openScenario(t, ctx, cfg.CrashSettlement(t))
		evs := DrainAll(t, ctx, r.Events())
		if len(evs) == 0 {
			t.Fatalf("CrashSettlement emitted no events")
		}
		assertMonotonicSeq(t, evs, 0)
		assertCheckpointsCover(t, evs[:len(evs)-1], trCrash.LastSeq())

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

		// Pitfall #9 & A1: when Transport.Frames() closes WITHOUT StreamExit
		// (e.g. daemon shutdown called Detach or holder pipe dropped),
		// SessionClosedEvent{Reason: CloseDetached} MUST be the final event before
		// Events() closes, with NO synthetic turn/tool/interaction failure events.
		idleScFn := cfg.IdleForCapsGuard
		if idleScFn == nil {
			idleScFn = cfg.BasicTurn
		}
		_, _, trClose, rClose := cfg.openScenario(t, ctx, idleScFn(t))
		if err := trClose.Detach(); err != nil {
			t.Fatalf("Detach without StreamExit: %v", err)
		}
		evsClose := DrainAll(t, ctx, rClose.Events())
		if len(evsClose) == 0 {
			t.Fatalf("Events() closed after Frames() closed without StreamExit, without emitting SessionClosedEvent")
		}
		assertMonotonicSeq(t, evsClose, 0)
		closedEv, ok := evsClose[len(evsClose)-1].(runtime.SessionClosedEvent)
		if !ok {
			t.Fatalf("final event when Frames() closed without StreamExit was %T, want SessionClosedEvent", evsClose[len(evsClose)-1])
		}
		if closedEv.Reason != runtime.CloseDetached {
			t.Errorf("Detach without StreamExit emitted SessionClosedEvent.Reason = %q, want %q", closedEv.Reason, runtime.CloseDetached)
		}

		if cfg.BusyDelivery != nil {
			_, _, trBusy, rBusy := cfg.openScenario(t, ctx, cfg.BusyDelivery(t))
			if _, err := rBusy.Send(ctx, runtime.TurnInput{Text: "detach mid-turn", When: runtime.WhenNowIfIdle}); err != nil {
				t.Fatalf("BusyDelivery Send: %v", err)
			}
			CollectUntil(t, ctx, rBusy.Events(), func(ev runtime.Event) bool {
				_, ok := ev.(runtime.TurnStartedEvent)
				return ok
			})
			if err := trBusy.Detach(); err != nil {
				t.Fatalf("Detach mid-turn: %v", err)
			}
			rem := DrainAll(t, ctx, rBusy.Events())
			if len(rem) == 0 {
				t.Fatalf("mid-turn Detach closed Events() without SessionClosedEvent")
			}
			for _, ev := range rem {
				switch ev.(type) {
				case runtime.TurnEndedEvent, runtime.ToolCompletedEvent, runtime.InteractionClosedEvent:
					t.Errorf("mid-turn Detach without StreamExit emitted synthetic settlement %T; agent may still be running in holder", ev)
				}
			}
			lastBusy, ok := rem[len(rem)-1].(runtime.SessionClosedEvent)
			if !ok || lastBusy.Reason != runtime.CloseDetached {
				t.Fatalf("mid-turn Detach final event = %#v, want SessionClosedEvent{Reason: %q}", rem[len(rem)-1], runtime.CloseDetached)
			}
		}
	})

	t.Run("10_DaemonRestartAttach", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), cfg.timeout())
		defer cancel()
		if cfg.DaemonRestartAttach == nil {
			t.Fatal("SuiteConfig.DaemonRestartAttach is required")
		}

		// Stage PushSecondHalf frames once so we can verify:
		//   1. Every frame produces a covering CheckpointEvent.
		//   2. Attaching from ANY intermediate CheckpointEvent (even after later
		//      frames have been pushed into the transport and buffered in Events(),
		//      and both with exact ResumeFrom(LastSeq) and pre-Ack replay
		//      ResumeFrom(0)) produces the exact same semantic events as an
		//      uninterrupted run.
		//   3. Mid-line frame splitting + CheckpointEvent Attach loses/duplicates 0 events.
		//   4. Pending interactions survive Detach -> Attach and accept Respond.
		ascProbe := cfg.DaemonRestartAttach(t)
		var staged []runtime.Frame
		if ascProbe.PushSecondHalf != nil {
			staging := NewManualTransport()
			ascProbe.PushSecondHalf(staging)
			staged = staging.snapshotFrames()
			_ = staging.Detach()
		}

		// Step 1: uninterrupted reference run, verifying per-frame checkpoint coverage.
		var uninterrupted []runtime.Event
		turnEndCut := len(staged)
		{
			asc := cfg.DaemonRestartAttach(t)
			_, _, tr0, r0 := cfg.openScenario(t, ctx, asc.Scenario)
			if asc.TriggerStart != nil {
				if err := asc.TriggerStart(ctx, r0); err != nil {
					t.Fatalf("TriggerStart: %v", err)
				}
			} else {
				if _, err := r0.Send(ctx, runtime.TurnInput{Text: "before restart", When: runtime.WhenNowIfIdle}); err != nil {
					t.Fatalf("Send: %v", err)
				}
			}
			firstEvs := CollectUntil(t, ctx, r0.Events(), asc.ReadyToDetach)
			initTarget := tr0.LastSeq()
			cpInitEvs := CollectUntil(t, ctx, r0.Events(), func(ev runtime.Event) bool {
				cp, ok := ev.(runtime.CheckpointEvent)
				return ok && cp.State.LastSeq >= initTarget
			})
			fullEvs := append(firstEvs, cpInitEvs...)
			sawTurnEnd := false
			for i, f := range staged {
				seq := pushStagedFrame(tr0, f)
				frameEvs := CollectUntil(t, ctx, r0.Events(), func(ev runtime.Event) bool {
					cp, ok := ev.(runtime.CheckpointEvent)
					return ok && cp.State.LastSeq >= seq
				})
				for _, ev := range frameEvs {
					if _, ok := ev.(runtime.TurnEndedEvent); ok && !sawTurnEnd {
						sawTurnEnd = true
						turnEndCut = i
					}
				}
				fullEvs = append(fullEvs, frameEvs...)
			}
			if !sawTurnEnd {
				rest := CollectUntil(t, ctx, r0.Events(), func(ev runtime.Event) bool {
					_, ok := ev.(runtime.TurnEndedEvent)
					return ok
				})
				fullEvs = append(fullEvs, rest...)
				// The turn may end on a frame the adapter asked for after the staged ones
				// (a late-bound anchor fetched once the agent settled): its checkpoint
				// follows the TurnEndedEvent.
				endSeq := tr0.LastSeq()
				fullEvs = append(fullEvs, CollectUntil(t, ctx, r0.Events(), func(ev runtime.Event) bool {
					cp, ok := ev.(runtime.CheckpointEvent)
					return ok && cp.State.LastSeq >= endSeq
				})...)
			}
			assertMonotonicSeq(t, fullEvs, 0)
			assertTurnPairing(t, fullEvs)
			assertCheckpointsCover(t, fullEvs, tr0.LastSeq())
			uninterrupted = normalizeSemanticEvents(fullEvs)
		}

		// Step 2: Attach from multiple intermediate checkpoints (cut = 0 right after
		// ReadyToDetach, plus intermediate staged frames before TurnEndedEvent),
		// pushing remaining frames BEFORE Detach so r1's buffered Events() races
		// ahead of the consumed CheckpointEvent (reproducing the buffered-channel bug).
		cuts := []int{0}
		if turnEndCut > 0 {
			for i := 1; i <= turnEndCut && len(cuts) < 4; i++ {
				cuts = append(cuts, i)
			}
		}

		runFromCheckpoint := func(t *testing.T, cut int, replayBeforeLast bool) {
			t.Helper()
			subCtx, subCancel := context.WithTimeout(context.Background(), cfg.timeout())
			defer subCancel()

			asc := cfg.DaemonRestartAttach(t)
			ad, host, tr1, r1 := cfg.openScenario(t, subCtx, asc.Scenario)
			if asc.TriggerStart != nil {
				if err := asc.TriggerStart(subCtx, r1); err != nil {
					t.Fatalf("TriggerStart: %v", err)
				}
			} else {
				if _, err := r1.Send(subCtx, runtime.TurnInput{Text: "before restart", When: runtime.WhenNowIfIdle}); err != nil {
					t.Fatalf("Send: %v", err)
				}
			}

			beforeCP := CollectUntil(t, subCtx, r1.Events(), asc.ReadyToDetach)
			initTarget := tr1.LastSeq()
			cpEvs := CollectUntil(t, subCtx, r1.Events(), func(ev runtime.Event) bool {
				cp, ok := ev.(runtime.CheckpointEvent)
				return ok && cp.State.LastSeq >= initTarget
			})
			beforeCP = append(beforeCP, cpEvs...)
			for i := 0; i < cut && i < len(staged); i++ {
				seq := pushStagedFrame(tr1, staged[i])
				evBatch := CollectUntil(t, subCtx, r1.Events(), func(ev runtime.Event) bool {
					cp, ok := ev.(runtime.CheckpointEvent)
					return ok && cp.State.LastSeq >= seq
				})
				beforeCP = append(beforeCP, evBatch...)
			}
			seqAtCP := assertMonotonicSeq(t, beforeCP, 0)
			cp := beforeCP[len(beforeCP)-1].(runtime.CheckpointEvent)
			if cp.State.HolderID == "" {
				t.Fatalf("CheckpointEvent.State.HolderID is empty before Detach")
			}
			if cp.State.LastSeq == 0 {
				t.Fatalf("CheckpointEvent.State.LastSeq is 0 before Detach")
			}

			// The old runner advances beyond the saved checkpoint before Detach.
			// Discard those events here: the new runner must replay them from disk.
			for _, f := range staged[cut:] {
				pushStagedFrame(tr1, f)
			}
			if cut < len(staged) {
				waitForCheckpoint(t, subCtx, r1, tr1.LastSeq())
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

			resumeSeq := cp.State.LastSeq
			if replayBeforeLast {
				resumeSeq = 0 // The holder may replay the entire unacknowledged prefix.
			}
			tr2 := tr1.ResumeFrom(resumeSeq)
			t.Cleanup(func() {
				_ = tr2.Detach()
				if calls := tr2.AckCalls(); len(calls) > 0 {
					t.Errorf("adapter called Transport.Ack(%v) after Attach; Ack is owned exclusively by RuntimeEnv (H4)", calls)
				}
			})
			r2, err := ad.Attach(subCtx, host, tr2, cp.State)
			if err != nil {
				t.Fatalf("Adapter.Attach: %v", err)
			}
			afterAttach := CollectUntil(t, subCtx, r2.Events(), func(ev runtime.Event) bool {
				_, ok := ev.(runtime.TurnEndedEvent)
				return ok
			})
			finalSeq := tr2.LastSeq()
			afterCP := CollectUntil(t, subCtx, r2.Events(), func(ev runtime.Event) bool {
				cp2, ok := ev.(runtime.CheckpointEvent)
				return ok && cp2.State.LastSeq >= finalSeq
			})
			afterAttach = append(afterAttach, afterCP...)
			assertMonotonicSeq(t, afterAttach, seqAtCP)
			assertCheckpointsCover(t, afterAttach, finalSeq)

			combined := normalizeSemanticEvents(append(append([]runtime.Event(nil), beforeCP...), afterAttach...))
			if !reflect.DeepEqual(combined, uninterrupted) {
				t.Fatalf("Attach at checkpoint cut=%d (replay=%v) diverged from uninterrupted run:\ngot:  %#v\nwant: %#v", cut, replayBeforeLast, combined, uninterrupted)
			}
		}

		for _, cut := range cuts {
			t.Run(fmt.Sprintf("checkpoint_cut_%d", cut), func(t *testing.T) {
				runFromCheckpoint(t, cut, false)
				if cut > 0 {
					runFromCheckpoint(t, cut, true)
				}
			})
		}
		t.Run("duplicate_holder_frames", func(t *testing.T) {
			runFromCheckpoint(t, 0, true)
		})

		// Find a stdout frame containing a multi-byte UTF-8 rune before '\n' so
		// both checkpoint_cut_utf8 and mid_line_split cut strictly inside a UTF-8 sequence.
		utf8SplitIdx := -1
		utf8SplitAt := -1
		for i, f := range staged {
			if f.Stream != runtime.StreamStdout {
				continue
			}
			if pos, ok := findMidUTF8Split(f.Data); ok {
				utf8SplitIdx = i
				utf8SplitAt = pos
				break
			}
		}

		// Step 2b (v3 #5): checkpoint_cut_utf8 splits right inside a multi-byte UTF-8
		// rune, waits for its CheckpointEvent, pushes remaining chunked frames BEFORE
		// Detach (buffered-channel race + mid-UTF-8 split), then Attaches with and
		// without pre-Ack frame replay.
		t.Run("checkpoint_cut_utf8", func(t *testing.T) {
			if utf8SplitIdx < 0 {
				t.Fatalf("DaemonRestartAttach.PushSecondHalf must include at least one multi-byte UTF-8 character in a stdout frame so checkpoint_cut_utf8 and mid_line_split verify mid-rune byte buffering")
			}
			runUTF8Cut := func(replayBeforeLast bool) {
				subCtx, subCancel := context.WithTimeout(context.Background(), cfg.timeout())
				defer subCancel()

				asc := cfg.DaemonRestartAttach(t)
				ad, host, tr1, r1 := cfg.openScenario(t, subCtx, asc.Scenario)
				if asc.TriggerStart != nil {
					if err := asc.TriggerStart(subCtx, r1); err != nil {
						t.Fatalf("TriggerStart: %v", err)
					}
				} else {
					if _, err := r1.Send(subCtx, runtime.TurnInput{Text: "before restart", When: runtime.WhenNowIfIdle}); err != nil {
						t.Fatalf("Send: %v", err)
					}
				}
				beforeCP := CollectUntil(t, subCtx, r1.Events(), asc.ReadyToDetach)
				initTarget := tr1.LastSeq()
				cpInitEvs := CollectUntil(t, subCtx, r1.Events(), func(ev runtime.Event) bool {
					cp, ok := ev.(runtime.CheckpointEvent)
					return ok && cp.State.LastSeq >= initTarget
				})
				beforeCP = append(beforeCP, cpInitEvs...)
				for i := 0; i < utf8SplitIdx; i++ {
					seq := pushStagedFrame(tr1, staged[i])
					evBatch := CollectUntil(t, subCtx, r1.Events(), func(ev runtime.Event) bool {
						cp, ok := ev.(runtime.CheckpointEvent)
						return ok && cp.State.LastSeq >= seq
					})
					beforeCP = append(beforeCP, evBatch...)
				}

				target := staged[utf8SplitIdx].Data
				halfA := target[:utf8SplitAt]
				halfB := target[utf8SplitAt:]
				seqHalfA := tr1.PushStdout(halfA)
				cpHalfEvs := CollectUntil(t, subCtx, r1.Events(), func(ev runtime.Event) bool {
					cp, ok := ev.(runtime.CheckpointEvent)
					return ok && cp.State.LastSeq >= seqHalfA
				})
				beforeCP = append(beforeCP, cpHalfEvs...)
				seqAtCP := assertMonotonicSeq(t, beforeCP, 0)
				cp := beforeCP[len(beforeCP)-1].(runtime.CheckpointEvent)
				warnOversizedCheckpoint(t, cp)

				// Let the old runner consume the remaining chunks. Attach still uses
				// the saved checkpoint from the middle of the UTF-8 rune.
				tr1.SetMaxFrameBytes(5)
				tr1.PushStdout(halfB)
				for _, f := range staged[utf8SplitIdx+1:] {
					pushStagedFrame(tr1, f)
				}
				waitForCheckpoint(t, subCtx, r1, tr1.LastSeq())

				if err := tr1.Detach(); err != nil {
					t.Fatalf("Detach at UTF-8 checkpoint cut: %v", err)
				}
				if tr1.StdinClosed() {
					t.Fatalf("Detach must NEVER call CloseStdin")
				}

				resumeSeq := cp.State.LastSeq
				if replayBeforeLast && resumeSeq > 0 {
					resumeSeq--
				}
				tr2 := tr1.ResumeFrom(resumeSeq)
				t.Cleanup(func() {
					_ = tr2.Detach()
					if calls := tr2.AckCalls(); len(calls) > 0 {
						t.Errorf("adapter called Transport.Ack(%v) after UTF-8 checkpoint Attach", calls)
					}
				})
				r2, err := ad.Attach(subCtx, host, tr2, cp.State)
				if err != nil {
					t.Fatalf("Adapter.Attach at UTF-8 checkpoint cut: %v", err)
				}
				afterAttach := CollectUntil(t, subCtx, r2.Events(), func(ev runtime.Event) bool {
					_, ok := ev.(runtime.TurnEndedEvent)
					return ok
				})
				finalSeq := tr2.LastSeq()
				afterCP := CollectUntil(t, subCtx, r2.Events(), func(ev runtime.Event) bool {
					cp2, ok := ev.(runtime.CheckpointEvent)
					return ok && cp2.State.LastSeq >= finalSeq
				})
				afterAttach = append(afterAttach, afterCP...)
				assertMonotonicSeq(t, afterAttach, seqAtCP)
				assertCheckpointsCover(t, afterAttach, finalSeq)
				combined := normalizeSemanticEvents(append(append([]runtime.Event(nil), beforeCP...), afterAttach...))
				if !reflect.DeepEqual(combined, uninterrupted) {
					t.Fatalf("Attach across UTF-8 checkpoint cut (replay=%v) diverged from uninterrupted run:\ngot:  %#v\nwant: %#v", replayBeforeLast, combined, uninterrupted)
				}
			}
			runUTF8Cut(false)
			runUTF8Cut(true)
		})

		// Step 3: Mid-line frame split test (Pitfall #2 + A1 + v3 #5): split a second-half
		// JSON line right inside a multi-byte UTF-8 rune across two frames, wait for
		// CheckpointEvent covering the half-line frame on Events(), Detach, Attach from
		// that CheckpointEvent.State, and deliver the chunked second half.
		t.Run("mid_line_split", func(t *testing.T) {
			subCtx, subCancel := context.WithTimeout(context.Background(), cfg.timeout())
			defer subCancel()

			if utf8SplitIdx < 0 {
				t.Fatalf("DaemonRestartAttach.PushSecondHalf must include at least one multi-byte UTF-8 character in a stdout frame so mid_line_split verifies mid-rune byte buffering (store partial line as []byte, not string)")
			}
			splitIdx := utf8SplitIdx
			splitAt := utf8SplitAt

			runMidLine := func(replayHalf bool) []runtime.Event {
				asc := cfg.DaemonRestartAttach(t)
				ad, host, tr1, r1 := cfg.openScenario(t, subCtx, asc.Scenario)
				if asc.TriggerStart != nil {
					if err := asc.TriggerStart(subCtx, r1); err != nil {
						t.Fatalf("TriggerStart: %v", err)
					}
				} else {
					if _, err := r1.Send(subCtx, runtime.TurnInput{Text: "before restart", When: runtime.WhenNowIfIdle}); err != nil {
						t.Fatalf("Send: %v", err)
					}
				}
				beforeCP := CollectUntil(t, subCtx, r1.Events(), asc.ReadyToDetach)
				for _, f := range staged[:splitIdx] {
					seq := pushStagedFrame(tr1, f)
					evBatch := CollectUntil(t, subCtx, r1.Events(), func(ev runtime.Event) bool {
						cp, ok := ev.(runtime.CheckpointEvent)
						return ok && cp.State.LastSeq >= seq
					})
					beforeCP = append(beforeCP, evBatch...)
				}

				target := staged[splitIdx].Data
				halfA := target[:splitAt]
				halfB := target[splitAt:]
				seqHalfA := tr1.PushStdout(halfA)

				// Wait for the CheckpointEvent covering the partial-line frame right on Events().
				cpHalfEvs := CollectUntil(t, subCtx, r1.Events(), func(ev runtime.Event) bool {
					cp, ok := ev.(runtime.CheckpointEvent)
					return ok && cp.State.LastSeq >= seqHalfA
				})
				beforeCP = append(beforeCP, cpHalfEvs...)
				seqAtCP := assertMonotonicSeq(t, beforeCP, 0)
				cp := beforeCP[len(beforeCP)-1].(runtime.CheckpointEvent)
				warnOversizedCheckpoint(t, cp)

				if err := tr1.Detach(); err != nil {
					t.Fatalf("Detach at mid-line split: %v", err)
				}
				if tr1.StdinClosed() {
					t.Fatalf("Detach must NEVER call CloseStdin")
				}

				resumeSeq := cp.State.LastSeq
				if replayHalf && resumeSeq > 0 {
					resumeSeq--
				}
				tr2 := tr1.ResumeFrom(resumeSeq)
				t.Cleanup(func() {
					_ = tr2.Detach()
					if calls := tr2.AckCalls(); len(calls) > 0 {
						t.Errorf("adapter called Transport.Ack(%v) after mid-line Attach", calls)
					}
				})
				r2, err := ad.Attach(subCtx, host, tr2, cp.State)
				if err != nil {
					t.Fatalf("Adapter.Attach at mid-line split: %v", err)
				}
				// Deliver the completing half of the split line plus remaining frames
				// chunked across arbitrary byte boundaries (including additional mid-UTF-8 cuts).
				tr2.SetMaxFrameBytes(5)
				tr2.PushStdout(halfB)
				for _, f := range staged[splitIdx+1:] {
					pushStagedFrame(tr2, f)
				}

				afterAttach := CollectUntil(t, subCtx, r2.Events(), func(ev runtime.Event) bool {
					_, ok := ev.(runtime.TurnEndedEvent)
					return ok
				})
				finalSeq := tr2.LastSeq()
				afterCP := CollectUntil(t, subCtx, r2.Events(), func(ev runtime.Event) bool {
					cp2, ok := ev.(runtime.CheckpointEvent)
					return ok && cp2.State.LastSeq >= finalSeq
				})
				afterAttach = append(afterAttach, afterCP...)
				assertMonotonicSeq(t, afterAttach, seqAtCP)
				assertCheckpointsCover(t, afterAttach, finalSeq)
				return normalizeSemanticEvents(append(append([]runtime.Event(nil), beforeCP...), afterAttach...))
			}

			if got := runMidLine(false); !reflect.DeepEqual(got, uninterrupted) {
				t.Fatalf("Attach across mid-line UTF-8 frame split diverged from uninterrupted run:\ngot:  %#v\nwant: %#v", got, uninterrupted)
			}
			if got := runMidLine(true); !reflect.DeepEqual(got, uninterrupted) {
				t.Fatalf("Attach across mid-line UTF-8 frame split (with replayed half-line frame) diverged from uninterrupted run:\ngot:  %#v\nwant: %#v", got, uninterrupted)
			}
		})

		// Step 4 (A2 + v3 #2): Pending interactions MUST survive Detach -> Attach (stored
		// with native response handles in AdapterState, re-emitted on Attach with
		// the exact same deterministic ID, and answerable via Respond), AND after
		// Respond succeeds, a post-Respond CheckpointEvent MUST be emitted so a
		// subsequent Attach does NOT re-emit the resolved card.
		t.Run("pending_interaction_attach", func(t *testing.T) {
			if len(cfg.Interactions) == 0 {
				t.Skip("adapter defines no interaction scenarios")
			}
			for _, isc := range cfg.Interactions {
				t.Run(string(isc.Kind)+"/"+isc.Name, func(t *testing.T) {
					subCtx, subCancel := context.WithTimeout(context.Background(), cfg.timeout())
					defer subCancel()

					ad, host, tr1, r1 := cfg.openScenario(t, subCtx, isc.Build(t, "holder-ix-restart"))
					openEvs := CollectUntil(t, subCtx, r1.Events(), func(ev runtime.Event) bool {
						_, ok := ev.(runtime.InteractionOpenedEvent)
						return ok
					})
					opened1 := openEvs[len(openEvs)-1].(runtime.InteractionOpenedEvent)
					cpEvs := CollectUntil(t, subCtx, r1.Events(), func(ev runtime.Event) bool {
						_, ok := ev.(runtime.CheckpointEvent)
						return ok
					})
					cp := cpEvs[len(cpEvs)-1].(runtime.CheckpointEvent)
					warnOversizedCheckpoint(t, cp)
					if cp.State.HolderID == "" || cp.State.LastSeq == 0 {
						t.Fatalf("invalid checkpoint after InteractionOpenedEvent: %+v", cp.State)
					}

					if err := tr1.Detach(); err != nil {
						t.Fatalf("Detach with pending interaction: %v", err)
					}
					if tr1.StdinClosed() {
						t.Fatalf("Detach must NEVER call CloseStdin")
					}

					tr2 := tr1.ResumeFrom(cp.State.LastSeq)
					t.Cleanup(func() {
						_ = tr2.Detach()
						if calls := tr2.AckCalls(); len(calls) > 0 {
							t.Errorf("adapter called Transport.Ack(%v) after pending-interaction Attach", calls)
						}
					})
					r2, err := ad.Attach(subCtx, host, tr2, cp.State)
					if err != nil {
						t.Fatalf("Attach with pending interaction: %v", err)
					}
					if ok, _ := r2.CanIdleRelease(); ok {
						t.Errorf("CanIdleRelease() = true after Attach while interaction %q is still pending", opened1.ID)
					}

					reopenEvs := CollectUntil(t, subCtx, r2.Events(), func(ev runtime.Event) bool {
						_, ok := ev.(runtime.InteractionOpenedEvent)
						return ok
					})
					opened2 := reopenEvs[len(reopenEvs)-1].(runtime.InteractionOpenedEvent)
					if opened2.ID != opened1.ID {
						t.Fatalf("re-emitted InteractionOpenedEvent.ID = %q, want %q", opened2.ID, opened1.ID)
					}
					if opened2.Kind != opened1.Kind {
						t.Fatalf("re-emitted InteractionOpenedEvent.Kind = %q, want %q", opened2.Kind, opened1.Kind)
					}
					if opened2.NativeRequestID != opened1.NativeRequestID {
						t.Fatalf("re-emitted InteractionOpenedEvent.NativeRequestID = %q, want %q", opened2.NativeRequestID, opened1.NativeRequestID)
					}

					tr2.ResetWrites()
					res := isc.Resolution(opened2)
					if err := r2.Respond(subCtx, opened2.ID, res); err != nil {
						t.Fatalf("Respond after Attach: %v", err)
					}
					writes := tr2.WriteLines()
					if len(writes) == 0 {
						t.Fatalf("Respond after Attach wrote nothing to transport")
					}
					if isc.VerifyWrite != nil {
						isc.VerifyWrite(t, writes, opened2)
					} else if isc.Kind == runtime.InteractionPermission && res.Permission != nil && res.Permission.OptionID != "" {
						if !strings.Contains(strings.Join(writes, "\n"), res.Permission.OptionID) {
							t.Errorf("Respond after Attach writes %v did not include OptionID %q", writes, res.Permission.OptionID)
						}
					}

					closedEvs := CollectUntil(t, subCtx, r2.Events(), func(ev runtime.Event) bool {
						cl, ok := ev.(runtime.InteractionClosedEvent)
						return ok && cl.ID == opened2.ID
					})
					if cl := closedEvs[len(closedEvs)-1].(runtime.InteractionClosedEvent); cl.Reason != runtime.IxResolved {
						t.Errorf("InteractionClosedEvent.Reason after Attach = %q, want %q", cl.Reason, runtime.IxResolved)
					}
					if err := r2.Respond(subCtx, opened2.ID, res); !errors.Is(err, runtime.ErrInteractionExpired) {
						t.Errorf("duplicate Respond after Attach err = %v, want ErrInteractionExpired", err)
					}

					// v3 #2: Respond mutated AdapterState off-frame and MUST emit a post-write
					// CheckpointEvent; Attaching from that checkpoint MUST NOT re-emit the card.
					postCPs := CollectUntil(t, subCtx, r2.Events(), func(ev runtime.Event) bool {
						_, ok := ev.(runtime.CheckpointEvent)
						return ok
					})
					cpResolved := postCPs[len(postCPs)-1].(runtime.CheckpointEvent)
					warnOversizedCheckpoint(t, cpResolved)

					if err := tr2.Detach(); err != nil {
						t.Fatalf("Detach after Respond: %v", err)
					}
					tr3 := tr2.ResumeFrom(cpResolved.State.LastSeq)
					t.Cleanup(func() {
						_ = tr3.Detach()
						if calls := tr3.AckCalls(); len(calls) > 0 {
							t.Errorf("adapter called Transport.Ack(%v) after post-Respond Attach", calls)
						}
					})
					r3, err := ad.Attach(subCtx, host, tr3, cpResolved.State)
					if err != nil {
						t.Fatalf("Attach from post-Respond checkpoint: %v", err)
					}
					tr3.ResetWrites()
					if err := r3.Respond(subCtx, opened2.ID, res); !errors.Is(err, runtime.ErrInteractionExpired) {
						t.Errorf("Respond on already-resolved interaction after Attach: err = %v, want ErrInteractionExpired", err)
					}
					if ws := tr3.Writes(); len(ws) != 0 {
						t.Errorf("Respond on already-resolved interaction after Attach wrote %d frames", len(ws))
					}
					if err := tr3.Detach(); err != nil {
						t.Fatalf("Detach r3: %v", err)
					}
					rem3 := DrainAll(t, subCtx, r3.Events())
					for _, ev := range rem3 {
						if reopened, ok := ev.(runtime.InteractionOpenedEvent); ok && reopened.ID == opened2.ID {
							t.Errorf("resolved interaction %q was re-emitted after Attach from post-Respond checkpoint", opened2.ID)
						}
					}
					if len(rem3) == 0 {
						t.Fatalf("Detach on r3 closed Events() without SessionClosedEvent")
					}
					if last3, ok := rem3[len(rem3)-1].(runtime.SessionClosedEvent); !ok || last3.Reason != runtime.CloseDetached {
						t.Errorf("r3 final event = %#v, want SessionClosedEvent{Reason: %q}", rem3[len(rem3)-1], runtime.CloseDetached)
					}
				})
			}
		})

		// Step 5 (v3 #3): Already-exited Attach. If the daemon crashed after persisting
		// the final CheckpointEvent covering StreamExit and before calling Ack, the
		// holder replays StreamExit (<= LastSeq, skipped) and closes Frames(). Attach
		// MUST emit SessionClosedEvent with the original CloseReason directly (NOT
		// CloseDetached and WITHOUT re-running tool/interaction/turn settlement).
		t.Run("already_exited_attach", func(t *testing.T) {
			if cfg.CrashSettlement == nil {
				t.Skip("SuiteConfig.CrashSettlement is nil")
			}
			runAlreadyExited := func(t *testing.T, replayExitFrame bool) {
				subCtx, subCancel := context.WithTimeout(context.Background(), cfg.timeout())
				defer subCancel()

				ad, host, tr1, r1 := cfg.openScenario(t, subCtx, cfg.CrashSettlement(t))
				evs := DrainAll(t, subCtx, r1.Events())
				if len(evs) < 2 {
					t.Fatalf("CrashSettlement emitted too few events: %v", eventTypes(evs))
				}
				origClosed, ok := evs[len(evs)-1].(runtime.SessionClosedEvent)
				if !ok {
					t.Fatalf("CrashSettlement final event was %T, want SessionClosedEvent", evs[len(evs)-1])
				}
				var finalCP *runtime.CheckpointEvent
				for i := len(evs) - 2; i >= 0; i-- {
					if cp, isCP := evs[i].(runtime.CheckpointEvent); isCP {
						cpCopy := cp
						finalCP = &cpCopy
						break
					}
				}
				if finalCP == nil {
					t.Fatalf("CrashSettlement emitted no CheckpointEvent before SessionClosedEvent")
				}
				warnOversizedCheckpoint(t, *finalCP)

				resumeSeq := finalCP.State.LastSeq
				if replayExitFrame && resumeSeq > 0 {
					resumeSeq--
				}
				tr2 := tr1.ResumeFrom(resumeSeq)
				t.Cleanup(func() {
					_ = tr2.Detach()
					if calls := tr2.AckCalls(); len(calls) > 0 {
						t.Errorf("adapter called Transport.Ack(%v) during already-exited Attach", calls)
					}
				})
				r2, err := ad.Attach(subCtx, host, tr2, finalCP.State)
				if err != nil {
					t.Fatalf("Attach from already-exited checkpoint: %v", err)
				}
				reEvs := DrainAll(t, subCtx, r2.Events())
				if len(reEvs) == 0 {
					t.Fatalf("already-exited Attach closed Events() without emitting SessionClosedEvent")
				}
				for _, ev := range reEvs {
					switch ev.(type) {
					case runtime.ToolStartedEvent, runtime.ToolCompletedEvent,
						runtime.InteractionOpenedEvent, runtime.InteractionClosedEvent,
						runtime.TurnStartedEvent, runtime.TurnEndedEvent:
						t.Errorf("already-exited Attach re-emitted settlement event %T; must emit only SessionClosedEvent directly", ev)
					}
				}
				reClosed, ok := reEvs[len(reEvs)-1].(runtime.SessionClosedEvent)
				if !ok {
					t.Fatalf("already-exited Attach final event = %T, want SessionClosedEvent", reEvs[len(reEvs)-1])
				}
				if reClosed.Reason != origClosed.Reason {
					t.Fatalf("already-exited Attach SessionClosedEvent.Reason = %q, want %q (must not report %q)",
						reClosed.Reason, origClosed.Reason, runtime.CloseDetached)
				}
			}
			t.Run("replay_exit_frame", func(t *testing.T) { runAlreadyExited(t, true) })
			t.Run("empty_after_exit", func(t *testing.T) { runAlreadyExited(t, false) })
		})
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
			if iw.WaitIdleCheckpoint {
				waitForCheckpoint(t, ctx, r, tr.LastSeq())
			}
		}
		if r.Caps().IdleRelease {
			if ok, reason := r.CanIdleRelease(); !ok {
				t.Fatalf("CanIdleRelease() = (false, %q) when idle and Caps.IdleRelease=true", reason)
			}
		} else {
			if ok, _ := r.CanIdleRelease(); ok {
				t.Fatalf("CanIdleRelease() = true when Caps.IdleRelease=false")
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
		// Passive discovery MUST NOT call Host.Spawn (no holder), while Host.RunOnce
		// and short-lived Host.Exec bidirectional queries are allowed.
		if n := host.SpawnCount(); n != 0 {
			t.Fatalf("passive discovery called Host.Spawn %d times, want 0 (use Host.RunOnce or Host.Exec instead)", n)
		}
		passiveAmbient := host.AmbientEnvCopy()
		passiveBase := host.BaseEnv()
		if passiveBase["HOME"] == "" && passiveBase["USERPROFILE"] == "" {
			t.Errorf("Host.BaseEnv() must include HOME (or USERPROFILE on Windows) for passive native-store discovery")
		}
		for i, execCall := range host.ExecCalls() {
			checkSpecEnvIsolation(t, fmt.Sprintf("passive Exec[%d]", i), execCall.Spec, execCall.MergedEnv, passiveAmbient, passiveBase)
			if execCall.Stream != nil {
				if !execCall.Stream.Closed() {
					t.Errorf("passive Exec[%d] did not close ExecStream before returning", i)
				}
				if errs := execCall.Stream.StrictErrors(); len(errs) > 0 {
					t.Errorf("passive Exec[%d] strict replay errors: %v", i, errs)
				}
			}
		}

		sc := cfg.BasicTurn(t)
		_, spawnHost, _, _ := cfg.openScenario(t, ctx, sc)
		call, ok := spawnHost.LastSpawn()
		if !ok {
			t.Fatalf("Open did not call Host.Spawn")
		}
		checkSpecEnvIsolation(t, "Spawn", call.Spec, call.MergedEnv, spawnHost.AmbientEnvCopy(), spawnHost.BaseEnv())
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

		pe := protocol.RuntimeEnvCapsToProto(caps)
		if !pe.GetQueueAfterTurn() || !pe.GetWithdrawQueued() || !pe.GetClearQueue() ||
			pe.GetQueueSendNow() != caps.Steer || pe.GetBusyDefault() != protocol.BusyDefaultAfterTurn {
			t.Errorf("RuntimeEnvCapsToProto queue defaults mismatch: %+v", pe)
		}
		if backEff := protocol.CapsFromProto(pe); !reflect.DeepEqual(backEff, caps) {
			t.Errorf("CapsFromProto(RuntimeEnvCapsToProto(caps)) mismatch:\ngot:  %+v\nwant: %+v", backEff, caps)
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
		if (caps.StopSingleTask || caps.StopAllTasks) && !caps.BackgroundTasks {
			t.Errorf("StopSingleTask=%v / StopAllTasks=%v require Caps.BackgroundTasks=true", caps.StopSingleTask, caps.StopAllTasks)
		}
		if caps.WatchdogTimeout < 0 {
			t.Errorf("Caps.WatchdogTimeout=%v must be non-negative", caps.WatchdogTimeout)
		}

		actions := protocol.CapsToActions(caps)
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

		rtActions := protocol.RuntimeEnvCapsToActions(caps)
		if caps.Steer != slices.Contains(rtActions, protocol.ActionQueueSendNow) {
			t.Errorf("RuntimeEnvCapsToActions mismatch for QueueSendNow (Steer=%v)", caps.Steer)
		}
		if !slices.Contains(rtActions, protocol.ActionQueueWithdraw) {
			t.Errorf("RuntimeEnvCapsToActions missing ActionQueueWithdraw")
		}
	})

	t.Run("14_TurnIDUniquenessAndLateAnchor", func(t *testing.T) {
		t.Run("turn_id_uniqueness", func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), cfg.timeout())
			defer cancel()
			if cfg.TurnIDUniqueness == nil {
				t.Fatal("SuiteConfig.TurnIDUniqueness is required (covers cross-process, resume, and restart Attach TurnID uniqueness)")
			}
			sc := cfg.TurnIDUniqueness(t)
			prompts1 := sc.Prompts1
			if len(prompts1) == 0 {
				prompts1 = []string{"turn 1", "turn 2"}
			}
			prompts2 := sc.Prompts2
			if len(prompts2) == 0 {
				prompts2 = []string{"turn after resume"}
			}

			seen := map[string]string{}
			recordTurnIDs := func(t *testing.T, phase string, evs []runtime.Event) int {
				t.Helper()
				count := 0
				for _, ev := range evs {
					ts, ok := ev.(runtime.TurnStartedEvent)
					if !ok {
						continue
					}
					count++
					id := ts.Meta().TurnID
					if id == "" {
						t.Errorf("%s: TurnStartedEvent emitted empty EventMeta.TurnID", phase)
						continue
					}
					if prev, dup := seen[id]; dup {
						t.Errorf("TurnID collision %q between %s and %s (TurnID must be unique across turns, restart Attach, and cross-process resume)", id, prev, phase)
						continue
					}
					seen[id] = phase
				}
				return count
			}

			// 1. Multiple turns inside initial process.
			ad, host, tr1, r1 := cfg.openScenario(t, ctx, sc.Process1)
			var lastCP *runtime.CheckpointEvent
			var prevSeq uint64
			for i, prompt := range prompts1 {
				if _, err := r1.Send(ctx, runtime.TurnInput{
					Text:        prompt,
					When:        runtime.WhenNowIfIdle,
					ClientMsgID: fmt.Sprintf("uniq-p1-%d", i+1),
				}); err != nil {
					t.Fatalf("process1 Send[%d]: %v", i, err)
				}
				evs := CollectUntil(t, ctx, r1.Events(), func(ev runtime.Event) bool {
					_, ok := ev.(runtime.TurnEndedEvent)
					return ok
				})
				targetSeq := tr1.LastSeq()
				cpEvs := CollectUntil(t, ctx, r1.Events(), func(ev runtime.Event) bool {
					cp, ok := ev.(runtime.CheckpointEvent)
					return ok && cp.State.LastSeq >= targetSeq
				})
				evs = append(evs, cpEvs...)
				prevSeq = assertMonotonicSeq(t, evs, prevSeq)
				assertTurnPairing(t, evs)
				if n := recordTurnIDs(t, fmt.Sprintf("process1/turn_%d", i+1), evs); n == 0 {
					t.Fatalf("process1/turn_%d emitted no TurnStartedEvent", i+1)
				}
				cp := evs[len(evs)-1].(runtime.CheckpointEvent)
				lastCP = &cp
			}

			// 2. Detach -> Attach on the same holder and run an additional turn.
			if sc.AttachNextTurn == nil {
				t.Fatal("TurnIDUniquenessScenario.AttachNextTurn is required to verify TurnID uniqueness across restart Attach")
			}
			if lastCP == nil {
				t.Fatal("process1 produced no CheckpointEvent before Detach")
			}
			if err := tr1.Detach(); err != nil {
				t.Fatalf("Detach before Attach turn uniqueness check: %v", err)
			}
			trAttach := tr1.ResumeFrom(lastCP.State.LastSeq)
			t.Cleanup(func() {
				_ = trAttach.Detach()
				if calls := trAttach.AckCalls(); len(calls) > 0 {
					t.Errorf("adapter called Transport.Ack(%v) during TurnID uniqueness Attach", calls)
				}
			})
			rAttach, err := ad.Attach(ctx, host, trAttach, lastCP.State)
			if err != nil {
				t.Fatalf("Attach for TurnID uniqueness check: %v", err)
			}
			if err := sc.AttachNextTurn(ctx, rAttach, trAttach); err != nil {
				t.Fatalf("AttachNextTurn: %v", err)
			}
			attachEvs := CollectUntil(t, ctx, rAttach.Events(), func(ev runtime.Event) bool {
				_, ok := ev.(runtime.TurnEndedEvent)
				return ok
			})
			assertMonotonicSeq(t, attachEvs, prevSeq)
			assertTurnPairing(t, attachEvs)
			if n := recordTurnIDs(t, "restart_attach", attachEvs); n == 0 {
				t.Fatalf("AttachNextTurn emitted no TurnStartedEvent")
			}

			// 3. Cross-process resume in a fresh holder.
			_, _, _, rResumed := cfg.openScenario(t, ctx, sc.ResumedProcess)
			var resumedSeq uint64
			for i, prompt := range prompts2 {
				if _, err := rResumed.Send(ctx, runtime.TurnInput{
					Text:        prompt,
					When:        runtime.WhenNowIfIdle,
					ClientMsgID: fmt.Sprintf("uniq-resume-%d", i+1),
				}); err != nil {
					t.Fatalf("resumed Send[%d]: %v", i, err)
				}
				evs := CollectUntil(t, ctx, rResumed.Events(), func(ev runtime.Event) bool {
					_, ok := ev.(runtime.TurnEndedEvent)
					return ok
				})
				resumedSeq = assertMonotonicSeq(t, evs, resumedSeq)
				assertTurnPairing(t, evs)
				if n := recordTurnIDs(t, fmt.Sprintf("resumed_process/turn_%d", i+1), evs); n == 0 {
					t.Fatalf("resumed_process/turn_%d emitted no TurnStartedEvent", i+1)
				}
			}
		})

		t.Run("late_bound_anchor", func(t *testing.T) {
			if cfg.LateBoundAnchor == nil {
				t.Skip("adapter binds NativeAnchor at turn start or has no late-bound anchor")
			}
			ctx, cancel := context.WithTimeout(context.Background(), cfg.timeout())
			defer cancel()

			lsc := cfg.LateBoundAnchor(t)
			_, _, tr, r := cfg.openScenario(t, ctx, lsc.Scenario)
			if lsc.Trigger != nil {
				if err := lsc.Trigger(ctx, r); err != nil {
					t.Fatalf("LateBoundAnchor.Trigger: %v", err)
				}
			} else {
				if _, err := r.Send(ctx, runtime.TurnInput{Text: "late anchor", When: runtime.WhenNowIfIdle, ClientMsgID: "late-anchor-1"}); err != nil {
					t.Fatalf("LateBoundAnchor Send: %v", err)
				}
			}
			evs := CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
				_, ok := ev.(runtime.TurnEndedEvent)
				return ok
			})
			targetSeq := tr.LastSeq()
			cpEvs := CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
				cp, ok := ev.(runtime.CheckpointEvent)
				return ok && cp.State.LastSeq >= targetSeq
			})
			evs = append(evs, cpEvs...)
			assertMonotonicSeq(t, evs, 0)
			assertTurnPairing(t, evs)
			assertCheckpointsCover(t, evs, targetSeq)

			var startEv *runtime.TurnStartedEvent
			var endEv *runtime.TurnEndedEvent
			for _, ev := range evs {
				switch e := ev.(type) {
				case runtime.TurnStartedEvent:
					cp := e
					startEv = &cp
				case runtime.TurnEndedEvent:
					cp := e
					endEv = &cp
				}
			}
			if startEv == nil || endEv == nil {
				t.Fatalf("late_bound_anchor missing start/end events: %v", eventTypes(evs))
			}
			if startEv.Meta().TurnID == "" {
				t.Errorf("TurnStartedEvent missing non-empty EventMeta.TurnID")
			}
			if startEv.NativeAnchor != "" {
				t.Errorf("late_bound_anchor expected empty TurnStartedEvent.NativeAnchor, got %q", startEv.NativeAnchor)
			}
			if endEv.NativeAnchor == "" {
				t.Errorf("TurnEndedEvent.NativeAnchor is empty; late-bound anchor was not populated")
			} else if lsc.WantAnchor != "" && endEv.NativeAnchor != lsc.WantAnchor {
				t.Errorf("TurnEndedEvent.NativeAnchor = %q, want %q", endEv.NativeAnchor, lsc.WantAnchor)
			}
		})
	})
}

func waitForCheckpoint(t *testing.T, ctx context.Context, r runtime.Runner, frame uint64) {
	t.Helper()
	t.Logf("waiting for checkpoint through holder frame %d", frame)
	CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
		cp, ok := ev.(runtime.CheckpointEvent)
		return ok && cp.State.LastSeq >= frame
	})
}

func checkRejectedSend(t *testing.T, ctx context.Context, r runtime.Runner, tr *ReplayTransport, input runtime.TurnInput) {
	t.Helper()
	before := stateAfterWriteRejection(t, r.State())
	tr.ResetWrites()
	rejected := errors.New("simulated transport write failure")
	tr.FailNextWrite(rejected)
	result, err := r.Send(ctx, input)
	if result != nil || !errors.Is(err, rejected) {
		t.Fatalf("Send after rejected input write = %+v, %v; want nil result and %v", result, err, rejected)
	}
	if writes := tr.WriteLines(); len(writes) != 0 {
		t.Errorf("rejected Send delivered writes: %q", writes)
	}
	after := stateAfterWriteRejection(t, r.State())
	if !reflect.DeepEqual(before, after) {
		t.Errorf("rejected Send changed runner state: before=%+v (%s), after=%+v (%s)",
			before, before.AdapterState, after, after.AdapterState)
	}
	for {
		select {
		case ev, ok := <-r.Events():
			if !ok {
				t.Fatal("rejected Send closed the runner")
			}
			switch e := ev.(type) {
			case runtime.QueueEvent, runtime.TurnStartedEvent, runtime.TurnEndedEvent:
				t.Errorf("rejected Send advanced delivery or turn: %+v", e)
			case runtime.CheckpointEvent:
				if e.State.ActiveTurnID != before.ActiveTurnID {
					t.Errorf("rejected Send checkpointed active turn %q, want %q", e.State.ActiveTurnID, before.ActiveTurnID)
				}
			}
		default:
			return
		}
	}
}

// Request counters and diagnostic event cursors may advance on write failure.
// The rest of the persisted state, including private pending inputs, must stay unchanged.
func stateAfterWriteRejection(t *testing.T, state runtime.RunnerState) runtime.RunnerState {
	t.Helper()
	if len(state.AdapterState) == 0 {
		return state
	}
	var adapter map[string]json.RawMessage
	if err := json.Unmarshal(state.AdapterState, &adapter); err != nil {
		t.Fatalf("invalid adapter checkpoint: %v", err)
	}
	for _, counter := range []string{"next_rpc", "next_rpc_id", "cmd_id", "event_seq", "next_event_seq"} {
		delete(adapter, counter)
	}
	state.AdapterState, _ = json.Marshal(adapter)
	return state
}

func pushStagedFrame(tr *ReplayTransport, f runtime.Frame) uint64 {
	switch f.Stream {
	case runtime.StreamStdout:
		return tr.PushStdout(f.Data)
	case runtime.StreamStderr:
		return tr.PushStderr(f.Data)
	case runtime.StreamExit:
		var ep runtime.ExitPayload
		_ = json.Unmarshal(f.Data, &ep)
		return tr.PushExit(ep.ExitCode, ep.Error)
	}
	return tr.LastSeq()
}

func assertTurnPairing(t *testing.T, evs []runtime.Event) {
	t.Helper()
	depth := 0
	for _, ev := range evs {
		switch ev.(type) {
		case runtime.TurnStartedEvent:
			depth++
			if depth > 1 {
				t.Errorf("nested TurnStartedEvent observed (depth=%d); Bonfire turns must pair 1-to-1", depth)
			}
		case runtime.TurnEndedEvent:
			depth--
			if depth < 0 {
				t.Errorf("orphan TurnEndedEvent without preceding TurnStartedEvent")
			}
		}
	}
	if depth != 0 {
		t.Errorf("unclosed TurnStartedEvent at end of sequence (depth=%d)", depth)
	}
}

func warnOversizedCheckpoint(t *testing.T, cp runtime.CheckpointEvent) {
	t.Helper()
	if n := len(cp.State.AdapterState); n > CheckpointSizeWarnBytes {
		t.Logf("WARNING: CheckpointEvent(seq=%d) AdapterState size %d bytes exceeds soft limit %d bytes (avoid embedding static model/command lists in AdapterState)",
			cp.State.LastSeq, n, CheckpointSizeWarnBytes)
	}
}

// findMidUTF8Split locates the first multi-byte UTF-8 rune before '\n' in data
// and returns an offset strictly inside that rune (offset = start + 1) so
// slicing data[:offset] ends with an incomplete UTF-8 byte sequence.
func findMidUTF8Split(data []byte) (int, bool) {
	limit := bytes.IndexByte(data, '\n')
	if limit < 0 {
		limit = len(data)
	}
	for i := 0; i < limit; {
		r, size := utf8.DecodeRune(data[i:limit])
		if r != utf8.RuneError && size >= 2 && i+1 < limit {
			return i + 1, true
		}
		if size <= 0 {
			i++
		} else {
			i += size
		}
	}
	return -1, false
}

func assertCheckpointsCover(t *testing.T, evs []runtime.Event, minLastSeq uint64) {
	t.Helper()
	var prev uint64
	var count int
	for _, ev := range evs {
		cp, ok := ev.(runtime.CheckpointEvent)
		if !ok {
			continue
		}
		count++
		warnOversizedCheckpoint(t, cp)
		if cp.State.HolderID == "" {
			t.Errorf("CheckpointEvent has empty State.HolderID: %+v", cp.State)
		}
		if cp.State.LastSeq < prev {
			t.Errorf("CheckpointEvent.State.LastSeq regressed: %d after %d", cp.State.LastSeq, prev)
		}
		prev = cp.State.LastSeq
	}
	if count == 0 {
		t.Errorf("expected at least one CheckpointEvent covering seq >= %d, saw 0", minLastSeq)
		return
	}
	if prev < minLastSeq {
		t.Errorf("highest CheckpointEvent.State.LastSeq = %d, want >= %d", prev, minLastSeq)
	}
}

func checkSpecEnvIsolation(t *testing.T, label string, spec runtime.LaunchSpec, merged, ambient, base map[string]string) {
	t.Helper()
	for k, v := range spec.Env {
		if isForbiddenAmbientEnv(k) {
			if orig, existed := ambient[k]; existed && orig == v {
				t.Errorf("%s: adapter re-injected forbidden ambient variable %q into LaunchSpec.Env", label, k)
			}
		}
	}
	for k := range merged {
		if _, explicitlySet := spec.Env[k]; explicitlySet {
			continue
		}
		if isForbiddenAmbientEnv(k) {
			t.Errorf("%s merged env leaked forbidden ambient variable %q", label, k)
		}
	}
	for k, want := range base {
		if _, overridden := spec.Env[k]; overridden {
			continue
		}
		if got := merged[k]; got != want {
			t.Errorf("%s merged env altered base variable %q: got %q, want %q", label, k, got, want)
		}
	}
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

// normalizeSemanticEvents strips framing-level CheckpointEvents, zeroes
// EventMeta.At and EventMeta.Seq, and canonicalizes distinct non-empty TurnIDs
// in order of first appearance ("<turn-1>", "<turn-2>", ...) so uninterrupted,
// arbitrary-checkpoint Attach, and chunked mid-line Attach streams can be
// compared for exact semantic equivalence even when adapters assign random
// 128-bit TurnIDs per run (while still catching a TurnID that changes or drops
// across Attach within the same run).
func normalizeSemanticEvents(evs []runtime.Event) []runtime.Event {
	out := make([]runtime.Event, 0, len(evs))
	turnMap := map[string]string{}
	mapTurnID := func(id string) string {
		if id == "" {
			return ""
		}
		if canon, ok := turnMap[id]; ok {
			return canon
		}
		canon := fmt.Sprintf("<turn-%d>", len(turnMap)+1)
		turnMap[id] = canon
		return canon
	}
	for _, ev := range evs {
		if _, isCP := ev.(runtime.CheckpointEvent); isCP {
			continue
		}
		rv := reflect.ValueOf(ev)
		if rv.Kind() != reflect.Struct {
			out = append(out, ev)
			continue
		}
		cp := reflect.New(rv.Type()).Elem()
		cp.Set(rv)
		var origTurnID, canonTurnID string
		if metaField := cp.FieldByName("EventMeta"); metaField.IsValid() && metaField.CanSet() {
			if m, ok := metaField.Interface().(runtime.EventMeta); ok {
				origTurnID = m.TurnID
				canonTurnID = mapTurnID(m.TurnID)
				m.At = time.Time{}
				m.Seq = 0
				m.TurnID = canonTurnID
				metaField.Set(reflect.ValueOf(m))
			}
		}
		if origTurnID != "" {
			if anchorField := cp.FieldByName("NativeAnchor"); anchorField.IsValid() && anchorField.CanSet() && anchorField.Kind() == reflect.String {
				if anchorField.String() == origTurnID {
					anchorField.SetString(canonTurnID)
				}
			}
		}
		out = append(out, cp.Interface().(runtime.Event))
	}
	return out
}
