import SwiftUI

/// Split-view selection for Layout H on iPad / regular-width windows (docs/layout.md 14.6).
/// Left column reuses Phone Home (`HHomePage`) directly; right column displays the selected
/// Task (`TaskPage`), Fire Keeper, Project, Session, Machine, Board, or Settings.
enum HPadDestination: Hashable {
    case fireKeeper
    case task(hubId: String, taskId: String, initialLeaderKey: String? = nil, openWorkerKey: String? = nil)
    case project(name: String, hubId: String?, projectId: String?, tab: ProjectTab = .sessions)
    case session(hubId: String, key: String)
    /// A 待处理 row: the same session, opened scrolled to its pending question.
    case ask(hubId: String, key: String)
    case solo
    case soloMachine(hubId: String, machineId: String)
    case machine(hubId: String, machineId: String)
    case board(hubId: String, envKey: String, column: String?)
    case plugins
    case settings

    /// The route that asks the session page to scroll to the pending question.
    var askRoute: Route? {
        if case .ask(let hubId, let key) = self { return .session(hub: hubId, key: key, openAtAsk: true) }
        return nil
    }

    /// What a space remembers: an ask row comes back as its session, and a task drops its transient worker sheet key.
    var remembered: HPadDestination {
        switch self {
        case let .ask(hubId, key):
            .session(hubId: hubId, key: key)
        case let .task(hubId, taskId, initialLeaderKey, _):
            .task(hubId: hubId, taskId: taskId, initialLeaderKey: initialLeaderKey, openWorkerKey: nil)
        default:
            self
        }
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

/// Layout H on iPad & Fold (`sizeClass == .regular`, docs/layout.md 14.6):
/// balanced `NavigationSplitView` hosting the exact Phone Home (`HHomePage`) in the left column
/// and `TaskPage` (or Fire Keeper / Session / Project / Machine / Settings) in the right column.
/// Worker bottom sheet presents directly from the right column. No desktop sidebar even on landscape.
struct HPadShell: View {
    let hubs: Hubs
    let updates: Updates
    let memory: SpaceViewMemory
    let starting: (String) -> Starting?

    @State private var selection: HPadDestination? = .fireKeeper
    @State private var columns = NavigationSplitViewVisibility.all

    private var spaceId: String { hubs.activeHub?.id ?? "" }
    private var nav: Navigator { memory.navigator(for: spaceId) }
    private var asks: HAsks { memory.asks(for: spaceId) }

    private var selectedTaskId: String? {
        if case let .task(_, taskId, _, _) = selection { return taskId }
        return nil
    }

    private var selectedSessionKey: String? {
        switch selection {
        case let .session(_, key), let .ask(_, key): key
        default: nil
        }
    }

    var body: some View {
        @Bindable var boundNav = nav
        NavigationSplitView(columnVisibility: $columns) {
            HHomePage(
                hubs: hubs,
                spaceId: spaceId,
                memory: memory,
                selectedTaskId: selectedTaskId,
                selectedSessionKey: selectedSessionKey,
                onSelectTask: { hubId, task in
                    HPadDestination
                        .task(hubId: hubId, taskId: task.id, initialLeaderKey: task.leaderSessionIds.first)
                        .activate(selection: &selection, nav: nav)
                },
                onSelectFinishedTask: { hubId, taskId, leaderKey in
                    HPadDestination
                        .task(hubId: hubId, taskId: taskId, initialLeaderKey: leaderKey)
                        .activate(selection: &selection, nav: nav)
                },
                onSelectProject: { hubId, group, pid in
                    HPadDestination
                        .project(name: group.name, hubId: hubId, projectId: pid.isEmpty ? nil : pid)
                        .activate(selection: &selection, nav: nav)
                },
                onSelectSession: { hubId, key, ask in
                    let dest: HPadDestination = ask ? .ask(hubId: hubId, key: key) : .session(hubId: hubId, key: key)
                    dest.activate(selection: &selection, nav: nav)
                },
                onSelectFireKeeper: { _ in
                    HPadDestination.fireKeeper.activate(selection: &selection, nav: nav)
                },
                onSelectMachine: { hubId, machineId in
                    HPadDestination.machine(hubId: hubId, machineId: machineId).activate(selection: &selection, nav: nav)
                },
                onSelectSettings: {
                    HPadDestination.settings.activate(selection: &selection, nav: nav)
                },
                onSelectSolo: { machineId in
                    let dest: HPadDestination = machineId.map {
                        .soloMachine(hubId: spaceId, machineId: $0)
                    } ?? .solo
                    dest.activate(selection: &selection, nav: nav)
                },
                onSelectBoard: { route in
                    if let dest = AppRouting.padDestination(for: route) {
                        dest.activate(selection: &selection, nav: nav)
                    }
                }
            )
            .navigationSplitViewColumnWidth(min: 320, ideal: 360, max: 420)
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
            selection = AppRouting.resolvePadInitialSelection(spaceId: spaceId, nav: nav, memory: memory)
        }
        .onChange(of: spaceId) { oldId, newId in
            if !oldId.isEmpty, let sel = selection {
                memory.setPadDestination(sel.remembered, for: oldId)
            }
            let nextNav = memory.navigator(for: newId)
            selection = AppRouting.resolvePadInitialSelection(spaceId: newId, nav: nextNav, memory: memory)
        }
        .onChange(of: selection) { _, next in
            if let next, !spaceId.isEmpty {
                memory.setPadDestination(next.remembered, for: spaceId)
            }
            if let ask = next?.askRoute { nav.requestAsk(ask) }
            nav.path = []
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
        Group {
            switch selection ?? .fireKeeper {
            case .fireKeeper:
                HFireKeeperPage(hubs: hubs, spaceId: spaceId)
                    .id("fk|\(spaceId)")
            case let .task(hubId, taskId, initialLeaderKey, openWorkerKey):
                if let hub = hubs.hub(hubId) {
                    TaskPage(
                        hubs: hubs,
                        hub: hub,
                        taskId: taskId,
                        initialLeaderKey: initialLeaderKey,
                        initialWorkerKey: openWorkerKey,
                        wide: true
                    )
                    .id("task|\(hubId)|\(taskId)")
                } else {
                    ContentUnavailableView("这个 Firelink 已经移除了", systemImage: BonfireIcon.otherSessions.systemName)
                }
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
                    ContentUnavailableView("这个 Firelink 已经移除了", systemImage: BonfireIcon.otherSessions.systemName)
                }
            case .solo:
                HSoloAllPage(hubs: hubs, spaceId: spaceId)
                    .id("solo|\(spaceId)")
            case .soloMachine(let hubId, let machineId):
                HSoloAllPage(hubs: hubs, spaceId: hubId, machineId: machineId)
                    .id("solo|\(hubId)|\(machineId)")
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
}
