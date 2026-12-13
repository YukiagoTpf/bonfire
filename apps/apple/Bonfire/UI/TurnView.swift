import SwiftUI
import UIKit

/*
 * A turn as the agent went through it (docs/ui-guidelines.md 7.9, 9.7):
 * running turns list ordered blocks and keep the active batch open; finished
 * turns fold process blocks around pinned rows and the final answer, and
 * attach a compact file-changes card at the end.
 */

typealias Step = Bonfire_V1_Step
typealias ToolKind = Bonfire_V1_ToolKind

func toolSymbol(_ k: ToolKind) -> String {
    switch k {
    case .read: BonfireIcon.readFile.systemName
    case .edit: BonfireIcon.editFile.systemName
    case .run: BonfireIcon.terminal.systemName
    case .search: BonfireIcon.search.systemName
    case .web: BonfireIcon.web.systemName
    case .agent: BonfireIcon.subagent.systemName
    case .tasks: BonfireIcon.todo.systemName
    case .unspecified: BonfireIcon.thinking.systemName
    default: BonfireIcon.tool.systemName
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

/// One turn. [open] holds user expand/collapse overrides; [loadItems]
/// fetches a range's items on demand; [onQuote] puts an answer into the box;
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
    /// Left-aligned sender header when this turn is the first Keeper/Leader prompt (layout 13.5, 13.6).
    var originSender: TaskOriginSender? = nil
    /// Suppresses internal Leader <-> Worker wake chatter in Task mode (layout 13.1).
    var suppressTeamWords = false
    /// The session waits on the user: no activity spinner (docs/ui-guidelines.md 9.7).
    var waiting = false
    var background: [BackgroundTask] = []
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
        let process = TurnProcess(turn: t, items: items, cwd: cwd, live: live, waiting: waiting, background: background)
        let lastApiErrorID = process.blocks.last {
            if case .notice(let s, _) = $0.content { return s.label == "api_error" && s.hasApiError }
            return false
        }?.id

        VStack(alignment: .leading, spacing: 10) {
            if let originSender, (!t.prompt.isEmpty || !t.promptAttachments.isEmpty) {
                OriginMessageBubble(sender: originSender, text: t.prompt, attachments: t.promptAttachments)
            } else if !suppressTeamWords && !teamWords.isEmpty {
                TeamWordsLine(words: teamWords, open: open.contains("team:\(t.turnID)")) {
                    flip("team:\(t.turnID)")
                }
            } else if !t.fromTeam && (!t.prompt.isEmpty || !t.promptAttachments.isEmpty) {
                bubble(t.prompt, nil, t.promptAttachments)
            }

            if running {
                let lastThinkingID: String? = if t.activityKind == .unspecified && live.isEmpty,
                    let tail = process.blocks.last, case .thinking = tail.content { tail.id } else { nil }
                ProcessBlocksView(
                    blocks: process.blocks,
                    turnID: t.turnID,
                    cwd: cwd,
                    isRunning: true,
                    turnStartedAtMs: t.startedAtMs,
                    streamingBlockID: process.streamingBlockID,
                    streamingThinkingID: lastThinkingID,
                    lastAnswerTextID: nil,
                    lastApiErrorID: lastApiErrorID,
                    process: process,
                    items: items,
                    open: $open,
                    onEnsureLoaded: ensureLoaded,
                    onQuote: onQuote,
                    onRetry: onRetry,
                    bubble: bubble
                )
                if let activity = process.activity {
                    ProcessActivityLine(activity: activity)
                }
            } else if let finished = process.finished {
                let lastAnswerID = finished.finalAnswer.last {
                    if case .text = $0.content { return true }
                    return false
                }?.id
                ForEach(finished.pieces) { piece in
                    switch piece {
                    case .fold(let fold):
                        ProcessFoldView(
                            fold: fold,
                            turnID: t.turnID,
                            cwd: cwd,
                            turnStartedAtMs: t.startedAtMs,
                            items: items,
                            open: $open,
                            showFiles: process.changes == nil,
                            onEnsureLoaded: ensureLoaded,
                            onQuote: onQuote,
                            onRetry: onRetry,
                            bubble: bubble
                        )
                    case .block(let block):
                        ProcessBlockView(
                            block: block,
                            turnID: t.turnID,
                            cwd: cwd,
                            isRunning: false,
                            turnStartedAtMs: t.startedAtMs,
                            isStreamingBlock: false,
                            isStreamingThinking: false,
                            isLastAnswer: block.id == lastAnswerID,
                            isLastApiError: block.id == lastApiErrorID,
                            process: process,
                            items: items,
                            open: $open,
                            onEnsureLoaded: ensureLoaded,
                            onQuote: onQuote,
                            onRetry: onRetry,
                            bubble: bubble
                        )
                    }
                }
                if t.state == .interrupted {
                    Text(interruptedLine(t)).font(.caption).foregroundStyle(.secondary).monospacedDigit()
                }
                if let changes = process.changes {
                    TurnChangesCard(turnID: t.turnID, changes: changes, open: $open, loadItems: ensureLoaded)
                }
            }
        }
    }

    private func ensureLoaded() {
        guard turn.seqFrom > 0 else { return }
        let to = max(turn.seqFrom, turn.seqTo)
        let covered = (turn.seqFrom...to).allSatisfy { items[$0] != nil }
        if !covered {
            Task { await loadItems(turn.seqFrom, to) }
        }
    }

    private func flip(_ k: String) {
        Motion.animate(Motion.snappy) {
            if open.contains(k) { open.remove(k) } else { open.insert(k) }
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
struct ProcessWordsBlock: View {
    let step: Step
    let messageID: String
    let items: [UInt64: Item]
    let isStreaming: Bool
    let last: Bool
    let onQuote: (String) -> Void
    let onMore: () -> Void
    @Environment(\.blobSource) private var source
    @State private var page: PortPage?

    var body: some View {
        let truncated = step.textFullSize > 0 && step.text.utf8.count < Int(step.textFullSize)
        let full = truncated ? items[step.seqFrom].map(\.text).flatMap { $0.utf8.count > step.text.utf8.count ? $0 : nil } : nil
        let text = full ?? step.text
        VStack(alignment: .leading, spacing: 6) {
            Markdown(text: text, messageID: messageID, isStreaming: isStreaming)
                .textSelection(.enabled)
                .environment(\.openURL, OpenURLAction { url in
                    // A link to the machine's own port opens through the hub.
                    guard source?.isOwner == true, let p = portPage(url) else { return .systemAction }
                    page = p
                    return .handled
                })
            if truncated && full == nil {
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
        .motion(Motion.snappy, value: copied)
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
    case "tool_error", "error": "出错"
    case "warning": "提示"
    default: kind
    }
}
