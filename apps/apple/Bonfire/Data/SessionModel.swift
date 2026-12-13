import Foundation
import Observation
import UIKit

typealias Turn = Bonfire_V1_Turn
typealias Item = Bonfire_V1_Item

/// How a message went (docs/protocol.md §8.1).
enum SendOutcome: Equatable {
    case sent
    case refused(Bonfire_V1_SendRefusal, String)
    /// Delivery is unknown (`delivery == .unknown` or an in-flight failure
    /// such as timeout or mid-request disconnect). `retryable` is true only
    /// for `.notSubmitted` and `.notConfirmed`.
    case unknown(retryable: Bool, refusal: Bonfire_V1_SendRefusal?)
    case failed(String)
}

extension Bonfire_V1_SessionRef {
    /// From "machine/env/session".
    init(key: String) {
        let p = key.split(separator: "/", maxSplits: 2, omittingEmptySubsequences: false).map(String.init)
        self.init()
        machineID = p[0]
        envID = p.count > 1 ? p[1] : ""
        sessionID = p.count > 2 ? p[2] : ""
    }
}

/// One open session page: follows `session/<key>` and pages turns and items
/// (docs/protocol.md §6) while a `Following` of it lives.
@Observable
final class SessionModel {
    /// Oldest first.
    private(set) var turns: [Turn] = []
    private(set) var hasEarlier = true
    /// Items of the turns that were opened, by seq.
    private(set) var items: [UInt64: Item] = [:]
    /// What the agent is writing right now (docs/protocol.md §6.4).
    private(set) var liveTail = ""
    /// While the agent waits, the next message it suggests (docs/ui-polish.md U7).
    private(set) var suggestion = ""
    private(set) var loaded = false
    private(set) var error: String?
    /// Sent while the agent worked, until a turn shows it (taken in midway,
    /// or the next prompt): for agents whose transcript has no queue
    /// (Codex, Pi; docs/protocol.md §6.5).
    private(set) var pending: [String] = []
    /// Messages currently in flight, confirmed awaiting transcript arrival, or
    /// unsure after delivery checks (docs/protocol.md §8.1).
    private(set) var outgoing: [OutgoingMessage] = []

    let ref: SessionRef
    @ObservationIgnored private let link: HubLink
    @ObservationIgnored private var topic: String { "session/\(ref.key)" }
    /// Snapshots taken in, so that a subscription can tell whether its came.
    @ObservationIgnored private var snapshots = 0
    /// The transcript the turns here come from (docs/protocol.md §6.2).
    @ObservationIgnored private var history = ""
    @ObservationIgnored private var retries: AsyncStream<Void>.Continuation?
    @ObservationIgnored private var matchedEntryKeys: Set<TranscriptEntryKey> = []
    @ObservationIgnored private var sendingTimers: [UUID: Task<Void, Never>] = [:]
    @ObservationIgnored private var confirmedExpiryTask: Task<Void, Never>?
    @ObservationIgnored private var scheduledConfirmedDeadline: Date?
    @ObservationIgnored private var explicitWorking: Bool?
    @ObservationIgnored var sendingNoticeDelay: Duration = .milliseconds(600)
    @ObservationIgnored var confirmedIdleTimeout: TimeInterval = OutgoingMatcher.confirmedIdleTimeout
    @ObservationIgnored var now: () -> Date = Date.init
    @ObservationIgnored var sleepFor: (Duration) async throws -> Void = { try await Task.sleep(for: $0) }
    @ObservationIgnored var sendTransport: ((Bonfire_V1_SendMessage) async throws -> Envelope)?

    /// How long a subscription may go without its snapshot before it is
    /// made again.
    private static let snapshotWait: Duration = .seconds(5)

    /// Keeps a page's model following its session from the page's first
    /// appearance until the page's state goes away. Not a view task: on an
    /// iPhone, SwiftUI cancelled those for pages still on screen, which then
    /// waited forever for a snapshot (docs/m2.md, known issues).
    final class Following {
        private let task: Task<Void, Never>

        init(_ model: SessionModel) {
            task = Task { await model.run() }
        }

        deinit { task.cancel() }
    }

    init(link: HubLink, key: String) {
        self.link = link
        ref = SessionRef(key: key)
    }

    /// Loaded by a starting page for the session's page to go on with, so
    /// that it opens on the first message, not a spinner (Starting).
    private static var handed: [String: Handed] = [:]

    typealias Handed = (model: SessionModel, following: Following, focus: Bool)

    /// Leaves a loaded model for the session's page, and whether its box
    /// takes the keyboard; let go if no page takes it soon.
    static func hand(_ model: SessionModel, _ following: Following, focus: Bool) {
        let key = model.ref.key
        handed[key] = (model, following, focus)
        Task {
            try? await Task.sleep(for: .seconds(10))
            if handed[key]?.model === model { handed[key] = nil }
        }
    }

    /// The model left for a session's page, if any.
    static func handed(_ key: String) -> Handed? { handed[key] }

    /// The page has it.
    static func taken(_ key: String) { handed[key] = nil }

