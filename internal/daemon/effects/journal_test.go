package effects

import (
	"errors"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func TestConcurrentReceipts(t *testing.T) {
	home := t.TempDir()
	j := New(home, "effects")
	var calls atomic.Int32
	release := make(chan struct{})
	start := &pb.Envelope{Body: &pb.Envelope_SessionSummary{SessionSummary: &pb.SessionSummary{Ref: &pb.SessionRef{SessionId: "chosen"}}}}
	run := func() (*pb.Envelope, error) { calls.Add(1); <-release; return start, nil }
	done := make(chan error, 8)
	for range 8 {
		go func() {
			got, err := j.Do(t.Context(), "launch", false, run)
			if err == nil && !proto.Equal(got, start) {
				err = errors.New("different launch result")
			}
			done <- err
		}()
	}
	close(release)
	for range 8 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	got, err := New(home, "effects").Do(t.Context(), "launch", false, run)
	if err != nil || !proto.Equal(got, start) || calls.Load() != 1 {
		t.Fatalf("reopened: %v %v calls %d", got, err, calls.Load())
	}
}

func TestUncertainAndFailedEffects(t *testing.T) {
	home := t.TempDir()
	j := New(home, "effects")
	fail := func() (*pb.Envelope, error) { return nil, protocol.Errorf(protocol.CodeInvalid, "no such launcher") }
	never := func() (*pb.Envelope, error) { t.Fatal("repeated an effect"); return nil, nil }
	if _, err := j.Do(t.Context(), "no", false, fail); protocol.CodeOf(err) != protocol.CodeInvalid {
		t.Fatal(err)
	}
	if _, err := New(home, "effects").Do(t.Context(), "no", false, never); protocol.CodeOf(err) != protocol.CodeInvalid {
		t.Fatal(err)
	}
	if err := j.write(j.path("in-progress"), record{Version: 1}, 0); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(j.path("corrupt"), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"in-progress", "corrupt"} {
		_, err := New(home, "effects").Do(t.Context(), id, false, never)
		var pe *protocol.Error
		if !errors.As(err, &pe) || !pe.Msg.InFlight || pe.Msg.GetRefusal().GetDelivery() != pb.Delivery_DELIVERY_UNKNOWN {
			t.Fatalf("unsafe ambiguous result: %v", err)
		}
	}
}

func TestBoundedReceipts(t *testing.T) {
	home := t.TempDir()
	j := New(home, "effects")
	run := func() (*pb.Envelope, error) { return &pb.Envelope{Body: &pb.Envelope_Ok{Ok: &pb.Ok{}}}, nil }
	if _, err := j.Do(t.Context(), "old", false, run); err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-lifetime - time.Hour)
	if err := os.Chtimes(j.path("old"), past, past); err != nil {
		t.Fatal(err)
	}
	j = New(home, "effects")
	if _, err := j.Do(t.Context(), "new", false, run); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(j.path("old")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("old receipt not removed: %v", err)
	}
	j.count = maxEntries
	never := func() (*pb.Envelope, error) { t.Fatal("unexpected dispatch"); return nil, nil }
	if _, err := j.Do(t.Context(), "new", false, never); err != nil {
		t.Fatalf("lost current receipt: %v", err)
	}
	if _, err := j.Do(t.Context(), "full", false, never); err == nil {
		t.Fatal("accepted work without space")
	}
}
