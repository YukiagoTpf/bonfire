import ActivityKit
import SwiftUI
import WidgetKit

/// The phone's one Live Activity (docs/protocol.md §13.5, docs/ui-research.md
/// R22). Compact: the most urgent state with its count on the left, the next
/// on the right. Expanded and on the lock screen: the few most pressing
/// sessions. A tap opens the most pressing; a row opens its own.
struct GlanceActivityWidget: Widget {
    var body: some WidgetConfiguration {
        ActivityConfiguration(for: BonfireActivityAttributes.self) { context in
            LockScreenGlance(glance: context.state, stale: context.isStale)
                .widgetURL(context.state.sessions.first?.url)
        } dynamicIsland: { context in
            let g = context.state
            let kinds = g.kinds
            return DynamicIsland {
                DynamicIslandExpandedRegion(.leading) {
                    if let first = kinds.first {
                        KindCount(kind: first.kind, count: first.count, dot: 9)
                            .font(.title3.weight(.semibold))
                            .padding(.leading, 4)
                    } else {
                        Mark()
                    }
                }
                DynamicIslandExpandedRegion(.trailing) {
                    HStack(spacing: 10) {
                        ForEach(kinds.dropFirst(), id: \.kind) { KindCount(kind: $0.kind, count: $0.count) }
                    }
                    .font(.subheadline.weight(.semibold))
                    .padding(.trailing, 4)
                }
                DynamicIslandExpandedRegion(.bottom) {
                    VStack(alignment: .leading, spacing: 6) {
                        if g.sessions.isEmpty {
                            Text("都停下了").font(.subheadline).foregroundStyle(.secondary)
                        }
                        ForEach(g.sessions.prefix(2)) { GlanceLink(session: $0) }
                    }
                    .padding(.horizontal, 4)
                }
            } compactLeading: {
                if let first = kinds.first {
                    KindCount(kind: first.kind, count: first.count).font(.caption.weight(.semibold))
                } else {
                    Mark()
                }
            } compactTrailing: {
                if kinds.count > 1 {
                    KindCount(kind: kinds[1].kind, count: kinds[1].count).font(.caption.weight(.semibold))
                } else if let top = g.sessions.first, top.kind != .unseen, let d = top.sinceDate {
                    // One state only: how long the most pressing has gone on.
                    Text(d, style: .timer).monospacedDigit().font(.caption).frame(maxWidth: 44)
                }
            } minimal: {
                if let first = kinds.first {
                    Text("\(first.count)").font(.caption.weight(.bold)).monospacedDigit()
                        .foregroundStyle(first.kind.dot)
                        .accessibilityLabel("\(first.count) 个\(first.kind.label)")
                } else {
                    Mark()
                }
            }
            .widgetURL(g.sessions.first?.url)
            .keylineTint(kinds.first?.kind.dot)
        }
    }
}

/// The app's mark, when nothing works or needs you.
private struct Mark: View {
    var body: some View {
        Image(systemName: "flame.fill").foregroundStyle(Color.ember).accessibilityLabel("Bonfire")
    }
}

/// The lock screen (and the banner on a phone without the island).
private struct LockScreenGlance: View {
    let glance: Glance
    let stale: Bool

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack {
                Label("Bonfire", systemImage: "flame.fill")
                    .font(.caption.weight(.semibold))
                    .foregroundStyle(Color.ember)
                Spacer()
                GlanceCounts(glance: glance)
            }
            if glance.sessions.isEmpty {
                Text("都停下了").font(.subheadline).foregroundStyle(.secondary)
            }
            ForEach(glance.sessions.prefix(3)) { GlanceLink(session: $0) }
            if stale {
                Text("有一阵没收到 Firelink 的消息，可能已经过时").font(.caption2).foregroundStyle(.secondary)
            }
        }
        .padding(14)
    }
}
