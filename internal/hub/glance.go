package hub

import (
	"cmp"
	"path"
	"slices"
	"unicode/utf8"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// How a glance is cut short: an iPhone's Live Activity has room for a few
// sessions, and its pushes for 4 KB.
const (
	glanceTop   = 3
	glanceTitle = 60
	glanceText  = 80
)

// Glance is how the fleet stands, at a glance: what needs you, what works,
// what is done and not seen, and the few most pressing sessions. It is the
// content-state of the iPhone's Live Activity (docs/protocol.md §13.4), as
// the app's Glance decodes it (apps/apple/Shared/Glance.swift); times are
// Unix seconds.
type Glance struct {
	NeedsYou int             `json:"needs_you"`
	Working  int             `json:"working"`
	Unseen   int             `json:"unseen"`
	Sessions []GlanceSession `json:"sessions"`
}

// GlanceSession is one session in a glance.
type GlanceSession struct {
	Hub string `json:"hub"`
	// "machine/env/session".
	Session string `json:"session"`
	Title   string `json:"title"`
	Machine string `json:"machine"`
	Agent   string `json:"agent"`
	// "needs_you", "working" or "unseen".
	State string `json:"state"`
	// needs_you: the card's kind, "question", "plan", "permission" or
	// "dialog"; empty without a card (the host says it is blocked).
	Card string `json:"card"`
	// working: the kind of tool it runs ("read", "edit", "run", "search",
	// "web", "agent", "tasks", "other"); empty while it thinks or writes.
	Tool string `json:"tool"`
	// The card's question, the tool's command or path, or the last answer.
	Text string `json:"text"`
	// Since when: the card came, the turn started, the turn ended.
	Since int64 `json:"since"`
}

// Active reports whether something works or needs you: the activity runs.
func (g Glance) Active() bool { return g.NeedsYou+g.Working > 0 }

// glanceRank orders the kinds: needs you, then working, then unseen.
var glanceRank = map[string]int{"needs_you": 0, "working": 1, "unseen": 2}

// glanceOf sums up a hub's fleet: sessions by key, pending cards, machine
// names by id.
func glanceOf(hubID string, sessions map[string]*pb.SessionSummary, ixs map[string]*pb.Interaction, machines map[string]string) Glance {
	// Each session's oldest pending card.
	cards := map[string]*pb.Interaction{}
	for _, ix := range ixs {
		if ix.State != pb.InteractionState_INTERACTION_STATE_PENDING {
			continue
		}
		k := sessionKey(ix.Session)
		if c := cards[k]; c == nil || ix.CreatedAtMs < c.CreatedAtMs || (ix.CreatedAtMs == c.CreatedAtMs && ix.Id < c.Id) {
			cards[k] = ix
		}
	}
	g := Glance{Sessions: []GlanceSession{}}
	var all []GlanceSession
	for key, s := range sessions {
		e := GlanceSession{Hub: hubID, Session: key, Title: clipTo(sessionTitle(s), glanceTitle),
			Machine: machines[s.GetRef().GetMachineId()], Agent: s.Agent}
		switch s.State {
		case pb.SessionState_SESSION_STATE_NEEDS_YOU:
			g.NeedsYou++
			e.State, e.Since = "needs_you", s.UpdatedAtMs
			if c := cards[key]; c != nil {
				e.Card, e.Text = cardGlance(c)
				e.Since = c.CreatedAtMs
			}
		case pb.SessionState_SESSION_STATE_WORKING:
			g.Working++
			e.State = "working"
			if s.ActivityKind != pb.ToolKind_TOOL_KIND_UNSPECIFIED {
				e.Tool = enumWord(s.ActivityKind.String(), "TOOL_KIND_")
			}
			e.Text = s.Activity
			e.Since = firstSet(s.TurnStartedAtMs, s.ActivitySinceMs, s.UpdatedAtMs)
		case pb.SessionState_SESSION_STATE_UNREAD:
			g.Unseen++
			e.State, e.Text = "unseen", plain(s.LastText)
			e.Since = firstSet(s.LastTurnEndedAtMs, s.UpdatedAtMs)
		default:
			continue
		}
		e.Text, e.Since = clipTo(e.Text, glanceText), e.Since/1000
		all = append(all, e)
	}
	// The most pressing first: waiting longest, working longest, done last.
	slices.SortFunc(all, func(a, b GlanceSession) int {
		if c := cmp.Compare(glanceRank[a.State], glanceRank[b.State]); c != 0 {
			return c
		}
		c := cmp.Compare(a.Since, b.Since)
		if a.State == "unseen" {
			c = -c
		}
		return cmp.Or(c, cmp.Compare(a.Session, b.Session))
	})
	if len(all) > glanceTop {
		all = all[:glanceTop]
	}
	g.Sessions = append(g.Sessions, all...)
	return g
}

// cardGlance is a card's kind and what it asks, in one line.
func cardGlance(ix *pb.Interaction) (kind, text string) {
	switch d := ix.Content.(type) {
	case *pb.Interaction_Question:
		if qs := d.Question.GetQuestions(); len(qs) > 0 {
			return "question", qs[0].GetQuestion()
		}
		return "question", ix.GetTitle()
	case *pb.Interaction_Plan:
		return "plan", plain(d.Plan.GetPlanMarkdown())
	case *pb.Interaction_Permission:
		return "permission", d.Permission.GetToolName() + ": " + d.Permission.GetSummary()
	case *pb.Interaction_Dialog:
		return "dialog", d.Dialog.GetQuestion()
	}
	return "", ix.GetTitle()
}

// sessionTitle is the session's title, else its directory's name.
func sessionTitle(s *pb.SessionSummary) string {
	if t := s.GetTitle(); t != "" || s.GetCwd() == "" {
		return t
	}
	return path.Base(s.GetCwd())
}

func firstSet(ts ...int64) int64 {
	for _, t := range ts {
		if t > 0 {
			return t
		}
	}
	return 0
}

// clipTo cuts s to n runes, with an ellipsis.
func clipTo(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n-1]) + "…"
}
