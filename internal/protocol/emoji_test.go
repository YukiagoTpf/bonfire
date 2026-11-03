package protocol

import (
	"testing"

	"google.golang.org/protobuf/proto"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// The avatar fields and messages survive the wire.
func TestAvatarMessagesRoundTrip(t *testing.T) {
	ref := &pb.SessionRef{MachineId: "m1", EnvId: "native", SessionId: "claude:s1"}
	for _, env := range []*pb.Envelope{
		{Id: 7, Body: &pb.Envelope_SetSessionEmoji{SetSessionEmoji: &pb.SetSessionEmoji{Session: ref, Emoji: "☕"}}},
		{Body: &pb.Envelope_FleetUpdate{FleetUpdate: &pb.FleetUpdate{
			Rev:      3,
			Sessions: []*pb.SessionSummary{{Ref: ref, Title: "fix the bug", Emoji: "☕", EmojiByUser: true, AgentEmoji: "🚨"}},
			Personas: []*pb.Persona{{Family: "claude", ImageId: "0123456789abcdef0123456789abcdef", Mime: "image/png", Size: 1234, UpdatedAtMs: 5, Rev: 3}},
			Deleted:  []*pb.Deleted{{Kind: "persona", Key: "gpt"}},
		}}},
		{Body: &pb.Envelope_SessionsReport{SessionsReport: &pb.SessionsReport{EnvId: "native", Sessions: []*pb.DaemonSession{
			{SessionId: "claude:s1", Title: "fix the bug", Emoji: "🚨", UserEmoji: "☕"},
		}}}},
	} {
		b, err := proto.Marshal(env)
		if err != nil {
			t.Fatal(err)
		}
		got := &pb.Envelope{}
		if err := proto.Unmarshal(b, got); err != nil || !proto.Equal(env, got) {
			t.Fatalf("round trip: %v %v", got, err)
		}
	}
}

func TestValidEmoji(t *testing.T) {
	good := []string{
		"🚨", "☕", "🧩", "⏱️", "⏱", "❤️", "✅", "🔥",
		"👍🏽",        // skin tone
		"👩‍💻",       // ZWJ
		"🏃🏽‍♀️",     // skin tone, ZWJ, selector
		"🧑🏻‍🤝‍🧑🏼",   // two skin tones
		"🏳️‍🌈",      // selector before ZWJ
		"🇯🇵",        // regional indicators
		"#️⃣", "1⃣", // keycaps
		"\U0001F3F4\U000E0067\U000E0062\U000E0073\U000E0063\U000E0074\U000E007F", // Scotland
		"©️",
	}
	for _, s := range good {
		if !ValidEmoji(s) {
			t.Errorf("%q should be one emoji", s)
		}
	}
	bad := []string{
		"", "a", "1", "#", "ok", "🚨 urgent", "🚨🔥", "🚨\n", " 🚨", "修", "🇯", "🇯🇵🇺🇸",
		"‍🚨", "🚨‍", "#️", "\U0001F3F4\U000E0067", "\xff",
		"👩‍💻‍👩‍💻‍👩‍💻‍👩‍💻‍👩‍💻‍👩‍💻", // too long
	}
	for _, s := range bad {
		if ValidEmoji(s) {
			t.Errorf("%q should not pass", s)
		}
	}
}
