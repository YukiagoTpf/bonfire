package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/host/herdr"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

const unrecognizedScreen = "an unfamiliar terminal screen"

type blockedPromptHost struct{ *deliveryHost }

func (blockedPromptHost) AgentPrompt(context.Context, string, string) (*herdr.Agent, error) {
	return nil, &herdr.Error{Code: "agent_blocked"}
}

func assertDialogRefusal(t *testing.T, res *pb.SendResult, err error, unrecognized bool) {
	t.Helper()
	var pe *protocol.Error
	if res != nil || !errors.As(err, &pe) || pe.Code() != protocol.CodeRefused || pe.Msg.GetInFlight() ||
		pe.Msg.GetRefusal().GetRefusal() != pb.Refusal_REFUSAL_DIALOG_OPEN ||
		pe.Msg.GetRefusal().GetDelivery() != pb.Delivery_DELIVERY_NONE ||
		pe.Msg.GetRefusal().GetScreenUnrecognized() != unrecognized {
		t.Fatalf("send = %v, %v; want NONE/dialog_open with screen_unrecognized=%v", res, err, unrecognized)
	}
}

func TestSendAnywayUnrecognizedScreen(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newDeliveryRig(t, "agy")
		var log bytes.Buffer
		r.log = slog.New(slog.NewJSONHandler(&log, nil))
		wide := strings.Repeat("界", 160)
		want := []string{"three", "four", "five", "six", "seven", "eight", wide, "last"}
		ansi := "one\ntwo\nthree\nfour\nfive\nsix\nseven\neight\n" + wide + "end\n\n\x1b[32mlast\x1b[0m\n   \n"
		r.host.setScreen(deliveryPane, ansi)
		msg := &pb.SendMessage{Session: r.ref, Text: deliveryText, ClientMsgId: "original"}
		for range 2 {
			res, err := r.SendMessage(t.Context(), msg)
			assertDialogRefusal(t, res, err, true)
		}
		if got := r.host.sentLog(); len(got) != 0 {
			t.Fatalf("refusal typed %v", got)
		}
		if got := bytes.Count(log.Bytes(), []byte("\n")); got != 1 {
			t.Fatalf("logged %d times: %s", got, &log)
		}
		assertScreenLog := func(line []byte, message string) {
			t.Helper()
			var event struct {
				Msg, Agent, Pane string
				Rows             []string
			}
			if err := json.Unmarshal(line, &event); err != nil {
				t.Fatal(err)
			}
			if event.Msg != message || event.Agent != "agy" || event.Pane != deliveryPane || !slices.Equal(event.Rows, want) {
				t.Fatalf("screen log = %s", line)
			}
		}
		assertScreenLog(log.Bytes(), "terminal screen unrecognized")
		r.host.setScreen(deliveryPane, unrecognizedScreen)
		res, err := r.SendMessage(t.Context(), msg)
		assertDialogRefusal(t, res, err, true)
		r.host.setScreen(deliveryPane, ansi)
		res, err = r.SendMessage(t.Context(), msg)
		assertDialogRefusal(t, res, err, true)
		if got := bytes.Count(log.Bytes(), []byte("\n")); got != 2 {
			t.Fatalf("repeated screen logged again: %s", &log)
		}
		time.Sleep(time.Minute)
		res, err = r.SendMessage(t.Context(), msg)
		assertDialogRefusal(t, res, err, true)
		if got := bytes.Count(log.Bytes(), []byte("\n")); got != 3 {
			t.Fatalf("screen was not logged again after a minute: %s", &log)
		}

		r.host.onPrompt = func(_, text string) { r.record(t, text, time.Now()) }
		msg.SendAnyway = true
		res, err = r.SendMessage(t.Context(), msg)
		assertDelivery(t, res, err, 0)
		if got := r.host.sentLog(); !slices.Equal(got, []string{"prompt " + deliveryPane + " " + deliveryText}) {
			t.Fatalf("send wrote %v", got)
		}
		lines := bytes.Split(bytes.TrimSpace(log.Bytes()), []byte("\n"))
		if len(lines) != 4 {
			t.Fatalf("log after sending: %s", &log)
		}
		assertScreenLog(lines[3], "sending anyway")
	})
}

