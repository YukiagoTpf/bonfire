package runtimetest

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

func TestReplayTransportRecordingAndResume(t *testing.T) {
	jsonl := strings.Join([]string{
		`{"t":0,"dir":"in","line":"{\"type\":\"ready\"}"}`,
		`{"t":10,"dir":"out","line":"{\"type\":\"prompt\"}"}`,
		`{"t":20,"dir":"in","line":"{\"type\":\"delta\",\"text\":\"hi\"}"}`,
		`{"t":30,"dir":"err","line":"stderr note"}`,
		`{"t":40,"dir":"out","line":"{\"type\":\"prompt2\"}"}`,
		`{"t":50,"dir":"in","line":"{\"type\":\"done\"}"}`,
	}, "\n")

	entries, err := ParseRecording(strings.NewReader(jsonl))
	if err != nil {
		t.Fatalf("ParseRecording: %v", err)
	}
	if len(entries) != 6 {
		t.Fatalf("len(entries) = %d, want 6", len(entries))
	}

	rt1 := NewReplayTransport(entries...)
	f1 := <-rt1.Frames()
	if f1.Seq != 1 || f1.Stream != runtime.StreamStdout || !strings.Contains(string(f1.Data), `"ready"`) {
		t.Fatalf("unexpected frame 1: %+v", f1)
	}

	ctx := context.Background()
	if err := rt1.Write(ctx, []byte("{\"type\":\"prompt\"}\n")); err != nil {
		t.Fatalf("Write 1: %v", err)
	}
	f2 := <-rt1.Frames()
	f3 := <-rt1.Frames()
	if f2.Seq != 2 || f2.Stream != runtime.StreamStdout {
		t.Fatalf("unexpected frame 2: %+v", f2)
	}
	if f3.Seq != 3 || f3.Stream != runtime.StreamStderr {
		t.Fatalf("unexpected frame 3: %+v", f3)
	}
	if err := rt1.Ack(f2.Seq); err != nil {
		t.Fatalf("Ack: %v", err)
	}
	if rt1.AckedSeq() != 2 {
		t.Fatalf("AckedSeq = %d, want 2", rt1.AckedSeq())
	}

	// Detach without closing stdin, then resume from seq 2 (must receive seq 3 again + new frames).
	if err := rt1.Detach(); err != nil {
		t.Fatalf("Detach: %v", err)
	}
	if rt1.StdinClosed() {
		t.Fatalf("Detach closed stdin")
	}

	rt2 := rt1.ResumeFrom(2)
	defer rt2.Detach()
	f3Replay := <-rt2.Frames()
	if f3Replay.Seq != 3 || f3Replay.Stream != runtime.StreamStderr {
		t.Fatalf("unexpected replayed frame: %+v", f3Replay)
	}
	if err := rt2.Write(ctx, []byte("{\"type\":\"prompt2\"}\n")); err != nil {
		t.Fatalf("Write 2: %v", err)
	}
	f4 := <-rt2.Frames()
	if f4.Seq != 4 || !strings.Contains(string(f4.Data), `"done"`) {
		t.Fatalf("unexpected frame 4: %+v", f4)
	}
	if len(rt2.WriteLines()) != 2 {
		t.Fatalf("WriteLines = %v, want 2 writes", rt2.WriteLines())
	}
}

func TestReplayTransportStrictMode(t *testing.T) {
	rt := NewReplayTransport(
		RecordingEntry{T: 1, Dir: "out", Line: `{"a":1,"b":"two"}`},
		RecordingEntry{T: 2, Dir: "in", Line: `{"ok":true}`},
	)
	rt.SetStrict(true)
	defer rt.Detach()

	ctx := context.Background()
	// Key-order and whitespace differences pass canonical JSON comparison.
	if err := rt.Write(ctx, []byte("  { \"b\": \"two\", \"a\": 1 } \n")); err != nil {
		t.Fatalf("canonical JSON write rejected: %v", err)
	}
	f := <-rt.Frames()
	if !strings.Contains(string(f.Data), `"ok":true`) {
		t.Fatalf("unexpected frame: %+v", f)
	}
	// Unexpected extra write fails in strict mode and records the error.
	if err := rt.Write(ctx, []byte(`{"extra":true}`+"\n")); err == nil {
		t.Fatalf("strict mode allowed unexpected extra write")
	}
	if len(rt.StrictErrors()) != 1 {
		t.Fatalf("StrictErrors len = %d, want 1", len(rt.StrictErrors()))
	}

	rtBad := NewReplayTransport(
		RecordingEntry{T: 1, Dir: "out", Line: `{"method":"initialize","id":1}`},
	)
	rtBad.SetStrict(true)
	defer rtBad.Detach()
	if err := rtBad.Write(ctx, []byte(`{"method":"wrong","id":1}`+"\n")); err == nil {
		t.Fatalf("strict mode allowed mismatched write")
	}
	if len(rtBad.StrictErrors()) != 1 {
		t.Fatalf("rtBad StrictErrors len = %d, want 1", len(rtBad.StrictErrors()))
	}

	// Canonicalizer lets tests ignore dynamic uuid/request_id values.
	rtNorm := NewReplayTransport(
		RecordingEntry{T: 1, Dir: "out", Line: `{"type":"control_request","request_id":"req-old","uuid":"u-1"}`},
		RecordingEntry{T: 2, Dir: "in", Line: `{"ok":true}`},
	)
	rtNorm.SetStrict(true)
	rtNorm.SetCanonicalize(func(v any) any {
		if m, ok := v.(map[string]any); ok {
			cp := make(map[string]any, len(m))
			for k, val := range m {
				if k == "request_id" || k == "uuid" {
					cp[k] = "<DYNAMIC>"
				} else {
					cp[k] = val
				}
			}
			return cp
		}
		return v
	})
	defer rtNorm.Detach()
	if err := rtNorm.Write(ctx, []byte(`{"type":"control_request","request_id":"req-new","uuid":"u-999"}`+"\n")); err != nil {
		t.Fatalf("canonicalized write failed: %v", err)
	}
	if len(rtNorm.StrictErrors()) != 0 {
		t.Fatalf("unexpected StrictErrors: %v", rtNorm.StrictErrors())
	}
}

