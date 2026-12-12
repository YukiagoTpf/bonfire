import Foundation

// The Fire Keeper's page as a chat (docs/layout.md 12.4): the same turns as any
// session, drawn as bubbles. No turn blocks, time ranges or thinking; a
// turn's tools fold into one quiet line after its replies; a 「交给 X Smith」
// is a card of its own. What the page shows is worked out here, pure.

/// Who said it.
enum ChatSide: Equatable { case me, keeper }

/// A handoff the Fire Keeper drafted: to a project's Smith, with the words
/// it wrote. Until the protocol carries one, a turn's notice step labelled
/// "handoff" holds it as JSON.
struct ChatHandoff: Codable, Equatable, Identifiable {
    var id: String
    var project: String
    /// The machine's name, where the Smith runs or is to start.
    var machine: String
    var text: String
    /// Sent already, when (a hub's record); 0: a draft for the user to send.
    var sentAt: Int64 = 0
    /// Drafted for a Smith from a bubble's menu: the Firelink and machine
    /// id it runs on, so it goes there with several Firelinks. Nil: one
    /// the Fire Keeper wrote, on its own Firelink, the machine by name.
    var hubId: String? = nil
    var machineId: String? = nil
    var projectId: String? = nil

    static let label = "handoff"

    /// The running Smith it goes to in `fleet` (its Firelink's): by `project_id` when
    /// known, else the project's on that machine by name. One drafted for a Smith
    /// stays on that machine. Nil: one is to start there.
    func smithKey(in fleet: Fleet) -> String? {
        let keepers = fleet.sessions.values
            .filter { s in
                guard s.role == .keeper, s.hostStatus != .notRunning else { return false }
                if let projectId, !projectId.isEmpty { return s.projectID == projectId }
                return projectName(s) == project
            }
            .sorted { $0.ref.key < $1.ref.key }
        let here = keepers.first { s in machineId.map { s.ref.machineID == $0 } ?? (fleet.machines[s.ref.machineID]?.name == machine) }
        if machineId != nil { return here?.ref.key }
        return (here ?? keepers.first)?.ref.key
    }

    /// Legacy handoffs without a space id belong to the Fire Keeper's space.
    func belongs(to hub: String) -> Bool {
        hubId == nil || hubId == "" || hubId == hub
    }

    static func decode(_ step: Step, id: String) -> ChatHandoff? {
        guard step.kind == .notice, step.label == label, let data = step.text.data(using: .utf8),
              var h = try? JSONDecoder().decode(ChatHandoff.self, from: data) else { return nil }
        h.id = id
        return h
    }

    func encoded() -> String {
        (try? String(data: JSONEncoder().encode(self), encoding: .utf8)) ?? ""
    }
}

/// A protocol handoff from `SessionSummary.handoffs` mapped for the Fire Keeper
/// chat timeline (docs/layout.md §12.7).
struct ProtocolHandoff: Identifiable, Equatable {
    let id: String
    let projectId: String
    let projectName: String
    let text: String
    let state: Bonfire_V1_HandoffState
    let createdAtMs: Int64
    let error: String
    /// Full session key (`machine/env/session`) of the Smith when present.
    let smithKey: String?

    /// L1 `ConfirmHandoff` is idempotent on non-DRAFT and does not re-deliver FAILED;
    /// FAILED cards never offer a retry button (docs/layout.md §12.7).
    var showsRetry: Bool { false }

    /// Whether the user may tap 「发给 <项目> Smith」 on this card.
    func canConfirm(isOwner: Bool) -> Bool {
        isOwner && state == .draft
    }

    /// Whether a FAILED card offers 「去 <项目> Smith 看看」.
    var canCheckSmith: Bool {
        state == .failed && smithKey != nil
    }

