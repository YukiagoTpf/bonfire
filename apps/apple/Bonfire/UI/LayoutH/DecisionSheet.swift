import SwiftUI

/// Pure, unit-testable state for the Decision sheet (docs/design-system.md 7.3):
/// tracks the active card in a 1/N queue, keeps locally answered keys hidden until
/// the fleet drops them or a new interaction/question arrives, preserves per-card
/// reply drafts across card switches, and records a brief receipt before advancing.
struct DecisionQueueState: Equatable {
    struct Receipt: Equatable {
        let cardId: String
        let text: String
        var at: Date = .now

        static func == (lhs: Self, rhs: Self) -> Bool {
            lhs.cardId == rhs.cardId && lhs.text == rhs.text
        }
    }

    var currentId: String?
    var drafts: [String: String] = [:]
    var answered: Set<String> = []
    var receipt: Receipt?

    /// Live rows remaining after skipping any locally answered keys (combining local + external store).
    func liveRows(from rawRows: [HomeModel.NeedRow], externalAnswered: Set<String> = []) -> [HomeModel.NeedRow] {
        let skip = externalAnswered.isEmpty ? answered : answered.union(externalAnswered)
        guard !skip.isEmpty else { return rawRows }
        return rawRows.filter { !skip.contains($0.answeredKey) }
    }

    /// Resolves the active index inside `rows` (clamping smoothly if cards changed).
    func index(in rows: [HomeModel.NeedRow]) -> Int {
        guard !rows.isEmpty else { return 0 }
        if let currentId, let found = rows.firstIndex(where: { $0.decisionId == currentId }) {
            return found
        }
        return 0
    }

    /// Moves forward or backward by `delta` within `rows`.
    mutating func step(_ delta: Int, in rows: [HomeModel.NeedRow]) {
        guard !rows.isEmpty else { currentId = nil; return }
        let next = max(0, min(rows.count - 1, index(in: rows) + delta))
        currentId = rows[next].decisionId
    }

    /// Marks `resolved` answered (so it stays skipped in rows and 1/N until the fleet drops it),
    /// clears its draft, and advances `currentId` to the next live card.
    mutating func advance(
        after resolved: HomeModel.NeedRow,
        in rawRows: [HomeModel.NeedRow],
        externalAnswered: Set<String> = [],
        previousRows: [HomeModel.NeedRow]? = nil
    ) {
        advance(after: [resolved], in: rawRows, externalAnswered: externalAnswered, previousRows: previousRows)
    }

    /// Marks one or more resolved rows answered (e.g. an interrupted restart batch), clears their
    /// drafts, and advances `currentId` to the next live card.
    mutating func advance(
        after resolvedRows: [HomeModel.NeedRow],
        in rawRows: [HomeModel.NeedRow],
        externalAnswered: Set<String> = [],
        previousRows: [HomeModel.NeedRow]? = nil
    ) {
        guard !resolvedRows.isEmpty else { return }
        let priorLive = previousRows ?? liveRows(from: rawRows, externalAnswered: externalAnswered)
        let resolvedIds = Set(resolvedRows.map(\.decisionId))
        let lastOldIdx = priorLive.lastIndex(where: { resolvedIds.contains($0.decisionId) })
        let firstOldIdx = priorLive.firstIndex(where: { resolvedIds.contains($0.decisionId) })
        receipt = nil
        for r in resolvedRows {
            drafts[r.decisionId] = nil
            answered.insert(r.answeredKey)
        }
        let remaining = liveRows(from: rawRows, externalAnswered: externalAnswered)
        guard !remaining.isEmpty else {
            currentId = nil
            return
        }
        let remainingIDs = Set(remaining.map(\.decisionId))
        if let lastOldIdx,
           let next = priorLive.dropFirst(lastOldIdx + 1).first(where: { remainingIDs.contains($0.decisionId) }) {
            currentId = next.decisionId
        } else if let firstOldIdx,
                  let previous = priorLive.prefix(firstOldIdx).last(where: { remainingIDs.contains($0.decisionId) }) {
            currentId = previous.decisionId
        } else {
            currentId = remaining[0].decisionId
        }
    }

    /// Convenience overload when only `resolvedId` is available; locates the matching row in `rows`.
    mutating func advance(after resolvedId: String, in rows: [HomeModel.NeedRow]) {
        if let matched = rows.first(where: { $0.decisionId == resolvedId }) {
            advance(after: matched, in: rows)
            return
        }
        receipt = nil
        drafts[resolvedId] = nil
        let remaining = liveRows(from: rows).filter { $0.decisionId != resolvedId }
        currentId = remaining.first?.decisionId
    }

    /// Prunes answered keys that are no longer present in `rawRows`.
    mutating func prune(against rawRows: [HomeModel.NeedRow]) {
        guard !answered.isEmpty else { return }
        let liveKeys = Set(rawRows.map(\.answeredKey))
        let kept = answered.intersection(liveKeys)
        if kept != answered {
            answered = kept
        }
    }

    func draft(for cardId: String) -> String {
        drafts[cardId] ?? ""
    }

    mutating func setDraft(_ text: String, for cardId: String) {
        drafts[cardId] = text
    }
}

/// Pure model for an interrupted-session card inside `DecisionSheet` (F19):
/// - Ordinary interrupted session: two light actions (`知道了` left, `恢复会话` right).
/// - Leader whose ledger task was also interrupted: session-page actions (`放弃` with confirm,
///   `标为完成`, `恢复会话`), never `知道了`, and excluded from batch `都知道了`.
/// - Batch member (>= 2 live rows sharing `batchID`): two quiet batch actions (`都知道了`, `全部恢复`).
struct InterruptedDecisionSpec {
    enum Action: Equatable {
        case acknowledge
        case markDone
        case abandon
        case resume
        case acknowledgeAll
        case resumeAll
    }

