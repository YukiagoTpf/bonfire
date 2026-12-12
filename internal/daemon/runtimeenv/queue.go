package runtimeenv

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// The after_turn queue (contract v4, runtime.TurnWhen): RuntimeEnv, not the
// adapter, keeps the messages a user sends while the agent works. Each
// session's queue lives in <stateDir>/sessions/<key>.queue, written
// atomically on every change, and is drained head first with
// Runner.Send(WhenNowIfIdle) once the agent is free: its turn ended, no card
// is open and it is not running a turn of its own.
//
// Crash safety: the head is persisted as "sending" before it is written to
// the agent and removed once the agent took it (Send succeeded, or a
// TurnStartedEvent carried its ClientMsgID). On restart a head still marked
// "sending" is dropped if turns.jsonl has a turn with its ClientMsgID; on a
// reattached live holder the replayed frames get queueVerifyGrace to show
// that turn; otherwise it is sent again.
//
// The hub shows the queue from queue_add / queue_take markers in the item
// stream (docs/protocol.md §6.5), as it did for Claude's own queue, so old
// apps show it unchanged and withdraw it by index and text.

const (
	queueStateQueued  = "queued"
	queueStateSending = "sending"
	queueStateFailed  = "failed"

	queueFileVersion = 1

	msgQueueSaveFailed     = "这条消息没能排进队列，请稍后再发"
	msgQueueNotFound       = "这条消息已经不在排队里了"
	msgQueueWhich          = "请选一条排队的消息"
	msgQueueUnknownAction  = "未知的队列操作"
	msgQueueSendNowNoSteer = "这个 agent 不能在工作时插话，排队的消息要等这一轮做完才发"
	msgQueueSteerFiles     = "这个 agent 不能在工作时带附件插话，这条消息要等这一轮做完才发"
	msgQueueStillBusy      = "agent 正忙，这条消息还在排队，等这一轮做完就发"
	msgQueueSlashQueued    = "斜杠命令要等这轮结束才能执行，已排队"
	msgQueueSteerQueued    = "agent 现在收不下插话，这条已排队，等这轮结束再发"
	msgQueueSteerMissed    = "这条插话没赶上这一轮，已排到下一轮开头"
	msgQueueSteerDropped   = "agent 没有收下这条插话，已排到下一轮开头"
	msgQueueSteerTakenLate = "agent 后来还是收下了这条插话，已从排队里拿掉，不会再发一次"
	msgQueueSteerCancelled = "插话已取消，没有发出："
	msgQueueUnknownSent    = "这条消息可能已经发出，先看看对话里有没有收到；没有的话可以撤回，或点立即发送"
	msgQueueWakeFailed     = "会话没能恢复"
	msgQueueSessionGone    = "会话已结束"
	msgQueueSessionOff     = "会话未在运行"
	msgQueueCancelled      = "会话已结束，排队的消息没有发出："
	msgQueueNoRelease      = "还有排队的消息，暂时不能休眠"
	// msgQueueFailedFmt takes the reason the head was not sent.
	msgQueueFailedFmt = "排队的消息没发出去：%s。可以撤回，或点立即发送重试；后面排队的消息会等你处理完再发"
	// msgQueueUnknownNotice stands alone: the message may well have gone.
	msgQueueUnknownNotice = "排队的消息可能已经发出，先看看对话里有没有收到；没有的话可以撤回，或点立即发送。后面排队的消息会等你处理完再发"
)

// queuedMsg is one message waiting for the agent.
type queuedMsg struct {
	ClientMsgID string               `json:"client_msg_id"`
	Text        string               `json:"text,omitempty"`
	Attachments []runtime.Attachment `json:"attachments,omitempty"`
	State       string               `json:"state"`
	AddedAt     time.Time            `json:"added_at"`
	// Error is the Chinese reason shown to the user once State is "failed".
	Error string `json:"error,omitempty"`
	// TurnsAtSend is how many turns the session had recorded when the
	// entry was marked "sending": a turn recorded after that with the
	// entry's text and no ClientMsgID is taken to be its turn on restart.
	TurnsAtSend *int `json:"turns_at_send,omitempty"`
	// LastTurnAtSend is the id of the last of those turns: when the turn at
	// that place is another one since (a reload after a rewrite), the count
	// no longer tells which turns came after the mark.
	LastTurnAtSend string `json:"last_turn_at_send,omitempty"`
	// Steer marks a message the user sent for now that waits for the turn
	// end (handed back, refused or late as a steer). Such entries wait at
	// the head, ahead of those queued for after the turn, in the order they
	// came back (queueAfterSteers).
	Steer bool `json:"steer,omitempty"`
	// SentText is what went to the agent when it differs from Text (a
	// pending system prompt joined in front), while "sending".
	SentText string `json:"sent_text,omitempty"`
	// A send on a closed runner still needs to be settled by recovery.
	// This is never written to the queue file.
	closedRunner runtime.Runner
}

type queueFile struct {
	Version int         `json:"version"`
	Entries []queuedMsg `json:"entries"`
}

// testFailQueueWrites makes saveSessionQueue fail (tests only).
var testFailQueueWrites atomic.Bool

// queueVerifyGrace is how long a head the daemon was sending when it
// stopped waits after the session reattached to its live holder: the
// holder replays the frames the daemon had not acknowledged, and a
// TurnStartedEvent carrying the head's ClientMsgID among them means the
// agent took it. The replay is local and quick; afterwards the head is
// sent again. Tests can override the duration while reconnects are running.
var queueVerifyGrace = func() *atomic.Int64 {
	grace := new(atomic.Int64)
	grace.Store(int64(3 * time.Second))
	return grace
}()

func sessionQueuePath(stateDir, sessionKey string) string {
	return filepath.Join(sessionsDir(stateDir), safeFileKey(sessionKey)+".queue")
}

