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

	"github.com/YukiagoTpf/bonfire/internal/danger"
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
		if h.teamControlLocked(caller, s) == nil {
			keys = append(keys, sessionKey(s.sum.Ref))
		}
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
		if s == nil || h.teamControlLocked(caller, s) != nil {
			continue
		}
		hit := false
		tr := s.sum.Trouble
		parentTrouble := tr.GetParentTold() && caller == sessionKey(s.sum.Parent)
		interrupted := parentTrouble && tr.Kind == interruptedTrouble
		if interrupted {
			h.team.seenTurn[caller+"\x00"+k+"\x00ended"] = 1
			h.team.seenTurn[caller+"\x00"+k] = s.sum.LastTurnEndedAtMs
		}
		if parentTrouble && (wantCards || interrupted) {
			if notice := noticeFor(s.sum); s.trouble.waited != notice {
				s.trouble.waited = notice
				hit = true
				lines = append(lines, troubleLine(s.sum, h.now()))
			}
		}
		if wantDone && !interrupted {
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
	if ws == nil || (!h.descendantLocked(caller, ws) && !h.keeperSeesUserLeaderLocked(caller, ws.sum)) {
		h.mu.Unlock()
		return nil, forbiddenf("that card is not from your team")
	}
	if err := h.teamControlLocked(caller, ws); err != nil {
		h.mu.Unlock()
		return nil, err
	}
	// An agent never allows what cannot be undone: the card waits for the
	// user, who was told of it when it opened (docs/architecture.md §5.8).
	if p := it.ix.GetPermission(); danger.Of(p) && danger.Allows(p, op.GetResolution().GetPermission()) {
		h.mu.Unlock()
		return nil, forbiddenf("%s: only the user can allow this, in the app; the card waits for them. You may deny it (bonfire team answer %s deny <reason>) or wait", p.GetDestructiveReason(), op.InteractionId)
	}
	c := h.sessions[caller].sum
	dev := &Device{ID: "team", Name: titleWord(roleName(c.Role)) + " " + memberName(c)}
	wk, pk := sessionKey(ws.sum.Ref), sessionKey(ws.sum.GetParent())
	h.mu.Unlock()
	if err := h.resolve(dev, &pb.ResolveInteraction{InteractionId: op.InteractionId, Resolution: op.Resolution}); err != nil {
		return nil, err
	}
	h.dropRelay(caller, wk)
	h.dropRelay(caller, pk)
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
	up := h.escalationParentLocked(c)
	name := memberName(c.sum)
	files := mergeFiles(op.Attachments, h.sharedNowLocked(c, now))
	if op.InteractionId != "" {
		it := h.ixs[op.InteractionId]
		if it == nil || it.ix.State != pb.InteractionState_INTERACTION_STATE_PENDING {
			h.mu.Unlock()
			return nil, errNotFound("open card")
		}
		ws := h.sessions[sessionKey(it.ix.Session)]
		if ws == nil || !h.descendantLocked(caller, ws) {
			h.mu.Unlock()
			return nil, forbiddenf("that card is not from your team")
		}
		if err := h.teamControlLocked(caller, ws); err != nil {
			h.mu.Unlock()
			return nil, err
		}
		if text != "" {
			text = fmt.Sprintf("%s 求助：%s", name, text)
		}
		changed := h.passUpLocked(it.ix, c.sum.Ref, text, now)
		switch {
		case up != nil && len(files) > 0:
			h.relayLocked(sessionKey(up.sum.Ref), c.sum.Ref, files)
		case up == nil && c.sum.Escalation != nil:
			h.withFilesLocked(c, c.sum.Escalation, files, func(from string) bool {
				return from == sessionKey(it.ix.Session) || from == sessionKey(h.sessions[sessionKey(it.ix.Session)].sum.GetParent())
			})
		}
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
		uk := sessionKey(uref)
		var with string
		if len(files) > 0 {
			h.relayLocked(uk, c.sum.Ref, files)
			with = fmt.Sprintf("附件：%s，转给用户时会自动带上。", fileNames(files))
		}
		h.mu.Unlock()
		msg := fmt.Sprintf("%s %s 求助：%s%s（回答用 bonfire team send %s …）", titleWord(roleName(c.sum.Role)), name, text, with, c.sum.Ref.SessionId)
		if _, err := h.sayForTeam(uref, msg); err != nil {
			return nil, err
		}
		return &pb.TeamReply{Message: "asked " + upName}, nil
	}
	e := &pb.Escalation{Text: text, From: cloneRef(c.sum.Ref), AtMs: now.UnixMilli()}
	if h.withFilesLocked(c, e, files, func(string) bool { return true }) {
		// A keeper passing a leader's question on: who asked comes along.
		e.From = cloneRef(e.FilesFrom)
	}
	c.sum.Escalation = e
	h.publishLocked([]proto.Message{c.sum}, nil)
	h.mu.Unlock()
	return &pb.TeamReply{Message: "asked the user"}, nil
}

