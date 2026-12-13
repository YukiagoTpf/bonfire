import PhotosUI
import SwiftUI

/// What the welcome page starts with picked: from a session's menu, the
/// same machine, project and agent; from a project page's 「开 Leader」,
/// that project with role `.leader`.
struct NewSessionSeed: Identifiable, Hashable {
    var id: String {
        [hubId, machineId, envId, cwd, launcher, agent, workspace, projectId, projectName, role?.rawValue ?? ""]
            .joined(separator: "|")
    }
    var hubId = ""
    var machineId = ""
    var envId = ""
    var cwd = ""
    var launcher = ""
    /// For sessions not started from a launcher: the first launcher of it.
    var agent = ""
    /// The herdr workspace, from a project's page (docs/layout.md §3.3);
    /// "": the one named like the directory.
    var workspace = ""
    /// Project directories keyed by `"hubId|machineId/envId"` so switching
    /// computers on a multi-location project with no sessions prefills cwd.
    var locationCwds: [String: String] = [:]
    /// Canonical project ID when launched from a known project.
    var projectId = ""
    /// Display name of the seeded project, when known.
    var projectName = ""
    /// Explicit initial role override (e.g. 「开 Leader」).
    var role: StartRole? = nil
}

/// Git inspection result for the currently selected folder on the welcome sheet.
private enum FolderGitState: Equatable {
    case unknown
    case checking
    case notGit
    case git(branch: String, repoRoot: String, home: String)

    var isNotGit: Bool {
        if case .notGit = self { return true }
        return false
    }

    var isGitAllowed: Bool { !isNotGit }

    var branch: String {
        if case .git(let branch, _, _) = self { return branch }
        return ""
    }

    var repoRoot: String {
        if case .git(_, let root, _) = self { return root }
        return ""
    }

    var home: String {
        if case .git(_, _, let home) = self { return home }
        return ""
    }
}

/// One selectable project + computer entry inside the 「电脑与项目」 sheet.
private struct StartProjectChoice: Identifiable, Hashable {
    let pick: MachinePick
    let projectId: String
    let projectName: String
    let cwd: String
    let workspace: String
    let git: Bool?
    let branch: String
    let latestAtMs: Int64

    var id: String { "\(pick.id)|\(projectId.isEmpty ? cwd : projectId)" }
    var prefsKey: String {
        WelcomeStartRules.projectKey(
            hubId: pick.hubId,
            machineId: pick.machineId,
            envId: pick.envId,
            cwd: cwd,
            projectId: projectId
        )
    }
}

/// The welcome page (docs/features.md §3.11, docs/protocol.md §5.12):
/// heading + role explanation above, then stacked picker rows (computer·project,
/// role, agent), then Model / Effort / Permissions / worktree pills, optional
/// main-checkout warning, and the composer. Nothing starts until send.
struct NewSessionSheet: View {
    let hubs: Hubs
    var seed = NewSessionSeed()
    var prefs: WelcomePrefs = .shared
    /// When true, omits the outer NavigationStack so DispatchSheet can host it inline (design-system 7.3).
    var embedded = false
    /// Optional shared prompt binding so switching DispatchSheet modes keeps typed text intact.
    var sharedPrompt: Binding<String>? = nil
    /// Starts it: the session's page shows at once (Starting).
    let onStart: (Starting) -> Void

    @Environment(\.dynamicTypeSize) private var typeSize

    /// The picked machine-first target (a machine's runtime env or a plugin env).
    @State private var place: MachinePick?
    @State private var launchers: [Bonfire_V1_Launcher] = []
    @State private var launcher: String?
    @State private var cwd = ""
    @State private var selectedProjectId = ""
    @State private var selectedProjectName = ""
    @State private var prompt = ""
    @State private var role: StartRole = .leader
    @State private var worktreeOn = true
    @State private var customBranch = ""
    @State private var baseBranch = ""
    @State private var baseBranchEdited = false
    @State private var draftHex = WelcomeStartRules.randomHex4()
    @State private var folderGitState: FolderGitState = .unknown
    @State private var folderCache: [String: Bonfire_V1_FolderList] = [:]

    @State private var models: [Bonfire_V1_ModelOption] = []
    @State private var modelLabel = ""
    @State private var effort = ""
    @State private var permissionMode = ""
    @State private var activeProjectKey = ""

    @State private var projectPickerOpen = false
    @State private var worktreeSheetOpen = false
    @State private var typingDir = false
    @State private var dirDraft = ""
    /// The herdr workspace to open the tab in; "": the one named like the project.
    @State private var workspace = ""
    @State private var typingWorkspace = false
    @State private var workspaceDraft = ""
    @State private var typingModel = false
    @State private var modelDraft = ""
    @State private var error: String?
    /// The agents of the picked computer could not be read.
    @State private var launchersFailed = false
    /// The picked computer has no agents to start.
    @State private var noLaunchers = false
    /// The first message's files, sent to the picked computer as soon as picked.
    @State private var outgoing = Outgoing()
    /// The picked computer takes files with the first message (LauncherList.takes_files).
    @State private var takesFiles = false
    /// The computer the files went to: "hub|machine/env".
    @State private var filesPlace = ""
    @State private var pickPhotos = false
    @State private var photos: [PhotosPickerItem] = []
    @State private var seeded = false
    @FocusState private var focused: Bool

    /// Machine-first start targets: online owner hubs, one row per visible machine
    /// targeting its same-machine runtime env, plus start-capable plugin envs.
    private var places: [MachinePick] {
        hubs.scopedHubs
            .filter { ($0.demo ? !$0.debugOffline : $0.status.isOnline) && $0.account.role == "owner" }
            .flatMap { h in
                MachinePicks.startPicks(
                    hubId: h.id,
                    isHubOnline: true,
                    role: h.account.role,
                    fleet: h.fleet
                ) { hubs.shows(h, machineID: $0) }
            }
    }

    private var selectedHub: Hub? {
        guard let p = place else { return hubs.scopedHubs.first }
        return hubs.hub(p.hubId)
    }

    private var hubHasUserLeaders: Bool {
        selectedHub?.hasUserLeaders == true
    }

    private var envSupportsWorktrees: Bool {
        guard let p = place, p.available, let hub = selectedHub else { return false }
        return hub.envSupportsWorktrees(machineId: p.machineId, envId: p.envId)
    }

    private var effectiveRole: StartRole {
        hubHasUserLeaders ? role : .session
    }

    private var showsWorktreePill: Bool {
        hubHasUserLeaders && envSupportsWorktrees
    }

    private var effectiveWorktreeOn: Bool {
        showsWorktreePill && worktreeOn && folderGitState.isGitAllowed
    }

    /// Directories sessions there used, latest first (plus any seeded location for this place).
    private var recent: [String] {
        guard let p = place, let h = hubs.hub(p.hubId) else { return [] }
        var seen = Set<String>()
        var list: [String] = []
        let exactKey = "\(p.hubId)|\(p.machineId)/\(p.envId)"
        if let locCwd = seed.locationCwds[exactKey], !locCwd.isEmpty, seen.insert(locCwd).inserted {
            list.append(locCwd)
        }
        if !p.isPlugin {
            let prefix = "\(p.hubId)|\(p.machineId)/"
            for (key, dir) in seed.locationCwds where key.hasPrefix(prefix) && !dir.isEmpty {
                let envPart = String(key.dropFirst(prefix.count))
                guard MachineFilesystem.key(forEnvID: envPart) == p.fsKey else { continue }
                if seen.insert(dir).inserted { list.append(dir) }
            }
        }
        for proj in h.fleet.projects.values {
            for loc in proj.locations where loc.machineID == p.machineId && !loc.dir.isEmpty {
                if !p.isPlugin && MachineFilesystem.key(forEnvID: loc.envID) != p.fsKey { continue }
                if p.isPlugin && loc.envID != p.envId { continue }
                if seen.insert(loc.dir).inserted { list.append(loc.dir) }
            }
        }
        for d in h.fleet.sessions.values
            .filter({ s in
                guard !s.cwd.isEmpty, s.ref.machineID == p.machineId else { return false }
                if p.isPlugin { return s.ref.envID == p.envId }
                return MachineFilesystem.key(forEnvID: s.ref.envID) == p.fsKey
            })
            .sorted(by: { $0.updatedAtMs > $1.updatedAtMs })
            .map(\.cwd) where seen.insert(d).inserted {
            list.append(d)
        }
        return Array(list.prefix(12))
    }

