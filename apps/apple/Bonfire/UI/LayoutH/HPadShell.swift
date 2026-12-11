import SwiftUI

/// Sidebar selection for Layout H on iPad / regular-width windows (docs/design-system.md 1, 7.1).
/// Mirrors the single Home sections directly in the sidebar without a duplicate 「Agents」 page.
enum HPadDestination: Hashable {
    case fireKeeper
    case project(name: String, hubId: String?, projectId: String?, tab: ProjectTab = .sessions)
    case session(hubId: String, key: String)
    /// A 需要你 row: the same session, opened scrolled to its pending question.
    case ask(hubId: String, key: String)
    case solo
    case machine(hubId: String, machineId: String)
    case board(hubId: String, envKey: String, column: String?)
    case plugins
    case settings

    /// The route that asks the session page to scroll to the pending question.
    var askRoute: Route? {
        if case .ask(let hubId, let key) = self { return .session(hub: hubId, key: key, openAtAsk: true) }
        return nil
    }

    /// What a space remembers: an ask row comes back as its session, not scrolled to the question again.
    var remembered: HPadDestination {
        if case .ask(let hubId, let key) = self { return .session(hubId: hubId, key: key) }
        return self
    }

    func activate(selection: inout HPadDestination?, nav: Navigator) {
        if selection == self {
            nav.path = []
        } else {
            selection = self
        }
    }

    func matchesProject(hubId: String, projectId: String?, name: String, defaultHubId: String? = nil) -> Bool {
        guard case let .project(destName, destHubId, destProjectId, _) = self else { return false }
        return ProjectRemoval.matchesProjectRoute(
            routeName: destName,
            routeHubId: destHubId,
            routeProjectId: destProjectId,
            hubId: hubId,
            projectId: projectId,
            name: name,
            defaultHubId: defaultHubId
        )
    }

    func matchesSolo(_ sessions: [HubSession]) -> Bool {
        guard case let .session(hubId, key) = self else { return false }
        return HSoloGroup.containsSession(sessions, hubId: hubId, key: key)
    }
}

/// List selection alone does not report a tap on the already selected row.
private struct HPadSidebarRow: ViewModifier {
    let destination: HPadDestination
    @Binding var selection: HPadDestination?
    @Environment(Navigator.self) private var nav

    func body(content: Content) -> some View {
        Button {
            destination.activate(selection: &selection, nav: nav)
        } label: {
            content
                .frame(maxWidth: .infinity, alignment: .leading)
                .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .tag(destination)
    }
}

/// Layout H on iPad (`sizeClass == .regular`): a balanced `NavigationSplitView`
/// whose sidebar mirrors the exact sections of the single phone Home
/// (需要你 -> Fire Keeper -> Machines with projects & 独行) (docs/design-system.md 1, 7.1).
struct HPadShell: View {
    let hubs: Hubs
    let updates: Updates
    let memory: SpaceViewMemory
    let starting: (String) -> Starting?

    @Environment(PinnedProjects.self) private var pins: PinnedProjects?
    @Environment(\.appActions) private var actions
    @State private var selection: HPadDestination? = .fireKeeper
    @State private var columns = NavigationSplitViewVisibility.all
    @State private var searchQuery = ""
    @State private var board = NoticeBoard()
    @State private var ending: HubSession?
    @State private var removingProject: Project?
    @State private var removingProjectId: String?
    @State private var machineExpansion = MachineGroupExpansion()

    private static let selectionTint = Color(uiColor: UIColor { traits in
        traits.userInterfaceStyle == .dark
            ? .systemGray3
            : UIColor(red: 0.88, green: 0.86, blue: 0.83, alpha: 1.0)
    })

    private var spaceId: String { hubs.activeHub?.id ?? "" }
    private var nav: Navigator { memory.navigator(for: spaceId) }
    private var asks: HAsks { memory.asks(for: spaceId) }
    private var answeredStore: AnsweredNeedsStore { memory.answeredNeeds(for: spaceId) }

