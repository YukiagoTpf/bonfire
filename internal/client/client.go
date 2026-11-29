// Package client is a minimal hub client, used by the command-line client
// and end-to-end tests (docs/protocol.md §3–§8).
package client

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/coder/websocket"

	"github.com/YukiagoTpf/bonfire/internal/certpin"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/secret"
	"github.com/YukiagoTpf/bonfire/internal/version"
)

// Credentials is what `bonfire kindle -device` stores.
type Credentials struct {
	HubURL   string `json:"hub_url"`
	HubID    string `json:"hub_id"`
	HubName  string `json:"hub_name"`
	DeviceID string `json:"device_id"`
	Role     string `json:"role"`
	Token    string `json:"token"`
	// The hub's certificate pin, for a self-signed hub.
	Pin string `json:"pin,omitempty"`
}

// LoadCredentials reads client credentials.
func LoadCredentials(path string) (*Credentials, error) {
	b, err := secret.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var c Credentials
	if err := json.Unmarshal(b, &c); err != nil || c.HubURL == "" || c.Token == "" {
		return nil, fmt.Errorf("credentials %s are unreadable", path)
	}
	return &c, nil
}

// SaveCredentials writes credentials readable only by the user.
func SaveCredentials(path string, c *Credentials) error {
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return secret.WriteFile(path, b)
}

// Client is one connection to a hub.
type Client struct {
	conn    *protocol.Conn
	events  chan *pb.Envelope
	Welcome *pb.Welcome
}

// Dial connects and says hello. Events arrive on Events().
func Dial(ctx context.Context, c *Credentials) (*Client, error) {
	return dial(ctx, c, false)
}

// DialSecure requires TLS to the paired origin, with no redirects.
func DialSecure(ctx context.Context, c *Credentials) (*Client, error) {
	return dial(ctx, c, true)
}

func dial(ctx context.Context, c *Credentials, secure bool) (*Client, error) {
	httpClient := certpin.Client(c.Pin)
	if secure {
		origin, err := url.Parse(c.HubURL)
		if err != nil || origin.Scheme != "https" || origin.Host == "" || origin.User != nil ||
			origin.RawQuery != "" || origin.Fragment != "" {
			return nil, fmt.Errorf("plugin secrets require a paired HTTPS hub")
		}
		strict := *httpClient
		strict.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		httpClient = &strict
	}
	u := strings.Replace(strings.Replace(c.HubURL, "https://", "wss://", 1), "http://", "ws://", 1)
	dctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	ws, _, err := websocket.Dial(dctx, u+"/v1/client", &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": {"Bonfire " + c.Token}},
		HTTPClient: httpClient,
	})
	if err != nil {
		return nil, err
	}
	cl := &Client{events: make(chan *pb.Envelope, 4096)}
	cl.conn = protocol.NewConn(protocol.NewWebSocket(ws), cl, slog.New(slog.DiscardHandler))
	go cl.conn.Run(context.WithoutCancel(ctx))
	reply, err := cl.Call(dctx, &pb.Envelope{Body: &pb.Envelope_ClientHello{ClientHello: &pb.ClientHello{
		ProtocolVersion: protocol.Version, AppVersion: version.Version, Platform: "cli/" + runtime.GOOS, DeviceId: c.DeviceID,
		Capabilities: []string{protocol.CapPlugins, protocol.CapHubPlugins},
	}}})
	if err != nil {
		cl.Close()
		if code := websocket.CloseStatus(err); code > 0 {
			return nil, fmt.Errorf("hub closed the connection (%d)", code)
		}
		return nil, err
	}
	cl.Welcome = reply.GetWelcome()
	return cl, nil
}

func (c *Client) HandleRequest(ctx context.Context, req *pb.Envelope) (*pb.Envelope, error) {
	return nil, protocol.Errorf(protocol.CodeUnsupported, "unsupported")
}

func (c *Client) HandleEvent(ctx context.Context, ev *pb.Envelope) {
	select {
	case c.events <- ev:
	case <-c.conn.Done():
	}
}

// Events are the hub's pushes in arrival order.
func (c *Client) Events() <-chan *pb.Envelope { return c.events }

// Done is closed when the connection ends.
func (c *Client) Done() <-chan struct{} { return c.conn.Done() }

// Call sends a request and waits for the reply.
func (c *Client) Call(ctx context.Context, body *pb.Envelope) (*pb.Envelope, error) {
	return c.conn.Call(ctx, body)
}

func (c *Client) Close() { c.conn.Close("bye") }

