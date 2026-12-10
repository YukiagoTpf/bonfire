import SwiftUI

/// Layout H's Agents page (docs/layout.md 12.3): IA-1 root-list structure —
/// 「需要你 N」 first (only when something waits), 「项目 N」 (pushing the
/// project page), and 「独行」 (first 5 then 「全部 N 个独行会话 ›」 when > 6).
/// Leaders no longer appear as separate groups on this page (A7).
struct HHomePage: View {
    let hubs: Hubs
    var spaceId: String? = nil
    var memory: SpaceViewMemory? = nil

    @Environment(Navigator.self) private var nav
    @Environment(PinnedProjects.self) private var pins: PinnedProjects?
    @Environment(\.appActions) private var actions
    @Environment(HAsks.self) private var asks
    @State private var hold = FleetHold()
    /// R4 machine-group expand/collapse overrides (shared key with Projects tab).
    @State private var machineExpansion = MachineGroupExpansion()
    /// Where rows first came, so rows stay put while answering/updating (ui-guidelines 7.10).
    @State private var needYouSeen = RowOrder()
    @State private var soloSeen = RowOrder()
    /// The rows as they were when an inline reply got focus (7.10, SteadyRows).
    @State private var steady: SteadyRows?
    /// The page's one line of feedback, at the bottom (ui-guidelines 5.10).
    @State private var board = NoticeBoard()
    /// The session whose end, or the Leader whose team's, waits for confirmation (6.1).
    @State private var ending: HubSession?
    @State private var removingProject: Project?
    @State private var removingProjectId: String?
    @State private var scrollPosition = ScrollPosition(y: 0)

    private var activeSpaceId: String? { spaceId ?? hubs.activeHub?.id }

