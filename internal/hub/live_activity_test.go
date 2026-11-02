package hub

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func TestGlanceOf(t *testing.T) {
	ref := func(sid string) *pb.SessionRef {
		return &pb.SessionRef{MachineId: "m1", EnvId: "native", SessionId: sid}
	}
	sessions := map[string]*pb.SessionSummary{}
	add := func(s *pb.SessionSummary) { sessions[sessionKey(s.Ref)] = s }
	add(&pb.SessionSummary{Ref: ref("a"), Agent: "claude", Title: "fix login", State: pb.SessionState_SESSION_STATE_WORKING,
		ActivityKind: pb.ToolKind_TOOL_KIND_RUN, Activity: "go test ./...", ActivitySinceMs: 9_000_000, TurnStartedAtMs: 5_000_000, UpdatedAtMs: 9_500_000})
	add(&pb.SessionSummary{Ref: ref("b"), Agent: "codex", Cwd: "/home/me/project", State: pb.SessionState_SESSION_STATE_WORKING, UpdatedAtMs: 4_000_000})
	add(&pb.SessionSummary{Ref: ref("c"), Agent: "claude", Title: "docs", State: pb.SessionState_SESSION_STATE_NEEDS_YOU, UpdatedAtMs: 8_000_000})
	add(&pb.SessionSummary{Ref: ref("d"), Agent: "pi", Title: "old news", State: pb.SessionState_SESSION_STATE_UNREAD,
		LastText: "**All** done:\n- fixed", LastTurnEndedAtMs: 3_000_000})
	add(&pb.SessionSummary{Ref: ref("e"), Agent: "claude", Title: "quiet", State: pb.SessionState_SESSION_STATE_IDLE})
	add(&pb.SessionSummary{Ref: ref("f"), Agent: "claude", Title: strings.Repeat("长", 100), State: pb.SessionState_SESSION_STATE_UNREAD, LastTurnEndedAtMs: 7_000_000})
	ixs := map[string]*pb.Interaction{
		"q2": {Id: "q2", Session: ref("c"), State: pb.InteractionState_INTERACTION_STATE_PENDING, CreatedAtMs: 7_500_000,
			Content: &pb.Interaction_Permission{Permission: &pb.PermissionRequest{ToolName: "Bash", Summary: "rm -rf build"}}},
		"q1": {Id: "q1", Session: ref("c"), State: pb.InteractionState_INTERACTION_STATE_PENDING, CreatedAtMs: 6_000_000,
			Content: &pb.Interaction_Question{Question: &pb.Questions{Questions: []*pb.Question{{Question: "Which color?"}}}}},
		"old": {Id: "old", Session: ref("c"), State: pb.InteractionState_INTERACTION_STATE_RESOLVED, CreatedAtMs: 1_000_000},
	}
	g := glanceOf("h1", sessions, ixs, map[string]string{"m1": "my-mac"})
	if g.NeedsYou != 1 || g.Working != 2 || g.Unseen != 2 || !g.Active() {
		t.Fatalf("counts %+v", g)
	}
	got := []string{}
	for _, s := range g.Sessions {
		got = append(got, s.Session[len("m1/native/"):])
	}
	// Needs you, then working longest first; only three.
	if !slices.Equal(got, []string{"c", "b", "a"}) {
		t.Fatalf("order %v", got)
	}
	c, b, a := g.Sessions[0], g.Sessions[1], g.Sessions[2]
	if c.State != "needs_you" || c.Card != "question" || c.Text != "Which color?" || c.Since != 6000 || c.Machine != "my-mac" || c.Hub != "h1" {
		t.Errorf("needs you %+v", c)
	}
	if a.State != "working" || a.Tool != "run" || a.Text != "go test ./..." || a.Since != 5000 || a.Title != "fix login" {
		t.Errorf("working %+v", a)
	}
	if b.Title != "project" || b.Tool != "" || b.Since != 4000 {
		t.Errorf("working without a turn %+v", b)
	}

	// Done and not seen: the latest first, in plain words, cut short.
	delete(sessions, "m1/native/a")
	delete(sessions, "m1/native/b")
	delete(sessions, "m1/native/c")
	g = glanceOf("h1", sessions, nil, nil)
	if g.Active() || len(g.Sessions) != 2 {
		t.Fatalf("unseen %+v", g)
	}
	f, d := g.Sessions[0], g.Sessions[1]
	if d.Text != "All done: fixed" || d.Since != 3000 || len([]rune(f.Title)) != glanceTitle {
		t.Errorf("unseen %+v %+v", f, d)
	}

	// An empty glance still lists its sessions as [], not null: the app
	// decodes them.
	b2, _ := json.Marshal(glanceOf("h1", nil, nil, nil))
	if string(b2) != `{"needs_you":0,"working":0,"unseen":0,"sessions":[]}` {
		t.Errorf("empty %s", b2)
	}
}

