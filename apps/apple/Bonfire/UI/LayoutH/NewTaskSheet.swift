import PhotosUI
import SwiftUI

// Unified mobile / iPad sheet for 「新建任务」「新建 Leader」「新建 Worker」
// (docs/layout.md 14.3, 13.7; docs/design-system.md 7.3; docs/multiplatform.md 3.5).

enum NewTaskSheetMode: Equatable, Identifiable {
    case newTask(
        hubId: String? = nil,
        machineId: String? = nil,
        projectId: String? = nil,
        cwd: String? = nil,
        preferKeeper: Bool = false
    )
    case newLeader(
        hubId: String,
        taskId: String,
        machineId: String,
        projectId: String?,
        projectName: String,
        cwd: String
    )
    case newWorker(
        hubId: String,
        taskId: String,
        leaders: [TaskLeaderTab],
        defaultLeaderKey: String,
        machineId: String,
        projectId: String?,
        projectName: String,
        cwd: String
    )

    var id: String {
        switch self {
        case let .newTask(hubId, machineId, projectId, cwd, preferKeeper):
            "newTask|\(hubId ?? "")|\(machineId ?? "")|\(projectId ?? "")|\(cwd ?? "")|\(preferKeeper)"
        case let .newLeader(hubId, taskId, _, _, _, _):
            "newLeader|\(hubId)|\(taskId)"
        case let .newWorker(hubId, taskId, _, defaultLeaderKey, _, _, _, _):
            "newWorker|\(hubId)|\(taskId)|\(defaultLeaderKey)"
        }
    }

    var title: String {
        switch self {
        case .newTask: "新建任务"
        case .newLeader: "新建 Leader"
        case .newWorker: "新建 Worker"
        }
    }

    var promptPlaceholder: String {
        switch self {
        case .newTask: "描述任务，@ 引用文件"
        case .newLeader, .newWorker: "描述任务…"
        }
    }

    var isNewTask: Bool {
        if case .newTask = self { return true }
        return false
    }
}

enum NewTaskWorktreeChoice: String, Equatable, Hashable, CaseIterable, Identifiable {
    case newWorktree
    case projectDir
    case sameWorktree
    case leaderWorktree

    var id: String { rawValue }

    var label: String {
        switch self {
        case .newWorktree: "新 worktree"
        case .projectDir: "项目目录"
        case .sameWorktree: "同一个 worktree"
        case .leaderWorktree: "Leader 的 worktree"
        }
    }

    var createsNewWorktree: Bool { self == .newWorktree }
}

/// Pure, unit-testable rules for `NewTaskSheet` (docs/layout.md 14.3, 13.7, 13.10).
enum NewTaskSheetRules {
    static let canonicalAgents: [String] = ["claude", "codex", "pi", "agy", "grok"]
    static let defaultPermissionModes: Set<String> = ["default", "on-request:workspace-write"]

    struct TargetOption: Identifiable, Hashable {
        let hubId: String
        let machineId: String
        let machineName: String
        let envId: String
        let fsKey: String
        let online: Bool
        let available: Bool
        let missingRuntime: Bool
        let isPlugin: Bool
        let herdr: Bool
        let projectId: String
        let projectName: String
        let cwd: String
        let workspace: String
        let lastActiveMs: Int64

        var id: String { "\(hubId)|\(machineId)|\(envId)|\(projectId.isEmpty ? cwd : projectId)" }
        var recentKey: String { "\(hubId)|\(machineId)|\(projectId.isEmpty ? cwd : projectId)" }
    }

    struct MachineGroup: Identifiable, Equatable {
        let id: String
        let hubId: String
        let machineId: String
        let machineName: String
        let online: Bool
        let missingRuntime: Bool
        let targets: [TargetOption]
    }

    enum AgentOption: Identifiable, Equatable {
        case launcher(agent: String, launcherName: String, label: String, installed: Bool, detail: String?)
        case projectKeeper(projectName: String)

        var id: String {
            switch self {
            case let .launcher(agent, launcherName, _, installed, _):
                installed ? "launcher|\(launcherName)" : "uninstalled|\(agent)"
            case .projectKeeper:
                "projectKeeper"
            }
        }

        var isKeeper: Bool {
            if case .projectKeeper = self { return true }
            return false
        }

        var isInstalled: Bool {
            switch self {
            case let .launcher(_, _, _, installed, _): installed
            case .projectKeeper: true
            }
        }

        var label: String {
            switch self {
            case let .launcher(_, _, label, _, _): label
            case let .projectKeeper(name): HNames.projectKeeper(name)
            }
        }

        var agentKind: String? {
            if case let .launcher(agent, _, _, _, _) = self { return agent }
            return nil
        }

        var launcherName: String? {
            if case let .launcher(_, name, _, installed, _) = self, installed { return name }
            return nil
        }
    }

    static func normalizeAgentKind(_ raw: String) -> String {
        let lower = raw.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        if lower.hasPrefix("claude") { return "claude" }
        if lower.hasPrefix("codex") { return "codex" }
        if lower == "pi" || lower.hasPrefix("pi-") || lower.hasPrefix("pi_") { return "pi" }
        if lower.hasPrefix("agy") || lower.hasPrefix("antigravity") { return "agy" }
        if lower.hasPrefix("grok") { return "grok" }
        return lower
    }

    /// Groups target options by computer: online computers first (by name), offline computers last (dimmed & disabled).
    static func groupByMachine(_ targets: [TargetOption], offlineMachines: [(hubId: String, machineId: String, machineName: String)]) -> [MachineGroup] {
        var map: [String: (hubId: String, machineId: String, machineName: String, online: Bool, missingRuntime: Bool, targets: [TargetOption])] = [:]
        for t in targets {
            let key = "\(t.hubId)|\(t.machineId)"
            if var existing = map[key] {
                existing.targets.append(t)
                existing.online = existing.online || t.online
                existing.missingRuntime = existing.missingRuntime && t.missingRuntime
                map[key] = existing
            } else {
                map[key] = (t.hubId, t.machineId, t.machineName, t.online, t.missingRuntime, [t])
            }
        }
        for off in offlineMachines {
            let key = "\(off.hubId)|\(off.machineId)"
            if map[key] == nil {
                map[key] = (off.hubId, off.machineId, off.machineName, false, false, [])
            }
        }
        return map.values
            .map { entry in
                let sortedTargets = entry.targets.sorted { a, b in
                    if a.lastActiveMs != b.lastActiveMs { return a.lastActiveMs > b.lastActiveMs }
                    return a.projectName.localizedStandardCompare(b.projectName) == .orderedAscending
                }
                return MachineGroup(
                    id: "\(entry.hubId)|\(entry.machineId)",
                    hubId: entry.hubId,
                    machineId: entry.machineId,
                    machineName: entry.machineName,
                    online: entry.online,
                    missingRuntime: entry.missingRuntime,
                    targets: sortedTargets
                )
            }
            .sorted { a, b in
                if a.online != b.online { return a.online }
                return a.machineName.localizedStandardCompare(b.machineName) == .orderedAscending
            }
    }

