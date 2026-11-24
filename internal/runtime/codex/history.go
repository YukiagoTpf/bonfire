package codex

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"time"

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

func passiveCtx(ctx context.Context) (context.Context, context.CancelFunc) {
	if _, ok := ctx.Deadline(); ok {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, 20*time.Second)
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

func readHistoryExec(ctx context.Context, host runtime.Host, threadID, afterCursor string) (*runtime.HistoryBatch, error) {
	ctx, cancel := passiveCtx(ctx)
	defer cancel()
	c, err := openAppServer(ctx, host)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	if _, err := c.call(ctx, "thread/resume", map[string]any{
		"threadId":     threadID,
		"excludeTurns": true,
	}); err != nil {
		return nil, err
	}
	params := map[string]any{
		"threadId":      threadID,
		"itemsView":     "full",
		"sortDirection": "asc",
		"limit":         50,
	}
	if afterCursor != "" {
		params["cursor"] = afterCursor
	}
	raw, err := c.call(ctx, "thread/turns/list", params)
	if err != nil {
		return nil, err
	}
	var body struct {
		Data []struct {
			ID    string            `json:"id"`
			Items []json.RawMessage `json:"items"`
		} `json:"data"`
		NextCursor *string `json:"nextCursor"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		return nil, err
	}
	now := host.Now()
	var events []runtime.Event
	for _, turn := range body.Data {
		events = append(events, historyEvents(turn.ID, turn.Items, now)...)
	}
	batch := &runtime.HistoryBatch{HistoryID: threadID, Events: events}
	if body.NextCursor != nil && *body.NextCursor != "" {
		batch.Cursor = *body.NextCursor
	} else if n := len(body.Data); n > 0 {
		batch.Cursor = body.Data[n-1].ID
	} else {
		batch.Cursor = afterCursor
	}
	return batch, nil
}

func historyEvents(turnID string, items []json.RawMessage, at time.Time) []runtime.Event {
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
			out = append(out, runtime.MessageEvent{
				EventMeta:    meta,
				ItemID:       item.ID,
				Role:         runtime.RoleUser,
				Text:         userText(item.Content),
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
		case "commandExecution", "fileChange", "webSearch", "mcpToolCall", "collabAgentToolCall":
			out = append(out, historyToolEvents(meta, item)...)
		}
	}
	return out
}

func historyToolEvents(meta runtime.EventMeta, item threadItem) []runtime.Event {
	kind, name := toolKindOf(item.Type)
	path, diff := firstChange(item.Changes)
	added, removed := diffStats(diff)
	isErr := item.Status == "failed" || item.Status == "declined"
	if item.ExitCode != nil && *item.ExitCode != 0 {
		isErr = true
	}
	return []runtime.Event{
		runtime.ToolStartedEvent{
			EventMeta:    meta,
			ToolUseID:    item.ID,
			ToolName:     name,
			ToolKind:     kind,
			Summary:      firstNonEmpty(item.Command, item.Query, path),
			InputJSON:    item.Command,
			FilePath:     path,
			LinesAdded:   added,
			LinesRemoved: removed,
			Diff:         diff,
		},
		runtime.ToolCompletedEvent{
			EventMeta:    meta,
			ToolUseID:    item.ID,
			Output:       item.AggregatedOutput,
			IsError:      isErr,
			ExitCode:     item.ExitCode,
			FilePath:     path,
			LinesAdded:   added,
			LinesRemoved: removed,
			Diff:         diff,
		},
	}
}
