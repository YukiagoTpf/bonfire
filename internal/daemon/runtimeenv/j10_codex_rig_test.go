package runtimeenv_test

// Joint review 10: the real Codex adapter (internal/runtime/codex) driven
// through RuntimeEnv by a small fake app-server whose replies are shaped on
// testdata/revert_live.jsonl. No real agent runs: Probe and ListSessions
// are stubbed, Spawn goes to the fake holder manager, and ReadHistory's
// short app-server is a ReplayExecStream answered from the fake server's
// transcript.

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/daemon/runtimeenv"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/codex"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

var j10SharePrefix = agent.ShareHint("bonfire share") + "\n\n---\n\n"

type j10turn struct {
	id, user, answer, status string
}

type j10srv struct {
	t      *testing.T
	mu     sync.Mutex
	thread string
	n      int
	turns  []*j10turn // the transcript (finished turns, in order)
	run    *j10turn   // the running turn
	tr     *runtimetest.ReplayTransport
	// autoFinish reports whether a turn started with this text ends at once.
	autoFinish func(text string) bool
	// beforeList runs (off the write) before a thread/turns/list answer.
	beforeList func(ctx context.Context)
	starts     []string // texts of turn/start, in order
	methods    []string
	lists      int
	threadJSON map[string]any
	steers     []string
	listed     []string
}

