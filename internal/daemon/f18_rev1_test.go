package daemon

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/agent/codex"
	"github.com/YukiagoTpf/bonfire/internal/host/herdr"
	"github.com/YukiagoTpf/bonfire/internal/hub"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

type rev1Herdr struct {
	*fakeHost
	stream             chan herdr.Event
	fail               bool
	processUnavailable string
}

func (h *rev1Herdr) ProcessInfo(ctx context.Context, pane string) (*herdr.ProcessInfo, error) {
	if pane == h.processUnavailable {
		return nil, errors.New("pane process unavailable")
	}
	return h.fakeHost.ProcessInfo(ctx, pane)
}

func (h *rev1Herdr) Snapshot(ctx context.Context) (*herdr.Snapshot, error) {
	h.mu.Lock()
	fail := h.fail
	h.mu.Unlock()
	if fail {
		return nil, context.DeadlineExceeded
	}
	return h.fakeHost.Snapshot(ctx)
}

func (h *rev1Herdr) Watch(context.Context, []herdr.Subscription) (<-chan herdr.Event, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.stream, nil
}

func (h *rev1Herdr) claims(ids ...string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.snap.Panes = nil
	for i, id := range ids {
		pane := []string{"w1:p1", "w1:p2"}[i]
		h.snap.Panes = append(h.snap.Panes, herdr.Pane{PaneID: pane, Agent: "codex", Cwd: "/home/me/project",
			AgentStatus: herdr.StatusWorking, AgentSession: codexSessionHint(id)})
	}
}

func (h *rev1Herdr) instance(id string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.snap.ServerIdentity = id
}

type rev1Rig struct {
	store *hub.Store
	hub   *hub.Hub
	dev   *hub.Device
	link  *protocol.Conn
	host  *rev1Herdr
	env   *Env
}

