package runtimeenv

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/YukiagoTpf/bonfire/internal/danger"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// Text and payload truncation limits per contract v2 §3.1 and Rule 6.
const (
	maxToolText  = 4 << 10
	maxText      = 24 << 10
	maxDiffText  = 24 << 10
	maxTodoInput = 32 << 10
	maxRawJSON   = runtime.MaxRawPayloadBytes
	maxLiveTail  = 8 << 10
)

type ixState uint8

const (
	ixPending ixState = iota
	ixResolving
	ixClosed
)

// pendingInteraction tracks one open interaction card for state-machine
// enforcement (Rule 4), ExpiresAt enforcement (A3), persistence across daemon
// restarts (B4), and legacy PermissionScope <-> OptionID translation.
type pendingInteraction struct {
	id              string
	sessionID       string
	kind            runtime.InteractionKind
	survivesTurnEnd bool
	expiresAt       *time.Time
	state           ixState
	proto           *pb.Interaction
	sourceEvent     runtime.InteractionOpenedEvent

	// Permission compatibility maps (populated for InteractionPermission).
	optionIDs    map[string]bool
	allowByScope map[pb.PermissionScope]string
	denyOptionID string

	// Question metadata (for fallback matching by question text or ID).
	questions []runtime.Question
}

func backgroundTaskProto(t runtime.BackgroundTask) *pb.BackgroundTask {
	report := runtime.SubagentReportPreview(t.Report)
	progress, _ := truncateUTF8(t.Progress, 512)
	description, _ := truncateUTF8(t.Description, 1024)
	summary, _ := truncateUTF8(t.Summary, 1024)
	out := &pb.BackgroundTask{
		TaskId: t.TaskID, ToolUseId: t.ToolUseID, Kind: string(t.Kind), State: t.State,
		Description: description, Summary: summary, ChildSessionId: t.ChildSessionID,
		AgentType: t.AgentType, AgentName: t.AgentName, AgentPath: t.AgentPath,
		Progress: progress, ToolUses: t.ToolUses, TotalTokens: t.TotalTokens,
		Report: report, Foreground: t.Foreground, NativeState: t.NativeState,
	}
	if !t.StartedAt.IsZero() {
		out.StartedAtMs = t.StartedAt.UnixMilli()
	}
	if t.EndedAt != nil && !t.EndedAt.IsZero() {
		out.EndedAtMs = t.EndedAt.UnixMilli()
	}
	for _, step := range t.WorkflowProgress {
		out.WorkflowProgress = append(out.WorkflowProgress, &pb.WorkflowStep{
			Id: step.ID, Name: step.Name, Status: step.Status, Detail: step.Detail,
		})
	}
	return out
}

func truncateUTF8(s string, limit int) (string, uint64) {
	if len(s) <= limit {
		return s, 0
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut], uint64(len(s))
}

func truncateTailUTF8(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	start := len(s) - limit
	for start < len(s) && !utf8.RuneStart(s[start]) {
		start++
	}
	return s[start:]
}

func truncateDiff(d string) string {
	if len(d) <= maxDiffText {
		return d
	}
	cut, _ := truncateUTF8(d, maxDiffText-3)
	if nl := strings.LastIndexByte(cut, '\n'); nl > 0 {
		cut = cut[:nl]
	}
	return cut + "\n@@"
}

func tsMillis(t time.Time, fallback time.Time) int64 {
	if !t.IsZero() {
		return t.UnixMilli()
	}
	if !fallback.IsZero() {
		return fallback.UnixMilli()
	}
	return 0
}

func applyEventMeta(it *pb.Item, meta runtime.EventMeta, fallback time.Time) {
	it.TsMs = tsMillis(meta.At, fallback)
	it.Source = meta.Source
	it.ParentToolUseId = meta.ParentToolUseID
	it.ChildSessionId = meta.ChildSessionID
}

func toProtoRole(r runtime.Role) pb.Role {
	switch r {
	case runtime.RoleUser:
		return pb.Role_ROLE_USER
	case runtime.RoleAssistant:
		return pb.Role_ROLE_ASSISTANT
	case runtime.RoleSystem:
		return pb.Role_ROLE_SYSTEM
	default:
		return pb.Role_ROLE_UNSPECIFIED
	}
}

func toProtoToolKind(k runtime.ToolKind) pb.ToolKind {
	switch k {
	case runtime.ToolRead:
		return pb.ToolKind_TOOL_KIND_READ
	case runtime.ToolEdit:
		return pb.ToolKind_TOOL_KIND_EDIT
	case runtime.ToolRun:
		return pb.ToolKind_TOOL_KIND_RUN
	case runtime.ToolSearch:
		return pb.ToolKind_TOOL_KIND_SEARCH
	case runtime.ToolWeb:
		return pb.ToolKind_TOOL_KIND_WEB
	case runtime.ToolAgent:
		return pb.ToolKind_TOOL_KIND_AGENT
	case runtime.ToolTasks:
		return pb.ToolKind_TOOL_KIND_TASKS
	case runtime.ToolOther:
		return pb.ToolKind_TOOL_KIND_OTHER
	default:
		return pb.ToolKind_TOOL_KIND_UNSPECIFIED
	}
}

