package hub

import (
	"database/sql"
	"errors"
	"fmt"

	"google.golang.org/protobuf/proto"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

const (
	fleetReplayRows  = 256
	fleetReplayBytes = 256 << 10
)

type fleetMark struct {
	seq   uint64
	epoch string
}

func readFleetHead(tx *sql.Tx) (fleetMark, error) {
	var head fleetMark
	err := tx.QueryRow("SELECT seq,epoch FROM fleet_marks ORDER BY seq DESC LIMIT 1").Scan(&head.seq, &head.epoch)
	return head, err
}

// The first negotiated subscription initializes the live watermark. Read
// its successor inside the write transaction, after any command receipt.
func (h *Hub) nextFleetMarkLocked(tx *sql.Tx) (fleetMark, error) {
	if h.fleetHead.epoch == "" {
		return fleetMark{}, nil
	}
	return readFleetHead(tx)
}

func (h *Hub) cursor(mark fleetMark, f fleetCaps) *pb.FleetCursor {
	// Changing view can reveal previously filtered fields with no new writes.
	return &pb.FleetCursor{Seq: mark.seq, Epoch: fmt.Sprintf("%s/%s/%t/%t/%t", h.ID, mark.epoch, f.runtime, f.ledger, f.spaces)}
}

func fleetEvent(u *pb.FleetUpdate) *pb.Envelope {
	return &pb.Envelope{V: protocol.Version, Body: &pb.Envelope_FleetUpdate{FleetUpdate: u}}
}

// A nil update advances past a receipt-only commit. Relay state is
// ephemeral and can change without advancing the database checkpoint.
func (h *Hub) pushFleetLocked(upd *pb.FleetUpdate, head fleetMark) {
	prev := h.fleetHead
	h.fleetHead = head
	events := map[fleetCaps]*pb.Envelope{}
	for s := range h.fleet {
		f := fleetFeatures(s)
		if (upd == nil && !f.resume) || (upd.GetReplaceSpaces() && !f.spaces) {
			continue
		}
		ev := events[f]
		if ev == nil {
			view := upd
			if upd == nil {
				view = &pb.FleetUpdate{Rev: h.rev}
			} else if upd.ReplaceSpaces && !f.resume {
				view = &pb.FleetUpdate{Rev: h.rev, Spaces: upd.Spaces}
			} else {
				view = h.fleetViewLocked(upd, f)
			}
			if f.resume {
				view = proto.CloneOf(view)
				view.AfterCursor, view.Cursor = h.cursor(prev, f), h.cursor(head, f)
			}
			ev = fleetEvent(view)
			events[f] = ev
		}
		s.push(ev)
	}
}

func (h *Hub) subscribeFleetFrom(s sink, since uint64, cursor *pb.FleetCursor) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	f := fleetFeatures(s)
	if f.resume || since > h.rev || since < h.store.TombstoneFloor() {
		since = 0
	}
	// Pin the log during pruning. Hold mu through registration so a live
	// commit cannot slip between the initial frame and the subscription.
	tx, err := h.store.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var upd *pb.FleetUpdate
	var head fleetMark
	if f.resume {
		head, err = readFleetHead(tx)
		if err != nil {
			return err
		}
		upd, err = h.replayFleetLocked(tx, f, cursor, head)
		if err != nil {
			return err
		}
	}
	if upd == nil {
		objs, err := fleetObjects(tx, since)
		if err != nil {
			return err
		}
		upd = &pb.FleetUpdate{Rev: h.rev, Full: since == 0}
		for _, o := range objs {
			if err := h.appendFleetObject(upd, o); err != nil {
				return err
			}
		}
		if upd.Full && f.spaces {
			upd.Spaces = h.linkedSpacesLocked()
		}
		if f.resume {
			upd.Cursor = h.cursor(head, f)
		}
		upd = h.fleetViewLocked(upd, f)
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if f.resume {
		h.fleetHead = head
	}
	s.push(fleetEvent(upd))
	h.fleet[s] = true
	return nil
}

// Return nil for a snapshot before publishing any part of an unsafe or
// oversized interval. Raw rows bound work even for a heavily filtered view.
func (h *Hub) replayFleetLocked(tx *sql.Tx, f fleetCaps, from *pb.FleetCursor, head fleetMark) (*pb.FleetUpdate, error) {
	if from == nil || from.Seq > head.seq || head.seq-from.Seq > fleetReplayRows {
		return nil, nil
	}
	base := fleetMark{seq: from.Seq}
	err := tx.QueryRow("SELECT epoch FROM fleet_marks WHERE seq=?", from.Seq).Scan(&base.epoch)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if from.Epoch != h.cursor(base, f).Epoch {
		return nil, nil
	}
	u := &pb.FleetUpdate{Rev: h.rev, Cursor: h.cursor(head, f), AfterCursor: from}
	if f.spaces {
		u.Spaces, u.ReplaceSpaces = h.linkedSpacesLocked(), true
	}
	// Avoid fetching even a single oversized blob. The encoded envelope
	// check below also accounts for framing, keys, cursors and relay state.
	rows, err := tx.Query(`SELECT seq,coalesce(rev,0),kind,key,deleted,coalesce(length(data),0),
 CASE WHEN length(data)<=? THEN data END FROM changes WHERE seq>? AND seq<=? ORDER BY seq`, fleetReplayBytes, from.Seq, head.seq)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	seq, remaining := from.Seq, fleetReplayBytes
	var batch *pb.FleetUpdate
	for rows.Next() {
		var o Object
		var next uint64
		var n int
		if err := rows.Scan(&next, &o.Rev, &o.Kind, &o.Key, &o.Deleted, &n, &o.Data); err != nil {
			return nil, err
		}
		remaining -= n
		if next != seq+1 || remaining < 0 {
			return nil, nil
		}
		seq = next
		if o.Rev == 0 {
			switch o.Kind {
			case "done", "retryable", "pending":
				continue
			default:
				return nil, nil
			}
		}
		switch o.Kind {
		case kindMachine, kindEnv, kindSession, kindInteraction, kindPersona, kindProject, kindTask:
		default:
			return nil, nil
		}
		if (!o.Deleted && n == 0) || (batch != nil && o.Rev < batch.Rev) || o.Rev > h.rev {
			return nil, nil
		}
		if batch == nil || batch.Rev != o.Rev {
			batch = &pb.FleetUpdate{Rev: o.Rev}
			u.Replay = append(u.Replay, batch)
		}
		if err := h.appendFleetObject(batch, o); err != nil {
			return nil, nil
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if seq != head.seq {
		return nil, nil
	}
	for i, b := range u.Replay {
		u.Replay[i] = h.fleetViewLocked(b, f)
	}
	if proto.Size(fleetEvent(u)) > fleetReplayBytes {
		return nil, nil
	}
	return u, nil
}

func (h *Hub) appendFleetObject(upd *pb.FleetUpdate, o Object) error {
	if o.Deleted {
		upd.Deleted = append(upd.Deleted, &pb.Deleted{Kind: o.Kind, Key: o.Key})
		return nil
	}
	var err error
	switch o.Kind {
	case kindMachine:
		m := &pb.Machine{}
		err = proto.Unmarshal(o.Data, m)
		upd.Machines = append(upd.Machines, m)
	case kindEnv:
		m := &pb.Env{}
		err = proto.Unmarshal(o.Data, m)
		upd.Envs = append(upd.Envs, m)
	case kindSession:
		m := &pb.SessionSummary{}
		err = proto.Unmarshal(o.Data, m)
		upd.Sessions = append(upd.Sessions, m)
	case kindInteraction:
		m := &pb.Interaction{}
		err = proto.Unmarshal(o.Data, m)
		upd.Interactions = append(upd.Interactions, m)
	case kindPersona:
		m := &pb.Persona{}
		err = proto.Unmarshal(o.Data, m)
		upd.Personas = append(upd.Personas, m)
	case kindProject:
		m := &pb.Project{}
		err = proto.Unmarshal(o.Data, m)
		upd.Projects = append(upd.Projects, m)
	case kindTask:
		m := &pb.Task{}
		err = proto.Unmarshal(o.Data, m)
		h.ledger.appendFleetTask(upd, m)
	}
	return err
}