// saveSessionQueue atomically replaces the session's queue file; an empty
// queue removes it.
func saveSessionQueue(stateDir, sessionKey string, entries []queuedMsg) error {
	if stateDir == "" || sessionKey == "" {
		return nil
	}
	if testFailQueueWrites.Load() {
		return errors.New("runtimeenv: queue writes fail (test)")
	}
	dst := sessionQueuePath(stateDir, sessionKey)
	if len(entries) == 0 {
		err := os.Remove(dst)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	data, err := json.Marshal(queueFile{Version: queueFileVersion, Entries: entries})
	if err != nil {
		return err
	}
	return writeFileAtomic(stateDir, safeFileKey(sessionKey)+".queue.*.tmp", dst, data)
}

// loadSessionQueue reads the session's queue; a missing file is an empty
// queue.
func loadSessionQueue(stateDir, sessionKey string) ([]queuedMsg, error) {
	if stateDir == "" || sessionKey == "" {
		return nil, nil
	}
	b, err := os.ReadFile(sessionQueuePath(stateDir, sessionKey))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var qf queueFile
	if err := json.Unmarshal(b, &qf); err != nil {
		return nil, err
	}
	return qf.Entries, nil
}

// queueDisplayText is the text the hub keeps in SessionSummary.queued; the
// same function names the entry in queue_add and queue_take so they match.
func queueDisplayText(q queuedMsg) string {
	if q.Text != "" {
		return q.Text
	}
	if hasImageAttachment(q.Attachments) {
		return "[图片]"
	}
	if len(q.Attachments) > 0 {
		return "[文件]"
	}
	return ""
}

func queueMarkerItem(kind string, q queuedMsg, now time.Time) *pb.Item {
	return &pb.Item{
		Kind:        pb.ItemKind_ITEM_KIND_MARKER,
		NoticeKind:  kind,
		Text:        queueDisplayText(q),
		ClientMsgId: q.ClientMsgID,
		TsMs:        now.UnixMilli(),
	}
}

func queueNoticeItem(text string, isError bool, now time.Time) *pb.Item {
	kind := "warning"
	if isError {
		kind = "error"
	}
	return &pb.Item{
		Kind:       pb.ItemKind_ITEM_KIND_NOTICE,
		Role:       pb.Role_ROLE_SYSTEM,
		NoticeKind: kind,
		Text:       text,
		IsError:    isError,
		TsMs:       now.UnixMilli(),
	}
}

// queueIndexLocked returns the index of the entry with clientMsgID, or -1.
func queueIndexLocked(s *rtSession, clientMsgID string) int {
	if clientMsgID == "" {
		return -1
	}
	return slices.IndexFunc(s.queue, func(q queuedMsg) bool { return q.ClientMsgID == clientMsgID })
}

// queuePendingLocked reports whether the queue has a head that will be
// sent without the user: queued, or interrupted while sending. A failed
// head waits for the user.
func queuePendingLocked(s *rtSession) bool {
	return len(s.queue) > 0 && s.queue[0].State != queueStateFailed && !s.closed
}

// queueDrainableLocked reports whether the drain may send the head now,
// as far as the queue itself goes: pending and not being verified after a
// restart.
func queueDrainableLocked(s *rtSession) bool {
	return queuePendingLocked(s) && !s.queueVerifying
}

// reportedStatusLocked is the status the hub is told: a session whose
// agent stopped but whose queue is about to send its next message stays
// WORKING, so the hub keeps the queue (it clears SessionSummary.queued when
// a session turns idle or done) and does not tell the phone the work is
// done.
func reportedStatusLocked(s *rtSession) pb.HostStatus {
	st := s.hostStatus
	if (st == pb.HostStatus_HOST_STATUS_IDLE || st == pb.HostStatus_HOST_STATUS_DONE) && queuePendingLocked(s) {
		return pb.HostStatus_HOST_STATUS_WORKING
	}
	return st
}

// persistQueue writes the session's current queue. The caller changed
// s.queue under e.mu; the snapshot is taken under queueMu, so a later write
// never stores an older queue.
func (e *Env) persistQueue(s *rtSession) error {
	s.queueMu.Lock()
	defer s.queueMu.Unlock()
	e.mu.Lock()
	if s.removed {
		e.mu.Unlock()
		return nil
	}
	entries := slices.Clone(s.queue)
	key := s.key
	e.mu.Unlock()
	return saveSessionQueue(e.stateDir, key, entries)
}

// enqueue adds q to the session's queue (at the head when atHead) and
// persists it before the caller reports success. A message whose
// ClientMsgID is already queued is not added twice (added is false).
//
// atHead is for a message sent as a steer that has to wait (q.Steer): it
// goes behind the steers already waiting at the head and ahead of the rest.
func (e *Env) enqueue(ctx context.Context, s *rtSession, q queuedMsg, atHead bool) (added bool, err error) {
	at := queueTail
	if atHead {
		q.Steer = true
		at = queueAfterSteers
	}
	return e.enqueueAt(ctx, s, q, at)
}

const (
	// queueTail is the position after the last entry (enqueueAt).
	queueTail = -1
	// queueAfterSteers is the position after the steers waiting at the
	// head: an agent hands back the steers it held one event each, in
	// their order, and each must not go in front of the one before.
	queueAfterSteers = -2
)

// steersAtHeadLocked counts the Steer entries at the head of the queue,
// leaving out the entry with clientMsgID skip.
func steersAtHeadLocked(s *rtSession, skip string) int {
	n := 0
	for _, q := range s.queue {
		if q.ClientMsgID == skip {
			continue
		}
		if !q.Steer {
			break
		}
		n++
	}
	return n
}

// enqueueAt is enqueue at position at (clamped to the queue), at the tail
// with queueTail, or after the steers at the head with queueAfterSteers.
func (e *Env) enqueueAt(ctx context.Context, s *rtSession, q queuedMsg, at int) (added bool, err error) {
	now := e.now()
	q.State = queueStateQueued
	q.Error = ""
	if q.AddedAt.IsZero() {
		q.AddedAt = now
	}
	if q.ClientMsgID == "" {
		q.ClientMsgID = "q-" + randomHex(12)
	}
	e.mu.Lock()
	if queueIndexLocked(s, q.ClientMsgID) >= 0 {
		e.mu.Unlock()
		return false, nil
	}
	others := len(s.queue)
	if at == queueAfterSteers {
		at = steersAtHeadLocked(s, "")
	}
	if at < 0 || at > others {
		at = others
	}
	s.queue = slices.Insert(s.queue, at, q)
	s.lastActivityAt = now
	e.mu.Unlock()
	if err := e.persistQueue(s); err != nil {
		e.mu.Lock()
		if i := queueIndexLocked(s, q.ClientMsgID); i >= 0 {
			s.queue = slices.Delete(s.queue, i, i+1)
		}
		e.mu.Unlock()
		e.log.Warn("cannot save the after-turn queue", "session", s.id, "err", err)
		return false, protocol.Errorf(protocol.CodeInternal, msgQueueSaveFailed)
	}
	if at < others {
		// The hub appends; tell it the whole queue to put this one in place.
		e.announceQueue(ctx, s)
	} else {
		e.emitItems(ctx, s, []*pb.Item{queueMarkerItem("queue_add", q, now)}, nil, nil, false, false)
	}
	e.reportSessions(ctx)
	return true, nil
}

// dequeue removes the entry with clientMsgID and tells the hub; it reports
// whether one was there.
func (e *Env) dequeue(ctx context.Context, s *rtSession, clientMsgID string) bool {
	e.mu.Lock()
	q, ok := takeQueuedLocked(s, clientMsgID)
	e.mu.Unlock()
	if !ok {
		return false
	}
	e.finishDequeue(ctx, s, q)
	return true
}

// takeQueuedLocked removes the entry with clientMsgID from the queue in
// memory; finishDequeue then saves the queue and tells the hub.
func takeQueuedLocked(s *rtSession, clientMsgID string) (queuedMsg, bool) {
	i := queueIndexLocked(s, clientMsgID)
	if i < 0 {
		return queuedMsg{}, false
	}
	q := s.queue[i]
	s.queue = slices.Delete(s.queue, i, i+1)
	return q, true
}

// takeSettledLocked is takeQueuedLocked for an entry its send settled: until
// finishSettled told the hub, a hand-back of it waits (settling), so the
// hub never sees it re-added before it saw it taken.
func takeSettledLocked(s *rtSession, clientMsgID string) (queuedMsg, bool) {
	q, ok := takeQueuedLocked(s, clientMsgID)
	if ok {
		if s.settling == nil {
			s.settling = map[string]*runtime.QueueEvent{}
		}
		s.settling[clientMsgID] = nil
	}
	return q, ok
}

// finishSettled is finishDequeue for takeSettledLocked, then handles a
// hand-back that came meanwhile.
func (e *Env) finishSettled(ctx context.Context, s *rtSession, q queuedMsg) {
	e.finishDequeue(ctx, s, q)
	e.mu.Lock()
	ev := s.settling[q.ClientMsgID]
	delete(s.settling, q.ClientMsgID)
	e.mu.Unlock()
	if ev != nil {
		e.requeueUntakenSteer(ctx, s, *ev)
	}
}

// finishDequeue saves the queue after takeQueuedLocked and tells the hub.
func (e *Env) finishDequeue(ctx context.Context, s *rtSession, q queuedMsg) {
	if err := e.persistQueue(s); err != nil {
		// Restart finds the head's turn in turns.jsonl and drops it then.
		e.log.Warn("cannot save the after-turn queue", "session", s.id, "err", err)
	}
	e.emitItems(ctx, s, []*pb.Item{queueMarkerItem("queue_take", q, e.now())}, nil, nil, false, false)
}

// setQueueState changes one entry's state and persists it.
func (e *Env) setQueueState(s *rtSession, clientMsgID, state, reason string) error {
	e.mu.Lock()
	i := queueIndexLocked(s, clientMsgID)
	if i < 0 {
		e.mu.Unlock()
		return nil
	}
	s.queue[i].State = state
	s.queue[i].Error = reason
	s.queue[i].TurnsAtSend = nil
	s.queue[i].LastTurnAtSend = ""
	s.queue[i].SentText = ""
	s.queue[i].closedRunner = nil
	if state == queueStateSending {
		markTurnsAtSendLocked(s, i)
	}
	e.mu.Unlock()
	return e.persistQueue(s)
}

// markTurnsAtSendLocked notes where the turns stand as queue entry i is
// marked "sending" (headVerdictLocked).
func markTurnsAtSendLocked(s *rtSession, i int) {
	n := len(s.turns)
	s.queue[i].TurnsAtSend = &n
	s.queue[i].LastTurnAtSend = ""
	if n > 0 {
		s.queue[i].LastTurnAtSend = s.turns[n-1].TurnID
	}
}

// sendStartsWorkLocked says whether a send that started a turn, back now,
// still has to say WORKING: not if its turn already started (the start
// set the status) or already ended (ends was turnEnds before the send).
func sendStartsWorkLocked(s *rtSession, ends uint64) bool {
	return !s.turnActive && s.turnEnds == ends
}

// errQueueHeadGone: the entry about to be sent left the queue, or for the
// drain is no longer its head (setQueueSending).
var errQueueHeadGone = errors.New("queue head changed before its send")

// setQueueSending marks an entry "sending" with the text that goes to the
// agent (a pending system prompt joined in front), for the restart's
// look at the turns (headVerdictLocked).
func (e *Env) setQueueSending(s *rtSession, clientMsgID, sent string, atHead bool) error {
	e.mu.Lock()
	i := queueIndexLocked(s, clientMsgID)
	if i < 0 || (atHead && i != 0) {
		// Taken out (takeLateSteer) or, for the drain, no longer the
		// head since the caller looked: it is not sent.
		e.mu.Unlock()
		return errQueueHeadGone
	}
	s.queue[i].State = queueStateSending
	s.queue[i].Error = ""
	s.queue[i].closedRunner = nil
	markTurnsAtSendLocked(s, i)
	s.queue[i].SentText = ""
	if sent != s.queue[i].Text {
		s.queue[i].SentText = sent
	}
	e.mu.Unlock()
	return e.persistQueue(s)
}

// announceQueue tells the hub the whole queue again, in order: a
// queue_take for every entry, then a queue_add for every entry. The hub
// drops a take that matches nothing, so the result is the same whether it
// still listed the entries or had cleared them (it clears SessionSummary.
// queued when a session turns idle or done). The snapshot and the report
// are taken under notifyMu, so a queue_take for an entry dequeued meanwhile
// is never overtaken by its re-add.
func (e *Env) announceQueue(ctx context.Context, s *rtSession) {
	e.notifyMu.Lock()
	defer e.notifyMu.Unlock()
	e.mu.Lock()
	q := slices.Clone(s.queue)
	closed := s.closed
	e.mu.Unlock()
	if len(q) == 0 || closed {
		return
	}
	now := e.now()
	items := make([]*pb.Item, 0, 2*len(q))
	for _, m := range q {
		items = append(items, queueMarkerItem("queue_take", m, now))
	}
	for _, m := range q {
		items = append(items, queueMarkerItem("queue_add", m, now))
	}
	e.emitItemsNotifyLocked(ctx, s, items, nil, nil, false, false)
}

// notifyQueue puts a notice about the queue in the conversation.
func (e *Env) notifyQueue(ctx context.Context, s *rtSession, text string, isError bool) {
	e.emitItems(ctx, s, []*pb.Item{queueNoticeItem(text, isError, e.now())}, nil, nil, false, false)
}

// kickDrain sends the queue's head in the background once the agent is free.
// It never runs on the event loop: the drain takes sendMu, and idle release
// and restarts hold sendMu while they wait for the event loop.
func (e *Env) kickDrain(s *rtSession) {
	if s == nil {
		return
	}
	e.mu.Lock()
	if e.shuttingDown || s.closed || s.removed || !queueDrainableLocked(s) {
		e.mu.Unlock()
		return
	}
	e.wg.Add(1)
	e.mu.Unlock()
	go func() {
		defer e.wg.Done()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		go func() {
			select {
			case <-e.shutdownCh:
				cancel()
			case <-ctx.Done():
			}
		}()
		e.drainQueue(ctx, s)
	}()
}

// drainQueue sends queued messages head first while the agent is free: no
// turn running (the agent's own turns included) and no card open. A Send
// refused with ErrTurnBusy leaves the head queued for the next TurnEnded or
// answered card; any other failure marks the head failed and stops, so later
// entries wait for the user.
func (e *Env) drainQueue(ctx context.Context, s *rtSession) {
	s.sendMu.Lock()
	defer s.sendMu.Unlock()
	for ctx.Err() == nil {
		e.mu.Lock()
		if e.shuttingDown || s.closed || s.removed || s.ending || s.restarting || s.releasingIdle ||
			(s.faulted && s.runner == nil) || !queueDrainableLocked(s) {
			e.mu.Unlock()
			return
		}
		if s.turnActive || e.hasOpenInteractionLocked(s.id) {
			e.mu.Unlock()
			return
		}
		head := s.queue[0]
		// A replayed turn end can schedule a drain before recovery runs,
		// either during startup or while reattaching a closed runner.
		if head.State == queueStateSending && (!e.started || head.closedRunner != nil) {
			e.mu.Unlock()
			return
		}
		sleeping := s.sleeping
		e.mu.Unlock()

		if sleeping {
			if err := e.wakeSessionLocked(ctx, s, runtime.SessionOptions{}); err != nil {
				e.log.Warn("queue drain: wake failed", "session", s.id, "err", err)
				e.failQueueHead(ctx, s, head, msgQueueWakeFailed, "")
				return
			}
			continue
		}
		e.mu.Lock()
		runner := s.runner
		pendingPrompt := pendingPromptFor(s.pendingPrompt, head.Text)
		ends := s.turnEnds
		e.mu.Unlock()
		if runner == nil {
			return
		}

		// Persist "sending" first: a crash after the write is then resolved on
		// restart from turns.jsonl instead of losing or repeating the message.
		text := head.Text
		if pendingPrompt != "" {
			text = joinPendingPrompt(pendingPrompt, text)
		}
		text, ledgerCursor := e.ledgerTurn(ctx, s, head.Text, text, head.Attachments)
		if err := e.setQueueSending(s, head.ClientMsgID, text, true); errors.Is(err, errQueueHeadGone) {
			continue // look at the queue again
		} else if err != nil {
			e.log.Warn("queue drain: cannot save the queue; not sending", "session", s.id, "err", err)
			_ = e.setQueueState(s, head.ClientMsgID, queueStateQueued, "")
			return
		}
		res, back, err := e.sendQueuedEntry(ctx, s, runner, runtime.TurnInput{
			ClientMsgID: head.ClientMsgID,
			When:        runtime.WhenNowIfIdle,
			Text:        text,
			Attachments: head.Attachments,
		}, head)
		if err != nil {
			e.mu.Lock()
			stopping := e.shuttingDown
			e.mu.Unlock()
			if stopping || ctx.Err() != nil {
				// The daemon stops during the send: not a failure. The head
				// stays saved "sending", and the next start finds out from
				// turns.jsonl and the holder's replay whether the agent took
				// it (reconcileQueueOnStart), so it is neither lost nor sent
				// twice. No notice: the user did nothing wrong.
				e.log.Info("queue drain: stopped during the send; the next start settles the head", "session", s.id, "err", err)
				return
			}
		}
		switch {
		case back == runtime.QueueCancelled:
			// The user cancelled it during the send: gone, not failed.
			e.reportSessions(ctx)
			return
		case err == nil && handedBack(back):
			// Taken into a running turn and handed back during the send: it
			// stays, waiting at the head.
			if serr := e.setQueueState(s, head.ClientMsgID, queueStateQueued, ""); serr != nil {
				e.log.Warn("cannot save the after-turn queue", "session", s.id, "err", serr)
			}
			e.keepAtHead(ctx, s, head.ClientMsgID, msgQueueSteerDropped)
			return
		case err == nil:
			e.keepLedgerCursor(s, ledgerCursor, res)
			e.mu.Lock()
			s.lastActivityAt = e.now()
			if pendingPrompt != "" {
				s.pendingPrompt = ""
			}
			// Write the session record soon: a restart must not take the
			// message for one the agent never saw.
			s.urgentPersist = true
			if (res == nil || res.Disposition != runtime.DispositionHandled) && sendStartsWorkLocked(s, ends) {
				// Its turn is on the way: the hub is not told DONE in between.
				s.hostStatus = pb.HostStatus_HOST_STATUS_WORKING
			}
			e.mu.Unlock()
			// sendQueuedEntry took it out of the queue.
			// The queue changed: an emptied queue no longer holds WORKING
			// (a Handled message opens no turn whose end would report).
			e.reportSessions(ctx)
			if res != nil && res.Disposition == runtime.DispositionHandled {
				// Handled locally without a turn: the next one may go now.
				continue
			}
			return
		case errors.Is(err, runtime.ErrTurnBusy), isInputQueueOverflow(err):
			// The agent opened a turn of its own or cannot take input yet:
			// not a failure. Retry after the next TurnEnded or answered card.
			e.log.Info("queue drain: agent busy; head stays queued", "session", s.id, "err", err)
			if serr := e.setQueueState(s, head.ClientMsgID, queueStateQueued, ""); serr != nil {
				e.log.Warn("cannot save the after-turn queue", "session", s.id, "err", serr)
			}
			return
		case errors.Is(err, runtime.ErrSessionClosed):
			// The transport went away under the write: whether the agent got
			// it is not known. The head stays "sending", and the reconnect
			// (or the next start) settles it from the replay
			// (verifyQueueAfterReattach); if the session ends, so does the
			// queue.
			e.mu.Lock()
			if i := queueIndexLocked(s, head.ClientMsgID); i >= 0 && s.queue[i].State == queueStateSending {
				s.queue[i].closedRunner = runner
			}
			e.mu.Unlock()
			e.log.Info("queue drain: session closed during the send; head stays sending", "session", s.id)
			return
		case isAnswerBehindOutput(err):
			e.log.Warn("queue drain: delivery unknown", "session", s.id, "err", err)
			e.failQueueHead(ctx, s, head, msgQueueUnknownSent, msgQueueUnknownNotice)
			return
		default:
			e.log.Warn("queue drain: send failed", "session", s.id, "err", err)
			e.failQueueHead(ctx, s, head, userMessage(mapRuntimeErrorLog(e.log, err)), "")
			return
		}
	}
}

// failQueueHead marks the head failed (reason is kept on the entry), stops
// draining and tells the user: notice, or by default that it was not sent.
// The session then reports its own status again (no longer WORKING for a
// queue that does not move); the hub clears its queue on that change, so
// the queue is announced again after the report.
func (e *Env) failQueueHead(ctx context.Context, s *rtSession, head queuedMsg, reason, notice string) {
	if err := e.setQueueState(s, head.ClientMsgID, queueStateFailed, reason); err != nil {
		e.log.Warn("cannot save the after-turn queue", "session", s.id, "err", err)
	}
	if notice == "" {
		notice = fmt.Sprintf(msgQueueFailedFmt, strings.TrimRight(reason, "。"))
	}
	e.notifyQueue(ctx, s, notice, true)
	e.reportSessions(ctx)
	e.announceQueue(ctx, s)
}

// userMessage is the Chinese text of a protocol error.
func userMessage(err error) string {
	var pe *protocol.Error
	if errors.As(err, &pe) && pe.Msg.GetMessage() != "" {
		return pe.Msg.GetMessage()
	}
	return "发送失败"
}

func joinPendingPrompt(pending, text string) string {
	return pending + promptSeparator + text
}

// Keep the manual pending when a slash command must reach the adapter unchanged.
func pendingPromptFor(pending, text string) string {
	if strings.HasPrefix(strings.TrimSpace(text), "/") {
		return ""
	}
	return pending
}

// findQueuedLocked names the entry a QueueAction means: by message_id (the
// queue_add marker's client_msg_id), else by text, as the hub shows it (500
// characters) or in full, preferring the index-th entry of the hub's list
// when several match; with neither, by index alone.
func findQueuedLocked(s *rtSession, m *pb.QueueAction) int {
	if id := m.GetMessageId(); id != "" {
		return queueIndexLocked(s, id)
	}
	idx := int(m.GetIndex())
	text := m.GetText()
	if text == "" {
		if idx >= 0 && idx < len(s.queue) && m.GetAction() == pb.QueueActionKind_QUEUE_ACTION_KIND_WITHDRAW {
			return idx
		}
		return -1
	}
	match := -1
	for i, q := range s.queue {
		shown := queueDisplayText(q)
		if shown != text && clipQueueText(shown) != clipQueueText(text) {
			continue
		}
		if i == idx {
			return i
		}
		if match < 0 {
			match = i
		}
	}
	return match
}

// clipQueueText mirrors the hub's limit on a queued message (500 characters).
func clipQueueText(s string) string {
	if r := []rune(s); len(r) > 500 {
		return string(r[:500])
	}
	return s
}

// queueAction withdraws, clears or sends now (docs/protocol.md §6.5). The
// queue is RuntimeEnv's: withdraw and clear never touch the adapter, and
// "send now" hands the entry to the running turn as a steer, or starts a
// turn with it when the agent is idle.
func (e *Env) queueAction(ctx context.Context, m *pb.QueueAction) (*pb.QueueActionResult, error) {
	sid := m.GetSession().GetSessionId()
	e.mu.Lock()
	s := e.sessions[sid]
	e.mu.Unlock()
	if s == nil {
		return nil, protocol.Errorf(protocol.CodeNotFound, msgSessionNotFound)
	}
	s.sendMu.Lock()
	defer s.sendMu.Unlock()

	switch m.GetAction() {
	case pb.QueueActionKind_QUEUE_ACTION_KIND_WITHDRAW:
		e.mu.Lock()
		i := findQueuedLocked(s, m)
		if i < 0 {
			e.mu.Unlock()
			if m.GetMessageId() == "" && m.GetText() == "" {
				return nil, protocol.Errorf(protocol.CodeInvalid, msgQueueWhich)
			}
			return nil, protocol.Errorf(protocol.CodeNotFound, msgQueueNotFound)
		}
		q := s.queue[i]
		e.mu.Unlock()
		e.dequeue(ctx, s, q.ClientMsgID)
		e.reportSessions(ctx)
		e.kickDrain(s) // a failed head withdrawn lets the next one go
		return &pb.QueueActionResult{Text: q.Text}, nil

	case pb.QueueActionKind_QUEUE_ACTION_KIND_CLEAR:
		e.mu.Lock()
		taken := slices.Clone(s.queue)
		s.queue = nil
		e.mu.Unlock()
		if err := e.persistQueue(s); err != nil {
			e.log.Warn("cannot save the after-turn queue", "session", s.id, "err", err)
		}
		out := &pb.QueueActionResult{}
		now := e.now()
		var items []*pb.Item
		for _, q := range taken {
			out.Texts = append(out.Texts, q.Text)
			items = append(items, queueMarkerItem("queue_take", q, now))
		}
		e.emitItems(ctx, s, items, nil, nil, false, false)
		e.reportSessions(ctx)
		return out, nil

	case pb.QueueActionKind_QUEUE_ACTION_KIND_SEND_NOW:
		return &pb.QueueActionResult{}, e.sendQueuedNow(ctx, s, m)

	default:
		return nil, protocol.Errorf(protocol.CodeInvalid, msgQueueUnknownAction)
	}
}

// sendQueuedNow sends a queued entry right away. When the agent works, the
// named entry (or, with none named, every entry in order) goes into the
// running turn as a steer; when it is idle, the named entry (or the head)
// starts a turn and the rest stay queued. Caller holds sendMu.
func (e *Env) sendQueuedNow(ctx context.Context, s *rtSession, m *pb.QueueAction) error {
	e.mu.Lock()
	var ids []string
	if m.GetMessageId() == "" && m.GetText() == "" {
		for _, q := range s.queue {
			ids = append(ids, q.ClientMsgID)
		}
	} else if i := findQueuedLocked(s, m); i >= 0 {
		ids = []string{s.queue[i].ClientMsgID}
	}
	busy := s.turnActive
	e.mu.Unlock()
	if len(ids) == 0 {
		return protocol.Errorf(protocol.CodeNotFound, msgQueueNotFound)
	}
	if !busy {
		return e.sendQueuedAsTurn(ctx, s, ids[0])
	}
	for _, id := range ids {
		taken, err := e.steerQueued(ctx, s, id)
		if err != nil {
			return err
		}
		if !taken {
			// It waits at the head for the turn end; the rest stay behind
			// it, in the user's order.
			return nil
		}
	}
	return nil
}

// sendQueuedAsTurn starts a turn with one queued entry while the agent is
// idle. Caller holds sendMu.
func (e *Env) sendQueuedAsTurn(ctx context.Context, s *rtSession, id string) error {
	e.mu.Lock()
	i := queueIndexLocked(s, id)
	if i < 0 {
		e.mu.Unlock()
		return protocol.Errorf(protocol.CodeNotFound, msgQueueNotFound)
	}
	q := s.queue[i]
	sleeping := s.sleeping
	closed := s.closed || s.ending
	e.mu.Unlock()
	if closed {
		return refused(pb.Refusal_REFUSAL_SESSION_OFFLINE, msgQueueSessionGone)
	}
	if sleeping {
		if err := e.wakeSessionLocked(ctx, s, runtime.SessionOptions{}); err != nil {
			return mapRuntimeErrorLog(e.log, err)
		}
	}
	e.mu.Lock()
	runner := s.runner
	pendingPrompt := pendingPromptFor(s.pendingPrompt, q.Text)
	ends := s.turnEnds
	e.mu.Unlock()
	if runner == nil {
		return refused(pb.Refusal_REFUSAL_SESSION_OFFLINE, msgQueueSessionOff)
	}
	text := q.Text
	if pendingPrompt != "" {
		text = joinPendingPrompt(pendingPrompt, text)
	}
	text, ledgerCursor := e.ledgerTurn(ctx, s, q.Text, text, q.Attachments)
	if err := e.setQueueSending(s, id, text, false); errors.Is(err, errQueueHeadGone) {
		return protocol.Errorf(protocol.CodeNotFound, msgQueueNotFound) // taken meanwhile
	} else if err != nil {
		e.log.Warn("cannot save the after-turn queue", "session", s.id, "err", err)
		_ = e.setQueueState(s, id, q.State, q.Error)
		return protocol.Errorf(protocol.CodeInternal, msgQueueSaveFailed)
	}
	res, back, err := e.sendQueuedEntry(ctx, s, runner, runtime.TurnInput{ClientMsgID: id, When: runtime.WhenNowIfIdle, Text: text, Attachments: q.Attachments}, q)
	switch {
	case back == runtime.QueueCancelled:
		e.reportSessions(ctx) // cancelled by the user during the send
		return nil
	case err == nil && handedBack(back):
		_ = e.setQueueState(s, id, queueStateQueued, "")
		e.keepAtHead(ctx, s, id, msgQueueSteerDropped)
		return nil
	case err == nil:
		e.keepLedgerCursor(s, ledgerCursor, res)
		e.mu.Lock()
		s.lastActivityAt = e.now()
		if pendingPrompt != "" {
			s.pendingPrompt = ""
		}
		if (res == nil || res.Disposition != runtime.DispositionHandled) && sendStartsWorkLocked(s, ends) {
			s.hostStatus = pb.HostStatus_HOST_STATUS_WORKING // its turn is on the way
		}
		e.mu.Unlock()
		e.reportSessions(ctx) // sendQueuedEntry took it out of the queue
		return nil
	case errors.Is(err, runtime.ErrTurnBusy):
		_ = e.setQueueState(s, id, queueStateQueued, "")
		return refused(pb.Refusal_REFUSAL_BUSY, msgQueueStillBusy)
	default:
		_ = e.setQueueState(s, id, q.State, q.Error)
		return mapRuntimeErrorLog(e.log, err)
	}
}

// steerQueued hands one queued entry to the running turn as a steer. An
// agent without steer cannot take it: unsupported, and the entry stays. The
// entry leaves the queue (and its file) only once the adapter has it, so a
// daemon that dies during the send still has it on disk. A steer the agent
// did not take, refused or handed back during the send, waits at the head
// of the queue (taken is false). Caller holds sendMu.
func (e *Env) steerQueued(ctx context.Context, s *rtSession, id string) (taken bool, err error) {
	e.mu.Lock()
	i := queueIndexLocked(s, id)
	if i < 0 {
		e.mu.Unlock()
		return false, protocol.Errorf(protocol.CodeNotFound, msgQueueNotFound)
	}
	q := s.queue[i]
	runner := s.runner
	caps := s.caps
	var stop error
	switch {
	case s.closed || s.ending:
		stop = refused(pb.Refusal_REFUSAL_SESSION_OFFLINE, msgQueueSessionGone)
	case !caps.Steer:
		stop = protocol.Errorf(protocol.CodeUnsupported, msgQueueSendNowNoSteer)
	case len(q.Attachments) > 0 && !caps.SteerWithAttachments:
		stop = protocol.Errorf(protocol.CodeUnsupported, msgQueueSteerFiles)
	case runner == nil:
		stop = refused(pb.Refusal_REFUSAL_SESSION_OFFLINE, msgQueueSessionOff)
	default:
		// In flight from where it was found: a late take of it
		// (takeLateSteer) leaves it to this send.
		s.steerInFlight, s.steerHandedBack = id, ""
	}
	e.mu.Unlock()
	if stop != nil {
		return false, stop
	}
	in := runtime.TurnInput{ClientMsgID: id, When: runtime.WhenSteer, Text: q.Text, Attachments: q.Attachments}
	e.noteSteerSent(s, id, q.Text, q.Attachments)
	res, err := runner.Send(ctx, in)
	if err != nil {
		e.forgetSteer(s, id)
	}
	missed := false
	if err == nil && res != nil && res.Disposition == runtime.DispositionNotThisTurn {
		// The turn ended first: start one with it instead.
		in.When = runtime.WhenNowIfIdle
		var cursor string
		in.Text, cursor = e.ledgerTurn(ctx, s, q.Text, in.Text, q.Attachments)
		res, err = runner.Send(ctx, in)
		if err == nil {
			e.keepLedgerCursor(s, cursor, res)
		}
		missed = errors.Is(err, runtime.ErrTurnBusy)
	}
	// What the agent said about it during the send (requeueUntakenSteer),
	// and, if it has it, out of the queue under the same lock: a hand-back
	// right after finds the entry gone and queues it anew.
	e.mu.Lock()
	back := s.steerHandedBack
	s.steerInFlight, s.steerHandedBack = "", ""
	out, took := queuedMsg{}, false
	if (err == nil && !handedBack(back)) || back == runtime.QueueCancelled {
		out, took = takeSettledLocked(s, id)
	}
	e.mu.Unlock()
	if took {
		e.finishSettled(ctx, s, out)
	}
	switch {
	case back == runtime.QueueCancelled:
		// The user cancelled it meanwhile (the notice went already), even
		// if the send then failed: it is not sent again.
		e.reportSessions(ctx)
		return true, nil
	case err == nil && back != "":
		e.keepAtHead(ctx, s, id, msgQueueSteerDropped)
		return false, nil
	case err == nil:
		e.reportSessions(ctx)
		return true, nil
	case missed:
		e.keepAtHead(ctx, s, id, msgQueueSteerMissed)
		return false, nil
	case errors.Is(err, runtime.ErrTurnBusy):
		// Refused unwritten (e.g. a slash command): it waits for the turn end.
		e.keepAtHead(ctx, s, id, steerRefusedText(q.Text))
		return false, nil
	default:
		e.keepAtHead(ctx, s, id, "")
		return false, mapRuntimeErrorLog(e.log, err)
	}
}

// sendNoting sends a turn-starting message, remembered as a steer while
// Send runs: the agent may take it into a turn already running
// (DispositionSteered) and hand it back later like any steer. It stays
// remembered when Steered and is forgotten otherwise. text and atts are
// the user's words, without a pending system prompt.
func (e *Env) sendNoting(ctx context.Context, s *rtSession, runner runtime.Runner, in runtime.TurnInput, text string, atts []runtime.Attachment) (*runtime.SendResult, error) {
	// In memory while Send runs (a hand-back during it finds it); on disk
	// only once it is Steered: an ordinary send costs no extra write.
	noted := e.rememberSteer(s, in.ClientMsgID, text, atts)
	res, err := runner.Send(ctx, in)
	switch {
	case !noted:
	case err != nil || res == nil || res.Disposition != runtime.DispositionSteered:
		e.dropSteerQuiet(s, in.ClientMsgID)
	default:
		e.saveSentSteers(s)
	}
	return res, err
}

// dropSteerQuiet forgets a steer noted only in memory (rememberSteer)
// without a save of its own.
func (e *Env) dropSteerQuiet(s *rtSession, id string) {
	e.mu.Lock()
	delete(s.sentSteers, id)
	e.mu.Unlock()
}

// sendQueuedEntry is sendNoting for an entry still in the queue: a hand-
// back during the send is noted (noteHandedBackInFlight) and returned as
// back, for the caller to settle; taken (err nil, not handed back), the
// entry leaves the queue here.
func (e *Env) sendQueuedEntry(ctx context.Context, s *rtSession, runner runtime.Runner, in runtime.TurnInput, q queuedMsg) (res *runtime.SendResult, back runtime.QueueState, err error) {
	e.mu.Lock()
	s.steerInFlight, s.steerHandedBack = in.ClientMsgID, ""
	e.mu.Unlock()
	res, err = e.sendNoting(ctx, s, runner, in, q.Text, q.Attachments)
	// Out of the queue with the in-flight mark, under one lock: a hand-back
	// right after finds the entry gone and queues it anew.
	e.mu.Lock()
	back = s.steerHandedBack
	s.steerInFlight, s.steerHandedBack = "", ""
	taken, took := queuedMsg{}, false
	if (err == nil && !handedBack(back)) || back == runtime.QueueCancelled {
		taken, took = takeSettledLocked(s, in.ClientMsgID)
	}
	e.mu.Unlock()
	if took {
		e.finishSettled(ctx, s, taken)
	}
	return res, back, err
}

// handedBack reports whether the agent handed a message back to be sent
// again (not cancelled by the user).
func handedBack(back runtime.QueueState) bool {
	return back == runtime.QueueDiscarded || back == runtime.QueueRefused
}

// keepAtHead moves a queued entry the agent did not take to the head of the
// queue and, with a notice text, tells the user.
func (e *Env) keepAtHead(ctx context.Context, s *rtSession, id, notice string) {
	e.mu.Lock()
	i := queueIndexLocked(s, id)
	if i < 0 {
		e.mu.Unlock()
		return
	}
	// Sent now and not taken: it waits like a steer, behind those waiting;
	// one already among the steers at the head keeps its place.
	inRun := s.queue[i].Steer && steersAtHeadLocked(s, "") > i
	s.queue[i].Steer = true
	to := steersAtHeadLocked(s, id)
	if inRun {
		to = i
	}
	moved := i != to
	if moved {
		q := s.queue[i]
		s.queue = slices.Delete(s.queue, i, i+1)
		s.queue = slices.Insert(s.queue, to, q)
	}
	e.mu.Unlock()
	if err := e.persistQueue(s); err != nil {
		e.log.Warn("cannot save the after-turn queue", "session", s.id, "err", err)
	}
	if moved {
		e.announceQueue(ctx, s)
	}
	if notice != "" {
		e.notifyQueue(ctx, s, notice, false)
	}
	e.reportSessions(ctx)
	e.kickDrain(s)
}

// requeueHandBack puts a steer the agent handed back at the head of the
// queue, behind the steers already waiting there (so hand-backs keep the
// order they come in), and with a notice text tells the user.
func (e *Env) requeueHandBack(ctx context.Context, s *rtSession, q queuedMsg, notice string) error {
	added, err := e.enqueue(ctx, s, q, true)
	if err != nil {
		return err
	}
	if added && notice != "" {
		e.notifyQueue(ctx, s, notice, false)
	}
	e.kickDrain(s)
	return nil
}

// steerRefusedText explains a steer the adapter refused unwritten.
func steerRefusedText(text string) string {
	if strings.HasPrefix(strings.TrimSpace(text), "/") {
		return msgQueueSlashQueued
	}
	return msgQueueSteerQueued
}

// requeueUntakenSteer handles a steer the agent reported it never consumed.
// Discarded or refused, it goes back to the head of the queue so the user's
// words are not lost. Cancelled means the user cancelled it (an interrupt,
// a clear): it is not sent again, and the conversation says so.
func (e *Env) requeueUntakenSteer(ctx context.Context, s *rtSession, ev runtime.QueueEvent) {
	if ev.When != "" && ev.When != runtime.WhenSteer {
		return
	}
	text, atts := visibleUserPrompt(ev.Text), ev.Attachments
	switch ev.State {
	case runtime.QueueDiscarded, runtime.QueueRefused:
	case runtime.QueueStarted, runtime.QueueCompleted:
		// The agent read it: it will not come back.
		e.takeLateSteer(ctx, s, ev.ClientMsgID)
		e.forgetSteer(s, ev.ClientMsgID)
		return
	case runtime.QueueCancelled:
		if ev.ClientMsgID == "" {
			// An item the agent or an extension queued itself (Pi's settle
			// clear): not the user's words, so no notice; its queue item
			// above already ends it.
			return
		}
		sent, _ := e.takeSentSteer(s, ev.ClientMsgID)
		e.noteHandedBackInFlight(s, ev)
		if strings.TrimSpace(sent.Text) != "" {
			text = sent.Text
		}
		if text := strings.TrimSpace(text); text != "" {
			e.notifyQueue(ctx, s, msgQueueSteerCancelled+"「"+queuePreview(text)+"」", false)
		}
		return
	default:
		return
	}
	// Only a steer this RuntimeEnv wrote goes back; anything else is an
	// item the agent or an extension queued itself.
	sent, ok := e.peekSentSteer(s, ev.ClientMsgID)
	if !ok {
		e.log.Info("agent dropped a queued item that is not a steer it was sent; not resending it",
			"session", s.id, "state", ev.State, "has_client_msg_id", ev.ClientMsgID != "")
		return
	}
	if e.noteHandedBackInFlight(s, ev) {
		// Still in the queue file: its Send settles it.
		e.takeSentSteer(s, ev.ClientMsgID)
		return
	}
	if e.holdWhileSettling(s, ev) {
		return // handled again once its send has told the hub it left
	}
	if strings.TrimSpace(sent.Text) != "" || len(sent.Attachments) > 0 {
		// The words it was sent with, whole: an adapter may hand it back
		// without them, or cut (one restored from its checkpoint).
		text, atts = sent.Text, sent.Attachments
	}
	e.mu.Lock()
	gone := s.closed || s.removed || s.ending || e.shuttingDown
	e.mu.Unlock()
	if gone || (strings.TrimSpace(text) == "" && len(atts) == 0) {
		e.takeSentSteer(s, ev.ClientMsgID)
		return
	}
	// The id is forgotten only once the words are safe in the queue file:
	// a crash in between leaves the id, and the replayed hand-back queues
	// it (once: enqueue goes by ClientMsgID, and a start drops the ids of
	// entries already queued).
	q := queuedMsg{ClientMsgID: ev.ClientMsgID, Text: text, Attachments: slices.Clone(atts)}
	if err := e.requeueHandBack(ctx, s, q, msgQueueSteerDropped); err != nil {
		e.log.Warn("cannot queue a steer the agent did not take; keeping it for a replay", "session", s.id, "err", err)
		return
	}
	e.takeSentSteer(s, ev.ClientMsgID)
}

// takeLateSteer handles the agent showing it read a steer it had handed
// back (Pi may report QueueStarted after its Discarded): the later word
// counts. A hand-back still held (settling) is dropped; an entry queued
// again for it leaves the queue, and the user is told it will not go
// again. An entry being sent is left to its send.
func (e *Env) takeLateSteer(ctx context.Context, s *rtSession, id string) {
	if id == "" {
		return
	}
	e.mu.Lock()
	if ev, held := s.settling[id]; held {
		if ev != nil {
			s.settling[id] = nil // its hand-back is void: nothing was said yet
		}
		e.mu.Unlock()
		return
	}
	i := queueIndexLocked(s, id)
	if i < 0 || !s.queue[i].Steer || id == s.steerInFlight ||
		(s.queue[i].State != "" && s.queue[i].State != queueStateQueued) {
		e.mu.Unlock()
		return
	}
	q, _ := takeQueuedLocked(s, id)
	e.mu.Unlock()
	e.log.Info("agent took a steer it had handed back; dropping it from the queue", "session", s.id)
	e.finishDequeue(ctx, s, q)
	e.notifyQueue(ctx, s, msgQueueSteerTakenLate, false)
	e.reportSessions(ctx)
}

// noteHandedBackInFlight records the agent's word on a steer from the queue
// whose Send is still under way: steerQueued settles it once Send returns,
// as the entry is still in the queue. It reports whether ev was that steer.
func (e *Env) noteHandedBackInFlight(s *rtSession, ev runtime.QueueEvent) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if ev.ClientMsgID == "" || s.steerInFlight != ev.ClientMsgID {
		return false
	}
	s.steerHandedBack = ev.State
	return true
}

