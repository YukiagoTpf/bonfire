import SwiftUI

/// Single iPhone Home screen (docs/design-system.md 7.1), driven by `buildHomeModel`:
/// 1. Toolbar: space switcher (name; one word only when Firelink is unhealthy) + settings icon.
/// 2. At most one banner (offline/cache, pending login request, plugin write approval).
/// 3. 需要你: hidden when empty; single red count badge; up to 3 visible rows with one-tap
///    「允许这一次」 (only when `canAllowOnce`) or 「回答」 (Decision sheet); 「还有 N 项」 overflow.
/// 4. Fire Keeper row: avatar, live summary 「3 个在跑 · 1 个等你」, hearth filament when working.
/// 5. Machine sections in model order with `expandedByDefault`: header (disclosure, online mark,
///    name, 「3 项目 · 2 在跑」, trailing ⋯), project rows (avatar, name, activity, mark, task ring),
///    last row 「独行 N」.
/// 6. One prominent button 「派活」 bottom trailing (the only `.borderedProminent` on Home).
struct HHomePage: View {
    let hubs: Hubs
    var spaceId: String? = nil
    var memory: SpaceViewMemory? = nil

    @Environment(Navigator.self) private var nav
    @Environment(PinnedProjects.self) private var pins: PinnedProjects?
    @Environment(\.appActions) private var actions
    @Environment(HAsks.self) private var asks

    @State private var hold = FleetHold()
    @State private var machineExpansion = MachineGroupExpansion()
    @State private var board = NoticeBoard()
    @State private var ending: HubSession?
    @State private var removingProject: Project?
    @State private var removingProjectId: String?
    @State private var scrollPosition = ScrollPosition(y: 0)
    @State private var quickAllowBusy: Set<String> = []
    @State private var quickAllowDone: Set<String> = []

    private var activeSpaceId: String? { spaceId ?? hubs.activeHub?.id }
    private var activeHub: Hub? { activeSpaceId.flatMap { hubs.hub($0) } }

