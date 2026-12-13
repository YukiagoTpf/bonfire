import Foundation
import Network
import Observation
import OSLog
import Security
import UIKit
import SwiftProtobuf

/// The app's log (Console on a Mac, connected to the phone: subsystem
/// app.bonfire). Nothing secret goes in.
let appLog = Logger(subsystem: "app.bonfire", category: "link")

typealias Envelope = Bonfire_V1_Envelope

/// An error reply from the hub (docs/protocol.md §10).
struct HubError: LocalizedError {
    let code: String
    let message: String
    let inFlight: Bool
    var detail: Bonfire_V1_Error?

    init(code: String, message: String, inFlight: Bool = false, detail: Bonfire_V1_Error? = nil) {
        self.code = code
        self.message = message
        self.inFlight = inFlight || (detail?.inFlight == true)
        self.detail = detail
    }

    var errorDescription: String? { message }

    static let disconnected = HubError(code: "disconnected", message: "没有连上 Firelink")
    static let disconnectedInFlight = HubError(code: "disconnected", message: "等回复时和 Firelink 断开了", inFlight: true)
}

/// Close codes (docs/protocol.md §3.3).
enum CloseCode {
    static let version = 4400
    static let auth = 4401
    static let replaced = 4409
    static let revoked = 4410
    static let tooMany = 4429
    static let overloaded = 1013

    /// Codes after which the app must not reconnect.
    static let final: Set<Int> = [version, auth, replaced, revoked]
}

enum LinkStatus: Equatable {
    case connecting
    case online(Bonfire_V1_Welcome)
    /// Lost; retrying.
    case offline(since: Date, reason: String)
    /// The hub turned this device away for good (a close code).
    case rejected(Int)

    var isOnline: Bool { if case .online = self { true } else { false } }
    var isOffline: Bool { if case .offline = self { true } else { false } }
}

/// One connection to a hub (docs/protocol.md §3): says hello, lets the owner
/// subscribe, and reconnects with backoff until stopped or rejected.
@Observable
final class HubLink {
    private(set) var status: LinkStatus = .connecting {
        didSet { for l in statusListeners.values { l.yield(status) } }
    }
    /// Whether the active connection reaches this space directly or through a
    /// relaying personal hub (docs/spaces.md §2.3, §3.2).
    private(set) var transport: SpaceTransport = .direct

    @ObservationIgnored private let url: String
    @ObservationIgnored private let token: String
    @ObservationIgnored private let deviceId: String
    /// Runs after every hello, e.g. to subscribe.
    @ObservationIgnored var onOnline: ((HubLink) async throws -> Void)?
    /// Runs when the hub turns this device away (a close code).
    @ObservationIgnored var onRejected: ((Int) -> Void)?
    /// Supplies an HTTPS CONNECT relay route when direct connection fails
    /// (docs/spaces.md §2.3). Wired by `Hubs` from online hubs' `LinkedSpace`s.
    @ObservationIgnored var relayProvider: (() -> RelayRoute?)?
    /// Active URLSession for HTTP/WebSocket calls on this link (relay proxy session
    /// while connected through a relay, otherwise the shared direct session).
    @ObservationIgnored private var relaySession: URLSession?
    @ObservationIgnored private var activeRelayRoute: RelayRoute?

    /// URLSession matching the active transport (direct or relay proxy), keeping
    /// the space's certificate pin via `HubTrust.shared`.
    var urlSession: URLSession { relaySession ?? Self.session }

