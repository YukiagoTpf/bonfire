import SwiftUI

/// Layout H's Project page (docs/layout.md 12.3): large title = project name,
/// subtitle = machines, top-bar 「新任务」 dispatch button, then Smith row(s),
/// running Leaders (「任务 N」), collapsed 「已完成 N」 DisclosureGroup, and
/// 「资料」 entries opening ProjectLedgerPage sections.
struct HProjectPage: View {
    let hubs: Hubs
    let name: String
    var at: KeeperPlace? = nil
    var hubId: String? = nil
    var projectId: String? = nil

    @Environment(Navigator.self) private var nav
    @Environment(PinnedProjects.self) private var pins: PinnedProjects?
    @Environment(HAsks.self) private var asks: HAsks?
    @Environment(\.appActions) private var actions
    @State private var fallbackAsks = HAsks()
    @State private var hold = FleetHold()
    @State private var showFinished = false
    @State private var board = NoticeBoard()
    @State private var ending: HubSession?
    @State private var removingProject: Project?
    @State private var removingProjectId: String?

    private var effectiveHubId: String? { hubId ?? hubs.activeHub?.id }

    private var activeAsks: HAsks { asks ?? fallbackAsks }

    private var resolvedHub: Hub? {
        if let effectiveHubId, let h = hubs.hub(effectiveHubId) { return h }
        return hubs.activeHub
    }

    private var project: Project {
        Self.resolve(hubs.projects(hubId: effectiveHubId, hold.fleet), name: name, projectId: projectId, hubId: effectiveHubId)
    }

    /// A route with a project ID shows only that project. Once it is removed
    /// (or merged away) the page goes empty instead of falling back to another
    /// project that happens to share the name. Name matching is for legacy
    /// routes without an ID.
    static func resolve(_ all: [Project], name: String, projectId: String?, hubId: String?) -> Project {
        if let projectId, !projectId.isEmpty {
            return all.first(where: { $0.projectId == projectId })
                ?? Project(name: name, sessions: [], hubId: hubId, projectId: projectId)
        }
        return all.first(where: { $0.name == name })
            ?? Project(name: name, sessions: [], hubId: hubId, projectId: projectId)
    }

    private var missingExplicitKey: String? {
        if case .missingExplicit(let missingHubId, let missingProjectId) = hubs.resolveProjectRoute(
            hubId: effectiveHubId,
            projectId: projectId,
            name: name
        ) {
            return "\(missingHubId)|\(missingProjectId)"
        }
        return nil
    }

    @discardableResult
    static func closeIfMissing(
        hubs: Hubs,
        hubId: String?,
        projectId: String?,
        name: String,
        nav: Navigator
    ) -> Bool {
        let effectiveHubId = hubId ?? hubs.activeHub?.id
        return nav.closeIfMissingExplicitProject(
            hubs: hubs,
            hubId: effectiveHubId,
            projectId: projectId,
            name: name,
            defaultHubId: effectiveHubId
        )
    }

    private var canDispatch: Bool {
        resolvedHub?.hasTeams == true && resolvedHub?.canSteer == true
    }

    private var defaultPlace: KeeperPlace? {
        if let at {
            if !at.envId.isEmpty && !at.cwd.isEmpty { return at }
            if let hub = resolvedHub, let pid = project.projectId, !pid.isEmpty,
               let loc = hold.fleet(hub).projects[pid]?.locations.first(where: {
                   $0.machineID == at.machineId && (at.envId.isEmpty || $0.envID == at.envId)
               }) {
                return KeeperPlace(hubId: hub.id, machineId: loc.machineID, envId: loc.envID, cwd: loc.dir)
            }
            return at
        }
        if let hub = resolvedHub,
           let pid = project.projectId, !pid.isEmpty,
           let loc = hold.fleet(hub).projects[pid]?.locations.first {
            return KeeperPlace(hubId: hub.id, machineId: loc.machineID, envId: loc.envID, cwd: loc.dir)
        }
        return project.sessions.first.map { KeeperPlace($0) }
    }

    private var defaultMachineName: String? {
        if let place = defaultPlace, let hub = resolvedHub {
            let fleet = hold.fleet(hub)
            // WSL project: name the distro scope ("my-pc · WSL[/ (Ubuntu)]"),
            // not just the Windows host, so the hint matches the picker (WSL follow-up).
            let fs = MachineFilesystem.key(forEnvID: place.envId)
            if fs != MachineFilesystem.native,
               let scope = MachineGroups.scopes(in: fleet).first(where: {
                   $0.machineId == place.machineId && $0.fsKey == fs
               }) {
                return scope.label
            }
            let name = fleet.machines[place.machineId]?.name.trimmingCharacters(in: .whitespaces)
            if let name, !name.isEmpty { return name }
            if !place.machineId.isEmpty { return place.machineId }
        }
        return project.machines.first
    }

