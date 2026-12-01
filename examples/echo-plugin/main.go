// Command echo-plugin is a small Bonfire plugin (docs/architecture.md §5.7,
// docs/protocol.md §11.11): an environment whose sessions answer each
// message with the same text, and ask a question when a message ends with
// "?". The "stream [n]" command emits a Markdown reply in slices.
// It keeps nothing: its sessions are gone when it restarts.
//
// It also shows a board (capability "board"): each session is a card in
// 待处理, 进行中, 待审 or 完成, by where its conversation stands, and a
// phone can move it to another column (MoveCard).
//
// It imports Bonfire's own packages for brevity. A plugin outside this
// repository generates its code from proto/bonfire/v1 instead.
//
// To install the example from its manifest, see docs/deploy.md §2.5.
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func main() {
	// Stdout carries the protocol; the log goes to stderr, which the
	// daemon keeps.
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	p := &plugin{env: os.Getenv("BONFIRE_ENV_ID"), sessions: map[string]*session{}}
	if p.env == "" {
		fmt.Fprintln(os.Stderr, "echo-plugin is started by the bonfire daemon")
		os.Exit(2)
	}
	if err := p.serve(context.Background(), log); err != nil {
		log.Error("ended", "err", err)
		os.Exit(1)
	}
}

type plugin struct {
	env  string
	conn *protocol.Conn

	mu       sync.Mutex
	sessions map[string]*session
	asks     map[string]string // open question card -> its session
}

type session struct {
	id, title string
	column    string // its card's column on the board
	status    pb.HostStatus
	items     []*pb.Item // all of them; the cursor is how many the hub has
	sent      int        // reported so far
	reply     *time.Timer
	replyGen  uint64 // invalidates echo timers when a stream takes over or the session ends
	stream    *streamReply
}

const (
	streamInterval    = 250 * time.Millisecond
	streamBlockSlices = 8
)

type streamReply struct {
	count int
	slice int
	block strings.Builder
}

func (p *plugin) serve(ctx context.Context, log *slog.Logger) error {
	p.conn = protocol.NewConn(protocol.NewStream(os.Stdin, os.Stdout, nil), p, log)
	done := make(chan error, 1)
	go func() { done <- p.conn.Run(ctx) }()
	hello := &pb.DaemonHello{ProtocolVersion: protocol.Version, DaemonVersion: "echo-plugin 1", Envs: []*pb.EnvInfo{p.info()},
		Capabilities: []string{protocol.CapBoard}}
	if _, err := p.conn.Call(ctx, &pb.Envelope{Body: &pb.Envelope_DaemonHello{DaemonHello: hello}}); err != nil {
		return err
	}
	// The welcome's cursors name sessions of an earlier run; this plugin
	// kept none, so the hub marks them ended once it reports.
	p.notify(ctx, &pb.Envelope{Body: &pb.Envelope_EnvUpdate{EnvUpdate: &pb.EnvUpdate{Env: p.info()}}})
	p.mu.Lock()
	p.reportLocked(ctx)
	p.mu.Unlock()
	return <-done // the daemon went away
}

func (p *plugin) info() *pb.EnvInfo {
	return &pb.EnvInfo{
		EnvId: p.env, Name: "Echo", Status: pb.EnvStatus_ENV_STATUS_ONLINE,
		HostKind: "echo", HostVersion: "1",
		Agents:    []*pb.AgentInfo{{Kind: "echo", Version: "1"}},
		Launchers: []*pb.Launcher{{Name: "echo", Agent: "echo", Description: "Says what you say"}},
		Caps:      []string{protocol.EnvCapStart, protocol.EnvCapSend, protocol.EnvCapInterrupt, protocol.EnvCapEnd, protocol.EnvCapBoard},
		Board:     board(),
	}
}

// The board's columns. A card goes to 进行中 when the session works and
// to 待审 when it answered; a phone moves it to the others. 进行中 follows
// the session, so nothing is dropped there; 完成 asks first.
const (
	colTodo   = "todo"
	colDoing  = "doing"
	colReview = "review"
	colDone   = "done"
)

func board() *pb.Board {
	return &pb.Board{Columns: []*pb.BoardColumn{
		{Id: colTodo, Name: "待处理", Droppable: true},
		{Id: colDoing, Name: "进行中"},
		{Id: colReview, Name: "待审", Droppable: true},
		{Id: colDone, Name: "完成", Terminal: true, Droppable: true, Confirm: true},
	}}
}