    var body: some View {
        @Bindable var boundNav = nav
        NavigationSplitView(columnVisibility: $columns) {
            sidebar
                .navigationSplitViewColumnWidth(min: 280, ideal: 320, max: 380)
                .safeAreaInset(edge: .bottom) {
                    if let n = board.current {
                        NoticeLine(kind: n.kind, text: n.text, action: n.action)
                            .font(.dsSm)
                            .noticeSurface()
                            .contentShape(.rect)
                            .onTapGesture { if n.kind != .progress { board.clear() } }
                            .padding(.horizontal, Space.xl).padding(.bottom, Space.md)
                            .motionTransition(.blurReplace)
                            .id(n.id)
                    }
                }
                .motion(Motion.snappy, value: board.shape)
        } detail: {
            NavigationStack(path: $boundNav.path) {
                detailRoot
                    .navigationDestination(for: Route.self) { route in
                        padRouteView(route)
                    }
            }
        }
        .navigationSplitViewStyle(.balanced)
        .environment(nav)
        .environment(asks)
        .environment(board)
        .onDisappear { memory.cancelAllClears() }
        .onAppear {
            selection = AppRouting.resolvePadInitialSelection(spaceId: spaceId, nav: nav, memory: memory)
        }
        .onChange(of: spaceId) { oldId, newId in
            if !oldId.isEmpty, let sel = selection {
                memory.setPadDestination(sel.remembered, for: oldId)
            }
            searchQuery = ""
            let nextNav = memory.navigator(for: newId)
            selection = AppRouting.resolvePadInitialSelection(spaceId: newId, nav: nextNav, memory: memory)
        }
        .onChange(of: nav.detail, initial: true) { _, route in
            guard let route else { return }
            if let dest = AppRouting.padDestination(for: route) {
                selection = dest
                if !spaceId.isEmpty {
                    memory.setPadDestination(dest.remembered, for: spaceId)
                }
                nav.path = []
            } else {
                nav.path = [route]
            }
            nav.detail = nil
        }
        .onChange(of: nav.lastClosedProject) { _, closed in
            guard let closed, closed.hubId == spaceId else { return }
            if let sel = selection,
               sel.matchesProject(hubId: closed.hubId, projectId: closed.projectId, name: closed.name, defaultHubId: spaceId) {
                selection = .fireKeeper
                if !spaceId.isEmpty {
                    memory.setPadDestination(.fireKeeper, for: spaceId)
                }
            }
        }
        .endConfirmation($ending, hubs: hubs, board: board)
        .removeProjectConfirmation($removingProject, inFlight: $removingProjectId, hubs: hubs, board: board) { removed in
            let targetHub = removed.hubId ?? spaceId
            memory.didRemoveProject(hubId: targetHub, projectId: removed.projectId, name: removed.name)
        }
    }

