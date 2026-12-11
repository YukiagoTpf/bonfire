import SwiftUI
import UIKit

@main
struct BonfireApp: App {
    @UIApplicationDelegateAdaptor private var app: AppDelegate
    @Environment(\.scenePhase) private var phase
    @State private var background: UIBackgroundTaskIdentifier = .invalid
    /// Closes the connections a while after going to the background;
    /// cancelled on the way back (F14).
    @State private var linger: Task<Void, Never>?

    var body: some Scene {
        WindowGroup {
            RootView(hubs: hubs, inbox: inbox, push: app.pushSettings, updates: app.updates)
                .environment(app.personas)
                .environment(app.repoFaces)
                .onOpenURL { inbox.take($0) }
                .motion(Motion.sheet, value: hubs.hubs.isEmpty)
                // Once paired, ask to show notifications.
                .task(id: hubs.hubs.isEmpty) {
                    if !hubs.hubs.isEmpty { await app.authorize() }
                }
                #if DEBUG
                // Tests open links without the system's "open in" prompt:
                // SIMCTL_CHILD_BONFIRE_OPEN=bonfire://... xcrun simctl launch ...
                .task {
                    if let s = ProcessInfo.processInfo.environment["BONFIRE_OPEN"], let u = URL(string: s) { inbox.take(u) }
                }
                #endif
        }
        .onChange(of: phase) { _, p in
            switch p {
            case .active:
                if linger != nil { appLog.info("back before the linger ran out: connections stay") }
                linger?.cancel()
                linger = nil
                endBackgroundTask()
                hubs.setForeground(true)
                app.glances.setForeground(true)
                app.syncBadge()
                // Notifications may have been turned on or off in Settings.
                if !hubs.hubs.isEmpty {
                    Task {
                        await app.authorize()
                        await app.updates.check(hubs)
                    }
                }
            case .background:
                Drafts.flush()
                hubs.setForeground(false)
                app.glances.setForeground(false)
                lingerThenDisconnect()
            default:
                break
            }
        }
    }

    /// In the background the hub pushes instead; the connections stay a
    /// little while for a quick return, then close before iOS suspends the app.
    /// Only the last trip to the background counts: the timer is cancelled
    /// on the way back, and when it runs out it looks at where the app is
    /// now, not where it was when the timer was set (F14).
    private func lingerThenDisconnect() {
        endBackgroundTask()
        linger?.cancel()
        background = UIApplication.shared.beginBackgroundTask(withName: "bonfire.linger") {
            hubs.suspendLinks()
            endBackgroundTask()
        }
        linger = Task {
            try? await Task.sleep(for: .seconds(20))
            guard !Task.isCancelled, UIApplication.shared.applicationState == .background else { return }
            appLog.info("20 s in the background: closing the connections")
            linger = nil
            hubs.suspendLinks()
            endBackgroundTask()
        }
    }

    private var hubs: Hubs { app.hubs }
    private var inbox: Inbox { app.inbox }

    private func endBackgroundTask() {
        guard background != .invalid else { return }
        UIApplication.shared.endBackgroundTask(background)
        background = .invalid
    }
}
