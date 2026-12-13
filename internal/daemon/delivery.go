package daemon

import (
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/agent/jsonl"
	"github.com/YukiagoTpf/bonfire/internal/host/herdr"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/screen"
)

var (
	deliveryPoll       = 200 * time.Millisecond
	deliveryWait       = 4800 * time.Millisecond
	deliveryEnter      = 1500 * time.Millisecond
	deliveryImageEnter = 2 * time.Second
	imageTag           = regexp.MustCompile(`\[Image #\d+\]`)
	pasteTag           = regexp.MustCompile(`^\[Pasted text #\d+ \+(\d+) lines\]$`)
)

// This state follows a provisional session when the agent gives it a name.
// The interrupt and the last check before a second Enter share keyMu.
type sessionInput struct {
	lockID     string
	keyMu      sync.Mutex
	interrupts uint64
	stopping   int
	mu         sync.Mutex
	typed      []*typedText
}

func (in *sessionInput) interrupt() func() {
	in.keyMu.Lock()
	in.stopping++
	in.interrupts++
	in.keyMu.Unlock()
	return func() {
		in.keyMu.Lock()
		in.stopping--
		in.interrupts++
		in.keyMu.Unlock()
	}
}

func (e *Env) sessionInput(sid string) *sessionInput {
	e.mu.Lock()
	defer e.mu.Unlock()
	if s := e.sessions[sid]; s != nil {
		return s.input
	}
	return nil
}

func (in *sessionInput) remember(t *typedText) {
	in.mu.Lock()
	defer in.mu.Unlock()
	if slices.ContainsFunc(in.typed, func(p *typedText) bool { return p.promptReceipt == t.promptReceipt }) {
		return
	}
	if len(in.typed) == typedLimit {
		in.typed = slices.Delete(in.typed, 0, 1)
	}
	in.typed = append(in.typed, t)
}

func (in *sessionInput) forget(t *typedText) {
	in.mu.Lock()
	defer in.mu.Unlock()
	in.typed = slices.DeleteFunc(in.typed, func(p *typedText) bool { return p == t })
}

type promptPosition struct {
	at     time.Time
	path   string
	offset int64 // -1 when only the timestamp is known
}

// The idempotency cache retains only this receipt. Full prompt strings
// live in the bounded typing history used by queue and restore.
type promptReceipt struct {
	id                 string
	textHash           [sha256.Size]byte
	images             []string
	start              promptPosition
	source, sourcePath string
	submitted          bool // protected by sessionInput.mu, as are source and sourcePath
}

func (p promptPosition) precedes(path string, it *pb.Item) bool {
	if p.path == path && p.offset >= 0 {
		if raw, _, ok := strings.Cut(strings.TrimPrefix(it.Source, "o"), "#"); ok {
			if off, err := strconv.ParseInt(raw, 10, 64); err == nil {
				return off >= p.offset
			}
		}
	}
	return it.TsMs >= p.at.UnixMilli()
}

func (t *typedText) match(items []*pb.Item) *pb.Item {
	var first *pb.Item
	var images []string
	for _, it := range items {
		if it.Role != pb.Role_ROLE_USER || it.ToolUseId != "" {
			continue
		}
		switch it.Kind {
		case pb.ItemKind_ITEM_KIND_TEXT:
			if t.transcriptText != "" {
				shown := it.Text
				if len(t.images) > 0 {
					shown = strings.TrimSpace(imageTag.ReplaceAllString(shown, ""))
				}
				if shown == t.transcriptText || equalPromptWords(shown, t.transcriptText) {
					return it
				}
				continue
			}
			if it.Text != "" {
				return nil
			}
			for _, at := range it.Attachments {
				images = append(images, at.GetBlobId())
			}
		case pb.ItemKind_ITEM_KIND_IMAGE:
			if t.transcriptText != "" {
				continue
			}
			images = append(images, it.GetImage().GetBlobId())
		default:
			continue
		}
		if first == nil {
			first = it
		}
	}
	// Image-only prompts need all their blob ids. An empty string alone
	// could match an unrelated turn.
	if len(t.images) > 0 && slices.Equal(images, t.images) {
		return first
	}
	return nil
}