    var body: some View {
        let listed = hubs.listed(hubId: activeSpaceId, hold.fleet)
        let home = HHome(listed, keep: asks.holding, includeStale: true) { s in
            card(s)
        }
        let live = SteadyRows.live(listed, includeStale: true)
        let kept = asks.typing != nil ? steady : nil
        let needYou = steadyNeedYou(home.needYou, kept: kept?.needYou, live: live, home: home)
        let pinnedSet = Set(pins?.names ?? [])
        let projects = HHome.visibleProjects(from: hubs.projects(hubId: activeSpaceId, hold.fleet), pinned: pinnedSet)
        let duplicateNames = AddProjectDisplay.duplicateNames(in: projects)
        let activeHub = hubs.hub(activeSpaceId ?? "")
        let activeFleet = activeHub.map { hold.fleet($0) }
        let canAdd = hubs.canAddProject(in: activeSpaceId)
        // R4: machine-first groups for this space; each group holds its
        // projects and that machine's solo sessions (review #8). The Agents
        // page's own 需要你 section stays above the groups.
        let machineGroups: [MachineGroup] = activeHub.map { h in
            MachineGroups.build(hubId: h.id, fleet: hold.fleet(h), projects: projects, sessions: listed) {
                hubs.shows(h, machineID: $0)
            }
        } ?? []
        let visibleMachineGroups = machineGroups.filter { !$0.projects.isEmpty || !$0.solo.isEmpty }
        let solo = SteadyRows.rows(HHome.stable(home.shownSolo, seen: soloSeen.places), kept: kept?.solo, live: live)

        List {
            if let hub = hubs.hub(activeSpaceId ?? ""), !hub.visiblePairRequests.isEmpty {
                Section {
                    ForEach(hub.visiblePairRequests, id: \.requestID) { req in
                        PairRequestCard(hub: hub, request: req) {
                            actions.openPairApproval(.hubRequest(hubId: hub.id, requestId: req.requestID, prefetched: req))
                        }
                    }
                } header: {
                    header("登录请求")
                }
                .listRowBackground(Color.surface)
            }
            if let hub = hubs.hub(activeSpaceId ?? ""),
               HubPluginApprovalStore.noticeText(hub.pluginApprovals.items) != nil {
                Section {
                    HubPluginApprovalNoticeButton(hub: hub) {
                        nav.open(.plugins(hubId: hub.id))
                    }
                }
                .listRowBackground(Color.surface)
            }
            if !needYou.isEmpty {
                Section {
                    ForEach(HNeedYouEntry.group(needYou)) { entry in
                        switch entry {
                        case .single(let item):
                            HNeedYouRow(
                                hubs: hubs,
                                item: item,
                                card: card(item.worker ?? item.session),
                                onOpen: { open(item.worker ?? item.session, atAsk: true) }
                            )
                        case .batch(let batch):
                            HInterruptedBatchRow(hubs: hubs, batch: batch) { s in
                                open(s, atAsk: true)
                            }
                        }
                    }
                } header: {
                    needYouHeader(count: home.asking > 0 ? home.asking : needYou.count)
                }
                .listRowBackground(Color.surface)
            }
            if !visibleMachineGroups.isEmpty {
                ForEach(visibleMachineGroups) { g in
                    let defaultExpanded = g.id == visibleMachineGroups.first?.id
                    let expanded = machineExpansion.isExpanded(g.id, defaultExpanded: defaultExpanded)
                    Section {
                        if expanded {
                            ForEach(g.projects) { p in
                                projectRow(p, home: home, duplicateNames: duplicateNames, activeFleet: activeFleet)
                            }
                            // R4: this machine's 独行 sessions collapse into one project-like row
                            // and expand in place one level indented (ui-guidelines 1.9, 4.3, 7.6).
                            if !g.solo.isEmpty {
                                let soloId = HSoloGroup.expansionId(for: g.id)
                                let soloExpanded = machineExpansion.isExpanded(soloId, defaultExpanded: false)
                                let soloSummary = HSoloGroup(sessions: g.solo, children: home.sections.children)
                                HSoloGroupRow(summary: soloSummary, expanded: soloExpanded, style: .phoneList) {
                                    Motion.animate(Motion.snappy) {
                                        machineExpansion.toggle(soloId, defaultExpanded: false)
                                    }
                                }
                                if soloExpanded {
                                    ForEach(g.solo) { s in
                                        HSoloRow(hubs: hubs, item: s, card: card(s), onOpen: { open(s) })
                                            .padding(.leading, HSoloGroupRow.Style.phoneList.childIndent)
                                            .sessionActions(s, hubs: hubs, board: board, onEnd: { ending = $0 })
                                    }
                                }
                            }
                        }
                    } header: {
                        MachineGroupHeader(group: g, expanded: expanded) {
                            Motion.animate(Motion.snappy) {
                                machineExpansion.toggle(g.id, defaultExpanded: defaultExpanded)
                            }
                        }
                    }
                    .listRowBackground(Color.surface)
                }
                if canAdd {
                    Section {
                        Button("添加项目", systemImage: "plus") { actions.addProject(activeSpaceId) }
                            .buttonStyle(.bordered)
                    }
                    .listRowBackground(Color.surface)
                }
            } else if canAdd && !home.isEmpty {
                Section {
                    Button("添加项目", systemImage: "plus") { actions.addProject(activeSpaceId) }
                        .buttonStyle(.bordered)
                }
                .listRowBackground(Color.surface)
            }
            // Solo sessions now live under their machine groups; keep the full
            // global solo page reachable (Route.solo -> HSoloAllPage).
            if home.soloCount > 0 {
                Section {
                    NavigationLink(value: Route.solo) {
                        Text("全部 \(home.soloCount) 个独行会话")
                            .font(.dsBase)
                            .foregroundStyle(Color.textSecondary)
                            .frame(minHeight: Space.huge)
                    }
                }
                .listRowBackground(Color.surface)
            }
            if home.isEmpty && projects.isEmpty {
                Section {
                    ContentUnavailableView {
                        Label("还没有会话", systemImage: "flame")
                    } description: {
                        Text("派活给一个 Keeper，它会拆成任务、开会话。")
                    } actions: {
                        VStack(spacing: 10) {
                            Button { actions.askKeeper(KeeperAsk()) } label: { Text("派活").fixedSize() }
                                .buttonStyle(.glassProminent).tint(.ember)
                            if canAdd {
                                Button("添加项目") { actions.addProject(activeSpaceId) }
                                    .buttonStyle(.glass)
                            }
                        }
                    }
                }
                .listRowBackground(Color.clear)
            }
        }
        .listStyle(.insetGrouped)
        .bonfireTrayBackground()
        .listSectionSpacing(Space.xl)
        .contentMargins(.top, Space.xs, for: .scrollContent)
        .scrollPosition($scrollPosition)
        .onScrollGeometryChange(for: CGFloat.self) { $0.contentOffset.y } action: { _, y in
            if let sid = activeSpaceId { memory?.setAgentsScrollOffset(y, for: sid) }
        }
        .onChange(of: activeSpaceId, initial: true) { _, sid in
            needYouSeen = RowOrder()
            soloSeen = RowOrder()
            steady = nil
            if let sid, let saved = memory?.agentsScrollOffset(for: sid) {
                scrollPosition.scrollTo(y: saved)
            }
        }
        .motion(Motion.sheet, value: home.sections.shape)
        .motion(Motion.bouncy, value: home.asking)
        .holdsFleets(hold, hubs)
        .onChange(of: home.needYou.map(\.id), initial: true) { _, ids in
            needYouSeen.update(ids)
        }
        .onChange(of: home.shownSolo.map(\.id), initial: true) { _, ids in
            soloSeen.update(ids)
        }
        .onChange(of: asks.typing != nil) { _, on in
            steady = on ? SteadyRows(needYou: needYou.map(\.id), smiths: [], groups: [], solo: solo) : nil
        }
        .refreshable { await hubs.refresh() }
        .safeAreaInset(edge: .bottom) {
            if let n = board.current {
                NoticeLine(kind: n.kind, text: n.text, action: n.action)
                    .font(.footnote)
                    .noticeSurface()
                    .contentShape(.rect)
                    .onTapGesture { if n.kind != .progress { board.clear() } }
                    .padding(.horizontal, 16).padding(.bottom, 8)
                    .transition(.blurReplace)
                    .id(n.id)
            }
        }
        .motion(Motion.snappy, value: board.shape)
        .environment(board)
        .endConfirmation($ending, hubs: hubs, board: board)
        .removeProjectConfirmation($removingProject, inFlight: $removingProjectId, hubs: hubs, board: board)
    }

