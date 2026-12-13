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
)

// teamState is what the hub keeps about teams beyond the summaries, in
// memory only. Under Hub.mu.
type teamState struct {
	// Closed and replaced at every fleet change, for TeamWait.
	changed chan struct{}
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
		changed: make(chan struct{}),
		relay:   map[string][]relayed{},
		said:    map[string][]saidLine{},
		spawned: map[string]time.Time{},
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

func userDrivenLeader(sum *pb.SessionSummary) bool {
	return sum.GetUserDriven() && sum.GetRole() == pb.SessionRole_SESSION_ROLE_LEADER
}

func (h *Hub) escalationParentLocked(s *session) *session {
	if s == nil || userDrivenLeader(s.sum) {
		return nil
	}
	return h.liveLocked(s.sum.Parent)
}

// User-driven Leaders and their workers are visible to the Keeper, but
// only the user and agents within that team can direct the work.
func (h *Hub) teamControlLocked(caller string, s *session) error {
	for i := 0; i < teamDepthMax && s != nil && sessionKey(s.sum.Ref) != caller; i++ {
		if userDrivenLeader(s.sum) {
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
		if !running(sum) || paneUnverified(sum) {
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
	for _, obj := range objs {
		if sum, ok := obj.(*pb.SessionSummary); ok {
			sum.WaitingForWorkers = sum.Role == pb.SessionRole_SESSION_ROLE_LEADER && idle(sum) && sum.DoneAtMs == 0 && sum.FinishedAtMs == 0 && sum.PendingInteractions == 0 && sum.Team.GetWorking() > 0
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
	sum.TaskId = old.TaskId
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
