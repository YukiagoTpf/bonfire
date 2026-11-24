package pi

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

func jsonMarshal(v any) ([]byte, error) { return json.Marshal(v) }

// encodeBase64 renders attachment bytes for Pi's inline image blocks.
func encodeBase64(data []byte) string { return base64.StdEncoding.EncodeToString(data) }

// timeAfter is a small seam so tests can reason about Close timeouts.
func timeAfter(d time.Duration) <-chan time.Time { return time.After(d) }

// imagesFor reads image attachments and renders Pi's inline image blocks.
func (r *Runner) imagesFor(items []runtime.Attachment) ([]map[string]any, error) {
	var out []map[string]any
	for _, att := range items {
		mime := att.Mime
		if !strings.HasPrefix(mime, "image/") {
			continue
		}
		r.mu.Lock()
		model := r.model
		r.mu.Unlock()
		if model != nil && !model.supportsImage() {
			return nil, fmt.Errorf("pi: model %s does not accept images: %w", model.qualID(), runtime.ErrInvalidAttachment)
		}
		m, data, err := r.host.ReadBlob(r.Ref().SessionID(), att.BlobID)
		if err != nil {
			return nil, fmt.Errorf("pi: read attachment %s: %w", att.Name, err)
		}
		if m != "" {
			mime = m
		}
		out = append(out, map[string]any{
			"type":     "image",
			"data":     encodeBase64(data),
			"mimeType": mime,
		})
	}
	return out, nil
}

// Reconfigure switches model and thinking level. Pi applies both from the next
// turn; there is no permission mode to switch.
func (r *Runner) Reconfigure(ctx context.Context, opts runtime.SessionOptions) (*runtime.ReconfigureResult, error) {
	if opts.PermissionMode != "" || opts.SandboxMode != "" || opts.ServiceTier != "" || opts.CollaborationMode != "" {
		return nil, fmt.Errorf("pi: permission/sandbox/tier/collaboration options: %w", runtime.ErrUnsupported)
	}
	res := &runtime.ReconfigureResult{EffectiveNextTurn: true}
	if opts.Model != "" {
		provider, id := splitModelID(opts.Model)
		if provider == "" {
			// Accept the bare model id when it is unambiguous.
			models, err := r.Models(ctx)
			if err != nil {
				return nil, err
			}
			for _, m := range models {
				if m.ID == opts.Model || strings.HasSuffix(m.ID, "/"+opts.Model) {
					provider, id = splitModelID(m.ID)
					break
				}
			}
			if provider == "" {
				return nil, fmt.Errorf("pi: model %q: %w", opts.Model, runtime.ErrInvalidOption)
			}
		}
		data, err := r.call(ctx, cmdSetModel, map[string]any{"provider": provider, "modelId": id}, callTimeout)
		if err != nil {
			return nil, err
		}
		var m modelInfo
		if err := json.Unmarshal(data, &m); err == nil && m.ID != "" {
			r.mu.Lock()
			r.model = &m
			if m.ContextWindow > 0 {
				r.contextWindow = m.ContextWindow
			}
			r.mu.Unlock()
			r.emitMetaPatch(func(ev *runtime.SessionMetaEvent) {
				ev.Model = m.qualID()
				ev.Efforts = m.efforts()
				ev.ContextWindow = m.ContextWindow
			})
		}
		res.Applied.Model = opts.Model
	}
	if opts.Effort != "" {
		if err := r.validateEffort(ctx, opts.Effort); err != nil {
			return nil, err
		}
		if _, err := r.call(ctx, cmdSetThinkingLevel, map[string]any{"level": opts.Effort}, callTimeout); err != nil {
			return nil, err
		}
		r.mu.Lock()
		r.effort = opts.Effort
		r.mu.Unlock()
		res.Applied.Effort = opts.Effort
	}
	r.checkpoint()
	return res, nil
}

