package hub

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
)

func (s *server) createPairRequest(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	ip := s.clientIP(r)
	if s.failLockedOut(w, ip) {
		return
	}
	if r.Header.Get("Origin") != "" && !s.webRequestOK(r, true) {
		jsonError(w, http.StatusForbidden, "cross-origin request")
		return
	}
	var input struct{ Name, Platform, OS string }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxPairBody)).Decode(&input); err != nil {
		jsonError(w, http.StatusBadRequest, "bad request")
		return
	}
	h := s.hub
	h.mu.Lock()
	ticket, err := h.startPairRequestLocked(input.Name, input.Platform, input.OS, ip, "", "")
	h.mu.Unlock()
	switch protocol.CodeOf(err) {
	case protocol.CodeRateLimited:
		jsonError(w, http.StatusTooManyRequests, err.Error())
		return
	case protocol.CodeInvalid:
		jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err != nil {
		h.log.Error("creating sign-in request failed", "err", err)
		jsonError(w, http.StatusInternalServerError, "internal error")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	json.NewEncoder(w).Encode(ticket)
}

func (s *server) waitPairRequest(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	ip := s.clientIP(r)
	var input struct{ Secret string }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxPairBody)).Decode(&input); err != nil {
		if !s.failLockedOut(w, ip) {
			s.fails.fail(ip)
			jsonError(w, http.StatusBadRequest, "bad request")
		}
		return
	}
	id := r.PathValue("id")
	result, ready, wrong := s.hub.pairWait(r.Context(), id, input.Secret)
	if wrong {
		if !s.failLockedOut(w, ip) {
			s.fails.failGuess(ip)
			jsonError(w, http.StatusUnauthorized, "wrong sign-in secret")
		}
		return
	}
	if ready != nil {
		s.fails.ok(ip)
		timer := time.NewTimer(pairWaitTimeout)
		defer timer.Stop()
		select {
		case <-r.Context().Done():
			return
		case <-timer.C:
		case <-ready:
		}
		result, _, _ = s.hub.pairWait(r.Context(), id, input.Secret)
	}
	if r.Context().Err() != nil {
		return
	}
	if result.State == "" {
		jsonError(w, http.StatusNotFound, "sign-in request not found")
		return
	}
	s.fails.ok(ip)
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(result)
}
