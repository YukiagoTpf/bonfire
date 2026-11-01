import QuickLook
import SwiftUI
import UIKit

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
    @Binding var files: [OutgoingFile]
    let retry: (OutgoingFile) -> Void

    var body: some View {
        ScrollView(.horizontal) {
            HStack(spacing: 10) {
                ForEach(files) { f in
                    OutgoingChip(file: f) {
                        f.task?.cancel()
                        withAnimation(.snappy) { files.removeAll { $0.id == f.id } }
                    } retry: { retry(f) }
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
                        Image(systemName: "arrow.clockwise.circle.fill").font(.title2)
                            .foregroundStyle(.white, StateTone.needsYou.dot)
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
            Button(action: remove) {
                Image(systemName: "xmark.circle.fill").font(.body).foregroundStyle(.white, .black.opacity(0.6))
            }
            .offset(x: 6, y: -6)
            .accessibilityLabel("去掉")
        }
        .animation(.snappy, value: file.sent != nil)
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
                    ForEach(Array(images.enumerated()), id: \.offset) { _, a in BlobImage(image: a, height: height * 0.8) }
                }
            }
            .scrollIndicators(.hidden)
            .defaultScrollAnchor(alignment == .trailing ? .trailing : .leading)
        }
    }
}

/// An image from the hub; Quick Look on a tap.
struct BlobImage: View {
    let image: Attachment
    let height: CGFloat
    @Environment(\.blobSource) private var source
    @State private var thumb: UIImage?
    @State private var failed = false
    @State private var preview: URL?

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
        .quickLookPreview($preview)
        .accessibilityLabel("图片")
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
        Task { preview = try? await Files.shared.file(source, image) }
    }
}

/// A file that is not an image: name, size; Quick Look on a tap.
struct FileCard: View {
    let file: Attachment
    @Environment(\.blobSource) private var source
    @State private var loading = false
    @State private var failed: String?
    @State private var preview: URL?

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
                    Text(failed ?? byteSize(file.size)).font(.caption).foregroundStyle(failed == nil ? .secondary : StateTone.needsYou.text)
                }
            }
            .padding(.horizontal, 12).padding(.vertical, 9)
            .frame(maxWidth: 260, alignment: .leading)
            .background(Color(uiColor: .secondarySystemBackground), in: .rect(cornerRadius: 16))
        }
        .buttonStyle(.plain)
        .disabled(loading)
        .quickLookPreview($preview)
    }

    private func open() {
        guard let source else { return }
        loading = true
        failed = nil
        Task {
            do {
                preview = try await Files.shared.file(source, file)
            } catch {
                failed = error.localizedDescription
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

    var body: some View {
        ScrollView(.horizontal) {
            HStack(spacing: 8) {
                ForEach(paths, id: \.self) { p in
                    Button { open(p) } label: {
                        HStack(spacing: 6) {
                            if loading == p {
                                ProgressView().controlSize(.mini)
                            } else {
                                Image(systemName: failed[p] == nil ? fileSymbol(Files.mime(of: p)) : "exclamationmark.circle")
                            }
                            Text(failed[p] ?? "查看 \((p as NSString).lastPathComponent)").lineLimit(1)
                        }
                        .font(.caption)
                        .foregroundStyle(failed[p] == nil ? .secondary : StateTone.needsYou.text)
                        .padding(.horizontal, 10).padding(.vertical, 6)
                        .background(Color(uiColor: .secondarySystemBackground), in: .capsule)
                    }
                    .buttonStyle(.plain)
                    .disabled(loading != nil)
                }
            }
        }
        .scrollIndicators(.hidden)
        .quickLookPreview($preview)
    }

    private func open(_ p: String) {
        guard let source else { return }
        loading = p
        failed[p] = nil
        Task {
            do {
                preview = try await Files.shared.fetch(source, path: p)
            } catch {
                failed[p] = error.localizedDescription
            }
            loading = nil
        }
    }
}
