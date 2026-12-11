import SwiftUI

/// Status mark for children summaries, sheet rows, and Smith dispatch lines: the
/// lists' HStateMark (docs/layout.md 12.1; docs/ui-guidelines.md 4.3, 9.1).
struct SessionStateMark: View {
    let state: SessionMarkState
    var size: CGFloat = 10

    var body: some View {
        // Same marks as the lists (HStateMark): a still red ring, never breathing (ui-guidelines 9.1).
        HStateMark(kind: HStateMarkKind(rawValue: state.rawValue) ?? .idle, size: size)
            .frame(width: HStateMark.slotSize, height: HStateMark.slotSize)
            .accessibilityHidden(true)
    }
}

/// Pinned summary line above Smith (for its Leaders) and Leader (for its Workers).
/// At most one sub-bar under the session top bar (docs/design-system.md 7.2).
struct ChildrenEntry: View {
    let style: ChildrenStyle
    let summary: SessionChildrenSummary
    let onOpenSheet: () -> Void

    @Environment(\.dynamicTypeSize) private var typeSize
    @Environment(\.displayScale) private var displayScale

    private var hasAttention: Bool {
        summary.markState == .asks || summary.markState == .error
    }

    var body: some View {
        let hairline = 1 / max(displayScale, 1)
        switch style {
        case .summarySheet:
            Button(action: onOpenSheet) {
                HStack(spacing: Space.md) {
                    SessionStateMark(state: summary.markState, size: 10)
                    Text(summary.text)
                        .font(.dsSmMedium)
                        .foregroundStyle(Color.textPrimary)
                        .lineLimit(typeSize.isAccessibilitySize ? 2 : 1)
                    Spacer(minLength: Space.sm)
                    Image(systemName: "chevron.right")
                        .font(.dsXsMedium)
                        .foregroundStyle(Color.textTertiary)
                        .accessibilityHidden(true)
                }
                .padding(.horizontal, Space.lg)
                .padding(.vertical, Space.sm)
                .frame(minHeight: 40)
                .background(
                    hasAttention ? StateTone.needsYou.tint.opacity(0.6) : Color.surface,
                    in: Capsule()
                )
                .overlay {
                    Capsule()
                        .strokeBorder(
                            hasAttention ? StateTone.needsYou.dot.opacity(0.35) : Color.line,
                            lineWidth: hairline
                        )
                }
                .contentShape(.capsule)
            }
            .buttonStyle(.plain)
            .accessibilityLabel(summary.spoken)
            .accessibilityHint("查看\(summary.role == .leader ? " Leader" : " Worker") 团队与动态")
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
            HStack(spacing: Space.md) {
                Image(systemName: "arrow.turn.down.right")
                    .font(.ds2xsMedium)
                    .foregroundStyle(Color.textTertiary)
                    .accessibilityHidden(true)
                Text("\(Text("开了 Leader · ").foregroundStyle(Color.textSecondary))\(Text(placement.leader.goal).foregroundStyle(Color.textPrimary).fontWeight(.medium))")
                    .font(.dsBase)
                    .lineLimit(typeSize.isAccessibilitySize ? 2 : 1)
                Spacer(minLength: Space.sm)
                SessionStateMark(state: placement.markState, size: 9)
                Image(systemName: "chevron.right")
                    .font(.ds2xsMedium)
                    .foregroundStyle(Color.textTertiary)
                    .accessibilityHidden(true)
            }
            .padding(.horizontal, Space.lg)
            .padding(.vertical, Space.md)
            .frame(minHeight: 44)
            .bonfireCard(cornerRadius: Radius.card)
            .contentShape(.rect(cornerRadius: Radius.card, style: .continuous))
        }
        .buttonStyle(.plain)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("开了 Leader，\(placement.leader.goal)，\(placement.markState.spokenWord)")
        .accessibilityAddTraits(.isButton)
    }
}

/// Bottom sheet showing a Leader's Workers (or Keeper's Leaders) as a TeamTree + recent TeamActivity
/// (docs/design-system.md 6, 7.2).
struct ChildrenSheet: View {
    let hubs: Hubs
    let parent: HubSession
    let summary: SessionChildrenSummary
    let parentTitle: String
    var parentTurns: [Turn] = []
    var parentItems: [UInt64: Item] = [:]
    @Binding var isPresented: Bool
    let onSelectChild: (String) -> Void

