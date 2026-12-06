import Foundation

typealias SessionRole = Bonfire_V1_SessionRole
typealias Attention = Bonfire_V1_Attention

// The home page of keepers, leaders and briefs (docs/layout.md §11,
// docs/protocol.md §5.7). A hub from before briefs and teams fills none of
// the fields: every session is then on its own, its goal is its title, its
// "now" its last words, and where it goes follows its state (a card: 等你).

extension HubSession {
    var role: SessionRole { session.role }

    /// Where the home page puts it: as the hub works it out, or, from a
    /// hub that does not, by its state.
    var attention: Attention {
        if stale { return .quiet }
        let s = session
        if s.archivedAtMs > 0 || s.doneAtMs > 0 { return .archived }
        if s.hasParentToldTrouble { return s.isInterruptedTrouble ? .quiet : .running }
        if s.hasUserFacingTrouble && s.activeTrouble?.kind == .interrupted { return .waitingOnYou }
        let a = s.attention
        if a != .unspecified { return a }
        if s.role == .worker && !s.takenOver { return .team }
        if state == .needsYou { return .waitingOnYou }
        if s.muted { return .quiet }
        switch state {
        case .working: return .running
        case .unread: return .new
        default: return .quiet
        }
    }

    var waitsOnYou: Bool { attention == .waitingOnYou && !session.hasParentToldTrouble }

    /// What it is for, one line: the brief's goal, else its title.
    var goal: String {
        let g = session.brief.goal.trimmingCharacters(in: .whitespacesAndNewlines)
        return g.isEmpty ? session.displayTitle : g
    }

    /// Where it stands, one line: the brief's, else its last words.
    var nowLine: String {
        let n = session.brief.now.trimmingCharacters(in: .whitespacesAndNewlines)
        if !n.isEmpty { return n }
        return firstLine(preview(session.lastText))
    }

    /// What it wants decided, from the escalation or the brief; nil: nothing
    /// said (a card may still wait, its text is the view's to show).
    var askLine: String? {
        let e = session.escalation.text.trimmingCharacters(in: .whitespacesAndNewlines)
        if !e.isEmpty { return role == .leader ? "Leader 求助：\(e)" : e }
        let a = session.brief.ask.trimmingCharacters(in: .whitespacesAndNewlines)
        return a.isEmpty ? nil : a
    }

    /// Its team's place in a hub: "hub|machine/env/session" of its parent.
    var parentID: String? {
        guard session.hasParent, !session.parent.sessionID.isEmpty else { return nil }
        return hubId + "|" + session.parent.key
    }

    /// Ended, or a leader that is done ("熄火"), excluding unresolved user-facing interrupts.
    var finished: Bool { !keepsAliveForTrouble && (!running || session.doneAtMs > 0) }
}

func firstLine(_ s: String) -> String {
    s.split(whereSeparator: \.isNewline).first.map { String($0).trimmingCharacters(in: .whitespaces) } ?? ""
}

/// A leader's or worker's team as the cards say it: the hub's counts, else
/// worked out from the sessions under it.
struct TeamLine: Equatable {
    var workers = 0
    var working = 0
    var waiting = 0
    var failed = 0
    /// A keeper's leaders not done, and of those working.
    var leaders = 0
    var leadersWorking = 0

    init() {}

    init(_ s: HubSession, children: [HubSession]) {
        let t = s.session.team
        if s.session.hasTeam {
            workers = Int(t.workers); working = Int(t.working); waiting = Int(t.waiting); failed = Int(t.failed)
            leaders = Int(t.leaders); leadersWorking = Int(t.leadersWorking)
            return
        }
        let live = children.filter { !$0.finished }
        let w = live.filter { $0.role == .worker }
        workers = w.count
        working = w.filter { $0.state == .working }.count
        waiting = w.filter { $0.state == .needsYou }.count
        let l = live.filter { $0.role == .leader }
        leaders = l.count
        leadersWorking = l.filter { $0.state == .working }.count
    }
}

/// One project's running leaders on the home page.
struct LeaderGroup: Identifiable, Equatable {
    let project: String
    /// Those waiting on you first, then the latest started.
    let leaders: [HubSession]
    var id: String { project }
    var waiting: Int { leaders.filter(\.waitsOnYou).count }
}

/// What the Now tab shows (docs/layout.md §11.2).
struct HomeSections: Equatable {
    /// One a project and place (hub, machine, environment; docs/layout.md
    /// §11.2): those waiting on you first, then by project, then by place.
    var keepers: [HubSession] = []
    /// Leaders not done, by project: the groups with one waiting first,
    /// then the latest active.
    var leaders: [LeaderGroup] = []
    /// Sessions on their own waiting on you, the latest first; taken over
    /// workers too, their cards being yours.
    var waiting: [HubSession] = []
    /// On their own with a turn done since you looked, the latest first.
    var fresh: [HubSession] = []
    /// The rest on their own, working or quiet, in list order: behind
    /// "独行 · N 个会话 ›".
    var solo: [HubSession] = []
    /// Sessions under each one, by HubSession.id of the parent.
    var children: [String: [HubSession]] = [:]
    /// Cards on plugins' boards waiting on you: off the page, but counted
    /// (docs/layout.md §6).
    var boardWaiting = 0

