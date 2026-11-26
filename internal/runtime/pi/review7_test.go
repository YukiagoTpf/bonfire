package pi

// Round-7 review repros (contract v4). Each test fails on de4253b.

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

// r7Pi is a small scripted Pi whose session can move to another file (Rewind),
// whose get_entries reads the current file, and whose turns are given by run.
type r7Pi struct {
	t   *testing.T
	mu  sync.Mutex
	cur string
	sid string
	run func(id, text string, tr *runtimetest.ReplayTransport)
}

func (p *r7Pi) file() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.cur
}

func r7Open(t *testing.T, p *r7Pi, resume bool) (runtime.Runner, *runtimetest.ReplayTransport) {
	t.Helper()
	tr := script(step{
		cmd: `{"type":"get_state","id":"bonfire-1"}`,
		in:  []string{resp(cmdGetState, "bonfire-1", strings.ReplaceAll(stateJSONWithFile(p.file()), sessionID, p.sid))},
	})
	tr.SetOnWrite(func(b []byte, tr *runtimetest.ReplayTransport) {
		var cmd map[string]any
		if json.Unmarshal(b, &cmd) != nil {
			return
		}
		id, _ := cmd["id"].(string)
		switch cmd["type"] {
		case cmdGetEntries:
			since, _ := cmd["since"].(string)
			tr.PushStdoutLine(entriesAnswer(p.file(), id, since))
		case cmdGetState:
			if id != "bonfire-1" {
				p.mu.Lock()
				st := strings.ReplaceAll(stateJSONWithFile(p.cur), sessionID, p.sid)
				p.mu.Unlock()
				tr.PushStdoutLine(resp(cmdGetState, id, st))
			}
		case cmdFork:
			// Pi's fork(entryId): the branch before the user entry moves to a new
			// file and the session continues there.
			target, _ := cmd["entryId"].(string)
			p.mu.Lock()
			entries, _ := readSessionEntries(p.cur)
			var keep []string
			raw, _ := os.ReadFile(p.cur)
			lines := splitLines(raw)
			for i, e := range entries {
				if e.ID == target {
					break
				}
				keep = append(keep, string(lines[i+1]))
			}
			p.sid = "01a20d48-0000-7000-8000-0000000000f7"
			p.cur = filepath.Join(filepath.Dir(p.cur), "rewound.jsonl")
			writeSessionFile(p.t, p.cur, p.sid, testCwd, keep)
			p.mu.Unlock()
			tr.PushStdoutLine(resp(cmdFork, id, `{"text":"x","cancelled":false}`))
		case cmdPrompt:
			text, _ := cmd["message"].(string)
			p.run(id, text, tr)
		}
	})
	host := runtimetest.NewFakeHost(t)
	host.SetBinary("pi", "/usr/local/bin/pi")
	host.OnSpawn = func(context.Context, string, runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "holder-r7"}, nil
	}
	req := openReq(t)
	if resume {
		req.ResumeNativeID = p.file()
	}
	r, err := New().Open(context.Background(), host, req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close(context.Background(), true) })
	return r, tr
}

// plainTurn writes and reports one prompt + final answer.
func (p *r7Pi) plainTurn(id, text string, tr *runtimetest.ReplayTransport) {
	appendSessionTurn(p.t, p.file(), text)
	tr.PushStdoutLine(resp(cmdPrompt, id, `{"disposition":"started"}`))
	for _, f := range []string{frameAgentStart, frameTurnStart, userStart(text), userEnd(text),
		assistantStart(), assistantEnd("ok", "stop"), turnEnd("stop"), frameAgentEnd, frameSettled} {
		tr.PushStdoutLine(f)
	}
}

// collectItems runs prompts one by one and returns every MessageEvent item id.
func r7Turns(t *testing.T, r runtime.Runner, prompts ...string) []string {
	t.Helper()
	var items []string
	for _, p := range prompts {
		if _, err := r.Send(context.Background(), runtime.TurnInput{Text: p}); err != nil {
			t.Fatalf("Send %q: %v", p, err)
		}
		for _, ev := range collectUntil(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok }) {
			if m, ok := ev.(runtime.MessageEvent); ok {
				items = append(items, string(m.Role)+":"+m.ItemID)
			}
		}
	}
	return items
}

