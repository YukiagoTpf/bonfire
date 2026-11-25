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

// Rewind forks the conversation right before the target turn's anchor and
// continues in the new session. Pi cannot restore files.
//
// The target is named by its native anchor only (contract v4). Pi can only fork
// before a user message, so a turn an extension opened without one (anchored at
// its custom message) cannot be rewound to: ErrNotFound, nothing guessed.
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
	anchor := anchorOf(req.Target)
	if anchor == "" {
		return nil, fmt.Errorf("pi: rewind target needs a native anchor: %w", runtime.ErrNotFound)
	}
	branch, err := r.branch()
	if err != nil {
		return nil, err
	}
	i := entryIndex(branch, anchor)
	if i < 0 {
		return nil, fmt.Errorf("pi: entry %q is not on the active branch: %w", anchor, runtime.ErrNotFound)
	}
	if !isUserEntry(branch[i]) {
		return nil, fmt.Errorf("pi: entry %q is not a user message, Pi cannot rewind before it: %w", anchor, runtime.ErrNotFound)
	}
	// Rewind(to) cuts before turn to, and the conversation continues in the new
	// session: Pi's own fork switches this process, which is what runtimeenv adopts
	// via ContinuedFrom. Pi keeps the entry ids, so the new leaf is the anchor's
	// parent, and the next turn's anchor lookup starts there.
	ref, err := r.forkInProcess(ctx, anchor, branch[i].ParentID)
	if err != nil {
		return nil, err
	}
	return &runtime.RewindResult{NewRef: &ref}, nil
}

// anchorOf returns the native anchor a TurnRef names: its Anchor, or the entry id
// inside a history turn id ("h:<entryId>", see ReadHistory). Live turn ids are
// random and name no entry.
func anchorOf(ref runtime.TurnRef) string {
	if ref.Anchor != "" {
		return ref.Anchor
	}
	if id, ok := strings.CutPrefix(ref.TurnID, historyTurnPrefix); ok {
		return id
	}
	return ""
}

// entryIndex returns the position of entry id on the branch, or -1.
func entryIndex(branch []sessionEntry, id string) int {
	for i, e := range branch {
		if e.ID == id {
			return i
		}
	}
	return -1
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
// Fork(at) contains turn at and everything before it: the target is named by its
// native anchor, and the copy stops right after the turn's last entry, which the
// runner recorded when the turn ended (the last maxTurnEnds turns). For an older
// turn, or one from before this process, the copy stops at the next turn boundary
// after it, read off the file with turnStarts (a user message after a finished
// assistant answer or a user-run bash; a user message after a tool result is a
// steer). Pi stores no turn boundaries, so there a steer Pi injected right after a
// final answer reads as a new turn, and a turn an extension opened right after
// another one, with no user message of its own, has no boundary at all: Fork of
// the earlier turn includes it. A running turn cannot be copied (it would be half
// a turn): an anchor inside it is ErrTurnBusy, and every copy stops before it.
func (r *Runner) Fork(ctx context.Context, at runtime.TurnRef) (runtime.SessionRef, error) {
	latest := at.IsEmpty()
	if latest && !r.Caps().Fork {
		return runtime.SessionRef{}, fmt.Errorf("pi: fork: %w", runtime.ErrUnsupported)
	}
	if !latest && !r.Caps().ForkFromTurn {
		return runtime.SessionRef{}, fmt.Errorf("pi: fork from turn: %w", runtime.ErrUnsupported)
	}
	anchor := anchorOf(at)
	if !latest && anchor == "" {
		return runtime.SessionRef{}, fmt.Errorf("pi: fork target needs a native anchor: %w", runtime.ErrNotFound)
	}
	branch, err := r.branch()
	if err != nil {
		return runtime.SessionRef{}, err
	}

	// Where the running turn begins on the branch: right after the cursor, the
	// last entry known to precede it.
	r.mu.Lock()
	running := r.turn != nil || r.runActive || r.settling != nil || r.awaitingStartLocked()
	cursor, cursorOK := r.cursor, r.cursorOK
	r.mu.Unlock()
	runningFrom := -1
	if running {
		switch {
		case !cursorOK:
			return runtime.SessionRef{}, fmt.Errorf("pi: cannot tell where the running turn begins: %w", runtime.ErrTurnBusy)
		case cursor == "":
			runningFrom = 0
		default:
			i := entryIndex(branch, cursor)
			if i < 0 {
				return runtime.SessionRef{}, fmt.Errorf("pi: cannot tell where the running turn begins: %w", runtime.ErrTurnBusy)
			}
			runningFrom = i + 1
		}
	}

	cutEntry := "" // the first entry the copy leaves out; "" copies the whole branch
	if latest {
		if running && runningFrom < len(branch) {
			if runningFrom == 0 {
				return runtime.SessionRef{}, fmt.Errorf("pi: the only turn is still running: %w", runtime.ErrTurnBusy)
			}
			cutEntry = branch[runningFrom].ID
		}
	} else {
		i := entryIndex(branch, anchor)
		if i < 0 {
			return runtime.SessionRef{}, fmt.Errorf("pi: entry %q is not on the active branch: %w", anchor, runtime.ErrNotFound)
		}
		if running && i >= runningFrom {
			return runtime.SessionRef{}, fmt.Errorf("pi: entry %q belongs to the running turn: %w", anchor, runtime.ErrTurnBusy)
		}
		cut := len(branch)
		if last, ok := r.turnEndOf(anchor); ok && entryIndex(branch, last) >= i {
			// The turn's end is known from its TurnEnded: a steer Pi injected right
			// after a finished answer looks like a turn boundary in the file.
			cut = entryIndex(branch, last) + 1
		} else if next := nextTurnStart(branch, i); next != "" {
			cut = entryIndex(branch, next)
		}
		if running && runningFrom < cut {
			// Never into the running turn, wherever the file suggests its turn ends
			// (a run an extension started has no boundary of its own).
			cut = runningFrom
		}
		if cut < len(branch) {
			cutEntry = branch[cut].ID
		}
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

// nextTurnStart returns the id of the first turn boundary after branch[i], or ""
// when the turn at i runs to the end of the branch.
func nextTurnStart(branch []sessionEntry, i int) string {
	pos := make(map[string]int, len(branch))
	for j, e := range branch {
		pos[e.ID] = j
	}
	for _, s := range turnStarts(branch) {
		if pos[s.EntryID] > i {
			return s.EntryID
		}
	}
	return ""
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

// forkInProcess forks the running Pi onto a new session, used by Rewind where the
// conversation continues in the new one. leaf is the entry the new session ends
// at, where the next anchor lookup starts.
func (r *Runner) forkInProcess(ctx context.Context, entryID, leaf string) (runtime.SessionRef, error) {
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
	r.cursor, r.cursorOK = leaf, true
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
	if r.settling != nil {
		return false, "a turn is still settling"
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
