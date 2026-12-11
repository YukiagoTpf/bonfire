package hub

import (
	"context"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"google.golang.org/protobuf/proto"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func TestF18bBackgroundCounts(t *testing.T) {
	h := newTestHub(t)
	m := newFleetMirror()
	for _, st := range []pb.SessionState{
		pb.SessionState_SESSION_STATE_NEEDS_YOU,
		pb.SessionState_SESSION_STATE_WORKING,
		pb.SessionState_SESSION_STATE_UNREAD,
	} {
		for _, hidden := range []bool{true, false} {
			id := st.String()
			s := &pb.SessionSummary{Ref: &pb.SessionRef{MachineId: h.dev.ID, EnvId: "native", SessionId: id}, State: st}
			if hidden {
				s.Ref.SessionId += "-hidden"
				s.HostStatus = pb.HostStatus_HOST_STATUS_PANE_UNVERIFIED
			}
			m.sessions[sessionKey(s.Ref)] = s
		}
	}
	ref := &pb.SessionRef{MachineId: h.dev.ID, EnvId: "native", SessionId: "SESSION_STATE_NEEDS_YOU-hidden"}
	card := &pb.Interaction{Id: "q", Session: ref, State: pb.InteractionState_INTERACTION_STATE_PENDING, Title: "Hidden question"}
	m.ixs[card.Id] = card
	t.Run("glance", func(t *testing.T) {
		g := glanceOf(h.ID, m.sessions, m.ixs, nil)
		if g.NeedsYou != 1 || g.Working != 1 || g.Unseen != 1 || len(g.Sessions) != 3 {
			t.Fatalf("glance counts hidden sessions: %+v", g)
		}
	})
	t.Run("summary", func(t *testing.T) {
		s := m.summary(10)
		if s.NeedsYou != 1 || s.Working != 1 || s.Unread != 1 || len(s.Top) != 3 || len(m.needing()) != 1 {
			t.Fatalf("summary counts hidden sessions: %+v, urgent: %v", s, m.needing())
		}
	})
	t.Run("live activity urgency", func(t *testing.T) {
		a := &liveActivities{h: h.Hub, machines: map[string]string{}}
		hidden := proto.CloneOf(m.sessions[sessionKey(ref)])
		hidden.State = pb.SessionState_SESSION_STATE_UNKNOWN
		a.apply(&pb.FleetUpdate{Full: true, Sessions: []*pb.SessionSummary{hidden}})
		if got := a.apply(&pb.FleetUpdate{Interactions: []*pb.Interaction{card}}); got != changeNone {
			t.Fatalf("hidden card triggered live activity change %v", got)
		}
	})
}

func TestF18bHubWaitingCounts(t *testing.T) {
	h := newTestHub(t)
	h.mu.Lock()
	defer h.mu.Unlock()
	add := func(id string) *pb.SessionSummary {
		s := h.sessionLocked(&pb.SessionRef{MachineId: h.dev.ID, EnvId: "native", SessionId: id}).sum
		s.HostStatus = pb.HostStatus_HOST_STATUS_IDLE
		return s
	}
	leader, visible, hidden := add("leader"), add("visible"), add("hidden")
	visible.Parent, hidden.Parent = leader.Ref, leader.Ref
	visible.Role, hidden.Role = pb.SessionRole_SESSION_ROLE_WORKER, pb.SessionRole_SESSION_ROLE_WORKER
	visible.PendingInteractions, hidden.PendingInteractions = 1, 1
	hidden.HostStatus = pb.HostStatus_HOST_STATUS_PANE_UNVERIFIED
	hidden.Attention = pb.Attention_ATTENTION_WAITING_ON_YOU
	for id, s := range map[string]*pb.SessionSummary{"visible": visible, "hidden": hidden} {
		h.ixs[id] = &interaction{ix: &pb.Interaction{Id: id, Session: s.Ref, State: pb.InteractionState_INTERACTION_STATE_PENDING}}
	}
	leader.Escalation = &pb.Escalation{From: hidden.Ref, InteractionId: "hidden"}
	leader.Attention = pb.Attention_ATTENTION_WAITING_ON_YOU
	if got := h.waitingCountLocked(); got != 1 {
		t.Errorf("space count = %d, want one visible ask", got)
	}
	if got := h.teamCountsLocked(sessionKey(leader.Ref)); got.GetWorkers() != 1 || got.GetWaiting() != 1 {
		t.Errorf("team counts hidden worker: %v", got)
	}
}

func TestF18bPendingCardVisibility(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newPushRig(t, nil)
		report := func(st pb.HostStatus) {
			troubleReport(r.testHub, &pb.DaemonSession{SessionId: "claude:a", Agent: "claude", HostStatus: st})
			synctest.Wait()
		}
		openQuestion(r.d, t, "q1")
		synctest.Wait()
		if got := r.fs.kinds(); !slices.Equal(got, []string{"needs_you"}) {
			t.Fatalf("first card pushes = %v", got)
		}
		report(pb.HostStatus_HOST_STATUS_PANE_UNVERIFIED)
		if m := r.fs.last(); m.Data["kind"] != "dismiss" || m.Data["ix"] != "q1" || m.CollapseKey != "i:q1" {
			t.Fatalf("hide dismissal: %+v", m)
		}
		if r.fleet.ix("q1").GetState() != pb.InteractionState_INTERACTION_STATE_PENDING {
			t.Fatal("hiding the session closed its pending card")
		}
		openQuestion(r.d, t, "q2")
		r.d.send(t, closedLocally("q2"))
		synctest.Wait()
		report(pb.HostStatus_HOST_STATUS_WORKING)
		report(pb.HostStatus_HOST_STATUS_PANE_UNVERIFIED)
		report(pb.HostStatus_HOST_STATUS_WORKING)
		if got := r.fs.kinds(); !slices.Equal(got, []string{"needs_you", "dismiss"}) {
			t.Fatalf("pushes after two hide and restore cycles = %v", got)
		}

		// A new card opened while hidden can still ring when first shown,
		// even if the older, already notified card is still pending.
		report(pb.HostStatus_HOST_STATUS_PANE_UNVERIFIED)
		r.clock.add(time.Second)
		openQuestion(r.d, t, "q3")
		synctest.Wait()
		report(pb.HostStatus_HOST_STATUS_WORKING)
		if got := r.fs.kinds(); !slices.Equal(got, []string{"needs_you", "dismiss", "needs_you"}) || r.fs.last().Data["ix"] != "q3" {
			t.Fatalf("first push for new card = %v, last = %+v", got, r.fs.last())
		}
	})
}

