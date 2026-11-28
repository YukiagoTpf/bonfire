package claude

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/holder/client"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

// Writes behind a backlog of output: the holder client reads on for a write's answer
// while the adapter holds emitMu across the Write and the read loop waits for it.

const floodClaudeEnv = "BONFIRE_TEST_FLOOD_CLAUDE"

// TestFloodClaudeAgent is the agent the holder runs in the backlog tests: it answers
// every control_request at once; on the first user line it starts the turn, then prints
// about 40 MiB of unparsed lines while it keeps reading its input.
func TestFloodClaudeAgent(t *testing.T) {
	if os.Getenv(floodClaudeEnv) != "1" {
		t.Skip("run by the holder as a fake Claude Code")
	}
	var mu sync.Mutex
	out := bufio.NewWriterSize(os.Stdout, 1<<16)
	emit := func(s string) {
		mu.Lock()
		_, _ = out.WriteString(s + "\n")
		_ = out.Flush()
		mu.Unlock()
	}
	in := bufio.NewReaderSize(os.Stdin, 1<<20)
	flooding := false
	for {
		line, err := in.ReadBytes('\n')
		if err != nil {
			os.Exit(0)
		}
		var m struct {
			Type      string `json:"type"`
			RequestID string `json:"request_id"`
			UUID      string `json:"uuid"`
		}
		_ = json.Unmarshal(line, &m)
		switch m.Type {
		case "control_request":
			body := `{}`
			if strings.Contains(string(line), `"initialize"`) {
				body = initAnswer
			}
			emit(fmt.Sprintf(`{"type":"control_response","response":{"subtype":"success","request_id":%q,"response":%s}}`, m.RequestID, body))
		case "user":
			if flooding {
				continue
			}
			flooding = true
			emit(fmt.Sprintf(`{"type":"command_lifecycle","command_uuid":%q,"state":"started"}`, m.UUID))
			emit(`{"type":"system","subtype":"init","session_id":"` + fixtureSession + `","model":"claude-haiku-5-5"}`)
			go func() {
				junk := strings.Repeat("x", 8<<10)
				for range 5000 {
					emit(junk) // one RawEvent each
				}
			}()
		}
	}
}

// backlogged opens a session on a flooding agent and lets the output back up: nobody
// reads Events, so the read loop blocks in deliver holding emitMu, and the holder
// client's frame queue fills to its bound.
func backlogged(t *testing.T, ctx context.Context) runtime.Runner {
	t.Helper()
	old := interruptWait
	interruptWait = 200 * time.Millisecond
	t.Cleanup(func() { interruptWait = old })
	ht, id := startTestHolder(t, ctx, "TestFloodClaudeAgent", floodClaudeEnv, 0)
	host := runtimetest.NewFakeHost(t)
	host.OnSpawn = func(context.Context, string, runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: ht, HolderID: id}, nil
	}
	r, err := newTestAdapter().Open(ctx, host, defaultReq())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close(context.Background(), true) })
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "go"}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(3 * time.Second)
	return r
}