    #if DEBUG
    /// The demo's made-up turns (App/Demo.swift): its hub never sends any.
    func showDemo(_ turns: [Turn], suggestion: String = "", items: [UInt64: Item]? = nil, live: String? = nil) {
        self.turns = turns
        SessionToolCountStore.shared.record(key: ref.key, turns: turns)
        self.suggestion = suggestion
        self.items = items ?? DemoFleet.items(ref.key)
        SessionTranscriptCache.shared.record(key: ref.key, turns: turns, items: self.items)
        self.liveTail = live ?? DemoFleet.liveTail(ref.key)
        demo = true
        loaded = true
        hasEarlier = false
        seedDemoDeliveryFixtures()
    }

    /// A made-up session (the demo): a message sent is answered here.
    private(set) var demo = false
    @ObservationIgnored var demoSendDelay: Duration = .milliseconds(1200)
    @ObservationIgnored var demoTurnStartDelay: Duration = .milliseconds(150)

    private func demoConfig(_ key: String) -> String? {
        ProcessInfo.processInfo.environment[key] ?? UserDefaults.standard.string(forKey: key)
    }

    private func seedDemoDeliveryFixtures() {
        guard let preset = demoConfig("BONFIRE_DEMO_DELIVER"), !preset.isEmpty else { return }
        if let filter = demoConfig("BONFIRE_DEMO_DELIVER_SESSION"), !filter.isEmpty, !ref.key.hasSuffix(filter) {
            return
        }
        let entries = Set(OutgoingMatcher.extractEntries(turns: turns, items: items).map(\.key))
        let baseSeq = max(turns.map(\.seqTo).max() ?? 0, items.keys.max() ?? 0)
        func fixture(_ text: String, phase: OutgoingPhase) -> OutgoingMessage {
            let msgID = UUID().uuidString
            return OutgoingMessage(
                id: UUID(),
                originalMsgID: msgID,
                latestMsgID: msgID,
                text: text,
                attachments: [],
                createdAtMs: nowMs(),
                phase: phase,
                baselineSeq: baseSeq,
                knownEntries: entries,
                wasLoadedAtSend: true,
                baselineQueuedMatches: 0
            )
        }
        switch preset {
        case "sending-quiet":
            outgoing = [fixture("帮我看看今天几个 Keeper 的进度", phase: .sending(showLabel: false))]
        case "sending":
            outgoing = [fixture("帮我看看今天几个 Keeper 的进度", phase: .sending(showLabel: true))]
        case "confirmed":
            outgoing = [fixture("把刚才那个报错也写进流水", phase: .confirmed)]
        case "unsure":
            outgoing = [fixture("先把 CI 的重试逻辑改一下", phase: .unsure(retrying: false))]
        case "unsure-retrying":
            outgoing = [fixture("先把 CI 的重试逻辑改一下", phase: .unsure(retrying: true))]
        case "plain-unknown":
            outgoing = [fixture("跑一遍集成测试看看哪里挂了", phase: .plainUnknown)]
        case "all":
            outgoing = [
                fixture("先把这份改动整理好", phase: .confirmed),
                fixture("顺便跑一遍单元测试", phase: .sending(showLabel: true)),
                fixture("把刚才的结论转给 bonfire Keeper", phase: .unsure(retrying: false)),
                fixture("等会儿提醒我看 CI 结果", phase: .plainUnknown),
            ]
        default:
            break
        }
    }

    private func demoSendOutcome(_ text: String, msgID: String, retryOf: String, sendAnyway: Bool) async -> SendOutcome {
        let mode = demoConfig("BONFIRE_DEMO_DELIVER") ?? ""
        if retryOf.isEmpty {
            if !sendAnyway && (mode == "send-unrecognized" || text.contains("unrecognized")) {
                try? await Task.sleep(for: .milliseconds(350))
                let refusal = Bonfire_V1_SendRefusal.with {
                    $0.refusal = .dialogOpen
                    $0.delivery = .none
                    $0.screenUnrecognized = true
                }
                return .refused(refusal, refusalText(refusal))
            }
            if mode == "send-refuse" || text.contains("refuse") || text.contains("草稿") {
                try? await Task.sleep(for: .milliseconds(350))
                let refusal = Bonfire_V1_SendRefusal.with {
                    $0.refusal = .inputDraft
                    $0.delivery = .none
                    $0.draft = "npm test --watch"
                    $0.clearable = "npm test --watch"
                }
                return .refused(refusal, refusalText(refusal))
            }
            if mode == "send-unsure" || text.contains("unsure") || text.contains("重发") {
                try? await Task.sleep(for: demoSendDelay)
                let refusal = Bonfire_V1_SendRefusal.with {
                    $0.refusal = .notSubmitted
                    $0.delivery = .unknown
                    $0.draft = text
                }
                return .unknown(retryable: true, refusal: refusal)
            }
            if mode == "send-unknown" || text.contains("unknown") || text.contains("不明") {
                try? await Task.sleep(for: demoSendDelay)
                return .unknown(retryable: false, refusal: nil)
            }
        }
        try? await Task.sleep(for: demoSendDelay)
        let matchedClientID = retryOf.isEmpty ? msgID : retryOf
        Task {
            try? await Task.sleep(for: demoTurnStartDelay)
            demoSend(text, clientMsgID: matchedClientID)
        }
        return .sent
    }

