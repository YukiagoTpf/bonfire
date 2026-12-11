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

    static func defaultMode(for session: SessionSummary?, fleet: Fleet? = nil) -> ComposerBusyMode {
        if let fleet, !supportsSteer(session: session, fleet: fleet) {
            return .afterTurn
        }
        return session?.busyDefault == "steer" ? .steer : .afterTurn
    }

    /// Whether the session's agent explicitly advertises `steer` in `AgentCaps`.
    /// Matches web `mapping.ts` (herdr sessions report no AgentCaps, so `steer == false`;
    /// herdr keeps its per-item 「立即发送」 context menu on queued messages).
    static func supportsSteer(session: SessionSummary?, fleet: Fleet) -> Bool {
        guard let s = session else { return false }
        let env = fleet.env(of: s)
        guard let info = env?.agents.first(where: { $0.kind == s.agent }), info.hasCaps else {
            return false
        }
        return info.caps.steer
    }

    /// Whether the session's agent supports switching between `after_turn` and `steer` (ui-guidelines 8.13).
    static func supportsBoth(session: SessionSummary?, fleet: Fleet) -> Bool {
        guard let s = session else { return false }
        let env = fleet.env(of: s)
        guard let info = env?.agents.first(where: { $0.kind == s.agent }), info.hasCaps else {
            return false
        }
        return info.caps.steer && info.caps.queueAfterTurn
    }
}

/// Bottom bar surface shown at the foot of a session page (F14 paneUnverified + read-only worker + composer).
enum SessionBottomBarKind: Equatable {
    case paneUnverifiedWarning
    case readOnlyWorker
    case composer
}

enum SessionComposerRules {
    /// F14 warning shown instead of the composer / read-only bar when pane ownership is unverified.
    static let paneUnverifiedWarning = "暂时无法确认窗格。修改 thread-id 设置后，请重启已打开的 Codex。"

    static func isPaneUnverified(_ session: SessionSummary?) -> Bool {
        session?.hostStatus == .paneUnverified
    }

    static func bottomBarKind(session: SessionSummary?, isReadOnlyWorker: Bool) -> SessionBottomBarKind {
        if isPaneUnverified(session) { return .paneUnverifiedWarning }
        if isReadOnlyWorker { return .readOnlyWorker }
        return .composer
    }

    static func canShowComposer(session: SessionSummary?, isReadOnlyWorker: Bool) -> Bool {
        bottomBarKind(session: session, isReadOnlyWorker: isReadOnlyWorker) == .composer
    }

    /// Card dock remains visible even when the session's own pane is unverified (N2):
    /// a Leader whose pane cannot be verified still receives Worker escalations and worktree asks.
    static func canShowCardDock(session: SessionSummary?) -> Bool {
        session != nil
    }

    /// Running-only toolbar actions (terminal, focus, end/stopTeam) are suppressed when pane ownership is unverified.
    static func isRunningForToolbar(_ session: SessionSummary?) -> Bool {
        !isPaneUnverified(session) && session?.hostStatus != .notRunning
    }

    static func canOpenTerminal(session: SessionSummary?, caps: EnvCaps) -> Bool {
        isRunningForToolbar(session) && caps.terminal
    }

    static func canRetry(
        session: SessionSummary?,
        caps: EnvCaps,
        state: SessionState,
        canWrite: Bool
    ) -> Bool {
        isRunningForToolbar(session) && caps.send && state != .working && canWrite
    }

    static func canRewind(
        session: SessionSummary?,
        actions: Set<String>,
        state: SessionState,
        canWrite: Bool
    ) -> Bool {
        isRunningForToolbar(session) && actions.contains("rewind") && state != .working && canWrite
    }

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
