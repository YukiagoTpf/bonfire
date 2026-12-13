import Foundation
import Testing
@testable import Bonfire

struct SessionChildrenTests {
    private let min: Int64 = 60_000

    private func session(
        _ id: String,
        _ state: SessionState = .idle,
        role: SessionRole = .unspecified,
        attention: Attention = .quiet,
        parent: String? = nil,
        project: String = "quiz-plugin",
        goal: String = "",
        now nowText: String = "",
        updatedAt: Int64 = 100,
        turnStartedAt: Int64 = 0,
        doneAt: Int64 = 0,
        takenOver: Bool = false,
        editedFiles: UInt32 = 0,
        added: UInt32 = 0,
        removed: UInt32 = 0,
        failedWorkers: UInt32 = 0,
        pendingInteractions: UInt32 = 0
    ) -> SessionSummary {
        .with {
            $0.ref = .with { $0.machineID = "my-mac"; $0.envID = "native"; $0.sessionID = "claude:\(id)" }
            $0.agent = "claude"
            $0.workspaceName = project
            $0.title = goal.isEmpty ? id : goal
            $0.state = state
            $0.hostStatus = state == .offline ? .notRunning : state == .working ? .working : .idle
            $0.role = role
            $0.attention = attention
            $0.updatedAtMs = updatedAt
            $0.turnStartedAtMs = turnStartedAt
            $0.doneAtMs = doneAt
            $0.takenOver = takenOver
            $0.editedFiles = editedFiles
            $0.linesAdded = added
            $0.linesRemoved = removed
            $0.pendingInteractions = pendingInteractions
            if failedWorkers > 0 { $0.team = .with { $0.failed = failedWorkers } }
            $0.brief = .with { $0.goal = goal; $0.now = nowText }
            if let parent {
                $0.parent = .with { $0.machineID = "my-mac"; $0.envID = "native"; $0.sessionID = "claude:\(parent)" }
            }
        }
    }

    private func hubItem(_ s: SessionSummary) -> HubSession {
        HubSession(hubId: "demo", session: s, machine: "my-mac")
    }

    @Test func smithWithNoLeadersReturnsNil() {
        let smith = hubItem(session("kq", role: .keeper, goal: "quiz-plugin Keeper"))
        let summary = SessionChildren.summarize(parent: smith, allSessions: [smith], fleet: Fleet())
        #expect(summary == nil)
    }

