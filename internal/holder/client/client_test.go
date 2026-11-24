package client

import (
	"path/filepath"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/holder/discovery"
	"github.com/YukiagoTpf/bonfire/internal/holder/protocol"
	"github.com/YukiagoTpf/bonfire/internal/holder/spool"
)

func TestReadCompletedReplaysRetainedSpool(t *testing.T) {
	sessionDir := t.TempDir()
	store, err := spool.OpenNew(filepath.Join(sessionDir, "records.log"), spool.DefaultCompactThreshold)
	if err != nil {
		t.Fatal(err)
	}
	for _, record := range []protocol.Record{
		{Stream: "stdout", Data: []byte("done\n")},
		{Stream: "exit", Data: []byte(`{"code":0}`)},
	} {
		if _, err := store.Append(record); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	entry := discovery.Entry{
		SessionDir: sessionDir,
		Metadata:   discovery.Metadata{HolderID: "holder", Status: discovery.StatusCompletedUnacked},
	}
	frames, err := ReadCompleted(entry, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(frames) != 2 || frames[0].Seq != 1 || frames[1].Stream != StreamExit {
		t.Fatalf("frames: %+v", frames)
	}
	frames, err = ReadCompleted(entry, 1)
	if err != nil || len(frames) != 1 || frames[0].Seq != 2 {
		t.Fatalf("resumed frames: %+v, %v", frames, err)
	}
	entry.Metadata.Status = discovery.StatusTerminated
	frames, err = ReadCompleted(entry, 0)
	if err != nil || len(frames) != 2 || frames[1].Stream != StreamExit {
		t.Fatalf("terminated frames: %+v, %v", frames, err)
	}
	entry.Metadata = discovery.Metadata{
		HolderID: "holder", Status: discovery.StatusRunning, PID: 1 << 30,
		Socket: filepath.Join(sessionDir, "missing.sock"),
	}
	frames, err = ReadCompleted(entry, 0)
	if err != nil || len(frames) != 2 {
		t.Fatalf("confirmed-dead running frames: %+v, %v", frames, err)
	}
}
