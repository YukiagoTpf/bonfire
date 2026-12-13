import Foundation
import Observation

/// One paired hub: its connection and its fleet.
@Observable
final class Hub: Identifiable {
    /// Its name follows the hub's own (rename).
    fileprivate(set) var account: HubAccount
    let link: HubLink
    fileprivate(set) var fleet: Fleet {
        didSet { fleetRevision &+= 1 }
    }
    /// Monotonic counter bumped on every `fleet` change so `Hubs.homeModel` can
    /// reuse its derived `HomeModel` across Home, iPad sidebar, and DecisionSheet.
    @ObservationIgnored fileprivate(set) var fleetRevision: UInt64 = 0
    @ObservationIgnored fileprivate var subscription = FleetSubscription()
    @ObservationIgnored var cachedHomeModels: [Set<String>: CachedHomeModel] = [:]
    /// The fleet's persona images, apart: the faces watch them, not every
    /// change of the fleet.
    fileprivate(set) var personas: [String: Persona]

    var id: String { account.hubId }
    var status: LinkStatus { link.status }
    /// Out of reach: its fleet is the cache, its states may be long gone
    /// (docs/ui-polish.md §4, F16).
    var isStale: Bool {
        switch link.status {
        case .offline, .rejected: true
        default: false
        }
    }
    /// When the hub was last in reach: how old its cached fleet is.
    fileprivate(set) var heardAt: Date?
    /// The hub's own name, or its address.
    var name: String { account.hubName.isEmpty ? (URL(string: account.url)?.host ?? account.url) : account.hubName }

    /// A made-up hub of a debug build's demo (BONFIRE_DEMO): never connected.
    fileprivate(set) var demo = false
    /// The demo plays a hub with briefs and teams (BONFIRE_DEMO=1), or one before them (=old).
    fileprivate(set) var demoTeams = true
    /// Debug/test override to simulate an unreachable demo hub (cache status line & red-dot fallback).
    var debugOffline = false
    #if DEBUG
    @ObservationIgnored lazy var demoLedger = DemoLedgerStore()
    @ObservationIgnored lazy var demoPlugins = DemoPluginStore()
    @ObservationIgnored var demoArchivedProjects: [String: HubProject] = [:]
    #endif
    var pluginApprovals = HubPluginApprovalStore()
    /// Pending desktop sign-in requests for this space (docs/protocol.md §9.8; owner only, in-memory).
    var pairRequests = PairRequestStore()
    /// True once this space has received a `PairRequestsUpdate` on the live session.
    fileprivate(set) var pairRequestsLoaded = false
    var fireKeeperSwap: Bonfire_V1_FireKeeperSwapStatus?
    var fireKeeperSwapPending: String?
    var canSwapFireKeeper: Bool {
        #if DEBUG
        if demo { return account.role == "owner" && demoFireKeeperSwap }
        #endif
        guard account.role == "owner", case .online(let welcome) = status else { return false }
        return welcome.capabilities.contains("fire_keeper_swap")
    }
    @ObservationIgnored fileprivate var pluginApprovalSubscribed = false

    #if DEBUG
    var demoFireKeeperSwap: Bool {
        ProcessInfo.processInfo.environment["BONFIRE_DEMO_FK_SWAP"] != nil
    }
    #endif

    /// Current transport for this space (direct or via personal hub relay).
    var transport: SpaceTransport { link.transport }

    @ObservationIgnored fileprivate var tasks: [Task<Void, Never>] = []
    /// Drafts edited here and waiting to go to the hub, by session key.
    @ObservationIgnored private var draftSaves: [String: Task<Void, Never>] = [:]

    init(account: HubAccount, fleet: Fleet = Fleet()) {
        self.account = account
        self.fleet = fleet
        personas = fleet.personas
        link = HubLink(url: account.url, token: account.token, deviceId: account.deviceId)
    }

    /// The hub says its name on every connection (Welcome.hubName): one
    /// renamed there shows so here without pairing again, and is kept.
    fileprivate func rename(_ name: String) {
        guard !name.isEmpty, name != account.hubName else { return }
        account.hubName = name
        AccountStore.save(AccountStore.load().map { a in
            var a = a
            if a.hubId == id { a.hubName = name }
            return a
        })
    }

    /// A fleet came from the hub since the app started: an empty one is
    /// then really empty, not yet to come (the first machine's page).
    fileprivate(set) var fleetLoaded = false

    /// A newer firelink the hub found for itself, for its owner to install
    /// on the server (docs/protocol.md §3.6); nil when there is none. From
    /// every hello and the events after it; not kept on disk.
    fileprivate(set) var firelinkUpdate: FirelinkUpdate?

    /// Takes what the hub says of a newer firelink: in its hello, or as an
    /// event since (build 0: none any more). Only an owner's is shown.
    fileprivate func takeFirelinkUpdate(_ u: Bonfire_V1_HubUpdate?) {
        let next = FirelinkUpdate.shown(u, role: account.role)
        if next != firelinkUpdate { firelinkUpdate = next }
    }

    /// Takes an update of the fleet.
    fileprivate func apply(_ u: Bonfire_V1_FleetUpdate) {
        fleetLoaded = true
        fleet = fleet.applying(u)
        if fleet.personas != personas { personas = fleet.personas }
    }

    // MARK: - Avatars (docs/protocol.md §5.2, §5.3)

    /// The hub keeps session avatars: it said so in its last hello.
    var hasAvatars: Bool {
        if demo { return demoTeams }
        if case .online(let w) = link.status { return w.capabilities.contains("avatars") }
        return false
    }

    /// Whether this device may change a session's emoji here now.
    var canSetEmoji: Bool { (account.role == "owner" || account.role == "limited") && hasAvatars }

    /// Whether this device may name a session here now: the hub keeps
    /// names (docs/protocol.md §5.5).
    var canRename: Bool {
        guard account.role == "owner" || account.role == "limited", case .online(let w) = link.status else { return false }
        return w.capabilities.contains("titles")
    }

    /// Whether this device may import and delete persona images here.
    var canEditPersonas: Bool { account.role == "owner" }

    /// Makes an emoji the session's own; "" gives it back to the agents.
    /// Shown at once, taken back if the hub says no; nil, or why not.
    func setEmoji(_ key: String, _ emoji: String) async -> String? {
        guard let was = fleet.sessions[key] else { return "会话不在了" }
        fleet = fleet.pickingEmoji(emoji, for: key)
        let mine = fleet.sessions[key] ?? was
        do {
            _ = try await link.call(.with {
                $0.setSessionEmoji = .with { $0.session = SessionRef(key: key); $0.emoji = emoji }
            })
            return nil
        } catch {
            // Back, unless the hub has said something since.
            if var now = fleet.sessions[key], now.emoji == mine.emoji, now.emojiByUser == mine.emojiByUser {
                now.emoji = was.emoji
                now.emojiByUser = was.emojiByUser
                fleet.sessions[key] = now
            }
            guard let e = error as? HubError else { return plainReason(error) ?? "没换成，再试一次" }
            switch e.code {
            case "invalid": return "只能是一个 emoji"
            case "not_found": return "会话不在了"
            case "env_offline": return "那边的 Firelink 连不上，换不了"
            case "unsupported": return "那边的 Firelink 版本太旧，换不了头像"
            case "forbidden": return "这台设备不能改头像"
            case "disconnected": return "没连上 Firelink"
            default: return e.message.isEmpty ? e.code : e.message
            }
        }
    }

    /// Names a session as the user typed; "" gives it back to the agent's
    /// title. Shown at once, taken back if the hub says no; nil, or why not.
    func setTitle(_ key: String, _ title: String) async -> String? {
        guard let was = fleet.sessions[key] else { return "会话不在了" }
        fleet = fleet.naming(title, for: key)
        let mine = fleet.sessions[key] ?? was
        do {
            _ = try await link.call(.with {
                $0.setSessionTitle = .with { $0.session = SessionRef(key: key); $0.title = title }
            })
            return nil
        } catch {
            // Back, unless the hub has said something since.
            if var now = fleet.sessions[key], now.title == mine.title, now.titleByUser == mine.titleByUser {
                now.title = was.title
                now.titleByUser = was.titleByUser
                fleet.sessions[key] = now
            }
            guard let e = error as? HubError else { return plainReason(error) ?? "没改成，再试一次" }
            switch e.code {
            case "invalid": return "名字最多 100 个字"
            case "not_found": return "会话不在了"
            case "env_offline": return "那边的 Firelink 连不上，改不了"
            case "unsupported": return "那边的 Firelink 版本太旧，改不了名字"
            case "forbidden": return "这台设备不能改名字"
            case "disconnected": return "没连上 Firelink"
            default: return e.message.isEmpty ? e.code : e.message
            }
        }
    }

    /// A persona image just imported here, before the fleet tells.
    func notePersona(_ p: Persona) {
        fleet.personas[p.family] = p
        personas = fleet.personas
    }

    /// A persona image just deleted here.
    func dropPersona(_ family: String) {
        fleet.personas[family] = nil
        personas = fleet.personas
    }

    /// Has a machine update bonfire to the hub's newest build now, and says
    /// how it went (docs/architecture.md §14.2): whether it started, and in
    /// words.
    func updateMachine(_ id: String) async -> (ok: Bool, note: String) {
        do {
            let r = try await link.call(.with { $0.updateMachine = .with { $0.machineID = id } }).updateStarted
            return (true, r.build > 0 ? "正在更新到 build \(r.build)，一会儿会重新连上" : "已经是最新的了")
        } catch let e as HubError {
            switch e.code {
            case "env_offline": return (false, "没开始更新：那台电脑离线了")
            case "unsupported": return (false, "这台电脑不会自己更新，要在电脑上运行 bonfire update")
            default: return (false, plainReason(e).map { "没开始更新：\($0)" } ?? "没开始更新，再试一次")
            }
        } catch {
            return (false, failure("没开始更新", error))
        }
    }

    /// Typed in a session's box: kept here, and sent to the hub a second
    /// after the last key so other devices go on with it; at once when it
    /// was sent or emptied (docs/architecture.md §8.6).
    func editDraft(_ key: String, _ text: String) {
        guard text != Drafts.text(hub: id, session: key) else { return }
        Drafts.save(text, at: Int64(Date.now.timeIntervalSince1970 * 1000), hub: id, session: key)
        draftSaves[key]?.cancel()
        draftSaves[key] = Task { [weak self] in
            if !text.isEmpty { try? await Task.sleep(for: .seconds(1)) }
            guard !Task.isCancelled, let self else { return }
            draftSaves[key] = nil
            saveDraft(key)
        }
    }

    private func saveDraft(_ key: String) {
        let text = Drafts.text(hub: id, session: key), at = Drafts.editedAt(hub: id, session: key)
        link.send(.with { $0.saveDraft = .with { $0.session = SessionRef(key: key); $0.text = text; $0.editedAtMs = at } })
    }

    /// Takes the drafts edited later on other devices, and with send,
    /// sends those edited later here (while offline).
    fileprivate func mergeDrafts(_ sessions: [SessionSummary], send: Bool = true) {
        for s in sessions {
            let key = s.ref.key
            let at = Drafts.editedAt(hub: id, session: key), text = Drafts.text(hub: id, session: key)
            if s.draft.editedAtMs > at {
                Drafts.save(s.draft.text, at: s.draft.editedAtMs, hub: id, session: key)
            } else if send && at > s.draft.editedAtMs && text != s.draft.text && draftSaves[key] == nil {
                saveDraft(key)
            }
        }
    }

    /// Connected: sends what was edited here while away.
    fileprivate func sendNewerDrafts() {
        mergeDrafts(Drafts.sessions(hub: id).compactMap { fleet.sessions[$0] })
    }
}

