package effects

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func seedReceipt(t *testing.T, j *Journal, key string, age time.Duration, done bool) {
	t.Helper()
	data, err := json.Marshal(record{Version: 1, Started: time.Now().Add(-age).UnixMilli(), Done: done})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(j.path(key), data, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestReceiptCapacity(t *testing.T) {
	j := New(t.TempDir(), "effects")
	if err := os.MkdirAll(j.dir, 0700); err != nil {
		t.Fatal(err)
	}
	// File creation order differs from Started order. Most files share
	// the same young fixture to exercise the real entry limit cheaply.
	seedReceipt(t, j, "young", time.Hour, true)
	seedReceipt(t, j, "interrupted", 5*24*time.Hour, false)
	seedReceipt(t, j, "second", 30*time.Hour, true)
	seedReceipt(t, j, "first", 48*time.Hour, true)
	source := j.path("young")
	for i := 4; i < maxEntries; i++ {
		// Keep each file below the per-inode link limit on all platforms.
		if i%256 == 0 {
			key := fmt.Sprint(i)
			seedReceipt(t, j, key, time.Hour, true)
			source = j.path(key)
			continue
		}
		if err := os.Link(source, filepath.Join(j.dir, fmt.Sprintf("%d.json", i))); err != nil {
			t.Fatal(err)
		}
	}
	calls := 0
	send := func(id string) error {
		_, err := j.Send(t.Context(), "session", id, func() (*pb.SendResult, error) {
			calls++
			return &pb.SendResult{Delivery: pb.Delivery_DELIVERY_YES}, nil
		})
		return err
	}
	for _, id := range []string{"first", "second"} {
		if err := send(id); err != nil {
			t.Fatalf("failed to evict %s: %v", id, err)
		}
		if _, err := os.Stat(j.path(id)); !errors.Is(err, os.ErrNotExist) || j.count != maxEntries {
			t.Fatalf("wrong eviction for %s: stat %v, count %d", id, err, j.count)
		}
	}
	if err := send("full"); err == nil || calls != 2 {
		t.Fatalf("protected receipts displaced: %v, calls %d", err, calls)
	}
	for _, id := range []string{"young", "interrupted"} {
		if _, err := os.Stat(j.path(id)); err != nil {
			t.Fatal(err)
		}
	}
	if err := send("first"); err != nil || calls != 2 {
		t.Fatalf("duplicate at capacity: %v, calls %d", err, calls)
	}
}

func TestReceiptBytePressure(t *testing.T) {
	for _, room := range []int64{0, 75} {
		t.Run(fmt.Sprint(room), func(t *testing.T) {
			j := New(t.TempDir(), "effects")
			if err := os.MkdirAll(j.dir, 0700); err != nil {
				t.Fatal(err)
			}
			seedReceipt(t, j, "old", 2*24*time.Hour, true)
			seedReceipt(t, j, "older", 3*24*time.Hour, true)
			seedReceipt(t, j, "young", 23*time.Hour, true)
			if err := j.sweep(time.Now()); err != nil {
				t.Fatal(err)
			}
			// Exercise both reservation and growth from marker to reply.
			j.bytes = maxBytes - room
			_, err := j.Do(t.Context(), "new", false, func() (*pb.Envelope, error) {
				return &pb.Envelope{Body: &pb.Envelope_SessionSummary{SessionSummary: &pb.SessionSummary{Title: "a sufficiently long title"}}}, nil
			})
			if err != nil || j.bytes > maxBytes {
				t.Fatalf("byte pressure: %v, bytes %d", err, j.bytes)
			}
			if _, err := os.Stat(j.path("older")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("oldest retained: %v", err)
			}
			if _, err := os.Stat(j.path("young")); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestReceiptDirectorySync(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("requires unprivileged Unix directory permissions")
	}
	j := New(t.TempDir(), "effects")
	if err := j.sweep(time.Now()); err != nil {
		t.Fatal(err)
	}
	// Allow creation and rename, deny opening the directory for sync.
	if err := os.Chmod(j.dir, 0300); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(j.dir, 0700)
	called := false
	_, err := j.Do(t.Context(), "sync", false, func() (*pb.Envelope, error) {
		called = true
		return nil, nil
	})
	if err == nil || called {
		t.Fatalf("ran without a durable marker: called %v, error %v", called, err)
	}
	if err := os.Chmod(j.dir, 0700); err != nil {
		t.Fatal(err)
	}
	_, err = j.Do(t.Context(), "final", false, func() (*pb.Envelope, error) {
		called = true
		if err := os.Chmod(j.dir, 0300); err != nil {
			t.Fatal(err)
		}
		return &pb.Envelope{Body: &pb.Envelope_Ok{Ok: &pb.Ok{}}}, nil
	})
	var pe *protocol.Error
	if !called || !errors.As(err, &pe) || !pe.Msg.InFlight {
		t.Fatalf("acknowledged an unsynced result: called %v, error %v", called, err)
	}
}