func j10loadThread(t *testing.T) map[string]any {
	f, err := os.Open(filepath.Join("..", "..", "runtime", "codex", "testdata", "revert_live.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<22)
	for i := 0; sc.Scan(); i++ {
		if i != 4 {
			continue
		}
		var e struct{ Line string }
		_ = json.Unmarshal(sc.Bytes(), &e)
		var m map[string]any
		_ = json.Unmarshal([]byte(e.Line), &m)
		return m["result"].(map[string]any)["thread"].(map[string]any)
	}
	t.Fatal("no thread line")
	return nil
}

func newJ10srv(t *testing.T) *j10srv {
	s := &j10srv{t: t, thread: "thr-j10", autoFinish: func(string) bool { return true }}
	s.threadJSON = j10loadThread(t)
	s.threadJSON["id"] = s.thread
	s.threadJSON["sessionId"] = s.thread
	return s
}

func (s *j10srv) push(v any) {
	b, _ := json.Marshal(v)
	s.tr.PushStdoutLine(string(b))
}

func (s *j10srv) note(m string, args ...any) {
	s.methods = append(s.methods, fmt.Sprintf(m, args...))
}

func turnObj(tu *j10turn, status string) map[string]any {
	return map[string]any{"id": tu.id, "rootTurnId": tu.id, "items": []any{}, "itemsView": "notLoaded", "status": status, "error": nil}
}

// onWrite answers what the Codex runner writes on the live app-server.
func (s *j10srv) onWrite(p []byte, tr *runtimetest.ReplayTransport) {
	for _, line := range strings.Split(strings.TrimSpace(string(p)), "\n") {
		var m struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
			Result json.RawMessage `json:"result"`
		}
		if json.Unmarshal([]byte(line), &m) != nil {
			continue
		}
		if m.Method == "" {
			continue // a reply to a server request
		}
		s.handle(m.ID, m.Method, m.Params)
	}
}

func (s *j10srv) reply(id json.RawMessage, result any) {
	s.push(map[string]any{"id": id, "result": result})
}

func (s *j10srv) handle(id json.RawMessage, method string, params json.RawMessage) {
	s.mu.Lock()
	s.note("%s", method)
	s.mu.Unlock()
	switch method {
	case "initialize":
		s.reply(id, map[string]any{"userAgent": "codex/0.172.0", "codexHome": "/home/me/.codex", "platformFamily": "unix", "platformOs": "macos"})
	case "initialized":
	case "thread/start", "thread/resume":
		s.reply(id, map[string]any{"thread": s.threadJSON})
		s.push(map[string]any{"method": "thread/started", "params": map[string]any{"thread": s.threadJSON}})
	case "turn/start":
		var p struct {
			Input []struct{ Text string } `json:"input"`
		}
		_ = json.Unmarshal(params, &p)
		text := ""
		if len(p.Input) > 0 {
			text = p.Input[0].Text
		}
		request := strings.TrimPrefix(text, j10SharePrefix)
		s.mu.Lock()
		s.n++
		tu := &j10turn{id: fmt.Sprintf("turn-%02d", s.n), user: text, answer: "A:" + request}
		s.run = tu
		s.starts = append(s.starts, text)
		fin := s.autoFinish(request)
		s.mu.Unlock()
		s.reply(id, map[string]any{"turn": turnObj(tu, "inProgress")})
		s.push(map[string]any{"method": "thread/status/changed", "params": map[string]any{"threadId": s.thread, "status": map[string]any{"type": "active", "activeFlags": []any{}}}})
		s.push(map[string]any{"method": "turn/started", "params": map[string]any{"threadId": s.thread, "turn": turnObj(tu, "inProgress")}})
		um := map[string]any{"type": "userMessage", "id": "u-" + tu.id, "clientId": nil, "content": []any{map[string]any{"type": "text", "text": text, "text_elements": []any{}}}}
		s.push(map[string]any{"method": "item/started", "params": map[string]any{"item": um, "threadId": s.thread, "turnId": tu.id}})
		s.push(map[string]any{"method": "item/completed", "params": map[string]any{"item": um, "threadId": s.thread, "turnId": tu.id}})
		if fin {
			s.finish("completed")
		}
	case "turn/steer":
		var p struct {
			Input []struct{ Text string } `json:"input"`
		}
		_ = json.Unmarshal(params, &p)
		s.mu.Lock()
		run := s.run
		if len(p.Input) > 0 {
			s.steers = append(s.steers, p.Input[0].Text)
		}
		s.mu.Unlock()
		if run == nil {
			s.push(map[string]any{"id": id, "error": map[string]any{"code": -32600, "message": "no active turn to steer"}})
			return
		}
		s.reply(id, map[string]any{"turnId": run.id})
	case "turn/interrupt":
		s.reply(id, map[string]any{})
		s.finish("interrupted")
	case "thread/revert":
		var p struct {
			BeforeTurnID string `json:"beforeTurnId"`
		}
		_ = json.Unmarshal(params, &p)
		s.push(map[string]any{"method": "thread/status/changed", "params": map[string]any{"threadId": s.thread, "status": map[string]any{"type": "idle"}}})
		s.finish("interrupted")
		s.mu.Lock()
		for i, tu := range s.turns {
			if tu.id == p.BeforeTurnID {
				s.turns = s.turns[:i]
				break
			}
		}
		s.mu.Unlock()
		s.reply(id, map[string]any{"thread": s.threadJSON})
		s.push(map[string]any{"method": "thread/reverted", "params": map[string]any{"threadId": s.thread}})
	default:
		if id != nil {
			s.reply(id, map[string]any{})
		}
	}
}

// finish ends the running turn with status.
func (s *j10srv) finish(status string) {
	s.mu.Lock()
	tu := s.run
	s.run = nil
	if tu != nil {
		tu.status = status
		s.turns = append(s.turns, tu)
	}
	s.mu.Unlock()
	if tu == nil {
		return
	}
	if status == "completed" {
		am := map[string]any{"type": "agentMessage", "id": "m-" + tu.id, "text": tu.answer, "phase": "final_answer"}
		s.push(map[string]any{"method": "item/started", "params": map[string]any{"item": map[string]any{"type": "agentMessage", "id": "m-" + tu.id, "text": "", "phase": "final_answer"}, "threadId": s.thread, "turnId": tu.id}})
		s.push(map[string]any{"method": "item/completed", "params": map[string]any{"item": am, "threadId": s.thread, "turnId": tu.id}})
	}
	s.push(map[string]any{"method": "thread/status/changed", "params": map[string]any{"threadId": s.thread, "status": map[string]any{"type": "idle"}}})
	s.push(map[string]any{"method": "turn/completed", "params": map[string]any{"threadId": s.thread, "turn": turnObj(tu, status)}})
}

func (s *j10srv) finishRunning(status string) { s.finish(status) }

func (s *j10srv) startsSnapshot() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.starts...)
}

