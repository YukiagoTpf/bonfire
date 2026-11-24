// Package client attaches the daemon to a running holder.
package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"sync"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/holder/discovery"
	"github.com/YukiagoTpf/bonfire/internal/holder/protocol"
	"github.com/YukiagoTpf/bonfire/internal/holder/spool"
)

type StreamID string

const (
	StreamStdout StreamID = "stdout"
	StreamStderr StreamID = "stderr"
	StreamExit   StreamID = "exit"
)

type Frame struct {
	Seq    uint64
	Stream StreamID
	At     time.Time
	Data   []byte
}

// Transport intentionally matches runtime.Transport. internal/runtime is not
// on this branch yet; the runtime can adopt this implementation without an
// adapter once it lands.
type Transport interface {
	Write(ctx context.Context, p []byte) error
	CloseStdin() error
	Frames() <-chan Frame
	Ack(seq uint64) error
	HolderVersion() string
	Capabilities() []string
	Detach() error
	Terminate(ctx context.Context, force bool) error
}

var (
	ErrVersionMismatch = errors.New("holder: incompatible version")
	ErrReplayGap       = errors.New("holder: requested frames are no longer available")
)

type Options struct {
	LastAckSeq uint64
	// Deprecated: holder binary versions are reported, not used as an
	// attachment compatibility gate. ProtocolVersion carries compatibility.
	RequiredHolderVersion string
}

type Client struct {
	conn          net.Conn
	encoder       *json.Encoder
	decoder       *json.Decoder
	writeMu       sync.Mutex
	frames        chan Frame
	done          chan struct{}
	holderVersion string
	capabilities  []string
	detachOnce    sync.Once
	errMu         sync.Mutex
	err           error
}

func Connect(ctx context.Context, metadata discovery.Metadata, options Options) (*Client, error) {
	if metadata.Status != discovery.StatusRunning {
		return nil, fmt.Errorf("holder %s is not running", metadata.HolderID)
	}
	dialer := net.Dialer{}
	conn, err := dialer.DialContext(ctx, "unix", metadata.Socket)
	if err != nil {
		return nil, err
	}
	fail := func(err error) (*Client, error) {
		_ = conn.Close()
		return nil, err
	}
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	decoder := json.NewDecoder(conn)
	encoder := json.NewEncoder(conn)
	var greeting protocol.Greeting
	if err := decoder.Decode(&greeting); err != nil {
		return fail(err)
	}
	if greeting.Type != "greeting" || !protocol.Compatible(greeting.ProtocolVersion) {
		return fail(fmt.Errorf("%w: protocol %d", ErrVersionMismatch, greeting.ProtocolVersion))
	}
	if greeting.HolderID != metadata.HolderID {
		return fail(fmt.Errorf("holder identity changed: metadata %s, greeting %s", metadata.HolderID, greeting.HolderID))
	}
	if options.LastAckSeq > greeting.NewestSeq || options.LastAckSeq+1 < greeting.OldestSeq {
		return fail(fmt.Errorf("%w: last ack %d, available %d..%d", ErrReplayGap, options.LastAckSeq, greeting.OldestSeq, greeting.NewestSeq))
	}
	if err := encoder.Encode(protocol.ClientMessage{Type: "hello", ProtocolVersion: protocol.Version, LastSeq: options.LastAckSeq}); err != nil {
		return fail(err)
	}
	_ = conn.SetDeadline(time.Time{})
	client := &Client{
		conn:          conn,
		encoder:       encoder,
		decoder:       decoder,
		frames:        make(chan Frame, 64),
		done:          make(chan struct{}),
		holderVersion: greeting.HolderVersion,
		capabilities:  append([]string(nil), greeting.Capabilities...),
	}
	go client.readFrames(options.LastAckSeq)
	return client, nil
}

