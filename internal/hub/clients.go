package hub

import (
	"context"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"google.golang.org/protobuf/proto"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/version"
)

// Paging limits (docs/protocol.md §6).
const (
	clientQueue  = 1024
	pageItems    = 500
	pageBytes    = 1 << 20
	backlogPages = 8
	maxTurnsPage = 100
	sentKeep     = 10 * time.Minute
	startTimeout = 30 * time.Second
	// Going back walks the agent's list of messages a key at a time.
	rewindTimeout = 90 * time.Second
)

// clientConn is one app or CLI connection (docs/protocol.md §3).
const (
	helloPending int32 = iota
	helloWelcomed
	helloRejected
)

type clientConn struct {
	hub        *Hub
	dev        *Device
	t          protocol.Transport
	conn       *protocol.Conn
	log        *slog.Logger
	out        chan *pb.Envelope
	hello      atomic.Bool
	helloState atomic.Int32
	dropped    atomic.Bool
	// The app is in the foreground (docs/protocol.md §13).
	foreground atomic.Bool
	// From the hello; set under the hub's lock.
	platform, app string
	// An owner's app that takes HubUpdate events (hub_update.go); set
	// under the hub's lock.
	hubUpdates bool
	// Client negotiated protocol.CapRuntime (800-range requests, Form interactions).
	runtime           atomic.Bool
	ledger            atomic.Bool
	addProject        atomic.Bool
	removeProject     atomic.Bool
	fireKeeperSwap    atomic.Bool
	headlessMove      atomic.Bool
	spaces            atomic.Bool
	plugins           atomic.Bool
	hubPlugins        atomic.Bool
	desktopNotify     bool // negotiated by a paired owner desktop; guarded by hub.mu
	desktopReady      bool // eligible for system alerts; guarded by hub.mu
	pluginSub         bool // guarded by hub.mu
	pluginApprovalSub bool // guarded by hub.mu
	fireKeeperSwapSub bool // guarded by hub.mu
	pairRequestsReady bool // Welcome has been sent; guarded by hub.mu
	secure            bool
}

// inFront reports whether the app is in the foreground.
func (c *clientConn) inFront() bool { return c.foreground.Load() }

func (c *clientConn) supportsRuntime() bool { return c.runtime.Load() }
func (c *clientConn) supportsLedger() bool  { return c.ledger.Load() }
func (c *clientConn) supportsSpaces() bool  { return c.spaces.Load() }

// ServeClient runs a client's connection until it ends.
func (h *Hub) ServeClient(ctx context.Context, t protocol.Transport, dev *Device) error {
	return h.serveClient(ctx, t, dev, false)
}

func (h *Hub) serveClient(ctx context.Context, t protocol.Transport, dev *Device, secure bool) error {
	h.serving.Add(1)
	defer h.serving.Done()
	c := &clientConn{hub: h, dev: dev, t: t, secure: secure, log: h.log.With("device", dev.ID), out: make(chan *pb.Envelope, clientQueue)}
	c.conn = protocol.NewConn(t, c, c.log)
	h.mu.Lock()
	h.clients[c] = true
	h.mu.Unlock()
	go func() {
		select {
		case <-time.After(handshakeTimeout):
			if !c.hello.Load() {
				c.close(protocol.CloseAuth, "no hello")
			}
		case <-c.conn.Done():
		}
	}()
	go c.writeLoop()
	err := c.conn.Run(ctx)
	if m, ok := t.(*meter); ok {
		m.note("platform", c.platform, "app", c.app, "foreground", c.inFront())
	}
	h.drop(c)
	h.closeTunnels(c, nil)
	if c.hello.Load() && canAnswer(dev.Role) {
		h.mu.Lock()
		h.answerers--
		h.mu.Unlock()
	}
	return err
}

func canAnswer(r pb.DeviceRole) bool {
	return r == pb.DeviceRole_DEVICE_ROLE_OWNER || r == pb.DeviceRole_DEVICE_ROLE_LIMITED
}

func (c *clientConn) close(code websocketCode, reason string) {
	c.dropped.Store(true)
	if cc, ok := c.t.(codeCloser); ok {
		cc.CloseWith(code, reason)
	}
	c.conn.Close(reason)
}

// push queues an event. A client that falls this far behind is dropped; it
// reconnects and catches up from its last revision.
func (c *clientConn) push(ev *pb.Envelope) {
	select {
	case c.out <- ev:
	default:
		if c.dropped.CompareAndSwap(false, true) {
			c.log.Warn("client too slow; disconnecting")
			go c.close(protocol.CloseOverloaded, "too slow")
		}
	}
}

// clientWriteTimeout is how long one message may take to go out to an
// app. On a slow mobile link a page of turns takes a while; whether the
// app is still there is the pings' business (F14).
const clientWriteTimeout = 45 * time.Second

func (c *clientConn) writeLoop() {
	for {
		select {
		case ev := <-c.out:
			ctx, cancel := context.WithTimeout(context.Background(), clientWriteTimeout)
			err := c.conn.Notify(ctx, ev)
			cancel()
			if err != nil {
				c.log.Debug("push failed", "err", err)
				c.conn.Close("write failed")
				return
			}
		case <-c.conn.Done():
			return
		}
	}
}

// HandleEvent passes the driver's terminal events on, in order.
func (c *clientConn) HandleEvent(ctx context.Context, ev *pb.Envelope) {
	if !c.hello.Load() {
		return
	}
	h := c.hub
	switch b := ev.Body.(type) {
	case *pb.Envelope_TerminalInput:
		h.forwardTerminalEvent(c, b.TerminalInput.GetSession(), ev)
	case *pb.Envelope_TerminalResize:
		h.forwardTerminalEvent(c, b.TerminalResize.GetSession(), ev)
	case *pb.Envelope_TerminalScroll:
		h.forwardTerminalEvent(c, b.TerminalScroll.GetSession(), ev)
	case *pb.Envelope_TerminalRelease:
		r := b.TerminalRelease
		h.releaseTerminal(c, r.GetSession(), time.Duration(r.GetAfterSeconds())*time.Second)
	case *pb.Envelope_TunnelData, *pb.Envelope_TunnelAck, *pb.Envelope_TunnelClose:
		h.tunnelFromClient(c, ev)
	case *pb.Envelope_ClientState:
		if state := b.ClientState.GetDesktopNotify(); state != nil {
			h.mu.Lock()
			c.desktopReady = c.desktopNotify && state.GetUnlocked() && state.GetReady() && !state.GetForeground()
			h.mu.Unlock()
			return
		}
		c.foreground.Store(b.ClientState.GetForeground())
		if b.ClientState.GetForeground() {
			h.backAtPhone(c.dev.ID)
		}
	}
}

