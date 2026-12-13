import SwiftUI

/// Task Page for Phone and iPad right column (docs/layout.md 14.2, 13.5, 13.8; multiplatform 3.5).
///
/// - Top bar: native Back, 2-line title (`<task>` + `<computer icon> <computer> · <project>`),
///   `WorkerSummaryPill` (hidden when 0 Workers), and `⋯` menu (`新建 Leader`, `新建 Worker`,
///   `检视`, `在 <电脑> 上打开`, `改名`, `完成 Leader`, `完成任务`, capability-gated).
/// - Multi-Leader segmented tabs shown only when the Task has > 1 Leader.
/// - Hosts `SessionView` in `.taskLeader` mode for the active Leader, plus `WorkerSheet` bottom sheet.
struct TaskPage: View {
    let hubs: Hubs
    let hub: Hub
    let taskId: String
    var initialLeaderKey: String? = nil
    var initialWorkerKey: String? = nil
    var openAtAsk: Bool = false
    var wide: Bool = false

    @State private var selectedLeaderKey: String?
    @State private var workerSheetPresented = false
    @State private var sheetWorkerKey: String?
    @State private var inspectorOpen = false
    @State private var focusNotice: String?
    @State private var newSubtaskMode: NewTaskSheetMode?

    @Environment(Navigator.self) private var nav
    @Environment(FinishUndoController.self) private var finishUndo
    @Environment(\.appActions) private var actions
    @Environment(\.dismiss) private var dismiss
    @Environment(\.displayScale) private var displayScale

    private var resolvedWorkerToolCounts: [String: Int] {
        var counts = SessionToolCountStore.shared.counts
        #if DEBUG
        if hub.demo {
            for (key, s) in hub.fleet.sessions where s.role == .worker && counts[key] == nil {
                let c = sessionToolCount(turns: DemoFleet.sessionTurns(key) ?? DemoFleet.turns(key))
                if c > 0 { counts[key] = c }
            }
        }
        #endif
        return counts
    }

    private var detail: TaskPageDetail? {
        TaskPageDetail.resolve(
            taskId: taskId,
            in: hub.fleet,
            ledger: hub.hasLedger,
            owner: hub.account.role == "owner",
            worktrees: hub.hasUserLeaders,
            trouble: hub.hasTrouble,
            hiddenSessionKeys: finishUndo.hiddenSessionKeys,
            toolCounts: resolvedWorkerToolCounts
        )
    }

    private func activeLeaderKey(in d: TaskPageDetail) -> String? {
        if let selected = selectedLeaderKey, d.leaders.contains(where: { $0.id == selected }) {
            return selected
        }
        if let initial = initialLeaderKey, d.leaders.contains(where: { $0.id == initial }) {
            return initial
        }
        return d.leaders.first?.id
    }

    var body: some View {
        Group {
            if let d = detail, let leaderKey = activeLeaderKey(in: d) {
                taskContent(detail: d, leaderKey: leaderKey)
            } else {
                ContentUnavailableView("这个任务不在了", systemImage: BonfireIcon.task.systemName)
                    .background(Color.bg.ignoresSafeArea())
            }
        }
        .onAppear {
            if let initialWorkerKey, !initialWorkerKey.isEmpty {
                sheetWorkerKey = initialWorkerKey
                workerSheetPresented = true
            }
            #if DEBUG
            if hub.demo {
                let env = ProcessInfo.processInfo.environment
                if env["BONFIRE_DEMO_WORKER_SHEET"] == "1" {
                    sheetWorkerKey = nil
                    workerSheetPresented = true
                } else if let wk = env["BONFIRE_DEMO_WORKER_CONV"], !wk.isEmpty, let d = detail {
                    if let matched = d.allWorkers.first(where: { $0.id == wk || $0.id.hasSuffix(wk) || $0.title == wk }) {
                        sheetWorkerKey = matched.id
                        workerSheetPresented = true
                    } else if let first = d.activeWorkers.first {
                        sheetWorkerKey = first.id
                        workerSheetPresented = true
                    }
                }
            }
            #endif
        }
        .onChange(of: finishUndo.isTaskHidden(taskId)) { wasHidden, nowHidden in
            if !wasHidden && nowHidden && !wide {
                dismiss()
            }
        }
    }

