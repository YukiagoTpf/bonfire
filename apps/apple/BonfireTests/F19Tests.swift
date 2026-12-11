import Foundation
import Testing
@testable import Bonfire

/// Tests for F19: hidden `.paneUnverified` sessions, Machine page quiet disclosure,
/// one-button single & batch interruption rows, and DecisionSheet interrupted cards.
@MainActor
struct F19Tests {
    private let minMs: Int64 = 60_000

    private func makeDefaults() -> UserDefaults {
        let name = "bonfire.f19.tests.\(UUID().uuidString)"
        let d = UserDefaults(suiteName: name)!
        d.removePersistentDomain(forName: name)
        return d
    }

    private func makeAccount(id: String = "h1", name: String = "Home", role: String = "owner") -> HubAccount {
        HubAccount(
            url: "https://hub.example.com/\(id)",
            hubId: id,
            hubName: name,
            deviceId: "dev-\(id)",
            role: role,
            token: "tok-\(id)"
        )
    }

    private func makeBaseFleet(now: Int64 = 1_700_000_000_000) -> Fleet {
        var f = Fleet()
        f.machines["my-mac"] = .with {
            $0.machineID = "my-mac"
            $0.name = "my-mac"
            $0.online = true
            $0.lastSeenMs = now
        }
        f.machines["dev-box"] = .with {
            $0.machineID = "dev-box"
            $0.name = "dev-box"
            $0.online = true
            $0.lastSeenMs = now - 60_000
        }
        f.envs["my-mac/native"] = .with {
            $0.machineID = "my-mac"
            $0.envID = "native"
            $0.hostKind = "herdr"
            $0.status = .online
            $0.caps = ["start", "end", "terminal", "herdr"]
        }
        f.envs["dev-box/native"] = .with {
            $0.machineID = "dev-box"
            $0.envID = "native"
            $0.hostKind = "herdr"
            $0.status = .online
            $0.caps = ["start", "end"]
        }
        f.projects["proj-bf"] = .with {
            $0.id = "proj-bf"
            $0.name = "bonfire"
            $0.locations = [.with { $0.machineID = "my-mac"; $0.envID = "native"; $0.dir = "/home/me/bonfire" }]
        }
        return f
    }

    // MARK: - 1. PANE_UNVERIFIED hidden everywhere except Machine page disclosure

