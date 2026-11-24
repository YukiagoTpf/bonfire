package acp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"strconv"
	"strings"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// Adapter implements runtime.Adapter over the Agent Client Protocol (ACP)
// parameterized by a Flavor (agy, grok, or generic).
type Adapter struct {
	flavor Flavor
	opts   adapterOptions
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
	execCtx, cancel := a.withExecTimeout(ctx)
	defer cancel()
	sessions, err := a.flavor.ListSessions(execCtx, host, filter)
	if err != nil {
		return nil, err
	}
	return a.flavor.FilterSessions(sessions, filter), nil
}

func (a *Adapter) ReadHistory(ctx context.Context, host runtime.Host, ref runtime.SessionRef, historyID, afterCursor string) (*runtime.HistoryBatch, error) {
	if !a.Caps().ReadNativeHistory {
		return nil, runtime.ErrUnsupported
	}
	execCtx, cancel := a.withExecTimeout(ctx)
	defer cancel()
	return a.flavor.ReadHistory(execCtx, host, ref, historyID, afterCursor)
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
		lastSeq           uint64
		prevFrameSeq      uint64
		preStartupLastSeq uint64
		havePreStartup    bool
		lineBuf           []byte
		stderrLines       []string
		startupFrames     []rpcMessage
		nextID            int64 = 1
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
						return nil, classifyRPCError(msg.Error)
					}
					return msg.Result, nil
				}
				if !havePreStartup {
					preStartupLastSeq = prevFrameSeq
					havePreStartup = true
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
	if sessMeta != nil {
		sessParams["_meta"] = sessMeta
	}
	if req.ResumeNativeID == "" {
		sessMethod = "session/new"
	} else {
		sc := initRes.AgentCapabilities.sessionCaps()
		if sc != nil && sc.Resume != nil {
			sessMethod = "session/resume"
		} else if initRes.AgentCapabilities.canLoad() {
			sessMethod = "session/load"
		} else {
			return failHandshake(runtime.ErrUnsupported)
		}
		sessParams["sessionId"] = req.ResumeNativeID
	}

	sessRaw, err := callSync(sessMethod, sessParams)
	if err != nil {
		return failHandshake(err)
	}
	var sessRes sessionSetupResult
	if len(sessRaw) > 0 {
		_ = json.Unmarshal(sessRaw, &sessRes)
	}
	nativeID := sessRes.SessionID
	if nativeID == "" {
		nativeID = req.ResumeNativeID
	}
	if nativeID == "" {
		return failHandshake(fmt.Errorf("acp(%s): %s returned empty sessionId", a.flavor.Kind(), sessMethod))
	}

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
		Ref:               runtime.SessionRef{Agent: a.flavor.Kind(), NativeID: nativeID},
		HolderID:          spawned.HolderID,
		LastSeq:           lastSeq,
		PreStartupLastSeq: preStartupLastSeq,
		HasPreStartup:     havePreStartup,
		NextRPCID:         nextID,
		Launcher:          req.Launcher,
		Cwd:               req.Cwd,
		Caps:              effectiveCaps,
		InitRes:           initRes,
		SessRes:           sessRes,
		StartupFrames:     startupFrames,
		LeftoverBuf:       lineBuf,
		IsLoadReplay:      sessMethod == "session/load",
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
	if a.opts.watchdogOverride != nil {
		caps.WatchdogTimeout = *a.opts.watchdogOverride
	}
	nextRPCID := persisted.NextRPCID
	if nextRPCID < 1 {
		nextRPCID = 100
	}
	r := newAttachedRunner(a.flavor, host, tr, state, persisted, caps, nextRPCID)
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

// --- Short-lived bidirectional Host.Exec queries (ListSessions / ReadHistory) ---

func execCallSync(ctx context.Context, stream runtime.ExecStream, id int64, method string, params any, onNotif func(rpcMessage)) (json.RawMessage, error) {
	raw, err := marshalRequest(id, method, params)
	if err != nil {
		return nil, err
	}
	if err := stream.Write(ctx, raw); err != nil {
		return nil, err
	}
	idKey := strconv.FormatInt(id, 10)
	for {
		line, err := stream.ReadLine(ctx)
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
				_ = stream.Write(ctx, errResp)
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
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, defaultExecTimeout)
		defer cancel()
	}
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

// execReadHistory runs a short-lived ACP session/list (to resolve original cwd) +
// session/load query via Host.Exec (no holder) and normalizes replayed updates into
// a bounded, cursor-paginated HistoryBatch with paired turns and tool calls.
func execReadHistory(ctx context.Context, host runtime.Host, flavor Flavor, ref runtime.SessionRef, historyID, afterCursor string) (*runtime.HistoryBatch, error) {
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, defaultExecTimeout)
		defer cancel()
	}
	sessionID := historyID
	if sessionID == "" {
		sessionID = ref.NativeID
	}
	if sessionID == "" {
		return &runtime.HistoryBatch{}, nil
	}

	fallbackCwd := host.StateDir()
	if fallbackCwd == "" {
		fallbackCwd = "."
	}
	spec := flavor.BuildSpawnSpec(runtime.OpenReq{Cwd: fallbackCwd})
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
	if !initRes.AgentCapabilities.canLoad() {
		return nil, runtime.ErrUnsupported
	}

	nextID := int64(2)
	loadCwd := fallbackCwd
	if sc := initRes.AgentCapabilities.sessionCaps(); sc != nil && sc.List != nil {
		foundCwd, lerr := execFindSessionCwd(ctx, stream, sessionID, &nextID)
		if lerr != nil && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if foundCwd != "" {
			loadCwd = foundCwd
		}
	}

	var replayFrames []rpcMessage
	params := map[string]any{
		"sessionId":  sessionID,
		"cwd":        loadCwd,
		"mcpServers": []any{},
	}
	if _, err := execCallSync(ctx, stream, nextID, "session/load", params, func(msg rpcMessage) {
		if msg.Method == "session/update" {
			replayFrames = append(replayFrames, msg)
		}
	}); err != nil {
		return nil, err
	}

	allEvents := coalesceReplayEvents(replayFrames, host.Now())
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
	end := min(start+maxHistoryBatchEvents, len(allEvents))
	return &runtime.HistoryBatch{
		HistoryID: sessionID,
		Cursor:    strconv.Itoa(end),
		Reset:     reset,
		Events:    allEvents[start:end],
	}, nil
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
	keys := []string{"timestamp", "createdAt", "created_at", "at", "time"}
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

