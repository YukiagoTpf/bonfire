import Foundation

/// Presentation seam for a parent session's children (Smith -> Leaders, Leader -> Workers).
/// Kept behind a small enum + single entry view so another presentation can replace it.
enum ChildrenStyle: Equatable {
    case summarySheet
}

enum SessionChildRole: Equatable {
    case leader
    case worker
}

/// Unified status mark across children lists and dispatch lines (docs/layout.md 12.1).
enum SessionMarkState: Int, Comparable, Equatable {
    case asks = 0
    case error = 1
    case working = 2
    case unseen = 3
    case idle = 4
    case ended = 5

    static func < (lhs: SessionMarkState, rhs: SessionMarkState) -> Bool {
        lhs.rawValue < rhs.rawValue
    }

    var spokenWord: String {
        switch self {
        case .asks: "待处理"
        case .error: "出错了"
        case .working: "工作中"
        case .unseen: "做完未看"
        case .idle: "空闲"
        case .ended: "已完成"
        }
    }

    static func mostPressing<S: Sequence>(_ states: S) -> SessionMarkState where S.Element == SessionMarkState {
        var best: SessionMarkState?
        var sawEnded = false
        for s in states {
            if s == .ended {
                sawEnded = true
                continue
            }
            if let current = best {
                if s < current { best = s }
            } else {
                best = s
            }
        }
        return best ?? (sawEnded ? .ended : .idle)
    }
}

struct SessionChildItem: Identifiable, Equatable {
    let session: HubSession
    let markState: SessionMarkState
    let subtitle: String
    let workersCount: Int
    let canStop: Bool
    let usesStopTeam: Bool

    var id: String { session.id }
    var title: String { session.goal }
}

struct SessionChildrenSummary: Equatable {
    let role: SessionChildRole
    let text: String
    let markState: SessionMarkState
    let waiting: [SessionChildItem]
    let active: [SessionChildItem]
    let unseen: [SessionChildItem]
    let finished: [SessionChildItem]
    let totalCount: Int

    var spoken: String { "\(text)，\(markState.spokenWord)" }
}

struct SmithDispatchPlacement: Equatable, Identifiable {
    let leader: HubSession
    let markState: SessionMarkState
    /// The Smith's turn the Leader was opened in: the line comes right
    /// after it (docs/layout.md 12.1); nil when before the first turn.
    let afterTurnID: String?

    var id: String { leader.id }
}

struct TurnFileEditSummary: Equatable, Identifiable {
    let path: String
    let added: Int
    let removed: Int

    var id: String { path }
}

enum AskScrollTarget: Equatable {
    case card(id: String)
    case briefAsk
    case worktreeAsk
}

enum SessionChildren {
    static func summarize(
        parent: HubSession,
        allSessions: [HubSession],
        fleet: Fleet,
        isOwner: Bool = false,
        canSteer: Bool = false,
        capsFor: (SessionSummary) -> EnvCaps = { _ in .all }
    ) -> SessionChildrenSummary? {
        let childRole: SessionChildRole
        let expectedRole: SessionRole
        switch parent.role {
        case .keeper:
            childRole = .leader
            expectedRole = .leader
        case .leader:
            childRole = .worker
            expectedRole = .worker
        default:
            return nil
        }

        let parentKey = parent.hubId + "|" + parent.session.ref.key
        let children = allSessions.filter { $0.parentID == parentKey && $0.role == expectedRole }
        guard !children.isEmpty else { return nil }

        var waiting: [SessionChildItem] = []
        var active: [SessionChildItem] = []
        var unseen: [SessionChildItem] = []
        var finished: [SessionChildItem] = []

        for child in children {
            let item = buildItem(
                child: child,
                childRole: childRole,
                allSessions: allSessions,
                fleet: fleet,
                isOwner: isOwner,
                canSteer: canSteer,
                caps: capsFor(child.session)
            )
            switch item.markState {
            case .asks, .error:
                waiting.append(item)
            case .working, .idle:
                active.append(item)
            case .unseen:
                unseen.append(item)
            case .ended:
                finished.append(item)
            }
        }

        waiting.sort(by: waitingOrder)
        active.sort(by: activeOrder)
        unseen.sort(by: updatedOrder)
        finished.sort(by: finishedOrder)

        let markState = SessionMarkState.mostPressing((waiting + active + unseen + finished).map(\.markState))
        let text = summaryText(
            role: childRole,
            waitingCount: waiting.count,
            active: active,
            unseenCount: unseen.count,
            finishedCount: finished.count
        )

        return SessionChildrenSummary(
            role: childRole,
            text: text,
            markState: markState,
            waiting: waiting,
            active: active,
            unseen: unseen,
            finished: finished,
            totalCount: children.count
        )
    }

