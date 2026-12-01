// Package claude is the runtime adapter for Claude Code. Go drives the CLI's
// stream-json control protocol directly (no SDK helper process):
//
//	claude -p --input-format stream-json --output-format stream-json --verbose
//	  --include-partial-messages --replay-user-messages --permission-prompt-tool=stdio
//
// Behaviour is pinned to what was measured on Claude Code 2.1.325, the minimum version.
package claude

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// MinVersion is the oldest Claude Code the adapter accepts (the version it was measured on).
const MinVersion = "2.1.325"

// Options tunes an Adapter. The zero value is production behaviour.
type Options struct {
	// NewID mints session ids and user-message uuids. Tests pass a deterministic source
	// so recorded fixtures line up; production uses random v4 UUIDs.
	NewID func() string
	// HandshakeTimeout bounds the initialize exchange (default 60s).
	HandshakeTimeout time.Duration
}

// Adapter implements runtime.Adapter for Claude Code. It is safe for concurrent use.
type Adapter struct {
	newID            func() string
	handshakeTimeout time.Duration

	mu sync.Mutex
	// noThinkingDisplay remembers launchers whose CLI rejected --thinking-display, with
	// the CLI version that did ("" until a launch without the flag reports it).
	noThinkingDisplay map[string]string
}

// New returns an Adapter with production defaults.
func New() *Adapter { return NewWithOptions(Options{}) }

// NewWithOptions returns an Adapter with the given options.
func NewWithOptions(o Options) *Adapter {
	if o.NewID == nil {
		o.NewID = randomUUID
	}
	if o.HandshakeTimeout <= 0 {
		o.HandshakeTimeout = 60 * time.Second
	}
	return &Adapter{newID: o.NewID, handshakeTimeout: o.HandshakeTimeout, noThinkingDisplay: map[string]string{}}
}

func randomUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func (ad *Adapter) Kind() runtime.Kind { return runtime.KindClaude }
func (ad *Adapter) MinVersion() string { return MinVersion }

// permissionModes are the modes set_permission_mode accepts (2.1.325).
var permissionModes = []string{"default", "acceptEdits", "plan", "auto", "dontAsk", "bypassPermissions"}

// Caps is the static baseline. A live runner narrows it: RewindFiles needs file
// checkpointing from process start, StreamThinking needs --thinking-display.
func (ad *Adapter) Caps() runtime.Caps {
	return runtime.Caps{
		Resume:             true,
		Import:             true,
		ReadNativeHistory:  true,
		Fork:               true,
		ForkFromTurn:       true,
		IdleRelease:        true,
		AppendSystemPrompt: true,

		Interrupt:            true,
		Steer:                true,
		SteerWithAttachments: true,
		Images:               true,
		Files:                true,
		SlashCommands:        true,

		LiveModelSwitch:      true,
		LiveEffortSwitch:     true,
		LivePermissionSwitch: true,
		PermissionModes:      slices.Clone(permissionModes),

		Compact:            true,
		RewindConversation: true,
		RewindFiles:        true,
		TokenUsage:         true,
		ContextWindow:      true,

		StreamText:     true,
		StreamThinking: true,

		Approval:   true,
		Questions:  true,
		PlanReview: true,

		Subagents:       true,
		SubagentEvents:  true,
		BackgroundTasks: true,
		StopSingleTask:  true,
		Workflows:       true,
		ScheduledWake:   true,
		SideQuestion:    true,
	}
}

func launcherArgv(l runtime.LauncherConfig) []string {
	if len(l.Command) == 0 {
		return []string{"claude"}
	}
	return slices.Clone(l.Command)
}

var versionRe = regexp.MustCompile(`(\d+)\.(\d+)\.(\d+)`)

// compareVersions compares dotted versions; unparsable versions compare as equal.
func compareVersions(a, b string) int {
	pa, pb := versionRe.FindStringSubmatch(a), versionRe.FindStringSubmatch(b)
	if pa == nil || pb == nil {
		return 0
	}
	for i := 1; i <= 3; i++ {
		x, _ := strconv.Atoi(pa[i])
		y, _ := strconv.Atoi(pb[i])
		if x != y {
			if x < y {
				return -1
			}
			return 1
		}
	}
	return 0
}

