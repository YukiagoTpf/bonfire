import Testing
@testable import Bonfire

struct OutputProcessTests {
    @Test func verbsAndFamilies() {
        let calls: [ProcessCall] = [
            .init(id: "r1", kind: .read), .init(id: "r2", kind: .read),
            .init(id: "r3", kind: .read), .init(id: "r4", kind: .read),
            .init(id: "s1", kind: .search), .init(id: "s2", kind: .search),
            .init(id: "t1", kind: .tasks), .init(id: "o1", kind: .other), .init(id: "o2", kind: .unspecified),
            .init(id: "c1", kind: .run, failed: true, startedAtMs: 1, endedAtMs: 1501),
            .init(id: "c2", kind: .run, running: true, startedAtMs: 2000),
            .init(id: "c3", kind: .run, startedAtMs: 5000, endedAtMs: 4000),
            .init(id: "e1", kind: .edit, summary: "a", added: 5, removed: 2),
            .init(id: "e2", kind: .edit, summary: "b", added: 3, removed: 1),
            .init(id: "r5", kind: .read), .init(id: "a1", kind: .agent), .init(id: "w1", kind: .web),
        ]
        let groups = ProcessToolGroup.group(calls)
        #expect(groups.map(\.id) == ["r1", "t1", "o1", "o2", "c1", "e1", "r5", "a1", "w1"])
        #expect(groups.map(label) == ["查看了 4 个文件，搜索 2 次", "更新待办", "调用", "调用", "运行了 3 条命令",
                                      "修改了 2 个文件", "查看", "子 agent", "查网页"])
        let run = groups.compactMap(batch).first { $0.family == .run }
        #expect(run?.durationMs == 1500 && run?.failed == 1 && run?.running == true && run?.time == "")
        let edits = groups.compactMap(batch).first { $0.family == .edit }
        #expect(edits?.added == 8 && edits?.removed == 3)
        let verbs = [ToolKind.run, .read, .search, .web, .edit, .agent, .tasks, .other].map { ProcessCall(id: "", kind: $0).verb }
        #expect(verbs == ["运行", "查看", "搜索", "查网页", "修改", "子 agent", "更新待办", "调用"])
    }

    @Test func explorePhrasingAndRepeatedEdits() {
        #expect(ProcessToolGroup.group([.init(id: "a", kind: .search), .init(id: "b", kind: .search)]).map(label) == ["搜索了 2 次"])
        #expect(ProcessToolGroup.group([.init(id: "a", kind: .web), .init(id: "b", kind: .web)]).map(label) == ["查了 2 个网页"])
        #expect(ProcessToolGroup.group([.init(id: "a", kind: .web), .init(id: "b", kind: .search)]).map(label) == ["搜索了 1 次，查了 1 个网页"])
        let named = ProcessCall(id: "1", kind: .edit, summary: "a.swift ")
        let repeated = ProcessCall(id: "2", kind: .edit, summary: "a.swift")
        let unnamed = [ProcessCall(id: "3", kind: .edit), ProcessCall(id: "4", kind: .edit, summary: "  ")]
        #expect(ProcessToolGroup.group([named, repeated]).map(label) == ["修改了 1 个文件"])
        #expect(ProcessToolGroup.group([named, repeated] + unnamed).map(label) == ["修改了 3 个文件"])
        let blocks = ProcessBlock.mergeAdjacentTools([block("first", .tools([named])), block("second", .tools([repeated]))])
        #expect(blocks.map(\.id) == ["first"])
        #expect(blocks.flatMap(\.toolGroups).map(\.id) == ["1"])
    }

    @Test func pathEdges() {
        #expect(relPath(#"\\Server\Share\Work\src\code.swift"#, "//server/share/work/") == "src/code.swift")
        #expect(relPath(#"C:\work2\a.swift"#, #"C:\work"#) == #"C:\work2\a.swift"#)
        #expect(relPath(#"e:\file.swift"#, #"D:\"#) == #"e:\file.swift"#)
        #expect(relPath("c:/work/p/a.swift", #"C:\work\p"#) == "a.swift")
        #expect(relPath(#"d:\"#, "D:///") == ".")
        #expect(relPath("/work/A/file", "/work/a") == "/work/A/file")
        #expect(relPath("/work/p/a.swift", "  ") == "/work/p/a.swift")
        #expect(relPath("swift /work/p/a.swift", "/work/p") == "swift /work/p/a.swift")
        #expect(relPath("/", "/") == ".")
        #expect(relPath("/work/p", "/work/p/") == ".")
    }

    @Test func summaryUsesFirstSeenTalliesAndTimeThresholds() {
        let blocks = [thinking("th", 3000), block("tools", .tools([
            .init(id: "run", kind: .run, failed: true, startedAtMs: 0, endedAtMs: 60_000),
            .init(id: "read", kind: .read), .init(id: "read2", kind: .read), .init(id: "search", kind: .search),
            .init(id: "edit1", kind: .edit, summary: "a.swift", added: 3, removed: 1),
            .init(id: "edit2", kind: .edit, summary: "a.swift", added: 2), .init(id: "run2", kind: .run),
        ]))]
        let full = ProcessSummary(blocks: blocks, turnDurationMs: 130_000)
        #expect(full.line == "已处理 2 分 10 秒 · 运行 2 条命令 · 查看 2 个文件 · 搜索 1 次 · 修改 1 个文件 +5 −1")
        #expect(full.failed == 1 && full.errorLabel == "1 个出错" && full.durationMs == 130_000)
        #expect(ProcessSummary(blocks: blocks, turnDurationMs: 999).header == "已处理 1 分 3 秒")
        #expect(ProcessSummary(blocks: [thinking("th", 5000)]).line == "已处理 5 秒")
        #expect(ProcessSummary(blocks: [block("tools", .tools([.init(id: "read", kind: .read)]))]).line == "已处理 · 查看 1 个文件")
        #expect(processTime(400).isEmpty && processTime(63_000) == "1 分 3 秒")
        #expect(processTime(3_600_000) == "1 小时 0 分")
    }

    @Test func foldKeepsTrailingAnswerAndOnlyFoldsRunsWithProcess() throws {
        let blocks = [words("intro"), thinking("thought", 2_000), tools("tools1", .run), words("mid"), tools("tools2", .read),
                      words("answer"), block("out", .files([.with { $0.name = "out.png" }]))]
        let result = FinishedProcess(blocks: blocks, turnDurationMs: 130_000)
        #expect(result.pieces.map(\.id) == ["intro", "answer", "out"])
        #expect(result.finalAnswer.map(\.id) == ["answer", "out"])
        let fold = try #require(result.pieces.compactMap(folded).first)
        #expect(fold.blocks.map(\.id) == ["intro", "thought", "tools1", "mid", "tools2"])
        #expect(!fold.opensByDefault && fold.summary.durationMs == 130_000)
        #expect(FinishedProcess(blocks: [words("intro"), notice("info", .info)]).pieces.compactMap(folded).isEmpty)
        #expect(FinishedProcess(blocks: [tools("solo", .run, failed: true), words("reply")]).pieces.compactMap(folded).first?.opensByDefault == true)
        #expect(FinishedProcess(blocks: [tools("solo", .run)]).pieces.compactMap(folded).first?.opensByDefault == true)
    }

    @Test func pendingCardsAndHazardNoticesStayInPlace() {
        let pending = block("card", .interaction(.with { $0.state = .pending }))
        let answered = block("answered", .interaction(.with { $0.state = .resolved }))
        let blocks = [thinking("thinking", 3000), notice("info", .info), answered, notice("warn", .warning),
                      tools("run", .run), pending, notice("err", .error)]
        let result = FinishedProcess(blocks: blocks, turnDurationMs: 130_000)
        #expect(result.pieces.map(\.id) == ["thinking", "warn", "run", "card", "err"])
        let folds = result.pieces.compactMap(folded)
        #expect(folds.map { $0.blocks.map(\.id) } == [["thinking", "info", "answered"], ["run"]])
        #expect(folds.map(\.opensByDefault) == [true, true])
        #expect(folds.map { $0.summary.durationMs } == [3000, 0])
        #expect(folds.map { $0.summary.failed } == [0, 0])
    }

    @Test func finalReplyStaysVisibleBeforeTrailingMetadata() throws {
        let report = block("out", .files([.with { $0.name = "report.pdf" }]))
        let blankText = block("blank", .text(.with { $0.text = " \n\t" }))
        let emptyFiles = block("empty", .files([]))
        let compacted = notice("compacted", .info)
        let blocks = [thinking("thought", 1000), words("progress"), tools("check", .run), words("answer"),
                      report, compacted, blankText, emptyFiles]
        let result = FinishedProcess(blocks: blocks)
        #expect(result.finalAnswer.map(\.id) == ["answer", "out"])
        #expect(result.pieces.map(\.id) == ["thought", "answer", "out", "compacted"])
        let fold = try #require(result.pieces.compactMap(folded).first)
        #expect(fold.blocks.map(\.id) == ["thought", "progress", "check"])
        #expect(!fold.opensByDefault)

        let trailingTool = FinishedProcess(blocks: [thinking("thought", 1000), words("answer"), report, tools("after", .run)])
        #expect(trailingTool.pieces.map(\.id) == ["thought", "answer", "out", "after"])
        #expect(trailingTool.finalAnswer.map(\.id) == ["answer", "out"])

        for tail in [blankText, emptyFiles, report] {
            let withoutText = FinishedProcess(blocks: [tools("check", .run), tail])
            #expect(withoutText.finalAnswer.isEmpty)
            #expect(withoutText.pieces.compactMap(folded).first?.opensByDefault == true)
        }
    }

    @Test func changesAggregateByWirePathAndRetainDiffsAndPreview() {
        let edits: [ProcessCall] = [
            .init(id: "e1", kind: .edit, summary: "Edit first", filePath: "/repo/a", diff: "+a\n", added: 3, removed: 1),
            .init(id: "e2", kind: .edit, summary: "/repo/b", diff: "+b", added: 2),
            .init(id: "e3", kind: .edit, summary: "Edit again", filePath: "/repo/a", diff: "-c", added: 1, removed: 2),
            .init(id: "e4", kind: .edit, summary: "/repo/failed", diff: "+fails", added: 9, removed: 9, failed: true),
            .init(id: "empty", kind: .edit),
            .init(id: "unnamed", kind: .edit, diff: "+unknown", added: 1),
        ]
        let children = [ProcessCall(id: "child", kind: .edit, filePath: "/outside/c", diff: "+child", added: 1),
                        ProcessCall(id: "bad-child", kind: .run, failed: true, startedAtMs: 0, endedAtMs: 9000)]
        let agent = block("agent", .subagent(.init(id: "parent", kind: .agent, failed: true), children: children))
        let blocks = [block("edits", .tools(edits)), agent]
        let changes = ProcessChanges(blocks: blocks, cwd: "/repo")
        #expect(changes.header == "改了 4 个文件 +8 −3")
        #expect(changes.files.map(\.path) == ["a", "b", "未命名文件", "/outside/c"])
        #expect(changes.preview.map(\.path) == ["a", "b", "未命名文件"])
        #expect(changes.moreLabel == "还有 1 个")
        #expect(changes.files.first?.diffs.map(\.id) == ["e1", "e3"])
        #expect(changes.files.first?.diffs.map(\.text) == ["+a\n", "-c"])
        #expect(changes.files.first?.diff == "+a\n-c")
        let summary = ProcessSummary(blocks: blocks)
        #expect(summary.parts == ["修改 5 个文件 +16 −12", "子 agent 1 个"])
        #expect(summary.failed == 2 && summary.durationMs == 0)
        let successfulAgent = block("agent", .subagent(.init(id: "parent", kind: .agent), children: children))
        #expect(ProcessSummary(blocks: [successfulAgent]).failed == 1)
        #expect(ProcessChanges(blocks: [successfulAgent], cwd: "/repo").moreLabel == nil)
    }

    @Test func wireUpdatesResultsAttachmentsAndErrorTurn() throws {
        let turn = Turn.with {
            $0.turnID = "turn"; $0.seqFrom = 1; $0.seqTo = 8; $0.state = .done
            $0.startedAtMs = 1000; $0.endedAtMs = 131_000
            $0.shared = [.with { $0.seq = 7; $0.name = "result.png" }]
        }
        let transcript: [Item] = [
            .with { $0.seq = 1; $0.kind = .text; $0.role = .user; $0.text = "Fix it" },
            .with { $0.seq = 2; $0.kind = .toolUse; $0.toolUseID = "edit"; $0.toolKind = .edit; $0.tsMs = 1000 },
            .with { $0.seq = 3; $0.kind = .text; $0.role = .assistant; $0.text = "Working" },
            .with { $0.seq = 4; $0.kind = .toolUse; $0.toolUseID = "edit"; $0.toolSummary = "Edit first"; $0.diff = "+old" },
            .with { $0.seq = 5; $0.kind = .toolResult; $0.toolUseID = "edit"; $0.tsMs = 3000
                $0.filePath = #"C:\work\a.swift"#; $0.diff = "+new"; $0.linesAdded = 1 },
            .with { $0.seq = 6; $0.kind = .notice; $0.noticeKind = "api_error"; $0.apiError.gaveUp = true },
            .with { $0.seq = 7; $0.kind = .toolResult },
            .with { $0.seq = 8; $0.kind = .text; $0.role = .assistant; $0.text = "Answer" },
        ]
        let model = TurnProcess(turn: turn, items: items(transcript), cwd: "c:/work")
        let result = try #require(model.finished)
        #expect(result.pieces.map(\.id) == ["turn-tools-2", "turn-notice-6", "turn-shared-7", "turn-text-8"])
        #expect(result.finalAnswer.map(\.id) == ["turn-text-8"])
        let fold = try #require(result.pieces.compactMap(folded).first)
        #expect(fold.summary.line == "已处理 2 分 10 秒 · 修改 1 个文件 +1 −0")
        #expect(!fold.opensByDefault && model.chatFold?.opensByDefault == false)
        #expect(model.changes?.files.first?.path == "a.swift")
        #expect(model.changes?.files.first?.diff == "+new")
        #expect(model.changes?.files.first?.diffs.map(\.id) == ["edit"])
        let groups = fold.blocks.flatMap(\.toolGroups)
        guard case .single(let call) = try #require(groups.first) else { Issue.record("Expected one call"); return }
        #expect(call.subject(relativeTo: "c:/work") == "a.swift" && call.time == "2 秒")
    }

    @Test func wireStepFallbackAndPlacedPendingCard() throws {
        let turn = Turn.with {
            $0.turnID = "old"; $0.seqFrom = 1; $0.seqTo = 8; $0.state = .interrupted
            $0.answer = "Legacy answer"
            $0.edits = [.with { $0.path = "/repo/a.swift"; $0.linesAdded = 1 }]
            $0.interjections = ["Add a test"]
            $0.interjectionSeqs = [5]
            $0.steps = [
                .with { $0.kind = .tools; $0.seqFrom = 2; $0.seqTo = 3; $0.count = 2; $0.startedAtMs = 1000; $0.endedAtMs = 3000 },
                .with { $0.kind = .tools; $0.seqFrom = 6; $0.seqTo = 7; $0.tools = [.with { $0.kind = .edit; $0.count = 1 }] },
            ]
        }
        let card = block("pending", .interaction(.with { $0.id = "card"; $0.state = .pending }))
        let model = TurnProcess(turn: turn, items: [1: .with { $0.seq = 1 }, 8: .with { $0.seq = 8 }], cwd: "/repo",
                                insertions: [.init(beforeSeq: 4, block: card)])
        let result = try #require(model.finished)
        #expect(result.pieces.map(\.id) == ["old-step-2-0", "pending", "old-j0", "old-answer"])
        #expect(result.pieces.compactMap(folded).map { $0.summary.line } == ["已处理 2 秒 · 其它工具 2 次", "已处理 · 修改 1 个文件"])
        #expect(result.pieces.compactMap(folded).flatMap(\.blocks).flatMap(\.toolGroups).isEmpty)
        #expect(model.changes?.header == "改了 1 个文件 +1 −0")
        #expect(model.changes?.files.first?.diffs.isEmpty == true)
        #expect(model.chatFold?.summary.parts == ["其它工具 2 次", "修改 1 个文件"])
    }

    @Test func runningActivityAndLatestBatch() throws {
        let turn = Turn.with {
            $0.turnID = "active"; $0.seqFrom = 1; $0.seqTo = 3; $0.state = .running
            $0.startedAtMs = 1000; $0.activityKind = .read; $0.activity = "/repo/b.swift"; $0.activitySinceMs = 50_000
        }
        let transcript: [Item] = [
            .with { $0.seq = 1; $0.kind = .toolUse; $0.toolKind = .read; $0.toolUseID = "a"; $0.tsMs = 1000 },
            .with { $0.seq = 2; $0.kind = .toolResult; $0.toolUseID = "a"; $0.tsMs = 2000 },
            .with { $0.seq = 3; $0.kind = .toolUse; $0.toolKind = .read; $0.toolUseID = "b"; $0.tsMs = 50_000 },
        ]
        let running = TurnProcess(turn: turn, items: items(transcript))
        #expect(running.finished == nil && running.changes == nil)
        #expect(running.activeBatchID == "a" && running.latestRunningBatchID == "a")
        #expect(running.activity?.line(at: 62_000) == "读 2 个文件 · 12 秒")
        #expect(running.activity?.totalLabel(at: 62_000) == "共 1 分 1 秒")
        let last = try #require(running.blocks.last?.toolGroups.compactMap(batch).first)
        #expect(running.opensByDefault(last))
        #expect(TurnProcess(turn: turn, items: items(transcript), waiting: true).activity == nil)

        var writing = turn
        writing.activityKind = .unspecified
        let stream = TurnProcess(turn: writing, items: items(transcript), live: "Reply")
        #expect(stream.activeBatchID == nil && stream.latestRunningBatchID == nil && !stream.opensByDefault(last))
        #expect(stream.streamingBlockID == "active-live" && stream.streamingBlockID == stream.blocks.last?.id)
        #expect(stream.activity?.line(at: 50_500) == "正在写")
        #expect(TurnProcess(turn: writing).activity?.label == "思考中")
        writing.activityKind = .run
        writing.activity = "npm test"
        #expect(TurnProcess(turn: writing).activity?.line(at: 62_000) == "运行 npm test · 12 秒")

        var noPending = turn
        noPending.seqTo = 4
        let done = Item.with { $0.seq = 4; $0.kind = .toolResult; $0.toolUseID = "b"; $0.tsMs = 53_000 }
        let afterResult = TurnProcess(turn: noPending, items: items(transcript + [done]))
        #expect(afterResult.activeBatchID == "a" && afterResult.latestRunningBatchID == nil)
        let other = Item.with { $0.seq = 4; $0.kind = .toolUse; $0.toolKind = .tasks; $0.toolUseID = "tasks" }
        let afterSingleton = TurnProcess(turn: noPending, items: items(transcript + [other]))
        #expect(afterSingleton.activeBatchID == nil && !afterSingleton.opensByDefault(last))
    }

    @Test func rawSubagentChildrenAndFilesOnlyChat() throws {
        let turn = Turn.with {
            $0.turnID = "sub"; $0.seqFrom = 1; $0.seqTo = 4; $0.state = .done
            $0.shared = [.with { $0.seq = 4; $0.name = "result.png" }]
        }
        let transcript: [Item] = [
            .with { $0.seq = 1; $0.kind = .toolUse; $0.toolKind = .agent; $0.toolUseID = "parent" },
            .with { $0.seq = 2; $0.kind = .toolUse; $0.toolKind = .edit; $0.toolUseID = "child"; $0.parentToolUseID = "parent"; $0.filePath = "a.swift" },
            .with { $0.seq = 3; $0.kind = .toolResult; $0.toolUseID = "child"; $0.parentToolUseID = "parent"; $0.diff = "+one"; $0.linesAdded = 1 },
            .with { $0.seq = 4; $0.kind = .toolResult; $0.toolUseID = "parent"; $0.text = "Done" },
        ]
        let model = TurnProcess(turn: turn, items: items(transcript))
        let fold = try #require(model.finished?.pieces.compactMap(folded).first)
        #expect(fold.summary.parts == ["子 agent 1 个"] && fold.opensByDefault)
        #expect(model.chatFold?.opensByDefault == true)
        #expect(model.changes?.files.first?.diffs.map(\.id) == ["child"])
        guard case .subagent(let parent, let children) = try #require(fold.blocks.first).content else {
            Issue.record("Expected a subagent with child calls"); return
        }
        #expect(parent.output == "Done" && children.map(\.id) == ["child"])
    }

    private func block(_ id: String, _ content: ProcessBlock.Content) -> ProcessBlock { ProcessBlock(id: id, content: content) }
    private func words(_ id: String) -> ProcessBlock { block(id, .text(.with { $0.kind = .text; $0.text = id })) }
    private func tools(_ id: String, _ kind: ToolKind, failed: Bool = false) -> ProcessBlock {
        block(id, .tools([.init(id: id, kind: kind, failed: failed)]))
    }

    private func thinking(_ id: String, _ ms: Int64) -> ProcessBlock {
        block(id, .thinking(.with { $0.kind = .thinking; $0.startedAtMs = 1000; $0.endedAtMs = 1000 + ms }))
    }

    private func notice(_ id: String, _ tone: ProcessNoticeTone) -> ProcessBlock {
        block(id, .notice(.with { $0.kind = .notice; $0.text = id }, tone: tone))
    }

    private func items(_ transcript: [Item]) -> [UInt64: Item] { Dictionary(uniqueKeysWithValues: transcript.map { ($0.seq, $0) }) }

    private func label(_ group: ProcessToolGroup) -> String {
        switch group {
        case .batch(let batch): batch.label
        case .single(let call): call.verb
        }
    }

    private func batch(_ group: ProcessToolGroup) -> ProcessBatch? {
        if case .batch(let batch) = group { batch } else { nil }
    }

    private func folded(_ piece: ProcessPiece) -> ProcessFold? {
        if case .fold(let fold) = piece { fold } else { nil }
    }
}
