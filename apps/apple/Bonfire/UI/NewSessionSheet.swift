import PhotosUI
import SwiftUI

/// What the welcome page starts with picked: from a session's menu, the
/// same machine, project and agent.
struct NewSessionSeed: Identifiable, Hashable {
    var id: String { [hubId, machineId, envId, cwd, launcher, agent, workspace].joined(separator: "|") }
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
}

/// The welcome page (docs/features.md §3.11): a quiet page with, at the
/// bottom, the machine, the project and the agent, and a box for the first
/// message with the model, effort and permissions. Nothing starts until the
/// message goes; leaving before that leaves nothing behind.
struct NewSessionSheet: View {
    let hubs: Hubs
    var seed = NewSessionSeed()
    /// Starts it: the session's page shows at once (Starting).
    let onStart: (Starting) -> Void

    /// The picked machine-first target (a machine's runtime env or a plugin
    /// env); see `MachinePick` and spec R2/R3.
    @State private var place: MachinePick?
    @State private var launchers: [Bonfire_V1_Launcher] = []
    @State private var launcher: String?
    @State private var cwd = ""
    @State private var prompt = ""
    @State private var models: [Bonfire_V1_ModelOption] = []
    @State private var modelLabel = ""
    @State private var effort = ""
    @State private var permissionMode = ""
    @State private var typingDir = false
    @State private var dirDraft = ""
    /// The herdr workspace to open the tab in; "": the one named like the
    /// project, made if missing (docs/features.md §2.2).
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
    /// The first message's files, sent to the picked computer as soon as
    /// they are picked (docs/features.md §3.11).
    @State private var outgoing = Outgoing()
    /// The picked computer takes files with the first message: an older
    /// bonfire would drop them (LauncherList.takes_files).
    @State private var takesFiles = false
    /// The computer the files went to: "hub|machine/env".
    @State private var filesPlace = ""
    @State private var pickPhotos = false
    @State private var photos: [PhotosPickerItem] = []
    @FocusState private var focused: Bool

    /// Machine-first start targets (R2/R3): online owner hubs, one row per
    /// visible machine targeting its same-machine runtime env, plus
    /// start-capable plugin envs. herdr envs are excluded; a machine without
    /// a usable runtime is a disabled `missingRuntime` row.
    private var places: [MachinePick] {
        hubs.scopedHubs.filter { $0.status.isOnline && $0.account.role == "owner" }.flatMap { h in
            MachinePicks.startPicks(
                hubId: h.id,
                isHubOnline: true,
                role: h.account.role,
                fleet: h.fleet
            ) { hubs.shows(h, machineID: $0) }
        }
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
        // A seed recorded against the scope's herdr env still applies when the
        // picker remapped to the runtime: herdr and runtime share the filesystem
        // (R1). WSL scopes must not borrow the Windows native directories.
        if !p.isPlugin {
            let prefix = "\(p.hubId)|\(p.machineId)/"
            for (key, dir) in seed.locationCwds where key.hasPrefix(prefix) && !dir.isEmpty {
                let envPart = String(key.dropFirst(prefix.count))
                guard MachineFilesystem.key(forEnvID: envPart) == p.fsKey else { continue }
                if seen.insert(dir).inserted { list.append(dir) }
            }
        }
        for d in h.fleet.sessions.values
            .filter({ s in
                guard !s.cwd.isEmpty, s.ref.machineID == p.machineId else { return false }
                if p.isPlugin { return s.ref.envID == p.envId }
                // Machine scope row: only sessions in the same filesystem
                // (native host FS or the same WSL distro).
                return MachineFilesystem.key(forEnvID: s.ref.envID) == p.fsKey
            })
            .sorted(by: { $0.updatedAtMs > $1.updatedAtMs })
            .map(\.cwd) where seen.insert(d).inserted {
            list.append(d)
        }
        return Array(list.prefix(10))
    }

    /// Workspaces with sessions running there.
    private var workspaces: [String] {
        guard let p = place, let h = hubs.hub(p.hubId) else { return [] }
        return Set(h.fleet.sessions.values
            .filter { $0.ref.machineID == p.machineId && $0.ref.envID == p.envId && $0.hostStatus != .notRunning && !$0.workspaceName.isEmpty }
            .map(\.workspaceName)).sorted()
    }

    private var agent: String { launchers.first { $0.name == launcher }?.agent ?? "" }

    private var efforts: [String] {
        let m = models.first { $0.label == modelLabel }
        return m.map(\.efforts).flatMap { $0.isEmpty ? nil : $0 } ?? effortLevels(agent)
    }

