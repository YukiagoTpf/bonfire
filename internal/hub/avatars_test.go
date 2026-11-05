package hub

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func setEmoji(ref *pb.SessionRef, e string) *pb.Envelope {
	return &pb.Envelope{Body: &pb.Envelope_SetSessionEmoji{SetSessionEmoji: &pb.SetSessionEmoji{Session: ref, Emoji: e}}}
}

func TestSessionEmoji(t *testing.T) {
	th := newTestHub(t)
	if caps := welcomeCaps(t, th); !slices.Contains(caps, protocol.CapAvatars) {
		t.Fatalf("caps %v", caps)
	}
	d := th.connect(t)
	title := "fix the login bug"
	report := func(id, emoji, renamedFrom string) {
		t.Helper()
		d.send(t, sessionsReport(&pb.DaemonSession{SessionId: id, Agent: "codex", Title: title, PaneId: "p1",
			HostStatus: pb.HostStatus_HOST_STATUS_WORKING, Emoji: emoji, RenamedFrom: renamedFrom}))
	}
	key := th.skey("codex:pane-p1")
	ref := splitKey(key)
	emoji := func() (string, bool, string) {
		s := th.fleet.session(key)
		return s.GetEmoji(), s.GetEmojiByUser(), s.GetAgentEmoji()
	}
	want := func(what, e string, byUser bool, agent string) {
		t.Helper()
		waitFor(t, what, func() bool {
			ge, gb, ga := emoji()
			return ge == e && gb == byUser && ga == agent
		})
	}

	report("codex:pane-p1", "", "")
	waitFor(t, "session", func() bool { return th.fleet.session(key) != nil })
	if e, _, _ := emoji(); e != "" {
		t.Fatalf("no emoji yet, got %q", e)
	}
	report("codex:pane-p1", "🚨", "")
	want("the agent's pick", "🚨", false, "🚨")
	// A daemon without a word for it, or with a bad one, keeps it.
	for i, e := range []string{"", "urgent"} {
		title = fmt.Sprintf("fix the login bug (%d)", i)
		report("codex:pane-p1", e, "")
		waitFor(t, "report", func() bool { return th.fleet.session(key).Title == title })
		if e, _, a := emoji(); e != "🚨" || a != "🚨" {
			t.Fatalf("after %q: %q %q", title, e, a)
		}
	}

	// The user's choice wins over the agents' later picks.
	c := th.client(t, pb.DeviceRole_DEVICE_ROLE_LIMITED)
	if _, err := c.call(t, setEmoji(ref, "☕")); err != nil {
		t.Fatal(err)
	}
	want("the user's pick", "☕", true, "🚨")
	report("codex:pane-p1", "🧩", "")
	want("still the user's", "☕", true, "🧩")

	// The same session under its new id keeps it all.
	report("codex:s1", "🧩", "codex:pane-p1")
	key, ref = th.skey("codex:s1"), splitKey(th.skey("codex:s1"))
	want("renamed", "☕", true, "🧩")

	// Given back: the agents' pick shows again.
	if _, err := c.call(t, setEmoji(ref, "")); err != nil {
		t.Fatal(err)
	}
	want("given back", "🧩", false, "🧩")

	for _, bad := range []string{"ok", "🚨🔥", "🚨 fix"} {
		if _, err := c.call(t, setEmoji(ref, bad)); protocol.CodeOf(err) != protocol.CodeInvalid {
			t.Fatalf("%q: %v", bad, err)
		}
	}
	if _, err := c.call(t, setEmoji(splitKey(th.skey("codex:nope")), "☕")); protocol.CodeOf(err) != protocol.CodeNotFound {
		t.Fatalf("no such session: %v", err)
	}

	// Kept across a restart.
	if _, err := c.call(t, setEmoji(ref, "🔥")); err != nil {
		t.Fatal(err)
	}
	want("set again", "🔥", true, "🧩")
	h2, err := New(th.store, nil)
	if err != nil {
		t.Fatal(err)
	}
	if s := h2.sessions[key].sum; s.Emoji != "🔥" || !s.EmojiByUser || s.AgentEmoji != "🧩" {
		t.Fatalf("after a restart %v", s)
	}
}

func TestHubLinkEmoji(t *testing.T) {
	lp := newLinkPair(t, ownScope)
	lp.linked(t)
	rkey := lp.remote.skey("claude:a")
	report := func(emoji string) {
		lp.daemon.send(t, sessionsReport(&pb.DaemonSession{SessionId: "claude:a", Agent: "claude", Title: "fix the bug", PaneId: "p1",
			HostStatus: pb.HostStatus_HOST_STATUS_IDLE, Emoji: emoji}))
	}
	both := func(what, e string, byUser bool, agent string) {
		t.Helper()
		waitFor(t, what, func() bool {
			for _, s := range []*pb.SessionSummary{lp.remote.fleet.session(rkey), lp.agg.fleet.session(lp.key)} {
				if s.GetEmoji() != e || s.GetEmojiByUser() != byUser || s.GetAgentEmoji() != agent {
					return false
				}
			}
			return true
		})
	}
	report("⏱️")
	both("the remote daemon's pick", "⏱️", false, "⏱️")

	// Set on the aggregating hub: the remote hub keeps it.
	c := lp.agg.client(t, pb.DeviceRole_DEVICE_ROLE_OWNER)
	if _, err := c.call(t, setEmoji(splitKey(lp.key), "☕")); err != nil {
		t.Fatal(err)
	}
	both("the user's pick", "☕", true, "⏱️")
	report("🧩")
	both("the agents' new pick under it", "☕", true, "🧩")

	// Given back on the remote hub's own app: so here too.
	r := lp.remote.client(t, pb.DeviceRole_DEVICE_ROLE_OWNER)
	if _, err := r.call(t, setEmoji(splitKey(rkey), "")); err != nil {
		t.Fatal(err)
	}
	both("given back", "🧩", false, "🧩")
}