func TestF18bRestoreIsNotUrgent(t *testing.T) {
	h := newTestHub(t)
	a := &liveActivities{h: h.Hub, machines: map[string]string{}}
	p := &summaryPusher{h: h.Hub, mirror: newFleetMirror()}
	visible := &pb.SessionSummary{
		Ref:        &pb.SessionRef{MachineId: h.dev.ID, EnvId: "native", SessionId: "codex:a"},
		State:      pb.SessionState_SESSION_STATE_NEEDS_YOU,
		HostStatus: pb.HostStatus_HOST_STATUS_BLOCKED,
	}
	hidden := proto.CloneOf(visible)
	hidden.State, hidden.HostStatus = pb.SessionState_SESSION_STATE_UNKNOWN, pb.HostStatus_HOST_STATUS_PANE_UNVERIFIED
	card := &pb.Interaction{Id: "q1", Session: visible.Ref, State: pb.InteractionState_INTERACTION_STATE_PENDING}
	first := &pb.FleetUpdate{Full: true, Sessions: []*pb.SessionSummary{visible}, Interactions: []*pb.Interaction{card}}
	a.apply(first)
	p.mirror.apply(first)
	p.lastNeeds = p.mirror.needing()
	for range 2 {
		hide := &pb.FleetUpdate{Sessions: []*pb.SessionSummary{hidden}}
		a.apply(hide)
		p.mirror.apply(hide)
		p.send(p.mirror.summary(summaryTop), "", false)
		restore := &pb.FleetUpdate{Sessions: []*pb.SessionSummary{visible}}
		if c := a.apply(restore); c != changeSome || a.glance.NeedsYou != 1 {
			t.Errorf("Live Activity restore = %v, needs you = %d", c, a.glance.NeedsYou)
		}
		p.mirror.apply(restore)
		if p.newNeeds() {
			t.Error("Android summary treated restored session as newly waiting")
		}
		p.send(p.mirror.summary(summaryTop), "", false)
	}
	a.apply(&pb.FleetUpdate{Sessions: []*pb.SessionSummary{hidden}})
	newCard := proto.CloneOf(card)
	newCard.Id = "q2"
	if c := a.apply(&pb.FleetUpdate{Interactions: []*pb.Interaction{newCard}}); c != changeNone {
		t.Errorf("hidden new card produced update %v", c)
	}
	if c := a.apply(&pb.FleetUpdate{Sessions: []*pb.SessionSummary{visible}}); c != changeUrgent {
		t.Errorf("first visible new card produced update %v, want urgent", c)
	}
}

