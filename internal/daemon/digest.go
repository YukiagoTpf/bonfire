package daemon

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// Turn digests (docs/protocol.md §5.7): when a turn ends, the daemon asks
// this computer's Claude, in a one-off call like the task emoji's (§5.2),
// for the session's brief and the turn in one line. One call at a time,
// at most 60 an hour, none for a while after one failed. The latest digest
// of each session is kept, across restarts too, and goes with the
// session's reports; the hub puts the line on the turn its seq names.

const (
	digestPerHour     = 60
	digestPause       = 10 * time.Minute
	digestTick        = 5 * time.Second
	digestCallTimeout = 2 * time.Minute
	// Sessions whose digest is kept, the oldest dropped first.
	digestKeep = 500
	// What goes with the question, in characters: all of it at most
	// digestChars.
	digestChars       = 4000
	digestPromptChars = 1000
	digestAnswerChars = 1800
	digestFiles       = 20
	// What is kept of each answer field, in characters.
	digestLineChars = 80
	digestGoalChars = 40
	digestLongChars = 160
)

// DigestAsker puts a question to a small model and returns its answer.
type DigestAsker interface {
	AskDigest(ctx context.Context, question string) (string, error)
}

// ClaudeDigestAsker asks Claude Code once, as ClaudeEmojiPicker does.
type ClaudeDigestAsker struct {
	Path string
	Dir  string
}

func (c *ClaudeDigestAsker) AskDigest(ctx context.Context, question string) (string, error) {
	return askClaudeOnce(ctx, c.Path, c.Dir, question)
}

// digestTurn is an ended turn, or one still being read from a transcript.
type digestTurn struct {
	session string
	seq     uint64 // its first item's seq; 0: not known
	prompt  string
	answer  string
	files   []string
	failed  bool
}

// key names the turn for the cache: a re-read transcript gives the same
// turns the same keys.
func (t *digestTurn) key() string {
	h := sha256.Sum256([]byte(t.prompt))
	return fmt.Sprintf("%d:%s", t.seq, hex.EncodeToString(h[:6]))
}

// digestEntry is a session's latest digest, as kept in the file.
type digestEntry struct {
	Key     string `json:"key"`
	Seq     uint64 `json:"seq,omitempty"`
	Digest  string `json:"digest,omitempty"`
	Goal    string `json:"goal,omitempty"`
	Now     string `json:"now,omitempty"`
	Outcome string `json:"outcome,omitempty"`
	Ask     string `json:"ask,omitempty"`
	Kind    string `json:"kind,omitempty"`
	AtMs    int64  `json:"at_ms"`
}

// Digests follows the sessions' turns and digests each one that ends
// (Run).
type Digests struct {
	asker DigestAsker
	file  string // digests kept here; "" keeps them in memory
	log   *slog.Logger
	now   func() time.Time
	tick  time.Duration
	wake  chan struct{}
	// Called after a digest, so the sessions are reported with it.
	onDigest func()

	mu      sync.Mutex
	reading map[string]*digestTurn // the turn being read, by session
	waiting map[string]*digestTurn // the latest ended turn not digested yet
	kept    map[string]digestEntry // by session
	bad     map[string]bool        // turn keys whose answer was no use
	calls   []time.Time            // in the last hour
	pause   time.Time
}

// NewDigests digests with asker, keeping the digests in file.
func NewDigests(asker DigestAsker, file string, log *slog.Logger) *Digests {
	if log == nil {
		log = slog.Default()
	}
	d := &Digests{
		asker: asker, file: file, log: log, now: time.Now, tick: digestTick, wake: make(chan struct{}, 1),
		reading: map[string]*digestTurn{}, waiting: map[string]*digestTurn{}, kept: map[string]digestEntry{}, bad: map[string]bool{},
	}
	if file != "" {
		if b, err := os.ReadFile(file); err == nil {
			var kept map[string]digestEntry
			if json.Unmarshal(b, &kept) == nil && kept != nil {
				d.kept = kept
			}
		}
	}
	return d
}

