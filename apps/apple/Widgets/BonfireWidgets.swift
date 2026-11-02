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

// The look, as in the app (docs/architecture.md §5.5): the state colours
// never follow the theme; the ember is the app's mark only. The same
// values as StateTone in the app's Theme.swift.

extension Color {
    init(hex: UInt32) {
        self.init(red: Double((hex >> 16) & 0xFF) / 255, green: Double((hex >> 8) & 0xFF) / 255, blue: Double(hex & 0xFF) / 255)
    }

    init(light: UInt32, dark: UInt32) {
        self.init(uiColor: UIColor { $0.userInterfaceStyle == .dark ? UIColor(Color(hex: dark)) : UIColor(Color(hex: light)) })
    }

    static let ember = Color(light: 0xE8833A, dark: 0xF0954F)
}

extension GlanceKind {
    /// The state's dot.
    var dot: Color {
        switch self {
        case .needsYou: Color(hex: 0xE5484D)
        case .working: Color(hex: 0xF5A524)
        case .unseen: Color(hex: 0x30A46C)
        }
    }

    /// Small text in the state's colour that reads on the page.
    var text: Color {
        switch self {
        case .needsYou: Color(light: 0xC4282E, dark: 0xFF8F92)
        case .working: Color(light: 0x9A5B00, dark: 0xF7C46A)
        case .unseen: Color(light: 0x1C7547, dark: 0x71D69F)
        }
    }
}

/// A state's dot and how many are in it.
struct KindCount: View {
    let kind: GlanceKind
    let count: Int
    var dot: CGFloat = 7

    var body: some View {
        HStack(spacing: 4) {
            Circle().fill(kind.dot).frame(width: dot, height: dot)
            Text("\(count)").monospacedDigit()
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("\(kind.label) \(count)")
    }
}

/// The three counts in a row; a state with none is faint.
struct GlanceCounts: View {
    let glance: Glance

    var body: some View {
        HStack(spacing: 10) {
            ForEach(GlanceKind.allCases, id: \.self) { k in
                KindCount(kind: k, count: glance.count(k)).opacity(glance.count(k) == 0 ? 0.35 : 1)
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
