import Foundation
import Testing
@testable import Bonfire

struct ProjectsTests {
    private func session(_ id: String, _ state: SessionState, at: Int64, machine: String = "my-mac",
                         workspace: String = "", cwd: String = "") -> SessionSummary {
        .with {
            $0.ref = .with { $0.machineID = machine; $0.envID = "native"; $0.sessionID = id }
            $0.state = state
            $0.hostStatus = state == .offline ? .notRunning : .idle
            $0.updatedAtMs = at
            $0.workspaceName = workspace
            $0.cwd = cwd
        }
    }

    private func item(_ s: SessionSummary, hub: String = "home", stale: Bool = false) -> HubSession {
        HubSession(hubId: hub, session: s, machine: s.ref.machineID, stale: stale)
    }

    @Test func projectIsTheWorkspaceElseTheDirectory() {
        #expect(projectName(session("a", .idle, at: 1, workspace: "bonfire", cwd: "/home/me/other")) == "bonfire")
        #expect(projectName(session("a", .idle, at: 1, workspace: "  ", cwd: "/home/me/bonfire/")) == "bonfire")
        #expect(projectName(session("a", .idle, at: 1, cwd: #"F:\Project\game"#)) == "game")
        #expect(projectName(session("a", .idle, at: 1)) == "")
    }

