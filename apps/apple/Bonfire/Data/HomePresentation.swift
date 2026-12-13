import Foundation
import Observation

// Presentation and routing rules for the unified iOS Home (docs/design-system.md 7.1, 7.3).
// Built directly on top of `buildHomeModel` (`HomeModel.swift`) so iPhone Home and
// iPad Sidebar share identical ordering, visibility, banner budgets, and copy.

extension HomeMark {
    /// Maps a shared `HomeModel` mark into the 16x16 SwiftUI `HStateMarkKind`.
    var stateMarkKind: HStateMarkKind {
        switch self {
        case .error: .error
        case .needs: .asks
        case .working: .working
        case .unread: .unseen
        case .none: .idle
        }
    }
}

extension HomeModel.NeedRow {
    /// Stable identity for one pending item in the Decision queue.
    var decisionId: String {
        "\(targetSessionId)|\(interactionId ?? kind.rawValue)|\(worker?.id ?? "")"
    }

    /// Answer-tracking key that stays distinct across interaction IDs and (for rows without
    /// an interaction ID) question text. Escalations also carry their own `atMs`, so a new
    /// escalation with the same first line surfaces even after backgrounding. Fallback
    /// questions and worktree asks use no time: theirs is the session's update time, which
    /// moves as soon as the answer arrives and would bring the answered row back.
    var answeredKey: String {
        if let ix = interactionId, !ix.isEmpty {
            return "\(targetSessionId)|ix|\(ix)|\(worker?.id ?? "")"
        }
        let stamp = kind == .escalation ? "\(since)" : ""
        return "\(targetSessionId)|\(kind.rawValue)|\(worker?.id ?? "")|\(stamp)|\(subtitle ?? "")"
    }
}

/// Shared per-space store of locally answered `NeedRow` keys so neither Home quick-allow
/// nor DecisionSheet ever flashes an already-answered card back before the hub snapshot drops it.
@Observable
final class AnsweredNeedsStore {
    private(set) var keys: Set<String> = []

    func markAnswered(_ row: HomeModel.NeedRow) {
        keys.insert(row.answeredKey)
    }

    func markAnswered(key: String) {
        keys.insert(key)
    }

    func contains(_ row: HomeModel.NeedRow) -> Bool {
        keys.contains(row.answeredKey)
    }

    /// Drops keys that are no longer present in the live fleet rows.
    func prune(against liveRows: [HomeModel.NeedRow]) {
        guard !keys.isEmpty else { return }
        let liveSet = Set(liveRows.map(\.answeredKey))
        let pruned = keys.intersection(liveSet)
        if pruned != keys {
            keys = pruned
        }
    }
}

/// Resolved escalating session, full question text, and file attachments for an escalation card.
/// For worker escalations, `HomeModel.NeedRow.targetSessionId` points to the Worker while the
/// hub stores the escalation (`text`, `attachments`, `filesFrom`) on the Leader/Keeper session
/// (docs/protocol.md). Replies must be sent to `session` so the escalation clears.
struct HomeEscalationContext {
    let session: SessionSummary
    let text: String
    let attachments: [Attachment]
    let filesSessionKey: String?
    let asker: String?
}

/// Grouped entry in Home's 需要你 section: either one `NeedRow` or a grouped restart batch row
/// when >= 2 interrupted sessions share the same `batchID`.
enum HomeNeedEntry: Identifiable {
    case row(HomeModel.NeedRow)
    case batch(InterruptedBatch, firstDecisionId: String)

    var id: String {
        switch self {
        case .row(let r): "row|\(r.answeredKey)"
        case .batch(let b, _): "batch|\(b.id)"
        }
    }

    var firstDecisionId: String? {
        switch self {
        case .row(let r): r.decisionId
        case .batch(_, let id): id
        }
    }
}

/// Cached derived `HomeModel` stored per `Hub` and reused across Home, iPad sidebar,
/// and DecisionSheet while fleet revision, capabilities, and pins are unchanged.
struct CachedHomeModel {
    struct Flags: Equatable {
        let ledger: Bool
        let owner: Bool
        let worktrees: Bool
        let trouble: Bool
        let canRespond: Bool
    }

    let revision: UInt64
    let flags: Flags
    let pinned: Set<String>
    let earliestExpiryMs: Int64?
    let model: HomeModel
}

/// The single banner allowed at the top of Home (design-system 2.3, 7.1).
enum HomeBanner: Equatable {
    case unreachable(SpaceUnreachableBanner)
    case pairRequest(hubId: String, count: Int, first: Bonfire_V1_PairRequest)
    case pluginApproval(hubId: String, text: String)

    static func == (lhs: Self, rhs: Self) -> Bool {
        switch (lhs, rhs) {
        case let (.unreachable(a), .unreachable(b)): a == b
        case let (.pairRequest(ah, ac, af), .pairRequest(bh, bc, bf)): ah == bh && ac == bc && af.requestID == bf.requestID
        case let (.pluginApproval(ah, at), .pluginApproval(bh, bt)): ah == bh && at == bt
        default: false
        }
    }
}

