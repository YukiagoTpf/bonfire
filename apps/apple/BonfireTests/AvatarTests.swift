import Foundation
import ImageIO
import Testing
import UIKit
@testable import Bonfire

struct AvatarTests {
    // docs/protocol.md §5.3; the same cases as the Android app's
    // (AvatarsTest.kt), then a few more.
    @Test(arguments: [
        ("claude-opus-5-5[1m]", "claude"),
        ("Claude-Sonnet-4", "claude"),
        ("opus", "claude"),
        ("haiku", "claude"),
        ("gpt-5.5-codex", "gpt"),
        ("chatgpt-4o-latest", "gpt"),
        ("codex-mini", "gpt"),
        ("o3", "gpt"),
        ("o4-mini", "gpt"),
        ("deepseek/deepseek-v4-pro", "deepseek"),
        ("deepseek-chat", "deepseek"),
        ("gemini-3-pro", "gemini"),
        ("google/gemma-3", "gemini"),
        ("kimi-k2", "kimi"),
        ("moonshot-v1-8k", "kimi"),
        ("qwen3-coder", "qwen"),
        ("qwq-32b", "qwen"),
        ("glm-4.6", "glm"),
        ("chatglm3", "glm"),
        ("grok-4", "grok"),
        ("mistral-large", "mistral"),
        ("devstral-small", "mistral"),
        ("llama-4-maverick", "llama"),
        ("MiniMax-M2", "minimax"),
        // OpenRouter's names: the provider goes first.
        ("openai/gpt-5", "gpt"),
        ("openrouter/qwen/qwen3-max", "qwen"),
        // More.
        ("  Claude-Opus-5-5 [1m] ", "claude"),
        ("pixtral-large", "mistral"),
        ("seed-oss-36b", "doubao"),
        ("openrouter/anthropic/claude-sonnet-4-5", "claude"),
    ])
    func familyByModel(model: String, family: String) {
        #expect(PersonaFamilies.family(model: model, agent: "pi") == family)
    }

    @Test func familyByProviderThenAgent() {
        // The model's name says nothing; the provider does, nearest first.
        #expect(PersonaFamilies.family(model: "moonshot/k2", agent: "pi") == "kimi")
        #expect(PersonaFamilies.family(model: "moonshotai/k2", agent: "pi") == "kimi")
        #expect(PersonaFamilies.family(model: "anthropic/next", agent: "pi") == "claude")
        #expect(PersonaFamilies.family(model: "openai/next", agent: "pi") == "gpt")
        #expect(PersonaFamilies.family(model: "google/next", agent: "pi") == "gemini")
        #expect(PersonaFamilies.family(model: "openrouter/anthropic/next", agent: "pi") == "claude")
        #expect(PersonaFamilies.family(model: "openai/anthropic/next", agent: "pi") == "claude")
        #expect(PersonaFamilies.family(model: "openrouter/moonshotai/k2", agent: "pi") == "kimi")
        // No model yet: the agent.
        #expect(PersonaFamilies.family(model: "", agent: "claude") == "claude")
        #expect(PersonaFamilies.family(model: "default", agent: "claude") == "claude")
        #expect(PersonaFamilies.family(model: "", agent: "codex") == "gpt")
        #expect(PersonaFamilies.family(model: "", agent: "pi") == "other")
        // A model no rule knows is not taken for Claude, even in Claude
        // Code: it is a harness that runs any model through a gateway.
        #expect(PersonaFamilies.family(model: "some-gateway-model", agent: "claude") == "other")
        #expect(PersonaFamilies.family(model: "local/my-model", agent: "pi") == "other")
        // "o" alone is not OpenAI's.
        #expect(PersonaFamilies.family(model: "olmo-2", agent: "pi") == "other")
        #expect(PersonaFamilies.family(model: "ep-x", agent: "pi") == "other")
    }

    @Test(arguments: [
        ("deepseek/deepseek-v4-pro", "deepseek"),
        ("us.anthropic.claude-sonnet-4-5-20250929-v1:0", "claude"),
        ("ep-20250101123456-abcde", "doubao"),
        ("doubao-seed-1-6", "doubao"),
        ("codegeex-4", "glm"),
        ("abab6.5s-chat", "minimax"),
        ("codellama-70b", "llama"),
        ("MiniMax-M2", "minimax"),
        ("ministral-8b", "mistral"),
        ("opusplan", "claude"),
        // A vendor's word anywhere, in the table's order.
        ("my-zhipu-model", "glm"),
        ("x.openai.y", "gpt"),
    ])
    func familiesSeenThroughGateways(model: String, family: String) {
        #expect(PersonaFamilies.family(model: model, agent: "claude") == family)
    }

