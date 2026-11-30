import Foundation
import Testing
import UserNotifications
@testable import Bonfire

struct PairRequestsTests {
    private let samplePin = "sha256:" + String(repeating: "a1", count: 32)
    private let otherPin = "sha256:" + String(repeating: "b2", count: 32)

    private func account(
        url: String = "https://hub.example.com",
        hubId: String = "h1",
        name: String = "个人",
        role: String = "owner",
        pin: String? = nil
    ) -> HubAccount {
        HubAccount(url: url, hubId: hubId, hubName: name, deviceId: "dev-1", role: role, token: "tok", pin: pin)
    }

    private func makeRequest(
        id: String = "req-1",
        name: String = "my-mac desktop",
        os: String = "darwin",
        origin: Bonfire_V1_PairRequestOrigin = .machine,
        machineId: String = "m1",
        machineName: String = "my-mac",
        remoteIp: String = "192.168.1.25",
        code: String = "4821"
    ) -> Bonfire_V1_PairRequest {
        .with {
            $0.requestID = id
            $0.name = name
            $0.platform = "desktop"
            $0.os = os
            $0.origin = origin
            $0.machineID = machineId
            $0.machineName = machineName
            $0.remoteIp = remoteIp
            $0.matchCode = code
        }
    }

    // MARK: - Capability announcement

    @Test func clientHelloAnnouncesPairRequestsCapability() {
        #expect(HubLink.clientCapabilities.contains("pair_requests"))
    }

    // MARK: - Link parsing

    @Test func parsesValidApproveLinks() {
        let plain = Pairing.parseApprove(" bonfire://approve?hub=https%3A%2F%2Fhub.example.com%3A8443%2F&req=req-42&code=0429 ")
        #expect(plain == ApproveLink(hubURL: "https://hub.example.com:8443", requestID: "req-42", code: "0429", pin: nil))

        let pinned = Pairing.parseApprove("bonfire://approve?hub=https%3A%2F%2F10.1.2.3%3A8443&req=r9&code=9001&pin=\(samplePin)")
        #expect(pinned == ApproveLink(hubURL: "https://10.1.2.3:8443", requestID: "r9", code: "9001", pin: samplePin))

        let local = Pairing.parseApprove("bonfire://approve?hub=http%3A%2F%2F127.0.0.1%3A8080&req=r-local&code=1234")
        #expect(local == ApproveLink(hubURL: "http://127.0.0.1:8080", requestID: "r-local", code: "1234", pin: nil))
    }

    @Test(arguments: [
        "https://hub.example.com/approve",
        "bonfire://kindle?hub=https%3A%2F%2Fhub.example.com&code=1234",
        "bonfire://approve?hub=https%3A%2F%2Fhub.example.com&code=1234",
        "bonfire://approve?hub=https%3A%2F%2Fhub.example.com&req=&code=1234",
        "bonfire://approve?hub=https%3A%2F%2Fhub.example.com&req=r1",
        "bonfire://approve?hub=https%3A%2F%2Fhub.example.com&req=r1&code=123",
        "bonfire://approve?hub=https%3A%2F%2Fhub.example.com&req=r1&code=12345",
        "bonfire://approve?hub=https%3A%2F%2Fhub.example.com&req=r1&code=12ab",
        "bonfire://approve?hub=https%3A%2F%2Fhub.example.com&req=r1&code=١٢٣٤",
        "bonfire://approve?hub=ftp%3A%2F%2Fhub.example.com&req=r1&code=1234",
        "bonfire://approve?req=r1&code=1234",
        "bonfire://approve?hub=https%3A%2F%2Fhub.example.com&req=r1&code=1234&pin=sha256:1234",
        "bonfire://approve?hub=https%3A%2F%2Fhub.example.com&req=r1&code=1234&pin=",
        "bonfire://approve?hub=https%3A%2F%2Fhub.example.com&req=r1&req=r2&code=1234",
        "bonfire://approve?hub=https%3A%2F%2Fhub.example.com&req=r1&code=1234&code=5678",
    ])
    func rejectsMalformedApproveLinks(_ raw: String) {
        #expect(Pairing.parseApprove(raw) == nil)
    }

