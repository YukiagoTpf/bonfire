import PhotosUI
import SwiftUI
import UniformTypeIdentifiers

/// Presentation context for `SessionView` (docs/layout.md 13.5, 13.6, 14.2).
enum SessionDisplayMode {
    case standalone
    case taskLeader(
        activeWorkers: [WorkerCardModel],
        finishedWorkers: [WorkerCardModel],
        waitingForWorkers: Bool,
        isSingleLeader: Bool,
        originSender: TaskOriginSender?,
        openWorkerKey: String?,
        onOpenWorker: (String) -> Void
    )
    case taskWorker(
        originSender: TaskOriginSender?
    )
}

/// A session: its turns, the cards waiting in it, and a box to write to the
/// agent (docs/architecture.md §7.3, §7.4).
struct SessionView: View {
    let hubs: Hubs
    let hub: Hub
    let key: String
    /// When true, scroll straight to the pending question card (or escalated brief) on open.
    let openAtAsk: Bool
    /// Opens another session of the same hub, by key.
    let onOpen: (String) -> Void
    /// Replaces this session's route in place (no history entry for the old one).
    let onReplace: (String) -> Void
    /// Opens a session under this one (a leader's worker, a keeper's
    /// leader): back comes here.
    let onDown: (String) -> Void
    /// Goes to the session over this one (a worker's leader).
    let onUp: (String) -> Void
    /// Opens the welcome page with this session's machine, project and agent.
    let onNewSession: ((NewSessionSeed) -> Void)?
    /// Above the conversation, scrolling with it: a page's own header
    /// (layout H's Fire Keeper).
    let lead: AnyView?
    /// Controls Task/Worker presentation hooks without disturbing standalone sessions.
    let displayMode: SessionDisplayMode
    /// Optional external trigger for opening the session inspector from `TaskPage`'s ⋯ menu.
    let externalInspectorOpen: Binding<Bool>?

    @State private var model: SessionModel
    /// Set when the page first appears; the model follows while it lives.
    @State private var following: SessionModel.Following?
    /// Work lines that are open, by turn and segment.
    @State private var open: Set<String> = []
    /// What is typed, here so that an answer can be quoted into it; kept
    /// on the phone until sent, and on the hub for the other devices
    /// (Drafts).
    @State private var draft: String
    /// Whether the page follows what is added at the bottom: set only by
    /// the user's own scrolling, never by the content growing under them.
    @State private var nearBottom = true
    @State private var atBottom = true
    @State private var scrolling = false
    @State private var position = ScrollPosition(edge: .bottom)
    @State private var loadingEarlier = false
    @State private var terminal = false
    /// Pinned child sheet (Smith -> Leaders, Leader -> Workers) under the summary bar.
    @State private var childrenSheetOpen = false
    /// Context inspector presentation (sheet on compact iPhone, `.inspector` on regular iPad).
    @State private var inspectorOpen = false
    @State private var inspectorFocus: InspectorInitialFocus = .normal
    /// Unified card zone controller above the composer (1/N pager, live timers, per-card drafts & failures).
    @State private var dockController = SessionCardDockController()
    /// Measured session viewport height to cap the card zone at half the screen.
    @State private var viewportHeight: CGFloat = 800
    /// Delivery mode when sending while the agent is working (after_turn vs steer).
    @State private var busyMode: ComposerBusyMode = .afterTurn
    /// Scroll straight to the pending question card (or escalated brief) when opened from 「待处理」.
    @State private var pendingAskScroll = false
    @State private var handledAskToken = 0
    @State private var confirmInterrupt = false
    /// A card to scroll to, asked by the brief.
    @State private var cardShown: String?
    @State private var confirmStopTeam = false
    @State private var confirmEnd = false
    @State private var worktreeBusy: Bonfire_V1_WorktreeAction?
    @State private var worktreeError: String?
    @State private var worktreeForceConfirm: (result: Bonfire_V1_WorktreeResult, base: String)?
    @State private var headlessMoveSheetOpen = false
    @State private var headlessMoveInFlight: HeadlessMoveInFlight?
    @State private var headlessMovePending = false
    @State private var headlessMoveError: String?
    @State private var observedHeadlessMovePhase: HeadlessMovePhase?
    /// Incrementing token passed to `Composer` when a non-empty draft arrives from the hub (interrupt-restore / other device).
    @State private var remoteDraftNonce = 0
    /// Draft on computer blocking a bubble retry (`input_draft` with `clearable`).
    @State private var retryDraftAlert: (bubbleID: UUID, text: String, clearable: String)?
    /// Unrecognized terminal screen blocking a bubble retry (`dialog_open` with `screen_unrecognized`).
    @State private var retryUnrecognizedAlert: UUID?
    /// The page's one line of feedback, above the box (docs/ui-guidelines.md 5.10).
    @State private var board = NoticeBoard()
    @State private var inspectErrorTurnID: String?
    /// The photo picker hangs here, on the page, not on the bar that
    /// redraws while the agent works (F12).
    @State private var pickPhotos = false
    @State private var photos: [PhotosPickerItem] = []
    /// The box takes the keyboard as the page opens: the starting page's
    /// had it.
    @State private var focusFirst: Bool
    @Environment(\.scenePhase) private var phase
    @Environment(\.appActions) private var appActions
    @Environment(\.horizontalSizeClass) private var sizeClass
    @Environment(Navigator.self) private var nav: Navigator?

    init(hubs: Hubs, hub: Hub, key: String, openAtAsk: Bool = false,
         onOpen: @escaping (String) -> Void = { _ in },
         onReplace: ((String) -> Void)? = nil,
         onDown: ((String) -> Void)? = nil, onUp: ((String) -> Void)? = nil,
         onNewSession: ((NewSessionSeed) -> Void)? = nil, lead: AnyView? = nil,
         displayMode: SessionDisplayMode = .standalone,
         externalInspectorOpen: Binding<Bool>? = nil) {
        self.hubs = hubs
        self.hub = hub
        self.key = key
        self.openAtAsk = openAtAsk
        self.onOpen = onOpen
        self.onReplace = onReplace ?? onOpen
        self.onDown = onDown ?? onOpen
        self.onUp = onUp ?? onOpen
        self.onNewSession = onNewSession
        self.lead = lead
        self.displayMode = displayMode
        self.externalInspectorOpen = externalInspectorOpen
        let handed = SessionModel.handed(key)
        _model = State(initialValue: handed?.model ?? SessionModel(link: hub.link, key: key))
        _following = State(initialValue: handed?.following)
        _focusFirst = State(initialValue: handed?.focus ?? false)
        _draft = State(initialValue: Drafts.text(hub: hub.id, session: key))
        #if DEBUG
        if hub.demo {
            let demoTurns = (DemoFleet.sessionTurns(key) ?? DemoFleet.turns(key)).map { t in
                var t = t
                if !hub.demoTeams { t.digest = ""; t.fromTeam = false; t.teamInterjections = [] }
                return t
            }
            _model.wrappedValue.showDemo(demoTurns, suggestion: DemoFleet.suggestion(key))
        }
        #endif
    }

    /// The session as the lists know it, with its team's place.
    private var item: HubSession? {
        summary.map {
            HubSession(
                hubId: hub.id,
                session: $0,
                machine: hub.fleet.machines[$0.ref.machineID]?.name ?? "",
                stale: hub.isStale,
                canStart: hub.fleet.caps($0).start
            )
        }
    }

    /// A worker's leader.
    private var leader: HubSession? {
        guard let s = summary, s.role == .worker, s.hasParent, let p = hub.fleet.sessions[s.parent.key] else { return nil }
        return HubSession(hubId: hub.id, session: p, stale: hub.isStale)
    }

    /// A leader's parent Smith (or keeper), when present.
    private var parentKeeper: HubSession? {
        guard let s = summary, s.role == .leader, s.hasParent, let p = hub.fleet.sessions[s.parent.key] else { return nil }
        return HubSession(hubId: hub.id, session: p, stale: hub.isStale)
    }

    private var summary: SessionSummary? { hub.fleet.sessions[key] }
    private var isReadOnlyWorker: Bool { SessionInspectorRules.isReadOnlyWorker(summary) }
    private var isTaskMode: Bool {
        if case .standalone = displayMode { return false }
        return true
    }
    private var isTaskWorkerMode: Bool {
        if case .taskWorker = displayMode { return true }
        return false
    }
    /// In Task WorkerSheet (`layout.md` 13.6, 14.2), speaking to a Worker does not require TakeOver.
    private var effectiveIsReadOnlyWorker: Bool {
        isTaskWorkerMode ? false : isReadOnlyWorker
    }
    private var composerPlaceholder: String? {
        switch displayMode {
        case .taskLeader: "跟 Leader 说…"
        case .taskWorker: "跟 Worker 说…"
        case .standalone: nil
        }
    }
    private var openWorkerKeyInSheet: String? {
        if case .taskLeader(_, _, _, _, _, let key, _) = displayMode { return key }
        return nil
    }
    private var taskOriginSender: TaskOriginSender? {
        switch displayMode {
        case .taskLeader(_, _, _, _, let sender, _, _): sender
        case .taskWorker(let sender): sender
        case .standalone: nil
        }
    }
    private func handleOpenWorker(_ workerKey: String) {
        if case .taskLeader(_, _, _, _, _, _, let fn) = displayMode {
            fn(workerKey)
        } else {
            onDown(workerKey)
        }
    }
    private var inspectable: Bool {
        SessionInspectorRules.canInspect(
            session: summary,
            turns: model.turns,
            fleet: hub.fleet,
            hasCanonicalProject: canonicalProjectId(for: summary, hub: hub) != nil
        )
    }
    private var childrenSummary: SessionChildrenSummary? {
        guard let it = item else { return nil }
        return SessionChildren.summarize(
            parent: it,
            allSessions: hubs.listed(hubId: hub.id),
            fleet: hub.fleet,
            isOwner: hub.account.role == "owner",
            canSteer: hub.canSteer,
            capsFor: { hub.fleet.caps($0) }
        )
    }
    private var pageTitle: String {
        if let s = summary {
            if s.role == .keeper { return sessionTitle(s, project: projectName(s)) }
            if let it = item { return it.goal }
            return sessionTitle(s, project: projectName(s))
        }
        return model.ref.sessionID
    }
    /// The user's own agent reads as a chat (docs/layout.md 12.4); the others as agents.
    private var chat: Bool { summary?.isFireKeeper == true }

    /// What the Fire Keeper suggests saying next: two at most.
    private var chatSuggestions: [String] {
        #if DEBUG
        if hub.demo { return DemoFleet.fireKeeperSuggestions }
        #endif
        return model.suggestion.isEmpty ? [] : [model.suggestion]
    }
    /// What its environment does: herdr all of it, a plugin what it says (docs/protocol.md §11.11).
    private var caps: EnvCaps { summary.map { hub.fleet.caps($0) } ?? .all }
    private var paneUnverified: Bool { SessionComposerRules.isPaneUnverified(summary) }
    private var canOpenTerminal: Bool { SessionComposerRules.canOpenTerminal(session: summary, caps: caps) }
    /// The agent's own command works only where it runs in a terminal.
    private var resumeCommand: String? { caps.herdr ? summary?.resumeCommand : nil }
    /// The accounts of the session's agent on its computer.
    private var usage: AgentUsage? {
        guard let s = summary else { return nil }
        return hub.fleet.machines[s.ref.machineID]?.usage.first { $0.agent == s.agent }
    }
    private var state: SessionState { summary?.state ?? .unknown }
    /// The session the pane went on with (a new conversation), if any.
    private var continuedKey: String? {
        guard let next = summary?.continuedBy, !next.isEmpty else { return nil }
        return "\(model.ref.machineID)/\(model.ref.envID)/\(next)"
    }

    private var resolvedCommandErrors: [CommandErrorCardModel] {
        guard !chat else { return [] }
        var turnsBySession = SessionTranscriptCache.shared.turnsBySession
        var itemsBySession = SessionTranscriptCache.shared.itemsBySession
        turnsBySession[key] = model.turns
        itemsBySession[key] = model.items
        #if DEBUG
        if hub.demo, let s = summary, s.role == .leader {
            for (k, w) in hub.fleet.sessions where w.role == .worker && w.hasParent && w.parent.key == s.ref.key {
                if turnsBySession[k] == nil { turnsBySession[k] = DemoFleet.sessionTurns(k) ?? DemoFleet.turns(k) }
                if itemsBySession[k] == nil { itemsBySession[k] = DemoFleet.items(k) }
            }
        }
        #endif
        let hubOnline = hub.demo ? !hub.debugOffline : hub.status.isOnline
        let canWrite = hub.account.role == "owner" || hub.account.role == "limited"
        return CommandErrorRules.deriveFromFleet(
            session: summary,
            fleet: hub.fleet,
            turnsBySession: turnsBySession,
            itemsBySession: itemsBySession,
            openWorkerKey: openWorkerKeyInSheet,
            canSend: hubOnline && canWrite && caps.send,
            dismissedKeys: dockController.state.dismissedErrorKeys
        )
    }

