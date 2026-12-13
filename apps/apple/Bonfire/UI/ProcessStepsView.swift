import SwiftUI
import UIKit

/// Encodes explicit user expand/collapse overrides inside `SessionView`'s `open: Set<String>`
/// so dynamic defaults (such as auto-opening the active batch or a failed fold) are respected
/// until the user toggles that element manually.
enum ProcessToggleState {
    private static func onKey(_ key: String) -> String { "on:" + key }
    private static func offKey(_ key: String) -> String { "off:" + key }

    static func isOpen(_ key: String, defaultOpen: Bool, in open: Set<String>) -> Bool {
        if open.contains(onKey(key)) { return true }
        if open.contains(offKey(key)) { return false }
        return defaultOpen
    }

    static func toggle(_ key: String, defaultOpen: Bool, in open: inout Set<String>) {
        let next = !isOpen(key, defaultOpen: defaultOpen, in: open)
        setOpen(key, isOpen: next, in: &open)
    }

    static func setOpen(_ key: String, isOpen: Bool, in open: inout Set<String>) {
        open.remove(onKey(key))
        open.remove(offKey(key))
        open.insert(isOpen ? onKey(key) : offKey(key))
    }
}

/// Shared duration & status text helpers building on `processTime` from `Process.swift`.
enum ProcessFormat {
    static func duration(ms: Int64) -> String? {
        let s = processTime(ms)
        return s.isEmpty ? nil : s
    }

    static func running(ms: Int64) -> String {
        let s = processTime(ms)
        return s.isEmpty ? "工作中" : "工作中 · \(s)"
    }
}

/// Extracts and folds a shell command (`$ <cmd>`) for an opened `.run` step row.
struct ProcessRunCommand: Equatable {
    static let maxPreviewLines = 3

    let commandText: String
    let lines: [String]
    var needsFold: Bool { lines.count > Self.maxPreviewLines }

    static func parse(summary: String, input: String) -> ProcessRunCommand {
        let raw = extractCommand(input) ?? summary.trimmingCharacters(in: .whitespacesAndNewlines)
        let lines = raw.components(separatedBy: "\n")
        return ProcessRunCommand(commandText: raw, lines: lines)
    }

    private static func extractCommand(_ input: String) -> String? {
        let trimmed = input.trimmingCharacters(in: .whitespacesAndNewlines)
        guard trimmed.first == "{", let data = trimmed.data(using: .utf8),
              let dict = try? JSONSerialization.jsonObject(with: data) as? [String: Any],
              let cmd = dict["command"] as? String else {
            return nil
        }
        let cleaned = cmd.trimmingCharacters(in: .whitespacesAndNewlines)
        return cleaned.isEmpty ? nil : cleaned
    }
}

/// Single page-level thinking/activity line when an agent is working (docs/design-system.md 5.3, 6;
/// docs/ui-guidelines.md 9.7): signature 3×3×3 orbit dot matrix + rolling stage text + tabular timer.
struct ProcessActivityLine: View {
    let activity: ProcessActivity
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        TimelineView(.periodic(from: .now, by: 1)) { ctx in
            let now = Int64(ctx.date.timeIntervalSince1970 * 1000)
            let line = activity.line(at: now)
            let total = activity.totalLabel(at: now)
            HStack(spacing: Space.md) {
                OrbitSpinner(size: 16, active: !reduceMotion)
                ZStack(alignment: .leading) {
                    Text(line)
                        .id(line)
                        .lineLimit(1)
                        .monospacedDigit()
                        .motionTransition(
                            .asymmetric(
                                insertion: .move(edge: .bottom).combined(with: .opacity),
                                removal: .move(edge: .top).combined(with: .opacity)
                            )
                        )
                }
                .clipped()
                .motion(Motion.easeOut(Motion.base), value: line)
                if let total {
                    Text(total)
                        .foregroundStyle(Color.textTertiary)
                        .monospacedDigit()
                        .fixedSize()
                }
            }
            .font(.dsSm)
            .foregroundStyle(Color.textSecondary)
            .accessibilityElement(children: .combine)
            .accessibilityLabel(total.map { "\(line)，\($0)" } ?? line)
        }
    }
}

/// Finished-turn fold line (「已处理 …」) wrapping process blocks in chronological order
/// along a thin separator rail (docs/ui-guidelines.md 7.9).
struct ProcessFoldView<B: View>: View {
    let fold: ProcessFold
    let turnID: String
    let cwd: String
    let turnStartedAtMs: Int64
    let items: [UInt64: Item]
    @Binding var open: Set<String>
    var showFiles: Bool = true
    let onEnsureLoaded: () -> Void
    let onQuote: (String) -> Void
    let onRetry: (() -> Void)?
    @ViewBuilder let bubble: (String, String?, [Attachment]) -> B

    init(
        fold: ProcessFold,
        turnID: String,
        cwd: String,
        turnStartedAtMs: Int64,
        items: [UInt64: Item],
        open: Binding<Set<String>>,
        showFiles: Bool = true,
        onEnsureLoaded: @escaping () -> Void,
        onQuote: @escaping (String) -> Void,
        onRetry: (() -> Void)?,
        @ViewBuilder bubble: @escaping (String, String?, [Attachment]) -> B
    ) {
        self.fold = fold
        self.turnID = turnID
        self.cwd = cwd
        self.turnStartedAtMs = turnStartedAtMs
        self.items = items
        self._open = open
        self.showFiles = showFiles
        self.onEnsureLoaded = onEnsureLoaded
        self.onQuote = onQuote
        self.onRetry = onRetry
        self.bubble = bubble
    }