    // MARK: - Space matching by hub address and optional pin

    @Test func matchesSpaceByCanonicalURL() {
        let a1 = account(url: "https://hub.example.com", hubId: "h-home", name: "个人")
        let a2 = account(url: "https://work.example.com:8443/", hubId: "h-work", name: "公司")

        // Case-insensitive host + explicit default :443 port matches omitted port.
        let linkHome = ApproveLink(hubURL: "HTTPS://Hub.Example.COM:443", requestID: "r1", code: "1234")
        #expect(PairRequestMatcher.match(link: linkHome, accounts: [a1, a2]) == .matched(a1))

        // Explicit non-default port matches.
        let linkWork = ApproveLink(hubURL: "https://work.example.com:8443", requestID: "r2", code: "5678")
        #expect(PairRequestMatcher.match(link: linkWork, accounts: [a1, a2]) == .matched(a2))

        // Different port does not match.
        let wrongPort = ApproveLink(hubURL: "https://work.example.com", requestID: "r3", code: "5678")
        #expect(PairRequestMatcher.match(link: wrongPort, accounts: [a1, a2]) == .notFound)

        // Different scheme (http vs https) does not match.
        let wrongScheme = ApproveLink(hubURL: "http://hub.example.com", requestID: "r4", code: "1234")
        #expect(PairRequestMatcher.match(link: wrongScheme, accounts: [a1, a2]) == .notFound)
    }

    @Test func matchesSpaceWithPinVerification() {
        let pinned = account(url: "https://10.0.0.5:8443", hubId: "h-pin", pin: samplePin)
        let unpinned = account(url: "https://10.0.0.6:8443", hubId: "h-plain", pin: nil)

        // Matching pin (case-insensitive hex) succeeds.
        let ok = ApproveLink(hubURL: "https://10.0.0.5:8443", requestID: "r1", code: "1111", pin: samplePin.uppercased().replacingOccurrences(of: "SHA256:", with: "sha256:"))
        #expect(PairRequestMatcher.match(link: ok, accounts: [pinned, unpinned]) == .matched(pinned))

        // Different pin rejects even with identical URL.
        let wrongPin = ApproveLink(hubURL: "https://10.0.0.5:8443", requestID: "r1", code: "1111", pin: otherPin)
        #expect(PairRequestMatcher.match(link: wrongPin, accounts: [pinned, unpinned]) == .notFound)

        // Link carrying a pin must not match an unpinned account at the same URL.
        let pinOnUnpinned = ApproveLink(hubURL: "https://10.0.0.6:8443", requestID: "r1", code: "1111", pin: samplePin)
        #expect(PairRequestMatcher.match(link: pinOnUnpinned, accounts: [pinned, unpinned]) == .notFound)

        // Link without a pin matches by hub address.
        let noPin = ApproveLink(hubURL: "https://10.0.0.5:8443", requestID: "r1", code: "1111", pin: nil)
        #expect(PairRequestMatcher.match(link: noPin, accounts: [pinned, unpinned]) == .matched(pinned))
    }

    @Test func spaceMatchingRespectsOwnerRoleAndMissingSpace() {
        let limited = account(url: "https://work.example.com", hubId: "h-lim", role: "limited")
        let owner = account(url: "https://work.example.com", hubId: "h-own", role: "owner")
        let link = ApproveLink(hubURL: "https://work.example.com", requestID: "r1", code: "2222")

        #expect(PairRequestMatcher.match(link: link, accounts: []) == .notFound)
        #expect(PairRequestMatcher.match(link: link, accounts: [limited]) == .notOwner(limited))
        #expect(PairRequestMatcher.match(link: link, accounts: [limited, owner]) == .matched(owner))
        #expect(PairRequestMatcher.noMatchingSpaceMessage == "这台手机没有连这个 Firelink")
    }

