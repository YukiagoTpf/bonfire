package runtimeenv

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/holder"
	holderclient "github.com/YukiagoTpf/bonfire/internal/holder/client"
	"github.com/YukiagoTpf/bonfire/internal/holder/discovery"
	"github.com/YukiagoTpf/bonfire/internal/holder/holderbin"
	holderproto "github.com/YukiagoTpf/bonfire/internal/holder/protocol"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/sysproc"
)

// ErrHolderBinaryMissing reports that the versioned bonfire-holder helper binary
// cannot be found on this computer. mapRuntimeError unwraps it so adapter
// prefixes (e.g. "pi: spawn: ") are never shown to users.
var ErrHolderBinaryMissing = errors.New("这台电脑上缺少 bonfire 的组件，请在电脑上运行 bonfire update")

var errHolderSpawnFailed = errors.New("runtimeenv: holder failed to start")

var terminateHolderFunc = terminateVerifiedHolderProcess

type procIdentityState int

const (
	procDead procIdentityState = iota
	procMatched
	procRecycled
	procUnverifiable
	procPermDenied
)

// procIdentity names one process: its pid and the start record read while
// the pid was known to be that process (discovery.ProcessStartID where the
// kernel has one, discovery.ProcessStartedAt). A pid alone names whatever
// process has it now.
type procIdentity struct {
	pid     int
	startID string
	started time.Time
}

// known reports whether id has a start record to compare a pid with.
func (id procIdentity) known() bool {
	return id.pid > 0 && (id.startID != "" || !id.started.IsZero())
}

func holderIdentity(meta discovery.Metadata) procIdentity {
	return procIdentity{pid: meta.PID, startID: meta.ProcessStartID, started: meta.ProcessStartedAt}
}

// recordedAgentIdentity is the agent as the holder recorded it; not known
// in holder.json from holders that predate the record (R5 #1).
func recordedAgentIdentity(meta discovery.Metadata) procIdentity {
	if meta.AgentPID <= 0 {
		return procIdentity{}
	}
	return procIdentity{pid: meta.AgentPID, startID: meta.AgentProcessStartID, started: meta.AgentProcessStartedAt}
}

// ProcessHolderManager manages real out-of-process bonfire-holder workers using
// internal/holder/client and internal/holder/discovery.
type ProcessHolderManager struct {
	homeDir     string
	sessionsDir string
	runDir      string
	binary      string
	log         *slog.Logger
}

// NewProcessHolderManager constructs a production HolderManager rooted at homeDir.
// holderBinary optionally overrides the bonfire-holder executable path; when empty,
// Spawn looks first at holderbin.InstalledPath(homeDir, protocol.Version, GOOS)
// and then beside the running executable via holderbin.FindBeside.
func NewProcessHolderManager(homeDir, holderBinary string) *ProcessHolderManager {
	return &ProcessHolderManager{
		homeDir:     homeDir,
		sessionsDir: filepath.Join(homeDir, "sessions"),
		runDir:      filepath.Join(homeDir, "run"),
		binary:      holderBinary,
		log:         slog.Default(),
	}
}

func (m *ProcessHolderManager) resolveBinary() (string, error) {
	if m.binary != "" {
		return m.binary, nil
	}
	major := holderproto.Version
	goos := goruntime.GOOS
	goarch := goruntime.GOARCH

	// 1. Installed protocol-major versioned holder under <home>/bin/bonfire-holder-<major>[.exe].
	var installed string
	if m.homeDir != "" {
		installed = holderbin.InstalledPath(m.homeDir, major, goos)
		if info, err := os.Stat(installed); err == nil && info.Mode().IsRegular() {
			return installed, nil
		}
	}
	// 2. Development/dist holder shipped beside the running executable (e.g. bin/).
	if exe, err := os.Executable(); err == nil {
		if found := holderbin.FindBeside(exe, major, goos, goarch); found != "" {
			return found, nil
		}
	}
	// Never fall back to an unversioned bonfire-holder on PATH.
	name := holderbin.InstalledName(major, goos)
	m.log.Error("bonfire-holder binary not found", "expected_name", name, "installed_path", installed)
	return "", ErrHolderBinaryMissing
}

