import SwiftUI
import UIKit

/*
 * A turn as the agent went through it (docs/features.md §3.8,
 * docs/ui-polish.md U1, U2, U3, U5): every answer in order, the work
 * between two answers folded into one line that opens on its steps, what
 * the agent does right now while it runs, and chips that sum the turn up.
 */

typealias Step = Bonfire_V1_Step
typealias ToolKind = Bonfire_V1_ToolKind

/// A turn's content, in order.
private enum Segment: Identifiable {
    case words(Step)
    /// Tool calls, thoughts and notices between two answers.
    case work([Step])
    /// The context compacted: a line across the turn.
    case compaction(Step)
    /// Model API errors in a row: a card (docs/protocol.md §6.8).
    case apiError(Step)
    /// A scheduled wakeup started the turn: a line with what it asked.
    case wakeup(Step)
    /// A background task's end started the turn: a line with its summary.
    case task(Step)
    /// A message the user sent meanwhile, where the agent took it in.
    case interjection(String, seq: UInt64)
    /// Messages the team sent meanwhile, one after another: a faint line
    /// (docs/layout.md §11.3).
    case team([String], seq: UInt64)

    var id: String {
        switch self {
        case .words(let s): "a\(s.seqFrom)"
        case .work(let steps): "w\(steps[0].seqFrom)"
        case .compaction(let s): "c\(s.seqFrom)"
        case .apiError(let s): "e\(s.seqFrom)"
        case .wakeup(let s): "z\(s.seqFrom)"
        case .task(let s): "k\(s.seqFrom)"
        case .interjection(_, let seq): "i\(seq)"
        case .team(_, let seq): "j\(seq)"
        }
    }

    /// Work that holds this item: where a file it sent goes.
    func holds(_ seq: UInt64) -> Bool {
        guard case .work(let steps) = self, seq > 0, let from = steps.first?.seqFrom, let to = steps.last?.seqTo else { return false }
        return from <= seq && seq <= to
    }

    static func of(_ t: Turn) -> [Segment] {
        // Folded before turns carried every answer: the work, then the last one.
        if !t.answer.isEmpty && !t.steps.contains(where: { $0.kind == .text && !$0.text.isEmpty }) {
            var out: [Segment] = []
            var work = t.steps
            while work.last?.kind == .text { work.removeLast() }
            if !work.isEmpty { out.append(.work(work)) }
            if !t.answer.isEmpty {
                out.append(.words(.with { $0.kind = .text; $0.text = t.answer; $0.seqFrom = t.seqTo; $0.seqTo = t.seqTo }))
            }
            return out
        }
        var out: [Segment] = []
        var work: [Step] = []
        // Messages taken in midway go where they came, when the hub says
        // where (docs/ui-polish.md §4, F7).
        var said = placesInterjections(t) ? Array(t.interjections.indices) : []
        let team = Set(TurnFold.teamInterjections(t))
        // The user's as bubbles; the team's one line for those in a row,
        // none in the team's own turn, whose line on top has them.
        func say(_ i: Int) {
            let text = t.interjections[i], seq = t.interjectionSeqs[i]
            guard team.contains(i) else { out.append(.interjection(text, seq: seq)); return }
            if t.fromTeam { return }
            if case .team(let words, let first) = out.last {
                out[out.count - 1] = .team(words + [text], seq: first)
            } else {
                out.append(.team([text], seq: seq))
            }
        }
        for s in t.steps {
            while let next = said.first, t.interjectionSeqs[next] < s.seqFrom {
                if !work.isEmpty { out.append(.work(work)); work = [] }
                say(next)
                said.removeFirst()
            }
            if s.kind == .text {
                // Folded before the hub kept the words: nothing to show.
                if s.text.isEmpty { continue }
                if !work.isEmpty { out.append(.work(work)); work = [] }
                out.append(.words(s))
            } else if s.kind == .notice && s.label == "compacted" {
                if !work.isEmpty { out.append(.work(work)); work = [] }
                out.append(.compaction(s))
            } else if s.kind == .notice && s.label == "api_error" && s.hasApiError {
                if !work.isEmpty { out.append(.work(work)); work = [] }
                out.append(.apiError(s))
            } else if s.kind == .notice && s.label == "wakeup" {
                if !work.isEmpty { out.append(.work(work)); work = [] }
                out.append(.wakeup(s))
            } else if s.kind == .notice && s.label == "task_notification" && s.seqFrom == t.steps.first?.seqFrom {
                // Only the one it starts with; those taken in midway are work.
                out.append(.task(s))
            } else {
                work.append(s)
            }
        }
        if !work.isEmpty { out.append(.work(work)) }
        said.forEach(say)
        return out
    }

