import SwiftUI

/// Opens a session: hub id, "machine/env/session".
typealias OpenSession = (String, String) -> Void

/// The sessions list: what needs you across all hubs, then every session by
/// machine, in state order (docs/architecture.md §6.3). The list's selection
/// ("hubId|key") is the session open in the detail column.
struct HomeView: View {
    let hubs: Hubs
    @Binding var selection: String?
    var onAddHub: () -> Void
    /// Opens the welcome page, with a machine picked or not.
    var onNewSession: ((NewSessionSeed) -> Void)?
    var onNotifySettings: (() -> Void)?
    /// A newer build from a hub, and what opens the update page.
    var updates: Updates?
    var onUpdates: (() -> Void)?
    /// Beside the open session (a wide window), not a page of its own.
    var sidebar = false

    @State private var query = ""
    @State private var filter = SessionFilter.all
    /// Sessions under their herdr workspace within each machine
    /// (docs/features.md §2.2, docs/ui-polish.md U9).
    @AppStorage("home.byWorkspace") private var byWorkspace = false
    /// The fleets as the list showed them when a finger came on it: held
    /// while it is there, while the list still scrolls and for a moment
    /// after, then the changes come in one go (docs/ui-research.md R8).
    @State private var held: [String: Fleet]?
    @State private var release: Task<Void, Never>?
    /// Machines whose ended sessions are unfolded, by "hub|machine": on the
    /// page, not on sections an update rebuilds.
    @State private var showEnded: Set<String> = []

    /// A hub's fleet as the list shows it.
    private func fleet(_ h: Hub) -> Fleet { held?[h.id] ?? h.fleet }

    /// Cards of hubs in reach: the others' cannot be answered.
    private var cards: [(Hub, Interaction)] {
        hubs.hubs.filter { !$0.isStale }.flatMap { h in
            fleet(h).pending.filter { hubs.shows(h, machineID: $0.session.machineID) }.map { (h, $0) }
        }
    }

    /// What moves when the list changes, for its animations.
    private var shape: [String] {
        cards.map { $0.1.id } + hubs.hubs.flatMap { h in fleet(h).sortedSessions.map { "\($0.ref.key)\($0.state.rawValue)\($0.hostStatus.rawValue)" } }
            + hubs.hubs.map { "\($0.status)" }
    }

    var body: some View {
        List(selection: $selection) {
            if let updates, let o = updates.offer, o.build != updates.dismissed, let onUpdates {
                Section {
                    Button(action: onUpdates) {
                        Label("有新版本 \(o.version)（\(o.build)）", systemImage: "arrow.down.circle.fill")
                    }
                    .swipeActions {
                        Button("不再提示", systemImage: "xmark") { updates.dismissed = o.build }
                    }
                }
            }
            ForEach(hubs.hubs) { h in
                if let msg = banner(h) {
                    Section {
                        Label(msg, systemImage: "exclamationmark.triangle.fill")
                            .font(.subheadline).foregroundStyle(StateTone.working.text)
                            .listRowBackground(StateTone.working.tint)
                    }
                }
            }
            filters
            actions
            if filter == .all || filter == .needsYou { needsYou }
            ForEach(hubs.hubs) { h in
                ForEach(machines(h), id: \.machineID) { m in
                    MachineSection(hub: h, fleet: fleet(h), machine: m, query: query, filter: filter, byWorkspace: byWorkspace,
                                   showHub: hubs.hubs.count > 1 || h.isStale, hubs: hubs, showEnded: endedBinding(h, m))
                }
            }
        }
        .modifier(ListLook(sidebar: sidebar))
        .onScrollPhaseChange { _, phase in hold(phase != .idle) }
        .animation(.smooth, value: shape)
        .animation(.smooth, value: filter)
        .overlay {
            if hubs.hubs.allSatisfy({ $0.fleet.machines.isEmpty }) {
                ContentUnavailableView("还没有电脑", systemImage: "desktopcomputer",
                                       description: Text("在电脑上运行 bonfire kindle 把它加进来。"))
            } else if !query.isEmpty && searchActions.isEmpty && !hubs.hubs.contains(where: { h in fleet(h).sessions.values.contains { matchesQuery($0, h) } }) {
                ContentUnavailableView.search(text: query)
            } else if filter != .all && count(filter) == 0 {
                ContentUnavailableView("没有\(filter.label)的会话", systemImage: "line.3.horizontal.decrease")
            }
        }
        .navigationTitle("Bonfire")
        .navigationSubtitle(subtitle)
        .searchable(text: $query, prompt: "搜索会话")
        .refreshable { await hubs.refresh() }
        .toolbar {
            if let onNewSession {
                ToolbarItem(placement: .topBarTrailing) {
                    Button("新建会话", systemImage: "plus") { onNewSession(NewSessionSeed()) }
                }
            }
            ToolbarItem(placement: .topBarTrailing) {
                Menu("更多", systemImage: "ellipsis") {
                    if let onNotifySettings {
                        Button("通知", systemImage: "bell", action: onNotifySettings)
                    }
                    if let onUpdates {
                        Button(updates?.offer == nil ? "检查更新" : "有新版本", systemImage: "arrow.down.circle", action: onUpdates)
                    }
                    Toggle("按工作区分组", systemImage: "folder", isOn: $byWorkspace)
                    Button("添加 hub", systemImage: "plus.circle", action: onAddHub)
                    Section {
                        ForEach(hubs.hubs) { h in
                            Button("移除 \(h.name)", systemImage: "minus.circle", role: .destructive) { hubs.remove(h.id) }
                        }
                    }
                }
            }
        }
    }

