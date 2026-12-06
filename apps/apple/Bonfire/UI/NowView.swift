import SwiftUI

/// The Now tab (docs/layout.md §11.2), where the app opens: not sessions
/// but the work, from every machine and hub in reach. The keepers, the
/// leaders at work by project with the ones waiting on you first, the
/// sessions on their own that wait on you or have news; the rest behind
/// one row.
struct NowView: View {
    let hubs: Hubs
    let updates: Updates

    @Environment(Navigator.self) private var nav
    @Environment(\.appActions) private var actions
    @Environment(\.dynamicTypeSize) private var typeSize
    @State private var hold = FleetHold()
    /// The page's one line of feedback, at the bottom (ui-guidelines 5.10).
    @State private var board = NoticeBoard()
    /// The session whose end, or the leader whose team's, waits for a
    /// confirmation (6.1).
    @State private var ending: HubSession?

    /// Groups of more cards fold after this many (§11.2).
    static let groupLimit = 4
    @State private var unfolded: Set<String> = []
    /// The tree's leaders whose workers show (a wide window).
    @State private var expanded: Set<String> = []

    var body: some View {
        let listed = hubs.listed(hold.fleet)
        let home = HomeSections(listed)
        let boards = hubs.boards(hold.fleet)
        Group {
            // A wide window: the projects as a tree beside the session (§11.5).
            if nav.wide { tree(home, boards) } else { cards(home, boards) }
        }
        .contentMargins(.top, 4, for: .scrollContent)
        .animation(.smooth, value: home.shape)
        .holdsFleets(hold, hubs)
        .refreshable { await hubs.refresh() }
        .safeAreaInset(edge: .bottom) { noticeBar }
        .animation(.snappy, value: board.shape)
        .navigationTitle("现在")
        .navigationSubtitle(subtitle(home))
        .toolbar {
            if actions.newSession != nil {
                ToolbarItem(placement: .topBarTrailing) { NewWorkMenu(hubs: hubs) }
            }
        }
        .endConfirmation($ending, hubs: hubs, board: board)
    }

    // MARK: - Cards (a phone)

    private func cards(_ home: HomeSections, _ boards: [BoardEntry]) -> some View {
        List {
            notices
            pairRequestSection
            if hubs.hubs.allSatisfy({ $0.fleet.machines.isEmpty }) {
                Section { NoMachinesRow(hubs: hubs) }
            }
            if !home.waiting.isEmpty {
                Section {
                    ForEach(TroubleListEntry<HubSession>.group(home.waiting, eligibleSession: { $0 })) { entry in
                        switch entry {
                        case .single(let s): brief(s, home, showsProject: true)
                        case .batch(let batch): HInterruptedBatchRow(hubs: hubs, batch: batch) { open($0) }
                        }
                    }
                } header: {
                    header("等你", count: home.waiting.count)
                }
            }
            waitingBoards(boards)
            if !home.keepers.isEmpty {
                Section {
                    // One card, a row each (the design's): the swipe is the menu's.
                    VStack(spacing: 0) {
                        ForEach(Array(home.keepers.enumerated()), id: \.element.id) { i, k in
                            if i > 0 { Divider().padding(.leading, 48) }
                            keeper(k, home)
                        }
                    }
                    .listRowInsets(EdgeInsets(top: 4, leading: 16, bottom: 4, trailing: 16))
                } header: {
                    header("Keeper", count: home.keepers.count)
                }
            }
            ForEach(Array(home.leaders.enumerated()), id: \.element.id) { i, g in
                Section {
                    let all = unfolded.contains(g.id) || g.leaders.count <= Self.groupLimit
                    ForEach(all ? g.leaders : Array(g.leaders.prefix(Self.groupLimit))) { brief($0, home) }
                    if !all {
                        Button { withAnimation(.smooth) { _ = unfolded.insert(g.id) } } label: {
                            moreRow("还有 \(g.leaders.count - Self.groupLimit) 个")
                        }
                        .buttonStyle(.plain)
                    }
                } header: {
                    header(projectTitle(g.project), count: g.leaders.count, trailing: i == 0 ? "在跑的 Leader" : nil)
                }
            }
            if !home.fresh.isEmpty {
                Section {
                    ForEach(home.fresh) { brief($0, home, showsProject: true) }
                } header: {
                    header("新进展", count: home.fresh.count)
                }
            }
            if home.isEmpty && hubs.hubs.contains(where: { !$0.fleet.machines.isEmpty }) {
                Section { quiet }.listRowBackground(Color.clear)
            }
            if !home.solo.isEmpty || !home.fresh.isEmpty || boards.contains(where: { $0.waiting == 0 }) {
                Section {
                    if !home.solo.isEmpty || !home.fresh.isEmpty {
                        NavigationLink(value: Route.solo) {
                            Text("独行 · \(home.solo.count + home.fresh.count) 个会话")
                                .font(.subheadline).foregroundStyle(.secondary)
                                .frame(minHeight: 32)
                        }
                    }
                    ForEach(boards.filter { $0.waiting == 0 }) { BoardEntryRow(entry: $0) }
                }
            }
        }
        .listStyle(.insetGrouped)
        .listRowSpacing(12)
        .listSectionSpacing(16)
    }