func (c *clientConn) HandleRequest(ctx context.Context, req *pb.Envelope) (*pb.Envelope, error) {
	h := c.hub
	if hello := req.GetClientHello(); hello != nil {
		return c.handleHello(hello)
	}
	if !c.hello.Load() {
		return nil, protocol.Errorf(protocol.CodeUnauthenticated, "say hello first")
	}
	switch b := req.Body.(type) {
	case *pb.Envelope_GetPairRequest:
		if c.dev.Role != pb.DeviceRole_DEVICE_ROLE_OWNER {
			return nil, forbiddenf("only owners may view sign-in requests")
		}
		r, err := h.getPairRequest(b.GetPairRequest.GetRequestId())
		return wrap(&pb.Envelope{Body: &pb.Envelope_PairRequest_{PairRequest_: r}}, err)
	case *pb.Envelope_AnswerPairRequest:
		if c.dev.Role != pb.DeviceRole_DEVICE_ROLE_OWNER {
			return nil, forbiddenf("only owners may answer sign-in requests")
		}
		return nil, h.answerPairRequest(b.AnswerPairRequest)
	case *pb.Envelope_Subscribe:
		return nil, c.subscribe(b.Subscribe)
	case *pb.Envelope_Unsubscribe:
		c.unsubscribe(b.Unsubscribe.GetTopic())
		return nil, nil
	case *pb.Envelope_PluginRequest:
		return c.pluginRequest(ctx, b.PluginRequest)
	case *pb.Envelope_PluginAudit:
		return c.pluginAudit(b.PluginAudit)
	case *pb.Envelope_HubPluginApprovals:
		return c.hubPluginApprovals()
	case *pb.Envelope_HubPluginDecide:
		return nil, c.decideHubPlugin(b.HubPluginDecide)
	case *pb.Envelope_SwapFireKeeper:
		if err := c.checkFireKeeperSwap(); err != nil {
			return nil, err
		}
		return nil, h.beginFireKeeperSwap(b.SwapFireKeeper)
	case *pb.Envelope_MoveToHeadless:
		if c.dev.Role != pb.DeviceRole_DEVICE_ROLE_OWNER {
			return nil, forbiddenf("only an owner may move a session to headless")
		}
		if !c.headlessMove.Load() {
			return nil, protocol.Errorf(protocol.CodeUnsupported, "headless_move was not negotiated")
		}
		return okReply(h.moveToHeadless(b.MoveToHeadless))
	case *pb.Envelope_BrowseFolders:
		q := b.BrowseFolders
		return c.projectFolderRequest(ctx, q.GetMachineId(), q.GetEnvId(), req)
	case *pb.Envelope_AddProject:
		q := b.AddProject
		return c.projectFolderRequest(ctx, q.GetMachineId(), q.GetEnvId(), req)
	case *pb.Envelope_RemoveProject:
		if c.dev.Role != pb.DeviceRole_DEVICE_ROLE_OWNER {
			return nil, forbiddenf("only an owner may remove projects")
		}
		if !c.removeProject.Load() {
			return nil, protocol.Errorf(protocol.CodeUnsupported, "remove_project capability is required")
		}
		h.mu.Lock()
		defer h.mu.Unlock()
		return okReply(h.removeProjectLocked(b.RemoveProject.GetProjectId()))
	case *pb.Envelope_LedgerPage, *pb.Envelope_LedgerNotes, *pb.Envelope_AddLedgerEntry, *pb.Envelope_SaveLedgerNote,
		*pb.Envelope_RenameProject, *pb.Envelope_MergeProjects, *pb.Envelope_ConfirmHandoff:
		return c.ledgerRequest(req)
	case *pb.Envelope_TurnsPageRequest:
		p, err := h.turnsPage(b.TurnsPageRequest)
		return wrap(&pb.Envelope{Body: &pb.Envelope_TurnsPage{TurnsPage: p}}, err)
	case *pb.Envelope_ItemsRequest:
		p, err := h.itemsPage(b.ItemsRequest)
		return wrap(&pb.Envelope{Body: &pb.Envelope_ItemsPage{ItemsPage: p}}, err)
	case *pb.Envelope_ItemFullRequest:
		it, err := h.itemFull(b.ItemFullRequest)
		return wrap(&pb.Envelope{Body: &pb.Envelope_Item{Item: it}}, err)
	case *pb.Envelope_ResolveInteraction:
		return nil, h.resolveFor(c.dev, b.ResolveInteraction, c.runtime.Load())
	case *pb.Envelope_MarkSeen:
		return nil, h.markSeen(b.MarkSeen.GetSession())
	case *pb.Envelope_SendMessage:
		r, err := h.sendMessage(b.SendMessage)
		if err == nil && r.GetDelivery() == pb.Delivery_DELIVERY_YES {
			// The user answered its question (team.go).
			h.answeredEscalation(sessionKey(b.SendMessage.GetSession()))
		}
		return wrap(&pb.Envelope{Body: &pb.Envelope_SendResult{SendResult: r}}, err)
	case *pb.Envelope_StartSession:
		if c.dev.Role != pb.DeviceRole_DEVICE_ROLE_OWNER {
			return nil, protocol.Errorf(protocol.CodeForbidden, "this device may not start sessions")
		}
		m := b.StartSession
		if m.GetValidateFireKeeperSwap() {
			return nil, forbiddenf("only the hub may validate a Fire Keeper swap")
		}
		if m.GetValidateHeadlessMove() {
			return nil, forbiddenf("only the hub may validate a headless move")
		}
		m.Agent = ""
		if m.GetRole() == fireKeeperRole {
			if !c.supportsLedger() {
				return nil, ledgerUnsupported()
			}
			s, err := h.startFireKeeper(m)
			return wrap(&pb.Envelope{Body: &pb.Envelope_SessionSummary{SessionSummary: s}}, err)
		}
		// Team roles come from the hub's own team requests only
		// (docs/architecture.md §5.8), never from a device.
		m.Role, m.ParentPaneId, m.TaskTitle = pb.SessionRole_SESSION_ROLE_UNSPECIFIED, "", ""
		h.mu.Lock()
		// What a client starts runs headless, in the runtime environment
		// sharing the filesystem of the environment it named.
		if err := h.routeStartLocked(m); err != nil {
			h.mu.Unlock()
			return nil, err
		}
		// A session that still runs in a terminal the user opened stays
		// there: a second agent would write over the same conversation.
		if s := h.runningElsewhereLocked(m); s != nil {
			h.mu.Unlock()
			return &pb.Envelope{Body: &pb.Envelope_SessionSummary{SessionSummary: proto.CloneOf(s)}}, nil
		}
		if h.resumingMovingSessionLocked(m) {
			h.mu.Unlock()
			return nil, protocol.Errorf("conflict", "the session is moving to headless")
		}
		// A team member resumed keeps its place, from the hub's word.
		if h.resumesFireKeeperLocked(m) {
			h.mu.Unlock()
			return nil, invalidf("start a new Fire Keeper instead of resuming the old session")
		}
		h.resumedPlaceLocked(m)
		h.mu.Unlock()
		reply, err := h.forward(m.MachineId, m.EnvId, req, startTimeout)
		if s := reply.GetSessionSummary(); s != nil && s.Ref != nil {
			s.Ref.MachineId = m.MachineId
		}
		return reply, err
	case *pb.Envelope_SendKeys:
		return h.forwardSession(b.SendKeys.GetSession(), req)
	case *pb.Envelope_QueueAction:
		return h.queueAction(b.QueueAction.GetSession(), req, callTimeout)
	case *pb.Envelope_StopBackgroundTask:
		if !canAnswer(c.dev.Role) {
			return nil, protocol.Errorf(protocol.CodeForbidden, "this device may not stop tasks")
		}
		return h.queueAction(b.StopBackgroundTask.GetSession(), req, callTimeout)
	case *pb.Envelope_Rewind:
		reply, err := h.queueAction(b.Rewind.GetSession(), req, rewindTimeout)
		if err == nil && b.Rewind.GetTurnId() != "" {
			h.abandonFrom(b.Rewind.GetSession(), b.Rewind.GetTurnId())
		}
		return reply, err
	case *pb.Envelope_Interrupt:
		return h.forwardSession(b.Interrupt.GetSession(), req)
	case *pb.Envelope_SetSessionOptions:
		return h.forwardSession(b.SetSessionOptions.GetSession(), req)
	case *pb.Envelope_Compact:
		return h.forwardSession(b.Compact.GetSession(), req)
	case *pb.Envelope_EndSession:
		if c.dev.Role != pb.DeviceRole_DEVICE_ROLE_OWNER {
			return nil, protocol.Errorf(protocol.CodeForbidden, "this device may not end sessions")
		}
		return h.forwardSession(b.EndSession.GetSession(), req)
	case *pb.Envelope_ListModels:
		if m := b.ListModels; m.GetSession() == nil {
			// For a new session: by machine and launcher.
			h.mu.Lock()
			m.EnvId = h.routeListLocked(m.MachineId, m.EnvId)
			h.mu.Unlock()
			return h.forward(m.MachineId, m.EnvId, req, callTimeout)
		}
		return h.forwardSession(b.ListModels.GetSession(), req)
	case *pb.Envelope_ListCommands:
		return h.forwardSession(b.ListCommands.GetSession(), req)
	case *pb.Envelope_ListChanges:
		return h.forwardSession(b.ListChanges.GetSession(), req)
	case *pb.Envelope_ListFiles:
		return h.forwardSession(b.ListFiles.GetSession(), req)
	case *pb.Envelope_FetchFile:
		if !canAnswer(c.dev.Role) {
			return nil, protocol.Errorf(protocol.CodeForbidden, "this device may not fetch files")
		}
		return h.forwardSession(b.FetchFile.GetSession(), req)
	case *pb.Envelope_ReadScreen:
		return h.forwardSession(b.ReadScreen.GetSession(), req)
	case *pb.Envelope_ListLaunchers:
		m := b.ListLaunchers
		h.mu.Lock()
		m.EnvId = h.routeListLocked(m.MachineId, m.EnvId)
		h.mu.Unlock()
		return h.forward(m.MachineId, m.EnvId, req, callTimeout)
	case *pb.Envelope_SaveDraft:
		if !canAnswer(c.dev.Role) {
			return nil, protocol.Errorf(protocol.CodeForbidden, "this device may not write")
		}
		return okReply(h.saveDraft(c.dev, b.SaveDraft))
	case *pb.Envelope_SetSessionEmoji:
		if !canAnswer(c.dev.Role) {
			return nil, protocol.Errorf(protocol.CodeForbidden, "this device may not write")
		}
		return okReply(h.setSessionEmoji(b.SetSessionEmoji))
	case *pb.Envelope_SetSessionTitle:
		if !canAnswer(c.dev.Role) {
			return nil, protocol.Errorf(protocol.CodeForbidden, "this device may not write")
		}
		return okReply(h.setSessionTitle(b.SetSessionTitle))
	case *pb.Envelope_SetSessionMuted:
		if !canAnswer(c.dev.Role) {
			return nil, protocol.Errorf(protocol.CodeForbidden, "this device may not write")
		}
		return okReply(h.setSessionMuted(b.SetSessionMuted))
	case *pb.Envelope_ArchiveSession:
		if !canAnswer(c.dev.Role) {
			return nil, protocol.Errorf(protocol.CodeForbidden, "this device may not write")
		}
		return okReply(h.archiveSession(b.ArchiveSession))
	case *pb.Envelope_NudgeSession, *pb.Envelope_ResolveTrouble:
		if c.dev.Role != pb.DeviceRole_DEVICE_ROLE_OWNER {
			return nil, forbiddenf("only an owner may handle session trouble")
		}
		return h.troubleRequest(req)
	case *pb.Envelope_MoveCard:
		if !canAnswer(c.dev.Role) {
			return nil, protocol.Errorf(protocol.CodeForbidden, "this device may not move cards")
		}
		return h.moveCard(req)
	case *pb.Envelope_GetAttentionRules_:
		return &pb.Envelope{Body: &pb.Envelope_AttentionRules{AttentionRules: h.AttentionRules()}}, nil
	case *pb.Envelope_AttentionRules:
		if c.dev.Role != pb.DeviceRole_DEVICE_ROLE_OWNER {
			return nil, protocol.Errorf(protocol.CodeForbidden, "this device may not change the rules")
		}
		return okReply(h.setAttentionRules(b.AttentionRules))
	case *pb.Envelope_ReturnToComputer:
		if c.dev.Role != pb.DeviceRole_DEVICE_ROLE_OWNER {
			return nil, protocol.Errorf(protocol.CodeForbidden, "this device may not hand sessions back")
		}
		r, err := h.returnToComputer(c.dev, b.ReturnToComputer)
		return wrap(&pb.Envelope{Body: &pb.Envelope_ReturnedToComputer{ReturnedToComputer: r}}, err)
	case *pb.Envelope_TunnelOpen:
		if c.dev.Role != pb.DeviceRole_DEVICE_ROLE_OWNER {
			return nil, protocol.Errorf(protocol.CodeForbidden, "this device may not forward ports")
		}
		r, err := h.openTunnel(c, b.TunnelOpen)
		return wrap(&pb.Envelope{Body: &pb.Envelope_TunnelOpened{TunnelOpened: r}}, err)
	case *pb.Envelope_UpdateMachine:
		if c.dev.Role != pb.DeviceRole_DEVICE_ROLE_OWNER {
			return nil, protocol.Errorf(protocol.CodeForbidden, "this device may not update machines")
		}
		r, err := h.updateMachine(b.UpdateMachine)
		return wrap(&pb.Envelope{Body: &pb.Envelope_UpdateStarted{UpdateStarted: r}}, err)
	case *pb.Envelope_CreateInvite:
		if c.dev.Role != pb.DeviceRole_DEVICE_ROLE_OWNER {
			return nil, protocol.Errorf(protocol.CodeForbidden, "this device may not add machines or devices")
		}
		r, err := h.createInvite(c.dev, b.CreateInvite)
		return wrap(&pb.Envelope{Body: &pb.Envelope_Invite{Invite: r}}, err)
	case *pb.Envelope_RegisterPush:
		return okReply(h.registerPush(c.dev, b.RegisterPush))
	case *pb.Envelope_UnregisterPush:
		return okReply(h.unregisterPush(c.dev))
	case *pb.Envelope_RegisterLiveActivity:
		return okReply(h.registerLiveActivity(c.dev, b.RegisterLiveActivity))
	case *pb.Envelope_StopTeam:
		if c.dev.Role != pb.DeviceRole_DEVICE_ROLE_OWNER {
			return nil, protocol.Errorf(protocol.CodeForbidden, "this device may not end sessions")
		}
		return okReply(h.stopTeam(b.StopTeam.GetLeader()))
	case *pb.Envelope_AskKeeper:
		if c.dev.Role != pb.DeviceRole_DEVICE_ROLE_OWNER {
			return nil, protocol.Errorf(protocol.CodeForbidden, "this device may not start sessions")
		}
		r, err := h.askKeeper(b.AskKeeper)
		return wrap(&pb.Envelope{Body: &pb.Envelope_KeeperReply{KeeperReply: r}}, err)
	case *pb.Envelope_TakeOver:
		if c.dev.Role != pb.DeviceRole_DEVICE_ROLE_OWNER {
			return nil, protocol.Errorf(protocol.CodeForbidden, "this device may not take sessions over")
		}
		return okReply(h.takeOver(b.TakeOver.GetSession()))
	case *pb.Envelope_TerminalControl:
		st, err := h.terminalControl(c, c.dev, b.TerminalControl)
		return wrap(&pb.Envelope{Body: &pb.Envelope_TerminalState{TerminalState: st}}, err)
	case *pb.Envelope_ForkSession:
		if !c.runtime.Load() {
			return nil, protocol.Errorf(protocol.CodeUnsupported, "runtime capability not negotiated")
		}
		if c.dev.Role != pb.DeviceRole_DEVICE_ROLE_OWNER {
			return nil, protocol.Errorf(protocol.CodeForbidden, "this device may not fork sessions")
		}
		ref := b.ForkSession.GetSession()
		reply, err := h.forwardRuntime(ref.GetMachineId(), ref.GetEnvId(), req, startTimeout)
		if s := reply.GetSessionSummary(); s != nil && s.Ref != nil {
			s.Ref.MachineId = ref.GetMachineId()
		}
		return reply, err
	case *pb.Envelope_ListImportableSessions:
		if !c.runtime.Load() {
			return nil, protocol.Errorf(protocol.CodeUnsupported, "runtime capability not negotiated")
		}
		m := b.ListImportableSessions
		return h.forwardRuntime(m.GetMachineId(), m.GetEnvId(), req, callTimeout)
	case *pb.Envelope_SideQuestion:
		if !c.runtime.Load() {
			return nil, protocol.Errorf(protocol.CodeUnsupported, "runtime capability not negotiated")
		}
		if !canAnswer(c.dev.Role) {
			return nil, protocol.Errorf(protocol.CodeForbidden, "this device may not ask side questions")
		}
		ref := b.SideQuestion.GetSession()
		return h.forwardRuntime(ref.GetMachineId(), ref.GetEnvId(), req, callTimeout)
	case *pb.Envelope_ReleaseSession:
		if !c.runtime.Load() {
			return nil, protocol.Errorf(protocol.CodeUnsupported, "runtime capability not negotiated")
		}
		if c.dev.Role != pb.DeviceRole_DEVICE_ROLE_OWNER {
			return nil, protocol.Errorf(protocol.CodeForbidden, "this device may not release sessions")
		}
		ref := b.ReleaseSession.GetSession()
		return h.forwardRuntime(ref.GetMachineId(), ref.GetEnvId(), req, callTimeout)
	}
	return nil, protocol.Errorf(protocol.CodeUnsupported, "unsupported request")
}

