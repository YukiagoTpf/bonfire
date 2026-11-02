package claude

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/agent"
)

func TestEffortPinnedBy(t *testing.T) {
	cfg, proj := t.TempDir(), t.TempDir()
	a := &Adapter{ConfigDir: cfg}
	ident := &agent.Identity{Cwd: proj}
	if by := a.EffortPinnedBy(ident); by != "" {
		t.Fatalf("pinned by %q with nothing set", by)
	}
	os.WriteFile(filepath.Join(cfg, "settings.json"), []byte(`{"env":{"ANTHROPIC_BASE_URL":"https://gw.example.com"}}`), 0o600)
	if by := a.EffortPinnedBy(ident); by != "" {
		t.Fatalf("pinned by %q", by)
	}
	// A project's local settings set it.
	os.MkdirAll(filepath.Join(proj, ".claude"), 0o700)
	os.WriteFile(filepath.Join(proj, ".claude", "settings.local.json"), []byte(`{"env":{"CLAUDE_CODE_EFFORT_LEVEL":"medium"}}`), 0o600)
	if by := a.EffortPinnedBy(ident); by != "CLAUDE_CODE_EFFORT_LEVEL=medium" {
		t.Fatalf("pinned by %q", by)
	}
	// The project's settings come before the user's.
	os.WriteFile(filepath.Join(cfg, "settings.json"), []byte(`{"env":{"CLAUDE_CODE_EFFORT_LEVEL":"high"}}`), 0o600)
	if by := a.EffortPinnedBy(ident); by != "CLAUDE_CODE_EFFORT_LEVEL=medium" {
		t.Fatalf("pinned by %q", by)
	}
	os.Remove(filepath.Join(proj, ".claude", "settings.local.json"))
	if by := a.EffortPinnedBy(ident); by != "CLAUDE_CODE_EFFORT_LEVEL=high" {
		t.Fatalf("pinned by %q", by)
	}
}
