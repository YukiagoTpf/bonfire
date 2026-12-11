package hub

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// The iPhone's Live Activity (docs/protocol.md §13.5): one for the whole
// phone, on the lock screen and in the Dynamic Island. The hub follows the
// fleet like the pusher and sums it up (glance.go). While a phone's app is
// in the background, the hub pushes the glance to its activity: a new card
// at once, other changes gathered for a moment. It starts an activity when
// something works or needs you, and ends it a while after all is quiet. In
// the foreground the app keeps the activity itself.

const (
	// iOS ends an activity after 8 hours.
	activityMaxAge = 8 * time.Hour
	// A start APNs did not take is tried again this much later.
	activityRetry = 5 * time.Minute
)

// Variables for tests.
var (
	// Changes other than a new card wait this long for more (docs/ui-research.md R22).
	activityCoalesce = 2500 * time.Millisecond
	// Nothing works or needs you for this long: the activity ends.
	activityIdle = 5 * time.Minute
	// An activity not told anything for this long shows as out of date; a
	// running one is told again halfway.
	activityStale = 30 * time.Minute
	// How often time-driven changes are looked for.
	activityTick = 15 * time.Second
)

// LiveActivityTarget is where a device's Live Activity gets pushes.
type LiveActivityTarget struct {
	DeviceID string
	// The app's bundle id, and whether its tokens are from the sandbox.
	AppID   string
	Sandbox bool
	// Starts an activity (push-to-start); updates the running one.
	StartToken  string
	UpdateToken string
}

// LiveActivityPush is one push to a phone's Live Activity, laid out for
// APNs: push type "liveactivity", topic "<app id>.push-type.liveactivity".
type LiveActivityPush struct {
	// "start", "update" or "end".
	Event string
	// The token it goes to: the start token for "start", else the update
	// token.
	Token    string
	Payload  []byte
	Priority int
	// Kept for a phone that is off until then.
	Expiration time.Time
}

// LiveActivitySender delivers Live Activity pushes. The APNs sender
// implements it; the hub announces "live_activity" when it does.
type LiveActivitySender interface {
	SendLiveActivity(ctx context.Context, t LiveActivityTarget, p LiveActivityPush) error
}

// activityPayload lays a glance out as Apple takes it: the event, the
// glance as content-state, times in Unix seconds. A start names the kind of
// activity, with an alert that lights the screen up without a sound.
func activityPayload(event string, g Glance, ts int64, now time.Time) []byte {
	aps := map[string]any{"event": event, "timestamp": ts, "content-state": g}
	switch event {
	case "start":
		aps["attributes-type"] = "BonfireActivityAttributes"
		aps["attributes"] = map[string]any{}
		// Hands the new activity a token for updates (iOS 18).
		aps["input-push-token"] = 1
		title, body := "Bonfire", ""
		if len(g.Sessions) > 0 {
			title, body = g.Sessions[0].Title, g.Sessions[0].Text
		}
		aps["alert"] = map[string]string{"title": title, "body": body}
		aps["stale-date"] = now.Add(activityStale).Unix()
	case "update":
		aps["stale-date"] = now.Add(activityStale).Unix()
	case "end":
		aps["dismissal-date"] = now.Unix()
	}
	b, _ := json.Marshal(map[string]any{"aps": aps})
	return b
}

// liveActivitySender is the APNs sender, if it can push to Live Activities.
func (h *Hub) liveActivitySender() LiveActivitySender {
	h.mu.Lock()
	defer h.mu.Unlock()
	s, _ := h.senders[pb.PushPlatform_PUSH_PLATFORM_APNS].(LiveActivitySender)
	return s
}

// activityRegistration is a phone's word on its activity.
type activityRegistration struct {
	t LiveActivityTarget
	// An activity runs, whose token may not have come yet.
	running bool
}

