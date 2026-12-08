import Foundation

// R2/R3 machine-first pickers (device spec decided 2026-12-07):
// NewSessionSheet, HAddProjectSheet and KeeperSheet choose a machine and
// target that machine's runtime env (MachineGroups.runtimeEnv). Plugin
// environments stay selectable as their own rows; herdr environments are
// never offered as start targets; a machine without a usable runtime gets
// an explicit disabled row plus the R3 enable guidance, never a herdr
// fallback.

/// One selectable target in the machine-first pickers. A machine row is a
/// filesystem scope (the host native FS or one WSL distro); a plugin row is
/// an env-level target that does not share the normal filesystem.
struct MachinePick: Identifiable, Hashable {
    let hubId: String
    let machineId: String
    /// Filesystem scope for machine rows (`MachineFilesystem`); "" for plugins.
    let fsKey: String
    /// The env id to name in the request; empty for a missing-runtime scope row.
    let envId: String
    /// Row label: the scope label ("my-pc" / "my-pc · WSL" / "machine · plugin").
    let label: String
    /// True for a plugin environment row (still an env-level choice).
    let isPlugin: Bool
    /// The scope has no eligible runtime (absent, disabled, offline or
    /// missing the required cap): the row explains R3 and cannot start.
    let missingRuntime: Bool
    /// Whether the target uses herdr permission/terminal semantics.
    let herdr: Bool

    var id: String {
        if isPlugin { return "\(hubId)|plugin|\(machineId)|\(envId)" }
        return "\(hubId)|scope|\(machineId)|\(fsKey)"
    }
    var available: Bool { !missingRuntime && !envId.isEmpty }
}

enum MachinePicks {
    /// R3 guidance shown for a machine whose runtime is not usable.
    static let runtimeMissingMessage = "这台电脑的 runtime 环境不可用：客户端发起的会话都在 runtime 里运行，不会退回终端里的 herdr。请确认 Bonfire 在这台电脑上运行，并在 ~/.bonfire/config.toml 的 [runtime] 里设置 enabled = true 后重启 Bonfire。"

    /// Machine-first start targets for NewSession-style flows.
    static func startPicks(
        hubId: String,
        isHubOnline: Bool,
        role: String,
        fleet: Fleet,
        showsMachine: (String) -> Bool = { _ in true }
    ) -> [MachinePick] {
        guard isHubOnline, role == "owner" else { return [] }
        return machinePicks(hubId: hubId, fleet: fleet, showsMachine: showsMachine) { env in
            env.status == .online && EnvCaps(env).start
        }
    }

    /// Machine-first add-project targets: the runtime (or a plugin env) must
    /// be online and advertise the `"folders"` cap used by BrowseFolders and
    /// AddProject.
    static func addProjectPicks(
        hubId: String,
        isHubOnline: Bool,
        role: String,
        hasAddProject: Bool,
        fleet: Fleet,
        showsMachine: (String) -> Bool = { _ in true }
    ) -> [MachinePick] {
        guard isHubOnline, role == "owner", hasAddProject else { return [] }
        return machinePicks(hubId: hubId, fleet: fleet, showsMachine: showsMachine) { env in
            env.status == .online && env.caps.contains("folders")
        }
    }

