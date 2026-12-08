import SwiftUI
import UIKit

/// Handoffs sent from this device and drafted from a bubble's menu, kept
/// while the app runs: the page is made again each time it shows.
@Observable
final class ChatHandoffs {
    static let shared = ChatHandoffs()
    /// Sent, by handoff id: when.
    var sent: [String: Int64] = [:]
    /// The Keeper each went to, by handoff id: its session's key.
    var smith: [String: String] = [:]
    /// Drafted from a bubble's menu, after the conversation, by session.
    var drafts: [String: [ChatHandoff]] = [:]
}

/// The Fire Keeper's conversation as a chat (docs/layout.md 12.4): your words in
/// bubbles on the right, its in bubbles on the left with the bonfire on the
/// first of a run; a turn's tools in one quiet line after its replies; a
/// handoff as a card of its own; day and time lines, no times on bubbles.
struct ChatTimeline: View {
    let hubs: Hubs
    let hub: Hub
    let key: String
    let turns: [Turn]
    var items: [UInt64: Item] = [:]
    let live: String
    /// Waiting on the user: no streaming spinner (ui-guidelines 9.7).
    var waiting = false
    var outgoing: [OutgoingMessage] = []
    var canOpenTerminal = false
    var onRetryOutgoing: (UUID) -> Void = { _ in }
    var onOpenTerminal: () -> Void = {}
    var loadItems: (UInt64, UInt64) async -> Void = { _, _ in }
    /// Opens another session of the hub (a Smith), by key.
    let onOpen: (String) -> Void

    @State private var store = ChatHandoffs.shared
    @State private var openProcess: Set<String> = []
    @Environment(Navigator.self) private var nav: Navigator?
    private var readOnly: Bool { hub.fleet.sessions[key]?.hostStatus == .notRunning }

    var body: some View {
        let protoHandoffs = (hub.fleet.sessions[key]?.handoffs ?? []).map { ProtocolHandoff($0, projects: hub.fleet.projects) }
        let drafts = readOnly ? [] : (store.drafts[key] ?? []).map(ChatItem.handoff)
        let built = ChatItems.build(turns, live: live, items: items, sent: store.sent, handoffs: protoHandoffs, waiting: waiting) + drafts
        let runningActivity = turns.last(where: { $0.state == .running }).flatMap {
            TurnProcess(turn: $0, items: items, live: live, waiting: waiting).activity
        }
        LazyVStack(alignment: .leading, spacing: 0) {
            ForEach(Array(built.enumerated()), id: \.element.id) { i, item in
                row(item, runningActivity: runningActivity)
                    .padding(.top, i == 0 ? 0 : spacing(built[i - 1], item))
                    .transition(.asymmetric(insertion: .move(edge: .bottom).combined(with: .opacity), removal: .opacity))
            }
            ForEach(Array(outgoing.enumerated()), id: \.element.id) { i, m in
                OutgoingChatBubbleRow(
                    message: m,
                    canOpenTerminal: canOpenTerminal,
                    onRetry: { onRetryOutgoing(m.id) },
                    onOpenTerminal: onOpenTerminal
                )
                .padding(.top, outgoingSpacing(index: i, built: built, outgoing: outgoing))
                .transition(.identity)
            }
        }
        .animation(.smooth, value: built.map(\.id))
    }

    private func outgoingSpacing(index: Int, built: [ChatItem], outgoing: [OutgoingMessage]) -> CGFloat {
        if index == 0 {
            guard let last = built.last else { return 0 }
            if case .bubble(let b) = last, b.side == .me { return 4 }
            return 16
        }
        return outgoing[index - 1].phase == .confirmed ? 4 : 12
    }

    /// 4 within a run, 16 between runs and around cards and lines.
    private func spacing(_ a: ChatItem, _ b: ChatItem) -> CGFloat {
        if case .bubble(let x) = a, case .bubble(let y) = b, !y.first, x.side == y.side { return 4 }
        if case .bubble = a, case .process = b { return 6 }
        if case .bubble = a, case .notice = b { return 6 }
        if case .process = a, case .notice = b { return 6 }
        if case .bubble = a, case .interrupted = b { return 6 }
        return 16
    }