// heldHandBackLocked reports whether a hand-back waits in s.settling.
func heldHandBackLocked(s *rtSession) bool {
	for _, ev := range s.settling {
		if ev != nil {
			return true
		}
	}
	return false
}

// holdWhileSettling keeps a hand-back of an entry whose send is settling
// (takeSettledLocked) for finishSettled, and reports whether it did.
func (e *Env) holdWhileSettling(s *rtSession, ev runtime.QueueEvent) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if _, ok := s.settling[ev.ClientMsgID]; !ok || ev.ClientMsgID == "" {
		return false
	}
	s.settling[ev.ClientMsgID] = &ev
	return true
}

// cancelQueue drops every queued message of a session that is ending and
// says which ones were not sent.
func (e *Env) cancelQueue(ctx context.Context, s *rtSession) {
	e.mu.Lock()
	taken := slices.Clone(s.queue)
	s.queue = nil
	key := s.key
	e.mu.Unlock()
	if len(taken) == 0 {
		return
	}
	s.queueMu.Lock()
	if err := saveSessionQueue(e.stateDir, key, nil); err != nil {
		e.log.Warn("cannot save the after-turn queue", "session", s.id, "err", err)
	}
	s.queueMu.Unlock()
	now := e.now()
	items := make([]*pb.Item, 0, len(taken)+1)
	names := make([]string, 0, len(taken))
	for _, q := range taken {
		items = append(items, queueMarkerItem("queue_take", q, now))
		names = append(names, "「"+queuePreview(queueDisplayText(q))+"」")
	}
	items = append(items, queueNoticeItem(msgQueueCancelled+strings.Join(names, "、"), false, now))
	e.emitItems(ctx, s, items, nil, nil, false, false)
}