    static func placeDispatches(
        leaders: [HubSession],
        turns: [Turn],
        tasks: [String: HubTask],
        allSessions: [HubSession],
        fleet: Fleet
    ) -> [SmithDispatchPlacement] {
        guard !leaders.isEmpty else { return [] }

        let taskByLeader: [String: HubTask] = Dictionary(
            tasks.values
                .filter { !$0.leaderSessionID.isEmpty }
                .map { ($0.leaderSessionID, $0) },
            uniquingKeysWith: { first, second in
                first.createdAtMs >= second.createdAtMs ? first : second
            }
        )

        let stamped: [(leader: HubSession, atMs: Int64)] = leaders.map { leader in
            let task = taskByLeader[leader.session.ref.key]
            let atMs = dispatchTimeMs(for: leader.session, task: task)
            return (leader, atMs)
        }
        .sorted { lhs, rhs in
            if lhs.atMs != rhs.atMs { return lhs.atMs < rhs.atMs }
            return lhs.leader.id < rhs.leader.id
        }

        return stamped.map { entry in
            let state = markStateForLeader(entry.leader, allSessions: allSessions, fleet: fleet)
            return SmithDispatchPlacement(leader: entry.leader, markState: state,
                                          afterTurnID: matchingTurnID(atMs: entry.atMs, in: turns))
        }
    }

    // MARK: - Private helpers

    private static func buildItem(
        child: HubSession,
        childRole: SessionChildRole,
        allSessions: [HubSession],
        fleet: Fleet,
        isOwner: Bool,
        canSteer: Bool,
        caps: EnvCaps
    ) -> SessionChildItem {
        let isDone = isChildFinished(child)
        let workers = childRole == .leader
            ? allSessions.filter { $0.role == .worker && $0.parentID == child.id }
            : []
        let liveWorkers = workers.filter { !isChildFinished($0) }
        let workersCount: Int
        if childRole == .leader {
            if !liveWorkers.isEmpty {
                workersCount = liveWorkers.count
            } else if !isDone && child.session.hasTeam {
                workersCount = Int(child.session.team.workers)
            } else {
                workersCount = 0
            }
        } else {
            workersCount = 0
        }

        let markState: SessionMarkState
        let waitingWorker: HubSession?
        if isDone {
            markState = .ended
            waitingWorker = nil
        } else if childRole == .leader {
            let foundWorker = liveWorkers.first { isSessionAsking($0, fleet: fleet) }
            waitingWorker = foundWorker
            if isSessionAsking(child, fleet: fleet) || foundWorker != nil {
                markState = .asks
            } else if child.state == .working {
                markState = .working
            } else if child.session.team.failed > 0 || liveWorkers.contains(where: { $0.session.team.failed > 0 }) {
                markState = .error
            } else if child.attention == .new || child.state == .unread {
                markState = .unseen
            } else {
                markState = .idle
            }
        } else {
            waitingWorker = nil
            if isSessionAsking(child, fleet: fleet) {
                markState = .asks
            } else if child.state == .working {
                markState = .working
            } else if child.session.team.failed > 0 {
                markState = .error
            } else if child.state == .unread || child.attention == .new {
                markState = .unseen
            } else {
                markState = .idle
            }
        }

        let subtitle = childSubtitle(
            child: child,
            childRole: childRole,
            markState: markState,
            waitingWorker: waitingWorker,
            fleet: fleet
        )

        let usesStopTeam = child.role == .leader && canSteer
        let canStop = !isDone && isOwner && caps.end && (child.role == .leader ? (canSteer || child.state != .working) : true)

        return SessionChildItem(
            session: child,
            markState: markState,
            subtitle: subtitle,
            workersCount: workersCount,
            canStop: canStop,
            usesStopTeam: usesStopTeam
        )
    }