    /// All, needs you, working, done and unseen, with how many
    /// (docs/ui-polish.md U8). A segmented control: search scopes would
    /// only show while searching.
    @ViewBuilder private var filters: some View {
        if hubs.hubs.contains(where: { !$0.fleet.sessions.isEmpty }) {
            Section {
                Picker("筛选", selection: $filter) {
                    ForEach(SessionFilter.allCases, id: \.self) { f in
                        let n = count(f)
                        Text(f == .all || n == 0 ? f.label : "\(f.label) \(n)").tag(f)
                    }
                }
                .pickerStyle(.segmented)
                .labelsHidden()
                .listRowInsets(EdgeInsets())
                .listRowBackground(Color.clear)
            }
            .listSectionSpacing(.compact)
        }
    }

    /// What a search can do besides finding sessions (docs/ui-polish.md U10).
    private struct SearchAction: Identifiable {
        let id: String
        let title: String
        let symbol: String
        let words: [String]
        let run: () -> Void
    }

    private var searchActions: [SearchAction] {
        let q = query.trimmingCharacters(in: .whitespaces).lowercased()
        guard !q.isEmpty else { return [] }
        var all: [SearchAction] = []
        if let onNewSession {
            all.append(SearchAction(id: "new", title: "新建会话", symbol: "plus", words: ["新建", "会话", "new", "start"]) { onNewSession(NewSessionSeed()) })
            for h in hubs.hubs where h.account.role == "owner" {
                for e in h.fleet.envs.values where e.status == .online && hubs.shows(h, machineID: e.machineID) {
                    let m = h.fleet.machines[e.machineID]?.name ?? e.machineID
                    let place = e.envID == "native" ? m : "\(m) · \(e.envID)"
                    all.append(SearchAction(id: "new|\(h.id)|\(e.machineID)|\(e.envID)", title: "在 \(place) 上新建会话", symbol: "desktopcomputer",
                                            words: [m.lowercased(), e.envID.lowercased(), "新建"]) {
                        onNewSession(NewSessionSeed(hubId: h.id, machineId: e.machineID, envId: e.envID))
                    })
                }
            }
        }
        if let onNotifySettings {
            all.append(SearchAction(id: "notify", title: "通知", symbol: "bell", words: ["通知", "推送", "notify"], run: onNotifySettings))
        }
        if let onUpdates {
            all.append(SearchAction(id: "update", title: "检查更新", symbol: "arrow.down.circle", words: ["更新", "版本", "update"], run: onUpdates))
        }
        all.append(SearchAction(id: "group", title: byWorkspace ? "不按工作区分组" : "按工作区分组", symbol: "folder",
                                words: ["工作区", "分组", "workspace"]) { byWorkspace.toggle() })
        all.append(SearchAction(id: "hub", title: "添加 hub", symbol: "plus.circle", words: ["hub", "配对", "添加"], run: onAddHub))
        return all.filter { a in a.title.lowercased().contains(q) || a.words.contains { $0.contains(q) || (q.count > 1 && q.contains($0)) } }
    }

