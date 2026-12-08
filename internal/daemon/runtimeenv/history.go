package runtimeenv

import (
	"context"
	"errors"
	"maps"
	"slices"
	"time"

	"google.golang.org/protobuf/proto"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// The agent's own transcript (Adapter.ReadHistory, contract v4):
//
//   - Importing an existing native session reports its history and records
//     its turns, so imported turns can be rewound and forked: historical
//     TurnIDs are "h:<anchor>" and carry the anchor.
//   - While the daemon does not run the agent (the session sleeps), someone
//     may continue it in a terminal. Waking the session first catches up
//     from where the transcript was read when the daemon stopped writing to
//     it (nativeCursor): appended by cursor, or reloaded whole
//     (ItemsReport.Rewritten) when the adapter resets the batch or its
//     transcript has no stable anchors (HistoryBatch.UnstableAnchors).

// Store readers have no launcher parameter. Give them the same store
// environment as the process that writes the conversation.
type launcherStoreHost struct {
	runtime.Host
	env map[string]string
}

func (e *Env) storeHost(l runtime.LauncherConfig) runtime.Host {
	if len(l.Env) == 0 {
		return e.host
	}
	return launcherStoreHost{Host: e.host, env: l.Env}
}

func (h launcherStoreHost) BaseEnv() map[string]string {
	return runtime.SanitizeEnv(h.Host.BaseEnv(), h.env)
}

func (h launcherStoreHost) Exec(ctx context.Context, spec runtime.LaunchSpec) (runtime.ExecStream, error) {
	env := maps.Clone(h.env)
	maps.Copy(env, spec.Env)
	spec.Env = env
	return h.Host.Exec(ctx, spec)
}

// readNativeHistory reads the session's transcript after cursor, bounded
// by importTimeout. It returns nil when the adapter cannot read history.
func (e *Env) readNativeHistory(ctx context.Context, s *rtSession, historyID, cursor string) *runtime.HistoryBatch {
	e.mu.Lock()
	ad := s.adapter
	ref := s.ref
	launcher := s.launcher
	e.mu.Unlock()
	if ad == nil || !ad.Caps().ReadNativeHistory || ref.NativeID == "" || isProvisionalID(ref.NativeID) {
		return nil
	}
	rctx, cancel := context.WithTimeout(ctx, e.importTimeout)
	defer cancel()
	batch, err := ad.ReadHistory(rctx, e.storeHost(launcher), ref, historyID, cursor)
	if err != nil {
		e.log.Warn("cannot read the agent's transcript", "session", s.id, "err", err)
		return nil
	}
	return batch
}

// maxHistoryPages bounds how many pages one read of a transcript follows.
const maxHistoryPages = 10000

// readNativeHistoryAll reads the transcript after cursor to its end, page by
// page: an adapter returns a bounded page (ACP: 200 events) and a cursor to
// continue from. It stops at a page with no events, a cursor that does not
// move, or a page the adapter marks Reset (it would start over: ACP does so
// at the position of a turn still open, which the pages read already
// cover). The result is one batch with every page's events and the last
// cursor; Reset and UnstableAnchors come from the first page. complete is
// false when a later page could not be read (or the page bound was hit):
// the batch then holds only the pages before it.
func (e *Env) readNativeHistoryAll(ctx context.Context, s *rtSession, historyID, cursor string) (batch *runtime.HistoryBatch, complete bool) {
	first := e.readNativeHistory(ctx, s, historyID, cursor)
	if first == nil {
		return nil, false
	}
	out := *first
	out.Events = slices.Clone(first.Events)
	if out.HistoryID != "" {
		historyID = out.HistoryID
	}
	last := first
	complete = true
	for i := 0; ; i++ {
		if len(last.Events) == 0 || out.Cursor == "" {
			break
		}
		if i == maxHistoryPages {
			complete = false
			break
		}
		next := e.readNativeHistory(ctx, s, historyID, out.Cursor)
		if next == nil {
			e.log.Warn("transcript read stopped at a page that could not be read", "session", s.id, "pages", i+1)
			complete = false
			break
		}
		if next.Reset || next.Cursor == out.Cursor {
			break
		}
		out.Events = append(out.Events, next.Events...)
		if next.Cursor != "" {
			out.Cursor = next.Cursor
		}
		out.UnstableAnchors = out.UnstableAnchors || next.UnstableAnchors
		last = next
	}
	return &out, complete
}

// importNativeHistory reports the history of a native session just opened
// for import and records its turns.
func (e *Env) importNativeHistory(ctx context.Context, s *rtSession) {
	batch, complete := e.readNativeHistoryAll(ctx, s, "", "")
	if batch == nil {
		return
	}
	e.ingestHistory(ctx, s, batch, false)
	if !complete {
		e.emitItems(ctx, s, []*pb.Item{queueNoticeItem(msgHistoryImportPartial, true, e.now())}, nil, nil, false, false)
	}
}

const msgHistoryImportPartial = "没能读出全部对话记录，这里只显示了前面一部分；会话可以照常使用"

// catchUpNativeHistory reports what was added to the transcript while the
// session slept. Caller holds sendMu, before the agent is opened again.
func (e *Env) catchUpNativeHistory(ctx context.Context, s *rtSession) {
	e.mu.Lock()
	cursor := s.nativeCursor
	histID := s.nativeHistoryID
	stale := s.nativeCursorStale
	e.mu.Unlock()
	if cursor == "" {
		return
	}
	if stale {
		// The daemon wrote turns after the last read and did not read again
		// (it stopped without releasing the session): what follows the
		// cursor cannot be told apart from what it reported live.
		e.log.Info("transcript position is stale; not catching up", "session", s.id)
		return
	}
	batch, complete := e.readNativeHistoryAll(ctx, s, histID, cursor)
	if batch == nil {
		return
	}
	if !complete && batch.Reset {
		// A whole transcript cut short would replace the conversation with
		// part of it: keep what is shown; the next wake reads again.
		e.log.Warn("transcript catch-up cut short; not reloading", "session", s.id)
		return
	}
	// Appended page by page: what was read goes on, and the cursor is where
	// the next wake goes on from.
	if len(batch.Events) == 0 && !batch.Reset {
		e.setNativeCursor(s, batch)
		return
	}
	switch {
	case batch.Reset:
		// The adapter read the transcript from its start again.
		e.ingestHistory(ctx, s, batch, true)
	case batch.UnstableAnchors:
		// Turns cannot be appended by anchor: reload the whole transcript.
		full, fullComplete := e.readNativeHistoryAll(ctx, s, histID, "")
		if full == nil || !fullComplete {
			e.log.Warn("transcript reload for catch-up could not be read in full; not reloading", "session", s.id)
			return
		}
		e.ingestHistory(ctx, s, full, true)
	default:
		e.ingestHistory(ctx, s, batch, false)
	}
}

// syncNativeCursor reads the transcript to its end once the daemon stops
// writing to it (idle release), so a later wake catches up from there. What
// it reads now the daemon has reported live already.
func (e *Env) syncNativeCursor(ctx context.Context, s *rtSession) {
	e.mu.Lock()
	cursor := s.nativeCursor
	histID := s.nativeHistoryID
	e.mu.Unlock()
	batch, complete := e.readNativeHistoryAll(ctx, s, histID, cursor)
	switch {
	case batch == nil:
	case complete:
		e.setNativeCursor(s, batch)
	default:
		// Not read to the end: the rest was reported live, so catching up
		// from the page reached would report it again.
		e.mu.Lock()
		s.nativeCursorStale = true
		s.urgentPersist = true
		e.mu.Unlock()
	}
}

func (e *Env) setNativeCursor(s *rtSession, batch *runtime.HistoryBatch) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if batch.HistoryID != "" {
		s.nativeHistoryID = batch.HistoryID
	}
	if batch.Cursor != "" {
		s.nativeCursor = batch.Cursor
	}
	s.nativeCursorStale = false
	s.urgentPersist = true
}