// R7-1 (v4 regression for assistants, pre-existing for users): item ids are
// seeded from the file at startup. After a Rewind the session continues in a file
// that holds only the kept branch, so once that session is resumed in a new
// process (idle release, holder crash) the counters restart below the ids the
// conversation already used, and the next turn reuses them. Before v4 assistant
// items carried the turn id and could not repeat; R8 (review 4) made user ids
// unique across an in-process Rewind, but not across a Rewind plus resume.
func TestR7ItemIDsRepeatAfterRewindAndResume(t *testing.T) {
	p := &r7Pi{t: t, cur: newSessionFile(t), sid: sessionID}
	p.run = p.plainTurn
	r, _ := r7Open(t, p, false)
	items := r7Turns(t, r, "one", "two", "three")
	two := ""
	entries, _ := readSessionEntries(p.file())
	for _, e := range entries {
		if isUserEntry(e) && strings.Contains(string(e.Message), `"two"`) {
			two = e.ID
		}
	}
	if _, err := r.Rewind(context.Background(), runtime.RewindReq{Target: runtime.TurnRef{Anchor: two}}); err != nil {
		t.Fatalf("Rewind: %v", err)
	}
	items = append(items, r7Turns(t, r, "four")...)
	_ = r.Close(context.Background(), true)

	// The rewound session idles out and is resumed in a new process.
	r2, _ := r7Open(t, p, true)
	items = append(items, r7Turns(t, r2, "five")...)

	seen := map[string]bool{}
	var dup []string
	for _, id := range items {
		if seen[id] {
			dup = append(dup, id)
		}
		seen[id] = true
	}
	if len(dup) > 0 {
		t.Fatalf("item ids repeat within one conversation (rewind + resume): %v in %v", dup, items)
	}
}

// R7-2: Fork(at) cuts at the next turnStarts boundary, and turnStarts reads a user
// message right after a finished answer as a new turn. A steer Pi injects while
// the model writes its final answer lands exactly there (Pi delivers steers after
// a turn_end, and the answer had no tool calls), so Fork of that live turn stops
// in the middle of it: the steer and the answer to it are left out, although the
// contract says Fork(at) holds everything through the end of turn at.
func TestR7ForkCutsTurnAtSteerAfterFinalAnswer(t *testing.T) {
	file := newSessionFile(t)
	p := &r7Pi{t: t, cur: file, sid: sessionID}
	p.run = func(id, text string, tr *runtimetest.ReplayTransport) {
		appendRaw(t, file,
			userEntry("u1", "", text), asstEntry("a1", "u1", "first answer", "stop"),
			userEntry("s1", "a1", "also mention tests"), asstEntry("a2", "s1", "second answer", "stop"))
		for _, f := range []string{
			resp(cmdPrompt, id, `{"disposition":"started"}`),
			frameAgentStart, frameTurnStart, userStart(text), userEnd(text),
			assistantStart(), assistantEnd("first answer", "stop"), turnEnd("stop"),
			// Pi took the steer at the turn boundary and asks the model again.
			frameTurnStart, userStart("also mention tests"), userEnd("also mention tests"),
			assistantStart(), assistantEnd("second answer", "stop"), turnEnd("stop"),
			frameAgentEnd, frameSettled,
		} {
			tr.PushStdoutLine(f)
		}
	}
	r, _ := r7Open(t, p, false)
	if _, err := r.Send(context.Background(), runtime.TurnInput{Text: "write the doc"}); err != nil {
		t.Fatal(err)
	}
	var turns int
	var anchor string
	for _, ev := range collectUntil(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok }) {
		switch e := ev.(type) {
		case runtime.TurnStartedEvent:
			turns++
		case runtime.TurnEndedEvent:
			anchor = e.NativeAnchor
		}
	}
	if turns != 1 || anchor != "u1" {
		t.Fatalf("live: %d turns, anchor %q; want one turn anchored at u1", turns, anchor)
	}
	got := forkOnce(t, r, runtime.TurnRef{Anchor: anchor}, file)
	want := []string{"u1", "a1", "s1", "a2"}
	if !slices.Equal(got, want) {
		t.Fatalf("Fork(at the only turn) copied %v, want the whole turn %v", got, want)
	}
}

