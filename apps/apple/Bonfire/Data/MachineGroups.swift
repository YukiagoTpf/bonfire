import Foundation

// R4 machine-first grouping and R2/R3 runtime resolution for the phone app
// (device spec decided 2026-12-07; WSL follow-up 2026-12-08). A physical
// machine can host several filesystems that do NOT share one: the host's own
// filesystem ("native": macOS/Linux/Windows native herdr + its runtime) and
// each WSL distro ("wsl:<distro>", its herdr env `wsl:<distro>` and its
// runtime `wsl:<distro>:runtime`). Each filesystem scope is its own machine
// entry labelled "<machine> · WSL" (or "<machine> · WSL (<distro>)" when the
// machine has several distros), matching apps/web/src/model/machine.ts.
// Plugin environments stay separate targets and never define a scope.

/// Filesystem discriminator inside one physical machine.
enum MachineFilesystem {
    static let native = "native"

    /// Distro name from a WSL env id: `wsl:Ubuntu` and `wsl:Ubuntu:runtime`
    /// both yield `"Ubuntu"`. Distro names contain neither ":" nor "/".
    static func wslDistro(_ envID: String) -> String? {
        guard envID.hasPrefix("wsl:") else { return nil }
        let rest = String(envID.dropFirst(4))
        return rest.split(whereSeparator: { $0 == ":" || $0 == "/" }).first.map(String.init)
    }

    /// The filesystem discriminator an env id belongs to (id-derived fallback).
    static func key(forEnvID envID: String) -> String {
        if let distro = wslDistro(envID) { return "wsl:\(distro)" }
        return native
    }

    /// The filesystem an env belongs to. A runtime shares the filesystem named
    /// by its `filesEnvID` (proto `Env.files_env_id`, the sibling herdr env
    /// id); old daemons/fixtures without the field fall back to deriving the
    /// scope from the runtime's own id (`wsl:<distro>:runtime` -> the distro).
    static func key(for env: Bonfire_V1_Env) -> String {
        if env.hostKind == MachineGroups.runtimeHostKind && !env.filesEnvID.isEmpty {
            return key(forEnvID: env.filesEnvID)
        }
        return key(forEnvID: env.envID)
    }
}

/// Label for a filesystem scope in group headers and pickers (web
/// `machineScopeLabel`). The native scope keeps the plain machine name; a WSL
/// scope gets the `· WSL` suffix, with the distro in parentheses only when the
/// physical machine reports more than one distro.
enum MachineScopeLabel {
    static func label(machineName: String, distro: String?, wslCount: Int) -> String {
        guard let distro else { return machineName }
        return wslCount > 1 ? "\(machineName) · WSL (\(distro))" : "\(machineName) · WSL"
    }
}

/// One filesystem scope of a physical machine, used by the pickers.
struct MachineScopeInfo: Equatable {
    let machineId: String
    /// `"native"` or `"wsl:<distro>"`.
    let fsKey: String
    /// The WSL distro name, nil for the native scope.
    let distro: String?
    /// The display label (machine name or the `· WSL` form).
    let label: String
}

/// One machine/scope group header in the machine-first lists.
struct MachineGroup: Identifiable, Equatable {
    let hubId: String
    /// The physical machine id (requests still name this machine; WSL is carried
    /// by the env id / filesystem scope).
    let machineId: String
    /// Filesystem scope (`MachineFilesystem`).
    let fsKey: String
    /// The scope's display name (`MachineScopeLabel`).
    let name: String
    /// The physical machine's online flag from its fleet (hub staleness is
    /// shown by the hub/chrome, not folded into this flag).
    let online: Bool
    /// Latest activity across the scope's sessions and projects.
    let lastActiveMs: Int64
    /// Projects present in this scope (location or session filesystem match).
    let projects: [Project]
    /// Sessions in this scope that no project in the scope folds in.
    let solo: [HubSession]
    /// Sessions waiting on the user (state `.needsYou`) in this scope.
    let waitingCount: Int
    /// The scope's headless runtime env id when one is reported (R2/R3).
    let runtimeEnvId: String?

    var id: String { "\(hubId)|\(machineId)|\(fsKey)" }
    var projectCount: Int { projects.count }
    var hasWaiting: Bool { waitingCount > 0 }
    var isWSL: Bool { fsKey.hasPrefix("wsl:") }
}

enum MachineGroups {
    /// The protocol `host_kind` value of the headless runtime environment.
    static let runtimeHostKind = "runtime"
    /// The default runtime env id (`runtimeenv.DefaultEnvID` on the daemon).
    static let runtimeEnvID = "runtime"

