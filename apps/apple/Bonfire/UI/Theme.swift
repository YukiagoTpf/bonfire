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
}

extension Font {
    /// Code, paths, ids: things you compare or copy.
    static let mono = Font.system(.footnote, design: .monospaced)
}

/// The readable width of a conversation on a wide screen.
let readableWidth: CGFloat = 760
