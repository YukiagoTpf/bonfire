import SwiftUI

// Layout H's rows (docs/layout.md 12.3): a Smith with its 「派活」, a Leader in
// two lines, a session on its own. What asks has a red dot on its own row
// and opens right under it; nothing is listed twice.

/// Which row is open on the home, and the answers kept on their rows
/// while they are said (ui-guidelines 5.11): one open at a time.
@Observable
final class HAsks {
    /// The row whose question is open (HubSession.id).
    var expanded: String?
    /// The Smith whose 「派活」 line is open.
    var dispatching: String?
    /// What an answered row says for about two seconds, then it closes:
    /// the outcome under it, and the question it answered on the row,
    /// whose card is gone by then (ui-guidelines 5.11).
    private(set) var held: [String: Held] = [:]

    struct Held: Equatable {
        let result: String
        let line: String
        /// A question in words answered by a message: held until the hub
        /// takes it back (the row's question changes or goes), so its red
        /// dot does not come back and invite a second answer.
        var waitsFor: String? = nil
        /// The question was taken back.
        var gone = false
        /// The two seconds of saying so are over.
        var settled = false
    }

    /// A reply being typed on a row (docs/layout.md 12.1), kept here so it
    /// outlives the row's panel folding away; it starts empty when the
    /// row's question changes.
    struct Reply: Equatable {
        var question: String
        var text = ""
        var draft = ReplyDraft()
    }
    private(set) var replies: [String: Reply] = [:]

    /// The row whose line (a reply, a 「派活」) is being typed in: while it
    /// is, the page keeps its rows as they were (ui-guidelines 7.10).
    var typing: String?

    /// How long an answer is said on its row, and the longest a reply
    /// waits there for the hub to take its question back.
    @ObservationIgnored var saying: Duration = .seconds(2)
    @ObservationIgnored var longest: Duration = .seconds(60)
    /// 「已发给 … Smith」 under a row, for about two seconds.
    private(set) var sent: [String: String] = [:]
    /// The delayed clears, by "held:"/"sent:" and the row: a new one for
    /// the same row replaces the old, and leaving the page cancels them.
    @ObservationIgnored private var clears: [String: Task<Void, Never>] = [:]

    func toggle(_ id: String) {
        dispatching = nil
        expanded = expanded == id ? nil : id
    }

    func toggleDispatch(_ id: String) {
        expanded = nil
        dispatching = dispatching == id ? nil : id
    }

    /// Says an answer on its row for about two seconds (5.11). `until`: a
    /// question in words answered by a message (its HAsk.key), held on
    /// beyond that until the hub takes it back (`question(_:now:)`), at
    /// most `longest`. `now`: what the row asks as this is said; the hub
    /// may have taken the question back before the reply's answer came.
    func hold(_ id: String, _ result: String, line: String, until question: String? = nil, now: String? = nil) {
        held[id] = Held(result: result, line: line, waitsFor: question, gone: question != nil && now != question)
        later("held:" + id, after: saying) { [weak self] in
            guard let self, var h = self.held[id] else { return }
            if h.waitsFor == nil || h.gone { return self.release(id) }
            h.settled = true
            self.held[id] = h
        }
        if question != nil {
            later("longest:" + id, after: longest) { [weak self] in self?.release(id) }
        }
    }

    /// The row's question now (nil: it asks nothing): a reply held for its
    /// question lets go once that is taken back, and not before it was said.
    func question(_ id: String, now: String?) {
        guard var h = held[id], let q = h.waitsFor, now != q, !h.gone else { return }
        h.gone = true
        held[id] = h
        if h.settled { release(id) }
    }

    private func release(_ id: String) {
        clears["held:" + id]?.cancel()
        clears["longest:" + id]?.cancel()
        withAnimation(.smooth) {
            held[id] = nil
            if expanded == id || expanded == "needYou:\(id)" { expanded = nil }
        }
    }

    /// The reply typed on a row for its question; a new question, an empty one.
    func reply(_ id: String, question: String) -> Reply {
        replies[id].flatMap { $0.question == question ? $0 : nil } ?? Reply(question: question)
    }

    func setReply(_ id: String, _ r: Reply) { replies[id] = r }

    func dropReply(_ id: String) { replies[id] = nil }

    /// A reply went: gone from the row, unless words were typed while it
    /// went; those stay, as a new message.
    func replySent(_ id: String, question: String, words: String) {
        var left = reply(id, question: question)
        guard left.text.trimmed != words else { return dropReply(id) }
        left.draft.sent()
        setReply(id, left)
    }

    func didSend(_ id: String, _ line: String) {
        withAnimation(.smooth) {
            dispatching = nil
            sent[id] = line
        }
        later("sent:" + id) { [weak self] in
            withAnimation(.smooth) { self?.sent[id] = nil }
        }
    }

    /// Leaving the page: nothing left to clear later, nor held.
    func cancelClears() {
        clears.values.forEach { $0.cancel() }
        clears = [:]
        held = [:]
        sent = [:]
        typing = nil
    }

    /// Runs `clear` after a while (two seconds), replacing one pending for `key`.
    private func later(_ key: String, after delay: Duration = .seconds(2), _ clear: @escaping () -> Void) {
        clears[key]?.cancel()
        clears[key] = Task { [weak self] in
            try? await Task.sleep(for: delay)
            guard !Task.isCancelled else { return }
            clear()
            self?.clears[key] = nil
        }
    }

    /// Whether a row's question shows under it; `asking`: what the row
    /// worked out (a Leader asks for its Worker too), else its own.
    func isOpen(_ s: HubSession, asking: Bool? = nil, panel: String? = nil) -> Bool {
        expanded == (panel ?? s.id) && ((asking ?? asksUser(s)) || held[s.id] != nil)
    }

    /// The rows saying their answer: kept on the page till they close.
    var holding: Set<String> { Set(held.keys) }

