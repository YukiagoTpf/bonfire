import Foundation

// Platform-neutral presentation models for the task-oriented phone UI
// (docs/layout.md 13, 14; docs/design-system.md 4.2, 6, 7.1-7.3; docs/multiplatform.md 3.5, 4).
//
// Single source for task rules will align with `testdata/task-model/vectors.json`
// once desktop slice 1 merges, and phone-home view-model cases live in
// `testdata/agent-ui/phone-home.json` so React and Swift verify identical outputs.

/// Registered SF Symbols from docs/multiplatform.md §3.5 and docs/ui-guidelines.md §1.9.
/// Use these constants instead of ad-hoc `systemName:` literals.
nonisolated enum BonfireSymbol {
    // docs/multiplatform.md §3.5
    static let newTask = "square.and.pencil"
    static let worker = "hammer"
    static let subagent = "person.2"
    static let teamInternal = "person.3"
    static let keeper = "shield"
    static let fireKeeper = "flame"
    static let finish = "checkmark.circle"
    static let toolCalls = "wrench.adjustable"
    static let duration = "clock"
    static let stepRead = "doc.text"
    static let stepSearch = "magnifyingglass"
    static let stepEdit = "pencil.line"
    static let stepRun = "terminal"
    static let changes = "plus.forwardslash.minus"
    static let otherSessions = "circle.dashed"
    static let back = "chevron.left"

    // docs/ui-guidelines.md §1.9 + basic directional/chrome glyphs (§3.4)
    static let computer = "desktopcomputer"
    static let project = "folder"
    static let projectFilled = "folder.fill"
    static let more = "ellipsis.circle"
    static let morePlain = "ellipsis"
    static let add = "plus"
    static let close = "xmark"
    static let send = "arrow.up"
    static let stop = "stop.fill"
    static let done = "checkmark"
    static let alert = "exclamationmark.triangle.fill"
    static let branch = "arrow.triangle.branch"
    static let settings = "gearshape"
    static let chevronRight = "chevron.right"
    static let chevronDown = "chevron.down"
    static let photo = "photo"
    static let inspector = "sidebar.right"
}

// MARK: - Phone Home & Task View Models (platform-neutral, JSON-testable)

struct PhoneTaskItem: Encodable, Equatable, Identifiable {
    let id: String
    let title: String
    let machineId: String
    let projectId: String
    let projectName: String
    let mark: HomeMark
    let fromKeeper: Bool
    let waitingForWorkers: Bool
    let leaderSessionIds: [String]
    let workerSessionIds: [String]?
    let errors: Int
    let waiting: Int
    let working: Int
    let activityAtMs: Int64
    let preview: String?
    let branch: String?
}

struct PhoneProjectGroup: Encodable, Equatable, Identifiable {
    let id: String
    let name: String
    let pinned: Bool
    let mark: HomeMark
    let hasUnread: Bool
    let keeperSessionId: String?
    let tasks: [PhoneTaskItem]
    let finishedTaskCount: Int?
}

struct PhoneMachineGroup: Encodable, Equatable, Identifiable {
    let id: String
    let name: String
    let online: Bool
    let lastSeenMs: Int64?
    let errors: Int
    let waiting: Int
    let working: Int
    let projects: [PhoneProjectGroup]
    let soloCount: Int
    let soloSessionIds: [String]?
}

struct PhoneNeedItem: Encodable, Equatable, Identifiable {
    let id: String
    let targetSessionId: String
    let machineId: String
    let taskId: String?
    let title: String
    let stateWord: String
    let contextLine: String
    let kind: HomeModel.NeedKind
    let since: Int64
    let canAllowOnce: Bool
    let interactionId: String?
    let interactionSessionId: String?
    let worker: HomeModel.Worker?
}

struct PhoneHomeModel: Encodable, Equatable {
    struct Needs: Encodable, Equatable {
        let total: Int
        let visible: [PhoneNeedItem]
        let overflow: [PhoneNeedItem]
    }

    let needs: Needs
    let fireKeeper: HomeModel.FireKeeper
    let machines: [PhoneMachineGroup]
}

// MARK: - Worker Card & Summary Pill View Models (layout 13.5, 13.6, 14.2)