// Probe runs `claude --version` once; it starts no session, hook, or MCP server.
func (ad *Adapter) Probe(ctx context.Context, host runtime.Host, launcher runtime.LauncherConfig) (runtime.ProbeResult, error) {
	res := runtime.ProbeResult{MinVersion: MinVersion}
	out, _, code, err := host.RunOnce(ctx, runtime.LaunchSpec{Argv: append(launcherArgv(launcher), "--version"), Env: launcher.Env})
	if err != nil || code != 0 {
		res.Notes = append(res.Notes, "Claude Code was not found or did not run; install it from https://claude.com/claude-code")
		return res, nil
	}
	m := versionRe.FindString(string(out))
	if m == "" {
		res.Notes = append(res.Notes, "could not read the Claude Code version")
		return res, nil
	}
	res.Found, res.Version = true, m
	res.OK = compareVersions(m, MinVersion) >= 0
	if !res.OK {
		res.Notes = append(res.Notes, fmt.Sprintf("Claude Code %s is older than %s; run `claude update`", m, MinVersion))
	}
	return res, nil
}

// --- Open / Attach ---

// launchPlan says which conversation the new process continues.
type launchPlan struct {
	nativeID      string // session id the process will run under
	resume        string // --resume <id>
	resumeAt      string // --resume-session-at <assistant uuid>
	fork          bool   // --fork-session (with --session-id nativeID)
	continuedFrom string // previous session id when forking or rewinding
	forkFile      string // pending fork record to delete once the fork exists
}

func (ad *Adapter) plan(host runtime.Host, req runtime.OpenReq) (launchPlan, error) {
	switch {
	case req.ForkFrom != nil:
		if req.ResumeNativeID == "" {
			return launchPlan{}, fmt.Errorf("claude: ForkFrom needs ResumeNativeID")
		}
		p := launchPlan{nativeID: ad.newID(), resume: req.ResumeNativeID, fork: true, continuedFrom: req.ResumeNativeID}
		if !req.ForkFrom.IsEmpty() {
			at, empty, err := ad.forkPoint(host, req.Launcher, req.ResumeNativeID, *req.ForkFrom)
			if err != nil {
				return launchPlan{}, err
			}
			if empty {
				return launchPlan{nativeID: p.nativeID, continuedFrom: p.continuedFrom}, nil
			}
			p.resumeAt = at
		}
		return p, nil
	case req.ResumeNativeID != "":
		if rec, path, ok := ad.readFork(host, req.ResumeNativeID); ok {
			p := launchPlan{nativeID: req.ResumeNativeID, continuedFrom: rec.Source, forkFile: path}
			if !rec.Empty {
				p.resume, p.fork, p.resumeAt = rec.Source, true, rec.ResumeAt
			}
			return p, nil
		}
		return launchPlan{nativeID: req.ResumeNativeID, resume: req.ResumeNativeID}, nil
	}
	return launchPlan{nativeID: ad.newID()}, nil
}

// protocolFlags are the flags the stream-json protocol needs, each with the
// names it may already appear under in a launcher's command. value, when
// set, is required: a launcher that already has the flag with another
// value is rewritten so stream-json and stdio permission cards still work.
var protocolFlags = []struct {
	names []string
	args  []string
	value string
}{
	{[]string{"-p", "--print"}, []string{"-p"}, ""},
	{[]string{"--input-format"}, []string{"--input-format", "stream-json"}, "stream-json"},
	{[]string{"--output-format"}, []string{"--output-format", "stream-json"}, "stream-json"},
	{[]string{"--verbose"}, []string{"--verbose"}, ""},
	{[]string{"--include-partial-messages"}, []string{"--include-partial-messages"}, ""},
	{[]string{"--replay-user-messages"}, []string{"--replay-user-messages"}, ""},
	{[]string{"--permission-prompt-tool"}, []string{"--permission-prompt-tool=stdio"}, "stdio"},
}

// hasFlag reports whether args already has one of names, alone or as name=value.
func hasFlag(args, names []string) bool {
	for _, a := range args {
		for _, n := range names {
			if a == n || strings.HasPrefix(a, n+"=") {
				return true
			}
		}
	}
	return false
}

// setFlagValue rewrites the first occurrence of names so its value is want,
// whether it was written as two args or as name=value. If the flag is
// missing, extra is appended.
func setFlagValue(args, names []string, want string, extra []string) []string {
	for i, a := range args {
		for _, n := range names {
			if a == n {
				if i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
					args[i+1] = want
					return args
				}
				out := make([]string, 0, len(args)+1)
				out = append(out, args[:i+1]...)
				out = append(out, want)
				return append(out, args[i+1:]...)
			}
			if strings.HasPrefix(a, n+"=") {
				args[i] = n + "=" + want
				return args
			}
		}
	}
	return append(args, extra...)
}

