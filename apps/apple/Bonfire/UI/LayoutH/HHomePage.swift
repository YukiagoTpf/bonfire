import SwiftUI

/// Single iPhone Home screen (docs/design-system.md 7.1), driven by `buildHomeModel`:
/// 1. Toolbar: space switcher (name; one word only when Firelink is unhealthy) + settings icon.
/// 2. At most one banner (offline/cache, pending login request, plugin write approval).
/// 3. 需要你: hidden when empty; single red count badge; up to 3 visible entries (with
///    one ordinary batch row for restart batches) using light buttons only (`允许这一次` when
///    `canAllowOnce`, `回答` for questions/approvals/escalations, `处理` for trouble/worktree);
///    `还有 N 项` opens the Decision sheet on the first overflow card.
/// 4. Fire Keeper row: avatar, live summary 「3 个在跑 · 1 个等你」, inset hearth filament.
/// 5. Machine sections in model order with `expandedByDefault`: header (disclosure, online mark,
///    name, 「3 项目 · 2 在跑」, trailing ⋯), project rows (avatar, name + disambiguator, activity,
///    rolled-up mark, ember task ring, chevron), last row 「独行 N」 (expandable + Route.solo).
/// 6. One prominent button 「派活」 bottom trailing (the only prominent control on Home).
struct HHomePage: View {
    let hubs: Hubs
    var spaceId: String? = nil
    var memory: SpaceViewMemory? = nil

    @Environment(Navigator.self) private var nav
    @Environment(PinnedProjects.self) private var pins: PinnedProjects?
    @Environment(\.appActions) private var actions
    @Environment(HAsks.self) private var asks

    @State private var hold = FleetHold()
    @State private var machineExpansion = MachineGroupExpansion()
    @State private var board = NoticeBoard()
    @State private var ending: HubSession?
    @State private var removingProject: Project?
    @State private var removingProjectId: String?
    @State private var scrollPosition = ScrollPosition(y: 0)
    @State private var quickAllowBusy: Set<String> = []
    @State private var quickAllowReceipt: Set<String> = []
    @State private var localAnswered = AnsweredNeedsStore()

    private var activeSpaceId: String? { spaceId ?? hubs.activeHub?.id }
    private var activeHub: Hub? { activeSpaceId.flatMap { hubs.hub($0) } }
    private var answeredStore: AnsweredNeedsStore {
        if let sid = activeSpaceId, let memory {
            return memory.answeredNeeds(for: sid)
        }
        return localAnswered
    }

