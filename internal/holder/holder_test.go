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
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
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
	logPath    string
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
	pipeDrainTimeout time.Duration
	inputQueueBytes  int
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
	case "bulk-then-echo":
		writeBytes(os.Stdout, helperInt("GO_WANT_BONFIRE_HOLDER_STDOUT", 1<<20), 'o')
		data, _ := io.ReadAll(os.Stdin)
		fmt.Fprintf(os.Stdout, "echo:%s", data)
	case "bulk-then-wait":
		writeBytes(os.Stdout, helperInt("GO_WANT_BONFIRE_HOLDER_STDOUT", 1<<20), 'o')
		time.Sleep(30 * time.Second)
	case "delayed-echo":
		time.Sleep(time.Duration(helperInt("GO_WANT_BONFIRE_HOLDER_DELAY_MS", 500)) * time.Millisecond)
		data, _ := io.ReadAll(os.Stdin)
		fmt.Fprintf(os.Stdout, "echo:%s", data)
	case "ignore-stdin":
		time.Sleep(30 * time.Second)
	case "spawn-grandchild-exit":
		time.Sleep(100 * time.Millisecond)
		mode := "child-sleep"
		if os.Getenv("GO_WANT_BONFIRE_HOLDER_STOP_FILE") != "" {
			mode = "child-wait-file"
		}
		child := startHelperGrandchild(mode)
		fmt.Fprintf(os.Stdout, "parent-exit:%d\n", child.Process.Pid)
		os.Exit(3)
	case "spawn-grandchild-wait":
		time.Sleep(100 * time.Millisecond)
		child := startHelperGrandchild("child-sleep")
		fmt.Fprintf(os.Stdout, "child-started:%d\n", child.Process.Pid)
		_ = child.Wait()
	case "spawn-escaped-grandchild-exit":
		time.Sleep(100 * time.Millisecond)
		child := newHelperGrandchild("child-wait-file")
		configureEscapedGrandchild(child)
		if err := child.Start(); err != nil {
			fmt.Fprintln(os.Stderr, "start escaped helper grandchild:", err)
			os.Exit(2)
		}
		fmt.Fprintf(os.Stdout, "escaped-child:%d\n", child.Process.Pid)
		os.Exit(3)
	case "child-sleep":
		time.Sleep(30 * time.Second)
	case "child-wait-file":
		stopFile := os.Getenv("GO_WANT_BONFIRE_HOLDER_STOP_FILE")
		deadline := time.Now().Add(10 * time.Second)
		for stopFile != "" && time.Now().Before(deadline) {
			if _, err := os.Stat(stopFile); err == nil {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		fmt.Fprintln(os.Stderr, "timed out waiting for child stop file")
		os.Exit(2)
	case "close-stdin":
		_ = os.Stdin.Close()
		fmt.Fprintln(os.Stdout, "stdin-closed")
		time.Sleep(300 * time.Millisecond)
	case "echo-on-file":
		stopFile := os.Getenv("GO_WANT_BONFIRE_HOLDER_STOP_FILE")
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
			if _, err := os.Stat(stopFile); err == nil {
				break
			}
		}
		data, _ := io.ReadAll(os.Stdin)
		fmt.Fprintf(os.Stdout, "echo:%s", data)
	case "close-stdin-on-file":
		stopFile := os.Getenv("GO_WANT_BONFIRE_HOLDER_STOP_FILE")
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
			if _, err := os.Stat(stopFile); err == nil {
				break
			}
		}
		_ = os.Stdin.Close()
		fmt.Fprintln(os.Stdout, "stdin-closed")
		time.Sleep(time.Duration(helperInt("GO_WANT_BONFIRE_HOLDER_AFTER_CLOSE_MS", 300)) * time.Millisecond)
	case "environment":
		for _, name := range []string{"CLAUDECODE", "CLAUDE_CODE_GIT_BASH_PATH", "HERDR_SESSION", "BONFIRE_HOLDER_TEST_VALUE"} {
			fmt.Fprintf(os.Stdout, "%s=%s\n", name, os.Getenv(name))
		}
	default:
		fmt.Fprintln(os.Stderr, "unknown helper mode", mode)
		os.Exit(2)
	}
	os.Exit(0)
}

func startHelperGrandchild(mode string) *exec.Cmd {
	command := newHelperGrandchild(mode)
	if err := command.Start(); err != nil {
		fmt.Fprintln(os.Stderr, "start helper grandchild:", err)
		os.Exit(2)
	}
	return command
}

