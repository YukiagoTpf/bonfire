import SwiftUI

/*
 * The session page's brief and team (docs/layout.md §11.3): the brief on
 * top of the page; the turns grouped by what the user asked for, the
 * latest open, earlier conversations a line each; a leader's team as a tab
 * (a column on a wide page); a worker's way back to its leader.
 */

/// The tabs under a leader's title.
enum SessionTab: Hashable {
    case chat, team
}

// MARK: - Folding turns

/// How the turns fold (§11.3): a thing the user asked for, with what the
/// agent went on to do by itself after it; conversations split where the
/// user cleared it. Pure, for the tests.
enum TurnFold {
    /// What started a turn.
    enum Origin: Equatable {
        case you, wakeup, task
        /// The team put the prompt in: a member's question, a task passed
        /// down (Turn.from_team, docs/protocol.md §11.12).
        case team
        /// Nothing said: the agent went on by itself.
        case onItsOwn
    }

    /// A thing the user asked for: their turn and the ones that followed
    /// without them. A conversation that starts without them has one of
    /// the others' turns first.
    struct Event: Identifiable, Equatable {
        var turns: [Turn]
        var id: String { turns[0].turnID }
        var origin: Origin { TurnFold.origin(turns[0]) }
    }

    /// The events between two clears.
    struct Conversation: Identifiable, Equatable {
        /// The clear that started it ("" for the first one).
        var id: String
        /// When the clear was; 0 for the first one.
        var clearedAtMs: Int64 = 0
        var events: [Event] = []
        var startedAtMs: Int64 { clearedAtMs > 0 ? clearedAtMs : events.first?.turns[0].startedAtMs ?? 0 }
    }

    /// One line under a folded event: what came of a turn.
    struct Outcome: Identifiable, Equatable {
        var id: String
        var origin: Origin
        var text: String
        /// Ended since the user last looked.
        var new: Bool
    }

    /// A slash command alone: no model, nothing to tell as a thing done.
    static func isCommand(_ t: Turn) -> Bool {
        let p = t.prompt.trimmingCharacters(in: .whitespacesAndNewlines)
        return p.hasPrefix("/") && !p.contains(where: \.isNewline) && t.answer.isEmpty
            && t.steps.allSatisfy { $0.kind == .notice }
    }

    /// A command that starts a new conversation.
    static func isClear(_ t: Turn) -> Bool {
        guard isCommand(t) else { return false }
        let name = t.prompt.trimmingCharacters(in: .whitespacesAndNewlines).split(separator: " ").first ?? ""
        return ["/clear", "/new", "/reset"].contains(name)
    }

    /// By the notice the turn starts with (as the turn view shows it), else
    /// whether the user said anything.
    static func origin(_ t: Turn) -> Origin {
        if t.fromTeam { return .team }
        if let s = t.steps.first, s.kind == .notice {
            if s.label == "wakeup" { return .wakeup }
            if s.label == "task_notification" { return .task }
        }
        let said = !t.prompt.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || !t.promptAttachments.isEmpty
        return said ? .you : .onItsOwn
    }

    /// The turns shown, in order, as conversations: the last is this one,
    /// kept even when nothing happened since the clear; earlier ones with
    /// nothing in them go.
    static func conversations(_ turns: [Turn]) -> [Conversation] {
        var out: [Conversation] = []
        var current = Conversation(id: "")
        for t in turns {
            if isClear(t) {
                if !current.events.isEmpty { out.append(current) }
                current = Conversation(id: t.turnID, clearedAtMs: t.startedAtMs)
            } else if isCommand(t) {
                continue
            } else if origin(t) == .you || current.events.isEmpty {
                current.events.append(Event(turns: [t]))
            } else {
                current.events[current.events.count - 1].turns.append(t)
            }
        }
        return out + [current]
    }

    /// Open unless the user said otherwise: the last two events of this
    /// conversation, the ones just come in and just answered; an earlier
    /// conversation's events are folded. What the user opened or folded,
    /// by the event's first turn, holds as new events come.
    static func isOpen(_ e: Event, in current: Conversation?, manual: [String: Bool]) -> Bool {
        manual[e.id] ?? current.map { $0.events.suffix(2).contains { $0.id == e.id } } ?? false
    }

