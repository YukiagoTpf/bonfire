package main

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// daemonEnd records what the plugin reports.
type daemonEnd struct {
	mu  sync.Mutex
	evs []*pb.Envelope
}

func (d *daemonEnd) HandleRequest(context.Context, *pb.Envelope) (*pb.Envelope, error) {
	return nil, protocol.Errorf(protocol.CodeUnsupported, "test")
}

func (d *daemonEnd) HandleEvent(_ context.Context, ev *pb.Envelope) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.evs = append(d.evs, ev)
}

// column is the card's column in the latest session list.
func (d *daemonEnd) column(id string) string {
	d.mu.Lock()
	defer d.mu.Unlock()
	for i := len(d.evs) - 1; i >= 0; i-- {
		if r := d.evs[i].GetSessionsReport(); r != nil {
			for _, s := range r.Sessions {
				if s.SessionId == id {
					return s.BoardColumn
				}
			}
			return ""
		}
	}
	return ""
}

func waitColumn(t *testing.T, d *daemonEnd, id, want string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for d.column(id) != want {
		if time.Now().After(deadline) {
			t.Fatalf("column %q, want %q", d.column(id), want)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestBoard(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a, b := protocol.Pipe()
	d := &daemonEnd{}
	p := &plugin{env: "plugin:echo", sessions: map[string]*session{}}
	p.conn = protocol.NewConn(a, p, nil)
	dc := protocol.NewConn(b, d, nil)
	go p.conn.Run(ctx)
	go dc.Run(ctx)

	if info := p.info(); !protocol.HasCap(info.Caps, protocol.EnvCapBoard) || len(info.Board.GetColumns()) != 4 {
		t.Fatalf("env %v", info)
	}
	call := func(body *pb.Envelope) (*pb.Envelope, error) {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		return dc.Call(ctx, body)
	}
	reply, err := call(&pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{EnvId: p.env, Launcher: "echo"}}})
	if err != nil {
		t.Fatal(err)
	}
	ref := reply.GetSessionSummary().GetRef()
	id := ref.GetSessionId()
	waitColumn(t, d, id, colTodo)

	// Talking moves it along: working, then answered.
	if _, err := call(&pb.Envelope{Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{Session: ref, Text: "hi"}}}); err != nil {
		t.Fatal(err)
	}
	waitColumn(t, d, id, colDoing)
	waitColumn(t, d, id, colReview)

	// A phone moves it.
	move := func(col string) error {
		_, err := call(&pb.Envelope{Body: &pb.Envelope_MoveCard{MoveCard: &pb.MoveCard{Session: ref, Column: col}}})
		return err
	}
	if err := move(colDone); err != nil {
		t.Fatal(err)
	}
	waitColumn(t, d, id, colDone)
	if err := move(colDoing); protocol.CodeOf(err) != protocol.CodeInvalid {
		t.Fatalf("move into 进行中: %v", err)
	}
	if err := move("nope"); protocol.CodeOf(err) != protocol.CodeInvalid {
		t.Fatalf("move into no column: %v", err)
	}
}
