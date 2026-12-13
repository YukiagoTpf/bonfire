import SwiftUI

/// Tracks an in-flight `MoveToHeadless` request so buttons disable while it runs (ui-guidelines 1.8).
enum HeadlessMoveInFlight: Equatable {
    case start
    case interrupt
    case cancel
}

/// Quiet notice shown right under the session header for `SessionSummary.headless_move`
/// (docs/protocol.md §5.11). Neutral tone (not the trouble card style); wraps cleanly on phone.
struct HeadlessMoveHeaderNotice: View {
    let spec: HeadlessMoveNoticeSpec?
    let pending: Bool
    let inFlight: HeadlessMoveInFlight?
    let requestError: String?
    let onOpenConfirm: () -> Void
    let onInterrupt: () -> Void
    let onCancel: () -> Void
    let onRetry: () -> Void
    let onOpenReplacement: (String) -> Void
    let onDismissError: () -> Void

    var body: some View {
        let hasMain = spec != nil || pending
        if hasMain || requestError != nil {
            VStack(spacing: 6) {
                if let spec {
                    noticeBody(spec)
                } else if pending {
                    HStack(spacing: 8) {
                        ProgressView().controlSize(.small)
                        Text("切到无头 · 正在提交…")
                            .font(.footnote)
                            .foregroundStyle(.secondary)
                            .frame(maxWidth: .infinity, alignment: .leading)
                    }
                    .frame(minHeight: 32)
                    .padding(.horizontal, Space.lg)
                    .padding(.vertical, 8)
                    .glassEffect(.regular, in: .rect(cornerRadius: 18))
                }
                if let requestError {
                    NoticeLine(
                        kind: .error,
                        text: requestError,
                        action: NoticeAction(label: "关掉提示", symbol: "xmark", run: onDismissError)
                    )
                    .font(.footnote)
                    .noticeSurface()
                }
            }
            .padding(.horizontal, 12)
            .padding(.vertical, 4)
            .frame(maxWidth: readableWidth)
            .frame(maxWidth: .infinity)
        }
    }