// listJSON is thread/turns/list over the transcript (and the running turn).
func (s *j10srv) listJSON() map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	data := []any{}
	add := func(tu *j10turn, status string) {
		items := []any{map[string]any{"type": "userMessage", "id": "u-" + tu.id, "clientId": nil, "content": []any{map[string]any{"type": "text", "text": tu.user, "text_elements": []any{}}}}}
		if status == "completed" {
			items = append(items, map[string]any{"type": "agentMessage", "id": "m-" + tu.id, "text": tu.answer, "phase": "final_answer"})
		}
		data = append(data, map[string]any{"id": tu.id, "rootTurnId": tu.id, "items": items, "itemsView": "full", "status": status, "error": nil})
	}
	for _, tu := range s.turns {
		add(tu, tu.status)
	}
	if s.run != nil {
		add(s.run, "inProgress")
	}
	s.lists++
	var seen []string
	for _, d := range data {
		m := d.(map[string]any)
		seen = append(seen, fmt.Sprint(m["status"]))
	}
	s.listed = append(s.listed, strings.Join(seen, ","))
	return map[string]any{"data": data, "nextCursor": nil, "backwardsCursor": nil}
}

// execHost runs ReadHistory's short app-server against the fake server.
type execHost struct {
	runtime.Host
	srv *j10srv
}

func (h execHost) RunOnce(context.Context, runtime.LaunchSpec) ([]byte, []byte, int, error) {
	return nil, nil, 1, errors.New("j10: no processes")
}

func (h execHost) Exec(ctx context.Context, _ runtime.LaunchSpec) (runtime.ExecStream, error) {
	st := runtimetest.NewReplayExecStream()
	st.SetOnWrite(func(p []byte, x *runtimetest.ReplayExecStream) {
		var m struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		if json.Unmarshal(p, &m) != nil || m.ID == nil {
			return
		}
		switch m.Method {
		case "initialize":
			b, _ := json.Marshal(map[string]any{"id": m.ID, "result": map[string]any{"userAgent": "codex/0.172.0", "codexHome": "/home/me/.codex", "platformFamily": "unix", "platformOs": "macos"}})
			x.PushStdoutLine(string(b))
		case "thread/turns/list":
			go func() {
				if f := h.srv.beforeList; f != nil {
					f(ctx)
				}
				b, _ := json.Marshal(map[string]any{"id": m.ID, "result": h.srv.listJSON()})
				x.PushStdoutLine(string(b))
			}()
		default:
			b, _ := json.Marshal(map[string]any{"id": m.ID, "result": map[string]any{}})
			x.PushStdoutLine(string(b))
		}
	})
	return st, nil
}

// j10codex is the real Codex adapter with its process-starting parts stubbed.
type j10codex struct {
	*codex.Adapter
	srv *j10srv
}

func (a j10codex) Probe(context.Context, runtime.Host, runtime.LauncherConfig) (runtime.ProbeResult, error) {
	return runtime.ProbeResult{Found: true, Version: codex.MinVersion, MinVersion: codex.MinVersion, OK: true}, nil
}

func (a j10codex) ListSessions(context.Context, runtime.Host, runtime.SessionFilter) ([]runtime.NativeSession, error) {
	return nil, nil
}

func (a j10codex) ReadHistory(ctx context.Context, host runtime.Host, ref runtime.SessionRef, historyID, afterCursor string) (*runtime.HistoryBatch, error) {
	return a.Adapter.ReadHistory(ctx, execHost{Host: host, srv: a.srv}, ref, historyID, afterCursor)
}

type j10rig struct {
	t        *testing.T
	ctx      context.Context
	tmp      string
	stateDir string
	holders  *fakeHolderManager
	srv      *j10srv
	env      *runtimeenv.Env
	up       *recordingUplink
	ref      *pb.SessionRef
}

