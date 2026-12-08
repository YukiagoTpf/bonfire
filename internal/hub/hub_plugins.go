package hub

import (
	"context"
	"crypto/rand"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/YukiagoTpf/bonfire/internal/hubplugin"
	"github.com/YukiagoTpf/bonfire/internal/pluginmanage"
	"github.com/YukiagoTpf/bonfire/internal/pluginstore"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

const hubPluginTarget = "@hub"
const pluginTurnWait = 10 * time.Second
const maxPendingPluginTools = 128
const maxPendingPluginTurns = 256

type hubPluginState struct {
	host    *hubplugin.Host
	manager *pluginmanage.Manager
	// Protected by the fleet mutex.
	pending      map[string]*toolApproval
	cards        map[string]*pb.SessionRef
	turns        map[pluginTurnKey]pluginTurn
	approvalWait time.Duration
}

type toolApproval struct {
	request *pb.HubPluginToolApproval
	result  chan bool
}

type pluginTurnKey struct {
	session string
	seq     uint64
}

type pluginTurn struct {
	event    *pb.HubPluginTurnEnded
	deadline time.Time
	observed time.Time
}

// StartHubPlugins configures the host before any connection is accepted. The
// returned stop function ends both workers at service shutdown.
func (h *Hub) StartHubPlugins(parent context.Context, store *pluginstore.Store) func() {
	h.hubPlugins = hubPluginState{
		host: hubplugin.New(store, h.pluginNotification), manager: pluginmanage.New(store, nil),
		pending: make(map[string]*toolApproval), cards: make(map[string]*pb.SessionRef),
		turns: make(map[pluginTurnKey]pluginTurn), approvalWait: protocol.HubPluginApprovalWait,
	}
	for id, ix := range h.ixs {
		if ix.ix.GetState() == pb.InteractionState_INTERACTION_STATE_PENDING {
			h.hubPlugins.cards[id] = proto.CloneOf(ix.ix.GetSession())
		}
	}
	ctx, cancel := context.WithCancel(parent)
	hostDone, catalogDone := make(chan struct{}), make(chan struct{})
	go func() { defer close(hostDone); h.hubPlugins.host.Run(ctx) }()
	go func() { defer close(catalogDone); h.publishHubPluginCatalog(ctx, store) }()
	return func() { cancel(); <-catalogDone; <-hostDone }
}

func (h *Hub) publishHubPluginCatalog(ctx context.Context, store *pluginstore.Store) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	var stamp string
	var runtimeRev uint64
	first := true
	for ctx.Err() == nil {
		h.mu.Lock()
		h.flushPluginTurnsLocked()
		h.mu.Unlock()
		current := store.Revision()
		nextRuntime := h.hubPlugins.host.Revision()
		if first || stamp != current || runtimeRev != nextRuntime {
			state := h.hubPluginCatalog(ctx)
			if current == store.Revision() && ctx.Err() == nil {
				h.mu.Lock()
				h.publishPluginsLocked(state)
				h.mu.Unlock()
				first, stamp, runtimeRev = false, current, nextRuntime
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (h *Hub) hubPluginCatalog(ctx context.Context) *pb.PluginState {
	p := &h.hubPlugins
	state := p.manager.Snapshot(ctx)
	state.Hub, state.Online, state.Supported = true, true, true
	for _, plugin := range state.GetInstalled() {
		plugin.RuntimeStatus, plugin.DroppedEvents = p.host.Status(plugin.GetManifest().GetPluginId())
	}
	return state
}

func (c *clientConn) hubPluginAccess() error {
	if err := c.pluginAccess(); err != nil {
		return err
	}
	if !c.hubPlugins.Load() || c.hub.hubPlugins.host == nil {
		return protocol.Errorf(protocol.CodeUnsupported, "hub plugin support is unavailable")
	}
	return nil
}

func (c *clientConn) manageHubPlugin(ctx context.Context, req *pb.PluginRequest) (*pb.Envelope, error) {
	if err := c.hubPluginAccess(); err != nil {
		return nil, err
	}
	h := c.hub
	if req.GetState() != nil {
		h.mu.Lock()
		state := h.pluginStates[hubPluginTarget]
		h.mu.Unlock()
		if state == nil {
			state = h.hubPluginCatalog(ctx)
		}
		return pluginStateEnvelope(state), nil
	}
	if req.GetSetSecret() != nil && !c.secure {
		return nil, protocol.Errorf(protocol.CodeForbidden, "plugin secrets require a TLS connection")
	}
	return h.hubPlugins.manager.Handle(ctx, c.dev.ID, req)
}

func (h *Hub) pluginFleetLocked(update *pb.FleetUpdate) {
	p := &h.hubPlugins
	if p.host == nil {
		return
	}
	if p.host.HasEventSubscribers() {
		p.host.EmitFleet(stripLedgerFromFleet(update), update)
	}
	for _, ix := range update.GetInteractions() {
		ref := p.cards[ix.GetId()]
		if ix.GetState() == pb.InteractionState_INTERACTION_STATE_PENDING {
			if ref == nil {
				p.cards[ix.Id] = ix.GetSession()
				p.host.Emit(&pb.HubPluginEvent{Event: &pb.HubPluginEvent_InteractionOpened{InteractionOpened: &pb.InteractionOpened{
					EnvId: ix.GetSession().GetEnvId(), Interaction: ix,
				}}})
			}
		} else if ref != nil {
			reason := pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_HOOK_EXITED
			switch ix.GetState() {
			case pb.InteractionState_INTERACTION_STATE_EXPIRED:
				reason = pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_EXPIRED
			case pb.InteractionState_INTERACTION_STATE_RESOLVED:
				reason = pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_RESOLVED
			case pb.InteractionState_INTERACTION_STATE_HANDED_BACK:
				reason = pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_HANDED_BACK
			}
			h.closePluginInteractionLocked(ix.Id, ref, reason)
		}
	}
	for _, d := range update.GetDeleted() {
		if d.GetKind() == kindInteraction {
			if ref := p.cards[d.Key]; ref != nil {
				h.closePluginInteractionLocked(d.Key, ref, pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_SESSION_GONE)
			}
		}
	}
}

func (h *Hub) closePluginInteractionLocked(id string, ref *pb.SessionRef, reason pb.InteractionCloseReason) {
	delete(h.hubPlugins.cards, id)
	h.hubPlugins.host.Emit(&pb.HubPluginEvent{Event: &pb.HubPluginEvent_InteractionClosed{InteractionClosed: &pb.InteractionClosed{
		EnvId: ref.GetEnvId(), MachineId: ref.GetMachineId(), InteractionId: id, Reason: reason,
	}}})
}

func (h *Hub) queuePluginTurnLocked(ref *pb.SessionRef, t *pb.Turn) {
	p := &h.hubPlugins
	if p.host == nil || t.GetEndedAtMs() == 0 || h.now().Sub(time.UnixMilli(t.GetEndedAtMs())) > 2*time.Minute ||
		!p.host.HasEventSubscribers() {
		return
	}
	msg := &pb.HubPluginTurnEnded{Session: ref, TurnId: t.GetTurnId(), EndedAtMs: t.GetEndedAtMs(), Digest: t.GetDigest()}
	observed := time.Now()
	if msg.Digest != "" || len(p.turns) >= maxPendingPluginTurns {
		h.emitPluginTurn(msg, observed)
		return
	}
	p.turns[pluginTurnKey{sessionKey(ref), t.GetSeqFrom()}] = pluginTurn{msg, h.now().Add(pluginTurnWait), observed}
}

func (h *Hub) pluginTurnDigestLocked(session string, t *pb.Turn) {
	key := pluginTurnKey{session, t.GetSeqFrom()}
	if turn, ok := h.hubPlugins.turns[key]; ok {
		delete(h.hubPlugins.turns, key)
		turn.event.Digest = t.GetDigest()
		h.emitPluginTurn(turn.event, turn.observed)
	}
}

func (h *Hub) flushPluginTurnsLocked() {
	for key, turn := range h.hubPlugins.turns {
		if !h.now().Before(turn.deadline) {
			delete(h.hubPlugins.turns, key)
			h.emitPluginTurn(turn.event, turn.observed)
		}
	}
}

func (h *Hub) emitPluginTurn(turn *pb.HubPluginTurnEnded, observed time.Time) {
	h.hubPlugins.host.EmitObserved(&pb.HubPluginEvent{Event: &pb.HubPluginEvent_TurnEnded{TurnEnded: turn}}, observed)
}

func (h *Hub) pluginNotification(ctx context.Context, q *pb.HubPluginNotify) error {
	attention := q.GetLevel() == pb.HubPluginNotificationLevel_HUB_PLUGIN_NOTIFICATION_LEVEL_ATTENTION
	if strings.TrimSpace(q.GetTitle()) == "" || len(q.GetTitle()) > 512 ||
		strings.TrimSpace(q.GetBody()) == "" || len(q.GetBody()) > 2048 ||
		(!attention && q.GetLevel() != pb.HubPluginNotificationLevel_HUB_PLUGIN_NOTIFICATION_LEVEL_INFO) {
		return protocol.Errorf(protocol.CodeInvalid, "invalid plugin notification")
	}
	if ctx.Err() != nil {
		return protocol.Errorf(protocol.CodeEnvOffline, "plugin stopped")
	}
	ref, projectID := q.GetSession(), q.GetProjectId()
	if ref != nil && (!validID(ref.GetMachineId()) || !validID(ref.GetEnvId()) || !validID(ref.GetSessionId())) ||
		projectID != "" && !validID(projectID) {
		return protocol.Errorf(protocol.CodeInvalid, "invalid plugin notification target")
	}
	data := map[string]string{"v": "1", "kind": "plugin", "hub": h.ID, "hub_name": h.Name,
		"title": clip(redactSecrets(q.GetTitle())), "text": clip(redactSecrets(q.GetBody())), "ts": strconv.FormatInt(h.now().UnixMilli(), 10)}
	h.mu.Lock()
	var exists bool
	if ref != nil {
		key := sessionKey(ref)
		exists = h.sessions[key] != nil
		data["session"] = key
	} else if projectID != "" {
		projectID = h.projectIDLocked(projectID)
		data["project"] = projectID
		if project := h.ledger.projects[projectID]; project != nil {
			exists = true
			data["project_name"] = clip(redactSecrets(project.GetName()))
		}
	}
	h.mu.Unlock()
	if !exists {
		return protocol.Errorf(protocol.CodeNotFound, "notification target was not found")
	}
	data["level"] = "info"
	if attention {
		data["level"] = "attention"
	}
	h.sendPush(PushMessage{Data: data, TTL: turnTTL, Normal: !attention}, func(target PushTarget) bool {
		if h.atComputer(target.DeviceID) && !target.Prefs.GetPushAtComputer() {
			return false
		}
		if attention {
			return !target.Prefs.GetMuteNeedsYou()
		}
		return wantsTurnDone(target.Prefs, 0)
	})
	return nil
}

func (h *Hub) invokeHubPlugin(ctx context.Context, d *daemonConn, input *pb.HubPluginAgentCall) (*pb.Envelope, error) {
	plugins := &h.hubPlugins
	if plugins.host == nil || !protocol.HasCap(d.caps, protocol.CapHubPlugins) || d.link != nil {
		return nil, protocol.Errorf(protocol.CodeUnsupported, "hub plugin tools are unavailable")
	}
	ref := input.GetSession()
	if !validID(ref.GetEnvId()) || !validID(ref.GetSessionId()) ||
		!protocol.ValidHubToolCall(input.GetPluginId(), input.GetCommand(), input.GetArgs()) {
		return nil, protocol.Errorf(protocol.CodeInvalid, "invalid hub plugin tool call")
	}
	call := proto.CloneOf(input)
	call.Session = &pb.SessionRef{MachineId: d.dev.ID, EnvId: ref.GetEnvId(), SessionId: ref.GetSessionId()}
	role, err := h.pluginCallRole(d, call.Session)
	if err != nil {
		return nil, err
	}
	instance, tool, err := plugins.host.Find(call.PluginId, call.Command, role)
	if err != nil {
		return nil, err
	}
	if tool.Write {
		if err := h.awaitPluginOwner(ctx, call, instance.Done()); err != nil {
			return nil, err
		}
		after, err := h.pluginCallRole(d, call.Session)
		if err != nil {
			return nil, err
		}
		if after != role {
			return nil, protocol.Errorf(protocol.CodePromptChanged, "the session role changed")
		}
	}
	result, err := instance.Invoke(ctx, &pb.HubPluginInvoke{
		Session: call.Session, Role: role, Command: call.Command, Args: call.Args,
	})
	return wrap(&pb.Envelope{Body: &pb.Envelope_HubPluginToolResult{HubPluginToolResult: result}}, err)
}

func (h *Hub) pluginCallRole(d *daemonConn, ref *pb.SessionRef) (string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.sessions[sessionKey(ref)]
	if h.daemons[d.dev.ID] != d || s == nil {
		return "", protocol.Errorf(protocol.CodeForbidden, "plugin tool caller is unavailable")
	}
	role := protocol.PluginRole(s.sum.GetRole())
	if role == "" {
		return "", protocol.Errorf(protocol.CodeForbidden, "unknown plugin tool caller role")
	}
	return role, nil
}

func (h *Hub) awaitPluginOwner(ctx context.Context, call *pb.HubPluginAgentCall, exited <-chan struct{}) error {
	p := &h.hubPlugins
	ctx, cancel := context.WithTimeout(ctx, p.approvalWait)
	defer cancel()
	item := &toolApproval{request: &pb.HubPluginToolApproval{Id: rand.Text(), Call: call,
		ExpiresAtMs: h.now().Add(p.approvalWait).UnixMilli(), Pending: true}, result: make(chan bool, 1)}
	id := item.request.Id
	h.mu.Lock()
	if len(p.pending) >= maxPendingPluginTools {
		h.mu.Unlock()
		return protocol.Errorf(protocol.CodeRateLimited, "too many pending tool approvals")
	}
	p.pending[id] = item
	h.pushPluginApprovalLocked(item.request)
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		if p.pending[id] == item {
			h.finishPluginApprovalLocked(item)
		}
		h.mu.Unlock()
	}()
	select {
	case allow := <-item.result:
		if !allow {
			return protocol.Errorf(protocol.CodeForbidden, "owner denied the tool call")
		}
		if ctx.Err() == nil {
			return nil
		}
	case <-exited:
		return protocol.Errorf(protocol.CodeEnvOffline, "hub plugin stopped during approval")
	case <-ctx.Done():
	}
	return protocol.Errorf(protocol.CodeExpired, "tool approval expired")
}

func (h *Hub) pushPluginApprovalLocked(update *pb.HubPluginToolApproval) {
	event := &pb.Envelope{Body: &pb.Envelope_HubPluginToolApproval{HubPluginToolApproval: update}}
	for c := range h.clients {
		if c.pluginApprovalSub {
			c.push(event)
		}
	}
}

func (h *Hub) finishPluginApprovalLocked(item *toolApproval) {
	delete(h.hubPlugins.pending, item.request.Id)
	h.pushPluginApprovalLocked(&pb.HubPluginToolApproval{Id: item.request.Id})
}

func (c *clientConn) decideHubPlugin(req *pb.HubPluginDecide) error {
	if err := c.hubPluginAccess(); err != nil {
		return err
	}
	h := c.hub
	h.mu.Lock()
	defer h.mu.Unlock()
	item := h.hubPlugins.pending[req.GetId()]
	if item == nil || item.request.ExpiresAtMs <= h.now().UnixMilli() {
		return protocol.Errorf(protocol.CodeExpired, "tool approval expired")
	}
	h.finishPluginApprovalLocked(item)
	item.result <- req.GetApprove()
	return nil
}

func (c *clientConn) hubPluginApprovals() (*pb.Envelope, error) {
	if err := c.hubPluginAccess(); err != nil {
		return nil, err
	}
	h := c.hub
	h.mu.Lock()
	defer h.mu.Unlock()
	page := &pb.HubPluginApprovalPage{}
	for _, id := range slices.Sorted(maps.Keys(h.hubPlugins.pending)) {
		page.Approvals = append(page.Approvals, h.hubPlugins.pending[id].request)
	}
	return &pb.Envelope{Body: &pb.Envelope_HubPluginApprovalPage{HubPluginApprovalPage: page}}, nil
}

func (c *clientConn) subscribeHubPluginApprovals() error {
	if err := c.hubPluginAccess(); err != nil {
		return err
	}
	h := c.hub
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, id := range slices.Sorted(maps.Keys(h.hubPlugins.pending)) {
		c.push(&pb.Envelope{Body: &pb.Envelope_HubPluginToolApproval{HubPluginToolApproval: h.hubPlugins.pending[id].request}})
	}
	c.pluginApprovalSub = true
	return nil
}
