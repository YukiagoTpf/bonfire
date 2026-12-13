import Foundation

// The fleet at a glance, outside the app: the iPhone's Live Activity and
// the home screen's widgets (docs/m4.md). Shared by the app, which sums up
// its hubs, and the widget extension, which shows the result; a hub pushes
// the same JSON to the activity (docs/protocol.md §13.5).

/// The three states a glance counts, most urgent first.
nonisolated enum GlanceKind: String, CaseIterable, Sendable {
    case needsYou = "needs_you"
    case working
    case unseen

    var label: String {
        switch self {
        case .needsYou: "待处理"
        case .working: "工作中"
        case .unseen: "新进展"
        }
    }
}

/// How the fleet stands: how many sessions need you, work, are done and
/// not seen, and the most pressing of them. The content-state of the Live
/// Activity; times are Unix seconds (docs/ui-research.md R22).
nonisolated struct Glance: Codable, Hashable, Sendable {
    var needsYou = 0
    var working = 0
    var unseen = 0
    var sessions: [GlanceSession] = []

    enum CodingKeys: String, CodingKey {
        case needsYou = "needs_you", working, unseen, sessions
    }

    init(needsYou: Int = 0, working: Int = 0, unseen: Int = 0, sessions: [GlanceSession] = []) {
        self.needsYou = needsYou
        self.working = working
        self.unseen = unseen
        self.sessions = sessions
    }

    /// Lenient: a field a hub leaves out is empty.
    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        needsYou = try c.decodeIfPresent(Int.self, forKey: .needsYou) ?? 0
        working = try c.decodeIfPresent(Int.self, forKey: .working) ?? 0
        unseen = try c.decodeIfPresent(Int.self, forKey: .unseen) ?? 0
        sessions = try c.decodeIfPresent([GlanceSession].self, forKey: .sessions) ?? []
    }

    /// Something works or needs you: the activity runs.
    var isActive: Bool { needsYou + working > 0 }

    func count(_ k: GlanceKind) -> Int {
        switch k {
        case .needsYou: needsYou
        case .working: working
        case .unseen: unseen
        }
    }

    /// The kinds there are, most urgent first, with how many.
    var kinds: [(kind: GlanceKind, count: Int)] {
        GlanceKind.allCases.map { ($0, count($0)) }.filter { $0.count > 0 }
    }

    /// The most pressing first: needs you, waiting longest; working,
    /// longest; done, latest. As the hub orders them.
    static func rank(_ sessions: [GlanceSession]) -> [GlanceSession] {
        sessions.sorted { a, b in
            let (ra, rb) = (a.kind.map(rankOf) ?? 9, b.kind.map(rankOf) ?? 9)
            if ra != rb { return ra < rb }
            if a.since != b.since { return a.kind == .unseen ? a.since > b.since : a.since < b.since }
            return a.session < b.session
        }
    }

    private static func rankOf(_ k: GlanceKind) -> Int { GlanceKind.allCases.firstIndex(of: k) ?? 9 }
}

/// One session in a glance (docs/protocol.md §13.5).
nonisolated struct GlanceSession: Codable, Hashable, Sendable, Identifiable {
    var hub = ""
    /// "machine/env/session".
    var session = ""
    var title = ""
    var machine = ""
    var agent = ""
    /// "needs_you", "working" or "unseen".
    var state = ""
    /// Needs you: the card's kind ("question", "plan", "permission", "dialog").
    var card = ""
    /// Working: the kind of tool it runs ("read", "edit", "run", ...);
    /// empty while it thinks or writes.
    var tool = ""
    /// The card's question, the tool's command or path, or the last answer.
    var text = ""
    /// Since when, in Unix seconds: the card came, the turn started, the
    /// turn ended.
    var since: Int64 = 0

    enum CodingKeys: String, CodingKey {
        case hub, session, title, machine, agent, state, card, tool, text, since
    }

    init(hub: String = "", session: String = "", title: String = "", machine: String = "", agent: String = "",
         state: String = "", card: String = "", tool: String = "", text: String = "", since: Int64 = 0) {
        (self.hub, self.session, self.title, self.machine, self.agent) = (hub, session, title, machine, agent)
        (self.state, self.card, self.tool, self.text, self.since) = (state, card, tool, text, since)
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        func s(_ k: CodingKeys) throws -> String { try c.decodeIfPresent(String.self, forKey: k) ?? "" }
        (hub, session, title, machine, agent) = (try s(.hub), try s(.session), try s(.title), try s(.machine), try s(.agent))
        (state, card, tool, text) = (try s(.state), try s(.card), try s(.tool), try s(.text))
        since = try c.decodeIfPresent(Int64.self, forKey: .since) ?? 0
    }

    var id: String { hub + "|" + session }
    var kind: GlanceKind? { GlanceKind(rawValue: state) }
    var sinceDate: Date? { since > 0 ? Date(timeIntervalSince1970: TimeInterval(since)) : nil }

    /// Opens the session in the app: bonfire://warp/<hub>/<machine>/<env>/<session>.
    var url: URL? { warpURL(hub: hub, session: session) }

    /// What it is doing or waiting for, in a line.
    var line: String {
        switch kind {
        case .needsYou:
            let head = cardHeadline(card, agent: agent)
            return text.isEmpty ? head : "\(head)：\(text)"
        case .working:
            return toolLine(tool, text)
        case .unseen:
            return text.isEmpty ? "做完了" : text
        case nil:
            return text
        }
    }
}

