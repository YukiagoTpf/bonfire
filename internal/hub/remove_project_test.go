package hub

import (
	"maps"
	"slices"
	"testing"

	"google.golang.org/protobuf/proto"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func removeProjectRequest(id string) *pb.Envelope {
	return &pb.Envelope{Body: &pb.Envelope_RemoveProject{RemoveProject: &pb.RemoveProject{ProjectId: id}}}
}

func removeProjectOwner(t *testing.T, h *testHub) *fakeClient {
	t.Helper()
	c, _ := h.clientWith(t, ledgerOwner, func(m *pb.ClientHello) {
		m.Capabilities = []string{protocol.CapLedger, protocol.CapAddProject, protocol.CapRemoveProject}
	})
	return c
}

func TestRemoveProjectNegotiation(t *testing.T) {
	h := newTestHub(t)
	for _, tc := range []struct {
		name string
		role pb.DeviceRole
		caps []string
		want bool
		code string
	}{
		{"owner", ledgerOwner, []string{protocol.CapLedger, protocol.CapRemoveProject}, true, protocol.CodeNotFound},
		{"remove only", ledgerOwner, []string{protocol.CapRemoveProject}, true, protocol.CodeNotFound},
		{"limited", ledgerLimited, []string{protocol.CapLedger, protocol.CapRemoveProject}, false, protocol.CodeForbidden},
		{"old owner", ledgerOwner, []string{protocol.CapLedger, protocol.CapAddProject}, false, protocol.CodeUnsupported},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, w := h.clientWith(t, tc.role, func(m *pb.ClientHello) { m.Capabilities = tc.caps })
			if got := protocol.HasCap(w.Capabilities, protocol.CapRemoveProject); got != tc.want {
				t.Errorf("Welcome remove_project = %v, want %v", got, tc.want)
			}
			if _, err := c.call(t, removeProjectRequest("unknown")); code(err) != tc.code {
				t.Errorf("RemoveProject: got %v, want %s", err, tc.code)
			}
		})
	}
}

func TestRemoveProjectRehomesSessions(t *testing.T) {
	h := newTestHub(t)
	const root = "/home/me/proj"
	parent := seedProject(t, h, "native", root, "")
	child := seedProject(t, h, "native", root+"/app", "")
	deep := seedProject(t, h, "native", root+"/app/lib", "")
	fire := ledgerSession("fire", "", root+"/app")
	fire.TeamRole = fireKeeperRole
	ended := ledgerSession("ended", "", root+"/app/history")
	ended.HostStatus = pb.HostStatus_HOST_STATUS_NOT_RUNNING
	h.sessionsReport(&daemonConn{dev: h.dev}, sessionsReport(
		ledgerSession("running", "", root+"/app/src"), ended, fire,
		ledgerSession("library", "", root+"/app/lib/pkg"), ledgerSession("sibling", "", root+"-other"),
	).GetSessionsReport())

	// Legacy MergeProjects could place a session from another environment
	// on the target project without moving its working directory.
	otherParent := seedProject(t, h, "wsl", root, "")
	source := seedProject(t, h, "wsl", root+"/app", "")
	h.sessionsReport(&daemonConn{dev: h.dev}, &pb.SessionsReport{EnvId: "wsl", Sessions: []*pb.DaemonSession{
		ledgerSession("merged", "", root+"/app/src"),
	}})
	owner := removeProjectOwner(t, h)
	callLedger(t, owner, &pb.Envelope{Body: &pb.Envelope_MergeProjects{MergeProjects: &pb.MergeProjects{SourceId: source.Id, TargetId: child.Id}}})
	listener := ledgerClient(t, h, ledgerLimited) // A ledger client predating RemoveProject.
	if _, err := listener.call(t, removeProjectRequest(child.Id)); code(err) != protocol.CodeForbidden {
		t.Fatalf("non-owner removing an active project: %v", err)
	}
	callLedger(t, listener, subscribe("fleet", 0, ""))
	full := listener.take(t, 1)[0].GetFleetUpdate()
	rev := full.Rev
	for _, tc := range []struct{ remove, next string }{{child.Id, parent.Id}, {parent.Id, ""}} {
		if callLedger(t, owner, removeProjectRequest(tc.remove)).GetOk() == nil {
			t.Fatal("missing Ok")
		}
		update := listener.take(t, 1)[0].GetFleetUpdate()
		rev++
		if update.Full || update.Rev != rev || len(update.Deleted) != 1 || update.Deleted[0].Kind != kindProject || update.Deleted[0].Key != tc.remove {
			t.Fatalf("removal revision: %v", update)
		}
		got := map[string]string{}
		for _, s := range update.Sessions {
			got[s.Ref.SessionId] = s.ProjectId
			if s.Rev != rev {
				t.Errorf("session %s at revision %d, want %d", s.Ref.SessionId, s.Rev, rev)
			}
		}
		want := map[string]string{"running": tc.next, "ended": tc.next}
		if tc.remove == child.Id {
			want["merged"] = otherParent.Id
		}
		if !maps.Equal(got, want) {
			t.Errorf("changed sessions: got %v, want %v", got, want)
		}
		if _, err := owner.call(t, removeProjectRequest(tc.remove)); code(err) != protocol.CodeNotFound {
			t.Fatalf("repeat removal: %v", err)
		}
	}
	for id, want := range map[string]string{"fire": "", "sibling": "", "library": deep.Id} {
		if got := h.sessions[h.skey(id)].sum.ProjectId; got != want {
			t.Errorf("%s project = %q, want %q", id, got, want)
		}
	}
}

