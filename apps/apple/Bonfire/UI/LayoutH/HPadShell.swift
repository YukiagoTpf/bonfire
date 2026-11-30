import SwiftUI

/// Sidebar selection for Layout H on iPad / regular-width windows (docs/layout.md §12.3, §12.7).
enum HPadDestination: Hashable {
    case fireKeeper
    case agents
    case project(name: String, hubId: String?, projectId: String?, tab: ProjectTab = .sessions)
    case machine(hubId: String, machineId: String)
    case plugins
}

/// Layout H on iPad (`sizeClass == .regular`): a balanced `NavigationSplitView`
/// scoped to the active space (docs/spaces.md §3.1, docs/layout.md §12.3, §12.7; ui-guidelines 8.7).
struct HPadShell: View {
    let hubs: Hubs
    let updates: Updates
    let memory: SpaceViewMemory
    let starting: (String) -> Starting?

    @Environment(\.appActions) private var actions
    @State private var selection: HPadDestination? = .fireKeeper
    @State private var columns = NavigationSplitViewVisibility.all
    @State private var searchQuery = ""

    private var spaceId: String { hubs.activeHub?.id ?? "" }
    private var nav: Navigator { memory.navigator(for: spaceId) }
    private var asks: HAsks { memory.asks(for: spaceId) }

    var body: some View {
        @Bindable var boundNav = nav
        NavigationSplitView(columnVisibility: $columns) {
            sidebar
                .navigationSplitViewColumnWidth(min: 280, ideal: 320, max: 380)
        } detail: {
            NavigationStack(path: $boundNav.path) {
                detailRoot
                    .navigationDestination(for: Route.self) { RouteView(hubs: hubs, route: $0, wide: true, starting: starting) }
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
                memory.setPadDestination(sel, for: oldId)
            }
            searchQuery = ""
            selection = memory.padDestination(for: newId)
        }
        .onChange(of: nav.detail, initial: true) { _, route in
            guard let route else { return }
            if case .project(let name, _, let hubId, let projectId, let tab) = route {
                selection = .project(name: name, hubId: hubId, projectId: projectId, tab: tab)
                nav.path = []
            } else {
                nav.path = [route]
            }
            nav.detail = nil
        }
    }

    private var sidebar: some View {
        let activeHub = hubs.activeHub
        let listed = hubs.listed(hubId: spaceId)
        let projects = hubs.projects(hubId: spaceId)
        let askingCount = HHome(listed).asking + (activeHub?.visiblePairRequests.count ?? 0)
        let machines = activeHub.map { h in hubs.machines(h, h.fleet) } ?? []
        let query = searchQuery.trimmingCharacters(in: .whitespacesAndNewlines)

        return List(selection: $selection) {
            if let activeHub, SpaceRules.shouldShowSwitcher(hubCount: hubs.hubs.count) {
                Section {
                    HSpaceSwitcher(hubs: hubs, active: activeHub, onSelect: { switchSpace($0) },
                                   onEditAppearance: { openFromSidebar(.spaceSettings(hub: $0)) })
                }
            }

            if !query.isEmpty {
                searchResultsSection(query: query, projects: projects, listed: listed, machines: machines)
            } else {
                Section {
                    HStack(spacing: 10) {
                        FireKeeperAvatar(size: 24, hubId: spaceId, strict: true)
                        Text(HNames.fireKeeper)
                            .foregroundStyle(selection == .fireKeeper ? Color(uiColor: .systemBackground) : Color.primary)
                    }
                    .tag(HPadDestination.fireKeeper)
                    HStack(spacing: 8) {
                        Label(HNames.agents, systemImage: "person.2")
                        Spacer(minLength: 0)
                        if askingCount > 0 {
                            HAskDot(size: 8)
                                .accessibilityLabel(askSpoken(askingCount))
                        }
                    }
                    .tag(HPadDestination.agents)
                }

                if !projects.isEmpty {
                    Section("项目") {
                        ForEach(projects) { p in
                            let asking = p.sessions.contains { s in asksUser(s, children: p.sessions.filter { $0.parentID == s.id }) }
                            HStack(spacing: 10) {
                                ProjectFace(project: p, size: 28)
                                VStack(alignment: .leading, spacing: 1) {
                                    Text(projectTitle(p.name)).lineLimit(1)
                                    if p.machines.count > 1 {
                                        Text(p.machines.joined(separator: " · "))
                                            .font(.caption)
                                            .foregroundStyle(.secondary)
                                            .lineLimit(1)
                                    }
                                }
                                Spacer(minLength: 4)
                                if asking {
                                    HAskDot(size: 8)
                                        .accessibilityLabel(askSpoken())
                                }
                            }
                            .tag(HPadDestination.project(name: p.name, hubId: p.hubId, projectId: p.projectId))
                        }
                    }
                }

                if let activeHub, !machines.isEmpty {
                    Section("电脑") {
                        ForEach(machines, id: \.machineID) { m in
                            let online = m.online && !(activeHub.demo ? activeHub.debugOffline : activeHub.isStale)
                            HStack(spacing: 8) {
                                Circle()
                                    .fill(online ? StateTone.unread.dot : Color(uiColor: .tertiaryLabel))
                                    .frame(width: 7, height: 7)
                                Text(m.name).lineLimit(1)
                            }
                            .tag(HPadDestination.machine(hubId: activeHub.id, machineId: m.machineID))
                        }
                    }
                }

                Section("管理") {
                    if hubs.hubs.count > 1 {
                        Button { openFromSidebar(.spaceSettings(hub: spaceId)) } label: { Label("空间外观", systemImage: "paintbrush") }
                    }
                    if let activeHub, activeHub.canManagePlugins {
                        Label("插件", systemImage: "puzzlepiece.extension")
                            .foregroundStyle(selection == .plugins ? Color(uiColor: .systemBackground) : Color.primary)
                            .tag(HPadDestination.plugins)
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
                        HStack {
                            Label("关于", systemImage: "info.circle")
                            Spacer()
                            if updates.offer != nil { HAskDot(size: 7) }
                        }
                    }
                }
            }
        }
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
                memory.setPadDestination(next, for: spaceId)
            }
            nav.path = []
        }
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
                        .tag(HPadDestination.project(name: p.name, hubId: p.hubId, projectId: p.projectId))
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
                            .tag(HPadDestination.machine(hubId: spaceId, machineId: m.machineID))
                    }
                }
            }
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
                    ProjectPage(hubs: hubs, name: name, hubId: hubId, projectId: projectId, initialTab: tab)
                        .id("\(hubId ?? spaceId)|\(projectId ?? name)|\(tab.rawValue)")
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
        if let sel = selection { memory.setPadDestination(sel, for: spaceId) }
        hubs.selectSpace(id)
    }

    private func openFromSidebar(_ r: Route) {
        nav.path = [r]
    }
}
