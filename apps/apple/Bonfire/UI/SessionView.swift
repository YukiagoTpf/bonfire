import PhotosUI
import SwiftUI

/// A session: its turns, the cards waiting in it, and a box to write to the
/// agent (docs/architecture.md §7.3, §7.4).
struct SessionView: View {
    let hubs: Hubs
    let hub: Hub
    let key: String
    /// Opens another session of the same hub, by key.
    let onOpen: (String) -> Void
    /// Opens the welcome page with this session's machine, project and agent.
    let onNewSession: ((NewSessionSeed) -> Void)?

    @State private var model: SessionModel
    /// Set when the page first appears; the model follows while it lives.
    @State private var following: SessionModel.Following?
    /// Work lines that are open, by turn and segment.
    @State private var open: Set<String> = []
    /// What is typed, here so that an answer can be quoted into it; kept
    /// on the phone until sent, and on the hub for the other devices
    /// (Drafts).
    @State private var draft: String
    /// Whether the page follows what is added at the bottom: set only by
    /// the user's own scrolling, never by the content growing under them.
    @State private var nearBottom = true
    @State private var atBottom = true
    @State private var scrolling = false
    @State private var position = ScrollPosition(edge: .bottom)
    @State private var loadingEarlier = false
    @State private var terminal = false
    @State private var changes = false
    @State private var confirmEnd = false
    /// The page's one line of feedback, above the box (docs/ui-guidelines.md 5.10).
    @State private var board = NoticeBoard()
    /// The photo picker hangs here, on the page, not on the bar that
    /// redraws while the agent works (F12).
    @State private var pickPhotos = false
    @State private var photos: [PhotosPickerItem] = []
    /// When the user last looked at the session, from anywhere, as the
    /// page opened: what finished after it is summed up above the box
    /// until tapped away (docs/ui-research.md R20).
    @State private var lastLooked: Int64
    @State private var awayDismissed = false
    @Environment(\.scenePhase) private var phase
    @Environment(\.appActions) private var appActions

    init(hubs: Hubs, hub: Hub, key: String, onOpen: @escaping (String) -> Void = { _ in },
         onNewSession: ((NewSessionSeed) -> Void)? = nil) {
        self.hubs = hubs
        self.hub = hub
        self.key = key
        self.onOpen = onOpen
        self.onNewSession = onNewSession
        _model = State(initialValue: SessionModel(link: hub.link, key: key))
        _draft = State(initialValue: Drafts.text(hub: hub.id, session: key))
        _lastLooked = State(initialValue: hub.fleet.sessions[key]?.seenAtMs ?? 0)
    }

    private var summary: SessionSummary? { hub.fleet.sessions[key] }
    /// The accounts of the session's agent on its computer.
    private var usage: AgentUsage? {
        guard let s = summary else { return nil }
        return hub.fleet.machines[s.ref.machineID]?.usage.first { $0.agent == s.agent }
    }
    private var state: SessionState { summary?.state ?? .unknown }
    /// The session the pane went on with (a new conversation), if any.
    private var continuedKey: String? {
        guard let next = summary?.continuedBy, !next.isEmpty else { return nil }
        return "\(model.ref.machineID)/\(model.ref.envID)/\(next)"
    }