    /// Whether the hub said where each message taken in midway came.
    static func placesInterjections(_ t: Turn) -> Bool {
        !t.interjections.isEmpty && t.interjectionSeqs.count == t.interjections.count
    }
}

/// Tool calls by kind, and thoughts, over some steps.
private struct Tally {
    struct Count: Identifiable {
        let kind: ToolKind
        var n: Int
        var id: Int { kind.rawValue }
    }

    var tools: [Count] = []
    var thinking = 0
    var notices = 0
    var calls: Int { tools.reduce(0) { $0 + $1.n } }

    init(_ steps: [Step]) {
        func add(_ k: ToolKind, _ n: Int) {
            if let i = tools.firstIndex(where: { $0.kind == k }) { tools[i].n += n } else { tools.append(Count(kind: k, n: n)) }
        }
        for s in steps {
            switch s.kind {
            case .tools:
                // From a daemon that does not tell kinds apart.
                if s.tools.isEmpty && s.count > 0 { add(.other, Int(s.count)) }
                for c in s.tools { add(c.kind, Int(c.count)) }
            case .thinking: thinking += Int(s.count)
            case .notice: notices += 1
            default: break
            }
        }
    }

    func has(_ k: ToolKind) -> Bool { tools.contains { $0.kind == k } }
}

func toolSymbol(_ k: ToolKind) -> String {
    switch k {
    case .read: "doc.text"
    case .edit: "pencil"
    case .run: "terminal"
    case .search: "magnifyingglass"
    case .web: "globe"
    case .agent: "person.2"
    case .tasks: "checklist"
    case .unspecified: "lightbulb"
    default: "wrench.and.screwdriver"
    }
}

/// A kind of tool call, short: "跑命令".
func toolKindName(_ k: ToolKind) -> String {
    switch k {
    case .read: "读文件"
    case .edit: "改代码"
    case .run: "跑命令"
    case .search: "搜索"
    case .web: "上网"
    case .agent: "子 agent"
    case .tasks: "待办"
    default: "其它工具"
    }
}

/// A turn's calls of one kind, as a chip: "跑了 2 条命令" (docs/ui-polish.md U5).
func toolKindChip(_ k: ToolKind, _ n: Int) -> String {
    switch k {
    case .read: "读了 \(n) 个文件"
    case .edit: "改了 \(n) 处"
    case .run: "跑了 \(n) 条命令"
    case .search: "搜了 \(n) 次"
    case .web: "上网 \(n) 次"
    case .agent: "子 agent \(n) 个"
    case .tasks: "待办 \(n) 次"
    default: "其它工具 \(n) 次"
    }
}

/// What the agent is doing (docs/ui-polish.md U1): a tool call in flight,
/// or, with none, thinking. Prose fields strip Markdown (docs/ui-guidelines.md 9.7).
func activityLabel(_ k: ToolKind, _ about: String) -> String {
    switch k {
    case .unspecified: return "思考中"
    case .read: return "读 \(fileName(about))"
    case .edit: return "改 \(fileName(about))"
    case .run: return "运行 \(about)"
    case .search: return "搜索 \(about)"
    case .web:
        let text = preview(about)
        return text.isEmpty ? "上网查" : "上网查 \(text)"
    case .agent:
        let text = preview(about)
        return text.isEmpty ? "子 agent" : "子 agent：\(text)"
    case .tasks: return "更新待办"
    default:
        let text = preview(about)
        return text.isEmpty ? "调用工具" : "调用 \(text)"
    }
}

