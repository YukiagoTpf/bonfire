import SwiftUI

/// The Machines tab (docs/layout.md §3.4): the upkeep. Machines by hub,
/// each hub with how it is connected; at the bottom adding a hub,
/// notifications and updates.
struct MachinesView: View {
    let hubs: Hubs
    let updates: Updates

    @Environment(\.appActions) private var actions
    @Environment(Navigator.self) private var nav
    @AppStorage(AvatarMode.key) private var avatarMode = AvatarMode.task
    @Environment(\.dynamicTypeSize) private var typeSize
    @State private var hold = FleetHold()
    @State private var removing: Hub?
    /// An update from a row's menu that did not start: in the hub's
    /// section, not an alert (docs/ui-guidelines.md 5.6, 5.10).
    @State private var updateFailure: (hubId: String, text: String)?
    /// The hub whose newer firelink is being shown.
    @State private var firelinkHub: Hub?

    /// A hub's machines; the machines of a hub it chains apart, under that
    /// hub's name (docs/architecture.md §11.2).
    private struct HubGroup: Identifiable {
        let hub: Hub
        var chained = ""
        var chainedName = ""
        let machines: [Bonfire_V1_Machine]
        var id: String { hub.id + ">" + chained }
    }

    private var groups: [HubGroup] {
        hubs.hubs.flatMap { h in
            let ms = hubs.machines(h, hold.fleet(h))
            let chained = Dictionary(grouping: ms.filter { !$0.hubID.isEmpty }, by: \.hubID)
            return [HubGroup(hub: h, machines: ms.filter { $0.hubID.isEmpty })]
                + chained.sorted { $0.key < $1.key }.map { id, list in
                    HubGroup(hub: h, chained: id, chainedName: list.first?.hubName ?? "", machines: list)
                }
        }
    }

