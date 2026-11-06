import Testing
@testable import Bonfire

/// A link closed for the background comes back for a request made in the
/// foreground; one closed for good does not (docs/protocol.md §3.2, F14).
@MainActor
struct HubLinkTests {
    /// Nothing listens there: the link dials and fails, which is enough to
    /// see whether it dialled.
    private func link(foreground: Bool) -> HubLink {
        let l = HubLink(url: "https://127.0.0.1:9", token: "t", deviceId: "d")
        l.inForeground = { foreground }
        return l
    }

    private func ping(_ l: HubLink) async -> Bool {
        (try? await l.call(.with { $0.subscribe = .with { $0.topic = "fleet" } }, timeout: .milliseconds(300))) != nil
    }

    private func stopped(_ l: HubLink) -> Bool {
        if case .offline(_, let why) = l.status { why == "stopped" } else { false }
    }

    @Test func suspendedDialsForAForegroundRequest() async {
        let l = link(foreground: true)
        l.start()
        l.suspend()
        #expect(stopped(l))
        _ = await ping(l)
        #expect(!stopped(l))
        l.stop()
    }

    @Test func suspendedStaysClosedInTheBackground() async {
        let l = link(foreground: false)
        l.start()
        l.suspend()
        _ = await ping(l)
        #expect(stopped(l))
    }

    @Test func stoppedNeverDialsAgain() async {
        let l = link(foreground: true)
        l.start()
        l.stop()
        _ = await ping(l)
        #expect(stopped(l))
        l.start()
        #expect(stopped(l))
    }
}
