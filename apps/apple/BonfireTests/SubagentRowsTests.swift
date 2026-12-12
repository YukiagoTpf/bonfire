import Testing
@testable import Bonfire

struct SubagentRowsTests {
    @Test func agentWithoutChildrenGetsItsOwnRow() throws {
        let turn = makeTurn(.running)
        let row = try #require(TurnProcess(turn: turn, items: [1: agent]).blocks.first)
        guard case .subagent(let subagent) = row.content else {
            Issue.record("Expected a subagent row as soon as Agent is called")
            return
        }
        #expect(subagent.state == .running && subagent.children.isEmpty && !subagent.canExpand)
    }

    @Test func finishedTurnKeepsSubagentBetweenToolFolds() throws {
        var turn = makeTurn(.done)
        turn.seqTo = 5
        var middleAgent = agent
        middleAgent.seq = 2
        let items: [UInt64: Item] = [
            1: .with { $0.seq = 1; $0.kind = .toolUse; $0.toolKind = .read },
            2: middleAgent,
            3: .with { $0.seq = 3; $0.kind = .toolUse; $0.toolKind = .read; $0.toolUseID = "child"; $0.parentToolUseID = "agent" },
            4: .with { $0.seq = 4; $0.kind = .toolUse; $0.toolKind = .run },
            5: .with { $0.seq = 5; $0.kind = .text; $0.role = .assistant; $0.text = "Done" },
        ]
        let process = TurnProcess(turn: turn, items: items)
        let pieces = try #require(process.finished?.pieces)
        #expect(pieces.map(\.id) == ["turn-tools-1", "turn-agent-2", "turn-tools-4", "turn-text-5"])
        #expect(process.chatFold?.summary.parts == ["查看 1 个文件", "运行 1 条命令"])
        let chat = ChatItems.build([turn], items: items)
        #expect(chat.contains { if case .subagent(id: "turn-agent-2", _) = $0 { true } else { false } })
    }

    @Test func turnTaskKeepsAgentRunningAfterItsTurnEnds() throws {
        var turn = makeTurn(.done)
        turn.seqTo = 2
        let update = Item.with {
            $0.seq = 2
            $0.backgroundTask = .with { $0.kind = "agent"; $0.toolUseID = "agent"; $0.state = "running" }
        }
        let row = try #require(TurnProcess(turn: turn, items: [1: agent, 2: update]).blocks.first)
        guard case .subagent(let subagent) = row.content else {
            Issue.record("Expected a row for the background agent in the finished turn")
            return
        }
        #expect(subagent.state == .running && subagent.background)
    }

    @Test func summaryUpdatesTheSameRowWithLatestFactsAndTerminalState() throws {
        var turn = makeTurn(.running)
        turn.seqTo = 2
        let local = Item.with {
            $0.seq = 2
            $0.backgroundTask = .with {
                $0.kind = "agent"; $0.toolUseID = "agent"; $0.state = "running"
                $0.agentName = "Initial"; $0.progress = "Preparing"; $0.startedAtMs = 2_000
            }
        }
        let items = [1: agent, 2: local] as [UInt64: Item]
        let latest = BackgroundTask.with {
            $0.kind = "agent"; $0.toolUseID = "agent"; $0.state = "running"
            $0.agentType = "Explore"; $0.agentName = "Search"; $0.progress = "Reading"
            $0.startedAtMs = 3_000; $0.toolUses = 13; $0.totalTokens = 90_230
        }
        let live = try #require(TurnProcess(turn: turn, items: items, background: [latest]).blocks.first)
        turn.state = .done
        let finished = TurnProcess(turn: turn, items: items, background: [latest])
        #expect(finished.finished?.pieces.first == .block(live))
        guard case .subagent(let running) = live.content else {
            Issue.record("Expected the running row")
            return
        }
        #expect(running.kind == "Explore" && running.task == "Check the timeline")
        #expect(running.state == .running && running.background && running.progress == "Reading")
        #expect(running.startedAtMs == 3_000 && running.toolUses == 13 && running.totalTokens == 90_230)

        var terminal = latest
        terminal.endedAtMs = 101_000
        let outcomes: [(String, ProcessSubagent.State)] = [("completed", .done), ("stopped", .failed), ("failed", .failed)]
        for (state, expected) in outcomes {
            terminal.state = state
            let updated = try #require(TurnProcess(turn: turn, items: items, background: [terminal]).blocks.first)
            #expect(updated.id == live.id)
            guard case .subagent(let row) = updated.content else {
                Issue.record("Expected a terminal row")
                continue
            }
            #expect(row.state == expected && row.progress.isEmpty && row.time == "1 分 38 秒")
        }
    }

    @Test func aLegacyLaunchReceiptDoesNotHideBackgroundProgressOrBecomeAReport() {
        let background = BackgroundTask.with { $0.state = "running"; $0.agentName = "Review"; $0.progress = "Checking" }
        let call = ProcessCall(id: "agent", kind: .agent, output: "Async agent launched successfully")
        let row = ProcessSubagent(call: call, task: [background])
        #expect(row.kind == "Review" && row.state == .running && row.progress == "Checking")
        #expect(row.report.isEmpty && !row.canExpand)
    }

    @Test func summaryReportFillsInUntilTheToolResultArrives() {
        let completed = BackgroundTask.with { $0.state = "completed"; $0.report = "Short report" }
        var call = ProcessCall(id: "agent", kind: .agent)
        #expect(ProcessSubagent(call: call, task: [completed]).report == "Short report")
        call.output = "**Full report**\n\n" + String(repeating: "Result ", count: 3_000)
        #expect(ProcessSubagent(call: call, task: [completed]).report == call.output)
    }

    @Test func finishedAgentTurnsRequestTheirTranscript() {
        var turn = makeTurn(.done)
        turn.steps = [.with { $0.kind = .tools; $0.tools = [.with { $0.kind = .agent; $0.count = 1 }] }]
        #expect(TurnProcess.subagentTranscriptRanges(in: [makeTurn(.done), turn]) == [1...1])
    }

    private var agent: Item {
        .with {
            $0.seq = 1; $0.kind = .toolUse; $0.toolKind = .agent; $0.toolUseID = "agent"
            $0.toolInput = #"{"description":"Check the timeline"}"#
        }
    }

    private func makeTurn(_ state: Bonfire_V1_TurnState) -> Turn {
        .with { $0.turnID = "turn"; $0.state = state; $0.seqFrom = 1; $0.seqTo = 1 }
    }
}
