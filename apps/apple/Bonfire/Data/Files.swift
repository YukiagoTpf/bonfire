import ImageIO
import SwiftUI
import UIKit
import UniformTypeIdentifiers

typealias Attachment = Bonfire_V1_Attachment

/// Where a session's files come from: the hub, fetching from the session's
/// machine the first time (docs/protocol.md §3.4).
struct BlobSource {
    let link: HubLink
    /// "machine/env/session".
    let session: String
}

extension EnvironmentValues {
    @Entry var blobSource: BlobSource?
}

extension Attachment {
    var isImage: Bool { mime.hasPrefix("image/") }
    var isVideo: Bool { mime.hasPrefix("video/") }
}

/// Files between the phone and agents (docs/features.md §4): uploads, and
/// a cache of what was fetched. Files never change under their id, so the
/// cache is kept by id.
@MainActor
final class Files {
    static let shared = Files()

    private let dir: URL
    private var fetching: [String: Task<URL, Error>] = [:]
    private let thumbs = NSCache<NSString, UIImage>()

    /// Uploads wait for the hub to put the file on the machine.
    private let http: URLSession = {
        let c = URLSessionConfiguration.default
        c.timeoutIntervalForRequest = 600
        c.timeoutIntervalForResource = 3600
        return URLSession(configuration: c)
    }()

    private init() {
        dir = FileManager.default.urls(for: .cachesDirectory, in: .userDomainMask)[0].appending(path: "blobs")
        try? FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
    }

    /// The file on this phone, fetched once. Named as sent, so that Quick
    /// Look knows what it is.
    func file(_ src: BlobSource, _ a: Attachment) async throws -> URL {
        let name = a.name.isEmpty ? "file" + Self.ext(for: a.mime) : a.name
        let url = dir.appending(path: a.blobID).appending(path: name)
        if FileManager.default.fileExists(atPath: url.path) { return url }
        if let t = fetching[a.blobID] { return try await t.value }
        let t = Task { () throws -> URL in
            guard let req = src.link.httpRequest("/v1/blobs/\(a.blobID)", query: [URLQueryItem(name: "session", value: src.session)]) else {
                throw HubError(code: "invalid", message: "地址不对")
            }
            let (tmp, resp) = try await http.download(for: req)
            try Self.check(resp, body: nil)
            try FileManager.default.createDirectory(at: url.deletingLastPathComponent(), withIntermediateDirectories: true)
            try? FileManager.default.removeItem(at: url)
            try FileManager.default.moveItem(at: tmp, to: url)
            return url
        }
        fetching[a.blobID] = t
        defer { fetching[a.blobID] = nil }
        return try await t.value
    }

    /// A small image to show, at most size points on its longer side.
    func thumbnail(_ src: BlobSource, _ a: Attachment, size: CGFloat) async throws -> UIImage {
        let key = "\(a.blobID)@\(Int(size))" as NSString
        if let img = thumbs.object(forKey: key) { return img }
        let url = try await file(src, a)
        let px = size * UIScreen.main.scale
        let img = try await Task.detached { try Self.downsample(url, maxPixels: px) }.value
        thumbs.setObject(img, forKey: key)
        return img
    }

    /// Sends a file to the hub for a session; the hub puts it on the
    /// session's machine before it answers.
    func upload(_ link: HubLink, session: String, file: URL, name: String, mime: String,
                progress: @escaping @MainActor (Double) -> Void) async throws -> Attachment {
        guard var req = link.httpRequest("/v1/uploads", query: [URLQueryItem(name: "session", value: session), URLQueryItem(name: "name", value: name)], method: "POST") else {
            throw HubError(code: "invalid", message: "地址不对")
        }
        req.setValue(mime, forHTTPHeaderField: "Content-Type")
        let (data, resp) = try await http.upload(for: req, fromFile: file, delegate: UploadProgress { p in
            Task { @MainActor in progress(p) }
        })
        try Self.check(resp, body: data)
        struct Reply: Decodable { let blob_id: String; let name: String; let mime: String; let size: UInt64 }
        let r = try JSONDecoder().decode(Reply.self, from: data)
        return .with { $0.blobID = r.blob_id; $0.name = r.name; $0.mime = r.mime; $0.size = r.size }
    }

    private nonisolated static func check(_ resp: URLResponse, body: Data?) throws {
        guard let h = resp as? HTTPURLResponse, !(200..<300).contains(h.statusCode) else { return }
        struct Reply: Decodable { let error: String }
        let said = body.flatMap { try? JSONDecoder().decode(Reply.self, from: $0) }?.error
        throw HubError(code: "http_\(h.statusCode)", message: Self.explain(h.statusCode, said))
    }

