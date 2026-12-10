// Package agent defines what the daemon needs from each coding agent
// (docs/architecture.md §5.3). Implementations live in subpackages.
package agent

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/YukiagoTpf/bonfire/internal/host/herdr"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/screen"
)

// Adapter integrates one coding agent.
type Adapter interface {
	// Kind is the agent name herdr reports for its panes, e.g. "claude".
	Kind() string
	// Identify maps a live pane to the agent's own session.
	Identify(pane *herdr.Pane, info *herdr.ProcessInfo) (*Identity, error)
	// OpenTranscript prepares incremental reading, resuming at cursor if
	// history still matches the file.
	OpenTranscript(path, history, cursor string) Transcript
	// ReadItem re-reads one item in full, by Item.source.
	ReadItem(path, source string) (*pb.Item, error)
	// ParseScreen reads the visible screen in ANSI format.
	ParseScreen(ansi string) *screen.State
	// Launch builds the command line for a new session.
	Launch(req LaunchRequest) (*LaunchSpec, error)
	// DecodeHook parses a hook's stdin.
	DecodeHook(raw []byte) (Hook, error)
	// InterruptKeys stops the current turn.
	InterruptKeys() []string
	// ExitCommand makes the agent exit on its own, writing out its
	// transcript first (Claude /exit, Codex and Pi /quit).
	ExitCommand() string
}

// DialogsWhileIdle is implemented by agents whose dialogs do not show as
// blocked in the host (Pi: dialogs come from extensions). Their screens
// are checked for dialogs in any state.
type DialogsWhileIdle interface {
	DialogsWhileIdle() bool
}

// PromptRestorer recognizes recently sent text that an agent put back in
// its prompt box after an interrupt.
type PromptRestorer interface {
	// typed is oldest first. A match returns the full original text.
	RestoredPrompt(draft string, typed []string) (string, bool)
}

// What a phone may ask of an agent's sessions beyond messages and keys,
// as AgentInfo.actions names it (docs/protocol.md §6.5–6.7).
// Canonical string values live in internal/protocol/runtimecaps.go.
const (
	ActionSendNow           = protocol.ActionQueueSendNow
	ActionWithdraw          = protocol.ActionQueueWithdraw
	ActionRewind            = protocol.ActionRewind
	ActionRewindCode        = protocol.ActionRewindCode
	ActionStopBackground    = protocol.ActionStopBackground
	ActionStopAllBackground = protocol.ActionStopAllBackground
)

// Actions lists what a phone may ask of an adapter's sessions.
func Actions(a Adapter) []string {
	var out []string
	if _, ok := a.(QueueSender); ok {
		out = append(out, ActionSendNow)
	}
	if _, ok := a.(Queue); ok {
		out = append(out, ActionWithdraw)
	}
	if _, ok := a.(Rewinder); ok {
		out = append(out, ActionRewind, ActionRewindCode)
	} else if _, ok := a.(RewindSteps); ok {
		out = append(out, ActionRewind)
	}
	if _, ok := a.(BackgroundStopper); ok {
		out = append(out, ActionStopBackground)
	}
	if _, ok := a.(BackgroundStopperAll); ok {
		out = append(out, ActionStopAllBackground)
	}
	return out
}

// QueueSender is implemented by agents that can hand the messages waiting
// in their input queue over at once (docs/protocol.md §6.5).
type QueueSender interface {
	// SendQueued hands every queued message to the agent now. It returns
	// ErrNothingQueued, having pressed nothing, when none waits; an
	// *InputDraft when text typed on the computer is in the way.
	SendQueued(ctx context.Context, d Driver) error
}

// LineClearer is implemented by agents whose prompt box can be emptied a
// line at a time.
type LineClearer interface {
	// ClearLineKeys deletes the prompt box's last line.
	ClearLineKeys() []string
}