    private var foldFileEdits: [ProcessFileEdit] {
        ProcessChanges(blocks: fold.blocks, cwd: cwd).files
    }

    var body: some View {
        let key = "fold:\(fold.id)"
        let expanded = ProcessToggleState.isOpen(key, defaultOpen: fold.opensByDefault, in: open)
        VStack(alignment: .leading, spacing: Space.md) {
            Button {
                Motion.animate(Motion.snappy) {
                    ProcessToggleState.toggle(key, defaultOpen: fold.opensByDefault, in: &open)
                }
                if ProcessToggleState.isOpen(key, defaultOpen: fold.opensByDefault, in: open) {
                    onEnsureLoaded()
                }
            } label: {
                HStack(alignment: .center, spacing: Space.sm) {
                    Image(systemName: BonfireIcon.forward.systemName)
                        .font(.ds2xsMedium)
                        .foregroundStyle(Color.textTertiary)
                        .rotationEffect(.degrees(expanded ? 90 : 0))
                        .frame(width: 12)
                        .accessibilityHidden(true)

                    FlowLayout(spacing: Space.md, lineSpacing: Space.xs, verticalAlignment: .center) {
                        Text(fold.summary.header)
                            .font(.dsSmMedium)
                            .foregroundStyle(Color.textSecondary)
                            .monospacedDigit()
                            .fixedSize()

                        ForEach(fold.summary.chips) { chip in
                            HStack(spacing: Space.xs) {
                                Image(systemName: chip.symbol.systemName)
                                    .font(.dsXs)
                                    .foregroundStyle(Color.textTertiary)
                                    .accessibilityHidden(true)
                                Text("\(chip.count)")
                                    .font(.rowMeta)
                                    .foregroundStyle(Color.textSecondary)
                                if chip.kind == .edit && (chip.added > 0 || chip.removed > 0) {
                                    DiffCountsLabel(added: chip.added, removed: chip.removed)
                                }
                            }
                            .fixedSize()
                        }

                        if !fold.summary.rhythm.isEmpty {
                            RhythmView(bars: fold.summary.rhythm, size: .sm, hideCaption: true, plain: true)
                                .accessibilityHidden(true)
                        }

                        if fold.summary.failed > 0, let err = fold.summary.errorLabel {
                            HStack(spacing: Space.xs) {
                                Image(systemName: BonfireIcon.alert.systemName)
                                    .font(.dsXs)
                                    .foregroundStyle(Color.danger)
                                Text(err)
                                    .font(.rowMeta)
                                    .foregroundStyle(Color.danger)
                            }
                            .fixedSize()
                        }
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                }
                .frame(minHeight: 36)
                .contentShape(.rect)
            }
            .buttonStyle(.plain)
            .accessibilityElement(children: .combine)
            .accessibilityLabel(fold.summary.errorLabel.map { "\(fold.summary.line)，\($0)" } ?? fold.summary.line)
            .accessibilityHint(expanded ? "收起过程步骤" : "展开查看步骤")
            .onAppear {
                if expanded { onEnsureLoaded() }
            }

            if expanded {
                VStack(alignment: .leading, spacing: Space.md) {
                    ProcessBlocksView(
                        blocks: fold.blocks,
                        turnID: turnID,
                        cwd: cwd,
                        isRunning: false,
                        turnStartedAtMs: turnStartedAtMs,
                        streamingBlockID: nil,
                        streamingThinkingID: nil,
                        lastAnswerTextID: nil,
                        lastApiErrorID: nil,
                        process: nil,
                        items: items,
                        open: $open,
                        onEnsureLoaded: onEnsureLoaded,
                        onQuote: onQuote,
                        onRetry: onRetry,
                        bubble: bubble
                    )
                    let fileChips = showFiles ? foldFileEdits : []
                    if !fileChips.isEmpty {
                        Divider().overlay(Color.line)
                        FlowLayout(spacing: Space.sm) {
                            ForEach(fileChips.prefix(3)) { file in
                                HStack(spacing: Space.xs) {
                                    Text(fileName(file.path))
                                        .font(.mono)
                                        .foregroundStyle(Color.textPrimary)
                                        .lineLimit(1)
                                    if file.added > 0 || file.removed > 0 {
                                        DiffCountsLabel(added: file.added, removed: file.removed)
                                    }
                                }
                                .padding(.horizontal, Space.md)
                                .padding(.vertical, Space.xs)
                                .background(Color.sunken, in: .rect(cornerRadius: Radius.chip))
                            }
                            if fileChips.count > 3 {
                                Text("还有 \(fileChips.count - 3) 个")
                                    .font(.rowMeta)
                                    .foregroundStyle(Color.textSecondary)
                                    .padding(.horizontal, Space.md)
                                    .padding(.vertical, Space.xs)
                                    .background(Color.sunken, in: .rect(cornerRadius: Radius.chip))
                            }
                        }
                    }
                }
                .padding(Space.lg)
                .frame(maxWidth: .infinity, alignment: .leading)
                .bonfireCard(cornerRadius: Radius.card)
                .bonfireTray()
                .motionTransition(.opacity.combined(with: .move(edge: .top)))
            }
        }
    }
}

/// Renders an ordered slice of `ProcessBlock` items (used both in running turns and inside open folds).
struct ProcessBlocksView<B: View>: View {
    let blocks: [ProcessBlock]
    let turnID: String
    let cwd: String
    let isRunning: Bool
    let turnStartedAtMs: Int64
    let streamingBlockID: String?
    let streamingThinkingID: String?
    let lastAnswerTextID: String?
    let lastApiErrorID: String?
    let process: TurnProcess?
    let items: [UInt64: Item]
    @Binding var open: Set<String>
    let onEnsureLoaded: () -> Void
    let onQuote: (String) -> Void
    let onRetry: (() -> Void)?
    @ViewBuilder let bubble: (String, String?, [Attachment]) -> B

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            ForEach(blocks) { block in
                ProcessBlockView(
                    block: block,
                    turnID: turnID,
                    cwd: cwd,
                    isRunning: isRunning,
                    turnStartedAtMs: turnStartedAtMs,
                    isStreamingBlock: block.id == streamingBlockID,
                    isStreamingThinking: block.id == streamingThinkingID,
                    isLastAnswer: block.id == lastAnswerTextID,
                    isLastApiError: block.id == lastApiErrorID,
                    process: process,
                    items: items,
                    open: $open,
                    onEnsureLoaded: onEnsureLoaded,
                    onQuote: onQuote,
                    onRetry: onRetry,
                    bubble: bubble
                )
            }
        }
    }
}

