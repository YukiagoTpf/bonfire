import Foundation

/// A session as the lists show it: with the hub it came from and the name
/// of its machine (docs/layout.md §2).
struct HubSession: Identifiable, Equatable {
    let hubId: String
    let session: SessionSummary
    /// The machine's name, for the rows.
    var machine = ""
    /// Its hub is out of reach: what it does now is not known (F16).
    var stale = false
    /// Where it runs can start a session (docs/protocol.md §11.11).
    var canStart = true

    var id: String { hubId + "|" + session.ref.key }
    var project: String { projectName(session) }
    /// The state the lists show: none while its hub is out of reach.
    var state: SessionState { stale ? .unknown : session.state }
    /// In the host, not only a transcript.
    var running: Bool { session.hostStatus != .notRunning }
    /// Seen and idle, but more is to come: a wakeup, a background task
    /// (docs/architecture.md §6.3, 待唤醒).
    var waiting: Bool { state == .idle && session.waiting }
}

/// The project a session belongs to (docs/layout.md §2): its herdr
/// workspace, else the last part of its directory.
func projectName(_ s: SessionSummary) -> String {
    let ws = s.workspaceName.trimmingCharacters(in: .whitespaces)
    if !ws.isEmpty { return ws }
    return s.cwd.split(whereSeparator: { $0 == "/" || $0 == "\\" }).last.map(String.init) ?? ""
}

/// Sessions of the same name, merged across machines and hubs.
struct Project: Identifiable, Equatable {
    let name: String
    /// In list order (listOrder).
    let sessions: [HubSession]

    var id: String { name }
    var running: [HubSession] { sessions.filter(\.running) }
    var ended: [HubSession] { sessions.filter { !$0.running } }

    /// Its running sessions by what their host files them under
    /// (SessionSummary.group, docs/layout.md §6): those under none first,
    /// then the group with the most pressing session, then the latest, then
    /// by name.
    var groups: [SessionGroup] { groupsOf(running) { $0.session.group } }

    /// Sessions in a state; those of a hub out of reach are in none.
    func count(_ state: SessionState) -> Int { sessions.filter { $0.state == state }.count }

    /// When one of its sessions last changed.
    var lastActiveMs: Int64 { sessions.map(\.session.updatedAtMs).max() ?? 0 }

    /// The session last active: a new one starts where it runs
    /// (docs/layout.md §3.3).
    var latest: HubSession? { sessions.max { $0.session.updatedAtMs < $1.session.updatedAtMs } }

    /// The session whose repository picture the project shows: the latest
    /// active one that has one (docs/layout.md §5).
    var face: HubSession? {
        sessions.filter { !$0.session.repoAvatar.isEmpty }.max { $0.session.updatedAtMs < $1.session.updatedAtMs }
    }

    /// The machines it is on, the latest used first.
    var machines: [String] { distinct(\.machine) }

    /// Its directories, the latest used first.
    var directories: [String] { distinct(\.session.cwd) }

    private func distinct(_ key: KeyPath<HubSession, String>) -> [String] {
        var seen = Set<String>()
        return sessions.sorted { $0.session.updatedAtMs > $1.session.updatedAtMs }
            .map { $0[keyPath: key] }
            .filter { !$0.isEmpty && seen.insert($0).inserted }
    }
}

/// Sessions of a project under one group of their host; name "" for those
/// under none. In list order.
struct SessionGroup: Identifiable, Equatable {
    let name: String
    let sessions: [HubSession]

    var id: String { name }
    var lastActiveMs: Int64 { sessions.map(\.session.updatedAtMs).max() ?? 0 }
    /// Something in it wants a look: it needs you, finished unseen, or
    /// works. Such a group opens by itself.
    var active: Bool { sessions.contains { [.needsYou, .unread, .working].contains($0.state) } }
    /// Its sessions by the host's second level (SessionSummary.subgroup),
    /// in the same order as groups; empty when none of them has one.
    var subgroups: [SessionGroup] {
        sessions.allSatisfy { $0.session.subgroup.trimmingCharacters(in: .whitespaces).isEmpty }
            ? [] : groupsOf(sessions) { $0.session.subgroup }
    }
}

/// Sessions grouped by key: those under none first, then the group with
/// the most pressing session, then the latest, then by name.
func groupsOf(_ sessions: [HubSession], by key: (HubSession) -> String) -> [SessionGroup] {
    Dictionary(grouping: sessions) { key($0).trimmingCharacters(in: .whitespaces) }
        .map { SessionGroup(name: $0.key, sessions: listOrder($0.value)) }
        .sorted { a, b in
            if a.name.isEmpty != b.name.isEmpty { return a.name.isEmpty }
            let (ra, rb) = (listRank(a.sessions[0]), listRank(b.sessions[0]))
            if ra != rb { return ra < rb }
            if a.lastActiveMs != b.lastActiveMs { return a.lastActiveMs > b.lastActiveMs }
            return a.name < b.name
        }
}

enum Projects {
    /// Sessions by project, A–Z; the nameless last.
    static func group(_ sessions: [HubSession]) -> [Project] {
        Dictionary(grouping: sessions, by: \.project)
            .map { Project(name: $0.key, sessions: listOrder($0.value)) }
            .sorted { a, b in
                if a.name.isEmpty != b.name.isEmpty { return b.name.isEmpty }
                return a.name.localizedStandardCompare(b.name) == .orderedAscending
            }
    }

