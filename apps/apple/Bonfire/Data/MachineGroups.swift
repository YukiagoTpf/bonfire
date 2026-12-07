import Foundation

// R4 machine-first grouping and R2/R3 runtime resolution for the phone app
// (device spec decided 2026-12-07). The phone has no "this machine" concept:
// machines order by latest activity, the most recent one is expanded by
// default, offline machines sort last and are dimmed. A project belongs to
// one machine and filesystem (R1); until the hub's files_env_id migration
// lands, presence is read from canonical locations and session refs.

/// One machine as a group header in the machine-first lists.
struct MachineGroup: Identifiable, Equatable {
    let hubId: String
    let machineId: String
    /// The machine's display name (`Machine.name`, else the id).
    let name: String
    /// The machine's online flag from its fleet (hub staleness is shown by
    /// the hub/chrome, not folded into this flag).
    let online: Bool
    /// Latest activity across the machine's sessions and projects.
    let lastActiveMs: Int64
    /// Projects present on this machine (location or session).
    let projects: [Project]
    /// Sessions on this machine that no project in the scope folds in.
    let solo: [HubSession]
    /// Sessions waiting on the user (state `.needsYou`) on this machine.
    let waitingCount: Int
    /// The machine's headless runtime env id when one is reported (R2/R3).
    let runtimeEnvId: String?

    var id: String { "\(hubId)|\(machineId)" }
    var projectCount: Int { projects.count }
    var hasWaiting: Bool { waitingCount > 0 }
}

enum MachineGroups {
    /// The protocol `host_kind` value of the headless runtime environment.
    static let runtimeHostKind = "runtime"
    /// The default runtime env id (`runtimeenv.DefaultEnvID` on the daemon).
    static let runtimeEnvID = "runtime"

    /// Builds and orders the machine groups of one hub scope.
    ///
    /// - Parameters:
    ///   - hubId: the hub whose fleet is read.
    ///   - fleet: that hub's mirrored fleet.
    ///   - projects: `Hubs.projects(hubId:)` for the same scope (may carry
    ///     legacy projects without `hubId`; their sessions decide the hub).
    ///   - sessions: `Hubs.listed(hubId:)` for the same scope. Fire Keeper
    ///     sessions are excluded: Fire Keeper stays above every group (R4).
    ///   - showsMachine: the `Hubs.shows` visibility filter for chained hubs.
    static func build(
        hubId: String,
        fleet: Fleet,
        projects: [Project],
        sessions: [HubSession],
        showsMachine: (String) -> Bool = { _ in true }
    ) -> [MachineGroup] {
        let machineSessions = sessions.filter {
            $0.hubId == hubId && !$0.session.isFireKeeper
        }

        var machineIds = Set(fleet.machines.values
            .filter { showsMachine($0.machineID) }
            .map(\.machineID))
        for s in machineSessions {
            machineIds.insert(s.session.ref.machineID)
        }
        for p in projects where projectBelongsToHub(p, hubId: hubId) {
            if let hp = p.hubProject {
                for loc in hp.locations where !loc.machineID.isEmpty {
                    machineIds.insert(loc.machineID)
                }
            }
        }

        // HubSession.id is hub-qualified, so the set is safe across hubs.
        var projectSessionIds = Set<String>()
        for p in projects {
            projectSessionIds.formUnion(p.sessions.map(\.id))
        }

        var groups = machineIds.map { machineId -> MachineGroup in
            let machine = fleet.machines[machineId]
            let trimmedName = machine?.name.trimmingCharacters(in: .whitespaces) ?? ""
            let name = trimmedName.isEmpty ? (machineId.isEmpty ? "未知电脑" : machineId) : trimmedName

            let ms = machineSessions.filter { $0.session.ref.machineID == machineId }
            let ps = projects.filter {
                projectBelongsToHub($0, hubId: hubId) && projectPresence($0, machineId: machineId)
            }
            let solo = listOrder(ms.filter { !projectSessionIds.contains($0.id) })

            var lastActiveMs = machine?.lastSeenMs ?? 0
            for s in ms { lastActiveMs = max(lastActiveMs, s.session.updatedAtMs) }
            for p in ps { lastActiveMs = max(lastActiveMs, p.lastActiveMs) }

            let waitingCount = ms.count { $0.state == .needsYou }

            return MachineGroup(
                hubId: hubId,
                machineId: machineId,
                name: name,
                online: machine?.online ?? false,
                lastActiveMs: lastActiveMs,
                projects: ps.sorted { $0.lastActiveMs > $1.lastActiveMs },
                solo: solo,
                waitingCount: waitingCount,
                runtimeEnvId: runtimeEnv(in: fleet, machineId: machineId)?.envID
            )
        }

        // Projects with no machine presence (no locations and no sessions) get
        // a fallback group so they never vanish from a machine-first list.
        let assignedProjectIds = Set(groups.flatMap { $0.projects.map(\.id) })
        let orphans = projects.filter {
            projectBelongsToHub($0, hubId: hubId) && !assignedProjectIds.contains($0.id)
        }
        if !orphans.isEmpty {
            let sortedOrphans = orphans.sorted { $0.lastActiveMs > $1.lastActiveMs }
            groups.append(MachineGroup(
                hubId: hubId,
                machineId: "",
                name: "未知电脑",
                online: false,
                lastActiveMs: sortedOrphans.map(\.lastActiveMs).max() ?? 0,
                projects: sortedOrphans,
                solo: [],
                waitingCount: 0,
                runtimeEnvId: nil
            ))
        }
        return order(groups)
    }

