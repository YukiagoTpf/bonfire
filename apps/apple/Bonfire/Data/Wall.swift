import Foundation
import Observation

/*
 * The Now tab as mission control (docs/layout.md §10): a wall of tiles, or
 * the same tiles in columns by stage. What goes where is worked out here,
 * apart from the views, so it can be tested.
 */

/// The wall or the board.
enum NowLayout: String, CaseIterable {
    case wall, board
}

/// How the wall groups what works, finished unseen and waits.
enum WallGrouping: String, CaseIterable {
    case machine, project, none

    var label: String {
        switch self {
        case .machine: "按电脑"
        case .project: "按项目"
        case .none: "不分组"
        }
    }
}

/// The Now tab's choices and pins, on this device (docs/layout.md §10.4).
@Observable
final class WallSettings {
    var layout: NowLayout { didSet { defaults.set(layout.rawValue, forKey: Self.layoutKey) } }
    var grouping: WallGrouping { didSet { defaults.set(grouping.rawValue, forKey: Self.groupingKey) } }
    /// Columns of tiles on a phone: 1 (big previews), 2, 3 (title, state,
    /// progress only). A wide window takes as many as fit.
    var density: Int { didSet { defaults.set(density, forKey: Self.densityKey) } }
    /// Pinned sessions (HubSession.id), in the order they were pinned.
    private(set) var pinned: [String]

    @ObservationIgnored private let defaults: UserDefaults
    private static let layoutKey = "now.layout"
    private static let groupingKey = "now.grouping"
    private static let densityKey = "now.density"
    private static let pinnedKey = "now.pinned"

    init(defaults: UserDefaults = .standard) {
        self.defaults = defaults
        layout = defaults.string(forKey: Self.layoutKey).flatMap(NowLayout.init) ?? .wall
        grouping = defaults.string(forKey: Self.groupingKey).flatMap(WallGrouping.init) ?? .machine
        let d = defaults.integer(forKey: Self.densityKey)
        density = (1...3).contains(d) ? d : 2
        pinned = defaults.stringArray(forKey: Self.pinnedKey) ?? []
    }

    func isPinned(_ id: String) -> Bool { pinned.contains(id) }

    func togglePin(_ id: String) {
        if let i = pinned.firstIndex(of: id) { pinned.remove(at: i) } else { pinned.append(id) }
        defaults.set(pinned, forKey: Self.pinnedKey)
    }
}

/// Tiles under one heading of the wall: a machine, a project, or, not
/// grouped, all of them under none.
struct TileGroup: Identifiable, Equatable {
    /// "hub|machine", the project's name, or "" when not grouped.
    let id: String
    let title: String
    let sessions: [HubSession]
}

/// What the wall shows (docs/layout.md §10.2), from every machine and hub
/// in reach.
struct WallSections: Equatable {
    /// Waiting for an answer: big tiles, with quick answers where a card is.
    var needsYou: [HubSession] = []
    /// Pinned on this device, in pin order; not in the groups below.
    var pinned: [HubSession] = []
    /// Working, finished unseen and waiting, grouped as chosen.
    var groups: [TileGroup] = []
    /// Seen and idle, still running: the capsules at the bottom, the latest
    /// finished first.
    var recent: [HubSession] = []

    static let recentLimit = 12

    init(_ sessions: [HubSession], pinned: [String] = [], grouping: WallGrouping = .machine) {
        let live = sessions.filter { $0.running && !$0.stale }
        let pins = Set(pinned)
        needsYou = live.filter { $0.state == .needsYou }
            .sorted { ($0.session.updatedAtMs, $0.id) > ($1.session.updatedAtMs, $1.id) }
        let byId = Dictionary(live.map { ($0.id, $0) }, uniquingKeysWith: { a, _ in a })
        self.pinned = pinned.compactMap { byId[$0] }.filter { $0.state != .needsYou }
        let tiles = live.filter { !pins.contains($0.id) && wallRank($0) != nil }
        groups = Self.group(tiles, by: grouping)
        recent = Array(live.filter { $0.state == .idle && !$0.waiting && !pins.contains($0.id) }
            .sorted { (finishedAt($0.session), $0.id) > (finishedAt($1.session), $1.id) }
            .prefix(Self.recentLimit))
    }

