package runtimeenv

import (
	"testing"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func TestLocalAttention(t *testing.T) {
	e := &Env{sessions: map[string]*rtSession{
		"running": {hostStatus: pb.HostStatus_HOST_STATUS_WORKING},
		"waiting": {hostStatus: pb.HostStatus_HOST_STATUS_BLOCKED},
		"ended":   {hostStatus: pb.HostStatus_HOST_STATUS_WORKING, closed: true},
		"asleep":  {hostStatus: pb.HostStatus_HOST_STATUS_BLOCKED, sleeping: true},
	}}
	if working, waiting := e.LocalAttention(); working != 1 || waiting != 1 {
		t.Fatalf("got %d working and %d waiting, want one of each", working, waiting)
	}
}
