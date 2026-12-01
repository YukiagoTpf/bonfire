package acp

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

func TestGrokEditPathsAcrossCwdAlias(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cwd, alias := filepath.Join(root, "project"), filepath.Join(root, "alias")
	if err := os.Mkdir(cwd, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(cwd, alias); err != nil {
		t.Fatal(err)
	}
	wantPath := filepath.Join(cwd, "notes.txt")
	aliasPath := filepath.Join(alias, "notes.txt")
	update := func(body string) runtimetest.RecordingEntry {
		return runtimetest.RecordingEntry{Dir: "in", Line: `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"grok-sess-1","_meta":{"promptId":"p1"},"update":` + body + `}}`}
	}
	edits := []runtimetest.RecordingEntry{
		update(fmt.Sprintf(`{"sessionUpdate":"tool_call","toolCallId":"write","title":"Write","kind":"edit","rawInput":{"path":%q}}`, aliasPath)),
		update(fmt.Sprintf(`{"sessionUpdate":"tool_call_update","toolCallId":"write","status":"completed","content":[{"type":"diff","path":%q,"newText":"one\ntwo\nthree"}]}`, aliasPath)),
		update(fmt.Sprintf(`{"sessionUpdate":"tool_call","toolCallId":"replace","title":"Edit","kind":"edit","rawInput":{"path":%q}}`, aliasPath)),
		update(fmt.Sprintf(`{"sessionUpdate":"tool_call_update","toolCallId":"replace","status":"completed","content":[{"type":"diff","path":%q,"oldText":"two","newText":"other"}]}`, wantPath)),
	}
	checkEdits := func(t *testing.T, events []runtime.Event) {
		t.Helper()
		var added, removed uint32
		results := 0
		for _, ev := range events {
			switch ev := ev.(type) {
			case runtime.ToolStartedEvent:
				if ev.FilePath != wantPath {
					t.Errorf("start %s path = %q, want %q", ev.ToolUseID, ev.FilePath, wantPath)
				}
			case runtime.ToolCompletedEvent:
				results++
				if ev.FilePath != wantPath {
					t.Errorf("result %s path = %q, want %q", ev.ToolUseID, ev.FilePath, wantPath)
				}
				added += ev.LinesAdded
				removed += ev.LinesRemoved
			}
		}
		if results != 2 || added != 4 || removed != 1 {
			t.Errorf("got %d results and +%d -%d, want two results and +4 -1", results, added, removed)
		}
	}
	t.Run("live", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		host := runtimetest.NewFakeHost(t)
		tr := handshakeEntries(grokInitResp, grokNewResp, edits...)
		t.Cleanup(func() { _ = tr.Detach() })
		host.OnSpawn = func(context.Context, string, runtime.LaunchSpec) (runtime.SpawnResult, error) {
			return runtime.SpawnResult{Transport: tr, HolderID: "grok-holder"}, nil
		}
		r, err := NewGrokAdapter().Open(ctx, host, runtime.OpenReq{Cwd: alias, SessionKey: "test"})
		if err != nil {
			t.Fatal(err)
		}
		events := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
			end, ok := ev.(runtime.ToolCompletedEvent)
			return ok && end.ToolUseID == "replace"
		})
		checkEdits(t, events)
	})
	t.Run("history", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		host := runtimetest.NewFakeHost(t)
		entries := []runtimetest.RecordingEntry{
			{Dir: "out", Line: `{"method":"initialize"}`},
			{Dir: "in", Line: grokInitResp},
			{Dir: "out", Line: `{"method":"session/load"}`},
		}
		entries = append(entries, edits...)
		host.QueueExec(append(entries, runtimetest.RecordingEntry{Dir: "in", Line: grokNewResp})...)
		ref := runtime.SessionRef{Agent: runtime.KindGrok, NativeID: "grok-sess-1"}
		history, err := NewGrokAdapter().ReadHistory(ctx, host, ref, encodeHistoryID(ref.NativeID, cwd), "")
		if err != nil {
			t.Fatal(err)
		}
		checkEdits(t, history.Events)
	})
}
