import Foundation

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
    /// The single prominent button allowed on Home (design-system 2.3, 7.1).
    static let prominentButtons: [String] = ["派活"]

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

    /// Live 1-line summary for the Fire Keeper row: 「3 个在跑 · 1 个等你」 (design-system 7.1).
    static func fireKeeperSummary(_ fk: HomeModel.FireKeeper) -> String {
        var parts: [String] = []
        if fk.working > 0 { parts.append("\(fk.working) 个在跑") }
        if fk.waiting > 0 { parts.append("\(fk.waiting) 个等你") }
        if !parts.isEmpty { return parts.joined(separator: " · ") }
        return fk.sessionId == nil ? "未开启" : "空闲"
    }

    /// Machine group header summary: 「3 项目 · 2 在跑」 or 「离线」 (design-system 7.1).
    static func machineMeta(_ m: HomeModel.Machine) -> String {
        guard m.online else { return "离线" }
        var parts: [String] = []
        if !m.projects.isEmpty {
            parts.append("\(m.projects.count) 项目")
        }
        if m.working > 0 {
            parts.append("\(m.working) 在跑")
        }
        if parts.isEmpty {
            return m.soloCount > 0 ? "\(m.soloCount) 独行" : "空闲"
        }
        return parts.joined(separator: " · ")
    }

    /// One-line live subtitle for a project row on Home (design-system 7.1).
    static func projectSubtitle(_ p: HomeModel.Project, fleet: Fleet, machineId: String) -> String {
        let sessions = fleet.sessions.values.filter { s in
            s.ref.machineID == machineId
                && s.hostStatus != .notRunning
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
            return "\(p.runningLeaders) 个任务在跑"
        }
        if let keeperKey = p.keeperSessionId, let keeper = fleet.sessions[keeperKey] {
            if keeper.state == .working {
                return keeper.activity.trimmed.nonEmpty ?? keeper.brief.now.trimmed.nonEmpty ?? "Keeper 工作中"
            }
            if let now = keeper.brief.now.trimmed.nonEmpty { return now }
        }
        if p.mark == .needs { return "要你回答" }
        if p.mark == .error { return "出错" }
        if p.mark == .unread { return "新进展" }
        return "空闲"
    }

    /// Display title and "where · subtitle" for a `HomeModel.NeedRow`.
    static func needDisplay(_ row: HomeModel.NeedRow, fleet: Fleet, ledger: Bool) -> (title: String, whereLabel: String, subtitle: String) {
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
            guard let s = session else { return "独行" }
            let pname = canonicalProjectName(for: s, fleet: fleet, ledger: ledger)
            return pname.isEmpty ? "独行" : pname
        }()
        let sub = row.subtitle?.trimmed.nonEmpty ?? "要你回答"
        return (title, whereLabel, sub)
    }

    private static func canonicalProjectName(for s: SessionSummary, fleet: Fleet, ledger: Bool) -> String {
        if ledger, !s.projectID.isEmpty, let name = fleet.projects[s.projectID]?.name.nonEmpty {
            return name
        }
        return projectName(s)
    }
}

/// Deep-link and push notification routing rules (tested directly in `BonfireTests`).
enum AppRouting {
    enum Target: Equatable {
        case session(hubId: String, key: String, openAtAsk: Bool)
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
                nav.detail = route
            } else {
                nav.show(route)
            }
        case let .project(hubId, projectId, name, tab):
            hubs.selectSpace(hubId)
            let nav = memory.navigator(for: hubId)
            let route = Route.project(name, hubId: hubId, projectId: projectId, tab: tab)
            if wide {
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
    /// Builds the shared `HomeModel` for the given space (defaults to active space).
    func homeModel(
        for hubId: String? = nil,
        fleet fleetFor: (Hub) -> Fleet = { $0.fleet },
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
        let f = fleetFor(h)
        let ledger = h.hasLedger || !f.projects.isEmpty
        let pinnedOverrides: [String: Bool] = Dictionary(uniqueKeysWithValues: pinned.map { ($0, true) })
        return buildHomeModel(
            f,
            now: now,
            localMachineId: nil,
            ledger: ledger,
            owner: h.account.role == "owner",
            worktrees: h.hasUserLeaders,
            trouble: h.hasTrouble,
            pinnedOverrides: pinnedOverrides,
            canRespond: h.account.role != "readonly"
        )
    }
}
