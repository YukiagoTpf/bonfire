package codex

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"mime"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

type itemEnvelope struct {
	SenderThreadID string          `json:"senderThreadId"`
	ThreadID       string          `json:"threadId"`
	TurnID         string          `json:"turnId"`
	Item           json.RawMessage `json:"item"`
	Delta          string          `json:"delta"`
	ItemID         string          `json:"itemId"`
	Diff           string          `json:"diff"`
}

type threadItem struct {
	Type              string                     `json:"type"`
	ID                string                     `json:"id"`
	Text              string                     `json:"text"`
	Phase             string                     `json:"phase"`
	Command           string                     `json:"command"`
	CommandActions    []agent.CodexCommandAction `json:"commandActions"`
	Status            string                     `json:"status"`
	ExitCode          *int                       `json:"exitCode"`
	AggregatedOutput  string                     `json:"aggregatedOutput"`
	Changes           []fileChange               `json:"changes"`
	Summary           []string                   `json:"summary"`
	Content           json.RawMessage            `json:"content"`
	ClientID          string                     `json:"clientId"`
	Kind              string                     `json:"kind"`
	SenderThreadID    string                     `json:"senderThreadId"`
	AgentNickname     string                     `json:"agentNickname"`
	AgentRole         string                     `json:"agentRole"`
	ReceiverThreadIDs []string                   `json:"receiverThreadIds"`
	AgentsStates      map[string]agentStatus     `json:"agentsStates"`
	Prompt            string                     `json:"prompt"`
	AgentThreadID     string                     `json:"agentThreadId"`
	StartedAtMS       int64                      `json:"startedAtMs"`
	CompletedAtMS     int64                      `json:"completedAtMs"`
	AgentPath         string                     `json:"agentPath"`
	Server            string                     `json:"server"`
	Tool              string                     `json:"tool"`
	Query             string                     `json:"query"`
	Arguments         json.RawMessage            `json:"arguments"`
	Result            json.RawMessage            `json:"result"`
	Error             json.RawMessage            `json:"error"`
}

type fileChange struct {
	Path string          `json:"path"`
	Diff string          `json:"diff"`
	Kind json.RawMessage `json:"kind"`
}

// changeKind also accepts the older bare string form.
func (c fileChange) changeKind() string {
	var k struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(c.Kind, &k) == nil && k.Type != "" {
		return k.Type
	}
	s, _ := jsonString(c.Kind)
	return s
}

type userContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
	Path string `json:"path"`
}

// userAttachments are a user message's local images, as Bonfire sent them
// (localImage paths in the session inbox). Remote images carry no path.
func userAttachments(raw json.RawMessage) []runtime.Attachment {
	var parts []userContent
	if err := json.Unmarshal(raw, &parts); err != nil {
		return nil
	}
	var out []runtime.Attachment
	for _, p := range parts {
		if p.Type != "localImage" || p.Path == "" {
			continue
		}
		mt := mime.TypeByExtension(strings.ToLower(filepath.Ext(p.Path)))
		if mt == "" {
			mt = "image/*"
		}
		out = append(out, runtime.Attachment{Name: filepath.Base(p.Path), Mime: mt, Path: p.Path})
	}
	return out
}

func parseItem(raw json.RawMessage) (threadItem, bool) {
	if len(raw) == 0 {
		return threadItem{}, false
	}
	var it threadItem
	if err := json.Unmarshal(raw, &it); err != nil || it.Type == "" {
		return threadItem{}, false
	}
	return it, true
}

func userText(raw json.RawMessage) string {
	var parts []userContent
	if err := json.Unmarshal(raw, &parts); err != nil {
		return ""
	}
	var b strings.Builder
	for _, p := range parts {
		if p.Type == "text" {
			if b.Len() > 0 {
				b.WriteByte('\n')
			}
			b.WriteString(p.Text)
		}
	}
	return b.String()
}

func phaseOf(phase string) string {
	switch phase {
	case "final_answer":
		return "final"
	case "commentary":
		return "commentary"
	default:
		return ""
	}
}

