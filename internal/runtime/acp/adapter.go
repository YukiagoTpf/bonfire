package acp

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// Adapter implements runtime.Adapter over the Agent Client Protocol (ACP)
// parameterized by a Flavor (agy, grok, or generic).
type Adapter struct {
	flavor Flavor
	opts   adapterOptions

	histMu    sync.Mutex
	histCache map[string]cachedHistoryEntry
}

type cachedHistoryEntry struct {
	historyLoad
	loadedAt time.Time
}

// historyLoad is one session/load replay normalized for ReadHistory.
type historyLoad struct {
	historyID string
	events    []runtime.Event
	// unstable: some turn is identified by position, not by a native anchor
	// (HistoryBatch.UnstableAnchors).
	unstable bool
}

const (
	historyCacheTTL     = 10 * time.Second
	maxHistoryCacheSize = 8
	historyIDPrefix     = "acph1:"
)

type encodedHistoryID struct {
	SessionID string `json:"s"`
	Cwd       string `json:"c,omitempty"`
}

func encodeHistoryID(sessionID, cwd string) string {
	if sessionID == "" {
		return ""
	}
	if cwd == "" {
		return sessionID
	}
	b, err := json.Marshal(encodedHistoryID{SessionID: sessionID, Cwd: cwd})
	if err != nil {
		return sessionID
	}
	return historyIDPrefix + base64.RawURLEncoding.EncodeToString(b)
}

func decodeHistoryID(historyID, fallbackSessionID string) (sessionID, cwd string) {
	if strings.HasPrefix(historyID, historyIDPrefix) {
		raw, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(historyID, historyIDPrefix))
		if err == nil {
			var h encodedHistoryID
			if json.Unmarshal(raw, &h) == nil && h.SessionID != "" {
				return h.SessionID, h.Cwd
			}
		}
	}
	if historyID != "" {
		return historyID, ""
	}
	return fallbackSessionID, ""
}

func (a *Adapter) interruptConfirmTimeout() time.Duration {
	if a.opts.interruptConfirmOverride != nil && *a.opts.interruptConfirmOverride > 0 {
		return *a.opts.interruptConfirmOverride
	}
	return runtime.DefaultInterruptConfirmTimeout
}

func (a *Adapter) execStepTimeout() time.Duration {
	if a.opts.execTimeoutOverride != nil && *a.opts.execTimeoutOverride > 0 {
		return *a.opts.execTimeoutOverride
	}
	return defaultExecTimeout
}

func newAdapter(flavor Flavor, opts ...Option) *Adapter {
	var o adapterOptions
	for _, opt := range opts {
		if opt != nil {
			opt(&o)
		}
	}
	return &Adapter{flavor: flavor, opts: o}
}

func (a *Adapter) Kind() runtime.Kind { return a.flavor.Kind() }
func (a *Adapter) MinVersion() string { return a.flavor.MinVersion() }

func (a *Adapter) Caps() runtime.Caps {
	caps := a.flavor.StaticCaps()
	if a.opts.watchdogOverride != nil {
		caps.WatchdogTimeout = *a.opts.watchdogOverride
	}
	return caps
}

// Probe passively checks CLI binary installation and version using Host.RunOnce (never Host.Spawn).
func (a *Adapter) Probe(ctx context.Context, host runtime.Host, launcher runtime.LauncherConfig) (runtime.ProbeResult, error) {
	res := runtime.ProbeResult{
		MinVersion: a.flavor.MinVersion(),
	}
	bin := ""
	if len(launcher.Command) > 0 && launcher.Command[0] != "" {
		bin = launcher.Command[0]
	} else if def := a.flavor.DefaultCommand(); len(def) > 0 {
		bin = def[0]
	}
	if bin == "" {
		res.Notes = []string{"no launcher command configured"}
		return res, nil
	}
	if _, err := host.LookupBinary(bin); err != nil {
		res.Notes = []string{fmt.Sprintf("binary %q not found on PATH", bin)}
		return res, nil
	}
	res.Found = true

	stdout, stderr, code, err := host.RunOnce(ctx, runtime.LaunchSpec{
		Argv: []string{bin, "--version"},
		Env:  maps.Clone(launcher.Env),
	})
	if err != nil {
		res.Notes = []string{fmt.Sprintf("failed to run %s --version: %v", bin, err)}
		return res, nil
	}
	ver := parseSemver(string(stdout))
	if ver == "" {
		ver = parseSemver(string(stderr))
	}
	res.Version = ver
	if code != 0 && ver == "" {
		res.Notes = []string{fmt.Sprintf("%s --version exited with code %d", bin, code)}
		return res, nil
	}
	if res.MinVersion != "" && !versionAtLeast(ver, res.MinVersion) {
		res.Notes = []string{fmt.Sprintf("version %q is below minimum %s", ver, res.MinVersion)}
		return res, nil
	}
	res.OK = true
	return res, nil
}

func (a *Adapter) Models(ctx context.Context, host runtime.Host, scope runtime.ProbeScope) ([]runtime.Model, error) {
	return a.flavor.PassiveModels(ctx, host, scope)
}