func (c *clientConn) handleHello(hello *pb.ClientHello) (*pb.Envelope, error) {
	if c.helloState.Load() == helloRejected {
		return nil, protocol.Errorf(protocol.CodeUnauthenticated, "wrong device")
	}
	if hello.ProtocolVersion != protocol.Version {
		if c.helloState.CompareAndSwap(helloPending, helloRejected) {
			go func() {
				time.Sleep(100 * time.Millisecond) // let the error reply go out
				c.close(protocol.CloseVersion, "protocol version")
			}()
		}
		return nil, protocol.Errorf(protocol.CodeUnsupported, "protocol version %d is not supported", hello.ProtocolVersion)
	}
	if hello.DeviceId != "" && hello.DeviceId != c.dev.ID {
		if c.helloState.CompareAndSwap(helloPending, helloRejected) {
			c.close(protocol.CloseAuth, "wrong device")
			return nil, protocol.Errorf(protocol.CodeUnauthenticated, "wrong device")
		}
		if c.helloState.Load() == helloRejected {
			return nil, protocol.Errorf(protocol.CodeUnauthenticated, "wrong device")
		}
		return nil, protocol.Errorf(protocol.CodeInvalid, "already said hello")
	}
	if !c.helloState.CompareAndSwap(helloPending, helloWelcomed) {
		if c.helloState.Load() == helloRejected {
			return nil, protocol.Errorf(protocol.CodeUnauthenticated, "wrong device")
		}
		return nil, protocol.Errorf(protocol.CodeInvalid, "already said hello")
	}
	c.hello.Store(true)
	c.foreground.Store(true)
	h := c.hub
	h.mu.Lock()
	c.platform, c.app = logText(hello.Platform), logText(hello.AppVersion)
	c.runtime.Store(protocol.HasCap(hello.Capabilities, protocol.CapRuntime))
	c.ledger.Store(protocol.HasCap(hello.Capabilities, protocol.CapLedger))
	c.fireKeeperSwap.Store(protocol.HasCap(hello.Capabilities, protocol.CapFireKeeperSwap))
	c.headlessMove.Store(c.dev.Role == pb.DeviceRole_DEVICE_ROLE_OWNER && protocol.HasCap(hello.Capabilities, protocol.CapHeadlessMove))
	c.spaces.Store(protocol.HasCap(hello.Capabilities, protocol.CapSpaces))
	c.plugins.Store(protocol.HasCap(hello.Capabilities, protocol.CapPlugins))
	c.hubPlugins.Store(protocol.HasCap(hello.Capabilities, protocol.CapHubPlugins))
	desktopNotify := c.dev.Platform == desktopPlatform && c.dev.Role == pb.DeviceRole_DEVICE_ROLE_OWNER &&
		hello.Platform == desktopPlatform && protocol.HasCap(hello.Capabilities, protocol.CapDesktopNotify)
	c.desktopNotify = desktopNotify
	if canAnswer(c.dev.Role) {
		h.answerers++
	}
	update := h.helloUpdateLocked(c, hello.Capabilities)
	h.mu.Unlock()
	if err := h.store.TouchDevice(c.dev.ID); err != nil {
		c.log.Warn("touching device failed", "err", err)
	}
	c.log.Info("client connected", "platform", c.platform, "app", c.app)
	logDrops(c.log, hello.GetDrops(), h.now())
	c.replaceOlder()
	caps := []string{protocol.CapTerminal, protocol.CapAvatars, protocol.CapTitles, protocol.CapTeams, protocol.CapBriefs, protocol.CapRuntime, protocol.CapLedger, protocol.CapSpaces}
	if c.dev.Role == pb.DeviceRole_DEVICE_ROLE_OWNER {
		caps = append(caps, protocol.CapTrouble)
	}
	if c.dev.Role == pb.DeviceRole_DEVICE_ROLE_OWNER && protocol.HasCap(caps, protocol.CapLedger) {
		if protocol.HasCap(hello.Capabilities, protocol.CapAddProject) {
			c.addProject.Store(true)
			caps = append(caps, protocol.CapAddProject)
		}
		if protocol.HasCap(hello.Capabilities, protocol.CapRemoveProject) {
			c.removeProject.Store(true)
			caps = append(caps, protocol.CapRemoveProject)
		}
	}
	if c.dev.Role == pb.DeviceRole_DEVICE_ROLE_OWNER && c.fireKeeperSwap.Load() {
		caps = append(caps, protocol.CapFireKeeperSwap)
	}
	if c.headlessMove.Load() {
		caps = append(caps, protocol.CapHeadlessMove)
	}
	if desktopNotify {
		caps = append(caps, protocol.CapDesktopNotify)
	}
	if c.dev.Role == pb.DeviceRole_DEVICE_ROLE_OWNER && protocol.HasCap(hello.Capabilities, protocol.CapPairRequests) {
		caps = append(caps, protocol.CapPairRequests)
	}
	if c.dev.Role == pb.DeviceRole_DEVICE_ROLE_OWNER && c.plugins.Load() {
		caps = append(caps, protocol.CapPlugins)
		if h.hubPlugins.host != nil && c.hubPlugins.Load() {
			caps = append(caps, protocol.CapHubPlugins)
		}
	}
	if h.address() != nil {
		caps = append(caps, protocol.CapInvites)
	}
	if h.liveActivitySender() != nil {
		caps = append(caps, protocol.CapLiveActivity)
	}
	return &pb.Envelope{Body: &pb.Envelope_Welcome{Welcome: &pb.Welcome{
		HubId: h.ID, HubName: h.Name, ServerVersion: version.Version, Role: c.dev.Role, DeviceId: c.dev.ID,
		Capabilities: append(caps, h.summaryCaps()...), Update: update,
	}}}, nil
}

