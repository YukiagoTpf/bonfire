import SwiftUI

/// What the app has been asked to open from outside.
@Observable
final class Inbox {
    /// A pairing link (bonfire://kindle).
    var kindle: KindleLink?
    /// A desktop sign-in approval link (bonfire://approve?hub=&req=&code=[&pin=]).
    var approveLink: ApproveLink?
    /// A sign-in request tapped from a push notification (bonfire://pair-request?hub=&req=).
    var pairRequest: PairRequestRef?
    /// A session to show (bonfire://warp): "hubId|machine/env/session".
    var warp: String?
    /// A canonical project to open (bonfire://project/<hub>/<projectId>?tab=...).
    var projectLink: ProjectLink?
    /// A space to switch to (bonfire://space/<hubId>), e.g. from a relayed push notification.
    var spaceSwitch: String?

    struct ProjectLink: Equatable {
        let hubId: String
        let projectId: String
        let tab: ProjectTab
    }

    /// Takes a bonfire:// link; false if it is not one of ours.
    @discardableResult
    func take(_ url: URL) -> Bool {
        guard url.scheme == "bonfire" else { return false }
        if url.host == "kindle", let k = Pairing.parse(url.absoluteString) {
            kindle = k
            return true
        }
        if url.host == "approve", let a = Pairing.parseApprove(url.absoluteString) {
            approveLink = a
            return true
        }
        // bonfire://pair-request?hub=<hubId>&req=<requestId> (tapped pair_request push)
        if url.host == "pair-request",
           let comps = URLComponents(url: url, resolvingAgainstBaseURL: false),
           let hub = comps.queryItems?.first(where: { $0.name == "hub" })?.value?.trimmingCharacters(in: .whitespacesAndNewlines),
           !hub.isEmpty,
           let req = comps.queryItems?.first(where: { $0.name == "req" })?.value?.trimmingCharacters(in: .whitespacesAndNewlines),
           !req.isEmpty {
            pairRequest = PairRequestRef(hubId: hub, requestId: req)
            return true
        }
        // bonfire://warp/<hub>/<machine>/<env>/<session>
        let seg = url.pathComponents.filter { $0 != "/" }
        if url.host == "warp", seg.count == 4 {
            warp = seg[0] + "|" + seg.dropFirst().joined(separator: "/")
            return true
        }
        // bonfire://project/<hub>/<projectId>?tab=sessions|log|notes|tasks
        if url.host == "project", seg.count == 2 {
            let comps = URLComponents(url: url, resolvingAgainstBaseURL: false)
            let rawTab = comps?.queryItems?.first(where: { $0.name == "tab" })?.value ?? ""
            let tab = ProjectTab(rawValue: rawTab) ?? .sessions
            projectLink = ProjectLink(hubId: seg[0], projectId: seg[1], tab: tab)
            return true
        }
        // bonfire://space/<hubId>
        if url.host == "space", seg.count == 1, !seg[0].isEmpty {
            spaceSwitch = seg[0]
            return true
        }
        return false
    }
}

/// The app's window (docs/layout.md): three tabs, Now, Projects and
/// Machines. On an iPhone a tab bar; on an iPad a sidebar with the pinned
/// projects under the tabs, each tab's list beside the open session (§4).
struct RootView: View {
    let hubs: Hubs
    @Bindable var inbox: Inbox
    let push: PushSettings
    let updates: Updates

    private enum Sheet: Identifiable {
        case pair
        case scanApprove
        case pairApproval(PairApprovalTarget)
        case newSession(NewSessionSeed)
        case notify
        case update
        case emoji(hubId: String, key: String)
        case rename(hubId: String, key: String)
        case keeper(KeeperAsk)
        case addProject(hubId: String?)
        var id: String {
            switch self {
            case .pair: "pair"
            case .scanApprove: "scanApprove"
            case .pairApproval(let target): "pairApproval|" + target.id
            case .newSession(let seed): "new|" + seed.id
            case .notify: "notify"
            case .update: "update"
            case .emoji(let hubId, let key): "emoji|\(hubId)|\(key)"
            case .rename(let hubId, let key): "rename|\(hubId)|\(key)"
            case .keeper(let a): "keeper|\(a.project ?? "")|\(a.at?.hubId ?? "")|\(a.at?.machineId ?? "")"
            case .addProject(let hubId): "addProject|\(hubId ?? "")"
            }
        }
    }

    /// Each tab's pages, made when first shown.
    private final class Navigators {
        private var all: [AppTab: Navigator] = [:]
        func callAsFunction(_ t: AppTab) -> Navigator {
            if let n = all[t] { return n }
            let n = Navigator()
            all[t] = n
            return n
        }
    }

