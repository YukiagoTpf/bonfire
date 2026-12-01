package main

import (
	"context"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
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

// startEcho uses the real plugin protocol with a clock controlled by synctest.
func startEcho(t *testing.T, prompt string) (*daemonEnd, *pb.SessionRef, func(*pb.Envelope) *pb.Envelope) {
	t.Helper()
	a, b := protocol.Pipe()
	d := &daemonEnd{}
	p := &plugin{env: "plugin:echo", sessions: map[string]*session{}}
	p.conn = protocol.NewConn(a, p, nil)
	dc := protocol.NewConn(b, d, nil)
	go p.conn.Run(t.Context())
	go dc.Run(t.Context())
	call := func(req *pb.Envelope) *pb.Envelope {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		reply, err := dc.Call(ctx, req)
		if err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		return reply
	}
	reply := call(&pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{
		EnvId: p.env, Launcher: "echo", Prompt: prompt,
	}}})
	return d, reply.GetSessionSummary().GetRef(), call
}

func TestStreamParsing(t *testing.T) {
	for _, tc := range []struct {
		text string
		want int
	}{
		{"stream", 200},
		{"  stream\t1  ", 1},
		{"stream 2000", 2000},
		{"stream 0", 0},
		{"stream -1", 0},
		{"stream 2001", 0},
		{"stream 99999999999999999999", 0},
		{"stream two", 0},
		{"stream 2 extra", 0},
		{"streaming 2", 0},
	} {
		t.Run(tc.text, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				d, ref, call := startEcho(t, "")
				call(&pb.Envelope{Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{Session: ref, Text: tc.text}}})
				time.Sleep(time.Second + time.Duration(tc.want)*250*time.Millisecond)
				synctest.Wait()
				var updates int
				var last *pb.Item
				for _, ev := range d.evs {
					if tail := ev.GetLiveTail().GetText(); tail != "" {
						updates++
						if len(tail) > 8<<10 {
							t.Fatalf("live update is too large: %d bytes", len(tail))
						}
					}
					for _, it := range ev.GetItemsReport().GetItems() {
						last = it
					}
				}
				if updates != tc.want {
					t.Fatalf("got %d live updates, want %d", updates, tc.want)
				}
				if last.GetRole() != pb.Role_ROLE_ASSISTANT || !last.GetTurnEnd() {
					t.Fatalf("last item did not complete the reply: %v", last)
				}
				if tc.want == 0 && last.GetText() != tc.text {
					t.Fatalf("echo = %q, want %q", last.GetText(), tc.text)
				}
			})
		})
	}
}

func TestStreamTurnEnd(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d, ref, _ := startEcho(t, "stream 10")
		for slice := 1; slice <= 10; slice++ {
			time.Sleep(250 * time.Millisecond)
			synctest.Wait()
			var tails []string
			var saved []string
			var ends int
			for _, ev := range d.evs {
				if tail := ev.GetLiveTail(); tail.GetText() != "" {
					if tail.GetSession().GetEnvId() != ref.GetEnvId() || tail.GetSession().GetSessionId() != ref.GetSessionId() {
						t.Fatalf("tail has wrong session: %v", tail.GetSession())
					}
					tails = append(tails, tail.GetText())
				}
				for _, it := range ev.GetItemsReport().GetItems() {
					if it.GetRole() == pb.Role_ROLE_ASSISTANT {
						saved = append(saved, it.GetText())
					}
					if it.GetTurnEnd() {
						ends++
						if len(tails) != 10 || it.GetText() != tails[9] {
							t.Fatalf("turn ended before the last live update: %v", it)
						}
					}
				}
				for _, session := range ev.GetSessionsReport().GetSessions() {
					if session.GetHostStatus() == pb.HostStatus_HOST_STATUS_DONE && ends == 0 {
						t.Fatal("session reported completion before the turn ended")
					}
				}
			}
			if len(tails) != slice {
				t.Fatalf("after slice %d, got %d live updates", slice, len(tails))
			}
			if slice >= 2 && slice <= 8 && (len(tails[slice-1]) <= len(tails[slice-2]) || !strings.HasPrefix(tails[slice-1], tails[slice-2])) {
				t.Fatalf("live text did not grow on slice %d", slice)
			}
			if slice < 10 {
				if ends != 0 || d.column(ref.GetSessionId()) != colDoing {
					t.Fatalf("turn finished early on slice %d", slice)
				}
				continue
			}
			if ends != 1 || d.column(ref.GetSessionId()) != colReview {
				t.Fatalf("after last slice, got %d turn ends and column %q", ends, d.column(ref.GetSessionId()))
			}
			if len(saved) != 2 || saved[0] != tails[7] || saved[1] != tails[9] {
				t.Fatalf("transcript does not contain both streamed blocks: %v", saved)
			}
			if !strings.Contains(saved[0], "\n- ") || strings.Count(saved[0], "```") != 2 {
				t.Fatalf("streamed block is missing a list or fenced code: %q", saved[0])
			}
		}
	})
}

