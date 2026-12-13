package hub

import (
	"database/sql"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
)

const (
	changeLimit = 10000
	pruneBatch  = 512
)

// An effect is deleted in the transaction recording its result. Never
// collect outbox rows by age, even if their machine has been offline for
// longer than the receipt lifetime. Release the writer between batches.
func (s *Store) pruneCommands(now time.Time) error {
	if err := s.deleteBatches(`DELETE FROM commands WHERE rowid IN (
 SELECT rowid FROM commands c WHERE status!='pending' AND created_at<?
 AND NOT EXISTS (SELECT 1 FROM outbox o WHERE o.command_id=c.id) LIMIT ?)`,
		now.Add(-protocol.ReceiptLifetime).UnixMilli()); err != nil {
		return err
	}
	var oldest sql.NullInt64
	if err := s.db.QueryRow("SELECT (SELECT seq FROM changes ORDER BY seq DESC LIMIT 1 OFFSET ?)", changeLimit-1).Scan(&oldest); err != nil || !oldest.Valid {
		return err
	}
	return s.deleteBatches("DELETE FROM changes WHERE seq IN (SELECT seq FROM changes WHERE seq<? LIMIT ?)", oldest.Int64)
}

func (s *Store) deleteBatches(query string, cutoff int64) error {
	for {
		result, err := s.db.Exec(query, cutoff, pruneBatch)
		if err != nil {
			return err
		}
		if n, err := result.RowsAffected(); err != nil || n < pruneBatch {
			return err
		}
	}
}