    @ViewBuilder
    private func noticeBody(_ spec: HeadlessMoveNoticeSpec) -> some View {
        switch spec.kind {
        case .offer:
            HStack(alignment: .center, spacing: 8) {
                Text(spec.headline)
                    .font(.footnote)
                    .foregroundStyle(.secondary)
                    .lineLimit(2)
                    .fixedSize(horizontal: false, vertical: true)
                    .frame(maxWidth: .infinity, alignment: .leading)
                Button(action: onOpenConfirm) {
                    Label(HeadlessMoveNoticeAction.openConfirm.label, systemImage: BonfireIcon.moveToHeadless.systemName)
                        .font(.footnote.weight(.medium))
                        .foregroundStyle(.primary)
                        .fixedSize()
                        .padding(.horizontal, 8)
                        .frame(minHeight: 32)
                        .contentShape(.rect)
                }
                .buttonStyle(.plain)
                .disabled(inFlight != nil)
                .accessibilityLabel("切到无头")
            }
            .padding(.leading, Space.lg)
            .padding(.trailing, 8)
            .padding(.vertical, 6)
            .glassEffect(.regular, in: .rect(cornerRadius: 18))

        case .progress(_, let steps):
            VStack(alignment: .leading, spacing: 8) {
                HStack(alignment: .center, spacing: 8) {
                    ProgressView()
                        .controlSize(.small)
                        .accessibilityHidden(true)
                    Text(spec.headline)
                        .font(.footnote)
                        .foregroundStyle(.primary)
                        .lineLimit(2)
                        .fixedSize(horizontal: false, vertical: true)
                        .frame(maxWidth: .infinity, alignment: .leading)
                    HeadlessMoveStepIndicator(progress: steps)
                }
                .frame(minHeight: 24)
                .accessibilityElement(children: .combine)
                .accessibilityLabel("\(spec.headline)，第 \(steps.current) 步，共 \(steps.total) 步")

                if !spec.actions.isEmpty {
                    FlowLayout(spacing: 8) {
                        ForEach(spec.actions, id: \.self) { action in
                            progressActionButton(action)
                        }
                    }
                }
            }
            .padding(.horizontal, Space.lg)
            .padding(.vertical, Space.md)
            .glassEffect(.regular, in: .rect(cornerRadius: 18))

        case .succeeded(let replacementKey):
            Button {
                onOpenReplacement(replacementKey)
            } label: {
                HStack(spacing: 8) {
                    Image(systemName: "checkmark")
                        .font(.caption.weight(.semibold))
                        .foregroundStyle(.secondary)
                        .accessibilityHidden(true)
                    Text(spec.headline)
                        .font(.footnote.weight(.medium))
                        .foregroundStyle(.primary)
                        .frame(maxWidth: .infinity, alignment: .leading)
                    Image(systemName: "chevron.right")
                        .font(.footnote.weight(.semibold))
                        .foregroundStyle(.tertiary)
                        .accessibilityHidden(true)
                }
                .frame(minHeight: 32)
                .contentShape(.rect)
            }
            .buttonStyle(.plain)
            .padding(.horizontal, Space.lg)
            .padding(.vertical, 6)
            .glassEffect(.regular, in: .rect(cornerRadius: 18))
            .accessibilityLabel("已切到无头，打开新会话")

        case .unknown:
            NoticeLine(kind: .warning, text: spec.headline)
                .font(.footnote)
                .noticeSurface()

        case .failed(let detail, let canRetry):
            HStack(alignment: .center, spacing: 8) {
                Image(systemName: "exclamationmark.triangle.fill")
                    .font(.caption)
                    .foregroundStyle(Color.danger)
                    .accessibilityHidden(true)
                VStack(alignment: .leading, spacing: 2) {
                    Text(spec.headline)
                        .font(.footnote)
                        .foregroundStyle(.primary)
                        .fixedSize(horizontal: false, vertical: true)
                    if let detail {
                        Text(detail)
                            .font(.caption)
                            .foregroundStyle(.secondary)
                            .lineLimit(3)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                if canRetry {
                    Button(action: onRetry) {
                        Text(HeadlessMoveNoticeAction.retry.label)
                            .font(.footnote.weight(.medium))
                            .foregroundStyle(.primary)
                            .fixedSize()
                            .padding(.horizontal, 8)
                            .frame(minHeight: 32)
                            .contentShape(.rect)
                    }
                    .buttonStyle(.plain)
                    .disabled(inFlight != nil)
                    .accessibilityLabel("再试切到无头")
                }
            }
            .padding(.leading, Space.lg)
            .padding(.trailing, canRetry ? 8 : 14)
            .padding(.vertical, 8)
            .glassEffect(.regular, in: .rect(cornerRadius: 18))
        }
    }

    @ViewBuilder
    private func progressActionButton(_ action: HeadlessMoveNoticeAction) -> some View {
        let isBusy = (action == .interrupt && inFlight == .interrupt)
            || (action == .cancel && inFlight == .cancel)
        Button {
            switch action {
            case .interrupt: onInterrupt()
            case .cancel: onCancel()
            default: break
            }
        } label: {
            ZStack {
                Text(action.label)
                    .opacity(isBusy ? 0 : 1)
                if isBusy {
                    ProgressView().controlSize(.mini)
                }
            }
            .font(.caption.weight(.medium))
            .fixedSize()
        }
        .buttonStyle(.bordered)
        .tint(.primary)
        .buttonBorderShape(.capsule)
        .controlSize(.small)
        .disabled(inFlight != nil)
    }
}

/// Compact step indicator (`1/3` or `2/4`) with quiet pill segments for active headless-move phases.
private struct HeadlessMoveStepIndicator: View {
    let progress: HeadlessMoveStepProgress

    var body: some View {
        HStack(spacing: 4) {
            HStack(spacing: 2) {
                ForEach(1...max(1, progress.total), id: \.self) { step in
                    Capsule()
                        .fill(step <= progress.current ? AnyShapeStyle(.secondary) : AnyShapeStyle(.quaternary))
                        .frame(width: 10, height: 3)
                }
            }
            Text(progress.label)
                .font(.caption2.monospacedDigit())
                .foregroundStyle(.tertiary)
        }
        .fixedSize()
        .accessibilityHidden(true)
    }
}

/// Quiet line at the top of the new headless session's timeline opening the original terminal session.
struct HeadlessMovedFromLine: View {
    let onOpenOld: () -> Void

    var body: some View {
        Button(action: onOpenOld) {
            HStack(spacing: 6) {
                Image(systemName: "terminal")
                    .font(.caption2)
                    .foregroundStyle(.tertiary)
                    .accessibilityHidden(true)
                Text("从终端切过来")
                    .font(.footnote)
                    .foregroundStyle(.secondary)
                Image(systemName: "chevron.right")
                    .font(.caption2.weight(.semibold))
                    .foregroundStyle(.tertiary)
                    .accessibilityHidden(true)
            }
            .frame(minHeight: 36)
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .accessibilityLabel("从终端切过来，打开原终端会话")
    }
}

/// Owner confirmation sheet for `MoveToHeadless` (docs/protocol.md §5.11).
struct HeadlessMoveConfirmSheet: View {
    let offerMethod: HeadlessMoveMethod
    let busy: Bool
    let onSubmit: (_ interrupt: Bool) async -> String?

    @Environment(\.dismiss) private var dismiss
    @State private var submitting: HeadlessMoveConfirmButton?

    private var spec: HeadlessMoveConfirmSpec {
        HeadlessMoveConfirmSpec.build(offerMethod: offerMethod, busy: busy)
    }

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 14) {
                    Text(spec.lead)
                        .font(.body)
                        .foregroundStyle(.primary)
                        .fixedSize(horizontal: false, vertical: true)

                    VStack(alignment: .leading, spacing: 6) {
                        Text(spec.steps)
                            .font(.subheadline.weight(.medium))
                            .foregroundStyle(.primary)
                            .fixedSize(horizontal: false, vertical: true)
                        if let smallPrint = spec.smallPrint {
                            Text(smallPrint)
                                .font(.footnote)
                                .foregroundStyle(.secondary)
                                .fixedSize(horizontal: false, vertical: true)
                        }
                    }
                    .padding(12)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(
                        Color(uiColor: .secondarySystemGroupedBackground),
                        in: .rect(cornerRadius: 12, style: .continuous)
                    )

                    Text(spec.commonNote)
                        .font(.footnote)
                        .foregroundStyle(.secondary)
                        .fixedSize(horizontal: false, vertical: true)

                    VStack(spacing: 10) {
                        ForEach(spec.buttons, id: \.self) { button in
                            confirmButton(button)
                        }
                    }
                    .padding(.top, 6)
                }
                .padding(.horizontal, 20)
                .padding(.vertical, 16)
            }
            .navigationTitle(spec.title)
            .navigationBarTitleDisplayMode(.inline)
        }
        .presentationDetents([.medium, .large])
        .presentationDragIndicator(.visible)
        .interactiveDismissDisabled(submitting != nil)
    }

    @ViewBuilder
    private func confirmButton(_ button: HeadlessMoveConfirmButton) -> some View {
        let isBusy = submitting == button
        if button == .cancel {
            Button(role: .cancel) {
                dismiss()
            } label: {
                Text(button.label)
                    .font(.body)
                    .foregroundStyle(.secondary)
                    .frame(maxWidth: .infinity, minHeight: 44)
                    .contentShape(.rect)
            }
            .buttonStyle(.plain)
            .disabled(submitting != nil)
        } else if button.isPrimary {
            Button {
                submit(button)
            } label: {
                ZStack {
                    Text(button.label)
                        .font(.body.weight(.medium))
                        .opacity(isBusy ? 0 : 1)
                    if isBusy {
                        ProgressView()
                            .controlSize(.small)
                            .tint(Color(uiColor: .systemBackground))
                    }
                }
                .foregroundStyle(Color(uiColor: .systemBackground))
                .frame(maxWidth: .infinity, minHeight: 44)
            }
            .buttonStyle(.borderedProminent)
            .tint(.ink)
            .buttonBorderShape(.roundedRectangle(radius: 14))
            .disabled(submitting != nil)
        } else {
            Button {
                submit(button)
            } label: {
                ZStack {
                    Text(button.label)
                        .font(.body.weight(.medium))
                        .opacity(isBusy ? 0 : 1)
                    if isBusy {
                        ProgressView().controlSize(.small)
                    }
                }
                .frame(maxWidth: .infinity, minHeight: 44)
            }
            .buttonStyle(.bordered)
            .tint(.primary)
            .buttonBorderShape(.roundedRectangle(radius: 14))
            .disabled(submitting != nil)
        }
    }

    private func submit(_ button: HeadlessMoveConfirmButton) {
        guard submitting == nil else { return }
        submitting = button
        Task {
            _ = await onSubmit(button.sendsInterrupt)
            submitting = nil
            dismiss()
        }
    }
}
