package hub

import (
	"context"
	"database/sql"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/YukiagoTpf/bonfire/internal/daemon/effects"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func TestOrchCrashBoundaries(t *testing.T) {
	// Stop after admission, without running the worker.
	th := newTestHub(t)
	th.connectWith(t, effectDaemon)
	key := commandID("start", "owner", "admitted")
	tr := transition{command: command{ID: key, Kind: "start"}}
	th.mu.Lock()
	err := th.queueStartLocked(&tr, &pb.StartSession{MachineId: th.dev.ID, EnvId: "runtime"}, effectPlan{})
	if err == nil {
		err = tr.finishLocked(th.Hub, nil, nil)
	}
	th.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	var launches, deliveries atomic.Int32
	var snapshot *testHub
	// First restart delivers the committed row. Crash again after launch
	// and daemon receipt, before the hub can consume its result.
	for i := 0; i < 2; i++ {
		h := afterCommandRestart(t, th)
		d := h.connectWith(t, effectDaemon)
		journal := effects.New(home, "effects")
		reached, release := make(chan struct{}), make(chan struct{})
		d.mu.Lock()
		d.onRequest = func(req *pb.Envelope) (*pb.Envelope, error) {
			m := req.GetStartSession()
			if m == nil {
				return nil, nil
			}
			deliveries.Add(1)
			if m.EffectId != tr.next.id {
				t.Errorf("changed effect id %q", m.EffectId)
			}
			reply, err := journal.Do(t.Context(), m.EffectId, false, func() (*pb.Envelope, error) {
				launches.Add(1)
				return sessionStartReply(&pb.SessionSummary{Ref: &pb.SessionRef{EnvId: "runtime", SessionId: "claude:created"}}), nil
			})
			close(reached)
			<-release
			return reply, err
		}
		d.mu.Unlock()
		ctx, cancel := context.WithCancel(t.Context())
		stopped := make(chan struct{})
		go func() { h.runOutbox(ctx); close(stopped) }()
		select {
		case <-reached:
		case <-time.After(4 * time.Second):
			close(release)
			cancel()
			t.Fatal("restart did not deliver pending row")
		}
		if i == 0 {
			snapshot = afterCommandRestart(t, h)
			th = snapshot
		}
		close(release)
		waitFor(t, "stored command result", func() bool {
			status, rep, err := h.store.receipt(key)
			return err == nil && status == "done" && rep.GetSessionSummary().GetRef().GetSessionId() == "claude:created"
		})
		cancel()
		<-stopped
		var pending, results int
		err = h.store.db.QueryRow("SELECT (SELECT count(*) FROM outbox),(SELECT count(*) FROM commands WHERE id=?)", "result/"+tr.next.id).Scan(&pending, &results)
		if err != nil || pending != 0 || results != 1 {
			t.Fatalf("pending %d results %d error %v", pending, results, err)
		}
	}
	if deliveries.Load() != 2 || launches.Load() != 1 {
		t.Fatalf("%d deliveries, %d physical launches", deliveries.Load(), launches.Load())
	}
}

func TestOrchAtomicEscalation(t *testing.T) {
	r := keeperLeaderWorker(t)
	key := r.skey("claude:k")
	orig := r.fleet.session(key)
	if _, err := r.store.db.Exec(`CREATE TRIGGER fail_receipt BEFORE INSERT ON commands WHEN NEW.kind='escalate'
 BEGIN SELECT RAISE(ABORT,'injected failure'); END`); err != nil {
		t.Fatal(err)
	}
	ask := &pb.TeamRequest{RequestId: "same", Op: &pb.TeamRequest_Escalate{Escalate: &pb.TeamEscalate{Text: "choose"}}}
	if _, err := r.team(t, "claude:k", ask); err == nil {
		t.Fatal("did not fail transaction")
	}
	if r.sum("claude:k").Escalation != nil || !proto.Equal(orig, r.fleet.session(key)) {
		t.Fatal("rolled-back escalation visible")
	}
	if _, err := r.store.db.Exec("DROP TRIGGER fail_receipt"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.team(t, "claude:k", ask); err != nil {
		t.Fatal(err)
	}
	first := r.sum("claude:k")
	if first.GetEscalation().GetText() != "choose" {
		t.Fatalf("no escalation: %v", first)
	}
	if _, err := r.team(t, "claude:k", ask); err != nil || !proto.Equal(first, r.sum("claude:k")) {
		t.Fatalf("escalation applied twice: %v", err)
	}
	var n int
	if err := r.store.db.QueryRow(`SELECT count(*) FROM changes x JOIN commands c ON c.id=x.command_id
 WHERE x.key=? AND x.rev=? AND c.status='done'`, key, first.Rev).Scan(&n); err != nil || n != 1 {
		t.Fatalf("committed changes=%d err=%v", n, err)
	}
}

func TestOrchBacksUpOldStore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	s, err := OpenServerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.SetMeta("fixture", "preserved"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec("DROP TABLE outbox; DROP TABLE commands; DROP TABLE changes"); err != nil {
		t.Fatal(err)
	}
	s.Close()
	for range 2 {
		s, err = OpenServerStore(path)
		if err != nil {
			t.Fatal(err)
		}
		s.Close()
	}
	backups, err := filepath.Glob(path + ".before-commands-*")
	if err != nil || len(backups) != 1 {
		t.Fatalf("backups %v err %v", backups, err)
	}
	db, err := sql.Open("sqlite", "file:"+backups[0]+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var v string
	if err = db.QueryRow("SELECT value FROM meta WHERE key='fixture' AND NOT EXISTS (SELECT 1 FROM sqlite_schema WHERE name='commands')").Scan(&v); err != nil || v != "preserved" {
		t.Fatalf("backup %s %v", v, err)
	}
}

func TestOrchPendingDuplicateAndOrder(t *testing.T) {
	th := newTestHub(t)
	d := th.connectWith(t, effectDaemon)
	d.send(t, sessionsReport(&pb.DaemonSession{SessionId: "a", HostStatus: pb.HostStatus_HOST_STATUS_IDLE}))
	waitFor(t, "ready", func() bool { return th.fleet.session(th.skey("a")) != nil })
	entered, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	d.mu.Lock()
	d.onRequest = func(req *pb.Envelope) (*pb.Envelope, error) {
		if m := req.GetSendMessage(); m != nil {
			if calls.Add(1) == 1 {
				close(entered)
				<-release
			}
		}
		return nil, nil
	}
	d.mu.Unlock()
	errs := make(chan error, 3)
	send := func(id string) {
		_, err := th.sendMessage(&pb.SendMessage{Session: splitKey(th.skey("a")), Text: id, ClientMsgId: id})
		errs <- err
	}
	go send("one")
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("first send missing")
	}
	go send("one")
	go send("two")
	waitFor(t, "two rows", func() bool {
		var n int
		return th.store.db.QueryRow("SELECT count(*) FROM outbox").Scan(&n) == nil && n == 2
	})
	if calls.Load() != 1 {
		t.Error("second send overtook the first")
	}
	close(release)
	for range 3 {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	if calls.Load() != 2 || (<-d.sends).Text != "one" || (<-d.sends).Text != "two" {
		t.Error("send ordering or dedupe")
	}
}
