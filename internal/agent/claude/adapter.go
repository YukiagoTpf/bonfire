package claude

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/host/herdr"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/screen"
)

// settingsFile is the hook settings Bonfire passes with --settings. Its name
// also tells us later whether a running process has our hooks.
const settingsFile = "claude-hooks.json"

// bypassSettingsFile is settingsFile for a session started in
// bypassPermissions: it also skips the dialog Claude Code shows before it
// starts in that mode, which would hold the agent at its first screen. It
// counts only for this process (Claude reads the key from --settings), not
// the user's other sessions.
const bypassSettingsFile = "claude-hooks-bypass.json"

// Adapter implements agent.Adapter for Claude Code.
type Adapter struct {
	// ConfigDir is Claude Code's state directory (see ConfigDir).
	ConfigDir string
}

var _ agent.Adapter = (*Adapter)(nil)

func (a *Adapter) Kind() string { return "claude" }

func (a *Adapter) Identify(pane *herdr.Pane, info *herdr.ProcessInfo) (*agent.Identity, error) {
	id, err := Identify(a.ConfigDir, pane, info)
	if err != nil {
		return nil, err
	}
	out := &agent.Identity{SessionID: id.SessionID, Cwd: id.Cwd, PID: id.PID, Transcript: id.Transcript}
	if info != nil {
		for _, p := range info.Foreground {
			if p.PID == id.PID && hasOurSettings(p.Argv) {
				out.HooksAttached = true
			}
		}
	}
	return out, nil
}

func hasOurSettings(argv []string) bool {
	for i, a := range argv {
		if a == "--settings" && i+1 < len(argv) && ourSettings(argv[i+1]) {
			return true
		}
		if strings.HasPrefix(a, "--settings=") && ourSettings(strings.TrimPrefix(a, "--settings=")) {
			return true
		}
	}
	return false
}

func ourSettings(path string) bool {
	b := filepath.Base(path)
	return b == settingsFile || b == bypassSettingsFile
}

func (a *Adapter) OpenTranscript(path, history, cursor string) agent.Transcript {
	t := OpenTranscript(path, history, cursor)
	t.Meta = a.fitWindow
	return t
}

func (a *Adapter) ReadItem(path, source string) (*pb.Item, error) { return ReadItemAt(path, source) }

func (a *Adapter) ParseScreen(ansi string) *screen.State { return ParseScreen(ansi) }

func (a *Adapter) InterruptKeys() []string { return []string{"esc"} }

// ExitCommand: /exit; Claude quits and writes its transcript.
func (a *Adapter) ExitCommand() string { return "/exit" }

// ImagesInTranscript: a pasted image path becomes an attachment, and the
// transcript keeps the image (agent.PastedImages).
func (a *Adapter) ImagesInTranscript() bool { return true }

// Launch writes the hook settings file and returns
// `<launcher command> --session-id <id> --settings <file>`.
func (a *Adapter) Launch(req agent.LaunchRequest) (*agent.LaunchSpec, error) {
	bypass := req.PermissionMode == "bypassPermissions"
	settings, err := hookSettings(req.HookCommand, bypass)
	if err != nil {
		return nil, err
	}
	path := filepath.Join(req.StateDir, settingsFile)
	if bypass {
		path = filepath.Join(req.StateDir, bypassSettingsFile)
	}
	if err := writeFileAtomic(path, settings); err != nil {
		return nil, err
	}
	cmd := req.Launcher.Command
	if len(cmd) == 0 {
		cmd = []string{"claude"}
	}
	argv := append([]string(nil), cmd...)
	if req.PermissionMode != "" {
		// The mode asked for, not the launcher's own (a team session
		// starts in bypassPermissions over a launcher's auto).
		argv = agent.DropFlags(argv, "--permission-mode")
	}
	spec := &agent.LaunchSpec{Env: req.Launcher.Env}
	if req.ResumeSessionID != "" {
		argv = append(argv, "--resume", req.ResumeSessionID)
		spec.SessionID = req.ResumeSessionID
	} else if req.SessionID != "" {
		argv = append(argv, "--session-id", req.SessionID)
		spec.SessionID = req.SessionID
	}
	if req.Inbox != "" {
		argv = append(argv, "--add-dir", req.Inbox)
	}
	var extra []string
	if req.ShareCommand != "" {
		extra = append(extra, agent.ShareHint(req.ShareCommand))
	}
	if req.SystemPrompt != "" {
		extra = append(extra, req.SystemPrompt)
		spec.TookSystemPrompt = true
	}
	if len(extra) > 0 {
		argv = append(argv, "--append-system-prompt", strings.Join(extra, "\n\n"))
	}
	if req.Model != "" {
		argv = append(argv, "--model", req.Model)
	}
	if req.Effort != "" {
		argv = append(argv, "--effort", req.Effort)
	}
	if mode := req.PermissionMode; mode != "" {
		if mode == "default" {
			mode = "manual" // the transcript's name for it; the flag's is manual
		}
		argv = append(argv, "--permission-mode", mode)
	}
	// Models behind a gateway show in this session's /model picker
	// (docs/features.md §3.9); only this process, the user's settings stay.
	if base, _ := gateway(a.ConfigDir); base != "" && os.Getenv(gatewayDiscovery) == "" {
		env := map[string]string{gatewayDiscovery: "1"}
		for k, v := range spec.Env {
			env[k] = v
		}
		spec.Env = env
	}
	spec.Argv = append(argv, "--settings", path)
	return spec, nil
}

func (a *Adapter) DecodeHook(raw []byte) (agent.Hook, error) {
	in, err := DecodeHook(raw)
	if err != nil {
		return nil, err
	}
	return hook{in}, nil
}

type hook struct{ in *HookInput }

func (h hook) Event() string       { return h.in.Event }
func (h hook) SessionID() string   { return h.in.SessionID }
func (h hook) NeedsAnswer() bool   { return h.in.NeedsAnswer() }
func (h hook) DialogVisible() bool { return h.in.Event == EventPermissionRequest }
func (h hook) FormCallID() string {
	if h.in.Event == EventPreToolUse && h.in.ToolName == toolAskUserQuestion {
		return h.in.ToolUseID
	}
	return ""
}
func (h hook) Interaction(ref *pb.SessionRef, attempt string) *pb.Interaction {
	return h.in.Interaction(ref, attempt)
}
func (h hook) Encode(r *pb.Resolution) ([]byte, error) { return h.in.EncodeResolution(r) }

func writeFileAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
