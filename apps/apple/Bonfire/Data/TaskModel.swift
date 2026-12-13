import Foundation

// Platform-neutral task & phone home view models shared across web, desktop, Android, and iOS
// (docs/layout.md 13, 14; docs/design-system.md 4.2, 6, 7.1-7.3; docs/multiplatform.md 4.3).
//
// `buildTaskModel` mirrors `apps/web/src/model/tasks.ts` and is validated directly against
// `testdata/task-model/vectors.json`. `buildSharedPhoneHomeModel` mirrors
// `apps/web/src/screens/main/layoutH/phoneModel.ts` (`testdata/task-model/phone-vectors.json`),
// and `buildPhoneHomeModel` passes `testdata/task-model/phone-home.json`.

// MARK: - Shared Task View Model Contract (apps/web/src/model/tasks.ts, testdata/task-model/vectors.json)

enum TaskViewState: String, Encodable, Equatable {
    case error, needs, working, new, idle, done

    var rank: Int {
        switch self {
        case .error: 0
        case .needs: 1
        case .working: 2
        case .new: 3
        case .idle: 4
        case .done: 5
        }
    }
}

enum WorkerViewState: String, Encodable, Equatable {
    case error, needs, working, stopped, done

    var rank: Int {
        switch self {
        case .error: 0
        case .needs: 1
        case .working: 2
        case .stopped: 3
        case .done: 4
        }
    }
}

enum TaskNeedKind: String, Encodable, Equatable {
    case approval, plan, question, trouble, worktree
}

struct WorkerCounts: Encodable, Equatable {
    let total: Int
    let live: Int
    let error: Int
    let needs: Int
    let working: Int
    let stopped: Int
    let done: Int
}

struct TaskWorkerEntry: Encodable, Equatable, Identifiable {
    let id: String
    let parentLeaderId: String
    let taskId: String
    let title: String
    let state: WorkerViewState
    let closed: Bool
    let live: Bool
    let elapsedSec: Int
    let latestLine: String
}

struct TaskDiff: Encodable, Equatable {
    let added: Int
    let removed: Int
}

struct TaskEntry: Encodable, Equatable, Identifiable {
    let id: String
    let projectId: String?
    let projectName: String?
    let machineId: String?
    let title: String
    let byKeeper: Bool
    let leaderIds: [String]
    let allLeaderIds: [String]
    let workers: [TaskWorkerEntry]
    let counts: WorkerCounts
    let state: TaskViewState
    let waitingForWorkers: Bool
    let branch: String?
    let diff: TaskDiff?
    let previewLine: String
    let lastActivityAt: Int64
    let done: Bool
}

struct TaskNeedEntry: Encodable, Equatable, Identifiable {
    let key: String
    let kind: TaskNeedKind
    let label: String
    let title: String
    let taskId: String?
    let taskTitle: String?
    let projectId: String?
    let sessionId: String
    let leaderId: String?
    let isWorker: Bool
    let since: Int64

    var id: String { key }
}

struct TaskModelOptions {
    var finishingTaskIds: Set<String> = []
    var finishingSessionIds: Set<String> = []
    var ledger: Bool = true
    var owner: Bool = true
    var userLeaders: Bool = true
    var trouble: Bool = true
    var fireKeeperId: String? = nil
}

struct TaskModel: Encodable, Equatable {
    let tasks: [TaskEntry]
    let doneTasks: [TaskEntry]
    let needs: [TaskNeedEntry]
}

private enum MappedAttention: Equatable {
    case waiting, new, working, quiet, archived
}

private func mappedAttention(_ s: SessionSummary) -> MappedAttention {
    switch s.attention {
    case .waitingOnYou: return .waiting
    case .new: return .new
    case .running: return .working
    case .quiet: return .quiet
    case .archived: return .archived
    case .team: return s.state == .working ? .working : .quiet
    default: break
    }
    if s.archivedAtMs > 0 || s.doneAtMs > 0 { return .archived }
    if s.state == .needsYou { return .waiting }
    if s.muted { return .quiet }
    if s.state == .working { return .working }
    if s.state == .unread { return .new }
    return .quiet
}

private func mappedUpdatedAt(_ s: SessionSummary, now: Int64) -> Int64 {
    let v = max(s.updatedAtMs, s.lastTurnEndedAtMs, s.turnStartedAtMs, s.activitySinceMs)
    return v > 0 ? v : now
}

private func mappedEnded(_ s: SessionSummary) -> Bool {
    s.hostStatus == .notRunning || s.doneAtMs > 0
}

private func mappedProjectName(_ s: SessionSummary, fleet: Fleet, ledger: Bool) -> String {
    if ledger {
        if !s.projectID.isEmpty, let name = fleet.projects[s.projectID]?.name.nonEmpty {
            return name
        }
        return !s.projectID.isEmpty ? projectName(s) : ""
    }
    return projectName(s)
}

private func mappedProjectKey(_ s: SessionSummary, fleet: Fleet, ledger: Bool) -> String? {
    if ledger {
        if !s.projectID.isEmpty { return s.projectID }
        return nil
    }
    let name = projectName(s).trimmed
    return name.isEmpty ? nil : name
}

private func taskSessionDisplayTitle(_ s: SessionSummary, fleet: Fleet, ledger: Bool) -> String {
    if s.isFireKeeper { return "Fire Keeper" }
    let project = mappedProjectName(s, fleet: fleet, ledger: ledger)
    let rawTitle = s.title.trimmed.nonEmpty
        ?? s.agentTitle.trimmed.nonEmpty
        ?? project.nonEmpty
        ?? projectName(s)
    if s.role == .keeper {
        if !project.isEmpty { return "\(project) Keeper" }
        let chosen = (s.titleByUser ? rawTitle : (s.brief.goal.trimmed.nonEmpty ?? rawTitle)).trimmed
        return chosen.isEmpty ? "Keeper" : chosen
    }
    let chosen = (s.titleByUser ? rawTitle : (s.brief.goal.trimmed.nonEmpty ?? rawTitle)).trimmed
    return chosen.isEmpty ? s.ref.key : chosen
}

private func taskSingleLinePlain(_ text: String) -> String {
    guard let line = taskSingleLine(text) else { return "" }
    return line
        .replacingOccurrences(of: "[*`#>_]", with: "", options: .regularExpression)
        .trimmingCharacters(in: .whitespacesAndNewlines)
}

private func sharedInteractionLabel(_ ix: Interaction) -> (kind: TaskNeedKind, label: String) {
    switch ix.content {
    case .permission: (.approval, "待批准")
    case .plan: (.plan, "计划待批")
    default: (.question, "待回答")
    }
}

private func sharedInteractionSummary(_ ix: Interaction) -> String {
    switch ix.content {
    case .permission(let p): return taskSingleLine(p.summary) ?? ""
    case .question(let q): return q.questions.first.flatMap { taskSingleLine($0.question) } ?? ""
    case .plan: return "计划待批"
    case .dialog(let d): return taskSingleLine(d.header.nonEmpty ?? d.question) ?? ""
    case .form(let f): return taskSingleLine(f.title.nonEmpty ?? f.message) ?? ""
    case nil: return ""
    }
}