    var body: some View {
        let cards = ownPendingCards(hub.fleet.pending, sessionKey: key)
        let dockItems = SessionCardDockBuilder.items(
            session: summary,
            fleet: hub.fleet,
            hasUserLeaders: hub.hasUserLeaders,
            commandErrors: resolvedCommandErrors
        )
        let liveOwnCards = cards.filter { dockController.state.answeredIds[$0.id] == nil }
        // Only this session's own pending interactions count as waiting (R7): a direct Worker's
        // card or worktree ask must not hide the Leader's running thinking line or turn its filament red.
        let waiting = isWaitingOnUser(summary, pendingCards: liveOwnCards.count)
        // Until the turn ends: the session's state may change before the
        // words reach the transcript, and the hub clears them once they have.
        let live = !model.liveTail.isEmpty && model.turns.last?.state == .running
        return sessionObservers(
            sessionModals(
                sessionScrollView(cards: cards, dockItems: dockItems, waiting: waiting, live: live)
            )
        )
    }

    private func sessionScrollView(
        cards: [Interaction],
        dockItems: [SessionDockItem],
        waiting: Bool,
        live: Bool
    ) -> some View {
        ScrollViewReader { proxy in
        ScrollView {
            // 12 between things, a rule between events (docs/ui-guidelines.md 2.4).
            LazyVStack(alignment: .leading, spacing: Space.lg) {
                top
                if let movedFrom = HeadlessMoveRules.movedFromKey(for: summary) {
                    HeadlessMovedFromLine { onDown(movedFrom) }
                }
                if let lead { lead }
                if !isTaskMode, let it = item, showsBrief(it) {
                    BriefHeader(
                        item: it,
                        card: hub.fleet.userCard(it.session),
                        showAsk: dockItems.isEmpty,
                        toCard: toCard(cards),
                        onAnswer: { await answerUserCard(it, $0) },
                        onOpen: { openCard(it) }
                    )
                    .id("brief-ask")
                    .padding(.bottom, Space.xs)
                }
                // Turns the conversation went back past are no longer in it (docs/protocol.md §6.6).
                let shown = model.turns.filter { !isUnchanged($0) && !$0.abandoned }
                let queued = summary.map(TurnFold.queued) ?? (yours: [], team: 0, teamAt: 0)
                let queueEmpty = queued.yours.isEmpty && queued.team == 0 && model.pending.isEmpty
                if chat {
                    // The Fire Keeper: a chat, not an agent's turns (docs/layout.md 12.4).
                    ChatTimeline(
                        hubs: hubs,
                        hub: hub,
                        key: key,
                        turns: shown,
                        items: model.items,
                        live: live ? model.liveTail : "",
                        waiting: waiting,
                        outgoing: queueEmpty ? model.outgoing : [],
                        canOpenTerminal: canOpenTerminal,
                        onRetryOutgoing: { retryOutgoing($0) },
                        onOpenTerminal: { terminal = true },
                        loadItems: { await model.loadItems(from: $0, to: $1) },
                        onOpen: onOpen
                    )
                } else {
                    agentTimeline(shown: shown, live: live, waiting: waiting)
                }
                queue
                if !chat {
                    ForEach(Array(model.outgoing.enumerated()), id: \.element.id) { i, m in
                        if i == 0 && !shown.isEmpty && queueEmpty && state != .working { Divider() }
                        OutgoingTurnBubbleRow(
                            message: m,
                            canOpenTerminal: canOpenTerminal,
                            onRetry: { retryOutgoing(m.id) },
                            onOpenTerminal: { terminal = true }
                        )
                        .transition(.identity)
                    }
                } else if !queueEmpty {
                    ForEach(model.outgoing) { m in
                        OutgoingChatBubbleRow(
                            message: m,
                            canOpenTerminal: canOpenTerminal,
                            onRetry: { retryOutgoing(m.id) },
                            onOpenTerminal: { terminal = true }
                        )
                        .transition(.identity)
                    }
                }
                if let next = continuedKey {
                    Button { onOpen(next) } label: {
                        HStack(spacing: Space.sm) {
                            Text("窗格里开始了新会话")
                            Image(systemName: "arrow.right")
                        }
                        .font(.dsBase)
                        .padding(.horizontal, Space.sm)
                    }
                    .buttonStyle(.bordered)
                    .frame(maxWidth: .infinity)
                }
            }
            .padding(.horizontal, Space.pageMargin)
            .padding(.top, Space.lg)
            .padding(.bottom, 56)
            .frame(maxWidth: readableWidth)
            .frame(maxWidth: .infinity)
            .motion(Motion.sheet, value: (summary?.queued ?? []) + model.pending)
            .motion(Motion.sheet, value: live)
        }
        .background(Color.bg.ignoresSafeArea())
        .scrollPosition($position)
        .task(id: TurnProcess.subagentTranscriptRanges(in: model.turns)) {
            // The initial subscription includes raw items for the latest turn.
            // Load older turns that contain Agent calls without requiring a fold tap.
            for range in TurnProcess.subagentTranscriptRanges(in: model.turns).reversed() {
                guard !Task.isCancelled else { return }
                await model.loadItems(from: range.lowerBound, to: range.upperBound)
            }
        }
        // The brief's "见下方": focus the requested card in the dock (R5).
        .onChange(of: cardShown) { _, id in
            guard let id else { return }
            dockController.updateRawItems(dockItems, agent: summary?.agent ?? "")
            if !dockController.focus(interactionId: id) {
                Motion.animateOrSkip(Motion.sheet) { proxy.scrollTo(id, anchor: .center) }
            }
            cardShown = nil
        }
        .onChange(of: inspectErrorTurnID) { _, turnId in
            guard let turnId else { return }
            nearBottom = false
            Motion.animateOrSkip(Motion.sheet) {
                proxy.scrollTo("turn:\(turnId)", anchor: .center)
            }
            inspectErrorTurnID = nil
        }
        .onChange(of: pendingAskScroll, initial: true) { _, shouldScroll in
            guard shouldScroll else { return }
            tryScrollToPendingAsk(proxy: proxy, cards: cards, dockItems: dockItems)
        }
        .onChange(of: cards.map(\.id)) { _, _ in
            if pendingAskScroll { tryScrollToPendingAsk(proxy: proxy, cards: cards, dockItems: dockItems) }
        }
        .onChange(of: dockItems.map(\.key)) { _, _ in
            if pendingAskScroll { tryScrollToPendingAsk(proxy: proxy, cards: cards, dockItems: dockItems) }
        }
        .onChange(of: model.loaded) { _, _ in
            if pendingAskScroll { tryScrollToPendingAsk(proxy: proxy, cards: cards, dockItems: dockItems) }
        }
        .defaultScrollAnchor(.bottom)
        // Follows new content at the bottom; holds still while reading above,
        // and while earlier turns come in on top.
        .defaultScrollAnchor(nearBottom || loadingEarlier ? .bottom : .top, for: .sizeChanges)
        .onScrollGeometryChange(for: Bool.self) { g in
            g.contentOffset.y + g.containerSize.height >= g.contentSize.height - 80
        } action: { _, v in
            atBottom = v
            if scrolling { nearBottom = v }
        }
        .onScrollPhaseChange { _, phase in
            scrolling = phase == .tracking || phase == .interacting || phase == .decelerating
            if scrolling { nearBottom = atBottom }
        }
        // An answer written live grows by lines at a time, faster than the
        // anchor alone keeps up with: go down with it.
        .onScrollGeometryChange(for: CGFloat.self) { $0.contentSize.height } action: { old, new in
            if new > old && nearBottom && !scrolling && !loadingEarlier { position.scrollTo(edge: .bottom) }
        }
        .scrollDismissesKeyboard(.interactively)
        // A tap on the page, off any control, puts the keyboard away.
        .onTapGesture { hideKeyboard() }
        .onChange(of: draft) { _, t in hub.editDraft(key, t) }
        // Edited later on another device or restored after interrupt: go on from there.
        .onChange(of: summary?.draft.editedAtMs) {
            let t = Drafts.text(hub: hub.id, session: key)
            if t != draft {
                if !t.isEmpty { remoteDraftNonce += 1 }
                draft = t
            }
        }
        .onChange(of: summary?.queued) {
            let yours = summary.map(TurnFold.queued)?.yours.map(\.1) ?? []
            model.reconcileQueued(yours)
        }
        // Docked card zone + composer pinned at the bottom with BarFade above;
        // safeAreaInset avoids iPadOS safeAreaBar/ToolbarBridge loops with Menus inside cards.
        .safeAreaInset(edge: .bottom, spacing: 0) { bottomBar(cards: cards, dockItems: dockItems, needsUser: waiting) }
        }
        .safeAreaBar(edge: .top) { header }
        // Measure viewport height ignoring keyboard safe area (N1) so opening the keyboard
        // does not shrink the dock cap under a focused card TextField while rotation/split still updates it.
        .background {
            Color.clear
                .ignoresSafeArea(.keyboard)
                .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { h in
                    if h > 100, abs(viewportHeight - h) > 1 { viewportHeight = h }
                }
        }
    }

    private func sessionModals<Content: View>(_ content: Content) -> some View {
        content
        .photosPicker(isPresented: $pickPhotos, selection: $photos, maxSelectionCount: 10, matching: .any(of: [.images, .videos]))
        // The title for the back button's history; the bar shows the face (suppressed in Task/Worker host).
        .modifier(SessionChromeModifier(enabled: !isTaskMode, title: pageTitle) {
            sessionToolbar
        })
        .onChange(of: externalInspectorOpen?.wrappedValue ?? false) { _, openRequested in
            if openRequested {
                openInspector(.normal)
            } else if inspectorOpen {
                inspectorOpen = false
            }
        }
        .onChange(of: inspectorOpen) { _, isOpen in
            if !isOpen && externalInspectorOpen?.wrappedValue == true {
                externalInspectorOpen?.wrappedValue = false
            }
        }
        .confirmationDialog("结束会话？", isPresented: $confirmEnd, titleVisibility: .visible) {
            Button("结束会话", role: .destructive) { end(closePane: false) }
            Button("结束并关掉窗格", role: .destructive) { end(closePane: true) }
        } message: {
            Text("agent 会正常退出，对话留在已结束里，可以再恢复")
        }
        .environment(board)
        .environment(\.blobSource, model.blobSource)
        .environment(\.gallery) { [model] in pageImages(model.turns.filter { !$0.abandoned }, session: model.ref.key) }
        .navigationDestination(isPresented: $terminal) { TerminalView(hub: hub, key: key) }
        .sheet(isPresented: $headlessMoveSheetOpen) {
            if let s = summary {
                HeadlessMoveConfirmSheet(
                    offerMethod: s.headlessMove.offerMethod,
                    busy: HeadlessMoveRules.isSessionBusy(s, turns: model.turns),
                    onSubmit: { interrupt in
                        await sendHeadlessMove(interrupt: interrupt)
                    }
                )
            }
        }
        .sheet(isPresented: $childrenSheetOpen) {
            if let cs = childrenSummary, let parentItem = item {
                ChildrenSheet(
                    hubs: hubs,
                    parent: parentItem,
                    summary: cs,
                    parentTitle: pageTitle,
                    parentTurns: model.turns,
                    parentItems: model.items,
                    isPresented: $childrenSheetOpen,
                    onSelectChild: { onDown($0) }
                )
            }
        }
        .modifier(SessionInspectorPresentation(
            isRegularWidth: sizeClass == .regular,
            isPresented: Binding(get: { inspectable && inspectorOpen }, set: { inspectorOpen = $0 }),
            inspectorContent: { inspectorBody(isSheet: false) },
            sheetContent: { inspectorBody(isSheet: true) }
        ))
        .confirmationDialog("解散队伍？", isPresented: $confirmStopTeam, titleVisibility: .visible) {
            Button("解散队伍", role: .destructive) { stopTeam() }
        } message: {
            Text("Leader 和它的 Worker 都会结束，页签关掉，改动留在各自的目录里")
        }
        .alert(
            "电脑上有没发出去的字",
            isPresented: Binding(get: { retryDraftAlert != nil }, set: { if !$0 { retryDraftAlert = nil } }),
            presenting: retryDraftAlert
        ) { d in
            Button("清空并发送", role: .destructive) { retryOutgoing(d.bubbleID, clearDraft: d.clearable) }
            Button("取消", role: .cancel) {}
        } message: { d in
            Text("输入框里现在是：\n\(d.text)\n\n清空它再发你的消息？")
        }
        .alert(
            "认不出终端现在的画面",
            isPresented: Binding(get: { retryUnrecognizedAlert != nil }, set: { if !$0 { retryUnrecognizedAlert = nil } }),
            presenting: retryUnrecognizedAlert
        ) { bubbleID in
            Button("仍然发送") { retryOutgoing(bubbleID, sendAnyway: true) }
            if canOpenTerminal {
                Button("看终端") { terminal = true }
            }
            Button("取消", role: .cancel) {}
        } message: { _ in
            Text("可能有菜单或对话框开着，也可能只是没认出来。先看一眼终端，没挡着再发。")
        }
        .alert(
            WorktreeRules.confirmDeleteTitle,
            isPresented: Binding(get: { worktreeForceConfirm != nil }, set: { if !$0 { worktreeForceConfirm = nil } }),
            presenting: worktreeForceConfirm
        ) { _ in
            Button(WorktreeRules.confirmForceButtonTitle, role: .destructive) {
                worktreeForceConfirm = nil
                deleteWorktree(force: true)
            }
            Button("取消", role: .cancel) {
                worktreeForceConfirm = nil
            }
        } message: { info in
            Text(WorktreeRules.lossWarning(result: info.result, base: info.base))
        }
    }