func newJ10rig(t *testing.T) *j10rig {
	t.Helper()
	tmp := t.TempDir()
	r := &j10rig{t: t, ctx: context.Background(), tmp: tmp, stateDir: filepath.Join(tmp, "runtime"), holders: newFakeHolderManager(), srv: newJ10srv(t)}
	r.holders.onSpawn = func(e *fakeHolderEntry) {
		r.srv.tr = e.tr
		e.tr.SetOnWrite(r.srv.onWrite)
	}
	cfg := runtimeenv.Config{HomeDir: tmp, StateDir: r.stateDir, Holders: r.holders,
		Adapters: []runtime.Adapter{j10codex{Adapter: codex.New(), srv: r.srv}},
		LookPath: func(string) (string, error) { return "", errors.New("j10: no binaries") }}
	env, err := runtimeenv.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := env.Start(r.ctx); err != nil {
		t.Fatal(err)
	}
	r.env = env
	r.up = newRecordingUplink()
	_ = env.Attach(r.ctx, r.up, nil)
	t.Cleanup(func() { env.Shutdown(context.Background()) })
	rep, err := env.HandleRequest(r.ctx, &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{EnvId: "runtime", Cwd: tmp, Launcher: "codex"}}})
	if err != nil {
		t.Fatal(err)
	}
	r.ref = &pb.SessionRef{EnvId: "runtime", SessionId: rep.GetSessionSummary().GetRef().GetSessionId()}
	return r
}

func (r *j10rig) sid() string { return r.ref.GetSessionId() }

func (r *j10rig) send(text, delivery, id string) (*pb.SendResult, error) {
	rep, err := r.env.HandleRequest(r.ctx, &pb.Envelope{Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{
		Session: r.ref, Text: text, Delivery: delivery, ClientMsgId: id,
	}}})
	return rep.GetSendResult(), err
}

func (r *j10rig) status() pb.HostStatus {
	_, st, _ := hubView(r.up.snapshot(), r.sid())
	return st
}

func (r *j10rig) waitUntil(desc string, d time.Duration, cond func() bool) bool {
	deadline := time.Now().Add(d)
	for !cond() {
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(10 * time.Millisecond)
	}
	return true
}

func (r *j10rig) mustUntil(desc string, cond func() bool) {
	r.t.Helper()
	if !r.waitUntil(desc, 5*time.Second, cond) {
		_, st, sts := hubView(r.up.snapshot(), r.sid())
		r.t.Fatalf("timed out waiting for %s (status %v %v, starts %v, prompts %v)", desc, st, sts, r.srv.startsSnapshot(), prompts(r.up.snapshot(), r.sid(), false))
	}
}

func (r *j10rig) turnIDOf(text string) string {
	r.srv.mu.Lock()
	defer r.srv.mu.Unlock()
	for _, tu := range r.srv.turns {
		if strings.TrimPrefix(tu.user, j10SharePrefix) == text {
			return tu.id
		}
	}
	if r.srv.run != nil && strings.TrimPrefix(r.srv.run.user, j10SharePrefix) == text {
		return r.srv.run.id
	}
	return ""
}

func (r *j10rig) notices() []string {
	var out []string
	for _, ev := range r.up.snapshot() {
		if ev.GetItemsReport().GetSessionId() != r.sid() {
			continue
		}
		for _, it := range ev.GetItemsReport().GetItems() {
			if it.GetKind() == pb.ItemKind_ITEM_KIND_NOTICE {
				out = append(out, fmt.Sprintf("%q/%s", it.GetText(), it.GetNoticeKind()))
			}
		}
	}
	return out
}

// countText counts the items with text (turn starts and messages) the hub
// holds after the last rewritten report.
func (r *j10rig) countText(text string) int {
	n := 0
	for _, ev := range r.up.snapshot() {
		rep := ev.GetItemsReport()
		if rep == nil || rep.GetSessionId() != r.sid() {
			continue
		}
		if rep.GetRewritten() {
			n = 0
		}
		for _, it := range rep.GetItems() {
			if it.GetText() == text {
				n++
			}
		}
	}
	return n
}

