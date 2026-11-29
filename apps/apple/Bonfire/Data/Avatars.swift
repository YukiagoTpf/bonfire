import Foundation
import SwiftUI

/// Which of a session's two faces is the large one (docs/layout.md §5):
/// the task's emoji, or who does it. Chosen on each device.
enum AvatarMode: String, CaseIterable {
    case task, persona

    /// Where the choice is kept (UserDefaults).
    static let key = "avatars.mode"
}

/// The families of models a persona image stands for (docs/protocol.md
/// §5.3). The app alone names a session's family, from its model; the hub
/// only keeps one image per family. Change the table with the Android
/// app's.
enum PersonaFamilies {
    /// Beginnings of model names, top to bottom: the first that fits wins.
    /// "o" and a digit (o3, o4-mini) is GPT's too, and a Volcengine
    /// endpoint ("ep-" and a digit) Doubao's, checked apart.
    static let table: [(family: String, prefixes: [String])] = [
        ("claude", ["claude", "opus", "sonnet", "haiku"]),
        ("gpt", ["gpt", "chatgpt", "codex"]),
        ("deepseek", ["deepseek"]),
        ("gemini", ["gemini", "gemma"]),
        ("kimi", ["kimi", "moonshot"]),
        ("qwen", ["qwen", "qwq"]),
        ("glm", ["glm", "chatglm", "codegeex"]),
        ("grok", ["grok"]),
        ("mistral", ["mistral", "codestral", "devstral", "magistral", "ministral", "pixtral"]),
        ("llama", ["llama", "codellama"]),
        ("minimax", ["minimax", "abab"]),
        ("doubao", ["doubao", "seed"]),
    ]

    /// Providers named after their company, not their models.
    private static let providers = ["anthropic": "claude", "openai": "gpt", "google": "gemini"]

    /// Vendors' words looked for anywhere in a name nothing else knew
    /// (Bedrock's "us.anthropic.claude-…"), in this order.
    private static let words: [(word: String, family: String)] = [
        ("claude", "claude"), ("anthropic", "claude"), ("gpt", "gpt"), ("openai", "gpt"),
        ("deepseek", "deepseek"), ("gemini", "gemini"), ("kimi", "kimi"), ("moonshot", "kimi"),
        ("qwen", "qwen"), ("glm", "glm"), ("zhipu", "glm"), ("grok", "grok"), ("minimax", "minimax"),
        ("mistral", "mistral"), ("llama", "llama"), ("doubao", "doubao"),
    ]

    /// The family of models no rule knows; it may have a picture too.
    static let other = "other"

    /// Reserved hub persona key for the Fire Keeper avatar (docs/layout.md 12.3).
    nonisolated static let fireKeeper = "fire_keeper"

    /// What the settings offer before anything is imported.
    static let common = ["claude", "gpt", "deepseek", "gemini", "kimi", "qwen", "glm", "grok"]

    private static let names = [
        "claude": "Claude", "gpt": "GPT", "deepseek": "DeepSeek", "gemini": "Gemini", "kimi": "Kimi",
        "qwen": "Qwen", "glm": "GLM", "grok": "Grok", "mistral": "Mistral", "llama": "Llama", "minimax": "MiniMax",
        "doubao": "豆包", other: "其它模型", fireKeeper: "Fire Keeper",
    ]

    /// A session's family by its model as its agent names it
    /// ("claude-opus-5-5[1m]", "deepseek/deepseek-v4-pro"): by the name,
    /// else the providers before it, nearest first, else a vendor's word
    /// anywhere in it; else "other". Claude Code runs any model through a
    /// gateway: one no rule knows is not taken for Claude. Only with no
    /// model yet (or Claude's "default") by the agent.
    static func family(model: String, agent: String) -> String {
        let m = bare(model)
        if m.isEmpty || m == "default" {
            switch agent {
            case "claude": return "claude"
            case "codex": return "gpt"
            default: return other
            }
        }
        let parts = m.split(separator: "/", omittingEmptySubsequences: false).map(String.init)
        if let f = byPrefix(parts[parts.count - 1]) { return f }
        // "moonshot/k2", "openrouter/anthropic/…".
        for p in parts.dropLast().reversed() {
            if let f = providers[p] ?? byPrefix(p) { return f }
        }
        if let w = words.first(where: { m.contains($0.word) }) { return w.family }
        return other
    }

