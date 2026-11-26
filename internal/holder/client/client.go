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
	"sync/atomic"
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
	// FromNewest connects at the holder's greeting.NewestSeq instead of
	// LastAckSeq, skipping all spooled replay. Used for control-only operations
	// (such as terminating an untracked or degraded holder) that must succeed
	// even after spool compaction has advanced OldestSeq past 1.
	FromNewest bool
	// Deprecated: holder binary versions are reported, not used as an
	// attachment compatibility gate. ProtocolVersion carries compatibility.
	RequiredHolderVersion string
	// OnHolderError is told the holder's errors that answer no pending
	// Write (HolderError). It runs on the goroutine reading the socket and
	// must return quickly. Nil drops them.
	OnHolderError func(HolderError)
}

// HolderError is an error the holder reports on its own, apart from the
// agent's output (protocol.HolderError): an input it accepted but could
// not write to the agent's stdin (Kind protocol.ErrorStdinWriteFailed;
// WriteID is that Write's when it was made on this Client, else 0), a
// close_stdin it refused, or a message it does not know.
type HolderError struct {
	Kind    string
	WriteID uint64
	Message string
}

func (e HolderError) Error() string {
	return fmt.Sprintf("holder: %s: %s", e.Kind, e.Message)
}

// maxQueuedFrameBytes bounds the frames read off the socket that the
// consumer has not taken from Frames yet. The reader keeps reading below
// it, so the holder's answers to Write get through while the consumer is
// busy (for example in that Write); only past it does the socket push back.
const maxQueuedFrameBytes = 16 << 20

// maxQueuedFrameBytesForAnswer is how far the reader goes past
// maxQueuedFrameBytes while a Write waits for its answer: a consumer that
// holds on to the frames while it writes (a replay after a restart, say)
// still gets the answer, which the holder writes before its next record,
// so it lies a socket buffer and a record or two further on. If it is not
// there by this bound the waiting Writes fail with ErrAnswerBehindOutput
// instead of waiting for frames nobody takes.
const maxQueuedFrameBytesForAnswer = 64 << 20

// ErrAnswerBehindOutput is a Write whose answer did not come within
// maxQueuedFrameBytesForAnswer of output the consumer has not taken from
// Frames. The holder may well have taken the input.
var ErrAnswerBehindOutput = errors.New("holder: no answer to the write within 64 MiB of output not taken from Frames; the input may have been accepted")

// ErrNotSent marks a Write that never reached the socket: the connection's
// reader had already stopped, or ctx ended before the input was written. It is
// wrapped together with the underlying error (net.ErrClosed, ctx.Err()), so
// errors.Is still matches those; a caller can tell "not delivered" from "may
// have been delivered" with errors.Is(err, ErrNotSent).
var ErrNotSent = errors.New("holder: input not sent")

// queuedFrameOverhead is counted for every queued frame besides its data.
const queuedFrameOverhead = 64

type Client struct {
	conn          net.Conn
	encoder       *json.Encoder
	decoder       *json.Decoder
	writeMu       sync.Mutex
	frames        chan Frame
	done          chan struct{}
	holderVersion string
	capabilities  []string
	nextWriteID   atomic.Uint64
	onHolderError func(HolderError)

	// readDone is closed when the reader stops: no answer comes after it.
	readDone      chan struct{}
	pendingMu     sync.Mutex
	pendingWrites map[uint64]chan error
	readClosed    bool // under pendingMu; set before readDone closes

	// queue holds frames between the reader and forwardFrames.
	queueMu    sync.Mutex
	queue      []Frame
	queueBytes int
	queueEnded bool
	queueWake  chan struct{}
	spaceWake  chan struct{}

	detachOnce sync.Once
	errMu      sync.Mutex
	err        error
}

type WriteError struct {
	Kind    string
	WriteID uint64
	Message string
}

func (e *WriteError) Error() string {
	return fmt.Sprintf("holder write %d: %s: %s", e.WriteID, e.Kind, e.Message)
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
	startSeq := options.LastAckSeq
	if options.FromNewest {
		startSeq = greeting.NewestSeq
	} else if startSeq > greeting.NewestSeq || startSeq+1 < greeting.OldestSeq {
		return fail(fmt.Errorf("%w: last ack %d, available %d..%d", ErrReplayGap, startSeq, greeting.OldestSeq, greeting.NewestSeq))
	}
	var clientCapabilities []string
	if protocol.HasCapability(greeting.Capabilities, "input_result") {
		clientCapabilities = []string{"input_result"}
	}
	if err := encoder.Encode(protocol.ClientMessage{Type: "hello", ProtocolVersion: protocol.Version, LastSeq: startSeq, Capabilities: clientCapabilities}); err != nil {
		return fail(err)
	}
	_ = conn.SetDeadline(time.Time{})
	client := &Client{
		conn:          conn,
		encoder:       encoder,
		decoder:       decoder,
		frames:        make(chan Frame, 64),
		done:          make(chan struct{}),
		readDone:      make(chan struct{}),
		holderVersion: greeting.HolderVersion,
		capabilities:  append([]string(nil), greeting.Capabilities...),
		onHolderError: options.OnHolderError,
		pendingWrites: make(map[uint64]chan error),
		queueWake:     make(chan struct{}, 1),
		spaceWake:     make(chan struct{}, 1),
	}
	go client.readMessages(startSeq)
	go client.forwardFrames()
	return client, nil
}

