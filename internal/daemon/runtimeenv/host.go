package runtimeenv

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// FileStore is the subset of *daemon.Files used by runtimeenv so inbox, blob
// storage, and shared files stay unified with the daemon without import cycles.
type FileStore interface {
	Put(m *pb.PutFile) (have bool, err error)
	Read(m *pb.ReadBlob) (*pb.BlobPart, error)
	Inbox(sessionID string, a *pb.Attachment) (string, error)
	InboxDir(sessionID string) string
	Adopt(sessionID string, atts []*pb.Attachment)
	Annotate(items []*pb.Item)
	StoreBlob(mime string, data []byte) (blobID string, err error)
	ReadBlobBytes(sessionID, blobID string) (mime string, data []byte, err error)
	Share(path string) (*pb.Attachment, error)
	Fetchable(path string) bool
}

// DaemonHost implements runtime.Host for production and test runs.
// It enforces R8 environment sanitization, injects Bonfire process identity
// variables, hides console windows on Windows via sysproc.HideWindow, and
// delegates long-lived spawns to a HolderManager.
type DaemonHost struct {
	envID      string
	homeDir    string
	socketPath string
	stateDir   string
	holders    HolderManager
	files      FileStore
	now        func() time.Time
	environ    func() []string
	lookPath   func(string) (string, error)
	executable func() (string, error)

	// Per-session overrides for Spawn (used when spawning a session so the
	// holder process receives the session's canonical ID, session token, and
	// wrapped durableTransport) and sessionID -> immutable sessionKey mapping
	// for inbox stability across SessionBound renames (B9).
	mu             sync.Mutex
	sessionContext map[string]spawnSessionContext
	sessionKeys    map[string]string
}

type spawnSessionContext struct {
	sessionID string
	token     string
	onSpawned func(res runtime.SpawnResult, dt *durableTransport)
}

// HostOptions configures a DaemonHost.
type HostOptions struct {
	EnvID      string
	HomeDir    string
	SocketPath string
	StateDir   string
	Holders    HolderManager
	Files      FileStore
	Now        func() time.Time
	Environ    func() []string
	LookPath   func(string) (string, error)
}

// NewDaemonHost constructs a runtime.Host backed by the daemon's directories,
// FileStore, and HolderManager.
func NewDaemonHost(opts HostOptions) *DaemonHost {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Environ == nil {
		opts.Environ = os.Environ
	}
	if opts.LookPath == nil {
		opts.LookPath = exec.LookPath
	}
	if opts.Holders == nil {
		opts.Holders = StubHolderManager{}
	}
	if opts.StateDir == "" && opts.HomeDir != "" {
		opts.StateDir = filepath.Join(opts.HomeDir, "runtime")
	}
	if opts.SocketPath == "" && opts.HomeDir != "" {
		opts.SocketPath = filepath.Join(opts.HomeDir, "run", "daemon.sock")
	}
	return &DaemonHost{
		envID:          opts.EnvID,
		homeDir:        opts.HomeDir,
		socketPath:     opts.SocketPath,
		stateDir:       opts.StateDir,
		holders:        opts.Holders,
		files:          opts.Files,
		now:            opts.Now,
		environ:        opts.Environ,
		lookPath:       opts.LookPath,
		executable:     os.Executable,
		sessionContext: map[string]spawnSessionContext{},
		sessionKeys:    map[string]string{},
	}
}

func (h *DaemonHost) bindSessionKey(sessionID, sessionKey string) {
	if sessionID == "" || sessionKey == "" {
		return
	}
	h.mu.Lock()
	h.sessionKeys[sessionID] = sessionKey
	h.mu.Unlock()
}

func (h *DaemonHost) unbindSessionKey(sessionID string) {
	if sessionID == "" {
		return
	}
	h.mu.Lock()
	delete(h.sessionKeys, sessionID)
	h.mu.Unlock()
}

func (h *DaemonHost) inboxKey(sessionID string) string {
	h.mu.Lock()
	key := h.sessionKeys[sessionID]
	h.mu.Unlock()
	if key != "" {
		return key
	}
	return sessionID
}