/// Derives the shared platform-neutral `TaskModel` directly from `Fleet`, matching
/// `apps/web/src/model/tasks.ts` and passing `testdata/task-model/vectors.json`.
func buildTaskModel(
    _ fleet: Fleet,
    now: Int64,
    options: TaskModelOptions = TaskModelOptions()
) -> TaskModel {
    let finishingTaskIds = options.finishingTaskIds
    let finishingSessionIds = options.finishingSessionIds
    let ledger = options.ledger

    let isBoardSession: (SessionSummary) -> Bool = {
        fleet.envs[$0.ref.machineID + "/" + $0.ref.envID]?.board.columns.isEmpty == false
    }
    let visibleSessions = fleet.sessions.values
        .filter {
            !$0.ref.sessionID.isEmpty
                && !$0.ref.machineID.isEmpty
                && $0.hostStatus != .paneUnverified
                && !isBoardSession($0)
        }
        .sorted { taskOrder($0.ref.key, $1.ref.key) }

    let allLeaders = visibleSessions.filter { $0.role == .leader }
    let visibleWorkers = visibleSessions.filter { $0.role == .worker }
    let leaderById = Dictionary(uniqueKeysWithValues: allLeaders.map { ($0.ref.key, $0) })

    let pendingBySession: [String: [Interaction]] = Dictionary(
        grouping: fleet.interactions.values.filter { ix in
            ix.state == .pending
                && ix.content != nil
                && ix.handledBy.sessionID.isEmpty
                && (ix.expiresAtMs <= 0 || ix.expiresAtMs > now)
        },
        by: { $0.session.key }
    ).mapValues { list in
        list.sorted { a, b in
            if a.createdAtMs != b.createdAtMs { return a.createdAtMs < b.createdAtMs }
            return taskOrder(a.id, b.id)
        }
    }

    let isFinished: (SessionSummary) -> Bool = { s in
        finishingSessionIds.contains(s.ref.key)
            || s.finishedAtMs > 0
            || (s.role == .leader && s.doneAtMs > 0)
            || mappedAttention(s) == .archived
            || s.archivedAtMs > 0
    }
    let isBusy: (SessionSummary) -> Bool = { s in
        if mappedEnded(s) || s.finishedAtMs > 0 || (s.role == .leader && s.doneAtMs > 0)
            || mappedAttention(s) == .archived || s.archivedAtMs > 0 {
            return false
        }
        return mappedAttention(s) == .working || s.state == .working
    }
    let activeTroubleOf: (SessionSummary) -> Bonfire_V1_SessionTrouble? = { s in
        guard options.trouble, s.hasTrouble,
              s.trouble.kind == .stalled || s.trouble.kind == .interrupted,
              mappedAttention(s) != .archived,
              s.hostStatus != .paneUnverified
        else { return nil }
        return s.trouble
    }
    let hasUserTroubleOf: (SessionSummary) -> Bool = { s in
        guard let t = activeTroubleOf(s), !t.parentTold else { return false }
        if t.kind == .stalled { return !mappedEnded(s) && mappedAttention(s) == .waiting }
        return true
    }
    let hasWorktreeAskOf: (SessionSummary) -> Bool = { s in
        options.userLeaders && options.owner
            && mappedEnded(s)
            && mappedAttention(s) != .archived
            && s.hasWorktree
            && s.worktree.state == .ask
    }
    let sessionNeedsNow: (SessionSummary) -> Bool = { s in
        if s.hostStatus == .paneUnverified || isFinished(s) { return false }
        if hasUserTroubleOf(s) || hasWorktreeAskOf(s) { return true }
        if mappedEnded(s) { return false }
        if !pendingBySession[s.ref.key, default: []].isEmpty { return true }
        return mappedAttention(s) == .waiting || s.pendingInteractions > 0
    }
    let workerState: (SessionSummary) -> WorkerViewState = { w in
        if isFinished(w) { return .done }
        if activeTroubleOf(w)?.kind == .interrupted { return .stopped }
        if sessionNeedsNow(w) { return .needs }
        if isBusy(w) { return .working }
        return .done
    }
    let workerLatest: (SessionSummary, WorkerViewState) -> String = { w, st in
        switch st {
        case .error:
            return taskSingleLinePlain(w.lastText).nonEmpty ?? taskSingleLinePlain(w.brief.now).nonEmpty ?? "出错"
        case .needs:
            if let card = pendingBySession[w.ref.key, default: []].first {
                return sharedInteractionSummary(card).nonEmpty ?? taskSingleLine(w.brief.ask) ?? "待批准"
            }
            return taskSingleLine(w.brief.ask) ?? taskSingleLine(w.escalation.text) ?? "待批准"
        case .working:
            return taskSingleLine(w.activity)
                ?? w.recent.last.flatMap(taskSingleLine)
                ?? taskSingleLinePlain(w.brief.now)
        case .stopped:
            return ""
        case .done:
            return taskSingleLinePlain(w.lastText).nonEmpty ?? taskSingleLinePlain(w.brief.now)
        }
    }
    let workerElapsed: (SessionSummary, WorkerViewState) -> Int = { w, st in
        let updatedAt = mappedUpdatedAt(w, now: now)
        let start = w.turnStartedAtMs > 0 ? w.turnStartedAtMs : updatedAt
        let end = st == .working ? now : max(updatedAt, start)
        return max(0, Int((end - start) / 1000))
    }
    let leaderWaiting: (SessionSummary, [TaskWorkerEntry]) -> Bool = { leader, workers in
        if leader.role != .leader || mappedEnded(leader) || leader.finishedAtMs > 0
            || mappedAttention(leader) == .archived || leader.archivedAtMs > 0 {
            return false
        }
        if isBusy(leader) { return false }
        if leader.waitingForWorkers { return true }
        return workers.contains { $0.parentLeaderId == leader.ref.key && !$0.closed && $0.live }
    }
    let isKeeperStarted: (SessionSummary) -> Bool = { leader in
        if leader.userDriven { return false }
        guard !leader.parent.sessionID.isEmpty, let parent = fleet.sessions[leader.parent.key] else { return false }
        return parent.role == .keeper
    }

    struct RawGroup {
        let id: String
        let task: HubTask?
        let leaders: [SessionSummary]
    }
    var rawGroups: [RawGroup] = []
    var claimedLeaders: Set<String> = []

    for taskId in fleet.tasks.keys.sorted(by: taskOrder) {
        guard let task = fleet.tasks[taskId] else { continue }
        let orderedIds = task.leaderKeys
        var members: [SessionSummary] = []
        for lid in orderedIds {
            if let leader = leaderById[lid], claimedLeaders.insert(leader.ref.key).inserted {
                members.append(leader)
            }
        }
        let extra = allLeaders
            .filter { $0.taskID == task.id && !claimedLeaders.contains($0.ref.key) }
            .sorted { a, b in
                let ua = mappedUpdatedAt(a, now: now), ub = mappedUpdatedAt(b, now: now)
                if ua != ub { return ua < ub }
                return taskOrder(a.ref.key, b.ref.key)
            }
        for leader in extra {
            claimedLeaders.insert(leader.ref.key)
            members.append(leader)
        }
        if !members.isEmpty {
            rawGroups.append(RawGroup(id: task.id, task: task, leaders: members))
        }
    }

    for leader in allLeaders {
        guard claimedLeaders.insert(leader.ref.key).inserted else { continue }
        let sameTask: [SessionSummary] = leader.taskID.isEmpty ? [] : allLeaders
            .filter { $0.taskID == leader.taskID && !claimedLeaders.contains($0.ref.key) }
            .sorted { a, b in
                let ua = mappedUpdatedAt(a, now: now), ub = mappedUpdatedAt(b, now: now)
                if ua != ub { return ua < ub }
                return taskOrder(a.ref.key, b.ref.key)
            }
        for other in sameTask { claimedLeaders.insert(other.ref.key) }
        let gid = leader.taskID.isEmpty ? "session:\(leader.ref.key)" : leader.taskID
        rawGroups.append(RawGroup(id: gid, task: nil, leaders: [leader] + sameTask))
    }

    enum NeedPrioritySource {
        case error, destructive, approval, plan, question, escalation, trouble, worktree
    }
    func needPriority(_ source: NeedPrioritySource) -> Int {
        switch source {
        case .error, .destructive: 0
        case .approval, .plan, .question: 1
        case .escalation, .trouble, .worktree: 2
        }
    }
    struct RankedNeed {
        let priority: Int
        let entry: TaskNeedEntry
    }

    var activeTasks: [TaskEntry] = []
    var doneTasks: [TaskEntry] = []
    var needs: [RankedNeed] = []
    var coveredSessionIds: Set<String> = []

    func collectNeeds(
        session: SessionSummary,
        taskId: String? = nil,
        taskTitle: String? = nil,
        projectId: String? = nil,
        leaderId: String? = nil,
        taskDone: Bool = false
    ) {
        guard session.hostStatus != .paneUnverified, !finishingSessionIds.contains(session.ref.key) else { return }
        let finished = taskDone || isFinished(session)
        // A completed Leader can still have a worktree decision (layout 12.11), but no pending turn cards.
        let archived = mappedAttention(session) == .archived || session.archivedAtMs > 0
        let worktreeAsk = !archived && hasWorktreeAskOf(session)
        if finished && (session.role != .leader || !worktreeAsk) { return }

        let isWorker = session.role == .worker
        let baseTitle = isWorker
            ? taskSessionDisplayTitle(session, fleet: fleet, ledger: ledger)
            : (taskTitle?.nonEmpty ?? taskSessionDisplayTitle(session, fleet: fleet, ledger: ledger))
        let updatedAt = mappedUpdatedAt(session, now: now)

        func add(
            key: String,
            kind: TaskNeedKind,
            label: String,
            since: Int64,
            source: NeedPrioritySource
        ) {
            needs.append(RankedNeed(
                priority: needPriority(source),
                entry: TaskNeedEntry(
                    key: key,
                    kind: kind,
                    label: label,
                    title: baseTitle,
                    taskId: taskId,
                    taskTitle: taskTitle,
                    projectId: projectId,
                    sessionId: session.ref.key,
                    leaderId: leaderId,
                    isWorker: isWorker,
                    since: since
                )
            ))
        }

        let cards = finished ? [] : pendingBySession[session.ref.key, default: []]
        if !cards.isEmpty {
            for card in cards {
                let (kind, label) = sharedInteractionLabel(card)
                let since = card.createdAtMs > 0 ? card.createdAtMs : (session.hasEscalation && session.escalation.atMs > 0 ? session.escalation.atMs : updatedAt)
                let source: NeedPrioritySource
                if case .permission(let p) = card.content, isDestructive(p) {
                    source = .destructive
                } else {
                    switch kind {
                    case .approval: source = .approval
                    case .plan: source = .plan
                    case .question: source = .question
                    case .trouble: source = .trouble
                    case .worktree: source = .worktree
                    }
                }
                add(
                    key: "\(session.ref.key):\(card.id)",
                    kind: kind,
                    label: label,
                    since: since,
                    source: source
                )
            }
            return
        }
        if !finished && hasUserTroubleOf(session) {
            let since = (session.hasTrouble && session.trouble.sinceMs > 0) ? session.trouble.sinceMs : updatedAt
            add(
                key: "\(session.ref.key):trouble",
                kind: .trouble,
                label: "待回答",
                since: since,
                source: .trouble
            )
            return
        }
        if worktreeAsk {
            add(
                key: "\(session.ref.key):worktree",
                kind: .worktree,
                label: "待回答",
                since: updatedAt,
                source: .worktree
            )
            return
        }
        if !mappedEnded(session) && (mappedAttention(session) == .waiting || session.pendingInteractions > 0) {
            if session.role == .leader, session.hasEscalation, !session.escalation.interactionID.isEmpty,
               let ix = fleet.interactions[session.escalation.interactionID],
               let cardOwner = fleet.sessions[ix.session.key],
               cardOwner.role == .worker, cardOwner.hostStatus != .paneUnverified {
                return
            }
            let since = (session.hasEscalation && session.escalation.atMs > 0) ? session.escalation.atMs : updatedAt
            let kind: TaskNeedKind = isWorker ? .approval : .question
            let hasEsc = session.hasEscalation && (!session.escalation.text.trimmed.isEmpty || !session.escalation.interactionID.isEmpty)
            let source: NeedPrioritySource = hasEsc ? .escalation : (isWorker ? .approval : .question)
            add(
                key: "\(session.ref.key):waiting",
                kind: kind,
                label: isWorker ? "待批准" : "待回答",
                since: since,
                source: source
            )
        }
    }

    for group in rawGroups {
        let optimisticallyDone = finishingTaskIds.contains(group.id)
        let activeLeaders = optimisticallyDone ? [] : group.leaders.filter { !isFinished($0) }
        let displayLeaders = activeLeaders.isEmpty ? group.leaders : activeLeaders
        let primary = displayLeaders[0]
        let leaderSet = Set(group.leaders.map(\.ref.key))

        for l in group.leaders { coveredSessionIds.insert(l.ref.key) }
        let groupWorkers = visibleWorkers.filter { !$0.parent.sessionID.isEmpty && leaderSet.contains($0.parent.key) }
        let workerByKey = Dictionary(uniqueKeysWithValues: groupWorkers.map { ($0.ref.key, $0) })
        for w in groupWorkers { coveredSessionIds.insert(w.ref.key) }

        let workers: [TaskWorkerEntry] = groupWorkers.map { w in
            let st: WorkerViewState = optimisticallyDone ? .done : workerState(w)
            let closed = st == .done
            return TaskWorkerEntry(
                id: w.ref.key,
                parentLeaderId: w.parent.key,
                taskId: group.id,
                title: taskSessionDisplayTitle(w, fleet: fleet, ledger: ledger),
                state: st,
                closed: closed,
                live: st == .error || st == .needs || st == .working,
                elapsedSec: workerElapsed(w, st),
                latestLine: workerLatest(w, st)
            )
        }.sorted { a, b in
            if a.state.rank != b.state.rank { return a.state.rank < b.state.rank }
            let ua = mappedUpdatedAt(workerByKey[a.id]!, now: now)
            let ub = mappedUpdatedAt(workerByKey[b.id]!, now: now)
            if ua != ub { return ua > ub }
            return taskOrder(a.id, b.id)
        }

        var cErr = 0, cNeeds = 0, cWork = 0, cStop = 0, cDone = 0
        for w in workers {
            switch w.state {
            case .error: cErr += 1
            case .needs: cNeeds += 1
            case .working: cWork += 1
            case .stopped: cStop += 1
            case .done: cDone += 1
            }
        }
        let counts = WorkerCounts(
            total: workers.count,
            live: cErr + cNeeds + cWork,
            error: cErr,
            needs: cNeeds,
            working: cWork,
            stopped: cStop,
            done: cDone
        )

        let done = group.task?.state == .done || activeLeaders.isEmpty

        let openWorkerIds = Set(workers.filter { !$0.closed }.map(\.id))
        let activeWorkerSessions = groupWorkers.filter { openWorkerIds.contains($0.ref.key) }

        let state: TaskViewState = {
            if done { return .done }
            if counts.error > 0
                || group.task?.state == .failed
                || activeLeaders.contains(where: { $0.team.failed > 0 }) {
                return .error
            }
            if counts.needs > 0
                || activeWorkerSessions.contains(where: hasUserTroubleOf)
                || activeLeaders.contains(where: sessionNeedsNow) {
                return .needs
            }
            if counts.working > 0
                || activeLeaders.contains(where: { isBusy($0) || leaderWaiting($0, workers) }) {
                return .working
            }
            if activeLeaders.contains(where: { mappedAttention($0) == .new }) {
                return .new
            }
            return .idle
        }()

        let waitingForWorkers = !done && activeLeaders.contains { leaderWaiting($0, workers) }
        let projectId = group.task?.projectID.nonEmpty ?? mappedProjectKey(primary, fleet: fleet, ledger: ledger)
        let projectName = projectId.flatMap { fleet.projects[$0]?.name.nonEmpty }
            ?? mappedProjectName(primary, fleet: fleet, ledger: ledger).nonEmpty
        let machineId = primary.ref.machineID.nonEmpty
        let branch = group.task?.branch.trimmed.nonEmpty
            ?? displayLeaders.compactMap { $0.hasWorktree ? $0.worktree.branch.trimmed.nonEmpty : nil }.first

        let diff: TaskDiff? = {
            let added = displayLeaders.reduce(0) { $0 + Int($1.linesAdded) }
            let removed = displayLeaders.reduce(0) { $0 + Int($1.linesRemoved) }
            return (added + removed) > 0 ? TaskDiff(added: added, removed: removed) : nil
        }()

        let leaderMax = group.leaders.map { max(mappedUpdatedAt($0, now: now), $0.turnStartedAtMs) }.max() ?? 0
        let workerMax = groupWorkers.map { max(mappedUpdatedAt($0, now: now), $0.turnStartedAtMs) }.max() ?? 0
        let lastActivityAt = max(group.task?.updatedAtMs ?? 0, leaderMax, workerMax)
        let title = group.task?.goal.trimmed.nonEmpty ?? taskSessionDisplayTitle(primary, fleet: fleet, ledger: ledger)

        let previewLine: String = {
            if !done {
                for l in displayLeaders where !isFinished(l) {
                    if let card = pendingBySession[l.ref.key, default: []].first {
                        return sharedInteractionLabel(card).label
                    }
                }
                if isBusy(primary), let step = taskSingleLine(primary.activity) {
                    return step
                }
                let openWorkers = workers.filter { !$0.closed }
                let pressing = openWorkers.first(where: { $0.state == .error })
                    ?? openWorkers.first(where: { $0.state == .needs })
                    ?? openWorkers.first(where: { $0.state == .working })
                if let p = pressing {
                    if p.state == .needs {
                        let card = pendingBySession[p.id, default: []].first
                        let label = card.map { sharedInteractionLabel($0).label } ?? "待批准"
                        return "\(p.title) · \(label)"
                    }
                    if p.state == .error {
                        return "\(p.title) · \(p.latestLine.isEmpty ? "出错" : p.latestLine)"
                    }
                    if !p.latestLine.isEmpty { return p.latestLine }
                }
            }
            for l in displayLeaders {
                let excerpt = taskSingleLinePlain(l.lastText)
                if !excerpt.isEmpty { return excerpt }
            }
            return taskSingleLinePlain(primary.brief.now)
        }()

        let entry = TaskEntry(
            id: group.id,
            projectId: projectId,
            projectName: projectName,
            machineId: machineId,
            title: title,
            byKeeper: isKeeperStarted(primary),
            leaderIds: displayLeaders.map(\.ref.key),
            allLeaderIds: group.leaders.map(\.ref.key),
            workers: workers,
            counts: counts,
            state: state,
            waitingForWorkers: waitingForWorkers,
            branch: branch,
            diff: diff,
            previewLine: previewLine,
            lastActivityAt: lastActivityAt,
            done: done
        )

        if done {
            doneTasks.append(entry)
        } else {
            activeTasks.append(entry)
            for w in workers where !w.closed {
                if let session = workerByKey[w.id] {
                    collectNeeds(
                        session: session,
                        taskId: entry.id,
                        taskTitle: entry.title,
                        projectId: entry.projectId,
                        leaderId: w.parentLeaderId
                    )
                }
            }
        }
        if !optimisticallyDone {
            for leader in group.leaders {
                collectNeeds(
                    session: leader,
                    taskId: entry.id,
                    taskTitle: entry.title,
                    projectId: entry.projectId,
                    taskDone: done
                )
            }
        }
    }

    for session in visibleSessions where !coveredSessionIds.contains(session.ref.key) {
        if session.role == .keeper {
            collectNeeds(session: session, projectId: mappedProjectKey(session, fleet: fleet, ledger: ledger))
        } else if session.role == .unspecified || session.role == .worker || session.ref.key == options.fireKeeperId {
            collectNeeds(session: session)
        }
    }

    needs.sort { a, b in
        if a.priority != b.priority { return a.priority < b.priority }
        if a.entry.since != b.entry.since { return a.entry.since < b.entry.since }
        return taskOrder(a.entry.key, b.entry.key)
    }
    doneTasks.sort { a, b in
        if a.lastActivityAt != b.lastActivityAt { return a.lastActivityAt > b.lastActivityAt }
        return taskOrder(a.id, b.id)
    }
    activeTasks.sort { a, b in
        if a.state.rank != b.state.rank { return a.state.rank < b.state.rank }
        if a.lastActivityAt != b.lastActivityAt { return a.lastActivityAt > b.lastActivityAt }
        return taskOrder(a.id, b.id)
    }

    return TaskModel(tasks: activeTasks, doneTasks: doneTasks, needs: needs.map(\.entry))
}

