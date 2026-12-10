import SwiftUI
import WebKit

/// A page an agent serves on its machine, opened through the hub
/// (docs/protocol.md §9.6).
struct PortPage: Identifiable {
    let port: UInt16
    let path: String
    var id: String { "\(port)\(path)" }
}

/// Under an answer that names ports on the machine: ":5173 · Vite App",
/// opening the page in the app. Owner devices only.
struct PortChips: View {
    let ports: [(port: UInt16, path: String)]
    @Binding var open: PortPage?
    @Environment(\.blobSource) private var source
    @State private var pages: [UInt16: PortForwards.Page] = [:]

    var body: some View {
        if let source, source.isOwner {
            ScrollView(.horizontal) {
                HStack(spacing: 8) {
                    ForEach(ports, id: \.port) { p in
                        Button { open = PortPage(port: p.port, path: p.path) } label: { chip(p.port) }
                            .buttonStyle(.plain)
                            .task { await check(source, p.port) }
                    }
                }
            }
            .scrollIndicators(.hidden)
            .sheet(item: $open, onDismiss: { Task { for p in ports { await check(source, p.port) } } }) { page in
                PortPageView(source: source, page: page)
            }
        }
    }

    private func chip(_ port: UInt16) -> some View {
        let page = pages[port]
        let down = page != nil && page?.up == false
        return HStack(spacing: 6) {
            Image(systemName: down ? "globe.badge.chevron.backward" : "globe")
            if let page, page.up, !page.title.isEmpty {
                Text(":\(String(port)) · \(page.title)").lineLimit(1)
            } else if down {
                Text(":\(String(port)) · 没在运行")
            } else {
                Text(":\(String(port))")
            }
        }
        .font(.caption)
        .foregroundStyle(.secondary)
        .padding(.horizontal, Space.lg).padding(.vertical, 6)
        .background(Color(uiColor: .secondarySystemBackground), in: .capsule)
    }

    private func check(_ source: BlobSource, _ port: UInt16) async {
        pages[port] = await PortForwards.shared.page(source.link, machine: source.machine, env: source.env, port: port)
    }
}

extension BlobSource {
    var machine: String { session.split(separator: "/").first.map(String.init) ?? "" }
    var env: String { session.split(separator: "/").dropFirst().first.map(String.init) ?? "" }
    var isOwner: Bool {
        if case .online(let w) = link.status { return w.role == .owner }
        return false
    }
}

/// The page itself: a browser on the phone's end of the tunnel.
struct PortPageView: View {
    let source: BlobSource
    let page: PortPage
    @Environment(\.dismiss) private var dismiss
    @State private var url: URL?
    @State private var failed: String?
    @State private var title = ""
    @State private var loading = false
    @State private var canGoBack = false
    @State private var holder = WebHolder()
    @Environment(\.accessibilityReduceMotion) private var still

    private var web: WKWebView { holder.web }

    private var key: String { PortForwards.key(source.link, source.machine, source.env, page.port) }

