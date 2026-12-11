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
                    .resizable()
                    .scaledToFit()
                    .frame(width: size * 0.6, height: size * 0.6)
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
    var strict: Bool = false

    @Environment(Personas.self) private var personas: Personas?

    var body: some View {
        let custom = personas?.fireKeeperImage(hubId: hubId, strict: strict)
        Group {
            if let custom {
                Image(uiImage: custom).resizable().scaledToFill()
            } else if let icon = BonfireMark.icon {
                Image(uiImage: icon).resizable().scaledToFill()
            } else {
                ZStack {
                    Circle().fill(Color.ember.opacity(0.18))
                    Image(systemName: "flame.fill")
                        .resizable()
                        .scaledToFit()
                        .frame(width: size * 0.52, height: size * 0.52)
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
    var spaceId: String? = nil

    @Environment(Navigator.self) private var nav
    @Environment(\.appActions) private var actions
    @State private var startSheet = false
    @State private var swapSheet: FireKeeperSwapTarget?

    private var activeSpaceId: String? { spaceId ?? hubs.activeHub?.id }
    private var activeHub: Hub? { hubs.hub(activeSpaceId ?? "") }
    private var swapBlocked: Bool {
        activeHub?.fireKeeperSwapPending != nil || activeHub?.fireKeeperSwap?.blocksNewFireKeeper == true
    }

    var body: some View {
        Group {
            if let (hub, key) = hubs.fireKeeper(in: activeSpaceId), let current = hub.fleet.sessions[key] {
                SessionView(hubs: hubs, hub: hub, key: key,
                            onOpen: { nav.open(.session(hub: hub.id, key: $0)) },
                            onNewSession: hub.account.role == "owner" ? actions.newSession : nil,
                            lead: AnyView(fireKeeperLead(hub, current: current)))
                    // Distinct view identity per (hub, key) so switching spaces never mixes drafts or scroll state.
                    .id("\(hub.id)|\(key)")
                    .background { FireKeeperGlow() }
                    .safeAreaInset(edge: .top, spacing: 0) {
                        VStack(spacing: 6) {
                            PairRequestNoticeButton(hub: hub) { req in
                                actions.openPairApproval(.hubRequest(hubId: hub.id, requestId: req.requestID, prefetched: req))
                            }
                            HubPluginApprovalNoticeButton(hub: hub) {
                                nav.open(.plugins(hubId: hub.id))
                            }
                            swapNotice(hub)
                        }
                        .padding(.horizontal, 16)
                        .padding(.vertical, 8)
                    }
            } else {
                emptyState
                    .background { FireKeeperGlow() }
                    .sheet(isPresented: $startSheet) {
                        HFireKeeperStartSheet(hubs: hubs, spaceId: activeSpaceId)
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
        .sheet(item: $swapSheet) { target in
            HFireKeeperStartSheet(hubs: hubs, spaceId: target.hubId, previous: target.previous)
        }
        .onChange(of: activeSpaceId) { _, _ in swapSheet = nil }
        #if DEBUG
        .onAppear {
            if ProcessInfo.processInfo.environment["BONFIRE_DEMO_FK_SWAP"] == "sheet",
               let (hub, key) = hubs.fireKeeper(in: activeSpaceId), let previous = hub.fleet.sessions[key] {
                swapSheet = FireKeeperSwapTarget(hubId: hub.id, previous: previous)
            }
        }
        #endif
    }

    private struct FireKeeperSwapTarget: Identifiable {
        let hubId: String
        let previous: SessionSummary
        var id: String { "\(hubId)|\(previous.ref.key)" }
    }

    private func fireKeeperLead(_ hub: Hub, current: SessionSummary) -> some View {
        let canSwap = hub.canSwapFireKeeper && hubs.fireKeeperPlaces(in: hub.id).contains {
            $0.hasSwapCap && $0.machineId == current.ref.machineID && $0.envId == current.ref.envID
        }
        let replaced = current.hasFireKeeperReplaces ? hub.fleet.sessions[current.fireKeeperReplaces.key] : nil
        let previous = replaced ?? hubs.endedFireKeeper(in: hub.id)?.session
        let fleetLine = HHome.fleetLine(hubs.listed(hubId: hub.id))
        return VStack(spacing: 8) {
            FireKeeperHero(hubId: hub.id, fleetLine: fleetLine)
            if !current.fireKeeperReplacedAgent.isEmpty {
                Text("接替了 \(fireKeeperAgentName(current.fireKeeperReplacedAgent)) 的 Fire Keeper")
                    .font(.footnote).foregroundStyle(.secondary)
            }
            if canSwap {
                Button("换 agent") { swapSheet = FireKeeperSwapTarget(hubId: hub.id, previous: current) }
                    .buttonStyle(.bordered).disabled(swapBlocked)
            }
            if let previous, previous.hostStatus == .notRunning {
                Button("看上次的对话") { nav.open(.session(hub: hub.id, key: previous.ref.key)) }
                    .buttonStyle(.plain).font(.footnote).foregroundStyle(.secondary)
            }
        }
    }

    @ViewBuilder
    private func swapNotice(_ hub: Hub) -> some View {
        if let pending = hub.fireKeeperSwapPending {
            NoticeLine(kind: .warning, text: pending)
        } else if let swap = hub.fireKeeperSwap, let text = swap.displayText {
            NoticeLine(kind: swap.phase == .failed ? .error : swap.phase == .unknown ? .warning : .info, text: text)
            if swap.handoffUnconfirmed {
                NoticeLine(kind: .warning, text: "旧 agent 的交接未确认，请查看原来的笔记。")
            }
        }
    }

    @ViewBuilder
    private var emptyState: some View {
        let hasLedger = hubs.hasLedger(in: activeSpaceId)
        let isOwner = hubs.canStartFireKeeper(in: activeSpaceId)
        let places = hubs.fireKeeperPlaces(in: activeSpaceId)
        let hiddenFK = hubs.hiddenFireKeeper(in: activeSpaceId)
        let ended = hiddenFK == nil ? hubs.endedFireKeeper(in: activeSpaceId) : nil

        VStack(spacing: 8) {
            if let hub = hubs.hub(activeSpaceId ?? "") {
                PairRequestNoticeButton(hub: hub) { req in
                    actions.openPairApproval(.hubRequest(hubId: hub.id, requestId: req.requestID, prefetched: req))
                }
                .padding(.horizontal, 16)
                .padding(.top, 8)
                HubPluginApprovalNoticeButton(hub: hub) {
                    nav.open(.plugins(hubId: hub.id))
                }
                .padding(.horizontal, 16)
                .padding(.top, hub.visiblePairRequests.isEmpty ? 8 : 0)
                swapNotice(hub)
                    .padding(.horizontal, 16)
            }
        ContentUnavailableView {
            VStack(spacing: 12) {
                FireKeeperAvatar(size: 56, hubId: activeSpaceId, strict: activeSpaceId != nil)
                Text(HNames.fireKeeper).font(.title3.weight(.semibold))
            }
        } description: {
            if hiddenFK != nil {
                VStack(spacing: Space.sm) {
                    Text(HiddenPaneSessions.fireKeeperHiddenDescription)
                    Text(HiddenPaneSessions.helpSentence)
                        .font(.dsXs)
                        .foregroundStyle(Color.textTertiary)
                }
                .accessibilityIdentifier("fireKeeper.hidden")
            } else if !hasLedger {
                Text("还没有 \(HNames.fireKeeper)。返回首页派活给各项目的 Keeper。")
            } else if !isOwner {
                Text("还没有 \(HNames.fireKeeper)，需由 owner 设备开启。")
            } else if places.isEmpty {
                Text("需要一台在线且启用了运行时的电脑才能开启 \(HNames.fireKeeper)。")
            } else {
                Text("记想法、存上下文，帮你跨项目协调各处的 Keeper。")
            }
        } actions: {
            VStack(spacing: Space.md) {
                if hiddenFK == nil && hasLedger && isOwner && !places.isEmpty && !swapBlocked {
                    Button { startSheet = true } label: {
                        Text("开一个 \(HNames.fireKeeper)").fixedSize()
                    }
                    .buttonStyle(.borderedProminent)
                    .tint(.ink)
                    .foregroundStyle(Color.onInk)
                }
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
}

func fireKeeperAgentName(_ name: String) -> String {
    switch name {
    case "claude": "Claude Code"
    case "codex": "Codex"
    case "agy": "Agy"
    case "pi": "Pi"
    case "grok": "Grok"
    default: name.isEmpty ? "新 agent" : name
    }
}

extension Bonfire_V1_FireKeeperSwapStatus {
    var blocksNewFireKeeper: Bool {
        switch phase {
        case .waiting, .handoff, .ending, .starting, .unknown: true
        default: false
        }
    }

    var displayText: String? {
        switch phase {
        case .waiting: "等这一轮结束…"
        case .handoff: "正在交接…"
        case .ending: "正在结束旧会话…"
        case .starting: "正在启动新 agent…"
        case .succeeded: "已换成 \(fireKeeperAgentName(agent))"
        case .unknown: "新 agent 可能已经启动，请查看当前状态"
        case .failed:
            switch problem {
            case "target_unavailable": "目标启动配置不可用，请检查这台电脑的运行时设置"
            case "old_busy": "旧会话仍在工作，请等它结束或重新选择交接方式"
            case "end_failed", "end_unconfirmed": "没确认旧会话结束，请查看当前状态"
            case "start_failed": "没启动新 agent，请检查目标电脑后重新开启 Fire Keeper"
            default: "没换成 agent，请查看当前会话"
            }
        default: nil
        }
    }
}

/// On top of the Fire Keeper's conversation, scrolling away with it.
private struct FireKeeperHero: View {
    var hubId: String? = nil
    var fleetLine: String = ""

    var body: some View {
        VStack(spacing: 8) {
            FireKeeperAvatar(size: 56, hubId: hubId, strict: hubId != nil)
                .shadow(color: Color.ember.opacity(0.35), radius: 16, y: 4)
            Text(HNames.fireKeeper).font(.title3.weight(.semibold))
            Text(fleetLine.isEmpty ? "记想法、存上下文，看着各处的火" : fleetLine)
                .font(.footnote.monospacedDigit())
                .foregroundStyle(.secondary)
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
        ZStack {
            Color.bg
            LinearGradient(colors: [Color.ember.opacity(scheme == .dark ? 0.14 : 0.08), .clear],
                           startPoint: .top, endPoint: .init(x: 0.5, y: 0.45))
        }
        .ignoresSafeArea()
        .accessibilityHidden(true)
    }
}

extension Hubs {
    /// The running Fire Keeper session and its hub (scoped to `hubId` when given,
    /// docs/layout.md §12.7, docs/spaces.md §3.4).
    func fireKeeper(in hubId: String? = nil) -> (Hub, String)? {
        let targetHubs = hubId.flatMap { hub($0).map { [$0] } } ?? hubs
        for h in targetHubs {
            if let s = h.fleet.runningFireKeeper { return (h, s.ref.key) }
        }
        return nil
    }

    /// A Fire Keeper that is running on its host but hidden because its pane cannot be verified (F19).
    func hiddenFireKeeper(in hubId: String? = nil) -> (Hub, SessionSummary)? {
        let targetHubs = hubId.flatMap { hub($0).map { [$0] } } ?? hubs
        for h in targetHubs {
            if let s = h.fleet.hiddenFireKeeper { return (h, s) }
        }
        return nil
    }
}

