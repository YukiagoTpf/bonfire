import SwiftUI

/// A machine group's header in the machine-first lists (docs/design-system.md 3.5, 4.2):
/// fixed 16x16 online/offline mark slot (ink dot online, muted ring offline),
/// computer name (500), quiet "N 等你" with ring (never a second red pill badge),
/// project count (tabular-nums), and trailing fold chevron.
struct MachineGroupHeader: View {
    let group: MachineGroup
    let expanded: Bool
    let toggle: () -> Void

    var body: some View {
        Button(action: toggle) {
            HStack(spacing: Space.md) {
                HStateMark(kind: group.online ? .unseen : .offline, size: 8, slot: true)
                    .accessibilityHidden(true)
                Text(group.name)
                    .font(.sectionLabel)
                    .foregroundStyle(group.online ? Color.textPrimary : Color.textTertiary)
                    .lineLimit(1)
                if group.hasWaiting {
                    HStack(spacing: Space.xs) {
                        HStateMark(kind: .asks, size: 9, slot: false)
                        Text("\(group.waitingCount) 等你")
                            .font(.rowMeta)
                            .foregroundStyle(Color.textSecondary)
                    }
                    .fixedSize()
                    .accessibilityHidden(true)
                }
                Spacer(minLength: Space.xs)
                Text("\(group.projectCount) 个项目")
                    .font(.rowMeta)
                    .foregroundStyle(group.online ? Color.textSecondary : Color.textTertiary)
                    .lineLimit(1)
                    .fixedSize()
                    .accessibilityHidden(true)
                Image(systemName: "chevron.right")
                    .font(.dsSmMedium)
                    .foregroundStyle(Color.textTertiary)
                    .rotationEffect(.degrees(expanded ? 90 : 0))
                    .accessibilityHidden(true)
            }
            .frame(minHeight: 44)
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .textCase(nil)
        .accessibilityElement(children: .combine)
        .accessibilityLabel(spokenLabel)
        .accessibilityValue(expanded ? "已展开" : "已收起")
        .accessibilityAddTraits(.isHeader)
    }

    private var spokenLabel: String {
        var parts = [group.name, "\(group.projectCount) 个项目"]
        if group.hasWaiting { parts.append("\(group.waitingCount) 个等你") }
        if !group.online { parts.append("离线") }
        return parts.joined(separator: "，")
    }
}