    private static func isChildFinished(_ s: HubSession) -> Bool {
        !s.running || s.attention == .archived || s.session.archivedAtMs > 0 || s.session.doneAtMs > 0
    }

    private static func isSessionAsking(_ s: HubSession, fleet: Fleet) -> Bool {
        if s.waitsOnYou || s.state == .needsYou || s.session.pendingInteractions > 0 { return true }
        if s.session.hasEscalation {
            let esc = s.session.escalation
            if !esc.text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || !esc.interactionID.isEmpty {
                return true
            }
        }
        return pendingInteraction(for: s, fleet: fleet) != nil
    }

    private static func pendingInteraction(for s: HubSession, fleet: Fleet) -> Interaction? {
        fleet.interactions.values
            .filter {
                $0.state == .pending
                    && $0.session.key == s.session.ref.key
                    && (!$0.hasHandledBy || $0.handledBy.key.isEmpty)
            }
            .sorted { $0.createdAtMs < $1.createdAtMs }
            .first
    }

    private static func markStateForLeader(
        _ leader: HubSession,
        allSessions: [HubSession],
        fleet: Fleet
    ) -> SessionMarkState {
        if isChildFinished(leader) { return .ended }
        let liveWorkers = allSessions.filter { $0.role == .worker && $0.parentID == leader.id && !isChildFinished($0) }
        if isSessionAsking(leader, fleet: fleet) || liveWorkers.contains(where: { isSessionAsking($0, fleet: fleet) }) {
            return .asks
        }
        if leader.state == .working { return .working }
        if leader.session.team.failed > 0 { return .error }
        if leader.attention == .new || leader.state == .unread { return .unseen }
        return .idle
    }

    private static func childSubtitle(
        child: HubSession,
        childRole: SessionChildRole,
        markState: SessionMarkState,
        waitingWorker: HubSession?,
        fleet: Fleet
    ) -> String {
        switch markState {
        case .asks:
            if childRole == .leader, let w = waitingWorker {
                let q = askSummary(for: child, fleet: fleet)
                    ?? askSummary(for: w, fleet: fleet)
                    ?? w.nowLine
                if q.isEmpty { return "\(w.goal)（Worker）" }
                return "\(w.goal)（Worker）：\(q)"
            }
            if childRole == .leader,
               child.session.hasEscalation,
               child.session.escalation.hasFrom,
               let asker = fleet.sessions[child.session.escalation.from.key],
               asker.role == .worker
            {
                let workerTitle = HubSession(hubId: child.hubId, session: asker, machine: child.machine).goal
                let q = askSummary(for: child, fleet: fleet) ?? child.nowLine
                return q.isEmpty ? "\(workerTitle)（Worker）" : "\(workerTitle)（Worker）：\(q)"
            }
            return askSummary(for: child, fleet: fleet) ?? child.nowLine
        case .error:
            if child.session.team.failed > 0 {
                return "有 \(child.session.team.failed) 个 Worker 出错"
            }
            return child.nowLine
        case .ended:
            let outcome = child.session.brief.outcome.trimmingCharacters(in: .whitespacesAndNewlines)
            if !outcome.isEmpty { return outcome }
            return child.nowLine.isEmpty ? "已结束" : child.nowLine
        case .working, .unseen, .idle:
            let nowText = child.nowLine
            if !nowText.isEmpty && nowText != child.goal { return nowText }
            let raw = firstLine(preview(child.session.lastText))
            return raw == child.goal ? "" : raw
        }
    }