struct ProcessBlockView<B: View>: View {
    let block: ProcessBlock
    let turnID: String
    let cwd: String
    let isRunning: Bool
    let turnStartedAtMs: Int64
    let isStreamingBlock: Bool
    let isStreamingThinking: Bool
    let isLastAnswer: Bool
    let isLastApiError: Bool
    let process: TurnProcess?
    let items: [UInt64: Item]
    @Binding var open: Set<String>
    let onEnsureLoaded: () -> Void
    let onQuote: (String) -> Void
    let onRetry: (() -> Void)?
    @ViewBuilder let bubble: (String, String?, [Attachment]) -> B

    var body: some View {
        switch block.content {
        case .text(let step):
            ProcessWordsBlock(
                step: step,
                messageID: block.id,
                items: items,
                isStreaming: isStreamingBlock,
                last: isLastAnswer,
                onQuote: onQuote,
                onMore: onEnsureLoaded
            )
        case .files(let files):
            AttachmentList(attachments: files, alignment: .leading)
        case .thinking(let step):
            ThinkingStepRow(
                step: step,
                blockID: block.id,
                streaming: isStreamingThinking,
                open: $open
            )
        case .tools:
            VStack(alignment: .leading, spacing: 4) {
                ForEach(block.toolGroups) { group in
                    switch group {
                    case .single(let call):
                        ProcessCallRow(call: call, cwd: cwd, open: $open)
                    case .batch(let batch):
                        ProcessBatchRow(
                            batch: batch,
                            defaultOpen: process?.opensByDefault(batch) ?? (batch.failed > 0),
                            cwd: cwd,
                            open: $open
                        )
                    }
                }
            }
        case .toolSummary(let steps):
            ProcessSummaryRows(steps: steps)
        case .subagent(let agent):
            SubagentStepRow(id: block.id, agent: agent, cwd: cwd, open: $open)
        case .notice(let step, let tone):
            ProcessNoticeView(
                step: step,
                tone: tone,
                onRetry: isLastApiError && step.apiError.gaveUp && step.apiError.temporary ? onRetry : nil
            )
        case .interjection(let text, let attachments, let fromTeam):
            if fromTeam {
                let teamKey = "team:\(turnID):\(block.id)"
                TeamWordsLine(words: [text], open: open.contains(teamKey)) {
                    Motion.animate(Motion.snappy) {
                        if open.contains(teamKey) { open.remove(teamKey) } else { open.insert(teamKey) }
                    }
                }
            } else {
                bubble(text, "中途补充", attachments)
            }
        case .interaction(let ix):
            if ix.state == .pending {
                InteractionPanel(ix: ix, agent: "") { _ in nil }
            } else {
                Label(cardTitle(ix, agent: ""), systemImage: "checkmark.circle")
                    .font(.caption)
                    .foregroundStyle(.secondary)
            }
        }
    }
}

/// Collapsible batch of 2+ consecutive calls in the same family.
private struct ProcessBatchRow: View {
    let batch: ProcessBatch
    let defaultOpen: Bool
    let cwd: String
    @Binding var open: Set<String>

