package runtimetest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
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

func TestReplayTransportChunkedFramesAndAckCalls(t *testing.T) {
	entries := []RecordingEntry{
		{T: 0, Dir: "in", Line: `{"type":"delta","text":"hello 你好世界"}`},
		{T: 1, Dir: "err", Line: `warning: chunked stderr line`},
		{T: 2, Dir: "out", Line: `{"type":"next"}`},
		{T: 3, Dir: "in", Line: `{"type":"done","ok":true}`},
	}
	rt := NewChunkedReplayTransport(7, entries...)
	defer rt.Detach()

	var stdoutBuf, stderrBuf bytes.Buffer
	sawMidLine := false
	for !bytes.Contains(stderrBuf.Bytes(), []byte("\n")) {
		f := <-rt.Frames()
		if len(f.Data) > 7 {
			t.Fatalf("chunked frame len=%d exceeds max 7: %q", len(f.Data), string(f.Data))
		}
		if f.Stream == runtime.StreamStdout {
			if !bytes.Contains(f.Data, []byte("\n")) {
				sawMidLine = true
			}
			stdoutBuf.Write(f.Data)
		} else if f.Stream == runtime.StreamStderr {
			stderrBuf.Write(f.Data)
		}
	}
	if !sawMidLine {
		t.Fatalf("expected at least one mid-line stdout chunk without newline")
	}
	if got := stdoutBuf.String(); got != "{\"type\":\"delta\",\"text\":\"hello 你好世界\"}\n" {
		t.Fatalf("reassembled stdout = %q", got)
	}
	if got := stderrBuf.String(); got != "warning: chunked stderr line\n" {
		t.Fatalf("reassembled stderr = %q", got)
	}

	// AckCalls tracks every Ack invocation in call order and returns a defensive copy.
	if err := rt.Ack(2); err != nil {
		t.Fatalf("Ack(2): %v", err)
	}
	if err := rt.Ack(5); err != nil {
		t.Fatalf("Ack(5): %v", err)
	}
	calls := rt.AckCalls()
	if !reflect.DeepEqual(calls, []uint64{2, 5}) {
		t.Fatalf("AckCalls = %v, want [2 5]", calls)
	}
	calls[0] = 999
	if !reflect.DeepEqual(rt.AckCalls(), []uint64{2, 5}) {
		t.Fatalf("AckCalls returned mutable slice")
	}

	// SetMaxFrameBytes splits subsequent pushed stdout frames while keeping StreamExit intact.
	rt.SetMaxFrameBytes(5)
	if err := rt.Write(context.Background(), []byte(`{"type":"next"}`+"\n")); err != nil {
		t.Fatalf("Write: %v", err)
	}
	rt.PushExit(0, "")
	var restStdout bytes.Buffer
	var sawExit bool
	for f := range rt.Frames() {
		if f.Stream == runtime.StreamExit {
			sawExit = true
			var ep runtime.ExitPayload
			if err := json.Unmarshal(f.Data, &ep); err != nil {
				t.Fatalf("StreamExit payload corrupted by chunking: %v (%q)", err, string(f.Data))
			}
			continue
		}
		if len(f.Data) > 5 {
			t.Fatalf("post-SetMaxFrameBytes frame len=%d exceeds 5", len(f.Data))
		}
		if f.Stream == runtime.StreamStdout {
			restStdout.Write(f.Data)
		}
	}
	if !sawExit {
		t.Fatalf("did not receive StreamExit")
	}
	if got := restStdout.String(); got != "{\"type\":\"done\",\"ok\":true}\n" {
		t.Fatalf("reassembled post-write stdout = %q", got)
	}
}

