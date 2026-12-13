import Foundation
import Observation

/// Per-card draft preserved across 1/N paging in the session card dock (docs/design-system.md 7.2).
struct PermissionCardDraft: Equatable {
    var scope: Bonfire_V1_PermissionScope = .once
    var explaining: Bool = false
    var reason: String = ""
    var confirmingDestructive: Bool = false
    var expandedCommand: Bool = false
    var expandedInput: Bool = false
}

/// Pure presentation details for a permission request (docs/ui-guidelines.md 6.4):
/// ensures what one tap allows is always visible (expandable long command + full input when it differs from summary).
struct PermissionDisplayModel: Equatable {
    static let collapsedLineCap = 6
    static let collapsedCharCap = 240

    let subject: String
    let isSubjectLong: Bool
    /// Shown whenever `request.input` carries detail beyond `subject` (e.g. ACP "Run the tests" or headless Edit/Write).
    let extraInput: String?
    let isExtraInputLong: Bool

    static func build(from request: Bonfire_V1_PermissionRequest) -> PermissionDisplayModel {
        let extractedCommand = permissionCommand(request)
        let subject = permissionSubject(request)
        let rawInput = request.input.trimmingCharacters(in: .whitespacesAndNewlines)
        let trimmedSubject = subject.trimmingCharacters(in: .whitespacesAndNewlines)
        let isRedundantJSON = Self.isRedundantCommandJSON(rawInput, extractedCommand: extractedCommand)
        let extra: String? = (!rawInput.isEmpty && rawInput != trimmedSubject && !isRedundantJSON) ? rawInput : nil
        return PermissionDisplayModel(
            subject: subject,
            isSubjectLong: Self.exceedsCap(subject),
            extraInput: extra,
            isExtraInputLong: extra.map(Self.exceedsCap) ?? false
        )
    }

    /// True when `rawInput` is a JSON object whose only non-empty field is the command
    /// already extracted into `subject` (avoids duplicating raw `{"command":...}` below the command block).
    private static func isRedundantCommandJSON(_ rawInput: String, extractedCommand: String?) -> Bool {
        guard extractedCommand != nil,
              let data = rawInput.data(using: .utf8),
              let obj = (try? JSONSerialization.jsonObject(with: data)) as? [String: Any]
        else { return false }
        let commandKeys: Set<String> = ["command", "cmd", "commandline", "command_line", "script", "argv", "args"]
        let nonEmptyOtherKeys = obj.filter { key, value in
            if commandKeys.contains(key.lowercased()) { return false }
            if let s = value as? String { return !s.trimmed.isEmpty }
            if value is NSNull { return false }
            return true
        }
        return nonEmptyOtherKeys.isEmpty
    }

    static func exceedsCap(_ text: String) -> Bool {
        let lineCount = text.components(separatedBy: .newlines).count
        return lineCount > collapsedLineCap || text.count > collapsedCharCap
    }
}

/// One item displayed inside the session card zone dock above the composer.
enum SessionDockItem: Equatable, Identifiable {
    case commandError(CommandErrorCardModel)
    case own(Interaction)
    case worker(worker: SessionSummary, interaction: Interaction)
    case escalationMessage(
        key: String,
        text: String,
        askerTitle: String?,
        filesKey: String?,
        attachments: [Attachment]
    )
    case worktree(sessionKey: String, worktree: Bonfire_V1_SessionWorktree)

    var id: String { key }

    var key: String {
        switch self {
        case .commandError(let card): "err:\(card.key)"
        case .own(let ix): "own:\(ix.id)"
        case .worker(let w, let ix): "worker:\(w.ref.key):\(ix.id)"
        case .escalationMessage(let k, _, _, _, _): "message:\(k)"
        case .worktree(let sk, _): "worktree:\(sk)"
        }
    }

    /// Stable identifier used to keep an answered card hidden until the hub drops it.
    var answerTrackingId: String {
        switch self {
        case .commandError(let card): "err:\(card.key)"
        case .own(let ix): ix.id
        case .worker(_, let ix): ix.id
        case .escalationMessage(let k, _, _, _, _): "message:\(k)"
        case .worktree(let sk, _): "worktree:\(sk)"
        }
    }

    var interaction: Interaction? {
        switch self {
        case .own(let ix), .worker(_, let ix): ix
        default: nil
        }
    }
}