    var body: some View {
        NavigationStack {
            Group {
                if let failed {
                    ContentUnavailableView {
                        Label("打不开 :\(String(page.port))", systemImage: "globe.badge.chevron.backward")
                    } description: {
                        Text(failed)
                    } actions: {
                        Button("重试") { Task { await load() } }
                    }
                } else if url == nil {
                    ProgressView()
                } else {
                    WebView(web: web, title: $title, loading: $loading, canGoBack: $canGoBack) { err in
                        failed = PortForwards.shared.failure(key) ?? err
                    }
                    .ignoresSafeArea(edges: .bottom)
                }
            }
            .navigationTitle(title.isEmpty ? ":\(String(page.port))" : title)
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                // Kept, unlike other sheets (docs/ui-guidelines.md 8.2): the
                // page takes the vertical drags, so it seldom swipes away;
                // Safari's own page view has its Done button too.
                ToolbarItem(placement: .cancellationAction) {
                    Button("关闭网页", systemImage: "xmark") { dismiss() }
                }
                ToolbarItemGroup(placement: .primaryAction) {
                    if canGoBack {
                        Button("后退", systemImage: "chevron.backward") { web.goBack() }
                    }
                    Button("刷新", systemImage: "arrow.clockwise") {
                        if failed != nil { Task { await load() } } else { web.reload() }
                    }
                    .symbolEffect(.rotate, isActive: loading && !still)
                }
            }
        }
        .presentationSizing(.page)
        .task { await load() }
        .onChange(of: title) { _, t in if !t.isEmpty { PortForwards.shared.remember(t, for: key) } }
    }

    private func load() async {
        failed = nil
        do {
            let local = try await PortForwards.shared.open(source.link, machine: source.machine, env: source.env, port: page.port)
            guard let u = URL(string: "http://localhost:\(local)\(page.path)") else { return }
            url = u
            web.load(URLRequest(url: u))
        } catch {
            failed = plainReason(error) ?? "没打开，点重试"
        }
    }
}

/// Keeps a page's web view across the view's updates; made on first use.
final class WebHolder {
    private let make: @MainActor () -> WKWebView
    lazy var web = make()

    init(_ make: @escaping @MainActor () -> WKWebView = { WKWebView() }) { self.make = make }
}

/// Opens a link to a port on the machine (http://localhost:5173/...) as
/// its page; nil for other links.
func portPage(_ url: URL) -> PortPage? {
    guard url.scheme == "http" || url.scheme == "https",
          let host = url.host(), ["localhost", "127.0.0.1", "0.0.0.0", "::1"].contains(host),
          let port = url.port, let p = UInt16(exactly: port) else { return nil }
    var path = url.path()
    if path.isEmpty { path = "/" }
    if let q = url.query() { path += "?" + q }
    return PortPage(port: p, path: path)
}

struct WebView: UIViewRepresentable {
    let web: WKWebView
    @Binding var title: String
    @Binding var loading: Bool
    @Binding var canGoBack: Bool
    let onFail: (String) -> Void
    /// Whether a navigation goes ahead; all do without it.
    var decide: ((WKNavigationAction) -> WKNavigationActionPolicy)? = nil

    func makeCoordinator() -> Coordinator { Coordinator(self) }

    func makeUIView(context: Context) -> WKWebView {
        web.navigationDelegate = context.coordinator
        web.allowsBackForwardNavigationGestures = true
        context.coordinator.watch(web)
        return web
    }

    func updateUIView(_ view: WKWebView, context: Context) {
        context.coordinator.parent = self
    }

    final class Coordinator: NSObject, WKNavigationDelegate {
        var parent: WebView
        private var watches: [NSKeyValueObservation] = []

        init(_ parent: WebView) { self.parent = parent }

        func watch(_ web: WKWebView) {
            watches = [
                web.observe(\.title) { [weak self] w, _ in
                    MainActor.assumeIsolated { self?.parent.title = w.title ?? "" }
                },
                web.observe(\.isLoading) { [weak self] w, _ in
                    MainActor.assumeIsolated { self?.parent.loading = w.isLoading }
                },
                web.observe(\.canGoBack) { [weak self] w, _ in
                    MainActor.assumeIsolated { self?.parent.canGoBack = w.canGoBack }
                },
            ]
        }

        func webView(_ webView: WKWebView, decidePolicyFor navigationAction: WKNavigationAction, decisionHandler: @escaping @MainActor @Sendable (WKNavigationActionPolicy) -> Void) {
            decisionHandler(parent.decide?(navigationAction) ?? .allow)
        }

        func webView(_ webView: WKWebView, didFailProvisionalNavigation navigation: WKNavigation!, withError error: Error) {
            if (error as NSError).code == NSURLErrorCancelled { return }
            parent.onFail(plainReason(error).map { "页面没打开：\($0)" } ?? "页面没打开，点刷新再试")
        }
    }
}