    /// The digest's halves: what was asked, when it says, and what came of
    /// it. The old digests start "你："; the new ones leave out the ask
    /// where nobody asked.
    static func halves(_ digest: String) -> (said: String, came: String) {
        let d = digest.trimmingCharacters(in: .whitespacesAndNewlines)
        func bare(_ s: Substring) -> String {
            var s = s.trimmingCharacters(in: .whitespaces)
            for p in ["你：", "你:"] where s.hasPrefix(p) { s = String(s.dropFirst(p.count)).trimmingCharacters(in: .whitespaces) }
            return s
        }
        guard let r = d.range(of: " → ") else { return ("", bare(d[...])) }
        return (bare(d[..<r.lowerBound]), bare(d[r.upperBound...]))
    }

    /// An event's title: the ask, else the user's first line; what started
    /// it when the user did not. One the team started goes by [team] (who
    /// passed the task down: the brief above has its goal already), else
    /// what came of it.
    static func title(_ e: Event, team: String = "") -> String {
        let t = e.turns[0]
        switch origin(t) {
        case .team:
            if !team.isEmpty { return team }
            let came = outcome(t)
            return came.isEmpty ? "队伍内部" : came
        case .wakeup: return "定时唤醒"
        case .task: return "后台任务"
        case .onItsOwn: return "自己接着做"
        case .you:
            let said = halves(t.digest).said
            if !said.isEmpty { return said }
            let line = firstLine(t.prompt)
            return line.isEmpty ? "发了 \(t.promptAttachments.count) 个文件" : line
        }
    }

    /// What came of a turn: the digest's, else the first sentence of the
    /// answer's last paragraph (its start is mostly "我先看了…"), else what
    /// it does now.
    static func outcome(_ t: Turn) -> String {
        let came = halves(t.digest).came
        if !came.isEmpty { return came }
        let words = !t.answer.isEmpty ? t.answer : t.steps.last { $0.kind == .text && !$0.text.isEmpty }?.text ?? ""
        if !words.isEmpty { return lastSaid(words) }
        switch t.state {
        case .running: return t.activityKind == .unspecified ? "工作中" : activityLabel(t.activityKind, t.activity)
        case .interrupted: return "已中断"
        default: return ""
        }
    }