    @Test func hubsMatchSpaceReturnsLiveHub() {
        let a1 = account(url: "https://hub.example.com", hubId: "h1", name: "个人", role: "owner")
        let a2 = account(url: "https://work.example.com", hubId: "h2", name: "公司", role: "limited")
        let hubs = Hubs(testHubs: [
            (account: a1, fleet: Fleet(), demo: true, offline: false, heardAt: nil),
            (account: a2, fleet: Fleet(), demo: true, offline: false, heardAt: nil),
        ])

        if case .matched(let h) = hubs.matchSpace(for: ApproveLink(hubURL: "https://hub.example.com:443", requestID: "r1", code: "1234")) {
            #expect(h.id == "h1")
        } else {
            Issue.record("expected .matched(h1)")
        }

        if case .notOwner(let h) = hubs.matchSpace(for: ApproveLink(hubURL: "https://work.example.com", requestID: "r2", code: "1234")) {
            #expect(h.id == "h2")
        } else {
            Issue.record("expected .notOwner(h2)")
        }

        if case .notFound = hubs.matchSpace(for: ApproveLink(hubURL: "https://unknown.example.com", requestID: "r3", code: "1234")) {
            // expected
        } else {
            Issue.record("expected .notFound")
        }
    }

    // MARK: - Store state, visibility, and formatting

    @Test func pairRequestStoreReplacesDeduplicatesAndClears() {
        var store = PairRequestStore()
        let r1 = makeRequest(id: "r1", name: "my-mac", code: "1111")
        let r1Dup = makeRequest(id: "r1", name: "my-mac dup", code: "1111")
        let emptyId = makeRequest(id: "", name: "bad", code: "0000")
        let r2 = makeRequest(id: "r2", name: "dev-box", origin: .network, remoteIp: "10.0.0.9", code: "2222")

        store.apply(.with { $0.pending = [r1, r1Dup, emptyId, r2] })
        #expect(store.pending.map(\.requestID) == ["r1", "r2"])
        #expect(store.request(id: "r2")?.remoteIp == "10.0.0.9")
        #expect(PairRequestStore.noticeText(store.pending) == "有 2 条设备登录请求待批准")

        store.remove("r1")
        #expect(store.pending.map(\.requestID) == ["r2"])
        #expect(PairRequestStore.noticeText(store.pending) == "dev-box 请求登录 · 验证码 2222")

        // Latest update replaces previous state completely (including empty).
        store.apply(.with { $0.pending = [] })
        #expect(store.isEmpty)
        #expect(PairRequestStore.noticeText(store.pending) == nil)
    }

    @Test func visiblePairRequestsHiddenForLimitedDevicesAndSpaceRedDotFollowsOwnerPending() {
        let ownerHub = Hub(account: account(hubId: "h-own", role: "owner"))
        let limitedHub = Hub(account: account(hubId: "h-lim", role: "limited"))
        let update = Bonfire_V1_PairRequestsUpdate.with { $0.pending = [makeRequest(id: "r1")] }
        ownerHub.pairRequests.apply(update)
        limitedHub.pairRequests.apply(update)

        #expect(ownerHub.visiblePairRequests.count == 1)
        #expect(limitedHub.visiblePairRequests.isEmpty)

        #expect(SpaceRules.hasWaiting(hubId: "h-own", isConnected: true, ownListed: [], otherConnectedHubs: [], hasPairRequests: true))
        #expect(!SpaceRules.hasWaiting(hubId: "h-own", isConnected: true, ownListed: [], otherConnectedHubs: [], hasPairRequests: false))
    }