// toolRows decodes the same tool uses for live and historical items.
func toolRows(meta runtime.EventMeta, item threadItem, raw json.RawMessage) []runtime.ToolStartedEvent {
	row := runtime.ToolStartedEvent{EventMeta: meta, ToolUseID: item.ID, ToolKind: runtime.ToolOther}
	switch item.Type {
	case "fileChange":
		row.ToolName, row.ToolKind = "apply_patch", runtime.ToolEdit
		if len(item.Changes) > 0 {
			return patchRows(row, item.Changes)
		}
	case "commandExecution":
		desc := agent.DescribeCodexCommand(item.Command, item.CommandActions)
		row.ToolName, row.ToolKind = "exec", runtime.ToolRun
		switch desc.Kind {
		case pb.ToolKind_TOOL_KIND_READ:
			row.ToolKind = runtime.ToolRead
		case pb.ToolKind_TOOL_KIND_SEARCH:
			row.ToolKind = runtime.ToolSearch
		}
		row.Summary, row.InputJSON, row.FilePath = agent.Brief(desc.Summary, 120), desc.Summary, desc.Path
	case "webSearch":
		row.ToolName, row.ToolKind, row.Summary = "webSearch", runtime.ToolWeb, agent.Brief(item.Query, 120)
	case "mcpToolCall":
		row.ToolName = cmp.Or(item.Tool, item.Server, "mcpToolCall")
		if item.Server != "" && item.Tool != "" {
			row.ToolName = item.Server + "." + item.Tool
		}
		row.Summary = agent.Brief(row.ToolName, 120)
		if args := bytes.TrimSpace(item.Arguments); len(args) > 0 && !bytes.Equal(args, []byte("null")) {
			row.InputJSON = string(args)
		}
	case "collabAgentToolCall":
		row.ToolName, row.ToolKind = "collabAgentToolCall", runtime.ToolAgent
		row.Summary, row.InputJSON = agent.Brief(cmp.Or(item.Prompt, item.Tool), 120), collabDetails(item)
	default:
		row.ToolName = strings.ToLower(item.Type)
		row.Summary = row.ToolName
		row.InputJSON = string(raw)
	}
	return []runtime.ToolStartedEvent{row}
}

func patchRows(base runtime.ToolStartedEvent, changes []fileChange) []runtime.ToolStartedEvent {
	changes = slices.Clone(changes)
	slices.SortStableFunc(changes, func(a, b fileChange) int { return cmp.Compare(a.Path, b.Path) })
	rows := make([]runtime.ToolStartedEvent, 0, len(changes))
	for i, change := range changes {
		row := base
		if i > 0 {
			row.ToolUseID = fmt.Sprintf("%s#%d", base.ToolUseID, i)
		}
		row.FilePath, row.Summary, row.InputJSON = change.Path, agent.Brief(change.Path, 120), change.Diff
		// The app-server sends file contents for adds and deletes and a unified diff for updates.
		switch change.changeKind() {
		case "add":
			row.LinesAdded, row.Diff = agent.Lines(change.Diff), agent.AddedDiff(change.Diff)
		case "delete":
			row.LinesRemoved, row.Diff = agent.Lines(change.Diff), agent.RemovedDiff(change.Diff)
		default:
			row.LinesAdded, row.LinesRemoved = agent.DiffDelta(change.Diff)
			row.Diff = agent.UnifiedDiff(change.Diff)
		}
		rows = append(rows, row)
	}
	return rows
}

func toolResult(row runtime.ToolStartedEvent, item threadItem, output string) runtime.ToolCompletedEvent {
	return runtime.ToolCompletedEvent{
		EventMeta:    row.EventMeta,
		ToolUseID:    row.ToolUseID,
		Output:       output,
		IsError:      item.Status == "failed" || item.Status == "declined" || (item.ExitCode != nil && *item.ExitCode != 0),
		ExitCode:     item.ExitCode,
		FilePath:     row.FilePath,
		LinesAdded:   row.LinesAdded,
		LinesRemoved: row.LinesRemoved,
		Diff:         row.Diff,
	}
}

