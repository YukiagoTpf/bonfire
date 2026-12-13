package hub

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func TestTroubleMetaRetention(t *testing.T) {
	store := openTestStore(t)
	now := time.Now().Truncate(time.Millisecond)
	seed := func(id string, at time.Time) []string {
		t.Helper()
		ms := strconv.FormatInt(at.UnixMilli(), 10)
		rows := map[string]string{
			"stall_push:m/e/" + id + "/" + ms:                  "1",
			"stall_actions:m/e/" + id + "/" + ms:               fmt.Sprintf("{\"Since\":%s,\"Dismissed\":true}", ms),
			"trouble_parent:m/e/" + id + "/1/" + ms + "/m/e/p": "1",
			"interrupt_push:session/m/e/" + id + "/" + ms:      "1",
			"interrupt_push:batch/m/e/" + id:                   ms,
			"interrupt_batch:m/" + id:                          fmt.Sprintf("{\"StartMs\":%s}", ms),
		}
		var keys []string
		for k, v := range rows {
			if err := store.SetMeta(k, v); err != nil {
				t.Fatal(err)
			}
			keys = append(keys, k)
		}
		return keys
	}
	check := func(keys []string, present bool) {
		t.Helper()
		for _, k := range keys {
			v, err := store.Meta(k)
			if err != nil || (v != "") != present {
				t.Errorf("meta %q = %q, %v, want present=%v", k, v, err, present)
			}
		}
	}
	old := seed("old", now.Add(-8*24*time.Hour))
	recent := seed("recent", now.Add(-time.Hour))
	const legacyBatch = "interrupt_push:batch/m/e/legacy"
	if err := store.SetMeta(legacyBatch, "1"); err != nil {
		t.Fatal(err)
	}
	if err := store.SetMeta("other:old", "1"); err != nil {
		t.Fatal(err)
	}
	h, err := New(store, nil)
	if err != nil {
		t.Fatal(err)
	}
	check(old, false)
	check(recent, true)
	check([]string{legacyBatch, "other:old"}, true)
	h.now = func() time.Time { return now }
	const newBatch = "interrupt_push:batch/m/e/new"
	if !h.claimTroubleNotice(newBatch, now.UnixMilli()) || h.claimTroubleNotice(newBatch, now.UnixMilli()) {
		t.Fatal("new batch was not claimed exactly once")
	}
	boundary := seed("boundary", now.Add(-7*24*time.Hour))
	old = seed("expired", now.Add(-7*24*time.Hour-time.Millisecond))
	h.sweep()
	check(old, false)
	check(boundary, true)
	now = now.Add(8 * 24 * time.Hour)
	h.sweep()
	check(recent, false)
	check(boundary, false)
	check([]string{legacyBatch, newBatch}, false)
	check([]string{"other:old"}, true)
	if h.claimTroubleNotice(newBatch, now.Add(-8*24*time.Hour).UnixMilli()) {
		t.Fatal("a replay recreated an expired delivery mark")
	}
}

func TestTroubleExpiredKeeperReplay(t *testing.T) {
	h := newTestHub(t)
	h.connect(t)
	row := troubleRow("keeper", pb.HostStatus_HOST_STATUS_WORKING)
	h.seedTeamMember(h.skey(row.SessionId), pb.SessionRole_SESSION_ROLE_KEEPER, "")
	row.StallStep, row.StalledSinceMs = 1, h.now().Add(-8*24*time.Hour).UnixMilli()
	key := stallActionKey(h.skey(row.SessionId), row.StalledSinceMs)
	if err := h.store.SetMeta(key, fmt.Sprintf("{\"Since\":%d,\"Attempted\":true}", row.StalledSinceMs)); err != nil {
		t.Fatal(err)
	}
	h.sweep()
	troubleReport(h, row)
	if v, err := h.store.Meta(key); err != nil || v != "" {
		t.Fatalf("expired automatic nudge was reserved again: %q, %v", v, err)
	}
	if s := h.fleet.session(h.skey(row.SessionId)); s.GetTrouble().GetSinceMs() != row.StalledSinceMs {
		t.Fatal("the current trouble is missing", s)
	}
}

func TestTroubleMetaSweepProgress(t *testing.T) {
	h, err := New(openTestStore(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := h.store.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for i := range 300 {
		for _, group := range []string{"a", "z"} {
			at := h.now()
			if group == "z" {
				at = at.Add(-8 * 24 * time.Hour)
			}
			key := fmt.Sprintf("stall_push:m/e/%s%03d/%d", group, i, at.UnixMilli())
			if _, err := tx.Exec("INSERT INTO meta(key,value) VALUES(?, '1')", key); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	count := func(group string) int {
		t.Helper()
		var n int
		if err := h.store.db.QueryRow("SELECT count(*) FROM meta WHERE key GLOB ?", "stall_push:m/e/"+group+"*").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	h.sweep()
	cursor, err := h.store.Meta(troublePruneCursor)
	if err != nil || !strings.HasPrefix(cursor, fmt.Sprintf("stall_push:m/e/a%03d/", troublePrunePage-1)) {
		t.Fatalf("unexpected first page boundary: %q, %v", cursor, err)
	}
	if count("z") == 0 {
		t.Fatal("one sweep processed the entire backlog")
	}
	// Even a restart before every subsequent tick must advance the cursor.
	for range 5 {
		h = reloadHub(t, h.store)
	}
	if count("z") != 0 || count("a") != 300 {
		t.Fatalf("after sweeps: %d expired and %d recent", count("z"), count("a"))
	}
}
