import SwiftUI

enum InspectorInitialFocus: Equatable {
    case normal
    case changes
}

enum SessionInspectorTab: String, Hashable, CaseIterable {
    case checklist = "清单"
    case changes = "改动"
}

func canonicalProjectId(for session: SessionSummary?, hub: Hub) -> String? {
    guard let s = session, !s.isFireKeeper else { return nil }
    if !s.projectID.isEmpty && (hub.hasLedger || hub.fleet.projects[s.projectID] != nil) {
        return s.projectID
    }
    if hub.hasLedger {
        let name = projectName(s)
        if !name.isEmpty,
           let match = hub.fleet.projects.values.first(where: { $0.name == name })
        {
            return match.id
        }
    }
    return nil
}

/// Attaches `.inspector` ONLY on regular width (iPad), and `.sheet` on compact width (iPhone),
/// never attaching `.inspector` on iPhone compact width.
struct SessionInspectorPresentation<InspectorContent: View, SheetContent: View>: ViewModifier {
    let isRegularWidth: Bool
    @Binding var isPresented: Bool
    @ViewBuilder let inspectorContent: () -> InspectorContent
    @ViewBuilder let sheetContent: () -> SheetContent

    func body(content: Content) -> some View {
        if isRegularWidth {
            content
                .inspector(isPresented: $isPresented) {
                    inspectorContent()
                        .background(Color(uiColor: .systemBackground))
                        .inspectorColumnWidth(min: 300, ideal: 340, max: 420)
                }
        } else {
            content
                .sheet(isPresented: $isPresented) {
                    sheetContent()
                        .presentationDetents([.medium, .large])
                        .presentationDragIndicator(.visible)
                }
        }
    }
}

/// Session context: background tasks and changes, plus the Leader checklist or Smith ledger.
/// Presented in `.sheet` on compact width and `.inspector` on iPad regular width.
struct SessionInspectorView: View {
    let hubs: Hubs
    let hub: Hub
    let sessionKey: String
    let model: SessionModel
    let summary: SessionSummary?
    let initialFocus: InspectorInitialFocus
    let isSheet: Bool
    let onDismissSheet: () -> Void
    let onOpenSession: (String) -> Void

    @State private var pickedFile: ChangedFile?

    private func openSession(_ key: String) {
        if isSheet {
            var tx = Transaction()
            tx.disablesAnimations = true
            withTransaction(tx) {
                onOpenSession(key)
            }
            onDismissSheet()
        } else {
            onOpenSession(key)
        }
    }

    var body: some View {
        if isSheet {
            NavigationStack {
                content
                    .navigationTitle("检视")
                    .navigationBarTitleDisplayMode(.inline)
                    .navigationDestination(item: $pickedFile) { file in
                        FileDiffPage(file: file)
                    }
            }
        } else {
            // Avoid nesting another NavigationStack inside NavigationSplitView's inspector column,
            // which causes NavigationColumnState.boundPathChange type-mismatch crashes on iPad.
            VStack(spacing: 0) {
                HStack(spacing: 8) {
                    Text("检视")
                        .font(.headline)
                    Spacer()
                    Button("收起检视", systemImage: "xmark") { onDismissSheet() }
                        .labelStyle(.iconOnly)
                        .buttonStyle(.bordered)
                        .buttonBorderShape(.circle)
                        .controlSize(.small)
                }
                .padding(.horizontal, 16)
                .padding(.vertical, Space.md)
                Divider()
                content
            }
            .sheet(isPresented: Binding(get: { pickedFile != nil }, set: { if !$0 { pickedFile = nil } })) {
                if let file = pickedFile {
                    NavigationStack {
                        FileDiffPage(file: file)
                            .toolbar {
                                ToolbarItem(placement: .cancellationAction) {
                                    Button("关闭") { pickedFile = nil }
                                }
                            }
                    }
                }
            }
        }
    }

    @ViewBuilder
    private var content: some View {
        if let s = summary {
            switch s.role {
            case .leader:
                LeaderInspectorBody(
                    hub: hub,
                    model: model,
                    session: s,
                    initialFocus: initialFocus,
                    onPickFile: { pickedFile = $0 }
                )
            case .keeper:
                if let pid = canonicalProjectId(for: s, hub: hub) {
                    ProjectLedgerPage(
                        hubs: hubs,
                        hub: hub,
                        initialProjectId: pid,
                        initialTab: initialFocus == .changes ? .tasks : .tasks,
                        embeddedMode: true,
                        embeddedHasChanges: true,
                        embeddedInitialChanges: initialFocus == .changes,
                        embeddedSessionSections: {
                            AnyView(BackgroundTasksSection(session: s, fleet: hub.fleet, collapsed: true))
                        },
                        embeddedChangesSection: {
                            AnyView(
                                Group {
                                    ChangesSections(model: model, onPick: { pickedFile = $0 })
                                    turnEditsSection(cwd: s.cwd)
                                }
                            )
                        },
                        embeddedOnOpenSession: { openSession($0) }
                    )
                    // Rebuild initial tab cleanly when "看改动" opens an already closed sheet/inspector.
                    .id("\(pid)-\(initialFocus == .changes ? "changes" : "ledger")")
                } else {
                    List {
                        Section {
                            NoticeLine(kind: .info, text: "未连上项目账本，先显示这个目录的改动")
                                .font(.subheadline)
                        }
                        ChangesSections(model: model, onPick: { pickedFile = $0 })
                        turnEditsSection(cwd: s.cwd)
                        BackgroundTasksSection(session: s, fleet: hub.fleet)
                    }
                    .listStyle(.insetGrouped)
                }
            default:
                List {
                    ChangesSections(model: model, onPick: { pickedFile = $0 })
                    turnEditsSection(cwd: s.cwd)
                    BackgroundTasksSection(session: s, fleet: hub.fleet)
                }
                .listStyle(.insetGrouped)
            }
        } else {
            List {
                ChangesSections(model: model, onPick: { pickedFile = $0 })
            }
            .listStyle(.insetGrouped)
        }
    }