func (a *Adapter) Commands(ctx context.Context, host runtime.Host, scope runtime.ProbeScope) ([]runtime.Command, error) {
	return a.flavor.PassiveCommands(ctx, host, scope)
}

const (
	defaultExecTimeout    = 30 * time.Second
	maxHistoryBatchEvents = 200
	// maxStartupFrames bounds live notifications buffered during the handshake.
	maxStartupFrames = 1024
)

func (a *Adapter) withExecTimeout(ctx context.Context) (context.Context, context.CancelFunc) {
	d := defaultExecTimeout
	if a.opts.execTimeoutOverride != nil && *a.opts.execTimeoutOverride > 0 {
		d = *a.opts.execTimeoutOverride
	}
	return context.WithTimeout(ctx, d)
}

func (a *Adapter) ListSessions(ctx context.Context, host runtime.Host, filter runtime.SessionFilter) ([]runtime.NativeSession, error) {
	if !a.Caps().Import {
		return nil, runtime.ErrUnsupported
	}
	ctx = withExecStepTimeout(ctx, a.execStepTimeout())
	sessions, err := a.flavor.ListSessions(ctx, host, filter)
	if err != nil {
		return nil, err
	}
	return a.flavor.FilterSessions(sessions, filter), nil
}

func (a *Adapter) ReadHistory(ctx context.Context, host runtime.Host, ref runtime.SessionRef, historyID, afterCursor string) (*runtime.HistoryBatch, error) {
	if !a.Caps().ReadNativeHistory {
		return nil, runtime.ErrUnsupported
	}
	sessionID, encodedCwd := decodeHistoryID(historyID, ref.NativeID)
	if sessionID == "" {
		return &runtime.HistoryBatch{}, nil
	}

	// Serve subsequent pagination pages from a short-lived cache of the same load
	// to avoid O(N^2) respawn + full reload on multi-page reads (rev4 #8).
	if afterCursor != "" {
		if idx, err := strconv.Atoi(afterCursor); err == nil && idx >= 0 {
			if batch, ok := a.tryServeCachedHistoryPage(sessionID, encodedCwd, idx, host.Now()); ok {
				return batch, nil
			}
		}
	}

	stepCtx := withExecStepTimeout(ctx, a.execStepTimeout())
	h, err := execReadHistoryFull(stepCtx, host, a.flavor, ref, historyID)
	if err != nil {
		return nil, err
	}
	a.putCachedHistory(sessionID, encodedCwd, h, host.Now())
	return sliceHistoryBatch(h, afterCursor, true), nil
}

func (a *Adapter) evictExpiredHistoryLocked(now time.Time) {
	for k, v := range a.histCache {
		if now.Sub(v.loadedAt) > historyCacheTTL {
			delete(a.histCache, k)
		}
	}
}

func (a *Adapter) tryServeCachedHistoryPage(sessionID, cwd string, startIdx int, now time.Time) (*runtime.HistoryBatch, bool) {
	a.histMu.Lock()
	defer a.histMu.Unlock()
	if a.histCache == nil {
		return nil, false
	}
	a.evictExpiredHistoryLocked(now)
	key := sessionID + "|" + cwd
	entry, ok := a.histCache[key]
	if !ok {
		// Also check if cached under resolved cwd when caller passes plain sessionID.
		for _, cand := range a.histCache {
			if sid, _ := decodeHistoryID(cand.historyID, ""); sid == sessionID {
				entry = cand
				ok = true
				break
			}
		}
	}
	if !ok {
		return nil, false
	}
	// Only serve from cache when strictly more pages remain from the prior load;
	// if startIdx >= len(entry.events), caller is polling for newly appended turns.
	// That includes a cursor that stopped before an open trailing turn (it is at
	// least openTurnCursorBase): it asks for that turn as it is now, never as the
	// cache saw it.
	if startIdx >= len(entry.events) {
		return nil, false
	}
	return sliceHistoryBatch(entry.historyLoad, strconv.Itoa(startIdx), false), true
}

func (a *Adapter) putCachedHistory(sessionID, cwd string, h historyLoad, now time.Time) {
	a.histMu.Lock()
	defer a.histMu.Unlock()
	if a.histCache == nil {
		a.histCache = map[string]cachedHistoryEntry{}
	}
	a.evictExpiredHistoryLocked(now)
	if len(a.histCache) >= maxHistoryCacheSize {
		var oldestKey string
		var oldestAt time.Time
		for k, v := range a.histCache {
			if oldestKey == "" || v.loadedAt.Before(oldestAt) {
				oldestKey = k
				oldestAt = v.loadedAt
			}
		}
		delete(a.histCache, oldestKey)
	}
	a.histCache[sessionID+"|"+cwd] = cachedHistoryEntry{historyLoad: h, loadedAt: now}
}

// openTurnCursorBase marks a cursor that stopped before an open trailing turn:
// the cursor is openTurnCursorBase plus that turn's index. It stays a plain
// decimal (and fits a 32-bit int), but no transcript is that long, so it never
// reads as an event index.
const openTurnCursorBase = 1 << 30

