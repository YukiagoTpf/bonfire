import SwiftUI

// Reusable native SwiftUI components for the single Home screen (design-system 5.3, 6, 7.1).

/// Compact task progress ring with 「3/5」 label (docs/design-system.md 6, 7.1).
/// Uses ember stroke while working, muted ink/secondary otherwise.
struct TaskRing: View {
    let done: Int
    let total: Int
    var working: Bool = false
    var size: CGFloat = 14
    var strokeWidth: CGFloat = 2
    var inactiveColor: Color = .textSecondary

    private var fraction: Double {
        guard total > 0 else { return 0 }
        return min(1, max(0, Double(done) / Double(total)))
    }

    var body: some View {
        HStack(spacing: Space.xs) {
            ZStack {
                Circle()
                    .stroke(Color.lineStrong, lineWidth: strokeWidth)
                Circle()
                    .trim(from: 0, to: fraction)
                    .stroke(
                        working ? Color.ember : inactiveColor,
                        style: StrokeStyle(lineWidth: strokeWidth, lineCap: .round)
                    )
                    .rotationEffect(.degrees(-90))
                    .motion(Motion.easeOut(Motion.slow), value: fraction)
            }
            .frame(width: size, height: size)
            Text("\(done)/\(total)")
                .font(size >= 20 ? .dsSmMedium : .rowMeta)
                .monospacedDigit()
                .foregroundStyle(size >= 20 ? Color.textPrimary : Color.textSecondary)
        }
        .fixedSize()
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("任务进度 \(done) 项已完成，共 \(total) 项")
    }
}

/// Hearth filament (炉丝): a thin (~1.5 pt) inset hairline along the top edge of the
/// Fire Keeper card with transparent ends and ember/red glow in the middle:
/// breathing 3.2 s while working, steady red when needing you, gone when idle
/// (docs/design-system.md 5.2, 5.3, 7.1).
struct HearthFilament: View {
    enum State: Equatable {
        case idle
        case working
        case needs
    }

    let state: State

    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @SwiftUI.State private var pulse = false

    var body: some View {
        let color: Color = state == .needs ? StateTone.needsYou.dot : Color.ember
        let opacity: Double = {
            switch state {
            case .idle: 0
            case .needs: 0.84
            case .working: reduceMotion ? 0.52 : (pulse ? 0.68 : 0.28)
            }
        }()

        Capsule()
            .fill(
                LinearGradient(
                    colors: [.clear, color, .clear],
                    startPoint: .leading,
                    endPoint: .trailing
                )
            )
            .frame(height: 1.5)
            .padding(.horizontal, Space.xl)
            .opacity(opacity)
            .onAppear { syncPulse() }
            .onChange(of: state) { _, _ in syncPulse() }
            .onDisappear { pulse = false }
            .accessibilityHidden(true)
    }

    private func syncPulse() {
        guard state == .working, !reduceMotion else {
            pulse = false
            return
        }
        pulse = false
        Motion.animate(Motion.hearthBreath, reduced: reduceMotion) {
            pulse = true
        }
    }
}

/// The row speaks the full summary. Each visible count already has a state mark.
struct HFireKeeperSummary: View {
    let keeper: HomeModel.FireKeeper
    let fleet: Fleet

    var body: some View {
        if (keeper.sessionId == nil && fleet.hiddenFireKeeper != nil) || (keeper.waiting == 0 && keeper.working == 0) {
            Text(HomeLayoutRules.fireKeeperSummary(keeper, fleet: fleet))
        } else {
            HStack(spacing: Space.xs) {
                if keeper.waiting > 0 {
                    HStateMark(kind: .asks, size: 9, slot: false)
                    Text("\(keeper.waiting)")
                }
                if keeper.working > 0 {
                    HStateMark(kind: .working, size: 9, slot: false)
                    Text("\(keeper.working)")
                }
            }
            .accessibilityHidden(true)
        }
    }
}

/// Machine group header for the single Home screen and iPad sidebar (docs/design-system.md 3.5, 4.2, 7.1):
/// leading disclosure chevron (16 pt slot), online/offline mark, machine name (500),
/// summary 「3 项目 · 2 个工作中」, and trailing ⋯ button opening machine details.
struct HomeMachineHeader: View {
    let machine: HomeModel.Machine
    let expanded: Bool
    let toggle: () -> Void
    let onDetails: () -> Void

