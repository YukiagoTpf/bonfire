package protocol

import (
	"bytes"
	"context"
	"errors"
	"io"
	"sync"
	"testing"
	"time"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

type testHandler struct {
	mu     sync.Mutex
	events []string
	serve  func(ctx context.Context, req *pb.Envelope) (*pb.Envelope, error)
}

func (h *testHandler) HandleRequest(ctx context.Context, req *pb.Envelope) (*pb.Envelope, error) {
	return h.serve(ctx, req)
}

func (h *testHandler) HandleEvent(_ context.Context, ev *pb.Envelope) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.events = append(h.events, ev.GetPaneSeen().GetSessionId())
}

func (h *testHandler) seen() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.events...)
}

func pair(t *testing.T, server *testHandler) (*Conn, *Conn) {
	t.Helper()
	ta, tb := Pipe()
	client := NewConn(ta, &testHandler{}, nil)
	srv := NewConn(tb, server, nil)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go client.Run(ctx)
	go srv.Run(ctx)
	return client, srv
}

func screenReq(n uint32) *pb.Envelope {
	return &pb.Envelope{Body: &pb.Envelope_ReadScreen{ReadScreen: &pb.ReadScreen{Lines: n}}}
}

func TestCallReply(t *testing.T) {
	h := &testHandler{serve: func(_ context.Context, req *pb.Envelope) (*pb.Envelope, error) {
		n := req.GetReadScreen().GetLines()
		return &pb.Envelope{Body: &pb.Envelope_Screen{Screen: &pb.Screen{Text: string(rune('a' + n))}}}, nil
	}}
	client, _ := pair(t, h)
	ctx := context.Background()

	var wg sync.WaitGroup
	for i := uint32(0); i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			reply, err := client.Call(ctx, screenReq(i))
			if err != nil {
				t.Errorf("call %d: %v", i, err)
				return
			}
			if got, want := reply.GetScreen().GetText(), string(rune('a'+i)); got != want {
				t.Errorf("call %d: got %q, want %q", i, got, want)
			}
		}()
	}
	wg.Wait()
}

func TestNilReplyIsOk(t *testing.T) {
	h := &testHandler{serve: func(context.Context, *pb.Envelope) (*pb.Envelope, error) { return nil, nil }}
	client, _ := pair(t, h)
	reply, err := client.Call(context.Background(), screenReq(1))
	if err != nil || reply.GetOk() == nil {
		t.Fatalf("got %v, %v; want Ok", reply, err)
	}
}

func TestErrorReply(t *testing.T) {
	h := &testHandler{serve: func(context.Context, *pb.Envelope) (*pb.Envelope, error) {
		return nil, Errorf(CodeNotFound, "no such session")
	}}
	client, _ := pair(t, h)
	_, err := client.Call(context.Background(), screenReq(1))
	if CodeOf(err) != CodeNotFound {
		t.Fatalf("got %v, want not_found", err)
	}
}

func TestInternalErrorsAreNotLeaked(t *testing.T) {
	h := &testHandler{serve: func(context.Context, *pb.Envelope) (*pb.Envelope, error) {
		return nil, errors.New("secret path /home/me/.token")
	}}
	client, _ := pair(t, h)
	_, err := client.Call(context.Background(), screenReq(1))
	var pe *Error
	if !errors.As(err, &pe) || pe.Code() != CodeInternal || bytes.Contains([]byte(pe.Error()), []byte("secret")) {
		t.Fatalf("got %v, want a generic internal error", err)
	}
}

func TestEventsKeepOrder(t *testing.T) {
	h := &testHandler{serve: func(context.Context, *pb.Envelope) (*pb.Envelope, error) { return nil, nil }}
	client, _ := pair(t, h)
	ctx := context.Background()
	want := []string{"a", "b", "c", "d", "e"}
	for _, id := range want {
		ev := &pb.Envelope{Body: &pb.Envelope_PaneSeen{PaneSeen: &pb.PaneSeen{SessionId: id}}}
		if err := client.Notify(ctx, ev); err != nil {
			t.Fatal(err)
		}
	}
	deadline := time.Now().Add(2 * time.Second)
	for len(h.seen()) < len(want) && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if got := h.seen(); len(got) != len(want) || got[0] != "a" || got[4] != "e" {
		t.Fatalf("events %v, want %v", got, want)
	}
}

func TestPendingCallFailsInFlightOnClose(t *testing.T) {
	started := make(chan struct{})
	h := &testHandler{serve: func(ctx context.Context, _ *pb.Envelope) (*pb.Envelope, error) {
		close(started)
		<-ctx.Done()
		return nil, ctx.Err()
	}}
	client, srv := pair(t, h)
	errc := make(chan error, 1)
	go func() {
		_, err := client.Call(context.Background(), screenReq(1))
		errc <- err
	}()
	<-started
	srv.Close("test")
	select {
	case err := <-errc:
		var pe *Error
		if !errors.As(err, &pe) || pe.Code() != CodeDisconnected || !pe.Msg.GetInFlight() {
			t.Fatalf("got %v, want disconnected with in_flight", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("call did not fail after close")
	}
}

func TestStreamFraming(t *testing.T) {
	pr, pw := io.Pipe()
	w := NewStream(nil, pw, pw)
	r := NewStream(pr, nil, nil)
	frames := [][]byte{[]byte("one"), {}, bytes.Repeat([]byte("x"), 70000)}
	go func() {
		for _, f := range frames {
			if err := w.WriteFrame(context.Background(), f); err != nil {
				t.Error(err)
			}
		}
		w.Close("")
	}()
	for i, want := range frames {
		got, err := r.ReadFrame(context.Background())
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("frame %d: got %d bytes, err %v", i, len(got), err)
		}
	}
	if _, err := r.ReadFrame(context.Background()); err != io.EOF {
		t.Fatalf("got %v, want EOF", err)
	}
}