// R7-3: a steer Pi accepted ("queued") but never injected because the run ended
// first (an extension aborted it, or the steer reached Pi after its last steering
// check) stays in Pi's queue. The turn ends without a QueueDiscarded (contract v4:
// RuntimeEnv puts discarded steers back at the head of its queue), and the mirror
// keeps the item, so the session can never be idle-released; the words surface
// only as an interjection in whatever turn the user starts next.
func TestR7SteerLeftInPiQueueAfterTurnEnds(t *testing.T) {
	file := newSessionFile(t)
	p := &r7Pi{t: t, cur: file, sid: sessionID}
	var mu sync.Mutex
	steerID := ""
	p.run = func(id, text string, tr *runtimetest.ReplayTransport) {
		appendRaw(t, file, userEntry("u1", "", text))
		for _, f := range []string{resp(cmdPrompt, id, `{"disposition":"started"}`), frameAgentStart, frameTurnStart, userStart(text), userEnd(text), assistantStart()} {
			tr.PushStdoutLine(f)
		}
	}
	r, tr := r7Open(t, p, false)
	// This Pi never answers clear_queue: the settle clear is given up after the
	// lookup timeout and the steer handed back then (review 10).
	setAnchorWait(r, 100*time.Millisecond)
	tr.SetOnWrite(func(b []byte, tr *runtimetest.ReplayTransport) {
		var cmd map[string]any
		if json.Unmarshal(b, &cmd) != nil {
			return
		}
		id, _ := cmd["id"].(string)
		switch cmd["type"] {
		case cmdGetEntries:
			since, _ := cmd["since"].(string)
			tr.PushStdoutLine(entriesAnswer(file, id, since))
		case cmdPrompt:
			text, _ := cmd["message"].(string)
			if cmd["streamingBehavior"] == "steer" {
				mu.Lock()
				steerID = id
				mu.Unlock()
				tr.PushStdoutLine(fmt.Sprintf(`{"type":"queue_update","steering":[%q],"followUp":[]}`, text))
				tr.PushStdoutLine(resp(cmdPrompt, id, `{"disposition":"queued"}`))
				return
			}
			p.run(id, text, tr)
		}
	})
	if _, err := r.Send(context.Background(), runtime.TurnInput{Text: "go"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnStartedEvent); return ok })
	time.Sleep(20 * time.Millisecond)
	res, err := r.Send(context.Background(), runtime.TurnInput{Text: "and the tests", ClientMsgID: "c-steer", When: runtime.WhenSteer})
	if err != nil || res.Disposition != runtime.DispositionSteered {
		t.Fatalf("steer: %+v %v", res, err)
	}
	// An extension aborts the run; Pi keeps its steering queue.
	appendRaw(t, file, asstEntry("a1", "u1", "", "aborted"))
	for _, f := range []string{assistantEnd("", "aborted"), turnEnd("aborted"), frameAgentEnd, frameSettledAbort} {
		tr.PushStdoutLine(f)
	}
	evs := collectUntil(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	evs = append(evs, drainEvents(r.Events(), 600*time.Millisecond)...)
	gaveBack := false
	for _, ev := range evs {
		if q, ok := ev.(runtime.QueueEvent); ok && q.ClientMsgID == "c-steer" && (q.State == runtime.QueueDiscarded || q.State == runtime.QueueCancelled) {
			gaveBack = true
		}
	}
	ok, why := r.CanIdleRelease()
	if !gaveBack {
		t.Fatalf("turn ended with the steer still in Pi's queue and no QueueDiscarded/Cancelled for it (CanIdleRelease=%v %q, steer cmd %s)", ok, why, steerID)
	}
	if !ok {
		t.Fatalf("after the turn, CanIdleRelease = false (%s): the session can never be released", why)
	}
}

// R7-4: anchorFrom without a cursor (after "Entry not found" or a lookup that timed
// out) ignores m when the turn reported no user message (an extension's run) or
// the walk does not reach the cursor: the next cursor becomes Pi's leaf even
// though the next turn already wrote entries whose events are still held, so that
// turn later walks from its own leaf and misses its first user entry.
func TestR7AnchorFromFullIgnoresHeldEntries(t *testing.T) {
	entries := rawEntries(t,
		userEntry("u1", "", "one"), asstEntry("a1", "u1", "ok", "stop"),
		customEntry("x1", "a1"), asstEntry("a2", "x1", "pong", "stop"),
		// The next turn (a prompt Pi deferred past agent_settled) already wrote these;
		// their message_end lines are held (m = 2).
		userEntry("u2", "a2", "two"), asstEntry("a3", "u2", "ok", "stop"),
	)
	_, next, _ := anchorFrom(entries, "a3", "", true, 0, 2)
	if next != "a2" {
		t.Fatalf("next cursor = %q, want a2 (right before the held turn's u2)", next)
	}
}