    /// A row's question as it shows: the one it asks now, or, just
    /// answered, the one it asked, with its red dot until it closes (5.11).
    func ask(_ s: HubSession, asking: Bool, _ make: () -> HAsk) -> (ask: HAsk, line: String)? {
        if let h = held[s.id] { return (make(), h.line) }
        guard asking else { return nil }
        let a = make()
        return (a, a.line)
    }
}

/// The red dot: something there waits for the user's answer. It bounces
/// once as it comes, never in a loop (ui-guidelines 9.1); never alone, the
/// row's words say what (4.3).
struct HAskDot: View {
    var size: CGFloat = 9
    @Environment(\.accessibilityReduceMotion) private var still
    @State private var came = 0

    var body: some View {
        Image(systemName: "circle.fill")
            .font(.system(size: size))
            .foregroundStyle(StateTone.needsYou.dot)
            .symbolEffect(.bounce.up, options: .nonRepeating, value: came)
            .frame(width: 16, height: 16)
            .onAppear { if !still { came += 1 } }
            .accessibilityHidden(true)
    }
}

/// A row in 「需要你 N」 (docs/layout.md 12.1, 12.3): red ring mark, title +
/// 「项目 · 问题」(or 「独行 · 问题」). Tapping the row opens the session at its
/// waiting card; eligible items (12.3) expose a trailing button to expand the
/// in-place answer right below.
struct HNeedYouRow: View {
    let hubs: Hubs
    let item: HNeedYouItem
    let card: Interaction?
    let onOpen: () -> Void

    @Environment(HAsks.self) private var asks
    @Environment(\.dynamicTypeSize) private var size
    @Environment(Navigator.self) private var nav: Navigator?

    private var panelKey: String { "needYou:\(item.id)" }

    var body: some View {
        let s = item.session
        let held = asks.held[s.id]
        let target = item.worker ?? s
        let trouble = held == nil && target.session.hasUserFacingTrouble ? target.session.activeTrouble : nil
        let asking = asksUser(s, children: item.worker.map { [$0] } ?? [])
        let ask = HAsk(item: s, card: card, worker: item.worker)
        let now = asking ? ask.key : nil
        let isOpen = asks.isOpen(s, asking: asking, panel: panelKey)
        let showInPlace = trouble == nil && (ask.canAnswerInPlace || held != nil)
        let shape = RowShape(size)
        let subtitleText = held.map { "\(item.whereLabel) · \($0.line)" } ?? item.subtitle

        VStack(alignment: .leading, spacing: 10) {
            HStack(spacing: 8) {
                Button(action: onOpen) {
                    HStack(alignment: .center, spacing: 12) {
                        HStateMark(kind: .asks, size: 11)
                            .accessibilityHidden(true)
                        VStack(alignment: .leading, spacing: 2) {
                            Text(item.title)
                                .font(.body.weight(.medium))
                                .foregroundStyle(.primary)
                                .lineLimit(shape == .stacked ? 2 : 1)
                            if let trouble {
                                TroubleHeadlineText(trouble: trouble, prefix: item.whereLabel)
                                    .font(.subheadline)
                                    .foregroundStyle(.secondary)
                                    .lineLimit(shape == .stacked ? 4 : 1)
                            } else {
                                Text(subtitleText)
                                    .font(.subheadline)
                                    .foregroundStyle(.secondary)
                                    .lineLimit(shape == .stacked ? 4 : 1)
                            }
                        }
                        .frame(maxWidth: .infinity, alignment: .leading)
                        if !showInPlace {
                            Image(systemName: "chevron.right")
                                .font(.footnote.weight(.semibold))
                                .foregroundStyle(.tertiary)
                                .accessibilityHidden(true)
                        }
                    }
                    .contentShape(.rect)
                }
                .buttonStyle(.plain)
                .accessibilityElement(children: .ignore)
                .accessibilityLabel("\(item.title)，\(item.whereLabel)，\(item.question)，\(HStateMarkKind.asks.label)")
                .accessibilityAddTraits(.isButton)
                .accessibilityHint("打开会话")
                .accessibilityAction(named: isOpen ? "收起快速回答" : "在这里回答") {
                    guard showInPlace else { return }
                    withAnimation(.smooth) { asks.toggle(panelKey) }
                }

                if showInPlace {
                    Button {
                        withAnimation(.smooth) { asks.toggle(panelKey) }
                    } label: {
                        Image(systemName: isOpen ? "xmark" : "chevron.down")
                            .contentTransition(.symbolEffect(.replace))
                            .font(.footnote.weight(.semibold))
                            .foregroundStyle(.secondary)
                            .frame(width: 44, height: 44, alignment: .trailing)
                            .contentShape(.rect)
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel(isOpen ? "收起回答 \(item.title)" : "回答 \(item.title)")
                }
            }
            if trouble != nil {
                TroubleActionsPanel(
                    hubs: hubs,
                    item: target,
                    inSession: false,
                    showsHeadline: false,
                    compact: true,
                    onOpen: onOpen,
                    onOpenTerminal: { nav?.open(.terminal(hub: target.hubId, key: target.session.ref.key)) }
                )
                .padding(.leading, 23)
            } else if isOpen {
                HAskPanel(hubs: hubs, ask: ask, onOpen: onOpen)
                    .padding(.leading, 23)
                    .transition(.opacity.combined(with: .move(edge: .top)))
            }
        }
        .padding(.vertical, 2)
        .onChange(of: now, initial: true) { _, q in asks.question(s.id, now: q) }
    }
}

/// A project row on the Agents page (docs/layout.md 12.3): project face, name,
/// running tasks or state subtitle, and the strongest status mark on the right.
struct HProjectListRow: View {
    let project: Project
    let subtitle: String
    var placeNote: String? = nil
    let state: HStateMarkKind

    @Environment(\.dynamicTypeSize) private var size