    @ViewBuilder private var actions: some View {
        let list = searchActions
        if !list.isEmpty {
            Section {
                ForEach(list) { a in
                    Button(action: a.run) { Label(a.title, systemImage: a.symbol) }
                }
            }
        }
    }

    /// A session a search finds: by its words, or its machine's name.
    private func matchesQuery(_ s: SessionSummary, _ h: Hub) -> Bool {
        [s.displayTitle, s.workspaceName, s.cwd, s.lastText, fleet(h).machines[s.ref.machineID]?.name ?? ""]
            .contains { $0.localizedCaseInsensitiveContains(query) }
    }

    private func count(_ f: SessionFilter) -> Int {
        hubs.hubs.reduce(0) { n, h in
            n + fleet(h).sessions.values.filter { f.matches($0, stale: h.isStale) && hubs.shows(h, machineID: $0.ref.machineID) }.count
        }
    }

    /// A finger on the list, or the list still moving: hold what it shows;
    /// settled for 1.5 seconds, show what came meanwhile.
    private func hold(_ busy: Bool) {
        release?.cancel()
        if busy {
            if held == nil { held = Dictionary(uniqueKeysWithValues: hubs.hubs.map { ($0.id, $0.fleet) }) }
            return
        }
        release = Task {
            try? await Task.sleep(for: .seconds(1.5))
            guard !Task.isCancelled else { return }
            withAnimation(.smooth) { held = nil }
        }
    }

    private func endedBinding(_ h: Hub, _ m: Bonfire_V1_Machine) -> Binding<Bool> {
        let key = "\(h.id)|\(m.machineID)"
        return Binding { showEnded.contains(key) } set: { on in
            if on { showEnded.insert(key) } else { showEnded.remove(key) }
        }
    }

    private var subtitle: String {
        let machines = hubs.hubs.flatMap { h in self.machines(h).map { (h, $0) } }
        if !hubs.hubs.isEmpty && !hubs.hubs.contains(where: { $0.status.isOnline }) {
            return hubs.hubs.allSatisfy(\.isStale) ? "连不上 hub" : "正在连接…"
        }
        if machines.isEmpty { return "还没有电脑" }
        // A hub out of reach: whether its machines are on is not known.
        let on = machines.filter { h, m in !h.isStale && m.online }.count
        return "\(on)/\(machines.count) 台电脑在线"
    }

    @ViewBuilder private var needsYou: some View {
        let cards = cards
        if !cards.isEmpty && query.isEmpty {
            Section {
                ForEach(cards, id: \.1.id) { h, ix in
                    let s = fleet(h).sessions[ix.session.key]
                    NeedsYouCard(
                        ix: ix,
                        agent: s?.agent ?? "",
                        sessionTitle: s?.displayTitle ?? ix.session.sessionID,
                        place: fleet(h).machines[ix.session.machineID]?.name ?? "",
                        onAnswer: { await answerCard(hubs, hub: h.id, interaction: ix.id, $0) }
                    )
                    .tag("\(h.id)|\(ix.session.key)#\(ix.id)")
                }
            } header: {
                HStack(spacing: 6) {
                    Text("需要你处理")
                    Text("\(cards.count)")
                        .font(.caption.weight(.bold)).foregroundStyle(.white)
                        .contentTransition(.numericText(value: Double(cards.count)))
                        .padding(.horizontal, 6).frame(minWidth: 20, minHeight: 20)
                        .background(StateTone.needsYou.dot, in: .capsule)
                }
                .font(.subheadline.weight(.semibold)).foregroundStyle(.primary).textCase(nil)
            }
        }
    }