    /// Words, files, or both; the files on the computer already.
    private var canStart: Bool {
        place?.available == true && launcher != nil && !cwd.trimmingCharacters(in: .whitespaces).isEmpty
            && (!prompt.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || !outgoing.files.isEmpty) && outgoing.ready
    }

    var body: some View {
        NavigationStack {
            VStack(spacing: 10) {
                Spacer()
                Image(systemName: "flame")
                    .font(.largeTitle.weight(.light)).imageScale(.large)
                    .foregroundStyle(.tertiary)
                    .accessibilityHidden(true)
                if places.isEmpty {
                    Text("没有在线的电脑").font(.subheadline).foregroundStyle(.secondary)
                }
                Spacer()
            }
            .frame(maxWidth: .infinity)
            .contentShape(.rect)
            .onTapGesture { focused = false }
            .safeAreaBar(edge: .bottom) { bottom }
            .photosPicker(isPresented: $pickPhotos, selection: $photos, maxSelectionCount: 10, matching: .any(of: [.images, .videos]))
            .onAppear { outgoing.fail = { error = $0 } }
            .task(id: place) { await loadLaunchers() }
            .task(id: [place?.machineId ?? "", place?.envId ?? "", launcher ?? ""]) { await loadModels() }
            .onAppear(perform: pickSeed)
            .alert("项目目录", isPresented: $typingDir) {
                TextField("/home/me/project", text: $dirDraft)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                Button("好") { cwd = dirDraft.trimmingCharacters(in: .whitespaces) }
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
            .onChange(of: place) { workspace = seedWorkspace }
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
                machineRow
                Divider().padding(.leading, 48)
                projectRow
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
        .animation(.snappy, value: error)
        .animation(.snappy, value: launchersFailed)
        .animation(.snappy, value: outgoing.files.map(\.id))
        .animation(.snappy, value: outgoing.loading)
    }

    private var machineRow: some View {
        Menu {
            Picker("电脑", selection: $place) {
                ForEach(places, id: \.self) { p in
                    // Missing-runtime rows stay selectable so the R3 guidance
                    // is visible; the send/start controls stay disabled (review #7).
                    Text(p.label + (p.missingRuntime ? "（未启用 runtime）" : ""))
                        .tag(Optional(p))
                }
            }
            .pickerStyle(.inline)
        } label: {
            PickRow(symbol: "desktopcomputer", text: place?.label ?? "选择电脑",
                    detail: place?.missingRuntime == true ? "runtime 不可用" : nil,
                    placeholder: place == nil)
        }
        .disabled(places.isEmpty)
        .accessibilityLabel("选择电脑")
    }

    private var projectRow: some View {
        Menu {
            if !recent.isEmpty {
                Picker("项目", selection: $cwd) {
                    ForEach(recent, id: \.self) { d in
                        Text(lastComponent(d)).tag(d)
                    }
                }
                .pickerStyle(.inline)
            }
            Button("输入目录…", systemImage: "keyboard") {
                dirDraft = cwd
                typingDir = true
            }
            Section("放进工作区") {
                Picker("工作区", selection: $workspace) {
                    Text("跟项目同名").tag("")
                    ForEach(workspaces.filter { $0 != lastComponent(cwd) }, id: \.self) { Text($0).tag($0) }
                    if !workspace.isEmpty && !workspaces.contains(workspace) { Text(workspace).tag(workspace) }
                }
                .pickerStyle(.inline)
                Button("新的工作区…", systemImage: "plus.rectangle.on.folder") {
                    workspaceDraft = ""
                    typingWorkspace = true
                }
            }
        } label: {
            PickRow(symbol: "folder", text: cwd.isEmpty ? "选择项目" : lastComponent(cwd),
                    detail: cwd.isEmpty ? nil : workspace.isEmpty ? cwd : "工作区 \(workspace) · \(cwd)", placeholder: cwd.isEmpty)
        }
        .disabled(place?.available != true)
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
                    ScrollView(.horizontal, showsIndicators: false) {
                        HStack(spacing: 8) {
                            modelChip
                            effortChip
                            permissionChip
                        }
                        .padding(.vertical, 1)
                    }
                    .scrollClipDisabled()
                    .font(.footnote)
                    .disabled(launcher == nil)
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
                    TextField("输入首条消息", text: $prompt, axis: .vertical)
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
            Choice(title: "默认", subtitle: "电脑上的设置", on: effort.isEmpty) { effort = "" }
            Section {
                ForEach(efforts, id: \.self) { level in
                    Choice(title: level, subtitle: effortHint(level) ?? "", on: level == effort) { effort = level }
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
                OptionChip(symbol: p?.symbol ?? "hand.raised", text: p?.name ?? "权限模式", chosen: p != nil,
                           tint: p?.loud == true ? .warning : nil)
            }
            .accessibilityLabel("选权限模式")
            .accessibilityValue(p?.name ?? "默认")
        }
    }

    // MARK: - Loading and starting

    /// The seed's picks, else the seed's scope resolved to its runtime,
    /// else the first available scope and its latest project.
    private func pickSeed() {
        guard place == nil else { return }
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
        workspace = seedWorkspace
    }

    /// The seed's workspace while its machine is picked; one named like the
    /// directory is the default anyway.
    private var seedWorkspace: String {
        guard let p = place, p.hubId == seed.hubId && p.machineId == seed.machineId && p.envId == seed.envId,
              seed.workspace != lastComponent(seed.cwd) else { return "" }
        return seed.workspace
    }

    private func loadLaunchers() async {
        let previous = launchers.first { $0.name == launcher }
        guard let p = place, p.available, let link = hubs.hub(p.hubId)?.link else {
            launchers = []
            launcher = nil
            return
        }
        // Prefill the directory for the picked scope. A same-filesystem env
        // remap (seed herdr -> picked runtime, including wsl:<distro> ->
        // wsl:<distro>:runtime) keeps the seed cwd because the filesystem is
        // shared (R1); switching scope/machine replaces it.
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
        } else {
            cwd = seed.locationCwds[key] ?? (recent.contains(cwd) ? cwd : recent.first ?? "")
        }
        do {
            let r = try await link.call(.with { $0.listLaunchers = .with { $0.machineID = p.machineId; $0.envID = p.envId } })
            guard case .launcherList(let l) = r.body else { return }
            launchers = l.launchers
            // Keep what was picked when the new machine has it.
            let want = launcher.flatMap { n in l.launchers.first { $0.name == n } }
                ?? l.launchers.first { $0.name == seed.launcher }
                ?? l.launchers.first { $0.agent == (previous?.agent ?? seed.agent) }
                ?? l.launchers.first
            launcher = want?.name
            error = nil
            launchersFailed = false
            noLaunchers = l.launchers.isEmpty
            takesFiles = l.takesFiles
            filesGo(to: p, link)
        } catch {
            launchers = []
            launcher = nil
            launchersFailed = true
            noLaunchers = false
            takesFiles = false
        }
    }

    /// Sends the files to the picked computer: those picked for another one
    /// go again; one that cannot take them drops them, saying so.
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

    /// The models the agent offers there; a new agent starts from its own
    /// settings.
    private func loadModels() async {
        models = []
        modelLabel = ""
        effort = ""
        permissionMode = ""
        guard let p = place, let launcher, let link = hubs.hub(p.hubId)?.link else { return }
        let r = try? await link.call(.with {
            $0.listModels = .with { $0.machineID = p.machineId; $0.envID = p.envId; $0.launcher = launcher }
        })
        if case .modelList(let l)? = r?.body { models = l.models }
    }

    private func pick(model: String) {
        modelLabel = model
        if !effort.isEmpty && !efforts.contains(effort) { effort = "" }
    }

    private func start() {
        // The keyboard stays to go down with the sheet: put away first, the
        // box dropped on its own and the send button flew off it (F22).
        guard canStart, let p = place, let launcher else { return }
        let req = Bonfire_V1_StartSession.with {
            $0.machineID = p.machineId
            $0.envID = p.envId
            $0.cwd = cwd.trimmingCharacters(in: .whitespaces)
            $0.launcher = launcher
            $0.prompt = prompt.trimmingCharacters(in: .whitespacesAndNewlines)
            $0.model = modelLabel
            $0.effort = effort
            $0.permissionMode = permissionMode
            $0.workspace = workspace
            $0.attachments = outgoing.sent
        }
        let l = launchers.first { $0.name == launcher }
        let agent = l.map { agentLabel($0.agent) }.flatMap { $0.isEmpty ? nil : $0 } ?? l.map(launcherName) ?? launcher
        onStart(Starting(hubId: p.hubId, request: req, agent: agent, title: lastComponent(req.cwd)))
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

/// One of the three picks: a symbol, the pick, and ⇕.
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
                .frame(width: 24)
            VStack(alignment: .leading, spacing: 1) {
                Text(text).foregroundStyle(placeholder ? .secondary : .primary).lineLimit(1)
                if let detail {
                    Text(detail).font(.caption).foregroundStyle(.secondary).lineLimit(1).truncationMode(.head)
                }
            }
            Spacer(minLength: 8)
            Image(systemName: "chevron.up.chevron.down")
                .font(.caption.weight(.semibold))
                .foregroundStyle(.tertiary)
        }
        .padding(.horizontal, 12)
        .padding(.vertical, 11)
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
