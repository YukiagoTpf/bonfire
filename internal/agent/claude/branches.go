package claude

import (
	"bytes"
	"encoding/json"
)

// branches follows Claude's conversation tree (jsonl.Branches). Each
// record names its parent; going back to an earlier message (/rewind, Esc
// Esc) makes the next record's parent one from before that message, and
// the records in between are left behind. Parallel tool calls also point
// back, but only within a turn, never past its prompt.
type branches struct {
	at     map[string]int64 // record → offset of its line, on the main chain
	prev   string           // the latest record
	prompt int64            // offset of the latest prompt, -1 before any
}

func newBranches() *branches {
	b := &branches{}
	b.Reset()
	return b
}

func (b *branches) Reset() {
	b.at, b.prev, b.prompt = map[string]int64{}, "", -1
}

func (b *branches) See(line []byte, off int64) int64 {
	if !bytes.Contains(line, []byte(`"uuid"`)) {
		return -1
	}
	var r struct {
		Type        string  `json:"type"`
		UUID        string  `json:"uuid"`
		Parent      *string `json:"parentUuid"`
		IsSidechain bool    `json:"isSidechain"`
		IsMeta      bool    `json:"isMeta"`
		Message     *struct {
			Content json.RawMessage `json:"content"`
		} `json:"message"`
	}
	if json.Unmarshal(line, &r) != nil || r.UUID == "" || r.IsSidechain {
		return -1
	}
	left := int64(-1)
	// A compaction starts over (its logical parent is from before the
	// /compact that made it).
	if r.Parent != nil && *r.Parent != b.prev {
		if from, ok := b.at[*r.Parent]; ok && from < b.prompt {
			left = b.after(from)
		}
	}
	b.at[r.UUID], b.prev = off, r.UUID
	if r.Type == "user" && !r.IsMeta && r.Message != nil && saysSomething(r.Message.Content) {
		b.prompt = off
	}
	return left
}

// after is the first record seen after the one at from.
func (b *branches) after(from int64) int64 {
	first := int64(-1)
	for _, o := range b.at {
		if o > from && (first < 0 || o < first) {
			first = o
		}
	}
	return first
}

// saysSomething tells a message with words in it from one of tool results.
func saysSomething(content json.RawMessage) bool {
	var s string
	if json.Unmarshal(content, &s) == nil {
		return true
	}
	var blocks []struct {
		Type string `json:"type"`
	}
	json.Unmarshal(content, &blocks)
	for _, b := range blocks {
		if b.Type == "text" {
			return true
		}
	}
	return false
}