func TestActivityPayload(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	g := Glance{Working: 1, Sessions: []GlanceSession{{Hub: "h1", Session: "m/native/claude:a", Title: "fix login", State: "working", Text: "go test", Since: 1_799_999_000}}}
	var got struct {
		APS map[string]any `json:"aps"`
	}
	json.Unmarshal(activityPayload("start", g, 1_800_000_001, now), &got)
	a := got.APS
	if a["event"] != "start" || a["timestamp"] != 1_800_000_001.0 || a["attributes-type"] != "BonfireActivityAttributes" ||
		a["stale-date"] != float64(now.Add(activityStale).Unix()) || a["input-push-token"] != 1.0 {
		t.Errorf("start %v", a)
	}
	if al, _ := a["alert"].(map[string]any); al["title"] != "fix login" || al["body"] != "go test" || al["sound"] != nil {
		t.Errorf("alert %v", a["alert"])
	}
	cs, _ := a["content-state"].(map[string]any)
	if cs["working"] != 1.0 || len(cs["sessions"].([]any)) != 1 {
		t.Errorf("content-state %v", cs)
	}
	got.APS = nil
	json.Unmarshal(activityPayload("end", g, 5, now), &got)
	if a := got.APS; a["event"] != "end" || a["dismissal-date"] != float64(now.Unix()) || a["alert"] != nil {
		t.Errorf("end %v", a)
	}
}

// fakeActivitySender records Live Activity pushes; tokens in gone are dead.
type fakeActivitySender struct {
	fakeSender
	amu    sync.Mutex
	pushes []LiveActivityPush
	// Pushes that fail, counted.
	fails  int
	broken bool
}

func (f *fakeActivitySender) SendLiveActivity(_ context.Context, _ LiveActivityTarget, p LiveActivityPush) error {
	f.amu.Lock()
	defer f.amu.Unlock()
	if f.gone[p.Token] {
		return ErrPushTokenGone
	}
	if f.broken {
		f.fails++
		return errors.New("apns: 400 TopicDisallowed")
	}
	f.pushes = append(f.pushes, p)
	return nil
}

func (f *fakeActivitySender) failed() int {
	f.amu.Lock()
	defer f.amu.Unlock()
	return f.fails
}

func (f *fakeActivitySender) all() []LiveActivityPush {
	f.amu.Lock()
	defer f.amu.Unlock()
	return slices.Clone(f.pushes)
}

// events lists the pushes as "event:token:priority".
func (f *fakeActivitySender) events() []string {
	var out []string
	for _, p := range f.all() {
		out = append(out, p.Event+":"+p.Token+":"+strconv.Itoa(p.Priority))
	}
	return out
}

func (f *fakeActivitySender) state(i int) Glance {
	var got struct {
		APS struct {
			State Glance `json:"content-state"`
		} `json:"aps"`
	}
	json.Unmarshal(f.all()[i].Payload, &got)
	return got.APS.State
}

type activityRig struct {
	*testHub
	d     *fakeDaemon
	fs    *fakeActivitySender
	phone *Device
}

