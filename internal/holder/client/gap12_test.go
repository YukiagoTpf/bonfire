package client

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/holder/protocol"
)

// Round-12 review: a Write whose input reached the socket is never ErrNotSent,
// even when ctx ends before the holder answers (the holder may have taken it).
// Kills C5 (the wait's ctx.Err wrapped as ErrNotSent).
func TestGap12WrittenInputIsNotNotSent(t *testing.T) {
	metadata, conns := fakeHolder(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, err := Connect(ctx, metadata, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Detach()
	conn := <-conns
	dec := json.NewDecoder(conn)
	var hello protocol.ClientMessage
	if err := dec.Decode(&hello); err != nil || hello.Type != "hello" {
		t.Fatalf("hello %+v, %v", hello, err)
	}
	got := make(chan protocol.ClientMessage, 1)
	go func() {
		var m protocol.ClientMessage
		if dec.Decode(&m) == nil {
			got <- m
		}
	}()
	short, stop := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer stop()
	err = c.Write(short, []byte("x"))
	select {
	case m := <-got:
		if m.Type != "input" {
			t.Fatalf("holder read %+v", m)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the input never reached the holder")
	}
	if !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrNotSent) {
		t.Fatalf("Write whose input reached the holder = %v, want DeadlineExceeded and not ErrNotSent", err)
	}
}