// translateHistory gives initial imports and replays the same turn boundaries
// and prompt echo handling.
func (e *Env) translateHistory(kind runtime.Kind, events []runtime.Event) (items []*pb.Item, turns []recordedTurn) {
	now := e.now()
	echo := newEchoGate(kind)
	appendMsg := func(m *runtime.MessageEvent) {
		if m == nil {
			return
		}
		if it := translateCanonicalItem(*m, e.files, now); it != nil {
			items = append(items, it)
		}
	}
	for _, ev := range events {
		if m, ok := ev.(runtime.MessageEvent); ok {
			drop, leftover := echo.message(m)
			appendMsg(leftover)
			if drop {
				continue
			}
		}
		switch ev := ev.(type) {
		case runtime.TurnStartedEvent:
			appendMsg(echo.start(ev))
			items = append(items, translateTurnStarted(ev, e.files, now))
			t := makeRecordedTurn(ev.TurnID, ev.NativeAnchor, ev.Prompt)
			t.ClientMsgID = ev.ClientMsgID
			turns = append(turns, t)
		case runtime.TurnEndedEvent:
			appendMsg(echo.end())
			items = append(items, translateTurnEnded(ev, now))
			bindTurnAnchor(turns, ev.TurnID, ev.NativeAnchor)
		case runtime.SessionMetaEvent, runtime.HistoryRewrittenEvent, runtime.CheckpointEvent,
			runtime.SessionBoundEvent, runtime.SessionClosedEvent:
			// Session state, not conversation items.
		default:
			// ACP may have held a user message that arrived before TurnStarted.
			// A later text/tool/notice must not pass it in the transcript.
			appendMsg(echo.takeEarly())
			if it := translateCanonicalItem(ev, e.files, now); it != nil {
				items = append(items, it)
			}
		}
	}
	appendMsg(echo.takeEarly())
	return items, turns
}

