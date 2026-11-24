package hub

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/dist/disttest"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"google.golang.org/protobuf/proto"
)

const (
	testPin    = "sha256:" + "ab0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcd"
	testKeyPin = "sha256//q1v0YnJ8sSg2qkVwLwXy3Sh0Wg8Rk3oVQyGq3Zq0aXk="
)

func invite(kind pb.InviteKind, name string, limited bool) *pb.Envelope {
	return &pb.Envelope{Body: &pb.Envelope_CreateInvite{CreateInvite: &pb.CreateInvite{Kind: kind, Name: name, Limited: limited}}}
}

func TestCreateInvite(t *testing.T) {
	th := newTestHub(t)
	if caps := welcomeCaps(t, th); slices.Contains(caps, protocol.CapInvites) {
		t.Fatalf("invites without an address: %v", caps)
	}
	owner := th.client(t, pb.DeviceRole_DEVICE_ROLE_OWNER)
	if _, err := owner.call(t, invite(pb.InviteKind_INVITE_KIND_MACHINE, "my-mac", false)); protocol.CodeOf(err) != protocol.CodeUnsupported {
		t.Fatalf("no address: %v", err)
	}
	if err := th.SetAddress(Address{URL: "https://hub.example.com:8443/", Pin: testPin, KeyPin: testKeyPin}); err != nil {
		t.Fatal(err)
	}
	if caps := welcomeCaps(t, th); !slices.Contains(caps, protocol.CapInvites) {
		t.Fatalf("caps %v", caps)
	}

	r, err := owner.call(t, invite(pb.InviteKind_INVITE_KIND_MACHINE, " my-mac ", false))
	if err != nil {
		t.Fatal(err)
	}
	inv := r.GetInvite()
	if inv.GetCode() == "" || inv.GetLink() != "" || inv.GetExpiresAtMs() < time.Now().Add(9*time.Minute).UnixMilli() {
		t.Fatalf("machine invite %v", inv)
	}
	if want := "bonfire kindle -pin " + testPin + " https://hub.example.com:8443 " + inv.Code; inv.Cli != want {
		t.Fatalf("cli %q", inv.Cli)
	}
	if want := "curl -fsSL -k --pinnedpubkey '" + testKeyPin + "' https://hub.example.com:8443/v1/install/" + inv.Code + " | sh"; inv.InstallSh != want {
		t.Fatalf("install_sh %q", inv.InstallSh)
	}
	if !strings.Contains(inv.InstallPs1, "ServerCertificateValidationCallback") || !strings.Contains(inv.InstallPs1, strings.ToUpper(testPin[7:])) ||
		!strings.HasSuffix(inv.InstallPs1, "DownloadString('https://hub.example.com:8443/v1/install/"+inv.Code+".ps1'))") {
		t.Fatalf("install_ps1 %q", inv.InstallPs1)
	}
	if role, name, err := th.store.PeekPairCode(inv.Code); err != nil || role != pb.DeviceRole_DEVICE_ROLE_MACHINE || name != "my-mac" {
		t.Fatalf("code %v %q %v", role, name, err)
	}

	r, err = owner.call(t, invite(pb.InviteKind_INVITE_KIND_DEVICE, "ipad", true))
	if err != nil {
		t.Fatal(err)
	}
	inv = r.GetInvite()
	if want := "bonfire://kindle?hub=https%3A%2F%2Fhub.example.com%3A8443&code=" + inv.Code + "&pin=" + testPin; inv.Link != want || inv.InstallSh != "" || !strings.HasPrefix(inv.Cli, "bonfire kindle -device -pin ") {
		t.Fatalf("device invite %v", inv)
	}
	if role, _, _ := th.store.PeekPairCode(inv.Code); role != pb.DeviceRole_DEVICE_ROLE_LIMITED {
		t.Fatalf("role %v", role)
	}

	for _, bad := range []*pb.Envelope{
		invite(pb.InviteKind_INVITE_KIND_MACHINE, " ", false),
		invite(pb.InviteKind_INVITE_KIND_MACHINE, strings.Repeat("x", maxInviteName+1), false),
		invite(pb.InviteKind_INVITE_KIND_UNSPECIFIED, "x", false),
	} {
		if _, err := owner.call(t, bad); protocol.CodeOf(err) != protocol.CodeInvalid {
			t.Fatalf("%v: %v", bad, err)
		}
	}
	limited := th.client(t, pb.DeviceRole_DEVICE_ROLE_LIMITED)
	if _, err := limited.call(t, invite(pb.InviteKind_INVITE_KIND_DEVICE, "x", false)); protocol.CodeOf(err) != protocol.CodeForbidden {
		t.Fatalf("limited: %v", err)
	}

	// 20 codes in 10 minutes per device, then they wait.
	for i := 2; i < invitesPerDevice; i++ {
		if _, err := owner.call(t, invite(pb.InviteKind_INVITE_KIND_DEVICE, "x", false)); err != nil {
			t.Fatal(i, err)
		}
	}
	if _, err := owner.call(t, invite(pb.InviteKind_INVITE_KIND_DEVICE, "x", false)); protocol.CodeOf(err) != protocol.CodeRateLimited {
		t.Fatalf("over the limit: %v", err)
	}
	th.clock.add(inviteWindow)
	if _, err := owner.call(t, invite(pb.InviteKind_INVITE_KIND_DEVICE, "x", false)); err != nil {
		t.Fatalf("after the window: %v", err)
	}
}