    @Test func familyNames() {
        #expect(PersonaFamilies.name("claude") == "Claude")
        #expect(PersonaFamilies.name("gpt") == "GPT")
        #expect(PersonaFamilies.name("deepseek") == "DeepSeek")
        #expect(PersonaFamilies.name("minimax") == "MiniMax")
        #expect(PersonaFamilies.name("doubao") == "豆包")
        #expect(PersonaFamilies.name("other") == "其它模型")
        #expect(PersonaFamilies.name("my-model") == "my-model")
        // On a family's circle: its name; "other" by the model's own.
        #expect(PersonaFamilies.label(model: "claude-opus-5-5", agent: "claude") == "Claude")
        #expect(PersonaFamilies.label(model: "acme/mystery-1[1m]", agent: "pi") == "mystery-1")
        #expect(PersonaFamilies.label(model: "", agent: "pi") == "其它模型")
        // Every family offered at first is one of the table's, and a key the hub takes.
        #expect(PersonaFamilies.common.allSatisfy { f in PersonaFamilies.table.contains { $0.family == f } })
        #expect(PersonaFamilies.common.allSatisfy(PersonaFamilies.isValidKey))
        #expect(PersonaFamilies.isValidKey(PersonaFamilies.other))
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

    @Test func namingASession() {
        let key = "my-mac/native/a"
        let f = Fleet().applying(.with {
            $0.rev = 1
            $0.full = true
            $0.sessions = [.with {
                $0.ref = .with { $0.machineID = "my-mac"; $0.envID = "native"; $0.sessionID = "a" }
                $0.title = "guess the teacher"
                $0.agentTitle = "guess the teacher"
            }]
        })
        let mine = f.naming("deploy the gateway", for: key)
        #expect(mine.sessions[key]?.title == "deploy the gateway")
        #expect(mine.sessions[key]?.titleByUser == true)
        #expect(mine.sessions[key]?.agentTitle == "guess the teacher")
        let back = mine.naming("", for: key)
        #expect(back.sessions[key]?.title == "guess the teacher")
        #expect(back.sessions[key]?.titleByUser == false)
        #expect(f.naming("x", for: "my-mac/native/b") == f)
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

    @Test func fireKeeperSquareCropAndPrepare() throws {
        #expect(PersonaFamilies.fireKeeper == "fire_keeper")
        #expect(PersonaFamilies.isValidKey(PersonaFamilies.fireKeeper))

        // Center-crop square rects for landscape, portrait, and square images.
        #expect(Personas.squareCropRect(width: 3000, height: 2000) == CGRect(x: 500, y: 0, width: 2000, height: 2000))
        #expect(Personas.squareCropRect(width: 1200, height: 2400) == CGRect(x: 0, y: 600, width: 1200, height: 1200))
        #expect(Personas.squareCropRect(width: 512, height: 512) == CGRect(x: 0, y: 0, width: 512, height: 512))

        // Non-square photo is center-cropped to a 512×512 square under 512 KB.
        let wide = try #require(picture(width: 1500, height: 900, opaque: true).jpegData(compressionQuality: 1))
        let sq = try Personas.prepareSquare(wide)
        #expect(sq.mime == "image/jpeg")
        #expect(sq.data.count <= Personas.maxBytes)
        let dims = try pixelSize(sq.data)
        #expect(dims.width == 512 && dims.height == 512)

        // Fire Keeper is excluded from the model-family list in AvatarSettings.
        let listed = AvatarSettings.modelFamilies(hubPersonaKeys: ["fire_keeper", "claude", "mistral", "other"], added: ["fire_keeper", "llama"])
        #expect(!listed.contains(PersonaFamilies.fireKeeper))
        #expect(listed.contains("claude"))
        #expect(listed.contains("mistral"))
        #expect(listed.contains("llama"))
        #expect(listed.last == "llama")
    }

    @Test func fireKeeperAvatarSourceSelection() {
        #expect(Personas.resolveFireKeeperAvatar(custom: nil) == .appIcon)
        let sample = picture(width: 64, height: 64, opaque: true)
        #expect(Personas.resolveFireKeeperAvatar(custom: sample) == .custom)

        let p1 = Persona.with { $0.family = PersonaFamilies.fireKeeper; $0.imageID = "img-1" }
        let p2 = Persona.with { $0.family = PersonaFamilies.fireKeeper; $0.imageID = "img-2" }
        let entries: [(hubId: String, personas: [String: Persona])] = [
            ("hub-a", ["claude": .with { $0.family = "claude"; $0.imageID = "c1" }]),
            ("hub-b", [PersonaFamilies.fireKeeper: p2]),
        ]
        #expect(Personas.selectFireKeeperPersona(from: entries, preferredHubId: "hub-a")?.hubId == "hub-b")
        #expect(Personas.selectFireKeeperPersona(from: [("hub-a", [PersonaFamilies.fireKeeper: p1]), ("hub-b", [PersonaFamilies.fireKeeper: p2])], preferredHubId: "hub-a")?.persona.imageID == "img-1")
        #expect(Personas.selectFireKeeperPersona(from: [("hub-a", [:])], preferredHubId: "hub-a") == nil)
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
        let dims = try pixelSize(data)
        return max(dims.width, dims.height)
    }

    private func pixelSize(_ data: Data) throws -> (width: Int, height: Int) {
        let src = try #require(CGImageSourceCreateWithData(data as CFData, nil))
        let props = try #require(CGImageSourceCopyPropertiesAtIndex(src, 0, nil) as? [CFString: Any])
        let w = props[kCGImagePropertyPixelWidth] as? Int ?? 0
        let h = props[kCGImagePropertyPixelHeight] as? Int ?? 0
        return (w, h)
    }
}
