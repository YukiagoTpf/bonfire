import SwiftUI

// Step-by-step agent task checklist with spinning active-step ring and header TaskRing
// (`taskList` in `design/components.json`, aligned with `apps/web/src/ui/agent/TaskList.tsx`
// and `docs/design-system.md` 6):
// - 24 pt step badges: filled ink circle + check when done, numbered 21 pt ring with
//   0.8 s rotating ember arc when running (static `3,3` dashed ember ring under Reduce Motion),
//   danger alert icon on error, quiet numbered ring when pending.
// - Completed rows stay muted (`Color.textSecondary`) without strikethrough; labels wrap freely.

enum TaskStepStatus: String, Equatable {
    case done
    case running
    case pending
    case error

    var accessibilityWord: String {
        switch self {
        case .done: "已完成"
        case .running: "进行中"
        case .pending: "待执行"
        case .error: "失败"
        }
    }
}

struct TaskListDetail: Equatable, Identifiable {
    let id: String
    let label: String
    var meta: String? = nil

    init(id: String? = nil, label: String, meta: String? = nil) {
        self.id = id ?? label
        self.label = label
        self.meta = meta
    }
}

struct TaskListItem: Equatable, Identifiable {
    let id: String
    let step: Int
    let label: String
    let status: TaskStepStatus
    var meta: String? = nil
    var defaultOpen: Bool = false
    var details: [TaskListDetail] = []

    /// Maps `SessionSummary.todos` into `TaskListItem` values matching `todosToTaskItems` in `TaskList.tsx`.
    static func fromTodos(_ todos: [Bonfire_V1_TodoItem]) -> [TaskListItem] {
        todos.enumerated().map { idx, todo in
            let status: TaskStepStatus = switch todo.status {
            case .done: .done
            case .inProgress: .running
            default: .pending
            }
            let meta: String? = switch todo.status {
            case .done: "已完成"
            case .inProgress: "进行中"
            default: nil
            }
            return TaskListItem(
                id: todo.id.isEmpty ? "todo-\(idx + 1)" : todo.id,
                step: idx + 1,
                label: todo.text,
                status: status,
                meta: meta
            )
        }
    }

    /// Maps `TaskAcceptance.criteria` into `TaskListItem` values.
    static func fromCriteria(_ criteria: [Bonfire_V1_TaskCriterion]) -> [TaskListItem] {
        criteria.enumerated().map { idx, c in
            TaskListItem(
                id: "criterion-\(idx + 1)",
                step: idx + 1,
                label: c.text,
                status: c.met ? .done : .pending
            )
        }
    }

    static func progress(of items: [TaskListItem]) -> (done: Int, total: Int, active: Bool) {
        let done = items.filter { $0.status == .done }.count
        let active = items.contains { $0.status == .running }
        return (done, items.count, active)
    }
}

/// 24 pt numbered / spinning step badge matching `StepBadge` in `TaskList.tsx`.
struct TaskStepBadge: View {
    let status: TaskStepStatus
    let step: Int

    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var spinning = false

    var body: some View {
        ZStack {
            switch status {
            case .done:
                Circle()
                    .fill(Color.ink)
                    .frame(width: 22, height: 22)
                Image(systemName: BonfireIcon.done.systemName)
                    .font(.dsXsMedium)
                    .foregroundStyle(Color.onInk)

            case .running:
                Circle()
                    .stroke(Color.lineStrong, lineWidth: 1.75)
                    .frame(width: 21, height: 21)
                if reduceMotion {
                    Circle()
                        .stroke(
                            Color.ember,
                            style: StrokeStyle(lineWidth: 1.75, dash: [3, 3])
                        )
                        .frame(width: 21, height: 21)
                } else {
                    Circle()
                        .trim(from: 0, to: 0.28)
                        .stroke(
                            Color.ember,
                            style: StrokeStyle(lineWidth: 2, lineCap: .round)
                        )
                        .frame(width: 21, height: 21)
                        .rotationEffect(.degrees(spinning ? 360 : 0))
                        .onAppear { startSpin() }
                        .onChange(of: reduceMotion) { _, reduced in
                            if reduced { spinning = false } else { startSpin() }
                        }
                        .onDisappear { spinning = false }
                }
                Text("\(step)")
                    .font(.dsXsMedium)
                    .monospacedDigit()
                    .foregroundStyle(Color.textPrimary)

            case .error:
                Image(systemName: BonfireIcon.alert.systemName)
                    .resizable()
                    .scaledToFit()
                    .frame(width: 16, height: 16)
                    .foregroundStyle(Color.danger)

            case .pending:
                Circle()
                    .stroke(Color.lineStrong, lineWidth: 1.5)
                    .frame(width: 21, height: 21)
                Text("\(step)")
                    .font(.dsXsMedium)
                    .monospacedDigit()
                    .foregroundStyle(Color.textTertiary)
            }
        }
        .frame(width: 24, height: 24)
        .accessibilityHidden(true)
    }

    private func startSpin() {
        guard !reduceMotion else {
            spinning = false
            return
        }
        spinning = false
        withAnimation(Motion.spinner) {
            spinning = true
        }
    }
}