func TestAddressCheck(t *testing.T) {
	for _, a := range []Address{
		{URL: "hub.example.com"},
		{URL: "ftp://hub.example.com"},
		{URL: "https://hub.example.com/$(id)"},
		{URL: "https://hub.example.com/'x"},
		{URL: "https://hub.example.com", Pin: testPin},
		{URL: "https://hub.example.com", Pin: "sha256:12", KeyPin: testKeyPin},
		{URL: "https://hub.example.com", Pin: testPin, KeyPin: "sha256//a'b"},
	} {
		if a.Check() == nil {
			t.Errorf("%+v passed", a)
		}
	}
	if err := (Address{URL: "https://10.0.0.5:8443", Pin: testPin, KeyPin: testKeyPin}).Check(); err != nil {
		t.Error(err)
	}
}

// installServer is an app test server with an address, and a bonfire
// build for this machine's platform.
func installServer(t *testing.T, prog []byte) (*appTestServer, string) {
	t.Helper()
	s := newAppTestServer(t)
	if err := s.hub.SetAddress(Address{URL: s.url}); err != nil {
		t.Fatal(err)
	}
	platform := "bonfire-" + runtime.GOOS + "-" + runtime.GOARCH
	if prog != nil && slices.Contains(DaemonPlatforms, platform) {
		key := disttest.Key(t)
		meta := signed(key, Release{Platform: platform, Build: 300, Version: "abc1234"}, prog)
		if _, err := s.hub.releases.Publish(meta, bytes.NewReader(prog)); err != nil {
			t.Fatal(err)
		}
		holderPlatform := "holder-" + runtime.GOOS + "-" + runtime.GOARCH
		if slices.Contains(HolderPlatforms, holderPlatform) {
			holder := signed(key, Release{Platform: holderPlatform, Build: 300, Version: "abc1234"}, prog)
			if _, err := s.hub.releases.Publish(holder, bytes.NewReader(prog)); err != nil {
				t.Fatal(err)
			}
		}
	}
	return s, platform
}