    var body: some View {
        HStack(spacing: Space.sm) {
            Button(action: toggle) {
                HStack(spacing: Space.sm) {
                    Image(systemName: "chevron.right")
                        .font(.dsXsMedium)
                        .foregroundStyle(Color.textTertiary)
                        .rotationEffect(.degrees(expanded ? 90 : 0))
                        .frame(width: HStateMark.slotSize, height: HStateMark.slotSize)
                        .accessibilityHidden(true)
                    HStateMark(kind: machine.online ? .unseen : .offline, size: 8, slot: true)
                        .accessibilityHidden(true)
                    Text(machine.name)
                        .font(.sectionLabel)
                        .foregroundStyle(machine.online ? Color.textPrimary : Color.textTertiary)
                        .lineLimit(1)
                    Text(HomeLayoutRules.machineMeta(machine))
                        .font(.rowMeta)
                        .foregroundStyle(machine.online ? Color.textSecondary : Color.textTertiary)
                        .lineLimit(1)
                    Spacer(minLength: Space.xs)
                }
                .frame(minHeight: 44)
                .contentShape(.rect)
            }
            .buttonStyle(.plain)
            .accessibilityElement(children: .combine)
            .accessibilityLabel(spokenLabel)
            .accessibilityValue(expanded ? "已展开" : "已收起")
            .accessibilityAddTraits(.isHeader)
            .accessibilityIdentifier("home.machine.\(machine.id)")

            Button(action: onDetails) {
                Image(systemName: "ellipsis")
                    .font(.dsSmMedium)
                    .foregroundStyle(Color.textSecondary)
                    .frame(width: 44, height: 44, alignment: .trailing)
                    .contentShape(.rect)
            }
            .buttonStyle(.plain)
            .accessibilityLabel("\(machine.name) 的详情")
        }
        .textCase(nil)
    }

    private var spokenLabel: String {
        var parts = [machine.name, HomeLayoutRules.machineMeta(machine)]
        if machine.waiting > 0 { parts.append("\(machine.waiting) 个待处理") }
        return parts.joined(separator: "，")
    }
}

/// Settings & management page pushed from the Home toolbar gear icon (docs/design-system.md 7.1).
/// Reuses all existing management pages, boards, spaces, and search without keeping a duplicate sidebar.
struct HomeSettingsPage: View {
    let hubs: Hubs
    let updates: Updates
    var spaceId: String? = nil

    @Environment(Navigator.self) private var nav
    @Environment(\.appActions) private var actions
    @State private var searchQuery = ""

    private var activeSpaceId: String? { spaceId ?? hubs.activeHub?.id }
    private var activeHub: Hub? { activeSpaceId.flatMap { hubs.hub($0) } }

    var body: some View {
        let hub = activeHub
        let query = searchQuery.trimmingCharacters(in: .whitespacesAndNewlines)
        let allProjects = hubs.projects(hubId: hub?.id)
        let listed = hubs.listed(hubId: hub?.id)
        let machines = hub.map { h in hubs.machines(h, h.fleet) } ?? []

        List {
            if !query.isEmpty {
                searchResults(query: query, projects: allProjects, sessions: listed, machines: machines, hubId: hub?.id ?? "")
            } else {
                if let hub, SpaceRules.shouldShowSwitcher(hubCount: hubs.hubs.count) {
                    Section("空间") {
                        HSpaceSwitcher(
                            hubs: hubs,
                            active: hub,
                            onSelect: { hubs.selectSpace($0) },
                            onEditAppearance: { nav.open(.spaceSettings(hub: $0)) }
                        )
                        .listRowInsets(EdgeInsets(top: Space.sm, leading: Space.lg, bottom: Space.sm, trailing: Space.sm))
                    }
                    .listRowBackground(Color.surface)
                }

                if let hub, !machines.isEmpty {
                    Section("电脑") {
                        ForEach(machines, id: \.machineID) { m in
                            let online = m.online && !(hub.demo ? hub.debugOffline : hub.isStale)
                            Button { nav.open(.machine(hub: hub.id, machine: m.machineID)) } label: {
                                BonfireRow(
                                    leadingSlot: .mark,
                                    title: m.name,
                                    titleColor: online ? .textPrimary : .textTertiary
                                ) {
                                    HStateMark(kind: online ? .unseen : .offline, size: 8, slot: true)
                                } subtitle: {
                                    Text(online ? "在线" : "离线")
                                } trailing: {
                                    Image(systemName: "chevron.right")
                                        .font(.dsSmMedium)
                                        .foregroundStyle(Color.textTertiary)
                                }
                            }
                            .buttonStyle(.plain)
                        }
                    }
                    .listRowBackground(Color.surface)
                }

                Section("管理") {
                    if let hub, hubs.hubs.count > 1 {
                        settingRow("空间外观", symbol: "paintbrush") { nav.open(.spaceSettings(hub: hub.id)) }
                    }
                    if let hub, hub.canManagePlugins {
                        settingRow("插件", symbol: "puzzlepiece.extension") { nav.open(.plugins(hubId: hub.id)) }
                    }
                    if let hub {
                        ForEach(hubs.boards(hubId: hub.id)) { entry in
                            settingRow("\(entry.name) 看板", symbol: "rectangle.split.3x1") { nav.open(entry.route) }
                        }
                    }
                    if hubs.canAddProject(in: hub?.id) {
                        settingRow("添加项目", symbol: "folder.badge.plus") { actions.addProject(hub?.id) }
                    }
                    settingRow("头像", symbol: "face.smiling") { nav.open(.avatars) }
                    if hub?.hasBriefs == true {
                        settingRow(HNames.agentsRules, symbol: "line.3.horizontal.decrease") { nav.open(.homeRules) }
                    }
                    if let hub, hub.canInvite {
                        settingRow("添加电脑", symbol: "desktopcomputer.and.arrow.down") { nav.open(.addMachine(hub: hub.id)) }
                        settingRow("添加设备", symbol: "qrcode") { nav.open(.addDevice(hub: hub.id)) }
                    }
                    if let hub, hub.account.role == "owner" {
                        settingRow("扫码登录电脑", symbol: "qrcode.viewfinder", action: actions.scanApprove)
                    }
                    settingRow("通知", symbol: "bell", action: actions.notifySettings)
                    settingRow("添加 Firelink", symbol: "plus", action: actions.addHub)
                    Button(action: actions.updates) {
                        HStack(spacing: Space.lg) {
                            Image(systemName: "arrow.down.circle")
                                .foregroundStyle(Color.textSecondary)
                                .frame(width: 24)
                            Text(updates.offer.map { "App 更新 · 有新版本 \($0.build)" } ?? "App 更新")
                                .font(.rowTitle)
                                .foregroundStyle(Color.textPrimary)
                            Spacer(minLength: 0)
                        }
                        .contentShape(.rect)
                    }
                    .buttonStyle(.plain)
                    if let hub {
                        FirelinkManagementRows(hubs: hubs, hub: hub)
                    }
                }
                .listRowBackground(Color.surface)
            }
        }
        .listStyle(.insetGrouped)
        .bonfireTrayBackground()
        .searchable(text: $searchQuery, prompt: "搜索项目、会话、电脑")
        .navigationTitle("设置")
        .navigationBarTitleDisplayMode(.inline)
    }