    @ViewBuilder
    private func turnEditsSection(cwd: String) -> some View {
        let turnEdits = SessionInspectorRules.mergedTurnEdits(model.turns)
        if !turnEdits.isEmpty {
            Section("对话里改过的文件") {
                ForEach(turnEdits) { edit in
                    TurnFileEditRow(edit: edit, cwd: cwd)
                }
            }
        }
    }
}

private struct LeaderInspectorBody: View {
    let hub: Hub
    let model: SessionModel
    let session: SessionSummary
    let initialFocus: InspectorInitialFocus
    let onPickFile: (ChangedFile) -> Void

    @State private var tab: SessionInspectorTab
    @Environment(\.dynamicTypeSize) private var typeSize

    init(
        hub: Hub,
        model: SessionModel,
        session: SessionSummary,
        initialFocus: InspectorInitialFocus,
        onPickFile: @escaping (ChangedFile) -> Void
    ) {
        self.hub = hub
        self.model = model
        self.session = session
        self.initialFocus = initialFocus
        self.onPickFile = onPickFile
        _tab = State(initialValue: initialFocus == .changes ? .changes : .checklist)
    }

    var body: some View {
        List {
            Section {
                Picker("Leader 检视", selection: $tab) {
                    ForEach(SessionInspectorTab.allCases, id: \.self) { t in
                        Text(t.rawValue).tag(t)
                    }
                }
                .pickerStyle(.segmented)
            }
            .listRowBackground(Color.clear)
            .listRowInsets(EdgeInsets(top: 4, leading: 0, bottom: 4, trailing: 0))

            switch tab {
            case .checklist:
                checklistSections
            case .changes:
                ChangesSections(model: model, onPick: onPickFile)
                let turnEdits = SessionInspectorRules.mergedTurnEdits(model.turns)
                if !turnEdits.isEmpty {
                    Section("对话里改过的文件") {
                        ForEach(turnEdits) { edit in
                            TurnFileEditRow(edit: edit, cwd: session.cwd)
                        }
                    }
                }
            }
            BackgroundTasksSection(session: session, fleet: hub.fleet)
        }
        .listStyle(.insetGrouped)
        .onChange(of: initialFocus) { _, newValue in
            if newValue == .changes { tab = .changes }
        }
    }