// moveLocked puts a session's card in a column a phone chose.
func (p *plugin) moveLocked(ctx context.Context, m *pb.MoveCard) error {
	s := p.sessions[m.GetSession().GetSessionId()]
	if s == nil {
		return protocol.Errorf(protocol.CodeNotFound, "no such session")
	}
	var col *pb.BoardColumn
	for _, c := range board().Columns {
		if c.Id == m.GetColumn() {
			col = c
		}
	}
	if col == nil || !col.Droppable {
		return protocol.Errorf(protocol.CodeInvalid, "cards cannot be moved to %q", m.GetColumn())
	}
	if s.column != col.Id {
		s.column = col.Id
		p.reportLocked(ctx)
	}
	return nil
}

func (p *plugin) notify(ctx context.Context, ev *pb.Envelope) {
	if err := p.conn.Notify(ctx, ev); err != nil {
		slog.Warn("not sent", "err", err)
	}
}

// reportLocked sends the session list and every session's new items.
func (p *plugin) reportLocked(ctx context.Context) {
	rep := &pb.SessionsReport{EnvId: p.env}
	for _, s := range p.sessions {
		rep.Sessions = append(rep.Sessions, &pb.DaemonSession{
			SessionId: s.id, Agent: "echo", Title: s.title, Launcher: "echo",
			WorkspaceName: "Echo", HostStatus: s.status, LaunchedByBonfire: true, History: s.id,
			BoardColumn: s.column,
		})
	}
	p.notify(ctx, &pb.Envelope{Body: &pb.Envelope_SessionsReport{SessionsReport: rep}})
	for _, s := range p.sessions {
		p.reportItemsLocked(ctx, s)
	}
}

func (p *plugin) reportItemsLocked(ctx context.Context, s *session) {
	if s.sent == len(s.items) {
		return
	}
	p.notify(ctx, &pb.Envelope{Body: &pb.Envelope_ItemsReport{ItemsReport: &pb.ItemsReport{
		EnvId: p.env, SessionId: s.id, History: s.id,
		PrevCursor: cursor(s.sent), Cursor: cursor(len(s.items)), Items: s.items[s.sent:],
	}}})
	s.sent = len(s.items)
}

// cursor is how many items the hub has, as the protocol's opaque string.
func cursor(n int) string {
	if n == 0 {
		return ""
	}
	return strconv.Itoa(n)
}

func item(role pb.Role, text string) *pb.Item {
	return &pb.Item{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: role, Text: text, TsMs: time.Now().UnixMilli()}
}

// HandleRequest answers what the daemon passes on from phones.
func (p *plugin) HandleRequest(ctx context.Context, req *pb.Envelope) (*pb.Envelope, error) {
	switch b := req.Body.(type) {
	case *pb.Envelope_StartSession:
		return p.start(ctx, b.StartSession)
	case *pb.Envelope_SendMessage:
		p.mu.Lock()
		defer p.mu.Unlock()
		s := p.sessions[b.SendMessage.GetSession().GetSessionId()]
		if s == nil {
			return nil, protocol.Errorf(protocol.CodeNotFound, "no such session")
		}
		p.sayLocked(ctx, s, b.SendMessage.GetText())
		return &pb.Envelope{Body: &pb.Envelope_SendResult{SendResult: &pb.SendResult{Delivery: pb.Delivery_DELIVERY_YES}}}, nil
	case *pb.Envelope_Interrupt:
		p.mu.Lock()
		defer p.mu.Unlock()
		if s := p.sessions[b.Interrupt.GetSession().GetSessionId()]; s != nil && s.reply != nil {
			s.cancelReplyLocked()
			p.reportInterruptedLocked(ctx, s)
			s.status = pb.HostStatus_HOST_STATUS_IDLE
			p.reportLocked(ctx)
		}
		return nil, nil
	case *pb.Envelope_EndSession:
		p.mu.Lock()
		defer p.mu.Unlock()
		s := p.sessions[b.EndSession.GetSession().GetSessionId()]
		if s == nil {
			return nil, protocol.Errorf(protocol.CodeNotFound, "no such session")
		}
		s.cancelReplyLocked()
		if s.status == pb.HostStatus_HOST_STATUS_WORKING || s.status == pb.HostStatus_HOST_STATUS_BLOCKED {
			p.reportInterruptedLocked(ctx, s)
		}
		p.closeSessionQuestionsLocked(ctx, s, pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_SESSION_GONE)
		delete(p.sessions, s.id)
		p.reportLocked(ctx)
		return nil, nil
	case *pb.Envelope_ResolveInteraction:
		return nil, p.resolve(ctx, b.ResolveInteraction)
	case *pb.Envelope_MoveCard:
		p.mu.Lock()
		defer p.mu.Unlock()
		return nil, p.moveLocked(ctx, b.MoveCard)
	case *pb.Envelope_ListLaunchers:
		return &pb.Envelope{Body: &pb.Envelope_LauncherList{LauncherList: &pb.LauncherList{Launchers: p.info().Launchers}}}, nil
	}
	return nil, protocol.Errorf(protocol.CodeUnsupported, "echo-plugin does not do that")
}

