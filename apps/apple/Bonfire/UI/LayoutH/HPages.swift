import SwiftUI
import UIKit

/// The app's bonfire, as its icon draws it; the flame when the icon is not
/// to be had.
struct BonfireMark: View {
    var size: CGFloat = 28

    static let icon: UIImage? = {
        let icons = Bundle.main.infoDictionary?["CFBundleIcons"] as? [String: Any]
        let primary = icons?["CFBundlePrimaryIcon"] as? [String: Any]
        let files = primary?["CFBundleIconFiles"] as? [String] ?? []
        return files.reversed().lazy.compactMap { UIImage(named: $0) }.first ?? UIImage(named: "AppIcon")
    }()

    var body: some View {
        Group {
            if let icon = Self.icon {
                Image(uiImage: icon).resizable().scaledToFill()
                    .clipShape(.rect(cornerRadius: size * 0.225, style: .continuous))
            } else {
                Image(systemName: "flame.fill")
                    .resizable()
                    .scaledToFit()
                    .frame(width: size * 0.6, height: size * 0.6)
                    .foregroundStyle(Color.ember.gradient)
            }
        }
        .frame(width: size, height: size)
        .accessibilityHidden(true)
    }
}

/// The Fire Keeper's round avatar (docs/layout.md 12.3): renders the synced
/// `fire_keeper` persona image when set on the hub, otherwise falls back to the
/// app icon clipped to a circle.
struct FireKeeperAvatar: View {
    var size: CGFloat = 28
    var hubId: String? = nil
    var strict: Bool = false

    @Environment(Personas.self) private var personas: Personas?

    var body: some View {
        let custom = personas?.fireKeeperImage(hubId: hubId, strict: strict)
        Group {
            if let custom {
                Image(uiImage: custom).resizable().scaledToFill()
            } else if let icon = BonfireMark.icon {
                Image(uiImage: icon).resizable().scaledToFill()
            } else {
                ZStack {
                    Circle().fill(Color.ember.opacity(0.18))
                    Image(systemName: "flame.fill")
                        .resizable()
                        .scaledToFit()
                        .frame(width: size * 0.52, height: size * 0.52)
                        .foregroundStyle(Color.ember.gradient)
                }
            }
        }
        .frame(width: size, height: size)
        .clipShape(.circle)
        .accessibilityHidden(true)
    }
}

/// The Fire Keeper's page (layout H; the user's own agent): its
/// conversation, the width of the screen, without a title of its own: the
/// shell's bar above says whose page this is. A little warmth: the
/// bonfire on top of the conversation and the ember's glow behind it.
struct HFireKeeperPage: View {
    let hubs: Hubs
    var spaceId: String? = nil
    /// Turns the strip to the Agents page.
    var onAgents: () -> Void = {}

    @Environment(Navigator.self) private var nav
    @Environment(\.appActions) private var actions
    @State private var startSheet = false
    @State private var swapSheet: FireKeeperSwapTarget?

    private var activeSpaceId: String? { spaceId ?? hubs.activeHub?.id }
    private var activeHub: Hub? { hubs.hub(activeSpaceId ?? "") }
    private var swapBlocked: Bool {
        activeHub?.fireKeeperSwapPending != nil || activeHub?.fireKeeperSwap?.blocksNewFireKeeper == true
    }

    var body: some View {
        Group {
            if let (hub, key) = hubs.fireKeeper(in: activeSpaceId), let current = hub.fleet.sessions[key] {
                SessionView(hubs: hubs, hub: hub, key: key,
                            onOpen: { nav.open(.session(hub: hub.id, key: $0)) },
                            onNewSession: hub.account.role == "owner" ? actions.newSession : nil,
                            lead: AnyView(fireKeeperLead(hub, current: current)))
                    // Distinct view identity per (hub, key) so switching spaces never mixes drafts or scroll state.
                    .id("\(hub.id)|\(key)")
                    .background { FireKeeperGlow() }
                    .safeAreaInset(edge: .top, spacing: 0) {
                        VStack(spacing: 6) {
                            PairRequestNoticeButton(hub: hub) { req in
                                actions.openPairApproval(.hubRequest(hubId: hub.id, requestId: req.requestID, prefetched: req))
                            }
                            HubPluginApprovalNoticeButton(hub: hub) {
                                nav.open(.plugins(hubId: hub.id))
                            }
                            swapNotice(hub)
                        }
                        .padding(.horizontal, 16)
                        .padding(.vertical, 8)
                    }
            } else {
                emptyState
                    .background { FireKeeperGlow() }
                    .sheet(isPresented: $startSheet) {
                        HFireKeeperStartSheet(hubs: hubs, spaceId: activeSpaceId)
                    }
                    #if DEBUG
                    .onAppear {
                        if ProcessInfo.processInfo.environment["BONFIRE_DEMO_FK_SHEET"] == "1" {
                            startSheet = true
                        }
                    }
                    #endif
            }
        }
        .sheet(item: $swapSheet) { target in
            HFireKeeperStartSheet(hubs: hubs, spaceId: target.hubId, previous: target.previous)
        }
        .onChange(of: activeSpaceId) { _, _ in swapSheet = nil }
        #if DEBUG
        .onAppear {
            if ProcessInfo.processInfo.environment["BONFIRE_DEMO_FK_SWAP"] == "sheet",
               let (hub, key) = hubs.fireKeeper(in: activeSpaceId), let previous = hub.fleet.sessions[key] {
                swapSheet = FireKeeperSwapTarget(hubId: hub.id, previous: previous)
            }
        }
        #endif
    }