/// Section header pairing a title on the left with a 22 pt `TaskRing` on the right.
struct TaskListSectionHeader: View {
    let title: String
    let items: [TaskListItem]
    var active: Bool? = nil

    var body: some View {
        let progress = TaskListItem.progress(of: items)
        HStack(spacing: Space.md) {
            Text(title)
                .font(.dsSmMedium)
                .foregroundStyle(Color.textPrimary)
                .lineLimit(1)
            Spacer(minLength: Space.sm)
            TaskRing(
                done: progress.done,
                total: progress.total,
                working: active ?? progress.active,
                size: 22,
                strokeWidth: 2.2,
                inactiveColor: .ink
            )
        }
        .textCase(nil)
    }
}

/// Single step row with 24 pt badge, free-wrapping label (no strikethrough on done),
/// optional trailing status/meta, and optional expandable detail rail.
struct TaskListRowView: View {
    let item: TaskListItem
    @State private var open: Bool

    init(item: TaskListItem) {
        self.item = item
        self._open = State(initialValue: item.defaultOpen && !item.details.isEmpty)
    }

    private var hasDetails: Bool {
        !item.details.isEmpty
    }

    var body: some View {
        VStack(alignment: .leading, spacing: Space.sm) {
            if hasDetails {
                Button {
                    Motion.animate(Motion.easeOut(Motion.fast)) { open.toggle() }
                } label: {
                    rowContent
                }
                .buttonStyle(.plain)
                .accessibilityValue(open ? "已展开" : "已收起")
            } else {
                rowContent
            }

            if hasDetails && open {
                HStack(alignment: .top, spacing: Space.md) {
                    Rectangle()
                        .fill(Color.line)
                        .frame(width: 1)
                        .frame(maxHeight: .infinity)
                        .frame(width: 24)
                        .accessibilityHidden(true)
                    VStack(alignment: .leading, spacing: Space.xs) {
                        ForEach(item.details) { detail in
                            HStack(alignment: .firstTextBaseline, spacing: Space.sm) {
                                Text(detail.label)
                                    .font(.dsXs)
                                    .foregroundStyle(Color.textSecondary)
                                    .fixedSize(horizontal: false, vertical: true)
                                    .frame(maxWidth: .infinity, alignment: .leading)
                                if let meta = detail.meta, !meta.isEmpty {
                                    Text(meta)
                                        .font(.dsXs)
                                        .monospacedDigit()
                                        .foregroundStyle(Color.textTertiary)
                                }
                            }
                        }
                    }
                    .padding(.bottom, Space.xs)
                }
                .motionTransition(.opacity)
            }
        }
        .accessibilityElement(children: .combine)
        .accessibilityLabel(spokenLabel)
    }

    private var rowContent: some View {
        HStack(alignment: .center, spacing: Space.md) {
            TaskStepBadge(status: item.status, step: item.step)
            Text(item.label)
                .font(.dsSmMedium)
                .foregroundStyle(item.status == .done ? Color.textSecondary : Color.textPrimary)
                .fixedSize(horizontal: false, vertical: true)
                .frame(maxWidth: .infinity, alignment: .leading)
            if let meta = item.meta, !meta.isEmpty {
                Text(meta)
                    .font(.dsXs)
                    .monospacedDigit()
                    .foregroundStyle(item.status == .error ? Color.danger : Color.textTertiary)
                    .fixedSize()
            }
            if hasDetails {
                Image(systemName: BonfireIcon.forward.systemName)
                    .font(.dsXsMedium)
                    .foregroundStyle(Color.textTertiary)
                    .rotationEffect(.degrees(open ? 90 : 0))
                    .accessibilityHidden(true)
            }
        }
        .frame(minHeight: 40)
        .contentShape(.rect)
    }

    private var spokenLabel: String {
        var parts = ["第 \(item.step) 步", item.label, item.status.accessibilityWord]
        if let meta = item.meta, !meta.isEmpty, meta != item.status.accessibilityWord {
            parts.append(meta)
        }
        return parts.joined(separator: "，")
    }
}

/// Standalone card-framed step checklist (`TaskList` in `TaskList.tsx`, `design-system.md` 6).
struct TaskListView: View {
    var title: String = "任务清单"
    let items: [TaskListItem]
    var active: Bool? = nil
    var framed: Bool = true

    @Environment(\.displayScale) private var displayScale

    var body: some View {
        let hairline = 1 / max(displayScale, 1)
        let card = VStack(alignment: .leading, spacing: 0) {
            TaskListSectionHeader(title: title, items: items, active: active)
                .padding(.horizontal, Space.lg)
                .padding(.vertical, Space.md)

            Rectangle()
                .fill(Color.line)
                .frame(height: hairline)

            ForEach(Array(items.enumerated()), id: \.element.id) { idx, item in
                TaskListRowView(item: item)
                    .padding(.horizontal, Space.lg)
                    .padding(.vertical, Space.xs)
                if idx + 1 < items.count {
                    Rectangle()
                        .fill(Color.line)
                        .frame(height: hairline)
                }
            }
        }

        if framed {
            card.bonfireCard(cornerRadius: Radius.card)
        } else {
            card
        }
    }
}
