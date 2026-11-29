package hub

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/pluginstore"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/sysproc"
	"log/slog"
)

func TestHubPluginEchoEndToEnd(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("hub plugins require an unprivileged service user")
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	h := newTestHub(t)
	logs := &pluginLogBuffer{}
	h.log = slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	store, err := pluginstore.NewHub(t.TempDir(), filepath.Join(t.TempDir(), "firelink.toml"))
	if err != nil {
		t.Fatal(err)
	}
	source := t.TempDir()
	dir := filepath.Join(source, "hub-echo")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile("../../examples/hub-echo-plugin/bonfire-plugin.toml")
	if err != nil {
		t.Fatal(err)
	}
	// Use the example's echo code with a write declaration to exercise the
	// owner gate on a real invocation without making a destructive change.
	raw := strings.ReplaceAll(string(data), `roles = ["fire_keeper", "keeper", "leader", "worker", "solo"]`,
		"roles = [\"solo\"]\nwrite = true")
	raw += "\n[secrets.SAMPLE]\n[run.env]\nSAMPLE = \"${secret.SAMPLE}\"\n"
	if err := os.WriteFile(filepath.Join(dir, pluginstore.ManifestFile), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(t.TempDir(), "hub-echo")
	build := exec.CommandContext(ctx, "go", "build", "-o", binary, "../../examples/hub-echo-plugin")
	sysproc.HideWindow(build)
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build echo fixture: %v\n%s", err, out)
	}
	stop := h.StartHubPlugins(ctx, store)
	t.Cleanup(stop)
	h.hubPlugins.approvalWait = 750 * time.Millisecond
	advertise := func(hello *pb.ClientHello) {
		hello.Capabilities = []string{protocol.CapPlugins, protocol.CapHubPlugins}
	}
	owner, welcome := h.clientWith(t, pb.DeviceRole_DEVICE_ROLE_OWNER, advertise)
	limited, _ := h.clientWith(t, pb.DeviceRole_DEVICE_ROLE_LIMITED, advertise)
	if !protocol.HasCap(welcome.GetCapabilities(), protocol.CapHubPlugins) {
		t.Fatal("missing hub plugin capability")
	}
	managed := func(req *pb.PluginRequest) *pb.Envelope {
		t.Helper()
		req.Hub = true
		reply, err := owner.call(t, &pb.Envelope{Body: &pb.Envelope_PluginRequest{PluginRequest: req}})
		if err != nil {
			t.Fatal(err)
		}
		return reply
	}
	managed(&pb.PluginRequest{Action: &pb.PluginRequest_AddSource{AddSource: &pb.PluginAddSource{
		Source: &pb.PluginSource{Name: "fixture", Kind: "dir", Path: source},
	}}})
	pick := &pb.PluginInstall{PluginId: "hub-echo", Source: "fixture"}
	request := &pb.PluginRequest{Action: &pb.PluginRequest_Install{Install: pick}}
	approval := managed(request).GetPluginReply().GetApproval()
	if !approval.GetAfter().GetTools()[0].GetWrite() || approval.GetToken() == "" {
		t.Fatal("the preview omitted the write tool")
	}
	pick.ConfirmationToken = approval.GetToken()
	managed(request)
	managed(&pb.PluginRequest{Action: &pb.PluginRequest_SetConfig{SetConfig: &pb.PluginSetConfig{
		PluginId: "hub-echo", Name: "binary", Value: binary,
	}}})

	const secret = "test-plugin-private-environment-value"
	secretRequest := &pb.PluginRequest{Hub: true, Action: &pb.PluginRequest_SetSecret{SetSecret: &pb.PluginSetSecret{
		PluginId: "hub-echo", Name: "SAMPLE", Value: []byte(secret),
	}}}
	if _, err := owner.call(t, &pb.Envelope{Body: &pb.Envelope_PluginRequest{PluginRequest: secretRequest}}); protocol.CodeOf(err) != protocol.CodeForbidden {
		t.Fatalf("plaintext secret write: %v", err)
	}
	secureOwner := &clientConn{hub: h.Hub, dev: &Device{ID: welcome.DeviceId, Role: welcome.Role}, secure: true}
	secureOwner.plugins.Store(true)
	secureOwner.hubPlugins.Store(true)
	if r, err := secureOwner.pluginRequest(ctx, secretRequest); err != nil || !r.GetPluginReply().GetSecretStatus().GetSet() {
		t.Fatalf("secure secret write: %v", err)
	}
	waitFor(t, "sandboxed example plugin", func() bool {
		status, _ := h.hubPlugins.host.Status("hub-echo")
		return status == "running"
	})
	instance, _, err := h.hubPlugins.host.Find("hub-echo", "echo", "solo")
	if err != nil {
		t.Fatal(err)
	}
	managed(&pb.PluginRequest{Action: &pb.PluginRequest_SetConfig{SetConfig: &pb.PluginSetConfig{
		PluginId: "hub-echo", Name: "title", Value: "After restart",
	}}})
	waitFor(t, "plugin restart after configuration change", func() bool {
		next, _, err := h.hubPlugins.host.Find("hub-echo", "echo", "solo")
		return err == nil && next != instance
	})
	select {
	case <-instance.Done():
	default:
		t.Fatal("old plugin instance still active")
	}
	d := h.connectWith(t, func(d *pb.DaemonHello) { d.Capabilities = append(d.Capabilities, protocol.CapHubPlugins) })
	ref := &pb.SessionRef{MachineId: h.dev.ID, EnvId: "native", SessionId: "claude:fixture"}
	h.mu.Lock()
	session := h.sessionLocked(ref)
	session.sum.Role = pb.SessionRole_SESSION_ROLE_WORKER
	h.mu.Unlock()
	call := &pb.Envelope{Body: &pb.Envelope_HubPluginAgentCall{HubPluginAgentCall: &pb.HubPluginAgentCall{
		Session: ref, PluginId: "hub-echo", Command: "echo", Args: []string{"exact", "parameters"},
	}}}
	if _, err := d.conn.Call(ctx, call); protocol.CodeOf(err) != protocol.CodeForbidden {
		t.Fatalf("worker role: %v", err)
	}
	h.mu.Lock()
	session.sum.Role = pb.SessionRole_SESSION_ROLE_UNSPECIFIED
	h.mu.Unlock()
	if _, err := owner.call(t, subscribe("plugin_approvals", 0, "")); err != nil {
		t.Fatal(err)
	}
	for _, decision := range []string{"approve", "deny", "expire"} {
		result := make(chan error, 1)
		go func() {
			reply, err := d.conn.Call(ctx, call)
			if err == nil && reply.GetHubPluginToolResult().GetOutput() != "exact parameters" {
				err = protocol.Errorf(protocol.CodeInvalid, "unexpected echo output")
			}
			result <- err
		}()
		card := owner.take(t, 1)[0].GetHubPluginToolApproval()
		if !card.GetPending() || card.GetCall().GetArgs()[1] != "parameters" {
			t.Fatal("pending approval omitted exact arguments")
		}
		if decision != "expire" {
			request := &pb.Envelope{Body: &pb.Envelope_HubPluginDecide{HubPluginDecide: &pb.HubPluginDecide{
				Id: card.Id, Approve: decision == "approve",
			}}}
			if _, err := limited.call(t, request); protocol.CodeOf(err) != protocol.CodeForbidden {
				t.Fatalf("limited client resolved approval: %v", err)
			}
			if _, err := owner.call(t, request); err != nil {
				t.Fatal(err)
			}
			if _, err := owner.call(t, request); protocol.CodeOf(err) != protocol.CodeExpired {
				t.Fatalf("approval could be reused: %v", err)
			}
		}
		want := map[string]string{"approve": "", "deny": protocol.CodeForbidden, "expire": protocol.CodeExpired}[decision]
		if err := <-result; protocol.CodeOf(err) != want || err != nil && want == "" {
			t.Fatalf("decision %s: %v", decision, err)
		}
		if owner.take(t, 1)[0].GetHubPluginToolApproval().GetPending() {
			t.Fatal("resolved approval was not removed")
		}
	}
	sender := &fakeSender{}
	h.SetPushSender(pb.PushPlatform_PUSH_PLATFORM_FCM, sender)
	for _, allowed := range []bool{true, false} {
		dev, _ := h.store.CreatePairCode(pb.DeviceRole_DEVICE_ROLE_OWNER, "phone", time.Minute)
		phone, _, err := h.store.RedeemPairCode(dev, "android")
		if err != nil {
			t.Fatal(err)
		}
		prefs := &pb.PushPrefs{TurnDone: pb.TurnDonePush_TURN_DONE_PUSH_NEVER}
		if allowed {
			prefs.TurnDone = pb.TurnDonePush_TURN_DONE_PUSH_ALWAYS
		}
		if err := h.registerPush(phone, &pb.RegisterPush{Platform: pb.PushPlatform_PUSH_PLATFORM_FCM,
			Token: phone.ID, Prefs: prefs}); err != nil {
			t.Fatal(err)
		}
	}
	h.mu.Lock()
	h.queuePluginTurnLocked(ref, &pb.Turn{TurnId: "turn", SeqFrom: 4, EndedAtMs: h.now().UnixMilli()})
	h.pluginTurnDigestLocked(sessionKey(ref), &pb.Turn{TurnId: "turn", SeqFrom: 4, Digest: "fixture digest"})
	h.mu.Unlock()
	waitFor(t, "echo plugin push", func() bool { return len(sender.kinds()) > 0 })
	if m := sender.last(); m.Data["session"] != sessionKey(ref) || m.Data["text"] != "fixture digest" ||
		m.Data["title"] != "After restart" ||
		m.Data["kind"] != "plugin" || !m.Normal {
		t.Fatalf("wrong plugin push: %v", m.Data)
	}
	if len(sender.kinds()) != 1 {
		t.Fatal("plugin push bypassed preferences")
	}
	var num int
	var schema, dbPath string
	if err := h.store.db.QueryRow("PRAGMA database_list").Scan(&num, &schema, &dbPath); err != nil {
		t.Fatal(err)
	}
	files, err := filepath.Glob(dbPath + "*")
	if err != nil || len(files) == 0 {
		t.Fatal("missing database files")
	}
	for _, path := range files {
		file, err := os.ReadFile(path)
		if err != nil || bytes.Contains(file, []byte(secret)) {
			t.Fatal("plugin secret reached the hub database")
		}
	}
	if logs.contains(secret) {
		t.Fatal("plugin secret reached the hub log")
	}
}

type pluginLogBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *pluginLogBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}

func (b *pluginLogBuffer) contains(s string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return strings.Contains(b.b.String(), s)
}