// queuePreview is the first line of a message, at most 30 characters.
func queuePreview(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i] + "…"
	}
	if r := []rune(s); len(r) > 30 {
		return string(r[:30]) + "…"
	}
	return s
}

// What the turns say about a head left "sending" (headVerdictLocked).
const (
	headNotTaken = iota
	headTaken
	// headUnsure: the turns were reloaded since the mark (fewer now, or
	// another turn where its last one was) and none that may come after the
	// mark matches; the agent may have it.
	headUnsure
)

// headVerdictLocked says whether turns.jsonl shows the queue head taken: a
// turn with its ClientMsgID or, for an agent whose TurnStarted carries none,
// one recorded after the head was marked "sending" with its words (not a
// replay of an earlier turn); or, after a reload, whether that is unsure.
func headVerdictLocked(s *rtSession) (queuedMsg, int) {
	head := s.queue[0]
	if slices.ContainsFunc(s.turns, func(t recordedTurn) bool {
		return t.ClientMsgID != "" && t.ClientMsgID == head.ClientMsgID
	}) {
		return head, headTaken
	}
	if head.TurnsAtSend == nil || *head.TurnsAtSend < 0 {
		return head, headNotTaken
	}
	probes := []recordedTurn{makeRecordedTurn("", "", head.Text)}
	if head.SentText != "" {
		probes = append(probes, makeRecordedTurn("", "", head.SentText))
	}
	// A pending system prompt joined in front (joinPendingPrompt), also
	// for an entry saved without SentText.
	joined := promptSeparator + strings.TrimSpace(head.Text)
	matches := func(t recordedTurn) bool {
		if !t.isTruncated() && strings.TrimSpace(head.Text) != "" && strings.HasSuffix(t.Prompt, joined) {
			return true
		}
		return slices.ContainsFunc(probes, t.matchesPrompt)
	}
	from := *head.TurnsAtSend
	untagged := func(t recordedTurn) bool { return t.ClientMsgID == "" && matches(t) }
	switch {
	case from > len(s.turns):
		// Fewer turns than at the mark: they were reloaded, and the count
		// no longer tells the turns after it. Its words decide; with none
		// to show for it, it may still have reached the agent.
		if slices.ContainsFunc(s.turns, untagged) {
			return head, headTaken
		}
		return head, headUnsure
	case head.LastTurnAtSend != "" && from > 0 && s.turns[from-1].TurnID != head.LastTurnAtSend:
		// Another turn where its last one was (a reload): one after that
		// place with its words is the head's. The turn in that place may be
		// the head's (the mark's last rewound away) or the mark's last
		// under a new id (a reload that renamed every turn) with the same
		// words, an earlier message: it cannot tell, so neither can this.
		// With none, it may still have reached the agent. (An entry saved
		// without LastTurnAtSend goes by the count, as it did.)
		if slices.ContainsFunc(s.turns[from:], untagged) {
			return head, headTaken
		}
		return head, headUnsure
	}
	older := make(map[string]bool, from)
	for _, t := range s.turns[:from] {
		if t.TurnID != "" {
			older[t.TurnID] = true
		}
	}
	if slices.ContainsFunc(s.turns[from:], func(t recordedTurn) bool {
		return t.ClientMsgID == "" && !older[t.TurnID] && matches(t)
	}) {
		return head, headTaken
	}
	return head, headNotTaken
}