    /// The first sentence of a text's last paragraph, without Markdown.
    static func lastSaid(_ markdown: String) -> String {
        let prose = markdown.replacing(/(?s)```.*?(```|$)/, with: "")
        let last = prose.split(separator: /\n[ \t]*\n/).map { preview(String($0)) }.last { !$0.isEmpty } ?? ""
        var end = last.endIndex
        if let i = last.firstIndex(where: { "。！？".contains($0) }) { end = last.index(after: i) }
        if let m = last.firstMatch(of: /[.!?](\s|$)/), m.range.lowerBound < end { end = last.index(after: m.range.lowerBound) }
        var s = String(last[..<end])
        if s.hasSuffix("。") { s.removeLast() }
        return s.trimmingCharacters(in: .whitespaces)
    }

    /// When an event ran: its first turn's start, and its last turn's
    /// start when that was another minute.
    static func span(_ e: Event) -> (from: Int64, to: Int64?) {
        let from = e.turns[0].startedAtMs, last = e.turns[e.turns.count - 1].startedAtMs
        return (from, e.turns.count > 1 && last / 60_000 != from / 60_000 ? last : nil)
    }

    /// The lines under a folded event: three at most; how many more, and
    /// whether any of those is new. The team's turns are not new progress
    /// (§11.12), but for [teamNew], the one the hub counted as such (a
    /// leader's last, done).
    static func outcomes(_ e: Event, seenAt: Int64, teamNew: String = "") -> (shown: [Outcome], more: Int, moreNew: Bool) {
        let all = e.turns.enumerated().compactMap { i, t -> Outcome? in
            let text = outcome(t)
            guard !text.isEmpty else { return nil }
            let new = seenAt > 0 && t.state != .running && t.endedAtMs > seenAt && (!t.fromTeam || t.turnID == teamNew)
            return Outcome(id: t.turnID, origin: i == 0 ? e.origin : origin(t), text: text, new: new)
        }
        let rest = all.dropFirst(3)
        return (Array(all.prefix(3)), rest.count, rest.contains { $0.new })
    }

    /// The event as the screen reader says it: the title, then what came.
    static func spoken(_ e: Event, seenAt: Int64, team: String = "", teamNew: String = "") -> String {
        let o = outcomes(e, seenAt: seenAt, teamNew: teamNew)
        var parts = [title(e, team: team)] + o.shown.map { $0.new ? "\($0.text)，新" : $0.text }
        if o.more > 0 { parts.append("还有 \(o.more) 条") }
        return parts.joined(separator: "，")
    }

    /// The team's words in an event (§11.3): a run of its turns gathers
    /// them, prompts and the team's interjections in order, under the run's
    /// first turn; that turn draws them as one line, the others none.
    static func teamWords(_ e: Event) -> [String: [String]] {
        var out: [String: [String]] = [:]
        var run = ""
        for (i, t) in e.turns.enumerated() {
            guard t.fromTeam else { run = ""; continue }
            if run.isEmpty { run = t.turnID }
            var words = t.prompt.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? [] : [t.prompt]
            words += teamInterjections(t).map { t.interjections[$0] }
            out[run, default: []] += words
        }
        return out
    }

    /// Which of a turn's interjections the team sent, in order; indexes the
    /// turn does not have are left out.
    static func teamInterjections(_ t: Turn) -> [Int] {
        Set(t.teamInterjections.map(Int.init)).filter { $0 < t.interjections.count }.sorted()
    }

    /// What is queued for the user to see, by index; how many the team
    /// queued (SessionSummary.team_queued), which are one line, not
    /// bubbles; and how many of the user's come before that line, where
    /// the team's first one is in the queue.
    static func queued(_ s: SessionSummary) -> (yours: [(Int, String)], team: Int, teamAt: Int) {
        let team = Set(s.teamQueued.map(Int.init))
        let yours = s.queued.enumerated().filter { !team.contains($0.offset) }.map { ($0.offset, $0.element) }
        let first = s.queued.indices.first(where: team.contains) ?? s.queued.count
        return (yours, s.queued.indices.filter(team.contains).count, yours.filter { $0.0 < first }.count)
    }
}

/// The team's own words where they came (§11.3): one faint line,
/// "队伍内部 · N 条", that opens in place on them, in the secondary colour.
struct TeamWordsLine: View {
    let words: [String]
    let open: Bool
    let onToggle: () -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            // As quiet as a work line; not .tertiary, which is for hints (ui-guidelines 4.4).
            Button(action: onToggle) {
                HStack(spacing: 6) {
                    Image(systemName: "person.3").foregroundStyle(.tertiary)
                    Text("队伍内部 · \(words.count) 条")
                    Image(systemName: "chevron.right").font(.caption2.weight(.bold)).foregroundStyle(.tertiary)
                        .rotationEffect(.degrees(open ? 90 : 0))
                }
                .font(.caption).foregroundStyle(.secondary)
                .padding(.vertical, 4)
                // The whole row, as the line is short (ui-guidelines 2.3).
                .frame(maxWidth: .infinity, alignment: .leading)
                .contentShape(.rect)
            }
            .buttonStyle(.plain)
            .accessibilityElement(children: .ignore)
            .accessibilityLabel("队伍内部，\(words.count) 条")
            .accessibilityHint(open ? "收起队伍的话" : "展开队伍的话")
            .accessibilityAddTraits(.isButton)
            if open {
                HStack(alignment: .top, spacing: 12) {
                    Capsule().fill(.separator).frame(width: 2)
                    VStack(alignment: .leading, spacing: 8) {
                        ForEach(Array(words.enumerated()), id: \.offset) { _, w in
                            Text(w).font(.footnote).foregroundStyle(.secondary).lineLimit(30)
                                .textSelection(.enabled)
                                .frame(maxWidth: .infinity, alignment: .leading)
                        }
                    }
                }
                .padding(.leading, 4)
                .padding(.bottom, 4)
                .transition(.opacity.combined(with: .move(edge: .top)))
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}

/// Where the queue is: the team's queued messages as one faint line, not
/// to be withdrawn (§11.3).
struct TeamQueuedLine: View {
    let count: Int

