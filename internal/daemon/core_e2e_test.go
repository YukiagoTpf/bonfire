package daemon

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/YukiagoTpf/bonfire/internal/certpin"
	"github.com/YukiagoTpf/bonfire/internal/client"
	"github.com/YukiagoTpf/bonfire/internal/hub"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/acp"
)

const (
	scenarioTimeout  = 10 * time.Second
	scenarioEnv      = "runtime"
	scenarioLauncher = "agy"
)

type coreScenario struct {
	t      *testing.T
	root   string
	store  *hub.Store
	server *httptest.Server
	pin    string
	log    *slog.Logger
}

func newCoreScenario(t *testing.T) *coreScenario {
	t.Helper()
	root := t.TempDir()
	for _, key := range []string{"HOME", "USERPROFILE", "BONFIRE_HOME", "XDG_CONFIG_HOME", "XDG_DATA_HOME"} {
		t.Setenv(key, root)
	}
	log := slog.New(slog.NewTextHandler(t.Output(), nil))
	store, err := hub.OpenServerStore(filepath.Join(root, "hub.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	h, err := hub.New(store, log)
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := &httptest.Server{Listener: listener, Config: &http.Server{Handler: h.Handler()}}
	server.StartTLS()
	t.Cleanup(func() {
		server.Close()
		h.Drain(scenarioTimeout)
	})
	done := make(chan struct{})
	go func() {
		defer close(done)
		h.Run(t.Context())
	}()
	t.Cleanup(func() {
		select {
		case <-done:
		case <-time.After(scenarioTimeout):
			t.Error("Firelink did not stop")
		}
	})
	return &coreScenario{t: t, root: root, store: store, server: server, pin: certpin.Of(server.Certificate().Raw), log: log}
}

func (s *coreScenario) pair(role pb.DeviceRole, name string) (*hub.Device, string) {
	s.t.Helper()
	code, err := s.store.CreatePairCode(role, name, time.Minute)
	if err != nil {
		s.t.Fatal(err)
	}
	device, token, err := s.store.RedeemPairCode(code, "scenario")
	if err != nil {
		s.t.Fatal(err)
	}
	return device, token
}

type scenarioMachine struct {
	id     string
	cwd    string
	holder *scenarioHolder
}

func (s *coreScenario) machine(name string) scenarioMachine {
	return s.machineWithTeam(name, TeamConfig{})
}

func (s *coreScenario) machineWithTeam(name string, team TeamConfig) scenarioMachine {
	s.t.Helper()
	home := filepath.Join(s.root, name)
	cwd := filepath.Join(s.root, "workspace")
	if err := os.MkdirAll(home, 0o700); err != nil {
		s.t.Fatal(err)
	}
	if err := os.MkdirAll(cwd, 0o700); err != nil {
		s.t.Fatal(err)
	}
	// Build only the headless daemon environment. There is no herdr socket,
	// local IPC, updater, avatar lookup, emoji picker, or brief generator.
	cfg := &Config{Team: team, Runtime: RuntimeConfig{
		Enabled:   new(true),
		Launchers: []RuntimeLauncher{{Name: scenarioLauncher, Agent: string(runtime.KindAgy)}},
	}}
	holder := &scenarioHolder{name: name, log: s.log}
	env, err := BuildRuntimeEnv(home, cfg, cfg.Runtime.EffectiveEnvID(), "", NewFiles(home),
		[]runtime.Adapter{scenarioAdapter{acp.NewAgyAdapter()}}, holder, s.log)
	if err != nil {
		s.t.Fatal(err)
	}
	s.t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), scenarioTimeout)
		defer cancel()
		env.Shutdown(ctx)
		if err := ctx.Err(); err != nil {
			s.t.Errorf("%s runtime shutdown: %v", name, err)
		}
	})
	if err := env.Start(s.t.Context()); err != nil {
		s.t.Fatal(err)
	}
	dev, token := s.pair(pb.DeviceRole_DEVICE_ROLE_MACHINE, name)
	link := NewHubLinkWithEnvs(&Credentials{
		HubURL: s.server.URL, Pin: s.pin, MachineID: dev.ID, Token: token,
	}, s.log, env)
	done := make(chan error, 1)
	go func() { done <- link.Run(s.t.Context()) }()
	s.t.Cleanup(func() {
		select {
		case err := <-done:
			if err != nil && !errors.Is(err, context.Canceled) {
				s.t.Errorf("%s daemon: %v", name, err)
			}
		case <-time.After(scenarioTimeout):
			s.t.Errorf("%s daemon did not stop", name)
		}
	})
	return scenarioMachine{id: dev.ID, cwd: cwd, holder: holder}
}