    /// The model's name lower-cased, without the window after it
    /// ("claude-opus-5-5[1m]").
    private static func bare(_ model: String) -> String {
        var m = model.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        if m.hasSuffix("]"), let i = m.lastIndex(of: "["), !m[i...].dropLast().contains("]") {
            m = m[..<i].trimmingCharacters(in: .whitespacesAndNewlines)
        }
        return m
    }

    private static func byPrefix(_ name: String) -> String? {
        for row in table {
            if row.prefixes.contains(where: { name.hasPrefix($0) }) { return row.family }
            if row.family == "gpt", name.hasPrefix("o"), startsWithDigit(name.dropFirst()) { return "gpt" }
            if row.family == "doubao", name.hasPrefix("ep-"), startsWithDigit(name.dropFirst(3)) { return "doubao" }
        }
        return nil
    }

    private static func startsWithDigit(_ s: Substring) -> Bool {
        guard let c = s.first else { return false }
        return c.isASCII && c.isNumber
    }

    /// How the app names a family: "GPT", "DeepSeek", "豆包"; one it does
    /// not know, as the hub has it.
    static func name(_ family: String) -> String { names[family] ?? family }

    /// Each family's colour, as its persona pictures' backgrounds: the ring
    /// around a small persona badge, so a 20 pt one still tells its family
    /// (docs/layout.md §5). The same on Android.
    private static let colors: [String: UInt32] = [
        "claude": 0xD97757, "gpt": 0x10A37F, "deepseek": 0x4D6BFE, "gemini": 0xA8B8FF,
        "kimi": 0x1B2A55, "qwen": 0x615CED, "glm": 0xDDE3EA, "grok": 0x26262A,
        "minimax": 0xF0447A, "mistral": 0xFFB000, "llama": 0x9FD4F5, "doubao": 0x00C2CC,
        "other": 0x8C8279,
    ]

    /// A family's colour; nil for one the app does not know.
    static func color(_ family: String) -> Color? {
        colors[family].map { v in
            Color(red: Double(v >> 16 & 0xFF) / 255, green: Double(v >> 8 & 0xFF) / 255, blue: Double(v & 0xFF) / 255)
        }
    }

    /// What a session's persona is called on its initial's circle: its
    /// family's name; for "other", the model's own name when it has one.
    static func label(model: String, agent: String) -> String {
        let f = family(model: model, agent: agent)
        guard f == other else { return name(f) }
        let base = bare(model).split(separator: "/").last.map(String.init) ?? ""
        return base.isEmpty || base == "default" ? name(other) : base
    }

    /// A family's key as the hub takes it: a lowercase letter or digit,
    /// then those, ".", "_" and "-", at most 32.
    static func isValidKey(_ s: String) -> Bool {
        guard let first = s.unicodeScalars.first, s.utf8.count <= 32 else { return false }
        func plain(_ u: Unicode.Scalar) -> Bool { ("a"..."z").contains(u) || ("0"..."9").contains(u) }
        return plain(first) && s.unicodeScalars.allSatisfy { plain($0) || $0 == "." || $0 == "_" || $0 == "-" }
    }
}

// MARK: - One emoji

