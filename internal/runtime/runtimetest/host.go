package runtimetest

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// SpawnCall records one Host.Spawn invocation for assertions.
type SpawnCall struct {
	SessionKey string
	Spec       runtime.LaunchSpec
	MergedEnv  map[string]string
	HolderID   string
}

// ExecCall records one Host.Exec invocation for assertions.
type ExecCall struct {
	Spec      runtime.LaunchSpec
	MergedEnv map[string]string
	Stream    *ReplayExecStream // non-nil when backed by ReplayExecStream
}

type storedBlob struct {
	mime string
	data []byte
}

// FakeHost is a deterministic in-memory runtime.Host for adapter tests.
type FakeHost struct {
	stateDir string
	inboxDir string

	mu         sync.Mutex
	ambientEnv map[string]string
	binaries   map[string]string
	blobs      map[string]storedBlob // blobID -> data
	sessBlobs  map[string]storedBlob // sessionID + "/" + blobID -> data
	spawns     []SpawnCall
	runOnces   []runtime.LaunchSpec
	execs      []ExecCall
	execQueue  []*ReplayExecStream
	now        time.Time
	holderSeq  int

	OnSpawn   func(ctx context.Context, sessionKey string, spec runtime.LaunchSpec) (runtime.SpawnResult, error)
	OnRunOnce func(ctx context.Context, spec runtime.LaunchSpec) (stdout, stderr []byte, exitCode int, err error)
	OnExec    func(ctx context.Context, spec runtime.LaunchSpec) (runtime.ExecStream, error)
}

