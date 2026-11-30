import Foundation

/// Result of matching a scanned `bonfire://approve` link against paired hub accounts.
enum PairAccountMatch: Equatable {
    case matched(HubAccount)
    case notOwner(HubAccount)
    case notFound
}

/// Result of matching a scanned `bonfire://approve` link against live `Hub` spaces.
enum PairHubMatch {
    case matched(Hub)
    case notOwner(Hub)
    case notFound
}

/// Matches a `bonfire://approve` link to a paired space by hub address and
/// optional certificate pin (docs/protocol.md §9.8).
enum PairRequestMatcher {
    static let noMatchingSpaceMessage = "这台手机没有连这个 Firelink"
    static let notOwnerMessage = "只有 owner 设备能批准登录请求"

    static func match(link: ApproveLink, accounts: [HubAccount]) -> PairAccountMatch {
        guard let targetAddr = Pairing.canonicalHubAddress(link.hubURL) else { return .notFound }
        let wantedPin = link.pin?.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        let candidates = accounts.filter { account in
            guard let addr = Pairing.canonicalHubAddress(account.url), addr == targetAddr else { return false }
            if let wantedPin, !wantedPin.isEmpty {
                guard let stored = account.pin?.trimmingCharacters(in: .whitespacesAndNewlines),
                      !stored.isEmpty,
                      stored.lowercased() == wantedPin
                else { return false }
            }
            return true
        }
        if let owner = candidates.first(where: { $0.role == "owner" }) {
            return .matched(owner)
        }
        if let limited = candidates.first {
            return .notOwner(limited)
        }
        return .notFound
    }
}

/// In-memory pending sign-in requests for one space (docs/protocol.md §9.8).
/// Never persisted to disk: requests live only in hub memory and expire after 5 minutes.
nonisolated struct PairRequestStore: Equatable {
    private(set) var pending: [Bonfire_V1_PairRequest] = []

    var isEmpty: Bool { pending.isEmpty }
    var count: Int { pending.count }

    /// Replaces the space's pending list with the latest `PairRequestsUpdate`.
    mutating func apply(_ update: Bonfire_V1_PairRequestsUpdate) {
        var seen = Set<String>()
        pending = update.pending.filter { req in
            !req.requestID.isEmpty && seen.insert(req.requestID).inserted
        }
    }

    mutating func remove(_ requestID: String) {
        pending.removeAll { $0.requestID == requestID }
    }

    mutating func clear() {
        pending.removeAll()
    }

    func request(id: String) -> Bonfire_V1_PairRequest? {
        pending.first { $0.requestID == id }
    }

    /// Compact summary line for crowded surfaces such as the Fire Keeper chat bar.
    static func noticeText(_ items: [Bonfire_V1_PairRequest]) -> String? {
        guard !items.isEmpty else { return nil }
        if items.count == 1 {
            let req = items[0]
            let name = PairRequestDisplay.deviceName(req)
            if !req.matchCode.isEmpty {
                return "\(name) 请求登录 · 验证码 \(req.matchCode)"
            }
            return "\(name) 请求登录"
        }
        return "有 \(items.count) 条设备登录请求待批准"
    }
}

