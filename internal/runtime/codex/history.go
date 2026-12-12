package codex

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	agentcodex "github.com/YukiagoTpf/bonfire/internal/agent/codex"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// appExec is one short app-server used for passive thread/list and thread/turns/list.
// It is not a session. Server requests are declined so startup cannot block on plugin/list.
type appExec struct {
	stream runtime.ExecStream
	next   int
}

func openAppServer(ctx context.Context, host runtime.Host) (*appExec, error) {
	stream, err := host.Exec(ctx, runtime.LaunchSpec{
		Argv: launchArgv(nil),
	})
	if err != nil {
		return nil, err
	}
	c := &appExec{stream: stream}
	if _, err := c.call(ctx, "initialize", initializeParams()); err != nil {
		_ = stream.Close()
		return nil, err
	}
	if err := c.notify(ctx, "initialized"); err != nil {
		_ = stream.Close()
		return nil, err
	}
	return c, nil
}

func (c *appExec) Close() error { return c.stream.Close() }

func (c *appExec) notify(ctx context.Context, method string) error {
	body, err := marshalLine(struct {
		Method string `json:"method"`
	}{method})
	if err != nil {
		return err
	}
	return c.stream.Write(ctx, body)
}

func (c *appExec) replyError(ctx context.Context, id json.RawMessage, code int, message string) error {
	body, err := marshalLine(struct {
		ID    json.RawMessage `json:"id"`
		Error rpcError        `json:"error"`
	}{id, rpcError{Code: code, Message: message}})
	if err != nil {
		return err
	}
	return c.stream.Write(ctx, body)
}

func (c *appExec) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	c.next++
	id := c.next
	rawParams, err := json.Marshal(params)
	if err != nil {
		return nil, err
	}
	body, err := marshalLine(struct {
		ID     int             `json:"id"`
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}{id, method, rawParams})
	if err != nil {
		return nil, err
	}
	if err := c.stream.Write(ctx, body); err != nil {
		return nil, err
	}
	want := strconv.Itoa(id)
	for n := 0; n < 1000; n++ {
		line, err := c.stream.ReadLine(ctx)
		if err != nil {
			return nil, fmt.Errorf("codex: %s: %w", method, err)
		}
		var msg rpcMessage
		if json.Unmarshal(line, &msg) != nil {
			continue
		}
		if idKey(msg.ID) == want && msg.Method == "" {
			if msg.Error != nil {
				return nil, msg.Error
			}
			return msg.Result, nil
		}
		if msg.isRequest() {
			if err := c.replyError(ctx, msg.ID, -32601, "method not found"); err != nil {
				return nil, err
			}
		}
	}
	return nil, fmt.Errorf("codex: %s: no result", method)
}

type listedThread struct {
	ID        string  `json:"id"`
	Preview   string  `json:"preview"`
	Name      string  `json:"name"`
	Cwd       string  `json:"cwd"`
	Model     string  `json:"model"`
	UpdatedAt float64 `json:"updatedAt"`
}

// passiveTimeout bounds a passive listing whose caller set no deadline, so a
// short app-server that never answers cannot hold ListSessions or ReadHistory.
var passiveTimeout = 20 * time.Second

func passiveCtx(ctx context.Context) (context.Context, context.CancelFunc) {
	if _, ok := ctx.Deadline(); ok {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, passiveTimeout)
}