    /// Workspaces with sessions running there.
    private var workspaces: [String] {
        guard let p = place, let h = hubs.hub(p.hubId) else { return [] }
        return Set(h.fleet.sessions.values
            .filter { $0.ref.machineID == p.machineId && $0.ref.envID == p.envId && $0.hostStatus != .notRunning && !$0.workspaceName.isEmpty }
            .map(\.workspaceName)).sorted()
    }

    private var matchedProject: Project? {
        guard let p = place, let h = hubs.hub(p.hubId) else { return nil }
        let all = hubs.projects(hubId: h.id)
        if !selectedProjectId.isEmpty,
           let byId = all.first(where: { $0.projectId == selectedProjectId }) {
            return byId
        }
        let cleanCwd = ProjectRemoval.stripTrailingSeparator(cwd)
        guard !cleanCwd.isEmpty else { return nil }
        if h.hasLedger {
            let pid = ProjectRemoval.deepestProjectId(
                in: h.fleet.projects,
                machineId: p.machineId,
                envId: "",
                cwd: cleanCwd
            )
            if !pid.isEmpty, let byDir = all.first(where: { $0.projectId == pid }) {
                return byDir
            }
        }
        return all.first { proj in
            proj.directories.contains { ProjectRemoval.stripTrailingSeparator($0) == cleanCwd }
        }
    }

    private var resolvedProjectId: String {
        if !selectedProjectId.isEmpty { return selectedProjectId }
        return matchedProject?.projectId ?? ""
    }

    private var displayProjectName: String {
        if let mp = matchedProject, !mp.name.isEmpty { return mp.name }
        if !selectedProjectName.isEmpty { return selectedProjectName }
        let trimmed = cwd.trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.isEmpty ? "" : lastComponent(trimmed)
    }

    private var currentProjectKey: String {
        guard let p = place else { return "" }
        return WelcomeStartRules.projectKey(
            hubId: p.hubId,
            machineId: p.machineId,
            envId: p.envId,
            cwd: cwd,
            projectId: resolvedProjectId
        )
    }

    private var agent: String { launchers.first { $0.name == launcher }?.agent ?? "" }

    private var currentAgentComputerKey: String {
        guard let p = place, let launcher else { return "" }
        return WelcomeStartRules.agentComputerKey(
            hubId: p.hubId,
            machineId: p.machineId,
            agent: agent,
            launcher: launcher
        )
    }

    private var efforts: [String] {
        let m = models.first { $0.label == modelLabel }
        return m.map(\.efforts).flatMap { $0.isEmpty ? nil : $0 } ?? effortLevels(agent)
    }

    private var autoBranch: String {
        WelcomeStartRules.branchName(
            prompt: prompt,
            role: effectiveRole,
            fallbackHex: draftHex
        )
    }

    private var effectiveBranch: String {
        let edited = WelcomeStartRules.sanitizeBranchName(customBranch)
        return edited.isEmpty ? autoBranch : edited
    }

    private var effectiveBase: String {
        let typed = baseBranch.trimmingCharacters(in: .whitespacesAndNewlines)
        return typed.isEmpty ? folderGitState.branch : typed
    }

    private var pathPreview: String {
        let root = folderGitState.repoRoot.isEmpty ? cwd : folderGitState.repoRoot
        return WelcomeStartRules.worktreePathPreview(
            repoRoot: root,
            branch: effectiveBranch,
            home: folderGitState.home
        )
    }

    /// Running Leader on the same project whose cwd is the main checkout.
    private var mainCheckoutConflict: HubSession? {
        guard hubHasUserLeaders,
              effectiveRole == .leader,
              !effectiveWorktreeOn,
              let p = place,
              p.available
        else { return nil }
        return WelcomeStartRules.mainCheckoutLeaderConflict(
            sessions: hubs.listed(hubId: p.hubId),
            hubId: p.hubId,
            machineId: p.machineId,
            fsKey: p.fsKey,
            projectId: resolvedProjectId,
            mainCwd: folderGitState.repoRoot.isEmpty ? cwd : folderGitState.repoRoot
        )
    }

    /// Words, files, or both; the files on the computer already.
    private var canStart: Bool {
        place?.available == true && launcher != nil && !cwd.trimmingCharacters(in: .whitespaces).isEmpty
            && (!prompt.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || !outgoing.files.isEmpty) && outgoing.ready
    }

    private var folderCheckTaskId: String {
        "\(place?.id ?? "")|\(cwd)"
    }

    var body: some View {
        if embedded {
            sheetContent
        } else {
            NavigationStack {
                sheetContent
            }
        }
    }