    /// Canonical agent options matching layout 13.10 & 14.3:
    /// Claude Code, Codex, Pi, Antigravity, Grok (missing ones shown disabled with 「未安装」),
    /// any extra installed launchers, and `<project> Keeper` LAST in `.newTask` mode when supported.
    static func buildAgentOptions(
        launchers: [Bonfire_V1_Launcher],
        loaded: Bool,
        includeProjectKeeper: Bool,
        projectName: String
    ) -> [AgentOption] {
        var used: Set<String> = []
        var out: [AgentOption] = []

        for kind in canonicalAgents {
            let matches = launchers.filter { normalizeAgentKind($0.agent.isEmpty ? $0.name : $0.agent) == kind }
            if !matches.isEmpty {
                for l in matches {
                    used.insert(l.name)
                    let fullName = HomeLayoutRules.fullAgentName(kind)
                    let desc = l.description_p.trimmed
                    let detail = (!desc.isEmpty && desc != fullName) ? desc : nil
                    out.append(.launcher(agent: kind, launcherName: l.name, label: fullName, installed: true, detail: detail))
                }
            } else if loaded {
                out.append(.launcher(agent: kind, launcherName: "", label: HomeLayoutRules.fullAgentName(kind), installed: false, detail: "未安装"))
            }
        }

        for l in launchers where !used.contains(l.name) {
            let kind = normalizeAgentKind(l.agent.isEmpty ? l.name : l.agent)
            let label = l.description_p.trimmed.nonEmpty ?? HomeLayoutRules.fullAgentName(kind)
            out.append(.launcher(agent: kind, launcherName: l.name, label: label, installed: true, detail: nil))
        }

        if includeProjectKeeper, let name = projectName.trimmed.nonEmpty {
            out.append(.projectKeeper(projectName: name))
        }
        return out
    }

    static func worktreeChoices(for mode: NewTaskSheetMode) -> [NewTaskWorktreeChoice] {
        switch mode {
        case .newTask: [.newWorktree, .projectDir]
        case .newLeader: [.sameWorktree, .newWorktree]
        case .newWorker: [.leaderWorktree, .newWorktree]
        }
    }

    static func defaultWorktree(for mode: NewTaskSheetMode) -> NewTaskWorktreeChoice {
        switch mode {
        case .newTask: .newWorktree
        case .newLeader: .sameWorktree
        case .newWorker: .leaderWorktree
        }
    }

    static func isDefaultPermission(_ mode: String) -> Bool {
        mode.isEmpty || defaultPermissionModes.contains(mode)
    }

    static func modelPillLabel(model: String, effort: String) -> String {
        let m = model.isEmpty ? "" : modelName(model)
        if !m.isEmpty && !effort.isEmpty { return "\(m) · \(effort)" }
        if !m.isEmpty { return m }
        if !effort.isEmpty { return effort }
        return "模型"
    }

    /// Persists recent cross-computer `machine · project` targets for `.newTask` mode.
    static func recentKeys(defaults: UserDefaults = .standard, key: String = "bonfire.newTask.recentTargets.v1") -> [String] {
        defaults.stringArray(forKey: key) ?? []
    }

    static func recordRecentKey(
        _ recentKey: String,
        defaults: UserDefaults = .standard,
        key: String = "bonfire.newTask.recentTargets.v1"
    ) {
        guard !recentKey.isEmpty else { return }
        var next = [recentKey] + recentKeys(defaults: defaults, key: key).filter { $0 != recentKey }
        if next.count > 8 { next = Array(next.prefix(8)) }
        defaults.set(next, forKey: key)
    }
}

/// Unified bottom sheet for 「新建任务」「新建 Leader」「新建 Worker」 (docs/layout.md 14.3, 13.7).
struct NewTaskSheet: View {
    let hubs: Hubs
    let mode: NewTaskSheetMode
    let onOpenSession: (_ hubId: String, _ key: String) -> Void
    let onStartSession: (Starting) -> Void
    var onCreatedLeader: ((_ hubId: String, _ taskId: String, _ leaderKey: String) -> Void)? = nil
    var onCreatedWorker: ((_ hubId: String, _ taskId: String, _ workerKey: String) -> Void)? = nil
    var onAddProject: ((_ hubId: String?) -> Void)? = nil

    @Environment(\.dismiss) private var dismiss
    @Environment(\.displayScale) private var displayScale

    @State private var selectedTargetId: String = ""
    @State private var parentLeaderKey: String = ""
    @State private var prompt: String = ""
    @State private var launchers: [Bonfire_V1_Launcher] = []
    @State private var launchersLoaded = false
    @State private var launchersFailed = false
    @State private var takesFiles = false
    @State private var selectedAgentId: String = ""
    @State private var models: [Bonfire_V1_ModelOption] = []
    @State private var modelLabel = ""
    @State private var effort = ""
    @State private var permissionMode = ""
    @State private var worktreeChoice: NewTaskWorktreeChoice
    @State private var targetPickerOpen = false
    @State private var optionsSheetOpen = false
    @State private var pickPhotos = false
    @State private var photos: [PhotosPickerItem] = []
    @State private var outgoing = Outgoing()
    @State private var busy = false
    @State private var error: String?
    @State private var seeded = false
    @FocusState private var promptFocused: Bool

    init(
        hubs: Hubs,
        mode: NewTaskSheetMode,
        onOpenSession: @escaping (_ hubId: String, _ key: String) -> Void,
        onStartSession: @escaping (Starting) -> Void,
        onCreatedLeader: ((_ hubId: String, _ taskId: String, _ leaderKey: String) -> Void)? = nil,
        onCreatedWorker: ((_ hubId: String, _ taskId: String, _ workerKey: String) -> Void)? = nil,
        onAddProject: ((_ hubId: String?) -> Void)? = nil
    ) {
        self.hubs = hubs
        self.mode = mode
        self.onOpenSession = onOpenSession
        self.onStartSession = onStartSession
        self.onCreatedLeader = onCreatedLeader
        self.onCreatedWorker = onCreatedWorker
        self.onAddProject = onAddProject
        _worktreeChoice = State(initialValue: NewTaskSheetRules.defaultWorktree(for: mode))
        if case let .newWorker(_, _, leaders, defaultKey, _, _, _, _) = mode {
            _parentLeaderKey = State(initialValue: defaultKey.isEmpty ? (leaders.first?.id ?? "") : defaultKey)
        }
    }

    // MARK: - Derived target & capability state

