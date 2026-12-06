package hub

import (
	"crypto/rand"
	"database/sql"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"google.golang.org/protobuf/proto"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

const (
	ledgerTopic   = "ledger/"
	ledgerTextMax = 500
)

type projectIndex struct {
	projects map[string]*pb.Project
	dirs     projectDirs
}

type ledgerState struct {
	projectIndex
	archived     projectIndex
	tasks        map[string]*pb.Task
	byLeader     map[string]string
	subscribers  map[string]map[sink]bool
	fireStarting bool
	fireSwap     *pb.FireKeeperSwapStatus
	keeperRoute  sync.Mutex
}

func newLedgerState() ledgerState {
	return ledgerState{
		projectIndex: newProjectIndex(), archived: newProjectIndex(),
		tasks: map[string]*pb.Task{}, byLeader: map[string]string{},
		subscribers: map[string]map[sink]bool{},
	}
}

func newProjectIndex() projectIndex {
	return projectIndex{projects: map[string]*pb.Project{}, dirs: projectDirs{}}
}

func (l *projectIndex) projectAt(dir projectDir) *pb.Project {
	return l.projects[l.dirs[dir]]
}

func (l *projectIndex) retainProject(p *pb.Project) {
	l.projects[p.Id] = p
	for _, loc := range p.Locations {
		l.dirs[place(loc)] = p.Id
	}
}

func (l *projectIndex) forgetProject(p *pb.Project) {
	delete(l.projects, p.Id)
	for _, loc := range p.Locations {
		if at := place(loc); l.dirs[at] == p.Id {
			delete(l.dirs, at)
		}
	}
}

func (l *ledgerState) retainTask(t *pb.Task) {
	if old := l.tasks[t.Id]; old != nil {
		delete(l.byLeader, old.LeaderSessionId)
	}
	l.tasks[t.Id], l.byLeader[t.LeaderSessionId] = t, t.Id
}

func ledgerID() string { return strings.ToLower(rand.Text()) }

func ledgerText(text string) string {
	return clipTo(strings.Join(strings.Fields(text), " "), ledgerTextMax)
}

func boundedText(text string, limit int) bool {
	return len(text) <= 4*limit && utf8.ValidString(text) && utf8.RuneCountInString(text) <= limit
}

func (h *Hub) projectLocked(id string) (*pb.Project, error) {
	if len(id) > 128 || !validID(id) {
		return nil, invalidf("invalid project id")
	}
	p := h.ledger.projects[id]
	if p == nil {
		return nil, errNotFound("project")
	}
	return p, nil
}

func (h *Hub) projectByNameLocked(name string) (*pb.Project, error) {
	if !boundedText(name, 128) || strings.TrimSpace(name) == "" {
		return nil, invalidf("missing or invalid project")
	}
	name = strings.TrimSpace(name)
	if p := h.ledger.projects[name]; p != nil {
		return p, nil
	}
	if h.ledger.archived.projects[name] != nil {
		return nil, errNotFound("project")
	}
	var found *pb.Project
	for _, p := range h.ledger.projects {
		if strings.EqualFold(p.Name, name) {
			if found != nil {
				return nil, invalidf("project name is ambiguous; use its id")
			}
			found = p
		}
	}
	if found == nil {
		return nil, errNotFound("project")
	}
	return found, nil
}

func (h *Hub) pushLedgerLocked(update *pb.LedgerUpdate) {
	for s := range h.ledger.subscribers[update.ProjectId] {
		s.push(&pb.Envelope{Body: &pb.Envelope_LedgerUpdate{LedgerUpdate: update}})
	}
}

func (h *Hub) subscribeLedger(s sink, project string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, err := h.projectLocked(project); err != nil {
		return err
	}
	if h.ledger.subscribers[project] == nil {
		h.ledger.subscribers[project] = map[sink]bool{}
	}
	h.ledger.subscribers[project][s] = true
	return nil
}

func (h *Hub) entry(project string, source pb.LedgerSource, text, ref string) *pb.LedgerEntry {
	return &pb.LedgerEntry{Id: ledgerID(), ProjectId: project, Source: source, Text: text, Ref: ref, AtMs: h.now().UnixMilli()}
}

func (h *Hub) appendLedgerLocked(e *pb.LedgerEntry, key string) error {
	tx, err := h.store.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	inserted, err := insertLedgerEntry(tx, e, key)
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if inserted {
		h.pushLedgerLocked(&pb.LedgerUpdate{ProjectId: e.ProjectId, Entries: []*pb.LedgerEntry{e}})
	}
	return nil
}

func (h *Hub) ledgerPageLocked(m *pb.LedgerPage) (*pb.LedgerPageReply, error) {
	if _, err := h.projectLocked(m.GetProjectId()); err != nil {
		return nil, err
	}
	if len(m.BeforeId) > 128 || len(m.SinceId) > 128 {
		return nil, invalidf("invalid ledger cursor")
	}
	return h.store.ledgerPage(m)
}

func (h *Hub) ledgerNotesLocked(project string) (*pb.LedgerNotesReply, error) {
	if _, err := h.projectLocked(project); err != nil {
		return nil, err
	}
	return h.store.ledgerNotes(project)
}

func (h *Hub) addLedgerLocked(project, text string, author *pb.SessionSummary) (*pb.LedgerEntry, error) {
	if _, err := h.projectLocked(project); err != nil {
		return nil, err
	}
	text = strings.TrimSpace(text)
	if text == "" || !boundedText(text, ledgerTextMax) {
		return nil, invalidf("entry must be 1 to %d characters", ledgerTextMax)
	}
	var e *pb.LedgerEntry
	if author == nil {
		e = h.entry(project, pb.LedgerSource_LEDGER_SOURCE_USER, text, "")
	} else {
		e = h.sessionLedgerEntry(project, author, text)
	}
	return e, h.appendLedgerLocked(e, "")
}

func (h *Hub) saveLedgerNoteLocked(project string, input *pb.LedgerNote, actor string, review bool) (*pb.LedgerNote, error) {
	if _, err := h.projectLocked(project); err != nil {
		return nil, err
	}
	if input == nil || len(input.Id) > 128 {
		return nil, invalidf("invalid note")
	}
	n := proto.CloneOf(input)
	n.Title = strings.TrimSpace(n.Title)
	if !n.Deleted && (n.Kind < pb.LedgerNoteKind_LEDGER_NOTE_KIND_DECISION ||
		n.Kind > pb.LedgerNoteKind_LEDGER_NOTE_KIND_PITFALL || n.Title == "" || !boundedText(n.Title, 128) || !boundedText(n.Body, 2000)) {
		return nil, invalidf("a note needs a kind, a title of up to 128 characters and a body of up to 2000")
	}
	n.ProjectId, n.UpdatedAtMs, n.Reviewed = project, h.now().UnixMilli(), review && n.Reviewed
	tx, err := h.store.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err := writeLedgerNote(tx, n, actor, review); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	h.pushLedgerLocked(&pb.LedgerUpdate{ProjectId: project, Notes: []*pb.LedgerNote{n}})
	return n, nil
}

func (h *Hub) renameProjectLocked(m *pb.RenameProject) (*pb.Project, error) {
	p, err := h.projectLocked(m.GetProjectId())
	if err != nil {
		return nil, err
	}
	name := strings.TrimSpace(m.Name)
	if name == "" || !boundedText(name, 128) {
		return nil, invalidf("invalid project name")
	}
	if p.Name == name {
		return p, nil
	}
	p = proto.CloneOf(p)
	p.Name = name
	if err := h.publishWithLocked([]proto.Message{p}, nil, nil); err != nil {
		return nil, err
	}
	h.ledger.retainProject(p)
	return p, nil
}

func (h *Hub) mergeProjectsLocked(m *pb.MergeProjects) (*pb.Project, error) {
	source, err := h.projectLocked(m.GetSourceId())
	if err != nil {
		return nil, err
	}
	target, err := h.projectLocked(m.GetTargetId())
	if err != nil {
		return nil, err
	}
	if source == target {
		return nil, invalidf("choose two different projects")
	}
	p := proto.CloneOf(target)
	p.Pinned = p.Pinned || source.Pinned
	objs := []proto.Message{p}
	var tasks []*pb.Task
	for _, task := range h.ledger.tasks {
		if task.ProjectId == source.Id {
			t := proto.CloneOf(task)
			t.ProjectId = p.Id
			objs = append(objs, t)
			tasks = append(tasks, t)
		}
	}
	var sessions []*pb.SessionSummary
	for _, s := range h.sessions {
		if s.sum.ProjectId == source.Id || hasProjectHandoff(s.sum, source.Id) {
			copy := proto.CloneOf(s.sum)
			if copy.ProjectId == source.Id {
				copy.ProjectId = p.Id
			}
			for _, draft := range copy.Handoffs {
				if draft.ProjectId == source.Id {
					draft.ProjectId = p.Id
				}
			}
			objs = append(objs, copy)
			sessions = append(sessions, copy)
		}
	}
	write := func(tx *sql.Tx) error {
		if err := h.recordSplitMerge(tx, source.Id, p.Id, tasks, sessions); err != nil {
			return err
		}
		return mergeLedgerRows(tx, source.Id, p.Id)
	}
	if err := h.publishWithLocked(objs, []*pb.Deleted{{Kind: kindProject, Key: source.Id}}, write); err != nil {
		return nil, err
	}
	h.ledger.forgetProject(source)
	h.ledger.retainProject(p)
	for _, t := range tasks {
		h.ledger.retainTask(t)
	}
	for _, s := range sessions {
		h.sessions[sessionKey(s.Ref)].sum = s
	}
	h.pushLedgerLocked(&pb.LedgerUpdate{ProjectId: source.Id, MergedInto: p.Id})
	delete(h.ledger.subscribers, source.Id)
	h.pushLedgerLocked(&pb.LedgerUpdate{ProjectId: p.Id, Refetch: true})
	return p, nil
}

func mergeLedgerRows(tx *sql.Tx, source, target string) error {
	var notes int
	if err := tx.QueryRow(`SELECT count(*) FROM ledger_notes WHERE project_id IN (?, ?) AND deleted = 0`, source, target).Scan(&notes); err != nil {
		return err
	}
	if notes > ledgerNotesMax {
		return invalidf("merged project would have too many notes")
	}
	return moveLedgerRows(tx, source, target)
}

func moveLedgerRows(tx *sql.Tx, source, target string) error {
	for _, statement := range []string{
		"UPDATE ledger_entries SET project_id=? WHERE project_id=?",
		"UPDATE ledger_notes SET project_id=? WHERE project_id=?",
		"UPDATE ledger_handoffs SET project_id=? WHERE project_id=?",
	} {
		if _, err := tx.Exec(statement, target, source); err != nil {
			return err
		}
	}
	return nil
}

func (h *Hub) sessionLedgerEntry(project string, s *pb.SessionSummary, text string) *pb.LedgerEntry {
	return h.entry(project, pb.LedgerSource_LEDGER_SOURCE_SESSION, ledgerText(memberName(s)+": "+text), sessionKey(s.Ref))
}

func (h *Hub) recordTurnLedgerLocked(s *pb.SessionSummary, t *pb.Turn) error {
	if s.ProjectId == "" || t.GetDigest() == "" || t.GetEndedAtMs() == 0 || t.GetTurnId() == "" || t.GetAbandoned() {
		return nil
	}
	e := h.sessionLedgerEntry(s.ProjectId, s, t.GetDigest())
	e.AtMs = t.GetEndedAtMs()
	return h.appendLedgerLocked(e, "turn:"+e.Ref+":"+t.GetTurnId())
}

type fleetCaps struct {
	runtime, ledger, spaces bool
}

func fleetFeatures(s sink) fleetCaps {
	runtime, hasRuntime := s.(runtimeAwareSink)
	ledger, hasLedger := s.(interface{ supportsLedger() bool })
	spaces, hasSpaces := s.(interface{ supportsSpaces() bool })
	return fleetCaps{
		runtime: !hasRuntime || runtime.supportsRuntime(),
		ledger:  hasLedger && ledger.supportsLedger(),
		spaces:  hasSpaces && spaces.supportsSpaces(),
	}
}

func (h *Hub) fleetViewLocked(upd *pb.FleetUpdate, features fleetCaps) *pb.FleetUpdate {
	if !features.ledger {
		upd = stripLedgerFromFleet(upd)
	}
	if !features.runtime {
		upd = filterFleetForLegacy(h.hideRuntimeQueueLocked(upd))
	}
	if !features.spaces {
		upd = stripSpaces(upd)
	}
	return upd
}

func stripSpaces(upd *pb.FleetUpdate) *pb.FleetUpdate {
	if len(upd.GetSpaces()) == 0 {
		return upd
	}
	cp := proto.CloneOf(upd)
	cp.Spaces = nil
	return cp
}

func stripLedgerFromFleet(upd *pb.FleetUpdate) *pb.FleetUpdate {
	if len(upd.Projects) == 0 && len(upd.Tasks) == 0 &&
		!slices.ContainsFunc(upd.Deleted, ledgerDeletion) &&
		!slices.ContainsFunc(upd.Sessions, needsLedger) {
		return upd
	}
	copy := proto.CloneOf(upd)
	copy.Projects, copy.Tasks = nil, nil
	copy.Deleted = slices.DeleteFunc(copy.Deleted, ledgerDeletion)
	for _, s := range copy.Sessions {
		s.ProjectId, s.RepoKey, s.Handoffs = "", "", nil
		if s.Role == pb.SessionRole_SESSION_ROLE_FIRE_KEEPER {
			s.Role = pb.SessionRole_SESSION_ROLE_UNSPECIFIED
		}
	}
	return copy
}

func ledgerDeletion(d *pb.Deleted) bool { return d.Kind == kindProject || d.Kind == kindTask }

func needsLedger(s *pb.SessionSummary) bool {
	return s.ProjectId != "" || s.RepoKey != "" || len(s.Handoffs) != 0 || s.Role == pb.SessionRole_SESSION_ROLE_FIRE_KEEPER
}

func ledgerUnsupported() error {
	return protocol.Errorf(protocol.CodeUnsupported, "ledger capability is required")
}
