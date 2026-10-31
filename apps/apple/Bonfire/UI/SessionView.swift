import SwiftUI

/// "工具 5 · 思考 1 · 4 分 17 秒" (docs/architecture.md §10).
func turnStats(_ t: Turn, liveMs: Int64? = nil) -> String {
    var parts: [String] = []
    if t.stats.tools > 0 { parts.append("工具 \(t.stats.tools)") }
    if t.stats.thinking > 0 { parts.append("思考 \(t.stats.thinking)") }
    let ms = liveMs ?? t.stats.durationMs
    if ms > 0 { parts.append(duration(ms)) }
    return parts.joined(separator: " · ")
}

/// A session: its turns, the cards waiting in it, and a box to write to the
/// agent (docs/architecture.md §7.3, §7.4).
struct SessionView: View {
    let hubs: Hubs
    let hub: Hub
    let key: String

    @State private var model: SessionModel
    /// Turns whose steps are open.
    @State private var open: Set<String> = []
    @State private var nearBottom = true
    @State private var loadingEarlier = false
    @State private var terminal = false

    init(hubs: Hubs, hub: Hub, key: String) {
        self.hubs = hubs
        self.hub = hub
        self.key = key
        _model = State(initialValue: SessionModel(link: hub.link, key: key))
    }

    private var summary: SessionSummary? { hub.fleet.sessions[key] }
    private var state: SessionState { summary?.state ?? .unknown }

    var body: some View {
        let cards = hub.fleet.pending.filter { $0.session.key == key }
        let live = !model.liveTail.isEmpty && state == .working
        ScrollView {
            LazyVStack(alignment: .leading, spacing: 22) {
                top
                ForEach(model.turns, id: \.turnID) { t in
                    TurnView(turn: t, items: model.items, expanded: open.contains(t.turnID)) { toggle(t) }
                }
                if live {
                    Text(model.liveTail).font(.subheadline).foregroundStyle(.secondary).lineLimit(12)
                        .transition(.opacity)
                }
                // Typed while it works: waiting in the agent's queue (docs/protocol.md §6.5).
                ForEach(Array((summary?.queued ?? []).enumerated()), id: \.offset) { _, q in
                    Bubble(text: q, note: "排队中", systemImage: "clock")
                        .transition(.asymmetric(insertion: .push(from: .bottom), removal: .opacity))
                }
                ForEach(cards, id: \.id) { ix in
                    InteractionPanel(ix: ix, agent: summary?.agent ?? "") {
                        await answerCard(hubs, hub: hub.id, interaction: ix.id, $0)
                    }
                    .transition(.asymmetric(insertion: .push(from: .bottom), removal: .opacity.combined(with: .scale(scale: 0.95))))
                }
            }
            .padding(.horizontal, 16)
            .padding(.vertical, 12)
            .frame(maxWidth: readableWidth)
            .frame(maxWidth: .infinity)
            .animation(.smooth, value: cards.map(\.id))
            .animation(.smooth, value: summary?.queued ?? [])
            .animation(.smooth, value: live)
        }
        .defaultScrollAnchor(.bottom)
        // Follows new content at the bottom; holds still while reading above,
        // and while earlier turns come in on top.
        .defaultScrollAnchor(nearBottom || loadingEarlier ? .bottom : .top, for: .sizeChanges)
        .onScrollGeometryChange(for: Bool.self) { g in
            g.contentOffset.y + g.containerSize.height >= g.contentSize.height - 80
        } action: { _, v in nearBottom = v }
        .scrollDismissesKeyboard(.interactively)
        // A bar, not an inset: the scroll edge softens under the glass.
        .safeAreaBar(edge: .bottom) {
            Composer(model: model, working: state == .working, ended: summary?.hostStatus == .notRunning)
        }
        .overlay(alignment: .top) {
            if let e = model.error {
                Label(e, systemImage: "exclamationmark.circle.fill")
                    .font(.footnote).foregroundStyle(StateTone.needsYou.text)
                    .padding(.horizontal, 14).padding(.vertical, 10)
                    .glassEffect(.regular.tint(StateTone.needsYou.tint), in: .capsule)
                    .padding(.top, 8)
            }
        }
        .navigationTitle(summary?.displayTitle ?? model.ref.sessionID)
        .navigationSubtitle(subtitle)
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            if summary?.hostStatus != .notRunning {
                ToolbarItem(placement: .topBarTrailing) {
                    Button("终端", systemImage: "apple.terminal") { terminal = true }
                }
            }
        }
        .navigationDestination(isPresented: $terminal) { TerminalView(hub: hub, key: key) }
        .task { await model.run() }
        // Seen while it finishes in front of the user (docs/architecture.md §6.4).
        .onChange(of: state) { _, s in
            if s == .unread { Task { await model.markSeen() } }
        }
    }

    private var subtitle: Text {
        let tone = StateTone.of(state)
        let rest = [agentLabel(summary?.agent ?? ""), hub.fleet.machines[model.ref.machineID]?.name ?? "", summary?.workspaceName ?? ""]
            .filter { !$0.isEmpty }.joined(separator: " · ")
        return Text("\(Image(systemName: "circle.fill")) ").foregroundStyle(tone.dot).font(.system(size: 7))
            + Text(stateLabel(state)).foregroundStyle(state == .needsYou ? tone.text : .secondary)
            + Text(rest.isEmpty ? "" : " · " + rest).foregroundStyle(.secondary)
    }

    @ViewBuilder private var top: some View {
        if !model.loaded {
            ProgressView().frame(maxWidth: .infinity).padding(24)
        } else if model.hasEarlier && !model.turns.isEmpty {
            ProgressView().controlSize(.small).frame(maxWidth: .infinity)
                .task(id: model.turns.first?.turnID) {
                    loadingEarlier = true
                    await model.loadEarlier()
                    loadingEarlier = false
                }
        } else if model.turns.isEmpty {
            Text("还没有对话").font(.subheadline).foregroundStyle(.tertiary).frame(maxWidth: .infinity).padding(24)
        }
    }

    private func toggle(_ t: Turn) {
        withAnimation(.snappy) {
            if open.contains(t.turnID) { open.remove(t.turnID) } else { open.insert(t.turnID) }
        }
        if open.contains(t.turnID) { Task { await model.loadItems(t) } }
    }
}

