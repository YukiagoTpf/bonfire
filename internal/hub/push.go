package hub

import (
	"context"
	"encoding/json"
	"errors"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"google.golang.org/protobuf/proto"

	"github.com/YukiagoTpf/bonfire/internal/danger"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// Push decisions (docs/architecture.md §9.1, docs/protocol.md §13).
const (
	defaultLongTurn = 120 * time.Second
	pushQueue       = 4096
	pushTimeout     = 15 * time.Second
	pushRetries     = 3
	// How long a push may wait for an offline phone.
	cardTTL = 30 * time.Minute
	turnTTL = time.Hour
	// Push texts are short; the app shows the rest.
	pushText    = 200
	pushOptions = 4
)

// turnDoneDelay is how long a finished turn waits for someone to look
// before it is pushed (a variable for tests).
var turnDoneDelay = 60 * time.Second

// cardSettle is how long a card answered on the computer keeps its
// notification up for the session's next card. A dialog read off the screen
// becomes a new card on every change (the next question, each typed word);
// pushing each would buzz the phone again and again (a variable for tests).
var cardSettle = 3 * time.Second

// ErrPushTokenGone from a sender means the device's token is dead.
var ErrPushTokenGone = errors.New("push token is gone")

// PushMessage is one push: data for the app to show.
type PushMessage struct {
	Data map[string]string
	// A newer push with the same key replaces one not delivered yet.
	CollapseKey string
	TTL         time.Duration
	expiresAt   time.Time // absolute expiry when retries must share one lifetime
	// May wait until the phone is awake (FCM's normal priority): for news
	// that does not need the phone now.
	Normal bool
	// The phone may still show a card after the session disappears from
	// its fleet view, even if the app is currently in front.
	dismissHidden bool
}

// PushSender delivers pushes on one platform.
type PushSender interface {
	Send(ctx context.Context, t PushTarget, m PushMessage) error
}

// SetPushSender enables pushes on a platform. Call before Run.
func (h *Hub) SetPushSender(p pb.PushPlatform, s PushSender) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.senders[p] = s
}

