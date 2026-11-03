import Foundation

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
    /// "o" and a digit (o3, o4-mini) is GPT's too, checked apart.
    static let table: [(family: String, prefixes: [String])] = [
        ("claude", ["claude", "opus", "sonnet", "haiku"]),
        ("gpt", ["gpt", "chatgpt", "codex"]),
        ("deepseek", ["deepseek"]),
        ("gemini", ["gemini", "gemma"]),
        ("kimi", ["kimi", "moonshot"]),
        ("qwen", ["qwen", "qwq"]),
        ("glm", ["glm", "chatglm"]),
        ("grok", ["grok"]),
        ("mistral", ["mistral", "codestral", "devstral", "magistral"]),
        ("llama", ["llama"]),
        ("minimax", ["minimax"]),
    ]

    /// Providers named after their company, not their models.
    private static let providers = ["anthropic": "claude", "openai": "gpt", "google": "gemini"]

    /// What the settings offer before anything is imported.
    static let common = ["claude", "gpt", "deepseek", "gemini", "kimi", "qwen", "glm", "grok"]

    private static let names = [
        "claude": "Claude", "gpt": "GPT", "deepseek": "DeepSeek", "gemini": "Gemini", "kimi": "Kimi",
        "qwen": "Qwen", "glm": "GLM", "grok": "Grok", "mistral": "Mistral", "llama": "Llama", "minimax": "MiniMax",
    ]

    /// A session's family by its model ("claude-opus-5-5[1m]",
    /// "deepseek/deepseek-v4-pro"), else by its agent; nil when neither
    /// tells.
    static func family(model: String, agent: String) -> String? {
        var m = model.trimmingCharacters(in: .whitespaces).lowercased()
        // "claude-opus-5-5[1m]": the window is not part of the name.
        if m.hasSuffix("]"), let i = m.lastIndex(of: "[") { m = String(m[..<i]) }
        // "openai/gpt-5": the provider comes off first, and counts only
        // when the name does not tell.
        var providers: [String] = []
        if let slash = m.lastIndex(of: "/") {
            providers = m[..<slash].split(separator: "/").reversed().map(String.init)
            m = String(m[m.index(after: slash)...])
        }
        if let f = byPrefix(m) { return f }
        for p in providers {
            if let f = self.providers[p] ?? byPrefix(p) { return f }
        }
        switch agent {
        case "claude": return "claude"
        case "codex": return "gpt"
        default: return nil
        }
    }

    private static func byPrefix(_ name: String) -> String? {
        guard !name.isEmpty else { return nil }
        for row in table {
            if row.prefixes.contains(where: { name.hasPrefix($0) }) { return row.family }
            if row.family == "gpt", name.first == "o", let d = name.dropFirst().first, d.isASCII, d.isNumber { return "gpt" }
        }
        return nil
    }

    /// How the app names a family: "GPT", "DeepSeek"; one it does not
    /// know, as the hub has it.
    static func name(_ family: String) -> String { names[family] ?? family }

    /// What a session's persona is called when it has no family: its
    /// model's name, else its agent's.
    static func label(model: String, agent: String) -> String {
        if let f = family(model: model, agent: agent) { return name(f) }
        let base = model.split(separator: "/").last.map(String.init) ?? ""
        return base.isEmpty ? agentLabel(agent) : base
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
