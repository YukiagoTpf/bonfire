package client

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/holder/protocol"
)

// A Write that never reaches the socket says so: ErrNotSent, still matching the
// underlying error (ctx.Err(), net.ErrClosed).
func TestWriteNotSent(t *testing.T) {
	metadata, conns := fakeHolder(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, err := Connect(ctx, metadata, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Detach()
	conn := <-conns
	var hello protocol.ClientMessage
	if err := json.NewDecoder(conn).Decode(&hello); err != nil || hello.Type != "hello" {
		t.Fatalf("hello %+v, %v", hello, err)
	}

	done, stop := context.WithCancel(context.Background())
	stop()
	if err := c.Write(done, []byte("x")); !errors.Is(err, ErrNotSent) || !errors.Is(err, context.Canceled) {
		t.Fatalf("Write with an ended ctx = %v, want ErrNotSent and context.Canceled", err)
	}

	// ctx ends while another write holds the socket: nothing is written.
	c.writeMu.Lock()
	short, stopShort := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer stopShort()
	waited := make(chan error, 1)
	go func() { waited <- c.Write(short, []byte("w")) }()
	<-short.Done()
	time.Sleep(10 * time.Millisecond)
	c.writeMu.Unlock()
	if err := <-waited; !errors.Is(err, ErrNotSent) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Write whose ctx ended waiting for the socket = %v, want ErrNotSent and DeadlineExceeded", err)
	}

	// The holder goes away: once the reader stopped, Writes are not sent.
	_ = conn.Close()
	deadline := time.Now().Add(5 * time.Second)
	for {
		err := c.Write(ctx, []byte("y"))
		if errors.Is(err, ErrNotSent) {
			if !errors.Is(err, net.ErrClosed) {
				t.Fatalf("not-sent Write after close = %v, want net.ErrClosed too", err)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("Write after the holder closed = %v, want ErrNotSent", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