// NewFakeHost creates a FakeHost backed by t.TempDir() and pre-seeded with dirty
// ambient variables (HERDR_*, CLAUDECODE, etc.) so BaseEnv / Spawn sanitization is
// continuously exercised.
func NewFakeHost(t testing.TB) *FakeHost {
	t.Helper()
	root := t.TempDir()
	state := filepath.Join(root, "state")
	inbox := filepath.Join(root, "inbox")
	home := filepath.Join(root, "home")
	if err := os.MkdirAll(state, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(inbox, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	return &FakeHost{
		stateDir: state,
		inboxDir: inbox,
		ambientEnv: map[string]string{
			"HOME":                    home,
			"USERPROFILE":             home,
			"PATH":                    "/usr/local/bin:/usr/bin:/bin",
			"ANTHROPIC_BASE_URL":      "https://api.example.com",
			"BONFIRE_ENV_ID":          "runtime:test",
			"CLAUDE_CODE_USE_BEDROCK": "0",
			"CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY": "1",
			"HERDR_SOCKET":                 "/tmp/dirty-herdr.sock",
			"HERDR_PANE":                   "w1:p1",
			"CLAUDECODE":                   "1",
			"CLAUDE_PID":                   "99999",
			"CLAUDE_EFFORT":                "high",
			"CLAUDE_CODE_ENTRYPOINT":       "cli",
			"CLAUDE_CODE_SESSION_ID":       "dirty-sess",
			"CLAUDE_CODE_CHILD_SESSION":    "1",
			"CLAUDE_CODE_MESSAGING_PORT":   "9999",
			"CLAUDE_CODE_SESSION_ATTENDED": "1",
			"CLAUDE_CODE_EXECPATH":         "/usr/local/bin/claude",
			"CLAUDE_CODE_SSE_PORT":         "8888",
			"PI_SESSION_ID":                "dirty-pi-session",
		},
		binaries:  map[string]string{},
		blobs:     map[string]storedBlob{},
		sessBlobs: map[string]storedBlob{},
		now:       time.Unix(1_750_000_000, 0).UTC(),
	}
}

// SetAmbientEnv replaces the simulated ambient environment before sanitization.
func (h *FakeHost) SetAmbientEnv(env map[string]string) {
	h.mu.Lock()
	h.ambientEnv = maps.Clone(env)
	h.mu.Unlock()
}

// AmbientEnvCopy returns a copy of the unsanitized ambient environment for assertions.
func (h *FakeHost) AmbientEnvCopy() map[string]string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return maps.Clone(h.ambientEnv)
}

// SetBinary maps a binary name for LookupBinary.
func (h *FakeHost) SetBinary(name, fullPath string) {
	h.mu.Lock()
	h.binaries[name] = fullPath
	h.mu.Unlock()
}

// SeedBlob pre-populates an attachment readable via ReadBlob(sessionID, blobID).
func (h *FakeHost) SeedBlob(sessionID, blobID, mime string, data []byte) {
	cp := make([]byte, len(data))
	copy(cp, data)
	h.mu.Lock()
	h.sessBlobs[sessionID+"/"+blobID] = storedBlob{mime: mime, data: cp}
	h.mu.Unlock()
}

// Advance moves the fake clock forward by d.
func (h *FakeHost) Advance(d time.Duration) {
	h.mu.Lock()
	h.now = h.now.Add(d)
	h.mu.Unlock()
}

// Spawn records the call, applies runtime.SanitizeEnv, and delegates to OnSpawn.
func (h *FakeHost) Spawn(ctx context.Context, sessionKey string, spec runtime.LaunchSpec) (runtime.SpawnResult, error) {
	h.mu.Lock()
	merged := runtime.SanitizeEnv(h.ambientEnv, spec.Env)
	onSpawn := h.OnSpawn
	h.holderSeq++
	defaultHolderID := fmt.Sprintf("holder-%04d", h.holderSeq)
	h.mu.Unlock()

	var res runtime.SpawnResult
	var err error
	if onSpawn != nil {
		res, err = onSpawn(ctx, sessionKey, spec)
	} else {
		res = runtime.SpawnResult{
			Transport: NewManualTransport(),
			HolderID:  defaultHolderID,
		}
	}
	if err == nil && res.HolderID == "" {
		res.HolderID = defaultHolderID
	}

	h.mu.Lock()
	h.spawns = append(h.spawns, SpawnCall{
		SessionKey: sessionKey,
		Spec:       spec,
		MergedEnv:  merged,
		HolderID:   res.HolderID,
	})
	h.mu.Unlock()
	return res, err
}

// RunOnce records the call and delegates to OnRunOnce.
func (h *FakeHost) RunOnce(ctx context.Context, spec runtime.LaunchSpec) ([]byte, []byte, int, error) {
	h.mu.Lock()
	h.runOnces = append(h.runOnces, spec)
	fn := h.OnRunOnce
	h.mu.Unlock()
	if fn != nil {
		return fn(ctx, spec)
	}
	return nil, nil, 0, nil
}

// QueueExec creates a ReplayExecStream from recording entries and enqueues it
// for the next Host.Exec call (when OnExec is nil). Callers can configure
// SetStrict / SetCanonicalize on the returned stream.
func (h *FakeHost) QueueExec(entries ...RecordingEntry) *ReplayExecStream {
	s := NewReplayExecStream(entries...)
	h.QueueExecStream(s)
	return s
}

// QueueExecStream enqueues a prepared ReplayExecStream for the next Host.Exec call.
func (h *FakeHost) QueueExecStream(s *ReplayExecStream) {
	h.mu.Lock()
	h.execQueue = append(h.execQueue, s)
	h.mu.Unlock()
}

// Exec records the call, applies runtime.SanitizeEnv, and returns either OnExec's
// result or the next stream queued via QueueExec / QueueExecStream.
func (h *FakeHost) Exec(ctx context.Context, spec runtime.LaunchSpec) (runtime.ExecStream, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	h.mu.Lock()
	merged := runtime.SanitizeEnv(h.ambientEnv, spec.Env)
	fn := h.OnExec
	var queued *ReplayExecStream
	if fn == nil && len(h.execQueue) > 0 {
		queued = h.execQueue[0]
		h.execQueue = h.execQueue[1:]
	}
	h.mu.Unlock()

	var stream runtime.ExecStream
	var err error
	if fn != nil {
		stream, err = fn(ctx, spec)
	} else if queued != nil {
		stream = queued
	} else {
		err = errors.New("runtimetest: no Exec handler or recording queued")
	}
	if err != nil {
		h.mu.Lock()
		h.execs = append(h.execs, ExecCall{Spec: spec, MergedEnv: merged})
		h.mu.Unlock()
		return nil, err
	}
	rs, _ := stream.(*ReplayExecStream)
	if rs != nil {
		rs.bindContext(ctx)
	}
	h.mu.Lock()
	h.execs = append(h.execs, ExecCall{
		Spec:      spec,
		MergedEnv: merged,
		Stream:    rs,
	})
	h.mu.Unlock()
	return stream, nil
}

// LookupBinary resolves a binary from the configured map.
func (h *FakeHost) LookupBinary(name string) (string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if p, ok := h.binaries[name]; ok {
		return p, nil
	}
	return "", fmt.Errorf("binary %q not found", name)
}

// BaseEnv returns a sanitized copy of the host's base environment.
func (h *FakeHost) BaseEnv() map[string]string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return runtime.SanitizeEnv(h.ambientEnv, nil)
}

