package hub

import (
	"cmp"
	"path"
	"slices"
	"unicode/utf8"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// A fleet summary is how all of a hub's sessions stand at a glance, for
// surfaces outside the app (docs/protocol.md §13.4): Android's live
// notification, widget and Quick Settings tile get it as summary pushes
// (push_summary.go). It is built from the fleet as clients see it and
// sends nothing itself, so other surfaces (an iOS Live Activity) can use
// it too.

// Summary texts are shorter than a push's: several fit in one.
const (
	summaryTitle = 40
	summaryText  = 60
)

// SummaryEntry is one session in a FleetSummary.
type SummaryEntry struct {
	// "machine/env/session".
	Session string `json:"session"`
	Title   string `json:"title"`
	Machine string `json:"machine,omitempty"`
	Agent   string `json:"agent,omitempty"`
	// "needs_you", "working" or "unread".
	State string `json:"state"`
	// Unix ms. Needs you: since its oldest pending card; working: since the
	// running turn started (0: not known); unread: when the turn ended.
	Since int64 `json:"since,omitempty"`
	// Needs you: the card's question; unread: the last answer. Empty while
	// working: what it does changes too often to push.
	Text string `json:"text,omitempty"`
}

// FleetSummary counts a hub's sessions by state and lists the most pressing.
type FleetSummary struct {
	NeedsYou int `json:"needs_you"`
	Working  int `json:"working"`
	Unread   int `json:"unread"`
	// Most pressing first: needs you (waiting longest first), then working
	// (running longest first), then unread (latest first). Unlike the home
	// list, working comes before unread: these surfaces follow what is
	// going on now.
	Top []SummaryEntry `json:"top"`
}

// Quiet reports whether nothing needs you, works or waits to be seen.
func (s FleetSummary) Quiet() bool { return s.NeedsYou+s.Working+s.Unread == 0 }

// summaryRank orders the states a summary lists; others are left out.
var summaryRank = map[pb.SessionState]int{
	pb.SessionState_SESSION_STATE_NEEDS_YOU: 0,
	pb.SessionState_SESSION_STATE_WORKING:   1,
	pb.SessionState_SESSION_STATE_UNREAD:    2,
}

// BuildFleetSummary summarizes sessions, keeping at most max entries.
// pending are the cards waiting for someone (others are ignored), and
// machines the machines' names by id.
func BuildFleetSummary(sessions []*pb.SessionSummary, pending []*pb.Interaction, machines map[string]string, max int) FleetSummary {
	// The oldest pending card of each session.
	cards := map[string]*pb.Interaction{}
	for _, ix := range pending {
		if ix.GetState() != pb.InteractionState_INTERACTION_STATE_PENDING {
			continue
		}
		k := sessionKey(ix.GetSession())
		if c := cards[k]; c == nil || ix.GetCreatedAtMs() < c.GetCreatedAtMs() {
			cards[k] = ix
		}
	}
	var sum FleetSummary
	var all []SummaryEntry
	rank := map[string]int{}
	for _, s := range sessions {
		r, ok := summaryRank[s.GetState()]
		if !ok || paneUnverified(s) {
			continue
		}
		k := sessionKey(s.GetRef())
		e := SummaryEntry{
			Session: k, Title: clipTo(redactSecrets(sessionTitle(s)), summaryTitle), Machine: machines[s.GetRef().GetMachineId()],
			Agent: s.GetAgent(), State: enumWord(s.GetState().String(), "SESSION_STATE_"),
		}
		switch s.GetState() {
		case pb.SessionState_SESSION_STATE_NEEDS_YOU:
			sum.NeedsYou++
			if c := cards[k]; c != nil {
				e.Since, e.Text = c.GetCreatedAtMs(), clipTo(summaryCardText(c), summaryText)
			}
		case pb.SessionState_SESSION_STATE_WORKING:
			sum.Working++
			e.Since = s.GetTurnStartedAtMs()
		case pb.SessionState_SESSION_STATE_UNREAD:
			sum.Unread++
			e.Since, e.Text = s.GetLastTurnEndedAtMs(), clipTo(plainRedacted(s.GetLastText()), summaryText)
		}
		rank[k] = r
		all = append(all, e)
	}
	slices.SortFunc(all, func(a, b SummaryEntry) int {
		if c := cmp.Compare(rank[a.Session], rank[b.Session]); c != 0 {
			return c
		}
		if a.Since != b.Since {
			switch {
			case a.State == "unread":
				return cmp.Compare(b.Since, a.Since)
			case a.Since == 0: // not known: after those that are
				return 1
			case b.Since == 0:
				return -1
			}
			return cmp.Compare(a.Since, b.Since)
		}
		return cmp.Compare(a.Session, b.Session)
	})
	if len(all) > max {
		all = all[:max]
	}
	sum.Top = all
	return sum
}

// sessionTitle is a session's name: its title, else its directory's.
func sessionTitle(s *pb.SessionSummary) string {
	if t := s.GetTitle(); t != "" || s.GetCwd() == "" {
		return t
	}
	return path.Base(s.GetCwd())
}

func summaryCardText(ix *pb.Interaction) string {
	if p, ok := ix.Content.(*pb.Interaction_Plan); ok {
		return plainRedacted(p.Plan.GetPlanMarkdown())
	}
	return redactSecrets(cardText(ix))
}

// cardText is what a card asks, in one line.
func cardText(ix *pb.Interaction) string {
	switch d := ix.Content.(type) {
	case *pb.Interaction_Question:
		if qs := d.Question.GetQuestions(); len(qs) > 0 {
			return qs[0].GetQuestion()
		}
	case *pb.Interaction_Plan:
		return plain(d.Plan.GetPlanMarkdown())
	case *pb.Interaction_Permission:
		return d.Permission.GetToolName() + ": " + d.Permission.GetSummary()
	case *pb.Interaction_Dialog:
		return d.Dialog.GetQuestion()
	}
	return ix.GetTitle()
}

func clipTo(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n-1]) + "…"
}