func TestSanitizeScannerCatchesLeaksAndAllowsPlaceholders(t *testing.T) {
	clean := strings.Join([]string{
		`{"t":1,"dir":"in","line":"cwd=/home/me/work email=user@example.com ip=192.0.2.10 token=Bearer REDACTED_TOKEN_1234567890"}`,
		`{"git":"git@github.com:org/repo.git","bot":"noreply@anthropic.com","claude":"-Users-me-proj -home-example"}`,
	}, "\n")
	if findings := ScanBytes("clean.jsonl", []byte(clean)); len(findings) != 0 {
		t.Fatalf("clean fixture triggered false positives: %+v", findings)
	}

	leaks := []struct {
		name string
		line string
		rule string
	}{
		{"macos_path", `{"cwd":"/Users/jdoe/repo"}`, "macos_user_path"},
		{"macos_unicode", `{"cwd":"/Users/张三/repo"}`, "macos_user_path"},
		{"linux_path", `{"cwd":"/home/jdoe/repo"}`, "linux_home_path"},
		{"win_path", `{"cwd":"C:\\Users\\jdoe\\repo"}`, "windows_user_path"},
		{"win_unicode", `{"cwd":"C:\\Users\\张三\\repo"}`, "windows_user_path"},
		{"claude_encoded_macos", `{"proj":"-Users-jdoe-code-repo"}`, "claude_encoded_user_path"},
		{"claude_encoded_no_trailing_dash", `{"proj":"-Users-jdoe"}`, "claude_encoded_user_path"},
		{"claude_encoded_linux", `{"proj":"-home-jdoe-code-repo"}`, "claude_encoded_user_path"},
		{"email", `{"email":"jdoe@acme-corp.io"}`, "email_address"},
		{"github_noreply_with_login", `{"email":"12345+jdoe@users.noreply.github.com"}`, "email_address"},
		{"anthropic_key", `{"key":"sk-` + `ant-fake00-0000000000000000"}`, "api_key_or_token"},
		{"bonfire_token", `{"token":"bf_` + `0000000000000000000000"}`, "api_key_or_token"},
		{"private_key", `-----BEGIN RSA ` + `PRIVATE KEY-----`, "private_key_header"},
		{"tailscale_ip", `{"host":"100.64.0.1"}`, "tailscale_or_cgnat_ip"},
		{"lan_ip", `{"host":"192.168.1.42"}`, "private_ipv4"},
	}
	for _, tc := range leaks {
		findings := ScanBytes(tc.name+".jsonl", []byte(tc.line))
		if len(findings) == 0 {
			t.Errorf("leak %s was not caught: %s", tc.name, tc.line)
			continue
		}
		if findings[0].Rule != tc.rule {
			t.Errorf("leak %s matched rule %q, want %q", tc.name, findings[0].Rule, tc.rule)
		}
	}

	// Extra deny terms from BONFIRE_SANITIZE_DENY.
	t.Setenv("BONFIRE_SANITIZE_DENY", "secret-host-99, customacct ")
	if findings := ScanBytes("deny.golden", []byte("connected to SECRET-HOST-99")); len(findings) == 0 || findings[0].Rule != "env_deny_term" {
		t.Fatalf("BONFIRE_SANITIZE_DENY did not catch custom term: %+v", findings)
	}

	// Non-extension-allowlisted .golden text files are scanned; binary files are skipped.
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "ok.golden"), []byte("cwd=/home/me/repo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "img.png"), []byte{0x89, 'P', 'N', 'G', 0x00, '/', 'U', 's', 'e', 'r', 's', '/', 'j', 'd', 'o', 'e'}, 0o644); err != nil {
		t.Fatal(err)
	}
	CheckFixturesSanitized(t, dir)
}

func TestExistingAgentTestdataSanitized(t *testing.T) {
	dirs, err := filepath.Glob("../../agent/*/testdata")
	if err != nil {
		t.Fatalf("glob agent testdata: %v", err)
	}
	if len(dirs) == 0 {
		t.Fatalf("no internal/agent/*/testdata directories found")
	}
	for _, dir := range dirs {
		CheckFixturesSanitized(t, dir)
	}
}

func TestFakeHostBlobsAndEnv(t *testing.T) {
	h := NewFakeHost(t)
	env := h.BaseEnv()
	if _, bad := env["HERDR_SOCKET"]; bad {
		t.Fatalf("BaseEnv leaked HERDR_SOCKET")
	}
	if env["ANTHROPIC_BASE_URL"] == "" {
		t.Fatalf("BaseEnv dropped ANTHROPIC_BASE_URL")
	}
	id, err := h.StoreBlob("image/png", []byte("png-bytes"))
	if err != nil || len(id) != 32 {
		t.Fatalf("StoreBlob = (%q, %v)", id, err)
	}
	mime, data, err := h.ReadBlob("s1", id)
	if err != nil || mime != "image/png" || string(data) != "png-bytes" {
		t.Fatalf("ReadBlob = (%q, %q, %v)", mime, string(data), err)
	}
	t0 := h.Now()
	h.Advance(5 * time.Second)
	if h.Now().Sub(t0) != 5*time.Second {
		t.Fatalf("Advance did not move clock")
	}
}

// ---------------------------------------------------------------------------
// Minimal fake adapter used to self-test all 13 contract suite tests.

