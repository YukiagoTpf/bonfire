import Foundation
import ImageIO
import Testing
import UIKit
@testable import Bonfire

struct AvatarTests {
    // docs/protocol.md §5.3.
    @Test(arguments: [
        ("claude-opus-5-5[1m]", "claude", "claude"),
        ("Claude-Sonnet-4-5", "", "claude"),
        ("opus", "", "claude"),
        ("haiku-4-5", "", "claude"),
        ("gpt-5.5-codex", "codex", "gpt"),
        ("chatgpt-4o-latest", "", "gpt"),
        ("codex-mini-latest", "", "gpt"),
        ("o3", "", "gpt"),
        ("o4-mini", "", "gpt"),
        ("deepseek-v4-pro", "pi", "deepseek"),
        ("deepseek/deepseek-v4-pro", "pi", "deepseek"),
        ("openai/gpt-5", "pi", "gpt"),
        ("openrouter/qwen3-coder", "pi", "qwen"),
        ("qwq-32b", "pi", "qwen"),
        ("gemma-3-27b", "pi", "gemini"),
        ("gemini-3-pro", "pi", "gemini"),
        ("kimi-k2", "pi", "kimi"),
        ("chatglm-6b", "pi", "glm"),
        ("glm-4.6", "pi", "glm"),
        ("grok-4", "pi", "grok"),
        ("devstral-small", "pi", "mistral"),
        ("llama-4-maverick", "pi", "llama"),
        ("minimax-m2", "pi", "minimax"),
        // The provider counts when the name does not tell.
        ("moonshot/k2", "pi", "kimi"),
        ("moonshotai/k2", "pi", "kimi"),
        ("anthropic/some-model", "pi", "claude"),
        ("openai/some-model", "pi", "gpt"),
        ("google/some-model", "pi", "gemini"),
        // Several providers: the name is the last part; the providers
        // count nearest first.
        ("openrouter/anthropic/claude-sonnet-4-5", "pi", "claude"),
        ("openrouter/anthropic/some-model", "pi", "claude"),
        ("openrouter/moonshotai/k2", "pi", "kimi"),
        ("openai/anthropic/some-model", "pi", "claude"),
        // Then the agent.
        ("", "claude", "claude"),
        ("", "codex", "gpt"),
        ("mystery-1", "claude", "claude"),
    ])
    func familyByModel(model: String, agent: String, family: String) {
        #expect(PersonaFamilies.family(model: model, agent: agent) == family)
    }

    @Test func noFamily() {
        #expect(PersonaFamilies.family(model: "", agent: "pi") == nil)
        #expect(PersonaFamilies.family(model: "mystery-1", agent: "pi") == nil)
        // "o" and a letter is no GPT.
        #expect(PersonaFamilies.family(model: "olmo-2", agent: "pi") == nil)
        #expect(PersonaFamilies.family(model: "acme/mystery", agent: "pi") == nil)
    }

    @Test func familyNames() {
        #expect(PersonaFamilies.name("gpt") == "GPT")
        #expect(PersonaFamilies.name("deepseek") == "DeepSeek")
        #expect(PersonaFamilies.name("test") == "test")
        #expect(PersonaFamilies.label(model: "claude-opus-5-5", agent: "claude") == "Claude")
        #expect(PersonaFamilies.label(model: "acme/mystery-1", agent: "pi") == "mystery-1")
        #expect(PersonaFamilies.label(model: "", agent: "pi") == "Pi")
        // Every family offered at first is one of the table's.
        #expect(PersonaFamilies.common.allSatisfy { f in PersonaFamilies.table.contains { $0.family == f } })
    }

    @Test func familyKeys() {
        for good in ["claude", "gpt", "test", "4o", "my.family_x-1", String(repeating: "a", count: 32)] {
            #expect(PersonaFamilies.isValidKey(good), "\(good)")
        }
        for bad in ["", "Claude", "-gpt", ".x", "a b", "家族", "a/b", String(repeating: "a", count: 33)] {
            #expect(!PersonaFamilies.isValidKey(bad), "\(bad)")
        }
    }

