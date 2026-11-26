package pi

// An extended model of Pi 1.6.0's RPC session for random interleaving tests. It
// starts from the round-6 reviewer's model (review6_sim_test.go, agent-session.js
// prompt/_startRun/_emitAgentSettled and agent-loop.js runLoop) and adds what that
// one leaves out:
//
//   - runs an extension starts with sendMessage(triggerTurn): no command answer, a
//     custom message instead of a user prompt; while Pi settles they are deferred
//     in order with deferred prompts, while a run streams they are steered in;
//   - automatic retries (an error, agent_end with willRetry, auto_retry_start, a
//     context_edit entry, then agent_start again inside the same run);
//   - automatic compaction before a run starts and after it ends, during which Pi
//     refuses every prompt;
//   - Rewind (Pi's fork moves the session to a new file) followed by more turns;
//   - daemon restarts: Detach and Attach from the last checkpoint the consumer saw,
//     at random points, with commands still unanswered;
//   - get_entries, so every turn's late anchor is checked against the entry id the
//     model wrote (contract v4), and Fork/Rewind go by those anchors.
//
// Bonfire sends only prompts and steers: the after-turn queue is RuntimeEnv's.
//
// Knobs: SIM_ROUNDS (default 40), SIM_DRIVERS (default 2), SIM_NOINT, SIM_TPL.
// SIM_KEPT (fix 13): one in SIM_KEPT_RATE (default 8) prompts and clears fails
// the way a holder can fail a write that may have reached Pi: delivered with a
// ctx error, not delivered with a ctx error, or delivered with
// ErrAnswerBehindOutput; kept commands then wait SIM_KEPT_WAIT_MS (default 30).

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
	"sync/atomic"
	"testing"
	"time"

	holderclient "github.com/YukiagoTpf/bonfire/internal/holder/client"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

const (
	simErrorEnd       = `{"type":"message_end","message":{"role":"assistant","content":[],"stopReason":"error","errorMessage":"Connection error.","timestamp":1795518445718}}`
	simAgentEndRetry  = `{"type":"agent_end","messages":[],"willRetry":true}`
	simRetryStart     = `{"type":"auto_retry_start","attempt":1,"maxAttempts":3,"delayMs":1,"errorMessage":"Connection error."}`
	simRetryOK        = `{"type":"auto_retry_end","success":true,"attempt":1}`
	simRetryCancelled = `{"type":"auto_retry_end","success":false,"attempt":1,"finalError":"Retry cancelled"}`
	simCompactStart   = `{"type":"compaction_start","reason":"threshold"}`
	simCompactEnd     = `{"type":"compaction_end","reason":"threshold","result":{"tokensBefore":100,"estimatedTokensAfter":10},"aborted":false,"willRetry":false}`
)

type simMsg struct {
	custom bool
	text   string
}

type simModel struct {
	t      *testing.T
	tr     *runtimetest.ReplayTransport
	dir    string
	expand bool

	mu         sync.Mutex
	rng        *rand.Rand
	file       string
	sessionID  string
	streaming  bool
	settling   bool
	compacting bool
	abortReq   bool
	retryArmed bool
	deferred   []func()
	agentSteer []simMsg
	agentFollow,
	dispSteer,
	dispFollow []string
	idleWaiters []string
	running     int
	entries     []simEntry
	lines       map[string]string
	seq         int
	forkSeq     int
	conts       []string            // first entry of each extension run, in run order
	userIDs     map[string][]string // text of every user message written -> its entry ids
	stats       map[string]int
	maxDelayUS  int
	seq2        int

	// review 12: the user's clears (written by Interrupt) and the steers they
	// dropped that were written before that Interrupt began.
	isUserClear func(id string) (int, bool)
	steerWrite  func(text string) (int, bool)
	userDropped map[string]bool

	// hung (SIM_R12_HANG): Pi hangs inside a user clear's handler. rpc-mode
	// handles clear_queue synchronously, so a hang there blocks Pi's event loop:
	// nothing more is written, no later command is read or answered, and runs
	// stop where they are, until the process is killed.
	hung bool
}

// out writes one line of Pi's stdout. Callers hold m.mu.
func (m *simModel) out(line string) {
	if m.hung {
		return
	}
	m.tr.PushStdoutLine(line)
}

func (m *simModel) await() {
	d := time.Duration(m.rng.Intn(m.maxDelayUS+1)) * time.Microsecond
	m.mu.Unlock()
	time.Sleep(d)
	m.mu.Lock()
	if m.hung {
		// The event loop is blocked: this run goes no further.
		m.mu.Unlock()
		select {}
	}
}

func (m *simModel) appendEntry(role, text string, opener bool) string {
	m.seq++
	id := fmt.Sprintf("e%04d", m.seq)
	parent := "null"
	if n := len(m.entries); n > 0 {
		parent = strconv.Quote(m.entries[n-1].id)
	}
	const ts = `"timestamp":"2026-11-25T00:00:00.000Z"`
	var line string
	switch role {
	case "user":
		line = fmt.Sprintf(`{"type":"message","id":%q,"parentId":%s,%s,"message":{"role":"user","content":[{"type":"text","text":%q}]}}`, id, parent, ts, text)
	case "assistant":
		line = fmt.Sprintf(`{"type":"message","id":%q,"parentId":%s,%s,"message":{"role":"assistant","content":[{"type":"text","text":"ok"}],"stopReason":%q}}`, id, parent, ts, text)
	case "toolResult":
		line = fmt.Sprintf(`{"type":"message","id":%q,"parentId":%s,%s,"message":{"role":"toolResult","toolCallId":"call_a1","toolName":"write","content":[{"type":"text","text":"done"}],"isError":false}}`, id, parent, ts)
	case "custom":
		line = fmt.Sprintf(`{"type":"custom_message","customType":"ping","content":%q,"display":true,"details":{"parentId":"not-the-entry"},"id":%q,"parentId":%s,%s}`, text, id, parent, ts)
	case "compaction":
		line = fmt.Sprintf(`{"type":"compaction","id":%q,"parentId":%s,%s,"summary":"s","firstKeptEntryId":%s,"tokensBefore":100}`, id, parent, ts, parent)
	default:
		line = fmt.Sprintf(`{"type":%q,"id":%q,"parentId":%s,%s}`, role, id, parent, ts)
	}
	f, err := os.OpenFile(m.file, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		m.t.Errorf("model append: %v", err)
		return id
	}
	_, _ = f.WriteString(line + "\n")
	_ = f.Close()
	m.entries = append(m.entries, simEntry{id: id, role: role, text: text, opener: opener})
	m.lines[id] = line
	if role == "user" {
		m.userIDs[text] = append(m.userIDs[text], id)
	}
	return id
}

