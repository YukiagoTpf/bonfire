import SwiftUI

// Work-rhythm micro-bar strip aligned with apps/web/src/ui/agent/Rhythm.tsx
// (docs/design-system.md 6, docs/layout.md 13.4/13.5, docs/multiplatform.md 4.1).

enum RhythmKind: String, Codable, Equatable, Sendable {
    case think
    case read
    case run
    case edit
    case error

    var defaultLabel: String {
        switch self {
        case .think: "思考"
        case .read: "读文件"
        case .run: "跑命令"
        case .edit: "改文件"
        case .error: "失败"
        }
    }

    func height(for size: RhythmView.Size) -> CGFloat {
        switch (size, self) {
        case (.sm, .think): 4
        case (.sm, .read): 8
        case (.sm, .run): 10
        case (.sm, .edit), (.sm, .error): 14
        case (.lg, .think): 6
        case (.lg, .read): 10
        case (.lg, .run): 16
        case (.lg, .edit), (.lg, .error): 20
        }
    }

    func fillColor(live: Bool) -> Color {
        if live { return Color.ember }
        switch self {
        case .error: return Color.danger
        case .edit: return Color.ink
        case .run: return Color.textSecondary
        case .read: return Color.textTertiary
        case .think: return Color.lineStrong
        }
    }
}

struct RhythmBar: Equatable, Identifiable, Sendable {
    let id: String
    let kind: RhythmKind
    var label: String? = nil
    var live: Bool = false

    init(id: String = UUID().uuidString, kind: RhythmKind, label: String? = nil, live: Bool = false) {
        self.id = id
        self.kind = kind
        self.label = label
        self.live = live
    }

    var displayLabel: String {
        let trimmed = label?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        return trimmed.isEmpty ? kind.defaultLabel : trimmed
    }
}

/// Work-rhythm micro-bar strip encoding step activity across 4 height tiers
/// (think / read / run / edit), with ember for a live tail and red only for errors.
struct RhythmView: View {
    enum Size: Equatable, Sendable {
        case sm
        case lg

        var barWidth: CGFloat { self == .lg ? 4 : 3 }
        var plainHeight: CGFloat { self == .lg ? 20 : 14 }
        var maxStripWidth: CGFloat { self == .lg ? 160 : 96 }
        var framedMinWidth: CGFloat { self == .lg ? 160 : 80 }
        var framedHeight: CGFloat { self == .lg ? 26 : 18 }
        var framedCornerRadius: CGFloat { self == .lg ? Radius.control : Radius.chip }
        var framedVerticalPadding: CGFloat { self == .lg ? Space.xs : Space.xxs }
    }

    let bars: [RhythmBar]
    var caption: String = "近 10 分钟活动"
    var size: Size = .sm
    var hideCaption: Bool = false
    var plain: Bool = false

    @Environment(\.displayScale) private var displayScale

    var body: some View {
        HStack(alignment: .center, spacing: Space.md) {
            strip
            if !hideCaption {
                Text(caption)
                    .font(.dsXs)
                    .foregroundStyle(Color.textSecondary)
                    .lineLimit(1)
                    .truncationMode(.tail)
            }
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(caption)
    }

    @ViewBuilder
    private var strip: some View {
        let content = HStack(alignment: .bottom, spacing: Space.xxs) {
            ForEach(bars) { bar in
                Capsule()
                    .fill(bar.kind.fillColor(live: bar.live))
                    .frame(width: size.barWidth, height: bar.kind.height(for: size))
            }
        }
        .frame(height: size.plainHeight, alignment: .bottom)

        if plain {
            content
                .frame(maxWidth: size.maxStripWidth, alignment: .bottomTrailing)
                .clipped()
        } else {
            let shape = RoundedRectangle(cornerRadius: size.framedCornerRadius, style: .continuous)
            content
                .padding(.horizontal, Space.sm)
                .padding(.vertical, size.framedVerticalPadding)
                .frame(
                    minWidth: size.framedMinWidth,
                    maxWidth: size.maxStripWidth,
                    minHeight: size.framedHeight,
                    maxHeight: size.framedHeight,
                    alignment: .bottomTrailing
                )
                .background(Color.sunken, in: shape)
                .overlay {
                    shape.strokeBorder(Color.line, lineWidth: 1 / max(displayScale, 1))
                        .allowsHitTesting(false)
                }
                .clipShape(shape)
        }
    }
}