    private func steadyNeedYou(_ current: [HNeedYouItem], kept: [String]?, live: [String: HubSession], home: HHome) -> [HNeedYouItem] {
        let stable = current.sorted {
            (needYouSeen.places[$0.id] ?? Int.max, $0.id) < (needYouSeen.places[$1.id] ?? Int.max, $1.id)
        }
        guard let kept else { return stable }
        let byId = Dictionary(uniqueKeysWithValues: stable.map { ($0.id, $0) })
        let stayed = kept.compactMap { id -> HNeedYouItem? in
            if let existing = byId[id] { return existing }
            guard let liveSession = live[id] else { return nil }
            return HNeedYouItem(
                session: liveSession,
                worker: nil,
                title: HNames.of(liveSession),
                whereLabel: HNames.whereLabel(liveSession),
                question: liveSession.nowLine
            )
        }
        let stayIds = Set(stayed.map(\.id))
        return stayed + stable.filter { !stayIds.contains($0.id) }
    }

    /// `atAsk`: from 「需要你」, scroll to the waiting card (layout.md 12.1).
    private func open(_ s: HubSession, atAsk: Bool = false) {
        nav.open(.session(hub: s.hubId, key: s.session.ref.key, openAtAsk: atAsk))
    }

    private func card(_ s: HubSession) -> Interaction? {
        hubs.hub(s.hubId).flatMap { hold.fleet($0).userCard(s.session) }
    }

    /// One project row inside a machine group: the same navigation, context
    /// menu and long-press pin action as the former flat project section.
    @ViewBuilder
    private func projectRow(
        _ p: Project,
        home: HHome,
        duplicateNames: Set<String>,
        activeFleet: Fleet?
    ) -> some View {
        let state = projectTreeState(for: p, children: home.sections.children)
        let parts = HProjectParts(project: p, children: home.sections.children)
        let note = duplicateNames.contains(p.name)
            ? AddProjectDisplay.disambiguator(for: p, fleet: activeFleet)
            : nil
        let pinned = pins?.names.contains(p.name) ?? false
        NavigationLink(value: Route.project(p.name, hubId: p.hubId, projectId: p.projectId)) {
            HProjectListRow(project: p, subtitle: parts.subtitle, placeNote: note, state: state)
        }
        .contextMenu {
            ProjectMenu(
                project: p,
                fleet: activeFleet,
                canStartLeader: hubs.hub(p.hubId ?? activeSpaceId ?? "")?.hasUserLeaders == true,
                canRemove: hubs.canRemoveProject(p),
                isRemoving: removingProjectId == p.projectId
            ) {
                removingProject = p
            }
        }
        .accessibilityAction(named: pinned ? "取消置顶" : "置顶") {
            Motion.animate(Motion.snappy) { pins?.toggle(p.name) }
        }
    }

    private func needYouHeader(count: Int) -> some View {
        HStack(spacing: Space.sm) {
            Text("需要你")
                .font(.sectionLabel)
                .foregroundStyle(Color.textSecondary)
            Text("\(count)")
                .font(.badgeCount)
                .foregroundStyle(.white)
                .padding(.horizontal, Space.sm)
                .padding(.vertical, Space.xxs)
                .background(StateTone.needsYouBadge, in: .capsule)
        }
        .textCase(nil)
        .accessibilityElement(children: .combine)
        .accessibilityLabel("需要你 \(count)")
        .accessibilityAddTraits(.isHeader)
    }

    /// A group's title, quiet section label (design-system 3.1, 3.2).
    private func header(_ title: String, trailing: String? = nil) -> some View {
        HStack(spacing: Space.sm) {
            Text(title)
            Spacer(minLength: 0)
            if let trailing { Text(trailing) }
        }
        .font(.sectionLabel)
        .foregroundStyle(Color.textSecondary)
        .textCase(nil)
        .accessibilityElement(children: .combine)
        .accessibilityAddTraits(.isHeader)
    }
}