    @Test func smithSummarizesFourRunningLeadersAndTwoFinishedWithWorkerAskRolledUp() {
        let smithS = session("kq", role: .keeper)
        let lWaitS = session("l22", .idle, role: .leader, attention: .waitingOnYou, parent: "kq", goal: "#22 日股题型", updatedAt: 900)
        var lWaitWithEsc = lWaitS
        lWaitWithEsc.escalation = .with { $0.text = "要不要连港股一起支持？"; $0.interactionID = "i-esc" }
        let wAskS = session("w4", .needsYou, role: .worker, attention: .team, parent: "l22", goal: "查兼容", pendingInteractions: 1)
        let wIdleS = session("w1", .working, role: .worker, attention: .team, parent: "l22", goal: "写解析器")

        let lWork1S = session("l23", .working, role: .leader, attention: .running, parent: "kq", goal: "#23 题库去重", now: "在比对两种去重办法", updatedAt: 800, turnStartedAt: 800)
        let lWork2S = session("l24", .working, role: .leader, attention: .running, parent: "kq", goal: "#24 导入校验", now: "跑单测", updatedAt: 700, turnStartedAt: 700)
        let lUnseenS = session("l25", .unread, role: .leader, attention: .new, parent: "kq", goal: "#25 导出 JSON", now: "已写完导出接口", updatedAt: 600)
        let lDone1S = session("l21", .idle, role: .leader, attention: .archived, parent: "kq", goal: "#21 选择题解析", updatedAt: 500, doneAt: 500)
        let lDone2S = session("l20", .offline, role: .leader, attention: .archived, parent: "kq", goal: "#20 图片压缩", updatedAt: 400, doneAt: 400)

        var fleet = Fleet()
        for s in [smithS, lWaitWithEsc, wAskS, wIdleS, lWork1S, lWork2S, lUnseenS, lDone1S, lDone2S] {
            fleet.sessions[s.ref.key] = s
        }
        fleet.interactions["i-esc"] = .with {
            $0.id = "i-esc"
            $0.state = .pending
            $0.session = wAskS.ref
            $0.question = .with { $0.questions = [.with { $0.question = "要不要连港股一起支持？" }] }
        }

        let all = fleet.sessions.values.map(hubItem)
        let summary = SessionChildren.summarize(
            parent: hubItem(smithS),
            allSessions: all,
            fleet: fleet,
            isOwner: true,
            canSteer: true
        )

        #expect(summary != nil)
        #expect(summary?.role == .leader)
        #expect(summary?.text == "4 个 Leader · 1 个待处理")
        #expect(summary?.markState == .asks)
        #expect(summary?.waiting.map(\.title) == ["#22 日股题型"])
        #expect(summary?.waiting.first?.workersCount == 2)
        #expect(summary?.waiting.first?.canStop == true)
        #expect(summary?.waiting.first?.usesStopTeam == true)
        #expect(summary?.active.map(\.title) == ["#23 题库去重", "#24 导入校验"])
        #expect(summary?.unseen.map(\.title) == ["#25 导出 JSON"])
        #expect(summary?.finished.map(\.title) == ["#21 选择题解析", "#20 图片压缩"])
        #expect(summary?.finished.allSatisfy { !$0.canStop } == true)
    }

    @Test func leaderRollsUpWorkerWaitWhenLeaderItselfIsIdle() {
        let lS = session("l22", .idle, role: .leader, attention: .quiet, parent: "kq", goal: "#22 日股题型")
        let wAskS = session("w4", .needsYou, role: .worker, attention: .team, parent: "l22", goal: "查兼容", now: "镜像缺 tzdata", pendingInteractions: 1)

        var fleet = Fleet()
        fleet.sessions[lS.ref.key] = lS
        fleet.sessions[wAskS.ref.key] = wAskS
        fleet.interactions["i-w4"] = .with {
            $0.id = "i-w4"
            $0.state = .pending
            $0.session = wAskS.ref
            $0.permission = .with { $0.toolName = "Bash"; $0.summary = "apt-get install tzdata" }
        }

        let summary = SessionChildren.summarize(
            parent: hubItem(session("kq", role: .keeper)),
            allSessions: [hubItem(lS), hubItem(wAskS)],
            fleet: fleet
        )
        #expect(summary?.markState == .asks)
        #expect(summary?.waiting.count == 1)
        #expect(summary?.waiting.first?.subtitle.contains("查兼容（Worker）") == true)
    }

    @Test func leaderSummarizesWorkersUsingStateEvenThoughAttentionIsTeam() {
        let leader = session("l23", .working, role: .leader, attention: .running, goal: "#23 题库去重")
        let w1 = session("w1", .working, role: .worker, attention: .team, parent: "l23", goal: "写解析", now: "在写 parser", updatedAt: 300, turnStartedAt: 300)
        let w2 = session("w2", .working, role: .worker, attention: .team, parent: "l23", goal: "跑测试", now: "跑 go test", updatedAt: 250, turnStartedAt: 250)
        let w3 = session("w3", .needsYou, role: .worker, attention: .team, parent: "l23", goal: "查兼容", now: "要运行 docker build", updatedAt: 200, pendingInteractions: 1)

        var fleet = Fleet()
        for s in [leader, w1, w2, w3] { fleet.sessions[s.ref.key] = s }
        fleet.interactions["i-w3"] = .with {
            $0.id = "i-w3"; $0.state = .pending; $0.session = w3.ref
            $0.permission = .with { $0.toolName = "Bash"; $0.summary = "docker build ." }
        }

        let summary = SessionChildren.summarize(
            parent: hubItem(leader),
            allSessions: [hubItem(leader), hubItem(w1), hubItem(w2), hubItem(w3)],
            fleet: fleet,
            isOwner: true,
            canSteer: true
        )
        #expect(summary?.role == .worker)
        #expect(summary?.text == "2 个 Worker 工作中 · 1 个待处理")
        #expect(summary?.markState == .asks)
        #expect(summary?.waiting.map(\.title) == ["查兼容"])
        #expect(summary?.active.map(\.title) == ["写解析", "跑测试"])
        #expect(summary?.waiting.first?.usesStopTeam == false)
    }

