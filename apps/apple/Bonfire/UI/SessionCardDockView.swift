import SwiftUI

/// Unified card zone pinned above the session composer (docs/design-system.md 6, 7.2):
/// - Capped at half the viewport height (`maxHeight`) with internal vertical scroll.
/// - Displays one card at a time with a `1 / N` pager when multiple cards wait.
/// - Keyed by interaction/item key so cards never shift under the user when another arrives.
/// - Light buttons only, consistent left/right order, two-step destructive confirm.
/// - Failed answers stay open with the error; successful answers hold a one-line receipt (~0.9 s)
///   and advance to the next card without popping the on-screen keyboard.
struct SessionCardDockView: View {
    let hubs: Hubs
    let hub: Hub
    let session: SessionSummary?
    let rawItems: [SessionDockItem]
    let maxHeight: CGFloat
    let canOpenTerminal: Bool
    let worktreeBusy: Bonfire_V1_WorktreeAction?
    let worktreeError: String?
    @Binding var dockState: SessionCardDockState
    let onOpenWorker: (String) -> Void
    let onOpenTerminal: () -> Void
    let onKeepWorktree: () -> Void
    let onDeleteWorktree: () -> Void
    let onDismissWorktreeError: () -> Void

    @State private var receiptTask: Task<Void, Never>?
    @State private var staleCheckTask: Task<Void, Never>?
    @State private var escalationBusy = false
    @State private var escalationError: String?
    @State private var receiptPulse = 0
    @State private var contentHeights: [String: CGFloat] = [:]
    @Environment(\.blobSource) private var pageBlobSource

    var body: some View {
        let displayItems = dockState.visibleItems(from: rawItems)
        let activeIdx = dockState.activeIndex(in: displayItems)
        let activeItem = displayItems.indices.contains(activeIdx) ? displayItems[activeIdx] : nil
        let showDock = dockState.receipt != nil || activeItem != nil

        Group {
            if showDock {
                VStack(alignment: .leading, spacing: Space.md) {
                    if let receipt = dockState.receipt {
                        receiptRow(receipt)
                    }

                    if let item = activeItem {
                        let maxScrollHeight = max(240, maxHeight - (displayItems.count > 1 ? 64 : 32))
                        let measuredHeight = contentHeights[item.key].map { min($0, maxScrollHeight) }
                        VStack(alignment: .leading, spacing: Space.md) {
                            if displayItems.count > 1 {
                                pagerBar(index: activeIdx, total: displayItems.count, items: displayItems)
                            }
                            ScrollView(.vertical) {
                                cardContent(for: item)
                                    .frame(maxWidth: .infinity, alignment: .leading)
                                    .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { h in
                                        let prev = contentHeights[item.key] ?? 0
                                        if h > 0, abs(prev - h) > 0.5 { contentHeights[item.key] = h }
                                    }
                            }
                            .scrollIndicators(.hidden)
                            .scrollBounceBehavior(.basedOnSize)
                            .frame(height: measuredHeight)
                            .frame(maxHeight: maxScrollHeight)
                        }
                        .padding(Space.lg)
                        .bonfireCard(cornerRadius: Radius.card, raised: true)
                        .bonfireTray()
                        .id(item.key)
                        .motionTransition(cardTransition)
                    }
                }
                .padding(.horizontal, Space.lg)
                .frame(maxWidth: readableWidth)
                .frame(maxWidth: .infinity)
            }
        }
        .motion(Motion.sheet, value: dockState.activeKey)
        .motion(Motion.bouncy, value: dockState.receipt != nil)
        .onChange(of: rawItems.map(\.key), initial: true) { _, _ in
            reconcileNow()
        }
        .onChange(of: dockState.answeredIds.count) { _, count in
            scheduleStaleCheckIfNeeded(hasAnswered: count > 0)
        }
        .onDisappear {
            receiptTask?.cancel()
            staleCheckTask?.cancel()
        }
    }

    private var cardTransition: AnyTransition {
        switch dockState.pageDirection {
        case .next:
            .asymmetric(
                insertion: .move(edge: .trailing).combined(with: .opacity),
                removal: .move(edge: .leading).combined(with: .opacity)
            )
        case .prev:
            .asymmetric(
                insertion: .move(edge: .leading).combined(with: .opacity),
                removal: .move(edge: .trailing).combined(with: .opacity)
            )
        case .none:
            .move(edge: .bottom).combined(with: .opacity)
        }
    }

    private func receiptRow(_ receipt: SessionCardDockState.Receipt) -> some View {
        HStack(spacing: Space.md) {
            HStateMark(kind: .ended, size: 11, slot: true)
                .symbolEffect(.bounce, value: receiptPulse)
            Text(receipt.text)
                .font(.dsSmMedium)
                .foregroundStyle(Color.textPrimary)
                .lineLimit(2)
            Spacer(minLength: 0)
        }
        .padding(.horizontal, Space.lg)
        .padding(.vertical, Space.md)
        .bonfireCard(cornerRadius: Radius.card)
        .accessibilityElement(children: .combine)
        .accessibilityLabel(receipt.text)
    }