func thinkingText(summary []string) string {
	return strings.TrimSpace(strings.Join(summary, "\n"))
}

// jsonString returns raw as a Go string when it is a JSON string.
func jsonString(raw json.RawMessage) (string, bool) {
	var s string
	if err := json.Unmarshal(bytes.TrimSpace(raw), &s); err != nil {
		return "", false
	}
	return s, true
}

// policyMode names a SandboxPolicy object, or a SandboxMode string, with the
// mode names this adapter reports: the three SandboxMode values,
// "external-sandbox", or the raw type of a policy the adapter does not know.
func policyMode(raw json.RawMessage) string {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return ""
	}
	if s, ok := jsonString(raw); ok {
		return s
	}
	var obj struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(raw, &obj); err != nil || obj.Type == "" {
		return ""
	}
	switch obj.Type {
	case "dangerFullAccess":
		return "danger-full-access"
	case "workspaceWrite":
		return "workspace-write"
	case "readOnly":
		return "read-only"
	case "externalSandbox":
		return "external-sandbox"
	default:
		return obj.Type
	}
}

// userProfileID returns the id of a user-defined permissions profile from an
// ActivePermissionProfile value. Built-in profiles (":workspace", ...) and
// null return "".
func userProfileID(raw json.RawMessage) string {
	var p struct {
		ID string `json:"id"`
	}
	if json.Unmarshal(bytes.TrimSpace(raw), &p) != nil || p.ID == "" || strings.HasPrefix(p.ID, ":") {
		return ""
	}
	return p.ID
}

func permissionOptions(raw json.RawMessage) []runtime.PermissionOption {
	var arr []json.RawMessage
	if err := json.Unmarshal(raw, &arr); err != nil {
		return nil
	}
	out := make([]runtime.PermissionOption, 0, len(arr))
	for _, el := range arr {
		el = bytes.TrimSpace(el)
		var name string
		if err := json.Unmarshal(el, &name); err == nil {
			out = append(out, optionFromName(name))
			continue
		}
		if len(el) == 0 || !json.Valid(el) {
			continue
		}
		kind := runtime.PermissionOptionKind("")
		label := "Choose"
		if host, action, ok := networkAmendment(el); ok {
			// Both actions save a network rule, so both last beyond this request.
			if action == "allow" {
				kind = runtime.PermAllowAlways
				label = "Allow " + host + " and save the network rule"
			} else {
				kind = runtime.PermDenyAlways
				label = "Deny " + host + " and save the network rule"
			}
		} else if bytes.Contains(el, []byte("acceptWithExecpolicyAmendment")) {
			kind = runtime.PermAllowAlways
			label = "Always allow this command"
		} else if bytes.Contains(el, []byte("decline")) || bytes.Contains(el, []byte("denied")) {
			kind = runtime.PermDenyOnce
			label = "Decline"
		} else if bytes.Contains(el, []byte("cancel")) {
			kind = runtime.PermCancel
			label = "Cancel"
		} else if bytes.Contains(el, []byte("acceptForSession")) {
			kind = runtime.PermAllowSession
			label = "Allow for this session"
		} else if bytes.Contains(el, []byte("accept")) {
			kind = runtime.PermAllowOnce
			label = "Allow once"
		}
		out = append(out, runtime.PermissionOption{
			ID:         string(el),
			Label:      label,
			Kind:       kind,
			NativeData: append(json.RawMessage(nil), el...),
		})
	}
	return out
}

// approvalModeName names an AskForApproval value: one of the plain strings,
// or "granular" for the {"granular":{...}} object.
func approvalModeName(raw json.RawMessage) string {
	if s, ok := jsonString(raw); ok {
		if slices.Contains(plainApprovals, s) {
			return s
		}
		return ""
	}
	if _, ok := granularObject(raw); ok {
		return granularMode
	}
	return ""
}

