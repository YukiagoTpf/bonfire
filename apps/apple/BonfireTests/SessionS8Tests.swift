import Foundation
import Testing
@testable import Bonfire

/// Regression and unit tests for S8 iOS session page (docs/design-system.md 4.2, 5.3, 6, 7.2):
/// card zone 1/N pager & answered set (S7 rev1/rev2 lessons), Worker protocol TakeOver state,
/// top bar subtitle & team activity, and single-row composer send/stop & delivery rules.
@MainActor
struct SessionS8Tests {
    private func makeSession(
        _ id: String,
        role: SessionRole = .leader,
        state: SessionState = .idle,
        attention: Attention = .quiet,
        project: String = "acme-api",
        parent: String? = nil,
        takenOver: Bool = false,
        hostStatus: Bonfire_V1_HostStatus = .idle,
        busyDefault: String = ""
    ) -> SessionSummary {
        .with {
            $0.ref = .with { $0.machineID = "my-mac"; $0.envID = "native"; $0.sessionID = "claude:\(id)" }
            $0.agent = "claude"
            $0.workspaceName = project
            $0.title = id
            $0.role = role
            $0.state = state
            $0.attention = attention
            $0.takenOver = takenOver
            $0.hostStatus = hostStatus
            $0.busyDefault = busyDefault
            if let parent {
                $0.parent = .with { $0.machineID = "my-mac"; $0.envID = "native"; $0.sessionID = "claude:\(parent)" }
            }
        }
    }

    private func makePermission(id: String, sessionKey: String, cmd: String = "go test ./...") -> Interaction {
        .with {
            $0.id = id
            $0.state = .pending
            $0.session = SessionRef(key: sessionKey)
            $0.permission = .with {
                $0.toolName = "Bash"
                $0.summary = cmd
                $0.input = "{\"command\":\"\(cmd)\"}"
            }
        }
    }

    // MARK: - Card zone pager, activeKey stability, answered set & drafts

    @Test func cardDockPagerKeyedByInteractionIdAndLandsOnNeighborAfterMiddleAnswer() {
        let sessionKey = "my-mac/native/claude:l1"
        let itemA = SessionDockItem.own(makePermission(id: "A", sessionKey: sessionKey, cmd: "cmd-a"))
        let itemX = SessionDockItem.own(makePermission(id: "X", sessionKey: sessionKey, cmd: "cmd-x"))
        let itemB = SessionDockItem.own(makePermission(id: "B", sessionKey: sessionKey, cmd: "cmd-b"))
        let raw = [itemA, itemX, itemB]

        var dock = SessionCardDockState()
        let t0 = Date(timeIntervalSince1970: 1_000)
        dock.reconcile(rawItems: raw, now: t0)
        #expect(dock.activeKey == itemA.key)

        // Page to card 2 (X) and save a per-card draft on both A and X.
        dock.permissionDrafts["A"] = PermissionCardDraft(scope: .session, explaining: true, reason: "draft-a")
        dock.step(1, in: dock.visibleItems(from: raw))
        #expect(dock.activeKey == itemX.key)
        #expect(dock.pageDirection == .next)
        dock.permissionDrafts["X"] = PermissionCardDraft(scope: .once, explaining: true, reason: "draft-x")

        // New card C arrives ahead/behind: activeKey stays put on X.
        let itemC = SessionDockItem.own(makePermission(id: "C", sessionKey: sessionKey, cmd: "cmd-c"))
        dock.reconcile(rawItems: [itemC, itemA, itemX, itemB], now: t0)
        #expect(dock.activeKey == itemX.key)
        #expect(dock.permissionDrafts["A"]?.reason == "draft-a")

        // Answer card X in [A, X, B]: receipt holds, X stays hidden in answeredIds until hub drops it,
        // and finishing the receipt lands on neighbor B (NOT index 0 / A; S7 rev2 #3).
        dock.markAnswered(item: itemX, receiptText: "已允许这一次：cmd-x", rawItems: raw, now: t0)
        #expect(dock.receipt?.resumeKey == itemB.key)
        #expect(dock.answeredIds["X"] == t0)
        #expect(dock.permissionDrafts["X"] == nil)
        #expect(dock.permissionDrafts["A"]?.reason == "draft-a")

        // During quiet hold with no new arrivals, visibleItems is empty and reconcile keeps receipt intact.
        #expect(dock.visibleItems(from: raw).isEmpty)
        dock.reconcile(rawItems: raw, now: t0.addingTimeInterval(0.3))
        #expect(dock.receipt != nil)

        // Receipt finishes: activeKey lands on B, and X stays hidden while hub still reports it.
        dock.finishReceipt(rawItems: raw)
        #expect(dock.receipt == nil)
        #expect(dock.activeKey == itemB.key)
        #expect(dock.visibleItems(from: raw).map(\.key) == [itemA.key, itemB.key])

        // Once hub drops X from raw snapshot, answeredIds prunes X cleanly.
        dock.reconcile(rawItems: [itemA, itemB], now: t0.addingTimeInterval(1.5))
        #expect(dock.answeredIds["X"] == nil)
        #expect(dock.activeKey == itemB.key)
    }

