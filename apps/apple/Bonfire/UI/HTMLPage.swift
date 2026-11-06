import SwiftUI
import UIKit
import WebKit

/// An HTML file sent or named in a session, opened in the app with its
/// scripts running: Quick Look shows the page but runs none of them.
struct HTMLFile: Identifiable {
    /// The file on this phone.
    let url: URL
    let name: String
    var id: URL { url }
}

/// Whether a file opens as a web page in the app: its type says HTML, or
/// its name ends in .html or .htm.
nonisolated func isHTML(mime: String, name: String) -> Bool {
    let type = mime.split(separator: ";").first.map { $0.trimmingCharacters(in: .whitespaces).lowercased() } ?? ""
    if type == "text/html" { return true }
    let ext = (name as NSString).pathExtension.lowercased()
    return ext == "html" || ext == "htm"
}

/// What an HTML file's page may do with a navigation.
nonisolated enum PageNavigation: Equatable {
    case allow
    /// Not in the page: the system browser opens it.
    case openInBrowser
    case block
}

/// The page may load its own file (and jump to its anchors) and frames off
/// the web; a link the user taps to the web goes to the browser, and
/// nothing else is let through: other files on the phone, other schemes,
/// the page sending itself somewhere.
///
/// - Parameters:
///   - page: the file the page was opened from.
///   - mainFrame: the navigation replaces the page (or opens a window)
///     rather than a frame in it.
///   - tapped: the user tapped a link.
nonisolated func htmlNavigation(to url: URL, page: URL, mainFrame: Bool, tapped: Bool) -> PageNavigation {
    let scheme = url.scheme?.lowercased() ?? ""
    if scheme == "file" {
        return samePath(url, page) ? .allow : .block
    }
    let web = scheme == "http" || scheme == "https"
    if web && tapped { return .openInBrowser }
    if mainFrame { return .block }
    // Frames in the page: embeds off the web, and the empty or inline
    // documents scripts make them from.
    if web || scheme == "about" || scheme == "data" || scheme == "blob" { return .allow }
    return .block
}

/// A link the page asks to open in a new window (target="_blank",
/// window.open): the browser opens it when the user tapped a link to the
/// web; nil leaves it unopened.
nonisolated func htmlNewWindow(to url: URL, page: URL, tapped: Bool) -> URL? {
    htmlNavigation(to: url, page: page, mainFrame: true, tapped: tapped) == .openInBrowser ? url : nil
}

private nonisolated func samePath(_ a: URL, _ b: URL) -> Bool {
    a.standardizedFileURL.resolvingSymlinksInPath().path == b.standardizedFileURL.resolvingSymlinksInPath().path
}

/// The page of an HTML file. It sees only a copy of the file, alone in a
/// folder of its own, keeps no cookies or site data, and is given nothing
/// of the app's to call.
struct HTMLPageView: View {
    let file: HTMLFile
    @Environment(\.dismiss) private var dismiss
    @State private var copy: URL?
    @State private var failed: String?
    @State private var title = ""
    @State private var loading = false
    @State private var canGoBack = false
    @State private var holder = WebHolder(HTMLPageView.makeWeb)
    @State private var windows = NewWindows()

    private var web: WKWebView { holder.web }

    var body: some View {
        NavigationStack {
            Group {
                if let failed {
                    ContentUnavailableView {
                        Label("打不开 \(file.name)", systemImage: "doc.text")
                    } description: {
                        Text(failed)
                    } actions: {
                        Button("重试") { load() }
                    }
                } else if let copy {
                    WebView(web: web, title: $title, loading: $loading, canGoBack: $canGoBack, onFail: { failed = $0 }, decide: { action in
                        decide(action, page: copy)
                    })
                } else {
                    ProgressView()
                }
            }
            .navigationTitle(title.isEmpty ? file.name : title)
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                // Kept, unlike other sheets (docs/ui-guidelines.md 8.2), for
                // the reason PortPageView keeps it: the page takes the
                // vertical drags, so it seldom swipes away.
                ToolbarItem(placement: .cancellationAction) {
                    Button("关闭网页", systemImage: "xmark") { dismiss() }
                }
                ToolbarItem(placement: .primaryAction) {
                    ShareLink(item: file.url) {
                        Label("分享 \(file.name)", systemImage: "square.and.arrow.up")
                    }
                }
            }
        }
        .presentationSizing(.page)
        .onAppear { if copy == nil { load() } }
        .onDisappear(perform: removeCopy)
    }

    private static func makeWeb() -> WKWebView {
        let c = WKWebViewConfiguration()
        c.websiteDataStore = .nonPersistent()
        c.preferences.javaScriptCanOpenWindowsAutomatically = false
        let web = WKWebView(frame: .zero, configuration: c)
        // The view sits in the safe area already; no second inset.
        web.scrollView.contentInsetAdjustmentBehavior = .never
        return web
    }

    private func load() {
        failed = nil
        removeCopy()
        do {
            let u = try Files.copyToTemp(file.url, name: file.url.lastPathComponent)
            copy = u
            windows.page = u
            web.uiDelegate = windows
            web.loadFileURL(u, allowingReadAccessTo: u.deletingLastPathComponent())
        } catch {
            failed = plainReason(error) ?? "没打开，点重试"
        }
    }

    private func removeCopy() {
        guard let copy else { return }
        try? FileManager.default.removeItem(at: copy.deletingLastPathComponent())
        self.copy = nil
    }

    private func decide(_ action: WKNavigationAction, page: URL) -> WKNavigationActionPolicy {
        guard let url = action.request.url else { return .cancel }
        let mainFrame = action.targetFrame?.isMainFrame ?? true
        let go = htmlNavigation(to: url, page: page, mainFrame: mainFrame, tapped: action.navigationType == .linkActivated)
        // A new window: let it on to NewWindows only if it goes to the
        // browser, which opens it there (once).
        if action.targetFrame == nil { return go == .openInBrowser ? .allow : .cancel }
        switch go {
        case .allow:
            return .allow
        case .openInBrowser:
            UIApplication.shared.open(url)
            return .cancel
        case .block:
            return .cancel
        }
    }
}

/// The HTML page's UI delegate: new windows open in the browser or not at
/// all; the page never gets a second web view.
private final class NewWindows: NSObject, WKUIDelegate {
    var page: URL?

    func webView(_ webView: WKWebView, createWebViewWith configuration: WKWebViewConfiguration, for navigationAction: WKNavigationAction, windowFeatures: WKWindowFeatures) -> WKWebView? {
        if let page, let url = navigationAction.request.url,
           let open = htmlNewWindow(to: url, page: page, tapped: navigationAction.navigationType == .linkActivated) {
            UIApplication.shared.open(open)
        }
        return nil
    }
}
