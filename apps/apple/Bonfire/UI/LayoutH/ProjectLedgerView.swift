import SwiftUI
import UIKit

/// Canonical L3 Project Page (docs/layout.md §12.7):
/// header (avatar, name, locations, owner rename/merge), 4-way switcher
/// (会话 | 流水 | 沉淀 | 任务), and live `ledger/<id>` subscription.
struct ProjectLedgerPage: View {
    let hubs: Hubs
    let hub: Hub
    let initialProjectId: String
    var at: KeeperPlace? = nil
    var initialTab: ProjectTab = .sessions
    var embeddedMode: Bool = false
    var embeddedHasChanges: Bool = false
    var embeddedInitialChanges: Bool = false
    var embeddedSessionSections: () -> AnyView = { AnyView(EmptyView()) }
    var embeddedChangesSection: () -> AnyView = { AnyView(EmptyView()) }
    var embeddedOnOpenSession: ((String) -> Void)? = nil

    @Environment(Navigator.self) private var nav
    @Environment(PinnedProjects.self) private var pins
    @Environment(\.appActions) private var actions
    @Environment(\.dynamicTypeSize) private var typeSize

    @State private var activeProjectId: String
    @State private var tab: ProjectTab
    @State private var embeddedChangesActive: Bool
    @State private var model: LedgerModel
    @State private var following: LedgerModel.Following?
    @State private var hold = FleetHold()

    // Header & menus
    @State private var showAllLocations = false
    @State private var renameOpen = false
    @State private var mergeOpen = false

    // Sessions tab state (mirrors legacy ProjectPage)
    @State private var showEndedSessions = false
    @State private var teams: Set<String> = []
    @State private var endingSession: HubSession?

    // Log tab state
    @State private var entryDraft = ""
    @State private var sendingEntry = false
    @State private var entryError: String?
    @State private var expandedEntries: Set<String> = []

    // Notes tab state
    @State private var expandedNotes: Set<String> = []
    @State private var confirmingNoteIds: Set<String> = []
    @State private var justConfirmedNoteIds: Set<String> = []
    @State private var noteOrder = RowOrder()
    @State private var editorState: NoteEditorState?
    @State private var deletingNote: LedgerNote?

    // Tasks tab state
    @State private var expandedTasks: Set<String> = []
    @State private var showFinishedTasks = false
    @State private var scrollToTaskId: String?

    @State private var board = NoticeBoard()

    init(
        hubs: Hubs,
        hub: Hub,
        initialProjectId: String,
        at: KeeperPlace? = nil,
        initialTab: ProjectTab = .sessions,
        embeddedMode: Bool = false,
        embeddedHasChanges: Bool = false,
        embeddedInitialChanges: Bool = false,
        embeddedSessionSections: @escaping () -> AnyView = { AnyView(EmptyView()) },
        embeddedChangesSection: @escaping () -> AnyView = { AnyView(EmptyView()) },
        embeddedOnOpenSession: ((String) -> Void)? = nil
    ) {
        self.hubs = hubs
        self.hub = hub
        self.initialProjectId = initialProjectId
        self.at = at
        self.initialTab = initialTab
        self.embeddedMode = embeddedMode
        self.embeddedHasChanges = embeddedHasChanges
        self.embeddedInitialChanges = embeddedInitialChanges
        self.embeddedSessionSections = embeddedSessionSections
        self.embeddedChangesSection = embeddedChangesSection
        self.embeddedOnOpenSession = embeddedOnOpenSession
        _activeProjectId = State(initialValue: initialProjectId)
        _tab = State(initialValue: embeddedMode && initialTab == .sessions ? .tasks : initialTab)
        _embeddedChangesActive = State(initialValue: embeddedMode && embeddedInitialChanges)
        _model = State(initialValue: LedgerModel(hub: hub, projectId: initialProjectId))
        #if DEBUG
        if let expand = ProcessInfo.processInfo.environment["BONFIRE_EXPAND_TASK"], !expand.isEmpty {
            _expandedTasks = State(initialValue: [expand])
        }
        #endif
    }

    private var fleet: Fleet { hold.fleet(hub) }

    private var canonical: HubProject {
        fleet.projects[activeProjectId] ?? .with {
            $0.id = activeProjectId
            $0.name = activeProjectId
        }
    }

    private var project: Project {
        let sessions = hubs.listed(hold.fleet).filter {
            $0.hubId == hub.id && $0.session.projectID == activeProjectId && !$0.session.isFireKeeper
        }
        var seenMachines = Set<String>()
        let locMachines = canonical.locations.compactMap { loc -> String? in
            let n = fleet.machines[loc.machineID]?.name ?? loc.machineID
            return !n.isEmpty && seenMachines.insert(n).inserted ? n : nil
        }
        var seenDirs = Set<String>()
        let locDirs = canonical.locations.map(\.dir).filter { !$0.isEmpty && seenDirs.insert($0).inserted }
        return Project(name: canonical.name, sessions: listOrder(sessions), hubId: hub.id,
                       projectId: activeProjectId, hubProject: canonical,
                       locationMachines: locMachines, locationDirs: locDirs)
    }

    private var otherProjects: [HubProject] {
        fleet.projects.values
            .filter { $0.id != activeProjectId }
            .sorted { $0.name.localizedStandardCompare($1.name) == .orderedAscending }
    }

    private var projectTasks: [HubTask] {
        fleet.tasks.values.filter { $0.projectID == activeProjectId }
    }

    private var offline: Bool { !hub.demo && hub.isStale }

    private var defaultKeeperPlace: KeeperPlace? {
        at ?? canonical.locations.first.map { KeeperPlace(hubId: hub.id, machineId: $0.machineID) }
    }

    var body: some View {
        let base = listView
            .safeAreaInset(edge: .bottom) { noticeBar }
            .animation(.snappy, value: board.shape)
            .environment(board)
            .endConfirmation($endingSession, hubs: hubs, board: board)
        Group {
            if embeddedMode {
                base
            } else {
                base
                    .navigationTitle(projectTitle(canonical.name))
                    .navigationBarTitleDisplayMode(.inline)
                    .toolbar { projectToolbar }
            }
        }
            .onAppear {
                model.onMerged = { targetId in
                    activeProjectId = targetId
                }
                if following == nil {
                    following = LedgerModel.Following(model)
                }
            }
            .onChange(of: model.mergedNotice) { _, notice in
                guard let notice else { return }
                board.done(notice)
                model.mergedNotice = nil
            }
            .onChange(of: model.notes.map(\.id), initial: true) { _, ids in
                noteOrder.update(ids)
            }
            .sheet(isPresented: $renameOpen) {
                RenameProjectSheet(currentName: canonical.name) { newName in
                    let err = await hubs.renameProject(hub.id, projectId: activeProjectId, name: newName)
                    if err == nil { board.done("项目已改名为 \(newName)") }
                    return err
                }
            }
            .sheet(isPresented: $mergeOpen) {
                MergeProjectSheet(source: canonical, targets: otherProjects) { target in
                    let err = await hubs.mergeProjects(hub.id, sourceId: activeProjectId, targetId: target.id)
                    if err == nil {
                        activeProjectId = target.id
                        await model.switchProject(to: target.id)
                        board.done("已合并到 \(target.name)")
                    }
                    return err
                }
            }
            .sheet(item: $editorState) { initial in
                NoteEditorSheet(
                    initial: initial,
                    projectId: activeProjectId,
                    model: model,
                    onSaved: { saved in
                        board.done(initial.isCreating ? "已新增沉淀" : "已保存沉淀")
                        expandedNotes.insert(saved.id)
                    }
                )
            }
            .confirmationDialog(
                deletingNote.map { "删除沉淀「\($0.title)」？" } ?? "",
                isPresented: Binding(get: { deletingNote != nil }, set: { if !$0 { deletingNote = nil } }),
                titleVisibility: .visible
            ) {
                if let note = deletingNote {
                    Button("删除", role: .destructive) {
                        deletingNote = nil
                        Task {
                            let res = await model.deleteNote(note)
                            if res.conflict {
                                board.fail("这条沉淀刚被别处改过，已刷新列表")
                            } else if let err = res.error {
                                board.fail("没删掉：\(err)")
                            } else {
                                board.done("已删除沉淀")
                            }
                        }
                    }
                }
                Button("取消", role: .cancel) { deletingNote = nil }
            } message: {
                Text("删除后不会再带进新会话的背景。")
            }
    }