/// Collects every card waiting for the user on a session page (command errors ahead of asks,
/// own interactions, escalated/waiting Worker interactions, unloaded escalation text fallback,
/// and post-session worktree ask; docs/design-system.md 4.3, 6).
enum SessionCardDockBuilder {
    static func items(
        session: SessionSummary?,
        fleet: Fleet,
        hasUserLeaders: Bool,
        commandErrors: [CommandErrorCardModel] = []
    ) -> [SessionDockItem] {
        guard let session else { return [] }
        var out: [SessionDockItem] = commandErrors.map { .commandError($0) }
        var seenInteractionIds: Set<String> = []

        if session.hostStatus != .notRunning {
            let own = ownPendingCards(fleet.pending, sessionKey: session.ref.key)
            for ix in own {
                seenInteractionIds.insert(ix.id)
                out.append(.own(ix))
            }

            // Escalated or direct Worker interactions waiting on the user.
            if session.role == .leader || session.role == .keeper {
                if session.hasEscalation,
                   !session.escalation.interactionID.isEmpty,
                   let escIx = fleet.interactions[session.escalation.interactionID],
                   escIx.state == .pending,
                   !seenInteractionIds.contains(escIx.id)
                {
                    seenInteractionIds.insert(escIx.id)
                    if let worker = fleet.sessions[escIx.session.key], worker.ref.key != session.ref.key {
                        if worker.hostStatus != .paneUnverified {
                            out.append(.worker(worker: worker, interaction: escIx))
                        }
                    } else {
                        out.append(.own(escIx))
                    }
                }

                let directWorkers = fleet.sessions.values
                    .filter {
                        $0.role == .worker
                            && $0.hasParent
                            && $0.parent.key == session.ref.key
                            && $0.hostStatus != .notRunning
                            && $0.hostStatus != .paneUnverified
                    }
                    .sorted { $0.ref.key < $1.ref.key }
                for worker in directWorkers {
                    let wCards = fleet.pending.filter {
                        $0.session.key == worker.ref.key
                            && (!$0.hasHandledBy || $0.handledBy.key.isEmpty)
                    }
                    for ix in wCards where !seenInteractionIds.contains(ix.id) {
                        seenInteractionIds.insert(ix.id)
                        out.append(.worker(worker: worker, interaction: ix))
                    }
                }
            }

            // Guard when an escalated question's Worker interaction is not loaded yet (S7 rev1 #5):
            // never let the escalated prompt disappear.
            let escId = session.hasEscalation ? session.escalation.interactionID : ""
            let escLoaded = !escId.isEmpty && seenInteractionIds.contains(escId)
            let escText = session.hasEscalation ? session.escalation.text.trimmed : ""
            let briefAsk = session.brief.ask.trimmed
            if session.attention == .waitingOnYou && !escLoaded && (!escText.isEmpty || (!briefAsk.isEmpty && out.isEmpty)) {
                let text = escText.isEmpty ? briefAsk : escText
                let msgKey = session.hasEscalation ? "\(session.escalation.atMs):\(text)" : "brief:\(text)"
                let askerTitle: String? = {
                    guard session.hasEscalation, session.escalation.hasFrom,
                          let from = fleet.sessions[session.escalation.from.key]
                    else { return nil }
                    return HubSession(hubId: "", session: from).goal
                }()
                out.append(.escalationMessage(
                    key: msgKey,
                    text: text,
                    askerTitle: askerTitle,
                    filesKey: session.escalationFilesKey,
                    attachments: session.hasEscalation ? session.escalation.attachments : []
                ))
            }
        }

        if WorktreeRules.canShowAskCard(session: session, hasUserLeaders: hasUserLeaders) {
            out.append(.worktree(sessionKey: session.ref.key, worktree: session.worktree))
        }

        return out
    }
}

/// Pure, unit-testable state machine for the session card zone dock above the composer
/// (docs/design-system.md 6, 7.2; incorporating every S7 rev1 & rev2 lesson):
/// - Keyed by interaction/item key (`activeKey`) so cards never jump under the user.
/// - Failed answers leave the card open with live controls and emit no receipt.
/// - Answered cards stay locally hidden until the hub snapshot drops them, or unhide
///   after 30 s with a quiet 「还在等电脑确认」 note.
/// - Receipt holds ~0.9 s then advances to `resumeKey` (e.g. answering card 2 of [A, X, B]
///   lands on B, never jumping back to A); brand-new cards arriving during the hold appear
///   immediately below the receipt.
/// - Preserves per-card drafts across 1/N paging.
struct SessionCardDockState: Equatable {
    enum PageDirection: Equatable {
        case none, next, prev
    }

