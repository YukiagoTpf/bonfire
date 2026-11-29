package hub

import (
	"context"
	"errors"
	"maps"
	"slices"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func (d *daemonConn) supportsPlugins() bool {
	return d != nil && d.link == nil && protocol.HasCap(d.caps, protocol.CapPlugins)
}

func pluginStateEnvelope(state *pb.PluginState) *pb.Envelope {
	return &pb.Envelope{Body: &pb.Envelope_PluginState{PluginState: state}}
}

func boundedPluginMessage(from, to proto.Message) bool {
	if proto.Size(from) > protocol.MaxPluginStateBytes {
		return false
	}
	data, err := proto.Marshal(from)
	return err == nil && (proto.UnmarshalOptions{DiscardUnknown: true}).Unmarshal(data, to) == nil
}

func (h *Hub) pluginReport(d *daemonConn, report *pb.PluginState) {
	state := &pb.PluginState{}
	if report == nil || !boundedPluginMessage(report, state) {
		return
	}
	state.MachineId, state.Online, state.Supported = d.dev.ID, true, true
	state.Hub = false
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.daemons[d.dev.ID] == d && d.supportsPlugins() {
		h.publishPluginsLocked(state)
	}
}

// A catalog belongs to a live direct connection. Replacing or losing it
// invalidates the old catalog. Revisions order snapshot replies and events.
func (h *Hub) publishPluginsLocked(state *pb.PluginState) {
	if h.pluginStates == nil {
		h.pluginStates = make(map[string]*pb.PluginState)
	}
	key := state.MachineId
	if state.GetHub() {
		key = hubPluginTarget
	}
	h.pluginStates[key] = state
	h.pushPluginsLocked(state)
}

func (h *Hub) invalidatePluginsLocked(machine string, online, supported bool) {
	delete(h.pluginStates, machine)
	state := &pb.PluginState{MachineId: machine, Online: online, Supported: supported}
	if supported {
		state.Problems = []string{"waiting for the machine's plugin catalog"}
	}
	h.pushPluginsLocked(state)
}

func (h *Hub) pushPluginsLocked(state *pb.PluginState) {
	h.pluginRev++
	state.Revision = h.pluginRev
	ev := pluginStateEnvelope(state)
	for c := range h.clients {
		if c.pluginSub && (!state.GetHub() || c.hubPlugins.Load()) {
			c.push(ev)
		}
	}
}

func (c *clientConn) pluginAccess() error {
	if c.dev.Role != pb.DeviceRole_DEVICE_ROLE_OWNER {
		return protocol.Errorf(protocol.CodeForbidden, "only owners can manage machine plugins")
	}
	if !c.plugins.Load() {
		return protocol.Errorf(protocol.CodeUnsupported, "negotiate the plugins capability first")
	}
	return nil
}

func (c *clientConn) subscribePlugins() error {
	if err := c.pluginAccess(); err != nil {
		return err
	}
	h := c.hub
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, id := range slices.Sorted(maps.Keys(h.pluginStates)) {
		state := h.pluginStates[id]
		if !state.GetHub() || c.hubPlugins.Load() {
			c.push(pluginStateEnvelope(state))
		}
	}
	c.pluginSub = true
	return nil
}

func (c *clientConn) pluginRequest(ctx context.Context, req *pb.PluginRequest) (*pb.Envelope, error) {
	h := c.hub
	entry := &pb.PluginAuditEntry{DeviceId: c.dev.ID, TsMs: h.now().UnixMilli()}
	entry.Hub = req.GetHub()
	entry.Action, entry.PluginId = pluginAction(req)
	if !protocol.ValidPluginID(entry.PluginId) {
		entry.PluginId = ""
	}
	h.mu.Lock()
	id := req.GetMachineId()
	d := h.daemons[id]
	state := h.pluginStates[id]
	if d != nil || h.machines[id] != nil {
		entry.MachineId = id
	}
	h.mu.Unlock()

	reply, err := c.routePluginRequest(ctx, req, d, state, entry.MachineId != "")
	entry.Result = "ok"
	if err != nil {
		entry.Result = protocol.CodeOf(err)
	} else if reply.GetPluginReply().GetApproval() != nil {
		entry.Result = "confirmation_required"
	}
	if err := h.store.appendPluginAudit(entry); err != nil {
		h.log.Error("could not append plugin audit row", "err", err)
		out := protocol.Errorf(protocol.CodeInternal, "could not record the plugin action")
		out.Msg.InFlight = entry.Action != "state" && entry.Action != "available"
		return nil, out
	}
	return reply, err
}

func pluginAction(req *pb.PluginRequest) (action, id string) {
	switch a := req.GetAction().(type) {
	case *pb.PluginRequest_State:
		return "state", ""
	case *pb.PluginRequest_Available:
		return "available", ""
	case *pb.PluginRequest_Install:
		return "install", a.Install.GetPluginId()
	case *pb.PluginRequest_Upgrade:
		return "upgrade", a.Upgrade.GetPluginId()
	case *pb.PluginRequest_Remove:
		return "remove", a.Remove.GetPluginId()
	case *pb.PluginRequest_SetConfig:
		return "set_config", a.SetConfig.GetPluginId()
	case *pb.PluginRequest_SetSecret:
		return "set_secret", a.SetSecret.GetPluginId()
	case *pb.PluginRequest_AddSource:
		return "add_source", ""
	case *pb.PluginRequest_RemoveSource:
		return "remove_source", ""
	}
	return "unknown", ""
}

func (c *clientConn) routePluginRequest(ctx context.Context, req *pb.PluginRequest, d *daemonConn, state *pb.PluginState, exists bool) (*pb.Envelope, error) {
	if err := c.pluginAccess(); err != nil {
		return nil, err
	}
	if !protocol.ValidPluginRequest(req) {
		return nil, protocol.Errorf(protocol.CodeInvalid, "invalid plugin request")
	}
	if req.GetHub() {
		return c.manageHubPlugin(ctx, req)
	}
	if d == nil {
		if exists {
			return nil, protocol.Errorf(protocol.CodeEnvOffline, "machine is offline")
		}
		return nil, protocol.Errorf(protocol.CodeNotFound, "machine was not found")
	}
	if !d.supportsPlugins() {
		return nil, protocol.Errorf(protocol.CodeUnsupported, "machine does not support plugin management")
	}
	if req.GetState() != nil {
		if state == nil {
			return nil, protocol.Errorf(protocol.CodeEnvOffline, "waiting for the machine's plugin catalog")
		}
		return pluginStateEnvelope(state), nil
	}
	if req.GetSetSecret() != nil && (!c.secure || !d.secure) {
		return nil, protocol.Errorf(protocol.CodeForbidden, "both plugin secret connections must use TLS")
	}
	ctx, cancel := context.WithTimeout(ctx, 55*time.Second)
	defer cancel()
	forwarded := &pb.PluginMachineRequest{Request: req, RequesterId: c.dev.ID}
	reply, err := d.callCtx(ctx, &pb.Envelope{Body: &pb.Envelope_PluginMachineRequest{PluginMachineRequest: forwarded}})
	if err != nil {
		return nil, machinePluginError(err, req.GetAvailable() == nil)
	}
	r := &pb.PluginReply{}
	if got := reply.GetPluginReply(); got != nil && boundedPluginMessage(got, r) {
		switch {
		case req.GetSetSecret() != nil:
			if status := r.GetSecretStatus(); status != nil {
				return pluginReplyEnvelope(&pb.PluginReply{Result: &pb.PluginReply_SecretStatus{
					SecretStatus: &pb.PluginSecretStatus{Set: status.GetSet()},
				}}), nil
			}
		case req.GetAvailable() != nil:
			if r.GetAvailable() != nil {
				return pluginReplyEnvelope(r), nil
			}
		case (req.GetInstall() != nil && req.GetInstall().GetConfirmationToken() == ""):
			if r.GetApproval() != nil {
				return pluginReplyEnvelope(r), nil
			}
		case (req.GetUpgrade() != nil && req.GetUpgrade().GetConfirmationToken() == ""):
			if r.GetApproval() != nil || r.GetResult() == nil {
				return pluginReplyEnvelope(r), nil
			}
		default:
			if r.GetResult() == nil {
				return pluginReplyEnvelope(r), nil
			}
		}
	}
	errReply := protocol.Errorf(protocol.CodeInternal, "machine returned an invalid plugin reply")
	errReply.Msg.InFlight = req.GetAvailable() == nil
	return nil, errReply
}

func pluginReplyEnvelope(reply *pb.PluginReply) *pb.Envelope {
	return &pb.Envelope{Body: &pb.Envelope_PluginReply{PluginReply: reply}}
}

func machinePluginError(err error, mutates bool) error {
	var code, message string
	switch protocol.CodeOf(err) {
	case protocol.CodeExpired:
		code, message = protocol.CodeExpired, "plugin confirmation expired or already used"
	case protocol.CodePromptChanged:
		code, message = protocol.CodePromptChanged, "plugin change no longer matches the preview"
	case protocol.CodeNotFound:
		code, message = protocol.CodeNotFound, "plugin, source or setting was not found"
	case protocol.CodeInvalid:
		code, message = protocol.CodeInvalid, "machine rejected the plugin request"
	case protocol.CodeForbidden:
		code, message = protocol.CodeForbidden, "machine denied the plugin request"
	case protocol.CodeUnsupported:
		code, message = protocol.CodeUnsupported, "machine does not support this plugin request"
	case protocol.CodeTooLarge:
		code, message = protocol.CodeTooLarge, "plugin request or reply exceeds the size limit"
	case protocol.CodeRateLimited:
		code, message = protocol.CodeRateLimited, "too many pending plugin confirmations"
	case protocol.CodeRefused:
		code, message = protocol.CodeRefused, "machine refused the plugin operation"
	default:
		code, message = protocol.CodeEnvOffline, "machine did not complete the plugin request"
	}
	out := protocol.Errorf(code, "%s", message)
	var wire *protocol.Error
	out.Msg.InFlight = mutates && (!errors.As(err, &wire) || wire.Msg.GetInFlight())
	return out
}

const pluginAuditSchema = `
CREATE TABLE IF NOT EXISTS plugin_audit (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	ts_ms INTEGER NOT NULL,
	device_id TEXT NOT NULL,
	machine_id TEXT NOT NULL,
	plugin_id TEXT NOT NULL,
	action TEXT NOT NULL,
	result TEXT NOT NULL
);
`

func (s *Store) appendPluginAudit(e *pb.PluginAuditEntry) error {
	machine := e.MachineId
	if e.GetHub() {
		machine = hubPluginTarget
	}
	_, err := s.db.Exec(`INSERT INTO plugin_audit (ts_ms, device_id, machine_id, plugin_id, action, result)
		VALUES (?, ?, ?, ?, ?, ?)`, e.TsMs, e.DeviceId, machine, e.PluginId, e.Action, e.Result)
	return err
}

func (c *clientConn) pluginAudit(req *pb.PluginAudit) (*pb.Envelope, error) {
	if err := c.pluginAccess(); err != nil {
		return nil, err
	}
	before, limit := req.GetBeforeId(), req.GetLimit()
	if before < 0 || limit > 100 {
		return nil, protocol.Errorf(protocol.CodeInvalid, "invalid plugin audit cursor or limit")
	}
	if limit == 0 {
		limit = 50
	}
	page, err := c.hub.store.pluginAuditPage(before, int(limit), c.hubPlugins.Load())
	return wrap(&pb.Envelope{Body: &pb.Envelope_PluginAuditPage{PluginAuditPage: page}}, err)
}

func (s *Store) pluginAuditPage(before int64, limit int, includeHub bool) (*pb.PluginAuditPage, error) {
	query := `SELECT id, ts_ms, device_id, machine_id, plugin_id, action, result FROM plugin_audit WHERE (? OR machine_id != ?)`
	args := []any{includeHub, hubPluginTarget}
	if before > 0 {
		query += ` AND id < ?`
		args = append(args, before)
	}
	query += ` ORDER BY id DESC LIMIT ?`
	rows, err := s.db.Query(query, append(args, limit+1)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	page := &pb.PluginAuditPage{}
	for rows.Next() {
		e := &pb.PluginAuditEntry{}
		if err := rows.Scan(&e.Id, &e.TsMs, &e.DeviceId, &e.MachineId, &e.PluginId, &e.Action, &e.Result); err != nil {
			return nil, err
		}
		if e.MachineId == hubPluginTarget {
			e.MachineId, e.Hub = "", true
		}
		if len(page.Entries) == limit {
			page.NextBeforeId = page.Entries[limit-1].Id
			break
		}
		page.Entries = append(page.Entries, e)
	}
	return page, rows.Err()
}
