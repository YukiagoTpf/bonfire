package hub

import (
	"database/sql"
	"errors"
	"math"
	"slices"

	"google.golang.org/protobuf/proto"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

const ledgerSchema = `
CREATE TABLE IF NOT EXISTS projects (
  id TEXT PRIMARY KEY, rev INTEGER NOT NULL, data BLOB NOT NULL
);
CREATE TABLE IF NOT EXISTS archived_projects (
  id TEXT PRIMARY KEY, data BLOB NOT NULL
);
CREATE TABLE IF NOT EXISTS project_keys (
  repo_key TEXT PRIMARY KEY, project_id TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS project_keys_project ON project_keys(project_id);
CREATE TABLE IF NOT EXISTS project_aliases (
  alias_id TEXT PRIMARY KEY, project_id TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS tasks (
  id TEXT PRIMARY KEY, project_id TEXT NOT NULL, leader_session_id TEXT NOT NULL UNIQUE,
  rev INTEGER NOT NULL, data BLOB NOT NULL
);
CREATE INDEX IF NOT EXISTS tasks_project ON tasks(project_id);
CREATE TABLE IF NOT EXISTS ledger_entries (
  seq INTEGER PRIMARY KEY, id TEXT NOT NULL UNIQUE, project_id TEXT NOT NULL,
  at_ms INTEGER NOT NULL, source INTEGER NOT NULL, text TEXT NOT NULL,
  ref TEXT NOT NULL, dedupe TEXT UNIQUE
);
CREATE INDEX IF NOT EXISTS ledger_entries_page ON ledger_entries(project_id, seq);
CREATE INDEX IF NOT EXISTS ledger_entries_source_ref ON ledger_entries(project_id, source, ref);
CREATE TABLE IF NOT EXISTS ledger_notes (
  id TEXT PRIMARY KEY, project_id TEXT NOT NULL, kind INTEGER NOT NULL,
  title TEXT NOT NULL, body TEXT NOT NULL, reviewed INTEGER NOT NULL,
  updated_at_ms INTEGER NOT NULL, rev INTEGER NOT NULL, deleted INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS ledger_notes_project ON ledger_notes(project_id, deleted, updated_at_ms);
CREATE TABLE IF NOT EXISTS ledger_note_history (
  note_id TEXT NOT NULL, rev INTEGER NOT NULL, at_ms INTEGER NOT NULL, by_actor TEXT NOT NULL,
  title TEXT NOT NULL, body TEXT NOT NULL, kind INTEGER NOT NULL, reviewed INTEGER NOT NULL,
  deleted INTEGER NOT NULL, PRIMARY KEY(note_id, rev)
);
CREATE TABLE IF NOT EXISTS ledger_handoffs (
  id TEXT PRIMARY KEY, session_id TEXT NOT NULL, project_id TEXT NOT NULL, state INTEGER NOT NULL, data BLOB NOT NULL
);
CREATE INDEX IF NOT EXISTS ledger_handoffs_project ON ledger_handoffs(project_id);
CREATE INDEX IF NOT EXISTS ledger_handoffs_state ON ledger_handoffs(state);
`

func (h *Hub) loadArchivedProjects() error {
	rows, err := h.store.db.Query("SELECT data FROM archived_projects")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var data []byte
		if err := rows.Scan(&data); err != nil {
			return err
		}
		p := &pb.Project{}
		if err := proto.Unmarshal(data, p); err != nil {
			return err
		}
		h.retainProject(&h.ledger.archived, p)
	}
	return rows.Err()
}

// loadProjectAliases reads the ids of projects merged into another one.
func (h *Hub) loadProjectAliases() error {
	rows, err := h.store.db.Query("SELECT alias_id, project_id FROM project_aliases")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var alias, project string
		if err := rows.Scan(&alias, &project); err != nil {
			return err
		}
		h.ledger.aliases[alias] = project
	}
	return rows.Err()
}

func archiveProject(tx *sql.Tx, p *pb.Project) error {
	data, err := proto.Marshal(p)
	if err != nil {
		return err
	}
	_, err = tx.Exec("INSERT INTO archived_projects (id, data) VALUES (?, ?)", p.Id, data)
	return err
}

