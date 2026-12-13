import SwiftUI

// Task Page & Worker Sheet shared agent-UI components
// (docs/layout.md 13.5, 13.6, 14.2; docs/design-system.md 4.2, 6; docs/multiplatform.md 3.5).
// All symbols go through generated `BonfireIcon`; all fonts come from `Theme.swift`.

/// Inline and sheet Worker card (`workerCard` in `design/components.json`):
/// - Leading `AgentGlyph`
/// - Line 1: title (500) + right-aligned status (`m:ss` live timer while working, `HStateMark` + state word
///   for needs/error, checkmark for done, quiet word for interrupted/idle)
/// - Line 2 (when metadata exists): full agent name, model, effort, tool count, duration (when not working),
///   and parent Leader name (on multi-Leader tasks)
/// - Line 3: latest activity step, approval summary, result, or error line
struct TaskWorkerCardView: View {
    let worker: WorkerCardModel
    var showParentLeader: Bool = false
    var turnStartedAtMs: Int64? = nil
    let onTap: () -> Void

    var body: some View {
        Button(action: onTap) {
            HStack(alignment: .top, spacing: Space.md + Space.xxs) {
                AgentMarkBadge(agent: worker.agent, size: 16)
                    .padding(.top, Space.xxs)
                    .accessibilityHidden(true)

                VStack(alignment: .leading, spacing: Space.xxs) {
                    HStack(alignment: .firstTextBaseline, spacing: Space.sm) {
                        Text(worker.title)
                            .font(.rowTitle)
                            .foregroundStyle(Color.textPrimary)
                            .lineLimit(1)
                            .truncationMode(.tail)
                        Spacer(minLength: Space.sm)
                        trailingStatus
                    }

                    if hasMetaRow {
                        metadataRow
                    }

                    if let sub = worker.subtitle, !sub.isEmpty {
                        Text(sub)
                            .font(.dsXs)
                            .foregroundStyle(worker.mark == .error ? Color.danger : Color.textTertiary)
                            .lineLimit(1)
                            .truncationMode(.tail)
                    }
                }
            }
            .padding(.horizontal, Space.lg)
            .padding(.vertical, Space.md + Space.xxs)
            .frame(maxWidth: .infinity, alignment: .leading)
            .bonfireCard(cornerRadius: Radius.card)
            .contentShape(.rect(cornerRadius: Radius.card, style: .continuous))
        }
        .buttonStyle(.plain)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(spokenLabel)
        .accessibilityAddTraits(.isButton)
        .accessibilityHint("打开 Worker 对话")
        .accessibilityIdentifier("task.worker.\(worker.id)")
    }

    @ViewBuilder
    private var trailingStatus: some View {
        if worker.isFinished {
            Image(systemName: BonfireIcon.done.systemName)
                .font(.dsXsMedium)
                .foregroundStyle(Color.textSecondary)
                .fixedSize()
        } else if worker.isWorking {
            HStack(spacing: Space.xs) {
                HStateMark(kind: .working, size: 7)
                    .accessibilityHidden(true)
                if let startMs = turnStartedAtMs, startMs > 0 {
                    TimelineView(.periodic(from: .now, by: 1)) { ctx in
                        let now = Int64(ctx.date.timeIntervalSince1970 * 1000)
                        Text(TaskTimeFormat.elapsed(ms: max(0, now - startMs)))
                            .font(.rowMeta)
                            .foregroundStyle(Color.textSecondary)
                            .fixedSize()
                    }
                } else if let ms = worker.elapsedMs, ms > 0 {
                    Text(TaskTimeFormat.elapsed(ms: ms))
                        .font(.rowMeta)
                        .foregroundStyle(Color.textSecondary)
                        .fixedSize()
                } else {
                    Text(worker.stateWord)
                        .font(.dsXs)
                        .foregroundStyle(Color.textSecondary)
                        .fixedSize()
                }
            }
            .fixedSize()
        } else if worker.mark == .needs {
            HStack(spacing: Space.xs) {
                HStateMark(kind: .asks, size: 8)
                    .accessibilityHidden(true)
                Text(worker.stateWord)
                    .font(.dsXs)
                    .foregroundStyle(Color.textPrimary)
                    .fixedSize()
            }
            .fixedSize()
        } else if worker.mark == .error {
            HStack(spacing: Space.xs) {
                HStateMark(kind: .error, size: 8)
                    .accessibilityHidden(true)
                Text(worker.stateWord)
                    .font(.dsXsMedium)
                    .foregroundStyle(Color.danger)
                    .fixedSize()
            }
            .fixedSize()
        } else {
            Text(worker.stateWord)
                .font(.dsXs)
                .foregroundStyle(Color.textTertiary)
                .fixedSize()
        }
    }