// refreshPushable counts the devices that would get a card's push; they
// count as able to answer (docs/architecture.md §8.2).
func (h *Hub) refreshPushable() {
	targets, err := h.store.PushTargets()
	if err != nil {
		h.log.Warn("listing push targets failed", "err", err)
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	n := 0
	for _, t := range targets {
		if h.senders[t.Platform] != nil && !t.Prefs.GetMuteNeedsYou() {
			n++
		}
	}
	h.pushable = n
}

// registerPush stores a device's token.
func (h *Hub) registerPush(dev *Device, r *pb.RegisterPush) error {
	if !canAnswer(dev.Role) {
		return protocol.Errorf(protocol.CodeForbidden, "this device gets no pushes")
	}
	if r.Token == "" || len(r.Token) > 4096 || (r.Platform != pb.PushPlatform_PUSH_PLATFORM_FCM && r.Platform != pb.PushPlatform_PUSH_PLATFORM_APNS) {
		return protocol.Errorf(protocol.CodeInvalid, "bad push registration")
	}
	if r.Platform == pb.PushPlatform_PUSH_PLATFORM_APNS && r.AppId == "" {
		return protocol.Errorf(protocol.CodeInvalid, "APNs needs the app's bundle id")
	}
	prefs := r.GetPrefs()
	if prefs == nil {
		prefs = &pb.PushPrefs{}
	}
	if err := h.store.PutPushTarget(PushTarget{DeviceID: dev.ID, Platform: r.Platform, Token: r.Token, AppID: r.AppId, Prefs: prefs, Sandbox: r.Sandbox}); err != nil {
		return err
	}
	h.refreshPushable()
	return nil
}

func (h *Hub) unregisterPush(dev *Device) error {
	if err := h.store.DeletePushTarget(dev.ID); err != nil {
		return err
	}
	h.refreshPushable()
	return nil
}

// foreground reports whether a device has a connection in the foreground.
func (h *Hub) foreground(deviceID string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.clients {
		if c.dev.ID == deviceID && c.hello.Load() && c.foreground.Load() {
			return true
		}
	}
	return false
}

// pusher follows the fleet like a client and turns its changes into pushes.
type pusher struct {
	h  *Hub
	in chan *pb.FleetUpdate

	started bool
	ixs     map[string]*pb.Interaction

	mu       sync.Mutex // sessions and timers, also used by timer callbacks
	sessions map[string]*pb.SessionSummary
	machines map[string]string // id → name
	timers   map[string]*time.Timer
	// Per session: its pending cards, the card we notified about (one per
	// session), and a take-down held back for cardSettle.
	cards map[string]map[string]bool
	shown map[string]shownCard
	held  map[string]*heldDismiss
	// Pending cards already notified before their pane became unverified.
	// Keep these IDs until the cards close, across any number of restores.
	withdrawn map[string]bool
	// Per session: cards held back while someone has it open
	// (push_watched.go).
	watched map[string]*watchedHold
	// Cards held back until the hub knows whose they are, by card id
	// (push_team.go).
	teamHeld map[string]*teamHold
	// Interruption notifications wait for their environment's batch to fill.
	troubleBatches map[string]*pendingTroublePush
}

// heldDismiss is a take-down waiting for cardSettle.
type heldDismiss struct{ t *time.Timer }

type shownCard struct {
	id    string
	route noticeRoute
}

func (p *pusher) push(ev *pb.Envelope) {
	u := ev.GetFleetUpdate()
	if u == nil {
		return
	}
	select {
	case p.in <- u:
	default:
		p.h.log.Warn("push queue full; dropping a fleet update")
	}
}

// runPusher follows the fleet until ctx ends.
func (h *Hub) runPusher(ctx context.Context) {
	h.refreshPushable()
	p := &pusher{h: h, in: make(chan *pb.FleetUpdate, pushQueue), ixs: map[string]*pb.Interaction{},
		sessions: map[string]*pb.SessionSummary{}, machines: map[string]string{}, timers: map[string]*time.Timer{},
		cards: map[string]map[string]bool{}, shown: map[string]shownCard{}, held: map[string]*heldDismiss{},
		withdrawn: map[string]bool{}, watched: map[string]*watchedHold{}, teamHeld: map[string]*teamHold{},
		troubleBatches: map[string]*pendingTroublePush{}}
	if err := h.subscribeFleet(p, 0); err != nil {
		h.log.Error("push: following the fleet failed", "err", err)
		return
	}
	defer h.drop(p)
	for {
		select {
		case <-ctx.Done():
			p.mu.Lock()
			for _, t := range p.timers {
				t.Stop()
			}
			for _, d := range p.held {
				d.t.Stop()
			}
			p.stopWatchedLocked()
			p.stopTeamHeldLocked()
			for _, batch := range p.troubleBatches {
				batch.timer.Stop()
			}
			clear(p.troubleBatches)
			p.mu.Unlock()
			return
		case u := <-p.in:
			p.handle(u)
		}
	}
}

func (p *pusher) handle(u *pb.FleetUpdate) {
	// Most pushes follow later changes. Trouble carries a durable delivery
	// mark, so an outstanding incident can also be recovered from a snapshot.
	first := !p.started
	p.started = true
	p.mu.Lock()
	if u.Full {
		p.ixs = map[string]*pb.Interaction{}
		p.sessions = map[string]*pb.SessionSummary{}
		p.cards, p.shown = map[string]map[string]bool{}, map[string]shownCard{}
		clear(p.withdrawn)
		p.stopWatchedLocked()
		p.stopTeamHeldLocked()
	}
	for _, m := range u.Machines {
		p.machines[m.MachineId] = m.Name
	}
	var ended []*pb.SessionSummary
	var dismiss []*pb.Interaction
	var restored []string
	for _, s := range u.Sessions {
		key := sessionKey(s.Ref)
		prev := p.sessions[key]
		p.sessions[key] = s
		if paneUnverified(s) {
			if ix := p.hideSessionLocked(key, s.Ref); ix != nil {
				dismiss = append(dismiss, ix)
			}
			continue
		}
		if paneUnverified(prev) && running(s) {
			restored = append(restored, key)
		}
		if s.Trouble != nil {
			p.scheduleTroubleLocked(s, prev, u.Full)
		}
		if !first && prev != nil && s.LastTurnEndedAtMs > prev.LastTurnEndedAtMs {
			ended = append(ended, s)
		}
	}
	for _, d := range u.Deleted {
		if d.Kind == kindSession {
			delete(p.sessions, d.Key)
			if t := p.timers[d.Key]; t != nil {
				t.Stop()
				delete(p.timers, d.Key)
			}
		}
	}
	for _, s := range ended {
		p.scheduleLocked(s)
	}
	p.mu.Unlock()
	for _, ix := range dismiss {
		p.dismiss(ix, shownCard{}, true)
	}

	for _, ix := range u.Interactions {
		prev := p.ixs[ix.Id]
		p.ixs[ix.Id] = ix
		// A card a worker's leader answers is not the user's (team.go).
		pending := ix.State == pb.InteractionState_INTERACTION_STATE_PENDING && ix.HandledBy == nil
		was := prev != nil && prev.State == pb.InteractionState_INTERACTION_STATE_PENDING && prev.HandledBy == nil
		switch {
		case pending && !was:
			p.cardOpened(ix, !first)
		case was && !pending:
			p.cardClosed(ix)
		}
		if ix.State != pb.InteractionState_INTERACTION_STATE_PENDING {
			p.mu.Lock()
			delete(p.withdrawn, ix.Id)
			p.mu.Unlock()
		}
	}
	for _, d := range u.Deleted {
		if d.Kind != kindInteraction {
			continue
		}
		if prev := p.ixs[d.Key]; prev != nil && prev.State == pb.InteractionState_INTERACTION_STATE_PENDING && prev.HandledBy == nil {
			p.cardClosed(prev)
		}
		delete(p.ixs, d.Key)
		p.mu.Lock()
		delete(p.withdrawn, d.Key)
		p.mu.Unlock()
	}
	for _, key := range restored {
		p.mu.Lock()
		next := p.oldestCardLocked(key)
		p.mu.Unlock()
		if next != nil {
			p.cardOpened(next, true)
		}
	}
}

func (p *pusher) hideSessionLocked(key string, ref *pb.SessionRef) *pb.Interaction {
	if t := p.timers[key]; t != nil {
		t.Stop()
		delete(p.timers, key)
	}
	if d := p.held[key]; d != nil {
		d.t.Stop()
		delete(p.held, key)
	}
	if w := p.watched[key]; w != nil {
		w.t.Stop()
		delete(p.watched, key)
	}
	for id := range p.cards[key] {
		if w := p.teamHeld[id]; w != nil {
			w.t.Stop()
			delete(p.teamHeld, id)
		}
	}
	shown := p.shown[key]
	delete(p.shown, key)
	if p.ixs[shown.id].GetState() == pb.InteractionState_INTERACTION_STATE_PENDING {
		p.withdrawn[shown.id] = true
	}
	if shown.route != noticePhone {
		return nil
	}
	return &pb.Interaction{Id: shown.id, Session: ref, State: pb.InteractionState_INTERACTION_STATE_PENDING}
}

func (p *pusher) oldestCardLocked(key string) *pb.Interaction {
	var next *pb.Interaction
	for id := range p.cards[key] {
		if p.withdrawn[id] {
			continue
		}
		if c := p.ixs[id]; c != nil && (next == nil || c.CreatedAtMs < next.CreatedAtMs ||
			c.CreatedAtMs == next.CreatedAtMs && c.Id < next.Id) {
			next = c
		}
	}
	return next
}

// cardOpened pushes a new card, unless its session's notification is up
// already (docs/protocol.md §13.2).
func (p *pusher) cardOpened(ix *pb.Interaction, push bool) {
	key := sessionKey(ix.Session)
	p.mu.Lock()
	if p.cards[key] == nil {
		p.cards[key] = map[string]bool{}
	}
	p.cards[key][ix.Id] = true
	if d := p.held[key]; d != nil {
		d.t.Stop()
		delete(p.held, key)
	}
	push = push && !p.withdrawn[ix.Id] && !paneUnverified(p.sessions[key]) && p.shown[key].id == ""
	p.mu.Unlock()
	if !push {
		return
	}
	if p.h.cardWaitsOnTeam(ix) {
		p.holdForTeam(key, ix)
		return
	}
	p.pushCard(key, ix)
}

// pushCard pushes a card, unless someone has its session open.
func (p *pusher) pushCard(key string, ix *pb.Interaction) {
	if p.holdWhileWatched(key, ix) {
		return
	}
	p.showCard(key, ix)
}

// cardClosed takes the session's notification down once it has no card
// left; after an answer on the computer, a moment later, in case the
// dialog only changed.
func (p *pusher) cardClosed(ix *pb.Interaction) {
	key := sessionKey(ix.Session)
	local := ix.GetResolvedBy().GetDeviceId() == localDeviceID
	p.mu.Lock()
	delete(p.cards[key], ix.Id)
	shown := p.shown[key]
	hidden := paneUnverified(p.sessions[key])
	withdrawn := p.withdrawn[ix.Id]
	// Held until the hub knew whose it was, and never pushed.
	held := p.teamHeld[ix.Id] != nil
	if held {
		p.teamHeld[ix.Id].t.Stop()
		delete(p.teamHeld, ix.Id)
	}
	if left := p.cards[key]; len(left) > 0 {
		// Still needs you. A card answered away from the computer takes
		// its notification along, and the next card gets one.
		if shown.id != ix.Id || local {
			p.mu.Unlock()
			return
		}
		next := p.oldestCardLocked(key)
		delete(p.shown, key)
		p.mu.Unlock()
		p.dismiss(ix, shown, false)
		if next != nil {
			p.showCard(key, next)
		}
		return
	}
	delete(p.cards, key)
	if shown.id != "" && local {
		d := &heldDismiss{}
		d.t = time.AfterFunc(cardSettle, func() { p.settled(key, d, ix) })
		p.held[key] = d
		p.mu.Unlock()
		return
	}
	delete(p.shown, key)
	p.mu.Unlock()
	if hidden || shown.id == "" && (held || withdrawn) {
		return
	}
	p.dismiss(ix, shown, false)
}

// settled takes down a notification held back, if no card came after.
func (p *pusher) settled(key string, d *heldDismiss, ix *pb.Interaction) {
	p.mu.Lock()
	if p.held[key] != d {
		p.mu.Unlock()
		return
	}
	delete(p.held, key)
	shown := p.shown[key]
	delete(p.shown, key)
	p.mu.Unlock()
	p.dismiss(ix, shown, false)
}

// shownAs is a closed card as the notification phones show for its
// session, which may be an earlier card's.
func shownAs(ix *pb.Interaction, shown string) *pb.Interaction {
	if shown == "" || shown == ix.Id {
		return ix
	}
	c := proto.Clone(ix).(*pb.Interaction)
	c.Id = shown
	return c
}

// scheduleLocked pushes a finished turn later, unless someone looks first.
func (p *pusher) scheduleLocked(s *pb.SessionSummary) {
	key, endedAt := sessionKey(s.Ref), s.LastTurnEndedAtMs
	if t := p.timers[key]; t != nil {
		t.Stop()
	}
	p.timers[key] = time.AfterFunc(turnDoneDelay, func() { p.turnDone(key, endedAt) })
}

func (p *pusher) turnDone(key string, endedAt int64) {
	p.mu.Lock()
	s := p.sessions[key]
	if t := p.timers[key]; t != nil {
		delete(p.timers, key)
	}
	var sum *pb.SessionSummary
	if s != nil {
		sum = proto.Clone(s).(*pb.SessionSummary)
	}
	machine := p.machines[s.GetRef().GetMachineId()]
	p.mu.Unlock()
	if sum == nil || sum.LastTurnEndedAtMs != endedAt || sum.SeenAtMs >= endedAt || sum.State != pb.SessionState_SESSION_STATE_UNREAD {
		return // looked at, superseded, or busy again
	}
	if sum.Role == pb.SessionRole_SESSION_ROLE_WORKER && !sum.TakenOver {
		return // its leader looks after it (docs/architecture.md §5.8)
	}
	if p.h.quietTurnEnd(key, endedAt) {
		return // the team put the turn in (docs/protocol.md §11.12)
	}
	if !pushesTurnDone(sum, p.h.onBoard(sum.Ref)) {
		return
	}
	data := p.base("turn_done", sum, machine)
	data["text"] = clip(plainRedacted(sum.LastText))
	data["duration_ms"] = strconv.FormatInt(sum.LastTurnDurationMs, 10)
	dur := time.Duration(sum.LastTurnDurationMs) * time.Millisecond
	inUse := p.h.computerInUseOnce(sum)
	p.h.sendNotice(sum.Ref, PushMessage{Data: data, CollapseKey: "t:" + key, TTL: turnTTL}, func(t PushTarget) bool {
		prefs := t.Prefs
		if p.h.atComputer(t.DeviceID) {
			return false // its owner went back to the computer (handoff.go)
		}
		if !wantsTurnDone(prefs, dur) {
			return false
		}
		// Someone uses the computer the session runs on (presence.go).
		return prefs.GetPushAtComputer() || !inUse()
	})
}

// wantsTurnDone tells whether a device's prefs ask for a turn of dur.
func wantsTurnDone(prefs *pb.PushPrefs, dur time.Duration) bool {
	switch prefs.GetTurnDone() {
	case pb.TurnDonePush_TURN_DONE_PUSH_NEVER:
		return false
	case pb.TurnDonePush_TURN_DONE_PUSH_ALWAYS:
		return true
	}
	long := defaultLongTurn
	if s := prefs.GetLongTurnSeconds(); s > 0 {
		long = time.Duration(s) * time.Second
	}
	return dur >= long
}

// base is what every push about a session carries.
func (p *pusher) base(kind string, s *pb.SessionSummary, machine string) map[string]string {
	title := s.GetTitle()
	if title == "" && s.GetCwd() != "" {
		title = path.Base(s.GetCwd())
	}
	return map[string]string{
		"v": "1", "kind": kind, "hub": p.h.ID, "hub_name": redactSecrets(p.h.Name),
		"session": sessionKey(s.GetRef()), "title": clip(redactSecrets(title)), "machine": redactSecrets(machine), "agent": s.GetAgent(),
		"ts": strconv.FormatInt(p.h.now().UnixMilli(), 10),
	}
}

func (p *pusher) sessionOf(ix *pb.Interaction) (*pb.SessionSummary, string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	s := p.sessions[sessionKey(ix.Session)]
	if s == nil {
		s = &pb.SessionSummary{Ref: ix.Session}
	}
	return proto.Clone(s).(*pb.SessionSummary), p.machines[ix.GetSession().GetMachineId()]
}

type pushOption struct {
	Key   string `json:"key"`
	Label string `json:"label"`
}

func (p *pusher) showCard(key string, ix *pb.Interaction) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.cards[key][ix.Id] || p.withdrawn[ix.Id] || p.shown[key].id != "" {
		return
	}
	if route := p.needsYou(ix); route != noticeNone {
		p.shown[key] = shownCard{id: ix.Id, route: route}
	}
}

