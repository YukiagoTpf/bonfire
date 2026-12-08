import Foundation

typealias HeadlessMove = Bonfire_V1_HeadlessMove
typealias HeadlessMovePhase = Bonfire_V1_HeadlessMovePhase
typealias HeadlessMoveMethod = Bonfire_V1_HeadlessMoveMethod

/// Step progress shown on active headless-move phases (RESUME has 3 steps, HANDOFF 4).
struct HeadlessMoveStepProgress: Equatable {
    let current: Int
    let total: Int

    var label: String { "\(current)/\(total)" }
}

/// Actions offered inside the session header's headless-move notice slot.
enum HeadlessMoveNoticeAction: Hashable {
    case openConfirm
    case interrupt
    case cancel
    case retry
    case openReplacement(key: String)

    var label: String {
        switch self {
        case .openConfirm: "切到无头"
        case .interrupt: "中断后切换"
        case .cancel: "取消"
        case .retry: "再试"
        case .openReplacement: "已切到无头"
        }
    }
}

/// Presentation model for the quiet notice line right under the session header
/// (docs/protocol.md §5.11).
struct HeadlessMoveNoticeSpec: Equatable {
    enum Kind: Equatable {
        case offer
        case progress(HeadlessMovePhase, HeadlessMoveStepProgress)
        case succeeded(replacementKey: String)
        case unknown
        case failed(detail: String?, canRetry: Bool)
    }

    let kind: Kind
    let headline: String
    let actions: [HeadlessMoveNoticeAction]
}

/// Buttons in the headless-move confirmation sheet.
enum HeadlessMoveConfirmButton: Hashable {
    case moveNow
    case waitAndMove
    case interruptAndMove
    case cancel

    var label: String {
        switch self {
        case .moveNow: "切到无头"
        case .waitAndMove: "等这一轮结束再切"
        case .interruptAndMove: "中断后切换"
        case .cancel: "取消"
        }
    }

    var isPrimary: Bool {
        self == .moveNow || self == .waitAndMove
    }

    var sendsInterrupt: Bool {
        self == .interruptAndMove
    }
}

/// Copy and button specification for the headless-move confirmation sheet.
struct HeadlessMoveConfirmSpec: Equatable {
    let title: String
    let lead: String
    let steps: String
    let smallPrint: String?
    let commonNote: String
    let buttons: [HeadlessMoveConfirmButton]

    static func build(offerMethod: HeadlessMoveMethod, busy: Bool) -> HeadlessMoveConfirmSpec {
        let isHandoff = offerMethod == .handoff
        let lead = isHandoff
            ? "它先在工作目录写 handoff.md，再在无头里开一个新会话读它接着做。"
            : "在无头运行时里接着同一段对话，上下文都在。"
        let steps = isHandoff
            ? "等这一轮结束 → 写交接 → 结束旧的 → 启动新的"
            : "等这一轮结束 → 结束终端里的会话 → 在无头里接着"
        let smallPrint = isHandoff ? nil : "接不上时改成先写交接。"
        let buttons: [HeadlessMoveConfirmButton] = busy
            ? [.waitAndMove, .interruptAndMove, .cancel]
            : [.moveNow, .cancel]
        return HeadlessMoveConfirmSpec(
            title: "切到无头",
            lead: lead,
            steps: steps,
            smallPrint: smallPrint,
            commonNote: "终端里的窗格会关掉；项目、角色、队伍和名字都保留。没切成时旧会话照旧在跑。",
            buttons: buttons
        )
    }
}

/// Pure rules and copy mapping for moving a terminal session to the headless runtime
/// (docs/protocol.md §5.11).
enum HeadlessMoveRules {
    static let capability = "headless_move"

    /// Only owner devices connected to a hub announcing `headless_move` may initiate or steer a move.
    static func canMoveHeadless(isOnline: Bool, role: String, capabilities: [String]) -> Bool {
        isOnline && role == "owner" && capabilities.contains(capability)
    }

    /// True when the session is currently at work (host working/blocked, session working, or a turn running).
    static func isSessionBusy(_ session: SessionSummary, turns: [Turn] = []) -> Bool {
        if session.hostStatus == .working || session.hostStatus == .blocked {
            return true
        }
        if session.state == .working {
            return true
        }
        return turns.contains { $0.state == .running }
    }

