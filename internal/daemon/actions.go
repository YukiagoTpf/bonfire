package daemon

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/host/herdr"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/screen"
	"google.golang.org/protobuf/proto"
)

const (
	msgIDKeep = 10 * time.Minute
	// herdr's shell needs a moment to read its rc files before typing.
	shellSettle = 300 * time.Millisecond
	// How long a new session may take before its first prompt is dropped.
	firstPromptWait = 30 * time.Minute
	// An agent reads a pasted image path and turns it into an attachment.
	imagePasteSettle = 400 * time.Millisecond
)

// Actions carries out what clients ask for on this machine's environment.
type Actions struct {
	env      *Env
	starter  *herdrStarter
	cfg      *Config
	adapters map[string]agent.Adapter
	stateDir string
	hookCmd  string
	log      *slog.Logger

	mu   sync.Mutex
	sent map[sentKey]sentMsg
	// Recent distinct screen samples, guarded by mu (send_screen.go).
	screenWarnings map[screenWarning]time.Time
	// Set by the stack before serving requests.
	pendingCard func(sessionID string) bool
	// One writer at a time per session: a message must not land in a
	// picker another request has open.
	typing map[string]*sync.Mutex
	// Launch tokens and agent teams' panes (team.go).
	team *teamState
	// Optional authenticator for headless runtime session tokens (BONFIRE_SESSION_TOKEN),
	// guarded by mu so daemon startup never races with incoming local socket calls.
	runtimeCaller func(token string) (envID, sessionID string, ok bool)
}

// SetRuntimeCaller registers or clears the authenticator for runtime session tokens.
func (a *Actions) SetRuntimeCaller(fn func(token string) (envID, sessionID string, ok bool)) {
	a.mu.Lock()
	a.runtimeCaller = fn
	a.mu.Unlock()
}

func (a *Actions) getRuntimeCaller() func(token string) (envID, sessionID string, ok bool) {
	a.mu.Lock()
	fn := a.runtimeCaller
	a.mu.Unlock()
	return fn
}

type sentMsg struct {
	result  *pb.SendResult
	err     error
	at      time.Time
	receipt *promptReceipt
}

type sentKey struct {
	session *sessionInput
	id      string
}

// NewActions creates the action handler. hookCmd is the shell-quoted
// command prefix for `bonfire hook` without --agent/--event.
func NewActions(env *Env, cfg *Config, adapters []agent.Adapter, stateDir, hookCmd string, log *slog.Logger) *Actions {
	m := map[string]agent.Adapter{}
	for _, a := range adapters {
		m[a.Kind()] = a
	}
	if log == nil {
		log = slog.Default()
	}
	teamPath := ""
	if stateDir != "" {
		teamPath = filepath.Join(stateDir, teamFile)
	}
	a := &Actions{env: env, cfg: cfg, adapters: m, stateDir: stateDir, hookCmd: hookCmd, log: log, sent: map[sentKey]sentMsg{}, typing: map[string]*sync.Mutex{}, team: loadTeamState(teamPath)}
	env.useTeam(a.team)
	return a
}

func refused(r pb.Refusal, msg string) error {
	return &protocol.Error{Msg: &pb.Error{
		Code: protocol.CodeRefused, Message: msg,
		Detail: &pb.Error_Refusal{Refusal: &pb.SendRefusal{Refusal: r, Delivery: pb.Delivery_DELIVERY_NONE}}}}
}

func paneUnverified() error {
	return refused(pb.Refusal_REFUSAL_PANE_UNVERIFIED, "the session's terminal pane could not be confirmed. Restart any running Codex TUI after changing the thread-id status line")
}

// pane resolves a live session to its pane after checking that the pane
// still runs that session (docs/architecture.md §8.5, step 1).
func (a *Actions) pane(ctx context.Context, sessionID string) (string, agent.Adapter, error) {
	pane, ad, _, err := a.paneWithTranscript(ctx, sessionID)
	return pane, ad, err
}

func (a *Actions) paneWithTranscript(ctx context.Context, sessionID string) (string, agent.Adapter, string, error) {
	return a.paneWithApproval(ctx, sessionID, "")
}

// paneWithApproval accepts a continued Codex approval only for its own
// screen card. Other writers still need the live thread ID.
func (a *Actions) paneWithApproval(ctx context.Context, sessionID, approvalRev string) (string, agent.Adapter, string, error) {
	return a.resolvePane(ctx, sessionID, approvalRev, false)
}