/// A newer firelink than the hub runs (docs/protocol.md §3.6).
struct FirelinkUpdate: Equatable {
    let version: String
    let build: Int64

    /// Nil for build 0: no newer one.
    init?(_ u: Bonfire_V1_HubUpdate) {
        guard u.build > 0 else { return nil }
        version = u.version
        build = u.build
    }

    /// What the app shows of what the hub says: owners only, who can run
    /// `firelink update` on the server.
    static func shown(_ u: Bonfire_V1_HubUpdate?, role: String) -> FirelinkUpdate? {
        role == "owner" ? u.flatMap(FirelinkUpdate.init) : nil
    }

    /// "v0.3.0-12-gabc1234（build 512）"; with the hub's name before it when
    /// the app has several: "home · …".
    func line(hub: String? = nil) -> String {
        let v = version.isEmpty ? "build \(build)" : "\(version)（build \(build)）"
        return hub.map { "\($0) · \(v)" } ?? v
    }
}

/// The paired hubs. In the foreground all hubs are connected at once; one that
/// cannot be reached shows its cached fleet (docs/architecture.md §11).
@Observable
final class Hubs {
    private(set) var hubs: [Hub] = []
    /// The space currently driving Layout H (docs/spaces.md §2.1, §3.1).
    private(set) var activeHubId: String = ""
    /// Local user-chosen icon and colour per space (docs/spaces.md §2.1).
    private(set) var appearances: [String: SpaceAppearance] = [:]
    @ObservationIgnored private let spaceStore: SpaceStore
    @ObservationIgnored private var foreground = false
    /// Tells a hub about this device's pushes; set by the push code.
    @ObservationIgnored var registerPush: ((HubLink) async -> Void)?
    /// A hub's fleet changed; the push code takes down what was handled.
    @ObservationIgnored var onFleet: ((Hub) -> Void)?
    /// A hub's pending sign-in requests changed; the push code takes down answered/expired notifications.
    @ObservationIgnored var onPairRequests: ((Hub) -> Void)?

    private static let cacheDir: URL = {
        let d = URL.applicationSupportDirectory.appending(path: "fleet", directoryHint: .isDirectory)
        try? FileManager.default.createDirectory(at: d, withIntermediateDirectories: true)
        return d
    }()

    /// The currently active space (hub) in Layout H, falling back to the first paired hub.
    var activeHub: Hub? {
        hub(activeHubId) ?? hubs.first
    }

    /// Hubs visible to the current UI: only the active space.
    var scopedHubs: [Hub] {
        activeHub.map { [$0] } ?? []
    }

    /// Switches the active space and persists the choice locally.
    func selectSpace(_ hubId: String) {
        guard hub(hubId) != nil else { return }
        if activeHubId != hubId {
            activeHubId = hubId
        }
        spaceStore.saveActiveHubId(hubId)
    }

    /// Local appearance (icon & colour) for a space, with a deterministic default.
    func appearance(for hub: Hub) -> SpaceAppearance {
        if let saved = appearances[hub.id] { return saved }
        let idx = hubs.firstIndex(where: { $0.id == hub.id }) ?? 0
        return SpaceAppearance.defaultFor(name: hub.name, index: idx)
    }

    /// Persists a user-chosen icon and colour for one space on this device.
    func setAppearance(_ appearance: SpaceAppearance, for hubId: String) {
        appearances[hubId] = appearance
        spaceStore.saveAppearances(appearances)
    }

    /// Reconnects a single space immediately (used by the unreachable status bar).
    func reconnect(_ hubId: String) {
        guard let h = hub(hubId), !h.demo else { return }
        h.link.start()
        h.link.kick()
    }

    private func reconcileActiveSpace() {
        if let current = hub(activeHubId) {
            if activeHubId != current.id { activeHubId = current.id }
            return
        }
        let next = hubs.first?.id ?? ""
        activeHubId = next
        spaceStore.saveActiveHubId(next.isEmpty ? nil : next)
    }

    /// Test initializer: builds an in-memory `Hubs` backed by an isolated `UserDefaults`.
    init(testHubs: [(account: HubAccount, fleet: Fleet, demo: Bool, offline: Bool, heardAt: Date?)],
         defaults: UserDefaults = UserDefaults(suiteName: "app.bonfire.tests.\(UUID().uuidString)")!) {
        spaceStore = SpaceStore(defaults: defaults)
        appearances = spaceStore.loadAppearances()
        activeHubId = spaceStore.loadActiveHubId() ?? ""
        for entry in testHubs {
            let h = Hub(account: entry.account, fleet: entry.fleet)
            h.demo = entry.demo
            h.debugOffline = entry.offline
            h.heardAt = entry.heardAt
            h.fleetLoaded = true
            let hubId = h.id
            h.link.relayProvider = { [weak self] in self?.relayRoute(for: hubId) }
            hubs.append(h)
        }
        reconcileActiveSpace()
    }

    /// Finds an online relaying hub (another paired space, never `targetHubId` itself)
    /// whose fleet lists `targetHubId` with `relay == true` (docs/protocol.md §11.7).
    func relayRoute(for targetHubId: String) -> RelayRoute? {
        let candidates = hubs.map { h in
            (hubId: h.id, hubName: h.name, url: h.account.url,
             deviceId: h.account.deviceId, token: h.account.token, pin: h.account.pin,
             online: h.demo ? !h.debugOffline : h.status.isOnline,
             linkedSpaces: h.fleet.linkedSpaces)
        }
        return SpaceRules.relayRoute(for: targetHubId, candidates: candidates)
    }

    init(defaults: UserDefaults = .standard) {
        spaceStore = SpaceStore(defaults: defaults)
        appearances = spaceStore.loadAppearances()
        activeHubId = spaceStore.loadActiveHubId() ?? ""
        // Connected when the app comes to the foreground, not at launch in
        // the background (a notification's answer).
        #if DEBUG
        // Screenshots with made-up sessions (docs/layout.md §12.3):
        // SIMCTL_CHILD_BONFIRE_DEMO=1 xcrun simctl launch …, on a build of
        // its own bundle id, so no real pairing is touched.
        // BONFIRE_DEMO=old: the same, as a hub before briefs and teams sends it.
        // BONFIRE_DEMO=unpaired: no hub at all; =nomachines: a hub without a
        // machine, where one joins a few seconds after its command shows.
        // BONFIRE_DEMO=twohubs: =1 and a second hub with a bonfire of its own
        // on another machine, without a keeper (docs/layout.md §11.2).
        // BONFIRE_DEMO=spaces: two Layout H spaces (「个人」 and 「公司」) with
        // separate fleets, Fire Keepers, and same-named projects (docs/spaces.md).
        let mode = ProcessInfo.processInfo.environment["BONFIRE_DEMO"]
        if mode == nil { for a in AccountStore.load() { add(a, connect: false) } }
        if let mode, ["1", "old", "nomachines", "twohubs"].contains(mode) {
            let role = ProcessInfo.processInfo.environment["BONFIRE_DEMO_NON_OWNER"] == "1" ? "limited" : "owner"
            let hub = Hub(account: HubAccount(url: "wss://hub.example.com", hubId: "demo", hubName: "Firelink",
                                              deviceId: "demo", role: role, token: ""),
                          fleet: mode == "old" ? DemoFleet.old() : mode == "nomachines" ? Fleet()
                              // Layout H's: a third Smith, Leaders' status, the Fire Keeper.
                              : DemoFleet.h())
            hub.demo = true
            if hub.demoFireKeeperSwap, var keeper = hub.fleet.sessions.values.first(where: \.isFireKeeper) {
                keeper.agent = "agy"
                keeper.launcher = "agy"
                keeper.hostStatus = .working
                keeper.state = .working
                hub.fleet.sessions[keeper.ref.key] = keeper
                let envKey = "\(keeper.ref.machineID)/\(keeper.ref.envID)"
                var env = hub.fleet.envs[envKey] ?? Bonfire_V1_Env.with {
                    $0.machineID = keeper.ref.machineID
                    $0.envID = keeper.ref.envID
                }
                env.status = .online
                env.hostKind = "runtime"
                env.caps = ["ledger", "fire_keeper_swap"]
                hub.fleet.envs[envKey] = env
                if ProcessInfo.processInfo.environment["BONFIRE_DEMO_FK_SWAP"] == "progress" {
                    hub.fireKeeperSwap = .with { $0.phase = .handoff }
                }
            }
            hub.demoTeams = mode != "old"
            hub.fleetLoaded = true
            hubs.append(hub)
        }
        if mode == "twohubs" {
            let work = Hub(account: HubAccount(url: "wss://work.example.com", hubId: "demo-work", hubName: "work",
                                               deviceId: "demo", role: "owner", token: ""),
                           fleet: DemoFleet.work())
            work.demo = true
            work.fleetLoaded = true
            hubs.append(work)
        }
        if mode == "spaces" {
            let personal = Hub(
                account: HubAccount(url: "wss://personal.example.com", hubId: "demo-personal", hubName: "个人",
                                    deviceId: "demo", role: "owner", token: ""),
                fleet: DemoFleet.h()
            )
            personal.demo = true
            personal.fleetLoaded = true
            personal.heardAt = Date.now.addingTimeInterval(-3 * 60)
            personal.pluginApprovals.replaceAll(personal.demoPlugins.pendingToolApprovals())

            let companyOffline = ProcessInfo.processInfo.environment["BONFIRE_DEMO_COMPANY_OFFLINE"] == "1"
            let companyRelay = ProcessInfo.processInfo.environment["BONFIRE_DEMO_COMPANY_RELAY"] == "1"
            let company = Hub(
                account: HubAccount(url: "wss://company.example.com", hubId: "demo-company", hubName: "公司",
                                    deviceId: "demo", role: "owner", token: ""),
                fleet: DemoFleet.companySpace()
            )
            company.demo = true
            company.fleetLoaded = true
            company.pluginApprovals.replaceAll(company.demoPlugins.pendingToolApprovals())
            company.debugOffline = companyOffline
            // Fixed wall-clock cache timestamp (14:15) when offline demo is requested for screenshots.
            if companyOffline {
                var comps = Calendar.current.dateComponents([.year, .month, .day], from: .now)
                comps.hour = 14
                comps.minute = 15
                company.heardAt = Calendar.current.date(from: comps) ?? .now
                personal.fleet.linkedSpaces[company.id] = LinkedSpace(
                    hubId: company.id, name: "公司", relay: true, waitingCount: 2, reachable: false
                )
            } else if companyRelay {
                company.link.setDebugTransport(.relay(viaHubId: personal.id, viaName: personal.name))
                personal.fleet.linkedSpaces[company.id] = LinkedSpace(
                    hubId: company.id, name: "公司", relay: true, waitingCount: 1, reachable: true
                )
            }
            hubs.append(personal)
            hubs.append(company)
            if let forced = ProcessInfo.processInfo.environment["BONFIRE_DEMO_SPACE"], !forced.isEmpty {
                activeHubId = forced
            }
        }
        // BONFIRE_DEMO_FIRELINK=<version>: the demo's hubs have a newer firelink.
        if let v = ProcessInfo.processInfo.environment["BONFIRE_DEMO_FIRELINK"] {
            for h in hubs where h.demo { h.firelinkUpdate = FirelinkUpdate(.with { $0.version = v; $0.build = 512 }) }
        }
        #else
        for a in AccountStore.load() { add(a, connect: false) }
        #endif
        reconcileActiveSpace()
    }

    func hub(_ id: String) -> Hub? { hubs.first { $0.id == id } }

