import SwiftUI

/// What a tile's last line names beside its numbers: the other of what the
/// wall groups by (docs/layout.md §10.2, ui-guidelines 0.4).
enum TilePlace {
    case machine, project, both

    init(grouping: WallGrouping) {
        switch grouping {
        case .machine: self = .project
        case .project: self = .machine
        case .none: self = .both
        }
    }

    func text(_ item: HubSession) -> String {
        switch self {
        case .machine: item.machine
        case .project: projectTitle(item.project)
        case .both: [projectTitle(item.project), item.machine].filter { !$0.isEmpty }.joined(separator: " · ")
        }
    }
}

/// A session as a tile of the wall and the board (docs/layout.md §10.2):
/// its face, title, state and time on top; what it did last in the middle;
/// its to-dos, context, edits and where it is at the bottom. Density 1
/// shows more of the middle, 3 only the title, the state and the progress.
struct SessionTile: View {
    let item: HubSession
    var density = 2
    var place = TilePlace.project
    /// Waiting for a wakeup, at the bottom of the board's working column.
    var quiet = false
    /// What it asks, for one that needs you (the card's text).
    var ask: String?

    @Environment(\.dynamicTypeSize) private var size
    @Environment(\.accessibilityReduceMotion) private var still
    /// The firelight's flare when something new came out.
    @State private var flare = false