    // MARK: - Tree (a wide window)

    /// Projects → Keeper → leaders at work (their workers fold under them),
    /// a row each; the brief and the team are the session page's, beside.
    private func tree(_ home: HomeSections, _ boards: [BoardEntry]) -> some View {
        List {
            notices
            pairRequestSection
            if hubs.hubs.allSatisfy({ $0.fleet.machines.isEmpty }) {
                Section { NoMachinesRow(hubs: hubs) }
            }
            if !home.waiting.isEmpty {
                Section {
                    ForEach(home.waiting) { treeRow($0, home, title: $0.goal) }
                } header: {
                    header("等你", count: home.waiting.count)
                }
            }
            waitingBoards(boards)
            ForEach(HomeTree.projects(home), id: \.self) { p in
                Section {
                    // A keeper a place, each saying where when there are more.
                    ForEach(home.keepers.filter { $0.project == p }) { k in
                        treeRow(k, home, title: home.saysPlace(k) ? "Keeper · \(hubs.placeName(k))" : "Keeper",
                                lines: home.saysPlace(k) ? 2 : 1,
                                face: AnyView(ProjectFace(project: Project(name: p, sessions: [k]), size: 28)))
                    }
                    ForEach(home.leaders.first { $0.project == p }?.leaders ?? []) { l in
                        let workers = home.workers(of: l)
                        if workers.isEmpty {
                            treeRow(l, home, title: l.goal)
                        } else {
                            DisclosureGroup(isExpanded: Binding(
                                get: { expanded.contains(l.id) || workers.contains { nav.detail == route($0) } },
                                set: { if $0 { expanded.insert(l.id) } else { expanded.remove(l.id) } })) {
                                ForEach(workers) { treeRow($0, home, title: $0.goal, size: 24) }
                            } label: {
                                treeRow(l, home, title: l.goal)
                            }
                        }
                    }
                } header: {
                    header(projectTitle(p), count: (home.leaders.first { $0.project == p }?.leaders.count ?? 0))
                }
            }
            if !home.fresh.isEmpty {
                Section {
                    ForEach(home.fresh) { treeRow($0, home, title: $0.goal) }
                } header: {
                    header("新进展", count: home.fresh.count)
                }
            }
            if home.isEmpty && hubs.hubs.contains(where: { !$0.fleet.machines.isEmpty }) {
                Section { quiet }.listRowBackground(Color.clear)
            }
            if !home.solo.isEmpty || !home.fresh.isEmpty || boards.contains(where: { $0.waiting == 0 }) {
                Section {
                    if !home.solo.isEmpty || !home.fresh.isEmpty {
                        NavigationLink(value: Route.solo) {
                            Text("独行 · \(home.solo.count + home.fresh.count) 个会话").font(.subheadline).foregroundStyle(.secondary)
                        }
                    }
                    ForEach(boards.filter { $0.waiting == 0 }) { BoardEntryRow(entry: $0) }
                }
            }
        }
        .listStyle(.insetGrouped)
    }

    private func route(_ s: HubSession) -> Route { .session(hub: s.hubId, key: s.session.ref.key) }

    /// A board with cards waiting on you: one line under them, "plaza：3 件等你 ›",
    /// its bar red as theirs (docs/layout.md §6).
    @ViewBuilder private func waitingBoards(_ boards: [BoardEntry]) -> some View {
        let waiting = boards.filter { $0.waiting > 0 }
        if !waiting.isEmpty {
            Section {
                ForEach(waiting) { b in
                    BoardEntryRow(entry: b)
                        .listRowBackground(BriefBackground(waits: true, open: nav.detail == b.route))
                }
            }
        }
    }

