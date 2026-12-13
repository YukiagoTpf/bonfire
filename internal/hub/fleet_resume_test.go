package hub

import (
	"database/sql"
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

type resumeSink struct {
	ledger, resume bool
	got            *pb.FleetUpdate
}

func (s *resumeSink) supportsLedger() bool      { return s.ledger }
func (s *resumeSink) supportsFleetResume() bool { return s.resume }
func (s *resumeSink) supportsSpaces() bool      { return true }
func (s *resumeSink) push(e *pb.Envelope)       { s.got = e.GetFleetUpdate() }

func readSubscription(t *testing.T, h *Hub, since uint64, from *pb.FleetCursor, resume bool) *pb.FleetUpdate {
	t.Helper()
	s := &resumeSink{ledger: true, resume: resume}
	if err := h.subscribeFleetFrom(s, since, from); err != nil {
		t.Fatal(err)
	}
	h.drop(s)
	if s.got == nil || (s.got.Cursor != nil) != resume {
		t.Fatalf("missing frame or unexpected negotiation: %v", s.got)
	}
	return s.got
}

func publishFixture(t *testing.T, h *Hub, objects []proto.Message, deleted ...*pb.Deleted) {
	t.Helper()
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := h.publishWithLocked(objects, deleted, nil); err != nil {
		t.Fatal(err)
	}
}

func TestFleetResumeLive(t *testing.T) {
	th := newTestHub(t)
	c, w := th.clientWith(t, pb.DeviceRole_DEVICE_ROLE_OWNER, func(hello *pb.ClientHello) {
		hello.Capabilities = []string{protocol.CapFleetResume, protocol.CapSpaces}
	})
	if !protocol.HasCap(w.Capabilities, protocol.CapFleetResume) {
		t.Fatal("missing negotiated capability")
	}
	if _, err := c.call(t, subscribe("fleet", 1, "")); err != nil {
		t.Fatal(err)
	}
	base := c.take(t, 1)[0].GetFleetUpdate()
	if !base.Full || base.Cursor.GetEpoch() == "" || base.Cursor.Seq != 0 {
		t.Fatalf("initial snapshot: %v", base)
	}
	writeReceipt := func(tx *sql.Tx) error {
		_, err := tx.Exec("INSERT INTO changes(command_id,kind,key) VALUES('id','done','key')")
		return err
	}
	th.mu.Lock()
	err := th.publishWithLocked(nil, nil, writeReceipt)
	if err == nil {
		err = th.publishWithLocked([]proto.Message{&pb.Project{Id: "hidden"}, &pb.Persona{Family: "a"}}, nil, writeReceipt)
	}
	th.publishSpacesLocked()
	th.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	events := c.take(t, 3)
	prev := base.Cursor
	for i, seq := range []uint64{1, 4, 4} {
		u := events[i].GetFleetUpdate()
		if !proto.Equal(u.AfterCursor, prev) || u.Cursor.Seq != seq || len(u.Projects) != 0 || u.ReplaceSpaces != (i == 2) {
			t.Fatalf("event %d: %v", i, u)
		}
		prev = u.Cursor
	}
	sub := subscribe("fleet", 0, "")
	sub.GetSubscribe().FleetCursor = base.Cursor
	if _, err := c.call(t, sub); err != nil {
		t.Fatal(err)
	}
	u := c.take(t, 1)[0].GetFleetUpdate()
	if u.Full || !u.ReplaceSpaces || !proto.Equal(u.Cursor, prev) || len(u.Replay) != 1 || len(u.Replay[0].Projects) != 0 || len(u.Replay[0].Personas) != 1 {
		t.Fatalf("resume: %v", u)
	}
	// A broader view must also recover unchanged fields that were hidden.
	if !readSubscription(t, th.Hub, 0, prev, true).Full {
		t.Fatal("reused a different view")
	}
	old, welcome := th.clientWith(t, pb.DeviceRole_DEVICE_ROLE_OWNER, nil)
	if protocol.HasCap(welcome.Capabilities, protocol.CapFleetResume) {
		t.Fatal("unrequested capability")
	}
	sub.GetSubscribe().Since = u.Rev
	if _, err := old.call(t, sub); err != nil {
		t.Fatal(err)
	}
	if v := old.take(t, 1)[0].GetFleetUpdate(); v.Full || v.Cursor != nil || v.AfterCursor != nil || len(v.Replay) > 0 {
		t.Fatalf("legacy response: %v", v)
	}
}

func TestFleetResumeRestore(t *testing.T) {
	h := newTestHub(t).Hub
	write := func(h *Hub, id string) {
		publishFixture(t, h, []proto.Message{&pb.Persona{Family: "family", ImageId: id}})
	}
	write(h, "one")
	shared := readSubscription(t, h, 0, nil, true).Cursor
	backup := reloadHub(t, h.store)
	write(h, "two")
	newer := readSubscription(t, h, 0, nil, true).Cursor
	restarted := reloadHub(t, h.store)
	if u := readSubscription(t, restarted, 0, shared, true); u.Full || !proto.Equal(u.Cursor, newer) || len(u.Replay) != 1 {
		t.Fatalf("restart lost continuity: %v", u)
	}
	for _, id := range []string{"", "fork", "later"} {
		if id != "" {
			write(backup, id)
		}
		if u := readSubscription(t, backup, 0, newer, true); !u.Full || len(u.Personas) != 1 || u.Personas[0].ImageId == "two" {
			t.Fatalf("accepted cursor on divergent history: %v", u)
		}
	}
	if u := readSubscription(t, backup, 0, shared, true); u.Full || len(u.Replay) != 2 {
		t.Fatalf("lost shared prefix: %v", u)
	}
}

func TestFleetResumeLimits(t *testing.T) {
	for _, tc := range []struct {
		name        string
		count, size int
		corrupt     string
		full        bool
	}{
		{"empty", 0, 0, "", false},
		{"at count", fleetReplayRows, 0, "", false},
		{"over count", fleetReplayRows + 1, 0, "", true},
		{"large blob", 1, fleetReplayBytes + 1, "", true},
		{"envelope overhead", 1, fleetReplayBytes - 64, "", true},
		{"small blobs", 3, fleetReplayBytes / 2, "", true},
		{"pruned", 3, 0, "DELETE FROM changes WHERE seq=1", true},
		{"interior gap", 3, 0, "DELETE FROM changes WHERE seq=2", true},
		{"unknown kind", 3, 0, "UPDATE changes SET kind='future' WHERE seq=2", true},
		{"unknown removal", 3, 0, "UPDATE changes SET kind='future',deleted=1 WHERE seq=2", true},
		{"unknown receipt", 3, 0, "UPDATE changes SET kind='future',rev=NULL WHERE seq=2", true},
		{"malformed", 3, 0, "UPDATE changes SET data=X'ff' WHERE seq=2", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newTestHub(t).Hub
			base := readSubscription(t, h, 0, nil, true).Cursor
			var objs []proto.Message
			for i := range tc.count {
				objs = append(objs, &pb.Persona{Family: fmt.Sprint(i), ImageId: strings.Repeat("a", tc.size)})
			}
			publishFixture(t, h, objs)
			if tc.corrupt != "" {
				if _, err := h.store.db.Exec(tc.corrupt); err != nil {
					t.Fatal(err)
				}
			}
			u := readSubscription(t, h, 0, base, true)
			if u.Full != tc.full || u.Cursor.Seq != uint64(tc.count) || u.Full && (len(u.Replay) != 0 || len(u.Personas) != tc.count || u.AfterCursor != nil) {
				t.Fatalf("full=%v seq=%d replay=%d objects=%d", u.Full, u.Cursor.Seq, len(u.Replay), len(u.Personas))
			}
		})
	}
}