    private static func machinePicks(
        hubId: String,
        fleet: Fleet,
        showsMachine: (String) -> Bool,
        runtimeEligible: (Bonfire_V1_Env) -> Bool
    ) -> [MachinePick] {
        // One row per filesystem scope: the physical host native FS and each
        // WSL distro (R4 WSL follow-up). Offline physical machines are skipped.
        let scopes = MachineGroups.scopes(in: fleet, showsMachine: showsMachine).filter { scope in
            if let machine = fleet.machines[scope.machineId], !machine.online { return false }
            return true
        }

        var picks: [MachinePick] = []
        for scope in scopes {
            let runtime = MachineGroups.runtimeEnv(in: fleet, machineId: scope.machineId, fsKey: scope.fsKey)
            if let runtime, runtimeEligible(runtime) {
                picks.append(MachinePick(
                    hubId: hubId, machineId: scope.machineId, fsKey: scope.fsKey, envId: runtime.envID,
                    label: scope.label, isPlugin: false, missingRuntime: false,
                    herdr: EnvCaps(runtime).herdr
                ))
            } else {
                // A disabled scope row carries the R3 explanation in the UI.
                picks.append(MachinePick(
                    hubId: hubId, machineId: scope.machineId, fsKey: scope.fsKey, envId: "",
                    label: scope.label, isPlugin: false, missingRuntime: true, herdr: false
                ))
            }
        }

        // Plugin environments are physical-machine-level targets (they do not
        // share a WSL filesystem), so emit each once per machine even when the
        // machine has several WSL scopes. Live plugins report custom host kinds
        // / "plugin:" ids, not the sleeping placeholder's hostKind "plugin" (#3).
        let machineIdsWithScopes = Array(Set(scopes.map(\.machineId))).sorted()
        for machineId in machineIdsWithScopes {
            let rawMachineName = fleet.machines[machineId]?.name.trimmingCharacters(in: .whitespaces) ?? ""
            let machineName = rawMachineName.isEmpty ? machineId : rawMachineName
            let plugins = fleet.envs.values
                .filter { $0.machineID == machineId && MachineGroups.isPluginEnv($0) && runtimeEligible($0) }
                .sorted { $0.envID < $1.envID }
            for env in plugins {
                let envLabel = env.name.isEmpty ? env.envID : env.name
                picks.append(MachinePick(
                    hubId: hubId, machineId: machineId, fsKey: "", envId: env.envID,
                    label: "\(machineName) · \(envLabel)", isPlugin: true, missingRuntime: false,
                    herdr: EnvCaps(env).herdr
                ))
            }
        }
        return picks
    }
}

/// One machine choice in the Keeper sheet: a project on one machine, targeting
/// that machine's runtime env (R2). Projects the richer `KeeperTarget`
/// candidates (running sessions plus canonical locations) onto machine rows.
struct KeeperMachineChoice: Identifiable {
    let hubId: String
    let machineId: String
    /// Filesystem scope (`MachineFilesystem.native` or `wsl:<distro>`).
    let fsKey: String
    /// The scope's display label ("my-pc" / "my-pc · WSL" / "my-pc · WSL (Ubuntu)").
    let scopeLabel: String
    let project: String
    let projectId: String
    /// Resolved startable runtime env id; empty when the scope has no usable runtime.
    let envId: String
    /// The directory the new/existing keeper should use in this scope.
    let cwd: String
    /// Latest activity among the projected candidates (zero-session canonical
    /// locations carry `KeeperTarget.lastActiveMs`).
    let lastActiveMs: Int64
    /// The keeper already running at this place, when one exists.
    let keeper: HubSession?
    /// The most recent candidate session at this place.
    let latest: HubSession?
    let runtimeMissing: Bool

    var id: String { "\(hubId)|\(machineId)|\(fsKey)|\(projectId.isEmpty ? project : projectId)" }

    /// The quiet line under the picker: existing keeper or where a new one starts.
    var whereLine: String {
        let who = HNames.projectKeeper(project)
        if runtimeMissing {
            return "这台电脑的 runtime 不可用，不能在这里开 \(who)"
        }
        return keeper.map { _ in "\(scopeLabel) 上的 \(who)" } ?? "还没有 \(who)，会在 \(scopeLabel) 上开一个"
    }

    /// The directory to send with the ask: the directory the user came from
    /// only when the ask is for this same project and filesystem scope
    /// (review #4 + WSL follow-up), otherwise the projected candidate
    /// directory. Native and its runtime share a filesystem (R1); a WSL
    /// distro's paths never apply to the Windows native runtime.
    func preferredCwd(ask: KeeperAsk) -> String {
        let sameProject = ask.projectId.map { !$0.isEmpty && $0 == projectId } ?? (ask.project == project)
        guard sameProject, let at = ask.at,
              at.hubId == hubId,
              at.machineId == machineId,
              !at.cwd.isEmpty else { return cwd }
        if !at.envId.isEmpty, MachineFilesystem.key(forEnvID: at.envId) != fsKey {
            return cwd
        }
        return at.cwd
    }
}

