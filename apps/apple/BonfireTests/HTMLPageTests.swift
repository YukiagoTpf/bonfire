import Foundation
import Testing
@testable import Bonfire

/// HTML files open in the app's own web page, which lets out only what it
/// should.
struct HTMLPageTests {
    private let page = URL(fileURLWithPath: "/tmp/ABC/report.html")

    private func go(_ s: String, mainFrame: Bool = true, tapped: Bool = false) -> PageNavigation {
        htmlNavigation(to: URL(string: s)!, page: page, mainFrame: mainFrame, tapped: tapped)
    }

    @Test func htmlByTypeOrName() {
        #expect(isHTML(mime: "text/html", name: "x"))
        #expect(isHTML(mime: "text/html; charset=utf-8", name: ""))
        #expect(isHTML(mime: "TEXT/HTML", name: "page"))
        #expect(isHTML(mime: "application/octet-stream", name: "report.html"))
        #expect(isHTML(mime: "", name: "Report.HTM"))
        #expect(!isHTML(mime: "text/plain", name: "notes.txt"))
        #expect(!isHTML(mime: "application/pdf", name: "a.pdf"))
        #expect(!isHTML(mime: "application/xhtml+xml", name: "a.xhtml"))
        #expect(!isHTML(mime: "text/plain", name: "html"))
    }

    @Test func theFileItselfAndItsAnchorsLoad() {
        #expect(go("file:///tmp/ABC/report.html") == .allow)
        #expect(go("file:///tmp/ABC/report.html#section-2", tapped: true) == .allow)
        #expect(go("file:///tmp/ABC/./report.html") == .allow)
    }

    @Test func otherFilesStayOut() {
        #expect(go("file:///tmp/ABC/other.html", tapped: true) == .block)
        #expect(go("file:///var/mobile/Library/Caches/blobs/1/secret.txt") == .block)
        #expect(go("file:///tmp/ABC/../blobs/x.png", mainFrame: false) == .block)
        #expect(go("file:///tmp/ABC/") == .block)
    }

    @Test func tappedWebLinksGoToTheBrowser() {
        #expect(go("https://example.com/docs", tapped: true) == .openInBrowser)
        #expect(go("http://example.com", tapped: true) == .openInBrowser)
        #expect(go("https://example.com", mainFrame: false, tapped: true) == .openInBrowser)
    }

    @Test func thePageCannotSendItselfAway() {
        #expect(go("https://example.com") == .block)
        #expect(go("about:blank") == .block)
        #expect(go("data:text/html,hi") == .block)
    }

    @Test func framesOffTheWebLoad() {
        #expect(go("https://www.example.com/embed/1", mainFrame: false) == .allow)
        #expect(go("about:blank", mainFrame: false) == .allow)
        #expect(go("about:srcdoc", mainFrame: false) == .allow)
    }

    @Test func otherSchemesAreBlocked() {
        #expect(go("tel:123", tapped: true) == .block)
        #expect(go("mailto:me@example.com", tapped: true) == .block)
        #expect(go("bonfire://pair?x=1", tapped: true) == .block)
        #expect(go("javascript:alert(1)", mainFrame: false) == .block)
        #expect(go("sms:123", mainFrame: false) == .block)
    }

    /// target="_blank" and window.open: only a tapped link to the web
    /// opens, in the browser.
    @Test func newWindowsOpenOnlyTappedWebLinks() {
        let web = URL(string: "https://example.com/docs")!
        #expect(htmlNewWindow(to: web, page: page, tapped: true) == web)
        #expect(htmlNewWindow(to: URL(string: "http://example.com")!, page: page, tapped: true) != nil)
        #expect(htmlNewWindow(to: web, page: page, tapped: false) == nil)
        #expect(htmlNewWindow(to: page, page: page, tapped: true) == nil)
        #expect(htmlNewWindow(to: URL(string: "file:///tmp/ABC/other.html")!, page: page, tapped: true) == nil)
        #expect(htmlNewWindow(to: URL(string: "about:blank")!, page: page, tapped: false) == nil)
        #expect(htmlNewWindow(to: URL(string: "mailto:me@example.com")!, page: page, tapped: true) == nil)
    }
}
