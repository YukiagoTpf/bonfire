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
/// with Fire Keeper, Agents, canonical Projects, Machines, and Manage on the
/// left, and the selected workspace (Fire Keeper chat, Agents, Project Page, or
/// pushed Sessions) in the detail column (docs/layout.md §12.3, §12.7; ui-guidelines 8.7).
struct HPadShell: View {
    let hubs: Hubs
    let updates: Updates
    @Bindable var nav: Navigator
    let starting: (String) -> Starting?

    @Environment(\.appActions) private var actions
    @State private var selection: HPadDestination? = .fireKeeper
    @State private var asks = HAsks()
    @State private var columns = NavigationSplitViewVisibility.all

    var body: some View {
        NavigationSplitView(columnVisibility: $columns) {
            sidebar
                .navigationSplitViewColumnWidth(min: 280, ideal: 320, max: 380)
        } detail: {
            NavigationStack(path: $nav.path) {
                detailRoot
                    .navigationDestination(for: Route.self) { RouteView(hubs: hubs, route: $0, wide: true, starting: starting) }
            }
        }
        .navigationSplitViewStyle(.balanced)
        .environment(nav)
        .environment(asks)
        .onDisappear { asks.cancelClears() }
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
        let listed = hubs.listed()
        let projects = hubs.projects()
        let askingCount = HHome(listed).asking
        let machines = hubs.hubs.flatMap { h in hubs.machines(h, h.fleet).map { (h, $0) } }

        return List(selection: $selection) {
            Section {
                HStack(spacing: 10) {
                    FireKeeperAvatar(size: 24)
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
                        let asking = p.sessions.contains { asksUser($0) }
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

            if !machines.isEmpty {
                Section("电脑") {
                    ForEach(machines, id: \.1.machineID) { h, m in
                        HStack(spacing: 8) {
                            Circle()
                                .fill(m.online ? StateTone.unread.dot : Color(uiColor: .tertiaryLabel))
                                .frame(width: 7, height: 7)
                            Text(m.name).lineLimit(1)
                        }
                        .tag(HPadDestination.machine(hubId: h.id, machineId: m.machineID))
                    }
                }
            }

            Section("管理") {
                if hubs.canManagePlugins {
                    Label("插件", systemImage: "puzzlepiece.extension")
                        .foregroundStyle(selection == .plugins ? Color(uiColor: .systemBackground) : Color.primary)
                        .tag(HPadDestination.plugins)
                }
                Button { openFromSidebar(.avatars) } label: { Label("头像", systemImage: "face.smiling") }
                Button { openFromSidebar(.homeRules) } label: { Label(HNames.agentsRules, systemImage: "slider.horizontal.3") }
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
        .listStyle(.sidebar)
        .navigationTitle("Bonfire")
        .toolbar {
            ToolbarItemGroup(placement: .topBarTrailing) {
                if let new = actions.newSession {
                    Button("新建会话", systemImage: "plus") { new(NewSessionSeed()) }
                }
                Button("派活", systemImage: "bubble.left") { actions.askKeeper(KeeperAsk()) }
            }
        }
        .onChange(of: selection) { _, _ in
            nav.path = []
        }
    }

    @ViewBuilder
    private var detailRoot: some View {
        switch selection ?? .fireKeeper {
        case .fireKeeper:
            HFireKeeperPage(hubs: hubs, onAgents: { selection = .agents })
        case .agents:
            HHomePage(hubs: hubs)
                .navigationTitle(HNames.agents)
        case .project(let name, let hubId, let projectId, let tab):
            ProjectPage(hubs: hubs, name: name, hubId: hubId, projectId: projectId, initialTab: tab)
                .id("\(hubId ?? "")|\(projectId ?? name)|\(tab.rawValue)")
        case .machine(let hubId, let machineId):
            MachinePage(hubs: hubs, hubId: hubId, machineId: machineId)
                .id("\(hubId)|\(machineId)")
        case .plugins:
            PluginsPage(hubs: hubs)
        }
    }

    private func openFromSidebar(_ r: Route) {
        nav.path = [r]
    }
}