func storeLedgerFleetObject(tx *sql.Tx, c Change, data []byte, rev uint64) error {
	switch c.Kind {
	case kindProject:
		if _, err := tx.Exec("DELETE FROM project_keys WHERE project_id = ?", c.Key); err != nil {
			return err
		}
		if c.Msg == nil {
			_, err := tx.Exec("DELETE FROM projects WHERE id = ?", c.Key)
			return err
		}
		if _, err := tx.Exec(`INSERT INTO projects (id, rev, data) VALUES (?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET rev=excluded.rev, data=excluded.data`, c.Key, rev, data); err != nil {
			return err
		}
		for _, key := range c.Msg.(*pb.Project).GetKeys() {
			if _, err := tx.Exec(`INSERT INTO project_keys (repo_key, project_id) VALUES (?, ?)
				ON CONFLICT(repo_key) DO UPDATE SET project_id=excluded.project_id`, key, c.Key); err != nil {
				return err
			}
		}
	case kindTask:
		if c.Msg == nil {
			_, err := tx.Exec("DELETE FROM tasks WHERE id = ?", c.Key)
			return err
		}
		t := c.Msg.(*pb.Task)
		_, err := tx.Exec(`INSERT INTO tasks (id, project_id, leader_session_id, rev, data) VALUES (?, ?, ?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET project_id=excluded.project_id, leader_session_id=excluded.leader_session_id,
			rev=excluded.rev, data=excluded.data`, t.Id, t.ProjectId, t.LeaderSessionId, rev, data)
		return err
	}
	return nil
}

func insertLedgerEntry(tx *sql.Tx, e *pb.LedgerEntry, dedupe string) (bool, error) {
	r, err := tx.Exec(`INSERT INTO ledger_entries (id, project_id, at_ms, source, text, ref, dedupe)
		VALUES (?, ?, ?, ?, ?, ?, NULLIF(?, '')) ON CONFLICT(dedupe) DO NOTHING`,
		e.Id, e.ProjectId, e.AtMs, e.Source, e.Text, e.Ref, dedupe)
	if err != nil {
		return false, err
	}
	n, err := r.RowsAffected()
	return n != 0, err
}