    init(_ sessions: [HubSession], includeStale: Bool = false) {
        var leaderList: [HubSession] = []
        for s in sessions {
            if let p = s.parentID { children[p, default: []].append(s) }
        }
        var keeperByPlace: [String: HubSession] = [:]
        for s in sessions where (s.running || s.keepsAliveForTrouble) && (includeStale || !s.stale) {
            let a = s.attention
            if s.onBoard {
                if a == .waitingOnYou { boardWaiting += 1 }
                continue
            }
            switch s.role {
            case .keeper:
                // One a project and place; two there: the busier, then the latest.
                let key = keeperPlace(s) + "|" + s.project
                if let had = keeperByPlace[key], keeperRank(had) <= keeperRank(s) { continue }
                keeperByPlace[key] = s
            case .leader:
                if a != .archived && s.session.doneAtMs == 0 { leaderList.append(s) }
            case .worker:
                if a == .waitingOnYou && (s.session.takenOver || s.session.hasUserFacingTrouble) {
                    waiting.append(s)
                }
            default:
                switch a {
                case .waitingOnYou: waiting.append(s)
                case .new: fresh.append(s)
                case .running, .quiet: solo.append(s)
                default: break
                }
            }
        }
        keepers = keeperByPlace.values.sorted {
            if $0.waitsOnYou != $1.waitsOnYou { return $0.waitsOnYou }
            if $0.project != $1.project { return $0.project.localizedStandardCompare($1.project) == .orderedAscending }
            if $0.machine != $1.machine { return $0.machine.localizedStandardCompare($1.machine) == .orderedAscending }
            return $0.id < $1.id
        }
        let counts = Dictionary(grouping: keepers, by: \.project).mapValues(\.count)
        sharedProjects = Set(counts.filter { $0.value > 1 }.keys)
        leaders = Dictionary(grouping: leaderList, by: \.project)
            .map { LeaderGroup(project: $0.key, leaders: $0.value.sorted(by: leaderOrder)) }
            .sorted { a, b in
                if (a.waiting > 0) != (b.waiting > 0) { return a.waiting > 0 }
                let (la, lb) = (a.leaders.map(\.session.updatedAtMs).max() ?? 0, b.leaders.map(\.session.updatedAtMs).max() ?? 0)
                if la != lb { return la > lb }
                return a.project < b.project
            }
        waiting.sort { ($0.session.updatedAtMs, $0.id) > ($1.session.updatedAtMs, $1.id) }
        fresh.sort { (finishedAt($0.session), $0.id) > (finishedAt($1.session), $1.id) }
        solo = listOrder(solo)
    }

    /// Projects with keepers in more than one place: theirs say where.
    var sharedProjects: Set<String> = []

    /// Whether a keeper's row says where it runs: its project has others.
    func saysPlace(_ k: HubSession) -> Bool { sharedProjects.contains(k.project) }

    func team(_ s: HubSession) -> TeamLine { TeamLine(s, children: children[s.id] ?? []) }

    /// A keeper's leaders not done, the working first: its row's small faces.
    func leaders(of keeper: HubSession) -> [HubSession] {
        (children[keeper.id] ?? []).filter { $0.role == .leader && !$0.finished }.sorted(by: leaderOrder)
    }

    /// A leader's workers not ended: waiting, working, then the rest.
    func workers(of leader: HubSession) -> [HubSession] {
        listOrder((children[leader.id] ?? []).filter { $0.role == .worker && $0.running })
    }

    var leaderCount: Int { leaders.reduce(0) { $0 + $1.leaders.count } }
    var waitingCount: Int {
        keepers.filter(\.waitsOnYou).count + leaders.reduce(0) { $0 + $1.waiting } + waiting.count + boardWaiting
    }

    /// Nothing on the page but the solo row: "都在自己跑，没有等你的".
    var isEmpty: Bool { keepers.isEmpty && leaders.isEmpty && waiting.isEmpty && fresh.isEmpty && boardWaiting == 0 }

    /// "2 个 Keeper · 4 个 Leader 在跑 · 1 件等你" (docs/ui-guidelines.md
    /// 11.8). Without teams, what the sessions on their own do.
    var summary: String {
        var parts: [String] = []
        if !keepers.isEmpty { parts.append("\(keepers.count) 个 Keeper") }
        if leaderCount > 0 { parts.append("\(leaderCount) 个 Leader 在跑") }
        if keepers.isEmpty && leaderCount == 0 {
            let working = solo.filter { $0.state == .working }.count
            if working > 0 { parts.append("\(working) 个工作中") }
            if !fresh.isEmpty { parts.append("\(fresh.count) 个新进展") }
        }
        if waitingCount > 0 { parts.append("\(waitingCount) 件等你") }
        return parts.joined(separator: " · ")
    }