    @Test func cardDockNewArrivalShowsDuringReceiptHoldAndStaleAnswerUnhidesAfter30s() {
        let sessionKey = "my-mac/native/claude:l1"
        let itemA = SessionDockItem.own(makePermission(id: "A", sessionKey: sessionKey, cmd: "cmd-a"))
        let itemNew = SessionDockItem.own(makePermission(id: "NEW", sessionKey: sessionKey, cmd: "cmd-new"))
        let t0 = Date(timeIntervalSince1970: 2_000)

        var dock = SessionCardDockState()
        dock.reconcile(rawItems: [itemA], now: t0)
        dock.markAnswered(item: itemA, receiptText: "已允许这一次：cmd-a", rawItems: [itemA], now: t0)

        // Brand-new card arrives during the 0.9 s receipt hold: visible immediately below receipt (S7 rev1 #8).
        let duringHold = [itemA, itemNew]
        let visible = dock.visibleItems(from: duringHold)
        #expect(visible.map(\.key) == [itemNew.key])
        dock.reconcile(rawItems: duringHold, now: t0.addingTimeInterval(0.2))
        #expect(dock.activeKey == itemNew.key)

        dock.finishReceipt(rawItems: duringHold)
        #expect(dock.activeKey == itemNew.key)

        // If hub still keeps A pending past 30 s, A unhides with slowConfirmIds set (S7 rev2 #5).
        dock.reconcile(rawItems: duringHold, now: t0.addingTimeInterval(31))
        #expect(dock.answeredIds["A"] == nil)
        #expect(dock.isSlowConfirm(itemA))
        #expect(dock.liveItems(from: duringHold).map(\.key) == [itemA.key, itemNew.key])
        // Active card stays on itemNew without jumping under the user.
        #expect(dock.activeKey == itemNew.key)
    }

    @Test func cardDockExternalDisappearanceAdvancesAndAnnounces() {
        let sessionKey = "my-mac/native/claude:l1"
        let itemA = SessionDockItem.own(makePermission(id: "A", sessionKey: sessionKey))
        let itemB = SessionDockItem.own(makePermission(id: "B", sessionKey: sessionKey))

        var dock = SessionCardDockState()
        dock.reconcile(rawItems: [itemA, itemB])
        #expect(dock.activeKey == itemA.key)

        // A is resolved on another device (not locally answered).
        let announcement = dock.reconcile(rawItems: [itemB])
        #expect(dock.activeKey == itemB.key)
        #expect(dock.pageDirection == .next)
        #expect(announcement == "当前卡片已处理，已切到下一件")
    }

    @Test func cardDockBuilderKeepsEscalationMessageWhenWorkerCardNotLoaded() {
        var leader = makeSession("l22", role: .leader, state: .idle, attention: .waitingOnYou, hostStatus: .idle)
        leader.escalation = .with {
            $0.text = "要不要连港股一起支持？"
            $0.interactionID = "i-unloaded"
            $0.atMs = 12345
        }
        var fleet = Fleet()
        fleet.sessions[leader.ref.key] = leader

        let items = SessionCardDockBuilder.items(session: leader, fleet: fleet, hasUserLeaders: true)
        #expect(items.count == 1)
        if case .escalationMessage(_, let text, _, _, _) = items.first {
            #expect(text == "要不要连港股一起支持？")
        } else {
            Issue.record("Expected escalationMessage fallback when escalated interaction is unloaded")
        }
    }

