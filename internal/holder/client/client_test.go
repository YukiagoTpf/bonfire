package client

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/holder/discovery"
	"github.com/YukiagoTpf/bonfire/internal/holder/protocol"
	"github.com/YukiagoTpf/bonfire/internal/holder/spool"
)

func TestReadCompletedReplaysRetainedSpool(t *testing.T) {
	sessionDir := t.TempDir()
	store, err := spool.OpenNew(filepath.Join(sessionDir, "records.log"), spool.DefaultCompactThreshold)
	if err != nil {
		t.Fatal(err)
	}
	for _, record := range []protocol.Record{
		{Stream: "stdout", Data: []byte("done\n")},
		{Stream: "exit", Data: []byte(`{"code":0}`)},
	} {
		if _, err := store.Append(record); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	entry := discovery.Entry{
		SessionDir: sessionDir,
		Metadata:   discovery.Metadata{HolderID: "holder", Status: discovery.StatusCompletedUnacked},
	}
	frames, err := ReadCompleted(entry, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(frames) != 2 || frames[0].Seq != 1 || frames[1].Stream != StreamExit {
		t.Fatalf("frames: %+v", frames)
	}
	frames, err = ReadCompleted(entry, 1)
	if err != nil || len(frames) != 1 || frames[0].Seq != 2 {
		t.Fatalf("resumed frames: %+v, %v", frames, err)
	}
	entry.Metadata.Status = discovery.StatusTerminated
	frames, err = ReadCompleted(entry, 0)
	if err != nil || len(frames) != 2 || frames[1].Stream != StreamExit {
		t.Fatalf("terminated frames: %+v, %v", frames, err)
	}
	entry.Metadata = discovery.Metadata{
		HolderID: "holder", Status: discovery.StatusRunning, PID: 1 << 30,
		Socket: filepath.Join(sessionDir, "missing.sock"),
	}
	frames, err = ReadCompleted(entry, 0)
	if err != nil || len(frames) != 2 {
		t.Fatalf("confirmed-dead running frames: %+v, %v", frames, err)
	}
}

// fakeHolder accepts one client on a unix socket and lets the test answer
// its messages by hand.
func fakeHolder(t *testing.T) (discovery.Metadata, <-chan net.Conn) {
	t.Helper()
	dir, err := os.MkdirTemp(shortTempBase(), "bc-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "h.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	conns := make(chan net.Conn, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		t.Cleanup(func() { _ = conn.Close() })
		_ = json.NewEncoder(conn).Encode(protocol.Greeting{
			Type: "greeting", ProtocolVersion: protocol.Version, HolderID: "fake", Capabilities: protocol.SupportedCapabilities(),
		})
		conns <- conn
	}()
	return discovery.Metadata{HolderID: "fake", Socket: socket, Status: discovery.StatusRunning}, conns
}

func shortTempBase() string {
	if runtime.GOOS == "windows" {
		return ""
	}
	return "/tmp"
}

// An error about an accepted input that arrives ahead of the input's
// write_accepted is not the Write's answer: Write waits for the answer and
// the error goes to OnHolderError.
func TestWriteIsNotAnsweredByAnErrorAboutAnAcceptedInput(t *testing.T) {
	metadata, conns := fakeHolder(t)
	holderErrors := make(chan HolderError, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, err := Connect(ctx, metadata, Options{OnHolderError: func(e HolderError) { holderErrors <- e }})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Detach()
	conn := <-conns
	decoder := json.NewDecoder(conn)
	var hello protocol.ClientMessage
	if err := decoder.Decode(&hello); err != nil || hello.Type != "hello" {
		t.Fatalf("hello %+v, %v", hello, err)
	}
	written := make(chan error, 1)
	go func() { written <- c.Write(ctx, []byte("x")) }()
	var input protocol.ClientMessage
	if err := decoder.Decode(&input); err != nil || input.Type != "input" || input.WriteID == 0 {
		t.Fatalf("input %+v, %v", input, err)
	}
	encoder := json.NewEncoder(conn)
	if err := encoder.Encode(protocol.HolderError{
		Type: "holder_error", Kind: protocol.ErrorStdinWriteFailed, WriteID: input.WriteID, Message: "agent stdin is closed",
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case e := <-holderErrors:
		if e.Kind != protocol.ErrorStdinWriteFailed || e.WriteID != input.WriteID {
			t.Fatalf("holder error %+v", e)
		}
	case err := <-written:
		t.Fatalf("Write took the error about its accepted input for its answer: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("the error was not reported")
	}
	if err := encoder.Encode(protocol.WriteAccepted{Type: "write_accepted", WriteID: input.WriteID}); err != nil {
		t.Fatal(err)
	}
	if err := <-written; err != nil {
		t.Fatalf("accepted write: %v", err)
	}

	// A refusal still answers its Write.
	go func() { written <- c.Write(ctx, []byte("y")) }()
	if err := decoder.Decode(&input); err != nil {
		t.Fatal(err)
	}
	if err := encoder.Encode(protocol.HolderError{
		Type: "holder_error", Kind: protocol.ErrorStdinClosed, WriteID: input.WriteID, Message: "agent stdin is closing or closed",
	}); err != nil {
		t.Fatal(err)
	}
	var refused *WriteError
	if err := <-written; !errors.As(err, &refused) || refused.Kind != protocol.ErrorStdinClosed {
		t.Fatalf("refused write: %v", err)
	}
}

func TestConnectFromNewestBypassesReplayGap(t *testing.T) {
	dir, err := os.MkdirTemp(shortTempBase(), "bc-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "h.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })

	hellos := make(chan protocol.ClientMessage, 2)
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				_ = json.NewEncoder(c).Encode(protocol.Greeting{
					Type:            "greeting",
					ProtocolVersion: protocol.Version,
					HolderID:        "compacted",
					OldestSeq:       50,
					NewestSeq:       100,
					Capabilities:    protocol.SupportedCapabilities(),
				})
				var h protocol.ClientMessage
				if err := json.NewDecoder(c).Decode(&h); err == nil {
					hellos <- h
				}
				// Hold open until client detaches.
				buf := make([]byte, 16)
				_, _ = c.Read(buf)
			}(conn)
		}
	}()

	meta := discovery.Metadata{HolderID: "compacted", Socket: socket, Status: discovery.StatusRunning}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Normal Connect(LastAckSeq: 0) fails with ErrReplayGap because OldestSeq == 50.
	if _, err := Connect(ctx, meta, Options{LastAckSeq: 0}); !errors.Is(err, ErrReplayGap) {
		t.Fatalf("expected ErrReplayGap for LastAckSeq=0, got %v", err)
	}

	// FromNewest connects at greeting.NewestSeq (100) without ErrReplayGap.
	c, err := Connect(ctx, meta, Options{FromNewest: true})
	if err != nil {
		t.Fatalf("Connect(FromNewest: true) failed: %v", err)
	}
	defer c.Detach()

	select {
	case h := <-hellos:
		if h.Type != "hello" || h.LastSeq != 100 {
			t.Fatalf("hello = %+v, want LastSeq=100", h)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for hello")
	}
}
