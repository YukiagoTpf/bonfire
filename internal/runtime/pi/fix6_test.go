package pi

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

// Round 6 fixes: tests that each break when one of the fixes is taken out.

// forkOnce runs one Fork and returns the entry ids of the file it wrote, removing
// the file again so the next Fork can be told apart.
func forkOnce(t *testing.T, r runtime.Runner, at runtime.TurnRef, parentFile string) []string {
	t.Helper()
	dir := filepath.Dir(parentFile)
	before, _ := os.ReadDir(dir)
	if _, err := r.Fork(context.Background(), at); err != nil {
		t.Fatalf("Fork(%+v): %v", at, err)
	}
	after, _ := os.ReadDir(dir)
	for _, a := range after {
		if slices.ContainsFunc(before, func(b os.DirEntry) bool { return b.Name() == a.Name() }) || !strings.HasSuffix(a.Name(), ".jsonl") {
			continue
		}
		path := filepath.Join(dir, a.Name())
		entries, err := readSessionEntries(path)
		if err != nil {
			t.Fatalf("read fork: %v", err)
		}
		_ = os.Remove(path)
		return entryIDs(entries)
	}
	t.Fatalf("Fork(%+v) wrote no file", at)
	return nil
}

// customMessageFrames is a run an extension starts with sendMessage(triggerTurn):
// no command answer, no user message.
var customMessageFrames = []string{
	frameAgentStart, frameTurnStart,
	`{"type":"message_start","message":{"role":"custom","customType":"ping","content":"tick","display":true,"timestamp":1795518445800}}`,
	`{"type":"message_end","message":{"role":"custom","customType":"ping","content":"tick","display":true,"timestamp":1795518445800}}`,
	assistantStart(), assistantEnd("pong", "stop"), turnEnd("stop"), frameAgentEnd, frameSettled,
}

// M5: Attach must load the sidecar: the inline tail in AdapterState is bounded, so
// older turns are only known from there.
func TestSidecarLoadedOnAttach(t *testing.T) {
	ctx := context.Background()
	file := newSessionFile(t)
	r, host, tr := openWithFile(t, file)
	runTurns(t, r, "one", "two")
	ids := turnIDsOf(t, r)
	state := r.State()
	var st adapterState
	if err := json.Unmarshal(state.AdapterState, &st); err != nil {
		t.Fatal(err)
	}
	st.Turns = nil
	state.AdapterState, _ = json.Marshal(st)
	if err := tr.Detach(); err != nil {
		t.Fatal(err)
	}
	r2, err := New().Attach(ctx, host, tr.ResumeFrom(state.LastSeq), state)
	if err != nil {
		t.Fatal(err)
	}
	defer r2.Close(ctx, true)
	if got := forkOnce(t, r2, runtime.TurnRef{TurnID: ids[0]}, file); !slices.Equal(got, []string{"u1", "a1"}) {
		t.Errorf("Fork(first turn) after Attach copied %v, want [u1 a1]", got)
	}
}

// M7: sidecars nobody touched for longer than the TTL are removed when a turn map
// is written; younger ones stay.
func TestOldSidecarsArePruned(t *testing.T) {
	file := newSessionFile(t)
	r, host, _ := openWithFile(t, file)
	dir := host.StateDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(dir, "pi-turns-0123456789abcdef.json")
	young := filepath.Join(dir, "pi-turns-fedcba9876543210.json")
	for path, age := range map[string]time.Duration{old: 100 * 24 * time.Hour, young: 10 * 24 * time.Hour} {
		if err := os.WriteFile(path, []byte(`{}`), 0o600); err != nil {
			t.Fatal(err)
		}
		at := time.Now().Add(-age)
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
	}
	runTurns(t, r, "one")
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Errorf("a sidecar untouched for 100 days survived: %v", err)
	}
	if _, err := os.Stat(young); err != nil {
		t.Errorf("a sidecar touched 10 days ago was removed: %v", err)
	}
}

// M9: a resumed session continues the user item numbering instead of reusing u1.
func TestResumedItemIDsContinue(t *testing.T) {
	file := writeSessionWithUsers(t, "a", "b")
	r, _, _ := openResumed(t, file)
	if _, err := r.Send(context.Background(), runtime.TurnInput{Text: "c"}); err != nil {
		t.Fatal(err)
	}
	ev := waitFor(t, r.Events(), func(ev runtime.Event) bool {
		m, ok := ev.(runtime.MessageEvent)
		return ok && m.Role == runtime.RoleUser
	}).(runtime.MessageEvent)
	if ev.ItemID != "u3" {
		t.Errorf("first user item of the resumed session = %q, want u3", ev.ItemID)
	}
	// The sidecar is written before TurnEnded; wait so the temp dir is quiet.
	waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
}