    @ObservationIgnored private var ids: UInt64 = 0
    /// Requests waiting for their replies, with the connection they went out
    /// on: a connection that ends fails its own, not those of the next one.
    @ObservationIgnored private var pending: [UInt64: (conn: Int, reply: CheckedContinuation<Envelope, Error>)] = [:]
    /// Counts connections.
    @ObservationIgnored private var conn = 0
    @ObservationIgnored private var listeners: [UUID: AsyncStream<Envelope>.Continuation] = [:]
    @ObservationIgnored private var statusListeners: [UUID: AsyncStream<LinkStatus>.Continuation] = [:]
    @ObservationIgnored private var socket: URLSessionWebSocketTask?
    @ObservationIgnored private var loop: Task<Void, Never>?
    /// Closed for the background: a request in the foreground dials again.
    @ObservationIgnored private var suspended = false
    /// Closed for good: never dials again.
    @ObservationIgnored private var stopped = false
    /// Whether the app is in front, for a request on a suspended link.
    @ObservationIgnored var inForeground: () -> Bool = { UIApplication.shared.applicationState != .background }
    @ObservationIgnored private var wake: CheckedContinuation<Bool, Never>?
    @ObservationIgnored private var pauses = 0
    @ObservationIgnored private var lastHeard = Date()
    /// When the hub was last lost (or the link started), until it is back.
    @ObservationIgnored private var downSince: Date?
    /// The connection just dropped was dead: reconnect without the backoff.
    @ObservationIgnored private var hurry = false
    /// Dial on a new TCP connection, not one kept from before: back from
    /// the background, the system may hand out one that died meanwhile, and
    /// every dial on it fails at once ("The network connection was lost",
    /// ten in a row on an iPhone, F14).
    @ObservationIgnored private var freshSocket = false
    /// Why and when the app ended a connection, by its number, for its
    /// drop: the end itself may only come once the app is back from being
    /// suspended.
    @ObservationIgnored private var ending: [Int: (why: String, at: Date)] = [:]
    /// How the connections ended since the last hello, for the next one
    /// (docs/protocol.md §3.5).
    @ObservationIgnored private var drops: [Bonfire_V1_LinkDrop] = []

    static let protocolVersion: UInt32 = 1
    /// Capabilities advertised in `ClientHello` (docs/protocol.md §2.4, §3.6, §5.9, §5.11, §5.12, §9.8, §11.7, §11.13).
    static let clientCapabilities: [String] = ["terminal", "hub_update", "ledger", "plugins", "hub_plugins", "spaces", "fire_keeper_swap", "headless_move", "pair_requests", "add_project", "remove_project", "user_leaders", "user_workers", "task_groups", "fleet_resume"]
    static let callTimeout: Duration = .seconds(40)
    private static let backoffMin = 1.0
    private static let backoffMax = 30.0
    private static let stableAfter = 10.0
    private static let pingEvery: Duration = .seconds(20)
    /// Three pings without a pong (docs/protocol.md §3.2).
    private static let deadAfter = 60.0
    /// Lost for less than this, the link shows as connecting, not offline
    /// (docs/protocol.md §3.2).
    private static let offlineAfter = 5.0
    /// How long a connection that looks open has to answer a ping when the
    /// app comes back to the foreground.
    private static let checkTimeout: Duration = .seconds(3)
    /// How long a request waits for the hub to come back before it fails.
    private static let waitForHub: Duration = .seconds(10)
    /// The hub sends up to 2 MiB in a message; the system's default is 1 MiB,
    /// and a bigger one ends the connection.
    private static let maxMessage = 4 << 20
    private static let maxDrops = 10

    private static let session: URLSession = {
        let c = URLSessionConfiguration.default
        c.timeoutIntervalForRequest = 15
        c.waitsForConnectivity = false
        return URLSession(configuration: c, delegate: HubTrust.shared, delegateQueue: nil)
    }()

    nonisolated private static let proxyVerifyQueue = DispatchQueue(label: "app.bonfire.relay.tls-verify")

