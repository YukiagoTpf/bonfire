package claude

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/agent/proc"
)

// effortEnv fixes Claude's thinking effort for the whole process: /effort
// still says it set the level, and nothing changes.
const effortEnv = "CLAUDE_CODE_EFFORT_LEVEL"

// EffortPinnedBy looks for CLAUDE_CODE_EFFORT_LEVEL where Claude takes it
// from: the process's environment (when the system lets it be read), and
// the env blocks of the settings files, which Claude adds to it
// (agent.PinnedEffort).
func (a *Adapter) EffortPinnedBy(ident *agent.Identity) string {
	if ident == nil {
		return ""
	}
	if v, ok := proc.Getenv(ident.PID, effortEnv); ok && v != "" {
		return effortEnv + "=" + v
	}
	// In Claude's order: the project's own, then the user's.
	var files []string
	if ident.Cwd != "" {
		files = append(files, filepath.Join(ident.Cwd, ".claude", "settings.local.json"), filepath.Join(ident.Cwd, ".claude", "settings.json"))
	}
	files = append(files, filepath.Join(a.ConfigDir, "settings.json"))
	for _, f := range files {
		if v := settingsEnv(f, effortEnv); v != "" {
			return effortEnv + "=" + v
		}
	}
	return ""
}

// settingsEnv reads one variable from a settings file's env block.
func settingsEnv(path, name string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	var s struct {
		Env map[string]any `json:"env"`
	}
	if json.Unmarshal(b, &s) != nil {
		return ""
	}
	if v, ok := s.Env[name].(string); ok {
		return v
	}
	return ""
}
