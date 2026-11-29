import ImageIO
import Observation
import UIKit

/// Whether the Fire Keeper draws its synced custom image or falls back to the app icon.
enum FireKeeperAvatarKind: Equatable {
    case custom
    case appIcon
}

/// The persona images of every hub (docs/protocol.md §5.3). An image is
/// fetched once and kept on this phone under its id, which changes with
/// the image; the fleet says when it has.
@Observable
final class Personas {
    @ObservationIgnored private let hubs: Hubs
    /// The images to draw, by image id.
    private var images: [String: UIImage] = [:]
    @ObservationIgnored private var loading: Set<String> = []
    /// When an image could not be had, by id: it is tried again a minute later.
    @ObservationIgnored private var failed: [String: Date] = [:]
    @ObservationIgnored private let dir: URL

    /// The largest image a hub takes.
    nonisolated static let maxBytes = 512 << 10
    /// Target square avatar dimension for Fire Keeper (docs/layout.md 12.3).
    nonisolated static let squareSize = 512

    init(hubs: Hubs) {
        self.hubs = hubs
        dir = FileManager.default.urls(for: .cachesDirectory, in: .userDomainMask)[0].appending(path: "personas")
        try? FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        #if DEBUG
        if ProcessInfo.processInfo.environment["BONFIRE_DEMO_FK_AVATAR"] == "1", let hub = hubs.hubs.first(where: \.demo) {
            seedDemoFireKeeperAvatar(on: hub)
        }
        #endif
        prune()
    }

    /// Selects which avatar source the Fire Keeper renders.
    nonisolated static func resolveFireKeeperAvatar(custom: UIImage?) -> FireKeeperAvatarKind {
        custom != nil ? .custom : .appIcon
    }

    /// Selects the hub and persona entry for `fire_keeper`, preferring `preferredHubId`.
    /// When `strict` is true (Layout H multi-space isolation), only `preferredHubId` is inspected.
    nonisolated static func selectFireKeeperPersona(
        from entries: [(hubId: String, personas: [String: Persona])],
        preferredHubId: String? = nil,
        strict: Bool = false
    ) -> (hubId: String, persona: Persona)? {
        let key = PersonaFamilies.fireKeeper
        if let preferredHubId {
            if let match = entries.first(where: { $0.hubId == preferredHubId }), let p = match.personas[key] {
                return (match.hubId, p)
            }
            if strict { return nil }
        }
        for entry in entries {
            if let p = entry.personas[key] { return (entry.hubId, p) }
        }
        return nil
    }

    /// The synced custom image for the Fire Keeper, if any; fetched on demand.
    func fireKeeperImage(hubId: String? = nil, strict: Bool = false) -> UIImage? {
        let entries = hubs.hubs.map { ($0.id, $0.personas) }
        guard let picked = Self.selectFireKeeperPersona(from: entries, preferredHubId: hubId, strict: strict),
              let hub = hubs.hub(picked.hubId) else { return nil }
        return image(picked.persona, of: hub)
    }

    #if DEBUG
    private func seedDemoFireKeeperAvatar(on hub: Hub) {
        let size = CGSize(width: 256, height: 256)
        let format = UIGraphicsImageRendererFormat()
        format.scale = 1
        format.opaque = true
        let img = UIGraphicsImageRenderer(size: size, format: format).image { ctx in
            let rect = CGRect(origin: .zero, size: size)
            let colors = [UIColor(red: 0.16, green: 0.24, blue: 0.42, alpha: 1).cgColor,
                          UIColor(red: 0.85, green: 0.42, blue: 0.24, alpha: 1).cgColor] as CFArray
            if let grad = CGGradient(colorsSpace: CGColorSpaceCreateDeviceRGB(), colors: colors, locations: [0, 1]) {
                ctx.cgContext.drawLinearGradient(grad, start: .zero, end: CGPoint(x: size.width, y: size.height), options: [])
            }
            UIColor(white: 1, alpha: 0.92).setFill()
            let ring = UIBezierPath(ovalIn: CGRect(x: 56, y: 56, width: 144, height: 144))
            ring.lineWidth = 14
            UIColor(white: 1, alpha: 0.9).setStroke()
            ring.stroke()
            let dot = UIBezierPath(ovalIn: CGRect(x: 100, y: 100, width: 56, height: 56))
            dot.fill()
            _ = rect
        }
        let id = "demo-fk-avatar"
        images[id] = img
        hub.notePersona(.with {
            $0.family = PersonaFamilies.fireKeeper
            $0.imageID = id
            $0.mime = "image/jpeg"
            $0.size = 18_432
            $0.updatedAtMs = nowMs() - 10 * 60_000
        })
    }
    #endif

