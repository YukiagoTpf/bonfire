import Foundation

// Where "跟 Keeper 说" goes (docs/layout.md §11.2): a hub, a machine, an
// environment and a project. The same name on two hubs, two machines or two
// environments is that many places, never one.

/// Where the user came from: a machine's project, a keeper's row. The
/// directory and environment when known.
struct KeeperPlace: Hashable {
    let hubId: String
    let machineId: String
    var envId = ""
    var cwd = ""

    /// Where a session runs, in its directory.
    init(_ s: HubSession) {
        hubId = s.hubId
        machineId = s.session.ref.machineID
        envId = s.session.ref.envID
        cwd = s.session.cwd
    }

    init(hubId: String, machineId: String, envId: String = "", cwd: String = "") {
        self.hubId = hubId
        self.machineId = machineId
        self.envId = envId
        self.cwd = cwd
    }
}

/// What the sheet opens on: a project and where, or neither.
struct KeeperAsk: Hashable {
    var project: String?
    var projectId: String?
    var at: KeeperPlace?

    init(project: String? = nil, projectId: String? = nil, at: KeeperPlace? = nil) {
        self.project = project
        self.projectId = projectId
        self.at = at
    }

    /// A session's project, where it runs.
    init(_ s: HubSession) {
        self.init(project: s.project, projectId: s.projectId.isEmpty ? nil : s.projectId, at: KeeperPlace(s))
    }
}

/// One place a keeper can be asked.
struct KeeperTarget: Identifiable, Equatable {
    let hubId: String
    let machineId: String
    let envId: String
    let project: String
    let projectId: String
    /// The machine's name.
    let machine: String
    /// The session last active here when one exists; nil for a project added with no sessions yet.
    let latest: HubSession?
    /// The keeper running in this place: the hub tells it (internal/hub
    /// askKeeper); one elsewhere is another's.
    var keeper: HubSession?
    let lastActiveMs: Int64
    let cwd: String
    let id: String

    init(
        hubId: String,
        machineId: String,
        envId: String,
        project: String,
        projectId: String = "",
        machine: String,
        latest: HubSession? = nil,
        keeper: HubSession? = nil,
        lastActiveMs: Int64? = nil,
        cwd: String? = nil,
        id: String? = nil
    ) {
        self.hubId = hubId
        self.machineId = machineId
        self.envId = envId
        self.project = project
        self.projectId = projectId
        self.machine = machine
        self.latest = latest
        self.keeper = keeper
        self.lastActiveMs = lastActiveMs ?? latest?.session.updatedAtMs ?? 0
        self.cwd = cwd ?? latest?.session.cwd ?? ""
        self.id = id ?? "\(hubId)|\(machineId)/\(envId)|\(project)"
    }

    /// "my-mac 上的 Keeper" (layout H: "my-mac 上的 acme Smith"), or where
    /// a new one would start.
    var whereLine: String {
        let who = AppLayout.current == .h ? HNames.smith(project) : "Keeper"
        return keeper.map { "\($0.machine) 上的 \(who)" } ?? "还没有 \(who)，会在 \(machine) 上开一个"
    }
}

