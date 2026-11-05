package daemon

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// fakeAsker answers every question with answer (or err) and records them.
type fakeAsker struct {
	mu     sync.Mutex
	answer string
	err    error
	asked  []string
}

func (f *fakeAsker) AskDigest(_ context.Context, q string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, q)
	return f.answer, f.err
}

func (f *fakeAsker) questions() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.asked...)
}

const goodDigest = `{"digest":"修登录 → 改了 2 个文件","goal":"修登录","now":"等用户试","outcome":"","ask":"要不要发版？","kind":"debug"}`

func newDigestRig(t *testing.T, file string) (*Digests, *fakeAsker, *fakeClock) {
	t.Helper()
	a := &fakeAsker{answer: goodDigest}
	c := &fakeClock{t: time.UnixMilli(1_800_000_000_000)}
	d := NewDigests(a, file, nil)
	d.now = c.now
	return d, a, c
}

// runDigests digests what waits, each digest reported as it is kept.
func runDigests(d *Digests) {
	for {
		t, prev, ok := d.next()
		if !ok {
			return
		}
		d.digest(context.Background(), t, prev)
		if _, _, seq := d.For(t.session); seq > 0 {
			d.Reported(t.session, seq)
		}
	}
}

// oneTurn is a turn's items: the prompt, an edit, the answer, the end.
func oneTurn(prompt, answer string, files ...string) []*pb.Item {
	items := []*pb.Item{{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, Text: prompt, TurnStart: true}}
	for _, f := range files {
		items = append(items, &pb.Item{Kind: pb.ItemKind_ITEM_KIND_TOOL_USE, Role: pb.Role_ROLE_ASSISTANT, ToolKind: pb.ToolKind_TOOL_KIND_EDIT, FilePath: f},
			&pb.Item{Kind: pb.ItemKind_ITEM_KIND_TOOL_RESULT, Role: pb.Role_ROLE_USER})
	}
	return append(items, &pb.Item{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_ASSISTANT, Text: answer, TurnEnd: true})
}

func TestDigestsATurn(t *testing.T) {
	file := filepath.Join(t.TempDir(), "digest.json")
	d, a, _ := newDigestRig(t, file)
	if b, _, _ := d.For("s1"); b != nil {
		t.Fatal("a digest before any turn")
	}
	// The first turn is read in two reports; it ends in the second.
	items := oneTurn("登录挂了，查一下", "修好了，改了 auth.go 和 login.go", "/home/me/project/auth.go", "/home/me/project/login.go")
	d.Observe("s1", 1, items[:2], false)
	runDigests(d)
	if len(a.questions()) != 0 {
		t.Fatal("asked before the turn ended")
	}
	d.Observe("s1", 3, items[2:], false)
	runDigests(d)
	qs := a.questions()
	if len(qs) != 1 {
		t.Fatalf("asked %d times", len(qs))
	}
	for _, want := range []string{"用户说：\n登录挂了，查一下", "最后的回答：\n修好了", "改动的文件：/home/me/project/auth.go、/home/me/project/login.go"} {
		if !strings.Contains(qs[0], want) {
			t.Fatalf("question lacks %q:\n%s", want, qs[0])
		}
	}
	if strings.Contains(qs[0], "上一版简报（") {
		t.Fatal("a brief before the first")
	}
	b, line, seq := d.For("s1")
	if seq != 1 || line != "修登录 → 改了 2 个文件" || b.Goal != "修登录" || b.Ask != "要不要发版？" ||
		b.Kind != pb.BriefKind_BRIEF_KIND_DEBUG || b.Source != pb.BriefSource_BRIEF_SOURCE_DIGEST || b.UpdatedAtMs == 0 {
		t.Fatalf("got %v %q %d", b, line, seq)
	}

	// The next turn goes with the brief before it, and names its own seq.
	d.Observe("s1", 7, oneTurn("发版", "发了"), false)
	runDigests(d)
	qs = a.questions()
	if len(qs) != 2 || !strings.Contains(qs[1], "上一版简报（") || !strings.Contains(qs[1], "目标：修登录") {
		t.Fatalf("second question:\n%s", qs[len(qs)-1])
	}
	if _, _, seq := d.For("s1"); seq != 7 {
		t.Fatalf("seq %d", seq)
	}

	// A restart: the digest is still there, and a re-read transcript
	// (a reset) does not ask again for the same turn.
	d2, a2, _ := newDigestRig(t, file)
	if _, line, seq := d2.For("s1"); seq != 7 || line == "" {
		t.Fatalf("after a restart: %q %d", line, seq)
	}
	all := append(oneTurn("登录挂了，查一下", "修好了", "/home/me/project/auth.go", "/home/me/project/login.go"), oneTurn("发版", "发了")...)
	d2.Observe("s1", 1, all, true)
	runDigests(d2)
	if n := len(a2.questions()); n != 0 {
		t.Fatalf("asked %d times after a re-read", n)
	}
}

