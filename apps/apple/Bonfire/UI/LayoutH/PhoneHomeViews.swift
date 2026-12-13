import SwiftUI

// Phone v7 Home building blocks (docs/layout.md 14.1, 14.5; docs/design-system.md 4.2, 6, 7.1;
// docs/multiplatform.md 3.5). All symbols come from generated `BonfireIcon`; all type sizes come
// from `Theme.swift` ladder tokens.

/// Compact status mark + non-zero count cluster shared across the computer strip,
/// computer headers, task rows, and task Worker pills (docs/design-system.md 4.2, 6).
/// Fixed order: error (danger triangle) -> waiting (red ring) -> working (ember dot).
struct MarkCountCluster: View {
    let errors: Int
    let waiting: Int
    let working: Int
    var onInk: Bool = false
    var markSize: CGFloat = 8

    var body: some View {
        let countColor: Color = onInk ? .onInk : .textSecondary
        HStack(spacing: Space.sm) {
            if errors > 0 {
                HStack(spacing: Space.xxs) {
                    Image(systemName: BonfireIcon.alert.systemName)
                        .resizable()
                        .scaledToFit()
                        .frame(width: markSize + 1, height: markSize + 1)
                        .foregroundStyle(Color.danger)
                    Text("\(errors)")
                        .font(.rowMeta)
                        .foregroundStyle(onInk ? Color.onInk : Color.danger)
                }
            }
            if waiting > 0 {
                HStack(spacing: Space.xxs) {
                    Circle()
                        .strokeBorder(StateTone.needsYou.dot, lineWidth: 1.8)
                        .frame(width: markSize, height: markSize)
                    Text("\(waiting)")
                        .font(.rowMeta)
                        .foregroundStyle(countColor)
                }
            }
            if working > 0 {
                HStack(spacing: Space.xxs) {
                    Circle()
                        .fill(StateTone.working.dot)
                        .frame(width: markSize - 1, height: markSize - 1)
                    Text("\(working)")
                        .font(.rowMeta)
                        .foregroundStyle(countColor)
                }
            }
        }
        .fixedSize()
        .accessibilityHidden(true)
    }

    var isEmpty: Bool {
        errors == 0 && waiting == 0 && working == 0
    }
}

/// Horizontal computer axis pinned below the Phone Home top bar (docs/layout.md 14.1).
/// Leading pill is 「全部」; online computers sort by recent activity with ink dot + counts;
/// offline computers sort last dimmed with a hollow ring.
struct ComputerStrip: View {
    let machines: [PhoneMachineGroup]
    @Binding var selectedMachineId: String?

    @Environment(\.displayScale) private var displayScale