    private var sheetContent: some View {
            VStack(alignment: .leading, spacing: 8) {
                Spacer(minLength: 24)
                VStack(alignment: .leading, spacing: 8) {
                    Text(WelcomeStartRules.heading(projectName: displayProjectName, role: effectiveRole))
                        .font(.title2.weight(.semibold))
                        .foregroundStyle(.primary)
                        .fixedSize(horizontal: false, vertical: true)
                    if hubHasUserLeaders && !displayProjectName.isEmpty {
                        Text(WelcomeStartRules.subtitle(projectName: displayProjectName, role: effectiveRole))
                            .font(.subheadline)
                            .foregroundStyle(.secondary)
                            .fixedSize(horizontal: false, vertical: true)
                    } else if places.isEmpty {
                        Text("没有在线的电脑")
                            .font(.subheadline)
                            .foregroundStyle(.secondary)
                    }
                }
                .padding(.horizontal, 20)
                Spacer(minLength: 24)
            }
            .frame(maxWidth: readableWidth, alignment: .leading)
            .frame(maxWidth: .infinity)
            .contentShape(.rect)
            .onTapGesture { focused = false }
            .safeAreaBar(edge: .bottom) { bottom }
            .photosPicker(isPresented: $pickPhotos, selection: $photos, maxSelectionCount: 10, matching: .any(of: [.images, .videos]))
            .onAppear {
                outgoing.fail = { error = $0 }
                pickSeed()
            }
            .task(id: place) { await loadLaunchers() }
            .task(id: [place?.machineId ?? "", place?.envId ?? "", launcher ?? ""]) { await loadModels() }
            .task(id: folderCheckTaskId) { await checkFolderGit() }
            .onChange(of: currentProjectKey) { oldKey, newKey in
                guard seeded, !oldKey.isEmpty, !newKey.isEmpty, oldKey != newKey, newKey != activeProjectKey else { return }
                switchProjectContext(from: oldKey, to: newKey)
            }
            .onChange(of: prompt) { _, next in
                if let sharedPrompt, sharedPrompt.wrappedValue != next {
                    sharedPrompt.wrappedValue = next
                }
                guard seeded, !activeProjectKey.isEmpty else { return }
                prefs.setDraft(next, for: activeProjectKey)
            }
            .onChange(of: place) { workspace = seedWorkspace }
            .sheet(isPresented: $projectPickerOpen) {
                StartProjectPickerSheet(
                    places: places,
                    choices: projectChoices,
                    recentKeys: prefs.recentProjects,
                    selectedPlace: place,
                    selectedCwd: cwd,
                    selectedProjectId: resolvedProjectId,
                    workspaces: workspaces,
                    workspace: $workspace,
                    onSelect: { choice in
                        applyProjectChoice(choice)
                        projectPickerOpen = false
                    },
                    onSelectMissingRuntime: { missing in
                        place = missing
                        cwd = ""
                        selectedProjectId = ""
                        selectedProjectName = ""
                        projectPickerOpen = false
                    },
                    onTypeDir: {
                        dirDraft = cwd
                        projectPickerOpen = false
                        Task { @MainActor in
                            try? await Task.sleep(for: .milliseconds(250))
                            typingDir = true
                        }
                    },
                    onTypeWorkspace: {
                        workspaceDraft = ""
                        projectPickerOpen = false
                        Task { @MainActor in
                            try? await Task.sleep(for: .milliseconds(250))
                            typingWorkspace = true
                        }
                    }
                )
            }
            .sheet(isPresented: $worktreeSheetOpen) {
                WorktreeConfigSheet(
                    enabled: Binding(
                        get: { worktreeOn },
                        set: { next in
                            worktreeOn = next
                            if !currentProjectKey.isEmpty {
                                prefs.setWorktree(next, for: currentProjectKey)
                            }
                        }
                    ),
                    customBranch: $customBranch,
                    baseBranch: Binding(
                        get: { baseBranch },
                        set: { next in
                            baseBranch = next
                            baseBranchEdited = !next.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                        }
                    ),
                    autoBranch: autoBranch,
                    detectedBase: folderGitState.branch,
                    pathPreview: pathPreview
                )
            }
            .alert("项目目录", isPresented: $typingDir) {
                TextField("/home/me/project", text: $dirDraft)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                Button("好") {
                    let trimmed = dirDraft.trimmingCharacters(in: .whitespaces)
                    cwd = trimmed
                    selectedProjectId = ""
                    selectedProjectName = trimmed.isEmpty ? "" : lastComponent(trimmed)
                }
                Button("取消", role: .cancel) {}
            } message: {
                Text("电脑上的完整路径")
            }
            .alert("新的工作区", isPresented: $typingWorkspace) {
                TextField("名字", text: $workspaceDraft)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                Button("好") { workspace = workspaceDraft.trimmingCharacters(in: .whitespaces) }
                Button("取消", role: .cancel) {}
            } message: {
                Text("在电脑上新建一个这个名字的工作区")
            }
            .alert("模型", isPresented: $typingModel) {
                TextField("model", text: $modelDraft)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                Button("好") { pick(model: modelDraft.trimmingCharacters(in: .whitespaces)) }
                Button("取消", role: .cancel) {}
            } message: {
                Text("agent 认得的模型名字")
            }
    }

    // MARK: - The bottom

    private var bottom: some View {
        VStack(spacing: 10) {
            if let p = place, p.missingRuntime {
                NoticeLine(kind: .warning, text: MachinePicks.runtimeMissingMessage)
                    .font(.footnote)
                    .noticeSurface()
                    .transition(.blurReplace)
            } else if launchersFailed, let p = place {
                NoticeLine(kind: .error, text: "读不到 \(p.label) 上的 agent",
                           action: NoticeAction(label: "再读一次 agent") { Task { await loadLaunchers() } })
                    .font(.footnote)
                    .noticeSurface()
                    .transition(.blurReplace)
            } else if let error {
                NoticeLine(kind: .error, text: error)
                    .font(.footnote)
                    .noticeSurface()
                    .transition(.blurReplace)
            }
            VStack(spacing: 0) {
                projectComputerRow
                if hubHasUserLeaders {
                    Divider().padding(.leading, 48)
                    roleRow
                }
                Divider().padding(.leading, 48)
                agentRow
            }
            .glassEffect(.regular, in: .rect(cornerRadius: 22))
            composer
        }
        .padding(.horizontal, 12)
        .padding(.bottom, 6)
        .frame(maxWidth: readableWidth)
        .frame(maxWidth: .infinity)
        .motion(Motion.snappy, value: error)
        .motion(Motion.snappy, value: launchersFailed)
        .motion(Motion.snappy, value: mainCheckoutConflict?.id)
        .motion(Motion.snappy, value: effectiveWorktreeOn)
        .motion(Motion.snappy, value: outgoing.files.map(\.id))
        .motion(Motion.snappy, value: outgoing.loading)
    }

