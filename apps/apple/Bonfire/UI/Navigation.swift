import SwiftUI

/// Tabs on the L3 Project Page (docs/layout.md §12.7).
enum ProjectTab: String, Hashable, CaseIterable {
    case sessions, log, notes, tasks

    var label: String {
        switch self {
        case .sessions: "会话"
        case .log: "流水"
        case .notes: "沉淀"
        case .tasks: "任务"
        }
    }
}

/// A page in the app's navigation.
enum Route: Hashable {
    /// A project; opened from a machine or a session, where it runs there:
    /// "跟 Keeper 说" goes to that machine (docs/layout.md §11.2, §12.7).
    case project(String, at: KeeperPlace? = nil, hubId: String? = nil, projectId: String? = nil, tab: ProjectTab = .sessions)
    case machine(hub: String, machine: String)
    /// "machine/env/session" of a hub. `openAtAsk` scrolls straight to the pending question.
    case session(hub: String, key: String, openAtAsk: Bool = false)
    /// A task (1+ Leaders and shared Workers; docs/layout.md 14.2).
    case task(hub: String, taskId: String, initialLeaderKey: String? = nil, openWorkerKey: String? = nil, openAtAsk: Bool = false)
    /// A session being started (Starting.id).
    case starting(String)
    /// The faces: task or persona, and the hubs' persona pictures.
    case avatars
    /// The sessions on their own (docs/layout.md §11.2).
    case solo
    /// A single machine's full ordered other-sessions list (docs/layout.md 13.1, 14.1).
    case soloMachine(hub: String, machine: String)
    /// The hubs' rules for the home page (docs/layout.md §11.5).
    case homeRules
    /// A plugin's board (docs/layout.md §6): "machine/env" of a hub, and
    /// the column to open on.
    case board(hub: String, env: String, column: String?)
    /// A machine's checklist (docs/protocol.md §5.8).
    case setup(hub: String, machine: String)
    /// Adding a machine or a device with a code from the hub (§9.7).
    case addMachine(hub: String)
    case addDevice(hub: String)
    /// Per-space icon and colour settings (docs/spaces.md §2.1).
    case spaceSettings(hub: String?)
    /// A terminal attached to a running session.
    case terminal(hub: String, key: String)
    /// Owner-only machine plugin management (docs/layout.md §12.8).
    case plugins(hubId: String? = nil)
    /// Fire Keeper conversation pushed from the single Home screen (design-system 7.1).
    case fireKeeper(hubId: String)
    /// Settings & management page pushed from the Home toolbar gear button (design-system 7.1).
    case settings

    var isBoard: Bool {
        if case .board = self { true } else { false }
    }

    var isTerminal: Bool {
        if case .terminal = self { true } else { false }
    }

    var isSession: Bool {
        switch self {
        case .session, .task, .starting: true
        default: false
        }
    }

    var opensAtAsk: Bool {
        switch self {
        case .session(_, _, let ask), .task(_, _, _, _, let ask): ask
        default: false
        }
    }

    func matchesProject(hubId: String, projectId: String?, name: String, defaultHubId: String? = nil) -> Bool {
        guard case let .project(routeName, _, routeHubId, routeProjectId, _) = self else { return false }
        return ProjectRemoval.matchesProjectRoute(
            routeName: routeName,
            routeHubId: routeHubId,
            routeProjectId: routeProjectId,
            hubId: hubId,
            projectId: projectId,
            name: name,
            defaultHubId: defaultHubId
        )
    }

    static func == (lhs: Route, rhs: Route) -> Bool {
        switch (lhs, rhs) {
        case let (.project(la, lat, lh, lp, lt), .project(ra, rat, rh, rp, rt)):
            la == ra && lat == rat && lh == rh && lp == rp && lt == rt
        case let (.machine(lh, lm), .machine(rh, rm)):
            lh == rh && lm == rm
        case let (.session(lh, lk, _), .session(rh, rk, _)):
            lh == rh && lk == rk
        case let (.task(lh, lt, _, _, _), .task(rh, rt, _, _, _)):
            lh == rh && lt == rt
        case let (.starting(l), .starting(r)):
            l == r
        case (.avatars, .avatars), (.solo, .solo), (.homeRules, .homeRules):
            true
        case let (.soloMachine(lh, lm), .soloMachine(rh, rm)):
            lh == rh && lm == rm
        case let (.board(lh, le, lc), .board(rh, re, rc)):
            lh == rh && le == re && lc == rc
        case let (.setup(lh, lm), .setup(rh, rm)):
            lh == rh && lm == rm
        case let (.addMachine(l), .addMachine(r)), let (.addDevice(l), .addDevice(r)):
            l == r
        case let (.spaceSettings(l), .spaceSettings(r)):
            l == r
        case let (.plugins(l), .plugins(r)):
            l == r
        case let (.terminal(lh, lk), .terminal(rh, rk)):
            lh == rh && lk == rk
        case let (.fireKeeper(l), .fireKeeper(r)):
            l == r
        case (.settings, .settings):
            true
        default:
            false
        }
    }

