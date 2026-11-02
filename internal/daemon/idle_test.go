package daemon

import (
	"context"
	"os"
	"testing"
	"time"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func TestParseHIDIdle(t *testing.T) {
	b, err := os.ReadFile("testdata/ioreg-hididle.txt")
	if err != nil {
		t.Fatal(err)
	}
	d, ok := parseHIDIdle(string(b))
	if !ok || d != 168044787500*time.Nanosecond {
		t.Fatalf("idle %v %v", d, ok)
	}
	if _, ok := parseHIDIdle("+-o IOHIDSystem\n"); ok {
		t.Fatal("no HIDIdleTime, yet known")
	}
}

// The machine answers, not an environment: no session, no routing.
func TestInputIdleIsTheMachines(t *testing.T) {
	h := &HubLink{}
	reply, err := h.HandleRequest(context.Background(), &pb.Envelope{Body: &pb.Envelope_InputIdleRequest{InputIdleRequest: &pb.InputIdleRequest{}}})
	if err != nil || reply.GetInputIdle() == nil {
		t.Fatalf("reply %v, %v", reply, err)
	}
}
