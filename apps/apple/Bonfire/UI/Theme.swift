import SwiftUI

// The iOS side of the design language (docs/design-system.md 2.6-4.2):
// native SwiftUI navigation, lists, sheets, materials and Dynamic Type,
// aligned with the other platforms on semantic colours, type ladder roles,
// spacing/radii, tray-and-card depth, row anatomy and motion tokens.

extension StateTone {
    /// Maps a session state to its design-system tone (docs/design-system.md 4.2).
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

nonisolated extension Color {
    /// The terminal's page and its default text, dark in either theme.
    static let terminalBackground = Color(hex: 0x1E1E1E)
    static let terminalText = Color(hex: 0xD4D4D4)

    /// Code syntax roles (docs/ui-guidelines.md 3.8, 4.1).
    static let syntaxKeyword = Color(light: 0x7C3F8C, dark: 0xD2A2E8)
    static let syntaxString = Color(light: 0x236B45, dark: 0x85C997)
    static let syntaxNumber = Color(light: 0x995414, dark: 0xE0A96D)
    static let syntaxComment = Color(light: 0x666666, dark: 0x9499A1)
    static let syntaxFunction = Color(light: 0x255799, dark: 0x8AB4F8)
    static let syntaxType = Color(light: 0x1F6870, dark: 0x7EC6CF)
    static let syntaxVariable = Color(light: 0x7D4B2D, dark: 0xD9B096)
    static let syntaxMeta = Color(light: 0x64594A, dark: 0xB8ADA0)
}

// MARK: - Spacing & Radii (design-system 3.6)

/// 4-based spacing scale (docs/design-system.md 3.6): 2, 4, 6, 8, 12, 16, 20, 24, 32.
nonisolated enum Space {
    static let xxs: CGFloat = 2
    static let xs: CGFloat = 4
    static let sm: CGFloat = 6
    static let md: CGFloat = 8
    static let lg: CGFloat = 12
    static let xl: CGFloat = 16
    static let xxl: CGFloat = 20
    static let xxxl: CGFloat = 24
    static let huge: CGFloat = 32

    /// Standard page horizontal inset (design-system 3.6).
    static let pageMargin: CGFloat = xl
    /// Standard tray inner padding around cards (design-system 3.6).
    static let trayPadding: CGFloat = sm
}

/// Corner radii (docs/design-system.md 3.6).
nonisolated enum Radius {
    /// Small pills and tags.
    static let chip: CGFloat = 6
    /// Buttons, input fields, rows.
    static let control: CGFloat = 8
    /// Cards, popovers, code blocks.
    static let card: CGFloat = 12
    /// Dialogs and sheets.
    static let sheet: CGFloat = 16
    /// Chat bubbles.
    static let bubble: CGFloat = 18
    /// Tray outer radius = card radius (12) + tray padding (6) (design-system 3.6).
    static let tray: CGFloat = card + Space.trayPadding
    /// Composer bar.
    static let composer: CGFloat = 22
}

// MARK: - Typography Ladder (design-system 3.1, 3.2)

/// Design-system 3.1 type ladder mapped to iOS Dynamic Type text styles.
/// UI chrome uses only regular (400) and medium (500); semibold (600) is
/// reserved for >= 17pt titles, prose headings, and table headers.
nonisolated enum TypeScale {
    /// 2xs (11/16): badge counts, keycaps.
    static let x2s: Font.TextStyle = .caption2
    /// xs (12/16): timestamps, section labels, quiet metadata.
    static let xs: Font.TextStyle = .caption
    /// sm (13-14/20): buttons, pills, menu items, row subtitles.
    static let sm: Font.TextStyle = .footnote
    /// base (14-15/22-24): body copy, row titles (500), card body.
    static let base: Font.TextStyle = .subheadline
    /// md (15-16/24-26): agent prose, composer text.
    static let md: Font.TextStyle = .body
    /// lg (17/24): page and sheet titles.
    static let lg: Font.TextStyle = .headline
    /// xl (20/28): dialog titles.
    static let xl: Font.TextStyle = .title3
    /// 2xl (24/32): home and project hero titles.
    static let x2l: Font.TextStyle = .title2
}

extension Font {
    /// Code, paths, ids: things you compare or copy (design-system 3.4).
    static let mono = Font.system(.footnote, design: .monospaced)

    // Ladder tokens (design-system 3.1, 3.2).
    static let ds2xs = Font.system(TypeScale.x2s)
    static let ds2xsMedium = Font.system(TypeScale.x2s, weight: .medium)
    static let dsXs = Font.system(TypeScale.xs)
    static let dsXsMedium = Font.system(TypeScale.xs, weight: .medium)
    static let dsSm = Font.system(TypeScale.sm)
    static let dsSmMedium = Font.system(TypeScale.sm, weight: .medium)
    static let dsBase = Font.system(TypeScale.base)
    static let dsBaseMedium = Font.system(TypeScale.base, weight: .medium)
    static let dsMd = Font.system(TypeScale.md)
    static let dsMdMedium = Font.system(TypeScale.md, weight: .medium)
    static let dsLg = Font.system(TypeScale.lg)
    static let dsXl = Font.system(TypeScale.xl)
    static let ds2xl = Font.system(TypeScale.x2l)