// sliceHistoryBatch returns the page of h after afterCursor (an event index).
// fresh is true when h was just reloaded rather than taken from the cache of an
// earlier load: a cursor into an earlier load of a transcript whose turns are
// identified by position (h.unstable) then means catch-up after the session was
// continued elsewhere, and the whole transcript is sent again (Reset), since
// positions may have shifted.
//
// The trailing turn may have no TurnEnded yet and still grow (its last message is
// coalesced into one longer MessageEvent at the same index). Its events are sent
// with the last page, and the cursor records that the read stopped before an open
// turn (openTurnCursorBase + its index). A read at such a cursor sends the whole
// transcript again with Reset: appending would repeat the open turn, and the
// open turn alone cannot be replaced without a rewrite.
func sliceHistoryBatch(h historyLoad, afterCursor string, fresh bool) *runtime.HistoryBatch {
	allEvents := h.events
	var (
		start int
		reset bool
	)
	if afterCursor != "" {
		if idx, err := strconv.Atoi(afterCursor); err == nil && idx >= 0 && idx <= len(allEvents) {
			start = idx
		} else {
			reset = true
		}
	}
	if fresh && h.unstable && start > 0 {
		start, reset = 0, true
	}
	end := min(start+maxHistoryBatchEvents, len(allEvents))
	cursor := end
	if end == len(allEvents) {
		if open := trailingOpenTurnStart(allEvents); open < len(allEvents) {
			cursor = openTurnCursorBase + open
		}
	}
	return &runtime.HistoryBatch{
		HistoryID:       h.historyID,
		Cursor:          strconv.Itoa(cursor),
		Reset:           reset,
		UnstableAnchors: h.unstable,
		// 3-index slice caps capacity at len so caller appends never overwrite the cached array (rev5 #10).
		Events: allEvents[start:end:end],
	}
}

// trailingOpenTurnStart returns the index of the last turn's TurnStartedEvent
// when that turn has no TurnEndedEvent (coalesceReplayHistory never ends the
// trailing turn unless the agent said so), else len(events).
func trailingOpenTurnStart(events []runtime.Event) int {
	for i := len(events) - 1; i >= 0; i-- {
		switch events[i].(type) {
		case runtime.TurnEndedEvent:
			return len(events)
		case runtime.TurnStartedEvent:
			return i
		}
	}
	return len(events)
}

// FilterSessions exposes the flavor's session filtering rule (e.g. Agy client-side Cwd filtering).
func (a *Adapter) FilterSessions(sessions []runtime.NativeSession, filter runtime.SessionFilter) []runtime.NativeSession {
	return a.flavor.FilterSessions(sessions, filter)
}

