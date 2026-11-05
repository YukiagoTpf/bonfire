import SwiftUI

/*
 * The session page's top (docs/layout.md §10.3): a strip of gauges under
 * the title (context, plan, edits, cost), and the tabs Conversation, Plan,
 * Edits. A wide page keeps the plan and the edits in a column on the right
 * instead.
 */

enum SessionTab: Hashable {
    case chat, plan, changes

    var label: String {
        switch self {
        case .chat: "对话"
        case .plan: "计划"
        case .changes: "改动"
        }
    }
}

/// The gauges under the title, each there only when the agent reports it.
/// A tap goes to its tab; the context opens the usage.
struct SessionMeter: View {
    let session: SessionSummary
    /// The tab a gauge goes to, nil where there is none (no plan tab
    /// beside the right-hand column, no edits where files cannot be read).
    var goes: (SessionTab) -> Bool = { _ in true }
    let onPick: (SessionTab) -> Void
    let onContext: () -> Void

    static func shows(_ s: SessionSummary) -> Bool {
        s.contextWindow > 0 || !s.todos.isEmpty || editsText(s) != nil || s.costUsd > 0
    }

    var body: some View {
        let s = session
        HStack(spacing: 8) {
            if s.contextWindow > 0 {
                let f = contextFraction(s.contextTokens, s.contextWindow)
                cell("上下文", value: "\(Int((f * 100).rounded()))%", spoken: "上下文 \(Int((f * 100).rounded()))%", action: onContext) {
                    bar(f, tint: MeterLevel(fraction: f).color)
                }
            }
            if let t = TodoProgress(s.todos) {
                cell("计划", value: t.text, spoken: "计划 做完 \(t.done) 项，共 \(t.total) 项",
                     action: goes(.plan) ? { onPick(.plan) } : nil) {
                    bar(t.fraction, tint: Color.primary.opacity(0.55))
                }
            }
            if editsText(s) != nil {
                cell("改动", value: s.editedFiles > 0 ? "\(s.editedFiles) 个文件" : "",
                     spoken: "改动 \(s.editedFiles) 个文件，加 \(s.linesAdded) 行，删 \(s.linesRemoved) 行",
                     action: goes(.changes) ? { onPick(.changes) } : nil) {
                    HStack(spacing: 4) {
                        Text("+\(s.linesAdded)").foregroundStyle(Color.diffAdded)
                        Text("−\(s.linesRemoved)").foregroundStyle(Color.diffRemoved)
                    }
                    .font(.caption2.monospacedDigit())
                    .lineLimit(1)
                }
            }
            if s.costUsd > 0 {
                cell("费用", value: money(s.costUsd), spoken: "费用 \(money(s.costUsd))", action: nil) { EmptyView() }
            }
        }
        .fixedSize(horizontal: false, vertical: true)
    }

    private func bar(_ f: Double, tint: Color) -> some View {
        ProgressView(value: f).tint(tint).accessibilityHidden(true)
    }

    /// One gauge: its name, its value, and a bar or the lines under it.
    private func cell<Extra: View>(_ name: String, value: String, spoken: String, action: (() -> Void)?,
                                   @ViewBuilder extra: () -> Extra) -> some View {
        let content = VStack(alignment: .leading, spacing: 2) {
            Text(name).font(.caption2).foregroundStyle(.secondary)
            if !value.isEmpty {
                Text(value).font(.subheadline.monospacedDigit()).lineLimit(1).minimumScaleFactor(0.8)
            }
            extra()
        }
        .padding(.horizontal, 10).padding(.vertical, 6)
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .background(Color(uiColor: .tertiarySystemFill), in: .rect(cornerRadius: 12))
        .contentShape(.rect(cornerRadius: 12))
        return Group {
            if let action {
                Button(action: action) { content }
                    .buttonStyle(.plain)
                    .accessibilityLabel(spoken)
            } else {
                content
                    .accessibilityElement(children: .ignore)
                    .accessibilityLabel(spoken)
            }
        }
        .frame(minHeight: 44)
    }
}

/// The agent's to-do list in its order, the one under way picked out.
struct PlanList: View {
    let todos: [Bonfire_V1_TodoItem]

    var body: some View {
        VStack(alignment: .leading, spacing: 2) {
            if let t = TodoProgress(todos) {
                HStack(spacing: 8) {
                    ProgressView(value: t.fraction).tint(Color.primary.opacity(0.55))
                    Text(t.text).font(.subheadline.monospacedDigit()).foregroundStyle(.secondary)
                }
                .padding(.horizontal, 4).padding(.bottom, 8)
                .accessibilityElement(children: .ignore)
                .accessibilityLabel("做完 \(t.done) 项，共 \(t.total) 项")
            }
            ForEach(Array(todos.enumerated()), id: \.offset) { _, item in
                row(item)
            }
        }
    }

    private func row(_ item: Bonfire_V1_TodoItem) -> some View {
        let now = item.status == .inProgress
        let done = item.status == .done
        return HStack(alignment: .firstTextBaseline, spacing: 10) {
            Image(systemName: done ? "checkmark.circle.fill" : now ? "circle.circle.fill" : "circle")
                .foregroundStyle(now ? StateTone.working.dot : done ? Color.secondary : Color(uiColor: .tertiaryLabel))
                .accessibilityHidden(true)
            Text(item.text)
                .font(.body)
                .foregroundStyle(done ? .secondary : .primary)
                .strikethrough(done, color: .secondary)
                .frame(maxWidth: .infinity, alignment: .leading)
                .textSelection(.enabled)
        }
        .padding(.horizontal, 10).padding(.vertical, 8)
        .background(now ? StateTone.working.tint : .clear, in: .rect(cornerRadius: 10))
        .accessibilityElement(children: .combine)
        .accessibilityValue(done ? "做完了" : now ? "在做" : "待做")
    }
}

/// The plan as a tab of its own: the list, scrolled.
struct PlanPage: View {
    let todos: [Bonfire_V1_TodoItem]

    var body: some View {
        ScrollView {
            PlanList(todos: todos)
                .padding(16)
                .frame(maxWidth: readableWidth)
                .frame(maxWidth: .infinity)
        }
    }
}

/// A wide session page's right-hand column: the plan, then the edits.
struct SessionRail: View {
    let model: SessionModel
    let todos: [Bonfire_V1_TodoItem]
    let files: Bool
    let onPick: (ChangedFile) -> Void

    var body: some View {
        List {
            if !todos.isEmpty {
                Section {
                    PlanList(todos: todos)
                        .listRowInsets(EdgeInsets(top: 8, leading: 8, bottom: 8, trailing: 8))
                } header: {
                    Text("计划").font(.subheadline.weight(.semibold)).foregroundStyle(Color.primary).textCase(nil)
                }
            }
            if files {
                ChangesSections(model: model, header: true, onPick: onPick)
            }
        }
        .listStyle(.insetGrouped)
    }
}

/// The edits as a tab: git's view of the directory (docs/features.md §3.6).
struct ChangesPage: View {
    let model: SessionModel
    let onPick: (ChangedFile) -> Void

    var body: some View {
        List { ChangesSections(model: model, onPick: onPick) }
            .listStyle(.insetGrouped)
    }
}