func listSessionsExec(ctx context.Context, host runtime.Host, filter runtime.SessionFilter) ([]runtime.NativeSession, error) {
	ctx, cancel := passiveCtx(ctx)
	defer cancel()
	limit := filter.Limit
	if limit <= 0 {
		limit = 50
	}
	c, err := openAppServer(ctx, host)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	params := map[string]any{
		"limit":         limit,
		"sortKey":       "updated_at",
		"sortDirection": "desc",
	}
	if filter.Cwd != "" {
		params["cwd"] = []string{filter.Cwd}
	}
	raw, err := c.call(ctx, "thread/list", params)
	if err != nil {
		return nil, err
	}
	var body struct {
		Data []listedThread `json:"data"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		return nil, err
	}
	out := make([]runtime.NativeSession, 0, len(body.Data))
	for _, th := range body.Data {
		if th.ID == "" {
			continue
		}
		if filter.Cwd != "" && th.Cwd != "" && filepath.Clean(th.Cwd) != filepath.Clean(filter.Cwd) {
			continue
		}
		title := th.Name
		if title == "" {
			title = th.Preview
		}
		var updated time.Time
		if th.UpdatedAt > 0 {
			updated = time.Unix(int64(th.UpdatedAt), 0)
		}
		out = append(out, runtime.NativeSession{
			Ref:       runtime.SessionRef{Agent: runtime.KindCodex, NativeID: th.ID},
			Title:     title,
			Cwd:       th.Cwd,
			UpdatedAt: updated,
			Model:     th.Model,
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].UpdatedAt.Equal(out[j].UpdatedAt) {
			return out[i].UpdatedAt.After(out[j].UpdatedAt)
		}
		return out[i].Ref.NativeID > out[j].Ref.NativeID
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// History cursors. app-server's page cursor is opaque and only continues a
// listing that has more pages; after the last page it gives none. So the
// adapter's cursor says which kind it holds:
//
//	"page:<server cursor>"  continue that listing;
//	"after:<turn id>"       the turns after that one, which were not there yet.
//
// "after:" is read by listing from the start and skipping through that turn.
// If the turn is gone (thread/revert), the batch starts over with Reset set.
// A turn still running is not read: the cursor stops before it, so its items
// come whole once it has finished.
const (
	cursorPage  = "page:"
	cursorAfter = "after:"
	// maxHistoryPages bounds the pages scanned for an "after:" turn.
	maxHistoryPages = 400
)

type historyTurn struct {
	childThread bool
	ID          string            `json:"id"`
	Status      string            `json:"status"`
	Items       []json.RawMessage `json:"items"`
	Error       *turnError        `json:"error"`
}

type turnError struct {
	Message string          `json:"message"`
	Info    json.RawMessage `json:"codexErrorInfo"`
}

func turnOutcome(status string, failure *turnError) (runtime.TurnStatus, *runtime.APIError) {
	switch status {
	case "interrupted":
		return runtime.TurnInterrupted, nil
	case "cancelled":
		return runtime.TurnCancelled, nil
	case "failed":
		if failure == nil || failure.Message == "" {
			return runtime.TurnFailed, nil
		}
		api := classifyAPIError(failure.Message, httpStatus(failure.Info))
		api.GaveUp = true
		return runtime.TurnFailed, api
	default:
		return runtime.TurnCompleted, nil
	}
}

// historyReader pages one thread's turns from a short app-server.
//
// thread/turns/list reads a persisted thread without loading it, so it needs
// no writer lock: the thread may be open in the user's terminal (the catch-up
// case) or in a Bonfire runner, and reading it does not lock either out.
// Only when the server says the thread is not loaded does the reader resume
// it first. A thread another process is writing then reads as
// ErrSessionInUse, and one with no rollout yet as empty.
type historyReader struct {
	c        *appExec
	threadID string
	resumed  bool
	empty    bool
	child    bool
}

func (h *historyReader) page(ctx context.Context, cursor string) ([]historyTurn, string, error) {
	if h.empty {
		return nil, "", nil
	}
	turns, next, err := listTurnsPage(ctx, h.c, h.threadID, cursor)
	if err == nil || h.resumed || !serverSays(err, "thread not loaded: ") {
		return turns, next, err
	}
	h.resumed = true
	raw, err := h.c.call(ctx, "thread/resume", map[string]any{
		"threadId":     h.threadID,
		"excludeTurns": true,
	})
	if err != nil {
		switch {
		case serverSays(err, "no rollout found for thread id "):
			h.empty = true
			return nil, "", nil
		case serverSaysContains(err, "already has an active writer"):
			return nil, "", fmt.Errorf("%w: %v", runtime.ErrSessionInUse, err)
		}
		return nil, "", err
	}
	var resumed struct {
		Thread struct {
			Source threadSource `json:"source"`
		} `json:"thread"`
	}
	_ = json.Unmarshal(raw, &resumed)
	h.child = h.child || resumed.Thread.Source.isChild()
	return listTurnsPage(ctx, h.c, h.threadID, cursor)
}

func listTurnsPage(ctx context.Context, c *appExec, threadID, cursor string) ([]historyTurn, string, error) {
	params := map[string]any{
		"threadId":      threadID,
		"itemsView":     "full",
		"sortDirection": "asc",
		"limit":         50,
	}
	if cursor != "" {
		params["cursor"] = cursor
	}
	raw, err := c.call(ctx, "thread/turns/list", params)
	if err != nil {
		return nil, "", err
	}
	var body struct {
		Data       []historyTurn `json:"data"`
		NextCursor *string       `json:"nextCursor"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		return nil, "", err
	}
	next := ""
	if body.NextCursor != nil {
		next = *body.NextCursor
	}
	return body.Data, next, nil
}