enum KeeperTargets {
    /// The places of the sessions (and canonical project locations without sessions)
    /// of hubs that run teams, where one can start: the latest active first.
    /// On hubs with `ledger`, targets and keeper matching group by `project_id`;
    /// hubs without `ledger` fall back to project name.
    static func build(
        _ sessions: [HubSession],
        projects: [Project] = [],
        steering: Set<String>,
        ledger: Set<String> = [],
        canStartEnv: ((_ hubId: String, _ machineId: String, _ envId: String) -> Bool)? = nil
    ) -> [KeeperTarget] {
        let ledgerHubs = ledger.union(projects.compactMap { $0.isCanonical ? $0.hubId : nil })
        let projectById: [String: Project] = Dictionary(
            projects.compactMap { p in
                guard let hubId = p.hubId, let pid = p.projectId, !pid.isEmpty else { return nil }
                return ("\(hubId)|\(pid)", p)
            },
            uniquingKeysWith: { a, _ in a }
        )

        let mine = sessions.filter { s in
            guard steering.contains(s.hubId) else { return false }
            if ledgerHubs.contains(s.hubId) {
                return !sessionProjectId(s).isEmpty
            }
            return !s.project.isEmpty
        }
        let keepers = Dictionary(grouping: mine.filter { $0.session.role == .keeper && $0.running }) { s in
            targetKey(s, isLedger: ledgerHubs.contains(s.hubId))
        }.mapValues { $0.max { $0.session.updatedAtMs < $1.session.updatedAtMs }! }

        var targets = Dictionary(grouping: mine.filter(\.canStart)) { s in
            targetKey(s, isLedger: ledgerHubs.contains(s.hubId))
        }.values.map { group in
            let latest = group.max { ($0.session.updatedAtMs, $0.id) < ($1.session.updatedAtMs, $1.id) }!
            let ref = latest.session.ref
            let isLedger = ledgerHubs.contains(latest.hubId)
            let pid = isLedger ? sessionProjectId(latest) : ""
            let name = isLedger ? (projectById["\(latest.hubId)|\(pid)"]?.name ?? latest.project) : latest.project
            let key = targetKey(latest, isLedger: isLedger)
            return KeeperTarget(
                hubId: latest.hubId,
                machineId: ref.machineID,
                envId: ref.envID,
                project: name,
                projectId: pid,
                machine: latest.machine,
                latest: latest,
                keeper: keepers[key],
                id: key
            )
        }

        let sessionPlaces = Set(targets.map(\.id))
        var seenPlaceProjects = sessionPlaces
        var seenPlaceDirs = Set(targets.map { "\($0.id)|\($0.cwd)" })

        for p in projects {
            guard let hubId = p.hubId, steering.contains(hubId), let hp = p.hubProject else { continue }
            let pid = p.projectId?.isEmpty == false ? p.projectId! : hp.id
            for (idx, loc) in hp.locations.enumerated() {
                if let canStartEnv, !canStartEnv(hubId, loc.machineID, loc.envID) { continue }
                let placeKey = "\(hubId)|\(loc.machineID)/\(loc.envID)|id:\(pid)"
                if sessionPlaces.contains(placeKey) { continue }
                let dirKey = "\(placeKey)|\(loc.dir)"
                guard !seenPlaceDirs.contains(dirKey) else { continue }
                let duplicatePlace = !seenPlaceProjects.insert(placeKey).inserted
                seenPlaceDirs.insert(dirKey)
                let machineName = idx < p.locationMachines.count ? p.locationMachines[idx] : (p.locationMachines.first ?? loc.machineID)
                targets.append(KeeperTarget(
                    hubId: hubId,
                    machineId: loc.machineID,
                    envId: loc.envID,
                    project: p.name,
                    projectId: pid,
                    machine: machineName.isEmpty ? loc.machineID : machineName,
                    latest: nil,
                    keeper: keepers[placeKey],
                    lastActiveMs: hp.createdAtMs,
                    cwd: loc.dir,
                    id: duplicatePlace ? dirKey : placeKey
                ))
            }
        }

        return targets.sorted { ($0.lastActiveMs, $0.id) > ($1.lastActiveMs, $1.id) }
    }

    private static func sessionProjectId(_ s: HubSession) -> String {
        s.projectId.isEmpty ? s.session.projectID : s.projectId
    }

    private static func targetKey(_ s: HubSession, isLedger: Bool) -> String {
        let scope = isLedger ? "id:\(sessionProjectId(s))" : s.project
        return keeperPlace(s) + "|" + scope
    }

    /// The project names, the latest active first.
    static func projects(_ targets: [KeeperTarget]) -> [String] {
        var seen = Set<String>()
        return targets.map(\.project).filter { seen.insert($0).inserted }
    }

    /// The place to preselect: matching canonical `project_id` first when provided,
    /// then where the user came from (its environment and folder if known), else
    /// the project's latest, else the latest of all.
    static func pick(_ targets: [KeeperTarget], _ ask: KeeperAsk) -> KeeperTarget? {
        let matching: [KeeperTarget]
        if let pid = ask.projectId, !pid.isEmpty {
            let byId = targets.filter { $0.projectId == pid }
            matching = byId.isEmpty ? (ask.project.map { p in targets.filter { $0.project == p } } ?? targets) : byId
        } else {
            matching = ask.project.map { p in targets.filter { $0.project == p } } ?? targets
        }
        if let at = ask.at {
            let here = matching.filter { $0.hubId == at.hubId && $0.machineId == at.machineId }
            if !at.cwd.isEmpty,
               let exact = here.first(where: { (at.envId.isEmpty || $0.envId == at.envId) && $0.cwd == at.cwd }) {
                return exact
            }
            if let t = here.first(where: { $0.envId == at.envId }) ?? here.first { return t }
        }
        return matching.first ?? targets.first
    }

    /// The running keepers of a project's sessions, one a place, the latest
    /// active first. Opened from a machine: only that machine's
    /// (docs/layout.md §11.4), where it came from first.
    static func keepers(_ sessions: [HubSession], at: KeeperPlace?) -> [HubSession] {
        Dictionary(grouping: sessions.filter { s in
            s.session.role == .keeper && s.running
                && (at.map { s.hubId == $0.hubId && s.session.ref.machineID == $0.machineId } ?? true)
        }, by: keeperPlace)
            .values.map { $0.max { ($0.session.updatedAtMs, $0.id) < ($1.session.updatedAtMs, $1.id) }! }
            .sorted { a, b in
                let (ha, hb) = (at.map { sits(a, $0) } ?? false, at.map { sits(b, $0) } ?? false)
                if ha != hb { return ha }
                return (a.session.updatedAtMs, a.id) > (b.session.updatedAtMs, b.id)
            }
    }

    /// Whether a keeper runs where the user came from.
    static func has(_ keepers: [HubSession], at: KeeperPlace) -> Bool { keepers.contains { sits($0, at) } }

    /// A session in the place: its environment too, when the place has one.
    static func sits(_ s: HubSession, _ at: KeeperPlace) -> Bool {
        s.hubId == at.hubId && s.session.ref.machineID == at.machineId && (at.envId.isEmpty || s.session.ref.envID == at.envId)
    }
}