    /// Enumerates the filesystem scopes of every visible physical machine:
    /// one native scope plus one scope per distinct WSL distro reported by
    /// the machine's non-plugin envs.
    static func scopes(in fleet: Fleet, showsMachine: (String) -> Bool = { _ in true }) -> [MachineScopeInfo] {
        let machineIds = fleet.machines.values
            .filter { showsMachine($0.machineID) }
            .map(\.machineID)
            .sorted()
        var result: [MachineScopeInfo] = []
        for machineId in machineIds {
            let machine = fleet.machines[machineId]
            let trimmed = machine?.name.trimmingCharacters(in: .whitespaces) ?? ""
            let machineName = trimmed.isEmpty ? machineId : trimmed
            var distros = Set<String>()
            for env in fleet.envs.values where env.machineID == machineId && !isPluginEnv(env) {
                if let distro = MachineFilesystem.wslDistro(env.envID) { distros.insert(distro) }
            }
            let sortedDistros = distros.sorted()
            let wslCount = sortedDistros.count
            result.append(MachineScopeInfo(
                machineId: machineId, fsKey: MachineFilesystem.native, distro: nil,
                label: MachineScopeLabel.label(machineName: machineName, distro: nil, wslCount: wslCount)
            ))
            for distro in sortedDistros {
                result.append(MachineScopeInfo(
                    machineId: machineId, fsKey: "wsl:\(distro)", distro: distro,
                    label: MachineScopeLabel.label(machineName: machineName, distro: distro, wslCount: wslCount)
                ))
            }
        }
        return result
    }

    /// Builds and orders the machine/scope groups of one hub scope.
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

        // env key ("machine/env") -> filesystem key, filesEnvID-aware.
        var fsByEnvKey: [String: String] = [:]
        for env in fleet.envs.values {
            fsByEnvKey["\(env.machineID)/\(env.envID)"] = MachineFilesystem.key(for: env)
        }
        func fsKey(machineId: String, envId: String) -> String {
            fsByEnvKey["\(machineId)/\(envId)"] ?? MachineFilesystem.key(forEnvID: envId)
        }

        // HubSession.id is hub-qualified, so the set is safe across hubs.
        var projectSessionIds = Set<String>()
        for p in projects {
            projectSessionIds.formUnion(p.sessions.map(\.id))
        }