    var body: some View {
        let key = "batch:\(batch.id)"
        let expanded = ProcessToggleState.isOpen(key, defaultOpen: defaultOpen, in: open)
        VStack(alignment: .leading, spacing: 4) {
            Button {
                Motion.animate(Motion.snappy) {
                    ProcessToggleState.toggle(key, defaultOpen: defaultOpen, in: &open)
                }
            } label: {
                HStack(spacing: 6) {
                    Image(systemName: toolSymbol(batch.calls.first?.kind ?? .read))
                        .font(.caption)
                        .foregroundStyle(.tertiary)
                        .frame(width: 16, alignment: .center)
                        .accessibilityHidden(true)
                    Text(batch.label)
                        .font(.footnote)
                        .foregroundStyle(.secondary)
                        .lineLimit(1)
                    Spacer(minLength: 6)
                    if batch.added > 0 || batch.removed > 0 {
                        DiffCountsLabel(added: batch.added, removed: batch.removed)
                    }
                    if batch.failed > 0 {
                        HStack(spacing: 3) {
                            Image(systemName: "exclamationmark.triangle.fill")
                            Text("\(batch.failed) 个出错")
                        }
                        .font(.caption)
                        .foregroundStyle(Color.danger)
                    } else if batch.running {
                        Text("工作中")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                    } else if !batch.time.isEmpty {
                        Text(batch.time)
                            .font(.caption)
                            .foregroundStyle(.tertiary)
                            .monospacedDigit()
                    }
                    Image(systemName: "chevron.right")
                        .font(.caption2.weight(.semibold))
                        .foregroundStyle(.tertiary)
                        .rotationEffect(.degrees(expanded ? 90 : 0))
                }
                .frame(minHeight: 28)
                .contentShape(.rect)
            }
            .buttonStyle(.plain)
            .accessibilityHint(expanded ? "收起这一批步骤" : "展开这一批步骤")

            if expanded {
                HStack(alignment: .top, spacing: 8) {
                    Capsule().fill(.separator).frame(width: 2)
                    VStack(alignment: .leading, spacing: 4) {
                        ForEach(batch.calls) { call in
                            ProcessCallRow(call: call, cwd: cwd, open: $open)
                        }
                    }
                }
                .padding(.leading, 7)
                .transition(.opacity.combined(with: .move(edge: .top)))
            }
        }
    }
}

/// Compact step row for one tool call (docs/ui-guidelines.md 7.9, 9.7).
private struct ProcessCallRow: View {
    let call: ProcessCall
    let cwd: String
    @Binding var open: Set<String>

    private var runCommand: ProcessRunCommand? {
        call.kind == .run ? ProcessRunCommand.parse(summary: call.summary, input: call.input) : nil
    }

    private var hasDetails: Bool {
        if !call.diff.isEmpty || !call.output.trimmed.isEmpty { return true }
        if let cmd = runCommand, !cmd.commandText.isEmpty { return true }
        return false
    }

    var body: some View {
        let key = "call:\(call.id)"
        // design-system 6: failed tool rows auto-open with capped output.
        let defaultOpen = call.failed
        let expanded = hasDetails && ProcessToggleState.isOpen(key, defaultOpen: defaultOpen, in: open)
        let subject = call.subject(relativeTo: cwd)
        let usesMiddleTruncation = call.kind == .read || call.kind == .edit

        VStack(alignment: .leading, spacing: Space.xs) {
            rowHeader(subject: subject, usesMiddleTruncation: usesMiddleTruncation, expanded: expanded, defaultOpen: defaultOpen, key: key)
            if expanded {
                detailBox
                    .padding(.leading, 22)
                    .motionTransition(.opacity.combined(with: .move(edge: .top)))
            }
        }
    }

    @ViewBuilder
    private func rowHeader(subject: String, usesMiddleTruncation: Bool, expanded: Bool, defaultOpen: Bool, key: String) -> some View {
        let label = HStack(spacing: Space.sm) {
            Image(systemName: toolSymbol(call.kind))
                .font(.dsXs)
                .foregroundStyle(call.failed ? Color.danger : Color.textTertiary)
                .frame(width: HStateMark.slotSize, alignment: .center)
                .accessibilityHidden(true)
            Text(call.verb)
                .font(.dsSm)
                .foregroundStyle(Color.textSecondary)
                .fixedSize()
            if !subject.isEmpty {
                Text(subject)
                    .font(.mono)
                    .foregroundStyle(Color.textPrimary)
                    .lineLimit(1)
                    .truncationMode(usesMiddleTruncation ? .middle : .tail)
                    .padding(.horizontal, Space.sm)
                    .padding(.vertical, Space.xxs)
                    .background(Color.sunken, in: .rect(cornerRadius: Radius.chip))
            }
            Spacer(minLength: Space.sm)
            if call.kind == .edit && !call.failed && (call.added > 0 || call.removed > 0) {
                DiffCountsLabel(added: call.added, removed: call.removed)
            }
            if call.failed {
                HStack(spacing: Space.xs) {
                    Image(systemName: "exclamationmark.triangle.fill")
                    Text("出错")
                }
                .font(.dsXs)
                .foregroundStyle(Color.danger)
            } else if call.running {
                RunningElapsedLabel(startedAtMs: call.startedAtMs)
            } else if !call.time.isEmpty {
                Text(call.time)
                    .font(.rowMeta)
                    .foregroundStyle(Color.textTertiary)
            }
            if hasDetails {
                Image(systemName: "chevron.right")
                    .font(.ds2xsMedium)
                    .foregroundStyle(Color.textTertiary)
                    .rotationEffect(.degrees(expanded ? 90 : 0))
            }
        }
        .frame(minHeight: 32)
        .contentShape(.rect)

        if hasDetails {
            Button {
                Motion.animate(Motion.snappy) {
                    ProcessToggleState.toggle(key, defaultOpen: defaultOpen, in: &open)
                }
            } label: {
                label
            }
            .buttonStyle(.plain)
            .accessibilityElement(children: .combine)
            .accessibilityHint(expanded ? "收起详情" : "展开查看详情")
        } else {
            label.accessibilityElement(children: .combine)
        }
    }

