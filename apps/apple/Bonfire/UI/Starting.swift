import SwiftUI

/// The sessions being started, by Starting.id.
@Observable
final class Startings {
    private var all: [String: Starting] = [:]

    subscript(id: String) -> Starting? {
        get { all[id] }
        set { all[id] = newValue }
    }
}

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
    /// In the box, not sent yet: goes on in the session's box, with the
    /// keyboard if it had it.
    var typing = ""
    var typingFocused = false
    var error: String?

    /// How long this page waits for the session to show something before
    /// its own page takes over anyway.
    private static let settleWait: Duration = .seconds(45)

    init(hubId: String, request: Bonfire_V1_StartSession, agent: String, title: String) {
        self.hubId = hubId
        self.request = request
        self.agent = agent
        self.title = title
    }

    /// Starts the session; returns its key once its own page has something
    /// to show, loaded already, and has sent what was typed meanwhile.
    func run(_ hubs: Hubs) async -> String? {
        guard let hub = hubs.hub(hubId) else {
            error = "没有连上 Firelink"
            return nil
        }
        let ref: SessionRef
        do {
            // Worktree creation can take up to 120s on large repos (docs/protocol.md §11.10).
            let timeout: Duration = request.hasWorktree ? .seconds(130) : .seconds(90)
            let r = try await hub.link.call(.with { $0.startSession = request }, timeout: timeout)
            guard case .sessionSummary(let s) = r.body else {
                error = "没启动起来，回到上一页再试一次"
                return nil
            }
            ref = s.ref
        } catch {
            self.error = failure("没启动起来", error, next: "回到上一页再试一次")
            return nil
        }
        // The tab is open, the agent still starting: its page would stay
        // empty, under a placeholder title, until the first message reaches
        // the transcript. This page stays meanwhile, the session's loading
        // behind it.
        let model = SessionModel(link: hub.link, key: ref.key)
        let following = SessionModel.Following(model)
        let deadline = ContinuousClock.now + Self.settleWait
        while !Self.shows(hub, model) && ContinuousClock.now < deadline {
            try? await Task.sleep(for: .milliseconds(200))
        }
        // Only now: before the agent is up it refuses messages. What it
        // will not take waits in the box.
        var kept: [String] = []
        for text in extra {
            switch await model.send(text, msgID: UUID().uuidString) {
            case .sent, .unknown: continue
            case .refused, .failed: kept.append(text)
            }
        }
        let left = kept + [typing.trimmingCharacters(in: .whitespacesAndNewlines)].filter { !$0.isEmpty }
        if !left.isEmpty { hub.editDraft(ref.key, left.joined(separator: "\n")) }
        SessionModel.hand(model, following, focus: typingFocused)
        return ref.key
    }

    /// Whether the session's page has something to show: the first message
    /// in its transcript, a question first (a folder to trust), or the
    /// agent gone.
    private static func shows(_ hub: Hub, _ model: SessionModel) -> Bool {
        let key = model.ref.key
        guard let s = hub.fleet.sessions[key] else { return false }
        return !model.turns.isEmpty || model.error != nil || s.state == .needsYou || s.hostStatus == .notRunning
            || hub.fleet.pending.contains { $0.session.key == key }
    }
}

/// The page of a session being started.
struct StartingView: View {
    @Bindable var starting: Starting
    @FocusState private var focused: Bool

    var body: some View {
        let prompt = starting.request.prompt
        let files = starting.request.attachments
        VStack(spacing: 0) {
            ScrollView {
                VStack(spacing: 14) {
                    if !prompt.isEmpty || !files.isEmpty { Bubble(text: prompt, attachments: files) }
                    ForEach(Array(starting.extra.enumerated()), id: \.offset) { i, t in
                        Bubble(text: t, note: queuedLabel(at: i, count: starting.extra.count), systemImage: "clock", queued: true)
                    }
                }
                .padding()
            }
            .defaultScrollAnchor(.bottom)
            VStack(alignment: .leading, spacing: 10) {
                // No close button: the page has Back (docs/ui-guidelines.md 1.1).
                if let e = starting.error {
                    NoticeLine(kind: .error, text: e).font(.subheadline)
                } else {
                    HStack(spacing: 8) {
                        ProgressView().controlSize(.small)
                        Text("正在启动 \(starting.agent)…").font(.subheadline).foregroundStyle(.secondary)
                    }
                }
                HStack(alignment: .bottom, spacing: 8) {
                    TextField("先写着，启动好了接着发", text: $starting.typing, axis: .vertical)
                        .lineLimit(1...6).focused($focused)
                        .onChange(of: focused) { _, f in starting.typingFocused = f }
                        .padding(.horizontal, Space.lg).padding(.vertical, Space.md)
                        .glassEffect(.regular, in: .rect(cornerRadius: 22))
                    Button {
                        let t = starting.typing.trimmingCharacters(in: .whitespacesAndNewlines)
                        guard !t.isEmpty else { return }
                        Motion.animate(Motion.sheet) { starting.extra.append(t) }
                        starting.typing = ""
                    } label: {
                        Image(systemName: "arrow.up").font(.body.weight(.semibold)).frame(width: 40, height: 40)
                    }
                    .buttonStyle(.glassProminent).buttonBorderShape(.circle)
                    .disabled(starting.error != nil || starting.typing.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                    .accessibilityLabel("启动好后发送")
                }
            }
            .padding()
        }
        .navigationTitle(starting.title)
        .navigationBarTitleDisplayMode(.inline)
    }
}