    /// A hub's machines in list order, without those shown from another
    /// hub (a chained hub's, docs/architecture.md §11.2).
    private func machines(_ h: Hub) -> [Bonfire_V1_Machine] {
        fleet(h).machines.values.filter { hubs.shows(h, machineID: $0.machineID) }
            .sorted { a, b in a.online != b.online ? a.online : a.name < b.name }
    }

    /// What needs doing about a hub. One out of reach says so by the dot
    /// on its tag (F16).
    private func banner(_ h: Hub) -> String? {
        switch h.status {
        case .rejected(let code):
            switch code {
            case CloseCode.auth: return "\(h.name) 不认这台设备了，请重新配对"
            case CloseCode.replaced: return "\(h.name)：这台设备在别处登录了"
            case CloseCode.version: return "\(h.name) 的版本和 App 不兼容，请升级"
            default: return "\(h.name) 拒绝了连接（\(code)）"
            }
        default:
            return nil
        }
    }
}

/// A sidebar beside the open session; grouped cards on a phone.
private struct ListLook: ViewModifier {
    let sidebar: Bool

    func body(content: Content) -> some View {
        if sidebar {
            content.listStyle(.sidebar)
        } else {
            content.listStyle(.insetGrouped)
        }
    }
}

/// A machine's sessions: running ones in state order, ended ones folded.
private struct MachineSection: View {
    let hub: Hub
    /// The hub's fleet as the list shows it, held while a finger is on it.
    let fleet: Fleet
    let machine: Bonfire_V1_Machine
    let query: String
    let filter: SessionFilter
    let byWorkspace: Bool
    let showHub: Bool
    let hubs: Hubs
    @Binding var showEnded: Bool

    @State private var updateNote: String?
    /// Workspaces folded, by "hub|machine|workspace", one per line.
    @AppStorage("home.foldedWorkspaces") private var folded = ""

    var body: some View {
        let sessions = fleet.sortedSessions.filter { $0.ref.machineID == machine.machineID && matches($0) }
        let running = sessions.filter { $0.hostStatus != .notRunning }
        let ended = sessions.filter { $0.hostStatus == .notRunning }
        let narrowed = !query.isEmpty || filter != .all
        if !narrowed || !sessions.isEmpty {
            Section {
                if sessions.isEmpty {
                    Text("没有会话").font(.subheadline).foregroundStyle(.tertiary)
                }
                if byWorkspace {
                    // In the order of their most pressing session.
                    let groups = Dictionary(grouping: running, by: \.workspaceName)
                    let names = running.map(\.workspaceName).reduce(into: [String]()) { if !$0.contains($1) { $0.append($1) } }
                    ForEach(names, id: \.self) { ws in
                        let isOpen = open(ws)
                        DisclosureGroup(isExpanded: isOpen) {
                            ForEach(groups[ws] ?? [], id: \.ref.key) { row($0, inWorkspace: true) }
                        } label: {
                            // The whole label folds, rather than selecting a row.
                            Button { withAnimation(.snappy) { isOpen.wrappedValue.toggle() } } label: {
                                WorkspaceLabel(name: ws, sessions: groups[ws] ?? [], stale: hub.isStale).contentShape(.rect)
                            }
                            .buttonStyle(.plain)
                        }
                    }
                } else {
                    ForEach(running, id: \.ref.key) { row($0) }
                }
                if !ended.isEmpty {
                    // Searching or filtering shows them all.
                    DisclosureGroup(isExpanded: narrowed ? .constant(true) : $showEnded) {
                        ForEach(ended, id: \.ref.key) { row($0) }
                    } label: {
                        Text(showEnded ? "未运行的会话" : "还有 \(ended.count) 个未运行")
                            .font(.subheadline).foregroundStyle(.secondary)
                    }
                }
            } header: {
                MachineHeader(machine: machine, envs: envs, running: running, hub: showHub || !machine.hubID.isEmpty ? hub : nil) {
                    Task { await hubs.refresh() }
                }
                    .contextMenu { machineMenu }
                    .alert(updateNote ?? "", isPresented: Binding { updateNote != nil } set: { if !$0 { updateNote = nil } }) {}
            }
        }
    }

