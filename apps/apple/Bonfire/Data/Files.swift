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
    /// The images the page shows, in order, to swipe through in the viewer
    /// (docs/ui-polish.md §4, F4).
    @Entry var gallery: (() -> [Attachment])?
}

extension Attachment {
    var isImage: Bool { mime.hasPrefix("image/") }
    var isVideo: Bool { mime.hasPrefix("video/") }

    /// An image from the transcript.
    init(_ img: Bonfire_V1_Image) {
        self.init()
        blobID = img.blobID
        mime = img.mime
        size = img.size
        width = img.width
        height = img.height
    }
}

/// Files between the phone and agents (docs/features.md §4): uploads, and
/// a cache of what was fetched. Files never change under their id, so the
/// cache is kept by id.
@MainActor
final class Files {
    static let shared = Files()

    private let dir: URL
    private var fetching: [String: Task<URL, Error>] = [:]
    /// Files answers name, by session and path, once fetched.
    private var named: [String: Attachment] = [:]
    private var naming: [String: Task<Attachment, Error>] = [:]
    private let thumbs = NSCache<NSString, UIImage>()

    /// Uploads wait for the hub to put the file on the machine.
    private let http: URLSession = {
        let c = URLSessionConfiguration.default
        c.timeoutIntervalForRequest = 600
        c.timeoutIntervalForResource = 3600
        return URLSession(configuration: c, delegate: HubTrust.shared, delegateQueue: nil)
    }()

    private init() {
        dir = FileManager.default.urls(for: .cachesDirectory, in: .userDomainMask)[0].appending(path: "blobs")
        try? FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
    }

    /// The file on this phone, fetched once. Named as sent, so that Quick
    /// Look knows what it is.
    func file(_ src: BlobSource, _ a: Attachment) async throws -> URL {
        let url = place(a)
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

    /// The file if this phone has it already.
    func cached(_ a: Attachment) -> URL? {
        let url = place(a)
        return FileManager.default.fileExists(atPath: url.path) ? url : nil
    }

    private func place(_ a: Attachment) -> URL {
        dir.appending(path: a.blobID).appending(path: a.name.isEmpty ? "file" + Self.ext(for: a.mime) : a.name)
    }

    /// A file an answer names, fetched from the session's machine to look
    /// at (docs/features.md §4.4).
    func fetch(_ src: BlobSource, path: String) async throws -> URL {
        try await file(src, attachment(src, path: path))
    }

    /// What the session's machine made of a path an answer names; asked
    /// once per page of the app's life.
    func attachment(_ src: BlobSource, path: String) async throws -> Attachment {
        let key = src.session + "|" + path
        if let a = named[key] { return a }
        if let t = naming[key] { return try await t.value }
        let t = Task { () throws -> Attachment in
            let r: Envelope
            do {
                r = try await src.link.call(.with {
                    $0.fetchFile = .with { $0.session = Bonfire_V1_SessionRef(key: src.session); $0.path = path }
                })
            } catch let e as HubError {
                switch e.code {
                case "forbidden": throw HubError(code: e.code, message: "只能看对话里提到的图片、视频、PDF")
                case "not_found": throw HubError(code: e.code, message: "电脑上没有这个文件")
                case "env_offline": throw HubError(code: e.code, message: "那台电脑离线了")
                default: throw e
                }
            }
            guard case .attachment(let a) = r.body else { throw HubError(code: "internal", message: "没取到") }
            return a
        }
        naming[key] = t
        defer { naming[key] = nil }
        let a = try await t.value
        named[key] = a
        return a
    }

    /// A named file already fetched.
    func named(_ session: String, path: String) -> Attachment? { named[session + "|" + path] }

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

    /// Sends a file to the hub for a session, or for one about to start on
    /// a computer ("machine/env"); the hub puts it on the machine before it
    /// answers.
    func upload(_ link: HubLink, session: String? = nil, env: String? = nil, file: URL, name: String, mime: String,
                progress: @escaping @MainActor (Double) -> Void) async throws -> Attachment {
        let to = session.map { URLQueryItem(name: "session", value: $0) } ?? URLQueryItem(name: "env", value: env)
        guard var req = link.httpRequest("/v1/uploads", query: [to, URLQueryItem(name: "name", value: name)], method: "POST") else {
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
        case 507: "Firelink 上没地方放了"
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

    nonisolated static func mime(of path: String) -> String {
        UTType(filenameExtension: (path as NSString).pathExtension)?.preferredMIMEType ?? "application/octet-stream"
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

/// The images, videos and PDFs an answer names by path, at most a few.
func namedFiles(_ text: String) -> [String] {
    guard text.contains(".") else { return [] }
    let pattern = #"[A-Za-z0-9_\-./~\\:]+\.(?:png|jpe?g|gif|webp|heic|mp4|mov|m4v|webm|pdf)\b"#
    guard let re = try? NSRegularExpression(pattern: pattern, options: [.caseInsensitive]) else { return [] }
    var out: [String] = []
    for m in re.matches(in: text, range: NSRange(text.startIndex..., in: text)) {
        guard let r = Range(m.range, in: text) else { continue }
        let path = String(text[r]).trimmingCharacters(in: CharacterSet(charactersIn: ":."))
        // Web addresses are not files on the computer.
        if path.contains("//") || text[..<r.lowerBound].hasSuffix("//") { continue }
        if !out.contains(path) { out.append(path) }
        if out.count == 5 { break }
    }
    return out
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