    var body: some View {
        let shape = RowShape(size)
        let detail = [subtitle, placeNote].compactMap { $0?.isEmpty == false ? $0 : nil }.joined(separator: " · ")
        HStack(spacing: 12) {
            ProjectFace(project: project, size: 36)
            VStack(alignment: .leading, spacing: 2) {
                Text(projectTitle(project.name))
                    .font(.body.weight(state == .unseen ? .semibold : .regular))
                    .foregroundStyle(.primary)
                    .lineLimit(shape == .stacked ? 2 : 1)
                Text(detail)
                    .font(.subheadline)
                    .foregroundStyle(.secondary)
                    .lineLimit(shape == .stacked ? 2 : 1)
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            if state != .idle {
                HStateMark(kind: state, size: 10)
                    .accessibilityHidden(true)
            }
        }
        .padding(.vertical, 2)
        .accessibilityElement(children: .combine)
        .accessibilityLabel("\(projectTitle(project.name))，\(detail)" + (state == .idle ? "" : "，\(state.label)"))
    }
}

/// One computer's loose solo sessions collapsed into a single project-like row
/// in Layout H (iPhone Agents list and iPad sidebar; ui-guidelines 1.9, 4.3, 7.6, 10.2).
struct HSoloGroupRow: View {
    enum Style {
        case phoneList
        case padSidebar

        /// Matches the project avatar size in the same list:
        /// `HProjectListRow` uses 36 pt; `HPadShell` sidebar uses `ProjectFace(..., size: 28)`.
        var avatarSize: CGFloat {
            switch self {
            case .phoneList: 36
            case .padSidebar: 28
            }
        }

        /// Matches the horizontal spacing of project rows in the same list.
        var spacing: CGFloat {
            switch self {
            case .phoneList: 12
            case .padSidebar: 10
            }
        }

        /// Matches the `HStateMark` size on project rows in the same list.
        var markSize: CGFloat {
            switch self {
            case .phoneList: 10
            case .padSidebar: 9
            }
        }

        /// Leading inset for expanded child solo rows so their content starts
        /// at the 「独行」 title's x (avatar width + spacing; ui-guidelines 7.6).
        var childIndent: CGFloat { avatarSize + spacing }

        var verticalPadding: CGFloat {
            switch self {
            case .phoneList: 2
            case .padSidebar: 0
            }
        }
    }

    let summary: HSoloGroup
    let expanded: Bool
    let style: Style
    let toggle: () -> Void

    @Environment(\.dynamicTypeSize) private var size

