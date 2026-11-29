import CryptoKit
import Foundation
import os

/// Trusts a self-signed hub by its certificate pin, which came with the
/// pairing code (docs/architecture.md §13.1): the hub's sessions use it as
/// their delegate. Hubs without a pin get the system's usual checks.
nonisolated final class HubTrust: NSObject, URLSessionDelegate, Sendable {
    static let shared = HubTrust()

    /// For one-off requests to a hub (pairing, updates).
    static let session = URLSession(configuration: .default, delegate: shared, delegateQueue: nil)

    /// Pins by "host:port".
    private let pins = OSAllocatedUnfairLock<[String: String]>(initialState: [:])

    /// Remembers a hub's pin; an empty pin forgets it.
    func register(url: String, pin: String?) {
        guard let key = Self.key(url) else { return }
        pins.withLock { $0[key] = (pin ?? "").isEmpty ? nil : pin }
    }

    private static func key(_ url: String) -> String? {
        guard let u = URLComponents(string: url), let host = u.host else { return nil }
        return "\(host.lowercased()):\(u.port ?? (u.scheme == "http" ? 80 : 443))"
    }

    /// "sha256:" and the hex SHA-256 of the certificate's DER bytes, as
    /// firelink prints it.
    static func pin(of der: Data) -> String {
        "sha256:" + SHA256.hash(data: der).map { String(format: "%02x", $0) }.joined()
    }

    /// Returns true when `trust`'s leaf certificate matches `pin` ("sha256:<hex>").
    /// Used both for URLSession server trust challenges and NWProtocolTLS verify blocks.
    static func matchesPin(_ trust: SecTrust, pin: String) -> Bool {
        guard let leaf = (SecTrustCopyCertificateChain(trust) as? [SecCertificate])?.first else { return false }
        return Self.pin(of: SecCertificateCopyData(leaf) as Data) == pin
    }

    func urlSession(_ session: URLSession, didReceive challenge: URLAuthenticationChallenge)
        async -> (URLSession.AuthChallengeDisposition, URLCredential?) {
        let space = challenge.protectionSpace
        guard space.authenticationMethod == NSURLAuthenticationMethodServerTrust, let trust = space.serverTrust,
              let pin = pins.withLock({ $0["\(space.host.lowercased()):\(space.port)"] })
        else { return (.performDefaultHandling, nil) }
        // Only the pinned certificate; its name and dates do not matter.
        guard Self.matchesPin(trust, pin: pin) else { return (.cancelAuthenticationChallenge, nil) }
        return (.useCredential, URLCredential(trust: trust))
    }
}
