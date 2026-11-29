package codex

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

func TestSnapshotKeepsPendingAndNewest(t *testing.T) {
	r := newRunner(runtimetest.NewFakeHost(t), runtimetest.NewReplayTransport(), "h", runtime.OpenReq{})
	pending := "ix-question"
	for i := 0; i < maxStoredIxs+5; i++ {
		id := fmt.Sprintf("ix-%d", i)
		r.openIxs[id] = &openIx{id: id, kind: runtime.InteractionPermission}
	}
	r.openIxs[pending] = &openIx{
		id: pending, kind: runtime.InteractionQuestion,
		card: runtime.InteractionOpenedEvent{ID: pending, Kind: runtime.InteractionQuestion},
	}

	base := time.Unix(1_700_000_000, 0)
	for i := 0; i < 20; i++ {
		id := fmt.Sprintf("bg-%d", i)
		r.bgTasks[id] = runtime.BackgroundTask{
			TaskID: id, State: "running", StartedAt: base.Add(time.Duration(i) * time.Second),
		}
	}
	for i := 0; i < maxStoredUsage+5; i++ {
		id := fmt.Sprintf("turn-%d", i)
		r.turnUsage[id] = &runtime.TurnUsage{InputTokens: uint64(i + 1)}
		r.noteUsageLocked(id)
	}

	var st storedState
	if err := json.Unmarshal(r.State().AdapterState, &st); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, ix := range st.Interactions {
		if ix.ID == pending {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("pending question %q was dropped (%d stored)", pending, len(st.Interactions))
	}
	if n := len(st.Interactions); n != maxStoredIxs+6 {
		t.Fatalf("stored %d interactions, want all %d pending cards", n, maxStoredIxs+6)
	}

	if len(st.Usage) != maxStoredUsage {
		t.Fatalf("stored %d usages, want %d newest", len(st.Usage), maxStoredUsage)
	}
	for i := 0; i < 5; i++ {
		id := fmt.Sprintf("turn-%d", i)
		if _, ok := st.Usage[id]; ok {
			t.Fatalf("old usage %s was kept", id)
		}
	}
	for i := 5; i < maxStoredUsage+5; i++ {
		id := fmt.Sprintf("turn-%d", i)
		if _, ok := st.Usage[id]; !ok {
			t.Fatalf("newest usage %s was dropped", id)
		}
	}

	if len(st.Tasks) != 16 {
		t.Fatalf("stored %d tasks, want 16 newest", len(st.Tasks))
	}
	kept := map[string]bool{}
	for _, task := range st.Tasks {
		kept[task.TaskID] = true
	}
	for i := 0; i < 4; i++ {
		id := fmt.Sprintf("bg-%d", i)
		if kept[id] {
			t.Fatalf("oldest task %s was kept", id)
		}
	}
	for i := 4; i < 20; i++ {
		id := fmt.Sprintf("bg-%d", i)
		if !kept[id] {
			t.Fatalf("newest task %s was dropped", id)
		}
	}
}
