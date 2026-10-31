import SwiftUI

/// Opens a session: hub id, "machine/env/session".
typealias OpenSession = (String, String) -> Void

/// Row geometry: the text column starts after the dot.
private let rowPad: CGFloat = 16
private let dotColumn: CGFloat = 10
private let textStart = rowPad + dotColumn + 12

/// The home page: what needs you across all hubs, then every session by
/// machine, in state order. `selected` ("hubId|key") marks the session open
/// beside the list.
struct HomeView: View {
    let hubs: Hubs
    let onOpen: OpenSession
    let onAddHub: () -> Void
    var onNewSession: (() -> Void)?
    var onNotifySettings: (() -> Void)?
    var selected: String?

    @State private var now = nowMs()
    /// Machines whose ended sessions are unfolded.
    @State private var showEnded: Set<String> = []
    @State private var nearTop = true

    private var cards: [(Hub, Interaction)] {
        hubs.hubs.flatMap { h in h.fleet.pending.map { (h, $0) } }
    }

    /// What moves when the list changes, for its animations.
    private var shape: [String] {
        cards.map { $0.1.id } + hubs.hubs.flatMap { h in h.fleet.sortedSessions.map { "\($0.ref.key)\($0.state.rawValue)\($0.hostStatus.rawValue)" } }
            + showEnded.sorted() + hubs.hubs.map { "\($0.status)" }
    }

    var body: some View {
        ScrollViewReader { proxy in
            ScrollView {
                LazyVStack(alignment: .leading, spacing: 0) {
                    HomeHeader(hubs: hubs, onAddHub: onAddHub, onNewSession: onNewSession, onNotifySettings: onNotifySettings)
                        .id("top")
                    ForEach(hubs.hubs) { h in
                        if let msg = banner(h) { Banner(text: msg).transition(.opacity) }
                    }
                    needsYou
                    ForEach(hubs.hubs) { h in
                        ForEach(machines(h), id: \.machineID) { m in
                            machineSection(h, m)
                        }
                    }
                    if hubs.hubs.allSatisfy({ $0.fleet.machines.isEmpty }) {
                        Text("还没有机器。在电脑上运行 bonfire kindle 把它加进来。")
                            .font(.secondary).foregroundStyle(Palette.textSecondary)
                            .padding(.vertical, Space.xxl)
                    }
                }
                .padding(.horizontal, Space.xl)
                .padding(.bottom, Space.xxxl)
                .frame(maxWidth: 720)
                .frame(maxWidth: .infinity)
                .animation(Motion.smooth, value: shape)
            }
            .onScrollGeometryChange(for: Bool.self) { $0.contentOffset.y < 240 } action: { nearTop = $1 }
            // A new card goes on top; scrolled down a little, it would be missed.
            .onChange(of: cards.count) { old, new in
                if new > old && nearTop { withAnimation(Motion.smooth) { proxy.scrollTo("top", anchor: .top) } }
            }
        }
        .background(Palette.page)
        .task {
            while !Task.isCancelled {
                try? await Task.sleep(for: .seconds(15))
                now = nowMs()
            }
        }
    }

    @ViewBuilder private var needsYou: some View {
        let cards = cards
        if !cards.isEmpty {
            SectionHeader(text: "需要你处理") { CountBadge(n: cards.count, color: StateTone.needsYou.dot) }
            ForEach(cards, id: \.1.id) { h, ix in
                let s = h.fleet.sessions[ix.session.key]
                NeedsYouCard(
                    ix: ix,
                    agent: s?.agent ?? "",
                    sessionTitle: s?.displayTitle ?? ix.session.sessionID,
                    place: h.fleet.machines[ix.session.machineID]?.name ?? "",
                    onAnswer: { await answerCard(hubs, hub: h.id, interaction: ix.id, $0) },
                    onOpen: { onOpen(h.id, ix.session.key) }
                )
                .padding(.bottom, Space.m + Space.xxs)
                .transition(.asymmetric(insertion: .opacity.combined(with: .move(edge: .top)), removal: .opacity.combined(with: .scale(scale: 0.96))))
            }
        }
    }

    private func machines(_ h: Hub) -> [Bonfire_V1_Machine] {
        h.fleet.machines.values.sorted { a, b in a.online != b.online ? a.online : a.name < b.name }
    }