    private var listView: some View {
        ScrollViewReader { proxy in
            List {
                if !embeddedMode {
                    Section {
                        headerView
                    }
                    .listRowBackground(Color.clear)
                    .listRowInsets(EdgeInsets(top: 4, leading: 0, bottom: 4, trailing: 0))
                }

                if offline {
                    Section {
                        offlineBanner
                    }
                    .listRowBackground(Color.clear)
                    .listRowInsets(EdgeInsets(top: 0, leading: 0, bottom: 0, trailing: 0))
                }

                Section {
                    tabBar
                }
                .listRowBackground(Color.clear)
                .listRowInsets(EdgeInsets(top: 0, leading: 0, bottom: 4, trailing: 0))

                if embeddedMode {
                    embeddedSessionSections()
                }
                if embeddedMode && embeddedChangesActive {
                    embeddedChangesSection()
                } else {
                    switch tab {
                    case .sessions:
                        sessionsContent
                    case .log:
                        logContent
                    case .notes:
                        notesContent
                    case .tasks:
                        tasksContent
                    }
                }
            }
            .listStyle(.insetGrouped)
            .listSectionSpacing(14)
            .holdsFleets(hold, hubs)
            .onScrollPhaseChange { _, phase in
                model.holdingLive = phase != .idle
            }
            .refreshable {
                await hubs.refresh()
                await model.fetchFirstPage()
                await model.fetchNotes()
            }
            .onChange(of: scrollToTaskId) { _, tid in
                guard let tid else { return }
                expandedTasks.insert(tid)
                if let t = projectTasks.first(where: { $0.id == tid }), isTaskFinished(t.state) {
                    showFinishedTasks = true
                }
                withAnimation(.smooth) { proxy.scrollTo("task-\(tid)", anchor: .center) }
                scrollToTaskId = nil
            }
        }
    }

    @ToolbarContentBuilder
    private var projectToolbar: some ToolbarContent {
        ToolbarItem(placement: .topBarTrailing) {
            Menu("项目操作", systemImage: "ellipsis.circle") {
                if hub.hasTeams && hub.canSteer {
                    Button("派活给 \(projectTitle(canonical.name)) Smith", systemImage: "bubble.left") {
                        actions.askKeeper(KeeperAsk(project: canonical.name, at: defaultKeeperPlace))
                    }
                } else if let new = actions.newSession, let seed = newSessionSeed(project) {
                    Button("在这个项目里新建会话", systemImage: "plus") { new(seed) }
                }
                let pinned = pins.contains(canonical.name)
                Button(pinned ? "取消置顶" : "置顶项目", systemImage: pinned ? "pin.slash" : "pin") {
                    withAnimation(.smooth) { pins.toggle(canonical.name) }
                }
                if hub.canManageProjects {
                    Button("改项目名", systemImage: "character.cursor.ibeam") { renameOpen = true }
                    if !otherProjects.isEmpty {
                        Section {
                            Button("合并到别的项目…", systemImage: "arrow.triangle.merge", role: .destructive) {
                                mergeOpen = true
                            }
                        }
                    }
                }
            }
            .accessibilityLabel("更多项目操作")
        }
    }

    @ViewBuilder
    private var noticeBar: some View {
        if let n = board.current {
            NoticeLine(kind: n.kind, text: n.text, action: n.action)
                .font(.footnote)
                .noticeSurface()
                .contentShape(.rect)
                .onTapGesture { if n.kind != .progress { board.clear() } }
                .padding(.horizontal, 16).padding(.bottom, 8)
                .transition(.blurReplace)
                .id(n.id)
        }
    }

    // MARK: - Header & Switcher

    private var headerView: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack(spacing: 12) {
                ProjectFace(project: project, size: 42)
                VStack(alignment: .leading, spacing: 2) {
                    Text(projectTitle(canonical.name))
                        .font(.title3.weight(.semibold))
                        .lineLimit(2)
                    if !project.machines.isEmpty {
                        Text(project.machines.joined(separator: " · "))
                            .font(.subheadline)
                            .foregroundStyle(.secondary)
                            .lineLimit(2)
                    }
                }
                Spacer(minLength: 0)
            }

