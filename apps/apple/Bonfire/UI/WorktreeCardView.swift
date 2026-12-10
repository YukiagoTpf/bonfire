import SwiftUI

/// Post-session worktree keep/delete card shown on an ended session whose
/// `worktree.state == .ask` (docs/protocol.md §5.12, docs/ui-guidelines.md 1.6, 1.8, 3.3, 3.5).
struct WorktreeCardView: View {
    let worktree: Bonfire_V1_SessionWorktree
    let busy: Bonfire_V1_WorktreeAction?
    let error: String?
    let onKeep: () -> Void
    let onDelete: () -> Void
    let onDismissError: () -> Void

    @Environment(\.dynamicTypeSize) private var typeSize

    private var shortPath: String {
        WorktreeRules.shortPath(worktree)
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            HStack(spacing: 10) {
                Image(systemName: "arrow.triangle.branch")
                    .font(.body.weight(.semibold))
                    .foregroundStyle(.primary)
                    .frame(width: 28, height: 28)
                    .background(Color(uiColor: .tertiarySystemFill), in: .rect(cornerRadius: 8))
                    .accessibilityHidden(true)
                Text(WorktreeRules.cardTitle)
                    .font(.headline)
                    .foregroundStyle(.primary)
                    .fixedSize(horizontal: false, vertical: true)
            }

            VStack(alignment: .leading, spacing: 4) {
                if !worktree.branch.isEmpty {
                    Text(worktree.branch)
                        .font(.subheadline.monospaced())
                        .foregroundStyle(.primary)
                        .textSelection(.enabled)
                        .fixedSize(horizontal: false, vertical: true)
                }
                if !shortPath.isEmpty {
                    Text(shortPath)
                        .font(.caption.monospaced())
                        .foregroundStyle(.secondary)
                        .lineLimit(2)
                        .truncationMode(.middle)
                        .textSelection(.enabled)
                }
            }

            if let error {
                NoticeLine(
                    kind: .error,
                    text: error,
                    action: NoticeAction(label: "关掉提示", symbol: "xmark", run: onDismissError)
                )
                .font(.footnote)
                .transition(.blurReplace)
            }

            actions
        }
        .padding(16)
        .background(Color(uiColor: .secondarySystemBackground), in: .rect(cornerRadius: 22))
        .overlay {
            RoundedRectangle(cornerRadius: 22)
                .strokeBorder(StateTone.needsYou.dot.opacity(0.3))
        }
        .motion(Motion.snappy, value: error)
        .motion(Motion.snappy, value: busy)
    }

    @ViewBuilder
    private var actions: some View {
        if typeSize.isAccessibilitySize {
            VStack(spacing: 8) {
                keepButton
                deleteButton
            }
        } else {
            HStack(spacing: 10) {
                keepButton
                deleteButton
            }
        }
    }

    private var keepButton: some View {
        Button(action: onKeep) {
            HStack(spacing: 6) {
                if busy == .keep {
                    ProgressView().controlSize(.small)
                }
                Text(WorktreeRules.keepButtonTitle)
                    .lineLimit(1)
            }
            .font(.subheadline.weight(.medium))
            .frame(maxWidth: .infinity)
            .frame(minHeight: 44)
        }
        .buttonStyle(.bordered)
        .disabled(busy != nil)
        .accessibilityLabel("留着 worktree")
    }

    private var deleteButton: some View {
        Button(role: .destructive, action: onDelete) {
            HStack(spacing: 6) {
                if busy == .delete {
                    ProgressView().controlSize(.small)
                }
                Text(WorktreeRules.deleteButtonTitle)
                    .lineLimit(1)
            }
            .font(.subheadline.weight(.medium))
            .frame(maxWidth: .infinity)
            .frame(minHeight: 44)
        }
        .buttonStyle(.bordered)
        .tint(Color.danger)
        .disabled(busy != nil)
        .accessibilityLabel("删掉 worktree")
    }
}