    /// Whether this copy of a machine is the one to show. A hub can chain
    /// another (docs/architecture.md §11.2); paired with both, the app gets
    /// that hub's machines twice. Straight from their own hub while it is in
    /// reach, else through the hub that chains it.
    func shows(_ hub: Hub, machineID: String) -> Bool {
        guard let m = hub.fleet.machines[machineID] else { return true }
        if !m.hubID.isEmpty {
            return !hubs.contains { $0.id == m.hubID && !$0.isStale }
        }
        return !hub.isStale || !hubs.contains { other in
            other.id != hub.id && !other.isStale && other.fleet.machines["\(hub.id):\(machineID)"] != nil
        }
    }

    private func add(_ a: HubAccount, connect: Bool) {
        HubTrust.shared.register(url: a.url, pin: a.pin)
        let hub = Hub(account: a, fleet: Self.loadCache(a.hubId))
        hub.heardAt = Self.cacheDate(a.hubId)
        // The cache may hold drafts no update will bring again.
        hub.mergeDrafts(Array(hub.fleet.sessions.values), send: false)
        let link = hub.link
        link.onOnline = { [weak self] l in
            guard let self else { return }
            // A new connection counts as in the foreground (docs/protocol.md §13.1).
            if !foreground { l.notify(.with { $0.clientState = .with { $0.foreground = false } }) }
            if let r = registerPush { Task { await r(l) } }
            guard case .online(let welcome) = l.status else { return }
            try await l.subscribeFleet(hub.subscription.begin(welcome, fleet: hub.fleet))
            if hub.canSwapFireKeeper {
                _ = try? await l.call(.with { $0.subscribe = .with { $0.topic = "fire_keeper_swap" } })
            } else {
                hub.fireKeeperSwap = nil
                hub.fireKeeperSwapPending = nil
            }
            if self.foreground { await hub.syncPluginApprovals() }
        }
        let statuses = link.statuses()
        hub.tasks.append(Task { [weak hub] in
            var was = false
            for await st in statuses {
                guard let hub else { return }
                if case .online(let w) = st {
                    hub.rename(w.hubName)
                    hub.takeFirelinkUpdate(w.hasUpdate ? w.update : nil)
                    if hub.account.role != "owner" || !w.capabilities.contains("pair_requests") {
                        var store = hub.pairRequests
                        store.clear()
                        hub.pairRequests = store
                        hub.pairRequestsLoaded = false
                    }
                }
                if st.isOnline { was = true } else if was { hub.heardAt = .now; was = false }
            }
        })
        // Listen before connecting: events are not replayed.
        let events = link.events()
        hub.tasks.append(Task { [weak hub, weak self] in
            var save: Task<Void, Never>?
            for await ev in events {
                guard let hub else { continue }
                if case .hubUpdate(let u) = ev.body {
                    hub.takeFirelinkUpdate(u)
                    continue
                }
                if case .hubPluginToolApproval(let a) = ev.body {
                    var store = hub.pluginApprovals
                    _ = store.apply(a)
                    hub.pluginApprovals = store
                    continue
                }
                if case .pairRequestsUpdate(let u) = ev.body {
                    var store = hub.pairRequests
                    if hub.account.role == "owner" {
                        store.apply(u)
                    } else {
                        store.clear()
                    }
                    hub.pairRequests = store
                    hub.pairRequestsLoaded = true
                    self?.onPairRequests?(hub)
                    continue
                }
                if case .fireKeeperSwapStatus(let swap) = ev.body, hub.canSwapFireKeeper {
                    hub.fireKeeperSwap = swap.phase == .unspecified ? nil : swap
                    hub.fireKeeperSwapPending = nil
                    continue
                }
                guard case .fleetUpdate(let u) = ev.body else { continue }
                let waiting = hub.subscription.waiting
                switch hub.subscription.receive(u, fleet: hub.fleet) {
                case .ignore: continue
                case .resubscribe:
                    try? await link.subscribeFleet(hub.subscription.request(hub.fleet))
                    continue
                case .apply: break
                }
                // Reconcile drafts only against final values. A replay can
                // delete and recreate the same session several times.
                hub.apply(u)
                if waiting || !u.replay.isEmpty {
                    hub.mergeDrafts(Array(hub.fleet.sessions.values), send: false)
                    hub.sendNewerDrafts()
                } else {
                    hub.mergeDrafts(u.sessions)
                }
                self?.onFleet?(hub)
                save?.cancel()
                save = Task {
                    try? await Task.sleep(for: .seconds(2))
                    if !Task.isCancelled { Self.saveCache(hub.id, hub.fleet) }
                }
            }
        })
        link.relayProvider = { [weak self] in
            self?.relayRoute(for: a.hubId)
        }
        link.onRejected = { [weak self] code in
            // Revoked on the hub: the credentials are useless now.
            if code == CloseCode.revoked { self?.remove(a.hubId) }
        }
        hubs.append(hub)
        reconcileActiveSpace()
        if connect { link.start() }
    }

    /// Pairs with a hub; pairing again with the same hub replaces the old login.
    @discardableResult
    func pair(_ k: KindleLink) async throws -> HubAccount {
        let a = try await Pairing.redeem(k)
        stop(a.hubId)
        AccountStore.save(AccountStore.load().filter { $0.hubId != a.hubId } + [a])
        add(a, connect: true)
        selectSpace(a.hubId)
        return a
    }

    func remove(_ hubId: String) {
        // This device no longer answers for the hub's cards, nor shows its
        // sessions in the Live Activity.
        stop(hubId, farewell: [.with { $0.unregisterPush = .init() }, .with { $0.registerLiveActivity = .init() }])
        AccountStore.save(AccountStore.load().filter { $0.hubId != hubId })
        Drafts.forget(hub: hubId)
        appearances[hubId] = nil
        spaceStore.saveAppearances(appearances)
        try? FileManager.default.removeItem(at: Self.cacheDir.appending(path: "\(hubId).pb"))
        try? FileManager.default.removeItem(at: Self.cacheDir.appending(path: "\(hubId).build"))
        reconcileActiveSpace()
    }

    private func stop(_ hubId: String, farewell: [Envelope] = []) {
        guard let i = hubs.firstIndex(where: { $0.id == hubId }) else { return }
        let hub = hubs.remove(at: i)
        hub.tasks.forEach { $0.cancel() }
        Task {
            for f in farewell { _ = try? await hub.link.call(f, timeout: .seconds(5)) }
            hub.link.stop()
        }
    }

    /// A hub's link, connecting it if need be (a notification's answer).
    func connect(_ hubId: String) -> HubLink? {
        guard let l = hub(hubId)?.link else { return nil }
        l.start()
        return l
    }

    /// App to the foreground: reconnect now and say so; to the background: say so.
    func setForeground(_ fg: Bool) {
        foreground = fg
        for h in hubs where !h.demo {
            if fg {
                h.link.start()
                h.link.kick()
                Task { await h.syncPluginApprovals() }
            } else {
                h.unsubscribePluginApprovals()
            }
            h.link.notify(.with { $0.clientState = .with { $0.foreground = fg } })
        }
    }

    /// Pull to refresh: reconnect now, and wait a little for the hubs.
    func refresh() async {
        for h in hubs where !h.demo {
            h.link.start()
            h.link.kick()
        }
        for _ in 0..<25 where !hubs.allSatisfy({ $0.status.isOnline }) {
            try? await Task.sleep(for: .milliseconds(200))
        }
    }

    /// Marks a session seen without opening it.
    func markSeen(_ hubId: String, key: String) {
        hub(hubId)?.link.send(.with { $0.markSeen = .with { $0.session = SessionRef(key: key) } })
    }

    /// Ends a session without opening it (a long press): the agent exits
    /// on its own. Nil once asked, else why not.
    func endSession(_ hubId: String, key: String, closePane: Bool = false) async -> String? {
        let body = Envelope.with { $0.endSession = .with { $0.session = SessionRef(key: key); $0.closePane = closePane } }
        return await ask(hubId, body) { fleet in
            guard var s = fleet.sessions[key] else { return }
            s.hostStatus = .notRunning
            s.state = .idle
            s.attention = .quiet
            s.clearTrouble()
            fleet.sessions[key] = s
        }
    }

    /// Sends Escape + "继续" to nudge a stalled session (owner + `trouble` capability, docs/protocol.md §5.10).
    func nudgeSession(_ hubId: String, key: String) async -> String? {
        let body = Envelope.with { $0.nudgeSession = .with { $0.session = SessionRef(key: key) } }
        return await ask(hubId, body) { fleet in
            guard var s = fleet.sessions[key] else { return }
            s.clearTrouble()
            s.state = .working
            s.attention = .running
            s.hostStatus = .working
            fleet.sessions[key] = s
        }
    }

    /// Clears a trouble flag and optionally settles a Leader's interrupted task (`done` / `failed`).
    func resolveTrouble(_ hubId: String, key: String, taskState: Bonfire_V1_TaskState = .unspecified) async -> String? {
        let body = Envelope.with {
            $0.resolveTrouble = .with {
                $0.session = SessionRef(key: key)
                $0.taskState = taskState
            }
        }
        return await ask(hubId, body) { fleet in
            guard var s = fleet.sessions[key] else { return }
            s.clearTrouble()
            if s.attention == .waitingOnYou { s.attention = .quiet }
            fleet.sessions[key] = s
            if taskState == .done || taskState == .failed {
                for (tid, var t) in fleet.tasks where t.leaderSessionID == key && t.state == .interrupted {
                    t.state = taskState
                    t.updatedAtMs = nowMs()
                    fleet.tasks[tid] = t
                }
            }
        }
    }

    /// Shared `StartSession` payload for resuming an agent session.
    nonisolated static func resumeEnvelope(
        ref: SessionRef,
        cwd: String,
        launcher: String,
        workspace: String,
        model: String = "",
        permissionMode: String = ""
    ) -> Envelope {
        Envelope.with {
            $0.startSession = .with {
                $0.requestID = UUID().uuidString
                $0.machineID = ref.machineID
                $0.envID = ref.envID
                $0.cwd = cwd
                $0.launcher = launcher
                $0.workspace = workspace
                $0.resumeAgentSessionID = ref.sessionID
                $0.model = model
                $0.permissionMode = permissionMode
            }
        }
    }

    /// Resumes an interrupted session with the same agent conversation.
    func resumeSession(_ hubId: String, session s: SessionSummary) async -> String? {
        let key = s.ref.key
        let body = Self.resumeEnvelope(
            ref: s.ref,
            cwd: s.cwd,
            launcher: s.launcher,
            workspace: s.workspaceName,
            model: s.model,
            permissionMode: s.permissionMode
        )
        return await ask(hubId, body) { fleet in
            guard var updated = fleet.sessions[key] else { return }
            updated.clearTrouble()
            updated.hostStatus = .working
            updated.state = .working
            updated.attention = .running
            updated.turnStartedAtMs = nowMs()
            fleet.sessions[key] = updated
            for (tid, var t) in fleet.tasks where t.leaderSessionID == key && t.state == .interrupted {
                t.state = .working
                t.updatedAtMs = nowMs()
                fleet.tasks[tid] = t
            }
        }
    }

    /// Resumes each session in an interrupted batch once (no automatic retry, ui-guidelines 5.7).
    func resumeBatch(_ hubId: String, sessions: [SessionSummary]) async -> String? {
        var firstError: String?
        for s in sessions {
            if let err = await resumeSession(hubId, session: s), firstError == nil {
                firstError = err
            }
        }
        return firstError
    }

