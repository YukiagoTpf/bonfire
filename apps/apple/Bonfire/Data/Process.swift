import Foundation

/// A renderable tool call. Its id and position come from the first tool-use item.
struct ProcessCall: Equatable, Identifiable {
    let id: String
    let kind: ToolKind
    var summary = ""
    var filePath = ""
    var input = ""
    var output = ""
    var diff = ""
    var added = 0
    var removed = 0
    var failed = false
    var running = false
    var startedAtMs: Int64? = nil
    var endedAtMs: Int64? = nil

    var verb: String {
        switch kind {
        case .run: "运行"
        case .read: "查看"
        case .search: "搜索"
        case .web: "查网页"
        case .edit: "修改"
        case .agent: "子 agent"
        case .tasks: "更新待办"
        default: "调用"
        }
    }

    var durationMs: Int64 { processDuration(from: startedAtMs, to: endedAtMs) }
    var time: String { processTime(durationMs) }
    var editPath: String { filePath.trimmed.isEmpty ? summary.trimmed : filePath.trimmed }

    func subject(relativeTo cwd: String) -> String {
        switch kind {
        case .read, .edit: relPath(filePath.isEmpty ? summary : filePath, cwd)
        default: summary
        }
    }
}

enum ProcessBatchFamily: Equatable {
    case explore, run, edit

    init?(_ kind: ToolKind) {
        switch kind {
        case .read, .search, .web: self = .explore
        case .run: self = .run
        case .edit: self = .edit
        default: return nil
        }
    }
}

struct ProcessBatch: Equatable, Identifiable {
    let id: String
    let family: ProcessBatchFamily
    let calls: [ProcessCall]
    let label: String
    let added: Int
    let removed: Int
    let failed: Int
    let running: Bool
    let durationMs: Int64

    init(family: ProcessBatchFamily, calls: [ProcessCall]) {
        self.id = calls.first?.id ?? "batch"
        self.family = family
        self.calls = calls
        added = calls.reduce(0) { $0 + $1.added }
        removed = calls.reduce(0) { $0 + $1.removed }
        failed = calls.count(where: \.failed)
        running = calls.contains(where: \.running)
        durationMs = calls.reduce(0) { addProcessDuration($0, $1.durationMs) }

        switch family {
        case .run:
            label = "运行了 \(calls.count) 条命令"
        case .edit:
            var files = EditFileCount()
            for call in calls { files.insert(call.editPath) }
            label = "修改了 \(files.count) 个文件"
        case .explore:
            let reads = calls.count { $0.kind == .read }
            let searches = calls.count { $0.kind == .search }
            let webs = calls.count { $0.kind == .web }
            var parts: [String] = []
            if reads > 0 { parts.append("查看了 \(reads) 个文件") }
            if searches > 0 { parts.append(reads > 0 ? "搜索 \(searches) 次" : "搜索了 \(searches) 次") }
            if webs > 0 { parts.append("查了 \(webs) 个网页") }
            label = parts.joined(separator: "，")
        }
    }

    var time: String { running ? "" : processTime(durationMs) }
}

enum ProcessToolGroup: Equatable, Identifiable {
    case single(ProcessCall)
    case batch(ProcessBatch)

    var id: String {
        switch self {
        case .single(let call): call.id
        case .batch(let batch): batch.id
        }
    }

    static func group(_ calls: [ProcessCall]) -> [Self] {
        var groups: [Self] = []
        var start = 0
        while start < calls.count {
            let first = calls[start]
            guard let family = ProcessBatchFamily(first.kind) else {
                groups.append(.single(first))
                start += 1
                continue
            }
            var end = start + 1
            while end < calls.count && ProcessBatchFamily(calls[end].kind) == family { end += 1 }
            if end == start + 1 {
                groups.append(.single(first))
            } else {
                groups.append(.batch(ProcessBatch(family: family, calls: Array(calls[start..<end]))))
            }
            start = end
        }
        return groups
    }
}

enum ProcessNoticeTone: Equatable { case info, warning, error }

