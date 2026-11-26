package runtimetest

import (
	"context"
	"errors"
	"testing"
)

// SetWriteResult: an undelivered Write is not recorded and returns fn's error;
// a delivered one is recorded, reaches onWrite and still returns fn's error;
// FailNextWrite comes first; ResumeFrom keeps the setting; nil restores plain
// Writes.
func TestSetWriteResult(t *testing.T) {
	rt := NewReplayTransport()
	refused, late := errors.New("refused"), errors.New("late")
	var seen []string
	rt.SetOnWrite(func(p []byte, _ *ReplayTransport) { seen = append(seen, string(p)) })
	rt.SetWriteResult(func(p []byte) (bool, error) {
		switch string(p) {
		case "drop":
			return false, refused
		case "late":
			return true, late
		}
		return true, nil
	})
	ctx := context.Background()
	if err := rt.Write(ctx, []byte("drop")); !errors.Is(err, refused) {
		t.Fatalf("undelivered Write = %v, want fn's error", err)
	}
	if err := rt.Write(ctx, []byte("late")); !errors.Is(err, late) {
		t.Fatalf("delivered Write = %v, want fn's error", err)
	}
	if err := rt.Write(ctx, []byte("ok")); err != nil {
		t.Fatalf("plain Write = %v", err)
	}
	if got := rt.Writes(); len(got) != 2 || string(got[0]) != "late" || string(got[1]) != "ok" {
		t.Fatalf("recorded %q, want [late ok]: an undelivered Write is not recorded", got)
	}
	if len(seen) != 2 || seen[0] != "late" {
		t.Fatalf("onWrite saw %q, want [late ok]", seen)
	}
	first := errors.New("first")
	rt.FailNextWrite(first)
	if err := rt.Write(ctx, []byte("late")); !errors.Is(err, first) {
		t.Fatalf("FailNextWrite then Write = %v, want FailNextWrite's error first", err)
	}
	resumed := rt.ResumeFrom(0)
	if err := resumed.Write(ctx, []byte("drop")); !errors.Is(err, refused) {
		t.Fatalf("after ResumeFrom Write = %v, want fn still applied", err)
	}
	rt.SetWriteResult(nil)
	if err := rt.Write(ctx, []byte("drop")); err != nil {
		t.Fatalf("after SetWriteResult(nil) Write = %v", err)
	}
}

// In strict mode a delivered Write that does not match the recording returns the
// strict error, not fn's.
func TestSetWriteResultStrictMismatch(t *testing.T) {
	rt := NewReplayTransport(RecordingEntry{Dir: "out", Line: `{"type":"expected"}`})
	rt.SetStrict(true)
	late := errors.New("late")
	rt.SetWriteResult(func([]byte) (bool, error) { return true, late })
	err := rt.Write(context.Background(), []byte(`{"type":"other"}`))
	if err == nil || errors.Is(err, late) {
		t.Fatalf("strict mismatch Write = %v, want the strict error", err)
	}
	if len(rt.StrictErrors()) != 1 {
		t.Fatalf("strict errors %v, want one", rt.StrictErrors())
	}
}
