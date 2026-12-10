package acp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	mathrand "math/rand"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

// R11 model-based sim: a Grok model that follows the recorded steer facts
// (25, 28-31) drives the adapter; every steer's reported outcome is compared
// with what the model did with it.
//   - read: accepted while the model is still to be called, read at the next
//     model output -> taken (Interjection message);
//   - run: accepted after the last model call, or while idle -> Grok runs an
//     interject-fallback- turn right after -> taken (fallback TurnStarted);
//   - dropped: user cancel before it was read or run -> cancelled;
//   - exit first -> discarded.
// Frames go to an outbox the sim flushes at random points, so the adapter sees
// Grok's state late, as in real life.

type r11Prompt struct {
	pid      string
	text     string
	rpcID    int64
	steer    int // fallback: index of its steer, else -1
	fallback bool
}

type r11Steer struct {
	cid   string
	text  string
	state string // readable, late, awaiting, read, run, dropped, runcancelled, exit
}

func TestR11SteerModelSim(t *testing.T) {
	seeds := stressRuns(2, 8)
	if !testing.Short() && os.Getenv("BONFIRE_STRESS") == "1" {
		if v, err := strconv.Atoi(os.Getenv("R11_SEEDS")); err == nil && v > 0 {
			seeds = v
		}
	}
	bad := 0
	if os.Getenv("R11_SNAPHOOK") != "" {
		hook := func() { time.Sleep(20 * time.Microsecond) }
		testHookBeforeSnapshotLock.Store(&hook)
		defer testHookBeforeSnapshotLock.Store(nil)
	}
	for seed := 1; seed <= seeds; seed++ {
		rng := mathrand.New(mathrand.NewSource(int64(seed)))
		for iter := range 200 {
			if !r11SimIter(t, rng, seed*1000+iter, &bad) && bad > 8 {
				t.Fatalf("too many violations")
			}
		}
	}
	t.Logf("steer states: %v", r11Stats)
	if bad > 0 {
		t.Errorf("%d violations", bad)
	}
}

