package protocol

import (
	"context"
	"errors"
	"testing"
)

// TestPipeNoFramesAfterClose is the ordering TestPendingCallFailsInFlightOnClose
// flakes on: after Close, WriteFrame must not succeed (a cancelled handler's
// internal error reply would otherwise land in the buffer) and ReadFrame must
// not deliver that late frame. WebSocket Write after Close returns net.ErrClosed;
// only this in-memory Pipe used to pick the buffered send at random.
func TestPipeNoFramesAfterClose(t *testing.T) {
	ctx := context.Background()
	for i := 0; i < 200; i++ {
		a, b := Pipe()
		if err := a.Close(""); err != nil {
			t.Fatal(err)
		}
		werr := b.WriteFrame(ctx, []byte("late"))
		got, rerr := a.ReadFrame(ctx)
		b.Close("")
		if werr == nil {
			t.Fatalf("iteration %d: write after close succeeded", i)
		}
		if !errors.Is(werr, errPipeClosed) {
			t.Fatalf("iteration %d: write after close: %v", i, werr)
		}
		if rerr == nil {
			t.Fatalf("iteration %d: read after close delivered %q", i, got)
		}
	}
}

func TestPipeReadsQueuedFrameAfterClose(t *testing.T) {
	ctx := context.Background()
	a, b := Pipe()
	if err := b.WriteFrame(ctx, []byte("early")); err != nil {
		t.Fatal(err)
	}
	if err := a.Close(""); err != nil {
		t.Fatal(err)
	}
	got, err := a.ReadFrame(ctx)
	if err != nil || string(got) != "early" {
		t.Fatalf("queued frame: got %q %v", got, err)
	}
	if _, err := a.ReadFrame(ctx); !errors.Is(err, errPipeClosed) {
		t.Fatalf("second read: %v", err)
	}
}
