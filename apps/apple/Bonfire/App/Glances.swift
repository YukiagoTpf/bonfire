import ActivityKit
import Foundation
import Observation
import UIKit
import WidgetKit

/// The fleet at a glance outside the app (docs/m4.md): the snapshot the
/// home screen's widgets read, and the phone's one Live Activity on the
/// lock screen and in the Dynamic Island. In the foreground the app keeps
/// the activity itself, from all its hubs; in the background one hub does,
/// by push (docs/protocol.md §13.5).
final class Glances {
    private let hubs: Hubs
    private let settings: PushSettings
    private let authorization = ActivityAuthorizationInfo()
    private var foreground = false

    /// What needed you at the last change: a new one shows at once.
    private var needs: Set<String> = []
    private var pending: Task<Void, Never>?
    private var idleEnd: Task<Void, Never>?
    private var activityChanges: Task<Void, Never>?
    private var snapshot: GlanceSnapshot?
    /// The hubs paired, to tell new ones the tokens.
    private var paired: [String] = []

    /// The tokens the driving hub pushes to, in hex: one to start an
    /// activity, one to update the activity running.
    private var startToken: String?
    private var updateToken: String?
    private var tokenOf: String?
    private var watched: Set<String> = []

    /// Changes other than a new card wait this long for more (docs/ui-research.md R22).
    static let coalesce: Duration = .milliseconds(2500)
    /// All quiet this long: the activity ends.
    static let idle: Duration = .seconds(5 * 60)
    /// Not told anything for this long, the activity shows as out of date.
    static let staleAfter: TimeInterval = 30 * 60
    static let activityTop = 3
    static let widgetTop = 8

    /// The hub that keeps the activity while the app is in the background:
    /// the first that can, kept until it goes away. One only: two would
    /// overwrite each other's glance (docs/protocol.md §13.5).
    private var driver: String? {
        get { UserDefaults.standard.string(forKey: "liveActivity.driver") }
        set { UserDefaults.standard.set(newValue, forKey: "liveActivity.driver") }
    }

    init(hubs: Hubs, settings: PushSettings) {
        self.hubs = hubs
        self.settings = settings
        paired = hubs.hubs.map(\.id)
        settings.activitiesDenied = !authorization.areActivitiesEnabled
        for a in Activity<BonfireActivityAttributes>.activities { watch(a) }
        Task { [weak self] in
            for await a in Activity<BonfireActivityAttributes>.activityUpdates {
                self?.watch(a)
            }
        }
        Task { [weak self] in
            for await data in Activity<BonfireActivityAttributes>.pushToStartTokenUpdates {
                guard let self else { return }
                startToken = Self.hex(data)
                tokensChanged()
            }
        }
        Task { [weak self, authorization] in
            for await on in authorization.activityEnablementUpdates {
                guard let self else { return }
                settings.activitiesDenied = !on
                registerAll()
                if foreground { apply() }
            }
        }
        watchSetting()
        watchHubs()
    }

    // MARK: Changes

    /// A hub's fleet changed: a new card shows at once, the rest is
    /// gathered for a moment.
    func changed() {
        let now = needsKeys()
        let isNew = !now.isSubset(of: needs)
        needs = now
        if isNew {
            pending?.cancel()
            pending = nil
            apply()
            return
        }
        guard pending == nil else { return }
        pending = Task { [weak self] in
            try? await Task.sleep(for: Self.coalesce)
            guard !Task.isCancelled, let self else { return }
            pending = nil
            apply()
        }
    }

    /// To the foreground: the app keeps the activity. To the background:
    /// the activity shows how things stand as the app leaves, and the
    /// driving hub takes over; without one, a quiet activity ends.
    func setForeground(_ fg: Bool) {
        foreground = fg
        pending?.cancel()
        pending = nil
        if fg {
            for a in Activity<BonfireActivityAttributes>.activities { watch(a) }
            registerAll()
            apply()
            return
        }
        idleEnd?.cancel()
        idleEnd = nil
        writeSnapshot(force: true)
        let g = Glance.of(hubs.hubs, top: Self.activityTop)
        let driven = driver.flatMap { hubs.hub($0) } != nil
        queueActivity {
            await $0.updateActivity(g)
            if !driven && !g.isActive { await $0.endAll() }
        }
    }