    /// Builds a `URLSessionConfiguration` that tunnels to this space through the
    /// relaying personal hub as a standard HTTPS CONNECT proxy (docs/spaces.md §2.2–2.3).
    /// Outer TLS to the personal hub verifies its certificate pin (when set) via
    /// `NWProtocolTLS.Options`; proxy credentials are attached only to `ProxyConfiguration`
    /// (`Proxy-Authorization: Basic` on the outer CONNECT handshake) and never in
    /// `httpAdditionalHeaders`, so personal-hub credentials cannot leak inside the
    /// tunnel to the target space. Inner TLS to the target space runs end-to-end
    /// against the target's own URL and is verified by `HubTrust.shared`.
    nonisolated static func proxyConfiguration(for route: RelayRoute) -> URLSessionConfiguration {
        let c = URLSessionConfiguration.ephemeral
        c.timeoutIntervalForRequest = 15
        c.waitsForConnectivity = false
        let tlsOptions = NWProtocolTLS.Options()
        if let pin = route.proxyPin, !pin.isEmpty {
            sec_protocol_options_set_verify_block(
                tlsOptions.securityProtocolOptions,
                { _, secTrust, completion in
                    let trust = sec_trust_copy_ref(secTrust).takeRetainedValue()
                    completion(HubTrust.matchesPin(trust, pin: pin))
                },
                proxyVerifyQueue
            )
        }
        if route.proxyPort > 0, let port = NWEndpoint.Port(rawValue: UInt16(clamping: route.proxyPort)) {
            var proxy = ProxyConfiguration(
                httpCONNECTProxy: .hostPort(host: .init(route.proxyHost), port: port),
                tlsOptions: tlsOptions
            )
            if !route.proxyDeviceId.isEmpty && !route.proxyToken.isEmpty {
                proxy.applyCredential(username: route.proxyDeviceId, password: route.proxyToken)
            }
            c.proxyConfigurations = [proxy]
        }
        return c
    }

    private func session(for route: RelayRoute?) -> URLSession {
        guard let route else {
            relaySession?.invalidateAndCancel()
            relaySession = nil
            activeRelayRoute = nil
            return Self.session
        }
        if activeRelayRoute == route, let existing = relaySession { return existing }
        relaySession?.invalidateAndCancel()
        let s = URLSession(configuration: Self.proxyConfiguration(for: route), delegate: HubTrust.shared, delegateQueue: nil)
        relaySession = s
        activeRelayRoute = route
        return s
    }

    #if DEBUG
    /// Test and demo hook to inspect relay/offline UI states without live sockets.
    func setDebugTransport(_ next: SpaceTransport) {
        transport = next
    }
    #endif

    init(url: String, token: String, deviceId: String) {
        self.url = url
        self.token = token
        self.deviceId = deviceId
    }

    /// The hub's events, in order, from now on.
    func events() -> AsyncStream<Envelope> {
        let id = UUID()
        let (stream, cont) = AsyncStream.makeStream(of: Envelope.self)
        listeners[id] = cont
        cont.onTermination = { [weak self] _ in
            Task { @MainActor in
                self?.listeners[id] = nil
                appLog.debug("event listener gone; \(self?.listeners.count ?? 0, privacy: .public) left")
            }
        }
        return stream
    }

    /// The status now and on every change.
    func statuses() -> AsyncStream<LinkStatus> {
        let id = UUID()
        let (stream, cont) = AsyncStream.makeStream(of: LinkStatus.self, bufferingPolicy: .bufferingNewest(1))
        statusListeners[id] = cont
        cont.yield(status)
        cont.onTermination = { [weak self] _ in
            Task { @MainActor in self?.statusListeners[id] = nil }
        }
        return stream
    }

    func start() {
        guard loop == nil, !stopped else { return }
        if case .rejected = status { return }
        suspended = false
        markDown("connecting")
        loop = Task { await run() }
    }

    /// Long in the background (pushes take over): closes the connection
    /// until start(), or a request made back in the foreground
    /// (docs/protocol.md §3.2).
    func suspend() {
        guard !stopped else { return }
        if loop != nil { appLog.info("link suspended") }
        end()
        if case .rejected = status { return }
        suspended = true
    }

    /// For good (the hub removed, or paired again on a new link): nothing
    /// dials it again.
    func stop() {
        stopped = true
        suspended = false
        end()
    }

