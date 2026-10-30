package client

import (
	"strings"
	"testing"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func TestFindSession(t *testing.T) {
	f := NewFleet()
	f.Apply(&pb.FleetUpdate{Rev: 1, Full: true, Sessions: []*pb.SessionSummary{
		{Ref: &pb.SessionRef{MachineId: "m1", EnvId: "native", SessionId: "claude:1a2b"}, Title: "fix the build", HostStatus: pb.HostStatus_HOST_STATUS_IDLE},
		{Ref: &pb.SessionRef{MachineId: "m1", EnvId: "native", SessionId: "claude:1a9z"}, Title: "old build", HostStatus: pb.HostStatus_HOST_STATUS_NOT_RUNNING},
		{Ref: &pb.SessionRef{MachineId: "m1", EnvId: "native", SessionId: "claude:1a3c"}, Title: "tests"},
		{Ref: &pb.SessionRef{MachineId: "m1", EnvId: "native", SessionId: "codex:77"}, Title: "docs"},
	}})
	for q, want := range map[string]string{
		"m1/native/codex:77": "codex:77",
		"1a2b":               "claude:1a2b",
		"DOCS":               "codex:77",
		"build":              "claude:1a2b", // the running one wins
	} {
		s, err := f.FindSession(q)
		if err != nil || s.Ref.SessionId != want {
			t.Errorf("%q: got %v %v, want %s", q, s.GetRef().GetSessionId(), err, want)
		}
	}
	if _, err := f.FindSession("1a"); err == nil || !strings.Contains(err.Error(), "several") {
		t.Errorf("ambiguous query: %v", err)
	}
	f.Apply(&pb.FleetUpdate{Rev: 2, Deleted: []*pb.Deleted{{Kind: "session", Key: "m1/native/codex:77"}}})
	if _, err := f.FindSession("docs"); err == nil {
		t.Error("deleted sessions must be gone")
	}
}