    // MARK: - Worker protocol TakeOver state

    @Test func workerTakeOverStateDrivesReadOnlyAndComposerVisibilityFromTakenOver() {
        let readOnlyWorker = makeSession(
            "w1", role: .worker, state: .working, attention: .team,
            parent: "l22", takenOver: false, hostStatus: .working
        )
        #expect(WorkerTakeOverRules.isReadOnly(readOnlyWorker))
        #expect(!WorkerTakeOverRules.showsComposer(readOnlyWorker))
        #expect(WorkerTakeOverRules.canOfferTakeOver(session: readOnlyWorker, canSteer: true, canWrite: true))
        #expect(!WorkerTakeOverRules.canOfferTakeOver(session: readOnlyWorker, canSteer: false, canWrite: true))
        #expect(!WorkerTakeOverRules.canOfferTakeOver(session: readOnlyWorker, canSteer: true, canWrite: false))
        #expect(WorkerTakeOverRules.statusText(session: readOnlyWorker, leaderTitle: "#22 日股题型") == "#22 日股题型 的 Worker · 只读")

        // Ended worker cannot be taken over.
        let endedWorker = makeSession(
            "w2", role: .worker, state: .offline, attention: .archived,
            parent: "l22", takenOver: false, hostStatus: .notRunning
        )
        #expect(!WorkerTakeOverRules.canOfferTakeOver(session: endedWorker, canSteer: true, canWrite: true))

        // After protocol TakeOver updates SessionSummary.takenOver == true:
        // read-only clears, composer appears, status becomes 已接管, and TakeOver button hides.
        var takenOverWorker = readOnlyWorker
        takenOverWorker.takenOver = true
        #expect(!WorkerTakeOverRules.isReadOnly(takenOverWorker))
        #expect(WorkerTakeOverRules.showsComposer(takenOverWorker))
        #expect(!WorkerTakeOverRules.canOfferTakeOver(session: takenOverWorker, canSteer: true, canWrite: true))
        #expect(WorkerTakeOverRules.statusText(session: takenOverWorker, leaderTitle: "#22 日股题型") == "#22 日股题型 的 Worker · 已接管")
    }

    // MARK: - Top bar subtitle & Team activity

    @Test func topBarHeaderSubtitleFormatsProjectRoleAndOfflineOrActiveState() {
        var fleet = Fleet()
        fleet.machines["my-mac"] = .with { $0.machineID = "my-mac"; $0.name = "my-mac"; $0.online = true }
        let leaderWorking = makeSession("l1", role: .leader, state: .working, attention: .running, hostStatus: .working)

        let workingSub = SessionHeaderSubtitle.build(
            session: leaderWorking,
            fleet: fleet,
            projectName: "acme-api",
            pendingCards: 0
        )
        #expect(workingSub.contextLine == "acme-api · Leader")
        #expect(workingSub.stateMark == .working)
        #expect(workingSub.stateText == "工作中")

        // Idle leader omits redundant state label.
        let leaderIdle = makeSession("l2", role: .leader, state: .idle, attention: .quiet, hostStatus: .idle)
        let idleSub = SessionHeaderSubtitle.build(
            session: leaderIdle,
            fleet: fleet,
            projectName: "acme-api",
            pendingCards: 0
        )
        #expect(idleSub.contextLine == "acme-api · Leader")
        #expect(idleSub.stateMark == .idle)
        #expect(idleSub.stateText == nil)

        // Offline machine surfaces compact offline indicator.
        fleet.machines["my-mac"]?.online = false
        let offlineSub = SessionHeaderSubtitle.build(
            session: leaderWorking,
            fleet: fleet,
            projectName: "acme-api",
            pendingCards: 0
        )
        #expect(offlineSub.stateMark == .offline)
        #expect(offlineSub.stateText == "离线")
    }

