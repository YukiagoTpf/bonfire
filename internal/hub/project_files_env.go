package hub

// A project is one per machine, filesystem and folder (docs/ledger.md §2).
// Before the hub worked with files environments, the same folder was two
// projects when it had been added in a herdr environment and in the
// headless runtime beside it. This migration records every project on the
// environment that owns its filesystem, and folds each group of projects
// that are one folder into the oldest of them. The ids of the folded
// projects stay resolvable as aliases.

import (
	"cmp"
	"database/sql"
	"fmt"
	"maps"
	"slices"
	"strings"

	"google.golang.org/protobuf/proto"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// prepareProjectFilesMerge reports whether projects are still to be
// recorded by filesystem, and backs up a database that has any.
func (s *Store) prepareProjectFilesMerge() (bool, error) {
	var hasMeta bool
	if err := s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name='meta')").Scan(&hasMeta); err != nil {
		return false, err
	}
	if !hasMeta {
		return true, nil
	}
	state, err := s.Meta(filesMergeMarker)
	if err != nil {
		return false, err
	}
	switch state {
	case filesMergedV1:
		return false, nil
	case "":
	default:
		return false, fmt.Errorf("unknown project files env migration state %q", state)
	}
	var projects, archived bool
	if err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name='objects')
		AND EXISTS(SELECT 1 FROM objects WHERE kind=? AND deleted=0)`, kindProject).Scan(&projects); err != nil {
		return false, err
	}
	if err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name='archived_projects')
		AND EXISTS(SELECT 1 FROM archived_projects)`).Scan(&archived); err != nil {
		return false, err
	}
	if projects || archived {
		if err := s.backupProjectStore("before-project-files-env"); err != nil {
			return false, fmt.Errorf("backing up projects: %w", err)
		}
	}
	return true, nil
}

// mergeProjectsByFilesEnv records projects on the environment that owns
// their filesystem and folds the ones that are the same folder into the
// oldest of them: its tasks, ledger, notes, sessions and pin.
func mergeProjectsByFilesEnv(tx *sql.Tx) error {
	var state string
	if err := tx.QueryRow("SELECT COALESCE((SELECT value FROM meta WHERE key=?), '')", filesMergeMarker).Scan(&state); err != nil {
		return err
	}
	switch state {
	case filesMergedV1:
		return nil
	case "":
	default:
		return fmt.Errorf("unknown project files env migration state %q", state)
	}
	envs, err := readEnvObjects(tx)
	if err != nil {
		return err
	}
	f, err := readProjectFleet(tx)
	if err != nil {
		return err
	}
	archived, err := readArchivedProjects(tx)
	if err != nil {
		return err
	}

	// Projects at one folder on one filesystem, whoever added them and in
	// whichever environment; an archived project joins the active one, for
	// its data would otherwise stay out of reach of the folder's project.
	type group struct {
		active, archived []*pb.Project
	}
	groups := map[projectDir]*group{}
	join := func(p *pb.Project, at projectDir) {
		g := groups[at]
		if g == nil {
			g = &group{}
			groups[at] = g
		}
		if _, ok := f.projects[p.Id]; ok {
			g.active = append(g.active, p)
		} else {
			g.archived = append(g.archived, p)
		}
	}
	for _, p := range append(slices.Collect(maps.Values(f.projects)), archived...) {
		// A project that is not one folder (a legacy one, back after the
		// folder migration was undone) is left as it is.
		if len(p.Locations) != 1 {
			continue
		}
		loc := p.Locations[0]
		at := projectDir{loc.GetMachineId(), filesEnv(envs, loc.GetMachineId(), loc.GetEnvId()), directoryPath(loc.GetDir())}
		if at.path != "" {
			join(p, at)
		}
	}

	older := func(a, b *pb.Project) int {
		return cmp.Or(cmp.Compare(a.CreatedAtMs, b.CreatedAtMs), strings.Compare(a.Id, b.Id))
	}
	places := slices.SortedFunc(maps.Keys(groups), func(a, b projectDir) int {
		return cmp.Or(cmp.Compare(a.machine, b.machine), cmp.Compare(a.env, b.env), cmp.Compare(a.path, b.path))
	})
	for _, at := range places {
		g := groups[at]
		slices.SortFunc(g.active, older)
		slices.SortFunc(g.archived, older)
		var target *pb.Project
		targetActive := len(g.active) > 0
		if targetActive {
			target = g.active[0]
		} else {
			target = g.archived[0]
		}
		before := proto.CloneOf(target)
		loc := &pb.ProjectLocation{MachineId: at.machine, EnvId: at.env, Dir: target.Locations[0].GetDir()}
		target.Locations, target.Keys = []*pb.ProjectLocation{loc}, []string{locationKey(loc)}
		var sources []*pb.Project
		if targetActive {
			sources = append(sources, g.active[1:]...)
			sources = append(sources, g.archived...)
		} else {
			sources = g.archived[1:]
		}
		for _, src := range sources {
			if src.Pinned {
				target.Pinned = true
			}
			if target.Remote == "" {
				target.Remote = src.Remote
			}
			if err := foldProject(tx, f, src, target); err != nil {
				return err
			}
		}
		if !proto.Equal(before, target) {
			if targetActive {
				f.change(kindProject, target.Id, target)
			} else {
				data, err := proto.Marshal(target)
				if err != nil {
					return err
				}
				if _, err := tx.Exec("UPDATE archived_projects SET data=? WHERE id=?", data, target.Id); err != nil {
					return err
				}
			}
		}
	}
	if err := f.write(tx); err != nil {
		return err
	}
	_, err = tx.Exec("INSERT INTO meta(key,value) VALUES(?, ?) ON CONFLICT(key) DO UPDATE SET value=excluded.value", filesMergeMarker, filesMergedV1)
	return err
}