// granularObject returns raw when it is the {"granular":{...}} AskForApproval
// variant, so it can be sent back unchanged.
func granularObject(raw json.RawMessage) (json.RawMessage, bool) {
	raw = bytes.TrimSpace(raw)
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) != nil {
		return nil, false
	}
	flags, ok := obj[granularMode]
	if !ok || len(obj) != 1 || len(bytes.TrimSpace(flags)) == 0 || bytes.TrimSpace(flags)[0] != '{' {
		return nil, false
	}
	return append(json.RawMessage(nil), raw...), true
}

// toolOutput is a finished tool item's output: command output, an MCP call's
// result, or its error message.
func toolOutput(item threadItem) string {
	if item.Type == "collabAgentToolCall" {
		return collabDetails(item)
	}
	if item.AggregatedOutput != "" {
		return item.AggregatedOutput
	}
	if out := mcpResultText(item.Result); out != "" {
		return out
	}
	var e struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(bytes.TrimSpace(item.Error), &e) == nil {
		return e.Message
	}
	return ""
}

func mcpResultText(raw json.RawMessage) string {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var body struct {
		Output  string `json:"output"`
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
	}
	if json.Unmarshal(raw, &body) == nil {
		if body.Output != "" {
			return body.Output
		}
		var b strings.Builder
		for _, c := range body.Content {
			if c.Text == "" {
				continue
			}
			if b.Len() > 0 {
				b.WriteByte('\n')
			}
			b.WriteString(c.Text)
		}
		if b.Len() > 0 {
			return b.String()
		}
	}
	return string(raw)
}

func networkAmendment(el []byte) (host, action string, ok bool) {
	var body struct {
		Apply struct {
			Amendment struct {
				Host   string `json:"host"`
				Action string `json:"action"`
			} `json:"network_policy_amendment"`
		} `json:"applyNetworkPolicyAmendment"`
	}
	if json.Unmarshal(el, &body) != nil || body.Apply.Amendment.Action == "" {
		return "", "", false
	}
	return body.Apply.Amendment.Host, body.Apply.Amendment.Action, true
}

func optionFromName(name string) runtime.PermissionOption {
	switch name {
	case "accept":
		return runtime.PermissionOption{ID: name, Label: "Allow once", Kind: runtime.PermAllowOnce}
	case "acceptForSession":
		return runtime.PermissionOption{ID: name, Label: "Allow for this session", Kind: runtime.PermAllowSession}
	case "decline":
		return runtime.PermissionOption{ID: name, Label: "Decline", Kind: runtime.PermDenyOnce}
	case "cancel":
		return runtime.PermissionOption{ID: name, Label: "Cancel", Kind: runtime.PermCancel}
	default:
		// Unknown decisions stay unclassified. They must not look like allow-once.
		return runtime.PermissionOption{ID: name, Label: name}
	}
}

// fileChangeOptions is the fixed FileChangeApprovalDecision enum.
// The request params do not carry availableDecisions.
func fileChangeOptions() []runtime.PermissionOption {
	return []runtime.PermissionOption{
		optionFromName("accept"),
		optionFromName("acceptForSession"),
		optionFromName("decline"),
		optionFromName("cancel"),
	}
}

type approvalParams struct {
	ThreadID       string                     `json:"threadId"`
	TurnID         string                     `json:"turnId"`
	ItemID         string                     `json:"itemId"`
	CallID         string                     `json:"callId"` // legacy approval request
	ApprovalID     string                     `json:"approvalId"`
	Command        approvalCommand            `json:"command"`
	CommandActions []agent.CodexCommandAction `json:"commandActions"`
	FileChanges    map[string]struct {
		Type string `json:"type"`
	} `json:"fileChanges"` // legacy patch approval carries changes on the request itself
	Reason             string          `json:"reason"`
	GrantRoot          string          `json:"grantRoot"`
	Cwd                string          `json:"cwd"`
	Permissions        json.RawMessage `json:"permissions"`
	AvailableDecisions json.RawMessage `json:"availableDecisions"`
}