    var body: some View {
        let cards = hub.fleet.pending.filter { $0.session.key == key }
        // Until the turn ends: the session's state may change before the
        // words reach the transcript, and the hub clears them once they have.
        let live = !model.liveTail.isEmpty && model.turns.last?.state == .running
        ScrollView {
            LazyVStack(alignment: .leading, spacing: 22) {
                top
                // Turns the conversation went back past are no longer in it (docs/protocol.md §6.6).
                ForEach(model.turns.filter { !isUnchanged($0) && !$0.abandoned }, id: \.turnID) { t in
                    TurnView(turn: t, cwd: summary?.cwd ?? "", items: model.items, open: $open,
                             loadItems: { await model.loadItems(from: $0, to: $1) },
                             onQuote: { draft = quote($0) + draft },
                             // What it writes now goes with the turn under way.
                             live: live && t.turnID == model.turns.last?.turnID ? model.liveTail : "",
                             onRetry: t.turnID == model.turns.last?.turnID && canRetry ? { retry() } : nil) { text, note, files in
                        let bubble = Bubble(text: text, note: note, systemImage: note == nil ? "" : "text.bubble", attachments: files)
                        if note == nil, canRewind {
                            bubble.contextMenu { promptMenu(t) }
                        } else {
                            bubble
                        }
                    }
                }
                // Typed while it works: waiting in the agent's queue (docs/protocol.md §6.5).
                // Claude's queue shows in its transcript and can be worked from here.
                ForEach(Array((summary?.queued ?? []).enumerated()), id: \.offset) { i, q in
                    Bubble(text: q, note: "排队中", systemImage: "clock")
                        .contextMenu { queueMenu(i, q) }
                        .transition(.asymmetric(insertion: .push(from: .bottom), removal: .opacity))
                }
                // Sent from here while Codex or Pi worked: the app's own queue,
                // worked where the agent allows (AgentInfo.actions).
                ForEach(Array(model.pending.enumerated()), id: \.offset) { i, q in
                    Bubble(text: q, note: "排队中", systemImage: "clock")
                        .contextMenu { queueMenu(i, q, local: true) }
                        .transition(.asymmetric(insertion: .push(from: .bottom), removal: .opacity))
                }
                ForEach(cards, id: \.id) { ix in
                    InteractionPanel(ix: ix, agent: summary?.agent ?? "") {
                        await answerCard(hubs, hub: hub.id, interaction: ix.id, $0)
                    }
                    .transition(.asymmetric(insertion: .push(from: .bottom), removal: .opacity.combined(with: .scale(scale: 0.95))))
                }
                if let next = continuedKey {
                    Button { onOpen(next) } label: {
                        HStack(spacing: 6) {
                            Text("窗格里开始了新会话")
                            Image(systemName: "arrow.right")
                        }
                        .font(.subheadline)
                        .padding(.horizontal, 6)
                    }
                    .buttonStyle(.glass)
                    .frame(maxWidth: .infinity)
                }
            }
            .padding(.horizontal, 16)
            .padding(.vertical, 12)
            .frame(maxWidth: readableWidth)
            .frame(maxWidth: .infinity)
            .animation(.smooth, value: cards.map(\.id))
            .animation(.smooth, value: (summary?.queued ?? []) + model.pending)
            .animation(.smooth, value: live)
        }
        .scrollPosition($position)
        .defaultScrollAnchor(.bottom)
        // Follows new content at the bottom; holds still while reading above,
        // and while earlier turns come in on top.
        .defaultScrollAnchor(nearBottom || loadingEarlier ? .bottom : .top, for: .sizeChanges)
        .onScrollGeometryChange(for: Bool.self) { g in
            g.contentOffset.y + g.containerSize.height >= g.contentSize.height - 80
        } action: { _, v in
            atBottom = v
            if scrolling { nearBottom = v }
        }
        .onScrollPhaseChange { _, phase in
            scrolling = phase == .tracking || phase == .interacting || phase == .decelerating
            if scrolling { nearBottom = atBottom }
        }
        // An answer written live grows by lines at a time, faster than the
        // anchor alone keeps up with: go down with it.
        .onScrollGeometryChange(for: CGFloat.self) { $0.contentSize.height } action: { old, new in
            if new > old && nearBottom && !scrolling && !loadingEarlier { position.scrollTo(edge: .bottom) }
        }
        .scrollDismissesKeyboard(.interactively)
        // A tap on the page, off any control, puts the keyboard away.
        .onTapGesture { hideKeyboard() }
        .onChange(of: draft) { _, t in hub.editDraft(key, t) }
        // Edited later on another device: go on from there.
        .onChange(of: summary?.draft.editedAtMs) {
            let t = Drafts.text(hub: hub.id, session: key)
            if t != draft { draft = t }
        }
        // A bar, not an inset: the scroll edge softens under the glass.
        .safeAreaBar(edge: .bottom) {
            VStack(spacing: 6) {
                if let line = awayLine {
                    Button { withAnimation(.snappy) { awayDismissed = true } } label: {
                        HStack(spacing: 6) {
                            Image(systemName: "clock.arrow.circlepath")
                            Text(line).lineLimit(1)
                            Image(systemName: "xmark").font(.caption2.weight(.bold)).foregroundStyle(.tertiary)
                        }
                        .font(.footnote).foregroundStyle(.secondary)
                        .padding(.horizontal, 14).padding(.vertical, 8)
                        .frame(minHeight: 44)
                    }
                    .buttonStyle(.plain)
                    .glassEffect(.regular.interactive(), in: .capsule)
                    .accessibilityHint("关掉")
                    .transition(.blurReplace)
                }
                Composer(model: model, text: $draft, working: state == .working, ended: summary?.hostStatus == .notRunning,
                         asking: cards.contains { if case .question = $0.content { true } else { false } },
                         session: summary, usage: usage, taskStop: taskStop, pickPhotos: $pickPhotos, photos: $photos)
            }
            .animation(.snappy, value: awayLine)
        }
        .photosPicker(isPresented: $pickPhotos, selection: $photos, maxSelectionCount: 10, matching: .any(of: [.images, .videos]))
        // The title for the back button's history; the bar shows the face.
        .navigationTitle(summary?.displayTitle ?? model.ref.sessionID)
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            let running = summary?.hostStatus != .notRunning
            ToolbarItem(placement: .principal) { titleView }
                .sharedBackgroundVisibility(.hidden)
            ToolbarItemGroup(placement: .topBarTrailing) {
                if running {
                    Button("打开终端", systemImage: "terminal") { terminal = true }
                }
                if running || onNewSession != nil || summary?.resumeCommand != nil || hub.canSetEmoji {
                    Menu("更多会话操作", systemImage: "ellipsis.circle") {
                        if let onNewSession, let s = summary {
                            // A new tab beside this one, in the same workspace
                            // (docs/layout.md §3.3); this session stays as it is.
                            Button("新建会话", systemImage: "plus") {
                                onNewSession(NewSessionSeed(hubId: hub.id, machineId: s.ref.machineID, envId: s.ref.envID,
                                                            cwd: s.cwd, launcher: s.launcher, agent: s.agent,
                                                            workspace: s.workspaceName.trimmingCharacters(in: .whitespaces)))
                            }
                        }
                        if hub.canSetEmoji && summary != nil {
                            Button("换头像", systemImage: "face.smiling") { appActions.changeAvatar(hub.id, key) }
                        }
                        if running {
                            Button("回到电脑", systemImage: "desktopcomputer") { returnToComputer() }
                            Button("看改动", systemImage: "plus.forwardslash.minus") { changes = true }
                        }
                        // To go on with it in a terminal on the computer (docs/ui-research.md R20).
                        if let cmd = summary?.resumeCommand {
                            Section {
                                Button("复制恢复命令", systemImage: "doc.on.doc") {
                                    UIPasteboard.general.string = cmd
                                    board.done("已复制恢复命令")
                                }
                            }
                        }
                        // Last, and red (docs/ui-guidelines.md 1.5).
                        if running {
                            Section {
                                Button("结束会话", systemImage: "stop.circle", role: .destructive) { confirmEnd = true }
                                    .disabled(state == .working)
                            }
                        }
                    }
                }
            }
        }
        .confirmationDialog("结束会话？", isPresented: $confirmEnd, titleVisibility: .visible) {
            Button("结束会话", role: .destructive) { end(closePane: false) }
            Button("结束并关掉窗格", role: .destructive) { end(closePane: true) }
        } message: {
            Text("agent 会正常退出，对话留在已结束里，可以再恢复")
        }
        .environment(board)
        .environment(\.blobSource, model.blobSource)
        .environment(\.gallery) { [model] in pageImages(model.turns.filter { !$0.abandoned }, session: model.ref.key) }
        .navigationDestination(isPresented: $terminal) { TerminalView(hub: hub, key: key) }
        .sheet(isPresented: $changes) { ChangesView(model: model) }
        .onAppear { if following == nil { following = SessionModel.Following(model) } }
        // Seen while it finishes in front of the user (docs/architecture.md §6.4).
        // Back in front on this page: what finished meanwhile is seen now.
        .onChange(of: phase) { _, p in
            if p == .active && state == .unread { Task { await model.markSeen() } }
        }
        .onChange(of: state) { _, s in
            if s == .unread { Task { await model.markSeen() } }
            // Stopped without taking what was queued: the transcript would
            // have shown it by now.
            if s != .working && !model.pending.isEmpty {
                Task {
                    try? await Task.sleep(for: .seconds(15))
                    if state != .working { model.dropPending() }
                }
            }
        }
    }

    /// "离开期间做完 2 轮 · 改了 5 个文件": the turns that ended since the
    /// user last looked, from anywhere (docs/ui-research.md R20). The
    /// transcript's clock is the computer's; a few seconds of leeway.
    private var awayLine: String? {
        guard !awayDismissed, lastLooked > 0 else { return nil }
        let done = model.turns.filter { !$0.abandoned && !isUnchanged($0) && $0.state != .running && $0.endedAtMs > lastLooked + 5000 }
        guard !done.isEmpty else { return nil }
        let files = Set(done.flatMap { $0.edits.map(\.path) })
        var parts = ["做完 \(done.count) 轮"]
        if !files.isEmpty { parts.append("改了 \(files.count) 个文件") }
        if state == .working { parts.append("还在工作") }
        return "离开期间" + parts.joined(separator: " · ")
    }

    private func end(closePane: Bool) {
        // What failed and what to do (docs/ui-guidelines.md 5.4).
        Task {
            await board.run("正在结束会话…", done: nil, failed: "会话没结束") {
                await model.endSession(closePane: closePane).map { "\($0)。再试一次，或者在电脑上退出 agent" }
            }
        }
    }

    private var canRetry: Bool {
        summary?.hostStatus != .notRunning && state != .working && (hub.account.role == "owner" || hub.account.role == "limited")
    }

    /// After the agent gave up on a passing error: go on.
    private func retry() {
        Task {
            switch await model.send("继续", msgID: UUID().uuidString) {
            case .sent: board.clear()
            case .refused(let r, _): board.fail("没重试成：" + refusalText(r))
            case .failed(let why, _): board.fail("没重试成：" + why)
            }
        }
    }

    /// What the session's agent lets the phone do (docs/protocol.md §6.5–6.7).
    private var actions: Set<String> { summary.map { hub.fleet.actions($0) } ?? [] }

    /// How its background tasks can be stopped from here.
    private var taskStop: TaskStop {
        guard hub.account.role == "owner" || hub.account.role == "limited" else { return .none }
        if actions.contains("background.stop") { return .each }
        return actions.contains("background.stop_all") ? .all : .none
    }

    /// Going back works where the agent offers it, from a device that may
    /// write, while it does nothing.
    private var canRewind: Bool {
        actions.contains("rewind") && summary?.hostStatus != .notRunning && state != .working
            && (hub.account.role == "owner" || hub.account.role == "limited")
    }

    /// Long press on one of the user's messages: go back to before it, the
    /// message back in the box (docs/protocol.md §6.6). Only Claude puts
    /// the code back too.
    @ViewBuilder private func promptMenu(_ t: Turn) -> some View {
        if actions.contains("rewind.code") {
            Menu("从这里重来", systemImage: "arrow.uturn.backward") {
                Button("回退对话和代码") { rewind(t, code: true) }
                Button("只回退对话") { rewind(t, code: false) }
            }
        } else {
            Button("从这里重来", systemImage: "arrow.uturn.backward") { rewind(t, code: false) }
        }
        Button("复制", systemImage: "doc.on.doc") { UIPasteboard.general.string = t.prompt }
    }

    private func rewind(_ t: Turn, code: Bool) {
        // Later turns with the same words, to tell them apart.
        let first = { (s: String) in s.trimmingCharacters(in: .whitespacesAndNewlines).components(separatedBy: "\n")[0] }
        let skip = model.turns.filter { $0.seqFrom > t.seqFrom && !$0.abandoned && first($0.prompt) == first(t.prompt) }.count
        Task {
            let (done, error) = await model.rewind(t, skip: skip, restoreCode: code)
            if error == nil {
                draft = draft.isEmpty ? t.prompt : draft + "\n" + t.prompt
            }
            if let error {
                board.fail("没回退成：" + error)
                return
            }
            var text = "已回到这句话之前，这句话放回输入框了"
            if code, done?.codeRestored == false { text += "（这一段没有可回退的代码）" }
            board.done(text)
        }
    }

    /// Long press on a queued message: what the agent allows. local: one
    /// the app shows itself (Codex, Pi).
    @ViewBuilder private func queueMenu(_ i: Int, _ text: String, local: Bool = false) -> some View {
        if hub.account.role == "owner" || hub.account.role == "limited" {
            if actions.contains("queue.send_now") {
                Button("立即发送", systemImage: "paperplane") { queue(.sendNow, i, text, local: local) }
            }
            if actions.contains("queue.withdraw") {
                Button("撤回", systemImage: "arrow.uturn.backward") { queue(.withdraw, i, text, local: local) }
            }
        }
        Button("复制", systemImage: "doc.on.doc") { UIPasteboard.general.string = text }
    }

    /// Send now hands every queued message over mid-turn (Codex and Pi stop
    /// what runs to do it); withdraw puts the message back in the box,
    /// after what is typed there.
    private func queue(_ kind: Bonfire_V1_QueueActionKind, _ i: Int, _ text: String, local: Bool = false) {
        Task {
            let (taken, error) = await model.queueAction(kind, index: i, text: text)
            if let taken, kind == .withdraw {
                draft = draft.isEmpty ? taken : draft + "\n" + taken
                if local { withAnimation(.smooth) { model.forgetPending(text) } }
            }
            if let error {
                board.fail((kind == .withdraw ? "没撤回：" : "没发出去：") + error)
                return
            }
            let sent = summary?.agent == "claude" ? "已交给 agent" : "已打断，交给 agent 了"
            board.done(kind == .withdraw ? "已撤回，放回输入框了" : sent)
        }
    }

    /// The terminal and the cards go back to the computer, and herdr there
    /// shows this session (docs/architecture.md §8.6).
    private func returnToComputer() {
        Task {
            let (done, error) = await model.returnToComputer()
            if let error {
                board.fail("没切过去：" + error)
                return
            }
            var text = "电脑上已切到这个会话"
            if let n = done?.handedBack, n > 0 { text += " · \(n) 个问题交回终端" }
            board.done(text)
        }
    }

    /// The bar's title: the session's face beside its title, and under it
    /// the state and where it runs.
    private var titleView: some View {
        HStack(spacing: 8) {
            if let s = summary {
                SessionFace(hubId: hub.id, session: s, project: projectName(s), size: 28)
            }
            VStack(alignment: .leading, spacing: 0) {
                Text(summary?.displayTitle ?? model.ref.sessionID).font(.headline).lineLimit(1)
                subtitle.font(.caption).lineLimit(1)
            }
        }
        .accessibilityElement(children: .combine)
    }

    /// The state's dot in the title bar: small, growing with the text (3.1).
    @ScaledMetric(relativeTo: .caption) private var dotSize: CGFloat = 7

    private var subtitle: Text {
        let tone = StateTone.of(state)
        let rest = [agentLabel(summary?.agent ?? ""), hub.fleet.machines[model.ref.machineID]?.name ?? "", summary.map(place) ?? ""]
            .filter { !$0.isEmpty }.joined(separator: " · ")
        return Text("\(Image(systemName: "circle.fill")) ").foregroundStyle(tone.dot).font(.system(size: dotSize))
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
        }
    }
}