    /// Every session with an offer (including solo sessions) gets 「切到无头」 in its header menu,
    /// gated on owner + hub `headless_move` capability.
    static func canShowMenuItem(for session: SessionSummary?, canMoveHeadless: Bool) -> Bool {
        guard canMoveHeadless, let session, session.hasHeadlessMove else { return false }
        let move = session.headlessMove
        guard !move.targetEnvID.isEmpty else { return false }
        switch move.phase {
        case .unspecified, .failed:
            return true
        default:
            return false
        }
    }

    /// Key of the original terminal session shown on the new headless session's timeline top line.
    static func movedFromKey(for session: SessionSummary?) -> String? {
        guard let session, session.hasHeadlessMove else { return nil }
        let move = session.headlessMove
        guard move.hasMovedFrom, !move.movedFrom.sessionID.isEmpty else { return nil }
        return move.movedFrom.key
    }

    /// Key of the replacement headless session on an old session that has moved.
    static func replacementKey(for session: SessionSummary?) -> String? {
        guard let session, session.hasHeadlessMove else { return nil }
        let move = session.headlessMove
        guard move.hasReplacement, !move.replacement.sessionID.isEmpty else { return nil }
        return move.replacement.key
    }

    /// Translates `HeadlessMove.problem` into user-facing Chinese text.
    static func failureReason(_ problem: String) -> String {
        switch problem {
        case "old_busy": "这一轮 5 分钟还没结束"
        case "target_unavailable": "无头环境接不了"
        case "handoff_failed": "它没写好交接"
        case "end_failed", "end_unconfirmed": "没能结束终端里的会话"
        case "start_failed": "无头会话没起来"
        case "hub_restarted": "Firelink 重启了"
        case "old_changed": "会话自己结束了"
        default: "出错了"
        }
    }

    /// Second clause for `FAILED` based on whether the terminal session is still running.
    static func failureOldSessionClause(oldRunning: Bool) -> String {
        oldRunning ? "旧会话照旧在跑" : "旧会话已结束，可以恢复"
    }

    /// Builds the step indicator `(current, total)` for an active move phase.
    static func stepProgress(phase: HeadlessMovePhase, method: HeadlessMoveMethod, offerMethod: HeadlessMoveMethod) -> HeadlessMoveStepProgress? {
        let effective: HeadlessMoveMethod = if phase == .handoff {
            .handoff
        } else if method != .unspecified {
            method
        } else {
            offerMethod
        }
        let isHandoff = effective == .handoff
        let total = isHandoff ? 4 : 3
        switch phase {
        case .waiting:
            return HeadlessMoveStepProgress(current: 1, total: total)
        case .handoff:
            return HeadlessMoveStepProgress(current: 2, total: 4)
        case .ending:
            return HeadlessMoveStepProgress(current: isHandoff ? 3 : 2, total: total)
        case .starting:
            return HeadlessMoveStepProgress(current: isHandoff ? 4 : 3, total: total)
        default:
            return nil
        }
    }