// runBehindBacklog runs op while the output is backed up, starts reading Events once op
// waits for emitMu, and checks that op returns and the events keep flowing.
func runBehindBacklog(t *testing.T, ctx context.Context, r runtime.Runner, op func(context.Context) error) {
	t.Helper()
	// Generous: Interrupt returns once the CLI's reply, behind the whole flood, is read
	// (about 5 s under -race on a laptop, 15 s on a CI runner); a deadlock runs into this bound.
	octx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	type res struct {
		err error
		d   time.Duration
	}
	done := make(chan res, 1)
	go func() {
		start := time.Now()
		err := op(octx)
		done <- res{err, time.Since(start)}
	}()
	time.Sleep(200 * time.Millisecond) // op now waits for emitMu
	var raws atomic.Int64
	go func() {
		for ev := range r.Events() {
			if _, ok := ev.(runtime.RawEvent); ok {
				raws.Add(1)
			}
		}
	}()
	out := <-done
	t.Logf("returned %v after %v; %d raw events by then", out.err, out.d, raws.Load())
	if out.err != nil {
		t.Errorf("call behind a backlog of output: %v after %v", out.err, out.d)
	}
	// The whole flood (5000 lines) is delivered: the read loop did not stall. A stall is
	// no new event for stallAfter; a slow machine (about 100 events/s on a CI runner
	// under -race, ten times slower than a laptop) still makes progress.
	const stallAfter = 15 * time.Second
	last, lastAt := raws.Load(), time.Now()
	for n := last; n < 5000; n = raws.Load() {
		if n != last {
			last, lastAt = n, time.Now()
		} else if time.Since(lastAt) > stallAfter {
			t.Fatalf("event stream stalled at %d of 5000 raw events (none for %v)", n, stallAfter)
		}
		select {
		case <-ctx.Done():
			t.Fatalf("event stream at %d of 5000 raw events when the test ran out of time", n)
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// Interrupt holds emitMu across a holder Write that waits for write_accepted; the
// answer lies behind more output than the client's usual frame bound.
func TestR4InterruptDeadlockBehindFullFrameQueue(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()
	r := backlogged(t, ctx)
	runBehindBacklog(t, ctx, r, func(ctx context.Context) error {
		_, err := r.Interrupt(ctx)
		return err
	})
}

// Same for a steer: Send holds emitMu across its Write.
func TestR4SteerDeadlockBehindFullFrameQueue(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()
	r := backlogged(t, ctx)
	runBehindBacklog(t, ctx, r, func(ctx context.Context) error {
		_, err := r.Send(ctx, runtime.TurnInput{Text: "steer", When: runtime.WhenSteer})
		return err
	})
}

// answerLost passes every write on, but while armed reports the holder client's
// ErrAnswerBehindOutput: the input reached the CLI though the caller saw an error.
type answerLost struct {
	*runtimetest.ReplayTransport
	armed atomic.Bool
}

func (a *answerLost) Write(ctx context.Context, p []byte) error {
	if err := a.ReplayTransport.Write(ctx, p); err != nil {
		return err
	}
	if a.armed.CompareAndSwap(true, false) {
		return client.ErrAnswerBehindOutput
	}
	return nil
}

// lastWritten returns the last line written with the given "type" and a field of it.
func lastWritten(t *testing.T, tr *runtimetest.ReplayTransport, typ, field string) string {
	t.Helper()
	lines := tr.WriteLines()
	for i := len(lines) - 1; i >= 0; i-- {
		var m map[string]any
		if json.Unmarshal([]byte(lines[i]), &m) == nil && m["type"] == typ {
			return fmt.Sprint(m[field])
		}
	}
	t.Fatalf("no %s line written", typ)
	return ""
}

// A write whose answer was lost behind output (result unknown) fails like any write,
// but the CLI did take it: the replies that follow are handled and nothing is stuck.
func TestWriteAnswerLostThenRepliesArrive(t *testing.T) {
	ctx := ctx5(t)
	al := &answerLost{ReplayTransport: manualScenario(nil).Transport}
	r := openTransport(t, al)
	tr := al.ReplayTransport

	// Send: rolled back, then the CLI runs the message anyway.
	al.armed.Store(true)
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "hello"}); !errors.Is(err, client.ErrAnswerBehindOutput) {
		t.Fatalf("Send with its answer lost: %v", err)
	}
	if ok, why := r.CanIdleRelease(); !ok {
		t.Errorf("CanIdleRelease after a failed Send: false (%s)", why)
	}
	uuid := lastWritten(t, tr, "user", "uuid")
	tr.PushStdoutLine(lifecycle(uuid, "started"))
	tr.PushStdoutLine(initLine)
	tr.PushStdoutLine(`{"type":"user","isReplay":true,"uuid":"` + uuid + `","message":{"role":"user","content":"hello"}}`)
	st := find[runtime.TurnStartedEvent](until[runtime.TurnStartedEvent](t, ctx, r, nil))[0]
	if st.Prompt != "hello" {
		t.Errorf("turn of the message the CLI took: prompt %q", st.Prompt)
	}

	// Respond: the card stays open for another try, and closes once the tool runs.
	tr.PushStdoutLine(`{"type":"assistant","message":{"id":"msg_1","role":"assistant","model":"claude-haiku-5-5","content":[{"type":"tool_use","id":"toolu_1","name":"Bash","input":{"command":"ls"}}]}}`)
	tr.PushStdoutLine(`{"type":"control_request","request_id":"cr-1","request":{"subtype":"can_use_tool","tool_name":"Bash","input":{"command":"ls"},"tool_use_id":"toolu_1"}}`)
	op := find[runtime.InteractionOpenedEvent](until[runtime.InteractionOpenedEvent](t, ctx, r, nil))[0]
	al.armed.Store(true)
	allow := runtime.Resolution{Kind: runtime.InteractionPermission, Permission: &runtime.PermissionDecision{OptionID: optAllow}}
	if err := r.Respond(ctx, op.ID, allow); !errors.Is(err, client.ErrAnswerBehindOutput) {
		t.Fatalf("Respond with its answer lost: %v", err)
	}
	tr.PushStdoutLine(`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"a.txt"}]}}`)
	closed := find[runtime.InteractionClosedEvent](until[runtime.InteractionClosedEvent](t, ctx, r, nil))[0]
	if closed.ID != op.ID || closed.Reason != runtime.IxResolved {
		t.Errorf("card after the tool ran: %+v", closed)
	}

	// Interrupt: fails at once; the CLI's reply to the request comes later and is dropped.
	al.armed.Store(true)
	ictx, icancel := context.WithTimeout(ctx, time.Second)
	defer icancel()
	if _, err := r.Interrupt(ictx); !errors.Is(err, client.ErrAnswerBehindOutput) {
		t.Fatalf("Interrupt with its answer lost: %v", err)
	}
	req := lastWritten(t, tr, "control_request", "request_id")
	tr.PushStdoutLine(`{"type":"control_response","response":{"subtype":"success","request_id":"` + req + `","response":{}}}`)
	tr.PushStdoutLine(resultLine)
	until[runtime.TurnEndedEvent](t, ctx, r, nil)
	seq := tr.PushStdoutLine(lifecycle(uuid, "completed"))
	until[runtime.CheckpointEvent](t, ctx, r, func(c runtime.CheckpointEvent) bool { return c.State.LastSeq >= seq })
	if ok, why := r.CanIdleRelease(); !ok {
		t.Errorf("CanIdleRelease once the CLI finished: false (%s)", why)
	}

	// Idle again: the next message opens a turn of its own.
	res := send(t, ctx, r, runtime.TurnInput{Text: "next"})
	tr.PushStdoutLine(lifecycle(res.MessageID, "started"))
	tr.PushStdoutLine(initLine)
	st = find[runtime.TurnStartedEvent](until[runtime.TurnStartedEvent](t, ctx, r, nil))[0]
	if st.AgentInitiated || st.Trigger != runtime.TriggerUser || st.Prompt != "next" || st.NativeAnchor != res.MessageID {
		t.Errorf("next turn: %+v (want the user's turn for %s)", st, res.MessageID)
	}
	tr.PushStdoutLine(resultLine)
	until[runtime.TurnEndedEvent](t, ctx, r, nil)
}