/// Ordered sections of the single Home screen (design-system 7.1).
enum HomeSectionKind: Equatable {
    case banner
    case needYou
    case fireKeeper
    case machine(String)
}

/// Pure rules for the single Home screen so layout order, banner budget, and
/// prominent-button invariants stay covered by unit tests.
enum HomeLayoutRules {
    /// The single prominent button allowed on Home (design-system 2.3, 7.1, layout 14.1).
    static let prominentButtons: [String] = ["新建任务"]

    /// Selects at most one banner in priority order:
    /// offline/cache > pending login request > plugin write approval (design-system 7.1).
    @MainActor
    static func primaryBanner(for hub: Hub?) -> HomeBanner? {
        guard let hub else { return nil }
        if let unreachable = SpaceRules.unreachableBanner(for: hub) {
            return .unreachable(unreachable)
        }
        if let first = hub.visiblePairRequests.first {
            return .pairRequest(hubId: hub.id, count: hub.visiblePairRequests.count, first: first)
        }
        if let text = HubPluginApprovalStore.noticeText(hub.pluginApprovals.items) {
            return .pluginApproval(hubId: hub.id, text: text)
        }
        return nil
    }

    /// Exact top-to-bottom section order on Home (design-system 7.1):
    /// `[banner?] -> [needYou?] -> fireKeeper -> machines...`
    static func sections(model: HomeModel, banner: HomeBanner?) -> [HomeSectionKind] {
        var result: [HomeSectionKind] = []
        if banner != nil { result.append(.banner) }
        if !model.needYou.visible.isEmpty { result.append(.needYou) }
        result.append(.fireKeeper)
        for m in model.machines where !m.projects.isEmpty || m.soloCount > 0 || !m.online {
            result.append(.machine(m.id))
        }
        return result
    }

    /// Filters locally answered keys out of `needYou` and re-splits visible (max 3) / overflow.
    static func filterNeedYou(_ needYou: HomeModel.NeedYou, answered: Set<String>) -> HomeModel.NeedYou {
        guard !answered.isEmpty else { return needYou }
        let remaining = (needYou.visible + needYou.overflow).filter { !answered.contains($0.answeredKey) }
        return HomeModel.NeedYou(
            visible: Array(remaining.prefix(3)),
            overflow: Array(remaining.dropFirst(3))
        )
    }

    /// Groups interrupted sessions sharing the same non-empty `batchID` (>= 2 rows) into one
    /// batch row entry while preserving all other rows in priority order.
    static func groupNeedRows(
        _ rows: [HomeModel.NeedRow],
        fleet: Fleet,
        hubId: String,
        stale: Bool
    ) -> [HomeNeedEntry] {
        var batchesByKey: [String: (batchId: String, sessions: [HubSession])] = [:]
        for row in rows {
            guard row.kind == .error,
                  row.worker == nil,
                  let s = fleet.sessions[row.targetSessionId],
                  let t = s.activeTrouble,
                  t.kind == .interrupted,
                  !t.parentTold,
                  !t.batchID.isEmpty
            else { continue }
            let key = "\(hubId)|\(t.batchID)"
            let hubSession = HubSession(
                hubId: hubId,
                session: s,
                machine: fleet.machines[s.ref.machineID]?.name ?? s.ref.machineID,
                stale: stale,
                canStart: fleet.caps(s).start,
                onBoard: fleet.env(of: s)?.showsBoard ?? false
            )
            if var existing = batchesByKey[key] {
                existing.sessions.append(hubSession)
                batchesByKey[key] = existing
            } else {
                batchesByKey[key] = (t.batchID, [hubSession])
            }
        }

        var emitted: Set<String> = []
        var result: [HomeNeedEntry] = []
        for row in rows {
            if row.kind == .error,
               row.worker == nil,
               let s = fleet.sessions[row.targetSessionId],
               let t = s.activeTrouble,
               t.kind == .interrupted,
               !t.parentTold,
               !t.batchID.isEmpty,
               let b = batchesByKey["\(hubId)|\(t.batchID)"],
               b.sessions.count >= 2 {
                let key = "\(hubId)|\(t.batchID)"
                if emitted.insert(key).inserted {
                    result.append(.batch(InterruptedBatch(
                        id: key,
                        hubId: hubId,
                        batchId: b.batchId,
                        totalCount: b.sessions.count,
                        sessions: b.sessions
                    ), firstDecisionId: row.decisionId))
                }
            } else {
                result.append(.row(row))
            }
        }
        return result
    }

    /// Action label on a Home 需要你 row matching the need kind (design-system 7.1):
    /// trouble / error / worktree -> 「处理」; board -> 「查看」;
    /// question / approval / destructive / escalation -> 「回答」.
    static func needActionLabel(for kind: HomeModel.NeedKind) -> String {
        switch kind {
        case .error, .worktree: "处理"
        case .board: "查看"
        case .destructive, .approval, .question, .escalation: "回答"
        }
    }