// relayLocked remembers a question's files for the keeper (or leader) it
// went to, replacing an earlier one from the same asker.
func (h *Hub) relayLocked(to string, from *pb.SessionRef, files []*pb.Attachment) {
	fk := sessionKey(from)
	q := slices.DeleteFunc(h.team.relay[to], func(r relayed) bool { return sessionKey(r.from) == fk })
	h.team.relay[to] = append(q, relayed{from: cloneRef(from), files: files})
}

// withFilesLocked puts files on the escalation a session hands to the
// user: those of the newest question it got from a running team member
// that match (which it then no longer holds), and its own. Reports
// whether a held one was used; files_from is then that member.
func (h *Hub) withFilesLocked(c *session, e *pb.Escalation, own []*pb.Attachment, match func(from string) bool) bool {
	ck := sessionKey(c.sum.Ref)
	q := h.team.relay[ck]
	for i := len(q) - 1; i >= 0; i-- {
		r := q[i]
		if h.liveLocked(r.from) == nil || !match(sessionKey(r.from)) {
			continue
		}
		h.team.relay[ck] = slices.Delete(slices.Clone(q), i, i+1)
		e.FilesFrom = cloneRef(r.from)
		// The asker's own files are on its machine's filesystem, so they
		// only join when the one it came from shares it.
		e.Attachments = r.files
		if h.sameFilesLocked(r.from, c.sum.Ref) {
			e.Attachments = mergeFiles(r.files, own)
		}
		return true
	}
	if len(own) > 0 {
		e.Attachments, e.FilesFrom = own, cloneRef(c.sum.Ref)
	}
	return false
}

// dropRelay forgets the question with files a session got from one of its
// team, once it wrote to that one: it answered itself.
func (h *Hub) dropRelay(skey, from string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.team.relay[skey] = slices.DeleteFunc(h.team.relay[skey], func(r relayed) bool { return sessionKey(r.from) == from })
	if len(h.team.relay[skey]) == 0 {
		delete(h.team.relay, skey)
	}
}

// sharedNowLocked lists the files a session sent with `bonfire share` in
// the turn it is in (or ended a moment ago), as Turn.shared has them.
func (h *Hub) sharedNowLocked(s *session, now time.Time) []*pb.Attachment {
	if s.fold == nil || s.fold.cur == nil {
		return nil
	}
	t := s.fold.cur
	if t.State != pb.TurnState_TURN_STATE_RUNNING && now.UnixMilli()-t.EndedAtMs > sharedNowGrace.Milliseconds() {
		return nil
	}
	return t.Shared
}

// sharedNowGrace is how long after a turn ended its shared files still go
// with an escalate: the transcript can reach the hub after the command.
const sharedNowGrace = time.Minute