func insertGitLedgerEntry(tx *sql.Tx, e *pb.LedgerEntry) (bool, error) {
	// A legacy or merged entry may retain an older dedupe key. Its current
	// project and commit still identify it without changing its cursor.
	var exists bool
	err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM ledger_entries
		WHERE project_id = ? AND source = ? AND ref = ?)`, e.ProjectId, e.Source, e.Ref).Scan(&exists)
	if err != nil || exists {
		return false, err
	}
	return insertLedgerEntry(tx, e, "git:"+e.ProjectId+":"+e.Ref)
}

func (s *Store) ledgerAnchor(project, id string, fallback int64) (int64, error) {
	if id == "" {
		return fallback, nil
	}
	var seq int64
	err := s.db.QueryRow("SELECT seq FROM ledger_entries WHERE project_id = ? AND id = ?", project, id).Scan(&seq)
	if errors.Is(err, sql.ErrNoRows) {
		// V1 could split an entry from its Smith's project. V2 keeps a
		// project's entries together, so its cursors resolve directly above.
		state, metaErr := s.Meta(splitMarker)
		if metaErr != nil {
			return 0, metaErr
		}
		if state == splitV1 {
			err = s.db.QueryRow(`SELECT e.seq FROM project_split_moves m JOIN ledger_entries e ON e.id=m.id
				LEFT JOIN project_split_moves fold ON fold.kind='project' AND fold.id=m.original_id
				WHERE m.kind='entry' AND m.id=? AND COALESCE(fold.project_id, m.original_id)=?`, id, project).Scan(&seq)
		}
		if errors.Is(err, sql.ErrNoRows) {
			return 0, errNotFound("ledger cursor")
		}
	}
	return seq, err
}

func (s *Store) ledgerPage(p *pb.LedgerPage) (*pb.LedgerPageReply, error) {
	before, err := s.ledgerAnchor(p.ProjectId, p.BeforeId, math.MaxInt64)
	if err != nil {
		return nil, err
	}
	since, err := s.ledgerAnchor(p.ProjectId, p.SinceId, 0)
	if err != nil {
		return nil, err
	}
	limit := int(min(p.Limit, 100))
	if limit == 0 {
		limit = 20
	}
	rows, err := s.db.Query(`SELECT id, at_ms, source, text, ref FROM ledger_entries
		WHERE project_id = ? AND seq < ? AND seq > ? ORDER BY seq DESC LIMIT ?`, p.ProjectId, before, since, limit+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := &pb.LedgerPageReply{}
	for rows.Next() {
		if len(out.Entries) == limit {
			out.MoreBefore = true
			break
		}
		e := &pb.LedgerEntry{ProjectId: p.ProjectId}
		if err := rows.Scan(&e.Id, &e.AtMs, &e.Source, &e.Text, &e.Ref); err != nil {
			return nil, err
		}
		out.Entries = append(out.Entries, e)
	}
	return out, rows.Err()
}

func (s *Store) ledgerDelta(project, sinceID string) ([]*pb.LedgerEntry, error) {
	since, err := s.ledgerAnchor(project, sinceID, 0)
	// A persisted session can move to a different project or a new hub.
	// Start at the current project's recent entries if its old cursor is gone.
	if sinceID == "" || protocol.CodeOf(err) == protocol.CodeNotFound {
		page, err := s.ledgerPage(&pb.LedgerPage{ProjectId: project, Limit: 30})
		if err != nil {
			return nil, err
		}
		slices.Reverse(page.Entries)
		return page.Entries, nil
	}
	if err != nil {
		return nil, err
	}
	rows, err := s.db.Query(`SELECT id, at_ms, source, text, ref FROM ledger_entries
		WHERE project_id = ? AND seq > ? ORDER BY seq ASC LIMIT 30`, project, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var entries []*pb.LedgerEntry
	for rows.Next() {
		e := &pb.LedgerEntry{ProjectId: project}
		if err := rows.Scan(&e.Id, &e.AtMs, &e.Source, &e.Text, &e.Ref); err != nil {
			return nil, err
		}
		entries = append(entries, e)
	}
	return entries, rows.Err()
}

func (s *Store) briefNotes(project string) ([]*pb.LedgerNote, error) {
	rows, err := s.db.Query("SELECT "+noteFields+` FROM ledger_notes WHERE project_id = ? AND deleted = 0
		ORDER BY reviewed DESC, updated_at_ms DESC, id LIMIT 20`, project)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var notes []*pb.LedgerNote
	for rows.Next() {
		n, err := scanLedgerNote(rows)
		if err != nil {
			return nil, err
		}
		notes = append(notes, n)
	}
	return notes, rows.Err()
}

const noteFields = `id, project_id, kind, title, body, reviewed, updated_at_ms, rev, deleted`
const ledgerNotesMax = 500

func scanLedgerNote(row interface{ Scan(...any) error }) (*pb.LedgerNote, error) {
	n := &pb.LedgerNote{}
	return n, row.Scan(&n.Id, &n.ProjectId, &n.Kind, &n.Title, &n.Body, &n.Reviewed, &n.UpdatedAtMs, &n.Rev, &n.Deleted)
}

func (s *Store) ledgerNotes(project string) (*pb.LedgerNotesReply, error) {
	rows, err := s.db.Query("SELECT "+noteFields+" FROM ledger_notes WHERE project_id = ? AND deleted = 0 ORDER BY updated_at_ms DESC, id", project)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := &pb.LedgerNotesReply{}
	for rows.Next() {
		n, err := scanLedgerNote(rows)
		if err != nil {
			return nil, err
		}
		out.Notes = append(out.Notes, n)
	}
	return out, rows.Err()
}

func writeLedgerNote(tx *sql.Tx, n *pb.LedgerNote, actor string, review bool) error {
	if n.Id == "" {
		if n.Rev != 0 || n.Deleted {
			return invalidf("a new note cannot have a revision or be deleted")
		}
		var count int
		if err := tx.QueryRow("SELECT count(*) FROM ledger_notes WHERE project_id = ? AND deleted = 0", n.ProjectId).Scan(&count); err != nil {
			return err
		}
		if count >= ledgerNotesMax {
			return invalidf("too many active notes")
		}
		n.Id, n.Rev = ledgerID(), 1
		_, err := tx.Exec("INSERT INTO ledger_notes ("+noteFields+") VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)",
			n.Id, n.ProjectId, n.Kind, n.Title, n.Body, n.Reviewed, n.UpdatedAtMs, n.Rev, n.Deleted)
		return err
	}
	old, err := scanLedgerNote(tx.QueryRow("SELECT "+noteFields+" FROM ledger_notes WHERE project_id = ? AND id = ?", n.ProjectId, n.Id))
	if errors.Is(err, sql.ErrNoRows) {
		return errNotFound("note")
	}
	if err != nil {
		return err
	}
	if old.Rev != n.Rev || old.Deleted {
		return protocol.Errorf("conflict", "note changed; read it again")
	}
	if n.Deleted {
		n.Kind, n.Title, n.Body, n.Reviewed = old.Kind, old.Title, old.Body, old.Reviewed
	} else if !review {
		n.Reviewed = false
	}
	if _, err := tx.Exec(`INSERT INTO ledger_note_history
		(note_id, rev, at_ms, by_actor, title, body, kind, reviewed, deleted) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		old.Id, old.Rev, n.UpdatedAtMs, actor, old.Title, old.Body, old.Kind, old.Reviewed, old.Deleted); err != nil {
		return err
	}
	n.Rev++
	_, err = tx.Exec(`UPDATE ledger_notes SET kind=?, title=?, body=?, reviewed=?, updated_at_ms=?, rev=?, deleted=? WHERE id=?`,
		n.Kind, n.Title, n.Body, n.Reviewed, n.UpdatedAtMs, n.Rev, n.Deleted, n.Id)
	return err
}
