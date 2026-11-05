import SwiftUI

/// The Now tab (docs/layout.md §3.1, §10), where the app opens: only what
/// is going on, from every machine and hub in reach. Mission control: a
/// wall of tiles (what needs you with its quick answers, the pinned, the
/// rest grouped, the seen ones as capsules), or the same tiles on a board
/// by stage.
struct NowView: View {
    let hubs: Hubs
    let updates: Updates

    @Environment(Navigator.self) private var nav
    @Environment(\.appActions) private var actions
    @Environment(WallSettings.self) private var wall
    @State private var hold = FleetHold()
    /// The page's one line of feedback, at the bottom (ui-guidelines 5.10).
    @State private var board = NoticeBoard()
    /// The session whose end waits for a confirmation (6.1).
    @State private var ending: HubSession?
    @State private var width: CGFloat = 390
    @Environment(\.dynamicTypeSize) private var size

    /// Cards of hubs in reach, oldest first: the others' cannot be answered.
    private var cards: [(hub: Hub, ix: Interaction)] {
        hubs.hubs.filter { !$0.isStale }.flatMap { h in
            hold.fleet(h).pending.filter { hubs.shows(h, machineID: $0.session.machineID) }.map { (h, $0) }
        }
    }

    var body: some View {
        let listed = hubs.listed(hold.fleet)
        let now = NowSections(listed)
        Group {
            switch wall.layout {
            case .wall: wallPage(listed)
            case .board: boardPage(listed)
            }
        }
        .background(Color(uiColor: .systemGroupedBackground))
        .safeAreaInset(edge: .bottom) { noticeBar }
        .animation(.snappy, value: board.shape)
        .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { width = $0 }
        .navigationTitle("现在")
        .navigationSubtitle(subtitle(now))
        .toolbar {
            if wall.layout == .wall { ToolbarItem(placement: .topBarTrailing) { arrangeMenu } }
            if let new = actions.newSession {
                ToolbarItem(placement: .topBarTrailing) {
                    Button("新建会话", systemImage: "plus") { new(NewSessionSeed()) }
                }
            }
        }
        .confirmationDialog("结束会话？", isPresented: Binding(get: { ending != nil }, set: { if !$0 { ending = nil } }),
                            titleVisibility: .visible, presenting: ending) { s in
            Button("结束会话", role: .destructive) { end(s, closePane: false) }
            Button("结束并关掉窗格", role: .destructive) { end(s, closePane: true) }
        } message: { s in
            Text("「\(s.session.displayTitle)」的 agent 会正常退出，对话留在已结束里，可以再恢复")
        }
    }

    // MARK: - Wall

    /// Tiles per row: on a phone as chosen; a wide window as many as fit,
    /// 2 to 4 (docs/layout.md §10.2).
    private var columns: Int {
        // Big text: one a row, nothing squeezed (ui-guidelines 3.5).
        if size.isAccessibilitySize { return nav.wide ? 2 : 1 }
        return nav.wide ? min(4, max(2, Int((width - 20) / 202))) : wall.density
    }

    private func grid(_ n: Int) -> [GridItem] {
        Array(repeating: GridItem(.flexible(), spacing: 12, alignment: .top), count: max(1, n))
    }

