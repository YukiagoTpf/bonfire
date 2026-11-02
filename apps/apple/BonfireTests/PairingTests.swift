import Foundation
import Testing
@testable import Bonfire

struct PairingTests {
    @Test func parsesKindleLinks() {
        let k = Pairing.parse(" bonfire://kindle?hub=https%3A%2F%2Fhub.example.com%3A8443%2F&code=abc-123 ")
        #expect(k == KindleLink(hubURL: "https://hub.example.com:8443", code: "abc-123"))
    }

    @Test func parsesThePinOfASelfSignedHub() {
        let pin = "sha256:" + String(repeating: "ab", count: 32)
        let k = Pairing.parse("bonfire://kindle?hub=https%3A%2F%2F10.1.2.3%3A8443&code=x&pin=\(pin)")
        #expect(k == KindleLink(hubURL: "https://10.1.2.3:8443", code: "x", pin: pin))
        #expect(Pairing.parse("bonfire://kindle?hub=https%3A%2F%2F10.1.2.3&code=x&pin=sha256:12") == nil)
    }

    @Test func pinsByTheCertificateBytes() {
        #expect(HubTrust.pin(of: Data("abc".utf8)) == "sha256:ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad")
    }

    @Test(arguments: [
        "https://hub.example.com",
        "bonfire://warp/x",
        "bonfire://kindle?hub=https%3A%2F%2Fhub.example.com",
        "bonfire://kindle?hub=ftp%3A%2F%2Fhub.example.com&code=x",
        "bonfire://kindle?code=x",
    ])
    func rejectsOthers(_ s: String) {
        #expect(Pairing.parse(s) == nil)
    }

    @Test func normalizesHubURLs() {
        #expect(Pairing.normalizeURL("https://hub.example.com//") == "https://hub.example.com")
        #expect(Pairing.normalizeURL("hub.example.com") == nil)
    }
}

struct InboxTests {
    @Test func takesWarpLinks() {
        let inbox = Inbox()
        #expect(inbox.take(URL(string: "bonfire://warp/h1/my-mac/wsl:Ubuntu/s1")!))
        #expect(inbox.warp == "h1|my-mac/wsl:Ubuntu/s1")
        #expect(!inbox.take(URL(string: "https://hub.example.com")!))
    }
}

struct PreviewTests {
    @Test func dropsMarkdownMarks() {
        #expect(preview("## Done\n\n- **fixed** the `bug`\n```bash\nmake\n```") == "Done fixed the bug make")
    }
}
