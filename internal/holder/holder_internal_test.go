package holder

import (
	"bytes"
	"encoding/json"
	"errors"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/holder/protocol"
)

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) {
	return 0, errors.New("connection closed")
}

func TestEncodeRecordAdvancesHighestSentOnlyAfterSuccess(t *testing.T) {
	client := &connectedClient{}
	client.highestSent.Store(7)
	record := protocol.Record{Type: "record", Seq: 8, Stream: "stdout", Data: []byte("hello")}
	if err := encodeRecord(client, json.NewEncoder(failingWriter{}), record); err == nil {
		t.Fatal("failed encode passed")
	}
	if sent := client.highestSent.Load(); sent != 7 {
		t.Fatalf("highest sent after failed encode = %d, want 7", sent)
	}

	var output bytes.Buffer
	if err := encodeRecord(client, json.NewEncoder(&output), record); err != nil {
		t.Fatal(err)
	}
	if sent := client.highestSent.Load(); sent != 8 {
		t.Fatalf("highest sent after successful encode = %d, want 8", sent)
	}
}