    func hash(into hasher: inout Hasher) {
        switch self {
        case let .project(name, at, hubId, projectId, tab):
            hasher.combine(0); hasher.combine(name); hasher.combine(at)
            hasher.combine(hubId); hasher.combine(projectId); hasher.combine(tab)
        case let .machine(hub, machine):
            hasher.combine(1); hasher.combine(hub); hasher.combine(machine)
        case let .session(hub, key, _):
            hasher.combine(2); hasher.combine(hub); hasher.combine(key)
        case let .starting(id):
            hasher.combine(3); hasher.combine(id)
        case .avatars:
            hasher.combine(4)
        case .solo:
            hasher.combine(5)
        case .homeRules:
            hasher.combine(6)
        case let .board(hub, env, column):
            hasher.combine(7); hasher.combine(hub); hasher.combine(env); hasher.combine(column)
        case let .setup(hub, machine):
            hasher.combine(8); hasher.combine(hub); hasher.combine(machine)
        case let .addMachine(hub):
            hasher.combine(9); hasher.combine(hub)
        case let .addDevice(hub):
            hasher.combine(10); hasher.combine(hub)
        case let .spaceSettings(hub):
            hasher.combine(11); hasher.combine(hub)
        case let .plugins(hubId):
            hasher.combine(12); hasher.combine(hubId)
        case let .terminal(hub, key):
            hasher.combine(13); hasher.combine(hub); hasher.combine(key)
        case let .fireKeeper(hubId):
            hasher.combine(14); hasher.combine(hubId)
        case .settings:
            hasher.combine(15)
        case let .task(hub, taskId, _, _, _):
            hasher.combine(16); hasher.combine(hub); hasher.combine(taskId)
        case let .soloMachine(hub, machine):
            hasher.combine(17); hasher.combine(hub); hasher.combine(machine)
        }
    }
}

/// Pages pushed within a space, including the detail page in a wide window.
@Observable
final class Navigator {
    struct ClosedProject: Equatable {
        let token: Int
        let hubId: String
        let projectId: String?
        let name: String
    }

    var path: [Route] = []
    /// The session in the detail column of a wide window.
    var detail: Route?
    /// Signalled when a project is removed so split-view detail selection can leave it.
    private(set) var lastClosedProject: ClosedProject?
    /// Incremented whenever a `.session(..., openAtAsk: true)` route is requested so an
    /// already-mounted `SessionView` can scroll straight to the pending question.
    private(set) var askToken = 0
    private(set) var askRoute: Route?
    /// The list beside the session (an iPad), not a stack of pages.
    var wide = false {
        didSet { if wide != oldValue { adapt() } }
    }

    private func recordAsk(_ r: Route) {
        guard r.opensAtAsk else { return }
        askRoute = r
        askToken &+= 1
    }

    /// Asks the session page already chosen elsewhere (an iPad's sidebar)
    /// to scroll to its pending question, without opening anything.
    func requestAsk(_ r: Route) {
        recordAsk(r)
    }

    /// The session page took the request: one that opens later (back to it
    /// from another row) is not scrolled to the question again.
    func consumeAsk() {
        askRoute = nil
    }

    /// Opens a page; another session in place of the one shown.
    func open(_ r: Route) {
        recordAsk(r)
        // A wide window's board takes the whole width; its cards open beside it.
        if (r.isSession || r.isBoard || r.isTerminal) && wide {
            detail = r
        } else if r.isSession, path.last?.isSession == true {
            path[path.count - 1] = r
        } else {
            path.append(r)
        }
    }