    private func end() {
        loop?.cancel()
        loop = nil
        if socket != nil { ending[conn] = ("stopped", .now) }
        socket?.cancel(with: .normalClosure, reason: nil)
        socket = nil
        downSince = nil
        transport = .direct
        relaySession?.invalidateAndCancel()
        relaySession = nil
        activeRelayRoute = nil
        wakeUp(false)
        if case .rejected = status { return }
        status = .offline(since: .now, reason: "stopped")
    }

    /// Back in the foreground, or pulled to refresh: reconnects now instead
    /// of waiting out the backoff. A connection that looks open may have
    /// died while the app slept (or the network moved): it must answer a
    /// ping soon, or it is dropped and dialled again at once.
    func kick() {
        freshSocket = true
        wakeUp(true)
        guard let task = socket, status.isOnline else { return }
        let asked = Date()
        task.sendPing { [weak self] err in
            guard err == nil else { return }
            Task { @MainActor in self?.lastHeard = .now }
        }
        Task {
            try? await Task.sleep(for: Self.checkTimeout)
            guard socket === task, lastHeard < asked else { return }
            appLog.info("connection \(self.conn, privacy: .public) did not answer a ping; dialling again")
            drop(task, "foreground check")
        }
    }

    /// Ends a connection found dead; the loop dials again without waiting.
    private func drop(_ task: URLSessionWebSocketTask, _ why: String) {
        guard socket === task else { return }
        hurry = true
        ending[conn] = (why, .now)
        task.cancel(with: .goingAway, reason: nil)
    }

    /// The hub is not there (yet): "connecting" for the first seconds after
    /// it was lost, offline after that (docs/protocol.md §3.2).
    private func markDown(_ reason: String) {
        let since = downSince ?? .now
        downSince = since
        let left = Self.offlineAfter - Date().timeIntervalSince(since)
        guard left > 0 else {
            if case .offline = status {} else { status = .offline(since: since, reason: reason) }
            return
        }
        if status != .connecting { status = .connecting }
        Task {
            try? await Task.sleep(for: .seconds(left))
            guard downSince == since, status == .connecting else { return }
            status = .offline(since: since, reason: reason)
        }
    }

    private func run() async {
        var backoff = Self.backoffMin
        while !Task.isCancelled {
            let opened = Date()
            // Always try direct first (docs/spaces.md §2.3).
            let direct = await connect(via: nil)
            if Task.isCancelled { return }
            if CloseCode.final.contains(direct.code) {
                transport = .direct
                status = .rejected(direct.code)
                loop = nil
                onRejected?(direct.code)
                return
            }
            var code = direct.code
            // Direct failed before Welcome: try the personal hub's HTTPS relay if configured.
            if !direct.welcomed, let route = relayProvider?() {
                appLog.info("direct connection failed; trying relay via \(route.viaHubId, privacy: .public)")
                let relayed = await connect(via: route)
                if Task.isCancelled { return }
                code = relayed.code
                if CloseCode.final.contains(code) {
                    transport = .direct
                    status = .rejected(code)
                    loop = nil
                    onRejected?(code)
                    return
                }
            }
            transport = .direct
            markDown("closed \(code)")
            if hurry {
                hurry = false
                backoff = Self.backoffMin
                continue
            }
            if Date().timeIntervalSince(opened) > Self.stableAfter { backoff = Self.backoffMin }
            var wait = backoff * Double.random(in: 0.7...1.0)
            if code == CloseCode.overloaded { wait = max(wait, 5) }
            let kicked = await pause(wait)
            backoff = kicked ? Self.backoffMin : min(backoff * 2, Self.backoffMax)
        }
    }

    /// Sleeps, or returns early (true) when kicked.
    private func pause(_ seconds: Double) async -> Bool {
        pauses += 1
        let n = pauses
        return await withTaskCancellationHandler {
            await withCheckedContinuation { c in
                wake = c
                Task {
                    try? await Task.sleep(for: .seconds(seconds))
                    if self.pauses == n { self.wakeUp(false) }
                }
            }
        } onCancel: {
            Task { @MainActor in self.wakeUp(false) }
        }
    }

    private func wakeUp(_ kicked: Bool) {
        wake?.resume(returning: kicked)
        wake = nil
    }