    @Test func formatsOriginLinesAndWarnings() {
        let machineReq = makeRequest(origin: .machine, machineId: "m-1", machineName: "my-mac", remoteIp: "10.0.0.2")
        #expect(PairRequestDisplay.originLine(machineReq) == "来自已连接的电脑 my-mac")
        #expect(!PairRequestDisplay.requiresInPersonWarning(machineReq))

        let machineFallback = makeRequest(origin: .machine, machineId: "m-fallback", machineName: "")
        #expect(PairRequestDisplay.originLine(machineFallback) == "来自已连接的电脑 m-fallback")

        let networkReq = makeRequest(origin: .network, machineId: "", machineName: "", remoteIp: "198.51.100.7")
        #expect(PairRequestDisplay.originLine(networkReq) == "来自 198.51.100.7")
        #expect(PairRequestDisplay.requiresInPersonWarning(networkReq))

        #expect(PairRequestDisplay.osLabel("darwin") == "macOS")
        #expect(PairRequestDisplay.osLabel("windows") == "Windows")
        #expect(PairRequestDisplay.osLabel("linux") == "Linux")
    }

    // MARK: - GetPairRequest & AnswerPairRequest RPC handling

    @Test func fetchPairRequestChecksCodeAndMapsErrors() async {
        let hub = Hub(account: account(hubId: "h1", role: "owner"))
        let expected = makeRequest(id: "r1", code: "4821")
        var sentReqId = ""

        let ok = await hub.fetchPairRequest(id: "r1", expectedCode: "4821") { env, _ in
            sentReqId = env.getPairRequest.requestID
            return .with { $0.pairRequest = expected }
        }
        #expect(sentReqId == "r1")
        #expect(ok == .loaded(expected))

        let mismatch = await hub.fetchPairRequest(id: "r1", expectedCode: "9999") { _, _ in
            .with { $0.pairRequest = expected }
        }
        if case .failed(let msg, let retryable) = mismatch {
            #expect(msg.contains("验证码"))
            #expect(!retryable)
        } else {
            Issue.record("expected mismatch failure")
        }

        let gone = await hub.fetchPairRequest(id: "r1") { _, _ in
            throw HubError(code: "not_found", message: "missing")
        }
        if case .failed(_, let retryable) = gone {
            #expect(!retryable)
        } else {
            Issue.record("expected non-retryable not_found")
        }

        let disconnected = await hub.fetchPairRequest(id: "r1") { _, _ in
            throw HubError.disconnected
        }
        if case .failed(_, let retryable) = disconnected {
            #expect(retryable)
        } else {
            Issue.record("expected retryable disconnected")
        }
    }

    @Test func answerPairRequestUpdatesStoreAndHandlesErrors() async {
        let hub = Hub(account: account(hubId: "h1", role: "owner"))
        hub.pairRequests.apply(.with { $0.pending = [makeRequest(id: "r1"), makeRequest(id: "r2"), makeRequest(id: "r3")] })

        // Approve default (limited = false) removes r1 from pending store.
        var captured: Bonfire_V1_AnswerPairRequest?
        let r1 = await hub.answerPairRequest(id: "r1", approve: true, limited: false) { env, _ in
            captured = env.answerPairRequest
            return .with { $0.ok = .init() }
        }
        #expect(r1 == .done)
        #expect(captured?.requestID == "r1")
        #expect(captured?.approve == true)
        #expect(captured?.limited == false)
        #expect(hub.pairRequests.request(id: "r1") == nil)

        // Deny forces limited = false even if passed true.
        var denyCaptured: Bonfire_V1_AnswerPairRequest?
        let r2 = await hub.answerPairRequest(id: "r2", approve: false, limited: true) { env, _ in
            denyCaptured = env.answerPairRequest
            return .with { $0.ok = .init() }
        }
        #expect(r2 == .done)
        #expect(denyCaptured?.approve == false)
        #expect(denyCaptured?.limited == false)
        #expect(hub.pairRequests.request(id: "r2") == nil)

        // In-flight disconnect keeps r3 in store and returns .maybeDone (no auto-retry).
        let maybe = await hub.answerPairRequest(id: "r3", approve: true, limited: true) { _, _ in
            throw HubError.disconnectedInFlight
        }
        if case .maybeDone = maybe {
            #expect(hub.pairRequests.request(id: "r3") != nil)
        } else {
            Issue.record("expected .maybeDone")
        }

        // not_found removes r3 and reports .gone.
        let gone = await hub.answerPairRequest(id: "r3", approve: true, limited: false) { _, _ in
            throw HubError(code: "not_found", message: "expired")
        }
        if case .gone = gone {
            #expect(hub.pairRequests.request(id: "r3") == nil)
        } else {
            Issue.record("expected .gone")
        }
    }

