package hub

import (
	"math"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// Going on with a session on another device (docs/architecture.md §8.6).

// maxDraft bounds a saved draft; every device gets it with the fleet.
const maxDraft = 64 << 10

// saveDraft keeps what a device has typed in a session's box, unless the
// hub already has a later edit (docs/protocol.md §8.4).
func (h *Hub) saveDraft(dev *Device, m *pb.SaveDraft) error {
	if len(m.GetText()) > maxDraft {
		return protocol.Errorf(protocol.CodeInvalid, "draft too long")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.sessions[sessionKey(m.GetSession())]
	if s == nil {
		return errNotFound("session")
	}
	cur := s.sum.GetDraft()
	if cur == nil && m.GetText() == "" {
		return nil // nothing to clear
	}
	if cur != nil && m.GetEditedAtMs() <= cur.GetEditedAtMs() {
		return nil // a later edit is in already
	}
	s.sum.Draft = &pb.Draft{Text: m.GetText(), EditedAtMs: m.GetEditedAtMs(), DeviceId: dev.ID, DeviceName: dev.Name}
	h.publishLocked([]proto.Message{s.sum}, nil)
	return nil
}

// restoreDraft takes an interrupted prompt only when it can be saved without
// replacing different text. The machine comes from the authenticated connection.
func (h *Hub) restoreDraft(machine string, r *pb.RestoreDraft) (bool, error) {
	if !validID(r.GetEnvId()) || !validID(r.GetSessionId()) {
		return false, protocol.Errorf(protocol.CodeInvalid, "missing session")
	}
	ref := &pb.SessionRef{MachineId: machine, EnvId: r.GetEnvId(), SessionId: r.GetSessionId()}
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.sessions[sessionKey(ref)]
	if s == nil {
		return false, errNotFound("session")
	}
	text, cur := r.GetText(), s.sum.GetDraft()
	if text == "" || len(text) > maxDraft || cur.GetText() != "" && cur.GetText() != text || cur.GetEditedAtMs() == math.MaxInt64 {
		return false, nil
	}
	oldRev := s.sum.GetRev()
	s.sum.Draft = &pb.Draft{
		Text: text, EditedAtMs: max(h.now().UnixMilli(), cur.GetEditedAtMs()+1),
		DeviceId: machine, DeviceName: h.machines[machine].GetName(),
	}
	if err := h.publishWithLocked([]proto.Message{s.sum}, nil, nil); err != nil {
		s.sum.Draft, s.sum.Rev = cur, oldRev
		return false, err
	}
	return true, nil
}

// returnToComputer gives a session back to the computer: whoever drives
// its terminal lets go, its cards waiting on a hook go back to the
// terminal, and with focus herdr there shows its pane (docs/protocol.md
// §9.4).
func (h *Hub) returnToComputer(dev *Device, m *pb.ReturnToComputer) (*pb.ReturnedToComputer, error) {
	ref := m.GetSession()
	skey := sessionKey(ref)
	h.mu.Lock()
	if h.sessions[skey] == nil {
		h.mu.Unlock()
		return nil, errNotFound("session")
	}
	if !h.envOnlineLocked(ref.GetMachineId(), ref.GetEnvId()) {
		h.mu.Unlock()
		return nil, protocol.Errorf(protocol.CodeEnvOffline, "the environment is offline")
	}
	// Cards read off the screen are in the terminal already.
	var ids []string
	for id, it := range h.ixs {
		if it.ix.State == pb.InteractionState_INTERACTION_STATE_PENDING && it.ix.Via == pb.InteractionVia_INTERACTION_VIA_HOOK &&
			sessionKey(it.ix.GetSession()) == skey {
			ids = append(ids, id)
		}
	}
	h.mu.Unlock()

	h.mu.Lock()
	now := h.now()
	h.quiet[dev.ID] = quiet{since: now, until: now.Add(quietAtComputer)}
	h.mu.Unlock()
	out := &pb.ReturnedToComputer{Released: h.letGoTerminal(skey)}
	for _, id := range ids {
		err := h.resolve(dev, &pb.ResolveInteraction{
			InteractionId: id,
			Resolution:    &pb.Resolution{Decision: &pb.Resolution_HandBack{HandBack: &pb.HandBack{}}},
		})
		if err == nil {
			out.HandedBack++
		}
	}
	if m.GetFocus() {
		if _, err := h.forwardSession(ref, &pb.Envelope{Body: &pb.Envelope_FocusSession{FocusSession: &pb.FocusSession{Session: ref}}}); err != nil {
			return nil, err
		}
		out.Focused = true
	}
	return out, nil
}

// How long after "back to the computer" the device that asked gets no
// "done" pushes: its owner is at the computer (docs/architecture.md §9.1).
var quietAtComputer = 30 * time.Minute

// atComputer reports whether a device's owner went back to the computer
// lately.
func (h *Hub) atComputer(deviceID string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	q, ok := h.quiet[deviceID]
	return ok && h.now().Before(q.until)
}

// backAtPhone ends the quiet once the app comes to the front again: its
// owner is back at the phone. The app is in front when it asks, so not
// in the first minute.
func (h *Hub) backAtPhone(deviceID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if q, ok := h.quiet[deviceID]; ok && h.now().Sub(q.since) > time.Minute {
		delete(h.quiet, deviceID)
	}
}

// letGoTerminal ends any device's control of a session's terminal now,
// reporting whether one had it.
func (h *Hub) letGoTerminal(skey string) bool {
	h.tmu.Lock()
	t := h.terms[skey]
	if t == nil || t.driverC == nil {
		h.tmu.Unlock()
		return false
	}
	c := t.driverC
	if t.release != nil {
		t.release.Stop()
	}
	h.tmu.Unlock()
	h.doRelease(t, c)
	return true
}
