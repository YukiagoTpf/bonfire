import SwiftUI

/// What the app has been asked to open from outside.
@Observable
final class Inbox {
    /// A pairing link (bonfire://kindle).
    var kindle: KindleLink?
    /// A session to show (bonfire://warp): "hubId|machine/env/session".
    var warp: String?
    /// A canonical project to open (bonfire://project/<hub>/<projectId>?tab=...).
    var projectLink: ProjectLink?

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
        case newSession(NewSessionSeed)
        case notify
        case update
        case emoji(hubId: String, key: String)
        case rename(hubId: String, key: String)
        case keeper(KeeperAsk)
        var id: String {
            switch self {
            case .pair: "pair"
            case .newSession(let seed): "new|" + seed.id
            case .notify: "notify"
            case .update: "update"
            case .emoji(let hubId, let key): "emoji|\(hubId)|\(key)"
            case .rename(let hubId, let key): "rename|\(hubId)|\(key)"
            case .keeper(let a): "keeper|\(a.project ?? "")|\(a.at?.hubId ?? "")|\(a.at?.machineId ?? "")"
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
                WelcomeView(hubs: hubs, incoming: inbox.kindle, onDone: { inbox.kindle = nil })
            } else if let id = firstMachine, hubs.hub(id) != nil {
                // The first machine, before the tabs (docs/layout.md §11.6).
                NavigationStack {
                    AddMachineView(hubs: hubs, hubId: id, first: true) { finishFirst(id, $0) }
                }
                .environment(Navigator())
            } else if AppLayout.current == .h {
                // Layout H (BONFIRE_LAYOUT=h): split view on iPad, strip on iPhone (docs/layout.md §12.3, §12.7).
                Group {
                    if sizeClass == .regular {
                        HPadShell(hubs: hubs, updates: updates, nav: navs(.now), starting: { startings[$0] })
                    } else {
                        HShell(hubs: hubs, updates: updates, nav: navs(.now), starting: { startings[$0] })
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
                    withTransaction(still) { navs(tab).open(.session(hub: hubId, key: key)) }
                    sheet = nil
                }
            }
        }
        .onChange(of: inbox.kindle) { _, k in
            if k != nil && !hubs.hubs.isEmpty { sheet = .pair }
        }
        // A notification or warp: the session on its own, in Now.
        .onChange(of: inbox.warp, initial: true) { _, w in
            guard let w else { return }
            sheet = nil
            let parts = w.split(separator: "|", maxSplits: 1).map(String.init)
            if parts.count == 2 {
                tab = .now
                navs(.now).show(.session(hub: parts[0], key: parts[1]))
            }
            inbox.warp = nil
        }
        .onChange(of: inbox.projectLink, initial: true) { _, link in
            guard let link else { return }
            sheet = nil
            let name = hubs.hub(link.hubId)?.fleet.projects[link.projectId]?.name ?? link.projectId
            let route = Route.project(name, hubId: link.hubId, projectId: link.projectId, tab: link.tab)
            if AppLayout.current == .h {
                if sizeClass == .regular {
                    navs(.now).detail = route
                } else {
                    navs(.now).show(route)
                }
            } else {
                tab = .projects
                navs(.projects).show(route)
            }
            inbox.projectLink = nil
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
            .badge(HomeSections(listed).waitingCount)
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
            askKeeper: { sheet = .keeper($0) }
        )
    }

    /// Shows the session's page at once and starts it; once it has
    /// something to show, its page takes over, unless another was opened
    /// meanwhile.
    private func begin(_ st: Starting) {
        startings[st.id] = st
        let nav = navs(tab)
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