    @Test func teamActivityBuilderOrdersNewestFirstAcrossWorkersAndPendingCards() {
        let now: Int64 = 1_000_000_000
        let leaderS = makeSession("l22", role: .leader, state: .idle, attention: .waitingOnYou, hostStatus: .idle)
        var w1S = makeSession("w1", role: .worker, state: .working, attention: .team, parent: "l22", hostStatus: .working)
        w1S.updatedAtMs = now - 120_000
        w1S.brief = .with { $0.goal = "写解析器"; $0.now = "正在写 parser/jp.go" }

        var w4S = makeSession("w4", role: .worker, state: .needsYou, attention: .team, parent: "l22", hostStatus: .idle)
        w4S.updatedAtMs = now - 30_000
        w4S.brief = .with { $0.goal = "查兼容" }

        var fleet = Fleet()
        for s in [leaderS, w1S, w4S] { fleet.sessions[s.ref.key] = s }
        var perm = makePermission(id: "i-w4", sessionKey: w4S.ref.key, cmd: "docker build .")
        perm.createdAtMs = now - 20_000
        fleet.interactions[perm.id] = perm

        let parent = HubSession(hubId: "demo", session: leaderS, machine: "my-mac")
        let summary = SessionChildren.summarize(
            parent: parent,
            allSessions: [parent, HubSession(hubId: "demo", session: w1S), HubSession(hubId: "demo", session: w4S)],
            fleet: fleet
        )!
        let entries = TeamActivityBuilder.build(
            parent: parent,
            children: summary.waiting + summary.active + summary.unseen + summary.finished,
            fleet: fleet,
            now: now
        )
        #expect(entries.count >= 2)
        #expect(entries.first?.actor == "查兼容")
        #expect(entries.first?.action == "请求批准")
        #expect(entries.first?.target == "docker build .")
        #expect(entries.first?.isMono == true)
        #expect(entries.first?.tone == .needs)
    }

    // MARK: - Composer send/stop & hearth filament & delivery

    @Test func composerSendStopSwapAndHearthFilamentPriority() {
        // Working + empty + canInterrupt -> stop
        #expect(SessionComposerRules.primaryAction(working: true, canInterrupt: true, hasText: false, hasAttachments: false) == .stop)
        #expect(!SessionComposerRules.showsSecondaryStop(working: true, canInterrupt: true, hasText: false, hasAttachments: false))

        // Working + typed text -> send primary + ghost stop secondary
        #expect(SessionComposerRules.primaryAction(working: true, canInterrupt: true, hasText: true, hasAttachments: false) == .send)
        #expect(SessionComposerRules.showsSecondaryStop(working: true, canInterrupt: true, hasText: true, hasAttachments: false))

        // Working + attachments -> send primary + ghost stop secondary
        #expect(SessionComposerRules.primaryAction(working: true, canInterrupt: true, hasText: false, hasAttachments: true) == .send)
        #expect(SessionComposerRules.showsSecondaryStop(working: true, canInterrupt: true, hasText: false, hasAttachments: true))

        // Working without interrupt cap -> send only
        #expect(SessionComposerRules.primaryAction(working: true, canInterrupt: false, hasText: false, hasAttachments: false) == .send)
        #expect(!SessionComposerRules.showsSecondaryStop(working: true, canInterrupt: false, hasText: true, hasAttachments: false))

        // Idle -> send
        #expect(SessionComposerRules.primaryAction(working: false, canInterrupt: true, hasText: false, hasAttachments: false) == .send)

        // Hearth filament: needs > working > idle
        #expect(SessionComposerRules.filamentState(working: true, needsUser: true) == .needs)
        #expect(SessionComposerRules.filamentState(working: false, needsUser: true) == .needs)
        #expect(SessionComposerRules.filamentState(working: true, needsUser: false) == .working)
        #expect(SessionComposerRules.filamentState(working: false, needsUser: false) == .idle)
    }

    @Test func sessionModelSendForwardsBusyDeliveryModeToProtocol() async {
        let model = SessionModel(
            link: HubLink(url: "https://hub.example.com", token: "t", deviceId: "dev-1"),
            key: "my-mac/native/claude:l1"
        )
        var captured: Bonfire_V1_SendMessage?
        model.sendTransport = { (req: Bonfire_V1_SendMessage) in
            captured = req
            return Envelope.with {
                $0.sendResult = .with { $0.delivery = .yes }
            }
        }
        let outcome = await model.send("插一句", msgID: "m-1", delivery: ComposerBusyMode.steer.rawValue)
        #expect(outcome == .sent)
        #expect(captured?.delivery == "steer")
        #expect(captured?.text == "插一句")
    }

