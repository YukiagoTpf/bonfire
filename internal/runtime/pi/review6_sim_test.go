package pi

// Round-6 reviewer probe: a small model of Pi 1.6.0's RPC session (agent-session.js
// prompt/_startRun/_emitAgentSettled + agent-loop.js runLoop) driven by random
// client operations. Each round checks turn pairing, client_msg_id attribution,
// idle release and Fork(turn) against ground truth from the model.
//
// Contract v4 adaptation: Bonfire sends only prompts and steers (the after-turn
// queue is RuntimeEnv's), the model answers get_entries like Pi, every turn's late
// anchor must be the entry id the model wrote for the turn's first user message,
// and Fork goes by those anchors, cutting where the file shows the next turn.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

type simEntry struct {
	id     string
	role   string
	text   string
	opener bool // user message that opens a hub turn (prompt run or taken follow-up)
	raw    string
}

type fakePi struct {
	t    *testing.T
	tr   *runtimetest.ReplayTransport
	file string
	// expand turns "/tpl X" into "EXPANDED X" like a prompt template.
	expand bool
	// forkCuts records entryIds Rewind asked Pi to fork at.
	forkCuts []string

	mu          sync.Mutex
	rng         *rand.Rand
	streaming   bool
	settling    bool
	abortReq    bool
	deferred    []func()
	agentSteer  []string
	agentFollow []string
	dispSteer   []string
	dispFollow  []string
	idleWaiters []string
	running     int // runs in flight (including deferred ones)
	entries     []simEntry
	seq         int
	maxDelayUS  int
	log         []string
}

func (p *fakePi) out(line string) {
	p.log = append(p.log, "<< "+line)
	p.tr.PushStdoutLine(line)
}

// await releases the lock at a JS await point.
func (p *fakePi) await() {
	d := time.Duration(p.rng.Intn(p.maxDelayUS+1)) * time.Microsecond
	p.mu.Unlock()
	time.Sleep(d)
	p.mu.Lock()
}

func (p *fakePi) appendEntry(role, text string, opener bool) string {
	p.seq++
	id := fmt.Sprintf("e%04d", p.seq)
	parent := "null"
	if n := len(p.entries); n > 0 {
		parent = strconv.Quote(p.entries[n-1].id)
	}
	msg := ""
	switch role {
	case "user":
		msg = fmt.Sprintf(`{"role":"user","content":[{"type":"text","text":%q}]}`, text)
	case "assistant":
		msg = fmt.Sprintf(`{"role":"assistant","content":[{"type":"text","text":"ok"}],"stopReason":%q}`, text)
	case "toolResult":
		msg = `{"role":"toolResult","toolCallId":"call_a1","toolName":"write","content":[{"type":"text","text":"done"}],"isError":false}`
	}
	line := fmt.Sprintf(`{"type":"message","id":%q,"parentId":%s,"timestamp":"2026-11-25T00:00:00.000Z","message":%s}`+"\n", id, parent, msg)
	f, err := os.OpenFile(p.file, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		p.t.Errorf("sim append: %v", err)
		return id
	}
	f.WriteString(line)
	f.Close()
	p.entries = append(p.entries, simEntry{id: id, role: role, text: text, opener: opener, raw: strings.TrimSuffix(line, "\n")})
	return id
}

func (p *fakePi) queueUpdate() {
	b, _ := json.Marshal(map[string]any{"type": "queue_update", "steering": append([]string{}, p.dispSteer...), "followUp": append([]string{}, p.dispFollow...)})
	p.out(string(b))
}

// emitUser mirrors _handleAgentEvent: display-queue removal by text at
// message_start, persistence at message_end.
func (p *fakePi) emitUser(text string, opener bool) {
	if i := slices.Index(p.dispSteer, text); i >= 0 {
		p.dispSteer = slices.Delete(p.dispSteer, i, i+1)
		p.queueUpdate()
	} else if i := slices.Index(p.dispFollow, text); i >= 0 {
		p.dispFollow = slices.Delete(p.dispFollow, i, i+1)
		p.queueUpdate()
	}
	p.out(userStart(text))
	p.out(userEnd(text))
	p.appendEntry("user", text, opener)
}