/// A link that opens a session ("machine/env/session") of a hub.
nonisolated func warpURL(hub: String, session: String) -> URL? {
    let path = ([hub] + session.split(separator: "/", maxSplits: 2).map(String.init))
        .map { $0.addingPercentEncoding(withAllowedCharacters: .urlPathAllowed) ?? $0 }
    return URL(string: "bonfire://warp/" + path.joined(separator: "/"))
}

/// What a tool call does, as the app says it: "运行 go test".
nonisolated func toolLine(_ tool: String, _ about: String) -> String {
    let file = about.split(separator: "/").last.map(String.init) ?? about
    switch tool {
    case "": return "思考中"
    case "read": return "读 \(file)"
    case "edit": return "改 \(file)"
    case "run": return "运行 \(about)"
    case "search": return "搜索 \(about)"
    case "web": return "上网查 \(about)"
    case "agent": return "子 agent：\(about)"
    case "tasks": return "更新待办"
    default: return "调用 \(about)"
    }
}

/// The symbol of a kind of tool call.
nonisolated func toolSymbolName(_ tool: String) -> String {
    switch tool {
    case "": BonfireIcon.thinking.systemName
    case "read": "doc.text"
    case "edit": "pencil"
    case "run": "terminal"
    case "search": "magnifyingglass"
    case "web": "globe"
    case "agent": "person.2"
    case "tasks": BonfireIcon.todo.systemName
    default: "wrench.and.screwdriver"
    }
}

/// What the widgets show: the app writes it to the App Group whenever its
/// fleets change, and the widgets read it (docs/m4.md).
nonisolated struct GlanceSnapshot: Codable, Hashable, Sendable {
    var glance = Glance()
    /// When it was written, Unix seconds.
    var at: Int64 = 0
    /// Some hub is out of reach: its sessions are left out.
    var partial = false
    /// Paired with no hub yet.
    var unpaired = false

    var date: Date { Date(timeIntervalSince1970: TimeInterval(at)) }
}

/// The snapshot's file in the container the app shares with its widgets.
nonisolated enum GlanceStore {
    /// The App Group, from the Info.plist: "group.<bundle id of the app>".
    static var group: String? { Bundle.main.object(forInfoDictionaryKey: "BonfireAppGroup") as? String }

    static var url: URL? {
        group.flatMap { FileManager.default.containerURL(forSecurityApplicationGroupIdentifier: $0) }?
            .appending(path: "glance.json")
    }

    static func read() -> GlanceSnapshot? {
        guard let url, let data = try? Data(contentsOf: url) else { return nil }
        return try? JSONDecoder().decode(GlanceSnapshot.self, from: data)
    }

    /// Writes the snapshot; false when it could not.
    @discardableResult
    static func write(_ s: GlanceSnapshot) -> Bool {
        guard let url, let data = try? JSONEncoder().encode(s) else { return false }
        return (try? data.write(to: url, options: [.atomic, .completeFileProtectionUntilFirstUserAuthentication])) != nil
    }

    /// The widgets' kind.
    static let widgetKind = "sessions"
}