    /// The demo's reply to a message: a turn that says what it does, writes
    /// its words a few at a time as they come, then ends with its tools
    /// (DemoFleet.fireKeeperReply).
    private func demoSend(_ text: String, clientMsgID: String = "") {
        let from = max(turns.map(\.seqTo).max() ?? 0, items.keys.max() ?? 0) + 100
        let id = "demo-\(from)"
        let reply = DemoFleet.fireKeeperReply(text)
        if !clientMsgID.isEmpty {
            items[from] = .with {
                $0.seq = from
                $0.kind = .text
                $0.role = .user
                $0.text = text
                $0.clientMsgID = clientMsgID
                $0.tsMs = nowMs()
            }
        }
        turns.append(.with {
            $0.turnID = id
            $0.seqFrom = from
            $0.seqTo = from + 99
            $0.prompt = text
            $0.state = .running
            $0.startedAtMs = nowMs()
            $0.activity = reply.doing
            $0.activityKind = reply.kind
        })
        reconcileTranscript()
        Task {
            try? await Task.sleep(for: .seconds(1.4))
            let chars = Array(reply.words)
            var shown = 0
            while shown < chars.count {
                shown = min(chars.count, shown + 3)
                guard let i = turns.firstIndex(where: { $0.turnID == id }) else { return }
                turns[i].activity = ""
                turns[i].steps = [.with { $0.kind = .text; $0.text = String(chars[..<shown]); $0.seqFrom = from + 10; $0.seqTo = from + 10 }]
                try? await Task.sleep(for: .milliseconds(70))
            }
            guard let i = turns.firstIndex(where: { $0.turnID == id }) else { return }
            turns[i].steps += reply.after.enumerated().map { n, s in
                var s = s
                s.seqFrom = from + 20 + UInt64(n)
                s.seqTo = s.seqFrom
                return s
            }
            turns[i].answer = reply.words
            turns[i].state = .done
            turns[i].endedAtMs = nowMs()
        }
    }

    /// A turn the demo adds later, as if the user had replied.
    func appendDemo(_ turn: Turn) {
        turns.append(turn)
        suggestion = ""
        hasEarlier = false
        loaded = true
        reconcileTranscript()
    }
    #endif

    /// Whether the session is currently working (`explicitWorking` synced by the
    /// hosting view when present, falling back to running turns).
    var isEffectivelyWorking: Bool {
        explicitWorking ?? turns.contains { $0.state == .running }
    }

    /// Updates whether the session is working, pausing/restarting the 20 s
    /// grace timer for unmatched `.confirmed` bubbles.
    func setWorking(_ working: Bool) {
        explicitWorking = working
        if working {
            confirmedExpiryTask?.cancel()
            confirmedExpiryTask = nil
            scheduledConfirmedDeadline = nil
        }
        OutgoingMatcher.syncConfirmedIdleTimers(in: &outgoing, working: working, at: now())
        if !working {
            rescheduleConfirmedExpiry()
        }
    }

    /// Follows the session until cancelled, subscribing again whenever the
    /// link comes back.
    private func run() async {
        appLog.info("session page follows \(self.ref.sessionID, privacy: .public)")
        let (retried, retry) = AsyncStream.makeStream(of: Void.self, bufferingPolicy: .bufferingNewest(1))
        retries = retry
        async let events: Void = pump(link.events())
        async let statuses: Void = follow(link.statuses())
        async let again: Void = { for await _ in retried { await subscribe() } }()
        _ = await (events, statuses, again)
        link.send(.with { $0.unsubscribe = .with { $0.topic = topic } })
        appLog.info("session page lets go of \(self.ref.sessionID, privacy: .public)")
    }

    /// Subscribes again after an error.
    func retry() {
        error = nil
        retries?.yield()
    }

    private func pump(_ events: AsyncStream<Envelope>) async {
        for await ev in events { handle(ev) }
    }

    private func follow(_ statuses: AsyncStream<LinkStatus>) async {
        for await st in statuses where st.isOnline { await subscribe() }
    }

    /// The subscription: back after a drop, from where the page is, so
    /// the hub sends what changed rather than the latest turns again
    /// (docs/protocol.md §6.2, F14).
    private var resume: Bonfire_V1_Subscribe {
        .with {
            $0.topic = topic
            $0.lazyImages = true
            if loaded && !history.isEmpty, let last = turns.map(\.seqTo).max(), last > 0 {
                $0.since = last
                $0.history = history
            }
        }
    }

    private func subscribe() async {
        // A session that was just started may not have reached the hub yet.
        for attempt in 0..<20 {
            do {
                let before = snapshots
                _ = try await link.call(.with { $0.subscribe = resume })
                appLog.info("subscribed to \(self.ref.sessionID, privacy: .public)")
                if await snapshotCame(after: before) {
                    await markSeen()
                    return
                }
                // The hub sends the snapshot before its reply; once more, then
                // say so rather than spin.
                appLog.error("no snapshot for \(self.ref.sessionID, privacy: .public); subscribing again")
                let again = snapshots
                _ = try await link.call(.with { $0.subscribe = resume })
                if await snapshotCame(after: again) {
                    await markSeen()
                    return
                }
                appLog.error("still no snapshot for \(self.ref.sessionID, privacy: .public)")
                throw HubError(code: "no_snapshot", message: "收不到这个会话的内容，点一下重试")
            } catch let e as HubError where e.code == "not_found" && attempt < 19 {
                try? await Task.sleep(for: .seconds(1))
            } catch {
                self.error = plainReason(error).map { "没取到这个会话：\($0)" } ?? "没取到这个会话，点右边重试"
                loaded = true
                return
            }
        }
    }

