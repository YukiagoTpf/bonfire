import SwiftUI
import UIKit

/// The app's bonfire, as its icon draws it; the flame when the icon is not
/// to be had.
struct BonfireMark: View {
    var size: CGFloat = 28

    static let icon: UIImage? = {
        let icons = Bundle.main.infoDictionary?["CFBundleIcons"] as? [String: Any]
        let primary = icons?["CFBundlePrimaryIcon"] as? [String: Any]
        let files = primary?["CFBundleIconFiles"] as? [String] ?? []
        return files.reversed().lazy.compactMap { UIImage(named: $0) }.first ?? UIImage(named: "AppIcon")
    }()

    var body: some View {
        Group {
            if let icon = Self.icon {
                Image(uiImage: icon).resizable().scaledToFill()
                    .clipShape(.rect(cornerRadius: size * 0.225, style: .continuous))
            } else {
                Image(systemName: "flame.fill")
                    .font(.system(size: size * 0.6))
                    .foregroundStyle(Color.ember.gradient)
            }
        }
        .frame(width: size, height: size)
        .accessibilityHidden(true)
    }
}

/// The Fire Keeper's round avatar (docs/layout.md 12.3): renders the synced
/// `fire_keeper` persona image when set on the hub, otherwise falls back to the
/// app icon clipped to a circle.
struct FireKeeperAvatar: View {
    var size: CGFloat = 28
    var hubId: String? = nil

    @Environment(Personas.self) private var personas: Personas?

    var body: some View {
        let custom = personas?.fireKeeperImage(hubId: hubId)
        Group {
            if let custom {
                Image(uiImage: custom).resizable().scaledToFill()
            } else if let icon = BonfireMark.icon {
                Image(uiImage: icon).resizable().scaledToFill()
            } else {
                ZStack {
                    Circle().fill(Color.ember.opacity(0.18))
                    Image(systemName: "flame.fill")
                        .font(.system(size: size * 0.52))
                        .foregroundStyle(Color.ember.gradient)
                }
            }
        }
        .frame(width: size, height: size)
        .clipShape(.circle)
        .accessibilityHidden(true)
    }
}

/// The Fire Keeper's page (layout H; the user's own agent): its
/// conversation, the width of the screen, without a title of its own: the
/// shell's bar above says whose page this is. A little warmth: the
/// bonfire on top of the conversation and the ember's glow behind it.
struct HFireKeeperPage: View {
    let hubs: Hubs
    /// Turns the strip to the Agents page.
    var onAgents: () -> Void = {}

    @Environment(Navigator.self) private var nav
    @Environment(\.appActions) private var actions
    @State private var startSheet = false

    var body: some View {
        if let (hub, key) = hubs.fireKeeper() {
            SessionView(hubs: hubs, hub: hub, key: key,
                        onOpen: { nav.open(.session(hub: hub.id, key: $0)) },
                        onNewSession: hub.account.role == "owner" ? actions.newSession : nil,
                        lead: AnyView(FireKeeperHero()))
                .background { FireKeeperGlow() }
        } else {
            emptyState
                .background { FireKeeperGlow() }
                .sheet(isPresented: $startSheet) {
                    HFireKeeperStartSheet(hubs: hubs)
                }
                #if DEBUG
                .onAppear {
                    if ProcessInfo.processInfo.environment["BONFIRE_DEMO_FK_SHEET"] == "1" {
                        startSheet = true
                    }
                }
                #endif
        }
    }

