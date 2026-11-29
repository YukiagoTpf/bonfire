package hub

import (
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func validProjectRoot(root string) bool {
	if len(root) > 4096 || !utf8.ValidString(root) || strings.ContainsAny(root, "\x00\r\n") {
		return false
	}
	return strings.HasPrefix(root, "/") || strings.HasPrefix(root, `\\`) ||
		(len(root) >= 3 && root[1] == ':' && (root[2] == '/' || root[2] == '\\') &&
			(root[0] >= 'A' && root[0] <= 'Z' || root[0] >= 'a' && root[0] <= 'z'))
}

func (d *daemonConn) ledgerSync(req *pb.Envelope) (*pb.Envelope, error) {
	if !d.hello.Load() {
		return nil, protocol.Errorf(protocol.CodeUnauthenticated, "say hello first")
	}
	h := d.hub
	h.mu.Lock()
	defer h.mu.Unlock()
	if d.link != nil || !protocol.HasCap(d.caps, protocol.CapLedgerSync) {
		return nil, protocol.Errorf(protocol.CodeUnsupported, "ledger sync is only for local daemons")
	}
	if q := req.GetProjectContextRequest(); q != nil {
		if err := d.validateLedgerSync(q.GetEnvId(), q.GetRepoKey()); err != nil {
			return nil, err
		}
		result, err := h.projectContextLocked(d.dev.ID, q)
		return wrap(&pb.Envelope{Body: &pb.Envelope_ProjectContextReply{ProjectContextReply: result}}, err)
	}
	report := req.GetReportGitCommits()
	if err := d.validateLedgerSync(report.GetEnvId(), report.GetRepoKey()); err != nil {
		return nil, err
	}
	return okReply(h.reportGitCommitsLocked(d.dev.ID, report))
}

func (d *daemonConn) validateLedgerSync(env, key string) error {
	if !validID(env) || key == "" || len(key) > 1024 {
		return invalidf("invalid ledger environment or repository")
	}
	if d.hub.envs[d.dev.ID+"/"+env] == nil {
		return errNotFound("environment")
	}
	return nil
}

func hasProjectLocation(p *pb.Project, machine, env, root string) bool {
	return slices.ContainsFunc(p.GetLocations(), func(loc *pb.ProjectLocation) bool {
		return loc.MachineId == machine && loc.EnvId == env && (root == "" || loc.Dir == root)
	})
}

func (h *Hub) projectContextLocked(machine string, q *pb.ProjectContextRequest) (*pb.ProjectContextReply, error) {
	p := h.ledger.projects[h.ledger.byRepo[q.GetRepoKey()]]
	if !hasProjectLocation(p, machine, q.GetEnvId(), "") {
		return &pb.ProjectContextReply{}, nil
	}
	if !q.GetDelta() {
		return h.projectBriefLocked(p.Id)
	}
	if len(q.GetSinceId()) > 128 {
		return nil, invalidf("invalid ledger cursor")
	}
	entries, err := h.store.ledgerDelta(p.Id, q.GetSinceId())
	if err != nil {
		return nil, err
	}
	out := &pb.ProjectContextReply{Entries: entries}
	if len(entries) > 0 {
		out.LastId = entries[len(entries)-1].Id
	}
	return out, nil
}

func (h *Hub) projectBriefLocked(project string) (*pb.ProjectContextReply, error) {
	notes, err := h.store.briefNotes(project)
	if err != nil {
		return nil, err
	}
	page, err := h.store.ledgerPage(&pb.LedgerPage{ProjectId: project, Limit: 20})
	if err != nil {
		return nil, err
	}
	out := &pb.ProjectContextReply{}
	var text strings.Builder
	left := 2000
	line := func(prefix, value string) {
		if left <= 1 {
			return
		}
		s := clipTo(prefix+strings.Join(strings.Fields(value), " "), left-1)
		text.WriteString(s)
		text.WriteByte('\n')
		left -= utf8.RuneCountInString(s) + 1
	}
	for _, n := range notes {
		prefix := "[note] "
		if n.Reviewed {
			prefix = "[reviewed note] "
		}
		line(prefix, n.Title+": "+n.Body)
	}
	for _, e := range page.Entries {
		line("["+strings.ToLower(strings.TrimPrefix(e.Source.String(), "LEDGER_SOURCE_"))+"] ", e.Text)
	}
	if len(page.Entries) != 0 {
		out.LastId = page.Entries[0].Id
	}
	out.Brief = strings.TrimSpace(text.String())
	return out, nil
}

func (h *Hub) reportGitCommitsLocked(machine string, report *pb.ReportGitCommits) error {
	root := report.GetRepoRoot()
	if !validProjectRoot(root) || len(report.Commits) > 50 {
		return invalidf("invalid repository root or too many commits")
	}
	p := h.ledger.projects[h.ledger.byRepo[report.RepoKey]]
	if !hasProjectLocation(p, machine, report.EnvId, root) {
		return errNotFound("repository location")
	}
	tx, err := h.store.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	update := &pb.LedgerUpdate{ProjectId: p.Id}
	for _, c := range report.Commits {
		id := c.GetId()
		if len(id) != 40 && len(id) != 64 {
			return invalidf("invalid commit identifier")
		}
		if _, err := hex.DecodeString(id); err != nil || c.GetAtMs() < 0 ||
			!boundedText(c.GetSubject(), 500) || !boundedText(c.GetAuthor(), 128) {
			return invalidf("invalid commit metadata")
		}
		id = strings.ToLower(id)
		text := c.GetSubject()
		if author := c.GetAuthor(); author != "" {
			text = fmt.Sprintf("%s (%s)", text, author)
		}
		entry := h.entry(p.Id, pb.LedgerSource_LEDGER_SOURCE_GIT, ledgerText(text), id)
		entry.AtMs = c.GetAtMs()
		inserted, err := insertGitLedgerEntry(tx, entry)
		if err != nil {
			return err
		}
		if inserted {
			update.Entries = append(update.Entries, entry)
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if len(update.Entries) != 0 {
		h.pushLedgerLocked(update)
	}
	return nil
}
