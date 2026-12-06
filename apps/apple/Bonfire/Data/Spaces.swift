import Foundation
import Observation
import SwiftUI

/// User-chosen icon and colour for one space (a paired hub), stored locally on
/// this device (docs/spaces.md §2.1). Colours intentionally avoid status red so
/// nothing competes with the waiting red dot (ui-guidelines 4.3).
struct SpaceAppearance: Codable, Equatable, Hashable {
    var symbol: String
    var colorName: String

    static let symbols: [String] = [
        "house",
        "building.2",
        "briefcase",
        "flame",
        "laptopcomputer",
        "folder",
        "globe",
        "sparkles",
        "hammer",
        "shield",
        "star",
        "bolt",
    ]

    struct TintOption: Identifiable, Equatable {
        let name: String
        let label: String
        let color: Color
        var id: String { name }
    }

    static let colors: [TintOption] = [
        TintOption(name: "ember", label: "篝火橙", color: .ember),
        TintOption(name: "blue", label: "海蓝", color: Color(hex: 0x2563EB)),
        TintOption(name: "teal", label: "青绿", color: Color(hex: 0x0D9488)),
        TintOption(name: "green", label: "松绿", color: Color(hex: 0x16A34A)),
        TintOption(name: "indigo", label: "靛蓝", color: Color(hex: 0x4F46E5)),
        TintOption(name: "purple", label: "紫罗兰", color: Color(hex: 0x7C3AED)),
        TintOption(name: "pink", label: "莓粉", color: Color(hex: 0xDB2777)),
        TintOption(name: "gray", label: "石墨灰", color: Color(hex: 0x64748B)),
    ]

    var color: Color {
        Self.colors.first { $0.name == colorName }?.color ?? .ember
    }

    /// Sensible default when the user has not picked an icon/colour yet.
    static func defaultFor(name: String, index: Int) -> SpaceAppearance {
        let lower = name.lowercased()
        if lower.contains("公司") || lower.contains("work") || lower.contains("corp") || lower.contains("office") {
            return SpaceAppearance(symbol: "building.2", colorName: "blue")
        }
        if lower.contains("个人") || lower.contains("personal") || lower.contains("home") {
            return SpaceAppearance(symbol: "house", colorName: "ember")
        }
        let defaultSymbols = ["house", "building.2", "briefcase", "globe", "laptopcomputer", "star"]
        let defaultColors = ["ember", "blue", "teal", "indigo", "green", "purple"]
        return SpaceAppearance(
            symbol: defaultSymbols[abs(index) % defaultSymbols.count],
            colorName: defaultColors[abs(index) % defaultColors.count]
        )
    }
}

/// Persists the active space id and per-space local appearances in UserDefaults.
struct SpaceStore {
    static let activeHubKey = "bonfire.spaces.activeHubId"
    static let appearancesKey = "bonfire.spaces.appearances"

    let defaults: UserDefaults

    init(defaults: UserDefaults = .standard) {
        self.defaults = defaults
    }

    func loadActiveHubId() -> String? {
        let id = defaults.string(forKey: Self.activeHubKey)?.trimmingCharacters(in: .whitespacesAndNewlines)
        return id?.isEmpty == false ? id : nil
    }

    func saveActiveHubId(_ id: String?) {
        if let id, !id.isEmpty {
            defaults.set(id, forKey: Self.activeHubKey)
        } else {
            defaults.removeObject(forKey: Self.activeHubKey)
        }
    }

    func loadAppearances() -> [String: SpaceAppearance] {
        guard let data = defaults.data(forKey: Self.appearancesKey),
              let decoded = try? JSONDecoder().decode([String: SpaceAppearance].self, from: data)
        else { return [:] }
        return decoded
    }

    func saveAppearances(_ map: [String: SpaceAppearance]) {
        guard let data = try? JSONEncoder().encode(map) else { return }
        defaults.set(data, forKey: Self.appearancesKey)
    }
}