// R7-5: Fork(at) of a finished turn while the next turn runs must stop where the
// running turn begins ("a running turn cannot be copied"). When the running turn
// is an extension's run (it begins with a custom message) and a user message
// already followed one of its answers, turnStarts finds that user message first
// and the copy takes half of the running turn.
func TestR7ForkWhileExtensionRunCopiesHalfOfIt(t *testing.T) {
	file := newSessionFile(t)
	p := &r7Pi{t: t, cur: file, sid: sessionID}
	p.run = p.plainTurn
	r, tr := r7Open(t, p, false)
	r7Turns(t, r, "one")
	// An extension starts a run; it answers, then a message the extension steered
	// in is injected; the run goes on.
	appendRaw(t, file, customEntry("x1", "a1"), asstEntry("a2", "x1", "pong", "stop"), userEntry("u9", "a2", "ext steer"))
	for _, f := range []string{frameAgentStart, frameTurnStart,
		`{"type":"message_start","message":{"role":"custom","customType":"ping","content":"tick","display":true,"timestamp":1795518445800}}`,
		`{"type":"message_end","message":{"role":"custom","customType":"ping","content":"tick","display":true,"timestamp":1795518445800}}`,
		assistantStart(), assistantEnd("pong", "stop"), turnEnd("stop"), frameTurnStart, userStart("ext steer"), userEnd("ext steer"), assistantStart()} {
		tr.PushStdoutLine(f)
	}
	waitFor(t, r.Events(), func(ev runtime.Event) bool {
		m, ok := ev.(runtime.MessageEvent)
		return ok && m.Text == "ext steer"
	})
	got := forkOnce(t, r, runtime.TurnRef{Anchor: "u1"}, file)
	if want := []string{"u1", "a1"}; !slices.Equal(got, want) {
		t.Fatalf("Fork(at u1) while the extension's run is running copied %v, want %v", got, want)
	}
}

// R7-6: the get_entries answer is one stdout line holding every entry the turn
// wrote (in a whole-session lookup, every entry of the session). The holder
// delivers it in 32 KiB frames and every frame's checkpoint carries the partial
// line so far, so the bytes checkpointed for one lookup grow with the square of
// the answer: a turn whose entries hold 2 MB (tool results, pasted images) makes
// RuntimeEnv persist tens of MB just to learn one anchor, and a whole-session
// lookup on a large session runs past anchorTimeout, which ends the turn without
// an anchor and leaves the cursor unknown, so the next turn reads the whole
// session again.
func TestR7LookupAnswerCheckpointsGrowQuadratically(t *testing.T) {
	file := newSessionFile(t)
	big := strings.Repeat("z", 2<<20)
	p := &r7Pi{t: t, cur: file, sid: sessionID}
	p.run = func(id, text string, tr *runtimetest.ReplayTransport) {
		appendRaw(t, file, userEntry("u1", "", text),
			fmt.Sprintf(`{"type":"message","id":"r1","parentId":"u1","timestamp":"2026-11-24T12:00:01.000Z","message":{"role":"toolResult","toolCallId":"c","toolName":"read","content":[{"type":"text","text":%q}],"isError":false}}`, big),
			asstEntry("a1", "r1", "ok", "stop"))
		for _, f := range []string{resp(cmdPrompt, id, `{"disposition":"started"}`), frameAgentStart, frameTurnStart, userStart(text), userEnd(text),
			assistantStart(), assistantEnd("ok", "stop"), turnEnd("stop"), frameAgentEnd, frameSettled} {
			tr.PushStdoutLine(f)
		}
	}
	r, tr := r7Open(t, p, false)
	tr.SetMaxFrameBytes(32 << 10)
	if _, err := r.Send(context.Background(), runtime.TurnInput{Text: "read it"}); err != nil {
		t.Fatal(err)
	}
	total, n := 0, 0
	for _, ev := range collectUntil(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok }) {
		if cp, ok := ev.(runtime.CheckpointEvent); ok {
			total += len(cp.State.AdapterState)
			n++
		}
	}
	t.Logf("%d checkpoints, %d MB of AdapterState for a %d MB answer", n, total>>20, len(big)>>20)
	if total > 8*len(big) {
		t.Fatalf("checkpoints before TurnEnded total %d MB for a %d MB lookup answer (quadratic in the answer)", total>>20, len(big)>>20)
	}
}