/// The last part of a path.
func fileName(_ path: String) -> String {
    let last = path.split(separator: "/").last.map(String.init) ?? ""
    return last.isEmpty ? path : last
}

/// A path inside the session's directory, relative to it.
func relPath(_ path: String, _ cwd: String) -> String {
    let dir = cwd.hasSuffix("/") ? String(cwd.dropLast()) : cwd
    return !dir.isEmpty && path.hasPrefix(dir + "/") ? String(path.dropFirst(dir.count + 1)) : path
}

/// One turn. [open] holds which of its work lines are opened; [loadItems]
/// fetches a range's items for them; [onQuote] puts an answer into the box;
/// [live] is what the agent writes now, for the turn under way.
struct TurnView<B: View>: View {
    let turn: Turn
    let cwd: String
    let items: [UInt64: Item]
    @Binding var open: Set<String>
    let loadItems: (UInt64, UInt64) async -> Void
    let onQuote: (String) -> Void
    var live = ""
    /// Tries the turn again after the agent gave up on a passing error;
    /// given for the latest turn only.
    var onRetry: (() -> Void)?
    /// The team's words this turn starts a run of (TurnFold.teamWords):
    /// one line on top, in place of its prompt.
    var teamWords: [String] = []
    /// The session waits on the user: no activity spinner (docs/ui-guidelines.md 9.7).
    var waiting = false
    @ViewBuilder let bubble: (String, String?, [Attachment]) -> B

    var body: some View {
        if isCommand(turn) {
            CommandLine(turn: turn, waiting: waiting)
        } else {
            conversation
        }
    }

    @ViewBuilder private var conversation: some View {
        let t = turn
        let running = t.state == .running
        let segs = Segment.of(t)
        let hasOpenWork = segs.contains { seg in
            if case .work = seg { return open.contains(key(seg)) }
            return false
        }
        let tools = TurnTools(hasOpenWork ? (t.seqFrom...max(t.seqFrom, t.seqTo)).compactMap { items[$0] } : [])
        let lastWords = segs.lastIndex { if case .words = $0 { true } else { false } }
        let placed = Segment.placesInterjections(t)
        VStack(alignment: .leading, spacing: 10) {
            // The team's prompt is not the user's to see as theirs (§11.3).
            if !teamWords.isEmpty {
                TeamWordsLine(words: teamWords, open: open.contains(teamKey("")), onToggle: { flip(teamKey("")) })
            } else if !t.fromTeam && (!t.prompt.isEmpty || !t.promptAttachments.isEmpty) {
                bubble(t.prompt, nil, t.promptAttachments)
            }
            ForEach(Array(segs.enumerated()), id: \.element.id) { i, seg in
                // Folded by an older hub, which did not say where they came:
                // before the last answer, as far as the transcript lets us tell.
                if i == lastWords && !running && !placed { interjections }
                switch seg {
                case .words(let s):
                    Words(step: s, items: items, last: i == lastWords && !running, onQuote: onQuote) {
                        Task { await loadItems(s.seqFrom, s.seqFrom) }
                    }
                case .work(let steps):
                    WorkGroup(steps: steps, cwd: cwd, items: items, tools: tools, expanded: open.contains(key(seg)),
                              live: running && i == segs.count - 1, open: $open) { toggle(seg) }
                    // What it sent to the phone, where it sent it.
                    let sent = t.shared.filter { seg.holds($0.seq) }
                    if !sent.isEmpty { AttachmentList(attachments: sent, alignment: .leading) }
                case .compaction(let s):
                    CompactionLine(compaction: s.hasCompaction ? s.compaction : nil)
                case .apiError(let s):
                    let last = i == segs.count - 1 && !running && s.apiError.gaveUp && s.apiError.temporary
                    ApiErrorCard(step: s, onRetry: last ? onRetry : nil)
                case .wakeup(let s):
                    OriginLine(label: "定时唤醒", systemImage: "alarm", text: s.text)
                case .task(let s):
                    OriginLine(label: "后台任务", systemImage: "timer", text: s.text)
                case .interjection(let text, let seq):
                    bubble(text, "中途补充", t.interjectionAttachments.filter { $0.seq == seq })
                case .team(let words, _):
                    TeamWordsLine(words: words, open: open.contains(teamKey(seg.id)), onToggle: { flip(teamKey(seg.id)) })
                }
            }
            if (running || lastWords == nil) && !placed { interjections }
            // Sent from work this page can't place (folded by an older hub).
            let unplaced = t.shared.filter { a in !segs.contains { $0.holds(a.seq) } }
            if !unplaced.isEmpty { AttachmentList(attachments: unplaced, alignment: .leading) }
            if running && !live.isEmpty { LiveWords(text: live) }
            if running && !waiting { Activity(turn: t, writing: !live.isEmpty) }
            if t.state == .interrupted {
                Text(interruptedLine(t)).font(.caption).foregroundStyle(.secondary).monospacedDigit()
            }
            if !running {
                Summary(turn: t, cwd: cwd) { kind in
                    // A chip opens the work lines with that kind of call.
                    for seg in segs {
                        if case .work(let steps) = seg, Tally(steps).has(kind), !open.contains(key(seg)) { toggle(seg) }
                    }
                }
            }
        }
    }

