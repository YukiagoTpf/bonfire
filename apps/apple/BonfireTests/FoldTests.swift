import Foundation
import Testing
@testable import Bonfire

/// The session page's turns: every one in order, none folded away
/// (docs/layout.md §11.3).
struct FoldTests {
    private let min: Int64 = 60_000

    private func turn(_ id: String, _ prompt: String = "", notice: String = "", answer: String = "", digest: String = "",
                      at: Int64 = 0, ended: Int64 = 0, state: Bonfire_V1_TurnState = .done, team: Bool = false) -> Turn {
        .with {
            $0.fromTeam = team
            $0.turnID = id
            $0.prompt = prompt
            $0.answer = answer
            $0.digest = digest
            $0.state = state
            $0.startedAtMs = at
            $0.endedAtMs = ended
            if !notice.isEmpty { $0.steps = [.with { $0.kind = .notice; $0.label = notice }] }
        }
    }

    @Test func whatStartedATurn() {
        #expect(TurnFold.origin(turn("a", "fix it")) == .you)
        #expect(TurnFold.origin(turn("b", notice: "wakeup")) == .wakeup)
        #expect(TurnFold.origin(turn("c", notice: "task_notification")) == .task)
        #expect(TurnFold.origin(turn("d", answer: "went on")) == .onItsOwn)
        var image = turn("e")
        image.promptAttachments = [.with { $0.name = "a.png" }]
        #expect(TurnFold.origin(image) == .you)
    }

    @Test func commandsAndClears() {
        #expect(TurnFold.isClear(turn("a", " /clear ")))
        #expect(TurnFold.isClear(turn("b", "/new")))
        #expect(TurnFold.isClear(turn("c", "/reset")))
        #expect(!TurnFold.isClear(turn("d", "/model")))
        #expect(TurnFold.isCommand(turn("d", "/model", notice: "local_command")))
        // Words after it, an answer, or a second line: the user's turn.
        #expect(!TurnFold.isCommand(turn("e", "/clear", answer: "done")))
        #expect(!TurnFold.isCommand(turn("f", "/tmp/x 里的日志\n看看")))
        var tools = turn("g", "/review")
        tools.steps = [.with { $0.kind = .tools; $0.count = 2 }]
        #expect(!TurnFold.isCommand(tools))
    }

    @Test func queuedAndBusyWordingFollowsGuidelines() {
        // docs/ui-guidelines.md 8.13.
        #expect(queuedLabel(at: 0, count: 1) == "等这轮结束")
        #expect(queuedLabel(at: 0, count: 2) == "下一条")
        #expect(queuedLabel(at: 1, count: 2) == "第 2 条")
        #expect(queuedLabel(at: 2, count: 3) == "第 3 条")

        #expect(sendWhileWorking(nil) == "等这轮结束再发")
        #expect(sendWhileWorking("") == "等这轮结束再发")
        #expect(sendWhileWorking("after_turn") == "等这轮结束再发")
        #expect(sendWhileWorking("steer") == "立即发送")
    }

    @Test func interruptedLineIncludesTime() {
        // docs/ui-guidelines.md 9.7.
        var utc = Calendar(identifier: .gregorian)
        utc.timeZone = TimeZone(identifier: "UTC")!
        // 2026-11-27 14:32:00 UTC.
        let at: Int64 = 1_795_703_520_000
        #expect(interruptedLine(turn("a", ended: at, state: .interrupted), calendar: utc) == "已中断 · 14:32")
        #expect(interruptedLine(turn("b", at: at, state: .interrupted), calendar: utc) == "已中断 · 14:32")
        #expect(interruptedLine(turn("c", state: .interrupted), calendar: utc) == "已中断")
    }

    @Test func activitySpinnerStopsWhileWaitingOnUser() {
        // docs/ui-guidelines.md 9.7: waiting on the user is not working,
        // except a Leader whose Worker escalated (attention == waitingOnYou)
        // while the Leader's own turn is still running.
        let working = SessionSummary.with { $0.state = .working; $0.attention = .running }
        let needsYou = SessionSummary.with { $0.state = .needsYou }
        let leaderEscalated = SessionSummary.with {
            $0.role = .leader
            $0.state = .working
            $0.attention = .waitingOnYou
            $0.pendingInteractions = 0
            $0.escalation = .with { $0.text = "Worker asks" }
        }
        let withPending = SessionSummary.with { $0.state = .working; $0.pendingInteractions = 1 }

        #expect(showsActivity(turnState: .running, session: working, pendingCards: 0))
        #expect(showsActivity(turnState: .running, session: nil, pendingCards: 0))
        #expect(showsActivity(turnState: .running, session: leaderEscalated, pendingCards: 0))
        #expect(!isWaitingOnUser(leaderEscalated, pendingCards: 0))
        #expect(!showsActivity(turnState: .done, session: working, pendingCards: 0))
        #expect(!showsActivity(turnState: .running, session: working, pendingCards: 1))
        #expect(!showsActivity(turnState: .running, session: needsYou, pendingCards: 0))
        #expect(!showsActivity(turnState: .running, session: withPending, pendingCards: 0))

        // Cards handledBy a Leader for one of its Workers do not count as the Leader's own cards.
        let leaderRef = SessionRef.with { $0.machineID = "m1"; $0.envID = "native"; $0.sessionID = "claude:leader" }
        let workerRef = SessionRef.with { $0.machineID = "m1"; $0.envID = "native"; $0.sessionID = "claude:worker" }
        let workerCardHandledByLeader = Interaction.with {
            $0.id = "w1"
            $0.session = workerRef
            $0.state = .pending
            $0.handledBy = leaderRef
        }
        let leaderOwnCard = Interaction.with {
            $0.id = "l1"
            $0.session = leaderRef
            $0.state = .pending
        }
        let leaderKey = leaderRef.key
        #expect(ownPendingCards([workerCardHandledByLeader], sessionKey: leaderKey).isEmpty)
        #expect(showsActivity(turnState: .running, session: leaderEscalated, pendingCards: ownPendingCards([workerCardHandledByLeader], sessionKey: leaderKey).count))
        #expect(ownPendingCards([workerCardHandledByLeader, leaderOwnCard], sessionKey: leaderKey).count == 1)
        #expect(!showsActivity(turnState: .running, session: leaderEscalated, pendingCards: ownPendingCards([workerCardHandledByLeader, leaderOwnCard], sessionKey: leaderKey).count))
    }