func TestRemoveProjectArchiveAndRestore(t *testing.T) {
	h := newTestHub(t)
	const root = "C:/Work/Proj"
	const alias = `c:\WORK\proj`
	checks := map[string]*pb.FolderCheck{root: {Dir: root}, alias: {Dir: alias}}
	folderDaemon(t, h, checks)
	owner := removeProjectOwner(t, h)
	project := callLedger(t, owner, addFolderRequest(h.dev.ID, "native", root)).GetProject()
	other := seedProject(t, h, "native", "/home/me/other", "")
	entry := callLedger(t, owner, addLedgerRequest(project.Id, "first")).GetLedgerEntry()
	next := callLedger(t, owner, addLedgerRequest(project.Id, "second")).GetLedgerEntry()
	note := callLedger(t, owner, saveLedgerRequest(project.Id, &pb.LedgerNote{Kind: pb.LedgerNoteKind_LEDGER_NOTE_KIND_DECISION, Title: "Keep this"})).GetLedgerNote()
	leader := ledgerSession("lead", "", root+"/src")
	h.seedTeamMember(h.skey("lead"), pb.SessionRole_SESSION_ROLE_LEADER, "")
	fire := ledgerSession("fire", "", root)
	fire.TeamRole = fireKeeperRole
	h.sessionsReport(&daemonConn{dev: h.dev}, sessionsReport(leader, fire).GetSessionsReport())
	project.Name, project.Pinned = "Saved name", true
	task := &pb.Task{Id: "task", ProjectId: project.Id, LeaderSessionId: h.skey("lead"), Goal: "keep this task", State: pb.TaskState_TASK_STATE_WORKING}
	h.mu.Lock()
	if err := h.publishWithLocked([]proto.Message{project, task}, nil, nil); err != nil {
		h.mu.Unlock()
		t.Fatal(err)
	}
	h.retainProject(&h.ledger.projectIndex, project)
	h.ledger.retainTask(task)
	keeper := h.sessions[h.skey("fire")].sum
	keeper.Role = fireKeeperRole
	draft, err := h.draftHandoffLocked(keeper, &pb.DraftHandoff{Project: project.Id, Text: "keep this draft"})
	h.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	callLedger(t, owner, subscribe(ledgerTopic+project.Id, 0, ""))
	reader := ledgerClient(t, h, ledgerLimited)
	callLedger(t, reader, subscribe("fleet", 0, ""))
	before := reader.take(t, 1)[0].GetFleetUpdate()
	if len(before.Tasks) != 1 || before.Tasks[0].Id != task.Id {
		t.Fatalf("missing task before removal: %v", before.Tasks)
	}
	callLedger(t, owner, removeProjectRequest(project.Id))
	assertRemoval := func(u *pb.FleetUpdate) {
		t.Helper()
		want := map[string]string{kindProject: project.Id, kindTask: task.Id}
		deleted := map[string]string{}
		for _, d := range u.Deleted {
			deleted[d.Kind] = d.Key
		}
		if u.Full || u.Rev != before.Rev+1 || len(u.Tasks) != 0 || len(u.Deleted) != 2 || !maps.Equal(deleted, want) {
			t.Fatalf("removal after revision %d: %v", before.Rev, u)
		}
	}
	assertRemoval(reader.take(t, 1)[0].GetFleetUpdate())
	callLedger(t, reader, subscribe("fleet", before.Rev, ""))
	assertRemoval(reader.take(t, 1)[0].GetFleetUpdate())
	callLedger(t, reader, subscribe("fleet", 0, ""))
	full := reader.take(t, 1)[0].GetFleetUpdate()
	if !full.Full || len(full.Tasks) != 0 || len(full.Projects) != 1 || full.Projects[0].Id != other.Id || len(full.Deleted) != 0 {
		t.Fatalf("archived snapshot: %v", full)
	}

	for _, q := range []*pb.Envelope{
		ledgerPageRequest(project.Id, "", "", 0), noteListRequest(project.Id), subscribe(ledgerTopic+project.Id, 0, ""),
		addLedgerRequest(project.Id, "hidden"), saveLedgerRequest(project.Id, note),
		{Body: &pb.Envelope_ConfirmHandoff{ConfirmHandoff: &pb.ConfirmHandoff{HandoffId: draft.Id}}},
		{Body: &pb.Envelope_RenameProject{RenameProject: &pb.RenameProject{ProjectId: project.Id, Name: "lost"}}},
		{Body: &pb.Envelope_MergeProjects{MergeProjects: &pb.MergeProjects{SourceId: project.Id, TargetId: other.Id}}},
		{Body: &pb.Envelope_MergeProjects{MergeProjects: &pb.MergeProjects{SourceId: other.Id, TargetId: project.Id}}},
	} {
		if _, err := owner.call(t, q); code(err) != protocol.CodeNotFound {
			t.Errorf("%T on archived project: %v", q.Body, err)
		}
	}
	h.mu.Lock()
	if len(h.ledger.subscribers[project.Id]) != 0 || len(h.agentFleetLocked().Tasks) != 0 {
		t.Error("archived project kept a subscription or a task in Fire Keeper's fleet")
	}
	h.mu.Unlock()
	_, err = h.agentLedger(h.skey("lead"), &pb.AgentLedgerRequest{Operation: &pb.AgentLedgerRequest_Task{Task: &pb.EditTask{
		Change: &pb.EditTask_State{State: pb.TaskState_TASK_STATE_REVIEW},
	}}})
	if code(err) != protocol.CodeNotFound {
		t.Errorf("editing the archived Leader task: %v", err)
	}
	if err := h.store.PruneTombstones(0); err != nil {
		t.Fatal(err)
	}
	restarted := reloadHub(t, h.store)
	after := &testHub{Hub: restarted, store: restarted.store, dev: h.dev}
	folderDaemon(t, after, checks)
	owner = removeProjectOwner(t, after)
	leader.HostStatus = pb.HostStatus_HOST_STATUS_NOT_RUNNING
	after.sessionsReport(&daemonConn{dev: after.dev}, sessionsReport(leader, fire).GetSessionsReport())
	if _, err := owner.call(t, ledgerPageRequest(project.Id, "", "", 0)); code(err) != protocol.CodeNotFound {
		t.Fatalf("daemon report resurrected archived project after restart: %v", err)
	}
	callLedger(t, owner, subscribe("fleet", 0, ""))
	full = owner.take(t, 1)[0].GetFleetUpdate()
	if len(full.Projects) != 1 || full.Projects[0].Id != other.Id || len(full.Tasks) != 0 {
		t.Fatalf("archive after restart and Leader exit: %v", full)
	}
	for _, s := range full.Sessions {
		if s.ProjectId != "" {
			t.Errorf("archived session reattached: %v", s)
		}
		if s.Ref.SessionId == "fire" && (len(s.Handoffs) != 1 || !proto.Equal(s.Handoffs[0], draft)) {
			t.Errorf("archived handoff card: %v", s.Handoffs)
		}
	}
	list := callLedger(t, owner, browseFolderRequest(after.dev.ID, "native", alias)).GetFolderList()
	if list.Folders[0].ProjectId != "" {
		t.Fatal("folder browser exposed the archived project", list)
	}
	got := callLedger(t, owner, addFolderRequest(after.dev.ID, "native", alias)).GetProject()
	if got.Id != project.Id || got.Name != project.Name || !got.Pinned || got.CreatedAtMs != project.CreatedAtMs || !slices.Equal(got.Keys, project.Keys) {
		t.Fatalf("restored %v, want %v", got, project)
	}
	update := owner.take(t, 1)[0].GetFleetUpdate()
	if update.Rev != full.Rev+1 || len(update.Projects) != 1 || update.Projects[0].Id != project.Id ||
		len(update.Tasks) != 1 || update.Tasks[0].Id != task.Id || update.Tasks[0].ProjectId != project.Id || update.Tasks[0].State != pb.TaskState_TASK_STATE_DONE ||
		len(update.Sessions) != 1 || update.Sessions[0].Ref.SessionId != "lead" || update.Sessions[0].ProjectId != project.Id {
		t.Fatalf("restoration after revision %d: %v", full.Rev, update)
	}
	page := callLedger(t, owner, ledgerPageRequest(project.Id, "", entry.Id, 0)).GetLedgerPageReply()
	if len(page.Entries) != 2 || !proto.Equal(page.Entries[1], next) ||
		page.Entries[0].Source != pb.LedgerSource_LEDGER_SOURCE_TASK || page.Entries[0].Ref != task.Id {
		t.Fatalf("entries after the old cursor: %v", page)
	}
	if notes := callLedger(t, owner, noteListRequest(project.Id)).GetLedgerNotesReply().Notes; len(notes) != 1 || !proto.Equal(notes[0], note) {
		t.Fatalf("restored notes: %v", notes)
	}
	_, restoredDraft, err := after.handoffLocked(draft.Id)
	if err != nil || !proto.Equal(restoredDraft, draft) {
		t.Fatalf("restored handoff: %v, %v", restoredDraft, err)
	}
	if again := callLedger(t, owner, addFolderRequest(after.dev.ID, "native", root)).GetProject(); !proto.Equal(again, got) {
		t.Fatalf("retry changed restored project: %v", again)
	}
	reopened := reloadHub(t, after.store)
	if !proto.Equal(reopened.ledger.projects[project.Id], got) || len(reopened.agentFleetLocked().Tasks) != 1 {
		t.Fatal("restart lost the restored project or hid its task")
	}
}