func (m *simModel) queueUpdate() {
	b, _ := json.Marshal(map[string]any{"type": "queue_update", "steering": append([]string{}, m.dispSteer...), "followUp": append([]string{}, m.dispFollow...)})
	m.out(string(b))
}

func (m *simModel) emitUser(text string, opener bool) {
	if i := slices.Index(m.dispSteer, text); i >= 0 {
		m.dispSteer = slices.Delete(m.dispSteer, i, i+1)
		m.queueUpdate()
	} else if i := slices.Index(m.dispFollow, text); i >= 0 {
		m.dispFollow = slices.Delete(m.dispFollow, i, i+1)
		m.queueUpdate()
	}
	m.out(userStart(text))
	m.out(userEnd(text))
	m.appendEntry("user", text, opener)
}

func (m *simModel) emitCustom(text string) string {
	msg := fmt.Sprintf(`{"role":"custom","customType":"ping","content":%q,"display":true,"timestamp":1795518445800}`, text)
	m.out(`{"type":"message_start","message":` + msg + `}`)
	m.out(`{"type":"message_end","message":` + msg + `}`)
	return m.appendEntry("custom", text, false)
}

func (m *simModel) compact() {
	m.compacting = true
	m.stats["compaction"]++
	m.out(simCompactStart)
	m.await()
	m.appendEntry("compaction", "", false)
	m.out(simCompactEnd)
	m.compacting = false
}

// promptSync is prompt() up to its first await; mu is held.
func (m *simModel) promptSync(id, text, behavior string, inline bool) {
	if m.settling {
		m.stats["deferred prompt"]++
		m.deferred = append(m.deferred, func() { m.promptSync(id, text, behavior, true) })
		return
	}
	if strings.HasPrefix(text, "/ext") {
		go func() {
			m.mu.Lock()
			m.await()
			m.out(resp(cmdPrompt, id, `{"disposition":"handled"}`))
			m.mu.Unlock()
		}()
		return
	}
	if m.compacting {
		m.stats["refused while compacting"]++
		m.out(failResp(cmdPrompt, id, "Cannot submit a prompt while compaction is in progress. Wait for compaction to finish and retry."))
		return
	}
	if m.expand && strings.HasPrefix(text, "/tpl ") {
		text = "EXPANDED " + strings.TrimPrefix(text, "/tpl ")
	}
	if m.streaming {
		switch behavior {
		case "steer":
			m.dispSteer = append(m.dispSteer, text)
			m.queueUpdate()
			m.agentSteer = append(m.agentSteer, simMsg{text: text})
		case "followUp":
			m.dispFollow = append(m.dispFollow, text)
			m.queueUpdate()
			m.agentFollow = append(m.agentFollow, text)
		default:
			m.out(failResp(cmdPrompt, id, "Agent is already processing."))
			return
		}
		m.out(resp(cmdPrompt, id, `{"disposition":"queued"}`))
		return
	}
	m.startRun(id, text, false, inline)
}

// extTrigger is an extension's sendMessage(triggerTurn); mu is held.
func (m *simModel) extTrigger(text string, inline bool) {
	switch {
	case m.settling:
		m.stats["deferred extension run"]++
		m.deferred = append(m.deferred, func() { m.extTrigger(text, true) })
	case m.streaming:
		m.stats["steered custom message"]++
		m.agentSteer = append(m.agentSteer, simMsg{custom: true, text: text})
	default:
		m.startRun("", text, true, inline)
	}
}

// extFollowUp is an extension's sendUserMessage(deliverAs followUp): queued as a
// follow-up while a run streams, deferred while Pi settles, a run of its own (a
// user message, no command answer) while idle; mu is held. (review 7)
func (m *simModel) extFollowUp(text string, inline bool) {
	switch {
	case m.settling:
		m.deferred = append(m.deferred, func() { m.extFollowUp(text, true) })
	case m.compacting:
	case m.streaming:
		m.stats["extension follow-up"]++
		m.dispFollow = append(m.dispFollow, text)
		m.queueUpdate()
		m.agentFollow = append(m.agentFollow, text)
	default:
		m.stats["extension user run"]++
		m.startRun("", text, false, inline)
	}
}

func (m *simModel) startRun(id, text string, custom, inline bool) {
	m.streaming = true
	m.abortReq = false
	m.running++
	if inline {
		m.run(id, text, custom)
		return
	}
	go func() {
		m.mu.Lock()
		m.run(id, text, custom)
		m.mu.Unlock()
	}()
}

func (m *simModel) takeSteer() []simMsg {
	if len(m.agentSteer) == 0 {
		return nil
	}
	msg := m.agentSteer[0]
	m.agentSteer = m.agentSteer[1:]
	return []simMsg{msg}
}

