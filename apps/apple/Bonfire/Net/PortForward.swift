import Foundation
import Network

/// Port forwarding (docs/protocol.md §9.6): the phone listens on a loopback
/// port and passes each connection to that port on a machine through the
/// hub, so a page the agent serves opens in the app, hot reload and all.
final class PortForwards {
    static let shared = PortForwards()

    private var forwards: [String: PortForward] = [:]
    /// What the pages' chips say, by key.
    private var pages: [String: Page] = [:]
    private var checks: [String: Task<Page, Never>] = [:]

    struct Page {
        /// Something answered on the port.
        var up = false
        var title = ""
        var at = Date.now
    }

    private static let recheckAfter: TimeInterval = 60

    static func key(_ link: HubLink, _ machine: String, _ env: String, _ port: UInt16) -> String {
        "\(ObjectIdentifier(link).hashValue)|\(machine)/\(env):\(port)"
    }

    /// The local port that reaches the machine's port, listening from now on.
    func open(_ link: HubLink, machine: String, env: String, port: UInt16) async throws -> UInt16 {
        let k = Self.key(link, machine, env, port)
        if let f = forwards[k], let local = f.local { return local }
        let f = forwards[k] ?? PortForward(link: link, machine: machine, env: env, port: port) { [weak self] in
            self?.forwards[k] = nil
        }
        forwards[k] = f
        return try await f.start()
    }

    /// Why the last connection to the port failed, in words for the page.
    func failure(_ key: String) -> String? { forwards[key]?.failure }

    func remember(_ title: String, for key: String) {
        pages[key] = Page(up: true, title: title)
    }

    /// Whether the page answers and its title, asked through the tunnel
    /// once a minute at most. Not cancelled with the chip that asked: the
    /// others asking wait for the same answer.
    func page(_ link: HubLink, machine: String, env: String, port: UInt16) async -> Page {
        let k = Self.key(link, machine, env, port)
        if let p = pages[k], Date.now.timeIntervalSince(p.at) < Self.recheckAfter { return p }
        if let c = checks[k] { return await c.value }
        let c = Task { await fetch(link, machine: machine, env: env, port: port) }
        checks[k] = c
        let p = await c.value
        checks[k] = nil
        pages[k] = p
        return p
    }

    private func fetch(_ link: HubLink, machine: String, env: String, port: UInt16) async -> Page {
        guard let local = try? await open(link, machine: machine, env: env, port: port),
              let url = URL(string: "http://localhost:\(local)/") else { return Page() }
        var req = URLRequest(url: url, timeoutInterval: 8)
        req.setValue("text/html", forHTTPHeaderField: "Accept")
        guard let (data, _) = try? await URLSession.shared.data(for: req) else { return Page() }
        return Page(up: true, title: Self.htmlTitle(String(decoding: data.prefix(64 << 10), as: UTF8.self)) ?? "")
    }

    static func htmlTitle(_ html: String) -> String? {
        guard let open = html.range(of: "<title", options: .caseInsensitive),
              let start = html[open.upperBound...].firstIndex(of: ">"),
              let end = html[start...].range(of: "</title>", options: .caseInsensitive) else { return nil }
        let t = html[html.index(after: start)..<end.lowerBound].trimmingCharacters(in: .whitespacesAndNewlines)
        return t.isEmpty ? nil : t.replacingOccurrences(of: "&amp;", with: "&")
    }
}

/// One machine's port: a loopback listener whose connections each become
/// a tunnel.
private final class PortForward {
    let link: HubLink
    let machine: String
    let env: String
    let port: UInt16
    private(set) var local: UInt16?

    private(set) var failure: String?

    private var listeners: [NWListener] = []
    private var conns: [String: Tunnel] = [:]
    private var pumps: [Task<Void, Never>] = []
    private let onGone: () -> Void
    private var ids = 0

    private final class Tunnel {
        let conn: NWConnection
        var received: UInt64 = 0
        init(_ conn: NWConnection) { self.conn = conn }
    }

    init(link: HubLink, machine: String, env: String, port: UInt16, onGone: @escaping () -> Void) {
        self.link = link
        self.machine = machine
        self.env = env
        self.port = port
        self.onGone = onGone
    }

    /// Listens on the same port when it is free (pages that name their
    /// own address keep working), else on any.
    func start() async throws -> UInt16 {
        if let local { return local }
        var last: Error = HubError(code: "internal", message: "listen failed")
        // In the simulator, or as an iPad app on a Mac, the phone's loopback
        // is the computer's: the same port would have the machine dial the
        // phone's own listener, round and round.
        let sameHost = ProcessInfo.processInfo.isiOSAppOnMac || ProcessInfo.processInfo.environment["SIMULATOR_DEVICE_NAME"] != nil
        for want in sameHost ? [0] : [port, 0] {
            do {
                let p = try await listen("127.0.0.1", want)
                // localhost may be ::1 to the page: the same port there too, if it can.
                _ = try? await listen("::1", p)
                local = p
                follow()
                return p
            } catch {
                last = error
            }
        }
        throw last
    }

    /// Listens on a loopback address: this phone's own apps only.
    private func listen(_ host: NWEndpoint.Host, _ port: UInt16) async throws -> UInt16 {
        let params = NWParameters.tcp
        params.requiredLocalEndpoint = .hostPort(host: host, port: port == 0 ? .any : NWEndpoint.Port(rawValue: port) ?? .any)
        let l = try NWListener(using: params)
        l.newConnectionHandler = { [weak self] c in
            MainActor.assumeIsolated { self?.accept(c) }
        }
        return try await withCheckedThrowingContinuation { (cont: CheckedContinuation<UInt16, Error>) in
            var done = false
            l.stateUpdateHandler = { [weak self] st in
                MainActor.assumeIsolated {
                    switch st {
                    case .ready:
                        if !done, let p = l.port?.rawValue {
                            done = true
                            self?.listeners.append(l)
                            cont.resume(returning: p)
                        }
                    case .failed(let e), .waiting(let e):
                        l.cancel()
                        if !done {
                            done = true
                            cont.resume(throwing: e)
                        } else {
                            // Suspended too long, say: start over next time.
                            self?.stop()
                        }
                    default: break
                    }
                }
            }
            l.start(queue: .main)
        }
    }