    init(_ h: HubHandoff, projects: [String: HubProject]) {
        id = h.id
        projectId = h.projectID
        let resolved = projects[h.projectID]?.name.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        projectName = resolved.isEmpty ? h.projectID : resolved
        text = h.text
        state = h.state
        createdAtMs = h.createdAtMs
        error = h.error
        smithKey = h.hasSmith && !h.smith.sessionID.isEmpty ? h.smith.key : nil
    }
}

/// One thing on the chat page.
enum ChatItem: Identifiable, Equatable {
    /// 「今天」「昨天」「11/24 周一」, or 「14:32」 after a quiet while.
    case separator(id: String, text: String)
    case bubble(ChatBubble)
    /// The process steps of a finished turn, folded under its replies via `TurnProcess.chatFold`.
    case process(id: String, ProcessFold, range: ClosedRange<UInt64>?)
    case subagent(id: String, ProcessSubagent)
    /// A warning or error notice that stays outside the fold in place.
    case notice(id: String, label: String, text: String, tone: ProcessNoticeTone)
    case handoff(ChatHandoff)
    /// Protocol handoff from `SessionSummary.handoffs` (docs/layout.md §12.7).
    case protocolHandoff(ProtocolHandoff)
    /// The reply being written: what it does now, and the words so far.
    case streaming(id: String, doing: String, text: String)
    /// The user stopped the turn: 「已中断 · 14:32」 (ui-guidelines 9.7).
    case interrupted(id: String, at: Int64)

    var id: String {
        switch self {
        case .separator(let id, _), .process(let id, _, _), .subagent(let id, _), .notice(let id, _, _, _),
             .streaming(let id, _, _), .interrupted(let id, _):
            id
        case .bubble(let b): b.id
        case .handoff(let h): h.id
        case .protocolHandoff(let h): "ph-\(h.id)"
        }
    }

    var side: ChatSide? {
        switch self {
        case .bubble(let b): b.side
        case .process, .subagent, .notice, .handoff, .protocolHandoff, .streaming, .interrupted: .keeper
        case .separator: nil
        }
    }
}

struct ChatBubble: Identifiable, Equatable {
    let id: String
    let side: ChatSide
    let text: String
    /// When it was said: the long press's menu says it.
    let at: Int64
    /// First of a run from the same side: the Fire Keeper's has the avatar.
    var first = true
    /// Last of the run: more room after it.
    var last = true
    var attachments: [Attachment] = []

    /// Code, a table, a list or a heading: the bubble takes the width.
    var rich: Bool {
        text.contains("```") || text.contains("\n|") || text.hasPrefix("|") || text.contains("\n- ") || text.hasPrefix("- ")
            || text.contains("\n#") || text.hasPrefix("#")
    }
}

enum ChatItems {
    /// A quiet while that puts a time between messages of one day.
    static let gap: Int64 = 15 * 60_000
    /// Messages of one side closer than this run together.
    static let run: Int64 = 2 * 60_000

