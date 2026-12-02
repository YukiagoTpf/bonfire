package daemon

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

const integrations = `pi: not installed (/home/me/.pi/agent/extensions/herdr-agent-state.ts)
claude: current (v11) (/home/me/.claude/hooks/herdr-agent-state.sh)
codex: outdated (v9, current v10) (/home/me/.codex/herdr-agent-state.sh)
cursor: current (v2) (/home/me/.cursor/herdr-agent-state.sh)
`

// fakeDoctor answers from tables: programs on PATH and what they print.
func fakeDoctor(paths map[string]string, outputs map[string]string, running string) *Doctor {
	return &Doctor{
		LookPath: func(name string) (string, error) {
			if p, ok := paths[name]; ok {
				return p, nil
			}
			return "", errors.New("not found")
		},
		Output: func(_ context.Context, path string, args ...string) (string, error) {
			out, ok := outputs[path+" "+strings.Join(args, " ")]
			if !ok {
				return "", errors.New("exit status 1")
			}
			return out, nil
		},
		Ping: func(context.Context) (string, error) {
			if running == "" {
				return "", errors.New("dial: no such file")
			}
			return running, nil
		},
		Getenv: func(string) string { return "" },
		Client: func(string) *http.Client { return http.DefaultClient },
	}
}

func item(r *CheckReport, name string) CheckItem {
	for _, it := range r.Items {
		if it.Name == name {
			return it
		}
	}
	return CheckItem{}
}

func TestDoctorAllGood(t *testing.T) {
	d := fakeDoctor(
		map[string]string{"herdr": "/bin/herdr", "claude": "/bin/claude"},
		map[string]string{"/bin/claude --version": "2.1.308 (Claude Code)\n", "/bin/herdr integration status": integrations},
		"0.9.5")
	r := d.Check(context.Background())
	s := r.Setup
	if !s.HerdrOk || s.HerdrVersion != "0.9.5" || len(s.Notes) != 0 || r.Failed() {
		t.Fatalf("setup %v", s)
	}
	want := []*pb.AgentSetup{{Name: "claude", Found: true, Version: "2.1.308", HooksOk: true}, {Name: "codex"}, {Name: "pi"}, {Name: "agy"}}
	if len(s.Agents) != len(want) {
		t.Fatalf("agents %v", s.Agents)
	}
	for i, a := range s.Agents {
		if a.Name != want[i].Name || a.Found != want[i].Found || a.Version != want[i].Version || a.HooksOk != want[i].HooksOk {
			t.Errorf("agent %v, want %v", a, want[i])
		}
	}
	if it := item(r, "codex"); it.State != "info" {
		t.Errorf("a missing agent is not a failure: %+v", it)
	}
	var out bytes.Buffer
	r.Print(&out)
	if !strings.Contains(out.String(), "✓ herdr: 0.9.5, running\n") || !strings.Contains(out.String(), "✓ claude: 2.1.308 /bin/claude, herdr hooks current (v11)\n") {
		t.Fatalf("printed:\n%s", out.String())
	}
}

func TestDoctorProblems(t *testing.T) {
	d := fakeDoctor(
		map[string]string{"herdr": "/bin/herdr", "claude": "/bin/claude", "codex": "/bin/codex", "pi": "/bin/pi"},
		map[string]string{
			"/bin/herdr --version":          "herdr 0.9.1\n",
			"/bin/herdr integration status": integrations,
			"/bin/codex --version":          "codex-cli 0.166.0\n",
			"/bin/pi --version":             "1.4.0\n",
		},
		"") // not running: the version comes from --version
	d.Getenv = func(k string) string {
		return map[string]string{"HTTPS_PROXY": "http://me:secret@127.0.0.1:7890", "NO_PROXY": "localhost"}[k]
	}
	r := d.Check(context.Background())
	if r.Setup.HerdrOk || r.Setup.HerdrVersion != "0.9.1" || !r.Failed() {
		t.Fatalf("setup %v", r.Setup)
	}
	if it := item(r, "herdr"); it.State != "fail" || !strings.Contains(it.Detail, "older than 0.9.2") || it.Fix != "herdr update" {
		t.Errorf("herdr %+v", it)
	}
	if it := item(r, "codex"); it.State != "fail" || it.Fix != "herdr integration install codex" || !strings.Contains(it.Detail, "outdated (v9, current v10)") {
		t.Errorf("codex %+v", it)
	}
	if it := item(r, "pi"); it.State != "fail" || it.Fix != "herdr integration install pi" {
		t.Errorf("pi %+v", it)
	}
	// claude: found, but its version did not come out.
	if it := item(r, "claude"); it.State != "ok" || r.Setup.Agents[0].Version != "" {
		t.Errorf("claude %+v", it)
	}
	if it := item(r, "proxy"); strings.Contains(it.Detail, "secret") || !strings.Contains(it.Detail, "HTTPS_PROXY=http://%2A%2A%2A@127.0.0.1:7890") {
		t.Errorf("proxy %+v", it)
	}
	if len(r.Setup.Notes) != 3 || !strings.HasPrefix(r.Setup.Notes[0], "herdr: 0.9.1 is older than 0.9.2; fix: herdr update") {
		t.Errorf("notes %q", r.Setup.Notes)
	}

	// Older than 0.9.2 wins over not running; new enough but not running:
	d.Output = func(_ context.Context, path string, args ...string) (string, error) {
		if path == "/bin/herdr" && args[0] == "--version" {
			return "herdr 0.9.4-preview", nil
		}
		return "", errors.New("exit status 2")
	}
	d.DisableHerdrAutostart = true
	r = d.Check(context.Background())
	if it := item(r, "herdr"); it.State != "fail" || it.Detail != "0.9.4, not running" || !strings.Contains(it.Fix, "herdr_autostart = true") {
		t.Errorf("herdr %+v", it)
	}
	if it := item(r, "claude"); it.State != "fail" || !strings.Contains(it.Detail, "could not say") {
		t.Errorf("no integration status: %+v", it)
	}
}