    var body: some View {
        let hairline = 1 / max(displayScale, 1)
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: Space.md) {
                allPill(hairline: hairline)
                ForEach(machines) { machine in
                    machinePill(machine, hairline: hairline)
                }
            }
            .padding(.horizontal, Space.xl)
            .padding(.top, Space.xxs)
            .padding(.bottom, Space.md)
        }
        .background(Color.tray)
    }

    private func allPill(hairline: CGFloat) -> some View {
        let isSelected = selectedMachineId == nil
        return Button {
            Motion.animate(Motion.snappy) { selectedMachineId = nil }
        } label: {
            Text("全部")
                .font(.dsSmMedium)
                .foregroundStyle(isSelected ? Color.onInk : Color.textPrimary)
                .padding(.horizontal, Space.lg)
                .frame(minHeight: 34)
                .background(isSelected ? Color.ink : Color.surface, in: .capsule)
                .overlay {
                    if !isSelected {
                        Capsule().strokeBorder(Color.line, lineWidth: hairline)
                    }
                }
        }
        .buttonStyle(.plain)
        .accessibilityLabel("全部电脑")
        .accessibilityAddTraits(isSelected ? [.isSelected] : [])
        .accessibilityIdentifier("home.strip.all")
    }

    private func machinePill(_ machine: PhoneMachineGroup, hairline: CGFloat) -> some View {
        let isSelected = selectedMachineId == machine.id
        let isOffline = !machine.online
        let fillColor: Color = isSelected ? .ink : (isOffline ? .clear : .surface)
        let strokeColor: Color = isOffline ? .lineStrong : .line
        let textColor: Color = isSelected ? .onInk : (isOffline ? .textTertiary : .textPrimary)

        return Button {
            Motion.animate(Motion.snappy) {
                selectedMachineId = isSelected ? nil : machine.id
            }
        } label: {
            HStack(spacing: Space.sm) {
                if isOffline {
                    Circle()
                        .strokeBorder(isSelected ? Color.onInk.opacity(0.75) : Color.textTertiary, lineWidth: 1.3)
                        .frame(width: 8, height: 8)
                } else {
                    Circle()
                        .fill(isSelected ? Color.onInk : Color.ink)
                        .frame(width: 7, height: 7)
                }
                Text(machine.name)
                    .font(.dsSmMedium)
                    .foregroundStyle(textColor)
                    .lineLimit(1)
                if !isOffline && (machine.errors > 0 || machine.waiting > 0 || machine.working > 0) {
                    MarkCountCluster(
                        errors: machine.errors,
                        waiting: machine.waiting,
                        working: machine.working,
                        onInk: isSelected,
                        markSize: 7.5
                    )
                }
            }
            .padding(.leading, Space.md + Space.xxs)
            .padding(.trailing, Space.lg)
            .frame(minHeight: 34)
            .background(fillColor, in: .capsule)
            .overlay {
                if !isSelected {
                    Capsule().strokeBorder(strokeColor, lineWidth: hairline)
                }
            }
        }
        .buttonStyle(.plain)
        .accessibilityLabel(spokenLabel(machine))
        .accessibilityAddTraits(isSelected ? [.isSelected] : [])
        .accessibilityIdentifier("home.strip.\(machine.id)")
    }

    private func spokenLabel(_ m: PhoneMachineGroup) -> String {
        guard m.online else { return "\(m.name)，离线" }
        var parts = [m.name, "在线"]
        if m.errors > 0 { parts.append("\(m.errors) 个出错") }
        if m.waiting > 0 { parts.append("\(m.waiting) 个待处理") }
        if m.working > 0 { parts.append("\(m.working) 个工作中") }
        return parts.joined(separator: "，")
    }
}

/// Compact project subheader inside a computer card (docs/layout.md 13.1, 14.1).
/// Shows the project tile, project name (with optional disambiguator), and a quiet ink dot
/// whenever any active task in the project or its Keeper has unread progress.
struct PhoneProjectSubheader: View {
    let projectGroup: PhoneProjectGroup
    let project: Project?
    var disambiguator: String = ""
    let onOpen: () -> Void

    var body: some View {
        let name = projectTitle(projectGroup.name)
        let display = disambiguator.isEmpty ? name : "\(name) · \(disambiguator)"

        Button(action: onOpen) {
            HStack(spacing: Space.md) {
                if let project {
                    ProjectFace(project: project, size: 16)
                } else {
                    ProjectAvatar(name: projectGroup.name, size: 16)
                }
                Text(display)
                    .font(.dsXsMedium)
                    .foregroundStyle(Color.textTertiary)
                    .lineLimit(1)
                Spacer(minLength: Space.sm)
                if projectGroup.hasUnread {
                    HStateMark(kind: .unseen, size: 7)
                        .accessibilityHidden(true)
                }
            }
            .frame(minHeight: 32)
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(projectGroup.hasUnread ? "\(display)，新进展" : display)
        .accessibilityAddTraits(.isButton)
        .accessibilityHint("打开项目")
    }
}

/// Two-line task row inside a computer/project group (docs/layout.md 14.1, multiplatform 3.5):
/// - Leading fixed 20 pt status mark slot (`HStateMark`)
/// - Line 1: task title + Keeper shield (when started by a Keeper) + relative activity time
/// - Line 2: Leader agent glyph(s), Worker hammer + count + active mark+counts, preview text
struct PhoneTaskRow: View {
    let task: PhoneTaskItem
    let leaderAgents: [String]
    var isSelected: Bool = false
    let onOpen: () -> Void

