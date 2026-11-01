package hub

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestForAPNsCard(t *testing.T) {
	now := time.Unix(1000, 0)
	long := strings.Repeat("长", 100)
	m := PushMessage{Data: map[string]string{
		"v": "1", "kind": "needs_you", "hub": "h1", "session": "m/native/claude:abc", "title": "Fix tests",
		"machine": "my-mac", "agent": "claude", "ix": "ix1", "ix_kind": "dialog", "text": "Trust this folder?",
		"options": `[{"key":"o1","label":"No"},{"key":"o2","label":"` + long + `"}]`, "rev": "r1",
	}, CollapseKey: "i:ix1", TTL: 30 * time.Minute}
	p := m.ForAPNs(now)
	if p.Type != "alert" || p.Priority != 10 || p.CollapseID != "i:ix1" || !p.Expiration.Equal(now.Add(30*time.Minute)) {
		t.Fatalf("%+v", p)
	}
	var got struct {
		APS struct {
			Alert          map[string]string `json:"alert"`
			MutableContent int               `json:"mutable-content"`
			ThreadID       string            `json:"thread-id"`
			Category       string            `json:"category"`
		} `json:"aps"`
		Bonfire map[string]string `json:"bonfire"`
	}
	if err := json.Unmarshal(p.Payload, &got); err != nil {
		t.Fatal(err)
	}
	a := got.APS
	if a.Alert["title"] != "Fix tests" || a.Alert["subtitle"] != "my-mac · claude" || a.Alert["body"] != "Trust this folder?" {
		t.Errorf("alert %v", a.Alert)
	}
	if a.MutableContent != 1 || a.ThreadID != "h1/m/native/claude:abc" || a.Category != "dialog" {
		t.Errorf("aps %+v", a)
	}
	b := got.Bonfire
	if b["ix"] != "ix1" || b["rev"] != "r1" || b["title"] != "" || b["text"] != "" {
		t.Errorf("data %v", b)
	}
	var opts []pushOption
	json.Unmarshal([]byte(b["options"]), &opts)
	if len(opts) != 2 || len([]rune(opts[1].Label)) != apnsLabel {
		t.Errorf("options %v", opts)
	}
	if len(m.Data["title"]) == 0 {
		t.Error("the message itself must not change")
	}
}

func TestForAPNsDismissAndTurns(t *testing.T) {
	d := PushMessage{Data: map[string]string{"kind": "dismiss", "ix": "ix1", "state": "resolved"}, CollapseKey: "i:ix1", TTL: time.Hour}.ForAPNs(time.Now())
	if d.Type != "background" || d.Priority != 5 || !d.Expiration.IsZero() || !strings.Contains(string(d.Payload), `"content-available":1`) {
		t.Fatalf("dismiss %+v %s", d, d.Payload)
	}
	key := "t:" + strings.Repeat("m", 30) + "/wsl:Ubuntu/claude:" + strings.Repeat("0", 36)
	turn := PushMessage{Data: map[string]string{"kind": "turn_done", "title": ""}, CollapseKey: key, TTL: time.Hour}.ForAPNs(time.Now())
	if len(turn.CollapseID) > 64 || !strings.HasPrefix(turn.CollapseID, "h:") {
		t.Errorf("collapse id %q", turn.CollapseID)
	}
	if !strings.Contains(string(turn.Payload), `"category":"turn_done"`) || !strings.Contains(string(turn.Payload), `"title":"Bonfire"`) {
		t.Errorf("turn %s", turn.Payload)
	}
}
