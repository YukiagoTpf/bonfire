// Package pi implements the headless Bonfire runtime for Pi's RPC mode
// (`pi --mode rpc`, Pi 1.6.0 and newer).
//
// Design notes and the recorded evidence for every mapping below live in the
// spike report; the parts that matter at runtime:
//
//   - Pi has no handshake record: Open sends `get_state` itself and treats the
//     first reply as the handshake. A process that exits before replying is a
//     startup failure and its stderr is surfaced to the caller.
//   - A hub turn opens at `agent_start` and ends at `agent_settled`; Pi's internal
//     `turn_start`/`turn_end` pairs (one per assistant response, including the
//     tool-batch hop) never split it. A follow-up an extension queued that Pi
//     reads in closes the current turn and opens the next one, the agent's own.
//   - Turns and steers belong to the prompt command Pi answered for, by command
//     id, never by position or text (queue.go). A run without such an answer is
//     Pi's own (an extension started it): a continuation turn.
//   - Turn ids are random; the native anchor (the turn's first session entry) is
//     looked up with get_entries once Pi settles the turn and rides on
//     TurnEndedEvent (anchor.go). Rewind and Fork take anchors only.
//   - There is no permission system: approval caps stay false. Extension dialogs
//     (`extension_ui_request`) are surfaced as InteractionDialog cards.
//   - Closing stdin while a turn runs discards that turn, so Close aborts first.
//
// Adapter invariants (shared with the other adapters):
//   - Never call Transport.Ack: RuntimeEnv acks after persisting RunnerState.
//   - Frames may split a JSON line. The unparsed tail lives in AdapterState and
//     RunnerState.LastSeq only advances once a frame's bytes are dispatched.
//   - Every event is emitted under one mutex that also owns the closed flag, so
//     no emitter can send on a closed channel and EventMeta.Seq matches the
//     channel order.
//   - A holder detach (Frames() closes without an exit frame) emits
//     SessionClosedEvent{CloseDetached} and settles nothing: the agent keeps
//     running and RuntimeEnv re-attaches from the last checkpoint.
//   - "Frame fully dispatched" is one function (frameDispatched); it emits the
//     contract's CheckpointEvent after each frame's events, plus one after the
//     handshake and a final one covering the exit frame before SessionClosedEvent.
//   - Pi has no plan mode, so SessionOptions.CollaborationMode is rejected.
package pi

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// MinVersion is the oldest Pi release Bonfire supports. The RPC surface used
// here (get_state/get_entries/set_auto_retry/abort_retry, `agent_settled`) is
// present in 1.6.0, and 1.6.0 is the only release the spike verified.
const MinVersion = "1.6.0"

// defaultBinary is used when the launcher does not name a command.
const defaultBinary = "pi"

// Adapter implements runtime.Adapter for Pi.
type Adapter struct{}

// New returns the Pi adapter.
func New() *Adapter { return &Adapter{} }

// Kind reports the agent family.
func (a *Adapter) Kind() runtime.Kind { return runtime.KindPi }

// MinVersion reports the oldest supported Pi release.
func (a *Adapter) MinVersion() string { return MinVersion }

// Caps reports Pi's static capabilities. Everything that Pi cannot do stays
// false; see the spike MAPPING.md for the evidence behind each field.
func (a *Adapter) Caps() runtime.Caps {
	return runtime.Caps{
		// Session lifecycle: sessions are plain JSONL files, so resume, import,
		// history reads, fork and idle release are all native.
		Resume:             true,
		Import:             true,
		ReadNativeHistory:  true,
		Fork:               true,
		ForkFromTurn:       true,
		IdleRelease:        true,
		AppendSystemPrompt: true, // --append-system-prompt <text|path>

		// Turn and busy-time delivery: steer goes into the running turn at the
		// next tool boundary. The after-turn queue is RuntimeEnv's.
		Interrupt:            true,
		Steer:                true,
		SteerWithAttachments: true, // `steer` accepts the same images array as `prompt`
		Images:               true,
		Files:                false, // no file/resource blocks; the agent reads paths itself
		SlashCommands:        true,

		// Settings: model and thinking level switch live and apply to the next
		// turn. Pi has no permission modes.
		LiveModelSwitch:  true,
		LiveEffortSwitch: true,

		// History and context.
		Compact:            true,
		RewindConversation: true, // via fork (new session id, old one untouched)
		RewindFiles:        false,
		TokenUsage:         true,
		ContextWindow:      true,

		// Streaming.
		StreamText:       true,
		StreamThinking:   true,
		StreamToolOutput: true,

		// Interactions: only extension dialogs; no approvals, questions or plans.
		CustomDialog: true,
	}
}