// H1: Fork patches only the top-level parentId. A message entry carries its
// parentId before the message, so a tool call whose arguments hold a parentId of
// their own comes after it on the line and must stay untouched.
func TestForkKeepsNestedParentIDAfterTopLevel(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "s.jsonl")
	call := `{"type":"message","id":"a1","parentId":"u1","timestamp":"2026-11-24T12:00:01.000Z",` +
		`"message":{"role":"assistant","content":[{"type":"toolCall","id":"c1","name":"todo",` +
		`"arguments":{"parentId":"t1","title":"x"}}],"stopReason":"toolUse"}}`
	writeSessionFile(t, file, sessionID, testCwd, []string{
		userEntry("u1", "", "one"), call, toolResultEntry("r1", "a1"), asstEntry("a2", "r1", "ok", "stop"),
		userEntry("u2", "a2", "two"), asstEntry("a3", "u2", "ok", "stop"),
	})
	path, _, err := writeForkFile(file, "", true)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	if !strings.Contains(string(raw), call) {
		got := ""
		for _, l := range strings.Split(string(raw), "\n") {
			if strings.Contains(l, `"id":"a1"`) {
				got = l
			}
		}
		t.Errorf("tool call entry changed in the fork:\n got  %s\n want %s", got, call)
	}
}

// M10: a fork file takes the parent's permissions (Pi's files carry the umask),
// the adapter's own sidecar stays private.
func TestForkFileKeepsParentMode(t *testing.T) {
	if goruntime.GOOS == "windows" {
		t.Skip("POSIX permissions")
	}
	file := writeSessionWithUsers(t, "a")
	if err := os.Chmod(file, 0o640); err != nil {
		t.Fatal(err)
	}
	path, _, err := writeForkFile(file, "", true)
	if err != nil {
		t.Fatal(err)
	}
	st, _ := os.Stat(path)
	if st.Mode().Perm() != 0o640 {
		t.Errorf("fork mode %v, want the parent's 0640", st.Mode().Perm())
	}

	session := newSessionFile(t)
	r, host, _ := openWithFile(t, session)
	runTurns(t, r, "one")
	sidecars, _ := filepath.Glob(filepath.Join(host.StateDir(), "pi-turns-*.json"))
	if len(sidecars) != 1 {
		t.Fatalf("sidecars = %v", sidecars)
	}
	if st, _ := os.Stat(sidecars[0]); st.Mode().Perm() != 0o600 {
		t.Errorf("sidecar mode %v, want 0600", st.Mode().Perm())
	}
}

// M12: a turn named by its anchor still ends where its record says: a steer Pi
// injected after the final answer belongs to it, although the file reads like a
// new prompt there.
func TestForkByAnchorUsesRecordedEnd(t *testing.T) {
	file := newSessionFile(t)
	n := 0
	tr := script(handshakeWithFile(file))
	tr.SetOnWrite(func(p []byte, tr *runtimetest.ReplayTransport) {
		var cmd map[string]any
		if json.Unmarshal(p, &cmd) != nil || cmd["type"] != cmdPrompt {
			return
		}
		id, _ := cmd["id"].(string)
		text, _ := cmd["message"].(string)
		n++
		tr.PushStdoutLine(resp(cmdPrompt, id, `{"disposition":"started"}`))
		if n == 1 {
			appendRaw(t, file,
				userEntry("u1", "", text), asstEntry("a1", "u1", "ok", "stop"),
				userEntry("u2", "a1", "also do X"), asstEntry("a2", "u2", "did X", "stop"))
			for _, f := range []string{
				frameAgentStart, frameTurnStart, userStart(text), userEnd(text),
				assistantStart(), assistantEnd("ok", "stop"), turnEnd("stop"),
				frameTurnStart, userStart("also do X"), userEnd("also do X"),
				assistantStart(), assistantEnd("did X", "stop"), turnEnd("stop"),
				frameAgentEnd, frameSettled,
			} {
				tr.PushStdoutLine(f)
			}
			return
		}
		appendRaw(t, file, userEntry("u3", "a2", text), asstEntry("a3", "u3", "ok3", "stop"))
		for _, f := range []string{frameAgentStart, frameTurnStart, userStart(text), userEnd(text), assistantStart(), assistantEnd("ok3", "stop"), turnEnd("stop"), frameAgentEnd, frameSettled} {
			tr.PushStdoutLine(f)
		}
	})
	r, err := New().Open(context.Background(), p3Host(t, tr), openReq(t))
	if err != nil {
		t.Fatal(err)
	}
	runTurns(t, r, "first", "second")
	if got := forkOnce(t, r, runtime.TurnRef{Anchor: "u1"}, file); !slices.Equal(got, []string{"u1", "a1", "u2", "a2"}) {
		t.Errorf("Fork(anchor u1) copied %v, want the whole first turn [u1 a1 u2 a2]", got)
	}
	if got := forkOnce(t, r, runtime.TurnRef{Prompt: "first"}, file); !slices.Equal(got, []string{"u1", "a1", "u2", "a2"}) {
		t.Errorf("Fork(prompt first) copied %v, want the whole first turn [u1 a1 u2 a2]", got)
	}
}