// Open starts an ACP agent inside a holder, completes initialize + session/new|resume|load
// synchronously, and returns a live Runner with effective Caps and Ref populated.
func (a *Adapter) Open(ctx context.Context, host runtime.Host, req runtime.OpenReq) (runtime.Runner, error) {
	if req.Options.CollaborationMode != "" {
		return nil, runtime.ErrUnsupported
	}
	spec := a.flavor.BuildSpawnSpec(req)
	if len(spec.Argv) == 0 {
		return nil, fmt.Errorf("acp(%s): empty launcher command", a.flavor.Kind())
	}

	spawned, err := host.Spawn(ctx, req.SessionKey, spec)
	if err != nil {
		return nil, err
	}
	tr := spawned.Transport

	// Track handshake state while reading frames directly from tr.
	var (
		lastSeq              uint64
		prevFrameSeq         uint64
		preStartupLastSeq    uint64
		havePreStartup       bool
		lineBuf              []byte
		stderrLines          []string
		startupFrames        []rpcMessage
		startupNotifications int
		nextID               int64 = 1
		peerRejected         bool
	)

	failHandshake := func(err error) (runtime.Runner, error) {
		_ = tr.Terminate(context.Background(), true)
		if len(stderrLines) > 0 {
			return nil, fmt.Errorf("%w (stderr: %s)", err, boundString(strings.Join(stderrLines, " | "), 1024))
		}
		return nil, err
	}

	// callSync sends one JSON-RPC request during handshake and waits for its response,
	// buffering any notifications or incoming messages that arrive in the meantime.
	callSync := func(method string, params any) (json.RawMessage, error) {
		peerRejected = false
		id := nextID
		nextID++
		idKey := fmt.Sprintf("%d", id)
		raw, err := marshalRequest(id, method, params)
		if err != nil {
			return nil, err
		}
		if err := tr.Write(ctx, raw); err != nil {
			return nil, err
		}
		for {
			// Drain any already-buffered complete lines first.
			if idx := bytes.IndexByte(lineBuf, '\n'); idx >= 0 {
				line := bytes.TrimSpace(lineBuf[:idx])
				lineBuf = lineBuf[idx+1:]
				if len(line) == 0 {
					continue
				}
				var msg rpcMessage
				if err := json.Unmarshal(line, &msg); err != nil {
					continue
				}
				if msg.hasID() && msg.Method == "" && msg.idKey() == idKey {
					if msg.Error != nil {
						peerRejected = true
						return nil, classifyRPCError(msg.Error)
					}
					return msg.Result, nil
				}
				if !havePreStartup {
					preStartupLastSeq = prevFrameSeq
					havePreStartup = true
				}
				if method == "session/load" && isReplayTranscriptFrame(msg, a.flavor.ReplayMarksFrames()) {
					// Replayed transcript belongs to ReadHistory: drop it as it streams in
					// instead of buffering a long session's whole history.
					continue
				}
				if msg.Method != "" && !msg.hasID() {
					// Live notifications are state snapshots: past the bound the oldest
					// is dropped and the newest kept. Agent requests are always kept
					// (they need replies).
					if startupNotifications >= maxStartupFrames {
						if i := slices.IndexFunc(startupFrames, func(m rpcMessage) bool { return m.Method != "" && !m.hasID() }); i >= 0 {
							startupFrames = slices.Delete(startupFrames, i, i+1)
							startupNotifications--
						}
					}
					startupNotifications++
				}
				startupFrames = append(startupFrames, msg)
				continue
			}

			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case f, ok := <-tr.Frames():
				if !ok {
					return nil, fmt.Errorf("acp(%s): transport closed during %s", a.flavor.Kind(), method)
				}
				if f.Seq > lastSeq {
					prevFrameSeq = lastSeq
					lastSeq = f.Seq
				}
				switch f.Stream {
				case runtime.StreamStderr:
					s := strings.TrimSpace(string(f.Data))
					if s != "" && len(stderrLines) < 32 {
						stderrLines = append(stderrLines, s)
					}
				case runtime.StreamExit:
					var ep runtime.ExitPayload
					_ = json.Unmarshal(f.Data, &ep)
					return nil, fmt.Errorf("acp(%s): process exited during %s (code=%d err=%s)", a.flavor.Kind(), method, ep.ExitCode, ep.Error)
				case runtime.StreamStdout:
					lineBuf = append(lineBuf, f.Data...)
				}
			}
		}
	}

	// 1. initialize
	initParams := map[string]any{
		"protocolVersion":    1,
		"clientCapabilities": a.flavor.ClientCapabilities(),
		"clientInfo": map[string]any{
			"name":    "bonfire",
			"title":   "Bonfire",
			"version": "0.1.0",
		},
	}
	if meta := a.flavor.InitMeta(); meta != nil {
		initParams["_meta"] = meta
	}
	initRaw, err := callSync("initialize", initParams)
	if err != nil {
		return failHandshake(err)
	}
	var initRes initResult
	if err := json.Unmarshal(initRaw, &initRes); err != nil {
		return failHandshake(fmt.Errorf("acp(%s): decode initialize result: %w", a.flavor.Kind(), err))
	}

	// Enforce MinVersion when reported in initialize.
	agentVer := ""
	if initRes.AgentInfo != nil && initRes.AgentInfo.Version != "" {
		agentVer = parseSemver(initRes.AgentInfo.Version)
	} else if v, ok := initRes.Meta["agentVersion"].(string); ok {
		agentVer = parseSemver(v)
	}
	if agentVer != "" && a.flavor.MinVersion() != "" && !versionAtLeast(agentVer, a.flavor.MinVersion()) {
		return failHandshake(fmt.Errorf("%w: %s version %s < minimum %s", runtime.ErrVersionTooOld, a.flavor.Kind(), agentVer, a.flavor.MinVersion()))
	}

	// 2. session/new or session/resume / session/load
	sessMeta, usedAppend := a.flavor.SessionMeta(req, initRes)
	var sessMethod string
	sessParams := map[string]any{
		"cwd":        req.Cwd,
		"mcpServers": []any{},
	}
	if req.MCP != nil && len(req.MCP.Servers) > 0 {
		servers := make([]map[string]any, 0, len(req.MCP.Servers))
		for _, server := range req.MCP.Servers {
			servers = append(servers, map[string]any{"name": server.Name, "command": server.Command,
				"args": append([]string{}, server.Args...), "env": []any{}})
		}
		sessParams["mcpServers"] = servers
	}
	if sessMeta != nil {
		sessParams["_meta"] = sessMeta
	}
	if req.ResumeNativeID == "" {
		sessMethod = "session/new"
	} else {
		sc := initRes.AgentCapabilities.sessionCaps()
		canResume := sc != nil && sc.Resume != nil
		if a.Kind() == runtime.KindAgy && canResume {
			// Agy resumes without replaying tool calls. History is read separately.
			sessMethod = "session/resume"
		} else if initRes.AgentCapabilities.canLoad() {
			// Grok re-arms its scheduled tasks on load.
			sessMethod = "session/load"
		} else if canResume {
			sessMethod = "session/resume"
		} else {
			return failHandshake(runtime.ErrUnsupported)
		}
		sessParams["sessionId"] = req.ResumeNativeID
	}

	sessRaw, err := callSync(sessMethod, sessParams)
	if req.MCP != nil && len(req.MCP.Servers) > 0 && peerRejected {
		// The peer explicitly refused setup. Retry without optional MCP
		// servers. A transport error is ambiguous and must not be retried.
		sessParams["mcpServers"] = []any{}
		sessRaw, err = callSync(sessMethod, sessParams)
	}
	if a.Kind() == runtime.KindAgy && sessMethod == "session/resume" &&
		peerRejected && errors.Is(err, runtime.ErrUnsupported) && initRes.AgentCapabilities.canLoad() {
		sessMethod = "session/load"
		sessRaw, err = callSync(sessMethod, sessParams)
	}
	if err != nil {
		return failHandshake(err)
	}
	var sessRes sessionSetupResult
	if len(sessRaw) > 0 {
		_ = json.Unmarshal(sessRaw, &sessRes)
	}
	// Grok applies an explicit CLI mode on both session/new and session/load,
	// but does not echo it in the ACP setup reply or send an update at startup.
	if a.Kind() == runtime.KindGrok && grokLaunchPermissionOverride(req.Options.PermissionMode) &&
		(sessRes.Modes == nil || sessRes.Modes.CurrentModeID == "") &&
		!slices.ContainsFunc(sessRes.ConfigOptions, func(opt configOption) bool {
			return opt.Category == "mode" && opt.CurrentValue != ""
		}) {
		sessRes.Modes = &modeState{CurrentModeID: req.Options.PermissionMode}
	}
	nativeID := sessRes.SessionID
	if nativeID == "" {
		nativeID = req.ResumeNativeID
	}
	if nativeID == "" {
		return failHandshake(fmt.Errorf("acp(%s): %s returned empty sessionId", a.flavor.Kind(), sessMethod))
	}

	// Garbage-collect abandoned store files once per handshake (file ages are wall clock).
	pruneAdapterStore(host.StateDir(), time.Now())

	// Do NOT call tr.Ack here: Ack is owned exclusively by RuntimeEnv after
	// persisting RunnerState and LastSeq (decision H4).

	effectiveCaps := a.flavor.RefineCaps(a.Caps(), initRes, sessRes, usedAppend)
	if a.opts.watchdogOverride != nil {
		effectiveCaps.WatchdogTimeout = *a.opts.watchdogOverride
	}

	if !havePreStartup && bytes.IndexByte(lineBuf, '\n') >= 0 {
		preStartupLastSeq = prevFrameSeq
		havePreStartup = true
	}

	r := newRunner(a.flavor, host, tr, runnerInit{
		Ref:                     runtime.SessionRef{Agent: a.flavor.Kind(), NativeID: nativeID},
		HolderID:                spawned.HolderID,
		LastSeq:                 lastSeq,
		PreStartupLastSeq:       preStartupLastSeq,
		HasPreStartup:           havePreStartup,
		NextRPCID:               nextID,
		Launcher:                req.Launcher,
		Cwd:                     req.Cwd,
		Caps:                    effectiveCaps,
		InitRes:                 initRes,
		SessRes:                 sessRes,
		StartupFrames:           startupFrames,
		LeftoverBuf:             lineBuf,
		IsLoadReplay:            sessMethod == "session/load",
		InterruptConfirmTimeout: a.interruptConfirmTimeout(),
	})

	// Apply requested initial options if they differ from defaults and are supported live.
	if req.Options.Model != "" || req.Options.Effort != "" || (req.Options.PermissionMode != "" && effectiveCaps.LivePermissionSwitch) {
		initOpts := runtime.SessionOptions{
			Model:  req.Options.Model,
			Effort: req.Options.Effort,
		}
		if effectiveCaps.LivePermissionSwitch {
			initOpts.PermissionMode = req.Options.PermissionMode
		}
		if initOpts.Model != "" || initOpts.Effort != "" || initOpts.PermissionMode != "" {
			if _, err := r.Reconfigure(ctx, initOpts); err != nil && !errors.Is(err, runtime.ErrUnsupported) {
				_ = r.Close(context.Background(), true)
				return nil, err
			}
		}
	}

	return r, nil
}