func (p *fakePi) expandText(text string) string {
	if p.expand && strings.HasPrefix(text, "/tpl ") {
		return "EXPANDED " + strings.TrimPrefix(text, "/tpl ")
	}
	return text
}

// promptSync is prompt() up to its first await; mu is held.
func (p *fakePi) promptSync(id, text, behavior string, inline bool) {
	if p.settling {
		p.deferred = append(p.deferred, func() { p.promptSync(id, text, behavior, true) })
		return
	}
	if strings.HasPrefix(text, "/ext") {
		go func() {
			p.mu.Lock()
			p.await()
			p.out(resp(cmdPrompt, id, `{"disposition":"handled"}`))
			p.mu.Unlock()
		}()
		return
	}
	text = p.expandText(text)
	if p.streaming {
		switch behavior {
		case "steer":
			p.dispSteer = append(p.dispSteer, text)
			p.queueUpdate()
			p.agentSteer = append(p.agentSteer, text)
		case "followUp":
			p.dispFollow = append(p.dispFollow, text)
			p.queueUpdate()
			p.agentFollow = append(p.agentFollow, text)
		default:
			p.out(failResp(cmdPrompt, id, "Agent is already processing."))
			return
		}
		p.out(resp(cmdPrompt, id, `{"disposition":"queued"}`))
		return
	}
	p.streaming = true
	p.abortReq = false
	p.running++
	if inline {
		p.run(id, text)
		return
	}
	go func() {
		p.mu.Lock()
		p.run(id, text)
		p.mu.Unlock()
	}()
}

func (p *fakePi) takeSteer() []string {
	if len(p.agentSteer) == 0 {
		return nil
	}
	m := p.agentSteer[0]
	p.agentSteer = p.agentSteer[1:]
	return []string{m}
}

func (p *fakePi) takeFollow() []string {
	if len(p.agentFollow) == 0 {
		return nil
	}
	m := p.agentFollow[0]
	p.agentFollow = p.agentFollow[1:]
	return []string{m}
}

// run is _startRun + runLoop + _emitAgentSettled; mu is held on entry and exit.
func (p *fakePi) run(id, text string) {
	p.await() // _prepareRun (before_agent_start, compaction check)
	p.out(resp(cmdPrompt, id, `{"disposition":"started"}`))
	p.out(frameAgentStart)
	p.out(frameTurnStart)
	p.emitUser(text, true)
	pending := p.takeSteer()
	pendingFollow := false
	aborted := false
	hops := 0
	first := true
outer:
	for {
		more := true
		for more || len(pending) > 0 {
			if !first {
				p.out(frameTurnStart)
			}
			first = false
			for _, m := range pending {
				// A follow-up taken here opens a hub turn; a steer does not.
				p.emitUser(m, pendingFollow)
			}
			pending = nil
			pendingFollow = false
			p.await() // LLM
			if p.abortReq {
				p.out(assistantStart())
				p.out(assistantEnd("", "aborted"))
				p.appendEntry("assistant", "aborted", false)
				p.out(turnEnd("aborted"))
				aborted = true
				break outer
			}
			tool := hops < 3 && p.rng.Intn(2) == 0
			stop := "stop"
			if tool {
				stop = "toolUse"
				hops++
			}
			p.out(assistantStart())
			p.out(assistantEnd("ok", stop))
			p.appendEntry("assistant", stop, false)
			if tool {
				p.out(toolStartFrame)
				p.await()
				p.out(toolEndFrame)
				p.out(r5ToolResultMsg("start"))
				p.out(r5ToolResultMsg("end"))
				p.appendEntry("toolResult", "", false)
			}
			p.out(turnEnd(stop))
			more = tool
			pending = p.takeSteer()
		}
		if fu := p.takeFollow(); len(fu) > 0 {
			pending = fu
			pendingFollow = true
			continue
		}
		break
	}
	_ = aborted
	p.out(frameAgentEnd)
	p.streaming = false
	p.settling = true
	p.await() // extension agent_settled handlers
	if p.abortReq {
		p.out(frameSettledAbort)
	} else {
		p.out(frameSettled)
	}
	p.abortReq = false
	p.settling = false
	deferred := p.deferred
	p.deferred = nil
	for _, d := range deferred {
		d()
	}
	p.running--
	p.notifyIdle()
}