    /// Placed by an older hub: the user's as bubbles, then the team's as
    /// one line (none in the team's own turn: the line on top has them).
    @ViewBuilder private var interjections: some View {
        let team = TurnFold.teamInterjections(turn)
        ForEach(Array(turn.interjections.enumerated()), id: \.offset) { i, text in
            if !team.contains(i) { bubble(text, "中途补充", []) }
        }
        if !team.isEmpty && !turn.fromTeam {
            TeamWordsLine(words: team.map { turn.interjections[$0] }, open: open.contains(teamKey("j")),
                          onToggle: { flip(teamKey("j")) })
        }
    }

    private func key(_ seg: Segment) -> String { turn.turnID + seg.id }

    /// Where a line of the team's words is open, in the page's open lines.
    private func teamKey(_ id: String) -> String { "team:" + turn.turnID + id }

    private func flip(_ k: String) {
        withAnimation(.snappy) {
            if open.contains(k) { open.remove(k) } else { open.insert(k) }
        }
    }

    private func toggle(_ seg: Segment) {
        let k = key(seg)
        withAnimation(.snappy) {
            if open.contains(k) { open.remove(k) } else { open.insert(k) }
        }
        if open.contains(k) {
            Task { await loadItems(turn.seqFrom, turn.seqTo) }
        }
    }
}

/// A turn that only ran a command of the agent's own (/effort, /model,
/// /compact): no model, nothing to read but what the command said.
private func isCommand(_ t: Turn) -> Bool {
    t.prompt.hasPrefix("/") && t.answer.isEmpty && t.steps.allSatisfy { $0.kind == .notice }
}

/// A command that changed nothing (a picker closed without a choice, as
/// when the app reads the model list): left out of the page.
func isUnchanged(_ t: Turn) -> Bool {
    isCommand(t) && !t.steps.isEmpty && t.steps.allSatisfy { $0.label == "unchanged" }
}

/// Such a turn as one quiet line: the command and what it said.
private struct CommandLine: View {
    let turn: Turn
    var waiting = false