    @ViewBuilder
    private func taskContent(detail d: TaskPageDetail, leaderKey: String) -> some View {
        let leaderSession = hub.fleet.sessions[leaderKey]
        let caps = leaderSession.map { hub.fleet.caps($0) } ?? .all
        let running = SessionComposerRules.isRunningForToolbar(leaderSession)
        let isWaitingWorkers = d.waitingForWorkers(selectedLeaderKey: leaderKey)
        let openWorkerInSheet: String? = workerSheetPresented ? sheetWorkerKey : nil

        VStack(spacing: 0) {
            if d.leaders.count > 1 {
                leaderTabBar(leaders: d.leaders, selectedKey: leaderKey)
            }

            if let focusNotice {
                NoticeLine(kind: .info, text: focusNotice)
                    .font(.dsXs)
                    .noticeSurface()
                    .padding(.horizontal, Space.lg)
                    .padding(.vertical, Space.xs)
                    .onTapGesture { self.focusNotice = nil }
            }

            SessionView(
                hubs: hubs,
                hub: hub,
                key: leaderKey,
                openAtAsk: openAtAsk,
                onOpen: { targetKey in
                    if d.worker(for: targetKey) != nil {
                        openWorker(targetKey)
                    } else if d.leaders.contains(where: { $0.id == targetKey }) {
                        Motion.animate(Motion.snappy) { selectedLeaderKey = targetKey }
                    } else {
                        nav.open(.session(hub: hub.id, key: targetKey))
                    }
                },
                onReplace: { newKey in
                    if d.leaders.contains(where: { $0.id == newKey }) {
                        selectedLeaderKey = newKey
                    } else {
                        nav.open(.session(hub: hub.id, key: newKey))
                    }
                },
                onDown: { targetKey in
                    if d.worker(for: targetKey) != nil {
                        openWorker(targetKey)
                    } else {
                        nav.push(.session(hub: hub.id, key: targetKey))
                    }
                },
                onUp: { targetKey in
                    nav.up(.session(hub: hub.id, key: targetKey))
                },
                onNewSession: hub.account.role == "owner" ? actions.newSession : nil,
                displayMode: .taskLeader(
                    activeWorkers: d.activeWorkers,
                    finishedWorkers: d.finishedWorkers,
                    waitingForWorkers: isWaitingWorkers,
                    isSingleLeader: d.leaders.count == 1,
                    originSender: d.originSender(forLeaderKey: leaderKey, in: hub.fleet),
                    openWorkerKey: openWorkerInSheet,
                    onOpenWorker: { openWorker($0) }
                ),
                externalInspectorOpen: $inspectorOpen
            )
            .id(leaderKey)
        }
        .background(Color.bg.ignoresSafeArea())
        .navigationTitle(d.title)
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .principal) {
                taskTitleHeader(detail: d)
            }
            .sharedBackgroundVisibility(.hidden)