// registerLiveActivity stores a phone's tokens, or forgets them.
func (h *Hub) registerLiveActivity(dev *Device, r *pb.RegisterLiveActivity) error {
	if !canAnswer(dev.Role) {
		return protocol.Errorf(protocol.CodeForbidden, "this device gets no pushes")
	}
	if h.liveActivitySender() == nil {
		return protocol.Errorf(protocol.CodeUnsupported, "this hub does not push to iOS")
	}
	if len(r.StartToken) > 4096 || len(r.UpdateToken) > 4096 || (r.AppId == "" && r.StartToken+r.UpdateToken != "") {
		return protocol.Errorf(protocol.CodeInvalid, "bad live activity registration")
	}
	t := LiveActivityTarget{DeviceID: dev.ID, AppID: r.AppId, Sandbox: r.Sandbox, StartToken: r.StartToken, UpdateToken: r.UpdateToken}
	if err := h.store.PutLiveActivity(t); err != nil {
		return err
	}
	h.mu.Lock()
	a := h.activities
	h.mu.Unlock()
	if a != nil {
		select {
		case a.regs <- activityRegistration{t, r.Running}:
		default:
			h.log.Warn("live activity registrations backed up; dropping one", "device", dev.ID)
		}
	}
	return nil
}

// liveActivities follows the fleet and keeps the phones' activities.
// Everything but its channels belongs to its loop.
type liveActivities struct {
	h      *Hub
	sender LiveActivitySender
	in     chan *pb.FleetUpdate
	regs   chan activityRegistration
	done   chan activityResult

	started  bool
	sessions map[string]*pb.SessionSummary
	machines map[string]string
	ixs      map[string]*pb.Interaction // pending ones

	glance Glance
	body   []byte // the glance's JSON
	// What has needed you in the current episode, including on a hidden pane.
	urgent map[string]bool
	// When all went quiet; zero while something works or needs you.
	idleSince time.Time

	// The store's tokens, read again on every tick.
	targets map[string]LiveActivityTarget
	devs    map[string]*activityDev
}

// activityDev is what the hub knows of one phone's activity.
type activityDev struct {
	// The content-state last pushed, and when; empty: not known (the app
	// kept the activity itself).
	sent   string
	sentAt time.Time
	// The latest timestamp pushed: Apple drops a push older than the last.
	ts int64
	// When its activity started; zero when it has none. Set without an
	// update token: it runs, started by a push, and its token has not come.
	since time.Time
	// A start that failed is tried again from then.
	retry time.Time
	out   *activityOutbox
}

// activityResult is how a push went.
type activityResult struct {
	t   LiveActivityTarget
	p   LiveActivityPush
	err error
}

func (a *liveActivities) push(ev *pb.Envelope) {
	u := ev.GetFleetUpdate()
	if u == nil {
		return
	}
	select {
	case a.in <- u:
	default:
		a.h.log.Warn("live activity queue full; dropping a fleet update")
	}
}

// runLiveActivities keeps the phones' activities until ctx ends.
func (h *Hub) runLiveActivities(ctx context.Context) {
	sender := h.liveActivitySender()
	if sender == nil {
		return
	}
	a := &liveActivities{h: h, sender: sender, in: make(chan *pb.FleetUpdate, pushQueue),
		regs: make(chan activityRegistration, 64), done: make(chan activityResult, 64),
		sessions: map[string]*pb.SessionSummary{}, machines: map[string]string{}, ixs: map[string]*pb.Interaction{},
		urgent: map[string]bool{}, targets: map[string]LiveActivityTarget{}, devs: map[string]*activityDev{}}
	a.reload()
	if err := h.subscribeFleet(a, 0); err != nil {
		h.log.Error("live activities: following the fleet failed", "err", err)
		return
	}
	h.mu.Lock()
	h.activities = a
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		h.activities = nil
		h.mu.Unlock()
		h.drop(a)
	}()
	tick := time.NewTicker(activityTick)
	defer tick.Stop()
	var wait *time.Timer
	var waitC <-chan time.Time
	for {
		select {
		case <-ctx.Done():
			if wait != nil {
				wait.Stop()
			}
			return
		case u := <-a.in:
			switch a.apply(u) {
			case changeUrgent:
				if wait != nil {
					wait.Stop()
					wait, waitC = nil, nil
				}
				a.flush(true)
			case changeSome:
				if wait == nil {
					wait = time.NewTimer(activityCoalesce)
					waitC = wait.C
				}
			}
		case <-waitC:
			wait, waitC = nil, nil
			a.flush(false)
		case r := <-a.regs:
			a.registered(r)
			a.flush(false)
		case r := <-a.done:
			a.result(r)
		case <-tick.C:
			a.reload()
			a.flush(false)
		}
	}
}