    private func sessionObservers<Content: View>(_ content: Content) -> some View {
        content
        .onAppear {
            if following == nil { following = SessionModel.Following(model) }
            SessionModel.taken(key)
            model.setWorking(state == .working)
            busyMode = ComposerBusyMode.defaultMode(for: summary, fleet: hub.fleet)
            checkOpenAtAskOnAppear()
            observedHeadlessMovePhase = summary?.headlessMove.phase
            #if DEBUG
            if hub.demo,
               ProcessInfo.processInfo.environment["BONFIRE_DEMO_HEADLESS_SHEET"] == "1",
               HeadlessMoveRules.canShowMenuItem(for: summary, canMoveHeadless: hub.canMoveHeadless) {
                headlessMoveSheetOpen = true
            }
            if hub.demo,
               ProcessInfo.processInfo.environment["BONFIRE_DEMO_WORKTREE_DELETE_ALERT"] == "1",
               WorktreeRules.canShowAskCard(session: summary, hasUserLeaders: hub.hasUserLeaders) {
                Task { @MainActor in
                    try? await Task.sleep(for: .milliseconds(350))
                    deleteWorktree(force: false)
                }
            }
            if hub.demo,
               ProcessInfo.processInfo.environment["BONFIRE_DEMO_INSPECTOR"] == "1" {
                openInspector(.normal)
            }
            #endif
        }
        .onChange(of: summary?.headlessMove) { _, next in
            headlessMovePending = false
            if let next, next.phase != .unspecified {
                headlessMoveError = nil
            }
        }
        .onChange(of: summary?.headlessMove.phase) { _, next in
            let previous = observedHeadlessMovePhase
            observedHeadlessMovePhase = next
            if let rep = HeadlessMoveRules.replacementKey(for: summary),
               HeadlessMoveRules.shouldAutoJump(from: previous, to: next, replacementKey: rep, currentKey: key) {
                headlessMoveSheetOpen = false
                onReplace(rep)
            }
        }
        .onChange(of: nav?.askToken ?? 0) { _, token in
            guard token != handledAskToken,
                  let nav,
                  nav.askRoute == Route.session(hub: hub.id, key: key)
            else { return }
            handledAskToken = token
            pendingAskScroll = true
            nav.consumeAsk()
        }
        #if DEBUG
        // The demo's reply a little after the page opens: a new event, the
        // one before it still open (§11.3).
        .task {
            guard hub.demo, let reply = DemoFleet.reply(key) else { return }
            try? await Task.sleep(for: .seconds(8))
            model.appendDemo(reply)
        }
        #endif
        // Seen while it finishes in front of the user (docs/architecture.md §6.4).
        // Back in front on this page: what finished meanwhile is seen now.
        .onChange(of: phase) { _, p in
            if p == .active && state == .unread { Task { await model.markSeen() } }
        }
        .onChange(of: state) { _, s in
            model.setWorking(s == .working)
            if s == .unread { Task { await model.markSeen() } }
            // Stopped without taking what was queued: the transcript would
            // have shown it by now.
            if s != .working && !model.pending.isEmpty {
                Task {
                    try? await Task.sleep(for: .seconds(15))
                    if state != .working { model.dropPending() }
                }
            }
        }
    }

    @ViewBuilder
    private func agentTimeline(shown: [Turn], live: Bool, waiting: Bool) -> some View {
        // Every turn in order, none folded away; a finished turn's
        // process is its 已处理 line (docs/layout.md §11.3).
        let entries = TurnFold.timeline(shown)
        let turns = entries.compactMap(\.turn)
        let team = TurnFold.teamWords(turns)
        let firstOriginTurnId: String? = taskOriginSender != nil
            ? turns.first(where: { $0.fromTeam && (!$0.prompt.isEmpty || !$0.promptAttachments.isEmpty) })?.turnID
            : nil
        let workerPlacement: TaskTurnWorkerPlacement? = {
            guard case let .taskLeader(activeW, finishedW, _, isSingle, _, _, _) = displayMode else {
                return nil
            }
            return TaskTurnWorkerPlacement.place(
                turns: turns,
                activeWorkers: activeW,
                finishedWorkers: finishedW,
                leaderKey: key,
                isSingleLeader: isSingle,
                fleet: hub.fleet
            )
        }()
        let isSingleLeaderTask: Bool = {
            if case let .taskLeader(_, _, _, isSingle, _, _, _) = displayMode { return isSingle }
            return true
        }()
        let allListed = hubs.listed(hubId: hub.id)
        let smithLeaders = item?.role == .keeper && item != nil
            ? allListed.filter { $0.parentID == item!.id && $0.role == .leader }
            : []
        let dispatches = smithLeaders.isEmpty
            ? []
            : SessionChildren.placeDispatches(
                leaders: smithLeaders,
                turns: turns,
                tasks: hub.fleet.tasks,
                allSessions: allListed,
                fleet: hub.fleet
            )
        let afterTurn = Dictionary(grouping: dispatches.filter { $0.afterTurnID != nil }) { $0.afterTurnID ?? "" }

        ForEach(dispatches.filter { $0.afterTurnID == nil }) { d in
            SmithDispatchRow(placement: d) { onDown(d.leader.session.ref.key) }
        }
        ForEach(entries) { entry in
            switch entry {
            case .clear(let t):
                ClearLine(turn: t)
            case .turn(let t, let rule):
                if rule { Divider() }
                turnView(
                    t,
                    live: live,
                    waiting: waiting,
                    teamWords: team[t.turnID] ?? [],
                    originSender: t.turnID == firstOriginTurnId ? taskOriginSender : nil,
                    suppressTeamWords: isTaskMode
                )
                .id("turn:\(t.turnID)")
                if let wp = workerPlacement {
                    taskWorkerTurnCards(
                        active: wp.activeAfterTurn[t.turnID] ?? [],
                        finished: wp.finishedAnchorTurnId == t.turnID ? wp.finishedWorkers : [],
                        showParentLeader: !isSingleLeaderTask
                    )
                }
                ForEach(afterTurn[t.turnID] ?? []) { d in
                    SmithDispatchRow(placement: d) { onDown(d.leader.session.ref.key) }
                }
            }
        }
        if let wp = workerPlacement {
            taskWorkerTurnCards(
                active: wp.unplacedActive,
                finished: wp.finishedAnchorTurnId == nil ? wp.finishedWorkers : [],
                showParentLeader: !isSingleLeaderTask
            )
        }
        if case let .taskLeader(activeW, _, waitingWorkers, _, _, _, _) = displayMode,
           waitingWorkers && state != .working {
            WaitingForWorkersLine(
                errors: activeW.count(where: { $0.mark == .error }),
                waiting: activeW.count(where: { $0.mark == .needs }),
                working: activeW.count(where: \.isWorking)
            )
        }
    }

    @ViewBuilder
    private func taskWorkerTurnCards(
        active: [WorkerCardModel],
        finished: [WorkerCardModel],
        showParentLeader: Bool
    ) -> some View {
        if !active.isEmpty {
            VStack(alignment: .leading, spacing: Space.sm) {
                ForEach(active) { w in
                    TaskWorkerCardView(
                        worker: w,
                        showParentLeader: showParentLeader,
                        turnStartedAtMs: hub.fleet.sessions[w.id]?.turnStartedAtMs,
                        onTap: { handleOpenWorker(w.id) }
                    )
                }
            }
        }
        if !finished.isEmpty {
            CompletedWorkersFoldRow(
                workers: finished,
                style: .inline,
                showParentLeader: showParentLeader,
                onSelect: { handleOpenWorker($0) }
            )
        }
    }

    private func hasBrief(_ it: HubSession) -> Bool {
        !it.session.brief.goal.isEmpty || !it.session.brief.now.isEmpty || it.askLine != nil
    }

    /// Whether the page starts with the brief: one is there, or the
    /// session waits, or it has a part in a team.
    private func showsBrief(_ it: HubSession) -> Bool {
        hasBrief(it) || it.waitsOnYou || it.role != .unspecified
    }

    private func openInspector(_ focus: InspectorInitialFocus) {
        hideKeyboard()
        inspectorFocus = focus
        inspectorOpen = true
    }

    @ViewBuilder
    private func inspectorBody(isSheet: Bool) -> some View {
        SessionInspectorView(
            hubs: hubs,
            hub: hub,
            sessionKey: key,
            model: model,
            summary: summary,
            initialFocus: inspectorFocus,
            isSheet: isSheet,
            onDismissSheet: { inspectorOpen = false },
            onOpenSession: { onDown($0) }
        )
    }

    private func checkOpenAtAskOnAppear() {
        if let nav, nav.askToken != handledAskToken, nav.askRoute == Route.session(hub: hub.id, key: key) {
            handledAskToken = nav.askToken
            pendingAskScroll = true
            nav.consumeAsk()
        } else if openAtAsk {
            pendingAskScroll = true
        }
    }

    private func tryScrollToPendingAsk(proxy: ScrollViewProxy, cards: [Interaction], dockItems: [SessionDockItem]) {
        guard let target = SessionInspectorRules.resolveAskScrollTarget(summary: summary, ownCards: cards, fleet: hub.fleet) else {
            return
        }
        pendingAskScroll = false
        dockController.updateRawItems(dockItems, agent: summary?.agent ?? "")
        Task { @MainActor in
            try? await Task.sleep(for: .milliseconds(60))
            switch target {
            case .card(let id):
                if !dockController.focus(target: .card(id: id)) {
                    Motion.animateOrSkip(Motion.sheet) { proxy.scrollTo(id, anchor: .center) }
                }
            case .briefAsk:
                if !dockController.focus(target: .briefAsk) {
                    nearBottom = false
                    Motion.animateOrSkip(Motion.sheet) { proxy.scrollTo("brief-ask", anchor: .top) }
                }
            case .worktreeAsk:
                if !dockController.focus(target: .worktreeAsk) {
                    Motion.animateOrSkip(Motion.sheet) { proxy.scrollTo("worktree-ask", anchor: .center) }
                }
            }
        }
    }

    /// The brief's 「回答」 for a card it cannot answer itself (one that
    /// cannot be undone, ui-guidelines 6.4): to the whole card. A Worker's,
    /// passed up: that Worker's page. Its own: the conversation, scrolled
    /// to the card.
    private func openCard(_ s: HubSession) {
        guard let card = hub.fleet.userCard(s.session) else { return }
        if card.session.key != s.session.ref.key {
            onDown(card.session.key)
            return
        }
        cardShown = card.id
    }

    /// The brief's way down to the card it asks about, when that card is on
    /// this page; nil: it is answered in the brief.
    private func toCard(_ cards: [Interaction]) -> (() -> Void)? {
        guard let it = item, let card = hub.fleet.userCard(it.session), cards.contains(where: { $0.id == card.id }) else { return nil }
        return { cardShown = card.id }
    }