// ReplySent queues the initial snapshot after Welcome is on the wire.
func (c *clientConn) ReplySent(reply *pb.Envelope) {
	if !protocol.HasCap(reply.GetWelcome().GetCapabilities(), protocol.CapPairRequests) {
		return
	}
	h := c.hub
	h.mu.Lock()
	defer h.mu.Unlock()
	h.expirePairRequestsLocked(h.now())
	c.pairRequestsReady = true
	c.push(h.pairRequestsUpdateLocked())
}

// replaceOlder closes the app's other connections: it keeps one, so those
// are dead ones the hub has not noticed yet, still counted as in front
// (docs/protocol.md §3.2). Command lines may run side by side, and so may
// a browser's tabs, which share its cookie.
func (c *clientConn) replaceOlder() {
	if c.sideBySide() {
		return
	}
	h := c.hub
	var old []*clientConn
	h.mu.Lock()
	for o := range h.clients {
		if o != c && o.dev.ID == c.dev.ID && o.platform != "" && !o.sideBySide() {
			o.dropped.Store(true)
			old = append(old, o)
		}
	}
	h.mu.Unlock()
	for _, o := range old {
		go o.close(websocket.StatusGoingAway, "replaced by a newer connection")
	}
}

// sideBySide reports whether the connection may stay open beside others
// of its device. A browser is known by the platform it paired with, not
// by what its hello says.
func (c *clientConn) sideBySide() bool {
	return strings.HasPrefix(c.platform, "cli") || c.dev.Platform == webPlatform
}

