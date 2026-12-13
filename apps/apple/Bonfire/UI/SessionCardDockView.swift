import SwiftUI

/// Unified card zone pinned above the session composer (docs/design-system.md 6, 7.2):
/// - Hugs its current card's content height; caps at half the viewport (`maxHeight`) with
///   internal vertical scroll and bottom fade ONLY when the card actually overflows (V1, V3).
/// - Displays one card at a time with a `1 / N` pager when multiple cards wait; pager locks
///   while an answer is in flight and per-card failures survive paging (R9).
/// - Backed by reference-type `SessionCardDockController` so 0.9 s receipt-hold and 5 s
///   stale-confirm timers always read the latest hub items at fire time (R1, R2).
/// - Light buttons only, consistent left/right order, two-step destructive confirm.
struct SessionCardDockView: View {
    let hubs: Hubs
    let hub: Hub
    let session: SessionSummary?
    let rawItems: [SessionDockItem]
    let maxHeight: CGFloat
    let canOpenTerminal: Bool
    let worktreeBusy: Bonfire_V1_WorktreeAction?
    let worktreeError: String?
    let controller: SessionCardDockController
    var openWorkerKey: String? = nil
    var taskMode: Bool = false
    let onOpenWorker: (String) -> Void
    var onInspectCommandError: ((CommandErrorCardModel) -> Void)? = nil
    let onOpenTerminal: () -> Void
    let onKeepWorktree: () -> Void
    let onDeleteWorktree: () -> Void
    let onDismissWorktreeError: () -> Void

    @State private var escalationBusy = false
    @State private var escalationError: String?
    @State private var errorRetryBusy: String?
    @State private var errorRetryFailure: [String: String] = [:]
    @State private var contentHeights: [String: CGFloat] = [:]
    @State private var scrolledToBottom = false
    @Environment(\.blobSource) private var pageBlobSource

    private var dockState: SessionCardDockState { controller.state }