/// Whether s is one emoji as the hub takes it for a session's face
/// (docs/protocol.md §5.2, protocol.ValidEmoji): a pictograph with maybe a
/// presentation selector and a skin tone, several joined by ZWJ (👩‍💻), a
/// flag, or a keycap (#️⃣). Words and two emoji side by side are not.
func isOneEmoji(_ s: String) -> Bool {
    guard !s.isEmpty, s.utf8.count <= 64 else { return false }
    let rs = s.unicodeScalars.map(\.value)
    if Emoji.isRegional(rs[0]) { return rs.count == 2 && Emoji.isRegional(rs[1]) }
    if Emoji.isKeycapBase(rs[0]) {
        var rest = rs.dropFirst()
        if rest.first == Emoji.vs16 { rest = rest.dropFirst() }
        return rest.count == 1 && rest.first == Emoji.keycap
    }
    var i = 0
    while true {
        // One element: a pictograph, its selectors and skin tone, its tags.
        guard i < rs.count, Emoji.isPictograph(rs[i]) else { return false }
        i += 1
        while i < rs.count && (rs[i] == Emoji.vs15 || rs[i] == Emoji.vs16 || Emoji.isSkinTone(rs[i])) { i += 1 }
        if i < rs.count && Emoji.isTag(rs[i]) {
            while i < rs.count && Emoji.isTag(rs[i]) { i += 1 }
            guard i < rs.count, rs[i] == Emoji.cancelTag else { return false }
            i += 1
        }
        if i == rs.count { return true }
        guard rs[i] == Emoji.zwj else { return false }
        i += 1
    }
}

private enum Emoji {
    static let zwj: UInt32 = 0x200D
    static let vs15: UInt32 = 0xFE0E
    static let vs16: UInt32 = 0xFE0F
    static let keycap: UInt32 = 0x20E3
    static let cancelTag: UInt32 = 0xE007F

    /// About Unicode's Extended_Pictographic, as the hub has it.
    static let pictographs: [ClosedRange<UInt32>] = [
        0x00A9...0x00A9, 0x00AE...0x00AE, 0x203C...0x203C, 0x2049...0x2049,
        0x2122...0x2122, 0x2139...0x2139, 0x2194...0x2199, 0x21A9...0x21AA,
        0x231A...0x231B, 0x2328...0x2328, 0x2388...0x2388, 0x23CF...0x23CF,
        0x23E9...0x23F3, 0x23F8...0x23FA, 0x24C2...0x24C2, 0x25AA...0x25AB,
        0x25B6...0x25B6, 0x25C0...0x25C0, 0x25FB...0x25FE, 0x2600...0x27BF,
        0x2934...0x2935, 0x2B05...0x2B07, 0x2B1B...0x2B1C, 0x2B50...0x2B50,
        0x2B55...0x2B55, 0x3030...0x3030, 0x303D...0x303D, 0x3297...0x3297,
        0x3299...0x3299, 0x1F000...0x1F1E5, 0x1F200...0x1FAFF, 0x1FC00...0x1FFFD,
    ]

    static func isPictograph(_ r: UInt32) -> Bool { pictographs.contains { $0.contains(r) } }
    static func isRegional(_ r: UInt32) -> Bool { (0x1F1E6...0x1F1FF).contains(r) }
    static func isSkinTone(_ r: UInt32) -> Bool { (0x1F3FB...0x1F3FF).contains(r) }
    static func isTag(_ r: UInt32) -> Bool { (0xE0020...0xE007E).contains(r) }
    static func isKeycapBase(_ r: UInt32) -> Bool { r == 0x23 || r == 0x2A || (0x30...0x39).contains(r) }
}

/// The emoji the picker offers first: what a task is like, light to tense.
let commonEmoji = [
    "🚨", "🔥", "🐛", "🩹", "🧯", "⏱️", "🚀", "✨",
    "🧩", "🛠️", "🔧", "🧪", "🔍", "🧹", "♻️", "📦",
    "🎨", "📝", "📚", "📊", "🌐", "📱", "🔒", "🗄️",
    "🤖", "🧠", "💡", "🎯", "🧭", "🌱", "🐢", "☕",
]
