import Foundation
import Observation
import UIKit

/// App updates from the hubs (docs/architecture.md §14.3): the newest iOS
/// build any hub has. The system installs it from an Ad Hoc package: the
/// app trades its token for a ticket and hands an itms-services link over.
@Observable
final class Updates {
    struct Offer: Equatable {
        let hubId: String
        let build: Int64
        let version: String
        let notes: String
    }

    private struct Release: Decodable {
        let build: Int64
        let version: String
        let notes: String?
    }

    private struct Ticket: Decodable {
        let ticket: String
    }

    private(set) var offer: Offer?
    private(set) var checking = false
    /// A build the home page no longer mentions; the menu still offers it.
    var dismissed: Int64 = Int64(UserDefaults.standard.integer(forKey: "update.dismissed")) {
        didSet { UserDefaults.standard.set(Int(dismissed), forKey: "update.dismissed") }
    }
    @ObservationIgnored private var checked: Date?

    static let version = Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? "0"
    static let build = Int64(Bundle.main.object(forInfoDictionaryKey: "CFBundleVersion") as? String ?? "") ?? 0
    /// The packages are for devices, not the simulator.
    static let installable: Bool = {
        #if targetEnvironment(simulator)
        false
        #else
        true
        #endif
    }()

    /// Asks the hubs, at most once an hour unless forced.
    func check(_ hubs: Hubs, force: Bool = false) async {
        if !Self.installable || checking || (!force && checked.map { Date().timeIntervalSince($0) < 3600 } == true) { return }
        checking = true
        defer { checking = false }
        var best: Offer?
        for h in hubs.hubs {
            guard let req = h.link.httpRequest("/v1/app/latest", query: [URLQueryItem(name: "platform", value: "ios")]),
                  let (data, resp) = try? await HubTrust.session.data(for: req),
                  (resp as? HTTPURLResponse)?.statusCode == 200,
                  let r = try? JSONDecoder().decode(Release.self, from: data),
                  r.build > Self.build, r.build > (best?.build ?? 0)
            else { continue }
            best = Offer(hubId: h.id, build: r.build, version: r.version, notes: r.notes ?? "")
        }
        checked = .now
        offer = best
    }

    /// Hands the offered build to the system, which asks before installing
    /// and then replaces the app.
    func install(_ hubs: Hubs) async throws {
        guard let o = offer, let link = hubs.hub(o.hubId)?.link, let bundle = Bundle.main.bundleIdentifier,
              let req = link.httpRequest("/v1/app/ios/\(o.build)/ticket", query: [URLQueryItem(name: "bundle_id", value: bundle)], method: "POST")
        else { throw HubError.disconnected }
        let (data, resp) = try await HubTrust.session.data(for: req)
        guard (resp as? HTTPURLResponse)?.statusCode == 200, let t = try? JSONDecoder().decode(Ticket.self, from: data),
              let manifest = link.httpRequest("/v1/app/ios/\(o.build)/manifest.plist", query: [URLQueryItem(name: "t", value: t.ticket)])?.url,
              let enc = manifest.absoluteString.addingPercentEncoding(withAllowedCharacters: .alphanumerics),
              let url = URL(string: "itms-services://?action=download-manifest&url=" + enc)
        else { throw HubError(code: "update", message: "Firelink 没有给出安装包") }
        await UIApplication.shared.open(url)
    }
}
