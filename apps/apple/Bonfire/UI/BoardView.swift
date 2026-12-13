import SwiftUI

/// A plugin's board (docs/layout.md §6, docs/protocol.md §11.11): its
/// sessions as cards in the platform's own columns. A phone shows one
/// column a screen, swiped across, the columns' names on top; a wide window
/// all of them side by side, a card's session opening on the right. Cards
/// move by the long-press menu, or by dragging them in a wide window; the
/// hub's next update puts them in their new column, not the app.
struct BoardPage: View {
    let hubs: Hubs
    let hubId: String
    /// "machine/env".
    let envKey: String
    /// The column to open on.
    var column: String?
    let wide: Bool

    @Environment(Navigator.self) private var nav
    @State private var hold = FleetHold()
    @State private var notices = NoticeBoard()
    /// The column shown on a phone.
    @State private var shown: String?
    /// Only cards filed under this; nil, all.
    @State private var group: String?
    /// The card whose session shows beside the board (a wide window).
    @State private var open: String?
    /// The card being dragged, by HubSession.id: other columns it cannot
    /// go to grey out.
    @State private var dragging: String?
    @State private var target: String?
    /// A move into a column that asks first (BoardColumn.confirm).
    @State private var confirming: Move?

    init(hubs: Hubs, hubId: String, envKey: String, column: String?, wide: Bool) {
        self.hubs = hubs
        self.hubId = hubId
        self.envKey = envKey
        self.column = column
        self.wide = wide
        // Before the pages are laid out: set later, the pager stays on the first.
        _shown = State(initialValue: column)
    }

    private struct Move: Identifiable {
        let card: HubSession
        let column: BoardColumn
        var id: String { card.id + ">" + column.id }
    }

    var body: some View {
        if let hub = hubs.hub(hubId), let env = hold.fleet(hub).envs[envKey], env.showsBoard {
            page(hub, env)
        } else {
            ContentUnavailableView("这个看板不在了", systemImage: "rectangle.split.3x1")
        }
    }

    private func page(_ hub: Hub, _ env: Bonfire_V1_Env) -> some View {
        let all = hubs.boardSessions(hubId, env: envKey, hold.fleet)
        let cards = BoardCards(columns: env.board.columns, sessions: all, group: group)
        let waiting = all.filter(\.waitsOnYou).count
        let subtitle = waiting > 0 ? "\(all.count) 件 · \(waiting) 项待处理" : "\(all.count) 件"
        let shape: [String: [String]] = cards.cards.mapValues { $0.map(\.id) }
        let board = Group {
            if wide { wideBoard(cards) } else { phoneBoard(cards) }
        }
        // The cards' grey under the board itself: the inspector's column has its own.
        .background(Color(uiColor: .systemGroupedBackground))
        return titles(dialogs(board, hub, all), envName(env), subtitle)
            .motion(Motion.sheet, value: shape)
            .onAppear { if shown == nil { shown = column ?? cards.columns.first?.id } }
            // A filter that leaves no card goes with the last one.
            .onChange(of: cards.groups) { _, gs in if let g = group, !gs.contains(g) { group = nil } }
    }