    @ViewBuilder private func row(_ item: ChatItem, runningActivity: ProcessActivity?) -> some View {
        switch item {
        case .separator(_, let text):
            Text(text)
                .font(.caption).foregroundStyle(.tertiary)
                .frame(maxWidth: .infinity)
                .padding(.vertical, 4)
                .accessibilityAddTraits(.isHeader)
        case .bubble(let b):
            ChatBubbleRow(bubble: b, smiths: readOnly ? [] : smiths) { draft($0, text: b.text) }
        case .process(let id, let fold, let range):
            ProcessFoldView(
                fold: fold,
                turnID: id,
                cwd: "",
                turnStartedAtMs: 0,
                items: items,
                open: $openProcess,
                onEnsureLoaded: {
                    guard let range else { return }
                    let covered = (range.lowerBound...range.upperBound).allSatisfy { items[$0] != nil }
                    if !covered { Task { await loadItems(range.lowerBound, range.upperBound) } }
                }
            )
            .padding(.leading, ChatBubbleRow.inset)
        case .notice(_, let label, let text, let tone):
            ProcessNoticeView(
                step: .with { $0.kind = .notice; $0.label = label; $0.text = text },
                tone: tone
            )
            .padding(.leading, ChatBubbleRow.inset)
        case .handoff(let h):
            let there = hubOf(h)
            HandoffCard(hubs: hubs, hub: there ?? hub, handoff: h, smithKey: there.flatMap { smithKey(h, in: $0) },
                        hubGone: there == nil, onOpen: { open($0, in: there ?? hub) })
                .padding(.leading, ChatBubbleRow.inset)
        case .protocolHandoff(let h):
            ProtocolHandoffCard(hubs: hubs, hub: hub, handoff: h, readOnly: readOnly, onOpenSmith: onOpen, onOpenProject: {
                nav?.open(.project(h.projectName, hubId: hub.id, projectId: h.projectId))
            })
            .padding(.leading, ChatBubbleRow.inset)
        case .streaming(let id, let doing, let text):
            StreamingBubble(messageID: id, doing: doing, text: text, activity: runningActivity)
        case .interrupted(_, let at):
            Text(interruptedLine(at: at))
                .font(.caption).foregroundStyle(.secondary).monospacedDigit()
                .padding(.leading, ChatBubbleRow.inset)
        }
    }

    /// The Smiths there are to hand to: strictly within this Fire Keeper's space
    /// (docs/spaces.md §4: no cross-space handoffs).
    private var smiths: [HubSession] {
        let home = HomeSections(hubs.listed(hubId: hub.id))
        var seen = Set<String>()
        return home.keepers.filter { seen.insert($0.projectId.isEmpty ? $0.project : $0.projectId).inserted }
    }

    /// The Firelink a handoff goes to: strictly the Fire Keeper's own space in Layout H.
    private func hubOf(_ h: ChatHandoff) -> Hub? {
        if AppLayout.current == .h {
            if let hid = h.hubId, !hid.isEmpty, hid != hub.id { return nil }
            return hub
        }
        return h.hubId(among: hubs.hubs.map(\.id), fireKeeper: hub.id).flatMap { hubs.hub($0) }
    }

    /// The Smith a handoff goes to, on `there`: the project's on that
    /// machine (by id, else by name), else any of the project's; nil: one
    /// is to start.
    private func smithKey(_ h: ChatHandoff, in there: Hub) -> String? {
        store.smith[h.id] ?? h.smithKey(in: there.fleet)
    }

    /// Opens a Smith: on the Fire Keeper's Firelink as its page does, on another through the navigator.
    private func open(_ key: String, in there: Hub) {
        if there.id == hub.id { onOpen(key) } else { nav?.open(.session(hub: there.id, key: key)) }
    }

    /// A bubble's 「交给 X Smith」: a draft card after the conversation, for that Smith where it runs.
    private func draft(_ smith: HubSession, text: String) {
        var h = ChatHandoff(id: "draft-\(UUID().uuidString)", project: smith.project, machine: smith.machine, text: text)
        h.hubId = smith.hubId
        h.machineId = smith.session.ref.machineID
        if !smith.projectId.isEmpty { h.projectId = smith.projectId }
        withAnimation(.smooth) { store.drafts[key, default: []].append(h) }
    }
}

/// A bubble, on its side. Yours on the right, at most the row less 56;
/// the Fire Keeper's on the left after the bonfire's room, as wide as its
/// words on one line, else the whole row (code and tables scroll inside).
struct ChatBubbleRow: View {
    let bubble: ChatBubble
    let smiths: [HubSession]
    let onHandOff: (HubSession) -> Void

    /// The Fire Keeper's room on the left: the avatar and the space after it.
    static let inset: CGFloat = 36

