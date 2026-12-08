package hub

import (
	"context"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// resume asks the hub, as an owner's app, to resume session id; the
// device's own role, parent pane and task name go with it, to be ignored.
func (r *teamRig) resume(t *testing.T, c *fakeClient, id string) *pb.StartSession {
	t.Helper()
	if _, err := c.call(t, &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{
		MachineId: r.dev.ID, EnvId: "native", Launcher: "claude", Cwd: "/home/me/proj", ResumeAgentSessionId: id,
		Model: "opus", Role: pb.SessionRole_SESSION_ROLE_KEEPER, ParentPaneId: "w9:p9", TaskTitle: "sneaky",
	}}}); err != nil {
		t.Fatal(err)
	}
	select {
	case st := <-r.starts:
		return st
	case <-time.After(5 * time.Second):
		t.Fatalf("resuming %s started nothing", id)
		return nil
	}
}

// ended reports a session gone from its pane and waits for the hub to see it.
func (r *teamRig) ended(t *testing.T, id string) {
	t.Helper()
	r.put(t, &pb.DaemonSession{SessionId: id, HostStatus: pb.HostStatus_HOST_STATUS_NOT_RUNNING})
	waitFor(t, id+" ended", func() bool { return !running(r.sum(id)) })
}

// A team member ended and resumed in the app comes back in its place: the
// hub, not the app, tells the daemon its role, task name and, for a
// worker, the pane its leader runs in now.
func TestResumeKeepsTeamPlace(t *testing.T) {
	r := keeperLeaderWorker(t)
	c := r.client(t, pb.DeviceRole_DEVICE_ROLE_OWNER)
	r.put(t, &pb.DaemonSession{SessionId: "claude:s1", Agent: "claude", Launcher: "claude", Cwd: "/home/me/proj",
		Title: "tidepool parser rewrite", WorkspaceName: "proj", TabName: "parser", PaneId: "w1:p2", HostStatus: pb.HostStatus_HOST_STATUS_IDLE})
	waitFor(t, "leader title", func() bool { return r.sum("claude:s1").GetTitle() != "" })
	for _, id := range []string{"claude:s2", "claude:s1", "claude:k"} {
		r.ended(t, id)
	}

	if st := r.resume(t, c, "claude:k"); st.Role != pb.SessionRole_SESSION_ROLE_KEEPER || st.TaskTitle != "Keeper" ||
		st.ParentPaneId != "" || st.Model != "opus" {
		t.Fatalf("keeper %v", st)
	}
	r.put(t, &pb.DaemonSession{SessionId: "claude:k", Agent: "claude", Launcher: "claude", Cwd: "/home/me/proj",
		WorkspaceName: "proj", PaneId: "w2:p1", HostStatus: pb.HostStatus_HOST_STATUS_IDLE, TeamRole: pb.SessionRole_SESSION_ROLE_KEEPER})
	waitFor(t, "keeper back", func() bool { return running(r.sum("claude:k")) })

	// Its leader is not running: the worker gets no pane to go next to.
	if st := r.resume(t, c, "claude:s2"); st.Role != pb.SessionRole_SESSION_ROLE_WORKER || st.TaskTitle != "tests" || st.ParentPaneId != "" {
		t.Fatalf("worker without its leader %v", st)
	}

	if st := r.resume(t, c, "claude:s1"); st.Role != pb.SessionRole_SESSION_ROLE_LEADER || st.TaskTitle != "parser" ||
		st.ParentPaneId != "" {
		t.Fatalf("leader %v", st)
	}
	r.put(t, &pb.DaemonSession{SessionId: "claude:s1", Agent: "claude", Launcher: "claude", Cwd: "/home/me/proj",
		Title: "tidepool parser rewrite", WorkspaceName: "proj", PaneId: "w2:p2", HostStatus: pb.HostStatus_HOST_STATUS_IDLE,
		TeamRole: pb.SessionRole_SESSION_ROLE_LEADER})
	waitFor(t, "leader back", func() bool { return r.sum("claude:s1").GetPaneId() == "w2:p2" })

	// The leader came back in another pane: the worker goes next to that one.
	if st := r.resume(t, c, "claude:s2"); st.Role != pb.SessionRole_SESSION_ROLE_WORKER || st.TaskTitle != "tests" || st.ParentPaneId != "w2:p2" {
		t.Fatalf("worker %v", st)
	}
	r.put(t, &pb.DaemonSession{SessionId: "claude:s2", Agent: "claude", Cwd: "/home/me/proj", Title: "tests",
		WorkspaceName: "proj", PaneId: "w2:p3", HostStatus: pb.HostStatus_HOST_STATUS_WORKING,
		TeamRole: pb.SessionRole_SESSION_ROLE_WORKER, TeamParentPane: "w2:p2"})
	waitFor(t, "worker back", func() bool { return r.sum("claude:s2").GetPaneId() == "w2:p3" })

	for id, want := range map[string]string{
		"claude:k":  "SESSION_ROLE_KEEPER//false",
		"claude:s1": "SESSION_ROLE_LEADER/claude:k/false",
		"claude:s2": "SESSION_ROLE_WORKER/claude:s1/false",
	} {
		if got := r.place(id); got != want {
			t.Fatalf("%s after resume: %s", id, got)
		}
	}
}