// MARK: - Shared Phone Home View Model Contract (apps/web/src/screens/main/layoutH/phoneModel.ts, testdata/task-model/phone-vectors.json)

struct SharedPhoneCounts: Encodable, Equatable {
    let error: Int
    let needs: Int
    let working: Int
}

struct OtherSessionSummary: Encodable, Equatable {
    let counts: SharedPhoneCounts
    let expandedByDefault: Bool
    let previewIds: [String]
}

/// The shared contract and the native home both keep the full list for navigation.
private func groupOtherSessions(
    _ sessions: [SessionSummary], now: Int64, needs: Set<String>
) -> (ids: [String], summary: OtherSessionSummary) {
    var errors = 0, waiting = 0, working = 0
    let rows = sessions.map { s -> (id: String, rank: Int, activity: Int64) in
        let state: TaskViewState
        if s.role == .leader && s.team.failed > 0 {
            state = .error
            errors += 1
        } else if needs.contains(s.ref.key) || (!mappedEnded(s) && (mappedAttention(s) == .waiting || s.pendingInteractions > 0)) {
            state = .needs
            waiting += 1
        } else if !mappedEnded(s) && (mappedAttention(s) == .working || s.state == .working) {
            state = .working
            working += 1
        } else {
            state = .idle
        }
        return (s.ref.key, state.rank, mappedUpdatedAt(s, now: now))
    }
    let ids = rows.sorted { a, b in
        if a.rank != b.rank { return a.rank < b.rank }
        if a.activity != b.activity { return a.activity > b.activity }
        return taskOrder(a.id, b.id)
    }.map(\.id)
    return (ids, OtherSessionSummary(
        counts: SharedPhoneCounts(error: errors, needs: waiting, working: working),
        expandedByDefault: errors + waiting + working > 0,
        previewIds: Array(ids.prefix(5))
    ))
}