// png is the start of a PNG file, enough for the hub to know one.
func png(n int) []byte {
	return append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{byte(n)}, 100+n)...)
}

func TestPersonas(t *testing.T) {
	s := newAppTestServer(t)
	th := s.hub
	owner, limited := s.tokens[pb.DeviceRole_DEVICE_ROLE_OWNER], s.tokens[pb.DeviceRole_DEVICE_ROLE_LIMITED]
	put := func(token, family string, body []byte) (*http.Response, []byte) {
		t.Helper()
		return s.do(t, "PUT", "/v1/personas/"+family, token, bytes.NewReader(body), http.Header{"Content-Type": {"image/png"}})
	}

	if resp, _ := put(limited, "claude", png(1)); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("a limited device sets a persona: %d", resp.StatusCode)
	}
	if resp, _ := put(owner, "Claude", png(1)); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("bad family: %d", resp.StatusCode)
	}
	if resp, _ := put(owner, "claude", []byte("<svg/>")); resp.StatusCode != http.StatusUnsupportedMediaType {
		t.Fatalf("not an image: %d", resp.StatusCode)
	}
	if resp, _ := put(owner, "claude", append(png(1), make([]byte, maxPersonaImage)...)); resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("too large: %d", resp.StatusCode)
	}
	resp, body := put(owner, "claude", png(1))
	var got struct {
		Family  string `json:"family"`
		ImageID string `json:"image_id"`
		Mime    string `json:"mime"`
	}
	if resp.StatusCode != http.StatusOK || json.Unmarshal(body, &got) != nil || got.ImageID != idOf(png(1)) || got.Mime != "image/png" {
		t.Fatalf("put: %d %s", resp.StatusCode, body)
	}
	waitFor(t, "persona in the fleet", func() bool { return th.fleet.persona("claude").GetImageId() == got.ImageID })
	if p := th.fleet.persona("claude"); p.Size != uint64(len(png(1))) || p.UpdatedAtMs != th.clock.now().UnixMilli() {
		t.Fatalf("persona %v", p)
	}

	// Every client device reads it; the ETag spares the bytes next time.
	resp, body = s.do(t, "GET", "/v1/personas/claude", limited, nil, nil)
	if resp.StatusCode != http.StatusOK || !bytes.Equal(body, png(1)) || resp.Header.Get("Content-Type") != "image/png" ||
		resp.Header.Get("ETag") != `"`+got.ImageID+`"` {
		t.Fatalf("get: %d %v", resp.StatusCode, resp.Header)
	}
	if resp, _ := s.do(t, "GET", "/v1/personas/claude", limited, nil, http.Header{"If-None-Match": {`"` + got.ImageID + `"`}}); resp.StatusCode != http.StatusNotModified {
		t.Fatalf("not modified: %d", resp.StatusCode)
	}
	if resp, _ := s.do(t, "GET", "/v1/personas/claude", s.tokens[pb.DeviceRole_DEVICE_ROLE_MACHINE], nil, nil); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("a machine reads personas: %d", resp.StatusCode)
	}
	if resp, _ := s.do(t, "GET", "/v1/personas/gpt", owner, nil, nil); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("no such persona: %d", resp.StatusCode)
	}

	// Replaced, with a WebP: a new id.
	webp := append([]byte("RIFF\x00\x00\x00\x00WEBPVP8 "), bytes.Repeat([]byte{7}, 50)...)
	if resp, _ := put(owner, "claude", webp); resp.StatusCode != http.StatusOK {
		t.Fatalf("replace: %d", resp.StatusCode)
	}
	waitFor(t, "replaced", func() bool {
		p := th.fleet.persona("claude")
		return p.GetImageId() == idOf(webp) && p.GetMime() == "image/webp"
	})
	if resp, body := s.do(t, "GET", "/v1/personas/claude", owner, nil, nil); !bytes.Equal(body, webp) || resp.Header.Get("Content-Type") != "image/webp" {
		t.Fatalf("after replacing: %v", resp.Header)
	}

	// A new client gets them with the fleet, and so does a restarted hub.
	c := th.client(t, pb.DeviceRole_DEVICE_ROLE_LIMITED)
	if _, err := c.call(t, subscribe("fleet", 0, "")); err != nil {
		t.Fatal(err)
	}
	if u := c.take(t, 1)[0].GetFleetUpdate(); len(u.Personas) != 1 || u.Personas[0].ImageId != idOf(webp) {
		t.Fatalf("full fleet %v", u.Personas)
	}
	// Deleted by the owner only.
	if resp, _ := s.do(t, "DELETE", "/v1/personas/claude", limited, nil, nil); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("a limited device deletes: %d", resp.StatusCode)
	}
	if resp, _ := s.do(t, "DELETE", "/v1/personas/claude", owner, nil, nil); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("delete: %d", resp.StatusCode)
	}
	waitFor(t, "deleted", func() bool { return th.fleet.persona("claude") == nil })
	if u := c.take(t, 1)[0].GetFleetUpdate(); len(u.Deleted) != 1 || u.Deleted[0].Kind != "persona" || u.Deleted[0].Key != "claude" {
		t.Fatalf("deletion %v", u)
	}
	if resp, _ := s.do(t, "GET", "/v1/personas/claude", owner, nil, nil); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("get after delete: %d", resp.StatusCode)
	}
	if resp, _ := s.do(t, "DELETE", "/v1/personas/claude", owner, nil, nil); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("delete again: %d", resp.StatusCode)
	}

	// A hub keeps so many.
	for i := range maxPersonas {
		if resp, _ := put(owner, fmt.Sprintf("f%d", i), png(i)); resp.StatusCode != http.StatusOK {
			t.Fatalf("persona %d: %d", i, resp.StatusCode)
		}
	}
	if resp, _ := put(owner, "one-more", png(1)); resp.StatusCode != http.StatusConflict {
		t.Fatalf("past the limit: %d", resp.StatusCode)
	}
	if resp, _ := put(owner, "f0", png(2)); resp.StatusCode != http.StatusOK {
		t.Fatalf("replacing at the limit: %d", resp.StatusCode)
	}

	// Kept across a restart.
	h2, err := New(th.store, nil)
	if err != nil {
		t.Fatal(err)
	}
	if p := h2.personas["f0"]; len(h2.personas) != maxPersonas || p.GetImageId() != idOf(png(2)) {
		t.Fatalf("after a restart: %d, %v", len(h2.personas), p)
	}
}