    @Test func paneUnverifiedExcludedFromHomeModelListedGlanceAndCounts() throws {
        let now: Int64 = 1_700_000_000_000
        var f = makeBaseFleet(now: now)

        // Normal running leader on my-mac so we can verify baseline counts stay exact.
        let normalRef = SessionRef.with { $0.machineID = "my-mac"; $0.envID = "native"; $0.sessionID = "claude:normal" }
        f.sessions[normalRef.key] = .with {
            $0.ref = normalRef
            $0.projectID = "proj-bf"
            $0.workspaceName = "bonfire"
            $0.role = .leader
            $0.hostStatus = .working
            $0.state = .working
            $0.attention = .running
            $0.title = "正常会话"
            $0.updatedAtMs = now - 10_000
            $0.todos = [.with { $0.id = "t1"; $0.text = "step"; $0.status = .done }]
        }

        // Pane-unverified sessions covering every role/state/trouble/interaction combination.
        let unverifiedSoloRef = SessionRef.with { $0.machineID = "my-mac"; $0.envID = "native"; $0.sessionID = "codex:u-solo" }
        f.sessions[unverifiedSoloRef.key] = .with {
            $0.ref = unverifiedSoloRef
            $0.role = .unspecified
            $0.hostStatus = .paneUnverified
            $0.state = .needsYou
            $0.attention = .waitingOnYou
            $0.title = "隐藏独行"
            $0.updatedAtMs = now - 5_000
            $0.trouble = .with { $0.kind = .interrupted; $0.sinceMs = now - 5_000 }
        }

        let unverifiedLeaderRef = SessionRef.with { $0.machineID = "my-mac"; $0.envID = "native"; $0.sessionID = "codex:u-leader" }
        f.sessions[unverifiedLeaderRef.key] = .with {
            $0.ref = unverifiedLeaderRef
            $0.projectID = "proj-bf"
            $0.workspaceName = "bonfire"
            $0.role = .leader
            $0.hostStatus = .paneUnverified
            $0.state = .working
            $0.attention = .running
            $0.title = "隐藏 Leader"
            $0.activity = "不该出现在项目副标题"
            $0.updatedAtMs = now - 1_000
            $0.todos = [
                .with { $0.id = "ut1"; $0.text = "a"; $0.status = .pending },
                .with { $0.id = "ut2"; $0.text = "b"; $0.status = .pending },
            ]
        }

        let unverifiedFKRef = SessionRef.with { $0.machineID = "my-mac"; $0.envID = "native"; $0.sessionID = "codex:u-fk" }
        f.sessions[unverifiedFKRef.key] = .with {
            $0.ref = unverifiedFKRef
            $0.role = .fireKeeper
            $0.hostStatus = .paneUnverified
            $0.state = .idle
            $0.attention = .quiet
            $0.title = "隐藏 Fire Keeper"
            $0.updatedAtMs = now - 2_000
        }

        // Pending interaction attached to a pane-unverified session must not create a NeedRow.
        f.interactions["ix-unverified"] = .with {
            $0.id = "ix-unverified"
            $0.session = unverifiedSoloRef
            $0.state = .pending
            $0.title = "隐藏权限卡"
            $0.createdAtMs = now - 4_000
            $0.permission = .with {
                $0.toolName = "Bash"
                $0.summary = "ls"
                $0.input = "{\"command\":\"ls\"}"
                $0.scopes = [.once]
            }
        }

        let model = buildHomeModel(
            f,
            now: now,
            localMachineId: "my-mac",
            ledger: true,
            owner: true,
            worktrees: true,
            trouble: true
        )

        #expect(model.needYou.visible.isEmpty)
        #expect(model.needYou.overflow.isEmpty)
        #expect(model.fireKeeper.sessionId == nil)
        #expect(model.fireKeeper.working == 1)
        #expect(model.fireKeeper.waiting == 0)

        let mac = try #require(model.machines.first(where: { $0.id == "my-mac" }))
        #expect(mac.working == 1)
        #expect(mac.waiting == 0)
        #expect(mac.soloCount == 0)
        #expect(mac.soloSessionIds == nil)

        let proj = try #require(mac.projects.first(where: { $0.id == "proj-bf" }))
        #expect(proj.runningLeaders == 1)
        #expect(proj.progress?.total == 1)
        #expect(proj.progress?.done == 1)
        #expect(HomeLayoutRules.projectSubtitle(proj, fleet: f, machineId: "my-mac") != "不该出现在项目副标题")

        // Local overview also excludes pane-unverified sessions.
        let localIds = model.localOverview?.groups.flatMap(\.sessions).map(\.id) ?? []
        #expect(localIds == [normalRef.key])

        // Hubs.listed excludes pane-unverified sessions across Machine/Project/Solo/Search pages.
        let hubs = Hubs(testHubs: [(makeAccount(), f, true, false, nil)], defaults: makeDefaults())
        let listedKeys = hubs.listed(hubId: "h1").map(\.session.ref.key)
        #expect(listedKeys == [normalRef.key])

        // Glance / Live Activity / Widget / App icon badge counts all exclude pane-unverified sessions.
        let glance = Glance.of([(hub: "h1", fleet: f)], top: 10)
        #expect(glance.needsYou == 0)
        #expect(glance.working == 1)
        #expect(glance.sessions.map(\.session) == [normalRef.key])
        #expect(Glance.appBadgeCount([(hub: "h1", fleet: f)]) == 0)
        #expect(Glance.appBadgeCount(hubs.hubs) == 0)
    }