struct SharedPhoneNeedEntry: Encodable, Equatable, Identifiable {
    let key: String
    let kind: TaskNeedKind
    let label: String
    let title: String
    let machineId: String?
    let machineName: String
    let context: String
    let taskId: String?
    let taskTitle: String?
    let projectId: String?
    let projectName: String?
    let sessionId: String
    let leaderId: String?
    let isWorker: Bool
    let since: Int64
    let interactionId: String?
    let canAllowOnce: Bool

    var id: String { key }
}

// The shared contract and the native home use different project rows but the same layout 13.1 rule.
private struct PhoneProjectActivity<Project> {
    let project: Project
    let lastActivityAt: Int64
    let hasUnfinishedTasks: Bool
    let hasNeeds: Bool
    let hasUnread: Bool
    let keeperWorking: Bool
}

private func splitPhoneProjects<Project: Identifiable>(
    _ entries: [PhoneProjectActivity<Project>]
) -> (projects: [Project], quietProjects: [Project]) where Project.ID == String {
    let ordered = entries.sorted { a, b in
        if a.lastActivityAt != b.lastActivityAt { return a.lastActivityAt > b.lastActivityAt }
        return taskOrder(a.project.id, b.project.id)
    }
    var active: [Project] = []
    var quiet: [Project] = []
    for entry in ordered {
        if entry.hasUnfinishedTasks || entry.hasNeeds || entry.hasUnread || entry.keeperWorking {
            active.append(entry.project)
        } else {
            quiet.append(entry.project)
        }
    }
    return (active, quiet)
}

