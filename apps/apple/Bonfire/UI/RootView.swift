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

/// The app's window. Narrow (an iPhone, a narrow iPad window): one page at a
/// time. Wide (an iPad): the sessions on the left, the open one on the right
/// (docs/architecture.md §5.6).
struct RootView: View {
    let hubs: Hubs
    @Bindable var inbox: Inbox

    @State private var isWide = false
    @State private var adding = false
    @State private var creating = false
    /// The open session: "hubId|machine/env/session".
    @State private var open: String?
    @State private var path: [String] = []

    var body: some View {
        if hubs.hubs.isEmpty || adding || inbox.kindle != nil {
            PairView(
                hubs: hubs, incoming: inbox.kindle,
                onDone: { adding = false; inbox.kindle = nil },
                onCancel: hubs.hubs.isEmpty ? nil : { adding = false; inbox.kindle = nil }
            )
            .transition(.opacity)
        } else {
            panes
                .onChange(of: inbox.warp, initial: true) { _, w in
                    guard let w else { return }
                    show(w)
                    inbox.warp = nil
                }
        }
    }

    /// By the window's width, not the size class (docs/architecture.md §5.5):
    /// a narrow iPad window gets the phone's layout, a wide iPhone the iPad's.
    private var panes: some View {
        GeometryReader { geo in
            let wide = geo.size.width >= 600
            Group {
                if wide {
                    HStack(spacing: 0) {
                        home(selected: open)
                            .frame(width: geo.size.width >= 1000 ? 400 : max(320, geo.size.width * 0.42))
                        Rectangle().fill(Palette.separator).frame(width: 0.5).ignoresSafeArea()
                        ZStack {
                            if let open {
                                detail(open, onBack: nil).id(open).transition(.opacity)
                            } else {
                                Text("选一个会话").font(.secondary).foregroundStyle(Palette.textTertiary)
                                    .frame(maxWidth: .infinity, maxHeight: .infinity)
                                    .background(Palette.page)
                            }
                        }
                        .animation(Motion.snappy, value: open)
                    }
                    .background(Palette.page)
                } else {
                    NavigationStack(path: $path) {
                        home(selected: nil)
                            .toolbar(.hidden, for: .navigationBar)
                            .navigationDestination(for: String.self) { s in
                                detail(s) { path.removeLast() }
                                    .toolbar(.hidden, for: .navigationBar)
                            }
                    }
                }
            }
            // The open session survives the window changing width.
            .onChange(of: wide, initial: true) { _, w in
                isWide = w
                path = !w ? (open.map { [$0] } ?? []) : []
            }
            .onChange(of: path) { _, p in if !isWide { open = p.last } }
        }
    }

    private func home(selected: String?) -> some View {
        HomeView(
            hubs: hubs,
            onOpen: { hub, key in show(hub + "|" + key) },
            onAddHub: { adding = true },
            onNewSession: hubs.hubs.contains { $0.account.role == "owner" } ? { creating = true } : nil,
            selected: selected
        )
    }

    @ViewBuilder private func detail(_ s: String, onBack: (() -> Void)?) -> some View {
        let parts = s.split(separator: "|", maxSplits: 1).map(String.init)
        if parts.count == 2, let hub = hubs.hub(parts[0]) {
            SessionView(hubs: hubs, hub: hub, key: parts[1], onBack: onBack)
        } else {
            Text("这个会话不在了").font(.secondary).foregroundStyle(Palette.textTertiary)
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .background(Palette.page)
        }
    }

    private func show(_ s: String) {
        creating = false
        open = s
        if !isWide { path = [s] }
    }
}
