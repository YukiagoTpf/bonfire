package pi

import (
	"errors"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/host/herdr"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/screen"
)

// Adapter implements agent.Adapter for Pi.
type Adapter struct {
	// SessionsDir is where Pi keeps session files (see SessionsDir).
	SessionsDir string
	// Dir is Pi's own directory (see AgentDir), for its model list.
	Dir string
	// Pi binds keys the Windows way here (see WindowsKeys).
	WindowsKeys bool
}

var _ agent.Adapter = (*Adapter)(nil)

func (a *Adapter) Kind() string { return "pi" }

func (a *Adapter) Identify(pane *herdr.Pane, info *herdr.ProcessInfo) (*agent.Identity, error) {
	return a.IdentifyAmong(pane, info, nil)
}

func (a *Adapter) IdentifyAmong(pane *herdr.Pane, info *herdr.ProcessInfo, taken map[string]bool) (*agent.Identity, error) {
	id, err := Identify(a.SessionsDir, pane, info, taken)
	if err != nil {
		return nil, err
	}
	return &agent.Identity{SessionID: id.SessionID, Cwd: id.Cwd, PID: id.PID, Transcript: id.Transcript, Provisional: id.Provisional}, nil
}

func (a *Adapter) OpenTranscript(path, history, cursor string) agent.Transcript {
	return withEfforts{OpenTranscript(path, history, cursor), a}
}

// withEfforts adds the efforts a session's model offers to what its
// transcript says of it.
type withEfforts struct {
	*Transcript
	a *Adapter
}

func (t withEfforts) Read(budget int64) (*agent.Batch, error) {
	b, err := t.Transcript.Read(budget)
	if b != nil && b.Meta != nil && b.Meta.Model != "" {
		b.Meta.Efforts = t.a.efforts(b.Meta.Model)
	}
	return b, err
}

func (a *Adapter) ReadItem(path, source string) (*pb.Item, error) { return ReadItemAt(path, source) }

func (a *Adapter) ParseScreen(ansi string) *screen.State { return ParseScreen(ansi) }

func (a *Adapter) InterruptKeys() []string { return []string{"esc"} }

// ExitCommand: /quit.
func (a *Adapter) ExitCommand() string { return "/quit" }

// DialogsWhileIdle: herdr does not show a dialog from an extension as
// blocked (it keeps reporting idle or done), so the screen is checked in
// any state.
func (a *Adapter) DialogsWhileIdle() bool { return true }

// Launch returns `<launcher command> --session-id <id>`, which also resumes
// an existing session. The first version loads no Bonfire extension.
func (a *Adapter) Launch(req agent.LaunchRequest) (*agent.LaunchSpec, error) {
	argv := append([]string(nil), req.Launcher.Command...)
	if len(argv) == 0 {
		argv = []string{"pi"}
	}
	sid := req.SessionID
	if req.ResumeSessionID != "" {
		sid = req.ResumeSessionID
	}
	if sid != "" {
		argv = append(argv, "--session-id", sid)
	}
	if req.Model != "" {
		argv = append(argv, "--model", req.Model)
	}
	if req.Effort != "" {
		argv = append(argv, "--thinking", req.Effort)
	}
	if req.ShareCommand != "" {
		argv = append(argv, "--append-system-prompt", agent.ShareHint(req.ShareCommand))
	}
	return &agent.LaunchSpec{Argv: argv, Env: req.Launcher.Env, SessionID: sid}, nil
}

var errNoHooks = errors.New("pi sessions run without Bonfire hooks")

func (a *Adapter) DecodeHook(raw []byte) (agent.Hook, error) { return nil, errNoHooks }