func TestDigestsOnlyTheLatestTurn(t *testing.T) {
	d, a, _ := newDigestRig(t, "")
	// Three turns in one read (a session read from its start): one call.
	var items []*pb.Item
	for _, p := range []string{"一", "二", "三"} {
		items = append(items, oneTurn(p, "好")...)
	}
	d.Observe("s1", 1, items, false)
	runDigests(d)
	if qs := a.questions(); len(qs) != 1 || !strings.Contains(qs[0], "用户说：\n三") {
		t.Fatalf("asked %q", qs)
	}
	if _, _, seq := d.For("s1"); seq != 5 {
		t.Fatalf("seq %d", seq)
	}
	// A turn superseded by the next prompt (queued) has ended too.
	d.Observe("s2", 1, []*pb.Item{
		{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, Text: "A", TurnStart: true},
		{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, Text: "B", TurnStart: true},
	}, false)
	runDigests(d)
	if qs := a.questions(); len(qs) != 2 || !strings.Contains(qs[1], "用户说：\nA") {
		t.Fatalf("asked %q", qs)
	}
	// Seqs not known (an older hub): digested all the same, with seq 0;
	// and a turn whose start was not read is not.
	d.Observe("s3", 0, oneTurn("旧 hub", "好"), false)
	d.Observe("s4", 0, oneTurn("x", "y")[1:], false)
	runDigests(d)
	if _, line, seq := d.For("s3"); line == "" || seq != 0 {
		t.Fatalf("s3 %q %d", line, seq)
	}
	if b, _, _ := d.For("s4"); b != nil {
		t.Fatal("digested a turn whose start was not read")
	}
}

func TestDigestsEveryTurnInOrder(t *testing.T) {
	d, a, _ := newDigestRig(t, "")
	d.Observe("s1", 1, oneTurn("一", "好"), false)
	runDigests(d)
	// Three turns end in one report as it works: each is digested, oldest
	// first, and the brief kept is the latest's.
	var items []*pb.Item
	for _, p := range []string{"二", "三", "四"} {
		items = append(items, oneTurn(p, "好")...)
	}
	d.Observe("s1", 3, items, false)
	runDigests(d)
	qs := a.questions()
	if len(qs) != 4 {
		t.Fatalf("asked %d times", len(qs))
	}
	for i, p := range []string{"一", "二", "三", "四"} {
		if !strings.Contains(qs[i], "用户说：\n"+p+"\n") {
			t.Fatalf("question %d:\n%s", i, qs[i])
		}
	}
	if _, _, seq := d.For("s1"); seq != 7 {
		t.Fatalf("seq %d", seq)
	}
	// More than digestQueue waiting: the oldest are dropped.
	items = nil
	for i := range digestQueue + 2 {
		items = append(items, oneTurn(string(rune('A'+i)), "好")...)
	}
	d.Observe("s1", 9, items, false)
	runDigests(d)
	qs = a.questions()[4:]
	if len(qs) != digestQueue || !strings.Contains(qs[0], "用户说：\nC\n") {
		t.Fatalf("asked %d times, first:\n%s", len(qs), qs[0])
	}
	if _, _, seq := d.For("s1"); seq != 9+2*uint64(digestQueue+1) {
		t.Fatalf("seq %d", seq)
	}
}

func TestDigestsWaitForTheReport(t *testing.T) {
	d, a, c := newDigestRig(t, "")
	d.Observe("s1", 1, oneTurn("一", "好"), false)
	d.Observe("s1", 3, oneTurn("二", "好"), false)
	d.Observe("s2", 1, oneTurn("别的", "好"), false)
	step := func() (string, bool) {
		turn, prev, ok := d.next()
		if !ok {
			return "", false
		}
		d.digest(context.Background(), turn, prev)
		return turn.session, true
	}
	if s, _ := step(); s != "s1" {
		t.Fatalf("first %s", s)
	}
	// s1's second turn waits until its first digest was reported; s2's
	// does not.
	if s, _ := step(); s != "s2" {
		t.Fatalf("second %s", s)
	}
	if _, ok := step(); ok {
		t.Fatal("digested s1's next turn before its digest was reported")
	}
	d.Reported("s1", 3) // a report with some other digest
	if _, ok := step(); ok {
		t.Fatal("taken for reported by another seq")
	}
	d.Reported("s1", 1)
	if s, _ := step(); s != "s1" {
		t.Fatalf("third %s", s)
	}
	if _, _, seq := d.For("s1"); seq != 3 || len(a.questions()) != 3 {
		t.Fatalf("seq %d", seq)
	}
	// Never reported (no hub, say): it waits digestReportWait at most.
	d.Observe("s1", 5, oneTurn("三", "好"), false)
	if _, ok := step(); ok {
		t.Fatal("did not wait")
	}
	c.add(digestReportWait)
	if s, _ := step(); s != "s1" {
		t.Fatalf("after the wait %s", s)
	}
}