// Bind a write to one source item. A replay of that source gets the same
// id; a later identical message typed locally does not inherit it.
func (in *sessionInput) annotate(path string, items []*pb.Item) {
	if in == nil {
		return
	}
	in.mu.Lock()
	defer in.mu.Unlock()
	if len(in.typed) == 0 {
		return
	}
	now := time.Now()
	for i := 0; i < len(items); {
		record, _, _ := strings.Cut(items[i].Source, "#")
		prefix := record + "#"
		j := i + 1
		for j < len(items) && strings.HasPrefix(items[j].Source, prefix) {
			j++
		}
		group := items[i:j]
		i = j
		for _, t := range in.typed {
			if t.id == "" || now.Sub(t.start.at) > transcriptMatchWindow || t.source != "" && (t.sourcePath != path || !strings.HasPrefix(t.source, prefix)) {
				continue
			}
			it := t.match(group)
			if it == nil || it.ClientMsgId != "" {
				continue
			}
			if t.source != "" {
				if t.sourcePath != path || t.source != it.Source {
					continue
				}
			} else if !t.start.precedes(path, it) {
				continue
			}
			t.sourcePath, t.source, t.submitted = path, it.Source, true
			it.ClientMsgId = t.id
		}
	}
}

// A terminal can wrap at a space or in the middle of a word. Only a
// line break may stand for no space at all ("go test" differs from "gotest").
func equalPromptWords(box, text string) bool { return samePrompt(box, text, false) }

func samePrompt(box, text string, exactSpacing bool) bool {
	box, text = strings.TrimSpace(box), strings.TrimSpace(text)
	for box != "" && text != "" {
		b, bn := utf8.DecodeRuneInString(box)
		t, tn := utf8.DecodeRuneInString(text)
		if unicode.IsSpace(b) || unicode.IsSpace(t) {
			br, tr := strings.TrimLeftFunc(box, unicode.IsSpace), strings.TrimLeftFunc(text, unicode.IsSpace)
			bgap, tgap := box[:len(box)-len(br)], text[:len(text)-len(tr)]
			if !strings.ContainsAny(bgap, "\r\n") && !strings.ContainsAny(tgap, "\r\n") && (bgap == "" || tgap == "" || exactSpacing && bgap != tgap) {
				return false
			}
			box, text = br, tr
			continue
		}
		if b != t {
			return false
		}
		box, text = box[bn:], text[tn:]
	}
	return box == text
}

func stillTyped(draft, text string) bool {
	if draft == "" {
		return false
	}
	if draft == text {
		return true
	}
	plain := strings.TrimSpace(imageTag.ReplaceAllString(draft, ""))
	if m := pasteTag.FindStringSubmatch(plain); m != nil {
		n, err := strconv.Atoi(m[1])
		return err == nil && n == strings.Count(text, "\n")
	}
	if plain == "" {
		return imageTag.MatchString(draft) && strings.TrimSpace(text) == ""
	}
	return equalPromptWords(plain, text)
}

type deliveryCheck struct {
	a          *Actions
	ad         agent.Adapter
	sid, pane  string
	input      *sessionInput
	typed      *typedText
	log        jsonl.PromptLog
	envPath    string
	next       int64
	before     string
	interrupts uint64
	knownDraft string
	// When typing on an unrecognized screen, require independent evidence
	// of delivery and never press a follow-up Enter.
	unrecognized bool
}

func (a *Actions) deliveryCheck(sid, pane string, ad agent.Adapter, transcript, text string, paste []sentFile) *deliveryCheck {
	t := &typedText{text: text, transcriptText: text, promptReceipt: &promptReceipt{textHash: sha256.Sum256([]byte(text))}}
	if display, ok := ad.(interface{ TranscriptPrompt(string) string }); ok {
		t.transcriptText = display.TranscriptPrompt(text)
	}
	for _, f := range paste {
		t.images = append(t.images, f.a.BlobId)
	}
	c := &deliveryCheck{a: a, ad: ad, sid: sid, pane: pane, input: a.env.sessionInput(sid), typed: t, next: -1}
	c.refreshLog(transcript)
	return c
}