    /// Waits a little for a snapshot newer than the count given.
    private func snapshotCame(after count: Int) async -> Bool {
        let deadline = ContinuousClock.now + Self.snapshotWait
        while snapshots == count && ContinuousClock.now < deadline && !Task.isCancelled {
            try? await Task.sleep(for: .milliseconds(200))
        }
        return snapshots > count
    }

    private func mine(_ r: SessionRef) -> Bool { r.key == ref.key }

    func handle(_ ev: Envelope) {
        switch ev.body {
        case .sessionSnapshot(let s) where mine(s.session):
            history = s.history
            if s.rewritten {
                items = [:]
                matchedEntryKeys = []
                for i in outgoing.indices { outgoing[i].sawRewriteSinceSend = true }
            }
            turns = merge(s.rewritten || !loaded ? [] : turns, s.turns)
            SessionToolCountStore.shared.record(key: ref.key, turns: turns)
            SessionTranscriptCache.shared.record(key: ref.key, turns: turns, items: items)
            liveTail = "" // the hub sends what is being written after the snapshot
            suggestion = ""
            loaded = true
            error = nil
            snapshots += 1
            prunePending()
            reconcileTranscript()
            rescheduleConfirmedExpiry()
            appLog.info("snapshot of \(self.ref.sessionID, privacy: .public): \(s.turns.count, privacy: .public) turns")
        case .sessionItems(let s) where mine(s.session):
            for i in s.items { items[i.seq] = i }
            SessionTranscriptCache.shared.record(key: ref.key, turns: turns, items: items)
            reconcileTranscript()
        case .turnUpdate(let u) where mine(u.session):
            turns = merge(turns, u.turns)
            SessionToolCountStore.shared.record(key: ref.key, turns: turns)
            SessionTranscriptCache.shared.record(key: ref.key, turns: turns, items: items)
            prunePending()
            reconcileTranscript()
            rescheduleConfirmedExpiry()
        case .liveTail(let t) where mine(t.session):
            liveTail = t.text
            suggestion = t.suggestion
        default:
            break
        }
    }

    /// Matches local outgoing bubbles against arriving transcript entries and swaps
    /// matched bubbles out in place so both never appear together.
    func reconcileTranscript() {
        guard !outgoing.isEmpty else { return }
        let entries = OutgoingMatcher.extractEntries(turns: turns, items: items)
        let result = OutgoingMatcher.reconcileTranscript(
            outgoing: outgoing,
            entries: entries,
            alreadyClaimed: matchedEntryKeys
        )
        matchedEntryKeys.formUnion(result.newlyClaimed)
        guard !result.matchedIDs.isEmpty else { return }
        for id in result.matchedIDs { cancelSendingTimer(for: id) }
        outgoing.removeAll { result.matchedIDs.contains($0.id) }
        rescheduleConfirmedExpiry()
    }

    /// Reconciles local outgoing bubbles against `SessionSummary.queued` (for
    /// agents like Claude whose queue is pushed by the hub). Returns the IDs
    /// that transitioned into the hub-managed queue.
    @discardableResult
    func reconcileQueued(_ queuedTexts: [String]) -> Set<UUID> {
        guard !outgoing.isEmpty else { return [] }
        let matched = OutgoingMatcher.reconcileQueued(outgoing: outgoing, queuedTexts: queuedTexts)
        guard !matched.isEmpty else { return [] }
        for id in matched { cancelSendingTimer(for: id) }
        outgoing.removeAll { matched.contains($0.id) }
        rescheduleConfirmedExpiry()
        return matched
    }

    private func rescheduleConfirmedExpiry() {
        let workingNow = isEffectivelyWorking
        OutgoingMatcher.syncConfirmedIdleTimers(in: &outgoing, working: workingNow, at: now())
        let target = OutgoingMatcher.nextConfirmedExpiry(
            in: outgoing,
            working: workingNow,
            timeout: confirmedIdleTimeout
        )
        guard let target else {
            confirmedExpiryTask?.cancel()
            confirmedExpiryTask = nil
            scheduledConfirmedDeadline = nil
            return
        }
        if target == scheduledConfirmedDeadline, confirmedExpiryTask != nil {
            return
        }
        confirmedExpiryTask?.cancel()
        scheduledConfirmedDeadline = target
        confirmedExpiryTask = Task { [weak self] in
            await self?.runConfirmedExpiryLoop()
        }
    }

    private func runConfirmedExpiryLoop() async {
        while !Task.isCancelled {
            let workingNow = isEffectivelyWorking
            let expired = OutgoingMatcher.expiredConfirmedIDs(
                in: outgoing,
                working: workingNow,
                at: now(),
                timeout: confirmedIdleTimeout
            )
            if !expired.isEmpty {
                for id in expired { cancelSendingTimer(for: id) }
                outgoing.removeAll { expired.contains($0.id) }
            }
            guard let nextDeadline = OutgoingMatcher.nextConfirmedExpiry(
                in: outgoing,
                working: workingNow,
                timeout: confirmedIdleTimeout
            ) else {
                confirmedExpiryTask = nil
                scheduledConfirmedDeadline = nil
                return
            }
            scheduledConfirmedDeadline = nextDeadline
            let delay = nextDeadline.timeIntervalSince(now())
            if delay > 0 {
                try? await sleepFor(.seconds(delay))
                guard !Task.isCancelled else { return }
            }
        }
    }