func (m scenarioMachine) onlyAgent(t *testing.T) *scenarioAgent {
	t.Helper()
	peers := m.holder.agents()
	if len(peers) != 1 {
		t.Fatalf("%s started %d agents, want 1", m.holder.name, len(peers))
	}
	return peers[0]
}

type scenarioApp struct {
	*coreScenario
	device *hub.Device
	token  string
	wire   *wireClient
	fleet  *client.Fleet
	full   bool

	ref      *pb.SessionRef
	history  string
	snapshot *pb.SessionSnapshot
	turns    map[string]*pb.Turn
	items    map[uint64]*pb.Item
	last     *pb.Envelope
}

func (s *coreScenario) app(name string) *scenarioApp {
	s.t.Helper()
	device, token := s.pair(pb.DeviceRole_DEVICE_ROLE_OWNER, name)
	a := &scenarioApp{coreScenario: s, device: device, token: token}
	s.t.Cleanup(func() {
		if a.wire != nil {
			a.wire.Close()
		}
	})
	a.connect()
	return a
}

func (a *scenarioApp) connect() {
	a.t.Helper()
	a.wire = dialWire(a.t.Context(), a.t, a.server.URL, a.pin, a.device.ID, a.token, protocol.CapRuntime, protocol.CapUserLeaders, "user_workers")
	a.fleet, a.full = client.NewFleet(), false
	a.subscribe("fleet", 0, "")
	a.wait("full fleet snapshot", func() bool { return a.full })
	if a.ref != nil {
		a.subscribeSession()
	}
}

func (a *scenarioApp) disconnect() {
	a.t.Helper()
	if err := a.wire.ws.CloseNow(); err != nil {
		a.t.Fatalf("drop client connection: %v", err)
	}
	select {
	case <-a.wire.conn.Done():
	case <-time.After(scenarioTimeout):
		a.t.Fatalf("dropped client still connected; %s", a.state())
	}
	a.wire = nil
}

func (a *scenarioApp) subscribe(topic string, since uint64, history string) {
	a.t.Helper()
	a.call(&pb.Envelope{Body: &pb.Envelope_Subscribe{Subscribe: &pb.Subscribe{
		Topic: topic, Since: since, History: history, LazyImages: true,
	}}})
}

func (a *scenarioApp) subscribeSession() {
	a.t.Helper()
	a.snapshot = nil
	a.subscribe("session/"+client.Key(a.ref), a.cursor(), a.history)
	a.wait("transcript snapshot", func() bool { return a.snapshot != nil })
}

func (a *scenarioApp) request(req *pb.Envelope) (*pb.Envelope, error) {
	ctx, cancel := context.WithTimeout(a.t.Context(), scenarioTimeout)
	defer cancel()
	return a.wire.Call(ctx, req)
}

func (a *scenarioApp) call(req *pb.Envelope) *pb.Envelope {
	a.t.Helper()
	reply, err := a.request(req)
	if err != nil {
		a.t.Fatalf("%T: %v; %s", req.Body, err, a.state())
	}
	return reply
}