type wireMsg struct {
	Type           string `json:"type"`
	Text           string `json:"text,omitempty"`
	When           string `json:"when,omitempty"`
	MsgID          string `json:"msg_id,omitempty"`
	Trigger        string `json:"trigger,omitempty"`
	ToolID         string `json:"tool_id,omitempty"`
	ToolName       string `json:"tool_name,omitempty"`
	IxKind         string `json:"ix_kind,omitempty"`
	NativeKey      string `json:"native_key,omitempty"`
	SurvivesEnd    bool   `json:"survives_end,omitempty"`
	Status         string `json:"status,omitempty"`
	OptionID       string `json:"option_id,omitempty"`
	SilentWatchdog bool   `json:"silent_watchdog,omitempty"`
}

type fakeAdapter struct {
	kind runtime.Kind
	caps runtime.Caps
}

func (a *fakeAdapter) Kind() runtime.Kind { return a.kind }
func (a *fakeAdapter) MinVersion() string { return "1.0.0" }
func (a *fakeAdapter) Caps() runtime.Caps { return a.caps }

func (a *fakeAdapter) Probe(_ context.Context, _ runtime.Host, _ runtime.LauncherConfig) (runtime.ProbeResult, error) {
	return runtime.ProbeResult{Found: true, Version: "1.0.0", MinVersion: "1.0.0", OK: true}, nil
}
func (a *fakeAdapter) Models(_ context.Context, _ runtime.Host, _ runtime.ProbeScope) ([]runtime.Model, error) {
	return []runtime.Model{{ID: "m1", Label: "Model 1", Current: true}}, nil
}
func (a *fakeAdapter) Commands(_ context.Context, _ runtime.Host, _ runtime.ProbeScope) ([]runtime.Command, error) {
	return []runtime.Command{{Name: "compact", Kind: "builtin"}}, nil
}
func (a *fakeAdapter) ListSessions(_ context.Context, _ runtime.Host, _ runtime.SessionFilter) ([]runtime.NativeSession, error) {
	return nil, nil
}
func (a *fakeAdapter) ReadHistory(_ context.Context, _ runtime.Host, _ runtime.SessionRef, _, _ string) (*runtime.HistoryBatch, error) {
	return &runtime.HistoryBatch{}, nil
}

func (a *fakeAdapter) Open(ctx context.Context, host runtime.Host, req runtime.OpenReq) (runtime.Runner, error) {
	res, err := host.Spawn(ctx, "fake-key", runtime.LaunchSpec{
		Argv: req.Launcher.Command,
		Cwd:  req.Cwd,
		Env:  req.Launcher.Env,
	})
	if err != nil {
		return nil, err
	}
	// Handshake probe: write init and wait for first frame (ready or early exit).
	if err := res.Transport.Write(ctx, []byte(`{"type":"init"}`+"\n")); err != nil {
		return nil, err
	}
	var initSeq uint64
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case f, ok := <-res.Transport.Frames():
		if !ok {
			return nil, errors.New("fake: transport closed before ready")
		}
		if f.Stream == runtime.StreamExit {
			return nil, errors.New("fake: process exited during handshake")
		}
		initSeq = f.Seq
	}
	state := runtime.RunnerState{
		Ref:      runtime.SessionRef{Agent: a.kind, NativeID: "sess-1"},
		HolderID: res.HolderID,
		LastSeq:  initSeq,
	}
	return a.startRunner(host, res.Transport, state, 0), nil
}

func (a *fakeAdapter) Attach(_ context.Context, host runtime.Host, tr runtime.Transport, state runtime.RunnerState) (runtime.Runner, error) {
	var extra struct {
		EventSeq uint64 `json:"event_seq"`
		InTurn   bool   `json:"in_turn"`
	}
	if len(state.AdapterState) > 0 {
		_ = json.Unmarshal(state.AdapterState, &extra)
	}
	r := a.startRunner(host, tr, state, extra.EventSeq)
	r.mu.Lock()
	r.inTurn = extra.InTurn
	r.mu.Unlock()
	return r, nil
}

func (a *fakeAdapter) startRunner(host runtime.Host, tr runtime.Transport, state runtime.RunnerState, startEventSeq uint64) *fakeRunner {
	r := &fakeRunner{
		adapter:     a,
		host:        host,
		tr:          tr,
		ref:         state.Ref,
		holderID:    state.HolderID,
		lastSeq:     state.LastSeq,
		eventSeq:    startEventSeq,
		events:      make(chan runtime.Event, 256),
		stopCh:      make(chan struct{}),
		openTools:   map[string]bool{},
		openIxs:     map[string]bool{},
		surviveIxs:  map[string]bool{},
		resolvedIxs: map[string]bool{},
	}
	go r.readLoop()
	return r
}

type fakeRunner struct {
	adapter *fakeAdapter
	host    runtime.Host
	tr      runtime.Transport
	ref     runtime.SessionRef
	events  chan runtime.Event
	stopCh  chan struct{}
	wg      sync.WaitGroup

	mu          sync.Mutex
	holderID    string
	lastSeq     uint64
	eventSeq    uint64
	inTurn      bool
	openTools   map[string]bool
	openIxs     map[string]bool
	surviveIxs  map[string]bool
	resolvedIxs map[string]bool
	queuedCount int
	closed      bool
}

func (r *fakeRunner) nextMeta() runtime.EventMeta {
	r.mu.Lock()
	r.eventSeq++
	seq := r.eventSeq
	r.mu.Unlock()
	return runtime.EventMeta{Seq: seq, At: r.host.Now()}
}

func (r *fakeRunner) emit(ev runtime.Event) {
	select {
	case r.events <- ev:
	case <-r.stopCh:
	}
}

