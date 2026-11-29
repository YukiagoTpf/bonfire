import SwiftUI

/// Layout H's home on a phone (docs/layout.md 12.3): every Smith with its
/// 「派活」, then the running Leaders by project in two lines, then the
/// sessions on their own that ask or have news and a row to the rest. No
/// 「等你」 sections or counts: what asks has a red dot on its own row and
/// opens right there.
struct HHomePage: View {
    let hubs: Hubs

    @Environment(Navigator.self) private var nav
    @Environment(\.appActions) private var actions
    @Environment(HAsks.self) private var asks
    @State private var hold = FleetHold()
    @State private var unfolded: Set<String> = []
    /// Where each Leader first came, so rows stay put (ui-guidelines 7.10).
    @State private var seen = RowOrder()
    /// The same for the rows on their own, and the Smiths: one starting
    /// or stopping to ask does not jump to the top.
    @State private var soloSeen = RowOrder()
    @State private var smithSeen = RowOrder()
    /// The page as it was when a line on a row (a reply, a 「派活」) got
    /// focus: while it is typed in, rows neither come, go nor move under
    /// it; the page catches up when typing ends (7.10).
    @State private var frozen: HHome?
    /// The page's one line of feedback, at the bottom (ui-guidelines 5.10).
    @State private var board = NoticeBoard()
    /// The session whose end, or the Leader whose team's, waits for a yes (6.1).
    @State private var ending: HubSession?

    var body: some View {
        let live = HHome(hubs.listed(hold.fleet), keep: asks.holding)
        let home = asks.typing != nil ? frozen ?? live : live
        let solo = HHome.stable(home.solo, seen: soloSeen.places)
        List {
            if !home.sections.keepers.isEmpty {
                Section {
                    ForEach(HHome.stable(home.sections.keepers, seen: smithSeen.places)) { k in
                        HSmithRow(hubs: hubs, item: k, team: home.sections.team(k), card: card(k),
                                  place: home.sections.saysPlace(k) ? hubs.placeName(k) : nil,
                                  onOpen: { open(k) })
                            .contextMenu { smithMenu(k) }
                    }
                } header: {
                    header("Smith")
                }
            }
            ForEach(Array(HHome.stable(home.sections.leaders, seen: seen.places).enumerated()), id: \.element.id) { i, g in
                Section {
                    let all = unfolded.contains(g.id)
                    let shown = HHome.shown(g, unfolded: all, children: home.sections.children)
                    ForEach(shown) { l in
                        HLeaderRow(hubs: hubs, item: l, team: home.sections.team(l), card: card(l),
                                   children: home.sections.children[l.id] ?? [], onOpen: { open(l) })
                            .sessionActions(l, hubs: hubs, board: board, onEnd: { ending = $0 })
                    }
                    if shown.count < g.leaders.count {
                        Button {
                            withAnimation(.smooth) { _ = unfolded.insert(g.id) }
                        } label: {
                            HStack {
                                Text("还有 \(g.leaders.count - shown.count) 个")
                                Spacer()
                                Image(systemName: "chevron.down").font(.footnote.weight(.semibold)).foregroundStyle(.tertiary)
                            }
                            .font(.subheadline).foregroundStyle(.secondary)
                            .frame(minHeight: 32)
                            .contentShape(.rect)
                        }
                        .buttonStyle(.plain)
                        .accessibilityLabel("\(projectTitle(g.project)) 还有 \(g.leaders.count - shown.count) 个 Leader")
                    }
                } header: {
                    header(projectTitle(g.project), trailing: i == 0 ? "在跑的 Leader" : nil)
                }
            }
            if home.soloCount > 0 {
                Section {
                    ForEach(solo) { s in
                        HSoloRow(hubs: hubs, item: s, card: card(s), onOpen: { open(s) })
                            .sessionActions(s, hubs: hubs, board: board, onEnd: { ending = $0 })
                    }
                    // All of them, those asking above too: it says 独行 itself,
                    // so the group has no title (0.4).
                    NavigationLink(value: Route.solo) {
                        Text("独行 · \(home.soloCount) 个会话")
                            .font(.subheadline).foregroundStyle(.secondary)
                            .frame(minHeight: 32)
                    }
                }
            }
            if home.isEmpty {
                Section {
                    ContentUnavailableView {
                        Label("还没有会话", systemImage: "flame")
                    } description: {
                        Text("派活给一个 Smith，它会拆成任务、开会话。")
                    } actions: {
                        Button { actions.askKeeper(KeeperAsk()) } label: { Text("派活").fixedSize() }
                            .buttonStyle(.glassProminent).tint(.ember)
                    }
                }
                .listRowBackground(Color.clear)
            }
        }
        .listStyle(.insetGrouped)
        .listSectionSpacing(16)
        .contentMargins(.top, 4, for: .scrollContent)
        .animation(.smooth, value: home.sections.shape)
        .animation(.smooth, value: home.asking)
        .holdsFleets(hold, hubs)
        .onChange(of: home.sections.leaders.flatMap { $0.leaders.map(\.id) }, initial: true) { _, ids in
            seen.update(ids)
        }
        .onChange(of: home.solo.map(\.id), initial: true) { _, ids in
            soloSeen.update(ids)
        }
        .onChange(of: home.sections.keepers.map(\.id), initial: true) { _, ids in
            smithSeen.update(ids)
        }
        .onChange(of: asks.typing != nil) { _, on in
            frozen = on ? HHome(hubs.listed(hold.fleet), keep: asks.holding) : nil
        }
        .refreshable { await hubs.refresh() }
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
        .animation(.snappy, value: board.shape)
        .environment(board)
        .endConfirmation($ending, hubs: hubs, board: board)
    }

    private func open(_ s: HubSession) {
        nav.open(.session(hub: s.hubId, key: s.session.ref.key))
    }

    private func card(_ s: HubSession) -> Interaction? {
        hubs.hub(s.hubId).flatMap { hold.fleet($0).userCard(s.session) }
    }

    @ViewBuilder private func smithMenu(_ k: HubSession) -> some View {
        Button("打开对话", systemImage: "bubble.left.and.text.bubble.right") { open(k) }
        if let hub = hubs.hub(k.hubId), hub.canRename {
            Button("改名字", systemImage: "character.cursor.ibeam") { actions.rename(k.hubId, k.session.ref.key) }
        }
        Button("打开项目", systemImage: "folder") { nav.open(.project(k.project)) }
    }

    /// A group's title, 13 points and quiet (layout.md §11.2).
    private func header(_ title: String, trailing: String? = nil) -> some View {
        HStack(spacing: 6) {
            Text(title)
            Spacer(minLength: 0)
            if let trailing { Text(trailing) }
        }
        .font(.footnote)
        .foregroundStyle(.secondary)
        .textCase(nil)
        .accessibilityElement(children: .combine)
        .accessibilityAddTraits(.isHeader)
    }
}
