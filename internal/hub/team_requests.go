package hub

// The rest of TeamRequest (wait, answer, brief, escalate, done, stop) and
// the apps' StopTeam and AskKeeper (docs/protocol.md §5.7, §11.12).

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"google.golang.org/protobuf/proto"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// teamWait holds the request until one of the sessions gets there or the
// time runs out (TeamWait).
func (h *Hub) teamWait(ctx context.Context, caller string, op *pb.TeamWait) (*pb.TeamReply, error) {
	timeout := teamWaitDefault
	if op.TimeoutS > 0 {
		timeout = min(time.Duration(op.TimeoutS)*time.Second, teamWaitMax)
	}
	until := op.Until
	if until == pb.TeamWaitUntil_TEAM_WAIT_UNTIL_UNSPECIFIED {
		until = pb.TeamWaitUntil_TEAM_WAIT_UNTIL_ANY
	}
	h.mu.Lock()
	ss, err := h.membersLocked(caller, op.Sessions)
	if err != nil {
		h.mu.Unlock()
		return nil, err
	}
	var keys []string
	for _, s := range ss {
		keys = append(keys, sessionKey(s.sum.Ref))
	}
	if len(keys) == 0 {
		h.mu.Unlock()
		return &pb.TeamReply{Message: "no team members to wait for"}, nil
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		if r := h.waitHitsLocked(caller, keys, until); r != nil {
			h.mu.Unlock()
			return r, nil
		}
		ch := h.team.changed
		h.mu.Unlock()
		select {
		case <-ch:
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-timer.C:
			h.mu.Lock()
			r := &pb.TeamReply{TimedOut: true, Message: "still waiting; run wait again to wait on"}
			for _, k := range keys {
				if s := h.sessions[k]; s != nil {
					r.Members = append(r.Members, h.memberLocked(s))
				}
			}
			h.mu.Unlock()
			return r, nil
		}
		h.mu.Lock()
	}
}

// waitHitsLocked returns the members that got where TeamWait waits, and
// remembers them as told; nil: none yet.
func (h *Hub) waitHitsLocked(caller string, keys []string, until pb.TeamWaitUntil) *pb.TeamReply {
	wantDone := until != pb.TeamWaitUntil_TEAM_WAIT_UNTIL_NEEDS
	wantCards := until != pb.TeamWaitUntil_TEAM_WAIT_UNTIL_DONE
	r := &pb.TeamReply{}
	var lines []string
	for _, k := range keys {
		s := h.sessions[k]
		if s == nil {
			continue
		}
		hit := false
		if wantDone {
			tk, ek := caller+"\x00"+k, caller+"\x00"+k+"\x00ended"
			switch {
			case !running(s.sum) && h.team.seenTurn[ek] == 0:
				h.team.seenTurn[ek] = 1
				h.team.seenTurn[tk] = s.sum.LastTurnEndedAtMs
				hit = true
				lines = append(lines, memberName(s.sum)+" ended")
			case s.sum.HostStatus != pb.HostStatus_HOST_STATUS_WORKING && s.sum.LastTurnEndedAtMs > h.team.seenTurn[tk]:
				h.team.seenTurn[tk] = s.sum.LastTurnEndedAtMs
				hit = true
				lines = append(lines, memberName(s.sum)+" finished a turn")
			}
		}
		if wantCards {
			for _, ix := range h.openCardsLocked(k) {
				if ck := caller + "\x00" + ix.Id; !h.team.seenCard[ck] {
					h.team.seenCard[ck] = true
					hit = true
					lines = append(lines, fmt.Sprintf("%s asks: %s (bonfire team answer %s …)", memberName(s.sum), clipTo(plain(cardText(ix)), 200), ix.Id))
				}
			}
		}
		if hit {
			r.Members = append(r.Members, h.memberLocked(s))
		}
	}
	if len(r.Members) == 0 {
		return nil
	}
	r.Message = strings.Join(lines, "\n")
	return r
}