    struct Receipt: Equatable {
        let text: String
        let answeredKey: String
        let resumeKey: String?
        let knownKeys: Set<String>
        var at: Date = .now
    }

    static let receiptHoldSeconds: TimeInterval = 0.9
    static let staleAnswerTimeout: TimeInterval = 30

    var keys: [String] = []
    var activeKey: String?
    var pageDirection: PageDirection = .none
    var answeredIds: [String: Date] = [:]
    var dismissedErrorKeys: Set<String> = []
    var slowConfirmIds: Set<String> = []
    var receipt: Receipt?

    // Per-card drafts surviving 1/N paging (secret dialogs are never stored here; ui-guidelines 6.5).
    var permissionDrafts: [String: PermissionCardDraft] = [:]
    var questionDrafts: [String: QuestionFormState] = [:]
    var planDrafts: [String: String] = [:]
    var dialogDrafts: [String: String] = [:]
    var escalationDrafts: [String: String] = [:]
    // Per-card failure and in-flight state surviving 1/N paging (R9).
    var cardFailures: [String: CardAnswerFailure] = [:]
    var sendingIds: Set<String> = []

    var isSendingAny: Bool { !sendingIds.isEmpty }

    /// Never persists drafts for secret dialogs (docs/ui-guidelines.md 6.5).
    mutating func setDialogDraft(_ text: String, for trackingId: String, secret: Bool) {
        guard !secret else {
            dialogDrafts.removeValue(forKey: trackingId)
            return
        }
        dialogDrafts[trackingId] = text
    }

    /// Live items remaining after hiding locally answered items or retried command errors.
    func liveItems(from raw: [SessionDockItem]) -> [SessionDockItem] {
        guard !answeredIds.isEmpty || !dismissedErrorKeys.isEmpty else { return raw }
        return raw.filter { item in
            if case .commandError(let card) = item, dismissedErrorKeys.contains(card.key) {
                return false
            }
            return answeredIds[item.answerTrackingId] == nil
        }
    }

    /// Items displayed right now: during a receipt hold, only brand-new arrivals appear below the receipt.
    func visibleItems(from raw: [SessionDockItem]) -> [SessionDockItem] {
        let live = liveItems(from: raw)
        guard let receipt else { return live }
        return live.filter { !receipt.knownKeys.contains($0.key) }
    }

    /// Active index in `displayItems`, always keyed by `activeKey`.
    func activeIndex(in displayItems: [SessionDockItem]) -> Int {
        guard !displayItems.isEmpty else { return 0 }
        if let activeKey, let idx = displayItems.firstIndex(where: { $0.key == activeKey }) {
            return idx
        }
        return 0
    }

    /// Whether a visible card was previously answered and unhidden after `staleAnswerTimeout`.
    func isSlowConfirm(_ item: SessionDockItem) -> Bool {
        slowConfirmIds.contains(item.answerTrackingId)
    }