    // MARK: - openURL & Push notification handling

    @Test func inboxParsesApproveAndPairRequestURLs() {
        let inbox = Inbox()
        let approveURL = URL(string: "bonfire://approve?hub=https%3A%2F%2Fhub.example.com&req=r-7&code=3910")!
        #expect(inbox.take(approveURL))
        #expect(inbox.approveLink == ApproveLink(hubURL: "https://hub.example.com", requestID: "r-7", code: "3910"))

        let badApprove = URL(string: "bonfire://approve?hub=https%3A%2F%2Fhub.example.com&req=r-7&code=bad")!
        #expect(!inbox.take(badApprove))

        let pushData: [String: String] = [
            "kind": "pair_request",
            "hub": "h-work",
            "hub_name": "公司",
            "request_id": "req-99",
            "name": "work-box desktop",
            "os": "darwin",
            "machine": "work-box",
            "match_code": "6543",
        ]
        let pushURL = PushContent.routeURL(pushData)
        #expect(pushURL != nil)
        #expect(inbox.take(pushURL!))
        #expect(inbox.pairRequest == PairRequestRef(hubId: "h-work", requestId: "req-99"))
    }

    @Test func pushDressingKeepsHubTextAndDismissRemovesPairRequest() {
        let content = UNMutableNotificationContent()
        content.title = "登录请求"
        content.subtitle = "来自已连接的电脑 my-mac"
        content.body = "my-mac desktop 请求登录 · 验证码 4821"
        let payload: [String: String] = [
            "kind": "pair_request",
            "hub": "h1",
            "hub_name": "个人",
            "request_id": "req-42",
            "name": "my-mac desktop",
            "os": "darwin",
            "machine": "my-mac",
            "match_code": "4821",
        ]

        PushContent.dress(content, payload)
        #expect(content.title == "个人 · 登录请求")
        #expect(content.subtitle == "来自已连接的电脑 my-mac")
        #expect(content.body == "my-mac desktop 请求登录 · 验证码 4821")

        // Already prefixed title is not double-prefixed.
        PushContent.dress(content, payload)
        #expect(content.title == "个人 · 登录请求")

        // Dismiss with ix = "p:<request_id>" removes matching pair_request notification.
        #expect(PushContent.matchesDismiss(payload, ix: "p:req-42", dismissHub: "h1"))
        #expect(PushContent.matchesDismiss(payload, ix: "p:req-42", dismissHub: nil))
        #expect(!PushContent.matchesDismiss(payload, ix: "p:req-99", dismissHub: "h1"))
        #expect(!PushContent.matchesDismiss(payload, ix: "p:req-42", dismissHub: "h2"))

        // Existing needs_you dismiss still works and does not cross-match pair_request.
        let card: [String: String] = ["kind": "needs_you", "hub": "h1", "ix": "ix-1"]
        #expect(PushContent.matchesDismiss(card, ix: "ix-1", dismissHub: "h1"))
        #expect(!PushContent.matchesDismiss(card, ix: "p:req-42", dismissHub: "h1"))

        // Foreground tidy removes delivered pair_request notifications once absent from pending set.
        #expect(!PushContent.shouldTidyPairRequest(payload, hubId: "h1", pendingRequestIDs: ["req-42"]))
        #expect(PushContent.shouldTidyPairRequest(payload, hubId: "h1", pendingRequestIDs: ["req-other"]))
        #expect(!PushContent.shouldTidyPairRequest(payload, hubId: "h2", pendingRequestIDs: []))
    }
}
