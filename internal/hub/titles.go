package hub

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"google.golang.org/protobuf/proto"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// Session names (docs/protocol.md §5.5): the agent titles a session, and
// the user may name it otherwise.

// maxTitle is how long, in characters, the user's name for a session may be.
const maxTitle = 100

// applyReportedTitle takes the agent's title from a session report. A
// remote hub's is copied as it stands there, the user's name too.
func applyReportedTitle(sum *pb.SessionSummary, ds *pb.DaemonSession, link bool) {
	sum.AgentTitle = ds.Title
	if link {
		if u := ds.UserTitle; u != "" {
			sum.Title, sum.TitleByUser = u, true
		} else {
			sum.Title, sum.TitleByUser = ds.Title, false
		}
		return
	}
	if !sum.TitleByUser {
		sum.Title = ds.Title
	}
}

// cleanTitle is the user's name for a session as kept: on one line,
// without the spaces around it.
func cleanTitle(t string) (string, error) {
	t = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, t))
	if !utf8.ValidString(t) || utf8.RuneCountInString(t) > maxTitle {
		return "", protocol.Errorf(protocol.CodeInvalid, "a name of at most %d characters", maxTitle)
	}
	return t, nil
}

// setSessionTitle names a session as the user wants, or with no name gives
// it back to the agent's title. A chained session's hub keeps the name: it
// goes there first and comes back with that hub's reports.
func (h *Hub) setSessionTitle(m *pb.SetSessionTitle) error {
	t, err := cleanTitle(m.GetTitle())
	if err != nil {
		return err
	}
	ref := m.GetSession()
	skey := sessionKey(ref)
	h.mu.Lock()
	chained := h.machines[ref.GetMachineId()].GetHubId() != ""
	d := h.daemons[ref.GetMachineId()]
	found := h.sessions[skey] != nil
	h.mu.Unlock()
	if !found {
		return errNotFound("session")
	}
	if chained {
		if d == nil || d.link == nil {
			return protocol.Errorf(protocol.CodeEnvOffline, "the session's hub is not linked")
		}
		if _, err := d.call(&pb.Envelope{Body: &pb.Envelope_SetSessionTitle{SetSessionTitle: &pb.SetSessionTitle{Session: ref, Title: t}}}); err != nil {
			return err
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.sessions[skey]
	if s == nil {
		return errNotFound("session")
	}
	before := proto.Clone(s.sum)
	if t == "" {
		s.sum.Title, s.sum.TitleByUser = s.sum.AgentTitle, false
	} else {
		s.sum.Title, s.sum.TitleByUser = t, true
	}
	if !proto.Equal(before, s.sum) {
		h.publishLocked([]proto.Message{s.sum}, nil)
	}
	return nil
}

// userTitle is the user's name for a session, if any.
func userTitle(s *pb.SessionSummary) string {
	if s.TitleByUser {
		return s.Title
	}
	return ""
}

// agentTitle is the agent's title for a session. A session kept from
// before the hub had agent_title has only its title, and no name of the
// user's.
func agentTitle(s *pb.SessionSummary) string {
	if s.AgentTitle == "" && !s.TitleByUser {
		return s.Title
	}
	return s.AgentTitle
}