    var body: some View {
        HStack(spacing: 6) {
            Image(systemName: "person.3").foregroundStyle(.tertiary).accessibilityHidden(true)
            Text("队伍内部 · \(count) 条排队")
        }
        .font(.caption).foregroundStyle(.secondary)
        .padding(.vertical, 4)
        .frame(maxWidth: .infinity, alignment: .trailing)
        .accessibilityElement(children: .combine)
    }
}

/// A time of day, "14:07".
private func hourMinute(_ ms: Int64) -> String {
    if ms <= 0 { return "" }
    let f = DateFormatter()
    f.dateFormat = "HH:mm"
    return f.string(from: Date(timeIntervalSince1970: Double(ms) / 1000))
}

/// When an event ran, "14:31–15:20".
private func spanText(_ e: TurnFold.Event) -> String {
    let s = TurnFold.span(e)
    guard s.from > 0 else { return "" }
    return s.to.map { "\(hourMinute(s.from))–\(hourMinute($0))" } ?? hourMinute(s.from)
}

/// A thing the user asked for (§11.3): its title and when, and a line for
/// what came of each turn; open, its turns as they went. A tap on the top
/// opens or folds it.
struct EventView<T: View>: View {
    let event: TurnFold.Event
    let seenAt: Int64
    let open: Bool
    /// The title of an event the team started (TurnFold.title).
    var team = ""
    /// The team's turn the hub counted as new progress, if any.
    var teamNew = ""
    let onToggle: () -> Void
    @ViewBuilder let turn: (Turn) -> T
    @Environment(\.dynamicTypeSize) private var size
    /// Where the outcomes' marks sit, growing with the text (3.1).
    @ScaledMetric(relativeTo: .subheadline) private var markWidth: CGFloat = 18

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            Button(action: onToggle) {
                VStack(alignment: .leading, spacing: 4) {
                    head
                    if !open { lines }
                }
                .frame(maxWidth: .infinity, minHeight: 44, alignment: .leading)
                .contentShape(.rect)
            }
            .buttonStyle(.plain)
            .accessibilityElement(children: .ignore)
            .accessibilityLabel(open ? TurnFold.title(event, team: team) : TurnFold.spoken(event, seenAt: seenAt, team: team, teamNew: teamNew))
            .accessibilityHint(open ? "收起这件事" : "展开这件事")
            .accessibilityAddTraits(.isButton)
            if open {
                ForEach(event.turns, id: \.turnID) { turn($0) }
            }
        }
    }

    /// The title and the time beside it; the time under it at the larger
    /// accessibility sizes (3.4, 3.5).
    @ViewBuilder private var head: some View {
        let title = Text(TurnFold.title(event, team: team)).font(.body.weight(.medium))
        let time = Text(spanText(event)).font(.caption).foregroundStyle(.secondary).monospacedDigit()
        if size.isAccessibilitySize {
            VStack(alignment: .leading, spacing: 2) {
                title.lineLimit(2)
                time
            }
        } else {
            HStack(alignment: .firstTextBaseline, spacing: 8) {
                title.lineLimit(1).frame(maxWidth: .infinity, alignment: .leading)
                time.lineLimit(1).fixedSize()
            }
        }
    }

    @ViewBuilder private var lines: some View {
        let o = TurnFold.outcomes(event, seenAt: seenAt, teamNew: teamNew)
        ForEach(o.shown) { line in
            HStack(alignment: .firstTextBaseline, spacing: 6) {
                mark(line.origin).frame(width: markWidth)
                Text(line.text)
                    .foregroundStyle(line.origin == .you ? .primary : .secondary)
                    .lineLimit(size.isAccessibilitySize ? 3 : 1)
                    .frame(maxWidth: .infinity, alignment: .leading)
                if line.new { newMark }
            }
            .font(.subheadline)
        }
        if o.more > 0 {
            HStack(alignment: .firstTextBaseline, spacing: 6) {
                Color.clear.frame(width: markWidth, height: 1)
                Text("还有 \(o.more) 条").foregroundStyle(.secondary)
                    .frame(maxWidth: .infinity, alignment: .leading)
                if o.moreNew { newMark }
            }
            .font(.footnote)
        }
    }

    /// Since the user last looked: 新进展's colour, which says just that (4.3).
    private var newMark: some View {
        Text("新").font(.caption).foregroundStyle(StateTone.unread.text)
    }

    /// What led to the line: the user's turn an arrow, the others what
    /// started them (ui-guidelines 1.9).
    @ViewBuilder private func mark(_ o: TurnFold.Origin) -> some View {
        switch o {
        case .you: Text("→").foregroundStyle(.tertiary)
        case .task: Image(systemName: "timer").foregroundStyle(.tertiary)
        case .wakeup: Image(systemName: "alarm").foregroundStyle(.tertiary)
        case .onItsOwn: Image(systemName: "arrow.turn.down.right").foregroundStyle(.tertiary)
        // Three people are wider than the other marks: smaller, to stay in its place.
        case .team: Image(systemName: "person.3").font(.caption2).foregroundStyle(.tertiary)
        }
    }
}

