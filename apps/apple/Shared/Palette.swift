import SwiftUI
import UIKit

// Bonfire's colours (docs/architecture.md §5.5, docs/ui-guidelines.md 4.1),
// shared by the app and its extensions so the widgets show the same values:
// the states', which never follow the theme; a few tokens for what is not
// a state; the ember of the mark. Everything else is the system's.

nonisolated extension Color {
    /// A colour that follows light and dark.
    init(light: UInt32, dark: UInt32) {
        self.init(uiColor: UIColor { $0.userInterfaceStyle == .dark ? UIColor(hex: dark) : UIColor(hex: light) })
    }

    init(hex: UInt32) { self.init(uiColor: UIColor(hex: hex)) }

    /// The app's mark only, never a warning.
    static let ember = Color(light: 0xE8833A, dark: 0xF0954F)
    /// What you tap: ink, near-white in dark mode.
    static let ink = Color(uiColor: .label)

    /// Errors' icons and words, destructive buttons.
    static let danger = Color(light: 0xD1242F, dark: 0xFF7B72)
    /// Warnings' icons and words, "旧版", permission modes that let
    /// everything through.
    static let warning = Color(light: 0x9A6700, dark: 0xD29922)
    /// A diff's added lines.
    static let diffAdded = Color(light: 0x1A7F37, dark: 0x3FB950)
    /// A diff's removed lines.
    static let diffRemoved = Color(light: 0xCF222E, dark: 0xF85149)
    /// A chat's bubbles (the Fire Keeper's page): yours, and the agent's.
    /// Neither the ember nor a state's colour (ui-guidelines 4.1, 4.3).
    static let bubbleOut = Color(light: 0xE6E8EE, dark: 0x34363D)
    static let bubbleIn = Color(light: 0xF3F3F5, dark: 0x222326)
}

nonisolated extension UIColor {
    convenience init(hex: UInt32) {
        self.init(red: CGFloat((hex >> 16) & 0xFF) / 255, green: CGFloat((hex >> 8) & 0xFF) / 255,
                  blue: CGFloat(hex & 0xFF) / 255, alpha: 1)
    }
}

/// One state's colours: the dot, small text that reads on the page, a light fill.
nonisolated struct StateTone: Sendable {
    let dot: Color
    let text: Color
    let tint: Color

    static let needsYou = StateTone(dot: Color(hex: 0xE5484D), text: Color(light: 0xC4282E, dark: 0xFF8F92), tint: Color(light: 0xFDECEC, dark: 0x3A1B1C))
    static let working = StateTone(dot: Color(hex: 0xF5A524), text: Color(light: 0x9A5B00, dark: 0xF7C46A), tint: Color(light: 0xFEF3DC, dark: 0x3A2C12))
    static let unread = StateTone(dot: Color(hex: 0x30A46C), text: Color(light: 0x1C7547, dark: 0x71D69F), tint: Color(light: 0xE5F5EC, dark: 0x16301F))
    /// IA-1 done-unseen state: ink (primary), not green (ui-guidelines 4.3, layout.md 12.1).
    static let unseen = StateTone(dot: .ink, text: .primary, tint: Color(light: 0xF0F0F3, dark: 0x26272B))
    /// Online machine / ready check (green, distinct from unseen ink).
    static let online = StateTone(dot: Color(hex: 0x30A46C), text: Color(light: 0x1C7547, dark: 0x71D69F), tint: Color(light: 0xE5F5EC, dark: 0x16301F))
    static let idle = StateTone(dot: Color(hex: 0x8B8D98), text: Color(light: 0x5F636B, dark: 0xB2B5BC), tint: Color(light: 0xF0F0F3, dark: 0x26272B))
    static let offline = StateTone(dot: Color(hex: 0xC1C2C9), text: Color(light: 0x80838D, dark: 0x8E9199), tint: Color(light: 0xF2F2F4, dark: 0x232427))

    /// Under white numbers ("需要你 3"): the dot's red is too light for them
    /// (docs/ui-guidelines.md 4.4).
    static let needsYouBadge = Color(hex: 0xC4282E)
}

/// How full a meter is (context, quotas): quiet below 80%, a warning from
/// 80%, danger from 95% (docs/ui-guidelines.md 4.1).
nonisolated enum MeterLevel: Equatable, Sendable {
    case normal, warning, danger

    /// From a share, 0...1.
    init(fraction: Double) {
        self = fraction >= 0.95 ? .danger : fraction >= 0.8 ? .warning : .normal
    }

    /// From a percentage, 0...100.
    init(percent: Double) { self.init(fraction: percent / 100) }

    var color: Color {
        switch self {
        case .normal: .secondary
        case .warning: .warning
        case .danger: .danger
        }
    }
}