    private func wallPage(_ listed: [HubSession]) -> some View {
        let sections = WallSections(listed, pinned: wall.pinned, grouping: wall.grouping)
        let cards = cards
        // Needing you with no card to answer here (a dialog the screen did
        // not give away): a tile.
        let uncarded = sections.needsYou.filter { s in !cards.contains { $0.hub.id == s.hubId && $0.ix.session.key == s.session.ref.key } }
        let place = TilePlace(grouping: wall.grouping)
        return ScrollView {
            VStack(alignment: .leading, spacing: 12) {
                layoutPicker
                notices
                if hubs.hubs.allSatisfy({ $0.fleet.machines.isEmpty }) {
                    NoMachinesRow(hubs: hubs).surface()
                }
                if !cards.isEmpty || !uncarded.isEmpty {
                    header("需要你", count: sections.needsYou.count, badge: true)
                    // A row each; two across a wide wall.
                    LazyVGrid(columns: grid(nav.wide && width >= 640 ? 2 : 1), alignment: .leading, spacing: 12) {
                        ForEach(Array(cards.enumerated()), id: \.element.ix.id) { i, c in card(c.hub, c.ix, listed, lead: i == 0) }
                        ForEach(uncarded) { tile($0, place: .both, density: 1) }
                    }
                }
                if !sections.pinned.isEmpty {
                    header("置顶", symbol: "pin")
                    LazyVGrid(columns: grid(columns), alignment: .leading, spacing: 12) {
                        ForEach(sections.pinned) { tile($0, place: .both) }
                    }
                }
                ForEach(sections.groups) { g in
                    groupHeader(g)
                    LazyVGrid(columns: grid(columns), alignment: .leading, spacing: 12) {
                        ForEach(g.sessions) { tile($0, place: place, quiet: $0.waiting) }
                    }
                }
                if sections.isEmpty && cards.isEmpty && hubs.hubs.contains(where: { !$0.fleet.machines.isEmpty }) { quiet }
                if !sections.recent.isEmpty {
                    header("最近")
                    ScrollView(.horizontal, showsIndicators: false) {
                        HStack(spacing: 8) {
                            ForEach(sections.recent) { s in
                                let route = Route.session(hub: s.hubId, key: s.session.ref.key)
                                Button { nav.open(route) } label: { RecentCapsule(item: s) }
                                    .buttonStyle(.plain)
                                    .tileActions(s, hubs: hubs, wall: wall, onEnd: { ending = $0 })
                            }
                        }
                    }
                    .contentMargins(.horizontal, 16, for: .scrollContent)
                    .padding(.horizontal, -16)
                }
                let shown = Set((sections.needsYou + sections.pinned + sections.recent + sections.groups.flatMap(\.sessions)).map(\.id))
                if !(sections.isEmpty && cards.isEmpty), listed.contains(where: { !shown.contains($0.id) }) {
                    Button { actions.select(.projects) } label: {
                        HStack {
                            Text("其余的会话按项目放在「项目」里")
                            Spacer()
                            Image(systemName: "chevron.right").font(.footnote.weight(.semibold)).foregroundStyle(.tertiary)
                        }
                        .font(.subheadline).foregroundStyle(.secondary)
                        .frame(minHeight: 44)
                        .contentShape(.rect)
                    }
                    .buttonStyle(.plain)
                }
            }
            .padding(.horizontal, 16)
            .padding(.bottom, 16)
            .animation(.smooth, value: sections.shape + cards.map(\.ix.id))
            .animation(.smooth, value: columns)
        }
        .holdsFleets(hold, hubs)
        .refreshable { await hubs.refresh() }
    }

    /// A tile that opens its session, with the long press's actions.
    private func tile(_ s: HubSession, place: TilePlace, density: Int? = nil, quiet: Bool = false) -> some View {
        let route = Route.session(hub: s.hubId, key: s.session.ref.key)
        return Button { nav.open(route) } label: {
            SessionTile(item: s, density: density ?? (nav.wide ? 2 : min(wall.density, columns == 1 ? 2 : 3)), place: place, quiet: quiet)
        }
        .buttonStyle(.plain)
        .openOutline(nav.wide && nav.detail == route)
        .tileActions(s, hubs: hubs, wall: wall, onEnd: { ending = $0 })
    }