// ReadCompleted replays a retained spool without a live holder process. The
// caller persists its own checkpoint before deleting the retained session
// through its normal lifecycle management.
func ReadCompleted(entry discovery.Entry, after uint64) ([]Frame, error) {
	retained := entry.Metadata.Status == discovery.StatusCompletedUnacked || entry.Metadata.Status == discovery.StatusTerminated
	if entry.Metadata.Status == discovery.StatusRunning && !discovery.HolderAlive(entry.Metadata) {
		retained = true
	}
	if !retained {
		return nil, fmt.Errorf("holder %s has no retained completed output", entry.Metadata.HolderID)
	}
	store, err := spool.OpenExisting(filepath.Join(entry.SessionDir, discovery.SpoolName))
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

// Write waits for holders that advertise input_result, so queue rejection is
// returned to the exact call that supplied the rejected input. While it
// waits the reader takes output past the usual bound to reach the answer
// (maxQueuedFrameBytesForAnswer); a consumer need not read Frames for it.
//
// p is one or more whole messages: the holder takes or refuses each Write
// as a whole (runtime.Transport.Write).
func (c *Client) Write(ctx context.Context, p []byte) error {
	message := protocol.ClientMessage{Type: "input", Data: append([]byte(nil), p...)}
	if !protocol.HasCapability(c.capabilities, "input_result") {
		return c.write(ctx, message)
	}
	message.WriteID = c.nextWriteID.Add(1)
	result := make(chan error, 1)
	c.pendingMu.Lock()
	if c.readClosed {
		// Nothing reads the holder's answer any more.
		c.pendingMu.Unlock()
		return fmt.Errorf("%w: %w", ErrNotSent, net.ErrClosed)
	}
	c.pendingWrites[message.WriteID] = result
	c.pendingMu.Unlock()
	// A reader stopped at maxQueuedFrameBytes reads on for the answer.
	wake(c.spaceWake)
	if err := c.write(ctx, message); err != nil {
		c.removePending(message.WriteID)
		return err
	}
	select {
	case err := <-result:
		return err
	case <-ctx.Done():
		c.removePending(message.WriteID)
		return ctx.Err()
	case <-c.readDone:
		// failPending answers before readDone closes; an answer that came
		// first wins over the closed connection.
		select {
		case err := <-result:
			return err
		default:
		}
		c.removePending(message.WriteID)
		return net.ErrClosed
	case <-c.done:
		c.removePending(message.WriteID)
		return net.ErrClosed
	}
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

// readMessages reads the socket: answers to Write go to the waiting call
// at once, records to the queue forwardFrames hands to Frames. It never
// waits on the consumer below maxQueuedFrameBytes, or below
// maxQueuedFrameBytesForAnswer while a Write waits, so an answer is not
// stuck behind records nobody takes yet.
func (c *Client) readMessages(lastSeq uint64) {
	defer func() {
		c.failPending(net.ErrClosed)
		c.endQueue()
	}()
	expected := lastSeq + 1
	for {
		var raw json.RawMessage
		if err := c.decoder.Decode(&raw); err != nil {
			if !isClosedConnection(err) {
				c.setErr(err)
			}
			return
		}
		var header struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal(raw, &header); err != nil {
			c.setErr(err)
			return
		}
		switch header.Type {
		case "write_accepted":
			var accepted protocol.WriteAccepted
			if err := json.Unmarshal(raw, &accepted); err != nil {
				c.setErr(err)
				return
			}
			c.completeWrite(accepted.WriteID, nil)
			continue
		case "holder_error":
			var holderErr protocol.HolderError
			if err := json.Unmarshal(raw, &holderErr); err != nil {
				c.setErr(err)
				return
			}
			// Only an answer kind finishes a Write: an error about an
			// accepted input (stdin_write_failed) is not its answer, even
			// with its write id.
			answered := protocol.AnswersInput(holderErr.Kind) &&
				c.completeWrite(holderErr.WriteID, &WriteError{Kind: holderErr.Kind, WriteID: holderErr.WriteID, Message: holderErr.Message})
			if !answered && c.onHolderError != nil {
				c.onHolderError(HolderError{Kind: holderErr.Kind, WriteID: holderErr.WriteID, Message: holderErr.Message})
			}
			continue
		}
		var record protocol.Record
		if err := json.Unmarshal(raw, &record); err != nil {
			c.setErr(err)
			return
		}
		if record.Type != "record" || record.Seq != expected {
			c.setErr(fmt.Errorf("holder frame sequence: got %d, want %d", record.Seq, expected))
			return
		}
		expected++
		frame := Frame{Seq: record.Seq, Stream: StreamID(record.Stream), At: record.At, Data: append([]byte(nil), record.Data...)}
		if !c.enqueue(frame) {
			return
		}
		if frame.Stream == StreamExit {
			return
		}
	}
}

// enqueue queues a frame for Frames, waiting only while the queue is over
// maxQueuedFrameBytes, or over maxQueuedFrameBytesForAnswer while a Write
// waits for its answer. It is false once the client is detached.
func (c *Client) enqueue(frame Frame) bool {
	cost := len(frame.Data) + queuedFrameOverhead
	for {
		waiting := c.writesWaiting()
		limit := maxQueuedFrameBytes
		if waiting {
			limit = maxQueuedFrameBytesForAnswer
		}
		c.queueMu.Lock()
		if c.queueBytes == 0 || c.queueBytes+cost <= limit {
			c.queue = append(c.queue, frame)
			c.queueBytes += cost
			c.queueMu.Unlock()
			wake(c.queueWake)
			return true
		}
		c.queueMu.Unlock()
		if waiting {
			// The answer is not within reach; do not read on without end.
			c.failWaitingWrites(ErrAnswerBehindOutput)
			continue
		}
		select {
		case <-c.spaceWake:
		case <-c.done:
			return false
		}
	}
}

// writesWaiting reports whether a Write waits for its answer.
func (c *Client) writesWaiting() bool {
	c.pendingMu.Lock()
	defer c.pendingMu.Unlock()
	return len(c.pendingWrites) > 0
}

// failWaitingWrites answers every waiting Write with err; later ones wait
// as usual.
func (c *Client) failWaitingWrites(err error) {
	c.pendingMu.Lock()
	pending := c.pendingWrites
	c.pendingWrites = make(map[uint64]chan error)
	c.pendingMu.Unlock()
	for _, result := range pending {
		result <- err
	}
}

// endQueue tells forwardFrames that no frame follows the queued ones.
func (c *Client) endQueue() {
	c.queueMu.Lock()
	c.queueEnded = true
	c.queueMu.Unlock()
	wake(c.queueWake)
}

// forwardFrames hands queued frames to Frames in order and closes it after
// the last one, or when the client is detached.
func (c *Client) forwardFrames() {
	defer close(c.frames)
	for {
		c.queueMu.Lock()
		if len(c.queue) == 0 {
			ended := c.queueEnded
			c.queueMu.Unlock()
			if ended {
				return
			}
			select {
			case <-c.queueWake:
			case <-c.done:
				return
			}
			continue
		}
		frame := c.queue[0]
		c.queue[0] = Frame{}
		c.queue = c.queue[1:]
		c.queueMu.Unlock()
		select {
		case c.frames <- frame:
		case <-c.done:
			return
		}
		c.queueMu.Lock()
		c.queueBytes -= len(frame.Data) + queuedFrameOverhead
		c.queueMu.Unlock()
		wake(c.spaceWake)
	}
}

func wake(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

// completeWrite answers a pending Write; false if no Write waits for id.
func (c *Client) completeWrite(id uint64, err error) bool {
	c.pendingMu.Lock()
	result := c.pendingWrites[id]
	delete(c.pendingWrites, id)
	c.pendingMu.Unlock()
	if result != nil {
		result <- err
		return true
	}
	return false
}

func (c *Client) removePending(id uint64) {
	c.pendingMu.Lock()
	delete(c.pendingWrites, id)
	c.pendingMu.Unlock()
}

// failPending answers every pending Write with err, refuses later ones and
// closes readDone: the reader has stopped.
func (c *Client) failPending(err error) {
	c.pendingMu.Lock()
	pending := c.pendingWrites
	c.pendingWrites = make(map[uint64]chan error)
	c.readClosed = true
	c.pendingMu.Unlock()
	for _, result := range pending {
		result <- err
	}
	close(c.readDone)
}

func (c *Client) write(ctx context.Context, message protocol.ClientMessage) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("%w: %w", ErrNotSent, err)
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if err := ctx.Err(); err != nil {
		// ctx ended while another write held the socket: nothing was written.
		return fmt.Errorf("%w: %w", ErrNotSent, err)
	}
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
