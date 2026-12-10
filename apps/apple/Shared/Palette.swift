import SwiftUI
import UIKit

// Bonfire's design tokens (docs/design-system.md 3.3, 4.1, 4.2; docs/ui-guidelines.md 4.1),
// shared by the app and its extensions so widgets show the same values:
// warm stone / obsidian tray + card surfaces, five text tiers, translucent lines,
// semantic ink, ember (= working), needs, danger, and state tones.

nonisolated extension Color {
    /// A colour that follows light and dark.
    init(light: UInt32, dark: UInt32) {
        self.init(uiColor: UIColor { $0.userInterfaceStyle == .dark ? UIColor(hex: dark) : UIColor(hex: light) })
    }

    /// A translucent colour that follows light and dark.
    init(light: UInt32, lightAlpha: CGFloat, dark: UInt32, darkAlpha: CGFloat) {
        self.init(uiColor: UIColor {
            $0.userInterfaceStyle == .dark
                ? UIColor(hex: dark, alpha: darkAlpha)
                : UIColor(hex: light, alpha: lightAlpha)
        })
    }

    init(hex: UInt32, alpha: CGFloat = 1) {
        self.init(uiColor: UIColor(hex: hex, alpha: alpha))
    }

    // MARK: - Surfaces (design-system 4.1)

    /// App tray canvas: warm stone in light, warm obsidian in dark.
    static let tray = Color(light: 0xF1F0EC, dark: 0x0D0D0C)
    /// Flat background area inside the tray.
    static let bg = Color(light: 0xF6F5F2, dark: 0x121211)
    /// Elevated card surface sitting inside the tray.
    static let surface = Color(light: 0xFFFFFF, dark: 0x1A1918)
    /// Raised floating surface (popovers, menus, floating cards).
    static let raised = Color(light: 0xFFFFFF, dark: 0x22211F)
    /// Sunken well (code blocks, input wells).
    static let sunken = Color(light: 0xEFECE6, dark: 0x100F0E)

    // MARK: - Text tiers (design-system 3.3, 4.1)

    /// Primary text (tier 1).
    static let textPrimary = Color(light: 0x171615, dark: 0xF3F2EE)
    /// Secondary text (tier 2).
    static let textSecondary = Color(light: 0x5C5A55, dark: 0xA6A39B)
    /// Tertiary / quiet text (tier 3).
    static let textTertiary = Color(light: 0x78756E, dark: 0x7A7770)
    /// Placeholder text (tier 4; distinct from tertiary, never reused for body).
    static let textPlaceholder = Color(light: 0x939088, dark: 0x63605A)
    /// Disabled text (tier 5).
    static let textDisabled = Color(light: 0xABA8A1, dark: 0x504E49)

    // MARK: - Lines and interaction fills (design-system 4.1)

    /// Hairline border (8.5% ink in light, 8% white in dark).
    static let line = Color(light: 0x171615, lightAlpha: 0.085, dark: 0xFFFDF8, darkAlpha: 0.08)
    /// Input border (12% ink in light, 12% white in dark).
    static let lineInput = Color(light: 0x171615, lightAlpha: 0.12, dark: 0xFFFDF8, darkAlpha: 0.12)
    /// Strong border (18% ink in light, 18% white in dark).
    static let lineStrong = Color(light: 0x171615, lightAlpha: 0.18, dark: 0xFFFDF8, darkAlpha: 0.18)

    /// Hover overlay fill (4.5% ink in light, 5.5% white in dark).
    static let surfaceHover = Color(light: 0x171615, lightAlpha: 0.045, dark: 0xFFFDF8, darkAlpha: 0.055)
    /// Selected overlay fill (8% ink in light, 9.5% white in dark).
    static let surfaceSelected = Color(light: 0x171615, lightAlpha: 0.08, dark: 0xFFFDF8, darkAlpha: 0.095)

    // MARK: - Semantic & state colours (design-system 4.1, 4.2)

    /// What you tap: primary solid button fill and ink dot (#171615 / #F3F2EE).
    static let ink = Color(light: 0x171615, dark: 0xF3F2EE)
    /// Foreground text/glyph placed on top of `ink`.
    static let onInk = Color(light: 0xFFFFFF, dark: 0x171615)

    /// Ember: brand mark and "working" state (#D97028 / #F0924B).
    static let ember = Color(light: 0xD97028, dark: 0xF0924B)
    /// Needs-you ring and mark (#E5484D).
    static let needs = Color(light: 0xE5484D, dark: 0xE5484D)
    /// Deep red badge fill under white numerals (#C4282E, >= 4.5:1 contrast).
    static let needsBadge = Color(hex: 0xC4282E)
    /// Errors' icons and words, destructive buttons (#D1242F / #FF6B63).
    static let danger = Color(light: 0xD1242F, dark: 0xFF6B63)
    /// Warnings' icons and words, "旧版", wide permission modes.
    static let warning = Color(light: 0x9A6700, dark: 0xD29922)

    /// A diff's added lines.
    static let diffAdded = Color(light: 0x1A7F37, dark: 0x3FB950)
    /// A diff's removed lines.
    static let diffRemoved = Color(light: 0xCF222E, dark: 0xFF6B63)

    /// Chat bubbles (Fire Keeper page): warm neutral stone, no blue tint (design-system 4.1).
    static let bubbleOut = Color(light: 0xEFECE6, dark: 0x272623)
    static let bubbleIn = Color(light: 0xFFFFFF, dark: 0x1A1918)
}

