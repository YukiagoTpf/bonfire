import SwiftUI

/// Names a session (docs/protocol.md §5.5): the user's own name, kept on
/// the hub, which the agent's later titles no longer change; or the agent's
/// title back. Shown at once, taken back if the hub says no; the same on
/// every device.
struct RenameSheet: View {
    let hub: Hub
    let key: String

    @Environment(\.dismiss) private var dismiss
    @State private var typed = ""
    /// The name on its way to the hub; "" for the agent's title.
    @State private var sending: String?
    /// Why the hub did not take it.
    @State private var error: String?
    @State private var done = 0
    @FocusState private var focused: Bool

    var body: some View {
        NavigationStack {
            Form {
                if let s = hub.fleet.sessions[key] {
                    Section {
                        TextField(agentTitle(s).isEmpty ? "名字" : agentTitle(s), text: $typed, axis: .vertical)
                            .lineLimit(1...3)
                            .focused($focused)
                            .submitLabel(.done)
                            // Return saves; a vertical field takes it as a new line otherwise.
                            .onChange(of: typed) { _, t in
                                if t.contains("\n") {
                                    typed = t.replacingOccurrences(of: "\n", with: "")
                                    save()
                                }
                            }
                        if let error {
                            NoticeLine(kind: .error, text: error).font(.footnote)
                                .transition(.opacity)
                        }
                    } footer: {
                        Text("自己起的名字 agent 不再改，几台设备看到的一样。")
                    }
                    if s.titleByUser {
                        Section {
                            Button { choose("") } label: {
                                HStack {
                                    VStack(alignment: .leading, spacing: 2) {
                                        Text("用 agent 的标题")
                                        if !agentTitle(s).isEmpty {
                                            Text(agentTitle(s)).font(.footnote).foregroundStyle(.secondary).lineLimit(2)
                                        }
                                    }
                                    Spacer()
                                    if sending == "" { ProgressView() }
                                }
                                .contentShape(.rect)
                            }
                            .disabled(sending != nil)
                        }
                    }
                } else {
                    ContentUnavailableView("会话不在了", systemImage: "circle.dashed")
                }
            }
            .navigationTitle("改名字")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("取消") { dismiss() }
                }
                ToolbarItem(placement: .confirmationAction) {
                    // Spins in place, not tapped twice (docs/ui-guidelines.md 1.8).
                    Button("保存", action: save)
                        .opacity(sending != nil && sending != "" ? 0 : 1)
                        .overlay { if sending != nil && sending != "" { ProgressView() } }
                        .disabled(sending != nil || hub.fleet.sessions[key] == nil)
                }
            }
            .motion(Motion.snappy, value: error)
            .sensoryFeedback(.success, trigger: done)
            .onAppear {
                if let s = hub.fleet.sessions[key] {
                    typed = s.titleByUser ? s.title : agentTitle(s)
                }
                focused = true
            }
        }
        .presentationDetents([.medium, .large])
    }

    /// The agent's title, also from a hub that kept it only as the title.
    private func agentTitle(_ s: SessionSummary) -> String {
        s.agentTitle.isEmpty && !s.titleByUser ? s.title : s.agentTitle
    }

    private func save() {
        guard let s = hub.fleet.sessions[key] else { return }
        let t = typed.trimmingCharacters(in: .whitespacesAndNewlines)
        // Unchanged: nothing to send.
        if t == (s.titleByUser ? s.title : agentTitle(s)) {
            dismiss()
            return
        }
        // Emptied: the agent's title back.
        choose(t)
    }

    /// Sends the name; the sheet goes once the hub took it.
    private func choose(_ t: String) {
        guard sending == nil, let s = hub.fleet.sessions[key] else { return }
        if t.isEmpty && !s.titleByUser {
            dismiss()
            return
        }
        sending = t
        error = nil
        Task {
            let why = await hub.setTitle(key, t)
            sending = nil
            if let why {
                error = why
            } else {
                done += 1
                dismiss()
            }
        }
    }
}