    @State private var tab = AppTab.now
    @State private var navs = Navigators()
    @State private var spaceMemory = SpaceViewMemory()
    @State private var pins = PinnedProjects()
    @State private var sheet: Sheet?
    /// Sessions being started, by Starting.id. A class: the page pushed in
    /// the same update finds its own; a dictionary in @State came one update
    /// late, and the page showed blank, with the tab bar, for a moment.
    @State private var startings = Startings()
    /// The window's, not a column's.
    @Environment(\.horizontalSizeClass) private var sizeClass
    /// The hub whose first machine is being added, on the app's first screen.
    @State private var firstMachine: String?
    /// Hubs whose first machine the user put off: not asked again.
    @AppStorage("bonfire.firstMachine.later") private var later = ""

    /// A hub that can add a machine from here when no hub has one.
    private var needsFirstMachine: String? {
        guard hubs.hubs.allSatisfy({ $0.fleet.machines.isEmpty }) else { return nil }
        let off = Set(later.split(separator: ",").map(String.init))
        return hubs.hubs.first { $0.canInvite && $0.fleetLoaded && !off.contains($0.id) }?.id
    }

    private func finishFirst(_ hubId: String, _ step: FirstStep) {
        firstMachine = nil
        switch step {
        case .keeper: sheet = .keeper(KeeperAsk())
        case .session(let seed): sheet = .newSession(seed)
        case .later: later = (later.split(separator: ",").map(String.init) + [hubId]).joined(separator: ",")
        }
    }