func newRev1Rig(t *testing.T, log *slog.Logger) *rev1Rig {
	t.Helper()
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	store, err := hub.OpenStore(filepath.Join(t.TempDir(), "hub.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	quiet := slog.New(slog.DiscardHandler)
	h, err := hub.New(store, quiet)
	if err != nil {
		t.Fatal(err)
	}
	code, err := store.CreatePairCode(pb.DeviceRole_DEVICE_ROLE_MACHINE, "machine", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	dev, _, err := store.RedeemPairCode(code, "test")
	if err != nil {
		t.Fatal(err)
	}
	host := &rev1Herdr{fakeHost: newFakeHost(), stream: make(chan herdr.Event)}
	ad := &codex.Adapter{Home: defaultCodexRollouts(t, "/home/me/project", "w", "x", "y", "z")}
	env := NewEnv("native", host, []agent.Adapter{ad}, log)
	r := &rev1Rig{store: store, hub: h, dev: dev, host: host, env: env}
	r.connect(t)
	return r
}

func (r *rev1Rig) connect(t *testing.T) {
	t.Helper()
	a, b := protocol.Pipe()
	ctx, cancel := context.WithCancel(t.Context())
	quiet := slog.New(slog.DiscardHandler)
	link := protocol.NewConn(b, &wireClient{}, quiet)
	hubDone, linkDone := make(chan struct{}), make(chan struct{})
	go func() { defer close(hubDone); _ = r.hub.ServeDaemon(ctx, a, r.dev) }()
	go func() { defer close(linkDone); _ = link.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-linkDone; <-hubDone })
	reply, err := link.Call(ctx, &pb.Envelope{Body: &pb.Envelope_DaemonHello{DaemonHello: &pb.DaemonHello{
		ProtocolVersion: protocol.Version, Envs: []*pb.EnvInfo{r.env.Info()},
	}}})
	if err != nil || reply.GetDaemonWelcome() == nil {
		t.Fatalf("daemon hello: %v, %v", reply, err)
	}
	r.link, r.env.uplink = link, link
}

func (r *rev1Rig) flush(t *testing.T) {
	t.Helper()
	// Requests are read after the earlier events are applied.
	if _, err := r.link.Call(t.Context(), &pb.Envelope{}); protocol.CodeOf(err) != protocol.CodeUnsupported {
		t.Fatalf("flushing reports: %v", err)
	}
}

func (r *rev1Rig) summary(t *testing.T, id string) *pb.SessionSummary {
	t.Helper()
	return r.summaryByID(t, "codex:"+id)
}

func (r *rev1Rig) summaryByID(t *testing.T, id string) *pb.SessionSummary {
	t.Helper()
	rows, err := r.store.Load("session")
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		var sum pb.SessionSummary
		if err := proto.Unmarshal(row.Data, &sum); err != nil {
			t.Fatal(err)
		}
		if sum.GetRef().GetSessionId() == id {
			return &sum
		}
	}
	return nil
}

func (r *rev1Rig) step(t *testing.T, ids ...string) {
	t.Helper()
	r.host.claims(ids...)
	r.env.reconcile(t.Context())
	r.env.tailAll(t.Context())
	r.flush(t)
}

func TestF18Rev1FlappingClaims(t *testing.T) {
	var log bytes.Buffer
	r := newRev1Rig(t, slog.New(slog.NewTextHandler(&log, nil)))
	now := time.Unix(1800000000, 0)
	r.env.now = func() time.Time { return now }
	require := func(id string, status pb.HostStatus) {
		t.Helper()
		s := r.summary(t, id)
		if s.GetHostStatus() != status || s.GetTrouble() != nil {
			t.Fatalf("%s at %v: %v, want %v without trouble", id, now, s, status)
		}
	}
	const hidden = pb.HostStatus_HOST_STATUS_PANE_UNVERIFIED
	const working = pb.HostStatus_HOST_STATUS_WORKING
	r.step(t, "x")
	r.step(t, "x", "y")
	require("x", working)
	require("y", working)
	for _, ids := range [][]string{{"x", "x"}, {"y", "y"}, {"x", "y"}} {
		now = now.Add(20 * time.Second)
		r.step(t, ids...)
		require("x", hidden)
		require("y", hidden)
	}
	for range 2 {
		now = now.Add(20 * time.Second)
		r.step(t, "x", "y")
		require("x", hidden)
		require("y", hidden)
	}
	now = now.Add(5 * time.Second)
	r.step(t, "x", "y")
	require("x", working)
	require("y", working)
	now = now.Add(time.Second)
	r.step(t, "z", "z")
	require("x", hidden)
	require("y", hidden)
	require("z", hidden)
	if strings.Contains(log.String(), "session ended") {
		t.Fatalf("ended while claims were flapping: %s", &log)
	}
	now = now.Add(3 * time.Minute)
	r.step(t, "z")
	for _, id := range []string{"x", "y"} {
		requireRev2QuietEnd(t, r, id)
	}
	require("z", working)
	now = now.Add(time.Second)
	r.step(t)
	require("z", hidden)
	now = now.Add(2 * time.Minute)
	r.step(t)
	for _, id := range []string{"x", "y", "z"} {
		s := r.summary(t, id)
		if s != nil && (s.GetHostStatus() != pb.HostStatus_HOST_STATUS_NOT_RUNNING || s.GetTrouble() != nil) {
			t.Fatalf("%s remained live or opened trouble after the grace period: %v", id, s)
		}
		if !strings.Contains(log.String(), "msg=\"session ended\" env=native session=codex:"+id+"\n") {
			t.Fatalf("%s did not end after all panes closed: %s", id, &log)
		}
	}
}

func TestF18Rev1ReplacementWithUnverifiedSuccessor(t *testing.T) {
	r := newRev1Rig(t, nil)
	r.step(t, "x")
	r.host.claims("y", "y")
	r.env.reconcile(t.Context())
	r.flush(t)
	s := r.summary(t, "x")
	if s.GetHostStatus() != pb.HostStatus_HOST_STATUS_PANE_UNVERIFIED || s.GetTrouble() != nil {
		t.Fatalf("held session did not stay unverified: %v", s)
	}
	if s := r.summary(t, "y"); s.GetHostStatus() != pb.HostStatus_HOST_STATUS_PANE_UNVERIFIED {
		t.Fatalf("successor was not unverified: %v", s)
	}
}

func TestF18Rev1FastHerdrRestart(t *testing.T) {
	r := newRev1Rig(t, nil)
	r.host.instance("server-a")
	r.step(t, "x")
	r.host.claims("x", "y")
	runEnv(t, r.env)
	waitFor(t, "both sessions running", func() bool {
		return r.summary(t, "x").GetHostStatus() == pb.HostStatus_HOST_STATUS_WORKING &&
			r.summary(t, "y").GetHostStatus() == pb.HostStatus_HOST_STATUS_WORKING
	})
	// The first pane exits before the server. The replacement server reuses
	// the second pane's ID for a new session.
	r.host.claims("x")
	r.env.Kick()
	waitFor(t, "early pane exit", func() bool { return r.summary(t, "y").GetTrouble() != nil })
	if early := r.summary(t, "y").GetTrouble(); early.GetBatchId() != "" {
		t.Fatalf("early exit was batched before any restart: %v", early)
	}
	r.host.instance("server-b")
	r.host.claims("z")
	r.host.mu.Lock()
	close(r.host.stream)
	r.host.stream = make(chan herdr.Event)
	r.host.mu.Unlock()
	// waitFor's five seconds are shorter than the ten-second fallback snapshot.
	waitFor(t, "one batch after event stream loss", func() bool {
		x, y := r.summary(t, "x").GetTrouble(), r.summary(t, "y").GetTrouble()
		return x.GetBatchId() != "" && x.GetBatchId() == y.GetBatchId() && x.GetBatchSize() == 2 && y.GetBatchSize() == 2
	})
}

func TestF18Rev1SnapshotTimeoutIsNotRestart(t *testing.T) {
	r := newRev1Rig(t, nil)
	r.host.instance("same-server")
	r.step(t, "x")
	r.step(t, "x", "y")
	r.host.fail = true
	r.env.reconcile(t.Context())
	r.host.fail = false
	r.step(t)
	for _, id := range []string{"x", "y"} {
		tr := r.summary(t, id).GetTrouble()
		if tr.GetKind() != pb.SessionTroubleKind_SESSION_TROUBLE_KIND_INTERRUPTED || tr.GetBatchId() != "" || tr.GetBatchSize() > 1 {
			t.Errorf("%s: one healthy-server timeout produced %v", id, tr)
		}
	}
}
