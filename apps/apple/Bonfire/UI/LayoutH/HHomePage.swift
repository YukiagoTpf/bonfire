import SwiftUI

/// Phone v7 Home screen (docs/layout.md 14.1, 14.5; docs/design-system.md 4.2, 6, 7.1;
/// docs/multiplatform.md 3.5), reused as the left column on iPad split (docs/layout.md 14.6):
/// 1. Top bar: space switcher (unhealthy word only when abnormal) + search + settings.
/// 2. Horizontal computer strip (`全部`, online computers with dot + counts, offline dimmed last).
/// 3. At most one banner (offline/cache > pending login request > plugin approval).
/// 4. 待处理 always across ALL computers (never filtered by the computer strip; layout 14.1),
///    single red badge, up to 3 rows + `还有 N 项`.
/// 5. Compact Fire Keeper card row with top `HearthFilament`.
/// 6. Computer groups: online header (name + counts), card containing active project subheaders,
///    two-line task rows with trailing swipe `完成` (confirm + 5 s undo), expandable `已完成 N`,
///    expandable `其他项目 N` (quiet projects), and expandable `其他会话 N`; offline computers as
///    a single quiet row (`离线 · <time>`).
/// 7. Single floating solid `Color.ink` capsule button `新建任务` bottom-trailing.
struct HHomePage: View {
    let hubs: Hubs
    var spaceId: String? = nil
    var memory: SpaceViewMemory? = nil
    var selectedTaskId: String? = nil
    var selectedSessionKey: String? = nil
    var onSelectTask: ((String, PhoneTaskItem) -> Void)? = nil
    var onSelectFinishedTask: ((String, String, String?) -> Void)? = nil
    var onSelectProject: ((String, PhoneProjectGroup, String) -> Void)? = nil
    var onSelectSession: ((String, String, Bool) -> Void)? = nil
    var onSelectFireKeeper: ((String) -> Void)? = nil
    var onSelectMachine: ((String, String) -> Void)? = nil
    var onSelectSettings: (() -> Void)? = nil
    var onSelectSolo: ((String?) -> Void)? = nil
    var onSelectBoard: ((Route) -> Void)? = nil

    @Environment(Navigator.self) private var nav
    @Environment(PinnedProjects.self) private var pins: PinnedProjects?
    @Environment(\.appActions) private var actions
    @Environment(FinishUndoController.self) private var envFinishUndo: FinishUndoController?
    @Environment(\.scenePhase) private var scenePhase

    @State private var hold = FleetHold()
    @State private var selectedMachineId: String?
    @State private var expandedFinished: Set<String> = []
    @State private var expandedQuietProjects: Set<String> = []
    @State private var soloOverrides: [String: Bool] = [:]
    @State private var isSearching = false
    @State private var searchQuery = ""
    @FocusState private var searchFocused: Bool
    @State private var board = NoticeBoard()
    @State private var ending: HubSession?
    @State private var removingProject: Project?
    @State private var removingProjectId: String?
    @State private var scrollPosition = ScrollPosition(y: 0)
    @State private var quickAllowBusy: Set<String> = []
    @State private var quickAllowReceipt: Set<String> = []
    @State private var localAnswered = AnsweredNeedsStore()
    @State private var localFinishUndo = FinishUndoController()

    private var activeSpaceId: String? { spaceId ?? hubs.activeHub?.id }
    private var activeHub: Hub? { activeSpaceId.flatMap { hubs.hub($0) } }
    private var finishUndo: FinishUndoController { envFinishUndo ?? localFinishUndo }
    private var answeredStore: AnsweredNeedsStore {
        if let sid = activeSpaceId, let memory {
            return memory.answeredNeeds(for: sid)
        }
        return localAnswered
    }