struct WorkerCardModel: Encodable, Equatable, Identifiable {
    let id: String
    let title: String
    let agent: String
    let agentName: String
    let model: String?
    let effort: String?
    let mark: HomeMark
    let stateWord: String
    let isWorking: Bool
    let isFinished: Bool
    let isInterrupted: Bool
    let toolCount: Int?
    let elapsedMs: Int64?
    let subtitle: String?
    let parentLeaderKey: String
    let parentLeaderTitle: String?
}

struct WorkerSummaryPillModel: Encodable, Equatable {
    let total: Int
    let errors: Int
    let waiting: Int
    let working: Int
    let done: Int

    var isEmpty: Bool { total == 0 }
    var allDone: Bool { total > 0 && done == total && errors == 0 && waiting == 0 && working == 0 }
}

// MARK: - Pure Derivation Functions

private func taskOrder(_ a: String, _ b: String) -> Bool {
    a.utf16.lexicographicallyPrecedes(b.utf16)
}

private func taskSingleLine(_ text: String) -> String? {
    let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
    return trimmed.prefix { !$0.isNewline }.trimmingCharacters(in: .whitespaces).nonEmpty
}

private extension SessionSummary {
    var taskRunning: Bool { hostStatus != .notRunning && hostStatus != .paneUnverified && doneAtMs == 0 && finishedAtMs == 0 }
    var taskArchived: Bool { attention == .archived || (attention == .unspecified && archivedAtMs > 0) }
    var taskFinished: Bool { finishedAtMs > 0 || doneAtMs > 0 || taskArchived }
    var taskWaiting: Bool { attention == .waitingOnYou || (attention == .unspecified && state == .needsYou) }
    var taskUpdated: Int64 {
        updatedAtMs != 0 ? updatedAtMs : lastTurnEndedAtMs != 0 ? lastTurnEndedAtMs : turnStartedAtMs
    }
    var taskActivityAt: Int64 { max(taskUpdated, lastTurnEndedAtMs, turnStartedAtMs, activitySinceMs) }
    var taskBaseMark: HomeMark {
        if attention == .running || ((attention == .team || attention == .unspecified) && state == .working) {
            return .working
        }
        if attention == .new || (attention == .unspecified && state == .unread) { return .unread }
        return .none
    }
    var taskDisplayTitle: String {
        taskSingleLine(brief.goal) ?? taskSingleLine(title) ?? ref.sessionID
    }
}

private struct TaskPreviewCandidate {
    let priority: Int
    let since: Int64
    let key: String
    let text: String

    static func before(_ a: Self, _ b: Self) -> Bool {
        if a.priority != b.priority { return a.priority < b.priority }
        if a.since != b.since { return a.since < b.since }
        return taskOrder(a.key, b.key)
    }
}

private func taskCardStateWord(_ card: Interaction) -> String {
    switch card.content {
    case .plan: "计划待批"
    case .permission: "待批准"
    case .question, .dialog, .form, nil: "待回答"
    }
}

private func taskCardPriority(_ card: Interaction) -> Int {
    switch card.content {
    case .permission(let p): isDestructive(p) ? 0 : 1
    case .plan, .question, .dialog, .form, nil: 1
    }
}