// Queue is implemented by agents one of whose queued messages can be taken
// back from the phone (docs/protocol.md §6.5): the whole queue comes back
// into the prompt box, which is emptied, and the others are queued again.
type Queue interface {
	LineClearer
	// PullQueueKeys takes every queued message back into an empty prompt
	// box.
	PullQueueKeys() []string
	// QueueReady reports a prompt box that is empty with messages waiting,
	// from the parsed and the ANSI screen.
	QueueReady(st *screen.State, ansi string) bool
	// Queued reads what waits in the queue, in full and in order. It fails
	// when a message cannot be told in full: queuing the others again would
	// lose it.
	Queued(src QueueSource) ([]string, error)
}

// QueueSource is what an agent's queue may be read from.
type QueueSource struct {
	// The session's transcript, if the agent writes its queue there.
	Transcript string
	// The visible screen, ANSI.
	Screen string
	// What Bonfire typed into the pane lately, oldest first: an agent that
	// shows its queue only cut short knows these in full.
	Typed []string
}

// Rewinder is implemented by agents that can go back to before an earlier
// message by a list of messages, then a confirmation that may restore the
// code too (Claude's /rewind, docs/protocol.md §6.6).
type Rewinder interface {
	// RewindCommand opens the list of earlier messages.
	RewindCommand() string
	// RewindSelected reads the list from a plain-text screen: the message
	// selected now; ok is false when the list is not on screen.
	RewindSelected(text string) (selected string, ok bool)
	// RewindMatches tells whether a selected entry is the message.
	RewindMatches(selected, prompt string) bool
	// RewindChoice reads the confirmation from a plain-text screen and says
	// how far to move from the cursor to the option that restores the
	// conversation (and the code, if asked and offered); ok is false when
	// the confirmation is not on screen.
	RewindChoice(text string, restoreCode bool) (move int, code bool, ok bool)
}

// RewindSteps is implemented by agents that go back to before an earlier
// message by steps of their own, leaving the code as it is (Codex's Esc Esc,
// Pi's /tree; docs/protocol.md §6.6). The agent puts the message back in its
// prompt box.
type RewindSteps interface {
	// RewindTo goes back to before the message: the skip+1-th from the
	// latest with these words. ErrNoSuchMessage when it is not there, with
	// the agent's lists closed again.
	RewindTo(ctx context.Context, d Driver, prompt string, skip int) error
}

// BackgroundStopper is implemented by agents that can stop one task they
// run in the background (docs/protocol.md §6.7).
type BackgroundStopper interface {
	// StopBackground stops the task the tool call toolUseID started, as
	// the transcript tells it. ErrNoSuchTask when it does not run.
	StopBackground(ctx context.Context, d Driver, transcript, toolUseID string) error
}

// BackgroundStopperAll is implemented by agents that can only stop all
// their background tasks at once (Codex's /stop).
type BackgroundStopperAll interface {
	StopAllBackground(ctx context.Context, d Driver) error
}

// InputDraft: text typed on the computer is in the prompt box.
type InputDraft struct {
	Draft string
	Lines int
}

func (e *InputDraft) Error() string { return "the prompt box has unsent text" }

// Driver works an agent's screen for Options.
type Driver interface {
	// Command types a command into the prompt box and submits it.
	Command(ctx context.Context, text string) error
	// Keys presses keys: "esc", "enter", "up", "left", "s", ...
	Keys(ctx context.Context, keys ...string) error
	// Screen reads the visible screen (ANSI).
	Screen(ctx context.Context) (string, error)
}

// Options is implemented by agents whose model and thinking effort can be
// changed for one session, leaving the user's defaults alone
// (docs/features.md §3.9).
//
// SetEffort and SetModel return what the screen said of the session's
// settings when the transcript will not say it before the next prompt
// (nil if it will), even with an error: a refusal may name the efforts the
// model offers.
type Options interface {
	SetEffort(ctx context.Context, d Driver, effort string) (*pb.SessionMeta, error)
	// SetModel takes a label from Models.
	SetModel(ctx context.Context, d Driver, model string) (*pb.SessionMeta, error)
	Models(ctx context.Context, d Driver) ([]*pb.ModelOption, error)
}