// Attach reconnects to a surviving holder after daemon restart/update without re-running
// handshake and without re-emitting events for frames with Seq <= state.LastSeq.
func (a *Adapter) Attach(_ context.Context, host runtime.Host, tr runtime.Transport, state runtime.RunnerState) (runtime.Runner, error) {
	if tr == nil {
		return nil, errors.New("acp: attach requires non-nil transport")
	}
	var persisted adapterState
	if len(state.AdapterState) > 0 {
		if err := json.Unmarshal(state.AdapterState, &persisted); err != nil {
			return nil, fmt.Errorf("acp: decode adapter_state: %w", err)
		}
	}
	caps := persisted.EffectiveCaps
	if !caps.Interrupt && !caps.StreamText && !caps.Approval {
		caps = a.Caps()
	}
	// Checkpoints written before contract v4 may say IdleRelease=true; no ACP flavor
	// may release an idle process now, whatever the stored caps say.
	caps.IdleRelease = caps.IdleRelease && a.Caps().IdleRelease
	if a.Kind() == runtime.KindAgy {
		// Native question mapping is a client capability, independent of the handshake.
		caps.Questions = a.Caps().Questions
	}
	if a.opts.watchdogOverride != nil {
		caps.WatchdogTimeout = *a.opts.watchdogOverride
	}
	nextRPCID := persisted.NextRPCID
	if nextRPCID < 1 {
		nextRPCID = 100
	}
	r := newAttachedRunner(a.flavor, host, tr, state, persisted, caps, nextRPCID, a.interruptConfirmTimeout())
	return r, nil
}