func coalesceReplayEvents(frames []rpcMessage, fallbackNow time.Time) []runtime.Event {
	var (
		events      []runtime.Event
		seq         uint64
		turnCounter uint64
		turnOpen    bool
		turnID      string
		curKind     string
		curText     strings.Builder
		curAt       time.Time
		lastAt      = fallbackNow
		openTools   = map[string]openToolState{}
		closedTools = map[string]bool{}
	)

	nextMeta := func(at time.Time) runtime.EventMeta {
		if at.IsZero() {
			at = fallbackNow
		}
		seq++
		return runtime.EventMeta{Seq: seq, At: at, TurnID: turnID}
	}

	closeTurn := func(at time.Time) {
		if !turnOpen {
			return
		}
		if len(openTools) > 0 {
			ids := make([]string, 0, len(openTools))
			for id := range openTools {
				ids = append(ids, id)
			}
			// deterministic order
			for i := 0; i < len(ids); i++ {
				for j := i + 1; j < len(ids); j++ {
					if ids[j] < ids[i] {
						ids[i], ids[j] = ids[j], ids[i]
					}
				}
			}
			for _, id := range ids {
				t := openTools[id]
				events = append(events, runtime.ToolCompletedEvent{
					EventMeta: nextMeta(at),
					ToolUseID: t.ToolUseID,
					IsError:   true,
					Output:    "tool incomplete in history",
				})
				closedTools[id] = true
			}
			clear(openTools)
		}
		events = append(events, runtime.TurnEndedEvent{
			EventMeta: nextMeta(at),
			Status:    runtime.TurnCompleted,
		})
		turnOpen = false
		turnID = ""
	}

	ensureTurn := func(trigger runtime.TurnTrigger, prompt string, at time.Time) {
		if turnOpen {
			return
		}
		turnCounter++
		turnID = fmt.Sprintf("hist-turn-%d", turnCounter)
		turnOpen = true
		events = append(events, runtime.TurnStartedEvent{
			EventMeta: nextMeta(at),
			Trigger:   trigger,
			Prompt:    prompt,
		})
	}

	flush := func() {
		if curKind == "" || curText.Len() == 0 {
			curKind = ""
			curText.Reset()
			return
		}
		txt := boundString(curText.String(), maxTextBytes)
		kind := curKind
		at := curAt
		if at.IsZero() {
			at = lastAt
		}
		curKind = ""
		curText.Reset()
		curAt = time.Time{}

		switch kind {
		case "user":
			closeTurn(at)
			ensureTurn(runtime.TriggerUser, txt, at)
			events = append(events, runtime.MessageEvent{
				EventMeta: nextMeta(at),
				Role:      runtime.RoleUser,
				Text:      txt,
			})
		case "assistant":
			ensureTurn(runtime.TriggerContinuation, "", at)
			events = append(events, runtime.MessageEvent{
				EventMeta: nextMeta(at),
				Role:      runtime.RoleAssistant,
				Text:      txt,
			})
		case "thought":
			ensureTurn(runtime.TriggerContinuation, "", at)
			events = append(events, runtime.ThinkingEvent{
				EventMeta: nextMeta(at),
				Text:      txt,
			})
		}
	}

	for _, msg := range frames {
		var env sessionUpdateEnvelope
		if json.Unmarshal(msg.Params, &env) != nil {
			continue
		}
		var hdr sessionUpdateHeader
		if json.Unmarshal(env.Update, &hdr) != nil {
			continue
		}
		at := extractReplayTimestamp(env, fallbackNow)
		lastAt = at

		switch hdr.SessionUpdate {
		case "user_message_chunk":
			var u chunkUpdate
			if json.Unmarshal(env.Update, &u) == nil && u.Content.Text != "" {
				if curKind != "user" {
					flush()
					curKind = "user"
					curAt = at
				}
				curText.WriteString(u.Content.Text)
			}
		case "agent_message_chunk":
			var u chunkUpdate
			if json.Unmarshal(env.Update, &u) == nil && u.Content.Text != "" {
				if curKind != "assistant" {
					flush()
					curKind = "assistant"
					curAt = at
				}
				curText.WriteString(u.Content.Text)
			}
		case "agent_thought_chunk":
			var u chunkUpdate
			if json.Unmarshal(env.Update, &u) == nil && u.Content.Text != "" {
				if curKind != "thought" {
					flush()
					curKind = "thought"
					curAt = at
				}
				curText.WriteString(u.Content.Text)
			}
		case "tool_call":
			var u toolCallPayload
			if json.Unmarshal(env.Update, &u) != nil || u.ToolCallID == "" {
				continue
			}
			flush()
			ensureTurn(runtime.TriggerContinuation, "", at)
			name := u.Name
			if name == "" {
				name = u.Title
			}
			kind := mapToolKind(u.Kind, name)
			fp, added, removed, diff := extractDiff(u.Content)
			if fp == "" && len(u.Locations) > 0 {
				fp = u.Locations[0].Path
			}
			inputJSON := string(u.RawInput)
			if inputJSON == "" {
				inputJSON = string(u.Args)
			}
			st := openToolState{
				ToolUseID: u.ToolCallID,
				ToolName:  name,
				ToolKind:  kind,
				Summary:   u.Title,
				FilePath:  fp,
				Diff:      boundString(diff, maxDiffBytes),
				Added:     added,
				Removed:   removed,
			}
			openTools[u.ToolCallID] = st
			delete(closedTools, u.ToolCallID)
			events = append(events, runtime.ToolStartedEvent{
				EventMeta:    nextMeta(at),
				ToolUseID:    st.ToolUseID,
				ToolName:     st.ToolName,
				ToolKind:     st.ToolKind,
				Summary:      st.Summary,
				InputJSON:    boundString(inputJSON, maxToolOutputBytes),
				FilePath:     st.FilePath,
				LinesAdded:   st.Added,
				LinesRemoved: st.Removed,
				Diff:         st.Diff,
			})
		case "tool_call_update":
			var u toolCallPayload
			if json.Unmarshal(env.Update, &u) != nil || u.ToolCallID == "" {
				continue
			}
			if _, isOpen := openTools[u.ToolCallID]; !isOpen && closedTools[u.ToolCallID] {
				continue
			}
			flush()
			ensureTurn(runtime.TriggerContinuation, "", at)
			fp, added, removed, diff := extractDiff(u.Content)
			if fp == "" && len(u.Locations) > 0 {
				fp = u.Locations[0].Path
			}
			prev, exists := openTools[u.ToolCallID]
			if !exists {
				name := u.Name
				if name == "" {
					name = u.Title
				}
				prev = openToolState{
					ToolUseID: u.ToolCallID,
					ToolName:  name,
					ToolKind:  mapToolKind(u.Kind, name),
					Summary:   u.Title,
				}
			}
			if u.Title != "" {
				prev.Summary = u.Title
			}
			if fp != "" {
				prev.FilePath = fp
			}
			if diff != "" {
				prev.Diff = boundString(diff, maxDiffBytes)
				prev.Added = added
				prev.Removed = removed
			}
			if !exists {
				events = append(events, runtime.ToolStartedEvent{
					EventMeta:    nextMeta(at),
					ToolUseID:    prev.ToolUseID,
					ToolName:     prev.ToolName,
					ToolKind:     prev.ToolKind,
					Summary:      prev.Summary,
					FilePath:     prev.FilePath,
					LinesAdded:   prev.Added,
					LinesRemoved: prev.Removed,
					Diff:         prev.Diff,
				})
			}
			if u.Status == "completed" || u.Status == "failed" {
				delete(openTools, u.ToolCallID)
				closedTools[u.ToolCallID] = true
				out, exitCode := extractToolOutput(u)
				isErr := u.Status == "failed" || (exitCode != nil && *exitCode != 0)
				events = append(events, runtime.ToolCompletedEvent{
					EventMeta:               nextMeta(at),
					ToolUseID:               u.ToolCallID,
					Output:                  boundString(out, maxToolOutputBytes),
					IsError:                 isErr,
					ExitCode:                exitCode,
					FilePath:                prev.FilePath,
					LinesAdded:              prev.Added,
					LinesRemoved:            prev.Removed,
					Diff:                    prev.Diff,
					StartedBackgroundTaskID: extractStartedBackgroundTaskID(u.RawOutput),
				})
			} else {
				openTools[u.ToolCallID] = prev
			}
		}
	}
	flush()
	closeTurn(lastAt)
	return events
}