    @ViewBuilder private var detailBox: some View {
        if call.kind == .edit && !call.diff.isEmpty {
            VStack(alignment: .leading, spacing: Space.sm) {
                DiffView(diff: call.diff)
                if call.failed && !call.output.trimmed.isEmpty {
                    ProcessOutputBox(command: nil, output: call.output, running: false, failed: true, maxHeight: 220)
                }
            }
        } else if let cmd = runCommand {
            ProcessOutputBox(command: cmd, output: call.output, running: call.running, failed: call.failed, maxHeight: 220)
        } else if !call.output.trimmed.isEmpty {
            ProcessOutputBox(command: nil, output: call.output, running: call.running, failed: call.failed, maxHeight: 220)
        }
    }
}

private struct RunningElapsedLabel: View {
    let startedAtMs: Int64?

    var body: some View {
        if let startedAtMs, startedAtMs > 0 {
            TimelineView(.periodic(from: .now, by: 1)) { ctx in
                let now = Int64(ctx.date.timeIntervalSince1970 * 1000)
                let ms = max(0, now - startedAtMs)
                Text(ProcessFormat.running(ms: ms))
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    .monospacedDigit()
            }
        } else {
            Text(ProcessFormat.running(ms: 0))
                .font(.caption)
                .foregroundStyle(.secondary)
        }
    }
}

/// Terminal/output detail box for opened run/read/search/web steps (ui-guidelines 3.8).
private struct ProcessOutputBox: View {
    let command: ProcessRunCommand?
    let output: String
    let running: Bool
    let failed: Bool
    let maxHeight: CGFloat
    @State private var showFullCommand = false
    @State private var copied = 0

    var body: some View {
        let trimmedOutput = output.trimmed
        VStack(alignment: .leading, spacing: 0) {
            ScrollView(.vertical) {
                VStack(alignment: .leading, spacing: 6) {
                    if let command, !command.commandText.isEmpty {
                        let shownLines = showFullCommand ? command.lines : Array(command.lines.prefix(ProcessRunCommand.maxPreviewLines))
                        VStack(alignment: .leading, spacing: 2) {
                            Text("$ " + shownLines.joined(separator: "\n"))
                                .font(.mono)
                                .foregroundStyle(.primary)
                                .textSelection(.enabled)
                                .frame(maxWidth: .infinity, alignment: .leading)
                            if command.needsFold {
                                Button(showFullCommand ? "收起命令" : "显示完整命令") {
                                    Motion.animate(Motion.snappy) { showFullCommand.toggle() }
                                }
                                .font(.caption.weight(.medium))
                                .foregroundStyle(.secondary)
                                .buttonStyle(.plain)
                                .frame(minHeight: 32)
                            }
                        }
                    }
                    if !trimmedOutput.isEmpty {
                        Text(trimmedOutput)
                            .font(.mono)
                            .foregroundStyle(failed ? Color.danger : .secondary)
                            .textSelection(.enabled)
                            .frame(maxWidth: .infinity, alignment: .leading)
                    }
                }
                .padding(.horizontal, 12)
                .padding(.vertical, 8)
            }
            .defaultScrollAnchor(running ? .bottom : .top)
            .frame(maxHeight: maxHeight)
            .overlay(alignment: .bottom) {
                if trimmedOutput.count > 240 {
                    LinearGradient(
                        colors: [Color.sunken.opacity(0), Color.sunken],
                        startPoint: .top,
                        endPoint: .bottom
                    )
                    .frame(height: 28)
                    .allowsHitTesting(false)
                }
            }

            if failed || copyText != nil {
                Rectangle().fill(Color.line).frame(height: 0.5)
                HStack(spacing: Space.md) {
                    if failed {
                        Label("出错", systemImage: "exclamationmark.triangle.fill")
                            .font(.dsXs)
                            .foregroundStyle(Color.danger)
                    }
                    Spacer(minLength: 0)
                    if let payload = copyText {
                        Button("复制输出", systemImage: copied > 0 ? "checkmark" : "doc.on.doc") {
                            UIPasteboard.general.string = payload
                            copied += 1
                            Task {
                                try? await Task.sleep(for: .seconds(1.5))
                                copied = 0
                            }
                        }
                        .labelStyle(.iconOnly)
                        .contentTransition(.symbolEffect(.replace))
                        .buttonStyle(.borderless)
                        .font(.dsXs)
                        .foregroundStyle(Color.textSecondary)
                        .frame(width: 44, height: 40)
                        .contentShape(.rect)
                        .sensoryFeedback(.success, trigger: copied) { _, new in new > 0 }
                    }
                }
                .padding(.leading, Space.lg)
            }
        }
        .background(failed ? Color.danger.opacity(0.06) : Color.sunken, in: .rect(cornerRadius: Radius.control))
        .overlay {
            RoundedRectangle(cornerRadius: Radius.control)
                .strokeBorder(failed ? Color.danger.opacity(0.25) : Color.line, lineWidth: 0.5)
        }
        .clipShape(.rect(cornerRadius: Radius.control))
        .motion(Motion.snappy, value: copied)
    }