func TestDoctorNothingInstalled(t *testing.T) {
	r := fakeDoctor(nil, nil, "").Check(context.Background())
	if it := item(r, "herdr"); it.State != "fail" || !strings.Contains(it.Fix, "0.9.2") {
		t.Errorf("herdr %+v", it)
	}
	if it := item(r, "agents"); it.State != "fail" {
		t.Errorf("agents %+v", it)
	}
	if r.Setup.HerdrVersion != "" || r.Setup.HerdrOk || len(r.Setup.Agents) != 4 || r.Setup.Agents[0].Found {
		t.Errorf("setup %v", r.Setup)
	}
}

func TestDoctorHub(t *testing.T) {
	healthy := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/health" || !healthy {
			w.WriteHeader(http.StatusServiceUnavailable)
			w.Write([]byte(`{"ok":false}`))
			return
		}
		w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()
	d := fakeDoctor(nil, nil, "")
	d.Creds = &Credentials{HubURL: srv.URL}
	if it := item(d.Check(context.Background()), "hub"); it.State != "ok" {
		t.Errorf("hub %+v", it)
	}
	healthy = false
	d.Getenv = func(k string) string { return map[string]string{"HTTPS_PROXY": "http://127.0.0.1:7890"}[k] }
	if it := item(d.Check(context.Background()), "hub"); it.State != "fail" || !strings.Contains(it.Fix, "NO_PROXY") {
		t.Errorf("hub %+v", it)
	}
}

func TestParseIntegrations(t *testing.T) {
	m := parseIntegrations(integrations + "letta (experimental): not installed (/x/y)\n" + `kimi: not installed (C:\Users\me\.kimi\hooks\x.sh)` + "\n")
	want := map[string]string{"pi": "not installed", "claude": "current (v11)", "codex": "outdated (v9, current v10)", "cursor": "current (v2)", "kimi": "not installed"}
	if len(m) != len(want) {
		t.Fatalf("%v", m)
	}
	for k, v := range want {
		if m[k] != v {
			t.Errorf("%s = %q, want %q", k, m[k], v)
		}
	}
}

// The real doctor against a fake PATH and a fake herdr socket.
func TestDoctorFakePath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("sh scripts and unix sockets")
	}
	bin := t.TempDir()
	script := func(name, out string) {
		os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\ncat <<'EOF'\n"+out+"EOF\n"), 0o755)
	}
	script("claude", "2.1.308 (Claude Code)\n")
	os.WriteFile(filepath.Join(bin, "herdr"), []byte("#!/bin/sh\nif [ \"$1\" = integration ]; then cat <<'EOF'\n"+integrations+"EOF\nelse echo 'herdr 0.9.5'; fi\n"), 0o755)
	t.Setenv("PATH", bin+":/bin:/usr/bin")

	dir, err := os.MkdirTemp("", "hd") // short: macOS limits socket paths
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	sock := filepath.Join(dir, "h.sock")
	autostart := false
	d := NewDoctor(&Config{HerdrSocket: sock, HerdrAutostart: &autostart}, nil)
	d.LookPath = func(name string) (string, error) {
		if p := filepath.Join(bin, name); fileExists(p) {
			return p, nil
		}
		return "", errors.New("not found")
	}
	r := d.Check(context.Background())
	if it := item(r, "herdr"); it.State != "fail" || it.Detail != "0.9.5, not running" {
		t.Fatalf("herdr not running: %+v", it)
	}

	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			line, _ := bufio.NewReader(c).ReadBytes('\n')
			var req struct{ ID, Method string }
			json.Unmarshal(line, &req)
			out, _ := json.Marshal(map[string]any{"id": req.ID, "result": map[string]any{"version": "0.9.6", "protocol": 22}})
			c.Write(append(out, '\n'))
			c.Close()
		}
	}()
	r = d.Check(context.Background())
	if !r.Setup.HerdrOk || r.Setup.HerdrVersion != "0.9.6" {
		t.Fatalf("running: %v", r.Setup)
	}
	if i := slices.IndexFunc(r.Setup.Agents, func(a *pb.AgentSetup) bool { return a.Name == "claude" }); i < 0 || !r.Setup.Agents[i].HooksOk || r.Setup.Agents[i].Version != "2.1.308" {
		t.Fatalf("claude %v", r.Setup.Agents)
	}
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func TestSetSetupInInfo(t *testing.T) {
	e := NewEnv("native", nil, nil, nil)
	e.SetSetup(context.Background(), &pb.SetupCheck{HerdrVersion: "0.9.5"})
	if e.Info().GetSetup().GetHerdrVersion() != "0.9.5" {
		t.Fatal("Info lacks the setup")
	}
}