    @Test func paneUnverifiedFireKeeperIsNotEndedAndHiddenLeaderKeepsVisibleWorkerAsk() throws {
        let now: Int64 = 1_700_000_000_000
        var f = makeBaseFleet(now: now)

        // 1) Pane-unverified Fire Keeper is running but hidden: never "ended", never "未开启".
        let fkRef = SessionRef.with { $0.machineID = "my-mac"; $0.envID = "native"; $0.sessionID = "codex:fk-hidden" }
        f.sessions[fkRef.key] = .with {
            $0.ref = fkRef
            $0.role = .fireKeeper
            $0.hostStatus = .paneUnverified
            $0.state = .idle
            $0.attention = .quiet
            $0.updatedAtMs = now - 5_000
        }

        // 2) Hidden Leader with a visible Worker asking the user via pending card:
        //    leaderOf falls back to the Worker itself so the ask is never swallowed.
        let hiddenLeaderRef = SessionRef.with { $0.machineID = "my-mac"; $0.envID = "native"; $0.sessionID = "codex:leader-hidden" }
        f.sessions[hiddenLeaderRef.key] = .with {
            $0.ref = hiddenLeaderRef
            $0.projectID = "proj-bf"
            $0.workspaceName = "bonfire"
            $0.role = .leader
            $0.hostStatus = .paneUnverified
            $0.state = .working
            $0.attention = .running
            $0.updatedAtMs = now - 4_000
        }

        let workerRef = SessionRef.with { $0.machineID = "my-mac"; $0.envID = "native"; $0.sessionID = "claude:worker-visible" }
        f.sessions[workerRef.key] = .with {
            $0.ref = workerRef
            $0.projectID = "proj-bf"
            $0.workspaceName = "bonfire"
            $0.role = .worker
            $0.parent = hiddenLeaderRef
            $0.hostStatus = .working
            $0.state = .needsYou
            $0.attention = .waitingOnYou
            $0.title = "可见 Worker"
            $0.updatedAtMs = now - 2_000
        }
        f.interactions["ix-worker-ask"] = .with {
            $0.id = "ix-worker-ask"
            $0.session = workerRef
            $0.state = .pending
            $0.title = "选哪个数据库"
            $0.createdAtMs = now - 2_000
            $0.question = .with {
                $0.questions = [.with { $0.question = "选哪个数据库？" }]
            }
        }

        let model = buildHomeModel(f, now: now, ledger: true, owner: true, worktrees: true, trouble: true)

        // Fire Keeper is hidden (sessionId == nil) yet running on host (hiddenFireKeeper != nil).
        #expect(model.fireKeeper.sessionId == nil)
        #expect(f.runningFireKeeper == nil)
        #expect(f.hiddenFireKeeper?.ref.key == fkRef.key)

        let hubs = Hubs(testHubs: [(makeAccount(), f, true, false, nil)], defaults: makeDefaults())
        #expect(hubs.fireKeeper(in: "h1") == nil)
        #expect(hubs.hiddenFireKeeper(in: "h1")?.1.ref.key == fkRef.key)
        #expect(hubs.endedFireKeeper(in: "h1") == nil)

        // Summary shows exact running-but-hidden copy with no working/waiting counts, and filament stays idle.
        let busyFK = HomeModel.FireKeeper(sessionId: nil, working: 2, waiting: 1)
        #expect(HomeLayoutRules.fireKeeperSummary(busyFK, fleet: f) == "在电脑上运行，认不出窗格")
        #expect(HomeLayoutRules.fireKeeperFilamentState(busyFK, fleet: f) == .idle)
        #expect(HiddenPaneSessions.fireKeeperHiddenDescription == "在电脑上运行，认不出窗格。在电脑上的 herdr 里打开它；同一个文件夹里只开一个 Codex 就能认出来。")

        // Visible Worker's ask surfaces with targetSessionId == workerRef.key (never swallowed by hidden Leader).
        let rows = model.needYou.visible + model.needYou.overflow
        #expect(rows.count == 1)
        let workerRow = try #require(rows.first)
        #expect(workerRow.targetSessionId == workerRef.key)
        #expect(workerRow.interactionId == "ix-worker-ask")
        #expect(workerRow.worker?.id == workerRef.key)
        #expect(Glance.appBadgeCount(hubs.hubs) == 1)
    }

