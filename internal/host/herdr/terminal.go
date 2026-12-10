package herdr

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/sysproc"
)

// Terminal streams are only reachable through the herdr command line
// (docs/architecture.md §5.2): `herdr terminal session observe|control`
// prints one JSON message per line and, for control, reads commands from
// stdin.

// TerminalOptions starts one stream.
type TerminalOptions struct {
	// Binary is the herdr executable; Socket, when set, is passed as
	// HERDR_SOCKET_PATH so the stream reaches the same server.
	Binary string
	Socket string
	// Target is a pane id.
	Target     string
	Cols, Rows int
	Control    bool
	Takeover   bool
}

// TerminalMessage is one line of the stream's output.
type TerminalMessage struct {
	// "terminal.frame" or "terminal.closed".
	Type   string
	Seq    uint64
	Width  int
	Height int
	Full   bool
	Bytes  []byte
	Reason string
}

// Closed reasons that herdr reports.
const (
	ClosedBusy  = "already has an attached client"
	ClosedTaken = "taken over"
)

// Terminal is a running stream.
type Terminal struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	msgs   chan TerminalMessage
	done   chan struct{}
	err    error
	stderr strings.Builder

	writeMu sync.Mutex // keep command lines ordered
	mu      sync.Mutex // state only, never held during a pipe write
	closed  bool
}

// FindBinary locates herdr: on PATH, else in the usual install places
// (services start with a minimal PATH).
func FindBinary() (string, error) {
	name := "herdr"
	if runtime.GOOS == "windows" {
		name = "herdr.exe"
	}
	if p, err := exec.LookPath(name); err == nil {
		return p, nil
	}
	var dirs []string
	if home, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs, filepath.Join(home, ".local", "bin"), filepath.Join(home, ".cargo", "bin"), filepath.Join(home, ".herdr", "bin"))
	}
	dirs = append(dirs, "/opt/homebrew/bin", "/usr/local/bin", "/usr/bin")
	for _, d := range dirs {
		p := filepath.Join(d, name)
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p, nil
		}
	}
	return "", fmt.Errorf("herdr: %s not found on PATH", name)
}

// StartTerminal runs a stream. It ends when the process exits; Close kills
// it.
func StartTerminal(ctx context.Context, o TerminalOptions) (*Terminal, error) {
	mode := "observe"
	if o.Control {
		mode = "control"
	}
	args := []string{"terminal", "session", mode, o.Target}
	if o.Control && o.Takeover {
		args = append(args, "--takeover")
	}
	if o.Cols > 0 && o.Rows > 0 {
		args = append(args, "--cols", strconv.Itoa(o.Cols), "--rows", strconv.Itoa(o.Rows))
	}
	cmd := exec.Command(o.Binary, args...)
	sysproc.HideWindow(cmd)
	if o.Socket != "" {
		cmd.Env = append(os.Environ(), "HERDR_SOCKET_PATH="+o.Socket)
	}
	t := &Terminal{cmd: cmd, msgs: make(chan TerminalMessage, 64), done: make(chan struct{})}
	cmd.Stderr = &limitedWriter{b: &t.stderr, max: 4 << 10}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if o.Control {
		if t.stdin, err = cmd.StdinPipe(); err != nil {
			return nil, err
		}
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("herdr terminal %s: %w", mode, err)
	}
	stop := context.AfterFunc(ctx, t.Close)
	go func() {
		defer close(t.done)
		defer stop()
		defer close(t.msgs)
		t.read(out)
		t.err = cmd.Wait()
	}()
	return t, nil
}