    var body: some View {
        let groups = groups
        let listed = hubs.listed(hold.fleet)
        List {
            ForEach(groups) { g in
                Section {
                    // A hub that answered with none: how to add one. One out of
                    // reach says so in its title (5.1, 5.6).
                    if g.machines.isEmpty && g.hub.status.isOnline && g.chained.isEmpty {
                        AddMachineHint(hub: g.hub)
                    }
                    if let f = updateFailure, f.hubId == g.hub.id {
                        NoticeLine(kind: .error, text: f.text)
                            .font(.subheadline)
                            .contentShape(.rect)
                            .onTapGesture { updateFailure = nil }
                            .accessibilityAction(named: "关掉提示") { updateFailure = nil }
                    }
                    ForEach(g.machines, id: \.machineID) { m in
                        MachineItem(hubs: hubs, hub: g.hub, fleet: hold.fleet(g.hub), machine: m,
                                    sessions: listed.filter { $0.hubId == g.hub.id && $0.session.ref.machineID == m.machineID },
                                    onFailure: { updateFailure = (g.hub.id, $0) })
                    }
                } header: {
                    HubHeader(hub: g.hub, chained: g.chained.isEmpty ? nil : (g.chainedName.isEmpty ? g.chained : g.chainedName),
                              onReconnect: { Task { await hubs.refresh() } },
                              onRemove: { removing = g.hub })
                }
                .headerProminence(groups.count > 1 ? .increased : .standard)
            }
            Section("管理") {
                // With a hub that makes codes in the app (docs/protocol.md §9.7);
                // without, the hint in an empty hub's section says how.
                let inviting = hubs.hubs.filter(\.canInvite)
                if !inviting.isEmpty {
                    addRow("添加电脑", symbol: "desktopcomputer.and.arrow.down", inviting) { .addMachine(hub: $0) }
                    addRow("添加设备", symbol: "qrcode", inviting) { .addDevice(hub: $0) }
                }
                if hubs.hasOwnerHub {
                    Button(action: actions.scanApprove) { Label("扫码登录电脑", systemImage: "qrcode.viewfinder") }
                }
                Button(action: actions.addHub) { Label("添加 Firelink", systemImage: "plus") }
                Button(action: actions.notifySettings) { Label("通知", systemImage: "bell") }
                // What leaves the home page, on the hubs (docs/layout.md §11.5).
                if hubs.hubs.contains(where: \.hasBriefs) {
                    NavigationLink(value: Route.homeRules) { Label("首页规则", systemImage: "line.3.horizontal.decrease") }
                }
                NavigationLink(value: Route.avatars) {
                    LabeledContent {
                        Text(avatarMode == .task ? "任务" : "人设")
                    } label: {
                        Label("头像", systemImage: "face.smiling")
                    }
                }
                Button(action: actions.updates) {
                    HStack {
                        Label("App 更新", systemImage: "arrow.down.circle")
                        Spacer()
                        if let o = updates.offer {
                            Text("有新版本 \(o.build)").font(.subheadline).foregroundStyle(.tint)
                        } else {
                            Text("build \(Updates.build)").font(.subheadline).foregroundStyle(.secondary)
                        }
                    }
                }
                // A newer firelink, which the owner installs on the server
                // (docs/protocol.md §3.6).
                ForEach(hubs.hubs.filter { $0.firelinkUpdate != nil }) { h in
                    if let u = h.firelinkUpdate {
                        Button { firelinkHub = h } label: {
                            Label {
                                VStack(alignment: .leading, spacing: 2) {
                                    Text("Firelink 有新版")
                                    Text(u.line(hub: hubs.hubs.count > 1 ? h.name : nil))
                                        .font(.subheadline).foregroundStyle(.secondary)
                                        // Whole in the largest sizes (ui-guidelines 3.5, 7.7).
                                        .lineLimit(typeSize.isAccessibilitySize ? nil : 1).truncationMode(.middle)
                                }
                            } icon: {
                                Image(systemName: "arrow.down.circle")
                            }
                        }
                    }
                }
            }
        }
        .listStyle(.insetGrouped)
        .holdsFleets(hold, hubs)
        .animation(.smooth, value: groups.map { g in g.id + g.machines.map { "\($0.machineID)\($0.online)" }.joined() + "\(g.hub.status.isOnline)" })
        .navigationTitle("电脑")
        .navigationSubtitle(subtitle(groups))
        .refreshable { await hubs.refresh() }
        .sheet(item: $firelinkHub) { FirelinkUpdateSheet(hub: $0, several: hubs.hubs.count > 1) }
        .confirmationDialog("移除 \(removing?.name ?? "")？", isPresented: Binding { removing != nil } set: { if !$0 { removing = nil } },
                            titleVisibility: .visible) {
            Button("移除 Firelink", role: .destructive) {
                if let h = removing { hubs.remove(h.id) }
                removing = nil
            }
        } message: {
            Text("这台设备不再连它，也不再收它的通知；要再用得重新配对")
        }
    }

    /// One hub: the page; several: which hub first.
    @ViewBuilder private func addRow(_ title: String, symbol: String, _ hubs: [Hub], route: @escaping (String) -> Route) -> some View {
        if hubs.count == 1, let h = hubs.first {
            NavigationLink(value: route(h.id)) { Label(title, systemImage: symbol) }
        } else {
            Menu {
                ForEach(hubs) { h in
                    Button(h.name) { nav.path.append(route(h.id)) }
                }
            } label: {
                Label(title, systemImage: symbol)
            }
        }
    }

    /// "3/4 台电脑在线": a hub out of reach's machines are not known to be on.
    private func subtitle(_ groups: [HubGroup]) -> String {
        let all = groups.flatMap { g in g.machines.map { (g.hub, $0) } }
        if all.isEmpty { return "" }
        return "\(all.filter { h, m in !h.isStale && m.online }.count)/\(all.count) 台电脑在线"
    }
}

/// A hub above its machines: its name, how it is connected and where it
/// is; a menu to reconnect it or remove it (docs/ui-polish.md F16).
private struct HubHeader: View {
    let hub: Hub
    /// The name of a hub this one chains, for its machines.
    let chained: String?
    let onReconnect: () -> Void
    let onRemove: () -> Void