/// An earlier conversation folded to a line, on the page's quiet fill:
/// "之前的对话 · 修登录页跳转 · 4 件", when it started; a tap opens its
/// events in place.
struct EarlierConversation: View {
    let conversation: TurnFold.Conversation
    let open: Bool
    var team = ""
    let onToggle: () -> Void
    @Environment(\.dynamicTypeSize) private var size

    var body: some View {
        let first = conversation.events.first.map { TurnFold.title($0, team: team) } ?? ""
        let n = conversation.events.count
        Button(action: onToggle) {
            // Cut in the middle: the count at its end stays (3.4).
            let what = Text("之前的对话 · \(first) · \(n) 件")
                .lineLimit(size.isAccessibilitySize ? 3 : 1).truncationMode(.middle)
            let when = HStack(spacing: 6) {
                Text(hourMinute(conversation.startedAtMs)).monospacedDigit()
                Image(systemName: "chevron.right").font(.caption.weight(.semibold))
                    .rotationEffect(.degrees(open ? 90 : 0))
            }
            Group {
                if size.isAccessibilitySize {
                    VStack(alignment: .leading, spacing: 4) { what; when }
                } else {
                    HStack(spacing: 8) {
                        what.frame(maxWidth: .infinity, alignment: .leading)
                        when.fixedSize()
                    }
                }
            }
            .font(.subheadline).foregroundStyle(.secondary)
            .frame(maxWidth: .infinity, minHeight: 44, alignment: .leading)
            .padding(.horizontal, 12).padding(.vertical, 2)
            .background(Color(uiColor: .secondarySystemFill), in: .rect(cornerRadius: 12))
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("之前的对话，\(first)，\(n) 件，\(hourMinute(conversation.startedAtMs)) 开始")
        .accessibilityHint(open ? "收起这段对话" : "展开这段对话")
        .accessibilityAddTraits(.isButton)
    }
}

/// Over this conversation when the user cleared one before it:
/// "14:06 新对话 · 3 件事".
struct ConversationHeader: View {
    let conversation: TurnFold.Conversation