// reconcileQueueOnStart resolves a head left "sending" by a crash: the agent
// already took it when turns.jsonl has a turn with its ClientMsgID. With a
// live holder, the replayed frames get queueVerifyGrace to show that turn
// first; otherwise the head is queued again for the next drain.
func (e *Env) reconcileQueueOnStart(ctx context.Context, s *rtSession) {
	e.mu.Lock()
	if len(s.queue) == 0 || s.queue[0].State != queueStateSending {
		e.mu.Unlock()
		return
	}
	head, verdict := headVerdictLocked(s)
	taken := verdict == headTaken
	live := s.runner != nil
	if !taken && live {
		s.queueVerifying = true
	}
	e.mu.Unlock()
	switch {
	case taken:
		e.log.Info("queued message was taken before restart; dropping it from the queue", "session", s.id)
		e.dequeue(ctx, s, head.ClientMsgID)
	case live:
		e.log.Info("queued message was being sent at restart; waiting for the holder's replay", "session", s.id)
		e.mu.Lock()
		if e.shuttingDown {
			e.mu.Unlock()
			return
		}
		e.wg.Add(1)
		e.mu.Unlock()
		grace := time.Duration(queueVerifyGrace.Load())
		go func() {
			defer e.wg.Done()
			t := time.NewTimer(grace)
			defer t.Stop()
			select {
			case <-t.C:
			case <-e.shutdownCh:
				return
			}
			e.finishQueueVerify(context.Background(), s)
		}()
	case verdict == headUnsure:
		e.log.Warn("queued message may have reached the agent; asking the user", "session", s.id)
		e.failQueueHead(ctx, s, head, msgQueueUnknownSent, msgQueueUnknownNotice)
	default:
		e.log.Info("queued message may not have reached the agent before restart; sending it again", "session", s.id)
		if err := e.setQueueState(s, head.ClientMsgID, queueStateQueued, ""); err != nil {
			e.log.Warn("cannot save the after-turn queue", "session", s.id, "err", err)
		}
	}
}

