import Foundation
import Testing
@testable import Bonfire

/// The session page's turns grouped by what the user asked for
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

    @Test func eventsAreTheUsersTurnAndWhatFollowedIt() {
        let talks = TurnFold.conversations([
            turn("w0", notice: "wakeup"), turn("t0", notice: "task_notification"),
            turn("u1", "fix it"), turn("t1", notice: "task_notification"), turn("m", "/model"), turn("w1", notice: "wakeup"),
            turn("u2", "ship it"),
        ])
        #expect(talks.count == 1)
        #expect(talks[0].id == "")
        // Opened without the user: one event of its own, named for what started it.
        #expect(talks[0].events.map { $0.turns.map(\.turnID) } == [["w0", "t0"], ["u1", "t1", "w1"], ["u2"]])
        #expect(TurnFold.title(talks[0].events[0]) == "定时唤醒")
    }

    @Test func clearsSplitConversations() {
        let talks = TurnFold.conversations([
            turn("a", "one", at: 1), turn("c1", "/clear", at: 5), turn("c2", "/clear", at: 6),
            turn("b", notice: "task_notification", at: 7), turn("c", "two", at: 8), turn("c3", "/new", at: 9),
        ])
        // The empty one between two clears goes; the one after the last stays.
        #expect(talks.map(\.id) == ["", "c2", "c3"])
        #expect(talks[0].startedAtMs == 1)
        #expect(talks[1].startedAtMs == 6)
        #expect(talks[1].events.map(\.id) == ["b", "c"])
        #expect(talks[2].events.isEmpty)
        #expect(TurnFold.conversations([]).map(\.id) == [""])
    }

    @Test func digestsOldAndNew() {
        #expect(TurnFold.halves("你：把 #20 也修了 → 改了 4 个文件") == ("把 #20 也修了", "改了 4 个文件"))
        #expect(TurnFold.halves("把 #20 也修了 → 改了 4 个文件") == ("把 #20 也修了", "改了 4 个文件"))
        // An automatic turn in the new format: the outcome alone.
        #expect(TurnFold.halves("CI 通过") == ("", "CI 通过"))
        #expect(TurnFold.halves("你：继续 → CI 通过") == ("继续", "CI 通过"))
        #expect(TurnFold.halves("a → b → c") == ("a", "b → c"))
        #expect(TurnFold.halves("") == ("", ""))
    }

    @Test func titles() {
        let e = { (t: Turn) in TurnFold.Event(turns: [t]) }
        #expect(TurnFold.title(e(turn("a", "fix it\nplease", digest: "你：修好它 → 修好了"))) == "修好它")
        #expect(TurnFold.title(e(turn("b", "fix it\nplease"))) == "fix it")
        #expect(TurnFold.title(e(turn("c", "fix it", digest: "修好了"))) == "fix it")
        #expect(TurnFold.title(e(turn("d", notice: "task_notification"))) == "后台任务")
        #expect(TurnFold.title(e(turn("e", answer: "x"))) == "自己接着做")
    }

    @Test func outcomes() {
        #expect(TurnFold.outcome(turn("a", digest: "你：x → 改了 4 个文件")) == "改了 4 个文件")
        #expect(TurnFold.outcome(turn("b", notice: "wakeup", digest: "你：CI 通过")) == "CI 通过")
        // No digest: the last paragraph's first sentence, not the answer's start.
        let answer = "我先看了导出的入口 `export_csv`。\n\n```\nselect 1;\n\nselect 2;\n```\n\n**审查发现** 2 处空指针，已修。都在分页里。"
        #expect(TurnFold.outcome(turn("c", answer: answer)) == "审查发现 2 处空指针，已修")
        #expect(TurnFold.outcome(turn("d", answer: "Looked.\n\nDone. All 38 pass.")) == "Done.")
        #expect(TurnFold.outcome(turn("e", answer: "- one\n- two")) == "one two")
        // From the steps when the turn has no answer of its own.
        var steps = turn("f")
        steps.steps = [.with { $0.kind = .text; $0.text = "跑完了。" }, .with { $0.kind = .tools; $0.count = 1 }]
        #expect(TurnFold.outcome(steps) == "跑完了")
        #expect(TurnFold.outcome(turn("g", state: .running)) == "工作中")
        var reading = turn("h", state: .running)
        reading.activityKind = .read
        reading.activity = "/home/me/project/a.go"
        #expect(TurnFold.outcome(reading) == "读 a.go")
        #expect(TurnFold.outcome(turn("i", state: .interrupted)) == "已中断")
        #expect(noticeLabel("interrupted") == "已中断")
        #expect(activityLabel(.other, "# 创建 a.txt") == "调用 创建 a.txt")
        #expect(activityLabel(.other, "> ## **创建** `a.txt`") == "调用 创建 a.txt")
        #expect(activityLabel(.other, "") == "调用工具")
        #expect(activityLabel(.agent, "**审查** [PR](https://example.com)") == "子 agent：审查 PR")
        #expect(activityLabel(.web, "[文档](https://example.com)") == "上网查 文档")
        #expect(activityLabel(.run, "ls *.go") == "运行 ls *.go")
        #expect(activityLabel(.read, "/home/me/foo_bar.go") == "读 foo_bar.go")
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

    @Test func spans() {
        let one = TurnFold.Event(turns: [turn("a", at: 10 * min)])
        #expect(TurnFold.span(one) == (10 * min, nil))
        let sameMinute = TurnFold.Event(turns: [turn("a", at: 10 * min), turn("b", at: 10 * min + 30_000)])
        #expect(TurnFold.span(sameMinute) == (10 * min, nil))
        let later = TurnFold.Event(turns: [turn("a", at: 10 * min), turn("b", at: 20 * min), turn("c", at: 59 * min)])
        #expect(TurnFold.span(later) == (10 * min, 59 * min))
    }

    @Test func threeLinesAtMostAndWhatIsNew() {
        let e = TurnFold.Event(turns: [
            turn("u", "go", digest: "go → went", ended: 5),
            turn("t1", notice: "task_notification", digest: "t1", ended: 15),
            turn("w", notice: "wakeup", answer: "", ended: 16),  // nothing to say: no line
            turn("t2", notice: "task_notification", digest: "t2", ended: 20),
            turn("t3", notice: "task_notification", digest: "t3", ended: 30),
            turn("t4", notice: "task_notification", digest: "t4", ended: 0, state: .running),
        ])
        let o = TurnFold.outcomes(e, seenAt: 10)
        #expect(o.shown.map(\.text) == ["went", "t1", "t2"])
        #expect(o.shown.map(\.origin) == [.you, .task, .task])
        #expect(o.shown.map(\.new) == [false, true, true])
        #expect(o.more == 2)
        #expect(o.moreNew)
        // Not looked at before: nothing marked.
        #expect(!TurnFold.outcomes(e, seenAt: 0).shown.contains { $0.new })
        #expect(TurnFold.spoken(e, seenAt: 10) == "go，went，t1，新，t2，新，还有 2 条")
    }

    @Test func theLastTwoEventsAreOpen() {
        var turns = [turn("c", "/clear"), turn("a", "one"), turn("t", notice: "task_notification"), turn("b", "two"), turn("d", "three")]
        func open(_ manual: [String: Bool] = [:]) -> [Bool] {
            let now = TurnFold.conversations(turns).last!
            return now.events.map { TurnFold.isOpen($0, in: now, manual: manual) }
        }
        #expect(open() == [false, true, true])
        // The user replies: the event before stays open, the one before that folds.
        turns.append(turn("e", "four"))
        #expect(open() == [false, false, true, true])
        // What the user opened or folded holds as new events come.
        let manual = ["a": true, "e": false]
        turns.append(turn("f", "five"))
        #expect(open(manual) == [true, false, false, false, true])
        // One event: that one.
        turns = [turn("a", "one")]
        #expect(open() == [true])
        // An earlier conversation's events stay folded.
        let earlier = TurnFold.conversations([turn("a", "one"), turn("c", "/clear")])[0]
        #expect(!TurnFold.isOpen(earlier.events[0], in: nil, manual: [:]))
        #expect(TurnFold.isOpen(earlier.events[0], in: nil, manual: ["a": true]))
    }

    @Test func theDemoSessionHasEveryKind() {
        let talks = TurnFold.conversations(DemoFleet.events(now: 1_000 * min))
        #expect(talks.count == 2)
        #expect(talks[0].events.count == 4)
        #expect(TurnFold.title(talks[0].events[0]) == "修登录页跳转")
        #expect(talks[1].events.map { TurnFold.title($0) } == ["导出页的 CSV 太慢，看看为什么", "那就改吧，顺便加分页", "发个预发布"])
        let second = TurnFold.outcomes(talks[1].events[1], seenAt: 900 * min)
        #expect(second.shown.map(\.text) == ["改了 4 个文件，加了分页，38 个测试全过", "审查发现 2 处空指针，已修", "CI 通过"])
        #expect(second.shown.map(\.new) == [false, true, true])
    }

    @Test func theTeamsTurnsGoWithTheEvent() {
        #expect(TurnFold.origin(turn("a", "Worker「x」问", team: true)) == .team)
        // A leader's first turn is the task passed down: an event of its
        // own, by who passed it, else what came of it.
        let talks = TurnFold.conversations([
            turn("task", "Keeper 派的任务：做 #22", digest: "拆成 4 件", team: true),
            turn("q", "Worker「查兼容」问港股", digest: "转给你", team: true),
            turn("u", "港股先不做"), turn("r", "Worker「写测试」做完", team: true), turn("t", notice: "task_notification"),
        ])
        #expect(talks[0].events.map { $0.turns.map(\.turnID) } == [["task", "q"], ["u", "r", "t"]])
        let first = talks[0].events[0]
        #expect(TurnFold.title(first, team: "Keeper 派的任务") == "Keeper 派的任务")
        #expect(TurnFold.title(first) == "拆成 4 件")
        #expect(TurnFold.title(TurnFold.Event(turns: [turn("x", "do it", team: true)])) == "队伍内部")
        // The user's events keep their own titles.
        #expect(TurnFold.title(talks[0].events[1], team: "Keeper 派的任务") == "港股先不做")
    }

    @Test func theTeamsLinesSayWhatCameNotTheWords() {
        let e = TurnFold.Event(turns: [
            turn("u", "go", digest: "go → went", ended: 20),
            turn("q", "Worker「x」问：要不要连港股", digest: "你：Worker 问港股 → 转给你", ended: 30, team: true),
            turn("d", "Worker「y」做完", answer: "看过了。\n\n22 个都过。", ended: 40, team: true),
        ])
        let o = TurnFold.outcomes(e, seenAt: 10)
        #expect(o.shown.map(\.text) == ["went", "转给你", "22 个都过"])
        #expect(o.shown.map(\.origin) == [.you, .team, .team])
        // Not new progress, but for the one the hub counted (a leader done).
        #expect(o.shown.map(\.new) == [true, false, false])
        #expect(TurnFold.outcomes(e, seenAt: 10, teamNew: "d").shown.map(\.new) == [true, false, true])
    }

    @Test func theTeamsWordsGatherInRuns() {
        var mid = turn("r", "Worker「y」做完", team: true)
        mid.interjections = ["user's", "team's", "bad"]
        mid.teamInterjections = [1, 7, 1]
        var yours = turn("u", "go")
        yours.interjections = ["team's own"]
        yours.teamInterjections = [0]
        let e = TurnFold.Event(turns: [
            turn("a", "first", team: true), mid, turn("w", notice: "wakeup"), turn("b", " ", team: true), yours,
            turn("c", "again", team: true),
        ])
        // One line for turns in a row, with their team interjections; none
        // for a user's turn (its own are placed inside it).
        #expect(TurnFold.teamWords(e) == ["a": ["first", "Worker「y」做完", "team's"], "b": [], "c": ["again"]])
        #expect(TurnFold.teamInterjections(mid) == [1])
        // An old Firelink: no marks, nothing gathered.
        #expect(TurnFold.teamWords(TurnFold.Event(turns: [turn("a", "first"), turn("b", "second")])).isEmpty)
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
        let leader = TurnFold.conversations(DemoFleet.turns("my-mac/native/claude:l22"))[0]
        #expect(leader.events.map { $0.turns.map(\.turnID) } == [["t1", "t2", "t3"], ["t4", "t5"]])
        #expect(TurnFold.title(leader.events[0]) == "拆成 4 件，开了 4 个 Worker")
        #expect(TurnFold.teamWords(leader.events[0])["t1"]?.count == 3)
        let keeper = TurnFold.conversations(DemoFleet.turns("my-mac/native/claude:kb"))[0]
        #expect(keeper.events.map { $0.turns.map(\.turnID) } == [["t1", "t2", "t3"], ["t4"]])
        #expect(TurnFold.teamWords(keeper.events[0]) == ["t2": [keeper.events[0].turns[1].prompt, keeper.events[0].turns[2].prompt]])
        let kb = DemoFleet.make().sessions.values.first { $0.ref.sessionID == "claude:kb" }
        #expect(kb.map { TurnFold.queued($0).team } == 1)
    }
}