    private var allTargets: [NewTaskSheetRules.TargetOption] {
        var out: [NewTaskSheetRules.TargetOption] = []
        var seen: Set<String> = []
        for hub in hubs.scopedHubs where hub.account.role == "owner" {
            let hubOnline = hub.demo ? !hub.debugOffline : hub.status.isOnline
            let picks = MachinePicks.startPicks(
                hubId: hub.id,
                isHubOnline: hubOnline,
                role: hub.account.role,
                fleet: hub.fleet
            ) { hubs.shows(hub, machineID: $0) }
            let picksByMachine = Dictionary(grouping: picks, by: \.machineId)

            for proj in hubs.projects(hubId: hub.id) {
                let locations: [(machineId: String, envId: String, dir: String)] = {
                    if let hp = proj.hubProject, !hp.locations.isEmpty {
                        return hp.locations.map { ($0.machineID, $0.envID, $0.dir) }
                    }
                    return proj.sessions.compactMap { s in
                        guard !s.session.cwd.isEmpty else { return nil }
                        return (s.session.ref.machineID, s.session.ref.envID, s.session.cwd)
                    }
                }()
                for loc in locations where !loc.machineId.isEmpty && !loc.dir.isEmpty {
                    let machine = hub.fleet.machines[loc.machineId]
                    let machineName = machine?.name.trimmed.nonEmpty ?? loc.machineId
                    let machineOnline = hubOnline && (machine?.online ?? true)
                    let fsKey = MachineFilesystem.key(forEnvID: loc.envId)
                    let pick = picksByMachine[loc.machineId]?.first(where: { $0.available && ($0.isPlugin ? $0.envId == loc.envId : $0.fsKey == fsKey) })
                        ?? picksByMachine[loc.machineId]?.first(where: \.available)
                        ?? picksByMachine[loc.machineId]?.first
                    let cleanDir = ProjectRemoval.stripTrailingSeparator(loc.dir)
                    let target = NewTaskSheetRules.TargetOption(
                        hubId: hub.id,
                        machineId: loc.machineId,
                        machineName: machineName,
                        envId: pick?.envId ?? loc.envId,
                        fsKey: pick?.fsKey ?? fsKey,
                        online: machineOnline,
                        available: machineOnline && (pick?.available ?? false),
                        missingRuntime: pick?.missingRuntime ?? false,
                        isPlugin: pick?.isPlugin ?? false,
                        herdr: pick?.herdr ?? false,
                        projectId: proj.projectId ?? "",
                        projectName: proj.name,
                        cwd: cleanDir,
                        workspace: "",
                        lastActiveMs: proj.lastActiveMs
                    )
                    if seen.insert(target.id).inserted {
                        out.append(target)
                    }
                }
            }
        }
        return out.sorted { a, b in
            if a.online != b.online { return a.online }
            if a.lastActiveMs != b.lastActiveMs { return a.lastActiveMs > b.lastActiveMs }
            return a.projectName.localizedStandardCompare(b.projectName) == .orderedAscending
        }
    }

    private var offlineMachines: [(hubId: String, machineId: String, machineName: String)] {
        var out: [(String, String, String)] = []
        for hub in hubs.scopedHubs where hub.account.role == "owner" {
            for m in hub.fleet.machines.values where !m.online && hubs.shows(hub, machineID: m.machineID) {
                out.append((hub.id, m.machineID, m.name.trimmed.nonEmpty ?? m.machineID))
            }
        }
        return out
    }

    private var machineGroups: [NewTaskSheetRules.MachineGroup] {
        NewTaskSheetRules.groupByMachine(allTargets, offlineMachines: offlineMachines)
    }

    private var selectedTarget: NewTaskSheetRules.TargetOption? {
        if let found = allTargets.first(where: { $0.id == selectedTargetId }) {
            return found
        }
        return allTargets.first(where: \.available) ?? allTargets.first(where: \.online) ?? allTargets.first
    }

    private var recentTargets: [NewTaskSheetRules.TargetOption] {
        let online = allTargets.filter(\.online)
        let byRecent = Dictionary(online.map { ($0.recentKey, $0) }, uniquingKeysWith: { a, _ in a })
        var ordered: [NewTaskSheetRules.TargetOption] = []
        var seen: Set<String> = []
        for key in NewTaskSheetRules.recentKeys() {
            if let t = byRecent[key], seen.insert(t.id).inserted {
                ordered.append(t)
            }
        }
        for t in online where ordered.count < 5 {
            if seen.insert(t.id).inserted {
                ordered.append(t)
            }
        }
        return Array(ordered.prefix(5))
    }

    private var lockedHubId: String {
        switch mode {
        case .newTask: selectedTarget?.hubId ?? hubs.activeHub?.id ?? ""
        case let .newLeader(hubId, _, _, _, _, _): hubId
        case let .newWorker(hubId, _, _, _, _, _, _, _): hubId
        }
    }

    private var activeHub: Hub? {
        hubs.hub(lockedHubId) ?? hubs.activeHub
    }

    private var activeMachineId: String {
        switch mode {
        case .newTask: selectedTarget?.machineId ?? ""
        case let .newLeader(_, _, machineId, _, _, _): machineId
        case let .newWorker(_, _, _, _, machineId, _, _, _): machineId
        }
    }

    private var activeMachineName: String {
        if case .newTask = mode, let t = selectedTarget { return t.machineName }
        let m = activeHub?.fleet.machines[activeMachineId]
        return m?.name.trimmed.nonEmpty ?? activeMachineId
    }

    private var activeProjectId: String {
        switch mode {
        case .newTask: selectedTarget?.projectId ?? ""
        case let .newLeader(_, _, _, pid, _, _): pid ?? ""
        case let .newWorker(_, _, _, _, _, pid, _, _): pid ?? ""
        }
    }

    private var activeProjectName: String {
        switch mode {
        case .newTask: selectedTarget?.projectName ?? ""
        case let .newLeader(_, _, _, _, name, _): name
        case let .newWorker(_, _, _, _, _, _, name, _): name
        }
    }

    private var activeCwd: String {
        switch mode {
        case .newTask:
            return selectedTarget?.cwd ?? ""
        case let .newLeader(_, _, _, _, _, cwd):
            return cwd
        case let .newWorker(_, _, _, _, _, _, _, cwd):
            if let leaderCwd = activeHub?.fleet.sessions[parentLeaderKey]?.cwd.trimmed.nonEmpty {
                return leaderCwd
            }
            return cwd
        }
    }

    private var activeEnvId: String {
        if case .newTask = mode, let t = selectedTarget { return t.envId }
        guard let hub = activeHub else { return "" }
        if case .newWorker = mode, let s = hub.fleet.sessions[parentLeaderKey] {
            let fsKey = MachineFilesystem.key(forEnvID: s.ref.envID)
            if let rt = MachineGroups.startableRuntime(in: hub.fleet, machineId: s.ref.machineID, fsKey: fsKey) {
                return rt.envID
            }
            return s.ref.envID
        }
        if let rt = MachineGroups.startableRuntime(in: hub.fleet, machineId: activeMachineId, fsKey: MachineFilesystem.native) {
            return rt.envID
        }
        return hub.fleet.envs.values.first(where: { $0.machineID == activeMachineId && $0.status == .online })?.envID ?? ""
    }

    private var canUseKeeperOption: Bool {
        guard mode.isNewTask, let hub = activeHub else { return false }
        return hub.hasTeams && hub.canSteer && !activeProjectName.isEmpty
    }

    private var agentOptions: [NewTaskSheetRules.AgentOption] {
        NewTaskSheetRules.buildAgentOptions(
            launchers: launchers,
            loaded: launchersLoaded,
            includeProjectKeeper: canUseKeeperOption,
            projectName: activeProjectName
        )
    }

    private var selectedAgent: NewTaskSheetRules.AgentOption? {
        if let found = agentOptions.first(where: { $0.id == selectedAgentId && $0.isInstalled }) {
            return found
        }
        return agentOptions.first(where: { $0.isInstalled && !$0.isKeeper }) ?? agentOptions.first(where: \.isInstalled)
    }