// verifyQueueAfterReattach runs after a reconnect to a surviving holder:
// a head left "sending" waits for the replay as on restart; any other
// pending head is tried once queueVerifyGrace has let the replay in (no
// TurnEnded may come again: the one that kicked the drain may have been
// acked before the transport dropped).
func (e *Env) verifyQueueAfterReattach(ctx context.Context, s *rtSession) {
	e.reconcileQueueOnStart(ctx, s)
	e.mu.Lock()
	wait := queuePendingLocked(s) && !s.queueVerifying && !e.shuttingDown
	if wait {
		e.wg.Add(1)
	}
	e.mu.Unlock()
	if !wait {
		return
	}
	grace := time.Duration(queueVerifyGrace.Load())
	go func() {
		defer e.wg.Done()
		t := time.NewTimer(grace)
		defer t.Stop()
		select {
		case <-t.C:
		case <-e.shutdownCh:
			return
		}
		e.kickDrain(s)
	}()
}

// finishQueueVerify ends the wait for a replayed turn: a head still marked
// "sending" whose turn did not show up is queued again and the drain runs.
func (e *Env) finishQueueVerify(ctx context.Context, s *rtSession) {
	e.mu.Lock()
	var head queuedMsg
	var sending bool
	verdict := headNotTaken
	if len(s.queue) > 0 && s.queue[0].State == queueStateSending {
		sending = true
		head, verdict = headVerdictLocked(s)
	}
	e.mu.Unlock()
	switch {
	case sending && verdict == headTaken:
		e.dequeue(ctx, s, head.ClientMsgID)
	case sending && verdict == headUnsure:
		e.log.Warn("queued message may have reached the agent; asking the user", "session", s.id)
		e.failQueueHead(ctx, s, head, msgQueueUnknownSent, msgQueueUnknownNotice)
	case sending:
		e.log.Info("queued message did not reach the agent before restart; sending it again", "session", s.id)
		if err := e.setQueueState(s, head.ClientMsgID, queueStateQueued, ""); err != nil {
			e.log.Warn("cannot save the after-turn queue", "session", s.id, "err", err)
		}
	}
	e.mu.Lock()
	s.queueVerifying = false
	e.mu.Unlock()
	if !sending || verdict != headUnsure {
		e.reportSessions(ctx)
	}
	e.kickDrain(s)
}