// Each replay passes through the real envelope codec and a fake client.
// The independent snapshot is read from objects after the same writes.
func TestFleetResumeRandom(t *testing.T) {
	th := newTestHub(t)
	r := rand.New(rand.NewPCG(7, 19))
	c, _ := th.clientWith(t, pb.DeviceRole_DEVICE_ROLE_OWNER, func(hello *pb.ClientHello) {
		hello.Capabilities = []string{protocol.CapFleetResume, protocol.CapLedger, protocol.CapRuntime, protocol.CapSpaces}
	})
	get := func(from *pb.FleetCursor) *pb.FleetUpdate {
		sub := subscribe("fleet", 0, "")
		sub.GetSubscribe().FleetCursor = from
		if _, err := c.call(t, sub); err != nil {
			t.Fatal(err)
		}
		u := c.take(t, 1)[0].GetFleetUpdate()
		if _, err := c.call(t, &pb.Envelope{Body: &pb.Envelope_Unsubscribe{Unsubscribe: &pb.Unsubscribe{Topic: "fleet"}}}); err != nil {
			t.Fatal(err)
		}
		return u
	}
	type cache map[string]proto.Message
	apply := func(m cache, u *pb.FleetUpdate) {
		for _, v := range u.Sessions {
			m["session/"+sessionKey(v.Ref)] = v
		}
		for _, v := range u.Projects {
			m["project/"+v.Id] = v
		}
		for _, v := range u.Tasks {
			m["task/"+v.Id] = v
		}
		for _, v := range u.Machines {
			m["machine/"+v.MachineId] = v
		}
		for _, v := range u.Envs {
			m["env/"+v.MachineId+"/"+v.EnvId] = v
		}
		for _, v := range u.Personas {
			m["persona/"+v.Family] = v
		}
		for _, v := range u.Interactions {
			m["interaction/"+v.Id] = v
		}
		for _, d := range u.Deleted {
			delete(m, d.Kind+"/"+d.Key)
		}
	}
	base := get(nil)
	got := cache{}
	for round := range 8 {
		for i := range 48 {
			key, val := fmt.Sprint(r.IntN(3)), fmt.Sprintf("%d-%d", round, i)
			kind := []string{kindMachine, kindEnv, kindSession, kindInteraction, kindPersona, kindProject, kindTask}[r.IntN(7)]
			var msg proto.Message
			switch kind {
			case kindMachine:
				msg = &pb.Machine{MachineId: key, Name: val}
			case kindEnv:
				msg = &pb.Env{MachineId: "m", EnvId: key, Name: val}
				key = "m/" + key
			case kindSession:
				key = "m/e/" + key
				msg = &pb.SessionSummary{Ref: splitKey(key), Title: val}
			case kindInteraction:
				msg = &pb.Interaction{Id: key, Title: val}
			case kindPersona:
				msg = &pb.Persona{Family: key, ImageId: val}
			case kindProject:
				msg = &pb.Project{Id: key, Name: val}
			case kindTask:
				msg = &pb.Task{Id: key, Goal: val, LeaderSessionId: key, ProjectId: key}
			}
			if r.IntN(3) == 0 {
				publishFixture(t, th.Hub, nil, &pb.Deleted{Kind: kind, Key: key})
			} else {
				publishFixture(t, th.Hub, []proto.Message{msg})
			}
		}
		delta := get(base.Cursor)
		if delta.Full || !proto.Equal(base.Cursor, delta.AfterCursor) || len(delta.Replay) != 48 {
			t.Fatalf("round %d: not a contiguous replay", round)
		}
		for _, batch := range delta.Replay {
			apply(got, batch)
		}
		base = get(nil)
		want := cache{}
		apply(want, base)
		if !base.Full || !proto.Equal(delta.Cursor, base.Cursor) || len(got) != len(want) {
			t.Fatalf("round %d: sizes %d vs %d", round, len(got), len(want))
		}
		for k, v := range want {
			if !proto.Equal(v, got[k]) {
				t.Fatalf("round %d: %s mismatch", round, k)
			}
		}
	}
}