    /// Resolves a `.board` `NeedRow` into its existing `BoardPage` route (opening the first waiting column when known).
    static func boardRoute(for row: HomeModel.NeedRow, hubId: String, boards: [BoardEntry]) -> Route {
        if let entry = boards.first(where: { $0.envKey == row.targetSessionId }) {
            return entry.route
        }
        return .board(hub: hubId, env: row.targetSessionId, column: nil)
    }

    /// Resolves the expanded 独行 session list strictly from the shared `HomeModel.Machine.soloSessionIds`.
    static func soloSessions(for machine: HomeModel.Machine, listedByKey: [String: HubSession]) -> [HubSession] {
        (machine.soloSessionIds ?? []).compactMap { listedByKey[$0] }
    }

    /// Returns the listed 独行 sessions and their exact count so the 「独行 N」 title
    /// always matches the expanded list.
    static func soloSummary(for machine: HomeModel.Machine, listedByKey: [String: HubSession]) -> (count: Int, sessions: [HubSession]) {
        let sessions = soloSessions(for: machine, listedByKey: listedByKey)
        return (sessions.count, sessions)
    }

    /// Resolves the session that owns an `.escalation` row (Leader/Keeper for worker escalations,
    /// or `targetSessionId` for self-escalations), along with its full text and attachments.
    /// Returns `nil` for non-`.escalation` rows so fallback `.question` rows never borrow another
    /// session's escalation text/files or redirect replies away from `row.targetSessionId`.
    static func escalationContext(for row: HomeModel.NeedRow, in fleet: Fleet) -> HomeEscalationContext? {
        guard row.kind == .escalation else { return nil }
        func hasContent(_ s: SessionSummary) -> Bool {
            s.hasEscalation && (!s.escalation.text.trimmed.isEmpty || !s.escalation.interactionID.isEmpty)
        }

        let owner: SessionSummary? = {
            if let direct = fleet.sessions[row.targetSessionId], hasContent(direct) {
                return direct
            }
            if let ix = row.interactionId, !ix.isEmpty,
               let byIx = fleet.sessions.values.first(where: { $0.hasEscalation && $0.escalation.interactionID == ix }) {
                return byIx
            }
            let candidates = fleet.sessions.values.filter { s in
                guard hasContent(s), s.escalation.hasFrom else { return false }
                let fromKey = s.escalation.from.key
                return fromKey == row.targetSessionId || (row.worker != nil && fromKey == row.worker?.id)
            }
            if let subtitle = row.subtitle?.trimmed.nonEmpty,
               let exact = candidates.first(where: { $0.escalation.text.trimmed.hasPrefix(subtitle) }) {
                return exact
            }
            if let newest = candidates.max(by: { $0.escalation.atMs < $1.escalation.atMs }) {
                return newest
            }
            let fallbackKey = row.interactionSessionId ?? row.targetSessionId
            return fleet.sessions[fallbackKey] ?? fleet.sessions[row.targetSessionId]
        }()

        guard let session = owner else { return nil }
        let text = session.escalation.text.trimmed.nonEmpty
            ?? row.subtitle?.trimmed.nonEmpty
            ?? "请求协助"
        return HomeEscalationContext(
            session: session,
            text: text,
            attachments: session.hasEscalation ? session.escalation.attachments : [],
            filesSessionKey: session.escalationFilesKey,
            asker: fleet.asker(of: session)
        )
    }

    /// Canonical project ID for navigation routes: `nil` on non-ledger hubs so `HProjectPage`
    /// resolves by name rather than failing an explicit-ID lookup.
    static func projectRouteId(for proj: HomeModel.Project, ledger: Bool) -> String? {
        ledger ? proj.id : nil
    }

    /// Pin storage key for a project: canonical project ID in ledger mode, name only without a ledger.
    static func projectPinKey(for proj: HomeModel.Project, ledger: Bool) -> String {
        ledger ? proj.id : proj.name
    }

    /// Builds `pinnedOverrides` keyed by `HomeModel` project ID (canonical project ID in ledger
    /// mode, project name without a ledger), also honouring legacy name-based pins in ledger mode.
    static func pinnedOverrides(from pinned: Set<String>, fleet: Fleet, ledger: Bool) -> [String: Bool] {
        guard !pinned.isEmpty else { return [:] }
        if !ledger {
            return Dictionary(uniqueKeysWithValues: pinned.map { ($0, true) })
        }
        var overrides: [String: Bool] = [:]
        for p in fleet.projects.values {
            if pinned.contains(p.id) || pinned.contains(p.name) {
                overrides[p.id] = true
            }
        }
        return overrides
    }

    /// True whenever the project currently has any working session on `machineId`, even if its
    /// rolled-up `mark` was superseded by `.error` or `.needs` (design-system 6: ember task ring).
    static func projectIsWorking(_ p: HomeModel.Project, fleet: Fleet, machineId: String) -> Bool {
        if p.mark == .working || p.runningLeaders > 0 || p.keeperState == .working {
            return true
        }
        return fleet.sessions.values.contains { s in
            s.ref.machineID == machineId
                && s.hostStatus != .notRunning
                && s.hostStatus != .paneUnverified
                && s.doneAtMs == 0
                && !s.isFireKeeper
                && (s.projectID == p.id || projectName(s) == p.name)
                && (s.attention == .running || s.state == .working)
        }
    }

