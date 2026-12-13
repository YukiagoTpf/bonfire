import PhotosUI
import QuickLook
import SwiftUI
import UIKit
import UniformTypeIdentifiers

/// A file picked to send: uploads as soon as it is picked, so that sending
/// takes no longer than a message (docs/features.md §4.2).
@Observable
final class OutgoingFile: Identifiable {
    let id = UUID()
    let url: URL
    let name: String
    let mime: String
    let size: Int64
    let thumb: UIImage?
    var progress = 0.0
    var sent: Attachment?
    var error: String?
    @ObservationIgnored var task: Task<Void, Never>?

    init(url: URL, name: String, mime: String, thumb: UIImage?) {
        self.url = url
        self.name = name
        self.mime = mime
        self.thumb = thumb
        size = (try? url.resourceValues(forKeys: [.fileSizeKey]).fileSize).map(Int64.init) ?? 0
    }
}

/// The files picked for a message, read and sent to the hub as soon as
/// they are picked (docs/features.md §4.2): the session page's box, and the
/// welcome page's before the session exists.
@MainActor @Observable
final class Outgoing {
    var files: [OutgoingFile] = []
    /// Picked photos still being read from the library (iCloud may have to
    /// download them first): shown as placeholders at once (F12).
    var loading = 0
    /// Sends a file to where the message goes.
    @ObservationIgnored var upload: @MainActor (OutgoingFile) async throws -> Attachment = { _ in
        throw HubError(code: "invalid", message: "还不知道发到哪台电脑")
    }
    /// Says what could not be added.
    @ObservationIgnored var fail: @MainActor (String) -> Void = { _ in }

    var isEmpty: Bool { files.isEmpty && loading == 0 }
    /// Every file picked is on the machine.
    var ready: Bool { loading == 0 && files.allSatisfy { $0.sent != nil } }
    var sent: [Attachment] { files.compactMap(\.sent) }

    func take(_ picked: [PhotosPickerItem]) {
        loading += picked.count
        for item in picked {
            Task {
                await add(item)
                loading -= 1
            }
        }
    }

    func add(image data: Data, name: String) {
        do {
            let (url, final, mime) = try Files.prepareImage(data, name: name)
            let thumb = try? Files.downsample(url, maxPixels: 200)
            start(OutgoingFile(url: url, name: final, mime: mime, thumb: thumb))
        } catch {
            fail(failure("读不了这张图", error, next: "换一张试试"))
        }
    }

    func add(file u: URL) {
        let scoped = u.startAccessingSecurityScopedResource()
        defer { if scoped { u.stopAccessingSecurityScopedResource() } }
        let type = (try? u.resourceValues(forKeys: [.contentTypeKey]).contentType) ?? UTType(filenameExtension: u.pathExtension)
        // Images from Files are sent like photos: smaller, without metadata.
        if let type, type.conforms(to: .image), let data = try? Data(contentsOf: u) {
            add(image: data, name: u.lastPathComponent)
            return
        }
        do {
            let copy = try Files.copyToTemp(u)
            start(OutgoingFile(url: copy, name: u.lastPathComponent, mime: type?.preferredMIMEType ?? "application/octet-stream", thumb: nil))
        } catch {
            fail("读不了 \(u.lastPathComponent)，换一个文件试试")
        }
    }

    /// Sends one, again after a failure or to another computer.
    func send(_ f: OutgoingFile) {
        f.task?.cancel()
        f.error = nil
        f.sent = nil
        f.progress = 0
        let upload = upload
        f.task = Task {
            do {
                f.sent = try await upload(f)
            } catch {
                if !Task.isCancelled { f.error = plainReason(error) ?? "没传上" }
            }
        }
    }

    /// Sends them all again: the message goes to another computer.
    func resend() { files.forEach(send) }

    func clear() {
        files.forEach { $0.task?.cancel() }
        files = []
    }