    private var projectComputerRow: some View {
        Button {
            focused = false
            projectPickerOpen = true
        } label: {
            let title = displayProjectName.isEmpty ? (place?.label ?? "选择电脑与项目") : displayProjectName
            let detail: String? = {
                guard let p = place else { return nil }
                if p.missingRuntime { return "\(p.label) · runtime 不可用" }
                if displayProjectName.isEmpty { return nil }
                if !workspace.isEmpty { return "\(p.label) · 工作区 \(workspace)" }
                return p.label
            }()
            HStack(spacing: 12) {
                if let mp = matchedProject {
                    ProjectFace(project: mp, size: 28)
                        .frame(width: 28, height: 28)
                        .accessibilityHidden(true)
                } else {
                    Image(systemName: "folder")
                        .font(.body)
                        .foregroundStyle(.secondary)
                        .frame(width: 28, height: 28)
                        .accessibilityHidden(true)
                }
                VStack(alignment: .leading, spacing: 1) {
                    Text(title)
                        .foregroundStyle(displayProjectName.isEmpty ? .secondary : .primary)
                        .lineLimit(1)
                    if let detail {
                        Text(detail)
                            .font(.caption)
                            .foregroundStyle(.secondary)
                            .lineLimit(1)
                    }
                }
                Spacer(minLength: 8)
                Image(systemName: "chevron.down")
                    .font(.caption.weight(.semibold))
                    .foregroundStyle(.tertiary)
                    .accessibilityHidden(true)
            }
            .padding(.horizontal, 12)
            .padding(.vertical, Space.lg)
            .frame(minHeight: 44)
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .disabled(places.isEmpty)
        .accessibilityLabel("选择电脑与项目")
        .accessibilityValue([displayProjectName, place?.label ?? ""].filter { !$0.isEmpty }.joined(separator: "，"))
    }

    private var roleRow: some View {
        let roleBinding = Binding<StartRole>(
            get: { role },
            set: { next in
                guard next != role else { return }
                role = next
                if !currentProjectKey.isEmpty {
                    prefs.setRole(next, for: currentProjectKey)
                    worktreeOn = prefs.worktreeAfterRoleSwitch(
                        for: currentProjectKey,
                        nextRole: next,
                        isGit: folderGitState.isGitAllowed
                    )
                } else {
                    worktreeOn = next == .leader && folderGitState.isGitAllowed
                }
            }
        )
        let stacked = typeSize.isAccessibilitySize
        return Group {
            if stacked {
                VStack(alignment: .leading, spacing: 8) {
                    HStack(spacing: 12) {
                        Image(systemName: role.symbol)
                            .font(.body)
                            .foregroundStyle(.secondary)
                            .frame(width: 28)
                            .accessibilityHidden(true)
                        Text("角色")
                            .foregroundStyle(.primary)
                    }
                    Picker("角色", selection: roleBinding) {
                        Text(StartRole.leader.label).tag(StartRole.leader)
                        Text(StartRole.session.label).tag(StartRole.session)
                    }
                    .pickerStyle(.segmented)
                }
            } else {
                HStack(spacing: 12) {
                    Image(systemName: role.symbol)
                        .font(.body)
                        .foregroundStyle(.secondary)
                        .frame(width: 28)
                        .accessibilityHidden(true)
                    Text("角色")
                        .foregroundStyle(.primary)
                    Spacer(minLength: 8)
                    Picker("角色", selection: roleBinding) {
                        Text(StartRole.leader.label).tag(StartRole.leader)
                        Text(StartRole.session.label).tag(StartRole.session)
                    }
                    .pickerStyle(.segmented)
                    .fixedSize()
                }
            }
        }
        .padding(.horizontal, 12)
        .padding(.vertical, Space.md)
        .frame(minHeight: 44)
        .accessibilityElement(children: .contain)
    }

    private var agentRow: some View {
        Menu {
            Picker("Agent", selection: $launcher) {
                ForEach(launchers, id: \.name) { l in
                    Text(launcherName(l)).tag(Optional(l.name))
                }
            }
            .pickerStyle(.inline)
        } label: {
            PickRow(symbol: "sparkle", text: agentRowText,
                    placeholder: launchers.first { $0.name == launcher } == nil)
        }
        .disabled(launchers.isEmpty || place?.available == false)
    }

    /// The agent picker's label text while launchers load or the target is unavailable.
    private var agentRowText: String {
        if let l = launchers.first(where: { $0.name == launcher }) {
            return launcherName(l)
        }
        if place?.missingRuntime == true { return "runtime 不可用" }
        if place == nil { return "选择 agent" }
        if launchersFailed { return "读不到 agent" }
        return "正在读取 agent…"
    }

    /// The agents are being read: the box keeps the chips' and the add
    /// button's places meanwhile, so that it does not jump when they come.
    private var readingAgents: Bool {
        place?.available == true && launcher == nil && !launchersFailed && !noLaunchers
    }

    private var composer: some View {
        GlassEffectContainer(spacing: 10) {
            VStack(alignment: .leading, spacing: 8) {
                if launcher != nil || readingAgents {
                    FlowLayout(spacing: 8, lineSpacing: 4) {
                        modelChip
                        effortChip
                        permissionChip
                        if showsWorktreePill {
                            worktreeChip
                        }
                    }
                    .font(.footnote)
                    .disabled(launcher == nil)
                }
                if let conflict = mainCheckoutConflict {
                    mainCheckoutWarningRow(conflict)
                        .transition(.blurReplace)
                }
                if !outgoing.isEmpty {
                    OutgoingFiles(outgoing: outgoing)
                        .transition(.move(edge: .bottom).combined(with: .opacity))
                }
                HStack(alignment: .bottom, spacing: 10) {
                    if launcher == nil ? readingAgents : takesFiles {
                        AddFilesButton(outgoing: outgoing, focused: $focused, pickPhotos: $pickPhotos, photos: $photos,
                                       disabled: launcher == nil)
                    }
                    TextField(effectiveRole.composerPlaceholder, text: $prompt, axis: .vertical)
                        .lineLimit(1...8)
                        .focused($focused)
                        .padding(.horizontal, 16).padding(.vertical, 12)
                        .glassEffect(.regular.interactive(), in: .rect(cornerRadius: 24))
                    Button(action: start) {
                        Image(systemName: "arrow.up")
                            .font(.body.weight(.bold))
                            .foregroundStyle(Color(uiColor: .systemBackground))
                            .frame(width: 32, height: 32)
                    }
                    .buttonStyle(.glassProminent)
                    .buttonBorderShape(.circle)
                    .tint(.ink)
                    .disabled(!canStart)
                    .accessibilityLabel("发送首条消息")
                }
            }
        }
    }

    @ViewBuilder
    private func mainCheckoutWarningRow(_ conflict: HubSession) -> some View {
        let text = WelcomeStartRules.mainCheckoutWarningText(leaderGoal: conflict.goal)
        let canEnable = showsWorktreePill && folderGitState.isGitAllowed
        let stacked = typeSize.isAccessibilitySize
        Group {
            if stacked {
                VStack(alignment: .leading, spacing: 8) {
                    HStack(alignment: .top, spacing: 8) {
                        Image(systemName: "exclamationmark.triangle.fill")
                            .foregroundStyle(Color.warning)
                            .accessibilityHidden(true)
                        Text(text)
                            .font(.footnote)
                            .foregroundStyle(.primary)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    if canEnable {
                        enableWorktreeButton
                    }
                }
            } else {
                HStack(alignment: .center, spacing: 8) {
                    Image(systemName: "exclamationmark.triangle.fill")
                        .foregroundStyle(Color.warning)
                        .accessibilityHidden(true)
                    Text(text)
                        .font(.footnote)
                        .foregroundStyle(.primary)
                        .fixedSize(horizontal: false, vertical: true)
                        .frame(maxWidth: .infinity, alignment: .leading)
                    if canEnable {
                        enableWorktreeButton
                    }
                }
            }
        }
        .padding(.horizontal, 12)
        .padding(.vertical, Space.md)
        .noticeSurface()
    }

    private var enableWorktreeButton: some View {
        Button {
            worktreeOn = true
            if !currentProjectKey.isEmpty {
                prefs.setWorktree(true, for: currentProjectKey)
            }
        } label: {
            Text("开 worktree")
                .font(.footnote.weight(.medium))
                .foregroundStyle(.primary)
                .padding(.horizontal, 12)
                .padding(.vertical, Space.md)
                .background(Color(uiColor: .tertiarySystemFill), in: .capsule)
                .frame(minHeight: 44)
                .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .fixedSize()
        .accessibilityLabel("开启新开 worktree")
    }

    @ViewBuilder
    private var worktreeChip: some View {
        if folderGitState.isNotGit {
            HStack(spacing: 5) {
                Image(systemName: "arrow.triangle.branch")
                Text("主目录 · 非 git").lineLimit(1)
            }
            .foregroundStyle(.tertiary)
            .padding(.horizontal, 12).padding(.vertical, 6)
            .background(Color(uiColor: .tertiarySystemFill).opacity(0.6), in: .capsule)
            .frame(minHeight: 44)
            .accessibilityElement(children: .ignore)
            .accessibilityLabel("主目录，不可新开 worktree：不是 git 仓库")
        } else {
            Button {
                focused = false
                worktreeSheetOpen = true
            } label: {
                HStack(spacing: 5) {
                    Image(systemName: "arrow.triangle.branch")
                    if effectiveWorktreeOn {
                        Text("新开 worktree").fontWeight(.medium).fixedSize()
                        Text("·").foregroundStyle(.secondary)
                        Text(effectiveBranch)
                            .font(.caption.monospaced())
                            .lineLimit(1)
                    } else {
                        Text("主目录").lineLimit(1)
                    }
                    Image(systemName: "chevron.down")
                        .font(.caption2.weight(.semibold))
                        .foregroundStyle(.secondary)
                }
                .foregroundStyle(effectiveWorktreeOn ? .primary : .secondary)
                .padding(.horizontal, 12).padding(.vertical, 6)
                .background {
                    if effectiveWorktreeOn {
                        Capsule()
                            .fill(Color.primary.opacity(0.08))
                            .overlay(Capsule().strokeBorder(Color.primary.opacity(0.2), lineWidth: 1))
                    }
                }
                .glassEffect(effectiveWorktreeOn ? .regular.interactive() : .regular.interactive(), in: .capsule)
                .frame(minHeight: 44)
                .contentShape(.rect)
            }
            .buttonStyle(.plain)
            .accessibilityLabel("worktree 设置")
            .accessibilityValue(effectiveWorktreeOn ? "新开 worktree，分支 \(effectiveBranch)" : "主目录")
        }
    }

    private var modelChip: some View {
        Menu {
            Choice(title: "默认", subtitle: "电脑上的设置", on: modelLabel.isEmpty) { pick(model: "") }
            Section {
                ForEach(models, id: \.label) { m in
                    Choice(title: modelName(m.label), subtitle: m.description_p, on: m.label == modelLabel) { pick(model: m.label) }
                }
                if !modelLabel.isEmpty && !models.contains(where: { $0.label == modelLabel }) {
                    Choice(title: modelLabel, on: true) {}
                }
            }
            Button("输入名字…", systemImage: "keyboard") {
                modelDraft = modelLabel
                typingModel = true
            }
        } label: {
            OptionChip(symbol: "cpu", text: modelLabel.isEmpty ? "模型" : modelName(modelLabel), chosen: !modelLabel.isEmpty)
        }
        .accessibilityLabel("选模型")
        .accessibilityValue(modelLabel.isEmpty ? "默认" : modelName(modelLabel))
    }

    private var effortChip: some View {
        Menu {
            Choice(title: "默认", subtitle: "电脑上的设置", on: effort.isEmpty) { pick(effort: "") }
            Section {
                ForEach(efforts, id: \.self) { level in
                    Choice(title: level, subtitle: effortHint(level) ?? "", on: level == effort) { pick(effort: level) }
                }
            }
        } label: {
            OptionChip(symbol: effort.isEmpty ? "gauge.with.dots.needle.50percent" : effortSymbol(effort),
                       text: effort.isEmpty ? "思考强度" : effort, chosen: !effort.isEmpty)
        }
        .accessibilityLabel("选思考强度")
        .accessibilityValue(effort.isEmpty ? "默认" : effort)
    }

    @ViewBuilder private var permissionChip: some View {
        let modes = startPermissionModes(agent, herdr: place?.herdr == true)
        if !modes.isEmpty {
            let p = permission(agent, permissionMode)
            Menu {
                Choice(title: "默认", subtitle: "电脑上的设置", on: permissionMode.isEmpty) { permissionMode = "" }
                Section {
                    ForEach(modes, id: \.self) { mode in
                        if let m = permission(agent, mode) {
                            Choice(title: m.name, subtitle: m.loud ? "什么都不问" : "", on: mode == permissionMode) { permissionMode = mode }
                        }
                    }
                }
            } label: {
                OptionChip(symbol: p?.symbol ?? BonfireIcon.permission.systemName, text: p?.name ?? "权限模式", chosen: p != nil,
                           tint: p?.loud == true ? .warning : nil)
            }
            .accessibilityLabel("选权限模式")
            .accessibilityValue(p?.name ?? "默认")
        }
    }

    // MARK: - Project choices

    private var projectChoices: [StartProjectChoice] {
        var out: [StartProjectChoice] = []
        var seen = Set<String>()
        for pick in places where pick.available {
            guard let h = hubs.hub(pick.hubId) else { continue }
            let cached = folderCache["\(pick.hubId)|\(pick.machineId)/\(pick.envId)"]
            let byDir = Dictionary((cached?.folders ?? []).map { (ProjectRemoval.stripTrailingSeparator($0.path), $0) },
                                   uniquingKeysWith: { a, _ in a })

            for proj in hubs.projects(hubId: h.id) {
                let matchingDirs: [String] = {
                    if let hp = proj.hubProject {
                        return hp.locations.compactMap { loc -> String? in
                            guard loc.machineID == pick.machineId, !loc.dir.isEmpty else { return nil }
                            if pick.isPlugin { return loc.envID == pick.envId ? loc.dir : nil }
                            return MachineFilesystem.key(forEnvID: loc.envID) == pick.fsKey ? loc.dir : nil
                        }
                    }
                    return proj.sessions.compactMap { s -> String? in
                        guard s.session.ref.machineID == pick.machineId, !s.session.cwd.isEmpty else { return nil }
                        if pick.isPlugin { return s.session.ref.envID == pick.envId ? s.session.cwd : nil }
                        return MachineFilesystem.key(forEnvID: s.session.ref.envID) == pick.fsKey ? s.session.cwd : nil
                    }
                }()
                for dir in matchingDirs {
                    let cleanDir = ProjectRemoval.stripTrailingSeparator(dir)
                    let key = "\(pick.id)|\(cleanDir)"
                    guard seen.insert(key).inserted else { continue }
                    let entry = byDir[cleanDir]
                    let isGit: Bool? = entry.map(\.git) ?? (proj.hubProject?.remote.isEmpty == false ? true : nil)
                    out.append(StartProjectChoice(
                        pick: pick,
                        projectId: proj.projectId ?? "",
                        projectName: proj.name,
                        cwd: cleanDir,
                        workspace: "",
                        git: isGit,
                        branch: entry?.branch ?? "",
                        latestAtMs: proj.lastActiveMs
                    ))
                }
            }

            // Recent session folders not yet covered by a project location.
            for s in h.fleet.sessions.values
                .filter({ s in
                    guard !s.cwd.isEmpty, !s.isFireKeeper, s.ref.machineID == pick.machineId else { return false }
                    if pick.isPlugin { return s.ref.envID == pick.envId }
                    return MachineFilesystem.key(forEnvID: s.ref.envID) == pick.fsKey
                })
                .sorted(by: { $0.updatedAtMs > $1.updatedAtMs })
            {
                let cleanDir = ProjectRemoval.stripTrailingSeparator(s.cwd)
                let key = "\(pick.id)|\(cleanDir)"
                guard seen.insert(key).inserted else { continue }
                let entry = byDir[cleanDir]
                out.append(StartProjectChoice(
                    pick: pick,
                    projectId: s.projectID,
                    projectName: projectName(s).isEmpty ? lastComponent(cleanDir) : projectName(s),
                    cwd: cleanDir,
                    workspace: s.workspaceName.trimmingCharacters(in: .whitespaces),
                    git: entry?.git,
                    branch: entry?.branch ?? "",
                    latestAtMs: s.updatedAtMs
                ))
            }
        }
        return out.sorted { ($0.latestAtMs, $0.projectName) > ($1.latestAtMs, $1.projectName) }
    }

    private func applyProjectChoice(_ choice: StartProjectChoice) {
        place = choice.pick
        cwd = choice.cwd
        selectedProjectId = choice.projectId
        selectedProjectName = choice.projectName
        workspace = choice.workspace == lastComponent(choice.cwd) ? "" : choice.workspace
    }

    // MARK: - Loading and starting

    private func pickSeed() {
        guard !seeded else { return }
        seeded = true
        let seedFS = MachineFilesystem.key(forEnvID: seed.envId)
        place = places.first { $0.hubId == seed.hubId && $0.machineId == seed.machineId && $0.envId == seed.envId }
            ?? places.first {
                !$0.isPlugin && $0.hubId == seed.hubId && $0.machineId == seed.machineId
                    && $0.fsKey == seedFS && $0.available
            }
            ?? places.first { $0.hubId == seed.hubId && $0.machineId == seed.machineId && $0.available }
            ?? places.first(where: { $0.available })
            ?? places.first
        cwd = seed.cwd.isEmpty ? recent.first ?? "" : seed.cwd
        selectedProjectId = seed.projectId
        selectedProjectName = seed.projectName
        workspace = seedWorkspace

        let key = currentProjectKey
        activeProjectKey = key
        if let explicitRole = seed.role {
            role = explicitRole
        } else if hubHasUserLeaders {
            role = prefs.role(for: key) ?? .leader
        } else {
            role = .session
        }
        worktreeOn = prefs.initialWorktree(for: key, role: role, isGit: true)
        if let shared = sharedPrompt?.wrappedValue, !shared.isEmpty {
            prompt = shared
        } else {
            prompt = prefs.draft(for: key)
            if let sharedPrompt, !prompt.isEmpty {
                sharedPrompt.wrappedValue = prompt
            }
        }
        draftHex = WelcomeStartRules.randomHex4()

        #if DEBUG
        applyDebugStartOverrides()
        #endif
    }

    #if DEBUG
    private func applyDebugStartOverrides() {
        let env = ProcessInfo.processInfo.environment
        if let r = env["BONFIRE_DEMO_START_ROLE"], let parsed = StartRole(rawValue: r) {
            role = parsed
            worktreeOn = parsed == .leader
        }
        if let wt = env["BONFIRE_DEMO_START_WORKTREE"] {
            worktreeOn = wt == "1"
        }
        if let text = env["BONFIRE_DEMO_START_PROMPT"] {
            prompt = text
        }
        if env["BONFIRE_DEMO_WORKTREE_SHEET"] == "1" {
            Task { @MainActor in
                try? await Task.sleep(for: .milliseconds(1100))
                worktreeSheetOpen = true
            }
        }
    }
    #endif

    private func switchProjectContext(from oldKey: String, to newKey: String) {
        if !oldKey.isEmpty {
            prefs.setDraft(prompt, for: oldKey)
        }
        activeProjectKey = newKey
        prompt = prefs.draft(for: newKey)
        draftHex = WelcomeStartRules.randomHex4()
        customBranch = ""
        baseBranch = ""
        baseBranchEdited = false
        if hubHasUserLeaders {
            role = prefs.role(for: newKey) ?? .leader
        } else {
            role = .session
        }
        worktreeOn = prefs.initialWorktree(for: newKey, role: role, isGit: true)
    }

    /// The seed's workspace while its machine is picked; one named like the
    /// directory is the default anyway.
    private var seedWorkspace: String {
        guard let p = place, p.hubId == seed.hubId && p.machineId == seed.machineId && p.envId == seed.envId,
              seed.workspace != lastComponent(seed.cwd) else { return "" }
        return seed.workspace
    }

    private func checkFolderGit() async {
        let cleanCwd = ProjectRemoval.stripTrailingSeparator(cwd)
        guard let p = place, p.available, !cleanCwd.isEmpty, let hub = hubs.hub(p.hubId) else {
            folderGitState = .unknown
            return
        }
        let envHasFolders = hub.fleet.envs["\(p.machineId)/\(p.envId)"]?.caps.contains("folders") == true
        guard hub.demo || (hub.hasAddProject && envHasFolders) else {
            folderGitState = .unknown
            return
        }
        folderGitState = .checking
        let cacheKey = "\(p.hubId)|\(p.machineId)/\(p.envId)"
        let suggestions: Bonfire_V1_FolderList?
        if let cached = folderCache[cacheKey] {
            suggestions = cached
        } else {
            let res = await hubs.browseFolders(p.hubId, machineId: p.machineId, envId: p.envId, path: "", query: "", limit: 200)
            guard !Task.isCancelled else { return }
            if let list = res.list {
                folderCache[cacheKey] = list
                suggestions = list
            } else {
                suggestions = nil
            }
        }

        if let list = suggestions,
           let matched = matchFolderEntry(cwd: cleanCwd, in: list.folders) {
            applyFolderEntry(matched, home: list.home)
            return
        }

        // Fall back to direct path lookup for directories outside suggestions.
        let pathRes = await hubs.browseFolders(p.hubId, machineId: p.machineId, envId: p.envId, path: cleanCwd, query: "", limit: 50)
        guard !Task.isCancelled else { return }
        if let list = pathRes.list,
           let exact = list.folders.first(where: { ProjectRemoval.stripTrailingSeparator($0.path) == cleanCwd }) {
            applyFolderEntry(exact, home: list.home)
            return
        }
        folderGitState = .unknown
    }

    private func matchFolderEntry(cwd cleanCwd: String, in entries: [Bonfire_V1_FolderEntry]) -> Bonfire_V1_FolderEntry? {
        if let exact = entries.first(where: { ProjectRemoval.stripTrailingSeparator($0.path) == cleanCwd }) {
            return exact
        }
        return entries
            .filter { $0.git && ProjectRemoval.isSubpath(cleanCwd, root: ProjectRemoval.stripTrailingSeparator($0.path)) }
            .max { $0.path.count < $1.path.count }
    }

    private func applyFolderEntry(_ entry: Bonfire_V1_FolderEntry, home: String) {
        if !entry.git {
            folderGitState = .notGit
            worktreeOn = false
            return
        }
        folderGitState = .git(
            branch: entry.branch,
            repoRoot: ProjectRemoval.stripTrailingSeparator(entry.path),
            home: home
        )
        if !baseBranchEdited {
            baseBranch = entry.branch
        }
    }

    private func loadLaunchers() async {
        let previous = launchers.first { $0.name == launcher }
        guard let p = place, p.available, let hub = hubs.hub(p.hubId) else {
            launchers = []
            launcher = nil
            return
        }
        let key = "\(p.hubId)|\(p.machineId)/\(p.envId)"
        let seedFS = MachineFilesystem.key(forEnvID: seed.envId)
        let sameScopeAsSeed = p.hubId == seed.hubId && p.machineId == seed.machineId
            && (p.isPlugin || p.fsKey == seedFS)
        let exactSeedPlace = sameScopeAsSeed && p.envId == seed.envId
        if exactSeedPlace {
            if cwd.isEmpty {
                cwd = seed.locationCwds[key] ?? recent.first ?? ""
            }
        } else if sameScopeAsSeed {
            if cwd.isEmpty {
                let fsPrefix = "\(p.hubId)|\(p.machineId)/"
                let fsMatch = seed.locationCwds.first { entry in
                    guard entry.key.hasPrefix(fsPrefix) else { return false }
                    let envPart = String(entry.key.dropFirst(fsPrefix.count))
                    return MachineFilesystem.key(forEnvID: envPart) == p.fsKey
                }?.value
                cwd = seed.locationCwds[key] ?? fsMatch ?? recent.first ?? ""
            }
        } else if cwd.isEmpty {
            cwd = seed.locationCwds[key] ?? recent.first ?? ""
        }

        #if DEBUG
        if hub.demo {
            let demoLaunchers: [Bonfire_V1_Launcher] = [
                .with { $0.name = "claude"; $0.agent = "claude"; $0.description_p = "Claude Code" },
                .with { $0.name = "codex"; $0.agent = "codex"; $0.description_p = "Codex" },
            ]
            launchers = demoLaunchers
            let want = launcher.flatMap { n in demoLaunchers.first { $0.name == n } }
                ?? demoLaunchers.first { $0.name == seed.launcher }
                ?? demoLaunchers.first { $0.agent == (previous?.agent ?? seed.agent) }
                ?? demoLaunchers.first
            launcher = want?.name
            error = nil
            launchersFailed = false
            noLaunchers = false
            takesFiles = true
            return
        }
        #endif

        do {
            let r = try await hub.link.call(.with { $0.listLaunchers = .with { $0.machineID = p.machineId; $0.envID = p.envId } })
            guard case .launcherList(let l) = r.body else { return }
            launchers = l.launchers
            let want = launcher.flatMap { n in l.launchers.first { $0.name == n } }
                ?? l.launchers.first { $0.name == seed.launcher }
                ?? l.launchers.first { $0.agent == (previous?.agent ?? seed.agent) }
                ?? l.launchers.first
            launcher = want?.name
            error = nil
            launchersFailed = false
            noLaunchers = l.launchers.isEmpty
            takesFiles = l.takesFiles
            filesGo(to: p, hub.link)
        } catch {
            launchers = []
            launcher = nil
            launchersFailed = true
            noLaunchers = false
            takesFiles = false
        }
    }

    private func filesGo(to p: MachinePick, _ link: HubLink) {
        let env = p.machineId + "/" + p.envId
        outgoing.upload = { f in
            if f.size > Files.limit(for: f.mime) { throw HubError(code: "too_large", message: "文件太大了") }
            return try await Files.shared.upload(link, env: env, file: f.url, name: f.name, mime: f.mime) { f.progress = $0 }
        }
        let key = p.hubId + "|" + env
        guard key != filesPlace else { return }
        filesPlace = key
        guard !outgoing.files.isEmpty else { return }
        if takesFiles {
            outgoing.resend()
        } else {
            outgoing.clear()
            error = "\(p.label) 上的 bonfire 太旧，收不了文件，更新后再加"
        }
    }

    /// Loads models and restores remembered model / effort per agent + computer.
    private func loadModels() async {
        models = []
        permissionMode = ""
        guard let p = place, let launcher, let hub = hubs.hub(p.hubId) else {
            modelLabel = ""
            effort = ""
            return
        }

        let saved = prefs.agentChoice(for: currentAgentComputerKey)
        modelLabel = saved.model
        effort = saved.effort

        #if DEBUG
        if hub.demo {
            models = [
                .with { $0.label = "claude-opus-5-5"; $0.description_p = "复杂任务"; $0.efforts = ["low", "medium", "high"] },
                .with { $0.label = "claude-sonnet-5-5"; $0.description_p = "日常开发"; $0.efforts = ["low", "medium", "high"] },
            ]
            if modelLabel.isEmpty { modelLabel = "claude-opus-5-5" }
            if effort.isEmpty { effort = "high" }
            return
        }
        #endif

        let r = try? await hub.link.call(.with {
            $0.listModels = .with { $0.machineID = p.machineId; $0.envID = p.envId; $0.launcher = launcher }
        })
        if case .modelList(let l)? = r?.body {
            models = l.models
            if !effort.isEmpty && !efforts.contains(effort) { effort = "" }
        }
    }

    private func pick(model: String) {
        modelLabel = model
        if !effort.isEmpty && !efforts.contains(effort) { effort = "" }
        if !currentAgentComputerKey.isEmpty {
            prefs.setAgentChoice(model: modelLabel, effort: effort, for: currentAgentComputerKey)
        }
    }

    private func pick(effort next: String) {
        effort = next
        if !currentAgentComputerKey.isEmpty {
            prefs.setAgentChoice(model: modelLabel, effort: effort, for: currentAgentComputerKey)
        }
    }

    private func start() {
        guard canStart, let p = place, let launcher else { return }
        let req = WelcomeStartRules.buildStartRequest(
            machineId: p.machineId,
            envId: p.envId,
            cwd: cwd,
            launcher: launcher,
            prompt: prompt,
            model: modelLabel,
            effort: effort,
            permissionMode: permissionMode,
            workspace: workspace,
            attachments: outgoing.sent,
            role: effectiveRole,
            hubHasUserLeaders: hubHasUserLeaders,
            envSupportsWorktrees: envSupportsWorktrees,
            worktreeEnabled: effectiveWorktreeOn,
            worktreeBranch: effectiveBranch,
            worktreeBase: effectiveBase
        )
        if !currentProjectKey.isEmpty {
            prefs.recordRecentProject(currentProjectKey)
            prefs.clearDraft(for: currentProjectKey)
            if hubHasUserLeaders {
                prefs.setRole(effectiveRole, for: currentProjectKey)
            }
        }
        let l = launchers.first { $0.name == launcher }
        let agent = l.map { agentLabel($0.agent) }.flatMap { $0.isEmpty ? nil : $0 } ?? l.map(launcherName) ?? launcher
        let title = effectiveRole == .leader && !req.taskTitle.isEmpty ? req.taskTitle : lastComponent(req.cwd)
        onStart(Starting(hubId: p.hubId, request: req, agent: agent, title: title))
    }
}

// MARK: - Worktree sheet

/// Small sheet opened by tapping the worktree pill (docs/protocol.md §5.12).
private struct WorktreeConfigSheet: View {
    @Binding var enabled: Bool
    @Binding var customBranch: String
    @Binding var baseBranch: String
    let autoBranch: String
    let detectedBase: String
    let pathPreview: String

    @Environment(\.dismiss) private var dismiss

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    Toggle(isOn: $enabled) {
                        VStack(alignment: .leading, spacing: 2) {
                            Text("新开 worktree")
                            Text("在独立目录和分支里工作，不影响主目录")
                                .font(.caption)
                                .foregroundStyle(.secondary)
                        }
                    }
                }
                if enabled {
                    Section {
                        VStack(alignment: .leading, spacing: 6) {
                            Text("分支名")
                                .font(.caption)
                                .foregroundStyle(.secondary)
                            HStack(spacing: 8) {
                                TextField(autoBranch, text: $customBranch)
                                    .font(.mono)
                                    .textInputAutocapitalization(.never)
                                    .autocorrectionDisabled()
                                if !customBranch.isEmpty {
                                    Button("恢复自动分支名", systemImage: "xmark.circle.fill") {
                                        customBranch = ""
                                    }
                                    .labelStyle(.iconOnly)
                                    .foregroundStyle(.secondary)
                                    .buttonStyle(.plain)
                                }
                            }
                        }
                        VStack(alignment: .leading, spacing: 6) {
                            Text("基于分支")
                                .font(.caption)
                                .foregroundStyle(.secondary)
                            TextField(detectedBase.isEmpty ? WelcomeStartRules.defaultBaseBranch : detectedBase, text: $baseBranch)
                                .font(.mono)
                                .textInputAutocapitalization(.never)
                                .autocorrectionDisabled()
                        }
                    } footer: {
                        Text("分支名默认由首条消息生成，可直接改名；基于分支留空时使用当前分支。")
                    }
                    Section("工作目录") {
                        Text(pathPreview)
                            .font(.mono)
                            .foregroundStyle(.secondary)
                            .textSelection(.enabled)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
            }
            .navigationTitle("worktree 设置")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .confirmationAction) {
                    Button("完成") { dismiss() }
                }
            }
        }
        .presentationDetents([.fraction(0.75), .large])
        .presentationDragIndicator(.visible)
    }
}

