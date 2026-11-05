package hub

import (
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// Plugin boards (docs/protocol.md §11.11): a plugin's environment lists its
// columns (Env.board), each session says which it is in
// (SessionSummary.board_column). The hub keeps both as reported and passes
// a card's move on to the plugin.

// onBoardLocked reports whether a session's environment shows its sessions
// as cards on a board.
func (h *Hub) onBoardLocked(ref *pb.SessionRef) bool {
	e := h.envs[ref.GetMachineId()+"/"+ref.GetEnvId()]
	return e != nil && protocol.HasCap(e.Caps, protocol.EnvCapBoard) && len(e.GetBoard().GetColumns()) > 0
}

// onBoard is onBoardLocked for callers without the lock.
func (h *Hub) onBoard(ref *pb.SessionRef) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.onBoardLocked(ref)
}

// moveCard checks a move against the session's board and has its plugin
// make it. The session's column changes when the plugin reports it.
func (h *Hub) moveCard(req *pb.Envelope) (*pb.Envelope, error) {
	m := req.GetMoveCard()
	ref := m.GetSession()
	if err := h.checkMove(ref, m.GetColumn()); err != nil {
		return nil, err
	}
	return h.forwardSession(ref, req)
}

func (h *Hub) checkMove(ref *pb.SessionRef, column string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.sessions[sessionKey(ref)]
	e := h.envs[ref.GetMachineId()+"/"+ref.GetEnvId()]
	var col *pb.BoardColumn
	if e != nil {
		for _, c := range e.GetBoard().GetColumns() {
			if c.GetId() == column {
				col = c
				break
			}
		}
	}
	switch {
	case s == nil:
		return errNotFound("session")
	case e == nil || !protocol.HasCap(e.Caps, protocol.EnvCapBoard):
		return protocol.Errorf(protocol.CodeUnsupported, "this environment has no board")
	case len(e.GetBoard().GetColumns()) == 0:
		return protocol.Errorf(protocol.CodeInvalid, "this environment reports no board")
	case col == nil:
		return protocol.Errorf(protocol.CodeInvalid, "no column %q on this board", column)
	case !col.GetDroppable():
		return protocol.Errorf(protocol.CodeInvalid, "cards cannot be moved into %q", col.GetName())
	}
	return nil
}
