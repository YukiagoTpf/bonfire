import Foundation

/// Cards or notices already placed by the timeline. Wire interactions have no item seq.
struct ProcessInsertion {
    let beforeSeq: UInt64
    let block: ProcessBlock
}

/// The presentation model shared by the session and Fire Keeper timelines.
struct TurnProcess {
    let blocks: [ProcessBlock]
    let finished: FinishedProcess?
    let chatFold: ProcessFold?
    let changes: ProcessChanges?
    let activity: ProcessActivity?
    let activeBatchID: String?
    let latestRunningBatchID: String?
    let streamingBlockID: String?

    init(turn: Turn, items: [UInt64: Item] = [:], cwd: String = "", live: String = "", waiting: Bool = false,
         background: [BackgroundTask] = [],
         insertions: [ProcessInsertion] = []) {
        let rawItems = Self.coveredItems(turn, items)
        let running = turn.state == .running
        var builder = TurnProcessBuilder(turn: turn, insertions: insertions)
        if let rawItems {
            builder.appendItems(rawItems, background: background)
        } else {
            builder.appendSteps()
        }
        builder.appendTail(live: running ? live : "")
        let source = builder.blocks
        let merged = ProcessBlock.mergeAdjacentTools(source)
        blocks = merged
        streamingBlockID = running && !live.isEmpty ? merged.last?.id : nil

        var activeBatch: ProcessBatch?
        if running, case .batch(let batch) = merged.last?.toolGroups.last { activeBatch = batch }
        activeBatchID = activeBatch?.id
        latestRunningBatchID = activeBatch?.running == true ? activeBatch?.id : nil
        activity = running && !waiting ? Self.currentActivity(turn, source: source, writing: !live.isEmpty) : nil

        if running {
            finished = nil
            chatFold = nil
            changes = nil
        } else {
            let start = turn.startedAtMs > 0 ? turn.startedAtMs : turn.steps.first?.startedAtMs ?? 0
            let duration = start > 0 ? processDuration(from: start, to: turn.endedAtMs) : 0
            let turnDuration = duration >= 1000 ? duration : turn.stats.durationMs
            finished = FinishedProcess(blocks: source, turnDurationMs: turnDuration)
            chatFold = Self.makeChatFold(source, id: turn.turnID + "-chat-process", turnDurationMs: turnDuration)
            let edits = rawItems == nil ? ProcessChanges(edits: turn.edits, cwd: cwd) : ProcessChanges(blocks: source, cwd: cwd)
            changes = edits.files.isEmpty ? nil : edits
        }
    }

    func opensByDefault(_ batch: ProcessBatch) -> Bool { batch.failed > 0 || batch.id == activeBatchID }

    static func subagentTranscriptRanges(in turns: [Turn]) -> [ClosedRange<UInt64>] {
        turns.compactMap { turn in
            guard turn.state != .running, !turn.abandoned, turn.seqFrom > 0, turn.seqTo >= turn.seqFrom,
                  turn.steps.contains(where: { $0.kind == .tools && $0.tools.contains { $0.kind == .agent && $0.count > 0 } })
            else { return nil }
            return turn.seqFrom...turn.seqTo
        }
    }

    private static func coveredItems(_ turn: Turn, _ items: [UInt64: Item]) -> [Item]? {
        guard turn.seqFrom > 0, turn.seqTo >= turn.seqFrom,
              turn.seqTo - turn.seqFrom < UInt64(items.count) else { return nil }
        var ordered: [Item] = []
        for seq in turn.seqFrom...turn.seqTo {
            guard let item = items[seq] else { return nil }
            ordered.append(item)
        }
        return ordered
    }

    private static func currentActivity(_ turn: Turn, source: [ProcessBlock], writing: Bool) -> ProcessActivity {
        let kind = turn.activityKind
        let since = turn.activitySinceMs > 0 ? turn.activitySinceMs : turn.startedAtMs
        let about = kind == .read || kind == .edit ? turn.activity.replacingOccurrences(of: "\\", with: "/") : turn.activity
        var label = activityLabel(kind, about)
        if kind == .unspecified && writing {
            label = "正在写"
        } else if kind == .read {
            for block in source.reversed() {
                guard case .tools(let calls) = block.content, let call = calls.last(where: \.running) else { continue }
                let reads = calls.count { $0.kind == .read }
                if call.kind == .read && reads > 1 { label = "读 \(reads) 个文件" }
                break
            }
        }
        return ProcessActivity(label: label, sinceMs: since, turnStartedAtMs: turn.startedAtMs)
    }

