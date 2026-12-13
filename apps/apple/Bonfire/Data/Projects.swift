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
    /// Its environment shows its sessions as a board (docs/protocol.md
    /// §11.11): off the home page, on the board.
    var onBoard = false
    /// Canonical project id from a hub with `ledger` capability.
    var projectId = ""
    /// Canonical project name resolved from `fleet.projects[projectId]`.
    var canonicalProjectName = ""

    var id: String { hubId + "|" + session.ref.key }
    var project: String { canonicalProjectName.isEmpty ? projectName(session) : canonicalProjectName }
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

/// Sessions of the same name, merged across machines and hubs, or one canonical
/// `HubProject` when the hub advertises `ledger` (docs/layout.md §12.7).
struct Project: Identifiable, Equatable {
    let name: String
    /// In list order (listOrder).
    let sessions: [HubSession]
    /// Canonical hub and project id when backed by `fleet.projects`.
    var hubId: String? = nil
    var projectId: String? = nil
    var hubProject: HubProject? = nil
    /// Machine names resolved from `hubProject.locations`, when canonical.
    var locationMachines: [String] = []
    /// Directories from `hubProject.locations`, when canonical.
    var locationDirs: [String] = []

    var id: String {
        if let hubId, let projectId, !projectId.isEmpty { return "\(hubId)|\(projectId)" }
        return name
    }
    var isCanonical: Bool { projectId != nil && hubProject != nil }
    var running: [HubSession] { sessions.filter(\.running) }
    var ended: [HubSession] { sessions.filter { !$0.running } }

    /// Its running sessions by what their host files them under
    /// (SessionSummary.group, docs/layout.md §6): those under none first,
    /// then the group with the most pressing session, then the latest, then
    /// by name.
    var groups: [SessionGroup] { groupsOf(running) { $0.session.group } }

    /// Sessions in a state; those of a hub out of reach are in none.
    func count(_ state: SessionState) -> Int { sessions.filter { $0.state == state }.count }

    /// When one of its sessions last changed (or project creation if none yet).
    var lastActiveMs: Int64 {
        let s = sessions.map(\.session.updatedAtMs).max() ?? 0
        return s > 0 ? s : (hubProject?.createdAtMs ?? 0)
    }

    /// The session last active: a new one starts where it runs
    /// (docs/layout.md §3.3).
    var latest: HubSession? { sessions.max { $0.session.updatedAtMs < $1.session.updatedAtMs } }

    /// The session whose repository picture the project shows: the latest
    /// active one that has one (docs/layout.md §5).
    var face: HubSession? {
        sessions.filter { !$0.session.repoAvatar.isEmpty }.max { $0.session.updatedAtMs < $1.session.updatedAtMs }
    }

    /// The machines it is on, the latest used first.
    var machines: [String] { distinctUnique(distinct(\.machine) + locationMachines) }

    /// Its directories, the latest used first.
    var directories: [String] { distinctUnique(locationDirs + distinct(\.session.cwd)) }

    private func distinct(_ key: KeyPath<HubSession, String>) -> [String] {
        var seen = Set<String>()
        return sessions.sorted { $0.session.updatedAtMs > $1.session.updatedAtMs }
            .map { $0[keyPath: key] }
            .filter { !$0.isEmpty && seen.insert($0).inserted }
    }

