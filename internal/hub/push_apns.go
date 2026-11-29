package hub

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"time"
	"unicode/utf8"
)

// APNsPush is a push as Apple's service takes it (docs/protocol.md §13.3).
type APNsPush struct {
	Payload []byte
	// "alert" or "background".
	Type     string
	Priority int
	// At most 64 bytes.
	CollapseID string
	// Kept for a phone that is off until then; zero: not kept.
	Expiration time.Time
}

// Option labels on a notification's buttons are short.
const apnsLabel = 60

// ForAPNs lays a push out for iOS. Cards and finished turns are visible
// notifications with the session's title and the text; the app's
// notification extension words them its own way and adds the buttons
// (mutable-content). The rest of the data rides along under "bonfire".
//
// A dismiss wakes the app to take a card down. Apple keeps only the latest
// push for a phone that is off, so a dismiss is not kept: it must not
// replace a card waiting to be delivered. The app also clears answered cards
// when it next opens.
func (m PushMessage) ForAPNs(now time.Time) APNsPush {
	data := map[string]string{}
	for k, v := range m.Data {
		data[k] = v
	}
	collapse := m.CollapseKey
	if len(collapse) > 64 {
		sum := sha256.Sum256([]byte(collapse))
		collapse = "h:" + hex.EncodeToString(sum[:16])
	}
	if data["kind"] == "dismiss" {
		b, _ := json.Marshal(map[string]any{"aps": map[string]any{"content-available": 1}, "bonfire": data})
		return APNsPush{Payload: b, Type: "background", Priority: 5, CollapseID: collapse}
	}
	// Title and text go in the alert only: a payload is at most 4 KB.
	title, text := data["title"], data["text"]
	delete(data, "title")
	delete(data, "text")
	if title == "" {
		title = "Bonfire"
	}
	if o := data["options"]; o != "" {
		var opts []pushOption
		if json.Unmarshal([]byte(o), &opts) == nil {
			for i := range opts {
				if utf8.RuneCountInString(opts[i].Label) > apnsLabel {
					opts[i].Label = string([]rune(opts[i].Label)[:apnsLabel-1]) + "…"
				}
			}
			b, _ := json.Marshal(opts)
			data["options"] = string(b)
		}
	}
	var sub []string
	for _, s := range []string{data["machine"], data["agent"]} {
		if s != "" {
			sub = append(sub, s)
		}
	}
	category := data["kind"]
	if category == "needs_you" {
		category = data["ix_kind"]
	}
	aps := map[string]any{
		"alert":           map[string]string{"title": title, "subtitle": strings.Join(sub, " · "), "body": text},
		"sound":           "default",
		"mutable-content": 1,
		"thread-id":       data["hub"] + "/" + data["session"],
		"category":        category,
	}
	priority := 10
	if category == "plugin" && m.Normal {
		delete(aps, "sound")
		priority = 5
	}
	if project := data["project"]; project != "" {
		aps["thread-id"] = data["hub"] + "/project/" + project
	}
	b, _ := json.Marshal(map[string]any{"aps": aps, "bonfire": data})
	return APNsPush{Payload: b, Type: "alert", Priority: priority, CollapseID: collapse, Expiration: now.Add(m.TTL)}
}
