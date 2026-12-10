import SwiftUI

/// Sidebar selection for Layout H on iPad / regular-width windows (docs/layout.md §12.3, §12.7).
enum HPadDestination: Hashable {
    case fireKeeper
    case agents
    case project(name: String, hubId: String?, projectId: String?, tab: ProjectTab = .sessions)
    case session(hubId: String, key: String)
    /// A 需要你 row: the same session, opened scrolled to its pending question
    /// (docs/layout.md 12.1). Its own tag so only that row is highlighted.
    case ask(hubId: String, key: String)
    case solo
    case machine(hubId: String, machineId: String)
    case plugins

    /// The route that asks the session page to scroll to the pending question.
    var askRoute: Route? {
        if case .ask(let hubId, let key) = self { return .session(hub: hubId, key: key, openAtAsk: true) }
        return nil
    }

    /// What a space remembers: an ask row comes back as its session, not
    /// scrolled to the question again.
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
/// scoped to the active space (docs/spaces.md §3.1, docs/layout.md §12.3, §12.7; ui-guidelines 8.7).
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
    @State private var removingProject: Project?
    @State private var removingProjectId: String?
    /// R4 machine-group fold state for the sidebar project/solo groups.
    @State private var machineExpansion = MachineGroupExpansion()

    /// The selected row's fill. The accent is near black in light and near
    /// white in dark, but the selected row's text is white either way: in
    /// dark the fill is a gray the white text reads on.
    private static let selectionTint = Color(uiColor: UIColor { traits in
        traits.userInterfaceStyle == .dark ? .systemGray3 : UIColor(named: "AccentColor") ?? .label
    })

    private var spaceId: String { hubs.activeHub?.id ?? "" }
    private var nav: Navigator { memory.navigator(for: spaceId) }
    private var asks: HAsks { memory.asks(for: spaceId) }