    @Test func leaderHandledWorkerInteractionDoesNotMarkWorkerWaiting() {
        let leader = session("l22", .idle, role: .leader, attention: .waitingOnYou, goal: "#22 日股题型")
        let w1 = session("w1", .working, role: .worker, attention: .team, parent: "l22", goal: "写解析器", updatedAt: 300, turnStartedAt: 300)
        let w4 = session("w4", .needsYou, role: .worker, attention: .team, parent: "l22", goal: "查兼容", updatedAt: 250, pendingInteractions: 1)

        var fleet = Fleet()
        for s in [leader, w1, w4] { fleet.sessions[s.ref.key] = s }
        fleet.interactions["i-team"] = .with {
            $0.id = "i-team"
            $0.state = .pending
            $0.session = w1.ref
            $0.handledBy = leader.ref
            $0.permission = .with { $0.toolName = "Bash"; $0.summary = "go test ./parser/..." }
        }
        fleet.interactions["i-esc"] = .with {
            $0.id = "i-esc"
            $0.state = .pending
            $0.session = w4.ref
            $0.question = .with { $0.questions = [.with { $0.question = "要不要连港股一起支持？" }] }
        }

        let summary = SessionChildren.summarize(
            parent: hubItem(leader),
            allSessions: [hubItem(leader), hubItem(w1), hubItem(w4)],
            fleet: fleet
        )
        #expect(summary?.text == "1 个 Worker 工作中 · 1 个待处理")
        #expect(summary?.waiting.map(\.title) == ["查兼容"])
        #expect(summary?.active.map(\.title) == ["写解析器"])
    }

    @Test func smithFinishedOnlyLeadersStillShowSummary() {
        let smith = hubItem(session("kq", role: .keeper))
        let done = hubItem(session("l21", .offline, role: .leader, attention: .archived, parent: "kq", goal: "#21", doneAt: 500))
        let summary = SessionChildren.summarize(parent: smith, allSessions: [smith, done], fleet: Fleet())
        #expect(summary?.text == "已完成 1 个 Leader")
        #expect(summary?.markState == .ended)
        #expect(summary?.finished.count == 1)
    }