// Spawn launches a detached bonfire-holder for sessionKey, waits for it to become
// ready, connects via internal/holder/client, and returns its Transport and HolderID.
func (m *ProcessHolderManager) Spawn(ctx context.Context, sessionKey string, spec runtime.LaunchSpec) (runtime.SpawnResult, error) {
	if len(spec.Argv) == 0 {
		return runtime.SpawnResult{}, errors.New("runtimeenv: holder Spawn requires non-empty argv")
	}
	bin, err := m.resolveBinary()
	if err != nil {
		return runtime.SpawnResult{}, err
	}
	holderID, err := holder.NewID()
	if err != nil {
		return runtime.SpawnResult{}, fmt.Errorf("runtimeenv: generate holder id: %w", err)
	}
	cwd := spec.Cwd
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	// Give each holder instance its own directory under sessionsDir so an exiting
	// holder's post-Ack cleanup can never race with a freshly woken holder for the
	// same sessionKey.
	dirKey := sessionKey + "__" + holderID[:8]
	args := []string{
		"-id", holderID,
		"-session", dirKey,
		"-sessions-dir", m.sessionsDir,
		"-run-dir", m.runDir,
		"-cwd", cwd,
		"--",
	}
	args = append(args, spec.Argv...)

	cmd := exec.CommandContext(ctx, bin, args...)
	sysproc.HideWindow(cmd)
	if len(spec.Env) > 0 {
		envCopy := cloneMap(spec.Env)
		if envCopy["BONFIRE_HOME"] == "" && m.homeDir != "" {
			envCopy["BONFIRE_HOME"] = m.homeDir
		}
		cmd.Env = mapToEnviron(envCopy)
	}
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Run(); err != nil {
		msg := bytes.TrimSpace(out.Bytes())
		// Log raw holder stderr locally only; never forward stderr or local paths to hub/App.
		m.log.Error("bonfire-holder failed to start", "holder", holderID, "err", err, "stderr", string(msg))
		return runtime.SpawnResult{}, fmt.Errorf("%w: %w", errHolderSpawnFailed, err)
	}

	sessionDir := filepath.Join(m.sessionsDir, dirKey)
	meta, err := discovery.Load(discovery.Path(sessionDir))
	if err != nil {
		return runtime.SpawnResult{}, fmt.Errorf("runtimeenv: load holder metadata: %w", err)
	}
	if meta.HolderID != holderID {
		return runtime.SpawnResult{}, fmt.Errorf("runtimeenv: holder id mismatch: got %s, want %s", meta.HolderID, holderID)
	}
	c, err := holderclient.Connect(ctx, meta, holderclient.Options{LastAckSeq: 0})
	if err != nil {
		return runtime.SpawnResult{}, fmt.Errorf("runtimeenv: connect holder %s: %w", holderID, err)
	}
	return runtime.SpawnResult{
		Transport: newHolderClientTransport(c),
		HolderID:  holderID,
	}, nil
}

// Connect attaches to a live holder process or opens a retained completed_unacked /
// terminated spool for replay starting after lastAckSeq.
func (m *ProcessHolderManager) Connect(ctx context.Context, holderID string, lastAckSeq uint64) (runtime.Transport, error) {
	entry, err := m.findEntry(holderID)
	if err != nil {
		return nil, err
	}
	if entry.Metadata.Status == discovery.StatusRunning {
		c, err := holderclient.Connect(ctx, entry.Metadata, holderclient.Options{LastAckSeq: lastAckSeq})
		if err != nil {
			return nil, err
		}
		return newHolderClientTransport(c), nil
	}
	frames, err := holderclient.ReadCompleted(entry, lastAckSeq)
	if err != nil {
		return nil, err
	}
	return newCompletedSpoolTransport(entry, frames), nil
}

