import Foundation
import Observation

// Command-failure cards shown in the card zone above the composer
// (docs/design-system.md 4.3, 6; shared vectors in testdata/agent-ui/error-card.json).
// Pure 1-to-1 mirror of `apps/web/src/model/errorCard.ts`.

struct CommandErrorToolCallInput: Equatable {
    let id: String
    let kind: String
    let summary: String
    var output: String? = nil
    var failed: Bool = false
    var running: Bool = false
}

struct CommandErrorTurnInput: Equatable {
    let id: String
    let state: String
    let calls: [CommandErrorToolCallInput]
}

struct CommandErrorSessionInput: Equatable {
    let id: String
    let title: String
    let role: String
    var parentId: String? = nil
    let attention: String
    let updatedAt: Int64
    var working: Bool = false
    var ended: Bool = false
    var finished: Bool = false
    var paneUnverified: Bool = false
    var archived: Bool = false
    var hasUserTrouble: Bool = false
    var hasPendingInteraction: Bool = false
    let turns: [CommandErrorTurnInput]
}

struct CommandErrorInput: Equatable {
    let sessionId: String
    let sessions: [CommandErrorSessionInput]
    var openWorkerId: String? = nil
    var canSend: Bool = true
    var dismissedKeys: [String] = []
}

struct CommandErrorCardModel: Equatable, Identifiable {
    var id: String { key }
    /// Stable identity (`${sourceSessionId}:${turnId}:${callId}`).
    let key: String
    let sourceSessionId: String
    let turnId: String
    let callId: String
    let fromWorker: Bool
    let workerTitle: String?
    let title: String
    let command: String
    let outputPreview: String?
    let inspectLabel: String
    let retryLabel: String?
    let retryTargetSessionId: String?
    let retryReceipt: String?
    let collapsedToPointer: Bool
}

/// Lightweight observed cache of loaded session turns and items so a Leader's card zone
/// can surface failed commands from loaded child Workers without re-querying the hub.
@Observable
final class SessionTranscriptCache {
    static let shared = SessionTranscriptCache()
    private(set) var turnsBySession: [String: [Turn]] = [:]
    private(set) var itemsBySession: [String: [UInt64: Item]] = [:]

    func record(key: String, turns: [Turn], items: [UInt64: Item]) {
        if turnsBySession[key] != turns {
            turnsBySession[key] = turns
        }
        if itemsBySession[key] != items {
            itemsBySession[key] = items
        }
    }
}

enum CommandErrorRules {
    /// Maximum number of output lines shown in the error card's preview block.
    static let previewLines = 4