    var body: some View {
        Group {
            if hubs.hubs.isEmpty {
                WelcomeView(hubs: hubs, incoming: inbox.kindle,
                            incomingUnmatchedApprove: inbox.approveLink != nil || inbox.pairRequest != nil,
                            onDone: { inbox.kindle = nil },
                            onApproveConsumed: { inbox.approveLink = nil; inbox.pairRequest = nil })
            } else if let id = firstMachine, hubs.hub(id) != nil {
                // The first machine, before the tabs (docs/layout.md §11.6).
                NavigationStack {
                    AddMachineView(hubs: hubs, hubId: id, first: true) { finishFirst(id, $0) }
                }
                .environment(Navigator())
            } else if AppLayout.current == .h {
                // Layout H (BONFIRE_LAYOUT=h): split view on iPad, strip on iPhone (docs/layout.md §12.3, §12.7, docs/spaces.md).
                Group {
                    if sizeClass == .regular {
                        HPadShell(hubs: hubs, updates: updates, memory: spaceMemory, starting: { startings[$0] })
                    } else {
                        HShell(hubs: hubs, updates: updates, memory: spaceMemory, starting: { startings[$0] })
                    }
                }
                .environment(pins)
                .environment(\.appActions, actions)
            } else {
                tabs
            }
        }
        .onChange(of: needsFirstMachine, initial: true) { _, id in
            if firstMachine == nil, let id { firstMachine = id }
        }
        .sheet(item: $sheet) { s in
            switch s {
            case .pair:
                NavigationStack {
                    PairView(hubs: hubs, incoming: inbox.kindle,
                             onDone: { inbox.kindle = nil; sheet = nil },
                             onCancel: { inbox.kindle = nil; sheet = nil })
                }
            case .scanApprove:
                ApproveScanSheet(hubs: hubs, onDone: { sheet = nil })
            case .pairApproval(let target):
                PairApprovalSheet(hubs: hubs, target: target, onDone: { sheet = nil })
            case .newSession(let seed):
                NewSessionSheet(hubs: hubs, seed: seed) { st in
                    begin(st)
                    sheet = nil
                }
            case .notify:
                NotifySettingsSheet(settings: push) { hubs.refreshPush() }
            case .update:
                UpdateSheet(hubs: hubs, updates: updates)
            case .emoji(let hubId, let key):
                if let hub = hubs.hub(hubId) { EmojiSheet(hub: hub, key: key) }
            case .rename(let hubId, let key):
                if let hub = hubs.hub(hubId) { RenameSheet(hub: hub, key: key) }
            case .keeper(let ask):
                KeeperSheet(hubs: hubs, ask: ask) { hubId, key in
                    // Under the sheet, which goes down over it (ui-guidelines 9.5).
                    var still = Transaction()
                    still.disablesAnimations = true
                    withTransaction(still) { activeNavigator(for: hubId).open(.session(hub: hubId, key: key)) }
                    sheet = nil
                }
            case .addProject(let hubId):
                HAddProjectSheet(hubs: hubs, spaceId: hubId) { targetHubId, proj in
                    openProject(hubId: targetHubId, project: proj)
                    sheet = nil
                }
            }
        }
        #if DEBUG
        .onAppear {
            let env = ProcessInfo.processInfo.environment
            if env["BONFIRE_DEMO_ADD_PROJECT"] == "1",
               sheet == nil,
               hubs.canAddProject(in: hubs.activeHub?.id) {
                sheet = .addProject(hubId: hubs.activeHub?.id)
            } else if env["BONFIRE_DEMO_NEW_SESSION"] == "1",
                      sheet == nil,
                      let h = hubs.activeHub {
                sheet = .newSession(NewSessionSeed(
                    hubId: h.id,
                    machineId: "my-mac",
                    envId: "runtime",
                    cwd: "/home/me/bonfire",
                    launcher: "claude",
                    agent: "claude",
                    projectId: "proj-bonfire",
                    projectName: "bonfire"
                ))
            }
            if let openKey = env["BONFIRE_DEMO_OPEN_SESSION"],
               !openKey.isEmpty,
               let h = hubs.activeHub {
                let targetHub = h.id
                if AppLayout.current == .h {
                    spaceMemory.navigator(for: targetHub).show(.session(hub: targetHub, key: openKey, openAtAsk: true))
                } else {
                    tab = .now
                    navs(.now).show(.session(hub: targetHub, key: openKey, openAtAsk: true))
                }
            }
        }
        #endif
        .onChange(of: inbox.kindle) { _, k in
            if k != nil && !hubs.hubs.isEmpty { sheet = .pair }
        }
        .onChange(of: inbox.approveLink, initial: true) { _, a in
            guard let a, !hubs.hubs.isEmpty else { return }
            if case .matched(let hub) = hubs.matchSpace(for: a), AppLayout.current == .h {
                hubs.selectSpace(hub.id)
            }
            sheet = .pairApproval(.approveLink(a))
            inbox.approveLink = nil
        }
        .onChange(of: inbox.pairRequest, initial: true) { _, ref in
            guard let ref, !hubs.hubs.isEmpty else { return }
            if hubs.hub(ref.hubId) != nil, AppLayout.current == .h {
                hubs.selectSpace(ref.hubId)
            }
            sheet = .pairApproval(.hubRequest(hubId: ref.hubId, requestId: ref.requestId))
            inbox.pairRequest = nil
        }
        // A notification or warp: switch to that space first (docs/spaces.md §3.3), then open the session.
        .onChange(of: inbox.warp, initial: true) { _, w in
            guard let w else { return }
            sheet = nil
            let parts = w.split(separator: "|", maxSplits: 1).map(String.init)
            if parts.count == 2 {
                let targetHub = parts[0]
                if AppLayout.current == .h {
                    hubs.selectSpace(targetHub)
                    spaceMemory.navigator(for: targetHub).show(.session(hub: targetHub, key: parts[1]))
                } else {
                    tab = .now
                    navs(.now).show(.session(hub: targetHub, key: parts[1]))
                }
            }
            inbox.warp = nil
        }
        .onChange(of: inbox.projectLink, initial: true) { _, link in
            guard let link else { return }
            sheet = nil
            let name = hubs.hub(link.hubId)?.fleet.projects[link.projectId]?.name ?? link.projectId
            let route = Route.project(name, hubId: link.hubId, projectId: link.projectId, tab: link.tab)
            if AppLayout.current == .h {
                hubs.selectSpace(link.hubId)
                let nav = spaceMemory.navigator(for: link.hubId)
                if sizeClass == .regular {
                    nav.detail = route
                } else {
                    nav.show(route)
                }
            } else {
                tab = .projects
                navs(.projects).show(route)
            }
            inbox.projectLink = nil
        }
        // Content-free relayed push ("公司有 N 件事要你回答"): switch to that space and show Agents if waiting.
        .onChange(of: inbox.spaceSwitch, initial: true) { _, targetHub in
            guard let targetHub else { return }
            sheet = nil
            if hubs.hub(targetHub) != nil {
                if let h = hubs.hub(targetHub), SpaceRules.hasWaiting(hub: h, hubs: hubs) {
                    spaceMemory.setPage(.home, for: targetHub)
                    spaceMemory.setPadDestination(.agents, for: targetHub)
                }
                hubs.selectSpace(targetHub)
            }
            inbox.spaceSwitch = nil
        }
        // A project unpinned while its tab was open.
        .onChange(of: pins.names) { _, names in
            if case .project(let n) = tab, !names.contains(n) { tab = .projects }
        }
        // A narrow window has no sidebar: the pinned project goes on in
        // Projects.
        .onChange(of: sizeClass) { _, size in
            if size != .regular, case .project(let n) = tab {
                tab = .projects
                navs(.projects).path = [.project(n)]
            }
        }
    }