// Scan discovers live holders and retained completed_unacked / terminated spools.
func (m *ProcessHolderManager) Scan(_ context.Context) ([]SurvivingHolder, error) {
	entries, issues, err := discovery.ScanWithIssues(m.sessionsDir)
	if err != nil {
		return nil, err
	}
	for _, iss := range issues {
		m.log.Warn("holder discovery issue", "session_dir", iss.SessionDir, "err", iss.Err)
	}
	out := make([]SurvivingHolder, 0, len(entries))
	for _, entry := range entries {
		meta := entry.Metadata
		sk := filepath.Base(entry.SessionDir)
		if prefix, _, ok := strings.Cut(sk, "__"); ok && prefix != "" {
			sk = prefix
		}
		out = append(out, SurvivingHolder{
			HolderID:         meta.HolderID,
			SessionKey:       sk,
			SessionDir:       entry.SessionDir,
			SocketPath:       meta.Socket,
			Command:          slices.Clone(meta.Config.Command),
			Alive:            meta.Status == discovery.StatusRunning,
			CompletedUnacked: meta.Status == discovery.StatusCompletedUnacked || meta.Status == discovery.StatusTerminated,
			Terminated:       meta.Status == discovery.StatusTerminated,
			ExitError:        meta.Error,
		})
	}
	return out, nil
}

// Cleanup deletes retained spool/metadata/socket files for holderID after
// confirming from raw holder.json (never ScanWithIssues rewrites) that neither
// the holder nor its managed agent process group is still running (R4 #5).
func (m *ProcessHolderManager) Cleanup(_ context.Context, holderID string) error {
	entry, err := m.findRawEntry(holderID)
	if err != nil {
		if errors.Is(err, runtime.ErrNotFound) {
			return nil
		}
		return err
	}
	meta := entry.Metadata
	if meta.Status == discovery.StatusRunning {
		state, checkErr := checkHolderProcess(meta)
		switch state {
		case procPermDenied:
			return fmt.Errorf("runtimeenv: holder %s (pid %d): %w", holderID, meta.PID, os.ErrPermission)
		case procMatched, procUnverifiable:
			return fmt.Errorf("runtimeenv: holder %s (pid %d) is still running or unverifiable; refusing to delete its directory: %v", holderID, meta.PID, checkErr)
		}
		if discovery.HolderAlive(meta) {
			return fmt.Errorf("runtimeenv: holder %s (pid %d) is still running; refusing to delete its directory", holderID, meta.PID)
		}
		if agentErr := checkAgentAliveError(recordedAgentIdentity(meta)); agentErr != nil {
			return fmt.Errorf("runtimeenv: holder %s agent still alive; refusing to delete its directory: %w", holderID, agentErr)
		}
	}
	if meta.Socket != "" {
		_ = os.Remove(meta.Socket)
	}
	return os.RemoveAll(entry.SessionDir)
}

