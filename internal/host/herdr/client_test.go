package herdr

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"
)

// fakeHerdr serves the herdr line protocol on a unix socket.
type fakeHerdr struct {
	t    *testing.T
	path string
	mu   sync.Mutex
	// method -> handler returning a result object or an *Error.
	handlers map[string]func(params json.RawMessage) (any, error)
	requests []request
	// Pushed to subscribers after the ack.
	events chan string
}

func newFake(t *testing.T) *fakeHerdr {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("unix sockets only")
	}
	dir, err := os.MkdirTemp("", "hd") // short: macOS limits socket paths to 104 bytes
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	f := &fakeHerdr{t: t, path: filepath.Join(dir, "h.sock"), handlers: map[string]func(json.RawMessage) (any, error){}, events: make(chan string, 16)}
	ln, err := net.Listen("unix", f.path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go f.serve(c)
		}
	}()
	return f
}

func (f *fakeHerdr) handle(method string, h func(json.RawMessage) (any, error)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.handlers[method] = h
}

func (f *fakeHerdr) serve(c net.Conn) {
	defer c.Close()
	line, err := bufio.NewReader(c).ReadBytes('\n')
	if err != nil {
		return
	}
	var req struct {
		ID     string          `json:"id"`
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}
	if err := json.Unmarshal(line, &req); err != nil {
		f.t.Errorf("bad request line %q", line)
		return
	}
	f.mu.Lock()
	f.requests = append(f.requests, request{ID: req.ID, Method: req.Method, Params: req.Params})
	h := f.handlers[req.Method]
	f.mu.Unlock()

	reply := map[string]any{"id": req.ID}
	switch {
	case req.Method == "events.subscribe":
		reply["result"] = map[string]any{"type": "subscription_started"}
	case h == nil:
		reply["error"] = map[string]any{"code": "invalid_request", "message": "unknown variant " + req.Method}
	default:
		res, err := h(req.Params)
		var he *Error
		if errors.As(err, &he) {
			reply["error"] = map[string]any{"code": he.Code, "message": he.Message}
		} else {
			reply["result"] = res
		}
	}
	out, _ := json.Marshal(reply)
	c.Write(append(out, '\n'))
	if req.Method == "events.subscribe" {
		for ev := range f.events {
			if _, err := c.Write([]byte(ev + "\n")); err != nil {
				return
			}
		}
	}
}

func (f *fakeHerdr) lastParams(method string) map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := len(f.requests) - 1; i >= 0; i-- {
		if f.requests[i].Method == method {
			var m map[string]any
			json.Unmarshal(f.requests[i].Params.(json.RawMessage), &m)
			return m
		}
	}
	return nil
}

func TestSnapshotDecodes(t *testing.T) {
	f := newFake(t)
	f.handle("session.snapshot", func(json.RawMessage) (any, error) {
		return json.RawMessage(`{"type":"session_snapshot","snapshot":{"version":"0.9.5","protocol":22,
			"focused_pane_id":"w1:p1",
			"panes":[{"pane_id":"w1:p2","workspace_id":"w1","tab_id":"w1:t2","agent":"claude","agent_status":"blocked",
				"agent_session":{"source":"herdr:claude","agent":"claude","kind":"id","value":"3f2a"},"cwd":"/home/me/proj"}],
			"agents":[{"pane_id":"w1:p2","agent":"claude","agent_status":"blocked","state_change_seq":7,"completion_seq":2}],
			"workspaces":[{"workspace_id":"w1","label":"proj","number":1}],
			"unknown_field":true}}`), nil
	})
	c := New(f.path)
	s, err := c.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if s.Protocol != 22 || len(s.Panes) != 1 || s.Panes[0].AgentSession.Value != "3f2a" || s.Agents[0].StateChangeSeq != 7 {
		t.Fatalf("unexpected snapshot %+v", s)
	}
	if runtime.GOOS == "linux" || runtime.GOOS == "darwin" {
		again, err := c.Snapshot(context.Background())
		if err != nil || s.ServerIdentity == "" || again.ServerIdentity != s.ServerIdentity {
			t.Fatalf("server identity was unavailable or changed between snapshots: %v", err)
		}
	}
}

func TestErrorReply(t *testing.T) {
	f := newFake(t)
	f.handle("pane.get", func(json.RawMessage) (any, error) {
		return nil, &Error{Code: "pane_not_found", Message: "pane w9:p9 not found"}
	})
	_, err := New(f.path).PaneGet(context.Background(), "w9:p9")
	if !IsCode(err, "pane_not_found") {
		t.Fatalf("got %v, want pane_not_found", err)
	}
}