    private var agentModelEffortText: String {
        var parts: [String] = []
        if !worker.agentName.isEmpty {
            parts.append(worker.agentName)
        }
        if let model = worker.model, !model.isEmpty {
            parts.append(modelName(model))
        }
        if let effort = worker.effort, !effort.isEmpty, effort != "default" {
            parts.append(effort)
        }
        return parts.joined(separator: " · ")
    }

    private var showsElapsedMeta: Bool {
        !worker.isWorking && (worker.elapsedMs ?? 0) >= 1000
    }

    private var hasMetaRow: Bool {
        !agentModelEffortText.isEmpty
            || (worker.toolCount ?? 0) > 0
            || showsElapsedMeta
            || (showParentLeader && !(worker.parentLeaderTitle ?? "").isEmpty)
    }

    /// Meta row aligned with `PhoneWorkerCard.tsx` and `WorkerCard.tsx` (layout 13.5, 14.2):
    /// `<agent> · <model> · <effort>`, wrench + tool count, clock + elapsed (only when not working),
    /// and parent Leader title (only when the task has > 1 Leader).
    private var metadataRow: some View {
        FlowLayout(spacing: Space.md, verticalAlignment: .center) {
            if !agentModelEffortText.isEmpty {
                Text(agentModelEffortText)
                    .lineLimit(1)
                    .truncationMode(.tail)
            }
            if let count = worker.toolCount, count > 0 {
                HStack(spacing: Space.xxs) {
                    Image(systemName: BonfireIcon.tool.systemName)
                        .resizable()
                        .scaledToFit()
                        .frame(width: 11, height: 11)
                    Text("\(count)")
                        .monospacedDigit()
                }
                .fixedSize()
                .accessibilityHidden(true)
            }
            if showsElapsedMeta, let ms = worker.elapsedMs {
                HStack(spacing: Space.xxs) {
                    Image(systemName: BonfireIcon.duration.systemName)
                        .resizable()
                        .scaledToFit()
                        .frame(width: 11, height: 11)
                    Text(TaskTimeFormat.elapsed(ms: ms))
                        .monospacedDigit()
                }
                .fixedSize()
                .accessibilityHidden(true)
            }
            if showParentLeader, let parent = worker.parentLeaderTitle, !parent.isEmpty {
                Text(parent)
                    .lineLimit(1)
                    .truncationMode(.tail)
            }
        }
        .font(.rowMeta)
        .foregroundStyle(Color.textTertiary)
    }

    private var spokenLabel: String {
        var parts = [worker.title, worker.stateWord]
        if !worker.agentName.isEmpty { parts.append(worker.agentName) }
        if let count = worker.toolCount, count > 0 { parts.append("\(count) 次工具调用") }
        if showsElapsedMeta, let ms = worker.elapsedMs { parts.append("用时 \(TaskTimeFormat.elapsed(ms: ms))") }
        if showParentLeader, let parent = worker.parentLeaderTitle, !parent.isEmpty { parts.append("属于 \(parent)") }
        if let sub = worker.subtitle, !sub.isEmpty { parts.append(sub) }
        return parts.joined(separator: "，")
    }
}

/// Collapsed completed Workers row (`completedWorkers` in `design/components.json`):
/// - `.inline` (inside Leader transcript, layout 13.5): `[chevron] [hammer] [checkmark] N`
/// - `.sheet` (inside WorkerSheet list, layout 13.6 / 14.2): `[chevron] 已完成 N`
struct CompletedWorkersFoldRow: View {
    enum Style {
        case inline
        case sheet
    }

    let workers: [WorkerCardModel]
    let style: Style
    var showParentLeader: Bool = false
    let onSelect: (String) -> Void

    @State private var expanded = false