/// Another space advertised by a personal hub over a relay link (docs/protocol.md §11.7, docs/spaces.md §2.2).
struct LinkedSpace: Equatable, Hashable {
    let hubId: String
    var name: String = ""
    /// Whether the advertising hub accepts HTTPS `CONNECT` relay to this space.
    var relay: Bool = false
    /// Number of pending items waiting for the user on that space (content-free).
    var waitingCount: Int = 0
    /// Whether the advertising hub's link to that space is currently reachable.
    var reachable: Bool = true

    init(hubId: String, name: String = "", relay: Bool = false, waitingCount: Int = 0, reachable: Bool = true) {
        self.hubId = hubId
        self.name = name
        self.relay = relay
        self.waitingCount = waitingCount
        self.reachable = reachable
    }

    init(_ pb: Bonfire_V1_LinkedSpace) {
        self.hubId = pb.hubID
        self.name = pb.name
        self.relay = pb.relay
        self.waitingCount = Int(pb.waiting)
        self.reachable = pb.reachable
    }

    var proto: Bonfire_V1_LinkedSpace {
        .with {
            $0.hubID = hubId
            $0.name = name
            $0.waiting = UInt32(max(0, waitingCount))
            $0.reachable = reachable
            $0.relay = relay
        }
    }
}

/// How the active connection to a space is carried (docs/spaces.md §2.3, §3.2).
enum SpaceTransport: Equatable, Hashable {
    case direct
    case relay(viaHubId: String, viaName: String)

    var isRelayed: Bool {
        if case .relay = self { true } else { false }
    }

    /// VoiceOver description: e.g. 「经个人空间中转」 (docs/spaces.md §3.2).
    var accessibilityLabel: String? {
        guard case .relay(_, let viaName) = self else { return nil }
        let trimmed = viaName.trimmingCharacters(in: .whitespacesAndNewlines)
        if trimmed.isEmpty { return "经中转连接" }
        return trimmed.hasSuffix("空间") ? "经\(trimmed)中转" : "经\(trimmed)空间中转"
    }

    /// Short caption for the sidebar subtitle.
    var shortLabel: String? {
        guard case .relay(_, let viaName) = self else { return nil }
        let trimmed = viaName.trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.isEmpty ? "中转连接" : "经\(trimmed)中转"
    }
}

/// Proxy details for reaching a space through a personal hub's HTTPS CONNECT relay
/// (docs/spaces.md §2.2–2.3). Outer proxy auth uses HTTP Basic (`device_id:token`)
/// strictly via `ProxyConfiguration.applyCredential`, never via request headers.
struct RelayRoute: Equatable, Hashable {
    let viaHubId: String
    let viaHubName: String
    let proxyHost: String
    let proxyPort: Int
    /// Personal hub's certificate pin ("sha256:...") when self-signed, or nil for system trust.
    let proxyPin: String?
    /// Personal hub's paired device id (username for HTTP CONNECT Basic auth).
    let proxyDeviceId: String
    /// Personal hub's device token (password for HTTP CONNECT Basic auth).
    let proxyToken: String
    let targetSpaceId: String
}

/// Unreachable-space status line copy (docs/spaces.md §3.2; ui-guidelines 5.2, 5.6, 11.6).
struct SpaceUnreachableBanner: Equatable {
    let hubId: String
    let hubName: String
    let text: String
}

/// Search results strictly inside the active space.
struct SpaceSearchResult: Equatable {
    let projects: [Project]
    let sessions: [HubSession]
    let machines: [Bonfire_V1_Machine]

    var isEmpty: Bool { projects.isEmpty && sessions.isEmpty && machines.isEmpty }
}

/// Pure rules for multi-space switcher visibility, red-dot sources, unreachable banner,
/// relay route discovery, and single-space search (tested directly in `SpacesTests`).
enum SpaceRules {
    /// Hidden with a single hub (docs/spaces.md §3.1).
    static func shouldShowSwitcher(hubCount: Int) -> Bool {
        hubCount > 1
    }

