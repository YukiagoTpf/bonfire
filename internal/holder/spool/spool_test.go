package spool

import (
	"bytes"
	"path/filepath"
	"testing"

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
