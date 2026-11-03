import SwiftUI

/// A session being started (docs/ui-research.md R10): its page shows at
/// once, with the first message, and what is typed meanwhile waits to go
/// after it.
@Observable
final class Starting {
    let id = UUID().uuidString
    let hubId: String
    let request: Bonfire_V1_StartSession
    /// "Claude", for "正在启动 Claude…".
    let agent: String
    let title: String
    var extra: [String] = []
    var error: String?

    init(hubId: String, request: Bonfire_V1_StartSession, agent: String, title: String) {
        self.hubId = hubId
        self.request = request
        self.agent = agent
        self.title = title
    }

    /// Starts the session; on success returns its key, and has sent what was
    /// typed meanwhile.
    func run(_ hubs: Hubs) async -> String? {
        guard let link = hubs.hub(hubId)?.link else {
            error = "没有连上 hub"
            return nil
        }
        do {
            let r = try await link.call(.with { $0.startSession = request }, timeout: .seconds(90))
            guard case .sessionSummary(let s) = r.body else {
                error = "没启动起来"
                return nil
            }
            let ref = s.ref
            let extra = extra
            Task {
                for text in extra {
                    _ = try? await link.call(.with {
                        $0.sendMessage = .with { $0.session = ref; $0.text = text; $0.clientMsgID = UUID().uuidString }
                    })
                }
            }
            return ref.key
        } catch {
            self.error = error.localizedDescription
            return nil
        }
    }
}

/// The page of a session being started.
struct StartingView: View {
    let starting: Starting
    let onClose: () -> Void
    @State private var text = ""
    @FocusState private var focused: Bool

    var body: some View {
        let prompt = starting.request.prompt
        VStack(spacing: 0) {
            ScrollView {
                VStack(spacing: 14) {
                    if !prompt.isEmpty { Bubble(text: prompt) }
                    ForEach(Array(starting.extra.enumerated()), id: \.offset) { _, t in
                        Bubble(text: t, note: "排队中", systemImage: "clock")
                    }
                }
                .padding()
            }
            .defaultScrollAnchor(.bottom)
            VStack(alignment: .leading, spacing: 10) {
                if let e = starting.error {
                    HStack {
                        Label(e, systemImage: "exclamationmark.triangle.fill")
                            .font(.subheadline).foregroundStyle(StateTone.needsYou.text)
                        Spacer()
                        Button("关闭", action: onClose)
                    }
                } else {
                    HStack(spacing: 8) {
                        ProgressView().controlSize(.small)
                        Text("正在启动 \(starting.agent)…").font(.subheadline).foregroundStyle(.secondary)
                    }
                }
                HStack(alignment: .bottom, spacing: 8) {
                    TextField("先写着，启动好了接着发", text: $text, axis: .vertical)
                        .lineLimit(1...6).focused($focused)
                        .padding(.horizontal, 14).padding(.vertical, 10)
                        .glassEffect(.regular, in: .rect(cornerRadius: 22))
                    Button {
                        let t = text.trimmingCharacters(in: .whitespacesAndNewlines)
                        guard !t.isEmpty else { return }
                        withAnimation(.smooth) { starting.extra.append(t) }
                        text = ""
                    } label: {
                        Image(systemName: "arrow.up").font(.body.weight(.semibold)).frame(width: 40, height: 40)
                    }
                    .buttonStyle(.glassProminent).buttonBorderShape(.circle)
                    .disabled(starting.error != nil || text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                    .accessibilityLabel("启动好后发送")
                }
            }
            .padding()
        }
        .navigationTitle(starting.title)
        .navigationBarTitleDisplayMode(.inline)
    }
}