// M5 (round 6): a record only lends its end to the turn whose prompt it
// fingerprinted. Here the branch was rewritten in a terminal Pi: the record for
// index 0 is about another prompt, so the file decides where "z" ends.
func TestStaleRecordIgnoredForAnchor(t *testing.T) {
	file := newSessionFile(t)
	host := runtimetest.NewFakeHost(t)
	host.SetBinary("pi", "/usr/local/bin/pi")
	r1 := openOnHost(t, host, file, "holder-1", false, "")
	runTurns(t, r1, "a")
	_ = r1.Close(context.Background(), true)
	// As if "a" had a steer after its final answer: its record ends at index 2.
	var sc turnSidecar
	matches, _ := filepath.Glob(filepath.Join(host.StateDir(), "pi-turns-*.json"))
	if len(matches) != 1 {
		t.Fatalf("sidecars = %v", matches)
	}
	data, _ := os.ReadFile(matches[0])
	if err := json.Unmarshal(data, &sc); err != nil || len(sc.Turns) != 1 {
		t.Fatalf("sidecar = %s (%v)", data, err)
	}
	sc.Turns[0].EndUserIndex = 2
	data, _ = json.Marshal(sc)
	if err := os.WriteFile(matches[0], data, 0o600); err != nil {
		t.Fatal(err)
	}
	// Terminal Pi: back to the root, then "z" and "y" on a new branch.
	appendRaw(t, file,
		userEntry("z1", "", "z"), asstEntry("z2", "z1", "ok", "stop"),
		userEntry("y1", "z2", "y"), asstEntry("y2", "y1", "ok", "stop"))
	r2 := openOnHost(t, host, file, "holder-2", true, "")
	defer r2.Close(context.Background(), true)
	if got := forkOnce(t, r2, runtime.TurnRef{Anchor: "z1"}, file); !slices.Equal(got, []string{"z1", "z2"}) {
		t.Errorf("Fork(anchor z1) copied %v, want [z1 z2] (the record for index 0 is about another prompt)", got)
	}
}

// M14: Skip counts matching turns after the target, so with three identical
// prompts Skip 2 is the first turn.
func TestForkSkipCountsFromTheLatest(t *testing.T) {
	file := writeSessionWithUsers(t, "same", "same", "same")
	r, _, _ := openWithFile(t, file)
	if got := forkOnce(t, r, runtime.TurnRef{Prompt: "same", Skip: 2}, file); !slices.Equal(got, []string{"u1", "a1"}) {
		t.Errorf("Fork(same, skip 2) copied %v, want the first turn [u1 a1]", got)
	}
	if got := forkOnce(t, r, runtime.TurnRef{Prompt: "same", Skip: 1}, file); !slices.Equal(got, []string{"u1", "a1", "u2", "a2"}) {
		t.Errorf("Fork(same, skip 1) copied %v, want [u1 a1 u2 a2]", got)
	}
	if got := forkOnce(t, r, runtime.TurnRef{Prompt: "same"}, file); len(got) != 6 {
		t.Errorf("Fork(same, skip 0) copied %v, want the whole branch", got)
	}
}

// L11: a turn an extension started has no prompt of its own, so there is nothing
// strictly before it to rewind to. Fork of it copies through its end.
func TestContinuationTurnForkAndRewind(t *testing.T) {
	ctx := context.Background()
	file := newSessionFile(t)
	n := 0
	tr := script(handshakeWithFile(file))
	tr.SetOnWrite(func(p []byte, tr *runtimetest.ReplayTransport) {
		var cmd map[string]any
		if json.Unmarshal(p, &cmd) != nil {
			return
		}
		id, _ := cmd["id"].(string)
		switch cmd["type"] {
		case cmdFork:
			t.Errorf("Rewind of a continuation turn asked Pi to fork at %v", cmd["entryId"])
			tr.PushStdoutLine(resp(cmdFork, id, `{"text":"x","cancelled":true}`))
			return
		case cmdPrompt:
		default:
			return
		}
		text, _ := cmd["message"].(string)
		n++
		if n == 1 {
			appendRaw(t, file, userEntry("u1", "", text), asstEntry("a1", "u1", "ok", "stop"))
		} else {
			appendRaw(t, file, userEntry("u2", "a2", text), asstEntry("a3", "u2", "ok", "stop"))
		}
		tr.PushStdoutLine(resp(cmdPrompt, id, `{"disposition":"started"}`))
		for _, f := range []string{frameAgentStart, frameTurnStart, userStart(text), userEnd(text), assistantStart(), assistantEnd("ok", "stop"), turnEnd("stop"), frameAgentEnd, frameSettled} {
			tr.PushStdoutLine(f)
		}
	})
	r, err := New().Open(ctx, p3Host(t, tr), openReq(t))
	if err != nil {
		t.Fatal(err)
	}
	runTurns(t, r, "first")
	appendRaw(t, file,
		`{"type":"custom_message","id":"c1","parentId":"a1","timestamp":"2026-11-24T12:00:02.000Z","customType":"ping","content":"tick","display":true}`,
		asstEntry("a2", "c1", "pong", "stop"))
	for _, f := range customMessageFrames {
		tr.PushStdoutLine(f)
	}
	started := waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnStartedEvent); return ok }).(runtime.TurnStartedEvent)
	if started.Trigger != runtime.TriggerContinuation || started.ClientMsgID != "" {
		t.Fatalf("extension run opened %+v, want a continuation turn without a client id", started)
	}
	waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	runTurns(t, r, "second")

	if _, err := r.Rewind(ctx, runtime.RewindReq{Target: runtime.TurnRef{TurnID: started.TurnID}}); !errors.Is(err, runtime.ErrNotFound) {
		t.Errorf("Rewind(continuation turn) = %v, want ErrNotFound", err)
	}
	if got := forkOnce(t, r, runtime.TurnRef{TurnID: started.TurnID}, file); !slices.Equal(got, []string{"u1", "a1", "c1", "a2"}) {
		t.Errorf("Fork(continuation turn) copied %v, want [u1 a1 c1 a2]", got)
	}
	// The turn before it ends where the extension's run begins, although no user
	// message sits there.
	ids := turnIDsOf(t, r)
	if got := forkOnce(t, r, runtime.TurnRef{TurnID: ids[0]}, file); !slices.Equal(got, []string{"u1", "a1"}) {
		t.Errorf("Fork(first turn) copied %v, want [u1 a1]", got)
	}
}