    @ViewBuilder private func machineSection(_ h: Hub, _ m: Bonfire_V1_Machine) -> some View {
        let sessions = h.fleet.sortedSessions.filter { $0.ref.machineID == m.machineID }
        // Ended sessions pile up; they wait folded at the bottom.
        let running = sessions.filter { $0.hostStatus != .notRunning }
        let ended = sessions.filter { $0.hostStatus == .notRunning }
        let fold = "\(h.id)-\(m.machineID)"
        let unfolded = showEnded.contains(fold)
        let rows = running + (unfolded ? ended : [])
        let envs = h.fleet.envs.values.filter { $0.machineID == m.machineID }.sorted { $0.envID < $1.envID }

        MachineHeader(machine: m, envs: envs, running: running, hubName: hubs.hubs.count > 1 ? h.name : "")
        VStack(spacing: 0) {
            if rows.isEmpty && ended.isEmpty {
                Text("没有会话").font(.caption).foregroundStyle(Palette.textTertiary)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(.horizontal, rowPad).padding(.vertical, 14)
            }
            ForEach(Array(rows.enumerated()), id: \.element.ref.key) { i, s in
                SessionRow(session: s, now: now, first: i == 0, selected: selected == "\(h.id)|\(s.ref.key)") {
                    onOpen(h.id, s.ref.key)
                }
                .transition(.opacity)
            }
            if !ended.isEmpty {
                EndedRow(count: ended.count, open: unfolded, first: rows.isEmpty) {
                    if unfolded { showEnded.remove(fold) } else { showEnded.insert(fold) }
                }
            }
        }
        .background(Palette.card, in: .rect(cornerRadius: Radius.card))
        .clipShape(.rect(cornerRadius: Radius.card))
    }