    @Test func mergesByNameAcrossMachinesAndHubs() {
        let ps = Projects.group([
            item(session("a", .idle, at: 1, machine: "my-mac", workspace: "bonfire")),
            item(session("b", .idle, at: 2, machine: "my-pc", cwd: #"C:\src\bonfire"#), hub: "work"),
            item(session("c", .idle, at: 3, cwd: "/home/me/App10")),
            item(session("d", .idle, at: 4, cwd: "/home/me/app2")),
            item(session("e", .idle, at: 5)),
        ])
        // A–Z, numbers as numbers, the nameless last.
        #expect(ps.map(\.name) == ["app2", "App10", "bonfire", ""])
        let b = ps[2]
        #expect(b.sessions.map(\.id) == ["work|my-pc/native/b", "home|my-mac/native/a"])
        #expect(b.machines == ["my-pc", "my-mac"])
        #expect(b.directories == [#"C:\src\bonfire"#])
        #expect(b.lastActiveMs == 2)
    }

    @Test func faceIsTheLatestSessionWithOne() {
        func with(_ id: String, at: Int64, face: String) -> HubSession {
            var s = session(id, .idle, at: at, workspace: "bonfire")
            s.repoAvatar = face
            return item(s)
        }
        let p = Projects.group([
            with("old", at: 1, face: "aaaa"),
            with("newer", at: 3, face: "bbbb"),
            with("newest", at: 5, face: ""),
        ])[0]
        #expect(p.face?.session.ref.sessionID == "newer")
        #expect(Projects.group([with("none", at: 1, face: "")])[0].face == nil)
    }

    @Test func sessionsGoInStateOrder() {
        var working1 = session("w1", .working, at: 90)
        working1.turnStartedAtMs = 10
        var working2 = session("w2", .working, at: 20)
        working2.turnStartedAtMs = 15
        var waiting = session("wait", .idle, at: 5)
        waiting.waiting = true
        let p = Projects.group([
            item(session("ended", .offline, at: 100)),
            item(session("seen", .idle, at: 50)),
            item(waiting),
            item(working1),
            item(working2),
            item(session("unread", .unread, at: 1)),
            item(session("needs", .needsYou, at: 2)),
            item(session("away", .needsYou, at: 200), hub: "work", stale: true),
        ])[0]
        // A working one stays below one whose turn started later, however
        // recently it changed (docs/ui-research.md R8).
        #expect(p.sessions.map(\.session.ref.sessionID) == ["needs", "unread", "w2", "w1", "wait", "seen", "away", "ended"])
        #expect(p.running.count == 7)
        #expect(p.ended.map(\.session.ref.sessionID) == ["ended"])
        // A hub out of reach: its session's state is not known, nor counted.
        #expect(p.count(.needsYou) == 1)
        #expect(p.count(.working) == 2)
        #expect(p.latest?.session.ref.sessionID == "away")
    }

    @Test func recentGoesByLastActivity() {
        let ps = Projects.group((0..<10).map { i in item(session("s\(i)", .idle, at: Int64(i), workspace: "p\(i)")) })
        #expect(Projects.recent(ps, limit: 3).map(\.name) == ["p9", "p8", "p7"])
        #expect(Projects.recent(ps).count == 8)
    }

    @Test func searchFindsNamesAndDirectories() {
        let ps = Projects.group([
            item(session("a", .idle, at: 1, machine: "my-mac", workspace: "web", cwd: "/home/me/site")),
            item(session("b", .idle, at: 1, machine: "my-pc", workspace: "game")),
        ])
        #expect(Projects.matching(ps, "WEB").map(\.name) == ["web"])
        #expect(Projects.matching(ps, "site").map(\.name) == ["web"])
        // The machine is found on its own, not every project on it.
        #expect(Projects.matching(ps, "my-pc").isEmpty)
        #expect(Projects.matching(ps, " ").count == 2)
    }

    @Test func nowHoldsWhatIsGoingOn() {
        var w1 = session("w1", .working, at: 50)
        w1.turnStartedAtMs = 10
        var w2 = session("w2", .working, at: 5)
        w2.turnStartedAtMs = 20
        var u1 = session("u1", .unread, at: 1)
        u1.lastTurnEndedAtMs = 30
        let u2 = session("u2", .unread, at: 40)
        var wait = session("wait", .idle, at: 1)
        wait.waiting = true
        var gone = session("gone", .unread, at: 99)
        gone.hostStatus = .notRunning
        let now = NowSections([
            item(w1), item(w2), item(u1), item(u2), item(wait), item(gone),
            item(session("idle", .idle, at: 1)),
            item(session("needs", .needsYou, at: 1)),
            item(session("away", .working, at: 1), hub: "work", stale: true),
        ])
        #expect(now.needsYou.map(\.session.ref.sessionID) == ["needs"])
        #expect(now.working.map(\.session.ref.sessionID) == ["w2", "w1"])
        #expect(now.unread.map(\.session.ref.sessionID) == ["u2", "u1"])
        #expect(now.waiting.map(\.session.ref.sessionID) == ["wait"])
        #expect(now.recent.flatMap(\.sessions).map(\.session.ref.sessionID) == ["idle"])
        #expect(now.summary == "1 个需要你 · 2 个工作中 · 2 个完成未看")
        #expect(NowSections([item(session("idle", .idle, at: 1))]).isEmpty)
    }

    @Test func recentAreTheLatestSeen() {
        var seen = (0..<10).map { i in
            var s = session("s\(i)", .idle, at: 100)
            s.lastTurnEndedAtMs = Int64(i)
            return s
        }
        // No turn ended yet: by its last change.
        seen[0].lastTurnEndedAtMs = 0
        seen[0].updatedAtMs = 50
        var ended = session("ended", .idle, at: 99)
        ended.hostStatus = .notRunning
        let now = NowSections(seen.map { item($0) } + [item(ended), item(session("away", .idle, at: 99), hub: "work", stale: true)])
        #expect(now.recent.map(\.machine) == ["my-mac"])
        #expect(now.recent[0].sessions.map(\.session.ref.sessionID) == ["s0", "s9", "s8", "s7", "s6"])
        #expect(now.isEmpty)
    }

    @Test func recentGoBySourceMachine() {
        var a = session("a", .idle, at: 1, machine: "my-mac")
        a.lastTurnEndedAtMs = 10
        var b = session("b", .idle, at: 1, machine: "my-box")
        b.lastTurnEndedAtMs = 30
        var c = session("c", .idle, at: 1, machine: "my-mac")
        c.lastTurnEndedAtMs = 20
        // Same machine id on another hub: another machine.
        var d = session("d", .idle, at: 1, machine: "my-mac")
        d.lastTurnEndedAtMs = 5
        let now = NowSections([item(a), item(b), item(c), item(d, hub: "work")])
        #expect(now.recent.map(\.id) == ["home|my-box", "home|my-mac", "work|my-mac"])
        #expect(now.recent[1].sessions.map(\.session.ref.sessionID) == ["c", "a"])
    }

    @Test func pinsStayOnTheDevice() throws {
        let defaults = try #require(UserDefaults(suiteName: "ProjectsTests.pins"))
        defaults.removePersistentDomain(forName: "ProjectsTests.pins")
        let pins = PinnedProjects(defaults: defaults)
        pins.toggle("bonfire")
        pins.toggle("web")
        pins.toggle("bonfire")
        #expect(pins.names == ["web"])
        #expect(PinnedProjects(defaults: defaults).names == ["web"])
    }

    @Test func avatarsAreStable() {
        #expect(monogram("bonfire") == "B")
        #expect(monogram("_tmp") == "T")
        #expect(monogram("篝火") == "篝")
        #expect(monogram(".dotfiles") == "D")
        #expect(monogram("~") == "#")
        #expect(monogram("") == "#")
        // The same colour on every launch, device and platform: FNV-1a,
        // not hashValue; the indices the Android app gets.
        #expect(projectPalette.count == 10)
        #expect(paletteIndex("bonfire") == 2)
        #expect(paletteIndex(" Bonfire ") == 2)
        #expect(paletteIndex("tidepool") == 9)
        #expect(paletteIndex("~") == 7)
        #expect(paletteIndex("") == Int(2_166_136_261 % UInt32(projectPalette.count)))
        #expect(Set(["a", "b", "c", "d", "e", "f", "g", "h"].map(paletteIndex)).count > 3)
    }

    @Test func runningSessionsGoByTheirHostsGroups() {
        func s(_ id: String, _ group: String, _ state: SessionState = .idle, at: Int64 = 1) -> HubSession {
            var x = session(id, state, at: at, workspace: "Proj")
            x.group = group
            return item(x)
        }
        let p = Projects.group([
            s("a", "Claude Agent", at: 5), s("b", "Issue", .working), s("c", ""), s("d", "Codex", at: 9),
            s("e", "Claude Agent", .needsYou),
        ])[0]
        // None first; then the most pressing; then the latest.
        #expect(p.groups.map(\.name) == ["", "Claude Agent", "Issue", "Codex"])
        #expect(p.groups[1].sessions.map(\.session.ref.sessionID) == ["e", "a"])
        #expect(p.groups.map(\.active) == [false, true, true, false])
    }

    @Test func aGroupGoesOnByItsSubgroups() {
        func s(_ id: String, _ group: String, _ sub: String, _ state: SessionState = .idle, at: Int64 = 1) -> HubSession {
            var x = session(id, state, at: at, workspace: "Acme")
            x.group = group
            x.subgroup = sub
            return item(x)
        }
        let p = Projects.group([
            s("a", "Team A", "Helper Bot", at: 5), s("b", "Team A", "Issue", .working),
            s("c", "Team A", "Helper Bot", at: 9), s("d", "Team B", ""),
        ])[0]
        let teamA = p.groups.first { $0.name == "Team A" }!
        #expect(teamA.subgroups.map(\.name) == ["Issue", "Helper Bot"])
        #expect(teamA.subgroups[1].sessions.map(\.session.ref.sessionID) == ["c", "a"])
        // No second level there: none.
        #expect(p.groups.first { $0.name == "Team B" }!.subgroups.isEmpty)
    }
}
