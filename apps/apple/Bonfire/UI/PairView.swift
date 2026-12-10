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
    @State private var approveLink: ApproveLink?
    @State private var busy = false
    @State private var error: String?
    @State private var scanning = false
    @State private var paired = 0

    var body: some View {
        Group {
            if let approve = approveLink {
                PairApprovalBody(hubs: hubs, target: .approveLink(approve), onBusyChange: { busy = $0 }, onDone: onDone)
            } else {
                pairForm
            }
        }
        .toolbar {
            if let onCancel {
                ToolbarItem(placement: .cancellationAction) {
                    Button("取消", role: .cancel, action: onCancel)
                        .disabled(busy)
                }
            }
        }
        .interactiveDismissDisabled(busy)
        .onAppear { if let incoming { link = incoming } }
        .onChange(of: incoming) { _, k in if let k { link = k } }
        .fullScreenCover(isPresented: $scanning) {
            NavigationStack {
                Scanner { code in
                    scanning = false
                    take(code)
                }
                .ignoresSafeArea()
                .toolbar {
                    ToolbarItem(placement: .cancellationAction) { Button("取消", role: .cancel) { scanning = false } }
                }
            }
        }
    }

    private var pairForm: some View {
        Form {
            Section {
                VStack(spacing: 10) {
                    Image(systemName: "flame.fill")
                        .resizable()
                        .scaledToFit()
                        .frame(width: 52, height: 52)
                        .foregroundStyle(Color.ember.gradient)
                        .symbolEffect(.bounce, value: link)
                        .accessibilityHidden(true)
                    Text("点燃篝火").font(.title.bold())
                    Text("在 Firelink 上运行 firelink kindle device <名字>，扫描它显示的二维码，或者粘贴它给出的链接。")
                        .font(.subheadline).foregroundStyle(.secondary).multilineTextAlignment(.center)
                }
                .frame(maxWidth: .infinity)
                .padding(.vertical, 8)
                .listRowBackground(Color.clear)
            }
            if let k = link {
                Section("要配对的 Firelink") {
                    Text(k.hubURL).font(.mono).textSelection(.enabled)
                }
                Section {
                    Button { pair(k) } label: {
                        HStack {
                            Text("配对")
                            Spacer()
                            if busy { ProgressView() }
                        }
                    }
                    .disabled(busy)
                    Button("换一个链接", role: .cancel) { link = nil }.disabled(busy)
                }
            } else {
                Section {
                    if Scanner.available {
                        Button("扫描二维码", systemImage: "qrcode.viewfinder") { scanning = true }
                    }
                    PasteButton(payloadType: String.self) { strings in
                        let s = strings.first ?? ""
                        Task { @MainActor in take(s) }
                    }
                    .buttonBorderShape(.capsule)
                }
                Section("或者手动输入") {
                    TextField("bonfire://kindle?…", text: $text, axis: .vertical)
                        .font(.mono)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                        .onSubmit { take(text) }
                    Button("用这个链接") { take(text) }
                        .disabled(text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                }
            }
            if let error {
                Section {
                    NoticeLine(kind: .error, text: error)
                }
            }
        }
        .motion(Motion.sheet, value: link)
        .motion(Motion.snappy, value: error)
        .sensoryFeedback(.success, trigger: paired)
    }

    private func take(_ s: String) {
        if let k = Pairing.parse(s) {
            link = k
            approveLink = nil
            error = nil
        } else if let a = Pairing.parseApprove(s) {
            switch hubs.matchSpace(for: a) {
            case .notFound:
                error = PairRequestMatcher.noMatchingSpaceMessage
            case .notOwner:
                error = PairRequestMatcher.notOwnerMessage
            case .matched:
                link = nil
                error = nil
                approveLink = a
            }
        } else {
            error = "这不是 Bonfire 的配对或登录链接，应该是 bonfire://kindle?… 或 bonfire://approve?…"
        }
    }

    private func pair(_ k: KindleLink) {
        busy = true
        error = nil
        Task {
            do {
                try await hubs.pair(k)
                paired += 1
                onDone()
            } catch {
                self.error = failure("没配对成", error)
            }
            busy = false
        }
    }
}

/// The camera, reading QR codes.
struct Scanner: UIViewControllerRepresentable {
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
