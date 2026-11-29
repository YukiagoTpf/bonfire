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
                    .font(.system(size: size * 0.6))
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
                        .font(.system(size: size * 0.52))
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

    private var activeSpaceId: String? { spaceId ?? hubs.activeHub?.id }

    var body: some View {
        if let (hub, key) = hubs.fireKeeper(in: activeSpaceId) {
            SessionView(hubs: hubs, hub: hub, key: key,
                        onOpen: { nav.open(.session(hub: hub.id, key: $0)) },
                        onNewSession: hub.account.role == "owner" ? actions.newSession : nil,
                        lead: AnyView(FireKeeperHero(hubId: hub.id)))
                // Distinct view identity per (hub, key) so switching spaces never mixes drafts or scroll state.
                .id("\(hub.id)|\(key)")
                .background { FireKeeperGlow() }
                .safeAreaInset(edge: .top, spacing: 0) {
                    HubPluginApprovalNoticeButton(hub: hub) {
                        nav.open(.plugins(hubId: hub.id))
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

    @ViewBuilder
    private var emptyState: some View {
        let hasLedger = hubs.hasLedger(in: activeSpaceId)
        let isOwner = hubs.canStartFireKeeper(in: activeSpaceId)
        let places = hubs.fireKeeperPlaces(in: activeSpaceId)
        let ended = hubs.endedFireKeeper(in: activeSpaceId)

        VStack(spacing: 8) {
            if let hub = hubs.hub(activeSpaceId ?? "") {
                HubPluginApprovalNoticeButton(hub: hub) {
                    nav.open(.plugins(hubId: hub.id))
                }
                .padding(.horizontal, 16)
                .padding(.top, 8)
            }
        ContentUnavailableView {
            VStack(spacing: 12) {
                FireKeeperAvatar(size: 56, hubId: activeSpaceId, strict: activeSpaceId != nil)
                Text(HNames.fireKeeper).font(.title3.weight(.semibold))
            }
        } description: {
            if !hasLedger {
                Text("还没有 \(HNames.fireKeeper)。派活找各项目的 Smith，在 \(HNames.agents) 页。")
            } else if !isOwner {
                Text("还没有 \(HNames.fireKeeper)，需由 owner 设备开启。")
            } else if places.isEmpty {
                Text("需要一台在线且启用了运行时的电脑才能开启 \(HNames.fireKeeper)。")
            } else {
                Text("记想法、存上下文，帮你跨项目协调各处的 Smith。")
            }
        } actions: {
            VStack(spacing: 10) {
                if hasLedger && isOwner && !places.isEmpty {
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

/// On top of the Fire Keeper's conversation, scrolling away with it.
private struct FireKeeperHero: View {
    var hubId: String? = nil

    var body: some View {
        VStack(spacing: 8) {
            FireKeeperAvatar(size: 56, hubId: hubId, strict: hubId != nil)
                .shadow(color: Color.ember.opacity(0.35), radius: 16, y: 4)
            Text(HNames.fireKeeper).font(.title3.weight(.semibold))
            Text("记想法、存上下文，看着各处的火")
                .font(.footnote).foregroundStyle(.secondary)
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
        LinearGradient(colors: [Color.ember.opacity(scheme == .dark ? 0.16 : 0.10), .clear],
                       startPoint: .top, endPoint: .init(x: 0.5, y: 0.45))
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
            if let s = h.fleet.sessions.values.first(where: { $0.isFireKeeper && $0.hostStatus != .notRunning }) { return (h, s.ref.key) }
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

    var body: some View {
        let activeHub = hubs.activeHub
        let activeId = activeHub?.id
        let allProjects = hubs.projects(hubId: activeId)
        let projects = Projects.recent(allProjects.filter { $0.isCanonical || !$0.running.isEmpty }, limit: .max)
        let listed = hubs.listed(hubId: activeId)
        let machines = activeHub.map { h in hubs.machines(h, h.fleet) } ?? []
        let query = searchQuery.trimmingCharacters(in: .whitespacesAndNewlines)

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
                if !projects.isEmpty {
                    Section {
                        ForEach(projects) { p in
                            // A Leader whose Worker asks counts, as its row on the home shows (askingWorker).
                            // Unreviewed notes / evidence never get a red dot (ui-guidelines 4.3).
                            let asks = p.sessions.filter { s in asksUser(s, children: p.sessions.filter { $0.parentID == s.id }) }.count
                            Button { nav.open(.project(p.name, hubId: p.hubId, projectId: p.projectId)) } label: {
                                HStack(spacing: 10) {
                                    ProjectFace(project: p, size: 28)
                                    VStack(alignment: .leading, spacing: 1) {
                                        Text(projectTitle(p.name)).foregroundStyle(Color.primary).lineLimit(1)
                                        if p.machines.count > 1 {
                                            Text(p.machines.joined(separator: " · "))
                                                .font(.caption)
                                                .foregroundStyle(.secondary)
                                                .lineLimit(1)
                                        }
                                    }
                                    Spacer(minLength: 4)
                                    if asks > 0 { HAskDot() }
                                }
                                .contentShape(.rect)
                            }
                            .accessibilityLabel("项目 \(projectTitle(p.name))" + (asks > 0 ? "，\(askSpoken(asks))" : ""))
                        }
                    } header: { title("项目") }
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
                                    StateDot(state: online ? .unread : .offline, size: 7).accessibilityHidden(true)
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
                    if activeHub?.hasBriefs == true {
                        row(HNames.agentsRules, "line.3.horizontal.decrease") { nav.open(.homeRules) }
                    }
                    if let activeHub, activeHub.canInvite {
                        row("添加电脑", "desktopcomputer.and.arrow.down") { nav.open(.addMachine(hub: activeHub.id)) }
                        row("添加设备", "qrcode") { nav.open(.addDevice(hub: activeHub.id)) }
                    }
                    row("添加 Firelink", "plus", action: actions.addHub)
                    row("通知", "bell", action: actions.notifySettings)
                    row("头像", "face.smiling") { nav.open(.avatars) }
                    row(updates.offer.map { "App 更新 · 有新版本 \($0.build)" } ?? "App 更新", "arrow.down.circle", action: actions.updates)
                } header: { title("管理") }
            }
        }
        .listStyle(.insetGrouped)
        .contentMargins(.top, 0, for: .scrollContent)
        .scrollContentBackground(.hidden)
        .background(Color(uiColor: .systemGroupedBackground))
        .onChange(of: activeId) { _, _ in searchQuery = "" }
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