    private func apply() {
        writeSnapshot()
        guard foreground else { return }
        let g = Glance.of(hubs.hubs, top: Self.activityTop)
        queueActivity { await $0.updateActivity(g) }
    }

    /// Changes the activity after the changes before: two at once could
    /// both start one.
    private func queueActivity(_ change: @escaping (Glances) async -> Void) {
        let before = activityChanges
        activityChanges = Task { [weak self] in
            await before?.value
            if let self { await change(self) }
        }
    }

    /// Cards and sessions that need you, on hubs in reach.
    private func needsKeys() -> Set<String> {
        var keys = Set<String>()
        for h in hubs.hubs where !h.isStale {
            for ix in h.fleet.pending where h.fleet.sessions[ix.session.key]?.hostStatus != .paneUnverified {
                keys.insert("\(h.id)|i:\(ix.id)")
            }
            for s in h.fleet.sessions.values where s.hostStatus != .paneUnverified && s.state == .needsYou {
                keys.insert("\(h.id)|s:\(s.ref.key)")
            }
        }
        return keys
    }

    private func watchSetting() {
        withObservationTracking {
            _ = settings.liveActivity
        } onChange: { [weak self] in
            Task { @MainActor [weak self] in
                guard let self else { return }
                registerAll()
                if foreground { apply() }
                watchSetting()
            }
        }
    }

    /// Hubs paired or removed, or in reach or not.
    private func watchHubs() {
        withObservationTracking {
            _ = hubs.hubs.map { "\($0.id)\($0.isStale)" }
        } onChange: { [weak self] in
            Task { @MainActor [weak self] in
                guard let self else { return }
                changed()
                if paired != hubs.hubs.map(\.id) {
                    paired = hubs.hubs.map(\.id)
                    if let d = driver, hubs.hub(d) == nil { driver = nil }
                    registerAll()
                }
                watchHubs()
            }
        }
    }

    // MARK: Widgets

    /// Writes what the widgets show when it changed (or the app leaves:
    /// they say as of when), and has them reload.
    private func writeSnapshot(force: Bool = false) {
        let s = GlanceSnapshot(glance: .of(hubs.hubs, top: Self.widgetTop), at: Int64(Date.now.timeIntervalSince1970),
                               partial: hubs.hubs.contains(where: \.isStale), unpaired: hubs.hubs.isEmpty)
        var was = snapshot
        was?.at = s.at
        guard force || s != was else { return }
        snapshot = s
        if !GlanceStore.write(s) {
            appLog.error("widget snapshot not written")
            return
        }
        WidgetCenter.shared.reloadTimelines(ofKind: GlanceStore.widgetKind)
    }

    // MARK: Live Activity

    private var enabled: Bool { settings.liveActivity && authorization.areActivitiesEnabled }

    private var running: [Activity<BonfireActivityAttributes>] {
        Activity<BonfireActivityAttributes>.activities.filter { $0.activityState == .active || $0.activityState == .stale }
    }

    /// Shows the glance: in the activity there is, else in a new one if
    /// something works or needs you. One only. It ends a while after all
    /// went quiet.
    private func updateActivity(_ g: Glance) async {
        guard enabled else {
            await endAll()
            return
        }
        let r = await ActivityCalls.show(g, staleDate: Date.now.addingTimeInterval(Self.staleAfter), start: g.isActive && foreground)
        if let id = r.started, let a = Activity<BonfireActivityAttributes>.activities.first(where: { $0.id == id }) { watch(a) }
        if let why = r.failed { appLog.error("live activity not started: \(why, privacy: .public)") }
        if g.isActive || !r.shown || !foreground {
            idleEnd?.cancel()
            idleEnd = nil
        } else if idleEnd == nil {
            idleEnd = Task { [weak self] in
                try? await Task.sleep(for: Self.idle)
                guard !Task.isCancelled, let self else { return }
                idleEnd = nil
                if !Glance.of(hubs.hubs, top: 0).isActive { await endAll() }
            }
        }
    }