    private var isKeeperSelected: Bool {
        selectedAgent?.isKeeper == true
    }

    private var selectedAgentKind: String {
        selectedAgent?.agentKind ?? ""
    }

    private var supportsWorktrees: Bool {
        guard !isKeeperSelected, let hub = activeHub else { return false }
        if hub.demo { return hub.hasUserLeaders }
        return hub.envSupportsWorktrees(machineId: activeMachineId, envId: activeEnvId)
    }

    private var availableEfforts: [String] {
        let m = models.first { $0.label == modelLabel }
        return m.map(\.efforts).flatMap { $0.isEmpty ? nil : $0 } ?? effortLevels(selectedAgentKind)
    }

    private var availablePermissionModes: [String] {
        let isHerdr = selectedTarget?.herdr ?? false
        return startPermissionModes(selectedAgentKind, herdr: isHerdr)
    }

    private var canSubmit: Bool {
        guard !busy else { return false }
        let hasWords = !prompt.trimmed.isEmpty || (!isKeeperSelected && !outgoing.files.isEmpty)
        guard hasWords, outgoing.ready else { return false }
        if mode.isNewTask {
            guard let t = selectedTarget, t.online else { return false }
            if isKeeperSelected { return !t.cwd.isEmpty }
            return t.available && selectedAgent?.launcherName != nil && !t.cwd.isEmpty
        }
        return !activeMachineId.isEmpty && !activeEnvId.isEmpty && selectedAgent?.launcherName != nil
    }

    private var launcherLoadKey: String {
        "\(lockedHubId)|\(activeMachineId)|\(activeEnvId)"
    }

    private var modelLoadKey: String {
        "\(launcherLoadKey)|\(selectedAgent?.launcherName ?? "")"
    }

    // MARK: - Body