    /// What waits for the agent to take it, under the turns.
    @ViewBuilder private var queue: some View {
        // Typed while it works: waiting in the agent's queue (docs/protocol.md §6.5, ui-guidelines 8.13).
        // Claude's queue shows in its transcript and can be worked from here.
        // The team's are one line, not the user's to withdraw (§11.3).
        let queued = summary.map(TurnFold.queued) ?? (yours: [], team: 0, teamAt: 0)
        let total = queued.yours.count + model.pending.count
        ForEach(Array(queued.yours.enumerated()), id: \.element.0) { n, q in
            // The team's line where its first one is in the queue.
            if n == queued.teamAt && queued.team > 0 { TeamQueuedLine(count: queued.team).transition(.opacity) }
            Bubble(text: q.1, note: queuedLabel(at: n, count: total), systemImage: "clock", queued: true)
                .contextMenu { queueMenu(q.0, q.1) }
                .transition(.asymmetric(insertion: .push(from: .bottom), removal: .opacity))
        }
        if queued.team > 0 && queued.teamAt == queued.yours.count {
            TeamQueuedLine(count: queued.team)
                .transition(.opacity)
        }
        // Sent from here while Codex or Pi worked: the app's own queue,
        // worked where the agent allows (AgentInfo.actions).
        ForEach(Array(model.pending.enumerated()), id: \.offset) { i, q in
            Bubble(text: q, note: queuedLabel(at: queued.yours.count + i, count: total), systemImage: "clock", queued: true)
                .contextMenu { queueMenu(i, q, local: true) }
                .transition(.asymmetric(insertion: .push(from: .bottom), removal: .opacity))
        }
    }

    /// Under the title: at most one pinned bar (Worker只读 bar or Smith/Leader summary line), plus offline banner if needed.
    @ViewBuilder private var header: some View {
        VStack(spacing: 0) {
            if !isTaskMode { teamHeader }
            if let currentItem = item, currentItem.session.hasParentToldTrouble {
                parentToldNotice(currentItem)
            }
            headlessMoveHeaderNotice
            if hub.status.isOffline && !hub.demo { linkNotice }
        }
        .motion(Motion.easeOut(Motion.base), value: hub.status.isOffline)
    }

    private var headlessMoveHeaderNotice: some View {
        HeadlessMoveHeaderNotice(
            spec: HeadlessMoveRules.notice(for: summary, canMoveHeadless: hub.canMoveHeadless),
            pending: headlessMovePending,
            inFlight: headlessMoveInFlight,
            requestError: headlessMoveError,
            onOpenConfirm: {
                headlessMoveError = nil
                headlessMoveSheetOpen = true
            },
            onInterrupt: {
                Task { _ = await sendHeadlessMove(interrupt: true) }
            },
            onCancel: {
                Task { _ = await sendHeadlessMove(cancel: true) }
            },
            onRetry: {
                headlessMoveError = nil
                headlessMoveSheetOpen = true
            },
            onOpenReplacement: { onOpen($0) },
            onDismissError: { headlessMoveError = nil }
        )
    }

    private func sendHeadlessMove(interrupt: Bool = false, cancel: Bool = false) async -> String? {
        guard let ref = summary?.ref, headlessMoveInFlight == nil else { return nil }
        let kind: HeadlessMoveInFlight = cancel ? .cancel : (interrupt ? .interrupt : .start)
        headlessMoveInFlight = kind
        headlessMoveError = nil
        let before = summary?.headlessMove
        let err = await hub.moveToHeadless(ref, interrupt: interrupt, cancel: cancel)
        headlessMoveInFlight = nil
        if let err {
            headlessMoveError = err
            return err
        }
        if !cancel && summary?.headlessMove == before {
            headlessMovePending = true
        }
        return nil
    }

    private func parentToldNotice(_ currentItem: HubSession) -> some View {
        TimelineView(.periodic(from: .now, by: 60)) { ctx in
            let now = Int64(ctx.date.timeIntervalSince1970 * 1000)
            if let note = currentItem.parentToldTroubleNote(now: now) {
                NoticeLine(kind: .warning, text: note)
                    .font(.footnote)
                    .noticeSurface()
                    .padding(.horizontal, 12).padding(.vertical, 4)
                    .frame(maxWidth: readableWidth)
                    .frame(maxWidth: .infinity)
            }
        }
    }

    /// The hub is lost for more than a few seconds: one line under the
    /// title, gone once it is back (docs/ui-guidelines.md 5.6, 5.10;
    /// docs/layout.md §9.7).
    private var linkNotice: some View {
        NoticeLine(kind: .warning, text: "连不上 Firelink，正在重连",
                   action: NoticeAction(label: "重新连接") {
                       hub.link.start()
                       hub.link.kick()
                   })
            .font(.footnote)
            .noticeSurface()
            .padding(.horizontal, 12).padding(.vertical, 4)
            .frame(maxWidth: readableWidth)
            .frame(maxWidth: .infinity)
            .transition(.blurReplace)
            .onAppear { AccessibilityNotification.Announcement("连不上 Firelink，正在重连").post() }
    }

    @ViewBuilder private var teamHeader: some View {
        if let it = item {
            if it.role == .worker {
                let canWrite = hub.account.role == "owner" || hub.account.role == "limited"
                WorkerBar(
                    item: it,
                    leader: leader,
                    canTakeOver: WorkerTakeOverRules.canOfferTakeOver(
                        session: summary,
                        canSteer: hub.canSteer,
                        canWrite: canWrite
                    ),
                    onLeader: { if let l = leader { onUp(l.session.ref.key) } },
                    onTakeOver: { await takeOver() }
                )
                .padding(.horizontal, Space.lg)
                .padding(.vertical, Space.sm)
                .frame(maxWidth: readableWidth)
                .frame(maxWidth: .infinity)
            } else if let cs = childrenSummary {
                ChildrenEntry(style: .summarySheet, summary: cs) {
                    childrenSheetOpen = true
                }
                .padding(.horizontal, Space.lg)
                .padding(.vertical, Space.sm)
                .frame(maxWidth: readableWidth)
                .frame(maxWidth: .infinity)
            }
        }
    }

    @ViewBuilder
    private func troubleBarIfNeeded() -> some View {
        if let currentItem = item, currentItem.session.hasUserFacingTrouble {
            SessionTroubleBar(
                hubs: hubs,
                item: currentItem,
                onOpenTerminal: { terminal = true },
                onEnd: {
                    if currentItem.role == .leader && hub.canSteer {
                        confirmStopTeam = true
                    } else {
                        confirmEnd = true
                    }
                }
            )
        }
    }

    @ViewBuilder
    private func bottomBar(cards: [Interaction], dockItems: [SessionDockItem], needsUser: Bool) -> some View {
        let hideResume = item?.session.hasUserFacingTrouble == true && item?.session.isInterruptedTrouble == true
        VStack(spacing: Space.md) {
            troubleBarIfNeeded()
            // Keep a single card dock mounted above the bottom bar across paneUnverified / readOnlyWorker / composer (N2, N3):
            // a Leader whose own pane cannot be verified still receives Worker escalations and worktree asks.
            if SessionComposerRules.canShowCardDock(session: summary) {
                SessionCardDockView(
                    hubs: hubs,
                    hub: hub,
                    session: summary,
                    rawItems: dockItems,
                    maxHeight: max(240, viewportHeight * 0.5),
                    canOpenTerminal: canOpenTerminal,
                    worktreeBusy: worktreeBusy,
                    worktreeError: worktreeError,
                    controller: dockController,
                    openWorkerKey: openWorkerKeyInSheet,
                    taskMode: isTaskMode,
                    onOpenWorker: { handleOpenWorker($0) },
                    onInspectCommandError: { card in
                        inspectErrorTurnID = card.turnId
                    },
                    onOpenTerminal: { terminal = true },
                    onKeepWorktree: { keepWorktree() },
                    onDeleteWorktree: { deleteWorktree(force: false) },
                    onDismissWorktreeError: { worktreeError = nil }
                )
            }
            switch SessionComposerRules.bottomBarKind(session: summary, isReadOnlyWorker: effectiveIsReadOnlyWorker) {
            case .paneUnverifiedWarning:
                NoticeLine(kind: .warning, text: SessionComposerRules.paneUnverifiedWarning)
                    .font(.dsSm)
                    .noticeSurface()
                    .padding(.horizontal, Space.lg)
                    .padding(.bottom, Space.md)
                    .frame(maxWidth: readableWidth)
                    .frame(maxWidth: .infinity)
            case .readOnlyWorker:
                readOnlyBottomBar(cards: cards)
            case .composer:
                Composer(
                    model: model,
                    fleet: hub.fleet,
                    text: $draft,
                    busyMode: $busyMode,
                    working: state == .working,
                    needsUser: needsUser,
                    ended: summary?.hostStatus == .notRunning,
                    asking: cards.contains { if case .question = $0.content { true } else { false } },
                    session: summary,
                    usage: usage,
                    taskStop: taskStop,
                    pickPhotos: $pickPhotos,
                    photos: $photos,
                    focusFirst: focusFirst,
                    caps: caps,
                    interrupts: false,
                    chat: chat,
                    quick: chat ? chatSuggestions : [],
                    customPlaceholder: composerPlaceholder,
                    remoteDraftNonce: remoteDraftNonce,
                    onSendStarted: {
                        nearBottom = true
                        position.scrollTo(edge: .bottom)
                    },
                    onOpenTerminal: canOpenTerminal ? { terminal = true } : nil,
                    hideResume: hideResume
                )
            }
        }
        .background { BarFade() }
    }

    @ViewBuilder
    private func readOnlyBottomBar(cards: [Interaction]) -> some View {
        let running = summary?.hostStatus != .notRunning
        let canWrite = hub.account.role == "owner" || hub.account.role == "limited"
        let canInterrupt = running && caps.interrupt && state == .working && canWrite
        let asking = cards.contains { if case .question = $0.content { true } else { false } }
        let fromBoard = board.current != nil
        let lineNotice = board.current ?? model.error.map {
            NoticeBoard.Notice(kind: .error, text: "没取到消息：" + $0, action: NoticeAction(label: "重连") { hub.link.kick() })
        }

        if lineNotice != nil || canInterrupt {
            VStack(spacing: 8) {
                if let n = lineNotice {
                    NoticeLine(kind: n.kind, text: n.text, action: n.action)
                        .font(.footnote)
                        .noticeSurface()
                        .contentShape(.rect)
                        .onTapGesture { if fromBoard && n.kind != .progress { board.clear() } }
                        .padding(.horizontal, 12)
                }
                if canInterrupt {
                    Button(role: .destructive) {
                        if asking { confirmInterrupt = true } else { interruptReadOnlyWorker() }
                    } label: {
                        Label("中断这一轮", systemImage: "stop.fill")
                            .font(.subheadline.weight(.medium))
                            .frame(minHeight: 36)
                    }
                    .buttonStyle(.glass)
                    .tint(Color.danger)
                    .confirmationDialog("中断这一轮？", isPresented: $confirmInterrupt, titleVisibility: .visible) {
                        Button("仍然中断", role: .destructive) { interruptReadOnlyWorker() }
                        Button("取消", role: .cancel) {}
                    } message: {
                        Text("会取消 \(agentLabel(summary?.agent ?? "claude")) 的提问。要回答，在上面选")
                    }
                }
            }
            .padding(.bottom, 8)
            .frame(maxWidth: readableWidth)
            .frame(maxWidth: .infinity)
        }
    }

    private func interruptReadOnlyWorker() {
        board.clear()
        Task {
            if let e = await model.interrupt() { board.fail("没中断成：" + e) }
        }
    }