// A custom message an extension's agent_before_settle hook appends at the end of
// a run is reported as entry_appended, not as message events. It still belongs to
// that turn, and the cut before the next (extension) turn stays exact.
func TestBoundaryCustomMessageCountsForCuts(t *testing.T) {
	ctx := context.Background()
	file := newSessionFile(t)
	tr := script(handshakeWithFile(file))
	tr.SetOnWrite(func(p []byte, tr *runtimetest.ReplayTransport) {
		var cmd map[string]any
		if json.Unmarshal(p, &cmd) != nil || cmd["type"] != cmdPrompt {
			return
		}
		id, _ := cmd["id"].(string)
		text, _ := cmd["message"].(string)
		appendRaw(t, file, userEntry("u1", "", text), asstEntry("a1", "u1", "ok", "stop"),
			`{"type":"custom_message","id":"b1","parentId":"a1","timestamp":"2026-11-24T12:00:01.500Z","customType":"note","content":"checked","display":false}`)
		tr.PushStdoutLine(resp(cmdPrompt, id, `{"disposition":"started"}`))
		for _, f := range []string{
			frameAgentStart, frameTurnStart, userStart(text), userEnd(text), assistantStart(), assistantEnd("ok", "stop"), turnEnd("stop"),
			`{"type":"entry_appended","entry":{"type":"custom_message","id":"b1","parentId":"a1","customType":"note","content":"checked","display":false}}`,
			frameAgentEnd, frameSettled,
		} {
			tr.PushStdoutLine(f)
		}
	})
	r, err := New().Open(ctx, p3Host(t, tr), openReq(t))
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close(ctx, true)
	runTurns(t, r, "first")
	appendRaw(t, file,
		`{"type":"custom_message","id":"c1","parentId":"b1","timestamp":"2026-11-24T12:00:02.000Z","customType":"ping","content":"tick","display":true}`,
		asstEntry("a2", "c1", "pong", "stop"))
	for _, f := range customMessageFrames {
		tr.PushStdoutLine(f)
	}
	waitFor(t, r.Events(), func(ev runtime.Event) bool {
		e, ok := ev.(runtime.TurnEndedEvent)
		return ok && e.TurnID != ""
	})
	ids := turnIDsOf(t, r)
	if got := forkOnce(t, r, runtime.TurnRef{TurnID: ids[0]}, file); !slices.Equal(got, []string{"u1", "a1", "b1"}) {
		t.Errorf("Fork(first turn) copied %v, want [u1 a1 b1]", got)
	}
}

// A queue item no Send is waiting for (an extension queued it) is announced
// without a client id right away.
func TestForeignQueueItemIsAnnounced(t *testing.T) {
	ctx := context.Background()
	tr := script(handshakeStep())
	r, err := New().Open(ctx, p3Host(t, tr), openReq(t))
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close(ctx, true)
	for _, f := range []string{frameAgentStart, frameTurnStart, userStart("hi"), userEnd("hi"),
		`{"type":"queue_update","steering":["from an extension"],"followUp":[]}`} {
		tr.PushStdoutLine(f)
	}
	q := waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.QueueEvent); return ok }).(runtime.QueueEvent)
	if q.State != runtime.QueueQueued || q.ClientMsgID != "" || q.MessageID == "" || q.Text != "from an extension" {
		t.Errorf("queue event = %+v, want an anonymous QueueQueued", q)
	}
}

// H2 across a restart: a prompt written by the process before a daemon restart is
// answered afterwards; the restored runner still claims the turn by command id.
func TestAnswerAfterAttachClaimsTurn(t *testing.T) {
	ctx := context.Background()
	tr := script(handshakeStep())
	tr.SetOnWrite(func(p []byte, tr *runtimetest.ReplayTransport) {
		var cmd map[string]any
		if json.Unmarshal(p, &cmd) != nil || cmd["type"] != cmdGetState {
			return
		}
		id, _ := cmd["id"].(string)
		tr.PushStdoutLine(resp(cmdGetState, id, stateJSON))
	})
	host := p3Host(t, tr)
	ad := New()
	r, err := ad.Open(ctx, host, openReq(t))
	if err != nil {
		t.Fatal(err)
	}
	errc := make(chan error, 1)
	go func() {
		_, err := r.Send(ctx, runtime.TurnInput{Text: "go", ClientMsgID: "c1"})
		errc <- err
	}()
	var cp runtime.CheckpointEvent
	waitFor(t, r.Events(), func(ev runtime.Event) bool {
		c, ok := ev.(runtime.CheckpointEvent)
		if !ok {
			return false
		}
		var st adapterState
		_ = json.Unmarshal(c.State.AdapterState, &st)
		if len(st.Pending) == 1 && st.Pending[0].CmdID != "" {
			cp = c
			return true
		}
		return false
	})
	if err := tr.Detach(); err != nil {
		t.Fatal(err)
	}
	if err := <-errc; err == nil {
		t.Fatal("Send on a detached runner reported success")
	}
	tr2 := tr.ResumeFrom(cp.State.LastSeq)
	r2, err := ad.Attach(ctx, host, tr2, cp.State)
	if err != nil {
		t.Fatal(err)
	}
	defer r2.Close(ctx, true)
	for _, f := range []string{
		resp(cmdPrompt, "bonfire-2", `{"disposition":"started"}`),
		frameAgentStart, frameTurnStart, userStart("go"), userEnd("go"),
		assistantStart(), assistantEnd("ok", "stop"), turnEnd("stop"), frameAgentEnd, frameSettled,
	} {
		tr.PushStdoutLine(f)
	}
	ts := waitFor(t, r2.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnStartedEvent); return ok }).(runtime.TurnStartedEvent)
	if ts.ClientMsgID != "c1" || ts.Prompt != "go" || ts.Trigger != runtime.TriggerUser {
		t.Errorf("turn after the restart = %+v, want the command's client c1 and prompt", ts)
	}
	waitFor(t, r2.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	if ok, why := r2.CanIdleRelease(); !ok {
		t.Errorf("CanIdleRelease = false (%s)", why)
	}
}