    private func add(_ item: PhotosPickerItem) async {
        let n = files.count + 1
        if item.supportedContentTypes.contains(where: { $0.conforms(to: .movie) }) {
            guard let movie = try? await item.loadTransferable(type: PickedMovie.self) else {
                fail("读不了这段视频，换一段试试")
                return
            }
            let ext = movie.url.pathExtension.isEmpty ? "mov" : movie.url.pathExtension
            let mime = UTType(filenameExtension: ext)?.preferredMIMEType ?? "video/quicktime"
            start(OutgoingFile(url: movie.url, name: "video-\(Self.stamp())-\(n).\(ext)", mime: mime, thumb: nil))
        } else if let data = try? await item.loadTransferable(type: Data.self) {
            add(image: data, name: "photo-\(Self.stamp())-\(n).jpg")
        } else {
            fail("读不了这张图，换一张试试")
        }
    }

    private func start(_ f: OutgoingFile) {
        files.append(f)
        send(f)
    }

    static func stamp() -> String {
        let f = DateFormatter()
        f.dateFormat = "yyyyMMdd-HHmmss"
        return f.string(from: .now)
    }
}

/// The "+" beside a box: photos, the camera, files. Not a menu: one opened
/// over the keyboard jumped a row as it settled, and the tap on 照片 went
/// nowhere (F12). The keyboard goes down first, and the choice opens once
/// it is down (docs/ui-guidelines.md 8.3), not after a guess of how long
/// that takes. The page holds the photo picker (pickPhotos, photos).
struct AddFilesButton: View {
    let outgoing: Outgoing
    var focused: FocusState<Bool>.Binding
    @Binding var pickPhotos: Bool
    @Binding var photos: [PhotosPickerItem]
    var disabled = false

    @State private var adding = false
    /// The choices wait for the keyboard to finish going down.
    @State private var addAfterKeyboard = false
    /// Raises the photo picker on the update after it was lowered.
    @State private var askPhotos = 0
    /// The software keyboard is on screen: with a hardware keyboard a field
    /// is focused with none, and nothing has to wait for it.
    @State private var keyboardUp = false
    @State private var camera = false
    @State private var pickFiles = false

    var body: some View {
        Button {
            guard focused.wrappedValue, keyboardUp else { adding = true; return }
            addAfterKeyboard = true
            focused.wrappedValue = false
        } label: {
            Image(systemName: BonfireIcon.attach.systemName)
                .font(.body.weight(.semibold))
                .frame(width: 32, height: 32)
        }
        .buttonStyle(.glass)
        .buttonBorderShape(.circle)
        .disabled(disabled)
        .confirmationDialog("添加", isPresented: $adding) {
            Button("照片") {
                // A picker that never came up left the flag set, and every
                // later tap changed nothing: lower it, and raise it on the
                // next update.
                guard pickPhotos else { pickPhotos = true; return }
                pickPhotos = false
                askPhotos += 1
            }
            if CameraPicker.available { Button("拍照") { camera = true } }
            Button("文件") { pickFiles = true }
        }
        .accessibilityLabel("添加照片或文件")
        .onChange(of: askPhotos) { pickPhotos = true }
        .onReceive(NotificationCenter.default.publisher(for: UIResponder.keyboardWillShowNotification)) { _ in
            keyboardUp = true
        }
        .onReceive(NotificationCenter.default.publisher(for: UIResponder.keyboardDidHideNotification)) { _ in
            keyboardUp = false
            if addAfterKeyboard {
                addAfterKeyboard = false
                adding = true
            }
        }
        .onChange(of: photos) { _, picked in
            guard !picked.isEmpty else { return }
            photos = []
            outgoing.take(picked)
        }
        .fileImporter(isPresented: $pickFiles, allowedContentTypes: [.item], allowsMultipleSelection: true) { result in
            guard case .success(let urls) = result else { return }
            for u in urls { outgoing.add(file: u) }
        }
        .fullScreenCover(isPresented: $camera) {
            CameraPicker { img in
                guard let data = img.jpegData(compressionQuality: 0.9) else { return }
                outgoing.add(image: data, name: "photo-\(Outgoing.stamp()).jpg")
            }
            .ignoresSafeArea()
        }
    }
}