    /// A row of the tree: a face, a name, and the state's dot (word for
    /// VoiceOver: StateDot's label). At accessibility text sizes, the time or
    /// state dot moves below the title (docs/ui-guidelines.md 3.5).
    /// `lines`: two for a keeper saying where it runs, wrapped, not cut.
    private func treeRow(_ s: HubSession, _ home: HomeSections, title: String, size: CGFloat = 28,
                         lines: Int = 1, face: AnyView? = nil) -> some View {
        let shape = RowShape(typeSize)
        return Button { open(s) } label: {
            HStack(alignment: shape == .stacked ? .top : .center, spacing: 10) {
                (face ?? AnyView(SessionFace(hubId: s.hubId, session: s.session, project: s.project, size: size)))
                    .accessibilityHidden(true)
                if shape == .stacked {
                    VStack(alignment: .leading, spacing: 2) {
                        Text(title).font(size < 28 ? .subheadline : .body).lineLimit(max(lines, shape.titleLines))
                        if s.role == .keeper {
                            Text(ago(s.session.updatedAtMs)).font(.caption).foregroundStyle(.secondary)
                        } else {
                            StateDot(state: attentionState(s), size: 8)
                        }
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                } else {
                    Text(title).font(size < 28 ? .subheadline : .body).lineLimit(lines)
                    Spacer(minLength: 4)
                    if s.role == .keeper {
                        Text(ago(s.session.updatedAtMs)).font(.caption).foregroundStyle(.secondary)
                    } else {
                        StateDot(state: attentionState(s), size: 8)
                    }
                }
            }
            .frame(minHeight: 36)
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .openHighlight(nav.detail == route(s))
        .sessionActions(s, hubs: hubs, board: board, onEnd: { ending = $0 })
    }

    // MARK: - Rows

    private func open(_ s: HubSession) {
        nav.open(.session(hub: s.hubId, key: s.session.ref.key))
    }

    private func brief(_ s: HubSession, _ home: HomeSections, showsProject: Bool = false) -> some View {
        let hub = hubs.hub(s.hubId)
        let card = hub.flatMap { hold.fleet($0).userCard(s.session) }
        let route = Route.session(hub: s.hubId, key: s.session.ref.key)
        return Button { open(s) } label: {
            BriefCard(item: s, team: home.team(s), card: card, showsProject: showsProject,
                      link: hub?.link, asker: hub.flatMap { hold.fleet($0).asker(of: s.session) },
                      hubs: hubs,
                      onAnswer: { r in
                          guard let card else { return "这个问题不在了" }
                          return await answerCard(hubs, hub: s.hubId, interaction: card.id, r)
                      },
                      onOpen: { open(s) })
        }
        .buttonStyle(.plain)
        .listRowInsets(EdgeInsets(top: 16, leading: 16, bottom: 16, trailing: 16))
        .listRowBackground(BriefBackground(waits: s.waitsOnYou, open: nav.wide && nav.detail == route))
        .sessionActions(s, hubs: hubs, board: board, onEnd: { ending = $0 })
    }

    private func keeper(_ k: HubSession, _ home: HomeSections) -> some View {
        let route = Route.session(hub: k.hubId, key: k.session.ref.key)
        return Button { open(k) } label: {
            KeeperRow(item: k, team: home.team(k), leaders: home.leaders(of: k), link: hubs.hub(k.hubId)?.link,
                      asker: hubs.hub(k.hubId).flatMap { hold.fleet($0).asker(of: k.session) },
                      place: home.saysPlace(k) ? hubs.placeName(k) : nil,
                      hubs: hubs,
                      onOpen: { open(k) })
                .padding(.vertical, 12)
                .background { if nav.wide && nav.detail == route { Color.primary.opacity(0.06).padding(.horizontal, -16) } }
        }
        .buttonStyle(.plain)
        .contextMenu {
            if let hub = hubs.hub(k.hubId), hub.canRename {
                Button("改名字", systemImage: "character.cursor.ibeam") { actions.rename(k.hubId, k.session.ref.key) }
            }
            Button("跟 Keeper 说", systemImage: "bubble.left") { actions.askKeeper(KeeperAsk(k)) }
        }
    }

    private func moreRow(_ text: String) -> some View {
        HStack {
            Text(text)
            Spacer()
            Image(systemName: "chevron.down").font(.footnote.weight(.semibold)).foregroundStyle(.tertiary)
        }
        .font(.subheadline).foregroundStyle(.secondary)
        .frame(minHeight: 32)
        .contentShape(.rect)
    }

    /// A group's title, 13 points and quiet (§11.2), with its count.
    private func header(_ title: String, count: Int, trailing: String? = nil) -> some View {
        HStack(spacing: 6) {
            Text(title)
            Text("\(count)").contentTransition(.numericText(value: Double(count)))
            Spacer(minLength: 0)
            if let trailing { Text(trailing).font(.footnote) }
        }
        .font(.footnote)
        .foregroundStyle(.secondary)
        .textCase(nil)
        .accessibilityElement(children: .combine)
        .accessibilityAddTraits(.isHeader)
    }

    /// "2 个 Keeper · 4 个 Leader 在跑 · 1 件等你"; while no hub answers, that.
    private func subtitle(_ home: HomeSections) -> String {
        if !hubs.hubs.contains(where: { $0.status.isOnline || $0.demo }) {
            return hubs.hubs.allSatisfy(\.isStale) ? "连不上 Firelink" : "正在连接…"
        }
        return home.summary
    }

    @ViewBuilder private var noticeBar: some View {
        if let n = board.current {
            NoticeLine(kind: n.kind, text: n.text, action: n.action)
                .font(.footnote)
                .noticeSurface()
                .contentShape(.rect)
                .onTapGesture { if n.kind != .progress { board.clear() } }
                .accessibilityAction(named: "关掉提示") { board.clear() }
                .padding(.horizontal, 16).padding(.bottom, 8)
                .transition(.blurReplace)
                .id(n.id)
        }
    }

    private struct PairRequestEntry: Identifiable {
        let hub: Hub
        let request: Bonfire_V1_PairRequest
        var id: String { "\(hub.id)|\(request.requestID)" }
    }

    @ViewBuilder private var pairRequestSection: some View {
        let items = hubs.hubs.flatMap { h in
            h.visiblePairRequests.map { PairRequestEntry(hub: h, request: $0) }
        }
        if !items.isEmpty {
            Section {
                ForEach(items) { entry in
                    PairRequestCard(hub: entry.hub, request: entry.request, showSpaceName: hubs.hubs.count > 1) {
                        actions.openPairApproval(.hubRequest(hubId: entry.hub.id, requestId: entry.request.requestID, prefetched: entry.request))
                    }
                }
            } header: {
                header("登录请求", count: items.count)
            }
        }
    }

    // MARK: - Notices

    /// A newer app; a hub that turned this device away; a hub out of reach,
    /// whose sessions are not counted (docs/layout.md §3.1).
    @ViewBuilder private var notices: some View {
        if let o = updates.offer, o.build != updates.dismissed {
            Section {
                HStack(spacing: 0) {
                    Button(action: actions.updates) {
                        Label("有新版本 \(o.version)（\(o.build)）", systemImage: "arrow.down.circle")
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .frame(minHeight: 32)
                            .contentShape(.rect)
                    }
                    .buttonStyle(.plain)
                    Button("不再提示新版本", systemImage: "xmark") { updates.dismissed = o.build }
                        .labelStyle(.iconOnly).foregroundStyle(.secondary)
                        .frame(width: 44, height: 44).contentShape(.rect)
                        .buttonStyle(.plain)
                }
                .font(.subheadline)
            }
        }
        // A notice line, not an amber row (ui-guidelines 4.6, 5.10): a tap
        // goes to what fixes it.
        ForEach(hubs.hubs) { h in
            if let r = rejection(h) {
                Section {
                    Button(action: r.fix) {
                        NoticeLine(kind: .warning, text: r.text, goes: true).font(.subheadline).contentShape(.rect)
                    }
                    .buttonStyle(.plain)
                    .accessibilityHint(r.hint)
                }
            }
        }
        ForEach(hubs.hubs.filter { if case .offline = $0.status { true } else { false } }) { h in
            Section {
                Button { actions.select(.machines) } label: {
                    HStack(spacing: 8) {
                        Image(systemName: "icloud.slash")
                        Text(awayLine(h)).frame(maxWidth: .infinity, alignment: .leading)
                        Image(systemName: "chevron.right").font(.footnote.weight(.semibold)).foregroundStyle(.tertiary)
                    }
                    .font(.subheadline).foregroundStyle(.secondary)
                    .frame(minHeight: 32)
                    .contentShape(.rect)
                }
                .buttonStyle(.plain)
            }
        }
    }

    /// "work 连不上，那边 2 台电脑的会话没算进来".
    private func awayLine(_ h: Hub) -> String {
        let n = hubs.machines(h, h.fleet).count
        return n > 0 ? "\(h.name) 连不上，那边 \(n) 台电脑的会话没算进来" : "\(h.name) 连不上"
    }

    /// What needs doing about a hub that turned this device away, and the
    /// way to do it: pair again, or update the app (ui-guidelines 5.4).
    private func rejection(_ h: Hub) -> (text: String, hint: String, fix: () -> Void)? {
        guard case .rejected(let code) = h.status else { return nil }
        let pair = "打开配对", update = "打开 App 更新"
        switch code {
        case CloseCode.version: return ("\(h.name) 的版本和 App 对不上，更新 App 试试", update, actions.updates)
        case CloseCode.replaced: return ("\(h.name)：这台设备在别处登录了，重新配对再用", pair, actions.addHub)
        case CloseCode.auth, CloseCode.revoked: return ("\(h.name) 不认这台设备了，重新配对再用", pair, actions.addHub)
        default: return ("\(h.name) 拒绝了连接，重新配对试试", pair, actions.addHub)
        }
    }

    /// Nothing waits: say so, and the ways on.
    private var quiet: some View {
        ContentUnavailableView {
            Label("都在自己跑，没有等你的", systemImage: "moon.zzz")
        } actions: {
            HStack(spacing: 10) {
                if actions.newSession != nil, hubs.hubs.contains(where: \.canSteer) {
                    Button { actions.askKeeper(KeeperAsk()) } label: { Text("跟 Keeper 说").fixedSize() }
                        .buttonStyle(.borderedProminent).tint(.ink)
                        .foregroundStyle(Color(uiColor: .systemBackground))
                } else if let new = actions.newSession {
                    Button { new(NewSessionSeed()) } label: { Text("新建会话").fixedSize() }
                        .buttonStyle(.borderedProminent).tint(.ink)
                        .foregroundStyle(Color(uiColor: .systemBackground))
                }
                Button { actions.select(.projects) } label: { Text("看项目").fixedSize() }
                    .buttonStyle(.bordered).tint(.primary)
            }
            .buttonBorderShape(.capsule)
            .controlSize(.large)
        }
        .frame(maxWidth: .infinity)
    }
}

/// The "+" of Now (§11.2): tell a keeper, first; start a session yourself,
/// second. A hub without teams: straight to the welcome page.
struct NewWorkMenu: View {
    let hubs: Hubs
    @Environment(\.appActions) private var actions

    var body: some View {
        if hubs.hubs.contains(where: \.canSteer) {
            Menu("新建", systemImage: "plus") {
                Button("跟 Keeper 说", systemImage: "bubble.left") { actions.askKeeper(KeeperAsk()) }
                Button("自己开一个会话", systemImage: "plus") { actions.newSession?(NewSessionSeed()) }
            }
        } else if let new = actions.newSession {
            Button("新建会话", systemImage: "plus") { new(NewSessionSeed()) }
        }
    }
}

/// The sessions on their own behind "独行 · N 个会话 ›": working, news,
/// quiet (§11.2).
struct SoloView: View {
    let hubs: Hubs
    @State private var hold = FleetHold()
    @State private var board = NoticeBoard()
    @State private var ending: HubSession?

    var body: some View {
        let scopeId = AppLayout.current == .h ? hubs.activeHub?.id : nil
        let solo = SoloSections(hubs.listed(hubId: scopeId, hold.fleet))
        List {
            section("工作中", solo.working)
            section("新进展", solo.fresh)
            section("安静", solo.quiet)
        }
        .listStyle(.insetGrouped)
        .overlay {
            if solo.working.isEmpty && solo.fresh.isEmpty && solo.quiet.isEmpty {
                ContentUnavailableView("没有独行的会话", systemImage: "person")
            }
        }
        .holdsFleets(hold, hubs)
        .safeAreaInset(edge: .bottom) {
            if let n = board.current {
                NoticeLine(kind: n.kind, text: n.text, action: n.action).font(.footnote).noticeSurface()
                    .padding(.horizontal, 16).padding(.bottom, 8)
            }
        }
        .navigationTitle("独行")
        .environment(board)
        .endConfirmation($ending, hubs: hubs, board: board)
    }

    @ViewBuilder private func section(_ title: String, _ list: [HubSession]) -> some View {
        if !list.isEmpty {
            Section {
                ForEach(list) { s in
                    SessionItem(hubs: hubs, item: s, quiet: s.waiting, onEnd: { ending = $0 })
                }
            } header: {
                Text(title).font(.footnote).foregroundStyle(.secondary).textCase(nil)
            }
        }
    }
}