    private nonisolated static func explain(_ status: Int, _ said: String?) -> String {
        switch status {
        case 413: "文件太大了"
        case 503: "那台电脑离线了"
        case 507: "hub 上没地方放了"
        case 404: said == "no such session" ? "会话不在了" : "文件已经不在了"
        default: said ?? "传不上去（\(status)）"
        }
    }

    nonisolated static func downsample(_ url: URL, maxPixels: CGFloat) throws -> UIImage {
        guard let src = CGImageSourceCreateWithURL(url as CFURL, nil),
              let cg = CGImageSourceCreateThumbnailAtIndex(src, 0, [
                  kCGImageSourceCreateThumbnailFromImageAlways: true,
                  kCGImageSourceCreateThumbnailWithTransform: true,
                  kCGImageSourceThumbnailMaxPixelSize: maxPixels,
              ] as CFDictionary)
        else { throw HubError(code: "invalid", message: "不是图片") }
        return UIImage(cgImage: cg)
    }

    nonisolated static func ext(for mime: String) -> String {
        UTType(mimeType: mime)?.preferredFilenameExtension.map { "." + $0 } ?? ""
    }

    /// A temporary copy of a picked image to send: at most 2048 pixels on
    /// its longer side, without its metadata (where it was taken). PNG
    /// stays PNG (screenshots keep sharp text); anything else becomes JPEG,
    /// which every agent reads.
    nonisolated static func prepareImage(_ data: Data, name: String) throws -> (url: URL, name: String, mime: String) {
        guard let src = CGImageSourceCreateWithData(data as CFData, nil),
              let cg = CGImageSourceCreateThumbnailAtIndex(src, 0, [
                  kCGImageSourceCreateThumbnailFromImageAlways: true,
                  kCGImageSourceCreateThumbnailWithTransform: true,
                  kCGImageSourceThumbnailMaxPixelSize: 2048,
              ] as CFDictionary)
        else { throw HubError(code: "invalid", message: "读不了这张图") }
        let png = (CGImageSourceGetType(src) as String?) == UTType.png.identifier
        let img = UIImage(cgImage: cg)
        guard let out = png ? img.pngData() : img.jpegData(compressionQuality: 0.85) else {
            throw HubError(code: "invalid", message: "读不了这张图")
        }
        let base = (name as NSString).deletingPathExtension
        let final = base + (png ? ".png" : ".jpg")
        let url = FileManager.default.temporaryDirectory.appending(path: UUID().uuidString).appending(path: final)
        try FileManager.default.createDirectory(at: url.deletingLastPathComponent(), withIntermediateDirectories: true)
        try out.write(to: url)
        return (url, final, png ? "image/png" : "image/jpeg")
    }

    /// A temporary copy of a picked file, so that it outlives the picker.
    nonisolated static func copyToTemp(_ from: URL, name: String? = nil) throws -> URL {
        let url = FileManager.default.temporaryDirectory.appending(path: UUID().uuidString).appending(path: name ?? from.lastPathComponent)
        try FileManager.default.createDirectory(at: url.deletingLastPathComponent(), withIntermediateDirectories: true)
        try FileManager.default.copyItem(at: from, to: url)
        return url
    }

    /// The largest file of a type the hub takes (docs/features.md §4.3).
    nonisolated static func limit(for mime: String) -> Int64 {
        mime.hasPrefix("image/") ? 20 << 20 : mime.hasPrefix("video/") ? 500 << 20 : 100 << 20
    }
}

/// Reports how much of an upload went out.
private nonisolated final class UploadProgress: NSObject, URLSessionTaskDelegate, Sendable {
    let report: @Sendable (Double) -> Void

    init(_ report: @escaping @Sendable (Double) -> Void) { self.report = report }

    func urlSession(_ session: URLSession, task: URLSessionTask, didSendBodyData bytesSent: Int64,
                    totalBytesSent: Int64, totalBytesExpectedToSend: Int64) {
        guard totalBytesExpectedToSend > 0 else { return }
        report(Double(totalBytesSent) / Double(totalBytesExpectedToSend))
    }
}

/// A video picked from Photos, as a file.
struct PickedMovie: Transferable {
    let url: URL

    static var transferRepresentation: some TransferRepresentation {
        FileRepresentation(contentType: .movie) { SentTransferredFile($0.url) } importing: { received in
            PickedMovie(url: try Files.copyToTemp(received.file))
        }
    }
}