    private static func makeChatFold(_ blocks: [ProcessBlock], id: String, turnDurationMs: Int64) -> ProcessFold? {
        let tools = blocks.filter { block in
            switch block.content {
            case .tools(let calls): !calls.isEmpty
            case .toolSummary(let steps): steps.contains { !$0.processTallies.isEmpty }
            default: false
            }
        }
        guard !tools.isEmpty else { return nil }
        let merged = ProcessBlock.mergeAdjacentTools(tools)
        let summary = ProcessSummary(blocks: merged, turnDurationMs: turnDurationMs)
        let hasReply = blocks.contains { block in
            if case .text(let step) = block.content { return !step.text.trimmed.isEmpty }
            return false
        }
        return ProcessFold(id: id, blocks: merged, summary: summary, opensByDefault: summary.failed > 0 || !hasReply)
    }
}

private struct TurnProcessBuilder {
    let turn: Turn
    private(set) var blocks: [ProcessBlock] = []
    private let events: [ProcessInsertion]
    private var eventIndex = 0
    private var calls: [ProcessCall] = []
    private var shared: [Attachment] = []
    private var files: [Attachment] = []
    private var callBlockID = ""
    private var fileBlockID = ""

    init(turn: Turn, insertions: [ProcessInsertion]) {
        self.turn = turn
        let team = Set(turn.teamInterjections.map(Int.init))
        let attachments = Dictionary(grouping: turn.interjectionAttachments, by: \.seq)
        let legacyPlace = turn.state == .running ? UInt64.max : turn.steps.last(where: { $0.kind == .text })?.seqFrom ?? UInt64.max
        let placed = turn.interjectionSeqs.count == turn.interjections.count
        var events: [ProcessInsertion] = []
        for (index, text) in turn.interjections.enumerated() {
            let fromTeam = team.contains(index)
            if fromTeam && turn.fromTeam { continue }
            let seq = placed ? turn.interjectionSeqs[index] : legacyPlace
            let block = ProcessBlock(id: "\(turn.turnID)-j\(index)", content: .interjection(text, attachments: attachments[seq] ?? [], fromTeam: fromTeam))
            events.append(ProcessInsertion(beforeSeq: seq, block: block))
        }
        events.append(contentsOf: insertions)
        self.events = events.sorted { $0.beforeSeq < $1.beforeSeq }
    }