// Observe reads items just reported for a session: base is the first
// one's seq (0: not known), reset says they start the transcript over.
// The caller may hold the Env's lock.
func (d *Digests) Observe(session string, base uint64, items []*pb.Item, reset bool) {
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	t := d.reading[session]
	if reset {
		t = nil
	}
	ended := false
	for i, it := range items {
		var seq uint64
		if base > 0 {
			seq = base + uint64(i)
		}
		if it.TurnStart || (t == nil && seq == 1) {
			if t != nil {
				// Superseded, e.g. by a queued prompt: it is over.
				d.waiting[session], ended = t, true
			}
			t = &digestTurn{session: session, seq: seq}
			if it.TurnStart && it.Kind == pb.ItemKind_ITEM_KIND_TEXT {
				t.prompt = it.Text
				continue
			}
		}
		if t == nil {
			continue // the turn began before what was read; its start is not known
		}
		switch {
		case it.Kind == pb.ItemKind_ITEM_KIND_TEXT && it.Role == pb.Role_ROLE_ASSISTANT:
			t.answer = it.Text
		case it.Kind == pb.ItemKind_ITEM_KIND_TEXT && it.Role == pb.Role_ROLE_USER && strings.TrimSpace(it.Text) != "":
			if t.prompt == "" {
				t.prompt = it.Text
			} else {
				t.prompt += "\n" + it.Text // said while it worked
			}
		case it.Kind == pb.ItemKind_ITEM_KIND_TOOL_USE && it.ToolKind == pb.ToolKind_TOOL_KIND_EDIT && it.FilePath != "":
			if !slices.Contains(t.files, it.FilePath) && len(t.files) < digestFiles {
				t.files = append(t.files, it.FilePath)
			}
		case it.Kind == pb.ItemKind_ITEM_KIND_NOTICE && it.NoticeKind == "api_error":
			t.failed = true
		}
		if it.TurnEnd {
			d.waiting[session], ended = t, true
			t = nil
		}
	}
	if t != nil {
		d.reading[session] = t
	} else {
		delete(d.reading, session)
	}
	if ended {
		select {
		case d.wake <- struct{}{}:
		default:
		}
	}
}

// Forget drops what is being read of a session: its reports start over
// somewhere not known (a resync).
func (d *Digests) Forget(session string) {
	if d == nil {
		return
	}
	d.mu.Lock()
	delete(d.reading, session)
	d.mu.Unlock()
}

// For returns a session's latest digest for its report; nil when none.
// The caller may hold the Env's lock.
func (d *Digests) For(session string) (brief *pb.Brief, line string, seq uint64) {
	if d == nil {
		return nil, "", 0
	}
	d.mu.Lock()
	e, ok := d.kept[session]
	d.mu.Unlock()
	if !ok {
		return nil, "", 0
	}
	return e.brief(), e.Digest, e.Seq
}

func (e digestEntry) brief() *pb.Brief {
	return &pb.Brief{
		Goal: e.Goal, Now: e.Now, Outcome: e.Outcome, Ask: e.Ask, Kind: briefKinds[e.Kind],
		Source: pb.BriefSource_BRIEF_SOURCE_DIGEST, UpdatedAtMs: e.AtMs,
	}
}

var briefKinds = map[string]pb.BriefKind{
	"dev": pb.BriefKind_BRIEF_KIND_DEV, "debug": pb.BriefKind_BRIEF_KIND_DEBUG, "ops": pb.BriefKind_BRIEF_KIND_OPS,
	"research": pb.BriefKind_BRIEF_KIND_RESEARCH, "chat": pb.BriefKind_BRIEF_KIND_CHAT, "test": pb.BriefKind_BRIEF_KIND_TEST,
}

// Run digests the ended turns, one at a time, until ctx ends.
func (d *Digests) Run(ctx context.Context) {
	t := time.NewTicker(d.tick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-d.wake:
		case <-t.C:
		}
		for ctx.Err() == nil {
			turn, prev, ok := d.next()
			if !ok {
				break
			}
			d.digest(ctx, turn, prev)
		}
	}
}

