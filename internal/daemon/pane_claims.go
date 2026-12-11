package daemon

import (
	"path/filepath"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/host/herdr"
)

const (
	// A missed ID is common during the bursts of shared-service reports.
	paneAmbiguityGrace = 2 * time.Minute
	// If several panes remain, require a consistent claim beyond the
	// observed 10–40 second flaps before allowing input again.
	paneClaimStability = 45 * time.Second
)

type paneFolder struct{ agent, cwd string }

func folderOfPane(p herdr.Pane) paneFolder {
	dir := p.ForegroundCwd
	if dir == "" {
		dir = p.Cwd
	}
	if dir != "" {
		dir = filepath.Clean(dir)
	}
	return paneFolder{p.Agent, dir}
}

type paneClaim struct {
	folder         paneFolder
	folderPanes    int
	lastSeen       time.Time
	lastConflict   time.Time
	candidate      string
	candidateSince time.Time
	requireStable  bool
}

func (c *paneClaim) observe(p herdr.Pane, counts map[paneFolder]int, now time.Time, conflict, wasUnverified, verified bool) bool {
	if now.Sub(c.lastSeen) > 2*snapshotEvery {
		c.candidate = ""
	}
	c.folder = folderOfPane(p)
	c.folderPanes = counts[c.folder]
	c.lastSeen = now
	if conflict {
		c.lastConflict, c.candidate = now, ""
		return true
	}
	if !verified && (c.requireStable || wasUnverified && c.folderPanes > 1) {
		if p.PaneID != c.candidate {
			c.candidate, c.candidateSince = p.PaneID, now
		}
		if now.Sub(c.candidateSince) < paneClaimStability {
			return true
		}
	}
	c.candidate = ""
	c.requireStable = false
	if wasUnverified {
		c.lastConflict = now
	}
	return false
}

func (c *paneClaim) holdMissing(now time.Time, wasUnverified, folderConflict, folderUnstable bool) bool {
	c.candidate = ""
	if folderConflict {
		c.lastConflict = now
		return true
	}
	recent := !c.lastConflict.IsZero() && now.Sub(c.lastConflict) < paneAmbiguityGrace
	return (wasUnverified || recent) && (folderUnstable || now.Sub(c.lastSeen) < paneAmbiguityGrace)
}
