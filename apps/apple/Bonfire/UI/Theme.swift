import SwiftUI

// The iOS side of the design language (docs/architecture.md §5.5): the
// system's own colours, type and motion, so dark mode, Dynamic Type and
// Liquid Glass behave as everywhere else on the phone. Bonfire brings only
// the state colours and the ember of its mark.

// nonisolated: SwiftUI resolves colours off the main thread.
nonisolated extension Color {
    /// A colour that follows light and dark.
    init(light: UInt32, dark: UInt32) {
        self.init(uiColor: UIColor { $0.userInterfaceStyle == .dark ? UIColor(hex: dark) : UIColor(hex: light) })
    }

    init(hex: UInt32) { self.init(uiColor: UIColor(hex: hex)) }

    /// The app's mark only.
    static let ember = Color(light: 0xE8833A, dark: 0xF0954F)
    /// What you tap: ink, near-white in dark mode.
    static let ink = Color(uiColor: .label)
}

nonisolated extension UIColor {
    convenience init(hex: UInt32) {
        self.init(red: CGFloat((hex >> 16) & 0xFF) / 255, green: CGFloat((hex >> 8) & 0xFF) / 255,
                  blue: CGFloat(hex & 0xFF) / 255, alpha: 1)
    }
}

/// One state's colours: the dot, small text that reads on the page, a light fill.
struct StateTone {
    let dot: Color
    let text: Color
    let tint: Color

    static let needsYou = StateTone(dot: Color(hex: 0xE5484D), text: Color(light: 0xC4282E, dark: 0xFF8F92), tint: Color(light: 0xFDECEC, dark: 0x3A1B1C))
    static let working = StateTone(dot: Color(hex: 0xF5A524), text: Color(light: 0x9A5B00, dark: 0xF7C46A), tint: Color(light: 0xFEF3DC, dark: 0x3A2C12))
    static let unread = StateTone(dot: Color(hex: 0x30A46C), text: Color(light: 0x1C7547, dark: 0x71D69F), tint: Color(light: 0xE5F5EC, dark: 0x16301F))
    static let idle = StateTone(dot: Color(hex: 0x8B8D98), text: Color(light: 0x5F636B, dark: 0xB2B5BC), tint: Color(light: 0xF0F0F3, dark: 0x26272B))
    static let offline = StateTone(dot: Color(hex: 0xC1C2C9), text: Color(light: 0x80838D, dark: 0x8E9199), tint: Color(light: 0xF2F2F4, dark: 0x232427))

    /// The unified states' colours never follow the theme (docs/architecture.md §6.3).
    static func of(_ s: SessionState) -> StateTone {
        switch s {
        case .needsYou: .needsYou
        case .working: .working
        case .unread: .unread
        case .offline: .offline
        default: .idle
        }
    }
}

extension Font {
    /// Code, paths, ids: things you compare or copy.
    static let mono = Font.system(.footnote, design: .monospaced)
}

/// The readable width of a conversation on a wide screen.
let readableWidth: CGFloat = 760
