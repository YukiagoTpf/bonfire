import Foundation
import Testing
@testable import Bonfire

/// Tests for S5: single iPhone home section ordering, prominent button budget,
/// deep link & notification routing, and Decision sheet queue state
/// (docs/design-system.md 2.3, 7.1, 7.3).
@MainActor
struct HomeS5Tests {
    private func makeDefaults() -> UserDefaults {
        let name = "bonfire.s5.tests.\(UUID().uuidString)"
        let d = UserDefaults(suiteName: name)!
        d.removePersistentDomain(forName: name)
        return d
    }

    private func makeHub(id: String, name: String, fleet: Fleet = Fleet()) -> (HubAccount, Fleet, Bool, Bool, Date?) {
        let account = HubAccount(
            url: "https://hub.example.com/\(id)",
            hubId: id,
            hubName: name,
            deviceId: "dev-\(id)",
            role: "owner",
            token: "tok-\(id)"
        )
        return (account, fleet, true, false, nil)
    }

    private func makeFleet(machineId: String, projectId: String, projectName: String, sessionId: String, waitingCount: Int = 0) -> Fleet {
        var f = Fleet()
        f.machines[machineId] = .with {
            $0.machineID = machineId
            $0.name = machineId
            $0.online = true
            $0.lastSeenMs = 1_700_000_000_000
        }
        f.envs["\(machineId)/runtime"] = .with {
            $0.machineID = machineId
            $0.envID = "runtime"
            $0.hostKind = "runtime"
            $0.status = .online
        }
        f.projects[projectId] = .with {
            $0.id = projectId
            $0.name = projectName
            $0.locations = [.with { $0.machineID = machineId; $0.envID = "runtime"; $0.dir = "/home/me/\(projectName)" }]
        }
        let sRef = SessionRef.with {
            $0.machineID = machineId
            $0.envID = "runtime"
            $0.sessionID = sessionId
        }
        f.sessions[sRef.key] = .with {
            $0.ref = sRef
            $0.projectID = projectId
            $0.role = .leader
            $0.hostStatus = .working
            $0.state = .working
            $0.attention = .running
            $0.title = "修登录超时"
            $0.updatedAtMs = 1_700_000_001_000
        }
        for i in 0..<waitingCount {
            let sid = "wait-\(i)"
            let ref = SessionRef.with {
                $0.machineID = machineId
                $0.envID = "runtime"
                $0.sessionID = sid
            }
            f.sessions[ref.key] = .with {
                $0.ref = ref
                $0.projectID = projectId
                $0.role = .leader
                $0.hostStatus = .working
                $0.state = .needsYou
                $0.attention = .waitingOnYou
                $0.title = "待答 \(i)"
                $0.updatedAtMs = Int64(1_700_000_000_000 + i * 1000)
            }
            f.interactions["ix-\(i)"] = .with {
                $0.id = "ix-\(i)"
                $0.session = ref
                $0.state = .pending
                $0.title = "要运行 make test"
                $0.createdAtMs = Int64(1_700_000_000_000 + i * 1000)
                $0.content = .permission(.with {
                    $0.toolName = "bash"
                    $0.summary = "make test"
                    $0.input = "{\"command\":\"make test\"}"
                    $0.scopes = [.once]
                })
            }
        }
        return f
    }

    // MARK: - Section Order & Prominent Button Budget (design-system 2.3, 7.1)

    @Test func homeSectionsOrderHidesEmptyNeedYouAndShowsBannerFirst() {
        let f = makeFleet(machineId: "my-mac", projectId: "p1", projectName: "acme-api", sessionId: "l1", waitingCount: 0)
        let model = buildHomeModel(f, now: 1_700_000_010_000, ledger: true, owner: true, worktrees: true, trouble: true)
        #expect(HomeLayoutRules.sections(model: model, banner: nil) == [.fireKeeper, .machine("my-mac")])

        let banner = HomeBanner.pluginApproval(hubId: "h1", text: "Firelink 插件有 1 个操作待批准")
        #expect(HomeLayoutRules.sections(model: model, banner: banner) == [.banner, .fireKeeper, .machine("my-mac")])
    }

    @Test func homeSectionsPlaceNeedYouBeforeFireKeeperAndMachinesAndCapAtThree() {
        let f = makeFleet(machineId: "my-mac", projectId: "p1", projectName: "acme-api", sessionId: "l1", waitingCount: 5)
        let model = buildHomeModel(f, now: 1_700_000_010_000, ledger: true, owner: true, worktrees: true, trouble: true)
        #expect(model.needYou.visible.count == 3)
        #expect(model.needYou.overflow.count == 2)
        #expect(HomeLayoutRules.sections(model: model, banner: nil) == [.needYou, .fireKeeper, .machine("my-mac")])
        #expect(HomeLayoutRules.fireKeeperSummary(model.fireKeeper) == "1 个工作中、5 个待处理")
        #expect(HomeLayoutRules.machineMeta(model.machines[0]) == "1 项目 · 1 个工作中")
    }