        var groups: [MachineGroup] = []
        for machineId in machineIds.sorted() {
            let machine = fleet.machines[machineId]
            let trimmedName = machine?.name.trimmingCharacters(in: .whitespaces) ?? ""
            let machineName = trimmedName.isEmpty ? (machineId.isEmpty ? "未知电脑" : machineId) : trimmedName

            // Distinct WSL distros from envs, sessions and project locations.
            var distros = Set<String>()
            for env in fleet.envs.values where env.machineID == machineId && !isPluginEnv(env) {
                if let d = MachineFilesystem.wslDistro(env.envID) { distros.insert(d) }
            }
            for s in machineSessions where s.session.ref.machineID == machineId {
                if let d = MachineFilesystem.wslDistro(s.session.ref.envID) { distros.insert(d) }
            }
            for p in projects {
                guard projectBelongsToHub(p, hubId: hubId), let hp = p.hubProject else { continue }
                for loc in hp.locations where loc.machineID == machineId {
                    if let d = MachineFilesystem.wslDistro(loc.envID) { distros.insert(d) }
                }
            }
            let sortedDistros = distros.sorted()
            let wslCount = sortedDistros.count

            let scopeKeys = [MachineFilesystem.native] + sortedDistros.map { "wsl:\($0)" }
            for fs in scopeKeys {
                let distro = MachineFilesystem.wslDistro(fs)
                let label = MachineScopeLabel.label(machineName: machineName, distro: distro, wslCount: wslCount)

                let ms = machineSessions.filter {
                    $0.session.ref.machineID == machineId
                        && fsKey(machineId: machineId, envId: $0.session.ref.envID) == fs
                }
                let ps = projects.filter {
                    projectBelongsToHub($0, hubId: hubId)
                        && projectPresence($0, machineId: machineId, fsKey: fs) { envId in
                            fsKey(machineId: machineId, envId: envId)
                        }
                }
                let solo = listOrder(ms.filter { !projectSessionIds.contains($0.id) })

                var lastActiveMs = fs == MachineFilesystem.native ? (machine?.lastSeenMs ?? 0) : 0
                for s in ms { lastActiveMs = max(lastActiveMs, s.session.updatedAtMs) }
                for p in ps { lastActiveMs = max(lastActiveMs, p.lastActiveMs) }

                let waitingCount = ms.count { $0.state == .needsYou }

                groups.append(MachineGroup(
                    hubId: hubId,
                    machineId: machineId,
                    fsKey: fs,
                    name: label,
                    online: machine?.online ?? false,
                    lastActiveMs: lastActiveMs,
                    projects: ps.sorted { $0.lastActiveMs > $1.lastActiveMs },
                    solo: solo,
                    waitingCount: waitingCount,
                    runtimeEnvId: runtimeEnv(in: fleet, machineId: machineId, fsKey: fs)?.envID
                ))
            }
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
                fsKey: MachineFilesystem.native,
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

    /// R4 ordering for the phone: online scopes by latest activity desc,
    /// offline scopes last (also by activity desc); ties by localized label,
    /// then machine id and filesystem key so the order is stable.
    static func order(_ groups: [MachineGroup]) -> [MachineGroup] {
        groups.sorted { a, b in
            if a.online != b.online { return a.online }
            if a.lastActiveMs != b.lastActiveMs { return a.lastActiveMs > b.lastActiveMs }
            let cmp = a.name.localizedStandardCompare(b.name)
            if cmp != .orderedSame { return cmp == .orderedAscending }
            if a.machineId != b.machineId { return a.machineId < b.machineId }
            return a.fsKey < b.fsKey
        }
    }

    /// The group the phone expands by default: the most recent scope.
    static func defaultExpandedId(_ groups: [MachineGroup]) -> String? {
        groups.first?.id
    }

    /// Whether a project belongs to the hub scope: canonical projects carry
    /// `hubId`; legacy name-grouped projects do not, so their sessions decide.
    static func projectBelongsToHub(_ project: Project, hubId: String) -> Bool {
        if let projectHubId = project.hubId { return projectHubId == hubId }
        return project.sessions.contains { $0.hubId == hubId }
    }

    /// A project is present in a filesystem scope when a canonical location
    /// or one of its sessions runs in that scope's filesystem.
    static func projectPresence(
        _ project: Project,
        machineId: String,
        fsKey: String,
        fsKeyOfEnv: (String) -> String
    ) -> Bool {
        if let hp = project.hubProject,
           hp.locations.contains(where: {
               $0.machineID == machineId && fsKeyOfEnv($0.envID) == fsKey
           }) {
            return true
        }
        return project.sessions.contains {
            $0.session.ref.machineID == machineId
                && fsKeyOfEnv($0.session.ref.envID) == fsKey
        }
    }

    /// Deterministic ordering for candidate runtimes (web `compareRuntime`):
    /// online first, then the canonical env id `"runtime"`, then env id.
    private static func compareRuntimeEnv(_ a: Bonfire_V1_Env, _ b: Bonfire_V1_Env) -> Bool {
        if (a.status == .online) != (b.status == .online) { return a.status == .online }
        let aCanonical = a.envID == runtimeEnvID ? 1 : 0
        let bCanonical = b.envID == runtimeEnvID ? 1 : 0
        if aCanonical != bCanonical { return aCanonical > bCanonical }
        return a.envID < b.envID
    }

    /// The runtime env that shares the given filesystem scope. Selection is
    /// deterministic and never falls back to a herdr env.
    ///
    /// - fsKey: `MachineFilesystem.native` (default) or `"wsl:<distro>"`.
    static func runtimeEnv(
        in fleet: Fleet,
        machineId: String,
        fsKey: String = MachineFilesystem.native
    ) -> Bonfire_V1_Env? {
        let envs = fleet.envs.values.filter { $0.machineID == machineId && !isPluginEnv($0) }
        let runtimes = envs.filter {
            $0.hostKind == runtimeHostKind
                || ($0.envID == runtimeEnvID && $0.hostKind != "herdr")
        }
        return runtimes
            .filter { MachineFilesystem.key(for: $0) == fsKey }
            .sorted(by: compareRuntimeEnv)
            .first
    }

    /// The runtime env a client may start a session in for a scope: the
    /// physical machine online (when the record is known), the runtime online
    /// and advertising `start`. Returns nil for an absent, offline or
    /// capability-less runtime so R3 callers show the guidance instead of
    /// falling back to herdr or another filesystem's runtime (the WSL bug).
    static func startableRuntime(
        in fleet: Fleet,
        machineId: String,
        fsKey: String = MachineFilesystem.native
    ) -> Bonfire_V1_Env? {
        if let machine = fleet.machines[machineId], !machine.online { return nil }
        guard let env = runtimeEnv(in: fleet, machineId: machineId, fsKey: fsKey),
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