func TestParamsAreExplicit(t *testing.T) {
	f := newFake(t)
	f.handle("tab.create", func(json.RawMessage) (any, error) {
		return map[string]any{"type": "tab_created", "tab": map[string]any{"tab_id": "w1:t3"}, "root_pane": map[string]any{"pane_id": "w1:p5"}}, nil
	})
	f.handle("pane.send_input", func(json.RawMessage) (any, error) { return map[string]any{"type": "ok"}, nil })
	c := New(f.path)
	ctx := context.Background()

	created, err := c.TabCreate(ctx, TabCreate{WorkspaceID: "w1", Cwd: "/home/me/proj"})
	if err != nil || created.RootPane.PaneID != "w1:p5" {
		t.Fatalf("tab.create: %+v, %v", created, err)
	}
	// focus must be sent as false, never left to herdr's default.
	if p := f.lastParams("tab.create"); p["focus"] != false {
		t.Fatalf("tab.create params %v: focus not explicit", p)
	}
	if err := c.SendInput(ctx, "w1:p5", "claude", []string{"enter"}); err != nil {
		t.Fatal(err)
	}
	if p := f.lastParams("pane.send_input"); p["pane_id"] != "w1:p5" || p["keys"] == nil {
		t.Fatalf("send_input params %v", p)
	}
	f.handle("pane.focus", func(json.RawMessage) (any, error) {
		return map[string]any{"type": "pane_info", "pane": map[string]any{"pane_id": "w1:p5", "focused": true}}, nil
	})
	if err := c.PaneFocus(ctx, "w1:p5"); err != nil {
		t.Fatal(err)
	}
	if p := f.lastParams("pane.focus"); p["pane_id"] != "w1:p5" {
		t.Fatalf("pane.focus params %v", p)
	}
}

func TestSubscribeDeliversEventsAndStopsOnLoss(t *testing.T) {
	f := newFake(t)
	f.events <- `{"event":"pane_created","data":{"type":"pane_created","pane":{"pane_id":"w2:p1"}}}`
	f.events <- `{"event":"pane.agent_status_changed","data":{"pane_id":"w1:p2","agent_status":"done"}}`
	f.events <- `{"event":"events_lost","data":{}}`

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	s, err := New(f.path).Subscribe(ctx, []Subscription{{Type: "pane.created"}, {Type: "pane.agent_status_changed", PaneID: "w1:p2"}})
	if err != nil {
		t.Fatal(err)
	}
	var panes []string
	for ev := range s.Events() {
		panes = append(panes, ev.PaneID())
	}
	if len(panes) != 2 || panes[0] != "w2:p1" || panes[1] != "w1:p2" {
		t.Fatalf("events for panes %v", panes)
	}
	if !errors.Is(s.Err(), ErrEventsLost) {
		t.Fatalf("stream ended with %v, want ErrEventsLost", s.Err())
	}
}

func TestSubscribeStopsOnCancel(t *testing.T) {
	f := newFake(t)
	ctx, cancel := context.WithCancel(context.Background())
	s, err := New(f.path).Subscribe(ctx, []Subscription{{Type: "pane.created"}})
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	select {
	case <-s.done:
	case <-time.After(2 * time.Second):
		t.Fatal("stream did not stop after cancel")
	}
	if !errors.Is(s.Err(), context.Canceled) {
		t.Fatalf("got %v, want context.Canceled", s.Err())
	}
}

// TestLive runs read-only calls against the real local herdr.
// Enable with BONFIRE_HERDR_LIVE=1.
func TestLive(t *testing.T) {
	if os.Getenv("BONFIRE_HERDR_LIVE") == "" {
		t.Skip("set BONFIRE_HERDR_LIVE=1 to run against the local herdr")
	}
	path, err := DefaultSocketPath()
	if err != nil {
		t.Fatal(err)
	}
	c := New(path)
	ctx := context.Background()
	pong, err := c.Ping(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("herdr %s protocol %d", pong.Version, pong.Protocol)
	start := time.Now()
	snap, err := c.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("snapshot in %v: %d workspaces, %d panes, %d agents", time.Since(start), len(snap.Workspaces), len(snap.Panes), len(snap.Agents))
	if len(snap.Panes) > 0 {
		p := snap.Panes[0].PaneID
		if _, err := c.ProcessInfo(ctx, p); err != nil {
			t.Fatal(err)
		}
		if _, err := c.Read(ctx, ReadRequest{PaneID: p, Source: SourceVisible, Format: FormatANSI}); err != nil {
			t.Fatal(err)
		}
	}
	sctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	s, err := c.Subscribe(sctx, []Subscription{{Type: "pane.created"}})
	if err != nil {
		t.Fatal(err)
	}
	for range s.Events() {
	}
}