    var body: some View {
        let n = conversation.events.count
        Text(hourMinute(conversation.startedAtMs) + " 新对话" + (n > 0 ? " · \(n) 件事" : ""))
            .font(.footnote).foregroundStyle(.secondary).monospacedDigit()
            .frame(maxWidth: .infinity, alignment: .leading)
            .accessibilityAddTraits(.isHeader)
    }
}

// MARK: - The brief

/// The brief on top of the page (§11.3): what it is for, where it stands,
/// what it wants decided. When that is the session's own card, further
/// down, the line points to it and the answer is there only (0.4, 1.6); a
/// card passed up from a worker is answered here.
struct BriefHeader: View {
    let item: HubSession
    let card: Interaction?
    /// Scrolls to the card on the page; nil when it is not on it.
    var toCard: (() -> Void)?
    let onAnswer: (Resolution) async -> String?
    let onOpen: () -> Void
    /// The red dot, as big as the text's x-height or so (3.1).
    @ScaledMetric(relativeTo: .subheadline) private var dot: CGFloat = 8
    /// The page's own: its hub, for the files the question came with.
    @Environment(\.blobSource) private var page

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(item.goal).font(.headline).lineLimit(2)
            if !item.nowLine.isEmpty {
                Text(item.nowLine).font(.subheadline).foregroundStyle(.secondary).lineLimit(3)
            }
            let outcome = item.session.brief.outcome.trimmingCharacters(in: .whitespacesAndNewlines)
            if !outcome.isEmpty {
                Text(outcome).font(.subheadline).lineLimit(3)
            }
            if let ask {
                HStack(alignment: .center, spacing: 8) {
                    Circle().fill(StateTone.needsYou.dot).frame(width: dot, height: dot)
                        .accessibilityHidden(true)
                    Text(ask).font(.subheadline).lineLimit(3)
                        .frame(maxWidth: .infinity, alignment: .leading)
                    if let toCard {
                        Button(action: toCard) {
                            HStack(spacing: 2) {
                                Text("见下方")
                                Image(systemName: "arrow.down")
                            }
                            .font(.footnote).foregroundStyle(.secondary)
                            .frame(minHeight: 44).contentShape(.rect)
                        }
                        .buttonStyle(.plain)
                        .accessibilityLabel("去下方回答")
                    } else if card != nil {
                        CardAnswer(card: card, onAnswer: onAnswer, onOpen: onOpen)
                    }
                }
                .padding(.top, 2)
                if let page, let key = item.session.escalationFilesKey {
                    EscalationFiles(files: item.session.escalation.attachments)
                        .environment(\.blobSource, BlobSource(link: page.link, session: key))
                        .padding(.top, 4)
                }
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    /// "要你定：…", unless what is asked says it already.
    private var ask: String? {
        guard item.waitsOnYou, let a = item.askLine ?? card.map({ firstLine(cardText($0)) }), !a.isEmpty else { return nil }
        return a.hasPrefix("要你") || a.hasPrefix("Leader 求助") ? a : "要你定：" + a
    }
}

// MARK: - A leader's team

/// A leader's workers as small brief cards, then "解散队伍" (§11.3).
struct TeamList: View {
    let hubs: Hubs
    let leader: HubSession
    let onOpen: (String) -> Void
    let onStop: () -> Void

    var body: some View {
        let workers = HomeSections(hubs.listed()).workers(of: leader)
        VStack(alignment: .leading, spacing: 12) {
            if workers.isEmpty {
                Text("还没有 Worker").font(.subheadline).foregroundStyle(.secondary)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(16)
                    .background(Color(uiColor: .secondarySystemGroupedBackground), in: .rect(cornerRadius: 16))
            }
            ForEach(workers) { w in
                Button { onOpen(w.session.ref.key) } label: {
                    WorkerCard(item: w)
                }
                .buttonStyle(.plain)
            }
            if leader.running, hubs.hub(leader.hubId)?.canSteer == true {
                Button(role: .destructive, action: onStop) {
                    Text("解散队伍").frame(maxWidth: .infinity, minHeight: 32)
                }
                .buttonStyle(.bordered)
                .buttonBorderShape(.roundedRectangle(radius: 12))
                .padding(.top, 8)
                Text("结束 Leader 和它的 Worker，关掉页签，改动留在各自的目录里")
                    .font(.footnote).foregroundStyle(.secondary)
                    .frame(maxWidth: .infinity)
                    .multilineTextAlignment(.center)
            }
        }
    }
}

/// A worker on its leader's page: its task, where it stands, its state and
/// agent.
struct WorkerCard: View {
    let item: HubSession
    /// A row of a list, which draws the card itself.
    var plain = false