func TestImageTypeAndFamily(t *testing.T) {
	for b, want := range map[string]string{
		"\x89PNG\r\n\x1a\nxx":  "image/png",
		"\xff\xd8\xff\xe0JFIF": "image/jpeg",
		"RIFF1234WEBPVP8L":     "image/webp",
		"RIFF1234WAVEfmt ":     "",
		"GIF89a":               "",
		"":                     "",
	} {
		if got := imageType([]byte(b)); got != want {
			t.Errorf("%q: %q, want %q", b, got, want)
		}
	}
	for f, want := range map[string]bool{
		"claude": true, "gpt": true, "qwen3": true, "gpt-oss": true, "z.ai": true,
		"": false, "Claude": false, "-x": false, "a/b": false, "a b": false, "abcdefghijklmnopqrstuvwxyz0123456": false,
	} {
		if validFamily(f) != want {
			t.Errorf("%q: %v", f, !want)
		}
	}
}

// A session's repository and its picture go from the daemon to the apps,
// and over a hub link.
func TestRepoAvatar(t *testing.T) {
	lp := newLinkPair(t, ownScope)
	lp.linked(t)
	rkey := lp.remote.skey("claude:a")
	report := func(repo, face string) {
		lp.daemon.send(t, sessionsReport(&pb.DaemonSession{SessionId: "claude:a", Agent: "claude", Title: "fix the bug", PaneId: "p1",
			HostStatus: pb.HostStatus_HOST_STATUS_IDLE, Repo: repo, RepoAvatar: face}))
	}
	both := func(what, repo, face string) {
		t.Helper()
		waitFor(t, what, func() bool {
			for _, s := range []*pb.SessionSummary{lp.remote.fleet.session(rkey), lp.agg.fleet.session(lp.key)} {
				if s.GetRepo() != repo || s.GetRepoAvatar() != face {
					return false
				}
			}
			return true
		})
	}
	face := idOf([]byte("face"))
	report("github.com/me/x", face)
	both("reported", "github.com/me/x", face)
	report("github.com/me/x", "")
	both("gone", "github.com/me/x", "")
}

// The group a host files a session under goes to the apps, and over a hub
// link.
func TestSessionGroup(t *testing.T) {
	lp := newLinkPair(t, ownScope)
	lp.linked(t)
	rkey := lp.remote.skey("claude:a")
	lp.daemon.send(t, sessionsReport(&pb.DaemonSession{SessionId: "claude:a", Agent: "claude", Title: "fix the bug",
		WorkspaceName: "Proj", HostStatus: pb.HostStatus_HOST_STATUS_IDLE, Group: "Team", Subgroup: "Issue"}))
	waitFor(t, "group", func() bool {
		for _, s := range []*pb.SessionSummary{lp.remote.fleet.session(rkey), lp.agg.fleet.session(lp.key)} {
			if s.GetGroup() != "Team" || s.GetSubgroup() != "Issue" {
				return false
			}
		}
		return true
	})
}