    @Test func machineHiddenPaneSessionsHelperFiltersByMachineExcludesArchivedAndMatchesCopy() {
        var f = makeBaseFleet()
        let h1 = SessionRef.with { $0.machineID = "my-mac"; $0.envID = "native"; $0.sessionID = "codex:1" }
        let h2 = SessionRef.with { $0.machineID = "my-mac"; $0.envID = "native"; $0.sessionID = "codex:2" }
        let archived = SessionRef.with { $0.machineID = "my-mac"; $0.envID = "native"; $0.sessionID = "codex:arch" }
        let otherMachine = SessionRef.with { $0.machineID = "dev-box"; $0.envID = "native"; $0.sessionID = "codex:other" }
        let normal = SessionRef.with { $0.machineID = "my-mac"; $0.envID = "native"; $0.sessionID = "codex:ok" }

        f.sessions[h1.key] = .with {
            $0.ref = h1
            $0.hostStatus = .paneUnverified
            $0.brief = .with { $0.goal = "重构推送证书" }
        }
        f.sessions[h2.key] = .with {
            $0.ref = h2
            $0.hostStatus = .paneUnverified
            $0.title = "检查索引脚本"
        }
        f.sessions[archived.key] = .with {
            $0.ref = archived
            $0.hostStatus = .paneUnverified
            $0.attention = .archived
            $0.title = "已归档隐藏"
        }
        f.sessions[otherMachine.key] = .with {
            $0.ref = otherMachine
            $0.hostStatus = .paneUnverified
            $0.title = "别的机器"
        }
        f.sessions[normal.key] = .with {
            $0.ref = normal
            $0.hostStatus = .working
            $0.title = "正常会话"
        }

        let hiddenOnMac = HiddenPaneSessions.forMachine("my-mac", in: f)
        #expect(hiddenOnMac.count == 2)
        #expect(Set(hiddenOnMac.map(\.ref.key)) == [h1.key, h2.key])
        #expect(Set(hiddenOnMac.map { HiddenPaneSessions.title(for: $0) }) == ["重构推送证书", "检查索引脚本"])

        #expect(HiddenPaneSessions.summaryText(count: hiddenOnMac.count) == "2 个会话认不出窗格，已隐藏")
        #expect(HiddenPaneSessions.helpSentence == "在电脑上的 herdr 里打开它们；同一个文件夹里只开一个 Codex 就能认出来。")

        let hiddenOnOther = HiddenPaneSessions.forMachine("dev-box", in: f)
        #expect(hiddenOnOther.map(\.ref.key) == [otherMachine.key])
    }

    // MARK: - 2. Single and batch interruption rows in 需要你

    @Test func singleAndBatchInterruptionRowsUseExpectedCopyAndOneLightAction() {
        let now: Int64 = 1_700_000_000_000
        var f = makeBaseFleet(now: now)

        let singleRef = SessionRef.with { $0.machineID = "my-mac"; $0.envID = "native"; $0.sessionID = "claude:single" }
        f.sessions[singleRef.key] = .with {
            $0.ref = singleRef
            $0.projectID = "proj-bf"
            $0.workspaceName = "bonfire"
            $0.role = .leader
            $0.hostStatus = .notRunning
            $0.state = .offline
            $0.attention = .waitingOnYou
            $0.updatedAtMs = now - 8 * minMs
            $0.brief = .with { $0.goal = "补齐断线恢复" }
            $0.trouble = .with { $0.kind = .interrupted; $0.sinceMs = now - 8 * minMs }
        }

        let b1Ref = SessionRef.with { $0.machineID = "my-mac"; $0.envID = "native"; $0.sessionID = "claude:b1" }
        f.sessions[b1Ref.key] = .with {
            $0.ref = b1Ref
            $0.role = .unspecified
            $0.hostStatus = .notRunning
            $0.state = .offline
            $0.attention = .waitingOnYou
            $0.updatedAtMs = now - 5 * minMs
            $0.brief = .with { $0.goal = "清理文档缓存" }
            $0.trouble = .with {
                $0.kind = .interrupted
                $0.sinceMs = now - 5 * minMs
                $0.batchID = "restart-99"
                $0.batchSize = 2
            }
        }

        let b2Ref = SessionRef.with { $0.machineID = "my-mac"; $0.envID = "native"; $0.sessionID = "codex:b2" }
        f.sessions[b2Ref.key] = .with {
            $0.ref = b2Ref
            $0.role = .unspecified
            $0.hostStatus = .notRunning
            $0.state = .offline
            $0.attention = .waitingOnYou
            $0.updatedAtMs = now - 4 * minMs
            $0.brief = .with { $0.goal = "排查对账超时" }
            $0.trouble = .with {
                $0.kind = .interrupted
                $0.sinceMs = now - 4 * minMs
                $0.batchID = "restart-99"
                $0.batchSize = 2
            }
        }

        let model = buildHomeModel(f, now: now, ledger: true, owner: true, worktrees: true, trouble: true)
        let rows = model.needYou.visible + model.needYou.overflow
        let entries = HomeLayoutRules.groupNeedRows(rows, fleet: f, hubId: "h1", stale: false)
        #expect(entries.count == 2)

        guard case .row(let singleRow) = entries[0] else {
            Issue.record("Expected single interrupted row first (older sinceMs)")
            return
        }
        let singleDisplay = HomeLayoutRules.needDisplay(singleRow, fleet: f, ledger: true, now: now)
        #expect(singleDisplay.title == "补齐断线恢复")
        #expect(singleDisplay.subtitle == "工作中中断了 · 8 分钟前")
        #expect(HomeLayoutRules.needActionLabel(for: singleRow.kind) == "处理")

        guard case .batch(let batch, let firstDecisionId) = entries[1] else {
            Issue.record("Expected grouped batch row second")
            return
        }
        #expect(batch.totalCount == 2)
        #expect(batch.headline == "herdr 重启，2 个会话中断了")
        #expect(batch.memberNamesSubtitle == "清理文档缓存、排查对账超时")
        let b1Row = rows.first(where: { $0.targetSessionId == b1Ref.key })
        #expect(firstDecisionId == b1Row?.decisionId)
    }