    /// Clears the trouble flag on each session in an interrupted batch once (no automatic retry, ui-guidelines 5.7).
    func resolveTroubleBatch(_ hubId: String, keys: [String]) async -> String? {
        var firstError: String?
        for key in keys {
            if let err = await resolveTrouble(hubId, key: key, taskState: .unspecified), firstError == nil {
                firstError = err
            }
        }
        return firstError
    }

    /// Tells every connected hub about this device's pushes again.
    func refreshPush() {
        guard let r = registerPush else { return }
        for h in hubs where h.status.isOnline { Task { await r(h.link) } }
    }

    /// Disconnects everything (long in the background; pushes take over).
    /// A request made back in the foreground dials again (HubLink.suspend).
    func suspendLinks() {
        for h in hubs { h.link.suspend() }
    }

    func resolve(_ hubId: String, interaction: String, _ r: Bonfire_V1_Resolution) async throws {
        #if DEBUG
        // The demo's hub takes the answer itself, a moment later (or refuses with
        // NOT_CONFIRMED when BONFIRE_DEMO_ASK_PREVIEW=fail for failure screenshots).
        if let h = hub(hubId), h.demo {
            try? await Task.sleep(for: .milliseconds(300))
            if ProcessInfo.processInfo.environment["BONFIRE_DEMO_ASK_PREVIEW"] == "fail" {
                let err = Bonfire_V1_Error.with {
                    $0.code = "refused"
                    $0.message = "not_confirmed"
                    $0.refusal = .with {
                        $0.refusal = .notConfirmed
                        $0.delivery = .unknown
                    }
                }
                throw HubError(code: "refused", message: "not_confirmed", detail: err)
            }
            h.fleet.resolveDemo(interaction, r)
            return
        }
        #endif
        guard let l = hub(hubId)?.link else { throw HubError.disconnected }
        _ = try await l.call(.with {
            $0.resolveInteraction = .with {
                $0.interactionID = interaction
                $0.resolution = r
                $0.requestID = UUID().uuidString
            }
        })
    }

    private static func loadCache(_ hubId: String) -> Fleet {
        guard let data = try? Data(contentsOf: cacheDir.appending(path: "\(hubId).pb")),
              let u = try? Bonfire_V1_FleetUpdate(serializedBytes: data)
        else { return Fleet() }
        let build = try? String(contentsOf: cacheDir.appending(path: "\(hubId).build"), encoding: .utf8)
        return Fleet.cached(u, writtenBy: build, current: Updates.build)
    }

    /// When the cache was last written: the hub was in reach then.
    private static func cacheDate(_ hubId: String) -> Date? {
        try? cacheDir.appending(path: "\(hubId).pb").resourceValues(forKeys: [.contentModificationDateKey]).contentModificationDate
    }

    private static func saveCache(_ hubId: String, _ fleet: Fleet) {
        guard let data: Data = try? fleet.toUpdate().serializedBytes() else { return }
        try? data.write(to: cacheDir.appending(path: "\(hubId).pb"), options: [.atomic, .completeFileProtectionUntilFirstUserAuthentication])
        // After the fleet: a crash in between only costs a whole fleet once more.
        try? Data(String(Updates.build).utf8).write(to: cacheDir.appending(path: "\(hubId).build"), options: .atomic)
    }
}

// MARK: - Home page and teams (docs/protocol.md §5.7)

extension Hub {
    /// The hub keeps briefs and attention, and runs teams: it said so in
    /// its last hello. The demo's made-up hub does all of it.
    var hasTeams: Bool {
        if demo { return demoTeams }
        if case .online(let w) = link.status { return w.capabilities.contains("teams") }
        return false
    }

    var hasBriefs: Bool {
        if demo { return demoTeams }
        if case .online(let w) = link.status { return w.capabilities.contains("briefs") }
        return false
    }

    /// Makes pairing codes for new machines and devices in the app
    /// (docs/protocol.md §9.7): an owner's, on a hub that knows its address.
    var canInvite: Bool {
        guard account.role == "owner" else { return false }
        if demo { return demoTeams }
        if case .online(let w) = link.status { return w.capabilities.contains("invites") }
        return false
    }

    /// Mutes and archives here: owner or limited, on a hub that keeps them.
    var canFile: Bool { (account.role == "owner" || account.role == "limited") && hasBriefs }

    /// Steers teams here: an owner's, on a hub that runs them.
    var canSteer: Bool { account.role == "owner" && hasTeams }

    /// The hub supports adding a folder as a project (`add_project` capability, docs/protocol.md §5.9).
    var hasAddProject: Bool {
        if demo { return demoTeams }
        if case .online(let w) = link.status { return w.capabilities.contains("add_project") }
        return false
    }

    /// The hub supports removing a canonical project (`remove_project` capability, docs/protocol.md §5.9).
    var hasRemoveProject: Bool {
        if demo { return demoTeams && !debugOffline }
        if case .online(let w) = link.status { return w.capabilities.contains("remove_project") }
        return false
    }

    /// Owner devices on online hubs granting `remove_project` may remove projects (ui-guidelines 1.11).
    var canRemoveProjects: Bool {
        guard account.role == "owner" else { return false }
        if demo { return demoTeams && !debugOffline && hasLedger }
        if case .online(let w) = link.status {
            return ProjectRemoval.canRemove(
                isOnline: true,
                role: account.role,
                capabilities: w.capabilities,
                isCanonical: true
            )
        }
        return false
    }

    /// The hub supports canonical projects, tasks, ledger, and Fire Keeper (docs/protocol.md §5.9).
    var hasLedger: Bool {
        if demo { return demoTeams }
        if case .online(let w) = link.status { return w.capabilities.contains("ledger") }
        return false
    }

    /// The hub supports stalled and interrupted trouble actions (`trouble`, docs/protocol.md §5.10).
    var hasTrouble: Bool {
        if demo {
            #if DEBUG
            if ProcessInfo.processInfo.environment["BONFIRE_DEMO_NO_TROUBLE"] == "1" { return false }
            #endif
            return demoTeams
        }
        if case .online(let w) = link.status { return w.capabilities.contains("trouble") }
        return false
    }

    /// Whether this device may issue `NudgeSession` / `ResolveTrouble` on this hub (ui-guidelines 1.11).
    var canActOnTrouble: Bool { account.role == "owner" && hasTrouble }

    /// Whether this owner device may request moving a terminal session to the headless runtime
    /// (`headless_move`, docs/protocol.md §5.11).
    var canMoveHeadless: Bool {
        guard account.role == "owner" else { return false }
        #if DEBUG
        if demo {
            if ProcessInfo.processInfo.environment["BONFIRE_DEMO_NO_HEADLESS_MOVE"] == "1" { return false }
            return demoTeams && !debugOffline
        }
        #endif
        guard case .online(let w) = link.status else { return false }
        return HeadlessMoveRules.canMoveHeadless(isOnline: true, role: account.role, capabilities: w.capabilities)
    }

    /// Requests moving a terminal session to the headless runtime (`MoveToHeadless`, envelope 807, reply `Ok`).
    /// On Ok, the hub's `SessionSummary.headless_move` update drives the UI (no fake local phase on live hubs).
    func moveToHeadless(_ ref: SessionRef, interrupt: Bool = false, cancel: Bool = false) async -> String? {
        await moveToHeadless(ref, interrupt: interrupt, cancel: cancel) { [link] body in
            try await link.call(body)
        }
    }

    func moveToHeadless(
        _ ref: SessionRef,
        interrupt: Bool = false,
        cancel: Bool = false,
        send: (Envelope) async throws -> Envelope
    ) async -> String? {
        guard canMoveHeadless else { return "Firelink 暂不支持切到无头" }
        #if DEBUG
        if demo {
            let key = ref.key
            guard var s = fleet.sessions[key] else { return "会话不在了" }
            var move = s.headlessMove
            if cancel {
                move.phase = .unspecified
                move.interrupt = false
                move.problem = ""
                move.detail = ""
                if move.targetEnvID.isEmpty { move.targetEnvID = "runtime" }
                if move.offerMethod == .unspecified { move.offerMethod = .resume }
            } else {
                move.phase = .waiting
                move.method = move.offerMethod == .unspecified ? .resume : move.offerMethod
                move.interrupt = interrupt
                move.targetEnvID = ""
                move.problem = ""
                move.detail = ""
                move.updatedAtMs = nowMs()
                if move.startedAtMs == 0 { move.startedAtMs = move.updatedAtMs }
            }
            s.headlessMove = move
            fleet.sessions[key] = s
            fleet.rev += 1
            return nil
        }
        #endif
        do {
            _ = try await send(HeadlessMoveRules.requestEnvelope(ref, interrupt: interrupt, cancel: cancel))
            return nil
        } catch {
            return HeadlessMoveRules.requestErrorMessage(error, cancel: cancel)
        }
    }

    /// Whether this owner device may start user-driven Leaders and resolve worktrees
    /// (`user_leaders`, docs/protocol.md §5.12).
    var hasUserLeaders: Bool {
        guard account.role == "owner" else { return false }
        #if DEBUG
        if demo {
            if ProcessInfo.processInfo.environment["BONFIRE_DEMO_NO_USER_LEADERS"] == "1" { return false }
            return demoTeams && !debugOffline
        }
        #endif
        guard case .online(let w) = link.status else { return false }
        return WelcomeStartRules.canUseUserLeaders(isOnline: true, role: account.role, capabilities: w.capabilities)
    }

    var hasUserWorkers: Bool {
        guard account.role == "owner" else { return false }
        #if DEBUG
        if demo {
            if ProcessInfo.processInfo.environment["BONFIRE_DEMO_NO_USER_WORKERS"] == "1" { return false }
            return demoTeams && !debugOffline
        }
        #endif
        guard case .online(let welcome) = link.status else { return false }
        return welcome.capabilities.contains("user_workers")
    }

    func startWorker(under leader: SessionRef, request: Bonfire_V1_StartSession) async throws -> Bonfire_V1_SessionSummary {
        #if DEBUG
        if demo {
            guard hasUserWorkers else { throw HubError(code: "unsupported", message: "这台 Firelink 还不支持直接开 Worker") }
            return demoStartWorker(under: leader, request: request)
        }
        #endif
        return try await Self.startWorker(under: leader, request: request, supported: hasUserWorkers) { [link] body, timeout in
            try await link.call(body, timeout: timeout)
        }
    }

    #if DEBUG
    func demoFinish(_ request: Bonfire_V1_Finish) -> [SessionRef] {
        let now = nowMs()
        let keys: [String]
        if !request.taskID.isEmpty {
            let task = fleet.tasks[request.taskID]
            let leaderKeys = Set((task?.leaderKeys ?? []) + fleet.sessions.values.filter { $0.role == .leader && $0.taskID == request.taskID }.map(\.ref.key))
            let workerKeys = fleet.sessions.values.filter {
                $0.role == .worker && (leaderKeys.contains($0.parent.key) || $0.taskID == request.taskID)
            }.map(\.ref.key)
            keys = Array(leaderKeys) + workerKeys
        } else {
            let root = request.session.key
            keys = TaskFinishRules.sessionMemberKeys(sessionKey: root, in: fleet)
        }
        if !request.confirm {
            let busy = TaskFinishRules.busyMembers(for: keys, in: fleet, now: now)
            if !busy.isEmpty {
                return busy.map { SessionRef(key: $0.key) }
            }
        }
        for key in keys {
            guard var s = fleet.sessions[key] else { continue }
            s.hostStatus = .notRunning
            s.state = .offline
            s.attention = .archived
            s.finishedAtMs = now
            s.archivedAtMs = now
            s.waitingForWorkers = false
            s.updatedAtMs = now
            fleet.sessions[key] = s
        }
        if !request.taskID.isEmpty, var task = fleet.tasks[request.taskID] {
            task.state = .done
            task.updatedAtMs = now
            fleet.tasks[request.taskID] = task
        }
        fleet.rev += 1
        return []
    }

