import SwiftUI

/// The Now tab (docs/layout.md §3.1), where the app opens: only what is
/// going on, from every machine and hub in reach, in no grouping by either.
/// What needs you with its quick answers, what works, what finished unseen,
/// what waits for a wakeup; below, the ones seen lately, by machine.
struct NowView: View {
    let hubs: Hubs
    let updates: Updates

    @Environment(Navigator.self) private var nav
    @Environment(\.appActions) private var actions
    @State private var hold = FleetHold()

    /// Cards of hubs in reach, oldest first: the others' cannot be answered.
    private var cards: [(hub: Hub, ix: Interaction)] {
        hubs.hubs.filter { !$0.isStale }.flatMap { h in
            hold.fleet(h).pending.filter { hubs.shows(h, machineID: $0.session.machineID) }.map { (h, $0) }
        }
    }

    var body: some View {
        let listed = hubs.listed(hold.fleet)
        let now = NowSections(listed)
        let cards = cards
        // Needing you with no card to answer here (a dialog the screen did
        // not give away): a row.
        let uncarded = now.needsYou.filter { s in !cards.contains { $0.hub.id == s.hubId && $0.ix.session.key == s.session.ref.key } }
        List {
            notices
            if hubs.hubs.allSatisfy({ $0.fleet.machines.isEmpty }) {
                Section { NoMachinesRow(hubs: hubs) }
            }
            if !cards.isEmpty || !uncarded.isEmpty {
                Section {
                    ForEach(Array(cards.enumerated()), id: \.element.ix.id) { i, c in card(c.hub, c.ix, listed, lead: i == 0) }
                    ForEach(uncarded) { SessionItem(hubs: hubs, item: $0) }
                } header: {
                    header("需要你", count: now.needsYou.count, badge: true)
                }
            }
            if !now.working.isEmpty {
                Section { ForEach(now.working) { SessionItem(hubs: hubs, item: $0) } } header: { header("工作中", count: now.working.count) }
            }
            if !now.unread.isEmpty {
                Section { ForEach(now.unread) { SessionItem(hubs: hubs, item: $0) } } header: { header("完成未看", count: now.unread.count) }
            }
            if !now.waiting.isEmpty {
                Section { ForEach(now.waiting) { SessionItem(hubs: hubs, item: $0, quiet: true) } } header: { header("待唤醒", count: now.waiting.count) }
            }
            if now.isEmpty && cards.isEmpty && hubs.hubs.contains(where: { !$0.fleet.machines.isEmpty }) { quiet }
            ForEach(now.recent) { g in
                Section {
                    // The group's title names the machine (docs/ui-guidelines.md 0.4).
                    ForEach(g.sessions) { SessionItem(hubs: hubs, item: $0, showMachine: false) }
                } header: {
                    VStack(alignment: .leading, spacing: 10) {
                        if g.id == now.recent.first?.id { header("最近").foregroundStyle(Color.primary) }
                        Label(g.machine, systemImage: "desktopcomputer")
                            .font(.footnote).foregroundStyle(.secondary).textCase(nil)
                    }
                }
            }
            let recent = Set(now.recent.flatMap { $0.sessions.map(\.id) })
            if !(now.isEmpty && cards.isEmpty), listed.contains(where: { !inNow($0) && !recent.contains($0.id) }) {
                Section {
                    Button { actions.select(.projects) } label: {
                        HStack {
                            Text("其余的会话按项目放在「项目」里")
                            Spacer()
                            Image(systemName: "chevron.right").font(.footnote.weight(.semibold)).foregroundStyle(.tertiary)
                        }
                        .font(.subheadline).foregroundStyle(.secondary)
                    }
                }
            }
        }
        .listStyle(.insetGrouped)
        .holdsFleets(hold, hubs)
        .animation(.smooth, value: shape(now, cards))
        .navigationTitle("现在")
        .navigationSubtitle(subtitle(now))
        .refreshable { await hubs.refresh() }
        .toolbar {
            if let new = actions.newSession {
                ToolbarItem(placement: .topBarTrailing) {
                    Button("新建会话", systemImage: "plus") { new(NewSessionSeed()) }
                }
            }
        }
    }