func okReply(err error) (*pb.Envelope, error) {
	if err != nil {
		return nil, err
	}
	return &pb.Envelope{Body: &pb.Envelope_Ok{Ok: &pb.Ok{}}}, nil
}

// wrap returns the reply, or only the error if there is one.
func wrap(env *pb.Envelope, err error) (*pb.Envelope, error) {
	if err != nil {
		return nil, err
	}
	return env, nil
}

func (c *clientConn) subscribe(s *pb.Subscribe) error {
	switch topic := s.GetTopic(); {
	case topic == "fleet":
		return c.hub.subscribeFleet(c, s.Since)
	case topic == "plugins":
		return c.subscribePlugins()
	case topic == "plugin_approvals":
		return c.subscribeHubPluginApprovals()
	case topic == protocol.CapFireKeeperSwap:
		return c.subscribeFireKeeperSwap()
	case strings.HasPrefix(topic, ledgerTopic):
		if !c.supportsLedger() {
			return ledgerUnsupported()
		}
		return c.hub.subscribeLedger(c, strings.TrimPrefix(topic, ledgerTopic))
	case strings.HasPrefix(topic, sessionTopic):
		ref, ok := parseSessionTopic(topic)
		if !ok {
			return protocol.Errorf(protocol.CodeInvalid, "bad topic %q", topic)
		}
		return c.hub.subscribeSession(c, ref, s.Since, s.History)
	case strings.HasPrefix(topic, terminalTopic):
		ref, ok := parseTerminalTopic(topic)
		if !ok {
			return protocol.Errorf(protocol.CodeInvalid, "bad topic %q", topic)
		}
		return c.hub.subscribeTerminal(c, c.dev, ref, s.Since, s.GetTerminal())
	}
	return protocol.Errorf(protocol.CodeUnsupported, "unknown topic %q", s.GetTopic())
}