// run is _startRun + runLoop + _handlePostAgentRun + _emitAgentSettled; mu is held.
func (m *simModel) run(id, text string, custom bool) {
	m.await() // _prepareRun
	if m.rng.Intn(10) == 0 {
		m.compact()
	}
	if id != "" {
		m.out(resp(cmdPrompt, id, `{"disposition":"started"}`))
	}
	m.out(frameAgentStart)
	m.out(frameTurnStart)
	if custom {
		m.stats["extension run"]++
		m.conts = append(m.conts, m.emitCustom(text))
	} else {
		m.emitUser(text, true)
	}
	pending := m.takeSteer()
	pendingFollow := false
	aborted, agentEnded := false, false
	hops, retries := 0, 0
	first := true
outer:
	for {
		more := true
		for more || len(pending) > 0 {
			if !first {
				m.out(frameTurnStart)
			}
			first = false
			for _, msg := range pending {
				if msg.custom {
					m.emitCustom(msg.text)
				} else {
					m.emitUser(msg.text, pendingFollow)
				}
			}
			pending = nil
			pendingFollow = false
			m.await() // LLM
			if m.abortReq {
				m.out(assistantStart())
				m.out(assistantEnd("", "aborted"))
				m.appendEntry("assistant", "aborted", false)
				m.out(turnEnd("aborted"))
				aborted = true
				break outer
			}
			if retries == 0 && m.rng.Intn(8) == 0 {
				retries++
				m.stats["retry"]++
				m.out(assistantStart())
				m.out(simErrorEnd)
				m.appendEntry("assistant", "error", false)
				m.out(turnEnd("error"))
				m.out(simAgentEndRetry)
				m.out(simRetryStart)
				m.appendEntry("context_edit", "", false)
				m.out(`{"type":"entry_appended","entry":{"type":"context_edit"}}`)
				m.await() // backoff
				if m.abortReq {
					m.stats["retry cancelled"]++
					m.out(simRetryCancelled)
					aborted, agentEnded = true, true
					break outer
				}
				m.retryArmed = true
				m.out(frameAgentStart)
				m.out(frameTurnStart)
				pending = m.takeSteer()
				first, more = true, true
				continue
			}
			tool := hops < 3 && m.rng.Intn(2) == 0
			stop := "stop"
			if tool {
				stop = "toolUse"
				hops++
			}
			m.out(assistantStart())
			m.out(assistantEnd("ok", stop))
			m.appendEntry("assistant", stop, false)
			if m.retryArmed {
				m.out(simRetryOK)
				m.retryArmed = false
			}
			if tool {
				m.out(toolStartFrame)
				m.await()
				m.out(toolEndFrame)
				m.out(r5ToolResultMsg("start"))
				m.out(r5ToolResultMsg("end"))
				m.appendEntry("toolResult", "", false)
			}
			m.out(turnEnd(stop))
			more = tool
			pending = m.takeSteer()
		}
		if len(m.agentFollow) > 0 {
			pending = []simMsg{{text: m.agentFollow[0]}}
			m.agentFollow = m.agentFollow[1:]
			pendingFollow = true
			m.stats["follow-up taken"]++
			continue
		}
		break
	}
	if !agentEnded {
		m.out(frameAgentEnd)
	}
	m.retryArmed = false
	if !aborted && m.rng.Intn(10) == 0 {
		m.compact()
	}
	m.streaming = false
	m.settling = true
	m.await() // extension agent_settled handlers
	if m.abortReq {
		m.out(frameSettledAbort)
	} else {
		m.out(frameSettled)
	}
	m.abortReq = false
	m.settling = false
	deferred := m.deferred
	m.deferred = nil
	for _, d := range deferred {
		d()
	}
	m.running--
	if m.idle() {
		for _, w := range m.idleWaiters {
			m.out(resp(cmdAbort, w, ""))
		}
		m.idleWaiters = nil
	}
}

// idle reports that Pi has nothing more to do; a hung Pi does nothing more
// either.
func (m *simModel) idle() bool { return m.hung || !m.streaming && !m.settling && m.running == 0 }

func (m *simModel) handle(cmd map[string]any) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.hung {
		m.stats["r12 command unread while hung"]++
		return
	}
	id, _ := cmd["id"].(string)
	switch cmd["type"] {
	case cmdGetState:
		st := strings.ReplaceAll(stateJSONWithFile(m.file), sessionID, m.sessionID)
		if m.streaming {
			st = strings.Replace(st, `"isStreaming":false`, `"isStreaming":true`, 1)
		}
		m.out(resp(cmdGetState, id, st))
	case cmdPrompt:
		text, _ := cmd["message"].(string)
		behavior, _ := cmd["streamingBehavior"].(string)
		m.promptSync(id, text, behavior, false)
	case cmdClearQueue:
		if os.Getenv("SIM_R9") != "" && !m.streaming && !m.settling && len(m.agentSteer) > 0 && m.rng.Intn(2) == 0 {
			// review 9: an extension starts a run before Pi reads the clear; the run
			// may take some of the leftover steers first.
			m.seq2++
			m.stats["r9 run before clear"]++
			before := len(m.agentSteer)
			m.extTrigger(fmt.Sprintf("x-r9-%d", m.seq2), false)
			for i := 0; i < 1+m.rng.Intn(6) && len(m.agentSteer) == before && m.streaming; i++ {
				m.await()
			}
			if len(m.agentSteer) < before {
				m.stats["r9 run took a leftover"]++
			}
		}
		if os.Getenv("SIM_R8") != "" && m.streaming && !m.compacting {
			// review 8: an extension queued a follow-up in the running run before Pi
			// read the clear.
			m.seq2++
			m.extFollowUp(fmt.Sprintf("f-r8-%d", m.seq2), true)
		}
		if m.isUserClear != nil {
			if start, ok := m.isUserClear(id); ok {
				for _, text := range m.dispSteer {
					if w, ok := m.steerWrite(text); ok && w < start {
						m.userDropped[text] = true
						r12Drops.Add(1)
					}
				}
			}
		}
		b, _ := json.Marshal(map[string]any{"steering": append([]string{}, m.dispSteer...), "followUp": append([]string{}, m.dispFollow...)})
		m.dispSteer, m.dispFollow, m.agentSteer, m.agentFollow = nil, nil, nil, nil
		m.queueUpdate()
		if os.Getenv("SIM_R12_HANG") != "" && m.isUserClear != nil && m.rng.Intn(2) == 0 {
			if _, user := m.isUserClear(id); user {
				// review 12: Pi read the user's clear and hangs before answering it;
				// the process is killed later.
				m.stats["r12 user clear unanswered"]++
				m.hung = true
				return
			}
		}
		m.out(resp(cmdClearQueue, id, string(b)))
	case cmdAbort:
		if m.streaming {
			m.abortReq = true
		}
		if m.idle() {
			m.out(resp(cmdAbort, id, ""))
			return
		}
		m.idleWaiters = append(m.idleWaiters, id)
	case cmdFork:
		m.fork(id, cmd["entryId"])
	case cmdGetEntries:
		// rpc-mode.js get_entries: the session's entries after since, in file order,
		// and the leaf.
		since, _ := cmd["since"].(string)
		from := 0
		if since != "" {
			from = slices.IndexFunc(m.entries, func(e simEntry) bool { return e.id == since }) + 1
			if from == 0 {
				m.out(failResp(cmdGetEntries, id, "Entry not found: "+since))
				return
			}
		}
		raws := []string{}
		for _, e := range m.entries[from:] {
			raws = append(raws, m.lines[e.id])
		}
		leaf := "null"
		if n := len(m.entries); n > 0 {
			leaf = strconv.Quote(m.entries[n-1].id)
		}
		m.stats["get_entries"]++
		m.out(resp(cmdGetEntries, id, `{"entries":[`+strings.Join(raws, ",")+`],"leafId":`+leaf+`}`))
	default:
		m.out(resp(fmt.Sprint(cmd["type"]), id, ""))
	}
}