// ingestHistory reports a transcript batch as items and records its turns:
// appended, or replacing everything when rewrite is set (ItemsReport.
// Rewritten, turns.jsonl rewritten).
func (e *Env) ingestHistory(ctx context.Context, s *rtSession, batch *runtime.HistoryBatch, rewrite bool) {
	items, turns := e.translateHistory(sessionKind(s), batch.Events)

	var running *pb.Item
	s.turnsMu.Lock()
	e.mu.Lock()
	if rewrite {
		// The turn running now, if the transcript leaves it out (Codex
		// lists no turn in progress), stays: its live events go on.
		if keep, it, ok := runningTurnLeftOutLocked(s, turns); ok {
			turns = append(turns, keep)
			if it != nil {
				running = proto.Clone(it).(*pb.Item)
			}
		}
		s.turns = turns
		s.itemCursor = 0
		s.hubCursor = 0
		s.items = nil
		s.turnsReloads++
	} else {
		s.turns = append(s.turns, turns...)
	}
	s.legacyTurns = nil
	rebuildTurnIndexLocked(s)
	all := slices.Clone(s.turns)
	key := s.key
	e.mu.Unlock()
	if rewrite || len(turns) > 0 {
		if err := rewriteSessionTurns(e.stateDir, key, all); err != nil {
			e.log.Warn("cannot record the transcript's turns", "session", s.id, "err", err)
		}
	}
	s.turnsMu.Unlock()

	e.setNativeCursor(s, batch)
	e.emitItems(ctx, s, items, nil, nil, false, rewrite)
	if running != nil {
		// After the transcript: the running turn's start, so its prompt
		// shows above what it goes on saying.
		e.emitItems(ctx, s, []*pb.Item{running}, nil, nil, false, false)
	}
	if rewrite {
		// The hub drops SessionSummary.queued with a rewritten report.
		e.announceQueue(ctx, s)
	}
}