    private var activeTasksCount: Int {
        guard let hub = resolvedHub, hub.hasLedger, let pid = project.projectId, !pid.isEmpty else { return 0 }
        return hold.fleet(hub).tasks.values.filter { $0.projectID == pid && !isTaskFinished($0.state) }.count
    }

    var body: some View {
        let p = project
        let home = HomeSections(p.sessions, includeStale: true)
        let parts = HProjectParts(project: p, children: home.children)
        let machinesLine = p.machines.joined(separator: " · ")

        Group {
            if missingExplicitKey != nil {
                Color.clear
            } else {
                List {
                    smithSection(p, parts: parts, home: home)

                    if !parts.runningLeaders.isEmpty {
                        Section {
                            ForEach(parts.runningLeaders) { l in
                                HLeaderRow(
                                    hubs: hubs,
                                    item: l,
                                    team: home.team(l),
                                    card: card(l),
                                    children: home.children[l.id] ?? [],
                                    onOpen: { open(l) }
                                )
                                .sessionActions(l, hubs: hubs, board: board, onEnd: { ending = $0 })
                            }
                        } header: {
                            header("任务 \(parts.runningLeaders.count)")
                        }
                    }

                    if !parts.finishedLeaders.isEmpty {
                        Section {
                            DisclosureGroup("已完成 \(parts.finishedLeaders.count)", isExpanded: $showFinished) {
                                ForEach(parts.finishedLeaders) { l in
                                    Button { open(l) } label: {
                                        HFinishedLeaderRow(item: l)
                                    }
                                    .buttonStyle(.plain)
                                    .sessionActions(l, hubs: hubs, board: board, onEnd: nil)
                                }
                            }
                        }
                    }

                    materialsSection(p)
                }
                .listStyle(.insetGrouped)
                .listSectionSpacing(16)
                .holdsFleets(hold, hubs)
                .refreshable { await hubs.refresh() }
                .navigationTitle(projectTitle(p.name))
                .navigationBarTitleDisplayMode(.large)
                .navigationSubtitle(machinesLine)
                .toolbar { projectToolbar(p) }
                .safeAreaInset(edge: .bottom) { noticeBar }
                .motion(Motion.snappy, value: board.shape)
                .environment(board)
                .environment(activeAsks)
                .endConfirmation($ending, hubs: hubs, board: board)
                .removeProjectConfirmation($removingProject, inFlight: $removingProjectId, hubs: hubs, board: board)
            }
        }
        .onChange(of: missingExplicitKey, initial: true) { _, key in
            guard key != nil else { return }
            Self.closeIfMissing(hubs: hubs, hubId: hubId, projectId: projectId, name: name, nav: nav)
        }
    }