    /// Reconciles answered sets, stale 30 s unhide timeout, and `activeKey` against a fresh hub snapshot.
    /// Returns a VoiceOver announcement string if the active card disappeared externally.
    @discardableResult
    mutating func reconcile(rawItems: [SessionDockItem], now: Date = .now) -> String? {
        let liveTrackingIds = Set(rawItems.map(\.answerTrackingId))

        // 1. Prune answered, dismissed error, slow-confirm, failure & sending ids once hub drops them.
        if !answeredIds.isEmpty {
            answeredIds = answeredIds.filter { liveTrackingIds.contains($0.key) }
        }
        if !dismissedErrorKeys.isEmpty {
            let liveErrorKeys = Set(rawItems.compactMap { item -> String? in
                if case .commandError(let card) = item { return card.key }
                return nil
            })
            dismissedErrorKeys = dismissedErrorKeys.intersection(liveErrorKeys)
        }
        if !slowConfirmIds.isEmpty {
            slowConfirmIds = slowConfirmIds.intersection(liveTrackingIds)
        }
        if !cardFailures.isEmpty {
            cardFailures = cardFailures.filter { liveTrackingIds.contains($0.key) }
        }
        if !sendingIds.isEmpty {
            sendingIds = sendingIds.intersection(liveTrackingIds)
        }

        // 2. Unhide any answered card still pending past `staleAnswerTimeout` (30 s) with a quiet note.
        let expiredIds = answeredIds.compactMap { id, answeredAt in
            now.timeIntervalSince(answeredAt) >= Self.staleAnswerTimeout ? id : nil
        }
        for id in expiredIds {
            answeredIds.removeValue(forKey: id)
            slowConfirmIds.insert(id)
        }

        // 3. Reconcile `activeKey` against visible items.
        // While holding a receipt quietly (no new arrivals), keep `keys` & `activeKey` intact so
        // `finishReceipt` lands cleanly on `receipt.resumeKey` rather than resetting to index 0.
        let display = visibleItems(from: rawItems)
        let displayKeys = display.map(\.key)
        let holdingQuietly = receipt != nil && displayKeys.isEmpty
        guard !holdingQuietly else { return nil }

        var announcement: String?
        let activeMissing = activeKey != nil && !displayKeys.contains(activeKey!)
        let needsInit = activeKey == nil && !displayKeys.isEmpty

        if activeMissing {
            let oldIdx = activeKey.flatMap { keys.firstIndex(of: $0) } ?? 0
            let fallbackIdx = min(oldIdx, max(0, displayKeys.count - 1))
            let wasLocalAnswer = receipt?.answeredKey == activeKey
            activeKey = displayKeys.indices.contains(fallbackIdx) ? displayKeys[fallbackIdx] : nil
            if !wasLocalAnswer && receipt == nil {
                pageDirection = .next
                announcement = displayKeys.isEmpty ? "当前卡片已处理" : "当前卡片已处理，已切到下一件"
            }
        } else if needsInit {
            activeKey = displayKeys.first
        }

        keys = displayKeys
        return announcement
    }

    /// Moves forward or backward in `displayItems` via the 1/N pager.
    /// Blocked while an answer is in flight so a card's progress/error isn't lost mid-send (R9).
    mutating func step(_ delta: Int, in displayItems: [SessionDockItem]) {
        guard !isSendingAny else { return }
        guard !displayItems.isEmpty else { activeKey = nil; return }
        let current = activeIndex(in: displayItems)
        let next = max(0, min(displayItems.count - 1, current + delta))
        guard next != current else { return }
        activeKey = displayItems[next].key
        pageDirection = next > current ? .next : .prev
    }

    /// Selects a specific interaction id (own or escalated worker) in the dock (R5).
    @discardableResult
    mutating func focus(interactionId: String, in rawItems: [SessionDockItem]) -> Bool {
        let display = visibleItems(from: rawItems)
        guard let target = display.first(where: { $0.interaction?.id == interactionId }) else {
            return false
        }
        activeKey = target.key
        keys = display.map(\.key)
        pageDirection = .none
        return true
    }

    /// Selects the dock card matching an `AskScrollTarget` from 「需要你」 / notification deep-link (R5).
    @discardableResult
    mutating func focus(target: AskScrollTarget, in rawItems: [SessionDockItem]) -> Bool {
        let display = visibleItems(from: rawItems)
        switch target {
        case .card(let id):
            return focus(interactionId: id, in: rawItems)
        case .worktreeAsk:
            guard let item = display.first(where: {
                if case .worktree = $0 { return true }
                return false
            }) else { return false }
            activeKey = item.key
            keys = display.map(\.key)
            pageDirection = .none
            return true
        case .briefAsk:
            guard let item = display.first(where: {
                switch $0 {
                case .worker, .escalationMessage: true
                default: false
                }
            }) else { return false }
            activeKey = item.key
            keys = display.map(\.key)
            pageDirection = .none
            return true
        }
    }

