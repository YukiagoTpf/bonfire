package hub

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// Session avatars (docs/layout.md §5): each session's task emoji, picked
// by the agents or by the user, and the persona images the owner imports
// for families of models.

// --- task emoji (docs/protocol.md §5.2)

// applyReportedEmoji takes the agents' emoji from a session report. A
// daemon's is kept until it names another one; a remote hub's is copied
// as it stands there, the user's choice too.
func applyReportedEmoji(sum *pb.SessionSummary, ds *pb.DaemonSession, link bool) {
	if link {
		sum.AgentEmoji = validEmoji(ds.Emoji)
		if u := validEmoji(ds.UserEmoji); u != "" {
			sum.Emoji, sum.EmojiByUser = u, true
		} else {
			sum.Emoji, sum.EmojiByUser = sum.AgentEmoji, false
		}
		return
	}
	if e := validEmoji(ds.Emoji); e != "" {
		sum.AgentEmoji = e
	}
	if !sum.EmojiByUser {
		sum.Emoji = sum.AgentEmoji
	}
}

func validEmoji(e string) string {
	if protocol.ValidEmoji(e) {
		return e
	}
	return ""
}

// setSessionEmoji makes the user's choice a session's emoji, or with none
// gives it back to the agents. A chained session's hub keeps the choice:
// it goes there first and comes back with that hub's reports.
func (h *Hub) setSessionEmoji(m *pb.SetSessionEmoji) error {
	e := m.GetEmoji()
	if e != "" && !protocol.ValidEmoji(e) {
		return protocol.Errorf(protocol.CodeInvalid, "not a single emoji")
	}
	ref := m.GetSession()
	skey := sessionKey(ref)
	h.mu.Lock()
	chained := h.machines[ref.GetMachineId()].GetHubId() != ""
	d := h.daemons[ref.GetMachineId()]
	found := h.sessions[skey] != nil
	h.mu.Unlock()
	if !found {
		return errNotFound("session")
	}
	if chained {
		if d == nil || d.link == nil {
			return protocol.Errorf(protocol.CodeEnvOffline, "the session's hub is not linked")
		}
		if _, err := d.call(&pb.Envelope{Body: &pb.Envelope_SetSessionEmoji{SetSessionEmoji: &pb.SetSessionEmoji{Session: ref, Emoji: e}}}); err != nil {
			return err
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.sessions[skey]
	if s == nil {
		return errNotFound("session")
	}
	before := proto.Clone(s.sum)
	if e == "" {
		s.sum.Emoji, s.sum.EmojiByUser = s.sum.AgentEmoji, false
	} else {
		s.sum.Emoji, s.sum.EmojiByUser = e, true
	}
	if !proto.Equal(before, s.sum) {
		h.publishLocked([]proto.Message{s.sum}, nil)
	}
	return nil
}

// --- persona images (docs/protocol.md §5.3)

const (
	maxPersonaImage = 512 << 10
	maxPersonas     = 64
	maxFamily       = 32
)

// validFamily tells a family's key: lowercase letters and digits, then
// also ".", "_" and "-".
func validFamily(f string) bool {
	if f == "" || len(f) > maxFamily {
		return false
	}
	for i, c := range []byte(f) {
		switch {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9':
		case i > 0 && (c == '.' || c == '_' || c == '-'):
		default:
			return false
		}
	}
	return true
}

// imageType tells a PNG, JPEG or WebP image by its first bytes; "" for
// anything else.
func imageType(b []byte) string {
	switch {
	case bytes.HasPrefix(b, []byte("\x89PNG\r\n\x1a\n")):
		return "image/png"
	case bytes.HasPrefix(b, []byte{0xFF, 0xD8, 0xFF}):
		return "image/jpeg"
	case len(b) >= 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WEBP":
		return "image/webp"
	}
	return ""
}

// errTooManyPersonas is returned for a new family past maxPersonas.
var errTooManyPersonas = errors.New("too many personas")

// putPersona keeps a family's image, replacing the one before, and tells
// every client.
func (h *Hub) putPersona(family, mime string, data []byte) (*pb.Persona, error) {
	sum := sha256.Sum256(data)
	p := &pb.Persona{Family: family, ImageId: BlobID(sum[:]), Mime: mime, Size: uint64(len(data))}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.personas[family] == nil && len(h.personas) >= maxPersonas {
		return nil, errTooManyPersonas
	}
	p.UpdatedAtMs = h.now().UnixMilli()
	if err := h.store.PutPersonaImage(family, p.ImageId, mime, data); err != nil {
		return nil, err
	}
	h.personas[family] = p
	h.publishLocked([]proto.Message{p}, nil)
	return proto.Clone(p).(*pb.Persona), nil
}

// deletePersona drops a family's image; false if it had none.
func (h *Hub) deletePersona(family string) (bool, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.personas[family] == nil {
		return false, nil
	}
	if err := h.store.DeletePersonaImage(family); err != nil {
		return true, err
	}
	delete(h.personas, family)
	h.publishLocked(nil, []*pb.Deleted{{Kind: kindPersona, Key: family}})
	return true, nil
}

// personaPut takes a family's image from an owner device: the raw body,
// PNG, JPEG or WebP, whatever Content-Type says.
func (s *server) personaPut(w http.ResponseWriter, r *http.Request) {
	dev := s.authenticateClient(w, r)
	if dev == nil {
		return
	}
	if dev.Role != pb.DeviceRole_DEVICE_ROLE_OWNER {
		jsonError(w, http.StatusForbidden, "this device may not change personas")
		return
	}
	family := r.PathValue("family")
	if !validFamily(family) {
		jsonError(w, http.StatusBadRequest, "bad family")
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxPersonaImage))
	var tooBig *http.MaxBytesError
	switch {
	case errors.As(err, &tooBig):
		jsonError(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("the image is larger than %d KB", maxPersonaImage>>10))
		return
	case err != nil:
		jsonError(w, http.StatusBadRequest, "reading the image failed")
		return
	}
	mime := imageType(data)
	if mime == "" {
		jsonError(w, http.StatusUnsupportedMediaType, "only PNG, JPEG and WebP images")
		return
	}
	p, err := s.hub.putPersona(family, mime, data)
	switch {
	case errors.Is(err, errTooManyPersonas):
		jsonError(w, http.StatusConflict, fmt.Sprintf("at most %d personas", maxPersonas))
		return
	case err != nil:
		s.hub.log.Error("storing a persona failed", "family", family, "err", err)
		jsonError(w, http.StatusInternalServerError, "internal error")
		return
	}
	s.hub.log.Info("persona set", "family", family, "image", p.ImageId, "size", p.Size, "device", dev.ID)
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{"family": p.Family, "image_id": p.ImageId, "mime": p.Mime, "size": p.Size, "updated_at_ms": p.UpdatedAtMs})
}

