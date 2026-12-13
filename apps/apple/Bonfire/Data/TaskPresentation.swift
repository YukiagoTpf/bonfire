import Foundation

// Platform-neutral Task Page & Worker Sheet presentation rules
// (docs/layout.md 13.1, 13.5, 13.6, 14.2; docs/multiplatform.md 3.5, 4.3).

/// Sender metadata for a left-aligned opening bubble (Keeper -> Leader or Leader -> Worker).
enum TaskOriginSender: Equatable {
    case keeper(name: String)
    case leader(name: String, agent: String)

    var displayName: String {
        switch self {
        case .keeper(let name), .leader(let name, _): name
        }
    }
}

/// One Leader tab on a multi-Leader Task page (docs/layout.md 14.2).
struct TaskLeaderTab: Equatable, Identifiable {
    let id: String
    let title: String
    let agent: String
    let mark: HomeMark
    let isWorking: Bool
    let isFinished: Bool
    let waitingForWorkers: Bool
}

/// Resolved Task view model driving `TaskPage` and `WorkerSheet` (supports both active and finished tasks).
struct TaskPageDetail: Equatable {
    let id: String
    let title: String
    let machineId: String
    let machineName: String
    let projectId: String?
    let projectName: String
    let branch: String?
    let fromKeeper: Bool
    let isFinished: Bool
    let leaders: [TaskLeaderTab]
    let allLeaderKeys: [String]
    let activeWorkers: [WorkerCardModel]
    let finishedWorkers: [WorkerCardModel]
    let workerPill: WorkerSummaryPillModel
    let memberKeys: [String]

    var allWorkers: [WorkerCardModel] { activeWorkers + finishedWorkers }

    var contextSubtitle: String {
        let parts = [machineName, projectName].filter { !$0.isEmpty }
        return parts.joined(separator: " · ")
    }

    func waitingForWorkers(selectedLeaderKey: String) -> Bool {
        guard !isFinished else { return false }
        guard let leader = leaders.first(where: { $0.id == selectedLeaderKey }) else { return false }
        return !leader.isFinished && !leader.isWorking && leader.waitingForWorkers
    }

    func worker(for key: String) -> WorkerCardModel? {
        allWorkers.first { $0.id == key }
    }

    func originSender(forLeaderKey key: String, in fleet: Fleet) -> TaskOriginSender? {
        guard let s = fleet.sessions[key], !s.userDriven, s.hasParent,
              let parent = fleet.sessions[s.parent.key], parent.role == .keeper
        else { return nil }
        let name = projectName.isEmpty ? "Keeper" : HNames.projectKeeper(projectName)
        return .keeper(name: name)
    }

    func originSender(forWorkerKey key: String, in fleet: Fleet) -> TaskOriginSender? {
        guard let w = fleet.sessions[key], w.hasParent,
              let parent = fleet.sessions[w.parent.key]
        else { return nil }
        let title = parent.brief.goal.trimmed.nonEmpty ?? parent.title.trimmed.nonEmpty ?? parent.ref.sessionID
        return .leader(name: title, agent: parent.agent)
    }