    var body: some View {
        HStack(alignment: .top, spacing: 8) {
            if bubble.side == .keeper {
                Group {
                    if bubble.first { FireKeeperAvatar(size: 28) } else { Color.clear }
                }
                .frame(width: 28, height: 28)
                bubbleView.frame(maxWidth: .infinity, alignment: .leading)
            } else {
                Spacer(minLength: 56)
                bubbleView
            }
        }
    }

    private var shape: UnevenRoundedRectangle {
        // The corner by the avatar, or the run's own side, is the tail.
        let tail: CGFloat = 6, r: CGFloat = 18
        return bubble.side == .keeper
            ? UnevenRoundedRectangle(topLeadingRadius: bubble.first ? tail : r, bottomLeadingRadius: r,
                                     bottomTrailingRadius: r, topTrailingRadius: r, style: .continuous)
            : UnevenRoundedRectangle(topLeadingRadius: r, bottomLeadingRadius: r,
                                     bottomTrailingRadius: bubble.last ? tail : r, topTrailingRadius: r, style: .continuous)
    }

    @ViewBuilder private var bubbleView: some View {
        if bubble.side == .me {
            VStack(alignment: .trailing, spacing: 4) {
                if !bubble.attachments.isEmpty {
                    AttachmentList(attachments: bubble.attachments)
                }
                if !bubble.text.isEmpty {
                    Text(bubble.text).textSelection(.enabled)
                        .padding(.horizontal, 14).padding(.vertical, 10)
                        .background(Color.bubbleOut, in: shape)
                        .contentShape(.contextMenuPreview, shape)
                        .contextMenu { bubbleMenu }
                }
            }
        } else {
            content
                .padding(.horizontal, 14).padding(.vertical, 10)
                .background(Color.bubbleIn, in: shape)
                .contentShape(.contextMenuPreview, shape)
                .contextMenu { bubbleMenu }
        }
    }

    @ViewBuilder private var bubbleMenu: some View {
        Section(ChatItems.stamp(bubble.at)) {
            Button("复制", systemImage: "doc.on.doc") { UIPasteboard.general.string = bubble.text }
            if !smiths.isEmpty {
                Menu("交给 Keeper", systemImage: "bubble.left") {
                    ForEach(smiths) { s in
                        Button(HNames.projectKeeper(s.project)) { onHandOff(s) }
                    }
                }
            }
        }
    }

    @ViewBuilder private var content: some View {
        if bubble.side == .me {
            Text(bubble.text).textSelection(.enabled)
        } else if bubble.rich {
            Markdown(text: bubble.text, messageID: bubble.id).textSelection(.enabled)
        } else {
            // One line: as wide as the words; more: the whole row, so it
            // does not jump as it grows (docs/layout.md 12.4).
            ViewThatFits(in: .horizontal) {
                Text(LocalizedStringKey(bubble.text)).fixedSize()
                Markdown(text: bubble.text, messageID: bubble.id)
            }
            .textSelection(.enabled)
        }
    }
}

/// The reply being written: words inside the left bubble without a spinner,
/// and the page's single activity line below (or beside the avatar before words start)
/// (ui-guidelines 9.4, 9.7).
struct StreamingBubble: View {
    var messageID = "streaming"
    let doing: String
    let text: String
    var activity: ProcessActivity? = nil

    private let bubbleShape = UnevenRoundedRectangle(
        topLeadingRadius: 6,
        bottomLeadingRadius: 18,
        bottomTrailingRadius: 18,
        topTrailingRadius: 18,
        style: .continuous
    )

    var body: some View {
        let shownActivity = activity ?? ProcessActivity(label: doing, sinceMs: 0, turnStartedAtMs: 0)
        HStack(alignment: .top, spacing: 8) {
            FireKeeperAvatar(size: 28)
            VStack(alignment: .leading, spacing: 6) {
                if !text.isEmpty {
                    Markdown(text: text, messageID: messageID, isStreaming: true)
                        .textSelection(.enabled)
                        .padding(.horizontal, 14).padding(.vertical, 10)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .background(Color.bubbleIn, in: bubbleShape)
                }
                ProcessActivityLine(activity: shownActivity)
                    .padding(.top, text.isEmpty ? 4 : 0)
            }
            Spacer(minLength: 0)
        }
        .accessibilityElement(children: .combine)
        .accessibilityLabel("\(HNames.fireKeeper) 正在回答：\(doing)")
    }
}