// StopHolder terminates a live holder (connecting at greeting.NewestSeq so
// spool compaction never causes ErrReplayGap), waits for it to exit with a
// verified PID/ProcessStartID fallback plus agent process-group cleanup on
// Unix (R4 #3), and deletes its directory and socket ONLY after confirming from
// raw holder.json (R4 #5) that both holder and agent processes have exited.
//
// Signals reach only processes whose start record still matches: the holder
// by holder.json, the agent by the start record its holder wrote, or, for
// holder.json from an older holder, by being the child of the holder this
// call verified and is about to kill (R5 #1). Every wait stops when ctx is
// done; the directory then stays for a later call (R5 #8).
func (m *ProcessHolderManager) StopHolder(ctx context.Context, holderID string, force bool) error {
	entry, err := m.findRawEntry(holderID)
	if err != nil {
		if errors.Is(err, runtime.ErrNotFound) {
			return nil
		}
		return err
	}
	meta := entry.Metadata
	agent := recordedAgentIdentity(meta)
	if meta.Status == discovery.StatusRunning {
		if err := ctx.Err(); err != nil {
			return stopInterrupted(holderID, err)
		}
		// 1. Preferred path: connect without replay (FromNewest) so Terminate +
		//    final Ack cleanly shuts down both the agent process group and holder.
		cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		c, connErr := holderclient.Connect(cctx, meta, holderclient.Options{FromNewest: true})
		if connErr == nil {
			_ = c.Terminate(cctx, force)
			var maxSeq uint64
			drainTimer := time.NewTimer(2500 * time.Millisecond)
			frames := c.Frames()
		drainLoop:
			for {
				select {
				case f, ok := <-frames:
					if !ok {
						break drainLoop
					}
					if f.Seq > maxSeq {
						maxSeq = f.Seq
					}
					if f.Stream == holderclient.StreamExit {
						break drainLoop
					}
				case <-drainTimer.C:
					break drainLoop
				case <-cctx.Done():
					break drainLoop
				}
			}
			drainTimer.Stop()
			if maxSeq > 0 {
				_ = c.Ack(maxSeq)
			}
			_ = c.Detach()
		}
		cancel()
		if err := ctx.Err(); err != nil {
			return stopInterrupted(holderID, err)
		}

		// 2. Wait boundedly for holder process exit using strict raw-metadata verification.
		state, waitErr := waitHolderGone(ctx, meta, 2500*time.Millisecond)
		if err := ctx.Err(); err != nil {
			return stopInterrupted(holderID, err)
		}
		switch state {
		case procPermDenied:
			return fmt.Errorf("runtimeenv: holder %s (pid %d): %w", holderID, meta.PID, os.ErrPermission)
		case procUnverifiable:
			return fmt.Errorf("runtimeenv: holder %s (pid %d) cannot be verified; keeping session directory: %v", holderID, meta.PID, waitErr)
		case procMatched:
			// The holder is alive and verified, so an agent it still parents
			// is provably its agent: name it now, before it is orphaned.
			if !agent.known() {
				agent = legacyAgentIdentity(meta)
			}
			// 3. Fallback: signal verified holder PID (and Linux systemd scope).
			if termErr := terminateHolderFunc(ctx, meta); termErr != nil {
				if errors.Is(termErr, os.ErrPermission) {
					return fmt.Errorf("runtimeenv: holder %s (pid %d): %w", holderID, meta.PID, os.ErrPermission)
				}
				m.log.Warn("terminateVerifiedHolderProcess failed", "holder", holderID, "pid", meta.PID, "err", termErr)
			}
			if err := ctx.Err(); err != nil {
				return stopInterrupted(holderID, err)
			}
			state, waitErr = waitHolderGone(ctx, meta, 1500*time.Millisecond)
			if err := ctx.Err(); err != nil {
				return stopInterrupted(holderID, err)
			}
			if state != procDead && state != procRecycled {
				if errors.Is(waitErr, os.ErrPermission) {
					return fmt.Errorf("runtimeenv: holder %s (pid %d): %w", holderID, meta.PID, os.ErrPermission)
				}
				return fmt.Errorf("runtimeenv: holder %s (pid %d) did not exit; keeping session directory", holderID, meta.PID)
			}
		}

		// 4. R4 #3: after holder exits (especially after SIGKILL on a wedged holder),
		//    verify and tear down any surviving agent process group before cleaning up.
		if agentErr := ensureAgentStopped(ctx, holderID, agent); agentErr != nil {
			if err := ctx.Err(); err != nil {
				return stopInterrupted(holderID, err)
			}
			return fmt.Errorf("runtimeenv: holder %s agent did not exit; keeping session directory: %w", holderID, agentErr)
		}
	}

	// Never remove socket or sessionDir unless BOTH holder and agent are confirmed gone.
	if meta.Status == discovery.StatusRunning {
		state, checkErr := checkHolderProcess(meta)
		if (state != procDead && state != procRecycled) || discovery.HolderAlive(meta) {
			if errors.Is(checkErr, os.ErrPermission) {
				return fmt.Errorf("runtimeenv: holder %s (pid %d): %w", holderID, meta.PID, os.ErrPermission)
			}
			return fmt.Errorf("runtimeenv: holder %s (pid %d) is still alive; keeping session directory", holderID, meta.PID)
		}
		if agentErr := checkAgentAliveError(agent); agentErr != nil {
			return fmt.Errorf("runtimeenv: holder %s agent is still alive; keeping session directory: %w", holderID, agentErr)
		}
	}
	if meta.Socket != "" {
		_ = os.Remove(meta.Socket)
	}
	return os.RemoveAll(entry.SessionDir)
}

