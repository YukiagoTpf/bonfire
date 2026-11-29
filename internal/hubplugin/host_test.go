package hubplugin

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/pluginstore"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

type fixturePeer struct {
	pings *atomic.Int32
}

func (p fixturePeer) HandleRequest(ctx context.Context, req *pb.Envelope) (*pb.Envelope, error) {
	if req.GetHubPluginPing() != nil {
		p.pings.Add(1)
	}
	<-ctx.Done()
	return nil, ctx.Err()
}

func (fixturePeer) HandleEvent(context.Context, *pb.Envelope) {}

func TestHubPluginTimeoutRestartsWithBackoff(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	store, err := pluginstore.NewHub(t.TempDir(), filepath.Join(t.TempDir(), "firelink.toml"))
	if err != nil {
		t.Fatal(err)
	}
	h := New(store, nil)
	h.timing = timing{time.Millisecond, time.Second, 12 * time.Millisecond, 3 * time.Millisecond,
		25 * time.Millisecond, 100 * time.Millisecond, 4 * time.Millisecond}
	p := &pluginstore.Installed{Record: pluginstore.Record{ID: "echo", Revision: "1"},
		Manifest: &pluginstore.Manifest{Tools: []pluginstore.Tool{{Name: "read", Roles: []string{"keeper"}}}},
		Data:     t.TempDir()}
	var pings atomic.Int32
	starts := make(chan time.Time, 16)
	h.spawn = func(ctx context.Context, _ *pluginstore.Installed) (protocol.Transport, error) {
		starts <- time.Now()
		in, out := protocol.Pipe()
		peer := protocol.NewConn(out, fixturePeer{&pings}, discardLog)
		go func() { _ = peer.Run(ctx) }()
		go func() {
			_, _ = peer.Call(ctx, &pb.Envelope{Body: &pb.Envelope_HubPluginHello{
				HubPluginHello: &pb.HubPluginHello{ProtocolVersion: protocol.Version},
			}})
		}()
		return in, nil
	}
	h.reconcile(ctx, []*pluginstore.Installed{p})
	w := h.workers[p.ID]
	defer func() { cancel(); <-w.done }()
	readStart := func() time.Time {
		t.Helper()
		select {
		case start := <-starts:
			return start
		case <-ctx.Done():
			t.Fatal("plugin did not restart")
			return time.Time{}
		}
	}
	first := readStart()
	var instance *Instance
	for instance == nil && ctx.Err() == nil {
		instance, _, _ = h.Find("echo", "read", "keeper")
		if instance == nil {
			time.Sleep(time.Millisecond)
		}
	}
	if instance == nil {
		t.Fatal("plugin handshake did not finish")
	}
	if _, _, err := h.Find("echo", "read", "worker"); protocol.CodeOf(err) != protocol.CodeForbidden {
		t.Fatalf("worker role was not checked: %v", err)
	}
	_, err = instance.Invoke(ctx, &pb.HubPluginInvoke{Command: "read"})
	wire, ok := err.(*protocol.Error)
	if !ok || !wire.Msg.GetInFlight() {
		t.Fatalf("tool deadline: %v", err)
	}
	second := readStart()
	if pings.Load() < 3 || second.Sub(first) < 3*h.timing.ping+h.timing.retry-h.timing.pingWait {
		t.Fatal("restart preceded three missed pings and first backoff")
	}
	third := readStart()
	if third.Sub(second) < 3*h.timing.ping+2*h.timing.retry-h.timing.pingWait {
		t.Fatal("restart backoff did not grow")
	}
}

func TestHubPluginPermissionsQueueAndRate(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	delivered := 0
	h := New(nil, func(context.Context, *pb.HubPluginNotify) error {
		delivered++
		return nil
	})
	w := &worker{}
	w.current.Store(&Instance{ctx: ctx, host: h, token: "fixture",
		plugin: &pluginstore.Installed{Record: pluginstore.Record{ID: "echo"},
			Manifest: &pluginstore.Manifest{Provides: []string{"events", "notify"}, Permissions: []string{"fleet.read", "notify"}}},
		events: make(chan *pb.Envelope, eventQueue)})
	h.workers["echo"] = w
	s := w.current.Load()
	s.readyAt = time.Now()
	h.EmitObserved(&pb.HubPluginEvent{}, s.readyAt.Add(-time.Second))
	if len(s.events) != 0 {
		t.Fatal("an event from before the handshake was replayed")
	}
	safe, extra := &pb.FleetUpdate{Rev: 1}, &pb.FleetUpdate{Rev: 2}
	for range eventQueue + 3 {
		h.EmitFleet(safe, extra)
	}
	if got := (<-s.events).GetHubPluginEvent().GetFleet().GetRev(); got != 1 {
		t.Fatal("plugin without ledger permission got the full fleet")
	}
	if _, dropped := h.Status("echo"); dropped != 3 {
		t.Fatalf("dropped = %d, want 3", dropped)
	}
	notify := func(token string) error {
		_, err := s.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_HubPluginNotify{HubPluginNotify: &pb.HubPluginNotify{Token: token}}})
		return err
	}
	if protocol.CodeOf(notify("wrong")) != protocol.CodeForbidden {
		t.Fatal("wrong token was accepted")
	}
	for range 6 {
		if err := notify("fixture"); err != nil {
			t.Fatal(err)
		}
	}
	if protocol.CodeOf(notify("fixture")) != protocol.CodeRateLimited || delivered != 6 {
		t.Fatal("notification rate limit not enforced")
	}
	cancel()
	if protocol.CodeOf(notify("fixture")) != protocol.CodeForbidden {
		t.Fatal("stopped plugin's token was accepted")
	}
}

func TestHubPluginSettingsChangeRevision(t *testing.T) {
	store, err := pluginstore.NewHub(t.TempDir(), filepath.Join(t.TempDir(), "firelink.toml"))
	if err != nil {
		t.Fatal(err)
	}
	source := t.TempDir()
	pkg := filepath.Join(source, "echo")
	if err := os.Mkdir(pkg, 0o700); err != nil {
		t.Fatal(err)
	}
	manifest := `id = "echo"
version = "1.0"
protocol = 1
host = "hub"
provides = ["notify"]
permissions = ["notify"]
[run]
command = "echo"
[config.text]
type = "string"
[secrets.VALUE]
`
	if err := os.WriteFile(filepath.Join(pkg, pluginstore.ManifestFile), []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := store.AddSource(pluginstore.Source{Name: "fixture", Kind: "dir", Path: source}); err != nil {
		t.Fatal(err)
	}
	p, err := store.Install(t.Context(), "echo", "fixture", func(*pluginstore.Manifest, bool) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	first := p.RuntimeRevision()
	if err := store.SetConfig("echo", "text", "configured"); err != nil {
		t.Fatal(err)
	}
	if second := p.RuntimeRevision(); first == second {
		t.Fatal("configuration did not change runtime revision")
	}
	second := p.RuntimeRevision()
	if err := store.SetSecret("echo", "VALUE", strings.NewReader("fixture setting")); err != nil {
		t.Fatal(err)
	}
	if p.RuntimeRevision() == second {
		t.Fatal("secret rotation did not change runtime revision")
	}
}