// HandleEvent: the hub acknowledges items. A resync asks to report again
// from the hub's cursor.
func (p *plugin) HandleEvent(ctx context.Context, ev *pb.Envelope) {
	ack := ev.GetItemsAck()
	if ack == nil || !ack.GetResync() {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if s := p.sessions[ack.GetSessionId()]; s != nil {
		n, _ := strconv.Atoi(ack.GetCursor())
		if n > len(s.items) {
			n = 0
		}
		s.sent = n
		p.reportLocked(ctx)
	}
}

func (p *plugin) start(ctx context.Context, m *pb.StartSession) (*pb.Envelope, error) {
	b := make([]byte, 4)
	rand.Read(b)
	s := &session{id: "echo:" + hex.EncodeToString(b), title: "Echo", column: colTodo, status: pb.HostStatus_HOST_STATUS_IDLE}
	if t := strings.TrimSpace(m.GetPrompt()); t != "" {
		s.title = cut(t, 40)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.sessions[s.id] = s
	if m.GetPrompt() != "" {
		p.sayLocked(ctx, s, m.GetPrompt())
	} else {
		p.reportLocked(ctx)
	}
	return &pb.Envelope{Body: &pb.Envelope_SessionSummary{SessionSummary: &pb.SessionSummary{
		Ref: &pb.SessionRef{EnvId: p.env, SessionId: s.id}, Agent: "echo", Title: s.title, Launcher: "echo",
	}}}, nil
}

// sayLocked takes the user's message and starts streaming, opens a question,
// or echoes the message a second later.
func (p *plugin) sayLocked(ctx context.Context, s *session, text string) {
	count := streamCount(text)
	if s.stream != nil || count > 0 {
		s.cancelReplyLocked()
		if s.status == pb.HostStatus_HOST_STATUS_WORKING || s.status == pb.HostStatus_HOST_STATUS_BLOCKED {
			p.reportInterruptedLocked(ctx, s)
		}
	}
	if count > 0 {
		p.closeSessionQuestionsLocked(ctx, s, pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_EXPIRED)
	}
	s.items = append(s.items, &pb.Item{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, Text: text, TurnStart: true, TsMs: time.Now().UnixMilli()})
	s.status, s.column = pb.HostStatus_HOST_STATUS_WORKING, colDoing
	p.reportLocked(ctx)
	if count > 0 {
		s.stream = &streamReply{count: count}
		p.scheduleStreamLocked(ctx, s)
		return
	}
	if strings.HasSuffix(strings.TrimSpace(text), "?") || strings.HasSuffix(strings.TrimSpace(text), "？") {
		p.askLocked(ctx, s, text)
		return
	}
	gen := s.replyGen
	var reply *time.Timer
	reply = time.AfterFunc(time.Second, func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		if s.replyGen != gen {
			return
		}
		if s.reply == reply {
			s.reply = nil
		}
		p.answerLocked(context.Background(), s, text)
	})
	s.reply = reply
}

// streamCount returns zero for text that should follow the ordinary echo path.
func streamCount(text string) int {
	text = strings.TrimSpace(text)
	if text == "stream" {
		return 200
	}
	i := strings.IndexFunc(text, unicode.IsSpace)
	if i < 0 || text[:i] != "stream" {
		return 0
	}
	n, err := strconv.Atoi(strings.TrimSpace(text[i:]))
	if err != nil || n < 1 || n > 2000 {
		return 0
	}
	return n
}

func (p *plugin) scheduleStreamLocked(ctx context.Context, s *session) {
	stream := s.stream
	s.reply = time.AfterFunc(streamInterval, func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		if s.stream != stream {
			return // the timer may have fired just before cancellation
		}
		if ctx.Err() != nil {
			s.stream, s.reply = nil, nil
			return
		}
		p.streamNextLocked(ctx, s)
	})
}

func (p *plugin) streamNextLocked(ctx context.Context, s *session) {
	stream := s.stream
	// Publish complete blocks before growing the next one. This keeps both
	// the live snapshot and the folded transcript step below the hub's limits.
	if stream.slice > 0 && stream.slice%streamBlockSlices == 0 {
		s.saveStreamBlockLocked(false)
		p.reportItemsLocked(ctx, s)
	}
	stream.slice++
	stream.writeSlice()
	p.notify(ctx, &pb.Envelope{Body: &pb.Envelope_LiveTail{LiveTail: &pb.LiveTail{
		Session: &pb.SessionRef{EnvId: p.env, SessionId: s.id}, Text: stream.block.String(), TsMs: time.Now().UnixMilli(),
	}}})
	if stream.slice == stream.count {
		s.saveStreamBlockLocked(true)
		s.stream, s.reply = nil, nil
		p.reportItemsLocked(ctx, s)
		s.status, s.column = pb.HostStatus_HOST_STATUS_DONE, colReview
		p.reportLocked(ctx)
		return
	}
	p.scheduleStreamLocked(ctx, s)
}