func TestRemoveProjectTransactionRollback(t *testing.T) {
	h := newTestHub(t)
	const root = "/home/me/proj"
	p := seedProject(t, h, "native", root, "")
	folderDaemon(t, h, map[string]*pb.FolderCheck{root: {Dir: root}})
	h.sessionsReport(&daemonConn{dev: h.dev}, sessionsReport(ledgerSession("work", "", root)).GetSessionsReport())
	c := removeProjectOwner(t, h)
	check := func(q *pb.Envelope, wantProject string, rev uint64) {
		t.Helper()
		if _, err := c.call(t, q); code(err) != protocol.CodeInternal {
			t.Fatalf("%T: expected injected failure, got %v", q.Body, err)
		}
		if got, err := h.store.Rev(); err != nil || got != rev {
			t.Fatalf("store revision after failed transaction: %d, %v", got, err)
		}
		h.mu.Lock()
		defer h.mu.Unlock()
		at := place(p.Locations[0])
		if h.ledger.dirs[at] != wantProject || h.sessions[h.skey("work")].sum.ProjectId != wantProject ||
			h.ledger.projects[p.Id].GetId() != wantProject || h.rev != rev {
			t.Fatal("failed transaction changed live project, session or revision")
		}
	}
	block := func() {
		t.Helper()
		_, err := h.store.db.Exec(`CREATE TRIGGER block_project BEFORE UPDATE ON objects WHEN NEW.kind='project'
			BEGIN SELECT RAISE(ABORT, 'injected failure'); END`)
		if err != nil {
			t.Fatal(err)
		}
	}
	unblock := func() {
		t.Helper()
		if _, err := h.store.db.Exec("DROP TRIGGER block_project"); err != nil {
			t.Fatal(err)
		}
	}
	block()
	check(removeProjectRequest(p.Id), p.Id, h.rev)
	unblock()
	callLedger(t, c, removeProjectRequest(p.Id))
	block()
	check(addFolderRequest(h.dev.ID, "native", root), "", h.rev)
	unblock()
	if got := callLedger(t, c, addFolderRequest(h.dev.ID, "native", root)).GetProject(); got.Id != p.Id {
		t.Fatal("failed restore lost archive", got)
	}
}