    var body: some View {
        let shape = RowShape(size)
        let emphasizeUnseen = !expanded && summary.state == .unseen
        Button(action: toggle) {
            HStack(spacing: style.spacing) {
                tile
                if shape == .stacked {
                    VStack(alignment: .leading, spacing: 2) {
                        title(emphasizeUnseen: emphasizeUnseen)
                        HStack(spacing: 6) {
                            collapsedIndicators
                            countText
                        }
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                    chevron
                } else {
                    title(emphasizeUnseen: emphasizeUnseen)
                        .frame(maxWidth: .infinity, alignment: .leading)
                    HStack(spacing: 6) {
                        collapsedIndicators
                        countText
                        chevron
                    }
                    .fixedSize()
                }
            }
            .padding(.vertical, style.verticalPadding)
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(summary.accessibilityLabel)
        .accessibilityValue(expanded ? "已展开" : "已收起")
        .accessibilityAddTraits(.isButton)
    }

    /// Neutral rounded tile with `circle.dashed` (never a folder: ui-guidelines 1.9).
    private var tile: some View {
        RoundedRectangle(cornerRadius: style.avatarSize * 0.28, style: .continuous)
            .fill(Color(uiColor: .secondarySystemFill))
            .overlay {
                Image(systemName: "circle.dashed")
                    .font(.system(size: style.avatarSize * 0.48, weight: .medium))
                    .foregroundStyle(.secondary)
            }
            .frame(width: style.avatarSize, height: style.avatarSize)
            .accessibilityHidden(true)
    }

    private func title(emphasizeUnseen: Bool) -> some View {
        Text("独行")
            .font(.body.weight(emphasizeUnseen ? .semibold : .regular))
            .foregroundStyle(.primary)
            .lineLimit(1)
    }

    @ViewBuilder
    private var collapsedIndicators: some View {
        if !expanded {
            if summary.askingCount > 0 {
                Text("\(summary.askingCount) 等你")
                    .font(.caption.monospacedDigit())
                    .foregroundStyle(StateTone.needsYou.text)
                    .lineLimit(1)
                    .fixedSize()
                    .accessibilityHidden(true)
            }
            if summary.state != .idle {
                HStateMark(kind: summary.state, size: style.markSize)
                    .accessibilityHidden(true)
            }
        }
    }

    private var countText: some View {
        Text("\(summary.count)")
            .font(.caption.monospacedDigit())
            .foregroundStyle(.secondary)
            .lineLimit(1)
            .fixedSize()
            .accessibilityHidden(true)
    }

    private var chevron: some View {
        Image(systemName: "chevron.right")
            .font(.footnote.weight(.semibold))
            .foregroundStyle(.tertiary)
            .rotationEffect(.degrees(expanded ? 90 : 0))
            .accessibilityHidden(true)
    }
}

/// A Smith's row: the project's face, 「acme-api Smith」 and where it runs
/// when there are more; then its state, or what it asks beside a red ring.
/// The row opens its conversation, or with an ask the question under
/// it. Its one trailing control (ui-guidelines 1.4) is 「派活」.
struct HSmithRow: View {
    let hubs: Hubs
    let item: HubSession
    let team: TeamLine
    let card: Interaction?
    /// Where it runs, when its project has Smiths in more than one place.
    var place: String?
    let onOpen: () -> Void

    @Environment(HAsks.self) private var asks
    @Environment(\.dynamicTypeSize) private var size

    var body: some View {
        let asking = asksUser(item)
        let shown = asks.ask(item, asking: asking) { HAsk(item: item, card: card) }
        // What it asks now (card or words): a reply held for its question lets go once that changes.
        let now = asking ? shown?.ask.key : nil
        let ask = shown?.ask
        let name = [HNames.projectKeeper(item.project), place].compactMap { $0 }.joined(separator: " · ")
        let dispatching = asks.dispatching == item.id
        let ownMark = hStateMark(for: item)
        let rowMark: HStateMarkKind = ask != nil ? .asks : (ownMark != .idle ? ownMark : (team.leadersWorking > 0 ? .working : .idle))
        VStack(alignment: .leading, spacing: 10) {
            HStack(spacing: 12) {
                Button { ask != nil ? withAnimation(.smooth) { asks.toggle(item.id) } : onOpen() } label: {
                    HStack(spacing: 12) {
                        ProjectFace(project: Project(name: item.project, sessions: [item]), size: 36)
                        VStack(alignment: .leading, spacing: 2) {
                            HStack(spacing: 6) {
                                Text(name).font(.headline).lineLimit(place == nil ? 1 : 2)
                                if rowMark != .idle {
                                    HStateMark(kind: rowMark, size: 10)
                                        .accessibilityHidden(true)
                                }
                            }
                            if let shown {
                                Text(shown.line).font(.subheadline).foregroundStyle(.secondary).lineLimit(size.isAccessibilitySize ? 4 : 1)
                            } else {
                                Text(stateLineText).font(.subheadline).foregroundStyle(.secondary).lineLimit(size.isAccessibilitySize ? 3 : 1)
                                ParentToldTroubleNote(item: item)
                            }
                        }
                        .frame(maxWidth: .infinity, alignment: .leading)
                    }
                    .contentShape(.rect)
                }
                .buttonStyle(.plain)
                .accessibilityElement(children: .ignore)
                .accessibilityLabel(spoken(name, shown?.line))
                .accessibilityAddTraits(.isButton)
                .accessibilityHint(ask != nil ? (asks.isOpen(item) ? "收起" : "在这里回答") : "打开对话")

                Button {
                    withAnimation(.smooth) { asks.toggleDispatch(item.id) }
                } label: {
                    Image(systemName: dispatching ? "xmark" : "bubble.left")
                        .contentTransition(.symbolEffect(.replace))
                        .font(.body.weight(.medium))
                        .frame(width: 22, height: 22)
                }
                .buttonStyle(.glass)
                .buttonBorderShape(.circle)
                .accessibilityLabel(dispatching ? "收起派活给 \(HNames.projectKeeper(item.project)) 的输入框" : "派活给 \(HNames.projectKeeper(item.project))")
            }
            if asks.isOpen(item) {
                HAskPanel(hubs: hubs, ask: ask ?? HAsk(item: item, card: card), onOpen: onOpen)
                    .transition(.opacity.combined(with: .move(edge: .top)))
            }
            if dispatching {
                HDispatchLine(hubs: hubs, keeper: item)
                    .transition(.opacity.combined(with: .move(edge: .top)))
            }
            if let line = asks.sent[item.id] {
                Button(action: onOpen) {
                    NoticeLine(kind: .success, text: line, goes: true).font(.footnote).contentShape(.rect)
                }
                .buttonStyle(.plain)
                .accessibilityHint("打开对话")
                .transition(.opacity)
            }
        }
        .padding(.vertical, 4)
        .onChange(of: now, initial: true) { _, q in asks.question(item.id, now: q) }
    }

    /// 「2 个 Leader 在干 · 团队页的 hub 快好了」.
    private var stateLineText: String {
        let state = smithState(item, team: team)
        let now = item.nowLine
        return state + (now.isEmpty ? "" : " · " + now)
    }

    private func spoken(_ name: String, _ line: String?) -> String {
        if let line { return "\(name)，\(askSpoken())：\(line)" }
        return "\(name)，\(smithState(item, team: team))"
    }
}

/// A Smith's state in words: its Leaders at work, else its own.
func smithState(_ s: HubSession, team: TeamLine) -> String {
    team.leadersWorking > 0 ? "\(team.leadersWorking) 个 Leader 在干" : s.state == .working ? "工作中" : "空闲"
}

/// A Leader in two lines: its task's face and goal, the time and status mark
/// on the right; then its state in words and what it is on (LeaderStatus),
/// or, when it asks, a red ring and its question. One element for VoiceOver;
/// a waiting one opens its question in place.
struct HLeaderRow: View {
    let hubs: Hubs
    let item: HubSession
    let team: TeamLine
    let card: Interaction?
    /// The sessions under it: a Worker of its waiting on the user puts its
    /// question on this row (askingWorker).
    var children: [HubSession] = []
    let onOpen: () -> Void

    @Environment(HAsks.self) private var asks
    @Environment(Navigator.self) private var nav: Navigator?
    @Environment(\.dynamicTypeSize) private var size

    /// The Worker that asks here, and its card.
    private var worker: (session: HubSession, card: Interaction?)? {
        askingWorker(item, children: children).map { w in (w, hubs.hub(w.hubId)?.fleet.userCard(w.session)) }
    }

    var body: some View {
        let w = worker
        let asking = asksUser(item, children: children)
        let shown = asks.ask(item, asking: asking) { HAsk(item: item, card: w?.card ?? card, worker: w?.session) }
        // What it asks now (card or words): a reply held for its question lets go once that changes.
        let now = asking ? shown?.ask.key : nil
        let ask = shown?.ask
        let status = LeaderStatus(item, team: team)
        let mark: HStateMarkKind = ask != nil ? .asks : hStateMark(for: item, children: children)
        let shape = RowShape(size)
        VStack(alignment: .leading, spacing: 10) {
            Button { ask != nil ? withAnimation(.smooth) { asks.toggle(item.id) } : onOpen() } label: {
                HStack(alignment: .top, spacing: 12) {
                    SessionFace(hubId: item.hubId, session: item.session, project: item.project, size: 32)
                        .accessibilityHidden(true)
                    VStack(alignment: .leading, spacing: 3) {
                        HStack(spacing: 6) {
                            Text(item.goal)
                                .font(.body.weight(mark == .unseen ? .semibold : .regular))
                                .lineLimit(shape == .stacked ? 3 : shape.titleLines)
                            if shape == .inline || ask != nil {
                                Spacer(minLength: 4)
                                if ask != nil {
                                    HStateMark(kind: .asks, size: 10).accessibilityHidden(true)
                                } else {
                                    HTime(item: item).font(.caption).foregroundStyle(.secondary)
                                    if mark != .idle {
                                        HStateMark(kind: mark, size: 9).accessibilityHidden(true)
                                    }
                                }
                            }
                        }
                        // At accessibility text sizes the time moves below the title (ui-guidelines 3.5).
                        if shape == .stacked && ask == nil {
                            HStack(spacing: 6) {
                                HTime(item: item).font(.caption).foregroundStyle(.secondary)
                                if mark != .idle {
                                    HStateMark(kind: mark, size: 9).accessibilityHidden(true)
                                }
                            }
                        }
                        if let shown {
                            Text(shown.line).font(.footnote).foregroundStyle(.secondary).lineLimit(shape == .stacked ? 4 : 1)
                        } else {
                            HStatusLine(item: item, status: status)
                            ParentToldTroubleNote(item: item)
                        }
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                }
                .contentShape(.rect)
            }
            .buttonStyle(.plain)
            .accessibilityElement(children: .ignore)
            .accessibilityLabel(spoken(shown?.line, status, mark))
            .accessibilityAddTraits(.isButton)
            .accessibilityHint(ask != nil ? (asks.isOpen(item, asking: true) ? "收起" : "在这里回答") : "打开 Leader")
            if asks.isOpen(item, asking: ask != nil) {
                // 「打开会话」 on a Worker's question opens that Worker, where its whole card is.
                HAskPanel(hubs: hubs, ask: ask ?? HAsk(item: item, card: card), onOpen: { openAsker(w?.session) })
                    .padding(.leading, 44)
                    .transition(.opacity.combined(with: .move(edge: .top)))
            }
        }
        .padding(.vertical, 2)
        .onChange(of: now, initial: true) { _, q in asks.question(item.id, now: q) }
    }

    private func openAsker(_ worker: HubSession?) {
        guard let worker, let nav else { return onOpen() }
        nav.open(.session(hub: worker.hubId, key: worker.session.ref.key))
    }

    private func spoken(_ line: String?, _ status: LeaderStatus, _ mark: HStateMarkKind) -> String {
        if let line { return "\(item.goal)，\(askSpoken())：\(line)" }
        return [item.goal, mark == .idle ? attentionLabel(item) : mark.label, status.spoken]
            .filter { !$0.isEmpty }.joined(separator: "，")
    }
}

/// 「工作中 · 在比对两种去重办法 · ☑ 1/3 · +58 −12 · 2W · 1 错」: the words
/// cut first, the numbers never (ui-guidelines 7.8); only a failed Worker
/// takes a colour, the lines the diff's.
struct HStatusLine: View {
    let item: HubSession
    let status: LeaderStatus

    @Environment(\.dynamicTypeSize) private var size

    var body: some View {
        let stateText = attentionLabel(item) + (status.doing.isEmpty ? "" : " · " + status.doing)
        Group {
            if RowShape(size) == .stacked {
                // At accessibility text sizes let the text and metrics wrap within
                // the row instead of letting fixedSize() push the whole row off-screen (3.5).
                VStack(alignment: .leading, spacing: 4) {
                    Text(stateText).lineLimit(3)
                    if status.todoTotal > 0 || status.added + status.removed > 0 || status.workers > 0 {
                        FlowLayout(spacing: 6) {
                            if status.todoTotal > 0 {
                                Text("\(Image(systemName: "checklist")) \(status.todoDone)/\(status.todoTotal)")
                            }
                            if status.added + status.removed > 0 {
                                let added = Text("+\(status.added)").foregroundStyle(Color.diffAdded)
                                let removed = Text("−\(status.removed)").foregroundStyle(Color.diffRemoved)
                                Text("\(added) \(removed)")
                            }
                            if status.workers > 0 {
                                let failed = Text(status.failed > 0 ? " · \(status.failed) 错" : "").foregroundStyle(Color.danger)
                                Text("\(status.workers)W\(failed)")
                            }
                        }
                    }
                }
            } else {
                HStack(spacing: 4) {
                    Text(stateText)
                        .lineLimit(1)
                        .layoutPriority(0)
                    Group {
                        if status.todoTotal > 0 {
                            Text("· \(Image(systemName: "checklist")) \(status.todoDone)/\(status.todoTotal)")
                        }
                        if status.added + status.removed > 0 {
                            let added = Text("+\(status.added)").foregroundStyle(Color.diffAdded)
                            let removed = Text("−\(status.removed)").foregroundStyle(Color.diffRemoved)
                            Text("· \(added) \(removed)")
                        }
                        if status.workers > 0 {
                            let failed = Text(status.failed > 0 ? " · \(status.failed) 错" : "").foregroundStyle(Color.danger)
                            Text("· \(status.workers)W\(failed)")
                        }
                    }
                    .fixedSize()
                    .layoutPriority(1)
                }
            }
        }
        .font(.caption.monospacedDigit())
        .foregroundStyle(.secondary)
    }
}

/// How long it has worked this turn, else since it last changed; a minute
/// at a time, redrawing only itself (ui-guidelines 7.8).
struct HTime: View {
    let item: HubSession

    var body: some View {
        TimelineView(.periodic(from: .now, by: 60)) { _ in
            Text(briefTime(item)).monospacedDigit().lineLimit(1).fixedSize()
        }
    }
}

/// A session on its own: its face and goal, what it asks beside a red ring,
/// else its state mark, project and agent.
struct HSoloRow: View {
    let hubs: Hubs
    let item: HubSession
    let card: Interaction?
    let onOpen: () -> Void

    @Environment(HAsks.self) private var asks
    @Environment(\.dynamicTypeSize) private var size

    var body: some View {
        let asking = asksUser(item)
        let shown = asks.ask(item, asking: asking) { HAsk(item: item, card: card) }
        // What it asks now (card or words): a reply held for its question lets go once that changes.
        let now = asking ? shown?.ask.key : nil
        let ask = shown?.ask
        let mark: HStateMarkKind = ask != nil ? .asks : hStateMark(for: item)
        let shape = RowShape(size)
        VStack(alignment: .leading, spacing: 10) {
            Button { ask != nil ? withAnimation(.smooth) { asks.toggle(item.id) } : onOpen() } label: {
                HStack(alignment: shape == .stacked ? .top : .center, spacing: 12) {
                    SessionFace(hubId: item.hubId, session: item.session, project: item.project, size: 32)
                        .accessibilityHidden(true)
                    VStack(alignment: .leading, spacing: 3) {
                        HStack(spacing: 6) {
                            Text(item.goal)
                                .font(.body.weight(mark == .unseen ? .semibold : .regular))
                                .lineLimit(shape == .stacked ? 3 : shape.titleLines)
                            if shape == .inline || ask != nil {
                                Spacer(minLength: 4)
                                if ask != nil {
                                    HStateMark(kind: .asks, size: 10).accessibilityHidden(true)
                                } else {
                                    HTime(item: item).font(.caption).foregroundStyle(.secondary)
                                    if mark != .idle {
                                        HStateMark(kind: mark, size: 9).accessibilityHidden(true)
                                    }
                                }
                            }
                        }
                        // At accessibility text sizes the time moves below the title (ui-guidelines 3.5).
                        if shape == .stacked && ask == nil {
                            HStack(spacing: 6) {
                                HTime(item: item).font(.caption).foregroundStyle(.secondary)
                                if mark != .idle {
                                    HStateMark(kind: mark, size: 9).accessibilityHidden(true)
                                }
                            }
                        }
                        Text(shown?.line ?? where_).font(.footnote).foregroundStyle(.secondary).lineLimit(shape == .stacked ? 4 : 1)
                        if shown == nil {
                            ParentToldTroubleNote(item: item)
                        }
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                }
                .contentShape(.rect)
            }
            .buttonStyle(.plain)
            .accessibilityElement(children: .ignore)
            .accessibilityLabel(shown.map { "\(item.goal)，\(askSpoken())：\($0.line)" } ?? "\(item.goal)，\(where_)" + (mark == .idle ? "" : "，\(mark.label)"))
            .accessibilityAddTraits(.isButton)
            if asks.isOpen(item) {
                HAskPanel(hubs: hubs, ask: ask ?? HAsk(item: item, card: card), onOpen: onOpen)
                    .padding(.leading, 44)
                    .transition(.opacity.combined(with: .move(edge: .top)))
            }
        }
        .padding(.vertical, 2)
        .onChange(of: now, initial: true) { _, q in asks.question(item.id, now: q) }
    }

    /// 「新进展 · payments-api · Codex」.
    private var where_: String {
        [attentionLabel(item), projectTitle(item.project), agentLabel(item.session.agent)].filter { !$0.isEmpty }.joined(separator: " · ")
    }
}

/// A row's question opened in place: the whole command or question first,
/// then the answers, so nothing is allowed from a red dot unseen.
/// - A permission: the command and 「允许这一次」; one that cannot be undone
///   has no allow here, it says so and opens the session (6.4).
/// - One question with a few answers: each a button, the recommended first.
/// - The rest: the session.
/// The outcome is said right here (5.11); a failure stays under it. Answers
/// are light buttons (1.6).
struct HAskPanel: View {
    let hubs: Hubs
    let ask: HAsk
    let onOpen: () -> Void

    @Environment(HAsks.self) private var asks
    @Environment(Navigator.self) private var nav: Navigator?
    @State private var busy: String?
    @State private var error: String?
    @State private var answered = 0
    @State private var failed = 0

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            if let done = asks.held[ask.item.id]?.result {
                HStack(spacing: 6) {
                    Image(systemName: "checkmark").foregroundStyle(StateTone.unread.text)
                        .symbolEffect(.bounce, value: answered)
                    Text(done).lineLimit(2)
                }
                .font(.subheadline)
                .accessibilityElement(children: .combine)
                .transition(.blurReplace)
            } else {
                question
                answers
            }
            if let error {
                NoticeLine(kind: .error, text: error, action: NoticeAction(label: "关掉提示", symbol: "xmark") { self.error = nil })
                    .font(.footnote)
                    .transition(.opacity)
            }
        }
        .padding(12)
        .background(Color(uiColor: .tertiarySystemFill).opacity(0.6), in: .rect(cornerRadius: 14, style: .continuous))
        .animation(.smooth, value: asks.held[ask.item.id])
        .animation(.smooth, value: error)
        .sensoryFeedback(.success, trigger: answered)
        .sensoryFeedback(.error, trigger: failed)
        .accessibilityElement(children: .contain)
        .accessibilityLabel("\(HNames.of(ask.item)) 要你回答的事")
    }

    @ViewBuilder private var question: some View {
        if let p = ask.permission {
            VStack(alignment: .leading, spacing: 6) {
                let subject = permissionSubject(p)
                Text(permissionVerb(p) + (p.reason.trimmed.isEmpty ? "" : "：\(p.reason.trimmed)"))
                    .font(.subheadline)
                // The agent's own words for it, when the command says otherwise.
                if let note = permissionNote(p) {
                    Text(note).font(.footnote).foregroundStyle(.secondary).lineLimit(2)
                }
                Text(subject)
                    .font(.mono)
                    .lineLimit(6)
                    .textSelection(.enabled)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(10)
                    .background(Color(uiColor: .secondarySystemGroupedBackground), in: .rect(cornerRadius: 10))
                    .accessibilityLabel(permissionVerb(p) == "要改" ? "要改的文件：\(subject)" : "要运行的命令：\(subject)")
                if ask.destructive {
                    NoticeLine(kind: .warning, text: destructiveLine(p) + "。打开会话看清楚再定").font(.footnote)
                } else if !offersOnce(p, via: ask.card?.via ?? .unspecified) {
                    // Only wider grants: chosen on the session page's whole card (6.4).
                    NoticeLine(kind: .info, text: "这里不能只允许这一次，打开会话选范围").font(.footnote)
                } else if !showsWhole(p) {
                    // Words about a command, not the command: not allowed unseen.
                    NoticeLine(kind: .info, text: "这里看不到要运行的命令，打开会话看清楚再定").font(.footnote)
                }
            }
        } else if case .trouble = ask.answer, let t = (ask.worker ?? ask.item).session.activeTrouble {
            TroubleHeadlineText(trouble: t).font(.subheadline)
        } else if let who = ask.replyTo {
            // The whole question: it is answered right here.
            Text(who.session.escalation.text.trimmed).font(.subheadline).lineLimit(8).textSelection(.enabled)
        } else if ask.isPlan {
            // Not the plan's markdown cut short: it is read whole on the session page.
            Text(ask.line).font(.subheadline)
        } else if let card = ask.card {
            Text(cardText(card)).font(.subheadline).lineLimit(5).textSelection(.enabled)
        } else {
            Text(ask.line).font(.subheadline)
        }
    }

    @ViewBuilder private var answers: some View {
        if case .reply(let who) = ask.answer {
            VStack(alignment: .leading, spacing: 6) {
                HReplyLine(hubs: hubs, to: who, row: ask.item.id, asked: ask.key) { words, asked, now in
                    let result = "已回答：\(words)"
                    // Held until the hub takes the question back (layout 12.1).
                    asks.hold(ask.item.id, result, line: ask.line, until: asked, now: now)
                    AccessibilityNotification.Announcement(result).post()
                }
                openButton(prominent: false)
            }
        } else {
            choices
        }
    }

    @ViewBuilder private var choices: some View {
        FlowLayout(spacing: 8) {
            switch ask.answer {
            case .allow(let r):
                answerButton("允许这一次", r, result: ask.answered())
                openButton(prominent: false)
            case .choose(let options):
                ForEach(options) { o in
                    answerButton(optionLabel(o), o.resolution, result: ask.answered(optionLabel(o)), recommended: o.primary)
                }
                openButton(prominent: false)
            case .open, .reply:
                openButton(prominent: true)
            case .trouble:
                let target = ask.worker ?? ask.item
                TroubleActionsPanel(
                    hubs: hubs,
                    item: target,
                    inSession: false,
                    showsHeadline: false,
                    compact: true,
                    onOpen: onOpen,
                    onOpenTerminal: { nav?.open(.terminal(hub: target.hubId, key: target.session.ref.key)) }
                )
            }
        }
        .controlSize(.small)
    }

    private func answerButton(_ label: String, _ r: Resolution, result: String, recommended: Bool = false) -> some View {
        Button { answer(label, r, result: result) } label: {
            Text(recommended ? "\(label) \(Text("· 推荐").foregroundStyle(.secondary))" : "\(label)").lineLimit(1)
                .opacity(busy == label ? 0 : 1)
                .overlay { if busy == label { ProgressView().controlSize(.small) } }
        }
        .answerStyle(primary: false)
        .disabled(busy != nil)
    }

    /// 「打开会话」 (「看计划」): plain beside the answers; the one way on
    /// otherwise. The row closes behind it, so a card that comes later is
    /// not found open on return.
    private func openButton(prominent: Bool) -> some View {
        Button(ask.openLabel) {
            asks.expanded = nil
            onOpen()
        }
            .buttonStyle(.borderless)
            .tint(.primary)
            .font(prominent ? .subheadline.weight(.medium) : .subheadline)
            .frame(minHeight: 32)
            .disabled(busy != nil)
    }

    /// One go: a failure stays on the row, never sent again by itself (5.7).
    private func answer(_ label: String, _ r: Resolution, result: String) {
        guard let card = ask.card else { return onOpen() }
        busy = label
        error = nil
        Task {
            if let e = await answerCard(hubs, hub: ask.item.hubId, interaction: card.id, r) {
                error = (ask.permission != nil ? "没允许成：" : "") + e
                failed += 1
            } else {
                answered += 1
                asks.hold(ask.item.id, result, line: ask.line)
                AccessibilityNotification.Announcement(result).post()
            }
            busy = nil
        }
    }
}

/// A question asked in words, answered in place (docs/layout.md 12.1): one
/// line; return sends it as a message to the session that asked (not
/// while the input method composes, 3.6). Sending, the arrow turns; sent,
/// the row says so (5.11); a failure keeps the words and says why under
/// them, and the next try keeps the message id, so it is not sent twice
/// (5.7).
struct HReplyLine: View {
    let hubs: Hubs
    let to: HubSession
    /// The row it is on (HubSession.id): its reply and typing are kept there.
    let row: String
    /// What the row asks (HAsk.key) as the reply is typed.
    let asked: String
    /// Sent: the words, what they answer, and what the row asks now (nil:
    /// nothing; the hub may have taken the question back already).
    let onSent: (String, String, String?) -> Void

    @Environment(HAsks.self) private var asks
    @State private var busy = false
    @State private var error: String?
    @State private var failed = 0
    @FocusState private var focused: Bool

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack(spacing: 8) {
                // One line: return sends; while pinyin is composing, return
                // only commits the marked text (UIKit asks no submit then).
                TextField("回答 \(HNames.of(to))", text: text)
                    .focused($focused)
                    .submitLabel(.send)
                    .onSubmit(send)
                    .padding(.horizontal, 12).padding(.vertical, 8)
                    .background(Color(uiColor: .secondarySystemGroupedBackground), in: .rect(cornerRadius: 18, style: .continuous))
                Button(action: send) {
                    Image(systemName: "arrow.up")
                        .font(.body.weight(.semibold))
                        .frame(width: 22, height: 22)
                        .opacity(busy ? 0 : 1)
                        .overlay { if busy { ProgressView().controlSize(.small) } }
                }
                .buttonStyle(.glass)
                .buttonBorderShape(.circle)
                .disabled(reply.text.trimmed.isEmpty || busy)
                .accessibilityLabel("把回答发给 \(HNames.of(to))")
            }
            if let error {
                NoticeLine(kind: .error, text: error, action: NoticeAction(label: "关掉提示", symbol: "xmark") { self.error = nil })
                    .font(.footnote)
            }
        }
        .sensoryFeedback(.error, trigger: failed)
        .animation(.smooth, value: error)
        // While typing, the page keeps its rows still (7.10).
        .onChange(of: focused) { _, on in
            if on { asks.typing = row } else if asks.typing == row { asks.typing = nil }
        }
        .onDisappear { if asks.typing == row { asks.typing = nil } }
    }