    private static func askSummary(for s: HubSession, fleet: Fleet) -> String? {
        if s.session.hasEscalation {
            let esc = s.session.escalation.text.trimmingCharacters(in: .whitespacesAndNewlines)
            if !esc.isEmpty { return esc }
        }
        if let card = pendingInteraction(for: s, fleet: fleet) {
            let line = cardLine(card).trimmingCharacters(in: .whitespacesAndNewlines)
            if !line.isEmpty { return line }
        }
        let briefAsk = s.session.brief.ask.trimmingCharacters(in: .whitespacesAndNewlines)
        return briefAsk.isEmpty ? nil : briefAsk
    }

    private static func summaryText(
        role: SessionChildRole,
        waitingCount: Int,
        active: [SessionChildItem],
        unseenCount: Int,
        finishedCount: Int
    ) -> String {
        let noun = role == .leader ? "Leader" : "Worker"
        let workingCount = active.filter { $0.markState == .working }.count
        let liveCount = waitingCount + active.count + unseenCount

        guard liveCount > 0 else {
            return "已完成 \(finishedCount) 个 \(noun)"
        }

        if role == .leader {
            if waitingCount > 0 {
                return "\(liveCount) 个 \(noun) · \(waitingCount) 个待处理"
            }
            if workingCount > 0 && unseenCount == 0 && workingCount == liveCount {
                return "\(workingCount) 个 \(noun) 工作中"
            }
            if workingCount > 0 {
                return "\(liveCount) 个 \(noun) · \(workingCount) 个工作中"
            }
            if unseenCount > 0 {
                return "\(liveCount) 个 \(noun) · \(unseenCount) 个做完未看"
            }
            return "\(liveCount) 个 \(noun)"
        } else {
            if workingCount > 0 && waitingCount > 0 {
                return "\(workingCount) 个 \(noun) 工作中 · \(waitingCount) 个待处理"
            }
            if workingCount > 0 {
                return "\(workingCount) 个 \(noun) 工作中"
            }
            if waitingCount > 0 {
                return "\(waitingCount) 个 \(noun) 待处理"
            }
            if unseenCount > 0 {
                return "\(liveCount) 个 \(noun) · \(unseenCount) 个做完未看"
            }
            return "\(liveCount) 个 \(noun)"
        }
    }

    private static func waitingOrder(_ a: SessionChildItem, _ b: SessionChildItem) -> Bool {
        if a.markState != b.markState { return a.markState < b.markState }
        let au = a.session.session.updatedAtMs
        let bu = b.session.session.updatedAtMs
        if au != bu { return au > bu }
        return a.id < b.id
    }

    private static func activeOrder(_ a: SessionChildItem, _ b: SessionChildItem) -> Bool {
        if a.markState != b.markState { return a.markState < b.markState }
        let at = a.session.session.turnStartedAtMs > 0 ? a.session.session.turnStartedAtMs : a.session.session.updatedAtMs
        let bt = b.session.session.turnStartedAtMs > 0 ? b.session.session.turnStartedAtMs : b.session.session.updatedAtMs
        if at != bt { return at > bt }
        return a.id < b.id
    }

    private static func updatedOrder(_ a: SessionChildItem, _ b: SessionChildItem) -> Bool {
        let au = a.session.session.updatedAtMs
        let bu = b.session.session.updatedAtMs
        if au != bu { return au > bu }
        return a.id < b.id
    }

    private static func finishedOrder(_ a: SessionChildItem, _ b: SessionChildItem) -> Bool {
        let ad = a.session.session.doneAtMs > 0 ? a.session.session.doneAtMs : a.session.session.updatedAtMs
        let bd = b.session.session.doneAtMs > 0 ? b.session.session.doneAtMs : b.session.session.updatedAtMs
        if ad != bd { return ad > bd }
        return a.id < b.id
    }

    /// When the Smith opened the Leader. The hub stamps the task when the
    /// Leader joins the team, inside the Smith's turn that ran the spawn.
    /// Without a task (a hub without the ledger) no field says it: the
    /// earliest time known of the Leader, each of which comes after it.
    private static func dispatchTimeMs(for s: SessionSummary, task: HubTask?) -> Int64 {
        if let task, task.createdAtMs > 0 { return task.createdAtMs }
        var known = [s.turnStartedAtMs, s.doneAtMs, s.updatedAtMs]
        if s.lastTurnEndedAtMs > 0, s.lastTurnDurationMs > 0 {
            known.append(s.lastTurnEndedAtMs - s.lastTurnDurationMs)
        }
        return known.filter { $0 > 0 }.min() ?? 0
    }

