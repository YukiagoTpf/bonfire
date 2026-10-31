import SwiftUI

/// A session's state as a dot (docs/architecture.md §6.3). "Needs you"
/// breathes, "working" wears a halo, the rest are plain.
struct StateDot: View {
    let state: SessionState
    var size: CGFloat = 10

    var body: some View {
        Image(systemName: state == .working ? "smallcircle.filled.circle" : "circle.fill")
            .font(.system(size: state == .working ? size * 1.5 : size))
            .foregroundStyle(StateTone.of(state).dot)
            .symbolEffect(.breathe.pulse.byLayer, options: .repeat(.continuous), isActive: state == .needsYou)
            .frame(width: size * 1.6, height: size * 1.6)
            .accessibilityLabel(stateLabel(state))
    }
}

/// A small rounded tag.
struct Tag: View {
    let text: String
    var color: Color = .secondary
    var fill: Color = Color(uiColor: .tertiarySystemFill)

    init(_ text: String, color: Color = .secondary, fill: Color = Color(uiColor: .tertiarySystemFill)) {
        self.text = text
        self.color = color
        self.fill = fill
    }

    var body: some View {
        Text(text).font(.caption2.weight(.medium)).foregroundStyle(color).lineLimit(1)
            .padding(.horizontal, 6).padding(.vertical, 2)
            .background(fill, in: .rect(cornerRadius: 6))
    }
}

/// Lays out children in rows, wrapping when a row is full.
struct FlowLayout: Layout {
    var spacing: CGFloat = 8

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        let rows = arrange(proposal.width ?? .infinity, subviews)
        let width = rows.map(\.width).max() ?? 0
        let height = rows.map(\.height).reduce(0, +) + spacing * CGFloat(max(rows.count - 1, 0))
        return CGSize(width: proposal.width ?? width, height: height)
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        var y = bounds.minY
        for row in arrange(bounds.width, subviews) {
            var x = bounds.minX
            for i in row.items {
                let s = subviews[i].sizeThatFits(.unspecified)
                subviews[i].place(at: CGPoint(x: x, y: y), proposal: ProposedViewSize(width: min(s.width, bounds.width), height: s.height))
                x += s.width + spacing
            }
            y += row.height + spacing
        }
    }

    private struct Row { var items: [Int] = []; var width: CGFloat = 0; var height: CGFloat = 0 }

    private func arrange(_ maxWidth: CGFloat, _ subviews: Subviews) -> [Row] {
        var rows: [Row] = []
        var row = Row()
        for (i, v) in subviews.enumerated() {
            let s = v.sizeThatFits(.unspecified)
            let w = min(s.width, maxWidth)
            if !row.items.isEmpty && row.width + spacing + w > maxWidth {
                rows.append(row)
                row = Row()
            }
            row.width += (row.items.isEmpty ? 0 : spacing) + w
            row.height = max(row.height, s.height)
            row.items.append(i)
        }
        if !row.items.isEmpty { rows.append(row) }
        return rows
    }
}

extension View {
    /// Tints a prominent button: ink for the usual choice, a state's red to stop.
    func answerStyle(primary: Bool) -> some View {
        Group {
            if primary {
                buttonStyle(.borderedProminent).tint(.ink)
            } else {
                buttonStyle(.bordered).tint(.primary)
            }
        }
        .buttonBorderShape(.capsule)
    }
}
