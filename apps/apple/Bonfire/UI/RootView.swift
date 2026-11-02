import SwiftUI

/// What the app has been asked to open from outside.
@Observable
final class Inbox {
    /// A pairing link (bonfire://kindle).
    var kindle: KindleLink?
    /// A session to show (bonfire://warp): "hubId|machine/env/session".
    var warp: String?

    /// Takes a bonfire:// link; false if it is not one of ours.
    @discardableResult
    func take(_ url: URL) -> Bool {
        guard url.scheme == "bonfire" else { return false }
        if url.host == "kindle", let k = Pairing.parse(url.absoluteString) {
            kindle = k
            return true
        }
        // bonfire://warp/<hub>/<machine>/<env>/<session>
        let seg = url.pathComponents.filter { $0 != "/" }
        if url.host == "warp", seg.count == 4 {
            warp = seg[0] + "|" + seg.dropFirst().joined(separator: "/")
            return true
        }
        return false
    }
}

/// The app's window: the sessions list beside the open session. On an iPhone
/// (and narrow iPad windows) the split view folds into a navigation stack
/// (docs/architecture.md §5.5).
struct RootView: View {
    let hubs: Hubs
    @Bindable var inbox: Inbox
    let push: PushSettings
    let updates: Updates

    private enum Sheet: Identifiable {
        case pair
        case newSession(NewSessionSeed)
        case notify
        case update
        var id: String {
            switch self {
            case .pair: "pair"
            case .newSession(let seed): "new|" + seed.id
            case .notify: "notify"
            case .update: "update"
            }
        }
    }

    /// The list's selection: "hubId|machine/env/session", with "#card" when
    /// a card was tapped.
    @State private var selection: String?
    @State private var sheet: Sheet?
    /// A session being started, shown as "starting|<id>".
    @State private var starting: Starting?
    /// The window's, not a column's.
    @Environment(\.horizontalSizeClass) private var sizeClass

    var body: some View {
        Group {
            if hubs.hubs.isEmpty {
                NavigationStack {
                    PairView(hubs: hubs, incoming: inbox.kindle, onDone: { inbox.kindle = nil })
                }
            } else {
                NavigationSplitView {
                    HomeView(
                        hubs: hubs, selection: $selection,
                        onAddHub: { sheet = .pair },
                        onNewSession: hubs.hubs.contains { $0.account.role == "owner" } ? { sheet = .newSession($0) } : nil,
                        onNotifySettings: { sheet = .notify },
                        updates: updates,
                        onUpdates: { sheet = .update },
                        sidebar: sizeClass == .regular
                    )
                    .navigationSplitViewColumnWidth(min: 320, ideal: 380, max: 460)
                } detail: {
                    detail
                }
            }
        }
        .sheet(item: $sheet) { s in
            switch s {
            case .pair:
                NavigationStack {
                    PairView(hubs: hubs, incoming: inbox.kindle,
                             onDone: { inbox.kindle = nil; sheet = nil },
                             onCancel: { inbox.kindle = nil; sheet = nil })
                }
            case .newSession(let seed):
                NewSessionSheet(hubs: hubs, seed: seed) { st in
                    sheet = nil
                    begin(st)
                }
            case .notify:
                NotifySettingsSheet(settings: push) { hubs.refreshPush() }
            case .update:
                UpdateSheet(hubs: hubs, updates: updates)
            }
        }
        .onChange(of: inbox.kindle) { _, k in
            if k != nil && !hubs.hubs.isEmpty { sheet = .pair }
        }
        .onChange(of: inbox.warp, initial: true) { _, w in
            guard let w else { return }
            sheet = nil
            selection = w
            inbox.warp = nil
        }
    }

    /// Shows the session's page at once and starts it; once it runs, its
    /// page takes over, unless another was opened meanwhile.
    private func begin(_ st: Starting) {
        starting = st
        selection = "starting|" + st.id
        Task {
            guard let key = await st.run(hubs) else { return }
            if selection == "starting|" + st.id { selection = st.hubId + "|" + key }
            if starting === st { starting = nil }
        }
    }

    @ViewBuilder private var detail: some View {
        let open = selection?.split(separator: "#").first.map(String.init)
        let parts = open?.split(separator: "|", maxSplits: 1).map(String.init) ?? []
        if let st = starting, open == "starting|" + st.id {
            NavigationStack {
                StartingView(starting: st) {
                    selection = nil
                    starting = nil
                }
            }
            .id(open)
        } else if parts.count == 2, let hub = hubs.hub(parts[0]) {
            NavigationStack {
                SessionView(hubs: hubs, hub: hub, key: parts[1],
                            onOpen: { selection = parts[0] + "|" + $0 },
                            onNewSession: hub.account.role == "owner" ? { sheet = .newSession($0) } : nil)
            }
            .id(open)
        } else {
            ContentUnavailableView("选一个会话", systemImage: "bubble.left.and.text.bubble.right",
                                   description: Text("在左边点一个会话，在这里看它在做什么、回复它。"))
        }
    }
}