func buildArgs(base []string, req runtime.OpenReq, p launchPlan, thinking bool) []string {
	// Clip: Open reuses base for the fallback launch, so never append into its spare capacity.
	args := slices.Clip(base)
	// The default launcher's command already has them (docs/architecture.md
	// §5.9); a bare "claude" gets them here. Once each. A wrong value is
	// replaced: presence alone is not enough for format and permission tool.
	for _, f := range protocolFlags {
		if f.value != "" {
			args = setFlagValue(args, f.names, f.value, f.args)
			continue
		}
		if !hasFlag(args, f.names) {
			args = append(args, f.args...)
		}
	}
	if p.resume != "" {
		args = append(args, "--resume", p.resume)
		if p.resumeAt != "" {
			args = append(args, "--resume-session-at", p.resumeAt)
		}
		if p.fork {
			args = append(args, "--fork-session", "--session-id", p.nativeID)
		}
	} else {
		args = append(args, "--session-id", p.nativeID)
	}
	if req.Options.Model != "" {
		args = append(args, "--model", req.Options.Model)
	}
	if req.Options.Effort != "" {
		args = append(args, "--effort", req.Options.Effort)
	}
	if req.Options.PermissionMode != "" {
		args = append(args, "--permission-mode", req.Options.PermissionMode)
	}
	if req.AllowBypassPermissions {
		args = append(args, "--allow-dangerously-skip-permissions")
	}
	if req.AppendSystemPrompt != "" {
		args = append(args, "--append-system-prompt", req.AppendSystemPrompt)
	}
	for _, d := range req.ExtraReadDirs {
		args = append(args, "--add-dir", d)
	}
	if thinking {
		args = append(args, "--thinking-display", "summarized")
	}
	return args
}

// loginErrors are Claude Code 2.1.325's own sign-in messages (taken from its binary).
// Through the spike's gateway the failure itself could not be reproduced; in -p mode it
// usually shows only at the first API call, as a turn ending with APIError{Kind: "auth"}.
var loginErrors = []string{
	"Not logged in · Please run /login",
	"Invalid API key · Please run /login",
	"Invalid API key · Fix external API key",
	"Invalid auth token · Fix external auth token",
	"OAuth token revoked · Please run /login",
	"Login expired · Please run /login",
	"Login reached its time limit · Please run /login",
	"Please run /login · ", // followed by a detail
	"Please run /login to sign in again",
	"· Sign in again to continue",
	"· Sign in again with your claude.ai account",
}

// needsLogin recognizes a sign-in error on stderr during the handshake.
func needsLogin(stderr string) bool {
	for _, w := range loginErrors {
		if strings.Contains(stderr, w) {
			return true
		}
	}
	return false
}

// ErrHandshake wraps failures before the CLI answered initialize.
var ErrHandshake = errors.New("claude: handshake failed")

func (ad *Adapter) Open(ctx context.Context, host runtime.Host, req runtime.OpenReq) (runtime.Runner, error) {
	if req.Options.CollaborationMode != "" {
		return nil, runtime.ErrUnsupported // Claude's plan mode is a permission mode
	}
	p, err := ad.plan(host, req)
	if err != nil {
		return nil, err
	}
	base := launcherArgv(req.Launcher)
	key := strings.Join(base, "\x00")
	if req.MCP != nil && len(req.MCP.Servers) > 0 {
		if config, err := writePluginMCP(req.MCP); err == nil {
			base = append(slices.Clone(base), "--mcp-config", config)
		} else {
			slog.Warn("could not write Claude plugin MCP config")
		}
	}
	ad.mu.Lock()
	offFor, off := ad.noThinkingDisplay[key]
	ad.mu.Unlock()
	r, err := ad.launch(ctx, host, req, p, base, !off)
	if err != nil && !off && strings.Contains(err.Error(), "--thinking-display") {
		// Version guard: a CLI that no longer knows the flag gets started without it. The
		// first process has exited (launch waits for it), so the holder can be reused.
		ad.mu.Lock()
		ad.noThinkingDisplay[key] = ""
		ad.mu.Unlock()
		off, offFor = true, ""
		r, err = ad.launch(ctx, host, req, p, base, false)
	}
	if err == nil && off {
		v := r.(*runner).version()
		ad.mu.Lock()
		switch {
		case offFor == "":
			ad.noThinkingDisplay[key] = v
		case v != "" && v != offFor:
			delete(ad.noThinkingDisplay, key) // upgraded: try the flag again next time
		}
		ad.mu.Unlock()
	}
	return r, err
}