// mergeFiles joins lists of files, each once (by blob id), without the
// seqs that place them in a turn.
func mergeFiles(lists ...[]*pb.Attachment) []*pb.Attachment {
	var out []*pb.Attachment
	seen := map[string]bool{}
	for _, l := range lists {
		for _, a := range l {
			if a.GetBlobId() == "" || seen[a.BlobId] {
				continue
			}
			seen[a.BlobId] = true
			c := proto.Clone(a).(*pb.Attachment)
			c.Seq = 0
			out = append(out, c)
		}
	}
	return out
}

func fileNames(files []*pb.Attachment) string {
	names := make([]string, len(files))
	for i, a := range files {
		names[i] = a.Name
	}
	return strings.Join(names, "、")
}

// sameFilesLocked reports whether two sessions are on one machine's
// filesystem: a herdr session and a headless one beside it share the
// machine's files.
func (h *Hub) sameFilesLocked(a, b *pb.SessionRef) bool {
	return a.GetMachineId() == b.GetMachineId() && h.filesEnvLocked(a.GetMachineId(), a.GetEnvId()) == h.filesEnvLocked(b.GetMachineId(), b.GetEnvId())
}

// endSession ends a team member and closes its pane; with force, also when
// it is at work (its pane is closed then).
func (h *Hub) endSession(ref *pb.SessionRef, force bool) error {
	_, err := h.forward(ref.GetMachineId(), ref.GetEnvId(), &pb.Envelope{Body: &pb.Envelope_EndSession{EndSession: &pb.EndSession{
		Session: ref, ClosePane: true, Force: force,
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

// endAll ends sessions in order, busy or not; it returns how many ended
// and the first error.
func (h *Hub) endAll(refs []*pb.SessionRef) (int, error) {
	n := 0
	var first error
	for _, r := range refs {
		if err := h.endSession(r, true); err != nil {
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
	if c.sum.Trouble.GetKind() == interruptedTrouble {
		c.sum.Trouble = nil
	}
	if out := strings.TrimSpace(op.Outcome); out != "" {
		b := &pb.Brief{}
		if c.sum.Brief != nil {
			b = proto.Clone(c.sum.Brief).(*pb.Brief)
		}
		b.Outcome, b.Source, b.UpdatedAtMs = out, pb.BriefSource_BRIEF_SOURCE_AGENT, now
		c.sum.Brief = b
	}
	h.publishLocked([]proto.Message{c.sum}, nil)
	if err := h.finishTaskLocked(c.sum); err != nil {
		h.mu.Unlock()
		return nil, err
	}
	self := cloneRef(c.sum.Ref)
	h.mu.Unlock()
	n, _ := h.endAll(below)
	go h.endWhenIdle(self)
	return &pb.TeamReply{Message: fmt.Sprintf("done: ended %d of %d team members; this session ends now", n, len(below))}, nil
}

func (h *Hub) teamStop(caller string, op *pb.TeamStop) (*pb.TeamReply, error) {
	h.mu.Lock()
	s, err := h.findMemberLocked(caller, op.Session)
	if err == nil {
		err = h.teamControlLocked(caller, s)
	}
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
	if m.ProjectId == "" && strings.TrimSpace(m.Project) == "" && m.Cwd == "" {
		return nil, invalidf("missing project")
	}
	if strings.TrimSpace(m.Text) == "" && len(m.Attachments) == 0 {
		return nil, invalidf("nothing to say")
	}
	h.ledger.keeperRoute.Lock()
	defer h.ledger.keeperRoute.Unlock()
	h.mu.Lock()
	p, loc, err := h.askedProjectLocked(m)
	if err != nil {
		h.mu.Unlock()
		return nil, err
	}
	ref, start := h.keeperTargetLocked(p, loc)
	h.mu.Unlock()
	if ref != nil {
		if _, err := h.sendMessage(&pb.SendMessage{Session: ref, Text: m.Text, Attachments: m.Attachments}); err != nil {
			return nil, err
		}
		h.answeredEscalation(sessionKey(ref))
		return h.keeperReply(ref, false), nil
	}
	start.Prompt, start.Attachments = m.Text, m.Attachments
	s, err := h.startTeamSession(start, nil)
	if err != nil {
		return nil, err
	}
	h.mu.Lock()
	ref = cloneRef(s.sum.Ref)
	h.mu.Unlock()
	return h.keeperReply(ref, true), nil
}

// A ledger project id is authoritative. Older requests identify the project
// through the legacy field and optional location hints.
func (h *Hub) askedProjectLocked(m *pb.AskKeeper) (*pb.Project, *pb.ProjectLocation, error) {
	if m.ProjectId != "" {
		p, err := h.projectLocked(m.ProjectId)
		if err != nil {
			return nil, nil, err
		}
		if len(p.Locations) == 0 {
			return nil, nil, invalidf("project has no recorded location")
		}
		// Use an explicitly requested starting folder only when it belongs
		// to this project. The registered location works on its own.
		if m.MachineId != "" && m.Cwd != "" {
			for _, loc := range p.Locations {
				if loc.MachineId == m.MachineId && (m.EnvId == "" || h.filesEnvLocked(m.MachineId, m.EnvId) == h.filesEnvLocked(loc.MachineId, loc.EnvId)) &&
					h.deepestLocked(loc.MachineId, loc.EnvId, m.Cwd) == p.Id {
					return p, &pb.ProjectLocation{MachineId: loc.MachineId, EnvId: loc.EnvId, Dir: m.Cwd}, nil
				}
			}
		}
		return p, p.Locations[0], nil
	}
	name := strings.TrimSpace(m.Project)
	id := h.projectIDLocked(name)
	if h.ledger.projects[id] == nil {
		id = h.deepestLocked(m.MachineId, m.EnvId, m.Cwd)
	}
	cwd := directoryPath(m.Cwd)
	var found *pb.Project
	var location *pb.ProjectLocation
	for _, p := range h.ledger.projects {
		if id != "" && p.Id != id || id == "" && !strings.EqualFold(p.Name, name) {
			continue
		}
		for _, loc := range p.Locations {
			if m.MachineId != "" && loc.MachineId != m.MachineId || m.EnvId != "" && h.filesEnvLocked(m.MachineId, m.EnvId) != h.filesEnvLocked(loc.MachineId, loc.EnvId) ||
				m.Cwd != "" && !containsDir(directoryPath(loc.Dir), cwd) {
				continue
			}
			if found != nil && found.Id != p.Id {
				return nil, nil, invalidf("project name is ambiguous; use its id")
			}
			if found == nil {
				found, location = p, loc
			}
		}
	}
	if found == nil {
		return nil, nil, invalidf("add the folder as a project first")
	}
	return found, location, nil
}

func (h *Hub) keeperTargetLocked(p *pb.Project, loc *pb.ProjectLocation) (*pb.SessionRef, *pb.StartSession) {
	var keeper, last *pb.SessionSummary
	files := h.filesEnvLocked(loc.MachineId, loc.EnvId)
	for _, s := range h.sessions {
		sum := s.sum
		if sum.ProjectId != p.Id || sum.Ref.MachineId != loc.MachineId || h.filesEnvLocked(sum.Ref.MachineId, sum.Ref.EnvId) != files {
			continue
		}
		if sum.Role == pb.SessionRole_SESSION_ROLE_KEEPER && running(sum) && (keeper == nil || sum.UpdatedAtMs > keeper.UpdatedAtMs) {
			keeper = sum
		}
		if last == nil || sum.UpdatedAtMs > last.UpdatedAtMs {
			last = sum
		}
	}
	if keeper != nil {
		return cloneRef(keeper.Ref), nil
	}
	return nil, &pb.StartSession{MachineId: loc.MachineId, EnvId: loc.EnvId, Cwd: loc.Dir, Workspace: p.Name,
		Role: pb.SessionRole_SESSION_ROLE_KEEPER, TaskTitle: keeperTitle, Launcher: last.GetLauncher()}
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
			err := h.endSession(ref, false)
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
