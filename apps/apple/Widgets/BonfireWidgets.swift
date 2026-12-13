import SwiftUI
import WidgetKit

/// The app's widget extension (docs/m4.md): the sessions widgets on the
/// home screen, and the Live Activity on the lock screen and in the Dynamic
/// Island. Both show a glance; neither talks to a hub.
@main
struct BonfireWidgets: WidgetBundle {
    var body: some Widget {
        SessionsWidget()
        GlanceActivityWidget()
    }
}

// The look, as in the app (docs/architecture.md §5.5): the colours come
// from Shared/Palette.swift, the same values as the app's.

extension GlanceKind {
    private var tone: StateTone {
        switch self {
        case .needsYou: .needsYou
        case .working: .working
        case .unseen: .unread
        }
    }

    /// The state's dot.
    var dot: Color { tone.dot }

    /// Small text in the state's colour that reads on the page.
    var text: Color { tone.text }
}

/// A state's dot and how many are in it.
struct KindCount: View {
    let kind: GlanceKind
    let count: Int
    var dot: CGFloat = 7
    /// None in it: the dot grey.
    var faint = false

    var body: some View {
        HStack(spacing: 4) {
            Circle().fill(faint ? AnyShapeStyle(.tertiary) : AnyShapeStyle(kind.dot)).frame(width: dot, height: dot)
            Text("\(count)").monospacedDigit()
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("\(count) 个\(kind.label)")
    }
}

/// The three counts in a row; a state with none is faint, by the text's
/// own levels rather than by fading (docs/ui-guidelines.md 4.5).
struct GlanceCounts: View {
    let glance: Glance

    var body: some View {
        HStack(spacing: 10) {
            ForEach(GlanceKind.allCases, id: \.self) { k in
                let none = glance.count(k) == 0
                KindCount(kind: k, count: glance.count(k), faint: none)
                    .foregroundStyle(none ? .tertiary : .primary)
            }
        }
        .font(.caption.weight(.semibold))
    }
}

/// How long a session has waited or worked (counting), or when it was done.
struct SinceText: View {
    let session: GlanceSession

    var body: some View {
        if let d = session.sinceDate {
            Group {
                if session.kind == .unseen {
                    Text(d, style: .time)
                } else {
                    Text(d, style: .timer)
                }
            }
            .monospacedDigit()
            .multilineTextAlignment(.trailing)
            .frame(maxWidth: 64, alignment: .trailing)
        }
    }
}

/// A session in a glance: its dot, title and time, then where it runs and
/// what it does or waits for.
struct GlanceRow: View {
    let session: GlanceSession

    var body: some View {
        let s = session
        HStack(alignment: .firstTextBaseline, spacing: 8) {
            Circle().fill(s.kind?.dot ?? .secondary).frame(width: 8, height: 8)
                .alignmentGuide(.firstTextBaseline) { $0[VerticalAlignment.center] + 4 }
            VStack(alignment: .leading, spacing: 1) {
                HStack(alignment: .firstTextBaseline, spacing: 4) {
                    Text(s.title).font(.subheadline.weight(s.kind == .working ? .medium : .semibold)).lineLimit(1)
                    Spacer(minLength: 4)
                    SinceText(session: s).font(.caption).foregroundStyle(.secondary)
                }
                HStack(spacing: 4) {
                    if s.kind == .working {
                        Image(systemName: toolSymbolName(s.tool)).imageScale(.small)
                    }
                    Text([s.machine, s.line].filter { !$0.isEmpty }.joined(separator: " · ")).lineLimit(1)
                }
                .font(.caption)
                .foregroundStyle(s.kind == .needsYou ? AnyShapeStyle(GlanceKind.needsYou.text) : AnyShapeStyle(.secondary))
            }
        }
    }
}

/// A row that opens its session.
struct GlanceLink: View {
    let session: GlanceSession

    var body: some View {
        if let u = session.url {
            Link(destination: u) { GlanceRow(session: session) }
        } else {
            GlanceRow(session: session)
        }
    }
}
