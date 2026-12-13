package hub

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func TestOrchPruneOnStartup(t *testing.T) {
	s, err := OpenServerStore(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	old := time.Now().Add(-8 * 24 * time.Hour).UnixMilli()
	recent := time.Now().Add(-6 * 24 * time.Hour).UnixMilli()
	if _, err := s.db.Exec(`INSERT INTO commands(id,kind,session_key,status,created_at) VALUES
 ('expired','message','a','done',?1),('refusal','message','b','retryable',?1),
 ('result/old','result/send','a','done',?1),('recent','message','c','done',?2),
 ('waiting','message','d','pending',?1),('pending','message','e','pending',?1),
 ('referenced','message','f','done',?1)`, old, recent); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO outbox(id,command_id,session_key,kind,payload,available_at)
 VALUES ('work','waiting','d','send',X'00',1),('guarded','referenced','f','send',X'00',1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<10003)
 INSERT INTO changes(kind,key) SELECT 'session', i FROM n`); err != nil {
		t.Fatal(err)
	}
	if _, err := New(s, nil); err != nil {
		t.Fatal(err)
	}
	var receipts, protected, effects, changes, first, last int
	err = s.db.QueryRow(`SELECT (SELECT count(*) FROM commands),
 (SELECT count(*) FROM commands WHERE id IN ('recent','pending','waiting','referenced')),
 (SELECT count(*) FROM outbox), count(*), min(seq), max(seq) FROM changes`).Scan(&receipts, &protected, &effects, &changes, &first, &last)
	if err != nil || receipts != 4 || protected != 4 || effects != 2 || changes != 10000 || first != 4 || last != 10003 {
		t.Fatalf("receipts %d, protected %d, effects %d, changes %d [%d,%d], error %v", receipts, protected, effects, changes, first, last, err)
	}
}

func TestOrchPruneHourly(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, err := OpenServerStore(filepath.Join(t.TempDir(), "hub.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		h, err := New(s, nil)
		if err != nil {
			t.Fatal(err)
		}
		// These rows age out between startup and the first hourly tick.
		age := time.Now().Add(-7*24*time.Hour + 30*time.Minute).UnixMilli()
		if _, err := s.db.Exec(`WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<1100)
 INSERT INTO commands(id,kind,session_key,status,created_at) SELECT i,'message','a','done',? FROM n`, age); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go h.Run(ctx)
		check := func(want int) {
			t.Helper()
			synctest.Wait()
			var n int
			if err := s.db.QueryRow("SELECT count(*) FROM commands").Scan(&n); err != nil || n != want {
				t.Fatalf("receipts %d, want %d, error %v", n, want, err)
			}
		}
		check(1100)
		time.Sleep(59 * time.Minute)
		check(1100)
		time.Sleep(time.Minute)
		check(0)
		cancel()
		synctest.Wait()
	})
}

func TestOrchEffectReplayWindow(t *testing.T) {
	th := newTestHub(t)
	for _, tc := range []struct {
		id        string
		age       time.Duration
		attempts  int
		uncertain bool
	}{
		{"recent", 23 * time.Hour, 1, false},
		{"unattempted", 25 * time.Hour, 0, false},
		{"expired", 25 * time.Hour, 1, true},
	} {
		t.Run(tc.id, func(t *testing.T) {
			// No machine is connected. A replayable row must keep waiting,
			// except when the daemon may already have evicted its reply.
			tr := transition{command: command{ID: tc.id, Kind: "message"}}
			tr.enqueue("key", "send", &pb.Envelope{Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{Session: &pb.SessionRef{MachineId: "offline"}}}}, effectPlan{})
			th.mu.Lock()
			err := tr.finishLocked(th.Hub, nil, nil)
			th.mu.Unlock()
			if err != nil {
				t.Fatal(err)
			}
			e := tr.next
			e.created = time.Now().Add(-tc.age).UnixMilli()
			e.replayable, e.attempts = true, tc.attempts
			if err := th.attemptEffect(t.Context(), e); err != nil {
				t.Fatal(err)
			}
			status, _, err := th.store.receipt(tc.id)
			var pe *protocol.Error
			if tc.uncertain {
				if status != "done" || !errors.As(err, &pe) || !pe.Msg.InFlight {
					t.Fatalf("unsafe replay after expiry: status %q error %v", status, err)
				}
			} else if status != "pending" || err != nil {
				t.Fatalf("dropped recoverable row: status %q error %v", status, err)
			}
		})
	}
}