    @ToolbarContentBuilder
    private var sessionToolbar: some ToolbarContent {
        let running = SessionComposerRules.isRunningForToolbar(summary)
        let isCompact = sizeClass != .regular
        let newSession = caps.start ? onNewSession : nil
        let canChangesShortcut = SessionInspectorRules.canInspectChanges(
            session: summary, turns: model.turns, hasCanonicalProject: canonicalProjectId(for: summary, hub: hub) != nil
        )
        let canOfferHeadlessMove = HeadlessMoveRules.canShowMenuItem(for: summary, canMoveHeadless: hub.canMoveHeadless)
        let canDeleteWorktree = WorktreeRules.canShowDeleteMenuItem(session: summary, hasUserLeaders: hub.hasUserLeaders)
        let hasSharedMenuActions = canChangesShortcut
            || canOfferHeadlessMove
            || canDeleteWorktree
            || newSession != nil
            || (hub.canSetEmoji && summary != nil)
            || (hub.canRename && summary != nil)
            || projectDestination != nil
            || parentKeeper != nil
            || (running && caps.focus)
            || resumeCommand != nil
            || (running && caps.end)
        let hasCompactMenuActions = hasSharedMenuActions || inspectable || (running && caps.terminal)

        ToolbarItem(placement: .principal) { titleView }
            .sharedBackgroundVisibility(.hidden)
        ToolbarItemGroup(placement: .topBarTrailing) {
            if isCompact {
                // Design-system 7.2 (phone): single ⋯ menu hosting 检视, 改动, 终端, 切到无头, 结束 & capability-gated actions.
                if hasCompactMenuActions {
                    Menu("更多会话操作", systemImage: "ellipsis.circle") {
                        if inspectable {
                            Button("检视", systemImage: "sidebar.right") {
                                if inspectorOpen && inspectorFocus == .normal {
                                    inspectorOpen = false
                                } else {
                                    openInspector(.normal)
                                }
                            }
                        }
                        if canChangesShortcut {
                            Button("改动", systemImage: "plus.forwardslash.minus") { openInspector(.changes) }
                        }
                        if running && caps.terminal {
                            Button("终端", systemImage: "terminal") { terminal = true }
                        }
                        if let pk = parentKeeper {
                            let pname = projectName(pk.session)
                            let label = pname.isEmpty ? "Keeper" : HNames.projectKeeper(pname)
                            Button("回到 \(label)", systemImage: "arrow.uturn.backward") {
                                onUp(pk.session.ref.key)
                            }
                        }
                        commonMenuSections(running: running, newSession: newSession)
                    }
                }
            } else {
                // Regular width (iPad, V4): keep inspector toggle & terminal button beside ⋯ with same gating.
                if inspectable {
                    Button("检视", systemImage: "sidebar.right") {
                        if inspectorOpen && inspectorFocus == .normal {
                            inspectorOpen = false
                        } else {
                            openInspector(.normal)
                        }
                    }
                }
                if running && caps.terminal {
                    Button("终端", systemImage: "terminal") { terminal = true }
                }
                if hasSharedMenuActions {
                    Menu("更多会话操作", systemImage: "ellipsis.circle") {
                        if canChangesShortcut {
                            Button("改动", systemImage: "plus.forwardslash.minus") { openInspector(.changes) }
                        }
                        if let pk = parentKeeper {
                            let pname = projectName(pk.session)
                            let label = pname.isEmpty ? "Keeper" : HNames.projectKeeper(pname)
                            Button("回到 \(label)", systemImage: "arrow.uturn.backward") {
                                onUp(pk.session.ref.key)
                            }
                        }
                        commonMenuSections(running: running, newSession: newSession)
                    }
                }
            }
        }
    }

    private var projectDestination: (name: String, hubId: String, machineId: String, pid: String?)? {
        guard let s = summary, !s.isFireKeeper else { return nil }
        let canonicalName = hub.hasLedger && !s.projectID.isEmpty ? (hub.fleet.projects[s.projectID]?.name ?? "") : ""
        let pname = canonicalName.isEmpty ? projectName(s) : canonicalName
        guard !pname.isEmpty else { return nil }
        let pid = hub.hasLedger && !s.projectID.isEmpty ? s.projectID : nil
        return (pname, hub.id, s.ref.machineID, pid)
    }

    @ViewBuilder
    private func commonMenuSections(running: Bool, newSession: ((NewSessionSeed) -> Void)?) -> some View {
        if let onNewSession = newSession, let s = summary {
            Button(hub.hasUserLeaders ? "新建任务" : "新建会话", systemImage: "plus") {
                // R2 + WSL: target the runtime sharing this session's filesystem
                // (native or its WSL distro); empty env -> NewSessionSheet R3 row.
                let fsKey = MachineFilesystem.key(forEnvID: s.ref.envID)
                let runtimeEnv = MachineGroups.startableRuntime(in: hub.fleet, machineId: s.ref.machineID, fsKey: fsKey)?.envID ?? ""
                onNewSession(NewSessionSeed(hubId: hub.id, machineId: s.ref.machineID, envId: runtimeEnv,
                                            cwd: s.cwd, launcher: s.launcher, agent: s.agent,
                                            workspace: s.workspaceName.trimmingCharacters(in: .whitespaces)))
            }
        }
        if hub.canSetEmoji && summary != nil {
            Button("换头像", systemImage: "face.smiling") { appActions.changeAvatar(hub.id, key) }
        }
        if hub.canRename && summary != nil {
            Button("改名字", systemImage: "character.cursor.ibeam") { appActions.rename(hub.id, key) }
        }
        if let dest = projectDestination, let nav {
            Button("打开项目", systemImage: "folder") {
                nav.open(.project(dest.name, at: KeeperPlace(hubId: dest.hubId, machineId: dest.machineId),
                                  hubId: dest.pid != nil ? dest.hubId : nil, projectId: dest.pid))
            }
        }
        if HeadlessMoveRules.canShowMenuItem(for: summary, canMoveHeadless: hub.canMoveHeadless) {
            Button("切到无头", systemImage: BonfireIcon.moveToHeadless.systemName) {
                headlessMoveError = nil
                headlessMoveSheetOpen = true
            }
            .disabled(headlessMoveInFlight != nil)
        }
        if running && caps.focus {
            Button("回到电脑", systemImage: "desktopcomputer") { returnToComputer() }
        }
        if let cmd = resumeCommand {
            Section {
                Button("复制恢复命令", systemImage: "doc.on.doc") {
                    UIPasteboard.general.string = cmd
                    board.done("已复制恢复命令")
                }
            }
        }
        if running && caps.end {
            Section {
                if summary?.role == .leader && hub.canSteer {
                    Button("解散队伍", systemImage: "person.2.slash", role: .destructive) { confirmStopTeam = true }
                } else {
                    Button("结束会话", systemImage: "stop.circle", role: .destructive) { confirmEnd = true }
                        .disabled(state == .working)
                }
            }
        }
        if WorktreeRules.canShowDeleteMenuItem(session: summary, hasUserLeaders: hub.hasUserLeaders) {
            Section {
                Button(WorktreeRules.menuDeleteTitle, systemImage: "trash", role: .destructive) {
                    deleteWorktree(force: false)
                }
                .disabled(worktreeBusy != nil)
            }
        }
    }

    private func keepWorktree() {
        guard let ref = summary?.ref, worktreeBusy == nil else { return }
        worktreeBusy = .keep
        worktreeError = nil
        Task {
            let res = await hub.resolveWorktree(ref, action: .keep, force: false)
            worktreeBusy = nil
            if let err = res.error {
                worktreeError = err
            } else {
                board.done("已保留 worktree")
            }
        }
    }

    private func deleteWorktree(force: Bool) {
        guard let s = summary, worktreeBusy == nil else { return }
        let ref = s.ref
        let base = s.worktree.base
        let isCard = WorktreeRules.canShowAskCard(session: s, hasUserLeaders: hub.hasUserLeaders)
        worktreeBusy = .delete
        worktreeError = nil
        Task {
            let res = await hub.resolveWorktree(ref, action: .delete, force: force)
            worktreeBusy = nil
            if let err = res.error {
                if isCard {
                    worktreeError = err
                } else {
                    board.fail(err)
                }
                return
            }
            guard let result = res.result else { return }
            if !result.done {
                worktreeForceConfirm = (result: result, base: base)
                return
            }
            board.done(result.branchKept ? "已删除 worktree（分支已保留）" : "已删除 worktree")
        }
    }

    /// A turn as it went, with its bubbles' menus.
    private func turnView(
        _ t: Turn,
        live: Bool,
        waiting: Bool = false,
        teamWords: [String] = [],
        originSender: TaskOriginSender? = nil,
        suppressTeamWords: Bool = false
    ) -> some View {
        TurnView(turn: t, cwd: summary?.cwd ?? "", items: model.items, open: $open,
                 loadItems: { await model.loadItems(from: $0, to: $1) },
                 onQuote: { draft = quote($0) + draft },
                 // What it writes now goes with the turn under way.
                 live: live && t.turnID == model.turns.last?.turnID ? model.liveTail : "",
                 onRetry: t.turnID == model.turns.last?.turnID && canRetry ? { retry() } : nil,
                 teamWords: teamWords,
                 originSender: originSender,
                 suppressTeamWords: suppressTeamWords,
                 waiting: waiting,
                 background: summary?.background ?? []) { text, note, files in
            let bubble = Bubble(text: text, note: note, systemImage: note == nil ? "" : BonfireIcon.interject.systemName, attachments: files)
            if note == nil, canRewind {
                bubble.contextMenu { promptMenu(t) }
            } else {
                bubble
            }
        }
    }

    /// Answers the card that is the user's for a session (a worker's passed
    /// up to its leader's brief, or its own).
    private func answerUserCard(_ s: HubSession, _ r: Resolution) async -> String? {
        guard let card = hub.fleet.userCard(s.session) else { return "这个问题不在了" }
        return await answerCard(hubs, hub: hub.id, interaction: card.id, r)
    }

    private func stopTeam() {
        Task {
            await board.run("正在解散队伍…", done: "已解散队伍", failed: "队伍没解散") {
                await hubs.stopTeam(hub.id, key: key)
            }
        }
    }

    private func takeOver() async {
        await board.run("正在接管…", done: "已接管，它的提问会直接给你", failed: "没接管成") {
            await hubs.takeOver(hub.id, key: key)
        }
    }

    private func end(closePane: Bool) {
        // What failed and what to do (docs/ui-guidelines.md 5.4).
        Task {
            await board.run("正在结束会话…", done: nil, failed: "会话没结束") {
                await model.endSession(closePane: closePane).map { "\($0)。再试一次，或者在电脑上退出 agent" }
            }
        }
    }

    private var canRetry: Bool {
        SessionComposerRules.canRetry(
            session: summary,
            caps: caps,
            state: state,
            canWrite: hub.account.role == "owner" || hub.account.role == "limited"
        )
    }

    /// After the agent gave up on a passing error: go on.
    private func retry() {
        Task {
            switch await model.send("继续", msgID: UUID().uuidString) {
            case .sent: board.clear()
            case .refused(let r, _): board.fail("没重试成：" + refusalText(r))
            case .unknown(let retryable, _):
                board.fail(retryable ? "可能没发出去，去终端看看" : "可能已经发出去了，先看看对话里有没有")
            case .failed(let why): board.fail("没重试成：" + why)
            }
        }
    }

    private func retryOutgoing(_ id: UUID, clearDraft: String = "", sendAnyway: Bool = false) {
        board.clear()
        Task {
            await model.retryOutgoing(
                id: id,
                clearDraft: clearDraft,
                sendAnyway: sendAnyway,
                queuedTexts: { summary.map(TurnFold.queued)?.yours.map(\.1) ?? [] },
                agent: { summary?.agent ?? "" },
                onRefused: { refusal, msg in
                    if !refusal.clearable.isEmpty {
                        retryDraftAlert = (id, refusal.draft, refusal.clearable)
                    } else if refusal.refusal == .dialogOpen && refusal.screenUnrecognized && !sendAnyway {
                        retryUnrecognizedAlert = id
                    } else {
                        let text = refusal.refusal == .dialogOpen && refusal.screenUnrecognized ? "没发出去：" + msg : msg
                        board.fail(text + (!refusal.draft.isEmpty ? "：「\(refusal.draft)」" : ""))
                    }
                },
                onFailed: { msg in
                    board.fail(msg)
                }
            )
        }
    }

    /// What the session's agent lets the phone do (docs/protocol.md §6.5–6.7).
    private var actions: Set<String> { summary.map { hub.fleet.actions($0) } ?? [] }

    /// How its background tasks can be stopped from here.
    private var taskStop: TaskStop {
        guard hub.account.role == "owner" || hub.account.role == "limited" else { return .none }
        if actions.contains("background.stop") { return .each }
        return actions.contains("background.stop_all") ? .all : .none
    }

    /// Going back works where the agent offers it, from a device that may
    /// write, while it does nothing.
    private var canRewind: Bool {
        SessionComposerRules.canRewind(
            session: summary,
            actions: actions,
            state: state,
            canWrite: hub.account.role == "owner" || hub.account.role == "limited"
        )
    }

