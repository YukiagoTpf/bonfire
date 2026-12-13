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
        case firelinkUpdate(hubId: String)
        case emoji(hubId: String, key: String)
        case rename(hubId: String, key: String)
        case keeper(KeeperAsk)
        case newTask(NewTaskSheetMode)
        case decision(spaceId: String?, initialId: String?)
        case addProject(hubId: String?)
        var id: String {
            switch self {
            case .pair: "pair"
            case .scanApprove: "scanApprove"
            case .pairApproval(let target): "pairApproval|" + target.id
            case .newSession(let seed): "new|" + seed.id
            case .notify: "notify"
            case .update: "update"
            case .firelinkUpdate(let hubId): "firelinkUpdate|\(hubId)"
            case .emoji(let hubId, let key): "emoji|\(hubId)|\(key)"
            case .rename(let hubId, let key): "rename|\(hubId)|\(key)"
            case .keeper(let a): "keeper|\(a.project ?? "")|\(a.at?.hubId ?? "")|\(a.at?.machineId ?? "")"
            case .newTask(let mode): "newTask|\(mode.id)"
            case .decision(let spaceId, let initialId): "decision|\(spaceId ?? "")|\(initialId ?? "")"
            case .addProject(let hubId): "addProject|\(hubId ?? "")"
            }
        }
    }

    @State private var spaceMemory = SpaceViewMemory()
    @State private var pins = PinnedProjects()
    @State private var finishUndo = FinishUndoController()
    @State private var sheet: Sheet?
    /// Sessions being started, by Starting.id. A class: the page pushed in
    /// the same update finds its own; a dictionary in @State came one update
    /// late, and the page showed blank, with the tab bar, for a moment.
    @State private var startings = Startings()
    /// The window's, not a column's.
    @Environment(\.horizontalSizeClass) private var sizeClass
    @Environment(\.scenePhase) private var scenePhase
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
                // The first machine, before Layout H (docs/layout.md §12.3).
                NavigationStack {
                    AddMachineView(hubs: hubs, hubId: id, first: true) { finishFirst(id, $0) }
                }
                .environment(Navigator())
            } else {
                Group {
                    if sizeClass == .regular {
                        HPadShell(hubs: hubs, updates: updates, memory: spaceMemory, starting: { startings[$0] })
                    } else {
                        HShell(hubs: hubs, updates: updates, memory: spaceMemory, starting: { startings[$0] })
                    }
                }
                .environment(pins)
                .environment(finishUndo)
                .environment(\.appActions, actions)
                .overlay(alignment: .top) {
                    if let undo = finishUndo.activeUndo {
                        FinishUndoToast(entry: undo) {
                            Motion.animate(Motion.snappy) { finishUndo.undoActive() }
                        }
                        .motionTransition(.move(edge: .top).combined(with: .opacity))
                    }
                }
                .sheet(item: Binding(
                    get: { finishUndo.pendingConfirm },
                    set: { if $0 == nil { finishUndo.cancelConfirm() } }
                )) { prompt in
                    FinishConfirmSheet(
                        prompt: prompt,
                        onCancel: { finishUndo.cancelConfirm() },
                        onConfirm: { finishUndo.confirmPending() }
                    )
                }
            }
        }
        .onAppear {
            finishUndo.configure(hubs: hubs)
        }
        .onChange(of: scenePhase) { _, phase in
            if phase == .background {
                finishUndo.flushAll()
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
            case .firelinkUpdate(let hubId):
                if let hub = hubs.hub(hubId) {
                    FirelinkUpdateSheet(hub: hub, several: hubs.hubs.count > 1)
                }
            case .emoji(let hubId, let key):
                if let hub = hubs.hub(hubId) { EmojiSheet(hub: hub, key: key) }
            case .rename(let hubId, let key):
                if let hub = hubs.hub(hubId) { RenameSheet(hub: hub, key: key) }
            case .keeper(let ask):
                NewTaskSheet(
                    hubs: hubs,
                    mode: .newTask(
                        hubId: ask.at?.hubId,
                        machineId: ask.at?.machineId,
                        projectId: ask.projectId,
                        cwd: ask.at?.cwd,
                        preferKeeper: ask.project != nil
                    ),
                    onOpenSession: { hubId, key in
                        var still = Transaction()
                        still.disablesAnimations = true
                        withTransaction(still) { activeNavigator(for: hubId).open(.session(hub: hubId, key: key)) }
                        sheet = nil
                    },
                    onStartSession: { st in
                        begin(st)
                        sheet = nil
                    },
                    onAddProject: { hubId in
                        sheet = .addProject(hubId: hubId)
                    }
                )
            case .newTask(let mode):
                NewTaskSheet(
                    hubs: hubs,
                    mode: mode,
                    onOpenSession: { hubId, key in
                        var still = Transaction()
                        still.disablesAnimations = true
                        withTransaction(still) { activeNavigator(for: hubId).open(.session(hub: hubId, key: key)) }
                        sheet = nil
                    },
                    onStartSession: { st in
                        begin(st)
                        sheet = nil
                    },
                    onCreatedLeader: { hubId, taskId, leaderKey in
                        sheet = nil
                        AppRouting.apply(
                            .task(hubId: hubId, taskId: taskId, initialLeaderKey: leaderKey, openWorkerKey: nil, openAtAsk: false),
                            hubs: hubs,
                            memory: spaceMemory,
                            wide: sizeClass == .regular
                        )
                    },
                    onCreatedWorker: { hubId, taskId, workerKey in
                        sheet = nil
                        AppRouting.apply(
                            .task(hubId: hubId, taskId: taskId, initialLeaderKey: nil, openWorkerKey: workerKey, openAtAsk: false),
                            hubs: hubs,
                            memory: spaceMemory,
                            wide: sizeClass == .regular
                        )
                    },
                    onAddProject: { hubId in
                        sheet = .addProject(hubId: hubId)
                    }
                )
            case .decision(let spaceId, let initialId):
                DecisionSheet(
                    hubs: hubs,
                    spaceId: spaceId,
                    initialId: initialId,
                    answeredStore: spaceMemory.answeredNeeds(for: spaceId ?? hubs.activeHub?.id ?? ""),
                    onOpenSession: { hubId, key, openAtAsk in
                        sheet = nil
                        AppRouting.apply(
                            .session(hubId: hubId, key: key, openAtAsk: openAtAsk),
                            hubs: hubs,
                            memory: spaceMemory,
                            wide: sizeClass == .regular
                        )
                    },
                    onOpenTerminal: { hubId, key in
                        sheet = nil
                        activeNavigator(for: hubId).open(.terminal(hub: hubId, key: key))
                    },
                    onOpenBoard: { route in
                        sheet = nil
                        if case let .board(hubId, _, _) = route {
                            hubs.selectSpace(hubId)
                            let nav = spaceMemory.navigator(for: hubId)
                            if sizeClass == .regular {
                                nav.detail = route
                            } else {
                                nav.open(route)
                            }
                        }
                    },
                    onOpenTask: { hubId, taskId, leaderKey, workerKey in
                        sheet = nil
                        AppRouting.apply(
                            .task(hubId: hubId, taskId: taskId, initialLeaderKey: leaderKey, openWorkerKey: workerKey, openAtAsk: true),
                            hubs: hubs,
                            memory: spaceMemory,
                            wide: sizeClass == .regular
                        )
                    }
                )
                .environment(pins)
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
            if env["BONFIRE_DEMO_NEW_TASK"] == "1", sheet == nil {
                sheet = .newTask(.newTask())
            } else if env["BONFIRE_DEMO_DISPATCH"] == "1", sheet == nil {
                sheet = .keeper(KeeperAsk())
            } else if env["BONFIRE_DEMO_DECISION"] == "1", sheet == nil {
                let initialId = env["BONFIRE_DEMO_DECISION_ID"]?.nonEmpty
                sheet = .decision(spaceId: hubs.activeHub?.id, initialId: initialId)
            } else if env["BONFIRE_DEMO_ADD_PROJECT"] == "1",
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
            if let openTask = env["BONFIRE_DEMO_OPEN_TASK"],
               !openTask.isEmpty,
               let h = hubs.activeHub {
                let targetHub = h.id
                AppRouting.apply(
                    .task(hubId: targetHub, taskId: openTask, initialLeaderKey: nil, openWorkerKey: nil, openAtAsk: false),
                    hubs: hubs,
                    memory: spaceMemory,
                    wide: sizeClass == .regular
                )
            } else if let openKey = env["BONFIRE_DEMO_OPEN_SESSION"],
               !openKey.isEmpty,
               let h = hubs.activeHub {
                let targetHub = h.id
                AppRouting.apply(
                    .session(hubId: targetHub, key: openKey, openAtAsk: env["BONFIRE_DEMO_OPEN_AT_ASK"] != "0"),
                    hubs: hubs,
                    memory: spaceMemory,
                    wide: sizeClass == .regular
                )
            } else if let openMachine = env["BONFIRE_DEMO_OPEN_MACHINE"],
                      !openMachine.isEmpty,
                      let h = hubs.activeHub {
                let targetHub = h.id
                let route = Route.machine(hub: targetHub, machine: openMachine)
                if sizeClass == .regular {
                    spaceMemory.setPadDestination(.machine(hubId: targetHub, machineId: openMachine), for: targetHub)
                    spaceMemory.navigator(for: targetHub).detail = route
                } else {
                    spaceMemory.navigator(for: targetHub).show(route)
                }
            }
        }
        #endif
        .onChange(of: inbox.kindle) { _, k in
            if k != nil && !hubs.hubs.isEmpty { sheet = .pair }
        }
        .onChange(of: inbox.approveLink, initial: true) { _, a in
            guard let a, !hubs.hubs.isEmpty else { return }
            if case .matched(let hub) = hubs.matchSpace(for: a) {
                hubs.selectSpace(hub.id)
            }
            sheet = .pairApproval(.approveLink(a))
            inbox.approveLink = nil
        }
        .onChange(of: inbox.pairRequest, initial: true) { _, ref in
            guard let ref, !hubs.hubs.isEmpty else { return }
            if hubs.hub(ref.hubId) != nil {
                hubs.selectSpace(ref.hubId)
            }
            sheet = .pairApproval(.hubRequest(hubId: ref.hubId, requestId: ref.requestId))
            inbox.pairRequest = nil
        }
        // A notification or warp: switch to that space first (docs/spaces.md §3.3), then open the session.
        .onChange(of: inbox.warp, initial: true) { _, w in
            guard let w else { return }
            sheet = nil
            if let target = AppRouting.resolveWarp(w) {
                AppRouting.apply(target, hubs: hubs, memory: spaceMemory, wide: sizeClass == .regular)
            }
            inbox.warp = nil
        }
        .onChange(of: inbox.projectLink, initial: true) { _, link in
            guard let link else { return }
            sheet = nil
            let target = AppRouting.resolveProject(link, hubs: hubs)
            AppRouting.apply(target, hubs: hubs, memory: spaceMemory, wide: sizeClass == .regular)
            inbox.projectLink = nil
        }
        // Content-free relayed push ("公司有 N 项待处理"): switch to that space and show Home.
        .onChange(of: inbox.spaceSwitch, initial: true) { _, targetHub in
            guard let targetHub else { return }
            sheet = nil
            AppRouting.apply(.spaceHome(hubId: targetHub), hubs: hubs, memory: spaceMemory, wide: sizeClass == .regular)
            inbox.spaceSwitch = nil
        }
    }

    private var actions: AppActions {
        AppActions(
            newSession: hubs.canStart ? { sheet = .newSession($0) } : nil,
            addHub: { sheet = .pair },
            notifySettings: { sheet = .notify },
            updates: { sheet = .update },
            firelinkUpdate: { sheet = .firelinkUpdate(hubId: $0) },
            changeAvatar: { sheet = .emoji(hubId: $0, key: $1) },
            rename: { sheet = .rename(hubId: $0, key: $1) },
            askKeeper: { sheet = .keeper($0) },
            openNewTask: { sheet = .newTask($0) },
            addProject: { sheet = .addProject(hubId: $0) },
            scanApprove: { sheet = .scanApprove },
            openPairApproval: { sheet = .pairApproval($0) },
            openDecision: { sheet = .decision(spaceId: $0, initialId: $1) }
        )
    }

    private func activeNavigator(for hubId: String? = nil) -> Navigator {
        spaceMemory.navigator(for: hubId ?? hubs.activeHub?.id ?? "")
    }

    private func openProject(hubId: String, project: HubProject) {
        let loc = project.locations.first
        let place = loc.map { KeeperPlace(hubId: hubId, machineId: $0.machineID, envId: $0.envID, cwd: $0.dir) }
        let route = Route.project(project.name, at: place, hubId: hubId, projectId: project.id)
        var still = Transaction()
        still.disablesAnimations = true
        withTransaction(still) {
            hubs.selectSpace(hubId)
            let nav = spaceMemory.navigator(for: hubId)
            if sizeClass == .regular {
                nav.detail = route
            } else {
                nav.open(route)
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