// ReadCompleted replays a retained spool without a live holder process. The
// caller persists its own checkpoint before deleting the retained session
// through its normal lifecycle management.
func ReadCompleted(entry discovery.Entry, after uint64) ([]Frame, error) {
	if entry.Metadata.Status != discovery.StatusCompletedUnacked && entry.Metadata.Status != discovery.StatusTerminated {
		return nil, fmt.Errorf("holder %s has no retained completed output", entry.Metadata.HolderID)
	}
	store, err := spool.OpenExisting(filepath.Join(entry.SessionDir, "records.log"))
	if err != nil {
		return nil, err
	}
	defer store.Close()
	var frames []Frame
	cursor := after
	for {
		records, err := store.ReadAfter(cursor, 256<<10)
		if err != nil {
			return nil, err
		}
		if len(records) == 0 {
			return frames, nil
		}
		for _, record := range records {
			frames = append(frames, Frame{
				Seq: record.Seq, Stream: StreamID(record.Stream), At: record.At,
				Data: append([]byte(nil), record.Data...),
			})
			cursor = record.Seq
		}
	}
}

// Write reports socket errors synchronously. A holder-side queue rejection is
// delivered as a stderr frame so a full queue cannot hide a later terminate.
func (c *Client) Write(ctx context.Context, p []byte) error {
	return c.write(ctx, protocol.ClientMessage{Type: "input", Data: append([]byte(nil), p...)})
}

func (c *Client) CloseStdin() error {
	return c.write(context.Background(), protocol.ClientMessage{Type: "close_stdin"})
}

func (c *Client) Frames() <-chan Frame { return c.frames }

func (c *Client) Ack(seq uint64) error {
	return c.write(context.Background(), protocol.ClientMessage{Type: "ack", Seq: seq})
}

func (c *Client) HolderVersion() string { return c.holderVersion }

func (c *Client) Capabilities() []string {
	return append([]string(nil), c.capabilities...)
}

// Detach only closes the daemon side of the socket. It deliberately does not
// send close_stdin: Pi treats stdin EOF as permission to abandon a running turn.
func (c *Client) Detach() error {
	var err error
	c.detachOnce.Do(func() {
		close(c.done)
		err = c.conn.Close()
	})
	return err
}

func (c *Client) Terminate(ctx context.Context, force bool) error {
	message := protocol.ClientMessage{Type: "terminate", Force: force}
	if !force {
		grace := 5 * time.Second
		if deadline, ok := ctx.Deadline(); ok {
			if remaining := time.Until(deadline); remaining > 0 && remaining < grace {
				grace = remaining
			}
		}
		message.GraceMillis = grace.Milliseconds()
	}
	return c.write(ctx, message)
}

func (c *Client) Err() error {
	c.errMu.Lock()
	defer c.errMu.Unlock()
	return c.err
}

func (c *Client) readFrames(lastSeq uint64) {
	defer close(c.frames)
	expected := lastSeq + 1
	for {
		var record protocol.Record
		if err := c.decoder.Decode(&record); err != nil {
			if !isClosedConnection(err) {
				c.setErr(err)
			}
			return
		}
		if record.Type != "record" || record.Seq != expected {
			c.setErr(fmt.Errorf("holder frame sequence: got %d, want %d", record.Seq, expected))
			return
		}
		expected++
		frame := Frame{Seq: record.Seq, Stream: StreamID(record.Stream), At: record.At, Data: append([]byte(nil), record.Data...)}
		select {
		case c.frames <- frame:
		case <-c.done:
			return
		}
		if frame.Stream == StreamExit {
			return
		}
	}
}

func (c *Client) write(ctx context.Context, message protocol.ClientMessage) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if deadline, ok := ctx.Deadline(); ok {
		_ = c.conn.SetWriteDeadline(deadline)
		defer c.conn.SetWriteDeadline(time.Time{})
	}
	return c.encoder.Encode(message)
}

func (c *Client) setErr(err error) {
	c.errMu.Lock()
	defer c.errMu.Unlock()
	if c.err == nil {
		c.err = err
	}
}

func isClosedConnection(err error) bool {
	return errors.Is(err, net.ErrClosed) || errors.Is(err, io.EOF)
}

var _ Transport = (*Client)(nil)