    private var question: String { to.session.escalation.text.trimmed }

    private var reply: HAsks.Reply { asks.reply(row, question: question) }

    private var text: Binding<String> {
        Binding(get: { reply.text }, set: { var r = reply; r.text = $0; asks.setReply(row, r) })
    }

    /// The session as the fleet has it now, and what it asks (HAsk.key);
    /// nil when it asks nothing.
    private func live() -> (session: HubSession, key: String?)? {
        guard let s = hubs.listed().first(where: { $0.id == to.id }) else { return nil }
        let card = hubs.hub(s.hubId)?.fleet.userCard(s.session)
        return (s, asksUser(s) ? HAsk(item: s, card: card).key : nil)
    }

    private func send() {
        var r = reply
        let words = r.text.trimmed
        guard !words.isEmpty, !busy else { return }
        // Still the question typed for, in words only: else not into its agent.
        guard let now = live(), now.key == asked, HAsk.repliable(now.session) else {
            error = "问题变了，打开会话看看"
            failed += 1
            return
        }
        // The same words again (a retry) keep their message id: taken once (5.7).
        let id = r.draft.id(for: words)
        asks.setReply(row, r)
        let q = question
        busy = true
        error = nil
        Task {
            if let e = await hubs.sendMessage(to.hubId, key: to.session.ref.key, text: words, msgID: id) {
                error = "没发出去：\(e)"
                failed += 1
            } else {
                asks.replySent(row, question: q, words: words)
                focused = false
                onSent(words, asked, live()?.key)
            }
            busy = false
        }
    }
}

/// 「派活」 in place: one line under the Keeper's row, for that Keeper. It
/// says where the Keeper runs and how a line lands while it works; return
/// sends (not while the input method composes, 3.6); a failure keeps the
/// words and says why, right here.
struct HDispatchLine: View {
    let hubs: Hubs
    let keeper: HubSession

