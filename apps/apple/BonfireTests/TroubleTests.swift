import Foundation
import Testing
import UserNotifications
@testable import Bonfire

struct TroubleTests {
    private let min: Int64 = 60_000

    private func makeSession(
        _ id: String,
        role: SessionRole = .unspecified,
        state: SessionState = .idle,
        hostStatus: Bonfire_V1_HostStatus = .idle,
        attention: Attention = .quiet,
        project: String = "bonfire",
        parent: String? = nil,
        takenOver: Bool = false,
        canStart: Bool = true,
        trouble: Bonfire_V1_SessionTrouble? = nil
    ) -> SessionSummary {
        .with {
            $0.ref = .with { $0.machineID = "m1"; $0.envID = "native"; $0.sessionID = id }
            $0.state = state
            $0.hostStatus = hostStatus
            $0.role = role
            $0.attention = attention
            $0.workspaceName = project
            $0.updatedAtMs = 1_000
            $0.takenOver = takenOver
            if let parent {
                $0.parent = .with { $0.machineID = "m1"; $0.envID = "native"; $0.sessionID = parent }
            }
            if let trouble {
                $0.trouble = trouble
            }
        }
    }

    private func item(_ s: SessionSummary, canStart: Bool = true) -> HubSession {
        HubSession(hubId: "hub-1", session: s, machine: "my-mac", canStart: canStart)
    }

    @Test func interruptedTaskStateHasWarningLabelRankFirstAndIsActive() {
        #expect(taskStateLabel(.interrupted) == "中断")
        #expect(!isTaskFinished(.interrupted))
        #expect(taskStateRank(.interrupted) < taskStateRank(.waiting))

        let waitTask = HubTask.with { $0.id = "t-wait"; $0.state = .waiting; $0.updatedAtMs = 300 }
        let intTask = HubTask.with { $0.id = "t-int"; $0.state = .interrupted; $0.updatedAtMs = 100 }
        let workTask = HubTask.with { $0.id = "t-work"; $0.state = .working; $0.updatedAtMs = 200 }
        let doneTask = HubTask.with { $0.id = "t-done"; $0.state = .done; $0.updatedAtMs = 400 }

        let split = LedgerTaskGroups.split([waitTask, workTask, doneTask, intTask])
        #expect(split.active.map(\.id) == ["t-int", "t-wait", "t-work"])
        #expect(split.finished.map(\.id) == ["t-done"])
    }

    @Test func stallAndInterruptedCopyFormattingMatchesSpec() {
        let now: Int64 = 100 * min
        #expect(stallProgressText(sinceMs: now - 12 * min, now: now) == "12 分钟没有进展")
        #expect(stallProgressText(sinceMs: now - 65 * min, now: now) == "1 小时 5 分钟没有进展")
        #expect(stallProgressText(sinceMs: now - 60 * min, now: now) == "1 小时没有进展")
        #expect(stallProgressText(sinceMs: now - 20_000, now: now) == "不到 1 分钟没有进展")
        #expect(stallParentToldLine(sinceMs: now - 12 * min, now: now) == "12 分钟没有进展 · 已告诉 Leader")
        #expect(troubleInterruptedLine(sinceMs: now - 5 * min, now: now) == "工作中中断了 · 5 分钟前")
        #expect(troubleBatchTitle(count: 3) == "3 个会话中断了，可能是 herdr 重启")
    }

