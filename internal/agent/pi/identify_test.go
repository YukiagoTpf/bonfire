package pi

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/host/herdr"
)

func writeSession(t *testing.T, dir, cwd, id string, mod time.Time) string {
	t.Helper()
	d := filepath.Join(dir, projectDir(cwd))
	os.MkdirAll(d, 0o755)
	p := filepath.Join(d, "2026-10-30T16-45-06-381Z_"+id+".jsonl")
	os.WriteFile(p, []byte(`{"type":"session","version":3,"id":"`+id+`","timestamp":"x","cwd":"`+cwd+`"}`+"\n"), 0o644)
	os.Chtimes(p, mod, mod)
	return p
}

func TestProjectDir(t *testing.T) {
	if got := projectDir("/home/me/my proj"); got != "--home-me-my proj--" {
		t.Fatal(got)
	}
	if got := projectDir(`C:\work\x`); got != "--C--work-x--" {
		t.Fatal(got)
	}
}

func TestIdentify(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	latest := writeSession(t, dir, "/home/me/proj", "s-new", now)
	writeSession(t, dir, "/home/me/proj", "s-old", now.Add(-time.Hour))
	other := writeSession(t, dir, "/home/me/other", "s-other", now)
	procs := &herdr.ProcessInfo{Foreground: []herdr.Process{{PID: 0, Name: "node", Argv0: "pi"}}}

	pane := &herdr.Pane{PaneID: "w1:p1", Agent: "pi", Cwd: "/home/me/proj"}
	id, err := Identify(dir, pane, procs, nil)
	if err != nil || id.SessionID != "s-new" || id.Transcript != latest {
		t.Fatalf("by directory: %+v %v", id, err)
	}
	// A session Bonfire started beside it, in another pane, is not this
	// pane's, though it was written last.
	if id, _ := Identify(dir, pane, procs, map[string]bool{"s-new": true}); id.SessionID != "s-old" {
		t.Fatalf("beside a session started by Bonfire: %+v", id)
	}
	// herdr's report counts only for the pane's own directory.
	pane.AgentSession = &herdr.AgentSession{Agent: "pi", Kind: "path", Value: other}
	if id, _ := Identify(dir, pane, procs, nil); id.SessionID != "s-new" {
		t.Fatalf("a report from another directory must be ignored: %+v", id)
	}
	pane = &herdr.Pane{PaneID: "w1:p2", Agent: "pi", Cwd: "/home/me/other", AgentSession: &herdr.AgentSession{Agent: "pi", Kind: "id", Value: "s-other"}}
	if id, _ := Identify(dir, pane, procs, nil); id.SessionID != "s-other" || id.Transcript != other {
		t.Fatalf("report: %+v", id)
	}
	// Before the first message there is no file.
	id, err = Identify(dir, &herdr.Pane{PaneID: "w1:p3", Agent: "pi", Cwd: "/home/me/fresh"}, procs, nil)
	if err != nil || !id.Provisional || id.SessionID != "pane-w1:p3" {
		t.Fatalf("provisional: %+v %v", id, err)
	}
	if p, err := FindTranscript(dir, "", "s-old"); err != nil || filepath.Base(p) != "2026-10-30T16-45-06-381Z_s-old.jsonl" {
		t.Fatalf("find: %q %v", p, err)
	}
}

func TestLaunch(t *testing.T) {
	a := &Adapter{}
	spec, _ := a.Launch(agent.LaunchRequest{Launcher: agent.Launcher{Command: []string{"pi"}}, SessionID: "s1"})
	if len(spec.Argv) != 3 || spec.Argv[1] != "--session-id" || spec.Argv[2] != "s1" || spec.SessionID != "s1" {
		t.Fatalf("new: %+v", spec)
	}
	spec, _ = a.Launch(agent.LaunchRequest{Launcher: agent.Launcher{Command: []string{"pi"}}, SessionID: "s1", ResumeSessionID: "s0"})
	if spec.Argv[2] != "s0" || spec.SessionID != "s0" {
		t.Fatalf("resume: %+v", spec)
	}
}