func (r *fakeRunner) readLoop() {
	defer func() {
		close(r.stopCh)
		r.wg.Wait()
		close(r.events)
	}()
	for f := range r.tr.Frames() {
		r.mu.Lock()
		if f.Seq <= r.lastSeq {
			r.mu.Unlock()
			continue
		}
		r.lastSeq = f.Seq
		r.mu.Unlock()
		if f.Stream == runtime.StreamExit {
			var ep runtime.ExitPayload
			_ = json.Unmarshal(f.Data, &ep)
			r.settleCrash(ep)
			return
		}
		if f.Stream != runtime.StreamStdout {
			continue
		}
		var m wireMsg
		if err := json.Unmarshal(f.Data, &m); err != nil {
			r.emit(runtime.NewRawEvent(r.nextMeta(), "fake:unparsed", "malformed frame", f.Data))
			continue
		}
		switch m.Type {
		case "ready", "heartbeat":
			// Known noise table entry: consumed without emitting visible RawEvent.
		case "turn_start":
			r.mu.Lock()
			r.inTurn = true
			r.mu.Unlock()
			trig := runtime.TurnTrigger(m.Trigger)
			if trig == "" {
				trig = runtime.TriggerUser
			}
			r.emit(runtime.TurnStartedEvent{
				EventMeta:      r.nextMeta(),
				Trigger:        trig,
				AgentInitiated: trig != runtime.TriggerUser,
				Prompt:         m.Text,
			})
			if m.SilentWatchdog && r.adapter.caps.WatchdogTimeout > 0 {
				r.wg.Add(1)
				go func(d time.Duration) {
					defer r.wg.Done()
					select {
					case <-time.After(d):
					case <-r.stopCh:
						return
					}
					r.mu.Lock()
					stillInTurn := r.inTurn && !r.closed
					r.mu.Unlock()
					if stillInTurn {
						uncertain := true
						r.emit(runtime.SessionMetaEvent{EventMeta: r.nextMeta(), StatusUncertain: &uncertain})
						r.emit(runtime.NoticeEvent{EventMeta: r.nextMeta(), NoticeKind: "stalled_uncertain", Text: "silent turn watchdog"})
					}
				}(r.adapter.caps.WatchdogTimeout)
			}
		case "delta":
			r.emit(runtime.TextDeltaEvent{EventMeta: r.nextMeta(), Delta: m.Text})
		case "message":
			r.emit(runtime.MessageEvent{EventMeta: r.nextMeta(), Role: runtime.RoleAssistant, Text: m.Text})
		case "tool_start":
			r.mu.Lock()
			r.openTools[m.ToolID] = true
			r.mu.Unlock()
			r.emit(runtime.ToolStartedEvent{EventMeta: r.nextMeta(), ToolUseID: m.ToolID, ToolName: m.ToolName, ToolKind: runtime.ToolRun})
		case "tool_end":
			r.mu.Lock()
			delete(r.openTools, m.ToolID)
			r.mu.Unlock()
			r.emit(runtime.ToolCompletedEvent{EventMeta: r.nextMeta(), ToolUseID: m.ToolID, Output: m.Text})
		case "ix_open":
			r.mu.Lock()
			id := runtime.InteractionID(r.ref.SessionID(), r.holderID, m.NativeKey)
			r.openIxs[id] = true
			if m.SurvivesEnd {
				r.surviveIxs[id] = true
			}
			r.mu.Unlock()
			ev := runtime.InteractionOpenedEvent{
				EventMeta:       r.nextMeta(),
				ID:              id,
				NativeRequestID: m.NativeKey,
				Kind:            runtime.InteractionKind(m.IxKind),
				Title:           "fake interaction",
				SurvivesTurnEnd: m.SurvivesEnd,
			}
			switch ev.Kind {
			case runtime.InteractionPermission:
				ev.Permission = &runtime.PermissionReq{
					ToolName:           "Bash",
					Summary:            "echo hi",
					AllowRejectMessage: true,
					Options: []runtime.PermissionOption{
						{ID: "opt-allow", Label: "Allow once", Kind: runtime.PermAllowOnce},
						{ID: "opt-deny", Label: "Deny", Kind: runtime.PermDenyOnce},
					},
				}
			case runtime.InteractionQuestion:
				ev.Questions = []runtime.Question{{ID: "q1", Question: "Proceed?", Options: []runtime.QuestionOption{{Value: "yes", Label: "Yes"}}}}
			case runtime.InteractionForm:
				ev.Form = &runtime.FormReq{Title: "Form", RequestedSchema: json.RawMessage(`{"type":"object"}`)}
			case runtime.InteractionPlan:
				ev.Plan = &runtime.PlanReview{Markdown: "# Plan", AllowModeSwitch: true, AllowedModes: []string{"default", "acceptEdits"}}
			case runtime.InteractionDialog:
				ev.Dialog = &runtime.DialogReq{DialogKind: "confirm", Question: "Continue?"}
			}
			r.emit(ev)
		case "turn_end":
			st := runtime.TurnStatus(m.Status)
			if st == "" {
				st = runtime.TurnCompleted
			}
			r.mu.Lock()
			r.inTurn = false
			var retained []string
			var toExpire []string
			for id := range r.openIxs {
				if r.surviveIxs[id] {
					retained = append(retained, id)
				} else {
					delete(r.openIxs, id)
					toExpire = append(toExpire, id)
				}
			}
			r.mu.Unlock()
			for _, id := range toExpire {
				r.emit(runtime.InteractionClosedEvent{EventMeta: r.nextMeta(), ID: id, Reason: runtime.IxExpired})
			}
			r.emit(runtime.TurnEndedEvent{EventMeta: r.nextMeta(), Status: st, RetainedInteractionIDs: retained})
		default:
			r.emit(runtime.NewRawEvent(r.nextMeta(), "fake:"+m.Type, m.Text, f.Data))
		}
		_ = r.tr.Ack(f.Seq)
	}
}