    /// Whether a space's icon in the switcher shows a red dot (docs/spaces.md §3.1):
    /// - Connected: computed strictly from that space's own fleet (`HHome.asking > 0`).
    /// - Disconnected: falls back to any connected hub's `LinkedSpace` for this space (`waitingCount > 0`).
    static func hasWaiting(
        hubId: String,
        isConnected: Bool,
        ownListed: [HubSession],
        otherConnectedHubs: [(hubId: String, linkedSpaces: [String: LinkedSpace])],
        hasPairRequests: Bool = false
    ) -> Bool {
        if isConnected {
            return HHome(ownListed).asking > 0 || hasPairRequests
        }
        for other in otherConnectedHubs where other.hubId != hubId {
            if let linked = other.linkedSpaces[hubId], linked.waitingCount > 0 {
                return true
            }
        }
        return false
    }

    /// Convenience overload reading live `Hub` instances.
    static func hasWaiting(hub: Hub, hubs: Hubs) -> Bool {
        let connected = hub.demo ? !hub.debugOffline : hub.status.isOnline
        let ownListed = connected ? hubs.listed(hubId: hub.id) : []
        let others = hubs.hubs
            .filter { $0.id != hub.id && ($0.demo ? !$0.debugOffline : $0.status.isOnline) }
            .map { ($0.id, $0.fleet.linkedSpaces) }
        return hasWaiting(
            hubId: hub.id,
            isConnected: connected,
            ownListed: ownListed,
            otherConnectedHubs: others,
            hasPairRequests: !hub.visiblePairRequests.isEmpty
        )
    }

    /// Status banner when the active space cannot be reached (docs/spaces.md §3.2).
    static func unreachableBanner(
        hubId: String,
        hubName: String,
        isUnreachable: Bool,
        heardAt: Date?,
        calendar: Calendar = .current
    ) -> SpaceUnreachableBanner? {
        guard isUnreachable else { return nil }
        let text: String
        if let heardAt {
            let comps = calendar.dateComponents([.hour, .minute], from: heardAt)
            let hhmm = String(format: "%02d:%02d", comps.hour ?? 0, comps.minute ?? 0)
            text = "连不上 \(hubName)，显示的是 \(hhmm) 的缓存"
        } else {
            text = "连不上 \(hubName)，显示的是缓存"
        }
        return SpaceUnreachableBanner(hubId: hubId, hubName: hubName, text: text)
    }

    /// Convenience overload for a `Hub`.
    static func unreachableBanner(for hub: Hub) -> SpaceUnreachableBanner? {
        let unreachable = hub.demo ? hub.debugOffline : hub.isStale
        return unreachableBanner(hubId: hub.id, hubName: hub.name, isUnreachable: unreachable, heardAt: hub.heardAt)
    }

    /// Finds an online relaying hub (another paired space, never `targetHubId` itself)
    /// that advertises `targetHubId` with `relay == true`. Prefers a reachable link when
    /// multiple hubs relay the same space. Transport to the proxy is strictly TLS
    /// (never plaintext HTTP/WS), using the relaying hub's own stored address.
    static func relayRoute(
        for targetHubId: String,
        candidates: [(hubId: String, hubName: String, url: String, deviceId: String, token: String, pin: String?, online: Bool, linkedSpaces: [String: LinkedSpace])]
    ) -> RelayRoute? {
        var fallback: RelayRoute?
        for c in candidates where c.hubId != targetHubId && c.online {
            guard let linked = c.linkedSpaces[targetHubId], linked.relay else { continue }
            guard let comps = URLComponents(string: c.url), let host = comps.host, !host.isEmpty else { continue }
            let scheme = (comps.scheme ?? "https").lowercased()
            guard scheme == "https" || scheme == "wss" else { continue }
            let port = comps.port ?? 443
            guard (1...Int(UInt16.max)).contains(port) else { continue }
            let pin = (c.pin?.isEmpty == false) ? c.pin : nil
            let route = RelayRoute(
                viaHubId: c.hubId,
                viaHubName: c.hubName,
                proxyHost: host,
                proxyPort: port,
                proxyPin: pin,
                proxyDeviceId: c.deviceId,
                proxyToken: c.token,
                targetSpaceId: targetHubId
            )
            if linked.reachable { return route }
            if fallback == nil { fallback = route }
        }
        return fallback
    }