// Smoke: the rig runs turns end to end through the real adapter.
func TestJ10CodexRigSmoke(t *testing.T) {
	r := newJ10rig(t)
	if _, err := r.send("q1", "", "c1"); err != nil {
		t.Fatal(err)
	}
	r.mustUntil("q1 done", func() bool { return r.status() == pb.HostStatus_HOST_STATUS_DONE && r.countText("A:q1") >= 1 })
	if got := r.srv.startsSnapshot(); len(got) != 1 || got[0] != j10SharePrefix+"q1" {
		t.Fatalf("first prompt did not carry the share manual: %q", got)
	}
	t.Logf("prompts %v methods %v", prompts(r.up.snapshot(), r.sid(), false), r.srv.methods)
}

func (r *j10rig) mustQueue(text, id string) {
	r.t.Helper()
	res, err := r.send(text, "", id)
	if err != nil || res.GetDelivery() != pb.Delivery_DELIVERY_YES {
		r.t.Fatalf("queue %q: %v %v", text, res, err)
	}
}

func (r *j10rig) rewindTo(text string) error {
	id := r.turnIDOf(text)
	if id == "" {
		r.t.Fatalf("no turn %q", text)
	}
	_, err := r.env.HandleRequest(r.ctx, &pb.Envelope{Body: &pb.Envelope_Rewind{Rewind: &pb.Rewind{Session: r.ref, TurnId: id}}})
	return err
}

func (r *j10rig) queueLen() int {
	q, _, _ := hubView(r.up.snapshot(), r.sid())
	return len(q)
}

func (r *j10rig) startedCount(text string) int {
	n := 0
	for _, s := range r.srv.startsSnapshot() {
		if s == text {
			n++
		}
	}
	return n
}

// j10setup: q1, q2 done; q3 running; q5 and q6 queued.
func j10setup(t *testing.T) *j10rig {
	r := newJ10rig(t)
	for _, q := range []string{"q1", "q2"} {
		if _, err := r.send(q, "", "c-"+q); err != nil {
			t.Fatal(err)
		}
		r.mustUntil(q+" done", func() bool { return r.countText("A:"+q) >= 1 && r.status() == pb.HostStatus_HOST_STATUS_DONE })
	}
	r.srv.mu.Lock()
	r.srv.autoFinish = func(text string) bool { return text != "q3" }
	r.srv.mu.Unlock()
	if _, err := r.send("q3", "", "c-q3"); err != nil {
		t.Fatal(err)
	}
	r.mustUntil("q3 working", func() bool { return r.status() == pb.HostStatus_HOST_STATUS_WORKING })
	r.mustQueue("q5", "qa")
	r.mustQueue("q6", "qb")
	return r
}

func (r *j10rig) report(t *testing.T) string {
	_, st, sts := hubView(r.up.snapshot(), r.sid())
	r.srv.mu.Lock()
	listed := append([]string(nil), r.srv.listed...)
	r.srv.mu.Unlock()
	return fmt.Sprintf("status %v (%v); starts %v; prompts %v; notices %v; lists %v; hub queue %d", st, sts, r.srv.startsSnapshot(),
		prompts(r.up.snapshot(), r.sid(), false), r.notices(), listed, r.queueLen())
}

