package hub

import (
	"cmp"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"google.golang.org/protobuf/proto"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

type folderClaim struct {
	project        *pb.Project
	loc            *pb.ProjectLocation
	smith, session *pb.SessionSummary
	id             string // Resulting project ID. Empty for a claim won by another project.
}

type legacyFolders struct {
	project              *pb.Project
	claims               []*folderClaim // Original location order, with equivalent spellings deduplicated.
	byDir                directoryIndex[*folderClaim]
	formerAnchor, anchor *folderClaim
}

type folderSplit struct {
	sources map[string]*legacyFolders
	dirs    projectDirs       // Effective project ID for each winning location.
	folded  map[string]string // Default destination for projects left with no location.
}

// A recorded session counts even if its previous hub did not supply a timestamp.
func activityOrder(a, b *pb.SessionSummary) int {
	switch {
	case a == nil && b == nil:
		return 0
	case a == nil:
		return -1
	case b == nil:
		return 1
	default:
		return cmp.Compare(a.UpdatedAtMs, b.UpdatedAtMs)
	}
}

// The former migration broke equal Smith timestamps by the session key.
func laterSmith(candidate, current *pb.SessionSummary) bool {
	order := activityOrder(candidate, current)
	return order > 0 || order == 0 && candidate != nil && sessionKey(candidate.Ref) < sessionKey(current.Ref)
}

func (c *folderClaim) beats(other *folderClaim) bool {
	return other == nil || cmp.Or(activityOrder(c.smith, other.smith), activityOrder(c.session, other.session),
		cmp.Compare(other.project.CreatedAtMs, c.project.CreatedAtMs), strings.Compare(other.project.Id, c.project.Id)) > 0
}

func planFolderSplit(f *projectFleet) (*folderSplit, error) {
	plan := &folderSplit{sources: map[string]*legacyFolders{}, dirs: projectDirs{}, folded: map[string]string{}}
	for id, p := range f.projects {
		if len(p.Locations) == 0 {
			return nil, fmt.Errorf("project %q has no recorded location", id)
		}
		source := &legacyFolders{project: p, byDir: directoryIndex[*folderClaim]{}}
		plan.sources[id] = source
		for _, loc := range p.Locations {
			at := place(loc)
			if !validID(at.machine) || !validID(at.env) || at.path == "" {
				return nil, fmt.Errorf("project %q has invalid location %v", id, loc)
			}
			if source.byDir[at] != nil {
				continue
			}
			claim := &folderClaim{project: p, loc: loc}
			source.claims = append(source.claims, claim)
			source.byDir[at] = claim
		}
	}
	// Count activity against the deepest recorded location of the session's
	// original project. A Smith on a different checkout must not cast a vote.
	for _, s := range f.sessions {
		source := plan.sources[s.ProjectId]
		if source == nil || s.Role == fireKeeperRole {
			continue
		}
		c := source.byDir.deepest(s.Ref.MachineId, s.Ref.EnvId, s.Cwd)
		if c == nil {
			continue
		}
		if activityOrder(s, c.session) > 0 {
			c.session = s
		}
		if s.Role == pb.SessionRole_SESSION_ROLE_KEEPER && laterSmith(s, c.smith) {
			c.smith = s
		}
	}
	owners := map[projectDir]*folderClaim{}
	for _, source := range plan.sources {
		for _, c := range source.claims {
			at := place(c.loc)
			if c.beats(owners[at]) {
				owners[at] = c
			}
		}
	}
	for _, source := range plan.sources {
		for _, c := range source.claims {
			if source.formerAnchor == nil || laterSmith(c.smith, source.formerAnchor.smith) {
				source.formerAnchor = c
			}
			if owners[place(c.loc)] == c && (source.anchor == nil || laterSmith(c.smith, source.anchor.smith)) {
				source.anchor = c
			}
		}
	}
	for at, c := range owners {
		if plan.sources[c.project.Id].anchor == c {
			c.id = c.project.Id
		} else {
			c.id = ledgerID()
		}
		plan.dirs[at] = c.id
	}
	for id, source := range plan.sources {
		if source.anchor == nil {
			plan.folded[id] = plan.dirs[place(source.formerAnchor.loc)]
		}
	}
	return plan, nil
}

// Work with a known old location follows that directory. Everything left
// without a location on a tombstoned project follows its former Smith anchor.
func (p *folderSplit) destination(old, machine, env, dir string) string {
	if owner := p.folded[old]; owner != "" && p.sources[old].byDir.deepest(machine, env, dir) == nil {
		return owner
	}
	return p.dirs.deepest(machine, env, dir)
}

func (f *projectFleet) writeSplitProjects(tx *sql.Tx, plan *folderSplit) error {
	at := time.Now().UnixMilli()
	for id, source := range plan.sources {
		old := source.project
		snapshot, err := proto.Marshal(old)
		if err != nil {
			return err
		}
		if owner := plan.folded[id]; owner != "" {
			// An empty location distinguishes a deleted original snapshot from
			// the winning project which owns the directory in the new fleet.
			if err := insertProjectSplit(tx, id, id, nil, at, snapshot); err != nil {
				return err
			}
			if err := recordProjectMove(tx, kindProject, id, id, owner); err != nil {
				return err
			}
			f.changes = append(f.changes, Change{Kind: kindProject, Key: id})
			continue
		}
		remote := ""
		for _, key := range old.Keys {
			if !strings.HasPrefix(key, "local:") {
				remote = key
				break
			}
		}
		for _, c := range source.claims {
			if c.id == "" {
				continue
			}
			p := &pb.Project{
				Id: c.id, Name: old.Name, Pinned: old.Pinned, CreatedAtMs: old.CreatedAtMs, Remote: remote,
				Keys: []string{locationKey(c.loc)}, Locations: []*pb.ProjectLocation{c.loc},
			}
			var original []byte
			if c == source.anchor {
				original = snapshot
			} else {
				p.Name, p.CreatedAtMs = projectFolderName(c.loc.Dir), at
			}
			if err := insertProjectSplit(tx, p.Id, id, c.loc, at, original); err != nil {
				return err
			}
			f.changes = append(f.changes, Change{kindProject, p.Id, p})
		}
	}
	return nil
}

func insertProjectSplit(tx *sql.Tx, id, original string, loc *pb.ProjectLocation, at int64, data []byte) error {
	_, err := tx.Exec("INSERT INTO project_splits(project_id,original_id,machine_id,env_id,dir,split_at_ms,original_data) VALUES(?,?,?,?,?,?,?)", id, original, loc.GetMachineId(), loc.GetEnvId(), loc.GetDir(), at, data)
	return err
}