// stopInterrupted is StopHolder giving up when its caller's ctx ends; the
// holder's files stay, so a later StopHolder or Start finishes the job.
func stopInterrupted(holderID string, err error) error {
	return fmt.Errorf("runtimeenv: stopping holder %s interrupted; keeping session directory: %w", holderID, err)
}

// waitHolderGone polls until the holder process recorded in meta is gone
// (and its socket no longer answers), cannot be verified, limit passes, or
// ctx is done.
func waitHolderGone(ctx context.Context, meta discovery.Metadata, limit time.Duration) (procIdentityState, error) {
	deadline := time.Now().Add(limit)
	for {
		state, checkErr := checkHolderProcess(meta)
		switch state {
		case procDead, procRecycled:
			if !discovery.HolderAlive(meta) {
				return state, nil
			}
		case procPermDenied, procUnverifiable:
			return state, checkErr
		}
		if time.Now().After(deadline) {
			return state, checkErr
		}
		t := time.NewTimer(25 * time.Millisecond)
		select {
		case <-ctx.Done():
			t.Stop()
			return state, ctx.Err()
		case <-t.C:
		}
	}
}

func (m *ProcessHolderManager) findEntry(holderID string) (discovery.Entry, error) {
	entries, _, err := discovery.ScanWithIssues(m.sessionsDir)
	if err != nil {
		return discovery.Entry{}, err
	}
	for _, e := range entries {
		if e.Metadata.HolderID == holderID {
			return e, nil
		}
	}
	return discovery.Entry{}, fmt.Errorf("%w: holder %s", runtime.ErrNotFound, holderID)
}

// findRawEntry locates holderID by calling discovery.Load directly on raw
// holder.json files without ScanWithIssues rewriting StatusRunning -> StatusTerminated
// and zeroing PID/AgentPID when process verification fails (R4 #5).
func (m *ProcessHolderManager) findRawEntry(holderID string) (discovery.Entry, error) {
	dirs, err := os.ReadDir(m.sessionsDir)
	if errors.Is(err, fs.ErrNotExist) {
		return discovery.Entry{}, fmt.Errorf("%w: holder %s", runtime.ErrNotFound, holderID)
	}
	if err != nil {
		return discovery.Entry{}, err
	}
	for _, dir := range dirs {
		if !dir.IsDir() {
			continue
		}
		sessionDir := filepath.Join(m.sessionsDir, dir.Name())
		meta, lerr := discovery.Load(discovery.Path(sessionDir))
		if lerr != nil {
			continue
		}
		if meta.HolderID == holderID {
			return discovery.Entry{SessionDir: sessionDir, Metadata: meta}, nil
		}
	}
	return discovery.Entry{}, fmt.Errorf("%w: holder %s", runtime.ErrNotFound, holderID)
}

// holderClientTransport adapts *holderclient.Client to runtime.Transport,
// normalizing holder's wire ExitPayload ({"code", "error"}) to runtime.ExitPayload
// ({"exit_code", "error"}).
type holderClientTransport struct {
	client   *holderclient.Client
	frames   chan runtime.Frame
	stopCh   chan struct{}
	stopOnce sync.Once
	done     chan struct{}
}

func newHolderClientTransport(c *holderclient.Client) *holderClientTransport {
	t := &holderClientTransport{
		client: c,
		frames: make(chan runtime.Frame, 64),
		stopCh: make(chan struct{}),
		done:   make(chan struct{}),
	}
	go t.forward()
	return t
}

func (t *holderClientTransport) forward() {
	defer close(t.done)
	defer close(t.frames)
	for f := range t.client.Frames() {
		rf := translateHolderFrame(f)
		select {
		case t.frames <- rf:
		case <-t.stopCh:
			return
		}
	}
}