/// 「交给 acme-api Keeper」 as a card of its own, not in a bubble: where it
/// goes, the words the Fire Keeper wrote, and one light 「发给 … Keeper」
/// (ui-guidelines 1.6). Sent: a tick for a moment, then one line
/// 「已交给 … ›」 to the Keeper (5.11). A failure stays on the card (5.7).
struct HandoffCard: View {
    let hubs: Hubs
    let hub: Hub
    let handoff: ChatHandoff
    let smithKey: String?
    /// The Firelink it was drafted for is no longer on this device: it is not sent (5.10).
    var hubGone = false
    let onOpen: (String) -> Void

    @State private var store = ChatHandoffs.shared
    @State private var busy = false
    @State private var justSent = false
    @State private var error: String?
    @State private var sent = 0
    @State private var failed = 0
    @State private var more = false

    private var name: String { HNames.projectKeeper(handoff.project) }

    var body: some View {
        Group {
            if handoff.sentAt > 0 && !justSent {
                collapsed
            } else {
                card
            }
        }
        .animation(.smooth, value: handoff.sentAt > 0 && !justSent)
        .sensoryFeedback(.success, trigger: sent)
        .sensoryFeedback(.error, trigger: failed)
    }

    private var collapsed: some View {
        Button {
            if let k = smithKey { onOpen(k) }
        } label: {
            HStack(spacing: 6) {
                Image(systemName: "checkmark").foregroundStyle(StateTone.unread.text)
                Text("已交给 \(name) · \(ChatItems.clockLabel(Date(timeIntervalSince1970: Double(handoff.sentAt) / 1000), calendar: .current))")
                    .lineLimit(1)
                Image(systemName: "chevron.right").font(.caption2.weight(.semibold)).foregroundStyle(.tertiary)
            }
            .font(.footnote)
            .foregroundStyle(.secondary)
            .padding(.horizontal, 12)
            .frame(minHeight: 32)
            .background(Color.bubbleIn, in: .capsule)
            .contentShape(.capsule)
        }
        .buttonStyle(.plain)
        .accessibilityHint("打开 \(name)")
        .transition(.blurReplace)
    }

