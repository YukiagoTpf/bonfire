import SwiftUI
import WidgetKit

/// The home screen's widgets (docs/m4.md): small, the counts by state;
/// medium and large, the most pressing sessions too. They show what the app
/// last wrote to the App Group; the app has them reload when its fleets
/// change, and when it leaves.
struct SessionsWidget: Widget {
    var body: some WidgetConfiguration {
        StaticConfiguration(kind: GlanceStore.widgetKind, provider: GlanceProvider()) { entry in
            SessionsWidgetView(entry: entry)
        }
        .configurationDisplayName("会话")
        .description("待处理、工作中和有新进展的会话。")
        .supportedFamilies([.systemSmall, .systemMedium, .systemLarge])
    }
}

struct GlanceEntry: TimelineEntry {
    let date: Date
    /// Nil: the app has not written one yet.
    let snapshot: GlanceSnapshot?
}

/// One entry, the snapshot as it is; the app asks for a new timeline.
struct GlanceProvider: TimelineProvider {
    func placeholder(in context: Context) -> GlanceEntry {
        GlanceEntry(date: .now, snapshot: .sample)
    }

    func getSnapshot(in context: Context, completion: @escaping (GlanceEntry) -> Void) {
        completion(GlanceEntry(date: .now, snapshot: context.isPreview ? .sample : GlanceStore.read()))
    }

    func getTimeline(in context: Context, completion: @escaping (Timeline<GlanceEntry>) -> Void) {
        completion(Timeline(entries: [GlanceEntry(date: .now, snapshot: GlanceStore.read())], policy: .never))
    }
}

extension GlanceSnapshot {
    /// For the widget gallery.
    static let sample: GlanceSnapshot = {
        let now = Int64(Date.now.timeIntervalSince1970)
        return GlanceSnapshot(glance: Glance(needsYou: 1, working: 2, unseen: 1, sessions: [
            GlanceSession(session: "m/native/a", title: "修登录页", machine: "my-mac", agent: "claude", state: "needs_you",
                          card: "permission", text: "Bash: go test ./...", since: now - 90),
            GlanceSession(session: "m/native/b", title: "写文档", machine: "my-mac", agent: "codex", state: "working",
                          tool: "edit", text: "docs/m4.md", since: now - 420),
            GlanceSession(session: "m/native/c", title: "重构", machine: "my-vps", agent: "claude", state: "working",
                          tool: "run", text: "make test", since: now - 1300),
            GlanceSession(session: "m/native/d", title: "升级依赖", machine: "my-vps", agent: "pi", state: "unseen",
                          text: "都升好了，测试通过。", since: now - 600),
        ]), at: now)
    }()
}

struct SessionsWidgetView: View {
    let entry: GlanceEntry
    @Environment(\.widgetFamily) private var family

    var body: some View {
        content
            .containerBackground(.fill.tertiary, for: .widget)
    }

    @ViewBuilder private var content: some View {
        if let s = entry.snapshot, !s.unpaired {
            switch family {
            case .systemSmall: small(s)
            case .systemLarge: list(s, rows: 6)
            default: medium(s)
            }
        } else {
            VStack(alignment: .leading, spacing: 6) {
                Mark()
                Spacer()
                Text(entry.snapshot == nil ? "打开 Bonfire 看看各台电脑上的会话" : "打开 Bonfire 配对一个 Firelink")
                    .font(.subheadline).foregroundStyle(.secondary)
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        }
    }

    /// The counts, one state a line; a tap opens the most pressing session.
    private func small(_ s: GlanceSnapshot) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            Mark()
            Spacer(minLength: 0)
            ForEach(GlanceKind.allCases, id: \.self) { k in
                let n = s.glance.count(k)
                // None: faint by the text's levels, not by fading (docs/ui-guidelines.md 4.5).
                HStack(spacing: 6) {
                    Circle().fill(n == 0 ? AnyShapeStyle(.tertiary) : AnyShapeStyle(k.dot)).frame(width: 8, height: 8)
                    Spacer(minLength: 4)
                    Text("\(n)").font(.title3.weight(.semibold)).monospacedDigit()
                        .foregroundStyle(n == 0 ? .tertiary : .primary)
                        .contentTransition(.numericText(value: Double(n)))
                }
                .accessibilityElement(children: .ignore)
                .accessibilityLabel("\(n) 个\(k.label)")
            }
            Footer(snapshot: s)
        }
        .widgetURL(s.glance.sessions.first?.url)
    }

    /// The counts beside the three most pressing sessions.
    private func medium(_ s: GlanceSnapshot) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack {
                Mark()
                Spacer()
                GlanceCounts(glance: s.glance)
            }
            Rows(sessions: Array(s.glance.sessions.prefix(3)))
            Spacer(minLength: 0)
        }
    }

    /// The counts above more sessions, and when it was written.
    private func list(_ s: GlanceSnapshot, rows: Int) -> some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack {
                Mark()
                Spacer()
                GlanceCounts(glance: s.glance)
            }
            Divider()
            Rows(sessions: Array(s.glance.sessions.prefix(rows)))
            Spacer(minLength: 0)
            Footer(snapshot: s)
        }
    }
}

/// The sessions, or that none is busy.
private struct Rows: View {
    let sessions: [GlanceSession]

    var body: some View {
        if sessions.isEmpty {
            Text("没有在忙的会话").font(.subheadline).foregroundStyle(.secondary)
        } else {
            VStack(alignment: .leading, spacing: 8) {
                ForEach(sessions) { GlanceLink(session: $0) }
            }
        }
    }
}

/// As of when, and whether a hub was out of reach.
private struct Footer: View {
    let snapshot: GlanceSnapshot

    var body: some View {
        HStack(spacing: 4) {
            Text(snapshot.date, style: .time)
            Text("更新")
            if snapshot.partial { Text("· 有 Firelink 连不上") }
        }
        .font(.caption2).foregroundStyle(.tertiary).lineLimit(1)
    }
}

/// The app's mark and name.
private struct Mark: View {
    var body: some View {
        Label("Bonfire", systemImage: "flame.fill")
            .font(.caption.weight(.semibold))
            .foregroundStyle(Color.ember)
    }
}