// aTurn is a turn not started by the user: its opening notice, the answer.
func aTurn(kind, text, answer string) []*pb.Item {
	return []*pb.Item{
		{Kind: pb.ItemKind_ITEM_KIND_NOTICE, Role: pb.Role_ROLE_SYSTEM, NoticeKind: kind, Text: text, TurnStart: true},
		{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_ASSISTANT, Text: answer, TurnEnd: true},
	}
}

func TestDigestsTurnsNotByUser(t *testing.T) {
	d, a, _ := newDigestRig(t, "")
	d.Observe("s1", 1, oneTurn("修登录", "好"), false)
	runDigests(d)
	if qs := a.questions(); !strings.Contains(qs[0], digestByUser) || strings.Contains(qs[0], digestNotByUser) ||
		!strings.Contains(qs[0], "目标沿用上一版，除非用户明显换了一件事") || !strings.Contains(qs[0], "不写「已完成」「待命中」这种空话") {
		t.Fatalf("question:\n%s", qs[0])
	}
	// The model writes the old way and moves the goal: the line keeps only
	// the outcome, the goal stays.
	a.answer = `{"digest":"你：等 CI → CI 通过，38 个测试全过","goal":"跑 CI","now":"等用户发版","kind":"ops"}`
	cases := []struct {
		items []*pb.Item
		says  string
	}{
		{aTurn("wakeup", "check the build", "CI 通过"), "这一轮是定时唤醒开的，不是用户。通知：check the build"},
		{aTurn("task_notification", "Background command finished", "跑完了"), "这一轮是后台任务做完开的，不是用户。通知：Background command finished"},
		{[]*pb.Item{
			{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, Text: "", TurnStart: true},
			{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_ASSISTANT, Text: "接着跑", TurnEnd: true},
		}, "这一轮不是用户开的，agent 自己接着做。"},
	}
	seq := uint64(3)
	for i, c := range cases {
		d.Observe("s1", seq, c.items, false)
		runDigests(d)
		qs := a.questions()
		q := qs[len(qs)-1]
		if len(qs) != i+2 || !strings.Contains(q, c.says) || !strings.Contains(q, digestNotByUser) ||
			strings.Contains(q, digestByUser) || strings.Contains(q, "用户说") {
			t.Fatalf("case %d question:\n%s", i, q)
		}
		b, line, got := d.For("s1")
		if got != seq || line != "CI 通过，38 个测试全过" || b.Goal != "修登录" || b.Now != "等用户发版" {
			t.Fatalf("case %d: %v %q %d", i, b, line, got)
		}
		seq += uint64(len(c.items))
	}
	// Said while a wakeup's turn worked: not the turn's start.
	items := aTurn("wakeup", "", "好")
	items = slices.Insert(items, 1, &pb.Item{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, Text: "顺便看下日志"})
	d.Observe("s1", seq, items, false)
	runDigests(d)
	if qs := a.questions(); !strings.Contains(qs[len(qs)-1], "用户中途说：\n顺便看下日志") {
		t.Fatalf("question:\n%s", qs[len(qs)-1])
	}
	// The user's turn: "你：" goes, the rest stays; the goal may change.
	seq += uint64(len(items))
	d.Observe("s1", seq, oneTurn("跑一下 CI", "过了"), false)
	runDigests(d)
	if b, line, _ := d.For("s1"); line != "等 CI → CI 通过，38 个测试全过" || b.Goal != "跑 CI" {
		t.Fatalf("%v %q", b, line)
	}
}