            if !canonical.locations.isEmpty {
                let shown = showAllLocations ? canonical.locations : Array(canonical.locations.prefix(2))
                VStack(alignment: .leading, spacing: 4) {
                    ForEach(Array(shown.enumerated()), id: \.offset) { _, loc in
                        let line = locationLine(loc)
                        HStack(spacing: 6) {
                            Text(line)
                                .font(.caption.monospaced())
                                .foregroundStyle(.secondary)
                                .textSelection(.enabled)
                                .lineLimit(2)
                            Spacer(minLength: 4)
                            Button {
                                UIPasteboard.general.string = loc.dir
                                board.done("已复制路径")
                            } label: {
                                Image(systemName: "doc.on.doc")
                                    .font(.caption)
                                    .foregroundStyle(.tertiary)
                                    .frame(minWidth: 32, minHeight: 32)
                                    .contentShape(.rect)
                            }
                            .buttonStyle(.plain)
                            .accessibilityLabel("复制路径 \(loc.dir)")
                        }
                    }
                    if canonical.locations.count > 2 {
                        Button {
                            withAnimation(.snappy) { showAllLocations.toggle() }
                        } label: {
                            Text(showAllLocations ? "收起位置" : "还有 \(canonical.locations.count - 2) 处")
                                .font(.caption)
                                .foregroundStyle(.secondary)
                        }
                        .buttonStyle(.plain)
                    }
                }
            }
        }
        .padding(.horizontal, 4)
    }

    private func locationLine(_ loc: Bonfire_V1_ProjectLocation) -> String {
        let machine = fleet.machines[loc.machineID]?.name.trimmingCharacters(in: .whitespaces)
        let host = (machine?.isEmpty == false ? machine! : loc.machineID)
        let nonLocalEnv = !loc.envID.isEmpty && loc.envID != "native" && loc.envID != "runtime"
        if nonLocalEnv {
            return "\(host) · \(loc.envID) · \(loc.dir)"
        }
        return "\(host) · \(loc.dir)"
    }

    private var offlineBanner: some View {
        let cachedAt = model.lastSyncedAt ?? hub.heardAt
        let suffix = cachedAt.map { "（缓存于 \(ledgerTimestamp(Int64($0.timeIntervalSince1970 * 1000)))）" } ?? ""
        return NoticeLine(kind: .warning, text: "连不上 Firelink，显示的是缓存\(suffix)",
                          action: NoticeAction(label: "重新连接") {
                              hub.link.start()
                              hub.link.kick()
                          })
            .font(.footnote)
            .noticeSurface()
    }

    private enum EmbeddedInspectorSegment: String, Hashable, CaseIterable {
        case log, notes, tasks, changes

        var label: String {
            switch self {
            case .log: "流水"
            case .notes: "沉淀"
            case .tasks: "任务"
            case .changes: "改动"
            }
        }
    }

    private var embeddedSegmentBinding: Binding<EmbeddedInspectorSegment> {
        Binding(
            get: {
                if embeddedChangesActive { return .changes }
                switch tab {
                case .log: return .log
                case .notes: return .notes
                case .tasks, .sessions: return .tasks
                }
            },
            set: { next in
                switch next {
                case .changes:
                    embeddedChangesActive = true
                case .log:
                    embeddedChangesActive = false
                    tab = .log
                case .notes:
                    embeddedChangesActive = false
                    tab = .notes
                case .tasks:
                    embeddedChangesActive = false
                    tab = .tasks
                }
            }
        )
    }

    @ViewBuilder
    private var tabBar: some View {
        if embeddedMode {
            let options: [EmbeddedInspectorSegment] = embeddedHasChanges
                ? [.log, .notes, .tasks, .changes]
                : [.log, .notes, .tasks]
            if typeSize.isAccessibilitySize {
                ScrollView(.horizontal) {
                    HStack(spacing: 8) {
                        ForEach(options, id: \.self) { seg in
                            let selected = embeddedSegmentBinding.wrappedValue == seg
                            Button {
                                withAnimation(.snappy) { embeddedSegmentBinding.wrappedValue = seg }
                            } label: {
                                Text(seg.label)
                                    .font(.subheadline.weight(selected ? .semibold : .regular))
                                    .fixedSize()
                                    .padding(.horizontal, 14)
                                    .padding(.vertical, 8)
                                    .foregroundStyle(selected ? Color.primary : Color.secondary)
                                    .background(
                                        selected ? Color(uiColor: .secondarySystemGroupedBackground) : Color.clear,
                                        in: .capsule
                                    )
                                    .overlay {
                                        Capsule().stroke(Color(uiColor: .separator).opacity(selected ? 0.5 : 0.25), lineWidth: 0.75)
                                    }
                            }
                            .buttonStyle(.plain)
                            .accessibilityAddTraits(selected ? .isSelected : [])
                        }
                    }
                    .padding(.vertical, 2)
                }
                .scrollIndicators(.hidden)
            } else {
                Picker("检视分区", selection: embeddedSegmentBinding) {
                    ForEach(options, id: \.self) { seg in
                        Text(seg.label).tag(seg)
                    }
                }
                .pickerStyle(.segmented)
            }
        } else if typeSize.isAccessibilitySize {
            // Horizontally scrollable pill bar at accessibility sizes so words never wrap or clip (ui-guidelines 1.7, 3.5).
            ScrollView(.horizontal) {
                HStack(spacing: 8) {
                    ForEach(ProjectTab.allCases, id: \.self) { t in
                        let selected = tab == t
                        Button {
                            withAnimation(.snappy) { tab = t }
                        } label: {
                            Text(t.label)
                                .font(.subheadline.weight(selected ? .semibold : .regular))
                                .fixedSize()
                                .padding(.horizontal, 14)
                                .padding(.vertical, 8)
                                .foregroundStyle(selected ? Color.primary : Color.secondary)
                                .background(
                                    selected ? Color(uiColor: .secondarySystemGroupedBackground) : Color.clear,
                                    in: .capsule
                                )
                                .overlay {
                                    Capsule().stroke(Color(uiColor: .separator).opacity(selected ? 0.5 : 0.25), lineWidth: 0.75)
                                }
                        }
                        .buttonStyle(.plain)
                        .accessibilityAddTraits(selected ? .isSelected : [])
                    }
                }
                .padding(.vertical, 2)
            }
            .scrollIndicators(.hidden)
        } else {
            Picker("项目分区", selection: $tab) {
                ForEach(ProjectTab.allCases, id: \.self) { t in
                    Text(t.label).tag(t)
                }
            }
            .pickerStyle(.segmented)
        }
    }

    // MARK: - Tab 1: 会话 (preserves §11.4 layout)

    @ViewBuilder
    private var sessionsContent: some View {
        let home = HomeSections(project.sessions)
        let parts = ProjectParts(project)
        let keepers = KeeperTargets.keepers(project.sessions, at: at)

        if !keepers.isEmpty {
            Section {
                ForEach(keepers) { k in
                    HStack(spacing: 8) {
                        Button { nav.open(.session(hub: k.hubId, key: k.session.ref.key)) } label: {
                            VStack(alignment: .leading, spacing: 2) {
                                Text(HNames.keeper(project.name)).font(.headline)
                                Text(k.nowLine).font(.subheadline).foregroundStyle(.secondary).lineLimit(2)
                            }
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .contentShape(.rect)
                        }
                        .buttonStyle(.plain)
                        if hub.canSteer {
                            Button("派活") {
                                actions.askKeeper(KeeperAsk(project: canonical.name, at: KeeperPlace(k)))
                            }
                            .buttonStyle(.bordered)
                            .controlSize(.small)
                        }
                    }
                }
            } header: {
                Text("Smith").textCase(nil)
            }
        }

        if !parts.leaders.isEmpty {
            Section {
                ForEach(parts.leaders) { l in
                    let workers = home.workers(of: l)
                    let open = teams.contains(l.id)
                    VStack(alignment: .leading, spacing: 6) {
                        Button { nav.open(.session(hub: l.hubId, key: l.session.ref.key)) } label: {
                            SessionRow(item: l, showProject: false, showMachine: project.machines.count > 1)
                        }
                        .buttonStyle(.plain)
                        .sessionActions(l, hubs: hubs, board: board, onEnd: { endingSession = $0 })
                        if !workers.isEmpty {
                            FoldRow(text: "\(workers.count) 个 Worker", open: open, inset: true) {
                                teams.formSymmetricDifference([l.id])
                            }
                            if open {
                                ForEach(workers) { w in
                                    Button { nav.open(.session(hub: w.hubId, key: w.session.ref.key)) } label: {
                                        SessionRow(item: w, showProject: false, showMachine: false)
                                            .padding(.leading, 16)
                                    }
                                    .buttonStyle(.plain)
                                    .sessionActions(w, hubs: hubs, board: board, onEnd: { endingSession = $0 })
                                }
                            }
                        }
                    }
                }
            } header: {
                Text("在跑的 Leader").textCase(nil)
            }
        }

        let soloSessions = parts.solo.flatMap(\.sessions)
        if !soloSessions.isEmpty {
            Section {
                ForEach(soloSessions) { s in
                    Button { nav.open(.session(hub: s.hubId, key: s.session.ref.key)) } label: {
                        SessionRow(item: s, showProject: false, showMachine: project.machines.count > 1)
                    }
                    .buttonStyle(.plain)
                    .sessionActions(s, hubs: hubs, board: board, onEnd: { endingSession = $0 })
                }
            } header: {
                Text("独行").textCase(nil)
            }
        }

        if !parts.finished.isEmpty {
            Section {
                FoldRow(text: "已完成 \(parts.finished.count) 个", open: showEndedSessions) {
                    showEndedSessions.toggle()
                }
                if showEndedSessions {
                    ForEach(parts.finished) { s in
                        Button { nav.open(.session(hub: s.hubId, key: s.session.ref.key)) } label: {
                            SessionRow(item: s, showProject: false, showMachine: project.machines.count > 1)
                        }
                        .buttonStyle(.plain)
                    }
                }
            }
        }

        if keepers.isEmpty && parts.leaders.isEmpty && parts.solo.isEmpty && parts.finished.isEmpty {
            Section {
                ContentUnavailableView {
                    Label("还没有会话", systemImage: "bubble.left.and.text.bubble.right")
                } description: {
                    Text("给 \(projectTitle(canonical.name)) Smith 派活，或在这里新建一个会话。")
                } actions: {
                    if hub.hasTeams && hub.canSteer {
                        Button("派活给 \(projectTitle(canonical.name)) Smith") {
                            actions.askKeeper(KeeperAsk(project: canonical.name, at: defaultKeeperPlace))
                        }
                        .buttonStyle(.bordered)
                    } else if let new = actions.newSession, let seed = newSessionSeed(project) {
                        Button("新建会话") { new(seed) }
                            .buttonStyle(.bordered)
                    }
                }
            }
            .listRowBackground(Color.clear)
        }
    }

    // MARK: - Tab 2: 流水 (`LedgerEntry`)

    @ViewBuilder
    private var logContent: some View {
        if hub.canWriteLedger {
            Section {
                VStack(alignment: .leading, spacing: 6) {
                    HStack(alignment: .bottom, spacing: 8) {
                        // Never disable input while sending (ui-guidelines 8.6); IME-safe (3.6).
                        TextField("记一条流水…", text: $entryDraft, axis: .vertical)
                            .lineLimit(1...4)
                            .textFieldStyle(.plain)
                            .padding(.vertical, 6)

                        Button {
                            sendEntry()
                        } label: {
                            ZStack {
                                if sendingEntry {
                                    ProgressView().controlSize(.small)
                                } else {
                                    Image(systemName: "arrow.up")
                                        .font(.subheadline.weight(.semibold))
                                }
                            }
                            .frame(width: 34, height: 34)
                            .background(Color(uiColor: .tertiarySystemFill), in: .circle)
                            .foregroundStyle(canSendEntry ? Color.primary : Color.secondary)
                        }
                        .buttonStyle(.plain)
                        .disabled(!canSendEntry || sendingEntry)
                        .accessibilityLabel("记一条流水")
                    }

                    if entryDraft.count > 450 {
                        Text("\(entryDraft.count)/500")
                            .font(.caption.monospacedDigit())
                            .foregroundStyle(entryDraft.count > 500 ? Color.danger : .secondary)
                    }

                    if let entryError {
                        NoticeLine(kind: .error, text: entryError)
                            .font(.caption)
                    }
                }
            }
        }

        if let err = model.entriesError, model.entries.isEmpty {
            Section {
                NoticeLine(kind: .error, text: err, action: NoticeAction(label: "重试") {
                    Task { await model.fetchFirstPage() }
                })
                .font(.footnote)
                .frame(minHeight: 88, alignment: .center)
            }
        } else if model.loadingEntries && !model.state.loadedEntries {
            Section {
                HStack {
                    Spacer()
                    ProgressView()
                    Spacer()
                }
                .padding(.vertical, 24)
            }
            .listRowBackground(Color.clear)
        } else if model.entries.isEmpty {
            Section {
                ContentUnavailableView {
                    Label("还没有流水", systemImage: "list.bullet.rectangle")
                } description: {
                    Text("会话做完一轮、任务有进展、主干有提交，或者你在这里记一条，都会出现在这里。")
                }
            }
            .listRowBackground(Color.clear)
        } else {
            Section {
                if let err = model.entriesError {
                    NoticeLine(kind: .error, text: err, action: NoticeAction(label: "重试") {
                        Task { await model.fetchFirstPage() }
                    })
                    .font(.caption)
                }
                ForEach(model.entries, id: \.id) { entry in
                    ledgerEntryRow(entry)
                }
                if model.moreBefore {
                    Button {
                        Task { await model.loadEarlier() }
                    } label: {
                        ZStack {
                            Text("加载更早的流水")
                                .opacity(model.loadingEarlier ? 0 : 1)
                            if model.loadingEarlier {
                                ProgressView().controlSize(.small)
                            }
                        }
                        .font(.subheadline)
                        .foregroundStyle(.secondary)
                        .frame(maxWidth: .infinity, minHeight: 36)
                        .contentShape(.rect)
                    }
                    .buttonStyle(.plain)
                    .disabled(model.loadingEarlier)
                    .accessibilityLabel("加载更早的流水")
                }
            }
        }
    }

    private var canSendEntry: Bool {
        !offline && !entryDraft.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty && entryDraft.count <= 500
    }

    private func sendEntry() {
        let text = entryDraft.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !text.isEmpty, text.count <= 500, !sendingEntry else { return }
        sendingEntry = true
        entryError = nil
        Task {
            let err = await model.addEntry(text)
            sendingEntry = false
            if let err {
                entryError = err
            } else {
                entryDraft = ""
                hideKeyboard()
            }
        }
    }

    private func ledgerEntryRow(_ entry: LedgerEntry) -> some View {
        let expanded = expandedEntries.contains(entry.id)
        let stacked = RowShape(typeSize) == .stacked
        let timeText = ledgerTimestamp(entry.atMs)
        return VStack(alignment: .leading, spacing: 6) {
            if stacked {
                VStack(alignment: .leading, spacing: 2) {
                    Tag(ledgerSourceLabel(entry.source))
                    if !timeText.isEmpty {
                        Text(timeText)
                            .font(.caption.monospacedDigit())
                            .foregroundStyle(.secondary)
                    }
                }
            } else {
                HStack(spacing: 6) {
                    Tag(ledgerSourceLabel(entry.source))
                    Spacer(minLength: 4)
                    if !timeText.isEmpty {
                        Text(timeText)
                            .font(.caption.monospacedDigit())
                            .foregroundStyle(.secondary)
                            .fixedSize()
                    }
                }
            }

            Text(entry.text)
                .font(.subheadline)
                .lineLimit(expanded ? nil : 3)
                .textSelection(.enabled)
                .frame(maxWidth: .infinity, alignment: .leading)
                .contentShape(.rect)
                .onTapGesture {
                    withAnimation(.snappy) { expandedEntries.formSymmetricDifference([entry.id]) }
                }

            ledgerEntryRefView(entry)
        }
        .padding(.vertical, 2)
    }

    @ViewBuilder
    private func ledgerEntryRefView(_ entry: LedgerEntry) -> some View {
        let ref = entry.ref.trimmingCharacters(in: .whitespacesAndNewlines)
        if !ref.isEmpty {
            switch entry.source {
            case .session:
                if let s = fleet.sessions[ref] {
                    Button {
                        if let openEmbedded = embeddedOnOpenSession {
                            openEmbedded(ref)
                        } else {
                            nav.open(.session(hub: hub.id, key: ref))
                        }
                    } label: {
                        HStack(spacing: 4) {
                            Image(systemName: "bubble.left.and.text.bubble.right")
                            Text(sessionTitle(s, project: canonical.name)).lineLimit(1)
                            Image(systemName: "chevron.right").font(.caption2.weight(.semibold))
                        }
                        .font(.caption)
                        .foregroundStyle(.secondary)
                    }
                    .buttonStyle(.plain)
                } else {
                    Text(ref)
                        .font(.caption.monospaced())
                        .foregroundStyle(.tertiary)
                        .lineLimit(1)
                }
            case .task:
                if let t = fleet.tasks[ref] {
                    Button {
                        withAnimation(.snappy) { tab = .tasks }
                        scrollToTaskId = t.id
                    } label: {
                        HStack(spacing: 4) {
                            Image(systemName: "checklist")
                            Text(t.goal.isEmpty ? ref : t.goal).lineLimit(1)
                            Image(systemName: "chevron.right").font(.caption2.weight(.semibold))
                        }
                        .font(.caption)
                        .foregroundStyle(.secondary)
                    }
                    .buttonStyle(.plain)
                } else {
                    Text(ref)
                        .font(.caption.monospaced())
                        .foregroundStyle(.tertiary)
                        .lineLimit(1)
                }
            case .user:
                // Manual entries have empty ref; Fire Keeper handoff internal ids are never exposed (docs/layout.md §12.7).
                EmptyView()
            case .git:
                HStack(spacing: 5) {
                    Image(systemName: "point.3.connected.trianglepath.dotted")
                    Text(shortGitHash(ref))
                        .font(.caption.monospaced())
                        .textSelection(.enabled)
                }
                .font(.caption)
                .foregroundStyle(.secondary)
                .contextMenu {
                    Button("复制提交号", systemImage: "doc.on.doc") {
                        UIPasteboard.general.string = ref
                        board.done("已复制提交号")
                    }
                }
            case .plugin:
                Text(ref)
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    .lineLimit(1)
            default:
                EmptyView()
            }
        }
    }

    // MARK: - Tab 3: 沉淀 (`LedgerNote`)

    @ViewBuilder
    private var notesContent: some View {
        let groups = LedgerNoteGroup.group(model.notes, steadyOrder: confirmingNoteIds.isEmpty && justConfirmedNoteIds.isEmpty ? [:] : noteOrder.places)
        let unreviewed = model.unreviewedNoteCount

        if unreviewed > 0 || hub.canWriteLedger {
            Section {
                if RowShape(typeSize) == .stacked {
                    VStack(alignment: .leading, spacing: 8) {
                        if unreviewed > 0 {
                            Text("\(unreviewed) 条沉淀待确认")
                                .font(.subheadline)
                                .foregroundStyle(.secondary)
                        }
                        if hub.canWriteLedger {
                            Button {
                                editorState = .create()
                            } label: {
                                HStack(spacing: 6) {
                                    Image(systemName: "plus")
                                    Text("新增沉淀")
                                }
                            }
                            .buttonStyle(.bordered)
                            .controlSize(.small)
                            .disabled(offline)
                        }
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                } else {
                    HStack(spacing: 10) {
                        if unreviewed > 0 {
                            // Neutral secondary summary, never a red dot (ui-guidelines 4.3).
                            Text("\(unreviewed) 条沉淀待确认")
                                .font(.subheadline)
                                .foregroundStyle(.secondary)
                        }
                        Spacer(minLength: 0)
                        if hub.canWriteLedger {
                            Button {
                                editorState = .create()
                            } label: {
                                HStack(spacing: 6) {
                                    Image(systemName: "plus")
                                    Text("新增沉淀")
                                }
                            }
                            .buttonStyle(.bordered)
                            .controlSize(.small)
                            .disabled(offline)
                        }
                    }
                }
            }
            .listRowBackground(Color.clear)
            .listRowInsets(EdgeInsets(top: 0, leading: 4, bottom: 0, trailing: 4))
        }

        if let err = model.notesError, model.notes.isEmpty {
            Section {
                NoticeLine(kind: .error, text: err, action: NoticeAction(label: "重试") {
                    Task { await model.fetchNotes() }
                })
                .font(.footnote)
                .frame(minHeight: 88, alignment: .center)
            }
        } else if model.loadingNotes && !model.state.loadedNotes {
            Section {
                HStack {
                    Spacer()
                    ProgressView()
                    Spacer()
                }
                .padding(.vertical, 24)
            }
            .listRowBackground(Color.clear)
        } else if groups.isEmpty {
            Section {
                ContentUnavailableView {
                    Label("还没有沉淀", systemImage: "book.closed")
                } description: {
                    Text("Smith 会在任务结束后整理进来，你也可以自己记。")
                } actions: {
                    if hub.canWriteLedger {
                        Button("新增沉淀") { editorState = .create() }
                            .buttonStyle(.bordered)
                            .disabled(offline)
                    }
                }
            }
            .listRowBackground(Color.clear)
        } else {
            ForEach(groups) { group in
                Section {
                    ForEach(group.notes, id: \.id) { note in
                        noteRow(note)
                            .swipeActions(edge: .trailing, allowsFullSwipe: false) {
                                if hub.canWriteLedger && !offline {
                                    Button("删除", role: .destructive) { deletingNote = note }
                                }
                            }
                    }
                } header: {
                    Text(group.title)
                        .font(.footnote)
                        .foregroundStyle(.secondary)
                        .textCase(nil)
                }
            }
        }
    }

    private func noteRow(_ note: LedgerNote) -> some View {
        let expanded = expandedNotes.contains(note.id)
        let confirming = confirmingNoteIds.contains(note.id)
        let confirmed = justConfirmedNoteIds.contains(note.id)
        let stacked = RowShape(typeSize) == .stacked
        let timeText = ledgerTimestamp(note.updatedAtMs)

        return VStack(alignment: .leading, spacing: 6) {
            HStack(alignment: .top, spacing: 8) {
                VStack(alignment: .leading, spacing: 3) {
                    if stacked {
                        Text(note.title)
                            .font(.subheadline.weight(.semibold))
                            .lineLimit(expanded ? nil : 3)
                        HStack(spacing: 6) {
                            if !note.reviewed && !confirmed {
                                Tag("待确认")
                            }
                            if !timeText.isEmpty {
                                Text(timeText)
                                    .font(.caption.monospacedDigit())
                                    .foregroundStyle(.secondary)
                            }
                        }
                    } else {
                        HStack(alignment: .firstTextBaseline, spacing: 6) {
                            Text(note.title)
                                .font(.subheadline.weight(.semibold))
                                .lineLimit(expanded ? nil : 2)
                            if !note.reviewed && !confirmed {
                                Tag("待确认")
                            }
                            Spacer(minLength: 4)
                            if !timeText.isEmpty {
                                Text(timeText)
                                    .font(.caption.monospacedDigit())
                                    .foregroundStyle(.secondary)
                                    .fixedSize()
                            }
                        }
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)

                if hub.canWriteLedger {
                    // Single trailing menu icon per row (ui-guidelines 1.1, 1.4).
                    Menu {
                        Button("编辑", systemImage: "pencil") { editorState = .edit(note) }
                        if !note.reviewed {
                            Button("确认", systemImage: "checkmark") { confirm(note) }
                        }
                        Section {
                            Button("删除", systemImage: "trash", role: .destructive) { deletingNote = note }
                        }
                    } label: {
                        Image(systemName: "ellipsis")
                            .font(.subheadline)
                            .foregroundStyle(.secondary)
                            .frame(minWidth: 32, minHeight: 32)
                            .contentShape(.rect)
                    }
                    .disabled(offline)
                    .accessibilityLabel("更多沉淀操作：\(note.title)")
                }
            }

            if !note.body.isEmpty {
                Text(note.body)
                    .font(.subheadline)
                    .foregroundStyle(.secondary)
                    .lineLimit(expanded ? nil : 3)
                    .textSelection(.enabled)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .contentShape(.rect)
                    .onTapGesture {
                        withAnimation(.snappy) { expandedNotes.formSymmetricDifference([note.id]) }
                    }
            }

            // Quiet secondary "确认" button in the card footer for unreviewed notes (ui-guidelines 1.1, 1.4, 1.6, 1.8, 1.12, 10.2).
            if hub.canWriteLedger && (!note.reviewed || confirmed) {
                HStack {
                    Button {
                        confirm(note)
                    } label: {
                        ZStack {
                            HStack(spacing: 4) {
                                if confirmed {
                                    Image(systemName: "checkmark")
                                    Text("已确认")
                                } else {
                                    Text("确认")
                                }
                            }
                            .opacity(confirming ? 0 : 1)
                            if confirming {
                                ProgressView().controlSize(.small)
                            }
                        }
                        .font(.subheadline.weight(.medium))
                        .frame(minWidth: 68)
                    }
                    .buttonStyle(.bordered)
                    .controlSize(.small)
                    .disabled(offline || confirming || confirmed)
                    .accessibilityLabel("确认沉淀「\(note.title)」")
                    Spacer(minLength: 0)
                }
                .padding(.top, 2)
            }
        }
        .padding(.vertical, 2)
        .contentShape(.rect)
        .onTapGesture {
            withAnimation(.snappy) { expandedNotes.formSymmetricDifference([note.id]) }
        }
    }

    private func confirm(_ note: LedgerNote) {
        guard !confirmingNoteIds.contains(note.id) else { return }
        confirmingNoteIds.insert(note.id)
        Task {
            let res = await model.confirmNote(note)
            confirmingNoteIds.remove(note.id)
            if res.conflict {
                board.fail("这条沉淀刚被别处改过，已刷新")
            } else if let err = res.error {
                board.fail("没确认成：\(err)")
            } else {
                justConfirmedNoteIds.insert(note.id)
                AccessibilityNotification.Announcement("已确认").post()
                try? await Task.sleep(for: .milliseconds(900))
                withAnimation(.smooth) {
                    _ = justConfirmedNoteIds.remove(note.id)
                }
            }
        }
    }

    // MARK: - Tab 4: 任务 (`HubTask`)

    @ViewBuilder
    private var tasksContent: some View {
        let split = LedgerTaskGroups.split(projectTasks)

        if split.active.isEmpty && split.finished.isEmpty {
            Section {
                ContentUnavailableView {
                    Label("还没有任务", systemImage: "checklist")
                } description: {
                    Text("给 \(projectTitle(canonical.name)) Smith 派活时，它开的每个 Leader 都会在这里记成一个任务。")
                } actions: {
                    if hub.hasTeams && hub.canSteer {
                        Button("派活给 \(projectTitle(canonical.name)) Smith") {
                            actions.askKeeper(KeeperAsk(project: canonical.name, at: defaultKeeperPlace))
                        }
                        .buttonStyle(.bordered)
                    }
                }
            }
            .listRowBackground(Color.clear)
        } else {
            if !split.active.isEmpty {
                Section {
                    ForEach(split.active, id: \.id) { task in
                        taskHeaderRow(task)
                            .id("task-\(task.id)")
                        if expandedTasks.contains(task.id) {
                            taskDetail(task, leader: fleet.sessions[task.leaderSessionID])
                                .id("task-detail-\(task.id)")
                        }
                    }
                }
            }

            if !split.finished.isEmpty {
                Section {
                    FoldRow(text: "已完成 \(split.finished.count) 个", open: showFinishedTasks) {
                        showFinishedTasks.toggle()
                    }
                    if showFinishedTasks {
                        ForEach(split.finished, id: \.id) { task in
                            taskHeaderRow(task)
                                .id("task-\(task.id)")
                            if expandedTasks.contains(task.id) {
                                taskDetail(task, leader: fleet.sessions[task.leaderSessionID])
                                    .id("task-detail-\(task.id)")
                            }
                        }
                    }
                }
            }
        }
    }

    private func taskHeaderRow(_ task: HubTask) -> some View {
        let expanded = expandedTasks.contains(task.id)
        let stacked = RowShape(typeSize) == .stacked
        let timeText = ledgerTimestamp(task.updatedAtMs)
        let leader = fleet.sessions[task.leaderSessionID]
        let leaderAsking = leader.map { s in
            let hs = HubSession(hubId: hub.id, session: s, stale: hub.isStale)
            return asksUser(hs)
        } ?? false
        let summary = LedgerTaskGroups.summaryLine(task)

        return Button {
            withAnimation(.snappy) { expandedTasks.formSymmetricDifference([task.id]) }
        } label: {
            VStack(alignment: .leading, spacing: 4) {
                if stacked {
                    taskStateBadge(task.state, leaderAsking: leaderAsking)
                    Text(task.goal)
                        .font(.subheadline.weight(.semibold))
                        .foregroundStyle(.primary)
                        .lineLimit(expanded ? nil : 3)
                        .multilineTextAlignment(.leading)
                    if !timeText.isEmpty {
                        Text(timeText)
                            .font(.caption.monospacedDigit())
                            .foregroundStyle(.secondary)
                    }
                } else {
                    HStack(alignment: .firstTextBaseline, spacing: 6) {
                        taskStateBadge(task.state, leaderAsking: leaderAsking)
                        Spacer(minLength: 4)
                        if !timeText.isEmpty {
                            Text(timeText)
                                .font(.caption.monospacedDigit())
                                .foregroundStyle(.secondary)
                                .fixedSize()
                        }
                        Image(systemName: "chevron.right")
                            .font(.caption2.weight(.semibold))
                            .foregroundStyle(.tertiary)
                            .rotationEffect(.degrees(expanded ? 90 : 0))
                    }
                    Text(task.goal)
                        .font(.subheadline.weight(.semibold))
                        .foregroundStyle(.primary)
                        .lineLimit(expanded ? nil : 2)
                        .multilineTextAlignment(.leading)
                }

                if let summary {
                    Text(summary)
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(.vertical, 2)
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
    }

    @ViewBuilder
    private func taskStateBadge(_ state: Bonfire_V1_TaskState, leaderAsking: Bool) -> some View {
        switch state {
        case .planning:
            Text(taskStateLabel(state))
                .font(.caption.weight(.medium))
                .foregroundStyle(.secondary)
        case .working:
            HStack(spacing: 5) {
                Circle().fill(StateTone.working.dot).frame(width: 7, height: 7)
                Text(taskStateLabel(state))
            }
            .font(.caption.weight(.medium))
            .foregroundStyle(.secondary)
        case .waiting:
            HStack(spacing: 5) {
                if leaderAsking {
                    HAskDot(size: 7)
                }
                Text(taskStateLabel(state))
            }
            .font(.caption.weight(.medium))
            .foregroundStyle(leaderAsking ? StateTone.needsYou.text : .secondary)
        case .review:
            // Neutral tag, never a red dot (ui-guidelines 4.3).
            Tag(taskStateLabel(state))
        case .done:
            HStack(spacing: 4) {
                Image(systemName: "checkmark")
                Text(taskStateLabel(state))
            }
            .font(.caption.weight(.medium))
            .foregroundStyle(.secondary)
        case .failed:
            // Danger triangle, never a red dot (ui-guidelines 5.10).
            HStack(spacing: 4) {
                Image(systemName: "exclamationmark.triangle.fill")
                Text(taskStateLabel(state))
            }
            .font(.caption.weight(.medium))
            .foregroundStyle(Color.danger)
        default:
            Text(taskStateLabel(state))
                .font(.caption)
                .foregroundStyle(.secondary)
        }
    }

    @ViewBuilder
    private func taskDetail(_ task: HubTask, leader: SessionSummary?) -> some View {
        VStack(alignment: .leading, spacing: 10) {
            // 1. Leader link
            if !task.leaderSessionID.isEmpty {
                if let leader {
                    Button {
                        if let openEmbedded = embeddedOnOpenSession {
                            openEmbedded(task.leaderSessionID)
                        } else {
                            nav.open(.session(hub: hub.id, key: task.leaderSessionID))
                        }
                    } label: {
                        HStack(spacing: 6) {
                            Text("Leader：\(sessionTitle(leader, project: canonical.name))")
                                .font(.subheadline)
                                .foregroundStyle(.primary)
                                .lineLimit(2)
                            Spacer(minLength: 4)
                            Image(systemName: "chevron.right")
                                .font(.caption.weight(.semibold))
                                .foregroundStyle(.tertiary)
                        }
                        .contentShape(.rect)
                    }
                    .buttonStyle(.plain)
                } else {
                    Text("Leader：\(task.leaderSessionID)")
                        .font(.caption.monospaced())
                        .foregroundStyle(.secondary)
                        .lineLimit(2)
                }
            }

            // 2. Directory if different from primary project location
            let primaryDir = canonical.locations.first?.dir ?? ""
            if !task.dir.isEmpty && task.dir != primaryDir {
                HStack(spacing: 6) {
                    Text(task.dir)
                        .font(.caption.monospaced())
                        .foregroundStyle(.secondary)
                        .textSelection(.enabled)
                    Spacer(minLength: 4)
                    Button {
                        UIPasteboard.general.string = task.dir
                        board.done("已复制路径")
                    } label: {
                        Image(systemName: "doc.on.doc")
                            .font(.caption)
                            .foregroundStyle(.tertiary)
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel("复制任务目录")
                }
            }

            // 3. Acceptance criteria & tools
            if task.hasAcceptance {
                if !task.acceptance.criteria.isEmpty {
                    VStack(alignment: .leading, spacing: 6) {
                        Text("验收标准")
                            .font(.caption.weight(.medium))
                            .foregroundStyle(.secondary)
                        ForEach(Array(task.acceptance.criteria.enumerated()), id: \.offset) { _, c in
                            HStack(alignment: .top, spacing: 7) {
                                Image(systemName: c.met ? "checkmark.circle.fill" : "circle")
                                    .font(.subheadline)
                                    .foregroundStyle(c.met ? Color.secondary : Color(uiColor: .tertiaryLabel))
                                    .accessibilityLabel(c.met ? "已满足" : "未满足")
                                Text(c.text)
                                    .font(.subheadline)
                                    .foregroundStyle(c.met ? .secondary : .primary)
                                    .frame(maxWidth: .infinity, alignment: .leading)
                            }
                        }
                    }
                }

                if !task.acceptance.tools.isEmpty {
                    Text("验证工具：\(task.acceptance.tools.joined(separator: "、"))")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }

                // 4. Evidence (reusing BlobImage / FileCard with leader's BlobSource, ui-guidelines 8.9)
                if !task.acceptance.evidence.isEmpty {
                    let source = BlobSource(link: hub.link, session: task.leaderSessionID)
                    let images = task.acceptance.evidence.filter { $0.hasBlob && $0.blob.isImage }.map(\.blob)
                    VStack(alignment: .leading, spacing: 8) {
                        Text("证据")
                            .font(.caption.weight(.medium))
                            .foregroundStyle(.secondary)
                        ForEach(Array(task.acceptance.evidence.enumerated()), id: \.offset) { _, ev in
                            VStack(alignment: .leading, spacing: 6) {
                                HStack(spacing: 6) {
                                    if !ev.kind.isEmpty {
                                        Tag(ev.kind)
                                    }
                                    if !ev.reviewed {
                                        // Neutral tag, read-only in L3, never a red dot (ui-guidelines 4.3).
                                        Tag("未看")
                                    }
                                    Spacer(minLength: 0)
                                }
                                if !ev.note.isEmpty {
                                    Text(ev.note)
                                        .font(.caption)
                                        .foregroundStyle(.secondary)
                                }
                                if ev.hasBlob {
                                    #if DEBUG
                                    if hub.demo && ev.blob.blobID.hasPrefix("demo-") {
                                        DemoEvidencePreview(attachment: ev.blob)
                                    } else if ev.blob.isImage {
                                        BlobImage(image: ev.blob, height: 140, set: images)
                                    } else {
                                        FileCard(file: ev.blob)
                                    }
                                    #else
                                    if ev.blob.isImage {
                                        BlobImage(image: ev.blob, height: 140, set: images)
                                    } else {
                                        FileCard(file: ev.blob)
                                    }
                                    #endif
                                }
                            }
                            .padding(10)
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .background(Color(uiColor: .secondarySystemGroupedBackground), in: .rect(cornerRadius: 12))
                        }
                    }
                    .environment(\.blobSource, source)
                    .environment(\.gallery) { images }
                }
            }
        }
        .fixedSize(horizontal: false, vertical: true)
        .padding(.vertical, 2)
    }
}

#if DEBUG
/// Lightweight local preview for synthetic demo evidence blobs (never fetches network).
private struct DemoEvidencePreview: View {
    let attachment: Attachment

    var body: some View {
        HStack(spacing: 10) {
            Image(systemName: attachment.isImage ? "photo" : fileSymbol(attachment.mime))
                .font(.title3)
                .foregroundStyle(.secondary)
                .frame(width: 28)
            VStack(alignment: .leading, spacing: 2) {
                Text(attachment.name.isEmpty ? "证据文件" : attachment.name)
                    .font(.subheadline)
                    .lineLimit(1)
                    .truncationMode(.middle)
                Text(byteSize(attachment.size))
                    .font(.caption)
                    .foregroundStyle(.secondary)
            }
            Spacer(minLength: 0)
        }
        .padding(.horizontal, 12)
        .padding(.vertical, 9)
        .background(Color(uiColor: .tertiarySystemGroupedBackground), in: .rect(cornerRadius: 12))
    }
}
#endif

// MARK: - NoteEditorSheet (create, edit, and conflict recovery, ui-guidelines 5.12)

extension NoteEditorState: Identifiable {
    var id: String { noteId.isEmpty ? "new" : noteId }
}

private struct NoteEditorSheet: View {
    let projectId: String
    let model: LedgerModel
    let onSaved: (LedgerNote) -> Void

    @Environment(\.dismiss) private var dismiss
    @State private var state: NoteEditorState
    @State private var saving = false

    init(initial: NoteEditorState, projectId: String, model: LedgerModel, onSaved: @escaping (LedgerNote) -> Void) {
        self.projectId = projectId
        self.model = model
        self.onSaved = onSaved
        _state = State(initialValue: initial)
    }

    var body: some View {
        NavigationStack {
            Form {
                if state.conflictDeleted {
                    Section {
                        NoticeLine(kind: .warning, text: "这条沉淀已被删除，你可以另存为新沉淀或关闭。")
                            .font(.footnote)
                        Button("另存为新沉淀") {
                            state.prepareSaveAsNew()
                            save()
                        }
                        .disabled(saving)
                    }
                } else if let remote = state.conflictRemote {
                    Section {
                        NoticeLine(kind: .warning, text: "这条沉淀刚被别处改过，下面已拉取最新内容；核对后再保存。")
                            .font(.footnote)
                        VStack(alignment: .leading, spacing: 4) {
                            HStack(spacing: 6) {
                                Text("最新服务端版本").font(.caption.weight(.semibold)).foregroundStyle(.secondary)
                                Tag(ledgerNoteKindLabel(remote.kind))
                            }
                            Text(remote.title).font(.subheadline.weight(.medium))
                            if !remote.body.isEmpty {
                                Text(remote.body)
                                    .font(.caption)
                                    .foregroundStyle(.secondary)
                                    .textSelection(.enabled)
                            }
                        }
                        .padding(.vertical, 4)
                    }
                }

                if let err = state.error {
                    Section {
                        NoticeLine(kind: .error, text: err)
                            .font(.footnote)
                    }
                }

                Section("种类") {
                    Picker("种类", selection: $state.kind) {
                        ForEach(ledgerNoteKinds, id: \.self) { k in
                            Text(ledgerNoteKindLabel(k)).tag(k)
                        }
                    }
                    .pickerStyle(.segmented)
                    .labelsHidden()
                }

                Section {
                    TextField("标题（必填，1–128 字）", text: $state.title)
                } header: {
                    HStack {
                        Text("标题")
                        Spacer()
                        if state.title.count > 100 {
                            Text("\(state.title.count)/128")
                                .font(.caption.monospacedDigit())
                                .foregroundStyle(state.title.count > 128 ? Color.danger : .secondary)
                        }
                    }
                }

                Section {
                    TextEditor(text: $state.body)
                        .frame(minHeight: 160)
                } header: {
                    HStack {
                        Text("正文（选填，最多 2000 字）")
                        Spacer()
                        if state.body.count > 1800 {
                            Text("\(state.body.count)/2000")
                                .font(.caption.monospacedDigit())
                                .foregroundStyle(state.body.count > 2000 ? Color.danger : .secondary)
                        }
                    }
                }

                if !state.conflictDeleted {
                    Section {
                        Button {
                            save()
                        } label: {
                            ZStack {
                                Text("保存沉淀").opacity(saving ? 0 : 1)
                                if saving { ProgressView().controlSize(.small) }
                            }
                            .frame(maxWidth: .infinity)
                        }
                        .buttonStyle(.borderedProminent)
                        .tint(.ember)
                        .disabled(saving)
                        .listRowInsets(EdgeInsets())
                        .listRowBackground(Color.clear)
                    }
                }
            }
            .navigationTitle(state.isCreating ? "新增沉淀" : "编辑沉淀")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("关闭") { dismiss() }
                }
            }
        }
    }

    private func save() {
        if let v = state.validate() {
            state.error = v
            return
        }
        saving = true
        state.error = nil
        let payload = state.buildNote(projectId: projectId)
        Task {
            let res = await model.saveNote(payload)
            saving = false
            if res.conflict {
                state.applyConflict(latestNotes: model.notes)
                return
            }
            if let err = res.error {
                state.error = err
                return
            }
            if let saved = res.note {
                onSaved(saved)
            }
            dismiss()
        }
    }
}

// MARK: - Rename & Merge Sheets (owner only)

private struct RenameProjectSheet: View {
    let currentName: String
    let onSave: (String) async -> String?

    @Environment(\.dismiss) private var dismiss
    @State private var name: String
    @State private var saving = false
    @State private var error: String?

    init(currentName: String, onSave: @escaping (String) async -> String?) {
        self.currentName = currentName
        self.onSave = onSave
        _name = State(initialValue: currentName)
    }

    var body: some View {
        NavigationStack {
            Form {
                if let error {
                    Section {
                        NoticeLine(kind: .error, text: error)
                            .font(.footnote)
                    }
                }
                Section("项目名") {
                    TextField("1–128 字", text: $name)
                }
                Section {
                    Button {
                        submit()
                    } label: {
                        ZStack {
                            Text("保存项目名").opacity(saving ? 0 : 1)
                            if saving { ProgressView().controlSize(.small) }
                        }
                        .frame(maxWidth: .infinity)
                    }
                    .buttonStyle(.borderedProminent)
                    .tint(.ember)
                    .disabled(saving || name.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || name.count > 128)
                    .listRowInsets(EdgeInsets())
                    .listRowBackground(Color.clear)
                }
            }
            .navigationTitle("改项目名")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("取消") { dismiss() }
                }
            }
        }
        .presentationDetents([.medium])
    }

    private func submit() {
        let trimmed = name.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty, trimmed.count <= 128 else { return }
        saving = true
        error = nil
        Task {
            let err = await onSave(trimmed)
            saving = false
            if let err {
                error = err
            } else {
                dismiss()
            }
        }
    }
}

private struct MergeProjectSheet: View {
    let source: HubProject
    let targets: [HubProject]
    let onMerge: (HubProject) async -> String?

    @Environment(\.dismiss) private var dismiss
    @State private var picked: HubProject?
    @State private var confirming = false
    @State private var merging = false
    @State private var error: String?

    var body: some View {
        NavigationStack {
            List {
                if let error {
                    Section {
                        NoticeLine(kind: .error, text: error)
                            .font(.footnote)
                    }
                }
                Section {
                    ForEach(targets, id: \.id) { target in
                        Button {
                            picked = target
                            confirming = true
                        } label: {
                            HStack {
                                VStack(alignment: .leading, spacing: 2) {
                                    Text(projectTitle(target.name)).foregroundStyle(.primary)
                                    if let dir = target.locations.first?.dir, !dir.isEmpty {
                                        Text(dir)
                                            .font(.caption.monospaced())
                                            .foregroundStyle(.secondary)
                                            .lineLimit(1)
                                            .truncationMode(.middle)
                                    }
                                }
                                Spacer()
                                if merging && picked?.id == target.id {
                                    ProgressView().controlSize(.small)
                                } else {
                                    Image(systemName: "chevron.right")
                                        .font(.caption.weight(.semibold))
                                        .foregroundStyle(.tertiary)
                                }
                            }
                            .contentShape(.rect)
                        }
                        .buttonStyle(.plain)
                        .disabled(merging)
                    }
                } header: {
                    Text("选择要合并到的目标项目").textCase(nil)
                } footer: {
                    Text("「\(projectTitle(source.name))」的流水、沉淀、任务、会话和目录都会搬到目标项目，合并后不能撤销。")
                }
            }
            .navigationTitle("合并项目")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("取消") { dismiss() }
                }
            }
            .confirmationDialog(
                picked.map { "把「\(projectTitle(source.name))」合并到「\(projectTitle($0.name))」？" } ?? "",
                isPresented: $confirming,
                titleVisibility: .visible
            ) {
                if let target = picked {
                    Button("合并项目", role: .destructive) {
                        merging = true
                        error = nil
                        Task {
                            let err = await onMerge(target)
                            merging = false
                            if let err {
                                error = err
                            } else {
                                dismiss()
                            }
                        }
                    }
                }
                Button("取消", role: .cancel) {}
            } message: {
                Text("流水、沉淀、任务、会话和目录都会搬过去，合并后不能撤销。")
            }
        }
    }
}
