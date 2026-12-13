import SwiftUI

/*
 * The session page's brief and team (docs/layout.md §11.3): the brief on
 * top of the page; every turn in order, none folded away (a finished
 * turn's process folds into its 已处理 line, TurnView); a leader's team as
 * a tab (a column on a wide page); a worker's way back to its leader.
 */

/// The tabs under a leader's title.
enum SessionTab: Hashable {
    case chat, team
}

// MARK: - Turns in order

/// How the turns lie on the page (§11.3): one after another, none folded
/// away; a rule before each the user started, a line where the user
/// cleared the conversation. Pure, for the tests.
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

    /// One row of the page: a turn, or where the user cleared the
    /// conversation ("14:06 新对话").
    enum Entry: Identifiable, Equatable {
        /// `rule`: a rule above it, where the user started it after
        /// something else (ui-guidelines 2.4).
        case turn(Turn, rule: Bool)
        case clear(Turn)

        var id: String {
            switch self {
            case .turn(let t, _): t.turnID
            case .clear(let t): "clear:" + t.turnID
            }
        }

        var turn: Turn? {
            if case .turn(let t, _) = self { return t }
            return nil
        }
    }

    /// The turns shown, in order: every one, unfolded. A command alone is
    /// left out, but a clear, which is a line; clears in a row one line.
    static func timeline(_ turns: [Turn]) -> [Entry] {
        var out: [Entry] = []
        for t in turns {
            if isClear(t) {
                if case .clear = out.last { out.removeLast() }
                out.append(.clear(t))
            } else if isCommand(t) {
                continue
            } else {
                let after: Bool
                if case .turn = out.last { after = true } else { after = false }
                out.append(.turn(t, rule: after && origin(t) == .you))
            }
        }
        return out
    }

    /// The team's words (§11.3): a run of its turns gathers them, prompts
    /// and the team's interjections in order, under the run's first turn;
    /// that turn draws them as one line, the others none.
    static func teamWords(_ turns: [Turn]) -> [String: [String]] {
        var out: [String: [String]] = [:]
        var run = ""
        for t in turns {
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

/// Where the user cleared the conversation: "14:06 新对话", quiet, with
/// the turns before it still there above.
struct ClearLine: View {
    let turn: Turn

    var body: some View {
        HStack(spacing: 8) {
            VStack { Divider() }
            Text(hourMinute(turn.startedAtMs) + " 新对话")
                .font(.footnote).foregroundStyle(.secondary).monospacedDigit()
                .fixedSize()
            VStack { Divider() }
        }
        .padding(.vertical, 4)
        .accessibilityElement(children: .combine)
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
    /// Whether to show the inline 「待处理」 row; false when the bottom card zone already presents it.
    var showAsk: Bool = true
    /// Scrolls to the card on the page; nil when it is not on it.
    var toCard: (() -> Void)?
    let onAnswer: (Resolution) async -> String?
    let onOpen: () -> Void
    /// The red dot, as big as the text's x-height or so (3.1).
    @ScaledMetric(relativeTo: .subheadline) private var dot: CGFloat = 8
    /// The page's own: its hub, for the files the question came with.
    @Environment(\.blobSource) private var page
    @Environment(\.displayScale) private var displayScale

    var body: some View {
        let hairline = 1 / max(displayScale, 1)
        VStack(alignment: .leading, spacing: Space.xs) {
            Text(item.goal)
                .font(.dsBaseMedium)
                .foregroundStyle(Color.textPrimary)
                .lineLimit(2)
            if !item.nowLine.isEmpty {
                Text(item.nowLine)
                    .font(.dsSm)
                    .foregroundStyle(Color.textSecondary)
                    .lineLimit(3)
            }
            let outcome = item.session.brief.outcome.trimmingCharacters(in: .whitespacesAndNewlines)
            if !outcome.isEmpty {
                Text(outcome)
                    .font(.dsSm)
                    .foregroundStyle(Color.textPrimary)
                    .lineLimit(3)
            }
            if showAsk, let ask {
                HStack(alignment: .center, spacing: Space.md) {
                    Circle().fill(StateTone.needsYou.dot).frame(width: dot, height: dot)
                        .accessibilityHidden(true)
                    Text(ask).font(.dsBase).foregroundStyle(Color.textPrimary).lineLimit(3)
                        .frame(maxWidth: .infinity, alignment: .leading)
                    if let toCard {
                        Button(action: toCard) {
                            HStack(spacing: Space.xxs) {
                                Text("见下方")
                                Image(systemName: "arrow.down")
                            }
                            .font(.dsSm).foregroundStyle(Color.textSecondary)
                            .frame(minHeight: 44).contentShape(.rect)
                        }
                        .buttonStyle(.plain)
                        .accessibilityLabel("去下方回答")
                    } else if card != nil {
                        CardAnswer(card: card, onAnswer: onAnswer, onOpen: onOpen)
                    }
                }
                .padding(.top, Space.xxs)
                if let page, let key = item.session.escalationFilesKey {
                    EscalationFiles(files: item.session.escalation.attachments)
                        .environment(\.blobSource, BlobSource(link: page.link, session: key))
                        .padding(.top, Space.xs)
                }
            }
        }
        .padding(.bottom, Space.lg)
        .frame(maxWidth: .infinity, alignment: .leading)
        .overlay(alignment: .bottom) {
            Color.line.frame(height: hairline)
        }
    }

    /// "待处理：…", unless what is asked says it already.
    private var ask: String? {
        guard item.waitsOnYou, let a = item.askLine ?? card.map({ firstLine(cardText($0)) }), !a.isEmpty else { return nil }
        return a.hasPrefix("待") || a.hasPrefix("计划待批") || a.hasPrefix("Leader 求助") ? a : "待处理：" + a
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
                ParentToldTroubleNote(item: item)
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
/// a way back to its leader, and a confirmed protocol `TakeOver` button
/// (docs/design-system.md 7.2, ui-guidelines 6.1, 9.2).
struct WorkerBar: View {
    let item: HubSession
    let leader: HubSession?
    let canTakeOver: Bool
    let onLeader: () -> Void
    let onTakeOver: () async -> Void

    @State private var busy = false
    @State private var confirmTakeOver = false
    @Environment(\.dynamicTypeSize) private var typeSize
    @Environment(\.displayScale) private var displayScale

    private var statusText: String {
        WorkerTakeOverRules.statusText(session: item.session, leaderTitle: leader?.goal)
    }

    var body: some View {
        let hairline = 1 / max(displayScale, 1)
        HStack(spacing: Space.md) {
            Button(action: onLeader) {
                HStack(spacing: Space.sm) {
                    Image(systemName: "chevron.backward")
                        .font(.dsXsMedium)
                        .foregroundStyle(Color.textSecondary)
                    if !item.session.takenOver {
                        Image(systemName: "eye")
                            .font(.dsXs)
                            .foregroundStyle(Color.textSecondary)
                    }
                    Text(statusText)
                        .font(.dsSmMedium)
                        .foregroundStyle(Color.textPrimary)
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
                    confirmTakeOver = true
                } label: {
                    Text(WorkerTakeOverRules.confirmButton)
                        .font(.dsSmMedium)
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
                .confirmationDialog(
                    WorkerTakeOverRules.confirmTitle,
                    isPresented: $confirmTakeOver,
                    titleVisibility: .visible
                ) {
                    Button(WorkerTakeOverRules.confirmButton) {
                        busy = true
                        Task { await onTakeOver(); busy = false }
                    }
                    Button("取消", role: .cancel) {}
                } message: {
                    Text(WorkerTakeOverRules.confirmMessage)
                }
            }
        }
        .padding(.horizontal, Space.lg)
        .padding(.vertical, Space.xs)
        .frame(minHeight: 44)
        .background(Color.surface, in: Capsule())
        .overlay {
            Capsule().strokeBorder(Color.line, lineWidth: hairline)
        }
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