// runningTurnLeftOutLocked is the recorded turn running now, and its start
// item, when turns (a reloaded transcript) leave it out.
func runningTurnLeftOutLocked(s *rtSession, turns []recordedTurn) (recordedTurn, *pb.Item, bool) {
	cur := s.activeTurnRec
	if !s.turnActive || s.activeTurnID == "" || cur.TurnID != s.activeTurnID {
		return recordedTurn{}, nil, false
	}
	for _, t := range turns {
		if t.TurnID == cur.TurnID || (cur.Anchor != "" && t.Anchor == cur.Anchor) {
			return recordedTurn{}, nil, false
		}
	}
	return cur, s.activeTurnStart, true
}

// skipReloadedEvent drops the live events of a turn a reload already read
// from the transcript: they were queued behind the reload on the event
// loop and would show the turn twice. The first live turn the reload did
// not read ends the skipping. Checkpoints, queue, interaction and session
// events always go through.
func (e *Env) skipReloadedEvent(s *rtSession, ev runtime.Event) bool {
	switch ev.(type) {
	case runtime.CheckpointEvent, runtime.QueueEvent, runtime.SessionBoundEvent, runtime.SessionMetaEvent,
		runtime.SessionClosedEvent, runtime.HistoryRewrittenEvent, runtime.InteractionOpenedEvent, runtime.InteractionClosedEvent:
		return false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if ts, ok := ev.(runtime.TurnStartedEvent); ok {
		if len(s.reloadedTurns) == 0 {
			return false
		}
		if s.reloadedTurns["t:"+ts.TurnID] || (ts.NativeAnchor != "" && s.reloadedTurns["a:"+ts.NativeAnchor]) {
			if s.skipLiveTurns == nil {
				s.skipLiveTurns = map[string]bool{}
			}
			s.skipLiveTurns[ts.TurnID] = true
			return true
		}
		s.reloadedTurns = nil
		return false
	}
	id := ev.Meta().TurnID
	if id == "" || !s.skipLiveTurns[id] {
		return false
	}
	if _, ok := ev.(runtime.TurnEndedEvent); ok {
		delete(s.skipLiveTurns, id)
	}
	return true
}

// reloadedTurnsOf names the turns a reloaded batch holds (skipReloadedEvent).
func reloadedTurnsOf(batch *runtime.HistoryBatch) map[string]bool {
	m := map[string]bool{}
	for _, ev := range batch.Events {
		switch ev := ev.(type) {
		case runtime.TurnStartedEvent:
			m["t:"+ev.TurnID] = true
			if ev.NativeAnchor != "" {
				m["a:"+ev.NativeAnchor] = true
			}
		case runtime.TurnEndedEvent:
			if ev.NativeAnchor != "" {
				m["a:"+ev.NativeAnchor] = true
			}
		}
	}
	return m
}

// reloadTimeout bounds a whole reload after a rewrite, every page together,
// and reloadRetryTimeout the read again after an interrupt.
var (
	reloadTimeout      = 20 * time.Second
	reloadRetryTimeout = 2 * time.Second
)

var (
	errReloadInterrupted = errors.New("reload interrupted by the user")
	errReloadTimedOut    = errors.New("reload out of time")
	errReloadOverflow    = errors.New("reload ended: too many events meanwhile")
)

// maxReloadBacklog bounds the events a reload holds back while it reads
// (readReload); past it the reload ends with what it read.
var maxReloadBacklog = 8192

// reloadBacklog is the event loop's channel and the events read from it
// while a reload reads the transcript (consumeEvents handles them next).
type reloadBacklog struct {
	ch      <-chan runtime.Event
	backlog *[]runtime.Event
}

type reloadBacklogKey struct{}

func withReloadBacklog(ctx context.Context, ch <-chan runtime.Event, backlog *[]runtime.Event) context.Context {
	return context.WithValue(ctx, reloadBacklogKey{}, reloadBacklog{ch: ch, backlog: backlog})
}

// readReload reads the whole transcript for a reload, bounded by
// reloadTimeout and ended by an interrupt (s.reloadCancel). cause says why
// it stopped early: errReloadInterrupted, errReloadTimedOut,
// errReloadOverflow (with what was read), or nil (read, or failed on its
// own). On the event loop (consumeEvents), it reads the runner's events
// meanwhile into the loop's backlog: an adapter that answers the read on
// the same stream (Codex) is not stuck behind a full channel.
func (e *Env) readReload(ctx context.Context, s *rtSession, hist string, limit time.Duration) (*runtime.HistoryBatch, bool, error) {
	cctx, cancel := context.WithCancelCause(ctx)
	tctx, tcancel := context.WithTimeoutCause(cctx, limit, errReloadTimedOut)
	e.mu.Lock()
	s.reloadCancel = func() { cancel(errReloadInterrupted) }
	e.mu.Unlock()
	var (
		batch    *runtime.HistoryBatch
		complete bool
	)
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() {
			if r := recover(); r != nil {
				e.log.Error("panic reading the transcript for a reload", "session", s.id, "panic", r)
				batch, complete = nil, false
			}
		}()
		batch, complete = e.readNativeHistoryAll(tctx, s, hist, "")
	}()
	src, _ := ctx.Value(reloadBacklogKey{}).(reloadBacklog)
	evCh := src.ch
	if src.backlog == nil {
		evCh = nil
	}
	overflowed := false
	for waiting := true; waiting; {
		select {
		case <-done:
			waiting = false
		case ev, ok := <-evCh:
			if !ok {
				evCh = nil // the loop sees it closed next
				continue
			}
			*src.backlog = append(*src.backlog, ev)
			// >=: the backlog may be past the bound already (a rewrite
			// met while the loop works through an overflowed one).
			// Past it, the read is ended and no more is held: the rest
			// waits in the channel until the loop reads on.
			if !overflowed && len(*src.backlog) >= maxReloadBacklog {
				overflowed = true
				e.log.Warn("too many events during a transcript reload; ending it", "session", s.id, "events", len(*src.backlog))
				cancel(errReloadOverflow)
				evCh = nil
			}
		}
	}
	e.mu.Lock()
	s.reloadCancel = nil
	e.mu.Unlock()
	cause := context.Cause(tctx)
	tcancel()
	cancel(nil)
	if batch != nil && complete {
		return batch, true, nil
	}
	if errors.Is(cause, errReloadOverflow) {
		return batch, false, cause
	}
	if cause != nil && ctx.Err() == nil {
		return nil, false, cause // stopped early: what was read does not count
	}
	return batch, complete, nil
}

