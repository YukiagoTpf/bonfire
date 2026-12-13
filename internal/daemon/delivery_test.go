package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/agent/agy"
	"github.com/YukiagoTpf/bonfire/internal/agent/claude"
	"github.com/YukiagoTpf/bonfire/internal/agent/codex"
	"github.com/YukiagoTpf/bonfire/internal/agent/pi"
	"github.com/YukiagoTpf/bonfire/internal/host/herdr"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// The identity is fixed. Screens and transcript records go through the
// same adapters as a running pane, including Pi's branch-aware reader.
type deliveryAdapter struct {
	agent.Adapter
	ident *agent.Identity
}

func (ad deliveryAdapter) Identify(*herdr.Pane, *herdr.ProcessInfo) (*agent.Identity, error) {
	return ad.ident, nil
}

func (ad deliveryAdapter) TranscriptPrompt(s string) string {
	if display, ok := ad.Adapter.(interface{ TranscriptPrompt(string) string }); ok {
		return display.TranscriptPrompt(s)
	}
	return s
}

type deliveryHost struct {
	*fakeHost
	reads   atomic.Int32
	readErr error
}

func (h *deliveryHost) Read(ctx context.Context, req herdr.ReadRequest) (*herdr.ReadResult, error) {
	h.reads.Add(1)
	if h.readErr != nil {
		return nil, h.readErr
	}
	return h.fakeHost.Read(ctx, req)
}

const deliveryPane = "w1:p1"
const deliveryText = "reply with the word done"

type deliveryRig struct {
	*Actions
	host                     *deliveryHost
	ref                      *pb.SessionRef
	path, idle, draft, panel string
	records                  int
}