func TestSanitizeScannerCatchesLeaksAndAllowsPlaceholders(t *testing.T) {
	clean := strings.Join([]string{
		`{"t":1,"dir":"in","line":"cwd=/home/me/work tmp=/private/var/folders/xx/REDACTED_EXAMPLE/T ua=bonfire/1.0 email=user@example.com ip=192.0.2.10 token=Bearer REDACTED_TOKEN_1234567890"}`,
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
		{"macos_private_var_folders", `{"tmp":"/private/var/folders/ab/cdef0123456789/T/out.log"}`, "macos_var_folders"},
		{"macos_var_folders", `{"tmp":"/var/folders/xy/z9876543210abcdef/C/cache"}`, "macos_var_folders"},
		{"ua_macos", `{"userAgent":"codex/0.172 (Mac OS 27.0.1; arm64)"}`, "os_version_user_agent"},
		{"ua_herdr", `{"userAgent":"herdr/0.9.5"}`, "os_version_user_agent"},
		{"ua_darwin", `{"userAgent":"cli/1.0 Darwin/26.0.0"}`, "os_version_user_agent"},
		{"ua_windows", `{"userAgent":"Mozilla/5.0 (Windows NT 10.0)"}`, "os_version_user_agent"},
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
	if env["HOME"] == "" || env["USERPROFILE"] == "" {
		t.Fatalf("BaseEnv missing HOME/USERPROFILE: %+v", env)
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

func TestReplayExecStreamAndFakeHostExec(t *testing.T) {
	jsonl := strings.Join([]string{
		`{"t":0,"dir":"err","line":"booting helper"}`,
		`{"t":10,"dir":"out","line":"{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"initialize\"}"}`,
		`{"t":20,"dir":"in","line":"{\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{\"ok\":true}}"}`,
		`{"t":30,"dir":"out","line":"{\"jsonrpc\":\"2.0\",\"id\":2,\"method\":\"session/list\"}"}`,
		`{"t":40,"dir":"err","line":"listing sessions"}`,
		`{"t":50,"dir":"in","line":"{\"jsonrpc\":\"2.0\",\"id\":2,\"result\":{\"sessions\":[{\"id\":\"s1\"}]}}"}`,
	}, "\n")
	entries, err := ParseRecording(strings.NewReader(jsonl))
	if err != nil {
		t.Fatalf("ParseRecording: %v", err)
	}

	h := NewFakeHost(t)
	s := h.QueueExec(entries...)
	s.SetStrict(true)

	ctx := context.Background()
	stream, err := h.Exec(ctx, runtime.LaunchSpec{Argv: []string{"fake-agent", "acp"}, Cwd: "/tmp"})
	if err != nil {
		t.Fatalf("Host.Exec: %v", err)
	}
	if h.ExecCount() != 1 || h.SpawnCount() != 0 {
		t.Fatalf("ExecCount=%d SpawnCount=%d, want 1/0", h.ExecCount(), h.SpawnCount())
	}
	call, ok := h.LastExec()
	if !ok || call.MergedEnv["HERDR_SOCKET"] != "" || call.MergedEnv["ANTHROPIC_BASE_URL"] == "" {
		t.Fatalf("Host.Exec env sanitization mismatch: %+v", call)
	}
	if !strings.Contains(string(stream.Stderr()), "booting helper") {
		t.Fatalf("initial stderr missing: %q", string(stream.Stderr()))
	}

	// Canonical JSON write (different key order) passes strict mode.
	if err := stream.Write(ctx, []byte("{\"method\":\"initialize\",\"id\":1,\"jsonrpc\":\"2.0\"}\n")); err != nil {
		t.Fatalf("Write 1: %v", err)
	}
	line1, err := stream.ReadLine(ctx)
	if err != nil || !strings.Contains(string(line1), `"ok":true`) {
		t.Fatalf("ReadLine 1 = (%q, %v)", string(line1), err)
	}

	if err := stream.Write(ctx, []byte("{\"jsonrpc\":\"2.0\",\"id\":2,\"method\":\"session/list\"}\n")); err != nil {
		t.Fatalf("Write 2: %v", err)
	}
	line2, err := stream.ReadLine(ctx)
	if err != nil || !strings.Contains(string(line2), `"s1"`) {
		t.Fatalf("ReadLine 2 = (%q, %v)", string(line2), err)
	}
	if !strings.Contains(string(stream.Stderr()), "listing sessions") {
		t.Fatalf("second stderr missing: %q", string(stream.Stderr()))
	}

	// CloseStdin on exhausted recording yields io.EOF cleanly.
	if err := stream.CloseStdin(); err != nil {
		t.Fatalf("CloseStdin: %v", err)
	}
	if _, err := stream.ReadLine(ctx); !errors.Is(err, io.EOF) {
		t.Fatalf("ReadLine after CloseStdin = %v, want io.EOF", err)
	}
	if err := stream.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if !s.Closed() || len(s.StrictErrors()) != 0 {
		t.Fatalf("Closed=%v StrictErrors=%v", s.Closed(), s.StrictErrors())
	}

	// Strict mode mismatch + canonicalizer + ctx cancellation auto-close.
	sBad := h.QueueExec(RecordingEntry{T: 1, Dir: "out", Line: `{"id":"req-1","method":"thread/list"}`})
	sBad.SetStrict(true)
	cctx, cancel := context.WithCancel(ctx)
	badStream, err := h.Exec(cctx, runtime.LaunchSpec{Argv: []string{"codex", "app-server"}})
	if err != nil {
		t.Fatalf("Exec bad: %v", err)
	}
	if err := badStream.Write(cctx, []byte(`{"id":"req-1","method":"wrong"}`+"\n")); err == nil {
		t.Fatalf("strict exec mode allowed mismatched write")
	}
	if len(sBad.StrictErrors()) != 1 {
		t.Fatalf("StrictErrors len = %d, want 1", len(sBad.StrictErrors()))
	}
	cancel()
	deadline := time.After(2 * time.Second)
	for !sBad.Closed() {
		select {
		case <-deadline:
			t.Fatal("canceling ctx did not close ReplayExecStream")
		case <-time.After(5 * time.Millisecond):
		}
	}

	// Canonicalizer ignores dynamic fields in strict mode.
	sNorm := h.QueueExec(
		RecordingEntry{T: 1, Dir: "out", Line: `{"id":"old-id","method":"thread/list"}`},
		RecordingEntry{T: 2, Dir: "in", Line: `{"result":[]}`},
	)
	sNorm.SetStrict(true)
	sNorm.SetCanonicalize(func(v any) any {
		if m, ok := v.(map[string]any); ok {
			cp := make(map[string]any, len(m))
			for k, val := range m {
				if k == "id" {
					cp[k] = "<ID>"
				} else {
					cp[k] = val
				}
			}
			return cp
		}
		return v
	})
	normStream, err := h.Exec(ctx, runtime.LaunchSpec{Argv: []string{"codex", "app-server"}})
	if err != nil {
		t.Fatal(err)
	}
	defer normStream.Close()
	if err := normStream.Write(ctx, []byte(`{"id":"new-id","method":"thread/list"}`+"\n")); err != nil {
		t.Fatalf("canonicalized Write failed: %v", err)
	}
	if got, err := normStream.ReadLine(ctx); err != nil || string(got) != `{"result":[]}` {
		t.Fatalf("ReadLine = (%q, %v)", string(got), err)
	}
}

// ---------------------------------------------------------------------------
// Minimal fake adapter used to self-test all 14 contract v4 suite tests.

type wireMsg struct {
	Type           string `json:"type"`
	TurnID         string `json:"turn_id,omitempty"`
	NativeAnchor   string `json:"native_anchor,omitempty"`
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
func (a *fakeAdapter) ListSessions(ctx context.Context, host runtime.Host, _ runtime.SessionFilter) ([]runtime.NativeSession, error) {
	if !a.caps.Import {
		return nil, runtime.ErrUnsupported
	}
	stream, err := host.Exec(ctx, runtime.LaunchSpec{Argv: []string{"fake-cli", "list-sessions"}})
	if err != nil {
		return nil, err
	}
	defer stream.Close()
	if err := stream.Write(ctx, []byte(`{"method":"session/list"}`+"\n")); err != nil {
		return nil, err
	}
	line, err := stream.ReadLine(ctx)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Sessions []struct {
			ID    string `json:"id"`
			Title string `json:"title"`
		} `json:"sessions"`
	}
	if err := json.Unmarshal(line, &resp); err != nil {
		return nil, err
	}
	out := make([]runtime.NativeSession, 0, len(resp.Sessions))
	for _, s := range resp.Sessions {
		out = append(out, runtime.NativeSession{
			Ref:   runtime.SessionRef{Agent: a.kind, NativeID: s.ID},
			Title: s.Title,
		})
	}
	return out, nil
}
func (a *fakeAdapter) ReadHistory(_ context.Context, _ runtime.Host, _ runtime.SessionRef, _, _ string) (*runtime.HistoryBatch, error) {
	if !a.caps.ReadNativeHistory {
		return nil, runtime.ErrUnsupported
	}
	// Intentionally derive historical TurnID as "h:<anchor>" (distinct from live random TurnIDs).
	return &runtime.HistoryBatch{
		HistoryID: "hist-1",
		Cursor:    "entry-1",
		Events: []runtime.Event{
			runtime.TurnStartedEvent{
				EventMeta:    runtime.EventMeta{Seq: 1, TurnID: "h:entry-1"},
				Trigger:      runtime.TriggerUser,
				Prompt:       "hello",
				NativeAnchor: "entry-1",
			},
			runtime.TurnEndedEvent{
				EventMeta: runtime.EventMeta{Seq: 2, TurnID: "h:entry-1"},
				Status:    runtime.TurnCompleted,
			},
		},
	}, nil
}

type fakeAdapterState struct {
	EventSeq     uint64                           `json:"event_seq"`
	InTurn       bool                             `json:"in_turn"`
	ActiveTurnID string                           `json:"active_turn_id,omitempty"`
	LineBuf      []byte                           `json:"line_buf,omitempty"`
	PendingIxs   []runtime.InteractionOpenedEvent `json:"pending_ixs,omitempty"`
	Exited       bool                             `json:"exited,omitempty"`
	ExitReason   runtime.CloseReason              `json:"exit_reason,omitempty"`
	ExitCode     int                              `json:"exit_code,omitempty"`
	ExitErr      string                           `json:"exit_err,omitempty"`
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
	// Handshake probe: write init and wait for first complete stdout line (ready or early exit).
	if err := res.Transport.Write(ctx, []byte(`{"type":"init"}`+"\n")); err != nil {
		return nil, err
	}
	var initSeq uint64
	var initBuf []byte
	for {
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
			if f.Stream != runtime.StreamStdout {
				continue
			}
			initBuf = append(initBuf, f.Data...)
			if nl := bytes.IndexByte(initBuf, '\n'); nl >= 0 {
				initBuf = append([]byte(nil), initBuf[nl+1:]...)
				goto ready
			}
		}
	}
ready:
	adState, _ := json.Marshal(fakeAdapterState{LineBuf: initBuf})
	state := runtime.RunnerState{
		Ref:          runtime.SessionRef{Agent: a.kind, NativeID: "sess-1"},
		HolderID:     res.HolderID,
		LastSeq:      initSeq,
		AdapterState: adState,
	}
	return a.startRunner(host, res.Transport, state, fakeAdapterState{LineBuf: initBuf}, false), nil
}

func (a *fakeAdapter) Attach(_ context.Context, host runtime.Host, tr runtime.Transport, state runtime.RunnerState) (runtime.Runner, error) {
	var extra fakeAdapterState
	if len(state.AdapterState) > 0 {
		_ = json.Unmarshal(state.AdapterState, &extra)
	}
	return a.startRunner(host, tr, state, extra, true), nil
}

func (a *fakeAdapter) startRunner(host runtime.Host, tr runtime.Transport, state runtime.RunnerState, extra fakeAdapterState, isAttach bool) *fakeRunner {
	r := &fakeRunner{
		adapter:      a,
		host:         host,
		tr:           tr,
		ref:          state.Ref,
		holderID:     state.HolderID,
		lastSeq:      state.LastSeq,
		eventSeq:     extra.EventSeq,
		inTurn:       extra.InTurn,
		activeTurnID: extra.ActiveTurnID,
		lineBuf:      append([]byte(nil), extra.LineBuf...),
		exited:       extra.Exited,
		exitReason:   extra.ExitReason,
		exitCode:     extra.ExitCode,
		exitErr:      extra.ExitErr,
		events:       make(chan runtime.Event, 256),
		stopCh:       make(chan struct{}),
		openTools:    map[string]bool{},
		openIxs:      map[string]runtime.InteractionOpenedEvent{},
		surviveIxs:   map[string]bool{},
		resolvedIxs:  map[string]bool{},
	}
	var reopen []runtime.InteractionOpenedEvent
	if !extra.Exited {
		for _, ix := range extra.PendingIxs {
			r.openIxs[ix.ID] = ix
			if ix.SurvivesTurnEnd {
				r.surviveIxs[ix.ID] = true
			}
			reopen = append(reopen, ix)
		}
	}
	go r.readLoop(isAttach, reopen)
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

	// Lock ordering: frameMu -> emitMu -> mu.
	// frameMu serializes whole-frame processing + checkpoint emission with
	// off-frame checkpoint emitters (Respond, Reconfigure, etc.) without ever
	// being held across blocking Transport.Write or agent RPC waits (v3 #2).
	frameMu sync.Mutex

	emitMu       sync.Mutex
	eventsClosed bool

	mu           sync.Mutex
	holderID     string
	lastSeq      uint64
	eventSeq     uint64
	lineBuf      []byte
	inTurn       bool
	activeTurnID string
	openTools    map[string]bool
	openIxs      map[string]runtime.InteractionOpenedEvent
	surviveIxs   map[string]bool
	resolvedIxs  map[string]bool
	closed       bool
	exited       bool
	exitReason   runtime.CloseReason
	exitCode     int
	exitErr      string
}

func (r *fakeRunner) emit(build func(meta runtime.EventMeta) runtime.Event) {
	r.emitMu.Lock()
	defer r.emitMu.Unlock()
	if r.eventsClosed {
		return
	}
	r.mu.Lock()
	r.eventSeq++
	seq := r.eventSeq
	r.mu.Unlock()
	ev := build(runtime.EventMeta{Seq: seq, At: r.host.Now()})
	select {
	case r.events <- ev:
	case <-r.stopCh:
	}
}

func (r *fakeRunner) emitCheckpoint() {
	r.emitMu.Lock()
	defer r.emitMu.Unlock()
	if r.eventsClosed {
		return
	}
	r.mu.Lock()
	r.eventSeq++
	seq := r.eventSeq
	st := r.snapshotStateLocked()
	r.mu.Unlock()
	ev := runtime.CheckpointEvent{
		EventMeta: runtime.EventMeta{Seq: seq, At: r.host.Now()},
		State:     st,
	}
	select {
	case r.events <- ev:
	case <-r.stopCh:
	}
}

func (r *fakeRunner) snapshotStateLocked() runtime.RunnerState {
	pending := make([]runtime.InteractionOpenedEvent, 0, len(r.openIxs))
	for _, ix := range r.openIxs {
		pending = append(pending, ix)
	}
	adState, _ := json.Marshal(fakeAdapterState{
		EventSeq:     r.eventSeq,
		InTurn:       r.inTurn,
		ActiveTurnID: r.activeTurnID,
		LineBuf:      append([]byte(nil), r.lineBuf...),
		PendingIxs:   pending,
		Exited:       r.exited,
		ExitReason:   r.exitReason,
		ExitCode:     r.exitCode,
		ExitErr:      r.exitErr,
	})
	return runtime.RunnerState{
		Ref:          r.ref,
		HolderID:     r.holderID,
		LastSeq:      r.lastSeq,
		ActiveTurnID: r.activeTurnID,
		AdapterState: adState,
	}
}

func (r *fakeRunner) readLoop(isAttach bool, reopenIxs []runtime.InteractionOpenedEvent) {
	defer func() {
		close(r.stopCh)
		r.wg.Wait()
		r.emitMu.Lock()
		r.eventsClosed = true
		close(r.events)
		r.emitMu.Unlock()
	}()
	if !isAttach {
		// Emit initial checkpoint covering handshake frames immediately.
		r.frameMu.Lock()
		r.emitCheckpoint()
		r.frameMu.Unlock()
	} else {
		// v3 #3: already-exited checkpoint emits SessionClosedEvent with the
		// original CloseReason directly without re-settling or emitting CloseDetached.
		r.mu.Lock()
		alreadyExited := r.exited
		reason := r.exitReason
		code := r.exitCode
		errMsg := r.exitErr
		if alreadyExited {
			r.closed = true
		}
		r.mu.Unlock()
		if alreadyExited {
			r.emit(func(meta runtime.EventMeta) runtime.Event {
				return runtime.SessionClosedEvent{EventMeta: meta, Reason: reason, ExitCode: code, Err: errMsg}
			})
			return
		}
		// Re-emit any pending interactions persisted in AdapterState with their
		// exact deterministic IDs so callers can answer them after daemon restart.
		for _, ix := range reopenIxs {
			cp := ix
			r.emit(func(meta runtime.EventMeta) runtime.Event {
				cp.EventMeta = meta
				return cp
			})
		}
	}
	for f := range r.tr.Frames() {
		r.frameMu.Lock()
		r.mu.Lock()
		if f.Seq <= r.lastSeq {
			r.mu.Unlock()
			r.frameMu.Unlock()
			continue
		}
		if f.Stream == runtime.StreamExit {
			r.mu.Unlock()
			var ep runtime.ExitPayload
			_ = json.Unmarshal(f.Data, &ep)
			r.settleCrash(ep, f.Seq)
			r.frameMu.Unlock()
			return
		}
		if f.Stream != runtime.StreamStdout {
			r.lastSeq = f.Seq
			r.mu.Unlock()
			r.emitCheckpoint()
			r.frameMu.Unlock()
			continue
		}
		buf := append(append([]byte(nil), r.lineBuf...), f.Data...)
		r.mu.Unlock()

		var lines [][]byte
		for {
			nl := bytes.IndexByte(buf, '\n')
			if nl < 0 {
				break
			}
			line := bytes.TrimRight(buf[:nl], "\r")
			lines = append(lines, append([]byte(nil), line...))
			buf = buf[nl+1:]
		}
		for _, line := range lines {
			r.handleStdoutLine(line)
		}

		// Advance LastSeq and persist trailing partial line only after all
		// complete lines in this frame have been dispatched, then emit CheckpointEvent.
		r.mu.Lock()
		r.lineBuf = append([]byte(nil), buf...)
		r.lastSeq = f.Seq
		r.mu.Unlock()
		r.emitCheckpoint()
		r.frameMu.Unlock()
	}

	// Frames() closed without StreamExit (e.g. daemon shutdown called Detach):
	// emit NO synthetic crash/turn-failure settlement; emit CloseDetached and close Events().
	r.mu.Lock()
	alreadyClosed := r.closed
	r.closed = true
	r.mu.Unlock()
	if !alreadyClosed {
		r.emit(func(meta runtime.EventMeta) runtime.Event {
			return runtime.SessionClosedEvent{EventMeta: meta, Reason: runtime.CloseDetached}
		})
	}
}

func (r *fakeRunner) handleStdoutLine(raw []byte) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return
	}
	var m wireMsg
	if err := json.Unmarshal(raw, &m); err != nil {
		rawCopy := append([]byte(nil), raw...)
		r.emit(func(meta runtime.EventMeta) runtime.Event {
			return runtime.NewRawEvent(meta, "fake:unparsed", "malformed frame", rawCopy)
		})
		return
	}
	switch m.Type {
	case "ready", "heartbeat":
		// Known noise table entry: consumed without emitting visible RawEvent.
	case "turn_start":
		turnID := m.TurnID
		if turnID == "" {
			if m.NativeAnchor != "" {
				turnID = m.NativeAnchor
			} else {
				turnID = runtime.NewTurnID()
			}
		}
		r.mu.Lock()
		r.inTurn = true
		r.activeTurnID = turnID
		r.mu.Unlock()
		trig := runtime.TurnTrigger(m.Trigger)
		if trig == "" {
			trig = runtime.TriggerUser
		}
		r.emit(func(meta runtime.EventMeta) runtime.Event {
			meta.TurnID = turnID
			return runtime.TurnStartedEvent{
				EventMeta:      meta,
				Trigger:        trig,
				AgentInitiated: trig != runtime.TriggerUser,
				Prompt:         m.Text,
				NativeAnchor:   m.NativeAnchor,
			}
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
					r.emit(func(meta runtime.EventMeta) runtime.Event {
						return runtime.SessionMetaEvent{EventMeta: meta, StatusUncertain: &uncertain}
					})
					r.emit(func(meta runtime.EventMeta) runtime.Event {
						return runtime.NoticeEvent{EventMeta: meta, NoticeKind: "stalled_uncertain", Text: "silent turn watchdog"}
					})
				}
			}(r.adapter.caps.WatchdogTimeout)
		}
	case "delta":
		r.mu.Lock()
		turnID := r.activeTurnID
		r.mu.Unlock()
		r.emit(func(meta runtime.EventMeta) runtime.Event {
			meta.TurnID = turnID
			return runtime.TextDeltaEvent{EventMeta: meta, Delta: m.Text}
		})
	case "message":
		r.mu.Lock()
		turnID := r.activeTurnID
		r.mu.Unlock()
		r.emit(func(meta runtime.EventMeta) runtime.Event {
			meta.TurnID = turnID
			return runtime.MessageEvent{EventMeta: meta, Role: runtime.RoleAssistant, Text: m.Text}
		})
	case "tool_start":
		r.mu.Lock()
		turnID := r.activeTurnID
		r.openTools[m.ToolID] = true
		r.mu.Unlock()
		r.emit(func(meta runtime.EventMeta) runtime.Event {
			meta.TurnID = turnID
			return runtime.ToolStartedEvent{EventMeta: meta, ToolUseID: m.ToolID, ToolName: m.ToolName, ToolKind: runtime.ToolRun}
		})
	case "tool_end":
		r.mu.Lock()
		turnID := r.activeTurnID
		delete(r.openTools, m.ToolID)
		r.mu.Unlock()
		r.emit(func(meta runtime.EventMeta) runtime.Event {
			meta.TurnID = turnID
			return runtime.ToolCompletedEvent{EventMeta: meta, ToolUseID: m.ToolID, Output: m.Text}
		})
	case "ix_open":
		r.mu.Lock()
		id := runtime.InteractionID(r.ref.SessionID(), r.holderID, m.NativeKey)
		ev := runtime.InteractionOpenedEvent{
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
		r.openIxs[id] = ev
		if m.SurvivesEnd {
			r.surviveIxs[id] = true
		}
		r.mu.Unlock()
		r.emit(func(meta runtime.EventMeta) runtime.Event {
			ev.EventMeta = meta
			return ev
		})
	case "turn_end":
		st := runtime.TurnStatus(m.Status)
		if st == "" {
			st = runtime.TurnCompleted
		}
		r.mu.Lock()
		turnID := r.activeTurnID
		r.inTurn = false
		r.activeTurnID = ""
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
			ixID := id
			r.emit(func(meta runtime.EventMeta) runtime.Event {
				meta.TurnID = turnID
				return runtime.InteractionClosedEvent{EventMeta: meta, ID: ixID, Reason: runtime.IxExpired}
			})
		}
		r.emit(func(meta runtime.EventMeta) runtime.Event {
			meta.TurnID = turnID
			return runtime.TurnEndedEvent{
				EventMeta:              meta,
				Status:                 st,
				RetainedInteractionIDs: retained,
				NativeAnchor:           m.NativeAnchor,
			}
		})
	default:
		rawCopy := append([]byte(nil), raw...)
		r.emit(func(meta runtime.EventMeta) runtime.Event {
			return runtime.NewRawEvent(meta, "fake:"+m.Type, m.Text, rawCopy)
		})
	}
}