    /// Single-word status shown beside the space name ONLY when Firelink is unhealthy (design-system 7.1).
    @MainActor
    static func unhealthyWord(for hub: Hub?) -> String? {
        guard let hub else { return nil }
        if hub.demo {
            return hub.debugOffline ? "离线" : nil
        }
        if hub.status.isOnline {
            return nil
        }
        return hub.status.isOffline ? "离线" : "重连中"
    }

    /// Spoken summary for the Fire Keeper row: 「3 个工作中、1 个待处理」 (design-system 7.1).
    /// When the Fire Keeper is running but hidden (`paneUnverified`), shows the quiet hidden line
    /// with no working/waiting counts (matching web parity, F19).
    static func fireKeeperSummary(_ fk: HomeModel.FireKeeper, fleet: Fleet? = nil) -> String {
        if fk.sessionId == nil, fleet?.hiddenFireKeeper != nil {
            return HiddenPaneSessions.fireKeeperHiddenSummary
        }
        var parts: [String] = []
        if fk.working > 0 { parts.append("\(fk.working) 个工作中") }
        if fk.waiting > 0 { parts.append("\(fk.waiting) 个待处理") }
        if !parts.isEmpty { return parts.joined(separator: "、") }
        return fk.sessionId == nil ? "未开启" : "空闲"
    }

    /// Hearth filament state for the Fire Keeper card (design-system 5.3):
    /// steady red when the Fire Keeper session itself needs you, breathing ember while anything
    /// works, idle/gone otherwise (always idle when Fire Keeper is hidden/pane-unverified, F19).
    static func fireKeeperFilamentState(_ fk: HomeModel.FireKeeper, fleet: Fleet) -> HearthFilament.State {
        if fk.sessionId == nil, fleet.hiddenFireKeeper != nil {
            return .idle
        }
        if let fkKey = fk.sessionId, let s = fleet.sessions[fkKey] {
            let needs = s.attention == .waitingOnYou || (s.attention == .unspecified && s.state == .needsYou)
            if needs { return .needs }
        }
        return fk.working > 0 ? .working : .idle
    }

    /// Machine group header summary: 「3 项目 · 2 在跑」 or 「离线」 (design-system 7.1).
    static func machineMeta(_ m: HomeModel.Machine) -> String {
        guard m.online else { return "离线" }
        var parts: [String] = []
        if !m.projects.isEmpty {
            parts.append("\(m.projects.count) 项目")
        }
        if m.working > 0 {
            parts.append("\(m.working) 个工作中")
        }
        if parts.isEmpty {
            return m.soloCount > 0 ? "\(m.soloCount) 个其他会话" : "空闲"
        }
        return parts.joined(separator: " · ")
    }

    /// One-line live subtitle for a project row on Home (design-system 7.1).
    static func projectSubtitle(_ p: HomeModel.Project, fleet: Fleet, machineId: String) -> String {
        let sessions = fleet.sessions.values.filter { s in
            s.ref.machineID == machineId
                && s.hostStatus != .notRunning
                && s.hostStatus != .paneUnverified
                && s.doneAtMs == 0
                && !s.isFireKeeper
                && (s.projectID == p.id || projectName(s) == p.name)
        }
        // Prefer an active Leader's live activity/brief line.
        if let active = sessions
            .filter({ $0.role == .leader && ($0.state == .working || $0.attention == .running) })
            .sorted(by: { $0.updatedAtMs > $1.updatedAtMs })
            .first {
            let line = active.activity.trimmed.nonEmpty ?? active.brief.now.trimmed.nonEmpty ?? active.title.trimmed.nonEmpty
            if let line { return line }
        }
        if p.runningLeaders > 0 {
            return "\(p.runningLeaders) 个任务工作中"
        }
        if let keeperKey = p.keeperSessionId, let keeper = fleet.sessions[keeperKey] {
            if keeper.state == .working {
                return keeper.activity.trimmed.nonEmpty ?? keeper.brief.now.trimmed.nonEmpty ?? "Keeper 工作中"
            }
            if let now = keeper.brief.now.trimmed.nonEmpty { return now }
        }
        if p.mark == .needs { return "待处理" }
        if p.mark == .error { return "出错" }
        if p.mark == .unread { return "新进展" }
        return "空闲"
    }