    private func distinctUnique(_ list: [String]) -> [String] {
        var seen = Set<String>()
        return list.filter { !$0.isEmpty && seen.insert($0).inserted }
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

    /// One hub's inputs for `Projects.groupCanonical`.
    struct HubInput {
        let hubId: String
        let hasLedger: Bool
        let projects: [String: HubProject]
        let machines: [String: Bonfire_V1_Machine]
        let sessions: [HubSession]
    }

    /// Groups projects across hubs: hubs with `ledger` group strictly by
    /// `SessionSummary.project_id` and `fleet.projects` (no name guessing;
    /// sessions with empty `project_id` stay solo per docs/layout.md §12.7).
    /// Hubs without `ledger` fall back to `Projects.group`.
    static func groupCanonical(_ inputs: [HubInput]) -> [Project] {
        var canonical: [Project] = []
        var legacySessions: [HubSession] = []
        for input in inputs {
            guard input.hasLedger else {
                legacySessions.append(contentsOf: input.sessions)
                continue
            }
            let byProjectId = Dictionary(grouping: input.sessions.filter { !$0.session.projectID.isEmpty }, by: \.session.projectID)
            for p in input.projects.values {
                let list = listOrder(byProjectId[p.id] ?? [])
                var seenMachines = Set<String>()
                let locMachines = p.locations.compactMap { loc -> String? in
                    let name = input.machines[loc.machineID]?.name ?? loc.machineID
                    return !name.isEmpty && seenMachines.insert(name).inserted ? name : nil
                }
                var seenDirs = Set<String>()
                let locDirs = p.locations.map(\.dir).filter { !$0.isEmpty && seenDirs.insert($0).inserted }
                canonical.append(Project(
                    name: p.name,
                    sessions: list,
                    hubId: input.hubId,
                    projectId: p.id,
                    hubProject: p,
                    locationMachines: locMachines,
                    locationDirs: locDirs
                ))
            }
        }
        let legacy = legacySessions.isEmpty ? [] : group(legacySessions)
        return (canonical + legacy).sorted { a, b in
            if a.name.isEmpty != b.name.isEmpty { return b.name.isEmpty }
            let cmp = a.name.localizedStandardCompare(b.name)
            if cmp != .orderedSame { return cmp == .orderedAscending }
            return a.id < b.id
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

/// Capability gating, confirmation copy, error mapping, and path matching for 「移除项目」
/// (docs/protocol.md §5.9, docs/ui-guidelines.md §1.5, §5.4, §5.7, §6.1).
enum ProjectRemoval {
    static let confirmMessage = "只从列表里拿掉，文件夹不动。会话会归到上一级项目或「其他会话」；任务和账本保留，再添加这个文件夹就会回来。"

    static func confirmTitle(projectName: String) -> String {
        "移除项目「\(projectTitle(projectName))」？"
    }

    /// Owner only, online, hub granted `remove_project`, and project is canonical.
    static func canRemove(
        isOnline: Bool,
        role: String,
        capabilities: [String],
        isCanonical: Bool
    ) -> Bool {
        isOnline && role == "owner" && capabilities.contains("remove_project") && isCanonical
    }

    /// Maps `RemoveProject` errors per ui-guidelines 5.4 and 5.7.
    static func errorMessage(_ error: Error) -> (text: String, maybeDone: Bool) {
        guard let e = error as? HubError else {
            return ("没移除成：\(plainReason(error) ?? "再试一次")", false)
        }
        if e.inFlight || e.code == "timeout" {
            return ("可能已经移除了，请看看项目列表", true)
        }
        switch e.code {
        case "not_found":
            return ("没移除成：这个项目已经不在了", false)
        case "forbidden":
            return ("没移除成：只有 owner 设备能移除项目", false)
        case "disconnected":
            return ("没移除成：没连上 Firelink", false)
        case "unsupported":
            return ("没移除成：这个 Firelink 还不支持移除项目", false)
        default:
            let reason = plainReason(e) ?? (e.message.isEmpty ? e.code : e.message)
            return ("没移除成：\(reason)", false)
        }
    }

    /// Removes `projectId` from `fleet.projects` and re-homes its sessions to the deepest
    /// remaining project root on the same `(machineId, envId)`, or clears `projectID` to solo.
    @discardableResult
    static func applyRemoval(_ fleet: inout Fleet, projectId: String) -> HubProject? {
        guard let removed = fleet.projects.removeValue(forKey: projectId) else { return nil }
        for (k, var s) in fleet.sessions where !s.isFireKeeper && s.projectID == projectId {
            s.projectID = deepestProjectId(
                in: fleet.projects,
                machineId: s.ref.machineID,
                envId: s.ref.envID,
                cwd: s.cwd
            )
            fleet.sessions[k] = s
        }
        return removed
    }

    /// Finds the deepest canonical project root on `(machineId, envId)` containing `cwd`,
    /// or `""` when none matches (docs/ledger.md §2.3).
    static func deepestProjectId(
        in projects: [String: HubProject],
        machineId: String,
        envId: String,
        cwd: String
    ) -> String {
        let cleanCwd = stripTrailingSeparator(cwd)
        guard !cleanCwd.isEmpty else { return "" }
        var bestId = ""
        var bestLen = -1
        for p in projects.values {
            for loc in p.locations where loc.machineID == machineId && (envId.isEmpty || loc.envID == envId) {
                let root = stripTrailingSeparator(loc.dir)
                guard !root.isEmpty else { continue }
                if isSubpath(cleanCwd, root: root), root.count > bestLen {
                    bestLen = root.count
                    bestId = p.id
                }
            }
        }
        return bestId
    }

    static func stripTrailingSeparator(_ path: String) -> String {
        var s = path.trimmingCharacters(in: .whitespaces)
        while s.count > 1 && (s.hasSuffix("/") || s.hasSuffix("\\")) {
            s.removeLast()
        }
        return s
    }

    static func isSubpath(_ cwd: String, root: String) -> Bool {
        let isWin = root.contains("\\") || (root.count >= 2 && root[root.index(after: root.startIndex)] == ":")
        if isWin {
            let normCwd = cwd.replacingOccurrences(of: "/", with: "\\")
            let normRoot = root.replacingOccurrences(of: "/", with: "\\")
            if normCwd.caseInsensitiveCompare(normRoot) == .orderedSame { return true }
            let prefix = normRoot.hasSuffix("\\") ? normRoot : normRoot + "\\"
            return normCwd.lowercased().hasPrefix(prefix.lowercased())
        }
        if cwd == root { return true }
        let prefix = root == "/" ? "/" : root + "/"
        return cwd.hasPrefix(prefix)
    }

    /// Matches a project route/destination against a removed or disappeared project.
    /// When the route carries a non-empty `routeProjectId`, it matches ONLY that ID
    /// (never falling back to another project with the same name).
    static func matchesProjectRoute(
        routeName: String,
        routeHubId: String?,
        routeProjectId: String?,
        hubId: String,
        projectId: String?,
        name: String,
        defaultHubId: String? = nil
    ) -> Bool {
        let effectiveRouteHub = (routeHubId?.isEmpty == false) ? routeHubId : defaultHubId
        if let effectiveRouteHub, effectiveRouteHub != hubId { return false }
        if let routeProjectId, !routeProjectId.isEmpty {
            return routeProjectId == projectId
        }
        return routeName == name
    }
}
