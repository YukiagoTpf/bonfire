package claude

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

// Fixtures come from real Claude Code 2.1.325 sessions (see testdata/README.md). Ids the
// client mints are rewritten so a deterministic id source lines up with them:
// session id = uuidN(1), the client's user messages = uuidN(2), uuidN(3)..., control
// requests = req-1, req-2...

func uuidN(n int) string { return fmt.Sprintf("00000000-0000-4000-8000-%012d", n) }

const fixtureSession = "00000000-0000-4000-8000-000000000001"

// seqIDs returns an id source yielding uuidN(1), uuidN(2), ...
func seqIDs() func() string {
	var mu sync.Mutex
	n := 0
	return func() string {
		mu.Lock()
		defer mu.Unlock()
		n++
		return uuidN(n)
	}
}

func newTestAdapter() *Adapter {
	return NewWithOptions(Options{NewID: seqIDs(), HandshakeTimeout: 3 * time.Second})
}

func load(t testing.TB, name string) []runtimetest.RecordingEntry {
	t.Helper()
	es, err := runtimetest.LoadRecording(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("load %s: %v", name, err)
	}
	// These recordings predate the startup get_settings query. Replay a
	// separate, trimmed CLI response at that point and advance later client IDs.
	for i, e := range es {
		if e.Dir != "in" || !strings.Contains(e.Line, `"request_id":"req-1"`) {
			continue
		}
		for j := i + 1; j < len(es); j++ {
			es[j].Line = recordedControlID.ReplaceAllStringFunc(es[j].Line, func(id string) string {
				n, _ := strconv.Atoi(strings.TrimPrefix(id, `"request_id":"req-`))
				return fmt.Sprintf(`"request_id":"req-%d`, n+1)
			})
		}
		startup := []runtimetest.RecordingEntry{
			{T: e.T, Dir: "out", Line: `{"type":"control_request","request_id":"req-2","request":{"subtype":"get_settings"}}`},
			{T: e.T, Dir: "in", Line: `{"type":"control_response","response":{"subtype":"success","request_id":"req-2","response":{"applied":{"effort":"medium"}}}}`},
		}
		return append(append(es[:i+1:i+1], startup...), es[i+1:]...)
	}
	return es
}

var recordedControlID = regexp.MustCompile(`"request_id":"req-[0-9]+`)

func decode(e runtimetest.RecordingEntry) map[string]any {
	var m map[string]any
	_ = json.Unmarshal([]byte(e.Line), &m)
	return m
}

// isUserWrite reports a client user message in a recording.
func isUserWrite(e runtimetest.RecordingEntry) bool {
	return e.Dir == "out" && decode(e)["type"] == "user"
}

func isControlResponseWrite(e runtimetest.RecordingEntry) bool {
	return e.Dir == "out" && decode(e)["type"] == "control_response"
}

func without(es []runtimetest.RecordingEntry, drop func(runtimetest.RecordingEntry) bool) []runtimetest.RecordingEntry {
	var out []runtimetest.RecordingEntry
	for _, e := range es {
		if !drop(e) {
			out = append(out, e)
		}
	}
	return out
}

// initEntries is the handshake part of a recording: everything up to and including
// the answer to req-2 (get_settings).
func initEntries(t testing.TB) []runtimetest.RecordingEntry {
	es := load(t, "basic_turn.jsonl")
	for i, e := range es {
		if e.Dir == "in" && strings.Contains(e.Line, `"request_id":"req-2"`) {
			return es[:i+1]
		}
	}
	t.Fatal("no settings answer in basic_turn.jsonl")
	return nil
}

// cut splits entries at the first one matching pred (that entry goes to the first half).
func cut(es []runtimetest.RecordingEntry, pred func(runtimetest.RecordingEntry) bool) (first, rest []runtimetest.RecordingEntry) {
	for i, e := range es {
		if pred(e) {
			return es[:i+1], es[i+1:]
		}
	}
	return es, nil
}

func pushIn(tr *runtimetest.ReplayTransport, es []runtimetest.RecordingEntry) {
	for _, e := range es {
		if e.Dir == "in" {
			tr.PushStdoutLine(e.Line)
		}
	}
}

// responder answers the adapter's control requests on a manual transport, echoing its
// request id, the way the CLI does.
func responder(answers map[string]func(req map[string]any) []string) func(p []byte, tr *runtimetest.ReplayTransport) {
	return func(p []byte, tr *runtimetest.ReplayTransport) {
		var m map[string]any
		if json.Unmarshal(p, &m) != nil || m["type"] != "control_request" {
			return
		}
		req, _ := m["request"].(map[string]any)
		fn := answers[fmt.Sprint(req["subtype"])]
		if fn == nil && req["subtype"] == "get_settings" {
			fn = success(`{}`)
		}
		if fn == nil {
			return
		}
		for _, l := range fn(m) {
			tr.PushStdoutLine(strings.ReplaceAll(l, "$ID", fmt.Sprint(m["request_id"])))
		}
	}
}

func success(body string) func(map[string]any) []string {
	return func(map[string]any) []string {
		return []string{`{"type":"control_response","response":{"subtype":"success","request_id":"$ID","response":` + body + `}}`}
	}
}

// initAnswer is a trimmed initialize answer with the fields the adapter reads.
const initAnswer = `{"claude_code_version":"2.1.325","current_permission_mode":"default","models":[{"value":"default","displayName":"Default","resolvedModel":"claude-opus-5-5","supportedEffortLevels":["low","medium","high","xhigh","max"]},{"value":"claude-haiku-5-5[1m]","displayName":"Haiku","resolvedModel":"claude-haiku-5-5[1m]","supportedEffortLevels":["low","medium","high"]}],"commands":[{"name":"compact","description":"Clear conversation history but keep a summary"},{"name":"spike-cmd","description":"Spike test command (project)"}]}`

func manualScenario(extra map[string]func(map[string]any) []string) runtimetest.Scenario {
	tr := runtimetest.NewManualTransport()
	answers := map[string]func(map[string]any) []string{"initialize": success(initAnswer)}
	for k, v := range extra {
		answers[k] = v
	}
	tr.SetOnWrite(responder(answers))
	return runtimetest.Scenario{Transport: tr}
}

func defaultReq() runtime.OpenReq {
	return runtime.OpenReq{
		SessionKey: "test-session",
		Cwd:        "/home/me/project",
		Launcher:   runtime.LauncherConfig{Name: "claude", Agent: runtime.KindClaude, Command: []string{"claude"}},
	}
}

// openOn opens a runner over tr with a fresh test adapter.
func openOn(t *testing.T, tr *runtimetest.ReplayTransport, req runtime.OpenReq) (*Adapter, *runtimetest.FakeHost, runtime.Runner) {
	t.Helper()
	ad := newTestAdapter()
	host := runtimetest.NewFakeHost(t)
	host.OnSpawn = func(context.Context, string, runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "holder-test"}, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	r, err := ad.Open(ctx, host, req)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = tr.Detach() })
	return ad, host, r
}

func ctx5(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func until[T runtime.Event](t *testing.T, ctx context.Context, r runtime.Runner, pred func(T) bool) []runtime.Event {
	t.Helper()
	return runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
		e, ok := ev.(T)
		return ok && (pred == nil || pred(e))
	})
}

func find[T runtime.Event](evs []runtime.Event) []T {
	var out []T
	for _, ev := range evs {
		if e, ok := ev.(T); ok {
			out = append(out, e)
		}
	}
	return out
}