func (a *scenarioApp) wait(want string, ready func() bool) {
	a.t.Helper()
	timer := time.NewTimer(scenarioTimeout)
	defer timer.Stop()
	for !ready() {
		select {
		case ev := <-a.wire.events:
			a.last = ev
			a.apply(ev)
		case <-a.wire.conn.Done():
			a.t.Fatalf("connection closed waiting for %s; %s", want, a.state())
		case <-timer.C:
			a.t.Fatalf("waiting for %s; %s", want, a.state())
		}
	}
}

func (a *scenarioApp) apply(ev *pb.Envelope) {
	if update := ev.GetFleetUpdate(); update != nil {
		if update.GetFull() {
			a.full = true
			open := map[string]bool{}
			for _, card := range update.GetInteractions() {
				if card.GetState() == pb.InteractionState_INTERACTION_STATE_PENDING {
					if open[card.GetId()] {
						a.t.Fatalf("fleet snapshot repeated pending card %s", card.GetId())
					}
					open[card.GetId()] = true
				}
			}
		}
		a.fleet.Apply(update)
	}
	switch body := ev.GetBody().(type) {
	case *pb.Envelope_SessionSnapshot:
		snap := body.SessionSnapshot
		if a.matches(snap.GetSession()) {
			a.snapshot = snap
			if snap.GetRewritten() {
				clear(a.turns)
				clear(a.items)
			}
			a.history = snap.GetHistory()
			a.applyTurns(snap.GetTurns())
		}
	case *pb.Envelope_TurnUpdate:
		if a.matches(body.TurnUpdate.GetSession()) {
			a.applyTurns(body.TurnUpdate.GetTurns())
		}
	case *pb.Envelope_SessionItems:
		if a.matches(body.SessionItems.GetSession()) {
			for _, item := range body.SessionItems.GetItems() {
				a.items[item.GetSeq()] = item
			}
		}
	}
}

func (a *scenarioApp) applyTurns(turns []*pb.Turn) {
	for _, turn := range turns {
		a.turns[turn.GetTurnId()] = turn
	}
}

func (a *scenarioApp) cursor() uint64 {
	var seq uint64
	for a.items[seq+1] != nil {
		seq++
	}
	return seq
}

func (a *scenarioApp) matches(ref *pb.SessionRef) bool {
	return a.ref != nil && client.Key(a.ref) == client.Key(ref)
}

func (a *scenarioApp) summary() *pb.SessionSummary { return a.fleet.Sessions[client.Key(a.ref)] }

func (a *scenarioApp) pending() []*pb.Interaction {
	var cards []*pb.Interaction
	for _, card := range a.fleet.Interactions {
		if a.matches(card.GetSession()) && card.GetState() == pb.InteractionState_INTERACTION_STATE_PENDING {
			cards = append(cards, card)
		}
	}
	return cards
}

func (a *scenarioApp) state() string {
	envs := make(map[string]pb.EnvStatus, len(a.fleet.Envs))
	for key, env := range a.fleet.Envs {
		envs[key] = env.GetStatus()
	}
	var latest *pb.Turn
	for _, turn := range a.turns {
		if turn.GetSeqFrom() > latest.GetSeqFrom() {
			latest = turn
		}
	}
	return fmt.Sprintf("fleet rev=%d envs=%v session=%v cards=%v turns=%d latest=%v cursor=%d history=%q last=%T",
		a.fleet.Rev, envs, a.summary(), a.pending(), len(a.turns), latest, a.cursor(), a.history, a.last.GetBody())
}

func (a *scenarioApp) ready(m scenarioMachine) {
	a.t.Helper()
	a.wait("online runtime on "+m.holder.name, func() bool {
		return a.fleet.Machines[m.id].GetOnline() &&
			a.fleet.Envs[m.id+"/"+scenarioEnv].GetStatus() == pb.EnvStatus_ENV_STATUS_ONLINE
	})
}