    var body: some View {
        HStack(alignment: .center, spacing: 8) {
            VStack(alignment: .leading, spacing: 2) {
                HStack(spacing: 6) {
                    Circle().fill(hubColor(hub.status)).frame(width: 8, height: 8)
                    if chained != nil { Image(systemName: "link").imageScale(.small) }
                    Text(chained ?? hub.name).fontWeight(.semibold).foregroundStyle(.primary).lineLimit(1)
                }
                Text(detail).font(.caption).foregroundStyle(.secondary).lineLimit(2)
            }
            Spacer(minLength: 4)
            Menu {
                if !hub.status.isOnline {
                    Button("重新连接", systemImage: "arrow.clockwise", action: onReconnect)
                }
                Text(hubLine(hub))
                if chained == nil {
                    Button("移除 Firelink", systemImage: "trash", role: .destructive, action: onRemove)
                }
            } label: {
                Image(systemName: "ellipsis.circle").imageScale(.large)
                    .frame(width: 44, height: 44).contentShape(.rect)
            }
            .accessibilityLabel("\(chained ?? hub.name) 的更多操作")
        }
        .textCase(nil)
        .accessibilityElement(children: .contain)
    }

    /// "已连接 · hub.example.com", "经 home 传火 · 连不上，显示的是 14:15 的缓存".
    private var detail: String {
        let host = URL(string: hub.account.url).map { u in (u.host ?? "") + (u.port.map { ":\($0)" } ?? "") } ?? ""
        return [chained != nil ? "经 \(hub.name) 传火" : "", hubLine(hub), chained == nil ? host : ""]
            .filter { !$0.isEmpty }.joined(separator: " · ")
    }
}

/// A hub's connection as a dot: green connected, amber connecting, grey
/// out of reach, red turned away (docs/ui-polish.md F16).
func hubColor(_ s: LinkStatus) -> Color {
    switch s {
    case .online: StateTone.unread.dot
    case .connecting: StateTone.working.dot
    case .offline: StateTone.offline.dot
    case .rejected: StateTone.needsYou.dot
    }
}

/// What a hub's connection means, in words.
func hubLine(_ h: Hub) -> String {
    switch h.status {
    case .online: return "已连接"
    case .connecting: return "正在连接"
    case .offline: return h.heardAt.map { "连不上，显示的是 \(cacheTime($0)) 的缓存" } ?? "连不上"
    case .rejected: return "被 Firelink 拒绝了"
    }
}

/// "14:15" today, "11/02 14:15" before: 24 hours, whatever the locale (11.6).
private func cacheTime(_ d: Date) -> String {
    let ms = Int64(d.timeIntervalSince1970 * 1000)
    return Calendar.current.isDateInToday(d) ? String(clock(ms).suffix(5)) : clock(ms)
}

/// "macOS", "Linux", "Windows" for the daemon's GOOS.
func osName(_ os: String) -> String {
    switch os {
    case "darwin": "macOS"
    case "linux": "Linux"
    case "windows": "Windows"
    default: os
    }
}

private func osSymbol(_ os: String) -> String {
    switch os {
    case "linux": "server.rack"
    case "windows": "pc"
    default: "desktopcomputer"
    }
}

/// A machine's row, opening its page; a long press offers to update it.
private struct MachineItem: View {
    let hubs: Hubs
    let hub: Hub
    let fleet: Fleet
    let machine: Bonfire_V1_Machine
    let sessions: [HubSession]
    /// Says why an update did not start; one that started shows by itself.
    let onFailure: (String) -> Void

    @Environment(\.appActions) private var actions

    var body: some View {
        NavigationLink(value: Route.machine(hub: hub.id, machine: machine.machineID)) {
            MachineRow(machine: machine, envs: fleet.envs(of: machine.machineID), sessions: sessions, stale: hub.isStale,
                       problems: fleet.setup(of: machine.machineID)?.problems ?? 0)
        }
        .contextMenu {
            Text(machine.buildLine)
            if canUpdate(hub, machine) {
                Button("更新到 build \(machine.latestBuild)", systemImage: "arrow.down.circle") {
                    Task {
                        let r = await hub.updateMachine(machine.machineID)
                        if !r.ok { onFailure(r.note) }
                    }
                }
            }
            if let new = actions.newSession, let seed = startSeed(hub, fleet, machine) {
                Button("在这台电脑上新建会话", systemImage: "plus") { new(seed) }
            }
        }
    }
}