func (h *DaemonHost) setSpawnContext(sessionKey string, sc spawnSessionContext) {
	h.mu.Lock()
	h.sessionContext[sessionKey] = sc
	h.mu.Unlock()
}

func (h *DaemonHost) clearSpawnContext(sessionKey string) {
	h.mu.Lock()
	delete(h.sessionContext, sessionKey)
	h.mu.Unlock()
}

func (h *DaemonHost) ambientEnvMap() map[string]string {
	env := h.environ()
	m := make(map[string]string, len(env))
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok {
			m[k] = v
		}
	}
	return m
}

// BaseEnv returns a sanitized copy of the host environment per Decision R8.
func (h *DaemonHost) BaseEnv() map[string]string {
	return runtime.SanitizeEnv(h.ambientEnvMap(), nil)
}

// buildEnv constructs the child process environment: R8-sanitized ambient env,
// adapter overlay specEnv, and Bonfire identity variables.
func (h *DaemonHost) buildEnv(specEnv map[string]string, sessionID, token string) map[string]string {
	merged := runtime.SanitizeEnv(h.ambientEnvMap(), specEnv)
	if h.envID != "" {
		merged["BONFIRE_ENV_ID"] = h.envID
	}
	if sessionID != "" {
		merged["BONFIRE_SESSION_ID"] = sessionID
	}
	if h.homeDir != "" {
		merged["BONFIRE_HOME"] = h.homeDir
	}
	if h.socketPath != "" {
		merged["BONFIRE_SOCKET"] = h.socketPath
	}
	if token != "" {
		merged["BONFIRE_SESSION_TOKEN"] = token
	}
	exe := ""
	if h.executable != nil {
		if p, err := h.executable(); err == nil {
			exe = p
		}
	}
	prependSelfDirToPath(merged, exe)
	return merged
}