    @Test func paneUnverifiedDisablesComposerTerminalToolbarRetryAndRewind() {
        let unverified = SessionSummary.with {
            $0.ref = SessionRef.with { $0.machineID = "m1"; $0.envID = "native"; $0.sessionID = "codex:1" }
            $0.hostStatus = .paneUnverified
            $0.state = .idle
        }
        #expect(SessionComposerRules.isPaneUnverified(unverified))
        #expect(SessionComposerRules.bottomBarKind(session: unverified, isReadOnlyWorker: false) == .paneUnverifiedWarning)
        #expect(SessionComposerRules.bottomBarKind(session: unverified, isReadOnlyWorker: true) == .paneUnverifiedWarning)
        #expect(!SessionComposerRules.canShowComposer(session: unverified, isReadOnlyWorker: false))
        #expect(SessionComposerRules.canShowCardDock(session: unverified))
        #expect(!SessionComposerRules.isRunningForToolbar(unverified))
        #expect(!SessionComposerRules.canOpenTerminal(session: unverified, caps: .all))
        #expect(!SessionComposerRules.canRetry(session: unverified, caps: .all, state: .idle, canWrite: true))
        #expect(!SessionComposerRules.canRewind(session: unverified, actions: ["rewind", "rewind.code"], state: .idle, canWrite: true))

        // Refusal text keeps the F14 Codex thread-id restart guidance.
        let refusal = Bonfire_V1_SendRefusal.with { $0.refusal = .paneUnverified }
        #expect(refusalText(refusal) == SessionComposerRules.paneUnverifiedWarning)

        // Contrast: a verified active session allows composer, terminal, toolbar running items, retry, and rewind.
        var active = unverified
        active.hostStatus = .idle
        #expect(!SessionComposerRules.isPaneUnverified(active))
        #expect(SessionComposerRules.bottomBarKind(session: active, isReadOnlyWorker: false) == .composer)
        #expect(SessionComposerRules.canShowComposer(session: active, isReadOnlyWorker: false))
        #expect(SessionComposerRules.isRunningForToolbar(active))
        #expect(SessionComposerRules.canOpenTerminal(session: active, caps: .all))
        #expect(SessionComposerRules.canRetry(session: active, caps: .all, state: .idle, canWrite: true))
        #expect(SessionComposerRules.canRewind(session: active, actions: ["rewind"], state: .idle, canWrite: true))
    }

    private func makeInteraction(_ id: String, sessionKey: String = "my-mac/native/claude:l1") -> Interaction {
        makePermission(id: id, sessionKey: sessionKey)
    }

    /// Deterministic manual sleeper for controller timer tests (T1: zero wall-clock races on slow CI).
    @MainActor
    private final class ManualSleeper {
        private var pending: [(id: UUID, duration: Duration, continuation: CheckedContinuation<Void, Never>)] = []

        func sleep(_ duration: Duration) async {
            let id = UUID()
            await withTaskCancellationHandler {
                await withCheckedContinuation { (cont: CheckedContinuation<Void, Never>) in
                    if Task.isCancelled {
                        cont.resume()
                    } else {
                        pending.append((id: id, duration: duration, continuation: cont))
                    }
                }
            } onCancel: {
                Task { @MainActor in
                    if let idx = self.pending.firstIndex(where: { $0.id == id }) {
                        let entry = self.pending.remove(at: idx)
                        entry.continuation.resume()
                    }
                }
            }
        }

        /// Yields until a sleeper with `matching` duration is registered, then resumes it and lets its task run.
        func fire(duration: Duration) async {
            for _ in 0..<20 {
                if let idx = pending.firstIndex(where: { $0.duration == duration }) {
                    let entry = pending.remove(at: idx)
                    entry.continuation.resume()
                    await Task.yield()
                    await Task.yield()
                    return
                }
                await Task.yield()
            }
        }

        func hasPending(duration: Duration) -> Bool {
            pending.contains { $0.duration == duration }
        }
    }

    // MARK: - Review fixes (V2, R1, R2, R3, R4, R5, R8, R9, N2, N3, T1)

