package daemon

import (
	"runtime"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/folders"
	"github.com/YukiagoTpf/bonfire/internal/host/herdr"
)

const (
	// A missed ID is common during the bursts of shared-service reports.
	paneAmbiguityGrace   = 2 * time.Minute
	paneAmbiguityMaxHold = 3 * paneAmbiguityGrace
	// If several panes remain, require a consistent claim beyond the
	// observed 10–40 second flaps before allowing input again.
	paneClaimStability = 45 * time.Second
)

func codexPaneFolder(p herdr.Pane) string {
	if p.Agent != "codex" {
		return ""
	}
	dir := p.ForegroundCwd
	if dir == "" {
		dir = p.Cwd
	}
	return folders.ComparisonPath(dir, runtime.GOOS == "windows")
}

type paneClaim struct {
	folder         string
	folderPanes    int
	lastSeen       time.Time
	lastConflict   time.Time
	candidate      string
	candidateSince time.Time
	requireStable  bool
}

func (c *paneClaim) observe(paneID, folder string, count int, now time.Time, conflict, wasUnverified bool) bool {
	if now.Sub(c.lastSeen) > 2*snapshotEvery {
		c.candidate = ""
	}
	c.folder = folder
	c.folderPanes = count
	c.lastSeen = now
	if conflict {
		c.lastConflict, c.candidate = now, ""
		return true
	}
	if c.requireStable || wasUnverified && c.folderPanes > 1 {
		if paneID != c.candidate {
			c.candidate, c.candidateSince = paneID, now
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
	if now.Sub(c.lastSeen) >= paneAmbiguityMaxHold {
		return false
	}
	if folderConflict {
		c.lastConflict = now
		return true
	}
	recent := !c.lastConflict.IsZero() && now.Sub(c.lastConflict) < paneAmbiguityGrace
	return (wasUnverified || recent) && (folderUnstable || now.Sub(c.lastSeen) < paneAmbiguityGrace)
}