    /// Records a *successful* answer: hides the card until the hub drops it, clears its draft,
    /// computes `resumeKey` (the neighbor immediately after it), and starts the receipt hold.
    /// Must NEVER be called on a failed answer.
    mutating func markAnswered(
        item: SessionDockItem,
        receiptText: String,
        rawItems: [SessionDockItem],
        now: Date = .now
    ) {
        let priorLive = liveItems(from: rawItems)
        let oldIdx = priorLive.firstIndex(where: { $0.key == item.key })
        let knownKeys = Set(priorLive.map(\.key))

        if case .commandError(let card) = item {
            dismissedErrorKeys.insert(card.key)
        } else {
            answeredIds[item.answerTrackingId] = now
        }
        slowConfirmIds.remove(item.answerTrackingId)
        cardFailures.removeValue(forKey: item.answerTrackingId)
        sendingIds.remove(item.answerTrackingId)
        clearDraft(for: item)

        let remaining = liveItems(from: rawItems)
        let resumeKey: String?
        if remaining.isEmpty {
            resumeKey = nil
        } else if let oldIdx {
            resumeKey = remaining[min(oldIdx, remaining.count - 1)].key
        } else {
            resumeKey = remaining.first?.key
        }

        receipt = Receipt(
            text: receiptText,
            answeredKey: item.key,
            resumeKey: resumeKey,
            knownKeys: knownKeys,
            at: now
        )
    }

    /// Ends the receipt hold and lands on either a brand-new arrival or `resumeKey`.
    mutating func finishReceipt(rawItems: [SessionDockItem]) {
        guard let currentReceipt = receipt else { return }
        receipt = nil
        let live = liveItems(from: rawItems)
        let liveKeys = live.map(\.key)

        // Preserve a brand-new card that appeared during the hold if the user is already viewing it.
        if let active = activeKey,
           !currentReceipt.knownKeys.contains(active),
           liveKeys.contains(active)
        {
            keys = liveKeys
            pageDirection = .next
            return
        }

        if let resume = currentReceipt.resumeKey, liveKeys.contains(resume) {
            activeKey = resume
        } else {
            activeKey = liveKeys.first
        }
        keys = liveKeys
        pageDirection = .next
    }

    mutating func clearDraft(for item: SessionDockItem) {
        let id = item.answerTrackingId
        permissionDrafts.removeValue(forKey: id)
        questionDrafts.removeValue(forKey: id)
        planDrafts.removeValue(forKey: id)
        dialogDrafts.removeValue(forKey: id)
        escalationDrafts.removeValue(forKey: id)
    }

    /// Human-readable one-line receipt text (docs/ui-guidelines.md 5.11, 6.4).
    static func receiptText(for ix: Interaction, resolution: Resolution) -> String {
        switch resolution.decision {
        case .permission(let p):
            let subject: String = {
                if case .permission(let req)? = ix.content { return permissionSubject(req) }
                return firstLine(cardText(ix))
            }()
            if p.allow {
                let verb = switch p.scope {
                case .session: "已在这个会话里都允许"
                case .always: "已设为以后都允许"
                default: "已允许这一次"
                }
                return subject.isEmpty ? verb : "\(verb)：\(subject)"
            } else {
                let why = p.message.trimmed
                let base = subject.isEmpty ? "已拒绝" : "已拒绝：\(subject)"
                return why.isEmpty ? base : "\(base)（\(why)）"
            }
        case .answers(let a):
            let picked = a.answers.flatMap { ans in
                ans.selected.map(displayLabel) + [ans.text.trimmed].filter { !$0.isEmpty }
            }.joined(separator: "、")
            return picked.isEmpty ? "已回答" : "已回答：\(picked)"
        case .plan(let p):
            return p.approve ? "已批准计划" : "已打回计划"
        case .dialog:
            return "已回答"
        case .handBack:
            return "已交给电脑处理"
        case .form, nil:
            return "已处理"
        }
    }
}

/// Reference-type controller for the session card dock timers & live snapshot reconciliation (R1, R2, R5, R9).
/// Reading `latestRawItems` through a reference type guarantees both the 0.9 s receipt-hold timer and the
/// 5 s stale-confirm polling loop always inspect the latest hub items at fire time rather than a captured struct copy.
@MainActor
@Observable
final class SessionCardDockController {
    var state = SessionCardDockState()
    var receiptPulse = 0
    private(set) var latestRawItems: [SessionDockItem] = []
    private(set) var latestAgent: String = ""

