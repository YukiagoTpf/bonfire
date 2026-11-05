import Foundation
import Testing
@testable import Bonfire

struct WallTests {
    private func session(_ id: String, _ state: SessionState, at: Int64, machine: String = "my-mac",
                         workspace: String = "bonfire", waiting: Bool = false, started: Int64 = 0) -> SessionSummary {
        .with {
            $0.ref = .with { $0.machineID = machine; $0.envID = "native"; $0.sessionID = id }
            $0.state = state
            $0.hostStatus = state == .offline ? .notRunning : .idle
            $0.updatedAtMs = at
            $0.workspaceName = workspace
            $0.waiting = waiting
            $0.turnStartedAtMs = started
        }
    }

    private func item(_ s: SessionSummary, hub: String = "home", stale: Bool = false) -> HubSession {
        HubSession(hubId: hub, session: s, machine: s.ref.machineID, stale: stale)
    }

    @Test func wallSortsItsSections() {
        let all = [
            item(session("q", .needsYou, at: 5)),
            item(session("w1", .working, at: 9, started: 1)),
            item(session("w2", .working, at: 2, started: 7)),
            item(session("u", .unread, at: 3)),
            item(session("z", .idle, at: 8, waiting: true)),
            item(session("seen", .idle, at: 4)),
            item(session("pc", .working, at: 1, machine: "my-pc", started: 9)),
            item(session("gone", .offline, at: 9)),
            item(session("away", .working, at: 9), hub: "work", stale: true),
        ]
        let w = WallSections(all)
        #expect(w.needsYou.map(\.session.ref.sessionID) == ["q"])
        // By machine: the group whose first tile is the most pressing first.
        #expect(w.groups.map(\.title) == ["my-mac", "my-pc"])
        // Unread, then working by when the turn started, then waiting.
        #expect(w.groups[0].sessions.map(\.session.ref.sessionID) == ["u", "w2", "w1", "z"])
        #expect(w.recent.map(\.session.ref.sessionID) == ["seen"])
        #expect(!w.isEmpty)
    }

    @Test func pinnedLeaveTheGroupsButNotNeedsYou() {
        let all = [
            item(session("q", .needsYou, at: 5)),
            item(session("w", .working, at: 9)),
            item(session("seen", .idle, at: 4)),
        ]
        let w = WallSections(all, pinned: ["home|my-mac/native/seen", "home|my-mac/native/q", "home|my-mac/native/w", "home|x/y/gone"])
        #expect(w.pinned.map(\.session.ref.sessionID) == ["seen", "w"])
        #expect(w.groups.isEmpty)
        #expect(w.recent.isEmpty)
        #expect(w.needsYou.count == 1)
    }

    @Test func groupsByProjectOrNone() {
        let all = [
            item(session("a", .working, at: 1, workspace: "blog")),
            item(session("b", .unread, at: 2, machine: "my-pc", workspace: "bonfire")),
            item(session("c", .working, at: 3, workspace: "bonfire")),
        ]
        let byProject = WallSections(all, grouping: .project)
        #expect(byProject.groups.map(\.title) == ["bonfire", "blog"])
        #expect(byProject.groups[0].sessions.map(\.session.ref.sessionID) == ["b", "c"])
        let none = WallSections(all, grouping: .none)
        #expect(none.groups.count == 1)
        #expect(none.groups[0].sessions.map(\.session.ref.sessionID) == ["b", "c", "a"])
        #expect(WallSections([], grouping: .none).groups.isEmpty)
        #expect(WallSections([item(session("s", .idle, at: 1))]).isEmpty)
    }

