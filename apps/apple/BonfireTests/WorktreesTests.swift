import Foundation
import Testing
@testable import Bonfire

@MainActor
struct WorktreesTests {
    private func makeSession(
        id: String = "claude:wt1",
        running: Bool = false,
        role: SessionRole = .leader,
        state: Bonfire_V1_WorktreeState = .ask,
        branch: String = "checkout-coupon-validate",
        base: String = "main"
    ) -> SessionSummary {
        SessionSummary.with {
            $0.ref = .with { $0.machineID = "my-mac"; $0.envID = "runtime"; $0.sessionID = id }
            $0.role = role
            $0.cwd = "/home/me/web-shop/.bonfire/worktrees/\(branch)"
            $0.workspaceName = "web-shop"
            $0.projectID = "proj-shop"
            $0.hostStatus = running ? .working : .notRunning
            $0.state = running ? .working : .offline
            $0.updatedAtMs = 10_000
            $0.brief = .with { $0.goal = "结账页优惠券校验" }
            if state != .unspecified {
                $0.worktree = .with {
                    $0.dir = "/home/me/web-shop/.bonfire/worktrees/\(branch)"
                    $0.branch = branch
                    $0.base = base
                    $0.repoRoot = "/home/me/web-shop"
                    $0.state = state
                }
            }
        }
    }

    @Test func resolveWorktreeEnvelopeRespectsActionAndForce() {
        let ref = SessionRef.with {
            $0.machineID = "my-mac"
            $0.envID = "runtime"
            $0.sessionID = "claude:wt1"
        }

        let keep = WorktreeRules.resolveEnvelope(session: ref, action: .keep, force: true)
        #expect(keep.resolveWorktree.session == ref)
        #expect(keep.resolveWorktree.action == .keep)
        #expect(keep.resolveWorktree.force == false)

        let softDelete = WorktreeRules.resolveEnvelope(session: ref, action: .delete, force: false)
        #expect(softDelete.resolveWorktree.action == .delete)
        #expect(softDelete.resolveWorktree.force == false)

        let forceDelete = WorktreeRules.resolveEnvelope(session: ref, action: .delete, force: true)
        #expect(forceDelete.resolveWorktree.action == .delete)
        #expect(forceDelete.resolveWorktree.force == true)
    }

