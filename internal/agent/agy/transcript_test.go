package agy

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func TestRecordedTranscript(t *testing.T) {
	path := filepath.Join("testdata", "transcript.jsonl")
	ad := &Adapter{}
	reader := ad.OpenTranscript(path, "", "")
	var turns, ends, tools, results, thoughts int
	var last *pb.Item
	for {
		batch, err := reader.Read(500)
		if err != nil {
			t.Fatal(err)
		}
		if len(batch.Items) == 0 {
			break
		}
		for _, item := range batch.Items {
			last = item
			if item.GetTurnStart() {
				turns++
				if strings.Contains(item.Text, "ADDITIONAL_METADATA") {
					t.Fatalf("internal metadata surfaced as user text: %q", item.Text)
				}
			}
			if item.GetTurnEnd() {
				ends++
			}
			switch item.Kind {
			case pb.ItemKind_ITEM_KIND_THINKING:
				thoughts++
			case pb.ItemKind_ITEM_KIND_TOOL_USE:
				tools++
				if item.ToolName != "read_file" || item.ToolKind != pb.ToolKind_TOOL_KIND_READ || item.ToolSummary != "/home/me/project/example.txt" {
					t.Fatalf("unexpected read tool %v", item)
				}
				full, err := ad.ReadItem(path, item.Source)
				if err != nil || !proto.Equal(item, full) {
					t.Fatalf("full source item = %v, %v", full, err)
				}
			case pb.ItemKind_ITEM_KIND_TOOL_RESULT:
				results++
				if !strings.Contains(item.Text, "BONFIRE_AGY_FIXTURE") {
					t.Fatalf("unexpected tool output %q", item.Text)
				}
			}
		}
	}
	if turns != 4 || ends != 3 || tools != 1 || results != 1 || thoughts != 1 || !last.GetTurnEnd() {
		t.Fatalf("starts=%d ends=%d tools=%d results=%d thoughts=%d last=%v", turns, ends, tools, results, thoughts, last)
	}
	resumed := ad.OpenTranscript(path, reader.History(), reader.Cursor())
	batch, err := resumed.Read(1024)
	if err != nil || batch.Reset || len(batch.Items) != 0 || batch.Meta.GetModel() != "gemini-4-neon-low" || batch.Meta.GetEffort() != "low" {
		t.Fatalf("resumed batch = %+v, %v", batch, err)
	}
}

func TestTailPartialAndOversize(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "transcript.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	first, rest, _ := bytes.Cut(data, []byte("\n"))
	partial := len(rest) / 2
	path := filepath.Join(t.TempDir(), "transcript.jsonl")
	if err := os.WriteFile(path, first, 0o600); err != nil {
		t.Fatal(err)
	}
	ad := &Adapter{}
	reader := ad.OpenTranscript(path, "", "")
	batch, err := reader.Read(maxRecordBytes)
	if err != nil || len(batch.Items) != 0 {
		t.Fatalf("partial record = %+v, %v", batch, err)
	}
	if err := os.WriteFile(path, data[:len(first)+1+partial], 0o600); err != nil {
		t.Fatal(err)
	}
	batch, err = reader.Read(1)
	if err != nil || len(batch.Items) != 1 || !batch.Items[0].GetTurnStart() {
		t.Fatalf("first batch = %+v, %v", batch, err)
	}
	bad := append(data, bytes.Repeat([]byte{'x'}, maxRecordBytes+1)...)
	if err := os.WriteFile(path, bad, 0o600); err != nil {
		t.Fatal(err)
	}
	batch, err = reader.Read(maxRecordBytes)
	if err != nil || len(batch.Items) == 0 {
		t.Fatalf("complete records before limit = %+v, %v", batch, err)
	}
	cursor := reader.Cursor()
	if b, err := reader.Read(maxRecordBytes); err != nil || cursor != reader.Cursor() || len(b.Items) != 0 {
		t.Fatalf("partial oversized record: batch=%+v error=%v", b, err)
	}
	if err := os.WriteFile(path, append(append(bad, '\n'), data...), 0o600); err != nil {
		t.Fatal(err)
	}
	batch, err = reader.Read(1)
	if err != nil || len(batch.Items) != 1 || batch.Items[0].GetKind() != pb.ItemKind_ITEM_KIND_NOTICE {
		t.Fatalf("oversized record notice: batch=%+v error=%v", batch, err)
	}
	full, err := ad.ReadItem(path, batch.Items[0].GetSource())
	if err != nil || !proto.Equal(full, batch.Items[0]) {
		t.Fatalf("oversized record notice by source = %v, %v", full, err)
	}
	batch, err = reader.Read(1)
	if err != nil || len(batch.Items) != 1 || !batch.Items[0].GetTurnStart() {
		t.Fatalf("record after oversized record: batch=%+v error=%v", batch, err)
	}
}