    static func resolve(
        taskId: String,
        in fleet: Fleet,
        now: Int64 = nowMs(),
        ledger: Bool = true,
        owner: Bool = true,
        worktrees: Bool = true,
        trouble: Bool = true,
        hiddenSessionKeys: Set<String> = [],
        toolCounts: [String: Int] = [:]
    ) -> TaskPageDetail? {
        let allVisible = fleet.sessions.values.filter {
            !$0.ref.sessionID.isEmpty && !$0.ref.machineID.isEmpty && $0.hostStatus != .paneUnverified
        }
        let visibleByKey = Dictionary(uniqueKeysWithValues: allVisible.map { ($0.ref.key, $0) })

        let hubTask = fleet.tasks[taskId]
        var leaderKeys: [String] = []
        var seen: Set<String> = []

        if let t = hubTask {
            for k in t.leaderKeys where visibleByKey[k] != nil && seen.insert(k).inserted {
                leaderKeys.append(k)
            }
            let extra = allVisible
                .filter { $0.role == .leader && $0.taskID == t.id && !seen.contains($0.ref.key) }
                .sorted { $0.ref.key < $1.ref.key }
            for s in extra where seen.insert(s.ref.key).inserted {
                leaderKeys.append(s.ref.key)
            }
        } else {
            let syntheticKey = taskId.hasPrefix("session:") ? String(taskId.dropFirst("session:".count)) : taskId
            if let direct = visibleByKey[syntheticKey] {
                seen.insert(direct.ref.key)
                leaderKeys.append(direct.ref.key)
            }
            let matching = allVisible
                .filter { $0.role == .leader && $0.taskID == taskId && !seen.contains($0.ref.key) }
                .sorted { $0.ref.key < $1.ref.key }
            for s in matching where seen.insert(s.ref.key).inserted {
                leaderKeys.append(s.ref.key)
            }
        }

        let allLeaderSessions = leaderKeys.compactMap { visibleByKey[$0] }
        guard let firstLeader = allLeaderSessions.first else { return nil }

        let isFinishedSession: (SessionSummary) -> Bool = { s in
            hiddenSessionKeys.contains(s.ref.key)
                || s.finishedAtMs > 0
                || s.doneAtMs > 0
                || s.attention == .archived
                || (s.attention == .unspecified && s.archivedAtMs > 0)
        }
        let isRunningSession: (SessionSummary) -> Bool = { s in
            s.hostStatus != .notRunning && s.hostStatus != .paneUnverified && s.doneAtMs == 0 && s.finishedAtMs == 0
        }
        let isUserTroubled: (SessionSummary) -> Bool = { s in
            trouble && s.activeTrouble.map { !$0.parentTold } == true
        }
        let isWorktreeAsk: (SessionSummary) -> Bool = { s in
            owner && worktrees && !isRunningSession(s) && s.hasWorktree && s.worktree.state == .ask
        }
        let isActiveLeader: (SessionSummary) -> Bool = { s in
            !isFinishedSession(s) && (isRunningSession(s) || isUserTroubled(s) || isWorktreeAsk(s))
        }

        let activeLeaders = allLeaderSessions.filter(isActiveLeader)
        let displayLeaders = activeLeaders.isEmpty ? allLeaderSessions : activeLeaders
        let primary = displayLeaders[0]
        let leaderKeySet = Set(leaderKeys)

        let workerKeys = allVisible
            .filter { w in
                w.role == .worker
                    && !hiddenSessionKeys.contains(w.ref.key)
                    && (leaderKeySet.contains(w.parent.key) || (!w.taskID.isEmpty && w.taskID == taskId))
            }
            .map(\.ref.key)
            .sorted()

        let builtWorkers = buildWorkerCards(for: workerKeys, in: fleet, now: now, trouble: trouble, toolCounts: toolCounts)
        let pendingBySession = Dictionary(
            grouping: fleet.interactions.values.filter {
                $0.state == .pending && $0.content != nil && ($0.expiresAtMs <= 0 || $0.expiresAtMs > now)
            },
            by: { $0.session.key }
        )

        let leaderTabs: [TaskLeaderTab] = displayLeaders.map { l in
            let fin = isFinishedSession(l)
            let running = isRunningSession(l)
            let isWorking = !fin && running && (l.attention == .running || ((l.attention == .team || l.attention == .unspecified) && l.state == .working))
            let ownCards = running && l.state != .offline
                ? pendingBySession[l.ref.key, default: []].filter { $0.handledBy.sessionID.isEmpty }
                : []
            let childWorkers = builtWorkers.active.filter { $0.parentLeaderKey == l.ref.key }
            let hasError = (trouble && l.activeTrouble != nil)
                || (running && l.team.failed > 0)
                || childWorkers.contains(where: { $0.mark == .error })
            let hasNeeds = !ownCards.isEmpty
                || isWorktreeAsk(l)
                || ((running || l.attention == .waitingOnYou) && (l.attention == .waitingOnYou || (l.attention == .unspecified && l.state == .needsYou)) && l.state != .offline)
                || childWorkers.contains(where: { $0.mark == .needs })
            let hasWorking = isWorking || childWorkers.contains(where: \.isWorking)
            let mark: HomeMark = {
                if fin { return .none }
                if hasError { return .error }
                if hasNeeds { return .needs }
                if hasWorking { return .working }
                if l.attention == .new || (l.attention == .unspecified && l.state == .unread) { return .unread }
                return .none
            }()
            let hasLiveChild = builtWorkers.active.contains { w in
                let owned = w.parentLeaderKey == l.ref.key || (displayLeaders.count == 1 && w.parentLeaderKey.isEmpty)
                return owned && !w.isFinished && (w.isWorking || w.mark == .needs || w.mark == .error)
            }
            let waitingWorkers = !fin && running && !isWorking && (l.waitingForWorkers || hasLiveChild)
            let tabTitle = l.brief.goal.trimmed.nonEmpty ?? l.title.trimmed.nonEmpty ?? HomeLayoutRules.fullAgentName(l.agent)
            return TaskLeaderTab(
                id: l.ref.key,
                title: tabTitle,
                agent: l.agent,
                mark: mark,
                isWorking: isWorking,
                isFinished: fin,
                waitingForWorkers: waitingWorkers
            )
        }

        let machineId = primary.ref.machineID
        let machineName = fleet.machines[machineId]?.name.nonEmpty ?? machineId
        let pid: String? = {
            if let tid = hubTask?.projectID, !tid.isEmpty { return tid }
            if ledger { return primary.projectID.nonEmpty }
            return Bonfire.projectName(primary).nonEmpty
        }()
        let pname: String = {
            if let pid, let canonical = fleet.projects[pid]?.name.nonEmpty { return canonical }
            return Bonfire.projectName(primary)
        }()
        let title = hubTask?.goal.trimmed.nonEmpty
            ?? primary.brief.goal.trimmed.nonEmpty
            ?? primary.title.trimmed.nonEmpty
            ?? firstLeader.ref.sessionID
        let branch = hubTask?.branch.trimmed.nonEmpty
            ?? displayLeaders.compactMap { $0.hasWorktree ? $0.worktree.branch.trimmed.nonEmpty : nil }.first
        let fromKeeper = displayLeaders.contains { l in
            !l.userDriven && fleet.sessions[l.parent.key]?.role == .keeper
        }
        let isFinished = hubTask?.state == .done || activeLeaders.isEmpty

        return TaskPageDetail(
            id: taskId,
            title: title,
            machineId: machineId,
            machineName: machineName,
            projectId: pid,
            projectName: pname,
            branch: branch,
            fromKeeper: fromKeeper,
            isFinished: isFinished,
            leaders: leaderTabs,
            allLeaderKeys: leaderKeys,
            activeWorkers: builtWorkers.active,
            finishedWorkers: builtWorkers.finished,
            workerPill: builtWorkers.pill,
            memberKeys: leaderKeys + workerKeys
        )
    }
}