// next takes the turn that ended longest ago, if the hour's calls allow
// one, with the session's digest before it.
func (d *Digests) next() (*digestTurn, *digestEntry, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	now := d.now()
	for s, t := range d.waiting {
		// Digested already, before a restart or a re-read; or no use.
		if k := t.key(); d.kept[s].Key == k || d.bad[k] || (t.prompt == "" && t.answer == "") {
			delete(d.waiting, s)
		}
	}
	if len(d.waiting) == 0 || now.Before(d.pause) {
		return nil, nil, false
	}
	d.calls = slices.DeleteFunc(d.calls, func(at time.Time) bool { return now.Sub(at) >= time.Hour })
	if len(d.calls) >= digestPerHour {
		return nil, nil, false
	}
	// Sessions in a fixed order, so none waits behind the others for long.
	sessions := slices.Sorted(maps.Keys(d.waiting))
	slices.SortStableFunc(sessions, func(a, b string) int { return cmp.Compare(d.kept[a].AtMs, d.kept[b].AtMs) })
	s := sessions[0]
	t := d.waiting[s]
	delete(d.waiting, s)
	d.calls = append(d.calls, now)
	var prev *digestEntry
	if e, ok := d.kept[s]; ok {
		prev = &e
	}
	return t, prev, true
}

func (d *Digests) digest(ctx context.Context, t *digestTurn, prev *digestEntry) {
	ctx, cancel := context.WithTimeout(ctx, digestCallTimeout)
	defer cancel()
	start := d.now()
	answer, err := d.asker.AskDigest(ctx, digestQuestion(t, prev))
	var got digestEntry
	if err == nil {
		got, err = parseDigest(answer)
		if err != nil {
			d.mu.Lock()
			d.bad[t.key()] = true
			d.mu.Unlock()
			d.log.Info("the turn digest answer is no use", "err", err, "answer", clipChars(oneLine(answer), 80))
			return
		}
	} else {
		d.mu.Lock()
		d.pause = d.now().Add(digestPause)
		// Tried again after the pause, unless a newer turn ended.
		if _, newer := d.waiting[t.session]; !newer {
			d.waiting[t.session] = t
		}
		d.mu.Unlock()
		d.log.Info("digesting a turn failed", "err", err)
		return
	}
	got.Key, got.Seq, got.AtMs = t.key(), t.seq, d.now().UnixMilli()
	d.mu.Lock()
	d.kept[t.session] = got
	if len(d.kept) > digestKeep {
		sessions := slices.Collect(maps.Keys(d.kept))
		slices.SortFunc(sessions, func(a, b string) int { return cmp.Compare(d.kept[a].AtMs, d.kept[b].AtMs) })
		for _, s := range sessions[:len(sessions)-digestKeep] {
			delete(d.kept, s)
		}
	}
	var kept []byte
	if d.file != "" {
		kept, _ = json.Marshal(d.kept)
	}
	d.mu.Unlock()
	if kept != nil {
		if err := os.WriteFile(d.file, kept, 0o600); err != nil {
			d.log.Debug("turn digest not kept", "err", err)
		}
	}
	d.log.Debug("turn digested", "session", t.session, "seq", t.seq, "took", d.now().Sub(start).Round(time.Millisecond))
	if d.onDigest != nil {
		d.onDigest()
	}
}

// digestInstructions start the question.
const digestInstructions = `你在给一个 coding agent 会话写简报。下面是它刚结束的一轮。只回一个 JSON 对象，不要别的字，不要代码块：
{"digest":"","goal":"","now":"","outcome":"","ask":"","kind":""}
- digest：这一轮一行，不超过 40 字，写成「你：<用户要的> → <结果>」，比如「你：把 #20 也修了 → 改了 4 个文件，已发 0.10.2」。
- goal：这个会话整体要干什么，一行，不超过 20 字。
- now：现在到哪一步了，一行。
- outcome：做完了的话，结果是什么；没做完留空。
- ask：要用户拍板或回答的事，一行；没有留空。
- kind：dev（开发）、debug（排查）、ops（运维）、research（调研）、chat（闲聊）、test（测试）之一。
不确定的留空字符串，不要编。用中文写；代码、文件名、命令保留原样。
`

