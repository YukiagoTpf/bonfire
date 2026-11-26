package runtimeenv

import (
	"context"
	"slices"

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

// readNativeHistory reads the session's transcript after cursor, bounded
// by importTimeout. It returns nil when the adapter cannot read history.
func (e *Env) readNativeHistory(ctx context.Context, s *rtSession, historyID, cursor string) *runtime.HistoryBatch {
	e.mu.Lock()
	ad := s.adapter
	ref := s.ref
	e.mu.Unlock()
	if ad == nil || !ad.Caps().ReadNativeHistory || ref.NativeID == "" || isProvisionalID(ref.NativeID) {
		return nil
	}
	rctx, cancel := context.WithTimeout(ctx, e.importTimeout)
	defer cancel()
	batch, err := ad.ReadHistory(rctx, e.host, ref, historyID, cursor)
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
// cursor; Reset and UnstableAnchors come from the first page.
func (e *Env) readNativeHistoryAll(ctx context.Context, s *rtSession, historyID, cursor string) *runtime.HistoryBatch {
	first := e.readNativeHistory(ctx, s, historyID, cursor)
	if first == nil {
		return nil
	}
	out := *first
	out.Events = slices.Clone(first.Events)
	if out.HistoryID != "" {
		historyID = out.HistoryID
	}
	last := first
	for range maxHistoryPages {
		if len(last.Events) == 0 || out.Cursor == "" {
			break
		}
		next := e.readNativeHistory(ctx, s, historyID, out.Cursor)
		if next == nil || next.Reset || next.Cursor == out.Cursor {
			break
		}
		out.Events = append(out.Events, next.Events...)
		if next.Cursor != "" {
			out.Cursor = next.Cursor
		}
		out.UnstableAnchors = out.UnstableAnchors || next.UnstableAnchors
		last = next
	}
	return &out
}

// importNativeHistory reports the history of a native session just opened
// for import and records its turns.
func (e *Env) importNativeHistory(ctx context.Context, s *rtSession) {
	batch := e.readNativeHistoryAll(ctx, s, "", "")
	if batch == nil {
		return
	}
	e.ingestHistory(ctx, s, batch, false)
}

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
	batch := e.readNativeHistoryAll(ctx, s, histID, cursor)
	if batch == nil {
		return
	}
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
		full := e.readNativeHistoryAll(ctx, s, histID, "")
		if full == nil {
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
	if batch := e.readNativeHistoryAll(ctx, s, histID, cursor); batch != nil {
		e.setNativeCursor(s, batch)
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

// ingestHistory reports a transcript batch as items and records its turns:
// appended, or replacing everything when rewrite is set (ItemsReport.
// Rewritten, turns.jsonl rewritten).
func (e *Env) ingestHistory(ctx context.Context, s *rtSession, batch *runtime.HistoryBatch, rewrite bool) {
	now := e.now()
	var items []*pb.Item
	var turns []recordedTurn
	for _, ev := range batch.Events {
		switch ev := ev.(type) {
		case runtime.TurnStartedEvent:
			items = append(items, translateTurnStarted(ev, now))
			t := makeRecordedTurn(ev.TurnID, ev.NativeAnchor, ev.Prompt)
			t.ClientMsgID = ev.ClientMsgID
			turns = append(turns, t)
		case runtime.TurnEndedEvent:
			items = append(items, translateTurnEnded(ev, now))
			bindTurnAnchor(turns, ev.TurnID, ev.NativeAnchor)
		case runtime.SessionMetaEvent, runtime.HistoryRewrittenEvent, runtime.CheckpointEvent,
			runtime.SessionBoundEvent, runtime.SessionClosedEvent:
			// Session state, not conversation items.
		default:
			if it := translateCanonicalItem(ev, e.files, now); it != nil {
				items = append(items, it)
			}
		}
	}

	s.turnsMu.Lock()
	e.mu.Lock()
	if rewrite {
		s.turns = turns
		s.itemCursor = 0
		s.hubCursor = 0
		s.items = nil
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
}
