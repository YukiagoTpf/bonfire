package repogit

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"google.golang.org/protobuf/proto"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

const scanEvery = 10 * time.Minute

type location struct {
	Env, Root, Key, Head string
}

func (l location) id() string { return l.Env + "\x00" + l.Root }

// Tracker remembers one first-parent cursor per environment and checkout.
type Tracker struct {
	Cache     Cache
	file      string
	log       *slog.Logger
	wake      chan struct{}
	mu        sync.Mutex
	locations map[string]location
	sessions  map[string]map[string]location
	due       map[string]bool
}

func NewTracker(file string, log *slog.Logger) *Tracker {
	if log == nil {
		log = slog.Default()
	}
	t := &Tracker{file: file, log: log, wake: make(chan struct{}, 1),
		locations: map[string]location{}, sessions: map[string]map[string]location{}, due: map[string]bool{}}
	if f, err := os.Open(file); err == nil {
		defer f.Close()
		var stored []location
		if json.NewDecoder(io.LimitReader(f, 4<<20)).Decode(&stored) == nil && len(stored) <= 1000 {
			for _, loc := range stored {
				t.locations[loc.id()] = loc
				t.due[loc.id()] = true
			}
		}
	}
	return t
}

func (t *Tracker) Enrich(ctx context.Context, machine string, report *pb.SessionsReport) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	for _, s := range report.Sessions {
		if ctx.Err() != nil {
			break
		}
		if s.TeamRole == pb.SessionRole_SESSION_ROLE_FIRE_KEEPER {
			s.RepoKey = proto.String("")
			continue
		}
		if r, known := t.Cache.Lookup(ctx, s.Cwd); known {
			s.RepoKey = proto.String(r.Key(machine))
			if r.Root != "" {
				s.RepoRoot = proto.String(r.Root)
			}
		}
	}
}

// Observe accepts a full report after it was sent to the hub. A session that
// disappeared or moved triggers a scan of its old checkout.
func (t *Tracker) Observe(report *pb.SessionsReport) {
	t.mu.Lock()
	defer t.mu.Unlock()
	live := map[string]location{}
	for _, s := range report.Sessions {
		if s.GetHostStatus() == pb.HostStatus_HOST_STATUS_NOT_RUNNING {
			continue
		}
		if s.RepoKey == nil {
			// A lookup may have timed out. Retain the previous observation
			// while the session is still present.
			if old, ok := t.sessions[report.EnvId][s.SessionId]; ok {
				live[s.SessionId] = old
			}
			continue
		}
		loc := location{Env: report.EnvId, Root: s.GetRepoRoot(), Key: s.GetRepoKey()}
		if loc.Key == "" || loc.Root == "" {
			continue
		}
		live[s.SessionId] = loc
		t.trackLocked(loc)
	}
	for id, gone := range t.sessions[report.EnvId] {
		if next, ok := live[id]; !ok || next.id() != gone.id() {
			if _, tracked := t.locations[gone.id()]; tracked {
				t.due[gone.id()] = true
			}
		}
	}
	t.sessions[report.EnvId] = live
	t.wakeLocked()
}

// WatchCheckout registers an explicitly picked checkout even if this
// environment has never had an agent session in it.
func (t *Tracker) WatchCheckout(env, root, key string) {
	if t == nil || env == "" || root == "" || key == "" {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.trackLocked(location{Env: env, Root: root, Key: key}) {
		t.saveLocked()
		t.wakeLocked()
	}
}

func (t *Tracker) trackLocked(loc location) bool {
	id := loc.id()
	old, ok := t.locations[id]
	if ok && old.Key == loc.Key || !ok && len(t.locations) >= 1000 {
		return false
	}
	t.locations[id], t.due[id] = loc, true
	return true
}

func (t *Tracker) wakeLocked() {
	if len(t.due) != 0 {
		select {
		case t.wake <- struct{}{}:
		default:
		}
	}
}

func (t *Tracker) Run(ctx context.Context, allowed func(string) bool, submit func(context.Context, *pb.ReportGitCommits) error) {
	tick := time.NewTicker(scanEvery)
	defer tick.Stop()
	t.scheduleAll()
	for {
		t.mu.Lock()
		batch := make([]location, 0, len(t.due))
		for _, id := range slices.Sorted(maps.Keys(t.due)) {
			if loc, ok := t.locations[id]; ok && allowed(loc.Env) {
				batch = append(batch, loc)
				delete(t.due, id)
			}
		}
		t.mu.Unlock()
		for _, loc := range batch {
			if ctx.Err() != nil {
				return
			}
			next, commits, err := Scan(ctx, loc.Root, loc.Head)
			if err != nil || next == loc.Head {
				continue
			}
			if len(commits) != 0 {
				callCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
				err = submit(callCtx, &pb.ReportGitCommits{EnvId: loc.Env, RepoKey: loc.Key, RepoRoot: loc.Root, Commits: commits})
				cancel()
				if err != nil {
					t.log.Debug("ledger commit report failed", "env", loc.Env, "err", err)
					continue
				}
			}
			t.advance(loc, next)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.wake:
		case <-tick.C:
			t.scheduleAll()
		}
	}
}

func (t *Tracker) scheduleAll() {
	t.mu.Lock()
	defer t.mu.Unlock()
	for id := range t.locations {
		t.due[id] = true
	}
}

func (t *Tracker) advance(loc location, head string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	id := loc.id()
	if t.locations[id] != loc {
		return
	}
	loc.Head = head
	t.locations[id] = loc
	t.saveLocked()
}

func (t *Tracker) saveLocked() {
	if t.file != "" {
		if err := saveLocations(t.file, slices.Collect(maps.Values(t.locations))); err != nil {
			t.log.Warn("cannot save ledger Git cursor", "err", err)
		}
	}
}

func saveLocations(path string, records []location) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".ledger-git-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(records)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}
