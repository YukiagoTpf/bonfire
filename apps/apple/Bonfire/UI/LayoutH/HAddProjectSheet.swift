import SwiftUI

/// 「添加项目」 sheet (docs/layout.md §12.3, docs/ledger.md §2):
/// lets an owner pick an online `"folders"` environment, browse grouped suggestions or
/// type a path for subfolder completion, and add a folder as a canonical project.
struct HAddProjectSheet: View {
    let hubs: Hubs
    var spaceId: String? = nil
    let onOpenProject: (_ hubId: String, _ project: HubProject) -> Void

    @Environment(\.dismiss) private var dismiss
    @Environment(\.dynamicTypeSize) private var typeSize

    @State private var selectedPickId = ""
    @State private var input = ""
    @State private var folderList: Bonfire_V1_FolderList?
    @State private var loading = false
    @State private var browseError: String?
    @State private var retryToken = 0
    @State private var hasLoadedOnce = false

    @State private var selectedEntry: Bonfire_V1_FolderEntry?
    @State private var selectedPath = ""
    @State private var adding = false
    @State private var submitError: String?
    @State private var submitMaybeDone = false
    @State private var addedFeedback = 0
    @FocusState private var fieldFocused: Bool

    private var effectiveHubId: String? {
        let trimmed = spaceId?.trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed?.isEmpty == false ? trimmed : hubs.activeHub?.id
    }

    /// Machine-first targets (spec R2/R3): a machine row resolves to its
    /// same-machine runtime env; plugin envs are standalone rows; machines
    /// without a usable runtime are disabled rows with the R3 guidance.
    private var picks: [MachinePick] {
        hubs.addProjectPicks(in: effectiveHubId)
    }

    private var selectedPick: MachinePick? {
        picks.first { $0.id == selectedPickId }
            ?? picks.first(where: { $0.available })
            ?? picks.first
    }

    private var trimmedInput: String {
        input.trimmingCharacters(in: .whitespacesAndNewlines)
    }

    private var isPathMode: Bool {
        AddProjectQuery.isPath(trimmedInput)
    }

    private var effectiveDir: String {
        if !selectedPath.isEmpty { return selectedPath }
        if isPathMode { return trimmedInput }
        return ""
    }

    private var matchedEntryForEffectiveDir: Bonfire_V1_FolderEntry? {
        guard !effectiveDir.isEmpty else { return nil }
        if let selectedEntry, selectedEntry.path == effectiveDir { return selectedEntry }
        return folderList?.folders.first { $0.path == effectiveDir }
    }

    private var canSubmit: Bool {
        selectedPick?.available == true && !effectiveDir.isEmpty && !adding
    }

    private var homeDir: String {
        folderList?.home ?? ""
    }

    private var existingProjectsInHub: [HubProject] {
        guard let p = selectedPick, let h = hubs.hub(p.hubId) else { return [] }
        return Array(h.fleet.projects.values)
    }

    private var duplicateRemotes: Set<String> {
        AddProjectDisplay.duplicateRemotes(
            in: folderList?.folders ?? [],
            existingProjects: existingProjectsInHub
        )
    }

