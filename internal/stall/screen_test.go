package stall

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRecordedScreenFingerprints(t *testing.T) {
	for _, tc := range []struct {
		agent, file string
		changes     [][2]string
	}{
		{"claude", "working.text.txt", [][2]string{
			{"✶ Propagating… (3s · thinking with xhigh effort)", "✽ Thinking… (1m 2s · ↓ 2048 tokens)"},
		}},
		{"claude", "askcard_hook_wait.ansi.txt", [][2]string{
			{"✻ Running PreToolUse hook…", "✶ Thinking… (1m 2s)"},
		}},
		{"claude", "tasks_details.ansi.txt", [][2]string{
			{"13s", "1m 13s"},
		}},
		{"codex", "working.text.txt", [][2]string{
			{"• Working (3s • esc to interrupt)", "• Waiting for background terminal (1m 2s • esc to interrupt) · 1 background terminal running"},
		}},
		{"pi", "busy_queued.ansi.txt", [][2]string{
			{"⠏", "⠼"}, {"Elapsed 11.0s", "Elapsed 1m 12s"},
			{"↑1.1k ↓155 R640", "↑164 ↓2.2k R3.6k"},
		}},
		{"agy", "interrupt_empty.ansi.txt", [][2]string{
			{"11:40", "12:55"}, {"1% 10k/1M", "0% 999/1M"},
		}},
	} {
		t.Run(tc.agent+"/"+tc.file, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join("..", "agent", tc.agent, "testdata", "screens", tc.file))
			if err != nil {
				t.Fatal(err)
			}
			original := string(data)
			frame := original
			for _, change := range tc.changes {
				if !strings.Contains(frame, change[0]) {
					t.Fatalf("fixture lacks %q", change[0])
				}
				frame = strings.Replace(frame, change[0], change[1], 1)
			}
			if Fingerprint(frame) != Fingerprint(original) {
				t.Fatal("timer, spinner or token count counted as progress")
			}
			if Fingerprint(frame+"\nNew output") == Fingerprint(frame) {
				t.Fatal("new output was missed")
			}
		})
	}
}

func TestScreenKeepsOutputAndBoundsWork(t *testing.T) {
	if Fingerprint("answer １２\t  \r\n⠏\n") != Fingerprint("answer 3\n") {
		t.Fatal("digits, spinner glyphs or trailing blanks counted as progress")
	}
	if Fingerprint("• Messages to be submitted (press esc to interrupt and send immediately)") == Fingerprint("") {
		t.Fatal("ordinary message containing a keyboard hint was discarded")
	}
	tail := strings.Repeat("x", 1<<20)
	if Fingerprint("old"+tail) != Fingerprint("older"+tail) || Fingerprint(tail+"a") == Fingerprint(tail+"b") {
		t.Fatal("oversized screens must use a bounded suffix containing the latest output")
	}
	if Fingerprint(tail+"\nanswer\n✻ Working… (9s)") != Fingerprint(tail+"\nanswer\n✶ Working… (1m 9s)") {
		t.Fatal("a longer timer shifted the cutoff inside an unchanged row")
	}
}