const (
	msgHistoryReloadInterrupted = "对话已经改写，重新读取对话记录被打断，这里显示的可能还是改写前的内容；会话可以照常使用"
	msgHistoryReloadTimedOut    = "对话已经改写，重新读取对话记录超时，这里显示的可能还是改写前的内容；会话可以照常使用"
)

// msgHistoryReloadPartial: the reload read only part of the transcript.
const msgHistoryReloadPartial = "对话已经改写，只重新读到一部分对话记录，这里显示的可能不全；会话可以照常使用"

const msgHistoryReloadFailed = "对话已经改写，但没能重新读出对话记录，这里显示的内容可能不全；会话可以照常使用"

// reloadAfterRewrite answers HistoryRewrittenEvent{FullRewrite: true}: the
// agent rewrote its transcript in place (Codex after Rewind) and replays
// nothing live, so the session is reloaded from ReadHistory, every page,
// as a rewrite: items marked rewritten, turns.jsonl rebuilt with anchors.
// The reloaded TurnEnded events are history: nothing here drains the queue
// or ends a live turn. If the transcript cannot be read, the conversation
// is cleared as rewritten and the user is told; the session stays usable.
func (e *Env) reloadAfterRewrite(ctx context.Context, s *rtSession, newHistory string) {
	e.mu.Lock()
	moved := newHistory != "" && newHistory != s.historyID
	if moved {
		s.historyID = newHistory
		s.urgentPersist = true
	}
	hist := newHistory
	if hist == "" {
		hist = s.nativeHistoryID
	}
	e.mu.Unlock()
	if moved {
		defer e.reportSessions(ctx)
	}
	// Read on the event loop, so what the agent does after the rewrite
	// comes after the reload; bounded as a whole, and an interrupt ends it.
	batch, complete, cause := e.readReload(ctx, s, hist, reloadTimeout)
	if errors.Is(cause, errReloadInterrupted) {
		// The user stopped work, not the read: read again, briefly, as the
		// interrupt's events wait behind it.
		e.log.Info("transcript reload interrupted; reading again", "session", s.id)
		batch, complete, cause = e.readReload(ctx, s, hist, reloadRetryTimeout)
		if cause != nil && !errors.Is(cause, errReloadOverflow) {
			cause = errReloadInterrupted // what the user did, not the short retry
		}
	}
	// Ended for the events held back meanwhile: like a read cut short.
	overflow := errors.Is(cause, errReloadOverflow)
	if overflow {
		cause = nil
	}
	if batch != nil {
		e.mu.Lock()
		s.reloadedTurns = reloadedTurnsOf(batch)
		s.skipLiveTurns = nil
		e.mu.Unlock()
		e.ingestHistory(ctx, s, batch, true)
		if !complete {
			// Cut short: what was read is shown, and the user is told it
			// may not be all, so part of it does not pass for the whole.
			e.log.Warn("transcript reload after a rewrite cut short", "session", s.id)
			e.emitItems(ctx, s, []*pb.Item{queueNoticeItem(msgHistoryReloadPartial, true, e.now())}, nil, nil, false, false)
		}
		return
	}
	if cause != nil {
		// Interrupted (again) or out of time: the transcript is fine, the
		// read did not finish. The conversation and turns.jsonl stay as
		// they were (they may still show what the rewrite took back), and
		// the user is told.
		msg := msgHistoryReloadInterrupted
		if errors.Is(cause, errReloadTimedOut) {
			msg = msgHistoryReloadTimedOut
		}
		e.log.Warn("transcript reload after a rewrite did not finish; keeping the conversation", "session", s.id, "cause", cause)
		e.emitItems(ctx, s, []*pb.Item{queueNoticeItem(msg, true, e.now())}, nil, nil, false, false)
		return
	}
	if overflow {
		// Nothing read yet: the conversation stays as it was.
		e.log.Warn("transcript reload after a rewrite ended before a page; keeping the conversation", "session", s.id)
		e.emitItems(ctx, s, []*pb.Item{queueNoticeItem(msgHistoryReloadPartial, true, e.now())}, nil, nil, false, false)
		return
	}
	e.log.Warn("cannot reload the transcript after a rewrite; clearing the conversation", "session", s.id)
	s.turnsMu.Lock()
	e.mu.Lock()
	s.itemCursor = 0
	s.hubCursor = 0
	s.items = nil
	s.turns = nil
	s.legacyTurns = nil
	s.turnsReloads++
	clear(s.turnByID)
	key := s.key
	s.urgentPersist = true
	e.mu.Unlock()
	if err := rewriteSessionTurns(e.stateDir, key, nil); err != nil {
		e.log.Warn("cannot clear the turn log", "session", s.id, "err", err)
	}
	s.turnsMu.Unlock()
	e.emitItems(ctx, s, []*pb.Item{queueNoticeItem(msgHistoryReloadFailed, true, e.now())}, nil, nil, false, true)
	e.announceQueue(ctx, s)
}