    func demoStartLeader(in taskID: String, request: Bonfire_V1_StartSession) -> Bonfire_V1_SessionSummary {
        let now = nowMs()
        let task = fleet.tasks[taskID]
        let existingLeader = task?.leaderKeys.compactMap { fleet.sessions[$0] }.first
        let machineId = request.machineID.isEmpty ? (existingLeader?.ref.machineID ?? "my-mac") : request.machineID
        let envId = request.envID.isEmpty ? (existingLeader?.ref.envID ?? "runtime") : request.envID
        let agent = request.launcher.isEmpty ? "claude" : request.launcher
        let sid = "\(agent):leader-\(UUID().uuidString.prefix(6).lowercased())"
        let ref = SessionRef.with { $0.machineID = machineId; $0.envID = envId; $0.sessionID = sid }
        let title = request.taskTitle.trimmed.nonEmpty ?? firstLine(request.prompt).nonEmpty ?? "新 Leader"
        let summary = SessionSummary.with {
            $0.ref = ref
            $0.agent = agent
            $0.model = request.model.isEmpty ? "claude-opus-5-5" : request.model
            $0.title = title
            $0.cwd = request.cwd.isEmpty ? (existingLeader?.cwd ?? "/home/me/bonfire") : request.cwd
            $0.workspaceName = existingLeader?.workspaceName ?? ""
            $0.projectID = task?.projectID ?? existingLeader?.projectID ?? ""
            $0.role = .leader
            $0.taskID = taskID
            $0.userDriven = true
            $0.hostStatus = .working
            $0.state = .working
            $0.attention = .running
            $0.turnStartedAtMs = now
            $0.updatedAtMs = now
            $0.brief = .with { $0.goal = title; $0.now = "正在处理任务" }
        }
        fleet.sessions[ref.key] = summary
        if var t = fleet.tasks[taskID] {
            var ids = t.leaderKeys
            if !ids.contains(ref.key) { ids.append(ref.key) }
            t.leaderSessionIds = ids
            t.updatedAtMs = now
            fleet.tasks[taskID] = t
        }
        fleet.rev += 1
        return summary
    }

    func demoStartWorker(under leader: SessionRef, request: Bonfire_V1_StartSession) -> Bonfire_V1_SessionSummary {
        let now = nowMs()
        let parent = fleet.sessions[leader.key]
        let agent = request.launcher.isEmpty ? "codex" : request.launcher
        let sid = "\(agent):worker-\(UUID().uuidString.prefix(6).lowercased())"
        let ref = SessionRef.with { $0.machineID = leader.machineID; $0.envID = leader.envID; $0.sessionID = sid }
        let title = request.taskTitle.trimmed.nonEmpty ?? firstLine(request.prompt).nonEmpty ?? "新 Worker"
        let summary = SessionSummary.with {
            $0.ref = ref
            $0.agent = agent
            $0.model = request.model.isEmpty ? "gpt-5.4" : request.model
            $0.title = title
            $0.cwd = parent?.cwd ?? "/home/me/bonfire"
            $0.workspaceName = parent?.workspaceName ?? ""
            $0.projectID = parent?.projectID ?? ""
            $0.role = .worker
            $0.parent = leader
            $0.taskID = parent?.taskID ?? ""
            $0.userDriven = true
            $0.hostStatus = .working
            $0.state = .working
            $0.attention = .team
            $0.turnStartedAtMs = now
            $0.updatedAtMs = now
            $0.brief = .with { $0.goal = title; $0.now = "正在处理" }
        }
        fleet.sessions[ref.key] = summary
        fleet.rev += 1
        return summary
    }
    #endif

    static func startWorker(
        under leader: SessionRef, request: Bonfire_V1_StartSession, supported: Bool,
        send: (Envelope, Duration) async throws -> Envelope
    ) async throws -> Bonfire_V1_SessionSummary {
        guard supported else { throw HubError(code: "unsupported", message: "这台 Firelink 还不支持直接开 Worker") }
        guard !leader.machineID.isEmpty, !leader.envID.isEmpty, !leader.sessionID.isEmpty else {
            throw HubError(code: "invalid", message: "选择上级 Leader")
        }
        var start = request
        start.machineID = leader.machineID
        start.envID = leader.envID
        start.parentSessionID = leader.sessionID
        start.role = .worker
        if start.requestID.isEmpty { start.requestID = UUID().uuidString }
        start.effectID = ""
        start.parentPaneID = ""
        start.deferFirstMessage = false
        let reply = try await send(.with { $0.startSession = start }, start.hasWorktree ? .seconds(150) : .seconds(60))
        guard case .sessionSummary(let summary) = reply.body else {
            throw HubError(code: "internal", message: "可能已经在开启了，稍等看看对话", inFlight: true)
        }
        return summary
    }

    /// Whether an environment on this hub supports creating worktrees (`worktrees` env cap).
    func envSupportsWorktrees(machineId: String, envId: String) -> Bool {
        guard hasUserLeaders, !machineId.isEmpty, !envId.isEmpty else { return false }
        return WelcomeStartRules.supportsWorktrees(
            hubHasUserLeaders: hasUserLeaders,
            env: fleet.envs["\(machineId)/\(envId)"]
        )
    }

    /// Keeps or deletes an ended session's worktree (`ResolveWorktree`, docs/protocol.md §5.12).
    func resolveWorktree(
        _ ref: SessionRef,
        action: Bonfire_V1_WorktreeAction,
        force: Bool = false
    ) async -> (result: Bonfire_V1_WorktreeResult?, error: String?) {
        await resolveWorktree(ref, action: action, force: force) { [link] body in
            try await link.call(body, timeout: .seconds(60))
        }
    }

    func resolveWorktree(
        _ ref: SessionRef,
        action: Bonfire_V1_WorktreeAction,
        force: Bool = false,
        send: (Envelope) async throws -> Envelope
    ) async -> (result: Bonfire_V1_WorktreeResult?, error: String?) {
        guard hasUserLeaders else {
            return (nil, "Firelink 暂不支持处理 worktree")
        }
        #if DEBUG
        if demo {
            let key = ref.key
            guard var s = fleet.sessions[key], s.hasWorktree else {
                return (nil, "会话或 worktree 不在了")
            }
            if action == .keep {
                s.worktree.state = .kept
                fleet.sessions[key] = s
                fleet.rev += 1
                return (.with { $0.done = true }, nil)
            }
            if action == .delete {
                let dirtyDemo = DemoFleet.dirtyWorktreeLoss(for: key)
                if !force, let dirtyDemo {
                    return (.with {
                        $0.done = false
                        $0.uncommittedFiles = dirtyDemo.uncommitted
                        $0.unmergedCommits = dirtyDemo.unmerged
                    }, nil)
                }
                s.worktree.state = .removed
                fleet.sessions[key] = s
                fleet.rev += 1
                return (.with { $0.done = true }, nil)
            }
            return (nil, "无效的 worktree 操作")
        }
        #endif
        do {
            let reply = try await send(WorktreeRules.resolveEnvelope(session: ref, action: action, force: force))
            guard case .worktreeResult(let res) = reply.body else {
                return (nil, WorktreeRules.errorMessage(HubError(code: "internal", message: "Firelink 没返回结果"), action: action))
            }
            return (res, nil)
        } catch {
            return (nil, WorktreeRules.errorMessage(error, action: action))
        }
    }

    /// May add ledger entries and save/confirm/delete notes (owner or limited).
    var canWriteLedger: Bool { hasLedger && (account.role == "owner" || account.role == "limited") }

    /// May rename/merge projects, confirm handoffs, and start Fire Keeper (owner only).
    var canManageProjects: Bool { hasLedger && account.role == "owner" }

    /// The hub supports machine plugin management (docs/protocol.md §11.13).
    var hasPlugins: Bool {
        if demo {
            #if DEBUG
            if ProcessInfo.processInfo.environment["BONFIRE_DEMO_NO_PLUGINS"] == "1" { return false }
            #endif
            return demoTeams
        }
        if case .online(let w) = link.status { return w.capabilities.contains("plugins") }
        return false
    }

    /// Owner devices on hubs confirming `plugins` capability may manage plugins (ui-guidelines 1.11).
    var canManagePlugins: Bool {
        if demo { return account.role == "owner" && hasPlugins }
        if case .online(let w) = link.status {
            return PluginAccess.canManagePlugins(role: account.role, capabilities: w.capabilities)
        }
        return false
    }

    /// Firelink's own plugins and owner tool-call approvals (protocol §11.14).
    var hasHubPlugins: Bool {
        if demo {
            #if DEBUG
            if ProcessInfo.processInfo.environment["BONFIRE_DEMO_NO_HUB_PLUGINS"] == "1" { return false }
            #endif
            return hasPlugins
        }
        if case .online(let w) = link.status { return w.capabilities.contains("hub_plugins") }
        return false
    }

    var canManageHubPlugins: Bool {
        account.role == "owner" && hasPlugins && hasHubPlugins
    }

    func syncPluginApprovals() async {
        #if DEBUG
        if demo {
            var store = pluginApprovals
            store.replaceAll(demoPlugins.pendingToolApprovals())
            pluginApprovals = store
            return
        }
        #endif
        guard canManageHubPlugins else { return }
        do {
            _ = try await link.call(.with { $0.subscribe = .with { $0.topic = "plugin_approvals" } })
            pluginApprovalSubscribed = true
            let reply = try await link.call(.with { $0.hubPluginApprovals = .init() })
            if case .hubPluginApprovalPage(let page) = reply.body {
                var store = pluginApprovals
                store.replaceAll(page.approvals)
                pluginApprovals = store
            }
        } catch {
            // Reconnect or foreground return fetches again.
        }
    }

    func unsubscribePluginApprovals() {
        guard pluginApprovalSubscribed else { return }
        pluginApprovalSubscribed = false
        #if DEBUG
        if demo { return }
        #endif
        link.send(.with { $0.unsubscribe = .with { $0.topic = "plugin_approvals" } })
    }

    /// nil = done; otherwise a message to show (lost race or maybe-done).
    func decideHubPlugin(id: String, approve: Bool) async -> String? {
        await decideHubPlugin(id: id, approve: approve) { [link] body, timeout in
            try await link.call(body, timeout: timeout)
        }
    }

    func decideHubPlugin(
        id: String,
        approve: Bool,
        send: (Envelope, Duration) async throws -> Envelope
    ) async -> String? {
        #if DEBUG
        if demo {
            let err = demoPlugins.decideTool(id: id, approve: approve)
            var store = pluginApprovals
            store.remove(id)
            pluginApprovals = store
            return err
        }
        #endif
        do {
            _ = try await send(.with {
                $0.hubPluginDecide = .with { $0.id = id; $0.approve = approve }
            }, .seconds(60))
            var store = pluginApprovals
            store.remove(id)
            pluginApprovals = store
            return nil
        } catch let e as HubError {
            if e.code == "expired" {
                var store = pluginApprovals
                store.remove(id)
                pluginApprovals = store
                return "已在别的设备上处理"
            }
            if e.inFlight || e.code == "timeout" {
                return "可能已经处理了，先看这条调用还在不在"
            }
            return PluginValidation.errorMessage(code: e.code, message: e.message)
        } catch {
            return "操作没完成，再试一次"
        }
    }
}

/// An online local runtime environment eligible to host a Fire Keeper (docs/layout.md §12.7).
struct FireKeeperPlace: Identifiable, Hashable {
    let hubId: String
    let machineId: String
    let envId: String
    let label: String
    /// True when the env advertises `ledger` capability (auto `~/.bonfire/fire-keeper/`).
    let hasLedgerCap: Bool
    var hasSwapCap = false