func TestSendAnywayGateAndDelivery(t *testing.T) {
	for _, tc := range []struct {
		name string
		want pb.Refusal
	}{
		{"recognized dialog", pb.Refusal_REFUSAL_DIALOG_OPEN},
		{"blocked", pb.Refusal_REFUSAL_DIALOG_OPEN},
		{"blocked at prompt", pb.Refusal_REFUSAL_DIALOG_OPEN},
		{"recognized draft", pb.Refusal_REFUSAL_INPUT_DRAFT},
		{"recognized empty", 0},
		{"starts working", 0},
		{"screen alone does not confirm", pb.Refusal_REFUSAL_NOT_CONFIRMED},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newDeliveryRig(t, "agy")
				r.host.setScreen(deliveryPane, unrecognizedScreen)
				switch tc.name {
				case "recognized dialog":
					b, err := os.ReadFile(filepath.Join("..", "agent", "agy", "testdata", "trust.ansi"))
					if err != nil {
						t.Fatal(err)
					}
					r.host.setScreen(deliveryPane, string(b))
				case "blocked":
					r.host.setStatus(deliveryPane, herdr.StatusBlocked)
				case "blocked at prompt":
					r.env.host = blockedPromptHost{r.host}
				case "recognized draft":
					r.host.setScreen(deliveryPane, r.draft)
				case "recognized empty":
					r.host.setScreen(deliveryPane, r.idle)
				case "starts working":
					r.host.onPrompt = func(pane, _ string) { r.host.setStatus(pane, herdr.StatusWorking) }
				case "screen alone does not confirm":
					r.host.onPrompt = func(pane, _ string) { r.host.setScreen(pane, r.idle) }
				}
				res, err := r.SendMessage(t.Context(), &pb.SendMessage{Session: r.ref, Text: deliveryText, SendAnyway: true})
				var wantWrites []string
				switch tc.want {
				case pb.Refusal_REFUSAL_DIALOG_OPEN:
					assertDialogRefusal(t, res, err, false)
				case pb.Refusal_REFUSAL_INPUT_DRAFT:
					if refusalOf(err) != tc.want {
						t.Fatalf("send = %v, %v; want input_draft", res, err)
					}
				default:
					assertDelivery(t, res, err, tc.want)
					wantWrites = []string{"prompt " + deliveryPane + " " + deliveryText}
				}
				if got := r.host.sentLog(); !slices.Equal(got, wantWrites) {
					t.Fatalf("send wrote %v, want %v", got, wantWrites)
				}
			})
		})
	}
}

func TestSendAnywayPendingCard(t *testing.T) {
	for _, source := range []string{"screen", "hook", "form awaiting card", "async question", "other session"} {
		t.Run(source, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newDeliveryRig(t, "agy")
				s := &stack{ix: NewInteractions(r.env, nil, nil)}
				s.dialogs = NewScreenDialogs(r.env, s.ix, r.Actions, nil)
				s.asks = NewAskCards(r.env, r.Actions, nil)
				r.pendingCard = s.pendingCardForSession
				sid := r.ref.GetSessionId()
				ix := &pb.Interaction{Id: "card", Session: r.ref, State: pb.InteractionState_INTERACTION_STATE_PENDING}
				switch source {
				case "screen":
					s.dialogs.openCard(t.Context(), sid, &screenIx{ix: ix})
				case "hook":
					if _, err := s.ix.openHook(t.Context(), &fakeUplink{}, s.dialogs, ix, nil); err != nil {
						t.Fatal(err)
					}
				case "form awaiting card":
					s.dialogs.session(sid).waiting = "question"
				case "async question":
					as := &askSession{open: make(map[string]*askCard)}
					s.asks.sessions[sid] = as
					s.asks.sync(t.Context(), sid, as, []agent.AsyncQuestion{{ID: "question", Title: "Pick one"}})
				case "other session":
					ix.Session = &pb.SessionRef{EnvId: "native", SessionId: "agy:other"}
					s.dialogs.openCard(t.Context(), ix.Session.SessionId, &screenIx{ix: ix})
				}
				r.host.setStatus(deliveryPane, herdr.StatusDone)
				r.host.setScreen(deliveryPane, unrecognizedScreen)
				r.host.onPrompt = func(_, text string) { r.record(t, text, time.Now()) }
				res, err := r.SendMessage(t.Context(), &pb.SendMessage{Session: r.ref, Text: deliveryText, SendAnyway: true})
				if source == "other session" {
					assertDelivery(t, res, err, 0)
					return
				}
				assertDialogRefusal(t, res, err, false)
				if got := r.host.sentLog(); len(got) != 0 {
					t.Fatalf("send with a pending card wrote %v", got)
				}
			})
		})
	}
}

