package daemon

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/host/herdr"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

const (
	liveScanEvery = time.Second
	// The hub renews its watches every 20 seconds; one it stops renewing
	// lapses (docs/protocol.md §6.4).
	liveLease = 75 * time.Second
	// Words gone from the screen reach the transcript a moment later (the
	// agent's status changes first), and the hub clears them then. Only if
	// they do not is the end of them sent.
	liveGoneGrace = 3 * time.Second
)

// LiveTails reads the answer an agent is writing from its screen, for the
// sessions someone is watching, and sends it on as it changes
// (docs/protocol.md §6.4).
type LiveTails struct {
	env *Env
	log *slog.Logger
	now func() time.Time

	mu      sync.Mutex
	uplink  Uplink
	watched map[string]*liveWatch // by session id
}

type liveWatch struct {
	until time.Time
	// The session's answers in the transcript when the screen was last
	// read (-1 before the first read), and what was on screen then: an
	// answer the transcript already has is not sent again.
	answers int
	done    string
	sent    string
	goneAt  time.Time // when what was sent left the screen
	read    string    // the last words read, for an answer taller than the screen
	mode    string    // the permission mode the screen showed last
	sugg    string    // the suggestion sent
}

func NewLiveTails(env *Env, log *slog.Logger) *LiveTails {
	if log == nil {
		log = slog.Default()
	}
	return &LiveTails{env: env, log: log, now: time.Now, watched: map[string]*liveWatch{}}
}

// SetUplink switches the hub connection. A new hub connection starts from
// nothing sent.
func (l *LiveTails) SetUplink(up Uplink) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.uplink = up
	for _, w := range l.watched {
		w.sent, w.sugg = "", ""
	}
}

// watching lists the sessions someone has open.
func (l *LiveTails) watching() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]string, 0, len(l.watched))
	for sid := range l.watched {
		out = append(out, sid)
	}
	return out
}

// Watch starts, renews or stops reading a session.
func (l *LiveTails) Watch(m *pb.WatchLive) {
	sid := m.GetSession().GetSessionId()
	if sid == "" {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if !m.GetOn() {
		delete(l.watched, sid)
		return
	}
	w := l.watched[sid]
	if w == nil {
		w = &liveWatch{answers: -1}
		l.watched[sid] = w
	}
	w.until = l.now().Add(liveLease)
}

// Run reads the watched sessions until ctx ends.
func (l *LiveTails) Run(ctx context.Context) {
	t := time.NewTicker(liveScanEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			l.scan(ctx)
		}
	}
}

func (l *LiveTails) scan(ctx context.Context) {
	now := l.now()
	l.mu.Lock()
	up := l.uplink
	var ids []string
	for sid, w := range l.watched {
		if now.After(w.until) {
			delete(l.watched, sid)
			continue
		}
		ids = append(ids, sid)
	}
	l.mu.Unlock()
	if up == nil {
		return
	}
	for _, sid := range ids {
		l.mu.Lock()
		var prev string
		if w := l.watched[sid]; w != nil {
			prev = w.read
		}
		l.mu.Unlock()
		text, sugg, ok := l.read(ctx, sid, prev)
		if !ok {
			continue
		}
		// After the screen: an answer that reached the transcript while it
		// was read counts as done.
		answers := l.env.answers(sid)
		l.mu.Lock()
		w := l.watched[sid]
		if w == nil {
			l.mu.Unlock()
			continue
		}
		if text != "" {
			w.read = text
		}
		if answers != w.answers {
			// The hub cleared what it had on getting the answer.
			if w.answers >= 0 {
				w.sent, w.sugg = "", ""
			}
			w.answers, w.done = answers, text
		}
		if text == w.done {
			text = ""
		}
		if text == "" && w.sent != "" {
			if w.goneAt.IsZero() {
				w.goneAt = now
			}
			if now.Sub(w.goneAt) < liveGoneGrace {
				l.mu.Unlock()
				continue
			}
		}
		w.goneAt = time.Time{}
		changed := text != w.sent || sugg != w.sugg
		w.sent, w.sugg = text, sugg
		l.mu.Unlock()
		if !changed {
			continue
		}
		ev := &pb.Envelope{Body: &pb.Envelope_LiveTail{LiveTail: &pb.LiveTail{
			Session: &pb.SessionRef{EnvId: l.env.ID, SessionId: sid}, Text: text, Suggestion: sugg, TsMs: now.UnixMilli(),
		}}}
		if err := up.Notify(ctx, ev); err != nil {
			l.log.Debug("live tail failed", "session", sid, "err", err)
			l.mu.Lock()
			if w := l.watched[sid]; w != nil {
				w.sent = "\x00" // unknown: send again next time
			}
			l.mu.Unlock()
		}
	}
}

// read returns what the session's agent is writing, "" when it is not,
// and while it waits, the message it suggests next; false if that cannot
// be told. prev is what was read last. A permission mode switched on the
// computer, seen on the same screen, goes out with the session's next
// report.
func (l *LiveTails) read(ctx context.Context, sid, prev string) (string, string, bool) {
	paneID, ad, working, ok := l.env.liveState(sid)
	if !ok {
		return "", "", true
	}
	r, err := l.env.host.Read(ctx, herdr.ReadRequest{PaneID: paneID, Source: herdr.SourceVisible, Format: herdr.FormatANSI})
	if err != nil {
		return "", "", false
	}
	st := ad.ParseScreen(r.Text)
	if mode := st.PermissionMode; mode != "" {
		l.mu.Lock()
		w := l.watched[sid]
		changed := w != nil && w.mode != mode
		if changed {
			w.mode = mode
		}
		l.mu.Unlock()
		if changed {
			l.env.noteMeta(sid, &pb.SessionMeta{PermissionMode: mode})
		}
	}
	if !working {
		if st.Dialog != nil {
			return "", "", true
		}
		return "", st.Suggestion, true
	}
	lt, can := ad.(agent.LiveText)
	if !can {
		return "", "", true
	}
	return lt.LiveText(r.Text, prev), "", true
}
