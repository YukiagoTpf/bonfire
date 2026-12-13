import Foundation

enum HomeMark: Int, Comparable, Encodable {
    case error, needs, working, unread, none

    static func < (lhs: Self, rhs: Self) -> Bool { lhs.rawValue < rhs.rawValue }

    func encode(to encoder: Encoder) throws {
        var container = encoder.singleValueContainer()
        try container.encode(String(describing: self))
    }
}

struct HomeModel: Encodable {
    enum NeedKind: String, Encodable {
        case error, destructive, approval, question, escalation, worktree, board

        var priority: Int {
            switch self {
            case .error, .destructive: 0
            case .approval, .question: 1
            case .escalation, .worktree: 2
            case .board: 3
            }
        }
    }

    struct Worker: Encodable, Equatable {
        let id: String
        let title: String
    }

    struct NeedRow: Encodable, Equatable {
        let targetSessionId: String
        let kind: NeedKind
        let since: Int64
        let subtitle: String?
        let worker: Worker?
        let interactionId: String?
        let interactionSessionId: String?
        let canAllowOnce: Bool

        static func before(_ a: Self, _ b: Self) -> Bool {
            if a.kind.priority != b.kind.priority { return a.kind.priority < b.kind.priority }
            if a.since != b.since { return a.since < b.since }
            if a.targetSessionId != b.targetSessionId { return homeOrder(a.targetSessionId, b.targetSessionId) }
            if a.interactionId != b.interactionId { return homeOrder(a.interactionId ?? "", b.interactionId ?? "") }
            return homeOrder(a.worker?.id ?? "", b.worker?.id ?? "")
        }
    }

    struct NeedYou: Encodable, Equatable {
        let visible: [NeedRow]
        let overflow: [NeedRow]
    }

    struct FireKeeper: Encodable, Equatable {
        let sessionId: String?
        let working: Int
        let waiting: Int
    }

    struct Project: Encodable, Equatable {
        struct Progress: Encodable, Equatable {
            var done = 0
            var total = 0
        }

        let id: String
        let name: String
        let pinned: Bool
        var mark = HomeMark.none
        var keeperState = HomeMark.none
        var keeperSessionId: String?
        var runningLeaders = 0
        var progress: Progress?
    }

    struct Machine: Encodable, Equatable {
        let id: String
        let name: String
        var online: Bool
        var expandedByDefault = false
        var errors: Int? = nil
        var working = 0
        var waiting = 0
        var projects: [Project] = []
        var soloCount = 0
        var soloSessionIds: [String]? = nil
    }

    struct LocalOverview: Encodable {
        struct Session: Encodable {
            let id: String
            let state: String
            let elapsedMs: Int64?
            let currentStep: String?
        }

        struct Group: Encodable {
            let projectId: String?
            let projectName: String?
            var sessions: [Session] = []
        }

        struct Health: Encodable {
            struct Daemon: Encodable {
                let online: Bool
                let build: Int64
                let version: String?
            }

            struct Host: Encodable {
                let envId: String
                let state: String
                let version: String?
                let error: String?
            }

            let daemon: Daemon?
            let herdr: [Host]
            let runtime: [Host]
        }

        let machineId: String
        let groups: [Group]
        let health: Health
    }

    let needYou: NeedYou
    let fireKeeper: FireKeeper
    let machines: [Machine]
    let localOverview: LocalOverview?
}

private func homeOrder(_ a: String, _ b: String) -> Bool {
    a.utf16.lexicographicallyPrecedes(b.utf16)
}

private func homeLine(_ text: String) -> String? {
    let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
    return trimmed.prefix { !$0.isNewline }.trimmingCharacters(in: .whitespaces).nonEmpty
}