func (a *scenarioApp) start(m scenarioMachine, prompt string) {
	a.t.Helper()
	rep := a.call(&pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{
		MachineId: m.id, EnvId: scenarioEnv, Launcher: scenarioLauncher, Cwd: m.cwd, Prompt: prompt,
	}}})
	ref := rep.GetSessionSummary().GetRef()
	if ref.GetMachineId() != m.id || ref.GetEnvId() != scenarioEnv || ref.GetSessionId() == "" {
		a.t.Fatalf("start on %s returned %v", m.holder.name, ref)
	}
	a.follow(ref)
}

func (a *scenarioApp) follow(ref *pb.SessionRef) {
	a.t.Helper()
	a.ref = ref
	a.history = ""
	a.items = map[uint64]*pb.Item{}
	a.turns = map[string]*pb.Turn{}
	a.wait("session on fleet", func() bool { return a.summary() != nil })
	a.subscribeSession()
}

func (a *scenarioApp) send(id, text, delivery string) {
	a.t.Helper()
	reply := a.call(&pb.Envelope{Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{
		Session: a.ref, Text: text, ClientMsgId: id, Delivery: delivery,
	}}})
	if reply.GetSendResult().GetDelivery() != pb.Delivery_DELIVERY_YES {
		a.t.Fatalf("send %q: %v", text, reply)
	}
}

func (a *scenarioApp) hasTurn(prompt, answer string, state pb.TurnState) bool {
	for _, turn := range a.turns {
		if turn.GetPrompt() == prompt && turn.GetAnswer() == answer && turn.GetState() == state {
			return true
		}
	}
	return false
}

func (a *scenarioApp) completed(prompt string) bool {
	return a.hasTurn(prompt, "Echo: "+prompt, pb.TurnState_TURN_STATE_DONE)
}

func TestCoreE2EMachineRouting(t *testing.T) {
	s := newCoreScenario(t)
	// The first machine represents the default choice in the client.
	defaultMachine := s.machine("default-machine")
	targetMachine := s.machine("chosen-machine")
	app := s.app("app")
	app.ready(defaultMachine)
	app.ready(targetMachine)

	app.start(targetMachine, "start on chosen machine")
	app.wait("first reply from selected machine", func() bool {
		return app.completed("start on chosen machine")
	})
	app.send("f93ae7fa-3a33-4b69-87d3-215cc55fc421", "follow-up on chosen machine", "")
	app.wait("follow-up reply from selected machine", func() bool {
		return app.completed("follow-up on chosen machine")
	})

	if got := targetMachine.onlyAgent(t).prompts(); !slices.Equal(got, []string{scenarioSharePrefix + "start on chosen machine", "follow-up on chosen machine"}) {
		t.Fatalf("chosen machine prompts = %q", got)
	}
	if got := len(defaultMachine.holder.agents()); got != 0 {
		t.Fatalf("default machine started %d agents", got)
	}
	if len(app.fleet.Sessions) != 1 {
		t.Fatalf("client saw sessions other than the selected session: %v", app.fleet.Sessions)
	}
}

type scenarioMessage struct{ id, text string }

func scenarioUserItems(items []*pb.Item) []scenarioMessage {
	var messages []scenarioMessage
	for _, item := range items {
		if item.GetKind() == pb.ItemKind_ITEM_KIND_TEXT && item.GetRole() == pb.Role_ROLE_USER {
			messages = append(messages, scenarioMessage{item.GetClientMsgId(), item.GetText()})
		}
	}
	return messages
}

func (a *scenarioApp) transcript() []*pb.Item {
	items := make([]*pb.Item, 0, len(a.items))
	for _, item := range a.items {
		items = append(items, item)
	}
	slices.SortFunc(items, func(left, right *pb.Item) int {
		return cmp.Compare(left.GetSeq(), right.GetSeq())
	})
	return items
}

func (a *scenarioApp) queueMarked(message scenarioMessage) bool {
	for _, item := range a.items {
		if item.GetNoticeKind() == "queue_add" && item.GetClientMsgId() == message.id && item.GetText() == message.text {
			return true
		}
	}
	return false
}