func newActivityRig(t *testing.T) *activityRig {
	t.Helper()
	for _, v := range []struct {
		p *time.Duration
		d time.Duration
	}{{&activityCoalesce, 60 * time.Millisecond}, {&activityTick, 20 * time.Millisecond}} {
		old := *v.p
		*v.p = v.d
		t.Cleanup(func() { *v.p = old })
	}
	th := newTestHub(t)
	fs := &fakeActivitySender{fakeSender: fakeSender{gone: map[string]bool{}}}
	th.SetPushSender(pb.PushPlatform_PUSH_PLATFORM_APNS, fs)
	code, _ := th.store.CreatePairCode(pb.DeviceRole_DEVICE_ROLE_OWNER, "iPhone", time.Minute)
	phone, _, err := th.store.RedeemPairCode(code, "ios")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		th.runLiveActivities(ctx)
		close(done)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	waitFor(t, "live activities", func() bool {
		th.mu.Lock()
		defer th.mu.Unlock()
		return th.Hub.activities != nil
	})
	d := th.connect(t)
	return &activityRig{testHub: th, d: d, fs: fs, phone: phone}
}

func (r *activityRig) register(t *testing.T, start, update string, running bool) {
	t.Helper()
	err := r.registerLiveActivity(r.phone, &pb.RegisterLiveActivity{AppId: "app.bonfire", StartToken: start, UpdateToken: update, Running: running})
	if err != nil {
		t.Fatal(err)
	}
}

// report has the machine run sessions claude:a, claude:b, ... with these
// titles, all in one state.
func (r *activityRig) report(t *testing.T, st pb.HostStatus, titles ...string) {
	t.Helper()
	var ss []*pb.DaemonSession
	for i, title := range titles {
		sid := "claude:" + string(rune('a'+i))
		ss = append(ss, &pb.DaemonSession{SessionId: sid, Agent: "claude", Title: title, PaneId: "p-" + sid, HostStatus: st})
	}
	r.d.send(t, sessionsReport(ss...))
	waitFor(t, "sessions", func() bool {
		for i := range titles {
			s := r.fleet.session(r.skey("claude:" + string(rune('a'+i))))
			if s == nil || s.HostStatus != st {
				return false
			}
		}
		return true
	})
}

func (r *activityRig) working(t *testing.T, titles ...string) {
	t.Helper()
	r.report(t, pb.HostStatus_HOST_STATUS_WORKING, titles...)
}

func (r *activityRig) waitPushes(t *testing.T, n int) []string {
	t.Helper()
	waitFor(t, "live activity pushes", func() bool { return len(r.fs.all()) >= n })
	return r.fs.events()
}

