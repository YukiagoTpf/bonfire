package pi

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// Late native anchors (contract v4).
//
// Pi reports no entry ids while a turn runs: message events carry the message,
// not the session entry it becomes. Once Pi settles a turn, every entry of it is
// in the session (Pi appends an entry in the same step that emits its
// message_end), so the runner asks for the entries after a cursor
// (get_entries{since}) and walks from Pi's leaf back along parentId to the
// cursor. The turn's anchor is its first user entry; a turn an extension opened
// without one is anchored at its first entry (the extension's custom message, else
// its first message).
//
// The TurnEndedEvent carries the anchor, so it waits for the answer; every stdout
// line that arrives meanwhile is held back and processed after it, in order, so
// the next turn never starts before this one ends.
//
// The next cursor is not simply Pi's leaf: a prompt Pi deferred past
// agent_settled, or a run an extension started then, can already have written
// entries by the time get_entries is answered. Pi appends an entry in the same
// step that emits its message_end, so those entries are exactly the ones whose
// message events are among the held lines: the last m message entries on the
// walk belong to what comes next, and the cursor stops right before them. (A
// run an extension started begins with a custom message, so counting user
// entries alone would miss it.) When the count does not fit the walk, the turn's
// k reported user messages decide instead: a (k+1)th user entry begins the next
// turn.
//
// When Pi no longer knows the cursor ("Entry not found": the session was switched
// or rewritten under the runner) the whole session is read and the turn's own user
// messages are taken to be the last k on the leaf's branch. A Pi without
// get_entries, or one that does not answer within anchorTimeout, ends the turn
// without an anchor.

// anchorTimeout bounds the wait for a get_entries answer. Pi answers it
// synchronously; this only covers a lost write or a hung process.
const anchorTimeout = 10 * time.Second

// settleWithAnchor ends t once its native anchor is known. It runs in the read
// loop with frameMu held.
func (r *Runner) settleWithAnchor(t *turnState, status runtime.TurnStatus, apiErr *runtime.APIError) {
	r.closeTurn(t)
	r.mu.Lock()
	if r.noEntries || r.closed || r.sawExit {
		// No lookup possible (an older Pi, or the process is gone).
		r.mu.Unlock()
		r.emitTurnEnded(t, status, apiErr, "")
		return
	}
	r.settling = &settlingTurn{Turn: t, Status: status, Err: apiErr}
	r.mu.Unlock()
	r.lookupAnchorLocked()
}

// lookupAnchorLocked writes the get_entries command for the settling turn. The
// caller holds frameMu. The write happens off the read loop: its answer is read
// by the read loop.
func (r *Runner) lookupAnchorLocked() {
	r.mu.Lock()
	s := r.settling
	if s == nil || r.closed {
		r.mu.Unlock()
		return
	}
	r.nextCmdID++
	id := r.cmdIDLocked(r.nextCmdID)
	s.Cmd = id
	args := map[string]any{}
	if r.cursorOK && r.cursor != "" && !s.Full {
		args["since"] = r.cursor
	}
	if !r.cursorOK {
		s.Full = true
	}
	done := make(chan struct{})
	s.done = done
	r.mu.Unlock()
	payload, err := command(id, cmdGetEntries, args)
	if err != nil {
		r.releaseSettling("", "", false)
		return
	}
	go r.writeLookup(id, payload, done)
}

// writeLookup writes one lookup and gives it up after anchorTimeout, ending the
// turn without an anchor if it is still the lookup in flight.
func (r *Runner) writeLookup(id string, payload []byte, done chan struct{}) {
	ctx, cancel := context.WithTimeout(context.Background(), anchorTimeout)
	defer cancel()
	// A failed write is usually the holder detaching (a daemon restart): the turn
	// then stays unsettled in the checkpoint and the attached runner asks again.
	// So a failure, like a missing answer, only ends the turn without an anchor
	// once anchorTimeout passed while this runner kept reading.
	r.writeMu.Lock()
	_ = r.tr.Write(ctx, payload)
	r.writeMu.Unlock()
	select {
	case <-done:
		return
	case <-r.readDone:
		return
	case <-ctx.Done():
	}
	r.frameMu.Lock()
	r.mu.Lock()
	live := r.settling != nil && r.settling.Cmd == id && !r.closed
	r.mu.Unlock()
	if live {
		r.releaseSettling("", "", false)
		r.emitCheckpoint()
	}
	r.frameMu.Unlock()
}

