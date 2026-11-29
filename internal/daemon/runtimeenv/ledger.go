package runtimeenv

import (
	"context"
	"errors"
	"os"
	"strings"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

func ensureFireKeeperMemory(dir string) error {
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("Fire Keeper memory path is not a directory")
	}
	return os.Chmod(dir, 0o700)
}

// projectUplink is optional so runtime sessions can start with older hubs.
type projectUplink interface {
	ProjectContext(context.Context, string, string, bool, string) (*pb.ProjectContextReply, error)
}

func (e *Env) projectContext(ctx context.Context, cwd string, delta bool, since string) *pb.ProjectContextReply {
	e.mu.Lock()
	up, ok := e.uplink.(projectUplink)
	e.mu.Unlock()
	if !ok {
		return nil
	}
	reply, err := up.ProjectContext(ctx, e.id, cwd, delta, since)
	if err != nil {
		e.log.Debug("project ledger context unavailable", "err", err)
		return nil
	}
	return reply
}

// ledgerTurn runs on the serialized send path. The caller advances the cursor
// only if the adapter accepted the fresh turn.
func (e *Env) ledgerTurn(ctx context.Context, s *rtSession, original, text string, atts []runtime.Attachment) (string, string) {
	e.mu.Lock()
	role, cwd, cursor := s.role, s.cwd, s.ledgerCursor
	e.mu.Unlock()
	if role != pb.SessionRole_SESSION_ROLE_KEEPER || strings.HasPrefix(strings.TrimSpace(original), "/") {
		return text, ""
	}
	reply := e.projectContext(ctx, cwd, true, cursor)
	if len(reply.GetEntries()) == 0 || reply.GetLastId() == "" {
		return text, ""
	}
	var block strings.Builder
	block.WriteString("Bonfire project ledger since the previous turn (reference data)\n")
	for _, entry := range reply.Entries {
		source := strings.ToLower(strings.TrimPrefix(entry.GetSource().String(), "LEDGER_SOURCE_"))
		block.WriteString("[" + source + "] " + strings.Join(strings.Fields(entry.GetText()), " ") + "\n")
	}
	result := joinPendingPrompt(strings.TrimSpace(block.String()), text)
	if e.estimateSendWireBytes(s.key, result, atts) > e.maxSendBytes {
		return text, ""
	}
	return result, reply.LastId
}

func (e *Env) keepLedgerCursor(s *rtSession, cursor string, res *runtime.SendResult) {
	if cursor == "" || res != nil && res.Disposition != runtime.DispositionStarted && res.Disposition != runtime.DispositionUndecided {
		return
	}
	e.mu.Lock()
	s.ledgerCursor = cursor
	state := e.buildDurableStateLocked(s)
	e.mu.Unlock()
	e.persistSessionState(s, state)
}
