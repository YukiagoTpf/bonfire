package daemon

import (
	"context"
	"crypto/sha256"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/host/herdr"
	"github.com/YukiagoTpf/bonfire/internal/stall"
)

type paneStall struct {
	tracker       stall.Tracker
	lastRead      time.Time
	fingerprint   [sha256.Size]byte
	haveScreen    bool
	stateSeq      int64
	completionSeq int64
	haveSeq       bool
	history       string
	cursor        string
	nextSeq       uint64 // end of the items already counted as progress in this history
}

func (p *paneStall) endTurn() {
	p.tracker.TurnEnded()
	p.haveScreen = false
}

func (p *paneStall) observeStatus(prev, status string, a *herdr.Agent, now time.Time) {
	changed := status != prev
	completed := false
	if a != nil {
		// Watch events may coalesce: two consecutive working snapshots can
		// include the end of one turn and the beginning of another.
		changed = changed || (p.haveSeq && a.StateChangeSeq > p.stateSeq)
		completed = p.haveSeq && a.CompletionSeq > p.completionSeq
		p.stateSeq, p.completionSeq, p.haveSeq = a.StateChangeSeq, a.CompletionSeq, true
	}
	if completed {
		p.endTurn()
	}
	if !changed && !completed {
		return
	}
	switch {
	case status == herdr.StatusIdle || status == herdr.StatusDone || status == "not_running":
		p.endTurn()
	case status == herdr.StatusWorking && p.tracker.LastProgress().IsZero():
		p.tracker.TurnStarted(now)
	default:
		p.tracker.Progress(now)
	}
}

func (p *paneStall) sampleDue(now time.Time) bool {
	last := p.tracker.LastProgress()
	return !last.IsZero() && now.Sub(last) >= time.Minute && now.Sub(p.lastRead) >= time.Minute
}

func (p *paneStall) observeItems(history string, batch *agent.Batch, base uint64, now time.Time) bool {
	if p.history != history || (batch.Reset && p.cursor != batch.Cursor) {
		p.history, p.cursor, p.nextSeq = history, "", 0
	}
	if len(batch.Items) == 0 || (batch.Cursor != "" && p.cursor == batch.Cursor) {
		return false
	}
	// A hub resync can replay many batches. Older hubs omit the item
	// sequence; the cursor still identifies a retry of the last batch.
	if base != 0 {
		next := base + uint64(len(batch.Items))
		if next <= p.nextSeq {
			return false
		}
		p.nextSeq = next
	}
	p.cursor = batch.Cursor
	p.tracker.Progress(now)
	_, _, changed := p.tracker.Check(now)
	return changed
}

// sampleStall runs on the environment loop, after reconciling the host and
// before reporting. The first successful read establishes the baseline.
func (e *Env) sampleStall(ctx context.Context, s *session) {
	at := e.now()
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	screen, err := e.host.Read(ctx, herdr.ReadRequest{
		PaneID: s.paneID, Source: herdr.SourceVisible, Format: herdr.FormatText,
	})
	var sum [sha256.Size]byte
	ok := err == nil && screen != nil
	if ok {
		sum = stall.Fingerprint(screen.Text)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	p := &s.stall
	p.lastRead = at
	if ok {
		if p.haveScreen && p.fingerprint != sum {
			p.tracker.Progress(at)
		}
		p.fingerprint, p.haveScreen = sum, true
	}
	p.tracker.Check(at)
}