func TestF18bHiddenSessionPushPaths(t *testing.T) {
	for _, kind := range []string{"card", "turn done", "stall", "interruption", "mixed interruption", "plugin"} {
		t.Run(kind, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				th := newTestHub(t)
				fs := &fakeSender{}
				th.SetPushSender(pb.PushPlatform_PUSH_PLATFORM_FCM, fs)
				if err := th.store.PutPushTarget(PushTarget{
					DeviceID: th.dev.ID, Token: "tok", Platform: pb.PushPlatform_PUSH_PLATFORM_FCM,
					Prefs: &pb.PushPrefs{PushAtComputer: true},
				}); err != nil {
					t.Fatal(err)
				}
				ref := &pb.SessionRef{MachineId: th.dev.ID, EnvId: "native", SessionId: "codex:a"}
				key := sessionKey(ref)
				s := th.sessionLocked(ref).sum
				s.HostStatus = pb.HostStatus_HOST_STATUS_PANE_UNVERIFIED
				// Even if a cached display state or incident is stale, the
				// host status must veto a notification.
				s.State, s.LastTurnEndedAtMs, s.LastTurnDurationMs = pb.SessionState_SESSION_STATE_UNREAD, 1, 150_000
				p := &pusher{h: th.Hub, sessions: map[string]*pb.SessionSummary{key: s},
					troubleBatches: map[string]*pendingTroublePush{}}
				switch kind {
				case "card":
					p.needsYou(&pb.Interaction{Id: "q", Session: ref, State: pb.InteractionState_INTERACTION_STATE_PENDING})
				case "turn done":
					p.turnDone(key, s.LastTurnEndedAtMs)
				case "stall":
					s.Trouble = &pb.SessionTrouble{Kind: stalledTrouble, SinceMs: th.now().Add(-time.Minute).UnixMilli(), Step: 2}
					p.scheduleTroubleLocked(s, nil, false)
				case "interruption", "mixed interruption":
					s.Trouble = &pb.SessionTrouble{Kind: interruptedTrouble, SinceMs: th.now().UnixMilli()}
					members := []string{key}
					if kind == "mixed interruption" {
						s.Trouble.BatchId, s.Trouble.BatchSize = "restart", 2
						other := proto.CloneOf(ref)
						other.SessionId = "claude:b"
						visible := th.sessionLocked(other).sum
						visible.HostStatus = pb.HostStatus_HOST_STATUS_NOT_RUNNING
						visible.Trouble = proto.CloneOf(s.Trouble)
						p.sessions[sessionKey(other)] = visible
						members = append(members, sessionKey(other))
					}
					p.troubleBatches[interruptPushKey(s)] = &pendingTroublePush{members: members}
					p.pushInterrupted(interruptPushKey(s))
				case "plugin":
					if err := th.pluginNotification(context.Background(), &pb.HubPluginNotify{
						Target: &pb.HubPluginNotify_Session{Session: ref}, Level: pb.HubPluginNotificationLevel_HUB_PLUGIN_NOTIFICATION_LEVEL_ATTENTION,
						Title: "Question", Body: "Check the logs.",
					}); err != nil {
						t.Fatal(err)
					}
				}
				synctest.Wait()
				if kind == "mixed interruption" {
					if got := fs.kinds(); !slices.Equal(got, []string{"trouble"}) {
						t.Fatalf("mixed batch pushes %v, want one visible interruption", got)
					}
					if d := fs.last().Data; d["session"] != th.skey("claude:b") || d["batch_size"] != "1" {
						t.Fatalf("mixed batch contains a hidden interruption: %v", d)
					}
					return
				}
				if got := fs.kinds(); len(got) != 0 {
					t.Fatalf("hidden session pushed %v", got)
				}
			})
		})
	}
}