nonisolated extension UIColor {
    convenience init(hex: UInt32, alpha: CGFloat = 1) {
        self.init(
            red: CGFloat((hex >> 16) & 0xFF) / 255,
            green: CGFloat((hex >> 8) & 0xFF) / 255,
            blue: CGFloat(hex & 0xFF) / 255,
            alpha: alpha
        )
    }
}

/// One state's colours: the dot/mark, readable small text, and a subtle tint fill
/// (docs/design-system.md 4.1, 4.2).
nonisolated struct StateTone: Sendable {
    let dot: Color
    let text: Color
    let tint: Color

    /// Needs user attention: red ring (#E5484D).
    static let needsYou = StateTone(
        dot: .needs,
        text: Color(light: 0xC4282E, dark: 0xFF8F92),
        tint: Color(light: 0xFDECEC, dark: 0x3A1B1C)
    )
    /// Working: ember dot (#D97028 / #F0924B).
    static let working = StateTone(
        dot: .ember,
        text: Color(light: 0xA85116, dark: 0xF0924B),
        tint: Color(light: 0xD97028, lightAlpha: 0.11, dark: 0xF0924B, darkAlpha: 0.15)
    )
    /// New result / unread: ink solid dot (design-system 4.2).
    static let unread = StateTone(dot: .ink, text: .textPrimary, tint: .sunken)
    /// Done-unseen state: ink solid dot (design-system 4.2, ui-guidelines 4.3).
    static let unseen = StateTone(dot: .ink, text: .textPrimary, tint: .sunken)
    /// Online computer: ink solid dot (design-system 4.2).
    static let online = StateTone(dot: .ink, text: .textPrimary, tint: .sunken)
    /// Idle: quiet neutral grey matching text tiers (never drawn as a mark on active lists).
    static let idle = StateTone(dot: .textTertiary, text: .textSecondary, tint: .sunken)
    /// Offline: muted neutral ring and weak text tier (design-system 4.2).
    static let offline = StateTone(dot: .textPlaceholder, text: .textTertiary, tint: .sunken)
    /// Ready / verified checkmarks outside session states.
    static let ready = StateTone(
        dot: .diffAdded,
        text: Color(light: 0x1A7F37, dark: 0x3FB950),
        tint: Color(light: 0xE6F6EA, dark: 0x16291E)
    )

    /// Under white numbers ("需要你 3"): deeper red for >= 4.5:1 contrast
    /// (docs/design-system.md 4.1, docs/ui-guidelines.md 4.4).
    static let needsYouBadge = Color.needsBadge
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
        case .normal: .textSecondary
        case .warning: .warning
        case .danger: .danger
        }
    }
}