    private func pagerBar(index: Int, total: Int, items: [SessionDockItem]) -> some View {
        HStack(spacing: Space.md) {
            Text("待处理 \(index + 1) / \(total)")
                .font(.rowMeta)
                .foregroundStyle(Color.textSecondary)
                .contentTransition(.numericText(value: Double(index + 1)))
            Spacer(minLength: 0)
            HStack(spacing: Space.xs) {
                Button("上一件", systemImage: "chevron.left") {
                    Motion.animate(Motion.sheet) {
                        dockState.step(-1, in: items)
                    }
                }
                .labelStyle(.iconOnly)
                .font(.dsSmMedium)
                .foregroundStyle(index <= 0 ? Color.textDisabled : Color.textSecondary)
                .frame(width: 44, height: 32)
                .contentShape(.rect)
                .buttonStyle(.plain)
                .disabled(index <= 0)

                Button("下一件", systemImage: "chevron.right") {
                    Motion.animate(Motion.sheet) {
                        dockState.step(1, in: items)
                    }
                }
                .labelStyle(.iconOnly)
                .font(.dsSmMedium)
                .foregroundStyle(index >= total - 1 ? Color.textDisabled : Color.textSecondary)
                .frame(width: 44, height: 32)
                .contentShape(.rect)
                .buttonStyle(.plain)
                .disabled(index >= total - 1)
            }
        }
    }

    @ViewBuilder
    private func cardContent(for item: SessionDockItem) -> some View {
        switch item {
        case .own(let ix):
            interactionCardView(item: item, ix: ix, agent: session?.agent ?? "", workerHeader: nil)

        case .worker(let worker, let ix):
            let workerTitle = HubSession(hubId: hub.id, session: worker).goal
            interactionCardView(
                item: item,
                ix: ix,
                agent: worker.agent,
                workerHeader: (title: workerTitle, key: worker.ref.key)
            )

        case .escalationMessage(_, let text, let askerTitle, let filesKey, let attachments):
            escalationMessageCard(
                item: item,
                text: text,
                askerTitle: askerTitle,
                filesKey: filesKey,
                attachments: attachments
            )

        case .worktree(_, let worktree):
            WorktreeCardView(
                worktree: worktree,
                busy: worktreeBusy,
                error: worktreeError,
                onKeep: onKeepWorktree,
                onDelete: onDeleteWorktree,
                onDismissError: onDismissWorktreeError,
                embeddedInDock: true
            )
        }
    }

    @ViewBuilder
    private func interactionCardView(
        item: SessionDockItem,
        ix: Interaction,
        agent: String,
        workerHeader: (title: String, key: String)?
    ) -> some View {
        let trackId = item.answerTrackingId
        VStack(alignment: .leading, spacing: Space.md) {
            if let wh = workerHeader {
                HStack(spacing: Space.sm) {
                    Text("来自 Worker · \(wh.title)")
                        .font(.dsXsMedium)
                        .foregroundStyle(Color.textSecondary)
                        .lineLimit(1)
                    Spacer(minLength: Space.sm)
                    Button("去 Worker 里看") {
                        onOpenWorker(wh.key)
                    }
                    .font(.dsXsMedium)
                    .foregroundStyle(Color.textSecondary)
                    .buttonStyle(.plain)
                }
            }

            InteractionPanel(
                ix: ix,
                agent: agent,
                onOpenTerminal: canOpenTerminal ? onOpenTerminal : nil,
                slowConfirmNote: dockState.isSlowConfirm(item),
                permissionDraft: permissionDraftBinding(for: trackId),
                questionDraft: questionDraftBinding(for: trackId, interaction: ix),
                planDraft: planDraftBinding(for: trackId),
                dialogDraft: dialogDraftBinding(for: trackId),
                embeddedInDock: true
            ) { resolution in
                let failure = await answerCardResult(hubs, hub: hub.id, interaction: ix.id, resolution)
                if failure == nil {
                    let receipt = SessionCardDockState.receiptText(for: ix, resolution: resolution)
                    startReceiptHold(for: item, receiptText: receipt)
                }
                // Failed answers return non-nil failure: InteractionPanel stays open with error & retry.
                return failure
            }
            .id(ix.id)
        }
    }

