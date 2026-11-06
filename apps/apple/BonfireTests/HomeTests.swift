import Foundation
import Testing
@testable import Bonfire

struct HomeTests {
    private func session(_ id: String, _ state: SessionState, at: Int64 = 1, project: String = "bonfire",
                         role: SessionRole = .unspecified, attention: Attention = .unspecified,
                         parent: String? = nil) -> SessionSummary {
        .with {
            $0.ref = .with { $0.machineID = "my-mac"; $0.envID = "native"; $0.sessionID = id }
            $0.state = state
            $0.hostStatus = state == .offline ? .notRunning : state == .working ? .working : .idle
            $0.updatedAtMs = at
            $0.workspaceName = project
            $0.role = role
            $0.attention = attention
            if let parent { $0.parent = .with { $0.machineID = "my-mac"; $0.envID = "native"; $0.sessionID = parent } }
        }
    }

    private func item(_ s: SessionSummary, hub: String = "home", stale: Bool = false) -> HubSession {
        HubSession(hubId: hub, session: s, machine: s.ref.machineID, stale: stale)
    }

    @Test func anOldHubsSessionsAreOnTheirOwnByState() {
        // No roles, no attention, no briefs: what a hub before 5.7 sends.
        var last = session("u", .unread, at: 5)
        last.lastText = "## Done\n\nAll **three** fixed."
        let home = HomeSections([
            item(session("n", .needsYou, at: 3)),
            item(last),
            item(session("w", .working, at: 4)),
            item(session("i", .idle, at: 2)),
            item(session("x", .offline, at: 9)),
            item(session("away", .needsYou, at: 9), stale: true),
        ])
        #expect(home.keepers.isEmpty && home.leaders.isEmpty)
        #expect(home.waiting.map(\.session.ref.sessionID) == ["n"])
        #expect(home.fresh.map(\.session.ref.sessionID) == ["u"])
        #expect(home.solo.map(\.session.ref.sessionID) == ["w", "i"])
        #expect(home.summary == "1 个工作中 · 1 个新进展 · 1 件等你")
        // The goal falls back on the title, now on the last words.
        let u = home.fresh[0]
        #expect(u.goal == "u")
        #expect(u.nowLine == "Done All three fixed.")
    }

    @Test func theHubsAttentionWins() {
        // Muted and archived as the hub says, whatever the state.
        let home = HomeSections([
            item(session("m", .unread, attention: .quiet)),
            item(session("a", .unread, attention: .archived)),
            item(session("y", .idle, attention: .waitingOnYou)),
        ])
        #expect(home.fresh.isEmpty)
        #expect(home.waiting.map(\.session.ref.sessionID) == ["y"])
        #expect(home.solo.map(\.session.ref.sessionID) == ["m"])
    }

    @Test func aProjectHasAKeeperAPlace() {
        func keeper(_ id: String, hub: String = "home", machine: String, env: String = "native", project: String = "tidepool",
                    at: Int64 = 1, attention: Attention = .quiet) -> HubSession {
            var s = session(id, .idle, at: at, project: project, role: .keeper, attention: attention)
            s.ref.machineID = machine
            s.ref.envID = env
            return HubSession(hubId: hub, session: s, machine: machine)
        }
        let home = HomeSections([
            keeper("a", machine: "my-mac"),
            keeper("b", machine: "my-pc"),
            keeper("c", hub: "work", machine: "mac-mini"),
            keeper("d", machine: "my-pc", env: "wsl:Ubuntu"),
            // Two in one place: the one waiting on you.
            keeper("e", machine: "my-mac", at: 9),
            keeper("f", machine: "my-mac", at: 2, attention: .waitingOnYou),
            keeper("g", machine: "my-mac", project: "blog"),
        ])
        #expect(home.keepers.map(\.session.ref.sessionID) == ["f", "c", "b", "d", "g"])
        #expect(home.saysPlace(home.keepers[1]) && !home.saysPlace(home.keepers[4]))
        #expect(HomeTree.projects(home) == ["tidepool", "blog"])
        #expect(home.summary.hasPrefix("5 个 Keeper"))
    }

    @Test func keepersAndLeadersByProject() {
        var esc = session("l2", .idle, at: 2, role: .leader, attention: .waitingOnYou, parent: "k")
        esc.escalation = .with { $0.text = "要不要连港股一起支持？" }
        var l1 = session("l1", .working, at: 9, role: .leader, attention: .running, parent: "k")
        l1.turnStartedAtMs = 5
        var l3 = session("l3", .working, at: 9, role: .leader, attention: .running, parent: "k")
        l3.turnStartedAtMs = 8
        var done = session("l0", .idle, role: .leader, attention: .archived, parent: "k")
        done.doneAtMs = 1
        let home = HomeSections([
            item(session("k", .idle, role: .keeper, attention: .quiet)),
            item(session("k2", .idle, project: "gateway", role: .keeper, attention: .waitingOnYou)),
            item(l1), item(esc), item(l3), item(done),
            item(session("g", .working, at: 20, project: "gateway", role: .leader, attention: .running)),
            item(session("w1", .working, role: .worker, attention: .team, parent: "l1")),
            item(session("w2", .needsYou, role: .worker, attention: .team, parent: "l1")),
        ])
        // The keeper waiting on you first.
        #expect(home.keepers.map(\.session.ref.sessionID) == ["k2", "k"])
        // The group with one waiting first; in it the waiting one, then the latest started.
        #expect(home.leaders.map(\.project) == ["bonfire", "gateway"])
        #expect(home.leaders[0].leaders.map(\.session.ref.sessionID) == ["l2", "l3", "l1"])
        // Workers never on the home page.
        #expect(home.waiting.isEmpty && home.solo.isEmpty)
        #expect(home.leaders(of: home.keepers[1]).map(\.session.ref.sessionID) == ["l2", "l3", "l1"])
        #expect(home.workers(of: home.leaders[0].leaders[2]).map(\.session.ref.sessionID) == ["w2", "w1"])
        // Counted from the sessions when the hub sends no counts.
        let team = home.team(home.leaders[0].leaders[2])
        #expect(team.workers == 2 && team.working == 1 && team.waiting == 1)
        #expect(home.leaders[0].leaders[0].askLine == "Leader 求助：要不要连港股一起支持？")
        #expect(home.summary == "2 个 Keeper · 4 个 Leader 在跑 · 2 件等你")
        #expect(!home.isEmpty)
    }