func TestDigestsCommandsAndClear(t *testing.T) {
	d, a, _ := newDigestRig(t, "")
	d.Observe("s1", 1, oneTurn("修登录", "好"), false)
	runDigests(d)
	command := func(text string) *pb.Item {
		return &pb.Item{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, Text: text, TurnStart: true}
	}
	output := &pb.Item{Kind: pb.ItemKind_ITEM_KIND_NOTICE, Role: pb.Role_ROLE_SYSTEM, NoticeKind: "local_command", Text: "Set model to haiku"}
	// A command alone is no turn; a command with an answer is.
	d.Observe("s1", 3, []*pb.Item{command("/model haiku"), output}, false)
	d.Observe("s1", 5, oneTurn("/loop 5m 看 CI", "CI 还在跑"), false)
	runDigests(d)
	qs := a.questions()
	if len(qs) != 2 || !strings.Contains(qs[1], "用户说：\n/loop 5m 看 CI") || !strings.Contains(qs[1], "上一版简报（") {
		t.Fatalf("asked %q", qs)
	}
	// After /clear the brief before it is not given.
	d.Observe("s1", 7, []*pb.Item{command("/clear")}, false)
	d.Observe("s1", 8, oneTurn("写个新脚本", "写好了"), false)
	d.Observe("s1", 10, oneTurn("再加个参数", "加了"), false)
	runDigests(d)
	qs = a.questions()
	if len(qs) != 4 || strings.Contains(qs[2], "上一版简报（") || !strings.Contains(qs[3], "上一版简报（") {
		t.Fatalf("asked %q", qs[2:])
	}
	// So too when only the last of a history read is digested.
	d2, a2, _ := newDigestRig(t, "")
	d2.Observe("s1", 1, oneTurn("修登录", "好"), false)
	runDigests(d2)
	all := append(oneTurn("修登录", "好"), command("/new"))
	all = append(all, oneTurn("新的事", "好")...)
	all = append(all, oneTurn("接着", "好")...)
	d2.Observe("s1", 1, all, true)
	runDigests(d2)
	if qs := a2.questions(); len(qs) != 2 || !strings.Contains(qs[1], "用户说：\n接着") || strings.Contains(qs[1], "上一版简报（") {
		t.Fatalf("asked %q", qs)
	}
}

func TestDigestsBadAnswersAndFailures(t *testing.T) {
	d, a, c := newDigestRig(t, "")
	a.answer = "这一轮修了登录" // not JSON
	d.Observe("s1", 1, oneTurn("修登录", "好"), false)
	runDigests(d)
	if b, _, _ := d.For("s1"); b != nil {
		t.Fatal("kept a bad answer")
	}
	// The same turn is not asked again.
	a.answer = goodDigest
	d.Observe("s1", 1, oneTurn("修登录", "好"), true)
	runDigests(d)
	if n := len(a.questions()); n != 1 {
		t.Fatalf("asked %d times", n)
	}

	// A failed call pauses all calls, then tries the turn again.
	a.err = errors.New("not logged in")
	d.Observe("s2", 1, oneTurn("查日志", "好"), false)
	runDigests(d)
	a.err = nil
	d.Observe("s3", 1, oneTurn("跑测试", "好"), false)
	runDigests(d)
	if n := len(a.questions()); n != 2 {
		t.Fatalf("asked %d times during the pause", n)
	}
	c.add(digestPause)
	runDigests(d)
	if n := len(a.questions()); n != 4 {
		t.Fatalf("asked %d times after the pause", n)
	}
	for _, s := range []string{"s2", "s3"} {
		if b, _, _ := d.For(s); b == nil {
			t.Fatalf("%s not digested", s)
		}
	}
}

func TestDigestsCallsPerHour(t *testing.T) {
	d, a, c := newDigestRig(t, "")
	for i := range digestPerHour + 1 {
		d.Observe("s"+string(rune('A'+i%26))+string(rune('a'+i/26)), 1, oneTurn("问题", "好"), false)
	}
	runDigests(d)
	if n := len(a.questions()); n != digestPerHour {
		t.Fatalf("asked %d times in an hour", n)
	}
	c.add(time.Hour)
	runDigests(d)
	if n := len(a.questions()); n != digestPerHour+1 {
		t.Fatalf("asked %d times", n)
	}
}

func TestParseDigest(t *testing.T) {
	good := []string{
		goodDigest,
		"```json\n" + goodDigest + "\n```",
		`{"digest":"问好 → 回了你好","kind":""}`,
		`{"digest":"x","goal":null,"kind":"CHAT"}`,
	}
	for _, s := range good {
		if _, err := parseDigest(s); err != nil {
			t.Errorf("%q: %v", s, err)
		}
	}
	bad := []string{
		"",
		"好的",
		`{}`,
		`{"digest":"","goal":""}`,
		`{"digest":"x","kind":"play"}`,
		`{"digest":"x","mood":"ok"}`,
		`{"digest":1}`,
		`{"digest":"x"} 还有字`,
		`{"digest":"x"}}`,
		`[{"digest":"x"}]`,
		"```json\n" + goodDigest,
	}
	for _, s := range bad {
		if e, err := parseDigest(s); err == nil {
			t.Errorf("%q taken: %+v", s, e)
		}
	}
	e, _ := parseDigest(`{"digest":"` + strings.Repeat("长", 200) + `","now":"多\n行"}`)
	if n := len([]rune(e.Digest)); n != digestLineChars+1 || e.Now != "多 行" {
		t.Fatalf("clipped to %d, now %q", n, e.Now)
	}
}