func (r *fakeRunner) settleCrash(ep runtime.ExitPayload) {
	r.mu.Lock()
	r.closed = true
	wasInTurn := r.inTurn
	r.inTurn = false
	tools := make([]string, 0, len(r.openTools))
	for id := range r.openTools {
		tools = append(tools, id)
	}
	clear(r.openTools)
	ixs := make([]string, 0, len(r.openIxs))
	for id := range r.openIxs {
		ixs = append(ixs, id)
	}
	clear(r.openIxs)
	r.mu.Unlock()

	for _, tid := range tools {
		r.emit(runtime.ToolCompletedEvent{EventMeta: r.nextMeta(), ToolUseID: tid, IsError: true, Output: "session crashed"})
	}
	for _, iid := range ixs {
		r.emit(runtime.InteractionClosedEvent{EventMeta: r.nextMeta(), ID: iid, Reason: runtime.IxSessionGone})
	}
	if wasInTurn {
		r.emit(runtime.TurnEndedEvent{EventMeta: r.nextMeta(), Status: runtime.TurnFailed})
	}
	reason := runtime.CloseNormal
	if ep.ExitCode != 0 || ep.Error != "" {
		reason = runtime.CloseCrashed
	}
	r.emit(runtime.SessionClosedEvent{EventMeta: r.nextMeta(), Reason: reason, ExitCode: ep.ExitCode, Err: ep.Error})
}

func (r *fakeRunner) Ref() runtime.SessionRef      { return r.ref }
func (r *fakeRunner) HolderID() string             { return r.holderID }
func (r *fakeRunner) Caps() runtime.Caps           { return r.adapter.caps }
func (r *fakeRunner) Events() <-chan runtime.Event { return r.events }
func (r *fakeRunner) Models(_ context.Context) ([]runtime.Model, error) {
	return []runtime.Model{{ID: "m1", Label: "Model 1", Current: true}}, nil
}
func (r *fakeRunner) Commands(_ context.Context) ([]runtime.Command, error) { return nil, nil }
func (r *fakeRunner) BackgroundTasks(_ context.Context) ([]runtime.BackgroundTask, error) {
	return nil, nil
}
func (r *fakeRunner) CanIdleRelease() (bool, string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.inTurn {
		return false, "active turn"
	}
	if len(r.openIxs) > 0 {
		return false, "pending interaction"
	}
	if len(r.openTools) > 0 {
		return false, "open tool"
	}
	return true, ""
}
func (r *fakeRunner) State() runtime.RunnerState {
	r.mu.Lock()
	defer r.mu.Unlock()
	adState, _ := json.Marshal(struct {
		EventSeq uint64 `json:"event_seq"`
		InTurn   bool   `json:"in_turn"`
	}{EventSeq: r.eventSeq, InTurn: r.inTurn})
	return runtime.RunnerState{
		Ref:          r.ref,
		HolderID:     r.holderID,
		LastSeq:      r.lastSeq,
		AdapterState: adState,
	}
}

func (r *fakeRunner) Send(ctx context.Context, in runtime.TurnInput) (*runtime.SendResult, error) {
	when := in.EffectiveWhen()
	if !r.adapter.caps.SupportsWhen(when) {
		return nil, runtime.ErrUnsupported
	}
	r.mu.Lock()
	busy := r.inTurn
	r.mu.Unlock()
	if when == runtime.WhenNowIfIdle && busy {
		return nil, runtime.ErrTurnBusy
	}
	line, _ := json.Marshal(wireMsg{Type: "send", Text: in.Text, When: string(when), MsgID: "m1"})
	if err := r.tr.Write(ctx, append(line, '\n')); err != nil {
		return nil, err
	}
	switch when {
	case runtime.WhenSteer:
		return &runtime.SendResult{MessageID: "m1", Disposition: runtime.DispositionSteered}, nil
	case runtime.WhenAfterTurn:
		return &runtime.SendResult{MessageID: "m1", Disposition: runtime.DispositionQueued}, nil
	default:
		return &runtime.SendResult{MessageID: "m1", Disposition: runtime.DispositionStarted}, nil
	}
}

func (r *fakeRunner) QueueAction(ctx context.Context, req runtime.QueueActionReq) (*runtime.QueueActionResult, error) {
	caps := r.adapter.caps
	switch req.Kind {
	case runtime.QueueWithdraw:
		if !caps.WithdrawQueued {
			return nil, runtime.ErrUnsupported
		}
	case runtime.QueueClear:
		if !caps.ClearQueue {
			return nil, runtime.ErrUnsupported
		}
	case runtime.QueueSendNow:
		if !caps.QueueSendNow {
			return nil, runtime.ErrUnsupported
		}
	default:
		return nil, runtime.ErrUnsupported
	}
	if err := r.tr.Write(ctx, []byte(`{"type":"queue_action"}`+"\n")); err != nil {
		return nil, err
	}
	return &runtime.QueueActionResult{WithdrawnText: req.Text}, nil
}

func (r *fakeRunner) Interrupt(ctx context.Context) (*runtime.InterruptResult, error) {
	if !r.adapter.caps.Interrupt {
		return nil, runtime.ErrUnsupported
	}
	if err := r.tr.Write(ctx, []byte(`{"type":"interrupt"}`+"\n")); err != nil {
		return nil, err
	}
	return &runtime.InterruptResult{}, nil
}