func TestFleetResumeArchivedTask(t *testing.T) {
	h := newTestHub(t).Hub
	project := &pb.Project{Id: "p"}
	task := &pb.Task{Id: "t", ProjectId: project.Id, LeaderSessionId: "m/env/leader"}
	publishFixture(t, h, []proto.Message{project, task})
	h.retainProject(&h.ledger.projectIndex, project)
	h.ledger.retainTask(task)
	base := readSubscription(t, h, 0, nil, true)
	setActive := func(active bool) {
		h.mu.Lock()
		defer h.mu.Unlock()
		if err := h.setProjectActiveLocked(project, active); err != nil {
			t.Fatal(err)
		}
	}
	setActive(false)
	if hidden := readSubscription(t, h, 0, nil, true); len(hidden.Tasks) != 0 || len(hidden.Projects) != 0 {
		t.Fatal("archived project leaked into the snapshot")
	}
	setActive(true)
	u := readSubscription(t, h, 0, base.Cursor, true)
	if len(u.Replay) != 2 || len(u.Replay[0].Deleted) != 2 || len(u.Replay[0].Tasks) != 0 ||
		len(u.Replay[1].Tasks) != 1 || u.Replay[1].Tasks[0].Id != task.Id {
		t.Fatalf("expected removal then restoration: %v", u)
	}
}