/// Ordered content after the user's prompt. IDs survive changes to a call or its result.
struct ProcessBlock: Equatable, Identifiable {
    private enum ToolContent { case calls, summaries }

    enum Content: Equatable {
        case text(Step)
        case files([Attachment])
        case thinking(Step)
        case tools([ProcessCall])
        /// Hub steps still waiting for their raw transcript. Keep their aggregates intact.
        case toolSummary([Step])
        case subagent(ProcessSubagent)
        case notice(Step, tone: ProcessNoticeTone)
        case interaction(Interaction)
        case interjection(String, attachments: [Attachment], fromTeam: Bool)
    }

    let id: String
    var content: Content

    var toolGroups: [ProcessToolGroup] {
        guard case .tools(let calls) = content else { return [] }
        return ProcessToolGroup.group(calls)
    }

    fileprivate var isProcess: Bool {
        switch content {
        case .thinking, .tools, .toolSummary: true
        default: false
        }
    }

    fileprivate var isEmptyContent: Bool {
        switch content {
        case .text(let step): step.text.trimmed.isEmpty
        case .files(let files): files.isEmpty
        default: false
        }
    }

    fileprivate var staysOutside: Bool {
        switch content {
        case .subagent: true
        case .interaction(let card): card.state == .pending
        case .notice(_, let tone): tone == .warning || tone == .error
        default: false
        }
    }

    static func mergeAdjacentTools(_ blocks: [Self]) -> [Self] {
        var out: [Self] = []
        var firstID = ""
        var calls: [ProcessCall] = []
        var steps: [Step] = []
        var merging: ToolContent?

        func flush() {
            guard let merging else { return }
            out.append(Self(id: firstID, content: merging == .calls ? .tools(calls) : .toolSummary(steps)))
            calls = []
            steps = []
        }

        for block in blocks {
            switch block.content {
            case .tools(let next):
                if merging != .calls { flush(); firstID = block.id; merging = .calls }
                calls.append(contentsOf: next)
            case .toolSummary(let next):
                if merging != .summaries { flush(); firstID = block.id; merging = .summaries }
                steps.append(contentsOf: next)
            default:
                flush()
                merging = nil
                out.append(block)
            }
        }
        flush()
        return out
    }
}

private struct EditFileCount {
    var named: Set<String> = []
    var unnamed = 0
    var count: Int { named.count + unnamed }

    mutating func insert(_ path: String) {
        if path.isEmpty { unnamed += 1 } else { named.insert(path) }
    }
}

struct ProcessCountChip: Equatable, Identifiable {
    let kind: ToolKind
    let count: Int
    let label: String
    let added: Int
    let removed: Int

    var id: ToolKind { kind }

    var symbol: BonfireIcon {
        switch kind {
        case .read: .readFile
        case .edit: .editFile
        case .run: .terminal
        case .search: .search
        case .web: .web
        case .agent: .subagent
        case .tasks: .todo
        default: .tool
        }
    }

    var kindKey: String {
        switch kind {
        case .run: "run"
        case .read: "read"
        case .search: "search"
        case .web: "web"
        case .edit: "edit"
        case .agent: "agent"
        case .tasks: "tasks"
        default: "other"
        }
    }
}

struct ProcessSummary: Equatable {
    let parts: [String]
    let chips: [ProcessCountChip]
    let rhythm: [RhythmBar]
    let failed: Int
    let durationMs: Int64

    var header: String { durationMs >= 1000 ? "已处理 \(duration(durationMs))" : "已处理" }
    var line: String { ([header] + parts).joined(separator: " · ") }
    var errorLabel: String? { failed > 0 ? "\(failed) 个出错" : nil }