// H2: commands written after the last checkpoint (here the abort of an
// Interrupt) are unknown to a runner attached from that checkpoint, and Pi may
// answer them after the restart. The attached runner numbers its commands from
// the restored counter, so the ids must not repeat the old runner's: otherwise
// the old abort answer lands on the new prompt and the turn loses its client.
func TestAttachedCommandIDsDoNotRepeat(t *testing.T) {
	ctx := context.Background()
	tr := script(handshakeStep())
	abortID := make(chan string, 1)
	var staleAbort string
	tr.SetOnWrite(func(p []byte, tr *runtimetest.ReplayTransport) {
		var cmd map[string]any
		if json.Unmarshal(p, &cmd) != nil {
			return
		}
		id, _ := cmd["id"].(string)
		text, _ := cmd["message"].(string)
		switch {
		case cmd["type"] == cmdAbort:
			// Pi answers an abort once the run has stopped; that is after the restart.
			abortID <- id
		case cmd["type"] == cmdPrompt && text == "go":
			for _, f := range []string{
				resp(cmdPrompt, id, `{"disposition":"started"}`),
				frameAgentStart, frameTurnStart, userStart("go"), userEnd("go"), assistantStart(),
			} {
				tr.PushStdoutLine(f)
			}
		case cmd["type"] == cmdPrompt && text == "more":
			// The run stops and Pi answers the old abort; only then does it read the
			// new prompt, which starts the next run.
			for _, f := range []string{
				assistantEnd("", "aborted"), turnEnd("aborted"), frameAgentEnd,
				resp(cmdAbort, staleAbort, ""),
				frameSettled,
				resp(cmdPrompt, id, `{"disposition":"started"}`),
				frameAgentStart, frameTurnStart, userStart("more"), userEnd("more"),
				assistantStart(), assistantEnd("ok", "stop"), turnEnd("stop"), frameAgentEnd, frameSettled,
			} {
				tr.PushStdoutLine(f)
			}
		}
	})
	host := p3Host(t, tr)
	ad := New()
	r, err := ad.Open(ctx, host, openReq(t))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "go", ClientMsgID: "c1"}); err != nil {
		t.Fatal(err)
	}
	var cp runtime.CheckpointEvent
	waitFor(t, r.Events(), func(ev runtime.Event) bool {
		if c, ok := ev.(runtime.CheckpointEvent); ok {
			cp = c
		}
		m, ok := ev.(runtime.MessageEvent)
		return ok && m.Role == runtime.RoleUser
	})
	if cp.State.AdapterState == nil {
		t.Fatal("no checkpoint before the run started")
	}
	go func() { _, _ = r.Interrupt(ctx) }()
	select {
	case staleAbort = <-abortID:
	case <-time.After(5 * time.Second):
		t.Fatal("Interrupt wrote no abort")
	}
	if err := tr.Detach(); err != nil {
		t.Fatal(err)
	}

	r2, err := ad.Attach(ctx, host, tr.ResumeFrom(cp.State.LastSeq), cp.State)
	if err != nil {
		t.Fatal(err)
	}
	defer r2.Close(ctx, true)
	res, err := r2.Send(ctx, runtime.TurnInput{Text: "more", When: runtime.WhenSteer, ClientMsgID: "c2"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Disposition != runtime.DispositionStarted {
		t.Errorf("Send after the restart = %v, want started (Pi's answer to this prompt)", res.Disposition)
	}
	ts := waitFor(t, r2.Events(), func(ev runtime.Event) bool {
		s, ok := ev.(runtime.TurnStartedEvent)
		return ok && s.Prompt != "go"
	}).(runtime.TurnStartedEvent)
	if ts.ClientMsgID != "c2" || ts.Prompt != "more" || ts.Trigger != runtime.TriggerUser {
		t.Errorf("turn after the restart = %+v, want the prompt's client c2", ts)
	}
	waitFor(t, r2.Events(), func(ev runtime.Event) bool {
		e, ok := ev.(runtime.TurnEndedEvent)
		return ok && e.TurnID == ts.TurnID
	})
}

// H2: Pi took the steer (and injected it) before its "queued" answer arrived. The
// item is tied to the unanswered command when it leaves the queue, so every event
// keeps the Send's ids.
func TestSteerTakenBeforeAnswerKeepsClientID(t *testing.T) {
	ctx := context.Background()
	tr := script(handshakeStep())
	n := 0
	tr.SetOnWrite(func(p []byte, tr *runtimetest.ReplayTransport) {
		var cmd map[string]any
		if json.Unmarshal(p, &cmd) != nil || cmd["type"] != cmdPrompt {
			return
		}
		id, _ := cmd["id"].(string)
		text, _ := cmd["message"].(string)
		n++
		if n == 1 {
			tr.PushStdoutLine(resp(cmdPrompt, id, `{"disposition":"started"}`))
			for _, f := range []string{frameAgentStart, frameTurnStart, userStart(text), userEnd(text), assistantStart(), assistantEnd("calling", "toolUse"), toolStartFrame} {
				tr.PushStdoutLine(f)
			}
			return
		}
		for _, f := range []string{
			`{"type":"queue_update","steering":["` + text + `"],"followUp":[]}`,
			toolEndFrame, r5ToolResultMsg("start"), r5ToolResultMsg("end"), turnEnd("toolUse"),
			frameTurnStart, `{"type":"queue_update","steering":[],"followUp":[]}`, userStart(text), userEnd(text),
			resp(cmdPrompt, id, `{"disposition":"queued"}`),
			assistantStart(), assistantEnd("done", "stop"), turnEnd("stop"), frameAgentEnd, frameSettled,
		} {
			tr.PushStdoutLine(f)
		}
	})
	r, err := New().Open(ctx, p3Host(t, tr), openReq(t))
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close(ctx, true)
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "go", ClientMsgID: "c1"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.ToolStartedEvent); return ok })
	res, err := r.Send(ctx, runtime.TurnInput{Text: "steer me", When: runtime.WhenSteer, ClientMsgID: "c2"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Disposition != runtime.DispositionSteered {
		t.Errorf("disposition = %s, want steered", res.Disposition)
	}
	var states []string
	interjection := ""
	for _, ev := range collectUntil(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok }) {
		switch e := ev.(type) {
		case runtime.QueueEvent:
			if e.MessageID != res.MessageID || e.ClientMsgID != "c2" {
				t.Errorf("queue event %s = %s/%q, want %s/c2", e.State, e.MessageID, e.ClientMsgID, res.MessageID)
			}
			states = append(states, string(e.State))
		case runtime.MessageEvent:
			if e.Interjection {
				interjection = e.ClientMsgID
			}
		}
	}
	if !slices.Equal(states, []string{"queued", "started"}) {
		t.Errorf("queue lifecycle = %v, want [queued started]", states)
	}
	if interjection != "c2" {
		t.Errorf("interjection client = %q, want c2", interjection)
	}
	if ok, why := r.CanIdleRelease(); !ok {
		t.Errorf("CanIdleRelease = false (%s)", why)
	}
}