func TestSendAnywayStopsWhenImagePasteIsBlocked(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newDeliveryRig(t, "claude")
		r.env.files = NewFiles(t.TempDir())
		data := []byte("image")
		img := &pb.Attachment{BlobId: agent.BlobID(data), Name: "example.png", Mime: "image/png", Size: uint64(len(data))}
		if _, err := r.env.files.Put(&pb.PutFile{Session: r.ref, File: img, Data: data, Last: true}); err != nil {
			t.Fatal(err)
		}
		r.host.setScreen(deliveryPane, unrecognizedScreen)
		r.host.onInput = func(pane, _ string) { r.host.setStatus(pane, herdr.StatusBlocked) }
		res, err := r.SendMessage(t.Context(), &pb.SendMessage{Session: r.ref, Attachments: []*pb.Attachment{img}, SendAnyway: true})
		var pe *protocol.Error
		if res != nil || !errors.As(err, &pe) || pe.Code() != protocol.CodeRefused || !pe.Msg.GetInFlight() ||
			pe.Msg.GetRefusal().GetDelivery() != pb.Delivery_DELIVERY_UNKNOWN {
			t.Fatalf("send = %v, %v; want in-flight UNKNOWN", res, err)
		}
		if got := r.host.sentLog(); len(got) != 1 || !strings.HasPrefix(got[0], "input "+deliveryPane+" ") {
			t.Fatalf("send wrote %v, want only the image paste", got)
		}
	})
}

func TestSendAnywayRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newDeliveryRig(t, "agy")
		r.host.onPrompt = func(pane, _ string) { r.host.setScreen(pane, unrecognizedScreen) }
		res, err := r.SendMessage(t.Context(), &pb.SendMessage{Session: r.ref, Text: deliveryText, ClientMsgId: "original"})
		assertDelivery(t, res, err, pb.Refusal_REFUSAL_NOT_CONFIRMED)
		msg := &pb.SendMessage{Session: r.ref, Text: deliveryText, ClientMsgId: "retry", RetryOf: "original"}
		res, err = r.SendMessage(t.Context(), msg)
		assertDialogRefusal(t, res, err, true)
		msg.SendAnyway = true
		r.host.setStatus(deliveryPane, herdr.StatusBlocked)
		res, err = r.SendMessage(t.Context(), msg)
		assertDialogRefusal(t, res, err, false)
		r.host.setStatus(deliveryPane, herdr.StatusIdle)
		if got := r.host.sentLog(); len(got) != 1 {
			t.Fatalf("refused retries wrote %v", got)
		}
		r.host.onPrompt = func(_, text string) { r.record(t, text, time.Now()) }
		res, err = r.SendMessage(t.Context(), msg)
		assertDelivery(t, res, err, 0)
		if got := r.host.sentLog(); len(got) != 2 || got[0] != got[1] {
			t.Fatalf("retry wrote %v", got)
		}
	})
}