var versionPattern = regexp.MustCompile(`\d+\.\d+\.\d+`)

// Probe checks that the launcher's binary runs and reports a supported version.
// Pi never reports its version on the wire, so this is the only version gate.
func (a *Adapter) Probe(ctx context.Context, host runtime.Host, launcher runtime.LauncherConfig) (runtime.ProbeResult, error) {
	res := runtime.ProbeResult{MinVersion: MinVersion}
	bin, _, err := launcherArgv(launcher)
	if err != nil {
		res.Notes = append(res.Notes, err.Error())
		return res, nil
	}
	path, err := host.LookupBinary(bin)
	if err != nil {
		res.Notes = append(res.Notes, fmt.Sprintf("pi binary %q not found: %v", bin, err))
		return res, nil
	}
	res.Found = true
	stdout, stderr, code, err := host.RunOnce(ctx, runtime.LaunchSpec{
		Argv: []string{path, "--version"},
		Env:  launcher.Env,
	})
	if err != nil {
		res.Notes = append(res.Notes, fmt.Sprintf("pi --version failed: %v", err))
		return res, nil
	}
	if code != 0 {
		res.Notes = append(res.Notes, fmt.Sprintf("pi --version exited %d: %s", code, firstLine(string(stderr))))
		return res, nil
	}
	res.Version = versionPattern.FindString(string(stdout))
	if res.Version == "" {
		res.Notes = append(res.Notes, "pi --version printed no recognisable version")
		return res, nil
	}
	if cmp, ok := compareVersions(res.Version, MinVersion); ok && cmp < 0 {
		res.Notes = append(res.Notes, fmt.Sprintf("pi %s is older than the supported minimum %s", res.Version, MinVersion))
		return res, nil
	}
	res.OK = true
	return res, nil
}

// Models lists the models this launcher offers. Pi exposes them through
// `--list-models`; the per-model thinking levels only appear once a session is
// open (Runner.Models), so Efforts stays empty here.
func (a *Adapter) Models(ctx context.Context, host runtime.Host, scope runtime.ProbeScope) ([]runtime.Model, error) {
	bin, args, err := launcherArgv(scope.Launcher)
	if err != nil {
		return nil, err
	}
	path, err := host.LookupBinary(bin)
	if err != nil {
		return nil, fmt.Errorf("pi: lookup %q: %w", bin, err)
	}
	argv := append([]string{path}, args...)
	argv = append(argv, "--list-models")
	stdout, stderr, code, err := host.RunOnce(ctx, runtime.LaunchSpec{
		Argv: argv,
		Cwd:  scope.Cwd,
		Env:  scope.Launcher.Env,
	})
	if err != nil {
		return nil, fmt.Errorf("pi: list models: %w", err)
	}
	if code != 0 {
		return nil, fmt.Errorf("pi: list models exited %d: %s", code, firstLine(string(stderr)))
	}
	return parseModelTable(string(stdout)), nil
}

// Commands lists statically discoverable slash commands. Pi advertises extension
// commands and skills only once a session is running (`get_commands`), so this
// passive pass scans the user's prompt-template and skill directories; the
// authoritative live list comes from Runner.Commands.
func (a *Adapter) Commands(ctx context.Context, host runtime.Host, scope runtime.ProbeScope) ([]runtime.Command, error) {
	dirs, err := a.userResourceDirs(host)
	if err != nil {
		return nil, err
	}
	commands := scanPromptTemplates(dirs.prompts)
	commands = append(commands, scanSkills(dirs.skills)...)
	return commands, nil
}

// Open starts or resumes a Pi session inside a new holder and completes the
// handshake by sending `get_state`.
//
// OpenReq fields Pi cannot honour are either rejected (permission/sandbox/tier
// options) or ignored because Pi has no equivalent: AllowBypassPermissions (no
// permission system), EnableFileCheckpointing (no file rewind) and ExtraReadDirs
// (Pi's tools read any path the process can read).
func (a *Adapter) Open(ctx context.Context, host runtime.Host, req runtime.OpenReq) (runtime.Runner, error) {
	if req.Options.PermissionMode != "" {
		return nil, fmt.Errorf("pi: permission mode %q: %w", req.Options.PermissionMode, runtime.ErrUnsupported)
	}
	if req.Options.SandboxMode != "" || req.Options.ServiceTier != "" {
		return nil, fmt.Errorf("pi: sandbox/service tier options: %w", runtime.ErrUnsupported)
	}
	if req.Options.CollaborationMode != "" {
		// Pi has no plan mode; its plan-making is just talk inside a turn.
		return nil, fmt.Errorf("pi: collaboration mode %q: %w", req.Options.CollaborationMode, runtime.ErrUnsupported)
	}
	spec, err := a.launchSpec(ctx, host, req)
	if err != nil {
		return nil, err
	}
	spawn, err := host.Spawn(ctx, req.SessionKey, spec)
	if err != nil {
		return nil, fmt.Errorf("pi: spawn: %w", err)
	}
	r := newRunner(a, host, spawn.Transport, spawn.HolderID, req)
	if err := r.handshake(ctx); err != nil {
		// Startup failures (bad extension, missing credentials for the chosen
		// model) end the process before any record is written; report stderr.
		_ = spawn.Transport.Terminate(context.WithoutCancel(ctx), true)
		return nil, err
	}
	if req.ForkFrom != nil {
		ref, err := r.Fork(ctx, *req.ForkFrom)
		if err != nil {
			_ = spawn.Transport.Terminate(context.WithoutCancel(ctx), true)
			return nil, err
		}
		_ = ref
	}
	return r, nil
}