// needsYou builds a new card notification and picks its delivery route.
// The caller holds p.mu.
func (p *pusher) needsYou(ix *pb.Interaction) noticeRoute {
	s := p.sessions[sessionKey(ix.Session)]
	if s == nil {
		s = &pb.SessionSummary{Ref: ix.Session}
	}
	machine := p.machines[ix.GetSession().GetMachineId()]
	if !pushesCard(s, ix) {
		return noticeNone
	}
	data := p.base("needs_you", s, machine)
	data["ix"] = ix.Id
	data["text"] = clip(redactSecrets(ix.GetTitle()))
	var opts []pushOption
	switch d := ix.Content.(type) {
	case *pb.Interaction_Question:
		data["ix_kind"] = "question"
		if qs := d.Question.GetQuestions(); len(qs) > 0 {
			data["text"] = clip(redactSecrets(qs[0].GetQuestion()))
			// Options with previews are picked in the app, where the previews show.
			// Single-select question options use raw labels in Key for exact
			// resolution, so if any option triggers redaction we omit inline options
			// on that push and let the user choose inside the app.
			if len(qs) == 1 && !qs[0].GetMultiSelect() && !hasPreviews(qs[0]) {
				for _, o := range qs[0].GetOptions() {
					label := o.GetLabel()
					if redactSecrets(label) != label {
						opts = nil
						break
					}
					opts = append(opts, pushOption{Key: label, Label: label})
				}
			}
		}
	case *pb.Interaction_Plan:
		data["ix_kind"] = "plan"
		data["text"] = clip(plainRedacted(d.Plan.GetPlanMarkdown()))
	case *pb.Interaction_Permission:
		data["ix_kind"] = "permission"
		// No allow button on a notification for what cannot be undone, nor
		// for a card the daemon would not allow just once (docs/protocol.md
		// §13.3): kinds old apps give no buttons at all.
		switch {
		case !allowsOnce(d.Permission):
			data["ix_kind"] = "permission_open"
		case danger.Of(d.Permission):
			data["ix_kind"] = "permission_destructive"
		}
		data["text"] = clip(redactSecrets(d.Permission.GetToolName() + ": " + d.Permission.GetSummary()))
	case *pb.Interaction_Dialog:
		data["ix_kind"] = "dialog"
		data["text"] = clip(redactSecrets(d.Dialog.GetQuestion()))
		data["rev"] = d.Dialog.GetRev()
		for _, o := range d.Dialog.GetOptions() {
			if o.GetKind() == "type_something" {
				continue // needs typing: done in the app
			}
			if redactSecrets(o.GetKey()) != o.GetKey() {
				opts = nil
				break
			}
			opts = append(opts, pushOption{Key: o.GetKey(), Label: redactSecrets(o.GetLabel())})
		}
	}
	if len(opts) > pushOptions {
		opts = opts[:pushOptions]
	}
	if len(opts) > 0 {
		b, _ := json.Marshal(opts)
		data["options"] = string(b)
	}
	return p.h.sendNotice(ix.Session, PushMessage{Data: data, CollapseKey: "i:" + ix.Id, TTL: cardTTL}, func(t PushTarget) bool {
		prefs := t.Prefs
		return !prefs.GetMuteNeedsYou()
	})
}