// validateEffort rejects levels the current model does not expose. Pi itself
// accepts any string and silently falls back to "off".
func (r *Runner) validateEffort(ctx context.Context, level string) error {
	data, err := r.call(ctx, cmdGetThinkingLevels, nil, callTimeout)
	if err != nil {
		return err
	}
	var out struct {
		Levels []string `json:"levels"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return fmt.Errorf("pi: decode thinking levels: %w", err)
	}
	for _, l := range out.Levels {
		if l == level {
			return nil
		}
	}
	return fmt.Errorf("pi: effort %q is not offered by this model (available: %s): %w",
		level, strings.Join(out.Levels, ", "), runtime.ErrInvalidOption)
}

// Models lists the models of the live session.
func (r *Runner) Models(ctx context.Context) ([]runtime.Model, error) {
	data, err := r.call(ctx, cmdGetModels, nil, callTimeout)
	if err != nil {
		return nil, err
	}
	var out struct {
		Models []modelInfo `json:"models"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("pi: decode models: %w", err)
	}
	r.mu.Lock()
	current := ""
	if r.model != nil {
		current = r.model.qualID()
	}
	r.mu.Unlock()
	models := make([]runtime.Model, 0, len(out.Models))
	for i := range out.Models {
		m := &out.Models[i]
		id := m.qualID()
		models = append(models, runtime.Model{
			ID:            id,
			Label:         m.Name,
			Description:   m.Provider,
			Current:       id == current,
			Efforts:       m.efforts(),
			ContextWindow: m.ContextWindow,
			SupportsImage: m.supportsImage(),
		})
	}
	return models, nil
}