func fileSymbol(_ mime: String) -> String {
    switch true {
    case mime.hasPrefix("image/"): "photo"
    case mime.hasPrefix("video/"): "film"
    case mime == "application/pdf": "doc.richtext"
    case mime.hasPrefix("text/"): "doc.text"
    case mime.contains("zip") || mime.contains("compressed") || mime.contains("tar"): "doc.zipper"
    default: "doc"
    }
}

func byteSize(_ n: some BinaryInteger) -> String {
    ByteCountFormatter.string(fromByteCount: Int64(n), countStyle: .file)
}

/// The files waiting to go with the message, above the box.
struct OutgoingFiles: View {
    let outgoing: Outgoing

    var body: some View {
        ScrollView(.horizontal) {
            HStack(spacing: 10) {
                ForEach(outgoing.files) { f in
                    OutgoingChip(file: f) {
                        f.task?.cancel()
                        Motion.animate(Motion.snappy) { outgoing.files.removeAll { $0.id == f.id } }
                    } retry: { outgoing.send(f) }
                }
                // Picked photos not read yet.
                ForEach(0..<outgoing.loading, id: \.self) { _ in
                    ProgressView()
                        .frame(width: 64, height: 64)
                        .background(Color(uiColor: .secondarySystemBackground))
                        .clipShape(.rect(cornerRadius: 14))
                        .accessibilityLabel("正在读取照片")
                }
            }
            .padding(.top, 8).padding(.horizontal, 4)
        }
        .scrollIndicators(.hidden)
    }
}

private struct OutgoingChip: View {
    let file: OutgoingFile
    let remove: () -> Void
    let retry: () -> Void

    var body: some View {
        ZStack(alignment: .topTrailing) {
            Group {
                if let t = file.thumb {
                    Image(uiImage: t).resizable().scaledToFill()
                } else {
                    VStack(spacing: 4) {
                        Image(systemName: fileSymbol(file.mime)).font(.title3)
                        Text(file.name).font(.caption2).lineLimit(1).truncationMode(.middle)
                    }
                    .foregroundStyle(.secondary)
                    .padding(6)
                }
            }
            .frame(width: 64, height: 64)
            .background(Color(uiColor: .secondarySystemBackground))
            .clipShape(.rect(cornerRadius: 14))
            .overlay {
                if let e = file.error {
                    Button(action: retry) {
                        // Retry is arrow.clockwise everywhere (docs/ui-guidelines.md 1.9).
                        Image(systemName: "arrow.clockwise").font(.body.weight(.semibold)).foregroundStyle(.white)
                            .frame(width: 32, height: 32).background(Color.danger, in: .circle)
                    }
                    .accessibilityLabel("重试：\(e)")
                } else if file.sent == nil {
                    ZStack {
                        Color.black.opacity(0.25)
                        ProgressView(value: max(file.progress, 0.02)).progressViewStyle(.circular).tint(.white)
                    }
                    .clipShape(.rect(cornerRadius: 14))
                }
            }
            // The mark is small; the tap is 44 points around it (docs/ui-guidelines.md 2.2).
            Button(action: remove) {
                Image(systemName: "xmark.circle.fill").font(.body).foregroundStyle(.white, .black.opacity(0.6))
                    .frame(width: 44, height: 44).contentShape(.rect)
            }
            .offset(x: 18, y: -18)
            .accessibilityLabel("去掉 \(file.name)")
        }
        .motion(Motion.snappy, value: file.sent != nil)
    }
}

/// Files that came with a message: images first, then the rest as cards.
struct AttachmentList: View {
    let attachments: [Attachment]
    var alignment: HorizontalAlignment = .trailing

    var body: some View {
        let images = attachments.filter(\.isImage)
        VStack(alignment: alignment, spacing: 6) {
            if !images.isEmpty { ImageRow(images: images, alignment: alignment) }
            ForEach(attachments.filter { !$0.isImage }, id: \.blobID) { FileCard(file: $0) }
        }
    }
}

