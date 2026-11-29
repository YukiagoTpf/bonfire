package jsonl

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"google.golang.org/protobuf/proto"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func TestOversizedRecordDoesNotBlockLaterItems(t *testing.T) {
	for _, tt := range []struct{ name, prefix string }{
		{"first record", ""},
		{"after a complete record", "before\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			const limit = 16
			path := filepath.Join(t.TempDir(), "transcript.jsonl")
			partial := append([]byte(tt.prefix), bytes.Repeat([]byte{'x'}, 600<<10)...)
			if err := os.WriteFile(path, partial, 0o600); err != nil {
				t.Fatal(err)
			}
			parse := func(line []byte, off int64, _ *pb.SessionMeta) ([]*pb.Item, string) {
				if len(line) > limit {
					t.Fatalf("parser received an oversized line of %d bytes", len(line))
				}
				return []*pb.Item{{Text: string(line), Source: Source(off, 0)}}, ""
			}
			r := Open(path, "test", "", "", parse)
			r.MaxLineBytes = limit
			start := int64(len(tt.prefix))
			for _, wantItems := range []int{len(tt.prefix) / len("before\n"), 0} {
				b, err := r.Read(10)
				if err != nil || len(b.Items) != wantItems || r.Cursor() != strconv.FormatInt(start, 10) {
					t.Fatalf("partial oversized record: batch=%+v cursor=%s error=%v", b, r.Cursor(), err)
				}
			}
			if _, err := ReadAtLimit(path, Source(start, 0), limit, parse); err == nil {
				t.Fatal("read back an unfinished oversized record")
			}
			if err := os.WriteFile(path, append(partial, []byte("\nafter\n")...), 0o600); err != nil {
				t.Fatal(err)
			}
			b, err := r.Read(1)
			if err != nil || len(b.Items) != 1 {
				t.Fatalf("complete oversized record: batch=%+v error=%v", b, err)
			}
			notice := b.Items[0]
			if notice.GetKind() != pb.ItemKind_ITEM_KIND_NOTICE || notice.GetRole() != pb.Role_ROLE_SYSTEM ||
				notice.GetText() != "有一条对话记录超过大小上限，已跳过。" || notice.GetSource() != Source(start, 0) {
				t.Fatalf("incorrect oversized-record notice: %v", notice)
			}
			if b.Cursor != strconv.Itoa(len(partial)+1) {
				t.Fatalf("cursor stopped at %q instead of skipping to the next line", b.Cursor)
			}
			replayed, err := ReadAtLimit(path, notice.Source, limit, parse)
			if err != nil || !proto.Equal(replayed, notice) {
				t.Fatalf("notice replay = %v, %v", replayed, err)
			}
			if _, err := ReadAtLimit(path, Source(start, 1), limit, parse); err == nil {
				t.Fatal("read a second item from the oversized record")
			}
			reopened := Open(path, "test", r.History(), b.Cursor, parse)
			reopened.MaxLineBytes = limit
			for _, rd := range []*Reader{r, reopened} {
				b, err := rd.Read(1)
				if err != nil || b.Reset || len(b.Items) != 1 || b.Items[0].GetText() != "after" {
					t.Fatalf("reading after the notice: batch=%+v error=%v", b, err)
				}
				b, err = rd.Read(1)
				if err != nil || len(b.Items) != 0 {
					t.Fatalf("caught-up reader: batch=%+v error=%v", b, err)
				}
			}
		})
	}
}

func TestBoundedReadKeepsParserSlicesIntact(t *testing.T) {
	first := append(bytes.Repeat([]byte{'a'}, (256<<10)-1), '\n')
	path := filepath.Join(t.TempDir(), "transcript.jsonl")
	if err := os.WriteFile(path, append(first, []byte("second\n")...), 0o600); err != nil {
		t.Fatal(err)
	}
	var kept [][]byte
	r := Open(path, "test", "", "", func(line []byte, _ int64, _ *pb.SessionMeta) ([]*pb.Item, string) {
		kept = append(kept, line)
		return nil, ""
	})
	r.MaxLineBytes = len(first)
	if _, err := r.Read(1 << 20); err != nil {
		t.Fatal(err)
	}
	if len(kept) != 2 {
		t.Fatalf("parser saw %d lines", len(kept))
	}
	if !bytes.Equal(kept[0], first[:len(first)-1]) || string(kept[1]) != "second" {
		t.Fatalf("retained parser slices changed: first starts with %q, second is %q", kept[0][:6], kept[1])
	}
}
