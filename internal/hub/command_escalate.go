package hub

import (
	"database/sql"
	"fmt"
	"slices"
	"strings"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"google.golang.org/protobuf/proto"
)

func (h *Hub) commandEscalate(caller, id string, op *pb.TeamEscalate) (*pb.TeamReply, error) {
	rep, err := h.executeCommand("escalate", caller, id, func(t *transition) error {
		text := strings.TrimSpace(op.Text)
		c := h.sessions[caller]
		if c == nil {
			return errNotFound("caller")
		}
		now := h.now()
		up := h.escalationParentLocked(c)
		// Do not acknowledge a question that recordWorker would skip or void.
		// Admission and the event write both hold the hub mutex.
		if c.sum.Role == pb.SessionRole_SESSION_ROLE_WORKER && c.sum.Parent != nil {
			if c.sum.TakenOver {
				return forbiddenf("the user has taken over this Worker")
			}
			if wakeParentClosed(up) {
				return invalidf("the parent Leader has ended")
			}
			var stopped bool
			if err := h.store.db.QueryRow("SELECT EXISTS(SELECT 1 FROM worker_stops WHERE parent=?)", sessionKey(c.sum.Parent)).Scan(&stopped); err != nil {
				return err
			}
			if stopped {
				return invalidf("the parent Leader has stopped")
			}
		}
		name := memberName(c.sum)
		files := mergeFiles(op.Attachments, h.sharedNowLocked(c, now))
		before, relay := proto.CloneOf(c.sum), slices.Clone(h.team.relay[caller])
		t.undo = func() { c.sum = before; h.team.relay[caller] = relay }
		if op.InteractionId != "" {
			it := h.ixs[op.InteractionId]
			if it == nil || it.ix.State != pb.InteractionState_INTERACTION_STATE_PENDING {
				return errNotFound("open card")
			}
			ws := h.sessions[sessionKey(it.ix.Session)]
			if ws == nil || !h.descendantLocked(caller, ws) {
				return forbiddenf("that card is not from your team")
			}
			if err := h.teamControlLocked(caller, ws); err != nil {
				return err
			}
			old := proto.CloneOf(it.ix)
			undo := t.undo
			t.undo = func() { undo(); it.ix = old }
			if up != nil {
				it.ix.HandledBy = cloneRef(up.sum.Ref)
				t.objects = []proto.Message{it.ix}
				t.after = func() {
					if len(files) > 0 {
						h.relayLocked(sessionKey(up.sum.Ref), c.sum.Ref, files)
					}
				}
				t.teamReply(&pb.TeamReply{Message: "passed the card to " + memberName(up.sum)})
			} else {
				if text != "" {
					text = fmt.Sprintf("%s 求助：%s", name, text)
				}
				t.objects = h.passUpLocked(it.ix, c.sum.Ref, text, now)
				if c.sum.Escalation != nil {
					h.withFilesLocked(c, c.sum.Escalation, files, func(from string) bool {
						return from == sessionKey(it.ix.Session) || from == sessionKey(ws.sum.GetParent())
					})
				}
				t.teamReply(&pb.TeamReply{Message: "passed the card to the user"})
			}
			return nil
		}
		if text == "" {
			return invalidf("what is the question?")
		}
		if up != nil {
			ref := cloneRef(up.sum.Ref)
			var with string
			if len(files) > 0 {
				with = fmt.Sprintf("附件：%s，转给用户时会自动带上。", fileNames(files))
			}
			msg := fmt.Sprintf("%s %s 求助：%s%s（回答用 bonfire team send %s …）", titleWord(roleName(c.sum.Role)), name, text, with, c.sum.Ref.SessionId)
			if c.sum.Role == pb.SessionRole_SESSION_ROLE_WORKER {
				t.write = func(tx *sql.Tx) error {
					return h.recordWorker(tx, c.sum, "ask/"+t.ID, workerNeeds, now.UnixMilli(), msg, "")
				}
				t.teamReply(&pb.TeamReply{Message: "asked " + memberName(up.sum)})
				t.after = func() {
					if len(files) > 0 {
						h.relayLocked(sessionKey(ref), c.sum.Ref, files)
					}
					h.dispatchLocked()
				}
				return nil
			}
			if err := h.queueMessageLocked(t, &pb.SendMessage{Session: ref, Text: msg}, effectPlan{Team: true, Message: "asked " + memberName(up.sum)}); err != nil {
				return err
			}
			if len(files) > 0 {
				t.after = func() { h.relayLocked(sessionKey(ref), c.sum.Ref, files) }
			}
			return nil
		}
		question := &pb.Escalation{Text: text, From: cloneRef(c.sum.Ref), AtMs: now.UnixMilli()}
		if h.withFilesLocked(c, question, files, func(string) bool { return true }) {
			question.From = cloneRef(question.FilesFrom)
		}
		c.sum.Escalation = question
		t.objects = []proto.Message{c.sum}
		t.teamReply(&pb.TeamReply{Message: "asked the user"})
		return nil
	})
	return rep.GetTeamReply(), err
}
