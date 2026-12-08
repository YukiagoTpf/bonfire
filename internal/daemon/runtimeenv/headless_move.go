package runtimeenv

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	codexstore "github.com/YukiagoTpf/bonfire/internal/agent/codex"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/codex"
)

func (e *Env) validateHeadlessResume(ctx context.Context, ad runtime.Adapter, launcher runtime.LauncherConfig, cwd, nativeID string) error {
	ref := runtime.SessionRef{Agent: launcher.Agent, NativeID: nativeID}
	canonical := ref.SessionID()
	e.mu.Lock()
	owner, inUse := e.activeNative[canonical]
	existing := e.sessions[canonical]
	conflict := inUse && (existing == nil || !existing.sleeping || existing.key != owner)
	e.mu.Unlock()
	if conflict {
		return mapRuntimeErrorLog(e.log, runtime.ErrSessionInUse)
	}

	host := preflightStoreHost{e.storeHost(launcher)}
	found, err := headlessResumeInStore(ctx, ad, host, ref, cwd)
	switch {
	case found && err == nil:
		return nil
	case err != nil && !errors.Is(err, runtime.ErrNotFound):
		return mapRuntimeErrorLog(e.log, err)
	default:
		return protocol.Errorf(protocol.CodeNotFound, "这台电脑上 %s 的记录里找不到这段对话", launcher.Agent)
	}
}

func headlessResumeInStore(ctx context.Context, ad runtime.Adapter, host runtime.Host, ref runtime.SessionRef, cwd string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if _, ok := ad.(*codex.Adapter); ok {
		// Codex's discovery list starts app-server and only returns the newest
		// threads. Look up the rollout directly, including older threads.
		return codexResumeInStore(host.BaseEnv(), ref.NativeID, cwd)
	}
	sessions, err := ad.ListSessions(ctx, host, runtime.SessionFilter{Cwd: cwd})
	if err != nil {
		return false, err
	}
	for _, session := range sessions {
		if session.Ref == ref && sameStoreDir(cwd, session.Cwd) {
			return true, nil
		}
	}
	return false, nil
}

func codexResumeInStore(env map[string]string, id, cwd string) (bool, error) {
	home := env["CODEX_HOME"]
	if home == "" {
		home = filepath.Join(cmp.Or(env["HOME"], env["USERPROFILE"]), ".codex")
		if !filepath.IsAbs(home) {
			return false, runtime.ErrNotFound
		}
	}
	path, err := codexstore.FindTranscript(home, id)
	if err != nil {
		return false, runtime.ErrNotFound
	}
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, runtime.ErrNotFound
	}
	if err != nil {
		return false, err
	}
	defer f.Close()
	line := bufio.NewScanner(f)
	line.Buffer(make([]byte, 64<<10), 4<<20)
	if !line.Scan() {
		return false, line.Err()
	}
	var record struct {
		Type    string `json:"type"`
		Payload struct {
			ID  string `json:"id"`
			Cwd string `json:"cwd"`
		} `json:"payload"`
	}
	err = json.Unmarshal(line.Bytes(), &record)
	return err == nil && record.Type == "session_meta" && record.Payload.ID == id &&
		sameStoreDir(cwd, record.Payload.Cwd), nil
}

func sameStoreDir(cwd, stored string) bool {
	if !filepath.IsAbs(stored) {
		return false
	}
	if filepath.Clean(stored) == cwd {
		return true
	}
	a, err := os.Stat(cwd)
	if err != nil {
		return false
	}
	b, err := os.Stat(stored)
	return err == nil && os.SameFile(a, b)
}

// A preflight may read files but may never start an agent, even if an
// adapter's general-purpose discovery normally uses a subprocess.
type preflightStoreHost struct{ runtime.Host }

func (preflightStoreHost) Spawn(context.Context, string, runtime.LaunchSpec) (runtime.SpawnResult, error) {
	return runtime.SpawnResult{}, runtime.ErrUnsupported
}

func (preflightStoreHost) RunOnce(context.Context, runtime.LaunchSpec) ([]byte, []byte, int, error) {
	return nil, nil, -1, runtime.ErrUnsupported
}

func (preflightStoreHost) Exec(context.Context, runtime.LaunchSpec) (runtime.ExecStream, error) {
	return nil, runtime.ErrUnsupported
}
