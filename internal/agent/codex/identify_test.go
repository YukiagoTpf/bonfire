package codex

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/host/herdr"
)

func writeRollout(t *testing.T, home string, day time.Time, id, cwd string) string {
	t.Helper()
	dir := filepath.Join(home, "sessions", day.Format("2006"), day.Format("01"), day.Format("02"))
	os.MkdirAll(dir, 0o755)
	p := filepath.Join(dir, "rollout-"+day.Format("2006-01-02T15-04-05")+"-"+id+".jsonl")
	os.WriteFile(p, []byte(`{"timestamp":"x","type":"session_meta","payload":{"id":"`+id+`","cwd":"`+cwd+`"}}`+"\n"), 0o644)
	return p
}

func TestIdentify(t *testing.T) {
	home := t.TempDir()
	now := time.Now()
	reported := writeRollout(t, home, now.AddDate(0, 0, -3), "s-reported", "/home/me/a")
	latest := writeRollout(t, home, now, "s-latest", "/home/me/proj")
	old := writeRollout(t, home, now, "s-old", "/home/me/proj")
	// A long-running session in another folder, started days ago.
	longRunning := writeRollout(t, home, now.AddDate(0, 0, -4), "s-long", "/home/me/long")
	os.Chtimes(old, now.Add(-time.Hour), now.Add(-time.Hour))
	procs := &herdr.ProcessInfo{Foreground: []herdr.Process{{PID: 0, Argv0: "codex", Argv: []string{"codex"}}}}

	// herdr's report, even for an old session.
	pane := &herdr.Pane{PaneID: "w1:p1", Agent: "codex", Cwd: "/home/me/a", AgentSession: &herdr.AgentSession{Agent: "codex", Kind: "id", Value: "s-reported"}}
	id, err := Identify(home, pane, procs)
	if err != nil || id.SessionID != "s-reported" || id.Transcript != reported {
		t.Fatalf("reported: %+v %v", id, err)
	}
	// A report for a session in another directory came through Codex's
	// shared background service and belongs to another pane.
	pane = &herdr.Pane{PaneID: "w1:p5", Agent: "codex", Cwd: "/home/me/proj", AgentSession: &herdr.AgentSession{Agent: "codex", Kind: "id", Value: "s-reported"}}
	if id, _ := Identify(home, pane, procs); id.SessionID != "s-latest" {
		t.Fatalf("a report from another directory must be ignored: %+v", id)
	}
	// The newest rollout written in the directory.
	pane = &herdr.Pane{PaneID: "w1:p2", Agent: "codex", Cwd: "/home/me/proj"}
	id, err = Identify(home, pane, procs)
	if err != nil || id.SessionID != "s-latest" || id.Transcript != latest || id.Provisional {
		t.Fatalf("by directory: %+v %v", id, err)
	}
	if path, sid, err := FindByCwd(home, "/home/me/long", now.AddDate(0, 0, -5)); err != nil || sid != "s-long" || path != longRunning {
		t.Fatalf("long-running: %q %q %v", path, sid, err)
	}
	// `codex resume <id>`.
	resumed := &herdr.ProcessInfo{Foreground: []herdr.Process{{PID: 0, Argv0: "codex", Argv: []string{"codex", "resume", "s-old"}}}}
	if id, _ := Identify(home, pane, resumed); id.SessionID != "s-old" || id.Transcript != old {
		t.Fatalf("resume: %+v", id)
	}
	// Before the first turn there is no rollout yet.
	pane = &herdr.Pane{PaneID: "w1:p3", Agent: "codex", Cwd: "/home/me/fresh"}
	id, err = Identify(home, pane, procs)
	if err != nil || !id.Provisional || id.SessionID != "pane-w1:p3" || id.Transcript != "" {
		t.Fatalf("provisional: %+v %v", id, err)
	}
	if _, err := Identify(home, &herdr.Pane{PaneID: "w1:p4"}, &herdr.ProcessInfo{}); err == nil {
		t.Fatal("no codex in the pane")
	}
}

func TestLaunch(t *testing.T) {
	a := &Adapter{}
	spec, err := a.Launch(agent.LaunchRequest{Launcher: agent.Launcher{Command: []string{"codex", "-m", "fast"}}, ResumeSessionID: "s1", HookCommand: "x"})
	if err != nil || len(spec.Argv) != 5 || spec.Argv[3] != "resume" || spec.Argv[4] != "s1" || spec.SessionID != "s1" {
		t.Fatalf("spec %+v %v", spec, err)
	}
	if _, err := a.DecodeHook([]byte("{}")); err == nil {
		t.Fatal("codex hooks are not used")
	}
}

func TestForegroundResumeProofOverridesSharedServiceHint(t *testing.T) {
	home := t.TempDir()
	const cwd = "/home/me/project"
	const actual = "00000000-0000-7000-8000-000000000001"
	writeRollout(t, home, time.Now(), "other", cwd)
	pane := &herdr.Pane{PaneID: "w1:p1", Agent: "codex", Cwd: cwd, AgentSession: &herdr.AgentSession{Agent: "codex", Kind: "id", Value: "other"}}
	info := &herdr.ProcessInfo{Foreground: []herdr.Process{{PID: 1000, Argv0: "codex", Argv: []string{"codex", "-m", "fast", "resume", actual}}}}
	ad := &Adapter{Home: home}
	id, err := ad.Identify(pane, info)
	if err != nil || id.SessionID != actual || !id.PaneStartupProof {
		t.Fatalf("resume proof = %+v, %v", id, err)
	}
	for _, argv := range [][]string{
		{"codex", "--add-dir", "resume", actual},
		{"codex", "--", "resume", actual},
		{"codex", "resume", "a saved thread name"},
	} {
		info.Foreground[0].Argv = argv
		id, err = ad.Identify(pane, info)
		if err != nil || id.PaneStartupProof || id.SessionID != "other" {
			t.Fatalf("%q supplied false proof: %+v, %v", argv, id, err)
		}
	}
}