// maxSentSteers bounds how many steers a session remembers, and
// maxSentSteerBytes the text they keep all together.
const (
	maxSentSteers     = 256
	maxSentSteerBytes = 1 << 20
)

// sentSteer is a steer this RuntimeEnv wrote: when, and what it said, so
// one handed back without its text (an adapter that restored it on Attach
// keeps none) still goes back to the queue whole.
type sentSteer struct {
	At          time.Time            `json:"at"`
	Text        string               `json:"text,omitempty"`
	Attachments []runtime.Attachment `json:"attachments,omitempty"`
}

// The steers are kept in the SessionRecord (SentSteers), so a steer
// written before a restart and handed back after it still goes back to the
// queue. A new one is written before the steer, and a taken one before the
// requeue it leads to: a replayed hand-back then finds it gone.

// noteSteerSent remembers a steer this RuntimeEnv is about to write (text
// as the user wrote it) and saves it before the write.
func (e *Env) noteSteerSent(s *rtSession, id, text string, atts []runtime.Attachment) {
	if e.rememberSteer(s, id, text, atts) {
		e.saveSentSteers(s)
	}
}

// rememberSteer is noteSteerSent in memory only (a turn-starting
// send, saved only if it turns out Steered). It reports whether it noted.
func (e *Env) rememberSteer(s *rtSession, id, text string, atts []runtime.Attachment) bool {
	if id == "" {
		return false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if s.sentSteers == nil {
		s.sentSteers = map[string]sentSteer{}
	}
	s.sentSteers[id] = sentSteer{At: e.now(), Text: text, Attachments: slices.Clone(atts)}
	capSentSteersLocked(s.sentSteers)
	return true
}

// saveSentSteers writes the session record now (with sentSteers).
func (e *Env) saveSentSteers(s *rtSession) {
	e.mu.Lock()
	st := e.buildDurableStateLocked(s)
	e.mu.Unlock()
	e.persistSessionState(s, st)
}

// splitSentSteers parts the kept steers into those with their words and
// those kept by id only, as the session record holds them.
func splitSentSteers(m map[string]sentSteer) (words map[string]sentSteer, ids map[string]time.Time) {
	for id, v := range m {
		if v.Text == "" && len(v.Attachments) == 0 {
			if ids == nil {
				ids = map[string]time.Time{}
			}
			ids[id] = v.At
			continue
		}
		if words == nil {
			words = map[string]sentSteer{}
		}
		words[id] = v
	}
	return words, ids
}

// dropSteerWordsLocked keeps the steers still remembered at a turn end by
// id only: the turn read them (an agent that says nothing of a steer it
// read, as ACP's, or Pi's before its QueueStarted) or hands them back with
// their words. The one being sent now, or settling, keeps them.
func dropSteerWordsLocked(s *rtSession) {
	for id, v := range s.sentSteers {
		if _, held := s.settling[id]; held || id == s.steerInFlight || (v.Text == "" && len(v.Attachments) == 0) {
			continue
		}
		s.sentSteers[id] = sentSteer{At: v.At}
		s.urgentPersist = true
	}
}

// steerSize is what a kept steer weighs against maxSentSteerBytes: its
// text and its attachments' names and paths.
func steerSize(v sentSteer) int {
	n := len(v.Text)
	for _, a := range v.Attachments {
		n += len(a.BlobID) + len(a.Name) + len(a.Mime) + len(a.Path) + 32
	}
	return n
}

// capSentSteersLocked drops the oldest steers beyond maxSentSteers, or
// while they weigh more than maxSentSteerBytes (steerSize; the newest one
// stays).
func capSentSteersLocked(m map[string]sentSteer) {
	size := 0
	for _, v := range m {
		size += steerSize(v)
	}
	for len(m) > maxSentSteers || (size > maxSentSteerBytes && len(m) > 1) {
		var oldest string
		var at time.Time
		for k, v := range m {
			if oldest == "" || v.At.Before(at) || (v.At.Equal(at) && k < oldest) {
				oldest, at = k, v.At
			}
		}
		size -= steerSize(m[oldest])
		delete(m, oldest)
	}
}

// forgetSteer drops a steer that was not written or has ended. The record
// follows with the next save.
func (e *Env) forgetSteer(s *rtSession, id string) {
	if id == "" {
		return
	}
	e.mu.Lock()
	if _, ok := s.sentSteers[id]; ok {
		delete(s.sentSteers, id)
		s.urgentPersist = true
	}
	e.mu.Unlock()
}

// peekSentSteer is takeSentSteer without forgetting it.
func (e *Env) peekSentSteer(s *rtSession, id string) (sentSteer, bool) {
	if id == "" {
		return sentSteer{}, false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	v, ok := s.sentSteers[id]
	return v, ok
}

// takeSentSteer reports whether id is a steer this RuntimeEnv wrote, with
// what it said, and forgets it, saved at once: a steer is handed back at
// most once, a replayed hand-back included.
func (e *Env) takeSentSteer(s *rtSession, id string) (sentSteer, bool) {
	if id == "" {
		return sentSteer{}, false
	}
	e.mu.Lock()
	v, ok := s.sentSteers[id]
	if !ok {
		e.mu.Unlock()
		return sentSteer{}, false
	}
	delete(s.sentSteers, id)
	st := e.buildDurableStateLocked(s)
	e.mu.Unlock()
	e.persistSessionState(s, st)
	return v, true
}
