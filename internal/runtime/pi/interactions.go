package pi

import (
	"context"
	"fmt"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// Pi forwards extension dialogs to the client as `extension_ui_request`
// records. Four methods block the extension until answered (select, confirm,
// input, editor); the rest are fire-and-forget notifications.
//
// Two consequences drive the mapping here:
//   - A dialog may appear at any time, including during session startup, so
//     every dialog is turn-independent (SurvivesTurnEnd) and stays open past a
//     TurnEnded event.
//   - An unanswered dialog never produces a command response. Bonfire shows the
//     card and lets the user answer; it never auto-cancels (decision A-Pi-3).

// extensionUI maps one extension_ui_request record.
func (r *Runner) extensionUI(rec record) {
	method := rec.str("method")
	nativeID := rec.str("id")
	switch method {
	case "select", "confirm", "input", "editor":
		r.openDialog(rec, method, nativeID)
	case "notify":
		isErr := rec.str("notifyType") == "error"
		r.emit(func(m runtime.EventMeta) runtime.Event {
			return runtime.NoticeEvent{EventMeta: m, NoticeKind: "extension", Text: rec.str("message"), IsError: isErr}
		})
	default:
		// setStatus / setWidget / setTitle / set_editor_text: terminal chrome
		// with no conversation content (see knownNoise).
		r.emitRawNoise("pi:"+method, nil)
	}
}

// openDialog publishes one dialog request as an InteractionDialog card.
func (r *Runner) openDialog(rec record, method, nativeID string) {
	dialog := runtime.DialogReq{DialogKind: method, Header: rec.str("title")}
	switch method {
	case "confirm":
		dialog.Question = rec.str("message")
		dialog.Options = []runtime.DialogOption{
			{Key: "confirm", Label: "Confirm"},
			{Key: "cancel", Label: "Cancel"},
		}
	case "select":
		for _, opt := range rec.strings("options") {
			dialog.Options = append(dialog.Options, runtime.DialogOption{Key: opt, Label: opt})
		}
	case "input":
		dialog.Placeholder = rec.str("placeholder")
		dialog.Options = []runtime.DialogOption{
			{Key: "submit", Label: "Submit"},
			{Key: "cancel", Label: "Cancel"},
		}
	case "editor":
		dialog.Prefill = rec.str("prefill")
		dialog.Options = []runtime.DialogOption{
			{Key: "submit", Label: "Submit"},
			{Key: "cancel", Label: "Cancel"},
		}
	}

	sessionID := r.Ref().SessionID()
	ix := &openInteraction{
		id:       runtime.InteractionID(sessionID, r.holderID, nativeID),
		nativeID: nativeID,
		kind:     method,
		dialog:   dialog,
	}

	var expires *time.Time
	if ms, ok := rec.num("timeout"); ok && ms > 0 {
		t := r.host.Now().Add(time.Duration(ms) * time.Millisecond)
		expires = &t
	}

	r.mu.Lock()
	if _, exists := r.interactions[ix.id]; !exists {
		r.ixOrder = append(r.ixOrder, ix.id)
	}
	r.interactions[ix.id] = ix
	r.mu.Unlock()

	r.emit(func(m runtime.EventMeta) runtime.Event {
		return runtime.InteractionOpenedEvent{
			EventMeta:       m,
			ID:              ix.id,
			NativeRequestID: nativeID,
			Kind:            runtime.InteractionDialog,
			Title:           dialog.Header,
			ExpiresAt:       expires,
			SurvivesTurnEnd: true,
			Dialog:          &dialog,
		}
	})
}

// Respond answers an open interaction and emits its close event.
func (r *Runner) Respond(ctx context.Context, interactionID string, res runtime.Resolution) error {
	if res.Kind != runtime.InteractionDialog {
		return fmt.Errorf("pi: interaction kind %q: %w", res.Kind, runtime.ErrUnsupported)
	}
	r.mu.Lock()
	ix := r.interactions[interactionID]
	if ix == nil {
		r.mu.Unlock()
		return runtime.ErrInteractionExpired
	}
	delete(r.interactions, interactionID)
	for i, id := range r.ixOrder {
		if id == interactionID {
			r.ixOrder = append(r.ixOrder[:i], r.ixOrder[i+1:]...)
			break
		}
	}
	r.mu.Unlock()

	payload, err := dialogResponse(ix, res.Dialog)
	if err != nil {
		// Put the card back: the answer never left Bonfire.
		r.mu.Lock()
		r.interactions[interactionID] = ix
		r.ixOrder = append(r.ixOrder, interactionID)
		r.mu.Unlock()
		return err
	}
	if err := r.writeRaw(ctx, payload); err != nil {
		return err
	}
	r.emit(func(m runtime.EventMeta) runtime.Event {
		return runtime.InteractionClosedEvent{EventMeta: m, ID: interactionID, Reason: runtime.IxResolved}
	})
	return nil
}

// dialogResponse renders the extension_ui_response record for one answer.
func dialogResponse(ix *openInteraction, decision *runtime.DialogDecision) ([]byte, error) {
	if decision == nil {
		return nil, fmt.Errorf("pi: dialog answer missing: %w", runtime.ErrInvalidOption)
	}
	body := map[string]any{
		"type": evtExtensionUIResp,
		"id":   ix.nativeID,
	}
	if decision.Cancelled {
		body["cancelled"] = true
		return marshalLine(body)
	}
	switch ix.kind {
	case "confirm":
		confirmed := false
		switch {
		case decision.Confirmed != nil:
			confirmed = *decision.Confirmed
		case decision.OptionKey == "confirm":
			confirmed = true
		}
		body["confirmed"] = confirmed
	case "select":
		value := decision.Text
		if value == "" {
			value = decision.OptionKey
		}
		if value == "" {
			return nil, fmt.Errorf("pi: select needs an option: %w", runtime.ErrInvalidOption)
		}
		body["value"] = value
	case "input", "editor":
		body["value"] = decision.Text
	default:
		return nil, fmt.Errorf("pi: dialog kind %q: %w", ix.kind, runtime.ErrUnsupported)
	}
	return marshalLine(body)
}

// writeRaw writes one pre-encoded protocol record.
func (r *Runner) writeRaw(ctx context.Context, payload []byte) error {
	r.writeMu.Lock()
	err := r.tr.Write(ctx, payload)
	r.writeMu.Unlock()
	if err != nil && r.isClosed() {
		return runtime.ErrSessionClosed
	}
	return err
}

// closeInteractions closes every open card with reason.
func (r *Runner) closeInteractions(reason runtime.InteractionCloseReason) {
	r.mu.Lock()
	ids := make([]string, 0, len(r.ixOrder))
	for _, id := range r.ixOrder {
		ids = append(ids, id)
	}
	r.interactions = map[string]*openInteraction{}
	r.ixOrder = nil
	r.mu.Unlock()
	for _, id := range ids {
		r.emit(func(m runtime.EventMeta) runtime.Event {
			return runtime.InteractionClosedEvent{EventMeta: m, ID: id, Reason: reason}
		})
	}
}

// marshalLine encodes one protocol record with a trailing newline.
func marshalLine(v any) ([]byte, error) {
	b, err := jsonMarshal(v)
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}