func writePluginMCP(mcp *runtime.MCPConfig) (string, error) {
	type stdio struct {
		Type    string   `json:"type"`
		Command string   `json:"command"`
		Args    []string `json:"args"`
	}
	servers := make(map[string]stdio, len(mcp.Servers))
	for _, server := range mcp.Servers {
		servers[server.Name] = stdio{"stdio", server.Command, append([]string{}, server.Args...)}
	}
	path := filepath.Join(mcp.Dir, ".claude-mcp.json")
	data, err := json.Marshal(map[string]any{"mcpServers": servers})
	if err != nil {
		return "", err
	}
	return path, os.WriteFile(path, data, 0o600)
}

func (ad *Adapter) launch(ctx context.Context, host runtime.Host, req runtime.OpenReq, p launchPlan, base []string, thinking bool) (runtime.Runner, error) {
	env := map[string]string{}
	for k, v := range req.Launcher.Env {
		env[k] = v
	}
	if req.EnableFileCheckpointing {
		env["CLAUDE_CODE_ENABLE_SDK_FILE_CHECKPOINTING"] = "true"
	}
	spec := runtime.LaunchSpec{Argv: buildArgs(base, req, p, thinking), Cwd: req.Cwd, Env: env}
	sp, err := host.Spawn(ctx, req.SessionKey, spec)
	if err != nil {
		return nil, err
	}
	caps := ad.Caps()
	caps.RewindFiles = req.EnableFileCheckpointing
	caps.StreamThinking = thinking
	ref := runtime.SessionRef{Agent: runtime.KindClaude, NativeID: p.nativeID}
	s := sessState{
		Ref: ref, Caps: caps, Model: req.Options.Model, Effort: req.Options.Effort,
		AllowBypass: req.AllowBypassPermissions, Checkpointing: req.EnableFileCheckpointing,
		PendingForkFile: p.forkFile,
	}
	st := runtime.RunnerState{Ref: ref, HolderID: sp.HolderID, Launcher: req.Launcher, Cwd: req.Cwd, Options: req.Options}
	r := newRunner(ad, host, sp.Transport, sp.HolderID, st, s)
	r.start()

	hctx, cancel := context.WithTimeout(ctx, ad.handshakeTimeout)
	defer cancel()
	raw, err := r.control(hctx, map[string]any{"subtype": "initialize", "perTaskStopAffordance": true})
	if err != nil {
		r.abandon()
		select {
		case <-r.exited:
		default:
			_ = sp.Transport.Terminate(context.Background(), true)
			waitClosed(context.Background(), r.exited, closeWait)
		}
		r.mu.Lock()
		tail := strings.TrimSpace(string(r.stderr))
		r.mu.Unlock()
		if tail != "" {
			if needsLogin(tail) {
				return nil, fmt.Errorf("%w: %w: %v: %s", runtime.ErrAuthRequired, ErrHandshake, err, clip(tail, 2048))
			}
			return nil, fmt.Errorf("%w: %v: %s", ErrHandshake, err, clip(tail, 2048))
		}
		return nil, fmt.Errorf("%w: %v", ErrHandshake, err)
	}
	var init initializeResponse
	_ = json.Unmarshal(raw, &init)
	if init.ClaudeCodeVersion != "" && compareVersions(init.ClaudeCodeVersion, MinVersion) < 0 {
		r.abandon()
		_ = r.Close(ctx, true)
		return nil, fmt.Errorf("%w: claude %s, need %s", runtime.ErrVersionTooOld, init.ClaudeCodeVersion, MinVersion)
	}
	// initialize advertises available levels, but only get_settings reports the
	// active level after Claude applies its defaults and overrides.
	effort := req.Options.Effort
	settingsCtx, cancelSettings := context.WithTimeout(hctx, time.Second)
	if raw, err := r.control(settingsCtx, map[string]any{"subtype": "get_settings"}); err == nil {
		var settings struct {
			Applied struct {
				Effort string `json:"effort"`
			} `json:"applied"`
		}
		if json.Unmarshal(raw, &settings) == nil && settings.Applied.Effort != "" {
			effort = settings.Applied.Effort
		}
	}
	cancelSettings()
	models := modelsFrom(init.Models)
	cmds, desc := commandsFrom(init.Commands)
	static := staticInfo{Models: models, Resolved: resolvedNames(init.Models), Commands: cmds, CommandDesc: desc}
	ad.saveCache(host, req.Launcher, req.Cwd, static)
	r.produce(func() []runtime.Event {
		r.s.Version = init.ClaudeCodeVersion
		r.s.Effort = effort
		r.static = static
		r.s.StaticKey = staticKey(sp.HolderID)
		saveStatic(host, r.s.StaticKey, r.static)
		if init.CurrentPermissionMode != "" {
			r.s.PermissionMode = init.CurrentPermissionMode
		}
		now := host.Now()
		bound := runtime.SessionBoundEvent{EventMeta: r.meta(now, ""), Ref: r.s.Ref, HistoryID: r.s.Ref.NativeID}
		if p.continuedFrom != "" {
			bound.ContinuedFrom = runtime.SessionRef{Agent: runtime.KindClaude, NativeID: p.continuedFrom}.SessionID()
		}
		meta := runtime.SessionMetaEvent{EventMeta: r.meta(now, ""), Model: r.s.Model, Effort: r.s.Effort, PermissionMode: r.s.PermissionMode, Efforts: effortsFor(models, r.s.Model, r.s.Model)}
		return []runtime.Event{bound, meta, runtime.CommandsUpdatedEvent{EventMeta: r.meta(now, ""), Commands: slices.Clone(cmds)}}
	})
	return r, nil
}

