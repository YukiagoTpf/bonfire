import Foundation

/// Delivery phase of a local outgoing user bubble (docs/protocol.md §8.1).
enum OutgoingPhase: Equatable, Sendable {
    /// Send RPC is in flight. `showLabel` stays false for 0.6 s so fast sends
    /// show nothing, then flips to true to show muted 「发送中」.
    case sending(showLabel: Bool)
    /// Daemon confirmed delivery (`YES`). No status line; bubble remains solid
    /// until the matching transcript item arrives.
    case confirmed
    /// Delivery unknown with `.notSubmitted` or `.notConfirmed`.
    /// Shows warning 「可能没发出去」 + 「重发」 + 「看终端」.
    case unsure(retrying: Bool)
    /// Delivery unknown without a retryable refusal (timeout, disconnect,
    /// mid-write failure, or old daemon). Shows warning
    /// 「可能已经发出去了，先看看对话里有没有」 + 「看终端」.
    case plainUnknown
}

/// Identifies a user prompt or user interjection inside a transcript turn so
/// each transcript entry can be claimed at most once across duplicate texts.
enum TranscriptEntryKind: Hashable, Sendable {
    case prompt
    case interjection(Int)
}

struct TranscriptEntryKey: Hashable, Sendable {
    let turnID: String
    let kind: TranscriptEntryKind
}

/// A local user message rendered immediately on send before (or in case of
/// delivery uncertainty, instead of) the transcript item arriving.
struct OutgoingMessage: Identifiable, Equatable {
    let id: UUID
    let originalMsgID: String
    var latestMsgID: String
    let text: String
    let attachments: [Attachment]
    let createdAtMs: Int64
    var phase: OutgoingPhase
    /// Highest seq seen when this send began, to ignore earlier items on fallback.
    let baselineSeq: UInt64
    /// Transcript entries that already existed when this send began.
    let knownEntries: Set<TranscriptEntryKey>
    /// Whether the initial session snapshot had loaded when this send began.
    let wasLoadedAtSend: Bool
    /// Set if the transcript was rewritten (`SessionSnapshot.rewritten`) after send,
    /// which can reassign `turnID`s for older turns.
    var sawRewriteSinceSend: Bool = false
    /// How many matching entries `SessionSummary.queued` already held at send time.
    let baselineQueuedMatches: Int
    /// When this bubble started counting continuous not-working grace time
    /// while `.confirmed`, or `nil` when working or not confirmed.
    var confirmedIdleSince: Date? = nil

    var normalizedText: String { OutgoingMatcher.normalize(text) }
    var attachmentBlobIDs: [String] { attachments.map(\.blobID).filter { !$0.isEmpty } }
}

/// Normalized user entry extracted from transcript turns and raw items.
struct TranscriptUserEntry: Equatable {
    let key: TranscriptEntryKey
    let seq: UInt64
    let timestampMs: Int64
    let text: String
    let attachmentBlobIDs: [String]
    let clientMsgID: String
    let isAbandoned: Bool

    var normalizedText: String { OutgoingMatcher.normalize(text) }
}

/// Pure reconciliation helpers for matching local outgoing bubbles against
/// arriving transcript entries and queued summaries (docs/protocol.md §8.1).
enum OutgoingMatcher {
    /// Collapses runs of whitespace and newlines to single spaces and trims ends.
    static func normalize(_ text: String) -> String {
        text.split(whereSeparator: { $0.isWhitespace || $0.isNewline })
            .joined(separator: " ")
    }

    /// Extracts user prompts and user interjections in chronological order,
    /// skipping team-originated entries (`Turn.fromTeam`, `teamInterjections`).
    static func extractEntries(turns: [Turn], items: [UInt64: Item]) -> [TranscriptUserEntry] {
        let sortedTurns = turns.sorted {
            if $0.seqFrom != $1.seqFrom { return $0.seqFrom < $1.seqFrom }
            return $0.turnID < $1.turnID
        }
        var out: [TranscriptUserEntry] = []
        for t in sortedTurns {
            if !t.fromTeam {
                let hasPromptText = !t.prompt.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                let blobs = t.promptAttachments.map(\.blobID).filter { !$0.isEmpty }
                if hasPromptText || !blobs.isEmpty {
                    let promptItem = findPromptItem(for: t, items: items, allowImageOnly: !hasPromptText)
                    out.append(TranscriptUserEntry(
                        key: TranscriptEntryKey(turnID: t.turnID, kind: .prompt),
                        seq: promptItem?.seq ?? t.seqFrom,
                        timestampMs: t.startedAtMs,
                        text: t.prompt,
                        attachmentBlobIDs: blobs,
                        clientMsgID: promptItem?.clientMsgID ?? "",
                        isAbandoned: t.abandoned
                    ))
                }
            }
            let teamIndexes = Set(t.teamInterjections.map(Int.init))
            let attachBySeq = Dictionary(grouping: t.interjectionAttachments, by: \.seq)
            let interjectionItems = t.interjectionSeqs.count == t.interjections.count
                ? nil
                : fallbackQueuedUserItems(for: t, items: items)
            var fallbackCursor = 0
            for (index, text) in t.interjections.enumerated() where !teamIndexes.contains(index) {
                let hasText = !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                let item: Item?
                let seq: UInt64
                if index < t.interjectionSeqs.count {
                    seq = t.interjectionSeqs[index]
                    item = items[seq]
                } else if let interjectionItems, fallbackCursor < interjectionItems.count {
                    item = interjectionItems[fallbackCursor]
                    seq = item?.seq ?? t.seqFrom
                    fallbackCursor += 1
                } else {
                    item = nil
                    seq = t.seqTo
                }
                let blobs = (seq > 0 ? attachBySeq[seq] : nil)?.map(\.blobID).filter { !$0.isEmpty } ?? []
                guard hasText || !blobs.isEmpty else { continue }
                out.append(TranscriptUserEntry(
                    key: TranscriptEntryKey(turnID: t.turnID, kind: .interjection(index)),
                    seq: seq,
                    timestampMs: item?.tsMs ?? t.startedAtMs,
                    text: text,
                    attachmentBlobIDs: blobs,
                    clientMsgID: item?.clientMsgID ?? "",
                    isAbandoned: t.abandoned
                ))
            }
        }
        return out
    }