    /// The turns as chat. `live`: the words being written of the running
    /// turn, when the hub sends them apart. `items`: paged raw transcript items
    /// for step expansion. `sent`: handoffs sent from this device, by id, when.
    /// `handoffs`: protocol handoffs from `SessionSummary.handoffs` interleaved
    /// by `createdAtMs`. `waiting`: the session waits on the user, so no
    /// streaming spinner shows (ui-guidelines 9.7).
    static func build(_ turns: [Turn], live: String = "", items: [UInt64: Item] = [:], sent: [String: Int64] = [:],
                      handoffs: [ProtocolHandoff] = [], waiting: Bool = false, background: [BackgroundTask] = [],
                      now: Int64 = nowMs(), calendar: Calendar = .current) -> [ChatItem] {
        var out: [ChatItem] = []
        var lastAt: Int64 = 0
        let sortedHandoffs = handoffs.sorted {
            if $0.createdAtMs != $1.createdAtMs { return $0.createdAtMs < $1.createdAtMs }
            return $0.id < $1.id
        }
        var nextHandoff = 0
        func emitHandoffs(upTo cutoff: Int64) {
            while nextHandoff < sortedHandoffs.count && sortedHandoffs[nextHandoff].createdAtMs <= cutoff {
                let h = sortedHandoffs[nextHandoff]
                if h.createdAtMs > 0, let s = separator(h.createdAtMs, after: lastAt, now: now, calendar: calendar) {
                    out.append(.separator(id: "sep-ph-" + h.id, text: s))
                }
                if h.createdAtMs > 0 { lastAt = max(lastAt, h.createdAtMs) }
                out.append(.protocolHandoff(h))
                nextHandoff += 1
            }
        }
        for t in turns {
            let at = t.startedAtMs
            if at > 0 { emitHandoffs(upTo: at - 1) }
            if let s = separator(at, after: lastAt, now: now, calendar: calendar) {
                out.append(.separator(id: "sep-" + t.turnID, text: s))
            }
            if at > 0 { lastAt = at }
            // The user's words; a slash command is not a message.
            let prompt = t.prompt.trimmed
            if (!prompt.isEmpty && !prompt.hasPrefix("/")) || (prompt.isEmpty && !t.promptAttachments.isEmpty) {
                out.append(.bubble(ChatBubble(id: t.turnID + "-me", side: .me, text: prompt, at: at, attachments: t.promptAttachments)))
            }
            let teamInterjections = Set(t.teamInterjections.map(Int.init))
            let interjectionAttachments = Dictionary(grouping: t.interjectionAttachments, by: \.seq)
            for (i, w) in t.interjections.enumerated() where !teamInterjections.contains(i) {
                let seq = i < t.interjectionSeqs.count ? t.interjectionSeqs[i] : 0
                let files = seq > 0 ? (interjectionAttachments[seq] ?? []) : []
                if !w.trimmed.isEmpty || !files.isEmpty {
                    out.append(.bubble(ChatBubble(id: t.turnID + "-me\(i)", side: .me, text: w.trimmed, at: at, attachments: files)))
                }
            }
            let process = TurnProcess(turn: t, items: items, live: live, waiting: waiting, background: background)
            for block in process.blocks {
                if case .subagent(let row) = block.content {
                    out.append(.subagent(id: block.id, row))
                }
            }
            var words: [String] = []
            for (i, s) in t.steps.enumerated() {
                switch s.kind {
                case .text:
                    if !s.text.trimmed.isEmpty { words.append(s.text.trimmed) }
                    if t.state != .running, !s.text.trimmed.isEmpty {
                        out.append(.bubble(ChatBubble(id: "\(t.turnID)-k\(i)", side: .keeper, text: s.text.trimmed,
                                                      at: s.startedAtMs > 0 ? s.startedAtMs : at)))
                    }
                case .notice:
                    if var h = ChatHandoff.decode(s, id: "\(t.turnID)-h\(i)") {
                        // Put away without sending (「不发了」): gone.
                        if let when = sent[h.id], when < 0 { continue }
                        if let when = sent[h.id], h.sentAt == 0 { h.sentAt = when }
                        if t.state != .running { out.append(.handoff(h)) }
                    }
                default:
                    break
                }
            }
            if t.state == .running {
                let text = [words.joined(separator: "\n\n"), live].filter { !$0.isEmpty }.joined(separator: "\n\n")
                if !waiting {
                    let doing: String = {
                        if t.activity.isEmpty && t.activityKind == .unspecified {
                            return text.isEmpty ? "在想" : "正在写"
                        }
                        return process.activity?.label ?? activityLabel(t.activityKind, t.activity)
                    }()
                    out.append(.streaming(id: t.turnID + "-live", doing: doing, text: text))
                } else if !text.isEmpty {
                    out.append(.bubble(ChatBubble(id: t.turnID + "-live", side: .keeper, text: text, at: at)))
                }
                continue
            }
            // A turn from before steps: its answer, whole.
            if words.isEmpty, !t.answer.trimmed.isEmpty {
                out.append(.bubble(ChatBubble(id: t.turnID + "-k", side: .keeper, text: t.answer.trimmed, at: at)))
            }
            if t.state == .interrupted {
                out.append(.interrupted(id: t.turnID + "-interrupted", at: t.endedAtMs > 0 ? t.endedAtMs : at))
            }
            if let fold = process.chatFold {
                let range: ClosedRange<UInt64>? = t.seqFrom > 0 ? t.seqFrom...max(t.seqFrom, t.seqTo) : nil
                out.append(.process(id: t.turnID + "-process", fold, range: range))
            }
            for (i, block) in process.blocks.enumerated() {
                if case .notice(let step, let tone) = block.content,
                   tone != .info, step.label != ChatHandoff.label {
                    out.append(.notice(id: "\(t.turnID)-n\(i)-\(block.id)", label: step.label, text: step.text, tone: tone))
                }
            }
            let endAt = t.endedAtMs > 0 ? t.endedAtMs : at
            if endAt > 0 { emitHandoffs(upTo: endAt) }
        }
        emitHandoffs(upTo: Int64.max)
        return grouped(out)
    }

