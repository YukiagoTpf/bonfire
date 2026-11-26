package spool

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/holder/protocol"
)

func TestAppendReplayAndCompact(t *testing.T) {
	store, err := OpenNew(filepath.Join(t.TempDir(), "records.log"), 1)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	first, err := store.Append(protocol.Record{Stream: "stdout", Data: []byte("one\n")})
	if err != nil {
		t.Fatal(err)
	}
	second, err := store.Append(protocol.Record{Stream: "stderr", Data: []byte("two\n")})
	if err != nil {
		t.Fatal(err)
	}
	if first.Seq != 1 || second.Seq != 2 {
		t.Fatalf("sequences: %d, %d", first.Seq, second.Seq)
	}
	records, err := store.ReadAfter(0, 1024)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 2 || !bytes.Equal(records[1].Data, []byte("two\n")) {
		t.Fatalf("replay: %#v", records)
	}
	if err := store.Ack(1); err != nil {
		t.Fatal(err)
	}
	oldest, newest, acked := store.Bounds()
	if oldest != 2 || newest != 2 || acked != 1 {
		t.Fatalf("bounds: oldest=%d newest=%d acked=%d", oldest, newest, acked)
	}
}

func TestReadAfterBoundsBatchMemory(t *testing.T) {
	store, err := OpenNew(filepath.Join(t.TempDir(), "records.log"), DefaultCompactThreshold)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	chunk := bytes.Repeat([]byte("x"), 32<<10)
	for i := 0; i < 1024; i++ {
		if _, err := store.Append(protocol.Record{Stream: "stdout", Data: chunk}); err != nil {
			t.Fatal(err)
		}
	}
	records, err := store.ReadAfter(0, 128<<10)
	if err != nil {
		t.Fatal(err)
	}
	var size int
	for _, record := range records {
		size += len(record.Data)
	}
	if size > 128<<10 || len(records) == 0 {
		t.Fatalf("batch has %d bytes in %d records", size, len(records))
	}
}

func TestRejectsFutureAck(t *testing.T) {
	store, err := OpenNew(filepath.Join(t.TempDir(), "records.log"), 1)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.Ack(1); err == nil {
		t.Fatal("future ack passed")
	}
}

func TestAppendFailureRollsBackBytesAndSequence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "records.log")
	store, err := OpenNew(path, DefaultCompactThreshold)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	store.writeRecord = func(file *os.File, data []byte) (int, error) {
		n, _ := file.Write(data[:len(data)/2])
		return n, errors.New("disk full")
	}
	if _, err := store.Append(protocol.Record{Stream: "stdout", Data: []byte("lost")}); err == nil {
		t.Fatal("partial write passed")
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() != 0 {
		t.Fatalf("spool after rollback: size=%d", info.Size())
	}
	store.writeRecord = func(file *os.File, data []byte) (int, error) { return file.Write(data) }
	record, err := store.Append(protocol.Record{Stream: "stdout", Data: []byte("kept")})
	if err != nil {
		t.Fatal(err)
	}
	if record.Seq != 1 {
		t.Fatalf("sequence after failed write is %d, want 1", record.Seq)
	}
}

func TestOwnsPathDetectsReplacement(t *testing.T) {
	path := filepath.Join(t.TempDir(), "records.log")
	store, err := OpenNew(path, DefaultCompactThreshold)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if same, err := store.OwnsPath(); err != nil || !same {
		t.Fatalf("new store owns path = %v, %v", same, err)
	}
	replacement := path + ".replacement"
	if err := os.WriteFile(replacement, []byte("replacement"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := renameSpoolFile(replacement, path); err != nil {
		t.Fatal(err)
	}
	if same, err := store.OwnsPath(); err != nil || same {
		t.Fatalf("replaced store owns path = %v, %v", same, err)
	}
}

func TestAppendDefersSyncUntilAck(t *testing.T) {
	store, err := OpenNew(filepath.Join(t.TempDir(), "records.log"), DefaultCompactThreshold)
	if err != nil {
		t.Fatal(err)
	}
	var syncs int
	fixedNow := time.Now()
	store.now = func() time.Time { return fixedNow }
	store.syncFile = func(*os.File) error {
		syncs++
		return nil
	}
	record, err := store.Append(protocol.Record{Stream: "stdout", Data: []byte("batched")})
	if err != nil {
		t.Fatal(err)
	}
	if syncs != 0 {
		t.Fatalf("append issued %d syncs, want 0", syncs)
	}
	if err := store.Ack(record.Seq); err != nil {
		t.Fatal(err)
	}
	if syncs != 1 {
		t.Fatalf("ack issued %d total syncs, want 1", syncs)
	}
	second, err := store.Append(protocol.Record{Stream: "stdout", Data: []byte("still batched")})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Ack(second.Seq); err != nil {
		t.Fatal(err)
	}
	if syncs != 1 {
		t.Fatalf("second ack inside rate limit issued %d total syncs, want 1", syncs)
	}
	fixedNow = fixedNow.Add(ackSyncInterval)
	third, err := store.Append(protocol.Record{Stream: "stdout", Data: []byte("next interval")})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Ack(third.Seq); err != nil {
		t.Fatal(err)
	}
	if syncs != 2 {
		t.Fatalf("ack after rate limit issued %d total syncs, want 2", syncs)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	if syncs != 3 {
		t.Fatalf("close issued %d total syncs, want 3", syncs)
	}
}

func TestAckSurvivesCompactionFailureAndRetries(t *testing.T) {
	store, err := OpenNew(filepath.Join(t.TempDir(), "records.log"), 1)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	for _, data := range []string{"one", "two", "three"} {
		if _, err := store.Append(protocol.Record{Stream: "stdout", Data: []byte(data)}); err != nil {
			t.Fatal(err)
		}
	}
	store.renameFile = func(string, string) error { return errors.New("rename failed") }
	if err := store.Ack(1); err != nil {
		t.Fatalf("ack failed with compaction: %v", err)
	}
	if _, _, acked := store.Bounds(); acked != 1 {
		t.Fatalf("ack point is %d, want 1", acked)
	}
	if records, err := store.ReadAfter(1, 1024); err != nil || len(records) != 2 {
		t.Fatalf("active spool after failed compaction: %d records, %v", len(records), err)
	}
	store.renameFile = renameSpoolFile
	if err := store.Ack(2); err != nil {
		t.Fatal(err)
	}
	oldest, newest, acked := store.Bounds()
	if oldest != 3 || newest != 3 || acked != 2 {
		t.Fatalf("bounds after retry: oldest=%d newest=%d acked=%d", oldest, newest, acked)
	}
}

func TestOpenExistingReplaysCompleteRecords(t *testing.T) {
	path := filepath.Join(t.TempDir(), "records.log")
	store, err := OpenNew(path, DefaultCompactThreshold)
	if err != nil {
		t.Fatal(err)
	}
	for _, data := range []string{"one", "two"} {
		if _, err := store.Append(protocol.Record{Stream: "stdout", Data: []byte(data)}); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.WriteString(`{"type":"record","seq":3`); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}

	existing, err := OpenExisting(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = existing.Close() })
	records, err := existing.ReadAfter(0, 1024)
	if err != nil || len(records) != 2 || records[1].Seq != 2 {
		t.Fatalf("offline records: %+v, %v", records, err)
	}
	if _, err := existing.Append(protocol.Record{}); err == nil {
		t.Fatal("read-only spool accepted append")
	}
	if err := existing.Ack(1); err == nil {
		t.Fatal("read-only spool accepted ack")
	}
}
