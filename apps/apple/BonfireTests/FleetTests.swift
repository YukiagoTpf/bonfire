import Foundation
import Testing
@testable import Bonfire

struct FleetTests {
    private func session(_ id: String, _ state: SessionState, at: Int64) -> SessionSummary {
        .with {
            $0.ref = .with { $0.machineID = "my-mac"; $0.envID = "native"; $0.sessionID = id }
            $0.state = state
            $0.updatedAtMs = at
        }
    }

    @Test func appliesUpdatesInOrder() {
        var f = Fleet().applying(.with {
            $0.rev = 3
            $0.full = true
            $0.machines = [.with { $0.machineID = "my-mac"; $0.name = "my-mac" }]
            $0.sessions = [session("a", .idle, at: 1), session("b", .working, at: 2)]
            $0.interactions = [.with { $0.id = "i1"; $0.state = .pending; $0.createdAtMs = 5 }]
        })
        #expect(f.rev == 3)
        #expect(f.sessions.count == 2)
        #expect(f.pending.map(\.id) == ["i1"])

        f = f.applying(.with {
            $0.rev = 4
            $0.sessions = [session("c", .needsYou, at: 0)]
            $0.deleted = [.with { $0.kind = "session"; $0.key = "my-mac/native/a" }]
            $0.interactions = [.with { $0.id = "i1"; $0.state = .resolved }]
        })
        #expect(f.rev == 4)
        #expect(f.sortedSessions.map(\.ref.sessionID) == ["c", "b"])
        #expect(f.pending.isEmpty)

        // A full update starts over.
        f = f.applying(.with { $0.rev = 9; $0.full = true })
        #expect(f.sessions.isEmpty && f.machines.isEmpty && f.rev == 9)
    }

    @Test func workingSessionsGoByWhenTheirTurnStarted() {
        // b's turn started last; a was updated last, and stays below it.
        var a = session("a", .working, at: 900)
        a.turnStartedAtMs = 100
        var b = session("b", .working, at: 300)
        b.turnStartedAtMs = 200
        let f = Fleet().applying(.with { $0.rev = 1; $0.full = true; $0.sessions = [a, b] })
        #expect(f.sortedSessions.map(\.ref.sessionID) == ["b", "a"])
    }

    @Test func resumeCommands() {
        var s = session("claude:3f2a", .idle, at: 1)
        s.agent = "claude"
        s.cwd = "/home/me/my proj"
        #expect(s.resumeCommand == "cd '/home/me/my proj' && claude --resume 3f2a")
        s.agent = "pi"
        s.cwd = #"C:\Users\me\proj"#
        s.ref.sessionID = "pi:p1"
        #expect(s.resumeCommand == #"cd /d "C:\Users\me\proj" && pi --session-id p1"#)
        s.agent = "codex"
        s.ref.sessionID = "codex:pane-w1:p1"
        #expect(s.resumeCommand == nil)
        s.agent = "agy"
        s.cwd = "/home/me/my proj"
        s.ref.sessionID = "agy:203b7784-8ad0-4f04-8047-3cd490241b88"
        #expect(s.resumeCommand == "cd '/home/me/my proj' && agy --conversation 203b7784-8ad0-4f04-8047-3cd490241b88")
        s.ref.sessionID = "agy:not-a-uuid"
        #expect(s.resumeCommand == nil)
        #expect(!Fleet().caps(s).options)
        #expect(startPermissionModes("agy", herdr: true) == ["accept-edits", "auto", "plan"])
        #expect(startPermissionModes("agy").isEmpty)
    }

    @Test func roundTripsThroughTheCache() throws {
        let f = Fleet().applying(.with {
            $0.rev = 7
            $0.full = true
            $0.sessions = [session("a", .unread, at: 1)]
        })
        let data: Data = try f.toUpdate().serializedBytes()
        #expect(Fleet().applying(try .init(serializedBytes: data)) == f)
    }

    @Test func cacheFromAnotherBuildAsksForTheWholeFleet() {
        let u: Bonfire_V1_FleetUpdate = .with {
            $0.rev = 42
            $0.full = true
            $0.sessions = [session("a", .idle, at: 1)]
        }
        #expect(Fleet.cached(u, writtenBy: "227", current: 227).rev == 42)
        #expect(Fleet.cached(u, writtenBy: "227\n", current: 227).rev == 42)
        // An older build's cache, or one from before the build was kept.
        let old = Fleet.cached(u, writtenBy: "226", current: 227)
        #expect(old.rev == 0)
        #expect(old.sessions.count == 1)
        #expect(Fleet.cached(u, writtenBy: nil, current: 227).rev == 0)
    }
}