// StateDir returns the temporary writable state directory.
func (h *FakeHost) StateDir() string { return h.stateDir }

// InboxDir returns a writable directory for the session's attachments.
func (h *FakeHost) InboxDir(sessionID string) string {
	dir := filepath.Join(h.inboxDir, sanitizeDirName(sessionID))
	_ = os.MkdirAll(dir, 0o755)
	return dir
}

func sanitizeDirName(s string) string {
	if s == "" {
		return "default"
	}
	out := make([]byte, len(s))
	for i := range len(s) {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' {
			out[i] = c
		} else {
			out[i] = '_'
		}
	}
	return string(out)
}

// StoreBlob stores bytes in memory keyed by the first 32 hex digits of SHA-256.
func (h *FakeHost) StoreBlob(mime string, data []byte) (string, error) {
	sum := sha256.Sum256(data)
	id := hex.EncodeToString(sum[:16])
	cp := make([]byte, len(data))
	copy(cp, data)
	h.mu.Lock()
	h.blobs[id] = storedBlob{mime: mime, data: cp}
	h.mu.Unlock()
	return id, nil
}

// ReadBlob retrieves a seeded session attachment or stored blob.
func (h *FakeHost) ReadBlob(sessionID, blobID string) (string, []byte, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if b, ok := h.sessBlobs[sessionID+"/"+blobID]; ok {
		cp := make([]byte, len(b.data))
		copy(cp, b.data)
		return b.mime, cp, nil
	}
	if b, ok := h.blobs[blobID]; ok {
		cp := make([]byte, len(b.data))
		copy(cp, b.data)
		return b.mime, cp, nil
	}
	return "", nil, errors.New("runtimetest: blob not found")
}

// Now returns the fake clock time.
func (h *FakeHost) Now() time.Time {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.now
}

// SpawnCount returns the number of Spawn calls recorded so far.
func (h *FakeHost) SpawnCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.spawns)
}

// RunOnceCount returns the number of RunOnce calls recorded so far.
func (h *FakeHost) RunOnceCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.runOnces)
}

// ExecCount returns the number of Exec calls recorded so far.
func (h *FakeHost) ExecCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.execs)
}

// ExecCalls returns a copy of all recorded Exec calls.
func (h *FakeHost) ExecCalls() []ExecCall {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]ExecCall, len(h.execs))
	copy(out, h.execs)
	return out
}

// LastExec returns the most recent ExecCall, if any.
func (h *FakeHost) LastExec() (ExecCall, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.execs) == 0 {
		return ExecCall{}, false
	}
	return h.execs[len(h.execs)-1], true
}

// LastSpawn returns the most recent SpawnCall, if any.
func (h *FakeHost) LastSpawn() (SpawnCall, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.spawns) == 0 {
		return SpawnCall{}, false
	}
	return h.spawns[len(h.spawns)-1], true
}

// ResetCalls clears recorded Spawn, RunOnce, and Exec histories.
func (h *FakeHost) ResetCalls() {
	h.mu.Lock()
	h.spawns = nil
	h.runOnces = nil
	h.execs = nil
	h.mu.Unlock()
}
