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
		ID:       runtime.InteractionID(sessionID, r.holderID, nativeID),
		NativeID: nativeID,
		Kind:     method,
		Dialog:   dialog,
	}

	var expires *time.Time
	if ms, ok := rec.num("timeout"); ok && ms > 0 {
		t := r.host.Now().Add(time.Duration(ms) * time.Millisecond)
		expires = &t
	}

	ix.ExpiresAt = expires

	r.mu.Lock()
	if _, exists := r.interactions[ix.ID]; !exists {
		r.ixOrder = append(r.ixOrder, ix.ID)
	}
	r.interactions[ix.ID] = ix
	// Before the handshake has a Ref the card id would be computed from an empty
	// session, so hold the announcement until Open finishes.
	ready := r.handshakeDone
	if !ready {
		r.deferredAnnounce = append(r.deferredAnnounce, ix.ID)
	}
	r.mu.Unlock()

	if ready {
		r.announceInteraction(ix, expires)
	}
}

// announceInteraction publishes (or, after Attach, re-publishes) one dialog
// card. The ID is deterministic per (session, holder, native request), so a
// re-announcement maps onto the same card instead of creating a duplicate.
func (r *Runner) announceInteraction(ix *openInteraction, expires *time.Time) {
	if ix == nil {
		return
	}
	dialog := ix.Dialog
	r.emit(func(m runtime.EventMeta) runtime.Event {
		return runtime.InteractionOpenedEvent{
			EventMeta:       m,
			ID:              ix.ID,
			NativeRequestID: ix.NativeID,
			Kind:            runtime.InteractionDialog,
			Title:           dialog.Header,
			ExpiresAt:       expires,
			SurvivesTurnEnd: true,
			Dialog:          &dialog,
		}
	})
}

// Respond answers an open interaction and emits its close event. The card is
// marked resolving before anything is written so a duplicate answer cannot send
// a second response to Pi; if the write fails the mark is cleared so the user can
// retry.
//
// Cancel follows the contract (runtime.Resolution.Cancel): Cancel together with
// any answer or decision is ErrInvalidOption before anything else, with nothing
// written and the card left open; a card closed with Pi's native cancel, however
// the caller asked for it, closes as IxCancelled.
func (r *Runner) Respond(ctx context.Context, interactionID string, res runtime.Resolution) error {
	if err := res.CheckCancel(); err != nil {
		return fmt.Errorf("pi: cancel with an answer: %w", err)
	}
	if res.Kind != runtime.InteractionDialog {
		return fmt.Errorf("pi: interaction kind %q: %w", res.Kind, runtime.ErrUnsupported)
	}
	r.frameMu.Lock()
	r.mu.Lock()
	ix := r.interactions[interactionID]
	if ix == nil || ix.Resolving {
		r.mu.Unlock()
		r.frameMu.Unlock()
		return runtime.ErrInteractionExpired
	}
	ix.Resolving = true
	snapshot := *ix
	r.mu.Unlock()
	r.frameMu.Unlock()

	var payload []byte
	var err error
	cancelled := res.Cancel
	if res.Cancel {
		// The user closed the card without answering: Pi's own cancel, the same
		// for all four dialog kinds (the extension sees undefined/false, as for
		// Esc in the terminal). An empty answer is still an answer, never this.
		payload, err = cancelResponse(snapshot.NativeID)
	} else {
		payload, cancelled, err = dialogResponse(&snapshot, res.Dialog)
	}
	if err == nil {
		err = r.writeRaw(ctx, payload)
	}
	if err != nil {
		r.frameMu.Lock()
		r.mu.Lock()
		if live := r.interactions[interactionID]; live != nil {
			live.Resolving = false
		}
		r.mu.Unlock()
		r.frameMu.Unlock()
		return err
	}

	r.frameMu.Lock()
	r.mu.Lock()
	delete(r.interactions, interactionID)
	for i, id := range r.ixOrder {
		if id == interactionID {
			r.ixOrder = append(r.ixOrder[:i], r.ixOrder[i+1:]...)
			break
		}
	}
	r.mu.Unlock()
	reason := runtime.IxResolved
	if cancelled {
		reason = runtime.IxCancelled
	}
	r.emit(func(m runtime.EventMeta) runtime.Event {
		return runtime.InteractionClosedEvent{EventMeta: m, ID: interactionID, Reason: reason}
	})
	// The answered card must be gone from the checkpoint, or a daemon restart
	// would announce it again.
	r.emitCheckpoint()
	r.frameMu.Unlock()
	return nil
}

// cancelResponse renders Pi's native cancel for one dialog.
func cancelResponse(nativeID string) ([]byte, error) {
	return marshalLine(map[string]any{"type": evtExtensionUIResp, "id": nativeID, "cancelled": true})
}