    @Test func troublePushDressesSubtitleKeepsBodyAndHasNoActionButtons() {
        let stalledContent = UNMutableNotificationContent()
        stalledContent.body = "12 分钟没有进展"
        let stalledData: [String: String] = [
            "kind": "trouble",
            "trouble_kind": "stalled",
            "machine": "my-mac",
            "session": "m1/native/s1",
            "hub": "hub-1",
        ]
        PushContent.dress(stalledContent, stalledData)
        #expect(stalledContent.subtitle == "卡住了 · my-mac")
        #expect(stalledContent.body == "12 分钟没有进展")
        #expect(PushContent.options(stalledData).isEmpty)
        #expect(PushContent.cardCategory(stalledData) == nil)

        let batchContent = UNMutableNotificationContent()
        let batchData: [String: String] = [
            "kind": "trouble",
            "trouble_kind": "interrupted",
            "machine": "my-mac",
            "batch_size": "3",
            "batch_id": "b1",
            "text": "3 个会话中断了，可能是 herdr 重启",
            "session": "m1/native/s2",
            "hub": "hub-1",
        ]
        PushContent.dress(batchContent, batchData)
        #expect(batchContent.subtitle == "中断了 · my-mac")
        #expect(batchContent.body == "3 个会话中断了，可能是 herdr 重启")
        #expect(PushContent.options(batchData).isEmpty)
        #expect(PushContent.cardCategory(batchData) == nil)

        #expect(!PushContent.shouldTidyTrouble(
            batchData,
            knownSessions: ["m1/native/s2"],
            troubleSessions: ["m1/native/s2"],
            activeBatches: ["b1"]
        ))
        #expect(PushContent.shouldTidyTrouble(
            batchData,
            knownSessions: ["m1/native/s2"],
            troubleSessions: [],
            activeBatches: []
        ))
    }

    @Test func interruptedNonWorkerSessionsStayWaitableAndInNeedYouEvenWhenNotRunning() {
        let soloInterrupted = item(makeSession(
            "s-solo",
            role: .unspecified,
            state: .offline,
            hostStatus: .notRunning,
            attention: .waitingOnYou,
            trouble: .with { $0.kind = .interrupted; $0.sinceMs = 5_000 }
        ))
        let leaderInterrupted = item(makeSession(
            "s-leader",
            role: .leader,
            state: .offline,
            hostStatus: .notRunning,
            attention: .waitingOnYou,
            trouble: .with { $0.kind = .interrupted; $0.sinceMs = 6_000 }
        ))

        let soloSec = HomeSections([soloInterrupted])
        #expect(soloSec.waiting.map(\.session.ref.sessionID) == ["s-solo"])

        let leaderSec = HomeSections([leaderInterrupted])
        #expect(leaderSec.leaders.flatMap(\.leaders).map(\.session.ref.sessionID) == ["s-leader"])

        let home = HHome([soloInterrupted, leaderInterrupted])
        #expect(home.asking == 2)
        #expect(Set(home.needYou.map(\.session.session.ref.sessionID)) == ["s-solo", "s-leader"])
    }

    @Test func parentToldTroubleDoesNotAskUser() {
        let stalledWorker = item(makeSession(
            "w-stalled",
            role: .worker,
            state: .working,
            hostStatus: .working,
            attention: .waitingOnYou,
            parent: "l1",
            trouble: .with {
                $0.kind = .stalled
                $0.sinceMs = 1_000
                $0.parentTold = true
            }
        ))
        let interruptedWorker = item(makeSession(
            "w-int",
            role: .worker,
            state: .offline,
            hostStatus: .notRunning,
            attention: .waitingOnYou,
            parent: "l1",
            trouble: .with {
                $0.kind = .interrupted
                $0.sinceMs = 2_000
                $0.parentTold = true
            }
        ))

        #expect(!stalledWorker.waitsOnYou)
        #expect(!interruptedWorker.waitsOnYou)
        #expect(!asksUser(stalledWorker))
        #expect(!asksUser(interruptedWorker))

        let home = HHome([stalledWorker, interruptedWorker])
        #expect(home.needYou.isEmpty)
        #expect(home.asking == 0)
    }

    @Test func troubleSpecActionsRespectRolesTasksRuntimeAndHubCapability() {
        let now: Int64 = 100 * min

        // Stalled user's on herdr with nudgedAtMs: 打断并继续, 结束, 看终端 + auto-nudge note.
        let stalled = item(makeSession(
            "s-stalled",
            state: .working,
            hostStatus: .working,
            attention: .waitingOnYou,
            trouble: .with {
                $0.kind = .stalled
                $0.sinceMs = now - 65 * min
                $0.nudgedAtMs = now - 53 * min
            }
        ))
        let specStalled = TroubleSpec.build(
            for: stalled, caps: .all, tasks: [:], hasTroubleCap: true, isOwner: true, inSession: false, now: now
        )
        #expect(specStalled?.headline == "1 小时 5 分钟没有进展")
        #expect(specStalled?.quietNote == "已自动打断并继续过一次")
        #expect(specStalled?.actions == [.nudge, .end, .terminal(opensSession: false)])
        #expect(specStalled?.actions.last?.label == "看终端")

        // Runtime session opens session on row, omits terminal button when already in session.
        var runtimeCaps = EnvCaps.all
        runtimeCaps.herdr = false
        runtimeCaps.terminal = false
        let specRuntimeRow = TroubleSpec.build(
            for: stalled, caps: runtimeCaps, tasks: [:], hasTroubleCap: true, isOwner: true, inSession: false, now: now
        )
        #expect(specRuntimeRow?.actions == [.nudge, .end, .terminal(opensSession: true)])
        #expect(specRuntimeRow?.actions.last?.label == "打开会话")
        let specRuntimeInSession = TroubleSpec.build(
            for: stalled, caps: runtimeCaps, tasks: [:], hasTroubleCap: true, isOwner: true, inSession: true, now: now
        )
        #expect(specRuntimeInSession?.actions == [.nudge, .end])

        // Capability missing: hide new trouble buttons (打断并继续, 知道了, 标为完成, 放弃).
        let specNoCap = TroubleSpec.build(
            for: stalled, caps: .all, tasks: [:], hasTroubleCap: false, isOwner: true, inSession: false, now: now
        )
        #expect(specNoCap?.actions == [.end, .terminal(opensSession: false)])

        // Stalled before user escalation (`attention == .running`) returns nil.
        let keeperNudged = item(makeSession(
            "s-keeper-wait",
            role: .keeper,
            state: .working,
            hostStatus: .working,
            attention: .running,
            trouble: .with { $0.kind = .stalled; $0.sinceMs = now - 12 * min; $0.nudgedAtMs = now }
        ))
        #expect(TroubleSpec.build(
            for: keeperNudged, caps: .all, tasks: [:], hasTroubleCap: true, isOwner: true, inSession: false, now: now
        ) == nil)

        // Interrupted solo session: 恢复会话, 知道了.
        let interruptedSolo = item(makeSession(
            "s-int",
            state: .offline,
            hostStatus: .notRunning,
            attention: .waitingOnYou,
            trouble: .with { $0.kind = .interrupted; $0.sinceMs = now - 5 * min }
        ))
        let specSolo = TroubleSpec.build(
            for: interruptedSolo, caps: .all, tasks: [:], hasTroubleCap: true, isOwner: true, inSession: false, now: now
        )
        #expect(specSolo?.headline == "工作中中断了 · 5 分钟前")
        #expect(specSolo?.actions == [.resume, .acknowledge])
        let specSoloNoCap = TroubleSpec.build(
            for: interruptedSolo, caps: .all, tasks: [:], hasTroubleCap: false, isOwner: true, inSession: false, now: now
        )
        #expect(specSoloNoCap?.actions == [.resume])

        // Interrupted Leader with .interrupted task: 恢复会话, 标为完成, 放弃 ("放弃这个任务？").
        let leader = item(makeSession(
            "l-int",
            role: .leader,
            state: .offline,
            hostStatus: .notRunning,
            attention: .waitingOnYou,
            trouble: .with { $0.kind = .interrupted; $0.sinceMs = now - 10 * min }
        ))
        let task = HubTask.with {
            $0.id = "t1"
            $0.state = .interrupted
            $0.leaderSessionID = leader.session.ref.key
            $0.updatedAtMs = now - 10 * min
        }
        let specLeader = TroubleSpec.build(
            for: leader, caps: .all, tasks: ["t1": task], hasTroubleCap: true, isOwner: true, inSession: false, now: now
        )
        #expect(specLeader?.actions == [.resume, .markDone, .abandon])
        #expect(TroubleActionKind.abandon.confirmationTitle == "放弃这个任务？")
        let specLeaderNoCap = TroubleSpec.build(
            for: leader, caps: .all, tasks: ["t1": task], hasTroubleCap: false, isOwner: true, inSession: false, now: now
        )
        #expect(specLeaderNoCap?.actions == [.resume])
    }

    @Test func batchInterruptedSessionsGroupIntoOneNoticeWithSessionList() {
        let now: Int64 = 100 * min
        let b1 = item(makeSession(
            "b1", state: .offline, hostStatus: .notRunning, attention: .waitingOnYou,
            trouble: .with { $0.kind = .interrupted; $0.sinceMs = now - 3 * min; $0.batchID = "restart-1"; $0.batchSize = 3 }
        ))
        let b2 = item(makeSession(
            "b2", state: .offline, hostStatus: .notRunning, attention: .waitingOnYou,
            trouble: .with { $0.kind = .interrupted; $0.sinceMs = now - 3 * min; $0.batchID = "restart-1"; $0.batchSize = 3 }
        ))
        let single = item(makeSession(
            "s-stalled", state: .working, hostStatus: .working, attention: .waitingOnYou,
            trouble: .with { $0.kind = .stalled; $0.sinceMs = now - 15 * min }
        ))

        let home = HHome([b1, single, b2])
        let entries = home.needYouEntries
        #expect(entries.count == 2)
        guard case .batch(let batch) = entries.first else {
            Issue.record("expected grouped batch first")
            return
        }
        // Uses actually listed member count (2), not batchSize (3).
        #expect(batch.totalCount == 2)
        #expect(batch.headline == "2 个会话中断了，可能是 herdr 重启")
        #expect(batch.sessions.map(\.session.ref.sessionID) == ["b1", "b2"])

        // When only one member remains in the batch, it falls back to a normal single interrupted ask.
        let singleRemaining = HHome([b1, single])
        #expect(singleRemaining.needYouEntries.count == 2)
        for entry in singleRemaining.needYouEntries {
            guard case .single = entry else {
                Issue.record("expected single interrupted entry when only 1 member remains")
                return
            }
        }
    }

    @Test func unTakenOverWorkerAtStallStep2EntersAskListWithNudgeWhileParentToldDoesNot() {
        let now: Int64 = 100 * min
        let leader = item(makeSession(
            "l1",
            role: .leader,
            state: .working,
            hostStatus: .working,
            attention: .running
        ))
        let workerStep2 = item(makeSession(
            "w-step2",
            role: .worker,
            state: .working,
            hostStatus: .working,
            attention: .waitingOnYou,
            parent: "l1",
            takenOver: false,
            trouble: .with {
                $0.kind = .stalled
                $0.sinceMs = now - 30 * min
                $0.step = 2
                $0.parentTold = false
            }
        ))
        let workerParentTold = item(makeSession(
            "w-told",
            role: .worker,
            state: .working,
            hostStatus: .working,
            attention: .running,
            parent: "l1",
            takenOver: false,
            trouble: .with {
                $0.kind = .stalled
                $0.sinceMs = now - 12 * min
                $0.step = 1
                $0.parentTold = true
            }
        ))

        // Worker at stalled step >= 2 (`parentTold == false`, `attention == .waitingOnYou`): user-facing with 打断并继续.
        #expect(workerStep2.session.hasUserFacingTrouble)
        #expect(asksUser(workerStep2))
        let specStep2 = TroubleSpec.build(
            for: workerStep2, caps: .all, tasks: [:], hasTroubleCap: true, isOwner: true, inSession: false, now: now
        )
        #expect(specStep2?.actions.contains(.nudge) == true)
        #expect(specStep2?.actions.first?.label == "打断并继续")

        let homeStep2 = HHome([leader, workerStep2])
        #expect(homeStep2.asking == 1)
        #expect(homeStep2.needYou.map(\.session.session.ref.sessionID) == ["w-step2"])
        #expect(homeStep2.sections.waiting.map(\.session.ref.sessionID) == ["w-step2"])
        #expect(askingWorker(leader, children: homeStep2.sections.children[leader.id] ?? []) == nil)

        // Worker with `parentTold == true`: no user-facing ask.
        #expect(!workerParentTold.session.hasUserFacingTrouble)
        #expect(!asksUser(workerParentTold))
        let homeTold = HHome([leader, workerParentTold])
        #expect(homeTold.asking == 0)
        #expect(homeTold.needYou.isEmpty)
        #expect(homeTold.sections.waiting.isEmpty)
    }
}