// fork is Pi's fork(entryId) for Rewind: the branch before the user message moves
// to a new session file, and the session continues there.
func (m *simModel) fork(id string, entry any) {
	idx := slices.IndexFunc(m.entries, func(e simEntry) bool { return e.id == entry })
	if idx < 0 || m.entries[idx].role != "user" || m.streaming || m.settling {
		m.out(failResp(cmdFork, id, "cannot fork there"))
		return
	}
	m.forkSeq++
	newID := fmt.Sprintf("01a20d48-0000-7000-8000-%012d", 900+m.forkSeq)
	newFile := filepath.Join(m.dir, fmt.Sprintf("2026-11-25T00-00-%02d-000Z_%s.jsonl", m.forkSeq, newID))
	var b strings.Builder
	fmt.Fprintf(&b, `{"type":"session","version":3,"id":%q,"timestamp":"2026-11-25T00:00:00.000Z","cwd":%q}`+"\n", newID, testCwd)
	kept := append([]simEntry(nil), m.entries[:idx]...)
	for _, e := range kept {
		b.WriteString(m.lines[e.id])
		b.WriteString("\n")
	}
	if err := os.WriteFile(newFile, []byte(b.String()), 0o644); err != nil {
		m.t.Errorf("model fork: %v", err)
	}
	m.file, m.sessionID, m.entries = newFile, newID, kept
	m.out(resp(cmdFork, id, `{"text":"x","cancelled":false}`))
}

// simRun is one random round against the extended model.
type simRun struct {
	t     *testing.T
	m     *simModel
	host  *runtimetest.FakeHost
	ad    *Adapter
	seed  int64
	evMu  sync.Mutex
	evs   []runtime.Event
	start int // index in evs where the current runner's events begin

	curMu sync.Mutex
	r     runtime.Runner
	tr    *runtimetest.ReplayTransport
	done  chan struct{}

	sendMu sync.Mutex
	sends  map[string]*simSend
	lost   map[string]bool // sends that failed while the runner was being replaced
	swaps  int
	rewind bool

	// cancels are the user's Interrupts (review 11): the steers accepted and
	// unsettled when each was called, and the runner's event seq once it returned.
	cancels []simCancel

	// review 12
	writeCount func() int
	live       atomic.Value // *Runner, read without curMu by the model
	intrStart  int
	intrSeq    uint64
}

type simCancel struct {
	cids []string
	seq  uint64
}

// unsettledSteers lists the accepted steers with no outcome yet.
func (s *simRun) unsettledSteers() []string {
	s.sendMu.Lock()
	defer s.sendMu.Unlock()
	s.evMu.Lock()
	defer s.evMu.Unlock()
	settled := map[string]bool{}
	for _, ev := range s.evs {
		if q, ok := ev.(runtime.QueueEvent); ok && q.State != runtime.QueueQueued {
			settled[q.ClientMsgID] = true
		}
	}
	var out []string
	for cid, sd := range s.sends {
		if sd.err == nil && sd.when == runtime.WhenSteer && sd.disp == runtime.DispositionSteered && !settled[cid] {
			out = append(out, cid)
		}
	}
	return out
}

// interrupt is the user's Interrupt, recorded for cancelCheck.
func (s *simRun) interrupt() {
	eligible := s.unsettledSteers()
	swaps := s.swapsNow()
	r := s.cur()
	if s.writeCount != nil {
		s.sendMu.Lock()
		if s.intrStart == 0 {
			s.intrStart = s.writeCount() + 1
			var st0 adapterState
			_ = json.Unmarshal(r.State().AdapterState, &st0)
			s.intrSeq = st0.EventSeq
		}
		s.sendMu.Unlock()
	}
	if _, err := r.Interrupt(context.Background()); err != nil || swaps != s.swapsNow() {
		return
	}
	var st adapterState
	_ = json.Unmarshal(r.State().AdapterState, &st)
	s.sendMu.Lock()
	s.cancels = append(s.cancels, simCancel{cids: eligible, seq: st.EventSeq})
	s.sendMu.Unlock()
}

// cancelCheck: a steer queued when the user interrupted is cancelled with the
// turn (or Pi had already taken it); it is never handed back afterwards.
func (s *simRun) cancelCheck(evs []runtime.Event) []string {
	s.sendMu.Lock()
	cancels := append([]simCancel(nil), s.cancels...)
	s.sendMu.Unlock()
	var probs []string
	for _, c := range cancels {
		for _, ev := range evs {
			q, ok := ev.(runtime.QueueEvent)
			if ok && q.State == runtime.QueueDiscarded && q.Seq > c.seq && slices.Contains(c.cids, q.ClientMsgID) {
				probs = append(probs, fmt.Sprintf("steer %s was queued when the user interrupted, then handed back", q.ClientMsgID))
			}
		}
	}
	return append(probs, s.userDropCheck(evs)...)
}

// userDropCheck (review 12): a steer written before the first Interrupt began
// and dropped by that user's clear in Pi is not handed back after it.
var r12Drops atomic.Int64

func (s *simRun) userDropCheck(evs []runtime.Event) []string {
	s.m.mu.Lock()
	dropped := map[string]bool{}
	for k := range s.m.userDropped {
		dropped[k] = true
	}
	s.m.mu.Unlock()
	s.sendMu.Lock()
	since := s.intrSeq
	texts := map[string][]string{}
	for cid, sd := range s.sends {
		text := sd.text
		if strings.HasPrefix(text, "/tpl ") {
			text = "EXPANDED " + strings.TrimPrefix(text, "/tpl ")
		}
		texts[text] = append(texts[text], cid)
	}
	s.sendMu.Unlock()
	var probs []string
	for _, ev := range evs {
		q, ok := ev.(runtime.QueueEvent)
		if !ok || q.State != runtime.QueueDiscarded || q.Seq <= since {
			continue
		}
		for text := range dropped {
			if cids := texts[text]; len(cids) == 1 && cids[0] == q.ClientMsgID {
				probs = append(probs, fmt.Sprintf("R12 steer %s was dropped by the user's clear in Pi, then handed back", q.ClientMsgID))
			}
		}
	}
	return probs
}

// simKeptWait shortens how long kept commands wait (SIM_KEPT).
func simKeptWait(r runtime.Runner) {
	if os.Getenv("SIM_KEPT") != "" {
		setKeptWait(r, time.Duration(simEnvInt("SIM_KEPT_WAIT_MS", 30))*time.Millisecond)
	}
}

func (s *simRun) cur() runtime.Runner {
	s.curMu.Lock()
	defer s.curMu.Unlock()
	return s.r
}

func (s *simRun) collect(r runtime.Runner) chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		for ev := range r.Events() {
			s.evMu.Lock()
			s.evs = append(s.evs, ev)
			s.evMu.Unlock()
		}
	}()
	return done
}

