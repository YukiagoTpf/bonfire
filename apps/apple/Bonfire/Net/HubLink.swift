import Foundation
import Observation
import OSLog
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
    var detail: Bonfire_V1_Error?

    var errorDescription: String? { message }

    static let disconnected = HubError(code: "disconnected", message: "没有连上 hub")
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
}

/// One connection to a hub (docs/protocol.md §3): says hello, lets the owner
/// subscribe, and reconnects with backoff until stopped or rejected.
@Observable
final class HubLink {
    private(set) var status: LinkStatus = .connecting {
        didSet { for l in statusListeners.values { l.yield(status) } }
    }

    @ObservationIgnored private let url: String
    @ObservationIgnored private let token: String
    @ObservationIgnored private let deviceId: String
    /// Runs after every hello, e.g. to subscribe.
    @ObservationIgnored var onOnline: ((HubLink) async throws -> Void)?
    /// Runs when the hub turns this device away (a close code).
    @ObservationIgnored var onRejected: ((Int) -> Void)?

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
    @ObservationIgnored private var wake: CheckedContinuation<Bool, Never>?
    @ObservationIgnored private var pauses = 0
    @ObservationIgnored private var lastHeard = Date()

    static let protocolVersion: UInt32 = 1
    static let callTimeout: Duration = .seconds(40)
    private static let backoffMin = 1.0
    private static let backoffMax = 30.0
    private static let stableAfter = 10.0
    private static let pingEvery: Duration = .seconds(20)
    /// Three pings without a pong (docs/protocol.md §3.2).
    private static let deadAfter = 60.0

    private static let session: URLSession = {
        let c = URLSessionConfiguration.default
        c.timeoutIntervalForRequest = 15
        c.waitsForConnectivity = false
        return URLSession(configuration: c)
    }()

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
        guard loop == nil else { return }
        if case .rejected = status { return }
        loop = Task { await run() }
    }

    func stop() {
        loop?.cancel()
        loop = nil
        socket?.cancel(with: .normalClosure, reason: nil)
        socket = nil
        wakeUp(false)
        if case .rejected = status { return }
        status = .offline(since: .now, reason: "stopped")
    }

    /// Reconnects now instead of waiting out the backoff (back in the foreground).
    func kick() { wakeUp(true) }

    private func run() async {
        var backoff = Self.backoffMin
        while !Task.isCancelled {
            let opened = Date()
            let code = await connect()
            if Task.isCancelled { return }
            if CloseCode.final.contains(code) {
                status = .rejected(code)
                loop = nil
                onRejected?(code)
                return
            }
            if case .offline = status {} else { status = .offline(since: .now, reason: "closed \(code)") }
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

    /// One connection, from dial to close. Returns the close code (0 if none).
    private func connect() async -> Int {
        guard let u = wsURL() else { return 0 }
        var req = URLRequest(url: u)
        req.setValue("Bonfire \(token)", forHTTPHeaderField: "Authorization")
        let task = Self.session.webSocketTask(with: req)
        socket = task
        conn += 1
        let me = conn
        lastHeard = .now
        task.resume()
        appLog.info("connection \(me, privacy: .public) opening")

        let hello = Task {
            do {
                let reply = try await call(Envelope.with {
                    $0.clientHello = .with {
                        $0.protocolVersion = Self.protocolVersion
                        $0.appVersion = Self.appVersion
                        $0.platform = Self.platform
                        $0.deviceID = deviceId
                        $0.capabilities = ["terminal"]
                    }
                })
                guard case .welcome(let w) = reply.body else { throw HubError(code: "internal", message: "no welcome") }
                status = .online(w)
                appLog.info("connection \(me, privacy: .public) online, hub \(w.serverVersion, privacy: .public)")
                try await onOnline?(self)
            } catch {
                appLog.error("connection \(me, privacy: .public) hello failed: \(error.localizedDescription, privacy: .public)")
                if !Task.isCancelled { task.cancel(with: .goingAway, reason: nil) }
            }
        }
        let pinger = Task {
            while !Task.isCancelled {
                try? await Task.sleep(for: Self.pingEvery)
                if Task.isCancelled { return }
                if Date().timeIntervalSince(lastHeard) > Self.deadAfter {
                    task.cancel(with: .goingAway, reason: nil)
                    return
                }
                task.sendPing { [weak self] err in
                    guard err == nil else { return }
                    Task { @MainActor in self?.lastHeard = .now }
                }
            }
        }

        while true {
            guard let msg = try? await task.receive() else { break }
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
        for (id, p) in pending where p.conn == me {
            pending[id] = nil
            p.reply.resume(throwing: HubError.disconnected)
        }
        appLog.info("connection \(me, privacy: .public) closed (\(task.closeCode.rawValue, privacy: .public))")
        return task.closeCode.rawValue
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
    func call(_ body: Envelope, timeout: Duration = callTimeout) async throws -> Envelope {
        guard let task = socket else { throw HubError.disconnected }
        let on = conn
        ids += 1
        let id = ids
        var env = body
        env.v = Self.protocolVersion
        env.id = id
        let data: Data = try env.serializedBytes()
        let timer = Task {
            try await Task.sleep(for: timeout)
            pending.removeValue(forKey: id)?.reply.resume(throwing: HubError(code: "timeout", message: "hub 没有回应"))
        }
        defer { timer.cancel() }
        let reply = try await withCheckedThrowingContinuation { c in
            pending[id] = (on, c)
            task.send(.data(data)) { err in
                guard err != nil else { return }
                Task { @MainActor in self.pending.removeValue(forKey: id)?.reply.resume(throwing: HubError.disconnected) }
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