// Refresh the path too: the first prompt may create the transcript, and
// a provisional session can acquire its real id while verification waits.
func (c *deliveryCheck) refreshLog(freshPath string) bool {
	e := c.a.env
	e.mu.Lock()
	s := e.byPane[c.pane]
	if s == nil || !s.live || s.input != c.input || s.ident == nil {
		e.mu.Unlock()
		return false
	}
	c.sid = s.id
	path := s.ident.Transcript
	e.mu.Unlock()
	// Identify can see a new file before the next environment snapshot.
	if freshPath == "" && path != c.envPath {
		freshPath = path
	}
	c.envPath = path
	if freshPath != "" && c.log.Path != freshPath {
		c.log = jsonl.PromptLog{}
		c.next = -1
		if tr, ok := c.ad.OpenTranscript(freshPath, "", "").(interface{ PromptLog() jsonl.PromptLog }); ok {
			c.log = tr.PromptLog()
		}
	}
	return true
}

func (c *deliveryCheck) status(ctx context.Context) string {
	p, err := c.a.env.host.PaneGet(ctx, c.pane)
	if err != nil || p == nil || p.PaneID != c.pane || p.Agent != c.ad.Kind() {
		return ""
	}
	if p.AgentStatus != "" {
		return p.AgentStatus
	}
	return c.a.env.statusOfSession(c.sid)
}

func canRetype(status string) bool { return status == herdr.StatusIdle || status == herdr.StatusDone }

// A nil box and nil error mean neither a dialog nor a prompt was recognized.
func (a *Actions) promptBox(ctx context.Context, pane string, ad agent.Adapter) (*screen.State, string, error) {
	st, ansi, err := a.readScreenWithText(ctx, pane, ad)
	switch {
	case err != nil:
		return nil, "", refused(pb.Refusal_REFUSAL_PANE_CHANGED, "cannot read the screen")
	case st.Dialog != nil:
		return nil, "", refused(pb.Refusal_REFUSAL_DIALOG_OPEN, "a dialog is waiting for an answer")
	case !st.InputVisible:
		return nil, ansi, nil
	}
	return st, "", nil
}

func (c *deliveryCheck) begin(ctx context.Context, retry bool) error {
	if c.input == nil || !c.refreshLog("") {
		return refused(pb.Refusal_REFUSAL_PANE_CHANGED, "the pane changed before typing")
	}
	c.before = c.status(ctx)
	c.input.keyMu.Lock()
	c.interrupts = c.input.interrupts
	c.input.keyMu.Unlock()
	if retry {
		return nil
	}
	c.typed.start = promptPosition{at: time.Now(), path: c.log.Path, offset: -1}
	if c.log.Path != "" {
		if n, err := c.log.End(); err == nil || errors.Is(err, os.ErrNotExist) {
			c.next, c.typed.start.offset = n, n
		}
	}
	return nil
}

func (c *deliveryCheck) accept() {
	c.input.mu.Lock()
	c.typed.submitted = true
	c.input.mu.Unlock()
}

func (c *deliveryCheck) confirmed() bool {
	c.input.mu.Lock()
	defer c.input.mu.Unlock()
	return c.typed.submitted
}

func (c *deliveryCheck) inTranscript(ctx context.Context) (found, complete bool) {
	if c.confirmed() {
		return true, true
	}
	if c.log.Path == "" { // no transcript yet
		return false, true
	}
	it, next, complete := c.log.Find(ctx, c.next, c.typed.start.at.UnixMilli(), c.typed.match)
	if complete {
		c.next = next
	}
	if it == nil {
		return false, complete
	}
	c.input.mu.Lock()
	c.typed.source, c.typed.sourcePath, c.typed.submitted = it.Source, c.log.Path, true
	c.input.mu.Unlock()
	return true, true
}

// A missing screen can still be corroborated by the log or a known
// transition to working. A working agent before typing proves nothing.
func (c *deliveryCheck) observe(ctx context.Context, freshPath string) (draft string, delivered, mayPress bool) {
	if !c.refreshLog(freshPath) {
		return "", false, false
	}
	var st *screen.State
	if !c.unrecognized {
		st, _ = c.a.readScreen(ctx, c.pane, c.ad)
	}
	status := c.status(ctx)
	found, complete := c.inTranscript(ctx)
	if found || (canRetype(c.before) || c.before == herdr.StatusBlocked) && status == herdr.StatusWorking {
		return "", true, false
	}
	if st == nil || st.Dialog != nil || !st.InputVisible {
		return "", false, false
	}
	if !stillTyped(st.Draft, c.typed.text) {
		return "", true, false
	}
	statusKnown := status != "" && status != herdr.StatusUnknown
	return st.Draft, false, complete && statusKnown && (status != herdr.StatusWorking || c.before == status)
}

