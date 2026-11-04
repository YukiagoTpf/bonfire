import SwiftUI

/// A project as the lists name it: "其它" for sessions with no workspace
/// and no directory.
func projectTitle(_ name: String) -> String { name.isEmpty ? "其它" : name }

extension View {
    /// The row of the session open beside the list (a wide window): the
    /// rows open sessions themselves, not by the list's selection.
    func openHighlight(_ on: Bool) -> some View {
        listRowBackground(on ? Color.primary.opacity(0.12) : nil)
    }
}

/// Where a list row puts its time and state (docs/ui-guidelines.md 3.5):
/// on the title's line, or, at the accessibility text sizes, at the start
/// of the second line, the title taking up to two lines.
enum RowShape: Equatable {
    case inline, stacked

    init(_ size: DynamicTypeSize) { self = size.isAccessibilitySize ? .stacked : .inline }

    /// How many lines the title may take.
    var titleLines: Int { self == .stacked ? 2 : 1 }
}

/// A session row (docs/layout.md §3.1): its face, its title, the time and
/// the state's dot on the right; under it the project, the agent, the
/// machine and what it does. Only "needs you" is spelled out; unread and
/// needs-you titles are heavier and the others lighter, by more than a
/// step a Chinese font can show (docs/ui-guidelines.md 3.2).
struct SessionRow: View {
    let item: HubSession
    /// Off on the project's own page.
    var showProject = true
    /// Off where the group's title names the machine (0.4).
    var showMachine = true
    /// Waiting for a wakeup: shown quieter.
    var quiet = false
    @Environment(\.dynamicTypeSize) private var size

    var body: some View {
        let s = item.session
        let state = item.state
        let loud = state == .unread || state == .needsYou
        let shape = RowShape(size)
        HStack(alignment: .top, spacing: 12) {
            SessionFace(hubId: item.hubId, session: s, project: item.project)
                .opacity(state == .offline || quiet ? 0.6 : 1)
            VStack(alignment: .leading, spacing: 3) {
                HStack(alignment: .firstTextBaseline, spacing: 6) {
                    Text(s.displayTitle).font(.body.weight(loud ? .semibold : .regular))
                        .foregroundStyle(state == .offline || item.stale || quiet ? .secondary : .primary)
                        .lineLimit(shape.titleLines)
                    if shape == .inline {
                        Spacer(minLength: 4)
                        when
                    }
                }
                if shape == .stacked { when }
                line.font(.subheadline).foregroundStyle(.secondary).lineLimit(2)
            }
        }
        .padding(.vertical, 2)
        .accessibilityElement(children: .combine)
    }

    /// The time and the state's dot: after the title, or a line of their own.
    private var when: some View {
        let s = item.session
        let state = item.state
        let dot = StateDot(state: state, size: 8)
            .alignmentGuide(.firstTextBaseline) { $0[VerticalAlignment.center] + 4 }
        let time = TimelineView(.everyMinute) { _ in
            // A working one: since its turn started.
            Text(ago(state == .working ? workingSince(s) : s.updatedAtMs)).font(.caption).foregroundStyle(.tertiary)
        }
        return HStack(alignment: .firstTextBaseline, spacing: 6) {
            if RowShape(size) == .stacked {
                dot
                time
            } else {
                time
                dot
            }
        }
    }

    /// "需要你 · bonfire · Claude · my-mac · 运行 npm test".
    private var line: Text {
        let s = item.session
        let state = item.state
        var parts: [Text] = []
        if state == .needsYou {
            parts.append(Text("需要你" + (s.pendingInteractions > 1 ? " \(s.pendingInteractions)" : ""))
                .fontWeight(.semibold).foregroundStyle(StateTone.needsYou.text))
        }
        // Being written on some device (docs/architecture.md §8.6).
        if !s.draft.text.isEmpty {
            parts.append(Text("\(Image(systemName: "pencil")) 草稿").foregroundStyle(.tint))
        }
        let meta = [showProject ? projectTitle(item.project) : "", agentLabel(s.agent), showMachine ? item.machine : ""].filter { !$0.isEmpty }
        if !meta.isEmpty { parts.append(Text(meta.joined(separator: " · "))) }
        if state == .working && s.activitySinceMs > 0 {
            // What it does now (docs/ui-polish.md U1). An icon in the text,
            // at its size: a Label in a list row gets the row's large icon.
            parts.append(Text("\(Image(systemName: toolSymbol(s.activityKind))) \(activityLabel(s.activityKind, s.activity))"))
        } else if item.waiting {
            parts.append(Text("待唤醒"))
        } else if !s.lastText.isEmpty {
            parts.append(Text(preview(s.lastText)))
        }
        return parts.dropFirst().reduce(parts.first ?? Text("")) { Text("\($0) · \($1)") }
    }
}