// holdLine applies the lookup's answer or holds a line back while a turn waits
// for its anchor. It reports whether the line was taken care of. The caller holds
// frameMu.
func (r *Runner) holdLine(line []byte) bool {
	r.mu.Lock()
	s := r.settling
	if s == nil {
		r.mu.Unlock()
		return false
	}
	cmd := s.Cmd
	r.mu.Unlock()
	var head struct {
		Type string `json:"type"`
		ID   string `json:"id"`
	}
	if json.Unmarshal(line, &head) == nil && head.Type == "response" && head.ID != "" && head.ID == cmd {
		var resp responseMsg
		if err := json.Unmarshal(line, &resp); err == nil {
			r.anchorAnswered(resp)
			return true
		}
	}
	r.mu.Lock()
	r.held = append(r.held, append([]byte(nil), line...))
	r.mu.Unlock()
	return true
}

// anchorAnswered applies the get_entries answer. The caller holds frameMu.
func (r *Runner) anchorAnswered(resp responseMsg) {
	r.mu.Lock()
	s := r.settling
	if s == nil {
		r.mu.Unlock()
		return
	}
	full := s.Full
	since := r.cursor
	k := s.Turn.UserCount
	m := heldMessages(r.held)
	r.mu.Unlock()
	if !resp.Success {
		switch {
		case strings.HasPrefix(resp.Error, "Entry not found") && !full:
			// Pi no longer has the cursor entry: read the whole session instead.
			r.mu.Lock()
			s.Full = true
			r.mu.Unlock()
			r.lookupAnchorLocked()
			return
		case strings.HasPrefix(resp.Error, "Unknown command"):
			// An older Pi: no anchors at all, and no more lookups.
			r.mu.Lock()
			r.noEntries = true
			r.mu.Unlock()
		}
		r.releaseSettling("", "", false)
		return
	}
	var data struct {
		Entries []sessionEntry `json:"entries"`
		LeafID  string         `json:"leafId"`
	}
	if err := json.Unmarshal(resp.Data, &data); err != nil {
		r.releaseSettling("", "", false)
		return
	}
	anchor, next, ok := anchorFrom(data.Entries, data.LeafID, since, full, k, m)
	r.releaseSettling(anchor, next, ok)
}

// heldMessages counts the session entries the held lines report: every message
// Pi persisted (message_end of a user, assistant, tool result, custom or system
// message) and every message entry it appended without message events.
func heldMessages(held [][]byte) int {
	n := 0
	for _, line := range held {
		var rec struct {
			Type    string `json:"type"`
			Message struct {
				Role string `json:"role"`
			} `json:"message"`
			Entry struct {
				Type string `json:"type"`
			} `json:"entry"`
		}
		if json.Unmarshal(line, &rec) != nil {
			continue
		}
		switch rec.Type {
		case evtMessageEnd:
			switch rec.Message.Role {
			case "user", "assistant", "toolResult", "custom", "system":
				n++
			}
		case evtEntryAppended:
			if rec.Entry.Type == "message" || rec.Entry.Type == "custom_message" {
				n++
			}
		}
	}
	return n
}

// releaseSettling ends the settling turn with anchor, moves the cursor, reports
// the queue items Pi took meanwhile and then processes the held lines in order
// (one of them may start the next wait). The caller holds frameMu.
func (r *Runner) releaseSettling(anchor, cursor string, cursorOK bool) {
	r.mu.Lock()
	s := r.settling
	if s == nil {
		r.mu.Unlock()
		return
	}
	r.settling = nil
	r.cursor, r.cursorOK = cursor, cursorOK
	if anchor != "" && cursorOK && cursor != "" {
		// The next cursor is this turn's last entry: everything after it belongs to
		// what came next.
		r.noteTurnEndLocked(anchor, cursor)
	}
	held := r.held
	r.held = nil
	if s.done != nil {
		close(s.done)
	}
	r.mu.Unlock()
	r.emitTurnEnded(s.Turn, s.Status, s.Err, anchor)
	for _, item := range s.Takes {
		r.takeItem(item)
	}
	for _, line := range held {
		r.handleLine(line)
	}
}

// maxTurnEnds bounds the turn ends kept for Fork; older turns fall back to the
// boundaries read off the file.
const maxTurnEnds = 200

// turnBound is the last session entry of the turn anchored at Anchor.
type turnBound struct {
	Anchor string `json:"anchor"`
	Last   string `json:"last"`
}

// noteTurnEndLocked records where the turn anchored at anchor ended. The caller
// holds r.mu.
func (r *Runner) noteTurnEndLocked(anchor, last string) {
	r.turnEnds = slices.DeleteFunc(r.turnEnds, func(e turnBound) bool { return e.Anchor == anchor })
	r.turnEnds = append(r.turnEnds, turnBound{Anchor: anchor, Last: last})
	if n := len(r.turnEnds) - maxTurnEnds; n > 0 {
		r.turnEnds = append([]turnBound(nil), r.turnEnds[n:]...)
	}
}

