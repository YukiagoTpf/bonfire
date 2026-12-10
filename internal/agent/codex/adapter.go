package codex

import (
	"errors"
	"strings"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/host/herdr"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/screen"
)

// Adapter implements agent.Adapter for Codex.
type Adapter struct {
	// Home is Codex's state directory (see Home).
	Home         string
	footerConfig footerConfigCache
}

var _ agent.Adapter = (*Adapter)(nil)

func (a *Adapter) Kind() string { return "codex" }

func (a *Adapter) Identify(pane *herdr.Pane, info *herdr.ProcessInfo) (*agent.Identity, error) {
	id, err := Identify(a.Home, pane, info)
	if err != nil {
		return nil, err
	}
	return &agent.Identity{
		SessionID: id.SessionID, Cwd: id.Cwd, PID: id.PID, Transcript: id.Transcript,
		Provisional: id.Provisional, RequirePaneProof: a.PaneIdentityConfigured(), PaneStartupProof: id.StartupProof,
	}, nil
}

// LaunchTranscript resolves the rollout for a native ID supplied by the
// daemon's launch record, independently of directory and service hints.
func (a *Adapter) LaunchTranscript(id string) string {
	path, _ := FindTranscript(a.Home, id)
	return path
}

func (a *Adapter) OpenTranscript(path, history, cursor string) agent.Transcript {
	t := OpenTranscript(path, history, cursor)
	t.efforts = a.efforts
	return t
}

func (a *Adapter) ReadItem(path, source string) (*pb.Item, error) { return ReadItemAt(path, source) }

func (a *Adapter) ParseScreen(ansi string) *screen.State { return ParseScreen(ansi) }

func (a *Adapter) InterruptKeys() []string { return []string{"esc"} }

// ExitCommand: /quit.
func (a *Adapter) ExitCommand() string { return "/quit" }

// ImagesInTranscript: a pasted image path becomes an attachment, and the
// rollout keeps the image (agent.PastedImages).
func (a *Adapter) ImagesInTranscript() bool { return true }

// Launch returns the launcher's command, with `resume <id>` to continue a
// session. Codex cannot be told a session id up front, and gets no hooks in
// this version (docs/architecture.md §5.3).
func (a *Adapter) Launch(req agent.LaunchRequest) (*agent.LaunchSpec, error) {
	argv := append([]string(nil), req.Launcher.Command...)
	if len(argv) == 0 {
		argv = []string{"codex"}
	}
	if req.PermissionMode != "" {
		// The mode asked for, not the launcher's own.
		argv = agent.DropFlags(argv, "-a", "--ask-for-approval", "-s", "--sandbox")
	}
	if req.ResumeSessionID != "" {
		argv = append(argv, "resume", req.ResumeSessionID)
	}
	if req.Model != "" {
		argv = append(argv, "-m", req.Model)
	}
	if req.PermissionMode == "on-request:workspace-write:auto_review" {
		argv = append(argv, "--approve-for-me")
	} else if approval, sandbox, ok := strings.Cut(req.PermissionMode, ":"); ok {
		argv = append(argv, "-a", approval, "-s", sandbox)
	}
	spec := &agent.LaunchSpec{Argv: argv, Env: req.Launcher.Env, SessionID: req.ResumeSessionID}
	// No flag sets the effort but -c, which has started Codex in a wrong
	// mode before; the same command as in a running session does it.
	if req.Effort != "" {
		spec.AfterStart = []string{"/model --reasoning=" + req.Effort}
	}
	return spec, nil
}

var errNoHooks = errors.New("codex sessions run without Bonfire hooks")

func (a *Adapter) DecodeHook(raw []byte) (agent.Hook, error) { return nil, errNoHooks }