    private func startSendingTimer(for id: UUID) {
        sendingTimers[id]?.cancel()
        let delay = sendingNoticeDelay
        sendingTimers[id] = Task { [weak self] in
            try? await Task.sleep(for: delay)
            guard !Task.isCancelled, let self else { return }
            self.sendingTimers[id] = nil
            guard let idx = self.outgoing.firstIndex(where: { $0.id == id }),
                  case .sending(showLabel: false) = self.outgoing[idx].phase else { return }
            self.outgoing[idx].phase = .sending(showLabel: true)
        }
    }

    private func cancelSendingTimer(for id: UUID) {
        sendingTimers[id]?.cancel()
        sendingTimers[id] = nil
    }

    /// Shows a message as queued until a turn has it.
    func notePending(_ text: String) {
        let t = text.trimmingCharacters(in: .whitespacesAndNewlines)
        if !t.isEmpty { pending.append(t) }
    }

    /// Forgets what is still queued: the agent stopped without taking it.
    func dropPending() { pending = [] }

    /// Forgets one queued message: taken back out of the agent's queue.
    func forgetPending(_ text: String) {
        if let i = pending.firstIndex(of: text) { pending.remove(at: i) }
    }

    private func prunePending() {
        guard !pending.isEmpty else { return }
        let seen = Set(turns.suffix(3).flatMap { [$0.prompt] + $0.interjections }.map { $0.trimmingCharacters(in: .whitespacesAndNewlines) })
        pending.removeAll { seen.contains($0) }
    }

    /// Upserts turns by id and keeps them in order.
    private func merge(_ old: [Turn], _ new: [Turn]) -> [Turn] {
        if new.isEmpty { return old }
        var byID: [String: Turn] = [:]
        for t in old { byID[t.turnID] = t }
        for t in new { byID[t.turnID] = t }
        return byID.values.sorted { $0.seqFrom < $1.seqFrom }
    }

    /// Loads the page of turns before the oldest one shown.
    func loadEarlier() async {
        guard let first = turns.first,
              let r = try? await link.call(.with {
                  $0.turnsPageRequest = .with { $0.session = ref; $0.beforeTurnID = first.turnID; $0.limit = 20 }
              }),
              case .turnsPage(let page) = r.body
        else { return }
        turns = merge(turns, page.turns)
        SessionToolCountStore.shared.record(key: ref.key, turns: turns)
        SessionTranscriptCache.shared.record(key: ref.key, turns: turns, items: items)
        hasEarlier = page.hasMore_p
    }

    /// Loads the items in a range (when a turn's work is opened).
    func loadItems(from seqFrom: UInt64, to seqTo: UInt64) async {
        #if DEBUG
        if demo { return }
        #endif
        if (seqFrom...max(seqFrom, seqTo)).allSatisfy({ items[$0] != nil }) { return }
        var from = seqFrom
        while from <= seqTo {
            guard let r = try? await link.call(.with {
                $0.itemsRequest = .with { $0.session = ref; $0.seqFrom = from; $0.seqTo = seqTo; $0.lazyImages = true }
            }), case .itemsPage(let page) = r.body, let last = page.items.last else { return }
            for i in page.items { items[i.seq] = i }
            SessionTranscriptCache.shared.record(key: ref.key, turns: turns, items: items)
            from = last.seq + 1
            if !page.moreAfter { return }
        }
    }

    /// Where this session's files come from.
    var blobSource: BlobSource { BlobSource(link: link, session: ref.key) }

    /// Sends a file to the session's machine, ahead of the message it goes
    /// with.
    func upload(_ f: OutgoingFile) async throws -> Attachment {
        if f.size > Files.limit(for: f.mime) { throw HubError(code: "too_large", message: "文件太大了") }
        return try await Files.shared.upload(link, session: ref.key, file: f.url, name: f.name, mime: f.mime) { f.progress = $0 }
    }

    func send(_ text: String, attachments: [Attachment] = [], msgID: String, clearDraft: String = "", retryOf: String = "", sendAnyway: Bool = false, delivery: String = "") async -> SendOutcome {
        #if DEBUG
        if demo {
            return await demoSendOutcome(text, msgID: msgID, retryOf: retryOf, sendAnyway: sendAnyway)
        }
        #endif
        do {
            let req = Bonfire_V1_SendMessage.with {
                $0.session = ref
                $0.text = text
                $0.attachments = attachments
                $0.clientMsgID = msgID
                $0.clearDraft_p = clearDraft
                if !delivery.isEmpty { $0.delivery = delivery }
                if !retryOf.isEmpty { $0.retryOf = retryOf }
                if sendAnyway { $0.sendAnyway = true }
            }
            let r: Envelope
            if let sendTransport {
                r = try await sendTransport(req)
            } else {
                r = try await link.call(.with { $0.sendMessage = req })
            }
            if case .sendResult(let res) = r.body {
                if res.delivery == .unknown { return .unknown(retryable: false, refusal: nil) }
                if res.delivery == .none { return .failed("没发出去") }
            }
            return .sent
        } catch let e as HubError {
            if let d = e.detail, case .refusal(let refusal)? = d.detail {
                if refusal.delivery == .unknown {
                    let retryable = refusal.refusal == .notSubmitted || refusal.refusal == .notConfirmed
                    return .unknown(retryable: retryable, refusal: refusal)
                }
                return .refused(refusal, refusalText(refusal))
            }
            if e.inFlight {
                return .unknown(retryable: false, refusal: nil)
            }
            return .failed(e.message.isEmpty ? e.code : e.message)
        } catch {
            return .failed(failure("没发出去", error))
        }
    }