    var body: some View {
        let hub = activeHub
        let fleet = hub.map { hold.fleet($0) } ?? Fleet()
        let ledger = hub.map { $0.hasLedger || !fleet.projects.isEmpty } ?? false
        let stale = hub.map { $0.demo ? $0.debugOffline : $0.isStale } ?? false
        let pinnedSet = Set(pins?.names ?? [])
        let model = hubs.homeModel(for: activeSpaceId, hold: hold, pinned: pinnedSet)
        let rawNeedRows = model.needYou.visible + model.needYou.overflow
        let rawNeedKeys = rawNeedRows.map(\.answeredKey)
        let filteredNeedYou = HomeLayoutRules.filterNeedYou(model.needYou, answered: answeredStore.keys)
        let allFilteredRows = filteredNeedYou.visible + filteredNeedYou.overflow
        let groupedNeedEntries = HomeLayoutRules.groupNeedRows(
            allFilteredRows,
            fleet: fleet,
            hubId: hub?.id ?? "",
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
        let soloByMachineId = Dictionary(uniqueKeysWithValues: model.machines.map { m in
            (m.id, HomeLayoutRules.soloSummary(for: m, listedByKey: listedByKey))
        })
        let visibleMachines = model.machines.filter { m in
            !m.projects.isEmpty || (soloByMachineId[m.id]?.count ?? 0) > 0 || !m.online
        }

        List {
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
                    hubId: hub?.id ?? "",
                    boards: boards
                )
            }

            fireKeeperSection(model.fireKeeper, fleet: fleet, hubId: hub?.id ?? "")

            ForEach(visibleMachines, id: \.id) { machine in
                machineSection(
                    machine,
                    hub: hub,
                    fleet: fleet,
                    ledger: ledger,
                    duplicateNames: duplicateNames,
                    projectsById: projectsById,
                    soloSessions: soloByMachineId[machine.id]?.sessions ?? []
                )
            }

            if visibleMachines.isEmpty && visibleNeedEntries.isEmpty {
                Section {
                    ContentUnavailableView {
                        Label("还没有会话", systemImage: "flame")
                    } description: {
                        Text("点右下角「派活」给 Keeper 安排任务，或自己开一个会话。")
                    }
                }
                .listRowBackground(Color.clear)
            }
        }
        .listStyle(.insetGrouped)
        .bonfireTrayBackground()
        .listSectionSpacing(Space.xl)
        .contentMargins(.top, Space.xs, for: .scrollContent)
        .scrollPosition($scrollPosition)
        .onScrollGeometryChange(for: CGFloat.self) { $0.contentOffset.y } action: { _, y in
            if let sid = activeSpaceId { memory?.setAgentsScrollOffset(y, for: sid) }
        }
        .onChange(of: activeSpaceId, initial: true) { _, sid in
            if let sid, let saved = memory?.agentsScrollOffset(for: sid) {
                scrollPosition.scrollTo(y: saved)
            }
        }
        .onChange(of: rawNeedKeys) { _, _ in
            answeredStore.prune(against: rawNeedRows)
        }
        .motion(Motion.bouncy, value: allFilteredRows.count)
        .holdsFleets(hold, hubs)
        .refreshable { await hubs.refresh() }
        .navigationTitle(hub?.name ?? "Bonfire")
        .navigationBarTitleDisplayMode(.large)
        .toolbarTitleMenu {
            if hubs.hubs.count > 1 {
                ForEach(hubs.hubs) { h in
                    let isCurrent = h.id == activeSpaceId
                    let hasWaiting = !isCurrent && SpaceRules.hasWaiting(hub: h, hubs: hubs)
                    Button {
                        hubs.selectSpace(h.id)
                    } label: {
                        if isCurrent {
                            Label(h.name, systemImage: "checkmark")
                        } else if hasWaiting {
                            Label("\(h.name) · 有待答", systemImage: "circle.fill")
                        } else {
                            Text(h.name)
                        }
                    }
                }
            }
        }
        .toolbar {
            if let unhealthy = HomeLayoutRules.unhealthyWord(for: hub) {
                ToolbarItem(placement: .topBarLeading) {
                    Text(unhealthy)
                        .font(.dsXsMedium)
                        .foregroundStyle(Color.warning)
                        .padding(.horizontal, Space.md)
                        .padding(.vertical, Space.xs)
                        .background(Color.sunken, in: .capsule)
                        .accessibilityLabel("Firelink \(unhealthy)")
                }
            }
            ToolbarItem(placement: .topBarTrailing) {
                Button("设置", systemImage: "gearshape") {
                    nav.open(.settings)
                }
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
                HStack {
                    Spacer(minLength: 0)
                    dispatchButton
                }
                .padding(.trailing, Space.xl)
                .padding(.top, Space.sm)
                .padding(.bottom, Space.md)
            }
        }
        .motion(Motion.snappy, value: board.shape)
        .environment(board)
        .endConfirmation($ending, hubs: hubs, board: board)
        .removeProjectConfirmation($removingProject, inFlight: $removingProjectId, hubs: hubs, board: board)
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
                    HStack(spacing: Space.lg) {
                        HStateMark(kind: .idle, slot: true)
                            .accessibilityHidden(true)
                        Text("还有 \(overflowCount) 项")
                            .font(.dsBaseMedium.monospacedDigit())
                            .foregroundStyle(Color.textSecondary)
                        Spacer(minLength: 0)
                        Image(systemName: "chevron.right")
                            .font(.dsSmMedium)
                            .foregroundStyle(Color.textTertiary)
                            .accessibilityHidden(true)
                    }
                    .frame(minHeight: 36)
                    .contentShape(.rect)
                }
                .buttonStyle(.plain)
                .accessibilityLabel("还有 \(overflowCount) 项需要你处理")
                .accessibilityIdentifier("home.overflow")
            }
        } header: {
            HStack(spacing: Space.sm) {
                Text("需要你")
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
            .accessibilityLabel("需要你 \(totalCount)")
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
        let info = HomeLayoutRules.needDisplay(row, fleet: fleet, ledger: ledger)
        let escalationOwnerKey = row.kind == .escalation
            ? HomeLayoutRules.escalationContext(for: row, in: fleet)?.session.ref.key
            : nil
        let targetKey = escalationOwnerKey ?? row.interactionSessionId ?? row.targetSessionId
        let actionLabel = HomeLayoutRules.needActionLabel(for: row.kind)
        let isBusy = quickAllowBusy.contains(row.answeredKey)
        let isDone = quickAllowReceipt.contains(row.answeredKey)

        return HStack(spacing: Space.md) {
            Button {
                if row.kind == .board {
                    nav.open(HomeLayoutRules.boardRoute(for: row, hubId: hubId, boards: boards))
                } else {
                    nav.open(.session(hub: hubId, key: targetKey, openAtAsk: true))
                }
            } label: {
                BonfireRow(leadingSlot: .mark, title: info.title) {
                    HStateMark(kind: row.kind == .error ? .error : .asks, slot: true)
                        .accessibilityHidden(true)
                } subtitle: {
                    Text("\(info.whereLabel) · \(info.subtitle)")
                } trailing: {
                    EmptyView()
                }
            }
            .buttonStyle(.plain)
            .accessibilityElement(children: .ignore)
            .accessibilityLabel("\(info.title)，\(info.whereLabel)，\(info.subtitle)")
            .accessibilityAddTraits(.isButton)
            .accessibilityHint(row.kind == .board ? "打开看板" : "打开会话")
            .accessibilityIdentifier("home.need.\(row.decisionId)")

            if row.kind == .board {
                Button(actionLabel) {
                    nav.open(HomeLayoutRules.boardRoute(for: row, hubId: hubId, boards: boards))
                }
                .answerStyle(primary: false)
                .controlSize(.small)
                .fixedSize()
                .accessibilityLabel("查看看板 \(info.title)")
            } else if isDone {
                HStack(spacing: Space.xs) {
                    Image(systemName: "checkmark")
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
                .accessibilityLabel("允许这一次：\(info.subtitle)")
            } else {
                Button(actionLabel) {
                    actions.openDecision(activeSpaceId, row.decisionId)
                }
                .answerStyle(primary: false)
                .controlSize(.small)
                .fixedSize()
                .accessibilityLabel("\(actionLabel) \(info.title)")
                .accessibilityIdentifier("home.needAction.\(row.decisionId)")
            }
        }
    }

    private func needYouBatchRow(_ batch: InterruptedBatch, firstDecisionId: String) -> some View {
        let subtitle = batch.memberNamesSubtitle
        return HStack(spacing: Space.md) {
            Button {
                actions.openDecision(activeSpaceId, firstDecisionId)
            } label: {
                BonfireRow(leadingSlot: .mark, title: batch.headline) {
                    HStateMark(kind: .error, slot: true)
                        .accessibilityHidden(true)
                } subtitle: {
                    if !subtitle.isEmpty {
                        Text(subtitle)
                    }
                } trailing: {
                    EmptyView()
                }
            }
            .buttonStyle(.plain)
            .accessibilityElement(children: .ignore)
            .accessibilityLabel(subtitle.isEmpty ? batch.headline : "\(batch.headline)，\(subtitle)")
            .accessibilityAddTraits(.isButton)
            .accessibilityHint("打开决定面板处理")
            .accessibilityIdentifier("home.need.batch.\(batch.batchId)")

            Button("处理") {
                actions.openDecision(activeSpaceId, firstDecisionId)
            }
            .answerStyle(primary: false)
            .controlSize(.small)
            .fixedSize()
            .accessibilityLabel("处理 \(batch.headline)")
            .accessibilityIdentifier("home.needBatchAction.\(batch.batchId)")
        }
    }

    private func fireKeeperSection(_ fk: HomeModel.FireKeeper, fleet: Fleet, hubId: String) -> some View {
        let filamentState = HomeLayoutRules.fireKeeperFilamentState(fk, fleet: fleet)

        return Section {
            Button {
                nav.open(.fireKeeper(hubId: hubId))
            } label: {
                BonfireRow(leadingSlot: .avatar, title: HNames.fireKeeper) {
                    FireKeeperAvatar(size: RowLeadingSlot.avatar.width, hubId: hubId, strict: true)
                } subtitle: {
                    Text(HomeLayoutRules.fireKeeperSummary(fk, fleet: fleet))
                        .monospacedDigit()
                } trailing: {
                    if fk.working > 0 && !(fk.sessionId == nil && fleet.hiddenFireKeeper != nil) {
                        HStateMark(kind: .working, slot: true)
                            .accessibilityHidden(true)
                    } else {
                        Image(systemName: "chevron.right")
                            .font(.dsSmMedium)
                            .foregroundStyle(Color.textTertiary)
                            .accessibilityHidden(true)
                    }
                }
            }
            .buttonStyle(.plain)
            .accessibilityElement(children: .combine)
            .accessibilityLabel("\(HNames.fireKeeper)，\(HomeLayoutRules.fireKeeperSummary(fk, fleet: fleet))")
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
    private func machineSection(
        _ machine: HomeModel.Machine,
        hub: Hub?,
        fleet: Fleet,
        ledger: Bool,
        duplicateNames: Set<String>,
        projectsById: [String: Project],
        soloSessions: [HubSession]
    ) -> some View {
        let expanded = machineExpansion.isExpanded(machine.id, defaultExpanded: machine.expandedByDefault)
        let soloId = HSoloGroup.expansionId(for: machine.id)
        let soloExpanded = machineExpansion.isExpanded(soloId, defaultExpanded: false)
        let hubId = hub?.id ?? ""

        Section {
            if expanded {
                ForEach(machine.projects, id: \.id) { proj in
                    projectRow(
                        proj,
                        machine: machine,
                        hub: hub,
                        fleet: fleet,
                        ledger: ledger,
                        duplicateNames: duplicateNames,
                        project: projectsById[proj.id]
                    )
                }
                let soloCount = soloSessions.count
                if soloCount > 0 {
                    Button {
                        Motion.animate(Motion.snappy) {
                            machineExpansion.toggle(soloId, defaultExpanded: false)
                        }
                    } label: {
                        BonfireRow(leadingSlot: .avatar, title: "独行 \(soloCount)") {
                            RoundedRectangle(cornerRadius: RowLeadingSlot.avatar.width * 0.28, style: .continuous)
                                .fill(Color.sunken)
                                .overlay {
                                    Image(systemName: "circle.dashed")
                                        .resizable()
                                        .scaledToFit()
                                        .frame(width: 16, height: 16)
                                        .foregroundStyle(Color.textSecondary)
                                }
                                .frame(width: RowLeadingSlot.avatar.width, height: RowLeadingSlot.avatar.width)
                                .accessibilityHidden(true)
                        } subtitle: {
                            EmptyView()
                        } trailing: {
                            Image(systemName: "chevron.right")
                                .font(.dsSmMedium)
                                .foregroundStyle(Color.textTertiary)
                                .rotationEffect(.degrees(soloExpanded ? 90 : 0))
                                .accessibilityHidden(true)
                        }
                    }
                    .buttonStyle(.plain)
                    .contextMenu {
                        Button("查看全部独行会话", systemImage: "circle.dashed") {
                            nav.open(.solo)
                        }
                    }
                    .accessibilityLabel("独行 \(soloCount) 个会话")
                    .accessibilityValue(soloExpanded ? "已展开" : "已收起")
                    .accessibilityIdentifier("home.solo.\(machine.id)")
                    .accessibilityAction(named: "查看全部独行会话") {
                        nav.open(.solo)
                    }

                    if soloExpanded {
                        ForEach(soloSessions) { s in
                            HSoloRow(
                                hubs: hubs,
                                item: s,
                                card: hub?.fleet.userCard(s.session),
                                onOpen: { nav.open(.session(hub: s.hubId, key: s.session.ref.key)) }
                            )
                            .padding(.leading, RowDensity.phone.childIndent(for: .avatar))
                            .sessionActions(s, hubs: hubs, board: board, onEnd: { ending = $0 })
                        }
                        NavigationLink(value: Route.solo) {
                            Text("查看全部独行会话")
                                .font(.dsSmMedium)
                                .foregroundStyle(Color.textSecondary)
                                .padding(.leading, RowDensity.phone.childIndent(for: .avatar))
                        }
                    }
                }
            }
        } header: {
            HomeMachineHeader(
                machine: machine,
                expanded: expanded,
                toggle: {
                    Motion.animate(Motion.snappy) {
                        machineExpansion.toggle(machine.id, defaultExpanded: machine.expandedByDefault)
                    }
                },
                onDetails: {
                    if !hubId.isEmpty {
                        nav.open(.machine(hub: hubId, machine: machine.id))
                    }
                }
            )
        }
        .listRowBackground(Color.surface)
    }

    @ViewBuilder
    private func projectRow(
        _ proj: HomeModel.Project,
        machine: HomeModel.Machine,
        hub: Hub?,
        fleet: Fleet,
        ledger: Bool,
        duplicateNames: Set<String>,
        project: Project?
    ) -> some View {
        let baseSub = HomeLayoutRules.projectSubtitle(proj, fleet: fleet, machineId: machine.id)
        let disambig = duplicateNames.contains(proj.name)
            ? (project.map { AddProjectDisplay.disambiguator(for: $0, fleet: fleet) } ?? "")
            : ""
        let subtitle = disambig.isEmpty ? baseSub : "\(baseSub) · \(disambig)"
        let mark = proj.mark.stateMarkKind
        let isWorking = HomeLayoutRules.projectIsWorking(proj, fleet: fleet, machineId: machine.id)
        let pinKey = HomeLayoutRules.projectPinKey(for: proj, ledger: ledger)
        let pinned = (pins?.contains(pinKey) ?? false) || (ledger && (pins?.contains(proj.name) ?? false))
        let hubId = hub?.id ?? activeSpaceId
        let routeProjectId = HomeLayoutRules.projectRouteId(for: proj, ledger: ledger)

        NavigationLink(value: Route.project(proj.name, hubId: hubId, projectId: routeProjectId)) {
            BonfireRow(
                leadingSlot: .avatar,
                title: projectTitle(proj.name),
                titleColor: machine.online ? .textPrimary : .textTertiary
            ) {
                if let project {
                    ProjectFace(project: project, size: RowLeadingSlot.avatar.width)
                } else {
                    ProjectAvatar(name: proj.name, size: RowLeadingSlot.avatar.width)
                }
            } subtitle: {
                Text(subtitle)
            } trailing: {
                // design-system 7.1: name -> rolled-up mark -> task ring -> chevron.
                HStack(spacing: Space.sm) {
                    if mark != .idle {
                        HStateMark(kind: mark, slot: true)
                            .accessibilityHidden(true)
                    }
                    if let progress = proj.progress, progress.total > 0 {
                        TaskRing(done: progress.done, total: progress.total, working: isWorking)
                    }
                }
            }
        }
        .contextMenu {
            if let project {
                ProjectMenu(
                    project: project,
                    fleet: fleet,
                    canStartLeader: hub?.hasUserLeaders == true,
                    canRemove: hubs.canRemoveProject(project),
                    isRemoving: removingProjectId == project.projectId
                ) {
                    removingProject = project
                }
            }
        }
        .accessibilityAction(named: pinned ? "取消置顶" : "置顶") {
            Motion.animate(Motion.snappy) {
                if let pins {
                    if pins.contains(pinKey) {
                        pins.toggle(pinKey)
                    } else if ledger && pins.contains(proj.name) {
                        pins.toggle(proj.name)
                    } else {
                        pins.toggle(pinKey)
                    }
                }
            }
        }
        .accessibilityIdentifier("home.project.\(machine.id).\(proj.id)")
    }

    // MARK: - Prominent Dispatch Button (design-system 2.3, 7.1)

    private var dispatchButton: some View {
        Button {
            actions.askKeeper(KeeperAsk())
        } label: {
            Label("派活", systemImage: "plus")
                .font(.dsBaseMedium)
                .padding(.horizontal, Space.sm)
                .padding(.vertical, Space.xs)
        }
        .buttonStyle(.borderedProminent)
        .tint(.ink)
        .foregroundStyle(Color.onInk)
        .buttonBorderShape(.capsule)
        .shadow(color: Color.black.opacity(0.18), radius: 10, x: 0, y: 4)
        .accessibilityLabel("派活")
    }

    // MARK: - Quick Allow (design-system 7.1)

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