    private var card: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack(spacing: 8) {
                Image(systemName: "arrow.turn.up.right").foregroundStyle(.secondary)
                // Where it goes is never cut (7.7).
                Text(smithKey == nil ? "交给 \(projectTitle(handoff.project))（会在 \(handoff.machine) 上开一个 Keeper）"
                                     : "交给 \(name) · \(handoff.machine)")
                    .font(.subheadline.weight(.medium))
                    .fixedSize(horizontal: false, vertical: true)
            }
            Text(handoff.text)
                .font(.subheadline)
                .lineLimit(more ? nil : 6)
                .textSelection(.enabled)
                .frame(maxWidth: .infinity, alignment: .leading)
            Text("出处：这段对话").font(.caption).foregroundStyle(.secondary)
            HStack(spacing: 8) {
                Button(action: send) {
                    HStack(spacing: 6) {
                        if justSent { Image(systemName: "checkmark") }
                        Text(justSent ? "已发出" : "发给 \(name)").lineLimit(1)
                    }
                    .opacity(busy ? 0 : 1)
                    .overlay { if busy { ProgressView().controlSize(.small) } }
                }
                .answerStyle(primary: false)
                .disabled(busy || justSent)
                Spacer(minLength: 0)
                Menu {
                    Button(more ? "收起" : "看全部", systemImage: "text.alignleft") { withAnimation(.smooth) { more.toggle() } }
                    Button("复制这段话", systemImage: "doc.on.doc") { UIPasteboard.general.string = handoff.text }
                    Button("不发了", systemImage: "xmark", role: .destructive) { drop() }
                } label: {
                    Image(systemName: "ellipsis.circle").font(.title3)
                        .frame(width: 44, height: 44).contentShape(.rect)
                }
                .accessibilityLabel("交给 \(name) 的更多操作")
            }
            if let error {
                NoticeLine(kind: .error, text: error, action: NoticeAction(label: "关掉提示", symbol: "xmark") { self.error = nil })
                    .font(.footnote)
            }
        }
        .padding(14)
        .background(Color(uiColor: .secondarySystemGroupedBackground), in: .rect(cornerRadius: 16, style: .continuous))
        .overlay { RoundedRectangle(cornerRadius: 16, style: .continuous).strokeBorder(Color(uiColor: .separator), lineWidth: 0.5) }
        .accessibilityElement(children: .contain)
        .accessibilityLabel("交给 \(name)")
    }

    /// One go: a failure stays here, never sent again by itself (5.7).
    private func send() {
        guard !hubGone else {
            error = "没交出去：\(name) 所在的 Firelink 已经不在这台设备上了"
            failed += 1
            return
        }
        busy = true
        error = nil
        Task {
            let place = target
            let pid = place.projectId.isEmpty ? (handoff.projectId ?? "") : place.projectId
            switch await hubs.askKeeper(hub.id, project: handoff.project, projectId: pid,
                                        machineId: place.machine, envId: place.env,
                                        cwd: place.cwd, text: handoff.text) {
            case .success(let k):
                store.smith[handoff.id] = k
                justSent = true
                busy = false
                sent += 1
                AccessibilityNotification.Announcement("已交给 \(name)").post()
                try? await Task.sleep(for: .seconds(2))
                store.sent[handoff.id] = nowMs()
                if handoff.id.hasPrefix("draft-") { markDraft() }
                withAnimation(.smooth) { justSent = false }
            case .failure(let e):
                error = "没交出去：\(e.text)"
                failed += 1
                busy = false
            }
        }
    }

    /// Where the Smith runs, or is to start: its machine, environment and
    /// directory.
    private var target: (machine: String, env: String, cwd: String, projectId: String) {
        if let k = smithKey, let s = hub.fleet.sessions[k] {
            return (s.ref.machineID, s.ref.envID, s.cwd, hub.hasLedger ? s.projectID : "")
        }
        let machine = handoff.machineId ?? hub.fleet.machines.values.first { $0.name == handoff.machine }?.machineID ?? handoff.machine
        let pid = handoff.projectId ?? ""
        let latest = hub.fleet.sessions.values.filter { s in
            guard s.ref.machineID == machine else { return false }
            return !pid.isEmpty ? s.projectID == pid : projectName(s) == handoff.project
        }
        .max { $0.updatedAtMs < $1.updatedAtMs }
        // R2 + WSL: a new keeper handoff targets the runtime sharing the
        // candidate env's filesystem (native or the same WSL distro). If no
        // usable runtime exists, keep the recorded env so the hub answers with
        // the authoritative R3/routing error instead of a client guess.
        let baseEnvID = latest?.ref.envID ?? "native"
        let fsKey = MachineFilesystem.key(forEnvID: baseEnvID)
        let runtimeEnv = MachineGroups.startableRuntime(in: hub.fleet, machineId: machine, fsKey: fsKey)?.envID
        return (machine, runtimeEnv ?? baseEnvID, latest?.cwd ?? "", pid)
    }

    private func markDraft() {
        for (k, list) in store.drafts {
            store.drafts[k] = list.map { var h = $0; if h.id == handoff.id { h.sentAt = store.sent[h.id] ?? nowMs() }; return h }
        }
    }

    private func drop() {
        withAnimation(.smooth) {
            for (k, list) in store.drafts { store.drafts[k] = list.filter { $0.id != handoff.id } }
            // One from the conversation: put away as if sent nowhere.
            if !handoff.id.hasPrefix("draft-") { store.sent[handoff.id] = -1 }
        }
    }
}

/// Protocol handoff card (`SessionSummary.handoffs`, docs/layout.md §12.7) covering
/// all 4 states: `DRAFT`, `SENDING`, `SENT`, and `FAILED`.
struct ProtocolHandoffCard: View {
    let hubs: Hubs
    let hub: Hub
    let handoff: ProtocolHandoff
    var readOnly = false
    let onOpenSmith: (String) -> Void
    let onOpenProject: () -> Void

    @State private var sending = false
    @State private var expanded = false
    @State private var error: String?
    @State private var maybeSent = false
    @State private var sentPulse = 0
    @State private var failedPulse = 0

    private var smithTitle: String { HNames.projectKeeper(handoff.projectName) }

    var body: some View {
        Group {
            switch handoff.state {
            case .sent:
                sentRow
            case .draft, .sending, .failed, .unspecified, .UNRECOGNIZED:
                card
            }
        }
        .animation(.smooth, value: handoff.state)
        .sensoryFeedback(.success, trigger: sentPulse)
        .sensoryFeedback(.error, trigger: failedPulse)
    }