    /// A family's persona for a session of a hub: its own hub's, else
    /// another hub's.
    func persona(_ family: String, hubId: String) -> (hub: Hub, persona: Persona)? {
        if let h = hubs.hub(hubId), let p = h.personas[family] { return (h, p) }
        for h in hubs.hubs where h.id != hubId {
            if let p = h.personas[family] { return (h, p) }
        }
        return nil
    }

    /// The image of a session's persona, if its family has one and it is
    /// on this phone; fetched if not.
    func image(for s: SessionSummary, hubId: String) -> UIImage? {
        guard let found = persona(PersonaFamilies.family(model: s.model, agent: s.agent), hubId: hubId) else { return nil }
        return image(found.persona, of: found.hub)
    }

    /// A persona's image if it is on this phone; fetched if not.
    func image(_ p: Persona, of hub: Hub) -> UIImage? {
        if let img = images[p.imageID] { return img }
        load(p, hub)
        return nil
    }

    private func load(_ p: Persona, _ hub: Hub) {
        let id = p.imageID
        guard !id.isEmpty, !loading.contains(id) else { return }
        if let t = failed[id], Date.now.timeIntervalSince(t) < 60 { return }
        loading.insert(id)
        let req = hub.link.httpRequest("/v1/personas/\(p.family)")
        // The largest face is 72 points: sharp at 3x.
        let px: CGFloat = 240
        Task {
            defer { loading.remove(id) }
            do {
                var file = dir.appending(path: id)
                if !FileManager.default.fileExists(atPath: file.path) {
                    guard let req else { throw HubError(code: "invalid", message: "地址不对") }
                    let (data, resp) = try await HubTrust.session.data(for: req)
                    try Self.check(resp, data)
                    // Changed since the fleet said: kept under its own id,
                    // and shown here until the fleet catches up.
                    let etag = (resp as? HTTPURLResponse)?.value(forHTTPHeaderField: "ETag")?.trimmingCharacters(in: CharacterSet(charactersIn: "\"W/"))
                    file = dir.appending(path: etag.flatMap { $0.isEmpty ? nil : $0 } ?? id)
                    try data.write(to: file, options: .atomic)
                }
                let path = file
                images[id] = try await Task.detached { try Files.downsample(path, maxPixels: px) }.value
                failed[id] = nil
            } catch {
                failed[id] = .now
                appLog.info("persona \(p.family, privacy: .public) not fetched: \(error.localizedDescription, privacy: .public)")
            }
        }
    }