/// Whether this device may have a machine update bonfire now.
private func canUpdate(_ hub: Hub, _ m: Bonfire_V1_Machine) -> Bool {
    hub.account.role == "owner" && !hub.isStale && m.online && m.updatesItself && m.latestBuild > m.daemonBuild
}

/// A new session on a machine (spec R2): the machine's same-machine runtime
/// env. There is no herdr fallback; a machine without a usable runtime offers
/// no direct start here (the New Session picker shows the R3 enable guidance).
private func startSeed(_ hub: Hub, _ fleet: Fleet, _ m: Bonfire_V1_Machine) -> NewSessionSeed? {
    guard hub.account.role == "owner", !hub.isStale,
          let runtime = MachineGroups.startableRuntime(in: fleet, machineId: m.machineID) else { return nil }
    return NewSessionSeed(hubId: hub.id, machineId: m.machineID, envId: runtime.envID)
}

extension Fleet {
    /// A machine's environments, native first.
    func envs(of machineID: String) -> [Bonfire_V1_Env] {
        envs.values.filter { $0.machineID == machineID }.sorted { $0.envID < $1.envID }
    }
}

/// A machine: whether it is on, its system and build, its quotas, its
/// environments, and how many of its sessions need you, work, wait unread.
private struct MachineRow: View {
    let machine: Bonfire_V1_Machine
    let envs: [Bonfire_V1_Env]
    let sessions: [HubSession]
    /// Its hub is out of reach: how it is now is not known (F16).
    let stale: Bool
    /// Items of its checklist that need a fix (docs/protocol.md §5.8).
    var problems = 0

    var body: some View {
        let m = machine
        let on = m.online && !stale
        HStack(alignment: .top, spacing: 12) {
            Image(systemName: osSymbol(m.os)).font(.title3).foregroundStyle(on ? .primary : .secondary)
                .frame(width: 32, height: 28)
            VStack(alignment: .leading, spacing: 3) {
                HStack(spacing: 6) {
                    Text(m.name).font(.body.weight(.medium)).foregroundStyle(on ? .primary : .secondary).lineLimit(1)
                    if !stale {
                        if !m.online { Tag("离线").fixedSize() }
                        if m.isBehind() { Tag("旧版", color: .warning).fixedSize() }
                    }
                    Spacer(minLength: 4)
                    if !stale {
                        StateCounts(needsYou: count(.needsYou), working: count(.working), unread: count(.unread)).fixedSize()
                    }
                }
                Text(line).font(.subheadline).foregroundStyle(.secondary).lineLimit(2)
                if problems > 0 && !stale {
                    // Inline, as large as the words (ui-guidelines 7.4).
                    (Text(Image(systemName: "exclamationmark.triangle.fill")).foregroundStyle(Color.warning) + Text(" \(problems) 项没就绪"))
                        .font(.subheadline)
                }
                if on {
                    let tags = envs.compactMap(envTag)
                    if !tags.isEmpty {
                        HStack(spacing: 4) {
                            ForEach(tags, id: \.0) { Tag($0.0, color: $0.1) }
                        }
                    }
                }
            }
        }
        .padding(.vertical, 2)
    }

    private func count(_ st: SessionState) -> Int { sessions.filter { $0.running && $0.state == st }.count }

    /// "macOS · build 155 · Claude 2/6 · Codex 7d 39%".
    private var line: String {
        let m = machine
        let build = m.daemonBuild > 0 ? "build \(m.daemonBuild)" : m.daemonVersion
        return [osName(m.os), build, usageGlance(m.usage)].filter { !$0.isEmpty }.joined(separator: " · ")
    }
}