    /// Marks each bubble first or last of its run: one side, nothing else
    /// between, less than two minutes apart.
    static func grouped(_ items: [ChatItem]) -> [ChatItem] {
        var out = items
        for i in out.indices {
            guard case .bubble(var b) = out[i] else { continue }
            b.first = !continues(out, i, from: i - 1)
            b.last = !continues(out, i, from: i + 1)
            out[i] = .bubble(b)
        }
        return out
    }

    private static func continues(_ items: [ChatItem], _ i: Int, from j: Int) -> Bool {
        guard items.indices.contains(j), case .bubble(let a) = items[i], case .bubble(let b) = items[j] else { return false }
        return a.side == b.side && abs(a.at - b.at) < run
    }

    /// 「今天」 for a new day, 「14:32」 after a quiet while; nil otherwise.
    static func separator(_ at: Int64, after last: Int64, now: Int64, calendar: Calendar) -> String? {
        guard at > 0 else { return nil }
        let d = Date(timeIntervalSince1970: Double(at) / 1000)
        if last == 0 || !calendar.isDate(d, inSameDayAs: Date(timeIntervalSince1970: Double(last) / 1000)) {
            return dayLabel(d, now: Date(timeIntervalSince1970: Double(now) / 1000), calendar: calendar)
        }
        return at - last >= gap ? clockLabel(d, calendar: calendar) : nil
    }

    /// 「今天」「昨天」「11/24 周一」 (ui-guidelines 11.6).
    static func dayLabel(_ d: Date, now: Date, calendar: Calendar) -> String {
        if calendar.isDate(d, inSameDayAs: now) { return "今天" }
        if let y = calendar.date(byAdding: .day, value: -1, to: now), calendar.isDate(d, inSameDayAs: y) { return "昨天" }
        let c = calendar.dateComponents([.month, .day, .weekday], from: d)
        let week = ["周日", "周一", "周二", "周三", "周四", "周五", "周六"][(c.weekday ?? 1) - 1]
        return String(format: "%02d/%02d ", c.month ?? 0, c.day ?? 0) + week
    }

    static func clockLabel(_ d: Date, calendar: Calendar) -> String {
        let c = calendar.dateComponents([.hour, .minute], from: d)
        return String(format: "%02d:%02d", c.hour ?? 0, c.minute ?? 0)
    }

    /// 「11/27 14:32」, the long press's menu's title.
    static func stamp(_ at: Int64, calendar: Calendar = .current) -> String {
        let d = Date(timeIntervalSince1970: Double(at) / 1000)
        let c = calendar.dateComponents([.month, .day, .hour, .minute], from: d)
        return String(format: "%02d/%02d %02d:%02d", c.month ?? 0, c.day ?? 0, c.hour ?? 0, c.minute ?? 0)
    }
}