enum KeeperMachineChoices {
    /// Groups KeeperTarget candidates by hub/machine/filesystem/project and
    /// resolves the runtime sharing that filesystem scope (WSL-aware).
    static func build(
        from targets: [KeeperTarget],
        fleetForHub: (String) -> Fleet
    ) -> [KeeperMachineChoice] {
        var groups: [String: [KeeperTarget]] = [:]
        var fleetByHub: [String: Fleet] = [:]
        for target in targets {
            let fleet = fleetForHub(target.hubId)
            fleetByHub[target.hubId] = fleet
            var fsByEnvKey: [String: String] = [:]
            for env in fleet.envs.values {
                fsByEnvKey["\(env.machineID)/\(env.envID)"] = MachineFilesystem.key(for: env)
            }
            let fs = fsByEnvKey["\(target.machineId)/\(target.envId)"]
                ?? MachineFilesystem.key(forEnvID: target.envId)
            let key = "\(target.hubId)|\(target.machineId)|\(fs)|\(target.projectId.isEmpty ? target.project : target.projectId)"
            groups[key, default: []].append(target)
        }

        return groups.values.map { list -> KeeperMachineChoice in
            let first = list[0]
            let fleet = fleetByHub[first.hubId] ?? fleetForHub(first.hubId)
            let fs = MachineFilesystem.key(forEnvID: first.envId)
            // R2/R3: only a machine-online, online, start-capable runtime in
            // this filesystem scope is available (review #5 + WSL fix).
            let runtime = MachineGroups.startableRuntime(in: fleet, machineId: first.machineId, fsKey: fs)
            let runtimeId = runtime?.envID ?? ""
            let lastActiveMs = list.map(\.lastActiveMs).max() ?? 0

            let cwd = list.first(where: { $0.envId == runtimeId && !$0.cwd.isEmpty })?.cwd
                ?? list.max(by: { $0.lastActiveMs < $1.lastActiveMs })?.cwd
                ?? list.first(where: { !$0.cwd.isEmpty })?.cwd
                ?? ""
            let keeper = list.compactMap(\.keeper)
                .max { $0.session.updatedAtMs < $1.session.updatedAtMs }
            let latest = list.compactMap(\.latest)
                .max { $0.session.updatedAtMs < $1.session.updatedAtMs }

            let scopeLabel = MachineGroups.scopes(in: fleet)
                .first { $0.machineId == first.machineId && $0.fsKey == fs }?.label
                ?? first.machine

            return KeeperMachineChoice(
                hubId: first.hubId,
                machineId: first.machineId,
                fsKey: fs,
                scopeLabel: scopeLabel,
                project: first.project,
                projectId: first.projectId,
                envId: runtimeId,
                cwd: cwd,
                lastActiveMs: lastActiveMs,
                keeper: keeper,
                latest: latest,
                runtimeMissing: runtime == nil
            )
        }
        .sorted { a, b in
            if a.lastActiveMs != b.lastActiveMs { return a.lastActiveMs > b.lastActiveMs }
            return a.id < b.id
        }
    }

    /// Project names for the project picker, first occurrence order.
    static func projectNames(_ choices: [KeeperMachineChoice]) -> [String] {
        var seen = Set<String>()
        return choices.map(\.project).filter { seen.insert($0).inserted }
    }

    /// The choice to preselect: explicit project id/name first, then the
    /// machine the user came from (and its directory), else the first.
    static func pick(_ choices: [KeeperMachineChoice], _ ask: KeeperAsk) -> KeeperMachineChoice? {
        let matching: [KeeperMachineChoice]
        if let pid = ask.projectId, !pid.isEmpty {
            let byId = choices.filter { $0.projectId == pid }
            matching = byId.isEmpty
                ? (ask.project.map { p in choices.filter { $0.project == p } } ?? choices)
                : byId
        } else {
            matching = ask.project.map { p in choices.filter { $0.project == p } } ?? choices
        }
        if let at = ask.at {
            var here = matching.filter { $0.hubId == at.hubId && $0.machineId == at.machineId }
            // Prefer the same filesystem scope (native vs a WSL distro).
            if !at.envId.isEmpty {
                let atFS = MachineFilesystem.key(forEnvID: at.envId)
                let fsHere = here.filter { $0.fsKey == atFS }
                if !fsHere.isEmpty { here = fsHere }
            }
            if !at.cwd.isEmpty, let exact = here.first(where: { $0.cwd == at.cwd }) {
                return exact
            }
            return here.first ?? matching.first ?? choices.first
        }
        return matching.first ?? choices.first
    }
}