    /// Opens a session under the one shown (a leader's worker): back
    /// comes to it. In a wide window, beside the list as any other.
    func push(_ r: Route) {
        recordAsk(r)
        if wide { detail = r } else { path.append(r) }
    }

    /// Goes to the session over the one shown (a worker's leader): back,
    /// if that is where it came from.
    func up(_ r: Route) {
        recordAsk(r)
        if !wide, path.count >= 2, path[path.count - 2] == r {
            path.removeLast()
        } else {
            open(r)
        }
    }

    /// Shows a session on its own, from outside (a notification, warp).
    func show(_ r: Route) {
        recordAsk(r)
        if wide { detail = r } else { path = [r] }
    }

    /// The session open now, for the rows' highlight.
    var shown: Route? { wide ? detail : path.last(where: \.isSession) }

    /// A session that started takes its starting page's place, unless
    /// another is shown meanwhile.
    func replace(_ old: Route, with new: Route) {
        if detail == old { detail = new }
        if let i = path.lastIndex(of: old) { path[i] = new }
    }

    func close(_ r: Route) {
        if detail == r { detail = nil }
        path.removeAll { $0 == r }
    }

    /// Closes any open pages for a removed project across pushed stacks and detail columns.
    func closeProject(hubId: String, projectId: String?, name: String, defaultHubId: String? = nil) {
        if let d = detail, d.matchesProject(hubId: hubId, projectId: projectId, name: name, defaultHubId: defaultHubId) {
            detail = nil
        }
        path.removeAll { $0.matchesProject(hubId: hubId, projectId: projectId, name: name, defaultHubId: defaultHubId) }
        lastClosedProject = ClosedProject(
            token: (lastClosedProject?.token ?? 0) + 1,
            hubId: hubId,
            projectId: projectId,
            name: name
        )
    }

    /// Closes open project routes when an explicit canonical `projectId` is missing from a loaded
    /// ledger hub's fleet instead of falling back to another project with the same name.
    @discardableResult
    func closeIfMissingExplicitProject(
        hubs: Hubs,
        hubId: String?,
        projectId: String?,
        name: String,
        defaultHubId: String? = nil
    ) -> Bool {
        guard case .missingExplicit(let missingHubId, let missingProjectId) = hubs.resolveProjectRoute(
            hubId: hubId,
            projectId: projectId,
            name: name
        ) else {
            return false
        }
        closeProject(
            hubId: missingHubId,
            projectId: missingProjectId,
            name: name,
            defaultHubId: defaultHubId
        )
        return true
    }

    /// Wide to narrow, the session goes on the stack; back, beside it.
    private func adapt() {
        if wide {
            if let last = path.last, last.isSession || last.isBoard { detail = last }
            path.removeAll { $0.isSession || $0.isBoard }
        } else if let d = detail {
            path.append(d)
            detail = nil
        }
    }
}

/// What any page may ask of the app's window. The window's closures do the
/// same however often they are made: only whether a session can start
/// tells two apart, so pages are not redrawn for new ones.
struct AppActions: Equatable {
    /// Opens the welcome page; nil without an owner's hub.
    var newSession: ((NewSessionSeed) -> Void)?
    var addHub: () -> Void = {}
    var notifySettings: () -> Void = {}
    var updates: () -> Void = {}
    var firelinkUpdate: (String) -> Void = { _ in }
    /// Picks a session's emoji: a hub's id and "machine/env/session".
    var changeAvatar: (_ hubId: String, _ key: String) -> Void = { _, _ in }
    /// Names a session: a hub's id and "machine/env/session".
    var rename: (_ hubId: String, _ key: String) -> Void = { _, _ in }
    /// "跟 Keeper 说", about a project and where it runs, or one to pick.
    var askKeeper: (KeeperAsk) -> Void = { _ in }
    /// Opens the unified New Task / Leader / Worker sheet (layout.md 14.3, 13.7).
    var openNewTask: (NewTaskSheetMode) -> Void = { _ in }
    /// Opens the 「添加项目」 sheet for a space (nil uses activeHub).
    var addProject: (_ hubId: String?) -> Void = { _ in }
    /// Opens the owner-only QR scanner sheet to approve a desktop sign-in request.
    var scanApprove: () -> Void = {}
    /// Opens the sign-in approval details sheet for a pending request or scanned link.
    var openPairApproval: (PairApprovalTarget) -> Void = { _ in }
    /// Opens the Decision sheet (design-system 7.3) at an optional initial card id.
    var openDecision: (_ spaceId: String?, _ initialId: String?) -> Void = { _, _ in }