func (r *fakeRunner) settleCrash(ep runtime.ExitPayload, exitSeq uint64) {
	reason := runtime.CloseNormal
	if ep.ExitCode != 0 || ep.Error != "" {
		reason = runtime.CloseCrashed
	}

	r.mu.Lock()
	r.closed = true
	r.exited = true
	r.exitReason = reason
	r.exitCode = ep.ExitCode
	r.exitErr = ep.Error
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
	clear(r.surviveIxs)
	r.lastSeq = exitSeq
	r.mu.Unlock()

	for _, tid := range tools {
		toolID := tid
		r.emit(func(meta runtime.EventMeta) runtime.Event {
			return runtime.ToolCompletedEvent{EventMeta: meta, ToolUseID: toolID, IsError: true, Output: "session crashed"}
		})
	}
	for _, iid := range ixs {
		ixID := iid
		r.emit(func(meta runtime.EventMeta) runtime.Event {
			return runtime.InteractionClosedEvent{EventMeta: meta, ID: ixID, Reason: runtime.IxSessionGone}
		})
	}
	if wasInTurn {
		r.emit(func(meta runtime.EventMeta) runtime.Event {
			return runtime.TurnEndedEvent{EventMeta: meta, Status: runtime.TurnFailed}
		})
	}
	// Emit final checkpoint covering StreamExit.Seq (including exited+reason)
	// immediately BEFORE SessionClosedEvent (v3 #3).
	r.emitCheckpoint()
	r.emit(func(meta runtime.EventMeta) runtime.Event {
		return runtime.SessionClosedEvent{EventMeta: meta, Reason: reason, ExitCode: ep.ExitCode, Err: ep.Error}
	})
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
	if !r.adapter.caps.IdleRelease {
		return false, "idle release unsupported"
	}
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
	return r.snapshotStateLocked()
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
	if when == runtime.WhenSteer && !busy {
		return &runtime.SendResult{Disposition: runtime.DispositionNotThisTurn}, nil
	}
	line, _ := json.Marshal(wireMsg{Type: "send", Text: in.Text, When: string(when), MsgID: "m1"})
	if err := r.tr.Write(ctx, append(line, '\n')); err != nil {
		return nil, err
	}
	if when == runtime.WhenSteer {
		return &runtime.SendResult{MessageID: "m1", Disposition: runtime.DispositionSteered}, nil
	}
	return &runtime.SendResult{MessageID: "m1", Disposition: runtime.DispositionStarted}, nil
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
	if res.Kind == runtime.InteractionPermission && !r.adapter.caps.Approval {
		return runtime.ErrUnsupported
	}
	if err := res.CheckCancel(); err != nil {
		return err
	}
	if res.Cancel && res.Kind == runtime.InteractionPermission {
		return runtime.ErrInvalidOption
	}
	r.mu.Lock()
	_, isOpen := r.openIxs[interactionID]
	if r.resolvedIxs[interactionID] || !isOpen {
		r.mu.Unlock()
		return runtime.ErrInteractionExpired
	}
	savedIx := r.openIxs[interactionID]
	savedSurvive := r.surviveIxs[interactionID]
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
		r.mu.Lock()
		r.openIxs[interactionID] = savedIx
		if savedSurvive {
			r.surviveIxs[interactionID] = true
		}
		delete(r.resolvedIxs, interactionID)
		r.mu.Unlock()
		return err
	}
	r.frameMu.Lock()
	r.emit(func(meta runtime.EventMeta) runtime.Event {
		return runtime.InteractionClosedEvent{EventMeta: meta, ID: interactionID, Reason: runtime.IxResolved}
	})
	r.emitCheckpoint()
	r.frameMu.Unlock()
	return nil
}