    /// What the page's animation follows.
    var shape: [String] {
        keepers.map(\.id) + leaders.flatMap { [$0.id] + $0.leaders.map(\.id) } + waiting.map(\.id) + fresh.map(\.id) + ["\(solo.count)"]
    }
}

/// Where a session runs: hub, machine, environment. A keeper is one a
/// project there (docs/layout.md §11.2).
func keeperPlace(_ s: HubSession) -> String {
    "\(s.hubId)|\(s.session.ref.machineID)/\(s.session.ref.envID)"
}

private func keeperRank(_ s: HubSession) -> (Int, Int64) {
    (s.waitsOnYou ? 0 : s.state == .working ? 1 : 2, -s.session.updatedAtMs)
}

private func leaderOrder(_ a: HubSession, _ b: HubSession) -> Bool {
    if a.waitsOnYou != b.waitsOnYou { return a.waitsOnYou }
    let (sa, sb) = (workingSince(a.session), workingSince(b.session))
    if sa != sb { return sa > sb }
    return a.id < b.id
}

func finishedAt(_ s: SessionSummary) -> Int64 {
    s.lastTurnEndedAtMs > 0 ? s.lastTurnEndedAtMs : s.updatedAtMs
}

/// The solo sessions' page behind "独行 · N 个会话 ›": working, new, quiet.
struct SoloSections: Equatable {
    var waiting: [HubSession] = []
    var working: [HubSession] = []
    var fresh: [HubSession] = []
    var quiet: [HubSession] = []

    init(_ sessions: [HubSession]) {
        for s in listOrder(sessions) where (s.running || s.keepsAliveForTrouble) && !s.stale && s.role == .unspecified && !s.onBoard {
            switch s.attention {
            case .waitingOnYou: waiting.append(s)
            case .running: working.append(s)
            case .new: fresh.append(s)
            case .quiet: quiet.append(s)
            default: break
            }
        }
    }
}

/// A project's page (docs/layout.md §11.4): its leaders at work, its
/// sessions on their own by their host's groups, the finished ones. Its
/// keeper is HomeSections'; workers go under their leaders.
struct ProjectParts: Equatable {
    var leaders: [HubSession] = []
    var solo: [SessionGroup] = []
    /// Leaders done, archived and ended sessions, the latest first.
    var finished: [HubSession] = []

    init(_ p: Project) {
        var solo: [HubSession] = []
        for s in p.sessions {
            let gone = (!s.running && !s.keepsAliveForTrouble) || s.attention == .archived
            switch s.role {
            case .keeper:
                if !s.running { finished.append(s) }
            case .leader:
                if gone || s.session.doneAtMs > 0 { finished.append(s) } else { leaders.append(s) }
            case .worker:
                // Its leader's; one taken over, or stalled/interrupted on its own, and its leader gone.
                if (s.session.takenOver || s.session.hasUserFacingTrouble) && !gone { solo.append(s) }
            default:
                if gone { finished.append(s) } else { solo.append(s) }
            }
        }
        leaders = leaders.sorted {
            if $0.waitsOnYou != $1.waitsOnYou { return $0.waitsOnYou }
            return (workingSince($0.session), $0.id) > (workingSince($1.session), $1.id)
        }
        self.solo = groupsOf(solo) { $0.session.group }
        finished.sort { ($0.session.updatedAtMs, $0.id) > ($1.session.updatedAtMs, $1.id) }
    }
}

/// The tree of a wide window's Now (docs/layout.md §11.5).
enum HomeTree {
    /// Projects with a keeper or a leader at work: in the leaders' order
    /// (one waiting first), then those with a keeper alone, A–Z.
    static func projects(_ home: HomeSections) -> [String] {
        var out = home.leaders.map(\.project)
        let waitingKeepers = home.keepers.filter(\.waitsOnYou).map(\.project).filter { !out.contains($0) }
        out.insert(contentsOf: waitingKeepers, at: 0)
        out += Set(home.keepers.map(\.project)).filter { !out.contains($0) }
            .sorted { $0.localizedStandardCompare($1) == .orderedAscending }
        // A project waiting on you twice over, once.
        var seen = Set<String>()
        return out.filter { seen.insert($0).inserted }
    }
}

extension Fleet {
    /// The card that is the user's to answer for a session: the one its
    /// escalation passed up, else its own not left to its leader.
    func userCard(_ s: SessionSummary) -> Interaction? {
        let e = s.escalation.interactionID
        if !e.isEmpty, let ix = interactions[e], ix.state == .pending { return ix }
        return pending.first { $0.session.key == s.ref.key && !$0.hasHandledBy }
    }

    /// Cards waiting for the user, not for a leader.
    var userPending: [Interaction] { pending.filter { !$0.hasHandledBy } }
}
