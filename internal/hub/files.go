package hub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// Files between phones and machines (docs/features.md §4, docs/protocol.md
// §3.4). A phone uploads a file for a session; the hub keeps it and puts
// it on the session's machine at once. Files the machine keeps (images in
// transcripts, its inbox) come up the first time a phone asks for them.
// Both ways go over the daemon's connection, in parts, so that WSL
// environments behind their Windows daemon work the same.
const (
	filePart      = 1 << 20
	maxImage      = 20 << 20
	maxVideo      = 500 << 20
	maxOtherFile  = 100 << 20
	maxPulledFile = 512 << 20
)

// SetBlobs turns on files; nil leaves them off.
func (h *Hub) SetBlobs(b *Blobs) { h.blobs = b }

// uploadLimit is the largest file of a type a phone may send.
func uploadLimit(mime string) int64 {
	switch {
	case strings.HasPrefix(mime, "image/"):
		return maxImage
	case strings.HasPrefix(mime, "video/"):
		return maxVideo
	}
	return maxOtherFile
}

func (h *Hub) hasSession(ref *pb.SessionRef) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.sessions[sessionKey(ref)] != nil
}

// envAcceptsFiles tells whether an environment is connected to take a file.
func (h *Hub) envAcceptsFiles(machineID, envID string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.envConnectedLocked(machineID, envID)
}

// upload takes a file for a session: the raw body, its type in
// Content-Type, the session and the name in the query. It answers once the
// file is on the machine. With env=<machine>/<env> instead of a session,
// the file is for the first message of a session not started yet
// (StartSession.attachments); only owners start sessions.
func (s *server) upload(w http.ResponseWriter, r *http.Request) {
	dev := s.authenticateClient(w, r)
	if dev == nil {
		return
	}
	if !canAnswer(dev.Role) {
		jsonError(w, http.StatusForbidden, "this device may not send files")
		return
	}
	h := s.hub
	if h.blobs == nil {
		jsonError(w, http.StatusNotFound, "files are off on this hub")
		return
	}
	q := r.URL.Query()
	var ref *pb.SessionRef
	if env := q.Get("env"); env != "" && q.Get("session") == "" {
		if dev.Role != pb.DeviceRole_DEVICE_ROLE_OWNER {
			jsonError(w, http.StatusForbidden, "this device may not start sessions")
			return
		}
		machine, envID, _ := strings.Cut(env, "/")
		if !validID(machine) || !validID(envID) {
			jsonError(w, http.StatusBadRequest, "bad env")
			return
		}
		if !h.envAcceptsFiles(machine, envID) {
			jsonError(w, http.StatusServiceUnavailable, "the environment is offline")
			return
		}
		ref = &pb.SessionRef{MachineId: machine, EnvId: envID}
	} else if ref = splitKey(q.Get("session")); !h.hasSession(ref) {
		jsonError(w, http.StatusNotFound, "no such session")
		return
	}
	ctype, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || ctype == "" {
		ctype = "application/octet-stream"
	}
	limit := uploadLimit(ctype)
	r.Body = http.MaxBytesReader(w, r.Body, limit+1)
	m, err := h.blobs.Put(protocol.CleanFileName(q.Get("name")), ctype, r.Body, limit, "")
	var tooBig *http.MaxBytesError
	switch {
	case errors.Is(err, ErrTooLarge), errors.As(err, &tooBig):
		jsonError(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("the file is larger than %d MB", limit>>20))
		return
	case errors.Is(err, ErrBlobsFull):
		jsonError(w, http.StatusInsufficientStorage, "the hub has no room for the file")
		return
	case err != nil:
		h.log.Error("storing an upload failed", "device", dev.ID, "err", err)
		jsonError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if err := h.pushFile(r.Context(), ref, m); err != nil {
		status := http.StatusBadGateway
		if protocol.CodeOf(err) == protocol.CodeEnvOffline {
			status = http.StatusServiceUnavailable
		}
		h.log.Info("putting an upload on the machine failed", "file", m, "err", err)
		jsonError(w, status, err.Error())
		return
	}
	h.log.Info("file uploaded", "file", m, "device", dev.ID)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	json.NewEncoder(w).Encode(map[string]any{"blob_id": m.ID, "name": m.Name, "mime": m.Mime, "size": m.Size})
}

// pushFile puts a stored file on a session's machine, part by part, unless
// the machine has it already.
func (h *Hub) pushFile(ctx context.Context, ref *pb.SessionRef, m *BlobMeta) error {
	_, f, err := h.blobs.Open(m.ID)
	if err != nil {
		return err
	}
	if f == nil {
		return errNotFound("file")
	}
	defer f.Close()
	file := &pb.Attachment{BlobId: m.ID, Name: m.Name, Mime: m.Mime, Size: uint64(m.Size)}
	buf := make([]byte, filePart)
	var off int64
	for {
		n, err := io.ReadFull(f, buf)
		if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
			return err
		}
		last := off+int64(n) >= m.Size
		req := &pb.Envelope{Body: &pb.Envelope_PutFile{PutFile: &pb.PutFile{
			Session: ref, File: file, Offset: uint64(off), Data: buf[:n], Last: last}}}
		reply, err := h.forward(ref.GetMachineId(), ref.GetEnvId(), req, callTimeout)
		if err != nil {
			return err
		}
		if last || reply.GetFileState().GetHave() {
			return nil
		}
		off += int64(n)
		if err := ctx.Err(); err != nil {
			return err
		}
	}
}

