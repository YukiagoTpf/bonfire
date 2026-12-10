package daemon

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/agent/agy"
	"github.com/YukiagoTpf/bonfire/internal/host/herdr"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/screen"
)

type replayFrame struct {
	Text   string // minimal sanitized frame when a capture is missing
	Kind   string // optional classification for an unsolicited redraw
	File   string
	Status string      // herdr hook status, when a change accompanied this frame
	Rows   [][2]string // reconstruct a missing intermediate cursor or editor frame
}

type replayStep struct {
	Write string // the full fake herdr write, including the type of write and keys
	Frame replayFrame
}

type replayQuestion struct {
	Text     string
	Labels   []string
	Previews []string
	Multi    bool
}

type replayCard struct {
	Questions   []replayQuestion
	Tool        string
	Input       string
	Choices     []string // permission menu as shown in the pane
	Destructive bool
	RejectText  bool
}

type screenReplay struct {
	Agent       string
	Initial     replayFrame
	InitialKind string
	Before      []replayFrame // redraws while the current card is pending
	Transcript  string
	Hook        bool
	LocalAnswer bool
	Card        replayCard
	Answers     []*pb.Answer
	Permission  *pb.PermissionDecision
	Send        string
	Refusal     string
	Steps       []replayStep
	After       []replayFrame // unsolicited redraws, each scanned for ghost cards
	FinalKind   string
	FinalDraft  string
	Mode        string
}

func TestScreenReplay(t *testing.T) {
	for _, name := range []string{
		"agy-stock-question",
		"agy-stock-permission",
		"agy-custom-question",
		"agy-custom-permission",
		"agy-custom-idle",
		"agy-deny-reason",
		"agy-deny-changed",
		"agy-multi-write-in",
		"agy-destructive",
		"claude-preview",
		"claude-diff-panel",
		"claude-hook-dedup",
		"claude-local-answer",
		"claude-stuck-send",
	} {
		t.Run(name, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join("testdata", "screen-replay", name+".json"))
			if err != nil {
				t.Fatal(err)
			}
			var tc screenReplay
			dec := json.NewDecoder(strings.NewReader(string(data)))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&tc); err != nil {
				t.Fatal(err)
			}
			if tc.Agent != "claude" || tc.Send != "" {
				synctest.Test(t, func(t *testing.T) { tc.run(t) })
			} else {
				tc.run(t)
			}
		})
	}
}