    /// Nothing going on: no question, nothing working, unseen or waiting.
    /// Pins and recent ones do not count.
    var isEmpty: Bool { needsYou.isEmpty && groups.isEmpty && !pinned.contains { wallRank($0) != nil } }

    /// Every tile shown, for the list's animations.
    var shape: [String] {
        (needsYou + pinned).map(\.id) + groups.flatMap { [$0.id] + $0.sessions.map(\.id) } + ["|"] + recent.map(\.id)
    }

    private static func group(_ tiles: [HubSession], by grouping: WallGrouping) -> [TileGroup] {
        let key: (HubSession) -> String
        let title: (HubSession) -> String
        switch grouping {
        case .none:
            return tiles.isEmpty ? [] : [TileGroup(id: "", title: "", sessions: wallOrder(tiles))]
        case .machine:
            key = { $0.hubId + "|" + $0.session.ref.machineID }
            title = { $0.machine.isEmpty ? $0.session.ref.machineID : $0.machine }
        case .project:
            key = \.project
            title = { projectTitle($0.project) }
        }
        return Dictionary(grouping: tiles, by: key)
            .map { k, v in
                let sorted = wallOrder(v)
                return TileGroup(id: k, title: title(sorted[0]), sessions: sorted)
            }
            // The group with the most pressing tile first, then the latest.
            .sorted { a, b in
                let (ra, rb) = (wallRank(a.sessions[0]) ?? 9, wallRank(b.sessions[0]) ?? 9)
                if ra != rb { return ra < rb }
                let (la, lb) = (a.sessions.map(lastMoved).max() ?? 0, b.sessions.map(lastMoved).max() ?? 0)
                if la != lb { return la > lb }
                return a.title.localizedStandardCompare(b.title) == .orderedAscending
            }
    }
}

/// Where a tile goes in its group: unread, then working, then waiting
/// (docs/layout.md §10.2); nil for those not on the wall's groups.
func wallRank(_ s: HubSession) -> Int? {
    switch s.state {
    case .unread: 0
    case .working: 1
    case .idle where s.waiting: 2
    default: nil
    }
}

/// Unread → working (the latest started turn first) → waiting; each by
/// its latest otherwise.
func wallOrder(_ tiles: [HubSession]) -> [HubSession] {
    tiles.sorted { a, b in
        let (ra, rb) = (wallRank(a) ?? 9, wallRank(b) ?? 9)
        if ra != rb { return ra < rb }
        let (ta, tb) = (lastMoved(a), lastMoved(b))
        if ta != tb { return ta > tb }
        return a.id < b.id
    }
}

/// What a tile sorts by: when its turn started while it works, when it
/// finished once done, else its last change.
private func lastMoved(_ s: HubSession) -> Int64 {
    switch s.state {
    case .working: workingSince(s.session)
    case .unread: finishedAt(s.session)
    default: s.session.updatedAtMs
    }
}

func finishedAt(_ s: SessionSummary) -> Int64 {
    s.lastTurnEndedAtMs > 0 ? s.lastTurnEndedAtMs : s.updatedAtMs
}

// MARK: - Board

/// The board's columns, by stage (docs/layout.md §10.2).
enum BoardColumn: String, CaseIterable, Identifiable {
    case needsYou, working, unread, seen, ended

    var id: String { rawValue }

    var title: String {
        switch self {
        case .needsYou: "需要你"
        case .working: "工作中"
        case .unread: "完成未看"
        case .seen: "已看"
        case .ended: "已结束"
        }
    }

    /// The state whose dot heads it.
    var state: SessionState {
        switch self {
        case .needsYou: .needsYou
        case .working: .working
        case .unread: .unread
        case .seen: .idle
        case .ended: .offline
        }
    }

    /// The column a session is in; nil for one of a hub out of reach, or
    /// one long ended.
    static func of(_ s: HubSession) -> BoardColumn? {
        if s.stale { return nil }
        if !s.running { return .ended }
        switch s.state {
        case .needsYou: return .needsYou
        case .working: return .working
        case .unread: return .unread
        case .idle: return s.waiting ? .working : .seen
        default: return nil
        }
    }
}

/// The board's tiles by column.
struct BoardColumns: Equatable {
    private(set) var tiles: [BoardColumn: [HubSession]] = [:]