// prependSelfDirToPath puts the directory of the running bonfire first on PATH
// so a daemon started from a shell still lets agents find `bonfire team`.
// LaunchAgent copies the install-time PATH (which may already include
// ~/.bonfire/bin); this covers the case that copy never ran. Windows keeps
// the existing Path/PATH key.
func prependSelfDirToPath(env map[string]string, exe string) {
	if exe == "" {
		return
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil && resolved != "" {
		exe = resolved
	}
	dir := filepath.Dir(exe)
	if dir == "" || dir == "." {
		return
	}
	key, rest := pathKeyAndValue(env)
	sep := string(os.PathListSeparator)
	if rest == "" {
		env[key] = dir
		return
	}
	if strings.Split(rest, sep)[0] == dir {
		return
	}
	env[key] = dir + sep + rest
}

func pathKeyAndValue(env map[string]string) (key, value string) {
	key = "PATH"
	for k, v := range env {
		if k == "PATH" {
			return k, v
		}
		if strings.EqualFold(k, "PATH") {
			key, value = k, v
		}
	}
	return key, value
}

// Spawn launches a long-lived agent inside a holder process with sanitized env
// and Bonfire identity variables, wrapping the returned Transport in a
// durableTransport for H4 persist-before-Ack enforcement.
func (h *DaemonHost) Spawn(ctx context.Context, sessionKey string, spec runtime.LaunchSpec) (runtime.SpawnResult, error) {
	h.mu.Lock()
	sc := h.sessionContext[sessionKey]
	h.mu.Unlock()

	spawnSpec := runtime.LaunchSpec{
		Argv: append([]string(nil), spec.Argv...),
		Cwd:  spec.Cwd,
		Env:  h.buildEnv(spec.Env, sc.sessionID, sc.token),
	}
	res, err := h.holders.Spawn(ctx, sessionKey, spawnSpec)
	if err != nil {
		return runtime.SpawnResult{}, err
	}
	dt := newDurableTransport(res.Transport, 0)
	wrapped := runtime.SpawnResult{
		Transport: dt,
		HolderID:  res.HolderID,
	}
	if sc.onSpawned != nil {
		sc.onSpawned(wrapped, dt)
	}
	return wrapped, nil
}

// RunOnce executes a short-lived auxiliary command without a holder, using R8
// sanitized env, process-group / Windows Job Object containment, bounded pipe
// drain, and sysproc.HideWindow on Windows.
func (h *DaemonHost) RunOnce(ctx context.Context, spec runtime.LaunchSpec) ([]byte, []byte, int, error) {
	merged := runtime.SanitizeEnv(h.ambientEnvMap(), spec.Env)
	return runOSOnce(ctx, spec, merged)
}

// Exec starts a short-lived interactive child process without a holder for
// passive bidirectional queries (e.g. JSON-RPC session/list, session/load,
// thread/list, thread/turns/list, version/model probing). Canceling ctx or
// calling Close kills the entire child process group; console windows are
// hidden on Windows and stderr is drained continuously.
func (h *DaemonHost) Exec(ctx context.Context, spec runtime.LaunchSpec) (runtime.ExecStream, error) {
	merged := runtime.SanitizeEnv(h.ambientEnvMap(), spec.Env)
	return startOSExecStream(ctx, spec, merged)
}

func mapToEnviron(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k, v := range m {
		out = append(out, k+"="+v)
	}
	return out
}

// LookupBinary resolves name using the configured LookPath.
func (h *DaemonHost) LookupBinary(name string) (string, error) {
	return h.lookPath(name)
}

// StateDir returns the writable runtime state directory.
func (h *DaemonHost) StateDir() string {
	if h.stateDir != "" {
		_ = os.MkdirAll(h.stateDir, 0o700)
	}
	return h.stateDir
}

// InboxDir returns the session's attachment inbox directory, keyed by the
// session's immutable sessionKey when bound so provisional->real SessionBound
// renames never move attachments outside ExtraReadDirs.
func (h *DaemonHost) InboxDir(sessionID string) string {
	key := h.inboxKey(sessionID)
	if h.files != nil {
		return h.files.InboxDir(key)
	}
	if h.stateDir == "" {
		return ""
	}
	dir := filepath.Join(h.stateDir, "inbox", safeFileKey(key))
	_ = os.MkdirAll(dir, 0o700)
	return dir
}

// StoreBlob persists image/file bytes and returns its 32-hex SHA-256 blob ID.
func (h *DaemonHost) StoreBlob(mime string, data []byte) (string, error) {
	if h.files != nil {
		return h.files.StoreBlob(mime, data)
	}
	sum := sha256.Sum256(data)
	id := hex.EncodeToString(sum[:16])
	if h.stateDir == "" {
		return id, nil
	}
	dir := filepath.Join(h.stateDir, "blobs")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	dst := filepath.Join(dir, id+".bin")
	if err := os.WriteFile(dst, data, 0o600); err != nil {
		return "", err
	}
	return id, nil
}

// ReadBlob loads bytes of an uploaded attachment or stored blob.
func (h *DaemonHost) ReadBlob(sessionID, blobID string) (string, []byte, error) {
	key := h.inboxKey(sessionID)
	if h.files != nil {
		if mime, data, err := h.files.ReadBlobBytes(key, blobID); err == nil {
			return mime, data, nil
		}
		if key != sessionID {
			return h.files.ReadBlobBytes(sessionID, blobID)
		}
		return h.files.ReadBlobBytes(key, blobID)
	}
	if h.stateDir == "" {
		return "", nil, fmt.Errorf("runtimeenv: blob %q not found", blobID)
	}
	b, err := os.ReadFile(filepath.Join(h.stateDir, "blobs", safeFileKey(blobID)+".bin"))
	if err != nil {
		return "", nil, err
	}
	return "application/octet-stream", b, nil
}

// Now returns the host clock.
func (h *DaemonHost) Now() time.Time {
	return h.now()
}

// cloneMap returns a shallow copy of m (or nil if empty).
func cloneMap(m map[string]string) map[string]string {
	if len(m) == 0 {
		return nil
	}
	return maps.Clone(m)
}