/// Pure placement of Worker cards beneath the Leader turns that launched them (docs/layout.md 13.5).
struct TaskTurnWorkerPlacement: Equatable {
    /// Active Worker cards anchored right below a specific `turnID`.
    let activeAfterTurn: [String: [WorkerCardModel]]
    /// Active Worker cards shown at the end when no turns exist yet.
    let unplacedActive: [WorkerCardModel]
    /// Finished Workers folded into a single `[hammer] [checkmark] N` row.
    let finishedWorkers: [WorkerCardModel]
    /// Turn ID immediately after which the folded finished-Worker row appears (nil -> render at end).
    let finishedAnchorTurnId: String?

    static func place(
        turns: [Turn],
        activeWorkers: [WorkerCardModel],
        finishedWorkers: [WorkerCardModel],
        leaderKey: String,
        isSingleLeader: Bool,
        fleet: Fleet
    ) -> TaskTurnWorkerPlacement {
        let relevantActive = activeWorkers.filter {
            $0.parentLeaderKey == leaderKey || (isSingleLeader && $0.parentLeaderKey.isEmpty)
        }
        let relevantFinished = finishedWorkers.filter {
            $0.parentLeaderKey == leaderKey || (isSingleLeader && $0.parentLeaderKey.isEmpty)
        }

        let activeByKey = Dictionary(uniqueKeysWithValues: relevantActive.map { ($0.id, $0) })
        let finishedByKey = Dictionary(uniqueKeysWithValues: relevantFinished.map { ($0.id, $0) })

        var afterTurn: [String: [WorkerCardModel]] = [:]
        var placedActive: Set<String> = []
        var lastAnchorTurnId: String?

        // 1. Explicit `Turn.launchedWorkers` placements take priority.
        for turn in turns where !turn.launchedWorkers.isEmpty {
            for ref in turn.launchedWorkers {
                let key = ref.key
                if let active = activeByKey[key], placedActive.insert(key).inserted {
                    afterTurn[turn.turnID, default: []].append(active)
                    lastAnchorTurnId = turn.turnID
                } else if finishedByKey[key] != nil {
                    lastAnchorTurnId = turn.turnID
                }
            }
        }

        // 2. Any remaining active Workers of this Leader attach to the latest turn started on/before
        //    the Worker's start time (or the final turn if timestamps are unavailable).
        let remainingActive = relevantActive.filter { !placedActive.contains($0.id) }
        var unplaced: [WorkerCardModel] = []
        if turns.isEmpty {
            unplaced = remainingActive
        } else {
            let fallbackTurnId = turns.last!.turnID
            for worker in remainingActive {
                let startMs = fleet.sessions[worker.id]?.turnStartedAtMs ?? 0
                let matchedTurn: Turn? = startMs > 0
                    ? turns.last(where: { $0.startedAtMs > 0 && $0.startedAtMs <= startMs })
                    : nil
                let anchorId = matchedTurn?.turnID ?? fallbackTurnId
                afterTurn[anchorId, default: []].append(worker)
                lastAnchorTurnId = anchorId
            }
        }

        let finishedAnchor: String? = {
            guard !relevantFinished.isEmpty else { return nil }
            if let lastAnchorTurnId { return lastAnchorTurnId }
            return turns.last?.turnID
        }()

        return TaskTurnWorkerPlacement(
            activeAfterTurn: afterTurn,
            unplacedActive: unplaced,
            finishedWorkers: relevantFinished,
            finishedAnchorTurnId: finishedAnchor
        )
    }
}