func readHistoryExec(ctx context.Context, host runtime.Host, threadID, afterCursor string) (*runtime.HistoryBatch, error) {
	var serverCursor, anchor string
	switch {
	case afterCursor == "":
	case strings.HasPrefix(afterCursor, cursorPage) && len(afterCursor) > len(cursorPage):
		serverCursor = strings.TrimPrefix(afterCursor, cursorPage)
	case strings.HasPrefix(afterCursor, cursorAfter) && len(afterCursor) > len(cursorAfter):
		anchor = strings.TrimPrefix(afterCursor, cursorAfter)
	default:
		return nil, fmt.Errorf("%w: codex history cursor %q", runtime.ErrInvalidOption, afterCursor)
	}
	ctx, cancel := passiveCtx(ctx)
	defer cancel()
	c, err := openAppServer(ctx, host)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	h := &historyReader{c: c, threadID: threadID}
	now := host.Now()
	root := sessionsDir(hostEnv(host, nil))
	if root != "" {
		h.child = childRollout(root, threadID)
	}
	batchFor := func(turns []historyTurn, next, prev string) *runtime.HistoryBatch {
		if h.child {
			for i := range turns {
				turns[i].childThread = true
			}
		}
		return historyBatch(threadID, turns, next, prev, now)
	}
	if anchor == "" {
		turns, next, err := h.page(ctx, serverCursor)
		if err != nil {
			return nil, err
		}
		return batchFor(turns, next, afterCursor), nil
	}
	cursor := ""
	for page := 0; page < maxHistoryPages; page++ {
		turns, next, err := h.page(ctx, cursor)
		if err != nil {
			return nil, err
		}
		for i, turn := range turns {
			if turn.ID != anchor {
				continue
			}
			rest := turns[i+1:]
			if len(rest) == 0 && next != "" && next != cursor {
				// The turn closed its page: what follows is the next page.
				if rest, next, err = h.page(ctx, next); err != nil {
					return nil, err
				}
			}
			return batchFor(rest, next, afterCursor), nil
		}
		if next == "" || next == cursor {
			break
		}
		cursor = next
	}
	// The turn is gone: the history was rewritten. Read it again from the start.
	turns, next, err := h.page(ctx, "")
	if err != nil {
		return nil, err
	}
	batch := batchFor(turns, next, "")
	batch.Reset = true
	return batch, nil
}

// childRollout reads only session metadata. The items still come from
// app-server, which may have reconstructed the thread from several files.
func childRollout(sessions, threadID string) bool {
	path, err := agentcodex.FindTranscript(filepath.Dir(sessions), threadID)
	if err != nil {
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 32<<10), 4<<20)
	var record struct {
		Type    string `json:"type"`
		Payload struct {
			ID     string       `json:"id"`
			Source threadSource `json:"source"`
		} `json:"payload"`
	}
	return scanner.Scan() && json.Unmarshal(scanner.Bytes(), &record) == nil &&
		record.Type == "session_meta" && record.Payload.ID == threadID && record.Payload.Source.isChild()
}

// historyBatch turns one page into a batch. Turns are read up to the first one
// still running; the cursor then points just past the last turn read.
// prev is the cursor this page was read from, kept when nothing new was read.
func historyBatch(threadID string, turns []historyTurn, next, prev string, at time.Time) *runtime.HistoryBatch {
	batch := &runtime.HistoryBatch{HistoryID: threadID}
	last := ""
	running := false
	tasks := map[string]runtime.BackgroundTask{}
	for _, turn := range turns {
		if turn.Status == "inProgress" {
			running = true
			break
		}
		batch.Events = append(batch.Events, historyTurnWithAgents(turn, at, tasks)...)
		last = turn.ID
	}
	switch {
	case !running && next != "":
		batch.Cursor = cursorPage + next
	case last != "":
		batch.Cursor = cursorAfter + last
	default:
		batch.Cursor = prev
	}
	return batch
}