    mutating func appendItems(_ items: [Item], background: [BackgroundTask]) {
        let tools = TurnTools(items)
        let running = turn.state == .running
        var children: [String: [Item]] = [:]
        var turnTasks: [String: BackgroundTask] = [:]
        for item in items {
            if item.hasBackgroundTask, !item.backgroundTask.toolUseID.isEmpty {
                turnTasks[item.backgroundTask.toolUseID] = item.backgroundTask
            }
            guard let use = tools.calls[item.seq], !use.parentToolUseID.isEmpty else { continue }
            children[use.parentToolUseID, default: []].append(use)
        }
        var latestTasks: [String: BackgroundTask] = [:]
        for task in background where task.kind == "agent" && !task.toolUseID.isEmpty {
            latestTasks[task.toolUseID] = task
        }
        let sharedBySeq = Dictionary(grouping: turn.shared, by: \.seq)
        let promptBlobs = Set(turn.promptAttachments.map(\.blobID).filter { !$0.isEmpty })
        var seenImages: Set<String> = []
        var stepIndex = 0
        for item in items {
            placeEvents(through: item.seq)
            if item.parentToolUseID.isEmpty {
                switch item.kind {
                case .toolUse:
                    if let use = tools.calls[item.seq] {
                        let call = ProcessCall(use: use, result: tools.results[use.toolUseID], running: running)
                        if call.kind == .agent {
                            let updates = [turnTasks[use.toolUseID], latestTasks[use.toolUseID]].compactMap { $0 }
                            let childRunning = updates.last.map { $0.state == "running" } ?? call.running
                            let steps = (children[use.toolUseID] ?? []).map {
                                ProcessCall(use: $0, result: tools.results[$0.toolUseID], running: childRunning)
                            }
                            let row = ProcessSubagent(call: call, task: updates, children: steps)
                            append(.subagent(row), id: "agent-\(item.seq)")
                        } else {
                            if calls.isEmpty {
                                flushFiles()
                                callBlockID = "\(turn.turnID)-tools-\(item.seq)"
                            }
                            calls.append(call)
                        }
                    }
                case .text where item.role == .assistant && !item.text.trimmed.isEmpty:
                    append(.text(.with { step in
                        step.kind = .text; step.text = item.text; step.seqFrom = item.seq; step.seqTo = item.seq
                        step.textFullSize = UInt32(clamping: item.fullSize); step.startedAtMs = item.tsMs
                    }), id: "text-\(item.seq)")
                case .thinking:
                    while stepIndex < turn.steps.count && turn.steps[stepIndex].seqTo < item.seq { stepIndex += 1 }
                    let step = stepIndex < turn.steps.count ? turn.steps[stepIndex] : nil
                    let containing = step.flatMap { $0.kind == .thinking && $0.seqFrom <= item.seq ? $0 : nil }
                    append(.thinking(.with { thought in
                        thought.kind = .thinking; thought.text = item.text; thought.seqFrom = item.seq; thought.seqTo = item.seq
                        if let containing, containing.startedAtMs > 0 {
                            let ms = containing.processDurationMs
                            let seconds = ms / 1000 + (ms % 1000 >= 500 ? 1 : 0)
                            let count = Int64(max(1, containing.count))
                            let roundedSeconds = seconds / count + (seconds % count * 2 >= count ? 1 : 0)
                            thought.startedAtMs = containing.startedAtMs
                            let maxSeconds = (Int64.max - thought.startedAtMs) / 1000
                            thought.endedAtMs = thought.startedAtMs + min(roundedSeconds, maxSeconds) * 1000
                        }
                    }), id: "thinking-\(item.seq)")
                case .image where item.hasImage && !promptBlobs.contains(item.image.blobID):
                    if item.role == .user && item.toolUseID.isEmpty && blocks.isEmpty && calls.isEmpty && files.isEmpty { break }
                    var attachment = Attachment(item.image)
                    attachment.seq = item.seq
                    if !attachment.blobID.isEmpty { seenImages.insert(attachment.blobID) }
                    append(.files([attachment]), id: "image-\(item.seq)")
                case .notice:
                    let step = Step.with {
                        $0.kind = .notice; $0.label = item.noticeKind; $0.text = item.text
                        $0.seqFrom = item.seq; $0.seqTo = item.seq; $0.textFullSize = UInt32(clamping: item.fullSize)
                        if item.hasApiError { $0.apiError = item.apiError }
                        if item.hasCompaction { $0.compaction = item.compaction }
                        if item.noticeKind.hasPrefix("raw:") && !item.rawJson.isEmpty { $0.text = item.rawJson }
                    }
                    appendNotice(step, isError: item.isError)
                default:
                    break
                }
            }
            let sent = sharedBySeq[item.seq] ?? (item.kind == .toolResult ? item.attachments : [])
            shared.append(contentsOf: sent)
        }
        flushCalls()
        let unplaced = turn.shared.filter { $0.seq < turn.seqFrom || $0.seq > turn.seqTo }
        appendFiles(unplaced, id: "\(turn.turnID)-shared")
        appendFiles(turn.images.filter { !seenImages.contains($0.blobID) }, id: "\(turn.turnID)-images")
    }