/// One turn: what you said, one line for the work, the answer.
private struct TurnView: View {
    let turn: Turn
    let items: [UInt64: Item]
    let expanded: Bool
    let onToggle: () -> Void

    var body: some View {
        let t = turn
        let running = t.state == .running
        VStack(alignment: .leading, spacing: 10) {
            if !t.prompt.isEmpty {
                Bubble(text: t.prompt)
            }
            if running || t.steps.count > 1 || t.steps.contains(where: { $0.kind != .text }) {
                WorkLine(turn: t, running: running, expanded: expanded, onToggle: onToggle)
            }
            if expanded {
                // The steps along a thin rule.
                HStack(alignment: .top, spacing: 12) {
                    Capsule().fill(.separator).frame(width: 2)
                    VStack(alignment: .leading, spacing: 8) {
                        let inTurn = (t.seqFrom...max(t.seqFrom, t.seqTo)).compactMap { items[$0] }
                        if inTurn.isEmpty { ProgressView().controlSize(.small) }
                        ForEach(inTurn, id: \.seq) { ItemView(item: $0) }
                    }
                }
                .padding(.leading, 4)
                .transition(.opacity.combined(with: .move(edge: .top)))
            }
            // Sent while it worked and taken in midway.
            ForEach(Array(t.interjections.enumerated()), id: \.offset) { _, text in
                Bubble(text: text, note: "中途补充", systemImage: "text.bubble")
            }
            if t.state == .interrupted {
                Tag("被中断", color: StateTone.needsYou.text, fill: StateTone.needsYou.tint)
            }
            if !t.answer.isEmpty {
                Markdown(text: t.answer).textSelection(.enabled)
            }
        }
    }
}