/// Formatting helpers shared across home cards, notices, and the approval sheet (docs/protocol.md §9.8).
nonisolated enum PairRequestDisplay {
    static let networkWarning = "只批准你面前这台电脑上的请求"
    static let codeCheckStress = "请确认电脑屏幕上显示的是同一组 4 位数字"
    static let limitedSummaryOff = "默认关闭：桌面端需要 owner 权限才能管理电脑"
    static let limitedSummaryOn = "能看、回答、发消息；不能新建、结束会话，不能接管终端、转发端口"

    static func deviceName(_ req: Bonfire_V1_PairRequest) -> String {
        let name = req.name.trimmingCharacters(in: .whitespacesAndNewlines)
        return name.isEmpty ? "新设备" : name
    }

    static func osLabel(_ os: String) -> String {
        switch os.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() {
        case "darwin": "macOS"
        case "windows": "Windows"
        case "linux": "Linux"
        default: os.trimmingCharacters(in: .whitespacesAndNewlines)
        }
    }

    /// "来自已连接的电脑 <机器名>" for MACHINE origin, or "来自 <IP>" for NETWORK origin.
    static func originLine(_ req: Bonfire_V1_PairRequest) -> String {
        if req.origin == .machine {
            let name = req.machineName.trimmingCharacters(in: .whitespacesAndNewlines)
            let id = req.machineID.trimmingCharacters(in: .whitespacesAndNewlines)
            let label = !name.isEmpty ? name : (!id.isEmpty ? id : "未知电脑")
            return "来自已连接的电脑 \(label)"
        }
        let ip = req.remoteIp.trimmingCharacters(in: .whitespacesAndNewlines)
        return ip.isEmpty ? "来自网络" : "来自 \(ip)"
    }

    /// Network-origin requests carry an explicit warning to verify physical presence.
    static func requiresInPersonWarning(_ req: Bonfire_V1_PairRequest) -> Bool {
        req.origin != .machine
    }

    static func spokenCode(_ code: String) -> String {
        "验证码 " + code.map(String.init).joined(separator: " ")
    }
}

/// Outcome of `GetPairRequest` (docs/protocol.md §9.8).
nonisolated enum PairRequestFetchResult: Equatable {
    case loaded(Bonfire_V1_PairRequest)
    case failed(String, retryable: Bool)
}

/// Outcome of `AnswerPairRequest` (docs/protocol.md §9.8; ui-guidelines 5.7, 5.11).
nonisolated enum PairRequestAnswerResult: Equatable {
    case done
    case gone(String)
    case maybeDone(String)
    case failed(String)
}

/// Deep-link target from a tapped `pair_request` push notification.
struct PairRequestRef: Equatable, Hashable, Sendable {
    let hubId: String
    let requestId: String
}

/// What the sign-in approval sheet is presenting.
enum PairApprovalTarget: Identifiable, Equatable {
    case approveLink(ApproveLink)
    case hubRequest(hubId: String, requestId: String, prefetched: Bonfire_V1_PairRequest? = nil)

    var id: String {
        switch self {
        case .approveLink(let link):
            "approve|\(link.hubURL)|\(link.requestID)|\(link.code)"
        case .hubRequest(let hubId, let requestId, _):
            "req|\(hubId)|\(requestId)"
        }
    }
}

extension Hub {
    /// Whether this hub advertised `pair_requests` in its latest Welcome (docs/protocol.md §2.4).
    var hasPairRequests: Bool {
        #if DEBUG
        if demo { return true }
        #endif
        if case .online(let w) = link.status { return w.capabilities.contains("pair_requests") }
        return false
    }

    /// Whether this owner device may approve sign-in requests on this hub.
    var canApprovePairRequests: Bool {
        account.role == "owner" && hasPairRequests
    }

    /// Pending sign-in requests shown on this space's home (owner only).
    var visiblePairRequests: [Bonfire_V1_PairRequest] {
        account.role == "owner" ? pairRequests.pending : []
    }

    /// Fetches one request's authoritative details via `GetPairRequest` (docs/protocol.md §9.8).
    func fetchPairRequest(id: String, expectedCode: String? = nil) async -> PairRequestFetchResult {
        await fetchPairRequest(id: id, expectedCode: expectedCode) { [link] body, timeout in
            try await link.call(body, timeout: timeout)
        }
    }