// A session with no place in a team resumes as a plain one, whatever the
// app says; so does one the hub does not know, or one on another env.
func TestResumeWithoutRoleHasNone(t *testing.T) {
	r := keeperLeaderWorker(t)
	c := r.client(t, pb.DeviceRole_DEVICE_ROLE_OWNER)
	r.put(t, &pb.DaemonSession{SessionId: "claude:plain", Agent: "claude", Launcher: "claude", Cwd: "/home/me/proj",
		Title: "plain", WorkspaceName: "proj", PaneId: "w1:p8", HostStatus: pb.HostStatus_HOST_STATUS_IDLE})
	waitFor(t, "plain", func() bool { return r.sum("claude:plain") != nil })
	// It still runs in a terminal: the app gets that session back, and no
	// second agent starts on its conversation.
	reply, err := c.call(t, &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{
		MachineId: r.dev.ID, EnvId: "native", Launcher: "claude", Cwd: "/home/me/proj", ResumeAgentSessionId: "claude:plain",
	}}})
	if got := reply.GetSessionSummary().GetRef(); err != nil || got.GetSessionId() != "claude:plain" || got.GetEnvId() != "native" || len(r.starts) != 0 {
		t.Fatalf("running session: %v, %v", got, err)
	}
	// Ended, it is a session the hub does not know either.
	r.put(t, &pb.DaemonSession{SessionId: "claude:plain", HostStatus: pb.HostStatus_HOST_STATUS_NOT_RUNNING})
	waitFor(t, "plain gone", func() bool { return r.sum("claude:plain") == nil })
	for _, id := range []string{"claude:plain", "claude:unknown"} {
		if st := r.resume(t, c, id); st.Role != pb.SessionRole_SESSION_ROLE_UNSPECIFIED || st.ParentPaneId != "" || st.TaskTitle != "" {
			t.Fatalf("%s %v", id, st)
		}
	}

	// The worker's id under another env is not this worker.
	m := &pb.StartSession{MachineId: r.dev.ID, EnvId: "other", ResumeAgentSessionId: "claude:s2"}
	r.Hub.mu.Lock()
	r.resumedPlaceLocked(m)
	r.Hub.mu.Unlock()
	if m.Role != pb.SessionRole_SESSION_ROLE_UNSPECIFIED || m.ParentPaneId != "" || m.TaskTitle != "" {
		t.Fatalf("other env %v", m)
	}
}

// A StartSession over a hub link carries no team place either, resumed or
// not: teams do not reach over a link.
func TestStartSessionOverLinkHasNoRole(t *testing.T) {
	r := keeperLeaderWorker(t)
	p := &linkPeer{h: r.Hub, scope: LinkScope{All: true}, dev: &Device{ID: "l1", Role: pb.DeviceRole_DEVICE_ROLE_OWNER}}
	p.welcomed.Store(true)
	for _, resume := range []string{"", "claude:s2"} {
		if _, err := p.HandleRequest(context.Background(), &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{
			MachineId: r.dev.ID, EnvId: "native", Launcher: "claude", Cwd: "/home/me/proj", ResumeAgentSessionId: resume,
			Role: pb.SessionRole_SESSION_ROLE_WORKER, ParentPaneId: "w1:p2", TaskTitle: "sneaky",
		}}}); err != nil {
			t.Fatal(err)
		}
		if st := <-r.starts; st.Role != pb.SessionRole_SESSION_ROLE_UNSPECIFIED || st.ParentPaneId != "" || st.TaskTitle != "" || st.EnvId != "runtime" {
			t.Fatalf("resume %q forwarded %v", resume, st)
		}
	}

	// A session that still runs in a terminal stays there, over a link too.
	reply, err := p.HandleRequest(context.Background(), &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{
		MachineId: r.dev.ID, EnvId: "native", Launcher: "claude", Cwd: "/home/me/proj", ResumeAgentSessionId: "claude:k",
	}}})
	if err != nil || reply.GetSessionSummary().GetRef().GetEnvId() != "native" || len(r.starts) != 0 {
		t.Fatalf("running keeper: %v, %v", reply.GetSessionSummary().GetRef(), err)
	}

	// A link scoped to one environment does not reach the runtime beside it.
	narrow := &linkPeer{h: r.Hub, scope: LinkScope{Envs: []string{r.dev.ID + "/native"}}, dev: &Device{ID: "l2", Role: pb.DeviceRole_DEVICE_ROLE_OWNER}}
	narrow.welcomed.Store(true)
	_, err = narrow.HandleRequest(context.Background(), &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{
		MachineId: r.dev.ID, EnvId: "native", Launcher: "claude", Cwd: "/home/me/proj",
	}}})
	if protocol.CodeOf(err) != protocol.CodeForbidden || len(r.starts) != 0 {
		t.Fatalf("link scoped to herdr: %v", err)
	}
}