    /// A card with its quick answers on a big tile; a tap beside them
    /// opens the session.
    private func card(_ h: Hub, _ ix: Interaction, _ listed: [HubSession], lead: Bool) -> some View {
        let s = listed.first { $0.hubId == h.id && $0.session.ref.key == ix.session.key }
        let route = Route.session(hub: h.id, key: ix.session.key)
        return NeedsYouCard(
            ix: ix,
            agent: s?.session.agent ?? "",
            sessionTitle: s?.session.displayTitle ?? ix.session.sessionID,
            place: s.map { [projectTitle($0.project), $0.machine].joined(separator: " · ") } ?? "",
            onAnswer: { await answerCard(hubs, hub: h.id, interaction: ix.id, $0) },
            lead: lead,
            onOpen: { nav.open(route) }
        )
        .padding(.horizontal, 12).padding(.vertical, 6)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(Color(uiColor: .secondarySystemGroupedBackground), in: .rect(cornerRadius: 16))
        .overlay { RoundedRectangle(cornerRadius: 16).strokeBorder(StateTone.needsYou.dot, lineWidth: 1.5) }
        .contentShape(.rect(cornerRadius: 16))
        .onTapGesture { nav.open(route) }
        .openOutline(nav.wide && nav.detail == route)
        .modifier(OptionalTileActions(item: s, hubs: hubs, wall: wall, onEnd: { ending = $0 }))
    }

    // MARK: - Board

    private func boardPage(_ listed: [HubSession]) -> some View {
        let asks = Dictionary(cards.map { ($0.hub.id + "|" + $0.ix.session.key, cardText($0.ix)) }, uniquingKeysWith: { a, _ in a })
        return VStack(alignment: .leading, spacing: 8) {
            VStack(alignment: .leading, spacing: 12) {
                layoutPicker
                notices
            }
            .padding(.horizontal, 16)
            BoardView(hubs: hubs, columns: BoardColumns(listed), asks: asks, wide: nav.wide, board: board,
                      onEnd: { ending = $0 })
        }
    }

    // MARK: - Header parts

    private var layoutPicker: some View {
        @Bindable var wall = wall
        return Picker("排法", selection: $wall.layout) {
            Text("墙").tag(NowLayout.wall)
            Text("看板").tag(NowLayout.board)
        }
        .pickerStyle(.segmented)
        .frame(maxWidth: 220)
        .padding(.top, 4)
    }

    /// How the wall groups and, on a phone, how many tiles a row.
    private var arrangeMenu: some View {
        @Bindable var wall = wall
        return Menu("排列方式", systemImage: "rectangle.grid.2x2") {
            Picker("分组", selection: $wall.grouping) {
                ForEach(WallGrouping.allCases, id: \.self) { Text($0.label).tag($0) }
            }
            if !nav.wide {
                Picker("每行", selection: $wall.density) {
                    Text("1 列").tag(1)
                    Text("2 列").tag(2)
                    Text("3 列").tag(3)
                }
            }
        }
    }

    /// A machine's or a project's name over its tiles, with their counts.
    private func groupHeader(_ g: TileGroup) -> some View {
        HStack(spacing: 6) {
            switch wall.grouping {
            case .machine:
                Image(systemName: "desktopcomputer").foregroundStyle(.secondary).accessibilityHidden(true)
                Text(g.title)
            case .project:
                ProjectFace(project: Project(name: g.id, sessions: g.sessions), size: 20).accessibilityHidden(true)
                Text(g.title)
            case .none:
                EmptyView()
            }
            StateCounts(needsYou: 0, working: g.sessions.filter { $0.state == .working }.count,
                        unread: g.sessions.filter { $0.state == .unread }.count)
            Spacer(minLength: 0)
        }
        .font(.subheadline.weight(.semibold)).foregroundStyle(Color.primary)
        .padding(.top, 8)
        .accessibilityElement(children: .combine)
        .accessibilityAddTraits(.isHeader)
    }