    @ViewBuilder
    private func smithSection(_ p: Project, parts: HProjectParts, home: HomeSections) -> some View {
        Section {
            if !parts.runningSmiths.isEmpty {
                ForEach(parts.runningSmiths) { k in
                    HSmithRow(
                        hubs: hubs,
                        item: k,
                        team: home.team(k),
                        card: card(k),
                        place: parts.runningSmiths.count > 1 ? hubs.placeName(k) : nil,
                        onOpen: { open(k) }
                    )
                    .contextMenu { smithMenu(k) }
                }
            } else if let last = parts.lastSmith {
                Button { open(last) } label: {
                    HStack(spacing: 12) {
                        ProjectFace(project: p, size: 36)
                        VStack(alignment: .leading, spacing: 2) {
                            HStack(spacing: 6) {
                                Text(HNames.projectKeeper(p.name))
                                    .font(.headline)
                                    .foregroundStyle(.primary)
                                Tag("已结束")
                            }
                            let summary = last.session.brief.outcome.trimmed.nonEmpty ?? last.nowLine
                            Text(summary.isEmpty ? "查看上次对话或恢复会话" : summary)
                                .font(.subheadline)
                                .foregroundStyle(.secondary)
                                .lineLimit(2)
                        }
                        .frame(maxWidth: .infinity, alignment: .leading)
                        HStateMark(kind: .ended, size: 10)
                            .accessibilityHidden(true)
                        Image(systemName: "chevron.right")
                            .font(.footnote.weight(.semibold))
                            .foregroundStyle(.tertiary)
                            .accessibilityHidden(true)
                    }
                    .contentShape(.rect)
                }
                .buttonStyle(.plain)
                .padding(.vertical, 4)
                .accessibilityElement(children: .ignore)
                .accessibilityLabel("\(HNames.projectKeeper(p.name))，\(HStateMarkKind.ended.label)")
                .accessibilityAddTraits(.isButton)
                .accessibilityHint("查看上次对话或恢复会话")
            } else {
                let fleet = resolvedHub.map { hold.fleet($0) }
                let seed = newSessionSeed(p, fleet: fleet)
                let smithHint: String = {
                    if canDispatch {
                        return defaultMachineName.map { "跟 Keeper 说要做什么（会在 \($0) 上开一个）" } ?? "跟 Keeper 说要做什么"
                    }
                    return "还没有 Keeper"
                }()
                Button {
                    if canDispatch {
                        actions.askKeeper(KeeperAsk(project: p.name, projectId: p.projectId, at: defaultPlace))
                    } else if let new = actions.newSession, let seed {
                        new(seed)
                    }
                } label: {
                    HStack(spacing: 12) {
                        ProjectFace(project: p, size: 36)
                        VStack(alignment: .leading, spacing: 2) {
                            Text(HNames.projectKeeper(p.name))
                                .font(.headline)
                                .foregroundStyle(.primary)
                            Text(smithHint)
                                .font(.subheadline)
                                .foregroundStyle(.secondary)
                        }
                        .frame(maxWidth: .infinity, alignment: .leading)
                        Image(systemName: "chevron.right")
                            .font(.footnote.weight(.semibold))
                            .foregroundStyle(.tertiary)
                            .accessibilityHidden(true)
                    }
                    .contentShape(.rect)
                }
                .buttonStyle(.plain)
                .padding(.vertical, 4)
                .disabled(!canDispatch && (actions.newSession == nil || seed == nil))

                if let new = actions.newSession, let seed {
                    Button(resolvedHub?.hasUserLeaders == true ? "新建任务" : "新建会话", systemImage: "plus") { new(seed) }
                        .buttonStyle(.bordered)
                        .listRowSeparator(.hidden)
                }
            }
        }
    }

    @ViewBuilder
    private func materialsSection(_ p: Project) -> some View {
        let hasLedger = resolvedHub?.hasLedger == true && p.isCanonical
        Section {
            if hasLedger {
                NavigationLink(value: Route.project(p.name, at: defaultPlace, hubId: p.hubId, projectId: p.projectId, tab: .log)) {
                    materialRow(icon: "book.closed", title: "账本", subtitle: "流水与沉淀")
                }
                NavigationLink(value: Route.project(p.name, at: defaultPlace, hubId: p.hubId, projectId: p.projectId, tab: .tasks)) {
                    materialRow(
                        icon: "checklist",
                        title: "任务",
                        subtitle: activeTasksCount > 0 ? "\(activeTasksCount) 个进行中" : "验收标准与证据"
                    )
                }
            } else {
                NavigationLink(value: Route.project(p.name, at: defaultPlace, hubId: p.hubId, projectId: p.projectId, tab: .log)) {
                    materialRow(icon: "folder", title: "项目详情", subtitle: "位置与已结束会话")
                }
            }
        } header: {
            header("资料")
        }
    }

