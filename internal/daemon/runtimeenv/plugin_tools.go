package runtimeenv

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

func sessionToolsPath(stateDir, key string) string {
	return filepath.Join(sessionsDir(stateDir), safeFileKey(key)+".tools")
}

func (e *Env) sessionMCP(ctx context.Context, kind runtime.Kind, role pb.SessionRole, key string) *runtime.MCPConfig {
	if e.prepareMCP == nil {
		return nil
	}
	cfg := e.prepareMCP(ctx, role, sessionToolsPath(e.stateDir, key))
	if cfg != nil && len(cfg.Servers) > 0 && kind == runtime.KindPi {
		e.log.Info("plugin MCP servers skipped for Pi")
		removeUnregisteredMCP(cfg, false)
		return nil
	}
	return cfg
}

func removeUnregisteredMCP(cfg *runtime.MCPConfig, registered bool) {
	if !registered && cfg != nil && cfg.Dir != "" {
		_ = os.RemoveAll(cfg.Dir)
		if parent := filepath.Dir(cfg.Dir); strings.HasSuffix(filepath.Base(parent), ".tools") {
			_ = os.Remove(parent) // only when this is the last generation
		}
	}
}