    var body: some View {
        VStack(alignment: .leading, spacing: Space.sm) {
            Button {
                Motion.animate(Motion.snappy) { expanded.toggle() }
            } label: {
                HStack(spacing: Space.sm) {
                    Image(systemName: BonfireIcon.forward.systemName)
                        .font(.ds2xsMedium)
                        .foregroundStyle(Color.textTertiary)
                        .rotationEffect(.degrees(expanded ? 90 : 0))
                        .frame(width: 12)
                        .accessibilityHidden(true)

                    switch style {
                    case .inline:
                        HStack(spacing: Space.xs) {
                            Image(systemName: BonfireIcon.worker.systemName)
                                .resizable()
                                .scaledToFit()
                                .frame(width: 12, height: 12)
                                .foregroundStyle(Color.textTertiary)
                            Image(systemName: BonfireIcon.done.systemName)
                                .font(.ds2xsMedium)
                                .foregroundStyle(Color.textSecondary)
                            Text("\(workers.count)")
                                .font(.rowMeta)
                                .foregroundStyle(Color.textSecondary)
                        }
                    case .sheet:
                        Text("已完成 \(workers.count)")
                            .font(.dsSmMedium)
                            .foregroundStyle(Color.textSecondary)
                    }

                    Spacer(minLength: 0)
                }
                .frame(minHeight: 34)
                .contentShape(.rect)
            }
            .buttonStyle(.plain)
            .accessibilityLabel("已完成 \(workers.count) 个 Worker")
            .accessibilityValue(expanded ? "已展开" : "已收起")
            .accessibilityIdentifier("task.workers.completed")

            if expanded {
                VStack(alignment: .leading, spacing: Space.sm) {
                    ForEach(workers) { worker in
                        TaskWorkerCardView(
                            worker: worker,
                            showParentLeader: showParentLeader,
                            onTap: { onSelect(worker.id) }
                        )
                    }
                }
                .motionTransition(.opacity.combined(with: .move(edge: .top)))
            }
        }
    }
}

/// End-of-transcript status line when the Leader finished its turn and waits on running Workers
/// (`waitingForWorkers` in `design/components.json`, docs/layout.md 13.5).
struct WaitingForWorkersLine: View {
    let errors: Int
    let waiting: Int
    let working: Int

    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        HStack(spacing: Space.md) {
            threeEmberDots
            Text("在等 Worker")
                .font(.dsSm)
                .foregroundStyle(Color.textSecondary)
            if errors > 0 || waiting > 0 || working > 0 {
                MarkCountCluster(
                    errors: errors,
                    waiting: waiting,
                    working: working,
                    markSize: 7.5
                )
            }
            Spacer(minLength: 0)
        }
        .padding(.vertical, Space.xs)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(spokenLabel)
        .accessibilityIdentifier("task.waitingForWorkers")
    }

    private var threeEmberDots: some View {
        TimelineView(.animation(minimumInterval: 0.12, paused: reduceMotion)) { ctx in
            let phase = reduceMotion ? 0.0 : ctx.date.timeIntervalSinceReferenceDate * 3.0
            HStack(spacing: 3) {
                ForEach(0..<3, id: \.self) { idx in
                    let wave = reduceMotion ? 0.8 : (0.35 + 0.65 * (0.5 + 0.5 * sin(phase - Double(idx) * 0.9)))
                    Circle()
                        .fill(Color.ember.opacity(wave))
                        .frame(width: 4.5, height: 4.5)
                }
            }
        }
        .accessibilityHidden(true)
    }

    private var spokenLabel: String {
        var parts = ["在等 Worker"]
        if errors > 0 { parts.append("\(errors) 个出错") }
        if waiting > 0 { parts.append("\(waiting) 个待处理") }
        if working > 0 { parts.append("\(working) 个工作中") }
        return parts.joined(separator: "，")
    }
}

/// Top-bar Worker summary pill (`workerCount` in `design/components.json`, docs/layout.md 13.5, 14.2).
/// Hidden when `pill.isEmpty`.
struct WorkerSummaryPill: View {
    let pill: WorkerSummaryPillModel
    let onTap: () -> Void

    @Environment(\.displayScale) private var displayScale

