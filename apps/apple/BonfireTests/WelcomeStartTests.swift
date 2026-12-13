import Foundation
import Testing
@testable import Bonfire

@MainActor
struct WelcomeStartTests {
    @Test func creationHeadingFollowsRole() {
        #expect(WelcomeStartRules.heading(projectName: "", role: .leader) == "新建任务")
        #expect(WelcomeStartRules.heading(projectName: " ", role: .session) == "新建会话")
        #expect(WelcomeStartRules.heading(projectName: "Lab", role: .leader) == "在 Lab 里做什么？")
    }

    @Test func workerTransportNegotiatesCapability() {
        #expect(HubLink.clientCapabilities.contains("user_workers"))
    }

    @Test func workerTransportPreservesLeaderAndRetryID() async throws {
        let parent = Bonfire_V1_SessionRef.with {
            $0.machineID = "lab"
            $0.envID = "runtime"
            $0.sessionID = "leader"
        }
        let request = Bonfire_V1_StartSession.with {
            $0.requestID = "same"
            $0.prompt = "test"
            $0.worktree.branch = "tests"
        }
        let worker = try await Hub.startWorker(under: parent, request: request, supported: true) { body, timeout in
            let sent = body.startSession
            #expect(sent.machineID == "lab" && sent.envID == "runtime")
            #expect(sent.parentSessionID == "leader" && sent.role == .worker)
            #expect(sent.requestID == "same" && sent.effectID.isEmpty)
            #expect(sent.prompt == "test" && sent.worktree.branch == "tests")
            #expect(timeout == .seconds(150))
            return .with { $0.sessionSummary.parent = parent }
        }
        #expect(worker.parent == parent)
        do {
            _ = try await Hub.startWorker(under: parent, request: request, supported: false) { _, _ in
                Issue.record("sent an unsupported Worker request")
                return .init()
            }
            Issue.record("missing capability did not fail")
        } catch let error as HubError {
            #expect(error.code == "unsupported")
        }
    }

    private func fixedDate(month: Int, day: Int) -> Date {
        var comps = DateComponents()
        comps.calendar = Calendar(identifier: .gregorian)
        comps.timeZone = TimeZone(secondsFromGMT: 0)
        comps.year = 2026
        comps.month = month
        comps.day = day
        comps.hour = 12
        return comps.date!
    }

    private func freshPrefs() -> WelcomePrefs {
        let suite = "app.bonfire.tests.welcome.\(UUID().uuidString)"
        let defaults = UserDefaults(suiteName: suite)!
        return WelcomePrefs(defaults: defaults, storageKey: "prefs")
    }

    // MARK: - Branch rule A

    @Test func branchRuleAExtractsAsciiWordsDropsStopwordsAndCaps() {
        let utc = TimeZone(secondsFromGMT: 0)!
        let date = fixedDate(month: 12, day: 9)

        let slug = WelcomeStartRules.branchName(
            prompt: "Fix the login timeout in auth middleware\nsecond line ignored",
            role: .leader,
            date: date,
            timeZone: utc,
            fallbackHex: "a3f9"
        )
        #expect(slug == "fix-login-timeout")

        // Mixed Chinese and ASCII keeps ASCII words only.
        let mixed = WelcomeStartRules.branchName(
            prompt: "给 checkout 页面加 coupon validate 逻辑",
            role: .leader,
            date: date,
            timeZone: utc,
            fallbackHex: "a3f9"
        )
        #expect(mixed == "checkout-coupon-validate")

        // Max 28 chars: drops a third word that would overflow 28 chars.
        let capped = WelcomeStartRules.branchName(
            prompt: "refactor authentication middleware validation",
            role: .leader,
            date: date,
            timeZone: utc,
            fallbackHex: "a3f9"
        )
        #expect(capped == "refactor-authentication")
        #expect(capped.count <= 28)

        // Single word longer than 28 chars is truncated to 28.
        let singleLong = WelcomeStartRules.branchName(
            prompt: "supercalifragilisticexpialidocious1234",
            role: .session,
            date: date,
            timeZone: utc,
            fallbackHex: "beef"
        )
        #expect(singleLong.count == 28)
        #expect(singleLong == "supercalifragilisticexpialid")
    }