    var body: some View {
        let workerCount = task.workerSessionIds?.count ?? 0
        let showCluster = workerCount > 0

        Button(action: onOpen) {
            HStack(alignment: .center, spacing: Space.md + Space.xxs) {
                HStateMark(kind: task.mark.stateMarkKind, size: 10, slot: true)
                    .frame(width: 20, height: 20)
                    .accessibilityHidden(true)

                VStack(alignment: .leading, spacing: Space.xxs) {
                    HStack(alignment: .firstTextBaseline, spacing: Space.sm) {
                        Text(task.title)
                            .font(.rowTitle)
                            .foregroundStyle(Color.textPrimary)
                            .lineLimit(1)
                            .truncationMode(.tail)
                        if task.fromKeeper {
                            Image(systemName: BonfireIcon.projectKeeper.systemName)
                                .resizable()
                                .scaledToFit()
                                .frame(width: 11, height: 11)
                                .foregroundStyle(Color.textTertiary)
                                .accessibilityHidden(true)
                        }
                        Spacer(minLength: Space.sm)
                        if task.activityAtMs > 0 {
                            TimelineView(.periodic(from: .now, by: 60)) { _ in
                                Text(ago(task.activityAtMs))
                                    .font(.rowMeta)
                                    .foregroundStyle(Color.textTertiary)
                                    .lineLimit(1)
                                    .fixedSize()
                            }
                        }
                    }

                    HStack(spacing: Space.sm) {
                        if !leaderAgents.isEmpty {
                            HStack(spacing: Space.xxs) {
                                ForEach(Array(leaderAgents.prefix(3).enumerated()), id: \.offset) { _, agent in
                                    AgentMarkBadge(agent: agent, size: 16)
                                }
                            }
                            .accessibilityHidden(true)
                        }

                        if workerCount > 0 {
                            HStack(spacing: Space.xxs) {
                                Image(systemName: BonfireIcon.worker.systemName)
                                    .resizable()
                                    .scaledToFit()
                                    .frame(width: 11, height: 11)
                                    .foregroundStyle(Color.textTertiary)
                                Text("\(workerCount)")
                                    .font(.rowMeta)
                                    .foregroundStyle(Color.textSecondary)
                            }
                            .fixedSize()
                            .accessibilityHidden(true)
                        }

                        if showCluster && (task.errors > 0 || task.waiting > 0 || task.working > 0) {
                            MarkCountCluster(
                                errors: task.errors,
                                waiting: task.waiting,
                                working: task.working,
                                markSize: 7.5
                            )
                        }

                        if let preview = task.preview, !preview.isEmpty {
                            Text(preview)
                                .font(.rowSubtitle)
                                .foregroundStyle(Color.textTertiary)
                                .lineLimit(1)
                                .truncationMode(.tail)
                        }
                        Spacer(minLength: 0)
                    }
                }
            }
            .frame(minHeight: 48)
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .listRowBackground(isSelected ? Color.surfaceSelected : Color.surface)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(spokenLabel(workerCount: workerCount))
        .accessibilityAddTraits(.isButton)
        .accessibilityHint("打开任务")
        .accessibilityIdentifier("home.task.\(task.id)")
    }

    private func spokenLabel(workerCount: Int) -> String {
        var parts = [task.title]
        if task.fromKeeper { parts.append("来自 Keeper") }
        let markLabel = task.mark.stateMarkKind.label
        if !markLabel.isEmpty { parts.append(markLabel) }
        if workerCount > 0 { parts.append("\(workerCount) 个 Worker") }
        if let preview = task.preview, !preview.isEmpty { parts.append(preview) }
        return parts.joined(separator: "，")
    }
}

/// Compact disclosure row for 「已完成 N」, 「其他项目 N」, and 「其他会话 N」
/// (docs/layout.md 13.1, 14.1; docs/multiplatform.md 3.5).
struct PhoneDisclosureRow: View {
    let icon: BonfireIcon
    let title: String
    var counts: SharedPhoneCounts? = nil
    let expanded: Bool
    let accessibilityId: String
    let toggle: () -> Void