    /// The projects with the latest activity, newest first.
    static func recent(_ projects: [Project], limit: Int = 8) -> [Project] {
        Array(projects.sorted { $0.lastActiveMs > $1.lastActiveMs }.prefix(limit))
    }

    /// Projects whose name or directories hold the words. Not by machine:
    /// with one machine that would be all of them; the machine itself is
    /// found instead.
    static func matching(_ projects: [Project], _ query: String) -> [Project] {
        let q = query.trimmingCharacters(in: .whitespaces)
        guard !q.isEmpty else { return projects }
        return projects.filter { p in
            ([p.name] + p.directories).contains { $0.localizedCaseInsensitiveContains(q) }
        }
    }
}

/// Needs you → unread → working → waiting → seen → unknown → ended
/// (docs/architecture.md §6.3). Working ones go by when their turn started,
/// which stays put while they work (docs/ui-research.md R8); the rest by
/// their last change.
func listOrder(_ sessions: [HubSession]) -> [HubSession] {
    sessions.sorted { a, b in
        let (ra, rb) = (listRank(a), listRank(b))
        if ra != rb { return ra < rb }
        if a.state == .working { return workingSince(a.session) > workingSince(b.session) }
        if a.session.updatedAtMs != b.session.updatedAtMs { return a.session.updatedAtMs > b.session.updatedAtMs }
        return a.id < b.id
    }
}

func listRank(_ s: HubSession) -> Int {
    switch s.state {
    case .needsYou: 0
    case .unread: 1
    case .working: 2
    case .idle: s.waiting ? 3 : 4
    case .unknown: 5
    case .offline: 6
    default: 7
    }
}

/// When a working session's turn started; a hub too old to say gives its
/// last update.
func workingSince(_ s: SessionSummary) -> Int64 {
    s.turnStartedAtMs > 0 ? s.turnStartedAtMs : s.updatedAtMs
}

/// What the Now tab shows (docs/layout.md §3.1): only what is going on,
/// from every machine and hub in reach.
struct NowSections: Equatable {
    /// Waiting for an answer. The cards with quick answers are drawn for
    /// those that have one.
    var needsYou: [HubSession] = []
    /// The latest started turn first.
    var working: [HubSession] = []
    /// The latest finished first.
    var unread: [HubSession] = []
    /// Idle until a wakeup or a background task.
    var waiting: [HubSession] = []
    /// Seen and idle, by machine so where each runs is plain: what was
    /// looked at lately and may go on, without a dig through the projects.
    /// The machine with the latest finished first; in each, the latest
    /// `recentLimit`.
    var recent: [MachineSessions] = []

    static let recentLimit = 5

    init(_ sessions: [HubSession]) {
        var seen: [HubSession] = []
        for s in sessions where s.running && !s.stale {
            switch s.state {
            case .needsYou: needsYou.append(s)
            case .working: working.append(s)
            case .unread: unread.append(s)
            case .idle where s.waiting: waiting.append(s)
            case .idle: seen.append(s)
            default: break
            }
        }
        needsYou.sort { ($0.session.updatedAtMs, $0.id) > ($1.session.updatedAtMs, $1.id) }
        working.sort { (workingSince($0.session), $0.id) > (workingSince($1.session), $1.id) }
        unread.sort { (finishedAt($0.session), $0.id) > (finishedAt($1.session), $1.id) }
        waiting.sort { ($0.session.updatedAtMs, $0.id) > ($1.session.updatedAtMs, $1.id) }
        seen.sort { (finishedAt($0.session), $0.id) > (finishedAt($1.session), $1.id) }
        var order: [String] = []
        var byMachine: [String: [HubSession]] = [:]
        for s in seen {
            let key = s.hubId + "|" + s.session.ref.machineID
            if byMachine[key] == nil { order.append(key) }
            byMachine[key, default: []].append(s)
        }
        recent = order.map { key in
            let list = byMachine[key] ?? []
            let name = list.first.map { $0.machine.isEmpty ? $0.session.ref.machineID : $0.machine } ?? ""
            return MachineSessions(id: key, machine: name, sessions: Array(list.prefix(Self.recentLimit)))
        }
    }

    /// Nothing going on; the recent ones do not count.
    var isEmpty: Bool { needsYou.isEmpty && working.isEmpty && unread.isEmpty && waiting.isEmpty }

    /// "1 个需要你 · 2 个工作中 · 1 个完成未看", in the states' own words
    /// (docs/ui-guidelines.md 11.8).
    var summary: String {
        [(needsYou.count, "需要你"), (working.count, "工作中"), (unread.count, "完成未看")]
            .filter { $0.0 > 0 }
            .map { "\($0.0) 个\($0.1)" }
            .joined(separator: " · ")
    }
}

/// Sessions of one machine, for the recent ones in Now.
struct MachineSessions: Identifiable, Equatable {
    /// "hub|machine".
    let id: String
    let machine: String
    let sessions: [HubSession]
}

private func finishedAt(_ s: SessionSummary) -> Int64 {
    s.lastTurnEndedAtMs > 0 ? s.lastTurnEndedAtMs : s.updatedAtMs
}