func (r *streamReply) writeSlice() {
	if r.block.Len() != 0 {
		r.block.WriteString("\n\n")
	}
	switch r.slice % streamBlockSlices {
	case 2:
		fmt.Fprintf(&r.block, "第 %d 段的观察项\n\n- 段落是否随文字增长\n- 列表缩进是否稳定\n- 滚动时是否能继续阅读", r.slice)
	case 3:
		fmt.Fprintf(&r.block, "```go\nconst slice = %d\nfmt.Println(slice)\n```", r.slice)
	default:
		fmt.Fprintf(&r.block, "第 %d 段。这段文字会逐步出现在会话里，供展开折叠屏时观察换行和滚动。每一段都有编号，方便回到刚才读到的位置。", r.slice)
	}
}

func (s *session) saveStreamBlockLocked(end bool) {
	if s.stream.block.Len() == 0 {
		return
	}
	it := item(pb.Role_ROLE_ASSISTANT, s.stream.block.String())
	it.TurnEnd = end
	s.items = append(s.items, it)
	s.stream.block.Reset()
}

func (s *session) cancelReplyLocked() {
	s.replyGen++
	if s.reply != nil {
		s.reply.Stop()
		s.reply = nil
	}
	if s.stream != nil {
		s.saveStreamBlockLocked(false)
		s.stream = nil
	}
}

func (p *plugin) reportInterruptedLocked(ctx context.Context, s *session) {
	s.items = append(s.items, &pb.Item{Kind: pb.ItemKind_ITEM_KIND_NOTICE, NoticeKind: "interrupted", TurnEnd: true, TsMs: time.Now().UnixMilli()})
	p.reportItemsLocked(ctx, s)
}

func (p *plugin) answerLocked(ctx context.Context, s *session, text string) {
	it := item(pb.Role_ROLE_ASSISTANT, text)
	it.TurnEnd = true
	s.items = append(s.items, it)
	s.status, s.column = pb.HostStatus_HOST_STATUS_DONE, colReview
	p.reportLocked(ctx)
}

// askLocked opens a question card. It is answered from a phone only, so
// it says "transcript": the hub keeps it even when no phone is around.
func (p *plugin) askLocked(ctx context.Context, s *session, text string) {
	id := "echo-ask-" + strings.TrimPrefix(s.id, "echo:") + "-" + strconv.Itoa(len(s.items))
	if p.asks == nil {
		p.asks = map[string]string{}
	}
	p.asks[id] = s.id
	s.status = pb.HostStatus_HOST_STATUS_BLOCKED
	p.reportLocked(ctx)
	p.notify(ctx, &pb.Envelope{Body: &pb.Envelope_InteractionOpened{InteractionOpened: &pb.InteractionOpened{EnvId: p.env, Interaction: &pb.Interaction{
		Id: id, Session: &pb.SessionRef{EnvId: p.env, SessionId: s.id}, Via: pb.InteractionVia_INTERACTION_VIA_TRANSCRIPT,
		CreatedAtMs: time.Now().UnixMilli(), Title: "Echo asks",
		Content: &pb.Interaction_Question{Question: &pb.Questions{Questions: []*pb.Question{{
			Header: "Echo", Question: text,
			Options: []*pb.QuestionOption{{Label: "Yes"}, {Label: "No"}},
		}}}},
	}}}})
}

func (p *plugin) resolve(ctx context.Context, r *pb.ResolveInteraction) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	sid, ok := p.asks[r.GetInteractionId()]
	s := p.sessions[sid]
	if !ok || s == nil {
		return protocol.Errorf(protocol.CodeExpired, "no such question")
	}
	var said []string
	for _, a := range r.GetResolution().GetAnswers().GetAnswers() {
		said = append(said, a.GetSelected()...)
		if a.GetText() != "" {
			said = append(said, a.GetText())
		}
	}
	p.closeQuestionLocked(ctx, r.GetInteractionId(), pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_RESOLVED)
	p.answerLocked(ctx, s, "You said: "+strings.Join(said, ", "))
	return nil
}

func (p *plugin) closeSessionQuestionsLocked(ctx context.Context, s *session, reason pb.InteractionCloseReason) {
	for id, sid := range p.asks {
		if sid == s.id {
			p.closeQuestionLocked(ctx, id, reason)
		}
	}
}

func (p *plugin) closeQuestionLocked(ctx context.Context, id string, reason pb.InteractionCloseReason) {
	delete(p.asks, id)
	p.notify(ctx, &pb.Envelope{Body: &pb.Envelope_InteractionClosed{InteractionClosed: &pb.InteractionClosed{
		EnvId: p.env, InteractionId: id, Reason: reason,
	}}})
}

func cut(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
