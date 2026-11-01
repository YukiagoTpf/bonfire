package hub

import (
	"context"
	"encoding/json"
	"errors"
	"path"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"google.golang.org/protobuf/proto"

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

// ErrPushTokenGone from a sender means the device's token is dead.
var ErrPushTokenGone = errors.New("push token is gone")

// PushMessage is one push: data for the app to show.
type PushMessage struct {
	Data map[string]string
	// A newer push with the same key replaces one not delivered yet.
	CollapseKey string
	TTL         time.Duration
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
	h.mu.Lock()
	enabled := len(h.senders) > 0
	h.mu.Unlock()
	if !enabled {
		return
	}
	h.refreshPushable()
	p := &pusher{h: h, in: make(chan *pb.FleetUpdate, pushQueue), ixs: map[string]*pb.Interaction{},
		sessions: map[string]*pb.SessionSummary{}, machines: map[string]string{}, timers: map[string]*time.Timer{}}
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
			p.mu.Unlock()
			return
		case u := <-p.in:
			p.handle(u)
		}
	}
}

func (p *pusher) handle(u *pb.FleetUpdate) {
	// The first update is how things stand; only later changes push.
	first := !p.started
	p.started = true
	p.mu.Lock()
	if u.Full {
		p.ixs = map[string]*pb.Interaction{}
		p.sessions = map[string]*pb.SessionSummary{}
	}
	for _, m := range u.Machines {
		p.machines[m.MachineId] = m.Name
	}
	var ended []*pb.SessionSummary
	for _, s := range u.Sessions {
		key := sessionKey(s.Ref)
		prev := p.sessions[key]
		p.sessions[key] = s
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

	for _, ix := range u.Interactions {
		prev := p.ixs[ix.Id]
		p.ixs[ix.Id] = ix
		if first {
			continue
		}
		pending := ix.State == pb.InteractionState_INTERACTION_STATE_PENDING
		was := prev != nil && prev.State == pb.InteractionState_INTERACTION_STATE_PENDING
		switch {
		case pending && !was:
			p.needsYou(ix)
		case was && !pending:
			p.dismiss(ix)
		}
	}
	for _, d := range u.Deleted {
		if d.Kind != kindInteraction {
			continue
		}
		if prev := p.ixs[d.Key]; prev != nil && prev.State == pb.InteractionState_INTERACTION_STATE_PENDING {
			p.dismiss(prev)
		}
		delete(p.ixs, d.Key)
	}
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
	data := p.base("turn_done", sum, machine)
	data["text"] = clip(plain(sum.LastText))
	data["duration_ms"] = strconv.FormatInt(sum.LastTurnDurationMs, 10)
	dur := time.Duration(sum.LastTurnDurationMs) * time.Millisecond
	p.send(PushMessage{Data: data, CollapseKey: "t:" + key, TTL: turnTTL}, func(prefs *pb.PushPrefs) bool {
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
	})
}

// base is what every push about a session carries.
func (p *pusher) base(kind string, s *pb.SessionSummary, machine string) map[string]string {
	title := s.GetTitle()
	if title == "" && s.GetCwd() != "" {
		title = path.Base(s.GetCwd())
	}
	return map[string]string{
		"v": "1", "kind": kind, "hub": p.h.ID, "hub_name": p.h.Name,
		"session": sessionKey(s.GetRef()), "title": clip(title), "machine": machine, "agent": s.GetAgent(),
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

// needsYou pushes a new card with what a notification needs to answer it.
func (p *pusher) needsYou(ix *pb.Interaction) {
	s, machine := p.sessionOf(ix)
	data := p.base("needs_you", s, machine)
	data["ix"] = ix.Id
	data["text"] = clip(ix.GetTitle())
	var opts []pushOption
	switch d := ix.Content.(type) {
	case *pb.Interaction_Question:
		data["ix_kind"] = "question"
		if qs := d.Question.GetQuestions(); len(qs) > 0 {
			data["text"] = clip(qs[0].GetQuestion())
			if len(qs) == 1 && !qs[0].GetMultiSelect() {
				for _, o := range qs[0].GetOptions() {
					opts = append(opts, pushOption{Key: o.GetLabel(), Label: o.GetLabel()})
				}
			}
		}
	case *pb.Interaction_Plan:
		data["ix_kind"] = "plan"
		data["text"] = clip(plain(d.Plan.GetPlanMarkdown()))
	case *pb.Interaction_Permission:
		data["ix_kind"] = "permission"
		data["text"] = clip(d.Permission.GetToolName() + ": " + d.Permission.GetSummary())
	case *pb.Interaction_Dialog:
		data["ix_kind"] = "dialog"
		data["text"] = clip(d.Dialog.GetQuestion())
		data["rev"] = d.Dialog.GetRev()
		for _, o := range d.Dialog.GetOptions() {
			if o.GetKind() == "type_something" {
				continue // needs typing: done in the app
			}
			opts = append(opts, pushOption{Key: o.GetKey(), Label: o.GetLabel()})
		}
	}
	if len(opts) > pushOptions {
		opts = opts[:pushOptions]
	}
	if len(opts) > 0 {
		b, _ := json.Marshal(opts)
		data["options"] = string(b)
	}
	p.send(PushMessage{Data: data, CollapseKey: "i:" + ix.Id, TTL: cardTTL}, func(prefs *pb.PushPrefs) bool {
		return !prefs.GetMuteNeedsYou()
	})
}

// dismiss tells phones to take a card's notification down. Its collapse
// key also replaces the card's push if that was not delivered yet.
func (p *pusher) dismiss(ix *pb.Interaction) {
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
	p.send(PushMessage{Data: data, CollapseKey: "i:" + ix.Id, TTL: cardTTL}, func(prefs *pb.PushPrefs) bool {
		return !prefs.GetMuteNeedsYou()
	})
}

// send delivers a push to every device that wants it and is not looking at
// the app.
func (p *pusher) send(m PushMessage, wants func(*pb.PushPrefs) bool) {
	h := p.h
	targets, err := h.store.PushTargets()
	if err != nil {
		h.log.Warn("listing push targets failed", "err", err)
		return
	}
	for _, t := range targets {
		h.mu.Lock()
		sender := h.senders[t.Platform]
		h.mu.Unlock()
		if sender == nil || !wants(t.Prefs) || h.foreground(t.DeviceID) {
			continue
		}
		go h.deliverPush(sender, t, m)
	}
}

func (h *Hub) deliverPush(s PushSender, t PushTarget, m PushMessage) {
	backoff := time.Second
	for i := 0; i < pushRetries; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), pushTimeout)
		err := s.Send(ctx, t, m)
		cancel()
		if err == nil {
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
		h.log.Info("push failed", "device", t.DeviceID, "kind", m.Data["kind"], "err", err)
		time.Sleep(backoff)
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
	return strings.Join(out, " ")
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