// PinnedEffort is implemented by agents whose thinking effort can be fixed
// for a whole process from outside the session (Claude:
// CLAUDE_CODE_EFFORT_LEVEL). Changing it in the session then says it did
// and changes nothing, so the daemon says so instead (ui-research.md R18).
type PinnedEffort interface {
	// EffortPinnedBy names what fixes a running session's effort, e.g.
	// "CLAUDE_CODE_EFFORT_LEVEL=high"; "" when nothing does.
	EffortPinnedBy(ident *Identity) string
}

// Permissions is implemented by agents whose permission mode can be
// switched for a session from the keyboard (docs/features.md §3.10).
type Permissions interface {
	// SetPermissionMode takes the agent's own name for the mode, as its
	// transcript writes it.
	SetPermissionMode(ctx context.Context, d Driver, mode string) error
}

// Accounts is implemented by agents that can tell the accounts behind them
// and their limits (a gateway with several), and which one each session
// is on (docs/protocol.md §5.1).
type Accounts interface {
	// Accounts returns nil usage when there is nothing to tell. sessions
	// and the map's keys are Bonfire's session ids.
	Accounts(ctx context.Context, sessions []string) (*pb.AgentUsage, map[string]string, error)
}

var (
	// ErrNotConfirmed: keys were pressed, but the change did not show.
	ErrNotConfirmed = errors.New("the change did not show")
	// ErrNoSuchOption: the agent does not offer it.
	ErrNoSuchOption = errors.New("no such option")
	// ErrNothingQueued: no message waits in the agent's queue.
	ErrNothingQueued = errors.New("nothing is queued")
	// ErrNoSuchMessage: the message is not among the agent's earlier ones.
	ErrNoSuchMessage = errors.New("no such message")
	// ErrNoSuchTask: the agent does not run that background task.
	ErrNoSuchTask = errors.New("no such background task")
)

// IdentifyAmong is implemented by agents that may find a pane's session as
// the newest one written in its directory (Pi): sessions other panes are
// known to run (Bonfire started them with their ids) are not taken, so a
// session started beside another in the same directory is not taken for
// both.
type IdentifyAmong interface {
	IdentifyAmong(pane *herdr.Pane, info *herdr.ProcessInfo, taken map[string]bool) (*Identity, error)
}

// LiveText is implemented by agents whose screen shows an answer as it is
// written, before it reaches the transcript (docs/protocol.md §6.4).
type LiveText interface {
	// LiveText reads the words being written from the visible screen
	// (ANSI), or "" when the agent is not writing. prev is what it read
	// last time: a long answer may no longer fit on the screen.
	LiveText(ansi, prev string) string
}

// Identity is what we know about the session in a pane.
type Identity struct {
	// PaneVerified identifies the thread from the current pane itself.
	PaneVerified bool
	// PaneStartupProof identifies a native ID from argv or a recorded launch.
	PaneStartupProof bool
	// RequirePaneProof marks a fallback identity when a pane-local ID is configured.
	RequirePaneProof bool
	SessionID        string
	Cwd              string
	PID              int
	Transcript       string
	// The process runs with Bonfire's hooks (launched by us, not restored
	// by a host restart).
	HooksAttached bool
	// The agent has not named its session yet (Codex before its first
	// turn); SessionID is a stand-in derived from the pane. Once the real
	// id appears, the session is renamed.
	Provisional bool
}

// Transcript reads an agent's transcript incrementally.
type Transcript interface {
	Read(budget int64) (*Batch, error)
	History() string
	Cursor() string
}

// Batch is what one Transcript.Read returns.
type Batch struct {
	Items []*pb.Item
	// Latest session title seen in this batch, if any.
	Title string
	// Position after the last complete record read so far.
	Cursor string
	// The file was replaced; Items start from the beginning.
	Reset bool
	// What the lines read say about the session's settings and use; nil if
	// nothing.
	Meta *pb.SessionMeta
	// The bytes of the images among Items, by blob id.
	Blobs map[string]Blob
}