func newDeliveryRig(t *testing.T, kind string) *deliveryRig {
	t.Helper()
	r := &deliveryRig{host: &deliveryHost{fakeHost: newFakeHost()}, path: filepath.Join(t.TempDir(), "session.jsonl")}
	var parser agent.Adapter
	panel := "dialog_permission"
	switch kind {
	case "claude":
		parser = &claude.Adapter{}
	case "codex":
		parser, panel = &codex.Adapter{}, "deliver_command_center"
	case "pi":
		parser, panel = &pi.Adapter{}, "dialog_select"
	case "agy":
		parser, panel = &agy.Adapter{}, "model-overlay"
	}
	read := func(name string) string {
		t.Helper()
		base := filepath.Join("..", "agent", kind, "testdata")
		path := filepath.Join(base, "screens", name+".ansi.txt")
		if kind == "agy" && name == "model-overlay" {
			path = filepath.Join(base, name+".ansi")
		}
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	r.idle, r.draft, r.panel = read("deliver_working_empty"), read("deliver_oneline"), read(panel)
	if st := parser.ParseScreen(r.draft); st.Draft != deliveryText || !st.InputVisible || st.Dialog != nil {
		t.Fatalf("recorded %s draft = %q", kind, st.Draft)
	}
	base := deliveryAdapter{parser, &agent.Identity{SessionID: "one", PID: 42, Transcript: r.path}}
	var ad agent.Adapter = base
	switch p := parser.(type) {
	case *claude.Adapter:
		ad = struct {
			deliveryAdapter
			agent.PastedImages
			agent.PromptRestorer
		}{base, p, p}
	case *codex.Adapter:
		ad = struct {
			deliveryAdapter
			agent.PastedImages
		}{base, p}
	}
	r.ref = &pb.SessionRef{EnvId: "native", SessionId: kind + ":one"}
	r.host.snap.Panes = []herdr.Pane{{PaneID: deliveryPane, Agent: kind, AgentStatus: herdr.StatusIdle}}
	r.host.procs[deliveryPane] = &herdr.ProcessInfo{}
	r.host.setScreen(deliveryPane, r.idle)
	if err := os.WriteFile(r.path, []byte("{}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	env := NewEnv("native", r.host, []agent.Adapter{ad}, nil)
	r.Actions = NewActions(env, &Config{}, []agent.Adapter{ad}, t.TempDir(), "", nil)
	env.reconcile(t.Context())
	return r
}

func (r *deliveryRig) record(t *testing.T, text string, at time.Time) {
	t.Helper()
	stamp := at.UTC().Format(time.RFC3339Nano)
	quoted, err := json.Marshal(text)
	if err != nil {
		t.Fatal(err)
	}
	var record string
	switch strings.Split(r.ref.SessionId, ":")[0] {
	case "claude":
		record = fmt.Sprintf(`{"type":"user","timestamp":%q,"message":{"role":"user","content":%s}}`, stamp, quoted)
	case "codex":
		record = fmt.Sprintf(`{"type":"event_msg","timestamp":%q,"payload":{"type":"item_completed","item":{"type":"UserMessage","content":[{"type":"text","text":%s}]}}}`, stamp, quoted)
	case "pi":
		record = fmt.Sprintf(`{"type":"message","id":"u%d","parentId":"u%d","timestamp":%q,"message":{"role":"user","content":%s}}`, r.records+1, r.records, stamp, quoted)
	case "agy":
		record = fmt.Sprintf(`{"type":"USER_INPUT","created_at":%q,"content":%s}`, stamp, quoted)
	}
	f, err := os.OpenFile(r.path, os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := fmt.Fprintln(f, record); err != nil {
		t.Fatal(err)
	}
	r.records++
}

func assertDelivery(t *testing.T, res *pb.SendResult, err error, want pb.Refusal) {
	t.Helper()
	if want == pb.Refusal_REFUSAL_UNSPECIFIED {
		if err != nil || res.GetDelivery() != pb.Delivery_DELIVERY_YES {
			t.Fatalf("send = %v, %v", res, err)
		}
		return
	}
	var pe *protocol.Error
	if res != nil || !errors.As(err, &pe) || pe.Code() != protocol.CodeRefused || pe.Msg.GetRefusal().GetRefusal() != want ||
		!pe.Msg.GetInFlight() || pe.Msg.GetRefusal().GetDelivery() != pb.Delivery_DELIVERY_UNKNOWN {
		t.Fatalf("send = %v, %v; want in-flight UNKNOWN/%v", res, err, want)
	}
	if want == pb.Refusal_REFUSAL_NOT_SUBMITTED && pe.Msg.GetRefusal().GetDraft() != deliveryText {
		t.Errorf("returned draft %q", pe.Msg.GetRefusal().GetDraft())
	}
}

func TestTerminalDelivery(t *testing.T) {
	for _, kind := range []string{"claude", "codex", "pi", "agy"} {
		for _, tc := range []struct {
			name    string
			extra   int
			refusal pb.Refusal
		}{
			{"empty", 0, 0}, {"transcript", 0, 0}, {"working", 0, 0}, {"extra", 1, 0}, {"slow", 0, 0},
			{"stuck", 1, pb.Refusal_REFUSAL_NOT_SUBMITTED}, {"already working", 1, pb.Refusal_REFUSAL_NOT_SUBMITTED},
			{"panel", 0, pb.Refusal_REFUSAL_NOT_CONFIRMED}, {"read failed", 0, pb.Refusal_REFUSAL_NOT_CONFIRMED},
			{"interrupt", 0, pb.Refusal_REFUSAL_NOT_SUBMITTED},
		} {
			t.Run(kind+"/"+tc.name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					r := newDeliveryRig(t, kind)
					ctx := t.Context()
					setStatus := func(s string) { r.host.setStatus(deliveryPane, s); r.env.reconcile(ctx) }
					if tc.name == "already working" {
						setStatus(herdr.StatusWorking)
					}
					// A previous identical record, including one from the same
					// millisecond, is never evidence for a fresh send.
					r.record(t, deliveryText, time.Now())
					r.host.onPrompt = func(pane, text string) {
						r.host.setScreen(pane, r.draft)
						switch tc.name {
						case "empty":
							r.host.setScreen(pane, r.idle)
						case "transcript":
							time.AfterFunc(time.Second, func() { r.record(t, text, time.Now()) })
						case "working":
							time.AfterFunc(time.Second, func() { setStatus(herdr.StatusWorking) })
						case "slow":
							time.AfterFunc(time.Second, func() { r.host.setScreen(pane, r.idle) })
						case "panel":
							r.host.setScreen(pane, r.panel)
						case "read failed":
							r.host.readErr = errors.New("pane unavailable")
						case "interrupt":
							time.AfterFunc(time.Second, func() {
								if err := r.Interrupt(ctx, &pb.Interrupt{Session: r.ref}); err != nil {
									t.Error(err)
								}
							})
						}
					}
					r.host.onKeys = func(pane string, keys []string) {
						if tc.name == "extra" && slices.Equal(keys, []string{"enter"}) {
							r.host.setScreen(pane, r.idle)
						}
					}
					msg := &pb.SendMessage{Session: r.ref, Text: deliveryText, ClientMsgId: "original"}
					start := time.Now()
					res, err := r.SendMessage(ctx, msg)
					assertDelivery(t, res, err, tc.refusal)
					if r.host.reads.Load() < 2 {
						t.Fatal("send returned before checking delivery")
					}
					if took := time.Since(start); took > 5*time.Second || (tc.name == "slow" || tc.name == "transcript" || tc.name == "working") && took < time.Second {
						t.Fatalf("send returned after %v", took)
					}
					got := r.host.sentLog()
					if n := countPrefix(got, "keys "+deliveryPane+" enter"); n != tc.extra {
						t.Fatalf("extra Enters = %d, log %v", n, got)
					}
					writes := 1 + tc.extra
					if tc.name == "interrupt" {
						writes++
					}
					if len(got) != writes {
						t.Fatalf("unexpected writes %v", got)
					}
					res, err = r.SendMessage(ctx, msg)
					assertDelivery(t, res, err, tc.refusal)
					if !slices.Equal(r.host.sentLog(), got) {
						t.Fatal("same request wrote again")
					}
				})
			})
		}
	}
}

func TestTerminalRetry(t *testing.T) {
	for _, kind := range []string{"claude", "codex", "pi", "agy"} {
		for _, state := range []string{"transcript", "draft", "gone", "working", "forgotten", "expired", "other draft", "panel"} {
			t.Run(kind+"/"+state, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					r := newDeliveryRig(t, kind)
					ctx := t.Context()
					if state == "forgotten" || state == "expired" {
						at := time.Now().Add(-9 * time.Minute)
						if state == "expired" {
							at = time.Now().Add(-11 * time.Minute)
						}
						r.record(t, deliveryText, at)
					} else {
						r.record(t, deliveryText, time.Now()) // before the original write
						r.host.onPrompt = func(pane, text string) { r.host.setScreen(pane, r.draft) }
						res, err := r.SendMessage(ctx, &pb.SendMessage{Session: r.ref, Text: deliveryText, ClientMsgId: "original"})
						assertDelivery(t, res, err, pb.Refusal_REFUSAL_NOT_SUBMITTED)
					}
					switch state {
					case "transcript":
						r.record(t, deliveryText, time.Now())
					case "working":
						r.host.setStatus(deliveryPane, herdr.StatusWorking)
						r.env.reconcile(ctx)
						fallthrough
					case "gone":
						r.host.setScreen(deliveryPane, r.idle)
					case "other draft":
						r.host.setScreen(deliveryPane, strings.Replace(r.draft, deliveryText, "someone else's draft", 1))
					case "panel":
						r.host.setScreen(deliveryPane, r.panel)
					}
					before, reads := len(r.host.sentLog()), r.host.reads.Load()
					r.host.onPrompt = func(pane, text string) { r.host.setScreen(pane, r.idle) }
					r.host.onKeys = func(pane string, keys []string) { r.host.setScreen(pane, r.idle) }
					res, err := r.SendMessage(ctx, &pb.SendMessage{Session: r.ref, Text: deliveryText, ClientMsgId: "retry", RetryOf: "original"})
					var want []string
					switch state {
					case "other draft", "panel":
						reason := pb.Refusal_REFUSAL_INPUT_DRAFT
						if state == "panel" {
							reason = pb.Refusal_REFUSAL_DIALOG_OPEN
						}
						if refusalOf(err) != reason {
							t.Fatalf("refusal %v, want %v", err, reason)
						}
					default:
						assertDelivery(t, res, err, 0)
					}
					switch state {
					case "draft":
						want = []string{"keys " + deliveryPane + " enter"}
					case "gone", "expired":
						want = []string{"prompt " + deliveryPane + " " + deliveryText}
					}
					if got := r.host.sentLog()[before:]; !slices.Equal(got, want) {
						t.Fatalf("retry wrote %v, want %v", got, want)
					}
					if len(want) > 0 && r.host.reads.Load()-reads < 2 {
						t.Fatal("retry returned before checking its write")
					}
				})
			})
		}
	}
}

