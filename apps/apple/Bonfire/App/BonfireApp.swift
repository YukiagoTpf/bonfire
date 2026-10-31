import SwiftUI
import UIKit

@main
struct BonfireApp: App {
    @State private var hubs = Hubs()
    @State private var inbox = Inbox()
    @Environment(\.scenePhase) private var phase
    @State private var background: UIBackgroundTaskIdentifier = .invalid

    var body: some Scene {
        WindowGroup {
            RootView(hubs: hubs, inbox: inbox)
                .onOpenURL { inbox.take($0) }
                .animation(Motion.smooth, value: hubs.hubs.isEmpty)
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
            case .background:
                hubs.setForeground(false)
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

    private func endBackgroundTask() {
        guard background != .invalid else { return }
        UIApplication.shared.endBackgroundTask(background)
        background = .invalid
    }
}
