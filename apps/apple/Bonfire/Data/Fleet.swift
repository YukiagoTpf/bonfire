import Foundation

typealias SessionState = Bonfire_V1_SessionState
typealias SessionSummary = Bonfire_V1_SessionSummary
typealias Interaction = Bonfire_V1_Interaction
typealias SessionRef = Bonfire_V1_SessionRef
typealias Persona = Bonfire_V1_Persona
typealias HubProject = Bonfire_V1_Project
typealias HubTask = Bonfire_V1_Task
typealias LedgerEntry = Bonfire_V1_LedgerEntry
typealias LedgerNote = Bonfire_V1_LedgerNote
typealias HubHandoff = Bonfire_V1_Handoff

extension Bonfire_V1_SessionRef {
    /// "machine/env/session", the key of a session within one hub.
    var key: String { "\(machineID)/\(envID)/\(sessionID)" }
}

/// A hub's fleet as this app mirrors it: the hub computes everything and the
/// app applies its updates in order (docs/protocol.md §5).
struct Fleet: Equatable {
    var rev: UInt64 = 0
    var cursor: Bonfire_V1_FleetCursor?
    var machines: [String: Bonfire_V1_Machine] = [:]
    /// By "machine/env".
    var envs: [String: Bonfire_V1_Env] = [:]
    /// By "machine/env/session".
    var sessions: [String: SessionSummary] = [:]
    var interactions: [String: Interaction] = [:]
    /// The hub's persona images, by family (docs/protocol.md §5.3).
    var personas: [String: Persona] = [:]
    /// Canonical projects, by id (docs/protocol.md §5.9).
    var projects: [String: HubProject] = [:]
    /// Tasks across projects, by id (docs/protocol.md §5.9).
    var tasks: [String: HubTask] = [:]
    /// Other spaces advertised by this hub over a relay link, by target `hubId` (docs/protocol.md §11.7).
    var linkedSpaces: [String: LinkedSpace] = [:]

    func applying(_ u: Bonfire_V1_FleetUpdate) -> Fleet {
        var f = u.full ? Fleet() : self
        for batch in u.replay { f.merge(batch) }
        f.merge(u)
        f.rev = max(u.rev, u.full ? 0 : rev)
        f.cursor = u.hasCursor ? u.cursor : nil
        return f
    }

    private mutating func merge(_ u: Bonfire_V1_FleetUpdate) {
        for m in u.machines { machines[m.machineID] = m }
        for e in u.envs { envs[e.machineID + "/" + e.envID] = e }
        for s in u.sessions { sessions[s.ref.key] = s }
        for i in u.interactions { interactions[i.id] = i }
        for p in u.personas { personas[p.family] = p }
        for p in u.projects { projects[p.id] = p }
        for t in u.tasks { tasks[t.id] = t }
        // Protocol §11.7: full snapshot lists every relay space; replaceSpaces can
        // also explicitly clear the relay list on an incremental update.
        if u.full || u.replaceSpaces || !u.spaces.isEmpty {
            linkedSpaces = Dictionary(
                u.spaces.filter { !$0.hubID.isEmpty }.map { ($0.hubID, LinkedSpace($0)) },
                uniquingKeysWith: { _, newer in newer }
            )
        }
        for d in u.deleted {
            switch d.kind {
            case "machine": machines[d.key] = nil
            case "env": envs[d.key] = nil
            case "session": sessions[d.key] = nil
            case "interaction": interactions[d.key] = nil
            case "persona": personas[d.key] = nil
            case "project": projects[d.key] = nil
            case "task": tasks[d.key] = nil
            case "linked_space": linkedSpaces[d.key] = nil
            default: break
            }
        }
    }

    /// The fleet a cache file holds. One another build of the app wrote may
    /// lack what this one knows: an older build drops the fields it does not
    /// (personas, before 226), and the changes since its rev would never
    /// bring them back. Its rev is then 0, so the next subscription takes the
    /// whole fleet again (docs/protocol.md §5).
    static func cached(_ u: Bonfire_V1_FleetUpdate, writtenBy build: String?, current: Int64) -> Fleet {
        var f = Fleet().applying(u)
        if build?.trimmingCharacters(in: .whitespacesAndNewlines) != String(current) {
            f.rev = 0
            f.cursor = nil
        }
        return f
    }

    /// The whole fleet as one full update, for the cache.
    func toUpdate() -> Bonfire_V1_FleetUpdate {
        .with {
            $0.rev = rev
            $0.full = true
            if let cursor { $0.cursor = cursor }
            $0.machines = Array(machines.values)
            $0.envs = Array(envs.values)
            $0.sessions = Array(sessions.values)
            $0.interactions = Array(interactions.values)
            $0.personas = Array(personas.values)
            $0.projects = Array(projects.values)
            $0.tasks = Array(tasks.values)
            $0.spaces = linkedSpaces.values.sorted { $0.hubId < $1.hubId }.map(\.proto)
        }
    }