    mutating func appendSteps() {
        let sent = turn.shared.sorted { $0.seq < $1.seq }
        var sentIndex = 0
        let lastTools = turn.steps.lastIndex { $0.kind == .tools }
        for (index, step) in turn.steps.enumerated() {
            placeEvents(through: step.seqFrom)
            let id = "step-\(step.seqFrom)-\(index)"
            switch step.kind {
            case .text where !step.text.trimmed.isEmpty: append(.text(step), id: id)
            case .thinking: append(.thinking(step), id: id)
            case .tools: append(.toolSummary([step]), id: id)
            case .notice: appendNotice(step, id: id)
            default: break
            }
            let start = sentIndex
            while sentIndex < sent.count && sent[sentIndex].seq <= step.seqTo { sentIndex += 1 }
            appendFiles(Array(sent[start..<sentIndex]), id: "\(turn.turnID)-shared-\(step.seqFrom)")
            if index == lastTools { appendFiles(turn.images, id: "\(turn.turnID)-images") }
        }
        appendFiles(Array(sent[sentIndex...]), id: "\(turn.turnID)-shared")
        if lastTools == nil { appendFiles(turn.images, id: "\(turn.turnID)-images") }
    }

    mutating func appendTail(live: String) {
        placeEvents(through: .max)
        if !turn.answer.trimmed.isEmpty && !blocks.contains(where: { if case .text = $0.content { true } else { false } }) {
            append(.text(.with { $0.kind = .text; $0.text = turn.answer; $0.seqFrom = turn.seqTo; $0.seqTo = turn.seqTo }), id: "answer")
        }
        if !live.isEmpty { append(.text(.with { $0.kind = .text; $0.text = live }), id: "live") }
        flushFiles()
    }

    private mutating func placeEvents(through seq: UInt64) {
        while eventIndex < events.count && events[eventIndex].beforeSeq <= seq {
            flushCalls()
            flushFiles()
            blocks.append(events[eventIndex].block)
            eventIndex += 1
        }
    }

    private mutating func append(_ content: ProcessBlock.Content, id: String) {
        flushCalls()
        let id = "\(turn.turnID)-\(id)"
        if case .files(let files) = content {
            appendFiles(files, id: id)
        } else {
            flushFiles()
            blocks.append(ProcessBlock(id: id, content: content))
        }
    }

    private mutating func appendNotice(_ step: Step, id: String? = nil, isError: Bool = false) {
        let tone: ProcessNoticeTone
        switch step.label {
        case "interrupted", "unchanged", "queue_add", "queue_take", "branch": return
        case "api_error", "error", "tool_error": tone = .error
        case "warning": tone = .warning
        default: tone = isError ? .error : .info
        }
        append(.notice(step, tone: tone), id: id ?? "notice-\(step.seqFrom)")
    }

    private mutating func flushCalls() {
        if !calls.isEmpty {
            blocks.append(ProcessBlock(id: callBlockID, content: .tools(calls)))
            calls = []
        }
        if let first = shared.first {
            appendFiles(shared, id: "\(turn.turnID)-shared-\(first.seq)")
            shared = []
        }
    }

    private mutating func appendFiles(_ next: [Attachment], id: String) {
        guard !next.isEmpty else { return }
        if files.isEmpty { fileBlockID = id }
        files.append(contentsOf: next)
    }

    private mutating func flushFiles() {
        guard !files.isEmpty else { return }
        blocks.append(ProcessBlock(id: fileBlockID, content: .files(files)))
        files = []
    }
}

private extension ProcessCall {
    init(use: Item, result: Item?, running: Bool) {
        let summary = use.toolSummary.isEmpty ? (use.filePath.isEmpty ? use.toolName : use.filePath) : use.toolSummary
        let succeeded = result?.isError == false
        self.init(id: use.toolUseID.isEmpty ? "seq-\(use.seq)" : use.toolUseID,
                  kind: normalizedProcessKind(use.toolKind), summary: summary, filePath: use.filePath,
                  input: use.toolInput, output: result?.text ?? "", diff: use.diff,
                  added: succeeded ? Int(use.linesAdded) : 0, removed: succeeded ? Int(use.linesRemoved) : 0,
                  failed: result?.isError == true, running: running && result == nil,
                  startedAtMs: use.tsMs > 0 ? use.tsMs : nil, endedAtMs: result.flatMap { $0.tsMs > 0 ? $0.tsMs : nil })
    }
}