    /// Why a hub is not live, once that has lasted 5 s (docs/protocol.md §3.2).
    private func banner(_ h: Hub) -> String? {
        switch h.status {
        case .offline(let since, _):
            // Read with `now`, so the banner comes on the next tick at the latest.
            return Date().timeIntervalSince(since) > 5 && now > 0 ? "\(h.name) 连不上，显示的是缓存的内容" : nil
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

/// The title, how many computers answer, and the page's actions.
private struct HomeHeader: View {
    let hubs: Hubs
    let onAddHub: () -> Void
    let onNewSession: (() -> Void)?
    let onNotifySettings: (() -> Void)?

    var body: some View {
        let machines = hubs.hubs.flatMap { $0.fleet.machines.values }
        let online = machines.filter(\.online).count
        let connected = hubs.hubs.contains { $0.status.isOnline }
        HStack(spacing: Space.m) {
            VStack(alignment: .leading, spacing: 2) {
                Text("Bonfire").font(.display).foregroundStyle(Palette.text)
                Text(!connected && !hubs.hubs.isEmpty ? "正在连接…" : machines.isEmpty ? "还没有电脑" : "\(online)/\(machines.count) 台电脑在线")
                    .font(.caption).foregroundStyle(Palette.textSecondary)
                    .contentTransition(.numericText())
                    .animation(Motion.snappy, value: online)
            }
            .padding(.leading, Space.xs)
            Spacer()
            if let onNewSession {
                RoundIcon(systemName: "plus", label: "新建会话", action: onNewSession)
            }
            Menu {
                if let onNotifySettings {
                    Button("通知", systemImage: "bell", action: onNotifySettings)
                }
                Button("添加 hub", systemImage: "plus", action: onAddHub)
                ForEach(hubs.hubs) { h in
                    Button("移除 \(h.name)", systemImage: "minus.circle", role: .destructive) { hubs.remove(h.id) }
                }
            } label: {
                Image(systemName: "ellipsis")
                    .font(.system(size: 16, weight: .semibold))
                    .foregroundStyle(Palette.text)
                    .frame(width: 40, height: 40)
                    .background(Palette.card, in: .circle)
            }
            .accessibilityLabel("菜单")
        }
        .padding(.top, Space.l)
        .padding(.bottom, Space.xs)
    }
}

private struct Banner: View {
    let text: String

    var body: some View {
        Text(text).font(.caption).foregroundStyle(StateTone.working.text)
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(.horizontal, Space.l).padding(.vertical, Space.m + Space.xxs)
            .background(StateTone.working.dot.opacity(0.14), in: .rect(cornerRadius: 12))
            .padding(.top, Space.m)
    }
}

/// A machine above its card: name, how it is, and what its sessions are doing.
private struct MachineHeader: View {
    let machine: Bonfire_V1_Machine
    let envs: [Bonfire_V1_Env]
    let running: [SessionSummary]
    let hubName: String

    var body: some View {
        HStack(spacing: Space.m) {
            Image(systemName: "desktopcomputer").font(.system(size: 14, weight: .semibold))
                .foregroundStyle(machine.online ? Palette.text : Palette.textTertiary)
            Text(machine.name).font(.system(size: 15, weight: .semibold))
                .foregroundStyle(machine.online ? Palette.text : Palette.textSecondary).lineLimit(1)
            if !hubName.isEmpty { Tag(hubName) }
            if !machine.online {
                Tag("离线")
            } else {
                ForEach(envs, id: \.envID) { e in envTag(e) }
            }
            Spacer(minLength: 0)
            // How many need you, work, wait unread: a dot and a number each.
            ForEach([SessionState.needsYou, .working, .unread], id: \.self) { st in
                let n = running.filter { $0.state == st }.count
                if n > 0 {
                    HStack(spacing: Space.xs) {
                        Circle().fill(StateTone.of(st).dot).frame(width: 7, height: 7)
                        Text("\(n)").font(.label).foregroundStyle(Palette.textSecondary)
                            .contentTransition(.numericText(value: Double(n)))
                    }
                }
            }
        }
        .padding(.horizontal, Space.xs)
        .padding(.top, Space.xxl)
        .padding(.bottom, Space.m)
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

/// A session in its machine's card: the dot, the title, where it runs and its
/// last words. Only "needs you" is spelled out; the dot says the rest, and
/// unread makes the title bold.
struct SessionRow: View {
    let session: SessionSummary
    let now: Int64
    let first: Bool
    var selected = false
    let action: () -> Void

    var body: some View {
        let s = session
        let loud = s.state == .unread || s.state == .needsYou
        Button(action: action) {
            VStack(spacing: 0) {
                if !first { Hairline(leading: textStart) }
                HStack(alignment: .top, spacing: 12) {
                    StateDot(state: s.state, size: 9).frame(width: dotColumn, height: 20)
                    VStack(alignment: .leading, spacing: 2) {
                        HStack(spacing: Space.m) {
                            Text(s.displayTitle).font(.system(size: 16, weight: loud ? .bold : .medium))
                                .foregroundStyle(s.state == .offline ? Palette.textSecondary : Palette.text).lineLimit(1)
                            Spacer(minLength: 0)
                            Text(ago(s.updatedAtMs, now: now)).font(.label).foregroundStyle(Palette.textTertiary)
                        }
                        HStack(spacing: Space.s) {
                            if s.state == .needsYou {
                                Text("需要你" + (s.pendingInteractions > 1 ? " \(s.pendingInteractions)" : ""))
                                    .font(.system(size: 12, weight: .semibold)).foregroundStyle(StateTone.needsYou.text)
                            }
                            Text([agentLabel(s.agent), s.workspaceName].filter { !$0.isEmpty }.joined(separator: " · "))
                                .font(.label).foregroundStyle(Palette.textSecondary).lineLimit(1)
                        }
                        let last = s.lastText.trimmingCharacters(in: .whitespacesAndNewlines)
                        if !last.isEmpty {
                            Text(last).font(.caption).foregroundStyle(Palette.textSecondary).lineLimit(2)
                                .multilineTextAlignment(.leading)
                        }
                    }
                }
                .padding(.horizontal, rowPad)
                .padding(.vertical, 12)
            }
            .background(selected ? Palette.pressed : Palette.card)
            .contentShape(.rect)
        }
        .buttonStyle(RowStyle())
    }
}

/// A row darkens while pressed.
struct RowStyle: ButtonStyle {
    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .overlay(Palette.pressed.opacity(configuration.isPressed ? 0.6 : 0).allowsHitTesting(false))
    }
}

/// The fold at the bottom of a card for sessions that no longer run.
private struct EndedRow: View {
    let count: Int
    let open: Bool
    let first: Bool
    let action: () -> Void

    var body: some View {
        Button(action: action) {
            VStack(spacing: 0) {
                if !first { Hairline(leading: textStart) }
                HStack(spacing: Space.m) {
                    Image(systemName: "chevron.right").font(.system(size: 12, weight: .semibold))
                        .foregroundStyle(Palette.textTertiary)
                        .rotationEffect(.degrees(open ? 90 : 0))
                        .frame(width: dotColumn + 4)
                    Text(open ? "收起未运行的会话" : "还有 \(count) 个未运行").font(.caption).foregroundStyle(Palette.textSecondary)
                    Spacer()
                }
                .padding(.horizontal, rowPad - 2)
                .frame(height: 44)
            }
            .background(Palette.card)
            .contentShape(.rect)
        }
        .buttonStyle(RowStyle())
        .animation(Motion.snappy, value: open)
    }
}