    @ObservationIgnored var receiptHoldDuration: Duration
    @ObservationIgnored var staleCheckInterval: Duration
    @ObservationIgnored var nowProvider: () -> Date
    @ObservationIgnored var sleep: (Duration) async -> Void
    @ObservationIgnored var onAnnounce: (String) -> Void
    @ObservationIgnored private var receiptTask: Task<Void, Never>?
    @ObservationIgnored private var staleCheckTask: Task<Void, Never>?

    init(
        receiptHoldDuration: Duration = .milliseconds(Int((SessionCardDockState.receiptHoldSeconds * 1000).rounded())),
        staleCheckInterval: Duration = .seconds(5),
        nowProvider: @escaping () -> Date = { .now },
        sleep: @escaping (Duration) async -> Void = { try? await Task.sleep(for: $0) },
        onAnnounce: @escaping (String) -> Void = { _ in }
    ) {
        self.receiptHoldDuration = receiptHoldDuration
        self.staleCheckInterval = staleCheckInterval
        self.nowProvider = nowProvider
        self.sleep = sleep
        self.onAnnounce = onAnnounce
    }

    func updateRawItems(_ items: [SessionDockItem], agent: String) {
        latestRawItems = items
        latestAgent = agent
        reconcileNow()
    }

    func reconcileNow() {
        if let announcement = state.reconcile(rawItems: latestRawItems, now: nowProvider()) {
            onAnnounce(announcement)
        }
        syncStaleCheckLoop()
    }

    func startReceiptHold(for item: SessionDockItem, receiptText: String) {
        receiptTask?.cancel()
        Motion.animate(Motion.bouncy) {
            state.markAnswered(item: item, receiptText: receiptText, rawItems: latestRawItems, now: nowProvider())
            receiptPulse += 1
        }
        onAnnounce(receiptText)
        syncStaleCheckLoop()

        let hold = receiptHoldDuration
        receiptTask = Task { @MainActor [weak self] in
            await self?.sleep(hold)
            guard !Task.isCancelled, let self else { return }
            // Read the *latest* hub items at fire time (R2), without focusing the composer.
            let currentItems = self.latestRawItems
            Motion.animate(Motion.sheet) {
                self.state.finishReceipt(rawItems: currentItems)
            }
            if let next = self.state.visibleItems(from: currentItems).first(where: { $0.key == self.state.activeKey }),
               let ix = next.interaction
            {
                self.onAnnounce("下一件：\(cardTitle(ix, agent: self.latestAgent))")
            }
        }
    }

    func setSending(_ trackingId: String, _ sending: Bool) {
        if sending {
            state.sendingIds.insert(trackingId)
        } else {
            state.sendingIds.remove(trackingId)
        }
    }

    func setFailure(_ failure: CardAnswerFailure?, for trackingId: String) {
        if let failure {
            state.cardFailures[trackingId] = failure
        } else {
            state.cardFailures.removeValue(forKey: trackingId)
        }
    }

    @discardableResult
    func focus(target: AskScrollTarget) -> Bool {
        state.focus(target: target, in: latestRawItems)
    }

    @discardableResult
    func focus(interactionId: String) -> Bool {
        state.focus(interactionId: interactionId, in: latestRawItems)
    }

    func cancelTasks() {
        receiptTask?.cancel()
        receiptTask = nil
        staleCheckTask?.cancel()
        staleCheckTask = nil
        // Settle any in-flight receipt so leaving/returning mid-hold never hangs with hidden known cards (N3).
        if state.receipt != nil {
            state.finishReceipt(rawItems: latestRawItems)
        }
    }

    private func syncStaleCheckLoop() {
        if state.answeredIds.isEmpty {
            staleCheckTask?.cancel()
            staleCheckTask = nil
            return
        }
        guard staleCheckTask == nil else { return }
        let interval = staleCheckInterval
        staleCheckTask = Task { @MainActor [weak self] in
            while !Task.isCancelled {
                await self?.sleep(interval)
                guard !Task.isCancelled, let self else { return }
                if self.state.answeredIds.isEmpty { break }
                // Always reconcile against `self.latestRawItems`, never a captured copy (R1).
                if let announcement = self.state.reconcile(rawItems: self.latestRawItems, now: self.nowProvider()) {
                    self.onAnnounce(announcement)
                }
                if self.state.answeredIds.isEmpty { break }
            }
            self?.staleCheckTask = nil
        }
    }
}