type change int

const (
	changeNone change = iota
	changeSome
	changeUrgent
)

// apply mirrors a fleet update and sums the fleet up again.
func (a *liveActivities) apply(u *pb.FleetUpdate) change {
	first := !a.started
	a.started = true
	if u.Full {
		a.sessions, a.ixs = map[string]*pb.SessionSummary{}, map[string]*pb.Interaction{}
	}
	for _, m := range u.Machines {
		a.machines[m.MachineId] = m.Name
	}
	for _, s := range u.Sessions {
		a.sessions[sessionKey(s.Ref)] = s
	}
	for _, ix := range u.Interactions {
		if ix.State == pb.InteractionState_INTERACTION_STATE_PENDING {
			a.ixs[ix.Id] = ix
		} else {
			delete(a.ixs, ix.Id)
		}
	}
	for _, d := range u.Deleted {
		switch d.Kind {
		case kindSession:
			delete(a.sessions, d.Key)
		case kindInteraction:
			delete(a.ixs, d.Key)
		}
	}
	g := glanceOf(a.h.ID, a.sessions, a.ixs, a.machines)
	body, _ := json.Marshal(g)
	urgent := map[string]bool{}
	for id, ix := range a.ixs {
		key := "i:" + id
		if a.urgent[key] || !paneUnverified(a.sessions[sessionKey(ix.GetSession())]) {
			urgent[key] = true
		}
	}
	for k, s := range a.sessions {
		key := "s:" + k
		if paneUnverified(s) && a.urgent[key] ||
			!paneUnverified(s) && s.State == pb.SessionState_SESSION_STATE_NEEDS_YOU {
			urgent[key] = true
		}
	}
	isNew := false
	for k := range urgent {
		isNew = isNew || !a.urgent[k]
	}
	same := string(body) == string(a.body)
	a.glance, a.body, a.urgent = g, body, urgent
	if g.Active() {
		a.idleSince = time.Time{}
	} else if a.idleSince.IsZero() {
		a.idleSince = a.h.now()
	}
	switch {
	case first:
		return changeSome
	case isNew:
		return changeUrgent
	case same:
		return changeNone
	}
	return changeSome
}

func (a *liveActivities) dev(id string) *activityDev {
	d := a.devs[id]
	if d == nil {
		d = &activityDev{out: &activityOutbox{}}
		a.devs[id] = d
	}
	return d
}

// reload reads the tokens again: a revoked phone's are gone.
func (a *liveActivities) reload() {
	targets, err := a.h.store.LiveActivities()
	if err != nil {
		a.h.log.Warn("listing live activity tokens failed", "err", err)
		return
	}
	now := a.h.now()
	a.targets = map[string]LiveActivityTarget{}
	for _, t := range targets {
		a.targets[t.DeviceID] = t
		if d := a.dev(t.DeviceID); t.UpdateToken != "" && d.since.IsZero() {
			d.since = now
		}
	}
}