func TestInstallScriptDoesNotUseTheCode(t *testing.T) {
	prog := []byte("#!/bin/sh\necho fake\n")
	s, platform := installServer(t, prog)
	code, _ := s.hub.store.CreatePairCode(pb.DeviceRole_DEVICE_ROLE_MACHINE, "my-mac", InviteTTL)
	sum := sha256.Sum256(prog)

	for range 3 {
		resp, b := s.do(t, "GET", "/v1/install/"+code, "", nil, nil)
		if resp.StatusCode != http.StatusOK || resp.Header.Get("Cache-Control") != "no-store" {
			t.Fatalf("script %d %s", resp.StatusCode, b)
		}
		if slices.Contains(DaemonPlatforms, platform) && !strings.Contains(string(b), hex.EncodeToString(sum[:])) {
			t.Fatalf("script lacks the checksum:\n%s", b)
		}
	}
	resp, b := s.do(t, "GET", "/v1/install/"+code+".ps1", "", nil, nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(b), "$Code = '"+code+"'") {
		t.Fatalf("ps1 %d %s", resp.StatusCode, b)
	}
	if slices.Contains(DaemonPlatforms, platform) {
		resp, b = s.do(t, "GET", "/v1/install/"+code+"/bonfire/"+platform, "", nil, nil)
		if resp.StatusCode != http.StatusOK || !bytes.Equal(b, prog) {
			t.Fatalf("package %d %s", resp.StatusCode, b)
		}
		holderPlatform := "holder-" + runtime.GOOS + "-" + runtime.GOARCH
		resp, b = s.do(t, "GET", "/v1/install/"+code+"/holder/"+holderPlatform, "", nil, nil)
		if resp.StatusCode != http.StatusOK || !bytes.Equal(b, prog) {
			t.Fatalf("holder package %d %s", resp.StatusCode, b)
		}
	}
	if resp, _ := s.do(t, "GET", "/v1/install/"+code+"/bonfire/bonfire-plan9-amd64", "", nil, nil); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown platform %d", resp.StatusCode)
	}

	// Still good for pairing; once used, the script is gone too.
	if _, _, err := s.hub.store.RedeemPairCode(code, runtime.GOOS); err != nil {
		t.Fatalf("downloads used the code up: %v", err)
	}
	if resp, _ := s.do(t, "GET", "/v1/install/"+code, "", nil, nil); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("used code %d", resp.StatusCode)
	}
	if resp, _ := s.do(t, "GET", "/v1/install/"+code+"/bonfire/"+platform, "", nil, nil); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("used code, package %d", resp.StatusCode)
	}

	// Device codes and expired ones get nothing.
	dev, _ := s.hub.store.CreatePairCode(pb.DeviceRole_DEVICE_ROLE_OWNER, "phone", InviteTTL)
	old, _ := s.hub.store.CreatePairCode(pb.DeviceRole_DEVICE_ROLE_MACHINE, "late", -time.Second)
	for _, c := range []string{dev, old, "nope", "../../etc"} {
		if resp, _ := s.do(t, "GET", "/v1/install/"+c, "", nil, nil); resp.StatusCode != http.StatusUnauthorized && resp.StatusCode != http.StatusNotFound {
			t.Fatalf("%s: %d", c, resp.StatusCode)
		}
	}
	if _, _, err := s.hub.store.RedeemPairCode(dev, "ios"); err != nil {
		t.Fatalf("the device code was used: %v", err)
	}
}

func TestInstallScriptNoBuild(t *testing.T) {
	s, _ := installServer(t, nil)
	code, _ := s.hub.store.CreatePairCode(pb.DeviceRole_DEVICE_ROLE_MACHINE, "my-mac", InviteTTL)
	_, sh := s.do(t, "GET", "/v1/install/"+code, "", nil, nil)
	if strings.Contains(string(sh), ") build=") || !strings.Contains(string(sh), "this hub has no bonfire build") {
		t.Fatalf("sh:\n%s", sh)
	}
	_, ps := s.do(t, "GET", "/v1/install/"+code+".ps1", "", nil, nil)
	if strings.Contains(string(ps), "$Build =") || !strings.Contains(string(ps), "throw 'bonfire setup: this hub has no bonfire build") {
		t.Fatalf("ps1:\n%s", ps)
	}
	if runtime.GOOS == "windows" {
		return
	}
	cmd := exec.Command("sh", "-s")
	cmd.Stdin = bytes.NewReader(sh)
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "this hub has no bonfire build for "+runtime.GOOS+"/") {
		t.Fatalf("ran: %v\n%s", err, out)
	}
}

