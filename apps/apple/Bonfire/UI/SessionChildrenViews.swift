import SwiftUI

/// Unified status mark for children summaries, sheet rows, and Smith dispatch lines
/// (docs/layout.md 12.1; docs/ui-guidelines.md 4.3, 9.2).
struct SessionStateMark: View {
    let state: SessionMarkState
    var size: CGFloat = 10

    @Environment(\.accessibilityReduceMotion) private var still

    var body: some View {
        Group {
            switch state {
            case .asks:
                Image(systemName: "circle")
                    .font(.system(size: size, weight: .bold))
                    .foregroundStyle(StateTone.needsYou.dot)
                    .symbolEffect(.breathe.pulse, options: .repeat(.continuous), isActive: !still)
            case .error:
                Image(systemName: "circle.fill")
                    .font(.system(size: size))
                    .foregroundStyle(StateTone.needsYou.dot)
            case .working:
                Image(systemName: "circle.fill")
                    .font(.system(size: size))
                    .foregroundStyle(StateTone.working.dot)
            case .unseen:
                Image(systemName: "circle.fill")
                    .font(.system(size: size))
                    .foregroundStyle(StateTone.unread.dot)
            case .idle:
                Image(systemName: "circle.fill")
                    .font(.system(size: size))
                    .foregroundStyle(StateTone.idle.dot)
            case .ended:
                Circle()
                    .strokeBorder(StateTone.offline.dot, lineWidth: 1.5)
                    .frame(width: size, height: size)
            }
        }
        .frame(width: max(14, size * 1.4), height: max(14, size * 1.4))
        .accessibilityHidden(true)
    }
}

/// Pinned summary line above Smith (for its Leaders) and Leader (for its Workers).
/// Behind the `ChildrenStyle` seam so another presentation can swap in cleanly.
struct ChildrenEntry: View {
    let style: ChildrenStyle
    let summary: SessionChildrenSummary
    let onOpenSheet: () -> Void

    @Environment(\.dynamicTypeSize) private var typeSize

    var body: some View {
        switch style {
        case .summarySheet:
            Button(action: onOpenSheet) {
                HStack(spacing: 8) {
                    SessionStateMark(state: summary.markState, size: 10)
                    Text(summary.text)
                        .font(.subheadline.weight(.medium))
                        .foregroundStyle(.primary)
                        .lineLimit(typeSize.isAccessibilitySize ? 2 : 1)
                    Spacer(minLength: 6)
                    Image(systemName: "chevron.right")
                        .font(.caption.weight(.semibold))
                        .foregroundStyle(.tertiary)
                }
                .padding(.horizontal, 14)
                .padding(.vertical, 8)
                .frame(minHeight: 44)
                .contentShape(.capsule)
            }
            .buttonStyle(.plain)
            .hGlass(.capsule)
            .accessibilityLabel(summary.spoken)
            .accessibilityHint("查看全部\(summary.role == .leader ? " Leader" : " Worker")")
        }
    }
}

/// One compact event line in Smith's conversation when it opened a Leader.
struct SmithDispatchRow: View {
    let placement: SmithDispatchPlacement
    let onOpen: () -> Void

    @Environment(\.dynamicTypeSize) private var typeSize

    var body: some View {
        Button(action: onOpen) {
            HStack(spacing: 8) {
                Image(systemName: "arrow.turn.down.right")
                    .font(.caption2.weight(.semibold))
                    .foregroundStyle(.tertiary)
                    .accessibilityHidden(true)
                Text("\(Text("开了 Leader · ").foregroundStyle(.secondary))\(Text(placement.leader.goal).foregroundStyle(.primary).fontWeight(.medium))")
                    .font(.subheadline)
                    .lineLimit(typeSize.isAccessibilitySize ? 2 : 1)
                Spacer(minLength: 6)
                SessionStateMark(state: placement.markState, size: 9)
                Image(systemName: "chevron.right")
                    .font(.caption2.weight(.semibold))
                    .foregroundStyle(.tertiary)
                    .accessibilityHidden(true)
            }
            .padding(.horizontal, 12)
            .padding(.vertical, 8)
            .frame(minHeight: 44)
            .background(
                Color(uiColor: .secondarySystemGroupedBackground).opacity(0.75),
                in: .rect(cornerRadius: 12, style: .continuous)
            )
            .overlay {
                RoundedRectangle(cornerRadius: 12, style: .continuous)
                    .strokeBorder(Color(uiColor: .separator).opacity(0.35), lineWidth: 0.5)
            }
            .contentShape(.rect(cornerRadius: 12, style: .continuous))
        }
        .buttonStyle(.plain)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("开了 Leader，\(placement.leader.goal)，\(placement.markState.spokenWord)")
        .accessibilityAddTraits(.isButton)
    }
}