    @Test func branchRuleAFallsBackToRoleDateHexWhenNoAsciiWordsRemain() {
        let utc = TimeZone(secondsFromGMT: 0)!
        let date = fixedDate(month: 12, day: 9)

        let leader = WelcomeStartRules.branchName(
            prompt: "给结账页加上优惠券输入和校验",
            role: .leader,
            date: date,
            timeZone: utc,
            fallbackHex: "A3F9"
        )
        #expect(leader == "leader-1209-a3f9")

        // Stopwords-only English also falls back using the draft's fixed hex.
        let session = WelcomeStartRules.branchName(
            prompt: "the and for to with in",
            role: .session,
            date: date,
            timeZone: utc,
            fallbackHex: "0f4c"
        )
        #expect(session == "session-1209-0f4c")

        // Empty prompt falls back cleanly.
        let empty = WelcomeStartRules.branchName(
            prompt: "   \n  ",
            role: .leader,
            date: date,
            timeZone: utc,
            fallbackHex: "1234"
        )
        #expect(empty == "leader-1209-1234")
    }

    @Test func worktreePathPreviewReplacesSlashesAndShortensHome() {
        let path = WelcomeStartRules.worktreePathPreview(
            repoRoot: "/home/me/web-shop/",
            branch: "feat/coupon-check",
            home: "/home/me"
        )
        #expect(path == "~/web-shop/.bonfire/worktrees/feat-coupon-check")
    }

    // MARK: - Remembered choices & drafts

    @Test func remembersRoleWorktreeAgentAndDraftSeparately() {
        let suite = "app.bonfire.tests.welcome.persist.\(UUID().uuidString)"
        let defaults = UserDefaults(suiteName: suite)!
        let p1 = WelcomePrefs(defaults: defaults, storageKey: "prefs")

        let projA = WelcomeStartRules.projectKey(hubId: "h1", machineId: "my-mac", envId: "runtime", cwd: "/home/me/a", projectId: "proj-a")
        let projB = WelcomeStartRules.projectKey(hubId: "h1", machineId: "my-mac", envId: "runtime", cwd: "/home/me/b", projectId: "proj-b")
        let macClaude = WelcomeStartRules.agentComputerKey(hubId: "h1", machineId: "my-mac", agent: "claude", launcher: "claude")
        let pcClaude = WelcomeStartRules.agentComputerKey(hubId: "h1", machineId: "my-pc", agent: "claude", launcher: "claude")

        // Defaults before anything saved: ON for Leader, OFF for session, OFF for non-git.
        #expect(p1.initialWorktree(for: projA, role: .leader, isGit: true) == true)
        #expect(p1.initialWorktree(for: projA, role: .session, isGit: true) == false)
        #expect(p1.initialWorktree(for: projA, role: .leader, isGit: false) == false)

        p1.setRole(.session, for: projA)
        p1.setWorktree(false, for: projA)
        p1.setWorktree(true, for: projB)
        p1.setDraft("draft for A", for: projA)
        p1.setDraft("draft for B", for: projB)
        p1.setAgentChoice(model: "claude-opus-5-5", effort: "high", for: macClaude)
        p1.setAgentChoice(model: "claude-sonnet-5-5", effort: "low", for: pcClaude)

        // Reload from UserDefaults to verify persistence.
        let p2 = WelcomePrefs(defaults: defaults, storageKey: "prefs")
        #expect(p2.role(for: projA) == .session)
        #expect(p2.role(for: projB) == nil)
        #expect(p2.initialWorktree(for: projA, role: .leader, isGit: true) == false)
        #expect(p2.initialWorktree(for: projB, role: .session, isGit: true) == true)
        // Role switch to Leader respects project's explicit OFF preference; switching to session turns OFF.
        #expect(p2.worktreeAfterRoleSwitch(for: projA, nextRole: .leader, isGit: true) == false)
        #expect(p2.worktreeAfterRoleSwitch(for: projB, nextRole: .session, isGit: true) == false)
        #expect(p2.worktreeAfterRoleSwitch(for: projB, nextRole: .leader, isGit: true) == true)
        #expect(p2.worktreeAfterRoleSwitch(for: projB, nextRole: .leader, isGit: false) == false)

        #expect(p2.draft(for: projA) == "draft for A")
        #expect(p2.draft(for: projB) == "draft for B")
        p2.clearDraft(for: projA)
        #expect(p2.draft(for: projA).isEmpty)
        #expect(p2.draft(for: projB) == "draft for B")

        #expect(p2.agentChoice(for: macClaude) == .init(model: "claude-opus-5-5", effort: "high"))
        #expect(p2.agentChoice(for: pcClaude) == .init(model: "claude-sonnet-5-5", effort: "low"))
    }