func TestLiveActivityStartUpdateEnd(t *testing.T) {
	r := newActivityRig(t)
	r.register(t, "start-tok", "", false)
	time.Sleep(5 * activityTick)
	if e := r.fs.events(); len(e) != 0 {
		t.Fatalf("pushed with nothing going on: %v", e)
	}

	// Something works: the hub starts the activity, once.
	r.working(t, "fix login")
	if e := r.waitPushes(t, 1); e[0] != "start:start-tok:10" {
		t.Fatalf("start %v", e)
	}
	if g := r.fs.state(0); g.Working != 1 || g.Sessions[0].Title != "fix login" {
		t.Fatalf("start state %+v", g)
	}
	r.working(t, "fix login", "write docs")
	time.Sleep(5 * activityTick)
	if e := r.fs.events(); len(e) != 1 {
		t.Fatalf("started again before the app told its token: %v", e)
	}

	// The app tells the started activity's token; changes are gathered
	// and pushed with low priority.
	r.register(t, "start-tok", "upd-tok", true)
	if e := r.waitPushes(t, 2); e[1] != "update:upd-tok:5" {
		t.Fatalf("update %v", e)
	}
	if g := r.fs.state(1); g.Working != 2 {
		t.Fatalf("update state %+v", g)
	}

	// A new card goes out at once, with high priority. (The phone gets
	// pushes, so the card waits for it.)
	if err := r.registerPush(r.phone, &pb.RegisterPush{Platform: pb.PushPlatform_PUSH_PLATFORM_APNS, Token: "tok", AppId: "app.bonfire"}); err != nil {
		t.Fatal(err)
	}
	openQuestion(r.d, t, "q1")
	if e := r.waitPushes(t, 3); e[2] != "update:upd-tok:10" {
		t.Fatalf("card %v", e)
	}
	if g := r.fs.state(2); g.NeedsYou != 1 || g.Sessions[0].Card != "question" || g.Sessions[0].Text != "Pick a color" {
		t.Fatalf("card state %+v", g)
	}

	// All quiet: updated, then ended a while later.
	if err := r.resolve(r.phone, &pb.ResolveInteraction{InteractionId: "q1", Resolution: answer("Blue")}); err != nil {
		t.Fatal(err)
	}
	r.report(t, pb.HostStatus_HOST_STATUS_IDLE, "fix login", "write docs")
	waitFor(t, "quiet update", func() bool {
		n := len(r.fs.all())
		return n > 3 && !r.fs.state(n-1).Active()
	})
	n := len(r.fs.all())
	time.Sleep(5 * activityTick)
	if len(r.fs.all()) != n {
		t.Fatalf("ended too early: %v", r.fs.events())
	}
	r.clock.add(activityIdle)
	e := r.waitPushes(t, n+1)
	if e[n] != "end:upd-tok:5" {
		t.Fatalf("end %v", e)
	}
	ts, _ := r.store.LiveActivities()
	if len(ts) != 1 || ts[0].UpdateToken != "" || ts[0].StartToken != "start-tok" {
		t.Fatalf("tokens after the end %+v", ts)
	}

	// Each push is later than the one before.
	var last int64
	for i, p := range r.fs.all() {
		var got struct {
			APS struct {
				TS int64 `json:"timestamp"`
			} `json:"aps"`
		}
		json.Unmarshal(p.Payload, &got)
		if got.APS.TS <= last {
			t.Fatalf("push %d at %d, not after %d", i, got.APS.TS, last)
		}
		last = got.APS.TS
	}
}

func TestLiveActivityLeftToTheAppInFront(t *testing.T) {
	r := newActivityRig(t)
	app := r.client(t, pb.DeviceRole_DEVICE_ROLE_OWNER)
	var dev *Device
	r.mu.Lock()
	for c := range r.clients {
		dev = c.dev
	}
	r.mu.Unlock()
	r.phone = dev
	r.register(t, "start-tok", "upd-tok", true)
	r.working(t, "fix login")
	time.Sleep(5 * activityTick)
	if e := r.fs.events(); len(e) != 0 {
		t.Fatalf("pushed to an app in front: %v", e)
	}
	// In the background, the hub tells the activity how things stand.
	app.conn.Notify(context.Background(), &pb.Envelope{Body: &pb.Envelope_ClientState{ClientState: &pb.ClientState{Foreground: false}}})
	if e := r.waitPushes(t, 1); e[0] != "update:upd-tok:5" {
		t.Fatalf("background %v", e)
	}
}

func TestLiveActivityTokensGoneAndOff(t *testing.T) {
	r := newActivityRig(t)
	r.fs.gone["upd-tok"] = true
	r.register(t, "start-tok", "upd-tok", true)
	r.working(t, "fix login")
	waitFor(t, "dead update token forgotten", func() bool {
		ts, _ := r.store.LiveActivities()
		return len(ts) == 1 && ts[0].UpdateToken == ""
	})
	// With the activity gone, the hub starts another.
	e := r.waitPushes(t, 1)
	if e[0] != "start:start-tok:10" {
		t.Fatalf("restart %v", e)
	}

	// Turned off: the hub forgets the phone.
	r.register(t, "", "", false)
	if ts, _ := r.store.LiveActivities(); len(ts) != 0 {
		t.Fatalf("tokens kept %+v", ts)
	}
	n := len(r.fs.all())
	r.working(t, "fix login", "write docs")
	time.Sleep(5 * activityTick)
	if len(r.fs.all()) != n {
		t.Fatalf("pushed after off: %v", r.fs.events())
	}
}