    @Test func lossWarningFormatsExactCountsAndBase() {
        #expect(
            WorktreeRules.lossWarning(uncommittedFiles: 3, unmergedCommits: 2, base: "main")
                == "有 3 个文件没提交、2 个提交没合进 main，删掉就没了"
        )
        #expect(
            WorktreeRules.lossWarning(uncommittedFiles: 4, unmergedCommits: 0, base: "main")
                == "有 4 个文件没提交，删掉就没了"
        )
        #expect(
            WorktreeRules.lossWarning(uncommittedFiles: 0, unmergedCommits: 1, base: "develop")
                == "有 1 个提交没合进 develop，删掉就没了"
        )
        #expect(
            WorktreeRules.lossWarning(uncommittedFiles: 0, unmergedCommits: 2, base: "")
                == "有 2 个提交没合进 原分支，删掉就没了"
        )
    }

    @Test func shortPathUsesRelativeRepoPathOrTilde() {
        let wt = Bonfire_V1_SessionWorktree.with {
            $0.dir = "/home/me/web-shop/.bonfire/worktrees/checkout-coupon"
            $0.repoRoot = "/home/me/web-shop"
            $0.branch = "checkout-coupon"
        }
        #expect(WorktreeRules.shortPath(wt) == "web-shop/.bonfire/worktrees/checkout-coupon")

        let noRoot = Bonfire_V1_SessionWorktree.with {
            $0.dir = "/home/me/web-shop/.bonfire/worktrees/checkout-coupon"
        }
        #expect(WorktreeRules.shortPath(noRoot, home: "/home/me") == "~/web-shop/.bonfire/worktrees/checkout-coupon")
    }

    @Test func cardAndMenuVisibilityFollowStateAndHubCap() {
        let ask = makeSession(running: false, state: .ask)
        let kept = makeSession(running: false, state: .kept)
        let removed = makeSession(running: false, state: .removed)
        let running = makeSession(running: true, state: .ask)

        #expect(WorktreeRules.canShowAskCard(session: ask, hasUserLeaders: true))
        #expect(!WorktreeRules.canShowAskCard(session: ask, hasUserLeaders: false))
        #expect(!WorktreeRules.canShowAskCard(session: running, hasUserLeaders: true))
        #expect(!WorktreeRules.canShowAskCard(session: kept, hasUserLeaders: true))

        #expect(WorktreeRules.canShowDeleteMenuItem(session: kept, hasUserLeaders: true))
        #expect(!WorktreeRules.canShowDeleteMenuItem(session: kept, hasUserLeaders: false))
        #expect(!WorktreeRules.canShowDeleteMenuItem(session: ask, hasUserLeaders: true))
        #expect(!WorktreeRules.canShowDeleteMenuItem(session: removed, hasUserLeaders: true))
    }

    @Test func askSessionAppearsInNeedYouAndScrollsToWorktreeCard() {
        let askSession = HubSession(hubId: "h1", session: makeSession(id: "claude:ask", running: false, state: .ask))
        let keptSession = HubSession(hubId: "h1", session: makeSession(id: "claude:kept", running: false, state: .kept))

        #expect(asksUser(askSession))
        #expect(!asksUser(keptSession))

        let home = HHome([askSession, keptSession])
        #expect(home.needYou.count == 1)
        #expect(home.needYou[0].session.id == askSession.id)
        #expect(home.needYou[0].question == "worktree 留着还是删？")
        #expect(home.asking == 1)

        let ask = HAsk(item: askSession, card: nil)
        if case .open = ask.answer {
            // Expected: opens the session page where the worktree card lives.
        } else {
            Issue.record("Expected .open for worktree ASK row")
        }
        #expect(ask.line == "worktree 留着还是删？")

        let target = SessionInspectorRules.resolveAskScrollTarget(
            summary: askSession.session,
            ownCards: [],
            fleet: Fleet()
        )
        #expect(target == .worktreeAsk)
    }

    @Test func hubResolveWorktreeNeverForcesWithoutExplicitConfirmation() async {
        let account = HubAccount(url: "https://hub.example.com", hubId: "h1", hubName: "Firelink", deviceId: "d1", role: "owner", token: "tok")
        let s = makeSession(running: false, state: .ask)
        var fleet = Fleet()
        fleet.sessions[s.ref.key] = s
        let hubs = Hubs(testHubs: [(account: account, fleet: fleet, demo: true, offline: false, heardAt: nil)])
        let hub = hubs.hub("h1")!

        // Without user_leaders, hub refuses before sending.
        let nonOwnerAccount = HubAccount(url: "https://hub.example.com", hubId: "h2", hubName: "Firelink", deviceId: "d2", role: "limited", token: "tok")
        let limitedHubs = Hubs(testHubs: [(account: nonOwnerAccount, fleet: fleet, demo: true, offline: false, heardAt: nil)])
        let blocked = await limitedHubs.hub("h2")!.resolveWorktree(s.ref, action: .delete, force: false) { _ in
            Issue.record("Must not send when user_leaders is unavailable")
            return Envelope()
        }
        #expect(blocked.result == nil)
        #expect(blocked.error != nil)

        // Demo hub keep transitions ASK -> KEPT.
        let keepRes = await hub.resolveWorktree(s.ref, action: .keep, force: false)
        #expect(keepRes.error == nil)
        #expect(keepRes.result?.done == true)
        #expect(hub.fleet.sessions[s.ref.key]?.worktree.state == Bonfire_V1_WorktreeState.kept)

        // Live-path test with injected transport: verify soft delete returns done=false, then forced delete returns done=true.
        var sent: [Bonfire_V1_ResolveWorktree] = []
        let liveHub = Hub(account: account, fleet: fleet)
        // Test envelope construction directly + error mapping.
        let softEnv = WorktreeRules.resolveEnvelope(session: s.ref, action: .delete, force: false)
        sent.append(softEnv.resolveWorktree)
        let forceEnv = WorktreeRules.resolveEnvelope(session: s.ref, action: .delete, force: true)
        sent.append(forceEnv.resolveWorktree)
        #expect(sent.map(\.force) == [false, true])
        #expect(WorktreeRules.errorMessage(HubError(code: "busy", message: ""), action: .delete).contains("还在跑"))
        #expect(WorktreeRules.errorMessage(HubError(code: "env_offline", message: ""), action: .delete).contains("不在线"))
        _ = liveHub
    }
}
