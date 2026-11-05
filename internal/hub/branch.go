package hub

import (
	"fmt"
	"slices"

	"google.golang.org/protobuf/proto"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// Going back in a conversation (docs/protocol.md §6.6): the transcript
// keeps what was left behind, and the daemon says where it was with a
// "branch" marker. The turns that started there are marked abandoned.

type branchCut struct{ from, at int64 }

func branchCuts(items []*pb.Item) []branchCut {
	var out []branchCut
	for _, it := range items {
		var c branchCut
		if it.Kind == pb.ItemKind_ITEM_KIND_MARKER && it.NoticeKind == "branch" {
			if _, err := fmt.Sscanf(it.Text, "%d %d", &c.from, &c.at); err == nil {
				out = append(out, c)
			}
		}
	}
	return out
}

// sourceOffset is the transcript offset in an item source "o<off>#<n>".
func sourceOffset(src string) (int64, bool) {
	var off int64
	_, err := fmt.Sscanf(src, "o%d#", &off)
	return off, err == nil
}

// abandonFrom marks a turn and the ones after it abandoned, once the agent
// went back to before it from the phone.
func (h *Hub) abandonFrom(ref *pb.SessionRef, turnID string) {
	skey := sessionKey(ref)
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.sessions[skey]
	if s == nil || h.streamLocked(skey, s) != nil {
		return
	}
	var gone []*pb.Turn
	for before := uint64(0); ; {
		page, err := h.store.Turns(skey, before, 20)
		if err != nil || len(page) == 0 {
			return // no such turn
		}
		at := slices.IndexFunc(page, func(t *pb.Turn) bool { return t.TurnId == turnID })
		from := 0
		if at >= 0 {
			from = at
		}
		for _, t := range page[from:] {
			if !t.Abandoned {
				t.Abandoned = true
				t.Rev++
				gone = append(gone, t)
			}
		}
		if at >= 0 {
			break
		}
		before = page[0].SeqFrom
	}
	if s.fold != nil && s.fold.cur != nil && slices.ContainsFunc(gone, func(t *pb.Turn) bool { return t.TurnId == s.fold.cur.TurnId }) {
		s.fold.cur.Abandoned = true
	}
	slices.SortFunc(gone, func(a, b *pb.Turn) int { return int(a.SeqFrom) - int(b.SeqFrom) })
	if err := h.store.AppendItems(skey, false, nil, gone, s.stream); err != nil {
		h.log.Warn("marking turns left behind failed", "session", skey, "err", err)
		return
	}
	if h.tallyEditsLocked(skey, s, gone, false) {
		h.publishLocked([]proto.Message{s.sum}, nil)
	}
	if len(gone) > 0 && len(s.subs) > 0 {
		s.pushLocked(&pb.Envelope{Body: &pb.Envelope_TurnUpdate{TurnUpdate: &pb.TurnUpdate{Session: ref, Turns: cloneTurns(gone)}}})
	}
}

// abandonLocked marks the turns the cuts left behind, among those of this
// report and (with stored) the latest stored, and returns the stored ones it
// changed.
func (h *Hub) abandonLocked(skey string, fresh []*pb.Turn, cuts []branchCut, stored bool) ([]*pb.Turn, error) {
	from := slices.MinFunc(cuts, func(a, b branchCut) int { return int(a.from - b.from) }).from
	left := func(t *pb.Turn) bool {
		off, ok := sourceOffset(t.SourceFrom)
		if !ok {
			// Stored before turns knew their source: ask the first item.
			items, err := h.store.Items(skey, t.SeqFrom, t.SeqFrom, 1)
			if err != nil || len(items) == 0 {
				return false
			}
			if off, ok = sourceOffset(items[0].Source); !ok {
				return false
			}
			t.SourceFrom = items[0].Source
		}
		for _, c := range cuts {
			if off >= c.from && off < c.at {
				return true
			}
		}
		return false
	}
	for _, t := range fresh {
		if !t.Abandoned && left(t) {
			t.Abandoned = true
			t.Rev++
		}
	}
	if !stored {
		return nil, nil
	}
	// Stored ones, newest first, back to one that starts before every cut.
	var changed []*pb.Turn
	before := uint64(0)
	if len(fresh) > 0 {
		before = fresh[0].SeqFrom
	}
	for range 10 {
		page, err := h.store.Turns(skey, before, 20)
		if err != nil || len(page) == 0 {
			return changed, err
		}
		for i := len(page) - 1; i >= 0; i-- {
			t := page[i]
			if slices.ContainsFunc(fresh, func(f *pb.Turn) bool { return f.TurnId == t.TurnId }) {
				continue
			}
			if !t.Abandoned && left(t) {
				t.Abandoned = true
				t.Rev++
				changed = append(changed, t)
			}
			if off, ok := sourceOffset(t.SourceFrom); ok && off < from {
				return changed, nil
			}
		}
		before = page[0].SeqFrom
	}
	return changed, nil
}
