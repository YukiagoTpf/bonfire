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

        let banner = HomeBanner.pluginApproval(hubId: "h1", text: "Firelink 插件要你批准 1 个操作")
        #expect(HomeLayoutRules.sections(model: model, banner: banner) == [.banner, .fireKeeper, .machine("my-mac")])
    }

    @Test func homeSectionsPlaceNeedYouBeforeFireKeeperAndMachinesAndCapAtThree() {
        let f = makeFleet(machineId: "my-mac", projectId: "p1", projectName: "acme-api", sessionId: "l1", waitingCount: 5)
        let model = buildHomeModel(f, now: 1_700_000_010_000, ledger: true, owner: true, worktrees: true, trouble: true)
        #expect(model.needYou.visible.count == 3)
        #expect(model.needYou.overflow.count == 2)
        #expect(HomeLayoutRules.sections(model: model, banner: nil) == [.needYou, .fireKeeper, .machine("my-mac")])
        #expect(HomeLayoutRules.fireKeeperSummary(model.fireKeeper) == "1 个在跑 · 5 个等你")
        #expect(HomeLayoutRules.machineMeta(model.machines[0]) == "1 项目 · 1 在跑")
    }

    @Test func onlyDispatchIsProminentOnHomeScreen() {
        // design-system 2.3 & 7.1: 「派活」 is the single prominent button on Home.
        #expect(HomeLayoutRules.prominentButtons == ["派活"])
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

        // Resolving card 0 clears card 0's draft and advances to card 1.
        q.advance(after: rows[0].decisionId, in: rows)
        #expect(q.draft(for: rows[0].decisionId).isEmpty)
        #expect(q.currentId == rows[1].decisionId)
        #expect(q.draft(for: rows[1].decisionId) == "保留旧分支")
    }
}