    /// Long press on a machine: its bonfire, and updating it now.
    @ViewBuilder private var machineMenu: some View {
        Text(machine.buildLine)
        if hub.account.role == "owner", !hub.isStale, machine.online, machine.updatesItself, machine.latestBuild > machine.daemonBuild {
            Button("更新到 build \(machine.latestBuild)", systemImage: "arrow.down.circle") {
                Task { updateNote = await hub.updateMachine(machine.machineID) }
            }
        }
    }

    /// A workspace's fold, open unless folded before.
    private func open(_ ws: String) -> Binding<Bool> {
        let key = "\(hub.id)|\(machine.machineID)|\(ws)"
        return Binding {
            !folded.split(separator: "\n").contains { $0 == key }
        } set: { on in
            var keys = folded.split(separator: "\n").map(String.init).filter { $0 != key }
            if !on { keys.append(key) }
            folded = keys.joined(separator: "\n")
        }
    }

    private var envs: [Bonfire_V1_Env] {
        fleet.envs.values.filter { $0.machineID == machine.machineID }.sorted { $0.envID < $1.envID }
    }

    private func matches(_ s: SessionSummary) -> Bool {
        filter.matches(s, stale: hub.isStale)
            && (query.isEmpty || [s.displayTitle, s.workspaceName, s.cwd, s.lastText, machine.name].contains { $0.localizedCaseInsensitiveContains(query) })
    }

    private func row(_ s: SessionSummary, inWorkspace: Bool = false) -> some View {
        SessionRow(session: s, showWorkspace: !inWorkspace, stale: hub.isStale)
            .tag("\(hub.id)|\(s.ref.key)")
            .swipeActions(edge: .leading) {
                if s.state == .unread && !hub.isStale {
                    Button("已看", systemImage: "checkmark") { hubs.markSeen(hub.id, key: s.ref.key) }
                        .tint(StateTone.unread.dot)
                }
            }
            .contextMenu {
                if s.state == .unread {
                    Button("标为已看", systemImage: "checkmark.circle") { hubs.markSeen(hub.id, key: s.ref.key) }
                }
                if !s.cwd.isEmpty {
                    Button("复制目录", systemImage: "doc.on.doc") { UIPasteboard.general.string = s.cwd }
                }
                if let cmd = s.resumeCommand {
                    Button("拷贝恢复命令", systemImage: "terminal") { UIPasteboard.general.string = cmd }
                }
            }
    }
}

/// A workspace's fold: its name, its sessions' dots, how many.
private struct WorkspaceLabel: View {
    let name: String
    let sessions: [SessionSummary]
    var stale = false

    var body: some View {
        HStack(spacing: 8) {
            Image(systemName: "folder").font(.subheadline).foregroundStyle(.secondary)
            Text(name.isEmpty ? "其它" : name).font(.subheadline.weight(.semibold)).lineLimit(1)
            HStack(spacing: 3) {
                ForEach(sessions.prefix(5), id: \.ref.key) { StateDot(state: stale ? .unknown : $0.state, size: 6) }
            }
            Spacer(minLength: 4)
            Text("\(sessions.count)").font(.caption).foregroundStyle(.tertiary)
        }
    }
}

/// A machine above its sessions: name, how it is, and what its sessions are doing.
private struct MachineHeader: View {
    let machine: Bonfire_V1_Machine
    let envs: [Bonfire_V1_Env]
    let running: [SessionSummary]
    /// The hub, when its tag shows: several hubs, this one out of reach, or
    /// the machine is another hub's that this one chains.
    let hub: Hub?
    let onReconnect: () -> Void