/// Inset-grouped sheet showing a Smith's Leaders or a Leader's Workers.
struct ChildrenSheet: View {
    let hubs: Hubs
    let summary: SessionChildrenSummary
    let parentTitle: String
    @Binding var isPresented: Bool
    let onSelectChild: (String) -> Void

    @State private var showFinished = false
    @State private var ending: HubSession?
    @State private var board = NoticeBoard()
    @Environment(\.dynamicTypeSize) private var typeSize

    private var sheetTitle: String {
        switch summary.role {
        case .leader:
            return parentTitle.isEmpty ? "Leader" : "\(parentTitle) 的 Leader"
        case .worker:
            return parentTitle.isEmpty ? "Worker" : "\(parentTitle) 的 Worker"
        }
    }

    var body: some View {
        NavigationStack {
            List {
                if !summary.waiting.isEmpty {
                    Section("等你") {
                        ForEach(summary.waiting) { childRow($0) }
                    }
                }
                if !summary.active.isEmpty {
                    Section("在跑") {
                        ForEach(summary.active) { childRow($0) }
                    }
                }
                if !summary.unseen.isEmpty {
                    Section("做完未看") {
                        ForEach(summary.unseen) { childRow($0) }
                    }
                }
                if !summary.finished.isEmpty {
                    Section {
                        DisclosureGroup("已完成 \(summary.finished.count)", isExpanded: $showFinished) {
                            ForEach(summary.finished) { childRow($0) }
                        }
                    }
                }
            }
            .listStyle(.insetGrouped)
            .navigationTitle(sheetTitle)
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("关闭") { isPresented = false }
                }
            }
            .safeAreaInset(edge: .bottom) {
                if let n = board.current {
                    NoticeLine(kind: n.kind, text: n.text, action: n.action)
                        .font(.footnote)
                        .noticeSurface()
                        .padding(.horizontal, 16)
                        .padding(.bottom, 8)
                }
            }
            .endConfirmation($ending, hubs: hubs, board: board)
        }
        .presentationDetents([.medium, .large])
        .presentationDragIndicator(.visible)
    }

    @ViewBuilder
    private func childRow(_ item: SessionChildItem) -> some View {
        Button {
            var tx = Transaction()
            tx.disablesAnimations = true
            withTransaction(tx) {
                onSelectChild(item.session.session.ref.key)
            }
            isPresented = false
        } label: {
            HStack(spacing: 12) {
                SessionStateMark(state: item.markState, size: 10)
                VStack(alignment: .leading, spacing: 3) {
                    Text(item.title)
                        .font(.body.weight(.medium))
                        .foregroundStyle(.primary)
                        .lineLimit(typeSize.isAccessibilitySize ? 3 : 1)
                    if !item.subtitle.isEmpty {
                        Text(item.subtitle)
                            .font(.subheadline)
                            .foregroundStyle(.secondary)
                            .lineLimit(typeSize.isAccessibilitySize ? 3 : 1)
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)

                HStack(spacing: 5) {
                    let showWorkers = summary.role == .leader && item.workersCount > 0
                    if showWorkers {
                        Text("\(Image(systemName: "person.2")) \(item.workersCount)")
                            .font(.caption.monospacedDigit())
                            .foregroundStyle(.secondary)
                            .fixedSize()
                    }
                    TimelineView(.periodic(from: .now, by: 60)) { _ in
                        let t = briefTime(item.session)
                        if !t.isEmpty {
                            HStack(spacing: 5) {
                                if showWorkers {
                                    Text("·")
                                        .font(.caption)
                                        .foregroundStyle(.tertiary)
                                        .accessibilityHidden(true)
                                }
                                Text(t)
                                    .font(.caption.monospacedDigit())
                                    .foregroundStyle(.secondary)
                                    .fixedSize()
                            }
                        }
                    }
                    Image(systemName: "chevron.right")
                        .font(.caption2.weight(.semibold))
                        .foregroundStyle(.tertiary)
                }
            }
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .swipeActions(edge: .trailing, allowsFullSwipe: false) {
            if item.canStop {
                Button("停止", systemImage: item.usesStopTeam ? "person.2.slash" : "stop.circle", role: .destructive) {
                    ending = item.session
                }
            }
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(spokenRowLabel(item))
        .accessibilityAddTraits(.isButton)
        .accessibilityActions {
            if item.canStop {
                Button("停止") { ending = item.session }
            }
        }
    }

    private func spokenRowLabel(_ item: SessionChildItem) -> String {
        var parts = [item.title, item.markState.spokenWord]
        if !item.subtitle.isEmpty { parts.append(item.subtitle) }
        if summary.role == .leader && item.workersCount > 0 { parts.append("\(item.workersCount) 个 Worker") }
        let t = briefTime(item.session)
        if !t.isEmpty { parts.append(t) }
        return parts.joined(separator: "，")
    }
}