    private func titles(_ v: some View, _ title: String, _ subtitle: String) -> some View {
        v.navigationTitle(title)
            .navigationSubtitle(subtitle)
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                if wide {
                    ToolbarItem(placement: .topBarLeading) {
                        Button("关闭看板", systemImage: "xmark") {
                            nav.close(.board(hub: hubId, env: envKey, column: column))
                        }
                    }
                }
            }
            .safeAreaInset(edge: .bottom) { noticeBar }
            .motion(Motion.snappy, value: notices.shape)
    }

    /// The confirmation of a move; the open card's session beside the board.
    private func dialogs(_ v: some View, _ hub: Hub, _ all: [HubSession]) -> some View {
        let asking = Binding<Bool> { confirming != nil } set: { if !$0 { confirming = nil } }
        let showing = Binding<Bool> { wide && open != nil } set: { if !$0 { open = nil } }
        let title = confirming.map { "移到「\($0.column.name)」？" } ?? ""
        return v
            .alert(title, isPresented: asking, presenting: confirming) { m in
                Button("移到\(m.column.name)") { move(m.card, to: m.column) }
                Button("取消", role: .cancel) {}
            } message: { m in
                Text(m.card.goal)
            }
            .inspector(isPresented: showing) {
                if let open, let s = all.first(where: { $0.id == open }) {
                    NavigationStack {
                        SessionPage(hubs: hubs, hub: hub, key: s.session.ref.key, wide: true)
                            .toolbar {
                                ToolbarItem(placement: .topBarTrailing) {
                                    Button("收起会话", systemImage: "xmark") { self.open = nil }
                                }
                            }
                    }
                    // Solid: the board's columns run on under it.
                    .background(Color(uiColor: .systemBackground))
                    .id(open)
                    .inspectorColumnWidth(min: 360, ideal: 420, max: 520)
                }
            }
    }

    // MARK: - A phone: a column a screen

    private func phoneBoard(_ cards: BoardCards) -> some View {
        VStack(spacing: 0) {
            columnTabs(cards)
            if !cards.groups.isEmpty {
                HStack {
                    groupMenu(cards)
                    Spacer()
                }
                .padding(.horizontal, 16)
                .padding(.bottom, 4)
            }
            ScrollViewReader { proxy in
                ScrollView(.horizontal) {
                    LazyHStack(spacing: 0) {
                        ForEach(cards.columns, id: \.id) { c in
                            column(c, cards, spacing: 12)
                                .containerRelativeFrame(.horizontal)
                                .id(c.id)
                        }
                    }
                    .scrollTargetLayout()
                }
                .scrollTargetBehavior(.paging)
                .scrollPosition(id: $shown)
                .scrollIndicators(.hidden)
                // The position given before layout is not taken: the column to
                // open on, once the pages are there.
                .task {
                    guard let c = shown else { return }
                    await Task.yield()
                    proxy.scrollTo(c, anchor: .leading)
                }
            }
        }
    }

    /// The columns' names and counts on top; a tap goes to one.
    private func columnTabs(_ cards: BoardCards) -> some View {
        ScrollViewReader { proxy in
            ScrollView(.horizontal) {
                HStack(spacing: 8) {
                    ForEach(cards.columns, id: \.id) { c in
                        let on = shown == c.id
                        Button {
                            Motion.animate(Motion.sheet) { shown = c.id }
                        } label: {
                            HStack(spacing: 6) {
                                Text(c.name)
                                Text("\(cards.cards(c.id).count)")
                                    .foregroundStyle(on ? Color(uiColor: .systemBackground).opacity(0.75) : .secondary)
                                    .contentTransition(.numericText())
                            }
                            .font(.subheadline)
                            .padding(.horizontal, Space.lg)
                            .frame(minHeight: 36)
                            .foregroundStyle(on ? Color(uiColor: .systemBackground) : .primary)
                            .background(on ? Color.ink : Color(uiColor: .secondarySystemGroupedBackground), in: .capsule)
                            .contentShape(.capsule)
                        }
                        .buttonStyle(.plain)
                        .frame(minHeight: 44)
                        .id(c.id)
                        .accessibilityLabel("\(c.name) \(cards.cards(c.id).count) 件")
                        .accessibilityAddTraits(on ? .isSelected : [])
                    }
                }
                .padding(.horizontal, 16)
            }
            .scrollIndicators(.hidden)
            .onChange(of: shown) { _, c in Motion.animateOrSkip(Motion.sheet) { proxy.scrollTo(c, anchor: .center) } }
        }
    }

    // MARK: - A wide window: the columns side by side

    private func wideBoard(_ cards: BoardCards) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            if !cards.groups.isEmpty { groupChips(cards) }
            GeometryReader { geo in
                let n = CGFloat(max(cards.columns.count, 1))
                let width = max(240, (geo.size.width - 32 - 12 * (n - 1)) / n)
                ScrollView(.horizontal) {
                    HStack(alignment: .top, spacing: 12) {
                        ForEach(cards.columns, id: \.id) { c in
                            VStack(alignment: .leading, spacing: 8) {
                                HStack(spacing: 6) {
                                    Text(c.name)
                                    Text("\(cards.cards(c.id).count)").contentTransition(.numericText())
                                }
                                .font(.footnote).foregroundStyle(.secondary)
                                .padding(.horizontal, 4)
                                .accessibilityElement(children: .combine)
                                .accessibilityAddTraits(.isHeader)
                                column(c, cards, spacing: 8, inset: 0)
                            }
                            .frame(width: width)
                            .frame(maxHeight: .infinity, alignment: .top)
                            .padding(.vertical, 4)
                            .background(target == c.id ? Color.primary.opacity(0.05) : .clear, in: .rect(cornerRadius: 16))
                            .opacity(dragging != nil && !c.droppable && !holds(c, cards) ? 0.4 : 1)
                            .dropDestination(for: String.self) { keys, _ in
                                drop(keys.first, on: c, cards)
                            } isTargeted: { on in
                                if on && c.droppable { target = c.id } else if target == c.id { target = nil }
                            }
                        }
                    }
                    .padding(.horizontal, 16)
                    .frame(minHeight: geo.size.height, alignment: .top)
                }
                .scrollIndicators(.hidden)
            }
        }
        .padding(.top, 4)
    }

    /// Whether the card being dragged is in this column.
    private func holds(_ c: BoardColumn, _ cards: BoardCards) -> Bool {
        cards.cards(c.id).contains { $0.id == dragging }
    }

    private func drop(_ key: String?, on c: BoardColumn, _ cards: BoardCards) -> Bool {
        dragging = nil
        target = nil
        guard let key, let card = cards.cards.values.joined().first(where: { $0.session.ref.key == key }) else { return false }
        guard c.droppable else {
            notices.note("「\(c.name)」不能拖进去")
            return false
        }
        request(card, to: c)
        return true
    }

    /// The filter as chips (a wide window): all, then each group.
    private func groupChips(_ cards: BoardCards) -> some View {
        ScrollView(.horizontal) {
            HStack(spacing: 8) {
                chip("全部", on: group == nil) { group = nil }
                ForEach(cards.groups, id: \.self) { g in chip(g, on: group == g) { group = g } }
            }
            .padding(.horizontal, 16)
        }
        .scrollIndicators(.hidden)
    }

    private func chip(_ text: String, on: Bool, _ action: @escaping () -> Void) -> some View {
        Button(action: action) {
            Text(text)
                .font(.subheadline)
                .padding(.horizontal, Space.lg)
                .frame(minHeight: 32)
                .foregroundStyle(on ? Color(uiColor: .systemBackground) : .primary)
                .background(on ? Color.ink : Color(uiColor: .secondarySystemGroupedBackground), in: .capsule)
                .contentShape(.capsule)
        }
        .buttonStyle(.plain)
        .frame(minHeight: 44)
        .accessibilityAddTraits(on ? .isSelected : [])
    }

    /// "分区：全部 ⌄" (a phone).
    private func groupMenu(_ cards: BoardCards) -> some View {
        Menu {
            Picker("分区", selection: $group) {
                Text("全部").tag(String?.none)
                ForEach(cards.groups, id: \.self) { Text($0).tag(Optional($0)) }
            }
        } label: {
            HStack(spacing: 4) {
                Text("分区：\(group ?? "全部")")
                Image(systemName: "chevron.down").font(.caption.weight(.semibold)).accessibilityHidden(true)
            }
            .font(.subheadline)
            .foregroundStyle(.secondary)
            .frame(minHeight: 44)
            .contentShape(.rect)
        }
        .accessibilityLabel("按分区筛选，现在是\(group ?? "全部")")
    }

    // MARK: - A column and its cards

    /// A column's cards, lazily: a platform may have hundreds.
    private func column(_ c: BoardColumn, _ cards: BoardCards, spacing: CGFloat, inset: CGFloat = 16) -> some View {
        let list = cards.cards(c.id)
        return ScrollView {
            LazyVStack(spacing: spacing) {
                ForEach(list) { s in card(s, in: c, cards) }
            }
            .padding(.horizontal, inset)
            .padding(.top, 4)
            .padding(.bottom, 16)
        }
        .holdsFleets(hold, hubs)
        .overlay {
            if list.isEmpty {
                Text(group == nil ? "这一列没有事" : "这一列没有\(group ?? "")的事")
                    .font(.subheadline).foregroundStyle(.secondary)
                    .frame(maxHeight: .infinity, alignment: wide ? .top : .center)
                    .padding(.top, wide ? 24 : 0)
            }
        }
    }

    @ViewBuilder private func card(_ s: HubSession, in c: BoardColumn, _ cards: BoardCards) -> some View {
        let button = Button { openCard(s) } label: {
            BoardCard(item: s, showsGroup: group == nil, compact: wide, open: wide && open == s.id)
        }
        .buttonStyle(.plain)
        .contextMenu { menu(s, in: c, cards) }
        .accessibilityActions {
            ForEach(cards.columns.filter { $0.id != c.id && $0.droppable }, id: \.id) { to in
                Button("移到\(to.name)") { request(s, to: to) }
            }
        }
        if wide {
            button
                .draggable(startDrag(s)) {
                    BoardCard(item: s, showsGroup: group == nil, compact: true).frame(width: 260)
                }
                .modifier(DragEnd { dragging = nil; target = nil })
        } else {
            button
        }
    }

    /// The payload of a drag, as it starts: the session's key.
    private func startDrag(_ s: HubSession) -> String {
        dragging = s.id
        return s.session.ref.key
    }

    /// "移到…" with the columns: those a card cannot go into grey (the
    /// platform's rule, not now's).
    @ViewBuilder private func menu(_ s: HubSession, in c: BoardColumn, _ cards: BoardCards) -> some View {
        // Open, not a submenu: one tap less.
        Section("移到…") {
            ForEach(cards.columns.filter { $0.id != c.id }, id: \.id) { to in
                Button(to.name, systemImage: BonfireIcon.moveCard.systemName) { request(s, to: to) }.disabled(!to.droppable)
            }
        }
        Button("打开会话", systemImage: "bubble.left.and.text.bubble.right") { openCard(s) }
    }

    private func openCard(_ s: HubSession) {
        if wide {
            open = open == s.id ? nil : s.id
        } else {
            nav.open(.session(hub: s.hubId, key: s.session.ref.key))
        }
    }

    private func request(_ s: HubSession, to c: BoardColumn) {
        guard c.droppable, c.id != s.session.boardColumn else { return }
        if c.confirm { confirming = Move(card: s, column: c) } else { move(s, to: c) }
    }

    private func move(_ s: HubSession, to c: BoardColumn) {
        Task {
            await notices.run("正在移到「\(c.name)」…", done: nil, failed: "没移到「\(c.name)」") {
                await hubs.moveCard(hubId, key: s.session.ref.key, to: c.id)
            }
        }
    }

    @ViewBuilder private var noticeBar: some View {
        if let n = notices.current {
            NoticeLine(kind: n.kind, text: n.text, action: n.action)
                .font(.footnote)
                .noticeSurface()
                .contentShape(.rect)
                .onTapGesture { if n.kind != .progress { notices.clear() } }
                .accessibilityAction(named: "关掉提示") { notices.clear() }
                .padding(.horizontal, 16).padding(.bottom, 8)
                .transition(.blurReplace)
                .id(n.id)
        }
    }
}