    /// Builds the notice shown in the session header slot, or `nil` when nothing should show.
    static func notice(for session: SessionSummary?, canMoveHeadless: Bool) -> HeadlessMoveNoticeSpec? {
        guard let session, session.hasHeadlessMove else { return nil }
        let move = session.headlessMove
        let repKey = replacementKey(for: session)

        switch move.phase {
        case .waiting:
            let steps = stepProgress(phase: .waiting, method: move.method, offerMethod: move.offerMethod)
                ?? HeadlessMoveStepProgress(current: 1, total: 3)
            var actions: [HeadlessMoveNoticeAction] = []
            if canMoveHeadless {
                if !move.interrupt { actions.append(.interrupt) }
                actions.append(.cancel)
            }
            return HeadlessMoveNoticeSpec(
                kind: .progress(.waiting, steps),
                headline: "切到无头 · 等这一轮结束…",
                actions: actions
            )

        case .handoff:
            let steps = stepProgress(phase: .handoff, method: move.method, offerMethod: move.offerMethod)
                ?? HeadlessMoveStepProgress(current: 2, total: 4)
            return HeadlessMoveNoticeSpec(
                kind: .progress(.handoff, steps),
                headline: "切到无头 · 写交接…",
                actions: []
            )

        case .ending:
            let steps = stepProgress(phase: .ending, method: move.method, offerMethod: move.offerMethod)
                ?? HeadlessMoveStepProgress(current: 2, total: 3)
            return HeadlessMoveNoticeSpec(
                kind: .progress(.ending, steps),
                headline: "切到无头 · 结束旧的…",
                actions: []
            )

        case .starting:
            let steps = stepProgress(phase: .starting, method: move.method, offerMethod: move.offerMethod)
                ?? HeadlessMoveStepProgress(current: 3, total: 3)
            return HeadlessMoveNoticeSpec(
                kind: .progress(.starting, steps),
                headline: "切到无头 · 启动新的…",
                actions: []
            )

        case .succeeded:
            guard let repKey else { return nil }
            return HeadlessMoveNoticeSpec(
                kind: .succeeded(replacementKey: repKey),
                headline: "已切到无头",
                actions: [.openReplacement(key: repKey)]
            )

        case .unknown:
            return HeadlessMoveNoticeSpec(
                kind: .unknown,
                headline: "切到无头 · 结果不明，在等电脑报上来",
                actions: []
            )

        case .failed:
            let reason = failureReason(move.problem)
            let clause = failureOldSessionClause(oldRunning: move.oldRunning)
            let trimmedDetail = move.detail.trimmingCharacters(in: .whitespacesAndNewlines)
            let detail = trimmedDetail.isEmpty ? nil : trimmedDetail
            let canRetry = canMoveHeadless && !move.targetEnvID.isEmpty
            return HeadlessMoveNoticeSpec(
                kind: .failed(detail: detail, canRetry: canRetry),
                headline: "没切成：\(reason)。\(clause)",
                actions: canRetry ? [.retry] : []
            )

        case .unspecified, .UNRECOGNIZED:
            // If a replacement is set even without an active phase, still show 「已切到无头 ›」.
            if let repKey {
                return HeadlessMoveNoticeSpec(
                    kind: .succeeded(replacementKey: repKey),
                    headline: "已切到无头",
                    actions: [.openReplacement(key: repKey)]
                )
            }
            // Quiet offer notice is shown only on Keeper and Leader sessions (solo uses the header menu).
            // `handoff_unconfirmed` never shows alone.
            guard canMoveHeadless,
                  !move.targetEnvID.isEmpty,
                  session.role == .keeper || session.role == .leader
            else { return nil }
            return HeadlessMoveNoticeSpec(
                kind: .offer,
                headline: "这个会话在终端里跑，切到无头更稳",
                actions: [.openConfirm]
            )
        }
    }

    /// True only when the currently open session transitions to `.succeeded` while on screen.
    /// Opening an already-moved session (`previous == nil` or `previous == .succeeded`) does not jump.
    static func shouldAutoJump(
        from previous: HeadlessMovePhase?,
        to current: HeadlessMovePhase?,
        replacementKey: String?,
        currentKey: String
    ) -> Bool {
        guard let previous, previous != .succeeded, current == .succeeded else { return false }
        guard let replacementKey, !replacementKey.isEmpty, replacementKey != currentKey else { return false }
        return true
    }

    /// Builds the `MoveToHeadless` request envelope (field 807).
    nonisolated static func requestEnvelope(_ ref: SessionRef, interrupt: Bool = false, cancel: Bool = false) -> Envelope {
        Envelope.with {
            $0.moveToHeadless = .with {
                $0.session = ref
                $0.interrupt = interrupt
                $0.cancel = cancel
            }
        }
    }

    /// Formats an error returned by the hub for `MoveToHeadless`.
    static func requestErrorMessage(_ error: Error, cancel: Bool) -> String {
        if let e = error as? HubError {
            if !e.message.isEmpty { return e.message }
            switch e.code {
            case "disconnected": return "没连上 Firelink"
            case "env_offline": return "那台电脑离线了"
            case "forbidden": return "只有 owner 设备能切到无头"
            case "unsupported": return "Firelink 暂不支持切到无头"
            case "conflict": return cancel ? "已经进入下一步，不能取消了" : "正在切到无头"
            case "invalid": return "当前会话不能切到无头"
            default: return plainReason(e) ?? e.code
            }
        }
        return plainReason(error) ?? "请求没发出去，再试一次"
    }
}
