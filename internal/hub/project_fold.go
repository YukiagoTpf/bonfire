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
}

type legacyFolders struct {
	claims []*folderClaim // In recorded order, with equivalent spellings deduplicated.
	byDir  directoryIndex[*folderClaim]
}

type folderSplit struct {
	kept   map[string]*folderClaim // One choice per original, before resolving shared roots.
	dirs   projectDirs             // All resulting roots, including user-added folders.
	folded map[string]string       // Original ID to the owner of its chosen folder.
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

func (c *folderClaim) preferredTo(other *folderClaim) bool {
	if other == nil {
		return true
	}
	if c.smith != nil || other.smith != nil {
		return laterSmith(c.smith, other.smith)
	}
	return activityOrder(c.session, other.session) > 0
}

func planFolderSplit(f *projectFleet, originals map[string]*pb.Project) (*folderSplit, error) {
	plan := &folderSplit{kept: map[string]*folderClaim{}, dirs: projectDirs{}, folded: map[string]string{}}
	sources := map[string]*legacyFolders{}
	for id, p := range f.projects {
		if originals != nil && originals[id] == nil {
			for _, loc := range p.Locations {
				plan.dirs[place(loc)] = id
			}
			continue
		}
		if len(p.Locations) == 0 {
			return nil, fmt.Errorf("project %q has no recorded location", id)
		}
		source := &legacyFolders{byDir: directoryIndex[*folderClaim]{}}
		sources[id] = source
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
		source := sources[s.ProjectId]
		if source == nil || s.Role == fireKeeperRole {
			continue
		}
		c := source.byDir.deepest(s.Ref.GetMachineId(), s.Ref.GetEnvId(), s.Cwd)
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
	for id, source := range sources {
		var kept *folderClaim
		for _, c := range source.claims {
			if c.preferredTo(kept) {
				kept = c
			}
		}
		plan.kept[id] = kept
		at := place(kept.loc)
		if plan.dirs[at] == "" && kept.beats(owners[at]) {
			owners[at] = kept
		}
	}
	for at, c := range owners {
		plan.dirs[at] = c.project.Id
	}
	for id, kept := range plan.kept {
		if owner := plan.dirs[place(kept.loc)]; owner != id {
			plan.folded[id] = owner
		}
	}
	return plan, nil
}

func (f *projectFleet) writeSplitProjects(tx *sql.Tx, plan *folderSplit) error {
	at := time.Now().UnixMilli()
	for id, kept := range plan.kept {
		p := kept.project
		snapshot, err := proto.Marshal(p)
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
			f.change(kindProject, id, nil)
			continue
		}
		if err := insertProjectSplit(tx, id, id, kept.loc, at, snapshot); err != nil {
			return err
		}
		if p.Remote == "" {
			for _, key := range p.Keys {
				if key != "" && !strings.HasPrefix(key, "local:") && !strings.HasPrefix(key, "dir:") {
					p.Remote = key
					break
				}
			}
		}
		p.Keys = []string{locationKey(kept.loc)}
		p.Locations = []*pb.ProjectLocation{kept.loc}
		f.change(kindProject, id, p)
	}
	return nil
}

func insertProjectSplit(tx *sql.Tx, id, original string, loc *pb.ProjectLocation, at int64, data []byte) error {
	_, err := tx.Exec("INSERT INTO project_splits(project_id,original_id,machine_id,env_id,dir,split_at_ms,original_data) VALUES(?,?,?,?,?,?,?)", id, original, loc.GetMachineId(), loc.GetEnvId(), loc.GetDir(), at, data)
	return err
}
