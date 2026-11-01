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

/// Files of the session's directory for an "@" being typed; a tap puts
/// the path in the message (docs/ui-polish.md U7).
struct FilePalette: View {
    let model: SessionModel
    let query: String
    let onPick: (String) -> Void
    @State private var paths: [String]?

    private static let rowHeight: CGFloat = 40

    var body: some View {
        Group {
            if let paths, !paths.isEmpty {
                ScrollView {
                    LazyVStack(alignment: .leading, spacing: 0) {
                        ForEach(paths, id: \.self) { p in
                            Button { onPick(p) } label: {
                                HStack(spacing: 8) {
                                    Image(systemName: "doc").font(.caption).foregroundStyle(.tertiary)
                                    Text((p as NSString).lastPathComponent).font(.subheadline.monospaced()).lineLimit(1)
                                    Text((p as NSString).deletingLastPathComponent).font(.caption).foregroundStyle(.secondary)
                                        .lineLimit(1).truncationMode(.head)
                                    Spacer(minLength: 0)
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
                .frame(height: min(CGFloat(paths.count), 6) * Self.rowHeight)
                .glassEffect(.regular, in: .rect(cornerRadius: 20))
            } else if paths == nil {
                ProgressView().frame(maxWidth: .infinity).frame(height: Self.rowHeight)
                    .glassEffect(.regular, in: .rect(cornerRadius: 20))
            }
        }
        .task(id: query) {
            // Asks once typing pauses.
            try? await Task.sleep(for: .milliseconds(200))
            guard !Task.isCancelled else { return }
            paths = await model.listFiles(query)
        }
    }
}