// H2: a "started" answer whose run fails before agent_start (Pi reports the
// failure as an assistant message) still opens and ends the command's turn.
func TestStartedRunFailingBeforeAgentStart(t *testing.T) {
	for _, tc := range []struct {
		name   string
		frames []string
		status runtime.TurnStatus
	}{
		{"failure message", []string{
			`{"type":"message_start","message":{"role":"assistant","content":[{"type":"text","text":""}],"stopReason":"error","errorMessage":"boom","timestamp":1795518445718}}`,
			`{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":""}],"stopReason":"error","errorMessage":"boom","timestamp":1795518445718}}`,
			turnEnd("error"), frameAgentEnd, frameSettled,
		}, runtime.TurnFailed},
		{"aborted without events", []string{frameSettledAbort}, runtime.TurnInterrupted},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			tr := script(handshakeStep())
			tr.SetOnWrite(func(p []byte, tr *runtimetest.ReplayTransport) {
				var cmd map[string]any
				if json.Unmarshal(p, &cmd) != nil || cmd["type"] != cmdPrompt {
					return
				}
				id, _ := cmd["id"].(string)
				tr.PushStdoutLine(resp(cmdPrompt, id, `{"disposition":"started"}`))
				for _, f := range tc.frames {
					tr.PushStdoutLine(f)
				}
			})
			r, err := New().Open(ctx, p3Host(t, tr), openReq(t))
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close(ctx, true)
			if _, err := r.Send(ctx, runtime.TurnInput{Text: "go", ClientMsgID: "c1"}); err != nil {
				t.Fatal(err)
			}
			evs := collectUntil(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
			var start *runtime.TurnStartedEvent
			for _, ev := range evs {
				if ts, ok := ev.(runtime.TurnStartedEvent); ok {
					start = &ts
				}
			}
			end := evs[len(evs)-1].(runtime.TurnEndedEvent)
			if start == nil || start.ClientMsgID != "c1" || start.TurnID != end.TurnID {
				t.Fatalf("turn = %+v ending %+v, want c1's turn", start, end)
			}
			if end.Status != tc.status {
				t.Errorf("status = %s, want %s", end.Status, tc.status)
			}
			time.Sleep(20 * time.Millisecond)
			if ok, why := r.CanIdleRelease(); !ok {
				t.Errorf("CanIdleRelease = false (%s)", why)
			}
		})
	}
}