    @ViewBuilder
    private var emptyState: some View {
        let hasLedger = hubs.hasLedger
        let isOwner = hubs.canStartFireKeeper
        let places = hubs.fireKeeperPlaces()
        let ended = hubs.endedFireKeeper()

        ContentUnavailableView {
            VStack(spacing: 12) {
                FireKeeperAvatar(size: 56)
                Text(HNames.fireKeeper).font(.title3.weight(.semibold))
            }
        } description: {
            if !hasLedger {
                Text("还没有 \(HNames.fireKeeper)。派活找各项目的 Smith，在 \(HNames.agents) 页。")
            } else if !isOwner {
                Text("还没有 \(HNames.fireKeeper)，需由 owner 设备开启。")
            } else if places.isEmpty {
                Text("需要一台在线且启用了运行时的电脑才能开启 \(HNames.fireKeeper)。")
            } else {
                Text("记想法、存上下文，帮你跨项目协调各处的 Smith。")
            }
        } actions: {
            VStack(spacing: 10) {
                if hasLedger && isOwner && !places.isEmpty {
                    Button { startSheet = true } label: {
                        Text("开一个 \(HNames.fireKeeper)").fixedSize()
                    }
                    .buttonStyle(.borderedProminent)
                    .tint(.ember)
                }
                Button("去 \(HNames.agents)", action: onAgents)
                    .buttonStyle(.glass)
                if hasLedger, let ended {
                    Button {
                        nav.open(.session(hub: ended.hubId, key: ended.session.ref.key))
                    } label: {
                        HStack(spacing: 4) {
                            Text("看上次的对话")
                            Image(systemName: "chevron.right").font(.caption2.weight(.semibold))
                        }
                        .font(.subheadline)
                        .foregroundStyle(.secondary)
                    }
                    .buttonStyle(.plain)
                    .padding(.top, 4)
                }
            }
        }
    }
}

/// On top of the Fire Keeper's conversation, scrolling away with it.
private struct FireKeeperHero: View {
    var body: some View {
        VStack(spacing: 8) {
            FireKeeperAvatar(size: 56)
                .shadow(color: Color.ember.opacity(0.35), radius: 16, y: 4)
            Text(HNames.fireKeeper).font(.title3.weight(.semibold))
            Text("记想法、存上下文，看着各处的火")
                .font(.footnote).foregroundStyle(.secondary)
        }
        .frame(maxWidth: .infinity)
        .padding(.top, 12).padding(.bottom, 8)
        .accessibilityElement(children: .combine)
    }
}

/// The ember's warmth at the top of the page, faint, still: not an
/// animation (ui-guidelines 9.1), only colour.
struct FireKeeperGlow: View {
    @Environment(\.colorScheme) private var scheme

    var body: some View {
        LinearGradient(colors: [Color.ember.opacity(scheme == .dark ? 0.16 : 0.10), .clear],
                       startPoint: .top, endPoint: .init(x: 0.5, y: 0.45))
            .ignoresSafeArea()
            .accessibilityHidden(true)
    }
}

extension Hubs {
    /// The running Fire Keeper session and its hub, if any (docs/layout.md §12.7).
    func fireKeeper() -> (Hub, String)? {
        for h in hubs {
            if let s = h.fleet.sessions.values.first(where: { $0.isFireKeeper && $0.hostStatus != .notRunning }) { return (h, s.ref.key) }
        }
        return nil
    }
}

/// The strip's sidebar (layout H; layout F's drawer): 项目, 电脑 and 管理,
/// each row to its page, pushed over the strip. No counts: a project with
/// something to answer has a red dot.
struct HSidebar: View {
    let hubs: Hubs
    let updates: Updates

    @Environment(Navigator.self) private var nav
    @Environment(\.appActions) private var actions