    // MARK: - 3. DecisionSheet interrupted card actions & batch queue advance

    @Test func interruptedDecisionCardSingleAndBatchActionsInvokeExpectedHubCalls() async throws {
        let now: Int64 = 1_700_000_000_000
        var f = makeBaseFleet(now: now)

        let singleRef = SessionRef.with { $0.machineID = "my-mac"; $0.envID = "native"; $0.sessionID = "claude:s-one" }
        f.sessions[singleRef.key] = .with {
            $0.ref = singleRef
            $0.role = .unspecified
            $0.hostStatus = .notRunning
            $0.state = .offline
            $0.attention = .waitingOnYou
            $0.launcher = "claude"
            $0.cwd = "/home/me/a"
            $0.updatedAtMs = now - 10 * minMs
            $0.title = "单独中断"
            $0.trouble = .with { $0.kind = .interrupted; $0.sinceMs = now - 10 * minMs }
        }

        let b1Ref = SessionRef.with { $0.machineID = "my-mac"; $0.envID = "native"; $0.sessionID = "claude:b-one" }
        f.sessions[b1Ref.key] = .with {
            $0.ref = b1Ref
            $0.role = .unspecified
            $0.hostStatus = .notRunning
            $0.state = .offline
            $0.attention = .waitingOnYou
            $0.launcher = "claude"
            $0.cwd = "/home/me/b1"
            $0.updatedAtMs = now - 6 * minMs
            $0.title = "批一"
            $0.trouble = .with { $0.kind = .interrupted; $0.sinceMs = now - 6 * minMs; $0.batchID = "b-1"; $0.batchSize = 2 }
        }

        let b2Ref = SessionRef.with { $0.machineID = "my-mac"; $0.envID = "native"; $0.sessionID = "codex:b-two" }
        f.sessions[b2Ref.key] = .with {
            $0.ref = b2Ref
            $0.role = .unspecified
            $0.hostStatus = .notRunning
            $0.state = .offline
            $0.attention = .waitingOnYou
            $0.launcher = "codex"
            $0.cwd = "/home/me/b2"
            $0.updatedAtMs = now - 5 * minMs
            $0.title = "批二"
            $0.trouble = .with { $0.kind = .interrupted; $0.sinceMs = now - 5 * minMs; $0.batchID = "b-1"; $0.batchSize = 2 }
        }

        let tailRef = SessionRef.with { $0.machineID = "my-mac"; $0.envID = "native"; $0.sessionID = "claude:tail" }
        f.sessions[tailRef.key] = .with {
            $0.ref = tailRef
            $0.role = .unspecified
            $0.hostStatus = .working
            $0.state = .needsYou
            $0.attention = .waitingOnYou
            $0.updatedAtMs = now - 1 * minMs
            $0.title = "后续问题"
            $0.brief = .with { $0.ask = "要发版吗？" }
        }

        let model = buildHomeModel(f, now: now, ledger: true, owner: true, worktrees: true, trouble: true)
        let rows = model.needYou.visible + model.needYou.overflow
        #expect(rows.count == 4)

        // Single interrupted card: light 知道了 + 恢复会话, no batch actions.
        let singleRow = try #require(rows.first(where: { $0.targetSessionId == singleRef.key }))
        let singleSpec = InterruptedDecisionSpec.build(
            row: singleRow,
            session: f.sessions[singleRef.key]!,
            liveRows: rows,
            fleet: f,
            hasTroubleCap: true,
            isOwner: true,
            stale: false
        )
        #expect(singleSpec.canAcknowledge)
        #expect(singleSpec.canResume)
        #expect(!singleSpec.hasBatchActions)
        #expect(!singleSpec.canAcknowledgeAll)
        #expect(!singleSpec.canResumeAll)

        // Batch member card: also offers quiet 全部恢复 & 都知道了 across both members.
        let b1Row = try #require(rows.first(where: { $0.targetSessionId == b1Ref.key }))
        let batchSpec = InterruptedDecisionSpec.build(
            row: b1Row,
            session: f.sessions[b1Ref.key]!,
            liveRows: rows,
            fleet: f,
            hasTroubleCap: true,
            isOwner: true,
            stale: false
        )
        #expect(batchSpec.canAcknowledge)
        #expect(batchSpec.canResume)
        #expect(batchSpec.hasBatchActions)
        #expect(batchSpec.canAcknowledgeAll)
        #expect(batchSpec.canResumeAll)
        #expect(batchSpec.batchKeys == [b1Ref.key, b2Ref.key])

        // 1) Single acknowledge clears trouble & sets attention quiet.
        do {
            let hubs = Hubs(testHubs: [(makeAccount(), f, true, false, nil)], defaults: makeDefaults())
            let err = await InterruptedDecisionSpec.perform(.acknowledge, hubs: hubs, hubId: "h1", session: f.sessions[singleRef.key]!, spec: singleSpec)
            #expect(err == nil)
            let updated = try #require(hubs.hub("h1")?.fleet.sessions[singleRef.key])
            #expect(!updated.hasTrouble)
            #expect(updated.attention == .quiet)
        }

        // 2) Single resume clears trouble & sets session working.
        do {
            let hubs = Hubs(testHubs: [(makeAccount(), f, true, false, nil)], defaults: makeDefaults())
            let err = await InterruptedDecisionSpec.perform(.resume, hubs: hubs, hubId: "h1", session: f.sessions[singleRef.key]!, spec: singleSpec)
            #expect(err == nil)
            let updated = try #require(hubs.hub("h1")?.fleet.sessions[singleRef.key])
            #expect(!updated.hasTrouble)
            #expect(updated.hostStatus == .working)
            #expect(updated.attention == .running)
        }

        // 3) Batch 全部恢复 resumes every member in the batch.
        do {
            let hubs = Hubs(testHubs: [(makeAccount(), f, true, false, nil)], defaults: makeDefaults())
            let err = await InterruptedDecisionSpec.perform(.resumeAll, hubs: hubs, hubId: "h1", session: f.sessions[b1Ref.key]!, spec: batchSpec)
            #expect(err == nil)
            for key in [b1Ref.key, b2Ref.key] {
                let updated = try #require(hubs.hub("h1")?.fleet.sessions[key])
                #expect(!updated.hasTrouble)
                #expect(updated.hostStatus == .working)
            }
            // Unrelated single session untouched.
            #expect(hubs.hub("h1")?.fleet.sessions[singleRef.key]?.isInterruptedTrouble == true)
        }

        // 4) Batch 都知道了 resolves trouble for every member in the batch.
        do {
            let hubs = Hubs(testHubs: [(makeAccount(), f, true, false, nil)], defaults: makeDefaults())
            let err = await InterruptedDecisionSpec.perform(.acknowledgeAll, hubs: hubs, hubId: "h1", session: f.sessions[b1Ref.key]!, spec: batchSpec)
            #expect(err == nil)
            for key in [b1Ref.key, b2Ref.key] {
                let updated = try #require(hubs.hub("h1")?.fleet.sessions[key])
                #expect(!updated.hasTrouble)
                #expect(updated.attention == .quiet)
            }
        }

        // 5) DecisionQueueState.advance(after: batchRows) skips the whole batch and lands on the tail card.
        var queue = DecisionQueueState(currentId: b1Row.decisionId)
        queue.advance(after: batchSpec.batchRows, in: rows, previousRows: rows)
        let tailRow = try #require(rows.first(where: { $0.targetSessionId == tailRef.key }))
        #expect(queue.currentId == tailRow.decisionId)
        #expect(queue.liveRows(from: rows).map(\.targetSessionId) == [singleRef.key, tailRef.key])
    }

