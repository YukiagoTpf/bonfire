package hub

import (
	"slices"
	"strings"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func setTitle(ref *pb.SessionRef, t string) *pb.Envelope {
	return &pb.Envelope{Body: &pb.Envelope_SetSessionTitle{SetSessionTitle: &pb.SetSessionTitle{Session: ref, Title: t}}}
}

func TestSessionTitle(t *testing.T) {
	th := newTestHub(t)
	if caps := welcomeCaps(t, th); !slices.Contains(caps, protocol.CapTitles) {
		t.Fatalf("caps %v", caps)
	}
	d := th.connect(t)
	report := func(id, title, renamedFrom string) {
		t.Helper()
		d.send(t, sessionsReport(&pb.DaemonSession{SessionId: id, Agent: "claude", Title: title, PaneId: "p1",
			HostStatus: pb.HostStatus_HOST_STATUS_WORKING, RenamedFrom: renamedFrom}))
	}
	key := th.skey("claude:pane-p1")
	ref := splitKey(key)
	want := func(what, title string, byUser bool, agent string) {
		t.Helper()
		waitFor(t, what, func() bool {
			s := th.fleet.session(key)
			return s.GetTitle() == title && s.GetTitleByUser() == byUser && s.GetAgentTitle() == agent
		})
	}

	report("claude:pane-p1", "guess the teacher", "")
	want("the agent's title", "guess the teacher", false, "guess the teacher")

	// The user's name wins over the agent's later titles.
	c := th.client(t, pb.DeviceRole_DEVICE_ROLE_LIMITED)
	if _, err := c.call(t, setTitle(ref, "  deploy\nthe gateway ")); err != nil {
		t.Fatal(err)
	}
	want("the user's name, on one line", "deploy the gateway", true, "guess the teacher")
	report("claude:pane-p1", "cherry-pick a PR", "")
	want("still the user's", "deploy the gateway", true, "cherry-pick a PR")

	// The same session under its new id keeps it.
	report("claude:s1", "cherry-pick a PR", "claude:pane-p1")
	key, ref = th.skey("claude:s1"), splitKey(th.skey("claude:s1"))
	want("renamed", "deploy the gateway", true, "cherry-pick a PR")

	// Given back: the agent's title shows again.
	if _, err := c.call(t, setTitle(ref, " ")); err != nil {
		t.Fatal(err)
	}
	want("given back", "cherry-pick a PR", false, "cherry-pick a PR")

	if _, err := c.call(t, setTitle(ref, strings.Repeat("火", maxTitle+1))); protocol.CodeOf(err) != protocol.CodeInvalid {
		t.Fatalf("too long: %v", err)
	}
	if _, err := c.call(t, setTitle(splitKey(th.skey("claude:nope")), "x")); protocol.CodeOf(err) != protocol.CodeNotFound {
		t.Fatalf("no such session: %v", err)
	}

	// Kept across a restart.
	if _, err := c.call(t, setTitle(ref, "篝火")); err != nil {
		t.Fatal(err)
	}
	want("set again", "篝火", true, "cherry-pick a PR")
	h2, err := New(th.store, nil)
	if err != nil {
		t.Fatal(err)
	}
	if s := h2.sessions[key].sum; s.Title != "篝火" || !s.TitleByUser || s.AgentTitle != "cherry-pick a PR" {
		t.Fatalf("after a restart %v", s)
	}
}

func TestHubLinkTitle(t *testing.T) {
	lp := newLinkPair(t, ownScope)
	lp.linked(t)
	rkey := lp.remote.skey("claude:a")
	report := func(title string) {
		lp.daemon.send(t, sessionsReport(&pb.DaemonSession{SessionId: "claude:a", Agent: "claude", Title: title, PaneId: "p1",
			HostStatus: pb.HostStatus_HOST_STATUS_IDLE}))
	}
	both := func(what, title string, byUser bool, agent string) {
		t.Helper()
		waitFor(t, what, func() bool {
			for _, s := range []*pb.SessionSummary{lp.remote.fleet.session(rkey), lp.agg.fleet.session(lp.key)} {
				if s.GetTitle() != title || s.GetTitleByUser() != byUser || s.GetAgentTitle() != agent {
					return false
				}
			}
			return true
		})
	}
	report("fix the bug")
	both("the remote agent's title", "fix the bug", false, "fix the bug")

	// Set on the aggregating hub: the remote hub keeps it.
	c := lp.agg.client(t, pb.DeviceRole_DEVICE_ROLE_OWNER)
	if _, err := c.call(t, setTitle(splitKey(lp.key), "login")); err != nil {
		t.Fatal(err)
	}
	both("the user's name", "login", true, "fix the bug")
	report("fix the login bug")
	both("the agent's new title under it", "login", true, "fix the login bug")

	// Given back on the remote hub's own app: so here too.
	r := lp.remote.client(t, pb.DeviceRole_DEVICE_ROLE_OWNER)
	if _, err := r.call(t, setTitle(splitKey(rkey), "")); err != nil {
		t.Fatal(err)
	}
	both("given back", "fix the login bug", false, "fix the login bug")
}
