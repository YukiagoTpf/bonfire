import Observation
import SwiftUI
import UIKit
import UserNotifications

/// The app delegate. It owns the hubs, so that a notification's button can
/// answer while the app is launched in the background, and handles pushes
/// (docs/protocol.md §13): the token, the buttons, taking down what was
/// handled elsewhere.
final class AppDelegate: NSObject, UIApplicationDelegate {
    let hubs = Hubs()
    let inbox = Inbox()
    let pushSettings = PushSettings()
    let updates = Updates()
    /// The hubs' persona images (docs/protocol.md §5.3).
    lazy var personas = Personas(hubs: hubs)
    /// The pictures of the sessions' repositories (docs/protocol.md §5.4).
    lazy var repoFaces = RepoFaces(hubs: hubs)
    /// The widgets' snapshot and the Live Activity (docs/m4.md).
    lazy var glances = Glances(hubs: hubs, settings: pushSettings)
    /// The APNs device token, in hex.
    private var token: String?
    private var tidying: [String: Task<Void, Never>] = [:]

    func application(_ application: UIApplication, didFinishLaunchingWithOptions launchOptions: [UIApplication.LaunchOptionsKey: Any]? = nil) -> Bool {
        let center = UNUserNotificationCenter.current()
        center.delegate = self
        // Knows the network by the first connection (docs/protocol.md §3.5).
        _ = NetworkWatch.shared
        // Keep the categories the extension made for cards still showing.
        center.getNotificationCategories { existing in
            var all = existing
            for c in PushContent.fixedCategories { all.update(with: c) }
            UNUserNotificationCenter.current().setNotificationCategories(all)
        }
        hubs.registerPush = { [weak self] link in await self?.register(link) }
        hubs.onFleet = { [weak self] hub in
            self?.tidy(hub)
            self?.glances.changed()
            self?.syncBadge()
        }
        hubs.onPairRequests = { [weak self] hub in
            self?.tidyPairRequests(hub)
        }
        // Follows the activity's tokens from launch: a hub that started one
        // wakes the app for its token.
        _ = glances
        application.registerForRemoteNotifications()
        return true
    }

    func application(_ application: UIApplication, didRegisterForRemoteNotificationsWithDeviceToken deviceToken: Data) {
        let t = deviceToken.map { String(format: "%02x", $0) }.joined()
        guard t != token else { return }
        token = t
        hubs.refreshPush()
    }

    func application(_ application: UIApplication, didFailToRegisterForRemoteNotificationsWithError error: Error) {
        appLog.error("no push token: \(error.localizedDescription, privacy: .public)")
    }

    /// A dismiss: the card or sign-in request was answered or went away.
    func application(_ application: UIApplication, didReceiveRemoteNotification userInfo: [AnyHashable: Any]) async -> UIBackgroundFetchResult {
        let d = PushContent.data(userInfo)
        guard d["kind"] == "dismiss", let ix = d["ix"], !ix.isEmpty else { return .noData }
        let dismissHub = PushContent.hubId(d)
        await remove(because: "dismiss push") { PushContent.matchesDismiss($0, ix: ix, dismissHub: dismissHub) }
        return .newData
    }

    /// Asks once to show notifications, then tells the hubs.
    func authorize() async {
        #if DEBUG
        // The demo's made-up hub sends nothing to be told of.
        if hubs.hubs.allSatisfy(\.demo) { return }
        #endif
        let center = UNUserNotificationCenter.current()
        if await center.notificationSettings().authorizationStatus == .notDetermined {
            _ = try? await center.requestAuthorization(options: [.alert, .sound, .badge])
        }
        pushSettings.denied = await center.notificationSettings().authorizationStatus == .denied
        hubs.refreshPush()
        syncBadge()
    }

    /// Keeps the app icon badge aligned with live non-hidden needs (excludes `.paneUnverified`, F19).
    func syncBadge() {
        #if DEBUG
        if hubs.hubs.allSatisfy(\.demo) { return }
        #endif
        let count = Glance.appBadgeCount(hubs.hubs)
        Task {
            try? await UNUserNotificationCenter.current().setBadgeCount(count)
        }
    }

    /// Tells a hub where this device gets pushes, or that it gets none: then
    /// the hub must not count on it to answer (docs/protocol.md §13.1).
    private func register(_ link: HubLink) async {
        // Live Activities are allowed apart from notifications.
        await glances.register(link)
        let status = await UNUserNotificationCenter.current().notificationSettings().authorizationStatus
        if status == .denied {
            _ = try? await link.call(.with { $0.unregisterPush = .init() })
            return
        }
        guard let token, status != .notDetermined else { return }
        _ = try? await link.call(.with {
            $0.registerPush = .with {
                $0.platform = .apns
                $0.token = token
                $0.appID = Bundle.main.bundleIdentifier ?? ""
                $0.sandbox = Self.sandbox
                $0.prefs = pushSettings.prefs
            }
        })
    }