    /// Filters projects, sessions, and machines strictly within one space.
    static func search(
        query rawQuery: String,
        projects: [Project],
        sessions: [HubSession],
        machines: [Bonfire_V1_Machine]
    ) -> SpaceSearchResult {
        let q = rawQuery.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !q.isEmpty else { return SpaceSearchResult(projects: [], sessions: [], machines: []) }
        let matchedProjects = Projects.matching(projects, q)
        let matchedSessions = listOrder(sessions.filter { s in
            [s.session.displayTitle, s.project, s.session.cwd, s.session.lastText]
                .contains { $0.localizedCaseInsensitiveContains(q) }
        })
        let matchedMachines = machines.filter { $0.name.localizedCaseInsensitiveContains(q) }
        return SpaceSearchResult(projects: matchedProjects, sessions: matchedSessions, machines: matchedMachines)
    }
}

/// Per-space UI state for Layout H (docs/spaces.md §3.1): remembers where the user
/// last was in each space, keeps each space's navigation stack, inline ask state,
/// and scroll position isolated so switching spaces never mixes or loses context.
@Observable
final class SpaceViewMemory {
    private var pages: [String: HPage] = [:]
    private var padDestinations: [String: HPadDestination] = [:]
    private var navigators: [String: Navigator] = [:]
    private var asksBySpace: [String: HAsks] = [:]
    private var agentsScrollY: [String: CGFloat] = [:]

    func page(for hubId: String) -> HPage {
        pages[hubId] ?? .fireKeeper
    }

    func setPage(_ page: HPage, for hubId: String) {
        // Never persist resting on the sidebar; next visit returns to Fire Keeper or Agents.
        guard page != .sidebar else { return }
        pages[hubId] = page
    }

    func padDestination(for hubId: String) -> HPadDestination {
        padDestinations[hubId] ?? .fireKeeper
    }

    func setPadDestination(_ destination: HPadDestination, for hubId: String) {
        padDestinations[hubId] = destination
    }

    func navigator(for hubId: String) -> Navigator {
        if let existing = navigators[hubId] { return existing }
        let created = Navigator()
        navigators[hubId] = created
        return created
    }

    func asks(for hubId: String) -> HAsks {
        if let existing = asksBySpace[hubId] { return existing }
        let created = HAsks()
        asksBySpace[hubId] = created
        return created
    }

    func agentsScrollOffset(for hubId: String) -> CGFloat {
        agentsScrollY[hubId] ?? 0
    }

    func setAgentsScrollOffset(_ offset: CGFloat, for hubId: String) {
        agentsScrollY[hubId] = max(0, offset)
    }

    func forget(_ hubId: String) {
        pages[hubId] = nil
        padDestinations[hubId] = nil
        navigators[hubId] = nil
        asksBySpace[hubId]?.cancelClears()
        asksBySpace[hubId] = nil
        agentsScrollY[hubId] = nil
    }

    /// Navigates away from a removed project if it was active or remembered in this space.
    func didRemoveProject(hubId: String, projectId: String?, name: String) {
        if let dest = padDestinations[hubId],
           dest.matchesProject(hubId: hubId, projectId: projectId, name: name, defaultHubId: hubId) {
            padDestinations[hubId] = .agents
        }
        navigator(for: hubId).closeProject(hubId: hubId, projectId: projectId, name: name, defaultHubId: hubId)
    }

    func cancelAllClears() {
        for asks in asksBySpace.values { asks.cancelClears() }
    }
}