/// What you said, on the right. A note under it says when it is not a
/// plain prompt: still queued, or taken in mid-turn.
private struct Bubble: View {
    let text: String
    var note: String?
    var systemImage = ""

    var body: some View {
        VStack(alignment: .trailing, spacing: 4) {
            Text(text).lineLimit(30)
                .padding(.horizontal, 14).padding(.vertical, 10)
                .background(Color(uiColor: .secondarySystemBackground), in: .rect(cornerRadius: 20))
                .overlay {
                    if note == "排队中" {
                        RoundedRectangle(cornerRadius: 20)
                            .strokeBorder(.tertiary, style: StrokeStyle(lineWidth: 1, dash: [4, 3]))
                    }
                }
                .opacity(note == "排队中" ? 0.75 : 1)
                .textSelection(.enabled)
            if let note {
                Label(note, systemImage: systemImage).font(.caption2).foregroundStyle(.secondary)
                    .symbolEffect(.pulse, isActive: note == "排队中")
            }
        }
        .frame(maxWidth: .infinity, alignment: .trailing)
        .padding(.leading, 48)
    }
}

/// "工具 5 · 思考 1 · 4 分 17 秒 ›", with a live clock while it runs.
private struct WorkLine: View {
    let turn: Turn
    let running: Bool
    let expanded: Bool
    let onToggle: () -> Void

    var body: some View {
        Button(action: onToggle) {
            HStack(spacing: 6) {
                if running {
                    ProgressView().controlSize(.mini).tint(StateTone.working.dot)
                    TimelineView(.periodic(from: .now, by: 1)) { ctx in
                        let ms = turn.startedAtMs > 0 ? Int64(ctx.date.timeIntervalSince1970 * 1000) - turn.startedAtMs : nil
                        Text(["工作中", turnStats(turn, liveMs: ms)].filter { !$0.isEmpty }.joined(separator: " · "))
                            .contentTransition(.numericText())
                    }
                } else {
                    Text(turnStats(turn))
                }
                Image(systemName: "chevron.right").font(.caption2.weight(.bold)).foregroundStyle(.tertiary)
                    .rotationEffect(.degrees(expanded ? 90 : 0))
            }
            .font(.caption).foregroundStyle(.secondary)
            .padding(.vertical, 4)
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
    }
}

/// One transcript item inside an opened turn.
private struct ItemView: View {
    let item: Item

    var body: some View {
        let it = item
        switch it.kind {
        case .text:
            Text((it.role == .user ? "你：" : "") + it.text).font(.footnote).lineLimit(it.role == .user ? 6 : 12)
        case .thinking:
            Text(it.text.isEmpty ? "（思考）" : it.text).font(.footnote).italic().foregroundStyle(.secondary).lineLimit(6)
        case .toolUse:
            VStack(alignment: .leading, spacing: 2) {
                Text(it.toolName).font(.footnote.weight(.semibold))
                if !it.toolInput.isEmpty {
                    Text(it.toolInput).font(.mono).foregroundStyle(.secondary).lineLimit(4)
                }
            }
        case .toolResult:
            if !it.text.isEmpty {
                Text(it.text).font(.mono).foregroundStyle(it.isError ? StateTone.needsYou.text : .secondary).lineLimit(8)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(8)
                    .background(Color(uiColor: .tertiarySystemFill), in: .rect(cornerRadius: 10))
            }
        case .notice:
            Text(noticeLabel(it.noticeKind) + (it.text.isEmpty ? "" : "：" + it.text)).font(.caption).foregroundStyle(.secondary).lineLimit(3)
        case .image:
            Label("图片", systemImage: "photo").font(.caption).foregroundStyle(.secondary)
        default:
            EmptyView()
        }
    }