    /// Creates a local outgoing bubble immediately and returns its identifier;
    /// `performOutgoing` completes the RPC and transitions the bubble state.
    @discardableResult
    func beginOutgoing(
        _ text: String,
        attachments: [Attachment] = [],
        msgID: String,
        queuedTexts: [String] = []
    ) -> UUID {
        let id = UUID()
        let entries = Set(OutgoingMatcher.extractEntries(turns: turns, items: items).map(\.key))
        let baseSeq = max(turns.map(\.seqTo).max() ?? 0, items.keys.max() ?? 0)
        let norm = OutgoingMatcher.normalize(text)
        let baselineQueued = norm.isEmpty ? 0 : queuedTexts.count { OutgoingMatcher.normalize($0) == norm }
        let msg = OutgoingMessage(
            id: id,
            originalMsgID: msgID,
            latestMsgID: msgID,
            text: text,
            attachments: attachments,
            createdAtMs: nowMs(),
            phase: .sending(showLabel: false),
            baselineSeq: baseSeq,
            knownEntries: entries,
            wasLoadedAtSend: loaded,
            baselineQueuedMatches: baselineQueued
        )
        outgoing.append(msg)
        startSendingTimer(for: id)
        return id
    }

    /// Runs the `SendMessage` RPC for an outgoing bubble created by `beginOutgoing`.
    func performOutgoing(
        id: UUID,
        clearDraft: String = "",
        sendAnyway: Bool = false,
        delivery: String = "",
        queuedTexts: @escaping () -> [String] = { [] },
        isWorking: (() -> Bool)? = nil,
        agent: @escaping () -> String = { "" },
        onSent: @escaping () -> Void = {},
        onRefused: @escaping (Bonfire_V1_SendRefusal, String) -> Void = { _, _ in },
        onFailed: @escaping (String) -> Void = { _ in },
        onUnknown: @escaping () -> Void = {}
    ) async {
        guard let initial = outgoing.first(where: { $0.id == id }) else { return }
        let outcome = await send(initial.text, attachments: initial.attachments, msgID: initial.latestMsgID, clearDraft: clearDraft, sendAnyway: sendAnyway, delivery: delivery)
        cancelSendingTimer(for: id)
        applySendOutcome(
            outcome,
            for: id,
            removeOnDefinitiveFailure: true,
            queuedTexts: queuedTexts,
            isWorking: isWorking,
            agent: agent,
            onSent: onSent,
            onRefused: onRefused,
            onFailed: onFailed,
            onUnknown: onUnknown
        )
    }

    /// Retries an `.unsure` bubble in place with a fresh `clientMsgID` and
    /// `retryOf = originalMsgID`, guarding against concurrent double taps.
    func retryOutgoing(
        id: UUID,
        clearDraft: String = "",
        sendAnyway: Bool = false,
        queuedTexts: @escaping () -> [String] = { [] },
        isWorking: (() -> Bool)? = nil,
        agent: @escaping () -> String = { "" },
        onSent: @escaping () -> Void = {},
        onRefused: @escaping (Bonfire_V1_SendRefusal, String) -> Void = { _, _ in },
        onFailed: @escaping (String) -> Void = { _ in },
        onUnknown: @escaping () -> Void = {}
    ) async {
        guard let idx = outgoing.firstIndex(where: { $0.id == id }),
              case .unsure(retrying: false) = outgoing[idx].phase else { return }
        let retryMsgID = UUID().uuidString
        let snapshot = outgoing[idx]
        outgoing[idx].latestMsgID = retryMsgID
        outgoing[idx].phase = .unsure(retrying: true)

        let outcome = await send(
            snapshot.text,
            attachments: snapshot.attachments,
            msgID: retryMsgID,
            clearDraft: clearDraft,
            retryOf: snapshot.originalMsgID,
            sendAnyway: sendAnyway
        )
        applySendOutcome(
            outcome,
            for: id,
            removeOnDefinitiveFailure: false,
            queuedTexts: queuedTexts,
            isWorking: isWorking,
            agent: agent,
            onSent: onSent,
            onRefused: onRefused,
            onFailed: onFailed,
            onUnknown: onUnknown
        )
    }