    /// The fleet with a session's emoji as the user just picked it, before
    /// the hub says so (docs/protocol.md §5.2): theirs, or with "" the
    /// agents' pick back.
    func pickingEmoji(_ emoji: String, for key: String) -> Fleet {
        guard var s = sessions[key] else { return self }
        var f = self
        s.emoji = emoji.isEmpty ? s.agentEmoji : emoji
        s.emojiByUser = !emoji.isEmpty
        f.sessions[key] = s
        return f
    }

    /// The fleet with a session named as the user just typed, before the
    /// hub says so (docs/protocol.md §5.5): theirs, or with "" the agent's
    /// title back.
    func naming(_ title: String, for key: String) -> Fleet {
        guard var s = sessions[key] else { return self }
        var f = self
        s.title = title.isEmpty ? s.agentTitle : title
        s.titleByUser = !title.isEmpty
        f.sessions[key] = s
        return f
    }

    /// What the phone may ask of a session's agent beyond messages and keys,
    /// as its machine says (AgentInfo.actions, docs/protocol.md §6.5–6.7):
    /// "queue.send_now", "rewind", "background.stop", … Older daemons say
    /// nothing; Claude then had the queue and going back.
    func actions(_ s: SessionSummary) -> Set<String> {
        let env = envs[s.ref.machineID + "/" + s.ref.envID]
        let info = env?.agents.first { $0.kind == s.agent }
        if let info, !info.actions.isEmpty { return Set(info.actions) }
        // A plugin's agent does only what it says, though it be Claude.
        return s.agent == "claude" && EnvCaps(env).herdr ? ["queue.send_now", "queue.withdraw", "rewind", "rewind.code"] : []
    }

    /// Cards waiting for someone, oldest first.
    var pending: [Interaction] {
        interactions.values.filter { $0.state == .pending }.sorted { $0.createdAtMs < $1.createdAtMs }
    }

    /// Sessions in list order (docs/architecture.md §6.3). Working ones go
    /// by when their turn started, which stays put while they work
    /// (docs/ui-research.md R8).
    var sortedSessions: [SessionSummary] {
        sessions.values.sorted {
            let (a, b) = (stateRank($0.state), stateRank($1.state))
            if a != b { return a < b }
            if $0.state == .working { return workingSince($0) > workingSince($1) }
            return $0.updatedAtMs > $1.updatedAtMs
        }
    }
}

/// One connection's fleet subscription. A gap leaves the cache untouched
/// until the hub sends a frame starting at the last applied checkpoint.
struct FleetSubscription {
    enum Action: Equatable { case apply, resubscribe, ignore }
    private var resume = false
    private var repairing = false
    private(set) var waiting = true

    mutating func begin(_ welcome: Bonfire_V1_Welcome, fleet: Fleet) -> Bonfire_V1_Subscribe {
        resume = welcome.capabilities.contains("fleet_resume")
        repairing = false
        waiting = true
        return request(fleet)
    }

    func request(_ fleet: Fleet) -> Bonfire_V1_Subscribe {
        .with {
            $0.topic = "fleet"
            if resume {
                if let cursor = fleet.cursor { $0.fleetCursor = cursor }
            } else {
                $0.since = fleet.rev
            }
        }
    }

    mutating func receive(_ u: Bonfire_V1_FleetUpdate, fleet: Fleet) -> Action {
        if resume {
            let follows = u.hasAfterCursor && u.afterCursor == fleet.cursor &&
                (u.cursor.seq > u.afterCursor.seq || u.cursor == u.afterCursor)
            guard u.hasCursor, !u.cursor.epoch.isEmpty, u.full || follows else {
                if repairing { return .ignore }
                repairing = true
                waiting = true
                return .resubscribe
            }
        }
        repairing = false
        waiting = false
        return .apply
    }
}

/// Needs you → unread → working → idle → unknown → offline.
func stateRank(_ s: SessionState) -> Int {
    switch s {
    case .needsYou: 0
    case .unread: 1
    case .working: 2
    case .idle: 3
    case .unknown: 4
    case .offline: 5
    default: 6
    }
}

extension Bonfire_V1_Machine {
    /// Runs an older bonfire than its hub has (docs/architecture.md §14.2).
    /// One that updates itself gets 40 minutes first: it checks every half
    /// hour.
    func isBehind(at now: Date = .now) -> Bool {
        guard daemonBuild > 0, latestBuild > daemonBuild else { return false }
        return !updatesItself || now.timeIntervalSince1970 * 1000 - Double(latestAtMs) > 40 * 60 * 1000
    }

    /// "bonfire build 139 · Firelink 上有 141" for the machine's menu.
    var buildLine: String {
        guard daemonBuild > 0 else { return "bonfire \(daemonVersion)" }
        let line = "bonfire build \(daemonBuild)"
        return latestBuild > daemonBuild ? line + " · Firelink 上有 \(latestBuild)" : line
    }
}