    /// One connection, from dial to close. Returns `(closeCode, welcomed)`.
    private func connect(via relay: RelayRoute?) async -> (code: Int, welcomed: Bool) {
        guard let u = wsURL() else { return (0, false) }
        let activeSession = session(for: relay)
        if freshSocket {
            freshSocket = false
            await activeSession.flush()
        }
        var req = URLRequest(url: u)
        req.setValue("Bonfire \(token)", forHTTPHeaderField: "Authorization")
        let task = activeSession.webSocketTask(with: req)
        task.maximumMessageSize = Self.maxMessage
        socket = task
        conn += 1
        let me = conn
        let opened = Date()
        let network = NetworkWatch.shared.now
        var welcomed = false
        lastHeard = .now
        task.resume()
        appLog.info("connection \(me, privacy: .public) opening on \(network, privacy: .public)")

        let hello = Task {
            do {
                let told = drops
                let reply = try await request(Envelope.with {
                    $0.clientHello = .with {
                        $0.protocolVersion = Self.protocolVersion
                        $0.appVersion = Self.appVersion
                        $0.platform = Self.platform
                        $0.deviceID = deviceId
                        // hub_update: a newer firelink comes as an event (docs/protocol.md §3.6).
                        // ledger: canonical projects, tasks, ledger and Fire Keeper (docs/protocol.md §5.9).
                        // plugins: owner-only machine plugin management (docs/protocol.md §11.13).
                        // hub_plugins: Firelink's own plugins and owner tool-call approvals (§11.14).
                        // spaces: LinkedSpace waiting counts and CONNECT relay discovery (docs/protocol.md §11.7).
                        // pair_requests: owner approval of desktop sign-in requests (docs/protocol.md §9.8).
                        $0.capabilities = Self.clientCapabilities
                        $0.drops = told
                    }
                })
                guard case .welcome(let w) = reply.body else { throw HubError(code: "internal", message: "no welcome") }
                welcomed = true
                drops.removeFirst(min(told.count, drops.count))
                downSince = nil
                transport = relay.map { .relay(viaHubId: $0.viaHubId, viaName: $0.viaHubName) } ?? .direct
                status = .online(w)
                appLog.info("connection \(me, privacy: .public) online, hub \(w.serverVersion, privacy: .public)")
                try await onOnline?(self)
            } catch {
                appLog.error("connection \(me, privacy: .public) hello failed: \(error.localizedDescription, privacy: .public)")
                if !Task.isCancelled {
                    if ending[me] == nil { ending[me] = ("hello failed: \(Self.describe(error))", .now) }
                    task.cancel(with: .goingAway, reason: nil)
                }
            }
        }
        let pinger = Task {
            while !Task.isCancelled {
                try? await Task.sleep(for: Self.pingEvery)
                if Task.isCancelled { return }
                if Date().timeIntervalSince(lastHeard) > Self.deadAfter {
                    ending[me] = ("no pong", .now)
                    task.cancel(with: .goingAway, reason: nil)
                    return
                }
                task.sendPing { [weak self] err in
                    guard err == nil else { return }
                    Task { @MainActor in self?.lastHeard = .now }
                }
            }
        }

        var failure: Error?
        while true {
            let msg: URLSessionWebSocketTask.Message
            do {
                msg = try await task.receive()
            } catch {
                failure = error
                break
            }
            lastHeard = .now
            guard case .data(let data) = msg else { continue }
            let env: Envelope
            do {
                env = try Envelope(serializedBytes: data)
            } catch {
                appLog.error("dropped a message of \(data.count, privacy: .public) bytes: \(error.localizedDescription, privacy: .public)")
                continue
            }
            if env.replyTo != 0 {
                pending.removeValue(forKey: env.replyTo)?.reply.resume(returning: env)
            } else {
                for l in listeners.values { l.yield(env) }
            }
        }

        hello.cancel()
        pinger.cancel()
        if socket === task { socket = nil }
        if !welcomed { freshSocket = true }
        failPending(for: me)
        let end = ending.removeValue(forKey: me) ?? (failure.map { "receive failed: \(Self.describe($0))" } ?? "closed", .now)
        let reason = end.why
        let now = NetworkWatch.shared.now
        drops.append(.with {
            $0.conn = UInt32(me)
            $0.openedAt = Int64(opened.timeIntervalSince1970 * 1000)
            $0.closedAt = Int64(end.at.timeIntervalSince1970 * 1000)
            $0.reason = reason
            $0.closeCode = Int32(task.closeCode.rawValue)
            $0.network = now == network ? now : "\(network)->\(now)"
            $0.foreground = UIApplication.shared.applicationState != .background
            $0.welcomed = welcomed
        })
        if drops.count > Self.maxDrops { drops.removeFirst(drops.count - Self.maxDrops) }
        appLog.info("connection \(me, privacy: .public) closed (\(task.closeCode.rawValue, privacy: .public)): \(reason, privacy: .public)")
        return (task.closeCode.rawValue, welcomed)
    }