    /// First N lines of command output with CRLF normalized and surrounding blank lines trimmed.
    static func extractErrorPreview(_ output: String?, maxLines: Int = previewLines) -> String? {
        guard let output, !output.isEmpty else { return nil }
        let normalized = output
            .replacingOccurrences(of: "\r\n", with: "\n")
            .replacingOccurrences(of: "\r", with: "\n")
        let lines = normalized.components(separatedBy: "\n")

        var start = 0
        while start < lines.count && lines[start].trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            start += 1
        }
        var end = lines.count
        while end > start && lines[end - 1].trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            end -= 1
        }
        guard start < end else { return nil }

        let limit = min(end, start + max(0, maxLines))
        var sliced = lines[start..<limit].map(trimTrailingWhitespace)
        while let last = sliced.last, last.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            sliced.removeLast()
        }
        return sliced.isEmpty ? nil : sliced.joined(separator: "\n")
    }

    private static func trimTrailingWhitespace(_ line: String) -> String {
        var scalars = line.unicodeScalars
        while let last = scalars.last, CharacterSet.whitespacesAndNewlines.contains(last) {
            scalars.removeLast()
        }
        return String(scalars)
    }

    private static func sessionUnavailable(_ s: CommandErrorSessionInput) -> Bool {
        s.ended || s.finished || s.paneUnverified || s.archived || s.hasUserTrouble
    }

    private struct LatestFailure {
        let turnId: String
        let callId: String
        let command: String
        let outputPreview: String?
    }

    private static func latestCommandFailure(_ s: CommandErrorSessionInput) -> LatestFailure? {
        if sessionUnavailable(s) { return nil }
        if s.hasPendingInteraction { return nil }
        if s.attention == "working" || s.working { return nil }
        guard let lastTurn = s.turns.last, lastTurn.state == "done" else { return nil }

        guard let lastRun = lastTurn.calls.last(where: { $0.kind == "run" }) else { return nil }
        guard lastRun.failed && !lastRun.running else { return nil }

        let command = lastRun.summary.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !command.isEmpty else { return nil }

        return LatestFailure(
            turnId: lastTurn.id,
            callId: lastRun.id,
            command: command,
            outputPreview: extractErrorPreview(lastRun.output)
        )
    }

    private static func retryRoute(
        current: CommandErrorSessionInput,
        fromWorker: Bool,
        byId: [String: CommandErrorSessionInput],
        canSend: Bool
    ) -> (retryLabel: String?, retryTargetSessionId: String?) {
        guard canSend else { return (nil, nil) }
        if fromWorker || current.role == "leader" {
            return ("让 Leader 重试", current.id)
        }
        if current.role == "worker", let parentId = current.parentId, !parentId.isEmpty {
            if let parent = byId[parentId], !parent.ended, !parent.finished, !parent.archived {
                return ("让 Leader 重试", parent.id)
            }
        }
        return ("重试命令", current.id)
    }

    /// Pure derivation of command-failure cards for the card zone above the composer.
    /// Shared across platforms via `testdata/agent-ui/error-card.json`.
    static func derive(_ input: CommandErrorInput) -> [CommandErrorCardModel] {
        let byId = Dictionary(uniqueKeysWithValues: input.sessions.map { ($0.id, $0) })
        guard let current = byId[input.sessionId], !sessionUnavailable(current) else {
            return []
        }

        let dismissed = Set(input.dismissedKeys)
        var results: [CommandErrorCardModel] = []

        func pushCard(source: CommandErrorSessionInput, fromWorker: Bool) {
            guard let failure = latestCommandFailure(source) else { return }
            let key = "\(source.id):\(failure.turnId):\(failure.callId)"
            if dismissed.contains(key) { return }
            let route = retryRoute(current: current, fromWorker: fromWorker, byId: byId, canSend: input.canSend)
            let trimmedTitle = source.title.trimmingCharacters(in: .whitespacesAndNewlines)
            let workerTitle: String? = fromWorker ? (trimmedTitle.isEmpty ? source.id : trimmedTitle) : nil
            let title = fromWorker ? "「\(workerTitle ?? source.id)」运行出错" : "运行出错"
            let receipt = route.retryLabel.map { "已\($0)：\(failure.command)" }
            let collapsed = fromWorker && (input.openWorkerId.map { !$0.isEmpty && $0 == source.id } ?? false)

            results.append(CommandErrorCardModel(
                key: key,
                sourceSessionId: source.id,
                turnId: failure.turnId,
                callId: failure.callId,
                fromWorker: fromWorker,
                workerTitle: workerTitle,
                title: title,
                command: failure.command,
                outputPreview: failure.outputPreview,
                inspectLabel: "看报错",
                retryLabel: route.retryLabel,
                retryTargetSessionId: route.retryTargetSessionId,
                retryReceipt: receipt,
                collapsedToPointer: collapsed
            ))
        }

        pushCard(source: current, fromWorker: false)

        if current.role == "leader" {
            let workers = input.sessions
                .filter { $0.role == "worker" && $0.parentId == current.id }
                .sorted { a, b in
                    if a.updatedAt != b.updatedAt { return a.updatedAt > b.updatedAt }
                    return a.id < b.id
                }
            for worker in workers {
                pushCard(source: worker, fromWorker: true)
            }
        }

        return results
    }

    /// Message sent when the user taps 「让 Leader 重试」 or 「重试命令」 on a command error card.
    static func retryCommandPrompt(for card: CommandErrorCardModel) -> String {
        if card.fromWorker, let workerTitle = card.workerTitle, !workerTitle.isEmpty {
            return "「\(workerTitle)」运行 `\(card.command)` 出错了，看下报错并重试。"
        }
        if let target = card.retryTargetSessionId, target != card.sourceSessionId {
            return "运行 `\(card.command)` 出错了，看下报错并重试。"
        }
        return "重新运行 `\(card.command)` 并看下报错。"
    }

    // MARK: - Live Fleet / SessionModel adapter

    static func toolKindWire(_ kind: ToolKind) -> String {
        switch kind {
        case .run: "run"
        case .read: "read"
        case .search: "search"
        case .web: "web"
        case .edit: "edit"
        case .agent: "agent"
        case .tasks: "tasks"
        default: "other"
        }
    }

    static func turnStateWire(_ state: Bonfire_V1_TurnState) -> String {
        switch state {
        case .running: "running"
        case .interrupted: "interrupted"
        default: "done"
        }
    }

    static func roleWire(_ role: Bonfire_V1_SessionRole) -> String {
        switch role {
        case .fireKeeper: "super"
        case .keeper: "keeper"
        case .leader: "leader"
        case .worker: "worker"
        default: "solo"
        }
    }

    static func attentionWire(_ s: SessionSummary) -> String {
        switch s.attention {
        case .waitingOnYou: "waiting"
        case .running: "working"
        case .new: "new"
        case .archived: "archived"
        case .team, .quiet: "quiet"
        case .unspecified:
            switch s.state {
            case .needsYou: "waiting"
            case .working: "working"
            case .unread: "new"
            default: "quiet"
            }
        case .UNRECOGNIZED: "quiet"
        }
    }

    static func turnsInput(turns: [Turn], items: [UInt64: Item]) -> [CommandErrorTurnInput] {
        turns.map { turn in
            let process = TurnProcess(turn: turn, items: items)
            var calls: [CommandErrorToolCallInput] = []
            for block in process.blocks {
                if case .tools(let blockCalls) = block.content {
                    for c in blockCalls {
                        calls.append(CommandErrorToolCallInput(
                            id: c.id,
                            kind: toolKindWire(c.kind),
                            summary: c.summary,
                            output: c.output.isEmpty ? nil : c.output,
                            failed: c.failed,
                            running: c.running
                        ))
                    }
                }
            }
            return CommandErrorTurnInput(
                id: turn.turnID,
                state: turnStateWire(turn.state),
                calls: calls
            )
        }
    }

    static func deriveFromFleet(
        session: SessionSummary?,
        fleet: Fleet,
        turnsBySession: [String: [Turn]],
        itemsBySession: [String: [UInt64: Item]],
        openWorkerKey: String?,
        canSend: Bool,
        dismissedKeys: Set<String>
    ) -> [CommandErrorCardModel] {
        guard let session else { return [] }
        var relevant: [SessionSummary] = [session]
        if session.role == .leader {
            for s in fleet.sessions.values where s.role == .worker && s.hasParent && s.parent.key == session.ref.key {
                relevant.append(s)
            }
        } else if session.role == .worker, session.hasParent, let parent = fleet.sessions[session.parent.key] {
            relevant.append(parent)
        }

        let pendingSessionKeys = Set(fleet.pending.map { $0.session.key })
        let inputs: [CommandErrorSessionInput] = relevant.map { s in
            let key = s.ref.key
            let turns = turnsBySession[key] ?? []
            let items = itemsBySession[key] ?? [:]
            let title = s.brief.goal.trimmed.nonEmpty
                ?? s.title.trimmed.nonEmpty
                ?? s.ref.sessionID
            return CommandErrorSessionInput(
                id: key,
                title: title,
                role: roleWire(s.role),
                parentId: s.hasParent && !s.parent.key.isEmpty ? s.parent.key : nil,
                attention: attentionWire(s),
                updatedAt: s.updatedAtMs,
                working: s.state == .working || s.hostStatus == .working,
                ended: s.hostStatus == .notRunning,
                finished: s.finishedAtMs > 0 || s.doneAtMs > 0,
                paneUnverified: s.hostStatus == .paneUnverified,
                archived: s.attention == .archived || (s.attention == .unspecified && s.archivedAtMs > 0),
                hasUserTrouble: s.hasUserFacingTrouble,
                hasPendingInteraction: pendingSessionKeys.contains(key),
                turns: turnsInput(turns: turns, items: items)
            )
        }

        return derive(CommandErrorInput(
            sessionId: session.ref.key,
            sessions: inputs,
            openWorkerId: openWorkerKey,
            canSend: canSend,
            dismissedKeys: Array(dismissedKeys)
        ))
    }
}
