package daemon

import (
	"context"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/host/herdr"
)

// Host is the part of herdr the daemon uses; tests substitute a fake.
type Host interface {
	Ping(ctx context.Context) (*herdr.Pong, error)
	Snapshot(ctx context.Context) (*herdr.Snapshot, error)
	// Watch streams events; the channel closes when the stream ends.
	Watch(ctx context.Context, subs []herdr.Subscription) (<-chan herdr.Event, error)
	ProcessInfo(ctx context.Context, paneID string) (*herdr.ProcessInfo, error)
	PaneGet(ctx context.Context, paneID string) (*herdr.Pane, error)
	Read(ctx context.Context, p herdr.ReadRequest) (*herdr.ReadResult, error)
	SendKeys(ctx context.Context, paneID string, keys []string) error
	SendInput(ctx context.Context, paneID, text string, keys []string) error
	AgentPrompt(ctx context.Context, target, text string) (*herdr.Agent, error)
	AgentWait(ctx context.Context, target string, until []string, timeout time.Duration) (*herdr.Agent, error)
	WorkspaceCreate(ctx context.Context, p herdr.WorkspaceCreate) (*herdr.Created, error)
	TabCreate(ctx context.Context, p herdr.TabCreate) (*herdr.Created, error)
	PaneClose(ctx context.Context, paneID string) error
	PaneFocus(ctx context.Context, paneID string) error
}

// herdrHost adapts herdr.Client to Host.
type herdrHost struct{ *herdr.Client }

// NewHerdrHost wraps a herdr client.
func NewHerdrHost(c *herdr.Client) Host { return herdrHost{c} }

func (h herdrHost) Watch(ctx context.Context, subs []herdr.Subscription) (<-chan herdr.Event, error) {
	s, err := h.Subscribe(ctx, subs)
	if err != nil {
		return nil, err
	}
	return s.Events(), nil
}