    /// R4 ordering for the phone: online machines by latest activity desc,
    /// offline machines last (also by activity desc); ties by localized name
    /// then machine id so the order is stable.
    static func order(_ groups: [MachineGroup]) -> [MachineGroup] {
        groups.sorted { a, b in
            if a.online != b.online { return a.online }
            if a.lastActiveMs != b.lastActiveMs { return a.lastActiveMs > b.lastActiveMs }
            let cmp = a.name.localizedStandardCompare(b.name)
            if cmp != .orderedSame { return cmp == .orderedAscending }
            return a.machineId < b.machineId
        }
    }

    /// The group the phone expands by default: the most recent machine.
    static func defaultExpandedId(_ groups: [MachineGroup]) -> String? {
        groups.first?.id
    }

    /// Whether a project belongs to the hub scope: canonical projects carry
    /// `hubId`; legacy name-grouped projects do not, so their sessions decide.
    static func projectBelongsToHub(_ project: Project, hubId: String) -> Bool {
        if let projectHubId = project.hubId { return projectHubId == hubId }
        return project.sessions.contains { $0.hubId == hubId }
    }

    /// A project is present on a machine when a canonical location names it
    /// or one of its sessions runs there.
    static func projectPresence(_ project: Project, machineId: String) -> Bool {
        if let hp = project.hubProject,
           hp.locations.contains(where: { $0.machineID == machineId }) {
            return true
        }
        return project.sessions.contains { $0.session.ref.machineID == machineId }
    }

    /// R2/R3 runtime resolution: the machine's env with the same machine id
    /// and `host_kind == "runtime"`. Selection is deterministic (candidates
    /// sorted by env id): prefer the canonical env id `"runtime"`, then a
    /// runtime-kind env that advertises `start`, then any runtime-kind env.
    /// Fleets from older daemons or demo fixtures may omit `host_kind`; an
    /// env whose id is `"runtime"` and is not a herdr env is accepted in that
    /// case. Callers that need a usable target should use `startableRuntime`
    /// or apply their own capability filter (e.g. `"folders"` for Add Project).
    static func runtimeEnv(in fleet: Fleet, machineId: String) -> Bonfire_V1_Env? {
        let envs = fleet.envs.values.filter { $0.machineID == machineId }
        let runtimeKind = envs
            .filter { $0.hostKind == runtimeHostKind }
            .sorted { $0.envID < $1.envID }
        if let canonical = runtimeKind.first(where: { $0.envID == runtimeEnvID }) {
            return canonical
        }
        if let startable = runtimeKind.first(where: { EnvCaps($0).start }) {
            return startable
        }
        if let anyRuntime = runtimeKind.first {
            return anyRuntime
        }
        return envs
            .filter { $0.envID == runtimeEnvID && $0.hostKind != "herdr" }
            .sorted { $0.envID < $1.envID }
            .first
    }

    /// The runtime env a client may start a session in: machine online (when
    /// the machine record is known), env online and advertising `start`.
    /// Returns nil for an absent, offline or capability-less runtime so R3
    /// callers show the enable guidance instead of falling back to herdr.
    static func startableRuntime(in fleet: Fleet, machineId: String) -> Bonfire_V1_Env? {
        if let machine = fleet.machines[machineId], !machine.online { return nil }
        guard let env = runtimeEnv(in: fleet, machineId: machineId),
              env.status == .online,
              EnvCaps(env).start else { return nil }
        return env
    }

    /// Whether an env is a plugin environment rather than the machine's own
    /// herdr or headless runtime. Live plugins report their own host kind
    /// (e.g. `"plaza"`, `"echo"`) and an id like `"plugin:plaza"`; only the
    /// sleeping placeholder reports `hostKind == "plugin"`.
    static func isPluginEnv(_ env: Bonfire_V1_Env) -> Bool {
        if env.envID.hasPrefix("plugin:") { return true }
        let kind = env.hostKind
        return !kind.isEmpty && kind != "herdr" && kind != runtimeHostKind
    }
}