    private var copyText: String? {
        var parts: [String] = []
        if let cmd = command?.commandText, !cmd.isEmpty { parts.append("$ \(cmd)") }
        if !output.trimmed.isEmpty { parts.append(output.trimmed) }
        return parts.isEmpty ? nil : parts.joined(separator: "\n")
    }
}

/// Fallback process step summary when raw transcript items have not been paged yet.
private struct ProcessSummaryRows: View {
    let steps: [Step]

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            ForEach(Array(steps.enumerated()), id: \.offset) { _, step in
                ForEach(Array(step.processTallies.enumerated()), id: \.offset) { _, t in
                    HStack(spacing: 6) {
                        Image(systemName: toolSymbol(t.kind))
                            .font(.caption)
                            .foregroundStyle(.tertiary)
                            .frame(width: 16, alignment: .center)
                            .accessibilityHidden(true)
                        Text(summaryText(kind: t.kind, count: Int(t.count)))
                            .font(.footnote)
                            .foregroundStyle(.secondary)
                        Spacer(minLength: 6)
                        if let time = ProcessFormat.duration(ms: step.processDurationMs),
                           step.processTallies.count == 1 {
                            Text(time).font(.caption).foregroundStyle(.tertiary).monospacedDigit()
                        }
                    }
                    .frame(minHeight: 26)
                }
            }
        }
    }

    private func summaryText(kind: ToolKind, count: Int) -> String {
        switch kind {
        case .read: "查看了 \(count) 个文件"
        case .edit: "修改了 \(count) 个文件"
        case .run: "运行了 \(count) 条命令"
        case .search: "搜索了 \(count) 次"
        case .web: "查了 \(count) 个网页"
        case .agent: "子 agent \(count) 个"
        case .tasks: "更新待办 \(count) 次"
        default: "调用了 \(count) 次工具"
        }
    }
}

/// Collapsible thinking row: streams tail while active, collapses when done, no chevron if empty.
private struct ThinkingStepRow: View {
    let step: Step
    let blockID: String
    let streaming: Bool
    @Binding var open: Set<String>

    var body: some View {
        let text = step.text.trimmed
        let hasBody = !text.isEmpty
        let key = "thinking:\(blockID)"
        let expanded = hasBody && ProcessToggleState.isOpen(key, defaultOpen: false, in: open)
        let title: String = {
            if streaming { return "思考中" }
            if let elapsed = ProcessFormat.duration(ms: step.processDurationMs) { return "思考了 \(elapsed)" }
            return "思考"
        }()

        VStack(alignment: .leading, spacing: Space.xs) {
            let label = HStack(spacing: Space.sm) {
                if streaming {
                    OrbitSpinner(size: 14, active: false)
                } else {
                    HStateMark(kind: .ended, size: 9)
                }
                Text(title)
                    .font(.dsSm)
                    .foregroundStyle(Color.textSecondary)
                    .monospacedDigit()
                if hasBody && !streaming {
                    Image(systemName: "chevron.right")
                        .font(.ds2xsMedium)
                        .foregroundStyle(Color.textTertiary)
                        .rotationEffect(.degrees(expanded ? 90 : 0))
                }
                Spacer(minLength: 0)
            }
            .frame(minHeight: 28)
            .contentShape(.rect)

            if hasBody && !streaming {
                Button {
                    Motion.animate(Motion.snappy) {
                        ProcessToggleState.toggle(key, defaultOpen: false, in: &open)
                    }
                } label: {
                    label
                }
                .buttonStyle(.plain)
                .accessibilityHint(expanded ? "收起思考过程" : "展开查看思考过程")
            } else {
                label
            }

            if streaming && hasBody {
                thinkingScroll(text: text, maxHeight: 120, followTail: true)
                    .padding(.leading, 22)
            } else if expanded && hasBody {
                thinkingScroll(text: text, maxHeight: 240, followTail: false)
                    .padding(.leading, 22)
                    .transition(.opacity.combined(with: .move(edge: .top)))
            }
        }
    }

    private func thinkingScroll(text: String, maxHeight: CGFloat, followTail: Bool) -> some View {
        ScrollView(.vertical) {
            Text(text)
                .font(.footnote)
                .foregroundStyle(.secondary)
                .textSelection(.enabled)
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(.vertical, 4)
        }
        .defaultScrollAnchor(followTail ? .bottom : .top)
        .frame(maxHeight: maxHeight)
    }
}

/// Pinned row for a subagent, with its own progress and report (design-system 6).
struct SubagentStepRow: View {
    let id: String
    let agent: ProcessSubagent
    let cwd: String
    @Binding var open: Set<String>
    @Environment(\.dynamicTypeSize) private var typeSize