    private func applySendOutcome(
        _ outcome: SendOutcome,
        for id: UUID,
        removeOnDefinitiveFailure: Bool,
        queuedTexts: () -> [String],
        isWorking: (() -> Bool)?,
        agent: () -> String,
        onSent: () -> Void,
        onRefused: (Bonfire_V1_SendRefusal, String) -> Void,
        onFailed: (String) -> Void,
        onUnknown: () -> Void
    ) {
        guard let idx = outgoing.firstIndex(where: { $0.id == id }) else {
            // Transcript or queue already absorbed this message while in flight.
            if case .sent = outcome { onSent() }
            return
        }
        switch outcome {
        case .sent:
            let claimedByQueue = reconcileQueued(queuedTexts())
            if claimedByQueue.contains(id) {
                onSent()
                return
            }
            let workingAtAck = isWorking?() ?? isEffectivelyWorking
            let trimmed = outgoing[idx].text.trimmingCharacters(in: .whitespacesAndNewlines)
            if workingAtAck && agent() != "claude" && !trimmed.isEmpty {
                let text = outgoing[idx].text
                outgoing.remove(at: idx)
                notePending(text)
                rescheduleConfirmedExpiry()
                onSent()
            } else {
                outgoing[idx].phase = .confirmed
                outgoing[idx].confirmedIdleSince = workingAtAck ? nil : now()
                if explicitWorking == nil, workingAtAck {
                    explicitWorking = true
                }
                rescheduleConfirmedExpiry()
                onSent()
            }
        case .unknown(let retryable, _):
            outgoing[idx].phase = retryable ? .unsure(retrying: false) : .plainUnknown
            outgoing[idx].confirmedIdleSince = nil
            rescheduleConfirmedExpiry()
            onUnknown()
        case .refused(let refusal, let message):
            if removeOnDefinitiveFailure {
                outgoing.remove(at: idx)
            } else {
                // Earlier attempt already returned delivery UNKNOWN, so keep the
                // unsure bubble intact instead of dropping it back as never sent.
                outgoing[idx].phase = .unsure(retrying: false)
            }
            rescheduleConfirmedExpiry()
            onRefused(refusal, message)
        case .failed(let message):
            if removeOnDefinitiveFailure {
                outgoing.remove(at: idx)
            } else {
                outgoing[idx].phase = .unsure(retrying: false)
            }
            rescheduleConfirmedExpiry()
            onFailed(message)
        }
    }

    /// Nil on success, else why not.
    func interrupt() async -> String? {
        do {
            _ = try await link.call(.with { $0.interrupt = .with { $0.session = ref } })
            return nil
        } catch {
            return reason(error)
        }
    }

    /// Changes the thinking effort or the model for this session only. Nil
    /// on success, else why not.
    func setOptions(effort: String = "", model: String = "", permissionMode: String = "") async -> String? {
        #if DEBUG
        if demo { return nil }
        #endif
        return await act(.with {
            $0.setSessionOptions = .with { $0.session = ref; $0.effort = effort; $0.model = model; $0.permissionMode = permissionMode }
        })
    }

    /// Asks the agent to compact its context.
    func compact() async -> String? {
        await act(.with { $0.compact = .with { $0.session = ref } })
    }

    /// Ends the session: the agent exits on its own, and with closePane its
    /// pane closes once it is gone. It then reports not_running.
    func endSession(closePane: Bool) async -> String? {
        await act(.with { $0.endSession = .with { $0.session = ref; $0.closePane = closePane } })
    }

    /// Resumes an ended session: runs the agent again with --resume, same
    /// conversation, in a fresh pane. The session comes back under this key.
    func resume(cwd: String, launcher: String, workspace: String, model: String = "", permissionMode: String = "") async -> String? {
        await act(Hubs.resumeEnvelope(
            ref: ref,
            cwd: cwd,
            launcher: launcher,
            workspace: workspace,
            model: model,
            permissionMode: permissionMode
        ))
    }

    /// Ends the session and resumes it with a model the agent was started
    /// without (ModelOption.relaunch), in the same permission mode.
    func relaunch(_ s: SessionSummary, model: String) async -> String? {
        if let e = await endSession(closePane: true) { return e }
        return await resume(cwd: s.cwd, launcher: s.launcher, workspace: s.workspaceName, model: model, permissionMode: s.permissionMode)
    }

    /// The models the agent offers, or why not.
    func listModels() async -> ([Bonfire_V1_ModelOption], String?) {
        #if DEBUG
        if demo {
            let isCodex = ref.sessionID.hasPrefix("codex:")
            let demoModels: [Bonfire_V1_ModelOption] = isCodex
                ? [
                    .with { $0.label = "gpt-5.4"; $0.description_p = "默认模型"; $0.current = true },
                    .with { $0.label = "gpt-5.4-mini"; $0.description_p = "轻量快速" },
                ]
                : [
                    .with { $0.label = "claude-opus-5-5"; $0.description_p = "复杂任务"; $0.current = true },
                    .with { $0.label = "claude-sonnet-5-5"; $0.description_p = "日常开发" },
                    .with { $0.label = "claude-haiku-5-5"; $0.description_p = "极速响应" },
                ]
            return (demoModels, nil)
        }
        #endif
        do {
            let r = try await link.call(.with { $0.listModels = .with { $0.session = ref } })
            if case .modelList(let l) = r.body { return (l.models, nil) }
            return ([], nil)
        } catch {
            return ([], reason(error))
        }
    }

    /// What the session's directory changed, as git sees it (docs/features.md §3.6), or why not.
    func listChanges() async -> (Bonfire_V1_ChangeList?, String?) {
        #if DEBUG
        if demo { return (DemoFleet.changes(ref.key), nil) }
        #endif
        do {
            let r = try await link.call(.with { $0.listChanges = .with { $0.session = ref } }, timeout: .seconds(30))
            if case .changeList(let l) = r.body { return (l, nil) }
            return (nil, nil)
        } catch {
            return (nil, reason(error))
        }
    }

