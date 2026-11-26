package pi

// Round-14 review repros (59e7819). Each TestR14* fails on 59e7819;
// TestCtl14* are passing controls.

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	holderclient "github.com/YukiagoTpf/bonfire/internal/holder/client"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

// gateCtx is a live context whose first Err call blocks until open is closed.
// writeTracked calls ctx.Err between taking its command id and taking writeMu:
// the gate holds a writer exactly in the window where, in production, the
// scheduler can let another writer through first.
type gateCtx struct {
	context.Context
	once    sync.Once
	entered chan struct{}
	open    chan struct{}
}

func newGateCtx() *gateCtx {
	return &gateCtx{Context: context.Background(), entered: make(chan struct{}), open: make(chan struct{})}
}

func (g *gateCtx) Err() error {
	first := false
	g.once.Do(func() { first = true })
	if first {
		close(g.entered)
		<-g.open
	}
	return g.Context.Err()
}

func writtenOf(tr *runtimetest.ReplayTransport, typ string) []string {
	var ids []string
	for _, w := range tr.Writes() {
		var cmd map[string]any
		if json.Unmarshal(w, &cmd) == nil && cmd["type"] == typ {
			id, _ := cmd["id"].(string)
			ids = append(ids, id)
		}
	}
	return ids
}

// R14-1: command ids are not write order. call() (get_commands, get_state,
// set_model, ...) takes its id under r.mu only, outside frameMu and writeMu;
// writeTracked takes its id under frameMu and only then waits for writeMu. So
// the user's Interrupt clear can get id N, a concurrent Commands() id N+1, and
// Commands' bytes reach Pi first. Pi answers get_commands, then reads the clear
// and answers it (with its queue_update first). The clear's write ended with
// ErrAnswerBehindOutput (kept). The read loop, blocked on frameMu during the
// clear's write, then reads get_commands' answer: dropUnreadKeptClears sees
// N < N+1 and rolls the clear back as "never read". Pi's queue_update for the
// clear then reads as a take, and the clear's own answer finds nothing:
// c-steer, which the user cancelled and Pi dropped, is reported started.
func TestR14CallOvertakesKeptClearReportsCancelledSteerStarted(t *testing.T) {
	got, seq := r14Overtake(t, true, false)
	if len(got) != 1 || got[0] != string(runtime.QueueCancelled) {
		t.Fatalf("c-steer outcomes %v, want [cancelled]: Pi cleared it (%s)", got, seq)
	}
}

// Control: same interleaving without the overtaking call: cancelled.
func TestCtl14KeptClearNoOvertakeCancels(t *testing.T) {
	got, seq := r14Overtake(t, false, false)
	if len(got) != 1 || got[0] != string(runtime.QueueCancelled) {
		t.Fatalf("c-steer outcomes %v, want [cancelled] (%s)", got, seq)
	}
}