func (p *fakePi) idle() bool { return !p.streaming && !p.settling && p.running == 0 }

func (p *fakePi) notifyIdle() {
	if !p.idle() {
		return
	}
	for _, id := range p.idleWaiters {
		p.out(resp(cmdAbort, id, ""))
	}
	p.idleWaiters = nil
}

func (p *fakePi) handle(cmd map[string]any) {
	p.mu.Lock()
	defer p.mu.Unlock()
	id, _ := cmd["id"].(string)
	b, _ := json.Marshal(cmd)
	p.log = append(p.log, ">> "+string(b))
	switch cmd["type"] {
	case cmdGetState:
		st := stateJSONWithFile(p.file)
		if p.streaming {
			st = strings.Replace(st, `"isStreaming":false`, `"isStreaming":true`, 1)
		}
		p.out(resp(cmdGetState, id, st))
	case cmdPrompt:
		text, _ := cmd["message"].(string)
		behavior, _ := cmd["streamingBehavior"].(string)
		p.promptSync(id, text, behavior, false)
	case cmdClearQueue:
		b, _ := json.Marshal(map[string]any{"steering": append([]string{}, p.dispSteer...), "followUp": append([]string{}, p.dispFollow...)})
		p.dispSteer, p.dispFollow, p.agentSteer, p.agentFollow = nil, nil, nil, nil
		p.queueUpdate()
		p.out(resp(cmdClearQueue, id, string(b)))
	case cmdAbort:
		if p.streaming {
			p.abortReq = true
		}
		if p.idle() {
			p.out(resp(cmdAbort, id, ""))
			return
		}
		p.idleWaiters = append(p.idleWaiters, id)
	case cmdFork:
		entry, _ := cmd["entryId"].(string)
		p.forkCuts = append(p.forkCuts, entry)
		p.out(resp(cmdFork, id, `{"text":"x","cancelled":true}`))
	case cmdGetEntries:
		// rpc-mode.js get_entries: the entries after since, in file order.
		since, _ := cmd["since"].(string)
		from := 0
		if since != "" {
			from = -1
			for i, e := range p.entries {
				if e.id == since {
					from = i + 1
				}
			}
			if from < 0 {
				p.out(failResp(cmdGetEntries, id, "Entry not found: "+since))
				return
			}
		}
		raws := []string{}
		for _, e := range p.entries[from:] {
			raws = append(raws, e.raw)
		}
		leaf := "null"
		if n := len(p.entries); n > 0 {
			leaf = strconv.Quote(p.entries[n-1].id)
		}
		p.out(resp(cmdGetEntries, id, `{"entries":[`+strings.Join(raws, ",")+`],"leafId":`+leaf+`}`))
	default:
		p.out(resp(fmt.Sprint(cmd["type"]), id, ""))
	}
}

func newFakePi(t *testing.T, seed int64, maxDelayUS int) (*fakePi, *runtimetest.FakeHost) {
	file := newSessionFile(t)
	p := &fakePi{t: t, file: file, rng: rand.New(rand.NewSource(seed)), maxDelayUS: maxDelayUS}
	cmds := make(chan map[string]any, 64)
	p.tr = runtimetest.NewReplayTransport()
	p.tr.SetOnWrite(func(b []byte, _ *runtimetest.ReplayTransport) {
		var cmd map[string]any
		if json.Unmarshal(b, &cmd) == nil {
			cmds <- cmd
		}
	})
	go func() {
		for cmd := range cmds {
			p.handle(cmd)
		}
	}()
	host := runtimetest.NewFakeHost(t)
	host.SetBinary("pi", "/usr/local/bin/pi")
	host.OnSpawn = func(context.Context, string, runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: p.tr, HolderID: fmt.Sprintf("holder-%d", seed)}, nil
	}
	return p, host
}