    private func noticeLabel(_ kind: String) -> String {
        switch kind {
        case "interrupted": "被中断"
        case "compacted": "上下文已压缩"
        case "task_notification": "后台任务"
        case "api_error": "API 出错"
        case "local_command": "本地命令"
        case "away_summary": "离开期间"
        default: kind
        }
    }
}

/// The box to write to the agent, with the refusals explained. The round key
/// sends; with nothing typed while the agent works it stops the agent.
private struct Composer: View {
    let model: SessionModel
    let working: Bool
    let ended: Bool

    @State private var text = ""
    @State private var sending = false
    @State private var note: String?
    /// A draft on the computer that blocks sending, and the key that clears it.
    @State private var draft: (text: String, clearable: String)?
    @State private var msgID = UUID().uuidString
    @State private var sent = 0
    @State private var failed = 0
    @State private var stopped = 0

    private var stop: Bool { working && text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }
    private var canSend: Bool { !sending && !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            if let note {
                Label(note, systemImage: "exclamationmark.circle.fill")
                    .font(.footnote).foregroundStyle(StateTone.needsYou.text)
                    .padding(.horizontal, 14).padding(.vertical, 8)
                    .glassEffect(.regular, in: .capsule)
                    .transition(.blurReplace)
            }
            GlassEffectContainer(spacing: 10) {
                HStack(alignment: .bottom, spacing: 10) {
                    TextField(ended ? "发消息会在电脑上恢复这个会话" : "发给 agent", text: $text, axis: .vertical)
                        .lineLimit(1...8)
                        .disabled(sending)
                        .padding(.horizontal, 16).padding(.vertical, 12)
                        .glassEffect(.regular.interactive(), in: .rect(cornerRadius: 24))
                    Button(action: tapKey) {
                        ZStack {
                            if sending {
                                ProgressView().tint(Color(uiColor: .systemBackground))
                            } else {
                                Image(systemName: stop ? "stop.fill" : "arrow.up")
                                    .contentTransition(.symbolEffect(.replace))
                            }
                        }
                        .font(.body.weight(.bold))
                        .foregroundStyle(stop ? .white : Color(uiColor: .systemBackground))
                        .frame(width: 32, height: 32)
                    }
                    .buttonStyle(.glassProminent)
                    .buttonBorderShape(.circle)
                    .tint(stop ? StateTone.needsYou.dot : .ink)
                    .disabled(!(stop || canSend))
                    .accessibilityLabel(stop ? "中断" : "发送")
                }
            }
        }
        .padding(.horizontal, 12)
        .padding(.bottom, 6)
        .frame(maxWidth: readableWidth)
        .frame(maxWidth: .infinity)
        .animation(.snappy, value: stop)
        .animation(.snappy, value: note)
        .sensoryFeedback(.success, trigger: sent)
        .sensoryFeedback(.error, trigger: failed)
        .sensoryFeedback(.impact(weight: .heavy), trigger: stopped)
        .alert("电脑上有没发出去的字", isPresented: Binding(get: { draft != nil }, set: { if !$0 { draft = nil } }), presenting: draft) { d in
            Button("清空并发送", role: .destructive) { send(clear: d.clearable) }
            Button("取消", role: .cancel) {}
        } message: { d in
            Text("输入框里现在是：\n\(d.text)\n\n清空它再发你的消息？")
        }
    }

    private func tapKey() {
        if stop {
            stopped += 1
            Task {
                if let e = await model.interrupt() { note = e }
            }
        } else {
            send()
        }
    }

    private func send(clear: String = "") {
        sending = true
        note = nil
        Task {
            switch await model.send(text, msgID: msgID, clearDraft: clear) {
            case .sent:
                text = ""
                msgID = UUID().uuidString
                sent += 1
            case .refused(let r, let msg):
                if !r.clearable.isEmpty { draft = (r.draft, r.clearable) }
                note = msg + (!r.draft.isEmpty && r.clearable.isEmpty ? "：「\(r.draft)」" : "")
                failed += 1
            case .failed(let msg, let maybeSent):
                note = msg
                if maybeSent { msgID = UUID().uuidString }
                failed += 1
            }
            sending = false
        }
    }
}