    @Test func dispatchPlacementPlacesLeadersAfterMatchingTurnsByTime() {
        let t1 = Turn.with {
            $0.turnID = "t1"; $0.prompt = "先修 #21"; $0.answer = "开了 #21"; $0.state = .done
            $0.startedAtMs = 100 * min; $0.endedAtMs = 105 * min
        }
        let t2 = Turn.with {
            $0.turnID = "t2"; $0.prompt = "再开 #22 和 #23"; $0.answer = "好，开了两个 Leader"; $0.state = .done
            $0.startedAtMs = 200 * min; $0.endedAtMs = 205 * min
        }
        let t3 = Turn.with {
            $0.turnID = "t3"; $0.prompt = "现在做 #24"; $0.answer = ""; $0.state = .running
            $0.startedAtMs = 300 * min; $0.endedAtMs = 0
        }
        let l21 = session("l21", .offline, role: .leader, attention: .archived, parent: "kq", goal: "#21 选择题", updatedAt: 120 * min, doneAt: 120 * min)
        let l22 = session("l22", .idle, role: .leader, attention: .waitingOnYou, parent: "kq", goal: "#22 日股", updatedAt: 250 * min)
        let l23 = session("l23", .working, role: .leader, attention: .running, parent: "kq", goal: "#23 去重", updatedAt: 240 * min, turnStartedAt: 204 * min)
        let l24 = session("l24", .working, role: .leader, attention: .running, parent: "kq", goal: "#24 导入", updatedAt: 302 * min, turnStartedAt: 302 * min)

        let tasks: [String: HubTask] = [
            "t-21": .with { $0.id = "t-21"; $0.leaderSessionID = l21.ref.key; $0.createdAtMs = 103 * min },
            "t-22": .with { $0.id = "t-22"; $0.leaderSessionID = l22.ref.key; $0.createdAtMs = 202 * min },
            "t-24": .with { $0.id = "t-24"; $0.leaderSessionID = l24.ref.key; $0.createdAtMs = 301 * min },
        ]
        var fleet = Fleet()
        for s in [l21, l22, l23, l24] { fleet.sessions[s.ref.key] = s }

        let placed = SessionChildren.placeDispatches(
            leaders: [l24, l22, l23, l21].map(hubItem),
            turns: [t1, t2, t3],
            tasks: tasks,
            allSessions: fleet.sessions.values.map(hubItem),
            fleet: fleet
        )
        #expect(placed.map(\.leader.goal) == ["#21 选择题", "#22 日股", "#23 去重", "#24 导入"])
        #expect(placed.map(\.afterTurnID) == ["t1", "t2", "t2", "t3"])
        // Before the first turn: on top; no time known: after the last.
        #expect(SessionChildren.matchingTurnID(atMs: 50 * min, in: [t1, t2, t3]) == nil)
        #expect(SessionChildren.matchingTurnID(atMs: 0, in: [t1, t2, t3]) == "t3")
        #expect(placed.map(\.markState) == [.ended, .asks, .working, .working])
    }

    /// The line stays after the turn that opened the Leader, not after the
    /// team's turn that came later.
    @Test func dispatchPlacementPicksTheDispatchingTurnNotALaterTeamTurn() {
        let t1 = Turn.with {
            $0.turnID = "t1"; $0.prompt = "开 #22 和 #23"; $0.answer = "两个 Leader 都已拉起"; $0.state = .done
            $0.startedAtMs = 100 * min; $0.endedAtMs = 140 * min
        }
        let t2 = Turn.with {
            $0.turnID = "t2"; $0.prompt = "Leader 求助：要不要连港股？"; $0.answer = "已转给你拍板"; $0.state = .done
            $0.fromTeam = true
            $0.startedAtMs = 180 * min; $0.endedAtMs = 182 * min
        }

        // #22 has its task (stamped when it joined the team); #23 has none
        // and is running a later turn of its own: its earliest known time
        // (the last finished turn's start) still lands in t1.
        let l22 = session("l22", .idle, role: .leader, parent: "kq", goal: "#22 日股", updatedAt: 185 * min)
        var l23 = session("l23", .working, role: .leader, parent: "kq", goal: "#23 去重", updatedAt: 190 * min, turnStartedAt: 186 * min)
        l23.lastTurnEndedAtMs = 150 * min
        l23.lastTurnDurationMs = 30 * min
        let tasks: [String: HubTask] = [
            "t-22": .with { $0.id = "t-22"; $0.leaderSessionID = l22.ref.key; $0.createdAtMs = 110 * min },
        ]
        var fleet = Fleet()
        for s in [l22, l23] { fleet.sessions[s.ref.key] = s }

        let placed = SessionChildren.placeDispatches(
            leaders: [l23, l22].map(hubItem), turns: [t1, t2], tasks: tasks,
            allSessions: fleet.sessions.values.map(hubItem), fleet: fleet
        )
        #expect(placed.map(\.leader.goal) == ["#22 日股", "#23 去重"])
        #expect(placed.map(\.afterTurnID) == ["t1", "t1"])
    }