    /// An error with its domain and code, and the underlying one's, e.g.
    /// "NSPOSIXErrorDomain 57: Socket is not connected".
    nonisolated private static func describe(_ error: Error) -> String {
        let e = error as NSError
        var s = "\(e.domain) \(e.code): \(e.localizedDescription)"
        if let u = e.userInfo[NSUnderlyingErrorKey] as? NSError { s += " (\(u.domain) \(u.code))" }
        return s
    }

    /// An HTTP request to the hub with this device's token (docs/protocol.md
    /// §3.4), for files.
    func httpRequest(_ path: String, query: [URLQueryItem] = [], method: String = "GET") -> URLRequest? {
        guard var c = URLComponents(string: url + path) else { return nil }
        if !query.isEmpty {
            c.queryItems = query
            // A "+" would read as a space.
            c.percentEncodedQuery = c.percentEncodedQuery?.replacingOccurrences(of: "+", with: "%2B")
        }
        guard let u = c.url else { return nil }
        var req = URLRequest(url: u)
        req.httpMethod = method
        req.setValue("Bonfire \(token)", forHTTPHeaderField: "Authorization")
        return req
    }

    private func wsURL() -> URL? {
        var s = url
        if s.hasPrefix("https://") { s = "wss://" + s.dropFirst(8) }
        else if s.hasPrefix("http://") { s = "ws://" + s.dropFirst(7) }
        return URL(string: s + "/v1/client")
    }

    /// Sends a request and waits for the reply; error replies throw HubError.
    /// While the hub is being reconnected it waits for it a little first, and
    /// a request the connection could not even write goes again on the next.
    func call(_ body: Envelope, timeout: Duration = callTimeout) async throws -> Envelope {
        for attempt in 0..<2 {
            guard await waitOnline(min(timeout, Self.waitForHub)) else { break }
            do {
                return try await request(body, timeout: timeout)
            } catch is NotSent {
                appLog.info("a request could not be written (attempt \(attempt + 1, privacy: .public))")
            }
        }
        throw HubError.disconnected
    }

    /// A new connection issues its own subscription with a fresh cursor.
    func subscribeFleet(_ subscription: Bonfire_V1_Subscribe) async throws {
        guard let task = socket, status.isOnline else { throw HubError.disconnected }
        do {
            _ = try await request(.with { $0.subscribe = subscription })
        } catch {
            drop(task, "fleet subscription failed")
            throw error
        }
    }

    /// Never left the phone: safe to send again.
    private struct NotSent: Error {}

    /// Waits for the hub, waking the loop if it is waiting out a backoff,
    /// or dialling again if it was suspended and the app is in front (F14);
    /// false if it does not come in time, was stopped or turned this device
    /// away.
    private func waitOnline(_ timeout: Duration) async -> Bool {
        if status.isOnline && socket != nil { return true }
        if loop == nil && suspended && inForeground() {
            appLog.info("a request in the foreground: dialling the suspended link")
            start()
            kick()
        }
        guard loop != nil else { return false }
        wakeUp(true)
        let deadline = ContinuousClock.now + timeout
        while ContinuousClock.now < deadline && !Task.isCancelled {
            try? await Task.sleep(for: .milliseconds(100))
            if status.isOnline && socket != nil { return true }
            if case .rejected = status { return false }
        }
        return false
    }