    /// Imports a family's image to a hub, or replaces it (owner devices).
    func upload(_ picked: Data, family: String, to hub: Hub) async throws {
        let isFireKeeper = family == PersonaFamilies.fireKeeper
        let body = try await Task.detached {
            isFireKeeper ? try Personas.prepareSquare(picked) : try Personas.prepare(picked)
        }.value
        #if DEBUG
        if hub.demo {
            let id = "demo-\(family)-\(UUID().uuidString.prefix(8))"
            if let img = UIImage(data: body.data) { images[id] = img }
            hub.notePersona(.with {
                $0.family = family
                $0.imageID = id
                $0.mime = body.mime
                $0.size = UInt64(body.data.count)
                $0.updatedAtMs = nowMs()
            })
            return
        }
        #endif
        guard var req = hub.link.httpRequest("/v1/personas/\(family)", method: "PUT") else {
            throw HubError(code: "invalid", message: "地址不对")
        }
        req.setValue(body.mime, forHTTPHeaderField: "Content-Type")
        let (data, resp) = try await HubTrust.session.upload(for: req, from: body.data)
        try Self.check(resp, data)
        struct Reply: Decodable {
            let family: String
            let image_id: String
            let mime: String
            let size: UInt64
            let updated_at_ms: Int64
        }
        let r = try JSONDecoder().decode(Reply.self, from: data)
        // Here already: the fleet's news of it needs no fetch.
        try? body.data.write(to: dir.appending(path: r.image_id), options: .atomic)
        if let img = UIImage(data: body.data) { images[r.image_id] = img }
        hub.notePersona(.with {
            $0.family = r.family
            $0.imageID = r.image_id
            $0.mime = r.mime
            $0.size = r.size
            $0.updatedAtMs = r.updated_at_ms
        })
    }

    /// Deletes a family's image from a hub (owner devices).
    func delete(_ family: String, on hub: Hub) async throws {
        #if DEBUG
        if hub.demo {
            hub.dropPersona(family)
            return
        }
        #endif
        guard let req = hub.link.httpRequest("/v1/personas/\(family)", method: "DELETE") else {
            throw HubError(code: "invalid", message: "地址不对")
        }
        let (data, resp) = try await HubTrust.session.data(for: req)
        // Gone already is as good.
        if (resp as? HTTPURLResponse)?.statusCode != 404 { try Self.check(resp, data) }
        hub.dropPersona(family)
    }

    /// Drops the images no hub names any more.
    private func prune() {
        let keep = Set(hubs.hubs.flatMap { $0.personas.values.map(\.imageID) })
        let dir = dir
        Task.detached(priority: .background) {
            for name in (try? FileManager.default.contentsOfDirectory(atPath: dir.path)) ?? [] where !keep.contains(name) {
                try? FileManager.default.removeItem(at: dir.appending(path: name))
            }
        }
    }

    /// A hub's answer in our words (docs/protocol.md §3.4).
    private nonisolated static func check(_ resp: URLResponse, _ body: Data) throws {
        guard let h = resp as? HTTPURLResponse, !(200..<300).contains(h.statusCode) else { return }
        struct Reply: Decodable { let error: String }
        let said = (try? JSONDecoder().decode(Reply.self, from: body))?.error
        let message = switch h.statusCode {
        case 400: "家族名不对：小写字母或数字开头，最长 32 个字符"
        case 401: "Firelink 不认这台设备了，请重新配对"
        case 403: "只有 owner 设备能改人设图"
        case 404: "Firelink 上没有这张图"
        case 409: "这个 Firelink 上已经有 64 个人设图了，先删除几个"
        case 413: "图太大了，最大 512 KB"
        case 415: "只能用 PNG、JPEG 或 WebP 图片"
        default: said.map { "Firelink 回了 \(h.statusCode)：\($0)" } ?? "Firelink 回了 \(h.statusCode)"
        }
        throw HubError(code: "http_\(h.statusCode)", message: message)
    }

