import SwiftUI

/// Layout H's home on a phone (docs/layout.md 12.3): every Smith with its
/// 「派活」, then the running Leaders by project in two lines, then the
/// sessions on their own that ask or have news and a row to the rest. No
/// 「等你」 sections or counts: what asks has a red dot on its own row and
/// opens right there.
struct HHomePage: View {
    let hubs: Hubs
    var spaceId: String? = nil
    var memory: SpaceViewMemory? = nil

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
    /// The rows as they were when a line on one (a reply, a 「派活」) got
    /// focus, ids only: while it is typed in they keep their places; the
    /// sessions are the live ones (7.10, SteadyRows).
    @State private var steady: SteadyRows?
    /// The page's one line of feedback, at the bottom (ui-guidelines 5.10).
    @State private var board = NoticeBoard()
    /// The session whose end, or the Leader whose team's, waits for a yes (6.1).
    @State private var ending: HubSession?
    @State private var scrollPosition = ScrollPosition(y: 0)

    private var activeSpaceId: String? { spaceId ?? hubs.activeHub?.id }

    var body: some View {
        let listed = hubs.listed(hubId: activeSpaceId, hold.fleet)
        let home = HHome(listed, keep: asks.holding, includeStale: true)
        let live = SteadyRows.live(listed, includeStale: true)
        let kept = asks.typing != nil ? steady : nil
        let smiths = SteadyRows.rows(HHome.stable(home.sections.keepers, seen: smithSeen.places), kept: kept?.smiths, live: live)
        let groups = kept.map { $0.groups(HHome.stable(home.sections.leaders, seen: seen.places), live: live) }
            ?? HHome.stable(home.sections.leaders, seen: seen.places)
        let solo = SteadyRows.rows(HHome.stable(home.solo, seen: soloSeen.places), kept: kept?.solo, live: live)
        List {
            if let hub = hubs.hub(activeSpaceId ?? ""), !hub.visiblePairRequests.isEmpty {
                Section {
                    ForEach(hub.visiblePairRequests, id: \.requestID) { req in
                        PairRequestCard(hub: hub, request: req) {
                            actions.openPairApproval(.hubRequest(hubId: hub.id, requestId: req.requestID, prefetched: req))
                        }
                    }
                } header: {
                    header("登录请求")
                }
            }
            if let hub = hubs.hub(activeSpaceId ?? ""),
               HubPluginApprovalStore.noticeText(hub.pluginApprovals.items) != nil {
                Section {
                    HubPluginApprovalNoticeButton(hub: hub) {
                        nav.open(.plugins(hubId: hub.id))
                    }
                }
            }
            if !smiths.isEmpty {
                Section {
                    ForEach(smiths) { k in
                        HSmithRow(hubs: hubs, item: k, team: home.sections.team(k), card: card(k),
                                  place: home.sections.saysPlace(k) ? hubs.placeName(k) : nil,
                                  onOpen: { open(k) })
                            .contextMenu { smithMenu(k) }
                    }
                } header: {
                    header("Smith")
                }
            }
            ForEach(Array(groups.enumerated()), id: \.element.id) { i, g in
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
                    projectHeader(g, trailing: i == 0 ? "在跑的 Leader" : nil)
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
        .scrollPosition($scrollPosition)
        .onScrollGeometryChange(for: CGFloat.self) { $0.contentOffset.y } action: { _, y in
            if let sid = activeSpaceId { memory?.setAgentsScrollOffset(y, for: sid) }
        }
        .onChange(of: activeSpaceId, initial: true) { _, sid in
            // Reset per-space stable ordering and restore this space's saved scroll offset.
            seen = RowOrder()
            soloSeen = RowOrder()
            smithSeen = RowOrder()
            steady = nil
            unfolded = []
            if let sid, let saved = memory?.agentsScrollOffset(for: sid) {
                scrollPosition.scrollTo(y: saved)
            }
        }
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
            steady = on ? SteadyRows(smiths: smiths, groups: groups, solo: solo) : nil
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
        Button("打开项目", systemImage: "folder") {
            nav.open(.project(k.project, at: KeeperPlace(k), hubId: k.projectId.isEmpty ? nil : k.hubId, projectId: k.projectId.isEmpty ? nil : k.projectId))
        }
    }

    /// Tappable project group header on Agents page (docs/layout.md §12.7).
    private func projectHeader(_ g: LeaderGroup, trailing: String? = nil) -> some View {
        let sample = g.leaders.first
        let pid = sample?.projectId.isEmpty == false ? sample?.projectId : nil
        let hid = pid != nil ? sample?.hubId : nil
        return HStack(spacing: 6) {
            Button {
                nav.open(.project(g.project, hubId: hid, projectId: pid))
            } label: {
                HStack(spacing: 4) {
                    Text(projectTitle(g.project))
                    Image(systemName: "chevron.right")
                        .font(.caption2.weight(.semibold))
                        .foregroundStyle(.tertiary)
                }
                .contentShape(.rect)
            }
            .buttonStyle(.plain)
            .accessibilityLabel("打开项目 \(projectTitle(g.project))")
            Spacer(minLength: 0)
            if let trailing { Text(trailing) }
        }
        .font(.footnote)
        .foregroundStyle(.secondary)
        .textCase(nil)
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
