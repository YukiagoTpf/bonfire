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

    static let label = "handoff"

    /// The running Smith it goes to in `fleet` (its Firelink's): the
    /// project's on its machine, by id when drafted for one, else by name.
    /// One the Fire Keeper wrote may go to the project's Smith on another
    /// computer; one drafted for a Smith never does. Nil: one is to start
    /// there.
    func smithKey(in fleet: Fleet) -> String? {
        let keepers = fleet.sessions.values
            .filter { $0.role == .keeper && $0.hostStatus != .notRunning && projectName($0) == project }
            .sorted { $0.ref.key < $1.ref.key }
        let here = keepers.first { s in machineId.map { s.ref.machineID == $0 } ?? (fleet.machines[s.ref.machineID]?.name == machine) }
        if machineId != nil { return here?.ref.key }
        return (here ?? keepers.first)?.ref.key
    }

    /// The Firelink it goes to, among the ones on this device: the one it
    /// was drafted for, else the Fire Keeper's. Nil: that Firelink is gone
    /// from this device; it is not sent anywhere else.
    func hubId(among ids: [String], fireKeeper: String) -> String? {
        guard let hubId else { return fireKeeper }
        return ids.contains(hubId) ? hubId : nil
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

/// A turn's tools as the chat says them, in the Fire Keeper's words.
struct ChatTools: Equatable {
    /// Calls by kind, in the order first used.
    var tallies: [(kind: ToolKind, count: Int)] = []
    /// Steps that failed, with what went wrong.
    var errors: [String] = []

    var isEmpty: Bool { tallies.isEmpty && errors.isEmpty }

    static func == (a: ChatTools, b: ChatTools) -> Bool {
        a.tallies.map { "\($0.kind.rawValue):\($0.count)" } == b.tallies.map { "\($0.kind.rawValue):\($0.count)" } && a.errors == b.errors
    }

    mutating func add(_ k: ToolKind, _ n: Int) {
        if let i = tallies.firstIndex(where: { $0.kind == k }) { tallies[i].count += n } else { tallies.append((k, n)) }
    }

    /// 「查了 3 个文件 · 记了 1 条」: three kinds at most, then 「等 5 件」;
    /// 「· 1 个出错」 at the end.
    var line: String {
        var parts = tallies.prefix(3).map { chatToolWords($0.kind, $0.count) }
        if tallies.count > 3 { parts.append("等 \(tallies.dropFirst(3).reduce(0) { $0 + $1.count }) 件") }
        if !errors.isEmpty { parts.append("\(errors.count) 个出错") }
        return parts.joined(separator: " · ")
    }
}

/// What the Fire Keeper did, said as its own kind of work: it looks
/// things up and keeps notes, it does not write code.
func chatToolWords(_ k: ToolKind, _ n: Int) -> String {
    switch k {
    case .read: "查了 \(n) 个文件"
    case .edit: "记了 \(n) 条"
    case .search: "搜了 \(n) 次"
    case .web: "搜了网页"
    case .run: "跑了 \(n) 条命令"
    case .agent: "问了 \(n) 个 agent"
    case .tasks: "理了待办"
    default: "用了 \(n) 次工具"
    }
}

/// One thing on the chat page.
enum ChatItem: Identifiable, Equatable {
    /// 「今天」「昨天」「11/24 周一」, or 「14:32」 after a quiet while.
    case separator(id: String, text: String)
    case bubble(ChatBubble)
    /// The tools of a finished turn, after its replies.
    case tools(id: String, ChatTools)
    case handoff(ChatHandoff)
    /// Protocol handoff from `SessionSummary.handoffs` (docs/layout.md §12.7).
    case protocolHandoff(ProtocolHandoff)
    /// The reply being written: what it does now, and the words so far.
    case streaming(id: String, doing: String, text: String)
    /// The user stopped the turn: 「已中断 · 14:32」 (ui-guidelines 9.7).
    case interrupted(id: String, at: Int64)

    var id: String {
        switch self {
        case .separator(let id, _), .tools(let id, _), .streaming(let id, _, _), .interrupted(let id, _): id
        case .bubble(let b): b.id
        case .handoff(let h): h.id
        case .protocolHandoff(let h): "ph-\(h.id)"
        }
    }

    var side: ChatSide? {
        switch self {
        case .bubble(let b): b.side
        case .tools, .handoff, .protocolHandoff, .streaming, .interrupted: .keeper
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
    /// turn, when the hub sends them apart. `sent`: handoffs sent from this
    /// device, by id, when. `handoffs`: protocol handoffs from `SessionSummary.handoffs`
    /// interleaved by `createdAtMs`. `waiting`: the session waits on the user, so no
    /// streaming spinner shows (ui-guidelines 9.7).
    static func build(_ turns: [Turn], live: String = "", sent: [String: Int64] = [:],
                      handoffs: [ProtocolHandoff] = [], waiting: Bool = false,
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
            if !prompt.isEmpty && !prompt.hasPrefix("/") {
                out.append(.bubble(ChatBubble(id: t.turnID + "-me", side: .me, text: prompt, at: at)))
            }
            for (i, w) in t.interjections.enumerated() where !w.trimmed.isEmpty {
                out.append(.bubble(ChatBubble(id: t.turnID + "-me\(i)", side: .me, text: w.trimmed, at: at)))
            }
            var tools = ChatTools()
            var words: [String] = []
            for (i, s) in t.steps.enumerated() {
                switch s.kind {
                case .text:
                    if !s.text.trimmed.isEmpty { words.append(s.text.trimmed) }
                    if t.state != .running, !s.text.trimmed.isEmpty {
                        out.append(.bubble(ChatBubble(id: "\(t.turnID)-k\(i)", side: .keeper, text: s.text.trimmed,
                                                      at: s.startedAtMs > 0 ? s.startedAtMs : at)))
                    }
                case .tools:
                    for k in s.tools { tools.add(k.kind, Int(k.count)) }
                case .notice:
                    if var h = ChatHandoff.decode(s, id: "\(t.turnID)-h\(i)") {
                        // Put away without sending (「不发了」): gone.
                        if let when = sent[h.id], when < 0 { continue }
                        if let when = sent[h.id], h.sentAt == 0 { h.sentAt = when }
                        if t.state != .running { out.append(.handoff(h)) }
                    } else if s.label == "tool_error" || s.label == "api_error" {
                        tools.errors.append(s.text.trimmed.isEmpty ? "出错" : s.text.trimmed)
                    }
                default:
                    break // thinking is not shown
                }
            }
            if t.state == .running {
                let text = [words.joined(separator: "\n\n"), live].filter { !$0.isEmpty }.joined(separator: "\n\n")
                if !waiting {
                    let doing = t.activity.isEmpty ? (text.isEmpty ? "在想" : "正在写") : activityLabel(t.activityKind, t.activity)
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
            if !tools.isEmpty { out.append(.tools(id: t.turnID + "-tools", tools)) }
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