    @Test func staleCheckTimerReadsLatestItemsAndDoesNotPullUserFromNewCard() async {
        var now = Date(timeIntervalSince1970: 5_000)
        var announcements: [String] = []
        let sleeper = ManualSleeper()
        let holdDuration: Duration = .milliseconds(900)
        let staleDuration: Duration = .seconds(5)
        let controller = SessionCardDockController(
            receiptHoldDuration: holdDuration,
            staleCheckInterval: staleDuration,
            nowProvider: { now },
            sleep: { await sleeper.sleep($0) },
            onAnnounce: { announcements.append($0) }
        )
        defer { controller.cancelTasks() }

        let a = SessionDockItem.own(makeInteraction("a"))
        let b = SessionDockItem.own(makeInteraction("b"))

        // Start with only A, answer A (starts stale-check timer while only [A] exists).
        controller.updateRawItems([a], agent: "claude")
        controller.startReceiptHold(for: a, receiptText: "已允许这一次")

        // Finish receipt hold deterministically; A stays hidden in answeredIds.
        await sleeper.fire(duration: holdDuration)
        #expect(controller.state.receipt == nil)
        #expect(controller.state.answeredIds["a"] != nil)

        // Card B arrives AFTER the stale-check timer started; user reads B.
        controller.updateRawItems([a, b], agent: "claude")
        #expect(controller.state.activeKey == b.key)
        announcements.removeAll()

        // Fire the 5 s stale-check timer twice: must see live [a, b], not stale [a].
        await sleeper.fire(duration: staleDuration)
        await sleeper.fire(duration: staleDuration)
        #expect(controller.state.activeKey == b.key)
        #expect(!announcements.contains(where: { $0.contains("当前卡片已处理") }))

        // Advance clock past 30 s and fire the stale-check timer: unhides A with slowConfirm, keeps user on B.
        now = now.addingTimeInterval(SessionCardDockState.staleAnswerTimeout + 2)
        await sleeper.fire(duration: staleDuration)
        #expect(controller.state.answeredIds["a"] == nil)
        #expect(controller.state.isSlowConfirm(a))
        #expect(controller.state.activeKey == b.key)
    }

    @Test func receiptHoldTimerReadsLatestItemsForNewArrivalsAndSingleCardDrop() async {
        var announcements: [String] = []
        let sleeper1 = ManualSleeper()
        let holdDuration: Duration = .milliseconds(900)
        let controller = SessionCardDockController(
            receiptHoldDuration: holdDuration,
            staleCheckInterval: .seconds(5),
            sleep: { await sleeper1.sleep($0) },
            onAnnounce: { announcements.append($0) }
        )
        defer { controller.cancelTasks() }

        // Scenario 1: [A, X, B], answer X; C arrives during hold; timer must keep user on C (not jump to B).
        let a = SessionDockItem.own(makeInteraction("a"))
        let x = SessionDockItem.own(makeInteraction("x"))
        let b = SessionDockItem.own(makeInteraction("b"))
        let c = SessionDockItem.own(makeInteraction("c"))
        controller.updateRawItems([a, x, b], agent: "claude")
        controller.state.step(1, in: [a, x, b])
        #expect(controller.state.activeKey == x.key)
        controller.startReceiptHold(for: x, receiptText: "已允许这一次")

        controller.updateRawItems([a, x, b, c], agent: "claude")
        #expect(controller.state.activeKey == c.key)
        await sleeper1.fire(duration: holdDuration)
        #expect(controller.state.receipt == nil)
        #expect(controller.state.activeKey == c.key)

        // Scenario 2: single card [X], answer X, hub drops X during hold; timer must clear activeKey
        // so next arrival Y does not falsely announce "当前卡片已处理".
        let sleeper2 = ManualSleeper()
        let single = SessionCardDockController(
            receiptHoldDuration: holdDuration,
            staleCheckInterval: .seconds(5),
            sleep: { await sleeper2.sleep($0) },
            onAnnounce: { announcements.append($0) }
        )
        defer { single.cancelTasks() }
        announcements.removeAll()

        single.updateRawItems([x], agent: "claude")
        single.startReceiptHold(for: x, receiptText: "已允许这一次")
        single.updateRawItems([], agent: "claude")
        await sleeper2.fire(duration: holdDuration)
        #expect(single.state.activeKey == nil)

        announcements.removeAll()
        let y = SessionDockItem.own(makeInteraction("y"))
        single.updateRawItems([y], agent: "claude")
        #expect(single.state.activeKey == y.key)
        #expect(!announcements.contains(where: { $0.contains("当前卡片已处理") }))
    }

