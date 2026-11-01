package claude

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCommands(t *testing.T) {
	home, proj := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	write := func(path, body string) {
		os.MkdirAll(filepath.Dir(path), 0o755)
		os.WriteFile(path, []byte(body), 0o644)
	}
	write(filepath.Join(home, ".claude/skills/deploy/SKILL.md"), "---\nname: deploy\ndescription: Ship it to the server\n---\n# Deploy\n")
	write(filepath.Join(home, ".claude/commands/standup.md"), "# Write today's standup\n\nSteps…\n")
	write(filepath.Join(proj, ".claude/commands/frontend/lint.md"), "---\ndescription: \"Lint the web app\"\n---\nRun the linter.\n")
	write(filepath.Join(proj, ".claude/commands/standup.md"), "Project standup\n") // the project's wins
	write(filepath.Join(proj, ".claude/skills/notes/README.md"), "not a skill\n")

	got := map[string][2]string{}
	var order []string
	for _, c := range (&Adapter{}).Commands(proj) {
		got[c.Name] = [2]string{c.Description, c.Kind}
		order = append(order, c.Name)
	}
	want := map[string][2]string{
		"compact":       {"压缩上下文", "builtin"},
		"deploy":        {"Ship it to the server", "skill"},
		"frontend:lint": {"Lint the web app", "custom"},
		"standup":       {"Project standup", "custom"},
	}
	for name, w := range want {
		if got[name] != w {
			t.Errorf("%s: %q, want %q", name, got[name], w)
		}
	}
	if _, ok := got["clear"]; ok {
		t.Error("/clear is offered")
	}
	if _, ok := got["notes"]; ok {
		t.Error("a directory without SKILL.md is a skill")
	}
	if order[0] != "compact" || order[len(order)-1] != "standup" {
		t.Errorf("order %v", order)
	}
}