    var body: some View {
        NavigationStack {
            List {
                if picks.isEmpty {
                    Section {
                        NoticeLine(kind: .info, text: "需要一台在线且支持浏览目录的电脑才能添加项目。")
                            .font(.subheadline)
                    }
                } else {
                    Section {
                        Picker("电脑", selection: $selectedPickId) {
                            ForEach(picks) { pick in
                                // Selectable so the R3 notice can explain the
                                // missing runtime; submit stays disabled (review #7).
                                Text(pick.label + (pick.missingRuntime ? "（未启用 runtime）" : ""))
                                    .tag(pick.id)
                            }
                        }
                    }
                    if let pick = selectedPick, pick.missingRuntime {
                        Section {
                            NoticeLine(kind: .warning, text: MachinePicks.runtimeMissingMessage)
                                .font(.footnote)
                        }
                    }
                    if selectedPick?.available == true {
                    Section {
                        HStack(spacing: 8) {
                            Image(systemName: isPathMode ? "folder" : "magnifyingglass")
                                .font(.subheadline)
                                .foregroundStyle(.secondary)
                                .accessibilityHidden(true)
                            TextField("搜索或输入路径", text: $input)
                                .font(isPathMode ? .mono : .body)
                                .textInputAutocapitalization(.never)
                                .autocorrectionDisabled()
                                .focused($fieldFocused)
                                .submitLabel(.search)
                            if !input.isEmpty {
                                Button("清空输入", systemImage: "xmark.circle.fill") {
                                    input = ""
                                    selectedEntry = nil
                                    selectedPath = ""
                                    submitError = nil
                                    submitMaybeDone = false
                                }
                                .labelStyle(.iconOnly)
                                .foregroundStyle(.secondary)
                                .buttonStyle(.plain)
                            }
                        }
                    }

                    if let browseError {
                        Section {
                            NoticeLine(kind: .error, text: browseError, action: NoticeAction(label: "重试") {
                                retryToken += 1
                            })
                            .font(.footnote)
                        }
                    } else if loading && folderList == nil {
                        Section {
                            HStack {
                                Spacer()
                                ProgressView()
                                Spacer()
                            }
                            .frame(minHeight: 100)
                        }
                    } else if let folderList {
                        folderSections(folderList)
                    }
                    }
                }
            }
            .listStyle(.insetGrouped)
            .navigationTitle("添加项目")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("取消") { dismiss() }
                        .disabled(adding)
                }
            }
            .safeAreaInset(edge: .bottom) {
                bottomBar
            }
            .onAppear {
                if selectedPickId.isEmpty || !picks.contains(where: { $0.id == selectedPickId }) {
                    selectedPickId = picks.first(where: { $0.available })?.id ?? picks.first?.id ?? ""
                }
            }
            .onChange(of: selectedPickId) { oldValue, _ in
                guard !oldValue.isEmpty else { return }
                selectedEntry = nil
                selectedPath = ""
                folderList = nil
                browseError = nil
                submitError = nil
                submitMaybeDone = false
                hasLoadedOnce = false
            }
            .task(id: "\(selectedPick?.id ?? "")|\(trimmedInput)|\(retryToken)") {
                await loadFolders()
            }
            .sensoryFeedback(.success, trigger: addedFeedback)
        }
        .presentationDetents([.large])
        .interactiveDismissDisabled(adding)
    }

    @ViewBuilder
    private func folderSections(_ list: Bonfire_V1_FolderList) -> some View {
        if isPathMode {
            let headerText = list.dir.isEmpty ? "子文件夹" : AddProjectDisplay.tildePath(list.dir, home: list.home)
            if list.folders.isEmpty {
                Section {
                    Text("没有找到匹配的子文件夹")
                        .font(.subheadline)
                        .foregroundStyle(.secondary)
                } header: {
                    Text(headerText)
                        .font(.caption.monospaced())
                        .textCase(nil)
                }
            } else {
                Section {
                    ForEach(list.folders, id: \.path) { entry in
                        folderRow(entry, allowDrill: true)
                    }
                } header: {
                    Text(headerText)
                        .font(.caption.monospaced())
                        .textCase(nil)
                } footer: {
                    if list.more {
                        Text("只列了前 \(list.folders.count) 个，继续输入可以缩小范围。")
                    }
                }
            }
        } else {
            let groups = AddProjectDisplay.groupSuggestions(list.folders)
            if groups.isEmpty {
                Section {
                    Text(trimmedInput.isEmpty ? "还没有推荐目录，可以直接输入路径。" : "没有找到「\(trimmedInput)」相关目录，也可以直接输入完整路径。")
                        .font(.subheadline)
                        .foregroundStyle(.secondary)
                }
            } else {
                ForEach(groups) { group in
                    Section {
                        ForEach(group.folders, id: \.path) { entry in
                            folderRow(entry, allowDrill: true)
                        }
                    } header: {
                        Text(group.title).textCase(nil)
                    }
                }
            }
        }
    }

    @ViewBuilder
    private func folderRow(_ entry: Bonfire_V1_FolderEntry, allowDrill: Bool) -> some View {
        let isAdded = !entry.projectID.isEmpty
        let isSelected = !isAdded && effectiveDir == entry.path
        let displayPath = AddProjectDisplay.tildePath(entry.path, home: homeDir)
        let isDuplicateRemote = !isAdded && !entry.remote.isEmpty && duplicateRemotes.contains(entry.remote)
        let stacked = RowShape(typeSize) == .stacked

        HStack(spacing: 8) {
            Button {
                handleTap(entry)
            } label: {
                HStack(alignment: stacked ? .top : .center, spacing: 12) {
                    Image(systemName: entry.git ? "arrow.triangle.branch" : "folder")
                        .font(.body)
                        .foregroundStyle(isSelected ? Color.ember : .secondary)
                        .frame(width: 24)
                        .accessibilityHidden(true)

                    VStack(alignment: .leading, spacing: 3) {
                        if stacked {
                            VStack(alignment: .leading, spacing: 4) {
                                Text(entry.name)
                                    .font(.body.weight(isSelected ? .semibold : .regular))
                                    .foregroundStyle(.primary)
                                    .fixedSize(horizontal: false, vertical: true)
                                if !entry.branch.isEmpty || (entry.source == "running" && !entry.agent.isEmpty) || isAdded {
                                    FlowLayout(spacing: 6) {
                                        if !entry.branch.isEmpty {
                                            Tag(entry.branch)
                                        }
                                        if entry.source == "running", !entry.agent.isEmpty {
                                            Tag(agentLabel(entry.agent))
                                        }
                                        if isAdded {
                                            Tag("已添加")
                                        }
                                    }
                                }
                            }
                        } else {
                            HStack(spacing: 6) {
                                Text(entry.name)
                                    .font(.body.weight(isSelected ? .semibold : .regular))
                                    .foregroundStyle(.primary)
                                    .lineLimit(1)
                                if !entry.branch.isEmpty {
                                    Tag(entry.branch)
                                }
                                if entry.source == "running", !entry.agent.isEmpty {
                                    Tag(agentLabel(entry.agent))
                                }
                                if isAdded {
                                    Tag("已添加")
                                }
                            }
                        }

                        Text(displayPath)
                            .font(.caption.monospaced())
                            .foregroundStyle(.secondary)
                            .lineLimit(stacked ? 2 : 1)
                            .truncationMode(.head)

                        if isDuplicateRemote {
                            Text("同一仓库的另一个检出")
                                .font(.caption)
                                .foregroundStyle(.secondary)
                        }
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)

                    if isSelected {
                        Image(systemName: "checkmark")
                            .font(.footnote.weight(.semibold))
                            .foregroundStyle(Color.ember)
                            .accessibilityHidden(true)
                    }
                }
                .padding(.vertical, 2)
                .contentShape(.rect)
            }
            .buttonStyle(.plain)
            .accessibilityElement(children: .ignore)
            .accessibilityLabel(rowSpokenLabel(entry, displayPath: displayPath, isAdded: isAdded, isDuplicateRemote: isDuplicateRemote))
            .accessibilityAddTraits(isSelected ? [.isButton, .isSelected] : [.isButton])

            if allowDrill {
                Button {
                    drill(entry)
                } label: {
                    Image(systemName: "chevron.right")
                        .font(.footnote.weight(.semibold))
                        .foregroundStyle(.tertiary)
                        .frame(width: 44, height: 44, alignment: .trailing)
                        .contentShape(.rect)
                }
                .buttonStyle(.plain)
                .accessibilityLabel("打开 \(entry.name) 的子文件夹")
            }
        }
    }

    @ViewBuilder
    private var bottomBar: some View {
        if let pick = selectedPick {
            VStack(alignment: .leading, spacing: 10) {
                if let submitError {
                    NoticeLine(kind: submitMaybeDone ? .warning : .error, text: submitError)
                        .font(.footnote)
                }

                if !effectiveDir.isEmpty {
                    VStack(alignment: .leading, spacing: 2) {
                        Text(AddProjectDisplay.tildePath(effectiveDir, home: homeDir))
                            .font(.caption.monospaced())
                            .foregroundStyle(.primary)
                            .lineLimit(2)
                            .truncationMode(.head)
                        if let entry = matchedEntryForEffectiveDir {
                            Text(AddProjectDisplay.folderSummary(entry))
                                .font(.caption)
                                .foregroundStyle(.secondary)
                        } else {
                            Text("将验证这个路径并添加为项目")
                                .font(.caption)
                                .foregroundStyle(.secondary)
                        }
                    }
                }

                Button {
                    submit(pick: pick)
                } label: {
                    ZStack {
                        Text("添加项目")
                            .opacity(adding ? 0 : 1)
                        if adding {
                            ProgressView().controlSize(.small).tint(.white)
                        }
                    }
                    .frame(maxWidth: .infinity)
                    .frame(minHeight: 22)
                }
                .buttonStyle(.borderedProminent)
                .tint(.ember)
                .disabled(!canSubmit)
            }
            .padding(.horizontal, 16)
            .padding(.top, 10)
            .padding(.bottom, 12)
            .background(.regularMaterial)
            .overlay(alignment: .top) {
                Divider()
            }
        }
    }

    private func handleTap(_ entry: Bonfire_V1_FolderEntry) {
        submitError = nil
        submitMaybeDone = false
        if !entry.projectID.isEmpty, let pick = selectedPick {
            let proj = hubs.hub(pick.hubId)?.fleet.projects[entry.projectID] ?? HubProject.with {
                $0.id = entry.projectID
                $0.name = entry.name
                $0.remote = entry.remote
                $0.locations = [.with {
                    $0.machineID = pick.machineId
                    $0.envID = pick.envId
                    $0.dir = entry.path
                }]
            }
            onOpenProject(pick.hubId, proj)
            return
        }
        selectedEntry = entry
        selectedPath = entry.path
        fieldFocused = false
    }

    private func drill(_ entry: Bonfire_V1_FolderEntry) {
        submitError = nil
        submitMaybeDone = false
        selectedEntry = entry
        selectedPath = entry.path
        input = AddProjectQuery.drillPath(entry.path)
    }

    private func loadFolders() async {
        guard let pick = selectedPick, pick.available else {
            folderList = nil
            browseError = nil
            return
        }
        let debounceFirst = hasLoadedOnce
        if debounceFirst {
            try? await Task.sleep(for: .milliseconds(150))
            guard !Task.isCancelled else { return }
        }
        loading = true
        browseError = nil
        let q = trimmedInput
        let pathMode = AddProjectQuery.isPath(q)
        let res = await hubs.browseFolders(
            pick.hubId,
            machineId: pick.machineId,
            envId: pick.envId,
            path: pathMode ? q : "",
            query: pathMode ? "" : q,
            limit: 50
        )
        guard !Task.isCancelled else { return }
        loading = false
        hasLoadedOnce = true
        if let list = res.list {
            folderList = list
        } else {
            browseError = res.error ?? "没读到目录，再试一次"
        }
    }

    private func submit(pick: MachinePick) {
        let dir = effectiveDir.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !dir.isEmpty, !adding, pick.available else { return }
        adding = true
        submitError = nil
        submitMaybeDone = false
        Task {
            let res = await hubs.addProject(pick.hubId, machineId: pick.machineId, envId: pick.envId, dir: dir)
            adding = false
            if let proj = res.project {
                addedFeedback += 1
                onOpenProject(pick.hubId, proj)
                return
            }
            submitError = res.error ?? "没加成，再试一次"
            submitMaybeDone = res.maybeDone
        }
    }

    private func rowSpokenLabel(
        _ entry: Bonfire_V1_FolderEntry,
        displayPath: String,
        isAdded: Bool,
        isDuplicateRemote: Bool
    ) -> String {
        var parts = [entry.name]
        if entry.git { parts.append("git 检出") }
        if !entry.branch.isEmpty { parts.append("分支 \(entry.branch)") }
        if entry.source == "running", !entry.agent.isEmpty { parts.append("在跑 \(agentLabel(entry.agent))") }
        if isAdded { parts.append("已添加，打开项目") }
        if isDuplicateRemote { parts.append("同一仓库的另一个检出") }
        parts.append(displayPath)
        return parts.joined(separator: "，")
    }
}