// restart models a daemon restart: detach, keep only what the last checkpoint the
// consumer saw covers, and attach from it.
func (s *simRun) restart() {
	s.curMu.Lock()
	defer s.curMu.Unlock()
	_ = s.tr.Detach()
	<-s.done
	s.evMu.Lock()
	var cp *runtime.CheckpointEvent
	cut := s.start
	for i := s.start; i < len(s.evs); i++ {
		if c, ok := s.evs[i].(runtime.CheckpointEvent); ok {
			cp, cut = &c, i+1
		}
	}
	s.evs = s.evs[:cut]
	s.start = len(s.evs)
	s.evMu.Unlock()
	if cp == nil {
		s.t.Errorf("seed %d: no checkpoint to attach from", s.seed)
		return
	}
	tr2 := s.tr.ResumeFrom(cp.State.LastSeq)
	r2, err := s.ad.Attach(context.Background(), s.host, tr2, cp.State)
	if err != nil {
		s.t.Errorf("seed %d: attach: %v", s.seed, err)
		return
	}
	s.r, s.tr, s.done = r2, tr2, s.collect(r2)
	s.live.Store(r2.(*Runner))
	if d := simEnvInt("SIM_R10_WAIT_MS", 0); d > 0 {
		setAnchorWait(r2, time.Duration(d)*time.Millisecond) // review 10: lookups time out, clears answer late
	}
	simKeptWait(r2)
	s.swaps++
}

func (s *simRun) send(in runtime.TurnInput) {
	r := s.cur()
	swaps := s.swapsNow()
	out, err := r.Send(context.Background(), in)
	if err == nil && out.Disposition == runtime.DispositionNotThisTurn {
		in.When = runtime.WhenNowIfIdle
		out, err = s.cur().Send(context.Background(), in)
	}
	rec := &simSend{text: in.Text, when: in.EffectiveWhen(), err: err}
	if out != nil {
		rec.disp = out.Disposition
	}
	s.sendMu.Lock()
	s.sends[in.ClientMsgID] = rec
	if err != nil && (errors.Is(err, runtime.ErrSessionClosed) || swaps != s.swapsNow() || writeMaybeDelivered(err)) {
		// Its turn, if Pi runs it after all, may carry no client (fix 13: a kept
		// prompt that expired before its answer was read).
		s.lost[in.ClientMsgID] = true
	}
	s.sendMu.Unlock()
}

func (s *simRun) swapsNow() int {
	s.curMu.Lock()
	defer s.curMu.Unlock()
	return s.swaps
}

func (s *simRun) waitIdle(d time.Duration) bool {
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		s.m.mu.Lock()
		idle := s.m.idle()
		s.m.mu.Unlock()
		if idle {
			if ok, _ := s.cur().CanIdleRelease(); ok {
				return true
			}
		}
		time.Sleep(3 * time.Millisecond)
	}
	return false
}

func simEnvInt(name string, def int) int {
	if v := os.Getenv(name); v != "" {
		n, _ := strconv.Atoi(v)
		return n
	}
	return def
}

func newSimRun(t *testing.T, seed int64) *simRun {
	file := newSessionFile(t)
	m := &simModel{
		t: t, dir: filepath.Dir(file), file: file, sessionID: sessionID,
		rng: rand.New(rand.NewSource(seed)), maxDelayUS: 1500, lines: map[string]string{}, stats: map[string]int{}, userIDs: map[string][]string{},
		expand: os.Getenv("SIM_TPL") != "",
	}
	cmds := make(chan map[string]any, 64)
	m.tr = runtimetest.NewReplayTransport()
	var wmu sync.Mutex
	writes := 0
	steerAt := map[string]int{}
	m.userDropped = map[string]bool{}
	if os.Getenv("SIM_KEPT") != "" {
		krng := rand.New(rand.NewSource(seed*31 + 7))
		rate := simEnvInt("SIM_KEPT_RATE", 8)
		m.tr.SetWriteResult(func(p []byte) (bool, error) {
			var cmd map[string]any
			if json.Unmarshal(p, &cmd) != nil || (cmd["type"] != cmdPrompt && cmd["type"] != cmdClearQueue) || krng.Intn(rate) != 0 {
				return true, nil
			}
			switch krng.Intn(3) {
			case 0:
				return true, context.DeadlineExceeded // the holder had it
			case 1:
				return false, context.DeadlineExceeded // refused once ctx had ended
			default:
				return true, holderclient.ErrAnswerBehindOutput
			}
		})
	}
	m.tr.SetOnWrite(func(b []byte, _ *runtimetest.ReplayTransport) {
		var cmd map[string]any
		if json.Unmarshal(b, &cmd) == nil {
			wmu.Lock()
			writes++
			if cmd["type"] == cmdPrompt && cmd["streamingBehavior"] == "steer" {
				text, _ := cmd["message"].(string)
				if m.expand && strings.HasPrefix(text, "/tpl ") {
					text = "EXPANDED " + strings.TrimPrefix(text, "/tpl ")
				}
				if _, dup := steerAt[text]; !dup {
					steerAt[text] = writes
				}
			}
			wmu.Unlock()
			cmds <- cmd
		}
	})
	m.steerWrite = func(text string) (int, bool) {
		wmu.Lock()
		defer wmu.Unlock()
		w, ok := steerAt[text]
		return w, ok
	}
	writeCount := func() int {
		wmu.Lock()
		defer wmu.Unlock()
		return writes
	}
	go func() {
		for cmd := range cmds {
			m.handle(cmd)
		}
	}()
	host := runtimetest.NewFakeHost(t)
	host.SetBinary("pi", "/usr/local/bin/pi")
	host.OnSpawn = func(context.Context, string, runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: m.tr, HolderID: fmt.Sprintf("holder-%d", seed)}, nil
	}
	ad := New()
	r, err := ad.Open(context.Background(), host, openReq(t))
	if err != nil {
		t.Fatalf("seed %d: open: %v", seed, err)
	}
	s := &simRun{t: t, m: m, host: host, ad: ad, seed: seed, r: r, tr: m.tr, sends: map[string]*simSend{}, lost: map[string]bool{}}
	s.done = s.collect(r)
	if d := simEnvInt("SIM_R10_WAIT_MS", 0); d > 0 {
		setAnchorWait(r, time.Duration(d)*time.Millisecond)
	}
	simKeptWait(r)
	s.writeCount = writeCount
	s.live.Store(r.(*Runner))
	m.isUserClear = func(id string) (int, bool) {
		pr := s.live.Load().(*Runner)
		pr.mu.Lock()
		user := slices.Contains(pr.clearCmds, id) && !slices.Contains(pr.settleClears, id)
		pr.mu.Unlock()
		if !user {
			return 0, false
		}
		s.sendMu.Lock()
		defer s.sendMu.Unlock()
		return s.intrStart, s.intrStart > 0
	}
	return s
}

