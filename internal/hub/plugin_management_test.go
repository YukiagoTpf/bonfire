package hub

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func TestPluginOwnerGatingAndAudit(t *testing.T) {
	h := newTestHub(t)
	h.connect(t)
	advertise := func(hello *pb.ClientHello) { hello.Capabilities = []string{protocol.CapPlugins} }
	owner, welcome := h.clientWith(t, pb.DeviceRole_DEVICE_ROLE_OWNER, advertise)
	limited, restricted := h.clientWith(t, pb.DeviceRole_DEVICE_ROLE_LIMITED, advertise)
	old := h.client(t, pb.DeviceRole_DEVICE_ROLE_OWNER)
	if !protocol.HasCap(welcome.GetCapabilities(), protocol.CapPlugins) ||
		protocol.HasCap(restricted.GetCapabilities(), protocol.CapPlugins) {
		t.Fatal("incorrect client capability negotiation")
	}
	req := &pb.PluginRequest{MachineId: h.dev.ID, Action: &pb.PluginRequest_Install{
		Install: &pb.PluginInstall{PluginId: "echo", Source: "fixture"},
	}}
	env := &pb.Envelope{Body: &pb.Envelope_PluginRequest{PluginRequest: req}}
	audit := &pb.Envelope{Body: &pb.Envelope_PluginAudit{PluginAudit: &pb.PluginAudit{Limit: 2}}}
	for _, input := range []*pb.Envelope{env, audit, subscribe("plugins", 0, "")} {
		if _, err := limited.call(t, input); protocol.CodeOf(err) != protocol.CodeForbidden {
			t.Fatalf("limited device calling %T: %v", input.Body, err)
		}
	}
	// There is no readonly role on the wire. Any authenticated non-owner
	// role outside the normal client roles fails closed here as well.
	readonly := &clientConn{hub: h.Hub, dev: &Device{ID: "readonly"}}
	readonly.hello.Store(true)
	readonly.plugins.Store(true)
	for _, input := range []*pb.Envelope{env, audit, subscribe("plugins", 0, "")} {
		if _, err := readonly.HandleRequest(context.Background(), input); protocol.CodeOf(err) != protocol.CodeForbidden {
			t.Fatalf("readonly device calling %T: %v", input.Body, err)
		}
	}
	for _, c := range []*fakeClient{owner, old} {
		if _, err := c.call(t, env); protocol.CodeOf(err) != protocol.CodeUnsupported {
			t.Fatalf("unsupported: %v", err)
		}
	}
	if _, err := owner.call(t, &pb.Envelope{Body: &pb.Envelope_PluginMachineRequest{
		PluginMachineRequest: &pb.PluginMachineRequest{Request: req, RequesterId: welcome.DeviceId},
	}}); protocol.CodeOf(err) != protocol.CodeUnsupported {
		t.Fatalf("accepted a client-supplied forwarded request: %v", err)
	}
	r, err := owner.call(t, audit)
	if err != nil {
		t.Fatal(err)
	}
	page := r.GetPluginAuditPage()
	if len(page.GetEntries()) != 2 || page.GetNextBeforeId() == 0 ||
		page.Entries[1].DeviceId != welcome.DeviceId || page.Entries[1].Result != protocol.CodeUnsupported {
		t.Fatalf("audit page: %v", page)
	}
	r, err = owner.call(t, &pb.Envelope{Body: &pb.Envelope_PluginAudit{PluginAudit: &pb.PluginAudit{BeforeId: page.NextBeforeId}}})
	if err != nil {
		t.Fatal(err)
	}
	page = r.GetPluginAuditPage()
	if len(page.GetEntries()) != 2 || page.GetNextBeforeId() != 0 ||
		page.Entries[0].DeviceId != "readonly" || page.Entries[1].DeviceId != restricted.DeviceId ||
		page.Entries[1].MachineId != h.dev.ID || page.Entries[1].PluginId != "echo" ||
		page.Entries[1].Result != protocol.CodeForbidden {
		t.Fatalf("second audit page: %v", page)
	}
}

func TestPluginHubSanitizesMachineErrors(t *testing.T) {
	secret := "synthetic-value-for-error-filter"
	e := protocol.Errorf(protocol.CodeRefused, "%s", secret)
	e.Msg.InFlight = true
	got := machinePluginError(e, true)
	if strings.Contains(got.Error(), secret) || protocol.CodeOf(got) != protocol.CodeRefused ||
		!got.(*protocol.Error).Msg.GetInFlight() {
		t.Fatal("machine error was not reduced to a safe code and fixed message")
	}
}

func TestPluginSecretRequiresTrustedTLSProxy(t *testing.T) {
	h := newTestHub(t)
	s := &server{hub: h.Hub}
	r := httptest.NewRequest("GET", "http://hub.example.com/v1/client", nil)
	r.RemoteAddr = "127.0.0.1:12345"
	r.Header.Set("X-Forwarded-Proto", "https")
	if s.secureWebSocket(r) {
		t.Fatal("trusted a scheme header with proxy mode disabled")
	}
	h.BehindProxy("X-Real-IP")
	if !s.secureWebSocket(r) {
		t.Fatal("did not trust the configured loopback proxy")
	}
	r.Header.Add("X-Forwarded-Proto", "http")
	if s.secureWebSocket(r) {
		t.Fatal("trusted an ambiguous proxy scheme")
	}
	r.Header.Set("X-Forwarded-Proto", "https")
	r.RemoteAddr = "203.0.113.7:12345"
	if s.secureWebSocket(r) {
		t.Fatal("trusted a scheme header from a non-loopback peer")
	}
}