    private var sidebar: some View {
        let activeHub = hubs.activeHub
        let fleet = activeHub?.fleet ?? Fleet()
        let ledger = activeHub.map { $0.hasLedger || !fleet.projects.isEmpty } ?? false
        let stale = activeHub.map { $0.demo ? $0.debugOffline : $0.isStale } ?? false
        let pinnedSet = Set(pins?.names ?? [])
        let model = hubs.homeModel(for: spaceId, pinned: pinnedSet)
        let rawNeedRows = model.needYou.visible + model.needYou.overflow
        let rawNeedKeys = rawNeedRows.map(\.answeredKey)
        let filteredNeedYou = HomeLayoutRules.filterNeedYou(model.needYou, answered: answeredStore.keys)
        let allFilteredRows = filteredNeedYou.visible + filteredNeedYou.overflow
        let groupedNeedEntries = HomeLayoutRules.groupNeedRows(
            allFilteredRows,
            fleet: fleet,
            hubId: spaceId,
            stale: stale
        )
        let visibleNeedEntries = Array(groupedNeedEntries.prefix(3))
        let overflowNeedEntries = Array(groupedNeedEntries.dropFirst(3))
        let overflowCount = overflowNeedEntries.reduce(0) { sum, entry in
            switch entry {
            case .row: sum + 1
            case .batch(let b, _): sum + b.totalCount
            }
        }
        let firstOverflowId = overflowNeedEntries.compactMap(\.firstDecisionId).first
        let banner = HomeLayoutRules.primaryBanner(for: activeHub)
        let allProjects = hubs.projects(hubId: spaceId)
        let duplicateNames = AddProjectDisplay.duplicateNames(in: allProjects)
        let projectsById = Dictionary(uniqueKeysWithValues: allProjects.compactMap { p -> (String, Project)? in
            let key = ledger ? (p.projectId?.nonEmpty ?? p.name) : p.name
            return (key, p)
        })
        let listed = hubs.listed(hubId: spaceId)
        let listedByKey = Dictionary(uniqueKeysWithValues: listed.map { ($0.session.ref.key, $0) })
        let boards = hubs.boards(hubId: spaceId)
        let machines = activeHub.map { h in hubs.machines(h, h.fleet) } ?? []
        let soloByMachineId = Dictionary(uniqueKeysWithValues: model.machines.map { m in
            (m.id, HomeLayoutRules.soloSummary(for: m, listedByKey: listedByKey))
        })
        let visibleMachines = model.machines.filter { m in
            !m.projects.isEmpty || (soloByMachineId[m.id]?.count ?? 0) > 0 || !m.online
        }
        let query = searchQuery.trimmingCharacters(in: .whitespacesAndNewlines)

        return List(selection: $selection) {
            if let activeHub, SpaceRules.shouldShowSwitcher(hubCount: hubs.hubs.count) {
                Section {
                    HSpaceSwitcher(hubs: hubs, active: activeHub, onSelect: { switchSpace($0) },
                                   onEditAppearance: { openFromSidebar(.spaceSettings(hub: $0)) })
                }
                .tint(Color("AccentColor"))
            }

            if !query.isEmpty {
                searchResultsSection(query: query, projects: allProjects, listed: listed, machines: machines)
            } else {
                if let banner {
                    sidebarBannerSection(banner)
                }

                if !visibleNeedEntries.isEmpty {
                    let total = allFilteredRows.count
                    Section {
                        ForEach(visibleNeedEntries) { entry in
                            switch entry {
                            case .row(let row):
                                needYouSidebarRow(row, fleet: fleet, ledger: ledger, hubId: spaceId, boards: boards)
                            case .batch(let batch, let firstDecisionId):
                                needYouBatchSidebarRow(batch, firstDecisionId: firstDecisionId, spaceId: spaceId)
                            }
                        }
                        if overflowCount > 0 {
                            Button {
                                actions.openDecision(spaceId, firstOverflowId)
                            } label: {
                                HStack(spacing: Space.md) {
                                    HStateMark(kind: .idle, slot: true)
                                        .accessibilityHidden(true)
                                    Text("还有 \(overflowCount) 项")
                                        .font(.dsSmMedium.monospacedDigit())
                                        .foregroundStyle(Color.textSecondary)
                                    Spacer(minLength: 0)
                                    Image(systemName: "chevron.right")
                                        .font(.dsXsMedium)
                                        .foregroundStyle(Color.textTertiary)
                                }
                                .contentShape(.rect)
                            }
                            .buttonStyle(.plain)
                            .accessibilityIdentifier("home.overflow")
                        }
                    } header: {
                        HStack(spacing: Space.sm) {
                            Text("需要你")
                                .font(.sectionLabel)
                            Text("\(total)")
                                .font(.badgeCount)
                                .foregroundStyle(.white)
                                .padding(.horizontal, Space.sm)
                                .padding(.vertical, Space.xxs)
                                .background(StateTone.needsYouBadge, in: .capsule)
                        }
                        .textCase(nil)
                        .accessibilityElement(children: .combine)
                        .accessibilityLabel("需要你 \(total)")
                        .accessibilityIdentifier("home.needs")
                    }
                }

                Section {
                    BonfireRow(
                        leadingSlot: .avatarCompact,
                        density: .compact,
                        title: HNames.fireKeeper,
                        titleLineLimit: 1
                    ) {
                        FireKeeperAvatar(size: RowLeadingSlot.avatarCompact.width, hubId: spaceId, strict: true)
                    } subtitle: {
                        Text(HomeLayoutRules.fireKeeperSummary(model.fireKeeper, fleet: fleet))
                            .monospacedDigit()
                            .lineLimit(1)
                    } trailing: {
                        if model.fireKeeper.working > 0 && !(model.fireKeeper.sessionId == nil && fleet.hiddenFireKeeper != nil) {
                            HStateMark(kind: .working, size: 9, slot: true)
                                .accessibilityHidden(true)
                        }
                    }
                    .accessibilityElement(children: .combine)
                    .accessibilityLabel("\(HNames.fireKeeper)，\(HomeLayoutRules.fireKeeperSummary(model.fireKeeper, fleet: fleet))")
                    .modifier(sidebarRow(.fireKeeper))
                    .accessibilityIdentifier("home.keeper")
                }

                ForEach(visibleMachines, id: \.id) { m in
                    let expanded = machineExpansion.isExpanded(m.id, defaultExpanded: m.expandedByDefault)
                    let soloId = HSoloGroup.expansionId(for: m.id)
                    let soloSummary = soloByMachineId[m.id] ?? (count: 0, sessions: [])
                    let soloList = soloSummary.sessions
                    let soloCount = soloSummary.count
                    let soloDefaultExpanded = selection?.matchesSolo(soloList) ?? false
                    let soloExpanded = machineExpansion.isExpanded(soloId, defaultExpanded: soloDefaultExpanded)

                    Section {
                        if expanded {
                            ForEach(m.projects, id: \.id) { proj in
                                projectSidebarRow(
                                    proj,
                                    machine: m,
                                    fleet: fleet,
                                    ledger: ledger,
                                    duplicateNames: duplicateNames,
                                    project: projectsById[proj.id],
                                    activeHub: activeHub
                                )
                            }
                            if soloCount > 0 {
                                Button {
                                    Motion.animate(Motion.snappy) {
                                        machineExpansion.toggle(soloId, defaultExpanded: soloDefaultExpanded)
                                    }
                                } label: {
                                    BonfireRow(
                                        leadingSlot: .avatarCompact,
                                        density: .compact,
                                        title: "独行 \(soloCount)",
                                        titleLineLimit: 1
                                    ) {
                                        RoundedRectangle(cornerRadius: RowLeadingSlot.avatarCompact.width * 0.28, style: .continuous)
                                            .fill(Color.sunken)
                                            .overlay {
                                                Image(systemName: "circle.dashed")
                                                    .resizable()
                                                    .scaledToFit()
                                                    .frame(width: 14, height: 14)
                                                    .foregroundStyle(Color.textSecondary)
                                            }
                                            .frame(width: RowLeadingSlot.avatarCompact.width, height: RowLeadingSlot.avatarCompact.width)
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
                                .accessibilityIdentifier("home.solo.\(m.id)")
                                .contextMenu {
                                    Button("查看全部独行会话", systemImage: "circle.dashed") {
                                        selection = .solo
                                    }
                                }

                                if soloExpanded {
                                    ForEach(soloList) { s in
                                        soloSidebarRow(s)
                                    }
                                    Text("查看全部独行会话")
                                        .font(.dsXsMedium)
                                        .foregroundStyle(Color.textSecondary)
                                        .padding(.leading, RowDensity.compact.childIndent(for: .avatarCompact))
                                        .modifier(sidebarRow(.solo))
                                }
                            }
                        }
                    } header: {
                        HomeMachineHeader(
                            machine: m,
                            expanded: expanded,
                            toggle: {
                                Motion.animate(Motion.snappy) {
                                    machineExpansion.toggle(m.id, defaultExpanded: m.expandedByDefault)
                                }
                            },
                            onDetails: {
                                if !spaceId.isEmpty {
                                    selection = .machine(hubId: spaceId, machineId: m.id)
                                }
                            }
                        )
                    }
                }
            }
        }
        .tint(Self.selectionTint)
        .listStyle(.sidebar)
        .searchable(text: $searchQuery, prompt: "搜索项目、会话、电脑")
        .navigationTitle(activeHub?.name ?? "Bonfire")
        .toolbar {
            ToolbarItemGroup(placement: .topBarTrailing) {
                Button("派活", systemImage: "plus") { actions.askKeeper(KeeperAsk()) }
                Button("设置", systemImage: "gearshape") { selection = .settings }
            }
        }
        .tint(Color.ink)
        .onChange(of: rawNeedKeys) { _, _ in
            answeredStore.prune(against: rawNeedRows)
        }
        .onChange(of: selection) { _, next in
            if let next, !spaceId.isEmpty {
                memory.setPadDestination(next.remembered, for: spaceId)
            }
            if let ask = next?.askRoute { nav.requestAsk(ask) }
            nav.path = []
        }
    }

    @ViewBuilder
    private func sidebarBannerSection(_ banner: HomeBanner) -> some View {
        Section {
            switch banner {
            case .unreachable(let info):
                HSpaceStatusBar(banner: info) { hubs.reconnect(info.hubId) }
                    .listRowInsets(EdgeInsets())
            case .pairRequest(let hubId, let count, let first):
                Button {
                    actions.openPairApproval(.hubRequest(hubId: hubId, requestId: first.requestID, prefetched: first))
                } label: {
                    NoticeLine(
                        kind: .warning,
                        text: count > 1 ? "有 \(count) 个待批登录请求" : "有待批登录请求",
                        goes: true
                    )
                    .font(.dsSm)
                }
                .buttonStyle(.plain)
            case .pluginApproval(_, let text):
                Button {
                    selection = .plugins
                } label: {
                    NoticeLine(kind: .warning, text: text, goes: true)
                        .font(.dsSm)
                }
                .buttonStyle(.plain)
            }
        }
    }

    private func sidebarRow(_ destination: HPadDestination) -> HPadSidebarRow {
        HPadSidebarRow(destination: destination, selection: $selection)
    }

    private func needYouSidebarRow(
        _ row: HomeModel.NeedRow,
        fleet: Fleet,
        ledger: Bool,
        hubId: String,
        boards: [BoardEntry]
    ) -> some View {
        let info = HomeLayoutRules.needDisplay(row, fleet: fleet, ledger: ledger)
        let destination: HPadDestination = {
            if row.kind == .board {
                let entry = boards.first(where: { $0.envKey == row.targetSessionId })
                return .board(hubId: hubId, envKey: row.targetSessionId, column: entry?.column)
            }
            let escalationOwnerKey = row.kind == .escalation
                ? HomeLayoutRules.escalationContext(for: row, in: fleet)?.session.ref.key
                : nil
            let targetKey = escalationOwnerKey ?? row.interactionSessionId ?? row.targetSessionId
            return .ask(hubId: hubId, key: targetKey)
        }()
        let isInterrupted = row.kind == .error && fleet.sessions[row.targetSessionId]?.isInterruptedTrouble == true
        return HStack(spacing: Space.sm) {
            BonfireRow(
                leadingSlot: .mark,
                density: .compact,
                title: info.title,
                titleLineLimit: 1
            ) {
                HStateMark(kind: row.kind == .error ? .error : .asks, slot: true)
                    .accessibilityHidden(true)
            } subtitle: {
                Text("\(info.whereLabel) · \(info.subtitle)").lineLimit(1)
            } trailing: {
                EmptyView()
            }
            .accessibilityElement(children: .combine)
            .accessibilityLabel("\(info.title)，\(info.whereLabel)，\(info.subtitle)")
            .modifier(sidebarRow(destination))
            .accessibilityIdentifier("home.need.\(row.decisionId)")

            if isInterrupted {
                Button("处理") {
                    actions.openDecision(hubId, row.decisionId)
                }
                .answerStyle(primary: false)
                .controlSize(.small)
                .fixedSize()
                .accessibilityLabel("处理 \(info.title)")
            }
        }
    }

    private func needYouBatchSidebarRow(_ batch: InterruptedBatch, firstDecisionId: String, spaceId: String) -> some View {
        let subtitle = batch.memberNamesSubtitle
        return HStack(spacing: Space.sm) {
            Button {
                actions.openDecision(spaceId, firstDecisionId)
            } label: {
                BonfireRow(
                    leadingSlot: .mark,
                    density: .compact,
                    title: batch.headline,
                    titleLineLimit: 1
                ) {
                    HStateMark(kind: .error, slot: true)
                        .accessibilityHidden(true)
                } subtitle: {
                    if !subtitle.isEmpty {
                        Text(subtitle).lineLimit(1)
                    }
                } trailing: {
                    EmptyView()
                }
            }
            .buttonStyle(.plain)
            .accessibilityElement(children: .ignore)
            .accessibilityLabel(subtitle.isEmpty ? batch.headline : "\(batch.headline)，\(subtitle)")
            .accessibilityAddTraits(.isButton)
            .accessibilityIdentifier("home.need.batch.\(batch.batchId)")

            Button("处理") {
                actions.openDecision(spaceId, firstDecisionId)
            }
            .answerStyle(primary: false)
            .controlSize(.small)
            .fixedSize()
            .accessibilityLabel("处理 \(batch.headline)")
        }
    }

    private func projectSidebarRow(
        _ proj: HomeModel.Project,
        machine: HomeModel.Machine,
        fleet: Fleet,
        ledger: Bool,
        duplicateNames: Set<String>,
        project: Project?,
        activeHub: Hub?
    ) -> some View {
        let baseSub = HomeLayoutRules.projectSubtitle(proj, fleet: fleet, machineId: machine.id)
        let disambig = duplicateNames.contains(proj.name)
            ? (project.map { AddProjectDisplay.disambiguator(for: $0, fleet: fleet) } ?? "")
            : ""
        let sub = disambig.isEmpty ? baseSub : "\(baseSub) · \(disambig)"
        let mark = proj.mark.stateMarkKind
        let isWorking = HomeLayoutRules.projectIsWorking(proj, fleet: fleet, machineId: machine.id)
        let routeProjectId = HomeLayoutRules.projectRouteId(for: proj, ledger: ledger)
        return BonfireRow(
            leadingSlot: .avatarCompact,
            density: .compact,
            title: projectTitle(proj.name),
            titleColor: machine.online ? .textPrimary : .textTertiary,
            titleLineLimit: 1
        ) {
            if let project {
                ProjectFace(project: project, size: RowLeadingSlot.avatarCompact.width)
            } else {
                ProjectAvatar(name: proj.name, size: RowLeadingSlot.avatarCompact.width)
            }
        } subtitle: {
            Text(sub).lineLimit(1)
        } trailing: {
            // design-system 7.1: name -> rolled-up mark -> ember task ring.
            HStack(spacing: Space.xs) {
                if mark != .idle {
                    HStateMark(kind: mark, size: 9, slot: true)
                        .accessibilityHidden(true)
                }
                if let progress = proj.progress, progress.total > 0 {
                    TaskRing(done: progress.done, total: progress.total, working: isWorking)
                }
            }
        }
        .accessibilityElement(children: .combine)
        .accessibilityLabel("\(projectTitle(proj.name))，\(sub)" + (mark == .idle ? "" : "，\(mark.label)"))
        .contextMenu {
            if let project {
                ProjectMenu(
                    project: project,
                    fleet: activeHub?.fleet,
                    canStartLeader: activeHub?.hasUserLeaders == true,
                    canRemove: hubs.canRemoveProject(project),
                    isRemoving: removingProjectId == project.projectId
                ) {
                    removingProject = project
                }
            }
        }
        .modifier(sidebarRow(.project(name: proj.name, hubId: activeHub?.id ?? spaceId, projectId: routeProjectId)))
        .accessibilityIdentifier("home.project.\(machine.id).\(proj.id)")
    }

    private func soloSidebarRow(_ s: HubSession) -> some View {
        let state = hStateMark(for: s)
        let detail = s.nowLine.isEmpty ? agentLabel(s.session.agent) : s.nowLine
        return BonfireRow(
            leadingSlot: .avatarCompact,
            density: .compact,
            title: s.goal,
            titleLineLimit: 1
        ) {
            SessionFace(hubId: s.hubId, session: s.session, project: s.project, size: 24)
                .accessibilityHidden(true)
        } subtitle: {
            if !detail.isEmpty {
                Text(detail).lineLimit(1)
            }
        } trailing: {
            if state != .idle {
                HStateMark(kind: state, size: 9, slot: true)
                    .accessibilityHidden(true)
            }
        }
        .padding(.leading, RowDensity.compact.childIndent(for: .avatarCompact))
        .accessibilityElement(children: .combine)
        .accessibilityLabel("\(s.goal)" + (state == .idle ? "" : "，\(state.label)"))
        .modifier(sidebarRow(.session(hubId: s.hubId, key: s.session.ref.key)))
        .sessionActions(s, hubs: hubs, board: board, onEnd: { ending = $0 })
    }

    @ViewBuilder
    private func searchResultsSection(query: String, projects: [Project], listed: [HubSession], machines: [Bonfire_V1_Machine]) -> some View {
        let res = SpaceRules.search(query: query, projects: projects, sessions: listed, machines: machines)
        if res.isEmpty {
            ContentUnavailableView.search(text: query)
        } else {
            if !res.projects.isEmpty {
                Section("项目") {
                    ForEach(res.projects) { p in
                        HStack(spacing: Space.md) {
                            ProjectFace(project: p, size: 26)
                            Text(projectTitle(p.name)).font(.rowTitle).lineLimit(1)
                        }
                        .modifier(sidebarRow(.project(name: p.name, hubId: p.hubId, projectId: p.projectId)))
                    }
                }
            }
            if !res.sessions.isEmpty {
                Section("会话") {
                    ForEach(res.sessions.prefix(30)) { s in
                        Button {
                            openFromSidebar(.session(hub: s.hubId, key: s.session.ref.key))
                        } label: {
                            VStack(alignment: .leading, spacing: Space.xxs) {
                                Text(s.session.displayTitle).font(.rowTitle).foregroundStyle(Color.textPrimary).lineLimit(1)
                                Text(projectTitle(s.project)).font(.dsXs).foregroundStyle(Color.textSecondary).lineLimit(1)
                            }
                        }
                    }
                }
            }
            if !res.machines.isEmpty {
                Section("电脑") {
                    ForEach(res.machines, id: \.machineID) { m in
                        Label(m.name, systemImage: "desktopcomputer")
                            .modifier(sidebarRow(.machine(hubId: spaceId, machineId: m.machineID)))
                    }
                }
            }
        }
    }

    @ViewBuilder
    private func padRouteView(_ route: Route) -> some View {
        switch route {
        case .project(let name, let at, let hubId, let projectId, .sessions):
            HProjectPage(hubs: hubs, name: name, at: at, hubId: hubId ?? spaceId, projectId: projectId)
        default:
            RouteView(hubs: hubs, route: route, wide: true, updates: updates, starting: starting)
        }
    }

    @ViewBuilder
    private var detailRoot: some View {
        // Single unreachable banner lives in sidebarBannerSection (design-system 2.3).
        Group {
            switch selection ?? .fireKeeper {
            case .fireKeeper:
                HFireKeeperPage(hubs: hubs, spaceId: spaceId)
                    .id("fk|\(spaceId)")
            case .project(let name, let hubId, let projectId, let tab):
                if tab == .sessions {
                    HProjectPage(hubs: hubs, name: name, hubId: hubId ?? spaceId, projectId: projectId)
                        .id("hproj|\(hubId ?? spaceId)|\(projectId ?? name)")
                } else {
                    ProjectPage(hubs: hubs, name: name, hubId: hubId, projectId: projectId, initialTab: tab)
                        .id("\(hubId ?? spaceId)|\(projectId ?? name)|\(tab.rawValue)")
                }
            case .session(let hubId, let key), .ask(let hubId, let key):
                if let hub = hubs.hub(hubId) {
                    SessionPage(hubs: hubs, hub: hub, key: key, wide: true)
                        .id("session|\(hubId)|\(key)")
                } else {
                    ContentUnavailableView("这个 Firelink 已经移除了", systemImage: "circle.dashed")
                }
            case .solo:
                HSoloAllPage(hubs: hubs, spaceId: spaceId)
                    .id("solo|\(spaceId)")
            case .machine(let hubId, let machineId):
                MachinePage(hubs: hubs, hubId: hubId, machineId: machineId)
                    .id("\(hubId)|\(machineId)")
            case .board(let hubId, let envKey, let column):
                BoardPage(hubs: hubs, hubId: hubId, envKey: envKey, column: column, wide: true)
                    .id("board|\(hubId)|\(envKey)|\(column ?? "")")
            case .plugins:
                PluginsPage(hubs: hubs, initialHubId: spaceId)
                    .id("plugins|\(spaceId)")
            case .settings:
                HomeSettingsPage(hubs: hubs, updates: updates, spaceId: spaceId)
                    .id("settings|\(spaceId)")
            }
        }
    }

    private func switchSpace(_ id: String) {
        guard id != spaceId else { return }
        if let sel = selection { memory.setPadDestination(sel.remembered, for: spaceId) }
        hubs.selectSpace(id)
    }

    private func openFromSidebar(_ r: Route) {
        nav.path = [r]
    }
}
