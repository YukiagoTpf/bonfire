package daemon

import (
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/protocol"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/agent/claude"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func TestOrchDaemonReplay(t *testing.T) {
	r := newActionRig(t)
	r.host.setScreen("w1:p1", screenOf(t, "idle_fresh"))
	for range 2 {
		act := NewActions(r.env, r.cfg, []agent.Adapter{&claude.Adapter{ConfigDir: t.TempDir()}}, r.act.stateDir, "", nil)
		got, err := act.SendMessage(r.ctx, &pb.SendMessage{Session: s1, Text: "run the tests", ClientMsgId: "m1", EffectId: "effect-1"})
		if err != nil || got.GetDelivery() != pb.Delivery_DELIVERY_YES {
			t.Fatalf("send %v %v", got, err)
		}
	}
	if n := countPrefix(r.host.sentLog(), "prompt w1:p1 run the tests"); n != 1 {
		t.Fatalf("typed %d times after restart", n)
	}
}

func TestOrchEffectCapabilityAndRestart(t *testing.T) {
	r := newActionRig(t)
	env := &fakeLocalEnv{id: "runtime"}
	req := &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{EnvId: "runtime", EffectId: "fixed"}}}
	for range 2 {
		link := NewHubLink(nil, r.env, r.ix, nil, r.act, nil, nil)
		if err := link.AddEnv(env); err != nil {
			t.Fatal(err)
		}
		if !protocol.HasCap(link.hello().Capabilities, "effect_ids") {
			t.Fatal("missing effect capability")
		}
		rep, err := link.HandleRequest(t.Context(), req)
		if err != nil || rep.GetOk() == nil {
			t.Fatalf("launch %v %v", rep, err)
		}
	}
	if len(env.reqs) != 1 {
		t.Fatalf("launched %d times", len(env.reqs))
	}
}