// Write forwards input synchronously to the holder client and returns any
// input_result rejection error (e.g. input_queue_overflow, stdin_closed)
// verbatim to the adapter without swallowing it (review #15).
func (t *holderClientTransport) Write(ctx context.Context, p []byte) error {
	return t.client.Write(ctx, p)
}

func (t *holderClientTransport) CloseStdin() error {
	return t.client.CloseStdin()
}

func (t *holderClientTransport) Frames() <-chan runtime.Frame {
	return t.frames
}

func (t *holderClientTransport) Ack(seq uint64) error {
	return t.client.Ack(seq)
}

func (t *holderClientTransport) HolderVersion() string {
	return t.client.HolderVersion()
}

func (t *holderClientTransport) Detach() error {
	t.stopOnce.Do(func() { close(t.stopCh) })
	return t.client.Detach()
}

func (t *holderClientTransport) Terminate(ctx context.Context, force bool) error {
	return t.client.Terminate(ctx, force)
}

func translateHolderFrame(f holderclient.Frame) runtime.Frame {
	stream := runtime.StreamID(f.Stream)
	data := append([]byte(nil), f.Data...)
	if stream == runtime.StreamExit {
		data = normalizeExitPayload(data)
	}
	return runtime.Frame{
		Seq:    f.Seq,
		Stream: stream,
		At:     f.At,
		Data:   data,
	}
}

// normalizeExitPayload bridges holder/protocol.ExitPayload ({"code":N,"error":"..."})
// and runtime.ExitPayload ({"exit_code":N,"error":"..."}).
func normalizeExitPayload(raw []byte) []byte {
	var rawMap map[string]json.RawMessage
	if err := json.Unmarshal(raw, &rawMap); err != nil {
		return raw
	}
	if _, hasExitCode := rawMap["exit_code"]; hasExitCode {
		return raw
	}
	var hp holderproto.ExitPayload
	if err := json.Unmarshal(raw, &hp); err != nil {
		return raw
	}
	out, err := json.Marshal(runtime.ExitPayload{
		ExitCode: hp.Code,
		Error:    hp.Error,
	})
	if err != nil {
		return raw
	}
	return out
}

// completedSpoolTransport replays frames read from a retained completed_unacked
// or terminated holder spool and cleans up the session directory once Ack covers
// the final frame.
type completedSpoolTransport struct {
	entry     discovery.Entry
	frames    chan runtime.Frame
	finalSeq  uint64
	cleanOnce sync.Once
}

func newCompletedSpoolTransport(entry discovery.Entry, frames []holderclient.Frame) *completedSpoolTransport {
	ch := make(chan runtime.Frame, len(frames))
	var finalSeq uint64
	for _, f := range frames {
		rf := translateHolderFrame(f)
		if rf.Seq > finalSeq {
			finalSeq = rf.Seq
		}
		ch <- rf
	}
	close(ch)
	return &completedSpoolTransport{
		entry:    entry,
		frames:   ch,
		finalSeq: finalSeq,
	}
}

func (t *completedSpoolTransport) Write(context.Context, []byte) error {
	return runtime.ErrSessionClosed
}

func (t *completedSpoolTransport) CloseStdin() error { return nil }

func (t *completedSpoolTransport) Frames() <-chan runtime.Frame { return t.frames }

func (t *completedSpoolTransport) Ack(seq uint64) error {
	if seq >= t.finalSeq {
		t.cleanOnce.Do(func() {
			if t.entry.Metadata.Socket != "" {
				_ = os.Remove(t.entry.Metadata.Socket)
			}
			_ = os.RemoveAll(t.entry.SessionDir)
		})
	}
	return nil
}

func (t *completedSpoolTransport) HolderVersion() string {
	return t.entry.Metadata.HolderVersion
}

func (t *completedSpoolTransport) Detach() error { return nil }

func (t *completedSpoolTransport) isCompletedSpool() (terminated bool) {
	return t.entry.Metadata.Status == discovery.StatusTerminated
}

func (t *completedSpoolTransport) Terminate(context.Context, bool) error { return nil }