    /// Files of the session's directory whose path has query, for "@" (docs/ui-polish.md U7).
    func listFiles(_ query: String) async -> [String] {
        guard let r = try? await link.call(.with { $0.listFiles = .with { $0.session = ref; $0.query = query } }),
              case .fileList(let l) = r.body else { return [] }
        return l.paths
    }

    /// The slash commands to offer, asked for once (docs/features.md §3.7).
    private(set) var commands: [Bonfire_V1_CommandOption]?
    @ObservationIgnored private var askingCommands = false

    func loadCommands() async {
        guard commands == nil, !askingCommands else { return }
        askingCommands = true
        defer { askingCommands = false }
        if let r = try? await link.call(.with { $0.listCommands = .with { $0.session = ref } }), case .commandList(let l) = r.body {
            commands = l.commands
        }
    }

    /// Back to the computer (docs/architecture.md §8.6): lets go of its
    /// terminal, hands the cards back to it, and herdr there shows the
    /// pane. What was done, or why not.
    func returnToComputer() async -> (done: Bonfire_V1_ReturnedToComputer?, error: String?) {
        do {
            let r = try await link.call(.with { $0.returnToComputer = .with { $0.session = ref; $0.focus = true } })
            return (r.returnedToComputer, nil)
        } catch {
            return (nil, reason(error))
        }
    }

    /// Hands the queued messages to the agent now, or takes one back out of
    /// the queue; a taken one comes back in full (docs/protocol.md §6.5).
    func queueAction(_ kind: Bonfire_V1_QueueActionKind, index: Int, text: String) async -> (text: String?, error: String?) {
        do {
            let r = try await link.call(.with {
                $0.queueAction = .with { $0.session = ref; $0.action = kind; $0.index = UInt32(index); $0.text = text }
            })
            return (r.queueActionResult.text, nil)
        } catch let e as HubError where e.code == "not_found" {
            return (nil, "那条已经不在排队了")
        } catch let e as HubError where e.code == "invalid" && kind == .withdraw {
            // Pi: another queued message was typed on the computer; queuing
            // it again would lose it.
            return (nil, "排队里还有电脑上打的消息，没法只撤这一条")
        } catch {
            return (nil, reason(error))
        }
    }

    /// Stops what the agent runs in the background: one task, or all of
    /// them where the agent can only do that (docs/protocol.md §6.7).
    func stopBackground(_ toolUseID: String, all: Bool) async -> String? {
        do {
            _ = try await link.call(.with {
                $0.stopBackgroundTask = .with { $0.session = ref; $0.toolUseID = toolUseID; $0.all = all }
            })
            return nil
        } catch let e as HubError where e.code == "not_found" {
            return "后台任务已结束"
        } catch {
            return reason(error)
        }
    }

    /// Goes back to before one of the user's messages (docs/protocol.md §6.6).
    func rewind(_ t: Turn, skip: Int, restoreCode: Bool) async -> (done: Bonfire_V1_Rewound?, error: String?) {
        do {
            let r = try await link.call(.with {
                $0.rewind = .with {
                    $0.session = ref; $0.prompt = t.prompt; $0.skip = UInt32(skip); $0.restoreCode = restoreCode; $0.turnID = t.turnID
                }
            }, timeout: .seconds(100))
            return (r.rewound, nil)
        } catch let e as HubError where e.code == "not_found" {
            return (nil, "agent 的列表里找不到这句话")
        } catch {
            return (nil, reason(error))
        }
    }

    private func act(_ req: Envelope) async -> String? {
        do {
            _ = try await link.call(req)
            return nil
        } catch {
            return reason(error)
        }
    }

    private func reason(_ error: Error) -> String {
        guard let e = error as? HubError else { return plainReason(error) ?? "再试一次" }
        if let d = e.detail, case .refusal(let r)? = d.detail { return refusalText(r) }
        if e.code == "unsupported" { return "这个 agent 还不能在手机上改" }
        if e.code == "invalid" { return "这个会话没有这个选项" }
        if e.code == "env_offline" { return "那台电脑离线了" }
        return e.message.isEmpty ? e.code : e.message
    }

    /// Only with the app in front: the page stays open in the background,
    /// and a turn ending there was not seen, nor its notification (F11).
    func markSeen() async {
        guard UIApplication.shared.applicationState == .active else { return }
        _ = try? await link.call(.with { $0.markSeen = .with { $0.session = ref } })
    }
}

func refusalText(_ r: Bonfire_V1_SendRefusal) -> String {
    switch r.refusal {
    case .dialogOpen:
        r.screenUnrecognized ? "认不出终端现在的画面，可能有菜单或对话框开着" : "终端里有对话框挡着，先处理它"
    case .inputDraft: "电脑上的输入框里有没发出去的字"
    case .paneUnverified: "暂时无法确认窗格。修改 thread-id 设置后，请重启已打开的 Codex。"
    case .paneChanged: "那个窗格里已经换成别的程序或会话了"
    case .sessionOffline: "agent 没在运行"
    case .envOffline: "那台电脑离线了"
    case .busy: "Agent 正在工作，等这一轮做完"
    case .notConfirmed: "没改成，去终端看看"
    case .notSubmitted: "可能没发出去，去终端看看"
    case .pinned: "电脑上用环境变量 CLAUDE_CODE_EFFORT_LEVEL 定了强度，在这里改不了"
    case .openElsewhere: "这个会话已经在电脑上的窗格里开着"
    default: "没发出去"
    }
}