/// Images side by side; scrolls when they do not fit.
struct ImageRow: View {
    let images: [Attachment]
    var alignment: HorizontalAlignment = .leading
    var height: CGFloat = 150

    var body: some View {
        if images.count == 1 {
            BlobImage(image: images[0], height: height)
        } else {
            ScrollView(.horizontal) {
                HStack(spacing: 6) {
                    ForEach(Array(images.enumerated()), id: \.offset) { _, a in BlobImage(image: a, height: height * 0.8, set: images) }
                }
            }
            .scrollIndicators(.hidden)
            .defaultScrollAnchor(alignment == .trailing ? .trailing : .leading)
        }
    }
}

/// An image from the hub; Quick Look on a tap, swiping through the page's
/// images, or through [set] when the page doesn't show this one.
struct BlobImage: View {
    let image: Attachment
    let height: CGFloat
    var set: [Attachment] = []
    @Environment(\.blobSource) private var source
    @Environment(\.gallery) private var gallery
    @State private var thumb: UIImage?
    @State private var failed = false

    var body: some View {
        let a = image
        let width = a.width > 0 && a.height > 0 ? min(height * CGFloat(a.width) / CGFloat(a.height), height * 1.8) : height
        ZStack {
            if let thumb {
                Image(uiImage: thumb).resizable().scaledToFill()
            } else if failed || a.blobID.isEmpty {
                Image(systemName: "photo.badge.exclamationmark").font(.title2).foregroundStyle(.tertiary)
            } else {
                ProgressView()
            }
        }
        .frame(width: width, height: height)
        .background(Color(uiColor: .secondarySystemBackground))
        .clipShape(.rect(cornerRadius: 16))
        .contentShape(.rect(cornerRadius: 16))
        .onTapGesture { open() }
        .task(id: a.blobID) { await load() }
        .accessibilityLabel("打开图片")
        .accessibilityAddTraits(.isButton)
    }

    private func load() async {
        guard let source, !image.blobID.isEmpty, thumb == nil else { return }
        do {
            thumb = try await Files.shared.thumbnail(source, image, size: height * 1.8)
        } catch {
            failed = true
        }
    }

    private func open() {
        guard let source, !image.blobID.isEmpty else { return }
        let page = gallery?() ?? []
        var all = page.contains { $0.blobID == image.blobID } ? page : set
        if !all.contains(where: { $0.blobID == image.blobID }) { all = [image] }
        let at = all.firstIndex { $0.blobID == image.blobID } ?? 0
        Task { await Gallery.show(all, at: at, source: source) }
    }
}

/// Quick Look over several images, swiping from one to the next
/// (docs/ui-polish.md §4, F4). Each downloads as it comes into view.
final class Gallery: NSObject, QLPreviewControllerDataSource, QLPreviewControllerDelegate {
    /// The one on screen: Quick Look holds its data source weakly.
    private static var shown: Gallery?

    private let source: BlobSource
    private let images: [Attachment]
    private var files: [Int: URL] = [:]
    private var loading: Set<Int> = []
    private weak var controller: QLPreviewController?

    private init(source: BlobSource, images: [Attachment]) {
        self.source = source
        self.images = images
    }

    static func show(_ images: [Attachment], at index: Int, source: BlobSource) async {
        guard shown == nil, images.indices.contains(index) else { return }
        let g = Gallery(source: source, images: images)
        shown = g
        // It opens on the one tapped, already there.
        guard let first = try? await Files.shared.file(source, images[index]) else { shown = nil; return }
        g.files[index] = first
        let ql = QLPreviewController()
        ql.dataSource = g
        ql.delegate = g
        ql.currentPreviewItemIndex = index
        g.controller = ql
        guard let top = topController() else { shown = nil; return }
        top.present(ql, animated: true)
    }