private extension SessionSummary {
    var homeRunning: Bool { hostStatus != .notRunning && hostStatus != .paneUnverified && doneAtMs == 0 }
    var hostingFireKeeper: Bool { isFireKeeper && hostStatus != .notRunning && hostStatus != .paneUnverified }
    var homeArchived: Bool { attention == .archived || (attention == .unspecified && archivedAtMs > 0) }
    var homeWaiting: Bool { attention == .waitingOnYou || (attention == .unspecified && state == .needsYou) }
    var homeUpdated: Int64 {
        updatedAtMs != 0 ? updatedAtMs : lastTurnEndedAtMs != 0 ? lastTurnEndedAtMs : turnStartedAtMs
    }
    var homeActivityAt: Int64 { max(homeUpdated, lastTurnEndedAtMs, turnStartedAtMs, activitySinceMs) }
    var homeBaseMark: HomeMark {
        if attention == .running || ((attention == .team || attention == .unspecified) && state == .working) {
            return .working
        }
        if attention == .new || (attention == .unspecified && state == .unread) { return .unread }
        return .none
    }
}

extension Fleet {
    var runningFireKeeper: SessionSummary? {
        sessions.values.first(where: \.hostingFireKeeper)
    }

    /// A Fire Keeper that is still running on its host (not ended or archived) but hidden because
    /// its pane cannot be verified (F19): never treated as ended, never offers starting another.
    var hiddenFireKeeper: SessionSummary? {
        sessions.values.first {
            $0.isFireKeeper
                && $0.hostStatus == .paneUnverified
                && $0.doneAtMs == 0
                && !$0.homeArchived
        }
    }
}

private func homeCommand(_ p: Bonfire_V1_PermissionRequest, via: Bonfire_V1_InteractionVia) -> String? {
    let input = p.input.trimmed
    guard !input.isEmpty, runsCommand(p), let data = input.data(using: .utf8) else { return nil }
    let parsed: Any
    do {
        parsed = try JSONSerialization.jsonObject(with: data, options: [.fragmentsAllowed])
    } catch {
        // Screen cards store the command itself in both fields.
        return via == .screen && input == p.summary.trimmed && homeLine(input) == input ? input : nil
    }
    guard let obj = parsed as? [String: Any] else { return nil }
    let commands = obj.filter { ["command", "cmd", "commandline", "command_line", "script", "argv"].contains($0.key.lowercased()) }
    guard commands.count == 1, let value = commands.first?.value else { return nil }
    if let value = value as? String, let command = value.trimmed.nonEmpty {
        return command == homeLine(command) ? command : nil
    }
    if let argv = value as? [String], !argv.isEmpty,
       let bytes = try? JSONSerialization.data(withJSONObject: argv, options: [.withoutEscapingSlashes]) {
        return String(data: bytes, encoding: .utf8)
    }
    return nil
}

private func homeCard(_ card: Interaction) -> (HomeModel.NeedKind, String?, Bool) {
    let subtitle: String?
    switch card.content {
    case .permission(let p):
        let command = homeCommand(p, via: card.via)
        let destructive = isDestructive(p)
        let once = p.options.isEmpty
            ? card.via != .runtime && p.scopes.contains(.once)
            : p.options.contains { $0.kind == "allow_once" }
        return (destructive ? .destructive : .approval, command ?? homeLine(p.summary.nonEmpty ?? card.title),
                !destructive && once && command != nil)
    case .plan(let p):
        return (.approval, homeLine(p.planMarkdown.nonEmpty ?? card.title), false)
    case .question(let q):
        subtitle = q.questions.first?.question.nonEmpty
    case .dialog(let d):
        subtitle = d.question.nonEmpty ?? d.header.nonEmpty
    case .form(let f):
        subtitle = f.title.nonEmpty ?? f.message.nonEmpty
    case nil:
        subtitle = nil
    }
    return (.question, homeLine(subtitle ?? card.title), false)
}