    var body: some View {
        let hub = activeHub
        let fleet = hub.map { hold.fleet($0) } ?? Fleet()
        let ledger = hub.map { $0.hasLedger || !fleet.projects.isEmpty } ?? false
        let pinnedSet = Set(pins?.names ?? [])
        let model = hubs.homeModel(for: activeSpaceId, fleet: hold.fleet, pinned: pinnedSet)
        let banner = HomeLayoutRules.primaryBanner(for: hub)
        let listed = hubs.listed(hubId: activeSpaceId, hold.fleet)
        let projects = hubs.projects(hubId: activeSpaceId, hold.fleet)
        let projectsById = Dictionary(uniqueKeysWithValues: projects.compactMap { p -> (String, Project)? in
            let key = ledger ? (p.projectId?.nonEmpty ?? p.name) : p.name
            return (key, p)
        })
        let visibleMachines = model.machines.filter { !$0.projects.isEmpty || $0.soloCount > 0 || !$0.online }
        let soloByMachine = Dictionary(
            grouping: listed.filter { s in
                s.session.hostStatus != .notRunning
                    && s.session.doneAtMs == 0
                    && !s.session.isFireKeeper
                    && s.session.role != .worker
                    && !s.onBoard
                    && (s.session.role == .unspecified || (ledger ? s.session.projectID.isEmpty : s.project.isEmpty))
            },
            by: { $0.session.ref.machineID }
        )

        List {
            if let banner {
                bannerSection(banner)
            }

            if !model.needYou.visible.isEmpty {
                needYouSection(
                    model.needYou,
                    fleet: fleet,
                    ledger: ledger,
                    hubId: hub?.id ?? ""
                )
            }

            fireKeeperSection(model.fireKeeper, hubId: hub?.id ?? "")

            ForEach(visibleMachines, id: \.id) { machine in
                machineSection(
                    machine,
                    hub: hub,
                    fleet: fleet,
                    projectsById: projectsById,
                    soloSessions: soloByMachine[machine.id] ?? []
                )
            }

            if visibleMachines.isEmpty && model.needYou.visible.isEmpty {
                Section {
                    ContentUnavailableView {
                        Label("还没有会话", systemImage: "flame")
                    } description: {
                        Text("点右下角「派活」给 Keeper 安排任务，或自己开一个会话。")
                    }
                }
                .listRowBackground(Color.clear)
            }
        }
        .listStyle(.insetGrouped)
        .bonfireTrayBackground()
        .listSectionSpacing(Space.xl)
        .contentMargins(.top, Space.xs, for: .scrollContent)
        .contentMargins(.bottom, 84, for: .scrollContent)
        .scrollPosition($scrollPosition)
        .onScrollGeometryChange(for: CGFloat.self) { $0.contentOffset.y } action: { _, y in
            if let sid = activeSpaceId { memory?.setAgentsScrollOffset(y, for: sid) }
        }
        .onChange(of: activeSpaceId, initial: true) { _, sid in
            if let sid, let saved = memory?.agentsScrollOffset(for: sid) {
                scrollPosition.scrollTo(y: saved)
            }
        }
        .motion(Motion.bouncy, value: model.needYou.visible.count + model.needYou.overflow.count)
        .holdsFleets(hold, hubs)
        .refreshable { await hubs.refresh() }
        .navigationTitle(hub?.name ?? "Bonfire")
        .navigationBarTitleDisplayMode(.large)
        .toolbarTitleMenu {
            if hubs.hubs.count > 1 {
                ForEach(hubs.hubs) { h in
                    let isCurrent = h.id == activeSpaceId
                    let hasWaiting = !isCurrent && SpaceRules.hasWaiting(hub: h, hubs: hubs)
                    Button {
                        hubs.selectSpace(h.id)
                    } label: {
                        if isCurrent {
                            Label(h.name, systemImage: "checkmark")
                        } else if hasWaiting {
                            Label("\(h.name) · 有待答", systemImage: "circle.fill")
                        } else {
                            Text(h.name)
                        }
                    }
                }
            }
        }
        .toolbar {
            if let unhealthy = HomeLayoutRules.unhealthyWord(for: hub) {
                ToolbarItem(placement: .topBarLeading) {
                    Text(unhealthy)
                        .font(.dsXsMedium)
                        .foregroundStyle(Color.warning)
                        .padding(.horizontal, Space.md)
                        .padding(.vertical, Space.xs)
                        .background(Color.sunken, in: .capsule)
                        .accessibilityLabel("Firelink \(unhealthy)")
                }
            }
            ToolbarItem(placement: .topBarTrailing) {
                Button("设置", systemImage: "gearshape") {
                    nav.open(.settings)
                }
            }
        }
        .overlay(alignment: .bottomTrailing) {
            dispatchButton
        }
        .safeAreaInset(edge: .bottom) {
            if let n = board.current {
                NoticeLine(kind: n.kind, text: n.text, action: n.action)
                    .font(.dsSm)
                    .noticeSurface()
                    .contentShape(.rect)
                    .onTapGesture { if n.kind != .progress { board.clear() } }
                    .padding(.horizontal, Space.xl)
                    .padding(.bottom, 64)
                    .motionTransition(.blurReplace)
                    .id(n.id)
            }
        }
        .motion(Motion.snappy, value: board.shape)
        .environment(board)
        .endConfirmation($ending, hubs: hubs, board: board)
        .removeProjectConfirmation($removingProject, inFlight: $removingProjectId, hubs: hubs, board: board)
    }

    // MARK: - Sections

    @ViewBuilder
    private func bannerSection(_ banner: HomeBanner) -> some View {
        Section {
            switch banner {
            case .unreachable(let info):
                HSpaceStatusBar(banner: info) { hubs.reconnect(info.hubId) }
                    .listRowInsets(EdgeInsets())
            case .pairRequest(let hubId, let count, let first):
                if let hub = hubs.hub(hubId) {
                    Button {
                        actions.openPairApproval(.hubRequest(hubId: hub.id, requestId: first.requestID, prefetched: first))
                    } label: {
                        NoticeLine(
                            kind: .warning,
                            text: count > 1 ? "有 \(count) 个待批登录请求" : "有待批登录请求：\(PairRequestDisplay.deviceName(first))",
                            goes: true
                        )
                        .font(.dsSm)
                    }
                    .buttonStyle(.plain)
                }
            case .pluginApproval(let hubId, let text):
                Button {
                    nav.open(.plugins(hubId: hubId))
                } label: {
                    NoticeLine(kind: .warning, text: text, goes: true)
                        .font(.dsSm)
                }
                .buttonStyle(.plain)
            }
        }
        .listRowBackground(Color.surface)
    }

