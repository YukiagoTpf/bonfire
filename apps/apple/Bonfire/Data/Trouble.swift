import Foundation

typealias SessionTrouble = Bonfire_V1_SessionTrouble
typealias SessionTroubleKind = Bonfire_V1_SessionTroubleKind

/// Live stall progress text: 「12 分钟没有进展」, or 「1 小时 5 分钟没有进展」 from 60 minutes (docs/protocol.md §5.10).
func stallProgressText(sinceMs: Int64, now: Int64 = nowMs()) -> String {
    guard sinceMs > 0 else { return "没有进展" }
    let minutes = max(0, Int((now - sinceMs) / 60_000))
    if minutes < 60 {
        return minutes < 1 ? "不到 1 分钟没有进展" : "\(minutes) 分钟没有进展"
    }
    let hours = minutes / 60
    let rem = minutes % 60
    if rem == 0 { return "\(hours) 小时没有进展" }
    return "\(hours) 小时 \(rem) 分钟没有进展"
}

/// Quiet note on a row or session header when the Leader/Keeper was told about a stall.
func stallParentToldLine(sinceMs: Int64, now: Int64 = nowMs()) -> String {
    stallProgressText(sinceMs: sinceMs, now: now) + " · 已告诉 Leader"
}

/// Headline for a non-worker session whose agent went away mid-turn.
func troubleInterruptedLine(sinceMs: Int64, now: Int64 = nowMs()) -> String {
    let rel = ago(sinceMs, now: now)
    return rel.isEmpty ? "工作中中断了" : "工作中中断了 · \(rel)"
}

/// Grouped notice headline when more than one session in an environment was interrupted together.
func troubleBatchTitle(count: Int) -> String {
    "herdr 重启，\(max(2, count)) 个会话中断了"
}

/// Single headline for a trouble record (without parentTold suffix).
func troubleHeadline(_ trouble: SessionTrouble, now: Int64 = nowMs()) -> String {
    switch trouble.kind {
    case .stalled:
        return stallProgressText(sinceMs: trouble.sinceMs, now: now)
    case .interrupted:
        return troubleInterruptedLine(sinceMs: trouble.sinceMs, now: now)
    default:
        return ""
    }
}

/// Finds an interrupted task owned by `session` (matching `leaderSessionID == session.ref.key`).
func interruptedTask(for session: SessionSummary, in tasks: [String: HubTask]) -> HubTask? {
    tasks.values
        .filter { $0.state == .interrupted && $0.leaderSessionID == session.ref.key }
        .max { ($0.updatedAtMs, $0.id) < ($1.updatedAtMs, $1.id) }
}

extension SessionSummary {
    /// Non-empty trouble when the hub marked this session stalled or interrupted.
    var activeTrouble: SessionTrouble? {
        guard hasTrouble, trouble.kind == .stalled || trouble.kind == .interrupted else { return nil }
        return trouble
    }

    var isStalledTrouble: Bool { activeTrouble?.kind == .stalled }
    var isInterruptedTrouble: Bool { activeTrouble?.kind == .interrupted }

    var hasParentToldTrouble: Bool {
        activeTrouble?.parentTold == true
    }

    /// True when this trouble currently calls for user action (`stalled`: waitingOnYou && !parentTold; `interrupted`: !parentTold).
    var hasUserFacingTrouble: Bool {
        guard let t = activeTrouble, !t.parentTold else { return false }
        switch t.kind {
        case .stalled:
            return attention == .waitingOnYou
        case .interrupted:
            return true
        default:
            return false
        }
    }
}

extension HubSession {
    /// Interrupted sessions exit the host (`notRunning`) yet stay live in lists/need-you until resolved.
    var keepsAliveForTrouble: Bool {
        guard !stale, session.archivedAtMs == 0, session.doneAtMs == 0 else { return false }
        return session.activeTrouble?.kind == .interrupted && session.hasUserFacingTrouble
    }

    /// Quiet amber trouble note shown inline on rows / session header when `parentTold` is active.
    func parentToldTroubleNote(now: Int64 = nowMs()) -> String? {
        guard !stale, let t = session.activeTrouble, t.parentTold else { return nil }
        switch t.kind {
        case .stalled:
            return stallParentToldLine(sinceMs: t.sinceMs, now: now)
        case .interrupted:
            return "\(troubleInterruptedLine(sinceMs: t.sinceMs, now: now)) · 已告诉 Leader"
        default:
            return nil
        }
    }
}