private func homeAttention(
    _ fleet: Fleet, sessions: [SessionSummary], now: Int64, owner: Bool, worktrees: Bool,
    troubleEnabled: Bool, canRespond: Bool
) -> (rows: [HomeModel.NeedRow], marks: [String: HomeMark]) {
    var rows: [String: HomeModel.NeedRow] = [:]
    var marks: [String: HomeMark] = [:]
    let pending = fleet.interactions.values.filter {
        $0.state == .pending && $0.content != nil && ($0.expiresAtMs <= 0 || $0.expiresAtMs > now)
    }
    let pendingBySession = Dictionary(grouping: pending, by: { $0.session.key })
    let userCardIds = Set(pending.filter { $0.handledBy.sessionID.isEmpty }.map(\.id))
    // The hub records the user-facing escalation on the Leader or Keeper.
    let escalatedWorkers = Set(sessions.compactMap { session -> String? in
        let escalation = session.escalation
        guard !escalation.interactionID.isEmpty || !escalation.text.trimmed.isEmpty else { return nil }
        let card = fleet.interactions[escalation.interactionID]
        if let card, !userCardIds.contains(card.id) { return nil }
        let from = escalation.hasFrom ? escalation.from : session.ref
        let id = (card?.session ?? from).key
        guard let worker = fleet.sessions[id], worker.role == .worker, worker.hostStatus != .paneUnverified else { return nil }
        return id
    })

    func mark(_ id: String, _ value: HomeMark) {
        marks[id] = min(marks[id] ?? HomeMark.none, value)
    }
    func leaderOf(_ s: SessionSummary) -> String? {
        let parentId = s.parent.key
        guard let parent = fleet.sessions[parentId], parent.role == .leader, parent.hostStatus != .paneUnverified else { return nil }
        return parentId
    }
    for session in sessions {
        let id = session.ref.key
        func offer(_ kind: HomeModel.NeedKind, since: Int64, subtitle: String? = nil, card: Interaction? = nil,
                   allow: Bool = false, source: SessionSummary? = nil) {
            let source = source ?? session
            let sourceId = source.ref.key
            let target = source.takenOver || escalatedWorkers.contains(sourceId) ? sourceId : leaderOf(source) ?? sourceId
            let row = HomeModel.NeedRow(
                targetSessionId: target, kind: kind, since: since, subtitle: subtitle,
                worker: source.role == .worker ? .init(id: source.ref.key, title: homeLine(source.title) ?? source.ref.sessionID) : nil,
                interactionId: card?.id, interactionSessionId: card == nil ? nil : id,
                canAllowOnce: canRespond && fleet.machines[source.ref.machineID]?.online != false && allow
            )
            if let old = rows[target], !HomeModel.NeedRow.before(row, old) { return }
            rows[target] = row
        }

        let live = session.homeRunning
        let waiting = session.homeWaiting
        let cards = pendingBySession[id, default: []]
        let trouble = troubleEnabled ? session.activeTrouble : nil
        let worktree = owner && worktrees && !live && session.hasWorktree && session.worktree.state == .ask
        let escalation = session.escalation
        let plainAsk = session.hasEscalation && escalation.interactionID.isEmpty && !escalation.text.trimmed.isEmpty
        let unresolvedEscalation = !escalation.interactionID.isEmpty && fleet.interactions[escalation.interactionID] == nil
        let escalated = escalatedWorkers.contains(id)
        let fallback = (live || session.attention == .waitingOnYou) && waiting && session.state != .offline && cards.isEmpty
            && trouble == nil && !plainAsk && escalation.interactionID.isEmpty && !escalated && session.worktree.state != .ask

        if live { mark(id, session.homeBaseMark) }
        if trouble != nil || (live && session.team.failed > 0) { mark(id, .error) }
        if (live && !cards.isEmpty) || worktree || plainAsk || unresolvedEscalation || escalated || fallback { mark(id, .needs) }
        if let leader = leaderOf(session) { mark(leader, marks[id] ?? HomeMark.none) }

        if let trouble, !trouble.parentTold, trouble.kind == .interrupted || (live && waiting) {
            offer(.error, since: trouble.sinceMs == 0 ? session.homeUpdated : trouble.sinceMs,
                  subtitle: trouble.kind == .interrupted ? "已中断" : "没有进展")
        }
        // Only the hub can hand a team card to the user (including on timeout).
        for card in cards where live && card.handledBy.sessionID.isEmpty && session.state != .offline {
            let (kind, subtitle, allow) = homeCard(card)
            offer(kind, since: card.createdAtMs == 0 ? session.homeUpdated : card.createdAtMs,
                  subtitle: subtitle, card: card, allow: allow)
        }
        if plainAsk || unresolvedEscalation {
            let from = fleet.sessions[escalation.from.key]
            let workerSource = (from?.role == .worker && from?.hostStatus != .paneUnverified) ? from : nil
            offer(.escalation, since: escalation.atMs == 0 ? session.homeUpdated : escalation.atMs,
                  subtitle: homeLine(escalation.text) ?? "请求协助", source: workerSource)
        }
        if worktree { offer(.worktree, since: session.homeUpdated, subtitle: WorktreeRules.needYouQuestion) }
        // WAITING alone does not distinguish a failure from a blocked host or a missing card.
        if fallback {
            offer(.question, since: session.homeUpdated, subtitle: homeLine(session.brief.ask) ?? "待回答")
        }
    }
    return (rows.values.sorted(by: HomeModel.NeedRow.before), marks)
}

