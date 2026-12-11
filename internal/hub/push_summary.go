package hub

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// Summary pushes (docs/protocol.md §13.4): how all sessions stand, to the
// Android phones that ask (PushPrefs.summary), for their live notification,
// widget and tile while the app is not connected. One hub sends the same
// summary to all of them.
const (
	summaryTop = 5
	// FCM takes at most 4 KB of data; the list is cut to fit well under.
	summaryBytes = 3000
	summaryTTL   = 30 * time.Minute
	summaryKey   = "summary"
)

// Timing, variables for tests. Changes wait summaryCoalesce for more
// (a session finishing is often followed by another state change); a new
// "needs you" goes at once. Beyond that a bucket of summaryBurst refilled
// one per summaryRefill keeps a busy fleet from buzzing FCM.
var (
	summaryCoalesce = 2500 * time.Millisecond
	summaryBurst    = 20.0
	summaryRefill   = 30 * time.Second
)

// summaryCaps announces summary pushes to clients when the hub can send them.
func (h *Hub) summaryCaps() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.senders[pb.PushPlatform_PUSH_PLATFORM_FCM] == nil {
		return nil
	}
	return []string{protocol.CapSummaryPush}
}

// summaryPusher follows the fleet like a client and sends its summary when
// it changes. All its state belongs to runSummaryPusher's goroutine.
type summaryPusher struct {
	h      *Hub
	in     chan *pb.FleetUpdate
	mirror *fleetMirror

	started bool
	// The last summary sent (or, at first, how things stood), and the
	// sessions that needed you then.
	last      string
	lastNeeds map[string]bool
	// The bucket, as of tokensAt.
	tokens   float64
	tokensAt time.Time
}

func (p *summaryPusher) push(ev *pb.Envelope) {
	u := ev.GetFleetUpdate()
	if u == nil {
		return
	}
	select {
	case p.in <- u:
	default:
		p.h.log.Warn("summary push queue full; dropping a fleet update")
	}
}

// runSummaryPusher follows the fleet until ctx ends.
func (h *Hub) runSummaryPusher(ctx context.Context) {
	if len(h.summaryCaps()) == 0 {
		return
	}
	p := &summaryPusher{h: h, in: make(chan *pb.FleetUpdate, pushQueue), mirror: newFleetMirror(),
		tokens: summaryBurst, tokensAt: h.now()}
	if err := h.subscribeFleet(p, 0); err != nil {
		h.log.Error("summary push: following the fleet failed", "err", err)
		return
	}
	defer h.drop(p)
	timer := time.NewTimer(time.Hour)
	timer.Stop()
	defer timer.Stop()
	waiting := false
	wait := func(d time.Duration) {
		timer.Reset(d)
		waiting = true
	}
	for {
		select {
		case <-ctx.Done():
			return
		case u := <-p.in:
			p.mirror.apply(u)
			sum := p.mirror.summary(summaryTop)
			digest := summaryDigest(sum)
			if !p.started {
				// The first update is how things stand; only changes push.
				p.started = true
				p.last, p.lastNeeds = digest, p.mirror.needing()
				continue
			}
			switch {
			case digest == p.last:
			case p.newNeeds():
				timer.Stop()
				waiting = false
				p.send(sum, digest, true)
			case !waiting:
				wait(summaryCoalesce)
			}
		case <-timer.C:
			waiting = false
			sum := p.mirror.summary(summaryTop)
			digest := summaryDigest(sum)
			if digest == p.last {
				continue
			}
			if d := p.untilToken(); d > 0 {
				wait(d)
				continue
			}
			p.send(sum, digest, false)
		}
	}
}

// untilToken refills the bucket and says how long until it has a token.
func (p *summaryPusher) untilToken() time.Duration {
	now := p.h.now()
	p.tokens = min(summaryBurst, p.tokens+float64(now.Sub(p.tokensAt))/float64(summaryRefill))
	p.tokensAt = now
	if p.tokens >= 1 {
		return 0
	}
	return time.Duration((1 - p.tokens) * float64(summaryRefill))
}

// send pushes a summary to the phones that want it; urgent ones (someone
// new needs you) wake a dozing phone and do not wait for the bucket.
func (p *summaryPusher) send(sum FleetSummary, digest string, urgent bool) {
	p.untilToken()
	p.tokens = max(0, p.tokens-1)
	needs := p.mirror.needing()
	for key := range p.lastNeeds {
		if paneUnverified(p.mirror.sessions[key]) {
			needs[key] = true
		}
	}
	p.last, p.lastNeeds = digest, needs
	h := p.h
	data := map[string]string{
		"v": "1", "kind": "summary", "hub": h.ID, "hub_name": h.Name,
		"ts": strconv.FormatInt(h.now().UnixMilli(), 10), "rev": strconv.FormatUint(p.mirror.rev, 10),
		"needs_you": strconv.Itoa(sum.NeedsYou), "working": strconv.Itoa(sum.Working), "unread": strconv.Itoa(sum.Unread),
		"top": summaryTopJSON(sum.Top),
	}
	m := PushMessage{Data: data, CollapseKey: summaryKey, TTL: summaryTTL, Normal: !urgent}
	targets, err := h.store.PushTargets()
	if err != nil {
		h.log.Warn("listing push targets failed", "err", err)
		return
	}
	h.mu.Lock()
	sender := h.senders[pb.PushPlatform_PUSH_PLATFORM_FCM]
	h.mu.Unlock()
	for _, t := range targets {
		// A phone with the app in front follows the fleet itself.
		if t.Platform != pb.PushPlatform_PUSH_PLATFORM_FCM || !t.Prefs.GetSummary() || h.foreground(t.DeviceID) {
			continue
		}
		go h.deliverPush(sender, t, m)
	}
}

// summaryTopJSON is the list as a push carries it, cut to fit.
func summaryTopJSON(top []SummaryEntry) string {
	for n := len(top); ; n-- {
		b, _ := json.Marshal(top[:n])
		if len(b) <= summaryBytes || n == 0 {
			return string(b)
		}
	}
}

// summaryDigest tells summaries apart; equal ones are not sent again.
func summaryDigest(s FleetSummary) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// newNeeds reports whether a session needs you that did not in the last
// summary sent.
func (p *summaryPusher) newNeeds() bool {
	for k := range p.mirror.needing() {
		if !p.lastNeeds[k] {
			return true
		}
	}
	return false
}