// The sh script end to end against the hub: a fake bonfire that notes how
// it was run.
func TestInstallScriptRuns(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("sh script")
	}
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("no curl")
	}
	dir := t.TempDir()
	logf := filepath.Join(dir, "calls")
	prog := []byte("#!/bin/sh\necho \"$*\" >> " + shQuote(logf) + "\n")
	s, platform := installServer(t, prog)
	if !slices.Contains(DaemonPlatforms, platform) {
		t.Skip("no build for " + platform)
	}
	code, _ := s.hub.store.CreatePairCode(pb.DeviceRole_DEVICE_ROLE_MACHINE, "my-mac", InviteTTL)
	sh, _ := InstallCommands(*s.hub.address(), code)
	cmd := exec.Command("sh", "-c", sh)
	env := append(os.Environ(), "HOME="+dir, "NO_PROXY=127.0.0.1,localhost", "no_proxy=127.0.0.1,localhost")
	cmd.Env = env
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	b, _ := os.ReadFile(logf)
	want := "kindle " + s.url + " " + code + "\ninstall\ndoctor\n"
	if string(b) != want {
		t.Fatalf("calls %q, want %q", b, want)
	}

	// A tampered package is refused before it runs.
	code, _ = s.hub.store.CreatePairCode(pb.DeviceRole_DEVICE_ROLE_MACHINE, "my-mac", InviteTTL)
	pkg, _ := filepath.Glob(filepath.Join(s.dir, platform, "*.pkg"))
	os.WriteFile(pkg[0], []byte("#!/bin/sh\necho evil >> "+shQuote(logf)+"\n"), 0o644)
	os.Remove(logf)
	sh, _ = InstallCommands(*s.hub.address(), code)
	cmd = exec.Command("sh", "-c", sh)
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "checksum mismatch") {
		t.Fatalf("tampered: %v\n%s", err, out)
	}
	if _, err := os.Stat(logf); err == nil {
		t.Fatal("the tampered program ran")
	}
}

func TestEnvSetupKept(t *testing.T) {
	th := newTestHub(t)
	d := th.connect(t)
	setup := &pb.SetupCheck{HerdrVersion: "0.9.5", HerdrOk: true, Agents: []*pb.AgentSetup{{Name: "claude", Found: true, HooksOk: true}}}
	d.send(t, &pb.Envelope{Body: &pb.Envelope_EnvUpdate{EnvUpdate: &pb.EnvUpdate{Env: &pb.EnvInfo{EnvId: "native", Name: "native", Setup: setup}}}})
	env := func() *pb.Env {
		th.mu.Lock()
		defer th.mu.Unlock()
		return proto.Clone(th.envs[th.dev.ID+"/native"]).(*pb.Env)
	}
	waitFor(t, "setup", func() bool { return env().GetSetup().GetHerdrVersion() == "0.9.5" })
	d.send(t, &pb.Envelope{Body: &pb.Envelope_EnvUpdate{EnvUpdate: &pb.EnvUpdate{Env: &pb.EnvInfo{EnvId: "native", Name: "native", Status: pb.EnvStatus_ENV_STATUS_HOST_DOWN}}}})
	waitFor(t, "host down", func() bool { return env().GetStatus() == pb.EnvStatus_ENV_STATUS_HOST_DOWN })
	if env().GetSetup().GetHerdrVersion() != "0.9.5" {
		t.Fatal("an update without setup dropped it")
	}
}
