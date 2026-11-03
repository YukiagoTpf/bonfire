import Observation
import UIKit

/// The pictures of the sessions' repositories (docs/protocol.md §5.4): a
/// file the hub fetches from the session's machine, never changing under
/// its id. Kept on this phone with the other files, drawn small.
@Observable
final class RepoFaces {
    @ObservationIgnored private let hubs: Hubs
    /// The pictures to draw, by blob id.
    private var images: [String: UIImage] = [:]
    @ObservationIgnored private var loading: Set<String> = []
    /// When a picture could not be had, by id: tried again a minute later
    /// (its machine may be offline).
    @ObservationIgnored private var failed: [String: Date] = [:]

    init(hubs: Hubs) {
        self.hubs = hubs
    }

    /// A session's repository picture if it is on this phone; fetched if
    /// not.
    func image(_ s: HubSession?) -> UIImage? {
        guard let s else { return nil }
        return image(hubId: s.hubId, session: s.session)
    }

    func image(hubId: String, session s: SessionSummary) -> UIImage? {
        let id = s.repoAvatar
        guard !id.isEmpty else { return nil }
        if let img = images[id] { return img }
        load(id, hubId: hubId, session: s.ref.key)
        return nil
    }

    private func load(_ id: String, hubId: String, session: String) {
        guard !loading.contains(id), let hub = hubs.hub(hubId) else { return }
        if let t = failed[id], Date.now.timeIntervalSince(t) < 60 { return }
        loading.insert(id)
        let src = BlobSource(link: hub.link, session: session)
        let file = Attachment.with { $0.blobID = id; $0.mime = "image/png" }
        // The largest tile is 64 points: sharp at 3x.
        let px: CGFloat = 192
        Task {
            defer { loading.remove(id) }
            do {
                let url = try await Files.shared.file(src, file)
                images[id] = try await Task.detached { try Files.downsample(url, maxPixels: px) }.value
                failed[id] = nil
            } catch {
                failed[id] = .now
                appLog.info("repository picture \(id, privacy: .public) not fetched: \(error.localizedDescription, privacy: .public)")
            }
        }
    }
}
