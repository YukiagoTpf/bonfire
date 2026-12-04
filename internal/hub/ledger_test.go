package hub

import (
	"context"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

const (
	ledgerOwner   = pb.DeviceRole_DEVICE_ROLE_OWNER
	ledgerLimited = pb.DeviceRole_DEVICE_ROLE_LIMITED
	ledgerIdle    = pb.HostStatus_HOST_STATUS_IDLE
)

func ledgerClient(t *testing.T, h *testHub, role pb.DeviceRole) *fakeClient {
	t.Helper()
	client, welcome := h.clientWith(t, role, func(m *pb.ClientHello) { m.Capabilities = []string{protocol.CapLedger} })
	if !protocol.HasCap(welcome.Capabilities, protocol.CapLedger) {
		t.Fatal("hub did not advertise ledger")
	}
	return client
}

func ledgerSession(id, repo, dir string) *pb.DaemonSession {
	return &pb.DaemonSession{SessionId: id, RepoKey: proto.String(repo), Cwd: dir, WorkspaceName: "workspace",
		Agent: "claude", Launcher: "claude", Title: id, HostStatus: ledgerIdle, PaneId: id}
}

func waitProject(t *testing.T, h *testHub, id string) string {
	t.Helper()
	var project string
	waitFor(t, "session project", func() bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		if s := h.sessions[h.skey(id)]; s != nil {
			project = s.sum.ProjectId
		}
		return project != ""
	})
	return project
}