func TestCoreE2EQueueReconnectInterrupt(t *testing.T) {
	const first = "hold first turn"
	s := newCoreScenario(t)
	machine := s.machine("machine")
	app := s.app("app")
	app.ready(machine)
	app.start(machine, first)
	app.wait("first turn is working and transcript history is known", func() bool {
		return app.history != "" && app.hasTurn(first, "", pb.TurnState_TURN_STATE_RUNNING) &&
			len(scenarioUserItems(app.transcript())) != 0
	})
	original := scenarioUserItems(app.transcript())[0]
	if original.text != first {
		t.Fatalf("first transcript prompt = %+v, want %q", original, first)
	}
	peer := machine.onlyAgent(t)

	second := scenarioMessage{"3e16f394-5ad5-4e53-8d88-71210ee7fb1e", "first queued prompt"}
	third := scenarioMessage{"7690155b-00d5-4cbd-9d1e-df873393d55f", "second queued prompt"}
	queued := []string{second.text, third.text}
	app.send(second.id, second.text, "after_turn")
	app.send(third.id, third.text, "after_turn")
	app.wait("both prompts queued in order with their client IDs", func() bool {
		return slices.Equal(app.summary().GetQueued(), queued) && app.queueMarked(second) && app.queueMarked(third)
	})
	if got := peer.prompts(); !slices.Equal(got, []string{scenarioSharePrefix + first}) {
		t.Fatalf("agent received queued prompts before release: %q", got)
	}
	if app.cursor() == 0 {
		t.Fatal("client has no transcript cursor to resume")
	}
	history := app.history
	app.disconnect()
	app.connect()
	if got := app.summary().GetQueued(); !slices.Equal(got, queued) {
		t.Fatalf("restored queue = %q, want %q; %s", got, queued, app.state())
	}
	// A client retry after reconnect must keep the original message ID.
	app.send(second.id, second.text, "after_turn")
	peer.release()
	want := []scenarioMessage{original, second, third}
	app.wait("both queued prompts delivered and answered", func() bool {
		delivered := scenarioUserItems(app.transcript())
		if len(delivered) > len(want) || !slices.Equal(delivered, want[:len(delivered)]) {
			t.Fatalf("delivered transcript prompts = %+v, want %+v in order", delivered, want)
		}
		return app.completed(first) && app.completed(second.text) && app.completed(third.text) &&
			len(delivered) == len(want) && len(app.summary().GetQueued()) == 0
	})
	if history == "" || app.history != history || app.snapshot.GetRewritten() {
		t.Fatalf("history changed across reconnect: %q -> %q", history, app.history)
	}
	if got := peer.prompts(); !slices.Equal(got, []string{scenarioSharePrefix + first, second.text, third.text}) {
		t.Fatalf("agent prompts after queue drain = %q", got)
	}

	stop := scenarioMessage{"1c61881d-b42f-4ad1-8355-3f830a9963da", "hold for interrupt"}
	app.send(stop.id, stop.text, "")
	app.wait("new prompt is running before interrupt", func() bool {
		return app.hasTurn(stop.text, "", pb.TurnState_TURN_STATE_RUNNING)
	})
	app.call(&pb.Envelope{Body: &pb.Envelope_Interrupt{Interrupt: &pb.Interrupt{Session: app.ref}}})
	app.wait("interrupted turn and stopped host", func() bool {
		return app.hasTurn(stop.text, "", pb.TurnState_TURN_STATE_INTERRUPTED) &&
			app.summary().GetHostStatus() == pb.HostStatus_HOST_STATUS_DONE
	})
	if got := peer.interruptCount(); got != 1 {
		t.Fatalf("agent got %d cancel notifications, want 1", got)
	}
	app.call(&pb.Envelope{Body: &pb.Envelope_MarkSeen{MarkSeen: &pb.MarkSeen{Session: app.ref}}})
	app.wait("session idle after marking the stopped turn seen", func() bool {
		return app.summary().GetState() == pb.SessionState_SESSION_STATE_IDLE
	})
	// Protocol §8.2/8.4 only restores the prompt as a draft for terminal Claude.
	if draft := app.summary().GetDraft().GetText(); draft != "" {
		t.Fatalf("headless Agy interrupt restored an unexpected draft: %q", draft)
	}

	page := app.call(&pb.Envelope{Body: &pb.Envelope_ItemsRequest{ItemsRequest: &pb.ItemsRequest{
		Session: app.ref, Limit: 100,
	}}}).GetItemsPage()
	if got := scenarioUserItems(page.GetItems()); page.GetHistory() != history || page.GetMoreAfter() ||
		!slices.Equal(got, append(want, stop)) {
		t.Fatalf("stored transcript after interrupt = %+v, page: %v", got, page)
	}
	if count := len(app.turns); count != 4 || !app.completed(first) || !app.completed(second.text) || !app.completed(third.text) {
		t.Fatalf("previous replies changed after interrupt; %s", app.state())
	}
	if got := peer.prompts(); !slices.Equal(got, []string{scenarioSharePrefix + first, second.text, third.text, stop.text}) {
		t.Fatalf("agent prompts after interrupt = %q", got)
	}
}