func r11SimIter(t *testing.T, rng *mathrand.Rand, iter int, bad *int) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	tr := handshakeEntries(grokInitResp, grokNewResp)
	host := runtimetest.NewFakeHost(t)
	host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: fmt.Sprintf("h-r11sim-%d", iter)}, nil
	}
	ad := NewGrokAdapter(WithInterruptConfirmTimeout(20 * time.Millisecond))
	r, err := ad.Open(ctx, host, runtime.OpenReq{SessionKey: fmt.Sprintf("s-r11sim-%d", iter), Cwd: "/home/me/proj"})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	var (
		evMu   sync.Mutex
		events []runtime.Event
		evDone = make(chan struct{})
		wMu    sync.Mutex
		waits  = map[string]chan struct{}{}
		seq    int
	)
	go func() {
		defer close(evDone)
		for ev := range r.Events() {
			evMu.Lock()
			events = append(events, ev)
			evMu.Unlock()
			if sm, ok := ev.(runtime.SessionMetaEvent); ok && strings.HasPrefix(sm.Title, "__s") {
				wMu.Lock()
				if ch := waits[sm.Title]; ch != nil {
					delete(waits, sm.Title)
					close(ch)
				}
				wMu.Unlock()
			}
		}
	}()
	syncRL := func() {
		seq++
		tag := fmt.Sprintf("__s%d__", seq)
		ch := make(chan struct{})
		wMu.Lock()
		waits[tag] = ch
		wMu.Unlock()
		tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + gsid + `","update":{"sessionUpdate":"session_info_update","title":"` + tag + `"}}}`)
		select {
		case <-ch:
		case <-ctx.Done():
			t.Fatalf("iter %d: sync timeout", iter)
		}
	}
	syncRL()

	var (
		nextRPC int64 = 3
		running *r11Prompt
		phase   string // model, stophook
		queue   []*r11Prompt
		fbq     []int // steers waiting to run as fallback
		steers  []*r11Steer
		outbox  []string
		trace   []string
		nU      int
	)
	out := func(s string) { outbox = append(outbox, s) }
	flush := func() {
		for _, s := range outbox {
			tr.PushStdoutLine(s)
		}
		outbox = nil
	}
	flushSome := func() {
		n := rng.Intn(len(outbox) + 1)
		for _, s := range outbox[:n] {
			tr.PushStdoutLine(s)
		}
		outbox = append([]string(nil), outbox[n:]...)
	}
	qEntries := func() []string {
		var es []string
		for _, q := range queue {
			es = append(es, q.pid+"="+q.text)
		}
		return es
	}
	tc := func(pid, reason string) string {
		return `{"jsonrpc":"2.0","method":"_x.ai/session_notification","params":{"sessionId":"` + gsid + `","update":{"sessionUpdate":"turn_completed","prompt_id":"` + pid + `","stop_reason":"` + reason + `"}}}`
	}
	pc := func(pid, reason string) string {
		return `{"jsonrpc":"2.0","method":"_x.ai/session/prompt_complete","params":{"sessionId":"` + gsid + `","promptId":"` + pid + `","stopReason":"` + reason + `"}}`
	}
	var startNext func()
	startNext = func() {
		running, phase = nil, "model"
		if len(fbq) > 0 {
			i := fbq[0]
			fbq = fbq[1:]
			steers[i].state = "run"
			running = &r11Prompt{pid: fmt.Sprintf("%ssim%d", grokSteerFallbackPrefix, i), text: steers[i].text, steer: i, fallback: true}
			out(r8Q(running.pid, running.text, qEntries()...))
			return
		}
		if len(queue) > 0 {
			running = queue[0]
			queue = queue[1:]
			out(r8Q(running.pid, running.text, qEntries()...))
			return
		}
	}
	// endRunning ends Grok's running prompt with reason.
	endRunning := func(reason string) {
		cur := running
		if cur == nil {
			return
		}
		cancelled := reason == "cancelled"
		for _, s := range steers {
			switch s.state {
			case "readable", "late":
				if cancelled {
					s.state = "dropped"
				} else {
					s.state = "awaiting"
				}
			}
		}
		if cancelled {
			// Recording 34: a cancel ends the running prompt only; fallbacks still to
			// run stay queued (the review's model dropped them).
			if cur.fallback {
				steers[cur.steer].state = "runcancelled"
			}
		} else {
			for i, s := range steers {
				if s.state == "awaiting" {
					s.state = "queuedfb"
					fbq = append(fbq, i)
				}
			}
		}
		out(tc(cur.pid, reason))
		running = nil
		startNext()
		if !cur.fallback {
			out(pc(cur.pid, reason))
			out(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":{"stopReason":"%s"}}`, cur.rpcID, reason))
		}
	}

	steps := 6 + rng.Intn(14)
	for step := 0; step < steps; step++ {
		switch a := rng.Intn(12); {
		case a < 2: // user Send
			if os.Getenv("R11_NOSEND") != "" && nU > 0 {
				continue
			}
			flushSome()
			syncRL()
			nU++
			text := fmt.Sprintf("user-%d", nU)
			res, err := r.Send(ctx, runtime.TurnInput{Text: text, ClientMsgID: fmt.Sprintf("c-u-%d", nU)})
			if err == nil && res.Disposition == runtime.DispositionStarted {
				p := &r11Prompt{pid: fmt.Sprintf("pU-%d", nU), text: text, rpcID: nextRPC, steer: -1}
				nextRPC++
				trace = append(trace, "Send("+p.pid+")")
				if running == nil {
					out(r8Q("", "", p.pid+"="+text))
					running, phase = p, "model"
					out(r8Q(p.pid, text, qEntries()...))
				} else {
					queue = append(queue, p)
					out(r8Q(running.pid, running.text, qEntries()...))
				}
			} else {
				trace = append(trace, fmt.Sprintf("SendBusy(%v)", err))
			}
		case a < 5: // steer
			flushSome()
			syncRL()
			i := len(steers)
			st := &r11Steer{cid: fmt.Sprintf("c-st-%d", i), text: fmt.Sprintf("steer-%d", i)}
			res, err := r.Send(ctx, runtime.TurnInput{Text: st.text, When: runtime.WhenSteer, ClientMsgID: st.cid})
			if err != nil || res.Disposition != runtime.DispositionSteered {
				trace = append(trace, "SteerNotTaken")
				continue
			}
			rpc := nextRPC
			nextRPC++
			steers = append(steers, st)
			switch {
			case running != nil && phase == "model":
				st.state = "readable"
			case running != nil:
				st.state = "late"
			default:
				st.state = "queuedfb"
				fbq = append(fbq, i)
			}
			trace = append(trace, fmt.Sprintf("Steer(%d,%s)", i, st.state))
			out(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":{"result":{"status":"queued"}}}`, rpc))
			out(`{"jsonrpc":"2.0","method":"_x.ai/session/interjection","params":{"sessionId":"` + gsid + `","text":"` + st.text + `"}}`)
			if running == nil {
				startNext()
			}
		case a < 7: // model output
			if running != nil && phase == "model" {
				out(r8Chunk(running.pid, "c"))
				for _, s := range steers {
					if s.state == "readable" {
						s.state = "read"
					}
				}
				trace = append(trace, "Chunk("+running.pid+")")
			}
		case a == 7: // last model call done: stop hook window
			if running != nil {
				phase = "stophook"
				trace = append(trace, "StopHook")
			}
		case a == 8: // turn ends on its own
			if running != nil {
				// At most one turn end unread by the adapter (real lag is ms).
				flush()
				syncRL()
				trace = append(trace, "End("+running.pid+")")
				endRunning("end_turn")
			}
		case a == 9: // flush
			flushSome()
			trace = append(trace, "Flush")
		case a == 10: // interrupt
			flush()
			syncRL()
			trace = append(trace, "Interrupt")
			done := make(chan struct{})
			go func() { defer close(done); _, _ = r.Interrupt(ctx) }()
			time.Sleep(2 * time.Millisecond)
			if running != nil {
				endRunning("cancelled")
			}
			flush()
			<-done
			syncRL()
		}
	}
	exit := rng.Intn(4) == 0
	if exit {
		flush()
		syncRL()
		for _, s := range steers {
			switch s.state {
			case "readable", "late", "awaiting", "queuedfb":
				s.state = "exit"
			}
		}
		trace = append(trace, "Exit")
		tr.PushExit(1, "killed")
		<-evDone
	} else {
		for guard := 0; running != nil && guard < 50; guard++ {
			endRunning("end_turn")
		}
		flush()
		syncRL()
		_ = tr.Detach()
		<-evDone
	}
	evMu.Lock()
	evs := append([]runtime.Event(nil), events...)
	evMu.Unlock()

	ok := true
	started := map[string]bool{}
	open := ""
	for _, ev := range evs {
		switch e := ev.(type) {
		case runtime.TurnStartedEvent:
			if open != "" {
				*bad++
				t.Errorf("iter %d: nested TurnStarted %s in %s\ntrace=%v", iter, e.TurnID, open, trace)
			}
			open = e.TurnID
			started[e.TurnID] = true
			continue
		case runtime.TurnEndedEvent:
			if e.TurnID != open {
				*bad++
				t.Errorf("iter %d: TurnEnded %s, open %q\ntrace=%v", iter, e.TurnID, open, trace)
			}
			open = ""
		}
		if tid := ev.Meta().TurnID; tid != "" && !started[tid] {
			*bad++
			t.Errorf("iter %d: %T tagged %s precedes its TurnStarted\ntrace=%v", iter, ev, tid, trace)
		}
	}
	if os.Getenv("R11_DUMP") == strconv.Itoa(iter) {
		rev2Dump(t, evs)
		for _, ev := range evs {
			if q, isQ := ev.(runtime.QueueEvent); isQ {
				t.Logf("queue %s %s %q", q.ClientMsgID, q.State, q.Reason)
			}
		}
	}
	for _, s := range steers {
		r11Stats[s.state]++
		hb, taken := r9Steers(evs, s.cid)
		var got string
		switch {
		case len(hb)+taken != 1:
			got = fmt.Sprintf("%d outcomes (handbacks %d, taken %d)", len(hb)+taken, len(hb), taken)
		case taken == 1:
			got = "taken"
		default:
			got = string(hb[0].State)
		}
		want := map[string][]string{
			"read":         {"taken"},
			"run":          {"taken"},
			"runcancelled": {"taken", "cancelled"},
			"dropped":      {"cancelled"},
			"exit":         {"discarded"},
		}[s.state]
		if !containsStr(want, got) {
			ok = false
			*bad++
			if *bad <= 8 {
				t.Errorf("iter %d: steer %s (Grok: %s) reported %s, want %v\ntrace=%v", iter, s.cid, s.state, got, want, trace)
			}
		}
	}
	return ok
}

func containsStr(xs []string, x string) bool {
	for _, y := range xs {
		if y == x {
			return true
		}
	}
	return false
}

var r11Stats = map[string]int{}

var _ = errors.Is
var _ = json.Marshal