func callLedger(t *testing.T, c *fakeClient, req *pb.Envelope) *pb.Envelope {
	t.Helper()
	got, err := c.call(t, req)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func addLedgerRequest(id, text string) *pb.Envelope {
	return &pb.Envelope{Body: &pb.Envelope_AddLedgerEntry{AddLedgerEntry: &pb.AddLedgerEntry{ProjectId: id, Text: text}}}
}

func ledgerPageRequest(id, before, since string, limit uint32) *pb.Envelope {
	return &pb.Envelope{Body: &pb.Envelope_LedgerPage{LedgerPage: &pb.LedgerPage{ProjectId: id, BeforeId: before, SinceId: since, Limit: limit}}}
}

func saveLedgerRequest(id string, note *pb.LedgerNote) *pb.Envelope {
	return &pb.Envelope{Body: &pb.Envelope_SaveLedgerNote{SaveLedgerNote: &pb.SaveLedgerNote{ProjectId: id, Note: note}}}
}

func noteListRequest(id string) *pb.Envelope {
	return &pb.Envelope{Body: &pb.Envelope_LedgerNotes{LedgerNotes: &pb.LedgerNotes{ProjectId: id}}}
}

func TestLedgerProjectsRequestsAndMerge(t *testing.T) {
	h := newTestHub(t)
	d := h.connect(t)
	primary := ledgerSession("claude:a", "example.com/team/primary", "/home/me/primary")
	copy := ledgerSession("claude:b", primary.GetRepoKey(), "/home/me/primary/src")
	extra := ledgerSession("claude:c", "example.com/team/extra", "/home/me/extra")
	seedProject(t, h, "native", primary.Cwd, primary.GetRepoKey())
	seedProject(t, h, "native", extra.Cwd, extra.GetRepoKey())
	d.send(t, sessionsReport(primary, copy, extra))
	a, b, c := waitProject(t, h, primary.SessionId), waitProject(t, h, copy.SessionId), waitProject(t, h, extra.SessionId)
	if a != b || a == c {
		t.Fatalf("repository identity assigned %s %s %s", a, b, c)
	}
	owner := ledgerClient(t, h, ledgerOwner)
	limited := ledgerClient(t, h, ledgerLimited)
	old := h.client(t, ledgerOwner)
	callLedger(t, old, subscribe("fleet", 0, ""))
	oldFleet := old.take(t, 1)[0].GetFleetUpdate()
	if len(oldFleet.GetProjects()) != 0 || oldFleet.GetSessions()[0].ProjectId != "" {
		t.Fatal("unnegotiated wire fields")
	}
	if _, err := old.call(t, ledgerPageRequest(a, "", "", 0)); code(err) != protocol.CodeUnsupported {
		t.Fatalf("legacy request: %v", err)
	}
	callLedger(t, owner, subscribe("fleet", 0, ""))
	full := owner.take(t, 1)[0].GetFleetUpdate()
	if len(full.GetProjects()) != 2 || full.GetProjects()[0].Rev == 0 {
		t.Fatal(full)
	}
	callLedger(t, owner, subscribe("ledger/"+a, 0, ""))
	callLedger(t, owner, subscribe("ledger/"+c, 0, ""))
	entry1 := callLedger(t, limited, addLedgerRequest(a, "first")).GetLedgerEntry()
	entry2 := callLedger(t, owner, addLedgerRequest(a, "second")).GetLedgerEntry()
	for _, ev := range owner.take(t, 2) {
		if ev.GetLedgerUpdate().GetProjectId() != a || len(ev.GetLedgerUpdate().GetEntries()) != 1 {
			t.Fatal(ev)
		}
	}
	if page := callLedger(t, owner, ledgerPageRequest(a, "", "", 1)).GetLedgerPageReply(); !page.MoreBefore || page.Entries[0].Id != entry2.Id {
		t.Fatal(page)
	}
	if page := callLedger(t, owner, ledgerPageRequest(a, entry2.Id, "", 20)).GetLedgerPageReply(); len(page.Entries) != 1 || page.Entries[0].Id != entry1.Id {
		t.Fatal(page)
	}
	if page := callLedger(t, owner, ledgerPageRequest(a, "", entry1.Id, 20)).GetLedgerPageReply(); len(page.Entries) != 1 || page.Entries[0].Id != entry2.Id {
		t.Fatal(page)
	}
	if _, err := owner.call(t, ledgerPageRequest(c, entry1.Id, "", 20)); code(err) != protocol.CodeNotFound {
		t.Fatalf("cross-project cursor: %v", err)
	}
	n := callLedger(t, owner, saveLedgerRequest(a, &pb.LedgerNote{Kind: pb.LedgerNoteKind_LEDGER_NOTE_KIND_DECISION, Title: "Choice", Body: "original"})).GetLedgerNote()
	original := proto.CloneOf(n)
	n.Body, n.Reviewed = "revised", true
	n = callLedger(t, owner, saveLedgerRequest(a, n)).GetLedgerNote()
	if n.Rev != 2 || !n.Reviewed {
		t.Fatal(n)
	}
	if _, err := owner.call(t, saveLedgerRequest(a, original)); code(err) != "conflict" {
		t.Fatalf("stale note revision: %v", err)
	}
	var body string
	if err := h.store.db.QueryRow("SELECT body FROM ledger_note_history WHERE note_id=? AND rev=1", n.Id).Scan(&body); err != nil || body != "original" {
		t.Fatal(body, err)
	}
	owner.take(t, 2)
	rename := &pb.Envelope{Body: &pb.Envelope_RenameProject{RenameProject: &pb.RenameProject{ProjectId: c, Name: "Destination"}}}
	if _, err := limited.call(t, rename); code(err) != protocol.CodeForbidden {
		t.Fatal(err)
	}
	if p := callLedger(t, owner, rename).GetProject(); p.Name != "Destination" || p.Rev <= full.Rev {
		t.Fatal(p)
	}
	owner.take(t, 1)
	merge := &pb.Envelope{Body: &pb.Envelope_MergeProjects{MergeProjects: &pb.MergeProjects{SourceId: a, TargetId: c}}}
	if _, err := limited.call(t, merge); code(err) != protocol.CodeForbidden {
		t.Fatal(err)
	}
	got := callLedger(t, owner, merge).GetProject()
	if got.Id != c || len(got.Keys) != 1 || len(got.Locations) != 1 || got.Locations[0].Dir != extra.Cwd {
		t.Fatal(got)
	}
	changes := owner.take(t, 3)
	fleet := changes[0].GetFleetUpdate()
	deleted := fleet.GetDeleted()
	if len(deleted) != 1 || deleted[0].Key != a || deleted[0].Kind != kindProject || len(fleet.GetSessions()) != 2 ||
		changes[1].GetLedgerUpdate().GetMergedInto() != c || !changes[2].GetLedgerUpdate().GetRefetch() {
		t.Fatalf("merge events %v", changes)
	}
	if result := callLedger(t, owner, noteListRequest(c)).GetLedgerNotesReply(); len(result.Notes) != 1 || result.Notes[0].ProjectId != c || result.Notes[0].Id != n.Id {
		t.Fatal(result)
	}
	if page := callLedger(t, owner, ledgerPageRequest(c, "", "", 0)).GetLedgerPageReply(); len(page.Entries) != 2 || page.Entries[1].Id != entry1.Id {
		t.Fatal(page)
	}
	n.Deleted = true
	callLedger(t, owner, saveLedgerRequest(c, n))
	if result := callLedger(t, owner, noteListRequest(c)).GetLedgerNotesReply(); len(result.Notes) != 0 {
		t.Fatal(result)
	}
	owner.take(t, 1)
	callLedger(t, owner, &pb.Envelope{Body: &pb.Envelope_Unsubscribe{Unsubscribe: &pb.Unsubscribe{Topic: "ledger/" + c}}})
	callLedger(t, owner, addLedgerRequest(c, "after unsubscribe"))
	owner.mu.Lock()
	defer owner.mu.Unlock()
	if len(owner.evs) != 0 {
		t.Fatalf("continued receiving after unsubscribe: %v", owner.evs)
	}
}

func TestLedgerTaskDedupeAndAgentPermissions(t *testing.T) {
	r := newTeamRig(t)
	keeper := ledgerSession("claude:k", "example.com/team/repo", "/home/me/repo")
	seedProject(t, r.testHub, "native", keeper.Cwd, keeper.GetRepoKey())
	r.put(t, keeper)
	project := waitProject(t, r.testHub, keeper.SessionId)
	r.setRole(t, keeper.SessionId, pb.SessionRole_SESSION_ROLE_KEEPER)
	spawned, err := r.team(t, keeper.SessionId, spawn(pb.SessionRole_SESSION_ROLE_LEADER, "parser", "write the parser"))
	if err != nil {
		t.Fatal(err)
	}
	leader := spawned.Members[0].Ref.SessionId
	call := func(sid string, op *pb.AgentLedgerRequest) (*pb.AgentLedgerReply, error) {
		reply, err := r.team(t, sid, &pb.TeamRequest{Op: &pb.TeamRequest_Ledger{Ledger: op}})
		return reply.GetLedger(), err
	}
	task := func(sid string, edit *pb.EditTask) (*pb.Task, error) {
		rep, err := call(sid, &pb.AgentLedgerRequest{Operation: &pb.AgentLedgerRequest_Task{Task: edit}})
		return rep.GetTask(), err
	}
	working := &pb.EditTask{Change: &pb.EditTask_State{State: pb.TaskState_TASK_STATE_WORKING}}
	if _, err := task(keeper.SessionId, working); code(err) != protocol.CodeForbidden {
		t.Fatalf("keeper can edit task: %v", err)
	}
	tk, err := task(leader, working)
	if err != nil || tk.ProjectId != project || tk.Goal != "write the parser" || tk.LeaderSessionId != r.skey(leader) {
		t.Fatal(tk, err)
	}
	for range 2 {
		for _, edit := range []*pb.EditTask{
			working,
			{Change: &pb.EditTask_Criterion{Criterion: "unit tests pass"}},
			{Change: &pb.EditTask_Met{Met: 1}},
			{Change: &pb.EditTask_Tools{Tools: &pb.TaskTools{Tools: []string{"go test"}}}},
			{Change: &pb.EditTask_Evidence{Evidence: &pb.TaskEvidence{Blob: &pb.Attachment{BlobId: strings.Repeat("a", 32), Name: "result.txt"}, Note: "passing"}}},
		} {
			tk, err = task(leader, edit)
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	if len(tk.Acceptance.Criteria) != 1 || !tk.Acceptance.Criteria[0].Met || len(tk.Acceptance.Evidence) != 1 || len(tk.Acceptance.Tools) != 1 {
		t.Fatal(tk)
	}
	save := &pb.AgentLedgerRequest{Operation: &pb.AgentLedgerRequest_Save{Save: &pb.SaveLedgerNote{Note: &pb.LedgerNote{
		Title: "Rule", Kind: pb.LedgerNoteKind_LEDGER_NOTE_KIND_CONVENTION, Reviewed: true,
	}}}}
	if _, err := call(leader, save); code(err) != protocol.CodeForbidden {
		t.Fatal(err)
	}
	n, err := call(keeper.SessionId, save)
	if err != nil || n.GetNote().GetReviewed() {
		t.Fatal(n, err)
	}
	if _, err := call(leader, &pb.AgentLedgerRequest{Operation: &pb.AgentLedgerRequest_Page{Page: &pb.LedgerPage{ProjectId: "elsewhere"}}}); code(err) != protocol.CodeForbidden {
		t.Fatal(err)
	}
	owner := ledgerClient(t, r.testHub, ledgerOwner)
	callLedger(t, owner, subscribe("fleet", 0, ""))
	fleet := owner.take(t, 1)[0].GetFleetUpdate()
	if len(fleet.Tasks) != 1 || fleet.Tasks[0].Rev != tk.Rev {
		t.Fatal(fleet)
	}
	page := callLedger(t, owner, ledgerPageRequest(project, "", "", 0)).GetLedgerPageReply()
	if len(page.Entries) != 4 {
		t.Fatalf("expected create, working, met and evidence once each: %v", page)
	}
	r.put(t, ledgerSession(leader, keeper.GetRepoKey(), keeper.Cwd))
	waitFor(t, "leader report", func() bool { return r.sum(leader).GetHostStatus() == ledgerIdle })
	r.put(t, &pb.DaemonSession{SessionId: leader, HostStatus: pb.HostStatus_HOST_STATUS_NOT_RUNNING})
	waitFor(t, "task is done after Leader ends", func() bool {
		r.mu.Lock()
		defer r.mu.Unlock()
		return r.findTaskLocked(r.skey(leader)).GetState() == pb.TaskState_TASK_STATE_DONE
	})
	target := ledgerSession("claude:target", "example.com/team/target", "/home/me/target")
	seedProject(t, r.testHub, "native", target.Cwd, target.GetRepoKey())
	r.put(t, target)
	destination := waitProject(t, r.testHub, target.SessionId)
	callLedger(t, owner, &pb.Envelope{Body: &pb.Envelope_MergeProjects{MergeProjects: &pb.MergeProjects{
		SourceId: project, TargetId: destination,
	}}})
	waitFor(t, "moved task on fleet", func() bool {
		owner.mu.Lock()
		defer owner.mu.Unlock()
		for _, ev := range owner.evs {
			for _, task := range ev.GetFleetUpdate().GetTasks() {
				if task.Id == tk.Id && task.ProjectId == destination {
					return true
				}
			}
		}
		return false
	})
	r.mu.Lock()
	defer r.mu.Unlock()
	if got := r.findTaskLocked(r.skey(leader)); got.ProjectId != destination || got.Id != tk.Id {
		t.Fatal(got)
	}
}

func TestLedgerEndTurnDigestDeduplicates(t *testing.T) {
	h := newTestHub(t)
	d := h.connect(t)
	s := ledgerSession("claude:digest", "example.com/team/repo", "/home/me/repo")
	seedProject(t, h, "native", s.Cwd, s.GetRepoKey())
	d.send(t, sessionsReport(s))
	p := waitProject(t, h, s.SessionId)
	turn := &pb.Turn{TurnId: "turn-a", SeqFrom: 1, EndedAtMs: 1234}
	if err := h.store.PutTurn(h.skey(s.SessionId), turn); err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{"finished tests", "updated finished tests", "finished tests"} {
		report := proto.CloneOf(s)
		report.TurnDigest, report.TurnDigestSeq = line, 1
		h.mu.Lock()
		h.applyTurnDigestLocked(h.skey(s.SessionId), h.sessions[h.skey(s.SessionId)], report)
		h.mu.Unlock()
	}
	owner := ledgerClient(t, h, ledgerOwner)
	page := callLedger(t, owner, ledgerPageRequest(p, "", "", 0)).GetLedgerPageReply()
	if len(page.Entries) != 1 || page.Entries[0].Text != s.Title+": finished tests" || page.Entries[0].AtMs != 1234 {
		t.Fatal(page)
	}
}

func TestLedgerFireKeeperAndHandoff(t *testing.T) {
	h := newTestHub(t)
	d := h.connectWith(t, func(m *pb.DaemonHello) {
		m.Capabilities = append(m.Capabilities, protocol.CapRuntime)
		m.Envs[0].HostKind = runtimeHostKind
	})
	var starts []*pb.StartSession
	d.mu.Lock()
	d.onRequest = func(req *pb.Envelope) (*pb.Envelope, error) {
		start := req.GetStartSession()
		if start == nil {
			return nil, nil
		}
		id := "claude:fire"
		if start.Role == pb.SessionRole_SESSION_ROLE_KEEPER {
			id = "claude:smith"
		}
		d.mu.Lock()
		starts = append(starts, start)
		d.mu.Unlock()
		return &pb.Envelope{Body: &pb.Envelope_SessionSummary{SessionSummary: &pb.SessionSummary{
			Ref: &pb.SessionRef{SessionId: id}, HostStatus: ledgerIdle, Cwd: start.Cwd,
		}}}, nil
	}
	d.mu.Unlock()
	seedProject(t, h, "native", "/home/me/repo", "example.com/team/repo")
	d.send(t, sessionsReport(ledgerSession("claude:solo", "example.com/team/repo", "/home/me/repo")))
	p := waitProject(t, h, "claude:solo")
	owner := ledgerClient(t, h, ledgerOwner)
	limited := ledgerClient(t, h, ledgerLimited)
	start := &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{
		MachineId: h.dev.ID, EnvId: "native", Role: fireKeeperRole, Cwd: "/home/me/fire-keeper",
	}}}
	if _, err := limited.call(t, start); code(err) != protocol.CodeForbidden {
		t.Fatal(err)
	}
	if s := callLedger(t, owner, start).GetSessionSummary(); s.Role != fireKeeperRole || s.ProjectId != "" {
		t.Fatal(s)
	}
	if _, err := owner.call(t, start); code(err) != "conflict" {
		t.Fatal(err)
	}
	resume := proto.CloneOf(start)
	resume.GetStartSession().Role = pb.SessionRole_SESSION_ROLE_UNSPECIFIED
	resume.GetStartSession().ResumeAgentSessionId = "fire"
	if _, err := owner.call(t, resume); code(err) != protocol.CodeInvalid {
		t.Fatal(err)
	}
	agent := func(id string, request *pb.AgentLedgerRequest) (*pb.AgentLedgerReply, error) {
		t.Helper()
		reply, err := d.conn.Call(context.Background(), &pb.Envelope{Body: &pb.Envelope_TeamRequest{TeamRequest: &pb.TeamRequest{
			EnvId: "native", SessionId: id, Op: &pb.TeamRequest_Ledger{Ledger: request},
		}}})
		return reply.GetTeamReply().GetLedger(), err
	}
	if _, err := agent("claude:fire", &pb.AgentLedgerRequest{Operation: &pb.AgentLedgerRequest_Add{Add: &pb.AddLedgerEntry{ProjectId: p, Text: "not allowed"}}}); code(err) != protocol.CodeForbidden {
		t.Fatal(err)
	}
	if _, err := agent("claude:fire", &pb.AgentLedgerRequest{Operation: &pb.AgentLedgerRequest_Notes{Notes: &pb.LedgerNotes{ProjectId: "repo"}}}); err != nil {
		t.Fatal(err)
	}
	readFleet := func(id string) (*pb.FleetUpdate, error) {
		res, err := d.conn.Call(context.Background(), &pb.Envelope{Body: &pb.Envelope_TeamRequest{TeamRequest: &pb.TeamRequest{
			EnvId: "native", SessionId: id, Op: &pb.TeamRequest_Ledger{Ledger: &pb.AgentLedgerRequest{
				Operation: &pb.AgentLedgerRequest_Fleet{Fleet: true},
			}},
		}}})
		return res.GetTeamReply().GetLedgerFleet(), err
	}
	if _, err := readFleet("claude:solo"); code(err) != protocol.CodeForbidden {
		t.Fatal(err)
	}
	h.mu.Lock()
	h.machines["linked:machine"] = &pb.Machine{MachineId: "linked:machine", HubId: "linked"}
	h.mu.Unlock()
	if f, err := readFleet("claude:fire"); err != nil || len(f.GetProjects()) != 1 || len(f.GetMachines()) != 1 || len(f.GetSessions()) != 2 {
		t.Fatal(f, err)
	}
	draft := func(text string) *pb.Handoff {
		t.Helper()
		r, err := agent("claude:fire", &pb.AgentLedgerRequest{Operation: &pb.AgentLedgerRequest_Draft{Draft: &pb.DraftHandoff{Project: "repo", Text: text}}})
		if err != nil {
			t.Fatal(err)
		}
		return r.GetHandoff()
	}
	a := draft("first")
	if a.GetState() != pb.HandoffState_HANDOFF_STATE_DRAFT || draft("first").Id != a.Id {
		t.Fatal(a)
	}
	if len(callLedger(t, owner, ledgerPageRequest(p, "", "", 0)).GetLedgerPageReply().Entries) != 0 {
		t.Fatal("draft wrote an entry before confirmation")
	}
	confirmation := &pb.Envelope{Body: &pb.Envelope_ConfirmHandoff{ConfirmHandoff: &pb.ConfirmHandoff{HandoffId: a.Id}}}
	if _, err := limited.call(t, confirmation); code(err) != protocol.CodeForbidden {
		t.Fatal(err)
	}
	confirm := func(id string) *pb.Handoff {
		t.Helper()
		return callLedger(t, owner, &pb.Envelope{Body: &pb.Envelope_ConfirmHandoff{ConfirmHandoff: &pb.ConfirmHandoff{HandoffId: id}}}).GetHandoff()
	}
	if sent := confirm(a.Id); sent.State != pb.HandoffState_HANDOFF_STATE_SENT || sent.GetSmith().GetSessionId() != "claude:smith" {
		t.Fatal(sent)
	}
	if again := confirm(a.Id); again.State != pb.HandoffState_HANDOFF_STATE_SENT {
		t.Fatal(again)
	}
	d.mu.Lock()
	if len(starts) != 2 || !strings.Contains(starts[1].Prompt, "用户确认过") || starts[1].Cwd != "/home/me/repo" {
		t.Errorf("started %v", starts)
	}
	d.mu.Unlock()
	b := draft("second")
	confirm(b.Id)
	confirm(b.Id)
	select {
	case msg := <-d.sends:
		if !strings.Contains(msg.Text, "second") || msg.ClientMsgId != "handoff:"+b.Id {
			t.Fatal(msg)
		}
	default:
		t.Fatal("existing Smith was not sent the handoff")
	}
	if len(d.sends) != 0 {
		t.Fatal("confirmation retried delivery")
	}
	page := callLedger(t, owner, ledgerPageRequest(p, "", "", 0)).GetLedgerPageReply()
	if len(page.Entries) != 2 || page.Entries[0].Ref != b.Id || page.Entries[1].Ref != a.Id {
		t.Fatal(page)
	}
}

func TestLedgerHandoffRecoveryKeepsOneEntry(t *testing.T) {
	h := newTestHub(t)
	ref := &pb.SessionRef{MachineId: h.dev.ID, EnvId: "runtime", SessionId: "fire"}
	project := seedProject(t, h, "runtime", "/home/me/repo", "example.com/team/repo")
	h.mu.Lock()
	p := h.sessionLocked(&pb.SessionRef{MachineId: h.dev.ID, EnvId: "runtime", SessionId: "work"})
	p.sum.Cwd = "/home/me/repo"
	p.sum.ProjectId = project.Id
	s := h.sessionLocked(ref)
	s.sum.Role = fireKeeperRole
	draft, err := h.draftHandoffLocked(s.sum, &pb.DraftHandoff{Project: p.sum.ProjectId, Text: "prepared before restart"})
	if err == nil {
		draft.State = pb.HandoffState_HANDOFF_STATE_SENDING
		entry := h.entry(draft.ProjectId, pb.LedgerSource_LEDGER_SOURCE_USER, draft.Text, draft.Id)
		err = h.storeHandoffLocked(sessionKey(ref), draft, entry)
	}
	h.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	restarted := reloadHub(t, h.store)
	got, err := restarted.confirmHandoff(draft.Id)
	if err != nil || got.State != pb.HandoffState_HANDOFF_STATE_FAILED || !strings.Contains(got.Error, "uncertain") {
		t.Fatal(got, err)
	}
	page, err := restarted.store.ledgerPage(&pb.LedgerPage{ProjectId: draft.ProjectId})
	if err != nil || len(page.GetEntries()) != 1 || page.Entries[0].Ref != draft.Id {
		t.Fatal(page, err)
	}
}