    // Semantic aliases used across rows and headers (design-system 3.1, 3.2, 3.5).
    /// List row title: base ladder, weight 500, never changed by state.
    static let rowTitle = dsBaseMedium
    /// List row subtitle: sm ladder, weight 400.
    static let rowSubtitle = dsSm
    /// Row/group metadata (timestamps, counts): xs ladder, tabular numerals.
    static let rowMeta = dsXs.monospacedDigit()
    /// Section header label: xs ladder, weight 500.
    static let sectionLabel = dsXsMedium
    /// Badge numerals: 2xs ladder, weight 500, tabular numerals.
    static let badgeCount = ds2xsMedium.monospacedDigit()
}

// MARK: - Tray & Card Surfaces (design-system 2.7, 3.6, 4.1)

/// Renders a Bonfire card sitting on a tray: `surface` (or `raised`) fill,
/// hairline border (1 / displayScale), 1px top inner highlight, and soft depth shadow.
struct BonfireCardModifier: ViewModifier {
    var cornerRadius: CGFloat = Radius.card
    var raised: Bool = false

    @Environment(\.displayScale) private var displayScale
    @Environment(\.colorScheme) private var colorScheme

    func body(content: Content) -> some View {
        let hairline = 1 / max(displayScale, 1)
        let shape = RoundedRectangle(cornerRadius: cornerRadius, style: .continuous)
        content
            .background(raised ? Color.raised : Color.surface, in: shape)
            .overlay {
                // 1px top inner specular highlight (5% white in dark, 85% white in light; design-system 4.1).
                VStack(spacing: 0) {
                    Color.white
                        .opacity(colorScheme == .dark ? 0.05 : 0.85)
                        .frame(height: hairline)
                    Spacer(minLength: 0)
                }
                .clipShape(shape)
                .allowsHitTesting(false)
            }
            .overlay {
                shape.strokeBorder(Color.line, lineWidth: hairline)
                    .allowsHitTesting(false)
            }
            .shadow(
                color: colorScheme == .dark
                    ? Color.black.opacity(0.48)
                    : Color(hex: 0x11100E, alpha: 0.04),
                radius: colorScheme == .dark ? 4 : 1,
                x: 0,
                y: colorScheme == .dark ? 2 : 1
            )
            .shadow(
                color: colorScheme == .dark
                    ? .clear
                    : Color(hex: 0x11100E, alpha: 0.05),
                radius: colorScheme == .dark ? 0 : 4,
                x: 0,
                y: colorScheme == .dark ? 0 : 3
            )
    }
}

/// Wraps grouped cards inside a rounded tray (design-system 2.7, 3.6).
struct BonfireTrayModifier: ViewModifier {
    var cornerRadius: CGFloat = Radius.tray
    var padding: CGFloat = Space.trayPadding

    @Environment(\.displayScale) private var displayScale

    func body(content: Content) -> some View {
        let shape = RoundedRectangle(cornerRadius: cornerRadius, style: .continuous)
        content
            .padding(padding)
            .background(Color.tray, in: shape)
            .overlay {
                shape.strokeBorder(Color.line, lineWidth: 1 / max(displayScale, 1))
                    .allowsHitTesting(false)
            }
    }
}

/// Renders a sunken well for code blocks or inline input wells (design-system 4.1).
struct BonfireSunkenModifier: ViewModifier {
    var cornerRadius: CGFloat = Radius.control

    @Environment(\.displayScale) private var displayScale

    func body(content: Content) -> some View {
        let shape = RoundedRectangle(cornerRadius: cornerRadius, style: .continuous)
        content
            .background(Color.sunken, in: shape)
            .overlay {
                shape.strokeBorder(Color.line, lineWidth: 1 / max(displayScale, 1))
                    .allowsHitTesting(false)
            }
    }
}

extension View {
    /// Card sitting on a tray (design-system 2.7, 4.1).
    func bonfireCard(cornerRadius: CGFloat = Radius.card, raised: Bool = false) -> some View {
        modifier(BonfireCardModifier(cornerRadius: cornerRadius, raised: raised))
    }

    /// Rounded tray container holding one or more cards (design-system 2.7, 3.6).
    func bonfireTray(cornerRadius: CGFloat = Radius.tray, padding: CGFloat = Space.trayPadding) -> some View {
        modifier(BonfireTrayModifier(cornerRadius: cornerRadius, padding: padding))
    }

    /// Applies the app's tray canvas behind a SwiftUI `List` or scroll view (design-system 4.1).
    func bonfireTrayBackground() -> some View {
        scrollContentBackground(.hidden)
            .background(Color.tray.ignoresSafeArea())
    }

    /// Sunken well surface for code/command/input regions (design-system 4.1).
    func bonfireSunken(cornerRadius: CGFloat = Radius.control) -> some View {
        modifier(BonfireSunkenModifier(cornerRadius: cornerRadius))
    }
}

/// The readable width of a conversation on a wide screen (design-system 7.4).
let readableWidth: CGFloat = 736