    var body: some View {
        @Bindable var boundNav = nav
        NavigationSplitView(columnVisibility: $columns) {
            sidebar
                .navigationSplitViewColumnWidth(min: 280, ideal: 320, max: 380)
                .safeAreaInset(edge: .bottom) {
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
                .animation(.snappy, value: board.shape)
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
        .onDisappear { memory.cancelAllClears() }
        .onAppear {
            #if DEBUG
            if ProcessInfo.processInfo.environment["BONFIRE_DEMO_PAGE"] == "agents" {
                selection = .agents
                return
            }
            #endif
            selection = memory.padDestination(for: spaceId)
        }
        .onChange(of: spaceId) { oldId, newId in
            if !oldId.isEmpty, let sel = selection {
                memory.setPadDestination(sel.remembered, for: oldId)
            }
            searchQuery = ""
            selection = memory.padDestination(for: newId)
        }
        .onChange(of: nav.detail, initial: true) { _, route in
            guard let route else { return }
            switch route {
            case .project(let name, _, let hubId, let projectId, let tab):
                selection = .project(name: name, hubId: hubId, projectId: projectId, tab: tab)
                nav.path = []
            case .session(let hubId, let key, _):
                selection = .session(hubId: hubId, key: key)
                nav.path = []
            case .solo:
                selection = .solo
                nav.path = []
            default:
                nav.path = [route]
            }
            nav.detail = nil
        }
        .onChange(of: nav.lastClosedProject) { _, closed in
            guard let closed, closed.hubId == spaceId else { return }
            if let sel = selection,
               sel.matchesProject(hubId: closed.hubId, projectId: closed.projectId, name: closed.name, defaultHubId: spaceId) {
                selection = .agents
                if !spaceId.isEmpty {
                    memory.setPadDestination(.agents, for: spaceId)
                }
            }
        }
        .removeProjectConfirmation($removingProject, inFlight: $removingProjectId, hubs: hubs, board: board, nav: nav) { removed in
            let targetHub = removed.hubId ?? spaceId
            memory.didRemoveProject(hubId: targetHub, projectId: removed.projectId, name: removed.name)
        }
    }

    private var sidebar: some View {
        let activeHub = hubs.activeHub
        let listed = hubs.listed(hubId: spaceId)
        let home = HHome(listed, includeStale: true) { s in
            hubs.hub(s.hubId)?.fleet.userCard(s.session)
        }
        let allProjects = hubs.projects(hubId: spaceId)
        let pinnedSet = Set(pins?.names ?? [])
        let projects = HHome.visibleProjects(from: allProjects, pinned: pinnedSet)
        let askingCount = home.asking + (activeHub?.visiblePairRequests.count ?? 0)
        let machines = activeHub.map { h in hubs.machines(h, h.fleet) } ?? []
        // R4: machine-first groups for the sidebar, projects and solo sessions
        // together, with the same ordering/fold persistence as the phone lists.
        let machineGroups: [MachineGroup] = activeHub.map { h in
            MachineGroups.build(hubId: spaceId, fleet: h.fleet, projects: projects, sessions: listed) {
                hubs.shows(h, machineID: $0)
            }
        } ?? []
        let visibleMachineGroups = machineGroups.filter { !$0.projects.isEmpty || !$0.solo.isEmpty }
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
                Section {
                    HStack(spacing: 10) {
                        FireKeeperAvatar(size: 24, hubId: spaceId, strict: true)
                        Text(HNames.fireKeeper)
                    }
                    .modifier(sidebarRow(.fireKeeper))
                    HStack(spacing: 8) {
                        Image(systemName: "person.2")
                            .foregroundStyle(.secondary)
                            .frame(width: 24)
                            .accessibilityHidden(true)
                        Text(HNames.agents)
                        Spacer(minLength: 0)
                        if askingCount > 0 {
                            HStateMark(kind: .asks, size: 9)
                                .accessibilityHidden(true)
                        }
                    }
                    .accessibilityElement(children: .combine)
                    .accessibilityLabel(askingCount > 0 ? "\(HNames.agents)，\(askSpoken(askingCount))" : HNames.agents)
                    .modifier(sidebarRow(.agents))
                }

                if !home.needYou.isEmpty {
                    Section {
                        ForEach(home.needYou) { item in
                            let target = item.worker ?? item.session
                            HStack(spacing: 10) {
                                HStateMark(kind: .asks, size: 10)
                                    .accessibilityHidden(true)
                                VStack(alignment: .leading, spacing: 1) {
                                    Text(item.title).lineLimit(1)
                                    Text(item.subtitle)
                                        .font(.caption)
                                        .foregroundStyle(.secondary)
                                        .lineLimit(1)
                                }
                            }
                            .accessibilityElement(children: .combine)
                            .accessibilityLabel("\(item.title)，\(item.whereLabel)，\(item.question)，\(HStateMarkKind.asks.label)")
                            .modifier(sidebarRow(.ask(hubId: target.hubId, key: target.session.ref.key)))
                        }
                    } header: {
                        HStack(spacing: 6) {
                            Text("需要你")
                            Text("\(home.needYou.count)")
                                .font(.caption2.weight(.semibold).monospacedDigit())
                                .foregroundStyle(.white)
                                .padding(.horizontal, 6)
                                .padding(.vertical, 1)
                                .background(StateTone.needsYouBadge, in: .capsule)
                        }
                        .textCase(nil)
                        .accessibilityElement(children: .combine)
                        .accessibilityLabel("需要你 \(home.needYou.count)")
                    }
                }

                let canAdd = hubs.canAddProject(in: spaceId)
                let duplicateNames = AddProjectDisplay.duplicateNames(in: projects)
                ForEach(visibleMachineGroups) { g in
                    let defaultExpanded = g.id == visibleMachineGroups.first?.id
                    let expanded = machineExpansion.isExpanded(g.id, defaultExpanded: defaultExpanded)
                    Section {
                        if expanded {
                            ForEach(g.projects) { p in
                                let state = projectTreeState(for: p, children: home.sections.children)
                                let parts = HProjectParts(project: p, children: home.sections.children)
                                let disambig = duplicateNames.contains(p.name)
                                    ? AddProjectDisplay.disambiguator(for: p, fleet: activeHub?.fleet)
                                    : (p.machines.count > 1 ? p.machines.joined(separator: " · ") : "")
                                let sub = disambig.isEmpty ? parts.subtitle : "\(parts.subtitle) · \(disambig)"
                                HStack(spacing: 10) {
                                    ProjectFace(project: p, size: 28)
                                    VStack(alignment: .leading, spacing: 1) {
                                        Text(projectTitle(p.name))
                                            .fontWeight(state == .unseen ? .semibold : .regular)
                                            .lineLimit(1)
                                        Text(sub)
                                            .font(.caption)
                                            .foregroundStyle(.secondary)
                                            .lineLimit(1)
                                    }
                                    Spacer(minLength: 4)
                                    if state != .idle {
                                        HStateMark(kind: state, size: 9)
                                            .accessibilityHidden(true)
                                    }
                                }
                                .accessibilityElement(children: .combine)
                                .accessibilityLabel("\(projectTitle(p.name))，\(sub)" + (state == .idle ? "" : "，\(state.label)"))
                                .contextMenu {
                                    ProjectMenu(
                                        project: p,
                                        fleet: activeHub?.fleet,
                                        canStartLeader: activeHub?.hasUserLeaders == true,
                                        canRemove: hubs.canRemoveProject(p),
                                        isRemoving: removingProjectId == p.projectId
                                    ) {
                                        removingProject = p
                                    }
                                }
                                .modifier(sidebarRow(.project(name: p.name, hubId: p.hubId, projectId: p.projectId)))
                            }
                            if !g.solo.isEmpty {
                                let soloId = HSoloGroup.expansionId(for: g.id)
                                let soloDefaultExpanded = selection?.matchesSolo(g.solo) ?? false
                                let soloExpanded = machineExpansion.isExpanded(soloId, defaultExpanded: soloDefaultExpanded)
                                let soloSummary = HSoloGroup(sessions: g.solo, children: home.sections.children)
                                HSoloGroupRow(summary: soloSummary, expanded: soloExpanded, style: .padSidebar) {
                                    withAnimation(.snappy) {
                                        machineExpansion.toggle(soloId, defaultExpanded: soloDefaultExpanded)
                                    }
                                }
                                if soloExpanded {
                                    ForEach(g.solo) { s in
                                        let state = hStateMark(for: s, children: home.sections.children[s.id] ?? [])
                                        HStack(spacing: 10) {
                                            SessionFace(hubId: s.hubId, session: s.session, project: s.project, size: 24)
                                                .accessibilityHidden(true)
                                            VStack(alignment: .leading, spacing: 1) {
                                                Text(s.goal)
                                                    .fontWeight(state == .unseen ? .semibold : .regular)
                                                    .lineLimit(1)
                                                let detail = s.nowLine.isEmpty ? agentLabel(s.session.agent) : s.nowLine
                                                if !detail.isEmpty {
                                                    Text(detail)
                                                        .font(.caption)
                                                        .foregroundStyle(.secondary)
                                                        .lineLimit(1)
                                                }
                                            }
                                            Spacer(minLength: 4)
                                            if state != .idle {
                                                HStateMark(kind: state, size: 9)
                                                    .accessibilityHidden(true)
                                            }
                                        }
                                        .padding(.leading, HSoloGroupRow.Style.padSidebar.childIndent)
                                        .accessibilityElement(children: .combine)
                                        .accessibilityLabel("\(s.goal)" + (state == .idle ? "" : "，\(state.label)"))
                                        .modifier(sidebarRow(.session(hubId: s.hubId, key: s.session.ref.key)))
                                    }
                                }
                            }
                        }
                    } header: {
                        MachineGroupHeader(group: g, expanded: expanded) {
                            withAnimation(.snappy) {
                                machineExpansion.toggle(g.id, defaultExpanded: defaultExpanded)
                            }
                        }
                    }
                }

                if canAdd {
                    Section {
                        Button("添加项目", systemImage: "plus") { actions.addProject(spaceId) }
                            .buttonStyle(.bordered)
                    }
                }

                if home.soloCount > 0 {
                    Section {
                        Text("全部 \(home.soloCount) 个独行会话")
                            .foregroundStyle(.secondary)
                            .modifier(sidebarRow(.solo))
                    }
                }

                if let activeHub, !machines.isEmpty {
                    Section("电脑") {
                        ForEach(machines, id: \.machineID) { m in
                            let online = m.online && !(activeHub.demo ? activeHub.debugOffline : activeHub.isStale)
                            HStack(spacing: 8) {
                                Circle()
                                    .fill(online ? StateTone.online.dot : Color(uiColor: .tertiaryLabel))
                                    .frame(width: 7, height: 7)
                                Text(m.name).lineLimit(1)
                            }
                            .modifier(sidebarRow(.machine(hubId: activeHub.id, machineId: m.machineID)))
                        }
                    }
                }

                Section("管理") {
                    if hubs.hubs.count > 1 {
                        Button { openFromSidebar(.spaceSettings(hub: spaceId)) } label: { Label("空间外观", systemImage: "paintbrush") }
                    }
                    if let activeHub, activeHub.canManagePlugins {
                        Label("插件", systemImage: "puzzlepiece.extension")
                            .modifier(sidebarRow(.plugins))
                    }
                    if let activeHub {
                        ForEach(hubs.boards(hubId: activeHub.id)) { entry in
                            Button("\(entry.name) 看板", systemImage: "rectangle.split.3x1") { openFromSidebar(entry.route) }
                        }
                    }
                    Button { openFromSidebar(.avatars) } label: { Label("头像", systemImage: "face.smiling") }
                    if activeHub?.hasBriefs == true {
                        Button { openFromSidebar(.homeRules) } label: { Label(HNames.agentsRules, systemImage: "slider.horizontal.3") }
                    }
                    if let activeHub, activeHub.canInvite {
                        Button { openFromSidebar(.addMachine(hub: activeHub.id)) } label: { Label("添加电脑", systemImage: "desktopcomputer.and.arrow.down") }
                        Button { openFromSidebar(.addDevice(hub: activeHub.id)) } label: { Label("添加设备", systemImage: "qrcode") }
                    }
                    if let activeHub, activeHub.account.role == "owner" {
                        Button(action: actions.scanApprove) { Label("扫码登录电脑", systemImage: "qrcode.viewfinder") }
                    }
                    Button(action: actions.notifySettings) { Label("通知", systemImage: "bell") }
                    Button(action: actions.addHub) { Label("添加 Firelink", systemImage: "plus") }
                    Button(action: actions.updates) {
                        Label {
                            Text(updates.offer.map { "App 更新 · 有新版本 \($0.build)" } ?? "App 更新")
                        } icon: {
                            Image(systemName: "arrow.down.circle")
                                .foregroundStyle(.secondary)
                        }
                    }
                    if let activeHub {
                        FirelinkManagementRows(hubs: hubs, hub: activeHub)
                    }
                }
                .tint(Color("AccentColor"))
            }
        }
        .tint(Self.selectionTint)
        .listStyle(.sidebar)
        .searchable(text: $searchQuery, prompt: "搜索项目、会话、电脑")
        .navigationTitle(activeHub?.name ?? "Bonfire")
        .toolbar {
            ToolbarItemGroup(placement: .topBarTrailing) {
                if let new = actions.newSession {
                    Button("新建会话", systemImage: "plus") { new(NewSessionSeed(hubId: spaceId)) }
                }
                Button("派活", systemImage: "bubble.left") { actions.askKeeper(KeeperAsk()) }
            }
        }
        .onChange(of: selection) { _, next in
            if let next, !spaceId.isEmpty {
                memory.setPadDestination(next.remembered, for: spaceId)
            }
            if let ask = next?.askRoute { nav.requestAsk(ask) }
            nav.path = []
        }
    }

