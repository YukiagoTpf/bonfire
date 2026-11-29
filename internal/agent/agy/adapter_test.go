package agy

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/host/herdr"
)

const conversation = "203b7784-8ad0-4f04-8047-3cd490241b88"

func TestIdentify(t *testing.T) {
	ad := &Adapter{BrainDir: t.TempDir()}
	pane := &herdr.Pane{PaneID: "w1:p1", Agent: "agy", Cwd: "/home/me/project"}
	procs := &herdr.ProcessInfo{PaneID: pane.PaneID, Foreground: []herdr.Process{
		{PID: 23, Name: "agy", Cwd: "/home/me/actual"},
		{PID: 24, Name: "agy-helper"},
	}}
	pending, err := ad.Identify(pane, procs)
	if err != nil || !pending.Provisional || pending.SessionID != "pane-w1:p1" || pending.PID != 23 ||
		pending.Cwd != "/home/me/actual" || pending.Transcript != "" {
		t.Fatalf("pending = %#v, %v", pending, err)
	}
	pane.AgentSession = &herdr.AgentSession{Agent: "agy", Kind: "id", Source: sessionSource, Value: conversation}
	transcript := filepath.Join(ad.BrainDir, conversation, ".system_generated", "logs", "transcript_full.jsonl")
	identified, err := ad.Identify(pane, procs)
	if err != nil || identified.SessionID != conversation || identified.Provisional || identified.Transcript != "" {
		t.Fatalf("identity before transcript = %#v, %v", identified, err)
	}
	if err := os.MkdirAll(filepath.Dir(transcript), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(transcript, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	procs.Foreground[0].Name = `C:\Tools\agy.exe`
	identified, err = ad.Identify(pane, procs)
	if err != nil || identified.Transcript != transcript {
		t.Fatalf("identity with transcript = %#v, %v", identified, err)
	}
	for _, proc := range []herdr.Process{{Name: "zsh", PID: 23}, {Name: "agy", PID: 1}} {
		other := &herdr.ProcessInfo{Foreground: []herdr.Process{proc}}
		if _, err := ad.Identify(pane, other); err == nil {
			t.Errorf("accepted invalid foreground process %+v", proc)
		}
	}
	for _, report := range []herdr.AgentSession{
		{Agent: "agy", Kind: "id", Source: "herdr:other", Value: conversation},
		{Agent: "agy", Kind: "path", Source: sessionSource, Value: conversation},
		{Agent: "pi", Kind: "id", Source: sessionSource, Value: conversation},
		{Agent: "agy", Kind: "id", Source: sessionSource, Value: "../../elsewhere"},
	} {
		pane.AgentSession = &report
		if _, err := ad.Identify(pane, procs); err == nil {
			t.Errorf("accepted unbound conversation %+v", report)
		}
	}
}

func TestLaunch(t *testing.T) {
	ad := &Adapter{}
	cfg := agent.Launcher{
		Command: []string{"agy", "--sandbox", "--continue", "--conversation=old", "--model", "old", "--effort=medium", "--mode", "auto"},
		Env:     map[string]string{"AGY_LAUNCH_MARKER": "sandbox"},
	}
	spec, err := ad.Launch(agent.LaunchRequest{
		Launcher: cfg, ResumeSessionID: conversation, Model: "gemini-4-neon-low", Effort: "low", PermissionMode: "plan",
	})
	want := []string{"agy", "--sandbox", "--conversation", conversation, "--model=gemini-4-neon-low", "--effort=low", "--mode=plan"}
	if err != nil || !slices.Equal(spec.Argv, want) || spec.SessionID != conversation || spec.Env["AGY_LAUNCH_MARKER"] != "sandbox" {
		t.Fatalf("resume = %#v, %v", spec, err)
	}
	spec, err = ad.Launch(agent.LaunchRequest{Launcher: cfg})
	want = []string{"agy", "--sandbox", "--model", "old", "--effort=medium", "--mode", "auto"}
	if err != nil || !slices.Equal(spec.Argv, want) || spec.SessionID != "" {
		t.Fatalf("new session = %#v, %v", spec, err)
	}
	for _, req := range []agent.LaunchRequest{
		{ResumeSessionID: "../other"}, {Model: "--help"}, {Effort: "unknown"}, {PermissionMode: "danger-full-access"},
	} {
		if _, err := ad.Launch(req); err == nil {
			t.Errorf("accepted invalid launch %+v", req)
		}
	}
	if !slices.Equal(ad.InterruptKeys(), []string{"esc"}) || ad.ExitCommand() != "/exit" {
		t.Fatal("unexpected agy interrupt or exit")
	}
}

func TestModels(t *testing.T) {
	models := parseModels("Fetching available models...\ngemini-4-neon-low\tGemini 4 Neon (Low)\ngemini-4-neon-low\tDuplicate\n--bad\tSkip\n")
	if len(models) != 1 || models[0].GetLabel() != "gemini-4-neon-low" || models[0].GetDescription() != "Gemini 4 Neon (Low)" {
		t.Fatalf("models = %v", models)
	}
}