    struct Outcome {
        let resolvedRows: [HomeModel.NeedRow]
        let firstError: String?
        let firstFailedDecisionId: String?
    }

    let interruptedTaskId: String?
    let canAcknowledge: Bool
    let canMarkDone: Bool
    let canAbandon: Bool
    let canResume: Bool
    let batchRows: [HomeModel.NeedRow]
    let batchSessions: [SessionSummary]
    let resumableBatchRows: [HomeModel.NeedRow]
    let resumableBatchSessions: [SessionSummary]
    let acknowledgeableBatchRows: [HomeModel.NeedRow]
    let acknowledgeableBatchKeys: [String]
    let canAcknowledgeAll: Bool
    let canResumeAll: Bool

    var hasInterruptedTask: Bool { interruptedTaskId != nil }
    var hasBatchActions: Bool { batchRows.count >= 2 }
    var batchKeys: [String] { batchSessions.map(\.ref.key) }

    /// Receipt text matching web parity (F19 rev1 I6).
    static func receiptText(for action: Action) -> String {
        switch action {
        case .acknowledge: "知道了"
        case .markDone: "已标为完成"
        case .abandon: "已放弃任务"
        case .resume: "已恢复会话"
        case .acknowledgeAll: "已全部标为知道了"
        case .resumeAll: "已全部恢复"
        }
    }

    /// Re-checks live fleet and queue state before confirming destructive task abandon (F19 rev1 I3).
    static func canConfirmAbandon(
        sessionKey: String,
        liveRows: [HomeModel.NeedRow],
        fleet: Fleet,
        hasTroubleCap: Bool,
        isOwner: Bool,
        stale: Bool
    ) -> Bool {
        guard !stale, isOwner, hasTroubleCap else { return false }
        guard let session = fleet.sessions[sessionKey],
              session.role == .leader,
              session.isInterruptedTrouble,
              session.hasUserFacingTrouble,
              interruptedTask(for: session, in: fleet.tasks) != nil
        else { return false }
        return liveRows.contains { $0.kind == .error && $0.targetSessionId == sessionKey }
    }

    static func build(
        row: HomeModel.NeedRow,
        session: SessionSummary,
        liveRows: [HomeModel.NeedRow],
        fleet: Fleet,
        hasTroubleCap: Bool,
        isOwner: Bool,
        stale: Bool
    ) -> InterruptedDecisionSpec {
        let canAct = !stale && isOwner
        let canStart = fleet.caps(session).start
        let task = session.role == .leader ? interruptedTask(for: session, in: fleet.tasks) : nil
        let hasTask = task != nil
        let batchId = session.activeTrouble?.batchID ?? ""
        let matchingRows: [HomeModel.NeedRow]
        if !batchId.isEmpty {
            matchingRows = liveRows.filter { candidate in
                guard candidate.kind == .error,
                      candidate.worker == nil,
                      let s = fleet.sessions[candidate.targetSessionId],
                      let t = s.activeTrouble,
                      t.kind == .interrupted,
                      !t.parentTold,
                      t.batchID == batchId
                else { return false }
                return true
            }
        } else {
            matchingRows = []
        }
        let isBatch = matchingRows.count >= 2
        let batchRows = isBatch ? matchingRows : []
        let batchSessions = batchRows.compactMap { fleet.sessions[$0.targetSessionId] }
        let resumablePairs = batchRows.compactMap { candidate -> (HomeModel.NeedRow, SessionSummary)? in
            guard let s = fleet.sessions[candidate.targetSessionId], fleet.caps(s).start else { return nil }
            return (candidate, s)
        }
        let resumableRows = resumablePairs.map(\.0)
        let resumable = resumablePairs.map(\.1)
        let ackRows = batchRows.filter { candidate in
            guard let s = fleet.sessions[candidate.targetSessionId] else { return false }
            if s.role == .leader && interruptedTask(for: s, in: fleet.tasks) != nil {
                return false
            }
            return true
        }
        let ackKeys = ackRows.compactMap { fleet.sessions[$0.targetSessionId]?.ref.key }
        return InterruptedDecisionSpec(
            interruptedTaskId: task?.id,
            canAcknowledge: canAct && hasTroubleCap && !hasTask,
            canMarkDone: canAct && hasTroubleCap && hasTask,
            canAbandon: canAct && hasTroubleCap && hasTask,
            canResume: canAct && canStart,
            batchRows: batchRows,
            batchSessions: batchSessions,
            resumableBatchRows: resumableRows,
            resumableBatchSessions: resumable,
            acknowledgeableBatchRows: ackRows,
            acknowledgeableBatchKeys: ackKeys,
            canAcknowledgeAll: isBatch && canAct && hasTroubleCap && ackKeys.count > 1,
            canResumeAll: isBatch && canAct && !resumable.isEmpty
        )
    }

    /// Executes the chosen interrupted-card action through `Hubs`, tracking per-member success
    /// so partial batch failures or non-startable members are never hidden (F19 rev1 I2).
    @MainActor
    static func perform(
        _ action: Action,
        hubs: Hubs,
        hubId: String,
        row: HomeModel.NeedRow,
        session: SessionSummary,
        spec: InterruptedDecisionSpec
    ) async -> Outcome {
        await perform(
            action,
            row: row,
            session: session,
            spec: spec,
            resolve: { key, state in await hubs.resolveTrouble(hubId, key: key, taskState: state) },
            resume: { target in await hubs.resumeSession(hubId, session: target) }
        )
    }

