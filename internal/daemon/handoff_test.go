package daemon

import (
	"slices"
	"testing"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func TestFocusSession(t *testing.T) {
	r := newActionRig(t)
	if err := r.act.FocusSession(r.ctx, &pb.FocusSession{Session: s1}); err != nil {
		t.Fatal(err)
	}
	if n := countPrefix(r.host.sentLog(), "focus w1:p1"); n != 1 {
		t.Fatalf("focused %d times: %v", n, r.host.sentLog())
	}
	if err := r.act.FocusSession(r.ctx, &pb.FocusSession{Session: &pb.SessionRef{SessionId: "claude:gone"}}); err == nil {
		t.Fatal("focused a session that is not there")
	}
}

func TestWarp(t *testing.T) {
	r := newActionRig(t)
	r.srv.warp = r.act.Warp
	warp := func(target string) *WarpResponse {
		t.Helper()
		resp, err := Warp(r.sock, target)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}

	if resp := warp(""); len(resp.Sessions) != 0 || resp.Error != "" {
		t.Fatalf("nothing used from afar yet: %+v", resp)
	}
	// By the workspace's name, without having been used from afar.
	if resp := warp("PROJ"); resp.Focused == nil || resp.Focused.Pane != "w1:p1" {
		t.Fatalf("by workspace: %+v", resp)
	}
	if err := r.act.SendKeys(r.ctx, &pb.SendKeys{Session: s1, Keys: []string{"esc"}}); err != nil {
		t.Fatal(err)
	}
	resp := warp("")
	if len(resp.Sessions) != 1 || resp.Sessions[0].ID != "claude:s1" || resp.Sessions[0].RemoteAtMs == 0 {
		t.Fatalf("list: %+v", resp)
	}
	if resp := warp("1"); resp.Focused == nil || resp.Focused.ID != "claude:s1" {
		t.Fatalf("by number: %+v", resp)
	}
	if resp := warp("2"); resp.Error == "" || resp.Focused != nil {
		t.Fatalf("number out of the list: %+v", resp)
	}
	if resp := warp("s1"); resp.Focused == nil {
		t.Fatalf("by the agent's session id: %+v", resp)
	}
	if resp := warp("nothing like it"); resp.Error == "" {
		t.Fatalf("no match: %+v", resp)
	}
	if n := countPrefix(r.host.sentLog(), "focus w1:p1"); n != 3 {
		t.Fatalf("focused %d times, want 3", n)
	}
}

func TestMatchSessions(t *testing.T) {
	all := []WarpSession{
		{ID: "claude:abc123", Title: "Fix the login", Workspace: "web", Pane: "w1:p1"},
		{ID: "codex:abd999", Title: "Login page tests", Workspace: "web", Pane: "w2:p1"},
		{ID: "pi:zz", Title: "abc notes", Workspace: "notes", Pane: "w3:p1"},
	}
	ids := func(ss []WarpSession) (out []string) {
		for _, s := range ss {
			out = append(out, s.ID)
		}
		return out
	}
	for _, c := range []struct {
		target string
		want   []string
	}{
		{"w2:p1", []string{"codex:abd999"}},
		{"pi:zz", []string{"pi:zz"}},
		// An id's start wins over words in a title.
		{"abc", []string{"claude:abc123"}},
		{"ab", []string{"claude:abc123", "codex:abd999"}},
		{"login", []string{"claude:abc123", "codex:abd999"}},
		{"NOTES", []string{"pi:zz"}},
		{"nothing", nil},
	} {
		if got := ids(matchSessions(all, c.target)); !slices.Equal(got, c.want) {
			t.Errorf("%q: got %v, want %v", c.target, got, c.want)
		}
	}
}