// welcomeCaps connects an app and returns what the hub says it can do.
func welcomeCaps(t *testing.T, th *testHub) []string {
	t.Helper()
	code, _ := th.store.CreatePairCode(pb.DeviceRole_DEVICE_ROLE_OWNER, "iPhone", time.Minute)
	dev, _, err := th.store.RedeemPairCode(code, "ios")
	if err != nil {
		t.Fatal(err)
	}
	a, b := protocol.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	gone := make(chan struct{})
	go func() {
		th.ServeClient(ctx, a, dev)
		close(gone)
	}()
	defer func() {
		cancel()
		<-gone
	}()
	f := &fakeClient{gone: make(chan struct{})}
	f.conn = protocol.NewConn(b, f, nil)
	go f.conn.Run(ctx)
	reply, err := f.call(t, &pb.Envelope{Body: &pb.Envelope_ClientHello{ClientHello: &pb.ClientHello{ProtocolVersion: protocol.Version, Platform: "ios"}}})
	if err != nil {
		t.Fatal(err)
	}
	return reply.GetWelcome().GetCapabilities()
}

func TestLiveActivityCapability(t *testing.T) {
	th := newTestHub(t)
	if caps := welcomeCaps(t, th); slices.Contains(caps, protocol.CapLiveActivity) {
		t.Fatalf("no APNs, yet %v", caps)
	}
	c := th.client(t, pb.DeviceRole_DEVICE_ROLE_OWNER)
	if _, err := c.call(t, &pb.Envelope{Body: &pb.Envelope_RegisterLiveActivity{RegisterLiveActivity: &pb.RegisterLiveActivity{AppId: "app.bonfire", StartToken: "x"}}}); err == nil {
		t.Fatal("a hub without APNs took a registration")
	}
	// An APNs sender that only sends notifications is not enough.
	th.SetPushSender(pb.PushPlatform_PUSH_PLATFORM_APNS, &fakeSender{})
	if caps := welcomeCaps(t, th); slices.Contains(caps, protocol.CapLiveActivity) {
		t.Fatalf("no Live Activity sender, yet %v", caps)
	}
	th.SetPushSender(pb.PushPlatform_PUSH_PLATFORM_APNS, &fakeActivitySender{})
	if caps := welcomeCaps(t, th); !slices.Contains(caps, protocol.CapLiveActivity) || !slices.Contains(caps, protocol.CapTerminal) {
		t.Fatalf("caps %v", caps)
	}
	if _, err := c.call(t, &pb.Envelope{Body: &pb.Envelope_RegisterLiveActivity{RegisterLiveActivity: &pb.RegisterLiveActivity{StartToken: "x"}}}); err == nil {
		t.Fatal("took tokens without the app's id")
	}
	if _, err := c.call(t, &pb.Envelope{Body: &pb.Envelope_RegisterLiveActivity{RegisterLiveActivity: &pb.RegisterLiveActivity{AppId: "app.bonfire", StartToken: "x"}}}); err != nil {
		t.Fatal(err)
	}
	if ts, _ := th.store.LiveActivities(); len(ts) != 1 || ts[0].AppID != "app.bonfire" || ts[0].StartToken != "x" {
		t.Fatalf("stored %+v", ts)
	}
}

func TestLiveActivityStartRetriedLater(t *testing.T) {
	r := newActivityRig(t)
	r.fs.amu.Lock()
	r.fs.broken = true
	r.fs.amu.Unlock()
	r.register(t, "start-tok", "", false)
	r.working(t, "fix login")
	waitFor(t, "a failed start", func() bool { return r.fs.failed() == 1 })
	time.Sleep(5 * activityTick)
	if n := r.fs.failed(); n != 1 {
		t.Fatalf("tried %d times at once", n)
	}
	r.fs.amu.Lock()
	r.fs.broken = false
	r.fs.amu.Unlock()
	r.clock.add(activityRetry)
	if e := r.waitPushes(t, 1); e[0] != "start:start-tok:10" {
		t.Fatalf("retry %v", e)
	}
}
