import SwiftUI

// Command-failure card for the card zone above the composer
// (`error` in `design/components.json`, aligned with `ApprovalCard` variant `error` in
// `apps/web/src/ui/agent/ApprovalCard.tsx` and `docs/design-system.md` 4.2, 6):
// - Leading danger triangle mark + title (`运行出错` or `「<Worker>」运行出错`)
// - Exact command block (`$ <command>`) in sunken surface
// - First output lines in the failed-log surface (`surface-error-log`)
// - Light buttons only (`看报错` / `让 Leader 重试` or `重试命令`), no scope menu.

struct CommandErrorCardView: View {
    let card: CommandErrorCardModel
    var busy: Bool = false
    var error: String? = nil
    var onDismissError: (() -> Void)? = nil
    let onInspect: () -> Void
    let onRetry: (() -> Void)?

    @Environment(\.displayScale) private var displayScale

    var body: some View {
        let hairline = 1 / max(displayScale, 1)

        VStack(alignment: .leading, spacing: Space.lg) {
            HStack(spacing: Space.md) {
                HStateMark(kind: .error, size: 11, slot: true)
                    .accessibilityHidden(true)
                Text(card.title)
                    .font(.dsBaseMedium)
                    .foregroundStyle(Color.textPrimary)
                    .lineLimit(1)
                    .truncationMode(.tail)
                Spacer(minLength: 0)
            }

            if !card.command.isEmpty {
                commandBlock(hairline: hairline)
            }

            if let preview = card.outputPreview, !preview.isEmpty {
                outputPreviewBlock(preview, hairline: hairline)
            }

            if let error, !error.isEmpty {
                NoticeLine(
                    kind: .error,
                    text: error,
                    action: onDismissError.map { dismiss in
                        NoticeAction(label: "关掉提示", symbol: BonfireIcon.close.systemName, run: dismiss)
                    }
                )
                .font(.dsSm)
            }

            HStack(spacing: Space.md) {
                Spacer(minLength: 0)
                Button(card.inspectLabel) {
                    onInspect()
                }
                .answerStyle(primary: false)
                .disabled(busy)
                .accessibilityIdentifier("errorCard.inspect")

                if let retryLabel = card.retryLabel, let onRetry {
                    Button {
                        onRetry()
                    } label: {
                        Text(retryLabel)
                            .opacity(busy ? 0 : 1)
                            .overlay {
                                if busy {
                                    ProgressView().controlSize(.small)
                                }
                            }
                    }
                    .answerStyle(primary: false)
                    .disabled(busy)
                    .accessibilityIdentifier("errorCard.retry")
                }
            }
        }
        .accessibilityIdentifier("errorCard.\(card.key)")
    }

    private func commandBlock(hairline: CGFloat) -> some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(alignment: .firstTextBaseline, spacing: Space.xs) {
                Text("$")
                    .foregroundStyle(Color.textTertiary)
                    .accessibilityHidden(true)
                Text(card.command)
                    .foregroundStyle(Color.textPrimary)
                    .textSelection(.enabled)
            }
            .font(.mono)
            .padding(.horizontal, Space.lg)
            .padding(.vertical, Space.md)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(Color.sunken, in: RoundedRectangle(cornerRadius: Radius.control, style: .continuous))
        .overlay {
            RoundedRectangle(cornerRadius: Radius.control, style: .continuous)
                .strokeBorder(Color.line, lineWidth: hairline)
        }
    }

    private func outputPreviewBlock(_ preview: String, hairline: CGFloat) -> some View {
        ScrollView(.vertical, showsIndicators: false) {
            Text(preview)
                .font(.mono)
                .foregroundStyle(Color.textSecondary)
                .fixedSize(horizontal: false, vertical: true)
                .frame(maxWidth: .infinity, alignment: .leading)
                .textSelection(.enabled)
                .padding(.horizontal, Space.lg)
                .padding(.vertical, Space.md)
        }
        .frame(maxHeight: 112)
        .fixedSize(horizontal: false, vertical: true)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(Color.danger.opacity(0.08), in: RoundedRectangle(cornerRadius: Radius.control, style: .continuous))
        .background(Color.sunken, in: RoundedRectangle(cornerRadius: Radius.control, style: .continuous))
        .overlay {
            RoundedRectangle(cornerRadius: Radius.control, style: .continuous)
                .strokeBorder(Color.danger.opacity(0.24), lineWidth: hairline)
        }
    }
}