    // MARK: - Caps gating

    @Test func clientHelloAnnouncesUserLeadersAndGatesHubAndEnvCaps() {
        #expect(HubLink.clientCapabilities.contains("user_leaders"))

        #expect(WelcomeStartRules.canUseUserLeaders(isOnline: true, role: "owner", capabilities: ["user_leaders"]))
        #expect(!WelcomeStartRules.canUseUserLeaders(isOnline: false, role: "owner", capabilities: ["user_leaders"]))
        #expect(!WelcomeStartRules.canUseUserLeaders(isOnline: true, role: "limited", capabilities: ["user_leaders"]))
        #expect(!WelcomeStartRules.canUseUserLeaders(isOnline: true, role: "owner", capabilities: ["ledger"]))

        let rtWithWt = Bonfire_V1_Env.with {
            $0.machineID = "my-mac"
            $0.envID = "runtime"
            $0.hostKind = "runtime"
            $0.status = .online
            $0.caps = ["start", "worktrees"]
        }
        let rtNoWt = Bonfire_V1_Env.with {
            $0.machineID = "my-mac"
            $0.envID = "runtime"
            $0.hostKind = "runtime"
            $0.status = .online
            $0.caps = ["start"]
        }
        var offlineWt = rtWithWt
        offlineWt.status = .offline

        #expect(EnvCaps(rtWithWt).worktrees == true)
        #expect(EnvCaps(rtNoWt).worktrees == false)
        #expect(EnvCaps(nil).worktrees == false)
        #expect(WelcomeStartRules.supportsWorktrees(hubHasUserLeaders: true, env: rtWithWt) == true)
        #expect(WelcomeStartRules.supportsWorktrees(hubHasUserLeaders: false, env: rtWithWt) == false)
        #expect(WelcomeStartRules.supportsWorktrees(hubHasUserLeaders: true, env: rtNoWt) == false)
        #expect(WelcomeStartRules.supportsWorktrees(hubHasUserLeaders: true, env: offlineWt) == false)
    }

    // MARK: - Request building

    @Test func buildStartRequestSetsLeaderTaskTitleAndWorktreeWhenSupported() {
        let req = WelcomeStartRules.buildStartRequest(
            machineId: "my-mac",
            envId: "runtime",
            cwd: "/home/me/web-shop",
            launcher: "claude",
            prompt: "给结账页加上优惠券输入和校验支持满减\n详细说明第二行",
            model: "claude-opus-5-5",
            effort: "high",
            permissionMode: "default",
            role: .leader,
            hubHasUserLeaders: true,
            envSupportsWorktrees: true,
            worktreeEnabled: true,
            worktreeBranch: "checkout-coupon-validate",
            worktreeBase: "main"
        )
        #expect(UUID(uuidString: req.requestID) != nil)
        #expect(req.effectID.isEmpty)
        #expect(req.role == .leader)
        #expect(req.taskTitle == "给结账页加上优惠券输入和")
        #expect(req.taskTitle.count == 12)
        #expect(req.hasWorktree)
        #expect(req.worktree.branch == "checkout-coupon-validate")
        #expect(req.worktree.base == "main")
    }