// approvalCommand is the command an approval asks to run. The v2
// item/commandExecution/requestApproval sends it as one string; the older
// execCommandApproval sends the argument vector.
type approvalCommand struct {
	Text string   // the command line as shown
	Argv []string // set when the server sent a vector
}

// summary removes a shell wrapper only when Codex supplied the entire script
// as one action. An approval must still show the exact command if the parsed
// actions omit or rearrange any part of it.
func (c approvalCommand) summary(actions []agent.CodexCommandAction) string {
	if len(actions) != 1 || actions[0].Command == "" {
		return c.Text
	}
	shell, args, _ := strings.Cut(c.Text, " ")
	switch filepath.Base(shell) {
	case "sh", "bash", "zsh", "dash", "ksh":
		for _, flag := range []string{"-c", "-lc"} {
			if displayArgv([]string{flag, actions[0].Command}) == args {
				return actions[0].Command
			}
		}
	}
	return c.Text
}

func legacyFileChangeOptions() []runtime.PermissionOption {
	return []runtime.PermissionOption{
		{ID: "approved", Label: "Allow once", Kind: runtime.PermAllowOnce},
		{ID: "approved_for_session", Label: "Allow for this session", Kind: runtime.PermAllowSession},
		{ID: `{"denied":{"rejection":""}}`, Label: "Decline", Kind: runtime.PermDenyOnce},
		{ID: "abort", Label: "Cancel", Kind: runtime.PermCancel},
	}
}

func (c *approvalCommand) UnmarshalJSON(b []byte) error {
	*c = approvalCommand{}
	if bytes.Equal(bytes.TrimSpace(b), []byte("null")) {
		return nil
	}
	var s string
	if err := json.Unmarshal(b, &s); err == nil {
		c.Text = s
		return nil
	}
	var argv []string
	if err := json.Unmarshal(b, &argv); err != nil {
		return err
	}
	c.Argv = argv
	c.Text = displayArgv(argv)
	return nil
}

// displayArgv joins an argument vector for the card, quoting words a
// reader would otherwise misread as several.
func displayArgv(argv []string) string {
	words := make([]string, len(argv))
	for i, a := range argv {
		if a != "" && !strings.ContainsAny(a, " \t\n'\"\\$`;&|<>()*?[]{}~#!") {
			words[i] = a
			continue
		}
		words[i] = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
	}
	return strings.Join(words, " ")
}

type questionParams struct {
	ThreadID  string `json:"threadId"`
	TurnID    string `json:"turnId"`
	ItemID    string `json:"itemId"`
	Questions []struct {
		ID       string `json:"id"`
		Header   string `json:"header"`
		Question string `json:"question"`
		IsOther  bool   `json:"isOther"`
		IsSecret bool   `json:"isSecret"`
		Options  []struct {
			Label       string `json:"label"`
			Description string `json:"description"`
		} `json:"options"`
	} `json:"questions"`
}

func questionsFrom(p questionParams) []runtime.Question {
	out := make([]runtime.Question, 0, len(p.Questions))
	for _, q := range p.Questions {
		opts := make([]runtime.QuestionOption, 0, len(q.Options))
		for _, o := range q.Options {
			opts = append(opts, runtime.QuestionOption{
				Value:       o.Label,
				Label:       o.Label,
				Description: o.Description,
			})
		}
		out = append(out, runtime.Question{
			ID:          q.ID,
			Header:      q.Header,
			Question:    q.Question,
			AllowCustom: q.IsOther,
			IsSecret:    q.IsSecret,
			Options:     opts,
		})
	}
	return out
}

func classifyAPIError(message string, status int) *runtime.APIError {
	kind := "other"
	low := strings.ToLower(message)
	switch {
	case status == 401 || strings.Contains(low, "unauthorized") || strings.Contains(low, "sign in") || strings.Contains(low, "not logged"):
		kind = "auth"
	case status == 429 || strings.Contains(low, "rate limit") || strings.Contains(low, "usage limit"):
		kind = "rate_limit"
	case status >= 500:
		kind = "server"
	case strings.Contains(low, "timeout") || strings.Contains(low, "connection") || strings.Contains(low, "network"):
		kind = "network"
	}
	return &runtime.APIError{
		Kind:    kind,
		Status:  uint32(status),
		Message: message,
	}
}