func classifyRPCError(e *rpcError) error {
	if e == nil {
		return nil
	}
	lower := strings.ToLower(e.Message)
	switch {
	case e.Code == -32000 || strings.Contains(lower, "authentication required") || strings.Contains(lower, "unauthorized"):
		return fmt.Errorf("%w: %s", runtime.ErrAuthRequired, e.Message)
	case e.Code == -32002 || strings.Contains(lower, "session not found") || strings.Contains(lower, "path not found"):
		return fmt.Errorf("%w: %s", runtime.ErrNotFound, e.Message)
	case e.Code == -32601:
		return fmt.Errorf("%w: %s", runtime.ErrUnsupported, e.Message)
	case e.Code == -32602:
		return fmt.Errorf("%w: %s", runtime.ErrInvalidOption, e.Message)
	default:
		return e
	}
}

func parseTimeOrZero(s string) time.Time {
	if s == "" {
		return time.Time{}
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t
	}
	return time.Time{}
}

type execStepTimeoutKey struct{}

func withExecStepTimeout(ctx context.Context, d time.Duration) context.Context {
	if d <= 0 {
		d = defaultExecTimeout
	}
	return context.WithValue(ctx, execStepTimeoutKey{}, d)
}

func getExecStepTimeout(ctx context.Context) time.Duration {
	if v, ok := ctx.Value(execStepTimeoutKey{}).(time.Duration); ok && v > 0 {
		return v
	}
	return defaultExecTimeout
}

// --- Short-lived bidirectional Host.Exec queries (ListSessions / ReadHistory) ---

// execCallSync sends one JSON-RPC request on stream and reads until its response arrives,
// resetting a per-step inactivity timeout on every stdout line so large streaming session/load
// queries are never killed while making progress, whereas hung agents time out cleanly (rev4 #8).
func execCallSync(ctx context.Context, stream runtime.ExecStream, id int64, method string, params any, onNotif func(rpcMessage)) (json.RawMessage, error) {
	stepTimeout := getExecStepTimeout(ctx)
	raw, err := marshalRequest(id, method, params)
	if err != nil {
		return nil, err
	}
	writeCtx, writeCancel := context.WithTimeout(ctx, stepTimeout)
	err = stream.Write(writeCtx, raw)
	writeCancel()
	if err != nil {
		return nil, err
	}
	idKey := strconv.FormatInt(id, 10)
	for {
		readCtx, readCancel := context.WithTimeout(ctx, stepTimeout)
		line, err := stream.ReadLine(readCtx)
		readCancel()
		if err != nil {
			if errors.Is(err, io.EOF) {
				if se := strings.TrimSpace(string(stream.Stderr())); se != "" {
					return nil, fmt.Errorf("acp exec %s EOF (stderr: %s)", method, boundString(se, 512))
				}
				return nil, fmt.Errorf("acp exec %s: unexpected EOF", method)
			}
			return nil, err
		}
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) == 0 {
			continue
		}
		var msg rpcMessage
		if json.Unmarshal(trimmed, &msg) != nil {
			continue
		}
		if msg.hasID() && msg.Method == "" && msg.idKey() == idKey {
			if msg.Error != nil {
				return nil, classifyRPCError(msg.Error)
			}
			return msg.Result, nil
		}
		if msg.hasID() && msg.Method != "" {
			// Reply -32601 to any incoming client request during Exec so the agent
			// never deadlocks waiting for a response.
			if errResp, err := marshalResponse(msg.ID, nil, &rpcError{Code: -32601, Message: "client does not implement " + msg.Method}); err == nil {
				wctx, wcancel := context.WithTimeout(ctx, stepTimeout)
				_ = stream.Write(wctx, errResp)
				wcancel()
			}
			continue
		}
		if onNotif != nil && !msg.hasID() && msg.Method != "" {
			onNotif(msg)
		}
	}
}

func execACPInitialize(ctx context.Context, stream runtime.ExecStream, flavor Flavor) (initResult, error) {
	initParams := map[string]any{
		"protocolVersion":    1,
		"clientCapabilities": flavor.ClientCapabilities(),
		"clientInfo": map[string]any{
			"name":    "bonfire",
			"title":   "Bonfire",
			"version": "0.1.0",
		},
	}
	if meta := flavor.InitMeta(); meta != nil {
		initParams["_meta"] = meta
	}
	raw, err := execCallSync(ctx, stream, 1, "initialize", initParams, nil)
	if err != nil {
		return initResult{}, err
	}
	var res initResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return initResult{}, fmt.Errorf("acp(%s) exec decode initialize: %w", flavor.Kind(), err)
	}
	return res, nil
}