    /// Development builds get their tokens from Apple's sandbox; the
    /// provisioning profile says which this is.
    static let sandbox: Bool = {
        #if targetEnvironment(simulator)
        return true
        #else
        guard let url = Bundle.main.url(forResource: "embedded", withExtension: "mobileprovision"),
              let data = try? Data(contentsOf: url),
              let start = data.range(of: Data("<?xml".utf8)),
              let end = data.range(of: Data("</plist>".utf8)),
              let plist = try? PropertyListSerialization.propertyList(from: data[start.lowerBound..<end.upperBound], format: nil) as? [String: Any],
              let entitlements = plist["Entitlements"] as? [String: Any]
        else { return false }
        return entitlements["aps-environment"] as? String == "development"
        #endif
    }()

    /// Takes down what a hub's fleet shows is handled: cards no longer
    /// pending, finished turns seen since. A session busy again, or a
    /// computer gone, leaves its notification up: nobody saw it (F11).
    /// Pushes skip a device in the foreground, so no dismiss comes for these.
    private func tidy(_ hub: Hub) {
        tidying[hub.id]?.cancel()
        tidying[hub.id] = Task { [weak hub] in
            try? await Task.sleep(for: .seconds(1))
            guard !Task.isCancelled, let hub else { return }
            await remove(because: "handled on hub \(hub.id)") { d in
                let targetHub = PushContent.hubId(d)
                if d["kind"] == "space_waiting", let targetHub {
                    if targetHub == hub.id, !hub.isStale {
                        return HHome(hubs.listed(hubId: hub.id)).asking == 0
                    }
                    if let linked = hub.fleet.linkedSpaces[targetHub] {
                        return linked.waitingCount == 0
                    }
                    return false
                }
                guard targetHub == hub.id else { return false }
                switch d["kind"] {
                case "needs_you":
                    let sessionKey = d["session"] ?? ""
                    if !sessionKey.isEmpty, hub.fleet.sessions[sessionKey]?.hostStatus == .paneUnverified {
                        return true
                    }
                    return hub.fleet.interactions[d["ix"] ?? ""]?.state != .pending
                case "turn_done":
                    guard let s = hub.fleet.sessions[d["session"] ?? ""] else { return false }
                    if s.hostStatus == .paneUnverified { return true }
                    return s.lastTurnEndedAtMs > 0 && s.seenAtMs >= s.lastTurnEndedAtMs
                case "trouble":
                    let known = Set(hub.fleet.sessions.keys)
                    let troubling = Set(hub.fleet.sessions.values.filter {
                        $0.hostStatus != .paneUnverified && $0.hasTrouble && $0.trouble.kind != .unspecified
                    }.map(\.ref.key))
                    let batches = Set(hub.fleet.sessions.values.compactMap {
                        $0.hostStatus != .paneUnverified && $0.hasTrouble && $0.trouble.kind == .interrupted && !$0.trouble.batchID.isEmpty ? $0.trouble.batchID : nil
                    })
                    return PushContent.shouldTidyTrouble(
                        d,
                        knownSessions: known,
                        troubleSessions: troubling,
                        activeBatches: batches
                    )
                default:
                    return false
                }
            }
        }
    }

    /// Takes down delivered `pair_request` notifications once `PairRequestsUpdate`
    /// shows they have been answered or expired (docs/protocol.md §9.8, §13.3).
    private func tidyPairRequests(_ hub: Hub) {
        guard hub.pairRequestsLoaded else { return }
        let hubId = hub.id
        let pendingIDs = Set(hub.pairRequests.pending.map(\.requestID))
        Task {
            await remove(because: "pair_request update on hub \(hubId)") { d in
                PushContent.shouldTidyPairRequest(d, hubId: hubId, pendingRequestIDs: pendingIDs)
            }
        }
    }

    /// Takes notifications down, and says which and why in the log.
    private func remove(because why: String, where match: ([String: String]) -> Bool) async {
        let center = UNUserNotificationCenter.current()
        let gone = await center.deliveredNotifications().filter { match(PushContent.data($0.request.content.userInfo)) }
        guard !gone.isEmpty else { return }
        for n in gone {
            let d = PushContent.data(n.request.content.userInfo)
            appLog.info("notification taken down (\(why, privacy: .public)): \(d["kind"] ?? "", privacy: .public) \(d["session"] ?? "", privacy: .public)")
        }
        center.removeDeliveredNotifications(withIdentifiers: gone.map(\.request.identifier))
    }

    /// A tap switches space and opens the session/project/space; a button answers the card.
    fileprivate func respond(_ d: [String: String], action: String, title: String, subtitle: String, thread: String) async {
        if action == UNNotificationDefaultActionIdentifier {
            if let url = PushContent.routeURL(d) { inbox.take(url) }
            return
        }
        guard let hub = PushContent.hubId(d) else { return }
        guard d["session"] != nil else { return }
        guard action.hasPrefix(PushContent.optionPrefix), let ix = d["ix"] else { return }
        let task = UIApplication.shared.beginBackgroundTask(withName: "bonfire.answer", expirationHandler: nil)
        let why = await answer(d, hub: hub, ix: ix, key: String(action.dropFirst(PushContent.optionPrefix.count)))
        if UIApplication.shared.applicationState != .active { hubs.suspendLinks() }
        if let why {
            let c = UNMutableNotificationContent()
            c.title = title
            c.subtitle = subtitle
            c.body = "「\(PushContent.label(d, action: action))」没有生效：\(why)"
            c.threadIdentifier = thread
            var info = d
            info["kind"] = "answer_failed"
            c.userInfo = ["bonfire": info]
            try? await UNUserNotificationCenter.current().add(UNNotificationRequest(identifier: "failed:" + ix, content: c, trigger: nil))
        }
        UIApplication.shared.endBackgroundTask(task)
    }