    @ViewBuilder
    private func needYouSection(
        _ needYou: HomeModel.NeedYou,
        fleet: Fleet,
        ledger: Bool,
        hubId: String
    ) -> some View {
        let total = needYou.visible.count + needYou.overflow.count
        Section {
            ForEach(needYou.visible, id: \.decisionId) { row in
                needYouRow(row, fleet: fleet, ledger: ledger, hubId: hubId)
            }
            if !needYou.overflow.isEmpty {
                Button {
                    actions.openDecision(activeSpaceId, nil)
                } label: {
                    HStack(spacing: Space.lg) {
                        HStateMark(kind: .idle, slot: true)
                            .accessibilityHidden(true)
                        Text("还有 \(needYou.overflow.count) 项")
                            .font(.dsBaseMedium.monospacedDigit())
                            .foregroundStyle(Color.textSecondary)
                        Spacer(minLength: 0)
                        Image(systemName: "chevron.right")
                            .font(.dsSmMedium)
                            .foregroundStyle(Color.textTertiary)
                            .accessibilityHidden(true)
                    }
                    .frame(minHeight: 36)
                    .contentShape(.rect)
                }
                .buttonStyle(.plain)
                .accessibilityLabel("还有 \(needYou.overflow.count) 项需要你处理")
            }
        } header: {
            HStack(spacing: Space.sm) {
                Text("需要你")
                    .font(.sectionLabel)
                    .foregroundStyle(Color.textSecondary)
                Text("\(total)")
                    .font(.badgeCount)
                    .foregroundStyle(.white)
                    .padding(.horizontal, Space.sm)
                    .padding(.vertical, Space.xxs)
                    .background(StateTone.needsYouBadge, in: .capsule)
                    .contentTransition(.numericText(value: Double(total)))
            }
            .textCase(nil)
            .accessibilityElement(children: .combine)
            .accessibilityLabel("需要你 \(total)")
            .accessibilityAddTraits(.isHeader)
        }
        .listRowBackground(Color.surface)
    }

    private func needYouRow(
        _ row: HomeModel.NeedRow,
        fleet: Fleet,
        ledger: Bool,
        hubId: String
    ) -> some View {
        let info = HomeLayoutRules.needDisplay(row, fleet: fleet, ledger: ledger)
        let targetKey = row.interactionSessionId ?? row.targetSessionId
        let isBusy = quickAllowBusy.contains(row.decisionId)
        let isDone = quickAllowDone.contains(row.decisionId)

        return HStack(spacing: Space.md) {
            Button {
                nav.open(.session(hub: hubId, key: targetKey, openAtAsk: true))
            } label: {
                BonfireRow(leadingSlot: .mark, title: info.title) {
                    HStateMark(kind: row.kind == .error ? .error : .asks, slot: true)
                        .accessibilityHidden(true)
                } subtitle: {
                    Text("\(info.whereLabel) · \(info.subtitle)")
                } trailing: {
                    EmptyView()
                }
            }
            .buttonStyle(.plain)
            .accessibilityElement(children: .ignore)
            .accessibilityLabel("\(info.title)，\(info.whereLabel)，\(info.subtitle)")
            .accessibilityAddTraits(.isButton)
            .accessibilityHint("打开会话")

            if isDone {
                HStack(spacing: Space.xs) {
                    Image(systemName: "checkmark")
                    Text("已允许")
                }
                .font(.dsSmMedium)
                .foregroundStyle(Color.ink)
                .fixedSize()
                .motionTransition(.scale(scale: 0.9).combined(with: .opacity))
            } else if row.canAllowOnce, let cardId = row.interactionId {
                Button {
                    allowOnce(hubId: hubId, cardId: cardId, decisionId: row.decisionId)
                } label: {
                    Text("允许这一次")
                        .lineLimit(1)
                        .opacity(isBusy ? 0 : 1)
                        .overlay { if isBusy { ProgressView().controlSize(.small) } }
                }
                .answerStyle(primary: false)
                .controlSize(.small)
                .disabled(isBusy)
                .fixedSize()
                .accessibilityLabel("允许这一次：\(info.subtitle)")
            } else {
                Button("回答") {
                    actions.openDecision(activeSpaceId, row.decisionId)
                }
                .answerStyle(primary: false)
                .controlSize(.small)
                .fixedSize()
                .accessibilityLabel("回答 \(info.title)")
            }
        }
    }

