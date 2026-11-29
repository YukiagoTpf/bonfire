package daemon

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/YukiagoTpf/bonfire/internal/certpin"
	"github.com/YukiagoTpf/bonfire/internal/client"
	"github.com/YukiagoTpf/bonfire/internal/hub"
	"github.com/YukiagoTpf/bonfire/internal/pluginmanage"
	"github.com/YukiagoTpf/bonfire/internal/pluginstore"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func TestPluginManagementOverTLS(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	dbDir := t.TempDir()
	db, err := hub.OpenStore(filepath.Join(dbDir, "hub.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var logs pluginTestLog
	logger := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	h, err := hub.New(db, logger)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewTLSServer(h.Handler())
	defer server.Close()
	clearServer := httptest.NewServer(h.Handler())
	defer clearServer.Close()
	defer h.Drain(5 * time.Second)
	pair := func(role pb.DeviceRole, name string) (*hub.Device, string) {
		t.Helper()
		code, err := db.CreatePairCode(role, name, time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		dev, token, err := db.RedeemPairCode(code, "test")
		if err != nil {
			t.Fatal(err)
		}
		return dev, token
	}
	device, machineToken := pair(pb.DeviceRole_DEVICE_ROLE_MACHINE, "machine")
	pin := certpin.Of(server.Certificate().Raw)
	store, err := pluginstore.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var ticks atomic.Int64
	ticks.Store(time.Now().UnixMilli())
	m := pluginmanage.New(store, func() time.Time { return time.UnixMilli(ticks.Load()) })
	link := NewHubLinkWithEnvs(&Credentials{HubURL: server.URL, Pin: pin, MachineID: device.ID, Token: machineToken}, logger)
	link.plugins = m
	machineCtx, stopMachine := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- link.Run(machineCtx) }()
	defer func() { stopMachine(); <-done }()

	owner, token := pair(pb.DeviceRole_DEVICE_ROLE_OWNER, "owner")
	second, secondToken := pair(pb.DeviceRole_DEVICE_ROLE_OWNER, "second")
	dial := func(dev *hub.Device, token string) *client.Client {
		t.Helper()
		c, err := client.DialSecure(ctx, &client.Credentials{
			HubURL: server.URL, Pin: pin, DeviceID: dev.ID, Token: token,
		})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	c := dial(owner, token)
	defer c.Close()
	other := dial(second, secondToken)
	defer other.Close()
	if err := c.Subscribe(ctx, "plugins", 0, ""); err != nil {
		t.Fatal(err)
	}
	call := func(c *client.Client, req *pb.PluginRequest, want string) *pb.Envelope {
		t.Helper()
		req.MachineId = device.ID
		reply, err := c.Call(ctx, &pb.Envelope{Body: &pb.Envelope_PluginRequest{PluginRequest: req}})
		if protocol.CodeOf(err) != want || want == "" && err != nil {
			t.Fatalf("plugin request %T: code %q, want %q (%v)", req.GetAction(), protocol.CodeOf(err), want, err)
		}
		return reply
	}
	var revision uint64
	secretValue := []byte("synthetic-plugin-secret-isolation-marker")
	noSecret := func(message proto.Message) {
		t.Helper()
		data, err := proto.Marshal(message)
		if err != nil || bytes.Contains(data, secretValue) {
			t.Fatal("reply or event contained the secret")
		}
	}
	waitState := func(match func(*pb.PluginState) bool) *pb.PluginState {
		t.Helper()
		for {
			select {
			case <-ctx.Done():
				t.Fatal("machine plugin catalog did not update")
			case ev := <-c.Events():
				state := ev.GetPluginState()
				if state == nil {
					continue
				}
				noSecret(ev)
				if state.GetMachineId() != device.ID || state.GetRevision() <= revision {
					t.Fatal("catalog has incorrect identity or revision")
				}
				revision = state.GetRevision()
				if match(state) {
					return state
				}
			}
		}
	}
	waitState(func(s *pb.PluginState) bool { return s.GetOnline() && s.GetSupported() })

	root := t.TempDir()
	dir := filepath.Join(root, "echo")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	example, err := os.ReadFile("../../examples/echo-plugin/bonfire-plugin.toml")
	if err != nil {
		t.Fatal(err)
	}
	manifest := string(example) + "\n[secrets.API_TOKEN]\ndescription = \"Fixture secret\"\n"
	manifestPath := filepath.Join(dir, "bonfire-plugin.toml")
	write := func(path, text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write(manifestPath, manifest)
	asset := filepath.Join(dir, "asset")
	write(asset, "one")
	add := &pb.PluginRequest{Action: &pb.PluginRequest_AddSource{AddSource: &pb.PluginAddSource{
		Source: &pb.PluginSource{Name: "fixture", Kind: "dir", Path: root},
	}}}
	call(c, add, "")
	waitState(func(s *pb.PluginState) bool { return len(s.GetSources()) == 1 })
	r := call(c, &pb.PluginRequest{Action: &pb.PluginRequest_Available{Available: &pb.PluginListAvailable{Source: "fixture"}}}, "")
	if plugins := r.GetPluginReply().GetAvailable().GetPlugins(); len(plugins) != 1 || plugins[0].GetPluginId() != "echo" {
		t.Fatalf("available plugins: %v", plugins)
	}
	install := func(c *client.Client, source, token, code string) *pb.PluginApproval {
		t.Helper()
		r := call(c, &pb.PluginRequest{Action: &pb.PluginRequest_Install{Install: &pb.PluginInstall{
			PluginId: "echo", Source: source, ConfirmationToken: token,
		}}}, code)
		return r.GetPluginReply().GetApproval()
	}
	first := install(c, "fixture", "", "")
	if first.GetToken() == "" || first.GetAfter().GetPluginId() != "echo" || first.GetPackageSha256() == "" {
		t.Fatal("install did not return an approval")
	}
	if _, err := store.Get("echo"); err == nil {
		t.Fatal("preview installed the plugin")
	}
	install(other, "fixture", first.GetToken(), protocol.CodePromptChanged)
	install(c, "another", first.GetToken(), protocol.CodePromptChanged)
	ticks.Add(pluginmanage.ApprovalTTL.Milliseconds())
	install(c, "fixture", first.GetToken(), protocol.CodeExpired)
	beforeEdit := install(c, "fixture", "", "")
	write(asset, "two")
	install(c, "fixture", beforeEdit.GetToken(), protocol.CodePromptChanged)
	approved := install(c, "fixture", "", "")
	install(c, "fixture", approved.GetToken(), "")
	install(c, "fixture", approved.GetToken(), protocol.CodeExpired)
	waitState(func(s *pb.PluginState) bool {
		return len(s.GetInstalled()) == 1 && len(s.Installed[0].GetProblems()) != 0 &&
			!s.Installed[0].GetSecrets()[0].GetSet()
	})

	setConfig := &pb.PluginRequest{Action: &pb.PluginRequest_SetConfig{SetConfig: &pb.PluginSetConfig{
		PluginId: "echo", Name: "binary", Value: asset,
	}}}
	call(c, setConfig, "")
	waitState(func(s *pb.PluginState) bool { return s.Installed[0].GetConfig()[0].GetValue() == asset })
	setSecret := &pb.PluginRequest{Action: &pb.PluginRequest_SetSecret{SetSecret: &pb.PluginSetSecret{
		PluginId: "echo", Name: "API_TOKEN", Value: secretValue,
	}}}
	clearClient, err := client.Dial(ctx, &client.Credentials{HubURL: clearServer.URL, Token: token, DeviceID: owner.ID})
	if err != nil {
		t.Fatal(err)
	}
	defer clearClient.Close()
	call(clearClient, setSecret, protocol.CodeForbidden)
	r = call(c, setSecret, "")
	noSecret(r)
	if !r.GetPluginReply().GetSecretStatus().GetSet() {
		t.Fatal("missing secret set status")
	}
	waitState(func(s *pb.PluginState) bool { return s.Installed[0].GetSecrets()[0].GetSet() })
	getState := &pb.PluginRequest{Action: &pb.PluginRequest_State{State: &pb.PluginGetState{}}}
	noSecret(call(c, getState, ""))
	if err := c.Subscribe(ctx, "fleet", 0, ""); err != nil {
		t.Fatal(err)
	}
	gotFleet := false
	for !gotFleet {
		select {
		case ev := <-c.Events():
			noSecret(ev)
			gotFleet = ev.GetFleetUpdate() != nil
		case <-ctx.Done():
			t.Fatal("missing fleet update")
		}
	}

	upgrade := func(token, code string) *pb.PluginApproval {
		t.Helper()
		r := call(c, &pb.PluginRequest{Action: &pb.PluginRequest_Upgrade{Upgrade: &pb.PluginUpgrade{
			PluginId: "echo", ConfirmationToken: token,
		}}}, code)
		return r.GetPluginReply().GetApproval()
	}
	write(manifestPath, strings.Replace(manifest, "\"session.send\"", "\"session.send\", \"notify\"", 1))
	change := upgrade("", "")
	if len(change.GetAfter().GetPermissions()) != 3 || len(change.GetBefore().GetPermissions()) != 2 {
		t.Fatal("upgrade preview lost the permission change")
	}
	write(manifestPath, strings.Replace(manifest, "\"session.send\"", "\"session.send\", \"notify\", \"ledger.write\"", 1))
	upgrade(change.GetToken(), protocol.CodePromptChanged)
	upgrade(upgrade("", "").GetToken(), "")
	waitState(func(s *pb.PluginState) bool { return len(s.Installed[0].GetManifest().GetPermissions()) == 4 })
	call(c, &pb.PluginRequest{Action: &pb.PluginRequest_Remove{Remove: &pb.PluginRemove{PluginId: "echo", Purge: true}}}, "")
	waitState(func(s *pb.PluginState) bool { return len(s.GetInstalled()) == 0 })
	call(c, &pb.PluginRequest{Action: &pb.PluginRequest_RemoveSource{RemoveSource: &pb.PluginRemoveSource{Source: "fixture"}}}, "")
	waitState(func(s *pb.PluginState) bool { return len(s.GetSources()) == 0 })

	r, err = c.Call(ctx, &pb.Envelope{Body: &pb.Envelope_PluginAudit{PluginAudit: &pb.PluginAudit{}}})
	if err != nil {
		t.Fatal(err)
	}
	noSecret(r)
	found := false
	for _, row := range r.GetPluginAuditPage().GetEntries() {
		if row.GetAction() == "set_secret" && row.GetResult() == "ok" && row.GetDeviceId() == owner.ID &&
			row.GetMachineId() == device.ID && row.GetPluginId() == "echo" {
			found = true
		}
	}
	if !found || logs.contains(secretValue) {
		t.Fatal("secret audit row missing or the secret appeared in logs")
	}
	files, err := filepath.Glob(filepath.Join(dbDir, "hub.sqlite*"))
	if err != nil || len(files) == 0 {
		t.Fatal("hub database files are missing")
	}
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil || bytes.Contains(data, secretValue) {
			t.Fatal("could not check the database or it contained the secret")
		}
	}
}

type pluginTestLog struct {
	mu sync.Mutex
	b  bytes.Buffer
}

var _ io.Writer = (*pluginTestLog)(nil)

func (l *pluginTestLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *pluginTestLog) contains(value []byte) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return bytes.Contains(l.b.Bytes(), value)
}

func TestPluginSourceURLDisplay(t *testing.T) {
	for in, want := range map[string]string{
		"ssh://git@code.example/path":                    "ssh://code.example/path",
		"git@code.example:path":                          "code.example:path",
		"https://user:pw@code.example/path?token=x#frag": "https://code.example/path",
	} {
		if got := pluginmanage.DisplaySourceURL(in); got != want {
			t.Errorf("display URL = %q, want %q", got, want)
		}
	}
}

func TestPluginCatalogCannotComeFromAnEnvironment(t *testing.T) {
	up := &recUplink{}
	env := &remoteEnv{w: &Remotes{up: up}, id: "wsl:fixture"}
	env.HandleEvent(t.Context(), &pb.Envelope{Body: &pb.Envelope_PluginState{
		PluginState: &pb.PluginState{MachineId: "forged"},
	}})
	if up.has(func(ev *pb.Envelope) bool { return ev.GetPluginState() != nil }) {
		t.Fatal("an environment could forge a machine catalog")
	}
}