    var body: some View {
        // Out of reach, the machine's own state is not known (F16).
        let stale = hub?.isStale == true
        HStack(spacing: 6) {
            Label(machine.name, systemImage: "desktopcomputer")
                .font(.subheadline.weight(.semibold))
                .foregroundStyle(machine.online && !stale ? .primary : .secondary)
                .lineLimit(1)
                // The name goes last when the row is short.
                .layoutPriority(1)
            if let hub {
                // A chained hub's machine wears that hub's name, reached
                // through this one (docs/architecture.md §11.2).
                HubTag(name: machine.hubID.isEmpty ? hub.name : (machine.hubName.isEmpty ? machine.hubID : machine.hubName),
                       status: hub.status, heardAt: hub.heardAt, via: machine.hubID.isEmpty ? nil : hub.name, onReconnect: onReconnect)
            }
            if stale {
            } else if !machine.online {
                Tag("离线")
            } else {
                ForEach(envs, id: \.envID) { e in envTag(e) }
            }
            if machine.isBehind() && !stale { Tag("旧版", color: StateTone.working.text) }
            // The accounts' limits, the fullest of each agent's.
            let glance = usageGlance(machine.usage)
            if !glance.isEmpty {
                // The first to give way.
                Text(glance).font(.caption).foregroundStyle(.secondary).lineLimit(1).layoutPriority(-1)
            }
            Spacer(minLength: 0)
            // How many need you, work, wait unread: a dot and a number each.
            ForEach([SessionState.needsYou, .working, .unread], id: \.self) { st in
                let n = stale ? 0 : running.filter { $0.state == st }.count
                if n > 0 {
                    HStack(spacing: 3) {
                        Circle().fill(StateTone.of(st).dot).frame(width: 7, height: 7)
                        Text("\(n)").font(.caption).foregroundStyle(.secondary)
                            .contentTransition(.numericText(value: Double(n)))
                    }
                }
            }
        }
        .textCase(nil)
    }

    @ViewBuilder private func envTag(_ e: Bonfire_V1_Env) -> some View {
        let label = e.envID == "native" ? "herdr" : "WSL " + e.envID.replacingOccurrences(of: "wsl:", with: "")
        switch e.status {
        case .hostDown: Tag("\(label) 没在运行")
        case .sleeping: Tag("\(label) 休眠")
        case .error: Tag("\(label) 出错", color: StateTone.needsYou.text)
        default: if e.envID != "native" { Tag(label) }
        }
    }
}

/// A hub's name with a dot for its connection: green connected, amber
/// connecting, grey out of reach, red turned away. A tap says what it means
/// (docs/ui-polish.md §4, F16).
private struct HubTag: View {
    let name: String
    let status: LinkStatus
    let heardAt: Date?
    /// The hub a chained hub's machine comes through; its connection is
    /// the dot's.
    var via: String?
    let onReconnect: () -> Void

    var body: some View {
        Menu {
            if let via { Text("经 \(via) 传火") }
            Text(line)
            if !status.isOnline {
                Button("重新连接", systemImage: "arrow.clockwise", action: onReconnect)
            }
        } label: {
            HStack(spacing: 4) {
                Circle().fill(color).frame(width: 6, height: 6)
                if via != nil { Image(systemName: "link").imageScale(.small) }
                Text(name).lineLimit(1)
            }
            .font(.caption2.weight(.medium)).foregroundStyle(.secondary)
            .padding(.horizontal, 6).padding(.vertical, 2)
            .background(Color(uiColor: .tertiarySystemFill), in: .rect(cornerRadius: 6))
            .fixedSize()
        }
        .accessibilityLabel(via.map { "\(name)，经 \($0) 传火，\(line)" } ?? "\(name)，\(line)")
    }

    private var color: Color {
        switch status {
        case .online: StateTone.unread.dot
        case .connecting: StateTone.working.dot
        case .offline: StateTone.offline.dot
        case .rejected: StateTone.needsYou.dot
        }
    }