    var id: String { "\(hubId)|\(machineId)/\(envId)" }
}

/// Pure filter for eligible Fire Keeper places (tested directly in BonfireTests).
func eligibleFireKeeperPlaces(hubId: String, isOnline: Bool, role: String, hasLedger: Bool, fleet: Fleet,
                              showsMachine: (String) -> Bool = { _ in true }) -> [FireKeeperPlace] {
    guard isOnline, role == "owner", hasLedger else { return [] }
    return fleet.envs.values
        .filter { env in
            guard env.status == .online, env.hostKind == "runtime" else { return false }
            guard showsMachine(env.machineID) else { return false }
            // Local machine only (exclude chained hubs where machine.hubID is non-empty).
            if let m = fleet.machines[env.machineID], !m.hubID.isEmpty { return false }
            return true
        }
        .sorted { ($0.machineID, $0.envID) < ($1.machineID, $1.envID) }
        .map { env in
            let machineName = fleet.machines[env.machineID]?.name.trimmingCharacters(in: .whitespaces)
            let name = (machineName?.isEmpty == false ? machineName! : env.machineID)
            let label = env.envID == "native" || env.envID == "runtime" ? name : "\(name) · \(env.envID)"
            return FireKeeperPlace(hubId: hubId, machineId: env.machineID, envId: env.envID,
                                   label: label, hasLedgerCap: env.caps.contains("ledger"),
                                   hasSwapCap: env.caps.contains("fire_keeper_swap"))
        }
}

extension Hubs {
    /// Asks a hub; nil once done, else why not in a line. The demo's hub
    /// applies `edit` to its fleet instead.
    func ask(_ hubId: String, _ body: Envelope, demo edit: ((inout Fleet) -> Void)? = nil) async -> String? {
        guard let h = hub(hubId) else { return "没连上 Firelink" }
        if h.demo {
            edit?(&h.fleet)
            return nil
        }
        do {
            _ = try await h.link.call(body)
            return nil
        } catch let e as HubError {
            if let d = e.detail, case .refusal(let r)? = d.detail { return refusalText(r) }
            if e.code == "env_offline" { return "那台电脑离线了" }
            if e.code == "disconnected" { return "没连上 Firelink" }
            return plainReason(e) ?? (e.message.isEmpty ? e.code : e.message)
        } catch {
            return plainReason(error) ?? "再试一次"
        }
    }

    func setMuted(_ hubId: String, key: String, _ muted: Bool) async -> String? {
        await ask(hubId, .with { $0.setSessionMuted = .with { $0.session = SessionRef(key: key); $0.muted = muted } }) {
            $0.sessions[key]?.muted = muted
            if muted, $0.sessions[key]?.attention != .waitingOnYou { $0.sessions[key]?.attention = .quiet }
        }
    }

    func archive(_ hubId: String, key: String, _ archived: Bool) async -> String? {
        await ask(hubId, .with { $0.archiveSession = .with { $0.session = SessionRef(key: key); $0.archived = archived } }) {
            $0.sessions[key]?.archivedAtMs = archived ? nowMs() : 0
            $0.sessions[key]?.attention = archived ? .archived : .quiet
        }
    }

    /// Ends a leader and its workers ("解散队伍").
    func stopTeam(_ hubId: String, key: String) async -> String? {
        await ask(hubId, .with { $0.stopTeam = .with { $0.leader = SessionRef(key: key) } }) { f in
            let workers = f.sessions.values.filter { $0.parent.key == key }.map(\.ref.key)
            for k in workers + [key] {
                f.sessions[k]?.hostStatus = .notRunning
                f.sessions[k]?.state = .offline
                f.sessions[k]?.attention = .archived
            }
            f.sessions[key]?.doneAtMs = nowMs()
        }
    }

    /// The user takes a worker over from its leader.
    func takeOver(_ hubId: String, key: String) async -> String? {
        await ask(hubId, .with { $0.takeOver = .with { $0.session = SessionRef(key: key) } }) {
            $0.sessions[key]?.takenOver = true
            $0.sessions[key]?.attention = .quiet
        }
    }

    /// Sends words to a session as its page does, by `msgID`: the hub takes
    /// a retry with the same id once. Nil once it is there, else why not.
    func sendMessage(_ hubId: String, key: String, text: String, msgID: String) async -> String? {
        guard let h = hub(hubId) else { return "没连上 Firelink" }
        #if DEBUG
        if h.demo {
            // As the hub does: a plain question answered by a message is taken back.
            try? await Task.sleep(for: .milliseconds(400))
            if h.fleet.sessions[key]?.escalation.interactionID.isEmpty == true { h.fleet.sessions[key]?.clearEscalation() }
            h.fleet.sessions[key]?.attention = .running
            h.fleet.sessions[key]?.state = .working
            h.fleet.rev += 1
            return nil
        }
        #endif
        do {
            let r = try await h.link.call(.with {
                $0.sendMessage = .with { $0.session = SessionRef(key: key); $0.text = text; $0.clientMsgID = msgID }
            })
            if case .sendResult(let res) = r.body, res.delivery == .unknown {
                return "不确定有没有发出去，再点一次不会重发"
            }
            return nil
        } catch let e as HubError {
            if e.code == "disconnected" && !e.inFlight { return "连不上 Firelink，再点一次" }
            if let d = e.detail, case .refusal(let refusal)? = d.detail {
                if refusal.delivery == .unknown { return "不确定有没有发出去，再点一次不会重发" }
                return refusalText(refusal)
            }
            if e.inFlight { return "不确定有没有发出去，再点一次不会重发" }
            return plainReason(e) ?? (e.message.isEmpty ? e.code : e.message)
        } catch {
            return plainReason(error) ?? "再点一次"
        }
    }

    /// Resolves the canonical `project_id` to attach to `AskKeeper`:
    /// prefers an explicit non-empty `projectId`, otherwise matches the deepest canonical
    /// location on `(machineId, envId)` containing `cwd`, else a unique canonical project name.
    static func canonicalProjectId(
        in fleet: Fleet,
        hasLedger: Bool,
        projectId: String = "",
        project: String,
        machineId: String,
        envId: String,
        cwd: String
    ) -> String {
        if !projectId.isEmpty { return projectId }
        guard hasLedger || !fleet.projects.isEmpty else { return "" }

        let byPath = ProjectRemoval.deepestProjectId(
            in: fleet.projects,
            machineId: machineId,
            envId: envId,
            cwd: cwd
        )
        if !byPath.isEmpty { return byPath }

        let nameMatches = fleet.projects.values.filter { p in
            guard p.name == project else { return false }
            if machineId.isEmpty { return true }
            return p.locations.contains { $0.machineID == machineId && (envId.isEmpty || $0.envID == envId) }
        }
        return nameMatches.count == 1 ? nameMatches[0].id : ""
    }

    /// Tells a project's keeper something ("跟 Keeper 说"): the keeper's
    /// key once it has it, else why not.
    func askKeeper(_ hubId: String, project: String, projectId: String = "", machineId: String, envId: String, cwd: String,
                   text: String, requestID: String = UUID().uuidString) async -> Result<String, KeeperFailure> {
        await askKeeper(hubId, project: project, projectId: projectId, machineId: machineId, envId: envId, cwd: cwd, text: text, requestID: requestID) { h, body, timeout in
            try await h.link.call(body, timeout: timeout)
        }
    }

    func askKeeper(
        _ hubId: String,
        project: String,
        projectId: String = "",
        machineId: String,
        envId: String,
        cwd: String,
        text: String,
        requestID: String = UUID().uuidString,
        send: (Hub, Envelope, Duration) async throws -> Envelope
    ) async -> Result<String, KeeperFailure> {
        guard let h = hub(hubId) else { return .failure(KeeperFailure("没连上 Firelink")) }
        let resolvedId = Self.canonicalProjectId(
            in: h.fleet,
            hasLedger: h.hasLedger,
            projectId: projectId,
            project: project,
            machineId: machineId,
            envId: envId,
            cwd: cwd
        )
        #if DEBUG
        if h.demo {
            // As the hub does: find this project's keeper on the env (by project_id when canonical), else start one.
            if let k = h.fleet.sessions.values.first(where: { s in
                guard s.role == .keeper, s.hostStatus != .notRunning,
                      s.ref.machineID == machineId, s.ref.envID == envId else { return false }
                if !resolvedId.isEmpty { return s.projectID == resolvedId }
                return projectName(s) == project
            }) {
                // At work on the words now.
                try? await Task.sleep(for: .milliseconds(500))
                h.fleet.sessions[k.ref.key]?.brief.now = text
                h.fleet.sessions[k.ref.key]?.state = .working
                h.fleet.sessions[k.ref.key]?.hostStatus = .working
                h.fleet.sessions[k.ref.key]?.turnStartedAtMs = nowMs()
                h.fleet.rev += 1
                return .success(k.ref.key)
            }
            var k = DemoFleet.keeper(project: project, machineId: machineId, envId: envId, cwd: cwd, text: text)
            if !resolvedId.isEmpty {
                k.projectID = resolvedId
            }
            h.fleet.sessions[k.ref.key] = k
            h.fleet.rev += 1
            return .success(k.ref.key)
        }
        #endif
        do {
            let body = Envelope.with {
                $0.askKeeper = .with {
                    $0.requestID = requestID
                    $0.project = project
                    $0.machineID = machineId
                    $0.envID = envId
                    $0.cwd = cwd
                    $0.text = text
                    if !resolvedId.isEmpty {
                        $0.projectID = resolvedId
                    }
                }
            }
            let r = try await send(h, body, .seconds(60))
            guard case .keeperReply(let k)? = r.body else { return .failure(KeeperFailure("Firelink 没回话，再试一次")) }
            return .success(k.keeper.ref.key)
        } catch let e as HubError {
            if e.code == "disconnected" { return .failure(KeeperFailure("没连上 Firelink")) }
            if e.code == "env_offline" { return .failure(KeeperFailure("那台电脑离线了，换一台再说")) }
            return .failure(KeeperFailure(plainReason(e) ?? (e.message.isEmpty ? e.code : e.message)))
        } catch {
            return .failure(KeeperFailure(plainReason(error) ?? "再试一次"))
        }
    }

    func attentionRules(_ hubId: String) async -> Bonfire_V1_AttentionRules? {
        guard let h = hub(hubId) else { return nil }
        if h.demo { return .with { $0.archiveIdleHours = 24; $0.archiveTests = true; $0.escalateAfterMinutes = 10 } }
        guard let r = try? await h.link.call(.with { $0.getAttentionRules = .init() }),
              case .attentionRules(let rules)? = r.body else { return nil }
        return rules
    }

    func setAttentionRules(_ hubId: String, _ rules: Bonfire_V1_AttentionRules) async -> String? {
        await ask(hubId, .with { $0.attentionRules = rules })
    }
}

// MARK: - Boards and invites (docs/protocol.md §9.7, §11.11)

extension Hubs {
    /// Moves a card to another column of its board. The hub's next update
    /// puts it there, not this: the plugin says where it went.
    func moveCard(_ hubId: String, key: String, to column: String) async -> String? {
        await ask(hubId, .with { $0.moveCard = .with { $0.session = SessionRef(key: key); $0.column = column } }) {
            $0.sessions[key]?.boardColumn = column
            $0.sessions[key]?.updatedAtMs = nowMs()
        }
    }