    /// Display title and "where · subtitle" for a `HomeModel.NeedRow`.
    static func needDisplay(
        _ row: HomeModel.NeedRow,
        fleet: Fleet,
        ledger: Bool,
        now: Int64 = nowMs()
    ) -> (title: String, whereLabel: String, subtitle: String) {
        if row.kind == .board {
            let env = fleet.envs[row.targetSessionId]
            let title = env.flatMap { envName($0).trimmed.nonEmpty ?? $0.envID.trimmed.nonEmpty } ?? row.targetSessionId
            let sub = row.subtitle?.trimmed.nonEmpty ?? "有待答"
            return (title, "看板", sub)
        }
        let session = fleet.sessions[row.targetSessionId]
        let title: String = {
            guard let s = session else { return row.targetSessionId }
            if s.role == .keeper {
                let pname = canonicalProjectName(for: s, fleet: fleet, ledger: ledger)
                return HNames.projectKeeper(pname)
            }
            return s.brief.goal.trimmed.nonEmpty ?? s.title.trimmed.nonEmpty ?? s.ref.sessionID
        }()
        let whereLabel: String = {
            guard let s = session else { return "其他会话" }
            let pname = canonicalProjectName(for: s, fleet: fleet, ledger: ledger)
            return pname.isEmpty ? "其他会话" : pname
        }()
        let sub: String = {
            if row.kind == .error, let t = session?.activeTrouble, t.kind == .interrupted {
                return troubleInterruptedLine(sinceMs: t.sinceMs, now: now)
            }
            return row.subtitle?.trimmed.nonEmpty ?? "待回答"
        }()
        return (title, whereLabel, sub)
    }

    private static func canonicalProjectName(for s: SessionSummary, fleet: Fleet, ledger: Bool) -> String {
        if ledger, !s.projectID.isEmpty, let name = fleet.projects[s.projectID]?.name.nonEmpty {
            return name
        }
        return projectName(s)
    }

    // MARK: - Phone v7 Task-Grouped Presentation Helpers (layout 13.10, 14.1-14.4)

    /// Full agent display name matching layout 13.10: Claude Code, Codex, Pi, Antigravity, Grok.
    static func fullAgentName(_ agent: String) -> String {
        switch agent.lowercased() {
        case "claude", "claude-code": "Claude Code"
        case "codex": "Codex"
        case "pi": "Pi"
        case "agy", "antigravity": "Antigravity"
        case "grok": "Grok"
        default: agent.isEmpty ? "Agent" : agent
        }
    }

    /// Short state word for a `HomeModel.NeedRow` (design-system 4.2, layout 13.10, 14.1):
    /// 待批准, 计划待批, 待回答, 已中断, 出错, 待处理.
    static func needStateWord(for row: HomeModel.NeedRow, in fleet: Fleet) -> String {
        switch row.kind {
        case .error:
            let session = fleet.sessions[row.targetSessionId]
            return session?.activeTrouble?.kind == .interrupted ? "已中断" : "出错"
        case .destructive:
            return "待批准"
        case .approval:
            if let ixId = row.interactionId, case .plan? = fleet.interactions[ixId]?.content {
                return "计划待批"
            }
            return "待批准"
        case .question, .escalation:
            return "待回答"
        case .worktree, .board:
            return "待处理"
        }
    }

    /// Machine ID owning a `NeedRow`, used when filtering 待处理 by a selected computer strip pill.
    static func machineId(for row: HomeModel.NeedRow, in fleet: Fleet) -> String? {
        if row.kind == .board {
            return fleet.envs[row.targetSessionId]?.machineID
        }
        return fleet.sessions[row.interactionSessionId ?? row.targetSessionId]?.ref.machineID
            ?? fleet.sessions[row.targetSessionId]?.ref.machineID
    }

    /// Filters a `NeedYou` queue to a single machine when selected in the computer strip (layout 14.1).
    static func filterNeedYou(_ needYou: HomeModel.NeedYou, machineId: String?, fleet: Fleet) -> HomeModel.NeedYou {
        guard let machineId, !machineId.isEmpty else { return needYou }
        let all = (needYou.visible + needYou.overflow).filter { Self.machineId(for: $0, in: fleet) == machineId }
        return HomeModel.NeedYou(visible: Array(all.prefix(3)), overflow: Array(all.dropFirst(3)))
    }

    /// Resolves the Task ID (if any) associated with a session key in `fleet`.
    static func taskId(forSessionKey key: String, in fleet: Fleet) -> String? {
        guard let s = fleet.sessions[key] else { return nil }
        if !s.taskID.isEmpty { return s.taskID }
        if s.role == .worker, let parent = fleet.sessions[s.parent.key] {
            if !parent.taskID.isEmpty { return parent.taskID }
            if let found = fleet.tasks.values.first(where: { $0.leaderKeys.contains(parent.ref.key) }) {
                return found.id
            }
            if parent.role == .leader { return parent.ref.key }
        }
        if let found = fleet.tasks.values.first(where: { $0.leaderKeys.contains(key) }) {
            return found.id
        }
        return s.role == .leader ? key : nil
    }

