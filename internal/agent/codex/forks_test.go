package codex

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

const thread = "01a19cfe-f9b2-7c32-9ca7-4bd536d1cf38"

func turnLines(prompt, answer string) string {
	return `{"timestamp":"2026-11-02T16:00:00.000Z","type":"event_msg","payload":{"type":"task_started","turn_id":"t"}}` + "\n" +
		`{"timestamp":"2026-11-02T16:00:01.000Z","type":"event_msg","payload":{"type":"item_completed","item":{"type":"UserMessage","id":"u","content":[{"type":"text","text":"` + prompt + `"}]}}}` + "\n" +
		`{"timestamp":"2026-11-02T16:00:02.000Z","type":"event_msg","payload":{"type":"item_completed","item":{"type":"AgentMessage","id":"a","content":[{"type":"Text","text":"` + answer + `"}]}}}` + "\n" +
		`{"timestamp":"2026-11-02T16:00:03.000Z","type":"event_msg","payload":{"type":"task_complete","turn_id":"t"}}` + "\n"
}

func metaLine(base string, end int) string {
	b := ""
	if base != "" {
		b = `,"history_mode":"paginated","history_base":{"thread_id":"` + base + `","end_ordinal_exclusive":3,"end_byte_offset":` + strconv.Itoa(end) + `}`
	}
	return `{"timestamp":"2026-11-02T16:00:00.000Z","type":"session_meta","payload":{"id":"` + thread + `","cwd":"/home/me/project"` + b + `}}` + "\n"
}

func prompts(t *testing.T, tr *Transcript) []string {
	t.Helper()
	b, err := tr.Read(1 << 30)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, it := range b.Items {
		if it.Kind == pb.ItemKind_ITEM_KIND_TEXT && it.Role == pb.Role_ROLE_USER {
			out = append(out, it.Text)
		}
	}
	return out
}

// Going back makes Codex write on in a new file whose session_meta names
// the file and byte it went back to (recorded 2026-11-03, shortened).
func TestForkChain(t *testing.T) {
	home := t.TempDir()
	day := filepath.Join(home, "sessions", "2026", "11", "03")
	os.MkdirAll(day, 0o755)
	root := filepath.Join(day, "rollout-2026-11-03T00-01-58-"+thread+".jsonl")
	head := metaLine("", 0)
	rootData := head + turnLines("one", "1") + turnLines("two", "2") + turnLines("three", "3")
	os.WriteFile(root, []byte(rootData), 0o644)
	plain := OpenTranscript(root, "", "")
	if got := prompts(t, plain); !slices.Equal(got, []string{"one", "two", "three"}) {
		t.Fatalf("root %q", got)
	}

	// Back to before "two": the first fork goes on from the root.
	cut := len(head) + len(turnLines("one", "1"))
	fork1 := filepath.Join(day, "rollout-2026-11-03T00-14-42-"+thread+"_01a19d0a-a51e-7832-9650-0f146528d1f0.jsonl")
	os.WriteFile(fork1, []byte(metaLine(thread, cut)+turnLines("four", "4")+turnLines("five", "5")), 0o644)
	os.Chtimes(fork1, time.Now(), time.Now().Add(time.Second))
	if p, _ := FindTranscript(home, thread); p != fork1 {
		t.Fatalf("found %s", p)
	}
	tr := OpenTranscript(fork1, plain.History(), plain.Cursor())
	b, err := tr.Read(1 << 30)
	if err != nil || !b.Reset {
		t.Fatalf("a new history: %v reset=%v", err, b.Reset)
	}
	tr = OpenTranscript(fork1, "", "")
	if got := prompts(t, tr); !slices.Equal(got, []string{"one", "four", "five"}) {
		t.Fatalf("fork %q", got)
	}
	if tr.History() == plain.History() {
		t.Fatal("same history")
	}

	// Back to before "five", in the first fork: the second goes on from it.
	data1, _ := os.ReadFile(fork1)
	cut1 := strings.Index(string(data1), turnLines("five", "5"))
	fork2 := filepath.Join(day, "rollout-2026-11-03T00-18-18-"+thread+"_01a19d0d-ee19-7e61-b2f0-0a7d2505e7ec.jsonl")
	os.WriteFile(fork2, []byte(metaLine("01a19d0a-a51e-7832-9650-0f146528d1f0", cut1)+turnLines("six", "6")), 0o644)
	tr2 := OpenTranscript(fork2, "", "")
	b, err = tr2.Read(1 << 30)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	var six *pb.Item
	for _, it := range b.Items {
		if it.Kind == pb.ItemKind_ITEM_KIND_TEXT && it.Role == pb.Role_ROLE_USER {
			got = append(got, it.Text)
		}
		if it.Text == "6" {
			six = it
		}
	}
	if !slices.Equal(got, []string{"one", "four", "six"}) || six == nil {
		t.Fatalf("second fork %q", got)
	}
	// Items read again by their place in the chain.
	if full, err := ReadItemAt(fork2, six.Source); err != nil || full.Text != "6" {
		t.Fatalf("read again: %v %v", full, err)
	}
	if title := firstPrompt(fork2); title != "one" {
		t.Fatalf("title %q", title)
	}
}