// M4: an extension run Pi starts while settling, ahead of a deferred steer, has no
// "started" answer and must not take the steer's identity; the steer's own run
// does.
func TestExtensionRunBeforeDeferredSteerIsNotClaimed(t *testing.T) {
	ctx := context.Background()
	tr := script(handshakeStep())
	n := 0
	tr.SetOnWrite(func(p []byte, tr *runtimetest.ReplayTransport) {
		var cmd map[string]any
		if json.Unmarshal(p, &cmd) != nil || cmd["type"] != cmdPrompt {
			return
		}
		id, _ := cmd["id"].(string)
		text, _ := cmd["message"].(string)
		n++
		if n == 1 {
			tr.PushStdoutLine(resp(cmdPrompt, id, `{"disposition":"started"}`))
			for _, f := range []string{frameAgentStart, frameTurnStart, userStart(text), userEnd(text), assistantStart()} {
				tr.PushStdoutLine(f)
			}
			return
		}
		// The steer reaches Pi while it emits agent_settled: deferred, behind the
		// run an extension asked for in its agent_settled handler.
		lines := []string{assistantEnd("ok", "stop"), turnEnd("stop"), frameAgentEnd, frameSettled}
		lines = append(lines, customMessageFrames...)
		lines = append(lines,
			resp(cmdPrompt, id, `{"disposition":"started"}`),
			frameAgentStart, frameTurnStart, userStart(text), userEnd(text),
			assistantStart(), assistantEnd("ok", "stop"), turnEnd("stop"), frameAgentEnd, frameSettled)
		for _, f := range lines {
			tr.PushStdoutLine(f)
		}
	})
	r, err := New().Open(ctx, p3Host(t, tr), openReq(t))
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close(ctx, true)
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "go", ClientMsgID: "c1"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnStartedEvent); return ok })
	res, err := r.Send(ctx, runtime.TurnInput{Text: "steer", When: runtime.WhenSteer, ClientMsgID: "c2"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Disposition != runtime.DispositionStarted {
		t.Errorf("disposition = %s, want started", res.Disposition)
	}
	var starts []runtime.TurnStartedEvent
	ends := 0
	collectUntil(t, r.Events(), func(ev runtime.Event) bool {
		switch e := ev.(type) {
		case runtime.TurnStartedEvent:
			starts = append(starts, e)
		case runtime.TurnEndedEvent:
			ends++
		}
		return ends == 3
	})
	if len(starts) != 2 || starts[0].ClientMsgID != "" || starts[0].Trigger != runtime.TriggerContinuation ||
		starts[1].ClientMsgID != "c2" || starts[1].Prompt != "steer" {
		t.Errorf("turns after the steer = %+v, want [continuation, c2 steer]", starts)
	}
}

// A steer left in Pi's queue (an abort keeps it) is drained at the start of the
// next run; in a run an extension started that is an interjection with the
// steer's client id, not the continuation turn's prompt.
func TestLeftoverSteerInContinuationTurnIsInterjection(t *testing.T) {
	ctx := context.Background()
	tr := script(handshakeStep())
	n := 0
	tr.SetOnWrite(func(p []byte, tr *runtimetest.ReplayTransport) {
		var cmd map[string]any
		if json.Unmarshal(p, &cmd) != nil || cmd["type"] != cmdPrompt {
			return
		}
		id, _ := cmd["id"].(string)
		text, _ := cmd["message"].(string)
		n++
		if n == 1 {
			tr.PushStdoutLine(resp(cmdPrompt, id, `{"disposition":"started"}`))
			for _, f := range []string{frameAgentStart, frameTurnStart, userStart(text), userEnd(text), assistantStart()} {
				tr.PushStdoutLine(f)
			}
			return
		}
		tr.PushStdoutLine(`{"type":"queue_update","steering":["` + text + `"],"followUp":[]}`)
		tr.PushStdoutLine(resp(cmdPrompt, id, `{"disposition":"queued"}`))
		// The run is aborted elsewhere (Pi keeps its queue), then an extension
		// starts a run: Pi drains the leftover steer at its start.
		for _, f := range []string{
			assistantEnd("", "aborted"), turnEnd("aborted"), frameAgentEnd, frameSettledAbort,
			frameAgentStart, frameTurnStart,
			`{"type":"message_start","message":{"role":"custom","customType":"ping","content":"tick","display":true,"timestamp":1795518445800}}`,
			`{"type":"message_end","message":{"role":"custom","customType":"ping","content":"tick","display":true,"timestamp":1795518445800}}`,
			`{"type":"queue_update","steering":[],"followUp":[]}`, userStart(text), userEnd(text),
			assistantStart(), assistantEnd("ok", "stop"), turnEnd("stop"), frameAgentEnd, frameSettled,
		} {
			tr.PushStdoutLine(f)
		}
	})
	r, err := New().Open(ctx, p3Host(t, tr), openReq(t))
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close(ctx, true)
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "go", ClientMsgID: "c1"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnStartedEvent); return ok })
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "later", When: runtime.WhenSteer, ClientMsgID: "c2"}); err != nil {
		t.Fatal(err)
	}
	ends := 0
	var msg *runtime.MessageEvent
	collectUntil(t, r.Events(), func(ev runtime.Event) bool {
		switch e := ev.(type) {
		case runtime.TurnEndedEvent:
			ends++
		case runtime.MessageEvent:
			if e.Role == runtime.RoleUser {
				msg = &e
			}
		}
		return ends == 2
	})
	if msg == nil || !msg.Interjection || msg.ClientMsgID != "c2" {
		t.Errorf("leftover steer item = %+v, want an interjection carrying c2", msg)
	}
}