/// Puts the keyboard away, whichever field has it.
@MainActor func hideKeyboard() {
    UIApplication.shared.sendAction(#selector(UIResponder.resignFirstResponder), to: nil, from: nil, for: nil)
}

/// An answer quoted at the top of a reply: its start, in 「」.
private func quote(_ answer: String) -> String {
    let line = answer.split(whereSeparator: \.isNewline)
        .map { $0.trimmingCharacters(in: .whitespaces).trimmingCharacters(in: CharacterSet(charactersIn: "#>-* ")) }
        .first { !$0.isEmpty } ?? ""
    return "「\(line.count > 80 ? line.prefix(79) + "…" : line)」\n"
}

/// What you said, on the right, with the files sent with it. A note under
/// it says when it is not a plain prompt: still queued, or taken in
/// mid-turn.
struct Bubble: View {
    let text: String
    var note: String?
    var systemImage = ""
    var attachments: [Attachment] = []

    var body: some View {
        VStack(alignment: .trailing, spacing: 4) {
            if !attachments.isEmpty { AttachmentList(attachments: attachments) }
            if !text.isEmpty {
                Text(text).lineLimit(30)
                    .foregroundStyle(note == "排队中" ? .secondary : .primary)
                    .padding(.horizontal, 14).padding(.vertical, 10)
                    .background(Color(uiColor: .secondarySystemBackground), in: .rect(cornerRadius: 20))
                    .overlay {
                        if note == "排队中" {
                            RoundedRectangle(cornerRadius: 20)
                                .strokeBorder(.tertiary, style: StrokeStyle(lineWidth: 1, dash: [4, 3]))
                        }
                    }
                    .textSelection(.enabled)
            }
            if let note {
                Label(note, systemImage: systemImage).font(.caption2).foregroundStyle(.secondary)
            }
        }
        .frame(maxWidth: .infinity, alignment: .trailing)
        .padding(.leading, 48)
    }
}

/// The box to write to the agent, with the refusals explained. The round key
/// sends; with nothing typed while the agent works it stops the agent.
private struct Composer: View {
    let model: SessionModel
    @Binding var text: String
    let working: Bool
    let ended: Bool
    /// A question card waits: stopping would cancel the question (F17).
    let asking: Bool
    let session: SessionSummary?
    let usage: AgentUsage?
    let taskStop: TaskStop
    @Binding var pickPhotos: Bool
    @Binding var photos: [PhotosPickerItem]

    @State private var sending = false
    @State private var resuming = false
    @Environment(NoticeBoard.self) private var board
    /// A draft on the computer that blocks sending, and the key that clears it.
    @State private var draft: (text: String, clearable: String)?
    @State private var msgID = UUID().uuidString
    @State private var sent = 0
    @State private var failed = 0
    @State private var stopped = 0
    @State private var confirmStop = false
    /// Files to go with the message, uploading or uploaded.
    @State private var files: [OutgoingFile] = []
    /// Picked photos still being read from the library (iCloud may have to
    /// download them first): shown as placeholders at once (F12).
    @State private var loading = 0
    @State private var pickFiles = false
    @State private var adding = false
    /// The add choices wait for the keyboard to finish going down.
    @State private var addAfterKeyboard = false
    /// Raises the photo picker on the update after it was lowered.
    @State private var askPhotos = 0
    /// The software keyboard is on screen: with a hardware keyboard a field
    /// is focused with none, and nothing has to wait for it.
    @State private var keyboardUp = false
    @State private var camera = false
    @FocusState private var focused: Bool

    private var typed: Bool { !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }
    /// What follows an "@" at the end of the text (at its start or after a space).
    private var atQuery: String? {
        guard let r = text.range(of: #"@[^\s@]*$"#, options: .regularExpression) else { return nil }
        if r.lowerBound > text.startIndex && !text[text.index(before: r.lowerBound)].isWhitespace { return nil }
        return String(text[r].dropFirst())
    }

    /// What follows the slash while a slash command is typed, before any space.
    private var slashQuery: String? {
        text.hasPrefix("/") && !text.contains(where: \.isWhitespace) ? String(text.dropFirst()) : nil
    }
    private var stop: Bool { working && !typed && files.isEmpty && loading == 0 }
    private var canSend: Bool { !sending && loading == 0 && (typed || !files.isEmpty) && files.allSatisfy { $0.sent != nil } }

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            notice
            GlassEffectContainer(spacing: 10) {
                VStack(alignment: .leading, spacing: 8) {
                    if ended {
                        resumeButton
                    } else {
                        if let session { ControlBar(session: session, usage: usage, model: model, taskStop: taskStop) }
                        // Typing a slash command: the agent's commands to pick from.
                        if let q = slashQuery, files.isEmpty, !sending {
                            CommandPalette(commands: model.commands, query: q) { name in
                                text = "/" + name
                                send()
                            }
                            .task { await model.loadCommands() }
                            .transition(.move(edge: .bottom).combined(with: .opacity))
                        }
                        // Typing "@": the directory's files to pick from.
                        if let q = atQuery, !sending {
                            FilePalette(model: model, query: q) { path in
                                if let r = text.range(of: #"@[^\s@]*$"#, options: .regularExpression) {
                                    text.replaceSubrange(r, with: "@" + path + " ")
                                }
                            }
                            .transition(.move(edge: .bottom).combined(with: .opacity))
                        }
                        // What the agent suggests sending next; a tap puts it in the box to edit
                        // and send (docs/ui-polish.md U7, F18).
                        if !working && !typed && files.isEmpty && !sending && !model.suggestion.isEmpty {
                            Button {
                                text = model.suggestion
                                focused = true
                            } label: {
                                Label(model.suggestion, systemImage: "sparkles")
                                    .font(.subheadline).lineLimit(2).multilineTextAlignment(.leading)
                                    .padding(.horizontal, 14).padding(.vertical, 9)
                            }
                            .buttonStyle(.plain)
                            .glassEffect(.regular.interactive(), in: .rect(cornerRadius: 20))
                            .accessibilityHint("填进输入框")
                            .transition(.blurReplace)
                        }
                        if !files.isEmpty || loading > 0 {
                            OutgoingFiles(files: $files, loading: loading, retry: upload)
                                .transition(.move(edge: .bottom).combined(with: .opacity))
                        }
                        HStack(alignment: .bottom, spacing: 10) {
                            addMenu
                            // While it works, what is sent waits its turn (docs/ui-research.md R20).
                            TextField(working ? "补充说明（会排队发送）" : "发给 agent", text: $text, axis: .vertical)
                                .lineLimit(1...8)
                                // Not disabled while sending: that took the
                                // keyboard away and brought it back (F5, F6).
                                .focused($focused)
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
                            .tint(stop ? Color.danger : .ink)
                            .disabled(!(stop || canSend))
                            .accessibilityLabel(stop ? "中断这一轮" : "发送消息")
                        }
                    }
                }
            }
        }
        .padding(.horizontal, 12)
        .padding(.bottom, 6)
        .frame(maxWidth: readableWidth)
        .frame(maxWidth: .infinity)
        .animation(.snappy, value: stop)
        .animation(.snappy, value: board.shape)
        .animation(.snappy, value: model.error)
        .animation(.snappy, value: model.suggestion)
        .animation(.snappy, value: slashQuery == nil)
        .animation(.snappy, value: atQuery == nil)
        .animation(.snappy, value: files.map(\.id))
        .animation(.snappy, value: loading)
        .onChange(of: photos) { _, picked in
            guard !picked.isEmpty else { return }
            photos = []
            loading += picked.count
            for item in picked {
                Task {
                    await add(item)
                    loading -= 1
                }
            }
        }
        .fileImporter(isPresented: $pickFiles, allowedContentTypes: [.item], allowsMultipleSelection: true) { result in
            guard case .success(let urls) = result else { return }
            for u in urls { add(file: u) }
        }
        .fullScreenCover(isPresented: $camera) {
            CameraPicker { img in
                guard let data = img.jpegData(compressionQuality: 0.9) else { return }
                addImage(data, name: "photo-\(Self.stamp()).jpg")
            }
            .ignoresSafeArea()
        }
        .sensoryFeedback(.success, trigger: sent)
        .sensoryFeedback(.error, trigger: failed)
        .sensoryFeedback(.impact(weight: .heavy), trigger: stopped)
        // Interrupting is Esc, which also cancels a question waiting on screen.
        .confirmationDialog("中断这一轮？", isPresented: $confirmStop, titleVisibility: .visible) {
            Button("仍然中断", role: .destructive) { interrupt() }
            Button("取消", role: .cancel) {}
        } message: {
            Text("会取消 \(agentLabel(session?.agent ?? "claude")) 的提问。要回答，在上面选")
        }
        .alert("电脑上有没发出去的字", isPresented: Binding(get: { draft != nil }, set: { if !$0 { draft = nil } }), presenting: draft) { d in
            Button("清空并发送", role: .destructive) { send(clear: d.clearable) }
            Button("取消", role: .cancel) {}
        } message: { d in
            Text("输入框里现在是：\n\(d.text)\n\n清空它再发你的消息？")
        }
    }

    /// The page's notice, else why the page could not load (with a retry):
    /// the one line of feedback, above the box (docs/ui-guidelines.md 5.10).
    /// A tap puts it away; one under way stays until it ends.
    @ViewBuilder private var notice: some View {
        if let n = board.current {
            NoticeLine(kind: n.kind, text: n.text, action: n.action)
                .font(.footnote)
                .noticeSurface()
                .contentShape(.rect)
                .onTapGesture { if n.kind != .progress { board.clear() } }
                .accessibilityAction(named: "关掉提示") { board.clear() }
                .transition(.blurReplace)
                .id(n.id)
        } else if let e = model.error {
            NoticeLine(kind: .error, text: e, action: NoticeAction(label: "重新加载会话", run: model.retry))
                .font(.footnote)
                .noticeSurface()
                .transition(.blurReplace)
        }
    }

    /// Shown in place of the box when the session has ended: runs the agent
    /// again with the same conversation (docs/features.md §2.2).
    @ViewBuilder private var resumeButton: some View {
        Button {
            guard let s = session else { return }
            resuming = true
            board.clear()
            Task {
                if let e = await model.resume(cwd: s.cwd, launcher: s.launcher, workspace: s.workspaceName) {
                    board.fail("会话没恢复：" + e)
                }
                resuming = false
            }
        } label: {
            HStack(spacing: 8) {
                if resuming {
                    ProgressView().tint(Color(uiColor: .systemBackground))
                } else {
                    Image(systemName: "play.fill")
                }
                Text("恢复会话")
            }
            .font(.body.weight(.semibold))
            .foregroundStyle(Color(uiColor: .systemBackground))
            .frame(maxWidth: .infinity).frame(height: 44)
        }
        .buttonStyle(.glassProminent)
        .tint(.ink)
        .disabled(resuming || session == nil)
        .accessibilityLabel("恢复会话")
    }

    /// Photos, the camera, files. Not a menu: one opened over the keyboard
    /// jumped a row as it settled, and the tap on 照片 went nowhere (F12).
    /// The keyboard goes down first, and the choice opens once it is down
    /// (docs/ui-guidelines.md 8.3), not after a guess of how long that takes.
    private var addMenu: some View {
        Button {
            guard focused, keyboardUp else { adding = true; return }
            addAfterKeyboard = true
            focused = false
        } label: {
            Image(systemName: "plus")
                .font(.body.weight(.semibold))
                .frame(width: 32, height: 32)
        }
        .buttonStyle(.glass)
        .buttonBorderShape(.circle)
        .disabled(sending)
        .confirmationDialog("添加", isPresented: $adding) {
            Button("照片") {
                // A picker that never came up left the flag set, and every
                // later tap changed nothing: lower it, and raise it on the
                // next update.
                guard pickPhotos else { pickPhotos = true; return }
                pickPhotos = false
                askPhotos += 1
            }
            if CameraPicker.available { Button("拍照") { camera = true } }
            Button("文件") { pickFiles = true }
        }
        .accessibilityLabel("添加照片或文件")
        .onChange(of: askPhotos) { pickPhotos = true }
        .onReceive(NotificationCenter.default.publisher(for: UIResponder.keyboardWillShowNotification)) { _ in
            keyboardUp = true
        }
        .onReceive(NotificationCenter.default.publisher(for: UIResponder.keyboardDidHideNotification)) { _ in
            keyboardUp = false
            if addAfterKeyboard {
                addAfterKeyboard = false
                adding = true
            }
        }
    }

    private static func stamp() -> String {
        let f = DateFormatter()
        f.dateFormat = "yyyyMMdd-HHmmss"
        return f.string(from: .now)
    }

    private func add(_ item: PhotosPickerItem) async {
        let n = files.count + 1
        if item.supportedContentTypes.contains(where: { $0.conforms(to: .movie) }) {
            guard let movie = try? await item.loadTransferable(type: PickedMovie.self) else {
                board.fail("读不了这段视频，换一段试试")
                return
            }
            let ext = movie.url.pathExtension.isEmpty ? "mov" : movie.url.pathExtension
            let mime = UTType(filenameExtension: ext)?.preferredMIMEType ?? "video/quicktime"
            start(OutgoingFile(url: movie.url, name: "video-\(Self.stamp())-\(n).\(ext)", mime: mime, thumb: nil))
        } else if let data = try? await item.loadTransferable(type: Data.self) {
            addImage(data, name: "photo-\(Self.stamp())-\(n).jpg")
        } else {
            board.fail("读不了这张图，换一张试试")
        }
    }

    private func addImage(_ data: Data, name: String) {
        do {
            let (url, final, mime) = try Files.prepareImage(data, name: name)
            let thumb = try? Files.downsample(url, maxPixels: 200)
            start(OutgoingFile(url: url, name: final, mime: mime, thumb: thumb))
        } catch {
            board.fail(failure("读不了这张图", error, next: "换一张试试"))
        }
    }

    private func add(file u: URL) {
        let scoped = u.startAccessingSecurityScopedResource()
        defer { if scoped { u.stopAccessingSecurityScopedResource() } }
        let type = (try? u.resourceValues(forKeys: [.contentTypeKey]).contentType) ?? UTType(filenameExtension: u.pathExtension)
        // Images from Files are sent like photos: smaller, without metadata.
        if let type, type.conforms(to: .image), let data = try? Data(contentsOf: u) {
            addImage(data, name: u.lastPathComponent)
            return
        }
        do {
            let copy = try Files.copyToTemp(u)
            start(OutgoingFile(url: copy, name: u.lastPathComponent, mime: type?.preferredMIMEType ?? "application/octet-stream", thumb: nil))
        } catch {
            board.fail("读不了 \(u.lastPathComponent)，换一个文件试试")
        }
    }

    private func start(_ f: OutgoingFile) {
        files.append(f)
        upload(f)
    }

    private func upload(_ f: OutgoingFile) {
        f.error = nil
        f.progress = 0
        f.task = Task {
            do {
                f.sent = try await model.upload(f)
            } catch {
                if !Task.isCancelled { f.error = plainReason(error) ?? "没传上" }
            }
        }
    }

    private func tapKey() {
        if stop {
            if asking { confirmStop = true } else { interrupt() }
        } else {
            send()
        }
    }

    private func interrupt() {
        stopped += 1
        board.clear()
        Task {
            if let e = await model.interrupt() { board.fail("没中断成：" + e) }
        }
    }

    private func send(clear: String = "") {
        sending = true
        board.clear()
        let message = text
        Task {
            switch await model.send(message, attachments: files.compactMap(\.sent), msgID: msgID, clearDraft: clear) {
            case .sent:
                // Claude's transcript shows its queue; the others' do not.
                if working && session?.agent != "claude" { model.notePending(message) }
                // What was typed meanwhile stays.
                text = text.hasPrefix(message) ? String(text.dropFirst(message.count)) : text
                files = []
                msgID = UUID().uuidString
                sent += 1
                // Sent: the keyboard goes; refused or failed it stays, to fix and send again.
                focused = false
            case .refused(let r, let msg):
                if !r.clearable.isEmpty { draft = (r.draft, r.clearable) }
                board.fail(msg + (!r.draft.isEmpty && r.clearable.isEmpty ? "：「\(r.draft)」" : ""))
                failed += 1
            case .failed(let msg, let maybeSent):
                board.fail(msg)
                if maybeSent { msgID = UUID().uuidString }
                failed += 1
            }
            sending = false
        }
    }
}