    @State private var showFinished = false
    @State private var ending: HubSession?
    @State private var board = NoticeBoard()
    @Environment(\.dynamicTypeSize) private var typeSize

    private var activeChildren: [SessionChildItem] {
        summary.waiting + summary.active + summary.unseen
    }

    private var allChildren: [SessionChildItem] {
        activeChildren + summary.finished
    }

    private var fleet: Fleet {
        hubs.hub(parent.hubId)?.fleet ?? Fleet()
    }

    var body: some View {
        let activities = TeamActivityBuilder.build(
            parent: parent,
            children: allChildren,
            fleet: fleet,
            parentTurns: parentTurns,
            parentItems: parentItems
        )

        NavigationStack {
            List {
                Section("团队树") {
                    parentTreeNode
                    ForEach(activeChildren) { item in
                        treeChildRow(item)
                    }
                    if !summary.finished.isEmpty {
                        DisclosureGroup("已完成 \(summary.finished.count)", isExpanded: $showFinished.motion(Motion.snappy)) {
                            ForEach(summary.finished) { item in
                                treeChildRow(item)
                            }
                        }
                        .font(.dsSmMedium)
                        .foregroundStyle(Color.textSecondary)
                    }
                }
                .listRowBackground(Color.surface)

                if !activities.isEmpty {
                    Section("团队动态") {
                        ForEach(Array(activities.enumerated()), id: \.element.id) { idx, entry in
                            activityRow(entry, isLast: idx == activities.count - 1)
                        }
                    }
                    .listRowBackground(Color.surface)
                }
            }
            .listStyle(.insetGrouped)
            .bonfireTrayBackground()
            .navigationTitle("团队与动态")
            .navigationBarTitleDisplayMode(.inline)
            .safeAreaInset(edge: .bottom) {
                if let n = board.current {
                    NoticeLine(kind: n.kind, text: n.text, action: n.action)
                        .font(.dsSm)
                        .noticeSurface()
                        .padding(.horizontal, Space.xl)
                        .padding(.bottom, Space.md)
                }
            }
            .endConfirmation($ending, hubs: hubs, board: board)
        }
        .presentationDetents([.medium, .large])
        .presentationDragIndicator(.visible)
    }