    var body: some View {
        let partitioned = WorkerDockPartition.partition(items: rawItems, openWorkerKey: openWorkerKey)
        let effectiveRaw = partitioned.items
        let displayItems = dockState.visibleItems(from: effectiveRaw)
        let activeIdx = dockState.activeIndex(in: displayItems)
        let activeItem = displayItems.indices.contains(activeIdx) ? displayItems[activeIdx] : nil
        let showDock = dockState.receipt != nil || activeItem != nil || partitioned.link != nil

        Group {
            if showDock {
                VStack(alignment: .leading, spacing: Space.md) {
                    if let link = partitioned.link {
                        OpenWorkerCardLinkRow(link: link) {
                            onOpenWorker(link.workerKey)
                        }
                    }

                    if let receipt = dockState.receipt {
                        receiptRow(receipt)
                    }

                    if let item = activeItem {
                        let chromeOverhead: CGFloat = displayItems.count > 1 ? 80 : 44
                        let maxScrollHeight = max(180, floor(maxHeight - chromeOverhead))
                        let measuredHeight = contentHeights[item.key]
                        let overflows = (measuredHeight ?? 0) > maxScrollHeight + 1

                        VStack(alignment: .leading, spacing: Space.md) {
                            if displayItems.count > 1 {
                                pagerBar(
                                    index: activeIdx,
                                    total: displayItems.count,
                                    items: displayItems,
                                    locked: dockState.isSendingAny || escalationBusy || errorRetryBusy != nil
                                )
                            }
                            // Always keep a single ScrollView identity around the card (N1):
                            // switching branches on `overflows` would destroy TextField focus and local @State.
                            ScrollView(.vertical) {
                                measuredCardContent(for: item)
                            }
                            .defaultScrollAnchor(.top)
                            .scrollIndicators(.hidden)
                            .scrollBounceBehavior(.basedOnSize)
                            .scrollDisabled(!overflows)
                            .onScrollGeometryChange(for: Bool.self) { g in
                                g.contentOffset.y + g.containerSize.height >= g.contentSize.height - 8
                            } action: { _, atEnd in
                                scrolledToBottom = atEnd
                            }
                            .frame(height: measuredHeight.map { min($0, maxScrollHeight) } ?? maxScrollHeight)
                            .overlay(alignment: .bottom) {
                                if overflows && !scrolledToBottom {
                                    LinearGradient(
                                        colors: [Color.raised.opacity(0), Color.raised],
                                        startPoint: .top,
                                        endPoint: .bottom
                                    )
                                    .frame(height: 28)
                                    .allowsHitTesting(false)
                                }
                            }
                        }
                        .padding(Space.lg)
                        .bonfireCard(cornerRadius: Radius.card, raised: true)
                        .bonfireTray()
                        .accessibilityElement(children: .contain)
                        .accessibilityIdentifier("session.cardDock")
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
        .onChange(of: effectiveRaw, initial: true) { _, next in
            controller.updateRawItems(next, agent: session?.agent ?? "")
        }
        .onChange(of: activeItem?.key) { _, _ in
            scrolledToBottom = false
        }
        .onAppear {
            controller.onAnnounce = { AccessibilityNotification.Announcement($0).post() }
            controller.updateRawItems(effectiveRaw, agent: session?.agent ?? "")
        }
        .onDisappear {
            controller.cancelTasks()
        }
    }

    private func measuredCardContent(for item: SessionDockItem) -> some View {
        cardContent(for: item)
            .frame(maxWidth: .infinity, alignment: .topLeading)
            .fixedSize(horizontal: false, vertical: true)
            .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { h in
                let prev = contentHeights[item.key] ?? 0
                if h > 0, abs(prev - h) > 0.5 {
                    contentHeights[item.key] = h
                }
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
                .symbolEffect(.bounce, value: controller.receiptPulse)
            Text(receipt.text)
                .font(.dsSmMedium)
                .foregroundStyle(Color.textPrimary)
                .lineLimit(2)
            Spacer(minLength: Space.sm)
            Text(TaskTimeFormat.receiptClock(receipt.at))
                .font(.rowMeta)
                .foregroundStyle(Color.textTertiary)
                .fixedSize()
        }
        .padding(.horizontal, Space.lg)
        .padding(.vertical, Space.md)
        .bonfireCard(cornerRadius: Radius.card)
        .accessibilityElement(children: .combine)
        .accessibilityLabel(receipt.text)
    }

    private func pagerBar(index: Int, total: Int, items: [SessionDockItem], locked: Bool) -> some View {
        HStack(spacing: Space.md) {
            Text("待处理 \(index + 1) / \(total)")
                .font(.rowMeta)
                .foregroundStyle(Color.textSecondary)
                .contentTransition(.numericText(value: Double(index + 1)))
            Spacer(minLength: 0)
            HStack(spacing: Space.xs) {
                Button("上一件", systemImage: "chevron.left") {
                    Motion.animate(Motion.sheet) {
                        controller.state.step(-1, in: items)
                    }
                }
                .labelStyle(.iconOnly)
                .font(.dsSmMedium)
                .foregroundStyle((locked || index <= 0) ? Color.textDisabled : Color.textSecondary)
                .frame(width: 44, height: 32)
                .contentShape(.rect)
                .buttonStyle(.plain)
                .disabled(locked || index <= 0)

                Button("下一件", systemImage: "chevron.right") {
                    Motion.animate(Motion.sheet) {
                        controller.state.step(1, in: items)
                    }
                }
                .labelStyle(.iconOnly)
                .font(.dsSmMedium)
                .foregroundStyle((locked || index >= total - 1) ? Color.textDisabled : Color.textSecondary)
                .frame(width: 44, height: 32)
                .contentShape(.rect)
                .buttonStyle(.plain)
                .disabled(locked || index >= total - 1)
            }
        }
    }

    @ViewBuilder
    private func cardContent(for item: SessionDockItem) -> some View {
        switch item {
        case .commandError(let card):
            CommandErrorCardView(
                card: card,
                busy: errorRetryBusy == card.key,
                error: errorRetryFailure[card.key],
                onDismissError: { errorRetryFailure.removeValue(forKey: card.key) },
                onInspect: {
                    if card.fromWorker {
                        onOpenWorker(card.sourceSessionId)
                    } else {
                        onInspectCommandError?(card)
                    }
                },
                onRetry: card.retryTargetSessionId != nil && card.retryLabel != nil ? {
                    retryCommandError(item: item, card: card)
                } : nil
            )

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
        let headlineOverride: String? = taskMode
            ? TaskWorkerHeadline.title(for: ix, workerTitle: workerHeader?.title)
            : nil
        let leadingAction: (label: String, action: () -> Void)? = {
            guard taskMode, let wh = workerHeader else { return nil }
            return ("看对话", { onOpenWorker(wh.key) })
        }()

        VStack(alignment: .leading, spacing: Space.md) {
            if !taskMode, let wh = workerHeader {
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
                dialogDraft: dialogDraftBinding(for: trackId, interaction: ix),
                externalFailure: failureBinding(for: trackId),
                onBusyChange: { controller.setSending(trackId, $0) },
                embeddedInDock: true,
                headlineOverride: headlineOverride,
                leadingAction: leadingAction
            ) { resolution in
                let failure = await answerCardResult(hubs, hub: hub.id, interaction: ix.id, resolution)
                if failure == nil {
                    let receipt = SessionCardDockState.receiptText(for: ix, resolution: resolution)
                    controller.startReceiptHold(for: item, receiptText: receipt)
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
            get: { controller.state.escalationDrafts[trackId] ?? "" },
            set: { controller.state.escalationDrafts[trackId] = $0 }
        )

        VStack(alignment: .leading, spacing: Space.lg) {
            HStack(spacing: Space.md) {
                HStateMark(kind: .asks, size: 10, slot: true)
                Text(askerTitle.map { "来自 \($0) 的求助" } ?? "待处理")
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

    private func retryCommandError(item: SessionDockItem, card: CommandErrorCardModel) {
        guard let targetSessionId = card.retryTargetSessionId, errorRetryBusy == nil else { return }
        let prompt = CommandErrorRules.retryCommandPrompt(for: card)
        let receipt = card.retryReceipt ?? "已重试：\(card.command)"
        errorRetryBusy = card.key
        errorRetryFailure.removeValue(forKey: card.key)
        controller.setSending(item.answerTrackingId, true)

        #if DEBUG
        if hub.demo {
            errorRetryBusy = nil
            controller.setSending(item.answerTrackingId, false)
            controller.startReceiptHold(for: item, receiptText: receipt)
            return
        }
        #endif

        let msgId = UUID().uuidString
        Task {
            let err = await hubs.sendMessage(hub.id, key: targetSessionId, text: prompt, msgID: msgId)
            errorRetryBusy = nil
            controller.setSending(item.answerTrackingId, false)
            if let err {
                errorRetryFailure[card.key] = "没重试成：\(err)"
            } else {
                controller.startReceiptHold(for: item, receiptText: receipt)
            }
        }
    }

    private func submitEscalationReply(item: SessionDockItem, text: String) {
        guard let sessionKey = session?.ref.key, !escalationBusy else { return }
        let trimmed = text.trimmed
        guard !trimmed.isEmpty else { return }
        escalationBusy = true
        escalationError = nil
        controller.setSending(item.answerTrackingId, true)
        let msgId = UUID().uuidString
        Task {
            let err = await hubs.sendMessage(hub.id, key: sessionKey, text: trimmed, msgID: msgId)
            escalationBusy = false
            controller.setSending(item.answerTrackingId, false)
            if let err {
                escalationError = err
            } else {
                controller.startReceiptHold(for: item, receiptText: "已回复：\(trimmed)")
            }
        }
    }

    // MARK: - Per-card draft & failure bindings

    private func permissionDraftBinding(for id: String) -> Binding<PermissionCardDraft> {
        Binding(
            get: { controller.state.permissionDrafts[id] ?? PermissionCardDraft() },
            set: { controller.state.permissionDrafts[id] = $0 }
        )
    }

    private func questionDraftBinding(for id: String, interaction ix: Interaction) -> Binding<QuestionFormState>? {
        guard case .question(let q)? = ix.content else { return nil }
        return Binding(
            get: { controller.state.questionDrafts[id] ?? QuestionFormState(questions: q.questions) },
            set: { controller.state.questionDrafts[id] = $0 }
        )
    }

    private func planDraftBinding(for id: String) -> Binding<String> {
        Binding(
            get: { controller.state.planDrafts[id] ?? "" },
            set: { controller.state.planDrafts[id] = $0 }
        )
    }

    /// Never binds secret password dialogs into shared dock drafts (ui-guidelines 6.5, R8).
    private func dialogDraftBinding(for id: String, interaction ix: Interaction) -> Binding<String>? {
        if case .dialog(let d)? = ix.content, d.secret { return nil }
        return Binding(
            get: { controller.state.dialogDrafts[id] ?? "" },
            set: { controller.state.setDialogDraft($0, for: id, secret: false) }
        )
    }

    private func failureBinding(for id: String) -> Binding<CardAnswerFailure?> {
        Binding(
            get: { controller.state.cardFailures[id] },
            set: { controller.setFailure($0, for: id) }
        )
    }
}