func TestDeliveryTranscriptIDs(t *testing.T) {
	for _, kind := range []string{"claude", "codex", "pi", "agy"} {
		t.Run(kind, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newDeliveryRig(t, kind)
				ctx := t.Context()
				up := &fakeUplink{}
				s := r.env.sessions[r.ref.SessionId]
				s.tr = s.adapter.OpenTranscript(r.path, "", "")
				r.record(t, deliveryText, time.Now())
				r.host.onPrompt = func(pane, text string) { r.record(t, text, time.Now()) }
				// After a forgotten request the box is empty and idle. Use
				// another text so that the fallback does not find a match.
				msg := &pb.SendMessage{Session: r.ref, Text: "first retry", RetryOf: "lost", ClientMsgId: "new"}
				for _, m := range []*pb.SendMessage{msg, {Session: r.ref, Text: deliveryText, ClientMsgId: "two"}, {Session: r.ref, Text: deliveryText, ClientMsgId: "three"}} {
					res, err := r.SendMessage(ctx, m)
					assertDelivery(t, res, err, 0)
				}
				r.record(t, deliveryText, time.Now()) // typed on the computer
				for range 2 {
					s.tr = s.adapter.OpenTranscript(r.path, "", "")
					s.prevCursor = ""
					up.evs = nil
					r.env.tail(ctx, up, s)
					var ids []string
					for _, ev := range up.snapshot() {
						for _, it := range ev.GetItemsReport().GetItems() {
							if it.Kind == pb.ItemKind_ITEM_KIND_TEXT && it.Role == pb.Role_ROLE_USER {
								ids = append(ids, it.ClientMsgId)
							}
						}
					}
					if want := []string{"", "lost", "two", "three", ""}; !slices.Equal(ids, want) {
						t.Fatalf("reported ids %q, want %q", ids, want)
					}
				}
			})
		})
	}
}

