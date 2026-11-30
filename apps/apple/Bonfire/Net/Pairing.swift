import Foundation

/// A pairing link from a QR code: bonfire://kindle?hub=<url>&code=<code>,
/// with &pin=sha256:<hex> for a self-signed hub.
struct KindleLink: Hashable {
    let hubURL: String
    let code: String
    var pin: String? = nil
}

/// A sign-in approval link from a desktop QR code (docs/protocol.md §9.8):
/// bonfire://approve?hub=<url>&req=<request_id>&code=<4 digits>[&pin=sha256:<hex>].
struct ApproveLink: Hashable, Sendable {
    let hubURL: String
    let requestID: String
    let code: String
    var pin: String? = nil
}

struct PairingError: LocalizedError {
    let message: String
    var errorDescription: String? { message }
}

enum Pairing {
    static func parse(_ text: String) -> KindleLink? {
        guard let c = URLComponents(string: text.trimmingCharacters(in: .whitespacesAndNewlines)),
              c.scheme == "bonfire", c.host == "kindle",
              let hub = c.queryItems?.first(where: { $0.name == "hub" })?.value.flatMap(normalizeURL),
              let code = c.queryItems?.first(where: { $0.name == "code" })?.value?.trimmingCharacters(in: .whitespaces),
              !code.isEmpty
        else { return nil }
        let pin = c.queryItems?.first(where: { $0.name == "pin" })?.value
        if let pin, !isPin(pin) { return nil }
        return KindleLink(hubURL: hub, code: code, pin: pin)
    }

    /// Parses a desktop sign-in approval link (docs/protocol.md §9.8):
    /// `bonfire://approve?hub=<url>&req=<request_id>&code=<4 digits>[&pin=sha256:<hex>]`.
    static func parseApprove(_ text: String) -> ApproveLink? {
        guard let c = URLComponents(string: text.trimmingCharacters(in: .whitespacesAndNewlines)),
              c.scheme == "bonfire", c.host == "approve",
              let items = c.queryItems
        else { return nil }
        func single(_ name: String) -> (present: Bool, value: String?)? {
            let matches = items.filter { $0.name == name }
            if matches.count > 1 { return nil }
            guard let only = matches.first else { return (false, nil) }
            return (true, only.value)
        }
        guard let hubItem = single("hub"), let rawHub = hubItem.value, let hub = normalizeURL(rawHub),
              let reqItem = single("req"), let rawReq = reqItem.value?.trimmingCharacters(in: .whitespacesAndNewlines),
              !rawReq.isEmpty,
              let codeItem = single("code"), let code = codeItem.value?.trimmingCharacters(in: .whitespacesAndNewlines),
              isMatchCode(code),
              let pinItem = single("pin")
        else { return nil }
        let pin: String?
        if pinItem.present {
            let rawPin = pinItem.value?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
            guard !rawPin.isEmpty, isPin(rawPin) else { return nil }
            pin = rawPin
        } else {
            pin = nil
        }
        return ApproveLink(hubURL: hub, requestID: rawReq, code: code, pin: pin)
    }

    /// Four ASCII digits shown on both the requesting device and the approver's phone.
    static func isMatchCode(_ s: String) -> Bool {
        s.count == 4 && s.unicodeScalars.allSatisfy { $0.value >= 48 && $0.value <= 57 }
    }

    /// Canonical (scheme, host, port, path) tuple for matching a hub URL across
    /// paired spaces (case-insensitive scheme/host, default ports normalized, trailing slashes stripped).
    nonisolated static func canonicalHubAddress(_ raw: String) -> (scheme: String, host: String, port: Int, path: String)? {
        var t = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        while t.hasSuffix("/") { t.removeLast() }
        guard let u = URLComponents(string: t),
              let rawScheme = u.scheme?.lowercased(),
              let rawHost = u.host, !rawHost.isEmpty
        else { return nil }
        let scheme: String
        switch rawScheme {
        case "https", "wss": scheme = "https"
        case "http", "ws": scheme = "http"
        default: return nil
        }
        let port = u.port ?? (scheme == "http" ? 80 : 443)
        guard (1...Int(UInt16.max)).contains(port) else { return nil }
        var path = u.path
        while path.hasSuffix("/") { path.removeLast() }
        return (scheme: scheme, host: rawHost.lowercased(), port: port, path: path)
    }

    /// sha256:<64 hex digits>, as firelink prints it.
    static func isPin(_ s: String) -> Bool {
        guard s.hasPrefix("sha256:") else { return false }
        let hex = s.dropFirst(7)
        return hex.count == 64 && hex.allSatisfy(\.isHexDigit)
    }

    /// https://host[:port] without a trailing slash, or nil.
    static func normalizeURL(_ s: String) -> String? {
        var t = s.trimmingCharacters(in: .whitespacesAndNewlines)
        while t.hasSuffix("/") { t.removeLast() }
        guard let u = URLComponents(string: t),
              let scheme = u.scheme?.lowercased(), scheme == "https" || scheme == "http",
              let host = u.host, !host.isEmpty
        else { return nil }
        return t
    }

    private struct Reply: Decodable {
        let hub_id: String
        let hub_name: String?
        let device_id: String
        let role: String?
        let token: String
    }

    /// Trades a one-time code for this device's token (docs/protocol.md §3.4).
    static func redeem(_ link: KindleLink) async throws -> HubAccount {
        guard let url = URL(string: link.hubURL + "/v1/pair") else { throw PairingError(message: "Firelink 地址不对") }
        var req = URLRequest(url: url, timeoutInterval: 20)
        req.httpMethod = "POST"
        req.setValue("application/json", forHTTPHeaderField: "Content-Type")
        req.httpBody = try JSONEncoder().encode(["code": link.code, "platform": HubLink.platform])
        HubTrust.shared.register(url: link.hubURL, pin: link.pin)
        let data: Data
        let resp: URLResponse
        do {
            (data, resp) = try await HubTrust.session.data(for: req)
        } catch {
            throw PairingError(message: "连不上 Firelink：" + (plainReason(error) ?? "检查地址和网络，再试一次"))
        }
        switch (resp as? HTTPURLResponse)?.statusCode ?? 0 {
        case 200: break
        case 401: throw PairingError(message: "配对码不对、过期了或者已经用过，请重新生成一个")
        case 429: throw PairingError(message: "失败次数太多，请 10 分钟后再试")
        case let code: throw PairingError(message: "Firelink 返回 \(code)")
        }
        let r = try JSONDecoder().decode(Reply.self, from: data)
        return HubAccount(url: link.hubURL, hubId: r.hub_id, hubName: r.hub_name ?? "", deviceId: r.device_id,
                          role: r.role ?? "", token: r.token, pin: link.pin)
    }
}