// dialogResponse renders the extension_ui_response record for one answer, and
// reports whether it is Pi's native cancel (the card then closes as cancelled).
//
// Answers are validated against the card: an unknown option is rejected instead
// of being coerced into the most permissive value, because a Pi extension can
// treat any unexpected value as consent.
func dialogResponse(ix *openInteraction, decision *runtime.DialogDecision) ([]byte, bool, error) {
	if decision == nil {
		return nil, false, fmt.Errorf("pi: dialog answer missing: %w", runtime.ErrInvalidOption)
	}
	if decision.Cancelled || isCancelOption(ix, decision.OptionKey) {
		payload, err := cancelResponse(ix.NativeID)
		return payload, true, err
	}
	body := map[string]any{
		"type": evtExtensionUIResp,
		"id":   ix.NativeID,
	}
	switch ix.Kind {
	case "confirm":
		// An empty answer must never read as consent: either the caller chose the
		// confirm option or it said so explicitly.
		switch {
		case decision.Confirmed != nil:
			body["confirmed"] = *decision.Confirmed
		case decision.OptionKey == "confirm":
			body["confirmed"] = true
		default:
			return nil, false, fmt.Errorf("pi: confirm needs confirmed=true or the confirm option, got %q: %w",
				decision.OptionKey, runtime.ErrInvalidOption)
		}
	case "select":
		value := decision.Text
		if value == "" {
			value = decision.OptionKey
		}
		if !dialogHasOption(ix.Dialog, value) {
			return nil, false, fmt.Errorf("pi: select option %q is not on the card: %w", value, runtime.ErrInvalidOption)
		}
		body["value"] = value
	case "input", "editor":
		switch decision.OptionKey {
		case "", "submit":
			body["value"] = decision.Text
		default:
			return nil, false, fmt.Errorf("pi: %s option %q: %w", ix.Kind, decision.OptionKey, runtime.ErrInvalidOption)
		}
	default:
		return nil, false, fmt.Errorf("pi: dialog kind %q: %w", ix.Kind, runtime.ErrUnsupported)
	}
	payload, err := marshalLine(body)
	return payload, false, err
}

// isCancelOption reports whether key is the card's cancel option. A select card
// whose extension offers an option literally named "cancel" gets that value
// instead: there it is an answer, not a dismissal.
func isCancelOption(ix *openInteraction, key string) bool {
	if key != "cancel" {
		return false
	}
	return ix.Kind != "select" || !dialogHasOption(ix.Dialog, key)
}

// dialogHasOption reports whether value is one of the card's option keys/labels.
func dialogHasOption(req runtime.DialogReq, value string) bool {
	for _, opt := range req.Options {
		if opt.Key == value || opt.Label == value {
			return true
		}
	}
	return false
}

// expiryLoop closes dialogs whose agent-side timeout has passed. Pi resolves such
// a dialog with a default value without telling the client, so the card must be
// retired at the advertised ExpiresAt; this is the agent's own timeout, not a
// guessed turn state. Expiry is measured on the host clock, the same one that
// produced ExpiresAt.
func (r *Runner) expiryLoop() {
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-r.readDone:
			return
		case <-ticker.C:
			r.mu.Lock()
			ready := r.handshakeDone
			r.mu.Unlock()
			if !ready {
				// Cards that arrived before the handshake are announced at its end;
				// expiring one now would close a card nobody saw.
				continue
			}
			r.expireDialogs(r.host.Now())
		}
	}
}

// expireDialogs closes every card whose deadline has passed. It shares frameMu with
// frame processing so a checkpoint never captures a half-updated frame.
func (r *Runner) expireDialogs(now time.Time) {
	r.frameMu.Lock()
	defer r.frameMu.Unlock()
	r.mu.Lock()
	var expired []string
	for _, id := range r.ixOrder {
		ix := r.interactions[id]
		if ix == nil || ix.Resolving || ix.ExpiresAt == nil || now.Before(*ix.ExpiresAt) {
			continue
		}
		expired = append(expired, id)
	}
	for _, id := range expired {
		delete(r.interactions, id)
		for i, other := range r.ixOrder {
			if other == id {
				r.ixOrder = append(r.ixOrder[:i], r.ixOrder[i+1:]...)
				break
			}
		}
	}
	r.mu.Unlock()
	if len(expired) == 0 {
		return
	}
	for _, id := range expired {
		r.emit(func(m runtime.EventMeta) runtime.Event {
			return runtime.InteractionClosedEvent{EventMeta: m, ID: id, Reason: runtime.IxExpired}
		})
	}
	r.emitCheckpoint()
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
	ids = append(ids, r.ixOrder...)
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