func TestDeliveryAsyncAnswer(t *testing.T) {
	for _, recorded := range []bool{false, true} {
		t.Run(fmt.Sprint("recorded=", recorded), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newDeliveryRig(t, "codex")
				reply := (&codex.Adapter{}).AnswerMessage([]agent.AsyncQuestion{{ID: "q1", Title: "Which color?"}}, map[string]string{"q1": "blue"})
				r.host.onPrompt = func(pane, text string) {
					r.host.setScreen(pane, strings.Replace(r.draft, deliveryText, text, 1))
					if recorded {
						time.AfterFunc(time.Second, func() { r.record(t, text, time.Now()) })
					}
				}
				start := time.Now()
				err := r.sendAnswer(t.Context(), r.ref.SessionId, reply)
				if recorded {
					if err != nil || time.Since(start) < time.Second || len(r.host.sentLog()) != 1 {
						t.Fatalf("recorded reply: %v after %s, writes %v", err, time.Since(start), r.host.sentLog())
					}
				} else if refusalOf(err) != pb.Refusal_REFUSAL_NOT_SUBMITTED || countPrefix(r.host.sentLog(), "keys "+deliveryPane+" enter") != 1 {
					t.Fatalf("stuck answer: %v, writes %v", err, r.host.sentLog())
				}
			})
		})
	}
}

func TestUnsubmittedDraftIsNotRestored(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newDeliveryRig(t, "claude")
		send := func(id, text string) (*pb.SendResult, error) {
			return r.SendMessage(t.Context(), &pb.SendMessage{Session: r.ref, Text: text, ClientMsgId: id})
		}
		res, err := send("delivered", deliveryText)
		assertDelivery(t, res, err, 0)
		r.host.onPrompt = func(pane, text string) { r.host.setScreen(pane, r.draft) }
		res, err = send("stuck", deliveryText)
		assertDelivery(t, res, err, pb.Refusal_REFUSAL_NOT_SUBMITTED)
		writes := r.host.sentLog()
		if _, err = send("different", "another message"); refusalOf(err) != pb.Refusal_REFUSAL_INPUT_DRAFT || !slices.Equal(writes, r.host.sentLog()) {
			t.Fatalf("stuck draft confused with an earlier submission: %v, writes %v", err, r.host.sentLog())
		}
	})
}

func TestDeliveryDiscoversNewTranscript(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newDeliveryRig(t, "agy")
		s := r.env.sessions[r.ref.SessionId]
		live := s.ident
		live.Transcript = ""
		cached := *live
		s.ident = &cached
		r.host.onPrompt = func(pane, text string) {
			r.host.setScreen(pane, r.draft)
			// The first turn creates the file before herdr's next snapshot.
			live.Transcript = r.path
			r.record(t, text, time.Now())
		}
		start := time.Now()
		res, err := r.SendMessage(t.Context(), &pb.SendMessage{Session: r.ref, Text: deliveryText, ClientMsgId: "first"})
		assertDelivery(t, res, err, 0)
		if time.Since(start) == 0 || len(r.host.sentLog()) != 1 {
			t.Fatalf("first turn: %v after %s, writes %v", res, time.Since(start), r.host.sentLog())
		}
	})
}