// turnEndOf returns the recorded last entry of the turn anchored at anchor.
func (r *Runner) turnEndOf(anchor string) (string, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := len(r.turnEnds) - 1; i >= 0; i-- {
		if r.turnEnds[i].Anchor == anchor {
			return r.turnEnds[i].Last, true
		}
	}
	return "", false
}

// anchorFrom finds a settled turn's anchor in a get_entries answer and the cursor
// for the next turn. entries are Pi's entries after since (all of them when full),
// leaf is Pi's leaf, k is how many user messages the turn reported and m how many
// message entries Pi wrote after it (their events are still held). ok is false
// when the next cursor is unknown.
func anchorFrom(entries []sessionEntry, leaf, since string, full bool, k, m int) (anchor, next string, ok bool) {
	byID := make(map[string]sessionEntry, len(entries))
	for _, e := range entries {
		if e.ID != "" {
			byID[e.ID] = e
		}
	}
	var chain []sessionEntry
	reached := false
	id := leaf
	for id != "" && len(chain) <= len(entries) {
		if !full && id == since {
			reached = true
			break
		}
		e, found := byID[id]
		if !found {
			break
		}
		chain = append(chain, e)
		id = e.ParentID
	}
	if full || (id == "" && since == "") {
		// The whole session was read (or the cursor is the session's start): the
		// walk covers the turn whatever it ends on.
		reached = true
	}
	for i, j := 0, len(chain)-1; i < j; i, j = i+1, j-1 {
		chain[i], chain[j] = chain[j], chain[i]
	}
	// What came after the turn: the last m message entries. Whatever decides the
	// anchor, the next cursor stops before them, or the next turn walks from its
	// own leaf and misses its first entries.
	end := len(chain)
	var msgs []int
	for i, e := range chain {
		if e.Type == "message" || e.Type == "custom_message" {
			msgs = append(msgs, i)
		}
	}
	fits := m <= len(msgs)
	if m > 0 && fits {
		end = msgs[len(msgs)-m]
	}
	if !reached {
		// The leaf does not descend from the cursor: something moved Pi to another
		// branch meanwhile. No anchor can be told apart; start over from the leaf,
		// short of what came next. When that cannot be told either, the cursor is
		// unknown and the next lookup reads the whole session.
		switch {
		case m == 0:
			return "", leaf, true
		case fits && end > 0:
			return "", chain[end-1].ID, true
		default:
			return "", "", false
		}
	}
	var users []int
	for i, e := range chain[:end] {
		if isUserEntry(e) {
			users = append(users, i)
		}
	}
	if full {
		// Without a cursor the turn's own user messages are the last k before what
		// came after it. The walk starts at the session's first entry, so when
		// everything on it came after the turn the cursor is the session's start.
		next = leaf
		if end < len(chain) {
			next = ""
			if end > 0 {
				next = chain[end-1].ID
			}
		}
		if k == 0 || len(users) < k {
			return "", next, true
		}
		return chain[users[len(users)-k]].ID, next, true
	}
	if !fits && len(users) > k {
		end = users[k]
	}
	next = leaf
	if end < len(chain) {
		next = since
		if end > 0 {
			next = chain[end-1].ID
		}
	}
	if k > 0 {
		if len(users) > 0 && users[0] < end {
			anchor = chain[users[0]].ID
		}
		return anchor, next, true
	}
	// A turn an extension opened without a user message: its first entry, the
	// extension's message if there is one.
	for _, e := range chain[:end] {
		if e.Type == "custom_message" {
			return e.ID, next, true
		}
	}
	for _, e := range chain[:end] {
		if e.Type == "message" && !isEntryRole(e, "bashExecution") {
			return e.ID, next, true
		}
	}
	return "", next, true
}

// isUserEntry reports whether e is a user message entry.
func isUserEntry(e sessionEntry) bool { return isEntryRole(e, "user") }

// isEntryRole reports whether e is a message entry with the given role.
func isEntryRole(e sessionEntry, role string) bool {
	if e.Type != "message" || len(e.Message) == 0 {
		return false
	}
	var msg struct {
		Role string `json:"role"`
	}
	return json.Unmarshal(e.Message, &msg) == nil && msg.Role == role
}

// clipSettling copies a settling turn for a checkpoint, dropping long texts.
func clipSettling(s *settlingTurn) *settlingTurn {
	if s == nil {
		return nil
	}
	cp := *s
	cp.Takes = clipItems(s.Takes)
	return &cp
}