    /// A pairing code for a new machine or device, with what to do with it.
    func createInvite(_ hubId: String, kind: Bonfire_V1_InviteKind, name: String,
                      limited: Bool = false) async -> Result<Bonfire_V1_Invite, KeeperFailure> {
        guard let h = hub(hubId) else { return .failure(KeeperFailure("没连上 Firelink")) }
        #if DEBUG
        if h.demo { return .success(demoInvite(h, kind: kind, name: name)) }
        #endif
        do {
            let r = try await h.link.call(.with {
                $0.createInvite = .with { $0.kind = kind; $0.name = name; $0.limited = limited }
            })
            guard case .invite(let inv)? = r.body else { return .failure(KeeperFailure("Firelink 没回话，再试一次")) }
            return .success(inv)
        } catch let e as HubError {
            switch e.code {
            case "disconnected": return .failure(KeeperFailure("没连上 Firelink"))
            case "rate_limited": return .failure(KeeperFailure("10 分钟里建的码太多了，过几分钟再试"))
            case "unsupported": return .failure(KeeperFailure("Firelink 的配置里没写 url，到 Firelink 上用 firelink kindle"))
            case "forbidden": return .failure(KeeperFailure("只有 owner 设备能添加"))
            default: return .failure(KeeperFailure(plainReason(e) ?? (e.message.isEmpty ? e.code : e.message)))
            }
        } catch {
            return .failure(KeeperFailure(plainReason(error) ?? "再试一次"))
        }
    }

    #if DEBUG
    /// The demo's code; a machine comes up a few seconds later, as if its
    /// command had been run.
    private func demoInvite(_ h: Hub, kind: Bonfire_V1_InviteKind, name: String) -> Bonfire_V1_Invite {
        let code = "K7Q2-9XMP"
        if kind == .machine {
            Task { [weak h] in
                try? await Task.sleep(for: .seconds(6))
                guard let h else { return }
                h.fleet = DemoFleet.joined(h.fleet, name: name)
            }
        }
        return .with {
            $0.code = code
            $0.expiresAtMs = nowMs() + 10 * 60_000
            if kind == .device {
                $0.link = "bonfire://kindle?hub=wss://hub.example.com&code=\(code)"
                $0.cli = "bonfire kindle -device https://hub.example.com \(code)"
            } else {
                $0.installSh = "curl -fsSL https://hub.example.com/v1/install/\(code) | sh"
                $0.installPs1 = "[Net.ServicePointManager]::SecurityProtocol='Tls12'; iex ((New-Object Net.WebClient).DownloadString('https://hub.example.com/v1/install/\(code).ps1'))"
                $0.cli = "bonfire kindle https://hub.example.com \(code)"
            }
        }
    }
    #endif
}

struct KeeperFailure: Error, Equatable {
    let text: String
    init(_ text: String) { self.text = text }
}

// MARK: - Ledger L3: canonical projects, Fire Keeper, and handoffs (docs/protocol.md §5.9)

extension Hubs {
    /// Whether any paired hub (or the specified hub) advertises `ledger`.
    var hasLedger: Bool { hubs.contains(where: \.hasLedger) }
    func hasLedger(in hubId: String?) -> Bool {
        guard let hubId else { return hasLedger }
        return hub(hubId)?.hasLedger ?? false
    }

    /// Whether any paired hub (or the specified hub) has `ledger` and this device is `owner`.
    var canStartFireKeeper: Bool { hubs.contains(where: \.canManageProjects) }
    func canStartFireKeeper(in hubId: String?) -> Bool {
        guard let hubId else { return canStartFireKeeper }
        return hub(hubId)?.canManageProjects ?? false
    }

    /// Online local runtime environments eligible to start a Fire Keeper (scoped when `hubId != nil`).
    func fireKeeperPlaces(in hubId: String? = nil) -> [FireKeeperPlace] {
        let targetHubs = hubId.flatMap { hub($0).map { [$0] } } ?? hubs
        return targetHubs.flatMap { h in
            eligibleFireKeeperPlaces(hubId: h.id, isOnline: h.demo ? !h.debugOffline : h.status.isOnline,
                                     role: h.account.role, hasLedger: h.hasLedger, fleet: h.fleet) {
                shows(h, machineID: $0)
            }
        }
    }

    /// The most recently updated ended Fire Keeper session (scoped when `hubId != nil`).
    func endedFireKeeper(in hubId: String? = nil, _ fleet: (Hub) -> Fleet = { $0.fleet }) -> HubSession? {
        listed(hubId: hubId, fleet)
            .filter { $0.session.isFireKeeper && !$0.running }
            .max { $0.session.updatedAtMs < $1.session.updatedAtMs }
    }

    /// Projects across all hubs or strictly within `hubId` (docs/layout.md §12.7, docs/spaces.md §3.1).
    func projects(hubId: String? = nil, _ fleet: (Hub) -> Fleet = { $0.fleet }) -> [Project] {
        let targetHubs = hubId.flatMap { hub($0).map { [$0] } } ?? hubs
        let allSessions = listed(hubId: hubId, fleet).filter { !$0.session.isFireKeeper }
        let byHub = Dictionary(grouping: allSessions, by: \.hubId)
        let inputs = targetHubs.map { h -> Projects.HubInput in
            let f = fleet(h)
            return Projects.HubInput(
                hubId: h.id,
                hasLedger: h.hasLedger,
                projects: f.projects,
                machines: f.machines,
                sessions: byHub[h.id] ?? []
            )
        }
        return Projects.groupCanonical(inputs)
    }

    /// Outcome of resolving a project route `(hubId, projectId, name)` for display.
    enum ProjectRouteResolution {
        case found(Project)
        /// An explicit canonical `projectId` was requested, its hub's fleet has loaded with
        /// `ledger`, and that ID is absent (for example after project removal). Callers must
        /// navigate back instead of resolving another project with the same name.
        case missingExplicit(hubId: String, projectId: String)
        case notFound
    }

    /// Resolves a project route for `HProjectPage` and `ProjectPage`.
    /// When `projectId` is explicit and non-empty, matches ONLY by ID (never falling back to
    /// `name`) and reports `.missingExplicit` once the target ledger hub's fleet has loaded.
    func resolveProjectRoute(
        hubId: String?,
        projectId: String?,
        name: String,
        fleet: (Hub) -> Fleet = { $0.fleet }
    ) -> ProjectRouteResolution {
        let all = projects(hubId: hubId, fleet)
        let explicitId = projectId?.trimmingCharacters(in: .whitespacesAndNewlines)
        if let explicitId, !explicitId.isEmpty {
            if let match = all.first(where: { $0.projectId == explicitId }) {
                return .found(match)
            }
            if let hubId, !hubId.isEmpty {
                if let h = hub(hubId), h.fleetLoaded, h.hasLedger, fleet(h).projects[explicitId] == nil {
                    return .missingExplicit(hubId: h.id, projectId: explicitId)
                }
                return .notFound
            }
            let ledgerHubs = hubs.filter(\.hasLedger)
            if !ledgerHubs.isEmpty,
               ledgerHubs.allSatisfy(\.fleetLoaded),
               ledgerHubs.allSatisfy({ fleet($0).projects[explicitId] == nil }),
               let targetHubId = activeHub?.id ?? ledgerHubs.first?.id {
                return .missingExplicit(hubId: targetHubId, projectId: explicitId)
            }
            return .notFound
        }
        if let match = all.first(where: { $0.name == name }) {
            return .found(match)
        }
        return .notFound
    }

    /// Resolves a canonical project by explicit `(hubId, projectId)`.
    /// Falls back to matching by `name` ONLY when `projectId` is nil or empty (never resolving
    /// a missing/removed explicit `projectId` to another project with the same name).
    /// When `hubId` is specified, only that hub is inspected so same-named projects never cross spaces.
    func resolveCanonicalProject(hubId: String?, projectId: String?, name: String,
                                 fleet: (Hub) -> Fleet = { $0.fleet }) -> (hub: Hub, project: HubProject)? {
        let explicitId = projectId?.trimmingCharacters(in: .whitespacesAndNewlines)
        if let explicitId, !explicitId.isEmpty {
            if let hubId, !hubId.isEmpty {
                guard let h = hub(hubId), h.hasLedger else { return nil }
                return fleet(h).projects[explicitId].map { (h, $0) }
            }
            for h in hubs where h.hasLedger {
                if let p = fleet(h).projects[explicitId] {
                    return (h, p)
                }
            }
            return nil
        }
        guard !name.isEmpty else { return nil }
        if let hubId, !hubId.isEmpty {
            guard let h = hub(hubId), h.hasLedger else { return nil }
            return fleet(h).projects.values.first(where: { $0.name == name }).map { (h, $0) }
        }
        for h in hubs where h.hasLedger {
            if let p = fleet(h).projects.values.first(where: { $0.name == name }) {
                return (h, p)
            }
        }
        return nil
    }

    /// True when this canonical project's hub allows the owner to remove it.
    func canRemoveProject(_ project: Project) -> Bool {
        guard project.isCanonical, let hubId = project.hubId, let h = hub(hubId) else { return false }
        return h.canRemoveProjects
    }

    /// Removes a canonical project from the list (owner only, `RemoveProject`). Returns nil or an error line.
    func removeProject(_ hubId: String, projectId: String) async -> String? {
        await removeProjectResult(hubId, projectId: projectId).error
    }

    /// Removes a canonical project and distinguishes definite errors from uncertain timeout/in-flight outcomes.
    func removeProjectResult(_ hubId: String, projectId: String) async -> (error: String?, maybeDone: Bool) {
        await removeProjectResult(hubId, projectId: projectId) { h, body, timeout in
            guard h.status.isOnline else { throw HubError.disconnected }
            return try await h.link.call(body, timeout: timeout)
        }
    }

    func removeProjectResult(
        _ hubId: String,
        projectId: String,
        send: (Hub, Envelope, Duration) async throws -> Envelope
    ) async -> (error: String?, maybeDone: Bool) {
        let pid = projectId.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !pid.isEmpty else { return ("没移除成：这个项目已经不在了", false) }
        guard let h = hub(hubId) else { return ("没移除成：没连上 Firelink", false) }
        #if DEBUG
        if h.demo {
            if h.debugOffline { return ("没移除成：没连上 Firelink", false) }
            guard h.account.role == "owner", h.demoTeams else {
                return ("没移除成：只有 owner 设备能移除项目", false)
            }
            guard let removed = DemoFleet.removeProject(&h.fleet, projectId: pid) else {
                return ("没移除成：这个项目已经不在了", false)
            }
            h.demoArchivedProjects[pid] = removed
            h.fleet.rev += 1
            return (nil, false)
        }
        #endif
        do {
            _ = try await send(h, .with {
                $0.removeProject = .with { $0.projectID = pid }
            }, HubLink.callTimeout)
            _ = ProjectRemoval.applyRemoval(&h.fleet, projectId: pid)
            return (nil, false)
        } catch {
            let mapped = ProjectRemoval.errorMessage(error)
            return (mapped.text, mapped.maybeDone)
        }
    }

    /// Renames a canonical project (owner only, `RenameProject`). Returns nil or an error line.
    func renameProject(_ hubId: String, projectId: String, name raw: String) async -> String? {
        let name = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !name.isEmpty else { return "项目名不能为空" }
        guard name.count <= 128 else { return "项目名最多 128 字" }
        guard let h = hub(hubId) else { return "没连上 Firelink" }
        #if DEBUG
        if h.demo {
            h.fleet.projects[projectId]?.name = name
            h.fleet.rev += 1
            return nil
        }
        #endif
        guard h.status.isOnline else { return "没连上 Firelink" }
        do {
            _ = try await h.link.call(.with {
                $0.renameProject = .with { $0.projectID = projectId; $0.name = name }
            })
            return nil
        } catch {
            return ledgerErrorText(error, fallback: "没改名成，再试一次")
        }
    }