    private var parentTreeNode: some View {
        HStack(spacing: Space.md) {
            SessionStateMark(state: summary.markState, size: 10)
            VStack(alignment: .leading, spacing: Space.xxs) {
                HStack(spacing: Space.sm) {
                    Text(parentTitle.isEmpty ? parent.goal : parentTitle)
                        .font(.rowTitle)
                        .foregroundStyle(Color.textPrimary)
                        .lineLimit(typeSize.isAccessibilitySize ? 2 : 1)
                    Tag(SessionHeaderSubtitle.roleLabel(parent.role))
                }
                Text(summary.text)
                    .font(.dsXs)
                    .foregroundStyle(Color.textSecondary)
                    .lineLimit(1)
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .padding(.vertical, Space.xxs)
        .accessibilityElement(children: .combine)
    }

    @ViewBuilder
    private func treeChildRow(_ item: SessionChildItem) -> some View {
        Button {
            var tx = Transaction()
            tx.disablesAnimations = true
            withTransaction(tx) {
                onSelectChild(item.session.session.ref.key)
            }
            isPresented = false
        } label: {
            HStack(alignment: .top, spacing: Space.md) {
                // Thin vertical tree guide rail aligning under parent's 16pt mark slot.
                Rectangle()
                    .fill(Color.lineStrong)
                    .frame(width: 1)
                    .padding(.leading, 7)
                    .padding(.trailing, 4)
                    .accessibilityHidden(true)

                SessionStateMark(state: item.markState, size: 10)
                    .padding(.top, 2)

                VStack(alignment: .leading, spacing: Space.xxs) {
                    HStack(spacing: Space.sm) {
                        Text(item.title)
                            .font(.rowTitle)
                            .foregroundStyle(item.markState == .ended ? Color.textSecondary : Color.textPrimary)
                            .lineLimit(typeSize.isAccessibilitySize ? 3 : 1)
                        if item.session.session.takenOver {
                            Tag("已接管")
                        }
                    }
                    if !item.subtitle.isEmpty {
                        Text(item.subtitle)
                            .font(.rowSubtitle)
                            .foregroundStyle(item.markState == .error ? Color.danger : Color.textSecondary)
                            .lineLimit(typeSize.isAccessibilitySize ? 3 : 2)
                    }
                    if item.session.session.hasUserFacingTrouble, let trouble = item.session.session.activeTrouble {
                        HStack(spacing: Space.xs) {
                            Image(systemName: "exclamationmark.triangle.fill")
                                .font(.ds2xs)
                                .foregroundStyle(Color.danger)
                                .accessibilityHidden(true)
                            TroubleHeadlineText(trouble: trouble)
                                .font(.dsXs)
                                .foregroundStyle(Color.danger)
                                .lineLimit(2)
                        }
                    } else if item.session.session.hasParentToldTrouble {
                        ParentToldTroubleNote(item: item.session, font: .dsXs)
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)

                HStack(spacing: Space.xs) {
                    let showWorkers = summary.role == .leader && item.workersCount > 0
                    if showWorkers {
                        Text("\(Image(systemName: "person.2")) \(item.workersCount)")
                            .font(.rowMeta)
                            .foregroundStyle(Color.textSecondary)
                            .fixedSize()
                    }
                    TimelineView(.periodic(from: .now, by: 60)) { _ in
                        let t = briefTime(item.session)
                        if !t.isEmpty {
                            HStack(spacing: Space.xs) {
                                if showWorkers {
                                    Text("·")
                                        .font(.dsXs)
                                        .foregroundStyle(Color.textTertiary)
                                        .accessibilityHidden(true)
                                }
                                Text(t)
                                    .font(.rowMeta)
                                    .foregroundStyle(Color.textSecondary)
                                    .fixedSize()
                            }
                        }
                    }
                    Image(systemName: "chevron.right")
                        .font(.ds2xsMedium)
                        .foregroundStyle(Color.textTertiary)
                        .accessibilityHidden(true)
                }
                .padding(.top, 2)
            }
            .padding(.vertical, Space.xxs)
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

    @ViewBuilder
    private func activityRow(_ entry: TeamActivityEntry, isLast: Bool) -> some View {
        HStack(alignment: .top, spacing: Space.md) {
            VStack(spacing: 0) {
                Circle()
                    .fill(activityDotColor(entry.tone))
                    .frame(width: 7, height: 7)
                    .padding(.top, 6)
                if !isLast {
                    Rectangle()
                        .fill(Color.line)
                        .frame(width: 1)
                        .frame(maxHeight: .infinity)
                        .padding(.top, Space.xs)
                }
            }
            .frame(width: HStateMark.slotSize)
            .accessibilityHidden(true)

            VStack(alignment: .leading, spacing: Space.xs) {
                HStack(alignment: .firstTextBaseline, spacing: Space.xs) {
                    Text(entry.actor)
                        .font(.dsSmMedium)
                        .foregroundStyle(Color.textPrimary)
                        .lineLimit(1)
                    Text(entry.action)
                        .font(.dsSm)
                        .foregroundStyle(Color.textSecondary)
                        .lineLimit(1)
                    if let suffix = entry.suffix {
                        Text(suffix)
                            .font(.dsXs)
                            .foregroundStyle(entry.tone == .error ? Color.danger : Color.ember)
                            .lineLimit(1)
                    }
                    Spacer(minLength: Space.xs)
                    if !entry.timeLabel.isEmpty {
                        Text(entry.timeLabel)
                            .font(.rowMeta)
                            .foregroundStyle(Color.textTertiary)
                            .fixedSize()
                    }
                }
                if let target = entry.target {
                    if entry.isMono {
                        Text(target)
                            .font(.mono)
                            .foregroundStyle(Color.textPrimary)
                            .lineLimit(2)
                            .padding(.horizontal, Space.sm)
                            .padding(.vertical, Space.xxs)
                            .background(Color.sunken, in: .rect(cornerRadius: Radius.chip))
                    } else {
                        Text(target)
                            .font(.dsXs)
                            .foregroundStyle(Color.textSecondary)
                            .lineLimit(2)
                    }
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .padding(.vertical, Space.xxs)
        .accessibilityElement(children: .combine)
    }

    private func activityDotColor(_ tone: TeamActivityEntry.Tone) -> Color {
        switch tone {
        case .error: Color.danger
        case .needs: StateTone.needsYou.dot
        case .working: Color.ember
        case .neutral: Color.textTertiary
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