/// Buttons available on a stalled or interrupted session notice or SessionView panel.
enum TroubleActionKind: Hashable {
    case nudge
    case end
    case terminal(opensSession: Bool)
    case resume
    case acknowledge
    case markDone
    case abandon

    var label: String {
        switch self {
        case .nudge: "打断并继续"
        case .end: "结束"
        case .terminal(let opensSession): opensSession ? "打开会话" : "看终端"
        case .resume: "恢复会话"
        case .acknowledge: "知道了"
        case .markDone: "标为完成"
        case .abandon: "放弃"
        }
    }

    var systemImage: String? {
        switch self {
        case .nudge: "bolt.fill"
        case .end: "stop.circle"
        case .terminal(let opensSession): opensSession ? "arrow.up.forward.app" : "terminal"
        case .resume: "play.fill"
        case .acknowledge: "checkmark"
        case .markDone: "checkmark.circle"
        case .abandon: "xmark.circle"
        }
    }

    /// Confirmation prompt before performing destructive abandon on an interrupted task.
    var confirmationTitle: String? {
        self == .abandon ? "放弃这个任务？" : nil
    }
}

/// Resolved presentation model for a session's trouble (rows, brief cards, session page).
struct TroubleSpec: Equatable {
    let kind: SessionTroubleKind
    let parentTold: Bool
    let headline: String
    let quietNote: String?
    let actions: [TroubleActionKind]
    let interruptedTaskId: String?

    /// Builds trouble copy and actions gated by owner role, env caps, and hub `trouble` capability.
    static func build(
        for item: HubSession,
        caps: EnvCaps,
        tasks: [String: HubTask],
        hasTroubleCap: Bool,
        isOwner: Bool,
        inSession: Bool,
        now: Int64 = nowMs()
    ) -> TroubleSpec? {
        guard !item.stale, let t = item.session.activeTrouble else { return nil }
        if t.parentTold {
            guard let line = item.parentToldTroubleNote(now: now) else { return nil }
            return TroubleSpec(
                kind: t.kind,
                parentTold: true,
                headline: line,
                quietNote: nil,
                actions: [],
                interruptedTaskId: nil
            )
        }
        guard item.session.hasUserFacingTrouble else { return nil }

        switch t.kind {
        case .stalled:
            var acts: [TroubleActionKind] = []
            if hasTroubleCap && isOwner {
                acts.append(.nudge)
            }
            if isOwner && caps.end {
                acts.append(.end)
            }
            let opensSession = !(caps.herdr && caps.terminal)
            if !opensSession || !inSession {
                acts.append(.terminal(opensSession: opensSession))
            }
            return TroubleSpec(
                kind: .stalled,
                parentTold: false,
                headline: stallProgressText(sinceMs: t.sinceMs, now: now),
                quietNote: t.nudgedAtMs > 0 ? "已自动打断并继续过一次" : nil,
                actions: acts,
                interruptedTaskId: nil
            )

        case .interrupted:
            let task = item.session.role == .leader ? interruptedTask(for: item.session, in: tasks) : nil
            var acts: [TroubleActionKind] = []
            if isOwner && item.canStart {
                acts.append(.resume)
            }
            if hasTroubleCap && isOwner {
                if task != nil {
                    acts.append(.markDone)
                    acts.append(.abandon)
                } else {
                    acts.append(.acknowledge)
                }
            }
            return TroubleSpec(
                kind: .interrupted,
                parentTold: false,
                headline: troubleInterruptedLine(sinceMs: t.sinceMs, now: now),
                quietNote: nil,
                actions: acts,
                interruptedTaskId: task?.id
            )

        default:
            return nil
        }
    }
}

/// One grouped notice for multiple sessions interrupted in the same restart batch (`batchSize > 1`).
struct InterruptedBatch: Identifiable, Equatable {
    let id: String
    let hubId: String
    let batchId: String
    let totalCount: Int
    let sessions: [HubSession]

    var headline: String { troubleBatchTitle(count: totalCount) }

    /// Joined display names of member sessions for the ordinary batch row subtitle.
    var memberNamesSubtitle: String {
        sessions.map { HNames.of($0) }.joined(separator: "、")
    }

    var resumableSessions: [SessionSummary] {
        sessions.filter(\.canStart).map(\.session)
    }
}