func r14Overtake(t *testing.T, overtake, unmark bool) ([]string, string) {
	file := newSessionFile(t)
	p := &r13Pi{t: t, file: file}
	r, tr, _, evs := r13Run(t, p)
	if _, err := r.Send(context.Background(), runtime.TurnInput{Text: "and the tests", ClientMsgID: "c-steer", When: runtime.WhenSteer}); err != nil {
		t.Fatal(err)
	}
	waitForState(t, r, func(st adapterState) bool { return len(st.Queue) == 1 && st.Queue[0].Bound })
	tr.SetWriteResult(func(b []byte) (bool, error) {
		var cmd map[string]any
		if json.Unmarshal(b, &cmd) == nil && cmd["type"] == cmdClearQueue {
			return true, holderclient.ErrAnswerBehindOutput // Pi has it
		}
		return true, nil
	})
	g := newGateCtx()
	go func() { _, _ = r.Interrupt(g) }()
	<-g.entered // the clear has its id; it waits for writeMu
	if unmark {
		rr := r.(*Runner)
		rr.mu.Lock()
		rr.userCancelled = nil
		rr.mu.Unlock()
	}
	if overtake {
		done := make(chan struct{})
		go func() { defer close(done); _, _ = r.Commands(context.Background()) }()
		var cid string
		for end := time.Now().Add(2 * time.Second); cid == ""; time.Sleep(2 * time.Millisecond) {
			if ids := writtenOf(tr, cmdGetCommands); len(ids) > 0 {
				cid = ids[0]
			}
			if time.Now().After(end) {
				t.Fatal("get_commands never written")
			}
		}
		// Pi answers get_commands at once (synchronous); the read loop is held on
		// frameMu by the clear's write.
		tr.PushStdoutLine(resp(cmdGetCommands, cid, `{"commands":[]}`))
		defer func() { <-done }()
	}
	close(g.open)
	var clearID string
	for end := time.Now().Add(2 * time.Second); clearID == ""; time.Sleep(2 * time.Millisecond) {
		p.mu.Lock()
		if len(p.clears) > 0 {
			clearID = p.clears[0]
		}
		p.mu.Unlock()
		if time.Now().After(end) {
			t.Fatal("clear never written")
		}
	}
	// Pi read the clear after get_commands: queue_update, then its answer.
	tr.PushStdoutLine(queueUpdate(nil))
	tr.PushStdoutLine(resp(cmdClearQueue, clearID, `{"steering":["and the tests"],"followUp":[]}`))
	time.Sleep(400 * time.Millisecond)
	out, seq := r9Outcomes(evs.all())
	return out["c-steer"], seq
}

// R14-2: the kept clock restarts on every frame read. A kept prompt Pi never
// read (the holder refused it once ctx had ended) on an idle session never
// expires while anything at all comes in at least once per keptWait: an
// extension's status line, Pi's stderr. No turn is running, so no turn end
// bounds it: the runner stays busy and every next Send is ErrTurnBusy for as
// long as the trickle lasts (here keptWait is 100ms and a status line comes
// every 60ms for 1.5s; in production keptWait is 10s, so one line per 10s is
// enough).
func TestR14ChattyIdleStreamKeepsKeptPromptForever(t *testing.T) {
	stuck, err := r14Chatty(t, 60*time.Millisecond)
	if stuck {
		t.Fatalf("kept prompt Pi never read still keeps the runner busy after 15x keptWait of a trickle; next Send: %v", err)
	}
}

// Control: no trickle: the kept prompt expires and the next Send goes through.
func TestCtl14QuietIdleStreamExpiresKeptPrompt(t *testing.T) {
	stuck, err := r14Chatty(t, 0)
	if stuck {
		t.Fatalf("still busy without any frame: %v", err)
	}
}

func r14Chatty(t *testing.T, every time.Duration) (bool, error) {
	file := newSessionFile(t)
	r, tr := v4Runner(t, file, nil)
	drainEvents(r.Events(), 50*time.Millisecond)
	setKeptWait(r, 100*time.Millisecond)
	tr.SetWriteResult(func(b []byte) (bool, error) {
		var cmd map[string]any
		if json.Unmarshal(b, &cmd) == nil && cmd["type"] == cmdPrompt && cmd["message"] == "lost" {
			return false, context.DeadlineExceeded // refused once ctx had ended
		}
		return true, nil
	})
	if _, err := r.Send(context.Background(), runtime.TurnInput{Text: "lost", ClientMsgID: "c-lost"}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("send err = %v", err)
	}
	tr.SetWriteResult(nil)
	go drainEvents(r.Events(), 3*time.Second)
	stop := time.Now().Add(1500 * time.Millisecond)
	for time.Now().Before(stop) {
		if every > 0 {
			tr.PushStdoutLine(`{"type":"extension_ui_request","id":"s1","method":"setStatus","statusKey":"clock","statusText":"tick"}`)
			time.Sleep(every)
		} else {
			time.Sleep(20 * time.Millisecond)
		}
	}
	_, err := r.Send(context.Background(), runtime.TurnInput{Text: "next", ClientMsgID: "c-next"})
	return errors.Is(err, runtime.ErrTurnBusy), err
}