func (h *Hub) teamAnswer(caller string, op *pb.TeamAnswer) (*pb.TeamReply, error) {
	h.mu.Lock()
	it := h.ixs[op.InteractionId]
	if it == nil {
		h.mu.Unlock()
		return nil, errNotFound("card")
	}
	ws := h.sessions[sessionKey(it.ix.Session)]
	if ws == nil || !h.descendantLocked(caller, ws) {
		h.mu.Unlock()
		return nil, forbiddenf("that card is not from your team")
	}
	c := h.sessions[caller].sum
	dev := &Device{ID: "team", Name: titleWord(roleName(c.Role)) + " " + memberName(c)}
	h.mu.Unlock()
	if err := h.resolve(dev, &pb.ResolveInteraction{InteractionId: op.InteractionId, Resolution: op.Resolution}); err != nil {
		return nil, err
	}
	return h.replyAbout(it.ix.Session, "answered %s")
}

func titleWord(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// teamBrief writes the caller's own brief over what it had.
func (h *Hub) teamBrief(caller string, b *pb.Brief) (*pb.TeamReply, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.sessions[caller]
	nb := &pb.Brief{}
	if s.sum.Brief != nil {
		nb = proto.Clone(s.sum.Brief).(*pb.Brief)
	}
	for _, f := range []struct {
		to *string
		v  string
	}{
		{&nb.Goal, b.GetGoal()}, {&nb.Now, b.GetNow()}, {&nb.Outcome, b.GetOutcome()}, {&nb.Ask, b.GetAsk()},
	} {
		if f.v != "" {
			*f.to = strings.TrimSpace(f.v)
		}
	}
	if b.GetKind() != pb.BriefKind_BRIEF_KIND_UNSPECIFIED {
		nb.Kind = b.Kind
	}
	nb.Source, nb.UpdatedAtMs = pb.BriefSource_BRIEF_SOURCE_AGENT, h.now().UnixMilli()
	s.sum.Brief = nb
	h.publishLocked([]proto.Message{s.sum}, nil)
	return &pb.TeamReply{Members: []*pb.TeamMember{h.memberLocked(s)}, Message: "brief updated"}, nil
}

// teamEscalate passes a question, or a worker's card, one level up: to a
// leader's keeper, else to the user.
func (h *Hub) teamEscalate(caller string, op *pb.TeamEscalate) (*pb.TeamReply, error) {
	text := strings.TrimSpace(op.Text)
	h.mu.Lock()
	c := h.sessions[caller]
	now := h.now()
	up := h.liveLocked(c.sum.Parent)
	name := memberName(c.sum)
	if op.InteractionId != "" {
		it := h.ixs[op.InteractionId]
		if it == nil || it.ix.State != pb.InteractionState_INTERACTION_STATE_PENDING {
			h.mu.Unlock()
			return nil, errNotFound("open card")
		}
		if ws := h.sessions[sessionKey(it.ix.Session)]; ws == nil || !h.descendantLocked(caller, ws) {
			h.mu.Unlock()
			return nil, forbiddenf("that card is not from your team")
		}
		if text != "" {
			text = fmt.Sprintf("%s 求助：%s", name, text)
		}
		changed := h.passUpLocked(it.ix, c.sum.Ref, text, now)
		h.publishLocked(changed, nil)
		h.mu.Unlock()
		if up != nil {
			return &pb.TeamReply{Message: "passed the card to " + memberName(up.sum)}, nil
		}
		return &pb.TeamReply{Message: "passed the card to the user"}, nil
	}
	if text == "" {
		h.mu.Unlock()
		return nil, invalidf("what is the question?")
	}
	if up != nil {
		uref := cloneRef(up.sum.Ref)
		upName := memberName(up.sum)
		h.mu.Unlock()
		msg := fmt.Sprintf("%s %s 求助：%s（回答用 bonfire team send %s …）", titleWord(roleName(c.sum.Role)), name, text, c.sum.Ref.SessionId)
		if _, err := h.sendMessage(&pb.SendMessage{Session: uref, Text: msg}); err != nil {
			return nil, err
		}
		return &pb.TeamReply{Message: "asked " + upName}, nil
	}
	c.sum.Escalation = &pb.Escalation{Text: text, From: cloneRef(c.sum.Ref), AtMs: now.UnixMilli()}
	h.publishLocked([]proto.Message{c.sum}, nil)
	h.mu.Unlock()
	return &pb.TeamReply{Message: "asked the user"}, nil
}

// endSession ends a team member and closes its pane.
func (h *Hub) endSession(ref *pb.SessionRef) error {
	_, err := h.forward(ref.GetMachineId(), ref.GetEnvId(), &pb.Envelope{Body: &pb.Envelope_EndSession{EndSession: &pb.EndSession{
		Session: ref, ClosePane: true,
	}}}, callTimeout)
	return err
}

// runningBelowLocked lists the running sessions below one, workers first.
func (h *Hub) runningBelowLocked(pk string) []*pb.SessionRef {
	var out []*pb.SessionRef
	for _, k := range h.descendantsLocked(pk) {
		if s := h.sessions[k]; running(s.sum) {
			out = append(out, cloneRef(s.sum.Ref))
		}
	}
	slices.SortStableFunc(out, func(a, b *pb.SessionRef) int {
		return h.depthLocked(sessionKey(b)) - h.depthLocked(sessionKey(a))
	})
	return out
}

func (h *Hub) depthLocked(skey string) int {
	n := 0
	for s := h.sessions[skey]; s != nil && s.sum.Parent != nil && n < teamDepthMax; n++ {
		s = h.sessions[sessionKey(s.sum.Parent)]
	}
	return n
}

// endAll ends sessions in order; it returns how many ended and the first
// error.
func (h *Hub) endAll(refs []*pb.SessionRef) (int, error) {
	n := 0
	var first error
	for _, r := range refs {
		if err := h.endSession(r); err != nil {
			h.log.Info("ending a team member failed", "session", sessionKey(r), "err", err)
			if first == nil {
				first = err
			}
			continue
		}
		n++
	}
	return n, first
}

// teamDone marks a leader done ("熄火"): its workers end, its outcome goes
// on its brief, and it ends itself once the reply is out.
func (h *Hub) teamDone(caller string, op *pb.TeamDone) (*pb.TeamReply, error) {
	h.mu.Lock()
	c := h.sessions[caller]
	if c.sum.Role != pb.SessionRole_SESSION_ROLE_LEADER {
		h.mu.Unlock()
		return nil, forbiddenf("only a leader is done; a %s goes on", roleName(c.sum.Role))
	}
	below := h.runningBelowLocked(caller)
	now := h.now().UnixMilli()
	c.sum.DoneAtMs, c.sum.Escalation = now, nil
	if out := strings.TrimSpace(op.Outcome); out != "" {
		b := &pb.Brief{}
		if c.sum.Brief != nil {
			b = proto.Clone(c.sum.Brief).(*pb.Brief)
		}
		b.Outcome, b.Source, b.UpdatedAtMs = out, pb.BriefSource_BRIEF_SOURCE_AGENT, now
		c.sum.Brief = b
	}
	h.publishLocked([]proto.Message{c.sum}, nil)
	self := cloneRef(c.sum.Ref)
	h.mu.Unlock()
	n, _ := h.endAll(below)
	go h.endWhenIdle(self)
	return &pb.TeamReply{Message: fmt.Sprintf("done: ended %d of %d team members; this session ends now", n, len(below))}, nil
}

func (h *Hub) teamStop(caller string, op *pb.TeamStop) (*pb.TeamReply, error) {
	h.mu.Lock()
	s, err := h.findMemberLocked(caller, op.Session)
	if err != nil {
		h.mu.Unlock()
		return nil, err
	}
	refs := append(h.runningBelowLocked(sessionKey(s.sum.Ref)), cloneRef(s.sum.Ref))
	name := memberName(s.sum)
	h.mu.Unlock()
	if _, err := h.endAll(refs); err != nil {
		return nil, err
	}
	return &pb.TeamReply{Message: "stopped " + name}, nil
}

// stopTeam ends a leader and its workers for the user ("解散队伍").
func (h *Hub) stopTeam(ref *pb.SessionRef) error {
	h.mu.Lock()
	s := h.sessions[sessionKey(ref)]
	if s == nil {
		h.mu.Unlock()
		return errNotFound("session")
	}
	if s.sum.Role != pb.SessionRole_SESSION_ROLE_LEADER {
		h.mu.Unlock()
		return invalidf("only a leader's team can be stopped")
	}
	refs := h.runningBelowLocked(sessionKey(s.sum.Ref))
	if running(s.sum) {
		refs = append(refs, cloneRef(s.sum.Ref))
	}
	h.mu.Unlock()
	_, err := h.endAll(refs)
	return err
}

// askKeeper tells a project's keeper something, starting one if the
// project has none running (AskKeeper).
func (h *Hub) askKeeper(m *pb.AskKeeper) (*pb.KeeperReply, error) {
	project := strings.TrimSpace(m.Project)
	if project == "" {
		return nil, invalidf("missing project")
	}
	if strings.TrimSpace(m.Text) == "" && len(m.Attachments) == 0 {
		return nil, invalidf("nothing to say")
	}
	h.mu.Lock()
	var keeper, last *session
	for _, s := range h.sessions {
		sum := s.sum
		if sum.WorkspaceName != project || (m.MachineId != "" && sum.Ref.MachineId != m.MachineId) {
			continue
		}
		if sum.Role == pb.SessionRole_SESSION_ROLE_KEEPER && running(sum) && (keeper == nil || sum.UpdatedAtMs > keeper.sum.UpdatedAtMs) {
			keeper = s
		}
		if last == nil || sum.UpdatedAtMs > last.sum.UpdatedAtMs {
			last = s
		}
	}
	if keeper != nil {
		ref := cloneRef(keeper.sum.Ref)
		h.mu.Unlock()
		if _, err := h.sendMessage(&pb.SendMessage{Session: ref, Text: m.Text, Attachments: m.Attachments}); err != nil {
			return nil, err
		}
		h.answeredEscalation(sessionKey(ref))
		return h.keeperReply(ref, false), nil
	}
	start := &pb.StartSession{
		MachineId: m.MachineId, EnvId: m.EnvId, Cwd: m.Cwd, Prompt: m.Text, Attachments: m.Attachments,
		Workspace: project, Role: pb.SessionRole_SESSION_ROLE_KEEPER, TaskTitle: "Keeper",
	}
	if last != nil {
		if start.MachineId == "" {
			start.MachineId = last.sum.Ref.MachineId
		}
		if start.EnvId == "" && start.MachineId == last.sum.Ref.MachineId {
			start.EnvId = last.sum.Ref.EnvId
		}
		start.Cwd = orElse(start.Cwd, last.sum.Cwd)
		if start.MachineId == last.sum.Ref.MachineId {
			start.Launcher = last.sum.Launcher
		}
	}
	if start.MachineId == "" || start.Cwd == "" {
		h.mu.Unlock()
		return nil, invalidf("no machine or directory known for project %q", project)
	}
	if start.EnvId == "" {
		start.EnvId = "native"
	}
	h.mu.Unlock()
	s, err := h.startTeamSession(start, nil)
	if err != nil {
		return nil, err
	}
	h.mu.Lock()
	ref := cloneRef(s.sum.Ref)
	h.mu.Unlock()
	return h.keeperReply(ref, true), nil
}

func (h *Hub) keeperReply(ref *pb.SessionRef, started bool) *pb.KeeperReply {
	h.mu.Lock()
	defer h.mu.Unlock()
	r := &pb.KeeperReply{Started: started}
	if s := h.sessions[sessionKey(ref)]; s != nil {
		r.Keeper = proto.Clone(s.sum).(*pb.SessionSummary)
	}
	return r
}

// endWhenIdle ends a done leader once its turn is over: it runs `bonfire
// team done` from within a turn, and the daemon will not end an agent at
// work. Gives up after doneEndWait.
func (h *Hub) endWhenIdle(ref *pb.SessionRef) {
	time.Sleep(doneEndDelay)
	deadline := h.now().Add(doneEndWait)
	for {
		h.mu.Lock()
		c := h.sessions[sessionKey(ref)]
		gone := c == nil || c.sum.State == pb.SessionState_SESSION_STATE_OFFLINE
		busy := c != nil && c.sum.State == pb.SessionState_SESSION_STATE_WORKING
		h.mu.Unlock()
		if gone {
			return
		}
		if !busy {
			err := h.endSession(ref)
			if err == nil {
				return
			}
			if !h.now().Before(deadline) {
				h.log.Info("ending a done leader failed", "session", sessionKey(ref), "err", err)
				return
			}
		} else if !h.now().Before(deadline) {
			h.log.Info("a done leader is still at work; left running", "session", sessionKey(ref))
			return
		}
		time.Sleep(doneEndPoll)
	}
}