// personaDelete drops a family's image, for owner devices.
func (s *server) personaDelete(w http.ResponseWriter, r *http.Request) {
	dev := s.authenticateClient(w, r)
	if dev == nil {
		return
	}
	if dev.Role != pb.DeviceRole_DEVICE_ROLE_OWNER {
		jsonError(w, http.StatusForbidden, "this device may not change personas")
		return
	}
	family := r.PathValue("family")
	ok, err := s.hub.deletePersona(family)
	switch {
	case err != nil:
		s.hub.log.Error("deleting a persona failed", "family", family, "err", err)
		jsonError(w, http.StatusInternalServerError, "internal error")
	case !ok:
		jsonError(w, http.StatusNotFound, "no such persona")
	default:
		s.hub.log.Info("persona deleted", "family", family, "device", dev.ID)
		w.WriteHeader(http.StatusNoContent)
	}
}

// personaGet serves a family's image to any client device. Its ETag is
// the image id, which the fleet names too.
func (s *server) personaGet(w http.ResponseWriter, r *http.Request) {
	dev := s.authenticateClient(w, r)
	if dev == nil {
		return
	}
	if dev.Role == pb.DeviceRole_DEVICE_ROLE_MACHINE {
		jsonError(w, http.StatusForbidden, "machines do not fetch personas")
		return
	}
	family := r.PathValue("family")
	if !validFamily(family) {
		jsonError(w, http.StatusNotFound, "no such persona")
		return
	}
	id, mime, data, err := s.hub.store.PersonaImage(family)
	if err != nil {
		s.hub.log.Error("reading a persona failed", "family", family, "err", err)
		jsonError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if data == nil {
		jsonError(w, http.StatusNotFound, "no such persona")
		return
	}
	w.Header().Set("Content-Type", mime)
	w.Header().Set("Content-Security-Policy", "sandbox")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("ETag", `"`+id+`"`)
	// The same address gets a new image: ask again, the ETag saves the
	// bytes.
	w.Header().Set("Cache-Control", "private, no-cache")
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(data))
}
