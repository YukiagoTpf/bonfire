import SwiftUI

// The iOS side of the design language (docs/architecture.md §5.5): the
// system's own colours, type and motion, so dark mode, Dynamic Type and
// Liquid Glass behave as everywhere else on the phone. Bonfire brings only
// the state colours, a few tokens and the ember of its mark
// (Shared/Palette.swift).

extension StateTone {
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

extension Font {
    /// Code, paths, ids: things you compare or copy.
    static let mono = Font.system(.footnote, design: .monospaced)
}

/// The readable width of a conversation on a wide screen.
let readableWidth: CGFloat = 760