    /// Fails all in-flight requests still awaiting replies on `connID` when the socket drops.
    func failPending(for connID: Int) {
        for (id, p) in pending where p.conn == connID {
            pending[id] = nil
            p.reply.resume(throwing: HubError.disconnectedInFlight)
        }
    }

    #if DEBUG
    func enqueuePendingForTest(conn connID: Int, _ reply: CheckedContinuation<Envelope, Error>) {
        ids += 1
        pending[ids] = (conn: connID, reply: reply)
    }
    #endif

    /// One request on the connection there is now.
    private func request(_ body: Envelope, timeout: Duration = callTimeout) async throws -> Envelope {
        guard let task = socket else { throw NotSent() }
        let on = conn
        ids += 1
        let id = ids
        var env = body
        env.v = Self.protocolVersion
        env.id = id
        let data: Data = try env.serializedBytes()
        let timer = Task {
            try await Task.sleep(for: timeout)
            pending.removeValue(forKey: id)?.reply.resume(throwing: HubError(code: "timeout", message: "Firelink 没有回应", inFlight: true))
        }
        defer { timer.cancel() }
        let reply = try await withCheckedThrowingContinuation { c in
            pending[id] = (on, c)
            task.send(.data(data)) { err in
                guard let err else { return }
                let why = "send failed: \(Self.describe(err))"
                Task { @MainActor in
                    // Never left the phone: resolve as NotSent before dropping the connection.
                    self.pending.removeValue(forKey: id)?.reply.resume(throwing: NotSent())
                    self.drop(task, why)
                }
            }
        }
        if reply.hasError {
            throw HubError(code: reply.error.code, message: reply.error.message, detail: reply.error)
        }
        return reply
    }

    /// Sends a request without waiting: for the last word of a page that is
    /// going away.
    func send(_ body: Envelope) {
        Task { _ = try? await call(body) }
    }

    /// Sends an event; false if not connected.
    @discardableResult
    func notify(_ body: Envelope) -> Bool {
        guard let task = socket else { return false }
        var env = body
        env.v = Self.protocolVersion
        env.id = 0
        guard let data: Data = try? env.serializedBytes() else { return false }
        task.send(.data(data)) { _ in }
        return true
    }

    static let appVersion = Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? "0"

    /// "ios" or "ipados" (docs/protocol.md §3.1).
    static var platform: String {
        ProcessInfo.processInfo.isiOSAppOnMac ? "macos" : (UIDevice.current.userInterfaceIdiom == .pad ? "ipados" : "ios")
    }
}

/// The network the phone is on, for the drops' log (docs/protocol.md §3.5):
/// "wifi", "cellular", "wired", "other" or "none", with "+vpn" when a VPN
/// (such as Clash) carries the traffic.
final class NetworkWatch {
    static let shared = NetworkWatch()

    private(set) var now = "unknown"
    private let monitor = NWPathMonitor()

    private init() {
        monitor.pathUpdateHandler = { [weak self] path in
            MainActor.assumeIsolated { self?.now = Self.describe(path) }
        }
        monitor.start(queue: .main)
    }

    private static func describe(_ p: NWPath) -> String {
        guard p.status == .satisfied else { return "none" }
        let kinds: [(NWInterface.InterfaceType, String)] = [(.wifi, "wifi"), (.cellular, "cellular"), (.wiredEthernet, "wired")]
        let real = kinds.first { k in p.availableInterfaces.contains { $0.type == k.0 } }?.1 ?? "other"
        let vpn = p.availableInterfaces.contains { $0.type == .other && ($0.name.hasPrefix("utun") || $0.name.hasPrefix("ipsec")) }
        return vpn ? real + "+vpn" : real
    }
}
