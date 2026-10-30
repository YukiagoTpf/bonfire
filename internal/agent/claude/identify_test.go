package claude

import (
	"os"
	"path/filepath"
	"testing"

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