    static func == (a: AppActions, b: AppActions) -> Bool { (a.newSession == nil) == (b.newSession == nil) }
}

extension EnvironmentValues {
    @Entry var appActions = AppActions()
}

struct RouteView: View {
    let hubs: Hubs
    let route: Route
    let wide: Bool
    var updates: Updates? = nil
    let starting: (String) -> Starting?

    var body: some View {
        switch route {
        case .project(let name, let at, let hubId, let projectId, let tab):
            ProjectPage(hubs: hubs, name: name, at: at, hubId: hubId, projectId: projectId, initialTab: tab)
        case .machine(let hub, let machine):
            MachinePage(hubs: hubs, hubId: hub, machineId: machine)
        case .session(let hubId, let key, let openAtAsk):
            if let hub = hubs.hub(hubId) {
                SessionPage(hubs: hubs, hub: hub, key: key, wide: wide, openAtAsk: openAtAsk)
            } else {
                ContentUnavailableView("这个 Firelink 已经移除了", systemImage: BonfireIcon.otherSessions.systemName)
            }
        case .task(let hubId, let taskId, let initialLeaderKey, let openWorkerKey, let openAtAsk):
            if let hub = hubs.hub(hubId) {
                TaskPage(
                    hubs: hubs,
                    hub: hub,
                    taskId: taskId,
                    initialLeaderKey: initialLeaderKey,
                    initialWorkerKey: openWorkerKey,
                    openAtAsk: openAtAsk,
                    wide: wide
                )
                .id("\(hubId)|\(taskId)")
            } else {
                ContentUnavailableView("这个 Firelink 已经移除了", systemImage: BonfireIcon.otherSessions.systemName)
            }
        case .starting(let id):
            if let st = starting(id) {
                StartingView(starting: st)
                    // The first message's files are on the hub already.
                    .environment(\.blobSource, hubs.hub(st.hubId).map { BlobSource(link: $0.link, session: "") })
            }
        case .avatars:
            AvatarSettings(hubs: hubs)
        case .solo:
            HSoloAllPage(hubs: hubs, spaceId: hubs.activeHub?.id ?? "")
        case .soloMachine(let hubId, let machineId):
            HSoloAllPage(hubs: hubs, spaceId: hubId, machineId: machineId)
        case .homeRules:
            HomeRulesView(hubs: hubs)
        case .board(let hubId, let env, let column):
            BoardPage(hubs: hubs, hubId: hubId, envKey: env, column: column, wide: wide)
        case .setup(let hubId, let machine):
            SetupPage(hubs: hubs, hubId: hubId, machineId: machine)
        case .addMachine(let hubId):
            AddMachineView(hubs: hubs, hubId: hubId)
        case .addDevice(let hubId):
            AddDeviceView(hubs: hubs, hubId: hubId)
        case .spaceSettings(let hubId):
            SpaceSettingsView(hubs: hubs, initialHubId: hubId)
        case .plugins(let hubId):
            PluginsPage(hubs: hubs, initialHubId: hubId)
        case .terminal(let hubId, let key):
            if let h = hubs.hub(hubId) {
                TerminalView(hub: h, key: key)
            }
        case .fireKeeper(let hubId):
            HFireKeeperPage(hubs: hubs, spaceId: hubId)
                .navigationTitle(HNames.fireKeeper)
                .navigationBarTitleDisplayMode(.inline)
        case .settings:
            HomeSettingsPage(hubs: hubs, updates: updates ?? Updates(), spaceId: hubs.activeHub?.id)
        }
    }
}

/// A session's page in the stack or split view.
struct SessionPage: View {
    let hubs: Hubs
    let hub: Hub
    let key: String
    let wide: Bool
    var openAtAsk = false
    @Environment(Navigator.self) private var nav
    @Environment(\.appActions) private var actions