    @Test func theTeamsWordsGatherInRuns() {
        var mid = turn("r", "Worker「y」做完", team: true)
        mid.interjections = ["user's", "team's", "bad"]
        mid.teamInterjections = [1, 7, 1]
        var yours = turn("u", "go")
        yours.interjections = ["team's own"]
        yours.teamInterjections = [0]
        let e = [
            turn("a", "first", team: true), mid, turn("w", notice: "wakeup"), turn("b", " ", team: true), yours,
            turn("c", "again", team: true),
        ]
        // One line for turns in a row, with their team interjections; none
        // for a user's turn (its own are placed inside it).
        #expect(TurnFold.teamWords(e) == ["a": ["first", "Worker「y」做完", "team's"], "b": [], "c": ["again"]])
        #expect(TurnFold.teamInterjections(mid) == [1])
        // An old Firelink: no marks, nothing gathered.
        #expect(TurnFold.teamWords([turn("a", "first"), turn("b", "second")]).isEmpty)
    }

    @Test func theTeamsQueuedAreALine() {
        var s = SessionSummary()
        s.queued = ["team's", "yours", "team's too"]
        s.teamQueued = [0, 2, 9]
        let q = TurnFold.queued(s)
        #expect(q.yours.map(\.0) == [1])
        #expect(q.yours.map(\.1) == ["yours"])
        #expect(q.team == 2)
        // The team's line before the user's, as its first came first.
        #expect(q.teamAt == 0)
        s.teamQueued = [2]
        #expect(TurnFold.queued(s).teamAt == 2)
        s.teamQueued = []
        #expect(TurnFold.queued(s).yours.map(\.0) == [0, 1, 2])
        #expect(TurnFold.queued(s).team == 0)
    }

    @Test func theDemoTeamsHaveTheirOwnWords() {
        let leader = DemoFleet.turns("my-mac/native/claude:l22")
        #expect(TurnFold.timeline(leader).compactMap(\.turn).map(\.turnID) == leader.map(\.turnID))
        #expect(TurnFold.teamWords(leader)["t1"]?.count == 3)
        let keeper = DemoFleet.turns("my-mac/native/claude:kb")
        #expect(TurnFold.teamWords(keeper) == ["t2": [keeper[1].prompt, keeper[2].prompt]])
        let kb = DemoFleet.make().sessions.values.first { $0.ref.sessionID == "claude:kb" }
        #expect(kb.map { TurnFold.queued($0).team } == 1)
    }

    /// Earlier turns are not folded into events or earlier conversations:
    /// every one shows, the user's questions and the agent's answers.
    @Test func everyTurnShowsInOrder() {
        let entries = TurnFold.timeline([
            turn("w0", notice: "wakeup"), turn("t0", notice: "task_notification"),
            turn("u1", "fix it"), turn("t1", notice: "task_notification"), turn("m", "/model"), turn("w1", notice: "wakeup"),
            turn("q", "Worker「x」问", team: true), turn("u2", "ship it"),
        ])
        // A command alone goes; nothing else does.
        #expect(entries.map(\.id) == ["w0", "t0", "u1", "t1", "w1", "q", "u2"])
        // A rule before each turn the user started after another.
        let rules = entries.map { e -> Bool in if case .turn(_, let r) = e { return r }; return false }
        #expect(rules == [false, false, true, false, false, false, true])
        #expect(TurnFold.timeline([turn("u", "first")]).map { if case .turn(_, let r) = $0 { r } else { true } } == [false])
        #expect(TurnFold.timeline([]).isEmpty)
    }

    /// A clear is a line; the turns before it stay above it, open.
    @Test func clearsAreALineNotAFold() {
        let entries = TurnFold.timeline([
            turn("a", "one", at: 1), turn("c1", "/clear", at: 5), turn("c2", "/clear", at: 6),
            turn("b", notice: "task_notification", at: 7), turn("c", "two", at: 8), turn("c3", "/new", at: 9),
        ])
        #expect(entries.map(\.id) == ["a", "clear:c2", "b", "c", "clear:c3"])
        #expect(entries.compactMap(\.turn).map(\.turnID) == ["a", "b", "c"])
        // No rule right under the clear line.
        if case .turn(_, let rule) = entries[2] { #expect(!rule) } else { Issue.record("b is a turn") }
        if case .turn(_, let rule) = entries[3] { #expect(rule) } else { Issue.record("c is a turn") }
    }

    @Test func theDemoSessionShowsEveryTurn() {
        let turns = DemoFleet.events(now: 1_000 * min)
        let shown = TurnFold.timeline(turns).compactMap(\.turn).map(\.turnID)
        #expect(shown == turns.filter { !TurnFold.isCommand($0) }.map(\.turnID))
        #expect(TurnFold.timeline(turns).contains { if case .clear = $0 { true } else { false } })
    }
}