// resolvePane only accepts a covered Codex footer for the specific
// approval card or for an interactive terminal displaying that approval.
func (a *Actions) resolvePane(ctx context.Context, sessionID, approvalRev string, terminal bool) (string, agent.Adapter, string, error) {
	if a.env.unverifiedCodexPane(sessionID) {
		return "", nil, "", paneUnverified()
	}
	paneID, ad, ident, live := a.env.lookup(sessionID)
	if ad == nil {
		return "", nil, "", protocol.Errorf(protocol.CodeNotFound, "no session %s", sessionID)
	}
	if !live || paneID == "" {
		return "", nil, "", refused(pb.Refusal_REFUSAL_SESSION_OFFLINE, "the agent is not running")
	}
	info, err := a.env.host.ProcessInfo(ctx, paneID)
	if err != nil {
		return "", nil, "", refused(pb.Refusal_REFUSAL_PANE_CHANGED, "pane is gone")
	}
	snap := a.env.paneOf(sessionID)
	if snap.PaneID == "" {
		snap = herdr.Pane{PaneID: paneID, Cwd: ident.Cwd}
	}
	if codexFooterConfigured(ad) {
		p, err := a.env.host.PaneGet(ctx, paneID)
		if err != nil || p == nil || p.PaneID != paneID {
			a.env.Kick()
			return "", nil, "", paneUnverified()
		}
		proof, _ := a.env.verifiedCodexPane(ctx, ad, p, info, approvalRev, terminal)
		if proof == nil || ad.Kind()+":"+proof.SessionID != sessionID ||
			a.env.duplicateFooter(ctx, ad, p, proof.SessionID) {
			a.env.Kick()
			return "", nil, "", paneUnverified()
		}
		currentPane, _, current, stillLive := a.env.lookup(sessionID)
		if !stillLive || currentPane != paneID || !current.PaneVerified || current.PID != proof.PID {
			return "", nil, "", paneUnverified()
		}
		return paneID, ad, proof.Transcript, nil
	}
	if ad.Kind() == "agy" {
		// Agy's conversation ID comes from herdr. The cached pane may
		// still name the previous conversation in the same process.
		p, err := a.env.host.PaneGet(ctx, paneID)
		if err != nil || p == nil || p.PaneID != paneID {
			return "", nil, "", refused(pb.Refusal_REFUSAL_PANE_CHANGED, "cannot confirm agy's pane")
		}
		snap = *p
	}
	now, err := ad.Identify(&snap, info)
	if err == nil && ad.Kind() == "agy" && ident.PID != now.PID {
		return "", nil, "", refused(pb.Refusal_REFUSAL_PANE_CHANGED, "the pane runs a different agy process")
	}
	if err == nil && now.Provisional {
		// Started by us and not written yet (Pi): known by our id.
		if want := a.env.launchedSession(paneID); want != "" {
			now.SessionID = want
		}
	}
	if err != nil || ad.Kind()+":"+now.SessionID != sessionID {
		return "", nil, "", refused(pb.Refusal_REFUSAL_PANE_CHANGED, "the pane runs something else now")
	}
	return paneID, ad, now.Transcript, nil
}

func (a *Actions) readScreen(ctx context.Context, paneID string, ad agent.Adapter) (*screen.State, error) {
	st, _, err := a.readScreenWithText(ctx, paneID, ad)
	return st, err
}

func (a *Actions) readScreenWithText(ctx context.Context, paneID string, ad agent.Adapter) (*screen.State, string, error) {
	r, err := a.env.host.Read(ctx, herdr.ReadRequest{PaneID: paneID, Source: herdr.SourceVisible, Format: herdr.FormatANSI})
	if err != nil {
		return nil, "", err
	}
	return ad.ParseScreen(r.Text), r.Text, nil
}

// SendMessage types a message into the agent's prompt box and submits it,
// unless something on screen makes that unsafe.
func (a *Actions) SendMessage(ctx context.Context, m *pb.SendMessage) (*pb.SendResult, error) {
	defer a.lockTyping(m.GetSession().GetSessionId())()
	if a.cfg.Policy.DisableSend {
		return nil, protocol.Errorf(protocol.CodeForbidden, "sending is disabled on this machine")
	}
	if strings.TrimSpace(m.GetText()) == "" && len(m.GetAttachments()) == 0 {
		return nil, protocol.Errorf(protocol.CodeInvalid, "empty message")
	}
	if len(m.GetImages()) > 0 {
		return nil, protocol.Errorf(protocol.CodeUnsupported, "send images as attachments")
	}
	id, retry := m.GetClientMsgId(), m.GetRetryOf()
	input := a.env.sessionInput(m.GetSession().GetSessionId())
	if retry != "" && (id == "" || retry == id) {
		return nil, protocol.Errorf(protocol.CodeInvalid, "a retry needs a new client message id")
	}
	if prev, ok := a.lookupSent(input, id); ok {
		return prev.result, prev.err
	}
	attempt, known := a.lookupSent(input, retry)
	attempt.err = a.sendMessage(ctx, m, &attempt)
	attempt.result = nil
	if attempt.err == nil {
		attempt.result = &pb.SendResult{Delivery: pb.Delivery_DELIVERY_YES}
	}
	if input != nil && id != "" && (attempt.err == nil || protocol.CodeOf(attempt.err) == protocol.CodeRefused && !typedNothing(attempt.err)) {
		// Delivered or unknown: remember, so a resend (say, after the hub
		// restarted and forgot it) never types it again.
		a.mu.Lock()
		attempt.at = time.Now()
		a.sent[sentKey{input, id}] = attempt
		if retry != "" && !known && attempt.receipt != nil {
			a.sent[sentKey{input, retry}] = attempt
		}
		a.mu.Unlock()
	}
	return attempt.result, attempt.err
}