func (r *fakeRunner) Respond(ctx context.Context, interactionID string, res runtime.Resolution) error {
	switch res.Kind {
	case runtime.InteractionPermission, runtime.InteractionQuestion, runtime.InteractionForm, runtime.InteractionPlan, runtime.InteractionDialog:
	default:
		return runtime.ErrUnsupported
	}
	r.mu.Lock()
	if r.resolvedIxs[interactionID] || !r.openIxs[interactionID] {
		r.mu.Unlock()
		return runtime.ErrInteractionExpired
	}
	delete(r.openIxs, interactionID)
	delete(r.surviveIxs, interactionID)
	r.resolvedIxs[interactionID] = true
	r.mu.Unlock()

	optID := ""
	if res.Permission != nil {
		optID = res.Permission.OptionID
	}
	b, _ := json.Marshal(wireMsg{Type: "respond", OptionID: optID, Text: interactionID})
	if err := r.tr.Write(ctx, append(b, '\n')); err != nil {
		return err
	}
	r.emit(runtime.InteractionClosedEvent{EventMeta: r.nextMeta(), ID: interactionID, Reason: runtime.IxResolved})
	return nil
}

func (r *fakeRunner) Reconfigure(_ context.Context, _ runtime.SessionOptions) (*runtime.ReconfigureResult, error) {
	return &runtime.ReconfigureResult{}, nil
}
func (r *fakeRunner) Compact(ctx context.Context, _ string) error {
	if !r.adapter.caps.Compact {
		return runtime.ErrUnsupported
	}
	return r.tr.Write(ctx, []byte(`{"type":"compact"}`+"\n"))
}
func (r *fakeRunner) Rewind(ctx context.Context, req runtime.RewindReq) (*runtime.RewindResult, error) {
	if req.RestoreCode && !r.adapter.caps.RewindFiles {
		return nil, runtime.ErrUnsupported
	}
	if !req.RestoreCode && !r.adapter.caps.RewindConversation {
		return nil, runtime.ErrUnsupported
	}
	return &runtime.RewindResult{}, r.tr.Write(ctx, []byte(`{"type":"rewind"}`+"\n"))
}
func (r *fakeRunner) Fork(ctx context.Context, at runtime.TurnRef) (runtime.SessionRef, error) {
	hasTurn := at.TurnID != "" || at.Anchor != "" || at.Prompt != ""
	if hasTurn && !r.adapter.caps.ForkFromTurn {
		return runtime.SessionRef{}, runtime.ErrUnsupported
	}
	if !hasTurn && !r.adapter.caps.Fork {
		return runtime.SessionRef{}, runtime.ErrUnsupported
	}
	return runtime.SessionRef{Agent: r.ref.Agent, NativeID: "fork-1"}, r.tr.Write(ctx, []byte(`{"type":"fork"}`+"\n"))
}
func (r *fakeRunner) SideQuestion(ctx context.Context, _ runtime.SideQuestionReq) (*runtime.SideQuestionResult, error) {
	if !r.adapter.caps.SideQuestion {
		return nil, runtime.ErrUnsupported
	}
	return &runtime.SideQuestionResult{Answer: "btw"}, r.tr.Write(ctx, []byte(`{"type":"btw"}`+"\n"))
}
func (r *fakeRunner) StopTask(ctx context.Context, req runtime.StopTaskReq) error {
	if req.All && !r.adapter.caps.StopAllTasks {
		return runtime.ErrUnsupported
	}
	if !req.All && !r.adapter.caps.StopSingleTask {
		return runtime.ErrUnsupported
	}
	return r.tr.Write(ctx, []byte(`{"type":"stop_task"}`+"\n"))
}
func (r *fakeRunner) Close(ctx context.Context, force bool) error {
	return r.tr.Terminate(ctx, force)
}

