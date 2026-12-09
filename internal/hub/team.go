package hub

// Agent teams (docs/architecture.md §5.8, docs/protocol.md §5.7, §11.12):
// the session tree (role, parent, team counts), the requests agents make
// with `bonfire team`, and where a worker's cards go.

import (
	"slices"
	"strings"
	"time"

	"google.golang.org/protobuf/proto"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

const (
	// TeamWait without a timeout, and the most it may ask for; the agent
	// calls again to wait on.
	teamWaitDefault = 300 * time.Second
	teamWaitMax     = 600 * time.Second
	// AttentionRules.escalate_after_minutes until the hub stores rules.
	defaultEscalateAfter = 10 * time.Minute
	// A tab or pane title (TeamSpawn.title), in characters.
	teamTitleMax = 12
	// A keeper's task name, for its tab.
	keeperTitle = "Keeper"
	// How far up a parent chain the hub looks: a tree is three levels deep.
	teamDepthMax = 8
	// A leader that ran `bonfire team done` ends this long after its reply
	// went out.
	doneEndDelay = 500 * time.Millisecond
	// It ran done from within a turn: the hub waits for the turn to end
	// before ending it, checking this often, for at most this long.
	doneEndPoll = 2 * time.Second
	doneEndWait = 10 * time.Minute
	// A session a team request started stays, running, this long for the
	// daemon to report it: reports sent meanwhile do not have it yet.
	teamSpawnGrace = 3 * time.Minute
)

// teamState is what the hub keeps about teams beyond the summaries, in
// memory only. Under Hub.mu.
type teamState struct {
	// Closed and replaced at every fleet change, for TeamWait.
	changed chan struct{}
	// A card's handler (Interaction.handled_by): since when, and whether it
	// was told in its input box.
	routedAt map[string]time.Time
	told     map[string]string // card id → session key told
	// What TeamWait reported to a caller already: a child's last turn end
	// and its ending, and cards ("caller\x00child", "caller\x00card").
	seenTurn map[string]int64
	seenCard map[string]bool
	// Questions with files a keeper got from its leaders (bonfire team
	// escalate) and has not passed on yet, newest last, by the keeper's
	// session key: its next escalate carries the newest one's files.
	relay map[string][]relayed
	// Lines the hub typed into members' input boxes for the team, by
	// session key, and the sessions a spawn started whose first turn is
	// still to come (team_words.go).
	said    map[string][]saidLine
	spawned map[string]time.Time
	// escalateAfter reads AttentionRules.escalate_after_minutes; nil: the
	// default. Called under Hub.mu.
	escalateAfter func() time.Duration
}

func newTeamState() teamState {
	return teamState{
		changed:  make(chan struct{}),
		routedAt: map[string]time.Time{},
		told:     map[string]string{},
		seenTurn: map[string]int64{},
		seenCard: map[string]bool{},
		relay:    map[string][]relayed{},
		said:     map[string][]saidLine{},
		spawned:  map[string]time.Time{},
	}
}

// relayed is a leader's question waiting on its keeper, with its files.
type relayed struct {
	from  *pb.SessionRef
	files []*pb.Attachment
}

// escalateAfterLocked is how long a worker's card waits on its leader (or
// keeper) before it goes one level up; 0: never.
func (h *Hub) escalateAfterLocked() time.Duration {
	if f := h.team.escalateAfter; f != nil {
		return f()
	}
	return defaultEscalateAfter
}

// kickLocked wakes TeamWait requests to look again.
func (t *teamState) kickLocked() {
	close(t.changed)
	t.changed = make(chan struct{})
}

func running(s *pb.SessionSummary) bool {
	return s.GetHostStatus() != pb.HostStatus_HOST_STATUS_NOT_RUNNING
}

func idle(s *pb.SessionSummary) bool {
	st := s.GetHostStatus()
	return st == pb.HostStatus_HOST_STATUS_IDLE || st == pb.HostStatus_HOST_STATUS_DONE
}

func roleName(r pb.SessionRole) string {
	switch r {
	case pb.SessionRole_SESSION_ROLE_KEEPER:
		return "keeper"
	case pb.SessionRole_SESSION_ROLE_LEADER:
		return "leader"
	case pb.SessionRole_SESSION_ROLE_WORKER:
		return "worker"
	case pb.SessionRole_SESSION_ROLE_FIRE_KEEPER:
		return "Fire Keeper"
	}
	return "session"
}

// below is the role a session may spawn: one level down. A session on its
// own may spawn workers, as a leader of its own work. A worker may ask for
// workers too; its machine says yes only with [team] allow_worker_spawn.
func below(r pb.SessionRole) pb.SessionRole {
	switch r {
	case pb.SessionRole_SESSION_ROLE_KEEPER:
		return pb.SessionRole_SESSION_ROLE_LEADER
	case pb.SessionRole_SESSION_ROLE_LEADER, pb.SessionRole_SESSION_ROLE_WORKER, pb.SessionRole_SESSION_ROLE_UNSPECIFIED:
		return pb.SessionRole_SESSION_ROLE_WORKER
	}
	return pb.SessionRole_SESSION_ROLE_UNSPECIFIED
}

func cloneRef(r *pb.SessionRef) *pb.SessionRef {
	if r == nil {
		return nil
	}
	return &pb.SessionRef{MachineId: r.MachineId, EnvId: r.EnvId, SessionId: r.SessionId}
}

// liveLocked returns the session if it still runs.
func (h *Hub) liveLocked(ref *pb.SessionRef) *session {
	if ref == nil {
		return nil
	}
	s := h.sessions[sessionKey(ref)]
	if s == nil || !running(s.sum) {
		return nil
	}
	return s
}

func (h *Hub) escalationParentLocked(s *session) *session {
	if s == nil || s.sum.UserDriven {
		return nil
	}
	return h.liveLocked(s.sum.Parent)
}

// User-driven Leaders and their workers are visible to the Keeper, but
// only the user and agents within that team can direct the work.
func (h *Hub) teamControlLocked(caller string, s *session) error {
	for i := 0; i < teamDepthMax && s != nil && sessionKey(s.sum.Ref) != caller; i++ {
		if s.sum.UserDriven {
			return forbiddenf("this Leader is driven by the user")
		}
		s = h.sessions[sessionKey(s.sum.Parent)]
	}
	return nil
}

// descendantLocked reports whether s is below the session ancestor.
func (h *Hub) descendantLocked(ancestor string, s *session) bool {
	for i := 0; i < teamDepthMax && s != nil; i++ {
		p := s.sum.GetParent()
		if p == nil {
			return false
		}
		pk := sessionKey(p)
		if pk == ancestor {
			return true
		}
		s = h.sessions[pk]
	}
	return false
}

// childrenLocked lists a session's direct children, by key.
func (h *Hub) childrenLocked(pk string) []string {
	var out []string
	for k, s := range h.sessions {
		if p := s.sum.GetParent(); p != nil && sessionKey(p) == pk {
			out = append(out, k)
		}
	}
	slices.Sort(out)
	return out
}

// descendantsLocked lists everything below a session.
func (h *Hub) descendantsLocked(pk string) []string {
	var out []string
	for k, s := range h.sessions {
		if h.descendantLocked(pk, s) {
			out = append(out, k)
		}
	}
	slices.Sort(out)
	return out
}

// turnFailedLocked reports whether a session's last turn ended on a model
// API error.
func turnFailedLocked(s *session) bool {
	if s.fold == nil || s.fold.cur == nil || !idle(s.sum) {
		return false
	}
	steps := s.fold.cur.GetSteps()
	if len(steps) == 0 {
		return false
	}
	last := steps[len(steps)-1]
	return last.GetKind() == pb.StepKind_STEP_KIND_NOTICE && last.GetLabel() == "api_error"
}

// teamCountsLocked counts a keeper's or leader's team; nil when it has none.
func (h *Hub) teamCountsLocked(pk string) *pb.TeamCounts {
	c := &pb.TeamCounts{}
	for _, k := range h.childrenLocked(pk) {
		s := h.sessions[k]
		sum := s.sum
		if !running(sum) {
			continue
		}
		switch sum.Role {
		case pb.SessionRole_SESSION_ROLE_WORKER:
			c.Workers++
			switch {
			case sum.PendingInteractions > 0:
				c.Waiting++
			case sum.HostStatus == pb.HostStatus_HOST_STATUS_WORKING:
				c.Working++
			case turnFailedLocked(s):
				c.Failed++
			case idle(sum):
				c.Idle++
			}
		case pb.SessionRole_SESSION_ROLE_LEADER:
			if sum.DoneAtMs != 0 {
				continue
			}
			c.Leaders++
			if sum.HostStatus == pb.HostStatus_HOST_STATUS_WORKING {
				c.LeadersWorking++
			}
		}
	}
	if proto.Equal(c, &pb.TeamCounts{}) {
		return nil
	}
	return c
}

// teamPublishLocked runs before every fleet change goes out: it brings the
// team counts of the changed sessions' parents up to date and takes back
// escalations whose card closed.
func (h *Hub) teamPublishLocked(objs []proto.Message) []proto.Message {
	parents := map[string]bool{}
	closed := map[string]bool{}
	for _, o := range objs {
		switch m := o.(type) {
		case *pb.SessionSummary:
			if p := m.GetParent(); p != nil {
				parents[sessionKey(p)] = true
			}
		case *pb.Interaction:
			if s := h.sessions[sessionKey(m.GetSession())]; s != nil && s.sum.GetParent() != nil {
				parents[sessionKey(s.sum.Parent)] = true
			}
			if m.State != pb.InteractionState_INTERACTION_STATE_PENDING {
				closed[m.Id] = true
				delete(h.team.routedAt, m.Id)
				delete(h.team.told, m.Id)
			}
		}
	}
	if len(closed) > 0 {
		for _, s := range h.sessions {
			if id := s.sum.GetEscalation().GetInteractionId(); id != "" && closed[id] {
				s.sum.Escalation = nil
				objs = append(objs, s.sum)
			}
		}
	}
	for pk := range parents {
		s := h.sessions[pk]
		if s == nil {
			continue
		}
		if c := h.teamCountsLocked(pk); !proto.Equal(c, s.sum.Team) {
			s.sum.Team = c
			objs = append(objs, s.sum)
		}
	}
	return objs
}

// teamRenamedLocked carries a session's place in its team over to its new
// id (SessionsReport renamed_from), and points its children and the cards
// it handles at the new id. It returns what else changed.
func (h *Hub) teamRenamedLocked(old, sum *pb.SessionSummary) []proto.Message {
	if sum.DoneAtMs == 0 {
		sum.DoneAtMs = old.DoneAtMs
	}
	if sum.Escalation == nil {
		sum.Escalation = old.Escalation
	}
	return h.teamCarryLocked(old, sum)
}

// teamCarryLocked gives sum old's role, parent and taken_over where it has
// none, and points old's children and the cards old handles at sum. It
// returns what else changed.
func (h *Hub) teamCarryLocked(old, sum *pb.SessionSummary) []proto.Message {
	if sum.Role == pb.SessionRole_SESSION_ROLE_UNSPECIFIED {
		sum.Role = old.Role
	}
	if sum.Parent == nil || (old.UserDriven && !sum.UserDriven) {
		sum.Parent = cloneRef(old.Parent)
	}
	sum.TakenOver = sum.TakenOver || old.TakenOver
	sum.UserDriven = sum.UserDriven || old.UserDriven
	okey := sessionKey(old.Ref)
	var changed []proto.Message
	for _, s := range h.sessions {
		if p := s.sum.GetParent(); p != nil && sessionKey(p) == okey && s.sum != sum {
			s.sum.Parent = cloneRef(sum.Ref)
			changed = append(changed, s.sum)
		}
	}
	for _, it := range h.ixs {
		if hb := it.ix.GetHandledBy(); hb != nil && sessionKey(hb) == okey {
			it.ix.HandledBy = cloneRef(sum.Ref)
			changed = append(changed, it.ix)
		}
	}
	return changed
}

// teamContinuedLocked hands a team member's place to the session that
// went on in its pane (continued_by, e.g. after /clear). The old one
// stays, ended, with its role. It returns what changed.
func (h *Hub) teamContinuedLocked(okey string, next *pb.SessionRef) []proto.Message {
	o, n := h.sessions[okey], h.sessions[sessionKey(next)]
	if o == nil || n == nil || o == n || o.sum.Role == pb.SessionRole_SESSION_ROLE_UNSPECIFIED ||
		n.sum.Role != pb.SessionRole_SESSION_ROLE_UNSPECIFIED {
		return nil
	}
	changed := h.teamCarryLocked(o.sum, n.sum)
	n.sum.State = h.stateLocked(n.sum)
	h.log.Info("team member went on under a new id", "session", okey, "next", next.SessionId, "role", roleName(n.sum.Role))
	return append(changed, n.sum)
}

// teamHintsLocked puts back the team place of reported sessions the hub
// lost it for, from what their daemon recorded for the pane
// (DaemonSession.team_role, team_parent_pane): the role where the hub
// holds none, the parent where it has none and one is found running. Never
// over a role the hub holds. Cards that went to the user meanwhile go to
// the leader now. It returns what changed.
func (h *Hub) teamHintsLocked(present map[string]bool, now time.Time) []proto.Message {
	var changed []proto.Message
	var hinted []*session
	// Those put back now: their open cards are handed on below.
	back := map[*session]bool{}
	for skey := range present {
		s := h.sessions[skey]
		if s == nil || s.teamHint < pb.SessionRole_SESSION_ROLE_KEEPER || s.teamHint > pb.SessionRole_SESSION_ROLE_WORKER || !running(s.sum) {
			continue
		}
		switch s.sum.Role {
		case pb.SessionRole_SESSION_ROLE_UNSPECIFIED:
			s.sum.Role = s.teamHint
			h.log.Info("team role put back from the daemon", "session", skey, "role", roleName(s.teamHint))
			changed = append(changed, s.sum)
			back[s] = true
		case s.teamHint:
		default:
			continue
		}
		hinted = append(hinted, s)
	}
	// Parents after roles: a leader's keeper may have been put back above.
	for _, s := range hinted {
		sum := s.sum
		// The runtime reports before it replies to StartSession. Leave a
		// Leader's parent unset until its app start can record who drives it.
		pendingUserStart := sum.Role == pb.SessionRole_SESSION_ROLE_LEADER &&
			h.userLeaderStarts[sum.Ref.MachineId+"/"+sum.Ref.EnvId] > 0
		if sum.Parent == nil && sum.Role != pb.SessionRole_SESSION_ROLE_KEEPER && !sum.UserDriven && !pendingUserStart {
			if p := h.hintedParentLocked(s); p != nil {
				sum.Parent = cloneRef(p.sum.Ref)
				h.log.Info("team parent put back from the daemon", "session", sessionKey(sum.Ref), "parent", p.sum.Ref.SessionId)
				changed = append(changed, sum)
				back[s] = true
			}
		}
		sum.State = h.stateLocked(sum)
		if !back[s] || h.cardHandlerLocked(sessionKey(sum.Ref)) == nil {
			continue
		}
		for _, it := range h.ixs {
			ix := it.ix
			if ix.State == pb.InteractionState_INTERACTION_STATE_PENDING && ix.HandledBy == nil &&
				sessionKey(ix.Session) == sessionKey(sum.Ref) && !h.escalatedLocked(ix.Id) {
				h.routeCardLocked(ix, now)
				changed = append(changed, ix)
			}
		}
	}
	return changed
}

// hintedParentLocked finds a session's parent from its daemon's word: for
// a worker, the running session in the pane it names, in its environment;
// for a leader, the running keeper of its project on the same machine and
// filesystem (a keeper may be in a terminal while its leader runs headless).
func (h *Hub) hintedParentLocked(s *session) *session {
	ref := s.sum.Ref
	var found *session
	for _, o := range h.sessions {
		osum := o.sum
		if o == s || osum.Ref.MachineId != ref.MachineId || !running(osum) {
			continue
		}
		switch s.teamHint {
		case pb.SessionRole_SESSION_ROLE_WORKER:
			if osum.Ref.EnvId != ref.EnvId {
				continue
			}
			if s.teamParentPane != "" && osum.PaneId == s.teamParentPane {
				return o
			}
		case pb.SessionRole_SESSION_ROLE_LEADER:
			if h.filesEnvLocked(ref.MachineId, osum.Ref.EnvId) != h.filesEnvLocked(ref.MachineId, ref.EnvId) {
				continue
			}
			if osum.Role == pb.SessionRole_SESSION_ROLE_KEEPER && s.sum.ProjectId != "" && osum.ProjectId == s.sum.ProjectId &&
				(found == nil || osum.UpdatedAtMs > found.sum.UpdatedAtMs) {
				found = o
			}
		}
	}
	return found
}

// escalatedLocked reports whether a card was passed up to the user: some
// session shows it as its question for the user.
func (h *Hub) escalatedLocked(id string) bool {
	for _, s := range h.sessions {
		if s.sum.GetEscalation().GetInteractionId() == id {
			return true
		}
	}
	return false
}

// clipTitle trims s and cuts it to n characters.
func clipTitle(s string, n int) string {
	return clipRunes(strings.TrimSpace(s), n)
}