    var body: some View {
        let hairline = 1 / max(displayScale, 1)
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: Space.lg) {
                    targetHeaderRow

                    if mode.isNewTask && !recentTargets.isEmpty {
                        recentTargetsStrip
                    }

                    if case .newTask = mode, let t = selectedTarget, t.missingRuntime {
                        NoticeLine(kind: .warning, text: MachinePicks.runtimeMissingMessage)
                            .font(.dsSm)
                    } else if launchersFailed {
                        NoticeLine(
                            kind: .error,
                            text: "读不到 \(activeMachineName) 上的 agent",
                            action: NoticeAction(label: "重试") { Task { await loadLaunchers() } }
                        )
                        .font(.dsSm)
                    }

                    promptCard(hairline: hairline)

                    if let error {
                        NoticeLine(kind: .error, text: error, action: NoticeAction(label: "关掉提示", symbol: BonfireIcon.close.systemName) { self.error = nil })
                            .font(.dsSm)
                    }

                    HStack {
                        Spacer(minLength: 0)
                        sendButton
                    }
                }
                .padding(.horizontal, Space.xl)
                .padding(.top, Space.md)
                .padding(.bottom, Space.xxl)
            }
            .scrollDismissesKeyboard(.interactively)
            .background(Color.bg.ignoresSafeArea())
            .navigationTitle(mode.title)
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .topBarTrailing) {
                    Button {
                        dismiss()
                    } label: {
                        Image(systemName: BonfireIcon.close.systemName)
                            .font(.dsSmMedium)
                            .foregroundStyle(Color.textSecondary)
                    }
                    .disabled(busy)
                    .accessibilityLabel("关闭\(mode.title)")
                }
            }
            .photosPicker(isPresented: $pickPhotos, selection: $photos, maxSelectionCount: 10, matching: .any(of: [.images, .videos]))
            .onChange(of: photos) { _, picked in
                guard !picked.isEmpty else { return }
                photos = []
                outgoing.take(picked)
            }
            .sheet(isPresented: $targetPickerOpen) {
                NewTaskTargetPickerSheet(
                    groups: machineGroups,
                    selectedTargetId: selectedTarget?.id,
                    canAddProject: hubs.canAddProject(in: activeHub?.id),
                    onSelect: { target in
                        selectedTargetId = target.id
                        targetPickerOpen = false
                    },
                    onAddProject: {
                        targetPickerOpen = false
                        let hubId = activeHub?.id
                        dismiss()
                        Task { @MainActor in
                            try? await Task.sleep(for: .milliseconds(250))
                            onAddProject?(hubId)
                        }
                    }
                )
            }
            .sheet(isPresented: $optionsSheetOpen) {
                NewTaskOptionsSheet(
                    agentName: selectedAgent?.label ?? "Agent",
                    models: models,
                    efforts: availableEfforts,
                    permissionModes: availablePermissionModes,
                    agentKind: selectedAgentKind,
                    modelLabel: $modelLabel,
                    effort: $effort,
                    permissionMode: $permissionMode
                )
            }
            .onAppear {
                outgoing.fail = { error = $0 }
                seedInitialState()
            }
            .task(id: launcherLoadKey) { await loadLaunchers() }
            .task(id: modelLoadKey) { await loadModels() }
        }
        .presentationDetents([.fraction(0.75), .large])
        .presentationDragIndicator(.visible)
        .interactiveDismissDisabled(busy)
    }

    // MARK: - Target Row & Cross-Computer Recent Strip

    @ViewBuilder
    private var targetHeaderRow: some View {
        let machineLabel = activeMachineName.isEmpty ? "选择电脑" : activeMachineName
        let projectLabel = activeProjectName.isEmpty ? "选择项目" : activeProjectName
        if mode.isNewTask {
            Button {
                promptFocused = false
                targetPickerOpen = true
            } label: {
                HStack(spacing: Space.sm) {
                    Image(systemName: BonfireIcon.computer.systemName)
                        .font(.dsSm)
                        .foregroundStyle(Color.textSecondary)
                        .accessibilityHidden(true)
                    Text(machineLabel)
                        .font(.dsBaseMedium)
                        .foregroundStyle(Color.textPrimary)
                        .lineLimit(1)
                    Text("·")
                        .font(.dsBase)
                        .foregroundStyle(Color.textTertiary)
                        .accessibilityHidden(true)
                    if !activeProjectName.isEmpty {
                        ProjectAvatar(name: activeProjectName, size: 18)
                            .accessibilityHidden(true)
                    }
                    Text(projectLabel)
                        .font(.dsBaseMedium)
                        .foregroundStyle(activeProjectName.isEmpty ? Color.textTertiary : Color.textPrimary)
                        .lineLimit(1)
                    Spacer(minLength: Space.sm)
                    Image(systemName: BonfireIcon.expand.systemName)
                        .font(.dsXsMedium)
                        .foregroundStyle(Color.textTertiary)
                        .accessibilityHidden(true)
                }
                .padding(.horizontal, Space.lg)
                .frame(minHeight: 44)
                .bonfireCard(cornerRadius: Radius.card)
                .contentShape(.rect)
            }
            .buttonStyle(.plain)
            .accessibilityElement(children: .ignore)
            .accessibilityLabel("目标电脑和项目：\(machineLabel)，\(projectLabel)")
            .accessibilityIdentifier("newTask.target")
        } else {
            HStack(spacing: Space.sm) {
                Image(systemName: BonfireIcon.computer.systemName)
                    .font(.dsXs)
                    .foregroundStyle(Color.textTertiary)
                    .accessibilityHidden(true)
                Text(machineLabel)
                    .font(.dsSmMedium)
                    .foregroundStyle(Color.textSecondary)
                    .lineLimit(1)
                Text("·")
                    .font(.dsSm)
                    .foregroundStyle(Color.textTertiary)
                    .accessibilityHidden(true)
                if !activeProjectName.isEmpty {
                    ProjectAvatar(name: activeProjectName, size: 15)
                        .accessibilityHidden(true)
                }
                Text(projectLabel)
                    .font(.dsSmMedium)
                    .foregroundStyle(Color.textSecondary)
                    .lineLimit(1)
                Spacer(minLength: 0)
            }
            .padding(.horizontal, Space.xs)
        }
    }

    private var recentTargetsStrip: some View {
        let hairline = 1 / max(displayScale, 1)
        return ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: Space.sm) {
                ForEach(recentTargets) { item in
                    let isSelected = item.id == selectedTarget?.id
                    Button {
                        Motion.animate(Motion.snappy) { selectedTargetId = item.id }
                    } label: {
                        HStack(spacing: Space.xs + 2) {
                            ProjectAvatar(name: item.projectName, size: 14)
                                .accessibilityHidden(true)
                            Text("\(item.machineName) · \(item.projectName)")
                                .font(.dsXs)
                                .foregroundStyle(isSelected ? Color.textPrimary : Color.textSecondary)
                                .lineLimit(1)
                        }
                        .padding(.horizontal, Space.md)
                        .frame(minHeight: 30)
                        .background(isSelected ? Color.sunken : Color.clear, in: RoundedRectangle(cornerRadius: 8, style: .continuous))
                        .overlay {
                            RoundedRectangle(cornerRadius: 8, style: .continuous)
                                .strokeBorder(isSelected ? Color.lineInput : Color.lineStrong, lineWidth: hairline)
                        }
                        .contentShape(.rect)
                    }
                    .buttonStyle(.plain)
                    .accessibilityAddTraits(isSelected ? .isSelected : [])
                }
            }
            .padding(.vertical, 1)
        }
    }

    // MARK: - Prompt Box & Inline Capsules

    private func promptCard(hairline: CGFloat) -> some View {
        VStack(alignment: .leading, spacing: Space.md) {
            TextField(mode.promptPlaceholder, text: $prompt, axis: .vertical)
                .font(.dsMd)
                .foregroundStyle(Color.textPrimary)
                .lineLimit(4...10)
                .focused($promptFocused)
                .frame(minHeight: 96, alignment: .topLeading)
                .accessibilityIdentifier("newTask.prompt")

            if !outgoing.isEmpty && !isKeeperSelected {
                OutgoingFiles(outgoing: outgoing)
            }

            ScrollView(.horizontal, showsIndicators: false) {
                HStack(spacing: Space.sm) {
                    if !isKeeperSelected && (takesFiles || activeHub?.demo == true) {
                        Button {
                            promptFocused = false
                            pickPhotos = true
                        } label: {
                            Image(systemName: BonfireIcon.attach.systemName)
                                .font(.dsSmMedium)
                                .foregroundStyle(Color.textSecondary)
                                .frame(width: 30, height: 30)
                                .background(Color.sunken, in: Circle())
                        }
                        .buttonStyle(.plain)
                        .accessibilityLabel("添加附件")
                    }

                    if case let .newWorker(_, _, leaders, _, _, _, _, _) = mode, leaders.count > 1 {
                        parentLeaderCapsule(leaders: leaders, hairline: hairline)
                    }

                    agentCapsule(hairline: hairline)

                    if !isKeeperSelected {
                        modelCapsule(hairline: hairline)

                        if !NewTaskSheetRules.isDefaultPermission(permissionMode),
                           let perm = permission(selectedAgentKind, permissionMode) {
                            permissionBadgeCapsule(perm: perm, hairline: hairline)
                        }

                        if supportsWorktrees {
                            worktreeCapsule(hairline: hairline)
                        }
                    }
                }
                .padding(.vertical, 1)
            }
        }
        .padding(.horizontal, Space.lg)
        .padding(.vertical, Space.md + 2)
        .background(Color.surface, in: RoundedRectangle(cornerRadius: 18, style: .continuous))
        .overlay {
            RoundedRectangle(cornerRadius: 18, style: .continuous)
                .strokeBorder(Color.lineInput, lineWidth: hairline)
        }
    }

    private func parentLeaderCapsule(leaders: [TaskLeaderTab], hairline: CGFloat) -> some View {
        let current = leaders.first(where: { $0.id == parentLeaderKey }) ?? leaders.first
        return Menu {
            ForEach(leaders) { leader in
                Button {
                    parentLeaderKey = leader.id
                } label: {
                    if leader.id == current?.id {
                        Label(leader.title, systemImage: BonfireIcon.done.systemName)
                    } else {
                        Text(leader.title)
                    }
                }
            }
        } label: {
            HStack(spacing: Space.xs) {
                if let current {
                    AgentGlyph(agent: current.agent)
                        .frame(width: 14, height: 14)
                }
                Text(current?.title ?? "选择 Leader")
                    .font(.dsXsMedium)
                    .foregroundStyle(Color.textPrimary)
                    .lineLimit(1)
                Image(systemName: BonfireIcon.expand.systemName)
                    .font(.dsXs)
                    .foregroundStyle(Color.textTertiary)
            }
            .padding(.horizontal, Space.md)
            .frame(minHeight: 30)
            .overlay {
                Capsule().strokeBorder(Color.lineStrong, lineWidth: hairline)
            }
        }
        .accessibilityLabel("归属 Leader")
    }

    private func agentCapsule(hairline: CGFloat) -> some View {
        let installedOptions = agentOptions.filter { !$0.isKeeper }
        let keeperOption = agentOptions.first(where: \.isKeeper)
        let current = selectedAgent

        return Menu {
            ForEach(installedOptions) { opt in
                if opt.isInstalled {
                    Button {
                        selectedAgentId = opt.id
                    } label: {
                        if opt.id == current?.id {
                            Label(opt.label, systemImage: BonfireIcon.done.systemName)
                        } else {
                            Text(opt.label)
                        }
                    }
                } else {
                    Button {} label: {
                        Text("\(opt.label) · 未安装")
                    }
                    .disabled(true)
                }
            }
            if let keeper = keeperOption {
                Divider()
                Button {
                    selectedAgentId = keeper.id
                } label: {
                    if keeper.id == current?.id {
                        Label(keeper.label, systemImage: BonfireIcon.done.systemName)
                    } else {
                        Label(keeper.label, systemImage: BonfireIcon.projectKeeper.systemName)
                    }
                }
            }
        } label: {
            HStack(spacing: Space.xs) {
                if isKeeperSelected {
                    Image(systemName: BonfireIcon.projectKeeper.systemName)
                        .resizable()
                        .scaledToFit()
                        .frame(width: 13, height: 13)
                        .foregroundStyle(Color.textSecondary)
                } else if let kind = current?.agentKind {
                    AgentGlyph(agent: kind)
                        .frame(width: 14, height: 14)
                        .foregroundStyle(Color.textPrimary)
                }
                Text(current?.label ?? (launchersLoaded ? "Agent" : "读取中…"))
                    .font(.dsXsMedium)
                    .foregroundStyle(Color.textPrimary)
                    .lineLimit(1)
                Image(systemName: BonfireIcon.expand.systemName)
                    .font(.dsXs)
                    .foregroundStyle(Color.textTertiary)
            }
            .padding(.horizontal, Space.md)
            .frame(minHeight: 30)
            .background(Color.sunken.opacity(0.6), in: Capsule())
            .overlay {
                Capsule().strokeBorder(Color.lineStrong, lineWidth: hairline)
            }
        }
        .accessibilityLabel("选择 Agent")
        .accessibilityIdentifier("newTask.agent")
    }

    private func modelCapsule(hairline: CGFloat) -> some View {
        Button {
            promptFocused = false
            optionsSheetOpen = true
        } label: {
            HStack(spacing: Space.xs) {
                Text(NewTaskSheetRules.modelPillLabel(model: modelLabel, effort: effort))
                    .font(.dsXs)
                    .foregroundStyle(Color.textSecondary)
                    .lineLimit(1)
                Image(systemName: BonfireIcon.expand.systemName)
                    .font(.dsXs)
                    .foregroundStyle(Color.textTertiary)
            }
            .padding(.horizontal, Space.md)
            .frame(minHeight: 30)
            .overlay {
                Capsule().strokeBorder(Color.lineStrong, lineWidth: hairline)
            }
        }
        .buttonStyle(.plain)
        .accessibilityLabel("模型、强度与权限")
    }

    private func permissionBadgeCapsule(perm: Permission, hairline: CGFloat) -> some View {
        Button {
            promptFocused = false
            optionsSheetOpen = true
        } label: {
            HStack(spacing: Space.xs) {
                Image(systemName: BonfireIcon.permission.systemName)
                    .font(.dsXs)
                Text(perm.name)
                    .font(.dsXsMedium)
                    .lineLimit(1)
            }
            .foregroundStyle(perm.loud ? Color.warning : Color.textSecondary)
            .padding(.horizontal, Space.md)
            .frame(minHeight: 30)
            .overlay {
                Capsule().strokeBorder(perm.loud ? Color.warning.opacity(0.6) : Color.lineStrong, lineWidth: hairline)
            }
        }
        .buttonStyle(.plain)
        .accessibilityLabel("权限模式：\(perm.name)")
    }

    private func worktreeCapsule(hairline: CGFloat) -> some View {
        let choices = NewTaskSheetRules.worktreeChoices(for: mode)
        return Menu {
            ForEach(choices) { choice in
                Button {
                    worktreeChoice = choice
                } label: {
                    if choice == worktreeChoice {
                        Label(choice.label, systemImage: BonfireIcon.done.systemName)
                    } else {
                        Text(choice.label)
                    }
                }
            }
        } label: {
            HStack(spacing: Space.xs) {
                Image(systemName: BonfireIcon.branch.systemName)
                    .font(.dsXs)
                    .foregroundStyle(Color.textSecondary)
                Text(worktreeChoice.label)
                    .font(.dsXs)
                    .foregroundStyle(Color.textSecondary)
                    .lineLimit(1)
                Image(systemName: BonfireIcon.expand.systemName)
                    .font(.dsXs)
                    .foregroundStyle(Color.textTertiary)
            }
            .padding(.horizontal, Space.md)
            .frame(minHeight: 30)
            .overlay {
                Capsule().strokeBorder(Color.lineStrong, lineWidth: hairline)
            }
        }
        .accessibilityLabel("Worktree 设置")
    }

    private var sendButton: some View {
        Button {
            submit()
        } label: {
            HStack(spacing: Space.xs + 2) {
                if busy {
                    ProgressView().controlSize(.small).tint(Color.onInk)
                } else {
                    Image(systemName: BonfireIcon.send.systemName)
                        .font(.dsSmMedium)
                }
                Text("发送")
                    .font(.dsBaseMedium)
            }
            .foregroundStyle(canSubmit ? Color.onInk : Color.textDisabled)
            .padding(.horizontal, Space.xl)
            .frame(height: 40)
            .background(canSubmit ? Color.ink : Color.sunken, in: Capsule())
        }
        .buttonStyle(.plain)
        .disabled(!canSubmit)
        .accessibilityLabel("发送")
        .accessibilityIdentifier("newTask.send")
    }

    // MARK: - Seeding & Loading

    private func seedInitialState() {
        guard !seeded else { return }
        seeded = true
        if case let .newTask(hubId, machineId, projectId, cwd, preferKeeper) = mode {
            let targets = allTargets
            let matched = targets.first(where: { t in
                (hubId == nil || t.hubId == hubId)
                    && (machineId == nil || t.machineId == machineId)
                    && (projectId == nil || projectId!.isEmpty || t.projectId == projectId)
                    && (cwd == nil || cwd!.isEmpty || ProjectRemoval.stripTrailingSeparator(t.cwd) == ProjectRemoval.stripTrailingSeparator(cwd!))
                    && t.online
            })
            ?? targets.first(where: { t in
                (machineId != nil && t.machineId == machineId && t.online)
            })
            ?? recentTargets.first
            ?? targets.first(where: \.available)
            ?? targets.first
            selectedTargetId = matched?.id ?? ""
            if preferKeeper {
                selectedAgentId = "projectKeeper"
            }
        }
    }

    private func loadLaunchers() async {
        guard let hub = activeHub, !activeMachineId.isEmpty, !activeEnvId.isEmpty else {
            launchers = []
            launchersLoaded = true
            return
        }
        launchersLoaded = false
        launchersFailed = false
        #if DEBUG
        if hub.demo {
            let demoList: [Bonfire_V1_Launcher] = [
                .with { $0.name = "claude"; $0.agent = "claude"; $0.description_p = "Claude Code" },
                .with { $0.name = "codex"; $0.agent = "codex"; $0.description_p = "Codex" },
                .with { $0.name = "pi"; $0.agent = "pi"; $0.description_p = "Pi" },
            ]
            launchers = demoList
            launchersLoaded = true
            takesFiles = true
            if selectedAgentId.isEmpty {
                selectedAgentId = "launcher|claude"
            }
            return
        }
        #endif
        do {
            let r = try await hub.link.call(.with {
                $0.listLaunchers = .with { $0.machineID = activeMachineId; $0.envID = activeEnvId }
            })
            guard case .launcherList(let list) = r.body else { return }
            launchers = list.launchers
            takesFiles = list.takesFiles
            launchersLoaded = true
            let envKey = "\(activeMachineId)/\(activeEnvId)"
            outgoing.upload = { f in
                if f.size > Files.limit(for: f.mime) { throw HubError(code: "too_large", message: "文件太大了") }
                return try await Files.shared.upload(hub.link, env: envKey, file: f.url, name: f.name, mime: f.mime) { f.progress = $0 }
            }
            if selectedAgentId.isEmpty || (!isKeeperSelected && !agentOptions.contains(where: { $0.id == selectedAgentId && $0.isInstalled })) {
                selectedAgentId = agentOptions.first(where: { $0.isInstalled && !$0.isKeeper })?.id
                    ?? agentOptions.first(where: \.isInstalled)?.id
                    ?? ""
            }
        } catch {
            launchers = []
            launchersLoaded = true
            launchersFailed = true
            takesFiles = false
        }
    }

    private func loadModels() async {
        models = []
        permissionMode = ""
        guard !isKeeperSelected, let hub = activeHub,
              let launcherName = selectedAgent?.launcherName,
              !activeMachineId.isEmpty, !activeEnvId.isEmpty else {
            modelLabel = ""
            effort = ""
            return
        }
        let prefKey = WelcomeStartRules.agentComputerKey(
            hubId: hub.id,
            machineId: activeMachineId,
            agent: selectedAgentKind,
            launcher: launcherName
        )
        let saved = WelcomePrefs.shared.agentChoice(for: prefKey)
        modelLabel = saved.model
        effort = saved.effort

        #if DEBUG
        if hub.demo {
            if selectedAgentKind == "codex" {
                models = [
                    .with { $0.label = "gpt-5.4"; $0.description_p = "默认模型"; $0.efforts = ["low", "medium", "high"] },
                    .with { $0.label = "gpt-5.4-mini"; $0.description_p = "轻量快速"; $0.efforts = ["low", "medium"] },
                ]
                if modelLabel.isEmpty { modelLabel = "gpt-5.4" }
                if effort.isEmpty { effort = "medium" }
            } else {
                models = [
                    .with { $0.label = "claude-opus-5-5"; $0.description_p = "复杂任务"; $0.efforts = ["low", "medium", "high"] },
                    .with { $0.label = "claude-sonnet-5-5"; $0.description_p = "日常开发"; $0.efforts = ["low", "medium", "high"] },
                ]
                if modelLabel.isEmpty { modelLabel = "claude-opus-5-5" }
                if effort.isEmpty { effort = "high" }
            }
            return
        }
        #endif

        let r = try? await hub.link.call(.with {
            $0.listModels = .with { $0.machineID = activeMachineId; $0.envID = activeEnvId; $0.launcher = launcherName }
        })
        if case .modelList(let l)? = r?.body {
            models = l.models
            if !effort.isEmpty && !availableEfforts.contains(effort) { effort = "" }
        }
    }

    // MARK: - Submission

    private func submit() {
        guard canSubmit, let hub = activeHub else { return }
        let words = prompt.trimmed
        error = nil

        if mode.isNewTask, let target = selectedTarget {
            NewTaskSheetRules.recordRecentKey(target.recentKey)
        }

        if isKeeperSelected, let target = selectedTarget {
            busy = true
            Task {
                let result = await hubs.askKeeper(
                    target.hubId,
                    project: target.projectName,
                    projectId: target.projectId,
                    machineId: target.machineId,
                    envId: target.envId,
                    cwd: target.cwd,
                    text: words
                )
                busy = false
                switch result {
                case .success(let key):
                    dismiss()
                    onOpenSession(target.hubId, key)
                case .failure(let f):
                    error = "没发出去：\(f.text)"
                }
            }
            return
        }

        guard let launcherName = selectedAgent?.launcherName else { return }
        let prefKey = WelcomeStartRules.agentComputerKey(
            hubId: hub.id,
            machineId: activeMachineId,
            agent: selectedAgentKind,
            launcher: launcherName
        )
        WelcomePrefs.shared.setAgentChoice(model: modelLabel, effort: effort, for: prefKey)

        let autoBranch = WelcomeStartRules.branchName(
            prompt: words,
            role: .leader,
            fallbackHex: WelcomeStartRules.randomHex4()
        )

        switch mode {
        case .newTask:
            guard let target = selectedTarget else { return }
            let role: StartRole = hub.hasUserLeaders ? .leader : .session
            let req = WelcomeStartRules.buildStartRequest(
                machineId: target.machineId,
                envId: target.envId,
                cwd: target.cwd,
                launcher: launcherName,
                prompt: words,
                model: modelLabel,
                effort: effort,
                permissionMode: permissionMode,
                workspace: target.workspace,
                attachments: outgoing.sent,
                role: role,
                hubHasUserLeaders: hub.hasUserLeaders,
                envSupportsWorktrees: supportsWorktrees,
                worktreeEnabled: supportsWorktrees && worktreeChoice.createsNewWorktree,
                worktreeBranch: autoBranch
            )
            let title = role == .leader && !req.taskTitle.isEmpty ? req.taskTitle : target.projectName
            let st = Starting(hubId: target.hubId, request: req, agent: selectedAgent?.label ?? launcherName, title: title)
            dismiss()
            onStartSession(st)

        case let .newLeader(hubId, taskId, _, _, _, _):
            let req = WelcomeStartRules.buildStartRequest(
                machineId: activeMachineId,
                envId: activeEnvId,
                cwd: activeCwd,
                launcher: launcherName,
                prompt: words,
                model: modelLabel,
                effort: effort,
                permissionMode: permissionMode,
                attachments: outgoing.sent,
                role: .leader,
                hubHasUserLeaders: hub.hasUserLeaders,
                envSupportsWorktrees: supportsWorktrees,
                worktreeEnabled: supportsWorktrees && worktreeChoice.createsNewWorktree,
                worktreeBranch: autoBranch
            )
            busy = true
            Task {
                do {
                    let summary = try await hub.startLeader(in: taskId, request: req)
                    busy = false
                    dismiss()
                    onCreatedLeader?(hubId, taskId, summary.ref.key)
                } catch let e as HubError {
                    busy = false
                    error = "没开成 Leader：\(e.message)"
                } catch {
                    busy = false
                    self.error = "没开成 Leader：\(error.localizedDescription)"
                }
            }

        case let .newWorker(hubId, taskId, leaders, _, _, _, _, _):
            let chosenKey = parentLeaderKey.isEmpty ? (leaders.first?.id ?? "") : parentLeaderKey
            let parentRef = hub.fleet.sessions[chosenKey]?.ref ?? SessionRef(key: chosenKey)
            let req = WelcomeStartRules.buildStartRequest(
                machineId: parentRef.machineID.isEmpty ? activeMachineId : parentRef.machineID,
                envId: parentRef.envID.isEmpty ? activeEnvId : parentRef.envID,
                cwd: activeCwd,
                launcher: launcherName,
                prompt: words,
                model: modelLabel,
                effort: effort,
                permissionMode: permissionMode,
                attachments: outgoing.sent,
                role: .session,
                hubHasUserLeaders: hub.hasUserLeaders,
                envSupportsWorktrees: supportsWorktrees,
                worktreeEnabled: supportsWorktrees && worktreeChoice.createsNewWorktree,
                worktreeBranch: autoBranch
            )
            busy = true
            Task {
                do {
                    let summary = try await hub.startWorker(under: parentRef, request: req)
                    busy = false
                    dismiss()
                    onCreatedWorker?(hubId, taskId, summary.ref.key)
                } catch let e as HubError {
                    busy = false
                    error = "没开成 Worker：\(e.message)"
                } catch {
                    busy = false
                    self.error = "没开成 Worker：\(error.localizedDescription)"
                }
            }
        }
    }
}