// registered takes a phone's word on its activity. One the hub started
// shows what it was started with; one the app started, it kept in front
// (flush forgets what was pushed meanwhile).
func (a *liveActivities) registered(r activityRegistration) {
	t := r.t
	d := a.dev(t.DeviceID)
	switch old := a.targets[t.DeviceID]; {
	case t.UpdateToken == "" && !r.running:
		d.since = time.Time{}
	case t.UpdateToken != old.UpdateToken || d.since.IsZero():
		d.since = a.h.now()
	}
	if t.StartToken == "" && t.UpdateToken == "" {
		delete(a.targets, t.DeviceID)
		return
	}
	a.targets[t.DeviceID] = t
}

// result forgets a token APNs no longer takes, and lets a start that
// failed be tried again.
func (a *liveActivities) result(r activityResult) {
	if r.err == nil {
		return
	}
	t, ok := a.targets[r.t.DeviceID]
	d := a.dev(r.t.DeviceID)
	if r.p.Event == "start" && t.UpdateToken == "" {
		d.since, d.retry = time.Time{}, a.h.now().Add(activityRetry)
	}
	if !ok || !errors.Is(r.err, ErrPushTokenGone) {
		return
	}
	switch {
	case r.p.Event == "start" && t.StartToken == r.p.Token:
		t.StartToken = ""
	case r.p.Event != "start" && t.UpdateToken == r.p.Token:
		t.UpdateToken, d.since = "", time.Time{}
	default:
		return
	}
	a.save(t)
}

// save keeps a phone's tokens as they are now.
func (a *liveActivities) save(t LiveActivityTarget) {
	if t.StartToken == "" && t.UpdateToken == "" {
		delete(a.targets, t.DeviceID)
	} else {
		a.targets[t.DeviceID] = t
	}
	if err := a.h.store.PutLiveActivity(t); err != nil {
		a.h.log.Warn("saving live activity tokens failed", "err", err)
	}
}

// flush brings each phone in the background up to date: starts, updates
// or ends its activity. urgent: a new card, pushed with high priority.
func (a *liveActivities) flush(urgent bool) {
	h := a.h
	now := h.now()
	active := a.glance.Active()
	for id, t := range a.targets {
		d := a.dev(id)
		if h.foreground(id) {
			d.sent = "" // the app keeps the activity itself
			continue
		}
		if !d.since.IsZero() && now.Sub(d.since) >= activityMaxAge {
			// iOS has ended it by now.
			d.since = time.Time{}
			if t.UpdateToken != "" {
				t.UpdateToken = ""
				a.save(t)
			}
		}
		switch {
		case t.UpdateToken == "" && !d.since.IsZero():
			// Started by a push; the app has not told its token yet.
		case t.UpdateToken != "" && !active && !a.idleSince.IsZero() && now.Sub(a.idleSince) >= activityIdle:
			a.send(t, d, "end", t.UpdateToken, 5, now)
			t.UpdateToken, d.since = "", time.Time{}
			a.save(t)
		case t.UpdateToken != "":
			stale := active && now.Sub(d.sentAt) >= activityStale/2
			if string(a.body) == d.sent && !stale {
				continue
			}
			prio := 5
			if urgent {
				prio = 10
			}
			a.send(t, d, "update", t.UpdateToken, prio, now)
		case t.StartToken != "" && active && !now.Before(d.retry) && !h.atComputer(id):
			// Its owner is away from the computer, as far as the hub knows.
			a.send(t, d, "start", t.StartToken, 10, now)
			d.since = now
		}
	}
}

// send queues a push to one phone; they go out in order.
func (a *liveActivities) send(t LiveActivityTarget, d *activityDev, event, token string, prio int, now time.Time) {
	d.ts = max(now.Unix(), d.ts+1)
	d.sent, d.sentAt = string(a.body), now
	p := LiveActivityPush{Event: event, Token: token, Payload: activityPayload(event, a.glance, d.ts, now),
		Priority: prio, Expiration: now.Add(activityStale)}
	d.out.add(t, p, a.deliver)
}