    var body: some View {
        let key = "sub:\(id)"
        let defaultOpen = agent.state == .failed
        let expanded = agent.canExpand && ProcessToggleState.isOpen(key, defaultOpen: defaultOpen, in: open)

        VStack(alignment: .leading, spacing: Space.xs) {
            if agent.canExpand {
                Button {
                    Motion.animate(Motion.snappy) {
                        ProcessToggleState.toggle(key, defaultOpen: defaultOpen, in: &open)
                    }
                } label: {
                    row(expanded: expanded)
                }
                .buttonStyle(.plain)
                .accessibilityHint(expanded ? "收起子 agent 详情" : "展开查看子 agent 详情")
            } else {
                row(expanded: false)
            }

            if expanded {
                VStack(alignment: .leading, spacing: Space.md) {
                    ForEach(agent.children) { child in
                        ProcessCallRow(call: child, cwd: cwd, open: $open)
                    }
                    if !agent.report.trimmed.isEmpty {
                        Markdown(text: agent.report, messageID: id + "-report")
                            .foregroundStyle(Color.textSecondary)
                            .textSelection(.enabled)
                    }
                }
                .padding(.leading, Space.md)
                .overlay(alignment: .leading) { Capsule().fill(Color.line).frame(width: 2) }
                .padding(.leading, Space.sm)
                .transition(.opacity.combined(with: .move(edge: .top)))
            }
        }
    }

    private func row(expanded: Bool) -> some View {
        let layout = typeSize.isAccessibilitySize ? AnyLayout(VStackLayout(alignment: .leading, spacing: Space.xs))
            : AnyLayout(HStackLayout(spacing: Space.sm))

        return HStack(alignment: .top, spacing: Space.sm) {
            Image(systemName: "chevron.right")
                .font(.ds2xsMedium)
                .foregroundStyle(Color.textTertiary)
                .rotationEffect(.degrees(expanded ? 90 : 0))
                .opacity(agent.canExpand ? 1 : 0)
                .accessibilityHidden(true)
            Image(systemName: toolSymbol(.agent))
                .font(.dsSm)
                .foregroundStyle(Color.textTertiary)
                .accessibilityHidden(true)
            VStack(alignment: .leading, spacing: Space.xs) {
                layout {
                    HStack(spacing: Space.sm) {
                        Text(agent.kind)
                            .font(.dsSmMedium)
                            .foregroundStyle(Color.primary)
                            .lineLimit(1)
                            .layoutPriority(1)
                        if !agent.task.isEmpty {
                            Text(agent.task)
                                .font(.dsSm)
                                .foregroundStyle(Color.textSecondary)
                                .lineLimit(1)
                        }
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)

                    HStack(spacing: Space.sm) {
                        if agent.background {
                            Text("后台")
                                .font(.ds2xs)
                                .foregroundStyle(Color.textSecondary)
                                .padding(.horizontal, Space.xs)
                                .background(Color.sunken, in: .rect(cornerRadius: Radius.chip))
                        }
                        status
                    }
                    .fixedSize(horizontal: true, vertical: false)
                }
                if agent.state == .running {
                    let detail = [
                        agent.progress,
                        agent.toolUses > 0 ? "\(agent.toolUses) 次工具" : "",
                        agent.totalTokens > 0 ? "\(tokens(agent.totalTokens)) token" : "",
                    ].filter { !$0.isEmpty }.joined(separator: " · ")
                    if !detail.isEmpty {
                        Text(detail)
                            .font(.dsXs)
                            .foregroundStyle(Color.textTertiary)
                            .lineLimit(typeSize.isAccessibilitySize ? nil : 1)
                    }
                }
            }
        }
        .padding(.vertical, Space.xs)
        .frame(minHeight: agent.canExpand ? 44 : 28)
        .contentShape(.rect)
        .accessibilityElement(children: .combine)
    }

    @ViewBuilder private var status: some View {
        switch agent.state {
        case .running:
            RunningElapsedLabel(startedAtMs: agent.startedAtMs)
        case .done:
            Text(agent.time.isEmpty ? "完成" : "完成 · \(agent.time)")
                .font(.rowMeta)
                .foregroundStyle(Color.textTertiary)
        case .failed:
            HStack(spacing: Space.xs) {
                Image(systemName: "exclamationmark.triangle.fill")
                    .accessibilityHidden(true)
                Text("出错")
            }
            .font(.dsXs)
            .foregroundStyle(Color.danger)
        }
    }
}

/// Renders system/error/compaction/wakeup notices kept outside folds in place (ui-guidelines 5.10).
struct ProcessNoticeView: View {
    let step: Step
    let tone: ProcessNoticeTone
    var onRetry: (() -> Void)? = nil

    var body: some View {
        switch step.label {
        case "compacted":
            CompactionLine(compaction: step.hasCompaction ? step.compaction : nil)
        case "api_error" where step.hasApiError:
            ApiErrorCard(step: step, onRetry: onRetry)
        case "wakeup":
            OriginLine(label: "定时唤醒", systemImage: "alarm", text: step.text)
        case "task_notification":
            OriginLine(label: "后台任务", systemImage: "timer", text: step.text)
        default:
            noticeRow
        }
    }