    private struct FireKeeperSwapTarget: Identifiable {
        let hubId: String
        let previous: SessionSummary
        var id: String { "\(hubId)|\(previous.ref.key)" }
    }

    private func fireKeeperLead(_ hub: Hub, current: SessionSummary) -> some View {
        let canSwap = hub.canSwapFireKeeper && hubs.fireKeeperPlaces(in: hub.id).contains {
            $0.hasSwapCap && $0.machineId == current.ref.machineID && $0.envId == current.ref.envID
        }
        let replaced = current.hasFireKeeperReplaces ? hub.fleet.sessions[current.fireKeeperReplaces.key] : nil
        let previous = replaced ?? hubs.endedFireKeeper(in: hub.id)?.session
        let fleetLine = HHome.fleetLine(hubs.listed(hubId: hub.id))
        return VStack(spacing: 8) {
            FireKeeperHero(hubId: hub.id, fleetLine: fleetLine)
            if !current.fireKeeperReplacedAgent.isEmpty {
                Text("接替了 \(fireKeeperAgentName(current.fireKeeperReplacedAgent)) 的 Fire Keeper")
                    .font(.footnote).foregroundStyle(.secondary)
            }
            if canSwap {
                Button("换 agent") { swapSheet = FireKeeperSwapTarget(hubId: hub.id, previous: current) }
                    .buttonStyle(.bordered).disabled(swapBlocked)
            }
            if let previous, previous.hostStatus == .notRunning {
                Button("看上次的对话") { nav.open(.session(hub: hub.id, key: previous.ref.key)) }
                    .buttonStyle(.plain).font(.footnote).foregroundStyle(.secondary)
            }
        }
    }

    @ViewBuilder
    private func swapNotice(_ hub: Hub) -> some View {
        if let pending = hub.fireKeeperSwapPending {
            NoticeLine(kind: .warning, text: pending)
        } else if let swap = hub.fireKeeperSwap, let text = swap.displayText {
            NoticeLine(kind: swap.phase == .failed ? .error : swap.phase == .unknown ? .warning : .info, text: text)
            if swap.handoffUnconfirmed {
                NoticeLine(kind: .warning, text: "旧 agent 的交接未确认，请查看原来的笔记。")
            }
        }
    }