    private func fireKeeperSection(_ fk: HomeModel.FireKeeper, hubId: String) -> some View {
        Section {
            Button {
                nav.open(.fireKeeper(hubId: hubId))
            } label: {
                BonfireRow(leadingSlot: .avatar, title: HNames.fireKeeper) {
                    FireKeeperAvatar(size: RowLeadingSlot.avatar.width, hubId: hubId, strict: true)
                } subtitle: {
                    Text(HomeLayoutRules.fireKeeperSummary(fk))
                        .monospacedDigit()
                } trailing: {
                    if fk.working > 0 {
                        HStateMark(kind: .working, slot: true)
                            .accessibilityHidden(true)
                    } else {
                        Image(systemName: "chevron.right")
                            .font(.dsSmMedium)
                            .foregroundStyle(Color.textTertiary)
                            .accessibilityHidden(true)
                    }
                }
            }
            .buttonStyle(.plain)
            .accessibilityElement(children: .combine)
            .accessibilityLabel("\(HNames.fireKeeper)，\(HomeLayoutRules.fireKeeperSummary(fk))")
        }
        .listRowBackground(
            ZStack(alignment: .top) {
                Color.surface
                HearthFilament(working: fk.working > 0)
            }
        )
    }

    @ViewBuilder
    private func machineSection(
        _ machine: HomeModel.Machine,
        hub: Hub?,
        fleet: Fleet,
        projectsById: [String: Project],
        soloSessions: [HubSession]
    ) -> some View {
        let expanded = machineExpansion.isExpanded(machine.id, defaultExpanded: machine.expandedByDefault)
        let soloId = HSoloGroup.expansionId(for: machine.id)
        let soloExpanded = machineExpansion.isExpanded(soloId, defaultExpanded: false)
        let hubId = hub?.id ?? ""

        Section {
            if expanded {
                ForEach(machine.projects, id: \.id) { proj in
                    projectRow(proj, machine: machine, hub: hub, fleet: fleet, project: projectsById[proj.id])
                }
                if machine.soloCount > 0 {
                    Button {
                        Motion.animate(Motion.snappy) {
                            machineExpansion.toggle(soloId, defaultExpanded: false)
                        }
                    } label: {
                        BonfireRow(leadingSlot: .avatar, title: "独行 \(machine.soloCount)") {
                            RoundedRectangle(cornerRadius: RowLeadingSlot.avatar.width * 0.28, style: .continuous)
                                .fill(Color.sunken)
                                .overlay {
                                    Image(systemName: "circle.dashed")
                                        .resizable()
                                        .scaledToFit()
                                        .frame(width: 16, height: 16)
                                        .foregroundStyle(Color.textSecondary)
                                }
                                .frame(width: RowLeadingSlot.avatar.width, height: RowLeadingSlot.avatar.width)
                                .accessibilityHidden(true)
                        } subtitle: {
                            EmptyView()
                        } trailing: {
                            Image(systemName: "chevron.right")
                                .font(.dsSmMedium)
                                .foregroundStyle(Color.textTertiary)
                                .rotationEffect(.degrees(soloExpanded ? 90 : 0))
                                .accessibilityHidden(true)
                        }
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel("独行 \(machine.soloCount) 个会话")
                    .accessibilityValue(soloExpanded ? "已展开" : "已收起")

                    if soloExpanded {
                        ForEach(soloSessions) { s in
                            HSoloRow(
                                hubs: hubs,
                                item: s,
                                card: hub?.fleet.userCard(s.session),
                                onOpen: { nav.open(.session(hub: s.hubId, key: s.session.ref.key)) }
                            )
                            .padding(.leading, RowDensity.phone.childIndent(for: .avatar))
                            .sessionActions(s, hubs: hubs, board: board, onEnd: { ending = $0 })
                        }
                    }
                }
            }
        } header: {
            HomeMachineHeader(
                machine: machine,
                expanded: expanded,
                toggle: {
                    Motion.animate(Motion.snappy) {
                        machineExpansion.toggle(machine.id, defaultExpanded: machine.expandedByDefault)
                    }
                },
                onDetails: {
                    if !hubId.isEmpty {
                        nav.open(.machine(hub: hubId, machine: machine.id))
                    }
                }
            )
        }
        .listRowBackground(Color.surface)
    }

    @ViewBuilder
    private func projectRow(
        _ proj: HomeModel.Project,
        machine: HomeModel.Machine,
        hub: Hub?,
        fleet: Fleet,
        project: Project?
    ) -> some View {
        let subtitle = HomeLayoutRules.projectSubtitle(proj, fleet: fleet, machineId: machine.id)
        let mark = proj.mark.stateMarkKind
        let pinned = pins?.names.contains(proj.name) ?? false
        let hubId = hub?.id ?? activeSpaceId

        NavigationLink(value: Route.project(proj.name, hubId: hubId, projectId: proj.id)) {
            BonfireRow(
                leadingSlot: .avatar,
                title: projectTitle(proj.name),
                titleColor: machine.online ? .textPrimary : .textTertiary
            ) {
                if let project {
                    ProjectFace(project: project, size: RowLeadingSlot.avatar.width)
                } else {
                    ProjectAvatar(name: proj.name, size: RowLeadingSlot.avatar.width)
                }
            } subtitle: {
                Text(subtitle)
            } trailing: {
                HStack(spacing: Space.sm) {
                    if let progress = proj.progress, progress.total > 0 {
                        TaskRing(done: progress.done, total: progress.total, working: proj.mark == .working)
                    }
                    if mark != .idle {
                        HStateMark(kind: mark, slot: true)
                            .accessibilityHidden(true)
                    }
                }
            }
        }
        .contextMenu {
            if let project {
                ProjectMenu(
                    project: project,
                    fleet: fleet,
                    canStartLeader: hub?.hasUserLeaders == true,
                    canRemove: hubs.canRemoveProject(project),
                    isRemoving: removingProjectId == project.projectId
                ) {
                    removingProject = project
                }
            }
        }
        .accessibilityAction(named: pinned ? "取消置顶" : "置顶") {
            Motion.animate(Motion.snappy) { pins?.toggle(proj.name) }
        }
    }

    // MARK: - Prominent Dispatch Button (design-system 2.3, 7.1)

    private var dispatchButton: some View {
        Button {
            actions.askKeeper(KeeperAsk())
        } label: {
            Label("派活", systemImage: "plus")
                .font(.dsBaseMedium)
                .padding(.horizontal, Space.sm)
                .padding(.vertical, Space.xs)
        }
        .buttonStyle(.borderedProminent)
        .tint(.ink)
        .foregroundStyle(Color.onInk)
        .buttonBorderShape(.capsule)
        .shadow(color: Color.black.opacity(0.18), radius: 10, x: 0, y: 4)
        .padding(.trailing, Space.xl)
        .padding(.bottom, Space.lg)
        .accessibilityLabel("派活")
    }

    // MARK: - Quick Allow (design-system 7.1)

    private func allowOnce(hubId: String, cardId: String, decisionId: String) {
        guard !quickAllowBusy.contains(decisionId) else { return }
        quickAllowBusy.insert(decisionId)
        let resolution = Resolution.with {
            $0.permission = .with {
                $0.allow = true
                $0.scope = .once
            }
        }
        Task {
            let err = await answerCard(hubs, hub: hubId, interaction: cardId, resolution)
            quickAllowBusy.remove(decisionId)
            if let err {
                board.fail("没允许成：\(err)")
            } else {
                Motion.animate(Motion.bouncy) {
                    quickAllowDone.insert(decisionId)
                }
                AccessibilityNotification.Announcement("已允许这一次").post()
                try? await Task.sleep(for: .milliseconds(900))
                quickAllowDone.remove(decisionId)
            }
        }
    }
}