    @Test func interruptedTaskLeaderUsesTaskActionsAndIsExcludedFromBatchAcknowledgeAll() async throws {
        let now: Int64 = 1_700_000_000_000
        var f = makeBaseFleet(now: now)

        let leaderRef = SessionRef.with { $0.machineID = "my-mac"; $0.envID = "native"; $0.sessionID = "claude:leader-task" }
        f.sessions[leaderRef.key] = .with {
            $0.ref = leaderRef
            $0.projectID = "proj-bf"
            $0.workspaceName = "bonfire"
            $0.role = .leader
            $0.hostStatus = .notRunning
            $0.state = .offline
            $0.attention = .waitingOnYou
            $0.launcher = "claude"
            $0.cwd = "/home/me/bonfire"
            $0.updatedAtMs = now - 6 * minMs
            $0.brief = .with { $0.goal = "带中断任务的 Leader" }
            $0.trouble = .with {
                $0.kind = .interrupted
                $0.sinceMs = now - 6 * minMs
                $0.batchID = "restart-mix"
                $0.batchSize = 2
            }
        }
        f.tasks["task-int-1"] = .with {
            $0.id = "task-int-1"
            $0.projectID = "proj-bf"
            $0.goal = "带中断任务的 Leader"
            $0.state = .interrupted
            $0.leaderSessionID = leaderRef.key
            $0.updatedAtMs = now - 6 * minMs
        }

        let soloRef = SessionRef.with { $0.machineID = "my-mac"; $0.envID = "native"; $0.sessionID = "codex:solo-int" }
        f.sessions[soloRef.key] = .with {
            $0.ref = soloRef
            $0.role = .unspecified
            $0.hostStatus = .notRunning
            $0.state = .offline
            $0.attention = .waitingOnYou
            $0.launcher = "codex"
            $0.cwd = "/home/me/docs"
            $0.updatedAtMs = now - 5 * minMs
            $0.title = "普通独行中断"
            $0.trouble = .with {
                $0.kind = .interrupted
                $0.sinceMs = now - 5 * minMs
                $0.batchID = "restart-mix"
                $0.batchSize = 2
            }
        }

        let solo2Ref = SessionRef.with { $0.machineID = "my-mac"; $0.envID = "native"; $0.sessionID = "claude:solo-int-2" }
        f.sessions[solo2Ref.key] = .with {
            $0.ref = solo2Ref
            $0.role = .unspecified
            $0.hostStatus = .notRunning
            $0.state = .offline
            $0.attention = .waitingOnYou
            $0.launcher = "claude"
            $0.cwd = "/home/me/docs2"
            $0.updatedAtMs = now - 4 * minMs
            $0.title = "普通独行中断二"
            $0.trouble = .with {
                $0.kind = .interrupted
                $0.sinceMs = now - 4 * minMs
                $0.batchID = "restart-mix"
                $0.batchSize = 3
            }
        }

        // First verify with only 1 non-task-interrupted member: 「都知道了」 is hidden (canAcknowledgeAll == false).
        var twoMemberFleet = f
        twoMemberFleet.sessions[solo2Ref.key] = nil
        let twoModel = buildHomeModel(twoMemberFleet, now: now, ledger: true, owner: true, worktrees: true, trouble: true)
        let twoRows = twoModel.needYou.visible + twoModel.needYou.overflow
        let twoLeaderRow = try #require(twoRows.first(where: { $0.targetSessionId == leaderRef.key }))
        let twoSpec = InterruptedDecisionSpec.build(
            row: twoLeaderRow,
            session: twoMemberFleet.sessions[leaderRef.key]!,
            liveRows: twoRows,
            fleet: twoMemberFleet,
            hasTroubleCap: true,
            isOwner: true,
            stale: false
        )
        #expect(twoSpec.acknowledgeableBatchKeys == [soloRef.key])
        #expect(!twoSpec.canAcknowledgeAll)
        #expect(twoSpec.canResumeAll)

        // With 2 non-task-interrupted members + 1 interrupted-task Leader: 「都知道了」 is shown and excludes the Leader.
        let model = buildHomeModel(f, now: now, ledger: true, owner: true, worktrees: true, trouble: true)
        let rows = model.needYou.visible + model.needYou.overflow
        let leaderRow = try #require(rows.first(where: { $0.targetSessionId == leaderRef.key }))

        let leaderSpec = InterruptedDecisionSpec.build(
            row: leaderRow,
            session: f.sessions[leaderRef.key]!,
            liveRows: rows,
            fleet: f,
            hasTroubleCap: true,
            isOwner: true,
            stale: false
        )
        #expect(leaderSpec.hasInterruptedTask)
        #expect(!leaderSpec.canAcknowledge)
        #expect(leaderSpec.canMarkDone)
        #expect(leaderSpec.canAbandon)
        #expect(leaderSpec.canResume)
        // Batch 「都知道了」 excludes the Leader whose task was interrupted; only the two solo sessions are acknowledged.
        #expect(Set(leaderSpec.acknowledgeableBatchKeys) == [soloRef.key, solo2Ref.key])
        #expect(leaderSpec.canAcknowledgeAll)
        #expect(leaderSpec.canResumeAll)

        // 1) Batch 都知道了 resolves both solos, leaves interrupted-task Leader untouched.
        do {
            let hubs = Hubs(testHubs: [(makeAccount(), f, true, false, nil)], defaults: makeDefaults())
            let err = await InterruptedDecisionSpec.perform(.acknowledgeAll, hubs: hubs, hubId: "h1", session: f.sessions[leaderRef.key]!, spec: leaderSpec)
            #expect(err == nil)
            #expect(hubs.hub("h1")?.fleet.sessions[soloRef.key]?.hasTrouble == false)
            #expect(hubs.hub("h1")?.fleet.sessions[solo2Ref.key]?.hasTrouble == false)
            #expect(hubs.hub("h1")?.fleet.sessions[leaderRef.key]?.isInterruptedTrouble == true)
            #expect(hubs.hub("h1")?.fleet.tasks["task-int-1"]?.state == .interrupted)
        }

        // 2) 标为完成 marks the Leader's task done and clears trouble.
        do {
            let hubs = Hubs(testHubs: [(makeAccount(), f, true, false, nil)], defaults: makeDefaults())
            let err = await InterruptedDecisionSpec.perform(.markDone, hubs: hubs, hubId: "h1", session: f.sessions[leaderRef.key]!, spec: leaderSpec)
            #expect(err == nil)
            #expect(hubs.hub("h1")?.fleet.sessions[leaderRef.key]?.hasTrouble == false)
            #expect(hubs.hub("h1")?.fleet.tasks["task-int-1"]?.state == .done)
        }

        // 3) 放弃 marks the Leader's task failed and clears trouble.
        do {
            let hubs = Hubs(testHubs: [(makeAccount(), f, true, false, nil)], defaults: makeDefaults())
            let err = await InterruptedDecisionSpec.perform(.abandon, hubs: hubs, hubId: "h1", session: f.sessions[leaderRef.key]!, spec: leaderSpec)
            #expect(err == nil)
            #expect(hubs.hub("h1")?.fleet.sessions[leaderRef.key]?.hasTrouble == false)
            #expect(hubs.hub("h1")?.fleet.tasks["task-int-1"]?.state == .failed)
        }
    }

    @Test func needYouAndDecisionSheetUseLightButtonsOnly() throws {
        let appleRoot = URL(fileURLWithPath: #filePath)
            .deletingLastPathComponent()
            .deletingLastPathComponent()
        for rel in ["Bonfire/UI/LayoutH/DecisionSheet.swift", "Bonfire/UI/TroubleViews.swift"] {
            let src = try String(contentsOf: appleRoot.appendingPathComponent(rel), encoding: .utf8)
            let codeOnly = src
                .split(separator: "\n", omittingEmptySubsequences: false)
                .filter { !$0.trimmingCharacters(in: .whitespaces).hasPrefix("//") }
                .joined(separator: "\n")
            #expect(!codeOnly.contains("borderedProminent"), "\(rel) must not use borderedProminent")
            #expect(!codeOnly.contains("answerStyle(primary: true)"), "\(rel) must use light buttons only")
        }
    }
}