// allowsOnce: the card can be allowed just this once, which is what a
// notification's 「允许」 sends. A runtime card says so with an allow_once
// option (none without options); the others with the ONCE scope.
func allowsOnce(p *pb.PermissionRequest) bool {
	if len(p.GetOptions()) > 0 {
		for _, o := range p.GetOptions() {
			if o.GetKind() == "allow_once" {
				return true
			}
		}
		return false
	}
	return slices.Contains(p.GetScopes(), pb.PermissionScope_PERMISSION_SCOPE_ONCE)
}

// dismiss tells phones to take a card's notification down. Its collapse
// key also replaces the card's push if that was not delivered yet.
func (p *pusher) dismiss(ix *pb.Interaction, shown shownCard, hidden bool) {
	if shown.route == noticeDesktop {
		return
	}
	ix = shownAs(ix, shown.id)
	s, machine := p.sessionOf(ix)
	data := p.base("dismiss", s, machine)
	data["ix"] = ix.Id
	data["state"] = enumWord(ix.State.String(), "INTERACTION_STATE_")
	if by := ix.GetResolvedBy(); by != nil {
		data["by"] = by.GetDeviceName()
		if by.GetDeviceId() == localDeviceID {
			data["by"] = localDeviceID
		}
	}
	p.h.sendPush(PushMessage{Data: data, CollapseKey: "i:" + ix.Id, TTL: cardTTL, dismissHidden: hidden}, func(t PushTarget) bool {
		return hidden || !t.Prefs.GetMuteNeedsYou()
	})
}

