import Foundation

typealias BoardColumn = Bonfire_V1_BoardColumn

// A plugin's board (docs/protocol.md §11.11, docs/layout.md §6): the
// sessions of a platform with many of them, a card each, in the platform's
// own columns. Their entry is in Manage, and the cards stay off Agents.

extension Bonfire_V1_Env {
    /// Its sessions go on a board: it says it can, and has columns.
    var showsBoard: Bool { caps.contains("board") && !board.columns.isEmpty }
}

extension Fleet {
    /// The environment a session runs in.
    func env(of s: SessionSummary) -> Bonfire_V1_Env? { envs[s.ref.machineID + "/" + s.ref.envID] }
}

/// A board entry: where it is and how
/// many of its cards wait on you.
struct BoardEntry: Identifiable, Equatable {
    let hubId: String
    /// "machine/env".
    let envKey: String
    let name: String
    let total: Int
    let waiting: Int
    /// The column to open on: the first with a card waiting on you.
    let column: String?

    var id: String { hubId + "|" + envKey }
    var route: Route { .board(hub: hubId, env: envKey, column: column) }

    /// "plaza：3 件等你", "plaza：看板".
    var line: String { waiting > 0 ? "\(name)：\(waiting) 项待处理" : "\(name)：看板" }
}

/// One board's cards by column, as the board page shows them.
struct BoardCards: Equatable {
    let columns: [BoardColumn]
    /// By column id: those waiting on you first, then the latest changed.
    let cards: [String: [HubSession]]
    /// The groups its sessions are filed under, A–Z, for the filter.
    let groups: [String]
    let total: Int

    /// `group`: only those under it; nil, all.
    init(columns: [BoardColumn], sessions: [HubSession], group: String? = nil) {
        self.columns = columns
        let ids = Set(columns.map(\.id))
        groups = Set(sessions.map { $0.session.group.trimmingCharacters(in: .whitespaces) }.filter { !$0.isEmpty })
            .sorted { $0.localizedStandardCompare($1) == .orderedAscending }
        let shown = group.map { g in sessions.filter { $0.session.group.trimmingCharacters(in: .whitespaces) == g } } ?? sessions
        total = shown.count
        // A card in a column the plugin no longer reports goes in the first.
        var by = Dictionary(grouping: shown) { ids.contains($0.session.boardColumn) ? $0.session.boardColumn : columns.first?.id ?? "" }
        for (k, list) in by { by[k] = list.sorted(by: boardOrder) }
        cards = by
    }

    func cards(_ column: String) -> [HubSession] { cards[column] ?? [] }

    func waiting(_ column: String) -> Int { cards(column).filter(\.waitsOnYou).count }
}

private func boardOrder(_ a: HubSession, _ b: HubSession) -> Bool {
    if a.waitsOnYou != b.waitsOnYou { return a.waitsOnYou }
    return (a.session.updatedAtMs, a.id) > (b.session.updatedAtMs, b.id)
}

extension Hubs {
    /// The boards in reach: one a plugin environment that has one, A–Z.
    func boards(hubId: String? = nil, _ fleet: (Hub) -> Fleet = { $0.fleet }) -> [BoardEntry] {
        let listed = listed(hubId: hubId, fleet).filter(\.onBoard)
        return hubs.filter { hubId == nil || $0.id == hubId }.flatMap { h -> [BoardEntry] in
            let f = fleet(h)
            return f.envs.filter { $0.value.showsBoard && shows(h, machineID: $0.value.machineID) }.map { key, e in
                let mine = listed.filter { $0.hubId == h.id && $0.session.ref.machineID + "/" + $0.session.ref.envID == key }
                let cards = BoardCards(columns: e.board.columns, sessions: mine)
                let column = e.board.columns.first { cards.waiting($0.id) > 0 }?.id
                return BoardEntry(hubId: h.id, envKey: key, name: envName(e), total: mine.count,
                                  waiting: mine.filter(\.waitsOnYou).count, column: column)
            }
        }
        .sorted { ($0.name, $0.id) < ($1.name, $1.id) }
    }

    /// A board's cards: the sessions of one environment.
    func boardSessions(_ hubId: String, env key: String, _ fleet: (Hub) -> Fleet = { $0.fleet }) -> [HubSession] {
        listed(fleet).filter { $0.hubId == hubId && $0.session.ref.machineID + "/" + $0.session.ref.envID == key }
    }
}

// MARK: - A machine's readiness (docs/protocol.md §5.8)

/// One line of a machine's checklist: what, whether it is ready, how to fix it.
struct SetupItem: Identifiable, Equatable {
    enum State { case ok, missing, failed }
    let name: String
    let detail: String
    let state: State
    /// One line on how to fix it; a command where there is one.
    var fix: String?
    var id: String { name }
}

extension Bonfire_V1_SetupCheck {
    /// herdr, then each agent: found and hooked up (✓), not there (–), or
    /// in need of a fix (✗).
    var items: [SetupItem] {
        var out: [SetupItem] = []
        if herdrOk {
            out.append(SetupItem(name: "herdr", detail: herdrVersion, state: .ok))
        } else if herdrVersion.isEmpty {
            out.append(SetupItem(name: "herdr", detail: "没找到", state: .failed, fix: "装 herdr 0.9.2 以上，再运行 bonfire install"))
        } else if notes.contains(where: { $0.hasPrefix("herdr") && $0.contains("not running") }) {
            out.append(SetupItem(name: "herdr", detail: "\(herdrVersion) · 没在运行", state: .failed, fix: "在电脑的终端里打开 herdr"))
        } else {
            out.append(SetupItem(name: "herdr", detail: herdrVersion, state: .failed, fix: "herdr update"))
        }
        for a in agents {
            let name = agentLabel(a.name)
            if !a.found {
                out.append(SetupItem(name: name, detail: "没装", state: .missing))
            } else if a.hooksOk {
                out.append(SetupItem(name: name, detail: a.version, state: .ok))
            } else {
                let integration = a.name == "agy" ? "antigravity-cli" : a.name
                out.append(SetupItem(name: name, detail: [a.version, "hooks 没装好"].filter { !$0.isEmpty }.joined(separator: " · "),
                                     state: .failed, fix: "herdr integration install \(integration)"))
            }
        }
        if !agents.isEmpty && !agents.contains(where: \.found) {
            out.append(SetupItem(name: "agent", detail: "一个都没找到", state: .failed,
                                 fix: "装 Claude Code、Codex、Pi 或 Antigravity CLI，再运行 bonfire install"))
        }
        return out
    }

    /// How many items need a fix.
    var problems: Int { items.filter { $0.state == .failed }.count }
}

extension Fleet {
    /// A machine's checklist, from its own environment; nil from an older
    /// daemon, which does not report one.
    func setup(of machineID: String) -> Bonfire_V1_SetupCheck? {
        guard let e = envs[machineID + "/native"], e.hasSetup else { return nil }
        return e.setup
    }
}