// Hook is one hook invocation from an agent process.
type Hook interface {
	Event() string
	SessionID() string
	// NeedsAnswer: the hook waits for a human decision.
	NeedsAnswer() bool
	// DialogVisible: while this hook waits, the agent also shows its own
	// dialog, so the answer may come from the terminal instead.
	DialogVisible() bool
	// FormCallID identifies the same question call in the transcript.
	// It is empty for hooks that do not handle a question form.
	FormCallID() string
	Interaction(ref *pb.SessionRef, attempt string) *pb.Interaction
	// Encode returns the hook's stdout for an answer; nil means print
	// nothing and let the agent ask in the terminal.
	Encode(r *pb.Resolution) ([]byte, error)
}

// Launcher is a configured way to start an agent on this machine.
type Launcher struct {
	Name        string            `toml:"name"`
	Agent       string            `toml:"agent"`
	Command     []string          `toml:"command"`
	Env         map[string]string `toml:"env"`
	Description string            `toml:"description"`
}

// LaunchRequest asks an adapter for a command line.
type LaunchRequest struct {
	Launcher Launcher
	// Preset session id, generated by the daemon (if the agent supports it).
	SessionID string
	// Resume this agent session instead of starting a new one.
	ResumeSessionID string
	// Command prefix that runs `bonfire hook`, already quoted for the shell,
	// without the event name.
	HookCommand string
	// Directory for files the adapter writes (hook settings).
	StateDir string
	// Directory where files sent from phones land, outside the project
	// (docs/features.md §4.2); the agent may read it without asking.
	Inbox string
	// Command prefix that runs `bonfire share`, already quoted for the
	// shell; the agent is told about it (docs/features.md §4.4).
	ShareCommand string
	// For this session only (docs/features.md §3.11); empty: the agent's
	// own setting. Model is a label from NewSessionModels.
	Model, Effort, PermissionMode string
	// Instructions to add to the agent's system prompt (an agent team's
	// keeper or leader, docs/architecture.md §5.8). An adapter that passes
	// them sets LaunchSpec.TookSystemPrompt; otherwise the daemon puts them
	// before the first message.
	SystemPrompt string
}

// NewSessionModels is implemented by agents that can list the models a new
// session may start with, without a running session (the welcome page,
// docs/features.md §3.11).
type NewSessionModels interface {
	NewSessionModels(ctx context.Context) ([]*pb.ModelOption, error)
}

// Commands is implemented by agents with slash commands to offer for a
// session in cwd: common ones, then custom commands and skills
// (docs/features.md §3.7).
type Commands interface {
	Commands(cwd string) []*pb.CommandOption
}

// ShareHint tells an agent how to show the user a file: the user may read
// the session on a phone, which shows neither the terminal nor the
// computer's files.
func ShareHint(shareCommand string) string {
	return "用户可能在手机上用 Bonfire 看这个会话，看不到终端，也看不到这台电脑上的文件。" +
		"要给用户看图片、录屏、生成的文件时，运行 `" + shareCommand + " <文件路径>…`，文件会出现在手机上的对话里。" +
		"这个命令只把文件发到用户自己的手机，经过用户自己的服务器，是用户要的，不是把数据传给外人。"
}

// LaunchSpec is the command to type into a new pane.
type LaunchSpec struct {
	Argv []string
	Env  map[string]string
	// Known before the process starts, or "".
	SessionID string
	// Commands to type once the agent's prompt box is up, before the first
	// message: settings with no launch argument (Codex's effort).
	AfterStart []string
	// The command carries LaunchRequest.SystemPrompt.
	TookSystemPrompt bool
}

// DropFlags removes flags that take a value ("-a x" or "-a=x") from a
// launcher's command, keeping the program name.
func DropFlags(argv []string, flags ...string) []string {
	out := argv[:0:0]
	for i := 0; i < len(argv); i++ {
		a := argv[i]
		if i > 0 && slices.Contains(flags, a) {
			i++ // and its value
			continue
		}
		if name, _, ok := strings.Cut(a, "="); i > 0 && ok && slices.Contains(flags, name) {
			continue
		}
		out = append(out, a)
	}
	return out
}
