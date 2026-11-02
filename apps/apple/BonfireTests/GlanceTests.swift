import Foundation
import Testing
@testable import Bonfire

struct GlanceTests {
    private func session(_ id: String, _ state: SessionState, _ edit: (inout SessionSummary) -> Void = { _ in }) -> SessionSummary {
        var s = SessionSummary.with {
            $0.ref = .with { $0.machineID = "m1"; $0.envID = "native"; $0.sessionID = id }
            $0.agent = "claude"
            $0.title = id
            $0.state = state
        }
        edit(&s)
        return s
    }

    /// What a hub pushes (internal/hub/glance.go) is what the activity decodes.
    @Test func decodesTheHubsGlance() throws {
        let json = """
        {"needs_you":1,"working":2,"unseen":0,"sessions":[{"hub":"h1","session":"m1/wsl:Ubuntu/claude:a","title":"fix login",
        "machine":"my-mac","agent":"claude","state":"needs_you","card":"permission","tool":"","text":"Bash: rm -rf build","since":1800000000}]}
        """
        let g = try JSONDecoder().decode(Glance.self, from: Data(json.utf8))
        #expect(g.needsYou == 1 && g.working == 2 && g.isActive)
        #expect(g.kinds.map(\.kind) == [.needsYou, .working])
        let s = try #require(g.sessions.first)
        #expect(s.kind == .needsYou && s.line == "Claude 请求授权：Bash: rm -rf build")
        #expect(s.sinceDate == Date(timeIntervalSince1970: 1_800_000_000))
        // A tap opens the session.
        let inbox = Inbox()
        #expect(inbox.take(try #require(s.url)))
        #expect(inbox.warp == "h1|m1/wsl:Ubuntu/claude:a")

        // Fields a hub leaves out are empty.
        let bare = try JSONDecoder().decode(Glance.self, from: Data(#"{"working":1,"sessions":[{"state":"working"}]}"#.utf8))
        #expect(bare.working == 1 && bare.sessions.first?.line == "思考中" && bare.sessions.first?.sinceDate == nil)
    }

    @Test func sumsUpHubsMostPressingFirst() {
        let f = Fleet().applying(.with {
            $0.full = true
            $0.machines = [.with { $0.machineID = "m1"; $0.name = "my-mac" }]
            $0.sessions = [
                session("w-new", .working) { $0.turnStartedAtMs = 9_000_000; $0.activityKind = .run; $0.activity = "go test ./..." },
                session("w-old", .working) { $0.turnStartedAtMs = 2_000_000 },
                session("ask", .needsYou) { $0.updatedAtMs = 8_000_000 },
                session("done-old", .unread) { $0.lastTurnEndedAtMs = 1_000_000; $0.lastText = "**Fixed** it" },
                session("done-new", .unread) { $0.lastTurnEndedAtMs = 7_000_000 },
                session("quiet", .idle),
            ]
            $0.interactions = [.with {
                $0.id = "q1"
                $0.state = .pending
                $0.createdAtMs = 6_000_000
                $0.session = .with { $0.machineID = "m1"; $0.envID = "native"; $0.sessionID = "ask" }
                $0.question = .with { $0.questions = [.with { $0.question = "Which color?" }] }
            }]
        })
        let g = Glance.of([("h1", f)], top: 10)
        #expect(g.needsYou == 1 && g.working == 2 && g.unseen == 2)
        #expect(g.sessions.map(\.title) == ["ask", "w-old", "w-new", "done-new", "done-old"])
        let ask = g.sessions[0]
        #expect(ask.card == "question" && ask.text == "Which color?" && ask.since == 6000 && ask.machine == "my-mac" && ask.hub == "h1")
        let run = g.sessions[2]
        #expect(run.tool == "run" && run.line == "运行 go test ./..." && run.since == 9000)
        #expect(g.sessions[4].text == "Fixed it")

        // The activity shows three.
        #expect(Glance.of([("h1", f)], top: 3).sessions.count == 3)
    }
}