    /// Ended within this long, at most `endedLimit` of them.
    static let endedWindowMs: Int64 = 24 * 3600 * 1000
    static let endedLimit = 20

    init(_ sessions: [HubSession], now: Int64 = nowMs()) {
        var by: [BoardColumn: [HubSession]] = [:]
        for s in sessions {
            guard let c = BoardColumn.of(s) else { continue }
            if c == .ended && s.session.updatedAtMs < now - Self.endedWindowMs { continue }
            by[c, default: []].append(s)
        }
        let latest: (HubSession, HubSession) -> Bool = { ($0.session.updatedAtMs, $0.id) > ($1.session.updatedAtMs, $1.id) }
        tiles[.needsYou] = (by[.needsYou] ?? []).sorted(by: latest)
        // Waiting ones at the bottom of working, quieter.
        let working = by[.working] ?? []
        tiles[.working] = working.filter { $0.state == .working }
            .sorted { (workingSince($0.session), $0.id) > (workingSince($1.session), $1.id) }
            + working.filter { $0.state != .working }.sorted(by: latest)
        tiles[.unread] = (by[.unread] ?? []).sorted { (finishedAt($0.session), $0.id) > (finishedAt($1.session), $1.id) }
        tiles[.seen] = (by[.seen] ?? []).sorted { (finishedAt($0.session), $0.id) > (finishedAt($1.session), $1.id) }
        tiles[.ended] = Array((by[.ended] ?? []).sorted(by: latest).prefix(Self.endedLimit))
    }

    subscript(_ c: BoardColumn) -> [HubSession] { tiles[c] ?? [] }

    var shape: [String] { BoardColumn.allCases.flatMap { [$0.rawValue] + self[$0].map(\.id) } }
}

/// What a tile dropped on a column does. The agent's state sets the stage;
/// only two moves are the user's: unread to seen marks it seen, into ended
/// ends it (after a confirmation). Any other springs back, saying why.
enum BoardDrop: Equatable {
    case markSeen
    case end
    /// Where it was: nothing to do, nothing to say.
    case stay
    case refuse(String)
}

func boardDrop(_ s: HubSession, from: BoardColumn, to: BoardColumn, canEnd: Bool) -> BoardDrop {
    if from == to { return .stay }
    switch (from, to) {
    case (.unread, .seen):
        return .markSeen
    case (.ended, _):
        return .refuse("已结束的会话在会话页里恢复")
    case (_, .ended):
        if !canEnd { return .refuse("这个会话不能在手机上结束") }
        if s.state == .working { return .refuse("Agent 正在工作，等这一轮做完再结束") }
        return .end
    case (_, .seen):
        return .refuse("只有完成未看的能拖到已看")
    case (_, .needsYou):
        return .refuse("Agent 提问或要权限时才到需要你")
    case (_, .working):
        return .refuse("发一条消息，agent 就开始工作")
    case (_, .unread):
        return .refuse("这一轮做完才到完成未看")
    }
}

// MARK: - A tile's facts

/// An agent's to-do list at a glance: how many are done of how many, and
/// the one under way.
struct TodoProgress: Equatable {
    let done: Int
    let total: Int
    /// The item in progress, else nil.
    let current: String?

    init?(_ todos: [Bonfire_V1_TodoItem]) {
        guard !todos.isEmpty else { return nil }
        done = todos.filter { $0.status == .done }.count
        total = todos.count
        current = todos.first { $0.status == .inProgress }?.text
    }

    var fraction: Double { total > 0 ? Double(done) / Double(total) : 0 }
    /// "3/7".
    var text: String { "\(done)/\(total)" }
}

/// What a session changed so far, "+213 −57"; nil when nothing.
func editsText(_ s: SessionSummary) -> String? {
    guard s.editedFiles > 0 || s.linesAdded > 0 || s.linesRemoved > 0 else { return nil }
    return "+\(s.linesAdded) −\(s.linesRemoved)"
}

/// The lines a tile shows in its middle: the last things it did, oldest
/// first, else its last words as one line; empty when it has neither.
func tileLines(_ s: SessionSummary, max: Int = 3) -> [String] {
    let recent = s.recent.map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }.filter { !$0.isEmpty }
    if !recent.isEmpty { return Array(recent.suffix(max)) }
    let last = preview(s.lastText)
    return last.isEmpty ? [] : [last]
}
