import SwiftUI

/// What a hub's connection means, in words.
func hubLine(_ h: Hub) -> String {
    switch h.status {
    case .online: return "已连接"
    case .connecting: return "正在连接"
    case .offline: return h.heardAt.map { "连不上，显示的是 \(cacheTime($0)) 的缓存" } ?? "连不上"
    case .rejected: return "被 Firelink 拒绝了"
    }
}

/// "14:15" today, "11/02 14:15" before: 24 hours, whatever the locale (ui-guidelines 11.6).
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
    @State private var hiddenExpanded: Bool = {
        #if DEBUG
        return ProcessInfo.processInfo.environment["BONFIRE_DEMO_MACHINE_EXPAND_HIDDEN"] == "1"
        #else
        return false
        #endif
    }()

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
        let stale = hub.demo ? hub.debugOffline : hub.isStale
        let hiddenSessions = HiddenPaneSessions.forMachine(m.machineID, in: fleet)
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
                    Button(hub.hasUserLeaders ? "在这台电脑上新建任务" : "在这台电脑上新建会话", systemImage: "plus") { new(seed) }
                }
            }
            if !stale && !hiddenSessions.isEmpty {
                Section {
                    DisclosureGroup(isExpanded: $hiddenExpanded) {
                        ForEach(hiddenSessions, id: \.ref.key) { s in
                            Text(HiddenPaneSessions.title(for: s))
                                .font(.dsSm)
                                .foregroundStyle(Color.textPrimary)
                                .lineLimit(2)
                        }
                        Text(HiddenPaneSessions.helpSentence)
                            .font(.dsXs)
                            .foregroundStyle(Color.textTertiary)
                    } label: {
                        Text(HiddenPaneSessions.summaryText(count: hiddenSessions.count))
                            .font(.dsSm)
                            .foregroundStyle(Color.textSecondary)
                            .accessibilityIdentifier("machine.hiddenPaneSessions")
                    }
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
                    if e.showsBoard, let b = hubs.boards(hubId: hub.id, hold.fleet).first(where: { $0.envKey == m.machineID + "/" + e.envID }) {
                        Button { nav.open(b.route) } label: {
                            HStack {
                                Label("看板", systemImage: "rectangle.split.3x1")
                                Spacer()
                                Text(b.waiting > 0 ? "\(b.waiting) 项待处理" : "\(b.total) 件").foregroundStyle(.secondary)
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
        let stale = hub.demo ? hub.debugOffline : hub.isStale
        if stale {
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
