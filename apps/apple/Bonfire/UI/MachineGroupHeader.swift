import SwiftUI

/// A machine group's header in the machine-first lists (spec R4): the
/// computer name, the waiting count as a badge, the project count and a fold
/// chevron. The whole row is one VoiceOver element and a 44-point-ish tap
/// target (ui-guidelines 2.2, 10.2). Used by the Projects tab and Layout H's
/// Agents page.
struct MachineGroupHeader: View {
    let group: MachineGroup
    let expanded: Bool
    let toggle: () -> Void

    var body: some View {
        Button(action: toggle) {
            HStack(spacing: 8) {
                Image(systemName: "desktopcomputer")
                    .font(.subheadline.weight(.medium))
                    .foregroundStyle(group.online ? HierarchicalShapeStyle.secondary : HierarchicalShapeStyle.tertiary)
                    .accessibilityHidden(true)
                Text(group.name)
                    .font(.footnote.weight(.semibold))
                    .foregroundStyle(group.online ? Color.primary : Color.secondary)
                    .lineLimit(1)
                if group.hasWaiting {
                    Text("等你 \(group.waitingCount)")
                        .font(.caption2.weight(.semibold).monospacedDigit())
                        .foregroundStyle(.white)
                        .padding(.horizontal, 6)
                        .padding(.vertical, 2)
                        .background(StateTone.needsYouBadge, in: .capsule)
                        .accessibilityHidden(true)
                }
                Spacer(minLength: 4)
                Text("\(group.projectCount) 个项目")
                    .font(.caption)
                    .foregroundStyle(Color.secondary)
                    .lineLimit(1)
                    .accessibilityHidden(true)
                Image(systemName: "chevron.right")
                    .font(.footnote.weight(.semibold))
                    .foregroundStyle(.tertiary)
                    .rotationEffect(.degrees(expanded ? 90 : 0))
                    .accessibilityHidden(true)
            }
            .frame(minHeight: 44)
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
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