// Commands lists the live session's commands (extension commands, prompt
// templates and skills) as advertised by Pi.
func (r *Runner) Commands(ctx context.Context) ([]runtime.Command, error) {
	data, err := r.call(ctx, cmdGetCommands, nil, callTimeout)
	if err != nil {
		return nil, err
	}
	var out struct {
		Commands []struct {
			Name        string `json:"name"`
			Description string `json:"description"`
			Source      string `json:"source"`
		} `json:"commands"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("pi: decode commands: %w", err)
	}
	commands := make([]runtime.Command, 0, len(out.Commands))
	for _, c := range out.Commands {
		kind := "custom"
		switch c.Source {
		case "skill":
			kind = "skill"
			c.Name = strings.TrimPrefix(c.Name, "skill:")
		case "extension":
			kind = "custom"
		}
		commands = append(commands, runtime.Command{Name: c.Name, Description: c.Description, Kind: kind})
	}
	return commands, nil
}

// ---------------------------------------------------------------- context

// Compact asks Pi to summarize the conversation.
func (r *Runner) Compact(ctx context.Context, instructions string) error {
	if !r.Caps().Compact {
		return fmt.Errorf("pi: compact: %w", runtime.ErrUnsupported)
	}
	args := map[string]any{}
	if instructions != "" {
		args["customInstructions"] = instructions
	}
	_, err := r.call(ctx, cmdCompact, args, 5*callTimeout)
	return err
}

// Rewind forks the conversation right before the target turn's prompt and
// continues in the new session. Pi cannot restore files.
func (r *Runner) Rewind(ctx context.Context, req runtime.RewindReq) (*runtime.RewindResult, error) {
	if req.RestoreCode {
		return nil, fmt.Errorf("pi: file rewind: %w", runtime.ErrUnsupported)
	}
	if !r.Caps().RewindConversation {
		return nil, fmt.Errorf("pi: conversation rewind: %w", runtime.ErrUnsupported)
	}
	if req.DryRun {
		return nil, fmt.Errorf("pi: rewind preview: %w", runtime.ErrUnsupported)
	}
	branch, err := r.branch()
	if err != nil {
		return nil, err
	}
	view := newBranchView(branch)
	span, err := r.locateTurn(req.Target, view)
	if err != nil {
		return nil, err
	}
	if span.prompt < 0 {
		// A turn an extension started has no user message of its own; Pi can only
		// fork before a user message, and none lies strictly before this turn.
		return nil, fmt.Errorf("pi: turn has no prompt of its own to rewind before: %w", runtime.ErrNotFound)
	}
	prevHash := ""
	if span.prompt > 0 {
		prevHash = view.hashes[span.prompt-1]
	}
	// Rewind(to) cuts before turn to, and the conversation continues in the new
	// session: Pi's own fork switches this process, which is what runtimeenv adopts
	// via ContinuedFrom.
	ref, err := r.forkInProcess(ctx, view.users[span.prompt].ID, rebase{
		users: span.prompt, msgs: view.userMsg[span.prompt], prevHash: prevHash,
	})
	if err != nil {
		return nil, err
	}
	return &runtime.RewindResult{NewRef: &ref}, nil
}

// Fork copies the session up to and including the given turn, without touching the
// running process: runtimeenv opens the copy on its own. Fork(zero TurnRef) copies
// the whole session.
//
// Trade-off: because the copy is written here instead of running Pi, extensions do
// not get `session_before_fork` for a Fork (they cannot veto it, and get no
// notification). Running a second Pi was rejected: it can append to the parent
// session file (thinking-level changes, extension hooks, a trailing newline fix)
// and move the parent's leaf. Rewind still goes through Pi, so extensions do see
// `session_before_fork` there.
//
// Known edge case: if an extension called `navigateTree` without generating a
// summary, Pi's in-memory leaf can differ from the file's. Fork(latest) copies the
// file's active branch, which may then be a branch Pi had already left.
//
// Shared semantics: Fork(at) contains turn at and everything before it: the copy
// stops where the next turn's first message is. When at is the last turn the whole
// branch is the answer. A running turn cannot be copied (it would be half a turn):
// Fork(at=running) is ErrTurnBusy and Fork(latest) cuts before the running turn.
func (r *Runner) Fork(ctx context.Context, at runtime.TurnRef) (runtime.SessionRef, error) {
	latest := at == (runtime.TurnRef{})
	if latest && !r.Caps().Fork {
		return runtime.SessionRef{}, fmt.Errorf("pi: fork: %w", runtime.ErrUnsupported)
	}
	if !latest && !r.Caps().ForkFromTurn {
		return runtime.SessionRef{}, fmt.Errorf("pi: fork from turn: %w", runtime.ErrUnsupported)
	}
	branch, err := r.branch()
	if err != nil {
		return runtime.SessionRef{}, err
	}
	view := newBranchView(branch)

	r.mu.Lock()
	running := ""
	if r.turn != nil {
		running = r.turn.ID
	}
	r.mu.Unlock()

	cutEntry := "" // the first entry the copy leaves out; "" copies the whole branch
	switch {
	case latest && running != "":
		// Copy everything the branch holds before the running turn: cutting at the
		// next turn start would include the half turn being written.
		if idx, ok := r.turnPromptIndex(running); ok && idx < len(view.users) {
			cutEntry = view.users[idx].ID
		}
		// Otherwise the prompt is not in the file yet: nothing of this turn exists.
	case latest:
	default:
		if running != "" && at.TurnID == running {
			return runtime.SessionRef{}, fmt.Errorf("pi: turn %q is still running: %w", at.TurnID, runtime.ErrTurnBusy)
		}
		span, err := r.locateTurn(at, view)
		if err != nil {
			return runtime.SessionRef{}, err
		}
		cutEntry = view.cutEntry(span)
	}
	file := r.historyFile()
	if file == "" {
		return runtime.SessionRef{}, fmt.Errorf("pi: session has no file to fork: %w", runtime.ErrUnsupported)
	}
	_, newID, err := writeForkFile(file, cutEntry, cutEntry == "")
	if err != nil {
		return runtime.SessionRef{}, err
	}
	r.checkpoint()
	return runtime.SessionRef{Agent: runtime.KindPi, NativeID: newID}, nil
}

// branchView is the active branch indexed the ways turn records refer to it.
type branchView struct {
	starts []turnStart
	users  []sessionEntry
	hashes []string // fingerprint of each user message's text
	// msgs are the message entries ("message" and "custom_message"): the entries Pi
	// reports with message events, which is what turnRecord.*Msg count.
	msgs []sessionEntry
	// userMsg[i] is the index in msgs of users[i]; usersUpTo[k] is how many user
	// messages msgs[:k] holds.
	userMsg   []int
	usersUpTo []int
}

func newBranchView(branch []sessionEntry) *branchView {
	v := &branchView{starts: turnStarts(branch), usersUpTo: []int{0}}
	for _, e := range branch {
		if e.Type != "message" && e.Type != "custom_message" {
			continue
		}
		n := v.usersUpTo[len(v.usersUpTo)-1]
		var msg piMessage
		if e.Type == "message" && len(e.Message) > 0 && json.Unmarshal(e.Message, &msg) == nil && msg.Role == "user" {
			hash, _ := echoFingerprint(msg.text())
			v.users = append(v.users, e)
			v.hashes = append(v.hashes, hash)
			v.userMsg = append(v.userMsg, len(v.msgs))
			n++
		}
		v.msgs = append(v.msgs, e)
		v.usersUpTo = append(v.usersUpTo, n)
	}
	return v
}

// messageEntriesOf returns the message entries of a branch (see branchView.msgs).
func messageEntriesOf(branch []sessionEntry) []sessionEntry {
	var out []sessionEntry
	for _, e := range branch {
		if e.Type == "message" || e.Type == "custom_message" {
			out = append(out, e)
		}
	}
	return out
}

// turnSpan is a turn located on the active branch, as indexes among the branch's
// user messages: prompt is the turn's own prompt (-1 for a turn an extension
// started without one), end is the first user message after the turn (len(users)
// when the turn runs to the end of the branch). cutMsg, when not -1, is the exact
// end as an index among the message entries: a turn an extension started may
// follow with no user message in between.
type turnSpan struct {
	prompt int
	end    int
	cutMsg int
}

// cutEntry returns the first entry a copy of everything through span leaves out,
// or "" when the turn runs to the end of the branch.
func (v *branchView) cutEntry(span turnSpan) string {
	if span.cutMsg >= 0 {
		if span.cutMsg < len(v.msgs) {
			return v.msgs[span.cutMsg].ID
		}
		return ""
	}
	if span.end < len(v.users) {
		return v.users[span.end].ID
	}
	return ""
}

// locateTurn maps a TurnRef onto the active branch.
//
// Pi never exposes entry ids during a turn, so the mapping goes through the turn
// records this runner (or, via the sidecar, an earlier holder) kept: a record is
// only used when the branch still holds the prompt it fingerprinted. Then comes
// an explicit Anchor, and as a last resort the prompt text as Pi stored it
// (expanded, so a template invocation matches an imported session), counted the
// way turnStarts reads turns. Nothing is clamped: an unknown turn is ErrNotFound,
// never "the latest turn".
//
// The end of the turn comes from a record that verified at the turn's prompt
// (it knows a steer Pi injected after the final answer belongs to the turn, and
// where a turn an extension started begins), and otherwise from the file: the next
// turn start.
func (r *Runner) locateTurn(at runtime.TurnRef, v *branchView) (turnSpan, error) {
	spanFrom := func(prompt int) turnSpan {
		if rec, ok := r.verifiedRecordAt(prompt, v); ok {
			if span, ok := recordSpan(rec, v); ok && span.end >= 0 {
				return span
			}
		}
		for _, s := range v.starts {
			if s.UserIndex > prompt {
				return turnSpan{prompt: prompt, end: s.UserIndex, cutMsg: -1}
			}
		}
		return turnSpan{prompt: prompt, end: len(v.users), cutMsg: -1}
	}

	if at.Anchor != "" {
		for i, u := range v.users {
			if u.ID == at.Anchor {
				return spanFrom(i), nil
			}
		}
		return turnSpan{}, fmt.Errorf("pi: entry %q is not on the active branch: %w", at.Anchor, runtime.ErrNotFound)
	}
	if at.TurnID != "" {
		r.mu.Lock()
		var rec turnRecord
		found := false
		for _, candidate := range r.turns {
			if candidate.ID == at.TurnID {
				rec, found = candidate, true
				break
			}
		}
		r.mu.Unlock()
		if found {
			if span, ok := recordSpan(rec, v); ok {
				if span.end < 0 {
					span = spanFrom(span.prompt)
				}
				return span, nil
			}
		}
		// An unknown or stale TurnID is fine when the caller also names the turn:
		// runtimeenv always sends the prompt it recorded, which is the *original*
		// text - a template invocation only matches an imported session (there the
		// file holds the expanded text). Without a prompt, refuse.
		if strings.TrimSpace(at.Prompt) == "" {
			return turnSpan{}, fmt.Errorf("pi: turn %q is not resolvable on this branch: %w", at.TurnID, runtime.ErrNotFound)
		}
	}
	if want := strings.TrimSpace(at.Prompt); want != "" {
		// Only prompts that open a turn are candidates: a steer with the same text is
		// not a turn runtimeenv could be counting. Skip counts matching turns after
		// the target.
		var matches []int
		for _, s := range v.starts {
			if strings.TrimSpace(s.Text) == want {
				matches = append(matches, s.UserIndex)
			}
		}
		if len(matches) == 0 {
			return turnSpan{}, fmt.Errorf("pi: no turn matching that prompt: %w", runtime.ErrNotFound)
		}
		idx := len(matches) - 1 - int(at.Skip)
		if idx < 0 {
			return turnSpan{}, fmt.Errorf("pi: skip %d is past the oldest matching turn: %w", at.Skip, runtime.ErrNotFound)
		}
		return spanFrom(matches[idx]), nil
	}
	return turnSpan{}, fmt.Errorf("pi: fork target needs a turn id, an anchor or a prompt: %w", runtime.ErrNotFound)
}

// recordSpan checks a turn record against the branch and returns the turn's span.
// A record whose prompt is no longer where it was (the session was branched
// elsewhere, or edited) does not count. Its message positions are only used when
// they line up with the branch's user messages; otherwise the cut falls back to a
// user message. end is -1 for a turn whose end was never recorded.
func recordSpan(rec turnRecord, v *branchView) (turnSpan, bool) {
	n := len(v.users)
	lines := func(at, users int) bool {
		return at >= 0 && at < len(v.usersUpTo) && v.usersUpTo[at] == users
	}
	span := turnSpan{cutMsg: -1}
	if rec.NoPrompt {
		// No prompt to check: the user message before the turn must still be the
		// one that was there, and the turn must fit on the branch.
		if rec.PromptUserIndex < 0 || rec.PromptUserIndex > n || rec.EndUserIndex < rec.PromptUserIndex || rec.EndUserIndex > n {
			return turnSpan{}, false
		}
		prev := ""
		if rec.PromptUserIndex > 0 {
			prev = v.hashes[rec.PromptUserIndex-1]
		}
		if prev != rec.PrevHash {
			return turnSpan{}, false
		}
		span.prompt, span.end = -1, rec.EndUserIndex
		if rec.HasMsg && rec.StartMsg <= rec.EndMsg && lines(rec.StartMsg, rec.PromptUserIndex) && lines(rec.EndMsg, rec.EndUserIndex) {
			span.cutMsg = rec.EndMsg
		}
		return span, true
	}
	i := rec.PromptUserIndex
	if i < 0 || i >= n || rec.EchoHash == "" || v.hashes[i] != rec.EchoHash {
		return turnSpan{}, false
	}
	span.prompt = i
	if rec.EndUserIndex <= i {
		// The turn never settled in a process that recorded it: its prompt is known,
		// its end is not.
		span.end = -1
		return span, true
	}
	span.end = min(rec.EndUserIndex, n)
	if rec.HasMsg && v.userMsg[i] == rec.PromptMsg && rec.EndMsg > rec.PromptMsg && lines(rec.EndMsg, rec.EndUserIndex) {
		span.cutMsg = rec.EndMsg
	}
	return span, true
}

// verifiedRecordAt returns the record of the turn whose prompt is the user message
// at index i, if the branch still holds that prompt and the record knows where the
// turn ended. A turn an extension started shares its index with the next prompt
// and is never returned.
func (r *Runner) verifiedRecordAt(i int, v *branchView) (turnRecord, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var best turnRecord
	found := false
	for _, rec := range r.turns {
		if rec.NoPrompt || rec.PromptUserIndex != i || i >= len(v.hashes) {
			continue
		}
		if rec.EchoHash == "" || rec.EchoHash != v.hashes[i] || rec.EndUserIndex <= i {
			continue
		}
		best, found = rec, true
	}
	return best, found
}

// turnPromptIndex returns the recorded prompt index of a turn.
func (r *Runner) turnPromptIndex(id string) (int, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, rec := range r.turns {
		if rec.ID == id {
			return rec.PromptUserIndex, true
		}
	}
	return 0, false
}

// branch returns the active branch of the session file.
func (r *Runner) branch() ([]sessionEntry, error) {
	file := r.historyFile()
	if file == "" {
		return nil, fmt.Errorf("pi: session has no file yet: %w", runtime.ErrUnsupported)
	}
	entries, err := readSessionEntries(file)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("pi: session file is not written yet: %w", runtime.ErrNotFound)
		}
		return nil, fmt.Errorf("pi: read session: %w", err)
	}
	return activeBranch(entries), nil
}

// userMessagesOf returns the user message entries of a branch in order.
func userMessagesOf(branch []sessionEntry) []sessionEntry {
	var out []sessionEntry
	for _, e := range branch {
		if e.Type != "message" {
			continue
		}
		var msg piMessage
		if len(e.Message) == 0 || json.Unmarshal(e.Message, &msg) != nil {
			continue
		}
		if msg.Role == "user" {
			out = append(out, e)
		}
	}
	return out
}

// rebase is where a Rewind cuts the branch: how many user messages and message
// entries stay, and the fingerprint of the last user message that stays.
type rebase struct {
	users    int
	msgs     int
	prevHash string
}

// forkInProcess forks the running Pi onto a new session, used by Rewind where the
// conversation continues in the new one. The runner re-bases its counters on the
// cut so later turns resolve against the new branch instead of the old one.
func (r *Runner) forkInProcess(ctx context.Context, entryID string, cut rebase) (runtime.SessionRef, error) {
	data, err := r.call(ctx, cmdFork, map[string]any{"entryId": entryID}, callTimeout)
	if err != nil {
		return runtime.SessionRef{}, err
	}
	var forkResp struct {
		Cancelled bool `json:"cancelled"`
	}
	if err := json.Unmarshal(data, &forkResp); err == nil && forkResp.Cancelled {
		return runtime.SessionRef{}, fmt.Errorf("pi: fork was cancelled by an extension: %w", runtime.ErrUnsupported)
	}
	rawState, err := r.call(ctx, cmdGetState, nil, callTimeout)
	if err != nil {
		return runtime.SessionRef{}, err
	}
	var st stateData
	if err := json.Unmarshal(rawState, &st); err != nil {
		return runtime.SessionRef{}, fmt.Errorf("pi: decode get_state: %w", err)
	}

	r.frameMu.Lock()
	prev := r.Ref().SessionID()
	r.applyState(st)
	r.mu.Lock()
	// The rewritten branch is shorter: the loop's prompt counter has to agree with
	// the file again, and turn records past the cut no longer exist.
	r.userItemSeq = cut.users
	r.msgSeq = cut.msgs
	r.lastUserHash = cut.prevHash
	kept := r.turns[:0]
	for _, rec := range r.turns {
		// A turn an extension started right before the cut has no prompt of its
		// own; it survives when it ended before the cut.
		if rec.PromptUserIndex < cut.users || (rec.NoPrompt && rec.PromptUserIndex == cut.users && rec.EndUserIndex <= cut.users) {
			kept = append(kept, rec)
		}
	}
	r.turns = kept
	// A fresh fork file only appears on the next append; until then a restart
	// could not resume it, so idle release stays closed.
	r.forkFileLate = true
	ref := r.ref
	historyID := r.historyID
	r.mu.Unlock()
	r.emit(func(m runtime.EventMeta) runtime.Event {
		return runtime.SessionBoundEvent{EventMeta: m, Ref: ref, ContinuedFrom: prev, HistoryID: historyID}
	})
	// frameMu is already held here, so emit the checkpoint directly.
	r.emitCheckpoint()
	r.frameMu.Unlock()
	r.persistTurns()
	return ref, nil
}

func (r *Runner) BackgroundTasks(ctx context.Context) ([]runtime.BackgroundTask, error) {
	return nil, nil
}

// StopTask is unsupported: Pi has no background tasks to stop.
func (r *Runner) StopTask(ctx context.Context, req runtime.StopTaskReq) error {
	return fmt.Errorf("pi: stop task: %w", runtime.ErrUnsupported)
}

// SideQuestion is unsupported: Pi has no /btw equivalent.
func (r *Runner) SideQuestion(ctx context.Context, req runtime.SideQuestionReq) (*runtime.SideQuestionResult, error) {
	return nil, fmt.Errorf("pi: side question: %w", runtime.ErrUnsupported)
}

// CanIdleRelease reports whether the process can be stopped without losing work.
func (r *Runner) CanIdleRelease() (bool, string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return false, "session already closed"
	}
	if r.turn != nil || r.awaitingStartLocked() || r.runActive {
		return false, "a turn is running"
	}
	if len(r.interactions) > 0 {
		return false, "an extension dialog is waiting for an answer"
	}
	if len(r.queue) > 0 || len(r.pending) > 0 || len(r.limbo) > 0 || len(r.clearCmds) > 0 {
		return false, "messages are still queued"
	}
	if r.forkFileLate {
		// The forked session file only exists after the next append; releasing
		// now would resume into an empty session.
		return false, "the forked session file has not been written yet"
	}
	return true, ""
}

// Close ends the session. Unless forced, a running turn is aborted first:
// closing stdin mid-turn would discard it without a settlement.
func (r *Runner) Close(ctx context.Context, force bool) error {
	if force {
		r.mu.Lock()
		r.exitForced = true
		r.mu.Unlock()
		r.closeInteractions(runtime.IxSessionGone)
		if err := r.tr.Terminate(ctx, true); err != nil && !r.isClosed() {
			return err
		}
		select {
		case <-r.readDone:
		case <-ctx.Done():
			return ctx.Err()
		}
		return nil
	}

	if r.busy() {
		// `abort` answers only once Pi is idle again, so the reply itself is the
		// "turn settled" signal we need before closing stdin.
		abortCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), closeTimeout)
		_, _ = r.call(abortCtx, cmdAbort, nil, closeTimeout)
		cancel()
	}
	if err := r.tr.CloseStdin(); err != nil {
		return err
	}
	// Pi exits within milliseconds of stdin EOF. Give it a short grace period,
	// then let the holder stop it: Close must not block the daemon.
	select {
	case <-r.readDone:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-timeAfter(closeGrace):
	}
	if err := r.tr.Terminate(ctx, false); err != nil && !r.isClosed() {
		return err
	}
	select {
	case <-r.readDone:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-timeAfter(closeTimeout):
		return nil
	}
}