    init(blocks: [ProcessBlock], turnDurationMs: Int64 = 0) {
        var order: [ToolKind] = []
        var counts: [ToolKind: Int] = [:]
        var files = EditFileCount()
        var failures = 0
        var ms: Int64 = 0
        var added = 0
        var removed = 0

        func count(_ kind: ToolKind, _ n: Int = 1) {
            guard n > 0 else { return }
            let kind = normalizedProcessKind(kind)
            if counts[kind] == nil { order.append(kind) }
            counts[kind, default: 0] += n
        }

        for block in blocks {
            switch block.content {
            case .thinking(let step):
                ms = addProcessDuration(ms, step.processDurationMs)
            case .tools(let calls):
                for call in calls {
                    count(call.kind)
                    if call.failed { failures += 1 }
                    ms = addProcessDuration(ms, call.durationMs)
                    if call.kind == .edit { files.insert(call.editPath) }
                    added += call.added
                    removed += call.removed
                }
            case .toolSummary(let steps):
                for step in steps {
                    for tally in step.processTallies {
                        count(tally.kind, Int(tally.count))
                        if tally.kind == .edit { files.unnamed += Int(tally.count) }
                    }
                    ms = addProcessDuration(ms, step.processDurationMs)
                }
            case .subagent(let row):
                count(.agent)
                failures += row.state == .failed ? 1 : row.children.count(where: \.failed)
            default:
                break
            }
        }

        var builtParts: [String] = []
        var builtChips: [ProcessCountChip] = []
        for kind in order {
            let n = counts[kind, default: 0]
            guard n > 0 else { continue }
            switch kind {
            case .edit:
                guard files.count > 0 else { continue }
                let base = "修改 \(files.count) 个文件"
                let label = added != 0 || removed != 0 ? "\(base) +\(added) −\(removed)" : base
                builtParts.append(label)
                builtChips.append(ProcessCountChip(kind: .edit, count: files.count, label: label, added: added, removed: removed))
            case .run:
                let label = "运行 \(n) 条命令"
                builtParts.append(label)
                builtChips.append(ProcessCountChip(kind: .run, count: n, label: label, added: 0, removed: 0))
            case .read:
                let label = "查看 \(n) 个文件"
                builtParts.append(label)
                builtChips.append(ProcessCountChip(kind: .read, count: n, label: label, added: 0, removed: 0))
            case .search:
                let label = "搜索 \(n) 次"
                builtParts.append(label)
                builtChips.append(ProcessCountChip(kind: .search, count: n, label: label, added: 0, removed: 0))
            case .web:
                let label = "查 \(n) 个网页"
                builtParts.append(label)
                builtChips.append(ProcessCountChip(kind: .web, count: n, label: label, added: 0, removed: 0))
            case .agent:
                let label = "子 agent \(n) 个"
                builtParts.append(label)
                builtChips.append(ProcessCountChip(kind: .agent, count: n, label: label, added: 0, removed: 0))
            case .tasks:
                let label = "更新待办 \(n) 次"
                builtParts.append(label)
                builtChips.append(ProcessCountChip(kind: .tasks, count: n, label: label, added: 0, removed: 0))
            default:
                let label = "其它工具 \(n) 次"
                builtParts.append(label)
                builtChips.append(ProcessCountChip(kind: .other, count: n, label: label, added: 0, removed: 0))
            }
        }
        parts = builtParts
        chips = builtChips
        rhythm = Self.rhythmBars(from: blocks)
        failed = failures
        durationMs = turnDurationMs >= 1000 ? turnDurationMs : ms
    }

    /// Mirrors `blocksToRhythm` in `apps/web/src/model/process.ts` (capped at trailing 16 bars).
    static func rhythmBars(from blocks: [ProcessBlock]) -> [RhythmBar] {
        var bars: [RhythmBar] = []
        for block in blocks {
            switch block.content {
            case .thinking:
                bars.append(RhythmBar(id: block.id, kind: .think))
            case .tools(let calls):
                for call in calls {
                    let kind: RhythmKind = if call.failed {
                        .error
                    } else if call.kind == .edit {
                        .edit
                    } else if call.kind == .run {
                        .run
                    } else {
                        .read
                    }
                    let label = call.summary.isEmpty ? call.verb : call.summary
                    bars.append(RhythmBar(id: call.id, kind: kind, label: label))
                }
            case .toolSummary(let steps):
                for (stepIdx, step) in steps.enumerated() {
                    for (tallyIdx, tally) in step.processTallies.enumerated() {
                        let normalized = normalizedProcessKind(tally.kind)
                        let kind: RhythmKind = normalized == .edit ? .edit : normalized == .run ? .run : .read
                        let cap = min(Int(tally.count), 16)
                        for idx in 0..<cap {
                            bars.append(RhythmBar(id: "\(block.id)-\(stepIdx)-\(tallyIdx)-\(idx)", kind: kind))
                        }
                    }
                }
            case .subagent(let row):
                bars.append(RhythmBar(
                    id: block.id,
                    kind: row.state == .failed ? .error : .run,
                    label: row.kind
                ))
            default:
                break
            }
        }
        return Array(bars.suffix(16))
    }
}