    private static func topController() -> UIViewController? {
        let scene = UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }
            .first { $0.activationState == .foregroundActive }
        var vc = scene?.keyWindow?.rootViewController
        while let p = vc?.presentedViewController { vc = p }
        return vc
    }

    func numberOfPreviewItems(in controller: QLPreviewController) -> Int { images.count }

    func previewController(_ controller: QLPreviewController, previewItemAt index: Int) -> any QLPreviewItem {
        if let u = files[index] ?? Files.shared.cached(images[index]) { return u as NSURL }
        load(index)
        return Pending()
    }

    private func load(_ i: Int) {
        guard !loading.contains(i) else { return }
        loading.insert(i)
        Task {
            defer { loading.remove(i) }
            guard let u = try? await Files.shared.file(source, images[i]) else { return }
            files[i] = u
            // Quick Look asks for its neighbours ahead and keeps what it got.
            if controller?.currentPreviewItemIndex == i { controller?.refreshCurrentPreviewItem() } else { controller?.reloadData() }
        }
    }

    func previewControllerDidDismiss(_ controller: QLPreviewController) { Gallery.shown = nil }

    /// Shown while an image downloads.
    private final class Pending: NSObject, QLPreviewItem {
        var previewItemURL: URL? { nil }
        var previewItemTitle: String? { "" }
    }
}

/// Images an answer names, shown in place: fetched from the computer as
/// they come into view (docs/features.md §4.4).
struct NamedImages: View {
    let paths: [String]

    var body: some View {
        if paths.count == 1 {
            NamedImage(path: paths[0], height: 150)
        } else {
            ScrollView(.horizontal) {
                HStack(spacing: 6) {
                    ForEach(paths, id: \.self) { NamedImage(path: $0, height: 120) }
                }
            }
            .scrollIndicators(.hidden)
        }
    }
}

private struct NamedImage: View {
    let path: String
    let height: CGFloat
    @Environment(\.blobSource) private var source
    @State private var image: Attachment?
    @State private var failed: String?

    var body: some View {
        Group {
            if let image {
                BlobImage(image: image, height: height)
            } else if let failed {
                Button { Task { await load() } } label: {
                    HStack(spacing: 6) {
                        Image(systemName: "photo.badge.exclamationmark")
                        Text("\((path as NSString).lastPathComponent)：\(failed)").lineLimit(1)
                    }
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    .padding(.horizontal, Space.lg).padding(.vertical, 6)
                    .background(Color(uiColor: .secondarySystemBackground), in: .capsule)
                }
                .buttonStyle(.plain)
            } else {
                ProgressView()
                    .frame(width: height * 1.3, height: height)
                    .background(Color(uiColor: .secondarySystemBackground), in: .rect(cornerRadius: 16))
            }
        }
        .task(id: path) { await load() }
    }

    private func load() async {
        guard let source, image == nil else { return }
        failed = nil
        do {
            let a = try await Files.shared.attachment(source, path: path)
            if a.isImage { image = a } else { failed = "不是图片" }
        } catch {
            failed = plainReason(error) ?? "没取到，点一下重试"
        }
    }
}

/// A file that is not an image: name, size; Quick Look on a tap, or the
/// app's web page for HTML.
struct FileCard: View {
    let file: Attachment
    @Environment(\.blobSource) private var source
    @State private var loading = false
    @State private var failed: String?
    @State private var preview: URL?
    @State private var page: HTMLFile?

    var body: some View {
        Button(action: open) {
            HStack(spacing: 10) {
                ZStack {
                    if loading { ProgressView() } else { Image(systemName: fileSymbol(file.mime)).font(.title3) }
                }
                .frame(width: 28)
                .foregroundStyle(.secondary)
                VStack(alignment: .leading, spacing: 2) {
                    Text(file.name).font(.subheadline).lineLimit(1).truncationMode(.middle)
                    Text(failed ?? byteSize(file.size)).font(.caption).foregroundStyle(failed == nil ? .secondary : Color.danger)
                }
            }
            .padding(.horizontal, 12).padding(.vertical, Space.md)
            .frame(maxWidth: 260, alignment: .leading)
            .background(Color(uiColor: .secondarySystemBackground), in: .rect(cornerRadius: 16))
        }
        .buttonStyle(.plain)
        .disabled(loading)
        .quickLookPreview($preview)
        .sheet(item: $page) { HTMLPageView(file: $0) }
    }