    /// Matches outgoing bubbles against transcript entries in two passes:
    /// 1) Exact `clientMsgID` match (against `originalMsgID` or `latestMsgID`).
    /// 2) Whitespace-normalized text (or attachment blobs when text is empty),
    ///    claiming the first unmatched user entry after the send.
    /// Returns the indices of matched outgoing messages and the newly claimed keys.
    static func reconcileTranscript(
        outgoing: [OutgoingMessage],
        entries: [TranscriptUserEntry],
        alreadyClaimed: Set<TranscriptEntryKey>
    ) -> (matchedIDs: Set<UUID>, newlyClaimed: Set<TranscriptEntryKey>) {
        guard !outgoing.isEmpty, !entries.isEmpty else { return ([], []) }
        var claimed = alreadyClaimed
        var matched: Set<UUID> = []

        // Pass 1: authoritative clientMsgID matches take priority so an earlier
        // unsure bubble with identical text never steals a newer turn's item.
        for msg in outgoing {
            if let hit = entries.first(where: { entry in
                guard !claimed.contains(entry.key) else { return false }
                guard !entry.clientMsgID.isEmpty else { return false }
                return entry.clientMsgID == msg.originalMsgID || entry.clientMsgID == msg.latestMsgID
            }) {
                matched.insert(msg.id)
                claimed.insert(hit.key)
            }
        }

        // Pass 2: fallback by whitespace-normalized text (or attachments when empty),
        // claiming the first unmatched entry after the send.
        for msg in outgoing where !matched.contains(msg.id) {
            if let hit = entries.first(where: { entry in
                guard !claimed.contains(entry.key) else { return false }
                guard isEligibleFallback(entry, for: msg) else { return false }
                return textOrAttachmentsMatch(entry, msg)
            }) {
                matched.insert(msg.id)
                claimed.insert(hit.key)
            }
        }

        return (matched, claimed.subtracting(alreadyClaimed))
    }

    /// Matches outgoing bubbles against `SessionSummary.queued` (for agents like
    /// Claude whose queue is pushed by the hub). Claims only entries beyond the
    /// baseline count present at send time.
    static func reconcileQueued(outgoing: [OutgoingMessage], queuedTexts: [String]) -> Set<UUID> {
        guard !outgoing.isEmpty, !queuedTexts.isEmpty else { return [] }
        var totalByNorm: [String: Int] = [:]
        for q in queuedTexts {
            let norm = normalize(q)
            if !norm.isEmpty { totalByNorm[norm, default: 0] += 1 }
        }
        var claimedByNorm: [String: Int] = [:]
        var matched: Set<UUID> = []
        // Pass 1: let in-flight/confirmed sends claim newly queued entries first
        // so an earlier unsure bubble with identical text does not steal them.
        for msg in outgoing {
            switch msg.phase {
            case .sending, .confirmed: break
            case .unsure, .plainUnknown: continue
            }
            let norm = msg.normalizedText
            guard !norm.isEmpty else { continue }
            let available = totalByNorm[norm, default: 0]
            let used = claimedByNorm[norm, default: 0]
            if available > msg.baselineQueuedMatches + used {
                matched.insert(msg.id)
                claimedByNorm[norm, default: 0] += 1
            }
        }
        // Pass 2: remaining unsure/plainUnknown bubbles can still yield if a new
        // matching queued entry arrives later.
        for msg in outgoing where !matched.contains(msg.id) {
            let norm = msg.normalizedText
            guard !norm.isEmpty else { continue }
            let available = totalByNorm[norm, default: 0]
            let used = claimedByNorm[norm, default: 0]
            if available > msg.baselineQueuedMatches + used {
                matched.insert(msg.id)
                claimedByNorm[norm, default: 0] += 1
            }
        }
        return matched
    }