    /// Display fields for a Phone v7 `待处理` row and Decision card context line (layout 14.1, 14.4):
    /// - `title`: Worker title when from a Worker, else Task / Session title
    /// - `stateWord`: 待批准 / 计划待批 / 待回答 / 已中断 / 出错 / 待处理
    /// - `contextLine`: 「<电脑> · <任务>」 or 「<电脑> · <项目>」 or 「<电脑> · 其他会话」
    static func phoneNeedDisplay(
        _ row: HomeModel.NeedRow,
        fleet: Fleet,
        ledger: Bool
    ) -> (title: String, stateWord: String, contextLine: String) {
        let word = needStateWord(for: row, in: fleet)
        if row.kind == .board {
            let env = fleet.envs[row.targetSessionId]
            let title = env.flatMap { envName($0).trimmed.nonEmpty ?? $0.envID.trimmed.nonEmpty } ?? row.targetSessionId
            let mName = env.flatMap { fleet.machines[$0.machineID]?.name.nonEmpty ?? $0.machineID } ?? ""
            let context = mName.isEmpty ? "看板" : "\(mName) · 看板"
            return (title, word, context)
        }
        let targetSession = fleet.sessions[row.targetSessionId]
        let sourceSession = row.worker.flatMap { fleet.sessions[$0.id] }
            ?? row.interactionSessionId.flatMap { fleet.sessions[$0] }
            ?? targetSession
        let mId = sourceSession?.ref.machineID ?? targetSession?.ref.machineID ?? ""
        let machineName = fleet.machines[mId]?.name.nonEmpty ?? mId

        let title: String = {
            if let w = row.worker, let wTitle = w.title.trimmed.nonEmpty {
                return wTitle
            }
            guard let s = targetSession else { return row.targetSessionId }
            if s.role == .keeper {
                return HNames.projectKeeper(canonicalProjectName(for: s, fleet: fleet, ledger: ledger))
            }
            return s.brief.goal.trimmed.nonEmpty ?? s.title.trimmed.nonEmpty ?? s.ref.sessionID
        }()

        let taskTitle: String? = {
            let refKey = targetSession?.ref.key ?? row.targetSessionId
            guard let tid = taskId(forSessionKey: refKey, in: fleet) else { return nil }
            if let t = fleet.tasks[tid], let g = t.goal.trimmed.nonEmpty { return g }
            if let s = fleet.sessions[tid] {
                return s.brief.goal.trimmed.nonEmpty ?? s.title.trimmed.nonEmpty
            }
            return nil
        }()

        let projectLabel: String = {
            guard let s = targetSession ?? sourceSession else { return "其他会话" }
            let pname = canonicalProjectName(for: s, fleet: fleet, ledger: ledger)
            return pname.isEmpty ? "其他会话" : pname
        }()

        let secondPart: String = {
            if row.worker != nil, let taskTitle, taskTitle != title {
                return taskTitle
            }
            if let taskTitle, taskTitle != title {
                return taskTitle
            }
            return projectLabel
        }()
        let contextLine = machineName.isEmpty ? secondPart : "\(machineName) · \(secondPart)"
        return (title, word, contextLine)
    }

    /// Resolved finished task entry under a project's 「已完成 N」 disclosure (layout 14.1).
    struct FinishedTaskEntry: Identifiable, Equatable {
        let id: String
        let title: String
        let leaderSessionKey: String?
        let updatedAtMs: Int64
    }

    /// Lists finished tasks belonging to `(machineId, projectId)` in descending recency order.
    static func finishedTasks(
        for project: HomeModel.Project,
        machineId: String,
        in fleet: Fleet,
        ledger: Bool,
        owner: Bool = true,
        worktrees: Bool = true,
        trouble: Bool = true
    ) -> [FinishedTaskEntry] {
        finishedTasks(
            forProjectId: project.id,
            machineId: machineId,
            in: fleet,
            ledger: ledger,
            owner: owner,
            worktrees: worktrees,
            trouble: trouble
        )
    }