    @ViewBuilder
    private func escalationMessageCard(
        item: SessionDockItem,
        text: String,
        askerTitle: String?,
        filesKey: String?,
        attachments: [Attachment]
    ) -> some View {
        let trackId = item.answerTrackingId
        let draftBinding = Binding<String>(
            get: { dockState.escalationDrafts[trackId] ?? "" },
            set: { dockState.escalationDrafts[trackId] = $0 }
        )

        VStack(alignment: .leading, spacing: Space.lg) {
            HStack(spacing: Space.md) {
                HStateMark(kind: .asks, size: 10, slot: true)
                Text(askerTitle.map { "来自 \($0) 的求助" } ?? "需要你决定")
                    .font(.dsBaseMedium)
                    .foregroundStyle(Color.textPrimary)
                Spacer(minLength: 0)
            }

            if dockState.isSlowConfirm(item) {
                NoticeLine(kind: .info, text: "还在等电脑确认")
                    .font(.dsXs)
            }

            Text(text)
                .font(.dsBase)
                .foregroundStyle(Color.textPrimary)
                .fixedSize(horizontal: false, vertical: true)
                .textSelection(.enabled)

            if !attachments.isEmpty, let pageBlobSource, let filesKey {
                EscalationFiles(files: attachments)
                    .environment(\.blobSource, BlobSource(link: pageBlobSource.link, session: filesKey))
            }

            if let escalationError {
                NoticeLine(
                    kind: .error,
                    text: escalationError,
                    action: NoticeAction(label: "关掉提示", symbol: "xmark") { self.escalationError = nil }
                )
                .font(.dsSm)
            }

            HStack(spacing: Space.md) {
                TextField("回复你的决定…", text: draftBinding, axis: .vertical)
                    .font(.dsBase)
                    .lineLimit(1...4)
                    .padding(.horizontal, Space.lg)
                    .padding(.vertical, Space.md)
                    .bonfireSunken(cornerRadius: Radius.control)

                Button {
                    submitEscalationReply(item: item, text: draftBinding.wrappedValue)
                } label: {
                    Text("发送")
                        .opacity(escalationBusy ? 0 : 1)
                        .overlay { if escalationBusy { ProgressView().controlSize(.small) } }
                }
                .answerStyle(primary: false)
                .disabled(escalationBusy || draftBinding.wrappedValue.trimmed.isEmpty)
            }
        }
    }

    private func submitEscalationReply(item: SessionDockItem, text: String) {
        guard let sessionKey = session?.ref.key, !escalationBusy else { return }
        let trimmed = text.trimmed
        guard !trimmed.isEmpty else { return }
        escalationBusy = true
        escalationError = nil
        let msgId = UUID().uuidString
        Task {
            let err = await hubs.sendMessage(hub.id, key: sessionKey, text: trimmed, msgID: msgId)
            escalationBusy = false
            if let err {
                escalationError = err
            } else {
                startReceiptHold(for: item, receiptText: "已回复：\(trimmed)")
            }
        }
    }

    private func startReceiptHold(for item: SessionDockItem, receiptText: String) {
        receiptTask?.cancel()
        Motion.animate(Motion.bouncy) {
            dockState.markAnswered(item: item, receiptText: receiptText, rawItems: rawItems)
            receiptPulse += 1
        }
        AccessibilityNotification.Announcement(receiptText).post()

        let holdMs = Int((SessionCardDockState.receiptHoldSeconds * 1000).rounded())
        receiptTask = Task { @MainActor in
            try? await Task.sleep(for: .milliseconds(holdMs))
            guard !Task.isCancelled else { return }
            // Settle to the next card without focusing the composer (no keyboard pop on touch).
            Motion.animate(Motion.sheet) {
                dockState.finishReceipt(rawItems: rawItems)
            }
            if let next = dockState.visibleItems(from: rawItems).first(where: { $0.key == dockState.activeKey }),
               let ix = next.interaction
            {
                AccessibilityNotification.Announcement("下一件：\(cardTitle(ix, agent: session?.agent ?? ""))").post()
            }
        }
    }

    private func reconcileNow() {
        if let announcement = dockState.reconcile(rawItems: rawItems) {
            AccessibilityNotification.Announcement(announcement).post()
        }
    }

    private func scheduleStaleCheckIfNeeded(hasAnswered: Bool) {
        staleCheckTask?.cancel()
        staleCheckTask = nil
        guard hasAnswered else { return }
        staleCheckTask = Task { @MainActor in
            while !Task.isCancelled && !dockState.answeredIds.isEmpty {
                try? await Task.sleep(for: .seconds(5))
                guard !Task.isCancelled else { return }
                reconcileNow()
            }
        }
    }

    // MARK: - Per-card draft bindings

    private func permissionDraftBinding(for id: String) -> Binding<PermissionCardDraft> {
        Binding(
            get: { dockState.permissionDrafts[id] ?? PermissionCardDraft() },
            set: { dockState.permissionDrafts[id] = $0 }
        )
    }

    private func questionDraftBinding(for id: String, interaction ix: Interaction) -> Binding<QuestionFormState>? {
        guard case .question(let q)? = ix.content else { return nil }
        return Binding(
            get: { dockState.questionDrafts[id] ?? QuestionFormState(questions: q.questions) },
            set: { dockState.questionDrafts[id] = $0 }
        )
    }

    private func planDraftBinding(for id: String) -> Binding<String> {
        Binding(
            get: { dockState.planDrafts[id] ?? "" },
            set: { dockState.planDrafts[id] = $0 }
        )
    }

    private func dialogDraftBinding(for id: String) -> Binding<String> {
        Binding(
            get: { dockState.dialogDrafts[id] ?? "" },
            set: { dockState.dialogDrafts[id] = $0 }
        )
    }
}