    @Environment(HAsks.self) private var asks
    @State private var text = ""
    @State private var busy = false
    @State private var error: String?
    @State private var failed = 0
    @State private var sent = 0
    @FocusState private var focused: Bool

    var body: some View {
        let name = HNames.projectKeeper(keeper.project)
        VStack(alignment: .leading, spacing: 6) {
            // Where it runs, and how a line lands while it works; its state
            // is on the row just above (0.4).
            let meta = [keeper.machine, keeper.state == .working ? "工作中，等这轮结束再发" : ""].filter { !$0.isEmpty }.joined(separator: " · ")
            if !meta.isEmpty {
                Text(meta).font(.caption).foregroundStyle(.secondary)
            }
            HStack(spacing: 8) {
                TextField("派活给 \(name)", text: $text, axis: .vertical)
                    .lineLimit(1...4)
                    .focused($focused)
                    .submitLabel(.send)
                    .onSubmit(send)
                    .padding(.horizontal, 12).padding(.vertical, 8)
                    .background(Color(uiColor: .secondarySystemGroupedBackground), in: .rect(cornerRadius: 18, style: .continuous))
                Button(action: send) {
                    Image(systemName: "arrow.up")
                        .font(.body.weight(.semibold))
                        .frame(width: 22, height: 22)
                        .opacity(busy ? 0 : 1)
                        .overlay { if busy { ProgressView().controlSize(.small) } }
                }
                .buttonStyle(.glassProminent)
                .buttonBorderShape(.circle)
                .tint(.ember)
                .disabled(text.trimmed.isEmpty || busy)
                .accessibilityLabel("发给 \(name)")
            }
            if let error {
                NoticeLine(kind: .error, text: error, action: NoticeAction(label: "关掉提示", symbol: "xmark") { self.error = nil })
                    .font(.footnote)
            }
        }
        .sensoryFeedback(.success, trigger: sent)
        .sensoryFeedback(.error, trigger: failed)
        .onAppear { focused = true }
        // While typing, the page keeps its rows still (7.10).
        .onChange(of: focused) { _, on in
            if on { asks.typing = keeper.id } else if asks.typing == keeper.id { asks.typing = nil }
        }
        .onDisappear { if asks.typing == keeper.id { asks.typing = nil } }
    }

    private func send() {
        let words = text.trimmed
        guard !words.isEmpty, !busy else { return }
        busy = true
        error = nil
        let s = keeper.session
        Task {
            switch await hubs.askKeeper(keeper.hubId, project: keeper.project, projectId: keeper.projectId,
                                        machineId: s.ref.machineID, envId: s.ref.envID, cwd: s.cwd, text: words) {
            case .success:
                sent += 1
                text = ""
                focused = false
                asks.didSend(keeper.id, "已发给 \(HNames.projectKeeper(keeper.project))")
                AccessibilityNotification.Announcement("已发给 \(HNames.projectKeeper(keeper.project))").post()
            case .failure(let e):
                error = "没发出去：\(e.text)"
                failed += 1
            }
            busy = false
        }
    }
}