func (ad *Adapter) Attach(ctx context.Context, host runtime.Host, tr runtime.Transport, state runtime.RunnerState) (runtime.Runner, error) {
	var s sessState
	if len(state.AdapterState) > 0 {
		if err := json.Unmarshal(state.AdapterState, &s); err != nil {
			return nil, fmt.Errorf("claude attach: %w", err)
		}
	}
	if s.V != stateVersion {
		return nil, fmt.Errorf("claude attach: adapter state version %d, want %d", s.V, stateVersion)
	}
	if s.Ref.NativeID == "" {
		s.Ref = state.Ref
	}
	// Requests sent after this checkpoint may still be answered in replayed frames; new
	// requests skip past their ids so a stale answer never matches a new request.
	s.ReqSeq += 1000
	r := newRunner(ad, host, tr, state.HolderID, state, s)
	if s.Exit != nil {
		// The checkpoint already covers the exit frame (the daemon stopped before acking
		// it): close the same way again, with a checkpoint so the holder is released.
		r.finishExited()
		return r, nil
	}
	r.static = loadStatic(host, s.StaticKey, state.Launcher, state.Cwd)
	// Cards still waiting are shown again before any replayed frame can close them; there
	// are only ever a few, so the event buffer holds them until the caller reads.
	r.produce(func() []runtime.Event { return r.reopenPendingLocked(host.Now()) })
	r.start()
	return r, nil
}

// --- models and commands ---

func isClaudeModel(id string) bool {
	id = strings.ToLower(id)
	return strings.Contains(id, "claude") || slices.Contains(claudeAliases, id)
}

func modelsFrom(ws []wireModel) []runtime.Model {
	out := make([]runtime.Model, 0, len(ws))
	for _, w := range ws {
		m := runtime.Model{
			ID: w.Value, Label: firstNonEmpty(w.DisplayName, w.Value), Description: w.Description,
			Efforts: slices.Clone(w.SupportedEffortLevels),
		}
		m.SupportsImage = isClaudeModel(w.Value) || isClaudeModel(w.ResolvedModel)
		if strings.HasSuffix(w.Value, "[1m]") || strings.HasSuffix(w.ResolvedModel, "[1m]") {
			m.ContextWindow = 1_000_000
		}
		out = append(out, m)
	}
	return out
}

func resolvedNames(ws []wireModel) []string {
	var out []string
	for _, w := range ws {
		if w.ResolvedModel != "" {
			out = append(out, w.ResolvedModel)
		}
	}
	return out
}

func commandsFrom(ws []wireCommand) ([]runtime.Command, map[string]string) {
	out := make([]runtime.Command, 0, len(ws))
	desc := make(map[string]string, len(ws))
	for _, w := range ws {
		out = append(out, runtime.Command{Name: w.Name, Description: w.Description, Kind: commandKind(w.Description)})
		desc[w.Name] = w.Description
	}
	return out, desc
}
