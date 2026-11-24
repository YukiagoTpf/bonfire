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

func (a *Adapter) ListSessions(ctx context.Context, host runtime.Host, filter runtime.SessionFilter) ([]runtime.NativeSession, error) {
	if !a.Caps().Import {
		return nil, runtime.ErrUnsupported
	}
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
	return a.flavor.ReadHistory(ctx, host, ref, historyID, afterCursor)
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

// execSessionList runs a short-lived ACP session/list query via Host.Exec (no holder).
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

	params := map[string]any{}
	if filter.Cwd != "" {
		params["cwd"] = filter.Cwd
	}
	raw, err := execCallSync(ctx, stream, 2, "session/list", params, nil)
	if err != nil {
		return nil, err
	}
	var listRes sessionListResult
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &listRes); err != nil {
			return nil, fmt.Errorf("acp(%s) decode session/list: %w", flavor.Kind(), err)
		}
	}
	sessions := make([]runtime.NativeSession, 0, len(listRes.Sessions))
	for _, s := range listRes.Sessions {
		if s.SessionID == "" {
			continue
		}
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
	return sessions, nil
}

// execReadHistory runs a short-lived ACP session/load query via Host.Exec (no holder)
// and normalizes replayed session/update chunks into a HistoryBatch.
func execReadHistory(ctx context.Context, host runtime.Host, flavor Flavor, ref runtime.SessionRef, historyID, afterCursor string) (*runtime.HistoryBatch, error) {
	sessionID := historyID
	if sessionID == "" {
		sessionID = ref.NativeID
	}
	if sessionID == "" {
		return &runtime.HistoryBatch{}, nil
	}

	cwd := host.StateDir()
	if cwd == "" {
		cwd = "."
	}
	spec := flavor.BuildSpawnSpec(runtime.OpenReq{Cwd: cwd})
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

	var replayFrames []rpcMessage
	params := map[string]any{
		"sessionId":  sessionID,
		"cwd":        cwd,
		"mcpServers": []any{},
	}
	if _, err := execCallSync(ctx, stream, 2, "session/load", params, func(msg rpcMessage) {
		if msg.Method == "session/update" {
			replayFrames = append(replayFrames, msg)
		}
	}); err != nil {
		return nil, err
	}

	allEvents := coalesceReplayEvents(replayFrames, host.Now())
	var (
		out   []runtime.Event
		reset bool
	)
	if afterCursor == "" {
		out = allEvents
	} else if idx, err := strconv.Atoi(afterCursor); err == nil && idx >= 0 && idx <= len(allEvents) {
		out = allEvents[idx:]
	} else {
		reset = true
		out = allEvents
	}
	return &runtime.HistoryBatch{
		HistoryID: sessionID,
		Cursor:    strconv.Itoa(len(allEvents)),
		Reset:     reset,
		Events:    out,
	}, nil
}

func coalesceReplayEvents(frames []rpcMessage, now time.Time) []runtime.Event {
	var (
		events  []runtime.Event
		seq     uint64
		curKind string
		curText strings.Builder
	)
	flush := func() {
		if curKind == "" || curText.Len() == 0 {
			curKind = ""
			curText.Reset()
			return
		}
		seq++
		meta := runtime.EventMeta{Seq: seq, At: now}
		txt := boundString(curText.String(), maxTextBytes)
		kind := curKind
		curKind = ""
		curText.Reset()
		switch kind {
		case "user":
			events = append(events, runtime.MessageEvent{EventMeta: meta, Role: runtime.RoleUser, Text: txt})
		case "assistant":
			events = append(events, runtime.MessageEvent{EventMeta: meta, Role: runtime.RoleAssistant, Text: txt})
		case "thought":
			events = append(events, runtime.ThinkingEvent{EventMeta: meta, Text: txt})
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
		switch hdr.SessionUpdate {
		case "user_message_chunk":
			var u chunkUpdate
			if json.Unmarshal(env.Update, &u) == nil && u.Content.Text != "" {
				if curKind != "user" {
					flush()
					curKind = "user"
				}
				curText.WriteString(u.Content.Text)
			}
		case "agent_message_chunk":
			var u chunkUpdate
			if json.Unmarshal(env.Update, &u) == nil && u.Content.Text != "" {
				if curKind != "assistant" {
					flush()
					curKind = "assistant"
				}
				curText.WriteString(u.Content.Text)
			}
		case "agent_thought_chunk":
			var u chunkUpdate
			if json.Unmarshal(env.Update, &u) == nil && u.Content.Text != "" {
				if curKind != "thought" {
					flush()
					curKind = "thought"
				}
				curText.WriteString(u.Content.Text)
			}
		}
	}
	flush()
	return events
}