    private func materialRow(icon: String, title: String, subtitle: String) -> some View {
        HStack(spacing: 12) {
            Image(systemName: icon)
                .font(.body)
                .foregroundStyle(.secondary)
                .frame(width: 24)
                .accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 2) {
                Text(title).font(.body).foregroundStyle(.primary)
                Text(subtitle).font(.subheadline).foregroundStyle(.secondary).lineLimit(1)
            }
        }
        .padding(.vertical, 2)
        .accessibilityElement(children: .combine)
    }

    @ToolbarContentBuilder
    private func projectToolbar(_ p: Project) -> some ToolbarContent {
        let fleet = resolvedHub.map { hold.fleet($0) }
        let seed = newSessionSeed(p, fleet: fleet)
        let canRemove = hubs.canRemoveProject(p)
        let hasMenu = canDispatch || (actions.newSession != nil && seed != nil) || pins != nil || !p.directories.isEmpty || canRemove
        ToolbarItemGroup(placement: .topBarTrailing) {
            if canDispatch {
                Button("新建任务", systemImage: "plus") {
                    actions.askKeeper(KeeperAsk(project: p.name, projectId: p.projectId, at: defaultPlace))
                }
            } else if let new = actions.newSession, let seed {
                Button(resolvedHub?.hasUserLeaders == true ? "新建任务" : "新建会话", systemImage: "plus") { new(seed) }
            }
            if hasMenu {
                Menu("更多项目操作", systemImage: "ellipsis.circle") {
                    if canDispatch {
                        Button("交给 \(HNames.projectKeeper(p.name))", systemImage: "bubble.left") {
                            actions.askKeeper(KeeperAsk(project: p.name, projectId: p.projectId, at: defaultPlace))
                        }
                    }
                    if let new = actions.newSession, let seed {
                        if resolvedHub?.hasUserLeaders == true {
                            Button("新建 Leader", systemImage: BonfireIcon.leader.systemName) {
                                var leaderSeed = seed
                                leaderSeed.role = .leader
                                new(leaderSeed)
                            }
                        }
                        Button(resolvedHub?.hasUserLeaders == true ? "在这个项目里新建任务" : "在这个项目里新建会话", systemImage: "plus") { new(seed) }
                    }
                    if let pins {
                        let pinned = pins.contains(p.name)
                        Button(pinned ? "取消置顶" : "置顶项目", systemImage: pinned ? "pin.slash" : "pin") {
                            Motion.animate(Motion.snappy) { pins.toggle(p.name) }
                        }
                    }
                    if let dir = p.directories.first {
                        Button("复制目录", systemImage: "doc.on.doc") {
                            UIPasteboard.general.string = dir
                            board.done("已复制路径")
                        }
                    }
                    if canRemove {
                        Section {
                            Button("移除项目", systemImage: "trash", role: .destructive) {
                                removingProject = p
                            }
                            .disabled(removingProjectId == p.projectId)
                        }
                    }
                }
            }
        }
    }

    @ViewBuilder
    private var noticeBar: some View {
        if let n = board.current {
            NoticeLine(kind: n.kind, text: n.text, action: n.action)
                .font(.footnote)
                .noticeSurface()
                .contentShape(.rect)
                .onTapGesture { if n.kind != .progress { board.clear() } }
                .padding(.horizontal, 16)
                .padding(.bottom, 8)
                .transition(.blurReplace)
                .id(n.id)
        }
    }

    @ViewBuilder
    private func smithMenu(_ k: HubSession) -> some View {
        Button("打开对话", systemImage: "bubble.left.and.text.bubble.right") { open(k) }
        if let hub = hubs.hub(k.hubId), hub.canRename {
            Button("改名字", systemImage: "character.cursor.ibeam") { actions.rename(k.hubId, k.session.ref.key) }
        }
    }

    private func open(_ s: HubSession) {
        nav.open(.session(hub: s.hubId, key: s.session.ref.key))
    }

    private func card(_ s: HubSession) -> Interaction? {
        hubs.hub(s.hubId).flatMap { hold.fleet($0).userCard(s.session) }
    }

    private func header(_ title: String) -> some View {
        Text(title)
            .font(.footnote)
            .foregroundStyle(.secondary)
            .textCase(nil)
            .accessibilityAddTraits(.isHeader)
    }
}

/// Compact row for a finished Leader inside 「已完成 N」.
struct HFinishedLeaderRow: View {
    let item: HubSession

    @Environment(\.dynamicTypeSize) private var size