func makeFakeSuiteConfig(t *testing.T, ad *fakeAdapter) SuiteConfig {
	t.Helper()
	fixturesDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(fixturesDir, "sample.jsonl"),
		[]byte(`{"t":0,"dir":"in","line":"{\"type\":\"ready\",\"cwd\":\"/home/me/work\"}"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	readyEntries := func(more ...RecordingEntry) *ReplayTransport {
		all := append([]RecordingEntry{
			{T: 0, Dir: "out", Line: `{"type":"init"}`},
			{T: 1, Dir: "in", Line: `{"type":"ready"}`},
		}, more...)
		return NewReplayTransport(all...)
	}

	var interactions []InteractionScenario
	addIx := func(kind runtime.InteractionKind, resFn func(runtime.InteractionOpenedEvent) runtime.Resolution, verify func(*testing.T, []string, runtime.InteractionOpenedEvent)) {
		interactions = append(interactions, InteractionScenario{
			Name: string(kind),
			Kind: kind,
			Build: func(_ *testing.T, holderID string) Scenario {
				return Scenario{
					HolderID: holderID,
					Transport: readyEntries(
						RecordingEntry{T: 2, Dir: "in", Line: `{"type":"ix_open","ix_kind":"` + string(kind) + `","native_key":"req-1"}`},
					),
				}
			},
			Resolution:  resFn,
			VerifyWrite: verify,
		})
	}
	if ad.caps.Approval {
		addIx(runtime.InteractionPermission,
			func(op runtime.InteractionOpenedEvent) runtime.Resolution {
				return runtime.Resolution{Kind: runtime.InteractionPermission, Permission: &runtime.PermissionDecision{OptionID: op.Permission.Options[0].ID}}
			},
			func(t *testing.T, writes []string, op runtime.InteractionOpenedEvent) {
				if len(writes) == 0 || !strings.Contains(writes[0], op.Permission.Options[0].ID) {
					t.Errorf("permission write %v did not echo OptionID %q", writes, op.Permission.Options[0].ID)
				}
			})
	}
	if ad.caps.Questions {
		addIx(runtime.InteractionQuestion,
			func(_ runtime.InteractionOpenedEvent) runtime.Resolution {
				return runtime.Resolution{Kind: runtime.InteractionQuestion, Answers: []runtime.QuestionAnswer{{QuestionID: "q1", Selected: []string{"yes"}}}}
			}, nil)
	}
	if ad.caps.Forms {
		addIx(runtime.InteractionForm,
			func(_ runtime.InteractionOpenedEvent) runtime.Resolution {
				return runtime.Resolution{Kind: runtime.InteractionForm, Form: &runtime.FormDecision{Action: runtime.FormAccept, Content: map[string]any{"k": "v"}}}
			}, nil)
	}
	if ad.caps.PlanReview {
		addIx(runtime.InteractionPlan,
			func(_ runtime.InteractionOpenedEvent) runtime.Resolution {
				return runtime.Resolution{Kind: runtime.InteractionPlan, Plan: &runtime.PlanDecision{Action: runtime.PlanApprove, Mode: "acceptEdits"}}
			}, nil)
	}
	if ad.caps.CustomDialog {
		addIx(runtime.InteractionDialog,
			func(_ runtime.InteractionOpenedEvent) runtime.Resolution {
				yes := true
				return runtime.Resolution{Kind: runtime.InteractionDialog, Dialog: &runtime.DialogDecision{Confirmed: &yes}}
			}, nil)
	}

	return SuiteConfig{
		NewAdapter:  func(_ *testing.T) runtime.Adapter { return ad },
		FixturesDir: fixturesDir,
		HandshakeFail: func(_ *testing.T) Scenario {
			rt := NewManualTransport()
			rt.SetOnWrite(func(_ []byte, tr *ReplayTransport) {
				tr.PushExit(1, "bad cli flags")
			})
			return Scenario{Transport: rt}
		},
		BasicTurn: func(_ *testing.T) Scenario {
			return Scenario{Transport: readyEntries(
				RecordingEntry{T: 5, Dir: "out", Line: `{"type":"send"}`},
				RecordingEntry{T: 6, Dir: "in", Line: `{"type":"turn_start","text":"hello"}`},
				RecordingEntry{T: 7, Dir: "in", Line: `{"type":"delta","text":"hi"}`},
				RecordingEntry{T: 8, Dir: "in", Line: `{"type":"message","text":"hi"}`},
				RecordingEntry{T: 9, Dir: "in", Line: `{"type":"turn_end","status":"completed"}`},
			)}
		},
		AgentInitiatedTurn: func(_ *testing.T) Scenario {
			return Scenario{Transport: readyEntries(
				RecordingEntry{T: 5, Dir: "in", Line: `{"type":"turn_start","trigger":"queued_message","text":"auto"}`},
				RecordingEntry{T: 6, Dir: "in", Line: `{"type":"message","text":"done"}`},
				RecordingEntry{T: 7, Dir: "in", Line: `{"type":"turn_end","status":"completed"}`},
			)}
		},
		ToolCall: func(_ *testing.T) Scenario {
			return Scenario{Transport: readyEntries(
				RecordingEntry{T: 5, Dir: "out", Line: `{"type":"send"}`},
				RecordingEntry{T: 6, Dir: "in", Line: `{"type":"turn_start","text":"run tool"}`},
				RecordingEntry{T: 7, Dir: "in", Line: `{"type":"tool_start","tool_id":"tu-1","tool_name":"Bash"}`},
				RecordingEntry{T: 8, Dir: "in", Line: `{"type":"tool_end","tool_id":"tu-1","text":"ok"}`},
				RecordingEntry{T: 9, Dir: "in", Line: `{"type":"turn_end","status":"completed"}`},
			)}
		},
		Interactions: interactions,
		Interrupt: func(_ *testing.T) Scenario {
			return Scenario{Transport: readyEntries(
				RecordingEntry{T: 5, Dir: "out", Line: `{"type":"send"}`},
				RecordingEntry{T: 6, Dir: "in", Line: `{"type":"turn_start","text":"long"}`},
				RecordingEntry{T: 10, Dir: "out", Line: `{"type":"interrupt"}`},
				RecordingEntry{T: 11, Dir: "in", Line: `{"type":"turn_end","status":"interrupted"}`},
			)}
		},
		EarlyStop: func(_ *testing.T) Scenario {
			rt := readyEntries(
				RecordingEntry{T: 5, Dir: "out", Line: `{"type":"send"}`},
				RecordingEntry{T: 6, Dir: "out", Line: `{"type":"interrupt"}`},
				RecordingEntry{T: 7, Dir: "in", Line: `{"type":"turn_end","status":"cancelled"}`},
			)
			return Scenario{Transport: rt}
		},
		BusyDelivery: func(_ *testing.T) Scenario {
			return Scenario{Transport: readyEntries(
				RecordingEntry{T: 5, Dir: "out", Line: `{"type":"send"}`},
				RecordingEntry{T: 6, Dir: "in", Line: `{"type":"turn_start","text":"turn 1"}`},
			)}
		},
		IdleForCapsGuard: func(_ *testing.T) Scenario {
			return Scenario{Transport: readyEntries()}
		},
		UnknownAndNoise: func(_ *testing.T) UnknownNoiseScenario {
			return UnknownNoiseScenario{
				Scenario:       Scenario{Transport: readyEntries()},
				NoiseRawTypes:  []string{"fake:heartbeat"},
				UnknownRawType: "fake:brand_new_future_event",
				InjectNoise: func(tr *ReplayTransport) {
					tr.PushStdoutLine(`{"type":"heartbeat"}`)
				},
				InjectUnknown: func(tr *ReplayTransport) {
					tr.PushStdoutLine(`{"type":"brand_new_future_event","text":"hello future"}`)
				},
				InjectFollowUp: func(tr *ReplayTransport) {
					tr.PushStdoutLine(`{"type":"turn_end","status":"completed"}`)
				},
			}
		},
		CrashSettlement: func(_ *testing.T) Scenario {
			rt := readyEntries(
				RecordingEntry{T: 2, Dir: "in", Line: `{"type":"turn_start","text":"crash"}`},
				RecordingEntry{T: 3, Dir: "in", Line: `{"type":"tool_start","tool_id":"tu-crash","tool_name":"Bash"}`},
				RecordingEntry{T: 4, Dir: "in", Line: `{"type":"ix_open","ix_kind":"permission","native_key":"k-crash"}`},
			)
			return Scenario{
				Transport: rt,
				Drive: func(_ context.Context, tr *ReplayTransport) {
					tr.PushExit(1, "segfault")
				},
			}
		},
		TurnIndependentInteraction: func(_ *testing.T) Scenario {
			return Scenario{Transport: readyEntries(
				RecordingEntry{T: 2, Dir: "in", Line: `{"type":"turn_start","text":"ext"}`},
				RecordingEntry{T: 3, Dir: "in", Line: `{"type":"ix_open","ix_kind":"dialog","native_key":"ext-1","survives_end":true}`},
				RecordingEntry{T: 4, Dir: "in", Line: `{"type":"turn_end","status":"completed"}`},
			)}
		},
		DaemonRestartAttach: func(_ *testing.T) AttachScenario {
			return AttachScenario{
				Scenario: Scenario{
					HolderID: "holder-restart-1",
					Transport: readyEntries(
						RecordingEntry{T: 5, Dir: "out", Line: `{"type":"send"}`},
						RecordingEntry{T: 6, Dir: "in", Line: `{"type":"turn_start","text":"before restart"}`},
						RecordingEntry{T: 7, Dir: "in", Line: `{"type":"delta","text":"half"}`},
					),
				},
				ReadyToDetach: func(ev runtime.Event) bool {
					_, ok := ev.(runtime.TextDeltaEvent)
					return ok
				},
				PushSecondHalf: func(tr *ReplayTransport) {
					// Legitimate repeated delta text ("half") after restart must not false-positive.
					tr.PushStdoutLine(`{"type":"delta","text":"half"}`)
					tr.PushStdoutLine(`{"type":"message","text":"half done"}`)
					tr.PushStdoutLine(`{"type":"turn_end","status":"completed"}`)
				},
			}
		},
		IdleAndWatchdog: func(_ *testing.T) IdleWatchdogScenario {
			return IdleWatchdogScenario{
				Scenario: Scenario{Transport: readyEntries()},
				TriggerBusy: func(_ context.Context, _ runtime.Runner, tr *ReplayTransport) error {
					tr.PushStdoutLine(`{"type":"turn_start","text":"busy"}`)
					return nil
				},
				WaitBusy: func(ev runtime.Event) bool {
					_, ok := ev.(runtime.TurnStartedEvent)
					return ok
				},
				FinishBusy: func(_ context.Context, _ runtime.Runner, tr *ReplayTransport) error {
					tr.PushStdoutLine(`{"type":"turn_end","status":"completed"}`)
					return nil
				},
				WaitIdle: func(ev runtime.Event) bool {
					_, ok := ev.(runtime.TurnEndedEvent)
					return ok
				},
				Watchdog: func(_ *testing.T) Scenario {
					return Scenario{Transport: readyEntries(
						RecordingEntry{T: 2, Dir: "in", Line: `{"type":"turn_start","text":"silent","silent_watchdog":true}`},
					)}
				},
			}
		},
	}
}

func TestRunContractSuiteSelfTest(t *testing.T) {
	t.Run("full_adapter", func(t *testing.T) {
		ad := &fakeAdapter{
			kind: runtime.KindClaude,
			caps: runtime.Caps{
				Resume:               true,
				Import:               true,
				ReadNativeHistory:    true,
				Fork:                 true,
				ForkFromTurn:         true,
				IdleRelease:          true,
				AppendSystemPrompt:   true,
				Interrupt:            true,
				Steer:                true,
				SteerWithAttachments: true,
				QueueAfterTurn:       true,
				WithdrawQueued:       true,
				QueueSendNow:         true,
				BusyDefault:          runtime.WhenSteer,
				Images:               true,
				Files:                true,
				SlashCommands:        true,
				LiveModelSwitch:      true,
				LiveEffortSwitch:     true,
				LivePermissionSwitch: true,
				PermissionModes:      []string{"default", "acceptEdits", "plan"},
				Compact:              true,
				RewindConversation:   true,
				RewindFiles:          true,
				TokenUsage:           true,
				ContextWindow:        true,
				StreamText:           true,
				StreamThinking:       true,
				Approval:             true,
				Questions:            true,
				Forms:                true,
				PlanReview:           true,
				PlanFollowUp:         true,
				CustomDialog:         true,
				Subagents:            true,
				SubagentEvents:       true,
				BackgroundTasks:      true,
				StopSingleTask:       true,
				Workflows:            true,
				ScheduledWake:        true,
				SideQuestion:         true,
			},
		}
		RunContractSuite(t, makeFakeSuiteConfig(t, ad))
	})

	t.Run("minimal_watchdog_adapter", func(t *testing.T) {
		ad := &fakeAdapter{
			kind: runtime.KindPi,
			caps: runtime.Caps{
				Resume:          true,
				IdleRelease:     true,
				Interrupt:       true,
				QueueAfterTurn:  true,
				ClearQueue:      true,
				BusyDefault:     runtime.WhenAfterTurn,
				CustomDialog:    true,
				WatchdogTimeout: 25 * time.Millisecond,
			},
		}
		RunContractSuite(t, makeFakeSuiteConfig(t, ad))
	})
}