    @Test func padAskRowRequestsTheAskAndIsRememberedAsItsSession() {
        let ask = HPadDestination.ask(hubId: "h", key: "k")
        #expect(ask != HPadDestination.session(hubId: "h", key: "k"))
        #expect(ask.askRoute == Route.session(hub: "h", key: "k", openAtAsk: true))
        #expect(ask.askRoute?.opensAtAsk == true)
        #expect(ask.remembered == .session(hubId: "h", key: "k"))
        #expect(HPadDestination.session(hubId: "h", key: "k").askRoute == nil)
        #expect(HPadDestination.fireKeeper.remembered == .fireKeeper)

        let nav = Navigator()
        nav.requestAsk(ask.askRoute!)
        #expect(nav.path.isEmpty && nav.detail == nil)
        #expect(nav.askToken == 1)
        #expect(nav.askRoute == Route.session(hub: "h", key: "k"))
        nav.consumeAsk()
        #expect(nav.askRoute == nil)
        #expect(nav.askToken == 1)
    }

    @Test func workerReadOnlyAndInspectorVisibilityRules() {
        let workerReadOnly = session("w1", .working, role: .worker, parent: "l22", takenOver: false)
        let workerTakenOver = session("w2", .working, role: .worker, parent: "l22", takenOver: true)
        #expect(SessionInspectorRules.isReadOnlyWorker(workerReadOnly))
        #expect(!SessionInspectorRules.isReadOnlyWorker(workerTakenOver))
        #expect(!SessionInspectorRules.isReadOnlyWorker(session("l22", role: .leader)))

        let soloNoEdits = session("s1", .idle, role: .unspecified)
        let soloWithEdits = session("s2", .idle, role: .unspecified, editedFiles: 2, added: 10, removed: 3)
        let leaderNoEdits = session("l1", .idle, role: .leader)
        let smith = session("kq", .idle, role: .keeper)

        #expect(!SessionInspectorRules.canInspect(session: soloNoEdits, turns: [], fleet: Fleet(), hasCanonicalProject: false))
        #expect(SessionInspectorRules.canInspect(session: soloWithEdits, turns: [], fleet: Fleet(), hasCanonicalProject: false))
        #expect(SessionInspectorRules.canInspect(session: leaderNoEdits, turns: [], fleet: Fleet(), hasCanonicalProject: false))
        #expect(SessionInspectorRules.canInspect(session: smith, turns: [], fleet: Fleet(), hasCanonicalProject: true))
        #expect(!SessionInspectorRules.canInspect(session: session(fireKeeperSessionID, role: .fireKeeper), turns: [], fleet: Fleet(), hasCanonicalProject: false))
    }

    @Test func openAtAskResolvesOwnCardOrEscalatedBriefAsk() {
        var fleet = Fleet()
        let sOwn = session("lg", .needsYou, role: .leader, attention: .waitingOnYou, pendingInteractions: 1)
        let ixOwn = Interaction.with { $0.id = "i-cert"; $0.state = .pending; $0.session = sOwn.ref }
        fleet.sessions[sOwn.ref.key] = sOwn
        fleet.interactions[ixOwn.id] = ixOwn

        #expect(SessionInspectorRules.resolveAskScrollTarget(summary: sOwn, ownCards: [ixOwn], fleet: fleet) == .card(id: "i-cert"))

        var lEsc = session("l22", .idle, role: .leader, attention: .waitingOnYou)
        lEsc.escalation = .with { $0.text = "要不要连港股？"; $0.interactionID = "i-esc" }
        let w4 = session("w4", .needsYou, role: .worker, attention: .team, parent: "l22")
        let ixEsc = Interaction.with { $0.id = "i-esc"; $0.state = .pending; $0.session = w4.ref }
        fleet.sessions[lEsc.ref.key] = lEsc
        fleet.sessions[w4.ref.key] = w4
        fleet.interactions[ixEsc.id] = ixEsc

        #expect(SessionInspectorRules.resolveAskScrollTarget(summary: lEsc, ownCards: [], fleet: fleet) == .briefAsk)
    }