// MARK: - Computer-Grouped Target Picker Sheet (layout.md 14.3)

private struct NewTaskTargetPickerSheet: View {
    let groups: [NewTaskSheetRules.MachineGroup]
    let selectedTargetId: String?
    let canAddProject: Bool
    let onSelect: (NewTaskSheetRules.TargetOption) -> Void
    let onAddProject: () -> Void

    @Environment(\.dismiss) private var dismiss

    var body: some View {
        NavigationStack {
            List {
                ForEach(groups) { group in
                    Section {
                        if !group.online {
                            HStack(spacing: Space.md) {
                                HStateMark(kind: .offline, size: 8, slot: true)
                                Text("离线")
                                    .font(.dsSm)
                                    .foregroundStyle(Color.textTertiary)
                                Spacer(minLength: 0)
                            }
                            .listRowBackground(Color.surface)
                        } else if group.targets.isEmpty {
                            Text("无项目")
                                .font(.dsSm)
                                .foregroundStyle(Color.textTertiary)
                                .listRowBackground(Color.surface)
                        } else {
                            ForEach(group.targets) { item in
                                Button {
                                    onSelect(item)
                                } label: {
                                    HStack(spacing: Space.md) {
                                        ProjectAvatar(name: item.projectName, size: 24)
                                            .accessibilityHidden(true)
                                        VStack(alignment: .leading, spacing: Space.xxs) {
                                            Text(item.projectName)
                                                .font(.dsBaseMedium)
                                                .foregroundStyle(item.missingRuntime ? Color.textTertiary : Color.textPrimary)
                                                .lineLimit(1)
                                            Text(item.missingRuntime ? "未启用 runtime" : item.cwd)
                                                .font(.dsXs)
                                                .foregroundStyle(Color.textTertiary)
                                                .lineLimit(1)
                                                .truncationMode(.middle)
                                        }
                                        Spacer(minLength: Space.sm)
                                        if item.id == selectedTargetId {
                                            Image(systemName: BonfireIcon.done.systemName)
                                                .font(.dsSmMedium)
                                                .foregroundStyle(Color.ink)
                                        }
                                    }
                                    .frame(minHeight: 40)
                                    .contentShape(.rect)
                                }
                                .buttonStyle(.plain)
                                .listRowBackground(Color.surface)
                            }
                        }
                    } header: {
                        HStack(spacing: Space.sm) {
                            Image(systemName: BonfireIcon.computer.systemName)
                                .font(.dsXs)
                                .foregroundStyle(group.online ? Color.textSecondary : Color.textTertiary)
                            Text(group.machineName)
                                .font(.sectionLabel)
                                .foregroundStyle(group.online ? Color.textSecondary : Color.textTertiary)
                            if !group.online {
                                Text("离线")
                                    .font(.dsXs)
                                    .foregroundStyle(Color.textTertiary)
                            }
                        }
                        .textCase(nil)
                    }
                }

                if canAddProject {
                    Section {
                        Button {
                            onAddProject()
                        } label: {
                            HStack(spacing: Space.md) {
                                Image(systemName: BonfireIcon.add.systemName)
                                    .font(.dsSmMedium)
                                    .foregroundStyle(Color.textPrimary)
                                Text("添加项目")
                                    .font(.dsBaseMedium)
                                    .foregroundStyle(Color.textPrimary)
                                Spacer(minLength: 0)
                            }
                            .frame(minHeight: 40)
                            .contentShape(.rect)
                        }
                        .buttonStyle(.plain)
                        .listRowBackground(Color.surface)
                    }
                }
            }
            .listStyle(.insetGrouped)
            .bonfireTrayBackground()
            .navigationTitle("电脑与项目")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button {
                        dismiss()
                    } label: {
                        Image(systemName: BonfireIcon.close.systemName)
                            .font(.dsSmMedium)
                            .foregroundStyle(Color.textSecondary)
                    }
                    .accessibilityLabel("关闭")
                }
            }
        }
        .presentationDetents([.medium, .large])
        .presentationDragIndicator(.visible)
    }
}