func (a *scenarioApp) openCard() *pb.Interaction {
	a.t.Helper()
	a.wait("one pending runtime card and one pending card in summary", func() bool {
		return len(a.pending()) == 1 && a.summary().GetPendingInteractions() == 1
	})
	card := a.pending()[0]
	if card.GetVia() != pb.InteractionVia_INTERACTION_VIA_RUNTIME {
		a.t.Fatalf("expected runtime card: %v", card)
	}
	return card
}

func (a *scenarioApp) cardClosed(cardID, deviceID, prompt string) {
	a.t.Helper()
	a.wait("resolved card gone and turn continued", func() bool {
		card := a.fleet.Interactions[cardID]
		return len(a.pending()) == 0 && a.summary().GetPendingInteractions() == 0 &&
			card.GetState() == pb.InteractionState_INTERACTION_STATE_RESOLVED &&
			card.GetResolvedBy().GetDeviceId() == deviceID && a.completed(prompt)
	})
}

func scenarioCardAnswer(t *testing.T, card *pb.Interaction, kind string, index int, want string) *pb.Resolution {
	t.Helper()
	if kind == "question" {
		questions := card.GetQuestion().GetQuestions()
		if len(questions) != 1 || len(questions[0].GetOptions()) != 2 ||
			questions[0].GetOptions()[index].GetValue() != want {
			t.Fatalf("unexpected question options: %v", card)
		}
		q := questions[0]
		return &pb.Resolution{Decision: &pb.Resolution_Answers{Answers: &pb.Answers{Answers: []*pb.Answer{
			{QuestionId: q.GetId(), Selected: []string{q.GetOptions()[index].GetValue()}},
		}}}}
	}
	options := card.GetPermission().GetOptions()
	if len(options) != 2 || options[index].GetId() != want {
		t.Fatalf("unexpected permission options: %v", card)
	}
	return &pb.Resolution{Decision: &pb.Resolution_Permission{Permission: &pb.PermissionDecision{
		OptionId: options[index].GetId(), Allow: index == 0, Scope: pb.PermissionScope_PERMISSION_SCOPE_ONCE,
	}}}
}

func scenarioResolve(card *pb.Interaction, answer *pb.Resolution, requestID string) *pb.Envelope {
	return &pb.Envelope{Body: &pb.Envelope_ResolveInteraction{ResolveInteraction: &pb.ResolveInteraction{
		InteractionId: card.GetId(), Resolution: answer, RequestId: requestID,
	}}}
}