func TestFleetResumePruneBoundary(t *testing.T) {
	h := newTestHub(t).Hub
	publishFixture(t, h, []proto.Message{&pb.Persona{Family: "first"}})
	base := readSubscription(t, h, 0, nil, true)
	publishFixture(t, h, []proto.Message{&pb.Persona{Family: "next"}})
	if _, err := h.store.db.Exec("DELETE FROM changes WHERE seq <= ?", base.Cursor.Seq); err != nil {
		t.Fatal(err)
	}
	if u := readSubscription(t, h, 0, base.Cursor, true); u.Full || len(u.Replay) != 1 {
		t.Fatalf("only the rows after the cursor are needed: %v", u)
	}
}

func TestFleetResumeBytes(t *testing.T) {
	h := newTestHub(t).Hub
	var fleet []proto.Message
	for i := range 200 {
		fleet = append(fleet, &pb.SessionSummary{Ref: splitKey(fmt.Sprintf("machine/native/session-%03d", i)), Agent: "claude",
			Title: fmt.Sprintf("Review build results %03d", i), WorkspaceName: "example", Cwd: "/home/me/project", ProjectId: "project",
			UpdatedAtMs: 1800000000000, HostStatus: pb.HostStatus_HOST_STATUS_WORKING})
	}
	publishFixture(t, h, fleet)
	base := readSubscription(t, h, 0, nil, true)
	for _, i := range []int{3, 100, 197} {
		s := fleet[i].(*pb.SessionSummary)
		s.Title = "Review complete"
		publishFixture(t, h, []proto.Message{s})
	}
	full := readSubscription(t, h, 0, nil, false)
	legacy := readSubscription(t, h, base.Rev, nil, false)
	resumed := readSubscription(t, h, 0, base.Cursor, true)
	empty := readSubscription(t, h, 0, resumed.Cursor, true)
	if resumed.Full || len(resumed.Replay) != 3 || len(legacy.Sessions) != 3 || len(full.Sessions) != 200 || empty.Full || len(empty.Replay) != 0 {
		t.Fatal("invalid fixture")
	}
	size := func(u *pb.FleetUpdate) int { return proto.Size(fleetEvent(u)) }
	t.Logf("protobuf bytes: full=%d legacy-delta=%d resumed=%d idle=%d", size(full), size(legacy), size(resumed), size(empty))
}