/// The images a session page shows, in order: what the user sent, what
/// answers name (once fetched), what the agent sent. The viewer swipes
/// through them (docs/ui-polish.md §4, F4).
func pageImages(_ turns: [Turn], session: String) -> [Attachment] {
    var out: [Attachment] = []
    for t in turns {
        out += t.promptAttachments.filter(\.isImage)
        var placed: [(UInt64, Attachment)] = t.shared.filter(\.isImage).map { ($0.seq, $0) }
        for s in t.steps where s.kind == .text {
            for p in namedFiles(s.text) {
                if let a = Files.shared.named(session, path: p), a.isImage { placed.append((s.seqFrom, a)) }
            }
        }
        out += placed.sorted { $0.0 < $1.0 }.map(\.1)
    }
    var seen = Set<String>()
    return out.filter { seen.insert($0.blobID).inserted }
}

/// Where a session runs in herdr: "workspace › tab", the tab only when it
/// has a name of its own rather than a number (docs/features.md §2.2).
func place(_ s: SessionSummary) -> String {
    let tab = s.tabName.trimmingCharacters(in: .whitespaces)
    guard !tab.isEmpty, !tab.allSatisfy(\.isNumber), tab != s.workspaceName else { return s.workspaceName }
    return s.workspaceName.isEmpty ? tab : "\(s.workspaceName) › \(tab)"
}
