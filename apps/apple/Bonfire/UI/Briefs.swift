import SwiftUI

// Briefs on cards (docs/layout.md §11): a session as what it is for, where
// it stands and what it wants of you, in three lines at most. Colour only
// in the state dot and the bar on the left of one waiting on you.

/// The attention's own word and dot (docs/ui-guidelines.md 4.3, 11.8).
func attentionLabel(_ s: HubSession) -> String {
    switch s.attention {
    case .waitingOnYou: HNames.waiting
    case .new: "新进展"
    case .running: "工作中"
    case .archived: s.session.doneAtMs > 0 ? "熄火" : "已归档"
    default: s.state == .working ? "工作中" : s.waiting ? "待唤醒" : s.running ? "空闲" : "已结束"
    }
}

func attentionState(_ s: HubSession) -> SessionState {
    switch s.attention {
    case .waitingOnYou: .needsYou
    case .new: .unread
    case .running: .working
    default: s.state == .working ? .working : s.running ? .idle : .offline
    }
}

/// "25 分钟" while it works; else when it last changed.
func briefTime(_ s: HubSession, card: Interaction? = nil) -> String {
    if s.waitsOnYou {
        let at = s.session.escalation.atMs > 0 ? s.session.escalation.atMs : card?.createdAtMs ?? s.session.updatedAtMs
        return ago(at)
    }
    if s.state == .working { return elapsed(since: workingSince(s.session)) }
    return ago(s.session.updatedAtMs)
}

/// A brief as a card: the task's face and goal, where it stands (or what it
/// wants decided), then its state, team and time. One waiting on you has a
/// red bar on its left and its answer on the card.
struct BriefCard: View {
    let item: HubSession
    var team = TeamLine()
    /// The user's card waiting in it, for the answer on the card.
    var card: Interaction?
    /// Said already by the group's title (ui-guidelines 0.4): left out.
    var showsProject = false
    var compact = false
    /// Its hub, to fetch the files its question came with.
    var link: HubLink?
    /// Who asked first, when it passes on someone else's question.
    var asker: String?
    var hubs: Hubs? = nil
    let onAnswer: (Resolution) async -> String?
    let onOpen: () -> Void

    @Environment(\.dynamicTypeSize) private var size
    @Environment(Navigator.self) private var nav: Navigator?