    /// Merges `sourceId` into `targetId` (owner only, `MergeProjects`). Returns nil or an error line.
    func mergeProjects(_ hubId: String, sourceId: String, targetId: String) async -> String? {
        guard sourceId != targetId else { return "不能合并到同一个项目" }
        guard let h = hub(hubId) else { return "没连上 Firelink" }
        #if DEBUG
        if h.demo {
            if let src = h.fleet.projects.removeValue(forKey: sourceId),
               var dst = h.fleet.projects[targetId] {
                var seen = Set(dst.locations.map { "\($0.machineID)/\($0.envID)/\($0.dir)" })
                for loc in src.locations where seen.insert("\(loc.machineID)/\(loc.envID)/\(loc.dir)").inserted {
                    dst.locations.append(loc)
                }
                h.fleet.projects[targetId] = dst
                for (k, var s) in h.fleet.sessions where s.projectID == sourceId {
                    s.projectID = targetId
                    h.fleet.sessions[k] = s
                }
                for (k, var t) in h.fleet.tasks where t.projectID == sourceId {
                    t.projectID = targetId
                    h.fleet.tasks[k] = t
                }
                h.demoLedger.merge(sourceId: sourceId, into: targetId)
                h.fleet.rev += 1
            }
            return nil
        }
        #endif
        guard h.status.isOnline else { return "没连上 Firelink" }
        do {
            _ = try await h.link.call(.with {
                $0.mergeProjects = .with { $0.sourceID = sourceId; $0.targetID = targetId }
            })
            return nil
        } catch {
            return ledgerErrorText(error, fallback: "没合并成，再试一次")
        }
    }

    /// Confirms a Fire Keeper `DRAFT` handoff (`ConfirmHandoff`, owner only).
    /// Returns `(handoff, error, maybeSent)`. On timeout/disconnect, `maybeSent == true`
    /// so the UI tells the user it may have been delivered without auto-retrying (ui-guidelines 5.7).
    func confirmHandoff(_ hubId: String, handoffId: String) async -> (handoff: HubHandoff?, error: String?, maybeSent: Bool) {
        guard let h = hub(hubId) else { return (nil, "没连上 Firelink", false) }
        #if DEBUG
        if h.demo {
            try? await Task.sleep(for: .milliseconds(500))
            for (k, var s) in h.fleet.sessions where s.isFireKeeper {
                if let i = s.handoffs.firstIndex(where: { $0.id == handoffId }) {
                    guard s.handoffs[i].state == .draft else { return (s.handoffs[i], nil, false) }
                    s.handoffs[i].state = .sent
                    let pid = s.handoffs[i].projectID
                    if let smith = h.fleet.sessions.values.first(where: { $0.role == .keeper && $0.projectID == pid && $0.hostStatus != .notRunning && $0.hostStatus != .paneUnverified }) {
                        s.handoffs[i].smith = smith.ref
                    }
                    let updated = s.handoffs[i]
                    h.fleet.sessions[k] = s
                    h.fleet.rev += 1
                    return (updated, nil, false)
                }
            }
            return (nil, "这条转交不在了", false)
        }
        #endif
        guard h.status.isOnline else { return (nil, "没连上 Firelink", false) }
        do {
            let reply = try await h.link.call(.with {
                $0.confirmHandoff = .with { $0.handoffID = handoffId }
            }, timeout: .seconds(60))
            if case .handoff(let handoff) = reply.body {
                return (handoff, nil, false)
            }
            return (nil, nil, false)
        } catch let e as HubError {
            if e.code == "timeout" || e.code == "disconnected" {
                return (nil, "可能已经发出去了，先看看对话里有没有", true)
            }
            return (nil, ledgerErrorText(e, fallback: "没交成"), false)
        } catch {
            return (nil, plainReason(error) ?? "没交成", false)
        }
    }

    /// Requests a hub-owned Fire Keeper replacement. Progress arrives on its subscription.
    func swapFireKeeper(_ request: Bonfire_V1_SwapFireKeeper, in hubId: String) async -> String? {
        guard let h = hub(hubId), h.canSwapFireKeeper else { return "没连上支持换 agent 的 Firelink" }
        #if DEBUG
        if h.demo { return "演示中无法换 agent" }
        #endif
        let before = h.fireKeeperSwap
        do {
            _ = try await h.link.call(.with { $0.swapFireKeeper = request })
            if h.fireKeeperSwap == before { h.fireKeeperSwapPending = "正在准备换 agent…" }
            return nil
        } catch let error as HubError where error.inFlight {
            if h.fireKeeperSwap == before { h.fireKeeperSwapPending = "可能已经开始换 agent，请查看当前进度" }
            return nil
        } catch {
            return ledgerErrorText(error, fallback: "没开始换 agent")
        }
    }

    /// Starts a new Fire Keeper session (`StartSession` with `role = .fireKeeper`, owner only).
    func startFireKeeper(_ hubId: String, machineId: String, envId: String, launcher: String, cwd: String) async -> (session: SessionSummary?, error: String?, conflict: Bool) {
        guard let h = hub(hubId) else { return (nil, "没连上 Firelink", false) }
        #if DEBUG
        if h.demo {
            try? await Task.sleep(for: .milliseconds(450))
            let ref = SessionRef.with { $0.machineID = machineId; $0.envID = envId; $0.sessionID = fireKeeperSessionID }
            let fk = SessionSummary.with {
                $0.ref = ref
                $0.agent = launcher.contains("codex") ? "codex" : "claude"
                $0.model = "claude-opus-5-5"
                $0.title = "Fire Keeper"
                $0.cwd = cwd.isEmpty ? "/home/me/.bonfire/fire-keeper" : cwd
                $0.state = .idle
                $0.attention = .quiet
                $0.role = .fireKeeper
                $0.hostStatus = .idle
                $0.updatedAtMs = nowMs()
                $0.seenAtMs = nowMs()
            }
            h.fleet.sessions[ref.key] = fk
            h.fleet.rev += 1
            return (fk, nil, false)
        }
        #endif
        guard h.status.isOnline else { return (nil, "没连上 Firelink", false) }
        do {
            let reply = try await h.link.call(.with {
                $0.startSession = .with {
                    $0.requestID = UUID().uuidString
                    $0.machineID = machineId
                    $0.envID = envId
                    $0.launcher = launcher
                    $0.cwd = cwd.trimmingCharacters(in: .whitespacesAndNewlines)
                    $0.role = .fireKeeper
                }
            }, timeout: .seconds(60))
            if case .sessionSummary(let s) = reply.body {
                return (s, nil, false)
            }
            return (nil, nil, false)
        } catch let e as HubError where e.code == "conflict" {
            return (nil, nil, true)
        } catch {
            return (nil, ledgerErrorText(error, fallback: "没开启成，再试一次"), false)
        }
    }

    // MARK: - Add Project (docs/ledger.md §2, docs/protocol.md §5.9)

    /// Online environments eligible to browse and add projects from (`Env.caps` lists `"folders"`).
    /// Machine-first Add Project targets (spec R2/R3): one row per visible
    /// online machine targeting its runtime env (which advertises folders),
    /// plus folder-capable plugin envs; machines without a usable runtime
    /// come back as disabled `missingRuntime` rows.
    func addProjectPicks(in hubId: String? = nil) -> [MachinePick] {
        let targetHubs = hubId.flatMap { hub($0).map { [$0] } } ?? hubs
        return targetHubs.flatMap { h in
            MachinePicks.addProjectPicks(
                hubId: h.id,
                isHubOnline: h.demo ? !h.debugOffline : h.status.isOnline,
                role: h.account.role,
                hasAddProject: h.hasAddProject,
                fleet: h.fleet
            ) { shows(h, machineID: $0) }
        }
    }

    /// True when the scoped hub (or any hub) allows adding a project and has
    /// at least one visible machine target. Rows for machines without a usable
    /// runtime are included so the sheet can show the R3 enable guidance
    /// instead of hiding the entry (review #7).
    func canAddProject(in hubId: String?) -> Bool {
        !addProjectPicks(in: hubId).isEmpty
    }

    /// Lists suggested folders or subfolder completions on an environment (`BrowseFolders`).
    func browseFolders(
        _ hubId: String,
        machineId: String,
        envId: String,
        path: String,
        query: String,
        limit: UInt32 = 50
    ) async -> (list: Bonfire_V1_FolderList?, error: String?) {
        guard let h = hub(hubId) else { return (nil, "没连上 Firelink") }
        #if DEBUG
        if h.demo {
            return (DemoFleet.browseFolders(h.fleet, machineId: machineId, envId: envId, path: path, query: query, limit: limit), nil)
        }
        #endif
        guard h.status.isOnline else { return (nil, "没连上 Firelink") }
        do {
            let reply = try await h.link.call(.with {
                $0.browseFolders = .with {
                    $0.machineID = machineId
                    $0.envID = envId
                    $0.path = path
                    $0.query = query
                    $0.limit = limit
                }
            }, timeout: .seconds(20))
            guard case .folderList(let list) = reply.body else {
                return (nil, "Firelink 没返回目录列表")
            }
            return (list, nil)
        } catch let e as HubError {
            switch e.code {
            case "not_found": return (nil, "找不到这个文件夹")
            case "forbidden": return (nil, "这台电脑的设置不允许访问这个文件夹")
            case "env_offline": return (nil, "这台电脑现在不在线")
            case "unsupported": return (nil, "这台电脑或 Firelink 还不支持添加项目")
            case "disconnected": return (nil, "没连上 Firelink")
            default:
                let reason = plainReason(e) ?? (e.message.isEmpty ? e.code : e.message)
                return (nil, "没读到目录：\(reason)")
            }
        } catch {
            return (nil, "没读到目录：\(plainReason(error) ?? "再试一次")")
        }
    }

    /// Adds a folder on an environment as a project (`AddProject`), returning the created/existing project.
    func addProject(
        _ hubId: String,
        machineId: String,
        envId: String,
        dir: String
    ) async -> (project: HubProject?, error: String?, maybeDone: Bool) {
        guard let h = hub(hubId) else { return (nil, "没连上 Firelink", false) }
        #if DEBUG
        if h.demo {
            try? await Task.sleep(for: .milliseconds(350))
            let cleanDir = ProjectRemoval.stripTrailingSeparator(dir)
            if let archived = h.demoArchivedProjects.values.first(where: { p in
                p.locations.contains {
                    $0.machineID == machineId && $0.envID == envId && ProjectRemoval.stripTrailingSeparator($0.dir) == cleanDir
                }
            }) {
                h.demoArchivedProjects[archived.id] = nil
                DemoFleet.restoreProject(&h.fleet, project: archived)
                h.fleet.rev += 1
                return (archived, nil, false)
            }
            let proj = DemoFleet.addProject(&h.fleet, machineId: machineId, envId: envId, dir: dir)
            h.fleet.rev += 1
            return (proj, nil, false)
        }
        #endif
        guard h.status.isOnline else { return (nil, "没连上 Firelink", false) }
        do {
            let reply = try await h.link.call(.with {
                $0.addProject = .with {
                    $0.machineID = machineId
                    $0.envID = envId
                    $0.dir = dir
                }
            }, timeout: .seconds(30))
            guard case .project(let proj) = reply.body else {
                return (nil, "没加成：Firelink 没回项目信息", false)
            }
            h.fleet.projects[proj.id] = proj
            return (proj, nil, false)
        } catch {
            let mapped = AddProjectDisplay.errorMessage(error)
            return (nil, mapped.text, mapped.maybeDone)
        }
    }
}