    private var s: SessionSummary { item.session }

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            head
            if density < 3 { middle }
            foot
        }
        .padding(12)
        .frame(maxWidth: .infinity, alignment: .topLeading)
        .background(Color(uiColor: .secondarySystemGroupedBackground))
        .overlay(alignment: .top) { firelight }
        .clipShape(.rect(cornerRadius: 16))
        .overlay {
            if item.state == .needsYou {
                RoundedRectangle(cornerRadius: 16).strokeBorder(StateTone.needsYou.dot, lineWidth: 1.5)
            }
        }
        .opacity(quiet ? 0.7 : 1)
        .contentShape(.rect(cornerRadius: 16))
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(spoken)
        // Only on new output, as feedback (ui-guidelines 9.1, 9.2).
        .onChange(of: s.recent) { old, new in
            guard item.state == .working, !still, old != new else { return }
            flare = true
            withAnimation(.smooth(duration: 0.9)) { flare = false }
        }
    }

    // MARK: Parts

    private var head: some View {
        let loud = item.state == .unread || item.state == .needsYou
        return HStack(alignment: .top, spacing: 10) {
            SessionFace(hubId: item.hubId, session: s, project: item.project, size: density == 1 ? 36 : 30)
            VStack(alignment: .leading, spacing: 2) {
                Text(s.displayTitle)
                    .font(.subheadline.weight(loud ? .semibold : .regular))
                    .foregroundStyle(quiet ? .secondary : .primary)
                    .lineLimit(size.isAccessibilitySize || density == 1 ? 2 : 1)
                stateLine
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
    }

    /// "● 工作中 · 5 分钟前": the dot with the state's word (4.3).
    private var stateLine: some View {
        let state = item.state
        let tone = StateTone.of(state)
        let word = Text(quiet ? "待唤醒" : stateLabel(state)).foregroundStyle(state == .needsYou ? tone.text : .secondary)
        let dot = Circle().fill(tone.dot).frame(width: 7, height: 7)
        return TimelineView(.everyMinute) { _ in
            let t = ago(state == .working ? workingSince(s) : s.updatedAtMs)
            // The time goes first when it does not fit; the state's word stays.
            ViewThatFits(in: .horizontal) {
                HStack(spacing: 4) {
                    dot
                    word
                    if !t.isEmpty { Text("· " + t).foregroundStyle(.secondary) }
                }
                HStack(spacing: 4) {
                    dot
                    word
                }
            }
            .font(.caption)
            .lineLimit(1)
        }
    }

    @ViewBuilder private var middle: some View {
        if let ask, !ask.isEmpty {
            Text(ask).font(.footnote).lineLimit(density == 1 ? 6 : 3)
        } else {
            let lines = tileLines(s)
            if !s.recent.isEmpty {
                VStack(alignment: .leading, spacing: 2) {
                    ForEach(Array(lines.enumerated()), id: \.offset) { _, l in
                        Text(l).font(.caption2.monospaced()).foregroundStyle(.secondary).lineLimit(1)
                    }
                }
                if density == 1, !s.lastText.isEmpty {
                    Text(preview(s.lastText)).font(.footnote).foregroundStyle(.secondary).lineLimit(4)
                }
            } else if let l = lines.first {
                Text(l).font(.footnote).foregroundStyle(.secondary).lineLimit(density == 1 ? 5 : 2)
            }
        }
        if item.state == .working && s.activitySinceMs > 0 {
            // What it does now, with its time (ui-guidelines 7.4: the icon in the text).
            TimelineView(.periodic(from: .now, by: 1)) { ctx in
                Text("\(Image(systemName: toolSymbol(s.activityKind))) \(activityLabel(s.activityKind, s.activity)) · \(clockSince(s.activitySinceMs, now: Int64(ctx.date.timeIntervalSince1970 * 1000)))")
                    .font(.caption).foregroundStyle(StateTone.working.text)
                    .lineLimit(1)
            }
        }
    }

    @ViewBuilder private var foot: some View {
        let todo = TodoProgress(s.todos)
        if let todo {
            HStack(spacing: 6) {
                ProgressView(value: todo.fraction).tint(Color.primary.opacity(0.55))
                    .accessibilityHidden(true)
                Text(todo.text).font(.caption.monospacedDigit()).foregroundStyle(.secondary)
            }
        }
        if density < 3 {
            let where_ = place.text(item)
            HStack(spacing: 8) {
                if s.contextWindow > 0 {
                    let f = contextFraction(s.contextTokens, s.contextWindow)
                    Text("\(Image(systemName: "gauge.with.needle")) \(Int((f * 100).rounded()))%")
                        .foregroundStyle(MeterLevel(fraction: f).color)
                }
                if editsText(s) != nil {
                    HStack(spacing: 3) {
                        if s.linesAdded > 0 { Text("+\(s.linesAdded)").foregroundStyle(Color.diffAdded) }
                        if s.linesRemoved > 0 { Text("−\(s.linesRemoved)").foregroundStyle(Color.diffRemoved) }
                    }
                }
                if !where_.isEmpty {
                    Text(where_).foregroundStyle(.secondary).lineLimit(1).truncationMode(.tail)
                        .layoutPriority(-1)
                }
            }
            .font(.caption.monospacedDigit())
            .lineLimit(1)
        }
    }

    /// The working tile's thin amber line on top, brighter for a moment
    /// when it writes something new.
    @ViewBuilder private var firelight: some View {
        if item.state == .working {
            Rectangle().fill(StateTone.working.dot)
                .frame(height: flare ? 3 : 2)
                .opacity(flare ? 1 : 0.55)
                .accessibilityHidden(true)
        }
    }

    /// One sentence for VoiceOver (ui-guidelines 10.2).
    private var spoken: String {
        var parts = [s.displayTitle, quiet ? "待唤醒" : stateLabel(item.state)]
        if let ask, !ask.isEmpty { parts.append(ask) }
        if item.state == .working && s.activitySinceMs > 0 { parts.append(activityLabel(s.activityKind, s.activity)) }
        if let t = TodoProgress(s.todos) { parts.append("待办 \(t.done)/\(t.total)") }
        if s.contextWindow > 0 { parts.append("上下文 \(Int((contextFraction(s.contextTokens, s.contextWindow) * 100).rounded()))%") }
        if editsText(s) != nil { parts.append("加 \(s.linesAdded) 行，删 \(s.linesRemoved) 行") }
        let w = place.text(item)
        if !w.isEmpty { parts.append(w) }
        return parts.joined(separator: "，")
    }
}

/// "12 秒", "3 分", "1 小时 5 分": how long the tool call has run.
func clockSince(_ ms: Int64, now: Int64 = nowMs()) -> String {
    let s = max(0, (now - ms) / 1000)
    switch s {
    case ..<60: return "\(s) 秒"
    case ..<3600: return "\(s / 60) 分"
    default: return "\(s / 3600) 小时 \(s % 3600 / 60) 分"
    }
}

/// A seen session as a capsule at the bottom of the wall: its face and title.
struct RecentCapsule: View {
    let item: HubSession

    var body: some View {
        HStack(spacing: 6) {
            SessionFace(hubId: item.hubId, session: item.session, project: item.project, size: 22)
            Text(item.session.displayTitle).font(.subheadline).lineLimit(1)
        }
        .padding(.leading, 6).padding(.trailing, 12)
        .frame(minHeight: 44)
        .background(Color(uiColor: .secondarySystemGroupedBackground), in: .capsule)
        .contentShape(.capsule)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("\(item.session.displayTitle)，\(item.machine)")
    }
}

extension View {
    /// What a long press on a tile does (docs/layout.md §10.2): pin, mark
    /// seen, end, rename, change the face; the same for VoiceOver (10.2).
    func tileActions(_ item: HubSession, hubs: Hubs, wall: WallSettings, onEnd: @escaping (HubSession) -> Void) -> some View {
        modifier(TileActions(item: item, hubs: hubs, wall: wall, onEnd: onEnd))
    }
}

private struct TileActions: ViewModifier {
    let item: HubSession
    let hubs: Hubs
    let wall: WallSettings
    let onEnd: (HubSession) -> Void
    @Environment(Navigator.self) private var nav
    @Environment(\.appActions) private var actions

    func body(content: Content) -> some View {
        let s = item.session
        let hub = hubs.hub(item.hubId)
        let pinned = wall.isPinned(item.id)
        let canEnd = item.running && !item.stale && hub.map { $0.fleet.caps(s).end } == true
        content
            .contextMenu {
                Button(pinned ? "取消置顶" : "置顶", systemImage: pinned ? "pin.slash" : "pin") { wall.togglePin(item.id) }
                if item.state == .unread {
                    Button("标为看过", systemImage: "checkmark") { hubs.markSeen(item.hubId, key: s.ref.key) }
                }
                if !item.stale, hub?.canRename == true {
                    Button("改名字", systemImage: "character.cursor.ibeam") { actions.rename(item.hubId, s.ref.key) }
                }
                if !item.stale, hub?.canSetEmoji == true {
                    Button("换头像", systemImage: "face.smiling") { actions.changeAvatar(item.hubId, s.ref.key) }
                }
                Button("打开项目 \(projectTitle(item.project))", systemImage: "folder") { nav.open(.project(item.project)) }
                // Last, and red (ui-guidelines 1.5); not while it works, as on its page.
                if canEnd {
                    Section {
                        Button("结束会话", systemImage: "stop.circle", role: .destructive) { onEnd(item) }
                            .disabled(item.state == .working)
                    }
                }
            }
            .accessibilityActions {
                Button(pinned ? "取消置顶" : "置顶") { wall.togglePin(item.id) }
                if item.state == .unread {
                    Button("标为看过") { hubs.markSeen(item.hubId, key: s.ref.key) }
                }
                if !item.stale, hub?.canRename == true {
                    Button("改名字") { actions.rename(item.hubId, s.ref.key) }
                }
                if !item.stale, hub?.canSetEmoji == true {
                    Button("换头像") { actions.changeAvatar(item.hubId, s.ref.key) }
                }
                if canEnd && item.state != .working {
                    Button("结束会话") { onEnd(item) }
                }
            }
    }
}