    private var sentRow: some View {
        Button {
            if let key = handoff.smithKey {
                onOpenSmith(key)
            } else {
                onOpenProject()
            }
        } label: {
            HStack(spacing: 6) {
                Image(systemName: "checkmark").foregroundStyle(StateTone.unread.text)
                Text("已交给 \(smithTitle)").lineLimit(1)
                Image(systemName: "chevron.right").font(.caption2.weight(.semibold)).foregroundStyle(.tertiary)
            }
            .font(.footnote)
            .foregroundStyle(.secondary)
            .padding(.horizontal, 12)
            .frame(minHeight: 32)
            .background(Color.bubbleIn, in: .capsule)
            .contentShape(.capsule)
        }
        .buttonStyle(.plain)
        .accessibilityLabel("已交给 \(smithTitle)")
        .accessibilityHint(handoff.smithKey != nil ? "打开 \(smithTitle)" : "打开项目 \(handoff.projectName)")
        .transition(.blurReplace)
    }

    private var card: some View {
        let inFlight = handoff.state == .sending || sending
        let isOwner = hub.canManageProjects && !readOnly
        return VStack(alignment: .leading, spacing: 10) {
            HStack(spacing: 8) {
                Image(systemName: "arrow.turn.up.right").foregroundStyle(.secondary)
                Text("交给 \(smithTitle)")
                    .font(.subheadline.weight(.medium))
                    .fixedSize(horizontal: false, vertical: true)
                Spacer(minLength: 0)
                Menu {
                    Button(expanded ? "收起" : "看全部", systemImage: "text.alignleft") {
                        withAnimation(.smooth) { expanded.toggle() }
                    }
                    Button("复制这段话", systemImage: "doc.on.doc") {
                        UIPasteboard.general.string = handoff.text
                    }
                } label: {
                    Image(systemName: "ellipsis")
                        .font(.subheadline)
                        .foregroundStyle(.secondary)
                        .frame(width: 32, height: 32)
                        .contentShape(.rect)
                }
                .accessibilityLabel("交给 \(smithTitle) 的更多操作")
            }

            Text(handoff.text)
                .font(.subheadline)
                .lineLimit(expanded ? nil : 6)
                .textSelection(.enabled)
                .frame(maxWidth: .infinity, alignment: .leading)

            switch handoff.state {
            case .draft, .sending:
                if isOwner {
                    Button(action: confirm) {
                        ZStack {
                            Text("发给 \(smithTitle)")
                                .lineLimit(1)
                                .opacity(inFlight ? 0 : 1)
                            if inFlight {
                                ProgressView().controlSize(.small)
                            }
                        }
                    }
                    .answerStyle(primary: false)
                    .disabled(inFlight || (!hub.demo && !hub.status.isOnline))
                    .accessibilityLabel("发给 \(smithTitle)")
                } else {
                    Text("需由 owner 确认发送")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }
            case .failed:
                // L1 ConfirmHandoff is idempotent and does NOT retry FAILED; never show a retry button (docs/layout.md §12.7).
                NoticeLine(kind: .error, text: "没交成：\(handoff.error.isEmpty ? "发送失败" : handoff.error)")
                    .font(.footnote)
                if let smithKey = handoff.smithKey {
                    Button {
                        onOpenSmith(smithKey)
                    } label: {
                        Text("去 \(smithTitle) 看看").lineLimit(1)
                    }
                    .answerStyle(primary: false)
                }
            default:
                EmptyView()
            }

            if let error {
                NoticeLine(kind: maybeSent ? .warning : .error, text: error,
                           action: NoticeAction(label: "关掉提示", symbol: "xmark") { self.error = nil })
                    .font(.footnote)
            }
        }
        .padding(14)
        .background(Color(uiColor: .secondarySystemGroupedBackground), in: .rect(cornerRadius: 16, style: .continuous))
        .overlay { RoundedRectangle(cornerRadius: 16, style: .continuous).strokeBorder(Color(uiColor: .separator), lineWidth: 0.5) }
        .accessibilityElement(children: .contain)
        .accessibilityLabel("交给 \(smithTitle)")
    }

    private func confirm() {
        guard !sending, handoff.state == .draft else { return }
        sending = true
        error = nil
        maybeSent = false
        Task {
            let res = await hubs.confirmHandoff(hub.id, handoffId: handoff.id)
            sending = false
            if let err = res.error {
                maybeSent = res.maybeSent
                error = err
                failedPulse += 1
            } else {
                sentPulse += 1
                AccessibilityNotification.Announcement("已交给 \(smithTitle)").post()
            }
        }
    }
}