func (tc screenReplay) fixture(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "agent", tc.Agent, "testdata", path))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func (tc screenReplay) run(t *testing.T) {
	const pane = "w1:p1"
	ctx := t.Context()
	wantRefusal := pb.Refusal_REFUSAL_UNSPECIFIED
	if tc.Refusal != "" {
		value, ok := pb.Refusal_value["REFUSAL_"+tc.Refusal]
		if !ok {
			t.Fatalf("unknown refusal %q", tc.Refusal)
		}
		wantRefusal = pb.Refusal(value)
	}
	up := &fakeUplink{}
	var host *fakeHost
	var env *Env
	var act *Actions
	var ix *Interactions
	var ref *pb.SessionRef
	var form *formRig

	switch {
	case tc.Send != "":
		r := newDeliveryRig(t, tc.Agent)
		act, env, host, ref = r.Actions, r.env, r.host.fakeHost, r.ref
		ix = NewInteractions(env, nil, nil)
	case tc.Agent == "claude":
		r := newActionRig(t)
		act, env, host, ix, ref = r.act, r.env, r.host, r.ix, s1
		ctx = r.ctx
		form = &formRig{actionRig: r, up: up}
	case tc.Agent == "agy":
		const id = "00000000-0000-4000-8000-000000000001"
		brain := t.TempDir()
		if tc.Transcript != "" {
			dir := filepath.Join(brain, id, ".system_generated", "logs")
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "transcript_full.jsonl"), tc.fixture(t, tc.Transcript), 0600); err != nil {
				t.Fatal(err)
			}
		}
		host = newFakeHost()
		host.snap.Panes = []herdr.Pane{{
			PaneID: pane, Agent: "agy", Cwd: "/home/me/project",
			AgentSession: &herdr.AgentSession{Agent: "agy", Kind: "id", Source: "herdr:antigravity_cli", Value: id},
		}}
		host.procs[pane] = &herdr.ProcessInfo{PaneID: pane, Foreground: []herdr.Process{{PID: 23, Name: "agy"}}}
		adapters := []agent.Adapter{&agy.Adapter{BrainDir: brain}}
		env = NewEnv("native", host, adapters, nil)
		act = NewActions(env, &Config{Launchers: DefaultLaunchers()}, adapters, t.TempDir(), "", nil)
		ix = NewInteractions(env, adapters, nil)
		ref = &pb.SessionRef{EnvId: "native", SessionId: "agy:" + id}
	default:
		t.Fatalf("unsupported replay agent %q", tc.Agent)
	}

	if form != nil && tc.Transcript != "" {
		name, line, found := strings.Cut(tc.Transcript, ":")
		index, err := strconv.Atoi(line)
		if !found || err != nil || index < 0 {
			t.Fatalf("invalid Claude transcript selector %q", tc.Transcript)
		}
		form.appendTranscript(t, name, index)
	}
	dlg := NewScreenDialogs(env, ix, act, nil)
	dlg.SetUplink(ctx, up)
	last := ""
	show := func(frame replayFrame) {
		t.Helper()
		last = frame.File
		raw := frame.Text
		if frame.File != "" {
			raw = string(tc.fixture(t, frame.File))
		} else if raw != "" {
			last = "inline frame"
		} else {
			t.Fatal("replay frame needs a file or inline text")
		}
		for _, row := range frame.Rows {
			lines := strings.Split(raw, "\n")
			pos := slices.IndexFunc(screen.Parse(raw), func(line screen.Line) bool {
				return strings.TrimSpace(line.Text()) == row[0]
			})
			if pos < 0 || pos >= len(lines) {
				t.Fatalf("%s: row %q missing", frame.File, row[0])
			}
			lines[pos] = "\x1b[0m" + row[1]
			raw = strings.Join(lines, "\n")
		}
		host.setScreen(pane, raw)
		if frame.Status != "" {
			host.setStatus(pane, frame.Status)
			env.reconcile(ctx)
		}
	}
	assertState := func(wantKind, wantDraft, wantMode string) *screen.Dialog {
		t.Helper()
		_, ad, err := act.pane(ctx, ref.SessionId)
		if err != nil {
			t.Fatal(err)
		}
		st, err := act.readScreen(ctx, pane, ad)
		if err != nil {
			t.Fatal(err)
		}
		kind := "editor"
		switch d := st.Dialog; {
		case d != nil && d.Approval != nil:
			kind = "permission"
		case d != nil && (d.Form != nil || d.Ask != nil):
			kind = "question"
		case d != nil:
			kind = "dialog"
		case st.InputVisible && st.Draft != "":
			kind = "draft"
		case st.InputVisible && env.statusOfSession(ref.SessionId) == herdr.StatusWorking:
			kind = "working"
		case st.InputVisible:
			kind = "idle"
		}
		if kind != wantKind || st.Draft != wantDraft || wantMode != "" && st.PermissionMode != wantMode {
			t.Fatalf("%s: state=%q draft=%q mode=%q, want %q/%q/%q (herdr=%q)",
				last, kind, st.Draft, st.PermissionMode, wantKind, wantDraft, wantMode, env.statusOfSession(ref.SessionId))
		}
		return st.Dialog
	}
	show(tc.Initial)
	initial := assertState(tc.InitialKind, "", tc.Mode)
	dlg.scan(ctx)
	var hookDone chan hookResult
	if tc.Hook {
		_, hookDone = form.startFormHook(t, ctx)
		setFormCallWait(t, 0)
	}
	for _, frame := range tc.Before {
		show(frame)
		dlg.scan(ctx)
	}

	card := openedIx(up)
	assertReplayCard(t, card, initial, tc.Card)
	step := 0
	advance := func() {
		t.Helper()
		writes := host.sentLog()
		if step >= len(tc.Steps) {
			t.Fatalf("frame %s: unexpected write %q after all %d steps", last, writes[len(writes)-1], step)
		}
		if writes[len(writes)-1] != tc.Steps[step].Write {
			t.Fatalf("frame %s: write %d = %q, want %q", last, step+1, writes[len(writes)-1], tc.Steps[step].Write)
		}
		show(tc.Steps[step].Frame)
		step++
	}
	host.onKeys = func(string, []string) { advance() }
	host.onInput = func(string, string) { advance() }
	host.onPrompt = func(string, string) { advance() }

	if tc.Send != "" {
		msg := &pb.SendMessage{Session: ref, Text: tc.Send, ClientMsgId: "replay-send"}
		for range 2 {
			result, err := act.SendMessage(ctx, msg)
			assertDelivery(t, result, err, wantRefusal)
		}
	} else if card != nil && !tc.LocalAnswer {
		res := &pb.Resolution{}
		if tc.Permission != nil {
			res.Decision = &pb.Resolution_Permission{Permission: tc.Permission}
		} else {
			res.Decision = &pb.Resolution_Answers{Answers: &pb.Answers{Answers: tc.Answers}}
		}
		var err error
		if tc.Hook {
			err = ix.Resolve(ctx, card.Id, res)
			if err == nil {
				result := waitHook(t, hookDone)
				var output struct {
					HookSpecificOutput struct {
						UpdatedInput struct{ Answers map[string]string }
					}
				}
				answer := tc.Answers[0]
				if err := json.Unmarshal([]byte(result.out), &output); err != nil ||
					result.code != 0 || output.HookSpecificOutput.UpdatedInput.Answers[answer.Question] != answer.Selected[0] {
					t.Fatalf("hook did not return the chosen answer: %+v", result)
				}
			}
		} else if handled, resolveErr := dlg.Resolve(ctx, card.Id, res); !handled {
			t.Fatalf("card %q was not handled: %v", card.Id, resolveErr)
		} else {
			err = resolveErr
		}
		if refusalOf(err) != wantRefusal || wantRefusal == 0 && err != nil {
			t.Fatalf("resolve at %s = %v, want refusal %v", last, err, wantRefusal)
		}
	}

	if step != len(tc.Steps) {
		t.Fatalf("frame %s: wrote %q, consumed %d/%d steps", last, host.sentLog(), step, len(tc.Steps))
	}
	for _, frame := range tc.After {
		show(frame)
		if frame.Kind != "" {
			assertState(frame.Kind, "", "")
		}
		dlg.scan(ctx)
	}
	assertState(tc.FinalKind, tc.FinalDraft, tc.Mode)
	dlg.scan(ctx)

	wantOpened := 0
	if card != nil {
		wantOpened = 1
		wantReason := pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_RESOLVED
		if tc.LocalAnswer {
			wantReason = pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_ANSWERED_LOCALLY
		}
		if wantRefusal != 0 {
			wantReason = pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_UNSPECIFIED
		}
		if got := closeReason(up, card.Id); got != wantReason {
			t.Fatalf("frame %s: card %q closed with %v, want %v", last, card.Id, got, wantReason)
		}
		if pending := dlg.Pending(card.Id) || ix.Pending(card.Id); pending != (wantRefusal != 0) {
			t.Fatalf("frame %s: card %q pending=%t, refusal=%v", last, card.Id, pending, tc.Refusal)
		}
	}
	opened := 0
	for _, ev := range up.snapshot() {
		if ev.GetInteractionOpened() != nil {
			opened++
		}
	}
	if opened != wantOpened {
		t.Fatalf("frame %s: opened %d cards, want %d: %v", last, opened, wantOpened, up.snapshot())
	}
	if wantRefusal == 0 {
		reconnected := &fakeUplink{}
		ix.SetUplink(ctx, reconnected)
		dlg.SetUplink(ctx, reconnected)
		dlg.scan(ctx)
		for _, ev := range reconnected.snapshot() {
			if ev.GetInteractionOpened() != nil {
				t.Fatalf("frame %s: reconnect revived a card: %v", last, ev)
			}
		}
	}
}

func assertReplayCard(t *testing.T, card *pb.Interaction, initial *screen.Dialog, want replayCard) {
	t.Helper()
	var got replayCard
	if p := card.GetPermission(); p != nil {
		got.Tool, got.Input = p.GetToolName(), p.GetInput()
		got.Destructive, got.RejectText = p.GetDestructive(), p.GetAllowRejectMessage()
		if initial != nil {
			for _, row := range initial.Options {
				got.Choices = append(got.Choices, row.Label)
			}
		}
	}
	for _, q := range card.GetQuestion().GetQuestions() {
		r := replayQuestion{Text: q.GetQuestion(), Multi: q.GetMultiSelect()}
		for _, o := range q.GetOptions() {
			r.Labels = append(r.Labels, o.GetLabel())
			r.Previews = append(r.Previews, o.GetPreview())
		}
		if slices.Equal(r.Previews, make([]string, len(r.Labels))) {
			r.Previews = nil
		}
		got.Questions = append(got.Questions, r)
	}
	if !reflect.DeepEqual(got, want) || (card == nil) != (want.Tool == "" && len(want.Questions) == 0) {
		t.Fatalf("card fields = %+v, want %+v (card=%v)", got, want, card)
	}
}