    /// A picked image as a hub takes it: at most 512 pixels on its longer
    /// side and 512 KB, without its metadata (where a photo was taken).
    /// One with transparency stays PNG while it fits; else JPEG.
    nonisolated static func prepare(_ data: Data) throws -> (data: Data, mime: String) {
        guard let src = CGImageSourceCreateWithData(data as CFData, nil) else {
            throw HubError(code: "invalid", message: "读不了这张图")
        }
        let sizes: [CGFloat] = [512, 384, 256]
        func scaled(_ px: CGFloat) -> CGImage? {
            CGImageSourceCreateThumbnailAtIndex(src, 0, [
                kCGImageSourceCreateThumbnailFromImageAlways: true,
                kCGImageSourceCreateThumbnailWithTransform: true,
                kCGImageSourceThumbnailMaxPixelSize: px,
            ] as CFDictionary)
        }
        guard let first = scaled(sizes[0]) else { throw HubError(code: "invalid", message: "读不了这张图") }
        let alpha = switch first.alphaInfo {
        case .none, .noneSkipFirst, .noneSkipLast: false
        default: true
        }
        if alpha {
            for px in sizes {
                if let cg = px == sizes[0] ? first : scaled(px), let png = UIImage(cgImage: cg).pngData(), png.count <= maxBytes {
                    return (png, "image/png")
                }
            }
        }
        for px in sizes {
            guard let cg = px == sizes[0] ? first : scaled(px) else { continue }
            for q in [0.85, 0.7, 0.5] as [CGFloat] {
                if let jpg = UIImage(cgImage: cg).jpegData(compressionQuality: q), jpg.count <= maxBytes {
                    return (jpg, "image/jpeg")
                }
            }
        }
        throw HubError(code: "too_large", message: "这张图压不到 512 KB 以下")
    }

    /// Center-crop square source rect inside an image of `width × height`.
    nonisolated static func squareCropRect(width: Int, height: Int) -> CGRect {
        let w = max(1, width)
        let h = max(1, height)
        let side = min(w, h)
        return CGRect(x: (w - side) / 2, y: (h - side) / 2, width: side, height: side)
    }

    /// Center-crops a picked image to a square, scales to 512×512 (stepping down
    /// only if needed), and encodes under the hub's 512 KB limit (docs/layout.md 12.3).
    nonisolated static func prepareSquare(_ data: Data) throws -> (data: Data, mime: String) {
        guard let src = CGImageSourceCreateWithData(data as CFData, nil) else {
            throw HubError(code: "invalid", message: "读不了这张图")
        }
        let props = CGImageSourceCopyPropertiesAtIndex(src, 0, nil) as? [CFString: Any]
        let rawW = max(1, props?[kCGImagePropertyPixelWidth] as? Int ?? squareSize)
        let rawH = max(1, props?[kCGImagePropertyPixelHeight] as? Int ?? squareSize)
        let aspect = Double(max(rawW, rawH)) / Double(min(rawW, rawH))
        let decodeMax = min(4096, max(squareSize, Int(ceil(Double(squareSize) * aspect))))
        guard let oriented = CGImageSourceCreateThumbnailAtIndex(src, 0, [
            kCGImageSourceCreateThumbnailFromImageAlways: true,
            kCGImageSourceCreateThumbnailWithTransform: true,
            kCGImageSourceThumbnailMaxPixelSize: decodeMax,
        ] as CFDictionary) else {
            throw HubError(code: "invalid", message: "读不了这张图")
        }
        let crop = squareCropRect(width: oriented.width, height: oriented.height)
        guard let cropped = oriented.cropping(to: crop) else {
            throw HubError(code: "invalid", message: "读不了这张图")
        }
        let alpha = switch cropped.alphaInfo {
        case .none, .noneSkipFirst, .noneSkipLast: false
        default: true
        }
        func render(_ px: Int, opaque: Bool) -> UIImage {
            let format = UIGraphicsImageRendererFormat()
            format.scale = 1
            format.opaque = opaque
            return UIGraphicsImageRenderer(size: CGSize(width: px, height: px), format: format).image { ctx in
                ctx.cgContext.interpolationQuality = .high
                UIImage(cgImage: cropped).draw(in: CGRect(x: 0, y: 0, width: px, height: px))
            }
        }
        let sizes = [squareSize, 384, 256]
        if alpha {
            for px in sizes {
                if let png = render(px, opaque: false).pngData(), png.count <= maxBytes {
                    return (png, "image/png")
                }
            }
        }
        for px in sizes {
            let img = render(px, opaque: true)
            for q in [0.85, 0.7, 0.5] as [CGFloat] {
                if let jpg = img.jpegData(compressionQuality: q), jpg.count <= maxBytes {
                    return (jpg, "image/jpeg")
                }
            }
        }
        throw HubError(code: "too_large", message: "这张图压不到 512 KB 以下")
    }
}
