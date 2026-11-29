package hub

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/dist"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// App updates over HTTP (docs/protocol.md §3.4): apps ask for the latest
// build, download its package, and the owner publishes new ones.

const maxReleaseMeta = 64 << 10

// SetReleases turns on app updates from dir's releases.
func (h *Hub) SetReleases(r *Releases) { h.releases = r }

// AllowDaemonUploads lets owner devices publish bonfire builds over HTTP.
// Machines run those builds without asking, so it is off unless the hub's
// config turns it on.
func (h *Hub) AllowDaemonUploads(on bool) { h.daemonUploads = on }

// authenticate checks a request's token and answers it when the token is
// missing or bad.
func (s *server) authenticate(w http.ResponseWriter, r *http.Request) *Device {
	ip := s.clientIP(r)
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bonfire ")
	if !ok || strings.TrimSpace(token) == "" {
		if s.failLockedOut(w, ip) {
			return nil
		}
		s.fails.fail(ip)
		jsonError(w, http.StatusUnauthorized, "not authorized")
		return nil
	}
	dev, err := s.hub.store.DeviceByToken(strings.TrimSpace(token))
	switch {
	case errors.Is(err, ErrRevoked):
		if s.failLockedOut(w, ip) {
			return nil
		}
		jsonError(w, http.StatusUnauthorized, "not authorized")
		return nil
	case err != nil:
		s.hub.log.Error("token lookup failed", "err", err)
		jsonError(w, http.StatusInternalServerError, "internal error")
		return nil
	case dev == nil:
		if s.failLockedOut(w, ip) {
			return nil
		}
		s.fails.failGuess(ip)
		jsonError(w, http.StatusUnauthorized, "not authorized")
		return nil
	case dev.Role == pb.DeviceRole_DEVICE_ROLE_HUBLINK:
		// A hublink token is for /v1/hublink only: its scope holds there.
		s.fails.fail(ip)
		jsonError(w, http.StatusUnauthorized, "not authorized")
		return nil
	}
	s.fails.ok(ip)
	return dev
}

func (s *server) appLatest(w http.ResponseWriter, r *http.Request) {
	if s.authenticate(w, r) == nil {
		return
	}
	platform := r.URL.Query().Get("platform")
	if !validPlatform(platform) {
		jsonError(w, http.StatusBadRequest, "unknown platform")
		return
	}
	if s.hub.releases == nil {
		jsonError(w, http.StatusNotFound, "no release")
		return
	}
	rel, err := s.hub.releases.Latest(platform)
	if err != nil {
		s.hub.log.Error("reading releases failed", "err", err)
		jsonError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if rel == nil {
		jsonError(w, http.StatusNotFound, "no release")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(rel)
}

// appPackage serves a package with Range support, so that a broken
// download resumes where it stopped. iOS installs it with a ticket instead
// of the token (install.go).
func (s *server) appPackage(w http.ResponseWriter, r *http.Request) {
	build, err := strconv.ParseInt(r.PathValue("build"), 10, 64)
	platform := r.PathValue("platform")
	if platform == "ios" && r.URL.Query().Has("t") && err == nil {
		if _, ok := s.withTicket(w, r, build); !ok {
			return
		}
	} else if s.authenticate(w, r) == nil {
		return
	}
	if err != nil || s.hub.releases == nil {
		jsonError(w, http.StatusNotFound, "no such release")
		return
	}
	rel, f, err := s.hub.releases.Package(platform, build)
	if err != nil {
		s.hub.log.Error("opening package failed", "err", err)
		jsonError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if rel == nil {
		jsonError(w, http.StatusNotFound, "no such release")
		return
	}
	defer f.Close()
	name, ctype := fmt.Sprintf("bonfire-%d.ipa", build), "application/octet-stream"
	switch {
	case platform == "android":
		name, ctype = fmt.Sprintf("bonfire-%d.apk", build), "application/vnd.android.package-archive"
	case isSignedPlatform(platform):
		name = dist.PlatformFile(platform)
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	w.Header().Set("ETag", `"`+rel.SHA256+`"`)
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	http.ServeContent(w, r, "", time.UnixMilli(rel.Published), f)
}

// appPublish takes a release from an owner device: a multipart form with
// the "meta" JSON first, then the "package".
func (s *server) appPublish(w http.ResponseWriter, r *http.Request) {
	dev := s.authenticate(w, r)
	if dev == nil {
		return
	}
	if dev.Role != pb.DeviceRole_DEVICE_ROLE_OWNER {
		jsonError(w, http.StatusForbidden, "only owner devices publish releases")
		return
	}
	if s.hub.releases == nil {
		jsonError(w, http.StatusNotFound, "releases are off on this hub")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxPackage+maxReleaseMeta+1<<20)
	mr, err := r.MultipartReader()
	if err != nil {
		jsonError(w, http.StatusBadRequest, "expected multipart/form-data")
		return
	}
	part, err := mr.NextPart()
	if err != nil || part.FormName() != "meta" {
		jsonError(w, http.StatusBadRequest, "the meta part must come first")
		return
	}
	var meta Release
	if err := json.NewDecoder(io.LimitReader(part, maxReleaseMeta)).Decode(&meta); err != nil {
		jsonError(w, http.StatusBadRequest, "meta is not valid JSON")
		return
	}
	if isSignedPlatform(meta.Platform) && !s.hub.daemonUploads {
		jsonError(w, http.StatusForbidden, "this hub takes bonfire and holder builds only from firelink release on its own machine (releases.bonfire_uploads is off)")
		return
	}
	part, err = mr.NextPart()
	if err != nil || part.FormName() != "package" {
		jsonError(w, http.StatusBadRequest, "missing the package part")
		return
	}
	rel, err := s.hub.releases.Publish(meta, part)
	switch {
	case errors.Is(err, ErrStaleBuild):
		jsonError(w, http.StatusConflict, err.Error())
		return
	case errors.Is(err, ErrTooLarge):
		jsonError(w, http.StatusRequestEntityTooLarge, err.Error())
		return
	case errors.Is(err, ErrBadRelease):
		jsonError(w, http.StatusBadRequest, err.Error())
		return
	case err != nil:
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			jsonError(w, http.StatusRequestEntityTooLarge, "package too large")
			return
		}
		s.hub.log.Error("publishing a release failed", "device", dev.ID, "err", err)
		jsonError(w, http.StatusInternalServerError, "internal error")
		return
	}
	s.hub.log.Info("app release published", "platform", rel.Platform, "build", rel.Build, "version", rel.Version,
		"commit", rel.Commit, "size", rel.Size, "device", dev.ID)
	if slices.Contains(DaemonPlatforms, rel.Platform) {
		s.hub.refreshBuilds()
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	json.NewEncoder(w).Encode(rel)
}