// Notify sends an event.
func (c *Client) Notify(ctx context.Context, body *pb.Envelope) error {
	return c.conn.Notify(ctx, body)
}

// Subscribe subscribes to a topic.
func (c *Client) Subscribe(ctx context.Context, topic string, since uint64, history string) error {
	_, err := c.Call(ctx, &pb.Envelope{Body: &pb.Envelope_Subscribe{Subscribe: &pb.Subscribe{Topic: topic, Since: since, History: history}}})
	return err
}

// Fleet is a client-side copy of the fleet.
type Fleet struct {
	Rev          uint64
	Machines     map[string]*pb.Machine
	Envs         map[string]*pb.Env
	Sessions     map[string]*pb.SessionSummary
	Interactions map[string]*pb.Interaction
}

func NewFleet() *Fleet {
	return &Fleet{Machines: map[string]*pb.Machine{}, Envs: map[string]*pb.Env{}, Sessions: map[string]*pb.SessionSummary{}, Interactions: map[string]*pb.Interaction{}}
}

// Apply applies a FleetUpdate.
func (f *Fleet) Apply(u *pb.FleetUpdate) {
	if u.Full {
		*f = *NewFleet()
	}
	f.Rev = u.Rev
	for _, m := range u.Machines {
		f.Machines[m.MachineId] = m
	}
	for _, e := range u.Envs {
		f.Envs[e.MachineId+"/"+e.EnvId] = e
	}
	for _, s := range u.Sessions {
		f.Sessions[Key(s.Ref)] = s
	}
	for _, ix := range u.Interactions {
		f.Interactions[ix.Id] = ix
	}
	for _, d := range u.Deleted {
		switch d.Kind {
		case "machine":
			delete(f.Machines, d.Key)
		case "env":
			delete(f.Envs, d.Key)
		case "session":
			delete(f.Sessions, d.Key)
		case "interaction":
			delete(f.Interactions, d.Key)
		}
	}
}

// Key is "<machine>/<env>/<session>".
func Key(r *pb.SessionRef) string {
	return r.GetMachineId() + "/" + r.GetEnvId() + "/" + r.GetSessionId()
}

// LoadFleet subscribes to the fleet and returns its first snapshot.
func (c *Client) LoadFleet(ctx context.Context) (*Fleet, error) {
	if err := c.Subscribe(ctx, "fleet", 0, ""); err != nil {
		return nil, err
	}
	for {
		select {
		case ev := <-c.events:
			if u := ev.GetFleetUpdate(); u != nil {
				f := NewFleet()
				f.Apply(u)
				return f, nil
			}
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-c.Done():
			return nil, fmt.Errorf("connection closed")
		}
	}
}

// FindSession resolves a user's query: a full key, a session id, a prefix
// of the agent's session id, or a piece of the title. Running sessions win
// over ended ones.
func (f *Fleet) FindSession(q string) (*pb.SessionSummary, error) {
	q = strings.TrimSpace(q)
	if s := f.Sessions[q]; s != nil {
		return s, nil
	}
	var hits []*pb.SessionSummary
	lq := strings.ToLower(q)
	for _, s := range f.Sessions {
		sid := s.Ref.SessionId
		_, agentID, _ := strings.Cut(sid, ":")
		if sid == q || strings.HasPrefix(agentID, q) || strings.HasPrefix(sid, q) || strings.Contains(strings.ToLower(s.Title), lq) {
			hits = append(hits, s)
		}
	}
	if len(hits) > 1 {
		var live []*pb.SessionSummary
		for _, s := range hits {
			if s.HostStatus != pb.HostStatus_HOST_STATUS_NOT_RUNNING {
				live = append(live, s)
			}
		}
		if len(live) > 0 {
			hits = live
		}
	}
	switch len(hits) {
	case 1:
		return hits[0], nil
	case 0:
		return nil, fmt.Errorf("no session matches %q", q)
	}
	var names []string
	for _, s := range hits {
		names = append(names, fmt.Sprintf("%s (%s)", s.Ref.SessionId, s.Title))
	}
	sort.Strings(names)
	return nil, fmt.Errorf("%q matches several sessions: %s", q, strings.Join(names, ", "))
}

// FindMachine resolves a machine by id or name.
func (f *Fleet) FindMachine(q string) (*pb.Machine, error) {
	var hits []*pb.Machine
	for _, m := range f.Machines {
		if m.MachineId == q || strings.EqualFold(m.Name, q) {
			hits = append(hits, m)
		}
	}
	if len(hits) != 1 {
		return nil, fmt.Errorf("no single machine matches %q", q)
	}
	return hits[0], nil
}