    @ViewBuilder private var noticeRow: some View {
        let labelText = noticeLabel(step.label)
        let bodyText = step.text.trimmed
        let icon: String = switch tone {
        case .error, .warning: "exclamationmark.triangle.fill"
        case .info: "info.circle"
        }
        let iconColor: Color = switch tone {
        case .error: .danger
        case .warning: .warning
        case .info: .secondary
        }
        let isRaw = step.label.hasPrefix("raw:")
        HStack(alignment: .firstTextBaseline, spacing: 6) {
            Image(systemName: icon)
                .font(.caption)
                .foregroundStyle(iconColor)
                .accessibilityHidden(true)
            if isRaw {
                Text(bodyText.isEmpty ? labelText : bodyText)
                    .font(.caption.monospaced())
                    .foregroundStyle(.secondary)
                    .lineLimit(3)
                    .textSelection(.enabled)
            } else {
                Text(bodyText.isEmpty ? labelText : "\(labelText)：\(bodyText)")
                    .font(.caption)
                    .foregroundStyle(tone == .info ? Color.secondary : iconColor)
                    .textSelection(.enabled)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(.vertical, 2)
    }
}

/// Compact summary card after the final answer listing changed files with inline diffs (ui-guidelines 7.9).
struct TurnChangesCard: View {
    let turnID: String
    let changes: ProcessChanges
    @Binding var open: Set<String>
    let loadItems: () -> Void

    var body: some View {
        let moreKey = "changes-more:\(turnID)"
        let showAll = open.contains(moreKey)
        let visibleFiles = showAll ? changes.files : changes.preview

        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 6) {
                Image(systemName: "plus.forwardslash.minus")
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    .accessibilityHidden(true)
                Text("改了 \(changes.files.count) 个文件")
                    .font(.subheadline.weight(.medium))
                Spacer(minLength: 4)
                DiffCountsLabel(added: changes.added, removed: changes.removed)
            }

            VStack(alignment: .leading, spacing: 4) {
                ForEach(visibleFiles) { file in
                    fileRow(file)
                }
            }

            if let more = changes.moreLabel, !showAll {
                Button {
                    Motion.animate(Motion.snappy) { _ = open.insert(moreKey) }
                } label: {
                    Text(more)
                        .font(.caption.weight(.medium))
                        .foregroundStyle(.secondary)
                        .frame(maxWidth: .infinity, minHeight: 36, alignment: .leading)
                        .contentShape(.rect)
                }
                .buttonStyle(.plain)
            }
        }
        .padding(Space.lg)
        .frame(maxWidth: .infinity, alignment: .leading)
        .bonfireCard(cornerRadius: Radius.card)
        .bonfireTray()
    }

    @ViewBuilder private func fileRow(_ file: ProcessFileEdit) -> some View {
        let key = "change-file:\(turnID):\(file.id)"
        let expanded = open.contains(key)
        VStack(alignment: .leading, spacing: 6) {
            Button {
                Motion.animate(Motion.snappy) {
                    if open.contains(key) { open.remove(key) } else { open.insert(key) }
                }
                if open.contains(key) && file.diff == nil {
                    loadItems()
                }
            } label: {
                HStack(spacing: 6) {
                    Text(file.path)
                        .font(.footnote.monospaced())
                        .foregroundStyle(.primary)
                        .lineLimit(1)
                        .truncationMode(.middle)
                    Spacer(minLength: 6)
                    if file.added > 0 || file.removed > 0 {
                        DiffCountsLabel(added: file.added, removed: file.removed)
                    }
                    Image(systemName: "chevron.right")
                        .font(.caption2.weight(.semibold))
                        .foregroundStyle(.tertiary)
                        .rotationEffect(.degrees(expanded ? 90 : 0))
                }
                .frame(minHeight: 36)
                .contentShape(.rect)
            }
            .buttonStyle(.plain)
            .accessibilityLabel("\(file.path)，+\(file.added) −\(file.removed)")
            .accessibilityHint(expanded ? "收起改动" : "展开查看改动")

            if expanded {
                if let diff = file.diff, !diff.isEmpty {
                    DiffView(diff: diff, showsCard: false)
                        .background(Color(uiColor: .tertiarySystemFill), in: .rect(cornerRadius: 8))
                        .clipShape(.rect(cornerRadius: 8))
                } else {
                    Text("未记录 diff 详情")
                        .font(.caption)
                        .foregroundStyle(.tertiary)
                        .padding(.bottom, 4)
                }
            }
        }
    }
}

private struct DiffCountsLabel: View {
    let added: Int
    let removed: Int

    var body: some View {
        HStack(spacing: 4) {
            if added > 0 || removed == 0 {
                Text("+\(added)").foregroundStyle(Color.diffAdded)
            }
            if removed > 0 {
                Text("−\(removed)").foregroundStyle(Color.diffRemoved)
            }
        }
        .font(.caption.monospacedDigit())
        .fixedSize()
    }
}

extension ProcessFoldView where B == EmptyView {
    init(
        fold: ProcessFold,
        turnID: String,
        cwd: String,
        turnStartedAtMs: Int64,
        items: [UInt64: Item],
        open: Binding<Set<String>>,
        onEnsureLoaded: @escaping () -> Void
    ) {
        self.init(
            fold: fold,
            turnID: turnID,
            cwd: cwd,
            turnStartedAtMs: turnStartedAtMs,
            items: items,
            open: open,
            onEnsureLoaded: onEnsureLoaded,
            onQuote: { _ in },
            onRetry: nil,
            bubble: { _, _, _ in EmptyView() }
        )
    }
}