// drive runs ops random operations per driver.
func (s *simRun) drive(ops, phase int) {
	drivers := simEnvInt("SIM_DRIVERS", 2)
	noInt := os.Getenv("SIM_NOINT") != ""
	var wg sync.WaitGroup
	for d := 0; d < drivers; d++ {
		wg.Add(1)
		go func(d int) {
			defer wg.Done()
			rng := rand.New(rand.NewSource(s.seed*131 + int64(d) + int64(phase)*7))
			for i := 0; i < ops; i++ {
				time.Sleep(time.Duration(rng.Intn(3000)) * time.Microsecond)
				cid := fmt.Sprintf("c%d-%d-%d", phase, d, i)
				switch k := rng.Intn(11); {
				case k < 4:
					in := runtime.TurnInput{ClientMsgID: cid, Text: "p-" + cid}
					if os.Getenv("SIM_R11_SAME") != "" && rng.Intn(3) == 0 {
						in.Text = "same words" // review 11: a prompt with a steer's words
					}
					s.send(in)
				case k < 7:
					in := runtime.TurnInput{ClientMsgID: cid, Text: "s-" + cid, When: runtime.WhenSteer}
					if s.m.expand && rng.Intn(2) == 0 {
						in.Text = "/tpl s-" + cid
					}
					if os.Getenv("SIM_R9") != "" && rng.Intn(3) == 0 {
						// review 9: steers with the same words (Pi tells them apart by
						// position only).
						in.Text = "same words"
					}
					s.send(in)
				case k < 9:
					s.send(runtime.TurnInput{ClientMsgID: cid, Text: "t-" + cid, When: runtime.WhenSteer})
				case k == 9:
					if !noInt {
						s.interrupt()
					}
				default:
					s.m.mu.Lock()
					if os.Getenv("SIM_FOLLOW") != "" && rng.Intn(2) == 0 {
						s.m.extFollowUp("f-"+cid, false)
					} else {
						s.m.extTrigger("x-"+cid, false)
					}
					s.m.mu.Unlock()
				}
			}
		}(d)
	}
	wg.Wait()
}