/// A session row that opens the session, with what a swipe and a long
/// press do to it.
struct SessionItem: View {
    let hubs: Hubs
    let item: HubSession
    var showProject = true
    var showMachine = true
    var quiet = false
    @Environment(Navigator.self) private var nav
    @Environment(\.appActions) private var actions

    var body: some View {
        let route = Route.session(hub: item.hubId, key: item.session.ref.key)
        let s = item.session
        Button { nav.open(route) } label: {
            SessionRow(item: item, showProject: showProject, showMachine: showMachine, quiet: quiet).contentShape(.rect)
        }
        .openHighlight(nav.wide && nav.detail == route)
        // The long press's actions, named for VoiceOver too (10.2).
        .accessibilityActions {
            if item.state == .unread {
                Button("标为看过") { hubs.markSeen(item.hubId, key: s.ref.key) }
            }
            if !item.stale, hubs.hub(item.hubId)?.canSetEmoji == true {
                Button("换头像") { actions.changeAvatar(item.hubId, s.ref.key) }
            }
            if !item.stale, hubs.hub(item.hubId)?.canRename == true {
                Button("改名字") { actions.rename(item.hubId, s.ref.key) }
            }
        }
        .swipeActions(edge: .leading) {
            if item.state == .unread {
                // The system's grey: the state's green is for the state (4.3).
                Button("标为看过", systemImage: "checkmark") { hubs.markSeen(item.hubId, key: s.ref.key) }
            }
        }
        .contextMenu {
            if item.state == .unread {
                Button("标为看过", systemImage: "checkmark") { hubs.markSeen(item.hubId, key: s.ref.key) }
            }
            if showProject {
                Button("打开项目 \(projectTitle(item.project))", systemImage: "folder") { nav.open(.project(item.project)) }
            }
            if !item.stale, hubs.hub(item.hubId)?.canSetEmoji == true {
                Button("换头像", systemImage: "face.smiling") { actions.changeAvatar(item.hubId, s.ref.key) }
            }
            if !item.stale, hubs.hub(item.hubId)?.canRename == true {
                Button("改名字", systemImage: "character.cursor.ibeam") { actions.rename(item.hubId, s.ref.key) }
            }
            if !s.cwd.isEmpty {
                Button("复制目录", systemImage: "doc.on.doc") { UIPasteboard.general.string = s.cwd }
            }
            if let cmd = s.resumeCommand {
                Button("复制恢复命令", systemImage: "doc.on.doc") { UIPasteboard.general.string = cmd }
            }
        }
    }
}

/// A project row (docs/layout.md §3.2): its tile, its name, how many of its
/// sessions need you, work and wait unread, where it runs, and when it last
/// did something.
struct ProjectRow: View {
    let project: Project
    /// In place of where it runs (on a machine's page).
    var subtitle: String?
    @Environment(\.dynamicTypeSize) private var size