    private var line: String {
        switch status {
        case .online: "已连接"
        case .connecting: "正在连接"
        case .offline: heardAt.map { "连不上，显示的是 \(cacheTime($0)) 的缓存" } ?? "连不上"
        case .rejected: "被 hub 拒绝了"
        }
    }

    private func cacheTime(_ d: Date) -> String {
        Calendar.current.isDateInToday(d) ? d.formatted(date: .omitted, time: .shortened) : d.formatted(.dateTime.month().day().hour().minute())
    }
}

/// A session row: the dot, the title, where it runs and its last words.
/// Only "needs you" is spelled out; the dot says the rest, and unread makes
/// the title bold.
struct SessionRow: View {
    let session: SessionSummary
    /// Off under the workspace's own heading.
    var showWorkspace = true
    /// Its hub is out of reach: what it does now is not known (F16).
    var stale = false

    var body: some View {
        let s = session
        let state = stale ? SessionState.unknown : s.state
        let loud = state == .unread || state == .needsYou
        HStack(alignment: .firstTextBaseline, spacing: 10) {
            StateDot(state: state, size: 9)
                .alignmentGuide(.firstTextBaseline) { $0[VerticalAlignment.center] + 5 }
            VStack(alignment: .leading, spacing: 3) {
                HStack(alignment: .firstTextBaseline) {
                    Text(s.displayTitle).font(.body.weight(loud ? .bold : .medium))
                        .foregroundStyle(state == .offline || stale ? .secondary : .primary).lineLimit(1)
                    Spacer(minLength: 4)
                    TimelineView(.everyMinute) { _ in
                        Text(ago(s.updatedAtMs)).font(.caption).foregroundStyle(.tertiary)
                    }
                }
                HStack(spacing: 6) {
                    if state == .needsYou {
                        Text("需要你" + (s.pendingInteractions > 1 ? " \(s.pendingInteractions)" : ""))
                            .font(.caption.weight(.semibold)).foregroundStyle(StateTone.needsYou.text)
                    }
                    // Being written on some device (docs/architecture.md §8.6).
                    if !s.draft.text.isEmpty {
                        Text("\(Image(systemName: "pencil")) 草稿").font(.caption).foregroundStyle(.tint)
                    }
                    Text([agentLabel(s.agent), showWorkspace ? s.workspaceName : ""].filter { !$0.isEmpty }.joined(separator: " · "))
                        .font(.caption).foregroundStyle(.secondary).lineLimit(1)
                }
                let last = preview(s.lastText)
                if state == .working && s.activitySinceMs > 0 {
                    // What it does now, in place of what it said last (docs/ui-polish.md U1).
                    // An icon in the text, at its size: a Label in a list row
                    // gets the row's large icon.
                    Text("\(Image(systemName: toolSymbol(s.activityKind))) \(activityLabel(s.activityKind, s.activity))")
                        .font(.subheadline).foregroundStyle(.secondary).lineLimit(1)
                } else if !last.isEmpty {
                    Text(last).font(.subheadline).foregroundStyle(.secondary).lineLimit(2)
                }
            }
        }
        .padding(.vertical, 2)
    }
}

/// An agent's last words as one plain paragraph: no Markdown marks, no breaks.
func preview(_ markdown: String) -> String {
    let lines = markdown.split(whereSeparator: \.isNewline)
        .map { $0.trimmingCharacters(in: .whitespaces) }
        .filter { !$0.isEmpty && !$0.hasPrefix("```") }
        .map { $0.replacing(/^(#+|[-*+>]|\d+\.)\s+/, with: "") }
    let text = lines.joined(separator: " ")
    let opts = AttributedString.MarkdownParsingOptions(interpretedSyntax: .inlineOnlyPreservingWhitespace)
    return (try? AttributedString(markdown: CJKEmphasis.fix(text), options: opts)).map { String($0.characters) } ?? text
}
