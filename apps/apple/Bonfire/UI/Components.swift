import SwiftUI

/// A session's state as a dot (docs/architecture.md §6.3, ui-guidelines 4.3, 9.1).
/// Waiting is a red ring (one-time appear feedback when Reduce Motion is off;
/// never loops); working is a static amber dot (no halo).
struct StateDot: View {
    let state: SessionState
    var size: CGFloat = 10
    @Environment(\.accessibilityReduceMotion) private var still
    @State private var appeared = false

    var body: some View {
        Group {
            if state == .needsYou {
                Circle()
                    .strokeBorder(StateTone.needsYou.dot, lineWidth: max(2.2, size * 0.28))
                    .frame(width: size, height: size)
                    .scaleEffect(appeared || still ? 1 : 0.72)
                    .onAppear { bounceOnce() }
                    .onChange(of: state) { _, next in
                        if next == .needsYou { appeared = false; bounceOnce() }
                    }
            } else {
                Circle()
                    .fill(StateTone.of(state).dot)
                    .frame(width: size, height: size)
            }
        }
        .frame(width: size * 1.6, height: size * 1.6)
        .accessibilityLabel(stateLabel(state))
    }

    private func bounceOnce() {
        guard !still else { appeared = true; return }
        Motion.animate(Motion.bouncy, reduced: still) { appeared = true }
    }
}

/// IA-1 / Layout H status mark kinds in priority order (docs/layout.md 12.1,
/// ui-guidelines 4.3, 5.10, 9.1).
enum HStateMarkKind: Int, Equatable, Comparable {
    case asks = 0
    case error = 1
    case working = 2
    case unseen = 3
    case idle = 4
    case ended = 5
    case offline = 6

    static func < (lhs: HStateMarkKind, rhs: HStateMarkKind) -> Bool {
        lhs.rawValue < rhs.rawValue
    }

    /// Spoken label for VoiceOver (ui-guidelines 4.3, layout.md 12.1, design-system 4.2).
    var label: String {
        switch self {
        case .asks: "待处理"
        case .error: "出错了"
        case .working: "工作中"
        case .unseen: "做完了，还没看"
        case .idle: "空闲"
        case .ended: "已结束"
        case .offline: "离线"
        }
    }

    /// Strongest non-ended, online state among items; `.idle` when none is active.
    static func mostPressing<S: Sequence>(_ states: S) -> HStateMarkKind where S.Element == HStateMarkKind {
        var best: HStateMarkKind = .idle
        for s in states where s != .ended && s != .offline && s < best {
            best = s
        }
        return best
    }
}

/// Shape-coded status mark aligned across platforms (docs/design-system.md 3.5, 4.2):
/// Every mark draws centred inside one fixed 16x16 slot so text never shifts on state changes.
/// - asks: red hollow ring (one-time `Motion.bouncy` appear; never breathes)
/// - error: danger triangle
/// - working: static ember dot
/// - unseen: ink solid dot
/// - ended: ink checkmark
/// - offline: muted grey hollow ring
/// - idle: nothing (or empty 16x16 slot when `slot == true`)
struct HStateMark: View {
    /// Fixed slot box width and height (design-system 3.5).
    static let slotSize: CGFloat = 16

    let kind: HStateMarkKind
    var size: CGFloat = 10
    var slot: Bool = false

    @Environment(\.accessibilityReduceMotion) private var still
    @State private var appeared = false

    var body: some View {
        let box = max(size, Self.slotSize)
        Group {
            switch kind {
            case .asks:
                Circle()
                    .strokeBorder(StateTone.needsYou.dot, lineWidth: max(2.2, size * 0.25))
                    .frame(width: size, height: size)
                    .scaleEffect(appeared || still ? 1 : 0.72)
                    .onAppear { bounceOnce() }
                    .onChange(of: kind) { _, next in
                        if next == .asks { appeared = false; bounceOnce() }
                    }
            case .error:
                Image(systemName: "exclamationmark.triangle.fill")
                    .resizable()
                    .scaledToFit()
                    .frame(width: max(size, 11), height: max(size, 11))
                    .foregroundStyle(Color.danger)
            case .working:
                Circle()
                    .fill(StateTone.working.dot)
                    .frame(width: size * 0.85, height: size * 0.85)
            case .unseen:
                Circle()
                    .fill(StateTone.unseen.dot)
                    .frame(width: size * 0.85, height: size * 0.85)
            case .ended:
                Image(systemName: "checkmark")
                    .resizable()
                    .scaledToFit()
                    .frame(width: size * 0.9, height: size * 0.9)
                    .foregroundStyle(Color.ink)
            case .offline:
                Circle()
                    .strokeBorder(StateTone.offline.dot, lineWidth: 1.75)
                    .frame(width: size * 0.9, height: size * 0.9)
            case .idle:
                if slot {
                    Color.clear.frame(width: size, height: size)
                }
            }
        }
        .frame(width: (kind == .idle && !slot) ? 0 : box,
               height: (kind == .idle && !slot) ? 0 : box)
        .accessibilityLabel(kind == .idle ? "" : kind.label)
        .accessibilityHidden(kind == .idle)
    }