private func deriveTaskPreview(
    activeLeaders: [SessionSummary],
    activeWorkers: [SessionSummary],
    fleet: Fleet,
    pendingBySession: [String: [Interaction]],
    owner: Bool,
    worktrees: Bool,
    troubleEnabled: Bool,
    workingCount: Int,
    waitingForWorkers: Bool
) -> String? {
    let members = activeLeaders + activeWorkers
    var candidates: [TaskPreviewCandidate] = []
    let prefix: (SessionSummary, String) -> String = { s, word in
        s.role == .worker ? "\(s.taskDisplayTitle) · \(word)" : word
    }

    for s in members {
        let key = s.ref.key
        let live = s.taskRunning
        let trouble = troubleEnabled ? s.activeTrouble : nil
        if let trouble {
            let word = trouble.kind == .interrupted ? "已中断" : "出错"
            candidates.append(.init(
                priority: 0,
                since: trouble.sinceMs == 0 ? s.taskUpdated : trouble.sinceMs,
                key: key,
                text: prefix(s, word)
            ))
        }
        let userCards = live && s.state != .offline
            ? pendingBySession[key, default: []].filter { $0.handledBy.sessionID.isEmpty }
            : []
        for card in userCards {
            candidates.append(.init(
                priority: taskCardPriority(card),
                since: card.createdAtMs == 0 ? s.taskUpdated : card.createdAtMs,
                key: key,
                text: prefix(s, taskCardStateWord(card))
            ))
        }
        let esc = s.escalation
        let plainAsk = s.hasEscalation && esc.interactionID.isEmpty && !esc.text.trimmed.isEmpty
        let unresolvedEsc = !esc.interactionID.isEmpty && fleet.interactions[esc.interactionID] == nil
        if plainAsk || unresolvedEsc {
            let from = fleet.sessions[esc.from.key]
            let source = (from?.role == .worker && from?.hostStatus != .paneUnverified) ? from! : s
            candidates.append(.init(
                priority: HomeModel.NeedKind.escalation.priority,
                since: esc.atMs == 0 ? s.taskUpdated : esc.atMs,
                key: source.ref.key,
                text: prefix(source, "待回答")
            ))
        }
        let worktree = owner && worktrees && !live && s.hasWorktree && s.worktree.state == .ask
        if worktree {
            candidates.append(.init(
                priority: HomeModel.NeedKind.worktree.priority,
                since: s.taskUpdated,
                key: key,
                text: prefix(s, WorktreeRules.needYouQuestion)
            ))
        }
        let fallback = (live || s.attention == .waitingOnYou) && s.taskWaiting && s.state != .offline
            && userCards.isEmpty && trouble == nil && !plainAsk && esc.interactionID.isEmpty && !worktree
        if fallback {
            candidates.append(.init(
                priority: HomeModel.NeedKind.question.priority,
                since: s.taskUpdated,
                key: key,
                text: prefix(s, "待回答")
            ))
        }
    }

    if let best = candidates.min(by: TaskPreviewCandidate.before) {
        return best.text
    }

    if workingCount > 0 {
        let byRecent: (SessionSummary, SessionSummary) -> Bool = { a, b in
            if a.taskActivityAt != b.taskActivityAt { return a.taskActivityAt > b.taskActivityAt }
            return taskOrder(a.ref.key, b.ref.key)
        }
        let workingLeaders = activeLeaders.filter { $0.taskRunning && $0.taskBaseMark == .working }.sorted(by: byRecent)
        let workingWorkers = activeWorkers.filter { $0.taskRunning && $0.taskBaseMark == .working }.sorted(by: byRecent)
        for s in workingLeaders + workingWorkers {
            if let line = taskSingleLine(s.activity) ?? taskSingleLine(s.brief.now) {
                return line
            }
        }
        if waitingForWorkers { return "在等 Worker" }
    }

    if waitingForWorkers { return "在等 Worker" }

    let latestLeaders = activeLeaders.sorted { a, b in
        if a.taskActivityAt != b.taskActivityAt { return a.taskActivityAt > b.taskActivityAt }
        return taskOrder(a.ref.key, b.ref.key)
    }
    for s in latestLeaders {
        if let line = taskSingleLine(s.brief.outcome) ?? taskSingleLine(s.lastText) ?? taskSingleLine(s.brief.now) {
            return line
        }
    }
    return nil
}