    var body: some View {
        let hairline = 1 / max(displayScale, 1)
        Button(action: onTap) {
            HStack(spacing: Space.sm) {
                Image(systemName: BonfireIcon.worker.systemName)
                    .resizable()
                    .scaledToFit()
                    .frame(width: 13, height: 13)
                    .foregroundStyle(Color.textSecondary)

                if pill.allDone {
                    HStack(spacing: Space.xxs) {
                        Image(systemName: BonfireIcon.done.systemName)
                            .font(.ds2xsMedium)
                            .foregroundStyle(Color.textSecondary)
                        Text("\(pill.done)")
                            .font(.rowMeta)
                            .foregroundStyle(Color.textSecondary)
                    }
                } else {
                    Text("\(pill.total)")
                        .font(.rowMeta)
                        .foregroundStyle(Color.textPrimary)
                    if pill.errors > 0 || pill.waiting > 0 || pill.working > 0 {
                        MarkCountCluster(
                            errors: pill.errors,
                            waiting: pill.waiting,
                            working: pill.working,
                            markSize: 7
                        )
                    }
                }
            }
            .padding(.horizontal, Space.md + Space.xxs)
            .frame(minHeight: 32)
            .background(Color.surface, in: RoundedRectangle(cornerRadius: Radius.control + 2, style: .continuous))
            .overlay {
                RoundedRectangle(cornerRadius: Radius.control + 2, style: .continuous)
                    .strokeBorder(Color.lineStrong, lineWidth: hairline)
            }
            .frame(minHeight: 44)
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(spokenLabel)
        .accessibilityAddTraits(.isButton)
        .accessibilityHint("打开 Worker 面板")
        .accessibilityIdentifier("task.workerPill")
    }

    private var spokenLabel: String {
        if pill.allDone {
            return "Worker 共 \(pill.total) 个，全部已完成"
        }
        var parts = ["Worker 共 \(pill.total) 个"]
        if pill.errors > 0 { parts.append("\(pill.errors) 个出错") }
        if pill.waiting > 0 { parts.append("\(pill.waiting) 个待处理") }
        if pill.working > 0 { parts.append("\(pill.working) 个工作中") }
        return parts.joined(separator: "，")
    }
}

/// Left-aligned origin prompt bubble (`origin` in `design/components.json`, docs/layout.md 13.5, 13.6):
/// renders the Keeper-sent or Leader-sent first prompt on the left with a sender header,
/// visually distinct from the right-aligned user bubble.
struct OriginMessageBubble: View {
    let sender: TaskOriginSender
    let text: String
    var attachments: [Attachment] = []

    @Environment(\.displayScale) private var displayScale

    var body: some View {
        let hairline = 1 / max(displayScale, 1)
        VStack(alignment: .leading, spacing: Space.xs) {
            HStack(spacing: Space.xs) {
                switch sender {
                case .keeper:
                    Image(systemName: BonfireIcon.projectKeeper.systemName)
                        .resizable()
                        .scaledToFit()
                        .frame(width: 12, height: 12)
                        .foregroundStyle(Color.textSecondary)
                case .leader(_, let agent):
                    AgentMarkBadge(agent: agent, size: 16)
                }
                Text(sender.displayName)
                    .font(.dsXsMedium)
                    .foregroundStyle(Color.textSecondary)
                    .lineLimit(1)
            }
            .accessibilityHidden(true)

            if !attachments.isEmpty {
                AttachmentList(attachments: attachments)
            }

            if !text.isEmpty {
                Text(text)
                    .font(.dsMd)
                    .foregroundStyle(Color.textPrimary)
                    .fixedSize(horizontal: false, vertical: true)
                    .padding(.horizontal, Space.xl)
                    .padding(.vertical, Space.md)
                    .background(Color.sunken, in: .rect(cornerRadius: Radius.bubble, style: .continuous))
                    .overlay {
                        RoundedRectangle(cornerRadius: Radius.bubble, style: .continuous)
                            .strokeBorder(Color.line, lineWidth: hairline)
                    }
                    .textSelection(.enabled)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(.trailing, 48)
        .accessibilityElement(children: .combine)
        .accessibilityLabel("来自 \(sender.displayName)：\(text)")
    }
}

/// Compact one-line dock row shown on the Leader side when the waiting Worker is currently open
/// in `WorkerSheet` (docs/layout.md 13.5: 「写迁移脚本 · 待批准 →」).
struct OpenWorkerCardLinkRow: View {
    let link: OpenWorkerCardLink
    let onTap: () -> Void

    var body: some View {
        Button(action: onTap) {
            HStack(spacing: Space.md) {
                HStateMark(kind: link.isError ? .error : .asks, size: 9, slot: true)
                    .accessibilityHidden(true)
                Text("\(link.workerTitle) · \(link.stateWord)")
                    .font(.dsSmMedium)
                    .foregroundStyle(Color.textPrimary)
                    .lineLimit(1)
                Spacer(minLength: Space.sm)
                Image(systemName: BonfireIcon.forward.systemName)
                    .font(.dsSmMedium)
                    .foregroundStyle(Color.textTertiary)
                    .accessibilityHidden(true)
            }
            .padding(.horizontal, Space.lg)
            .padding(.vertical, Space.md)
            .frame(minHeight: 44)
            .bonfireCard(cornerRadius: Radius.card, raised: true)
            .contentShape(.rect(cornerRadius: Radius.card, style: .continuous))
        }
        .buttonStyle(.plain)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("\(link.workerTitle)，\(link.stateWord)")
        .accessibilityHint("切到这个 Worker 对话")
        .accessibilityIdentifier("task.dock.openWorkerLink")
    }
}
