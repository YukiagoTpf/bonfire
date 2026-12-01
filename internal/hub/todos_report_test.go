package hub

import (
	"testing"

	"google.golang.org/protobuf/proto"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func TestItemsReportTodoSnapshot(t *testing.T) {
	th := newTestHub(t)
	d := th.connect(t)
	key := th.skey("claude:a")
	report := func(r *pb.ItemsReport, resync bool, want string) {
		t.Helper()
		r.EnvId, r.SessionId, r.History = "native", "claude:a", "h1"
		d.send(t, &pb.Envelope{Body: &pb.Envelope_ItemsReport{ItemsReport: r}})
		if ack := <-d.acks; ack.GetResync() != resync {
			t.Fatalf("ack = %v, want resync %v", ack, resync)
		}
		if got := todoList(th.fleet.session(key).GetTodos()); got != want {
			t.Errorf("cursor %q: todos = %q, want %q", r.Cursor, got, want)
		}
	}
	start := &pb.Item{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, Text: "Fix it", TurnStart: true}
	call := func(id string) *pb.Item {
		return todoCallItem(id, "TodoWrite", `{"todos":[{"content":"Read the code","status":"completed"}]}`)
	}
	list := []*pb.TodoItem{{Id: "plan-1", Text: "Fix it", Status: pb.TodoStatus_TODO_STATUS_IN_PROGRESS}}
	report(&pb.ItemsReport{Cursor: "1", Items: []*pb.Item{start, call("a")}, Todos: list}, false, ":D:Read the code")
	report(&pb.ItemsReport{PrevCursor: "1", Cursor: "2", Items: []*pb.Item{call("b")}, Todos: list, TodosSet: true}, false, "plan-1:W:Fix it")
	report(&pb.ItemsReport{PrevCursor: "1", Cursor: "1", TodosSet: true}, true, "plan-1:W:Fix it")
	report(&pb.ItemsReport{PrevCursor: "2", Cursor: "2", TodosSet: true}, false, "")
	report(&pb.ItemsReport{PrevCursor: "2", Cursor: "2", Todos: list, TodosSet: true}, false, "plan-1:W:Fix it")
}

func TestRuntimeClaudeSplitTodosDoNotFlicker(t *testing.T) {
	th := newTestHub(t)
	d := th.connectWith(t, func(h *pb.DaemonHello) {
		h.Capabilities = append(h.Capabilities, protocol.CapRuntime)
		h.Envs = append(h.Envs, &pb.EnvInfo{EnvId: "headless", Status: pb.EnvStatus_ENV_STATUS_ONLINE, HostKind: "runtime"})
	})
	key := th.dev.ID + "/headless/claude:a"
	report := func(r *pb.ItemsReport) *pb.SessionSummary {
		t.Helper()
		r.EnvId, r.SessionId, r.History = "headless", "claude:a", "h1"
		d.send(t, &pb.Envelope{Body: &pb.Envelope_ItemsReport{ItemsReport: r}})
		if ack := <-d.acks; ack.GetResync() {
			t.Fatalf("ack = %v", ack)
		}
		return th.fleet.session(key)
	}
	call := todoCallItem("todo", "TodoWrite", `{"todos":[{"content":"Write  the\n test","status":"in_progress"}]}`)
	before := report(&pb.ItemsReport{Cursor: "2", Items: []*pb.Item{
		{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, Text: "Fix it", TurnStart: true}, call,
	}})
	if got := todoList(before.GetTodos()); got != "1:W:Write the test" {
		t.Errorf("tool report todos = %q", got)
	}
	after := report(&pb.ItemsReport{PrevCursor: "2", Cursor: "2", TodosSet: true,
		Todos: []*pb.TodoItem{{Id: "1", Text: "Write  the\n test", Status: pb.TodoStatus_TODO_STATUS_IN_PROGRESS}},
	})
	if !proto.Equal(after, before) {
		t.Errorf("the matching snapshot changed the summary: before %v, after %v", before, after)
	}
}