// typedNothing reports whether a failed send surely left the pane alone: a
// refusal that is not in flight. Those may be tried again.
func typedNothing(err error) bool {
	var pe *protocol.Error
	if err == nil || !errors.As(err, &pe) || pe.Msg.GetCode() != protocol.CodeRefused {
		return false
	}
	return !pe.Msg.GetInFlight() && pe.Msg.GetRefusal().GetDelivery() != pb.Delivery_DELIVERY_UNKNOWN
}

func (a *Actions) sendMessage(ctx context.Context, m *pb.SendMessage, attempt *sentMsg) error {
	sid := m.GetSession().GetSessionId()
	paneID, ad, transcript, err := a.paneWithTranscript(ctx, sid)
	if err != nil {
		return err
	}
	files, err := a.sentFiles(sid, m.GetAttachments())
	if err != nil {
		return err
	}
	paste, rest := splitSentFiles(ad, files)
	text := strings.TrimLeft(m.GetText()+note(rest), "\n")
	check := a.deliveryCheck(sid, paneID, ad, transcript, text, paste)
	retry := m.GetRetryOf() != ""
	if retry {
		var pe *protocol.Error
		if errors.As(attempt.err, &pe) {
			check.knownDraft = pe.Msg.GetRefusal().GetDraft()
		}
		if err := check.retry(ctx, attempt.receipt, m.GetRetryOf()); err != nil {
			return err
		}
		attempt.receipt = check.typed.promptReceipt
		if check.confirmed() {
			return nil
		}
	} else {
		check.typed.id = m.GetClientMsgId()
	}
	st, ansi, err := a.promptBox(ctx, paneID, ad)
	if err != nil {
		return err
	}
	check.unrecognized = st == nil
	enterOnly := false
	if st != nil && st.Draft != "" {
		if retry {
			if !check.retryDraft(st.Draft) {
				return draftRefusal(st)
			}
			enterOnly = true
		} else if _, matched := a.restoredPrompt(ad, sid, st.Draft); matched {
			if err := a.clearRestoredPrompt(ctx, paneID, ad, st.Draft); err != nil {
				return refused(pb.Refusal_REFUSAL_INPUT_DRAFT, "the restored draft did not clear")
			}
		} else if m.GetClearDraft() == "" || m.GetClearDraft() != st.Draft || st.DraftLines != 1 {
			return draftRefusal(st)
		} else if err := a.clearDraft(ctx, paneID, ad); err != nil {
			return err
		}
	}
	if err := check.begin(ctx, retry); err != nil {
		return err
	}
	if check.unrecognized {
		if a.terminalInteractionPending(check.sid, check.before) {
			return refused(pb.Refusal_REFUSAL_DIALOG_OPEN, "a dialog is waiting for an answer")
		}
		if !m.GetSendAnyway() {
			return a.unrecognizedScreen(paneID, ad.Kind(), ansi)
		}
	}
	if retry {
		found, complete := check.inTranscript(ctx)
		if found || st != nil && st.Draft == "" && check.before == herdr.StatusWorking {
			check.accept()
			check.input.remember(check.typed)
			return nil
		}
		if !complete || !enterOnly && !canRetype(check.before) {
			return deliveryRefusal(pb.Refusal_REFUSAL_NOT_CONFIRMED, "")
		}
	}
	attempt.receipt = check.typed.promptReceipt
	check.input.remember(check.typed)
	a.env.touch(sid)
	var blocked func() bool
	if check.unrecognized {
		a.log.Info("sending anyway", "agent", ad.Kind(), "pane", paneID, "rows", screenLogRows(ansi))
		if len(paste) != 0 {
			// Image pastes and an image-only Enter bypass herdr's agent.prompt
			// guard. Check again after each pause for the agent to read an image.
			blocked = func() bool { return a.terminalInteractionPending(check.sid, check.status(ctx)) }
		}
	}
	pasted := false
	if !enterOnly {
		pasted, err = a.pasteImages(ctx, paneID, paste, blocked)
	}
	if err == nil && blocked != nil && blocked() {
		err = refused(pb.Refusal_REFUSAL_DIALOG_OPEN, "a dialog appeared")
	}
	if err == nil {
		if enterOnly || strings.TrimSpace(text) == "" {
			err = a.env.host.SendKeys(ctx, paneID, []string{"enter"})
		} else {
			_, err = a.env.host.AgentPrompt(ctx, paneID, text)
		}
	}
	if err != nil {
		if !pasted && (herdr.IsCode(err, "agent_blocked") || typedNothing(err)) {
			check.input.forget(check.typed)
			return refused(pb.Refusal_REFUSAL_DIALOG_OPEN, "a dialog appeared")
		}
		return &protocol.Error{Msg: &pb.Error{
			Code: protocol.CodeRefused, Message: "typing failed midway", InFlight: true,
			Detail: &pb.Error_Refusal{Refusal: &pb.SendRefusal{Delivery: pb.Delivery_DELIVERY_UNKNOWN}}}}
	}
	return check.verifyDelivery(ctx)
}