// Attach reconnects to a surviving holder. Frames at or below state.LastSeq were
// already turned into events and are discarded.
func (a *Adapter) Attach(ctx context.Context, host runtime.Host, tr runtime.Transport, state runtime.RunnerState) (runtime.Runner, error) {
	r, err := restoreRunner(a, host, tr, state)
	if err != nil {
		return nil, err
	}
	r.verifyRestoredTurn(ctx)
	return r, nil
}

// launchSpec builds the argv for one session.
func (a *Adapter) launchSpec(ctx context.Context, host runtime.Host, req runtime.OpenReq) (runtime.LaunchSpec, error) {
	bin, extra, err := launcherArgv(req.Launcher)
	if err != nil {
		return runtime.LaunchSpec{}, err
	}
	path, err := host.LookupBinary(bin)
	if err != nil {
		return runtime.LaunchSpec{}, fmt.Errorf("pi: lookup %q: %w", bin, err)
	}
	argv := append([]string{path}, extra...)
	argv = append(argv, "--mode", "rpc")
	if req.ProjectTrusted {
		argv = append(argv, "--approve")
	}
	if req.ResumeNativeID != "" {
		// Prefer an explicit path so the session resolves even when the working
		// directory differs from the one that created it.
		if p, err := a.resolveSessionPath(host, req.ResumeNativeID); err == nil && p != "" {
			argv = append(argv, "--session", p)
		} else {
			argv = append(argv, "--session-id", req.ResumeNativeID)
		}
	}
	if model := req.Options.Model; model != "" {
		provider, id := splitModelID(model)
		if provider != "" {
			argv = append(argv, "--provider", provider)
		}
		if id != "" {
			argv = append(argv, "--model", id)
		}
	}
	if effort := req.Options.Effort; effort != "" {
		argv = append(argv, "--thinking", effort)
	}
	if req.AppendSystemPrompt != "" {
		p := filepath.Join(host.StateDir(), "append-system-prompt-"+sanitizeName(req.SessionKey)+".md")
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return runtime.LaunchSpec{}, fmt.Errorf("pi: write system prompt: %w", err)
		}
		if err := os.WriteFile(p, []byte(req.AppendSystemPrompt), 0o600); err != nil {
			return runtime.LaunchSpec{}, fmt.Errorf("pi: write system prompt: %w", err)
		}
		// Pi reads the file when the argument names an existing path.
		argv = append(argv, "--append-system-prompt", p)
	}
	return runtime.LaunchSpec{Argv: argv, Cwd: req.Cwd}, nil
}

// launcherArgv returns the binary name and the launcher's leading arguments.
func launcherArgv(l runtime.LauncherConfig) (bin string, args []string, err error) {
	if len(l.Command) == 0 {
		return defaultBinary, nil, nil
	}
	bin = l.Command[0]
	if bin == "" {
		bin = defaultBinary
	}
	return bin, l.Command[1:], nil
}

// splitModelID splits "<provider>/<id>". Pi ids may themselves contain "/", so
// the provider is the part before the first slash and the id is the rest.
func splitModelID(s string) (provider, id string) {
	if p, rest, ok := strings.Cut(s, "/"); ok {
		return p, rest
	}
	return "", s
}

func sanitizeName(s string) string {
	if s == "" {
		return "session"
	}
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	return b.String()
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return strings.TrimSpace(s[:i])
	}
	return strings.TrimSpace(s)
}

// compareVersions compares dotted numeric versions; ok is false when either
// side is not purely numeric.
func compareVersions(a, b string) (int, bool) {
	pa, okA := parseVersion(a)
	pb, okB := parseVersion(b)
	if !okA || !okB {
		return 0, false
	}
	for i := 0; i < 3; i++ {
		if pa[i] != pb[i] {
			if pa[i] < pb[i] {
				return -1, true
			}
			return 1, true
		}
	}
	return 0, true
}

