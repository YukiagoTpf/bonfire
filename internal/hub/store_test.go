package hub

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func openTestStore(t *testing.T) *Store {
	t.Helper()
	s, err := OpenStore(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestStoreFleetFeed(t *testing.T) {
	s := openTestStore(t)
	id, name, err := s.Init("home")
	if err != nil || len(id) != 10 || name != "home" {
		t.Fatalf("init: %q %q %v", id, name, err)
	}
	if again, _, _ := s.Init(""); again != id {
		t.Fatal("hub id must be stable")
	}

	r1, _ := s.Put([]Change{{kindMachine, "m1", &pb.Machine{MachineId: "m1", Name: "mac"}}})
	r2, _ := s.Put([]Change{{kindSession, "m1/native/claude:a", &pb.SessionSummary{Title: "a"}}})
	r3, _ := s.Put([]Change{{kindSession, "m1/native/claude:a", nil}})
	if !(r1 < r2 && r2 < r3) {
		t.Fatalf("revs %d %d %d", r1, r2, r3)
	}
	full, _ := s.Since(0)
	if len(full) != 1 || full[0].Kind != kindMachine {
		t.Fatalf("full snapshot must skip tombstones: %+v", full)
	}
	delta, _ := s.Since(r1)
	if len(delta) != 1 || !delta[0].Deleted || delta[0].Rev != r3 {
		t.Fatalf("delta since %d: %+v", r1, delta)
	}
}

func TestStoreItemsAndTurns(t *testing.T) {
	s := openTestStore(t)
	sk := "m1/native/claude:a"
	items := []*pb.Item{{Seq: 1, Text: "hi"}, {Seq: 2, Text: "there"}, {Seq: 3, Text: "!"}}
	turns := []*pb.Turn{{TurnId: "t1", SeqFrom: 1, SeqTo: 3}}
	if err := s.AppendItems(sk, false, items, turns, Stream{History: "h1", Cursor: "300", NextSeq: 4}); err != nil {
		t.Fatal(err)
	}
	st, _ := s.Stream(sk)
	if st.Cursor != "300" || st.NextSeq != 4 {
		t.Fatalf("stream %+v", st)
	}
	got, _ := s.Items(sk, 2, 0, 10)
	if len(got) != 2 || got[0].Text != "there" {
		t.Fatalf("items %v", got)
	}
	all, _ := s.Streams("m1/")
	if len(all) != 1 {
		t.Fatalf("streams %v", all)
	}
	if other, _ := s.Streams("m1_"); len(other) != 0 {
		t.Fatal("prefix match must escape LIKE wildcards")
	}
	// A rewritten transcript replaces everything.
	s.AppendItems(sk, true, []*pb.Item{{Seq: 1, Text: "new"}}, nil, Stream{History: "h2", Cursor: "10", NextSeq: 2})
	got, _ = s.Items(sk, 1, 0, 10)
	tr, _ := s.Turns(sk, 0, 10)
	if len(got) != 1 || got[0].Text != "new" || len(tr) != 0 {
		t.Fatalf("after reset: items %v turns %v", got, tr)
	}
}

func TestStorePairing(t *testing.T) {
	s := openTestStore(t)
	code, err := s.CreatePairCode(pb.DeviceRole_DEVICE_ROLE_MACHINE, "mac", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	d, token, err := s.RedeemPairCode(code, "darwin")
	if err != nil || d.Role != pb.DeviceRole_DEVICE_ROLE_MACHINE || d.ID[0] != 'm' || token == "" {
		t.Fatalf("redeem: %+v %v", d, err)
	}
	if _, _, err := s.RedeemPairCode(code, "darwin"); !errors.Is(err, ErrBadCode) {
		t.Fatal("codes are single-use")
	}
	got, _ := s.DeviceByToken(token)
	if got == nil || got.ID != d.ID {
		t.Fatalf("token lookup %+v", got)
	}
	s.RevokeDevice(d.ID)
	if got, err := s.DeviceByToken(token); got != nil || !errors.Is(err, ErrRevoked) {
		t.Fatal("revoked tokens must not authenticate")
	}
	expired, _ := s.CreatePairCode(pb.DeviceRole_DEVICE_ROLE_OWNER, "phone", -time.Second)
	if _, _, err := s.RedeemPairCode(expired, "ios"); !errors.Is(err, ErrBadCode) {
		t.Fatal("expired codes must fail")
	}
}

func TestStoreAddsColumns(t *testing.T) {
	// A hub from before push_targets.sandbox.
	path := filepath.Join(t.TempDir(), "hub.db")
	s, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`ALTER TABLE push_targets DROP COLUMN sandbox`); err != nil {
		t.Fatal(err)
	}
	s.Close()

	s, err = OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	code, err := s.CreatePairCode(pb.DeviceRole_DEVICE_ROLE_OWNER, "phone", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	dev, _, err := s.RedeemPairCode(code, "ios")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.PutPushTarget(PushTarget{DeviceID: dev.ID, Platform: pb.PushPlatform_PUSH_PLATFORM_APNS, Token: "tok", Prefs: &pb.PushPrefs{}, Sandbox: true}); err != nil {
		t.Fatal(err)
	}
	ts, err := s.PushTargets()
	if err != nil || len(ts) != 1 || !ts[0].Sandbox {
		t.Fatalf("targets %+v, %v", ts, err)
	}
}