    var body: some View {
        SessionView(hubs: hubs, hub: hub, key: key,
                    openAtAsk: openAtAsk,
                    onOpen: { nav.open(.session(hub: hub.id, key: $0)) },
                    onReplace: { newKey in
                        let oldRoute = Route.session(hub: hub.id, key: key)
                        let newRoute = Route.session(hub: hub.id, key: newKey)
                        if nav.path.contains(oldRoute) || nav.detail == oldRoute {
                            nav.replace(oldRoute, with: newRoute)
                        } else if wide {
                            nav.detail = newRoute
                        } else {
                            nav.open(newRoute)
                        }
                    },
                    onDown: { nav.push(.session(hub: hub.id, key: $0)) },
                    onUp: { nav.up(.session(hub: hub.id, key: $0)) },
                    onNewSession: hub.account.role == "owner" ? actions.newSession : nil)
            // Another session in its place is another page, not this one's state.
            .id(key)
    }
}

/// Holds what a list shows while a finger is on it, while it still scrolls
/// and for 1.5 seconds after; then the changes come in one go
/// (docs/ui-research.md R8).
@Observable
final class FleetHold {
    private var held: [String: Fleet]?
    @ObservationIgnored private var release: Task<Void, Never>?

    /// A hub's fleet as the list shows it.
    func fleet(_ h: Hub) -> Fleet { held?[h.id] ?? h.fleet }
    var isHolding: Bool { held != nil }

    func busy(_ on: Bool, _ hubs: Hubs) {
        release?.cancel()
        if on {
            if held == nil { held = Dictionary(uniqueKeysWithValues: hubs.hubs.map { ($0.id, $0.fleet) }) }
            return
        }
        release = Task {
            try? await Task.sleep(for: .seconds(1.5))
            guard !Task.isCancelled else { return }
            Motion.animate(Motion.sheet) { held = nil }
        }
    }
}

extension View {
    /// The list holds still under a finger (FleetHold).
    func holdsFleets(_ hold: FleetHold, _ hubs: Hubs) -> some View {
        onScrollPhaseChange { _, phase in hold.busy(phase != .idle, hubs) }
    }
}

extension Hubs {
    /// Every session the lists show, with its hub and machine; a machine
    /// seen through two hubs only once (docs/architecture.md §11.2).
    /// When `hubId` is provided (Layout H multi-space mode), only that space is read.
    func listed(hubId: String? = nil, _ fleet: (Hub) -> Fleet = { $0.fleet }) -> [HubSession] {
        let targetHubs = hubId.flatMap { hub($0).map { [$0] } } ?? hubs
        return targetHubs.flatMap { h in
            let f = fleet(h)
            let hasLedger = h.hasLedger
            let stale = h.demo ? h.debugOffline : h.isStale
            return f.sessions.values.filter { $0.hostStatus != .paneUnverified && shows(h, machineID: $0.ref.machineID) }.map { s in
                let canonicalName = hasLedger && !s.projectID.isEmpty ? (f.projects[s.projectID]?.name ?? "") : ""
                return HubSession(hubId: h.id, session: s, machine: f.machines[s.ref.machineID]?.name ?? s.ref.machineID, stale: stale,
                                  canStart: f.caps(s).start, onBoard: f.env(of: s)?.showsBoard ?? false,
                                  projectId: hasLedger ? s.projectID : "", canonicalProjectName: canonicalName)
            }
        }
    }

    /// The machines the lists show, by hub.
    func machines(_ h: Hub, _ fleet: Fleet) -> [Bonfire_V1_Machine] {
        fleet.machines.values.filter { shows(h, machineID: $0.machineID) }
            .sorted { a, b in a.online != b.online ? a.online : a.name.localizedStandardCompare(b.name) == .orderedAscending }
    }

    /// Whether this device may start sessions in the active scope.
    var canStart: Bool { scopedHubs.contains { $0.account.role == "owner" } }

    /// Whether any hub in the active scope permits managing machine plugins (owner + `plugins` cap, ui-guidelines 1.11).
    var canManagePlugins: Bool { scopedHubs.contains(where: \.canManagePlugins) }

    /// Single-space hub eligible for the Layout H plugins page: strictly scoped to `hubId` or the active space.
    func pluginHub(for hubId: String? = nil) -> Hub? {
        let targetId = (hubId?.isEmpty == false ? hubId : nil) ?? activeHub?.id
        guard let targetId, let h = hub(targetId), h.canManagePlugins else { return nil }
        return h
    }
}