func newHelperGrandchild(mode string) *exec.Cmd {
	command := exec.Command(os.Args[0], "-test.run=^TestHolderHelperAgent$")
	environment := os.Environ()
	found := false
	for index, item := range environment {
		if strings.HasPrefix(item, helperAgentEnv+"=") {
			environment[index] = helperAgentEnv + "=" + mode
			found = true
			break
		}
	}
	if !found {
		environment = append(environment, helperAgentEnv+"="+mode)
	}
	command.Env = environment
	command.Stdout = os.Stdout
	command.Stderr = os.Stderr
	return command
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

func TestDelayedHelloDoesNotReplaceANewerConnection(t *testing.T) {
	h := startHolder(t, holderOptions{mode: "echo"})
	old, err := net.DialTimeout("unix", h.metadata.Socket, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	if err := old.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	decoder := json.NewDecoder(old)
	var greeting protocol.Greeting
	if err := decoder.Decode(&greeting); err != nil {
		t.Fatal(err)
	}

	current := connect(t, h, 0, "")
	defer current.Detach()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := current.Write(ctx, nil); err != nil {
		t.Fatalf("wait for the newer client to attach: %v", err)
	}

	encoder := json.NewEncoder(old)
	if err := encoder.Encode(protocol.ClientMessage{Type: "hello", ProtocolVersion: protocol.Version, Capabilities: []string{"input_result"}}); err != nil {
		t.Fatal(err)
	}
	// An active connection would answer this input. A stale connection may
	// already have closed, so check the read either way.
	_ = encoder.Encode(protocol.ClientMessage{Type: "input", Data: []byte("stale"), WriteID: 1})
	var answer protocol.WriteAccepted
	if err := decoder.Decode(&answer); !errors.Is(err, io.EOF) && !errors.Is(err, syscall.ECONNRESET) {
		t.Fatalf("expected the stale connection to close, got answer %+v, err=%v", answer, err)
	}

	if err := current.Write(ctx, []byte("current")); err != nil {
		t.Fatalf("the newer client lost its connection: %v", err)
	}
	if err := current.CloseStdin(); err != nil {
		t.Fatal(err)
	}
	frames := receiveAllAndAck(t, current)
	assertExitLast(t, frames)
	var stdout bytes.Buffer
	for _, frame := range frames {
		if frame.Stream == client.StreamStdout {
			stdout.Write(frame.Data)
		}
	}
	if stdout.String() != "echo:current" {
		t.Fatalf("agent output %q, want only the newer client's input", stdout.String())
	}
	waitHolder(t, h)
}

func TestLivenessProbeDoesNotReplaceAttachedClient(t *testing.T) {
	h := startHolder(t, holderOptions{mode: "ignore-stdin", pipeDrainTimeout: 200 * time.Millisecond})
	transport := connect(t, h, 0, "")
	if !discovery.HolderAlive(h.metadata) {
		t.Fatal("running holder failed its liveness probe")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := transport.Write(ctx, []byte("still attached")); err != nil {
		t.Fatalf("liveness probe detached the client: %v", err)
	}
	if err := transport.Terminate(ctx, true); err != nil {
		t.Fatal(err)
	}
	receiveAllAndAck(t, transport)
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
	// Establish backpressure before consuming any replay frames.
	output := transport.Frames()
	waitFor(t, 30*time.Second, func() bool { return len(output) == cap(output) })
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

func TestGrandchildHoldingPipeDoesNotDelayExit(t *testing.T) {
	h := startHolder(t, holderOptions{mode: "spawn-grandchild-exit", pipeDrainTimeout: 200 * time.Millisecond, environment: map[string]string{
		"GO_WANT_BONFIRE_HOLDER_STOP_FILE": "stop-child",
	}})
	transport := connect(t, h, 0, "")
	started := time.Now()
	frames := receiveAllAndAck(t, transport)
	if time.Since(started) > 2*time.Second {
		t.Fatalf("exit frame was delayed by inherited pipe for %v", time.Since(started))
	}
	assertExitLast(t, frames)
	var payload protocol.ExitPayload
	if err := json.Unmarshal(frames[len(frames)-1].Data, &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Code != 3 {
		t.Fatalf("exit code %d, want 3", payload.Code)
	}
	waitHolder(t, h)
	childPID := helperPID(t, frames, "parent-exit:")
	if !processExists(childPID) {
		t.Fatalf("normal agent exit killed descendant %d", childPID)
	}
	if err := os.WriteFile(filepath.Join(h.root, "stop-child"), []byte("stop"), 0o600); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, func() bool { return !processExists(childPID) })
}

func TestForceTerminateKillsAgentProcessTree(t *testing.T) {
	h := startHolder(t, holderOptions{mode: "spawn-grandchild-wait", pipeDrainTimeout: 200 * time.Millisecond})
	transport := connect(t, h, 0, "")
	frame := receiveFrame(t, transport, 5*time.Second)
	if frame.Stream != client.StreamStdout || !bytes.Contains(frame.Data, []byte("child-started:")) {
		t.Fatalf("startup frame: %+v", frame)
	}
	childPID := helperPID(t, []client.Frame{frame}, "child-started:")
	if err := transport.Ack(frame.Seq); err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	if err := transport.Terminate(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	frames := receiveAllAndAck(t, transport)
	if time.Since(started) > 2*time.Second {
		t.Fatalf("process tree survived force terminate for %v", time.Since(started))
	}
	assertExitLast(t, frames)
	waitHolder(t, h)
	waitFor(t, 5*time.Second, func() bool { return !processExists(childPID) })
}

func TestEscapedGrandchildDoesNotDelayExit(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("setsid is a Unix process-group escape")
	}
	h := startHolder(t, holderOptions{mode: "spawn-escaped-grandchild-exit", pipeDrainTimeout: 200 * time.Millisecond, environment: map[string]string{
		"GO_WANT_BONFIRE_HOLDER_STOP_FILE": "stop-escaped-child",
	}})
	transport := connect(t, h, 0, "")
	started := time.Now()
	frames := receiveAllAndAck(t, transport)
	if time.Since(started) > 2*time.Second {
		t.Fatalf("escaped descendant delayed exit for %v", time.Since(started))
	}
	assertExitLast(t, frames)
	waitHolder(t, h)
	childPID := helperPID(t, frames, "escaped-child:")
	if !processExists(childPID) {
		t.Fatalf("escaped descendant %d did not survive normal exit", childPID)
	}
	if err := os.WriteFile(filepath.Join(h.root, "stop-escaped-child"), []byte("stop"), 0o600); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, func() bool { return !processExists(childPID) })
}

func TestBlockedInputDoesNotStarveTerminate(t *testing.T) {
	h := startHolder(t, holderOptions{mode: "ignore-stdin", pipeDrainTimeout: 200 * time.Millisecond})
	transport := connect(t, h, 0, "")
	writeDone := make(chan error, 1)
	go func() { writeDone <- transport.Write(context.Background(), make([]byte, 1<<20)) }()
	select {
	case err := <-writeDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("large input did not reach holder queue")
	}
	started := time.Now()
	if err := transport.Terminate(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	frames := receiveAllAndAck(t, transport)
	if time.Since(started) > 2*time.Second {
		t.Fatalf("terminate was starved by stdin write for %v", time.Since(started))
	}
	assertExitLast(t, frames)
	waitHolder(t, h)
}

// A consumer that calls Write without reading Frames in between (the one
// goroutine doing both) still gets the answer: it is not stuck behind
// records nobody takes yet.
func TestWriteReturnsWhileFramesAreNotRead(t *testing.T) {
	const outputSize = 8 << 20 // well past the 64-frame channel and the socket buffers
	h := startHolder(t, holderOptions{mode: "bulk-then-echo", environment: map[string]string{
		"GO_WANT_BONFIRE_HOLDER_STDOUT": strconv.Itoa(outputSize),
	}})
	waitForSpool(t, h, outputSize)
	transport := connect(t, h, 0, "")
	time.Sleep(300 * time.Millisecond) // let the frames pile up unread
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := transport.Write(ctx, []byte("hello")); err != nil {
		t.Fatalf("write with frames unread: %v", err)
	}
	if err := transport.CloseStdin(); err != nil {
		t.Fatal(err)
	}
	frames := receiveAllAndAck(t, transport)
	var stdout bytes.Buffer
	for _, frame := range frames {
		if frame.Stream == client.StreamStdout {
			stdout.Write(frame.Data)
		}
	}
	if stdout.Len() != outputSize+len("echo:hello") || !bytes.HasSuffix(stdout.Bytes(), []byte("echo:hello")) {
		t.Fatalf("stdout has %d bytes, ends %q", stdout.Len(), stdout.Bytes()[max(0, stdout.Len()-16):])
	}
	assertExitLast(t, frames)
	waitHolder(t, h)
}

// A daemon that does not read the socket fills it; the holder keeps reading
// what the daemon sends, so terminate still works at once.
func TestTerminateWorksWhileTheDaemonIsSlowToRead(t *testing.T) {
	const outputSize = 8 << 20
	h := startHolder(t, holderOptions{mode: "bulk-then-wait", pipeDrainTimeout: 200 * time.Millisecond, environment: map[string]string{
		"GO_WANT_BONFIRE_HOLDER_STDOUT": strconv.Itoa(outputSize),
	}})
	waitForSpool(t, h, outputSize)
	conn, decoder := rawConnectWith(t, h.metadata, 0, []string{"input_result"})
	defer conn.Close()
	time.Sleep(300 * time.Millisecond) // the holder blocks writing records nobody reads
	encoder := json.NewEncoder(conn)
	for id := uint64(1); id <= 3; id++ {
		if err := encoder.Encode(protocol.ClientMessage{Type: "input", Data: []byte("x"), WriteID: id}); err != nil {
			t.Fatal(err)
		}
	}
	if err := encoder.Encode(protocol.ClientMessage{Type: "terminate", Force: true}); err != nil {
		t.Fatal(err)
	}
	agent := h.metadata.AgentPID
	// The agent must go away without this test draining the socket. Wait
	// for that progress (the pid gone) instead of assuming the kill
	// finishes in 3s under load. Same cap as waitForSpool.
	gone := false
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if !processExists(agent) {
			gone = true
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !gone {
		t.Fatal("terminate waited for the daemon to read its output")
	}

	// Read it all now; the three inputs were answered among the records.
	answered := map[uint64]bool{}
	for {
		var message struct {
			Type    string `json:"type"`
			Seq     uint64 `json:"seq"`
			Stream  string `json:"stream"`
			WriteID uint64 `json:"write_id"`
			Kind    string `json:"kind"`
		}
		_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
		if err := decoder.Decode(&message); err != nil {
			t.Fatal(err)
		}
		switch message.Type {
		case "write_accepted", "holder_error":
			// Termination can break stdin after an input was accepted.
			// That error is separate from the answer to the input.
			if message.Type == "holder_error" && !protocol.AnswersInput(message.Kind) {
				continue
			}
			if message.WriteID < 1 || message.WriteID > 3 || answered[message.WriteID] {
				t.Fatalf("unexpected input answer: %+v, answered IDs: %v", message, answered)
			}
			answered[message.WriteID] = true
			continue
		}
		if err := encoder.Encode(protocol.ClientMessage{Type: "ack", Seq: message.Seq}); err != nil {
			t.Fatal(err)
		}
		if message.Stream == "exit" {
			break
		}
	}
	if len(answered) != 3 {
		t.Fatalf("expected answers for input IDs 1, 2, 3, got %v", answered)
	}
	waitHolder(t, h)
}

// After the last frame nothing reads the holder's answers; a Write then
// fails at once instead of waiting for an answer that cannot come.
func TestWriteAfterTheStreamEndedFailsAtOnce(t *testing.T) {
	h := startHolder(t, holderOptions{mode: "echo"})
	transport := connect(t, h, 0, "")
	if err := transport.CloseStdin(); err != nil {
		t.Fatal(err)
	}
	for frame := range transport.Frames() {
		// The exit frame stays unacknowledged: the holder keeps the
		// connection open and would accept the input.
		if frame.Stream != client.StreamExit {
			if err := transport.Ack(frame.Seq); err != nil {
				t.Fatal(err)
			}
		}
	}
	done := make(chan error, 1)
	go func() { done <- transport.Write(context.Background(), []byte("late")) }()
	select {
	case err := <-done:
		if !errors.Is(err, net.ErrClosed) {
			t.Fatalf("write after the stream ended: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("write after the stream ended waited for an answer")
	}
	if err := transport.Detach(); err != nil && !errors.Is(err, net.ErrClosed) {
		t.Fatal(err)
	}
	second := connect(t, h, 0, "")
	receiveAllAndAck(t, second)
	waitHolder(t, h)
}

func waitForSpool(t *testing.T, h *runningHolder, size int) {
	t.Helper()
	waitFor(t, 30*time.Second, func() bool {
		info, err := os.Stat(filepath.Join(h.sessionDir, "records.log"))
		return err == nil && info.Size() >= int64(size)
	})
}

func TestCloseStdinFollowsQueuedInput(t *testing.T) {
	prompt := bytes.Repeat([]byte("p"), 1<<20)
	h := startHolder(t, holderOptions{mode: "echo"})
	transport := connect(t, h, 0, "")
	if err := transport.Write(context.Background(), prompt); err != nil {
		t.Fatal(err)
	}
	if err := transport.CloseStdin(); err != nil {
		t.Fatal(err)
	}
	frames := receiveAllAndAck(t, transport)
	var stdout bytes.Buffer
	for _, frame := range frames {
		if frame.Stream == client.StreamStdout {
			stdout.Write(frame.Data)
		}
		if frame.Stream == client.StreamStderr && bytes.Contains(frame.Data, []byte("stdin is closed")) {
			t.Fatalf("close_stdin overtook queued input: %q", frame.Data)
		}
	}
	if !bytes.Equal(stdout.Bytes(), append([]byte("echo:"), prompt...)) {
		t.Fatalf("echoed %d bytes, want %d", stdout.Len(), len(prompt)+len("echo:"))
	}
	waitHolder(t, h)
}

func TestQueuedInputSurvivesDetach(t *testing.T) {
	firstInput := bytes.Repeat([]byte("q"), 1<<20)
	secondInput := []byte("tail")
	h := startHolder(t, holderOptions{mode: "delayed-echo"})
	first := connect(t, h, 0, "")
	if err := first.Write(context.Background(), firstInput); err != nil {
		t.Fatal(err)
	}
	if err := first.Write(context.Background(), secondInput); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	if err := first.Detach(); err != nil && !errors.Is(err, net.ErrClosed) {
		t.Fatal(err)
	}
	second := connect(t, h, 0, "")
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
	want := append(append([]byte("echo:"), firstInput...), secondInput...)
	if !bytes.Equal(stdout.Bytes(), want) {
		t.Fatalf("echoed %d bytes, want %d", stdout.Len(), len(want))
	}
	waitHolder(t, h)
}

func TestQueuedInputSurvivesConnectionReplacement(t *testing.T) {
	firstInput := bytes.Repeat([]byte("r"), 1<<20)
	secondInput := []byte("after-replacement")
	h := startHolder(t, holderOptions{mode: "delayed-echo"})
	first := connect(t, h, 0, "")
	if err := first.Write(context.Background(), firstInput); err != nil {
		t.Fatal(err)
	}
	if err := first.Write(context.Background(), secondInput); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	second := connect(t, h, 0, "")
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
	want := append(append([]byte("echo:"), firstInput...), secondInput...)
	if !bytes.Equal(stdout.Bytes(), want) {
		t.Fatalf("echoed %d bytes, want %d", stdout.Len(), len(want))
	}
	waitHolder(t, h)
}

func TestInputAfterCloseStdinReportsError(t *testing.T) {
	h := startHolder(t, holderOptions{mode: "ignore-stdin", pipeDrainTimeout: 200 * time.Millisecond})
	transport := connect(t, h, 0, "")
	if err := transport.CloseStdin(); err != nil {
		t.Fatal(err)
	}
	var writeErr *client.WriteError
	if err := transport.Write(context.Background(), []byte("too late")); !errors.As(err, &writeErr) || writeErr.Kind != "stdin_closed" {
		t.Fatalf("closed stdin write error: %v", err)
	}
	if err := transport.Terminate(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	receiveAllAndAck(t, transport)
	waitHolder(t, h)
}

func TestInputQueueOverflowReportsErrorAndKeepsControlResponsive(t *testing.T) {
	const queueBytes = 1 << 20
	h := startHolder(t, holderOptions{mode: "ignore-stdin", inputQueueBytes: queueBytes, pipeDrainTimeout: 200 * time.Millisecond})
	transport := connect(t, h, 0, "")
	if err := transport.Write(context.Background(), make([]byte, queueBytes-64)); err != nil {
		t.Fatal(err)
	}
	var first *client.WriteError
	if err := transport.Write(context.Background(), []byte("overflow")); !errors.As(err, &first) || first.Kind != "input_queue_overflow" {
		t.Fatalf("overflow write error: %v", err)
	}
	var second *client.WriteError
	if err := transport.Write(context.Background(), []byte("still no room")); !errors.As(err, &second) || second.Kind != "input_queue_overflow" {
		t.Fatalf("second overflow write error: %v", err)
	}
	if first.WriteID == 0 || second.WriteID == 0 || first.WriteID == second.WriteID {
		t.Fatalf("write IDs were not correlated: first=%+v second=%+v", first, second)
	}
	if err := transport.Terminate(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	frames := receiveAllAndAck(t, transport)
	assertExitLast(t, frames)
	waitHolder(t, h)
}

// A Write that does not fit is refused as a whole and leaves nothing at the
// agent; the session keeps taking input: the next Write that fits reaches
// the agent in order after the ones before.
func TestInputQueueOverflowRefusesOnlyThatWrite(t *testing.T) {
	const queueBytes = 1 << 20
	// The agent reads nothing until the file appears: with a fixed delay a
	// slow runner let it drain the first write before the second came.
	h := startHolder(t, holderOptions{mode: "echo-on-file", inputQueueBytes: queueBytes,
		environment: map[string]string{"GO_WANT_BONFIRE_HOLDER_STOP_FILE": "read-stdin"}})
	transport := connect(t, h, 0, "")
	first := bytes.Repeat([]byte("a"), 600<<10)
	if err := transport.Write(context.Background(), first); err != nil {
		t.Fatal(err)
	}
	var refused *client.WriteError
	if err := transport.Write(context.Background(), bytes.Repeat([]byte("b"), 600<<10)); !errors.As(err, &refused) || refused.Kind != protocol.ErrorInputQueueOverflow {
		t.Fatalf("overflow write: %v", err)
	}
	if err := transport.Write(context.Background(), []byte("tail")); err != nil {
		t.Fatalf("a write after an overflow: %v", err)
	}
	if err := os.WriteFile(filepath.Join(h.root, "read-stdin"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := transport.CloseStdin(); err != nil {
		t.Fatal(err)
	}
	frames := receiveAllAndAck(t, transport)
	var stdout bytes.Buffer
	for _, frame := range frames {
		if frame.Stream == client.StreamStdout {
			stdout.Write(frame.Data)
		}
	}
	want := append(append([]byte("echo:"), first...), "tail"...)
	if !bytes.Equal(stdout.Bytes(), want) {
		t.Fatalf("the agent got %d bytes (%d b's), want %d", stdout.Len(), bytes.Count(stdout.Bytes(), []byte("b")), len(want))
	}
	waitHolder(t, h)
}

// An accepted input that cannot reach the agent's stdin is the holder's
// error, apart from the agent's stderr, and the exit frame still comes.
func TestInputErrorDoesNotHideExitFrame(t *testing.T) {
	h := startHolder(t, holderOptions{mode: "close-stdin"})
	holderErrors := make(chan client.HolderError, 8)
	transport := connectWith(t, h, client.Options{OnHolderError: func(e client.HolderError) { holderErrors <- e }})
	ready := receiveFrame(t, transport, 5*time.Second)
	if err := transport.Ack(ready.Seq); err != nil {
		t.Fatal(err)
	}
	if err := transport.Write(context.Background(), []byte("after close")); err != nil {
		t.Fatal(err)
	}
	frames := receiveAllAndAck(t, transport)
	assertExitLast(t, frames)
	assertNoHolderTextInStderr(t, frames)
	select {
	case e := <-holderErrors:
		if e.Kind != protocol.ErrorStdinWriteFailed || e.WriteID != 1 || !strings.Contains(e.Message, "agent stdin is closed") {
			t.Fatalf("holder error %+v", e)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the failed input was not reported")
	}
	waitHolder(t, h)
}

// An input that fails while no daemon is attached is told to the next one.
func TestStdinFailureWhileDetachedReachesTheNextClient(t *testing.T) {
	h := failStdinWhileDetached(t, false)
	holderErrors := make(chan client.HolderError, 8)
	second := connectWith(t, h, client.Options{OnHolderError: func(e client.HolderError) { holderErrors <- e }})
	frames := receiveAllAndAck(t, second)
	assertExitLast(t, frames)
	assertNoHolderTextInStderr(t, frames)
	select {
	case e := <-holderErrors:
		// The write id was the first connection's; it means nothing here.
		if e.Kind != protocol.ErrorStdinWriteFailed || e.WriteID != 0 {
			t.Fatalf("holder error %+v", e)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the failed input was not reported to the next client")
	}
	waitHolder(t, h)
}

// failStdinWhileDetached has an input fail to reach the agent's stdin
// while no daemon is attached; then the agent exits, or with keepAgent
// stays until terminated.
func failStdinWhileDetached(t *testing.T, keepAgent bool) *runningHolder {
	t.Helper()
	afterClose := "300"
	if keepAgent {
		afterClose = "30000"
	}
	h := startHolder(t, holderOptions{mode: "close-stdin-on-file", pipeDrainTimeout: 200 * time.Millisecond, environment: map[string]string{
		"GO_WANT_BONFIRE_HOLDER_STOP_FILE":      "close-stdin",
		"GO_WANT_BONFIRE_HOLDER_AFTER_CLOSE_MS": afterClose,
	}})
	first := connect(t, h, 0, "")
	// More than the pipe holds, so the write is still under way when the
	// agent closes its stdin.
	if err := first.Write(context.Background(), make([]byte, 1<<20)); err != nil {
		t.Fatal(err)
	}
	if err := first.Detach(); err != nil && !errors.Is(err, net.ErrClosed) {
		t.Fatal(err)
	}
	spoolSize := func() int64 {
		info, err := os.Stat(filepath.Join(h.sessionDir, "records.log"))
		if err != nil {
			return -1
		}
		return info.Size()
	}
	before := spoolSize()
	if err := os.WriteFile(filepath.Join(h.root, "close-stdin"), []byte("close"), 0o600); err != nil {
		t.Fatal(err)
	}
	if keepAgent {
		// The write fails as the agent closes stdin, just before it prints
		// its first output.
		waitFor(t, 10*time.Second, func() bool { return spoolSize() > before })
		time.Sleep(100 * time.Millisecond)
		return h
	}
	// Wait for the agent to have closed stdin and exited, still detached.
	waitFor(t, 10*time.Second, func() bool { return !processExists(h.metadata.AgentPID) })
	return h
}

// A client without input_result gets what was kept for it as a stderr
// record while the agent runs, as protocol.HolderError says.
func TestStdinFailureWhileDetachedReachesAnOldClientAsStderr(t *testing.T) {
	h := failStdinWhileDetached(t, true)
	conn, decoder := rawConnect(t, h.metadata, 0)
	defer conn.Close()
	encoder := json.NewEncoder(conn)
	reported := false
	terminated := false
	for {
		var record protocol.Record
		_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
		if err := decoder.Decode(&record); err != nil {
			t.Fatal(err)
		}
		if record.Type != "record" {
			t.Fatalf("a client without input_result got %+v", record)
		}
		if record.Stream == "stderr" && bytes.Contains(record.Data, []byte("holder: agent stdin is closed")) {
			reported = true
		}
		if err := encoder.Encode(protocol.ClientMessage{Type: "ack", Seq: record.Seq}); err != nil {
			t.Fatal(err)
		}
		if reported && !terminated {
			terminated = true
			if err := encoder.Encode(protocol.ClientMessage{Type: "terminate", Force: true}); err != nil {
				t.Fatal(err)
			}
		}
		if record.Stream == "exit" {
			break
		}
	}
	if !reported {
		t.Fatal("the kept error did not reach the old client")
	}
	waitHolder(t, h)
}

// An error queued for a connection that ends before it is written (here
// the daemon reads nothing, then goes) waits for the next client.
func TestErrorQueuedForAnEndedConnectionReachesTheNextClient(t *testing.T) {
	const outputSize = 8 << 20
	h := startHolder(t, holderOptions{mode: "bulk-then-wait", pipeDrainTimeout: 200 * time.Millisecond, environment: map[string]string{
		"GO_WANT_BONFIRE_HOLDER_STDOUT": strconv.Itoa(outputSize),
	}})
	waitForSpool(t, h, outputSize)
	conn, _ := rawConnectWith(t, h.metadata, 0, []string{"input_result"})
	time.Sleep(300 * time.Millisecond) // the holder blocks writing records nobody reads
	if err := json.NewEncoder(conn).Encode(protocol.ClientMessage{Type: "future_message"}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond) // reported, queued behind the blocked write
	conn.Close()

	holderErrors := make(chan client.HolderError, 8)
	second := connectWith(t, h, client.Options{OnHolderError: func(e client.HolderError) { holderErrors <- e }})
	select {
	case e := <-holderErrors:
		if e.Kind != protocol.ErrorUnsupportedMessage || e.WriteID != 0 {
			t.Fatalf("holder error %+v", e)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the error queued for the ended connection was lost")
	}
	if err := second.Terminate(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	receiveAllAndAck(t, second)
	waitHolder(t, h)
}

func TestRejectedCloseStdinIsAHolderError(t *testing.T) {
	h := startHolder(t, holderOptions{mode: "ignore-stdin", pipeDrainTimeout: 200 * time.Millisecond})
	holderErrors := make(chan client.HolderError, 8)
	transport := connectWith(t, h, client.Options{OnHolderError: func(e client.HolderError) { holderErrors <- e }})
	for range 2 {
		if err := transport.CloseStdin(); err != nil {
			t.Fatal(err)
		}
	}
	select {
	case e := <-holderErrors:
		if e.Kind != protocol.ErrorCloseStdinRejected || !strings.Contains(e.Message, "close_stdin rejected") {
			t.Fatalf("holder error %+v", e)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the second close_stdin was not reported")
	}
	if err := transport.Terminate(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	frames := receiveAllAndAck(t, transport)
	assertExitLast(t, frames)
	assertNoHolderTextInStderr(t, frames)
	waitHolder(t, h)
}

// A client with input_result gets an unknown message reported as the
// holder's error; one without still gets the stderr record
// (TestUnknownMessageReportsErrorWithoutDisconnecting).
func TestUnknownMessageIsAHolderErrorWithInputResult(t *testing.T) {
	h := startHolder(t, holderOptions{mode: "ignore-stdin", pipeDrainTimeout: 200 * time.Millisecond})
	conn, decoder := rawConnectWith(t, h.metadata, 0, []string{"input_result"})
	defer conn.Close()
	encoder := json.NewEncoder(conn)
	if err := encoder.Encode(protocol.ClientMessage{Type: "future_message"}); err != nil {
		t.Fatal(err)
	}
	var holderErr protocol.HolderError
	if err := decoder.Decode(&holderErr); err != nil {
		t.Fatal(err)
	}
	if holderErr.Type != "holder_error" || holderErr.Kind != protocol.ErrorUnsupportedMessage || !strings.Contains(holderErr.Message, "future_message") {
		t.Fatalf("unknown message response: %+v", holderErr)
	}
	if err := encoder.Encode(protocol.ClientMessage{Type: "terminate", Force: true}); err != nil {
		t.Fatal(err)
	}
	for {
		var record protocol.Record
		if err := decoder.Decode(&record); err != nil {
			t.Fatal(err)
		}
		if record.Stream == "stderr" {
			t.Fatalf("holder text in the agent's stderr: %q", record.Data)
		}
		if err := encoder.Encode(protocol.ClientMessage{Type: "ack", Seq: record.Seq}); err != nil {
			t.Fatal(err)
		}
		if record.Stream == "exit" {
			break
		}
	}
	waitHolder(t, h)
}

func assertNoHolderTextInStderr(t *testing.T, frames []client.Frame) {
	t.Helper()
	for _, frame := range frames {
		if frame.Stream == client.StreamStderr && bytes.Contains(frame.Data, []byte("holder:")) {
			t.Fatalf("holder text in the agent's stderr: %q", frame.Data)
		}
	}
}

func TestAgentEnvironmentIsPreserved(t *testing.T) {
	h := startHolder(t, holderOptions{mode: "environment", environment: map[string]string{
		"CLAUDECODE":                "nested",
		"CLAUDE_CODE_GIT_BASH_PATH": "/bin/bash",
		"HERDR_SESSION":             "pane",
		"BONFIRE_HOLDER_TEST_VALUE": "identity",
	}})
	transport := connect(t, h, 0, "")
	frames := receiveAllAndAck(t, transport)
	var stdout bytes.Buffer
	for _, frame := range frames {
		if frame.Stream == client.StreamStdout {
			stdout.Write(frame.Data)
		}
	}
	for _, want := range []string{
		"CLAUDECODE=nested", "CLAUDE_CODE_GIT_BASH_PATH=/bin/bash",
		"HERDR_SESSION=pane", "BONFIRE_HOLDER_TEST_VALUE=identity",
	} {
		if !strings.Contains(stdout.String(), want) {
			t.Fatalf("environment does not contain %q: %q", want, stdout.String())
		}
	}
	waitHolder(t, h)
}

func TestHolderVersionDoesNotGateAttachment(t *testing.T) {
	h := startHolder(t, holderOptions{mode: "echo"})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	transport, err := client.Connect(ctx, h.metadata, client.Options{RequiredHolderVersion: "incompatible"})
	if err != nil {
		t.Fatalf("holder binary version gated attachment: %v", err)
	}
	if transport.HolderVersion() != protocol.HolderVersion {
		t.Fatalf("reported holder version %q", transport.HolderVersion())
	}
	if err := transport.Write(ctx, []byte("ok")); err != nil {
		t.Fatal(err)
	}
	if err := transport.CloseStdin(); err != nil {
		t.Fatal(err)
	}
	receiveAllAndAck(t, transport)
	waitHolder(t, h)
}

func TestProtocolMajorMismatchIsRejected(t *testing.T) {
	h := startHolder(t, holderOptions{mode: "echo"})
	conn, err := net.DialTimeout("unix", h.metadata.Socket, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	decoder := json.NewDecoder(conn)
	var greeting protocol.Greeting
	if err := decoder.Decode(&greeting); err != nil {
		t.Fatal(err)
	}
	if err := json.NewEncoder(conn).Encode(protocol.ClientMessage{Type: "hello", ProtocolVersion: protocol.Version + 1}); err != nil {
		t.Fatal(err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(time.Second))
	var record protocol.Record
	if err := decoder.Decode(&record); err == nil {
		t.Fatalf("incompatible protocol remained connected: %+v", record)
	}
	transport := connect(t, h, 0, "")
	for _, want := range []string{"ack", "input", "input_result", "close_stdin", "terminate"} {
		if !containsString(transport.Capabilities(), want) {
			t.Fatalf("client capabilities %v do not contain %q", transport.Capabilities(), want)
		}
	}
	if err := transport.Terminate(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	receiveAllAndAck(t, transport)
	waitHolder(t, h)
}

func TestGreetingAdvertisesCapabilities(t *testing.T) {
	h := startHolder(t, holderOptions{mode: "ignore-stdin"})
	conn, err := net.DialTimeout("unix", h.metadata.Socket, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	var greeting protocol.Greeting
	if err := json.NewDecoder(conn).Decode(&greeting); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"ack", "input", "input_result", "close_stdin", "terminate"} {
		if !containsString(greeting.Capabilities, want) {
			t.Fatalf("capabilities %v do not contain %q", greeting.Capabilities, want)
		}
	}
	transport := connect(t, h, 0, "")
	if err := transport.Terminate(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	receiveAllAndAck(t, transport)
	waitHolder(t, h)
}

func TestUnknownMessageReportsErrorWithoutDisconnecting(t *testing.T) {
	h := startHolder(t, holderOptions{mode: "ignore-stdin", pipeDrainTimeout: 200 * time.Millisecond})
	conn, decoder := rawConnect(t, h.metadata, 0)
	defer conn.Close()
	encoder := json.NewEncoder(conn)
	if err := encoder.Encode(protocol.ClientMessage{Type: "future_message"}); err != nil {
		t.Fatal(err)
	}
	var record protocol.Record
	if err := decoder.Decode(&record); err != nil {
		t.Fatal(err)
	}
	if record.Stream != "stderr" || !bytes.Contains(record.Data, []byte("unsupported client message")) {
		t.Fatalf("unknown message response: %+v", record)
	}
	if err := encoder.Encode(protocol.ClientMessage{Type: "ack", Seq: record.Seq}); err != nil {
		t.Fatal(err)
	}
	if err := encoder.Encode(protocol.ClientMessage{Type: "terminate", Force: true}); err != nil {
		t.Fatal(err)
	}
	for {
		if err := decoder.Decode(&record); err != nil {
			t.Fatal(err)
		}
		if err := encoder.Encode(protocol.ClientMessage{Type: "ack", Seq: record.Seq}); err != nil {
			t.Fatal(err)
		}
		if record.Stream == "exit" {
			break
		}
	}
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
	assertExitLast(t, frames)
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
	if err := os.WriteFile(h.logPath, []byte("finished\n"), 0o600); err != nil {
		t.Fatal(err)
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
	frames, err := client.ReadCompleted(discovery.Entry{SessionDir: h.sessionDir, Metadata: metadata}, 0)
	if err != nil {
		t.Fatal(err)
	}
	assertExitLast(t, frames)
}

func TestOrphanTimeoutPausesWhileDaemonIsConnected(t *testing.T) {
	h := startHolder(t, holderOptions{mode: "bulk", orphanTimeout: 100 * time.Millisecond, environment: map[string]string{
		"GO_WANT_BONFIRE_HOLDER_STDOUT": "1024",
	}})
	transport := connect(t, h, 0, "")
	for range transport.Frames() {
	}
	time.Sleep(250 * time.Millisecond)
	select {
	case <-h.done:
		t.Fatalf("holder timed out while daemon was connected: %v", h.runErr)
	default:
	}
	if err := transport.Detach(); err != nil && !errors.Is(err, net.ErrClosed) {
		t.Fatal(err)
	}
	waitHolder(t, h)
	metadata, err := discovery.Load(discovery.Path(h.sessionDir))
	if err != nil || metadata.Status != discovery.StatusCompletedUnacked {
		t.Fatalf("metadata after disconnected timeout: %+v, %v", metadata, err)
	}
}

func TestAbnormalShutdownWritesTerminatedMetadata(t *testing.T) {
	h := startHolder(t, holderOptions{mode: "ignore-stdin", pipeDrainTimeout: 200 * time.Millisecond})
	h.cancel()
	select {
	case <-h.done:
	case <-time.After(5 * time.Second):
		t.Fatal("holder did not stop after context cancellation")
	}
	if !errors.Is(h.runErr, context.Canceled) {
		t.Fatalf("shutdown error %v", h.runErr)
	}
	metadata, err := discovery.Load(discovery.Path(h.sessionDir))
	if err != nil {
		t.Fatal(err)
	}
	if metadata.Status != discovery.StatusTerminated || metadata.PID != 0 || metadata.AgentPID != 0 || metadata.EndedAt.IsZero() {
		t.Fatalf("terminated metadata: %+v", metadata)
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
	h.logPath = filepath.Join(h.sessionDir, "holder-"+id+".log")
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
		PipeDrainTimeout: options.pipeDrainTimeout,
		CompactThreshold: options.compactThreshold,
		ReplayBatchBytes: options.replayBatchBytes,
		InputQueueBytes:  options.inputQueueBytes,
		LogPath:          h.logPath,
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
	return connectWith(t, h, client.Options{LastAckSeq: lastAck, RequiredHolderVersion: requiredVersion})
}

func connectWith(t *testing.T, h *runningHolder, options client.Options) *client.Client {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	transport, err := client.Connect(ctx, h.metadata, options)
	if err != nil {
		t.Fatal(err)
	}
	return transport
}

func rawConnect(t *testing.T, metadata discovery.Metadata, lastAck uint64) (net.Conn, *json.Decoder) {
	t.Helper()
	return rawConnectWith(t, metadata, lastAck, nil)
}

func rawConnectWith(t *testing.T, metadata discovery.Metadata, lastAck uint64, capabilities []string) (net.Conn, *json.Decoder) {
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
	if err := json.NewEncoder(conn).Encode(protocol.ClientMessage{Type: "hello", ProtocolVersion: protocol.Version, LastSeq: lastAck, Capabilities: capabilities}); err != nil {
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
	const stallTimeout = 30 * time.Second
	timer := time.NewTimer(stallTimeout)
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
			timer.Reset(stallTimeout)
		case <-timer.C:
			t.Fatalf("no replay progress for %s after %d frames (reader error: %v)", stallTimeout, len(frames), transport.Err())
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
	for _, path := range []string{
		discovery.Path(h.sessionDir), filepath.Join(h.sessionDir, "records.log"),
		h.logPath, h.metadata.Socket,
	} {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s was not removed: %v", path, err)
		}
	}
	if info, err := os.Stat(h.sessionDir); err != nil || !info.IsDir() {
		t.Errorf("session directory was removed: %v", err)
	}
}

func helperPID(t *testing.T, frames []client.Frame, prefix string) int {
	t.Helper()
	for _, frame := range frames {
		if frame.Stream != client.StreamStdout {
			continue
		}
		for _, line := range strings.Split(string(frame.Data), "\n") {
			if !strings.HasPrefix(line, prefix) {
				continue
			}
			pid, err := strconv.Atoi(strings.TrimPrefix(line, prefix))
			if err != nil {
				t.Fatalf("parse helper pid from %q: %v", line, err)
			}
			return pid
		}
	}
	t.Fatalf("missing helper pid prefix %q in %+v", prefix, frames)
	return 0
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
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

// After a graceful terminate closes stdin the holder still takes inputs,
// and each fails at once in the writer. Every input's write_accepted must
// come before the stdin_write_failed about it, or the client would take the
// error for the input's answer.
func TestWriteAcceptedComesBeforeItsStdinFailure(t *testing.T) {
	h := startHolder(t, holderOptions{mode: "ignore-stdin", terminateGrace: 10 * time.Second, pipeDrainTimeout: 200 * time.Millisecond})
	conn, decoder := rawConnectWith(t, h.metadata, 0, []string{"input_result"})
	defer conn.Close()
	encoder := json.NewEncoder(conn)
	if err := encoder.Encode(protocol.ClientMessage{Type: "terminate", GraceMillis: 8000}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	const n = 1000
	go func() {
		for id := uint64(1); id <= n; id++ {
			if err := encoder.Encode(protocol.ClientMessage{Type: "input", Data: []byte("x"), WriteID: id}); err != nil {
				return
			}
		}
	}()
	first := map[uint64]string{}
	for answers := 0; answers < 2*n; {
		var message struct {
			Type    string `json:"type"`
			Kind    string `json:"kind"`
			WriteID uint64 `json:"write_id"`
		}
		_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		if err := decoder.Decode(&message); err != nil {
			t.Fatalf("after %d answers: %v", answers, err)
		}
		switch message.Type {
		case "write_accepted", "holder_error":
			answers++
			if _, ok := first[message.WriteID]; !ok {
				first[message.WriteID] = message.Type + "/" + message.Kind
			}
		}
	}
	for id, kind := range first {
		if kind != "write_accepted/" {
			t.Fatalf("write %d first got %s", id, kind)
		}
	}
	_ = encoder.Encode(protocol.ClientMessage{Type: "terminate", Force: true})
}

// The same through client.Write: every Write is accepted, and the failures
// go to OnHolderError.
func TestWriteIsNotAnsweredByItsStdinFailure(t *testing.T) {
	h := startHolder(t, holderOptions{mode: "ignore-stdin", terminateGrace: 10 * time.Second, pipeDrainTimeout: 200 * time.Millisecond})
	var reported atomic.Int32
	transport := connectWith(t, h, client.Options{OnHolderError: func(client.HolderError) { reported.Add(1) }})
	if err := transport.Terminate(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	const n = 1000
	errs := make(chan error, n)
	var wait sync.WaitGroup
	for range n {
		wait.Add(1)
		go func() {
			defer wait.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			errs <- transport.Write(ctx, []byte("x"))
		}()
	}
	wait.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("write: %v", err)
		}
	}
	waitFor(t, 5*time.Second, func() bool { return reported.Load() == n })
	_ = transport.Terminate(context.Background(), true)
}