    @ViewBuilder
    private var emptyState: some View {
        let hasLedger = hubs.hasLedger(in: activeSpaceId)
        let isOwner = hubs.canStartFireKeeper(in: activeSpaceId)
        let places = hubs.fireKeeperPlaces(in: activeSpaceId)
        let ended = hubs.endedFireKeeper(in: activeSpaceId)

        VStack(spacing: 8) {
            if let hub = hubs.hub(activeSpaceId ?? "") {
                PairRequestNoticeButton(hub: hub) { req in
                    actions.openPairApproval(.hubRequest(hubId: hub.id, requestId: req.requestID, prefetched: req))
                }
                .padding(.horizontal, 16)
                .padding(.top, 8)
                HubPluginApprovalNoticeButton(hub: hub) {
                    nav.open(.plugins(hubId: hub.id))
                }
                .padding(.horizontal, 16)
                .padding(.top, hub.visiblePairRequests.isEmpty ? 8 : 0)
                swapNotice(hub)
                    .padding(.horizontal, 16)
            }
        ContentUnavailableView {
            VStack(spacing: 12) {
                FireKeeperAvatar(size: 56, hubId: activeSpaceId, strict: activeSpaceId != nil)
                Text(HNames.fireKeeper).font(.title3.weight(.semibold))
            }
        } description: {
            if !hasLedger {
                Text("还没有 \(HNames.fireKeeper)。派活找各项目的 Keeper，在 \(HNames.agents) 页。")
            } else if !isOwner {
                Text("还没有 \(HNames.fireKeeper)，需由 owner 设备开启。")
            } else if places.isEmpty {
                Text("需要一台在线且启用了运行时的电脑才能开启 \(HNames.fireKeeper)。")
            } else {
                Text("记想法、存上下文，帮你跨项目协调各处的 Keeper。")
            }
        } actions: {
            VStack(spacing: 10) {
                if hasLedger && isOwner && !places.isEmpty && !swapBlocked {
                    Button { startSheet = true } label: {
                        Text("开一个 \(HNames.fireKeeper)").fixedSize()
                    }
                    .buttonStyle(.borderedProminent)
                    .tint(.ember)
                }
                Button("去 \(HNames.agents)", action: onAgents)
                    .buttonStyle(.glass)
                if hasLedger, let ended {
                    Button {
                        nav.open(.session(hub: ended.hubId, key: ended.session.ref.key))
                    } label: {
                        HStack(spacing: 4) {
                            Text("看上次的对话")
                            Image(systemName: "chevron.right").font(.caption2.weight(.semibold))
                        }
                        .font(.subheadline)
                        .foregroundStyle(.secondary)
                    }
                    .buttonStyle(.plain)
                    .padding(.top, 4)
                }
            }
        }
        }
    }
}

func fireKeeperAgentName(_ name: String) -> String {
    switch name {
    case "claude": "Claude Code"
    case "codex": "Codex"
    case "agy": "Agy"
    case "pi": "Pi"
    case "grok": "Grok"
    default: name.isEmpty ? "新 agent" : name
    }
}

extension Bonfire_V1_FireKeeperSwapStatus {
    var blocksNewFireKeeper: Bool {
        switch phase {
        case .waiting, .handoff, .ending, .starting, .unknown: true
        default: false
        }
    }

    var displayText: String? {
        switch phase {
        case .waiting: "等这一轮结束…"
        case .handoff: "正在交接…"
        case .ending: "正在结束旧会话…"
        case .starting: "正在启动新 agent…"
        case .succeeded: "已换成 \(fireKeeperAgentName(agent))"
        case .unknown: "新 agent 可能已经启动，请查看当前状态"
        case .failed:
            switch problem {
            case "target_unavailable": "目标启动配置不可用，请检查这台电脑的运行时设置"
            case "old_busy": "旧会话仍在工作，请等它结束或重新选择交接方式"
            case "end_failed", "end_unconfirmed": "没确认旧会话结束，请查看当前状态"
            case "start_failed": "没启动新 agent，请检查目标电脑后重新开启 Fire Keeper"
            default: "没换成 agent，请查看当前会话"
            }
        default: nil
        }
    }
}

/// On top of the Fire Keeper's conversation, scrolling away with it.
private struct FireKeeperHero: View {
    var hubId: String? = nil
    var fleetLine: String = ""

    var body: some View {
        VStack(spacing: 8) {
            FireKeeperAvatar(size: 56, hubId: hubId, strict: hubId != nil)
                .shadow(color: Color.ember.opacity(0.35), radius: 16, y: 4)
            Text(HNames.fireKeeper).font(.title3.weight(.semibold))
            Text(fleetLine.isEmpty ? "记想法、存上下文，看着各处的火" : fleetLine)
                .font(.footnote.monospacedDigit())
                .foregroundStyle(.secondary)
        }
        .frame(maxWidth: .infinity)
        .padding(.top, 12).padding(.bottom, 8)
        .accessibilityElement(children: .combine)
    }
}

/// The ember's warmth at the top of the page, faint, still: not an
/// animation (ui-guidelines 9.1), only colour.
struct FireKeeperGlow: View {
    @Environment(\.colorScheme) private var scheme

    var body: some View {
        ZStack {
            Color.bg
            LinearGradient(colors: [Color.ember.opacity(scheme == .dark ? 0.14 : 0.08), .clear],
                           startPoint: .top, endPoint: .init(x: 0.5, y: 0.45))
        }
        .ignoresSafeArea()
        .accessibilityHidden(true)
    }
}