func (r *fakeRunner) Reconfigure(_ context.Context, opts runtime.SessionOptions) (*runtime.ReconfigureResult, error) {
	switch opts.CollaborationMode {
	case "", runtime.CollaborationDefault, runtime.CollaborationPlan:
	default:
		return nil, runtime.ErrInvalidOption
	}
	return &runtime.ReconfigureResult{Applied: opts}, nil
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
	hasTurn := !at.IsEmpty()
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
		interactions[len(interactions)-1].Cancel = &CancelExpectation{Unsupported: true}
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
		PrepareHost: func(_ *testing.T, host *FakeHost) {
			if ad.caps.Import {
				es := host.QueueExec(
					RecordingEntry{T: 1, Dir: "out", Line: `{"method":"session/list"}`},
					RecordingEntry{T: 2, Dir: "in", Line: `{"sessions":[{"id":"imp-1","title":"Imported"}]}`},
				)
				es.SetStrict(true)
			}
		},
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
				RecordingEntry{T: 5, Dir: "in", Line: `{"type":"turn_start","trigger":"background_wake","text":"auto"}`},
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
					// Legitimate repeated delta text ("half") after restart must not false-positive;
					// include multi-byte UTF-8 text to exercise arbitrary-byte chunking across runes.
					tr.PushStdoutLine(`{"type":"delta","text":"half"}`)
					tr.PushStdoutLine(`{"type":"message","text":"half done 你好"}`)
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
		TurnIDUniqueness: func(_ *testing.T) TurnIDUniquenessScenario {
			return TurnIDUniquenessScenario{
				Process1: Scenario{
					HolderID: "holder-uniq-p1",
					Transport: readyEntries(
						RecordingEntry{T: 5, Dir: "out", Line: `{"type":"send"}`},
						RecordingEntry{T: 6, Dir: "in", Line: `{"type":"turn_start","text":"turn 1"}`},
						RecordingEntry{T: 7, Dir: "in", Line: `{"type":"turn_end","status":"completed"}`},
						RecordingEntry{T: 8, Dir: "out", Line: `{"type":"send"}`},
						RecordingEntry{T: 9, Dir: "in", Line: `{"type":"turn_start","text":"turn 2"}`},
						RecordingEntry{T: 10, Dir: "in", Line: `{"type":"turn_end","status":"completed"}`},
					),
				},
				AttachNextTurn: func(ctx context.Context, r runtime.Runner, tr *ReplayTransport) error {
					if _, err := r.Send(ctx, runtime.TurnInput{Text: "after attach", When: runtime.WhenNowIfIdle, ClientMsgID: "uniq-attach-1"}); err != nil {
						return err
					}
					tr.PushStdoutLine(`{"type":"turn_start","text":"after attach"}`)
					tr.PushStdoutLine(`{"type":"turn_end","status":"completed"}`)
					return nil
				},
				ResumedProcess: Scenario{
					HolderID: "holder-uniq-p2",
					Transport: readyEntries(
						RecordingEntry{T: 5, Dir: "out", Line: `{"type":"send"}`},
						RecordingEntry{T: 6, Dir: "in", Line: `{"type":"turn_start","text":"turn after resume"}`},
						RecordingEntry{T: 7, Dir: "in", Line: `{"type":"turn_end","status":"completed"}`},
					),
				},
			}
		},
		LateBoundAnchor: func(_ *testing.T) LateBoundAnchorScenario {
			return LateBoundAnchorScenario{
				Scenario: Scenario{
					HolderID: "holder-late-anchor",
					Transport: readyEntries(
						RecordingEntry{T: 5, Dir: "out", Line: `{"type":"send"}`},
						RecordingEntry{T: 6, Dir: "in", Line: `{"type":"turn_start","text":"late anchor"}`},
						RecordingEntry{T: 7, Dir: "in", Line: `{"type":"message","text":"ok"}`},
						RecordingEntry{T: 8, Dir: "in", Line: `{"type":"turn_end","status":"completed","native_anchor":"entry-late-42"}`},
					),
				},
				WantAnchor: "entry-late-42",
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

	t.Run("minimal_watchdog_no_idle_release_adapter", func(t *testing.T) {
		ad := &fakeAdapter{
			kind: runtime.KindGrok,
			caps: runtime.Caps{
				Resume:          true,
				IdleRelease:     false,
				Interrupt:       true,
				CustomDialog:    true,
				WatchdogTimeout: 25 * time.Millisecond,
			},
		}
		RunContractSuite(t, makeFakeSuiteConfig(t, ad))
	})
}

func TestV3HelpersMidUTF8SplitFailNextWriteAndSoftCheckpointWarn(t *testing.T) {
	// 1. findMidUTF8Split locates a byte offset strictly inside a multi-byte UTF-8 rune.
	line := []byte("{\"type\":\"message\",\"text\":\"ok 你好\"}\n")
	pos, ok := findMidUTF8Split(line)
	if !ok {
		t.Fatal("findMidUTF8Split failed on multi-byte UTF-8 line")
	}
	// Splitting at pos produces an incomplete trailing UTF-8 sequence in halfA:
	// string/JSON round-trip corrupts it to U+FFFD, while []byte/base64 preserves it!
	halfA := line[:pos]
	halfB := line[pos:]
	var asStr struct {
		Buf string `json:"buf"`
	}
	asStr.Buf = string(halfA)
	badJSON, _ := json.Marshal(asStr)
	var badBack struct {
		Buf string `json:"buf"`
	}
	_ = json.Unmarshal(badJSON, &badBack)
	if string(append([]byte(badBack.Buf), halfB...)) == string(line) {
		t.Fatalf("expected string-encoded split UTF-8 at pos=%d to corrupt line, but it matched", pos)
	}
	var asBytes struct {
		Buf []byte `json:"buf"`
	}
	asBytes.Buf = halfA
	goodJSON, _ := json.Marshal(asBytes)
	var goodBack struct {
		Buf []byte `json:"buf"`
	}
	_ = json.Unmarshal(goodJSON, &goodBack)
	if string(append(goodBack.Buf, halfB...)) != string(line) {
		t.Fatalf("byte-encoded split UTF-8 round-trip failed: got %q", string(append(goodBack.Buf, halfB...)))
	}

	if _, ok := findMidUTF8Split([]byte("pure ascii line\n")); ok {
		t.Fatal("findMidUTF8Split returned true for pure ASCII")
	}

	// 2. ReplayTransport.FailNextWrite fails exactly once without tripping strict mode or advancing barrier.
	rt := NewReplayTransport(
		RecordingEntry{T: 1, Dir: "out", Line: `{"cmd":"go"}`},
		RecordingEntry{T: 2, Dir: "in", Line: `{"ok":true}`},
	)
	rt.SetStrict(true)
	defer rt.Detach()
	rt.FailNextWrite(errors.New("transient io error"))
	ctx := context.Background()
	if err := rt.Write(ctx, []byte(`{"cmd":"go"}`+"\n")); err == nil || !strings.Contains(err.Error(), "transient io error") {
		t.Fatalf("first Write = %v, want transient io error", err)
	}
	if len(rt.StrictErrors()) != 0 || len(rt.Writes()) != 0 {
		t.Fatalf("failed write mutated strict errors (%v) or writes (%d)", rt.StrictErrors(), len(rt.Writes()))
	}
	if err := rt.Write(ctx, []byte(`{"cmd":"go"}`+"\n")); err != nil {
		t.Fatalf("retry Write after FailNextWrite failed: %v", err)
	}
	f := <-rt.Frames()
	if !strings.Contains(string(f.Data), `"ok":true`) {
		t.Fatalf("unexpected frame after retry: %+v", f)
	}

	// 3. Soft checkpoint size warning logs without failing the test.
	big := make([]byte, CheckpointSizeWarnBytes+64)
	for i := range big {
		big[i] = 'a'
	}
	warnOversizedCheckpoint(t, runtime.CheckpointEvent{
		State: runtime.RunnerState{HolderID: "h1", LastSeq: 1, AdapterState: big},
	})
}

func TestV4NormalizeTurnIDAndHistoryDecoupling(t *testing.T) {
	// 1. normalizeSemanticEvents canonicalizes distinct random TurnIDs across runs
	// while still catching a TurnID that drifts or drops mid-turn after Attach.
	runA := normalizeSemanticEvents([]runtime.Event{
		runtime.TurnStartedEvent{EventMeta: runtime.EventMeta{Seq: 1, TurnID: "t_aaa"}, Prompt: "hi"},
		runtime.TextDeltaEvent{EventMeta: runtime.EventMeta{Seq: 2, TurnID: "t_aaa"}, Delta: "ok"},
		runtime.TurnEndedEvent{EventMeta: runtime.EventMeta{Seq: 3, TurnID: "t_aaa"}, Status: runtime.TurnCompleted, NativeAnchor: "entry-9"},
	})
	runB := normalizeSemanticEvents([]runtime.Event{
		runtime.TurnStartedEvent{EventMeta: runtime.EventMeta{Seq: 10, TurnID: "t_bbb"}, Prompt: "hi"},
		runtime.TextDeltaEvent{EventMeta: runtime.EventMeta{Seq: 11, TurnID: "t_bbb"}, Delta: "ok"},
		runtime.TurnEndedEvent{EventMeta: runtime.EventMeta{Seq: 12, TurnID: "t_bbb"}, Status: runtime.TurnCompleted, NativeAnchor: "entry-9"},
	})
	if !reflect.DeepEqual(runA, runB) {
		t.Fatalf("equivalent runs with distinct random TurnIDs diverged:\nA: %#v\nB: %#v", runA, runB)
	}
	drifted := normalizeSemanticEvents([]runtime.Event{
		runtime.TurnStartedEvent{EventMeta: runtime.EventMeta{Seq: 1, TurnID: "t_aaa"}, Prompt: "hi"},
		runtime.TextDeltaEvent{EventMeta: runtime.EventMeta{Seq: 2, TurnID: "t_drifted"}, Delta: "ok"},
		runtime.TurnEndedEvent{EventMeta: runtime.EventMeta{Seq: 3, TurnID: "t_drifted"}, Status: runtime.TurnCompleted, NativeAnchor: "entry-9"},
	})
	if reflect.DeepEqual(runA, drifted) {
		t.Fatalf("normalizeSemanticEvents failed to catch mid-turn TurnID drift after Attach")
	}

	// 2. ReadHistory TurnID ("h:<anchor>") intentionally differs from live TurnID,
	// and UnstableAnchors=true is supported cleanly on HistoryBatch.
	ad := &fakeAdapter{kind: runtime.KindPi, caps: runtime.Caps{ReadNativeHistory: true}}
	hb, err := ad.ReadHistory(context.Background(), NewFakeHost(t), runtime.SessionRef{Agent: runtime.KindPi, NativeID: "s1"}, "", "")
	if err != nil {
		t.Fatalf("ReadHistory: %v", err)
	}
	if hb.UnstableAnchors {
		t.Fatalf("expected UnstableAnchors=false for anchored ReadHistory")
	}
	ts, ok := hb.Events[0].(runtime.TurnStartedEvent)
	if !ok || ts.Meta().TurnID != "h:entry-1" || ts.NativeAnchor != "entry-1" {
		t.Fatalf("unexpected ReadHistory TurnStartedEvent: %#v", hb.Events[0])
	}
}