// Clear with Pi's own order: the clear's queue_update first, then the answer
// listing what it dropped. The cancellation keeps the Send's ids.
func TestClearAnswerAfterQueueUpdateCancelsWithIDs(t *testing.T) {
	ctx := context.Background()
	tr := script(handshakeStep())
	n := 0
	tr.SetOnWrite(func(p []byte, tr *runtimetest.ReplayTransport) {
		var cmd map[string]any
		if json.Unmarshal(p, &cmd) != nil {
			return
		}
		id, _ := cmd["id"].(string)
		switch cmd["type"] {
		case cmdPrompt:
			text, _ := cmd["message"].(string)
			n++
			if n == 1 {
				tr.PushStdoutLine(resp(cmdPrompt, id, `{"disposition":"started"}`))
				for _, f := range []string{frameAgentStart, frameTurnStart, userStart(text), userEnd(text), assistantStart()} {
					tr.PushStdoutLine(f)
				}
				return
			}
			tr.PushStdoutLine(`{"type":"queue_update","steering":[],"followUp":["` + text + `"]}`)
			tr.PushStdoutLine(resp(cmdPrompt, id, `{"disposition":"queued"}`))
		case cmdClearQueue:
			tr.PushStdoutLine(`{"type":"queue_update","steering":[],"followUp":[]}`)
			tr.PushStdoutLine(resp(cmdClearQueue, id, `{"steering":[],"followUp":["later"]}`))
		}
	})
	r, err := New().Open(ctx, p3Host(t, tr), openReq(t))
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close(ctx, true)
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "go", ClientMsgID: "c1"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnStartedEvent); return ok })
	res, err := r.Send(ctx, runtime.TurnInput{Text: "later", When: runtime.WhenAfterTurn, ClientMsgID: "c2"})
	if err != nil {
		t.Fatal(err)
	}
	out, err := r.QueueAction(ctx, runtime.QueueActionReq{Kind: runtime.QueueClear})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(out.WithdrawnTexts, []string{"later"}) {
		t.Errorf("withdrawn = %v", out.WithdrawnTexts)
	}
	cancelled := waitFor(t, r.Events(), func(ev runtime.Event) bool {
		q, ok := ev.(runtime.QueueEvent)
		return ok && q.State == runtime.QueueCancelled
	}).(runtime.QueueEvent)
	if cancelled.MessageID != res.MessageID || cancelled.ClientMsgID != "c2" {
		t.Errorf("cancelled = %+v, want %s/c2", cancelled, res.MessageID)
	}
	time.Sleep(20 * time.Millisecond)
	var st adapterState
	_ = json.Unmarshal(r.State().AdapterState, &st)
	if len(st.Queue) != 0 || len(st.Limbo) != 0 || len(st.ClearCmds) != 0 {
		t.Errorf("state after the clear: queue=%+v limbo=%+v clears=%v", st.Queue, st.Limbo, st.ClearCmds)
	}
}

// Tool output: Pi sends the whole partial result each time; a growing snapshot is
// streamed as deltas, anything else replaces the summary, and the checkpoint only
// keeps a checksum of what was streamed.
func TestToolOutputStreamsAsDeltas(t *testing.T) {
	ctx := context.Background()
	update := func(text string) string {
		return `{"type":"tool_execution_update","toolCallId":"call_a1","toolName":"bash","partialResult":{"content":[{"type":"text","text":"` + text + `"}]}}`
	}
	tr := script(handshakeStep())
	tr.SetOnWrite(func(p []byte, tr *runtimetest.ReplayTransport) {
		var cmd map[string]any
		if json.Unmarshal(p, &cmd) != nil || cmd["type"] != cmdPrompt {
			return
		}
		id, _ := cmd["id"].(string)
		tr.PushStdoutLine(resp(cmdPrompt, id, `{"disposition":"started"}`))
		for _, f := range []string{
			frameAgentStart, frameTurnStart, userStart("go"), userEnd("go"), assistantStart(), assistantEnd("run", "toolUse"),
			`{"type":"tool_execution_start","toolCallId":"call_a1","toolName":"bash","args":{"command":"build"}}`,
			update("OUTPUT-LINE-ONE"), update("OUTPUT-LINE-ONE OUTPUT-LINE-TWO"), update("tail only, and longer than what came before"),
		} {
			tr.PushStdoutLine(f)
		}
	})
	r, err := New().Open(ctx, p3Host(t, tr), openReq(t))
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close(ctx, true)
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "go"}); err != nil {
		t.Fatal(err)
	}
	var deltas []string
	var lastCP runtime.CheckpointEvent
	collectUntil(t, r.Events(), func(ev runtime.Event) bool {
		switch e := ev.(type) {
		case runtime.ToolOutputDeltaEvent:
			deltas = append(deltas, e.Delta)
		case runtime.CheckpointEvent:
			lastCP = e
		case runtime.ToolUpdatedEvent:
			return e.Summary == "tail only, and longer than what came before"
		}
		return false
	})
	if !slices.Equal(deltas, []string{"OUTPUT-LINE-ONE", " OUTPUT-LINE-TWO"}) {
		t.Errorf("deltas = %q", deltas)
	}
	if strings.Contains(string(lastCP.State.AdapterState), "OUTPUT-LINE") {
		t.Errorf("checkpoint carries tool output: %s", lastCP.State.AdapterState)
	}
}
