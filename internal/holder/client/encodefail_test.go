package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/holder/protocol"
)

// A Write whose socket write fails part way (here: the holder stops reading and
// ctx's deadline cuts the write off) may have left part or all of the input at
// the holder: it is not ErrNotSent.
func TestEncodeFailureIsNotNotSent(t *testing.T) {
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
	// The holder reads nothing more: a large input fills the socket buffers.
	short, stop := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer stop()
	err = c.Write(short, bytes.Repeat([]byte("x"), 32<<20))
	if err == nil {
		t.Fatal("Write into a holder that reads nothing succeeded")
	}
	if errors.Is(err, ErrNotSent) {
		t.Fatalf("Write cut off part way = %v, want not ErrNotSent", err)
	}
}
