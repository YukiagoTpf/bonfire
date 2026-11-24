package holder

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/holder/discovery"
	"github.com/YukiagoTpf/bonfire/internal/holder/protocol"
	"github.com/YukiagoTpf/bonfire/internal/holder/spool"
)

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) {
	return 0, errors.New("connection closed")
}

func TestEncodeRecordMakesSequenceAckableBeforeWrite(t *testing.T) {
	client := &connectedClient{}
	client.highestSent.Store(7)
	record := protocol.Record{Type: "record", Seq: 8, Stream: "stdout", Data: []byte("hello")}
	if err := encodeRecord(client, json.NewEncoder(failingWriter{}), record); err == nil {
		t.Fatal("failed encode passed")
	}
	if sent := client.highestSent.Load(); sent != 8 {
		t.Fatalf("highest sent while encode was attempted = %d, want 8", sent)
	}

	var output bytes.Buffer
	if err := encodeRecord(client, json.NewEncoder(&output), record); err != nil {
		t.Fatal(err)
	}
	if sent := client.highestSent.Load(); sent != 8 {
		t.Fatalf("highest sent after successful encode = %d, want 8", sent)
	}
}

func TestCleanupDoesNotDeleteReplacementHolderFiles(t *testing.T) {
	sessionDir := t.TempDir()
	oldID := "old-holder"
	newID := "new-holder"
	metadataPath := discovery.Path(sessionDir)
	newLog := filepath.Join(sessionDir, "holder-"+newID+".log")
	oldLog := filepath.Join(sessionDir, "holder-"+oldID+".log")
	socketPath := filepath.Join(sessionDir, oldID+".sock")
	for _, path := range []string{newLog, oldLog, socketPath} {
		if err := os.WriteFile(path, []byte(path), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := discovery.Write(metadataPath, discovery.Metadata{
		HolderID: newID,
		Socket:   filepath.Join(sessionDir, newID+".sock"),
		Status:   discovery.StatusRunning,
	}); err != nil {
		t.Fatal(err)
	}
	store, err := spool.OpenNew(filepath.Join(sessionDir, recordsName), spool.DefaultCompactThreshold)
	if err != nil {
		t.Fatal(err)
	}
	server := &server{
		config:       Config{HolderID: oldID, SessionDir: sessionDir, LogPath: oldLog},
		metadataPath: metadataPath,
		socketPath:   socketPath,
		store:        store,
		logger:       slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	server.cleanupAcknowledgedFiles()

	for _, path := range []string{metadataPath, newLog, filepath.Join(sessionDir, recordsName), sessionDir} {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("replacement path %s was removed: %v", path, err)
		}
	}
	for _, path := range []string{oldLog, socketPath} {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("old holder path %s remains: %v", path, err)
		}
	}
}

func TestCleanupDoesNotDeleteReplacementSpool(t *testing.T) {
	sessionDir := t.TempDir()
	metadataPath := discovery.Path(sessionDir)
	if err := discovery.Write(metadataPath, discovery.Metadata{HolderID: "holder", Status: discovery.StatusCompletedUnacked}); err != nil {
		t.Fatal(err)
	}
	spoolPath := filepath.Join(sessionDir, recordsName)
	store, err := spool.OpenNew(spoolPath, spool.DefaultCompactThreshold)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(spoolPath); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(spoolPath, []byte("replacement"), 0o600); err != nil {
		t.Fatal(err)
	}
	server := &server{
		config:       Config{HolderID: "holder", SessionDir: sessionDir},
		metadataPath: metadataPath,
		socketPath:   filepath.Join(sessionDir, "holder.sock"),
		store:        store,
		logger:       slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	server.cleanupAcknowledgedFiles()
	if data, err := os.ReadFile(spoolPath); err != nil || string(data) != "replacement" {
		t.Fatalf("replacement spool = %q, %v", data, err)
	}
	if _, err := os.Stat(metadataPath); err != nil {
		t.Fatalf("metadata was removed without its owned spool: %v", err)
	}
}

// The spool is removed but holder.json cannot be claimed (here a directory
// is in the way): holder.json must not stay "running" for a spool that is
// gone.
func TestCleanupMarksMetadataAcknowledgedWhenItCannotBeClaimed(t *testing.T) {
	root := t.TempDir()
	sessionDir := filepath.Join(root, "session")
	metadataPath := discovery.Path(sessionDir)
	if err := discovery.Write(metadataPath, discovery.Metadata{
		HolderID: "holder", PID: os.Getpid(), AgentPID: os.Getpid(),
		Socket: filepath.Join(sessionDir, "holder.sock"), Status: discovery.StatusRunning,
	}); err != nil {
		t.Fatal(err)
	}
	spoolPath := filepath.Join(sessionDir, recordsName)
	store, err := spool.OpenNew(spoolPath, spool.DefaultCompactThreshold)
	if err != nil {
		t.Fatal(err)
	}
	blocker := metadataPath + ".holder.done"
	if err := os.MkdirAll(filepath.Join(blocker, "in-the-way"), 0o700); err != nil {
		t.Fatal(err)
	}
	server := &server{
		config:       Config{HolderID: "holder", SessionDir: sessionDir},
		metadataPath: metadataPath,
		socketPath:   filepath.Join(sessionDir, "holder.sock"),
		store:        store,
		logger:       slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	server.cleanupAcknowledgedFiles()

	if _, err := os.Stat(spoolPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("spool remains: %v", err)
	}
	metadata, err := discovery.Load(metadataPath)
	if err != nil {
		t.Fatal(err)
	}
	if metadata.Status != discovery.StatusAcknowledged || metadata.PID != 0 || metadata.AgentPID != 0 || metadata.EndedAt.IsZero() {
		t.Fatalf("metadata %+v", metadata)
	}
	entries, err := discovery.Scan(root)
	if err != nil || len(entries) != 0 {
		t.Fatalf("scan lists an acknowledged holder: %+v, %v", entries, err)
	}
}

// The queue counts a fixed overhead per input; one that does not fit is
// refused as a whole and leaves the queue taking later ones.
func TestInputQueueAccountsPerMessageOverheadAndRefusesOnlyTheOverflow(t *testing.T) {
	queue := newInputQueue(3 * inputItemOverhead)
	if err := queue.PushData(nil, 0, 0, nil); err != nil {
		t.Fatal(err)
	}
	if err := queue.PushData(make([]byte, 2*inputItemOverhead), 0, 0, nil); !errors.Is(err, errInputQueueFull) {
		t.Fatalf("overflow = %v", err)
	}
	accepted := false
	if err := queue.PushData(nil, 0, 0, func() { accepted = true }); err != nil || !accepted {
		t.Fatalf("an input that fits after an overflow: %v (accepted %v)", err, accepted)
	}
	if err := queue.PushData([]byte("x"), 0, 0, nil); !errors.Is(err, errInputQueueFull) {
		t.Fatalf("one-byte overflow = %v", err)
	}
	for range 2 {
		item, ok := queue.Pop()
		if !ok || len(item.data) != 0 {
			t.Fatalf("queued %+v, %v", item, ok)
		}
		queue.Done(item)
	}
	if err := queue.PushData([]byte("x"), 0, 0, nil); err != nil {
		t.Fatalf("after the queue emptied: %v", err)
	}
}