    var body: some View {
        Button(action: toggle) {
            HStack(spacing: Space.md + Space.xxs) {
                Image(systemName: icon.systemName)
                    .resizable()
                    .scaledToFit()
                    .frame(width: 15, height: 15)
                    .foregroundStyle(Color.textTertiary)
                    .frame(width: 20, height: 20)
                    .accessibilityHidden(true)
                Text(title)
                    .font(.dsBase)
                    .foregroundStyle(Color.textSecondary)
                    .lineLimit(1)
                Spacer(minLength: Space.sm)
                if let counts, counts.error > 0 || counts.needs > 0 || counts.working > 0 {
                    MarkCountCluster(
                        errors: counts.error,
                        waiting: counts.needs,
                        working: counts.working,
                        markSize: 7.5
                    )
                }
                Image(systemName: BonfireIcon.forward.systemName)
                    .font(.dsSmMedium)
                    .foregroundStyle(Color.textTertiary)
                    .rotationEffect(.degrees(expanded ? 90 : 0))
                    .accessibilityHidden(true)
            }
            .frame(minHeight: 36)
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .accessibilityLabel(spokenLabel)
        .accessibilityValue(expanded ? "已展开" : "已收起")
        .accessibilityIdentifier(accessibilityId)
    }

    private var spokenLabel: String {
        guard let counts else { return title }
        var parts = [title]
        if counts.error > 0 { parts.append("\(counts.error) 个出错") }
        if counts.needs > 0 { parts.append("\(counts.needs) 个待处理") }
        if counts.working > 0 { parts.append("\(counts.working) 个工作中") }
        return parts.joined(separator: "，")
    }
}

/// Compact indented preview row for a session under 「其他会话 N」 (docs/layout.md 13.1, 14.1).
struct PhoneOtherSessionRow: View {
    let item: HubSession
    var isSelected: Bool = false
    let onOpen: () -> Void

    private var stateMark: HStateMarkKind {
        if item.session.role == .leader && item.session.team.failed > 0 { return .error }
        if asksUser(item) || (item.running && (item.session.attention == .waitingOnYou || item.session.pendingInteractions > 0)) {
            return .asks
        }
        if item.running && (item.session.attention == .running || item.state == .working) { return .working }
        if item.session.attention == .new || item.state == .unread { return .unseen }
        return .idle
    }

    private var hasDraft: Bool {
        !Drafts.text(hub: item.hubId, session: item.session.ref.key)
            .trimmingCharacters(in: .whitespacesAndNewlines)
            .isEmpty
    }

    var body: some View {
        let mark = stateMark
        Button(action: onOpen) {
            HStack(spacing: Space.md) {
                HStateMark(kind: mark, size: 9, slot: true)
                    .frame(width: 20, height: 20)
                    .accessibilityHidden(true)
                Text(item.goal)
                    .font(.dsBase)
                    .foregroundStyle(Color.textPrimary)
                    .lineLimit(1)
                    .truncationMode(.tail)
                Spacer(minLength: Space.sm)
                if hasDraft {
                    Image(systemName: BonfireIcon.draft.systemName)
                        .font(.dsXs)
                        .foregroundStyle(Color.textTertiary)
                        .accessibilityHidden(true)
                }
                HTime(item: item)
                    .font(.rowMeta)
                    .foregroundStyle(Color.textTertiary)
                    .lineLimit(1)
                    .fixedSize()
            }
            .padding(.leading, Space.xl)
            .frame(minHeight: 36)
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .listRowBackground(isSelected ? Color.surfaceSelected : Color.surface)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(mark == .idle ? item.goal : "\(item.goal)，\(mark.label)")
        .accessibilityAddTraits(.isButton)
        .accessibilityIdentifier("home.soloSession.\(item.session.ref.key)")
    }
}

/// Quiet single-row card for an offline computer (docs/layout.md 14.1).
struct PhoneOfflineMachineRow: View {
    let machine: PhoneMachineGroup
    let onOpen: () -> Void

