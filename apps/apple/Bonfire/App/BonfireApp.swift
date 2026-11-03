import SwiftUI
import UIKit

@main
struct BonfireApp: App {
    @UIApplicationDelegateAdaptor private var app: AppDelegate
    @Environment(\.scenePhase) private var phase
    @State private var background: UIBackgroundTaskIdentifier = .invalid

    var body: some Scene {
        WindowGroup {
            RootView(hubs: hubs, inbox: inbox, push: app.pushSettings, updates: app.updates)
                .environment(app.personas)
                .environment(app.repoFaces)
                .onOpenURL { inbox.take($0) }
                .animation(.smooth, value: hubs.hubs.isEmpty)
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
                endBackgroundTask()
                hubs.setForeground(true)
                app.glances.setForeground(true)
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
    private func lingerThenDisconnect() {
        endBackgroundTask()
        background = UIApplication.shared.beginBackgroundTask(withName: "bonfire.linger") {
            hubs.suspendLinks()
            endBackgroundTask()
        }
        Task {
            try? await Task.sleep(for: .seconds(20))
            guard phase == .background else { return }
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