    /// Long press on one of the user's messages: go back to before it, the
    /// message back in the box (docs/protocol.md §6.6). Only Claude puts
    /// the code back too.
    @ViewBuilder private func promptMenu(_ t: Turn) -> some View {
        if actions.contains("rewind.code") {
            Menu("从这里重来", systemImage: "arrow.uturn.backward") {
                Button("回退对话和代码") { rewind(t, code: true) }
                Button("只回退对话") { rewind(t, code: false) }
            }
        } else {
            Button("从这里重来", systemImage: "arrow.uturn.backward") { rewind(t, code: false) }
        }
        Button("复制", systemImage: "doc.on.doc") { UIPasteboard.general.string = t.prompt }
    }

    private func rewind(_ t: Turn, code: Bool) {
        // Later turns with the same words, to tell them apart.
        let first = { (s: String) in s.trimmingCharacters(in: .whitespacesAndNewlines).components(separatedBy: "\n")[0] }
        let skip = model.turns.filter { $0.seqFrom > t.seqFrom && !$0.abandoned && first($0.prompt) == first(t.prompt) }.count
        Task {
            let (done, error) = await model.rewind(t, skip: skip, restoreCode: code)
            if error == nil {
                draft = draft.isEmpty ? t.prompt : draft + "\n" + t.prompt
            }
            if let error {
                board.fail("没回退成：" + error)
                return
            }
            var text = "已回到这句话之前，这句话放回输入框了"
            if code, done?.codeRestored == false { text += "（这一段没有可回退的代码）" }
            board.done(text)
        }
    }

    /// Long press on a queued message: what the agent allows. local: one
    /// the app shows itself (Codex, Pi).
    @ViewBuilder private func queueMenu(_ i: Int, _ text: String, local: Bool = false) -> some View {
        if hub.account.role == "owner" || hub.account.role == "limited" {
            if actions.contains("queue.send_now") {
                Button("立即发送", systemImage: "paperplane") { queue(.sendNow, i, text, local: local) }
            }
            if actions.contains("queue.withdraw") {
                Button("撤回", systemImage: "arrow.uturn.backward") { queue(.withdraw, i, text, local: local) }
            }
        }
        Button("复制", systemImage: "doc.on.doc") { UIPasteboard.general.string = text }
    }

    /// Send now hands every queued message over mid-turn (Codex and Pi stop
    /// what runs to do it); withdraw puts the message back in the box,
    /// after what is typed there.
    private func queue(_ kind: Bonfire_V1_QueueActionKind, _ i: Int, _ text: String, local: Bool = false) {
        Task {
            let (taken, error) = await model.queueAction(kind, index: i, text: text)
            if let taken, kind == .withdraw {
                draft = draft.isEmpty ? taken : draft + "\n" + taken
                if local { Motion.animate(Motion.easeOut(Motion.base)) { model.forgetPending(text) } }
            }
            if let error {
                board.fail((kind == .withdraw ? "没撤回：" : "没发出去：") + error)
                return
            }
            let sent = summary?.agent == "claude" ? "已交给 agent" : "已打断，交给 agent 了"
            board.done(kind == .withdraw ? "已撤回，放回输入框了" : sent)
        }
    }

    /// The terminal and the cards go back to the computer, and herdr there
    /// shows this session (docs/architecture.md §8.6).
    private func returnToComputer() {
        Task {
            let (done, error) = await model.returnToComputer()
            if let error {
                board.fail("没切过去：" + error)
                return
            }
            var text = "电脑上已切到这个会话"
            if let n = done?.handedBack, n > 0 { text += " · \(n) 个问题交回终端" }
            board.done(text)
        }
    }

    /// The bar's title (design-system 7.2): 28 pt face, title, and one line 「acme-api · Leader」 + compact state.
    private var titleView: some View {
        let cardsCount = ownPendingCards(hub.fleet.pending, sessionKey: key).count
        let pname: String = {
            guard let s = summary else { return "" }
            if hub.hasLedger && !s.projectID.isEmpty, let canonical = hub.fleet.projects[s.projectID]?.name, !canonical.isEmpty {
                return canonical
            }
            return projectName(s)
        }()
        let sub = SessionHeaderSubtitle.build(
            session: summary,
            fleet: hub.fleet,
            projectName: pname,
            pendingCards: cardsCount,
            hubOffline: hub.status.isOffline && !hub.demo
        )

        return HStack(spacing: Space.sm) {
            if let s = summary {
                if s.isFireKeeper {
                    FireKeeperAvatar(size: 28, hubId: hub.id)
                } else {
                    SessionFace(hubId: hub.id, session: s, project: pname, size: 28)
                }
            }
            VStack(alignment: .leading, spacing: 1) {
                Text(pageTitle)
                    .font(.dsBaseMedium)
                    .foregroundStyle(Color.textPrimary)
                    .lineLimit(1)
                // V2: use full available width; shorten project name first, never cut role or state.
                HStack(spacing: Space.xxs) {
                    if !sub.projectPart.isEmpty {
                        Text(sub.projectPart)
                            .font(.dsXs)
                            .foregroundStyle(Color.textSecondary)
                            .lineLimit(1)
                            .truncationMode(.tail)
                            .layoutPriority(1)
                    }
                    if let roleWord = sub.rolePart, !roleWord.isEmpty {
                        if !sub.projectPart.isEmpty {
                            Text("·")
                                .font(.dsXs)
                                .foregroundStyle(Color.textTertiary)
                                .fixedSize()
                                .layoutPriority(2)
                                .accessibilityHidden(true)
                        }
                        Text(roleWord)
                            .font(.dsXs)
                            .foregroundStyle(Color.textSecondary)
                            .lineLimit(1)
                            .fixedSize()
                            .layoutPriority(2)
                    }
                    if let stateWord = sub.stateText {
                        if !sub.contextLine.isEmpty {
                            Text("·")
                                .font(.dsXs)
                                .foregroundStyle(Color.textTertiary)
                                .fixedSize()
                                .layoutPriority(3)
                                .accessibilityHidden(true)
                        }
                        HStateMark(kind: sub.stateMark, size: 7)
                            .frame(width: 9, height: 9)
                            .layoutPriority(3)
                        Text(stateWord)
                            .font(.dsXs)
                            .foregroundStyle(stateTextColor(for: sub.stateMark))
                            .lineLimit(1)
                            .fixedSize()
                            .layoutPriority(3)
                    }
                }
            }
            .fixedSize(horizontal: false, vertical: true)
        }
        .accessibilityElement(children: .combine)
        .accessibilityLabel([pageTitle, sub.spoken].filter { !$0.isEmpty }.joined(separator: "，"))
    }

    private func stateTextColor(for mark: HStateMarkKind) -> Color {
        switch mark {
        case .asks: StateTone.needsYou.text
        case .error: Color.danger
        case .offline: Color.textTertiary
        default: Color.textSecondary
        }
    }

    @ViewBuilder private var top: some View {
        if !model.loaded {
            ProgressView().frame(maxWidth: .infinity).padding(24)
        } else if model.hasEarlier && !model.turns.isEmpty {
            ProgressView().controlSize(.small).frame(maxWidth: .infinity)
                .task(id: model.turns.first?.turnID) {
                    loadingEarlier = true
                    await model.loadEarlier()
                    loadingEarlier = false
                }
        }
    }
}

/// Under the bar at the bottom: the answer fades out over a short stretch
/// above it, so nothing shows sharp between and through the chips (F20),
/// and no line cuts it off either (docs/ui-guidelines.md 8.8, F25).
private struct BarFade: View {
    private static let fade: CGFloat = 56

    var body: some View {
        let page = Color.bg
        VStack(spacing: 0) {
            LinearGradient(stops: [
                .init(color: page.opacity(0), location: 0),
                .init(color: page.opacity(0.3), location: 0.3),
                .init(color: page.opacity(0.7), location: 0.6),
                .init(color: page.opacity(0.92), location: 0.85),
                .init(color: page, location: 1),
            ], startPoint: .top, endPoint: .bottom)
            .frame(height: Self.fade)
            page
        }
        .padding(.top, -Self.fade)
        .ignoresSafeArea(edges: .bottom)
        .allowsHitTesting(false)
    }
}