    private func settingRow(_ title: String, symbol: String, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            HStack(spacing: Space.lg) {
                Image(systemName: symbol)
                    .foregroundStyle(Color.textSecondary)
                    .frame(width: 24)
                    .accessibilityHidden(true)
                Text(title)
                    .font(.rowTitle)
                    .foregroundStyle(Color.textPrimary)
                Spacer(minLength: 0)
                Image(systemName: "chevron.right")
                    .font(.dsSmMedium)
                    .foregroundStyle(Color.textTertiary)
                    .accessibilityHidden(true)
            }
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
    }

    @ViewBuilder
    private func searchResults(
        query: String,
        projects: [Project],
        sessions: [HubSession],
        machines: [Bonfire_V1_Machine],
        hubId: String
    ) -> some View {
        let matchedProjects = projects.filter { $0.name.localizedStandardContains(query) }
        let matchedSessions = sessions.filter {
            $0.goal.localizedStandardContains(query)
                || $0.session.title.localizedStandardContains(query)
                || $0.project.localizedStandardContains(query)
        }
        let matchedMachines = machines.filter { $0.name.localizedStandardContains(query) }

        if !matchedProjects.isEmpty {
            Section("项目") {
                ForEach(matchedProjects) { p in
                    Button { nav.open(.project(p.name, hubId: p.hubId, projectId: p.projectId)) } label: {
                        BonfireRow(leadingSlot: .avatarCompact, density: .compact, title: projectTitle(p.name)) {
                            ProjectFace(project: p, size: RowLeadingSlot.avatarCompact.width)
                        } subtitle: {
                            EmptyView()
                        } trailing: {
                            Image(systemName: "chevron.right").font(.dsSmMedium).foregroundStyle(Color.textTertiary)
                        }
                    }
                    .buttonStyle(.plain)
                }
            }
            .listRowBackground(Color.surface)
        }

        if !matchedSessions.isEmpty {
            Section("会话") {
                ForEach(matchedSessions.prefix(20)) { s in
                    Button { nav.open(.session(hub: s.hubId, key: s.session.ref.key)) } label: {
                        BonfireRow(leadingSlot: .avatarCompact, density: .compact, title: s.goal) {
                            SessionFace(hubId: s.hubId, session: s.session, project: s.project, size: RowLeadingSlot.avatarCompact.width)
                        } subtitle: {
                            Text([projectTitle(s.project), s.machine].filter { !$0.isEmpty }.joined(separator: " · "))
                        } trailing: {
                            Image(systemName: "chevron.right").font(.dsSmMedium).foregroundStyle(Color.textTertiary)
                        }
                    }
                    .buttonStyle(.plain)
                }
            }
            .listRowBackground(Color.surface)
        }

        if !matchedMachines.isEmpty {
            Section("电脑") {
                ForEach(matchedMachines, id: \.machineID) { m in
                    Button { nav.open(.machine(hub: hubId, machine: m.machineID)) } label: {
                        BonfireRow(leadingSlot: .mark, density: .compact, title: m.name) {
                            HStateMark(kind: m.online ? .unseen : .offline, size: 8, slot: true)
                        } subtitle: {
                            EmptyView()
                        } trailing: {
                            Image(systemName: "chevron.right").font(.dsSmMedium).foregroundStyle(Color.textTertiary)
                        }
                    }
                    .buttonStyle(.plain)
                }
            }
            .listRowBackground(Color.surface)
        }

        if matchedProjects.isEmpty && matchedSessions.isEmpty && matchedMachines.isEmpty {
            ContentUnavailableView.search(text: query)
                .listRowBackground(Color.clear)
        }
    }
}