type blobPull struct {
	done chan struct{}
	err  error
}

// pullBlob fetches a file the session's machine keeps into the store; one
// fetch per file at a time.
func (h *Hub) pullBlob(ref *pb.SessionRef, id string) error {
	h.pmu.Lock()
	if p := h.pulls[id]; p != nil {
		h.pmu.Unlock()
		<-p.done
		return p.err
	}
	p := &blobPull{done: make(chan struct{})}
	h.pulls[id] = p
	h.pmu.Unlock()

	p.err = h.pullBlobOnce(ref, id)
	h.pmu.Lock()
	delete(h.pulls, id)
	h.pmu.Unlock()
	close(p.done)
	return p.err
}

func (h *Hub) pullBlobOnce(ref *pb.SessionRef, id string) error {
	part, err := h.readBlob(ref, id, 0)
	if err != nil {
		return err
	}
	size := int64(part.GetSize())
	if size > maxPulledFile {
		return ErrTooLarge
	}
	name, ctype := protocol.CleanFileName(part.GetName()), part.GetMime()
	pr, pw := io.Pipe()
	go func() {
		var off int64
		for {
			if len(part.GetData()) == 0 && off < size {
				pw.CloseWithError(errors.New("the machine sent no data"))
				return
			}
			if _, err := pw.Write(part.GetData()); err != nil {
				return
			}
			off += int64(len(part.GetData()))
			if off >= size {
				pw.Close()
				return
			}
			if part, err = h.readBlob(ref, id, off); err != nil {
				pw.CloseWithError(err)
				return
			}
		}
	}()
	_, err = h.blobs.Put(name, ctype, pr, size, id)
	pr.Close() // stops the reader above if Put gave up early
	return err
}

func (h *Hub) readBlob(ref *pb.SessionRef, id string, off int64) (*pb.BlobPart, error) {
	req := &pb.Envelope{Body: &pb.Envelope_ReadBlob{ReadBlob: &pb.ReadBlob{
		Session: ref, BlobId: id, Offset: uint64(off), Limit: filePart}}}
	reply, err := h.forward(ref.GetMachineId(), ref.GetEnvId(), req, callTimeout)
	if err != nil {
		return nil, err
	}
	part := reply.GetBlobPart()
	if part == nil {
		return nil, protocol.Errorf(protocol.CodeInternal, "the machine sent no file")
	}
	return part, nil
}

// blob serves a stored file, with Range, fetching it from the session's
// machine the first time.
func (s *server) blob(w http.ResponseWriter, r *http.Request) {
	dev := s.authenticateClient(w, r)
	if dev == nil {
		return
	}
	if dev.Role == pb.DeviceRole_DEVICE_ROLE_MACHINE {
		jsonError(w, http.StatusForbidden, "machines do not fetch files")
		return
	}
	h := s.hub
	id := r.PathValue("id")
	if h.blobs == nil || !protocol.ValidBlobID(id) {
		jsonError(w, http.StatusNotFound, "no such file")
		return
	}
	m, f, err := h.blobs.Open(id)
	if err == nil && m == nil {
		ref := splitKey(r.URL.Query().Get("session"))
		if !h.hasSession(ref) {
			jsonError(w, http.StatusNotFound, "no such file")
			return
		}
		if err := h.pullBlob(ref, id); err != nil {
			status := http.StatusBadGateway
			switch {
			case protocol.CodeOf(err) == protocol.CodeEnvOffline:
				status = http.StatusServiceUnavailable
			case protocol.CodeOf(err) == protocol.CodeNotFound:
				status = http.StatusNotFound
			case errors.Is(err, ErrTooLarge):
				status = http.StatusRequestEntityTooLarge
			case errors.Is(err, ErrBlobsFull):
				status = http.StatusInsufficientStorage
			}
			h.log.Info("fetching a file from the machine failed", "id", id, "err", err)
			jsonError(w, status, err.Error())
			return
		}
		m, f, err = h.blobs.Open(id)
	}
	if err != nil {
		h.log.Error("opening a file failed", "id", id, "err", err)
		jsonError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if m == nil {
		jsonError(w, http.StatusNotFound, "no such file")
		return
	}
	defer f.Close()
	ctype := m.Mime
	if ctype == "" {
		ctype = "application/octet-stream"
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Content-Disposition", mime.FormatMediaType("inline", map[string]string{"filename": m.Name}))
	// Files come from anyone's machine: never run them as a page.
	w.Header().Set("Content-Security-Policy", "sandbox")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("ETag", `"`+m.ID+`"`)
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	http.ServeContent(w, r, "", time.UnixMilli(m.Created), f)
}