func assertScenarioAgentAnswer(t *testing.T, peer *scenarioAgent, prompt, kind, want string) {
	t.Helper()
	answers := peer.cardAnswers(prompt)
	if len(answers) != 1 {
		t.Fatalf("agent received %d answers to %q, want 1", len(answers), prompt)
	}
	var result struct {
		Action  string
		Content map[string]string
		Outcome struct {
			Outcome  string
			OptionID string
		}
	}
	if err := json.Unmarshal(answers[0], &result); err != nil {
		t.Fatalf("invalid ACP result %s: %v", answers[0], err)
	}
	if kind == "question" {
		if result.Action != "accept" || len(result.Content) != 1 || result.Content["q1"] != want {
			t.Fatalf("agent received %s, want exactly color %q", answers[0], want)
		}
	} else if result.Outcome.Outcome != "selected" || result.Outcome.OptionID != want {
		t.Fatalf("agent received %s, want selected permission %q", answers[0], want)
	}
}

func TestCoreE2ECards(t *testing.T) {
	for _, tc := range []struct{ kind, first, second string }{
		{"question", "blue", "green"},
		{"permission", "allow", "deny"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			s := newCoreScenario(t)
			machine := s.machine("machine")
			app := s.app("app")
			app.ready(machine)

			first := tc.kind + " card on app"
			app.start(machine, first)
			peer := machine.onlyAgent(t)
			card := app.openCard()
			app.disconnect()
			app.connect()
			pending := app.pending()
			if len(pending) != 1 || pending[0].GetId() != card.GetId() ||
				app.summary().GetPendingInteractions() != 1 {
				t.Fatalf("open card did not reload exactly once with the same ID; %s", app.state())
			}
			answer := scenarioCardAnswer(t, pending[0], tc.kind, 0, tc.first)
			app.call(scenarioResolve(card, answer, "first-answer"))
			app.cardClosed(card.GetId(), app.device.ID, first)
			assertScenarioAgentAnswer(t, peer, first, tc.kind, tc.first)

			second := tc.kind + " card elsewhere"
			app.send("e86cddf9-b626-4ff3-be4f-4c6c8305388c", second, "")
			staleCard := app.openCard()
			if staleCard.GetId() == card.GetId() {
				t.Fatal("the next card reused the resolved card ID")
			}
			staleAnswer := scenarioCardAnswer(t, staleCard, tc.kind, 0, tc.first)
			app.disconnect()

			other := s.app("other-device")
			other.follow(app.ref)
			externalCard := other.openCard()
			if externalCard.GetId() != staleCard.GetId() {
				t.Fatalf("devices got different card IDs: %q and %q", staleCard.GetId(), externalCard.GetId())
			}
			winner := scenarioCardAnswer(t, externalCard, tc.kind, 1, tc.second)
			other.call(scenarioResolve(externalCard, winner, "other-device-answer"))
			other.cardClosed(externalCard.GetId(), other.device.ID, second)

			app.connect()
			if len(app.pending()) != 0 || app.summary().GetPendingInteractions() != 0 {
				t.Fatalf("resolved card reappeared after reconnect; %s", app.state())
			}
			_, err := app.request(scenarioResolve(staleCard, staleAnswer, "stale-answer"))
			var wireErr *protocol.Error
			if !errors.As(err, &wireErr) || wireErr.Msg.GetCode() != protocol.CodeAlreadyResolved {
				t.Fatalf("stale answer = %v, want already_resolved", err)
			}
			resolved := wireErr.Msg.GetAlreadyResolved()
			if resolved.GetResolvedBy().GetDeviceId() != other.device.ID || !proto.Equal(resolved.GetResolution(), winner) {
				t.Fatalf("stale answer lost the winning device or resolution: %v", resolved)
			}
			app.cardClosed(staleCard.GetId(), other.device.ID, second)
			assertScenarioAgentAnswer(t, peer, second, tc.kind, tc.second)
		})
	}
}