func TestStreamStops(t *testing.T) {
	for _, mode := range []string{"interrupt", "end"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				d, ref, call := startEcho(t, "stream 10")
				time.Sleep(500 * time.Millisecond)
				synctest.Wait()
				var partial string
				for _, ev := range d.evs {
					if text := ev.GetLiveTail().GetText(); text != "" {
						partial = text
					}
				}
				if partial == "" {
					t.Fatal("no live text before stop")
				}
				before := len(d.evs)
				if mode == "interrupt" {
					call(&pb.Envelope{Body: &pb.Envelope_Interrupt{Interrupt: &pb.Interrupt{Session: ref}}})
				} else {
					call(&pb.Envelope{Body: &pb.Envelope_EndSession{EndSession: &pb.EndSession{Session: ref}}})
					if col := d.column(ref.GetSessionId()); col != "" {
						t.Fatalf("ended session is still reported in column %q", col)
					}
				}
				var stopped []*pb.Item
				for _, ev := range d.evs[before:] {
					stopped = append(stopped, ev.GetItemsReport().GetItems()...)
				}
				if len(stopped) != 2 || stopped[0].GetText() != partial || stopped[0].GetTurnEnd() ||
					stopped[1].GetNoticeKind() != "interrupted" || !stopped[1].GetTurnEnd() {
					t.Fatalf("stop did not save the partial reply and end the turn: %v", stopped)
				}
				after := len(d.evs)
				time.Sleep(3 * time.Second)
				synctest.Wait()
				if len(d.evs) != after {
					t.Fatalf("stream reported more after stop: %v", d.evs[after:])
				}
			})
		})
	}
}

func TestStreamKeepsRepliesInTheirTurns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d, ref, call := startEcho(t, "hello")
		send := func(text string) {
			call(&pb.Envelope{Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{Session: ref, Text: text}}})
		}
		time.Sleep(500 * time.Millisecond)
		send("stream 10")
		time.Sleep(500 * time.Millisecond)
		synctest.Wait()
		var updates int
		for _, ev := range d.evs {
			if ev.GetLiveTail().GetText() != "" {
				updates++
			}
			for _, it := range ev.GetItemsReport().GetItems() {
				if it.GetRole() == pb.Role_ROLE_ASSISTANT {
					t.Fatalf("an earlier echo finished during the stream: %v", it)
				}
			}
		}
		if updates != 2 {
			t.Fatalf("got %d live updates, want 2", updates)
		}
		before := len(d.evs)
		send("stream 2？")
		var question string
		for _, ev := range d.evs[before:] {
			questions := ev.GetInteractionOpened().GetInteraction().GetQuestion().GetQuestions()
			if len(questions) != 0 {
				question = questions[0].GetQuestion()
			}
		}
		if question != "stream 2？" {
			t.Fatalf("question card has text %q", question)
		}
		after := len(d.evs)
		time.Sleep(3 * time.Second)
		synctest.Wait()
		if len(d.evs) != after {
			t.Fatalf("stream reported more after the question: %v", d.evs[after:])
		}
	})
}
