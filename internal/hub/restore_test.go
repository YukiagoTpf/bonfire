package hub

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func TestRestoreDraft(t *testing.T) {
	r := newTermRig(t)
	if !protocol.HasCap(r.d.welcome.GetCapabilities(), protocol.CapRestoreDraft) {
		t.Fatal("hub did not advertise draft restoration")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	call := func(d *fakeDaemon, sid, text string) (*pb.RestoreDraftResult, error) {
		reply, err := d.conn.Call(ctx, &pb.Envelope{Body: &pb.Envelope_RestoreDraft{RestoreDraft: &pb.RestoreDraft{
			EnvId: r.ref.GetEnvId(), SessionId: sid, Text: text,
		}}})
		return reply.GetRestoreDraftResult(), err
	}
	key := sessionKey(r.ref)
	draft := func() *pb.Draft { return r.fleet.session(key).GetDraft() }
	const restored = "try again"
	checkTaken := func(at int64) {
		t.Helper()
		if result, err := call(r.d, r.ref.GetSessionId(), restored); err != nil || !result.GetTaken() {
			t.Fatalf("restore = %v, %v", result, err)
		}
		waitFor(t, "published restored draft", func() bool { return draft().GetEditedAtMs() == at })
		if d := draft(); d.GetText() != restored || d.GetDeviceId() != r.dev.ID || d.GetDeviceName() != r.dev.Name {
			t.Fatalf("draft = %v", d)
		}
	}
	now := r.clock.now().UnixMilli()
	if result, err := call(r.d, r.ref.GetSessionId(), strings.Repeat("你", maxDraft/3+1)); err != nil || result == nil || result.GetTaken() {
		t.Fatalf("oversized draft = %v, %v", result, err)
	}
	checkTaken(now)     // no draft
	checkTaken(now + 1) // same text, clock has not advanced
	if err := r.saveDraft(phoneA, &pb.SaveDraft{Session: r.ref, EditedAtMs: now + 100}); err != nil {
		t.Fatal(err)
	}
	checkTaken(now + 101) // an empty draft from a device with a faster clock

	if result, err := call(r.d, r.ref.GetSessionId(), "different"); err != nil || result == nil || result.GetTaken() {
		t.Fatalf("conflicting draft = %v, %v", result, err)
	}
	bad := "claude:unknown"
	if _, err := call(r.d, bad, restored); protocol.CodeOf(err) != protocol.CodeNotFound {
		t.Fatalf("unknown session = %v", err)
	}
	other := r.connectDev(t, &Device{ID: "other-machine", Name: "test computer", Role: pb.DeviceRole_DEVICE_ROLE_MACHINE}, nil)
	if _, err := call(other, r.ref.GetSessionId(), restored); protocol.CodeOf(err) != protocol.CodeNotFound {
		t.Fatalf("foreign session = %v", err)
	}
	h2 := reloadHub(t, r.store)
	if d := h2.sessions[key].sum.GetDraft(); d.GetText() != restored || d.GetEditedAtMs() != now+101 {
		t.Fatalf("saved draft = %v", d)
	}
}