    /// A section's title and count; the needs-you count as white on red,
    /// a red dark enough for white (ui-guidelines 4.4).
    private func header(_ title: String, count: Int? = nil, badge: Bool = false, symbol: String? = nil) -> some View {
        HStack(spacing: 6) {
            if let symbol { Image(systemName: symbol).foregroundStyle(.secondary).accessibilityHidden(true) }
            Text(title)
            if let count, badge {
                Text("\(count)")
                    .font(.caption.weight(.bold)).foregroundStyle(.white)
                    .contentTransition(.numericText(value: Double(count)))
                    .padding(.horizontal, 6).frame(minWidth: 20, minHeight: 20)
                    .background(StateTone.needsYouBadge, in: .capsule)
            } else if let count {
                Text("\(count)").foregroundStyle(.secondary)
                    .contentTransition(.numericText(value: Double(count)))
            }
        }
        .font(.subheadline.weight(.semibold)).foregroundStyle(Color.primary)
        .padding(.top, 8)
        .accessibilityElement(children: .combine)
        .accessibilityAddTraits(.isHeader)
    }

    /// "1 个需要你 · 2 个工作中 · 1 个完成未看"; while no hub answers, that.
    private func subtitle(_ now: NowSections) -> String {
        if !hubs.hubs.contains(where: { $0.status.isOnline }) {
            return hubs.hubs.allSatisfy(\.isStale) ? "连不上 Firelink" : "正在连接…"
        }
        return now.summary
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

    private func end(_ s: HubSession, closePane: Bool) {
        Task {
            await board.run("正在结束会话…", done: nil, failed: "会话没结束") {
                await hubs.endSession(s.hubId, key: s.session.ref.key, closePane: closePane)
                    .map { "\($0)。再试一次，或者在电脑上退出 agent" }
            }
        }
    }

    // MARK: - Notices

    /// A newer app; a hub that turned this device away; a hub out of reach,
    /// whose sessions are not counted (docs/layout.md §3.1).
    @ViewBuilder private var notices: some View {
        if let o = updates.offer, o.build != updates.dismissed {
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
            .surface(trailing: 4)
        }
        // A notice line, not an amber row (ui-guidelines 4.6, 5.10): a tap
        // goes to what fixes it.
        ForEach(hubs.hubs) { h in
            if let r = rejection(h) {
                Button(action: r.fix) {
                    NoticeLine(kind: .warning, text: r.text, goes: true).font(.subheadline).contentShape(.rect)
                }
                .buttonStyle(.plain)
                .accessibilityHint(r.hint)
                .surface()
            }
        }
        ForEach(hubs.hubs.filter { if case .offline = $0.status { true } else { false } }) { h in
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
            .surface()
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

    /// Nothing going on: start something, or look through the projects.
    private var quiet: some View {
        ContentUnavailableView {
            Label("现在没有在跑的", systemImage: "moon.zzz")
        } actions: {
            HStack(spacing: 10) {
                if let new = actions.newSession {
                    Button { new(NewSessionSeed()) } label: { Text("新建会话").fixedSize() }
                        .buttonStyle(.borderedProminent).tint(.ink)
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

/// The long press of a card's tile, once its session is known.
private struct OptionalTileActions: ViewModifier {
    let item: HubSession?
    let hubs: Hubs
    let wall: WallSettings
    let onEnd: (HubSession) -> Void

    func body(content: Content) -> some View {
        if let item {
            content.tileActions(item, hubs: hubs, wall: wall, onEnd: onEnd)
        } else {
            content
        }
    }
}

extension View {
    /// A row of the wall that is not a tile (a notice): on the tiles' surface.
    func surface(trailing: CGFloat = 12) -> some View {
        padding(.leading, 12).padding(.trailing, trailing).padding(.vertical, 6)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(Color(uiColor: .secondarySystemGroupedBackground), in: .rect(cornerRadius: 12))
    }

    /// The tile of the session open beside the wall (a wide window).
    func openOutline(_ on: Bool) -> some View {
        overlay {
            if on { RoundedRectangle(cornerRadius: 16).strokeBorder(Color.primary.opacity(0.35), lineWidth: 2) }
        }
    }
}