    private func open() {
        guard let source else { return }
        loading = true
        failed = nil
        Task {
            do {
                let u = try await Files.shared.file(source, file)
                if isHTML(mime: file.mime, name: file.name) {
                    page = HTMLFile(url: u, name: file.name.isEmpty ? u.lastPathComponent : file.name)
                } else {
                    preview = u
                }
            } catch {
                failed = plainReason(error) ?? "没打开，点一下重试"
            }
            loading = false
        }
    }
}

/// Takes a photo.
struct CameraPicker: UIViewControllerRepresentable {
    let onImage: (UIImage) -> Void
    @Environment(\.dismiss) private var dismiss

    static var available: Bool { UIImagePickerController.isSourceTypeAvailable(.camera) }

    func makeUIViewController(context: Context) -> UIImagePickerController {
        let p = UIImagePickerController()
        p.sourceType = .camera
        p.delegate = context.coordinator
        return p
    }

    func updateUIViewController(_ vc: UIImagePickerController, context: Context) {}

    func makeCoordinator() -> Coordinator { Coordinator(self) }

    final class Coordinator: NSObject, UIImagePickerControllerDelegate, UINavigationControllerDelegate {
        let parent: CameraPicker

        init(_ parent: CameraPicker) { self.parent = parent }

        func imagePickerController(_ picker: UIImagePickerController, didFinishPickingMediaWithInfo info: [UIImagePickerController.InfoKey: Any]) {
            if let img = info[.originalImage] as? UIImage { parent.onImage(img) }
            parent.dismiss()
        }

        func imagePickerControllerDidCancel(_ picker: UIImagePickerController) { parent.dismiss() }
    }
}

/// Files an answer names: fetched from the computer only when tapped
/// (docs/features.md §4.4).
struct NamedFiles: View {
    let paths: [String]
    @Environment(\.blobSource) private var source
    @State private var loading: String?
    @State private var failed: [String: String] = [:]
    @State private var preview: URL?
    @State private var page: HTMLFile?

    var body: some View {
        ScrollView(.horizontal) {
            HStack(spacing: 8) {
                ForEach(paths, id: \.self) { p in
                    Button { open(p) } label: {
                        HStack(spacing: 6) {
                            if loading == p {
                                ProgressView().controlSize(.mini)
                            } else {
                                Image(systemName: failed[p] == nil ? fileSymbol(Files.mime(of: p)) : "exclamationmark.triangle.fill")
                            }
                            Text(failed[p] ?? "查看 \((p as NSString).lastPathComponent)").lineLimit(1)
                        }
                        .font(.caption)
                        .foregroundStyle(failed[p] == nil ? .secondary : Color.danger)
                        .padding(.horizontal, Space.lg).padding(.vertical, 6)
                        .background(Color(uiColor: .secondarySystemBackground), in: .capsule)
                    }
                    .buttonStyle(.plain)
                    .disabled(loading != nil)
                }
            }
        }
        .scrollIndicators(.hidden)
        .quickLookPreview($preview)
        .sheet(item: $page) { HTMLPageView(file: $0) }
    }

    private func open(_ p: String) {
        guard let source else { return }
        loading = p
        failed[p] = nil
        Task {
            do {
                let a = try await Files.shared.attachment(source, path: p)
                let u = try await Files.shared.file(source, a)
                if isHTML(mime: a.mime, name: a.name.isEmpty ? p : a.name) {
                    page = HTMLFile(url: u, name: a.name.isEmpty ? u.lastPathComponent : a.name)
                } else {
                    preview = u
                }
            } catch {
                failed[p] = plainReason(error) ?? "没打开，点一下重试"
            }
            loading = nil
        }
    }
}
