import Foundation

/// Pure composer action & filament rules (docs/design-system.md 5.3, 6, 7.2; ui-guidelines 1.6, 8.13).
enum ComposerPrimaryAction: Equatable {
    case send
    case stop
}

/// How a message sent while the agent is working should be delivered (docs/ui-guidelines.md 8.13).
enum ComposerBusyMode: String, CaseIterable, Equatable, Identifiable {
    case afterTurn = "after_turn"
    case steer = "steer"

    var id: String { rawValue }

    var title: String {
        switch self {
        case .afterTurn: "等这轮结束"
        case .steer: "立即发送"
        }
    }

    var subtitle: String {
        switch self {
        case .afterTurn: "这一轮做完再按顺序发"
        case .steer: "插进正在做的这一轮"
        }
    }

    var placeholder: String {
        switch self {
        case .afterTurn: "等这轮结束再发"
        case .steer: "立即发送"
        }
    }

    static func defaultMode(for session: SessionSummary?) -> ComposerBusyMode {
        session?.busyDefault == "steer" ? .steer : .afterTurn
    }

    /// Whether the session's agent supports switching between `after_turn` and `steer` (ui-guidelines 8.13).
    static func supportsBoth(session: SessionSummary?, fleet: Fleet) -> Bool {
        guard let s = session else { return false }
        let env = fleet.env(of: s)
        let info = env?.agents.first { $0.kind == s.agent }
        if let info, info.hasCaps {
            return info.caps.steer && info.caps.queueAfterTurn
        }
        // Fallback when daemon doesn't send detailed AgentCapabilities:
        // Claude supports both queueing and mid-turn steering when queue.send_now is available.
        let actions = fleet.actions(s)
        return actions.contains("queue.send_now") || s.busyDefault == "steer"
    }
}

enum SessionComposerRules {
    /// Primary circular button is `.stop` ONLY when working with interrupt capability and an empty field/attachments.
    static func primaryAction(
        working: Bool,
        canInterrupt: Bool,
        hasText: Bool,
        hasAttachments: Bool
    ) -> ComposerPrimaryAction {
        if working && canInterrupt && !hasText && !hasAttachments {
            return .stop
        }
        return .send
    }

    /// Quiet secondary ghost stop button appears when working with interrupt capability and the user has drafted text/files.
    static func showsSecondaryStop(
        working: Bool,
        canInterrupt: Bool,
        hasText: Bool,
        hasAttachments: Bool
    ) -> Bool {
        working && canInterrupt && (hasText || hasAttachments)
    }

    /// Top-edge hearth filament state: red steady when needing user, ember breathing while working, hidden when idle.
    static func filamentState(working: Bool, needsUser: Bool) -> HearthFilament.State {
        if needsUser { return .needs }
        if working { return .working }
        return .idle
    }
}