// execSessionList runs a short-lived ACP session/list query via Host.Exec (no holder),
// paginating through nextCursor until filter.Limit is satisfied or all pages are read.
func execSessionList(ctx context.Context, host runtime.Host, flavor Flavor, filter runtime.SessionFilter) ([]runtime.NativeSession, error) {
	spec := flavor.BuildSpawnSpec(runtime.OpenReq{Cwd: filter.Cwd})
	if len(spec.Argv) == 0 {
		return nil, runtime.ErrUnsupported
	}
	stream, err := host.Exec(ctx, spec)
	if err != nil {
		return nil, err
	}
	defer func() { _ = stream.Close() }()

	initRes, err := execACPInitialize(ctx, stream, flavor)
	if err != nil {
		return nil, err
	}
	sc := initRes.AgentCapabilities.sessionCaps()
	if sc == nil || sc.List == nil {
		return nil, runtime.ErrUnsupported
	}

	var (
		sessions    []runtime.NativeSession
		seenIDs     = map[string]bool{}
		seenCursors = map[string]bool{}
		cursor      string
		rpcID       int64 = 2
	)
	for {
		params := map[string]any{}
		if filter.Cwd != "" {
			params["cwd"] = filter.Cwd
		}
		if cursor != "" {
			params["cursor"] = cursor
		}
		raw, err := execCallSync(ctx, stream, rpcID, "session/list", params, nil)
		rpcID++
		if err != nil {
			return nil, err
		}
		var listRes sessionListResult
		if len(raw) > 0 {
			if err := json.Unmarshal(raw, &listRes); err != nil {
				return nil, fmt.Errorf("acp(%s) decode session/list: %w", flavor.Kind(), err)
			}
		}
		for _, s := range listRes.Sessions {
			if s.SessionID == "" || seenIDs[s.SessionID] {
				continue
			}
			seenIDs[s.SessionID] = true
			ns := runtime.NativeSession{
				Ref:       runtime.SessionRef{Agent: flavor.Kind(), NativeID: s.SessionID},
				Title:     s.Title,
				Cwd:       s.Cwd,
				UpdatedAt: parseTimeOrZero(s.UpdatedAt),
			}
			if s.Meta != nil {
				if m, ok := s.Meta["modelId"].(string); ok {
					ns.Model = m
				}
			}
			sessions = append(sessions, ns)
		}
		if filter.Limit > 0 && len(flavor.FilterSessions(sessions, filter)) >= filter.Limit {
			break
		}
		if listRes.NextCursor == "" || seenCursors[listRes.NextCursor] || len(listRes.Sessions) == 0 {
			break
		}
		seenCursors[listRes.NextCursor] = true
		cursor = listRes.NextCursor
	}
	return sessions, nil
}

// execFindSessionCwd paginates session/list on an already-initialized ExecStream to
// locate the original cwd of sessionID so session/load succeeds for agents like Grok
// that shard session storage by cwd.
func execFindSessionCwd(ctx context.Context, stream runtime.ExecStream, sessionID string, nextID *int64) (string, error) {
	seenCursors := map[string]bool{}
	cursor := ""
	for {
		params := map[string]any{}
		if cursor != "" {
			params["cursor"] = cursor
		}
		id := *nextID
		*nextID++
		raw, err := execCallSync(ctx, stream, id, "session/list", params, nil)
		if err != nil {
			return "", err
		}
		var listRes sessionListResult
		if len(raw) > 0 && json.Unmarshal(raw, &listRes) == nil {
			for _, s := range listRes.Sessions {
				if s.SessionID == sessionID && s.Cwd != "" {
					return s.Cwd, nil
				}
			}
		}
		if listRes.NextCursor == "" || seenCursors[listRes.NextCursor] || len(listRes.Sessions) == 0 {
			return "", nil
		}
		seenCursors[listRes.NextCursor] = true
		cursor = listRes.NextCursor
	}
}

// execReadHistory runs a short-lived ACP session/load query via Host.Exec (no holder).
func execReadHistory(ctx context.Context, host runtime.Host, flavor Flavor, ref runtime.SessionRef, historyID, afterCursor string) (*runtime.HistoryBatch, error) {
	h, err := execReadHistoryFull(ctx, host, flavor, ref, historyID)
	if err != nil {
		return nil, err
	}
	return sliceHistoryBatch(h, afterCursor, true), nil
}