    static func finishedTasks(
        forProjectId projectId: String,
        machineId: String,
        in fleet: Fleet,
        ledger: Bool,
        owner: Bool = true,
        worktrees: Bool = true,
        trouble: Bool = true
    ) -> [FinishedTaskEntry] {
        let allNonHidden = fleet.sessions.values.filter {
            !$0.ref.sessionID.isEmpty && !$0.ref.machineID.isEmpty && $0.hostStatus != .paneUnverified
        }
        let byKey = Dictionary(uniqueKeysWithValues: allNonHidden.map { ($0.ref.key, $0) })
        let allLeaders = allNonHidden.filter { $0.role == .leader }
        let matchesProject: (SessionSummary) -> Bool = { s in
            if ledger { return s.projectID == projectId }
            return projectName(s) == projectId
        }
        let isActiveSession: (SessionSummary) -> Bool = { s in
            let archived = s.attention == .archived || (s.attention == .unspecified && s.archivedAtMs > 0)
            let finished = s.finishedAtMs > 0 || s.doneAtMs > 0 || archived
            if finished { return false }
            let running = s.hostStatus != .notRunning
            let userTroubled = trouble && s.activeTrouble.map { !$0.parentTold } == true
            let wtAsk = owner && worktrees && !running && s.hasWorktree && s.worktree.state == .ask
            return running || userTroubled || wtAsk
        }

        var entries: [FinishedTaskEntry] = []
        var claimed: Set<String> = []
        for taskId in fleet.tasks.keys.sorted() {
            guard let t = fleet.tasks[taskId] else { continue }
            var keys: [String] = []
            var seen: Set<String> = []
            for k in t.leaderKeys where byKey[k] != nil && seen.insert(k).inserted { keys.append(k) }
            for s in allLeaders where s.taskID == t.id && seen.insert(s.ref.key).inserted { keys.append(s.ref.key) }
            for k in keys { claimed.insert(k) }
            let members = keys.compactMap { byKey[$0] }
            if !members.isEmpty {
                guard !members.contains(where: isActiveSession), let primary = members.first else { continue }
                guard primary.ref.machineID == machineId,
                      matchesProject(primary) || (ledger && t.projectID == projectId) else { continue }
                let title = t.goal.trimmed.nonEmpty ?? primary.brief.goal.trimmed.nonEmpty ?? primary.title.trimmed.nonEmpty ?? t.id
                let at = max(t.updatedAtMs, members.map(\.updatedAtMs).max() ?? 0)
                entries.append(FinishedTaskEntry(id: t.id, title: title, leaderSessionKey: primary.ref.key, updatedAtMs: at))
            } else if ledger && isTaskFinished(t.state) && t.projectID == projectId,
                      let firstKey = t.leaderKeys.first,
                      firstKey.split(separator: "/").first.map(String.init) == machineId {
                let title = t.goal.trimmed.nonEmpty ?? t.id
                entries.append(FinishedTaskEntry(id: t.id, title: title, leaderSessionKey: nil, updatedAtMs: t.updatedAtMs))
            }
        }
        var grouped: [String: [SessionSummary]] = [:]
        for s in allLeaders where !claimed.contains(s.ref.key) && s.ref.machineID == machineId && matchesProject(s) {
            let gid = s.taskID.isEmpty ? s.ref.key : s.taskID
            grouped[gid, default: []].append(s)
        }
        for (gid, members) in grouped {
            guard !members.contains(where: isActiveSession), let primary = members.first else { continue }
            let title = primary.brief.goal.trimmed.nonEmpty ?? primary.title.trimmed.nonEmpty ?? primary.ref.sessionID
            let at = members.map(\.updatedAtMs).max() ?? 0
            entries.append(FinishedTaskEntry(id: gid, title: title, leaderSessionKey: primary.ref.key, updatedAtMs: at))
        }
        return entries.sorted { a, b in
            if a.updatedAtMs != b.updatedAtMs { return a.updatedAtMs > b.updatedAtMs }
            return a.id < b.id
        }
    }
}

/// Deep-link and push notification routing rules (tested directly in `BonfireTests`).
enum AppRouting {
    enum Target: Equatable {
        case session(hubId: String, key: String, openAtAsk: Bool)
        case task(hubId: String, taskId: String, initialLeaderKey: String?, openWorkerKey: String?, openAtAsk: Bool)
        case project(hubId: String, projectId: String, name: String, tab: ProjectTab)
        case spaceHome(hubId: String)
    }

    /// Resolves a `bonfire://warp/<hub>/<machine>/<env>/<session>` payload into a route target.
    static func resolveWarp(_ warp: String) -> Target? {
        let parts = warp.split(separator: "|", maxSplits: 1).map(String.init)
        guard parts.count == 2, !parts[0].isEmpty, !parts[1].isEmpty else { return nil }
        return .session(hubId: parts[0], key: parts[1], openAtAsk: false)
    }

    /// Resolves a `bonfire://project/<hub>/<projectId>?tab=...` link into a route target.
    @MainActor
    static func resolveProject(_ link: Inbox.ProjectLink, hubs: Hubs) -> Target {
        let name = hubs.hub(link.hubId)?.fleet.projects[link.projectId]?.name.nonEmpty ?? link.projectId
        return .project(hubId: link.hubId, projectId: link.projectId, name: name, tab: link.tab)
    }

    /// Maps a detail `Route` to the matching iPad sidebar `HPadDestination`.
    static func padDestination(for route: Route) -> HPadDestination? {
        switch route {
        case .project(let name, _, let hubId, let projectId, let tab):
            return .project(name: name, hubId: hubId, projectId: projectId, tab: tab)
        case .task(let hubId, let taskId, let initialLeaderKey, let openWorkerKey, _):
            return .task(hubId: hubId, taskId: taskId, initialLeaderKey: initialLeaderKey, openWorkerKey: openWorkerKey)
        case .session(let hubId, let key, let openAtAsk):
            return openAtAsk ? .ask(hubId: hubId, key: key) : .session(hubId: hubId, key: key)
        case .fireKeeper:
            return .fireKeeper
        case .solo:
            return .solo
        case .machine(let hubId, let machineId):
            return .machine(hubId: hubId, machineId: machineId)
        case .board(let hubId, let env, let column):
            return .board(hubId: hubId, envKey: env, column: column)
        case .plugins:
            return .plugins
        case .settings:
            return .settings
        default:
            return nil
        }
    }