/// Builds the platform-neutral Phone v7 Home view model (docs/layout.md 14.1, docs/multiplatform.md 4.3).
/// Composes on top of `buildHomeModel` for machine ordering, attention rows, and solo sessions,
/// and derives computer -> project -> task grouping from `fleet`.
func buildPhoneHomeModel(
    _ fleet: Fleet,
    now: Int64,
    ledger: Bool = true,
    owner: Bool = true,
    worktrees: Bool = true,
    trouble: Bool = true,
    pinnedOverrides: [String: Bool] = [:],
    canRespond: Bool = true,
    selectedMachineId: String? = nil,
    hiddenTaskIds: Set<String> = [],
    hiddenSessionKeys: Set<String> = [],
    answeredNeedKeys: Set<String> = []
) -> PhoneHomeModel {
    let base = buildHomeModel(
        fleet,
        now: now,
        localMachineId: nil,
        ledger: ledger,
        owner: owner,
        worktrees: worktrees,
        trouble: trouble,
        pinnedOverrides: pinnedOverrides,
        canRespond: canRespond
    )

    let allNonHidden = fleet.sessions.values.filter {
        !$0.ref.sessionID.isEmpty && !$0.ref.machineID.isEmpty && $0.hostStatus != .paneUnverified
    }
    let isBoardSession: (SessionSummary) -> Bool = {
        fleet.envs[$0.ref.machineID + "/" + $0.ref.envID]?.board.columns.isEmpty == false
    }
    let allNonBoard = allNonHidden.filter { !isBoardSession($0) }
    let allNonBoardByKey = Dictionary(uniqueKeysWithValues: allNonBoard.map { ($0.ref.key, $0) })
    let pendingInteractions = fleet.interactions.values.filter {
        $0.state == .pending && $0.content != nil && ($0.expiresAtMs <= 0 || $0.expiresAtMs > now)
    }
    let pendingBySession = Dictionary(grouping: pendingInteractions, by: { $0.session.key })

    let isUserTroubled: (SessionSummary) -> Bool = { s in
        trouble && s.activeTrouble.map { !$0.parentTold } == true
    }
    let isWorktreeAsk: (SessionSummary) -> Bool = { s in
        owner && worktrees && !s.taskRunning && s.hasWorktree && s.worktree.state == .ask
    }
    let isActiveMember: (SessionSummary) -> Bool = { s in
        !hiddenSessionKeys.contains(s.ref.key)
            && !s.taskFinished
            && (s.taskRunning || isUserTroubled(s) || isWorktreeAsk(s))
    }
    let isOwnError: (SessionSummary) -> Bool = { s in
        guard trouble, let t = s.activeTrouble else { return false }
        return s.role == .worker || !t.parentTold
    }
    let hasDirectWait: (SessionSummary) -> Bool = { s in
        let key = s.ref.key
        let live = s.taskRunning
        let userCards = live && s.state != .offline
            ? pendingBySession[key, default: []].filter { $0.handledBy.sessionID.isEmpty }
            : []
        if !userCards.isEmpty { return true }
        if isWorktreeAsk(s) { return true }
        let esc = s.escalation
        let plainAsk = s.hasEscalation && esc.interactionID.isEmpty && !esc.text.trimmed.isEmpty
        let unresolvedEsc = !esc.interactionID.isEmpty && fleet.interactions[esc.interactionID] == nil
        if plainAsk || unresolvedEsc { return true }
        let hasTrouble = trouble && s.activeTrouble != nil
        return (live || s.attention == .waitingOnYou) && s.taskWaiting && s.state != .offline
            && !hasTrouble && esc.interactionID.isEmpty
    }
    let sessionMark: (SessionSummary) -> HomeMark = { s in
        if isOwnError(s) || (s.taskRunning && s.team.failed > 0) { return .error }
        if hasDirectWait(s) { return .needs }
        if s.taskRunning { return s.taskBaseMark }
        return .none
    }
    let projectIdOf: (SessionSummary) -> String? = { s in
        let key = ledger ? s.projectID : projectName(s)
        if !key.isEmpty && (!ledger || fleet.projects[key] != nil) { return key }
        guard s.role == .worker, let parent = fleet.sessions[s.parent.key] else { return nil }
        let inherited = ledger ? parent.projectID : projectName(parent)
        return !inherited.isEmpty && (!ledger || fleet.projects[inherited] != nil) ? inherited : nil
    }
    let projectNameOf: (String) -> String = { pid in
        ledger ? (fleet.projects[pid]?.name.nonEmpty ?? pid) : pid
    }

    struct TaskBucket {
        let id: String
        let hubTask: HubTask?
        let activeLeaders: [SessionSummary]
        let allLeaderKeys: [String]
    }
    var activeBuckets: [TaskBucket] = []
    var claimedLeaders: Set<String> = []
    var finishedCounts: [String: Int] = [:] // "machineId|projectId" -> count
    let allLeaders = allNonBoard.filter { $0.role == .leader }
    let allWorkers = allNonBoard.filter { $0.role == .worker }

    func bumpFinished(_ machineId: String, _ projectId: String) {
        finishedCounts["\(machineId)|\(projectId)", default: 0] += 1
    }

    for taskId in fleet.tasks.keys.sorted(by: taskOrder) {
        guard let t = fleet.tasks[taskId] else { continue }
        var prefixKeys: [String] = []
        var extraKeys: [String] = []
        var seen: Set<String> = []
        for k in t.leaderKeys where allNonBoardByKey[k] != nil && seen.insert(k).inserted {
            prefixKeys.append(k)
        }
        for s in allLeaders where s.taskID == t.id {
            if seen.insert(s.ref.key).inserted { extraKeys.append(s.ref.key) }
        }
        extraKeys.sort(by: taskOrder)
        let leaderKeys = prefixKeys + extraKeys
        for k in leaderKeys { claimedLeaders.insert(k) }
        let members = leaderKeys.compactMap { allNonBoardByKey[$0] }
        let activeLeaders = hiddenTaskIds.contains(t.id) ? [] : members.filter(isActiveMember)
        if !activeLeaders.isEmpty {
            activeBuckets.append(.init(id: t.id, hubTask: t, activeLeaders: activeLeaders, allLeaderKeys: leaderKeys))
        } else if !members.isEmpty {
            let primary = members[0]
            let pid = projectIdOf(primary) ?? (ledger && !t.projectID.isEmpty && fleet.projects[t.projectID] != nil ? t.projectID : nil)
            if let pid { bumpFinished(primary.ref.machineID, pid) }
        } else if ledger && isTaskFinished(t.state) && !t.projectID.isEmpty && fleet.projects[t.projectID] != nil {
            if let firstKey = t.leaderKeys.first,
               let mid = firstKey.split(separator: "/").first.map(String.init), !mid.isEmpty {
                bumpFinished(mid, t.projectID)
            }
        }
    }

    var syntheticGroups: [String: [SessionSummary]] = [:]
    for s in allLeaders where !claimedLeaders.contains(s.ref.key) {
        let gid = s.taskID.isEmpty ? s.ref.key : s.taskID
        syntheticGroups[gid, default: []].append(s)
    }
    for gid in syntheticGroups.keys.sorted(by: taskOrder) {
        let members = syntheticGroups[gid, default: []].sorted { taskOrder($0.ref.key, $1.ref.key) }
        let activeLeaders = hiddenTaskIds.contains(gid) ? [] : members.filter(isActiveMember)
        if !activeLeaders.isEmpty {
            activeBuckets.append(.init(id: gid, hubTask: nil, activeLeaders: activeLeaders, allLeaderKeys: members.map(\.ref.key)))
        } else if let primary = members.first, let pid = projectIdOf(primary) {
            bumpFinished(primary.ref.machineID, pid)
        }
    }

    var tasksByMachineProject: [String: [PhoneTaskItem]] = [:]
    for bucket in activeBuckets {
        let primary = bucket.activeLeaders[0]
        let machineId = primary.ref.machineID
        guard let pid = projectIdOf(primary) else { continue }
        let leaderKeySet = Set(bucket.allLeaderKeys)
        let sortedWorkers = allWorkers
            .filter { w in
                !hiddenSessionKeys.contains(w.ref.key)
                    && (leaderKeySet.contains(w.parent.key) || (!w.taskID.isEmpty && w.taskID == bucket.id))
            }
            .sorted { a, b in
                let aa = isActiveMember(a), bb = isActiveMember(b)
                if aa != bb { return aa }
                let ma = aa ? sessionMark(a) : .none
                let mb = bb ? sessionMark(b) : .none
                if ma != mb { return ma < mb }
                if a.taskActivityAt != b.taskActivityAt { return a.taskActivityAt > b.taskActivityAt }
                return taskOrder(a.ref.key, b.ref.key)
            }
        let activeWorkers = sortedWorkers.filter(isActiveMember)
        let activeMembers = bucket.activeLeaders + activeWorkers
        var taskMark = HomeMark.none
        for m in activeMembers { taskMark = min(taskMark, sessionMark(m)) }
        let fromKeeper = bucket.activeLeaders.contains { l in
            !l.userDriven && fleet.sessions[l.parent.key]?.role == .keeper
        }
        var errCount = activeMembers.count(where: isOwnError)
        if errCount == 0 {
            errCount = bucket.activeLeaders.filter(\.taskRunning).reduce(0) { $0 + Int($1.team.failed) }
        }
        let waitCount = activeMembers.count(where: hasDirectWait)
        let workCount = activeMembers.count { $0.taskRunning && $0.taskBaseMark == .working }
        let anyLeaderWorking = bucket.activeLeaders.contains { $0.taskRunning && $0.taskBaseMark == .working }
        let anyWorkerWorking = activeWorkers.contains { $0.taskRunning && $0.taskBaseMark == .working }
        let waitingForWorkers = !anyLeaderWorking && (
            bucket.activeLeaders.contains { $0.taskRunning && $0.waitingForWorkers } || anyWorkerWorking
        )
        let memberMaxAt = (bucket.activeLeaders + sortedWorkers).map(\.taskActivityAt).max() ?? 0
        let activityAt = max(bucket.hubTask?.updatedAtMs ?? 0, memberMaxAt)
        let title = (bucket.hubTask.flatMap { taskSingleLine($0.goal) }) ?? primary.taskDisplayTitle
        let branch = bucket.hubTask?.branch.trimmed.nonEmpty
            ?? bucket.activeLeaders.compactMap { $0.hasWorktree ? $0.worktree.branch.trimmed.nonEmpty : nil }.first
        let preview = deriveTaskPreview(
            activeLeaders: bucket.activeLeaders,
            activeWorkers: activeWorkers,
            fleet: fleet,
            pendingBySession: pendingBySession,
            owner: owner,
            worktrees: worktrees,
            troubleEnabled: trouble,
            workingCount: workCount,
            waitingForWorkers: waitingForWorkers
        )
        let item = PhoneTaskItem(
            id: bucket.id,
            title: title,
            machineId: machineId,
            projectId: pid,
            projectName: projectNameOf(pid),
            mark: taskMark,
            fromKeeper: fromKeeper,
            waitingForWorkers: waitingForWorkers,
            leaderSessionIds: bucket.activeLeaders.map(\.ref.key),
            workerSessionIds: sortedWorkers.isEmpty ? nil : sortedWorkers.map(\.ref.key),
            errors: errCount,
            waiting: waitCount,
            working: workCount,
            activityAtMs: activityAt,
            preview: preview,
            branch: branch
        )
        tasksByMachineProject["\(machineId)|\(pid)", default: []].append(item)
    }

    // Build PhoneNeedItems across computers (or filtered to selectedMachineId), excluding answered/hidden items.
    let rawNeeds = (base.needYou.visible + base.needYou.overflow).filter { row in
        guard !answeredNeedKeys.contains(row.answeredKey) else { return false }
        if hiddenSessionKeys.contains(row.targetSessionId) { return false }
        if let ixKey = row.interactionSessionId, hiddenSessionKeys.contains(ixKey) { return false }
        if let tid = HomeLayoutRules.taskId(forSessionKey: row.targetSessionId, in: fleet), hiddenTaskIds.contains(tid) {
            return false
        }
        if let selectedMachineId, !selectedMachineId.isEmpty {
            return HomeLayoutRules.machineId(for: row, in: fleet) == selectedMachineId
        }
        return true
    }
    let needItems: [PhoneNeedItem] = rawNeeds.map { row in
        let disp = HomeLayoutRules.phoneNeedDisplay(row, fleet: fleet, ledger: ledger)
        let mid = HomeLayoutRules.machineId(for: row, in: fleet) ?? ""
        let tid = row.kind == .board ? nil : HomeLayoutRules.taskId(forSessionKey: row.targetSessionId, in: fleet)
        return PhoneNeedItem(
            id: row.decisionId,
            targetSessionId: row.targetSessionId,
            machineId: mid,
            taskId: tid,
            title: disp.title,
            stateWord: disp.stateWord,
            contextLine: disp.contextLine,
            kind: row.kind,
            since: row.since,
            canAllowOnce: row.canAllowOnce,
            interactionId: row.interactionId,
            interactionSessionId: row.interactionSessionId,
            worker: row.worker
        )
    }

    // Build computer groups matching `base.machines` order (online recent first, offline last).
    let machineGroups: [PhoneMachineGroup] = base.machines.compactMap { m in
        if let selectedMachineId, !selectedMachineId.isEmpty, m.id != selectedMachineId {
            return nil
        }
        let projects: [PhoneProjectGroup] = m.projects.map { p in
            let mpKey = "\(m.id)|\(p.id)"
            let tasks = (tasksByMachineProject[mpKey] ?? []).sorted { a, b in
                if a.mark != b.mark { return a.mark < b.mark }
                if a.activityAtMs != b.activityAtMs { return a.activityAtMs > b.activityAtMs }
                return taskOrder(a.id, b.id)
            }
            let fin = finishedCounts[mpKey] ?? 0
            let hasUnread = p.keeperState == .unread || (tasks.isEmpty && p.mark == .unread)
            return PhoneProjectGroup(
                id: p.id,
                name: p.name,
                pinned: p.pinned,
                mark: p.mark,
                hasUnread: hasUnread,
                keeperSessionId: p.keeperSessionId,
                tasks: tasks,
                finishedTaskCount: fin > 0 ? fin : nil
            )
        }
        let soloIds = (m.soloSessionIds ?? []).filter { !hiddenSessionKeys.contains($0) }
        let lastSeen = fleet.machines[m.id]?.lastSeenMs ?? 0
        return PhoneMachineGroup(
            id: m.id,
            name: m.name,
            online: m.online,
            lastSeenMs: lastSeen > 0 ? lastSeen : nil,
            errors: m.errors ?? 0,
            waiting: m.waiting,
            working: m.working,
            projects: projects,
            soloCount: soloIds.count,
            soloSessionIds: soloIds.isEmpty ? nil : soloIds
        )
    }

    return PhoneHomeModel(
        needs: .init(
            total: needItems.count,
            visible: Array(needItems.prefix(3)),
            overflow: Array(needItems.dropFirst(3))
        ),
        fireKeeper: base.fireKeeper,
        machines: machineGroups
    )
}