    var body: some View {
        let shape = RowShape(size)
        let asksWorktree = item.session.needsWorktreeDecision
        let markKind: HStateMarkKind = asksWorktree ? .asks : .ended
        let outcome = asksWorktree ? WorktreeRules.needYouQuestion : (item.session.brief.outcome.trimmed.nonEmpty ?? item.nowLine)
        HStack(alignment: shape == .stacked ? .top : .center, spacing: 12) {
            SessionFace(hubId: item.hubId, session: item.session, project: item.project, size: 30)
                .opacity(0.72)
                .accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 2) {
                HStack(spacing: 6) {
                    Text(item.goal)
                        .font(.body)
                        .foregroundStyle(.secondary)
                        .lineLimit(shape == .stacked ? 2 : 1)
                    if shape == .inline {
                        Spacer(minLength: 4)
                        HTime(item: item).font(.caption).foregroundStyle(.tertiary)
                        HStateMark(kind: markKind, size: 9).accessibilityHidden(true)
                    }
                }
                if shape == .stacked {
                    HStack(spacing: 6) {
                        HTime(item: item).font(.caption).foregroundStyle(.tertiary)
                        HStateMark(kind: markKind, size: 9).accessibilityHidden(true)
                    }
                }
                if !outcome.isEmpty {
                    Text(outcome)
                        .font(.footnote)
                        .foregroundStyle(.tertiary)
                        .lineLimit(shape == .stacked ? 3 : 1)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .padding(.vertical, 2)
        .contentShape(.rect)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel([item.goal, markKind.label, outcome].filter { !$0.isEmpty }.joined(separator: "，"))
        .accessibilityAddTraits(.isButton)
    }
}

/// Full solo sessions page in Layout H (behind 「全部 N 个其他会话 ›」).
struct HSoloAllPage: View {
    let hubs: Hubs
    var spaceId: String? = nil
    var machineId: String? = nil

    @Environment(Navigator.self) private var nav
    @Environment(HAsks.self) private var asks: HAsks?
    @State private var fallbackAsks = HAsks()
    @State private var hold = FleetHold()
    @State private var board = NoticeBoard()
    @State private var ending: HubSession?
    @State private var removingProject: Project?
    @State private var removingProjectId: String?

    private var activeSpaceId: String? { spaceId ?? hubs.activeHub?.id }
    private var activeAsks: HAsks { asks ?? fallbackAsks }

    var body: some View {
        let listed = hubs.listed(hubId: activeSpaceId, hold.fleet)
        let listedByKey = Dictionary(uniqueKeysWithValues: listed.map { ($0.session.ref.key, $0) })
        let hub = activeSpaceId.flatMap { hubs.hub($0) }
        let resolved: (sessions: [HubSession], machineName: String?) = {
            if let hub {
                let fleet = hold.fleet(hub)
                let ledger = hub.hasLedger || !fleet.projects.isEmpty
                let model = buildPhoneHomeModel(
                    fleet,
                    now: nowMs(),
                    ledger: ledger,
                    owner: hub.account.role == "owner",
                    worktrees: hub.hasUserLeaders,
                    trouble: hub.hasTrouble,
                    canRespond: hub.account.role != "readonly"
                )
                if let machineId {
                    let target = model.machines.first { $0.id == machineId }
                    let sessions = (target?.soloSessionIds ?? []).compactMap { listedByKey[$0] }
                    return (sessions, target?.name ?? fleet.machines[machineId]?.name.nonEmpty)
                }
                let sessions = model.machines.flatMap { ($0.soloSessionIds ?? []).compactMap { listedByKey[$0] } }
                return (sessions, nil)
            }
            let home = HHome(listed, keep: activeAsks.holding, includeStale: true) { s in
                hubs.hub(s.hubId).flatMap { hold.fleet($0).userCard(s.session) }
            }
            return (home.solo, nil)
        }()
        let subtitle: String = {
            if let name = resolved.machineName {
                return "\(name) · \(resolved.sessions.count) 个会话"
            }
            return "\(resolved.sessions.count) 个会话"
        }()

        List {
            ForEach(resolved.sessions) { s in
                HSoloRow(hubs: hubs, item: s, card: card(s), onOpen: { open(s) })
                    .sessionActions(s, hubs: hubs, board: board, onEnd: { ending = $0 })
            }
        }
        .listStyle(.insetGrouped)
        .overlay {
            if resolved.sessions.isEmpty {
                ContentUnavailableView("没有其他会话", systemImage: "person")
            }
        }
        .holdsFleets(hold, hubs)
        .refreshable { await hubs.refresh() }
        .safeAreaInset(edge: .bottom) {
            if let n = board.current {
                NoticeLine(kind: n.kind, text: n.text, action: n.action)
                    .font(.footnote)
                    .noticeSurface()
                    .contentShape(.rect)
                    .onTapGesture { if n.kind != .progress { board.clear() } }
                    .padding(.horizontal, 16)
                    .padding(.bottom, 8)
            }
        }
        .navigationTitle("其他会话")
        .navigationSubtitle(subtitle)
        .environment(board)
        .environment(activeAsks)
        .endConfirmation($ending, hubs: hubs, board: board)
        .removeProjectConfirmation($removingProject, inFlight: $removingProjectId, hubs: hubs, board: board)
    }

    private func open(_ s: HubSession) {
        nav.open(.session(hub: s.hubId, key: s.session.ref.key))
    }

    private func card(_ s: HubSession) -> Interaction? {
        hubs.hub(s.hubId).flatMap { hold.fleet($0).userCard(s.session) }
    }
}
