package herdr

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// Lifecycle event types that can be subscribed to globally.
var LifecycleEvents = []string{
	"workspace.created", "workspace.updated", "workspace.renamed", "workspace.closed", "workspace.focused",
	"tab.created", "tab.closed", "tab.focused", "tab.renamed", "tab.moved",
	"pane.created", "pane.updated", "pane.closed", "pane.focused", "pane.moved", "pane.exited", "pane.agent_detected",
	"layout.updated",
}

// Subscription is one entry of events.subscribe. Per-pane types such as
// pane.agent_status_changed need PaneID.
type Subscription struct {
	Type   string `json:"type"`
	PaneID string `json:"pane_id,omitempty"`
}

// Event is one pushed event. Lifecycle events are named with underscores
// ("pane_created"), per-pane events with dots ("pane.agent_status_changed").
type Event struct {
	Name string          `json:"event"`
	Data json.RawMessage `json:"data"`
}

// PaneID extracts the pane the event is about, if any.
func (e Event) PaneID() string {
	var d struct {
		PaneID string `json:"pane_id"`
		Pane   struct {
			PaneID string `json:"pane_id"`
		} `json:"pane"`
	}
	if json.Unmarshal(e.Data, &d) != nil {
		return ""
	}
	if d.PaneID != "" {
		return d.PaneID
	}
	return d.Pane.PaneID
}

// ErrEventsLost means herdr dropped events for a slow subscriber and closed
// the stream. Take a fresh snapshot after resubscribing.
var ErrEventsLost = errors.New("herdr: events lost")

// Stream is an open subscription.
type Stream struct {
	events chan Event
	err    error
	done   chan struct{}
}

// Events delivers events until the stream ends; then check Err.
func (s *Stream) Events() <-chan Event { return s.events }

// Err is the reason the stream ended; valid after Events is closed.
func (s *Stream) Err() error {
	<-s.done
	return s.err
}

// Subscribe opens an event stream. It returns once herdr acknowledged the
// subscription, so a snapshot taken afterwards cannot miss changes. If any
// listed pane does not exist, herdr rejects the whole request.
func (c *Client) Subscribe(ctx context.Context, subs []Subscription) (*Stream, error) {
	conn, r, err := c.open(ctx, "events.subscribe", map[string]any{"subscriptions": subs})
	if err != nil {
		return nil, err
	}
	conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	resp, err := readResponse(r)
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("events.subscribe: %w", err)
	}
	var ack struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(resp.Result, &ack) != nil || ack.Type != "subscription_started" {
		conn.Close()
		return nil, fmt.Errorf("herdr: unexpected subscribe reply %s", resp.Result)
	}
	conn.SetReadDeadline(time.Time{})

	s := &Stream{events: make(chan Event, 256), done: make(chan struct{})}
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	go func() {
		defer close(s.done)
		defer close(s.events)
		defer stop()
		defer conn.Close()
		for {
			line, err := readLine(r)
			if err != nil {
				if ctx.Err() != nil {
					err = ctx.Err()
				}
				s.err = err
				return
			}
			var ev Event
			if json.Unmarshal(line, &ev) != nil || ev.Name == "" {
				continue
			}
			if ev.Name == "events_lost" {
				s.err = ErrEventsLost
				return
			}
			select {
			case s.events <- ev:
			case <-ctx.Done():
				s.err = ctx.Err()
				return
			}
		}
	}()
	return s, nil
}