    private func bounceOnce() {
        guard !still else { appeared = true; return }
        Motion.animate(Motion.bouncy, reduced: still) { appeared = true }
    }
}

/// A small rounded tag.
struct Tag: View {
    let text: String
    var color: Color = .secondary
    var fill: Color = Color(uiColor: .tertiarySystemFill)

    init(_ text: String, color: Color = .secondary, fill: Color = Color(uiColor: .tertiarySystemFill)) {
        self.text = text
        self.color = color
        self.fill = fill
    }

    var body: some View {
        Text(text).font(.caption2.weight(.medium)).foregroundStyle(color).lineLimit(1)
            .padding(.horizontal, 6).padding(.vertical, 2)
            .background(fill, in: .rect(cornerRadius: 6))
    }
}

/// Lays out children in rows, wrapping when a row is full.
struct FlowLayout: Layout {
    var spacing: CGFloat = 8
    /// Between rows; nil: as between items.
    var lineSpacing: CGFloat?
    var verticalAlignment: VerticalAlignment = .top

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        let rows = arrange(proposal.width ?? .infinity, subviews)
        let width = rows.map(\.width).max() ?? 0
        let height = rows.map(\.height).reduce(0, +) + (lineSpacing ?? spacing) * CGFloat(max(rows.count - 1, 0))
        return CGSize(width: proposal.width ?? width, height: height)
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        var y = bounds.minY
        for row in arrange(bounds.width, subviews) {
            var x = bounds.minX
            for i in row.items {
                let s = subviews[i].sizeThatFits(.unspecified)
                let dy: CGFloat = switch verticalAlignment {
                case .center: (row.height - s.height) / 2
                case .bottom: row.height - s.height
                default: 0
                }
                subviews[i].place(at: CGPoint(x: x, y: y + dy), proposal: ProposedViewSize(width: min(s.width, bounds.width), height: s.height))
                x += s.width + spacing
            }
            y += row.height + (lineSpacing ?? spacing)
        }
    }

    private struct Row { var items: [Int] = []; var width: CGFloat = 0; var height: CGFloat = 0 }

    private func arrange(_ maxWidth: CGFloat, _ subviews: Subviews) -> [Row] {
        var rows: [Row] = []
        var row = Row()
        for (i, v) in subviews.enumerated() {
            let s = v.sizeThatFits(.unspecified)
            let w = min(s.width, maxWidth)
            if !row.items.isEmpty && row.width + spacing + w > maxWidth {
                rows.append(row)
                row = Row()
            }
            row.width += (row.items.isEmpty ? 0 : spacing) + w
            row.height = max(row.height, s.height)
            row.items.append(i)
        }
        if !row.items.isEmpty { rows.append(row) }
        return rows
    }
}

// MARK: - Notice line

/// What a notice line says (docs/ui-guidelines.md 5.10).
enum NoticeKind: Equatable {
    case error, warning, info
    /// Done: says so for a moment.
    case success
    /// Under way: a spinner.
    case progress
}

/// A notice's one control at the end: retry, or another way on.
struct NoticeAction {
    /// What VoiceOver calls it: "重试连接", "强制接管终端".
    let label: String
    var symbol = "arrow.clockwise"
    let run: () -> Void
}

/// One line of feedback (docs/ui-guidelines.md 5.10): a small icon (a red
/// triangle for an error, an amber one for a warning, a grey "i" for a
/// note), one sentence of up to three lines, and at most one control at
/// the end: an icon to retry, or "›" when the whole line goes somewhere.
/// The surface is the caller's: a list row, or `noticeSurface()` above the
/// content.
struct NoticeLine: View {
    let kind: NoticeKind
    let text: String
    var action: NoticeAction?
    /// The whole line opens something: shows "›".
    var goes = false

    var body: some View {
        HStack(spacing: Space.md) {
            icon.frame(width: HStateMark.slotSize, height: HStateMark.slotSize)
            Text(text)
                .foregroundStyle(kind == .error || kind == .warning ? Color.textPrimary : Color.textSecondary)
                .lineLimit(3)
                .frame(maxWidth: .infinity, alignment: .leading)
            if let action {
                Button(action.label, systemImage: action.symbol, action: action.run)
                    .labelStyle(.iconOnly)
                    .foregroundStyle(Color.textSecondary)
                    .frame(width: 44, height: 44)
                    .contentShape(.rect)
                    .buttonStyle(.plain)
            } else if goes {
                Image(systemName: "chevron.right").font(.dsSmMedium).foregroundStyle(Color.textTertiary)
                    .accessibilityHidden(true)
            }
        }
        .frame(minHeight: Space.huge)
        .accessibilityElement(children: .combine)
        .accessibilityLabel(spoken)
    }

    @ViewBuilder private var icon: some View {
        switch kind {
        case .error: Image(systemName: "exclamationmark.triangle.fill").foregroundStyle(Color.danger)
        case .warning: Image(systemName: "exclamationmark.triangle.fill").foregroundStyle(Color.warning)
        case .info: Image(systemName: "info.circle").foregroundStyle(.secondary)
        case .success: Image(systemName: "checkmark").foregroundStyle(.secondary)
        case .progress: ProgressView().controlSize(.small)
        }
    }