    @Test func boardColumns() {
        let now: Int64 = 100 * 3_600_000
        let all = [
            item(session("q", .needsYou, at: now)),
            item(session("w", .working, at: now, started: 5)),
            item(session("z", .idle, at: now, waiting: true)),
            item(session("u", .unread, at: now)),
            item(session("s", .idle, at: now)),
            item(session("e1", .offline, at: now - 1000)),
            item(session("e2", .offline, at: now - 25 * 3_600_000)),
            item(session("away", .working, at: now), stale: true),
        ]
        let b = BoardColumns(all, now: now)
        #expect(b[.needsYou].map(\.session.ref.sessionID) == ["q"])
        // Waiting at the bottom of working.
        #expect(b[.working].map(\.session.ref.sessionID) == ["w", "z"])
        #expect(b[.unread].map(\.session.ref.sessionID) == ["u"])
        #expect(b[.seen].map(\.session.ref.sessionID) == ["s"])
        // Only the last day's.
        #expect(b[.ended].map(\.session.ref.sessionID) == ["e1"])
        let many = (0..<30).map { item(session("e\($0)", .offline, at: now - Int64($0))) }
        #expect(BoardColumns(many, now: now)[.ended].count == BoardColumns.endedLimit)
    }

    @Test func onlyTwoDragsDoSomething() {
        let unread = item(session("u", .unread, at: 1))
        let working = item(session("w", .working, at: 1))
        let seen = item(session("s", .idle, at: 1))
        #expect(boardDrop(unread, from: .unread, to: .seen, canEnd: true) == .markSeen)
        #expect(boardDrop(seen, from: .seen, to: .ended, canEnd: true) == .end)
        #expect(boardDrop(unread, from: .unread, to: .ended, canEnd: true) == .end)
        #expect(boardDrop(seen, from: .seen, to: .seen, canEnd: true) == .stay)
        if case .refuse = boardDrop(working, from: .working, to: .ended, canEnd: true) {} else { Issue.record("ended a working one") }
        if case .refuse = boardDrop(seen, from: .seen, to: .ended, canEnd: false) {} else { Issue.record("ended without end") }
        for to in [BoardColumn.needsYou, .working, .unread] {
            if case .refuse = boardDrop(seen, from: .seen, to: to, canEnd: true) {} else { Issue.record("moved to \(to)") }
        }
        if case .refuse = boardDrop(working, from: .working, to: .seen, canEnd: true) {} else { Issue.record("seen from working") }
        let ended = item(session("e", .offline, at: 1))
        if case .refuse = boardDrop(ended, from: .ended, to: .seen, canEnd: true) {} else { Issue.record("ended came back") }
    }

    @Test func tileFacts() {
        #expect(TodoProgress([]) == nil)
        let t = TodoProgress([
            .with { $0.text = "a"; $0.status = .done },
            .with { $0.text = "b"; $0.status = .inProgress },
            .with { $0.text = "c"; $0.status = .pending },
        ])
        #expect(t?.text == "1/3")
        #expect(t?.current == "b")

        var s = session("a", .working, at: 1)
        #expect(editsText(s) == nil)
        s.linesAdded = 213; s.linesRemoved = 57; s.editedFiles = 4
        #expect(editsText(s) == "+213 −57")

        #expect(tileLines(s).isEmpty)
        s.lastText = "## Done\n\n- **all** good"
        #expect(tileLines(s) == ["Done all good"])
        s.recent = ["one", "two", " ", "three", "four"]
        #expect(tileLines(s) == ["two", "three", "four"])

        #expect(clockSince(0, now: 12_000) == "12 秒")
        #expect(clockSince(0, now: 185_000) == "3 分")
    }

    @Test func settingsAreKept() {
        let d = UserDefaults(suiteName: "wall-tests-\(UUID().uuidString)")!
        let w = WallSettings(defaults: d)
        #expect(w.layout == .wall && w.grouping == .machine && w.density == 2)
        w.layout = .board
        w.grouping = .project
        w.density = 3
        w.togglePin("a")
        w.togglePin("b")
        w.togglePin("a")
        let again = WallSettings(defaults: d)
        #expect(again.layout == .board && again.grouping == .project && again.density == 3)
        #expect(again.pinned == ["b"])
    }

    @Test func demoFleetFillsEverySection() {
        let f = DemoFleet.make()
        let listed = f.sessions.values.map { HubSession(hubId: "demo", session: $0, machine: f.machines[$0.ref.machineID]?.name ?? "") }
        let w = WallSections(listed)
        #expect(w.needsYou.count == 2)
        #expect(!w.groups.isEmpty && !w.recent.isEmpty)
        #expect(f.pending.count == 2)
    }
}
