package runtimeenv

import (
	"context"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// pagedAdapter serves fixed pages by cursor.
type pagedAdapter struct {
	runtime.Adapter
	pages map[string]*runtime.HistoryBatch
	reads []string
}

func (a *pagedAdapter) Caps() runtime.Caps { return runtime.Caps{ReadNativeHistory: true} }

func (a *pagedAdapter) ReadHistory(_ context.Context, _ runtime.Host, _ runtime.SessionRef, _, cursor string) (*runtime.HistoryBatch, error) {
	a.reads = append(a.reads, cursor)
	if b, ok := a.pages[cursor]; ok {
		return b, nil
	}
	return &runtime.HistoryBatch{Cursor: cursor}, nil
}

func msgEv(text string) runtime.Event {
	return runtime.MessageEvent{Role: runtime.RoleAssistant, Text: text}
}

// Pages are followed to the end; a page the adapter marks Reset (ACP, at a
// turn still open) or a cursor that does not move ends the read instead of
// starting over or looping.
func TestReadNativeHistoryAllFollowsPages(t *testing.T) {
	e, err := New(Config{HomeDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	ad := &pagedAdapter{pages: map[string]*runtime.HistoryBatch{
		"":       {HistoryID: "h", Cursor: "2", Events: []runtime.Event{msgEv("a"), msgEv("b")}},
		"2":      {HistoryID: "h", Cursor: "open:3", Events: []runtime.Event{msgEv("c")}},
		"open:3": {HistoryID: "h", Cursor: "open:3+", Reset: true, Events: []runtime.Event{msgEv("a"), msgEv("b"), msgEv("c")}},
	}}
	s := &rtSession{adapter: ad, ref: runtime.SessionRef{Agent: runtime.KindClaude, NativeID: "n1"}}
	b, complete := e.readNativeHistoryAll(context.Background(), s, "", "")
	if b == nil || !complete || len(b.Events) != 3 || b.Cursor != "open:3" || b.Reset {
		t.Fatalf("batch %+v", b)
	}
	if len(ad.reads) != 3 {
		t.Fatalf("reads %v", ad.reads)
	}
	// A cursor that does not move is the end too.
	ad.pages["open:3"] = &runtime.HistoryBatch{HistoryID: "h", Cursor: "open:3", Events: []runtime.Event{msgEv("x")}}
	ad.reads = nil
	b, complete = e.readNativeHistoryAll(context.Background(), s, "", "")
	if b == nil || !complete || len(b.Events) != 3 || len(ad.reads) != 3 {
		t.Fatalf("batch %+v reads %v", b, ad.reads)
	}
}