func parseVersion(s string) ([3]int, bool) {
	var out [3]int
	parts := strings.Split(strings.TrimSpace(s), ".")
	if len(parts) < 2 {
		return out, false
	}
	for i := 0; i < 3 && i < len(parts); i++ {
		n, err := strconv.Atoi(parts[i])
		if err != nil {
			return out, false
		}
		out[i] = n
	}
	return out, true
}

// parseModelTable parses `pi --list-models` output:
//
//	provider   model   context  max-out  thinking  images
//	deepseek   deepseek-flash   1M   384K   yes   yes
func parseModelTable(out string) []runtime.Model {
	var models []runtime.Model
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 6 {
			continue
		}
		if fields[0] == "provider" {
			continue
		}
		provider, id := fields[0], fields[1]
		models = append(models, runtime.Model{
			ID:            provider + "/" + id,
			Label:         id,
			Description:   provider,
			ContextWindow: parseTokenCount(fields[2]),
			SupportsImage: strings.EqualFold(fields[5], "yes"),
		})
	}
	return models
}

// parseTokenCount converts Pi's compact counts ("1M", "65.5K", "200000").
func parseTokenCount(s string) uint64 {
	if s == "" {
		return 0
	}
	mult := uint64(1)
	switch s[len(s)-1] {
	case 'K', 'k':
		mult = 1000
		s = s[:len(s)-1]
	case 'M', 'm':
		mult = 1000 * 1000
		s = s[:len(s)-1]
	}
	if f, err := strconv.ParseFloat(s, 64); err == nil {
		return uint64(f * float64(mult))
	}
	return 0
}

// resourceDirs are the user-level directories Pi scans for prompt templates and
// skills. Project-level (.pi/...) resources only load after project trust is
// granted, so they are reported by the live Runner.Commands instead.
type resourceDirs struct {
	prompts []string
	skills  []string
}

func (a *Adapter) userResourceDirs(host runtime.Host) (resourceDirs, error) {
	agentDir, err := a.agentDir(host)
	if err != nil {
		return resourceDirs{}, err
	}
	out := resourceDirs{
		prompts: []string{filepath.Join(agentDir, "prompts")},
		skills:  []string{filepath.Join(agentDir, "skills")},
	}
	if home, err := homeDir(host); err == nil {
		out.skills = append(out.skills, filepath.Join(home, ".agents", "skills"))
	}
	sort.Strings(out.skills)
	return out, nil
}

func scanPromptTemplates(dirs []string) []runtime.Command {
	var out []runtime.Command
	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
				continue
			}
			names = append(names, e.Name())
		}
		sort.Strings(names)
		for _, name := range names {
			cmd := runtime.Command{
				Name: strings.TrimSuffix(name, ".md"),
				Kind: "custom",
			}
			if data, err := os.ReadFile(filepath.Join(dir, name)); err == nil {
				if desc, ok := frontMatterValue(string(data), "description"); ok {
					cmd.Description = desc
				}
			}
			out = append(out, cmd)
		}
	}
	return out
}

func scanSkills(dirs []string) []runtime.Command {
	var out []runtime.Command
	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			if e.IsDir() {
				names = append(names, e.Name())
			}
		}
		sort.Strings(names)
		for _, name := range names {
			path := filepath.Join(dir, name, "SKILL.md")
			data, err := os.ReadFile(path)
			if err != nil {
				continue
			}
			cmd := runtime.Command{Name: "skill:" + name, Kind: "skill"}
			if v, ok := frontMatterValue(string(data), "name"); ok && v != "" {
				cmd.Name = "skill:" + v
			}
			if v, ok := frontMatterValue(string(data), "description"); ok {
				cmd.Description = v
			}
			out = append(out, cmd)
		}
	}
	return out
}

// frontMatterValue reads "key: value" from a leading YAML front-matter block.
func frontMatterValue(doc, key string) (string, bool) {
	lines := strings.Split(doc, "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "---" {
		return "", false
	}
	for _, line := range lines[1:] {
		trimmed := strings.TrimSpace(line)
		if trimmed == "---" {
			break
		}
		if k, v, ok := strings.Cut(trimmed, ":"); ok && strings.TrimSpace(k) == key {
			return strings.Trim(strings.TrimSpace(v), `"'`), true
		}
	}
	return "", false
}

// ErrNoSessionStore is returned when the user's Pi directories cannot be found,
// which means session listing and history reads are unavailable.
var ErrNoSessionStore = errors.New("pi: cannot locate the Pi agent directory (no HOME)")