/// An environment worth a word: one not running, asleep or broken, or not
/// the machine's own (WSL).
func envTag(_ e: Bonfire_V1_Env) -> (String, Color)? {
    let label = envName(e)
    switch e.status {
    case .hostDown: return ("\(label) 没在运行", .secondary)
    case .sleeping: return ("\(label) 休眠", .secondary)
    case .error: return ("\(label) 出错", .danger)
    default: return e.envID == "native" ? nil : (label, .secondary)
    }
}

/// "herdr" for a machine's own, "WSL Ubuntu" for a distro, a plugin's by
/// the name it gives (docs/protocol.md §11.11).
func envName(_ e: Bonfire_V1_Env) -> String {
    if e.envID == "native" { return "herdr" }
    if e.envID.hasPrefix("wsl:") { return "WSL " + e.envID.dropFirst(4) }
    return e.name.isEmpty ? String(e.envID.drop { $0 != ":" }.dropFirst()) : e.name
}

/// A machine's page (docs/layout.md §3.4): whether it is on, how many of its
/// sessions need you, its projects, its version and quotas.
struct MachinePage: View {
    let hubs: Hubs
    let hubId: String
    let machineId: String

    @Environment(\.appActions) private var actions
    @Environment(Navigator.self) private var nav
    @State private var hold = FleetHold()
    @State private var updateNote: String?
    @State private var updating = false

    var body: some View {
        if let hub = hubs.hub(hubId), let m = hold.fleet(hub).machines[machineId] {
            page(hub, m)
        } else {
            ContentUnavailableView("这台电脑不在了", systemImage: "desktopcomputer")
        }
    }