/// Builds platform-neutral Worker card view models for a Task (docs/layout.md 13.5, 13.6, 14.2).
/// Active Workers are ordered: error -> waiting -> working -> interrupted -> unread -> idle;
/// finished Workers come after active Workers.
func buildWorkerCards(
    for workerKeys: [String],
    in fleet: Fleet,
    now: Int64,
    trouble: Bool = true
) -> (active: [WorkerCardModel], finished: [WorkerCardModel], pill: WorkerSummaryPillModel) {
    let pendingBySession = Dictionary(
        grouping: fleet.interactions.values.filter {
            $0.state == .pending && $0.content != nil && ($0.expiresAtMs <= 0 || $0.expiresAtMs > now)
        },
        by: { $0.session.key }
    )
    var active: [(rank: Int, activityAt: Int64, model: WorkerCardModel)] = []
    var finished: [(activityAt: Int64, model: WorkerCardModel)] = []
    var errCount = 0
    var waitCount = 0
    var workCount = 0
    var doneCount = 0

    for key in workerKeys {
        guard let s = fleet.sessions[key], s.hostStatus != .paneUnverified else { continue }
        let isFinished = s.taskFinished || (!s.taskRunning && !(trouble && s.activeTrouble != nil))
        let tr = trouble ? s.activeTrouble : nil
        let isInterrupted = tr?.kind == .interrupted
        let isError = tr != nil && !isInterrupted
        let cards = s.taskRunning && s.state != .offline ? pendingBySession[key, default: []] : []
        let userCards = cards.filter { $0.handledBy.sessionID.isEmpty }
        let isWaiting = !userCards.isEmpty || (s.taskRunning && s.taskWaiting && s.state != .offline && tr == nil)
        let isWorking = s.taskRunning && s.taskBaseMark == .working && !isWaiting && tr == nil

        let mark: HomeMark
        let stateWord: String
        let rank: Int
        if isFinished {
            mark = .none
            stateWord = "已完成"
            rank = 10
            doneCount += 1
        } else if isError {
            mark = .error
            stateWord = "出错"
            rank = 0
            errCount += 1
        } else if isWaiting {
            mark = .needs
            stateWord = userCards.first.map(taskCardStateWord) ?? "待回答"
            rank = 1
            waitCount += 1
        } else if isWorking {
            mark = .working
            stateWord = "工作中"
            rank = 2
            workCount += 1
        } else if isInterrupted {
            mark = .none
            stateWord = "已中断"
            rank = 3
        } else if s.taskBaseMark == .unread {
            mark = .unread
            stateWord = "新进展"
            rank = 4
        } else {
            mark = .none
            stateWord = "空闲"
            rank = 5
        }

        let subtitle: String? = {
            if let card = userCards.first {
                switch card.content {
                case .permission(let p):
                    return taskSingleLine(p.summary) ?? taskSingleLine(card.title)
                case .plan(let p):
                    return taskSingleLine(p.planMarkdown) ?? taskSingleLine(card.title)
                case .question(let q):
                    return q.questions.first.flatMap { taskSingleLine($0.question) } ?? taskSingleLine(card.title)
                default:
                    return taskSingleLine(card.title)
                }
            }
            if isWorking {
                return taskSingleLine(s.activity) ?? taskSingleLine(s.brief.now)
            }
            return taskSingleLine(s.brief.outcome) ?? taskSingleLine(s.lastText) ?? taskSingleLine(s.brief.now)
        }()

        let elapsed: Int64? = {
            if isWorking, s.turnStartedAtMs > 0 { return max(0, now - s.turnStartedAtMs) }
            if s.turnStartedAtMs > 0, s.lastTurnEndedAtMs >= s.turnStartedAtMs {
                return s.lastTurnEndedAtMs - s.turnStartedAtMs
            }
            return nil
        }()

        let parentLeader = fleet.sessions[s.parent.key]
        let model = WorkerCardModel(
            id: key,
            title: s.taskDisplayTitle,
            agent: s.agent,
            agentName: HomeLayoutRules.fullAgentName(s.agent),
            model: s.model.trimmed.nonEmpty,
            effort: s.effort.trimmed.nonEmpty,
            mark: mark,
            stateWord: stateWord,
            isWorking: isWorking,
            isFinished: isFinished,
            isInterrupted: isInterrupted,
            toolCount: nil,
            elapsedMs: elapsed,
            subtitle: subtitle,
            parentLeaderKey: s.parent.key,
            parentLeaderTitle: parentLeader?.taskDisplayTitle
        )
        if isFinished {
            finished.append((s.taskActivityAt, model))
        } else {
            active.append((rank, s.taskActivityAt, model))
        }
    }

    let sortedActive = active.sorted { a, b in
        if a.rank != b.rank { return a.rank < b.rank }
        if a.activityAt != b.activityAt { return a.activityAt > b.activityAt }
        return taskOrder(a.model.id, b.model.id)
    }.map(\.model)
    let sortedFinished = finished.sorted { a, b in
        if a.activityAt != b.activityAt { return a.activityAt > b.activityAt }
        return taskOrder(a.model.id, b.model.id)
    }.map(\.model)
    let pill = WorkerSummaryPillModel(
        total: sortedActive.count + sortedFinished.count,
        errors: errCount,
        waiting: waitCount,
        working: workCount,
        done: doneCount
    )
    return (sortedActive, sortedFinished, pill)
}

/// Resolves a single `PhoneTaskItem` directly from `fleet` by `taskId` (used by `TaskPage`).
func resolvePhoneTask(
    taskId: String,
    in fleet: Fleet,
    now: Int64,
    ledger: Bool = true,
    owner: Bool = true,
    worktrees: Bool = true,
    trouble: Bool = true
) -> PhoneTaskItem? {
    let model = buildPhoneHomeModel(
        fleet,
        now: now,
        ledger: ledger,
        owner: owner,
        worktrees: worktrees,
        trouble: trouble
    )
    for m in model.machines {
        for p in m.projects {
            if let found = p.tasks.first(where: { $0.id == taskId }) {
                return found
            }
        }
    }
    return nil
}
