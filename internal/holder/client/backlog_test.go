package client

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/holder"
	"github.com/YukiagoTpf/bonfire/internal/holder/discovery"
	"github.com/YukiagoTpf/bonfire/internal/holder/protocol"
)

const floodAgentEnv = "GO_WANT_BONFIRE_CLIENT_FLOOD_BYTES"

// TestFloodAgent is the agent the holder runs here: it prints the bytes
// floodAgentEnv asks for in 8 KiB lines, then reads its stdin until it
// closes.
func TestFloodAgent(t *testing.T) {
	size, err := strconv.Atoi(os.Getenv(floodAgentEnv))
	if err != nil {
		t.Skip("run by the holder")
	}
	out := bufio.NewWriterSize(os.Stdout, 64<<10)
	line := append(bytes.Repeat([]byte("x"), 8<<10-1), '\n')
	for written := 0; written < size; written += len(line) {
		if _, err := out.Write(line); err != nil {
			os.Exit(1)
		}
	}
	_ = out.Flush()
	_, _ = io.Copy(io.Discard, os.Stdin)
	os.Exit(0)
}

// startFloodHolder runs a real holder whose agent prints size bytes, and
// waits until they are all in its spool.
func startFloodHolder(t *testing.T, size int) discovery.Metadata {
	t.Helper()
	root, err := os.MkdirTemp(shortTempBase(), "bc-")
	if err != nil {
		t.Fatal(err)
	}
	id, err := holder.NewID()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	sessionDir := filepath.Join(root, "session")
	go func() {
		defer close(done)
		_ = holder.Run(ctx, holder.Config{
			HolderID: id, SessionDir: sessionDir, RunDir: filepath.Join(root, "run"), WorkingDir: root,
			Command:          []string{os.Args[0], "-test.run=^TestFloodAgent$"},
			Env:              append(os.Environ(), floodAgentEnv+"="+strconv.Itoa(size)),
			PipeDrainTimeout: 200 * time.Millisecond,
			LogPath:          filepath.Join(sessionDir, "holder.log"),
			Logger:           slog.New(slog.DiscardHandler),
		})
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
		}
		_ = os.RemoveAll(root)
	})
	var metadata discovery.Metadata
	deadline := time.Now().Add(60 * time.Second)
	for {
		if m, err := discovery.Load(discovery.Path(sessionDir)); err == nil && m.Status == discovery.StatusRunning {
			metadata = m
			// Records carry their data in base64.
			if info, err := os.Stat(filepath.Join(sessionDir, discovery.SpoolName)); err == nil && info.Size() >= int64(size)*4/3 {
				return metadata
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("the holder did not take the agent's output")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// A daemon that comes back to a large backlog and writes before it takes
// any frame (an interrupt while the replay is held up) gets the answer
// quickly: it lies past maxQueuedFrameBytes of output nobody has read.
func TestWriteGetsItsAnswerBehindAFloodOfUnreadOutput(t *testing.T) {
	const flood = 40 << 20
	metadata := startFloodHolder(t, flood)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	c, err := Connect(ctx, metadata, Options{})
	cancel()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Detach()
	// Let the reader fill its queue to the usual bound, where the next
	// record (at most 32 KiB) does not fit: nobody takes frames.
	waitQueued(t, c, maxQueuedFrameBytes-(32<<10+queuedFrameOverhead))
	wctx, wcancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer wcancel()
	started := time.Now()
	if err := c.Write(wctx, []byte(`{"type":"interrupt"}`+"\n")); err != nil {
		t.Fatalf("write behind %d MiB of unread output: %v after %v", flood>>20, err, time.Since(started))
	}
	if took := time.Since(started); took > 2*time.Second {
		t.Fatalf("the answer took %v", took)
	}
	if queued := c.queuedBytes(); queued > maxQueuedFrameBytesForAnswer {
		t.Fatalf("read %d bytes ahead for the answer", queued)
	}
	stopCtx, stop := context.WithTimeout(context.Background(), 10*time.Second)
	defer stop()
	if err := c.Terminate(stopCtx, true); err != nil {
		t.Fatalf("terminate holder after receiving the write answer: %v", err)
	}
}

// When the answer is not within maxQueuedFrameBytesForAnswer (a holder that
// writes records and never answers), Write says so instead of waiting for
// ever on frames nobody takes. Once the consumer takes them, Writes work.
func TestWriteGivesUpOnAnAnswerBeyondTheBound(t *testing.T) {
	metadata, conns := fakeHolder(t)
	c, err := Connect(context.Background(), metadata, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Detach()
	conn := <-conns
	decoder := json.NewDecoder(conn)
	var hello protocol.ClientMessage
	if err := decoder.Decode(&hello); err != nil {
		t.Fatal(err)
	}
	var encodeMu sync.Mutex
	encoder := json.NewEncoder(conn)
	encode := func(v any) error {
		encodeMu.Lock()
		defer encodeMu.Unlock()
		return encoder.Encode(v)
	}
	const records = (maxQueuedFrameBytesForAnswer + 16<<20) / (32 << 10)
	go func() {
		data := bytes.Repeat([]byte("o"), 32<<10)
		for seq := uint64(1); seq <= records; seq++ {
			if encode(protocol.Record{Type: "record", Seq: seq, Stream: "stdout", Data: data}) != nil {
				return
			}
		}
	}()
	readInput := func() protocol.ClientMessage {
		t.Helper()
		var input protocol.ClientMessage
		if err := decoder.Decode(&input); err != nil || input.Type != "input" {
			t.Fatalf("input %+v, %v", input, err)
		}
		return input
	}

	written := make(chan error, 1)
	go func() { written <- c.Write(context.Background(), []byte("a\n")) }()
	readInput() // and never answer it
	// Replaying this much data can be slow under -race. Check the result
	// once the reader has reached the answer limit.
	waitQueued(t, c, maxQueuedFrameBytesForAnswer-(32<<10+queuedFrameOverhead))
	select {
	case err := <-written:
		if !errors.Is(err, ErrAnswerBehindOutput) {
			t.Fatalf("write without an answer: %v", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("a write without an answer waited for frames nobody takes")
	}
	if queued := c.queuedBytes(); queued > maxQueuedFrameBytesForAnswer {
		t.Fatalf("read %d bytes ahead", queued)
	}
	// Another one fails at once while the output stays untaken.
	go func() { written <- c.Write(context.Background(), []byte("b\n")) }()
	readInput()
	select {
	case err := <-written:
		if !errors.Is(err, ErrAnswerBehindOutput) {
			t.Fatalf("second write: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the second write waited")
	}

	for seq := uint64(1); seq <= records; seq++ {
		select {
		case frame := <-c.Frames():
			if frame.Seq != seq {
				t.Fatalf("frame %d, want %d", frame.Seq, seq)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("frame %d did not come", seq)
		}
	}
	go func() { written <- c.Write(context.Background(), []byte("c\n")) }()
	input := readInput()
	if err := encode(protocol.WriteAccepted{Type: "write_accepted", WriteID: input.WriteID}); err != nil {
		t.Fatal(err)
	}
	if err := <-written; err != nil {
		t.Fatalf("write once the frames were taken: %v", err)
	}
}

func waitQueued(t *testing.T, c *Client, size int) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	last := 0
	for {
		queued := c.queuedBytes()
		if queued >= size {
			return
		}
		if queued > last {
			last = queued
			deadline = time.Now().Add(30 * time.Second)
		}
		if time.Now().After(deadline) {
			t.Fatalf("no replay progress for 30s: queued %d bytes, want at least %d (reader error: %v)", queued, size, c.Err())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (c *Client) queuedBytes() int {
	c.queueMu.Lock()
	defer c.queueMu.Unlock()
	return c.queueBytes
}

func TestConnectFromNewestTerminatesCompactedHolder(t *testing.T) {
	root, err := os.MkdirTemp(shortTempBase(), "bc-")
	if err != nil {
		t.Fatal(err)
	}
	id, err := holder.NewID()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	sessionDir := filepath.Join(root, "session")
	go func() {
		defer close(done)
		done <- holder.Run(ctx, holder.Config{
			HolderID:         id,
			SessionDir:       sessionDir,
			RunDir:           filepath.Join(root, "run"),
			WorkingDir:       root,
			Command:          []string{os.Args[0], "-test.run=^TestFloodAgent$"},
			Env:              append(os.Environ(), floodAgentEnv+"="+strconv.Itoa(32<<10)),
			CompactThreshold: 4 << 10,
			PipeDrainTimeout: 200 * time.Millisecond,
			LogPath:          filepath.Join(sessionDir, "holder.log"),
			Logger:           slog.New(slog.DiscardHandler),
		})
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
		}
		_ = os.RemoveAll(root)
	})

	var meta discovery.Metadata
	deadline := time.Now().Add(10 * time.Second)
	for {
		if m, err := discovery.Load(discovery.Path(sessionDir)); err == nil && m.Status == discovery.StatusRunning {
			if info, err := os.Stat(filepath.Join(sessionDir, discovery.SpoolName)); err == nil && info.Size() >= 32<<10 {
				meta = m
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for holder spool output")
		}
		time.Sleep(20 * time.Millisecond)
	}

	// Read and Ack all output so spool compacts past seq 1 while agent stays running.
	c1, err := Connect(ctx, meta, Options{LastAckSeq: 0})
	if err != nil {
		t.Fatal(err)
	}
	var lastSeq uint64
	readBytes := 0
	readDeadline := time.After(10 * time.Second)
	for readBytes < 32<<10 {
		select {
		case f := <-c1.Frames():
			lastSeq = f.Seq
			readBytes += len(f.Data)
		case <-readDeadline:
			t.Fatalf("timed out reading 32 KiB (got %d)", readBytes)
		}
	}
	if err := c1.Ack(lastSeq); err != nil {
		t.Fatal(err)
	}
	// Give holder a moment to process Ack and compact spool, then Detach.
	time.Sleep(150 * time.Millisecond)
	_ = c1.Detach()

	// Connect(LastAckSeq: 0) MUST fail with ErrReplayGap after compaction.
	if _, err := Connect(ctx, meta, Options{LastAckSeq: 0}); !errors.Is(err, ErrReplayGap) {
		t.Fatalf("expected ErrReplayGap for LastAckSeq=0 after compaction, got %v", err)
	}

	// Connect(FromNewest: true) succeeds without replay, terminates agent, Acks exit, and holder exits cleanly!
	c2, err := Connect(ctx, meta, Options{FromNewest: true})
	if err != nil {
		t.Fatalf("Connect(FromNewest: true): %v", err)
	}
	if err := c2.Terminate(ctx, true); err != nil {
		t.Fatalf("Terminate: %v", err)
	}
	var exitSeq uint64
	exitDeadline := time.After(5 * time.Second)
	for {
		select {
		case f, ok := <-c2.Frames():
			if !ok {
				t.Fatal("Frames closed before StreamExit")
			}
			if f.Stream == StreamExit {
				exitSeq = f.Seq
				goto gotExit
			}
		case <-exitDeadline:
			t.Fatal("timed out waiting for StreamExit")
		}
	}
gotExit:
	if err := c2.Ack(exitSeq); err != nil {
		t.Fatalf("Ack(exitSeq): %v", err)
	}
	_ = c2.Detach()

	select {
	case runErr := <-done:
		if runErr != nil {
			t.Fatalf("holder.Run returned error: %v", runErr)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("holder did not exit after FromNewest Terminate + Ack")
	}
}