func (h *Hub) sendPush(m PushMessage, wants func(t PushTarget) bool) int {
	targets, err := h.store.PushTargets()
	if err != nil {
		h.log.Warn("listing push targets failed", "err", err)
		return 0
	}
	return h.sendPhonePush(targets, m, wants)
}

// sendPhonePush delivers to each device that wants it and is not in front.
func (h *Hub) sendPhonePush(targets []PushTarget, m PushMessage, wants func(t PushTarget) bool) int {
	if h.pushSessionHidden(m) {
		return 0
	}
	n := 0
	for _, t := range targets {
		h.mu.Lock()
		sender := h.senders[t.Platform]
		h.mu.Unlock()
		if sender == nil || !wants(t) || !m.dismissHidden && h.foreground(t.DeviceID) {
			continue
		}
		n++
		go h.deliverPush(sender, t, m)
	}
	return n
}

// Check the live hub state as well as the pusher's mirror, which may still
// have the preceding fleet revision when a timer fires.
func (h *Hub) pushSessionHidden(m PushMessage) bool {
	key := m.Data["session"]
	if key == "" || m.Data["kind"] == "dismiss" {
		return false
	}
	return h.paneUnverifiedNow(key)
}

func (h *Hub) paneUnverifiedNow(key string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.paneUnverifiedLocked(key)
}