/// Grouped view entry for waiting/need-you lists: either one row item or a restart batch notice.
enum TroubleListEntry<Item: Identifiable & Equatable>: Identifiable, Equatable {
    case single(Item)
    case batch(InterruptedBatch)

    var id: String {
        switch self {
        case .single(let item): "s|\(item.id)"
        case .batch(let batch): "batch|\(batch.id)"
        }
    }

    /// Groups items whose `eligibleSession` has `kind == .interrupted`, `!parentTold`,
    /// and a non-empty `batchID` when at least 2 members remain listed, titled by the actual listed count.
    static func group(_ items: [Item], eligibleSession: (Item) -> HubSession?) -> [TroubleListEntry<Item>] {
        var batchesByKey: [String: (hubId: String, batchId: String, sessions: [HubSession])] = [:]
        for item in items {
            guard let target = eligibleSession(item),
                  let t = target.session.activeTrouble,
                  t.kind == .interrupted,
                  !t.parentTold,
                  !t.batchID.isEmpty
            else { continue }
            let batchKey = target.hubId + "|" + t.batchID
            if var existing = batchesByKey[batchKey] {
                existing.sessions.append(target)
                batchesByKey[batchKey] = existing
            } else {
                batchesByKey[batchKey] = (target.hubId, t.batchID, [target])
            }
        }

        var emitted: Set<String> = []
        var result: [TroubleListEntry<Item>] = []
        for item in items {
            if let target = eligibleSession(item),
               let t = target.session.activeTrouble,
               t.kind == .interrupted,
               !t.parentTold,
               !t.batchID.isEmpty,
               let b = batchesByKey[target.hubId + "|" + t.batchID],
               b.sessions.count >= 2 {
                let batchKey = target.hubId + "|" + t.batchID
                if emitted.insert(batchKey).inserted {
                    result.append(.batch(InterruptedBatch(
                        id: batchKey,
                        hubId: b.hubId,
                        batchId: b.batchId,
                        totalCount: b.sessions.count,
                        sessions: b.sessions
                    )))
                }
            } else {
                result.append(.single(item))
            }
        }
        return result
    }
}

/// Pure helpers for sessions hidden from Home/lists because their pane cannot be verified (`hostStatus == .paneUnverified`).
enum HiddenPaneSessions {
    /// Quiet disclosure header shown on the Machine page when `count > 0`.
    static func summaryText(count: Int) -> String {
        "\(count) 个会话认不出窗格，已隐藏"
    }

    /// Help sentence shown inside the Machine page disclosure (matches web copy).
    static let helpSentence = "在电脑上的 herdr 里打开它们；同一个文件夹里只开一个 Codex 就能认出来。"

    /// Quiet summary shown on the Fire Keeper row when the Fire Keeper is running but pane-unverified (F19).
    static let fireKeeperHiddenSummary = "在电脑上运行，认不出窗格"

    /// Description shown on the Fire Keeper page when the Fire Keeper is running but pane-unverified (F19).
    static let fireKeeperHiddenDescription = "在电脑上运行，认不出窗格。在电脑上的 herdr 里打开它；同一个文件夹里只开一个 Codex 就能认出来。"

    /// Display title for one hidden session inside the Machine page disclosure.
    static func title(for session: SessionSummary) -> String {
        session.brief.goal.trimmed.nonEmpty
            ?? session.title.trimmed.nonEmpty
            ?? session.displayTitle
    }

    /// Non-archived `.paneUnverified` sessions on `machineId`, sorted deterministically.
    static func forMachine(_ machineId: String, in fleet: Fleet) -> [SessionSummary] {
        fleet.sessions.values
            .filter { s in
                !s.ref.sessionID.isEmpty
                    && s.ref.machineID == machineId
                    && s.hostStatus == .paneUnverified
                    && !(s.attention == .archived || (s.attention == .unspecified && s.archivedAtMs > 0))
            }
            .sorted { a, b in
                let ta = title(for: a)
                let tb = title(for: b)
                let cmp = ta.localizedStandardCompare(tb)
                if cmp != .orderedSame { return cmp == .orderedAscending }
                return a.ref.key < b.ref.key
            }
    }
}

typealias HNeedYouEntry = TroubleListEntry<HNeedYouItem>

extension HNeedYouEntry {
    static func group(_ items: [HNeedYouItem]) -> [HNeedYouEntry] {
        TroubleListEntry<HNeedYouItem>.group(items) { $0.worker == nil ? $0.session : nil }
    }
}