    /// The last turn that started by `atMs`: the Smith's turn that ran the
    /// spawn, or the one before the Leader came while the Smith was idle.
    /// Nil before the first turn; the last when the time is not known.
    static func matchingTurnID(atMs: Int64, in turns: [Turn]) -> String? {
        guard atMs > 0 else { return turns.last?.turnID }
        guard let first = turns.first(where: { $0.startedAtMs > 0 }) else { return turns.last?.turnID }
        guard atMs >= first.startedAtMs else { return nil }
        return turns.last { $0.startedAtMs > 0 && $0.startedAtMs <= atMs }?.turnID
    }
}

enum SessionInspectorRules {
    static func hasRecordedEdits(session: SessionSummary, turns: [Turn]) -> Bool {
        session.editedFiles > 0
            || session.linesAdded > 0
            || session.linesRemoved > 0
            || turns.contains { !$0.edits.isEmpty }
    }

    static func mergedTurnEdits(_ turns: [Turn]) -> [TurnFileEditSummary] {
        var order: [String] = []
        var totals: [String: (added: Int, removed: Int)] = [:]
        for turn in turns {
            for edit in turn.edits {
                let p = edit.path
                guard !p.isEmpty else { continue }
                if totals[p] == nil { order.append(p) }
                let prev = totals[p] ?? (0, 0)
                totals[p] = (prev.added + Int(edit.linesAdded), prev.removed + Int(edit.linesRemoved))
            }
        }
        return order.map { path in
            let t = totals[path] ?? (0, 0)
            return TurnFileEditSummary(path: path, added: t.added, removed: t.removed)
        }
    }

    static func canInspect(
        session: SessionSummary?,
        turns: [Turn],
        fleet: Fleet,
        hasCanonicalProject: Bool
    ) -> Bool {
        guard let session else { return false }
        return (!session.background.isEmpty && fleet.supportsBackgroundTasks(session))
            || canInspectChanges(session: session, turns: turns, hasCanonicalProject: hasCanonicalProject)
    }

    static func canInspectChanges(session: SessionSummary?, turns: [Turn], hasCanonicalProject: Bool) -> Bool {
        guard let session else { return false }
        if session.isFireKeeper { return false }
        switch session.role {
        case .leader:
            return true
        case .keeper:
            return hasCanonicalProject || hasRecordedEdits(session: session, turns: turns)
        default:
            return hasRecordedEdits(session: session, turns: turns)
        }
    }

    static func checklistTarget(for session: SessionSummary, fleet: Fleet) -> (leader: SessionSummary, task: HubTask?)? {
        let leader: SessionSummary
        if session.role == .leader {
            leader = session
        } else if session.role == .worker, session.hasParent, let parent = fleet.sessions[session.parent.key] {
            leader = parent
        } else {
            return nil
        }
        let task = fleet.tasks.values
            .filter { $0.leaderSessionID == leader.ref.key }
            .sorted { $0.updatedAtMs > $1.updatedAtMs }
            .first
        return (leader, task)
    }

    static func isReadOnlyWorker(_ session: SessionSummary?) -> Bool {
        guard let session else { return false }
        return session.role == .worker && !session.takenOver
    }

    static func resolveAskScrollTarget(summary: SessionSummary?, ownCards: [Interaction], fleet _: Fleet) -> AskScrollTarget? {
        if let pending = ownCards.first(where: { $0.state == .pending }) ?? ownCards.first {
            return .card(id: pending.id)
        }
        guard let summary else { return nil }
        if summary.needsWorktreeDecision {
            return .worktreeAsk
        }
        if summary.hasEscalation {
            let esc = summary.escalation
            if !esc.text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || !esc.interactionID.isEmpty {
                return .briefAsk
            }
        }
        if !summary.brief.ask.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            return .briefAsk
        }
        return nil
    }
}