func httpStatus(raw json.RawMessage) int {
	var body struct {
		CodexErrorInfo struct {
			ResponseStreamDisconnected struct {
				HTTPStatusCode int `json:"httpStatusCode"`
			} `json:"responseStreamDisconnected"`
			HTTPConnectionFailed struct {
				HTTPStatusCode int `json:"httpStatusCode"`
			} `json:"httpConnectionFailed"`
		} `json:"codexErrorInfo"`
	}
	_ = json.Unmarshal(raw, &body)
	if body.CodexErrorInfo.HTTPConnectionFailed.HTTPStatusCode != 0 {
		return body.CodexErrorInfo.HTTPConnectionFailed.HTTPStatusCode
	}
	return body.CodexErrorInfo.ResponseStreamDisconnected.HTTPStatusCode
}

func quotaFrom(raw json.RawMessage) []runtime.Quota {
	type window struct {
		UsedPercent        float64 `json:"usedPercent"`
		WindowDurationMins int     `json:"windowDurationMins"`
		ResetsAt           int64   `json:"resetsAt"`
	}
	type limits struct {
		LimitID         string  `json:"limitId"`
		LimitName       string  `json:"limitName"`
		NormalModelSlug string  `json:"normalModelSlug"`
		PlanType        string  `json:"planType"`
		Primary         *window `json:"primary"`
		Secondary       *window `json:"secondary"`
	}
	var body struct {
		RateLimits          limits            `json:"rateLimits"`
		RateLimitsByLimitID map[string]limits `json:"rateLimitsByLimitId"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		return nil
	}
	var out []runtime.Quota
	add := func(id string, lim limits, plan string) {
		// Quota.Model is a window for one model only. The limit "codex"
		// (or none) is the account's: no model, like the herdr transcript's
		// quotas, so the hub keeps one entry per window.
		model := ""
		if id != "" && id != "codex" {
			model = cmp.Or(lim.LimitName, lim.NormalModelSlug, id)
		}
		for _, w := range []*window{lim.Primary, lim.Secondary} {
			if w == nil || (w.WindowDurationMins == 0 && w.UsedPercent == 0) {
				continue
			}
			out = append(out, runtime.Quota{
				Agent:         "codex",
				Model:         model,
				Plan:          plan,
				UsedPercent:   w.UsedPercent,
				WindowMinutes: uint32(w.WindowDurationMins),
				ResetsAt:      unixMaybe(w.ResetsAt),
			})
		}
	}
	if len(body.RateLimitsByLimitID) > 0 {
		for _, id := range slices.Sorted(maps.Keys(body.RateLimitsByLimitID)) {
			lim := body.RateLimitsByLimitID[id]
			add(cmp.Or(lim.LimitID, id), lim, cmp.Or(lim.PlanType, body.RateLimits.PlanType))
		}
		return out
	}
	// account/rateLimits/updated (0.172) carries one snapshot, not the map:
	// both of its windows, like the transcript's token_count events.
	add(body.RateLimits.LimitID, body.RateLimits, body.RateLimits.PlanType)
	return out
}

func unixMaybe(sec int64) time.Time {
	if sec <= 0 {
		return time.Time{}
	}
	return time.Unix(sec, 0).UTC()
}

func mcpFrom(raw json.RawMessage) (runtime.McpServerStatus, bool) {
	var body struct {
		Name   string `json:"name"`
		Server string `json:"server"`
		Status string `json:"status"`
		State  string `json:"state"`
		Error  string `json:"error"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		return runtime.McpServerStatus{}, false
	}
	name := body.Name
	if name == "" {
		name = body.Server
	}
	status := body.Status
	if status == "" {
		status = body.State
	}
	if name == "" && status == "" {
		return runtime.McpServerStatus{}, false
	}
	return runtime.McpServerStatus{Name: name, Status: status, Error: body.Error}, true
}