// MARK: - Computer & Project picker sheet

private struct StartProjectPickerSheet: View {
    let places: [MachinePick]
    let choices: [StartProjectChoice]
    let recentKeys: [String]
    let selectedPlace: MachinePick?
    let selectedCwd: String
    let selectedProjectId: String
    let workspaces: [String]
    @Binding var workspace: String
    let onSelect: (StartProjectChoice) -> Void
    let onSelectMissingRuntime: (MachinePick) -> Void
    let onTypeDir: () -> Void
    let onTypeWorkspace: () -> Void

    @Environment(\.dismiss) private var dismiss
    @State private var query = ""

    private var filtered: [StartProjectChoice] {
        let q = query.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !q.isEmpty else { return choices }
        return choices.filter {
            $0.projectName.localizedCaseInsensitiveContains(q)
                || $0.pick.label.localizedCaseInsensitiveContains(q)
                || $0.cwd.localizedCaseInsensitiveContains(q)
        }
    }

    private var recentChoices: [StartProjectChoice] {
        guard query.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else { return [] }
        let byKey = Dictionary(choices.map { ($0.prefsKey, $0) }, uniquingKeysWith: { a, _ in a })
        return recentKeys.compactMap { byKey[$0] }.prefix(4).map { $0 }
    }

    var body: some View {
        NavigationStack {
            List {
                if !recentChoices.isEmpty {
                    Section("最近") {
                        ForEach(recentChoices) { choice in
                            choiceRow(choice, showMachine: true)
                        }
                    }
                }
                ForEach(places) { pick in
                    let items = filtered.filter { $0.pick.id == pick.id }
                    if pick.missingRuntime {
                        if query.isEmpty || pick.label.localizedCaseInsensitiveContains(query) {
                            Section(pick.label) {
                                Button {
                                    onSelectMissingRuntime(pick)
                                } label: {
                                    HStack {
                                        Text("未启用 runtime")
                                            .foregroundStyle(.secondary)
                                        Spacer()
                                        if selectedPlace?.id == pick.id {
                                            Image(systemName: "checkmark").foregroundStyle(.secondary)
                                        }
                                    }
                                    .contentShape(.rect)
                                }
                                .buttonStyle(.plain)
                            }
                        }
                    } else if !items.isEmpty {
                        Section {
                            ForEach(items) { choice in
                                choiceRow(choice, showMachine: false)
                            }
                        } header: {
                            HStack(spacing: 6) {
                                Image(systemName: "desktopcomputer")
                                    .accessibilityHidden(true)
                                Text(pick.label)
                            }
                            .textCase(nil)
                        }
                    }
                }
                Section {
                    Button("输入目录…", systemImage: "keyboard", action: onTypeDir)
                    if selectedPlace?.herdr == true {
                        Menu {
                            Picker("工作区", selection: $workspace) {
                                Text("跟项目同名").tag("")
                                ForEach(workspaces.filter { $0 != lastComponent(selectedCwd) }, id: \.self) { Text($0).tag($0) }
                                if !workspace.isEmpty && !workspaces.contains(workspace) { Text(workspace).tag(workspace) }
                            }
                            .pickerStyle(.inline)
                            Button("新的工作区…", systemImage: "plus.rectangle.on.folder", action: onTypeWorkspace)
                        } label: {
                            Label(workspace.isEmpty ? "工作区：跟项目同名" : "工作区：\(workspace)", systemImage: "folder")
                        }
                    }
                }
            }
            .listStyle(.insetGrouped)
            .searchable(text: $query, prompt: "搜索项目、电脑或路径")
            .navigationTitle("电脑与项目")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("取消") { dismiss() }
                }
            }
        }
        .presentationDetents([.fraction(0.75), .large])
        .presentationDragIndicator(.visible)
    }

    private func isSelected(_ choice: StartProjectChoice) -> Bool {
        guard choice.pick.id == selectedPlace?.id else { return false }
        if !selectedProjectId.isEmpty && !choice.projectId.isEmpty {
            return choice.projectId == selectedProjectId && ProjectRemoval.stripTrailingSeparator(choice.cwd) == ProjectRemoval.stripTrailingSeparator(selectedCwd)
        }
        return ProjectRemoval.stripTrailingSeparator(choice.cwd) == ProjectRemoval.stripTrailingSeparator(selectedCwd)
    }

    private func choiceRow(_ choice: StartProjectChoice, showMachine: Bool) -> some View {
        let selected = isSelected(choice)
        return Button { onSelect(choice) } label: {
            HStack(spacing: 12) {
                Image(systemName: "folder.fill")
                    .font(.body)
                    .foregroundStyle(.secondary)
                    .frame(width: 24)
                    .accessibilityHidden(true)
                VStack(alignment: .leading, spacing: 2) {
                    HStack(spacing: 6) {
                        Text(choice.projectName)
                            .foregroundStyle(.primary)
                            .lineLimit(1)
                        if choice.git == false {
                            Tag("非 git")
                        } else if !choice.branch.isEmpty {
                            Tag(choice.branch)
                        }
                    }
                    let subtitle = showMachine ? "\(choice.pick.label) · \(choice.cwd)" : choice.cwd
                    Text(subtitle)
                        .font(.caption.monospaced())
                        .foregroundStyle(.secondary)
                        .lineLimit(1)
                        .truncationMode(.middle)
                }
                Spacer(minLength: 8)
                if selected {
                    Image(systemName: "checkmark")
                        .font(.subheadline.weight(.semibold))
                        .foregroundStyle(.primary)
                        .accessibilityHidden(true)
                }
            }
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .accessibilityElement(children: .combine)
        .accessibilityAddTraits(selected ? [.isButton, .isSelected] : .isButton)
    }
}

