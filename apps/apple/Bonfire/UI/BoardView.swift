import SwiftUI

/// The Now tab's board (docs/layout.md §10.2): the wall's tiles in columns
/// by stage. On a phone one column a screen, swiped across, with the
/// columns' names and counts on top; a wide window shows them side by side.
/// Only two drags do something (unread to seen, into ended); the others
/// spring back and the line at the bottom says why.
struct BoardView: View {
    let hubs: Hubs
    let columns: BoardColumns
    /// What the sessions that need you ask, by HubSession.id.
    let asks: [String: String]
    let wide: Bool
    let board: NoticeBoard
    let onEnd: (HubSession) -> Void

    @Environment(Navigator.self) private var nav
    @Environment(WallSettings.self) private var wall
    /// The column on screen (a phone).
    @State private var page: BoardColumn? = .needsYou
    /// The column a tile is held over.
    @State private var target: BoardColumn?
    @State private var width: CGFloat = 0
    @State private var marked = 0

    var body: some View {
        Group {
            if wide {
                ScrollView(.horizontal) {
                    HStack(alignment: .top, spacing: 12) {
                        ForEach(BoardColumn.allCases) { column($0).frame(width: columnWidth) }
                    }
                    .padding(.horizontal, 16)
                    .padding(.bottom, 12)
                }
                .scrollIndicators(.hidden)
                .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { width = $0 }
            } else {
                VStack(spacing: 8) {
                    chips
                    ScrollView(.horizontal) {
                        LazyHStack(alignment: .top, spacing: 0) {
                            ForEach(BoardColumn.allCases) { c in
                                column(c)
                                    .padding(.horizontal, 16)
                                    .containerRelativeFrame(.horizontal)
                                    .id(c)
                            }
                        }
                        .scrollTargetLayout()
                        .padding(.bottom, 12)
                    }
                    .scrollTargetBehavior(.paging)
                    .scrollPosition(id: $page)
                    .scrollIndicators(.hidden)
                }
            }
        }
        .sensoryFeedback(.success, trigger: marked)
    }

    /// Five across when they fit, else wide enough to read, scrolled.
    private var columnWidth: CGFloat { max(240, (width - 32 - 48) / 5) }

    /// The columns' names with their counts, on a phone; a tap goes to one,
    /// and a tile can be dropped on one.
    private var chips: some View {
        ScrollView(.horizontal, showsIndicators: false) {
                HStack(spacing: 8) {
                    ForEach(BoardColumn.allCases) { c in
                        let on = page == c
                        Button { withAnimation(.smooth) { page = c } } label: {
                            HStack(spacing: 4) {
                                Text(c.title)
                                Text("\(columns[c].count)").foregroundStyle(on ? Color(uiColor: .systemBackground) : .secondary)
                                    .contentTransition(.numericText(value: Double(columns[c].count)))
                            }
                            .font(.subheadline)
                            .foregroundStyle(on ? Color(uiColor: .systemBackground) : .primary)
                            .padding(.horizontal, 12)
                            .frame(minHeight: 32)
                            .background(on ? Color.ink : Color(uiColor: .tertiarySystemFill), in: .capsule)
                            .overlay { if target == c { Capsule().strokeBorder(Color.primary.opacity(0.5), lineWidth: 2) } }
                            .frame(minHeight: 44)
                            .contentShape(.rect)
                        }
                        .buttonStyle(.plain)
                        .accessibilityLabel("\(c.title) \(columns[c].count) 个")
                        .accessibilityAddTraits(on ? .isSelected : [])
                        .dropDestination(for: String.self) { ids, _ in drop(ids.first, on: c) } isTargeted: { hover(c, $0) }
                    }
                }
        }
        .contentMargins(.horizontal, 16, for: .scrollContent)
    }

    private func column(_ c: BoardColumn) -> some View {
        let tiles = columns[c]
        return VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 6) {
                Circle().fill(StateTone.of(c.state).dot).frame(width: 8, height: 8)
                Text(c.title).foregroundStyle(Color.primary)
                Text("\(tiles.count)").foregroundStyle(.secondary)
                    .contentTransition(.numericText(value: Double(tiles.count)))
            }
            .font(.subheadline.weight(.semibold))
            .padding(.horizontal, 4).padding(.top, 4)
            .accessibilityElement(children: .combine)
            .accessibilityAddTraits(.isHeader)
            ScrollView {
                LazyVStack(spacing: 8) {
                    ForEach(tiles) { tile($0) }
                }
                .padding(.bottom, 8)
            }
            .scrollIndicators(.hidden)
        }
        .padding(8)
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .top)
        .background(Color(uiColor: .tertiarySystemFill), in: .rect(cornerRadius: 20))
        .overlay { if target == c { RoundedRectangle(cornerRadius: 20).strokeBorder(Color.primary.opacity(0.5), lineWidth: 2) } }
        .animation(.smooth, value: tiles.map(\.id))
        .dropDestination(for: String.self) { ids, _ in drop(ids.first, on: c) } isTargeted: { hover(c, $0) }
    }

    private func tile(_ s: HubSession) -> some View {
        let route = Route.session(hub: s.hubId, key: s.session.ref.key)
        let t = SessionTile(item: s, density: 2, place: .both, quiet: s.waiting, ask: asks[s.id])
        return Button { nav.open(route) } label: { t }
            .buttonStyle(.plain)
            .openOutline(nav.wide && nav.detail == route)
            .draggable(s.id) { t.frame(width: 260) }
            .tileActions(s, hubs: hubs, wall: wall, onEnd: onEnd)
    }

    private func hover(_ c: BoardColumn, _ on: Bool) {
        if on {
            target = c
            // Held over a name on a phone: that column comes up.
            if !wide && page != c { withAnimation(.smooth) { page = c } }
        } else if target == c {
            target = nil
        }
    }

    /// What a tile dropped on a column does (boardDrop).
    private func drop(_ id: String?, on c: BoardColumn) -> Bool {
        target = nil
        let all = BoardColumn.allCases.flatMap { columns[$0] }
        guard let id, let s = all.first(where: { $0.id == id }), let from = BoardColumn.of(s) else { return false }
        let canEnd = s.running && hubs.hub(s.hubId)?.fleet.caps(s.session).end == true
        switch boardDrop(s, from: from, to: c, canEnd: canEnd) {
        case .markSeen:
            hubs.markSeen(s.hubId, key: s.session.ref.key)
            marked += 1
            return true
        case .end:
            onEnd(s)
            return true
        case .stay:
            return false
        case .refuse(let why):
            board.note(why)
            return false
        }
    }
}