struct ProcessFold: Equatable, Identifiable {
    let id: String
    let blocks: [ProcessBlock]
    let summary: ProcessSummary
    let opensByDefault: Bool
}

enum ProcessPiece: Equatable, Identifiable {
    case block(ProcessBlock)
    case fold(ProcessFold)

    var id: String {
        switch self {
        case .block(let block): block.id
        case .fold(let fold): fold.id
        }
    }
}

struct FinishedProcess: Equatable {
    /// In display order, including the final answer.
    let pieces: [ProcessPiece]
    let finalAnswer: [ProcessBlock]

    init(blocks: [ProcessBlock], turnDurationMs: Int64 = 0) {
        let visible = blocks.filter { !$0.isEmptyContent }
        let answerStart = visible.lastIndex { block in
            if case .text = block.content { return true }
            return false
        }
        let answer: Range<Int>
        if let answerStart {
            var end = answerStart + 1
            while end < visible.endIndex, case .files = visible[end].content { end += 1 }
            answer = answerStart..<end
        } else {
            answer = 0..<0
        }
        finalAnswer = Array(visible[answer])
        var runs: [[ProcessBlock]] = []
        var chunk: [ProcessBlock] = []
        func flush() {
            if !chunk.isEmpty { runs.append(chunk); chunk = [] }
        }
        for (index, block) in visible.enumerated() {
            if answer.contains(index) || block.staysOutside {
                flush()
                runs.append([block])
            } else {
                chunk.append(block)
            }
        }
        flush()

        let foldCount = runs.count { $0.contains(where: \.isProcess) }
        var pieces: [ProcessPiece] = []
        for run in runs {
            if run.contains(where: \.isProcess), let first = run.first {
                let merged = ProcessBlock.mergeAdjacentTools(run)
                let summary = ProcessSummary(blocks: merged, turnDurationMs: foldCount == 1 ? turnDurationMs : 0)
                pieces.append(.fold(ProcessFold(id: first.id, blocks: merged, summary: summary,
                                                opensByDefault: summary.failed > 0 || answer.isEmpty)))
            } else {
                pieces.append(contentsOf: run.map(ProcessPiece.block))
            }
        }
        self.pieces = pieces
    }
}

func processTime(_ ms: Int64) -> String { ms >= 1000 ? duration(ms) : "" }

func processDuration(from start: Int64?, to end: Int64?) -> Int64 {
    guard let start, let end, start >= 0, end > start else { return 0 }
    return end - start
}

private func addProcessDuration(_ left: Int64, _ right: Int64) -> Int64 {
    let (sum, overflow) = left.addingReportingOverflow(right)
    return overflow ? .max : sum
}

func normalizedProcessKind(_ kind: ToolKind) -> ToolKind {
    switch kind {
    case .unspecified, .UNRECOGNIZED: .other
    default: kind
    }
}

extension Bonfire_V1_Step {
    var processDurationMs: Int64 {
        startedAtMs > 0 ? processDuration(from: startedAtMs, to: endedAtMs) : 0
    }

    var processTallies: [Bonfire_V1_ToolTally] {
        if !tools.isEmpty { return tools }
        if count == 0 { return [] }
        return [.with { $0.kind = .other; $0.count = count }]
    }
}