    /// The kind said first for the ones that matter: the icon alone says it
    /// on screen.
    private var spoken: String {
        switch kind {
        case .error: "出错：" + text
        case .warning: "提醒：" + text
        default: text
        }
    }
}

extension View {
    /// A notice line floating over a page: plain glass, as the bars around
    /// it (docs/ui-guidelines.md 4.6: no red or amber fill).
    func noticeSurface() -> some View {
        padding(.leading, Space.lg).padding(.trailing, Space.sm).padding(.vertical, Space.sm)
            .glassEffect(.regular, in: .rect(cornerRadius: Radius.bubble))
    }
}

/// A page's one line of feedback (docs/ui-polish.md §5, the user's
/// decisions): what was done shows for about two seconds; what is under
/// way shows with a spinner until it ends; an error stays until it is
/// tapped away or the next thing is done. Each new notice takes the place
/// of the one before.
@Observable
final class NoticeBoard {
    struct Notice: Identifiable {
        let id = UUID()
        let kind: NoticeKind
        let text: String
        var action: NoticeAction?
    }

    private(set) var current: Notice?

    /// For animations: changes whenever the notice does.
    var shape: String { current.map { "\($0.id)" } ?? "" }

    /// Something done: gone after a moment.
    func done(_ text: String) {
        let n = Notice(kind: .success, text: text)
        current = n
        Task {
            try? await Task.sleep(for: .seconds(2))
            if current?.id == n.id { current = nil }
        }
    }

    /// Something that did not work: stays.
    func fail(_ text: String, action: NoticeAction? = nil) {
        current = Notice(kind: .error, text: text, action: action)
    }

    func warn(_ text: String, action: NoticeAction? = nil) {
        current = Notice(kind: .warning, text: text, action: action)
    }

    /// A note on why something did not happen (a board drop that sprang
    /// back): grey, gone after a few seconds.
    func note(_ text: String) {
        let n = Notice(kind: .info, text: text)
        current = n
        Task {
            try? await Task.sleep(for: .seconds(4))
            if current?.id == n.id { current = nil }
        }
    }

    /// Shows a progress line until replaced or cleared, returning its id for race-safe updates.
    @discardableResult
    func progress(_ text: String) -> UUID {
        let n = Notice(kind: .progress, text: text)
        current = n
        return n.id
    }

    func finish(_ id: UUID, done: String?) {
        guard current?.id == id else { return }
        if let done { self.done(done) } else { current = nil }
    }

    /// Runs `work` with "text" and a spinner showing; its answer, nil for
    /// done, else why not, then says how it went: `done`, or the failure
    /// put after `failed` ("没压缩成：…").
    func run(_ text: String, done: String?, failed: String, _ work: () async -> String?) async {
        let n = Notice(kind: .progress, text: text)
        current = n
        let why = await work()
        // A failure shows even over what came meanwhile; success only in
        // its own place.
        if let why {
            fail(failed + "：" + why)
            return
        }
        guard current?.id == n.id else { return }
        if let done { self.done(done) } else { current = nil }
    }

    /// The user went on to something else, or tapped it away.
    func clear() { current = nil }
}

// MARK: - Errors in words

/// Why something failed, in a few plain words; nil when the system's own
/// words are all there is (docs/ui-guidelines.md 5.4: no made-up causes,
/// no raw technical text).
func plainReason(_ error: Error) -> String? {
    switch error {
    case let e as HubError:
        // The hub's and the app's own messages are written for people;
        // internal ones are not.
        return e.code == "internal" || e.message.isEmpty ? nil : e.message
    case let e as PairingError:
        return e.message
    case let e as URLError:
        switch e.code {
        case .notConnectedToInternet, .networkConnectionLost, .dataNotAllowed, .internationalRoamingOff: return "网络不通"
        case .timedOut: return "等了太久没有回应"
        case .cannotFindHost, .cannotConnectToHost, .dnsLookupFailed: return "连不上"
        case .serverCertificateUntrusted, .serverCertificateHasBadDate, .serverCertificateNotYetValid,
             .serverCertificateHasUnknownRoot, .secureConnectionFailed: return "证书不对"
        default: return nil
        }
    default:
        return nil
    }
}

/// "没传上 GLM 的人设图：网络不通" when the cause is known; else what failed
/// and what to do, "没传上 GLM 的人设图，再试一次".
func failure(_ what: String, _ error: Error, next: String = "再试一次") -> String {
    plainReason(error).map { "\(what)：\($0)" } ?? "\(what)，\(next)"
}

extension View {
    /// Tints a prominent button: ink for the usual choice, a state's red to stop.
    func answerStyle(primary: Bool) -> some View {
        Group {
            if primary {
                // Ink is near-white in dark mode: foreground uses onInk (design-system 4.1).
                buttonStyle(.borderedProminent).tint(.ink).foregroundStyle(Color.onInk)
            } else {
                buttonStyle(.bordered).tint(.primary)
            }
        }
        .buttonBorderShape(.capsule)
    }
}