/// One-line dedup link shown in a Leader's dock when the waiting/errored Worker is open in `WorkerSheet`
/// (docs/layout.md 13.5: 「写迁移脚本 · 待批准 →」 or 「回归测试 · 出错 →」).
struct OpenWorkerCardLink: Equatable {
    let workerKey: String
    let workerTitle: String
    let stateWord: String
    var isError: Bool = false
}

enum WorkerDockPartition {
    static func partition(
        items: [SessionDockItem],
        openWorkerKey: String?
    ) -> (link: OpenWorkerCardLink?, items: [SessionDockItem]) {
        guard let openWorkerKey, !openWorkerKey.isEmpty else {
            return (nil, items)
        }
        var link: OpenWorkerCardLink?
        var remaining: [SessionDockItem] = []
        for item in items {
            if case .commandError(let card) = item, card.collapsedToPointer || (card.fromWorker && card.sourceSessionId == openWorkerKey) {
                if link == nil {
                    link = OpenWorkerCardLink(
                        workerKey: card.sourceSessionId,
                        workerTitle: card.workerTitle ?? card.sourceSessionId,
                        stateWord: "出错",
                        isError: true
                    )
                }
                continue
            }
            if case .worker(let w, let ix) = item, w.ref.key == openWorkerKey {
                if link == nil {
                    let title = w.brief.goal.trimmed.nonEmpty ?? w.title.trimmed.nonEmpty ?? w.ref.sessionID
                    let word: String = switch ix.content {
                    case .plan: "计划待批"
                    case .permission: "待批准"
                    default: "待回答"
                    }
                    link = OpenWorkerCardLink(workerKey: w.ref.key, workerTitle: title, stateWord: word)
                }
                continue
            }
            remaining.append(item)
        }
        return (link, remaining)
    }
}

/// Compact `m:ss` (or `h:mm:ss`) elapsed timer formatting for Worker cards (docs/layout.md 13.5).
enum TaskTimeFormat {
    static func elapsed(ms: Int64) -> String {
        let totalSec = max(0, Int(ms / 1000))
        let h = totalSec / 3600
        let m = (totalSec % 3600) / 60
        let s = totalSec % 60
        if h > 0 {
            return String(format: "%d:%02d:%02d", h, m, s)
        }
        return String(format: "%d:%02d", m, s)
    }

    static func receiptClock(_ date: Date) -> String {
        let formatter = DateFormatter()
        formatter.dateFormat = "HH:mm"
        return formatter.string(from: date)
    }
}

/// Task-mode card headlines matching docs/layout.md 13.5:
/// - Worker card in Leader dock: 「「写迁移脚本」申请运行命令」
/// - Own card in Worker sheet: 「申请运行命令」 / 「计划待批」 / 「待回答」
enum TaskWorkerHeadline {
    static func title(for ix: Interaction, workerTitle: String?) -> String? {
        let phrase: String
        switch ix.content {
        case .permission(let p):
            let editTools = ["edit", "write", "multiedit", "notebookedit", "filechange", "apply_patch"]
            phrase = editTools.contains(p.toolName.lowercased()) ? "申请修改文件" : "申请运行命令"
        case .plan:
            phrase = "计划待批"
        case .question:
            phrase = "待回答"
        default:
            return nil
        }
        if let workerTitle, !workerTitle.isEmpty {
            return "「\(workerTitle)」\(phrase)"
        }
        return phrase
    }
}