private struct HomeMachineAccumulator {
    var machine: HomeModel.Machine
    var activityAt: Int64 = 0
    var seenAt: Int64 = 0
    var errors = 0
    var projects: [String: HomeProjectAccumulator] = [:]
    var soloIds: [String] = []
    var recentAt: Int64 { activityAt == 0 ? seenAt : activityAt }
}

private struct HomeProjectAccumulator {
    var project: HomeModel.Project
    var activityAt: Int64
}

/// Derive the home for one space from its mirrored fleet.
func buildHomeModel(
    _ fleet: Fleet, now: Int64, localMachineId: String? = nil, ledger: Bool, owner: Bool, worktrees: Bool, trouble: Bool,
    pinnedOverrides: [String: Bool] = [:], canRespond: Bool = true
) -> HomeModel {
    let sessions = fleet.sessions.values.filter {
        !$0.ref.sessionID.isEmpty
            && !$0.ref.machineID.isEmpty
            && !$0.homeArchived
            && $0.hostStatus != .paneUnverified
    }
    let runningSessions = sessions.filter(\.homeRunning)
    let isBoardSession: (SessionSummary) -> Bool = {
        fleet.envs[$0.ref.machineID + "/" + $0.ref.envID]?.board.columns.isEmpty == false
    }
    let inHome = sessions.filter { !isBoardSession($0) }
    let (sessionRows, marks) = homeAttention(
        fleet, sessions: inHome, now: now, owner: owner, worktrees: worktrees, troubleEnabled: trouble, canRespond: canRespond
    )
    var boardWaiting: [String: (count: Int, since: Int64)] = [:]
    for session in sessions where isBoardSession(session) && session.homeWaiting {
        let boardId = session.ref.machineID + "/" + session.ref.envID
        let at = session.homeUpdated
        if var cur = boardWaiting[boardId] {
            cur.count += 1
            if at > 0 && (cur.since == 0 || at < cur.since) { cur.since = at }
            boardWaiting[boardId] = cur
        } else {
            boardWaiting[boardId] = (count: 1, since: at)
        }
    }
    let boardRows: [HomeModel.NeedRow] = boardWaiting.map { boardId, info in
        HomeModel.NeedRow(
            targetSessionId: boardId, kind: .board, since: info.since, subtitle: "\(info.count) 项待处理",
            worker: nil, interactionId: nil, interactionSessionId: nil, canAllowOnce: false
        )
    }
    let rows = (sessionRows + boardRows).sorted(by: HomeModel.NeedRow.before)
    func mark(_ s: SessionSummary) -> HomeMark { marks[s.ref.key] ?? s.homeBaseMark }
    func projectId(_ s: SessionSummary) -> String? {
        let key = ledger ? s.projectID : projectName(s)
        if !key.isEmpty && (!ledger || fleet.projects[key] != nil) { return key }
        guard s.role == .worker, let parent = fleet.sessions[s.parent.key] else { return nil }
        let inherited = ledger ? parent.projectID : projectName(parent)
        return !inherited.isEmpty && (!ledger || fleet.projects[inherited] != nil) ? inherited : nil
    }
    var machines: [String: HomeMachineAccumulator] = [:]
    func ensureMachine(_ id: String) {
        guard machines[id] == nil else { return }
        let m = fleet.machines[id]
        machines[id] = .init(
            machine: .init(id: id, name: m?.name.nonEmpty ?? id, online: m?.online ?? false), seenAt: m?.lastSeenMs ?? 0
        )
    }
    func ensureProject(_ id: String, on machineId: String) {
        ensureMachine(machineId)
        guard machines[machineId]?.projects[id] == nil else { return }
        let p = ledger ? fleet.projects[id] : nil
        machines[machineId]?.projects[id] = .init(
            project: .init(id: id, name: p?.name.nonEmpty ?? id, pinned: pinnedOverrides[id] ?? p?.pinned ?? false),
            activityAt: p?.createdAtMs ?? 0
        )
    }
    for id in fleet.machines.keys { ensureMachine(id) }
    for env in fleet.envs.values {
        ensureMachine(env.machineID)
        if fleet.machines[env.machineID] == nil && env.status == .online { machines[env.machineID]?.machine.online = true }
    }
    if ledger {
        for p in fleet.projects.values {
            for loc in p.locations where !loc.machineID.isEmpty { ensureProject(p.id, on: loc.machineID) }
        }
    }
    for session in inHome {
        let id = session.ref.machineID
        ensureMachine(id)
        if let old = machines[id]?.activityAt { machines[id]?.activityAt = max(old, session.homeActivityAt) }
        let live = session.homeRunning
        if live && session.homeBaseMark == .working { machines[id]?.machine.working += 1 }
        let userTroubled = trouble && session.activeTrouble.map { !$0.parentTold } == true
        if userTroubled { machines[id]?.errors += 1 }
        if session.isFireKeeper { continue }
        let team = session.role == .leader || session.role == .keeper || session.role == .worker
        if let pid = projectId(session), team {
            ensureProject(pid, on: id)
            guard var item = machines[id]?.projects[pid] else { continue }
            item.activityAt = max(item.activityAt, session.homeActivityAt)
            item.project.mark = min(item.project.mark, mark(session))
            if session.role == .keeper {
                item.project.keeperState = min(item.project.keeperState, mark(session))
                let sessionId = session.ref.key
                if live && (item.project.keeperSessionId.map { homeOrder(sessionId, $0) } ?? true) {
                    item.project.keeperSessionId = sessionId
                }
            }
            if live && session.role == .leader { item.project.runningLeaders += 1 }
            if live && !session.todos.isEmpty {
                var progress = item.project.progress ?? .init()
                progress.total += session.todos.count
                progress.done += session.todos.count { $0.status == .done }
                item.project.progress = progress
            }
            machines[id]?.projects[pid] = item
        } else if (live || userTroubled) && session.role != .worker {
            machines[id]?.machine.soloCount += 1
            machines[id]?.soloIds.append(session.ref.key)
        }
    }
    for row in rows {
        let machineId = row.kind == .board
            ? fleet.envs[row.targetSessionId]?.machineID
            : fleet.sessions[row.targetSessionId]?.ref.machineID
        if let id = machineId { machines[id]?.machine.waiting += 1 }
    }
    let local = localMachineId.flatMap { fleet.machines[$0]?.hubID.isEmpty == false ? nil : $0 }
    let sorted = machines.values.sorted { a, b in
        if (a.machine.id == local) != (b.machine.id == local) { return a.machine.id == local }
        if a.machine.online != b.machine.online { return a.machine.online }
        if a.recentAt != b.recentAt { return a.recentAt > b.recentAt }
        return homeOrder(a.machine.id, b.machine.id)
    }
    let phoneDefault = local == nil ? sorted.first { $0.machine.online && $0.activityAt > 0 }?.machine.id : nil
    let fireKeeper = runningSessions.filter(\.hostingFireKeeper).min { a, b in
        a.homeActivityAt != b.homeActivityAt ? a.homeActivityAt > b.homeActivityAt : homeOrder(a.ref.key, b.ref.key)
    }
    return .init(
        needYou: .init(visible: Array(rows.prefix(3)), overflow: Array(rows.dropFirst(3))),
        fireKeeper: .init(sessionId: fireKeeper?.ref.key,
                         working: inHome.count { $0.homeRunning && $0.homeBaseMark == .working }, waiting: rows.count),
        machines: sorted.map { item in
            var m = item.machine
            m.expandedByDefault = m.id == local || m.id == phoneDefault || m.waiting > 0
            m.errors = item.errors > 0 ? item.errors : nil
            m.projects = item.projects.values.sorted { a, b in
                if a.project.pinned != b.project.pinned { return a.project.pinned }
                if a.activityAt != b.activityAt { return a.activityAt > b.activityAt }
                return homeOrder(a.project.id, b.project.id)
            }.map(\.project)
            m.soloSessionIds = item.soloIds.isEmpty ? nil : item.soloIds.sorted(by: homeOrder)
            return m
        },
        localOverview: local.map { id in
            homeLocalOverview(fleet, machineId: id, now: now, sessions: runningSessions,
                              mark: mark, projectId: projectId)
        }
    )
}

