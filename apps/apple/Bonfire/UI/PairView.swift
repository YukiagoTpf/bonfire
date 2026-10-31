import SwiftUI
import VisionKit

/// Pairing with a hub (kindle): scan the QR code the hub shows, or paste its
/// link (docs/architecture.md §11).
struct PairView: View {
    let hubs: Hubs
    /// A link that came in from outside (a scanned code opened the app).
    var incoming: KindleLink?
    let onDone: () -> Void
    var onCancel: (() -> Void)?

    @State private var text = ""
    @State private var link: KindleLink?
    @State private var busy = false
    @State private var error: String?
    @State private var scanning = false

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: Space.xl) {
                Image(systemName: "flame.fill").font(.system(size: 36)).foregroundStyle(Palette.ember)
                Text("点燃篝火").font(.display).foregroundStyle(Palette.text)
                Text("在 hub 上运行 firelink kindle device <名字>，扫描它显示的二维码，或者粘贴它给出的 bonfire://kindle 链接。")
                    .font(.secondary).foregroundStyle(Palette.textSecondary)
                if let k = link {
                    VStack(alignment: .leading, spacing: Space.xs) {
                        Text("要配对的 hub").font(.sectionHeader).foregroundStyle(Palette.textSecondary)
                        Text(k.hubURL).font(.mono).foregroundStyle(Palette.text)
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(Space.l)
                    .background(Palette.card, in: .rect(cornerRadius: Radius.card))
                    HStack(spacing: Space.l) {
                        Pill(label: "配对", emphasized: true, busy: busy) { pair(k) }
                        Pill(label: "换一个", enabled: !busy) { link = nil }
                    }
                } else {
                    if Scanner.available {
                        Pill(label: "扫描二维码", emphasized: true) { scanning = true }
                    }
                    WellField(placeholder: "或者粘贴链接", text: $text)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                    Pill(label: "下一步", enabled: !text.trimmingCharacters(in: .whitespaces).isEmpty) {
                        if let k = Pairing.parse(text) { link = k; error = nil } else { error = "链接格式不对，应该是 bonfire://kindle?hub=…&code=…" }
                    }
                }
                if let error {
                    Text(error).font(.caption).foregroundStyle(StateTone.needsYou.text)
                }
                if let onCancel {
                    Pill(label: "取消", action: onCancel).padding(.top, Space.m)
                }
            }
            .frame(maxWidth: 480, alignment: .leading)
            .padding(Space.xxl)
            .frame(maxWidth: .infinity)
            .animation(Motion.smooth, value: link)
            .animation(Motion.snappy, value: error)
        }
        .scrollBounceBehavior(.basedOnSize)
        .defaultScrollAnchor(.center)
        .background(Palette.page)
        .onAppear { if let incoming { link = incoming } }
        .onChange(of: incoming) { _, k in if let k { link = k } }
        .sheet(isPresented: $scanning) {
            Scanner { code in
                scanning = false
                if let k = Pairing.parse(code) { link = k; error = nil } else { error = "这不是 Bonfire 的配对二维码" }
            }
            .ignoresSafeArea()
        }
    }

    private func pair(_ k: KindleLink) {
        busy = true
        error = nil
        Task {
            do {
                try await hubs.pair(k)
                onDone()
            } catch {
                self.error = error.localizedDescription
            }
            busy = false
        }
    }
}

/// The camera, reading QR codes.
private struct Scanner: UIViewControllerRepresentable {
    let onCode: (String) -> Void

    static var available: Bool { DataScannerViewController.isSupported && DataScannerViewController.isAvailable }

    func makeUIViewController(context: Context) -> DataScannerViewController {
        let vc = DataScannerViewController(recognizedDataTypes: [.barcode(symbologies: [.qr])], isHighlightingEnabled: true)
        vc.delegate = context.coordinator
        try? vc.startScanning()
        return vc
    }

    func updateUIViewController(_ vc: DataScannerViewController, context: Context) {}

    func makeCoordinator() -> Coordinator { Coordinator(onCode: onCode) }

    final class Coordinator: NSObject, DataScannerViewControllerDelegate {
        let onCode: (String) -> Void
        private var done = false

        init(onCode: @escaping (String) -> Void) { self.onCode = onCode }

        func dataScanner(_ s: DataScannerViewController, didAdd items: [RecognizedItem], allItems: [RecognizedItem]) {
            for case .barcode(let b) in items {
                guard !done, let v = b.payloadStringValue else { continue }
                done = true
                s.stopScanning()
                onCode(v)
            }
        }
    }
}
