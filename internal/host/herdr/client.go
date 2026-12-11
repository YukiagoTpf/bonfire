// Package herdr talks to a local herdr server over its JSON socket API
// (docs/architecture.md §5.2).
//
// The API is newline-delimited JSON with one request per connection, except
// for events.subscribe and the waits, which keep the connection open.
package herdr

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"sync/atomic"
	"time"
)

// maxLine bounds one reply line; snapshots of big sessions and 1000-line
// reads stay well below this.
const maxLine = 32 << 20

// Error is an error reply from herdr.
type Error struct {
	Code    string
	Message string
}

func (e *Error) Error() string { return "herdr: " + e.Code + ": " + e.Message }

// IsCode reports whether err is a herdr error with the given code.
func IsCode(err error, code string) bool {
	var he *Error
	return errors.As(err, &he) && he.Code == code
}

// Client is a herdr API client. It is safe for concurrent use.
type Client struct {
	// Path is the socket path; on Windows the pipe is derived from it.
	Path string
	ids  atomic.Uint64
}

// New returns a client for the given socket path.
func New(path string) *Client { return &Client{Path: path} }

// DefaultSocketPath returns where the default herdr session listens, honoring
// HERDR_SOCKET_PATH and XDG_CONFIG_HOME like herdr does.
func DefaultSocketPath() (string, error) {
	if p := os.Getenv("HERDR_SOCKET_PATH"); p != "" {
		return p, nil
	}
	if runtime.GOOS == "windows" {
		dir, err := os.UserConfigDir() // %APPDATA%
		if err != nil {
			return "", err
		}
		return filepath.Join(dir, "herdr", "herdr.sock"), nil
	}
	if x := os.Getenv("XDG_CONFIG_HOME"); x != "" {
		return filepath.Join(x, "herdr", "herdr.sock"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "herdr", "herdr.sock"), nil
}

type request struct {
	ID     string `json:"id"`
	Method string `json:"method"`
	Params any    `json:"params"`
}

type response struct {
	ID     string          `json:"id"`
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// open dials and writes the request right away: herdr adds ~100 ms when the
// request line arrives later than about a millisecond after connecting.
func (c *Client) open(ctx context.Context, method string, params any) (net.Conn, *bufio.Reader, error) {
	if params == nil {
		params = struct{}{}
	}
	line, err := json.Marshal(request{ID: "b" + strconv.FormatUint(c.ids.Add(1), 10), Method: method, Params: params})
	if err != nil {
		return nil, nil, err
	}
	line = append(line, '\n')
	conn, err := dial(ctx, c.Path)
	if err != nil {
		return nil, nil, fmt.Errorf("herdr: connect: %w", err)
	}
	if _, err := conn.Write(line); err != nil {
		conn.Close()
		return nil, nil, fmt.Errorf("herdr: write %s: %w", method, err)
	}
	return conn, bufio.NewReaderSize(conn, 64<<10), nil
}

func readResponse(r *bufio.Reader) (*response, error) {
	line, err := readLine(r)
	if err != nil {
		return nil, err
	}
	var resp response
	if err := json.Unmarshal(line, &resp); err != nil {
		return nil, fmt.Errorf("herdr: bad reply: %w", err)
	}
	if resp.Error != nil {
		return nil, &Error{Code: resp.Error.Code, Message: resp.Error.Message}
	}
	return &resp, nil
}

func readLine(r *bufio.Reader) ([]byte, error) {
	var buf []byte
	for {
		chunk, isPrefix, err := r.ReadLine()
		if err != nil {
			return nil, err
		}
		buf = append(buf, chunk...)
		if len(buf) > maxLine {
			return nil, fmt.Errorf("herdr: reply line over %d bytes", maxLine)
		}
		if !isPrefix {
			return buf, nil
		}
	}
}

// call performs one request and decodes the result object into out.
func (c *Client) call(ctx context.Context, method string, params, out any) error {
	return c.callWithPeer(ctx, method, params, out, nil)
}

func (c *Client) callWithPeer(ctx context.Context, method string, params, out any, peer *string) error {
	conn, r, err := c.open(ctx, method, params)
	if err != nil {
		return err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.SetDeadline(time.Unix(1, 0)) })
	defer stop()

	resp, err := readResponse(r)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("%s: %w", method, err)
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(resp.Result, out); err != nil {
		return fmt.Errorf("herdr: decode %s: %w", method, err)
	}
	if peer != nil {
		*peer = serverIdentity(conn)
	}
	return nil
}

func (c *Client) Ping(ctx context.Context) (*Pong, error) {
	var out Pong
	return &out, c.call(ctx, "ping", nil, &out)
}

func (c *Client) Snapshot(ctx context.Context) (*Snapshot, error) {
	var out struct {
		Snapshot Snapshot `json:"snapshot"`
	}
	var peer string
	if err := c.callWithPeer(ctx, "session.snapshot", nil, &out, &peer); err != nil {
		return nil, err
	}
	out.Snapshot.ServerIdentity = peer
	return &out.Snapshot, nil
}

func (c *Client) WorkspaceCreate(ctx context.Context, p WorkspaceCreate) (*Created, error) {
	var out Created
	return &out, c.call(ctx, "workspace.create", p, &out)
}

func (c *Client) TabCreate(ctx context.Context, p TabCreate) (*Created, error) {
	var out Created
	return &out, c.call(ctx, "tab.create", p, &out)
}

func (c *Client) Read(ctx context.Context, p ReadRequest) (*ReadResult, error) {
	var out struct {
		Read ReadResult `json:"read"`
	}
	if err := c.call(ctx, "pane.read", p, &out); err != nil {
		return nil, err
	}
	return &out.Read, nil
}

// SendKeys presses keys like "enter", "esc", "ctrl+c", "shift+tab".
func (c *Client) SendKeys(ctx context.Context, paneID string, keys []string) error {
	return c.call(ctx, "pane.send_keys", map[string]any{"pane_id": paneID, "keys": keys}, nil)
}

// SendInput writes text (bracketed if the app enabled bracketed paste)
// followed by keys, in one write. It does not press Enter by itself.
func (c *Client) SendInput(ctx context.Context, paneID, text string, keys []string) error {
	p := map[string]any{"pane_id": paneID, "text": text}
	if len(keys) > 0 {
		p["keys"] = keys
	}
	return c.call(ctx, "pane.send_input", p, nil)
}

func (c *Client) ProcessInfo(ctx context.Context, paneID string) (*ProcessInfo, error) {
	var out struct {
		ProcessInfo ProcessInfo `json:"process_info"`
	}
	if err := c.call(ctx, "pane.process_info", map[string]any{"pane_id": paneID}, &out); err != nil {
		return nil, err
	}
	return &out.ProcessInfo, nil
}

func (c *Client) PaneGet(ctx context.Context, paneID string) (*Pane, error) {
	var out struct {
		Pane Pane `json:"pane"`
	}
	if err := c.call(ctx, "pane.get", map[string]any{"pane_id": paneID}, &out); err != nil {
		return nil, err
	}
	return &out.Pane, nil
}

func (c *Client) AgentGet(ctx context.Context, target string) (*Agent, error) {
	var out struct {
		Agent Agent `json:"agent"`
	}
	if err := c.call(ctx, "agent.get", map[string]any{"target": target}, &out); err != nil {
		return nil, err
	}
	return &out.Agent, nil
}

// AgentPrompt pastes text into an agent's input and presses Enter. herdr
// refuses with agent_blocked while a dialog is open.
func (c *Client) AgentPrompt(ctx context.Context, target, text string) (*Agent, error) {
	var out struct {
		Agent Agent `json:"agent"`
	}
	if err := c.call(ctx, "agent.prompt", map[string]any{"target": target, "text": text}, &out); err != nil {
		return nil, err
	}
	return &out.Agent, nil
}

// AgentWait blocks until the agent is in one of the given states. It is
// level-triggered: it returns at once if the agent is already there.
func (c *Client) AgentWait(ctx context.Context, target string, until []string, timeout time.Duration) (*Agent, error) {
	p := map[string]any{"target": target}
	if len(until) > 0 {
		p["until"] = until
	}
	if timeout > 0 {
		p["timeout_ms"] = timeout.Milliseconds()
	}
	var out struct {
		Agent Agent `json:"agent"`
	}
	if err := c.call(ctx, "agent.wait", p, &out); err != nil {
		return nil, err
	}
	return &out.Agent, nil
}

// WorkspaceClose closes a workspace and everything in it.
func (c *Client) WorkspaceClose(ctx context.Context, workspaceID string) error {
	return c.call(ctx, "workspace.close", map[string]any{"workspace_id": workspaceID}, nil)
}

// PaneClose closes one pane. The tab or workspace closes with its last pane.
func (c *Client) PaneClose(ctx context.Context, paneID string) error {
	return c.call(ctx, "pane.close", map[string]any{"pane_id": paneID}, nil)
}

// PaneFocus brings a pane forward, switching to its workspace and tab, for
// the herdr clients on the computer.
func (c *Client) PaneFocus(ctx context.Context, paneID string) error {
	return c.call(ctx, "pane.focus", map[string]any{"pane_id": paneID}, nil)
}