    static let confirmedIdleTimeout: TimeInterval = 20

    /// Updates `confirmedIdleSince` across `.confirmed` bubbles: cleared while
    /// working, stamped with `now` when not working if unset, and cleared for
    /// all other phases.
    static func syncConfirmedIdleTimers(in outgoing: inout [OutgoingMessage], working: Bool, at now: Date) {
        for i in outgoing.indices {
            if case .confirmed = outgoing[i].phase {
                if working {
                    outgoing[i].confirmedIdleSince = nil
                } else if outgoing[i].confirmedIdleSince == nil {
                    outgoing[i].confirmedIdleSince = now
                }
            } else {
                outgoing[i].confirmedIdleSince = nil
            }
        }
    }

    /// Returns IDs of unmatched `.confirmed` bubbles whose continuous not-working
    /// window has reached `timeout`. Never expires `.sending`, `.unsure`, or `.plainUnknown`.
    static func expiredConfirmedIDs(
        in outgoing: [OutgoingMessage],
        working: Bool,
        at now: Date,
        timeout: TimeInterval = confirmedIdleTimeout
    ) -> Set<UUID> {
        guard !working else { return [] }
        var expired: Set<UUID> = []
        for msg in outgoing {
            guard case .confirmed = msg.phase, let idleSince = msg.confirmedIdleSince else { continue }
            if now.timeIntervalSince(idleSince) >= timeout {
                expired.insert(msg.id)
            }
        }
        return expired
    }

    /// Earliest expiry deadline among pending `.confirmed` bubbles while not working.
    static func nextConfirmedExpiry(
        in outgoing: [OutgoingMessage],
        working: Bool,
        timeout: TimeInterval = confirmedIdleTimeout
    ) -> Date? {
        guard !working else { return nil }
        var earliest: Date?
        for msg in outgoing {
            guard case .confirmed = msg.phase, let idleSince = msg.confirmedIdleSince else { continue }
            let deadline = idleSince.addingTimeInterval(timeout)
            if let current = earliest {
                if deadline < current { earliest = deadline }
            } else {
                earliest = deadline
            }
        }
        return earliest
    }

    private static func isEligibleFallback(_ entry: TranscriptUserEntry, for msg: OutgoingMessage) -> Bool {
        if entry.isAbandoned {
            // Only remove confirmed/in-flight bubbles on abandoned turns without
            // clientMsgID, never an unsure bubble unless clientMsgID matched.
            switch msg.phase {
            case .confirmed, .sending: break
            case .unsure, .plainUnknown: return false
            }
        }
        if msg.knownEntries.contains(entry.key) { return false }
        if entry.seq > 0 && msg.baselineSeq > 0 && entry.seq <= msg.baselineSeq { return false }
        if !msg.wasLoadedAtSend || msg.sawRewriteSinceSend {
            // Snapshot hadn't arrived yet or turn IDs were rewritten: require
            // timestamp at/after send (with 5 s clock skew allowance) or newer seq.
            if entry.timestampMs > 0 {
                return entry.timestampMs >= msg.createdAtMs - 5_000
            }
            return entry.seq > msg.baselineSeq && msg.baselineSeq > 0
        }
        return true
    }

    private static func textOrAttachmentsMatch(_ entry: TranscriptUserEntry, _ msg: OutgoingMessage) -> Bool {
        let msgNorm = msg.normalizedText
        let entryNorm = entry.normalizedText
        if !msgNorm.isEmpty {
            return entryNorm == msgNorm
        }
        guard entryNorm.isEmpty, !msg.attachmentBlobIDs.isEmpty else { return false }
        return Set(entry.attachmentBlobIDs).isSuperset(of: msg.attachmentBlobIDs)
    }

    private static func findPromptItem(for turn: Turn, items: [UInt64: Item], allowImageOnly: Bool) -> Item? {
        if turn.seqFrom > 0, let first = items[turn.seqFrom], first.role == .user,
           first.kind == .text || (allowImageOnly && first.kind == .image) {
            return first
        }
        guard turn.seqFrom > 0, turn.seqTo >= turn.seqFrom, !items.isEmpty else { return nil }
        for seq in turn.seqFrom...turn.seqTo {
            guard let item = items[seq] else { continue }
            if item.role == .user && !item.queued && (item.kind == .text || (allowImageOnly && item.kind == .image)) {
                return item
            }
            if item.role == .assistant { break }
        }
        return nil
    }

    private static func fallbackQueuedUserItems(for turn: Turn, items: [UInt64: Item]) -> [Item] {
        guard turn.seqFrom > 0, turn.seqTo >= turn.seqFrom, !items.isEmpty else { return [] }
        var found: [Item] = []
        for seq in turn.seqFrom...turn.seqTo {
            if let item = items[seq], item.role == .user, item.kind == .text, item.queued {
                found.append(item)
            }
        }
        return found
    }
}