    var body: some View {
        let allProjects = hubs.projects()
        let projects = Projects.recent(allProjects.filter { $0.isCanonical || !$0.running.isEmpty }, limit: .max)
        List {
            Section {
                HStack(spacing: 12) {
                    BonfireMark(size: 36)
                    VStack(alignment: .leading, spacing: 2) {
                        Text("Bonfire").font(.title3.weight(.semibold))
                        Text(hubLineAll).font(.caption).foregroundStyle(.secondary).lineLimit(1)
                    }
                }
                .listRowBackground(Color.clear)
                .listRowInsets(EdgeInsets(top: 4, leading: 4, bottom: 4, trailing: 4))
                .accessibilityElement(children: .combine)
            }
            if !projects.isEmpty {
                Section {
                    ForEach(projects) { p in
                        // A Leader whose Worker asks counts, as its row on the home shows (askingWorker).
                        // Unreviewed notes / evidence never get a red dot (ui-guidelines 4.3).
                        let asks = p.sessions.filter { s in asksUser(s, children: p.sessions.filter { $0.parentID == s.id }) }.count
                        Button { nav.open(.project(p.name, hubId: p.hubId, projectId: p.projectId)) } label: {
                            HStack(spacing: 10) {
                                ProjectFace(project: p, size: 28)
                                VStack(alignment: .leading, spacing: 1) {
                                    Text(projectTitle(p.name)).foregroundStyle(Color.primary).lineLimit(1)
                                    if p.machines.count > 1 {
                                        Text(p.machines.joined(separator: " · "))
                                            .font(.caption)
                                            .foregroundStyle(.secondary)
                                            .lineLimit(1)
                                    }
                                }
                                Spacer(minLength: 4)
                                if asks > 0 { HAskDot() }
                            }
                            .contentShape(.rect)
                        }
                        .accessibilityLabel("项目 \(projectTitle(p.name))" + (asks > 0 ? "，\(askSpoken(asks))" : ""))
                    }
                } header: { title("项目") }
            }
            ForEach(hubs.hubs) { h in
                let machines = hubs.machines(h, h.fleet)
                if !machines.isEmpty {
                    Section {
                        ForEach(machines, id: \.machineID) { m in
                            let online = m.online && !h.isStale
                            Button { nav.open(.machine(hub: h.id, machine: m.machineID)) } label: {
                                HStack(spacing: 10) {
                                    Image(systemName: "desktopcomputer").foregroundStyle(.secondary).frame(width: 28)
                                    Text(m.name).foregroundStyle(Color.primary).lineLimit(1)
                                    Spacer(minLength: 4)
                                    StateDot(state: online ? .unread : .offline, size: 7).accessibilityHidden(true)
                                    Text(online ? "在线" : "离线").font(.caption).foregroundStyle(.secondary)
                                }
                                .contentShape(.rect)
                            }
                            .accessibilityLabel("电脑 \(m.name)，\(online ? "在线" : "离线")")
                        }
                    } header: { title(hubs.hubs.count > 1 ? "电脑 · \(h.name)" : "电脑") }
                }
            }
            Section {
                if hubs.canManagePlugins {
                    row("插件", "puzzlepiece.extension") { nav.open(.plugins()) }
                }
                if hubs.hubs.contains(where: \.hasBriefs) {
                    row(HNames.agentsRules, "line.3.horizontal.decrease") { nav.open(.homeRules) }
                }
                if let h = hubs.hubs.first(where: \.canInvite) {
                    row("添加电脑", "desktopcomputer.and.arrow.down") { nav.open(.addMachine(hub: h.id)) }
                    row("添加设备", "qrcode") { nav.open(.addDevice(hub: h.id)) }
                }
                row("添加 Firelink", "plus", action: actions.addHub)
                row("通知", "bell", action: actions.notifySettings)
                row("头像", "face.smiling") { nav.open(.avatars) }
                row(updates.offer.map { "App 更新 · 有新版本 \($0.build)" } ?? "App 更新", "arrow.down.circle", action: actions.updates)
            } header: { title("管理") }
        }
        .listStyle(.insetGrouped)
        .contentMargins(.top, 0, for: .scrollContent)
        .scrollContentBackground(.hidden)
        .background(Color(uiColor: .systemGroupedBackground))
    }

    private var hubLineAll: String {
        let online = hubs.hubs.filter { $0.status.isOnline || $0.demo }.count
        return hubs.hubs.count == 1 ? (hubs.hubs.first.map { online > 0 ? "已连上 \($0.name)" : "没连上 \($0.name)" } ?? "")
            : "\(online)/\(hubs.hubs.count) 个 Firelink 已连上"
    }

    private func row(_ text: String, _ symbol: String, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            HStack(spacing: 10) {
                Image(systemName: symbol).foregroundStyle(.secondary).frame(width: 28)
                Text(text).foregroundStyle(Color.primary).lineLimit(1)
                Spacer(minLength: 0)
            }
            .contentShape(.rect)
        }
    }

    private func title(_ text: String) -> some View {
        Text(text).font(.footnote).foregroundStyle(.secondary).textCase(nil)
    }
}