struct SharedPhoneProjectGroup: Encodable, Equatable, Identifiable {
    let id: String
    let name: String
    let machineId: String
    let pinned: Bool
    let hasUnread: Bool
    let keeperSessionId: String?
    let activeTaskIds: [String]
    let doneTaskIds: [String]
}

struct SharedPhoneMachineGroup: Encodable, Equatable, Identifiable {
    let id: String
    let name: String
    let online: Bool
    let lastSeenAt: Int64?
    let counts: SharedPhoneCounts
    let projects: [SharedPhoneProjectGroup]
    let quietProjects: [SharedPhoneProjectGroup]
    let otherSessionIds: [String]
    let otherSessionSummary: OtherSessionSummary
    let lastActivityAt: Int64
}

struct SharedPhoneFireKeeper: Encodable, Equatable {
    let sessionId: String?
    let hidden: Bool
    let state: String
}

struct SharedPhoneHomeOptions {
    var selectedMachineId: String? = nil
    var finishingTaskIds: Set<String> = []
    var finishingSessionIds: Set<String> = []
    var ledger: Bool = true
    var owner: Bool = true
    var userLeaders: Bool = true
    var trouble: Bool = true
    var connected: Bool = true
    var pinnedOverrides: [String: Bool] = [:]
}

struct SharedPhoneHomeModel: Encodable, Equatable {
    struct Needs: Encodable, Equatable {
        let visible: [SharedPhoneNeedEntry]
        let overflow: [SharedPhoneNeedEntry]
        let total: Int
    }

    let machines: [SharedPhoneMachineGroup]
    let selectedMachineId: String
    let visibleMachineIds: [String]
    let needs: Needs
    let fireKeeper: SharedPhoneFireKeeper
    let tasks: [TaskEntry]
    let doneTasks: [TaskEntry]
}

private func sharedCommandFromPermission(
    _ p: Bonfire_V1_PermissionRequest,
    via: Bonfire_V1_InteractionVia
) -> String? {
    let input = p.input.trimmingCharacters(in: .whitespacesAndNewlines)
    guard !input.isEmpty else { return nil }
    let toolLower = p.toolName.lowercased()
    let shellTool = ["bash", "shell", "exec", "command", "terminal", "run"].contains { toolLower.contains($0) }
    guard shellTool else { return nil }

    var command: String?
    if let data = input.data(using: .utf8),
       let parsed = try? JSONSerialization.jsonObject(with: data) as? [String: Any] {
        let keys: Set<String> = ["command", "cmd", "commandline", "command_line", "script", "argv"]
        let matches = parsed.filter { keys.contains($0.key.lowercased()) }
        if matches.count == 1, let value = matches.first?.value {
            if let str = value as? String {
                command = str.trimmingCharacters(in: .whitespacesAndNewlines)
            } else if let arr = value as? [String], !arr.isEmpty,
                      let encoded = try? JSONSerialization.data(withJSONObject: arr),
                      let jsonStr = String(data: encoded, encoding: .utf8) {
                command = jsonStr
            }
        }
    } else if via == .screen && input == p.summary.trimmingCharacters(in: .whitespacesAndNewlines) {
        command = input
    }
    guard let cmd = command, !cmd.isEmpty, cmd == taskSingleLine(cmd) else { return nil }
    return cmd
}

private func sharedCanAllowCardOnce(card: Interaction?, connected: Bool) -> Bool {
    guard connected, let card, case .permission(let p) = card.content else { return false }
    let destructive = p.destructive || p.options.contains(where: \.destructive)
    let once = !p.options.isEmpty
        ? p.options.contains(where: { $0.kind == "allow_once" })
        : (card.via != .runtime && p.scopes.contains(.once))
    return !destructive && once && sharedCommandFromPermission(p, via: card.via) != nil
}

private func sharedNeedContext(
    machineName: String,
    isWorker: Bool,
    taskTitle: String?,
    projectName: String?,
    isFireKeeper: Bool = false
) -> String {
    let tail: String
    if isFireKeeper {
        tail = ""
    } else if isWorker, let tt = taskTitle?.nonEmpty {
        tail = tt
    } else if let pn = projectName?.nonEmpty {
        tail = pn
    } else {
        tail = "其他会话"
    }
    if !machineName.isEmpty && !tail.isEmpty { return "\(machineName) · \(tail)" }
    return machineName.isEmpty ? tail : machineName
}