// sentFiles finds the files sent with a message in the session's inbox.
func (a *Actions) sentFiles(sid string, atts []*pb.Attachment) ([]sentFile, error) {
	var out []sentFile
	for _, at := range atts {
		p, err := a.env.files.Inbox(sid, at)
		if err != nil {
			return nil, err
		}
		c := &pb.Attachment{BlobId: at.GetBlobId(), Name: filepath.Base(p), Mime: at.GetMime(), Size: at.GetSize()}
		if c.Mime == "" {
			c.Mime = typeOf(p)
		}
		out = append(out, sentFile{path: p, a: c})
	}
	return out, nil
}

// Work out the exact prompt before retry checks or pane writes.
func splitSentFiles(ad agent.Adapter, files []sentFile) (paste, rest []sentFile) {
	pi, ok := ad.(agent.PastedImages)
	for _, f := range files {
		if !ok || !strings.HasPrefix(f.a.GetMime(), "image/") {
			rest = append(rest, f)
			continue
		}
		paste = append(paste, f)
		if !pi.ImagesInTranscript() {
			rest = append(rest, f)
		}
	}
	return paste, rest
}

func (a *Actions) pasteImages(ctx context.Context, paneID string, files []sentFile, blocked func() bool) (bool, error) {
	for i, f := range files {
		if blocked != nil && blocked() {
			return i > 0, refused(pb.Refusal_REFUSAL_DIALOG_OPEN, "a dialog appeared")
		}
		if err := a.env.host.SendInput(ctx, paneID, f.path, nil); err != nil {
			return i > 0, err
		}
		time.Sleep(imagePasteSettle)
	}
	return len(files) > 0, nil
}

func draftRefusal(st *screen.State) error {
	r := &pb.SendRefusal{Refusal: pb.Refusal_REFUSAL_INPUT_DRAFT, Delivery: pb.Delivery_DELIVERY_NONE, Draft: st.Draft}
	if st.DraftLines == 1 {
		r.Clearable = st.Draft
	}
	return &protocol.Error{Msg: &pb.Error{Code: protocol.CodeRefused, Message: "the prompt box has unsent text", Detail: &pb.Error_Refusal{Refusal: r}}}
}

// clearDraft empties a one-line draft and checks that it is gone.
func (a *Actions) clearDraft(ctx context.Context, paneID string, ad agent.Adapter) error {
	if err := a.env.host.SendKeys(ctx, paneID, []string{"ctrl+e", "ctrl+u"}); err != nil {
		return refused(pb.Refusal_REFUSAL_INPUT_DRAFT, "could not clear the draft")
	}
	time.Sleep(150 * time.Millisecond)
	st, err := a.readScreen(ctx, paneID, ad)
	if err != nil || !st.InputVisible || st.Draft != "" || st.Dialog != nil {
		return refused(pb.Refusal_REFUSAL_INPUT_DRAFT, "the draft did not clear")
	}
	return nil
}