    // As protocol.ValidEmoji (internal/protocol/emoji_test.go).
    @Test func oneEmoji() {
        let good = [
            "🚨", "☕", "🧩", "⏱️", "⏱", "❤️", "✅", "🔥",
            "👍🏽", "👩‍💻", "🏃🏽‍♀️", "🧑🏻‍🤝‍🧑🏼", "🏳️‍🌈", "🇯🇵", "#️⃣", "1⃣",
            "\u{1F3F4}\u{E0067}\u{E0062}\u{E0073}\u{E0063}\u{E0074}\u{E007F}",
            "©️",
        ]
        for s in good { #expect(isOneEmoji(s), "\(s)") }
        let bad = [
            "", "a", "1", "#", "ok", "🚨 urgent", "🚨🔥", "🚨\n", " 🚨", "修", "🇯", "🇯🇵🇺🇸",
            "\u{200D}🚨", "🚨\u{200D}", "#️", "\u{1F3F4}\u{E0067}",
            "👩‍💻‍👩‍💻‍👩‍💻‍👩‍💻‍👩‍💻‍👩‍💻",
        ]
        for s in bad { #expect(!isOneEmoji(s), "\(s)") }
        #expect(commonEmoji.allSatisfy(isOneEmoji))
        #expect(Set(commonEmoji).count == commonEmoji.count)
    }

    @Test func fleetKeepsPersonas() throws {
        let claude = Persona.with { $0.family = "claude"; $0.imageID = "a1"; $0.mime = "image/png"; $0.size = 10; $0.rev = 2 }
        let gpt = Persona.with { $0.family = "gpt"; $0.imageID = "b2"; $0.mime = "image/jpeg"; $0.size = 20; $0.rev = 3 }
        var f = Fleet().applying(.with { $0.rev = 3; $0.full = true; $0.personas = [claude, gpt] })
        #expect(f.personas.keys.sorted() == ["claude", "gpt"])

        // A new image, and one deleted.
        f = f.applying(.with {
            $0.rev = 5
            $0.personas = [.with { $0.family = "claude"; $0.imageID = "c3"; $0.rev = 4 }]
            $0.deleted = [.with { $0.kind = "persona"; $0.key = "gpt" }]
        })
        #expect(f.personas["claude"]?.imageID == "c3")
        #expect(f.personas["gpt"] == nil)

        // Through the cache and back.
        let data: Data = try f.toUpdate().serializedBytes()
        #expect(Fleet().applying(try .init(serializedBytes: data)) == f)

        // A full update starts over.
        f = f.applying(.with { $0.rev = 9; $0.full = true })
        #expect(f.personas.isEmpty)
    }

    @Test func pickingAnEmoji() {
        let key = "my-mac/native/a"
        let f = Fleet().applying(.with {
            $0.rev = 1
            $0.full = true
            $0.sessions = [.with {
                $0.ref = .with { $0.machineID = "my-mac"; $0.envID = "native"; $0.sessionID = "a" }
                $0.emoji = "🧩"
                $0.agentEmoji = "🧩"
            }]
        })
        let mine = f.pickingEmoji("🚨", for: key)
        #expect(mine.sessions[key]?.emoji == "🚨")
        #expect(mine.sessions[key]?.emojiByUser == true)
        #expect(mine.sessions[key]?.agentEmoji == "🧩")
        let back = mine.pickingEmoji("", for: key)
        #expect(back.sessions[key]?.emoji == "🧩")
        #expect(back.sessions[key]?.emojiByUser == false)
        // No such session: nothing changes.
        #expect(f.pickingEmoji("🚨", for: "my-mac/native/b") == f)
    }

    @Test func preparesPictures() throws {
        // A large photo: a JPEG within the hub's limits, without its size.
        let photo = try #require(picture(width: 3000, height: 2000, opaque: true).jpegData(compressionQuality: 1))
        let p = try Personas.prepare(photo)
        #expect(p.mime == "image/jpeg")
        #expect(p.data.count <= Personas.maxBytes)
        #expect(try longerSide(p.data) <= 512)

        // Transparency stays PNG.
        let clear = try #require(picture(width: 800, height: 800, opaque: false).pngData())
        let c = try Personas.prepare(clear)
        #expect(c.mime == "image/png")
        #expect(c.data.count <= Personas.maxBytes)
        #expect(try longerSide(c.data) <= 512)

        #expect(throws: HubError.self) { try Personas.prepare(Data("not a picture".utf8)) }
    }

    /// Noise, so that it does not compress to nothing.
    private func picture(width: Int, height: Int, opaque: Bool) -> UIImage {
        let format = UIGraphicsImageRendererFormat()
        format.scale = 1
        format.opaque = opaque
        return UIGraphicsImageRenderer(size: CGSize(width: width, height: height), format: format).image { ctx in
            var rng = SystemRandomNumberGenerator()
            for y in stride(from: 0, to: height, by: 8) {
                for x in stride(from: 0, to: width, by: 8) {
                    UIColor(red: .random(in: 0...1, using: &rng), green: .random(in: 0...1, using: &rng),
                            blue: .random(in: 0...1, using: &rng), alpha: opaque ? 1 : .random(in: 0...1, using: &rng)).setFill()
                    ctx.fill(CGRect(x: x, y: y, width: 8, height: 8))
                }
            }
        }
    }

    private func longerSide(_ data: Data) throws -> Int {
        let src = try #require(CGImageSourceCreateWithData(data as CFData, nil))
        let props = try #require(CGImageSourceCopyPropertiesAtIndex(src, 0, nil) as? [CFString: Any])
        let w = props[kCGImagePropertyPixelWidth] as? Int ?? 0
        let h = props[kCGImagePropertyPixelHeight] as? Int ?? 0
        return max(w, h)
    }
}