    private func page(_ hub: Hub, _ m: Bonfire_V1_Machine) -> some View {
        let fleet = hold.fleet(hub)
        let mine = hubs.listed(hold.fleet).filter { $0.hubId == hub.id && $0.session.ref.machineID == m.machineID }
        let projects = Projects.recent(Projects.group(mine), limit: .max)
        let envs = fleet.envs(of: m.machineID)
        let stale = hub.isStale
        return List {
            Section {
                VStack(spacing: 8) {
                    Image(systemName: osSymbol(m.os)).font(.largeTitle.weight(.light)).imageScale(.large)
                        .foregroundStyle(m.online && !stale ? .primary : .secondary)
                    Text(m.name).font(.title2.weight(.bold))
                    Text(status(hub, m)).font(.subheadline).foregroundStyle(.secondary).multilineTextAlignment(.center)
                    if !stale {
                        StateCounts(needsYou: mine.filter { $0.running && $0.state == .needsYou }.count,
                                    working: mine.filter { $0.running && $0.state == .working }.count,
                                    unread: mine.filter { $0.running && $0.state == .unread }.count)
                    }
                }
                .frame(maxWidth: .infinity)
            }
            .listRowBackground(Color.clear)
            // What its doctor found, under its name (docs/protocol.md §5.8).
            if let setup = fleet.setup(of: m.machineID), !stale {
                Section {
                    Button { nav.open(.setup(hub: hub.id, machine: m.machineID)) } label: {
                        let n = setup.problems
                        if n > 0 {
                            NoticeLine(kind: .warning, text: "\(n) 项没就绪", goes: true).contentShape(.rect)
                        } else {
                            NoticeLine(kind: .success, text: "herdr 和 agent 都就绪了", goes: true).contentShape(.rect)
                        }
                    }
                    .buttonStyle(.plain)
                }
            }
            if let new = actions.newSession, let seed = startSeed(hub, fleet, m) {
                Section {
                    Button("在这台电脑上新建会话", systemImage: "plus") { new(seed) }
                }
            }
            if !projects.isEmpty {
                Section("项目") {
                    ForEach(projects) { p in
                        NavigationLink(value: Route.project(p.name, at: KeeperPlace(hubId: hub.id, machineId: m.machineID))) {
                            ProjectRow(project: p, subtitle: p.running.isEmpty ? "已结束 \(p.ended.count) 个" : "\(p.running.count) 个会话")
                        }
                        .contextMenu { ProjectMenu(project: p) }
                    }
                }
            }
            Section {
                ForEach(envs, id: \.envID) { e in
                    LabeledContent(envName(e)) {
                        Text([envStatus(e), e.hostVersion].filter { !$0.isEmpty }.joined(separator: " · "))
                    }
                    // A plugin's board, under it (docs/layout.md §6).
                    if e.showsBoard, let b = hubs.boards(hold.fleet).first(where: { $0.hubId == hub.id && $0.envKey == m.machineID + "/" + e.envID }) {
                        Button { nav.open(b.route) } label: {
                            HStack {
                                Label("看板", systemImage: "rectangle.split.3x1")
                                Spacer()
                                Text(b.waiting > 0 ? "\(b.waiting) 件等你" : "\(b.total) 件").foregroundStyle(.secondary)
                                Image(systemName: "chevron.right").font(.footnote.weight(.semibold)).foregroundStyle(.tertiary)
                                    .accessibilityHidden(true)
                            }
                            .contentShape(.rect)
                        }
                        .buttonStyle(.plain)
                        .padding(.leading, 16)
                    }
                }
            } header: {
                Text("环境")
            }
            Section {
                LabeledContent("bonfire", value: m.daemonBuild > 0 ? "build \(m.daemonBuild)" : m.daemonVersion)
                if m.latestBuild > m.daemonBuild && m.daemonBuild > 0 {
                    LabeledContent("Firelink 上有", value: "build \(m.latestBuild)")
                }
                if canUpdate(hub, m) {
                    Button {
                        updating = true
                        Task {
                            updateNote = await hub.updateMachine(m.machineID).note
                            updating = false
                        }
                    } label: {
                        HStack {
                            Text("更新到 build \(m.latestBuild)")
                            Spacer()
                            if updating { ProgressView() }
                        }
                    }
                    .disabled(updating)
                }
            } header: {
                Text("版本")
            } footer: {
                if let updateNote {
                    Text(updateNote)
                } else if m.latestBuild > m.daemonBuild && m.daemonBuild > 0 && !m.updatesItself {
                    Text("这台电脑不会自己更新，要在电脑上运行 bonfire update")
                }
            }
            ForEach(Array(m.usage.enumerated()), id: \.offset) { _, u in
                if !u.accounts.isEmpty {
                    Section {
                        ForEach(Array(u.accounts.enumerated()), id: \.offset) { _, a in AccountRow(account: a, current: false) }
                    } header: {
                        Text("\(agentLabel(u.agent)) 额度")
                    } footer: {
                        if u.todayCostUsd > 0 || u.weekCostUsd > 0 {
                            Text("今日 \(money(u.todayCostUsd)) · 本周 \(money(u.weekCostUsd))")
                        }
                    }
                }
            }
        }
        .listStyle(.insetGrouped)
        .holdsFleets(hold, hubs)
        .navigationTitle(m.name)
        .navigationBarTitleDisplayMode(.inline)
        .refreshable { await hubs.refresh() }
    }

    /// "在线 · macOS arm64 · home", "离线 · 3 小时前在线".
    private func status(_ hub: Hub, _ m: Bonfire_V1_Machine) -> String {
        var parts: [String] = []
        if hub.isStale {
            parts.append(hubLine(hub))
        } else if m.online {
            parts.append("在线")
        } else {
            parts.append(m.lastSeenMs > 0 ? "离线 · \(ago(m.lastSeenMs))在线" : "离线")
        }
        parts.append([osName(m.os), m.arch].filter { !$0.isEmpty }.joined(separator: " "))
        if hubs.hubs.count > 1 || !m.hubID.isEmpty {
            parts.append(m.hubID.isEmpty ? hub.name : "\(m.hubName.isEmpty ? m.hubID : m.hubName)（经 \(hub.name) 传火）")
        }
        return parts.filter { !$0.isEmpty }.joined(separator: " · ")
    }

    private func envStatus(_ e: Bonfire_V1_Env) -> String {
        switch e.status {
        case .online: "在运行"
        case .offline: "离线"
        case .hostDown: "没在运行"
        case .sleeping: "休眠"
        case .error: e.error.isEmpty ? "出错" : "出错：\(e.error)"
        default: "未知"
        }
    }
}
