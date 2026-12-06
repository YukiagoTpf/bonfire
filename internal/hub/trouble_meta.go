package hub

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"
)

const (
	troubleRetention   = 7 * 24 * time.Hour
	troublePrunePage   = 128
	troublePruneCursor = "trouble_prune_cursor"
)

func (h *Hub) pruneTroubleMeta(now time.Time) {
	if err := h.store.pruneTroubleMeta(now); err != nil {
		h.log.Warn("pruning trouble records failed", "err", err)
	}
}

type troubleMetaRow struct {
	key, value string
}

// All five ranges use the meta key index. The cursor advances past fresh
// rows as well as expired ones, including when the hub restarts mid-pass.
func troubleMetaPage(tx *sql.Tx, after string) ([]troubleMetaRow, error) {
	var page []troubleMetaRow
	for _, prefix := range []string{"interrupt_batch:", "interrupt_push:", "stall_actions:", "stall_push:", "trouble_parent:"} {
		// ';' immediately follows ':' in the key index's binary order.
		upper := strings.TrimSuffix(prefix, ":") + ";"
		if after >= upper {
			continue
		}
		rows, err := tx.Query("SELECT key, value FROM meta WHERE key > ? AND key < ? ORDER BY key LIMIT ?",
			max(prefix, after), upper, troublePrunePage-len(page))
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var r troubleMetaRow
			if err := rows.Scan(&r.key, &r.value); err != nil {
				rows.Close()
				return nil, err
			}
			page = append(page, r)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
		if len(page) == troublePrunePage {
			break
		}
	}
	return page, nil
}

func (r troubleMetaRow) since() int64 {
	switch {
	case strings.HasPrefix(r.key, "interrupt_batch:"):
		var b struct{ StartMs int64 }
		if json.Unmarshal([]byte(r.value), &b) == nil {
			return b.StartMs
		}
	case strings.HasPrefix(r.key, "interrupt_push:batch/"):
		ms, _ := strconv.ParseInt(r.value, 10, 64)
		return ms
	case strings.HasPrefix(r.key, "trouble_parent:"):
		// child machine/env/session, kind, since, parent machine/env/session.
		fields := strings.SplitN(r.key, "/", 6)
		if len(fields) == 6 {
			ms, _ := strconv.ParseInt(fields[4], 10, 64)
			return ms
		}
	default:
		// Stall actions, stall pushes and unbatched interruption pushes
		// all end in /since_ms, including records from previous versions.
		ms, _ := strconv.ParseInt(r.key[strings.LastIndexByte(r.key, '/')+1:], 10, 64)
		return ms
	}
	return 0
}

func (s *Store) pruneTroubleMeta(now time.Time) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var after string
	err = tx.QueryRow("SELECT value FROM meta WHERE key = ?", troublePruneCursor).Scan(&after)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	page, err := troubleMetaPage(tx, after)
	if err != nil {
		return err
	}
	cutoff := now.Add(-troubleRetention).UnixMilli()
	for _, r := range page {
		if r.value == "1" && strings.HasPrefix(r.key, "interrupt_push:batch/") {
			// Old opaque batch IDs carry no date. Keep the existing delivery
			// mark for seven days from the first time we can date it.
			_, err = tx.Exec("UPDATE meta SET value = ? WHERE key = ?", now.UnixMilli(), r.key)
		} else if at := r.since(); at > 0 && at < cutoff {
			_, err = tx.Exec("DELETE FROM meta WHERE key = ?", r.key)
		}
		if err != nil {
			return err
		}
	}
	if len(page) == troublePrunePage {
		_, err = tx.Exec("INSERT OR REPLACE INTO meta(key, value) VALUES(?, ?)", troublePruneCursor, page[len(page)-1].key)
	} else if after != "" {
		_, err = tx.Exec("DELETE FROM meta WHERE key = ?", troublePruneCursor)
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}