private func homeLocalOverview(
    _ fleet: Fleet, machineId: String, now: Int64, sessions: [SessionSummary],
    mark: (SessionSummary) -> HomeMark, projectId: (SessionSummary) -> String?
) -> HomeModel.LocalOverview {
    var groups: [String: HomeModel.LocalOverview.Group] = [:]
    for session in sessions where session.ref.machineID == machineId {
        let pid = projectId(session)
        let key = pid ?? ""
        let projectName = pid.map { fleet.projects[$0]?.name.nonEmpty ?? $0 }
        let step = homeLine(session.activity.nonEmpty ?? session.brief.now)
        let elapsed = session.turnStartedAtMs > 0 ? max(0, now - session.turnStartedAtMs) : nil
        groups[key, default: .init(projectId: pid, projectName: projectName)].sessions.append(.init(
            id: session.ref.key, state: session.state == .offline ? "offline" : String(describing: mark(session)),
            elapsedMs: elapsed, currentStep: step
        ))
    }
    let machine = fleet.machines[machineId]
    let envs = fleet.envs.values.filter { $0.machineID == machineId }.sorted { homeOrder($0.envID, $1.envID) }
    func hosts(_ kind: String) -> [HomeModel.LocalOverview.Health.Host] {
        envs.filter { $0.hostKind == kind }.map { env in
            let state = machine?.online == false ? "down" : env.status == .online ? "ready" : env.status == .hostStarting ? "starting" : "down"
            return .init(envId: env.envID, state: state, version: env.hostVersion.nonEmpty, error: env.error.nonEmpty)
        }
    }
    let ordered = groups.values.sorted { homeOrder($0.projectId ?? "\u{ffff}", $1.projectId ?? "\u{ffff}") }.map { group in
        var group = group
        group.sessions.sort { homeOrder($0.id, $1.id) }
        return group
    }
    return .init(machineId: machineId, groups: ordered, health: .init(
        daemon: machine.map { .init(online: $0.online, build: $0.daemonBuild, version: $0.daemonVersion.nonEmpty) },
        herdr: hosts("herdr"), runtime: hosts("runtime")
    ))
}
