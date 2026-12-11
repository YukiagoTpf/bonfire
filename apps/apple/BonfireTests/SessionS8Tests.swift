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