    /// Injectable executor for unit testing per-member partial failures and non-startable batch members.
    @MainActor
    static func perform(
        _ action: Action,
        row: HomeModel.NeedRow,
        session: SessionSummary,
        spec: InterruptedDecisionSpec,
        resolve: (_ key: String, _ taskState: Bonfire_V1_TaskState) async -> String?,
        resume: (_ session: SessionSummary) async -> String?
    ) async -> Outcome {
        switch action {
        case .acknowledge:
            if let err = await resolve(session.ref.key, .unspecified) {
                return Outcome(resolvedRows: [], firstError: err, firstFailedDecisionId: row.decisionId)
            }
            return Outcome(resolvedRows: [row], firstError: nil, firstFailedDecisionId: nil)
        case .markDone:
            if let err = await resolve(session.ref.key, .done) {
                return Outcome(resolvedRows: [], firstError: err, firstFailedDecisionId: row.decisionId)
            }
            return Outcome(resolvedRows: [row], firstError: nil, firstFailedDecisionId: nil)
        case .abandon:
            if let err = await resolve(session.ref.key, .failed) {
                return Outcome(resolvedRows: [], firstError: err, firstFailedDecisionId: row.decisionId)
            }
            return Outcome(resolvedRows: [row], firstError: nil, firstFailedDecisionId: nil)
        case .resume:
            if let err = await resume(session) {
                return Outcome(resolvedRows: [], firstError: err, firstFailedDecisionId: row.decisionId)
            }
            return Outcome(resolvedRows: [row], firstError: nil, firstFailedDecisionId: nil)
        case .acknowledgeAll:
            var succeeded: [HomeModel.NeedRow] = []
            var firstError: String?
            var firstFailedId: String?
            for (memberRow, key) in zip(spec.acknowledgeableBatchRows, spec.acknowledgeableBatchKeys) {
                if let err = await resolve(key, .unspecified) {
                    if firstError == nil {
                        firstError = err
                        firstFailedId = memberRow.decisionId
                    }
                } else {
                    succeeded.append(memberRow)
                }
            }
            return Outcome(resolvedRows: succeeded, firstError: firstError, firstFailedDecisionId: firstFailedId)
        case .resumeAll:
            var succeeded: [HomeModel.NeedRow] = []
            var firstError: String?
            var firstFailedId: String?
            for (memberRow, memberSession) in zip(spec.resumableBatchRows, spec.resumableBatchSessions) {
                if let err = await resume(memberSession) {
                    if firstError == nil {
                        firstError = err
                        firstFailedId = memberRow.decisionId
                    }
                } else {
                    succeeded.append(memberRow)
                }
            }
            return Outcome(resolvedRows: succeeded, firstError: firstError, firstFailedDecisionId: firstFailedId)
        }
    }
}

/// Decision sheet (docs/design-system.md 7.3): one pending card at a time with 1/N
/// navigation, reusing `InteractionPanel`, `WorktreeCardView`, `TroubleActionsPanel`,
/// and escalation reply + `EscalationFiles`.
/// After resolving, displays a brief `Motion.bouncy` receipt (~0.9 s), then advances.
/// Answered cards stay skipped until the fleet drops them or their interaction/question changes.
/// Reply drafts are preserved per card.
struct DecisionSheet: View {
    let hubs: Hubs
    var spaceId: String? = nil
    var initialId: String? = nil
    var answeredStore: AnsweredNeedsStore? = nil
    let onOpenSession: (_ hubId: String, _ key: String, _ openAtAsk: Bool) -> Void
    let onOpenTerminal: (_ hubId: String, _ key: String) -> Void
    var onOpenBoard: ((_ route: Route) -> Void)? = nil
    var onOpenTask: ((_ hubId: String, _ taskId: String, _ leaderKey: String?, _ workerKey: String?) -> Void)? = nil

    @Environment(\.dismiss) private var dismiss
    @Environment(PinnedProjects.self) private var pins: PinnedProjects?
    @State private var queue: DecisionQueueState
    @State private var replyDrafts: [String: ReplyDraft] = [:]
    @State private var replyBusy = false
    @State private var replyError: String?
    @State private var worktreeBusy: Bonfire_V1_WorktreeAction?
    @State private var worktreeError: String?
    @State private var troubleBusy: InterruptedDecisionSpec.Action?
    @State private var troubleError: String?
    @State private var preserveTroubleErrorOnce = false
    @State private var confirmAbandonTask: (hubId: String, session: SessionSummary, spec: InterruptedDecisionSpec, row: HomeModel.NeedRow, previousRows: [HomeModel.NeedRow])?
    @State private var confirmForceDelete: (hubId: String, session: SessionSummary, warning: String, row: HomeModel.NeedRow)?
    @State private var receiptPulse = 0

    init(
        hubs: Hubs,
        spaceId: String? = nil,
        initialId: String? = nil,
        answeredStore: AnsweredNeedsStore? = nil,
        onOpenSession: @escaping (_ hubId: String, _ key: String, _ openAtAsk: Bool) -> Void,
        onOpenTerminal: @escaping (_ hubId: String, _ key: String) -> Void,
        onOpenBoard: ((_ route: Route) -> Void)? = nil,
        onOpenTask: ((_ hubId: String, _ taskId: String, _ leaderKey: String?, _ workerKey: String?) -> Void)? = nil
    ) {
        self.hubs = hubs
        self.spaceId = spaceId
        self.initialId = initialId
        self.answeredStore = answeredStore
        self.onOpenSession = onOpenSession
        self.onOpenTerminal = onOpenTerminal
        self.onOpenBoard = onOpenBoard
        self.onOpenTask = onOpenTask
        _queue = State(initialValue: DecisionQueueState(currentId: initialId))
    }