// fleetMirror follows the fleet like a client does: the latest of each
// object, from FleetUpdates in order.
type fleetMirror struct {
	rev      uint64
	machines map[string]string // id → name
	sessions map[string]*pb.SessionSummary
	ixs      map[string]*pb.Interaction
}

func newFleetMirror() *fleetMirror {
	return &fleetMirror{machines: map[string]string{}, sessions: map[string]*pb.SessionSummary{}, ixs: map[string]*pb.Interaction{}}
}

func (m *fleetMirror) apply(u *pb.FleetUpdate) {
	if u.Full {
		*m = *newFleetMirror()
	}
	m.rev = max(m.rev, u.Rev)
	for _, x := range u.Machines {
		m.machines[x.MachineId] = x.Name
	}
	for _, s := range u.Sessions {
		m.sessions[sessionKey(s.Ref)] = s
	}
	for _, ix := range u.Interactions {
		m.ixs[ix.Id] = ix
	}
	for _, d := range u.Deleted {
		switch d.Kind {
		case kindMachine:
			delete(m.machines, d.Key)
		case kindSession:
			delete(m.sessions, d.Key)
		case kindInteraction:
			delete(m.ixs, d.Key)
		}
	}
}

// needing lists the sessions that need you.
func (m *fleetMirror) needing() map[string]bool {
	out := map[string]bool{}
	for k, s := range m.sessions {
		if !paneUnverified(s) && s.GetState() == pb.SessionState_SESSION_STATE_NEEDS_YOU {
			out[k] = true
		}
	}
	return out
}

// summary is the mirrored fleet's summary.
func (m *fleetMirror) summary(max int) FleetSummary {
	sessions := make([]*pb.SessionSummary, 0, len(m.sessions))
	for _, s := range m.sessions {
		sessions = append(sessions, s)
	}
	ixs := make([]*pb.Interaction, 0, len(m.ixs))
	for _, ix := range m.ixs {
		ixs = append(ixs, ix)
	}
	return BuildFleetSummary(sessions, ixs, m.machines, max)
}