    @Test func cancelTasksFinishesStrandedReceiptAndRestartsStaleCheckOnReturn() async {
        var now = Date(timeIntervalSince1970: 8_000)
        let sleeper = ManualSleeper()
        let controller = SessionCardDockController(
            receiptHoldDuration: .milliseconds(900),
            staleCheckInterval: .seconds(5),
            nowProvider: { now },
            sleep: { await sleeper.sleep($0) }
        )
        defer { controller.cancelTasks() }

        let a = SessionDockItem.own(makeInteraction("a"))
        let b = SessionDockItem.own(makeInteraction("b"))
        controller.updateRawItems([a, b], agent: "claude")
        controller.startReceiptHold(for: a, receiptText: "已允许这一次")
        #expect(controller.state.receipt != nil)
        #expect(controller.state.visibleItems(from: [a, b]).isEmpty)

        // Leaving mid-receipt (e.g. tapping 「去 Worker 里看」) cancels tasks and settles the receipt immediately.
        controller.cancelTasks()
        #expect(controller.state.receipt == nil)
        #expect(controller.state.activeKey == b.key)
        #expect(controller.state.visibleItems(from: [a, b]).map(\.key) == [b.key])

        // Returning to the session resumes reconciling and restarts the stale-check loop for still-pending A.
        controller.updateRawItems([a, b], agent: "claude")
        now = now.addingTimeInterval(SessionCardDockState.staleAnswerTimeout + 1)
        await sleeper.fire(duration: .seconds(5))
        #expect(controller.state.isSlowConfirm(a))
        #expect(controller.state.activeKey == b.key)
    }

    @Test func permissionDisplayModelExpandsLongCommandAndShowsDistinctInput() {
        let eightLines = (1...8).map { "echo line \($0)" }.joined(separator: "\n")
        let longReq = Bonfire_V1_PermissionRequest.with {
            $0.toolName = "Bash"
            $0.summary = eightLines
            $0.input = eightLines
        }
        let longDisplay = PermissionDisplayModel.build(from: longReq)
        #expect(longDisplay.isSubjectLong)
        #expect(longDisplay.subject == eightLines)
        #expect(longDisplay.extraInput == nil)

        // ACP / headless card where summary is brief prose and input holds the real command/args.
        let acpReq = Bonfire_V1_PermissionRequest.with {
            $0.toolName = "Bash"
            $0.summary = "Run the tests"
            $0.input = "pytest -q tests/auth"
        }
        let acpDisplay = PermissionDisplayModel.build(from: acpReq)
        #expect(!acpDisplay.isSubjectLong)
        #expect(acpDisplay.subject == "Run the tests")
        #expect(acpDisplay.extraInput == "pytest -q tests/auth")
    }

    @Test func herdrWithoutAgentCapsDoesNotOfferSteerBusyMode() {
        var fleet = Fleet()
        let ref = SessionRef.with { $0.machineID = "m1"; $0.envID = "native"; $0.sessionID = "claude:1" }
        var herdrEnv = Bonfire_V1_Env.with {
            $0.machineID = "m1"
            $0.envID = "native"
            $0.hostKind = "herdr"
            $0.agents = [.with {
                $0.kind = "claude"
                $0.actions = ["queue.send_now", "queue.withdraw"]
            }]
        }
        fleet.envs["m1/native"] = herdrEnv
        let session = SessionSummary.with {
            $0.ref = ref
            $0.agent = "claude"
            $0.busyDefault = "steer"
        }
        #expect(!ComposerBusyMode.supportsSteer(session: session, fleet: fleet))
        #expect(!ComposerBusyMode.supportsBoth(session: session, fleet: fleet))
        #expect(ComposerBusyMode.defaultMode(for: session, fleet: fleet) == .afterTurn)

        // Runtime env explicitly advertising AgentCaps steer + queueAfterTurn enables both.
        herdrEnv.agents = [.with {
            $0.kind = "claude"
            $0.caps = .with {
                $0.steer = true
                $0.queueAfterTurn = true
            }
        }]
        fleet.envs["m1/native"] = herdrEnv
        #expect(ComposerBusyMode.supportsSteer(session: session, fleet: fleet))
        #expect(ComposerBusyMode.supportsBoth(session: session, fleet: fleet))
        #expect(ComposerBusyMode.defaultMode(for: session, fleet: fleet) == .steer)
    }