    private var tabs: some View {
        let listed = hubs.listed()
        let projects = pins.names.isEmpty ? [] : Projects.group(listed)
        return TabView(selection: $tab) {
            Tab("现在", systemImage: "flame", value: AppTab.now) {
                page(.now) { NowView(hubs: hubs, updates: updates) }
            }
            .badge(HomeSections(listed).waitingCount + hubs.hubs.reduce(0) { $0 + $1.visiblePairRequests.count })
            Tab("项目", systemImage: "folder", value: AppTab.projects) {
                page(.projects) { ProjectsView(hubs: hubs) }
            }
            Tab("电脑", systemImage: "desktopcomputer", value: AppTab.machines) {
                page(.machines) { MachinesView(hubs: hubs, updates: updates) }
            }
            // Only in an iPad's sidebar (docs/layout.md §4). A phone's tab
            // bar would show them despite their visibility.
            if sizeClass == .regular && !pins.names.isEmpty {
                TabSection("置顶") {
                    ForEach(pins.names, id: \.self) { name in
                        Tab(projectTitle(name), systemImage: "folder", value: AppTab.project(name)) {
                            page(.project(name)) { ProjectPage(hubs: hubs, name: name) }
                        }
                        .badge(counts(projects.first { $0.name == name }))
                    }
                }
                .defaultVisibility(.hidden, for: .tabBar)
            }
        }
        .tabViewStyle(.sidebarAdaptable)
        // The sidebar shows to start with, not the tab bar on top.
        .defaultAdaptableTabBarPlacement(.sidebar)
        .environment(pins)
        .environment(\.appActions, actions)
    }

    private func page<Root: View>(_ t: AppTab, @ViewBuilder root: @escaping () -> Root) -> some View {
        TabPage(hubs: hubs, nav: navs(t), wide: sizeClass == .regular, starting: { startings[$0] }, root: root)
    }

    /// A pinned project's sessions that need you, work and wait unread, in
    /// the sidebar: "🔴 1  🟠 2". The sidebar draws a badge as plain text,
    /// without images or colours, so the dots are characters.
    private func counts(_ p: Project?) -> Text? {
        guard let p else { return nil }
        let parts = [("🔴", p.count(.needsYou)), ("🟠", p.count(.working)), ("🟢", p.count(.unread))]
            .filter { $0.1 > 0 }
            .map { "\($0.0) \($0.1)" }
        return parts.isEmpty ? nil : Text(parts.joined(separator: "  "))
    }

    private var actions: AppActions {
        AppActions(
            newSession: hubs.canStart ? { sheet = .newSession($0) } : nil,
            addHub: { sheet = .pair },
            notifySettings: { sheet = .notify },
            updates: { sheet = .update },
            select: { tab = $0 },
            changeAvatar: { sheet = .emoji(hubId: $0, key: $1) },
            rename: { sheet = .rename(hubId: $0, key: $1) },
            askKeeper: { sheet = .keeper($0) },
            addProject: { sheet = .addProject(hubId: $0) },
            scanApprove: { sheet = .scanApprove },
            openPairApproval: { sheet = .pairApproval($0) }
        )
    }

    private func activeNavigator(for hubId: String? = nil) -> Navigator {
        if AppLayout.current == .h {
            return spaceMemory.navigator(for: hubId ?? hubs.activeHub?.id ?? "")
        }
        return navs(tab)
    }

    private func openProject(hubId: String, project: HubProject) {
        let loc = project.locations.first
        let place = loc.map { KeeperPlace(hubId: hubId, machineId: $0.machineID, envId: $0.envID, cwd: $0.dir) }
        let route = Route.project(project.name, at: place, hubId: hubId, projectId: project.id)
        var still = Transaction()
        still.disablesAnimations = true
        withTransaction(still) {
            if AppLayout.current == .h {
                hubs.selectSpace(hubId)
                let nav = spaceMemory.navigator(for: hubId)
                if sizeClass == .regular {
                    nav.detail = route
                } else {
                    nav.open(route)
                }
            } else {
                navs(tab).open(route)
            }
        }
    }

    /// Shows the session's page at once and starts it; once it has
    /// something to show, its page takes over, unless another was opened
    /// meanwhile.
    private func begin(_ st: Starting) {
        startings[st.id] = st
        let nav = activeNavigator(for: st.hubId)
        let route = Route.starting(st.id)
        // Put in place under the sheet, which goes down over it: one
        // movement, not the sheet down and a page across at once.
        var still = Transaction()
        still.disablesAnimations = true
        withTransaction(still) { nav.open(route) }
        Task {
            guard let key = await st.run(hubs) else { return }
            nav.replace(route, with: .session(hub: st.hubId, key: key))
            startings[st.id] = nil
        }
    }
}