    private func sidebarRow(_ destination: HPadDestination) -> HPadSidebarRow {
        HPadSidebarRow(destination: destination, selection: $selection)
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
                        HStack(spacing: 10) {
                            ProjectFace(project: p, size: 26)
                            Text(projectTitle(p.name)).lineLimit(1)
                        }
                        .contextMenu {
                            ProjectMenu(
                                project: p,
                                fleet: hubs.hub(spaceId)?.fleet,
                                canStartLeader: hubs.hub(spaceId)?.hasUserLeaders == true,
                                canRemove: hubs.canRemoveProject(p),
                                isRemoving: removingProjectId == p.projectId
                            ) {
                                removingProject = p
                            }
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
                            VStack(alignment: .leading, spacing: 2) {
                                Text(s.session.displayTitle).foregroundStyle(.primary).lineLimit(1)
                                Text(projectTitle(s.project)).font(.caption).foregroundStyle(.secondary).lineLimit(1)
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
            RouteView(hubs: hubs, route: route, wide: true, starting: starting)
        }
    }

    @ViewBuilder
    private var detailRoot: some View {
        let unreachable = hubs.activeHub.flatMap(SpaceRules.unreachableBanner(for:))
        VStack(spacing: 0) {
            if let unreachable {
                HSpaceStatusBar(banner: unreachable) { hubs.reconnect(unreachable.hubId) }
            }
            Group {
                switch selection ?? .fireKeeper {
                case .fireKeeper:
                    HFireKeeperPage(hubs: hubs, spaceId: spaceId, onAgents: { selection = .agents })
                        .id("fk|\(spaceId)")
                case .agents:
                    HHomePage(hubs: hubs, spaceId: spaceId, memory: memory)
                        .id("agents|\(spaceId)")
                        .navigationTitle(HNames.agents)
                case .project(let name, let hubId, let projectId, let tab):
                    if tab == .sessions {
                        HProjectPage(hubs: hubs, name: name, hubId: hubId ?? spaceId, projectId: projectId)
                            .id("hproj|\(hubId ?? spaceId)|\(projectId ?? name)")
                    } else {
                        ProjectPage(hubs: hubs, name: name, hubId: hubId, projectId: projectId, initialTab: tab)
                            .id("\(hubId ?? spaceId)|\(projectId ?? name)|\(tab.rawValue)")
                    }
                case .session(let hubId, let key), .ask(let hubId, let key):
                    // Same id either way: picking the ask row for the session
                    // shown scrolls it in place (Navigator.requestAsk).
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
                case .plugins:
                    PluginsPage(hubs: hubs, initialHubId: spaceId)
                        .id("plugins|\(spaceId)")
                }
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