func (a *Actions) lookupSent(input *sessionInput, id string) (sentMsg, bool) {
	if input == nil || id == "" {
		return sentMsg{}, false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	now := time.Now()
	for k, v := range a.sent {
		if now.Sub(v.at) > msgIDKeep {
			delete(a.sent, k)
		}
	}
	s, ok := a.sent[sentKey{input, id}]
	return s, ok
}

// SendKeys presses keys in a session's pane.
func (a *Actions) SendKeys(ctx context.Context, m *pb.SendKeys) error {
	if a.cfg.Policy.DisableSend {
		return protocol.Errorf(protocol.CodeForbidden, "sending is disabled on this machine")
	}
	paneID, _, err := a.pane(ctx, m.GetSession().GetSessionId())
	if err != nil {
		return err
	}
	a.env.touch(m.GetSession().GetSessionId())
	if t := m.GetText(); t != "" {
		if err := a.env.host.SendInput(ctx, paneID, t, nil); err != nil {
			return err
		}
	}
	if len(m.GetKeys()) > 0 {
		return a.env.host.SendKeys(ctx, paneID, m.GetKeys())
	}
	return nil
}

// Interrupt stops the agent's current turn. The keys go out whatever the
// screen shows: Esc also cancels dialogs, and the user may mean that.
// For agents that put an interrupted message back into their prompt box
// (Claude), a clean screen before the keys starts a short watch that hands
// such a message back to Bonfire (restore.go).
func (a *Actions) Interrupt(ctx context.Context, m *pb.Interrupt) error {
	sid := m.GetSession().GetSessionId()
	if input := a.env.sessionInput(sid); input != nil {
		defer input.interrupt()()
	}
	paneID, ad, err := a.pane(ctx, sid)
	if err != nil {
		return err
	}
	restorer, watch := ad.(agent.PromptRestorer)
	if watch && !a.cfg.Policy.DisableSend {
		st, err := a.readScreen(ctx, paneID, ad)
		watch = err == nil && st.Dialog == nil && st.InputVisible && st.Draft == ""
	} else {
		watch = false
	}
	a.env.touch(sid)
	if err := a.env.host.SendKeys(ctx, paneID, ad.InterruptKeys()); err != nil {
		return err
	}
	if watch {
		go a.restoreInterruptedPrompt(sid, paneID, ad, restorer)
	}
	return nil
}

// ReadScreen returns the pane's screen.
func (a *Actions) ReadScreen(ctx context.Context, m *pb.ReadScreen) (*pb.Screen, error) {
	sid := m.GetSession().GetSessionId()
	if a.env.unverifiedCodexPane(sid) {
		return nil, paneUnverified()
	}
	paneID, _, _, live := a.env.lookup(sid)
	if !live {
		return nil, refused(pb.Refusal_REFUSAL_SESSION_OFFLINE, "the agent is not running")
	}
	req := herdr.ReadRequest{PaneID: paneID, Source: herdr.SourceVisible, Format: herdr.FormatText, Lines: int(m.GetLines())}
	if m.GetRecent() {
		req.Source = herdr.SourceRecent
	}
	if m.GetAnsi() {
		req.Format = herdr.FormatANSI
	}
	r, err := a.env.host.Read(ctx, req)
	if err != nil {
		return nil, err
	}
	return &pb.Screen{Text: r.Text, HostStatus: hostStatus(a.env.statusOfSession(m.GetSession().GetSessionId()))}, nil
}

// ListLaunchers returns the configured launchers.
func (a *Actions) ListLaunchers() *pb.LauncherList {
	out := &pb.LauncherList{}
	for _, l := range a.cfg.Launchers {
		if a.adapters[l.Agent] != nil {
			out.Launchers = append(out.Launchers, &pb.Launcher{Name: l.Name, Agent: l.Agent, Description: l.Description})
		}
	}
	out.TakesFiles = a.env.files != nil
	return out
}

// StartSession opens a new tab in herdr and starts an agent in it.
func (a *Actions) StartSession(ctx context.Context, m *pb.StartSession) (*pb.SessionSummary, error) {
	if a.cfg.Policy.DisableStartSession {
		return nil, protocol.Errorf(protocol.CodeForbidden, "starting sessions is disabled on this machine")
	}
	l, ok := a.cfg.Launcher(m.GetLauncher())
	if prefix, _, cut := strings.Cut(m.GetResumeAgentSessionId(), ":"); !ok && m.GetLauncher() == "" && cut {
		// A session the user started on the computer has no launcher:
		// resume it with the first one of its agent.
		l, ok = a.cfg.LauncherOf(prefix)
	}
	if !ok && m.GetLauncher() == "" && m.GetRole() != pb.SessionRole_SESSION_ROLE_UNSPECIFIED {
		// A keeper or leader the hub opens with no launcher of a session
		// to go by (AskKeeper in a new project): Claude's first, else the
		// first there is.
		if l, ok = a.cfg.LauncherOf("claude"); !ok && len(a.cfg.Launchers) > 0 {
			l, ok = a.cfg.Launchers[0], true
		}
	}
	if !ok {
		return nil, protocol.Errorf(protocol.CodeInvalid, "no launcher %q on this machine", m.GetLauncher())
	}
	ad := a.adapters[l.Agent]
	if ad == nil {
		return nil, protocol.Errorf(protocol.CodeUnsupported, "agent %q is not supported", l.Agent)
	}
	cwd := filepath.Clean(m.GetCwd())
	if !filepath.IsAbs(cwd) || !a.cfg.Policy.DirAllowed(cwd) {
		return nil, protocol.Errorf(protocol.CodeForbidden, "directory %s is not allowed", cwd)
	}
	for _, opt := range []string{m.GetModel(), m.GetEffort(), m.GetPermissionMode()} {
		if !launchOption(opt) {
			return nil, protocol.Errorf(protocol.CodeInvalid, "bad option %q", opt)
		}
	}
	for _, at := range m.GetAttachments() {
		if !protocol.ValidBlobID(at.GetBlobId()) {
			return nil, protocol.Errorf(protocol.CodeInvalid, "bad file id")
		}
	}
	if a.starter != nil {
		if err := a.starter.Ensure(ctx); err != nil {
			return nil, err
		}
	}
	// The session ref is "<agent>:<id>"; resuming wants the agent's own id.
	resume := m.GetResumeAgentSessionId()
	if prefix, rest, ok := strings.Cut(resume, ":"); ok && prefix == l.Agent {
		resume = rest
	}
	if resume != "" {
		if sum, err := a.openAlready(ctx, l.Agent+":"+resume, m); sum != nil || err != nil {
			return sum, err
		}
	}
	if resume != "" && m.GetRole() != pb.SessionRole_SESSION_ROLE_UNSPECIFIED && a.cfg.Team.Disable {
		// No teams here: the member comes back as a session of its own.
		m = proto.Clone(m).(*pb.StartSession)
		m.Role, m.ParentPaneId = pb.SessionRole_SESSION_ROLE_UNSPECIFIED, ""
	}
	if err := a.checkTeam(ctx, m); err != nil {
		return nil, err
	}
	guide := teamGuide(m.GetRole())
	spec, err := ad.Launch(agent.LaunchRequest{
		Launcher: l, SessionID: newUUID(), ResumeSessionID: resume,
		HookCommand: a.hookCmd + " --agent " + l.Agent + " --event", StateDir: a.stateDir,
		Inbox: a.env.files.InboxRoot(), ShareCommand: strings.TrimSuffix(a.hookCmd, " hook") + " share",
		Model: m.GetModel(), Effort: m.GetEffort(),
		PermissionMode: a.cfg.Team.teamPermissionMode(m.GetRole(), l.Agent, m.GetPermissionMode()),
		SystemPrompt:   guide,
	})
	if err != nil {
		return nil, err
	}
	// BONFIRE_HOME lets the agent's hooks find this daemon even when it
	// does not run from the default home.
	env := map[string]string{"BONFIRE_LAUNCH": randomHex(8), "BONFIRE_HOME": a.stateDir}
	for k, v := range spec.Env {
		env[k] = v
	}

	paneID, err := a.openPane(ctx, cwd, m, env)
	if err != nil {
		return nil, err
	}
	time.Sleep(shellSettle)
	if err := a.env.host.SendInput(ctx, paneID, shellJoin(spec.Argv), []string{"enter"}); err != nil {
		return nil, err
	}
	sid := ""
	if spec.SessionID != "" {
		sid = l.Agent + ":" + spec.SessionID
		a.env.expectLaunch(sid, l.Name, paneID)
	} else {
		a.env.expectPane(paneID, l.Name)
	}
	a.env.Kick()
	if p, atts := firstText(guide, m.GetPrompt(), spec.TookSystemPrompt, resume != ""), m.GetAttachments(); p != "" || len(atts) > 0 || len(spec.AfterStart) > 0 {
		go a.firstPrompt(context.WithoutCancel(ctx), sid, paneID, spec.AfterStart, p, atts)
	}
	return &pb.SessionSummary{
		Ref:   &pb.SessionRef{EnvId: a.env.ID, SessionId: sid},
		Agent: l.Agent, Cwd: cwd, Launcher: l.Name, PaneId: paneID,
		HostStatus: pb.HostStatus_HOST_STATUS_UNKNOWN, LaunchedByBonfire: true, HooksAttached: l.Agent != "agy",
	}, nil
}

// openAlready looks, before a session is resumed, whether it is open in a
// pane already (ui-research.md R18): two agents on one transcript would
// write over each other. Open in one pane, the app goes on with that one;
// in several, or to be started with other settings, it refuses.
func (a *Actions) openAlready(ctx context.Context, sid string, m *pb.StartSession) (*pb.SessionSummary, error) {
	// A fresh look: it may have been opened on the computer a moment ago.
	a.env.refresh(ctx)
	if a.env.unverifiedCodexPane(sid) {
		return nil, paneUnverified()
	}
	if a.env.ambiguousSession(sid) {
		return nil, refused(pb.Refusal_REFUSAL_OPEN_ELSEWHERE, "the session is open in more than one pane")
	}
	paneID, ad, ident, live := a.env.lookup(sid)
	if !live || ad == nil {
		return nil, nil
	}
	if m.GetModel() != "" || m.GetEffort() != "" || m.GetPermissionMode() != "" {
		return nil, refused(pb.Refusal_REFUSAL_OPEN_ELSEWHERE, "the session is open in pane "+paneID+"; end it there first")
	}
	a.log.Info("resume: the session is open already; going on with it", "session", sid, "pane", paneID)
	sum := &pb.SessionSummary{
		Ref: &pb.SessionRef{EnvId: a.env.ID, SessionId: sid}, Agent: ad.Kind(), PaneId: paneID,
		HostStatus: hostStatus(a.env.statusOfSession(sid)),
	}
	if ident != nil {
		sum.Cwd, sum.HooksAttached = ident.Cwd, ident.HooksAttached
	}
	return sum, nil
}

// openTab finds the workspace (by label, default: the directory name) or
// creates it, and opens a tab without taking focus on the desktop.
func (a *Actions) openTab(ctx context.Context, cwd, workspace string, env map[string]string) (string, error) {
	label := workspace
	if label == "" {
		label = filepath.Base(cwd)
	}
	snap, err := a.env.host.Snapshot(ctx)
	if err != nil {
		return "", err
	}
	for _, w := range snap.Workspaces {
		if w.Label == label {
			c, err := a.env.host.TabCreate(ctx, herdr.TabCreate{WorkspaceID: w.WorkspaceID, Cwd: cwd, Env: env})
			if err != nil {
				return "", err
			}
			return c.RootPane.PaneID, nil
		}
	}
	c, err := a.env.host.WorkspaceCreate(ctx, herdr.WorkspaceCreate{Cwd: cwd, Label: label, Env: env})
	if err != nil {
		return "", err
	}
	return c.RootPane.PaneID, nil
}

// firstPrompt waits until the new agent shows an empty prompt box, then
// types the commands that set what no launch argument could, and sends the
// first message with its files. Dialogs on the way (folder trust) are
// answered by the user through their cards. Without a session id up front
// (Codex), the session is found by its pane. It outlives the request, which
// is answered before the agent is ready, but not the environment: what a
// stopped one knows of its panes no longer changes.
func (a *Actions) firstPrompt(ctx context.Context, sid, pane string, commands []string, text string, atts []*pb.Attachment) {
	ctx, cancel := context.WithTimeout(ctx, firstPromptWait)
	defer cancel()
	var input *sessionInput
	for {
		if current := a.env.sessionInPane(pane); current != "" {
			currentInput := a.env.sessionInput(current)
			if sid == "" || sid == current || input != nil && currentInput == input {
				sid, input = current, currentInput // follow a rename of the same session
			}
		}
		paneID, ad, _, live := a.env.lookup(sid)
		footer := codexFooterConfigured(ad)
		if live && paneID == pane && footer {
			checked, _, err := a.pane(ctx, sid)
			live = err == nil && checked == pane
		}
		if live && ad != nil && paneID == pane {
			if st, err := a.readScreen(ctx, paneID, ad); err == nil && st.Dialog == nil && st.InputVisible && st.Draft == "" {
				if len(commands) > 0 {
					if _, err := a.env.host.AgentPrompt(ctx, paneID, commands[0]); err != nil {
						a.log.Warn("start command not typed", "session", sid, "command", commands[0], "err", err)
					}
					commands = commands[1:]
					time.Sleep(time.Second) // let it answer before the next
					continue
				}
				if text == "" && len(atts) == 0 {
					return
				}
				// Sent before the session had an inbox (docs/features.md §4.2).
				a.env.files.Adopt(sid, atts)
				_, err := a.SendMessage(ctx, &pb.SendMessage{Session: &pb.SessionRef{EnvId: a.env.ID, SessionId: sid},
					Text: text, Attachments: atts, ClientMsgId: "first-" + sid})
				if err == nil {
					return
				}
				var pe *protocol.Error
				if !errors.As(err, &pe) || !typedNothing(err) ||
					pe.Msg.GetRefusal().GetRefusal() != pb.Refusal_REFUSAL_DIALOG_OPEN &&
						!(footer && pe.Msg.GetRefusal().GetRefusal() == pb.Refusal_REFUSAL_PANE_UNVERIFIED) {
					a.log.Warn("first prompt not sent", "session", sid, "err", err)
					return
				}
				// The screen or its binding changed since the readiness check. Wait for the
				// normal input gate again with the same message ID.
			}
		}
		select {
		case <-ctx.Done():
			// Restore only text for a session this launch actually found.
			// The hub can decline if another device already has a draft.
			if errors.Is(ctx.Err(), context.DeadlineExceeded) && input != nil && a.env.sessionInput(sid) == input && text != "" && len(atts) == 0 {
				if taken, _ := a.requestDraftRestore(context.WithoutCancel(ctx), sid, text); taken {
					a.log.Info("first prompt saved as a draft after the readiness timeout", "session", sid)
					return
				}
			}
			a.log.Warn("first prompt dropped: the session never became ready", "session", sid)
			return
		case <-a.env.stopped:
			a.log.Warn("first prompt dropped: the environment stopped", "session", sid)
			return
		case <-time.After(time.Second):
		}
	}
}

// SourceItems reads items straight from a transcript, for history the hub
// does not hold.
func (a *Actions) SourceItems(m *pb.SourceItemsRequest) (*pb.SourceItemsPage, error) {
	_, ad, ident, _ := a.env.lookup(m.GetSession().GetSessionId())
	if ad == nil || ident == nil || ident.Transcript == "" {
		return nil, protocol.Errorf(protocol.CodeNotFound, "no transcript for %s", m.GetSession().GetSessionId())
	}
	tr := ad.OpenTranscript(ident.Transcript, m.GetHistory(), m.GetAfterCursor())
	input := a.env.sessionInput(m.GetSession().GetSessionId())
	limit := int(m.GetLimit())
	if limit <= 0 || limit > 2000 {
		limit = 500
	}
	page := &pb.SourceItemsPage{}
	for len(page.Items) < limit {
		b, err := tr.Read(256 << 10)
		if err != nil {
			return nil, err
		}
		a.env.files.Keep(b.Blobs)
		input.annotate(ident.Transcript, b.Items)
		a.env.files.Annotate(b.Items)
		page.Items = append(page.Items, truncate(b.Items)...)
		page.Cursor = b.Cursor
		if len(b.Items) == 0 {
			break
		}
	}
	page.History = tr.History()
	page.More = len(page.Items) >= limit
	return page, nil
}

// SourceItemFull returns one item with its full text.
func (a *Actions) SourceItemFull(m *pb.SourceItemFull) (*pb.Item, error) {
	_, ad, ident, _ := a.env.lookup(m.GetSession().GetSessionId())
	if ad == nil || ident == nil || ident.Transcript == "" {
		return nil, protocol.Errorf(protocol.CodeNotFound, "no transcript for %s", m.GetSession().GetSessionId())
	}
	it, err := ad.ReadItem(ident.Transcript, m.GetSource())
	if err != nil {
		return nil, protocol.Errorf(protocol.CodeNotFound, "%v", err)
	}
	a.env.sessionInput(m.GetSession().GetSessionId()).annotate(ident.Transcript, []*pb.Item{it})
	if len(it.Text) > 1<<20 {
		it.FullSize, it.Text = uint64(len(it.Text)), cutUTF8(it.Text, 1<<20)
	}
	return it, nil
}

// FetchFile fetches a file an answer names, for a phone to look at
// (docs/features.md §4.4): only a path the conversation wrote, only
// images, videos and PDFs.
// ListCommands lists the slash commands to offer for a session
// (docs/features.md §3.7).
func (a *Actions) ListCommands(m *pb.ListCommands) (*pb.CommandList, error) {
	_, ad, ident, _ := a.env.lookup(m.GetSession().GetSessionId())
	if ad == nil || ident == nil {
		return nil, protocol.Errorf(protocol.CodeNotFound, "no such session")
	}
	c, ok := ad.(agent.Commands)
	if !ok {
		return &pb.CommandList{}, nil
	}
	return &pb.CommandList{Commands: c.Commands(ident.Cwd)}, nil
}

func (a *Actions) FetchFile(m *pb.FetchFile) (*pb.Attachment, error) {
	_, ad, ident, _ := a.env.lookup(m.GetSession().GetSessionId())
	if ad == nil || ident == nil || ident.Transcript == "" || a.env.files == nil {
		return nil, protocol.Errorf(protocol.CodeNotFound, "no such session")
	}
	p := strings.TrimSpace(m.GetPath())
	if p == "" {
		return nil, protocol.Errorf(protocol.CodeInvalid, "no path")
	}
	full := p
	switch {
	case strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`):
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		full = filepath.Join(home, p[2:])
	case !filepath.IsAbs(p):
		full = filepath.Join(ident.Cwd, p)
	}
	if !fetchable(typeOf(full)) {
		return nil, protocol.Errorf(protocol.CodeForbidden, "only images, videos and PDFs")
	}
	// Transcripts are JSON: a Windows path has its backslashes doubled.
	named, err := fileContains(ident.Transcript, p)
	if err == nil && !named && strings.Contains(p, `\`) {
		named, err = fileContains(ident.Transcript, strings.ReplaceAll(p, `\`, `\\`))
	}
	if err != nil || !named {
		return nil, protocol.Errorf(protocol.CodeForbidden, "only files the conversation names")
	}
	att, err := ShareFile(a.env.files.home, full)
	if errors.Is(err, os.ErrNotExist) {
		return nil, protocol.Errorf(protocol.CodeNotFound, "%s is not there", p)
	}
	if err != nil {
		return nil, protocol.Errorf(protocol.CodeInvalid, "%v", err)
	}
	return att, nil
}

// launchOption tells a model, effort or permission mode fit for a launch
// argument: short, one word.
func launchOption(s string) bool {
	return len(s) <= 120 && !strings.ContainsFunc(s, func(r rune) bool { return r <= ' ' || r == 0x7f })
}

// shellJoin quotes argv for a POSIX shell.
// shellJoin quotes a command for the pane's shell: POSIX quoting, or on
// Windows double quotes, which cmd and PowerShell both take.
func shellJoin(argv []string) string {
	out := make([]string, len(argv))
	for i, s := range argv {
		out[i] = shellQuoteFor(runtime.GOOS, s)
	}
	return strings.Join(out, " ")
}

func shellQuote(s string) string { return shellQuoteFor(runtime.GOOS, s) }

func shellQuoteFor(goos, s string) string {
	safe := "-_./=:,@%+"
	if goos == "windows" {
		safe = `-_./=:,@+\`
	}
	if s != "" && strings.IndexFunc(s, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune(safe, r))
	}) < 0 {
		return s
	}
	if goos == "windows" {
		return `"` + strings.ReplaceAll(s, `"`, `\"`) + `"`
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// hookCommand is how an agent runs this binary from its hooks. On Windows
// that is the console copy (the daemon may run as bonfirew.exe), with
// forward slashes, which Git Bash, cmd and PowerShell all take.
func hookCommand(goos, exe string) string {
	if goos != "windows" {
		return shellQuoteFor(goos, exe)
	}
	p := strings.ReplaceAll(exe, `\`, "/")
	if dir, base := path.Split(p); strings.EqualFold(base, "bonfirew.exe") {
		p = dir + "bonfire.exe"
	}
	if strings.ContainsAny(p, " &()[]{}^=;!'+,`~$%") {
		return `"` + p + `"`
	}
	return p
}

func randomHex(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func newUUID() string {
	b := make([]byte, 16)
	rand.Read(b)
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}
