import SwiftUI

// The design language (docs/architecture.md §5.5): warm greys, white cards on
// a grey page, ink for what you tap, ember only on the app's own mark. Colour
// for states stays with the states.

// nonisolated: SwiftUI resolves colours off the main thread.
nonisolated extension Color {
    /// A colour that follows light and dark.
    init(light: UInt32, dark: UInt32) {
        self.init(uiColor: UIColor { $0.userInterfaceStyle == .dark ? UIColor(hex: dark) : UIColor(hex: light) })
    }

    init(hex: UInt32) { self.init(uiColor: UIColor(hex: hex)) }
}

nonisolated extension UIColor {
    convenience init(hex: UInt32) {
        self.init(red: CGFloat((hex >> 16) & 0xFF) / 255, green: CGFloat((hex >> 8) & 0xFF) / 255,
                  blue: CGFloat(hex & 0xFF) / 255, alpha: 1)
    }
}

/// The app's colours.
enum Palette {
    /// The page behind cards.
    static let page = Color(light: 0xF3F1EE, dark: 0x0F0D0C)
    /// Cards and sheets.
    static let card = Color(light: 0xFFFFFF, dark: 0x1B1817)
    /// Wells: input fields, grouped option boxes.
    static let well = Color(light: 0xF0EDE9, dark: 0x242120)
    /// Chips and quiet buttons.
    static let chip = Color(light: 0xEAE6E1, dark: 0x2B2725)
    /// A pressed or selected row.
    static let pressed = Color(light: 0xE7E2DC, dark: 0x2E2A28)
    static let separator = Color(light: 0xE6E1DB, dark: 0x2C2826)
    static let text = Color(light: 0x1C1917, dark: 0xF4F1EE)
    static let textSecondary = Color(light: 0x6F6863, dark: 0xA8A19B)
    static let textTertiary = Color(light: 0xA29B95, dark: 0x746D68)
    /// What you tap: buttons, the send key.
    static let ink = Color(light: 0x1C1917, dark: 0xF4F1EE)
    static let onInk = Color(light: 0xFFFFFF, dark: 0x151210)
    /// Your own messages.
    static let bubble = Color(light: 0xEDE6DE, dark: 0x2C2622)
    /// The app's mark only.
    static let ember = Color(light: 0xE8833A, dark: 0xF0954F)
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

    /// The unified states' colours never follow the accent (docs/architecture.md §6.3).
    static func of(_ s: Bonfire_V1_SessionState) -> StateTone {
        switch s {
        case .needsYou: .needsYou
        case .working: .working
        case .unread: .unread
        case .offline: .offline
        default: .idle
        }
    }
}

/// A 4 pt grid.
enum Space {
    static let xxs: CGFloat = 2
    static let xs: CGFloat = 4
    static let s: CGFloat = 6
    static let m: CGFloat = 8
    static let l: CGFloat = 12
    static let xl: CGFloat = 16
    static let xxl: CGFloat = 24
    static let xxxl: CGFloat = 32
}

/// Five corner sizes, from small tags to panels.
enum Radius {
    static let badge: CGFloat = 6
    static let control: CGFloat = 10
    static let card: CGFloat = 14
    static let bubble: CGFloat = 20
    static let panel: CGFloat = 22
}

/// Motion: state changes snap, layout changes glide. Only the "needs you"
/// dot moves on its own.
enum Motion {
    static let snappy = Animation.snappy(duration: 0.25)
    static let smooth = Animation.smooth(duration: 0.3)
}

/// The type scale: hierarchy from weight and grey more than size.
extension Font {
    static let display = Font.system(size: 30, weight: .bold)
    static let heading = Font.system(size: 17, weight: .semibold)
    static let rowTitle = Font.system(size: 16, weight: .semibold)
    static let bodyText = Font.system(size: 16)
    static let secondary = Font.system(size: 15)
    static let caption = Font.system(size: 13)
    static let sectionHeader = Font.system(size: 13, weight: .semibold)
    static let label = Font.system(size: 12)
    /// Code, paths, ids: things you compare or copy.
    static let mono = Font.system(size: 13, design: .monospaced)
}
