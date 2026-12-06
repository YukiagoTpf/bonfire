import SwiftUI
import UIKit

/// Status line under a local outgoing bubble (docs/protocol.md §8.1):
/// - `.sending`: reserved-height slot, invisible for 0.6 s then muted 「发送中」
/// - `.confirmed`: no line (swaps out when transcript item arrives)
/// - `.unsure`: warning 「可能没发出去」 + 「重发」「看终端」
/// - `.plainUnknown`: warning 「可能已经发出去了，先看看对话里有没有」 + 「看终端」
struct OutgoingStatusLine: View {
    let phase: OutgoingPhase
    let canOpenTerminal: Bool
    let onRetry: () -> Void
    let onOpenTerminal: () -> Void

    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        switch phase {
        case .sending(let showLabel):
            Text("发送中")
                .font(.caption)
                .foregroundStyle(.secondary)
                .opacity(showLabel ? 1 : 0)
                .accessibilityHidden(!showLabel)
                .animation(reduceMotion ? nil : .smooth(duration: 0.2), value: showLabel)
        case .confirmed:
            EmptyView()
        case .unsure(let retrying):
            warningRow(
                text: "可能没发出去",
                canRetry: true,
                retrying: retrying
            )
        case .plainUnknown:
            warningRow(
                text: "可能已经发出去了，先看看对话里有没有",
                canRetry: false,
                retrying: false
            )
        }
    }

    @ViewBuilder
    private func warningRow(text: String, canRetry: Bool, retrying: Bool) -> some View {
        let hasButtons = canRetry || canOpenTerminal
        if hasButtons {
            ViewThatFits(in: .horizontal) {
                HStack(alignment: .center, spacing: 8) {
                    warningLabel(text, singleLine: true)
                    actionButtons(canRetry: canRetry, retrying: retrying)
                }
                VStack(alignment: .trailing, spacing: 6) {
                    warningLabel(text, singleLine: false)
                        .multilineTextAlignment(.trailing)
                    actionButtons(canRetry: canRetry, retrying: retrying)
                }
            }
            .padding(.top, 2)
        } else {
            warningLabel(text, singleLine: false)
                .multilineTextAlignment(.trailing)
                .padding(.top, 2)
        }
    }

    private func warningLabel(_ text: String, singleLine: Bool) -> some View {
        HStack(alignment: .center, spacing: 4) {
            Image(systemName: "exclamationmark.triangle.fill")
                .foregroundStyle(Color.warning)
                .accessibilityHidden(true)
            Text(text)
                .foregroundStyle(Color.warning)
                .lineLimit(singleLine ? 1 : nil)
                .fixedSize(horizontal: singleLine, vertical: !singleLine)
        }
        .font(.caption)
        .accessibilityElement(children: .combine)
        .accessibilityLabel("提醒：\(text)")
    }

    @ViewBuilder
    private func actionButtons(canRetry: Bool, retrying: Bool) -> some View {
        HStack(alignment: .center, spacing: 8) {
            if canRetry {
                Button(action: onRetry) {
                    Text("重发")
                        .lineLimit(1)
                        .fixedSize()
                        .opacity(retrying ? 0 : 1)
                        .overlay { if retrying { ProgressView().controlSize(.small) } }
                }
                .buttonStyle(.bordered)
                .buttonBorderShape(.capsule)
                .controlSize(.small)
                .tint(.primary)
                .disabled(retrying)
                .accessibilityLabel("重发")
            }
            if canOpenTerminal {
                Button(action: onOpenTerminal) {
                    Text("看终端")
                        .lineLimit(1)
                        .fixedSize()
                }
                .buttonStyle(.bordered)
                .buttonBorderShape(.capsule)
                .controlSize(.small)
                .tint(.primary)
                .accessibilityLabel("看终端")
            }
        }
    }
}

/// Local outgoing user bubble styled to match `ChatBubbleRow(side: .me)` in Layout H.
struct OutgoingChatBubbleRow: View {
    let message: OutgoingMessage
    let canOpenTerminal: Bool
    let onRetry: () -> Void
    let onOpenTerminal: () -> Void

    private let shape = UnevenRoundedRectangle(
        topLeadingRadius: 18,
        bottomLeadingRadius: 18,
        bottomTrailingRadius: 6,
        topTrailingRadius: 18,
        style: .continuous
    )

    var body: some View {
        let trimmed = message.text.trimmed
        HStack(alignment: .top, spacing: 8) {
            Spacer(minLength: 56)
            VStack(alignment: .trailing, spacing: 4) {
                if !message.attachments.isEmpty {
                    AttachmentList(attachments: message.attachments)
                }
                if !trimmed.isEmpty {
                    Text(trimmed)
                        .textSelection(.enabled)
                        .padding(.horizontal, 14)
                        .padding(.vertical, 10)
                        .background(Color.bubbleOut, in: shape)
                        .contentShape(.contextMenuPreview, shape)
                        .contextMenu {
                            Button("复制", systemImage: "doc.on.doc") {
                                UIPasteboard.general.string = message.text
                            }
                        }
                }
                OutgoingStatusLine(
                    phase: message.phase,
                    canOpenTerminal: canOpenTerminal,
                    onRetry: onRetry,
                    onOpenTerminal: onOpenTerminal
                )
            }
        }
    }
}

/// Local outgoing user bubble styled to match `Bubble` in `TurnView` sessions.
struct OutgoingTurnBubbleRow: View {
    let message: OutgoingMessage
    let canOpenTerminal: Bool
    let onRetry: () -> Void
    let onOpenTerminal: () -> Void

    var body: some View {
        VStack(alignment: .trailing, spacing: 4) {
            let bubble = Bubble(text: message.text, attachments: message.attachments)
            if !message.text.isEmpty {
                bubble.contextMenu {
                    Button("复制", systemImage: "doc.on.doc") {
                        UIPasteboard.general.string = message.text
                    }
                }
            } else {
                bubble
            }
            OutgoingStatusLine(
                phase: message.phase,
                canOpenTerminal: canOpenTerminal,
                onRetry: onRetry,
                onOpenTerminal: onOpenTerminal
            )
            .padding(.leading, 48)
        }
        .frame(maxWidth: .infinity, alignment: .trailing)
    }
}
