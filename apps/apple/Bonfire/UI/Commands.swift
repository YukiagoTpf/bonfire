import SwiftUI

/// The agent's slash commands, for a message that starts with "/": those
/// whose name has what follows the slash, starts first; a tap sends one
/// (docs/features.md §3.7).
struct CommandPalette: View {
    /// nil until they come.
    let commands: [Bonfire_V1_CommandOption]?
    let query: String
    let onPick: (String) -> Void

    private static let rowHeight: CGFloat = 40

    var body: some View {
        let q = query.lowercased()
        let list = (commands ?? []).filter { q.isEmpty || $0.name.lowercased().contains(q) }
            .sorted { a, b in a.name.lowercased().hasPrefix(q) && !b.name.lowercased().hasPrefix(q) }
        if commands == nil {
            ProgressView().frame(maxWidth: .infinity).frame(height: Self.rowHeight)
                .glassEffect(.regular, in: .rect(cornerRadius: 20))
        } else if !list.isEmpty {
            ScrollView {
                LazyVStack(alignment: .leading, spacing: 0) {
                    ForEach(list, id: \.name) { c in
                        Button { onPick(c.name) } label: {
                            HStack(spacing: 10) {
                                Text("/" + c.name).font(.subheadline.monospaced()).lineLimit(1)
                                Text(c.description_p).font(.subheadline).foregroundStyle(.secondary).lineLimit(1)
                                Spacer(minLength: 0)
                                if c.kind == "skill" {
                                    Image(systemName: "sparkles").font(.caption).foregroundStyle(.tertiary)
                                }
                            }
                            .padding(.horizontal, 16)
                            .frame(height: Self.rowHeight)
                            .contentShape(.rect)
                        }
                        .buttonStyle(.plain)
                    }
                }
            }
            .scrollBounceBehavior(.basedOnSize)
            .frame(height: min(CGFloat(list.count), 6) * Self.rowHeight)
            .glassEffect(.regular, in: .rect(cornerRadius: 20))
        }
    }
}