    private func endAll() async {
        await ActivityCalls.endAll()
    }

    /// Follows an activity's token for its hub, and its end.
    private func watch(_ a: Activity<BonfireActivityAttributes>) {
        guard watched.insert(a.id).inserted else { return }
        let id = a.id
        Task { [weak self] in
            for await data in a.pushTokenUpdates {
                guard let self else { return }
                (updateToken, tokenOf) = (Self.hex(data), id)
                tokensChanged()
            }
        }
        Task { [weak self] in
            for await st in a.activityStateUpdates where st == .ended || st == .dismissed {
                guard let self else { return }
                watched.remove(id)
                if tokenOf == id { (updateToken, tokenOf) = (nil, nil) }
                registerAll()
                return
            }
        }
    }

    // MARK: Hubs

    /// Tells a hub the tokens if it drives the activity, else that it does
    /// not (docs/protocol.md §13.5). Runs whenever the hub connects.
    func register(_ link: HubLink) async {
        guard case .online(let w) = link.status else { return }
        guard w.capabilities.contains("live_activity") else {
            if driver == w.hubID { driver = nil }
            return
        }
        if driver == nil || hubs.hub(driver ?? "") == nil { driver = w.hubID }
        let mine = driver == w.hubID && enabled
        let (start, update, on) = (startToken ?? "", updateToken ?? "", !running.isEmpty)
        _ = try? await link.call(.with {
            $0.registerLiveActivity = .with {
                $0.appID = Bundle.main.bundleIdentifier ?? ""
                $0.sandbox = AppDelegate.sandbox
                if mine {
                    $0.startToken = start
                    $0.updateToken = update
                    $0.running = on
                }
            }
        })
    }

    private func registerAll() {
        for h in hubs.hubs where h.status.isOnline {
            Task { await register(h.link) }
        }
    }

    /// A token came. In the background (a hub started the activity and the
    /// system woke the app for its token), connects the driving hub just
    /// long enough to tell it.
    private func tokensChanged() {
        registerAll()
        guard UIApplication.shared.applicationState == .background, let d = driver, let hub = hubs.hub(d),
              !hub.status.isOnline, let link = hubs.connect(d) else { return }
        let task = UIApplication.shared.beginBackgroundTask(withName: "bonfire.activity", expirationHandler: nil)
        Task {
            for _ in 0..<50 where !link.status.isOnline {
                try? await Task.sleep(for: .milliseconds(200))
            }
            await register(link)
            if UIApplication.shared.applicationState == .background { hubs.suspendLinks() }
            UIApplication.shared.endBackgroundTask(task)
        }
    }

    private static func hex(_ data: Data) -> String {
        data.map { String(format: "%02x", $0) }.joined()
    }
}

/// ActivityKit's calls, off the main actor: its activities are not
/// Sendable, so they are looked up and changed in one place.
private nonisolated enum ActivityCalls {
    struct Shown: Sendable {
        /// An activity shows the glance.
        var shown = false
        /// The id of one started now.
        var started: String?
        var failed: String?
    }

    /// Puts the glance in the running activity, ending any other; with
    /// start, in a new one if none runs.
    @concurrent static func show(_ g: Glance, staleDate: Date, start: Bool) async -> Shown {
        let all = Activity<BonfireActivityAttributes>.activities.filter { $0.activityState == .active || $0.activityState == .stale }
        for extra in all.dropFirst() { await extra.end(nil, dismissalPolicy: .immediate) }
        let content = ActivityContent(state: g, staleDate: staleDate)
        if let a = all.first {
            if a.content.state != g || a.activityState == .stale { await a.update(content) }
            return Shown(shown: true)
        }
        guard start else { return Shown() }
        do {
            // With a token, so that a hub keeps it in the background.
            let a = try Activity.request(attributes: BonfireActivityAttributes(), content: content, pushType: .token)
            return Shown(shown: true, started: a.id)
        } catch {
            return Shown(failed: error.localizedDescription)
        }
    }

    @concurrent static func endAll() async {
        for a in Activity<BonfireActivityAttributes>.activities where a.activityState == .active || a.activityState == .stale {
            await a.end(nil, dismissalPolicy: .immediate)
        }
    }
}

