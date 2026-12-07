import Foundation

// R2/R3 machine-first pickers (device spec decided 2026-12-07):
// NewSessionSheet, HAddProjectSheet and KeeperSheet choose a machine and
// target that machine's runtime env (MachineGroups.runtimeEnv). Plugin
// environments stay selectable as their own rows; herdr environments are
// never offered as start targets; a machine without a usable runtime gets
// an explicit disabled row plus the R3 enable guidance, never a herdr
// fallback.

/// One selectable target in the machine-first pickers.
struct MachinePick: Identifiable, Hashable {
    let hubId: String
    let machineId: String
    /// The env id to name in the request; empty for a missing-runtime row.
    let envId: String
    /// Row label: the machine name for a runtime row, "machine · env" for plugins.
    let label: String
    /// True for a plugin environment row (still an env-level choice).
    let isPlugin: Bool
    /// The machine has no eligible runtime (absent, disabled, offline or
    /// missing the required cap): the row explains R3 and cannot start.
    let missingRuntime: Bool
    /// Whether the target uses herdr permission/terminal semantics.
    let herdr: Bool

    var id: String { "\(hubId)|\(machineId)/\(envId)|\(isPlugin ? "plugin" : "machine")" }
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
        let machineIds = fleet.machines.values
            .filter { showsMachine($0.machineID) }
            .filter { $0.online || fleet.machines[$0.machineID] == nil }
            .map(\.machineID)
            .sorted { a, b in
                let an = fleet.machines[a]?.name ?? a
                let bn = fleet.machines[b]?.name ?? b
                let cmp = an.localizedStandardCompare(bn)
                return cmp == .orderedAscending || (cmp == .orderedSame && a < b)
            }

        var picks: [MachinePick] = []
        for machineId in machineIds {
            let machine = fleet.machines[machineId]
            let trimmed = machine?.name.trimmingCharacters(in: .whitespaces) ?? ""
            let name = trimmed.isEmpty ? machineId : trimmed

            let runtime = MachineGroups.runtimeEnv(in: fleet, machineId: machineId)
            if let runtime, runtimeEligible(runtime) {
                picks.append(MachinePick(
                    hubId: hubId, machineId: machineId, envId: runtime.envID,
                    label: name, isPlugin: false, missingRuntime: false,
                    herdr: EnvCaps(runtime).herdr
                ))
            } else {
                // A disabled machine row carries the R3 explanation in the UI.
                picks.append(MachinePick(
                    hubId: hubId, machineId: machineId, envId: "",
                    label: name, isPlugin: false, missingRuntime: true, herdr: false
                ))
            }

            // Plugin environments stay selectable as before (spec R2 note).
            let plugins = fleet.envs.values
                .filter { $0.machineID == machineId && $0.hostKind == "plugin" && runtimeEligible($0) }
                .sorted { $0.envID < $1.envID }
            for env in plugins {
                let envLabel = env.name.isEmpty ? env.envID : env.name
                picks.append(MachinePick(
                    hubId: hubId, machineId: machineId, envId: env.envID,
                    label: "\(name) · \(envLabel)", isPlugin: true, missingRuntime: false,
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
    /// The machine's display name.
    let machine: String
    let project: String
    let projectId: String
    /// Resolved runtime env id; empty when the machine has no usable runtime.
    let envId: String
    /// The directory the new/existing keeper should use on this machine.
    let cwd: String
    /// The keeper already running at this place, when one exists.
    let keeper: HubSession?
    /// The most recent candidate session at this place.
    let latest: HubSession?
    let runtimeMissing: Bool

    var id: String { "\(hubId)|\(machineId)|\(projectId.isEmpty ? project : projectId)" }

    /// The quiet line under the picker: existing keeper or where a new one starts.
    var whereLine: String {
        let who = HNames.projectKeeper(project)
        if runtimeMissing {
            return "这台电脑的 runtime 不可用，不能在这里开 \(who)"
        }
        return keeper.map { "\($0.machine) 上的 \(who)" } ?? "还没有 \(who)，会在 \(machine) 上开一个"
    }
}

enum KeeperMachineChoices {
    /// Groups KeeperTarget candidates by hub/machine/project and resolves the
    /// runtime env per machine.
    static func build(
        from targets: [KeeperTarget],
        fleetForHub: (String) -> Fleet
    ) -> [KeeperMachineChoice] {
        var groups: [String: [KeeperTarget]] = [:]
        for target in targets {
            let key = "\(target.hubId)|\(target.machineId)|\(target.projectId.isEmpty ? target.project : target.projectId)"
            groups[key, default: []].append(target)
        }

        return groups.values.map { list -> KeeperMachineChoice in
            let first = list[0]
            let fleet = fleetForHub(first.hubId)
            let runtime = MachineGroups.runtimeEnv(in: fleet, machineId: first.machineId)
            let runtimeId = runtime?.envID ?? ""

            let cwd = list.first(where: { $0.envId == runtimeId && !$0.cwd.isEmpty })?.cwd
                ?? list.max(by: { $0.lastActiveMs < $1.lastActiveMs })?.cwd
                ?? list.first(where: { !$0.cwd.isEmpty })?.cwd
                ?? ""
            let keeper = list.compactMap(\.keeper)
                .max { $0.session.updatedAtMs < $1.session.updatedAtMs }
            let latest = list.compactMap(\.latest)
                .max { $0.session.updatedAtMs < $1.session.updatedAtMs }

            return KeeperMachineChoice(
                hubId: first.hubId,
                machineId: first.machineId,
                machine: first.machine,
                project: first.project,
                projectId: first.projectId,
                envId: runtimeId,
                cwd: cwd,
                keeper: keeper,
                latest: latest,
                runtimeMissing: runtime == nil
            )
        }
        .sorted { a, b in
            let at = a.latest?.session.updatedAtMs ?? 0
            let bt = b.latest?.session.updatedAtMs ?? 0
            if at != bt { return at > bt }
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
            let here = matching.filter { $0.hubId == at.hubId && $0.machineId == at.machineId }
            if !at.cwd.isEmpty, let exact = here.first(where: { $0.cwd == at.cwd }) {
                return exact
            }
            return here.first ?? matching.first ?? choices.first
        }
        return matching.first ?? choices.first
    }
}