// foldProject moves everything a project holds into the one that takes it
// over: its tasks, sessions, handoff cards, ledger entries, notes and
// handoffs. The folded id resolves to the target from then on.
func foldProject(tx *sql.Tx, f *projectFleet, src, target *pb.Project) error {
	if src.Id == target.Id {
		return nil
	}
	for key, t := range f.tasks {
		if t.ProjectId == src.Id {
			t.ProjectId = target.Id
			f.change(kindTask, key, t)
		}
	}
	for key, s := range f.sessions {
		changed := s.ProjectId == src.Id
		if changed {
			s.ProjectId = target.Id
		}
		for _, card := range s.Handoffs {
			if card.ProjectId == src.Id {
				card.ProjectId = target.Id
				changed = true
			}
		}
		if changed {
			f.change(kindSession, key, s)
		}
	}
	// A commit reported to both projects is one entry in the merged ledger.
	if _, err := tx.Exec(`DELETE FROM ledger_entries WHERE project_id=? AND source=? AND ref != '' AND EXISTS
		(SELECT 1 FROM ledger_entries AS t WHERE t.project_id=? AND t.source=ledger_entries.source AND t.ref=ledger_entries.ref)`,
		src.Id, pb.LedgerSource_LEDGER_SOURCE_GIT, target.Id); err != nil {
		return err
	}
	if err := moveLedgerRows(tx, src.Id, target.Id); err != nil {
		return err
	}
	// The folded id resolves to the target, and so does every id that
	// already resolved to the folded one.
	if _, err := tx.Exec("UPDATE project_aliases SET project_id=? WHERE project_id=?", target.Id, src.Id); err != nil {
		return err
	}
	if _, err := tx.Exec("INSERT INTO project_aliases (alias_id, project_id) VALUES (?, ?) ON CONFLICT (alias_id) DO UPDATE SET project_id=excluded.project_id", src.Id, target.Id); err != nil {
		return err
	}
	if _, ok := f.projects[src.Id]; ok {
		f.change(kindProject, src.Id, nil)
		return nil
	}
	_, err := tx.Exec("DELETE FROM archived_projects WHERE id=?", src.Id)
	return err
}

func readEnvObjects(tx *sql.Tx) (map[string]*pb.Env, error) {
	rows, err := tx.Query("SELECT key, data FROM objects WHERE kind=? AND deleted=0", kindEnv)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	envs := map[string]*pb.Env{}
	for rows.Next() {
		var key string
		var data []byte
		if err := rows.Scan(&key, &data); err != nil {
			return nil, err
		}
		e := &pb.Env{}
		if err := proto.Unmarshal(data, e); err != nil {
			return nil, fmt.Errorf("reading env %q: %w", key, err)
		}
		envs[key] = e
	}
	return envs, rows.Err()
}

func readArchivedProjects(tx *sql.Tx) ([]*pb.Project, error) {
	rows, err := tx.Query("SELECT data FROM archived_projects")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*pb.Project
	for rows.Next() {
		var data []byte
		if err := rows.Scan(&data); err != nil {
			return nil, err
		}
		p := &pb.Project{}
		if err := proto.Unmarshal(data, p); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}