func (t *Terminal) read(r io.Reader) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 64<<20)
	for sc.Scan() {
		var m struct {
			Type   string `json:"type"`
			Seq    uint64 `json:"seq"`
			Width  int    `json:"width"`
			Height int    `json:"height"`
			Full   bool   `json:"full"`
			Bytes  string `json:"bytes"`
			Reason string `json:"reason"`
		}
		if json.Unmarshal(sc.Bytes(), &m) != nil {
			continue
		}
		msg := TerminalMessage{Type: m.Type, Seq: m.Seq, Width: m.Width, Height: m.Height, Full: m.Full, Reason: m.Reason}
		if m.Bytes != "" {
			b, err := base64.StdEncoding.DecodeString(m.Bytes)
			if err != nil {
				continue
			}
			msg.Bytes = b
		}
		t.msgs <- msg
	}
}

// Messages yields the stream's output; it closes when the process exits.
func (t *Terminal) Messages() <-chan TerminalMessage { return t.msgs }

// Done closes when the process has exited.
func (t *Terminal) Done() <-chan struct{} { return t.done }

// Err is the process's exit error and stderr, after Done.
func (t *Terminal) Err() error {
	if t.err == nil {
		return nil
	}
	if s := strings.TrimSpace(t.stderr.String()); s != "" {
		return fmt.Errorf("%w: %s", t.err, s)
	}
	return t.err
}

func (t *Terminal) send(v any) error {
	if t.stdin == nil {
		return errors.New("herdr: not a control stream")
	}
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	t.writeMu.Lock()
	defer t.writeMu.Unlock()
	t.mu.Lock()
	closed := t.closed
	t.mu.Unlock()
	if closed {
		return errors.New("herdr: terminal stream closed")
	}
	_, err = t.stdin.Write(append(b, '\n'))
	return err
}

// Input types bytes into the pane.
func (t *Terminal) Input(data []byte) error {
	return t.send(map[string]any{"type": "terminal.input", "bytes": base64.StdEncoding.EncodeToString(data)})
}

// Resize sets the pane's size.
func (t *Terminal) Resize(cols, rows int) error {
	return t.send(map[string]any{"type": "terminal.resize", "cols": cols, "rows": rows})
}

// Scroll moves the pane's scrollback; negative lines scroll up.
func (t *Terminal) Scroll(lines int) error {
	dir := "down"
	if lines < 0 {
		dir, lines = "up", -lines
	}
	return t.send(map[string]any{"type": "terminal.scroll", "direction": dir, "lines": lines})
}

// Release gives the pane back and waits briefly for the process to exit.
func (t *Terminal) Release() {
	deadline := make(chan struct{})
	timer := time.AfterFunc(2*time.Second, func() {
		t.Close()
		close(deadline)
	})
	defer timer.Stop()
	if t.send(map[string]any{"type": "terminal.release"}) == nil {
		select {
		case <-t.done:
		case <-deadline:
		}
		return
	}
	t.Close()
}

// Close kills the process. herdr gives the pane back when its client goes.
func (t *Terminal) Close() {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return
	}
	t.closed = true
	t.mu.Unlock()
	// Kill the reader before closing the pipe, which can otherwise wait
	// on a blocked write on some platforms.
	if t.cmd.Process != nil {
		t.cmd.Process.Kill()
	}
	if t.stdin != nil {
		t.stdin.Close()
	}
}

// limitedWriter keeps the start of a stream.
type limitedWriter struct {
	mu  sync.Mutex
	b   *strings.Builder
	max int
}

func (w *limitedWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if room := w.max - w.b.Len(); room > 0 {
		w.b.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}

// PaneSize returns a pane's size from the layout of its tab.
func (c *Client) PaneSize(ctx context.Context, paneID string) (cols, rows int, err error) {
	var out struct {
		Layout Layout `json:"layout"`
	}
	if err := c.call(ctx, "pane.layout", map[string]any{"pane_id": paneID}, &out); err != nil {
		return 0, 0, err
	}
	for _, p := range out.Layout.Panes {
		if p.PaneID == paneID {
			return p.Rect.Width, p.Rect.Height, nil
		}
	}
	return 0, 0, fmt.Errorf("herdr: pane %s not in its layout", paneID)
}
