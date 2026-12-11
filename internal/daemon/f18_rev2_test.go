package daemon

import (
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func requireRev2QuietEnd(t *testing.T, r *rev1Rig, id string) {
	t.Helper()
	if s := r.summary(t, id); s != nil && (s.GetHostStatus() != pb.HostStatus_HOST_STATUS_NOT_RUNNING || s.GetTrouble() != nil) {
		t.Fatalf("%s did not end quietly: %v", id, s)
	}
}

func requireRev2Unverified(t *testing.T, r *rev1Rig, id string) {
	t.Helper()
	s := r.summary(t, id)
	if s.GetHostStatus() != pb.HostStatus_HOST_STATUS_PANE_UNVERIFIED || s.GetPaneId() != "" || s.GetTrouble() != nil {
		t.Fatalf("%s did not stay unverified: %v", id, s)
	}
}

func TestF18Rev2StaleClaimsExpireInOpenFolder(t *testing.T) {
	r := newRev1Rig(t, nil)
	now := time.Unix(1800000000, 0)
	r.env.now = func() time.Time { return now }
	r.step(t, "x", "x")
	now = now.Add(20 * time.Second)
	r.step(t, "y", "y")
	now = now.Add(10 * time.Second)
	r.step(t, "y")
	now = now.Add(89 * time.Second)
	r.step(t, "y")
	requireRev2Unverified(t, r, "x")
	now = now.Add(time.Second)
	r.step(t, "y")
	requireRev2QuietEnd(t, r, "x")
	if s := r.summary(t, "y"); s.GetHostStatus() != pb.HostStatus_HOST_STATUS_WORKING {
		t.Fatalf("surviving pane did not stay active: %v", s)
	}
}

func TestF18Rev2NewClaimWaitsForStability(t *testing.T) {
	r := newRev1Rig(t, nil)
	now := time.Unix(1800000000, 0)
	r.env.now = func() time.Time { return now }
	act := NewActions(r.env, &Config{}, []agent.Adapter{r.env.adapters["codex"]}, "", "", nil)
	r.step(t, "z", "z")
	now = now.Add(10 * time.Second)
	r.step(t, "w", "y")
	requireRev2Unverified(t, r, "w")
	if err := sendTestCodexKey(t, act, "w"); refusalOf(err) != pb.Refusal_REFUSAL_PANE_UNVERIFIED || !typedNothing(err) {
		t.Fatalf("the new claim could write before it stabilized: %v", err)
	}
	// Closing the other pane does not make a brand-new, unproven ID safe.
	for range 2 {
		now = now.Add(20 * time.Second)
		r.step(t, "w")
		requireRev2Unverified(t, r, "w")
	}
	now = now.Add(5 * time.Second)
	r.step(t, "w")
	if err := sendTestCodexKey(t, act, "w"); err != nil {
		t.Fatalf("stable claim did not recover: %v", err)
	}
	if got := r.host.sentLog(); len(got) != 1 || got[0] != "keys w1:p1 esc" {
		t.Fatalf("unexpected writes: %q", got)
	}
}

func TestF18Rev2RestartDuringFlap(t *testing.T) {
	r := newRev1Rig(t, nil)
	r.host.instance("same-server")
	r.step(t, "z")
	r.step(t, "z", "y")
	if s := r.summary(t, "z"); s.GetHostStatus() != pb.HostStatus_HOST_STATUS_WORKING {
		t.Fatalf("session was not bound before restart: %v", s)
	}
	key := r.dev.ID + "/native/codex:z"
	stream, err := r.store.Stream(key)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.link.Notify(t.Context(), &pb.Envelope{Body: &pb.Envelope_ItemsReport{ItemsReport: &pb.ItemsReport{
		EnvId: "native", SessionId: "codex:z", History: stream.History, PrevCursor: stream.Cursor, Cursor: "open",
		Items: []*pb.Item{{TurnStart: true, Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, Text: "Check this."}},
	}}}); err != nil {
		t.Fatal(err)
	}
	r.flush(t)
	if err := r.link.Close("restart daemon"); err != nil {
		t.Fatal(err)
	}
	r.env = NewEnv("native", r.host, []agent.Adapter{r.env.adapters["codex"]}, nil)
	r.connect(t)
	r.step(t, "y", "y")
	requireRev2Unverified(t, r, "z")
	r.env.reported = nil
	r.step(t, "y", "y")
	requireRev2Unverified(t, r, "z")
	if turns, err := r.store.Turns(key, 0, 1); err != nil || len(turns) != 1 || turns[0].State != pb.TurnState_TURN_STATE_RUNNING {
		t.Fatalf("reconnect changed the open turn: %v, %v", turns, err)
	}
	r.step(t, "y")
	requireRev2QuietEnd(t, r, "z")
	if s := r.summary(t, "y"); s.GetHostStatus() != pb.HostStatus_HOST_STATUS_WORKING {
		t.Fatalf("surviving pane did not recover: %v", s)
	}
}

func TestF18Rev2IncompleteSnapshotKeepsOldClaims(t *testing.T) {
	r := newRev1Rig(t, nil)
	now := time.Unix(1800000000, 0)
	r.env.now = func() time.Time { return now }
	act := NewActions(r.env, &Config{}, []agent.Adapter{r.env.adapters["codex"]}, "", "", nil)
	r.step(t, "x")
	r.step(t, "x", "y")
	r.host.processUnavailable = "w1:p2"
	r.step(t, "y", "y")
	requireRev2Unverified(t, r, "x")
	requireRev2Unverified(t, r, "y")
	if err := sendTestCodexKey(t, act, "y"); refusalOf(err) != pb.Refusal_REFUSAL_PANE_UNVERIFIED || !typedNothing(err) {
		t.Fatalf("the incomplete snapshot allowed an input: %v", err)
	}
	r.host.processUnavailable = ""
	r.step(t, "x", "y")
	for _, d := range []time.Duration{20 * time.Second, 20 * time.Second, 5 * time.Second} {
		now = now.Add(d)
		r.step(t, "x", "y")
	}
	for id, pane := range map[string]string{"x": "w1:p1", "y": "w1:p2"} {
		s := r.summary(t, id)
		if s.GetHostStatus() != pb.HostStatus_HOST_STATUS_WORKING || s.GetPaneId() != pane ||
			s.GetTrouble() != nil || s.GetContinuedBy() != "" {
			t.Errorf("%s did not recover to %s: %v", id, pane, s)
		}
	}
}