extension Hubs {
    /// The running Fire Keeper session and its hub (scoped to `hubId` when given,
    /// docs/layout.md §12.7, docs/spaces.md §3.4).
    func fireKeeper(in hubId: String? = nil) -> (Hub, String)? {
        let targetHubs = hubId.flatMap { hub($0).map { [$0] } } ?? hubs
        for h in targetHubs {
            if let s = h.fleet.runningFireKeeper { return (h, s.ref.key) }
        }
        return nil
    }
}

/// The strip's sidebar (layout H; layout F's drawer): space switcher at the top
/// (hidden with one hub), search inside the active space, then the active space's
/// 项目, 电脑 and 管理. Nothing mixes across spaces (docs/spaces.md §3.1).
struct HSidebar: View {
    let hubs: Hubs
    let updates: Updates
    var onSelectSpace: (String) -> Void = { _ in }

    @Environment(Navigator.self) private var nav
    @Environment(\.appActions) private var actions
    @State private var searchQuery = ""
    @State private var board = NoticeBoard()
    @State private var removingProject: Project?
    @State private var removingProjectId: String?
    /// R4 machine-group fold state for the drawer's project groups.
    @State private var machineExpansion = MachineGroupExpansion()

    var body: some View {
        let activeHub = hubs.activeHub
        let activeId = activeHub?.id
        let allProjects = hubs.projects(hubId: activeId)
        let projects = Projects.recent(allProjects.filter { $0.isCanonical || !$0.running.isEmpty }, limit: .max)
        let listed = hubs.listed(hubId: activeId)
        let home = HHome(listed, includeStale: true)
        let machines = activeHub.map { h in hubs.machines(h, h.fleet) } ?? []
        let query = searchQuery.trimmingCharacters(in: .whitespacesAndNewlines)
        let canAdd = hubs.canAddProject(in: activeId)
        let duplicateNames = AddProjectDisplay.duplicateNames(in: projects)
        // R4: the drawer's project list is machine-first (review #10).
        let machineGroups: [MachineGroup] = activeHub.map { h in
            MachineGroups.build(hubId: h.id, fleet: h.fleet, projects: projects, sessions: listed) {
                hubs.shows(h, machineID: $0)
            }
        } ?? []
        let visibleMachineGroups = machineGroups.filter { !$0.projects.isEmpty || !$0.solo.isEmpty }

        List {
            Section {
                if let activeHub, SpaceRules.shouldShowSwitcher(hubCount: hubs.hubs.count) {
                    HSpaceSwitcher(hubs: hubs, active: activeHub, onSelect: onSelectSpace,
                                   onEditAppearance: { nav.open(.spaceSettings(hub: $0)) })
                        .listRowInsets(EdgeInsets(top: 6, leading: 10, bottom: 6, trailing: 6))
                } else {
                    HStack(spacing: 12) {
                        BonfireMark(size: 36)
                        VStack(alignment: .leading, spacing: 2) {
                            HStack(spacing: 5) {
                                Text("Bonfire").font(.title3.weight(.semibold))
                                if let activeHub { RelayMark(transport: activeHub.transport) }
                            }
                            Text(singleHubLine(activeHub)).font(.caption).foregroundStyle(.secondary).lineLimit(1)
                        }
                    }
                    .listRowBackground(Color.clear)
                    .listRowInsets(EdgeInsets(top: 4, leading: 4, bottom: 4, trailing: 4))
                    .accessibilityElement(children: .combine)
                }
            }

            Section {
                HStack(spacing: 8) {
                    Image(systemName: "magnifyingglass")
                        .font(.subheadline)
                        .foregroundStyle(.secondary)
                        .accessibilityHidden(true)
                    TextField("搜索项目、会话、电脑", text: $searchQuery)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                    if !searchQuery.isEmpty {
                        Button("清空搜索", systemImage: "xmark.circle.fill") { searchQuery = "" }
                            .labelStyle(.iconOnly)
                            .foregroundStyle(.secondary)
                            .buttonStyle(.plain)
                    }
                }
            }

            if !query.isEmpty {
                searchSections(query: query, projects: allProjects, sessions: listed, machines: machines, hubId: activeId ?? "")
            } else {
                if visibleMachineGroups.isEmpty {
                    if canAdd {
                        Section {
                            Button { actions.addProject(activeId) } label: {
                                Label("添加项目", systemImage: "plus")
                                    .frame(maxWidth: .infinity, alignment: .leading)
                            }
                            .buttonStyle(.bordered)
                            .listRowBackground(Color.clear)
                            .listRowInsets(EdgeInsets(top: 4, leading: 0, bottom: 4, trailing: 0))
                        }
                    }
                } else {
                    ForEach(visibleMachineGroups) { g in
                        let defaultExpanded = g.id == visibleMachineGroups.first?.id
                        let expanded = machineExpansion.isExpanded(g.id, defaultExpanded: defaultExpanded)
                        Section {
                            if expanded {
                                ForEach(g.projects) { p in
                                    // A Leader whose Worker asks counts, as its row on the home shows (askingWorker).
                                    // Unreviewed notes / evidence never get a red dot (ui-guidelines 4.3).
                                    let state = projectTreeState(for: p, children: home.sections.children)
                                    let note: String? = duplicateNames.contains(p.name)
                                        ? AddProjectDisplay.disambiguator(for: p, fleet: activeHub?.fleet)
                                        : (p.machines.count > 1 ? p.machines.joined(separator: " · ") : nil)
                                    Button { nav.open(.project(p.name, hubId: p.hubId, projectId: p.projectId)) } label: {
                                        HStack(spacing: 10) {
                                            ProjectFace(project: p, size: 28)
                                            VStack(alignment: .leading, spacing: 1) {
                                                Text(projectTitle(p.name)).foregroundStyle(Color.primary).lineLimit(1)
                                                if let note, !note.isEmpty {
                                                    Text(note)
                                                        .font(.caption)
                                                        .foregroundStyle(.secondary)
                                                        .lineLimit(1)
                                                }
                                            }
                                            Spacer(minLength: 4)
                                            if state != .idle {
                                                HStateMark(kind: state, size: 9)
                                                    .accessibilityHidden(true)
                                            }
                                        }
                                        .contentShape(.rect)
                                    }
                                    .accessibilityLabel("项目 \(projectTitle(p.name))" + (note.map { "，\($0)" } ?? "") + (state == .idle ? "" : "，\(state.label)"))
                                    .contextMenu {
                                        ProjectMenu(
                                            project: p,
                                            fleet: activeHub?.fleet,
                                            canRemove: hubs.canRemoveProject(p),
                                            isRemoving: removingProjectId == p.projectId
                                        ) {
                                            removingProject = p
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
                    }
                    if canAdd {
                        Section {
                            Button("添加项目", systemImage: "plus") { actions.addProject(activeId) }
                                .buttonStyle(.bordered)
                        }
                    }
                }
                if let activeHub, !machines.isEmpty {
                    Section {
                        ForEach(machines, id: \.machineID) { m in
                            let online = m.online && !(activeHub.demo ? activeHub.debugOffline : activeHub.isStale)
                            Button { nav.open(.machine(hub: activeHub.id, machine: m.machineID)) } label: {
                                HStack(spacing: 10) {
                                    Image(systemName: "desktopcomputer").foregroundStyle(.secondary).frame(width: 28)
                                    Text(m.name).foregroundStyle(Color.primary).lineLimit(1)
                                    Spacer(minLength: 4)
                                    Circle()
                                        .fill(online ? StateTone.online.dot : Color(uiColor: .tertiaryLabel))
                                        .frame(width: 7, height: 7)
                                        .accessibilityHidden(true)
                                    Text(online ? "在线" : "离线").font(.caption).foregroundStyle(.secondary)
                                }
                                .contentShape(.rect)
                            }
                            .accessibilityLabel("电脑 \(m.name)，\(online ? "在线" : "离线")")
                        }
                    } header: { title("电脑") }
                }
                Section {
                    if hubs.hubs.count > 1, let activeId {
                        row("空间外观", "paintbrush") { nav.open(.spaceSettings(hub: activeId)) }
                    }
                    if let activeHub, activeHub.canManagePlugins {
                        row("插件", "puzzlepiece.extension") { nav.open(.plugins(hubId: activeHub.id)) }
                    }
                    if let activeId {
                        ForEach(hubs.boards(hubId: activeId)) { entry in
                            row("\(entry.name) 看板", "rectangle.split.3x1") { nav.open(entry.route) }
                        }
                    }
                    if activeHub?.hasBriefs == true {
                        row(HNames.agentsRules, "line.3.horizontal.decrease") { nav.open(.homeRules) }
                    }
                    if let activeHub, activeHub.canInvite {
                        row("添加电脑", "desktopcomputer.and.arrow.down") { nav.open(.addMachine(hub: activeHub.id)) }
                        row("添加设备", "qrcode") { nav.open(.addDevice(hub: activeHub.id)) }
                    }
                    if let activeHub, activeHub.account.role == "owner" {
                        row("扫码登录电脑", "qrcode.viewfinder", action: actions.scanApprove)
                    }
                    row("添加 Firelink", "plus", action: actions.addHub)
                    row("通知", "bell", action: actions.notifySettings)
                    row("头像", "face.smiling") { nav.open(.avatars) }
                    row(updates.offer.map { "App 更新 · 有新版本 \($0.build)" } ?? "App 更新", "arrow.down.circle", action: actions.updates)
                    if let activeHub {
                        FirelinkManagementRows(hubs: hubs, hub: activeHub)
                    }
                } header: { title("管理") }
            }
        }
        .listStyle(.insetGrouped)
        .contentMargins(.top, 0, for: .scrollContent)
        .scrollContentBackground(.hidden)
        .background(Color(uiColor: .systemGroupedBackground))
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
        .onChange(of: activeId) { _, _ in searchQuery = "" }
        .removeProjectConfirmation($removingProject, inFlight: $removingProjectId, hubs: hubs, board: board)
    }

    @ViewBuilder
    private func searchSections(query: String, projects: [Project], sessions: [HubSession], machines: [Bonfire_V1_Machine], hubId: String) -> some View {
        let res = SpaceRules.search(query: query, projects: projects, sessions: sessions, machines: machines)
        if res.isEmpty {
            Section {
                Text("当前空间里没有找到「\(query)」")
                    .font(.subheadline)
                    .foregroundStyle(.secondary)
            }
        } else {
            if !res.projects.isEmpty {
                Section {
                    ForEach(res.projects) { p in
                        Button { nav.open(.project(p.name, hubId: p.hubId, projectId: p.projectId)) } label: {
                            HStack(spacing: 10) {
                                ProjectFace(project: p, size: 26)
                                Text(projectTitle(p.name)).foregroundStyle(Color.primary).lineLimit(1)
                            }
                            .contentShape(.rect)
                        }
                        .contextMenu {
                            ProjectMenu(
                                project: p,
                                fleet: hubs.hub(hubId)?.fleet,
                                canRemove: hubs.canRemoveProject(p),
                                isRemoving: removingProjectId == p.projectId
                            ) {
                                removingProject = p
                            }
                        }
                    }
                } header: { title("项目") }
            }
            if !res.sessions.isEmpty {
                Section {
                    ForEach(res.sessions.prefix(20)) { s in
                        Button { nav.open(.session(hub: s.hubId, key: s.session.ref.key)) } label: {
                            VStack(alignment: .leading, spacing: 2) {
                                Text(s.session.displayTitle).foregroundStyle(Color.primary).lineLimit(1)
                                Text(projectTitle(s.project)).font(.caption).foregroundStyle(.secondary).lineLimit(1)
                            }
                            .contentShape(.rect)
                        }
                    }
                } header: { title("会话") }
            }
            if !res.machines.isEmpty {
                Section {
                    ForEach(res.machines, id: \.machineID) { m in
                        Button { nav.open(.machine(hub: hubId, machine: m.machineID)) } label: {
                            HStack(spacing: 10) {
                                Image(systemName: "desktopcomputer").foregroundStyle(.secondary).frame(width: 28)
                                Text(m.name).foregroundStyle(Color.primary).lineLimit(1)
                            }
                            .contentShape(.rect)
                        }
                    }
                } header: { title("电脑") }
            }
        }
    }

    private func singleHubLine(_ h: Hub?) -> String {
        guard let h else { return "" }
        let online = h.demo ? !h.debugOffline : h.status.isOnline
        if !online { return "没连上 \(h.name)" }
        if let relay = h.transport.shortLabel { return "\(h.name) · \(relay)" }
        return "已连上 \(h.name)"
    }

    private func row(_ text: String, _ symbol: String, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            HStack(spacing: 10) {
                Image(systemName: symbol).foregroundStyle(.secondary).frame(width: 28)
                Text(text).foregroundStyle(Color.primary).lineLimit(1)
                Spacer(minLength: 0)
            }
            .contentShape(.rect)
        }
    }

    private func title(_ text: String) -> some View {
        Text(text).font(.footnote).foregroundStyle(.secondary).textCase(nil)
    }
}