type simSend struct {
	text string
	when runtime.TurnWhen
	disp runtime.SendDisposition
	err  error
}

type simResult struct {
	events []runtime.Event
	sends  map[string]*simSend
}

// simRound runs one random round and returns everything needed for the checks.
func simRound(t *testing.T, seed int64, ops int, withTemplates bool) (*fakePi, runtime.Runner, *simResult) {
	p, host := newFakePi(t, seed, 1500)
	p.expand = withTemplates
	ctx := context.Background()
	r, err := New().Open(ctx, host, openReq(t))
	if err != nil {
		t.Fatalf("seed %d: open: %v", seed, err)
	}
	res := &simResult{sends: map[string]*simSend{}}
	var evMu sync.Mutex
	evDone := make(chan struct{})
	go func() {
		defer close(evDone)
		for ev := range r.Events() {
			evMu.Lock()
			res.events = append(res.events, ev)
			evMu.Unlock()
		}
	}()
	var sendMu sync.Mutex
	var wg sync.WaitGroup
	drivers := 2
	if v := os.Getenv("R6_DRIVERS"); v != "" {
		drivers, _ = strconv.Atoi(v)
	}
	for d := 0; d < drivers; d++ {
		wg.Add(1)
		go func(d int) {
			defer wg.Done()
			rng := rand.New(rand.NewSource(seed*31 + int64(d)))
			for i := 0; i < ops; i++ {
				time.Sleep(time.Duration(rng.Intn(3000)) * time.Microsecond)
				cid := fmt.Sprintf("c%d-%d", d, i)
				var in runtime.TurnInput
				switch k := rng.Intn(10); {
				case k < 4:
					in = runtime.TurnInput{ClientMsgID: cid, Text: "p-" + cid}
				case k < 7:
					in = runtime.TurnInput{ClientMsgID: cid, Text: "s-" + cid, When: runtime.WhenSteer}
					if withTemplates && rng.Intn(2) == 0 {
						in.Text = "/tpl s-" + cid
					}
				case k < 9:
					in = runtime.TurnInput{ClientMsgID: cid, Text: "t-" + cid, When: runtime.WhenSteer}
				default:
					if os.Getenv("R6_NOINT") == "" {
						_, _ = r.Interrupt(ctx)
					}
					continue
				}
				out, err := r.Send(ctx, in)
				if err == nil && out.Disposition == runtime.DispositionNotThisTurn {
					in.When = runtime.WhenNowIfIdle
					out, err = r.Send(ctx, in)
				}
				s := &simSend{text: in.Text, when: in.EffectiveWhen(), err: err}
				if out != nil {
					s.disp = out.Disposition
				}
				sendMu.Lock()
				res.sends[cid] = s
				sendMu.Unlock()
			}
		}(d)
	}
	wg.Wait()
	// Drain: wait for Pi to go idle; leftover queue items (abort keeps Pi's queues)
	// are flushed by one more prompt, as the next user message would.
	deadline := time.Now().Add(10 * time.Second)
	flushed := 0
	for time.Now().Before(deadline) {
		p.mu.Lock()
		idle := p.idle()
		left := len(p.agentSteer) + len(p.agentFollow)
		p.mu.Unlock()
		if idle && left > 0 && flushed < 3 {
			flushed++
			cid := fmt.Sprintf("flush-%d", flushed)
			out, err := r.Send(ctx, runtime.TurnInput{ClientMsgID: cid, Text: "p-" + cid})
			s := &simSend{text: "p-" + cid, when: runtime.WhenNowIfIdle, err: err}
			if out != nil {
				s.disp = out.Disposition
			}
			res.sends[cid] = s
			continue
		}
		if idle && left == 0 {
			if ok, _ := r.CanIdleRelease(); ok {
				break
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(30 * time.Millisecond)
	evMu.Lock()
	res.events = append([]runtime.Event(nil), res.events...)
	evMu.Unlock()
	return p, r, res
}

// simCheck verifies the invariants and returns the problems found.
func simCheck(p *fakePi, r runtime.Runner, res *simResult) []string {
	var probs []string
	byText := map[string]string{}
	for cid, s := range res.sends {
		byText[s.text] = cid
		byText["EXPANDED "+strings.TrimPrefix(s.text, "/tpl ")] = cid
	}
	open := ""
	started := map[string]bool{}
	ended := map[string]bool{}
	turnClient := map[string]string{}
	claimed := map[string]string{} // cid -> turn
	turnOfText := map[string]string{}
	var order []string
	cancelled := map[string]bool{}
	discarded := map[string]bool{}
	interjected := map[string]bool{}
	for _, ev := range res.events {
		switch e := ev.(type) {
		case runtime.TurnStartedEvent:
			if open != "" {
				probs = append(probs, fmt.Sprintf("TurnStarted %s while %s is open", e.TurnID, open))
			}
			if started[e.TurnID] {
				probs = append(probs, fmt.Sprintf("turn %s started twice", e.TurnID))
			}
			open = e.TurnID
			started[e.TurnID] = true
			order = append(order, e.TurnID)
			turnClient[e.TurnID] = e.ClientMsgID
			if e.ClientMsgID != "" {
				if prev, dup := claimed[e.ClientMsgID]; dup {
					probs = append(probs, fmt.Sprintf("client %s claimed by turns %s and %s", e.ClientMsgID, prev, e.TurnID))
				}
				claimed[e.ClientMsgID] = e.TurnID
				if s := res.sends[e.ClientMsgID]; s == nil {
					probs = append(probs, fmt.Sprintf("turn %s carries unknown client %s", e.TurnID, e.ClientMsgID))
				}
			}
		case runtime.TurnEndedEvent:
			if e.TurnID != open {
				probs = append(probs, fmt.Sprintf("TurnEnded %s but open is %q", e.TurnID, open))
			}
			if ended[e.TurnID] {
				probs = append(probs, fmt.Sprintf("turn %s ended twice", e.TurnID))
			}
			ended[e.TurnID] = true
			open = ""
		case runtime.MessageEvent:
			if e.Role != runtime.RoleUser {
				continue
			}
			want := byText[e.Text]
			if !e.Interjection {
				turnOfText[e.Text] = e.TurnID
				if tc := turnClient[e.TurnID]; tc != want {
					probs = append(probs, fmt.Sprintf("turn %s prompt %q belongs to %s but the turn carries client %q", e.TurnID, e.Text, want, tc))
				}
			} else {
				interjected[want] = true
				if e.ClientMsgID != "" && e.ClientMsgID != want {
					probs = append(probs, fmt.Sprintf("interjection %q tagged %s, sent as %s", e.Text, e.ClientMsgID, want))
				}
			}
		case runtime.QueueEvent:
			if e.State == runtime.QueueCancelled && e.ClientMsgID != "" {
				cancelled[e.ClientMsgID] = true
			}
			if e.State == runtime.QueueDiscarded && e.ClientMsgID != "" {
				// Handed back to RuntimeEnv, which sends it again (review 7).
				discarded[e.ClientMsgID] = true
			}
		}
	}
	if open != "" {
		probs = append(probs, fmt.Sprintf("turn %s never ended", open))
	}
	for cid, s := range res.sends {
		if s.err != nil || s.disp == runtime.DispositionHandled {
			continue
		}
		switch s.disp {
		case runtime.DispositionStarted, runtime.DispositionSteered:
			if claimed[cid] == "" && !cancelled[cid] && !interjected[cid] && !discarded[cid] {
				probs = append(probs, fmt.Sprintf("send %s (%s, %s) never became a turn", cid, s.when, s.disp))
			}
			if discarded[cid] && (claimed[cid] != "" || interjected[cid]) {
				probs = append(probs, fmt.Sprintf("send %s was handed back (QueueDiscarded) and also reached Pi's conversation", cid))
			}
		}
	}
	probs = append(probs, simAnchorCheck(p, res)...)
	if ok, why := r.CanIdleRelease(); !ok {
		var st adapterState
		_ = json.Unmarshal(r.State().AdapterState, &st)
		probs = append(probs, fmt.Sprintf("idle but CanIdleRelease=false (%s) pending=%+v queue=%+v awaiting=%v", why, st.Pending, st.Queue, st.AwaitingTurn))
	}
	return probs
}

// simAnchorCheck: every turn that reported a user message ends with the id of the
// entry the model wrote for its first one (texts are unique per round).
func simAnchorCheck(p *fakePi, res *simResult) []string {
	p.mu.Lock()
	entryOf := map[string]string{}
	for _, e := range p.entries {
		if e.role == "user" {
			entryOf[e.text] = e.id
		}
	}
	p.mu.Unlock()
	var probs []string
	first := map[string]string{}
	for _, ev := range res.events {
		switch e := ev.(type) {
		case runtime.MessageEvent:
			if e.Role == runtime.RoleUser && first[e.TurnID] == "" {
				first[e.TurnID] = e.Text
			}
		case runtime.TurnEndedEvent:
			text, ok := first[e.TurnID]
			if !ok {
				continue
			}
			if want := entryOf[text]; e.NativeAnchor != want {
				probs = append(probs, fmt.Sprintf("turn %s (first user %q) anchored at %q, the model wrote %q", e.TurnID, text, e.NativeAnchor, want))
			}
		}
	}
	return probs
}

// simAnchors maps each ended turn to its late anchor.
func simAnchors(res *simResult) map[string]string {
	out := map[string]string{}
	for _, ev := range res.events {
		if e, ok := ev.(runtime.TurnEndedEvent); ok && e.NativeAnchor != "" {
			out[e.TurnID] = e.NativeAnchor
		}
	}
	return out
}

// simForkCheck: Fork(each ended turn, by its anchor) must hold everything up to
// the next hub turn: the next user message that opened one (a prompt's or a
// taken follow-up's). A steer Pi injected after the final answer stays in its
// turn (review 7).
func simForkCheck(t *testing.T, p *fakePi, r runtime.Runner, res *simResult) []string {
	var probs []string
	p.mu.Lock()
	entries := append([]simEntry(nil), p.entries...)
	p.mu.Unlock()
	turnOfOpener := map[string]int{} // turn id -> entry index of its anchor
	anchors := simAnchors(res)
	for tid, anchor := range anchors {
		for i, en := range entries {
			if en.id == anchor {
				turnOfOpener[tid] = i
			}
		}
	}
	dir := filepath.Dir(p.file)
	for tid, idx := range turnOfOpener {
		next := len(entries)
		for j := idx + 1; j < len(entries); j++ {
			if entries[j].opener {
				next = j
				break
			}
		}
		var want []string
		for _, en := range entries[:next] {
			want = append(want, en.id)
		}
		before, _ := os.ReadDir(dir)
		if _, err := r.Fork(context.Background(), runtime.TurnRef{Anchor: anchors[tid]}); err != nil {
			probs = append(probs, fmt.Sprintf("Fork(%s): %v", tid, err))
			continue
		}
		after, _ := os.ReadDir(dir)
		var newFile string
		for _, a := range after {
			if !slices.ContainsFunc(before, func(b os.DirEntry) bool { return b.Name() == a.Name() }) {
				newFile = filepath.Join(dir, a.Name())
			}
		}
		got, err := readSessionEntries(newFile)
		if err != nil {
			probs = append(probs, fmt.Sprintf("read fork of %s: %v", tid, err))
			continue
		}
		os.Remove(newFile)
		if ids := entryIDs(got); !slices.Equal(ids, want) {
			probs = append(probs, fmt.Sprintf("Fork(%s, opener %s) copied %d entries, want %d (cut at %v)", tid, entries[idx].id, len(ids), len(want), next))
		}
	}
	return probs
}

func simRounds() int {
	if s := os.Getenv("R6_ROUNDS"); s != "" {
		n, _ := strconv.Atoi(s)
		return n
	}
	return 60
}

func TestR6RandomInterleavings(t *testing.T) {
	failed := 0
	for seed := int64(1); seed <= int64(simRounds()); seed++ {
		p, r, res := simRound(t, seed, 8, false)
		probs := simCheck(p, r, res)
		probs = append(probs, simForkCheck(t, p, r, res)...)
		if len(probs) > 0 {
			failed++
			if failed <= 5 {
				t.Errorf("seed %d: %d problems:\n  %s", seed, len(probs), strings.Join(probs, "\n  "))
			}
		}
		_ = r.Close(context.Background(), true)
	}
	if failed > 0 {
		t.Errorf("%d/%d rounds broke an invariant", failed, simRounds())
	}
}

func TestR6RandomInterleavingsWithTemplates(t *testing.T) {
	failed := 0
	for seed := int64(1); seed <= int64(simRounds()); seed++ {
		p, r, res := simRound(t, seed, 8, true)
		probs := simCheck(p, r, res)
		if len(probs) > 0 {
			failed++
			if failed <= 3 {
				t.Errorf("seed %d: %d problems:\n  %s", seed, len(probs), strings.Join(probs, "\n  "))
			}
		}
		_ = r.Close(context.Background(), true)
	}
	if failed > 0 {
		t.Errorf("%d/%d rounds broke an invariant", failed, simRounds())
	}
}

var _ = errors.Is

func TestR6Trace(t *testing.T) {
	if os.Getenv("R6_TRACE") == "" {
		t.Skip("set R6_TRACE")
	}
	want := os.Getenv("R6_TRACE")
	var p *fakePi
	var r runtime.Runner
	var res *simResult
	var probs []string
	for seed := int64(1); seed < 400; seed++ {
		p, r, res = simRound(t, seed, 8, os.Getenv("R6_TPL") != "")
		probs = simCheck(p, r, res)
		probs = append(probs, simForkCheck(t, p, r, res)...)
		if len(probs) > 0 && strings.Contains(strings.Join(probs, "\n"), want) {
			t.Logf("seed %d", seed)
			break
		}
		_ = r.Close(context.Background(), true)
		probs = nil
	}
	for cid, s := range res.sends {
		t.Logf("send %s %s %q -> %s %v", cid, s.when, s.text, s.disp, s.err)
	}
	p.mu.Lock()
	for _, l := range p.log {
		if strings.Contains(l, "message_update") || strings.Contains(l, "tool_execution") || strings.Contains(l, `"turn_start"`) || strings.Contains(l, "toolResult") {
			continue
		}
		if len(l) > 160 {
			l = l[:160]
		}
		t.Log(l)
	}
	for _, e := range p.entries {
		t.Logf("entry %s %s %q opener=%v", e.id, e.role, e.text, e.opener)
	}
	p.mu.Unlock()
	for _, ev := range res.events {
		switch e := ev.(type) {
		case runtime.TurnStartedEvent:
			t.Logf("EV TurnStarted %s client=%s prompt=%q trig=%s", e.TurnID, e.ClientMsgID, e.Prompt, e.Trigger)
		case runtime.TurnEndedEvent:
			t.Logf("EV TurnEnded %s %s anchor=%s", e.TurnID, e.Status, e.NativeAnchor)
		case runtime.MessageEvent:
			if e.Role == runtime.RoleUser {
				t.Logf("EV User %s %q client=%s inj=%v", e.TurnID, e.Text, e.ClientMsgID, e.Interjection)
			}
		case runtime.QueueEvent:
			t.Logf("EV Queue %s %s client=%s %q", e.MessageID, e.State, e.ClientMsgID, e.Text)
		}
	}
	for _, pr := range probs {
		t.Errorf("%s", pr)
	}
}