    /// Connects if need be and answers as the card in the app would; nil
    /// once it counts, else why not.
    private func answer(_ d: [String: String], hub hubId: String, ix: String, key: String) async -> String? {
        guard let link = hubs.connect(hubId) else { return "这个 Firelink 已经移除了" }
        for _ in 0..<100 where !link.status.isOnline {
            if case .rejected = link.status { return "Firelink 不让连了" }
            try? await Task.sleep(for: .milliseconds(200))
        }
        guard link.status.isOnline else { return "没连上 Firelink" }
        let r: Resolution
        switch d["ix_kind"] {
        case "permission":
            r = .with { $0.permission = .with { $0.allow = key == "allow"; if key == "allow" { $0.scope = .once } } }
        case "permission_destructive":
            // Never allowed from a notification (docs/protocol.md §13.3).
            guard key == "deny" else { return "请在 App 里回答" }
            r = .with { $0.permission = .with { $0.allow = false } }
        case "dialog":
            r = .with { $0.dialog = .with { $0.optionKey = key; $0.rev = d["rev"] ?? "" } }
        case "question":
            // The answer quotes the question exactly: wait for the fleet to bring the card.
            var card = hubs.hub(hubId)?.fleet.interactions[ix]
            for _ in 0..<15 where card == nil {
                try? await Task.sleep(for: .milliseconds(200))
                card = hubs.hub(hubId)?.fleet.interactions[ix]
            }
            guard case .question(let q) = card?.content, q.questions.count == 1, let only = q.questions.first else {
                return "这个问题已经不在了"
            }
            r = .with { $0.answers = .with { $0.answers = [.with { $0.question = only.question; $0.selected = [key] }] } }
        default:
            return "请在 App 里回答"
        }
        return await answerCard(hubs, hub: hubId, interaction: ix, r)
    }
}

/// On the main actor, with completion handlers called there: the async
/// forms finished on a background thread, and the system killed the app
/// opened by a tap on a notification (F10).
extension AppDelegate: @MainActor UNUserNotificationCenterDelegate {
    /// In the foreground the hub does not push; one that slips in just
    /// then still shows.
    func userNotificationCenter(_ center: UNUserNotificationCenter, willPresent notification: UNNotification, withCompletionHandler completionHandler: @escaping (UNNotificationPresentationOptions) -> Void) {
        completionHandler([.banner, .list, .sound])
    }

    func userNotificationCenter(_ center: UNUserNotificationCenter, didReceive response: UNNotificationResponse, withCompletionHandler completionHandler: @escaping () -> Void) {
        let c = response.notification.request.content
        let d = PushContent.data(c.userInfo)
        let (action, title, subtitle, thread) = (response.actionIdentifier, c.title, c.subtitle, c.threadIdentifier)
        Task {
            await respond(d, action: action, title: title, subtitle: subtitle, thread: thread)
            completionHandler()
        }
    }
}

/// Which pushes this device wants (docs/architecture.md §9.1). Kept on the
/// device and sent with every registration.
@Observable
final class PushSettings {
    /// Cards ("needs you").
    var cards = !UserDefaults.standard.bool(forKey: "push.muteNeedsYou") {
        didSet { UserDefaults.standard.set(!cards, forKey: "push.muteNeedsYou") }
    }
    var turnDone = Bonfire_V1_TurnDonePush(rawValue: UserDefaults.standard.integer(forKey: "push.turnDone")).flatMap { $0 == .unspecified ? nil : $0 } ?? .long {
        didSet { UserDefaults.standard.set(turnDone.rawValue, forKey: "push.turnDone") }
    }
    /// "Done" even while someone uses the session's computer
    /// (docs/architecture.md §9.1).
    var atComputer = UserDefaults.standard.bool(forKey: "push.atComputer") {
        didSet { UserDefaults.standard.set(atComputer, forKey: "push.atComputer") }
    }
    /// Notifications are turned off in Settings.
    var denied = false
    /// The Live Activity on the lock screen and in the Dynamic Island
    /// (docs/m4.md).
    var liveActivity = !UserDefaults.standard.bool(forKey: "push.liveActivityOff") {
        didSet { UserDefaults.standard.set(!liveActivity, forKey: "push.liveActivityOff") }
    }
    /// Live Activities are turned off in Settings.
    var activitiesDenied = false

    var prefs: Bonfire_V1_PushPrefs {
        .with {
            $0.muteNeedsYou = !cards
            $0.turnDone = turnDone
            $0.pushAtComputer = atComputer
        }
    }
}