// deliver sends one push, once: the next change sends the glance again.
func (a *liveActivities) deliver(t LiveActivityTarget, p LiveActivityPush) {
	ctx, cancel := context.WithTimeout(context.Background(), pushTimeout)
	err := a.sender.SendLiveActivity(ctx, t, p)
	cancel()
	switch {
	case err == nil:
		return
	case errors.Is(err, ErrPushTokenGone):
		a.h.log.Info("live activity token gone; forgetting it", "device", t.DeviceID, "event", p.Event)
	default:
		a.h.log.Info("live activity push failed", "device", t.DeviceID, "event", p.Event, "err", err)
	}
	select {
	case a.done <- activityResult{t, p, err}:
	default:
	}
}

// activityOutbox sends one phone's pushes one at a time, in order: Apple
// keeps the one with the latest timestamp, and two in the same second
// could otherwise land the wrong way round.
type activityOutbox struct {
	mu    sync.Mutex
	queue []queuedActivityPush
	busy  bool
}

type queuedActivityPush struct {
	t LiveActivityTarget
	p LiveActivityPush
}

// Pushes waiting beyond this many are old news.
const activityBacklog = 8

func (o *activityOutbox) add(t LiveActivityTarget, p LiveActivityPush, deliver func(LiveActivityTarget, LiveActivityPush)) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.queue = append(o.queue, queuedActivityPush{t, p})
	if n := len(o.queue); n > activityBacklog {
		o.queue = o.queue[n-activityBacklog:]
	}
	if o.busy {
		return
	}
	o.busy = true
	go func() {
		for {
			o.mu.Lock()
			if len(o.queue) == 0 {
				o.busy = false
				o.mu.Unlock()
				return
			}
			q := o.queue[0]
			o.queue = o.queue[1:]
			o.mu.Unlock()
			deliver(q.t, q.p)
		}
	}()
}

// PutLiveActivity stores a phone's Live Activity tokens; none: forgets
// them. A token belongs to one device: an app paired again takes it over.
func (s *Store) PutLiveActivity(t LiveActivityTarget) error {
	if t.StartToken == "" && t.UpdateToken == "" {
		return s.DeleteLiveActivity(t.DeviceID)
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, tok := range []string{t.StartToken, t.UpdateToken} {
		if tok == "" {
			continue
		}
		if _, err := tx.Exec(`DELETE FROM live_activities WHERE (start_token = ? OR update_token = ?) AND device_id != ?`, tok, tok, t.DeviceID); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`INSERT INTO live_activities (device_id, app_id, sandbox, start_token, update_token, updated_ms) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (device_id) DO UPDATE SET app_id = excluded.app_id, sandbox = excluded.sandbox,
		start_token = excluded.start_token, update_token = excluded.update_token, updated_ms = excluded.updated_ms`,
		t.DeviceID, t.AppID, t.Sandbox, t.StartToken, t.UpdateToken, time.Now().UnixMilli()); err != nil {
		return err
	}
	return tx.Commit()
}

// DeleteLiveActivity forgets a phone's Live Activity tokens.
func (s *Store) DeleteLiveActivity(deviceID string) error {
	_, err := s.db.Exec(`DELETE FROM live_activities WHERE device_id = ?`, deviceID)
	return err
}

// LiveActivities lists the Live Activity tokens of devices that are not
// revoked.
func (s *Store) LiveActivities() ([]LiveActivityTarget, error) {
	rows, err := s.db.Query(`SELECT l.device_id, l.app_id, l.sandbox, l.start_token, l.update_token FROM live_activities l
		JOIN devices d ON d.id = l.device_id WHERE d.revoked = 0 ORDER BY l.device_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LiveActivityTarget
	for rows.Next() {
		var t LiveActivityTarget
		if err := rows.Scan(&t.DeviceID, &t.AppID, &t.Sandbox, &t.StartToken, &t.UpdateToken); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}