func (h *Hub) deliverPush(s PushSender, t PushTarget, m PushMessage) {
	h.deliverPushContext(context.Background(), s, t, m)
}

func (h *Hub) deliverPushContext(parent context.Context, s PushSender, t PushTarget, m PushMessage) {
	backoff := time.Second
	for i := 0; i < pushRetries && parent.Err() == nil; i++ {
		if h.pushSessionHidden(m) {
			return
		}
		if !m.expiresAt.IsZero() {
			m.TTL = m.expiresAt.Sub(h.now())
			if m.TTL <= 0 {
				return
			}
		}
		ctx, cancel := context.WithTimeout(parent, pushTimeout)
		err := s.Send(ctx, t, m)
		cancel()
		if err == nil || parent.Err() != nil {
			return
		}
		if errors.Is(err, ErrPushTokenGone) {
			h.log.Info("push token gone; forgetting it", "device", t.DeviceID)
			if err := h.store.DeletePushTarget(t.DeviceID); err != nil {
				h.log.Warn("deleting push target failed", "err", err)
			}
			h.refreshPushable()
			return
		}
		if m.Data["kind"] == "plugin" {
			h.log.Info("plugin push failed", "device", t.DeviceID)
		} else {
			h.log.Info("push failed", "device", t.DeviceID, "kind", m.Data["kind"], "err", err)
		}
		select {
		case <-parent.Done():
			return
		case <-time.After(backoff):
		}
		backoff *= 4
	}
}