/// Derives the cross-platform Phone Home model mirroring `apps/web/src/screens/main/layoutH/phoneModel.ts`
/// on top of `buildTaskModel` and passing `testdata/task-model/phone-vectors.json`.
func buildSharedPhoneHomeModel(
    _ fleet: Fleet,
    now: Int64,
    options: SharedPhoneHomeOptions = SharedPhoneHomeOptions()
) -> SharedPhoneHomeModel {
    let finishingSessionIds = options.finishingSessionIds
    let ledger = options.ledger

    let isFinished: (SessionSummary) -> Bool = { s in
        finishingSessionIds.contains(s.ref.key)
            || s.finishedAtMs > 0
            || (s.role == .leader && s.doneAtMs > 0)
            || mappedAttention(s) == .archived
            || s.archivedAtMs > 0
    }
    let isBusy: (SessionSummary) -> Bool = { s in
        if mappedEnded(s) || s.finishedAtMs > 0 || (s.role == .leader && s.doneAtMs > 0)
            || mappedAttention(s) == .archived || s.archivedAtMs > 0 {
            return false
        }
        return mappedAttention(s) == .working || s.state == .working
    }
    let activeTroubleOf: (SessionSummary) -> Bonfire_V1_SessionTrouble? = { s in
        guard options.trouble, s.hasTrouble,
              s.trouble.kind == .stalled || s.trouble.kind == .interrupted,
              mappedAttention(s) != .archived,
              s.hostStatus != .paneUnverified
        else { return nil }
        return s.trouble
    }
    let hasUserTroubleOf: (SessionSummary) -> Bool = { s in
        guard let t = activeTroubleOf(s), !t.parentTold else { return false }
        if t.kind == .stalled { return !mappedEnded(s) && mappedAttention(s) == .waiting }
        return true
    }
    let isLiveOrUserTroubled: (SessionSummary) -> Bool = { s in
        !mappedEnded(s) || hasUserTroubleOf(s)
    }

    let orderedAllSessions = fleet.sessions.values.sorted { taskOrder($0.ref.key, $1.ref.key) }
    let liveFk = orderedAllSessions.first {
        $0.isFireKeeper && $0.hostStatus != .paneUnverified && isLiveOrUserTroubled($0)
    }
    let taskModel = buildTaskModel(
        fleet,
        now: now,
        options: TaskModelOptions(
            finishingTaskIds: options.finishingTaskIds,
            finishingSessionIds: options.finishingSessionIds,
            ledger: options.ledger,
            owner: options.owner,
            userLeaders: options.userLeaders,
            trouble: options.trouble,
            fireKeeperId: liveFk?.ref.key
        )
    )

    let isBoardSession: (SessionSummary) -> Bool = {
        fleet.envs[$0.ref.machineID + "/" + $0.ref.envID]?.board.columns.isEmpty == false
    }
    let visibleSessions = fleet.sessions.values
        .filter {
            !$0.ref.sessionID.isEmpty
                && !$0.ref.machineID.isEmpty
                && $0.hostStatus != .paneUnverified
                && !isBoardSession($0)
        }
        .sorted { taskOrder($0.ref.key, $1.ref.key) }

    let pendingBySession: [String: [Interaction]] = Dictionary(
        grouping: fleet.interactions.values.filter { ix in
            ix.state == .pending
                && ix.content != nil
                && ix.handledBy.sessionID.isEmpty
                && (ix.expiresAtMs <= 0 || ix.expiresAtMs > now)
        },
        by: { $0.session.key }
    ).mapValues { list in
        list.sorted { a, b in
            if a.createdAtMs != b.createdAtMs { return a.createdAtMs < b.createdAtMs }
            return taskOrder(a.id, b.id)
        }
    }
    let machineNameOf: (String) -> String = { mid in
        fleet.machines[mid]?.name.trimmed.nonEmpty ?? mid
    }

    final class ProjectAcc {
        let id: String
        let name: String
        let pinned: Bool
        var hasUnread = false
        var hasNeeds = false
        var keeperWorking = false
        var keeperSessionId: String?
        var activeTaskIds: [String] = []
        var doneTaskIds: [String] = []
        var lastActivityAt: Int64

        init(id: String, name: String, pinned: Bool, lastActivityAt: Int64) {
            self.id = id
            self.name = name
            self.pinned = pinned
            self.lastActivityAt = lastActivityAt
        }
    }

    final class MachineAcc {
        let id: String
        let name: String
        let online: Bool
        let lastSeenAt: Int64?
        var lastActivityAt: Int64 = 0
        var errorCount = 0
        var needsCount = 0
        var workingCount = 0
        var projects: [String: ProjectAcc] = [:]
        var otherSessions: [String: SessionSummary] = [:]

        init(id: String, name: String, online: Bool, lastSeenAt: Int64?) {
            self.id = id
            self.name = name
            self.online = online
            self.lastSeenAt = lastSeenAt
        }
    }

    var machineMap: [String: MachineAcc] = [:]
    func ensureMachine(_ id: String) -> MachineAcc {
        if let existing = machineMap[id] { return existing }
        let wire = fleet.machines[id]
        let online: Bool
        if let wire {
            online = wire.online
        } else {
            online = fleet.envs.values.contains { $0.machineID == id && $0.status == .online }
        }
        let lastSeen: Int64? = (!online && (wire?.lastSeenMs ?? 0) > 0) ? wire?.lastSeenMs : nil
        let acc = MachineAcc(id: id, name: machineNameOf(id), online: online, lastSeenAt: lastSeen)
        machineMap[id] = acc
        return acc
    }

    func ensureProject(_ machineId: String, _ projectId: String, fallbackName: String? = nil) -> ProjectAcc {
        let machine = ensureMachine(machineId)
        if let existing = machine.projects[projectId] { return existing }
        let canonical = ledger ? fleet.projects[projectId] : nil
        let name = canonical?.name.nonEmpty ?? fallbackName?.nonEmpty ?? projectId
        let pinned = options.pinnedOverrides[projectId] ?? false
        let entry = ProjectAcc(
            id: projectId,
            name: name,
            pinned: pinned,
            lastActivityAt: canonical?.createdAtMs ?? 0
        )
        machine.projects[projectId] = entry
        return entry
    }

    for mid in fleet.machines.keys.sorted(by: taskOrder) {
        _ = ensureMachine(mid)
    }
    for env in fleet.envs.values where !env.machineID.isEmpty {
        _ = ensureMachine(env.machineID)
    }
    if ledger {
        for pid in fleet.projects.keys.sorted(by: taskOrder) {
            guard let p = fleet.projects[pid] else { continue }
            for loc in p.locations where !loc.machineID.isEmpty {
                _ = ensureProject(loc.machineID, p.id, fallbackName: p.name)
            }
        }
    }

    let allTasks = taskModel.tasks + taskModel.doneTasks
    for task in allTasks {
        let firstLeader = (task.leaderIds.first ?? task.allLeaderIds.first).flatMap { fleet.sessions[$0] }
        guard let mId = task.machineId?.nonEmpty ?? firstLeader?.ref.machineID.nonEmpty else { continue }
        let machine = ensureMachine(mId)
        machine.lastActivityAt = max(machine.lastActivityAt, task.lastActivityAt)
        let pKey = task.projectId?.nonEmpty ?? task.projectName?.nonEmpty ?? ""
        let hasCanonicalProject = !pKey.isEmpty && fleet.projects[pKey] != nil
        if pKey.isEmpty || (ledger && !hasCanonicalProject) {
            if !task.done {
                for lid in task.leaderIds {
                    guard let ls = fleet.sessions[lid], !isFinished(ls), isLiveOrUserTroubled(ls) else { continue }
                    machine.otherSessions[ls.ref.key] = ls
                    if isBusy(ls) { machine.workingCount += 1 }
                }
            }
            continue
        }
        let proj = ensureProject(mId, pKey, fallbackName: task.projectName)
        proj.lastActivityAt = max(proj.lastActivityAt, task.lastActivityAt)
        if task.done {
            proj.doneTaskIds.append(task.id)
        } else {
            proj.activeTaskIds.append(task.id)
            if task.state == .new { proj.hasUnread = true }
            if task.state == .error { machine.errorCount += 1 }
            if task.state == .working || task.counts.working > 0 { machine.workingCount += 1 }
        }
    }

    var coveredLeaderOrWorker: Set<String> = []
    for t in allTasks {
        for id in t.allLeaderIds { coveredLeaderOrWorker.insert(id) }
        for w in t.workers { coveredLeaderOrWorker.insert(w.id) }
    }

    for session in visibleSessions {
        if session.isFireKeeper || session.role == .worker { continue }
        if coveredLeaderOrWorker.contains(session.ref.key) { continue }
        if isFinished(session) { continue }
        let mId = session.ref.machineID
        guard !mId.isEmpty else { continue }
        let machine = ensureMachine(mId)
        let actAt = max(mappedUpdatedAt(session, now: now), session.turnStartedAtMs)
        machine.lastActivityAt = max(machine.lastActivityAt, actAt)

        let pKey = mappedProjectKey(session, fleet: fleet, ledger: ledger)
        let hasCanonicalProject = pKey.map { fleet.projects[$0] != nil } ?? false
        let isProjectKeeper = session.role == .keeper && (ledger ? hasCanonicalProject : pKey != nil)

        if isProjectKeeper, let pKey {
            let proj = ensureProject(mId, pKey, fallbackName: mappedProjectName(session, fleet: fleet, ledger: ledger))
            proj.lastActivityAt = max(proj.lastActivityAt, actAt)
            if !mappedEnded(session) {
                if proj.keeperSessionId == nil || taskOrder(session.ref.key, proj.keeperSessionId!) {
                    proj.keeperSessionId = session.ref.key
                }
                if mappedAttention(session) == .new { proj.hasUnread = true }
                if isBusy(session) {
                    proj.keeperWorking = true
                    machine.workingCount += 1
                }
            }
            continue
        }

        if isLiveOrUserTroubled(session) {
            machine.otherSessions[session.ref.key] = session
            if isBusy(session) { machine.workingCount += 1 }
        }
    }

    func findCardForNeed(sessionId: String, needKey: String) -> Interaction? {
        let prefix = "\(sessionId):"
        guard needKey.hasPrefix(prefix) else { return nil }
        let suffix = String(needKey.dropFirst(prefix.count))
        guard suffix != "trouble" && suffix != "worktree" && suffix != "waiting" else { return nil }
        return pendingBySession[sessionId, default: []].first { $0.id == suffix }
    }

    let phoneNeeds: [SharedPhoneNeedEntry] = taskModel.needs.map { need in
        let session = fleet.sessions[need.sessionId]
        let mId = session?.ref.machineID.nonEmpty
        let mName = mId.map(machineNameOf) ?? ""
        let pName = need.projectId.flatMap { fleet.projects[$0]?.name.nonEmpty }
            ?? session.flatMap { mappedProjectName($0, fleet: fleet, ledger: ledger).nonEmpty }
        let card = findCardForNeed(sessionId: need.sessionId, needKey: need.key)
        let context = sharedNeedContext(
            machineName: mName,
            isWorker: need.isWorker,
            taskTitle: need.taskTitle,
            projectName: pName,
            isFireKeeper: session?.isFireKeeper == true
        )
        if let mId {
            let machine = ensureMachine(mId)
            machine.needsCount += 1
            let pid = need.projectId ?? session.flatMap { mappedProjectKey($0, fleet: fleet, ledger: ledger) }
            if let pid, let project = machine.projects[pid] {
                project.hasNeeds = true
                project.lastActivityAt = max(project.lastActivityAt, need.since, session?.taskActivityAt ?? 0)
            }
        }
        return SharedPhoneNeedEntry(
            key: need.key,
            kind: need.kind,
            label: need.label,
            title: need.title,
            machineId: mId,
            machineName: mName,
            context: context,
            taskId: need.taskId,
            taskTitle: need.taskTitle,
            projectId: need.projectId,
            projectName: pName,
            sessionId: need.sessionId,
            leaderId: need.leaderId,
            isWorker: need.isWorker,
            since: need.since,
            interactionId: card?.id,
            canAllowOnce: sharedCanAllowCardOnce(card: card, connected: options.connected)
        )
    }

    let hiddenFk = liveFk == nil ? orderedAllSessions.first {
        $0.isFireKeeper && $0.hostStatus == .paneUnverified && !mappedEnded($0) && mappedAttention($0) != .archived
    } : nil

    var fkState = "idle"
    if let liveFk, !isFinished(liveFk) {
        let fkBusy = liveFk.state == .working || liveFk.pendingInteractions > 0 || !liveFk.queued.isEmpty || liveFk.compacting
        if phoneNeeds.contains(where: { $0.sessionId == liveFk.ref.key }) {
            fkState = "needs"
        } else if isBusy(liveFk) || fkBusy {
            fkState = "working"
        } else if mappedAttention(liveFk) == .new {
            fkState = "unread"
        }
    }

    let sessionNeeds = Set(taskModel.needs.map(\.sessionId))
    let machines: [SharedPhoneMachineGroup] = machineMap.values
        .sorted { a, b in
            if a.online != b.online { return a.online }
            let actA = a.lastActivityAt > 0 ? a.lastActivityAt : (a.lastSeenAt ?? 0)
            let actB = b.lastActivityAt > 0 ? b.lastActivityAt : (b.lastSeenAt ?? 0)
            if actA != actB { return actA > actB }
            return taskOrder(a.id, b.id)
        }
        .map { m in
            let groups = splitPhoneProjects(m.projects.values.map { p in
                let project = SharedPhoneProjectGroup(
                    id: p.id,
                    name: p.name,
                    machineId: m.id,
                    pinned: p.pinned,
                    hasUnread: p.hasUnread,
                    keeperSessionId: p.keeperSessionId,
                    activeTaskIds: p.activeTaskIds,
                    doneTaskIds: p.doneTaskIds
                )
                return PhoneProjectActivity(
                    project: project, lastActivityAt: p.lastActivityAt,
                    hasUnfinishedTasks: !p.activeTaskIds.isEmpty, hasNeeds: p.hasNeeds,
                    hasUnread: p.hasUnread, keeperWorking: p.keeperWorking
                )
            })
            let other = groupOtherSessions(Array(m.otherSessions.values), now: now, needs: sessionNeeds)
            return SharedPhoneMachineGroup(
                id: m.id,
                name: m.name,
                online: m.online,
                lastSeenAt: m.lastSeenAt,
                counts: SharedPhoneCounts(error: m.errorCount + other.summary.counts.error, needs: m.needsCount, working: m.workingCount),
                projects: groups.projects,
                quietProjects: groups.quietProjects,
                otherSessionIds: other.ids,
                otherSessionSummary: other.summary,
                lastActivityAt: m.lastActivityAt
            )
        }

    let requested = options.selectedMachineId
    let selectedMachineId: String
    if let requested, requested != "all", machines.contains(where: { $0.id == requested }) {
        selectedMachineId = requested
    } else {
        selectedMachineId = "all"
    }
    let visibleMachineIds = selectedMachineId == "all" ? machines.map(\.id) : [selectedMachineId]

    return SharedPhoneHomeModel(
        machines: machines,
        selectedMachineId: selectedMachineId,
        visibleMachineIds: visibleMachineIds,
        needs: .init(
            visible: Array(phoneNeeds.prefix(3)),
            overflow: Array(phoneNeeds.dropFirst(3)),
            total: phoneNeeds.count
        ),
        fireKeeper: SharedPhoneFireKeeper(
            sessionId: liveFk?.ref.key,
            hidden: hiddenFk != nil,
            state: fkState
        ),
        tasks: taskModel.tasks,
        doneTasks: taskModel.doneTasks
    )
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
    let quietProjects: [PhoneProjectGroup]
    let soloCount: Int
    let soloSessionIds: [String]?
    let otherSessionSummary: OtherSessionSummary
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

/// Pure UI visibility and disclosure rules shared by Phone Home and tests
/// (docs/layout.md 13.1, 14.1).
enum PhoneHomeDisclosureRules {
    static func isMachineVisible(_ machine: PhoneMachineGroup) -> Bool {
        !machine.projects.isEmpty || !machine.quietProjects.isEmpty || machine.soloCount > 0 || !machine.online
    }

    static func quietProjectsTitle(count: Int) -> String {
        "其他项目 \(count)"
    }

    static func otherSessionsTitle(count: Int) -> String {
        "其他会话 \(count)"
    }

    static func isOtherSessionsExpanded(
        _ machine: PhoneMachineGroup,
        overrides: [String: Bool]
    ) -> Bool {
        overrides[machine.id] ?? machine.otherSessionSummary.expandedByDefault
    }

    static func showsAllOtherSessionsRow(_ machine: PhoneMachineGroup) -> Bool {
        machine.soloCount > machine.otherSessionSummary.previewIds.count
    }

    static func allOtherSessionsTitle(count: Int) -> String {
        "全部 \(count) 个其他会话"
    }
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
    var activity: [String: Int64] = [:]
    let allLeaders = allNonBoard.filter { $0.role == .leader }
    let allWorkers = allNonBoard.filter { $0.role == .worker }

    func bumpFinished(_ machineId: String, _ projectId: String, updatedAt: Int64 = 0) {
        let key = "\(machineId)|\(projectId)"
        finishedCounts[key, default: 0] += 1
        activity[key] = max(activity[key] ?? 0, updatedAt)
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
            if let pid { bumpFinished(primary.ref.machineID, pid, updatedAt: t.updatedAtMs) }
        } else if ledger && isTaskFinished(t.state) && !t.projectID.isEmpty && fleet.projects[t.projectID] != nil {
            if let firstKey = t.leaderKeys.first,
               let mid = firstKey.split(separator: "/").first.map(String.init), !mid.isEmpty {
                bumpFinished(mid, t.projectID, updatedAt: t.updatedAtMs)
            }
        }
    }

    var syntheticGroups: [String: [SessionSummary]] = [:]
    for s in allLeaders where !claimedLeaders.contains(s.ref.key) {
        let gid = s.taskID.isEmpty ? "session:\(s.ref.key)" : s.taskID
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
        // Task row counts count Workers only (docs/layout.md 13.1); the task's own state is its leading mark.
        let errCount = activeWorkers.count(where: isOwnError)
        let waitCount = activeWorkers.count(where: hasDirectWait)
        let workCount = activeWorkers.count { $0.taskRunning && $0.taskBaseMark == .working }
        let workingMemberCount = activeMembers.count { $0.taskRunning && $0.taskBaseMark == .working }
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
            workingCount: workingMemberCount,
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

    // Build PhoneNeedItems across ALL computers (never filtered by selectedMachineId; layout 14.1),
    // excluding answered/hidden items.
    let rawNeeds = (base.needYou.visible + base.needYou.overflow).filter { row in
        guard !answeredNeedKeys.contains(row.answeredKey) else { return false }
        if hiddenSessionKeys.contains(row.targetSessionId) { return false }
        if let ixKey = row.interactionSessionId, hiddenSessionKeys.contains(ixKey) { return false }
        if let tid = HomeLayoutRules.taskId(forSessionKey: row.targetSessionId, in: fleet), hiddenTaskIds.contains(tid) {
            return false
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

    // Include completed work when ordering the quiet section. The base home omits archived sessions.
    var busyKeepers: Set<String> = []
    var pendingProjects: Set<String> = []
    for s in allNonBoard where s.role == .leader || s.role == .worker || s.role == .keeper {
        guard let pid = projectIdOf(s) else { continue }
        let key = "\(s.ref.machineID)|\(pid)"
        activity[key] = max(activity[key] ?? 0, s.taskActivityAt)
        if s.role == .keeper && s.taskRunning && !s.taskFinished && !hiddenSessionKeys.contains(s.ref.key)
            && (s.taskBaseMark == .working || s.state == .working) {
            busyKeepers.insert(key)
        }
    }
    for row in rawNeeds where row.kind != .board {
        guard let session = fleet.sessions[row.targetSessionId], let pid = projectIdOf(session) else { continue }
        let key = "\(session.ref.machineID)|\(pid)"
        pendingProjects.insert(key)
        activity[key] = max(activity[key] ?? 0, row.since, session.taskActivityAt)
    }

    // Build computer groups matching `base.machines` order (online recent first, offline last).
    let sessionNeeds = Set(rawNeeds.filter { $0.kind != .board }.map(\.targetSessionId))
    let machineGroups: [PhoneMachineGroup] = base.machines.compactMap { m in
        if let selectedMachineId, !selectedMachineId.isEmpty, m.id != selectedMachineId {
            return nil
        }
        let entries: [PhoneProjectActivity<PhoneProjectGroup>] = m.projects.map { p in
            let mpKey = "\(m.id)|\(p.id)"
            let tasks = (tasksByMachineProject[mpKey] ?? []).sorted { a, b in
                if a.mark != b.mark { return a.mark < b.mark }
                if a.activityAtMs != b.activityAtMs { return a.activityAtMs > b.activityAtMs }
                return taskOrder(a.id, b.id)
            }
            let fin = finishedCounts[mpKey] ?? 0
            // Project shows unread ink dot whenever its Keeper or any active task is unread (layout 13.1).
            let hasUnread = p.keeperState == .unread || tasks.contains(where: { $0.mark == .unread })
            let project = PhoneProjectGroup(
                id: p.id,
                name: p.name,
                pinned: p.pinned,
                mark: p.mark,
                hasUnread: hasUnread,
                keeperSessionId: p.keeperSessionId,
                tasks: tasks,
                finishedTaskCount: fin > 0 ? fin : nil
            )
            let createdAt = ledger ? fleet.projects[p.id]?.createdAtMs ?? 0 : 0
            return PhoneProjectActivity(
                project: project,
                lastActivityAt: max(createdAt, activity[mpKey] ?? 0, tasks.map(\.activityAtMs).max() ?? 0),
                hasUnfinishedTasks: !tasks.isEmpty, hasNeeds: pendingProjects.contains(mpKey),
                hasUnread: hasUnread, keeperWorking: busyKeepers.contains(mpKey)
            )
        }
        let groups = splitPhoneProjects(entries)
        let solo = (m.soloSessionIds ?? []).compactMap { key in
            hiddenSessionKeys.contains(key) ? nil : fleet.sessions[key]
        }
        let other = groupOtherSessions(solo, now: now, needs: sessionNeeds)
        let lastSeen = fleet.machines[m.id]?.lastSeenMs ?? 0
        return PhoneMachineGroup(
            id: m.id,
            name: m.name,
            online: m.online,
            lastSeenMs: lastSeen > 0 ? lastSeen : nil,
            errors: m.errors ?? 0,
            waiting: m.waiting,
            working: m.working,
            projects: groups.projects,
            quietProjects: groups.quietProjects,
            soloCount: other.ids.count,
            soloSessionIds: other.ids.isEmpty ? nil : other.ids,
            otherSessionSummary: other.summary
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
/// Counts total tool calls recorded across a session's turns
/// (matches `workerToolCount` in `PhoneWorkerCard.tsx` and `sessionToolCount` in `taskModel.ts`).
func sessionToolCount(turns: [Turn]) -> Int {
    turns.reduce(0) { total, turn in
        if turn.hasStats, turn.stats.tools > 0 {
            return total + Int(turn.stats.tools)
        }
        let stepTools = turn.steps.reduce(0) { sum, step in
            guard step.kind == .tools else { return sum }
            let tallySum = step.tools.reduce(0) { $0 + Int($1.count) }
            return sum + (tallySum > 0 ? tallySum : Int(step.count))
        }
        return total + stepTools
    }
}

/// Lightweight observed cache of loaded session tool counts so Worker cards show
/// exact tool call counts once a Worker's turns have synced.
@Observable
final class SessionToolCountStore {
    static let shared = SessionToolCountStore()
    private(set) var counts: [String: Int] = [:]

    func record(key: String, turns: [Turn]) {
        let count = sessionToolCount(turns: turns)
        if count > 0, counts[key] != count {
            counts[key] = count
        }
    }
}

func buildWorkerCards(
    for workerKeys: [String],
    in fleet: Fleet,
    now: Int64,
    trouble: Bool = true,
    toolCounts: [String: Int] = [:]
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
            if isWorking {
                return s.turnStartedAtMs > 0 ? max(0, now - s.turnStartedAtMs) : nil
            }
            if s.turnStartedAtMs > 0 {
                let end = max(s.lastTurnEndedAtMs, s.updatedAtMs, s.finishedAtMs, s.turnStartedAtMs)
                let diff = end - s.turnStartedAtMs
                return diff >= 1000 ? diff : nil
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
            toolCount: toolCounts[key].flatMap { $0 > 0 ? $0 : nil },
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
        for p in m.projects + m.quietProjects {
            if let found = p.tasks.first(where: { $0.id == taskId }) {
                return found
            }
        }
    }
    return nil
}