    @Test func buildStartRequestGatesOutRoleAndWorktreeWithoutCaps() {
        let noHubCap = WelcomeStartRules.buildStartRequest(
            machineId: "my-mac",
            envId: "runtime",
            cwd: "/home/me/web-shop",
            launcher: "claude",
            prompt: "Fix login",
            role: .leader,
            hubHasUserLeaders: false,
            envSupportsWorktrees: true,
            worktreeEnabled: true,
            worktreeBranch: "fix-login",
            worktreeBase: "main"
        )
        #expect(noHubCap.role == .unspecified)
        #expect(noHubCap.taskTitle.isEmpty)
        #expect(!noHubCap.hasWorktree)

        let noEnvCap = WelcomeStartRules.buildStartRequest(
            machineId: "my-mac",
            envId: "runtime",
            cwd: "/home/me/web-shop",
            launcher: "claude",
            prompt: "Fix login",
            role: .leader,
            hubHasUserLeaders: true,
            envSupportsWorktrees: false,
            worktreeEnabled: true,
            worktreeBranch: "fix-login",
            worktreeBase: "main"
        )
        #expect(noEnvCap.role == .leader)
        #expect(noEnvCap.taskTitle == "Fix login")
        #expect(!noEnvCap.hasWorktree)

        let plainSession = WelcomeStartRules.buildStartRequest(
            machineId: "my-mac",
            envId: "runtime",
            cwd: "/home/me/web-shop",
            launcher: "claude",
            prompt: "Inspect logs",
            role: .session,
            hubHasUserLeaders: true,
            envSupportsWorktrees: true,
            worktreeEnabled: false,
            worktreeBranch: "inspect-logs",
            worktreeBase: "main"
        )
        #expect(plainSession.role == .unspecified)
        #expect(plainSession.taskTitle.isEmpty)
        #expect(!plainSession.hasWorktree)
    }

    // MARK: - Warning condition

    @Test func mainCheckoutWarningMatchesOnlyRunningLeaderInMainCheckout() {
        func makeLeader(
            id: String,
            cwd: String,
            running: Bool = true,
            projectId: String = "proj-acme",
            machine: String = "my-mac",
            env: String = "runtime",
            wtDir: String = "",
            goal: String = "修登录超时"
        ) -> HubSession {
            let s = SessionSummary.with {
                $0.ref = .with { $0.machineID = machine; $0.envID = env; $0.sessionID = "claude:\(id)" }
                $0.role = .leader
                $0.cwd = cwd
                $0.projectID = projectId
                $0.hostStatus = running ? .working : .notRunning
                $0.state = running ? .working : .offline
                $0.brief = .with { $0.goal = goal }
                if !wtDir.isEmpty {
                    $0.worktree = .with { $0.dir = wtDir; $0.branch = "fix-x"; $0.state = .active }
                }
            }
            return HubSession(hubId: "h1", session: s)
        }

        let worktreeLeader = makeLeader(
            id: "wt1",
            cwd: "/home/me/acme-api/.bonfire/worktrees/fix-x",
            wtDir: "/home/me/acme-api/.bonfire/worktrees/fix-x"
        )
        let endedLeader = makeLeader(id: "end1", cwd: "/home/me/acme-api", running: false)
        let otherMachine = makeLeader(id: "pc1", cwd: "/home/me/acme-api", machine: "my-pc")
        let mainLeader = makeLeader(id: "main1", cwd: "/home/me/acme-api", goal: "修登录超时")

        // No conflict when only worktree, ended, or other-machine leaders exist.
        let none = WelcomeStartRules.mainCheckoutLeaderConflict(
            sessions: [worktreeLeader, endedLeader, otherMachine],
            hubId: "h1",
            machineId: "my-mac",
            fsKey: MachineFilesystem.native,
            projectId: "proj-acme",
            mainCwd: "/home/me/acme-api"
        )
        #expect(none == nil)

        // Conflict triggers when a running Leader is on the main checkout.
        let hit = WelcomeStartRules.mainCheckoutLeaderConflict(
            sessions: [worktreeLeader, mainLeader],
            hubId: "h1",
            machineId: "my-mac",
            fsKey: MachineFilesystem.native,
            projectId: "proj-acme",
            mainCwd: "/home/me/acme-api"
        )
        #expect(hit?.id == mainLeader.id)
        #expect(
            WelcomeStartRules.mainCheckoutWarningText(leaderGoal: hit?.goal ?? "")
                == "Leader「修登录超时」正在主目录里运行，不开 worktree 会共用同一份文件"
        )
    }
}