    private var activeHub: Hub? {
        (spaceId.flatMap { hubs.hub($0) }) ?? hubs.activeHub
    }

    private func rawRows(for hub: Hub?) -> [HomeModel.NeedRow] {
        guard let hub else { return [] }
        let pinnedSet = Set(pins?.names ?? [])
        let model = hubs.homeModel(for: hub.id, pinned: pinnedSet)
        return model.needYou.visible + model.needYou.overflow
    }

    var body: some View {
        let hub = activeHub
        let raw = rawRows(for: hub)
        let externalAnswered = answeredStore?.keys ?? []
        let rows = queue.liveRows(from: raw, externalAnswered: externalAnswered)
        let idx = queue.index(in: rows)
        let current = rows.indices.contains(idx) ? rows[idx] : nil
        let rawKeys = raw.map(\.answeredKey)

        NavigationStack {
            Group {
                if let receipt = queue.receipt {
                    receiptView(receipt)
                } else if let row = current, let hub {
                    VStack(spacing: 0) {
                        cardScroll(row: row, hub: hub, rows: rows)
                        if rows.count > 1 {
                            pagerDots(rows: rows, activeIndex: idx)
                        }
                    }
                } else {
                    emptyDoneView
                }
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .background(Color.bg.ignoresSafeArea())
            .navigationTitle("待处理")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .principal) {
                    HStack(spacing: Space.sm) {
                        Text("待处理")
                            .font(.dsBaseMedium)
                            .foregroundStyle(Color.textPrimary)
                        if !rows.isEmpty && queue.receipt == nil {
                            Text("\(idx + 1)/\(rows.count)")
                                .font(.dsSm.monospacedDigit())
                                .foregroundStyle(Color.textTertiary)
                                .contentTransition(.numericText(value: Double(idx + 1)))
                                .accessibilityIdentifier("decision.position")
                        }
                    }
                }
                ToolbarItem(placement: .cancellationAction) {
                    Button {
                        dismiss()
                    } label: {
                        Image(systemName: BonfireIcon.close.systemName)
                            .font(.dsSmMedium)
                            .foregroundStyle(Color.textSecondary)
                    }
                    .accessibilityLabel("关闭")
                }
                if rows.count > 1 && queue.receipt == nil {
                    ToolbarItem(placement: .topBarTrailing) {
                        HStack(spacing: Space.xs) {
                            Button("上一张", systemImage: BonfireIcon.back.systemName) {
                                Motion.animate(Motion.snappy) { queue.step(-1, in: rows) }
                            }
                            .labelStyle(.iconOnly)
                            .disabled(idx <= 0)
                            Button("下一张", systemImage: BonfireIcon.forward.systemName) {
                                Motion.animate(Motion.snappy) { queue.step(1, in: rows) }
                            }
                            .labelStyle(.iconOnly)
                            .disabled(idx >= rows.count - 1)
                        }
                    }
                }
            }
            .onChange(of: rawKeys) { _, _ in
                queue.prune(against: raw)
                answeredStore?.prune(against: raw)
            }
            .onChange(of: current?.decisionId) { _, _ in
                if preserveTroubleErrorOnce {
                    preserveTroubleErrorOnce = false
                } else {
                    troubleError = nil
                }
                confirmAbandonTask = nil
            }
            .confirmationDialog(
                "放弃这个任务？",
                isPresented: Binding(
                    get: { confirmAbandonTask != nil },
                    set: { if !$0 { confirmAbandonTask = nil } }
                ),
                titleVisibility: .visible
            ) {
                Button("放弃", role: .destructive) {
                    if let pending = confirmAbandonTask {
                        confirmAbandonTask = nil
                        guard let currentHub = hubs.hub(pending.hubId) else { return }
                        let rawNow = rawRows(for: currentHub)
                        let liveNow = queue.liveRows(from: rawNow, externalAnswered: answeredStore?.keys ?? [])
                        let staleNow = currentHub.demo ? currentHub.debugOffline : currentHub.isStale
                        guard InterruptedDecisionSpec.canConfirmAbandon(
                            sessionKey: pending.session.ref.key,
                            liveRows: liveNow,
                            fleet: currentHub.fleet,
                            hasTroubleCap: currentHub.hasTrouble,
                            isOwner: currentHub.account.role == "owner",
                            stale: staleNow
                        ) else { return }
                        runInterrupted(
                            .abandon,
                            hubId: pending.hubId,
                            session: pending.session,
                            spec: pending.spec,
                            row: pending.row,
                            previousRows: liveNow
                        )
                    }
                }
                Button("取消", role: .cancel) { confirmAbandonTask = nil }
            } message: {
                Text("任务会标为失败并移出「待处理」。对话记录还在。")
            }
            .alert(
                "仍然删掉 worktree？",
                isPresented: Binding(
                    get: { confirmForceDelete != nil },
                    set: { if !$0 { confirmForceDelete = nil } }
                )
            ) {
                Button("仍然删掉", role: .destructive) {
                    if let pending = confirmForceDelete {
                        confirmForceDelete = nil
                        resolveWorktree(
                            hubId: pending.hubId,
                            session: pending.session,
                            action: .delete,
                            force: true,
                            row: pending.row,
                            previousRows: rows
                        )
                    }
                }
                Button("取消", role: .cancel) { confirmForceDelete = nil }
            } message: {
                Text(confirmForceDelete?.warning ?? "")
            }
        }
        .presentationDetents([.medium, .large])
        .presentationDragIndicator(.visible)
    }

    private func receiptView(_ receipt: DecisionQueueState.Receipt) -> some View {
        VStack(spacing: Space.lg) {
            Image(systemName: BonfireIcon.completeFilled.systemName)
                .resizable()
                .scaledToFit()
                .frame(width: 44, height: 44)
                .foregroundStyle(Color.ink)
                .symbolEffect(.bounce, value: receiptPulse)
            Text(receipt.text)
                .font(.dsLg)
                .foregroundStyle(Color.textPrimary)
                .multilineTextAlignment(.center)
            Text(TaskTimeFormat.receiptClock(receipt.at))
                .font(.dsXs.monospacedDigit())
                .foregroundStyle(Color.textTertiary)
        }
        .padding(Space.xxxl)
        .motionTransition(.scale(scale: 0.92).combined(with: .opacity))
        .accessibilityElement(children: .combine)
        .accessibilityIdentifier("decision.receipt")
    }

    private func pagerDots(rows: [HomeModel.NeedRow], activeIndex: Int) -> some View {
        HStack(spacing: Space.sm) {
            ForEach(Array(rows.enumerated()), id: \.element.decisionId) { i, row in
                Button {
                    Motion.animate(Motion.snappy) { queue.currentId = row.decisionId }
                } label: {
                    Circle()
                        .fill(i == activeIndex ? Color.textPrimary : Color.lineStrong)
                        .frame(width: 6, height: 6)
                        .padding(Space.xs)
                        .contentShape(.rect)
                }
                .buttonStyle(.plain)
                .accessibilityLabel("第 \(i + 1) 张，共 \(rows.count) 张")
                .accessibilityAddTraits(i == activeIndex ? .isSelected : [])
            }
        }
        .padding(.vertical, Space.md)
        .accessibilityIdentifier("decision.pager")
    }

    private var emptyDoneView: some View {
        VStack(spacing: Space.lg) {
            Image(systemName: BonfireIcon.complete.systemName)
                .resizable()
                .scaledToFit()
                .frame(width: 40, height: 40)
                .foregroundStyle(Color.textSecondary)
            Text("全部处理完毕")
                .font(.dsBaseMedium)
                .foregroundStyle(Color.textSecondary)
        }
        .padding(Space.xxxl)
    }

    private func openConversation(for row: HomeModel.NeedRow, hub: Hub, targetKey: String) {
        dismiss()
        if let onOpenTask,
           let taskId = HomeLayoutRules.taskId(forSessionKey: targetKey, in: hub.fleet) {
            let workerKey = row.worker?.id ?? (hub.fleet.sessions[targetKey]?.role == .worker ? targetKey : nil)
            let leaderKey: String? = {
                if let wk = workerKey, let parent = hub.fleet.sessions[wk]?.parent.key, !parent.isEmpty {
                    return parent
                }
                return targetKey
            }()
            onOpenTask(hub.id, taskId, leaderKey, workerKey)
            return
        }
        onOpenSession(hub.id, targetKey, true)
    }

    private func cardScroll(row: HomeModel.NeedRow, hub: Hub, rows: [HomeModel.NeedRow]) -> some View {
        let fleet = hub.fleet
        let ledger = hub.hasLedger || !fleet.projects.isEmpty
        let info = HomeLayoutRules.needDisplay(row, fleet: fleet, ledger: ledger)
        let phoneInfo = HomeLayoutRules.phoneNeedDisplay(row, fleet: fleet, ledger: ledger)
        let escalationCtx = row.kind == .escalation ? HomeLayoutRules.escalationContext(for: row, in: fleet) : nil
        let targetKey = escalationCtx?.session.ref.key ?? row.interactionSessionId ?? row.targetSessionId
        let targetSession = escalationCtx?.session ?? fleet.sessions[targetKey] ?? fleet.sessions[row.targetSessionId]
        let liveCard = (row.kind == .error || row.kind == .worktree) ? nil : row.interactionId.flatMap { fleet.interactions[$0] }

        return ScrollView {
            VStack(alignment: .leading, spacing: Space.md) {
                HStack(spacing: Space.sm) {
                    Image(systemName: BonfireIcon.computer.systemName)
                        .resizable()
                        .scaledToFit()
                        .frame(width: 12, height: 12)
                        .foregroundStyle(Color.textTertiary)
                        .accessibilityHidden(true)
                    Text(phoneInfo.contextLine)
                        .font(.dsXs)
                        .foregroundStyle(Color.textTertiary)
                        .lineLimit(1)
                        .truncationMode(.tail)
                        .accessibilityIdentifier("decision.title")
                    Spacer(minLength: 0)
                    if row.kind != .board && liveCard == nil {
                        Button("看对话") {
                            openConversation(for: row, hub: hub, targetKey: targetKey)
                        }
                        .font(.dsSmMedium)
                        .buttonStyle(.borderless)
                        .tint(Color.textSecondary)
                    }
                }
                .padding(.horizontal, Space.xs)

                if row.kind == .board {
                    let route = HomeLayoutRules.boardRoute(for: row, hubId: hub.id, boards: hubs.boards(hubId: hub.id))
                    VStack(alignment: .leading, spacing: Space.lg) {
                        Text("\(info.title) · \(info.subtitle)")
                            .font(.dsMd)
                            .foregroundStyle(Color.textPrimary)
                        Button("打开看板") {
                            dismiss()
                            onOpenBoard?(route)
                        }
                        .answerStyle(primary: false)
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(Space.xl)
                    .bonfireCard(cornerRadius: Radius.sheet)
                    .id(row.decisionId)
                } else if let liveCard, let session = targetSession {
                    let workerActorTitle = row.worker?.title ?? (session.role == .worker ? (session.brief.goal.trimmed.nonEmpty ?? session.title.trimmed.nonEmpty) : nil)
                    let headline = TaskWorkerHeadline.title(for: liveCard, workerTitle: workerActorTitle)
                    InteractionPanel(
                        ix: liveCard,
                        agent: session.agent,
                        onOpenTerminal: fleet.caps(session).terminal ? {
                            dismiss()
                            onOpenTerminal(hub.id, targetKey)
                        } : nil,
                        headlineOverride: headline,
                        leadingAction: (label: "看对话", action: {
                            openConversation(for: row, hub: hub, targetKey: targetKey)
                        })
                    ) { resolution in
                        let outcome = await answerCardResult(
                            hubs,
                            hub: hub.id,
                            interaction: liveCard.id,
                            resolution
                        )
                        if outcome == nil {
                            showReceiptAndAdvance(
                                row: row,
                                text: receiptText(for: liveCard, resolution: resolution),
                                previousRows: rows
                            )
                        }
                        return outcome
                    }
                    .id(row.decisionId)
                } else if row.kind == .worktree, let session = targetSession, session.hasWorktree {
                    WorktreeCardView(
                        worktree: session.worktree,
                        busy: worktreeBusy,
                        error: worktreeError,
                        onKeep: {
                            resolveWorktree(hubId: hub.id, session: session, action: .keep, force: false, row: row, previousRows: rows)
                        },
                        onDelete: {
                            resolveWorktree(hubId: hub.id, session: session, action: .delete, force: false, row: row, previousRows: rows)
                        },
                        onDismissError: { worktreeError = nil }
                    )
                    .id(row.decisionId)
                } else if row.kind == .error, let session = targetSession, session.isInterruptedTrouble, session.hasUserFacingTrouble {
                    interruptedCard(row: row, hub: hub, fleet: fleet, session: session, rows: rows)
                        .id(row.decisionId)
                } else if row.kind == .error, let session = targetSession, session.hasUserFacingTrouble {
                    let hubItem = HubSession(
                        hubId: hub.id,
                        session: session,
                        machine: fleet.machines[session.ref.machineID]?.name ?? session.ref.machineID,
                        stale: hub.demo ? hub.debugOffline : hub.isStale,
                        canStart: fleet.caps(session).start,
                        onBoard: fleet.env(of: session)?.showsBoard ?? false
                    )
                    VStack(alignment: .leading, spacing: Space.lg) {
                        if let trouble = session.activeTrouble {
                            TroubleHeadlineText(trouble: trouble)
                                .font(.dsBase)
                                .foregroundStyle(Color.textPrimary)
                        }
                        TroubleActionsPanel(
                            hubs: hubs,
                            item: hubItem,
                            inSession: false,
                            showsHeadline: false,
                            compact: false,
                            onOpen: {
                                dismiss()
                                onOpenSession(hub.id, targetKey, true)
                            },
                            onOpenTerminal: {
                                dismiss()
                                onOpenTerminal(hub.id, targetKey)
                            }
                        )
                    }
                    .padding(Space.xl)
                    .bonfireCard(cornerRadius: Radius.sheet)
                } else {
                    escalationCard(row: row, hub: hub, ctx: escalationCtx, fallbackSession: targetSession, subtitle: info.subtitle, previousRows: rows)
                }
            }
            .padding(Space.xl)
        }
        .id(row.decisionId)
    }

    private func interruptedCard(
        row: HomeModel.NeedRow,
        hub: Hub,
        fleet: Fleet,
        session: SessionSummary,
        rows: [HomeModel.NeedRow]
    ) -> some View {
        let stale = hub.demo ? hub.debugOffline : hub.isStale
        let spec = InterruptedDecisionSpec.build(
            row: row,
            session: session,
            liveRows: rows,
            fleet: fleet,
            hasTroubleCap: hub.hasTrouble,
            isOwner: hub.account.role == "owner",
            stale: stale
        )
        let busy = troubleBusy != nil

        return VStack(alignment: .leading, spacing: Space.lg) {
            if let trouble = session.activeTrouble {
                TroubleHeadlineText(trouble: trouble)
                    .font(.dsBase)
                    .foregroundStyle(Color.textPrimary)
            }

            if spec.hasBatchActions {
                Text("同批 herdr 重启共 \(spec.batchRows.count) 个中断会话")
                    .font(.dsXs)
                    .foregroundStyle(Color.textSecondary)
            }

            if let troubleError {
                NoticeLine(
                    kind: .error,
                    text: troubleError,
                    action: NoticeAction(label: "关掉提示", symbol: "xmark") { self.troubleError = nil }
                )
                .font(.dsSm)
            }

            if spec.canAbandon || spec.canMarkDone || spec.canAcknowledge || spec.canResume {
                HStack(spacing: Space.md) {
                    if spec.canAbandon {
                        Button {
                            confirmAbandonTask = (hub.id, session, spec, row, rows)
                        } label: {
                            HStack(spacing: Space.xs) {
                                if troubleBusy == .abandon { ProgressView().controlSize(.small) }
                                Text("放弃").lineLimit(1)
                            }
                            .frame(maxWidth: .infinity)
                        }
                        .answerStyle(primary: false)
                        .disabled(busy)
                        .accessibilityIdentifier("decision.interrupted.abandon")
                    }
                    if spec.canMarkDone {
                        Button {
                            runInterrupted(.markDone, hubId: hub.id, session: session, spec: spec, row: row, previousRows: rows)
                        } label: {
                            HStack(spacing: Space.xs) {
                                if troubleBusy == .markDone { ProgressView().controlSize(.small) }
                                Text("标为完成").lineLimit(1)
                            }
                            .frame(maxWidth: .infinity)
                        }
                        .answerStyle(primary: false)
                        .disabled(busy)
                        .accessibilityIdentifier("decision.interrupted.markDone")
                    }
                    if spec.canAcknowledge {
                        Button {
                            runInterrupted(.acknowledge, hubId: hub.id, session: session, spec: spec, row: row, previousRows: rows)
                        } label: {
                            HStack(spacing: Space.xs) {
                                if troubleBusy == .acknowledge { ProgressView().controlSize(.small) }
                                Text("知道了").lineLimit(1)
                            }
                            .frame(maxWidth: .infinity)
                        }
                        .answerStyle(primary: false)
                        .disabled(busy)
                        .accessibilityIdentifier("decision.interrupted.ack")
                    }
                    if spec.canResume {
                        Button {
                            runInterrupted(.resume, hubId: hub.id, session: session, spec: spec, row: row, previousRows: rows)
                        } label: {
                            HStack(spacing: Space.xs) {
                                if troubleBusy == .resume { ProgressView().controlSize(.small) }
                                Text("恢复会话").lineLimit(1)
                            }
                            .frame(maxWidth: .infinity)
                        }
                        .answerStyle(primary: false)
                        .disabled(busy)
                        .accessibilityIdentifier("decision.interrupted.resume")
                    }
                }
            }

            if spec.canAcknowledgeAll || spec.canResumeAll {
                Divider()
                HStack(spacing: Space.lg) {
                    if spec.canAcknowledgeAll {
                        Button {
                            runInterrupted(.acknowledgeAll, hubId: hub.id, session: session, spec: spec, row: row, previousRows: rows)
                        } label: {
                            HStack(spacing: Space.xs) {
                                if troubleBusy == .acknowledgeAll { ProgressView().controlSize(.small) }
                                Text("都知道了").lineLimit(1)
                            }
                            .font(.dsSm)
                            .foregroundStyle(Color.textSecondary)
                        }
                        .buttonStyle(.plain)
                        .disabled(busy)
                        .accessibilityIdentifier("decision.interrupted.ackAll")
                    }
                    Spacer(minLength: 0)
                    if spec.canResumeAll {
                        Button {
                            runInterrupted(.resumeAll, hubId: hub.id, session: session, spec: spec, row: row, previousRows: rows)
                        } label: {
                            HStack(spacing: Space.xs) {
                                if troubleBusy == .resumeAll { ProgressView().controlSize(.small) }
                                Text("全部恢复").lineLimit(1)
                            }
                            .font(.dsSmMedium)
                            .foregroundStyle(Color.textPrimary)
                        }
                        .buttonStyle(.plain)
                        .disabled(busy)
                        .accessibilityIdentifier("decision.interrupted.resumeAll")
                    }
                }
            }
        }
        .padding(Space.xl)
        .bonfireCard(cornerRadius: Radius.sheet)
    }

    private func runInterrupted(
        _ action: InterruptedDecisionSpec.Action,
        hubId: String,
        session: SessionSummary,
        spec: InterruptedDecisionSpec,
        row: HomeModel.NeedRow,
        previousRows: [HomeModel.NeedRow]
    ) {
        guard troubleBusy == nil else { return }
        troubleBusy = action
        troubleError = nil
        Task {
            let outcome = await InterruptedDecisionSpec.perform(
                action,
                hubs: hubs,
                hubId: hubId,
                row: row,
                session: session,
                spec: spec
            )
            troubleBusy = nil
            if let err = outcome.firstError {
                if !outcome.resolvedRows.isEmpty {
                    for r in outcome.resolvedRows {
                        answeredStore?.markAnswered(r)
                    }
                    let rawNow = rawRows(for: activeHub)
                    let external = answeredStore?.keys ?? []
                    let beforeId = queue.currentId
                    var nextQueue = queue
                    nextQueue.advance(after: outcome.resolvedRows, in: rawNow, externalAnswered: external, previousRows: previousRows)
                    if let failedId = outcome.firstFailedDecisionId,
                       nextQueue.liveRows(from: rawNow, externalAnswered: external).contains(where: { $0.decisionId == failedId }) {
                        nextQueue.currentId = failedId
                    }
                    if nextQueue.currentId != beforeId {
                        preserveTroubleErrorOnce = true
                    }
                    Motion.animate(Motion.sheet) {
                        queue = nextQueue
                    }
                }
                troubleError = err
                return
            }
            if !outcome.resolvedRows.isEmpty {
                showReceiptAndAdvance(
                    rows: outcome.resolvedRows,
                    activeId: row.decisionId,
                    text: InterruptedDecisionSpec.receiptText(for: action),
                    previousRows: previousRows
                )
            }
        }
    }

    private func escalationCard(
        row: HomeModel.NeedRow,
        hub: Hub,
        ctx: HomeEscalationContext?,
        fallbackSession: SessionSummary?,
        subtitle: String,
        previousRows: [HomeModel.NeedRow]
    ) -> some View {
        let cardId = row.decisionId
        let replyTarget = ctx?.session ?? fallbackSession
        let fullText = ctx?.text ?? fallbackSession?.brief.ask.trimmed.nonEmpty ?? subtitle
        let attachments = ctx?.attachments ?? []
        let filesKey = ctx?.filesSessionKey
        let draftBinding = Binding<String>(
            get: { queue.draft(for: cardId) },
            set: { queue.setDraft($0, for: cardId) }
        )
        let words = queue.draft(for: cardId).trimmed
        let canSend = !words.isEmpty && !replyBusy && replyTarget != nil

        return VStack(alignment: .leading, spacing: Space.lg) {
            if let asker = ctx?.asker, !asker.isEmpty {
                Text("来自 \(asker)")
                    .font(.dsXsMedium)
                    .foregroundStyle(Color.textSecondary)
            }

            Text(fullText)
                .font(.dsMd)
                .foregroundStyle(Color.textPrimary)
                .textSelection(.enabled)
                .frame(maxWidth: .infinity, alignment: .leading)

            if !attachments.isEmpty, let filesKey {
                EscalationFiles(files: attachments)
                    .environment(\.blobSource, BlobSource(link: hub.link, session: filesKey))
            }

            TextField("写下你的回答…", text: draftBinding, axis: .vertical)
                .font(.dsMd)
                .lineLimit(3...6)
                .padding(Space.lg)
                .bonfireSunken(cornerRadius: Radius.card)
                .accessibilityIdentifier("decision.draft")

            if let replyError {
                NoticeLine(kind: .error, text: replyError, action: NoticeAction(label: "关掉提示", symbol: "xmark") { self.replyError = nil })
                    .font(.dsSm)
            }

            HStack {
                Spacer(minLength: 0)
                Button {
                    guard let replyTarget else { return }
                    sendEscalationReply(hubId: hub.id, session: replyTarget, row: row, words: words, previousRows: previousRows)
                } label: {
                    HStack(spacing: Space.sm) {
                        if replyBusy { ProgressView().controlSize(.small) }
                        Text("发送回答").lineLimit(1)
                    }
                }
                .answerStyle(primary: false)
                .disabled(!canSend)
            }
        }
        .padding(Space.xl)
        .bonfireCard(cornerRadius: Radius.sheet)
    }

    private func sendEscalationReply(
        hubId: String,
        session: SessionSummary,
        row: HomeModel.NeedRow,
        words: String,
        previousRows: [HomeModel.NeedRow]
    ) {
        let cardId = row.decisionId
        var draft = replyDrafts[cardId] ?? ReplyDraft()
        let msgId = draft.id(for: words)
        replyDrafts[cardId] = draft
        replyBusy = true
        replyError = nil
        Task {
            if let err = await hubs.sendMessage(hubId, key: session.ref.key, text: words, msgID: msgId) {
                replyError = "没发出去：\(err)"
            } else {
                replyDrafts[cardId] = nil
                showReceiptAndAdvance(row: row, text: "已回答", previousRows: previousRows)
            }
            replyBusy = false
        }
    }

    private func resolveWorktree(
        hubId: String,
        session: SessionSummary,
        action: Bonfire_V1_WorktreeAction,
        force: Bool,
        row: HomeModel.NeedRow,
        previousRows: [HomeModel.NeedRow]
    ) {
        worktreeBusy = action
        worktreeError = nil
        Task {
            guard let hub = hubs.hub(hubId) else {
                worktreeBusy = nil
                worktreeError = "这个 Firelink 不在了"
                return
            }
            let (result, error) = await hub.resolveWorktree(session.ref, action: action, force: force)
            worktreeBusy = nil
            if let error {
                worktreeError = error
            } else if let result, result.done {
                let label = action == .keep
                    ? "已保留 worktree"
                    : (result.branchKept ? "已删掉 worktree，分支留着" : "已删掉 worktree")
                showReceiptAndAdvance(row: row, text: label, previousRows: previousRows)
            } else if let result {
                let warning = WorktreeRules.lossWarning(result: result, base: session.worktree.base)
                confirmForceDelete = (hubId, session, warning, row)
            }
        }
    }

    private func receiptText(for card: Interaction, resolution: Resolution) -> String {
        switch card.content {
        case .permission(let p):
            let cmd = p.summary.trimmed.nonEmpty ?? p.toolName
            if case .permission(let d) = resolution.decision {
                return d.allow ? "已允许这一次：\(cmd)" : "已拒绝：\(cmd)"
            }
            return "已处理"
        case .plan:
            if case .plan(let pl) = resolution.decision {
                return pl.approve ? "已批准计划" : "已提交意见"
            }
            return "已回复计划"
        default:
            return "已回答"
        }
    }

    private func showReceiptAndAdvance(row: HomeModel.NeedRow, text: String, previousRows: [HomeModel.NeedRow]) {
        showReceiptAndAdvance(rows: [row], activeId: row.decisionId, text: text, previousRows: previousRows)
    }

    private func showReceiptAndAdvance(
        rows resolvedRows: [HomeModel.NeedRow],
        activeId: String,
        text: String,
        previousRows: [HomeModel.NeedRow]
    ) {
        for r in resolvedRows {
            answeredStore?.markAnswered(r)
        }
        AccessibilityNotification.Announcement(text).post()
        Motion.animate(Motion.bouncy) {
            queue.receipt = DecisionQueueState.Receipt(cardId: activeId, text: text)
            receiptPulse += 1
        }
        Task {
            try? await Task.sleep(for: receiptDuration)
            let rawNow = rawRows(for: activeHub)
            let external = answeredStore?.keys ?? []
            Motion.animate(Motion.sheet) {
                // The snapshot can already have removed the answered card(s).
                queue.advance(after: resolvedRows, in: rawNow, externalAnswered: external, previousRows: previousRows)
            }
            if queue.liveRows(from: rawNow, externalAnswered: external).isEmpty {
                dismiss()
            }
        }
    }

    private var receiptDuration: Duration {
        #if DEBUG
        // Give XCTest time to query the transient receipt after its tap settles.
        if activeHub?.demo == true, ProcessInfo.processInfo.environment["BONFIRE_UI_TEST"] == "1" {
            return .milliseconds(2500)
        }
        #endif
        return .milliseconds(900)
    }
}