            ToolbarItemGroup(placement: .topBarTrailing) {
                if !d.workerPill.isEmpty {
                    WorkerSummaryPill(pill: d.workerPill) {
                        sheetWorkerKey = nil
                        workerSheetPresented = true
                    }
                }

                taskMenu(detail: d, leaderKey: leaderKey, leaderSession: leaderSession, caps: caps, running: running)
            }
        }
        .sheet(item: $newSubtaskMode) { subtaskMode in
            NewTaskSheet(
                hubs: hubs,
                mode: subtaskMode,
                onOpenSession: { hubId, key in
                    nav.open(.session(hub: hubId, key: key))
                },
                onStartSession: { _ in },
                onCreatedLeader: { _, _, leaderKey in
                    Motion.animate(Motion.snappy) { selectedLeaderKey = leaderKey }
                },
                onCreatedWorker: { _, _, workerKey in
                    sheetWorkerKey = workerKey
                    workerSheetPresented = true
                }
            )
        }
        .sheet(isPresented: $workerSheetPresented) {
            if let live = detail {
                WorkerSheet(
                    hubs: hubs,
                    hub: hub,
                    detail: live,
                    selectedWorkerKey: $sheetWorkerKey,
                    onNewWorker: hub.hasUserWorkers ? {
                        workerSheetPresented = false
                        openNewWorker(detail: live, leaderKey: leaderKey)
                    } : nil,
                    onFinishWorker: { worker in
                        let target = FinishTarget.session(
                            hubId: hub.id,
                            sessionKey: worker.id,
                            title: worker.title,
                            memberKeys: [worker.id]
                        )
                        finishUndo.requestFinish(target, fleet: hub.fleet)
                        if finishUndo.isSessionHidden(worker.id) {
                            sheetWorkerKey = nil
                        }
                    },
                    onDismiss: {
                        workerSheetPresented = false
                    }
                )
            }
        }
    }

    // MARK: - Top Title Header (layout.md 14.2)

    private func taskTitleHeader(detail d: TaskPageDetail) -> some View {
        VStack(alignment: .leading, spacing: 1) {
            Text(d.title)
                .font(.dsBaseMedium)
                .foregroundStyle(Color.textPrimary)
                .lineLimit(1)
                .truncationMode(.tail)

            if !d.contextSubtitle.isEmpty {
                HStack(spacing: Space.xs) {
                    Image(systemName: BonfireIcon.computer.systemName)
                        .resizable()
                        .scaledToFit()
                        .frame(width: 11, height: 11)
                        .foregroundStyle(Color.textTertiary)
                        .accessibilityHidden(true)
                    Text(d.contextSubtitle)
                        .font(.dsXs)
                        .foregroundStyle(Color.textTertiary)
                        .lineLimit(1)
                        .truncationMode(.tail)
                }
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .accessibilityElement(children: .combine)
        .accessibilityLabel(d.contextSubtitle.isEmpty ? d.title : "\(d.title)，\(d.contextSubtitle)")
    }

    // MARK: - Multi-Leader Segmented Tabs (layout.md 14.2)

    private func leaderTabBar(leaders: [TaskLeaderTab], selectedKey: String) -> some View {
        let hairline = 1 / max(displayScale, 1)
        return HStack(spacing: Space.xs) {
            ForEach(leaders) { leader in
                let isSelected = leader.id == selectedKey
                Button {
                    Motion.animate(Motion.snappy) { selectedLeaderKey = leader.id }
                } label: {
                    HStack(spacing: Space.sm) {
                        AgentMarkBadge(
                            agent: leader.agent,
                            size: 16,
                            foreground: isSelected ? Color.textPrimary : Color.textSecondary
                        )
                        Text(leader.title)
                            .font(.dsSmMedium)
                            .foregroundStyle(isSelected ? Color.textPrimary : Color.textSecondary)
                            .lineLimit(1)
                            .truncationMode(.tail)
                        if leader.mark != .none {
                            HStateMark(kind: leader.mark.stateMarkKind, size: 7.5)
                                .accessibilityHidden(true)
                        }
                    }
                    .padding(.horizontal, Space.md)
                    .frame(maxWidth: .infinity)
                    .frame(minHeight: 34)
                    .background(
                        isSelected ? Color.surface : Color.clear,
                        in: RoundedRectangle(cornerRadius: Radius.control + 1, style: .continuous)
                    )
                    .overlay {
                        if isSelected {
                            RoundedRectangle(cornerRadius: Radius.control + 1, style: .continuous)
                                .strokeBorder(Color.line, lineWidth: hairline)
                        }
                    }
                    .contentShape(.rect)
                }
                .buttonStyle(.plain)
                .accessibilityElement(children: .ignore)
                .accessibilityLabel(leader.title)
                .accessibilityAddTraits(isSelected ? [.isSelected, .isButton] : [.isButton])
                .accessibilityIdentifier("task.leaderTab.\(leader.id)")
            }
        }
        .padding(.horizontal, Space.lg)
        .padding(.vertical, Space.md)
        .background(Color.bg)
        .overlay(alignment: .bottom) {
            Color.line.frame(height: hairline)
        }
    }

    // MARK: - Overflow Menu (⋯, layout.md 14.2)

    private func taskMenu(
        detail d: TaskPageDetail,
        leaderKey: String,
        leaderSession: SessionSummary?,
        caps: EnvCaps,
        running: Bool
    ) -> some View {
        Menu {
            if hub.hasUserLeaders && hub.hasTaskGroups && hub.account.role == "owner" {
                Button("新建 Leader", systemImage: BonfireIcon.add.systemName) {
                    openNewLeader(detail: d, leaderSession: leaderSession)
                }
            }
            if hub.hasUserWorkers && hub.account.role == "owner" {
                Button("新建 Worker", systemImage: BonfireIcon.worker.systemName) {
                    openNewWorker(detail: d, leaderKey: leaderKey)
                }
            }

            Section {
                Button("检视", systemImage: BonfireIcon.inspector.systemName) {
                    inspectorOpen = true
                }
                if running && caps.focus {
                    Button("在 \(d.machineName) 上打开", systemImage: BonfireIcon.computer.systemName) {
                        focusOnComputer(leaderKey: leaderKey, machineName: d.machineName)
                    }
                }
                if hub.canRename {
                    Button("改名", systemImage: BonfireIcon.rename.systemName) {
                        actions.rename(hub.id, leaderKey)
                    }
                }
            }

            if hub.hasTaskGroups {
                Section {
                    if d.leaders.count > 1, let activeTab = d.leaders.first(where: { $0.id == leaderKey }) {
                        Button("完成 Leader", systemImage: BonfireIcon.complete.systemName) {
                            let target = FinishTarget.session(
                                hubId: hub.id,
                                sessionKey: leaderKey,
                                title: activeTab.title,
                                memberKeys: TaskFinishRules.sessionMemberKeys(sessionKey: leaderKey, in: hub.fleet)
                            )
                            finishUndo.requestFinish(target, fleet: hub.fleet)
                        }
                    }
                    if !d.isFinished {
                        Button("完成任务", systemImage: BonfireIcon.complete.systemName, role: .destructive) {
                            let target = FinishTarget.task(
                                hubId: hub.id,
                                taskId: d.id,
                                title: d.title,
                                memberKeys: d.memberKeys
                            )
                            finishUndo.requestFinish(target, fleet: hub.fleet)
                        }
                    }
                }
            }
        } label: {
            Image(systemName: BonfireIcon.more.systemName)
                .font(.dsBaseMedium)
                .foregroundStyle(Color.textSecondary)
        }
        .accessibilityLabel("任务操作")
        .accessibilityIdentifier("task.more")
    }

    // MARK: - Actions

    private func openWorker(_ workerKey: String) {
        sheetWorkerKey = workerKey
        workerSheetPresented = true
    }

    private func openNewLeader(detail d: TaskPageDetail, leaderSession: SessionSummary?) {
        newSubtaskMode = .newLeader(
            hubId: hub.id,
            taskId: d.id,
            machineId: d.machineId,
            projectId: d.projectId?.nonEmpty,
            projectName: d.projectName,
            cwd: leaderSession?.cwd ?? ""
        )
    }

    private func openNewWorker(detail d: TaskPageDetail, leaderKey: String) {
        let s = hub.fleet.sessions[leaderKey]
        newSubtaskMode = .newWorker(
            hubId: hub.id,
            taskId: d.id,
            leaders: d.leaders,
            defaultLeaderKey: leaderKey,
            machineId: d.machineId,
            projectId: d.projectId?.nonEmpty,
            projectName: d.projectName,
            cwd: s?.cwd ?? ""
        )
    }

    private func focusOnComputer(leaderKey: String, machineName: String) {
        Task {
            let model = SessionModel(link: hub.link, key: leaderKey)
            let (done, error) = await model.returnToComputer()
            if let error {
                focusNotice = "没切过去：\(error)"
            } else {
                var text = "已在 \(machineName) 上打开"
                if let n = done?.handedBack, n > 0 { text += " · \(n) 个问题交回终端" }
                focusNotice = text
                try? await Task.sleep(for: .seconds(3))
                if focusNotice == text { focusNotice = nil }
            }
        }
    }
}