    private func inNow(_ s: HubSession) -> Bool {
        s.running && !s.stale && (s.state == .needsYou || s.state == .working || s.state == .unread || s.waiting)
    }

    /// What moves when the list changes, for its animations.
    private func shape(_ now: NowSections, _ cards: [(hub: Hub, ix: Interaction)]) -> [String] {
        cards.map(\.ix.id) + ([now.needsYou, now.working, now.unread, now.waiting] + now.recent.map(\.sessions)).flatMap { $0.map(\.id) + ["|"] }
            + hubs.hubs.map { "\($0.status.isOnline)\($0.isStale)" }
    }

    /// "1 个需要你 · 2 个工作中 · 1 个完成未看"; while no hub answers, that.
    private func subtitle(_ now: NowSections) -> String {
        if !hubs.hubs.contains(where: { $0.status.isOnline }) {
            return hubs.hubs.allSatisfy(\.isStale) ? "连不上 Firelink" : "正在连接…"
        }
        return now.summary
    }

    // MARK: - Notices

    /// A newer app; a hub that turned this device away; a hub out of reach,
    /// whose sessions are not counted (docs/layout.md §3.1).
    @ViewBuilder private var notices: some View {
        if let o = updates.offer, o.build != updates.dismissed {
            Section {
                Button(action: actions.updates) {
                    Label("有新版本 \(o.version)（\(o.build)）", systemImage: "arrow.down.circle")
                }
                .swipeActions {
                    Button("不再提示", systemImage: "xmark") { updates.dismissed = o.build }
                }
            }
        }
        // A notice line, not an amber row (docs/ui-guidelines.md 4.6, 5.10):
        // a tap goes to what fixes it.
        ForEach(hubs.hubs) { h in
            if let r = rejection(h) {
                Section {
                    Button(action: r.fix) {
                        NoticeLine(kind: .warning, text: r.text, goes: true).font(.subheadline)
                    }
                    .foregroundStyle(.primary)
                    .accessibilityHint(r.hint)
                }
            }
        }
        let away = hubs.hubs.filter { if case .offline = $0.status { true } else { false } }
        if !away.isEmpty {
            Section {
                ForEach(away) { h in
                    Button { actions.select(.machines) } label: {
                        HStack(spacing: 8) {
                            Image(systemName: "icloud.slash")
                            Text(awayLine(h))
                            Spacer(minLength: 4)
                            Image(systemName: "chevron.right").font(.footnote.weight(.semibold)).foregroundStyle(.tertiary)
                        }
                        .font(.subheadline).foregroundStyle(.secondary)
                    }
                }
            }
        }
    }

    /// "work 连不上，那边 2 台电脑的会话没算进来".
    private func awayLine(_ h: Hub) -> String {
        let n = hubs.machines(h, h.fleet).count
        return n > 0 ? "\(h.name) 连不上，那边 \(n) 台电脑的会话没算进来" : "\(h.name) 连不上"
    }

    /// What needs doing about a hub that turned this device away, and the
    /// way to do it: pair again, or update the app (docs/ui-guidelines.md 5.4).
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

    // MARK: - Parts

    /// A card with its quick answers; a tap beside them opens the session.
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
        .contentShape(.rect)
        .onTapGesture { nav.open(route) }
        .openHighlight(nav.wide && nav.detail == route)
    }

    /// A section's title and count; the needs-you count as white on red,
    /// a red dark enough for white (docs/ui-guidelines.md 4.4).
    private func header(_ title: String, count: Int? = nil, badge: Bool = false) -> some View {
        HStack(spacing: 6) {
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
        .font(.subheadline.weight(.semibold)).foregroundStyle(Color.primary).textCase(nil)
    }

    /// Nothing going on: start something, or look through the projects.
    private var quiet: some View {
        Section {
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
            .listRowBackground(Color.clear)
        }
    }
}