// toProtoAttachments lists the attachments the App can open. A transcript
// image that is only a path on the computer (Codex localImage) is shared
// into blobs the same way a live image is, so the App can fetch it. A path
// that cannot be shared is left out.
func toProtoAttachments(atts []runtime.Attachment, files FileStore) []*pb.Attachment {
	if len(atts) == 0 {
		return nil
	}
	out := make([]*pb.Attachment, 0, len(atts))
	for _, a := range atts {
		if a.BlobID == "" {
			if files == nil || a.Path == "" || !files.Fetchable(a.Path) {
				continue
			}
			shared, err := files.Share(a.Path)
			if err != nil || shared == nil || shared.GetBlobId() == "" {
				continue
			}
			out = append(out, shared)
			continue
		}
		out = append(out, &pb.Attachment{
			BlobId: a.BlobID,
			Name:   a.Name,
			Mime:   a.Mime,
			Size:   a.Size,
			Width:  a.Width,
			Height: a.Height,
		})
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func toProtoAPIError(e *runtime.APIError) *pb.ApiError {
	if e == nil {
		return nil
	}
	return &pb.ApiError{
		Kind:      e.Kind,
		Status:    e.Status,
		Temporary: e.Temporary,
		GaveUp:    e.GaveUp,
	}
}

func toProtoCompaction(c *runtime.Compaction) *pb.Compaction {
	if c == nil {
		return nil
	}
	return &pb.Compaction{
		Manual:       c.Manual,
		TokensBefore: c.TokensBefore,
		TokensAfter:  c.TokensAfter,
		DurationMs:   c.DurationMs,
		Error:        c.Error,
	}
}

func toProtoTodos(items []runtime.TodoItem) []*pb.TodoItem {
	out := make([]*pb.TodoItem, 0, len(items))
	for _, it := range items {
		st := pb.TodoStatus_TODO_STATUS_PENDING
		switch it.Status {
		case runtime.TodoInProgress:
			st = pb.TodoStatus_TODO_STATUS_IN_PROGRESS
		case runtime.TodoDone:
			st = pb.TodoStatus_TODO_STATUS_DONE
		}
		out = append(out, &pb.TodoItem{
			Id:     it.ID,
			Text:   it.Text,
			Status: st,
		})
	}
	return out
}

func toProtoQuotas(qs []runtime.Quota, now time.Time) []*pb.Quota {
	if len(qs) == 0 {
		return nil
	}
	out := make([]*pb.Quota, 0, len(qs))
	nowMs := now.UnixMilli()
	for _, q := range qs {
		pq := &pb.Quota{
			Agent:         q.Agent,
			WindowMinutes: q.WindowMinutes,
			UsedPercent:   q.UsedPercent,
			Plan:          q.Plan,
			Model:         q.Model,
			UpdatedAtMs:   nowMs,
		}
		if !q.ResetsAt.IsZero() {
			pq.ResetsAtMs = q.ResetsAt.UnixMilli()
		}
		out = append(out, pq)
	}
	return out
}

func toProtoMcpServers(ms []runtime.McpServerStatus) []*pb.McpServerStatus {
	if len(ms) == 0 {
		return nil
	}
	out := make([]*pb.McpServerStatus, 0, len(ms))
	for _, s := range ms {
		out = append(out, &pb.McpServerStatus{
			Name:   s.Name,
			Status: s.Status,
			Error:  s.Error,
		})
	}
	return out
}

func toProtoCloseReason(r runtime.InteractionCloseReason) pb.InteractionCloseReason {
	switch r {
	case runtime.IxResolved:
		return pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_RESOLVED
	case runtime.IxAnsweredLocally:
		return pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_ANSWERED_LOCALLY
	case runtime.IxExpired, runtime.IxCancelled:
		return pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_EXPIRED
	case runtime.IxSessionGone:
		return pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_SESSION_GONE
	default:
		return pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_EXPIRED
	}
}

func toProtoModelOption(m runtime.Model) *pb.ModelOption {
	label := m.Label
	if label == "" {
		label = m.ID
	}
	return &pb.ModelOption{
		Label:         label,
		Description:   m.Description,
		Current:       m.Current,
		Efforts:       append([]string(nil), m.Efforts...),
		Relaunch:      m.Relaunch,
		SupportsImage: m.SupportsImage,
		ContextWindow: m.ContextWindow,
	}
}

func toProtoCommandOption(c runtime.Command) *pb.CommandOption {
	return &pb.CommandOption{
		Name:        strings.TrimPrefix(c.Name, "/"),
		Description: c.Description,
		Kind:        c.Kind,
	}
}

func toProtoImportableSession(s runtime.NativeSession) *pb.ImportableSession {
	is := &pb.ImportableSession{
		Agent:    string(s.Ref.Agent),
		NativeId: s.Ref.NativeID,
		Title:    s.Title,
		Cwd:      s.Cwd,
		Model:    s.Model,
	}
	if !s.UpdatedAt.IsZero() {
		is.UpdatedAtMs = s.UpdatedAt.UnixMilli()
	}
	return is
}

// buildSessionMeta translates SessionMetaEvent into proto SessionMeta,
// preserving Codex's legacy "<approval>:<sandbox>" permission_mode format
// while also populating the dedicated sandbox_mode field.
func buildSessionMeta(ev runtime.SessionMetaEvent, now time.Time) *pb.SessionMeta {
	pm := ev.PermissionMode
	if pm != "" && ev.SandboxMode != "" && !strings.Contains(pm, ":") {
		pm = pm + ":" + ev.SandboxMode
	}
	m := &pb.SessionMeta{
		Model:          ev.Model,
		Effort:         ev.Effort,
		PermissionMode: pm,
		SandboxMode:    ev.SandboxMode,
		ContextTokens:  ev.ContextTokens,
		ContextWindow:  ev.ContextWindow,
		CostUsd:        ev.CostUSDDelta,
		Efforts:        append([]string(nil), ev.Efforts...),
		Quotas:         toProtoQuotas(ev.Quotas, now),
		McpServers:     toProtoMcpServers(ev.McpServers),
	}
	if ev.Compacting != nil {
		m.Compacting = *ev.Compacting
		m.HasCompacting = true
	}
	if ev.StatusUncertain != nil {
		m.StatusUncertain = *ev.StatusUncertain
		m.HasStatusUncertain = true
	}
	if m.Model == "" && m.Effort == "" && m.PermissionMode == "" && m.SandboxMode == "" &&
		m.ContextTokens == 0 && m.ContextWindow == 0 && m.CostUsd == 0 &&
		len(m.Efforts) == 0 && len(m.Quotas) == 0 && len(m.McpServers) == 0 &&
		!m.HasCompacting && !m.HasStatusUncertain {
		return nil
	}
	return m
}

func buildUsageMeta(u *runtime.TurnUsage) *pb.SessionMeta {
	if u == nil {
		return nil
	}
	if u.ContextTokens == 0 && u.ContextWindow == 0 && u.CostUSD == 0 {
		return nil
	}
	return &pb.SessionMeta{
		ContextTokens: u.ContextTokens,
		ContextWindow: u.ContextWindow,
		CostUsd:       u.CostUSD,
	}
}

// translateTurnStarted maps TurnStartedEvent to the turn-opening proto Item.
func translateTurnStarted(ev runtime.TurnStartedEvent, files FileStore, now time.Time) *pb.Item {
	it := &pb.Item{
		TurnStart:   true,
		ClientMsgId: ev.ClientMsgID,
	}
	applyEventMeta(it, ev.EventMeta, now)
	switch ev.Trigger {
	case runtime.TriggerScheduled, runtime.TriggerBackgroundWake, runtime.TriggerContinuation:
		it.Kind = pb.ItemKind_ITEM_KIND_NOTICE
		it.Role = pb.Role_ROLE_SYSTEM
		if ev.Trigger != runtime.TriggerContinuation {
			it.NoticeKind = "wakeup"
		}
		it.TaskId = ev.TriggerTaskID
		text, full := truncateUTF8(ev.Prompt, maxText)
		it.Text, it.FullSize = text, full
	default:
		it.Kind = pb.ItemKind_ITEM_KIND_TEXT
		it.Role = pb.Role_ROLE_USER
		text, full := truncateUTF8(visibleTurnPrompt(ev), maxText)
		it.Text, it.FullSize = text, full
		it.Attachments = toProtoAttachments(ev.Attachments, files)
	}
	return it
}

func visibleTurnPrompt(ev runtime.TurnStartedEvent) string {
	prompt := visibleUserPrompt(ev.Prompt)
	if ev.Trigger == runtime.TriggerCompaction && strings.TrimSpace(prompt) == "" {
		return "/compact"
	}
	return prompt
}

// promptEcho is the prompt a user turn opened with, until the agent's own
// copy of it arrives. Codex, Pi and the ACP agents echo the prompt as the
// turn's first user message; the turn's start item already shows it, so the
// copy would show the same words twice.
type promptEcho struct {
	turnID, clientMsgID, text string
}

// newPromptEcho is the echo to wait for after ev; nil when ev shows no
// prompt (translateTurnStarted).
func newPromptEcho(ev runtime.TurnStartedEvent) *promptEcho {
	switch ev.Trigger {
	case runtime.TriggerScheduled, runtime.TriggerBackgroundWake, runtime.TriggerContinuation:
		return nil
	}
	if ev.Prompt == "" && ev.ClientMsgID == "" {
		return nil
	}
	return &promptEcho{turnID: ev.TurnID, clientMsgID: ev.ClientMsgID, text: visibleTurnPrompt(ev)}
}

// swallows reports whether m is the agent's copy of the prompt: the turn's
// user message, not an interjection, with the prompt's ClientMsgID (Pi
// expands templates, so the words may differ) or, without ids, its words
// after attachment placeholders are stripped, or a Pi template expansion
// whose known prefix ends in ". " and whose arguments are the prompt's
// rest. A subagent's message (a Claude sidechain, a Codex or Grok child)
// is never the echo, even with the prompt's words.
func (p *promptEcho) swallows(m runtime.MessageEvent) bool {
	if p == nil || m.Role != runtime.RoleUser || m.Interjection {
		return false
	}
	if m.ParentToolUseID != "" || m.ChildSessionID != "" {
		return false
	}
	if m.TurnID != "" && p.turnID != "" && m.TurnID != p.turnID {
		return false
	}
	if p.clientMsgID != "" && m.ClientMsgID != "" {
		return m.ClientMsgID == p.clientMsgID
	}
	return echoTextMatch(p.text, visibleUserPrompt(m.Text))
}

var imagePlaceholder = regexp.MustCompile(`\[Image #\d+]`)

func normalizeEchoText(s string) string {
	return strings.Join(strings.Fields(imagePlaceholder.ReplaceAllString(s, "")), " ")
}

func echoTextMatch(prompt, echo string) bool {
	p, e := strings.TrimSpace(prompt), strings.TrimSpace(echo)
	if p == e {
		return true
	}
	np, ne := normalizeEchoText(p), normalizeEchoText(e)
	if np == ne && (np != "" || imagePlaceholder.MatchString(p) || imagePlaceholder.MatchString(e)) {
		return true
	}
	return piTemplateMatch(p, e)
}

// piTemplateMatch reports a Pi prompt-template expansion: "/cmd args" echoed
// as a one-line prose prefix that ends ". " plus the same args.
func piTemplateMatch(prompt, echo string) bool {
	cmd, rest, ok := strings.Cut(prompt, " ")
	if !ok || !strings.HasPrefix(cmd, "/") || rest == "" {
		return false
	}
	if !strings.HasSuffix(echo, rest) {
		return false
	}
	prefix := strings.TrimSuffix(echo, rest)
	return strings.HasSuffix(prefix, ". ") && !strings.Contains(prefix, "\n")
}

// echoGate drops the agent's copy of the prompt. earlyOK is set for ACP
// flavours whose runner can emit the user message before TurnStarted;
// others never buffer (Claude's out-of-turn user lines are real messages).
type echoGate struct {
	echo    *promptEcho
	early   *runtime.MessageEvent
	earlyOK bool
}

func buffersEarlyUserEcho(kind runtime.Kind) bool {
	switch kind {
	case runtime.KindGrok, runtime.KindAgy:
		return true
	}
	return kind == runtime.Kind("acp")
}

func newEchoGate(kind runtime.Kind) echoGate {
	return echoGate{earlyOK: buffersEarlyUserEcho(kind)}
}

func sessionKind(s *rtSession) runtime.Kind {
	if s == nil {
		return ""
	}
	return s.ref.Agent
}

func couldBePromptEcho(m runtime.MessageEvent) bool {
	return m.Role == runtime.RoleUser && !m.Interjection && m.ParentToolUseID == "" && m.ChildSessionID == ""
}

func (g *echoGate) start(ev runtime.TurnStartedEvent) (leftover *runtime.MessageEvent) {
	g.echo = newPromptEcho(ev)
	if g.early == nil {
		return nil
	}
	m := g.early
	g.early = nil
	if g.echo.swallows(*m) {
		g.echo = nil
		return nil
	}
	return m
}

func (g *echoGate) message(m runtime.MessageEvent) (drop bool, leftover *runtime.MessageEvent) {
	if g.echo.swallows(m) {
		g.echo = nil
		return true, nil
	}
	if g.earlyOK && g.echo == nil && m.TurnID == "" && couldBePromptEcho(m) {
		leftover = g.takeEarly()
		cp := m
		g.early = &cp
		return true, leftover
	}
	// Any other message (the reply, an interjection) goes after the held one.
	return false, g.takeEarly()
}

func (g *echoGate) takeEarly() *runtime.MessageEvent {
	m := g.early
	g.early = nil
	return m
}

func (g *echoGate) end() (leftover *runtime.MessageEvent) {
	g.echo = nil
	return g.takeEarly()
}

// translateTurnEnded maps TurnEndedEvent to the turn-closing proto Item.
func translateTurnEnded(ev runtime.TurnEndedEvent, now time.Time) *pb.Item {
	it := &pb.Item{
		TurnEnd: true,
	}
	applyEventMeta(it, ev.EventMeta, now)
	switch ev.Status {
	case runtime.TurnInterrupted, runtime.TurnCancelled:
		it.Kind = pb.ItemKind_ITEM_KIND_NOTICE
		it.Role = pb.Role_ROLE_SYSTEM
		it.NoticeKind = "interrupted"
	case runtime.TurnFailed:
		it.Kind = pb.ItemKind_ITEM_KIND_NOTICE
		it.Role = pb.Role_ROLE_SYSTEM
		it.NoticeKind = "error"
		it.Text = "这一轮出错了"
		it.IsError = true
		if ev.Error != nil {
			it.NoticeKind = "api_error"
			it.ApiError = toProtoAPIError(ev.Error)
			text, full := truncateUTF8(ev.Error.Message, maxText)
			it.Text, it.FullSize = text, full
		}
	default:
		it.Kind = pb.ItemKind_ITEM_KIND_MARKER
	}
	return it
}

// translateCanonicalItem translates item-producing runtime.Events into proto Items.
// Returns nil when an event emits no item (e.g. empty ThinkingEvent or non-visible RawEvent).
func translateCanonicalItem(ev runtime.Event, files FileStore, now time.Time) *pb.Item {
	switch e := ev.(type) {
	case runtime.MessageEvent:
		if e.Role == runtime.RoleSystem {
			return nil
		}
		if e.Role == runtime.RoleUser && e.ParentToolUseID == "" && e.ChildSessionID == "" {
			e.Text = visibleUserPrompt(e.Text)
		}
		text, full := truncateUTF8(e.Text, maxText)
		it := &pb.Item{
			Kind:        pb.ItemKind_ITEM_KIND_TEXT,
			Role:        toProtoRole(e.Role),
			Text:        text,
			FullSize:    full,
			Attachments: toProtoAttachments(e.Attachments, files),
			ClientMsgId: e.ClientMsgID,
			Queued:      e.Interjection,
		}
		applyEventMeta(it, e.EventMeta, now)
		return it

	case runtime.ThinkingEvent:
		if strings.TrimSpace(e.Text) == "" {
			return nil
		}
		text, full := truncateUTF8(e.Text, maxText)
		it := &pb.Item{
			Kind:     pb.ItemKind_ITEM_KIND_THINKING,
			Role:     pb.Role_ROLE_ASSISTANT,
			Text:     text,
			FullSize: full,
		}
		applyEventMeta(it, e.EventMeta, now)
		return it

	case runtime.ImageEvent:
		it := &pb.Item{
			Kind:      pb.ItemKind_ITEM_KIND_IMAGE,
			Role:      toProtoRole(e.Role),
			ToolUseId: e.ToolUseID,
			Image: &pb.Image{
				Mime:   e.Mime,
				BlobId: e.BlobID,
				Width:  e.Width,
				Height: e.Height,
				Size:   e.Size,
			},
		}
		applyEventMeta(it, e.EventMeta, now)
		return it

	case runtime.ToolStartedEvent:
		inLimit := maxToolText
		if e.ToolKind == runtime.ToolTasks {
			inLimit = maxTodoInput
		}
		input, full := truncateUTF8(e.InputJSON, inLimit)
		it := &pb.Item{
			Kind:         pb.ItemKind_ITEM_KIND_TOOL_USE,
			Role:         pb.Role_ROLE_ASSISTANT,
			ToolUseId:    e.ToolUseID,
			ToolName:     e.ToolName,
			ToolKind:     toProtoToolKind(e.ToolKind),
			ToolSummary:  e.Summary,
			ToolInput:    input,
			FullSize:     full,
			FilePath:     e.FilePath,
			LinesAdded:   e.LinesAdded,
			LinesRemoved: e.LinesRemoved,
			Diff:         truncateDiff(e.Diff),
		}
		applyEventMeta(it, e.EventMeta, now)
		return it

	case runtime.ToolUpdatedEvent:
		it := &pb.Item{
			Kind:         pb.ItemKind_ITEM_KIND_TOOL_USE,
			Role:         pb.Role_ROLE_ASSISTANT,
			ToolUseId:    e.ToolUseID,
			ToolKind:     toProtoToolKind(e.ToolKind),
			ToolSummary:  e.Summary,
			FilePath:     e.FilePath,
			LinesAdded:   e.LinesAdded,
			LinesRemoved: e.LinesRemoved,
			Diff:         truncateDiff(e.Diff),
		}
		applyEventMeta(it, e.EventMeta, now)
		return it

	case runtime.ToolCompletedEvent:
		limit := maxToolText
		if e.SubagentReport {
			limit = maxText
		}
		out, full := truncateUTF8(e.Output, limit)
		it := &pb.Item{
			Kind:         pb.ItemKind_ITEM_KIND_TOOL_RESULT,
			Role:         pb.Role_ROLE_ASSISTANT,
			ToolUseId:    e.ToolUseID,
			Text:         out,
			FullSize:     full,
			IsError:      e.IsError,
			Attachments:  toProtoAttachments(e.Attachments, files),
			FilePath:     e.FilePath,
			LinesAdded:   e.LinesAdded,
			LinesRemoved: e.LinesRemoved,
			Diff:         truncateDiff(e.Diff),
		}
		applyEventMeta(it, e.EventMeta, now)
		if files != nil && strings.Contains(e.Output, "bonfire-share:") {
			// Scan full output before truncation so share marks at the end are never missed.
			probe := &pb.Item{Kind: pb.ItemKind_ITEM_KIND_TOOL_RESULT, Text: e.Output}
			files.Annotate([]*pb.Item{probe})
			if len(probe.Attachments) > 0 {
				it.Attachments = mergeAttachments(it.Attachments, probe.Attachments)
			}
		}
		return it

	case runtime.NoticeEvent:
		text, full := truncateUTF8(e.Text, maxText)
		it := &pb.Item{
			Kind:       pb.ItemKind_ITEM_KIND_NOTICE,
			Role:       pb.Role_ROLE_SYSTEM,
			NoticeKind: e.NoticeKind,
			Text:       text,
			FullSize:   full,
			IsError:    e.IsError,
			Compaction: toProtoCompaction(e.Compaction),
			ApiError:   toProtoAPIError(e.APIError),
			ToolUseId:  e.ToolUseID,
		}
		applyEventMeta(it, e.EventMeta, now)
		return it

	case runtime.QueueEvent:
		noticeKind := "queue_take"
		if e.State == runtime.QueueQueued {
			noticeKind = "queue_add"
		}
		it := &pb.Item{
			Kind:        pb.ItemKind_ITEM_KIND_MARKER,
			NoticeKind:  noticeKind,
			Text:        visibleUserPrompt(e.Text),
			ClientMsgId: e.ClientMsgID,
		}
		applyEventMeta(it, e.EventMeta, now)
		return it

	case runtime.BackgroundTaskEvent:
		t := e.Task
		detail := backgroundTaskProto(t)
		id := t.ToolUseID
		if id == "" {
			id = t.TaskID
		}
		if t.State == "running" {
			it := &pb.Item{
				Kind:           pb.ItemKind_ITEM_KIND_MARKER,
				NoticeKind:     "background_start",
				ToolUseId:      id,
				TaskId:         t.TaskID,
				ToolName:       string(t.Kind),
				Text:           detail.Description,
				BackgroundTask: detail,
			}
			applyEventMeta(it, e.EventMeta, now)
			return it
		}
		kind := pb.ItemKind_ITEM_KIND_MARKER
		if e.NotifyInConversation {
			kind = pb.ItemKind_ITEM_KIND_NOTICE
		}
		summary := t.Summary
		if summary == "" {
			summary = fmt.Sprintf("Background %s %s (%s)", t.Kind, t.Description, t.State)
		}
		text, full := truncateUTF8(summary, maxText)
		it := &pb.Item{
			Kind:           kind,
			Role:           pb.Role_ROLE_SYSTEM,
			NoticeKind:     "task_notification",
			ToolUseId:      id,
			TaskId:         t.TaskID,
			TaskEnded:      true,
			Text:           text,
			FullSize:       full,
			IsError:        t.IsError || t.State == "failed",
			BackgroundTask: detail,
		}
		applyEventMeta(it, e.EventMeta, now)
		return it

	case runtime.RawEvent:
		if !e.Visible {
			return nil
		}
		rawJSON, rawFull := truncateUTF8(string(e.Payload), maxRawJSON)
		display, dispFull := truncateUTF8(e.Summary, maxText)
		fullSize := e.FullSize
		if rawFull > fullSize {
			fullSize = rawFull
		}
		if dispFull > fullSize {
			fullSize = dispFull
		}
		it := &pb.Item{
			Kind:       pb.ItemKind_ITEM_KIND_NOTICE,
			Role:       pb.Role_ROLE_SYSTEM,
			NoticeKind: "raw:" + e.RawType,
			Text:       display,
			FullSize:   fullSize,
			RawType:    e.RawType,
			RawJson:    rawJSON,
		}
		applyEventMeta(it, e.EventMeta, now)
		return it
	}
	return nil
}

func mergeAttachments(base, extra []*pb.Attachment) []*pb.Attachment {
	seen := make(map[string]bool, len(base))
	for _, a := range base {
		seen[a.GetBlobId()+"/"+a.GetName()] = true
	}
	out := append([]*pb.Attachment(nil), base...)
	for _, a := range extra {
		k := a.GetBlobId() + "/" + a.GetName()
		if !seen[k] {
			seen[k] = true
			out = append(out, a)
		}
	}
	return out
}

// toolItemFilter keeps the last wire metadata for open calls, independent
// of the replay buffer (whose acknowledged items are evicted).
type toolItemFilter map[string]*pb.Item

func (f *toolItemFilter) filter(items []*pb.Item) []*pb.Item {
	var dropped bool
	out := items[:0]
	for _, it := range items {
		if it.TurnStart || it.TurnEnd || it.NoticeKind == "branch" {
			clear(*f)
		}
		if id := it.ToolUseId; id != "" {
			switch it.Kind {
			case pb.ItemKind_ITEM_KIND_TOOL_USE:
				if prev := (*f)[id]; prev != nil {
					next := protocol.MergeToolItem(prev, it)
					if next == prev {
						dropped = true
						continue
					}
					(*f)[id] = next
				} else if len(*f) < maxBufferedItems {
					if *f == nil {
						*f = make(toolItemFilter)
					}
					(*f)[id] = protocol.MergeToolItem(&pb.Item{}, it)
				}
			case pb.ItemKind_ITEM_KIND_TOOL_RESULT:
				delete(*f, id)
			}
		}
		out = append(out, it)
	}
	if dropped {
		clear(items[len(out):])
	}
	return out
}

// buildPendingInteraction translates InteractionOpenedEvent into a proto
// Interaction (with Via = INTERACTION_VIA_RUNTIME and dual new/legacy
// permission fields) plus the reverse lookup state needed to resolve it.
func buildPendingInteraction(envID, sessionID string, ev runtime.InteractionOpenedEvent, now time.Time) *pendingInteraction {
	ix := &pb.Interaction{
		Id:          ev.ID,
		Session:     &pb.SessionRef{EnvId: envID, SessionId: sessionID},
		Via:         pb.InteractionVia_INTERACTION_VIA_RUNTIME,
		State:       pb.InteractionState_INTERACTION_STATE_PENDING,
		CreatedAtMs: tsMillis(ev.Meta().At, now),
		Title:       ev.Title,
	}
	if ev.ExpiresAt != nil && !ev.ExpiresAt.IsZero() {
		ix.ExpiresAtMs = ev.ExpiresAt.UnixMilli()
	}

	pi := &pendingInteraction{
		id:              ev.ID,
		sessionID:       sessionID,
		kind:            ev.Kind,
		survivesTurnEnd: ev.SurvivesTurnEnd,
		state:           ixPending,
		proto:           ix,
		sourceEvent:     ev,
	}
	if ev.ExpiresAt != nil && !ev.ExpiresAt.IsZero() {
		t := *ev.ExpiresAt
		pi.expiresAt = &t
	}

	switch ev.Kind {
	case runtime.InteractionPermission:
		pr := ev.Permission
		if pr == nil {
			pr = &runtime.PermissionReq{}
		}
		pbPerm := &pb.PermissionRequest{
			ToolName:           pr.ToolName,
			Summary:            pr.Summary,
			Input:              pr.Input,
			Reason:             pr.Reason,
			AllowRejectMessage: pr.AllowRejectMessage,
			Destructive:        pr.Destructive,
			DestructiveReason:  pr.DestructiveReason,
		}
		pi.optionIDs = make(map[string]bool, len(pr.Options))
		pi.allowByScope = make(map[pb.PermissionScope]string)
		seenScopes := map[pb.PermissionScope]bool{}
		addScope := func(sc pb.PermissionScope) {
			if !seenScopes[sc] {
				seenScopes[sc] = true
				pbPerm.Scopes = append(pbPerm.Scopes, sc)
			}
		}
		var denyOnce, denyAlways, cancelID string
		for _, opt := range pr.Options {
			pi.optionIDs[opt.ID] = true
			pbPerm.Options = append(pbPerm.Options, &pb.PermissionOption{
				Id:          opt.ID,
				Label:       opt.Label,
				Kind:        string(opt.Kind),
				ScopeNote:   opt.ScopeNote,
				Destructive: opt.Destructive,
			})
			switch opt.Kind {
			case runtime.PermAllowOnce:
				addScope(pb.PermissionScope_PERMISSION_SCOPE_ONCE)
				if _, exists := pi.allowByScope[pb.PermissionScope_PERMISSION_SCOPE_ONCE]; !exists {
					pi.allowByScope[pb.PermissionScope_PERMISSION_SCOPE_ONCE] = opt.ID
				}
			case runtime.PermAllowSession:
				addScope(pb.PermissionScope_PERMISSION_SCOPE_SESSION)
				if _, exists := pi.allowByScope[pb.PermissionScope_PERMISSION_SCOPE_SESSION]; !exists {
					pi.allowByScope[pb.PermissionScope_PERMISSION_SCOPE_SESSION] = opt.ID
				}
				pbPerm.Grants = append(pbPerm.Grants, &pb.PermissionGrant{
					Scope:      pb.PermissionScope_PERMISSION_SCOPE_SESSION,
					Note:       opt.ScopeNote,
					AgentLabel: opt.Label,
					OptionId:   opt.ID,
				})
			case runtime.PermAllowAlways:
				addScope(pb.PermissionScope_PERMISSION_SCOPE_ALWAYS)
				if _, exists := pi.allowByScope[pb.PermissionScope_PERMISSION_SCOPE_ALWAYS]; !exists {
					pi.allowByScope[pb.PermissionScope_PERMISSION_SCOPE_ALWAYS] = opt.ID
				}
				pbPerm.Grants = append(pbPerm.Grants, &pb.PermissionGrant{
					Scope:      pb.PermissionScope_PERMISSION_SCOPE_ALWAYS,
					Note:       opt.ScopeNote,
					AgentLabel: opt.Label,
					OptionId:   opt.ID,
				})
			case runtime.PermDenyOnce:
				if denyOnce == "" {
					denyOnce = opt.ID
				}
			case runtime.PermDenyAlways:
				if denyAlways == "" {
					denyAlways = opt.ID
				}
			case runtime.PermCancel:
				if cancelID == "" {
					cancelID = opt.ID
				}
			}
		}
		// A plain deny is for this request: deny_always would leave a rule
		// behind, so it is the last choice.
		switch {
		case denyOnce != "":
			pi.denyOptionID = denyOnce
		case cancelID != "":
			pi.denyOptionID = cancelID
		case denyAlways != "":
			pi.denyOptionID = denyAlways
		}
		// Request-level: Claude and Codex never mark options destructive, and
		// a client must not need every option to know (docs/protocol.md §7.1).
		danger.Fill(pbPerm, pr.ToolKind)
		ix.Content = &pb.Interaction_Permission{Permission: pbPerm}

	case runtime.InteractionQuestion:
		pi.questions = append([]runtime.Question(nil), ev.Questions...)
		qs := make([]*pb.Question, 0, len(ev.Questions))
		for _, q := range ev.Questions {
			opts := make([]*pb.QuestionOption, 0, len(q.Options))
			for _, o := range q.Options {
				opts = append(opts, &pb.QuestionOption{
					Label:       o.Label,
					Description: o.Description,
					Preview:     o.Preview,
					Value:       o.Value,
				})
			}
			qs = append(qs, &pb.Question{
				Id:          q.ID,
				Header:      q.Header,
				Question:    q.Question,
				MultiSelect: q.MultiSelect,
				AllowCustom: q.AllowCustom,
				IsSecret:    q.IsSecret,
				Options:     opts,
			})
		}
		ix.Content = &pb.Interaction_Question{Question: &pb.Questions{Questions: qs}}

	case runtime.InteractionForm:
		fr := ev.Form
		if fr == nil {
			fr = &runtime.FormReq{}
		}
		ix.Content = &pb.Interaction_Form{Form: &pb.FormRequest{
			Title:      fr.Title,
			Message:    fr.Message,
			SchemaJson: string(fr.RequestedSchema),
		}}

	case runtime.InteractionPlan:
		pl := ev.Plan
		if pl == nil {
			pl = &runtime.PlanReview{}
		}
		ix.Content = &pb.Interaction_Plan{Plan: &pb.PlanReview{
			PlanMarkdown:    pl.Markdown,
			PlanFilePath:    pl.PlanFilePath,
			AllowModeSwitch: pl.AllowModeSwitch,
			AllowedModes:    append([]string(nil), pl.AllowedModes...),
		}}

	case runtime.InteractionDialog:
		dl := ev.Dialog
		if dl == nil {
			dl = &runtime.DialogReq{}
		}
		opts := make([]*pb.DialogOption, 0, len(dl.Options))
		for _, o := range dl.Options {
			opts = append(opts, &pb.DialogOption{
				Key:    o.Key,
				Label:  o.Label,
				Detail: o.Detail,
				Kind:   o.Kind,
			})
		}
		ix.Content = &pb.Interaction_Dialog{Dialog: &pb.Dialog{
			Header:      dl.Header,
			Question:    dl.Question,
			Detail:      dl.Detail,
			Options:     opts,
			Rev:         dl.Rev,
			Secret:      dl.Secret,
			DialogKind:  dl.DialogKind,
			Prefill:     dl.Prefill,
			Placeholder: dl.Placeholder,
		}}
	}

	return pi
}

// narrowestAllow returns the allow option for scope, else for a narrower
// scope (session, then once), else "": never one that grants more than
// the user chose.
func narrowestAllow(byScope map[pb.PermissionScope]string, scope pb.PermissionScope) string {
	order := []pb.PermissionScope{
		pb.PermissionScope_PERMISSION_SCOPE_ALWAYS,
		pb.PermissionScope_PERMISSION_SCOPE_SESSION,
		pb.PermissionScope_PERMISSION_SCOPE_ONCE,
	}
	i := slices.Index(order, scope)
	if i < 0 {
		return ""
	}
	for _, sc := range order[i:] {
		if id, ok := byScope[sc]; ok {
			return id
		}
	}
	return ""
}

// toRuntimeResolution translates a proto Resolution into a runtime.Resolution,
// including reverse-mapping legacy PermissionDecision{Allow, Scope} to the
// exact native OptionID.
func (pi *pendingInteraction) toRuntimeResolution(r *pb.Resolution) (runtime.Resolution, error) {
	if r == nil {
		return runtime.Resolution{}, protocol.Errorf(protocol.CodeInvalid, "缺少回复内容")
	}
	if r.GetHandBack() != nil {
		return runtime.Resolution{}, protocol.Errorf(protocol.CodeUnsupported, "当前会话没有终端，无法交回终端处理")
	}
	if r.GetCancel() {
		// The user closed the card without answering: the adapter maps it to
		// the agent's own cancel or refuses (resolveInteraction words that).
		// Cancel carries no answer (runtime.Resolution.CheckCancel).
		if r.GetDecision() != nil {
			return runtime.Resolution{}, protocol.Errorf(protocol.CodeInvalid, msgCancelWithAnswer)
		}
		return runtime.Resolution{Kind: pi.kind, Cancel: true}, nil
	}

	switch pi.kind {
	case runtime.InteractionPermission:
		d := r.GetPermission()
		if d == nil {
			return runtime.Resolution{}, protocol.Errorf(protocol.CodeInvalid, "缺少权限选择结果")
		}
		// What cannot be undone is allowed once at most (docs/protocol.md §7.1).
		if p := pi.proto.GetPermission(); danger.Of(p) && danger.WiderThanOnce(p, d) {
			return runtime.Resolution{}, protocol.Errorf(protocol.CodeInvalid, danger.OnlyOnce)
		}
		optID := d.GetOptionId()
		if optID != "" {
			if len(pi.optionIDs) > 0 && !pi.optionIDs[optID] {
				return runtime.Resolution{}, protocol.Errorf(protocol.CodeInvalid, "无效的权限选项")
			}
		} else {
			if d.GetAllow() {
				scope := d.GetScope()
				if scope == pb.PermissionScope_PERMISSION_SCOPE_UNSPECIFIED {
					scope = pb.PermissionScope_PERMISSION_SCOPE_ONCE
				}
				// The scope asked for, else a narrower one; never a wider
				// one: "allow once" must not become a rule the agent keeps
				// (a card offering only allow_always is answered with that
				// option's id, or not at all).
				optID = narrowestAllow(pi.allowByScope, scope)
				if optID == "" && len(pi.allowByScope) > 0 {
					// Only wider grants are on offer: say so, the client
					// can show them (grants[].option_id).
					return runtime.Resolution{}, protocol.Errorf(protocol.CodeInvalid, "这个请求不能只允许这一次，只能选更长久的允许；打开会话看 agent 给的选项")
				}
			} else {
				optID = pi.denyOptionID
			}
			if optID == "" {
				return runtime.Resolution{}, protocol.Errorf(protocol.CodeInvalid, "找不到对应的权限选项")
			}
		}
		return runtime.Resolution{
			Kind: runtime.InteractionPermission,
			Permission: &runtime.PermissionDecision{
				OptionID: optID,
				Message:  d.GetMessage(),
			},
		}, nil

	case runtime.InteractionQuestion:
		ans := r.GetAnswers()
		if ans == nil {
			return runtime.Resolution{}, protocol.Errorf(protocol.CodeInvalid, "缺少问题回答")
		}
		out := make([]runtime.QuestionAnswer, 0, len(ans.GetAnswers()))
		for _, a := range ans.GetAnswers() {
			qa := runtime.QuestionAnswer{
				QuestionID: a.GetQuestionId(),
				Question:   a.GetQuestion(),
				Selected:   append([]string(nil), a.GetSelected()...),
				Text:       a.GetText(),
			}
			// Fill missing QuestionID or Question from the original card when possible.
			if qa.QuestionID == "" || qa.Question == "" {
				for _, q := range pi.questions {
					if (qa.QuestionID != "" && q.ID == qa.QuestionID) || (qa.Question != "" && q.Question == qa.Question) {
						if qa.QuestionID == "" {
							qa.QuestionID = q.ID
						}
						if qa.Question == "" {
							qa.Question = q.Question
						}
						break
					}
				}
			}
			out = append(out, qa)
		}
		return runtime.Resolution{
			Kind:    runtime.InteractionQuestion,
			Answers: out,
		}, nil

	case runtime.InteractionForm:
		fd := r.GetForm()
		if fd == nil {
			return runtime.Resolution{}, protocol.Errorf(protocol.CodeInvalid, "缺少表单提交结果")
		}
		action := runtime.FormAction(fd.GetAction())
		switch action {
		case runtime.FormAccept, runtime.FormDecline, runtime.FormCancel:
		default:
			return runtime.Resolution{}, protocol.Errorf(protocol.CodeInvalid, "无效的表单操作")
		}
		var content map[string]any
		if action == runtime.FormAccept && strings.TrimSpace(fd.GetContentJson()) != "" {
			if err := json.Unmarshal([]byte(fd.GetContentJson()), &content); err != nil {
				return runtime.Resolution{}, protocol.Errorf(protocol.CodeInvalid, "表单内容格式不正确")
			}
		}
		return runtime.Resolution{
			Kind: runtime.InteractionForm,
			Form: &runtime.FormDecision{
				Action:  action,
				Content: content,
			},
		}, nil

	case runtime.InteractionPlan:
		pd := r.GetPlan()
		if pd == nil {
			return runtime.Resolution{}, protocol.Errorf(protocol.CodeInvalid, "缺少计划审批结果")
		}
		action := runtime.PlanAction(pd.GetAction())
		if action == "" {
			if pd.GetApprove() {
				action = runtime.PlanApprove
			} else {
				action = runtime.PlanRevise
			}
		}
		switch action {
		case runtime.PlanApprove, runtime.PlanRevise, runtime.PlanAbandon:
		default:
			return runtime.Resolution{}, protocol.Errorf(protocol.CodeInvalid, "无效的计划操作")
		}
		return runtime.Resolution{
			Kind: runtime.InteractionPlan,
			Plan: &runtime.PlanDecision{
				Action:   action,
				Mode:     planModeString(pd.GetMode()),
				Feedback: pd.GetFeedback(),
			},
		}, nil

	case runtime.InteractionDialog:
		dc := r.GetDialog()
		if dc == nil {
			return runtime.Resolution{}, protocol.Errorf(protocol.CodeInvalid, "缺少对话框选择结果")
		}
		dd := &runtime.DialogDecision{
			OptionKey: dc.GetOptionKey(),
			Text:      dc.GetText(),
			Cancelled: dc.GetCancelled(),
			Rev:       dc.GetRev(),
		}
		if dc.GetHasConfirmed() {
			v := dc.GetConfirmed()
			dd.Confirmed = &v
		}
		return runtime.Resolution{
			Kind:   runtime.InteractionDialog,
			Dialog: dd,
		}, nil

	default:
		return runtime.Resolution{}, protocol.Errorf(protocol.CodeUnsupported, "不支持这种交互类型")
	}
}

func planModeString(m pb.PlanMode) string {
	switch m {
	case pb.PlanMode_PLAN_MODE_AUTO:
		return "auto"
	case pb.PlanMode_PLAN_MODE_ACCEPT_EDITS:
		return "acceptEdits"
	case pb.PlanMode_PLAN_MODE_DEFAULT:
		return "default"
	case pb.PlanMode_PLAN_MODE_BYPASS:
		return "bypassPermissions"
	default:
		return ""
	}
}

func refused(r pb.Refusal, msg string) error {
	return &protocol.Error{Msg: &pb.Error{
		Code:    protocol.CodeRefused,
		Message: msg,
		Detail: &pb.Error_Refusal{Refusal: &pb.SendRefusal{
			Refusal:  r,
			Delivery: pb.Delivery_DELIVERY_NONE,
		}},
	}}
}

// deliveryUnknownError builds the protocol §8.1 uncertain-delivery refusal
// (InFlight + DELIVERY_UNKNOWN) so both hub and daemon cache it under
// client_msg_id and clients warn the user without auto-retrying.
func deliveryUnknownError(msg string) error {
	return &protocol.Error{Msg: &pb.Error{
		Code:     protocol.CodeRefused,
		Message:  msg,
		InFlight: true,
		Detail: &pb.Error_Refusal{Refusal: &pb.SendRefusal{
			Delivery: pb.Delivery_DELIVERY_UNKNOWN,
		}},
	}}
}

// mapRuntimeError converts runtime sentinel errors into concise Chinese
// protocol wire errors. Unrecognized errors are logged locally and mapped to a
// generic Chinese message so adapter prefixes, raw stderr, env values, or local
// paths never reach the App.
func mapRuntimeError(err error) error {
	return mapRuntimeErrorLog(slog.Default(), err)
}

func mapRuntimeErrorLog(log *slog.Logger, err error) error {
	if err == nil {
		return nil
	}
	var pe *protocol.Error
	if errors.As(err, &pe) {
		return err
	}
	if log == nil {
		log = slog.Default()
	}
	switch {
	case errors.Is(err, ErrHolderBinaryMissing):
		return protocol.Errorf(protocol.CodeInternal, "%s", ErrHolderBinaryMissing.Error())
	case errors.Is(err, errHolderSpawnFailed):
		return protocol.Errorf(protocol.CodeInternal, "启动会话进程失败，请稍后重试")
	case errors.Is(err, runtime.ErrUnsupported):
		return protocol.Errorf(protocol.CodeUnsupported, "当前会话不支持这个操作")
	case errors.Is(err, runtime.ErrNotFound):
		return protocol.Errorf(protocol.CodeNotFound, "找不到对应的内容")
	case errors.Is(err, runtime.ErrInteractionExpired):
		return protocol.Errorf(protocol.CodeExpired, "这个请求已过期或已处理")
	case errors.Is(err, runtime.ErrInvalidOption):
		return protocol.Errorf(protocol.CodeInvalid, "选项参数无效")
	case errors.Is(err, runtime.ErrInvalidAttachment):
		return protocol.Errorf(protocol.CodeInvalid, "附件格式或大小不受支持")
	case errors.Is(err, runtime.ErrSessionInUse):
		return refused(pb.Refusal_REFUSAL_OPEN_ELSEWHERE, "这个会话已在其他地方打开")
	case errors.Is(err, runtime.ErrTurnBusy):
		return refused(pb.Refusal_REFUSAL_BUSY, "agent 正在工作，请等这一轮做完")
	case errors.Is(err, runtime.ErrSessionClosed):
		return refused(pb.Refusal_REFUSAL_SESSION_OFFLINE, "会话已结束")
	case errors.Is(err, runtime.ErrPinnedOption):
		return refused(pb.Refusal_REFUSAL_PINNED, "这个选项已被电脑配置固定，无法修改")
	case errors.Is(err, runtime.ErrNoActiveTurn):
		return protocol.Errorf(protocol.CodeInvalid, "当前没有正在进行的对话")
	case errors.Is(err, runtime.ErrAuthRequired):
		return protocol.Errorf(protocol.CodeUnauthenticated, "agent 尚未登录，请先在电脑上完成登录")
	case errors.Is(err, runtime.ErrVersionTooOld):
		return protocol.Errorf(protocol.CodeUnsupported, "电脑上的 agent 版本过低，请先升级")
	case errors.Is(err, context.Canceled):
		return protocol.Errorf(protocol.CodeInternal, "操作已取消")
	case errors.Is(err, context.DeadlineExceeded):
		return protocol.Errorf(protocol.CodeInternal, "操作超时，请稍后重试")
	default:
		log.Warn("runtime operation failed", "err", err)
		return protocol.Errorf(protocol.CodeInternal, "操作失败，请稍后重试")
	}
}

// isUnwrittenRefusal reports whether err is a clean refusal where nothing was
// written to the agent transport and retrying with the same client_msg_id
// should be allowed (Rule 6).
func isUnwrittenRefusal(err error) bool {
	if err == nil {
		return false
	}
	var pe *protocol.Error
	if !errors.As(err, &pe) {
		return false
	}
	switch pe.Msg.GetCode() {
	case protocol.CodeRefused:
		return !pe.Msg.GetInFlight() && pe.Msg.GetRefusal().GetDelivery() != pb.Delivery_DELIVERY_UNKNOWN
	case protocol.CodeUnsupported, protocol.CodeForbidden, protocol.CodeInvalid, protocol.CodeNotFound:
		return true
	}
	return false
}