    @Test func routeSessionEqualityIgnoresOpenAtAskAndNavigatorTracksAskToken() {
        let normal = Route.session(hub: "h", key: "k")
        let ask = Route.session(hub: "h", key: "k", openAtAsk: true)
        #expect(normal == ask)
        #expect(normal.hashValue == ask.hashValue)
        #expect(!normal.opensAtAsk)
        #expect(ask.opensAtAsk)

        let nav = Navigator()
        nav.open(normal)
        #expect(nav.askToken == 0)
        nav.open(ask)
        #expect(nav.askToken == 1)
        #expect(nav.askRoute == ask)

        let smith = Route.session(hub: "h", key: "smith")
        let leader = Route.session(hub: "h", key: "leader")
        let worker = Route.session(hub: "h", key: "worker")
        nav.path = [smith]
        nav.push(leader)
        nav.push(worker)
        #expect(nav.path == [smith, leader, worker])
        nav.up(leader)
        #expect(nav.path == [smith, leader])
    }

    @Test func demoFleetHasSessionHierarchyAndInspectorData() {
        let now: Int64 = 1_000_000_000
        let f = DemoFleet.h(now: now)
        let listed = f.sessions.values.map { HubSession(hubId: "demo", session: $0, machine: $0.ref.machineID) }

        let kqKey = "my-mac/native/claude:kq"
        let l22Key = "my-mac/native/claude:l22"
        let l23Key = "my-mac/native/claude:l23"
        let w4Key = "my-mac/native/codex:w4"

        let smith = listed.first { $0.session.ref.key == kqKey }!
        let smithSummary = SessionChildren.summarize(parent: smith, allSessions: listed, fleet: f, isOwner: true, canSteer: true)
        #expect(smithSummary?.text == "4 个 Leader · 1 个待处理")
        #expect(smithSummary?.waiting.count == 1)
        #expect(smithSummary?.active.count == 2)
        #expect(smithSummary?.unseen.count == 1)
        #expect(smithSummary?.finished.count == 2)

        let l22Item = listed.first { $0.session.ref.key == l22Key }!
        let l22WorkersSummary = SessionChildren.summarize(parent: l22Item, allSessions: listed, fleet: f)
        #expect(l22WorkersSummary?.text == "1 个 Worker 工作中 · 1 个待处理")
        #expect(l22WorkersSummary?.waiting.map(\.title) == ["查兼容"])
        #expect(l22WorkersSummary?.active.map(\.title) == ["写解析器", "改文档"])

        let l23 = listed.first { $0.session.ref.key == l23Key }!
        let l23Summary = SessionChildren.summarize(parent: l23, allSessions: listed, fleet: f)
        #expect(l23Summary?.text == "2 个 Worker 工作中")
        #expect(l23Summary?.markState == .working)

        let kqTurns = DemoFleet.sessionTurns(kqKey, now: now) ?? []

        let smithLeaders = listed.filter { $0.parentID == smith.id && $0.role == .leader }
        let placements = SessionChildren.placeDispatches(
            leaders: smithLeaders,
            turns: kqTurns,
            tasks: f.tasks,
            allSessions: listed,
            fleet: f
        )
        #expect(placements.count == 6)
        // The demo Smith opened #22 and #23 in kq-t3, before the team's kq-t4.
        let byKey = Dictionary(uniqueKeysWithValues: placements.map { ($0.leader.session.ref.key, $0.afterTurnID) })
        #expect(byKey[l22Key] == "kq-t3")
        #expect(byKey[l23Key] == "kq-t3")

        let l22 = f.sessions[l22Key]!
        let checklist = SessionInspectorRules.checklistTarget(for: l22, fleet: f)
        #expect(checklist?.task?.acceptance.criteria.isEmpty == false)
        #expect(!l22.todos.isEmpty)
        #expect(!DemoFleet.changes(l22Key).files.isEmpty)

        #expect(SessionInspectorRules.isReadOnlyWorker(f.sessions[w4Key]))
    }
}