func (c *clientConn) unsubscribe(topic string) {
	h := c.hub
	if ref, ok := parseTerminalTopic(topic); ok && strings.HasPrefix(topic, terminalTopic) {
		h.unsubscribeTerminal(c, ref)
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if topic == "fleet" {
		delete(h.fleet, c)
		return
	}
	if topic == "plugins" {
		c.pluginSub = false
		return
	}
	if topic == "plugin_approvals" {
		c.pluginApprovalSub = false
		return
	}
	if topic == protocol.CapFireKeeperSwap {
		c.fireKeeperSwapSub = false
		return
	}
	if project, ok := strings.CutPrefix(topic, ledgerTopic); ok {
		project = h.projectIDLocked(project)
		delete(h.ledger.subscribers[project], c)
		if len(h.ledger.subscribers[project]) == 0 {
			delete(h.ledger.subscribers, project)
		}
		return
	}
	if ref, ok := parseSessionTopic(topic); ok {
		skey := sessionKey(ref)
		if s := h.sessions[skey]; s != nil && s.subs[c] {
			delete(s.subs, c)
			h.unfollowedLocked(skey, s)
		}
	}
}

const sessionTopic = "session/"

// parseSessionTopic reads "session/<machine>/<env>/<session>".
func parseSessionTopic(topic string) (*pb.SessionRef, bool) {
	ref := splitKey(strings.TrimPrefix(topic, sessionTopic))
	ok := validID(ref.MachineId) && validID(ref.EnvId) && validID(ref.SessionId)
	return ref, ok
}

// subscribeSession sends the session's latest turns, the items the client
// is missing (or those of the latest turn), and then everything new
// (docs/protocol.md §6.2).
func (h *Hub) subscribeSession(c sink, ref *pb.SessionRef, since uint64, history string) error {
	skey := sessionKey(ref)
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.sessions[skey]
	if s == nil {
		return errNotFound("session")
	}
	if err := h.streamLocked(skey, s); err != nil {
		return err
	}
	last := s.stream.NextSeq - 1
	rewritten := history != "" && (history != s.stream.History || since > last)
	snap, err := h.snapshotLocked(skey, s, rewritten)
	if err != nil {
		return err
	}
	if since > 0 && history != "" && !rewritten {
		// The client has the session up to since (back after a drop): only
		// what changed after that, not 20 turns again over a slow link
		// (docs/protocol.md §6.2, ui-polish.md F14).
		ss := snap.GetSessionSnapshot()
		ss.Turns = slices.DeleteFunc(ss.Turns, func(t *pb.Turn) bool {
			return t.SeqTo <= since && !t.Abandoned && t.StateSeq <= since
		})
	}
	from := since + 1
	if since == 0 || rewritten {
		from = 1
		if turns := snap.GetSessionSnapshot().GetTurns(); len(turns) > 0 {
			from = turns[len(turns)-1].SeqFrom
		}
	}
	var pages []*pb.Envelope
	for i := 0; i < backlogPages && from <= last; i++ {
		items, more, err := h.pageLocked(skey, from, last)
		if err != nil {
			return err
		}
		if len(items) == 0 {
			break
		}
		to := items[len(items)-1].Seq
		pages = append(pages, &pb.Envelope{Body: &pb.Envelope_SessionItems{SessionItems: &pb.SessionItems{
			Session: splitKey(skey), History: s.stream.History, FromSeq: items[0].Seq, ToSeq: to, Items: items,
			Backlog: true, MoreAfter: more && i == backlogPages-1,
		}}})
		from = to + 1
	}
	c.push(snap)
	for _, p := range pages {
		c.push(p)
	}
	if s.live != nil {
		c.push(&pb.Envelope{Body: &pb.Envelope_LiveTail{LiveTail: s.live}})
	}
	if len(s.subs) == 0 {
		h.watchLiveLocked(skey, true)
	}
	s.subs[c] = true
	return nil
}

// pageLocked reads items from..to within the page limits and reports
// whether more follow.
func (h *Hub) pageLocked(skey string, from, to uint64) ([]*pb.Item, bool, error) {
	items, err := h.store.Items(skey, from, to, pageItems+1)
	if err != nil {
		return nil, false, err
	}
	size := 0
	for i, it := range items {
		size += proto.Size(it)
		if i == pageItems || (size > pageBytes && i > 0) {
			return items[:i], true, nil
		}
	}
	return items, false, nil
}

func (h *Hub) turnsPage(r *pb.TurnsPageRequest) (*pb.TurnsPage, error) {
	skey := sessionKey(r.GetSession())
	limit := int(r.Limit)
	if limit <= 0 || limit > maxTurnsPage {
		limit = snapshotTurns
	}
	var before uint64
	if r.BeforeTurnId != "" {
		n, err := strconv.ParseUint(strings.TrimPrefix(r.BeforeTurnId, "t"), 10, 64)
		if err != nil {
			return nil, protocol.Errorf(protocol.CodeInvalid, "bad turn id")
		}
		before = n
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.sessions[skey]
	if s == nil {
		return nil, errNotFound("session")
	}
	if err := h.streamLocked(skey, s); err != nil {
		return nil, err
	}
	turns, err := h.store.Turns(skey, before, limit+1)
	if err != nil {
		return nil, err
	}
	p := &pb.TurnsPage{History: s.stream.History, Turns: turns}
	if len(turns) > limit {
		p.Turns, p.HasMore = turns[1:], true
	}
	return p, nil
}

func (h *Hub) itemsPage(r *pb.ItemsRequest) (*pb.ItemsPage, error) {
	skey := sessionKey(r.GetSession())
	from := r.SeqFrom
	if r.AfterSeq > 0 {
		from = r.AfterSeq + 1
	}
	from = max(from, 1)
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.sessions[skey]
	if s == nil {
		return nil, errNotFound("session")
	}
	if err := h.streamLocked(skey, s); err != nil {
		return nil, err
	}
	to := s.stream.NextSeq - 1
	if r.SeqTo > 0 {
		to = min(to, r.SeqTo)
	}
	p := &pb.ItemsPage{History: s.stream.History}
	if from > to {
		return p, nil
	}
	items, more, err := h.pageLocked(skey, from, to)
	if err != nil {
		return nil, err
	}
	if lim := int(r.Limit); lim > 0 && len(items) > lim {
		items, more = items[:lim], true
	}
	p.Items, p.MoreAfter = items, more
	if len(items) > 0 {
		p.ToSeq = items[len(items)-1].Seq
	}
	return p, nil
}

// itemFull returns an item with its full text, asking the machine when the
// hub only has a shortened copy.
func (h *Hub) itemFull(r *pb.ItemFullRequest) (*pb.Item, error) {
	ref := r.GetSession()
	it, err := h.store.Item(sessionKey(ref), r.Seq)
	if err != nil {
		return nil, err
	}
	if it == nil {
		return nil, errNotFound("item")
	}
	if it.FullSize <= uint64(len(it.Text)) || it.Source == "" {
		return it, nil
	}
	reply, err := h.forward(ref.GetMachineId(), ref.GetEnvId(), &pb.Envelope{Body: &pb.Envelope_SourceItemFull{SourceItemFull: &pb.SourceItemFull{
		Session: ref, Source: it.Source,
	}}}, callTimeout)
	if err != nil {
		return nil, err
	}
	full := reply.GetItem()
	if full == nil {
		return nil, protocol.Errorf(protocol.CodeInternal, "machine sent no item")
	}
	full.Seq = it.Seq
	return full, nil
}

// forward passes a request to the machine that runs the environment.
func (h *Hub) forward(machineID, envID string, req *pb.Envelope, timeout time.Duration) (*pb.Envelope, error) {
	h.mu.Lock()
	d := h.daemons[machineID]
	available := h.canForwardLocked(machineID, envID, req)
	h.mu.Unlock()
	if d == nil || !available {
		return nil, protocol.Errorf(protocol.CodeEnvOffline, "the environment is offline")
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	out := &pb.Envelope{Body: req.Body}
	return d.callCtx(ctx, out)
}

func (h *Hub) forwardSession(ref *pb.SessionRef, req *pb.Envelope) (*pb.Envelope, error) {
	return h.forward(ref.GetMachineId(), ref.GetEnvId(), req, callTimeout)
}

// envConnectedLocked also accepts an awake environment whose host is down.
// A sleeping WSL environment has no connection to the daemon.
func (h *Hub) envConnectedLocked(machineID, envID string) bool {
	if h.daemons[machineID] == nil {
		return false
	}
	switch h.envs[machineID+"/"+envID].GetStatus() {
	case pb.EnvStatus_ENV_STATUS_ONLINE, pb.EnvStatus_ENV_STATUS_HOST_DOWN, pb.EnvStatus_ENV_STATUS_HOST_STARTING:
		return true
	default:
		return false
	}
}

// A connected daemon can answer host-independent requests and start its
// host on demand for StartSession. Pane operations still require the host.
func (h *Hub) canForwardLocked(machineID, envID string, req *pb.Envelope) bool {
	if h.envOnlineLocked(machineID, envID) {
		return true
	}
	if !h.envConnectedLocked(machineID, envID) {
		return false
	}
	switch b := req.GetBody().(type) {
	case *pb.Envelope_StartSession, *pb.Envelope_ListLaunchers,
		*pb.Envelope_ListCommands, *pb.Envelope_ListFiles, *pb.Envelope_ListChanges,
		*pb.Envelope_SourceItemsRequest, *pb.Envelope_SourceItemFull, *pb.Envelope_FetchFile,
		*pb.Envelope_PutFile, *pb.Envelope_ReadBlob, *pb.Envelope_InputIdleRequest:
		return true
	case *pb.Envelope_ListModels:
		return b.ListModels.GetSession() == nil
	default:
		return false
	}
}

// forwardRuntime forwards a 800-range runtime request only to daemons that
// announced protocol.CapRuntime in DaemonHello.
func (h *Hub) forwardRuntime(machineID, envID string, req *pb.Envelope, timeout time.Duration) (*pb.Envelope, error) {
	h.mu.Lock()
	d := h.daemons[machineID]
	available := h.canForwardLocked(machineID, envID, req)
	hasRuntime := d != nil && protocol.HasCap(d.caps, protocol.CapRuntime)
	h.mu.Unlock()
	if d == nil || !available {
		return nil, protocol.Errorf(protocol.CodeEnvOffline, "the environment is offline")
	}
	if !hasRuntime {
		return nil, protocol.Errorf(protocol.CodeUnsupported, "the machine does not support runtime")
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	out := &pb.Envelope{Body: req.Body}
	return d.callCtx(ctx, out)
}

type sentEntry struct {
	result *pb.SendResult
	err    error
	at     time.Time
}

// sendLock is what keeps a session's typing in order; nil when there is no
// such session.
func (h *Hub) sendLock(skey string) *sync.Mutex {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.sessions[skey] == nil {
		return nil
	}
	lock := h.sendLocks[skey]
	if lock == nil {
		lock = &sync.Mutex{}
		h.sendLocks[skey] = lock
	}
	return lock
}

// queueAction passes a request that types into a session (its queue,
// going back) to its machine, between its messages rather than amid one
// (docs/protocol.md §6.5, §6.6).
func (h *Hub) queueAction(ref *pb.SessionRef, req *pb.Envelope, timeout time.Duration) (*pb.Envelope, error) {
	lock := h.sendLock(sessionKey(ref))
	if lock == nil {
		return nil, errNotFound("session")
	}
	lock.Lock()
	defer lock.Unlock()
	return h.forward(ref.GetMachineId(), ref.GetEnvId(), req, timeout)
}

// sendMessage passes messages of a session to its machine one at a time and
// remembers what was typed, so a retried client_msg_id never types twice
// (docs/protocol.md §8.1).
func (h *Hub) sendMessage(m *pb.SendMessage) (*pb.SendResult, error) {
	return h.sendSessionMessage(m, false)
}

func (h *Hub) sendSessionMessage(m *pb.SendMessage, handoffMessage bool) (*pb.SendResult, error) {
	ref := m.GetSession()
	skey := sessionKey(ref)
	lock := h.sendLock(skey)
	if lock == nil {
		return nil, errNotFound("session")
	}
	lock.Lock()
	defer lock.Unlock()
	return h.sendUnderLock(m, handoffMessage, nil)
}

// The caller owns the session's send lock, including when an interrupt
// and its following message must be serialized with other typing.
func (h *Hub) sendUnderLock(m *pb.SendMessage, handoffMessage bool, expected *daemonConn) (*pb.SendResult, error) {
	ref := m.GetSession()
	skey := sessionKey(ref)
	key := skey + "\x00" + m.ClientMsgId
	if m.ClientMsgId != "" {
		h.mu.Lock()
		e, ok := h.sent[key]
		h.mu.Unlock()
		if ok {
			return e.result, e.err
		}
	}
	h.mu.Lock()
	swap := h.ledger.fireSwap
	swapping := swapActive(swap) && sessionKey(swap.GetRequest().GetPrevious()) == skey
	s := h.sessions[skey]
	moving := s != nil && moveInProgress(s.sum.HeadlessMove)
	ready := s != nil && canSwapHandoff(s.sum)
	d := h.daemons[ref.GetMachineId()]
	online := h.envOnlineLocked(ref.GetMachineId(), ref.GetEnvId())
	if op := h.headlessMoves[skey]; handoffMessage && op != nil && op.daemon != d {
		online = false
	}
	h.mu.Unlock()
	if swapping && !handoffMessage {
		return nil, protocol.Errorf("conflict", "Fire Keeper is being replaced")
	}
	if moving && !handoffMessage {
		return nil, protocol.Errorf("conflict", "the session is moving to headless")
	}
	if handoffMessage && !ready {
		return nil, protocol.Errorf(protocol.CodeRefused, "the session is no longer ready for handoff")
	}
	if !online || (expected != nil && expected != d) {
		return nil, protocol.Errorf(protocol.CodeEnvOffline, "the environment is offline")
	}
	reply, err := d.call(&pb.Envelope{Body: &pb.Envelope_SendMessage{SendMessage: m}})
	res := reply.GetSendResult()
	if m.ClientMsgId != "" && remember(res, err) {
		h.mu.Lock()
		h.sent[key] = sentEntry{result: res, err: err, at: h.now()}
		h.mu.Unlock()
	}
	return res, err
}

// remember reports whether a send outcome must be replayed for a retry:
// anything that may have typed. Refusals typed nothing and may be retried.
func remember(res *pb.SendResult, err error) bool {
	if err == nil {
		return res.GetDelivery() == pb.Delivery_DELIVERY_YES
	}
	pe, ok := err.(*protocol.Error)
	return ok && pe.Msg.GetRefusal().GetDelivery() == pb.Delivery_DELIVERY_UNKNOWN
}