    @Test func dockFocusTargetSelectsCardOrWorktreeInMultiCardDock() {
        let controller = SessionCardDockController()
        let worker = SessionSummary.with {
            $0.ref = SessionRef.with { $0.machineID = "m1"; $0.envID = "native"; $0.sessionID = "w1" }
            $0.role = .worker
        }
        let ownItem = SessionDockItem.own(makeInteraction("ix-own"))
        let workerItem = SessionDockItem.worker(worker: worker, interaction: makeInteraction("ix-worker"))
        let wtItem = SessionDockItem.worktree(sessionKey: "m1/native/claude:l1", worktree: .with { $0.branch = "feat" })
        controller.updateRawItems([ownItem, workerItem, wtItem], agent: "claude")
        #expect(controller.state.activeKey == ownItem.key)

        #expect(controller.focus(target: .card(id: "ix-worker")))
        #expect(controller.state.activeKey == workerItem.key)

        #expect(controller.focus(target: .worktreeAsk))
        #expect(controller.state.activeKey == wtItem.key)
    }

    @Test func secretDialogDraftNeverPersistsAndFailureSurvivesPaging() {
        var state = SessionCardDockState()
        let a = SessionDockItem.own(makeInteraction("a"))
        let b = SessionDockItem.own(makeInteraction("b"))
        state.reconcile(rawItems: [a, b])

        // R8: secret dialog text must never be persisted into dialogDrafts.
        state.setDialogDraft("top-secret", for: "a", secret: true)
        #expect(state.dialogDrafts["a"] == nil)
        state.setDialogDraft("plain-reply", for: "b", secret: false)
        #expect(state.dialogDrafts["b"] == "plain-reply")

        // R9: paging locks while sending; failure survives paging away and back.
        state.sendingIds.insert("a")
        state.step(1, in: [a, b])
        #expect(state.activeKey == a.key)
        state.sendingIds.remove("a")

        let err = CardAnswerFailure(message: "没发出去", offerTerminal: false)
        state.cardFailures["a"] = err
        state.step(1, in: [a, b])
        #expect(state.activeKey == b.key)
        state.step(-1, in: [a, b])
        #expect(state.activeKey == a.key)
        #expect(state.cardFailures["a"] == err)

        // Hub removing card a prunes its failure automatically.
        state.reconcile(rawItems: [b])
        #expect(state.cardFailures["a"] == nil)
    }

    @Test func headerSubtitleSplitsProjectAndRoleSoRoleNeverTruncates() {
        var fleet = Fleet()
        fleet.machines["m1"] = .with { $0.machineID = "m1"; $0.name = "my-mac"; $0.online = true }
        let leader = SessionSummary.with {
            $0.ref = SessionRef.with { $0.machineID = "m1"; $0.envID = "native"; $0.sessionID = "l1" }
            $0.role = .leader
            $0.state = .working
        }
        let sub = SessionHeaderSubtitle.build(session: leader, fleet: fleet, projectName: "quiz-plugin", pendingCards: 0)
        #expect(sub.projectPart == "quiz-plugin")
        #expect(sub.rolePart == "Leader")
        #expect(sub.contextLine == "quiz-plugin · Leader")
        #expect(sub.stateText == "工作中")
    }

    @Test func cardZoneViewsContainNoProminentSolidButtons() throws {
        let uiDir = URL(fileURLWithPath: #filePath)
            .deletingLastPathComponent()
            .deletingLastPathComponent()
            .appendingPathComponent("Bonfire/UI")
        for file in ["InteractionPanel.swift", "WorktreeCardView.swift", "SessionCardDockView.swift"] {
            let source = try String(contentsOf: uiDir.appendingPathComponent(file), encoding: .utf8)
            #expect(!source.contains(".borderedProminent"), "\(file) must use light buttons only")
            #expect(!source.contains(".glassProminent"), "\(file) must use light buttons only")
            #expect(!source.contains("answerStyle(primary: true)"), "\(file) must use light buttons only")
        }
    }
}