/// Puts the keyboard away, whichever field has it.
@MainActor func hideKeyboard() {
    UIApplication.shared.sendAction(#selector(UIResponder.resignFirstResponder), to: nil, from: nil, for: nil)
}

/// An answer quoted at the top of a reply: its start, in 「」.
private func quote(_ answer: String) -> String {
    let line = answer.split(whereSeparator: \.isNewline)
        .map { $0.trimmingCharacters(in: .whitespaces).trimmingCharacters(in: CharacterSet(charactersIn: "#>-* ")) }
        .first { !$0.isEmpty } ?? ""
    return "「\(line.count > 80 ? line.prefix(79) + "…" : line)」\n"
}

/// What you said, on the right, with the files sent with it. A note under
/// it says when it is not a plain prompt: still queued, or taken in
/// mid-turn.
struct Bubble: View {
    let text: String
    var note: String?
    var systemImage = ""
    var attachments: [Attachment] = []
    var queued = false

    var body: some View {
        VStack(alignment: .trailing, spacing: 4) {
            if !attachments.isEmpty { AttachmentList(attachments: attachments) }
            if !text.isEmpty {
                Text(text)
                    .font(.dsMd)
                    .lineLimit(30)
                    .foregroundStyle(queued ? Color.textSecondary : Color.textPrimary)
                    .padding(.horizontal, Space.xl)
                    .padding(.vertical, Space.md)
                    .background(Color.bubbleOut, in: .rect(cornerRadius: Radius.bubble, style: .continuous))
                    .overlay {
                        if queued {
                            RoundedRectangle(cornerRadius: Radius.bubble, style: .continuous)
                                .strokeBorder(Color.lineStrong, style: StrokeStyle(lineWidth: 1, dash: [4, 3]))
                        }
                    }
                    .textSelection(.enabled)
            }
            if let note {
                Label(note, systemImage: systemImage).font(.caption2).foregroundStyle(.secondary)
            }
        }
        .frame(maxWidth: .infinity, alignment: .trailing)
        .padding(.leading, 48)
    }
}

/// Single-row session composer (docs/design-system.md 5.3, 6, 7.2):
/// `+` (attachments, model, effort, permission, busy-mode), multiline field,
/// non-spinner `ContextRingGauge`, and the sole solid `Color.ink` send/stop button,
/// topped with `HearthFilament` (ember breathing while working, steady red when needing user).
private struct Composer: View {
    let model: SessionModel
    let fleet: Fleet
    @Binding var text: String
    @Binding var busyMode: ComposerBusyMode
    let working: Bool
    let needsUser: Bool
    let ended: Bool
    /// A question card waits: stopping would cancel the question (F17).
    let asking: Bool
    let session: SessionSummary?
    let usage: AgentUsage?
    let taskStop: TaskStop
    @Binding var pickPhotos: Bool
    @Binding var photos: [PhotosPickerItem]
    var focusFirst = false
    var caps = EnvCaps.all
    /// A worker its leader steers: the first message here asks first
    /// (docs/layout.md §11.3).
    var interrupts = false
    /// The Fire Keeper's chat: no model or effort pills, its own words in
    /// the box, and up to two quick replies (docs/layout.md 12.4).
    var chat = false
    var quick: [String] = []
    var customPlaceholder: String? = nil
    var remoteDraftNonce = 0
    var onSendStarted: () -> Void = {}
    var onOpenTerminal: (() -> Void)? = nil
    var hideResume = false

    @State private var focusedFirst = false
    @State private var askInterrupt = false
    @State private var interruptAgreed = false
    @State private var resuming = false
    @State private var optionsOpen = false
    @State private var showUsage = false
    @State private var showBackground = false
    @State private var pendingAttach: ComposerAttachAction?
    @State private var askPhotos = 0
    @State private var showCamera = false
    @State private var showFiles = false
    @Environment(NoticeBoard.self) private var board
    @Environment(\.displayScale) private var displayScale
    @Environment(\.horizontalSizeClass) private var horizontalSizeClass
    /// A draft on the computer that blocks sending, and the key that clears it.
    @State private var draft: (text: String, clearable: String)?
    /// Unrecognized terminal screen blocking sending (`dialog_open` + `screen_unrecognized`).
    @State private var screenUnrecognized = false
    @State private var msgID = UUID().uuidString
    @State private var sent = 0
    /// The message just sent and when: dictation still going when send was
    /// tapped writes its final words back after the box was cleared (F26).
    @State private var lastSent: (text: String, at: Date)?
    @State private var failed = 0
    @State private var stopped = 0
    @State private var confirmStop = false
    /// Files to go with the message, uploading or uploaded.
    @State private var outgoing = Outgoing()
    @FocusState private var focused: Bool

    private var typed: Bool { !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }
    /// What follows an "@" at the end of the text (at its start or after a space).
    private var atQuery: String? {
        guard let r = text.range(of: #"@[^\s@]*$"#, options: .regularExpression) else { return nil }
        if r.lowerBound > text.startIndex && !text[text.index(before: r.lowerBound)].isWhitespace { return nil }
        return String(text[r].dropFirst())
    }

    /// What follows the slash while a slash command is typed, before any space.
    private var slashQuery: String? {
        text.hasPrefix("/") && !text.contains(where: \.isWhitespace) ? String(text.dropFirst()) : nil
    }
    private var primaryAction: ComposerPrimaryAction {
        SessionComposerRules.primaryAction(
            working: working,
            canInterrupt: caps.interrupt,
            hasText: typed,
            hasAttachments: !outgoing.isEmpty
        )
    }
    private var stop: Bool { primaryAction == .stop }
    private var showGhostStop: Bool {
        SessionComposerRules.showsSecondaryStop(
            working: working,
            canInterrupt: caps.interrupt,
            hasText: typed,
            hasAttachments: !outgoing.isEmpty
        )
    }
    private var canSend: Bool { outgoing.ready && (typed || !outgoing.files.isEmpty) }
    private var supportsSteer: Bool { ComposerBusyMode.supportsSteer(session: session, fleet: fleet) }
    private var effectiveBusyMode: ComposerBusyMode {
        ComposerBusyMode.supportsBoth(session: session, fleet: fleet)
            ? busyMode
            : ComposerBusyMode.defaultMode(for: session, fleet: fleet)
    }
    private var runningBackgroundCount: Int {
        guard let s = session, !chat, !ended, fleet.supportsBackgroundTasks(s) else { return 0 }
        return BackgroundTasks.runningCount(s.background, hostStatus: s.hostStatus)
    }
    private var filamentState: HearthFilament.State {
        SessionComposerRules.filamentState(working: working, needsUser: needsUser)
    }
    private var placeholderText: String {
        if working { return effectiveBusyMode.placeholder }
        if let customPlaceholder, !customPlaceholder.isEmpty { return customPlaceholder }
        if chat { return "跟 \(HNames.fireKeeper) 说…" }
        return "发给 agent"
    }

    var body: some View {
        let hairline = 1 / max(displayScale, 1)
        VStack(alignment: .leading, spacing: Space.sm) {
            // What the agent suggests sending next, over the bar; a tap puts
            // it in the box to edit and send (docs/ui-polish.md U7, F18, F25).
            if chat {
                if caps.send && !ended && !working && !typed && outgoing.files.isEmpty && !quick.isEmpty {
                    ViewThatFits(in: .horizontal) {
                        HStack(spacing: Space.md) { ForEach(quick.prefix(2), id: \.self) { quickReply($0) } }
                        quick.first.map { quickReply($0) }
                    }
                    .frame(maxWidth: .infinity)
                    .motionTransition(.blurReplace)
                }
            } else if caps.send && !ended && !working && !typed && outgoing.files.isEmpty && !model.suggestion.isEmpty {
                Button {
                    text = model.suggestion
                    focused = true
                } label: {
                    Label(model.suggestion, systemImage: "sparkles")
                        .font(.dsBase).lineLimit(2).multilineTextAlignment(.center)
                        .padding(.horizontal, Space.lg).padding(.vertical, Space.md)
                        .frame(minHeight: 44)
                }
                .buttonStyle(.plain)
                .bonfireCard(cornerRadius: Radius.composer)
                .accessibilityHint("填进输入框")
                .frame(maxWidth: .infinity)
                .motionTransition(.blurReplace)
            }
            notice
            VStack(alignment: .leading, spacing: Space.md) {
                if ended {
                    // Run again where its environment can (docs/protocol.md §11.11).
                    if caps.start && !chat && !hideResume { resumeButton }
                } else {
                    // Visible 「后台 N」 indicator while background tasks run (R6), and quiet
                    // read-only status (model, permission mode, context ring) when !caps.send.
                    if !caps.send {
                        readOnlyStatusStrip
                    } else if runningBackgroundCount > 0, let s = session {
                        HStack {
                            backgroundChip(session: s, count: runningBackgroundCount)
                            Spacer(minLength: 0)
                        }
                    }
                    // Typing a slash command: the agent's commands to pick from.
                    if caps.send, caps.commands, let q = slashQuery, outgoing.files.isEmpty {
                        CommandPalette(commands: model.commands, query: q) { name in
                            text = "/" + name
                            send()
                        }
                        .task { await model.loadCommands() }
                        .motionTransition(.move(edge: .bottom).combined(with: .opacity))
                    }
                    // Typing "@": the directory's files to pick from.
                    if caps.send, caps.files, let q = atQuery {
                        FilePalette(model: model, query: q) { path in
                            if let r = text.range(of: #"@[^\s@]*$"#, options: .regularExpression) {
                                text.replaceSubrange(r, with: "@" + path + " ")
                            }
                        }
                        .motionTransition(.move(edge: .bottom).combined(with: .opacity))
                    }
                    if caps.send, !outgoing.isEmpty {
                        OutgoingFiles(outgoing: outgoing)
                            .motionTransition(.move(edge: .bottom).combined(with: .opacity))
                    }
                    if caps.send {
                        // Single-row composer with top-edge hearth filament (design-system 5.3, 6, 7.2).
                        HStack(alignment: .bottom, spacing: Space.md) {
                            plusButton

                            TextField(placeholderText, text: $text, axis: .vertical)
                                .font(.dsMd)
                                .foregroundStyle(Color.textPrimary)
                                .lineLimit(1...8)
                                // Not disabled while sending: that took the
                                // keyboard away and brought it back (F5, F6).
                                .focused($focused)
                                .onChange(of: remoteDraftNonce) { _, _ in
                                    lastSent = nil
                                }
                                .onChange(of: text) { _, t in
                                    guard let l = lastSent, Date.now.timeIntervalSince(l.at) < 5, !t.isEmpty else { return }
                                    if Drafts.sameWords(t, l.text) { text = "" }
                                }
                                .onAppear {
                                    if focusFirst && !focusedFirst { focusedFirst = true; focused = true }
                                }
                                .padding(.vertical, Space.md)
                                .frame(minHeight: 36)

                            if let s = session, !chat, horizontalSizeClass == .regular {
                                SessionModelPillButton(
                                    session: s,
                                    model: model,
                                    fleet: fleet,
                                    envCaps: caps,
                                    autoOpenOnAppear: demoOpenModelPopover
                                )
                                SessionPermissionPillButton(session: s, model: model, fleet: fleet, envCaps: caps)
                                    .environment(board)
                            }

                            if let s = session, !chat, s.contextWindow > 0 {
                                Button { showUsage = true } label: {
                                    ContextRingGauge(used: s.contextTokens, window: s.contextWindow)
                                }
                                .buttonStyle(.plain)
                                .frame(minHeight: 36)
                                .accessibilityLabel("看上下文与用量")
                                .accessibilityValue("上下文 \(Int((contextFraction(s.contextTokens, s.contextWindow) * 100).rounded()))%")
                                .popover(isPresented: $showUsage) {
                                    UsagePanel(session: s, usage: usage, onCompact: caps.options ? { compactContext() } : nil)
                                        .presentationCompactAdaptation(.sheet)
                                        .presentationDetents([.medium, .large])
                                }
                            }

                            if showGhostStop {
                                Button {
                                    if asking { confirmStop = true } else { interrupt() }
                                } label: {
                                    Image(systemName: "stop.circle")
                                        .font(.dsLg)
                                        .foregroundStyle(Color.textSecondary)
                                        .frame(width: 34, height: 36)
                                        .contentShape(.rect)
                                }
                                .buttonStyle(.plain)
                                .accessibilityLabel("中断这一轮")
                            }

                            key
                        }
                        .padding(.horizontal, Space.md)
                        .padding(.vertical, Space.sm)
                        .background(Color.raised, in: .rect(cornerRadius: Radius.composer, style: .continuous))
                        .overlay {
                            RoundedRectangle(cornerRadius: Radius.composer, style: .continuous)
                                .strokeBorder(Color.lineInput, lineWidth: hairline)
                        }
                        .overlay(alignment: .top) {
                            HearthFilament(state: filamentState)
                        }
                        .shadow(color: Color.black.opacity(0.06), radius: 6, x: 0, y: 2)
                    }
                }
            }
        }
        .padding(.horizontal, Space.lg)
        .padding(.bottom, Space.sm)
        .frame(maxWidth: readableWidth)
        .frame(maxWidth: .infinity)
        .motion(Motion.snappy, value: stop)
        .motion(Motion.snappy, value: showGhostStop)
        .motion(Motion.snappy, value: board.shape)
        .motion(Motion.snappy, value: model.error)
        .motion(Motion.snappy, value: model.suggestion)
        .motion(Motion.snappy, value: slashQuery == nil)
        .motion(Motion.snappy, value: atQuery == nil)
        .motion(Motion.snappy, value: outgoing.files.map(\.id))
        .motion(Motion.snappy, value: outgoing.loading)
        .onAppear {
            outgoing.upload = { [model] in try await model.upload($0) }
            outgoing.fail = { [board] in board.fail($0) }
            #if DEBUG
            if model.demo,
               ProcessInfo.processInfo.environment["BONFIRE_DEMO_DELIVER"] == "unrecognized-alert" {
                let filter = ProcessInfo.processInfo.environment["BONFIRE_DEMO_DELIVER_SESSION"] ?? ""
                if filter.isEmpty || model.ref.key.hasSuffix(filter) {
                    if text.isEmpty { text = "继续跑登录回归测试" }
                    screenUnrecognized = true
                }
            }
            if model.demo,
               ProcessInfo.processInfo.environment["BONFIRE_DEMO_OPEN_OPTIONS"] == "1",
               horizontalSizeClass != .regular {
                optionsOpen = true
            }
            #endif
        }
        .onChange(of: askPhotos) { pickPhotos = true }
        .onChange(of: photos) { _, picked in
            guard !picked.isEmpty else { return }
            photos = []
            outgoing.take(picked)
        }
        .sheet(isPresented: $optionsOpen, onDismiss: { triggerPendingAttach() }) {
            ComposerOptionsSheet(
                session: session,
                usage: usage,
                model: model,
                fleet: fleet,
                caps: caps,
                taskStop: taskStop,
                chat: chat,
                ended: ended,
                busyMode: $busyMode,
                onAttach: { pendingAttach = $0 },
                onCompact: { compactContext() }
            )
            .environment(board)
        }
        .fileImporter(isPresented: $showFiles, allowedContentTypes: [.item], allowsMultipleSelection: true) { result in
            guard case .success(let urls) = result else { return }
            for u in urls { outgoing.add(file: u) }
        }
        .fullScreenCover(isPresented: $showCamera) {
            CameraPicker { img in
                guard let data = img.jpegData(compressionQuality: 0.9) else { return }
                outgoing.add(image: data, name: "photo-\(Outgoing.stamp()).jpg")
            }
            .ignoresSafeArea()
        }
        .sensoryFeedback(.success, trigger: sent)
        .sensoryFeedback(.error, trigger: failed)
        .sensoryFeedback(.impact(weight: .heavy), trigger: stopped)
        // Interrupting is Esc, which also cancels a question waiting on screen.
        .confirmationDialog("中断这一轮？", isPresented: $confirmStop, titleVisibility: .visible) {
            Button("仍然中断", role: .destructive) { interrupt() }
            Button("取消", role: .cancel) {}
        } message: {
            Text("会取消 \(agentLabel(session?.agent ?? "claude")) 的提问。要回答，在上面选")
        }
        .confirmationDialog("打断 Leader 的安排？", isPresented: $askInterrupt, titleVisibility: .visible) {
            Button("仍然发送") { interruptAgreed = true; send() }
            Button("取消", role: .cancel) {}
        } message: {
            Text("这个 Worker 是 Leader 开的。你的话会直接发给它，Leader 不知道。要自己管它，先点上面的「接管」")
        }
        .alert("电脑上有没发出去的字", isPresented: Binding(get: { draft != nil }, set: { if !$0 { draft = nil } }), presenting: draft) { d in
            Button("清空并发送", role: .destructive) { send(clear: d.clearable) }
            Button("取消", role: .cancel) {}
        } message: { d in
            Text("输入框里现在是：\n\(d.text)\n\n清空它再发你的消息？")
        }
        .alert("认不出终端现在的画面", isPresented: $screenUnrecognized) {
            Button("仍然发送") { send(sendAnyway: true) }
            if let onOpenTerminal {
                Button("看终端") { onOpenTerminal() }
            }
            Button("取消", role: .cancel) {}
        } message: {
            Text("可能有菜单或对话框开着，也可能只是没认出来。先看一眼终端，没挡着再发。")
        }
    }

    private func backgroundChip(session s: SessionSummary, count: Int) -> some View {
        Button { showBackground = true } label: {
            HStack(spacing: Space.xs) {
                Image(systemName: "timer")
                    .font(.dsXsMedium)
                Text("后台 \(count)")
                    .font(.dsXsMedium)
                    .monospacedDigit()
            }
            .foregroundStyle(Color.textSecondary)
            .padding(.horizontal, Space.md)
            .padding(.vertical, Space.xs)
            .frame(minHeight: 28)
            .bonfireCard(cornerRadius: Radius.composer)
        }
        .buttonStyle(.plain)
        .accessibilityLabel("后台任务 \(count) 个工作中")
        .popover(isPresented: $showBackground) {
            BackgroundPanel(session: s, model: model, taskStop: taskStop)
                .presentationCompactAdaptation(.sheet)
                .presentationDetents([.medium, .large])
        }
    }

    @ViewBuilder private var readOnlyStatusStrip: some View {
        let modelLabel = (!chat && session != nil && !session!.model.isEmpty) ? modelName(session!.model) : ""
        let perm = (!chat && session != nil) ? permission(session!.agent, session!.permissionMode) : nil
        let hasContext = (!chat && (session?.contextWindow ?? 0) > 0)
        let hasBg = runningBackgroundCount > 0
        if !modelLabel.isEmpty || perm != nil || hasContext || hasBg || stop {
            HStack(spacing: Space.md) {
                if !modelLabel.isEmpty {
                    Text(modelLabel)
                        .font(.dsXsMedium)
                        .foregroundStyle(Color.textSecondary)
                        .lineLimit(1)
                }
                if let perm {
                    Text(perm.name)
                        .font(.dsXs)
                        .foregroundStyle(perm.loud ? Color.warning : Color.textTertiary)
                        .lineLimit(1)
                }
                if hasBg, let s = session {
                    backgroundChip(session: s, count: runningBackgroundCount)
                }
                Spacer(minLength: 0)
                if hasContext, let s = session {
                    Button { showUsage = true } label: {
                        ContextRingGauge(used: s.contextTokens, window: s.contextWindow)
                    }
                    .buttonStyle(.plain)
                    .frame(minHeight: 32)
                    .accessibilityLabel("看上下文与用量")
                    .accessibilityValue("上下文 \(Int((contextFraction(s.contextTokens, s.contextWindow) * 100).rounded()))%")
                    .popover(isPresented: $showUsage) {
                        UsagePanel(session: s, usage: usage, onCompact: nil)
                            .presentationCompactAdaptation(.sheet)
                            .presentationDetents([.medium, .large])
                    }
                }
                if stop {
                    key
                }
            }
            .padding(.horizontal, Space.lg)
            .padding(.vertical, Space.sm)
            .bonfireCard(cornerRadius: Radius.composer)
        }
    }

    private var demoOpenModelPopover: Bool {
        #if DEBUG
        return model.demo
            && horizontalSizeClass == .regular
            && ProcessInfo.processInfo.environment["BONFIRE_DEMO_OPEN_OPTIONS"] == "1"
        #else
        return false
        #endif
    }

    private var plusButton: some View {
        Button {
            focused = false
            optionsOpen = true
        } label: {
            Image(systemName: "plus")
                .font(.dsBaseMedium)
                .foregroundStyle(Color.textSecondary)
                .frame(width: 34, height: 34)
                .background(Color.sunken, in: Circle())
                .frame(minWidth: 36, minHeight: 36)
                .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .accessibilityLabel("输入选项")
        .accessibilityHint("添加附件或修改模型、思考强度、权限模式")
    }

    private func triggerPendingAttach() {
        guard let action = pendingAttach else { return }
        pendingAttach = nil
        switch action {
        case .photos:
            if pickPhotos {
                pickPhotos = false
                askPhotos += 1
            } else {
                pickPhotos = true
            }
        case .camera:
            showCamera = true
        case .files:
            showFiles = true
        }
    }

    private func compactContext() {
        Task {
            await board.run("正在压缩上下文…", done: "已压缩上下文", failed: "没压缩成") { await model.compact() }
        }
    }

    /// The sole solid `Color.ink` round button on the session page:
    /// sends; with nothing typed while the agent works, stops it (design-system 2.3, 6).
    private var key: some View {
        let enabled = stop || canSend
        return Button(action: tapKey) {
            Image(systemName: stop ? "stop.fill" : "arrow.up")
                .contentTransition(.symbolEffect(.replace))
                .font(.dsSmMedium)
                .foregroundStyle(enabled ? Color.onInk : Color.textDisabled)
                .frame(width: 34, height: 34)
                .background(enabled ? Color.ink : Color.sunken, in: Circle())
                .frame(minWidth: 36, minHeight: 36)
                .contentShape(.circle)
        }
        .buttonStyle(.plain)
        .disabled(!enabled)
        .accessibilityLabel(stop ? "中断这一轮" : working ? effectiveBusyMode.placeholder : "发送消息")
    }

    /// The page's notice, else why the page could not load (with a retry):
    /// the one line of feedback, above the box (docs/ui-guidelines.md 5.10).
    /// A tap puts it away; one under way stays until it ends.
    @ViewBuilder private var notice: some View {
        if let n = board.current {
            NoticeLine(kind: n.kind, text: n.text, action: n.action)
                .font(.dsSm)
                .noticeSurface()
                .contentShape(.rect)
                .onTapGesture { if n.kind != .progress { board.clear() } }
                .accessibilityAction(named: "关掉提示") { board.clear() }
                .motionTransition(.blurReplace)
                .id(n.id)
        } else if let e = model.error {
            NoticeLine(kind: .error, text: e, action: NoticeAction(label: "重新加载会话", run: model.retry))
                .font(.dsSm)
                .noticeSurface()
                .motionTransition(.blurReplace)
        }
    }

    /// Shown in place of the box when the session has ended: runs the agent
    /// again with the same conversation (docs/features.md §2.2).
    @ViewBuilder private var resumeButton: some View {
        Button {
            guard let s = session else { return }
            resuming = true
            board.clear()
            Task {
                if let e = await model.resume(cwd: s.cwd, launcher: s.launcher, workspace: s.workspaceName) {
                    board.fail("会话没恢复：" + e)
                }
                resuming = false
            }
        } label: {
            HStack(spacing: Space.md) {
                if resuming {
                    ProgressView().tint(Color.onInk)
                } else {
                    Image(systemName: "play.fill")
                }
                Text("恢复会话")
            }
            .font(.dsBaseMedium)
            .foregroundStyle(Color.onInk)
            .frame(maxWidth: .infinity).frame(height: 44)
            .background(Color.ink, in: Capsule())
        }
        .buttonStyle(.plain)
        .disabled(resuming || session == nil)
        .accessibilityLabel("恢复会话")
    }

    /// A quick reply: a tap puts it in the box to edit and send (F18).
    private func quickReply(_ words: String) -> some View {
        Button {
            text = words
            focused = true
        } label: {
            Text(words)
                .font(.dsBase).lineLimit(1)
                .foregroundStyle(Color.textPrimary)
                .padding(.horizontal, Space.lg).padding(.vertical, Space.md)
                .frame(minHeight: 40)
        }
        .buttonStyle(.plain)
        .bonfireCard(cornerRadius: Radius.composer)
        .accessibilityHint("填进输入框")
        .fixedSize()
    }

    private func tapKey() {
        if stop {
            if asking { confirmStop = true } else { interrupt() }
        } else if interrupts && !interruptAgreed {
            askInterrupt = true
        } else {
            send()
        }
    }

    private func interrupt() {
        stopped += 1
        board.clear()
        Task {
            if let e = await model.interrupt() { board.fail("没中断成：" + e) }
        }
    }

    private func send(clear: String = "", sendAnyway: Bool = false) {
        board.clear()
        let message = text
        let sentAttachments = outgoing.sent
        let savedFiles = outgoing.files
        let currentMsgID = msgID
        let currentQueued = session.map(TurnFold.queued)?.yours.map(\.1) ?? []
        let deliveryMode = (working && supportsSteer) ? effectiveBusyMode.rawValue : ""

        let bubbleID = model.beginOutgoing(
            message,
            attachments: sentAttachments,
            msgID: currentMsgID,
            queuedTexts: currentQueued
        )
        // What was typed meanwhile stays; the message as dictation rewrote it goes (F26).
        text = Drafts.left(text, after: message)
        lastSent = (message, .now)
        outgoing.files = []
        msgID = UUID().uuidString
        onSendStarted()

        Task {
            await model.performOutgoing(
                id: bubbleID,
                clearDraft: clear,
                sendAnyway: sendAnyway,
                delivery: deliveryMode,
                queuedTexts: { session.map(TurnFold.queued)?.yours.map(\.1) ?? [] },
                agent: { session?.agent ?? "" },
                onSent: {
                    sent += 1
                    // Sent: the keyboard goes unless the user already started typing the next message.
                    if !typed && outgoing.isEmpty { focused = false }
                },
                onRefused: { refusal, msg in
                    restoreDraft(message, files: savedFiles)
                    let unrecognized = refusal.refusal == .dialogOpen && refusal.screenUnrecognized
                    if !refusal.clearable.isEmpty {
                        draft = (refusal.draft, refusal.clearable)
                    } else if unrecognized && !sendAnyway {
                        screenUnrecognized = true
                    }
                    let text = unrecognized ? "没发出去：" + msg : msg
                    board.fail(text + (!refusal.draft.isEmpty && refusal.clearable.isEmpty ? "：「\(refusal.draft)」" : ""))
                    failed += 1
                },
                onFailed: { msg in
                    restoreDraft(message, files: savedFiles)
                    board.fail(msg)
                    failed += 1
                },
                onUnknown: {
                    failed += 1
                }
            )
        }
    }

    private func restoreDraft(_ message: String, files: [OutgoingFile]) {
        lastSent = nil
        if !message.isEmpty {
            text = text.isEmpty ? message : message + "\n" + text
        }
        if !files.isEmpty {
            outgoing.files = files + outgoing.files
        }
    }
}

/// The images a session page shows, in order: what the user sent, what
/// answers name (once fetched), what the agent sent. The viewer swipes
/// through them (docs/ui-polish.md §4, F4).
func pageImages(_ turns: [Turn], session: String) -> [Attachment] {
    var out: [Attachment] = []
    for t in turns {
        out += t.promptAttachments.filter(\.isImage)
        var placed: [(UInt64, Attachment)] = (t.shared + t.interjectionAttachments).filter(\.isImage).map { ($0.seq, $0) }
        for s in t.steps where s.kind == .text {
            for p in namedFiles(s.text) {
                if let a = Files.shared.named(session, path: p), a.isImage { placed.append((s.seqFrom, a)) }
            }
        }
        out += placed.sorted { $0.0 < $1.0 }.map(\.1)
    }
    var seen = Set<String>()
    return out.filter { seen.insert($0.blobID).inserted }
}

/// Conditionally attaches navigation title and toolbar so `TaskPage` / `WorkerSheet`
/// can host `SessionView` with their own 56 pt header chrome (docs/layout.md 14.2).
private struct SessionChromeModifier<T: ToolbarContent>: ViewModifier {
    let enabled: Bool
    let title: String
    @ToolbarContentBuilder let toolbarContent: () -> T

    func body(content: Content) -> some View {
        if enabled {
            content
                .navigationTitle(title)
                .navigationBarTitleDisplayMode(.inline)
                .toolbar { toolbarContent() }
        } else {
            content
        }
    }
}

/// Where a session runs in herdr: "workspace › tab", the tab only when it
/// has a name of its own rather than a number (docs/features.md §2.2).
func place(_ s: SessionSummary) -> String {
    let tab = s.tabName.trimmingCharacters(in: .whitespaces)
    guard !tab.isEmpty, !tab.allSatisfy(\.isNumber), tab != s.workspaceName else { return s.workspaceName }
    return s.workspaceName.isEmpty ? tab : "\(s.workspaceName) › \(tab)"
}