func TestRecordedDeliveryBoxes(t *testing.T) {
	const wrapped = "please check the build in /home/me/project and reply with the word done only after the tests finish"
	for _, kind := range []string{"claude", "codex", "pi", "agy"} {
		for _, name := range []string{"wrapped", "queued", "pasted"} {
			if name == "pasted" && kind != "claude" {
				continue
			}
			t.Run(kind+"/"+name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					r := newDeliveryRig(t, kind)
					b, err := os.ReadFile(filepath.Join("..", "agent", kind, "testdata", "screens", "deliver_"+name+".ansi.txt"))
					if err != nil {
						t.Fatal(err)
					}
					msg := wrapped
					if name == "pasted" {
						msg = strings.Repeat("line\n", 12) + "end"
					}
					r.host.onPrompt = func(pane, text string) { r.host.setScreen(pane, string(b)) }
					r.host.onKeys = func(pane string, keys []string) { r.host.setScreen(pane, r.idle) }
					want, extra := pb.Refusal_REFUSAL_UNSPECIFIED, 1
					if name == "queued" {
						extra = 0
					}
					if kind == "agy" && name == "wrapped" {
						want, extra = pb.Refusal_REFUSAL_NOT_CONFIRMED, 0
					}
					res, err := r.SendMessage(t.Context(), &pb.SendMessage{Session: r.ref, Text: msg, ClientMsgId: "m"})
					assertDelivery(t, res, err, want)
					if r.host.reads.Load() < 2 || countPrefix(r.host.sentLog(), "keys "+deliveryPane+" enter") != extra {
						t.Fatalf("screen reads %d, writes %v", r.host.reads.Load(), r.host.sentLog())
					}
				})
			})
		}
	}
}

func TestDeliveryImageOnly(t *testing.T) {
	for _, kind := range []string{"claude", "codex"} {
		t.Run(kind, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newDeliveryRig(t, kind)
				r.env.files = NewFiles(t.TempDir())
				msg := &pb.SendMessage{Session: r.ref, ClientMsgId: "images"}
				for _, b := range []byte{'a', 'b'} {
					data := []byte{b}
					img := &pb.Attachment{BlobId: agent.BlobID(data), Name: string(b) + ".png", Mime: "image/png", Size: 1}
					if _, err := r.env.files.Put(&pb.PutFile{Session: r.ref, File: img, Data: data, Last: true}); err != nil {
						t.Fatal(err)
					}
					msg.Attachments = append(msg.Attachments, img)
				}
				draft := strings.Replace(r.draft, deliveryText, "[Image #1] [Image #2]", 1)
				r.host.onInput = func(pane, text string) { r.host.setScreen(pane, draft) }
				r.host.onKeys = func(pane string, keys []string) {
					if len(r.host.sentLog()) != 3 {
						return
					}
					time.AfterFunc(500*time.Millisecond, func() {
						stamp := time.Now().UTC().Format(time.RFC3339Nano)
						lines := fmt.Sprintf(`{"type":"user","timestamp":%q,"message":{"role":"user","content":[{"type":"image","source":{"media_type":"image/png","data":"YQ=="}},{"type":"image","source":{"media_type":"image/png","data":"Yg=="}}]}}`, stamp)
						if kind == "codex" {
							lines = fmt.Sprintf(`{"type":"response_item","timestamp":%q,"payload":{"type":"message","role":"user","content":[{"type":"input_image","image_url":"data:image/png;base64,YQ=="},{"type":"input_image","image_url":"data:image/png;base64,Yg=="}]}}`+"\n"+`{"type":"event_msg","timestamp":%q,"payload":{"type":"item_completed","item":{"type":"UserMessage","content":[{"type":"local_image"},{"type":"local_image"},{"type":"text","text":"[Image #1] [Image #2]"}]}}}`, stamp, stamp)
						}
						f, err := os.OpenFile(r.path, os.O_APPEND|os.O_WRONLY, 0600)
						if err != nil {
							t.Error(err)
							return
						}
						defer f.Close()
						if _, err := fmt.Fprintln(f, lines); err != nil {
							t.Error(err)
						}
					})
				}
				res, err := r.SendMessage(t.Context(), msg)
				assertDelivery(t, res, err, 0)
				page, err := r.SourceItems(&pb.SourceItemsRequest{Session: r.ref})
				if err != nil {
					t.Fatal(err)
				}
				writes := r.host.sentLog()
				time.Sleep(3 * time.Second) // expose any key sent after the reply
				if len(page.Items) < 2 || page.Items[0].ClientMsgId != "images" || len(writes) != 3 || !slices.Equal(writes, r.host.sentLog()) {
					t.Fatalf("items %v, writes %v", page.Items, r.host.sentLog())
				}
			})
		})
	}
}
