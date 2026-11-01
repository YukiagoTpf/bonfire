package codex

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// Two turns as Codex 0.166 writes them: one steered with Enter while it
// ran commands, one that waited for the answer to a question it asked.
const steeredRollout = `{"timestamp":"2026-11-01T08:15:30Z","type":"event_msg","payload":{"type":"task_started","turn_id":"t1"}}
{"timestamp":"2026-11-01T08:15:30Z","type":"event_msg","payload":{"type":"item_completed","item":{"type":"UserMessage","id":"u1","content":[{"type":"text","text":"run sleep 6 three times, one by one"}]}}}
{"timestamp":"2026-11-01T08:15:34Z","type":"event_msg","payload":{"type":"item_completed","item":{"type":"CommandExecution","id":"c1","command":["/bin/zsh","-lc","sleep 6"],"status":"completed","exit_code":0}}}
{"timestamp":"2026-11-01T08:15:41Z","type":"event_msg","payload":{"type":"item_completed","item":{"type":"UserMessage","id":"u2","content":[{"type":"text","text":"also tell me the time"}]}}}
{"timestamp":"2026-11-01T08:15:48Z","type":"event_msg","payload":{"type":"item_completed","item":{"type":"CommandExecution","id":"c2","command":["/bin/zsh","-lc","sleep 6"],"status":"completed","exit_code":0}}}
{"timestamp":"2026-11-01T08:15:50Z","type":"event_msg","payload":{"type":"item_completed","item":{"type":"AgentMessage","id":"a1","content":[{"type":"Text","text":"Done; it is 16:15."}]}}}
{"timestamp":"2026-11-01T08:15:50Z","type":"event_msg","payload":{"type":"task_complete","turn_id":"t1"}}
{"timestamp":"2026-11-01T08:20:00Z","type":"event_msg","payload":{"type":"task_started","turn_id":"t2"}}
{"timestamp":"2026-11-01T08:20:00Z","type":"event_msg","payload":{"type":"item_completed","item":{"type":"UserMessage","id":"u3","content":[{"type":"text","text":"set up the key"}]}}}
{"timestamp":"2026-11-01T08:21:00Z","type":"event_msg","payload":{"type":"item_completed","item":{"type":"UserMessage","id":"u4","content":[{"type":"text","text":"<send_user_message_question_reply>\n[{\"answer\":\"Use the new name (recommended)\",\"question\":\"The old name is taken.\\nWhich name should the key get?\",\"questionItemId\":\"q1\"}]"}]}}}
{"timestamp":"2026-11-01T08:21:05Z","type":"event_msg","payload":{"type":"item_completed","item":{"type":"AgentMessage","id":"a2","content":[{"type":"Text","text":"Created."}]}}}
{"timestamp":"2026-11-01T08:21:05Z","type":"event_msg","payload":{"type":"task_complete","turn_id":"t2"}}
`

func TestSteeredTurns(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rollout.jsonl")
	os.WriteFile(path, []byte(steeredRollout), 0o600)
	b, err := OpenTranscript(path, "", "").Read(1 << 20)
	if err != nil {
		t.Fatal(err)
	}
	var users []*pb.Item
	for _, it := range b.Items {
		if it.Kind == pb.ItemKind_ITEM_KIND_TEXT && it.Role == pb.Role_ROLE_USER {
			users = append(users, it)
		}
	}
	if len(users) != 4 {
		t.Fatalf("user messages: %v", users)
	}
	if users[0].Queued || users[2].Queued {
		t.Fatal("a turn's first message is its prompt")
	}
	if !users[1].Queued || users[1].Text != "also tell me the time" {
		t.Fatalf("taken in while it worked: %v", users[1])
	}
	if !users[3].Queued || users[3].Text != "「The old name is taken.」\nUse the new name (recommended)" {
		t.Fatalf("an answer to its question: %q", users[3].Text)
	}
	if strings.Contains(users[3].Text, "questionItemId") {
		t.Fatal("no JSON")
	}
}