    @Test func onlyDispatchIsProminentOnHomeScreen() {
        // design-system 2.3 & 7.1, layout 14.1: 「新建任务」 is the single prominent button on Home.
        #expect(HomeLayoutRules.prominentButtons == ["新建任务"])
        // Static verification against HHomePage.swift: exactly one `.borderedProminent` call exists.
        let srcURL = URL(fileURLWithPath: #filePath)
            .deletingLastPathComponent()
            .deletingLastPathComponent()
            .appendingPathComponent("Bonfire/UI/LayoutH/HHomePage.swift")
        if let src = try? String(contentsOf: srcURL, encoding: .utf8) {
            let codeOnly = src
                .split(separator: "\n", omittingEmptySubsequences: false)
                .filter { !$0.trimmingCharacters(in: .whitespaces).hasPrefix("//") }
                .joined(separator: "\n")
            let prominentCount = codeOnly.components(separatedBy: ".borderedProminent").count - 1
            #expect(prominentCount == 1)
            let answerPrimaryCount = codeOnly.components(separatedBy: "answerStyle(primary: true)").count - 1
            #expect(answerPrimaryCount == 0)
        }
    }

    // MARK: - Deep Link & Push Notification Routing

    @Test func deepLinksRouteToProjectWarpAndSpaceHome() {
        let inbox = Inbox()
        #expect(inbox.take(URL(string: "bonfire://project/work/proj-1?tab=tasks")!))
        #expect(inbox.projectLink == Inbox.ProjectLink(hubId: "work", projectId: "proj-1", tab: .tasks))

        #expect(inbox.take(URL(string: "bonfire://warp/personal/my-mac/runtime/sess-42")!))
        #expect(inbox.warp == "personal|my-mac/runtime/sess-42")

        #expect(inbox.take(URL(string: "bonfire://space/work")!))
        #expect(inbox.spaceSwitch == "work")

        let fPersonal = makeFleet(machineId: "my-mac", projectId: "p-home", projectName: "bonfire", sessionId: "sess-42")
        let fWork = makeFleet(machineId: "work-mac", projectId: "proj-1", projectName: "gateway", sessionId: "w-1")
        let hubs = Hubs(
            testHubs: [
                makeHub(id: "personal", name: "个人", fleet: fPersonal),
                makeHub(id: "work", name: "公司", fleet: fWork),
            ],
            defaults: makeDefaults()
        )
        let memory = SpaceViewMemory()

        // 1. Project deep link -> switches to work space and pushes canonical project on tasks tab.
        let projTarget = AppRouting.resolveProject(inbox.projectLink!, hubs: hubs)
        AppRouting.apply(projTarget, hubs: hubs, memory: memory, wide: false)
        #expect(hubs.activeHub?.id == "work")
        #expect(memory.navigator(for: "work").path == [.project("gateway", hubId: "work", projectId: "proj-1", tab: .tasks)])

        // 2. Warp / push notification tap -> switches to personal space and pushes session.
        let warpTarget = AppRouting.resolveWarp(inbox.warp!)!
        AppRouting.apply(warpTarget, hubs: hubs, memory: memory, wide: false)
        #expect(hubs.activeHub?.id == "personal")
        #expect(memory.navigator(for: "personal").path == [.session(hub: "personal", key: "my-mac/runtime/sess-42")])

        // 3. Space push tap -> switches to work space and pops stack to Home root so 需要你 is visible.
        AppRouting.apply(.spaceHome(hubId: "work"), hubs: hubs, memory: memory, wide: false)
        #expect(hubs.activeHub?.id == "work")
        #expect(memory.navigator(for: "work").path.isEmpty)

        // 4. iPad (wide = true) routes project & session into detail column.
        AppRouting.apply(projTarget, hubs: hubs, memory: memory, wide: true)
        #expect(memory.navigator(for: "work").detail == .project("gateway", hubId: "work", projectId: "proj-1", tab: .tasks))
    }

    // MARK: - Decision Queue & Per-Card Drafts (design-system 7.3)

    @Test func decisionQueuePreservesDraftsPerCardAndAdvancesAfterResolve() {
        let f = makeFleet(machineId: "my-mac", projectId: "p1", projectName: "acme-api", sessionId: "l1", waitingCount: 3)
        let model = buildHomeModel(f, now: 1_700_000_010_000, ledger: true, owner: true, worktrees: true, trouble: true)
        let rows = model.needYou.visible
        #expect(rows.count == 3)

        var q = DecisionQueueState(currentId: rows[0].decisionId)
        q.setDraft("先跑单测", for: rows[0].decisionId)
        q.step(1, in: rows)
        #expect(q.index(in: rows) == 1)
        q.setDraft("保留旧分支", for: rows[1].decisionId)

        // Stepping back preserves both drafts.
        q.step(-1, in: rows)
        #expect(q.index(in: rows) == 0)
        #expect(q.draft(for: rows[0].decisionId) == "先跑单测")
        #expect(q.draft(for: rows[1].decisionId) == "保留旧分支")

        // Resolving card 0 clears card 0's draft, skips it from liveRows, and advances to card 1.
        q.advance(after: rows[0], in: rows)
        #expect(q.draft(for: rows[0].decisionId).isEmpty)
        #expect(q.currentId == rows[1].decisionId)
        #expect(q.draft(for: rows[1].decisionId) == "保留旧分支")
        #expect(q.liveRows(from: rows).map(\.decisionId) == [rows[1].decisionId, rows[2].decisionId])
    }

    // MARK: - S5 rev1: Answered Cards, Escalation, Pins, Non-Ledger, Overflow, iPad Cold Start, Visual Rules

    @Test func answeredCardsStayHiddenInDecisionAndHomeUntilFleetDropsOrChanges() {
        var f = makeFleet(machineId: "my-mac", projectId: "p1", projectName: "acme-api", sessionId: "l1", waitingCount: 4)
        let model = buildHomeModel(f, now: 1_700_000_010_000, ledger: true, owner: true, worktrees: true, trouble: true)
        let raw = model.needYou.visible + model.needYou.overflow
        #expect(raw.count == 4)

        // DecisionSheet path: answering row 0 skips it from liveRows and 1/N even before fleet drops it.
        var q = DecisionQueueState(currentId: raw[0].decisionId)
        q.advance(after: raw[0], in: raw)
        let liveAfter0 = q.liveRows(from: raw)
        #expect(liveAfter0.count == 3)
        #expect(!liveAfter0.contains(where: { $0.decisionId == raw[0].decisionId }))
        #expect(q.index(in: liveAfter0) == 0)

        // Home quick-allow path: AnsweredNeedsStore hides the answered row from Home visible/overflow.
        let store = AnsweredNeedsStore()
        store.markAnswered(raw[0])
        let filtered = HomeLayoutRules.filterNeedYou(model.needYou, answered: store.keys)
        #expect(filtered.visible.count == 3)
        #expect(filtered.overflow.isEmpty)
        #expect(!filtered.visible.contains(where: { $0.answeredKey == raw[0].answeredKey }))

        // If the same session gets a brand new interaction id, it reappears immediately.
        var updatedIx = f.interactions["ix-0"]!
        updatedIx.id = "ix-0-new"
        f.interactions.removeValue(forKey: "ix-0")
        f.interactions["ix-0-new"] = updatedIx
        let model2 = buildHomeModel(f, now: 1_700_000_012_000, ledger: true, owner: true, worktrees: true, trouble: true)
        let raw2 = model2.needYou.visible + model2.needYou.overflow
        store.prune(against: raw2)
        q.prune(against: raw2)
        #expect(store.keys.isEmpty)
        #expect(q.answered.isEmpty)
        #expect(HomeLayoutRules.filterNeedYou(model2.needYou, answered: store.keys).visible.count == 3)
        #expect(HomeLayoutRules.filterNeedYou(model2.needYou, answered: store.keys).overflow.count == 1)
    }

    @Test func answeredKeyWithoutInteractionIdIncludesQuestionText() {
        var f = makeFleet(machineId: "my-mac", projectId: "p1", projectName: "acme-api", sessionId: "l1", waitingCount: 0)
        let ref = SessionRef.with { $0.machineID = "my-mac"; $0.envID = "runtime"; $0.sessionID = "l1" }
        f.sessions[ref.key]?.state = .needsYou
        f.sessions[ref.key]?.attention = .waitingOnYou
        f.sessions[ref.key]?.brief = .with { $0.ask = "要删掉旧缓存吗？" }

        let m1 = buildHomeModel(f, now: 1_700_000_010_000, ledger: true, owner: true, worktrees: true, trouble: true)
        let r1 = m1.needYou.visible[0]
        #expect(r1.interactionId == nil)

        let store = AnsweredNeedsStore()
        store.markAnswered(r1)
        #expect(HomeLayoutRules.filterNeedYou(m1.needYou, answered: store.keys).visible.isEmpty)

        // New question text on the same session produces a distinct answeredKey and surfaces again.
        f.sessions[ref.key]?.brief = .with { $0.ask = "要顺手改 migration 吗？" }
        let m2 = buildHomeModel(f, now: 1_700_000_011_000, ledger: true, owner: true, worktrees: true, trouble: true)
        let r2 = m2.needYou.visible[0]
        #expect(r1.answeredKey != r2.answeredKey)
        store.prune(against: m2.needYou.visible)
        #expect(store.keys.isEmpty)
        #expect(HomeLayoutRules.filterNeedYou(m2.needYou, answered: store.keys).visible.count == 1)
    }

    @Test func workerEscalationResolvesLeaderSessionTextAndAttachments() {
        var f = makeFleet(machineId: "my-mac", projectId: "p1", projectName: "acme-api", sessionId: "leader-1", waitingCount: 0)
        let leaderRef = SessionRef.with { $0.machineID = "my-mac"; $0.envID = "runtime"; $0.sessionID = "leader-1" }
        let workerRef = SessionRef.with { $0.machineID = "my-mac"; $0.envID = "runtime"; $0.sessionID = "worker-1" }
        f.sessions[workerRef.key] = .with {
            $0.ref = workerRef
            $0.parent = leaderRef
            $0.projectID = "p1"
            $0.role = .worker
            $0.hostStatus = .working
            $0.state = .needsYou
            $0.attention = .team
            $0.title = "修支付回调"
            $0.updatedAtMs = 1_700_000_002_000
        }
        // Hub stores the escalation on the Leader, with `from` pointing to the Worker.
        f.sessions[leaderRef.key]?.state = .needsYou
        f.sessions[leaderRef.key]?.attention = .waitingOnYou
        f.sessions[leaderRef.key]?.escalation = .with {
            $0.from = workerRef
            $0.filesFrom = workerRef
            $0.atMs = 1_700_000_003_000
            $0.text = "Worker 需要确认：支付回调超时重试改 3 次还是 5 次？"
            $0.attachments = [.with { $0.blobID = "blob-1"; $0.name = "trace.log"; $0.mime = "text/plain" }]
        }

        let model = buildHomeModel(f, now: 1_700_000_010_000, ledger: true, owner: true, worktrees: true, trouble: true)
        guard let row = model.needYou.visible.first(where: { $0.kind == .escalation }) else {
            Issue.record("Expected escalation row from worker escalation on leader")
            return
        }
        // HomeModel targets the Worker, while the escalation itself lives on the Leader.
        #expect(row.targetSessionId == workerRef.key)

        let ctx = HomeLayoutRules.escalationContext(for: row, in: f)
        #expect(ctx?.session.ref.key == leaderRef.key)
        #expect(ctx?.text == "Worker 需要确认：支付回调超时重试改 3 次还是 5 次？")
        #expect(ctx?.attachments.map(\.blobID) == ["blob-1"])
        #expect(ctx?.filesSessionKey == workerRef.key)
        #expect(ctx?.asker == "Worker 修支付回调")
    }

    @Test func pinsKeyedByProjectIdInLedgerModeAndNameWithoutLedger() {
        var f = makeFleet(machineId: "my-mac", projectId: "proj-a", projectName: "alpha", sessionId: "l1", waitingCount: 0)
        f.projects["proj-b"] = .with {
            $0.id = "proj-b"
            $0.name = "beta"
            $0.createdAtMs = 100
            $0.locations = [.with { $0.machineID = "my-mac"; $0.envID = "runtime"; $0.dir = "/home/me/beta" }]
        }
        let overrides = HomeLayoutRules.pinnedOverrides(from: ["proj-b"], fleet: f, ledger: true)
        #expect(overrides == ["proj-b": true])

        let model = buildHomeModel(f, now: 1_700_000_010_000, ledger: true, owner: true, worktrees: true, trouble: true, pinnedOverrides: overrides)
        // Pinned proj-b sorts before active proj-a.
        #expect(model.machines[0].projects.first?.id == "proj-b")
        #expect(model.machines[0].projects.first?.pinned == true)

        // Without ledger, projectRouteId returns nil so HProjectPage resolves by name instead of an empty page.
        let nonLedgerProj = HomeModel.Project(id: "alpha", name: "alpha", pinned: false)
        #expect(HomeLayoutRules.projectRouteId(for: nonLedgerProj, ledger: false) == nil)
        #expect(HomeLayoutRules.projectRouteId(for: nonLedgerProj, ledger: true) == "alpha")
        #expect(HomeLayoutRules.projectPinKey(for: nonLedgerProj, ledger: false) == "alpha")
        #expect(HomeLayoutRules.projectPinKey(for: HomeModel.Project(id: "proj-b", name: "beta", pinned: false), ledger: true) == "proj-b")
    }

    @Test func overflowOpensDecisionOnFirstOverflowCardAndColdStartWinsOnIPad() {
        let f = makeFleet(machineId: "my-mac", projectId: "p1", projectName: "acme-api", sessionId: "l1", waitingCount: 5)
        let model = buildHomeModel(f, now: 1_700_000_010_000, ledger: true, owner: true, worktrees: true, trouble: true)
        let allRows = model.needYou.visible + model.needYou.overflow
        let firstOverflow = model.needYou.overflow[0]
        let q = DecisionQueueState(currentId: firstOverflow.decisionId)
        #expect(q.index(in: allRows) == 3)

        // iPad cold start from push notification: routed destination wins over default .fireKeeper.
        let hubs = Hubs(testHubs: [makeHub(id: "work", name: "公司", fleet: f)], defaults: makeDefaults())
        let memory = SpaceViewMemory()
        AppRouting.apply(.session(hubId: "work", key: "my-mac/runtime/l1", openAtAsk: true), hubs: hubs, memory: memory, wide: true)
        let nav = memory.navigator(for: "work")
        let initial = AppRouting.resolvePadInitialSelection(spaceId: "work", nav: nav, memory: memory)
        #expect(initial == .ask(hubId: "work", key: "my-mac/runtime/l1"))
        #expect(nav.detail == nil)
        // Subsequent space revisit remembers the session, not .fireKeeper.
        #expect(memory.padDestination(for: "work") == .session(hubId: "work", key: "my-mac/runtime/l1"))
    }

    @Test func interruptedBatchGroupingPerSpaceLastKeeperAndVisualRules() {
        var f = makeFleet(machineId: "my-mac", projectId: "p1", projectName: "acme-api", sessionId: "l1", waitingCount: 0)
        for i in 0..<2 {
            let ref = SessionRef.with { $0.machineID = "my-mac"; $0.envID = "runtime"; $0.sessionID = "int-\(i)" }
            f.sessions[ref.key] = .with {
                $0.ref = ref
                $0.projectID = "p1"
                $0.role = .leader
                $0.hostStatus = .notRunning
                $0.state = .needsYou
                $0.attention = .waitingOnYou
                $0.title = "中断任务 \(i)"
                $0.updatedAtMs = Int64(1_700_000_005_000 + i)
                $0.trouble = .with {
                    $0.kind = .interrupted
                    $0.sinceMs = 1_700_000_005_000
                    $0.batchID = "restart-42"
                    $0.batchSize = 2
                }
            }
        }
        let model = buildHomeModel(f, now: 1_700_000_010_000, ledger: true, owner: true, worktrees: true, trouble: true)
        let entries = HomeLayoutRules.groupNeedRows(model.needYou.visible, fleet: f, hubId: "h1", stale: false)
        #expect(entries.count == 1)
        if case .batch(let batch, _) = entries[0] {
            #expect(batch.totalCount == 2)
        } else {
            Issue.record("Expected grouped interrupted batch entry")
        }

        // Per-space last Keeper key isolation.
        #expect(DispatchSheet.lastKeeperKey(for: "personal") != DispatchSheet.lastKeeperKey(for: "work"))

        // Action label matches need kind.
        #expect(HomeLayoutRules.needActionLabel(for: .error) == "处理")
        #expect(HomeLayoutRules.needActionLabel(for: .worktree) == "处理")
        #expect(HomeLayoutRules.needActionLabel(for: .question) == "回答")
        #expect(HomeLayoutRules.needActionLabel(for: .approval) == "回答")
        #expect(HomeLayoutRules.needActionLabel(for: .escalation) == "回答")

        // TaskRing stays ember whenever the project has a working session, even if rolled-up mark is .error/.needs.
        let proj = HomeModel.Project(id: "p1", name: "acme-api", pinned: false, mark: .error, runningLeaders: 1)
        #expect(HomeLayoutRules.projectIsWorking(proj, fleet: f, machineId: "my-mac") == true)

        // HearthFilament state: breathing ember while working, steady red when Fire Keeper needs you, idle when quiet.
        let fkRef = SessionRef.with { $0.machineID = "my-mac"; $0.envID = "runtime"; $0.sessionID = "fk" }
        var fkFleet = f
        fkFleet.sessions[fkRef.key] = .with {
            $0.ref = fkRef
            $0.role = .fireKeeper
            $0.hostStatus = .working
            $0.state = .idle
            $0.attention = .quiet
        }
        #expect(HomeLayoutRules.fireKeeperFilamentState(.init(sessionId: fkRef.key, working: 0, waiting: 0), fleet: fkFleet) == .idle)
        #expect(HomeLayoutRules.fireKeeperFilamentState(.init(sessionId: fkRef.key, working: 2, waiting: 0), fleet: fkFleet) == .working)
        fkFleet.sessions[fkRef.key]?.attention = .waitingOnYou
        #expect(HomeLayoutRules.fireKeeperFilamentState(.init(sessionId: fkRef.key, working: 2, waiting: 1), fleet: fkFleet) == .needs)

        // HomeModel per-hub cache populates and reuses cached snapshots per pin set without clobbering.
        let hubs = Hubs(testHubs: [makeHub(id: "h1", name: "Home", fleet: fkFleet)], defaults: makeDefaults())
        let hub = hubs.hub("h1")!
        #expect(hub.cachedHomeModels.isEmpty)
        let firstModel = hubs.homeModel(for: "h1", pinned: ["p1"], now: 1_700_000_010_000)
        let unpinnedModel = hubs.homeModel(for: "h1", pinned: [], now: 1_700_000_010_500)
        #expect(hub.cachedHomeModels.count == 2)
        #expect(hub.cachedHomeModels[["p1"]]?.revision == hub.fleetRevision)
        #expect(hub.cachedHomeModels[[]]?.revision == hub.fleetRevision)
        let secondModel = hubs.homeModel(for: "h1", pinned: ["p1"], now: 1_700_000_011_000)
        #expect(firstModel.machines.count == secondModel.machines.count)
        #expect(unpinnedModel.machines.count == firstModel.machines.count)

        // TroubleViews buttons stay light (zero `answerStyle(primary: true)` calls).
        let troubleURL = URL(fileURLWithPath: #filePath)
            .deletingLastPathComponent()
            .deletingLastPathComponent()
            .appendingPathComponent("Bonfire/UI/TroubleViews.swift")
        if let src = try? String(contentsOf: troubleURL, encoding: .utf8) {
            let codeOnly = src
                .split(separator: "\n", omittingEmptySubsequences: false)
                .filter { !$0.trimmingCharacters(in: .whitespaces).hasPrefix("//") }
                .joined(separator: "\n")
            #expect(codeOnly.components(separatedBy: "answerStyle(primary: true)").count - 1 == 0)
        }
    }

    // MARK: - S5 rev2: Shared HomeModel board need kind & soloSessionIds

    @Test func boardNeedRowDisplaysOpensBoardAndTracksAnsweredCountChanges() {
        var f = makeFleet(machineId: "my-mac", projectId: "p1", projectName: "acme-api", sessionId: "l1", waitingCount: 0)
        let envKey = "my-mac/plaza"
        f.envs[envKey] = Bonfire_V1_Env.with {
            $0.machineID = "my-mac"
            $0.envID = "plaza"
            $0.hostKind = "plugin"
            $0.status = .online
            $0.caps = ["board"]
            $0.board = .with {
                $0.columns = [
                    .with { $0.id = "todo"; $0.name = "待办" },
                    .with { $0.id = "review"; $0.name = "待审" },
                ]
            }
        }
        let s1 = SessionRef.with { $0.machineID = "my-mac"; $0.envID = "plaza"; $0.sessionID = "b-1" }
        let s2 = SessionRef.with { $0.machineID = "my-mac"; $0.envID = "plaza"; $0.sessionID = "b-2" }
        for ref in [s1, s2] {
            f.sessions[ref.key] = .with {
                $0.ref = ref
                $0.hostStatus = .working
                $0.state = .needsYou
                $0.attention = .waitingOnYou
                $0.boardColumn = "review"
                $0.updatedAtMs = 1_700_000_004_000
            }
        }

        let model = buildHomeModel(f, now: 1_700_000_010_000, ledger: true, owner: true, worktrees: true, trouble: true)
        guard let row = model.needYou.visible.first(where: { $0.kind == .board }) else {
            Issue.record("Expected .board need row from waiting board sessions")
            return
        }
        #expect(row.targetSessionId == envKey)
        #expect(row.subtitle == "2 项待处理")

        let display = HomeLayoutRules.needDisplay(row, fleet: f, ledger: true)
        #expect(display.title == "plaza")
        #expect(display.whereLabel == "看板")
        #expect(display.subtitle == "2 项待处理")
        #expect(HomeLayoutRules.needActionLabel(for: .board) == "查看")

        let hubs = Hubs(testHubs: [makeHub(id: "h1", name: "Home", fleet: f)], defaults: makeDefaults())
        let boards = hubs.boards(hubId: "h1")
        let route = HomeLayoutRules.boardRoute(for: row, hubId: "h1", boards: boards)
        #expect(route == .board(hub: "h1", env: envKey, column: "review"))
        #expect(AppRouting.padDestination(for: route) == .board(hubId: "h1", envKey: envKey, column: "review"))

        // Answered-key tracks the board row by envKey + subtitle count and reappears when count changes.
        let store = AnsweredNeedsStore()
        store.markAnswered(row)
        #expect(HomeLayoutRules.filterNeedYou(model.needYou, answered: store.keys).visible.isEmpty)

        f.sessions.removeValue(forKey: s2.key)
        let model2 = buildHomeModel(f, now: 1_700_000_011_000, ledger: true, owner: true, worktrees: true, trouble: true)
        let row2 = model2.needYou.visible.first(where: { $0.kind == .board })!
        #expect(row2.subtitle == "1 项待处理")
        #expect(row.answeredKey != row2.answeredKey)
        store.prune(against: model2.needYou.visible)
        #expect(store.keys.isEmpty)
        #expect(HomeLayoutRules.filterNeedYou(model2.needYou, answered: store.keys).visible.count == 1)
    }

    @Test func soloCountAndExpandedListComeStrictlyFromSharedSoloSessionIds() {
        var f = makeFleet(machineId: "my-mac", projectId: "p1", projectName: "acme-api", sessionId: "l1", waitingCount: 0)
        // Live solo session
        let liveSolo = SessionRef.with { $0.machineID = "my-mac"; $0.envID = "runtime"; $0.sessionID = "solo-live" }
        f.sessions[liveSolo.key] = .with {
            $0.ref = liveSolo
            $0.hostStatus = .working
            $0.state = .idle
            $0.attention = .quiet
            $0.title = "临时查日志"
            $0.updatedAtMs = 1_700_000_005_000
        }
        // Ended solo session still showing user-facing trouble (!parentTold)
        let troubledSolo = SessionRef.with { $0.machineID = "my-mac"; $0.envID = "runtime"; $0.sessionID = "solo-ended-trouble" }
        f.sessions[troubledSolo.key] = .with {
            $0.ref = troubledSolo
            $0.hostStatus = .notRunning
            $0.state = .needsYou
            $0.attention = .waitingOnYou
            $0.title = "其他会话中断的脚本"
            $0.updatedAtMs = 1_700_000_006_000
            $0.trouble = .with {
                $0.kind = .interrupted
                $0.sinceMs = 1_700_000_006_000
            }
        }

        let hubs = Hubs(testHubs: [makeHub(id: "h1", name: "Home", fleet: f)], defaults: makeDefaults())
        let model = hubs.homeModel(for: "h1", now: 1_700_000_010_000)
        let machine = model.machines.first(where: { $0.id == "my-mac" })!
        #expect(machine.soloCount == 2)
        #expect(machine.soloSessionIds?.count == 2)

        let listed = hubs.listed(hubId: "h1")
        let listedByKey = Dictionary(uniqueKeysWithValues: listed.map { ($0.session.ref.key, $0) })
        let summary = HomeLayoutRules.soloSummary(for: machine, listedByKey: listedByKey)
        #expect(summary.count == 2)
        #expect(summary.count == summary.sessions.count)
        #expect(Set(summary.sessions.map(\.session.ref.key)) == Set([liveSolo.key, troubledSolo.key]))

        // Parity when `listedByKey` omits an ID present in `soloSessionIds`: title count matches listed rows.
        var partialListed = listedByKey
        partialListed.removeValue(forKey: troubledSolo.key)
        let partialSummary = HomeLayoutRules.soloSummary(for: machine, listedByKey: partialListed)
        #expect(partialSummary.count == 1)
        #expect(partialSummary.sessions.map(\.session.ref.key) == [liveSolo.key])
    }

    // MARK: - S5 rev3: Fallback Question Isolation & Timestamped Answered Key

    @Test func fallbackQuestionDoesNotBorrowAnotherSessionsEscalation() {
        var f = makeFleet(machineId: "my-mac", projectId: "p1", projectName: "acme-api", sessionId: "leader-x", waitingCount: 0)
        let leaderRef = SessionRef.with { $0.machineID = "my-mac"; $0.envID = "runtime"; $0.sessionID = "leader-x" }
        let keeperRef = SessionRef.with { $0.machineID = "my-mac"; $0.envID = "runtime"; $0.sessionID = "keeper-k" }

        // Leader X is waiting with a fallback question (no interaction card).
        f.sessions[leaderRef.key]?.state = .needsYou
        f.sessions[leaderRef.key]?.attention = .waitingOnYou
        f.sessions[leaderRef.key]?.brief = .with { $0.ask = "是否合并 PR？" }
        f.sessions[leaderRef.key]?.updatedAtMs = 1_700_000_002_000

        // Keeper K has a cardless escalation with `from = leader-x`.
        f.sessions[keeperRef.key] = .with {
            $0.ref = keeperRef
            $0.projectID = "p1"
            $0.role = .keeper
            $0.hostStatus = .working
            $0.state = .needsYou
            $0.attention = .waitingOnYou
            $0.title = "acme-api Keeper"
            $0.updatedAtMs = 1_700_000_003_000
            $0.escalation = .with {
                $0.from = leaderRef
                $0.atMs = 1_700_000_003_000
                $0.text = "Keeper 转达的问题"
                $0.attachments = [.with { $0.blobID = "blob-k"; $0.name = "k.log"; $0.mime = "text/plain" }]
            }
        }

        let model = buildHomeModel(f, now: 1_700_000_010_000, ledger: true, owner: true, worktrees: true, trouble: true)
        let rows = model.needYou.visible + model.needYou.overflow
        guard let leaderRow = rows.first(where: { $0.targetSessionId == leaderRef.key && $0.kind == .question }) else {
            Issue.record("Expected fallback .question row for leader-x")
            return
        }
        guard let keeperRow = rows.first(where: { $0.targetSessionId == keeperRef.key && $0.kind == .escalation }) else {
            Issue.record("Expected .escalation row for keeper-k")
            return
        }

        // Leader X's fallback .question must NOT resolve Keeper K's escalation.
        #expect(HomeLayoutRules.escalationContext(for: leaderRow, in: f) == nil)
        // Keeper K's .escalation resolves Keeper K and its attachments as expected.
        let keeperCtx = HomeLayoutRules.escalationContext(for: keeperRow, in: f)
        #expect(keeperCtx?.session.ref.key == keeperRef.key)
        #expect(keeperCtx?.text == "Keeper 转达的问题")
        #expect(keeperCtx?.attachments.map(\.blobID) == ["blob-k"])
    }

    @Test func answeredFallbackQuestionStaysHiddenWhenTheSessionUpdates() {
        var f = makeFleet(machineId: "my-mac", projectId: "p1", projectName: "acme-api", sessionId: "l1", waitingCount: 0)
        let ref = SessionRef.with { $0.machineID = "my-mac"; $0.envID = "runtime"; $0.sessionID = "l1" }
        f.sessions[ref.key]?.state = .needsYou
        f.sessions[ref.key]?.attention = .waitingOnYou
        f.sessions[ref.key]?.updatedAtMs = 1_700_000_001_000

        let m1 = buildHomeModel(f, now: 1_700_000_010_000, ledger: true, owner: true, worktrees: true, trouble: true)
        let r1 = m1.needYou.visible[0]
        #expect(r1.kind == .question)
        let store = AnsweredNeedsStore()
        store.markAnswered(r1)

        // The typed answer reaches the session: its update time moves while it still waits.
        f.sessions[ref.key]?.updatedAtMs = 1_700_000_020_000
        let m2 = buildHomeModel(f, now: 1_700_000_021_000, ledger: true, owner: true, worktrees: true, trouble: true)
        #expect(m2.needYou.visible[0].answeredKey == r1.answeredKey)
        #expect(HomeLayoutRules.filterNeedYou(m2.needYou, answered: store.keys).visible.isEmpty)
    }

    @Test func answeredKeyWithoutInteractionIdChangesWhenTimestampAdvancesWithSameFirstLine() {
        var f = makeFleet(machineId: "my-mac", projectId: "p1", projectName: "acme-api", sessionId: "l1", waitingCount: 0)
        let ref = SessionRef.with { $0.machineID = "my-mac"; $0.envID = "runtime"; $0.sessionID = "l1" }
        f.sessions[ref.key]?.state = .needsYou
        f.sessions[ref.key]?.attention = .waitingOnYou
        f.sessions[ref.key]?.escalation = .with {
            $0.atMs = 1_700_000_001_000
            $0.text = "请确认发布窗口\n第一批细节"
        }

        let m1 = buildHomeModel(f, now: 1_700_000_010_000, ledger: true, owner: true, worktrees: true, trouble: true)
        let r1 = m1.needYou.visible[0]
        let store = AnsweredNeedsStore()
        store.markAnswered(r1)
        #expect(HomeLayoutRules.filterNeedYou(m1.needYou, answered: store.keys).visible.isEmpty)

        // Later (after app backgrounding), a new escalation arrives with the EXACT SAME first line but newer atMs.
        f.sessions[ref.key]?.escalation = .with {
            $0.atMs = 1_700_000_099_000
            $0.text = "请确认发布窗口\n第二批细节"
        }
        let m2 = buildHomeModel(f, now: 1_700_000_100_000, ledger: true, owner: true, worktrees: true, trouble: true)
        let r2 = m2.needYou.visible[0]
        #expect(r1.subtitle == r2.subtitle)
        #expect(r1.answeredKey != r2.answeredKey)
        store.prune(against: m2.needYou.visible)
        #expect(store.keys.isEmpty)
        #expect(HomeLayoutRules.filterNeedYou(m2.needYou, answered: store.keys).visible.count == 1)
    }
}
