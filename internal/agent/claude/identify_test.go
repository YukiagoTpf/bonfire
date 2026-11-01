package claude

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/host/herdr"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestProjectDirName(t *testing.T) {
	if got := projectDirName("/home/me/code/my.app_v2"); got != "-home-me-code-my-app-v2" {
		t.Fatalf("got %q", got)
	}
}

func TestIdentify(t *testing.T) {
	cfg := t.TempDir()
	writeFile(t, filepath.Join(cfg, "projects", "-home-me-proj", "s-herdr.jsonl"), "")
	writeFile(t, filepath.Join(cfg, "projects", "-home-me-proj", "s-pid.jsonl"), "")
	writeFile(t, filepath.Join(cfg, "projects", "-shortened-name", "s-moved.jsonl"), "")
	writeFile(t, filepath.Join(cfg, "sessions", "4242.json"), `{"pid":4242,"sessionId":"s-pid","cwd":"/home/me/proj","status":"idle","kind":"interactive"}`)
	writeFile(t, filepath.Join(cfg, "sessions", "5555.json"), `{"pid":5555,"sessionId":"s-moved","cwd":"/home/me/a/very/long/path"}`)

	procs := func(pid int) *herdr.ProcessInfo {
		return &herdr.ProcessInfo{Foreground: []herdr.Process{
			{PID: 100, Name: "zsh", Argv0: "-zsh"},
			{PID: pid, Name: "2.1.308", Argv0: "claude", Argv: []string{"claude", "--resume", "x"}},
		}}
	}

	// herdr's report wins.
	pane := &herdr.Pane{PaneID: "w1:p1", Cwd: "/home/me/proj", AgentSession: &herdr.AgentSession{Agent: "claude", Kind: "id", Value: "s-herdr"}}
	id, err := Identify(cfg, pane, procs(4242))
	if err != nil || id.SessionID != "s-herdr" || id.Source != "herdr" || id.PID != 4242 {
		t.Fatalf("herdr report: %+v, %v", id, err)
	}
	if id.Transcript != filepath.Join(cfg, "projects", "-home-me-proj", "s-herdr.jsonl") {
		t.Fatalf("transcript %q", id.Transcript)
	}

	// Without herdr's integration, the per-process file.
	pane = &herdr.Pane{PaneID: "w1:p2", Cwd: "/home/me/proj"}
	id, err = Identify(cfg, pane, procs(4242))
	if err != nil || id.SessionID != "s-pid" || id.Source != "pid_file" {
		t.Fatalf("pid file: %+v, %v", id, err)
	}

	// The project folder name does not match the cwd: search for it.
	id, err = Identify(cfg, &herdr.Pane{PaneID: "w1:p3"}, procs(5555))
	if err != nil || id.Transcript != filepath.Join(cfg, "projects", "-shortened-name", "s-moved.jsonl") {
		t.Fatalf("search: %+v, %v", id, err)
	}

	// Before the folder is trusted there is no per-process file yet; a
	// session started with --session-id is still known.
	early := &herdr.ProcessInfo{Foreground: []herdr.Process{{PID: 7777, Argv0: "claude", Argv: []string{"claude", "--session-id", "s-new", "--settings", "/x/claude-hooks.json"}}}}
	id, err = Identify(cfg, &herdr.Pane{PaneID: "w1:p5", Cwd: "/home/me/new"}, early)
	if err != nil || id.SessionID != "s-new" || id.Source != "argv" || id.Transcript != "" {
		t.Fatalf("argv: %+v, %v", id, err)
	}

	// No claude process and no herdr report.
	if _, err := Identify(cfg, &herdr.Pane{PaneID: "w1:p4"}, &herdr.ProcessInfo{}); err == nil {
		t.Fatal("expected an error without a claude process")
	}
}

func TestFindTranscriptRejectsPaths(t *testing.T) {
	if _, err := FindTranscript(t.TempDir(), "/x", "../../etc/passwd"); err == nil {
		t.Fatal("session ids with path separators must be rejected")
	}
}

func TestAdapterLaunchAndHooksAttached(t *testing.T) {
	cfg, state := t.TempDir(), t.TempDir()
	a := &Adapter{ConfigDir: cfg}
	spec, err := a.Launch(agent.LaunchRequest{
		Launcher:    agent.Launcher{Name: "claude", Agent: "claude", Command: []string{"claude", "--dangerously-skip-permissions"}},
		SessionID:   "11111111-2222-3333-4444-555555555555",
		HookCommand: `'/opt/bonfire' hook --agent claude --event`,
		StateDir:    state,
		Inbox:       "/home/me/.bonfire/inbox",
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"claude", "--dangerously-skip-permissions", "--session-id", "11111111-2222-3333-4444-555555555555",
		"--add-dir", "/home/me/.bonfire/inbox", "--settings", filepath.Join(state, settingsFile)}
	if strings.Join(spec.Argv, " ") != strings.Join(want, " ") || spec.SessionID != want[3] {
		t.Fatalf("argv %q", spec.Argv)
	}
	if b, err := os.ReadFile(filepath.Join(state, settingsFile)); err != nil || !strings.Contains(string(b), "PermissionRequest") {
		t.Fatalf("settings file: %s, %v", b, err)
	}

	writeFile(t, filepath.Join(cfg, "sessions", "77.json"), `{"pid":77,"sessionId":"`+want[3]+`"}`)
	info := &herdr.ProcessInfo{Foreground: []herdr.Process{{PID: 77, Argv0: "claude", Argv: spec.Argv}}}
	id, err := a.Identify(&herdr.Pane{PaneID: "w1:p1"}, info)
	if err != nil || !id.HooksAttached {
		t.Fatalf("our launch must report hooks attached: %+v, %v", id, err)
	}
	// After a host restart the process runs `claude --resume <id>` only.
	info.Foreground[0].Argv = []string{"claude", "--resume", want[3]}
	id, _ = a.Identify(&herdr.Pane{PaneID: "w1:p1"}, info)
	if id.HooksAttached {
		t.Fatal("a restored process has no hooks")
	}
}