    var body: some View {
        HStack(alignment: .top, spacing: 12) {
            SessionFace(hubId: item.hubId, session: item.session, project: item.project, size: 28)
                .accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 3) {
                Text(item.goal).font(.subheadline.weight(.semibold)).lineLimit(1)
                if !item.nowLine.isEmpty {
                    Text(item.nowLine).font(.footnote).foregroundStyle(.secondary).lineLimit(1)
                }
                HStack(spacing: 6) {
                    StateDot(state: item.state, size: 7).accessibilityHidden(true)
                    Text([workerState, agentLabel(item.session.agent)].joined(separator: " · ")).lineLimit(1)
                }
                .font(.caption).foregroundStyle(.secondary)
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .padding(plain ? 0 : 12)
        .background(plain ? .clear : Color(uiColor: .secondarySystemGroupedBackground), in: .rect(cornerRadius: 16))
        .contentShape(.rect(cornerRadius: 16))
        .accessibilityElement(children: .combine)
        .accessibilityAddTraits(.isButton)
    }

    private var workerState: String {
        if item.session.takenOver { return "你接管了" }
        switch item.state {
        case .needsYou: return "等 Leader 答"
        case .working: return "工作中"
        case .unread: return "做完了"
        case .offline: return "已结束"
        default: return "空闲"
        }
    }
}

/// On top of a worker's page: one slim pinned bar with its read-only state,
/// a way back to its leader, and a compact take-over control (ui-guidelines 9.2).
struct WorkerBar: View {
    let item: HubSession
    let leader: HubSession?
    let canTakeOver: Bool
    let onLeader: () -> Void
    let onTakeOver: () async -> Void

    @State private var busy = false
    @Environment(\.dynamicTypeSize) private var typeSize

    private var statusText: String {
        let host = leader?.goal ?? "Leader"
        return item.session.takenOver ? "\(host) 的 Worker · 已接管" : "\(host) 的 Worker · 只读"
    }

    var body: some View {
        HStack(spacing: 8) {
            Button(action: onLeader) {
                HStack(spacing: 6) {
                    Image(systemName: "chevron.backward")
                        .font(.caption.weight(.semibold))
                        .foregroundStyle(.secondary)
                    if !item.session.takenOver {
                        Image(systemName: "eye")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                    }
                    Text(statusText)
                        .font(.subheadline.weight(.medium))
                        .foregroundStyle(.primary)
                        .lineLimit(typeSize.isAccessibilitySize ? 2 : 1)
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .frame(minHeight: 36)
                .contentShape(.rect)
            }
            .buttonStyle(.plain)
            .disabled(leader == nil)
            .accessibilityLabel("回到 Leader「\(leader?.goal ?? "")」")

            if !item.session.takenOver && canTakeOver {
                Button {
                    busy = true
                    Task { await onTakeOver(); busy = false }
                } label: {
                    Text("接管")
                        .lineLimit(1)
                        .fixedSize()
                        .opacity(busy ? 0 : 1)
                        .overlay { if busy { ProgressView().controlSize(.small) } }
                }
                .answerStyle(primary: false)
                .buttonBorderShape(.capsule)
                .controlSize(.small)
                .disabled(busy)
                .accessibilityLabel("接管这个 Worker")
            }
        }
        .padding(.horizontal, 12)
        .padding(.vertical, 4)
        .frame(minHeight: 44)
        .hGlass(.capsule)
    }
}

/// The edits as a page of their own: git's view of the directory
/// (docs/features.md §3.6).
struct ChangesPage: View {
    let model: SessionModel
    let onPick: (ChangedFile) -> Void

    var body: some View {
        List { ChangesSections(model: model, onPick: onPick) }
            .listStyle(.insetGrouped)
            .navigationTitle("改动")
    }
}