    @ViewBuilder
    private var checklistSections: some View {
        let target = SessionInspectorRules.checklistTarget(for: session, fleet: hub.fleet)
        let leader = target?.leader ?? session
        let leaderItem = HubSession(hubId: hub.id, session: leader)
        let task = target?.task

        Section("任务") {
            VStack(alignment: .leading, spacing: 6) {
                Text(leaderItem.goal)
                    .font(.headline)
                    .fixedSize(horizontal: false, vertical: true)
                let nowText = leader.brief.now.trimmingCharacters(in: .whitespacesAndNewlines)
                if !nowText.isEmpty {
                    Text(nowText)
                        .font(.subheadline)
                        .foregroundStyle(.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
                let outcome = leader.brief.outcome.trimmingCharacters(in: .whitespacesAndNewlines)
                if !outcome.isEmpty {
                    Text("结论：\(outcome)")
                        .font(.subheadline)
                        .foregroundStyle(.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
            .padding(.vertical, 2)
        }

        if let task, task.hasAcceptance, !task.acceptance.criteria.isEmpty {
            Section {
                ForEach(Array(task.acceptance.criteria.enumerated()), id: \.offset) { _, c in
                    HStack(alignment: .top, spacing: 10) {
                        Image(systemName: c.met ? BonfireIcon.completeFilled.systemName : "circle")
                            .font(.body)
                            .foregroundStyle(c.met ? StateTone.unread.text : Color(uiColor: .tertiaryLabel))
                            .accessibilityLabel(c.met ? "已满足" : "未满足")
                        Text(c.text)
                            .font(.subheadline)
                            .foregroundStyle(c.met ? .secondary : .primary)
                            .fixedSize(horizontal: false, vertical: true)
                            .frame(maxWidth: .infinity, alignment: .leading)
                    }
                    .padding(.vertical, 2)
                }
            } header: {
                Text("验收标准")
            } footer: {
                if !task.acceptance.tools.isEmpty {
                    Text("验证工具：\(task.acceptance.tools.joined(separator: "、"))")
                }
            }
        }

        if !leader.todos.isEmpty {
            Section("待办") {
                ForEach(Array(leader.todos.enumerated()), id: \.offset) { _, todo in
                    HStack(alignment: .top, spacing: 10) {
                        todoSymbol(todo.status)
                        Text(todo.text)
                            .font(.subheadline)
                            .foregroundStyle(todo.status == .done ? .secondary : .primary)
                            .strikethrough(todo.status == .done)
                            .fixedSize(horizontal: false, vertical: true)
                            .frame(maxWidth: .infinity, alignment: .leading)
                    }
                    .padding(.vertical, 2)
                }
            }
        }

        if (task?.acceptance.criteria.isEmpty ?? true) && leader.todos.isEmpty {
            Section("清单") {
                Text("还没有验收标准或待办")
                    .font(.subheadline)
                    .foregroundStyle(.secondary)
            }
        }
    }

    @ViewBuilder
    private func todoSymbol(_ status: Bonfire_V1_TodoStatus) -> some View {
        switch status {
        case .done:
            Image(systemName: BonfireIcon.completeFilled.systemName)
                .font(.body)
                .foregroundStyle(StateTone.unread.text)
                .accessibilityLabel("已完成")
        case .inProgress:
            Image(systemName: "smallcircle.filled.circle")
                .font(.body)
                .foregroundStyle(StateTone.working.dot)
                .accessibilityLabel("进行中")
        default:
            Image(systemName: "circle")
                .font(.body)
                .foregroundStyle(Color(uiColor: .tertiaryLabel))
                .accessibilityLabel("待办")
        }
    }
}

/// Background tasks in 检视: running first, then the latest finished (docs/protocol.md §6.7).
/// `collapsed` starts it folded to one row, for a Smith whose ledger tabs sit below it.
private struct BackgroundTasksSection: View {
    let session: SessionSummary
    let fleet: Fleet
    var collapsed = false
    @State private var expanded = false

    var body: some View {
        if !session.background.isEmpty, fleet.supportsBackgroundTasks(session) {
            let history = BackgroundTasks.history(session.background, hostStatus: session.hostStatus)
            if collapsed {
                Section {
                    DisclosureGroup(isExpanded: $expanded) {
                        rows(history)
                        if history.moreCount > 0 {
                            Text("还有 \(history.moreCount) 个更早的没列出")
                                .font(.footnote).foregroundStyle(.secondary)
                        }
                    } label: {
                        HStack {
                            Label("后台任务", systemImage: "timer")
                            Spacer()
                            Text(BackgroundTasks.foldedCount(history))
                                .font(.footnote).foregroundStyle(.secondary).monospacedDigit()
                        }
                    }
                }
            } else {
                Section {
                    rows(history)
                } header: {
                    Text("后台任务")
                } footer: {
                    if history.moreCount > 0 {
                        Text("还有 \(history.moreCount) 个更早的没列出")
                    }
                }
            }
        }
    }

    private func rows(_ history: (running: [BackgroundTask], finished: [BackgroundTask], moreCount: Int)) -> some View {
        ForEach(history.running + history.finished, id: \.toolUseID) { task in
            BackgroundTaskRow(task: task, hostStatus: session.hostStatus)
        }
    }
}

private struct TurnFileEditRow: View {
    let edit: TurnFileEditSummary
    let cwd: String

    var body: some View {
        let rel = relInspectorPath(edit.path, cwd: cwd)
        let name = (rel as NSString).lastPathComponent
        let dir = (rel as NSString).deletingLastPathComponent
        HStack(spacing: 10) {
            Image(systemName: "doc.text")
                .foregroundStyle(.secondary)
                .frame(width: 20)
            VStack(alignment: .leading, spacing: 2) {
                Text(name.isEmpty ? rel : name)
                    .font(.body.monospaced())
                    .lineLimit(1)
                    .truncationMode(.middle)
                if !dir.isEmpty {
                    Text(dir)
                        .font(.caption)
                        .foregroundStyle(.secondary)
                        .lineLimit(1)
                        .truncationMode(.head)
                }
            }
            Spacer(minLength: 6)
            if edit.added + edit.removed > 0 {
                HStack(spacing: 4) {
                    Text("+\(edit.added)").foregroundStyle(Color.diffAdded)
                    Text("−\(edit.removed)").foregroundStyle(Color.diffRemoved)
                }
                .font(.caption.monospacedDigit())
            }
        }
    }

    private func relInspectorPath(_ path: String, cwd: String) -> String {
        guard !cwd.isEmpty else { return path }
        let prefix = cwd.hasSuffix("/") ? cwd : cwd + "/"
        if path.hasPrefix(prefix) {
            return String(path.dropFirst(prefix.count))
        }
        return path
    }
}