// MARK: - Model / Effort / Permission Options Sheet

private struct NewTaskOptionsSheet: View {
    let agentName: String
    let models: [Bonfire_V1_ModelOption]
    let efforts: [String]
    let permissionModes: [String]
    let agentKind: String
    @Binding var modelLabel: String
    @Binding var effort: String
    @Binding var permissionMode: String

    @Environment(\.dismiss) private var dismiss

    var body: some View {
        NavigationStack {
            List {
                Section("模型") {
                    optionRow(title: "默认", subtitle: "电脑上的设置", selected: modelLabel.isEmpty) {
                        modelLabel = ""
                    }
                    ForEach(models, id: \.label) { m in
                        optionRow(title: modelName(m.label), subtitle: m.description_p, selected: modelLabel == m.label) {
                            modelLabel = m.label
                            if !m.efforts.isEmpty && !effort.isEmpty && !m.efforts.contains(effort) {
                                effort = ""
                            }
                        }
                    }
                }

                if !efforts.isEmpty {
                    Section("思考强度") {
                        optionRow(title: "默认", subtitle: "电脑上的设置", selected: effort.isEmpty) {
                            effort = ""
                        }
                        ForEach(efforts, id: \.self) { level in
                            optionRow(title: level, subtitle: effortHint(level) ?? "", selected: effort == level) {
                                effort = level
                            }
                        }
                    }
                }

                if !permissionModes.isEmpty {
                    Section("权限模式") {
                        optionRow(title: "默认", subtitle: "电脑上的设置", selected: permissionMode.isEmpty) {
                            permissionMode = ""
                        }
                        ForEach(permissionModes, id: \.self) { mode in
                            if let info = permission(agentKind, mode) {
                                optionRow(title: info.name, subtitle: info.loud ? "什么都不问" : "", selected: permissionMode == mode) {
                                    permissionMode = mode
                                }
                            }
                        }
                    }
                }
            }
            .listStyle(.insetGrouped)
            .bonfireTrayBackground()
            .navigationTitle("\(agentName) 选项")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .confirmationAction) {
                    Button("完成") { dismiss() }
                }
            }
        }
        .presentationDetents([.medium, .large])
        .presentationDragIndicator(.visible)
    }

    private func optionRow(title: String, subtitle: String, selected: Bool, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            HStack(spacing: Space.md) {
                VStack(alignment: .leading, spacing: Space.xxs) {
                    Text(title)
                        .font(.dsBaseMedium)
                        .foregroundStyle(Color.textPrimary)
                    if !subtitle.isEmpty {
                        Text(subtitle)
                            .font(.dsXs)
                            .foregroundStyle(Color.textSecondary)
                    }
                }
                Spacer(minLength: Space.sm)
                if selected {
                    Image(systemName: BonfireIcon.done.systemName)
                        .font(.dsSmMedium)
                        .foregroundStyle(Color.ink)
                }
            }
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .listRowBackground(Color.surface)
    }
}