    var body: some View {
        let hub = activeHub
        let hubId = hub?.id ?? ""
        let fleet = hub.map { hold.fleet($0) } ?? Fleet()
        let ledger = hub.map { $0.hasLedger || !fleet.projects.isEmpty } ?? false
        let owner = hub.map { $0.account.role == "owner" } ?? false
        let worktrees = hub?.hasUserLeaders ?? false
        let trouble = hub?.hasTrouble ?? false
        let canRespond = hub.map { $0.account.role != "readonly" } ?? false
        let stale = hub.map { $0.demo ? $0.debugOffline : $0.isStale } ?? false
        let pinnedSet = Set(pins?.names ?? [])
        let pinnedOverrides = HomeLayoutRules.pinnedOverrides(from: pinnedSet, fleet: fleet, ledger: ledger)
        let now = nowMs()

        let baseModel = hubs.homeModel(for: activeSpaceId, hold: hold, pinned: pinnedSet)
        let allPhoneModel = buildPhoneHomeModel(
            fleet,
            now: now,
            ledger: ledger,
            owner: owner,
            worktrees: worktrees,
            trouble: trouble,
            pinnedOverrides: pinnedOverrides,
            canRespond: canRespond,
            selectedMachineId: nil,
            hiddenTaskIds: finishUndo.hiddenTaskIds,
            hiddenSessionKeys: finishUndo.hiddenSessionKeys,
            answeredNeedKeys: answeredStore.keys
        )
        let effectiveSelectedMachine: String? = {
            guard let sel = selectedMachineId,
                  allPhoneModel.machines.contains(where: { $0.id == sel }) else { return nil }
            return sel
        }()
        let phoneModel = effectiveSelectedMachine == nil
            ? allPhoneModel
            : buildPhoneHomeModel(
                fleet,
                now: now,
                ledger: ledger,
                owner: owner,
                worktrees: worktrees,
                trouble: trouble,
                pinnedOverrides: pinnedOverrides,
                canRespond: canRespond,
                selectedMachineId: effectiveSelectedMachine,
                hiddenTaskIds: finishUndo.hiddenTaskIds,
                hiddenSessionKeys: finishUndo.hiddenSessionKeys,
                answeredNeedKeys: answeredStore.keys
            )

        let rawNeedRows = baseModel.needYou.visible + baseModel.needYou.overflow
        let rawNeedKeys = rawNeedRows.map(\.answeredKey)
        // 待处理 always spans all computers regardless of computer-strip selection (layout 14.1).
        let filteredBaseNeeds = HomeLayoutRules.filterNeedYou(baseModel.needYou, answered: answeredStore.keys)
        let allFilteredRows = (filteredBaseNeeds.visible + filteredBaseNeeds.overflow).filter { row in
            if finishUndo.isSessionHidden(row.targetSessionId) { return false }
            if let ixKey = row.interactionSessionId, finishUndo.isSessionHidden(ixKey) { return false }
            if let tid = HomeLayoutRules.taskId(forSessionKey: row.targetSessionId, in: fleet),
               finishUndo.isTaskHidden(tid) {
                return false
            }
            return true
        }
        let groupedNeedEntries = HomeLayoutRules.groupNeedRows(
            allFilteredRows,
            fleet: fleet,
            hubId: hubId,
            stale: stale
        )
        let visibleNeedEntries = Array(groupedNeedEntries.prefix(3))
        let overflowNeedEntries = Array(groupedNeedEntries.dropFirst(3))

        let banner = HomeLayoutRules.primaryBanner(for: hub)
        let listed = hubs.listed(hubId: activeSpaceId, hold.fleet)
        let listedByKey = Dictionary(uniqueKeysWithValues: listed.map { ($0.session.ref.key, $0) })
        let boards = hubs.boards(hubId: activeSpaceId, hold.fleet)
        let projects = hubs.projects(hubId: activeSpaceId, hold.fleet)
        let duplicateNames = AddProjectDisplay.duplicateNames(in: projects)
        let projectsById = Dictionary(uniqueKeysWithValues: projects.compactMap { p -> (String, Project)? in
            let key = ledger ? (p.projectId?.nonEmpty ?? p.name) : p.name
            return (key, p)
        })
        let stripMachines = allPhoneModel.machines.filter { PhoneHomeDisclosureRules.isMachineVisible($0) }
        let visibleMachines = phoneModel.machines.filter { PhoneHomeDisclosureRules.isMachineVisible($0) }
        let query = searchQuery.trimmingCharacters(in: .whitespacesAndNewlines)

        ScrollViewReader { scrollProxy in
            List {
            if !query.isEmpty {
                searchResultsSection(
                    query: query,
                    machines: allPhoneModel.machines,
                    projects: projects,
                    listed: listed,
                    fleet: fleet,
                    hubId: hubId
                )
            } else {
                if let banner {
                    bannerSection(banner)
                }

                if !visibleNeedEntries.isEmpty {
                    needYouSection(
                        visibleEntries: visibleNeedEntries,
                        overflowEntries: overflowNeedEntries,
                        totalCount: allFilteredRows.count,
                        fleet: fleet,
                        ledger: ledger,
                        hubId: hubId,
                        boards: boards
                    )
                }

                fireKeeperSection(phoneModel.fireKeeper, fleet: fleet, hubId: hubId)

                ForEach(visibleMachines) { machine in
                    if machine.online {
                        onlineMachineSection(
                            machine,
                            hub: hub,
                            fleet: fleet,
                            ledger: ledger,
                            owner: owner,
                            worktrees: worktrees,
                            trouble: trouble,
                            duplicateNames: duplicateNames,
                            projectsById: projectsById,
                            listedByKey: listedByKey
                        )
                    } else {
                        Section {
                            PhoneOfflineMachineRow(machine: machine) {
                                openMachine(hubId: hubId, machineId: machine.id)
                            }
                        }
                        .listRowBackground(Color.surface)
                    }
                }

                if visibleMachines.isEmpty && visibleNeedEntries.isEmpty {
                    Section {
                        ContentUnavailableView {
                            Label("无进行中的任务", systemImage: BonfireIcon.fireKeeper.systemName)
                        } description: {
                            Text("点右下角「新建任务」开始。")
                        }
                    }
                    .listRowBackground(Color.clear)
                }
            }
        }
        .listStyle(.insetGrouped)
        .bonfireTrayBackground()
        .listSectionSpacing(Space.lg)
        .contentMargins(.top, Space.xxs, for: .scrollContent)
        .scrollPosition($scrollPosition)
        .onScrollGeometryChange(for: CGFloat.self) { $0.contentOffset.y } action: { _, y in
            if let sid = activeSpaceId { memory?.setAgentsScrollOffset(y, for: sid) }
        }
        .onChange(of: activeSpaceId, initial: true) { _, sid in
            selectedMachineId = nil
            expandedQuietProjects = []
            soloOverrides = [:]
            if let sid, let saved = memory?.agentsScrollOffset(for: sid) {
                scrollPosition.scrollTo(y: saved)
            }
        }
        .onChange(of: rawNeedKeys) { _, _ in
            answeredStore.prune(against: rawNeedRows)
        }
        .onChange(of: finishUndo.lastError) { _, err in
            if let err {
                board.fail(err)
                finishUndo.clearError()
            }
        }
        .onAppear {
            if envFinishUndo == nil { localFinishUndo.configure(hubs: hubs) }
            #if DEBUG
            if hub?.demo == true {
                let env = ProcessInfo.processInfo.environment
                if let selectedMachine = env["BONFIRE_DEMO_SELECT_MACHINE"], !selectedMachine.isEmpty {
                    selectedMachineId = selectedMachine
                }
                if env["BONFIRE_DEMO_EXPAND_QUIET"] == "1" {
                    for m in allPhoneModel.machines where !m.quietProjects.isEmpty {
                        expandedQuietProjects.insert(m.id)
                        if env["BONFIRE_DEMO_EXPAND_QUIET_FINISHED"] == "1" {
                            for p in m.quietProjects where (p.finishedTaskCount ?? 0) > 0 {
                                expandedFinished.insert("\(m.id)|\(p.id)")
                            }
                        }
                    }
                }
                if env["BONFIRE_DEMO_COLLAPSE_SOLO"] == "1" {
                    for m in allPhoneModel.machines where m.soloCount > 0 {
                        soloOverrides[m.id] = false
                    }
                }
                if let target = env["BONFIRE_DEMO_SCROLL_TO"], !target.isEmpty {
                    Task {
                        try? await Task.sleep(for: .milliseconds(350))
                        scrollProxy.scrollTo(target, anchor: .center)
                    }
                }
            }
            #endif
        }
        .onChange(of: scenePhase) { _, phase in
            if phase == .background && envFinishUndo == nil {
                localFinishUndo.flushAll()
            }
        }
        .onDisappear {
            if envFinishUndo == nil { localFinishUndo.flushAll() }
        }
        .motion(Motion.bouncy, value: allFilteredRows.count)
        .holdsFleets(hold, hubs)
        .refreshable { await hubs.refresh() }
        .navigationTitle("")
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .topBarLeading) {
                spaceSwitcher(hub: hub)
                    .fixedSize(horizontal: true, vertical: false)
            }
            .sharedBackgroundVisibility(.hidden)
            ToolbarItemGroup(placement: .topBarTrailing) {
                Button("搜索", systemImage: BonfireIcon.search.systemName) {
                    Motion.animate(Motion.snappy) {
                        isSearching.toggle()
                        if isSearching {
                            searchFocused = true
                        } else {
                            searchQuery = ""
                            searchFocused = false
                        }
                    }
                }
                .accessibilityIdentifier("home.search")
                Button("设置", systemImage: BonfireIcon.settings.systemName) {
                    openSettings()
                }
                .accessibilityIdentifier("home.settings")
            }
        }
        .safeAreaInset(edge: .top, spacing: 0) {
            if isSearching {
                inlineSearchBar
            } else if !stripMachines.isEmpty {
                ComputerStrip(machines: stripMachines, selectedMachineId: $selectedMachineId)
            }
        }
        .safeAreaInset(edge: .bottom, spacing: 0) {
            VStack(alignment: .trailing, spacing: Space.sm) {
                if let n = board.current {
                    NoticeLine(kind: n.kind, text: n.text, action: n.action)
                        .font(.dsSm)
                        .noticeSurface()
                        .contentShape(.rect)
                        .onTapGesture { if n.kind != .progress { board.clear() } }
                        .padding(.horizontal, Space.xl)
                        .frame(maxWidth: .infinity)
                        .motionTransition(.blurReplace)
                        .id(n.id)
                }
                if !isSearching {
                    HStack {
                        Spacer(minLength: 0)
                        newTaskButton(hub: hub, fleet: fleet, selectedMachineId: effectiveSelectedMachine)
                    }
                    .padding(.trailing, Space.xl)
                    .padding(.top, Space.sm)
                    .padding(.bottom, Space.md)
                }
            }
        }
        .overlay(alignment: .top) {
            if envFinishUndo == nil, let undo = finishUndo.activeUndo {
                FinishUndoToast(entry: undo) {
                    Motion.animate(Motion.snappy) { finishUndo.undoActive() }
                }
                .motionTransition(.move(edge: .top).combined(with: .opacity))
            }
        }
        .sheet(item: Binding(
            get: { envFinishUndo == nil ? localFinishUndo.pendingConfirm : nil },
            set: { if $0 == nil { localFinishUndo.cancelConfirm() } }
        )) { prompt in
            FinishConfirmSheet(
                prompt: prompt,
                onCancel: { localFinishUndo.cancelConfirm() },
                onConfirm: { localFinishUndo.confirmPending() }
            )
        }
        .motion(Motion.snappy, value: board.shape)
        .environment(board)
        .endConfirmation($ending, hubs: hubs, board: board)
        .removeProjectConfirmation($removingProject, inFlight: $removingProjectId, hubs: hubs, board: board)
        }
    }

    // MARK: - Top Bar Space Switcher & Inline Search Bar

    private var inlineSearchBar: some View {
        HStack(spacing: Space.sm) {
            HStack(spacing: Space.sm) {
                Image(systemName: BonfireIcon.search.systemName)
                    .font(.dsSm)
                    .foregroundStyle(Color.textTertiary)
                    .accessibilityHidden(true)
                TextField("搜索任务、项目、电脑", text: $searchQuery)
                    .font(.dsBase)
                    .foregroundStyle(Color.textPrimary)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                    .focused($searchFocused)
                if !searchQuery.isEmpty {
                    Button {
                        searchQuery = ""
                    } label: {
                        Image(systemName: BonfireIcon.close.systemName)
                            .font(.dsXsMedium)
                            .foregroundStyle(Color.textTertiary)
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel("清空搜索")
                }
            }
            .padding(.horizontal, Space.md)
            .frame(minHeight: 36)
            .background(Color.surface, in: .capsule)
            .overlay {
                Capsule().strokeBorder(Color.line, lineWidth: 0.5)
            }

            Button("取消") {
                Motion.animate(Motion.snappy) {
                    searchQuery = ""
                    searchFocused = false
                    isSearching = false
                }
            }
            .font(.dsBase)
            .foregroundStyle(Color.textSecondary)
            .buttonStyle(.plain)
        }
        .padding(.horizontal, Space.xl)
        .padding(.top, Space.xxs)
        .padding(.bottom, Space.md)
        .background(Color.tray)
    }

    @ViewBuilder
    private func spaceSwitcher(hub: Hub?) -> some View {
        let name = hub?.name ?? "Bonfire"
        let unhealthy = HomeLayoutRules.unhealthyWord(for: hub)
        HStack(spacing: Space.sm) {
            if hubs.hubs.count > 1 {
                Menu {
                    ForEach(hubs.hubs) { h in
                        let isCurrent = h.id == activeSpaceId
                        let hasWaiting = !isCurrent && SpaceRules.hasWaiting(hub: h, hubs: hubs)
                        Button {
                            hubs.selectSpace(h.id)
                        } label: {
                            if isCurrent {
                                Label(h.name, systemImage: BonfireIcon.done.systemName)
                            } else if hasWaiting {
                                Label("\(h.name) · 待处理", systemImage: "circle.fill")
                            } else {
                                Text(h.name)
                            }
                        }
                    }
                } label: {
                    HStack(spacing: Space.xs) {
                        Text(name)
                            .font(.dsLg)
                            .foregroundStyle(Color.textPrimary)
                            .lineLimit(1)
                        Image(systemName: BonfireIcon.expand.systemName)
                            .font(.dsXsMedium)
                            .foregroundStyle(Color.textSecondary)
                    }
                }
                .accessibilityLabel("切换空间，当前 \(name)")
            } else {
                Text(name)
                    .font(.dsLg)
                    .foregroundStyle(Color.textPrimary)
                    .lineLimit(1)
            }
            if let unhealthy {
                Text(unhealthy)
                    .font(.dsXsMedium)
                    .foregroundStyle(Color.warning)
                    .padding(.horizontal, Space.sm)
                    .padding(.vertical, Space.xxs)
                    .background(Color.sunken, in: .capsule)
                    .accessibilityLabel("Firelink \(unhealthy)")
            }
        }
    }

    // MARK: - Sections

    @ViewBuilder
    private func bannerSection(_ banner: HomeBanner) -> some View {
        Section {
            switch banner {
            case .unreachable(let info):
                HSpaceStatusBar(banner: info) { hubs.reconnect(info.hubId) }
                    .listRowInsets(EdgeInsets())
            case .pairRequest(let hubId, let count, let first):
                if let hub = hubs.hub(hubId) {
                    Button {
                        actions.openPairApproval(.hubRequest(hubId: hub.id, requestId: first.requestID, prefetched: first))
                    } label: {
                        NoticeLine(
                            kind: .warning,
                            text: count > 1 ? "有 \(count) 个待批登录请求" : "有待批登录请求：\(PairRequestDisplay.deviceName(first))",
                            goes: true
                        )
                        .font(.dsSm)
                    }
                    .buttonStyle(.plain)
                }
            case .pluginApproval(let hubId, let text):
                Button {
                    nav.open(.plugins(hubId: hubId))
                } label: {
                    NoticeLine(kind: .warning, text: text, goes: true)
                        .font(.dsSm)
                }
                .buttonStyle(.plain)
            }
        }
        .listRowBackground(Color.surface)
    }

    @ViewBuilder
    private func needYouSection(
        visibleEntries: [HomeNeedEntry],
        overflowEntries: [HomeNeedEntry],
        totalCount: Int,
        fleet: Fleet,
        ledger: Bool,
        hubId: String,
        boards: [BoardEntry]
    ) -> some View {
        let overflowCount = overflowEntries.reduce(0) { sum, entry in
            switch entry {
            case .row: sum + 1
            case .batch(let b, _): sum + b.totalCount
            }
        }
        let firstOverflowId = overflowEntries.compactMap(\.firstDecisionId).first

        Section {
            ForEach(visibleEntries) { entry in
                switch entry {
                case .row(let row):
                    needYouRow(row, fleet: fleet, ledger: ledger, hubId: hubId, boards: boards)
                case .batch(let batch, let firstDecisionId):
                    needYouBatchRow(batch, firstDecisionId: firstDecisionId)
                }
            }
            if overflowCount > 0 {
                Button {
                    actions.openDecision(activeSpaceId, firstOverflowId)
                } label: {
                    HStack(spacing: Space.md + Space.xxs) {
                        HStateMark(kind: .idle, slot: true)
                            .frame(width: 20, height: 20)
                            .accessibilityHidden(true)
                        Text("还有 \(overflowCount) 项")
                            .font(.dsBaseMedium.monospacedDigit())
                            .foregroundStyle(Color.textSecondary)
                        Spacer(minLength: 0)
                        Image(systemName: BonfireIcon.forward.systemName)
                            .font(.dsSmMedium)
                            .foregroundStyle(Color.textTertiary)
                            .accessibilityHidden(true)
                    }
                    .frame(minHeight: 36)
                    .contentShape(.rect)
                }
                .buttonStyle(.plain)
                .accessibilityLabel("还有 \(overflowCount) 项待处理")
                .accessibilityIdentifier("home.overflow")
            }
        } header: {
            HStack(spacing: Space.sm) {
                Text("待处理")
                    .font(.sectionLabel)
                    .foregroundStyle(Color.textSecondary)
                Text("\(totalCount)")
                    .font(.badgeCount)
                    .foregroundStyle(.white)
                    .padding(.horizontal, Space.sm)
                    .padding(.vertical, Space.xxs)
                    .background(StateTone.needsYouBadge, in: .capsule)
                    .contentTransition(.numericText(value: Double(totalCount)))
            }
            .textCase(nil)
            .accessibilityElement(children: .combine)
            .accessibilityLabel("待处理 \(totalCount)")
            .accessibilityAddTraits(.isHeader)
            .accessibilityIdentifier("home.needs")
        }
        .listRowBackground(Color.surface)
    }

    private func needYouRow(
        _ row: HomeModel.NeedRow,
        fleet: Fleet,
        ledger: Bool,
        hubId: String,
        boards: [BoardEntry]
    ) -> some View {
        let info = HomeLayoutRules.phoneNeedDisplay(row, fleet: fleet, ledger: ledger)
        let isBusy = quickAllowBusy.contains(row.answeredKey)
        let isDone = quickAllowReceipt.contains(row.answeredKey)

        return HStack(spacing: Space.md) {
            Button {
                if row.kind == .board {
                    let route = HomeLayoutRules.boardRoute(for: row, hubId: hubId, boards: boards)
                    if let onSelectBoard { onSelectBoard(route) } else { nav.open(route) }
                } else {
                    actions.openDecision(activeSpaceId, row.decisionId)
                }
            } label: {
                HStack(spacing: Space.md + Space.xxs) {
                    HStateMark(kind: row.kind == .error ? .error : .asks, size: 10, slot: true)
                        .frame(width: 20, height: 20)
                        .accessibilityHidden(true)
                    VStack(alignment: .leading, spacing: Space.xxs) {
                        HStack(spacing: Space.sm) {
                            Text(info.title)
                                .font(.rowTitle)
                                .foregroundStyle(Color.textPrimary)
                                .lineLimit(1)
                                .truncationMode(.tail)
                            Text(info.stateWord)
                                .font(.dsSm)
                                .foregroundStyle(Color.textSecondary)
                                .lineLimit(1)
                                .fixedSize()
                        }
                        Text(info.contextLine)
                            .font(.rowSubtitle)
                            .foregroundStyle(Color.textTertiary)
                            .lineLimit(1)
                            .truncationMode(.tail)
                    }
                    Spacer(minLength: 0)
                }
                .frame(minHeight: 44)
                .contentShape(.rect)
            }
            .buttonStyle(.plain)
            .accessibilityElement(children: .ignore)
            .accessibilityLabel("\(info.title)，\(info.stateWord)，\(info.contextLine)")
            .accessibilityAddTraits(.isButton)
            .accessibilityHint(row.kind == .board ? "打开看板" : "打开待处理面板")
            .accessibilityIdentifier("home.need.\(row.decisionId)")

            if isDone {
                HStack(spacing: Space.xs) {
                    Image(systemName: BonfireIcon.done.systemName)
                    Text("已允许")
                }
                .font(.dsSmMedium)
                .foregroundStyle(Color.ink)
                .fixedSize()
                .motionTransition(.scale(scale: 0.9).combined(with: .opacity))
            } else if row.canAllowOnce, let cardId = row.interactionId {
                Button {
                    allowOnce(hubId: hubId, cardId: cardId, row: row)
                } label: {
                    Text("允许这一次")
                        .lineLimit(1)
                        .opacity(isBusy ? 0 : 1)
                        .overlay { if isBusy { ProgressView().controlSize(.small) } }
                }
                .answerStyle(primary: false)
                .controlSize(.small)
                .disabled(isBusy)
                .fixedSize()
                .accessibilityLabel("允许这一次：\(info.title)")
                .accessibilityIdentifier("home.needAction.\(row.decisionId)")
            } else {
                Image(systemName: BonfireIcon.forward.systemName)
                    .font(.dsSmMedium)
                    .foregroundStyle(Color.textTertiary)
                    .accessibilityHidden(true)
            }
        }
    }

    private func needYouBatchRow(_ batch: InterruptedBatch, firstDecisionId: String) -> some View {
        let subtitle = batch.memberNamesSubtitle
        return Button {
            actions.openDecision(activeSpaceId, firstDecisionId)
        } label: {
            HStack(spacing: Space.md + Space.xxs) {
                HStateMark(kind: .error, size: 10, slot: true)
                    .frame(width: 20, height: 20)
                    .accessibilityHidden(true)
                VStack(alignment: .leading, spacing: Space.xxs) {
                    HStack(spacing: Space.sm) {
                        Text(batch.headline)
                            .font(.rowTitle)
                            .foregroundStyle(Color.textPrimary)
                            .lineLimit(1)
                        Text("已中断")
                            .font(.dsSm)
                            .foregroundStyle(Color.textSecondary)
                            .fixedSize()
                    }
                    if !subtitle.isEmpty {
                        Text(subtitle)
                            .font(.rowSubtitle)
                            .foregroundStyle(Color.textTertiary)
                            .lineLimit(1)
                    }
                }
                Spacer(minLength: 0)
                Image(systemName: BonfireIcon.forward.systemName)
                    .font(.dsSmMedium)
                    .foregroundStyle(Color.textTertiary)
                    .accessibilityHidden(true)
            }
            .frame(minHeight: 44)
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(subtitle.isEmpty ? batch.headline : "\(batch.headline)，\(subtitle)")
        .accessibilityAddTraits(.isButton)
        .accessibilityHint("打开待处理面板")
        .accessibilityIdentifier("home.need.batch.\(batch.batchId)")
    }

    private func fireKeeperSection(_ fk: HomeModel.FireKeeper, fleet: Fleet, hubId: String) -> some View {
        let filamentState = HomeLayoutRules.fireKeeperFilamentState(fk, fleet: fleet)
        let isHiddenPane = fk.sessionId == nil && fleet.hiddenFireKeeper != nil

        return Section {
            Button {
                openFireKeeper(hubId: hubId)
            } label: {
                HStack(spacing: Space.md + Space.xxs) {
                    Image(systemName: BonfireIcon.fireKeeper.systemName)
                        .resizable()
                        .scaledToFit()
                        .frame(width: 17, height: 17)
                        .foregroundStyle(Color.textPrimary)
                        .frame(width: 20, height: 20)
                        .accessibilityHidden(true)
                    VStack(alignment: .leading, spacing: Space.xxs) {
                        Text(HNames.fireKeeper)
                            .font(.rowTitle)
                            .foregroundStyle(Color.textPrimary)
                            .lineLimit(1)
                        if isHiddenPane {
                            Text(HiddenPaneSessions.fireKeeperHiddenSummary)
                                .font(.rowSubtitle)
                                .foregroundStyle(Color.textTertiary)
                                .lineLimit(1)
                        }
                    }
                    Spacer(minLength: Space.sm)
                    if filamentState == .needs {
                        HStateMark(kind: .asks, size: 9, slot: true)
                            .accessibilityHidden(true)
                    } else if fk.working > 0 && !isHiddenPane {
                        HStateMark(kind: .working, size: 9, slot: true)
                            .accessibilityHidden(true)
                    }
                    Image(systemName: BonfireIcon.forward.systemName)
                        .font(.dsSmMedium)
                        .foregroundStyle(Color.textTertiary)
                        .accessibilityHidden(true)
                }
                .frame(minHeight: 42)
                .contentShape(.rect)
            }
            .buttonStyle(.plain)
            .accessibilityElement(children: .ignore)
            .accessibilityLabel("\(HNames.fireKeeper)，\(HomeLayoutRules.fireKeeperSummary(fk, fleet: fleet))")
            .accessibilityAddTraits(.isButton)
            .accessibilityIdentifier("home.keeper")
        }
        .listRowBackground(
            ZStack(alignment: .top) {
                Color.surface
                HearthFilament(state: filamentState)
            }
        )
    }

    @ViewBuilder
    private func onlineMachineSection(
        _ machine: PhoneMachineGroup,
        hub: Hub?,
        fleet: Fleet,
        ledger: Bool,
        owner: Bool,
        worktrees: Bool,
        trouble: Bool,
        duplicateNames: Set<String>,
        projectsById: [String: Project],
        listedByKey: [String: HubSession]
    ) -> some View {
        let hubId = hub?.id ?? ""
        let canFinish = hub?.hasTaskGroups == true
        let quietExpanded = expandedQuietProjects.contains(machine.id)
        let soloExpanded = PhoneHomeDisclosureRules.isOtherSessionsExpanded(machine, overrides: soloOverrides)
        let previewSessions = machine.otherSessionSummary.previewIds.compactMap { listedByKey[$0] }

        Section {
            ForEach(machine.projects) { proj in
                projectBlock(
                    machine: machine,
                    proj: proj,
                    hub: hub,
                    hubId: hubId,
                    canFinish: canFinish,
                    fleet: fleet,
                    ledger: ledger,
                    owner: owner,
                    worktrees: worktrees,
                    trouble: trouble,
                    duplicateNames: duplicateNames,
                    projectsById: projectsById,
                    listedByKey: listedByKey
                )
            }

            if !machine.quietProjects.isEmpty {
                PhoneDisclosureRow(
                    icon: .project,
                    title: PhoneHomeDisclosureRules.quietProjectsTitle(count: machine.quietProjects.count),
                    expanded: quietExpanded,
                    accessibilityId: "home.quietProjects.\(machine.id)"
                ) {
                    Motion.animate(Motion.snappy) {
                        if quietExpanded {
                            expandedQuietProjects.remove(machine.id)
                        } else {
                            expandedQuietProjects.insert(machine.id)
                        }
                    }
                }
                .id("home.quietProjects.\(machine.id)")

                if quietExpanded {
                    ForEach(machine.quietProjects) { proj in
                        projectBlock(
                            machine: machine,
                            proj: proj,
                            hub: hub,
                            hubId: hubId,
                            canFinish: canFinish,
                            fleet: fleet,
                            ledger: ledger,
                            owner: owner,
                            worktrees: worktrees,
                            trouble: trouble,
                            duplicateNames: duplicateNames,
                            projectsById: projectsById,
                            listedByKey: listedByKey
                        )
                    }
                }
            }

            if machine.soloCount > 0 {
                PhoneDisclosureRow(
                    icon: .otherSessions,
                    title: PhoneHomeDisclosureRules.otherSessionsTitle(count: machine.soloCount),
                    counts: machine.otherSessionSummary.counts,
                    expanded: soloExpanded,
                    accessibilityId: "home.solo.\(machine.id)"
                ) {
                    Motion.animate(Motion.snappy) {
                        soloOverrides[machine.id] = !soloExpanded
                    }
                }
                .id("home.solo.\(machine.id)")
                .contextMenu {
                    Button(
                        PhoneHomeDisclosureRules.allOtherSessionsTitle(count: machine.soloCount),
                        systemImage: BonfireIcon.otherSessions.systemName
                    ) {
                        openSolo(hubId: hubId, machineId: machine.id)
                    }
                }

                if soloExpanded {
                    ForEach(previewSessions) { s in
                        PhoneOtherSessionRow(
                            item: s,
                            isSelected: selectedSessionKey == s.session.ref.key
                        ) {
                            openSession(hubId: s.hubId, key: s.session.ref.key, openAtAsk: asksUser(s))
                        }
                        .sessionActions(s, hubs: hubs, board: board, onEnd: { ending = $0 })
                    }
                    if PhoneHomeDisclosureRules.showsAllOtherSessionsRow(machine) {
                        Button {
                            openSolo(hubId: hubId, machineId: machine.id)
                        } label: {
                            HStack(spacing: Space.sm) {
                                Text(PhoneHomeDisclosureRules.allOtherSessionsTitle(count: machine.soloCount))
                                    .font(.dsBase)
                                    .foregroundStyle(Color.textSecondary)
                                    .lineLimit(1)
                                Spacer(minLength: Space.sm)
                                Image(systemName: BonfireIcon.forward.systemName)
                                    .font(.dsSmMedium)
                                    .foregroundStyle(Color.textTertiary)
                                    .accessibilityHidden(true)
                            }
                            .padding(.leading, 30)
                            .frame(minHeight: 36)
                            .contentShape(.rect)
                        }
                        .buttonStyle(.plain)
                        .accessibilityIdentifier("home.soloAll.\(machine.id)")
                    }
                }
            }
        } header: {
            Button {
                openMachine(hubId: hubId, machineId: machine.id)
            } label: {
                HStack(spacing: Space.sm) {
                    Text(machine.name)
                        .font(.sectionLabel)
                        .foregroundStyle(Color.textSecondary)
                        .lineLimit(1)
                    Spacer(minLength: Space.sm)
                    if machine.errors > 0 || machine.waiting > 0 || machine.working > 0 {
                        MarkCountCluster(
                            errors: machine.errors,
                            waiting: machine.waiting,
                            working: machine.working,
                            markSize: 8
                        )
                    }
                }
                .contentShape(.rect)
            }
            .buttonStyle(.plain)
            .textCase(nil)
            .accessibilityElement(children: .combine)
            .accessibilityLabel("\(machine.name)，在线")
            .accessibilityAddTraits(.isHeader)
            .accessibilityIdentifier("home.machine.\(machine.id)")
        }
        .listRowBackground(Color.surface)
    }

    @ViewBuilder
    private func projectBlock(
        machine: PhoneMachineGroup,
        proj: PhoneProjectGroup,
        hub: Hub?,
        hubId: String,
        canFinish: Bool,
        fleet: Fleet,
        ledger: Bool,
        owner: Bool,
        worktrees: Bool,
        trouble: Bool,
        duplicateNames: Set<String>,
        projectsById: [String: Project],
        listedByKey: [String: HubSession]
    ) -> some View {
        let projectObj = projectsById[proj.id]
        let disambig = duplicateNames.contains(proj.name)
            ? (projectObj.map { AddProjectDisplay.disambiguator(for: $0, fleet: fleet) } ?? "")
            : ""
        let finishedKey = "\(machine.id)|\(proj.id)"
        let finishedIsExpanded = expandedFinished.contains(finishedKey)
        let finishedCount = proj.finishedTaskCount ?? 0

        PhoneProjectSubheader(
            projectGroup: proj,
            project: projectObj,
            disambiguator: disambig
        ) {
            openProject(hubId: hubId, group: proj, ledger: ledger)
        }
        .contextMenu {
            if let projectObj {
                ProjectMenu(
                    project: projectObj,
                    fleet: fleet,
                    canStartLeader: hub?.hasUserLeaders == true,
                    canRemove: hubs.canRemoveProject(projectObj),
                    isRemoving: removingProjectId == projectObj.projectId
                ) {
                    removingProject = projectObj
                }
            }
        }
        .accessibilityIdentifier("home.project.\(machine.id).\(proj.id)")

        ForEach(proj.tasks) { task in
            let leaderAgents = task.leaderSessionIds.map { fleet.sessions[$0]?.agent ?? "" }
            PhoneTaskRow(
                task: task,
                leaderAgents: leaderAgents,
                isSelected: selectedTaskId == task.id
            ) {
                openTask(hubId: hubId, task: task)
            }
            .swipeActions(edge: .trailing, allowsFullSwipe: true) {
                if canFinish {
                    Button {
                        requestFinish(task, hubId: hubId, fleet: fleet)
                    } label: {
                        Label("完成", systemImage: BonfireIcon.complete.systemName)
                    }
                    .tint(Color.ink)
                }
            }
            .contextMenu {
                if canFinish {
                    Button {
                        requestFinish(task, hubId: hubId, fleet: fleet)
                    } label: {
                        Label("完成任务", systemImage: BonfireIcon.complete.systemName)
                    }
                }
                if let primaryKey = task.leaderSessionIds.first,
                   let primary = listedByKey[primaryKey] {
                    Button("改名", systemImage: BonfireIcon.rename.systemName) {
                        actions.rename(primary.hubId, primary.session.ref.key)
                    }
                }
            }
            .modifier(OptionalFinishAccessibilityAction(enabled: canFinish) {
                requestFinish(task, hubId: hubId, fleet: fleet)
            })
        }

        if finishedCount > 0 {
            PhoneDisclosureRow(
                icon: .complete,
                title: "已完成 \(finishedCount)",
                expanded: finishedIsExpanded,
                accessibilityId: "home.finished.\(machine.id).\(proj.id)"
            ) {
                Motion.animate(Motion.snappy) {
                    if finishedIsExpanded {
                        expandedFinished.remove(finishedKey)
                    } else {
                        expandedFinished.insert(finishedKey)
                    }
                }
            }

            if finishedIsExpanded {
                let entries = HomeLayoutRules.finishedTasks(
                    forProjectId: proj.id,
                    machineId: machine.id,
                    in: fleet,
                    ledger: ledger,
                    owner: owner,
                    worktrees: worktrees,
                    trouble: trouble
                )
                ForEach(entries) { entry in
                    Button {
                        if let onSelectFinishedTask {
                            onSelectFinishedTask(hubId, entry.id, entry.leaderSessionKey)
                        } else {
                            nav.open(.task(hub: hubId, taskId: entry.id, initialLeaderKey: entry.leaderSessionKey))
                        }
                    } label: {
                        HStack(spacing: Space.md) {
                            Text(entry.title)
                                .font(.dsSm)
                                .foregroundStyle(Color.textSecondary)
                                .lineLimit(1)
                            Spacer(minLength: Space.sm)
                            if entry.updatedAtMs > 0 {
                                Text(ago(entry.updatedAtMs))
                                    .font(.rowMeta)
                                    .foregroundStyle(Color.textTertiary)
                            }
                        }
                        .padding(.leading, 30)
                        .frame(minHeight: 34)
                        .contentShape(.rect)
                    }
                    .buttonStyle(.plain)
                    .disabled(entry.leaderSessionKey == nil)
                }
            }
        }
    }

    // MARK: - Inline Search Results

    @ViewBuilder
    private func searchResultsSection(
        query: String,
        machines: [PhoneMachineGroup],
        projects: [Project],
        listed: [HubSession],
        fleet: Fleet,
        hubId: String
    ) -> some View {
        let allTasks = machines.flatMap { m in (m.projects + m.quietProjects).flatMap(\.tasks) }
        let matchedTasks = allTasks.filter {
            $0.title.localizedStandardContains(query)
                || $0.projectName.localizedStandardContains(query)
                || ($0.preview?.localizedStandardContains(query) ?? false)
        }
        let matchedProjects = projects.filter { $0.name.localizedStandardContains(query) }
        let matchedMachines = machines.filter { $0.name.localizedStandardContains(query) }
        let matchedSessions = listed.filter {
            $0.goal.localizedStandardContains(query)
                || $0.session.title.localizedStandardContains(query)
        }

        if !matchedTasks.isEmpty {
            Section("任务") {
                ForEach(matchedTasks) { task in
                    let leaderAgents = task.leaderSessionIds.map { fleet.sessions[$0]?.agent ?? "" }
                    PhoneTaskRow(task: task, leaderAgents: leaderAgents) {
                        isSearching = false
                        openTask(hubId: hubId, task: task)
                    }
                }
            }
            .listRowBackground(Color.surface)
        }

        if !matchedProjects.isEmpty {
            Section("项目") {
                ForEach(matchedProjects) { p in
                    Button {
                        isSearching = false
                        let route = Route.project(p.name, hubId: p.hubId, projectId: p.projectId)
                        nav.open(route)
                    } label: {
                        BonfireRow(leadingSlot: .avatarCompact, density: .compact, title: projectTitle(p.name)) {
                            ProjectFace(project: p, size: RowLeadingSlot.avatarCompact.width)
                        } subtitle: {
                            EmptyView()
                        } trailing: {
                            Image(systemName: BonfireIcon.forward.systemName)
                                .font(.dsSmMedium)
                                .foregroundStyle(Color.textTertiary)
                        }
                    }
                    .buttonStyle(.plain)
                }
            }
            .listRowBackground(Color.surface)
        }

        if !matchedMachines.isEmpty {
            Section("电脑") {
                ForEach(matchedMachines) { m in
                    Button {
                        isSearching = false
                        openMachine(hubId: hubId, machineId: m.id)
                    } label: {
                        BonfireRow(
                            leadingSlot: .mark,
                            density: .compact,
                            title: m.name,
                            titleColor: m.online ? .textPrimary : .textTertiary
                        ) {
                            HStateMark(kind: m.online ? .unseen : .offline, size: 8, slot: true)
                        } subtitle: {
                            EmptyView()
                        } trailing: {
                            Image(systemName: BonfireIcon.forward.systemName)
                                .font(.dsSmMedium)
                                .foregroundStyle(Color.textTertiary)
                        }
                    }
                    .buttonStyle(.plain)
                }
            }
            .listRowBackground(Color.surface)
        }

        if !matchedSessions.isEmpty && matchedTasks.isEmpty {
            Section("会话") {
                ForEach(matchedSessions.prefix(20)) { s in
                    Button {
                        isSearching = false
                        openSession(hubId: s.hubId, key: s.session.ref.key, openAtAsk: false)
                    } label: {
                        BonfireRow(leadingSlot: .avatarCompact, density: .compact, title: s.goal) {
                            SessionFace(hubId: s.hubId, session: s.session, project: s.project, size: RowLeadingSlot.avatarCompact.width)
                        } subtitle: {
                            Text([projectTitle(s.project), s.machine].filter { !$0.isEmpty }.joined(separator: " · "))
                        } trailing: {
                            Image(systemName: BonfireIcon.forward.systemName)
                                .font(.dsSmMedium)
                                .foregroundStyle(Color.textTertiary)
                        }
                    }
                    .buttonStyle(.plain)
                }
            }
            .listRowBackground(Color.surface)
        }

        if matchedTasks.isEmpty && matchedProjects.isEmpty && matchedMachines.isEmpty && matchedSessions.isEmpty {
            ContentUnavailableView.search(text: query)
                .listRowBackground(Color.clear)
        }
    }

    // MARK: - Prominent New Task Button (design-system 2.3, 7.1, layout 14.1, multiplatform 3.5)

    private func newTaskButton(hub: Hub?, fleet: Fleet, selectedMachineId: String?) -> some View {
        Button {
            let onlineMachine = selectedMachineId.flatMap { mid in
                fleet.machines[mid]?.online == true ? mid : nil
            }
            actions.openNewTask(.newTask(hubId: hub?.id, machineId: onlineMachine))
        } label: {
            Label("新建任务", systemImage: BonfireIcon.newTask.systemName)
                .font(.dsBaseMedium)
                .padding(.horizontal, Space.sm)
                .padding(.vertical, Space.xs)
        }
        .buttonStyle(.borderedProminent)
        .tint(.ink)
        .foregroundStyle(Color.onInk)
        .buttonBorderShape(.capsule)
        .shadow(color: Color.black.opacity(0.18), radius: 10, x: 0, y: 4)
        .accessibilityLabel("新建任务")
        .accessibilityIdentifier("home.newTask")
    }

    // MARK: - Actions & Navigation Helpers

    private func requestFinish(_ task: PhoneTaskItem, hubId: String, fleet: Fleet) {
        let target = FinishTarget.task(
            hubId: hubId,
            taskId: task.id,
            title: task.title,
            memberKeys: TaskFinishRules.taskMemberKeys(task: task)
        )
        finishUndo.requestFinish(target, fleet: fleet)
    }

    private func openTask(hubId: String, task: PhoneTaskItem) {
        if let onSelectTask {
            onSelectTask(hubId, task)
        } else {
            nav.open(.task(hub: hubId, taskId: task.id, initialLeaderKey: task.leaderSessionIds.first))
        }
    }

    private func openProject(hubId: String, group: PhoneProjectGroup, ledger: Bool) {
        if let onSelectProject {
            onSelectProject(hubId, group, ledger ? group.id : "")
        } else {
            nav.open(.project(group.name, hubId: hubId, projectId: ledger ? group.id : nil))
        }
    }

    private func openSession(hubId: String, key: String, openAtAsk: Bool) {
        if let onSelectSession {
            onSelectSession(hubId, key, openAtAsk)
        } else {
            nav.open(.session(hub: hubId, key: key, openAtAsk: openAtAsk))
        }
    }

    private func openFireKeeper(hubId: String) {
        if let onSelectFireKeeper {
            onSelectFireKeeper(hubId)
        } else {
            nav.open(.fireKeeper(hubId: hubId))
        }
    }

    private func openMachine(hubId: String, machineId: String) {
        if let onSelectMachine {
            onSelectMachine(hubId, machineId)
        } else {
            nav.open(.machine(hub: hubId, machine: machineId))
        }
    }

    private func openSettings() {
        if let onSelectSettings {
            onSelectSettings()
        } else {
            nav.open(.settings)
        }
    }

    private func openSolo(hubId: String, machineId: String? = nil) {
        if let onSelectSolo {
            onSelectSolo(machineId)
        } else if let machineId, !hubId.isEmpty {
            nav.open(.soloMachine(hub: hubId, machine: machineId))
        } else {
            nav.open(.solo)
        }
    }

    private func allowOnce(hubId: String, cardId: String, row: HomeModel.NeedRow) {
        let key = row.answeredKey
        guard !quickAllowBusy.contains(key) else { return }
        quickAllowBusy.insert(key)
        let resolution = Resolution.with {
            $0.permission = .with {
                $0.allow = true
                $0.scope = .once
            }
        }
        Task {
            let err = await answerCard(hubs, hub: hubId, interaction: cardId, resolution)
            quickAllowBusy.remove(key)
            if let err {
                board.fail("没允许成：\(err)")
            } else {
                Motion.animate(Motion.bouncy) {
                    quickAllowReceipt.insert(key)
                }
                AccessibilityNotification.Announcement("已允许这一次").post()
                try? await Task.sleep(for: .milliseconds(900))
                Motion.animate(Motion.sheet) {
                    answeredStore.markAnswered(row)
                    quickAllowReceipt.remove(key)
                }
            }
        }
    }
}