    var body: some View {
        Button(action: onOpen) {
            HStack(spacing: Space.md) {
                HStateMark(kind: .offline, size: 8, slot: true)
                    .accessibilityHidden(true)
                Text(machine.name)
                    .font(.rowTitle)
                    .foregroundStyle(Color.textTertiary)
                    .lineLimit(1)
                Spacer(minLength: Space.sm)
                TimelineView(.periodic(from: .now, by: 60)) { _ in
                    let sub: String = {
                        if let ms = machine.lastSeenMs, ms > 0 {
                            let rel = ago(ms)
                            return rel.isEmpty ? "离线" : "离线 · \(rel)"
                        }
                        return "离线"
                    }()
                    Text(sub)
                        .font(.rowMeta)
                        .foregroundStyle(Color.textTertiary)
                        .lineLimit(1)
                }
            }
            .frame(minHeight: 36)
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("\(machine.name)，离线")
        .accessibilityAddTraits(.isButton)
        .accessibilityIdentifier("home.machine.\(machine.id)")
    }
}

/// Top 5 s undo toast shown after finishing a Task, Leader, or Worker (docs/layout.md 13.8, 14.5).
struct FinishUndoToast: View {
    let entry: PendingFinishUndo
    let onUndo: () -> Void

    var body: some View {
        HStack(spacing: Space.md) {
            Image(systemName: BonfireIcon.complete.systemName)
                .resizable()
                .scaledToFit()
                .frame(width: 16, height: 16)
                .foregroundStyle(Color.textSecondary)
                .accessibilityHidden(true)
            Text(entry.toastText)
                .font(.dsSmMedium)
                .foregroundStyle(Color.textPrimary)
                .lineLimit(1)
                .truncationMode(.tail)
            Spacer(minLength: Space.sm)
            Button("撤销", action: onUndo)
                .font(.dsSmMedium)
                .foregroundStyle(Color.ink)
                .padding(.horizontal, Space.md)
                .padding(.vertical, Space.xs)
                .background(Color.sunken, in: .capsule)
                .buttonStyle(.plain)
                .accessibilityLabel("撤销完成 \(entry.target.title)")
                .accessibilityIdentifier("finish.undo")
        }
        .padding(.horizontal, Space.lg)
        .padding(.vertical, Space.md)
        .bonfireCard(cornerRadius: Radius.card, raised: true)
        .padding(.horizontal, Space.xl)
        .padding(.top, Space.xs)
    }
}

/// Confirmation sheet shown when finishing a Task or Leader that still has unfinished members
/// (docs/layout.md 13.8, 14.5). Uses light buttons only.
struct FinishConfirmSheet: View {
    let prompt: FinishConfirmPrompt
    let onCancel: () -> Void
    let onConfirm: () -> Void

    var body: some View {
        NavigationStack {
            List {
                Section {
                    ForEach(prompt.busy) { member in
                        HStack(spacing: Space.md) {
                            HStateMark(kind: member.mark, size: 9, slot: true)
                                .accessibilityHidden(true)
                            Text(member.title)
                                .font(.rowTitle)
                                .foregroundStyle(Color.textPrimary)
                                .lineLimit(1)
                            Spacer(minLength: Space.sm)
                            Text(member.stateWord)
                                .font(.rowMeta)
                                .foregroundStyle(Color.textSecondary)
                        }
                    }
                } header: {
                    Text(prompt.message)
                        .font(.dsSm)
                        .foregroundStyle(Color.textSecondary)
                        .textCase(nil)
                }
                .listRowBackground(Color.surface)
            }
            .listStyle(.insetGrouped)
            .bonfireTrayBackground()
            .navigationTitle(prompt.headline)
            .navigationBarTitleDisplayMode(.inline)
            .safeAreaInset(edge: .bottom) {
                HStack(spacing: Space.md) {
                    Button("取消", action: onCancel)
                        .answerStyle(primary: false)
                        .frame(maxWidth: .infinity)
                    Button("中断并完成", role: .destructive, action: onConfirm)
                        .answerStyle(primary: false)
                        .foregroundStyle(Color.danger)
                        .frame(maxWidth: .infinity)
                        .accessibilityIdentifier("finish.confirmInterrupt")
                }
                .padding(.horizontal, Space.xl)
                .padding(.vertical, Space.md)
                .background(Color.tray)
            }
        }
        .presentationDetents([.medium])
        .presentationDragIndicator(.visible)
    }
}

struct OptionalFinishAccessibilityAction: ViewModifier {
    let enabled: Bool
    let action: () -> Void

    func body(content: Content) -> some View {
        if enabled {
            content.accessibilityAction(named: "完成任务", action)
        } else {
            content
        }
    }
}
