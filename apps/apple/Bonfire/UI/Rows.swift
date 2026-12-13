import SwiftUI

/// A project as the lists name it: "其它" for sessions with no workspace
/// and no directory.
func projectTitle(_ name: String) -> String { name.isEmpty ? "其它" : name }

extension View {
    /// The row of the session open beside the list (a wide window): the
    /// rows open sessions themselves, not by the list's selection.
    func openHighlight(_ on: Bool) -> some View {
        listRowBackground(on ? Color.surfaceSelected : nil)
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

// MARK: - Shared Row Anatomy (design-system 3.5)

/// Fixed leading slot widths so every row title in a list aligns on one vertical line
/// (docs/design-system.md 3.5).
nonisolated enum RowLeadingSlot: Equatable, Sendable {
    /// 16 pt fixed slot for status marks, disclosure chevrons, and online/offline rings.
    case mark
    /// 28 pt fixed slot for compact/sidebar avatars (iPad sidebar, compact lists).
    case avatarCompact
    /// 32 pt fixed slot for phone avatars (projects, sessions, solo groups).
    case avatar

    var width: CGFloat {
        switch self {
        case .mark: HStateMark.slotSize
        case .avatarCompact: 28
        case .avatar: 32
        }
    }
}

/// Horizontal gap and minimum hit height by pointer/surface density (design-system 3.5).
nonisolated enum RowDensity: Equatable, Sendable {
    /// Phone / touch lists: 12 pt gap, 44 pt minimum tap target.
    case phone
    /// iPad sidebar / compact lists: 10 pt gap, 36 pt minimum target.
    case compact

    var spacing: CGFloat {
        switch self {
        case .phone: Space.lg
        case .compact: 10
        }
    }

    var minHeight: CGFloat {
        switch self {
        case .phone: 44
        case .compact: 36
        }
    }

    /// Indentation for a nested child row so its leading edge aligns with the parent's title
    /// (`leadingSlot.width + spacing`, design-system 3.5).
    func childIndent(for slot: RowLeadingSlot) -> CGFloat {
        slot.width + spacing
    }
}

/// Shared row anatomy (docs/design-system.md 3.5):
/// `[Leading (fixed 16/28/32)] [gap 12/10] [Title (500, 1 line) + Subtitle (1 line)] [Meta (tabular-nums)] [<= 1 Trailing control]`
///
/// State never changes title weight (3.2); offline/muted rows use secondary/tertiary text
/// colours rather than opacity (3.3). No text links belong in a row (3.5).
struct BonfireRow<Leading: View, Subtitle: View, Meta: View, Trailing: View>: View {
    let leadingSlot: RowLeadingSlot
    var density: RowDensity = .phone
    var alignment: VerticalAlignment = .center
    let title: String
    var titleColor: Color = .textPrimary
    var titleLineLimit: Int? = nil
    @ViewBuilder let leading: () -> Leading
    @ViewBuilder let subtitle: () -> Subtitle
    @ViewBuilder let meta: () -> Meta
    @ViewBuilder let trailing: () -> Trailing

    @Environment(\.dynamicTypeSize) private var typeSize

    var body: some View {
        let shape = RowShape(typeSize)
        HStack(alignment: shape == .stacked ? .top : alignment, spacing: density.spacing) {
            leading()
                .frame(width: leadingSlot.width, alignment: .center)

            VStack(alignment: .leading, spacing: Space.xxs) {
                HStack(alignment: .firstTextBaseline, spacing: Space.sm) {
                    Text(title)
                        .font(.rowTitle)
                        .foregroundStyle(titleColor)
                        .lineLimit(titleLineLimit ?? shape.titleLines)
                    if shape == .inline {
                        Spacer(minLength: Space.xs)
                        meta()
                            .font(.rowMeta)
                            .foregroundStyle(Color.textTertiary)
                            .fixedSize()
                    }
                }
                if shape == .stacked {
                    meta()
                        .font(.rowMeta)
                        .foregroundStyle(Color.textTertiary)
                }
                subtitle()
                    .font(.rowSubtitle)
                    .foregroundStyle(Color.textSecondary)
                    .lineLimit(shape == .stacked ? 3 : 1)
            }
            .frame(maxWidth: .infinity, alignment: .leading)

            trailing()
        }
        .padding(.vertical, Space.xxs)
        .contentShape(.rect)
    }
}

extension BonfireRow where Subtitle == EmptyView {
    init(
        leadingSlot: RowLeadingSlot,
        density: RowDensity = .phone,
        alignment: VerticalAlignment = .center,
        title: String,
        titleColor: Color = .textPrimary,
        titleLineLimit: Int? = nil,
        @ViewBuilder leading: @escaping () -> Leading,
        @ViewBuilder meta: @escaping () -> Meta,
        @ViewBuilder trailing: @escaping () -> Trailing
    ) {
        self.init(
            leadingSlot: leadingSlot,
            density: density,
            alignment: alignment,
            title: title,
            titleColor: titleColor,
            titleLineLimit: titleLineLimit,
            leading: leading,
            subtitle: { EmptyView() },
            meta: meta,
            trailing: trailing
        )
    }
}

extension BonfireRow where Meta == EmptyView {
    init(
        leadingSlot: RowLeadingSlot,
        density: RowDensity = .phone,
        alignment: VerticalAlignment = .center,
        title: String,
        titleColor: Color = .textPrimary,
        titleLineLimit: Int? = nil,
        @ViewBuilder leading: @escaping () -> Leading,
        @ViewBuilder subtitle: @escaping () -> Subtitle,
        @ViewBuilder trailing: @escaping () -> Trailing
    ) {
        self.init(
            leadingSlot: leadingSlot,
            density: density,
            alignment: alignment,
            title: title,
            titleColor: titleColor,
            titleLineLimit: titleLineLimit,
            leading: leading,
            subtitle: subtitle,
            meta: { EmptyView() },
            trailing: trailing
        )
    }
}

extension BonfireRow where Trailing == EmptyView {
    init(
        leadingSlot: RowLeadingSlot,
        density: RowDensity = .phone,
        alignment: VerticalAlignment = .center,
        title: String,
        titleColor: Color = .textPrimary,
        titleLineLimit: Int? = nil,
        @ViewBuilder leading: @escaping () -> Leading,
        @ViewBuilder subtitle: @escaping () -> Subtitle,
        @ViewBuilder meta: @escaping () -> Meta
    ) {
        self.init(
            leadingSlot: leadingSlot,
            density: density,
            alignment: alignment,
            title: title,
            titleColor: titleColor,
            titleLineLimit: titleLineLimit,
            leading: leading,
            subtitle: subtitle,
            meta: meta,
            trailing: { EmptyView() }
        )
    }
}

/// A session row (docs/design-system.md 3.5, docs/layout.md §3.1): fixed 32 pt
/// avatar slot, title 500 (never altered by state), one subtitle line, time and
/// status mark.
struct SessionRow: View {
    let item: HubSession
    /// Off on the project's own page.
    var showProject = true
    /// Off where the group's title names the machine (0.4).
    var showMachine = true
    /// Waiting for a wakeup: shown quieter.
    var quiet = false

    var body: some View {
        let s = item.session
        let state = item.state
        let muted = state == .offline || item.stale || quiet
        BonfireRow(
            leadingSlot: .avatar,
            alignment: .top,
            title: s.displayTitle,
            titleColor: muted ? .textSecondary : .textPrimary
        ) {
            SessionFace(hubId: item.hubId, session: s, project: item.project, size: RowLeadingSlot.avatar.width)
        } subtitle: {
            VStack(alignment: .leading, spacing: Space.xxs) {
                line
                ParentToldTroubleNote(item: item)
            }
        } meta: {
            HStack(spacing: Space.xs) {
                TimelineView(.everyMinute) { _ in
                    Text(ago(state == .working ? workingSince(s) : s.updatedAtMs))
                }
                HStateMark(kind: markKind(for: state), size: 9, slot: false)
                    .accessibilityHidden(true)
            }
        }
        .accessibilityElement(children: .combine)
    }

    private func markKind(for state: SessionState) -> HStateMarkKind {
        switch state {
        case .needsYou: .asks
        case .working: .working
        case .unread: .unseen
        case .offline: .offline
        default: .idle
        }
    }

    /// "待处理 · bonfire · Claude · my-mac · 运行 npm test".
    private var line: Text {
        let s = item.session
        let state = item.state
        var parts: [Text] = []
        if state == .needsYou {
            parts.append(Text("待处理" + (s.pendingInteractions > 1 ? " \(s.pendingInteractions)" : ""))
                .foregroundStyle(StateTone.needsYou.text))
        }
        // Being written on some device (docs/architecture.md §8.6).
        if !s.draft.text.isEmpty {
            parts.append(Text("\(Image(systemName: "pencil")) 草稿").foregroundStyle(.tint))
        }
        let meta = [showProject ? projectTitle(item.project) : "", agentLabel(s.agent), showMachine ? item.machine : ""].filter { !$0.isEmpty }
        if !meta.isEmpty { parts.append(Text(meta.joined(separator: " · "))) }
        if state == .working && s.activitySinceMs > 0 {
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
    /// Asks before ending it (endConfirmation); nil: no end here.
    var onEnd: ((HubSession) -> Void)?
    @Environment(Navigator.self) private var nav
    @Environment(NoticeBoard.self) private var board: NoticeBoard?

    var body: some View {
        let route = Route.session(hub: item.hubId, key: item.session.ref.key)
        Button { nav.open(route) } label: {
            SessionRow(item: item, showProject: showProject, showMachine: showMachine, quiet: quiet)
        }
        .openHighlight(nav.wide && nav.detail == route)
        .sessionActions(item, hubs: hubs, board: board, showProject: showProject, onEnd: onEnd)
    }
}

/// A project row (docs/design-system.md 3.5, docs/layout.md §3.2): fixed 32 pt
/// tile slot, title 500, subtitle, relative time and counts.
struct ProjectRow: View {
    let project: Project
    /// In place of where it runs (on a machine's page).
    var subtitle: String?

    var body: some View {
        let p = project
        BonfireRow(
            leadingSlot: .avatar,
            title: projectTitle(p.name)
        ) {
            ProjectFace(project: p, size: RowLeadingSlot.avatar.width)
        } subtitle: {
            Text(subtitle ?? whereLine(p))
        } meta: {
            HStack(spacing: Space.sm) {
                StateCounts(needsYou: p.count(.needsYou), working: p.count(.working), unread: p.count(.unread))
                TimelineView(.everyMinute) { _ in
                    Text(ago(p.lastActiveMs))
                }
            }
        }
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
        HStack(spacing: Space.md) {
            ForEach([(SessionState.needsYou, needsYou), (.working, working), (.unread, unread)], id: \.0) { st, n in
                if n > 0 {
                    HStack(spacing: Space.xs) {
                        Circle().fill(StateTone.of(st).dot).frame(width: 7, height: 7)
                        Text("\(n)").font(.rowMeta).foregroundStyle(Color.textSecondary)
                            .contentTransition(.numericText(value: Double(n)))
                    }
                    .accessibilityElement(children: .ignore)
                    .accessibilityLabel("\(n) 个\(stateLabel(st))")
                }
            }
        }
    }
}

/// How a computer joins a hub: in the app, with a hub that makes codes
/// (docs/protocol.md §9.7); else with the hub's command to copy.
struct AddMachineHint: View {
    let hub: Hub
    @State private var copied = 0
    @Environment(Navigator.self) private var nav

    var body: some View {
        if hub.canInvite {
            Button { nav.open(.addMachine(hub: hub.id)) } label: {
                NoticeLine(kind: .info, text: "还没有电脑，添加一台", goes: true).font(.dsBase).contentShape(.rect)
            }
            .buttonStyle(.plain)
        } else {
            hint
        }
    }

    private var hint: some View {
        NoticeLine(kind: .info, text: "在 Firelink 上运行 firelink kindle machine <名字>，再到电脑上运行它打出的命令，电脑就加进来了",
                   action: NoticeAction(label: "复制 Firelink 上的命令", symbol: copied > 0 ? "checkmark" : "doc.on.doc") {
                       UIPasteboard.general.string = "firelink kindle machine "
                       copied += 1
                   })
            .font(.dsBase)
            .sensoryFeedback(.success, trigger: copied)
    }
}

/// An agent's last words as one plain paragraph: no Markdown marks, no breaks.
func preview(_ markdown: String) -> String {
    func stripLead(_ line: String) -> String {
        var s = line
        while true {
            let next = s.replacing(/^(#+|[-*+>]|\d+[.)])\s+/, with: "")
            if next == s { return s }
            s = next
        }
    }
    let lines = markdown.split(whereSeparator: \.isNewline)
        .map { $0.trimmingCharacters(in: .whitespaces) }
        .filter { !$0.isEmpty && !$0.hasPrefix("```") }
        .map(stripLead)
    let text = lines.joined(separator: " ")
    let opts = AttributedString.MarkdownParsingOptions(interpretedSyntax: .inlineOnlyPreservingWhitespace)
    return (try? AttributedString(markdown: CJKEmphasis.fix(text), options: opts)).map { String($0.characters) } ?? text
}