// execReadHistoryFull loads and normalizes all replayed events for a session.
// If historyID encodes the original cwd (acph1:...), it skips session/list and goes
// straight to session/load; legacy plain IDs resolve cwd via same-process session/list.
func execReadHistoryFull(ctx context.Context, host runtime.Host, flavor Flavor, ref runtime.SessionRef, historyID string) (historyLoad, error) {
	sessionID, encodedCwd := decodeHistoryID(historyID, ref.NativeID)
	if sessionID == "" {
		return historyLoad{}, nil
	}

	fallbackCwd := host.StateDir()
	if fallbackCwd == "" {
		fallbackCwd = "."
	}
	spawnCwd := encodedCwd
	if spawnCwd == "" {
		spawnCwd = fallbackCwd
	}
	spec := flavor.BuildSpawnSpec(runtime.OpenReq{Cwd: spawnCwd})
	if len(spec.Argv) == 0 {
		return historyLoad{}, runtime.ErrUnsupported
	}
	stream, err := host.Exec(ctx, spec)
	if err != nil {
		return historyLoad{}, err
	}
	closeStream := sync.OnceFunc(func() { _ = stream.Close() })
	defer closeStream()

	initRes, err := execACPInitialize(ctx, stream, flavor)
	if err != nil {
		return historyLoad{}, err
	}
	if !initRes.AgentCapabilities.canLoad() {
		return historyLoad{}, runtime.ErrUnsupported
	}

	nextID := int64(2)
	loadCwd := encodedCwd
	if loadCwd == "" {
		loadCwd = fallbackCwd
		if sc := initRes.AgentCapabilities.sessionCaps(); sc != nil && sc.List != nil {
			foundCwd, lerr := execFindSessionCwd(ctx, stream, sessionID, &nextID)
			if lerr != nil && (errors.Is(lerr, context.DeadlineExceeded) || errors.Is(lerr, context.Canceled) || ctx.Err() != nil) {
				return historyLoad{}, lerr
			}
			if foundCwd != "" {
				loadCwd = foundCwd
			}
		}
	}

	var replayFrames []rpcMessage
	params := map[string]any{
		"sessionId":  sessionID,
		"cwd":        loadCwd,
		"mcpServers": []any{},
	}
	if _, err := execCallSync(ctx, stream, nextID, "session/load", params, func(msg rpcMessage) {
		switch msg.Method {
		case "session/update", "_x.ai/session/update", "_x.ai/session_notification", "x.ai/session_notification":
			replayFrames = append(replayFrames, msg)
		}
	}); err != nil {
		return historyLoad{}, err
	}
	// Kill the process as soon as the replay is in. Loading re-arms Grok's scheduled
	// tasks, and one that missed a fire runs a catch-up prompt right away (grok
	// 1.0.77, recording 20-loop-load: it starts ~50 ms after the load reply). That
	// prompt would land in the session as an extra turn; nothing in ACP turns the
	// re-arm off, so the window is only kept as short as possible.
	closeStream()

	events, unstable := coalesceReplayHistoryWithEditPaths(replayFrames, host.Now(), newEditPaths(flavor.Kind(), loadCwd))
	return historyLoad{historyID: encodeHistoryID(sessionID, loadCwd), events: events, unstable: unstable}, nil
}

func extractReplayTimestamp(env sessionUpdateEnvelope, fallback time.Time) time.Time {
	parseAny := func(v any) (time.Time, bool) {
		switch tv := v.(type) {
		case string:
			if t := parseTimeOrZero(tv); !t.IsZero() {
				return t, true
			}
		case float64:
			if tv > 1e12 {
				return time.UnixMilli(int64(tv)).UTC(), true
			}
			if tv > 1e9 {
				return time.Unix(int64(tv), 0).UTC(), true
			}
		}
		return time.Time{}, false
	}
	keys := []string{"agentTimestampMs", "timestamp", "createdAt", "created_at", "at", "time", "turnStartMs", "streamStartMs"}
	if env.Meta != nil {
		for _, k := range keys {
			if v, ok := env.Meta[k]; ok {
				if t, ok := parseAny(v); ok {
					return t
				}
			}
		}
	}
	var obj map[string]any
	if len(env.Update) > 0 && json.Unmarshal(env.Update, &obj) == nil {
		for _, k := range keys {
			if v, ok := obj[k]; ok {
				if t, ok := parseAny(v); ok {
					return t
				}
			}
		}
		if um, ok := obj["_meta"].(map[string]any); ok {
			for _, k := range keys {
				if v, ok := um[k]; ok {
					if t, ok := parseAny(v); ok {
						return t
					}
				}
			}
		}
	}
	return fallback
}

func extractEnvelopePromptID(env sessionUpdateEnvelope) string {
	if env.Meta != nil {
		if pid, ok := env.Meta["promptId"].(string); ok && pid != "" {
			return pid
		}
		if pid, ok := env.Meta["prompt_id"].(string); ok && pid != "" {
			return pid
		}
	}
	var obj struct {
		PromptID      string         `json:"promptId"`
		PromptIDSnake string         `json:"prompt_id"`
		Meta          map[string]any `json:"_meta"`
	}
	if len(env.Update) > 0 && json.Unmarshal(env.Update, &obj) == nil {
		if obj.PromptID != "" {
			return obj.PromptID
		}
		if obj.PromptIDSnake != "" {
			return obj.PromptIDSnake
		}
		if obj.Meta != nil {
			if pid, ok := obj.Meta["promptId"].(string); ok && pid != "" {
				return pid
			}
		}
	}
	return ""
}
