package holder_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/holder"
	"github.com/YukiagoTpf/bonfire/internal/holder/client"
	"github.com/YukiagoTpf/bonfire/internal/holder/discovery"
	"github.com/YukiagoTpf/bonfire/internal/holder/protocol"
)

const helperAgentEnv = "GO_WANT_BONFIRE_HOLDER_AGENT"

type runningHolder struct {
	root       string
	sessionDir string
	runDir     string
	metadata   discovery.Metadata
	done       chan struct{}
	runErr     error
	cancel     context.CancelFunc
}

type holderOptions struct {
	mode             string
	environment      map[string]string
	orphanTimeout    time.Duration
	terminateGrace   time.Duration
	compactThreshold int64
	replayBatchBytes int
}

func TestHolderHelperAgent(t *testing.T) {
	mode := os.Getenv(helperAgentEnv)
	if mode == "" {
		return
	}
	switch mode {
	case "timed":
		count := helperInt("GO_WANT_BONFIRE_HOLDER_COUNT", 200)
		delay := time.Duration(helperInt("GO_WANT_BONFIRE_HOLDER_DELAY_MS", 2)) * time.Millisecond
		for i := 1; i <= count; i++ {
			fmt.Fprintf(os.Stdout, "line %06d\n", i)
			time.Sleep(delay)
		}
	case "bulk":
		writeBytes(os.Stdout, helperInt("GO_WANT_BONFIRE_HOLDER_STDOUT", 1<<20), 'o')
		if delay := helperInt("GO_WANT_BONFIRE_HOLDER_AFTER_WRITE_MS", 0); delay > 0 {
			time.Sleep(time.Duration(delay) * time.Millisecond)
		}
	case "concurrent":
		var wait sync.WaitGroup
		wait.Add(2)
		go func() {
			defer wait.Done()
			writeBytes(os.Stdout, helperInt("GO_WANT_BONFIRE_HOLDER_STDOUT", 1<<20), 'o')
		}()
		go func() {
			defer wait.Done()
			writeBytes(os.Stderr, helperInt("GO_WANT_BONFIRE_HOLDER_STDERR", 1<<20), 'e')
		}()
		wait.Wait()
	case "echo":
		data, _ := io.ReadAll(os.Stdin)
		fmt.Fprintf(os.Stdout, "echo:%s", data)
	case "ignore-stdin":
		time.Sleep(30 * time.Second)
	default:
		fmt.Fprintln(os.Stderr, "unknown helper mode", mode)
		os.Exit(2)
	}
	os.Exit(0)
}