func TestDigestQuestionSize(t *testing.T) {
	long := strings.Repeat("字", 5000)
	turn := &digestTurn{prompt: long, answer: long}
	for range 40 {
		turn.files = append(turn.files, "/home/me/project/"+strings.Repeat("d", 50)+".go")
	}
	prev := &digestEntry{Goal: long[:300], Now: long[:300], Outcome: long[:300], Ask: long[:300], Kind: "dev"}
	q := digestQuestion(turn, prev)
	if n := len([]rune(q)); n > digestChars+1 {
		t.Fatalf("question is %d characters", n)
	}
	if !strings.HasPrefix(q, digestInstructions) {
		t.Fatal("the instructions were cut")
	}
}

func TestEnvReportsTurnDigest(t *testing.T) {
	cfg, _, _ := claudeSetup(t, 0)
	env, _, ctx := newTestEnv(t, cfg)
	a := &fakeAsker{answer: goodDigest}
	digests := NewDigests(a, "", nil)
	digests.tick = 20 * time.Millisecond
	digests.onDigest = env.Kick
	env.mu.Lock()
	env.digests = digests
	env.mu.Unlock()
	go digests.Run(ctx)
	up := &fakeUplink{}
	if err := env.Attach(ctx, up, nil); err != nil {
		t.Fatal(err)
	}
	var got *pb.DaemonSession
	waitFor(t, "the digest in a report", func() bool {
		for _, ev := range up.snapshot() {
			if r := ev.GetSessionsReport(); r != nil && len(r.Sessions) == 1 && r.Sessions[0].TurnDigest != "" {
				got = r.Sessions[0]
				return true
			}
		}
		return false
	})
	if got.DigestBrief.GetGoal() != "修登录" {
		t.Fatalf("brief %v", got.DigestBrief)
	}
	// The seq names the last turn's first item, as the hub numbers them.
	var items []*pb.Item
	for _, ev := range up.snapshot() {
		if r := ev.GetItemsReport(); r != nil {
			items = append(items, r.Items...)
		}
	}
	last := 0
	for i, it := range items {
		if it.TurnStart {
			last = i + 1
		}
	}
	if last == 0 || got.TurnDigestSeq != uint64(last) {
		t.Fatalf("seq %d, the last turn starts at %d", got.TurnDigestSeq, last)
	}
	// The last turn is a background task's: only its outcome.
	if got.TurnDigest != "改了 2 个文件" {
		t.Fatalf("line %q", got.TurnDigest)
	}
	if qs := a.questions(); len(qs) != 1 || !strings.Contains(qs[0], "最后的回答：\nThe background build passed.") ||
		!strings.Contains(qs[0], "后台任务做完开的") || !strings.Contains(qs[0], digestNotByUser) {
		t.Fatalf("asked %q", qs)
	}
	// The report that carried it lets the session's next turn be digested.
	waitFor(t, "the digest taken for reported", func() bool {
		digests.mu.Lock()
		defer digests.mu.Unlock()
		_, unsent := digests.unsent[got.SessionId]
		return !unsent
	})
}

// A stand-in claude: it is run like the emoji's and its answer comes back.
func TestClaudeDigestAsker(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in is a shell script")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "claude")
	seen := filepath.Join(dir, "seen")
	script := `#!/bin/sh
{ pwd; for a in "$@"; do printf '[%s]\n' "$a"; done; cat; } > "` + seen + `"
printf '%s\n' '` + goodDigest + `'
`
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(dir, "run", "digest")
	got, err := (&ClaudeDigestAsker{Path: bin, Dir: work}).AskDigest(context.Background(), "问题")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := parseDigest(got); err != nil {
		t.Fatalf("answer %q: %v", got, err)
	}
	b, _ := os.ReadFile(seen)
	settings := filepath.Join(work, "settings.json")
	if !strings.Contains(string(b), "[--model]\n[haiku]") || !strings.Contains(string(b), "[--settings]\n["+settings+"]") || !strings.HasSuffix(string(b), "问题") {
		t.Fatalf("ran as\n%s", b)
	}
	if s, _ := os.ReadFile(settings); string(s) != claudeEmojiSettings {
		t.Fatalf("settings %q", s)
	}
}