func (c *deliveryCheck) retry(ctx context.Context, original *promptReceipt, id string) error {
	if c.input == nil || !c.refreshLog("") {
		return refused(pb.Refusal_REFUSAL_PANE_CHANGED, "the pane changed before the retry")
	}
	if original != nil {
		if c.typed.textHash != original.textHash || !slices.Equal(c.typed.images, original.images) {
			return protocol.Errorf(protocol.CodeInvalid, "the retry does not match the original message")
		}
		c.typed.promptReceipt = original
		if c.log.Path == original.start.path {
			c.next = original.start.offset
		}
	} else {
		c.typed.id = id
		c.typed.start = promptPosition{at: time.Now().Add(-transcriptMatchWindow), offset: -1}
	}
	if found, complete := c.inTranscript(ctx); found {
		if original == nil {
			c.typed.start.at = time.Now()
		}
		c.input.remember(c.typed)
	} else if complete && original == nil {
		c.typed.start = promptPosition{at: time.Now(), path: c.log.Path, offset: c.next}
	}
	return nil
}

func (c *deliveryCheck) retryDraft(draft string) bool {
	if draft == c.typed.text {
		return true
	}
	// An opaque paste token or image number alone cannot identify a
	// forgotten write. Only the exact draft seen for the original may do so.
	if imageTag.MatchString(draft) || pasteTag.MatchString(draft) {
		return draft == c.knownDraft
	}
	return strings.Contains(draft, "\n") && samePrompt(draft, c.typed.text, true)
}

func deliveryRefusal(reason pb.Refusal, draft string) error {
	return &protocol.Error{Msg: &pb.Error{Code: protocol.CodeRefused, Message: protocol.UnconfirmedSend(reason), InFlight: true, Detail: &pb.Error_Refusal{Refusal: &pb.SendRefusal{
		Refusal: reason, Delivery: pb.Delivery_DELIVERY_UNKNOWN, Draft: draft,
	}}}}
}

// verifyDelivery runs with the typing lock, including the one possible
// follow-up Enter. Once a panel obscures the box, send no more keys.
func (c *deliveryCheck) verifyDelivery(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, deliveryWait)
	defer cancel()
	tick := time.NewTicker(deliveryPoll)
	defer tick.Stop()
	delay := deliveryEnter
	if len(c.typed.images) > 0 {
		delay = deliveryImageEnter
	}
	extraAt := time.Now().Add(delay)
	canPress := true
	var draft string
	for {
		select {
		case <-ctx.Done():
			if draft != "" {
				return deliveryRefusal(pb.Refusal_REFUSAL_NOT_SUBMITTED, draft)
			}
			return deliveryRefusal(pb.Refusal_REFUSAL_NOT_CONFIRMED, "")
		case <-tick.C:
		}
		if ctx.Err() != nil {
			continue
		}
		var delivered, mayPress bool
		draft, delivered, mayPress = c.observe(ctx, "")
		if delivered {
			c.accept()
			return nil
		}
		if draft == "" {
			canPress = false
		}
		if !canPress || !mayPress || time.Now().Before(extraAt) {
			continue
		}
		canPress = false
		// Identify the pane again before writing a key. Check the log
		// after the screen read to catch an interrupted prompt put back.
		pane, _, transcript, err := c.a.paneWithTranscript(ctx, c.sid)
		if err != nil || pane != c.pane {
			return deliveryRefusal(pb.Refusal_REFUSAL_NOT_CONFIRMED, "")
		}
		draft, delivered, mayPress = c.observe(ctx, transcript)
		if delivered {
			c.accept()
			return nil
		}
		if !mayPress {
			continue
		}
		c.input.keyMu.Lock()
		if c.input.stopping == 0 && c.input.interrupts == c.interrupts && ctx.Err() == nil {
			if err := c.a.env.host.SendKeys(ctx, c.pane, []string{"enter"}); err != nil {
				draft = ""
			}
		}
		c.input.keyMu.Unlock()
	}
}