func TestDisconnectReconnectContinuesWithoutLossOrDuplicates(t *testing.T) {
	h := startHolder(t, holderOptions{mode: "timed", environment: map[string]string{
		"GO_WANT_BONFIRE_HOLDER_COUNT":    "300",
		"GO_WANT_BONFIRE_HOLDER_DELAY_MS": "2",
	}})
	first := connect(t, h, 0, "")
	var frames []client.Frame
	lastAck := uint64(0)
	for len(frames) < 10 {
		frame := receiveFrame(t, first, 5*time.Second)
		frames = append(frames, frame)
		if err := first.Ack(frame.Seq); err != nil {
			t.Fatal(err)
		}
		lastAck = frame.Seq
	}
	if err := first.Detach(); err != nil && !errors.Is(err, net.ErrClosed) {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	second := connect(t, h, lastAck, "")
	frames = append(frames, receiveAllAndAck(t, second)...)
	assertContinuous(t, frames)
	var stdout bytes.Buffer
	for _, frame := range frames {
		if frame.Stream == client.StreamStdout {
			stdout.Write(frame.Data)
		}
	}
	lines := strings.Split(strings.TrimSpace(stdout.String()), "\n")
	if len(lines) != 300 || lines[0] != "line 000001" || lines[299] != "line 000300" {
		t.Fatalf("stdout has %d lines, first=%q last=%q", len(lines), lines[0], lines[len(lines)-1])
	}
	waitHolder(t, h)
	assertCleaned(t, h)
}

func TestNewConnectionReplacesOldConnection(t *testing.T) {
	h := startHolder(t, holderOptions{mode: "echo"})
	first, firstDecoder := rawConnect(t, h.metadata, 0)
	defer first.Close()
	second, _ := rawConnect(t, h.metadata, 0)
	defer second.Close()
	if err := first.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	var record protocol.Record
	if err := firstDecoder.Decode(&record); err == nil {
		t.Fatal("old connection remained active")
	}
	third := connect(t, h, 0, "")
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := third.Terminate(ctx, true); err != nil {
		t.Fatal(err)
	}
	receiveAllAndAck(t, third)
	waitHolder(t, h)
}

func TestSlowDaemonAndLargeOutputStayBounded(t *testing.T) {
	const outputSize = 24 << 20
	var before runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	h := startHolder(t, holderOptions{mode: "bulk", replayBatchBytes: 64 << 10, environment: map[string]string{
		"GO_WANT_BONFIRE_HOLDER_STDOUT":         strconv.Itoa(outputSize),
		"GO_WANT_BONFIRE_HOLDER_AFTER_WRITE_MS": "500",
	}})
	spoolPath := filepath.Join(h.sessionDir, "records.log")
	waitFor(t, 30*time.Second, func() bool {
		info, err := os.Stat(spoolPath)
		return err == nil && info.Size() >= int64(outputSize*4/3)
	})
	runtime.GC()
	var after runtime.MemStats
	runtime.ReadMemStats(&after)
	if growth := int64(after.HeapAlloc) - int64(before.HeapAlloc); growth > 16<<20 {
		t.Fatalf("holder retained %d bytes of heap for %d bytes of output", growth, outputSize)
	}
	transport := connect(t, h, 0, "")
	// Let the client's 64-frame buffer and the socket fill before consuming.
	time.Sleep(200 * time.Millisecond)
	frames := receiveAllAndAck(t, transport)
	var got int
	for _, frame := range frames {
		if frame.Stream == client.StreamStdout {
			got += len(frame.Data)
		}
	}
	if got != outputSize {
		t.Fatalf("replayed %d stdout bytes, want %d", got, outputSize)
	}
	assertExitLast(t, frames)
	waitHolder(t, h)
}

func TestConcurrentOutputIsCompleteAndExitIsLast(t *testing.T) {
	const stdoutSize = 4 << 20
	const stderrSize = 4 << 20
	h := startHolder(t, holderOptions{mode: "concurrent", environment: map[string]string{
		"GO_WANT_BONFIRE_HOLDER_STDOUT": strconv.Itoa(stdoutSize),
		"GO_WANT_BONFIRE_HOLDER_STDERR": strconv.Itoa(stderrSize),
	}})
	transport := connect(t, h, 0, "")
	frames := receiveAllAndAck(t, transport)
	var stdout, stderr int
	for _, frame := range frames {
		switch frame.Stream {
		case client.StreamStdout:
			stdout += len(frame.Data)
		case client.StreamStderr:
			stderr += len(frame.Data)
		}
	}
	if stdout != stdoutSize || stderr != stderrSize {
		t.Fatalf("stdout=%d stderr=%d, want %d and %d", stdout, stderr, stdoutSize, stderrSize)
	}
	assertExitLast(t, frames)
	waitHolder(t, h)
}

func TestExitRecordFollowsExactPipeBuffer(t *testing.T) {
	const outputSize = 64 << 10
	h := startHolder(t, holderOptions{mode: "bulk", environment: map[string]string{
		"GO_WANT_BONFIRE_HOLDER_STDOUT": strconv.Itoa(outputSize),
	}})
	transport := connect(t, h, 0, "")
	frames := receiveAllAndAck(t, transport)
	var stdout int
	for _, frame := range frames {
		if frame.Stream == client.StreamStdout {
			stdout += len(frame.Data)
		}
	}
	if stdout != outputSize {
		t.Fatalf("stdout=%d, want exact pipe buffer %d", stdout, outputSize)
	}
	assertExitLast(t, frames)
	waitHolder(t, h)
}

func TestVersionMismatchIsRejected(t *testing.T) {
	h := startHolder(t, holderOptions{mode: "echo"})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := client.Connect(ctx, h.metadata, client.Options{RequiredHolderVersion: "incompatible"})
	if !errors.Is(err, client.ErrVersionMismatch) {
		t.Fatalf("version mismatch: %v", err)
	}
	transport := connect(t, h, 0, "")
	if err := transport.Write(ctx, []byte("ok")); err != nil {
		t.Fatal(err)
	}
	if err := transport.CloseStdin(); err != nil {
		t.Fatal(err)
	}
	receiveAllAndAck(t, transport)
	waitHolder(t, h)
}

func TestDetachDoesNotCloseAgentStdin(t *testing.T) {
	h := startHolder(t, holderOptions{mode: "echo"})
	first := connect(t, h, 0, "")
	if err := first.Detach(); err != nil && !errors.Is(err, net.ErrClosed) {
		t.Fatal(err)
	}
	second := connect(t, h, 0, "")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := second.Write(ctx, []byte("still running")); err != nil {
		t.Fatal(err)
	}
	if err := second.CloseStdin(); err != nil {
		t.Fatal(err)
	}
	frames := receiveAllAndAck(t, second)
	var stdout bytes.Buffer
	for _, frame := range frames {
		if frame.Stream == client.StreamStdout {
			stdout.Write(frame.Data)
		}
	}
	if stdout.String() != "echo:still running" {
		t.Fatalf("stdout %q", stdout.String())
	}
	waitHolder(t, h)
}

func TestGracefulTerminateFallsBackToForce(t *testing.T) {
	h := startHolder(t, holderOptions{mode: "ignore-stdin", terminateGrace: 50 * time.Millisecond})
	transport := connect(t, h, 0, "")
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := transport.Terminate(ctx, false); err != nil {
		t.Fatal(err)
	}
	frames := receiveAllAndAck(t, transport)
	assertExitLast(t, frames)
	var payload protocol.ExitPayload
	if err := json.Unmarshal(frames[len(frames)-1].Data, &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Code == 0 {
		t.Fatalf("forced process exit code %d", payload.Code)
	}
	waitHolder(t, h)
}

func TestReconnectHelloAcknowledgesFinalFrame(t *testing.T) {
	h := startHolder(t, holderOptions{mode: "bulk", environment: map[string]string{
		"GO_WANT_BONFIRE_HOLDER_STDOUT": "1024",
	}})
	first := connect(t, h, 0, "")
	var last uint64
	for frame := range first.Frames() {
		last = frame.Seq
		if frame.Stream != client.StreamExit {
			if err := first.Ack(frame.Seq); err != nil {
				t.Fatal(err)
			}
		}
	}
	if last == 0 {
		t.Fatal("no final frame")
	}
	if err := first.Detach(); err != nil && !errors.Is(err, net.ErrClosed) {
		t.Fatal(err)
	}
	second := connect(t, h, last, "")
	if frame, ok := <-second.Frames(); ok {
		t.Fatalf("final frame was replayed after hello ack: %+v", frame)
	}
	waitHolder(t, h)
	assertCleaned(t, h)
}

func TestUnclaimedExitTimesOutAndKeepsSpool(t *testing.T) {
	h := startHolder(t, holderOptions{mode: "bulk", orphanTimeout: 100 * time.Millisecond, environment: map[string]string{
		"GO_WANT_BONFIRE_HOLDER_STDOUT": "1024",
	}})
	waitHolder(t, h)
	metadata, err := discovery.Load(discovery.Path(h.sessionDir))
	if err != nil {
		t.Fatal(err)
	}
	if metadata.Status != discovery.StatusCompletedUnacked || metadata.PID != 0 || metadata.AgentPID != 0 {
		t.Fatalf("metadata after timeout: %+v", metadata)
	}
	if _, err := os.Stat(filepath.Join(h.sessionDir, "records.log")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(metadata.Socket); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("socket still exists: %v", err)
	}
}

func startHolder(t *testing.T, options holderOptions) *runningHolder {
	t.Helper()
	base := ""
	if runtime.GOOS != "windows" {
		base = "/tmp"
	}
	root, err := os.MkdirTemp(base, "bh-")
	if err != nil {
		t.Fatal(err)
	}
	id, err := holder.NewID()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	h := &runningHolder{
		root:       root,
		sessionDir: filepath.Join(root, "session"),
		runDir:     filepath.Join(root, "run"),
		done:       make(chan struct{}),
		cancel:     cancel,
	}
	environment := append([]string(nil), os.Environ()...)
	environment = append(environment, helperAgentEnv+"="+options.mode)
	for key, value := range options.environment {
		environment = append(environment, key+"="+value)
	}
	config := holder.Config{
		HolderID:         id,
		SessionDir:       h.sessionDir,
		RunDir:           h.runDir,
		WorkingDir:       root,
		Command:          []string{os.Args[0], "-test.run=^TestHolderHelperAgent$"},
		Env:              environment,
		OrphanTimeout:    options.orphanTimeout,
		TerminateGrace:   options.terminateGrace,
		CompactThreshold: options.compactThreshold,
		ReplayBatchBytes: options.replayBatchBytes,
		Logger:           slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	go func() {
		h.runErr = holder.Run(ctx, config)
		close(h.done)
	}()
	waitFor(t, 10*time.Second, func() bool {
		metadata, err := discovery.Load(discovery.Path(h.sessionDir))
		if err == nil {
			h.metadata = metadata
			return metadata.Status == discovery.StatusRunning
		}
		select {
		case <-h.done:
			t.Fatalf("holder stopped during startup: %v", h.runErr)
		default:
		}
		return false
	})
	t.Cleanup(func() {
		cancel()
		select {
		case <-h.done:
		case <-time.After(5 * time.Second):
		}
		_ = os.RemoveAll(root)
	})
	return h
}

func connect(t *testing.T, h *runningHolder, lastAck uint64, requiredVersion string) *client.Client {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	transport, err := client.Connect(ctx, h.metadata, client.Options{LastAckSeq: lastAck, RequiredHolderVersion: requiredVersion})
	if err != nil {
		t.Fatal(err)
	}
	return transport
}

func rawConnect(t *testing.T, metadata discovery.Metadata, lastAck uint64) (net.Conn, *json.Decoder) {
	t.Helper()
	conn, err := net.DialTimeout("unix", metadata.Socket, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	decoder := json.NewDecoder(conn)
	var greeting protocol.Greeting
	if err := decoder.Decode(&greeting); err != nil {
		conn.Close()
		t.Fatal(err)
	}
	if err := json.NewEncoder(conn).Encode(protocol.ClientMessage{Type: "hello", ProtocolVersion: protocol.Version, LastSeq: lastAck}); err != nil {
		conn.Close()
		t.Fatal(err)
	}
	return conn, decoder
}

func receiveFrame(t *testing.T, transport *client.Client, timeout time.Duration) client.Frame {
	t.Helper()
	select {
	case frame, ok := <-transport.Frames():
		if !ok {
			t.Fatalf("frames closed early: %v", transport.Err())
		}
		return frame
	case <-time.After(timeout):
		t.Fatal("timed out waiting for a frame")
		return client.Frame{}
	}
}

func receiveAllAndAck(t *testing.T, transport *client.Client) []client.Frame {
	t.Helper()
	var frames []client.Frame
	timer := time.NewTimer(30 * time.Second)
	defer timer.Stop()
	for {
		select {
		case frame, ok := <-transport.Frames():
			if !ok {
				if err := transport.Err(); err != nil {
					t.Fatalf("read frames: %v", err)
				}
				return frames
			}
			frames = append(frames, frame)
			if err := transport.Ack(frame.Seq); err != nil {
				t.Fatal(err)
			}
		case <-timer.C:
			t.Fatal("timed out reading frames")
		}
	}
}

func assertContinuous(t *testing.T, frames []client.Frame) {
	t.Helper()
	for i, frame := range frames {
		if want := uint64(i + 1); frame.Seq != want {
			t.Fatalf("frame %d has seq %d, want %d", i, frame.Seq, want)
		}
	}
}

func assertExitLast(t *testing.T, frames []client.Frame) {
	t.Helper()
	if len(frames) == 0 || frames[len(frames)-1].Stream != client.StreamExit {
		t.Fatalf("last frame is not exit: %+v", frames)
	}
	for _, frame := range frames[:len(frames)-1] {
		if frame.Stream == client.StreamExit {
			t.Fatalf("exit frame %d is not last", frame.Seq)
		}
	}
}

func waitHolder(t *testing.T, h *runningHolder) {
	t.Helper()
	select {
	case <-h.done:
		if h.runErr != nil {
			t.Fatal(h.runErr)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("holder did not stop")
	}
}

func assertCleaned(t *testing.T, h *runningHolder) {
	t.Helper()
	for _, path := range []string{discovery.Path(h.sessionDir), filepath.Join(h.sessionDir, "records.log"), h.metadata.Socket} {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s was not removed: %v", path, err)
		}
	}
}

func waitFor(t *testing.T, timeout time.Duration, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if condition() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("condition did not become true")
}

func helperInt(name string, fallback int) int {
	value, err := strconv.Atoi(os.Getenv(name))
	if err != nil {
		return fallback
	}
	return value
}

func writeBytes(writer io.Writer, count int, value byte) {
	chunk := bytes.Repeat([]byte{value}, 32<<10)
	buffer := bufio.NewWriterSize(writer, len(chunk))
	for count > 0 {
		n := len(chunk)
		if count < n {
			n = count
		}
		if _, err := buffer.Write(chunk[:n]); err != nil {
			return
		}
		count -= n
	}
	_ = buffer.Flush()
}