// settle waits for Pi to go idle; leftover queue items (an abort keeps Pi's queues)
// are flushed by one more prompt, as the next user message would.
func (s *simRun) settle(tag string) {
	deadline := time.Now().Add(10 * time.Second)
	flushed := 0
	for time.Now().Before(deadline) {
		s.m.mu.Lock()
		idle := s.m.idle()
		left := len(s.m.agentSteer) + len(s.m.agentFollow)
		s.m.mu.Unlock()
		ok, _ := s.cur().CanIdleRelease()
		if idle && (left > 0 || !ok) && flushed < 3 {
			// Also a fresh Rewind file: it only counts once a message was written.
			flushed++
			s.send(runtime.TurnInput{ClientMsgID: fmt.Sprintf("flush-%s-%d", tag, flushed), Text: fmt.Sprintf("p-flush-%s-%d", tag, flushed)})
			time.Sleep(5 * time.Millisecond)
			continue
		}
		if idle && left == 0 && ok {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func runSimRound(t *testing.T, seed int64) (*simRun, []string) {
	s := newSimRun(t, seed)
	ops := 8
	rng := rand.New(rand.NewSource(seed * 977))
	restartAt := -1
	if rng.Intn(3) > 0 {
		restartAt = rng.Intn(2)
	}
	for phase := 0; phase < 2; phase++ {
		var wg sync.WaitGroup
		if phase == restartAt {
			wg.Add(1)
			go func() {
				defer wg.Done()
				time.Sleep(time.Duration(rng.Intn(15000)) * time.Microsecond)
				s.restart()
			}()
		}
		s.drive(ops/2, phase)
		wg.Wait()
		s.settle(strconv.Itoa(phase))
		if phase == 0 && rng.Intn(2) == 0 {
			s.rewindOnce(rng)
		}
	}
	time.Sleep(30 * time.Millisecond)
	probs := s.check()
	if os.Getenv("SIM_R10_WAIT_MS") == "" {
		probs = append(probs, s.forkCheck()...) // anchors may be missing (review 10)
	}
	return s, probs
}

// rewindOnce rewinds to a random finished user turn (Pi is idle) and lets the
// session go on from there.
func (s *simRun) rewindOnce(rng *rand.Rand) {
	s.evMu.Lock()
	anchors := map[string]string{}
	for _, ev := range s.evs {
		if e, ok := ev.(runtime.TurnEndedEvent); ok && e.NativeAnchor != "" {
			anchors[e.TurnID] = e.NativeAnchor
		}
	}
	s.evMu.Unlock()
	s.m.mu.Lock()
	var turns []string
	for _, e := range s.m.entries {
		if e.role != "user" {
			continue
		}
		for _, a := range anchors {
			if a == e.id {
				turns = append(turns, a)
			}
		}
	}
	s.m.mu.Unlock()
	if len(turns) == 0 {
		return
	}
	target := turns[rng.Intn(len(turns))]
	if _, err := s.cur().Rewind(context.Background(), runtime.RewindReq{Target: runtime.TurnRef{Anchor: target}}); err != nil {
		s.t.Errorf("seed %d: Rewind(%s): %v", s.seed, target, err)
		return
	}
	s.rewind = true
	s.settle("rewind")
}

func (s *simRun) check() []string {
	var probs []string
	s.sendMu.Lock()
	sends := s.sends
	lost := s.lost
	s.sendMu.Unlock()
	// Texts can repeat (SIM_R9): a message is matched to the sender it is tagged
	// with, or to one of the senders of that text.
	byText := map[string][]string{}
	for cid, sd := range sends {
		byText[sd.text] = append(byText[sd.text], cid)
		if strings.HasPrefix(sd.text, "/tpl ") {
			exp := "EXPANDED " + strings.TrimPrefix(sd.text, "/tpl ")
			byText[exp] = append(byText[exp], cid)
		}
	}
	s.evMu.Lock()
	evs := append([]runtime.Event(nil), s.evs...)
	s.evMu.Unlock()
	open := ""
	started, ended := map[string]bool{}, map[string]bool{}
	turnClient := map[string]string{}
	claimed := map[string]string{}
	cancelled, interjected, discarded := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, ev := range evs {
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
			turnClient[e.TurnID] = e.ClientMsgID
			if e.ClientMsgID != "" {
				if prev, dup := claimed[e.ClientMsgID]; dup {
					probs = append(probs, fmt.Sprintf("client %s claimed by turns %s and %s", e.ClientMsgID, prev, e.TurnID))
				}
				claimed[e.ClientMsgID] = e.TurnID
				if sends[e.ClientMsgID] == nil {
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
			senders := byText[e.Text]
			want := ""
			switch {
			case e.ClientMsgID != "" && slices.Contains(senders, e.ClientMsgID):
				want = e.ClientMsgID
			case !e.Interjection && slices.Contains(senders, turnClient[e.TurnID]):
				want = turnClient[e.TurnID]
			default:
				for _, c := range senders {
					if !interjected[c] && claimed[c] == "" {
						want = c
						break
					}
				}
				if want == "" && len(senders) > 0 {
					want = senders[0]
				}
			}
			if !e.Interjection {
				if tc := turnClient[e.TurnID]; tc != want && !(tc == "" && lost[want]) {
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
				s.m.mu.Lock()
				s.m.stats["steer handed back"]++
				s.m.mu.Unlock()
			}
		}
	}
	if open != "" {
		probs = append(probs, fmt.Sprintf("turn %s never ended", open))
	}
	// review 8: a turn opened for a known prompt (a taken follow-up) must carry that
	// prompt as a user message; otherwise Pi never ran it.
	{
		prompt := map[string]string{}
		users := map[string][]string{}
		for _, ev := range evs {
			switch e := ev.(type) {
			case runtime.TurnStartedEvent:
				if strings.HasPrefix(e.Prompt, "f-") {
					prompt[e.TurnID] = e.Prompt
				}
			case runtime.MessageEvent:
				if e.Role == runtime.RoleUser {
					users[e.TurnID] = append(users[e.TurnID], e.Text)
				}
			}
		}
		for id, p := range prompt {
			if !slices.Contains(users[id], p) {
				probs = append(probs, fmt.Sprintf("R8 phantom: turn %s opened for follow-up %q that never reached the conversation", id, p))
			}
		}
	}
	// review 9: every steer reaches exactly one outcome; a steer reported started
	// reaches the conversation.
	if os.Getenv("SIM_R9") != "" {
		outcomes := map[string][]string{}
		for _, ev := range evs {
			e, ok := ev.(runtime.QueueEvent)
			if !ok {
				continue
			}
			switch e.State {
			case runtime.QueueStarted, runtime.QueueDiscarded, runtime.QueueCancelled, runtime.QueueRefused:
				if e.ClientMsgID == "" {
					s.m.mu.Lock()
					s.m.stats["r9 ext steer "+string(e.State)]++
					s.m.mu.Unlock()
					continue
				}
				outcomes[e.ClientMsgID] = append(outcomes[e.ClientMsgID], string(e.State))
				s.m.mu.Lock()
				s.m.stats["r9 "+string(e.State)]++
				s.m.mu.Unlock()
			}
		}
		for cid, o := range outcomes {
			if len(o) > 1 {
				probs = append(probs, fmt.Sprintf("R9 steer %s has outcomes %v", cid, o))
			}
			if len(o) == 1 && o[0] == string(runtime.QueueStarted) && !interjected[cid] && claimed[cid] == "" {
				probs = append(probs, fmt.Sprintf("R9 steer %s reported started but never reached the conversation", cid))
			}
		}
	}
	for cid, sd := range sends {
		if sd.err != nil || sd.disp == runtime.DispositionHandled {
			continue
		}
		if (sd.disp == runtime.DispositionStarted || sd.disp == runtime.DispositionSteered) && claimed[cid] == "" && !cancelled[cid] && !interjected[cid] && !discarded[cid] {
			probs = append(probs, fmt.Sprintf("send %s (%s, %s) never became a turn", cid, sd.when, sd.disp))
		}
		if discarded[cid] && (claimed[cid] != "" || interjected[cid]) {
			probs = append(probs, fmt.Sprintf("send %s was handed back (QueueDiscarded) and also reached Pi's conversation", cid))
		}
	}
	if os.Getenv("SIM_R10_WAIT_MS") == "" {
		probs = append(probs, s.anchorCheck(evs)...)
	}
	probs = append(probs, s.cancelCheck(evs)...)
	// fix 14 (seed 79): settle's flush prompts are what idles the session (a
	// fresh fork file only counts once a message is written); when one was lost
	// (SIM_KEPT: a maybe-delivered write) the round may end without one.
	flushLost := false
	for cid := range lost {
		flushLost = flushLost || strings.HasPrefix(cid, "flush-")
	}
	if ok, why := s.cur().CanIdleRelease(); !ok && !flushLost {
		var st adapterState
		_ = json.Unmarshal(s.cur().State().AdapterState, &st)
		probs = append(probs, fmt.Sprintf("idle but CanIdleRelease=false (%s) pending=%+v queue=%+v limbo=%+v", why, st.Pending, st.Queue, st.Limbo))
	}
	return probs
}

// anchorCheck: a turn's late anchor is the entry the model wrote for its first
// user message, or, for a run an extension started without one, the custom
// message that started it. Every text is unique in a round.
func (s *simRun) anchorCheck(evs []runtime.Event) []string {
	s.m.mu.Lock()
	userIDs := make(map[string][]string, len(s.m.userIDs))
	for k, v := range s.m.userIDs {
		userIDs[k] = append([]string(nil), v...)
	}
	conts := append([]string(nil), s.m.conts...)
	s.m.mu.Unlock()
	var probs []string
	first := map[string]string{}
	for _, ev := range evs {
		switch e := ev.(type) {
		case runtime.MessageEvent:
			if e.Role == runtime.RoleUser {
				if _, seen := first[e.TurnID]; !seen {
					first[e.TurnID] = e.Text
				}
			}
		case runtime.TurnEndedEvent:
			text, prompted := first[e.TurnID]
			switch {
			case prompted && !slices.Contains(userIDs[text], e.NativeAnchor):
				probs = append(probs, fmt.Sprintf("turn %s (first user %q) anchored at %q, the model wrote %q", e.TurnID, text, e.NativeAnchor, userIDs[text]))
			case !prompted && e.NativeAnchor != "" && !slices.Contains(conts, e.NativeAnchor):
				probs = append(probs, fmt.Sprintf("turn %s without a user message anchored at %q, not at an extension's message", e.TurnID, e.NativeAnchor))
			}
			if e.NativeAnchor != "" {
				s.m.mu.Lock()
				s.m.stats["anchored"]++
				s.m.mu.Unlock()
			}
		}
	}
	return probs
}

// forkCheck forks every ended turn still on the branch by its anchor and compares
// the copy with the model: a turn holds everything up to where the next hub turn
// begins (a prompt's or a taken follow-up's user message, or the first message
// of a run an extension started), including a steer Pi injected after the final
// answer (review 7). Entries that are not messages (a compaction before the next
// run) may fall on either side. A turn an extension started cannot be rewound to.
func (s *simRun) forkCheck() []string {
	var probs []string
	s.m.mu.Lock()
	entries := append([]simEntry(nil), s.m.entries...)
	conts := append([]string(nil), s.m.conts...)
	file := s.m.file
	s.m.mu.Unlock()
	s.evMu.Lock()
	evs := append([]runtime.Event(nil), s.evs...)
	s.evMu.Unlock()

	isMessage := func(e simEntry) bool {
		switch e.role {
		case "user", "assistant", "toolResult", "custom":
			return true
		}
		return false
	}
	// turnSpan returns the shortest and the longest copy of the turn starting at
	// from: through its last message, or up to the next turn's start.
	turnSpan := func(from int) (int, int) {
		next := len(entries)
		for j := from + 1; j < len(entries); j++ {
			if entries[j].opener || slices.Contains(conts, entries[j].id) {
				next = j
				break
			}
		}
		last := from
		for j := from; j < next; j++ {
			if isMessage(entries[j]) {
				last = j
			}
		}
		return last + 1, next
	}
	rewound := false
	for _, ev := range evs {
		e, ok := ev.(runtime.TurnEndedEvent)
		if !ok || e.NativeAnchor == "" {
			continue
		}
		idx := slices.IndexFunc(entries, func(en simEntry) bool { return en.id == e.NativeAnchor })
		if idx < 0 {
			continue // rewound away
		}
		if slices.Contains(conts, e.NativeAnchor) && !rewound {
			rewound = true
			if _, err := s.cur().Rewind(context.Background(), runtime.RewindReq{Target: runtime.TurnRef{Anchor: e.NativeAnchor}}); !errors.Is(err, runtime.ErrNotFound) {
				probs = append(probs, fmt.Sprintf("Rewind(extension turn %s) = %v, want ErrNotFound", e.TurnID, err))
			}
		}
		lo, hi := turnSpan(idx)
		got := forkIDs(s.cur(), e.NativeAnchor, file)
		var all []string
		for _, en := range entries {
			all = append(all, en.id)
		}
		if len(got) < lo || len(got) > hi || !slices.Equal(got, all[:len(got)]) {
			probs = append(probs, fmt.Sprintf("Fork(%s at %s) copied %d entries, want %d..%d", e.TurnID, e.NativeAnchor, len(got), lo, hi))
		}
	}
	return probs
}

func forkIDs(r runtime.Runner, anchor, file string) []string {
	dir := filepath.Dir(file)
	before, _ := os.ReadDir(dir)
	if _, err := r.Fork(context.Background(), runtime.TurnRef{Anchor: anchor}); err != nil {
		return []string{"error: " + err.Error()}
	}
	after, _ := os.ReadDir(dir)
	for _, a := range after {
		if slices.ContainsFunc(before, func(b os.DirEntry) bool { return b.Name() == a.Name() }) {
			continue
		}
		path := filepath.Join(dir, a.Name())
		got, err := readSessionEntries(path)
		_ = os.Remove(path)
		if err != nil {
			return []string{"error: " + err.Error()}
		}
		return entryIDs(got)
	}
	return nil
}

// TestSimTrace runs rounds until one reports a problem containing SIM_TRACE and
// logs what happened in it.
func TestSimTrace(t *testing.T) {
	want := os.Getenv("SIM_TRACE")
	if want == "" {
		t.Skip("set SIM_TRACE to a problem substring")
	}
	var s *simRun
	var probs []string
	for seed := int64(1); seed < 2000; seed++ {
		s, probs = runSimRound(t, seed)
		if strings.Contains(strings.Join(probs, "\n"), want) {
			t.Logf("seed %d", seed)
			break
		}
		_ = s.cur().Close(context.Background(), true)
		probs = nil
	}
	defer s.cur().Close(context.Background(), true)
	s.m.mu.Lock()
	for _, e := range s.m.entries {
		t.Logf("entry %s %s %q opener=%v", e.id, e.role, e.text, e.opener)
	}
	t.Logf("conts %v", s.m.conts)
	s.m.mu.Unlock()
	for cid, sd := range s.sends {
		t.Logf("send %s %s %q -> %s %v lost=%v", cid, sd.when, sd.text, sd.disp, sd.err, s.lost[cid])
	}
	for _, ev := range s.evs {
		switch e := ev.(type) {
		case runtime.TurnStartedEvent:
			t.Logf("EV TurnStarted %s client=%s prompt=%q trig=%s", e.TurnID, e.ClientMsgID, e.Prompt, e.Trigger)
		case runtime.TurnEndedEvent:
			t.Logf("EV TurnEnded %s %s anchor=%s", e.TurnID, e.Status, e.NativeAnchor)
		case runtime.MessageEvent:
			if e.Role == runtime.RoleUser {
				t.Logf("EV User %s %s %q client=%s inj=%v", e.TurnID, e.ItemID, e.Text, e.ClientMsgID, e.Interjection)
			}
		case runtime.QueueEvent:
			t.Logf("EV Queue %s %s client=%s %q", e.MessageID, e.State, e.ClientMsgID, e.Text)
		case runtime.SessionBoundEvent:
			t.Logf("EV Bound %s from %s", e.Ref.SessionID(), e.ContinuedFrom)
		}
	}
	for _, p := range probs {
		t.Errorf("%s", p)
	}
}

func TestSimExtendedInterleavings(t *testing.T) {
	rounds := simEnvInt("SIM_ROUNDS", 40)
	failed, restarts, rewinds := 0, 0, 0
	totals := map[string]int{}
	for seed := int64(1); seed <= int64(rounds); seed++ {
		s, probs := runSimRound(t, seed)
		restarts += s.swaps
		s.m.mu.Lock()
		for k, v := range s.m.stats {
			totals[k] += v
		}
		s.m.mu.Unlock()
		if s.rewind {
			rewinds++
		}
		if len(probs) > 0 {
			failed++
			if failed <= 5 {
				t.Errorf("seed %d: %d problems:\n  %s", seed, len(probs), strings.Join(probs, "\n  "))
			}
		}
		_ = s.cur().Close(context.Background(), true)
	}
	t.Logf("%d rounds, %d restarts, %d rewinds, %d failed; model: %v", rounds, restarts, rewinds, failed, totals)
	if failed > 0 {
		t.Errorf("%d/%d rounds broke an invariant", failed, rounds)
	}
}