    @Test func aTakenOverWorkerWaitsOnYou() {
        var w = session("w", .needsYou, role: .worker, attention: .waitingOnYou, parent: "l")
        w.takenOver = true
        #expect(HomeSections([item(w)]).waiting.count == 1)
        // Not taken over, an old hub's worker: its leader's.
        #expect(item(session("w", .needsYou, role: .worker)).attention == .team)
    }

    @Test func nothingWaiting() {
        let home = HomeSections([item(session("i", .idle)), item(session("w", .working))])
        #expect(home.isEmpty)
        #expect(home.solo.count == 2)
        #expect(home.summary == "1 个工作中")
        #expect(HomeSections([]).summary == "")
    }

    @Test func theUsersCardIsNotTheLeaders() {
        var f = Fleet()
        let worker = session("w", .needsYou, role: .worker, parent: "l")
        var leader = session("l", .idle, role: .leader)
        leader.escalation = .with { $0.interactionID = "up" }
        f.interactions["mine"] = .with {
            $0.id = "mine"; $0.state = .pending; $0.session = worker.ref; $0.handledBy = leader.ref
        }
        f.interactions["up"] = .with { $0.id = "up"; $0.state = .pending; $0.session = worker.ref; $0.createdAtMs = 2 }
        #expect(f.userCard(worker)?.id == "up")
        #expect(f.userCard(leader)?.id == "up")
        #expect(f.userPending.map(\.id) == ["up"])
    }

    @Test func aProjectsPageSplitsTheTeamFromTheRest() {
        var done = session("l0", .idle, at: 3, role: .leader, attention: .archived, parent: "k")
        done.doneAtMs = 2
        var archived = session("a", .idle, at: 4, attention: .archived)
        archived.archivedAtMs = 4
        let p = Projects.group([
            item(session("k", .idle, role: .keeper)),
            item(session("l1", .working, at: 9, role: .leader, attention: .running, parent: "k")),
            item(session("l2", .idle, at: 5, role: .leader, attention: .waitingOnYou, parent: "k")),
            item(done), item(archived),
            item(session("w", .working, role: .worker, attention: .team, parent: "l1")),
            item(session("s", .working, at: 6)),
            item(session("x", .offline, at: 1)),
        ])[0]
        let parts = ProjectParts(p)
        #expect(parts.leaders.map(\.session.ref.sessionID) == ["l2", "l1"])
        #expect(parts.solo.flatMap(\.sessions).map(\.session.ref.sessionID) == ["s"])
        #expect(parts.finished.map(\.session.ref.sessionID) == ["a", "l0", "x"])
    }

    @Test func soloSectionsLeaveTeamsOut() {
        let solo = SoloSections([
            item(session("a", .working)), item(session("b", .unread)), item(session("c", .idle)),
            item(session("l", .working, role: .leader)), item(session("x", .offline)),
        ])
        #expect(solo.working.map(\.session.ref.sessionID) == ["a"])
        #expect(solo.fresh.map(\.session.ref.sessionID) == ["b"])
        #expect(solo.quiet.map(\.session.ref.sessionID) == ["c"])
    }

    @Test func aPassedOnQuestionKeepsItsFilesAndAsker() {
        let leader = session("l", .idle, role: .leader, parent: "k")
        var keeper = session("k", .idle, role: .keeper, attention: .waitingOnYou)
        keeper.escalation = .with {
            $0.text = "A or B?"
            $0.from = leader.ref
            $0.filesFrom = leader.ref
            $0.attachments = [.with { $0.blobID = "a1"; $0.name = "A.png"; $0.mime = "image/png" }]
        }
        var fleet = Fleet()
        fleet.sessions = [leader.ref.key: leader, keeper.ref.key: keeper]
        #expect(keeper.escalationFilesKey == "my-mac/native/l")
        #expect(fleet.asker(of: keeper) == "Leader \(leader.displayTitle)")
        // Its own question: its own files, nobody else asked.
        keeper.escalation.from = keeper.ref
        keeper.escalation.clearFilesFrom()
        #expect(keeper.escalationFilesKey == "my-mac/native/k")
        #expect(fleet.asker(of: keeper) == nil)
        keeper.escalation.attachments = []
        #expect(keeper.escalationFilesKey == nil)
    }
}