// H1 on the real adapter: rewind while q3 runs with q5, q6 queued; the
// reload's read sees q5's turn finished, so its live frames are skipped.
// q6 must still go, once, and the session end DONE with nothing shown twice.
func TestJ10CodexReloadReadsDrainedTurn(t *testing.T) {
	r := j10setup(t)
	r.srv.beforeList = func(ctx context.Context) {
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			r.srv.mu.Lock()
			done := false
			for _, tu := range r.srv.turns {
				done = done || tu.user == "q5"
			}
			r.srv.mu.Unlock()
			if done {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	if err := r.rewindTo("q2"); err != nil {
		t.Fatal(err)
	}
	ok := r.waitUntil("q6 sent and done", 5*time.Second, func() bool {
		return r.startedCount("q6") == 1 && r.status() == pb.HostStatus_HOST_STATUS_DONE && r.queueLen() == 0 && r.countText("A:q6") >= 1
	})
	time.Sleep(300 * time.Millisecond)
	t.Log(r.report(t))
	if !ok {
		t.Fatalf("drain did not finish after the reload: %s", r.report(t))
	}
	if n := r.startedCount("q5"); n != 1 {
		t.Fatalf("q5 sent %d times", n)
	}
	if n := r.startedCount("q6"); n != 1 {
		t.Fatalf("q6 sent %d times", n)
	}
	for _, s := range []string{"A:q1", "A:q5", "A:q6"} {
		if n := r.countText(s); n != 1 {
			t.Errorf("%s shown %d times: %s", s, n, r.report(t))
		}
	}
	if r.status() != pb.HostStatus_HOST_STATUS_DONE {
		t.Errorf("final status %v", r.status())
	}
}

// The reload reads while q5 is still running (Codex lists no turn in
// progress): q5's live frames go on, q6 follows.
func TestJ10CodexReloadBeforeDrainedTurnEnds(t *testing.T) {
	r := j10setup(t)
	r.srv.mu.Lock()
	r.srv.autoFinish = func(text string) bool { return text != "q3" && text != "q5" }
	r.srv.mu.Unlock()
	if err := r.rewindTo("q2"); err != nil {
		t.Fatal(err)
	}
	r.mustUntil("q5 started", func() bool { return r.startedCount("q5") == 1 })
	r.mustUntil("reload", func() bool {
		r.srv.mu.Lock()
		defer r.srv.mu.Unlock()
		return r.srv.lists >= 1
	})
	time.Sleep(200 * time.Millisecond)
	r.srv.finishRunning("completed")
	ok := r.waitUntil("q6 done", 5*time.Second, func() bool {
		return r.startedCount("q6") == 1 && r.status() == pb.HostStatus_HOST_STATUS_DONE && r.queueLen() == 0
	})
	time.Sleep(300 * time.Millisecond)
	t.Log(r.report(t))
	if !ok {
		t.Fatalf("drain did not finish: %s", r.report(t))
	}
	for _, s := range []string{"A:q1", "A:q5", "A:q6"} {
		if n := r.countText(s); n != 1 {
			t.Errorf("%s shown %d times", s, n)
		}
	}
}

func (r *j10rig) interrupt() error {
	_, err := r.env.HandleRequest(r.ctx, &pb.Envelope{Body: &pb.Envelope_Interrupt{Interrupt: &pb.Interrupt{Session: r.ref}}})
	return err
}

// M3 on the real adapter: the reload's read is slow; the user stops q5
// (drained after the rewind) while it reads. slowRetry makes the read
// again slow too.
func j10interruptDuringReload(t *testing.T, slowRetry bool) *j10rig {
	r := j10setup(t)
	r.srv.mu.Lock()
	r.srv.autoFinish = func(text string) bool { return text != "q3" && text != "q5" }
	r.srv.mu.Unlock()
	reading := make(chan struct{}, 4)
	var calls int
	var cmu sync.Mutex
	r.srv.beforeList = func(ctx context.Context) {
		cmu.Lock()
		calls++
		n := calls
		cmu.Unlock()
		if n == 1 || slowRetry {
			reading <- struct{}{}
			<-ctx.Done()
		}
	}
	if err := r.rewindTo("q2"); err != nil {
		t.Fatal(err)
	}
	<-reading
	r.mustUntil("q5 started", func() bool { return r.startedCount("q5") == 1 })
	time.Sleep(100 * time.Millisecond) // the runner reads the turn/start result
	if err := r.interrupt(); err != nil {
		t.Fatal(err)
	}
	ok := r.waitUntil("q6 done", 8*time.Second, func() bool {
		return r.startedCount("q6") == 1 && r.status() == pb.HostStatus_HOST_STATUS_DONE && r.queueLen() == 0
	})
	time.Sleep(300 * time.Millisecond)
	t.Log(r.report(t))
	if !ok {
		t.Fatalf("after an interrupt during the reload the queue did not finish: %s", r.report(t))
	}
	return r
}

func TestJ10CodexInterruptDuringReloadRetryReads(t *testing.T) {
	r := j10interruptDuringReload(t, false)
	if got := prompts(r.up.snapshot(), r.sid(), false); strings.Join(got, ",") != "q1,q5,q6" {
		t.Errorf("prompts %v", got)
	}
}

func TestJ10CodexInterruptDuringReloadRetrySlow(t *testing.T) {
	r := j10interruptDuringReload(t, true)
	n := 0
	for _, x := range r.notices() {
		if strings.Contains(x, "被打断") {
			n++
		}
	}
	if n != 1 {
		t.Errorf("notices %v", r.notices())
	}
}

// A direct send while the reload reads: its turn ends before the read, so
// the reload lists it and its live frames are skipped.
func TestJ10CodexDirectSendDuringReload(t *testing.T) {
	r := newJ10rig(t)
	for _, q := range []string{"q1", "q2"} {
		if _, err := r.send(q, "", "c-"+q); err != nil {
			t.Fatal(err)
		}
		r.mustUntil(q+" done", func() bool { return r.countText("A:"+q) >= 1 && r.status() == pb.HostStatus_HOST_STATUS_DONE })
	}
	gate := make(chan struct{})
	r.srv.beforeList = func(ctx context.Context) {
		select {
		case <-gate:
		case <-ctx.Done():
		}
	}
	if err := r.rewindTo("q2"); err != nil {
		t.Fatal(err)
	}
	r.mustUntil("reading", func() bool { r.srv.mu.Lock(); defer r.srv.mu.Unlock(); return len(r.srv.methods) > 0 })
	time.Sleep(100 * time.Millisecond)
	res, err := r.send("d1", "", "c-d1")
	t.Logf("direct send during reload: %v %v", res, err)
	r.mustUntil("d1 at the agent", func() bool { return r.startedCount("d1") == 1 })
	time.Sleep(50 * time.Millisecond)
	close(gate)
	ok := r.waitUntil("done", 5*time.Second, func() bool { return r.status() == pb.HostStatus_HOST_STATUS_DONE && r.countText("A:d1") >= 1 })
	time.Sleep(300 * time.Millisecond)
	t.Log(r.report(t))
	if !ok {
		t.Fatalf("%s", r.report(t))
	}
	if n := r.countText("A:d1"); n != 1 {
		t.Errorf("d1 answer shown %d times", n)
	}
	// And the session takes the next message.
	if _, err := r.send("d2", "", "c-d2"); err != nil {
		t.Fatal(err)
	}
	r.mustUntil("d2 done", func() bool { return r.countText("A:d2") == 1 && r.status() == pb.HostStatus_HOST_STATUS_DONE })
}

// The reload reads while q5 (drained after the rewind) is in progress.
func TestJ10CodexReloadDuringDrainedTurn(t *testing.T) {
	r := j10setup(t)
	r.srv.mu.Lock()
	r.srv.autoFinish = func(text string) bool { return text != "q3" && text != "q5" }
	r.srv.mu.Unlock()
	r.srv.beforeList = func(ctx context.Context) {
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) && r.startedCount("q5") == 0 {
			time.Sleep(5 * time.Millisecond)
		}
	}
	if err := r.rewindTo("q2"); err != nil {
		t.Fatal(err)
	}
	r.mustUntil("reload", func() bool { r.srv.mu.Lock(); defer r.srv.mu.Unlock(); return len(r.srv.listed) >= 1 })
	time.Sleep(200 * time.Millisecond)
	r.srv.finishRunning("completed")
	ok := r.waitUntil("q6 done", 5*time.Second, func() bool {
		return r.startedCount("q6") == 1 && r.status() == pb.HostStatus_HOST_STATUS_DONE && r.queueLen() == 0
	})
	time.Sleep(300 * time.Millisecond)
	t.Log(r.report(t))
	if !ok {
		t.Fatalf("drain did not finish: %s", r.report(t))
	}
	t.Logf("q1 %d q5 %d q6 %d", r.countText("q1"), r.countText("q5"), r.countText("q6"))
	for _, s := range []string{"A:q1", "A:q5", "A:q6"} {
		if n := r.countText(s); n != 1 {
			t.Errorf("%s shown %d times", s, n)
		}
	}
}