var (
	mdLead  = regexp.MustCompile(`^(#+|[-*+>]|\d+[.)])\s+`)
	mdLink  = regexp.MustCompile(`!?\[([^\]]*)\]\([^)]*\)`)
	mdMarks = strings.NewReplacer("**", "", "__", "", "~~", "", "`", "")
)

// plain turns Markdown into one line to read on a lock screen: no marks,
// no code blocks, no breaks.
func plain(md string) string {
	return strings.Join(plainLines(md), " ")
}

// plainRedacted flattens Markdown to one line after redacting secrets with line
// boundaries preserved, so an unquoted header on one line cannot swallow the
// next line.
func plainRedacted(md string) string {
	var b strings.Builder
	for _, l := range plainLines(md) {
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(l)
		if b.Len() >= redactInputLimit {
			break
		}
	}
	if b.Len() == 0 {
		return ""
	}
	return strings.ReplaceAll(redactSecrets(b.String()), "\n", " ")
}

// plainLines is Markdown's lines of text without marks, leaving out code
// blocks, empty lines and rules.
func plainLines(md string) []string {
	var out []string
	fence := false
	for l := range strings.Lines(md) {
		l = strings.TrimSpace(l)
		if strings.HasPrefix(l, "```") {
			fence = !fence
			continue
		}
		if fence || l == "" || strings.Trim(l, "-*_|: ") == "" {
			continue
		}
		l = mdLead.ReplaceAllString(l, "")
		out = append(out, mdMarks.Replace(mdLink.ReplaceAllString(l, "$1")))
	}
	return out
}

func hasPreviews(q *pb.Question) bool {
	for _, o := range q.GetOptions() {
		if o.GetPreview() != "" {
			return true
		}
	}
	return false
}

func clip(s string) string {
	if utf8.RuneCountInString(s) <= pushText {
		return s
	}
	return string([]rune(s)[:pushText-1]) + "…"
}

func enumWord(s, prefix string) string {
	if len(s) > len(prefix) && s[:len(prefix)] == prefix {
		s = s[len(prefix):]
	}
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}
