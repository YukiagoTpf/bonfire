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
    var embeddedInDock: Bool = false

    @Environment(\.dynamicTypeSize) private var typeSize

    private var shortPath: String {
        WorktreeRules.shortPath(worktree)
    }

    var body: some View {
        let cardBody = VStack(alignment: .leading, spacing: Space.lg) {
            HStack(spacing: Space.md) {
                Image(systemName: "arrow.triangle.branch")
                    .font(.dsBaseMedium)
                    .foregroundStyle(Color.textPrimary)
                    .frame(width: 28, height: 28)
                    .background(Color.sunken, in: .rect(cornerRadius: Radius.control))
                    .accessibilityHidden(true)
                Text(WorktreeRules.cardTitle)
                    .font(.dsBaseMedium)
                    .foregroundStyle(Color.textPrimary)
                    .fixedSize(horizontal: false, vertical: true)
            }

            VStack(alignment: .leading, spacing: Space.xs) {
                if !worktree.branch.isEmpty {
                    Text(worktree.branch)
                        .font(.mono)
                        .foregroundStyle(Color.textPrimary)
                        .textSelection(.enabled)
                        .fixedSize(horizontal: false, vertical: true)
                }
                if !shortPath.isEmpty {
                    Text(shortPath)
                        .font(.dsXs.monospaced())
                        .foregroundStyle(Color.textSecondary)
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
                .font(.dsSm)
                .motionTransition(.blurReplace)
            }

            actions
        }
        .motion(Motion.snappy, value: error)
        .motion(Motion.snappy, value: busy)

        if embeddedInDock {
            cardBody
        } else {
            cardBody
                .padding(Space.xl)
                .bonfireCard(cornerRadius: Radius.sheet)
        }
    }

    @ViewBuilder
    private var actions: some View {
        // Unified order (design-system 6, 7.2): destructive/decline left, keep/allow right; light buttons only.
        if typeSize.isAccessibilitySize {
            VStack(spacing: Space.md) {
                deleteButton
                keepButton
            }
        } else {
            HStack(spacing: Space.md) {
                deleteButton
                keepButton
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