extension Glance {
    /// Sums up the hubs in reach (docs/protocol.md §13.5), as a hub sums up
    /// its own: counts by state and the top most pressing sessions. A hub
    /// out of reach is left out: its states are not known (F16).
    static func of(_ hubs: [Hub], top: Int) -> Glance {
        of(hubs.filter { !$0.isStale }.map { ($0.id, $0.fleet) }, top: top)
    }

    /// App icon badge count across all connected hubs (excludes `.paneUnverified` sessions, F19).
    static func appBadgeCount(_ hubs: [Hub]) -> Int {
        appBadgeCount(hubs.filter { !$0.isStale }.map { ($0.id, $0.fleet) })
    }

    /// Pure app icon badge count from non-stale fleets, strictly excluding `.paneUnverified` sessions.
    static func appBadgeCount(_ fleets: [(hub: String, fleet: Fleet)]) -> Int {
        of(fleets, top: 0).needsYou
    }

    static func of(_ fleets: [(hub: String, fleet: Fleet)], top: Int) -> Glance {
        var g = Glance()
        var all: [GlanceSession] = []
        for (hub, f) in fleets {
            // Each session's oldest card.
            var cards: [String: Interaction] = [:]
            for ix in f.pending where cards[ix.session.key] == nil { cards[ix.session.key] = ix }
            for s in f.sessions.values where s.hostStatus != .paneUnverified {
                var e = GlanceSession(hub: hub, session: s.ref.key, title: clip(s.displayTitle, 60),
                                      machine: f.machines[s.ref.machineID]?.name ?? "", agent: s.agent)
                switch s.state {
                case .needsYou:
                    g.needsYou += 1
                    (e.state, e.since) = (GlanceKind.needsYou.rawValue, s.updatedAtMs)
                    if let c = cards[s.ref.key] {
                        (e.card, e.text) = c.glance
                        e.since = c.createdAtMs
                    }
                case .working:
                    g.working += 1
                    (e.state, e.tool, e.text) = (GlanceKind.working.rawValue, toolWord(s.activityKind), s.activity)
                    e.since = [s.turnStartedAtMs, s.activitySinceMs, s.updatedAtMs].first { $0 > 0 } ?? 0
                case .unread:
                    g.unseen += 1
                    (e.state, e.text) = (GlanceKind.unseen.rawValue, preview(s.lastText))
                    e.since = s.lastTurnEndedAtMs > 0 ? s.lastTurnEndedAtMs : s.updatedAtMs
                default:
                    continue
                }
                (e.text, e.since) = (clip(e.text, 80), e.since / 1000)
                all.append(e)
            }
        }
        g.sessions = Array(rank(all).prefix(top))
        return g
    }

    private static func clip(_ s: String, _ n: Int) -> String {
        s.count <= n ? s : String(s.prefix(n - 1)) + "…"
    }
}

extension Bonfire_V1_Interaction {
    /// The card's kind and what it asks, in one line.
    var glance: (kind: String, text: String) {
        switch content {
        case .question(let q): ("question", q.questions.first?.question ?? title)
        case .plan(let p): ("plan", preview(p.planMarkdown))
        case .permission(let p): ("permission", "\(p.toolName): \(p.summary)")
        case .dialog(let d): ("dialog", d.question)
        case .form(let f): ("form", [f.title, f.message].filter { !$0.isEmpty }.joined(separator: "：").nonEmpty ?? title)
        case nil: ("", title)
        }
    }
}

/// A tool kind as a glance names it ("run"), as the hub does.
func toolWord(_ k: ToolKind) -> String {
    switch k {
    case .unspecified: ""
    case .read: "read"
    case .edit: "edit"
    case .run: "run"
    case .search: "search"
    case .web: "web"
    case .agent: "agent"
    case .tasks: "tasks"
    default: "other"
    }
}