    /// Passes the machine's bytes to their connections; the hub lost ends
    /// them all.
    private func follow() {
        let events = link.events()
        let statuses = link.statuses()
        pumps = [
            Task { [weak self] in
                for await ev in events {
                    switch ev.body {
                    case .tunnelData(let d): self?.data(d.tunnelID, d.data)
                    case .tunnelClose(let c): self?.closed(c.tunnelID)
                    default: break
                    }
                }
            },
            Task { [weak self] in
                for await st in statuses where !st.isOnline { self?.closeAll() }
            },
        ]
    }

    private func accept(_ c: NWConnection) {
        ids += 1
        let id = "p\(ids)-\(UInt32.random(in: 0...UInt32.max))"
        let t = Tunnel(c)
        conns[id] = t
        c.stateUpdateHandler = { [weak self] st in
            MainActor.assumeIsolated {
                if case .failed = st { self?.end(id, tell: true) }
            }
        }
        c.start(queue: .main)
        Task {
            do {
                _ = try await link.call(.with {
                    $0.tunnelOpen = .with {
                        $0.machineID = machine
                        $0.envID = env
                        $0.port = UInt32(port)
                        $0.tunnelID = id
                    }
                }, timeout: .seconds(15))
                failure = nil
                receive(id, t)
            } catch {
                appLog.info("tunnel to :\(self.port, privacy: .public) failed: \(error.localizedDescription, privacy: .public)")
                failure = Self.describe(error, port)
                end(id, tell: false)
            }
        }
    }

    /// The page's bytes to the machine, as they come.
    private func receive(_ id: String, _ t: Tunnel) {
        t.conn.receive(minimumIncompleteLength: 1, maximumLength: 32 << 10) { [weak self] data, _, complete, err in
            MainActor.assumeIsolated {
                guard let self, self.conns[id] === t else { return }
                if let data, !data.isEmpty {
                    let sent = self.link.notify(.with { $0.tunnelData = .with { $0.tunnelID = id; $0.data = data } })
                    if !sent { return self.end(id, tell: false) }
                }
                if complete || err != nil { return self.end(id, tell: true) }
                self.receive(id, t)
            }
        }
    }

    private func data(_ id: String, _ data: Data) {
        guard let t = conns[id] else { return }
        t.conn.send(content: data, completion: .contentProcessed { [weak self] err in
            MainActor.assumeIsolated {
                guard let self, self.conns[id] === t, err == nil else { return }
                t.received += UInt64(data.count)
                self.link.notify(.with { $0.tunnelAck = .with { $0.tunnelID = id; $0.received = t.received } })
            }
        })
    }

    /// The machine's end closed: the page gets the rest, then the end.
    private func closed(_ id: String) {
        guard let t = conns.removeValue(forKey: id) else { return }
        t.conn.send(content: nil, contentContext: .finalMessage, isComplete: true, completion: .contentProcessed { _ in
            t.conn.cancel()
        })
    }

    private func end(_ id: String, tell: Bool) {
        guard let t = conns.removeValue(forKey: id) else { return }
        t.conn.cancel()
        if tell { link.notify(.with { $0.tunnelClose = .with { $0.tunnelID = id } }) }
    }

    private func closeAll() {
        for id in Array(conns.keys) { end(id, tell: false) }
    }

    private func stop() {
        closeAll()
        for l in listeners { l.cancel() }
        listeners = []
        local = nil
        for p in pumps { p.cancel() }
        onGone()
    }

    static func describe(_ error: Error, _ port: UInt16) -> String {
        guard let e = error as? HubError else { return plainReason(error) ?? "没打开，再试一次" }
        switch e.code {
        case "unsupported": return "这台电脑上的 bonfire 太旧，更新以后再试"
        case "forbidden": return e.message.contains("off") ? "这台电脑关掉了端口转发（disable_port_forward）" : "只有主人设备能打开电脑上的网页"
        case "not_found": return "电脑上的 :\(port) 没有程序在听"
        case "env_offline": return "电脑不在线"
        default: return e.message
        }
    }
}

/// Ports an answer names on the machine: "localhost:5173",
/// "http://127.0.0.1:8000/docs", with the path to open; at most 3.
func namedPorts(_ text: String) -> [(port: UInt16, path: String)] {
    guard text.contains(":") else { return [] }
    let pattern = #"(?:https?://)?(?:localhost|127\.0\.0\.1|0\.0\.0\.0|\[::1\]):(\d{2,5})(/[^\s)\]>'"`*，。）]*)?"#
    guard let re = try? NSRegularExpression(pattern: pattern, options: [.caseInsensitive]) else { return [] }
    var out: [(UInt16, String)] = []
    for m in re.matches(in: text, range: NSRange(text.startIndex..., in: text)) {
        guard let r = Range(m.range(at: 1), in: text), let port = UInt16(text[r]), port > 0 else { continue }
        let path = Range(m.range(at: 2), in: text).map { String(text[$0]).trimmingCharacters(in: CharacterSet(charactersIn: ".,;:")) } ?? "/"
        if !out.contains(where: { $0.0 == port }) { out.append((port, path.isEmpty ? "/" : path)) }
        if out.count == 3 { break }
    }
    return out
}