    var body: some View {
        let said = turn.steps.first { $0.label != "compacted" && !$0.text.isEmpty }?.text ?? ""
        VStack(alignment: .leading, spacing: 6) {
            ForEach(turn.steps.filter { $0.label == "compacted" }, id: \.seqFrom) { s in
                CompactionLine(compaction: s.hasCompaction ? s.compaction : nil)
            }
            HStack(alignment: .firstTextBaseline, spacing: 6) {
                Image(systemName: "terminal").foregroundStyle(.tertiary)
                Text(turn.prompt).monospaced()
                if !said.isEmpty {
                    Text(said.split(separator: "\n").first.map(String.init) ?? "").lineLimit(1).foregroundStyle(.tertiary)
                } else if turn.state == .running && !waiting {
                    // No baseline of its own: its middle goes on the
                    // middle of the lowercase letters (F13).
                    ProgressView().controlSize(.mini)
                        .alignmentGuide(.firstTextBaseline) { $0[VerticalAlignment.center] + UIFont.preferredFont(forTextStyle: .caption1).xHeight / 2 }
                }
            }
            .font(.caption)
            .foregroundStyle(.secondary)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}

/// An answer. A long one shows its first part until asked for the rest.
private struct Words: View {
    let step: Step
    let items: [UInt64: Item]
    let last: Bool
    let onQuote: (String) -> Void
    let onMore: () -> Void
    @Environment(\.blobSource) private var source
    @State private var page: PortPage?

    var body: some View {
        let full = step.textFullSize > 0 ? items[step.seqFrom].map(\.text).flatMap { $0.count > step.text.count ? $0 : nil } : nil
        let text = full ?? step.text
        VStack(alignment: .leading, spacing: 6) {
            Markdown(text: text).textSelection(.enabled)
                .environment(\.openURL, OpenURLAction { url in
                    // A link to the machine's own port opens through the hub.
                    guard source?.isOwner == true, let p = portPage(url) else { return .systemAction }
                    page = p
                    return .handled
                })
            if step.textFullSize > 0 && full == nil {
                Button("显示全部", action: onMore).font(.subheadline.weight(.medium)).buttonStyle(.borderless)
            }
            // Images it names show in place; videos and PDFs wait for a tap.
            let named = namedFiles(text)
            let images = named.filter { Files.mime(of: $0).hasPrefix("image/") }
            if !images.isEmpty { NamedImages(paths: images) }
            if named.count > images.count { NamedFiles(paths: named.filter { !images.contains($0) }) }
            let ports = namedPorts(text)
            if !ports.isEmpty || page != nil { PortChips(ports: ports, open: $page) }
            if last { AnswerActions(text: text, onQuote: onQuote) }
        }
    }
}

/// Under an answer: copy, share, quote it in a reply (docs/ui-polish.md U3).
/// Small icons, each a 44-point tap (docs/ui-guidelines.md 2.2), named for
/// what they do to the answer (1.2).
private struct AnswerActions: View {
    let text: String
    let onQuote: (String) -> Void
    @State private var copied = 0

    var body: some View {
        HStack(spacing: 0) {
            Button("复制这段回答", systemImage: copied > 0 ? "checkmark" : "doc.on.doc") {
                UIPasteboard.general.string = text
                copied += 1
                Task {
                    try? await Task.sleep(for: .seconds(1.5))
                    copied = 0
                }
            }
            .contentTransition(.symbolEffect(.replace))
            .frame(width: 44, height: 44).contentShape(.rect)
            ShareLink(item: text) {
                Label("分享这段回答", systemImage: "square.and.arrow.up")
                    .frame(width: 44, height: 44).contentShape(.rect)
            }
            Button("引用这段回答", systemImage: "quote.bubble") { onQuote(text) }
                .frame(width: 44, height: 44).contentShape(.rect)
        }
        // The icons line up with the answer's text, not their tap areas.
        .padding(.leading, -13)
        .labelStyle(.iconOnly)
        .font(.footnote)
        .foregroundStyle(.secondary)
        .buttonStyle(.borderless)
        .sensoryFeedback(.success, trigger: copied) { _, new in new > 0 }
        .animation(.snappy, value: copied)
    }
}

/// The work between two answers: "跑命令 2 · 读文件 5 · 思考 1 · 1 分 3 秒 ›",
/// opening on its steps along a thin rule.
private struct WorkGroup: View {
    let steps: [Step]
    let cwd: String
    let items: [UInt64: Item]
    let tools: TurnTools
    let expanded: Bool
    let live: Bool
    /// The page's open lines: its tool calls' too, which an update to the
    /// turn would otherwise close (docs/ui-research.md R8).
    @Binding var open: Set<String>
    let onToggle: () -> Void

    var body: some View {
        let tally = Tally(steps)
        // Steps folded before the hub kept times have none.
        let start = steps.first?.startedAtMs ?? 0, end = steps.last?.endedAtMs ?? 0
        let ms = start > 0 && end > start ? end - start : 0
        var parts = tally.tools.map { "\(toolKindName($0.kind)) \($0.n)" }
        if tally.thinking > 0 { parts.append("思考 \(tally.thinking)") }
        // The agent's notices are 提示; 通知 is a push (docs/ui-guidelines.md 11.8).
        if tally.notices > 0 { parts.append("提示 \(tally.notices)") }
        if parts.isEmpty { parts.append("查看步骤") }
        if !live && ms >= 1000 { parts.append(duration(ms)) }
        return VStack(alignment: .leading, spacing: 8) {
            Button(action: onToggle) {
                HStack(spacing: 6) {
                    Image(systemName: toolSymbol(tally.tools.first?.kind ?? .unspecified)).foregroundStyle(.tertiary)
                    Text(parts.joined(separator: " · ")).lineLimit(2)
                    Image(systemName: "chevron.right").font(.caption2.weight(.bold)).foregroundStyle(.tertiary)
                        .rotationEffect(.degrees(expanded ? 90 : 0))
                }
                .font(.caption).foregroundStyle(.secondary)
                .padding(.vertical, 4)
                .contentShape(.rect)
            }
            .buttonStyle(.plain)
            if expanded {
                HStack(alignment: .top, spacing: 12) {
                    Capsule().fill(.separator).frame(width: 2)
                    VStack(alignment: .leading, spacing: 10) { calls }
                }
                .padding(.leading, 4)
                .transition(.opacity.combined(with: .move(edge: .top)))
            }
        }
    }

    /// Whether a tool call is open, by its item's place in the session.
    private func callOpen(_ seq: UInt64) -> Binding<Bool> {
        let k = "call:\(seq)"
        return Binding { open.contains(k) } set: { on in
            if on { open.insert(k) } else { open.remove(k) }
        }
    }

    @ViewBuilder private var calls: some View {
        let from = steps.first?.seqFrom ?? 0, to = max(from, steps.last?.seqTo ?? 0)
        let inGroup = (from...to).compactMap { items[$0] }
        // Screenshots it took and images it read: here, not with the answers.
        let images = inGroup.filter { $0.kind == .image && !$0.image.blobID.isEmpty }.map { Attachment($0.image) }
        if inGroup.isEmpty { ProgressView().controlSize(.small) }
        ForEach(inGroup, id: \.seq) { it in
            if let call = tools.calls[it.seq] {
                ToolCall(use: call, result: tools.results[call.toolUseID], cwd: cwd, open: callOpen(call.seq))
            } else if it.kind == .image && !it.image.blobID.isEmpty {
                BlobImage(image: Attachment(it.image), height: 100, set: images)
            } else if it.kind != .toolUse && !(it.kind == .toolResult && tools.results[it.toolUseID]?.seq == it.seq) {
                StepItem(item: it)
            }
        }
    }
}

/// One tool call with its result: an icon for its kind, what it is about,
/// how long it took. Opening it shows its input and output.
private struct ToolCall: View {
    let use: Item
    let result: Item?
    let cwd: String
    @Binding var open: Bool

    var body: some View {
        let failed = result?.isError == true
        // Commands' output is worth a glance; a file's content is not, nor
        // an edit's "updated successfully" under its diff.
        let showResult = failed || (use.toolKind == .run && result != nil) || (open && use.diff.isEmpty)
        let ms = result.map { $0.tsMs > 0 && use.tsMs > 0 ? $0.tsMs - use.tsMs : 0 } ?? 0
        let about = relPath(use.toolSummary.isEmpty ? use.filePath : use.toolSummary, cwd)
        VStack(alignment: .leading, spacing: 4) {
            Button { withAnimation(.snappy) { open.toggle() } } label: {
                HStack(alignment: .firstTextBaseline, spacing: 6) {
                    Image(systemName: toolSymbol(use.toolKind)).font(.caption).foregroundStyle(.secondary)
                    Text(about.isEmpty ? use.toolName : about).font(.mono).lineLimit(open ? 12 : 2)
                    if use.linesAdded + use.linesRemoved > 0 {
                        Text("+\(use.linesAdded) −\(use.linesRemoved)").font(.caption2).foregroundStyle(.secondary)
                    }
                    if ms >= 1000 { Text(duration(ms)).font(.caption2).foregroundStyle(.tertiary) }
                }
                .contentShape(.rect)
            }
            .buttonStyle(.plain)
            if open && !use.diff.isEmpty {
                DiffView(diff: use.diff)
            } else if open && !use.toolInput.isEmpty && use.toolInput != use.toolSummary {
                Text(use.toolInput).font(.mono).foregroundStyle(.secondary).lineLimit(12)
            }
            if showResult, let r = result, !r.text.isEmpty {
                Text(r.text).font(.mono).foregroundStyle(failed ? Color.danger : .secondary).lineLimit(open ? 40 : 6)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(8)
                    .background(Color(uiColor: .tertiarySystemFill), in: .rect(cornerRadius: 10))
            }
        }
    }
}

/// A step that is not a tool call: a thought, a notice, a message, an image.
private struct StepItem: View {
    let item: Item

    var body: some View {
        let it = item
        switch it.kind {
        case .text:
            Text((it.role == .user ? "你：" : "") + it.text).font(.footnote).lineLimit(12)
        case .thinking:
            Label { Text(it.text.isEmpty ? "（思考）" : it.text).italic().lineLimit(6) } icon: { Image(systemName: "lightbulb") }
                .font(.footnote).foregroundStyle(.secondary)
        case .toolResult:
            if !it.text.isEmpty {
                Text(it.text).font(.mono).foregroundStyle(it.isError ? Color.danger : .secondary).lineLimit(6)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(8)
                    .background(Color(uiColor: .tertiarySystemFill), in: .rect(cornerRadius: 10))
            }
        case .notice:
            Label(noticeLabel(it.noticeKind) + (it.text.isEmpty ? "" : "：" + it.text), systemImage: "info.circle")
                .font(.caption).foregroundStyle(.secondary).lineLimit(3)
        case .image:
            Label("图片", systemImage: "photo").font(.caption).foregroundStyle(.secondary)
        default:
            EmptyView()
        }
    }
}

func noticeLabel(_ kind: String) -> String {
    switch kind {
    case "interrupted": "已中断"
    case "compacted": "上下文已压缩"
    case "task_notification": "后台任务"
    case "api_error": "API 出错"
    case "local_command": "本地命令"
    case "unchanged": "未改动"
    case "away_summary": "离开期间"
    case "wakeup": "定时唤醒"
    default: kind
    }
}

/// While the turn runs: what the agent does now and for how long, after a
/// spinner (docs/ui-polish.md U1). No sweeping light or pulse: motion only
/// says something changed (docs/ui-guidelines.md 9.1); with Reduce Motion
/// the spinner gives way to the kind's icon (9.2). The clock ticks by the
/// second.
private struct Activity: View {
    let turn: Turn
    let writing: Bool
    @Environment(\.accessibilityReduceMotion) private var still

    var body: some View {
        // Words on screen and no tool running: it writes rather than thinks.
        let words = writing && turn.activityKind == .unspecified
        TimelineView(.periodic(from: .now, by: 1)) { ctx in
            let now = Int64(ctx.date.timeIntervalSince1970 * 1000)
            let since = turn.activitySinceMs > 0 ? turn.activitySinceMs : turn.startedAtMs
            let total = turn.startedAtMs > 0 ? now - turn.startedAtMs : 0
            HStack(spacing: 6) {
                if still {
                    Image(systemName: words ? "pencil.line" : toolSymbol(turn.activityKind))
                        .foregroundStyle(StateTone.working.dot)
                } else {
                    ProgressView().controlSize(.mini)
                }
                Text((words ? "正在写" : activityLabel(turn.activityKind, turn.activity)) + (since > 0 && now - since >= 1000 ? " · \(duration(now - since))" : ""))
                    .lineLimit(1)
                if total >= 60_000 {
                    Text("共 \(duration(total))").foregroundStyle(.tertiary)
                }
            }
            .font(.footnote)
            .foregroundStyle(.secondary)
        }
    }
}

/// The answer being written, read off the agent's screen: laid out as an
/// answer, fainter, until the transcript has it (docs/protocol.md §6.4).
private struct LiveWords: View {
    let text: String

    var body: some View {
        Markdown(text: text)
            .foregroundStyle(.secondary)
            .animation(.smooth, value: text)
    }
}

/// A finished turn summed up in chips: "改了 3 个文件 +42 −7", "跑了 2 条命令",
/// and how long it took (docs/ui-polish.md U5). The edits chip lists the
/// files; the others open the work with that kind of call.
private struct Summary: View {
    let turn: Turn
    let cwd: String
    let onKind: (ToolKind) -> Void
    @State private var files = false

    var body: some View {
        let t = turn
        let tally = Tally(t.steps)
        if tally.calls == 0 && t.edits.isEmpty {
            if t.stats.durationMs >= 60_000 {
                Text(duration(t.stats.durationMs)).font(.caption).foregroundStyle(.tertiary)
            }
        } else {
            VStack(alignment: .leading, spacing: 8) {
                FlowLayout(spacing: 6, lineSpacing: 0) {
                    if !t.edits.isEmpty {
                        let added = t.edits.reduce(0) { $0 + Int($1.linesAdded) }
                        let removed = t.edits.reduce(0) { $0 + Int($1.linesRemoved) }
                        Chip(symbol: "pencil", label: "改了 \(t.edits.count) 个文件 +\(added) −\(removed)", on: files) {
                            withAnimation(.snappy) { files.toggle() }
                        }
                    }
                    ForEach(tally.tools.filter { !($0.kind == .edit && !t.edits.isEmpty) }) { c in
                        Chip(symbol: toolSymbol(c.kind), label: toolKindChip(c.kind, c.n), on: false) { onKind(c.kind) }
                    }
                    if t.stats.durationMs >= 1000 {
                        // As tall as the chips' taps, so it lines up with them.
                        Text(duration(t.stats.durationMs)).font(.caption).foregroundStyle(.tertiary).frame(minHeight: 44)
                    }
                }
                if files {
                    VStack(alignment: .leading, spacing: 4) {
                        ForEach(t.edits, id: \.path) { e in
                            let path = relPath(e.path, cwd)
                            let dir = String(path.dropLast(fileName(path).count)).trimmingCharacters(in: CharacterSet(charactersIn: "/"))
                            HStack(spacing: 6) {
                                Text(fileName(path)).font(.mono)
                                Text(dir).font(.caption2).foregroundStyle(.tertiary).lineLimit(1).truncationMode(.head)
                                Spacer(minLength: 4)
                                Text("+\(e.linesAdded) −\(e.linesRemoved)").font(.caption2).foregroundStyle(.secondary)
                            }
                        }
                    }
                    .padding(10)
                    .background(Color(uiColor: .tertiarySystemFill), in: .rect(cornerRadius: 10))
                    .transition(.opacity.combined(with: .move(edge: .top)))
                }
            }
        }
    }
}

private struct Chip: View {
    let symbol: String
    let label: String
    let on: Bool
    let action: () -> Void

    var body: some View {
        // Looks small, takes a 44-point tap (docs/ui-guidelines.md 2.2).
        Button(action: action) {
            Label(label, systemImage: symbol)
                .font(.caption)
                .padding(.horizontal, 10).padding(.vertical, 5)
                .background(on ? Color(uiColor: .systemFill) : Color(uiColor: .tertiarySystemFill), in: .capsule)
                .frame(minHeight: 44)
                .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .foregroundStyle(.secondary)
    }
}