    var body: some View {
        let p = project
        let counts = StateCounts(needsYou: p.count(.needsYou), working: p.count(.working), unread: p.count(.unread))
        let time = TimelineView(.everyMinute) { _ in
            Text(ago(p.lastActiveMs)).font(.caption).foregroundStyle(.tertiary)
        }
        HStack(spacing: 12) {
            ProjectFace(project: p)
            VStack(alignment: .leading, spacing: 3) {
                // Large text: the time and the counts on a line of their own,
                // the title and where it runs on two lines each (3.5).
                if RowShape(size) == .stacked {
                    Text(projectTitle(p.name)).font(.body).lineLimit(2)
                    HStack(spacing: 8) {
                        time
                        counts
                    }
                    Text(subtitle ?? whereLine(p)).font(.subheadline).foregroundStyle(.secondary).lineLimit(2)
                } else {
                    HStack(alignment: .firstTextBaseline, spacing: 6) {
                        Text(projectTitle(p.name)).font(.body).lineLimit(1)
                        Spacer(minLength: 4)
                        time
                    }
                    HStack(spacing: 6) {
                        Text(subtitle ?? whereLine(p)).font(.subheadline).foregroundStyle(.secondary).lineLimit(1)
                        Spacer(minLength: 4)
                        counts.fixedSize()
                    }
                }
            }
        }
        .padding(.vertical, 2)
        .accessibilityElement(children: .combine)
    }

    /// "my-mac · my-pc · 3 个会话", or "已结束 4 个" when none runs.
    private func whereLine(_ p: Project) -> String {
        let n = p.running.count
        return (p.machines + [n > 0 ? "\(n) 个会话" : "已结束 \(p.ended.count) 个"]).joined(separator: " · ")
    }
}

/// How many need you, work and wait unread: a dot and a number each, the
/// zeros left out.
struct StateCounts: View {
    let needsYou: Int
    let working: Int
    let unread: Int

    var body: some View {
        HStack(spacing: 8) {
            ForEach([(SessionState.needsYou, needsYou), (.working, working), (.unread, unread)], id: \.0) { st, n in
                if n > 0 {
                    HStack(spacing: 3) {
                        Circle().fill(StateTone.of(st).dot).frame(width: 7, height: 7)
                        Text("\(n)").font(.caption.weight(.medium)).foregroundStyle(.secondary)
                            .contentTransition(.numericText(value: Double(n)))
                    }
                    .accessibilityElement(children: .ignore)
                    .accessibilityLabel("\(n) 个\(stateLabel(st))")
                }
            }
        }
    }
}

/// What a list says while it has no computer to show (docs/ui-guidelines.md
/// 5.1, 5.2): connecting, with a spinner, while no hub has answered and
/// nothing is cached; how to add one once a hub answered with none. A hub
/// out of reach or turned away says so in its own line.
struct NoMachinesRow: View {
    let hubs: Hubs

    var body: some View {
        if hubs.hubs.contains(where: { $0.status.isOnline }) {
            AddMachineHint()
        } else if hubs.hubs.contains(where: { if case .connecting = $0.status { true } else { false } }) {
            NoticeLine(kind: .progress, text: "正在连接 Firelink…").font(.subheadline)
        }
    }
}

/// How a computer joins a hub, with the hub's command to copy: the app
/// cannot add one itself yet (docs/architecture.md §11).
struct AddMachineHint: View {
    @State private var copied = 0

    var body: some View {
        NoticeLine(kind: .info, text: "在 Firelink 上运行 firelink kindle machine <名字>，再到电脑上运行它打出的命令，电脑就加进来了",
                   action: NoticeAction(label: "复制 Firelink 上的命令", symbol: copied > 0 ? "checkmark" : "doc.on.doc") {
                       UIPasteboard.general.string = "firelink kindle machine "
                       copied += 1
                   })
            .font(.subheadline)
            .sensoryFeedback(.success, trigger: copied)
    }
}

/// An agent's last words as one plain paragraph: no Markdown marks, no breaks.
func preview(_ markdown: String) -> String {
    let lines = markdown.split(whereSeparator: \.isNewline)
        .map { $0.trimmingCharacters(in: .whitespaces) }
        .filter { !$0.isEmpty && !$0.hasPrefix("```") }
        .map { $0.replacing(/^(#+|[-*+>]|\d+\.)\s+/, with: "") }
    let text = lines.joined(separator: " ")
    let opts = AttributedString.MarkdownParsingOptions(interpretedSyntax: .inlineOnlyPreservingWhitespace)
    return (try? AttributedString(markdown: CJKEmphasis.fix(text), options: opts)).map { String($0.characters) } ?? text
}