// digestQuestion is what the model is asked: a turn and the brief before
// it, at most digestChars characters.
func digestQuestion(t *digestTurn, prev *digestEntry) string {
	var b strings.Builder
	b.WriteString(digestInstructions)
	if prev != nil {
		var parts []string
		for _, f := range [][2]string{{"目标", prev.Goal}, {"现在", prev.Now}, {"结果", prev.Outcome}, {"要用户定的", prev.Ask}, {"类型", prev.Kind}} {
			if f[1] != "" {
				parts = append(parts, f[0]+"："+f[1])
			}
		}
		if len(parts) > 0 {
			b.WriteString("\n上一版简报（可以沿用，过时的改掉）：\n")
			b.WriteString(strings.Join(parts, "\n"))
			b.WriteString("\n")
		}
	}
	if p := strings.TrimSpace(t.prompt); p != "" {
		b.WriteString("\n用户说：\n")
		b.WriteString(clipChars(p, digestPromptChars))
		b.WriteString("\n")
	} else {
		b.WriteString("\n这一轮不是用户开的（定时唤醒，或者后台任务做完了）。\n")
	}
	if t.answer != "" {
		b.WriteString("\nagent 最后的回答：\n")
		b.WriteString(clipChars(strings.TrimSpace(t.answer), digestAnswerChars))
		b.WriteString("\n")
	}
	if len(t.files) > 0 {
		b.WriteString("\n改动的文件：")
		b.WriteString(strings.Join(t.files, "、"))
		b.WriteString("\n")
	}
	if t.failed {
		b.WriteString("\n这一轮出错停了（API 报错）。\n")
	}
	return clipChars(b.String(), digestChars)
}

// parseDigest reads the model's answer: one JSON object with only the
// known fields, all strings, kind one of the known ones or empty. A
// Markdown code fence around it is taken off; anything else is no use.
func parseDigest(answer string) (digestEntry, error) {
	s := strings.TrimSpace(answer)
	if rest, ok := strings.CutPrefix(s, "```"); ok {
		rest = strings.TrimPrefix(rest, "json")
		body, ok := strings.CutSuffix(strings.TrimSpace(rest), "```")
		if !ok {
			return digestEntry{}, errors.New("an open code fence")
		}
		s = strings.TrimSpace(body)
	}
	var a struct {
		Digest  *string `json:"digest"`
		Goal    *string `json:"goal"`
		Now     *string `json:"now"`
		Outcome *string `json:"outcome"`
		Ask     *string `json:"ask"`
		Kind    *string `json:"kind"`
	}
	dec := json.NewDecoder(bytes.NewReader([]byte(s)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&a); err != nil {
		return digestEntry{}, err
	}
	if strings.TrimSpace(s[dec.InputOffset():]) != "" {
		return digestEntry{}, errors.New("text after the JSON object")
	}
	field := func(p *string, n int) string {
		if p == nil {
			return ""
		}
		return clipChars(oneLine(*p), n)
	}
	e := digestEntry{
		Digest: field(a.Digest, digestLineChars), Goal: field(a.Goal, digestGoalChars), Now: field(a.Now, digestLineChars),
		Outcome: field(a.Outcome, digestLongChars), Ask: field(a.Ask, digestLongChars), Kind: strings.ToLower(field(a.Kind, 20)),
	}
	if _, ok := briefKinds[e.Kind]; e.Kind != "" && !ok {
		return digestEntry{}, fmt.Errorf("kind %q", e.Kind)
	}
	if e.Digest == "" && e.Goal == "" && e.Now == "" && e.Outcome == "" && e.Ask == "" {
		return digestEntry{}, errors.New("all empty")
	}
	return e, nil
}