    /// Resolves what iPad `HPadShell` should select on `onAppear` / space switch:
    /// a pending routed `nav.detail` always wins over the remembered space destination.
    @MainActor
    static func resolvePadInitialSelection(
        spaceId: String,
        nav: Navigator,
        memory: SpaceViewMemory
    ) -> HPadDestination {
        if let pending = nav.detail, let dest = padDestination(for: pending) {
            memory.setPadDestination(dest.remembered, for: spaceId)
            nav.detail = nil
            nav.path = []
            return dest
        }
        return memory.padDestination(for: spaceId)
    }

    /// Applies a resolved target to `SpaceViewMemory` and `Hubs` for compact (iPhone) or regular (iPad).
    @MainActor
    static func apply(
        _ target: Target,
        hubs: Hubs,
        memory: SpaceViewMemory,
        wide: Bool
    ) {
        switch target {
        case let .session(hubId, key, openAtAsk):
            hubs.selectSpace(hubId)
            let nav = memory.navigator(for: hubId)
            let route = Route.session(hub: hubId, key: key, openAtAsk: openAtAsk)
            if wide {
                let dest: HPadDestination = openAtAsk ? .ask(hubId: hubId, key: key) : .session(hubId: hubId, key: key)
                memory.setPadDestination(dest, for: hubId)
                nav.detail = route
            } else {
                nav.show(route)
            }
        case let .task(hubId, taskId, initialLeaderKey, openWorkerKey, openAtAsk):
            hubs.selectSpace(hubId)
            let nav = memory.navigator(for: hubId)
            let route = Route.task(
                hub: hubId,
                taskId: taskId,
                initialLeaderKey: initialLeaderKey,
                openWorkerKey: openWorkerKey,
                openAtAsk: openAtAsk
            )
            if wide {
                let dest = HPadDestination.task(
                    hubId: hubId,
                    taskId: taskId,
                    initialLeaderKey: initialLeaderKey,
                    openWorkerKey: openWorkerKey
                )
                memory.setPadDestination(dest.remembered, for: hubId)
                nav.detail = route
            } else {
                nav.show(route)
            }
        case let .project(hubId, projectId, name, tab):
            hubs.selectSpace(hubId)
            let nav = memory.navigator(for: hubId)
            let route = Route.project(name, hubId: hubId, projectId: projectId, tab: tab)
            if wide {
                memory.setPadDestination(.project(name: name, hubId: hubId, projectId: projectId, tab: tab), for: hubId)
                nav.detail = route
            } else {
                nav.show(route)
            }
        case let .spaceHome(hubId):
            if hubs.hub(hubId) != nil {
                hubs.selectSpace(hubId)
                let nav = memory.navigator(for: hubId)
                if !wide {
                    // iPhone single home is the root of the NavigationStack: pop to root so 需要你 is visible.
                    nav.path = []
                }
            }
        }
    }
}

extension Hubs {
    /// Builds (or returns the per-hub cached) shared `HomeModel` for the given space.
    /// Reuses the cached model whenever `hub.fleetRevision`, capability flags, pins,
    /// and interaction expiries have not changed.
    func homeModel(
        for hubId: String? = nil,
        hold: FleetHold? = nil,
        pinned: Set<String> = [],
        now: Int64 = Int64(Date().timeIntervalSince1970 * 1000)
    ) -> HomeModel {
        guard let h = (hubId.flatMap { hub($0) } ?? activeHub) else {
            return HomeModel(
                needYou: .init(visible: [], overflow: []),
                fireKeeper: .init(sessionId: nil, working: 0, waiting: 0),
                machines: [],
                localOverview: nil
            )
        }
        let isHeld = hold?.isHolding == true
        let f = isHeld ? hold!.fleet(h) : h.fleet
        let ledger = h.hasLedger || !f.projects.isEmpty
        let flags = CachedHomeModel.Flags(
            ledger: ledger,
            owner: h.account.role == "owner",
            worktrees: h.hasUserLeaders,
            trouble: h.hasTrouble,
            canRespond: h.account.role != "readonly"
        )
        if !isHeld,
           let cached = h.cachedHomeModels[pinned],
           cached.revision == h.fleetRevision,
           cached.flags == flags,
           cached.earliestExpiryMs.map({ now < $0 }) ?? true {
            return cached.model
        }
        let pinnedOverrides = HomeLayoutRules.pinnedOverrides(from: pinned, fleet: f, ledger: ledger)
        let model = buildHomeModel(
            f,
            now: now,
            localMachineId: nil,
            ledger: flags.ledger,
            owner: flags.owner,
            worktrees: flags.worktrees,
            trouble: flags.trouble,
            pinnedOverrides: pinnedOverrides,
            canRespond: flags.canRespond
        )
        if !isHeld {
            let earliestExpiry = f.interactions.values
                .filter { $0.state == .pending && $0.expiresAtMs > now }
                .map(\.expiresAtMs)
                .min()
            if h.cachedHomeModels.values.first?.revision != h.fleetRevision {
                h.cachedHomeModels.removeAll(keepingCapacity: true)
            }
            h.cachedHomeModels[pinned] = CachedHomeModel(
                revision: h.fleetRevision,
                flags: flags,
                pinned: pinned,
                earliestExpiryMs: earliestExpiry,
                model: model
            )
        }
        return model
    }
}