/// Clears a drag's state once it ends, dropped or not; before iOS 27 there
/// is no telling, and only a drop clears it.
private struct DragEnd: ViewModifier {
    let ended: () -> Void

    func body(content: Content) -> some View {
        if #available(iOS 27, *) {
            content.onDragSessionUpdated { s in
                switch s.phase {
                case .ended, .dataTransferCompleted: ended()
                default: break
                }
            }
        } else {
            content
        }
    }
}

/// A card on a board: its goal, where it stands or what it wants of you,
/// and its group and time; one waiting on you has the red bar on its left
/// (docs/layout.md §11.2's look: three lines at most, colour only there).
struct BoardCard: View {
    let item: HubSession
    var showsGroup = true
    var compact = false
    var open = false

    @Environment(\.dynamicTypeSize) private var size

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(item.goal)
                .font(compact ? .subheadline.weight(.semibold) : .headline)
                .lineLimit(size.isAccessibilitySize ? 3 : 1)
            if let second {
                Text(second)
                    .font(compact ? .footnote : .subheadline)
                    .foregroundStyle(.secondary)
                    .lineLimit(size.isAccessibilitySize ? 3 : 1)
            }
            Text(meta)
                .font(.caption)
                .foregroundStyle(.secondary)
                .lineLimit(size.isAccessibilitySize ? 2 : 1)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(compact ? 12 : 16)
        .background { BriefBackground(waits: item.waitsOnYou, open: open) }
        .clipShape(.rect(cornerRadius: compact ? 12 : 16))
        .contentShape(.rect(cornerRadius: compact ? 12 : 16))
        .accessibilityElement(children: .combine)
    }

    /// What it wants of you; else where it stands, only as its brief says
    /// (a card's last words would crowd a board).
    private var second: String? {
        if item.waitsOnYou, let a = item.askLine { return a }
        let n = item.session.brief.now.trimmingCharacters(in: .whitespacesAndNewlines)
        return n.isEmpty ? nil : n
    }

    /// "待处理 · 支付 · 4 分钟前".
    private var meta: String {
        var parts: [String] = []
        if item.waitsOnYou { parts.append("待处理") } else if item.state == .working { parts.append("工作中") }
        let g = item.session.group.trimmingCharacters(in: .whitespaces)
        if showsGroup && !g.isEmpty { parts.append(g) }
        let t = ago(item.session.updatedAtMs)
        if !t.isEmpty { parts.append(t) }
        return parts.joined(separator: " · ")
    }
}

/// The home page's line for a board (docs/layout.md §6): "plaza：3 项待处理 ›".
struct BoardEntryRow: View {
    let entry: BoardEntry
    @Environment(Navigator.self) private var nav

    var body: some View {
        Button { nav.open(entry.route) } label: {
            HStack(spacing: 8) {
                Image(systemName: "rectangle.split.3x1").foregroundStyle(.secondary).accessibilityHidden(true)
                Text(entry.line).foregroundStyle(entry.waiting > 0 ? .primary : .secondary)
                Spacer(minLength: 4)
                Image(systemName: "chevron.right").font(.footnote.weight(.semibold)).foregroundStyle(.tertiary)
                    .accessibilityHidden(true)
            }
            .font(.subheadline)
            .frame(minHeight: 32)
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .accessibilityLabel(entry.waiting > 0 ? "\(entry.name) 的看板，\(entry.waiting) 项待处理" : "\(entry.name) 的看板")
        .accessibilityAddTraits(.isButton)
    }
}