// historyTurnEvents is one finished turn as ReadHistory reports it, between
// its TurnStarted and TurnEnded. Codex's turn id is the TurnID, live and in
// history alike, and it is the turn's NativeAnchor (Rewind, Fork).
func historyTurnEvents(turn historyTurn, at time.Time) []runtime.Event {
	return historyTurnWithAgents(turn, at, map[string]runtime.BackgroundTask{})
}

func historyTurnWithAgents(turn historyTurn, at time.Time, tasks map[string]runtime.BackgroundTask) []runtime.Event {
	meta := runtime.EventMeta{At: at, TurnID: turn.ID}
	start := runtime.TurnStartedEvent{
		EventMeta:      meta,
		Trigger:        runtime.TriggerContinuation,
		AgentInitiated: true,
		NativeAnchor:   turn.ID,
	}
	for _, raw := range turn.Items {
		item, ok := parseItem(raw)
		if !ok {
			continue
		}
		if item.humanInput(turn.childThread) {
			start.Trigger, start.AgentInitiated = runtime.TriggerUser, false
			start.Prompt = userText(item.Content)
			start.ClientMsgID = item.ClientID
			start.Attachments = userAttachments(item.Content)
			break
		}
		if item.Type == "contextCompaction" {
			// A compaction turn (thread/compact/start), not a wake-up.
			start.Trigger = runtime.TriggerCompaction
		}
	}
	status, apiErr := turnOutcome(turn.Status, turn.Error)
	end := runtime.TurnEndedEvent{EventMeta: meta, Status: status, Error: apiErr, NativeAnchor: turn.ID}
	out := []runtime.Event{start}
	out = append(out, historyEventsWithAgents(turn.ID, turn.Items, at, tasks, turn.childThread)...)
	return append(out, end)
}

func historyEvents(turnID string, items []json.RawMessage, at time.Time) []runtime.Event {
	return historyEventsWithAgents(turnID, items, at, map[string]runtime.BackgroundTask{}, false)
}

func historyEventsWithAgents(turnID string, items []json.RawMessage, at time.Time, tasks map[string]runtime.BackgroundTask, child bool) []runtime.Event {
	meta := runtime.EventMeta{At: at, TurnID: turnID}
	var out []runtime.Event
	users := 0
	for _, raw := range items {
		item, ok := parseItem(raw)
		if !ok {
			continue
		}
		switch item.Type {
		case "userMessage":
			if !item.humanInput(child) {
				continue
			}
			out = append(out, runtime.MessageEvent{
				EventMeta:    meta,
				ItemID:       item.ID,
				Role:         runtime.RoleUser,
				Text:         userText(item.Content),
				Attachments:  userAttachments(item.Content),
				ClientMsgID:  item.ClientID,
				Interjection: users > 0,
			})
			users++
		case "agentMessage":
			out = append(out, runtime.MessageEvent{
				EventMeta: meta,
				ItemID:    item.ID,
				Role:      runtime.RoleAssistant,
				Text:      item.Text,
				Phase:     phaseOf(item.Phase),
			})
		case "plan":
			out = append(out, runtime.MessageEvent{
				EventMeta: meta,
				ItemID:    item.ID,
				Role:      runtime.RoleAssistant,
				Text:      item.Text,
				Phase:     "plan",
			})
		case "reasoning":
			text := thinkingText(item.Summary)
			if text == "" {
				continue
			}
			out = append(out, runtime.ThinkingEvent{EventMeta: meta, ItemID: item.ID, Text: text})
		case "subAgentActivity":
			for _, ev := range subagentEvents(tasks, meta, item, true) {
				out = append(out, ev)
			}
		case "contextCompaction":
			// Compaction is represented by the turn trigger.
		default:
			if item.ID == "" {
				continue
			}
			output := toolOutput(item)
			for _, row := range toolRows(meta, item, raw) {
				out = append(out, row, toolResult(row, item, output))
			}
			for _, ev := range subagentEvents(tasks, meta, item, true) {
				out = append(out, ev)
			}
		}
	}
	return out
}