private func lastComponent(_ path: String) -> String {
    path.split(whereSeparator: { $0 == "/" || $0 == "\\" }).last.map(String.init) ?? path
}

private func launcherName(_ l: Bonfire_V1_Launcher) -> String {
    l.description_p.isEmpty ? l.name : l.description_p
}

/// The permission modes a session may start in, by the agent's names;
/// unlike switching, these include letting everything through.
func startPermissionModes(_ agent: String, herdr: Bool = false) -> [String] {
    switch agent {
    case "claude": ["default", "acceptEdits", "plan", "auto", "bypassPermissions"]
    case "codex": ["on-request:read-only", "on-request:workspace-write", "on-request:workspace-write:auto_review", "never:danger-full-access"]
    case "agy" where herdr: ["accept-edits", "auto", "plan"]
    default: []
    }
}

/// One of the stacked picker rows: a symbol, the pick, and ⇕.
private struct PickRow: View {
    let symbol: String
    let text: String
    var detail: String?
    var placeholder = false

    var body: some View {
        HStack(spacing: 12) {
            Image(systemName: symbol)
                .font(.body)
                .foregroundStyle(.secondary)
                .frame(width: 28)
                .accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 1) {
                Text(text).foregroundStyle(placeholder ? .secondary : .primary).lineLimit(1)
                if let detail {
                    Text(detail).font(.caption).foregroundStyle(.secondary).lineLimit(1).truncationMode(.head)
                }
            }
            Spacer(minLength: 8)
            Image(systemName: "chevron.down")
                .font(.caption.weight(.semibold))
                .foregroundStyle(.tertiary)
                .accessibilityHidden(true)
        }
        .padding(.horizontal, 12)
        .padding(.vertical, Space.lg)
        .frame(minHeight: 44)
        .contentShape(.rect)
    }
}

/// A launch option above the box; quiet until something is picked. Looks
/// small, takes a 44-point tap (docs/ui-guidelines.md 2.2); the field's
/// name in our words, the picks in the agent's (11.2, 11.8).
private struct OptionChip: View {
    let symbol: String
    let text: String
    let chosen: Bool
    var tint: Color?

    var body: some View {
        HStack(spacing: 5) {
            Image(systemName: symbol)
            Text(text).lineLimit(1)
            Image(systemName: "chevron.down").font(.caption2.weight(.semibold)).foregroundStyle(.secondary)
        }
        .foregroundStyle(tint ?? (chosen ? .primary : .secondary))
        .padding(.horizontal, 12).padding(.vertical, 6)
        .glassEffect(.regular.interactive(), in: .capsule)
        .frame(minHeight: 44)
        .contentShape(.rect)
    }
}