    func fetchPairRequest(
        id: String,
        expectedCode: String? = nil,
        send: (Envelope, Duration) async throws -> Envelope
    ) async -> PairRequestFetchResult {
        guard account.role == "owner" else {
            return .failed(PairRequestMatcher.notOwnerMessage, retryable: false)
        }
        #if DEBUG
        if demo {
            guard let req = pairRequests.request(id: id) else {
                return .failed("这条登录请求已过期或已被处理", retryable: false)
            }
            if let expectedCode, !expectedCode.isEmpty, req.matchCode != expectedCode {
                return .failed("二维码中的验证码与 Firelink 不一致，请重新扫描电脑屏幕上的二维码", retryable: false)
            }
            return .loaded(req)
        }
        #endif
        do {
            let reply = try await send(.with {
                $0.getPairRequest = .with { $0.requestID = id }
            }, .seconds(20))
            guard case .pairRequest(let req)? = reply.body else {
                return .failed("Firelink 没返回登录请求，再试一次", retryable: true)
            }
            if let expectedCode, !expectedCode.isEmpty, req.matchCode != expectedCode {
                return .failed("二维码中的验证码与 Firelink 不一致，请重新扫描电脑屏幕上的二维码", retryable: false)
            }
            return .loaded(req)
        } catch let e as HubError {
            switch e.code {
            case "not_found":
                return .failed("这条登录请求已过期或已被处理", retryable: false)
            case "forbidden":
                return .failed(PairRequestMatcher.notOwnerMessage, retryable: false)
            case "unsupported":
                return .failed("这个 Firelink 版本太旧，不支持登录请求", retryable: false)
            case "disconnected":
                return .failed("没连上 Firelink", retryable: true)
            case "timeout":
                return .failed("Firelink 没有回应，再试一次", retryable: true)
            default:
                let reason = plainReason(e) ?? (e.message.isEmpty ? "没拿到登录请求，再试一次" : e.message)
                return .failed(reason, retryable: true)
            }
        } catch {
            return .failed(plainReason(error) ?? "没拿到登录请求，再试一次", retryable: true)
        }
    }

    /// Approves or denies a sign-in request via `AnswerPairRequest` (docs/protocol.md §9.8).
    func answerPairRequest(id: String, approve: Bool, limited: Bool) async -> PairRequestAnswerResult {
        await answerPairRequest(id: id, approve: approve, limited: limited) { [link] body, timeout in
            try await link.call(body, timeout: timeout)
        }
    }

    func answerPairRequest(
        id: String,
        approve: Bool,
        limited: Bool,
        send: (Envelope, Duration) async throws -> Envelope
    ) async -> PairRequestAnswerResult {
        guard account.role == "owner" else {
            return .failed(PairRequestMatcher.notOwnerMessage)
        }
        #if DEBUG
        if demo {
            var store = pairRequests
            store.remove(id)
            pairRequests = store
            return .done
        }
        #endif
        do {
            _ = try await send(.with {
                $0.answerPairRequest = .with {
                    $0.requestID = id
                    $0.approve = approve
                    $0.limited = approve ? limited : false
                }
            }, .seconds(30))
            var store = pairRequests
            store.remove(id)
            pairRequests = store
            return .done
        } catch let e as HubError {
            if e.code == "not_found" {
                var store = pairRequests
                store.remove(id)
                pairRequests = store
                return .gone("这条登录请求已过期或已被处理")
            }
            if e.code == "forbidden" {
                return .failed(PairRequestMatcher.notOwnerMessage)
            }
            if e.code == "unsupported" {
                return .failed("这个 Firelink 版本太旧，不支持登录请求")
            }
            if e.inFlight || e.code == "timeout" {
                return .maybeDone("可能已经处理了，先看这条请求还在不在")
            }
            if e.code == "disconnected" {
                return .failed("没连上 Firelink，再点一次")
            }
            return .failed(plainReason(e) ?? (e.message.isEmpty ? "操作没完成，再试一次" : e.message))
        } catch {
            return .failed(plainReason(error) ?? "操作没完成，再试一次")
        }
    }
}

extension Hubs {
    /// Matches a scanned `bonfire://approve` link against paired spaces.
    func matchSpace(for link: ApproveLink) -> PairHubMatch {
        switch PairRequestMatcher.match(link: link, accounts: hubs.map(\.account)) {
        case .matched(let account):
            if let h = hub(account.hubId) { return .matched(h) }
            return .notFound
        case .notOwner(let account):
            if let h = hub(account.hubId) { return .notOwner(h) }
            return .notFound
        case .notFound:
            return .notFound
        }
    }

    /// Whether any paired hub is owned by this device (gates "扫码登录电脑" entry).
    var hasOwnerHub: Bool {
        hubs.contains { $0.account.role == "owner" }
    }
}