    var body: some View {
        let waits = item.waitsOnYou
        let trouble = waits && item.session.hasUserFacingTrouble ? item.session.activeTrouble : nil
        HStack(alignment: .top, spacing: 12) {
            SessionFace(hubId: item.hubId, session: item.session, project: item.project, size: compact ? 28 : 36)
                .accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 8) {
            VStack(alignment: .leading, spacing: 4) {
                Text(item.goal)
                    .font(compact ? .subheadline.weight(.semibold) : .headline)
                    .lineLimit(size.isAccessibilitySize ? 3 : 1)
                // A permission as 「要运行 <the command>」, not the agent's words for it (6.4).
                if let trouble {
                    TroubleHeadlineText(trouble: trouble)
                        .font(compact ? .footnote : .subheadline)
                        .foregroundStyle(.secondary)
                        .lineLimit(size.isAccessibilitySize ? 4 : 1)
                } else {
                    let second = waits ? (item.askLine ?? card.map(cardLine) ?? item.nowLine) : item.nowLine
                    if !second.isEmpty {
                        Text(second)
                            .font(compact ? .footnote : .subheadline)
                            .foregroundStyle(.secondary)
                            .lineLimit(size.isAccessibilitySize ? 4 : 1)
                    }
                }
                metaLine
                ParentToldTroubleNote(item: item)
                // Big text: the answer under the lines, not squeezing them (3.5).
                if waits && size.isAccessibilitySize && trouble == nil {
                    CardAnswer(card: card, onAnswer: onAnswer, onOpen: onOpen).padding(.top, 4)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            // The words one element that opens the session; the answer its own (10.2).
            .accessibilityElement(children: .combine)
            .accessibilityAddTraits(.isButton)
            .accessibilityAction { onOpen() }
                if trouble != nil, let hubs {
                    TroubleActionsPanel(
                        hubs: hubs,
                        item: item,
                        inSession: false,
                        showsHeadline: false,
                        compact: compact,
                        onOpen: onOpen,
                        onOpenTerminal: { nav?.open(.terminal(hub: item.hubId, key: item.session.ref.key)) }
                    )
                }
                // Each file its own element, opened in place (10.2).
                if waits, let files = escalationFiles {
                    EscalationFiles(files: item.session.escalation.attachments)
                        .environment(\.blobSource, files)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            if waits && !size.isAccessibilitySize && trouble == nil {
                CardAnswer(card: card, onAnswer: onAnswer, onOpen: onOpen)
                    .frame(maxHeight: .infinity, alignment: .bottom)
            }
        }
        .contentShape(.rect)
    }

    private var escalationFiles: BlobSource? { escalationSource(item, link) }

    private var metaLine: some View {
        HStack(spacing: 6) {
            if !item.waitsOnYou {
                StateDot(state: attentionState(item), size: 7).accessibilityHidden(true)
            }
            Text(meta).lineLimit(size.isAccessibilitySize ? 3 : 1)
        }
        .font(.caption)
        .foregroundStyle(.secondary)
    }

    /// "工作中 · 4 个 Worker · 1 个出错 · 25 分钟".
    private var meta: String {
        var parts = [attentionLabel(item)]
        if item.waitsOnYou, let asker { parts.append("来自 \(asker)") }
        if showsProject { parts.append(projectTitle(item.project)) }
        if team.workers > 0 { parts.append("\(team.workers) 个 Worker") }
        if team.failed > 0 { parts.append("\(team.failed) 个出错") }
        if item.session.muted { parts.append("静音") }
        let t = briefTime(item, card: card)
        if !t.isEmpty { parts.append(t) }
        return parts.joined(separator: " · ")
    }
}

/// What a waiting card's answer is: 「允许」 (this once) for a permission one
/// tap may allow, a menu of a question's quick answers, else 「回答」 to the
/// session. A permission never gets the menu: its wider grants are a second
/// tap on the session page's whole card (ui-guidelines 6.4).
enum CardReply {
    case allow(QuickAnswer)
    case menu([QuickAnswer])
    case open
}

func cardReply(_ card: Interaction?) -> CardReply {
    guard let card else { return .open }
    let quick = quickAnswers(card)
    if case .permission = card.content {
        return allowsOnceAway(card) ? quick.first.map(CardReply.allow) ?? .open : .open
    }
    return quick.isEmpty ? .open : .menu(quick)
}

/// The answer on a waiting card: "允许" for a permission, a menu of the
/// quick answers for a question, else "回答", which opens the session.
struct CardAnswer: View {
    let card: Interaction?
    let onAnswer: (Resolution) async -> String?
    let onOpen: () -> Void

    @State private var busy = false
    @State private var failed = 0
    @State private var answered = 0

    var body: some View {
        Group {
            switch cardReply(card) {
            case .allow(let allow):
                Button { run(allow.resolution) } label: { label("允许") }
                    .accessibilityLabel("允许：\(card.map(cardLine) ?? "")")
            case .menu(let quick):
                Menu {
                    ForEach(quick) { q in
                        Button(q.label) { run(q.resolution) }
                    }
                    Divider()
                    Button("打开会话", systemImage: "arrow.right") { onOpen() }
                } label: { label("回答") }
                .accessibilityLabel("回答：\(card.map(cardLine) ?? "")")
            case .open:
                Button(action: onOpen) { label("回答") }
                    .accessibilityLabel(card.map { "回答，打开会话：\(cardLine($0))" } ?? "回答，打开会话")
            }
        }
        .answerStyle(primary: false)
        .buttonBorderShape(.capsule)
        .controlSize(.small)
        .disabled(busy)
        .sensoryFeedback(.success, trigger: answered)
        .sensoryFeedback(.error, trigger: failed)
    }

    private func label(_ text: String) -> some View {
        Text(text).lineLimit(1).fixedSize()
            .opacity(busy ? 0 : 1)
            .overlay { if busy { ProgressView().controlSize(.small) } }
    }

    /// One-off: a failure shows on the session page, not retried
    /// (ui-guidelines 5.7); the card stays as it was.
    private func run(_ r: Resolution) {
        busy = true
        Task {
            if await onAnswer(r) == nil { answered += 1 } else { failed += 1; onOpen() }
            busy = false
        }
    }
}

/// A project's keeper as a row: its face, "<项目> Keeper", what it and its
/// leaders do, its last words, and its leaders' small faces.
struct KeeperRow: View {
    let item: HubSession
    let team: TeamLine
    let leaders: [HubSession]
    /// Its hub, to fetch the files its question came with.
    var link: HubLink?
    /// Who asked first, when it passes on a leader's question.
    var asker: String?
    /// Where it runs, after its name, when its project has keepers on more
    /// than one machine: "my-mac", "my-mac · Firelink" (docs/layout.md §11.2).
    var place: String?
    var hubs: Hubs? = nil
    var onOpen: (() -> Void)? = nil
    @Environment(\.dynamicTypeSize) private var size
    @Environment(Navigator.self) private var nav: Navigator?

    var body: some View {
        // Big text: more lines, no faces on the right (ui-guidelines 3.5).
        let big = size.isAccessibilitySize
        let trouble = item.waitsOnYou && item.session.hasUserFacingTrouble ? item.session.activeTrouble : nil
        HStack(alignment: .top, spacing: 12) {
            ProjectFace(project: Project(name: item.project, sessions: [item]), size: 36)
                .accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 8) {
            VStack(alignment: .leading, spacing: 4) {
                // Where it runs wraps onto a second line, not cut: it is what
                // tells two apart.
                Text([HNames.projectKeeper(item.project), place].compactMap { $0 }.joined(separator: " · "))
                    .font(.headline).lineLimit(place == nil ? (big ? 2 : 1) : (big ? 4 : 2))
                HStack(spacing: 6) {
                    StateDot(state: dotState, size: 7).accessibilityHidden(true)
                    Text(stateLine).lineLimit(big ? 2 : 1)
                }
                .font(.caption).foregroundStyle(.secondary)
                // Waiting on you: its question, not where it stands.
                if let trouble {
                    TroubleHeadlineText(trouble: trouble)
                        .font(.subheadline).foregroundStyle(.secondary).lineLimit(big ? 4 : 2)
                } else {
                    let line = item.waitsOnYou ? (item.askLine ?? item.nowLine) : item.nowLine
                    if !line.isEmpty {
                        Text(line).font(.subheadline).foregroundStyle(.secondary).lineLimit(big ? 4 : item.waitsOnYou ? 2 : 1)
                    }
                }
                ParentToldTroubleNote(item: item)
            }
            .accessibilityElement(children: .combine)
            .accessibilityAddTraits(.isButton)
                if trouble != nil, let hubs {
                    TroubleActionsPanel(
                        hubs: hubs,
                        item: item,
                        inSession: false,
                        showsHeadline: false,
                        compact: true,
                        onOpen: onOpen,
                        onOpenTerminal: { nav?.open(.terminal(hub: item.hubId, key: item.session.ref.key)) }
                    )
                }
                // Each file its own element, opened in place (10.2).
                if item.waitsOnYou, let files = escalationSource(item, link) {
                    EscalationFiles(files: item.session.escalation.attachments)
                        .environment(\.blobSource, files)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            if !big { LeaderFaces(leaders: leaders).accessibilityHidden(true) }
        }
        .contentShape(.rect)
    }

    private var dotState: SessionState {
        if item.waitsOnYou { return .needsYou }
        return team.leaders > 0 || item.state == .working ? .working : .idle
    }

    /// "等你 · 2 个 Leader 在干" / "2 个 Leader 在干" / "空闲".
    private var stateLine: String {
        let n = max(team.leaders, leaders.count)
        var parts: [String] = []
        if item.waitsOnYou { parts.append("等你") }
        if item.waitsOnYou, let asker { parts.append("来自 \(asker)") }
        if n > 0 {
            parts.append("\(n) 个 Leader 在干")
        } else if !item.waitsOnYou {
            parts.append(item.state == .working ? "工作中" : "空闲")
        }
        return parts.joined(separator: " · ")
    }
}

/// Up to three leaders' faces, overlapping, then "+N".
struct LeaderFaces: View {
    let leaders: [HubSession]

    var body: some View {
        HStack(spacing: -6) {
            // The task's emoji alone: at this size the agent's corner is noise.
            ForEach(leaders.prefix(3)) { l in
                RoundedRectangle(cornerRadius: 7, style: .continuous)
                    .fill(Color(uiColor: .tertiarySystemFill))
                    .overlay {
                        if l.session.emoji.isEmpty {
                            Text(monogram(l.goal)).font(.caption2.weight(.semibold)).foregroundStyle(.secondary)
                        } else {
                            Text(l.session.emoji).font(.system(size: 14))
                        }
                    }
                    .frame(width: 24, height: 24)
                    .background(Color(uiColor: .secondarySystemGroupedBackground), in: .rect(cornerRadius: 8).inset(by: -1.5))
            }
            if leaders.count > 3 {
                Text("+\(leaders.count - 3)")
                    .font(.caption2.weight(.semibold)).foregroundStyle(.secondary)
                    .frame(minWidth: 24, minHeight: 24)
                    .background(Color(uiColor: .tertiarySystemFill), in: .rect(cornerRadius: 7))
            }
        }
    }
}

/// The waiting card's background: the card's, with a 3-point red bar on
/// its left.
struct BriefBackground: View {
    let waits: Bool
    /// Its session is open beside the list (a wide window).
    var open = false

    var body: some View {
        Color(uiColor: .secondarySystemGroupedBackground)
            .overlay { if open { Color.primary.opacity(0.08) } }
            .overlay(alignment: .leading) {
                if waits { StateTone.needsYou.dot.frame(width: 3) }
            }
    }
}

/// Where a question's files are fetched from: the session that has them
/// (files_from), else the one asking; nil: it has none.
func escalationSource(_ item: HubSession, _ link: HubLink?) -> BlobSource? {
    guard let key = item.session.escalationFilesKey, let link else { return nil }
    return BlobSource(link: link, session: key)
}

extension SessionSummary {
    /// The session whose machine has its question's files, to fetch them
    /// with; nil: the question has none.
    var escalationFilesKey: String? {
        let e = escalation
        guard hasEscalation, !e.attachments.isEmpty else { return nil }
        return (e.hasFilesFrom ? e.filesFrom : ref).key
    }
}

/// The files a question came with, on its card: images small, side by
/// side; other files as cards, two at most and a count of the rest.
struct EscalationFiles: View {
    let files: [Attachment]

    var body: some View {
        let images = files.filter(\.isImage)
        let others = files.filter { !$0.isImage }
        VStack(alignment: .leading, spacing: 6) {
            if !images.isEmpty { ImageRow(images: images, height: 72) }
            ForEach(others.prefix(2), id: \.blobID) { FileCard(file: $0) }
            if others.count > 2 {
                Text("还有 \(others.count - 2) 个文件，在会话里").font(.caption).foregroundStyle(.secondary)
            }
        }
    }
}

extension Fleet {
    /// Who asked first, for a question passed on: "Leader <its task>";
    /// nil when it asks itself or the asker is not known.
    func asker(of s: SessionSummary) -> String? {
        let e = s.escalation
        guard s.hasEscalation, e.hasFrom, e.from.key != s.ref.key, let a = sessions[e.from.key] else { return nil }
        let name = a.displayTitle
        return a.role == .leader ? "Leader \(name)" : a.role == .worker ? "Worker \(name)" : name
    }
}
