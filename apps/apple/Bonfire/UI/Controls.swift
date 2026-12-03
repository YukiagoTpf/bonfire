import SwiftUI

/*
 * A session's settings and use (docs/features.md §3.10), in few words
 * (docs/ui-polish.md §3): above the box, the model and its effort, the
 * permission mode and a bar for the context. The model opens the options
 * (effort, model); the bar opens the usage (context, compaction, the
 * accounts' limits).
 */

typealias Quota = Bonfire_V1_Quota
typealias AgentUsage = Bonfire_V1_AgentUsage

/// The row above the box, chips the way the agent's own footer reads: the
/// model, the effort, the permission mode, the context. Nothing until the
/// transcript has said something. Each chip looks small and takes a
/// 44-point tap, and reads as what it changes and what it is now
/// (docs/ui-polish.md §5); what fails says so in the page's notice line.
struct ControlBar: View {
    let session: SessionSummary
    let usage: AgentUsage?
    let model: SessionModel
    var taskStop: TaskStop = .none
    /// Its environment takes changes to the settings (docs/protocol.md §11.11); else they only show.
    var canChange = true
    @Environment(NoticeBoard.self) private var board
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var models = false
    @State private var showUsage = false
    @State private var showBackground = false
    @State private var backgroundWasRunning = false
    @State private var lastRunningEnd: Date?
    /// The chip whose change is under way: it spins in its place (1.8).
    @State private var changing: Chip.Kind?
    @State private var done = 0

    var body: some View {
        let running = BackgroundTasks.runningCount(session.background, hostStatus: session.hostStatus)
        let now = Date.now
        let chipVisible = BackgroundTasks.chipVisible(
            tasks: session.background, hostStatus: session.hostStatus, now: now, popoverOpen: showBackground,
            // Keep the chip mounted until onChange records the transition.
            lastRunningEnd: backgroundWasRunning ? now : lastRunningEnd
        )
        let showSettings = session.hostStatus != .notRunning
            && (!session.model.isEmpty || session.contextWindow > 0 || !session.permissionMode.isEmpty)
        chips(showSettings: showSettings, showBackgroundChip: chipVisible, running: running)
            .animation(reduceMotion ? nil : .snappy, value: chipVisible)
            .onChange(of: running > 0, initial: true) { wasRunning, isRunning in
                backgroundWasRunning = isRunning
                lastRunningEnd = wasRunning && !isRunning ? .now : nil
            }
            .task(id: lastRunningEnd) {
                guard let lastRunningEnd else { return }
                let remaining = lastRunningEnd.addingTimeInterval(BackgroundTasks.lingerSeconds).timeIntervalSinceNow
                do {
                    try await Task.sleep(for: .seconds(max(0, remaining)))
                    if self.lastRunningEnd == lastRunningEnd { self.lastRunningEnd = nil }
                } catch {
                    // A new task started or the session view went away.
                }
            }
    }

    @ViewBuilder
    private func chips(showSettings: Bool, showBackgroundChip: Bool, running: Int) -> some View {
        let s = session
        let options = canChange && canChangeOptions(s.agent)
        let changeable = options && s.state != .working
        if showSettings || showBackgroundChip {
            ScrollView(.horizontal, showsIndicators: false) {
                HStack(spacing: 8) {
                    if showSettings && !s.model.isEmpty {
                        Button { models = true } label: {
                            Chip(symbol: "cpu", text: modelName(s.model), menu: options)
                        }
                        .buttonStyle(.plain)
                        .disabled(!options)
                        .accessibilityLabel("换模型")
                        .accessibilityValue(modelName(s.model))
                        .popover(isPresented: $models) {
                            ModelPanel(session: s, model: model)
                                .presentationCompactAdaptation(.sheet)
                                .presentationDetents([.medium, .large])
                        }
                    }
                    if showSettings && !s.effort.isEmpty {
                        Menu {
                            ForEach(effortLevels(s), id: \.self) { level in
                                Choice(title: level, subtitle: effortHint(level) ?? "", on: level == s.effort) { change(effort: level) }
                            }
                        } label: {
                            Chip(symbol: effortSymbol(s.effort), text: s.effort, menu: changeable, busy: changing == .effort)
                        }
                        .disabled(!changeable || changing != nil)
                        .accessibilityLabel("换思考强度")
                        .accessibilityValue(s.effort)
                    }
                    if showSettings, let p = permission(s.agent, s.permissionMode) {
                        let modes = canChange ? permissionMenu(s.agent, current: s.permissionMode) : []
                        if modes.isEmpty {
                            Chip(symbol: p.symbol, text: p.name, tint: p.loud ? .warning : nil)
                                .accessibilityElement(children: .ignore)
                                .accessibilityLabel("权限模式")
                                .accessibilityValue(p.name)
                        } else {
                            Menu {
                                Picker("权限模式", selection: Binding(get: { s.permissionMode }, set: { change(mode: $0) })) {
                                    ForEach(modes, id: \.self) { mode in
                                        if let m = permission(s.agent, mode) {
                                            Label(m.name, systemImage: m.symbol).tag(mode)
                                        }
                                    }
                                }
                                .pickerStyle(.inline)
                                // Listed only as what it runs in now: no switching to it.
                                if startOnly(s.agent, s.permissionMode) {
                                    Text("\(p.name) 只能在开会话时选（新建会话里的权限）")
                                }
                            } label: {
                                Chip(symbol: p.symbol, text: p.name, tint: p.loud ? .warning : nil, menu: s.state != .working,
                                     busy: changing == .mode)
                            }
                            .disabled(s.state == .working || changing != nil)
                            .accessibilityLabel("换权限模式")
                            .accessibilityValue(p.name)
                        }
                    }
                    if showSettings && s.contextWindow > 0 {
                        Button { showUsage = true } label: {
                            ContextBar(used: s.contextTokens, window: s.contextWindow)
                                .padding(.horizontal, 10).padding(.vertical, 6)
                                .glassEffect(.regular.interactive(), in: .capsule)
                                .frame(minHeight: 44)
                                .contentShape(.rect)
                        }
                        .buttonStyle(.plain)
                        .accessibilityLabel("看用量")
                        .accessibilityValue("上下文 \(Int((contextFraction(s.contextTokens, s.contextWindow) * 100).rounded()))%")
                        .popover(isPresented: $showUsage) {
                            UsagePanel(session: s, usage: usage, onCompact: canChange ? { compact() } : nil)
                                .presentationCompactAdaptation(.sheet)
                                .presentationDetents([.medium, .large])
                        }
                    }
                    // What it left running (docs/protocol.md §6.7).
                    if showBackgroundChip {
                        Button { showBackground = true } label: {
                            Chip(symbol: "timer", text: running > 0 ? "后台 \(running)" : "后台 · 刚结束")
                        }
                        .buttonStyle(.plain)
                        .accessibilityLabel("看后台任务")
                        .accessibilityValue(running > 0 ? "\(running) 个在跑" : "刚结束")
                        .popover(isPresented: $showBackground) {
                            BackgroundPanel(session: s, model: model, taskStop: taskStop)
                                .presentationCompactAdaptation(.sheet)
                                .presentationDetents([.medium, .large])
                        }
                    }
                    // Compacting is in the usage panel only, as 压缩上下文: a red
                    // two-character chip here said too little (docs/ui-polish.md §5, G4).
                }
            }
            .scrollClipDisabled()
            .font(.footnote)
            .foregroundStyle(.secondary)
            .sensoryFeedback(.success, trigger: done)
            .animation(.snappy, value: changing)
        }
    }

    private func change(mode: String) {
        guard mode != session.permissionMode, changing == nil else { return }
        run(.mode, "没换成权限模式") { await model.setOptions(permissionMode: mode) }
    }

    private func change(effort: String) {
        guard effort != session.effort, changing == nil else { return }
        run(.effort, "没换成思考强度") { await model.setOptions(effort: effort) }
    }

    /// A change in its chip: a spinner there; a failure in the notice line.
    private func run(_ chip: Chip.Kind, _ failed: String, _ work: @escaping () async -> String?) {
        changing = chip
        board.clear()
        Task {
            let err = await work()
            changing = nil
            if let err { board.fail(failed + "：" + err) } else { done += 1 }
        }
    }

    /// Long, and the panel it starts from goes: it shows in the notice line.
    private func compact() {
        Task {
            await board.run("正在压缩上下文…", done: "已压缩上下文", failed: "没压缩成") { await model.compact() }
        }
    }
}

/// An item of a menu with a line under it, ticked when picked. (A
/// picker's items show no second line.)
struct Choice: View {
    let title: String
    var subtitle = ""
    let on: Bool
    let action: () -> Void

    var body: some View {
        Toggle(isOn: Binding(get: { on }, set: { _ in action() })) {
            Text(title)
            if !subtitle.isEmpty { Text(subtitle) }
        }
    }
}

/// One chip in the row: a symbol (a spinner while its change is under
/// way), a word, and a hint of a menu when it opens one. It looks small;
/// it takes a 44-point tap (docs/ui-guidelines.md 2.2).
private struct Chip: View {
    enum Kind { case effort, mode }

    let symbol: String
    let text: String
    var tint: Color?
    var menu = false
    var busy = false

    var body: some View {
        HStack(spacing: 5) {
            if busy {
                ProgressView().controlSize(.mini)
            } else {
                Image(systemName: symbol)
            }
            Text(text).lineLimit(1)
            if menu { Image(systemName: "chevron.down").font(.caption2.weight(.semibold)).foregroundStyle(.secondary) }
        }
        .foregroundStyle(tint ?? .primary)
        .padding(.horizontal, 12).padding(.vertical, 6)
        .glassEffect(.regular.interactive(), in: .capsule)
        .frame(minHeight: 44)
        .contentShape(.rect)
    }
}

/// How full the context is: a short bar and the share, coloured as a
/// meter (docs/ui-guidelines.md 4.1).
struct ContextBar: View {
    let used: UInt64
    let window: UInt64

    var body: some View {
        let f = contextFraction(used, window)
        HStack(spacing: 6) {
            Capsule().fill(.quaternary)
                .frame(width: 36, height: 4)
                .overlay(alignment: .leading) {
                    Capsule().fill(MeterLevel(fraction: f).color).frame(width: max(2, 36 * f), height: 4)
                }
            Text("\(Int((f * 100).rounded()))%").monospacedDigit()
                .contentTransition(.numericText(value: f))
        }
        .animation(.smooth, value: f)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("上下文 \(Int((f * 100).rounded()))%")
    }
}

/// The models the agent offers, read from its own list on the computer;
/// the pick is for this session only.
struct ModelPanel: View {
    let session: SessionSummary
    let model: SessionModel
    @Environment(\.dismiss) private var dismiss
    @State private var models: [Bonfire_V1_ModelOption]?
    @State private var pending: String?
    @State private var error: String?
    @State private var done = 0
    @State private var relaunching: Bonfire_V1_ModelOption?

    var body: some View {
        let busy = session.state == .working
        NavigationStack {
            List {
                if let error {
                    NoticeLine(kind: .error, text: error)
                }
                if busy {
                    Text("Agent 工作中，做完再换").foregroundStyle(.secondary)
                } else if let models {
                    ForEach(models.filter { !$0.relaunch }, id: \.label) { m in
                        row(m, title: m.label) { pick(m.label) }
                    }
                    let more = models.filter(\.relaunch)
                    if !more.isEmpty {
                        Section {
                            ForEach(more, id: \.label) { m in
                                row(m, title: modelName(m.label)) { relaunching = m }
                            }
                        } header: {
                            Text("重开会话才能用")
                        }
                    }
                } else if error == nil {
                    HStack { Spacer(); ProgressView(); Spacer() }
                }
            }
            .navigationTitle("模型")
            .navigationBarTitleDisplayMode(.inline)
        }
        .frame(minWidth: 360, idealWidth: 400, minHeight: 420)
        .sensoryFeedback(.success, trigger: done)
        .task {
            guard !busy else { return }
            let (list, err) = await model.listModels()
            models = list
            error = err
        }
        .confirmationDialog("重开会话换成 \(relaunching.map { modelName($0.label) } ?? "")？",
                            isPresented: Binding(get: { relaunching != nil }, set: { if !$0 { relaunching = nil } }),
                            titleVisibility: .visible, presenting: relaunching) { m in
            Button("重开") { relaunch(m.label) }
        } message: { _ in
            Text("agent 先退出，再带着这个模型接着这段对话")
        }
    }

    private func row(_ m: Bonfire_V1_ModelOption, title: String, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            HStack {
                VStack(alignment: .leading, spacing: 2) {
                    Text(title).foregroundStyle(.primary)
                    if !m.description_p.isEmpty {
                        Text(m.description_p).font(.caption).foregroundStyle(.secondary).lineLimit(2)
                    }
                }
                Spacer()
                if pending == m.label {
                    ProgressView()
                } else if m.current || isCurrentModel(m.label, session.model) {
                    Image(systemName: "checkmark").foregroundStyle(.tint)
                }
            }
        }
        .disabled(pending != nil)
    }

    private func relaunch(_ label: String) {
        pending = label
        error = nil
        Task {
            let err = await model.relaunch(session, model: label)
            pending = nil
            if let err {
                error = err
            } else {
                done += 1
                dismiss()
            }
        }
    }

    private func pick(_ label: String) {
        pending = label
        error = nil
        Task {
            let err = await model.setOptions(model: label)
            pending = nil
            if let err {
                error = err
            } else {
                done += 1
                dismiss()
            }
        }
    }
}

/// How the phone may stop an agent's background tasks (docs/protocol.md
/// §6.7): one at a time (Claude), only all at once (Codex), or not at all.
enum TaskStop { case none, each, all }

/// What the agent runs in the background, running ones first. Running ones
/// can be stopped where the agent allows: swipe one (Claude), or stop them
/// all (Codex).
struct BackgroundPanel: View {
    let session: SessionSummary
    var model: SessionModel?
    var taskStop: TaskStop = .none
    /// Asked to stop, until the hub says they ended.
    @State private var stopping: Set<String> = []
    @State private var confirmAll = false
    /// The task a swipe asked to stop, until confirmed.
    @State private var confirmOne: BackgroundTask?
    @State private var error: String?
    @State private var done = 0

    var body: some View {
        let tasks = session.background.reversed()
        let running = tasks.filter { BackgroundTasks.isRunning($0, hostStatus: session.hostStatus) }
        let ended = tasks.filter { !BackgroundTasks.isRunning($0, hostStatus: session.hostStatus) }
        NavigationStack {
            List {
                if !running.isEmpty {
                    Section {
                        ForEach(running, id: \.toolUseID) { t in
                            BackgroundTaskRow(task: t, hostStatus: session.hostStatus, stopping: stopping.contains(t.toolUseID))
                                .swipeActions(edge: .trailing) {
                                    if taskStop == .each, model != nil, !stopping.contains(t.toolUseID) {
                                        Button("停止", systemImage: "stop.fill", role: .destructive) { confirmOne = t }
                                    }
                                }
                        }
                    } header: {
                        Text("在跑")
                    } footer: {
                        if let error {
                            Text(error).foregroundStyle(Color.danger)
                        } else if taskStop == .each {
                            Text("左滑可以停止")
                        }
                    }
                }
                if !ended.isEmpty {
                    Section(session.hostStatus == .notRunning ? "记录" : "结束了") {
                        ForEach(ended, id: \.toolUseID) { t in
                            BackgroundTaskRow(task: t, hostStatus: session.hostStatus)
                        }
                    }
                }
            }
            .navigationTitle("后台任务")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                if taskStop == .all, model != nil, !running.isEmpty {
                    ToolbarItem(placement: .topBarTrailing) {
                        Button("停止全部后台任务", systemImage: "stop.fill", role: .destructive) { confirmAll = true }
                            .disabled(!stopping.isEmpty)
                    }
                }
            }
            .confirmationDialog("停止全部后台任务？", isPresented: $confirmAll, titleVisibility: .visible) {
                Button("全部停止", role: .destructive) { stop(running.map(\.toolUseID), all: true) }
            } message: {
                Text("Codex 只能一起停止，不能只停一个。")
            }
            .confirmationDialog("停止这个后台任务？", isPresented: Binding { confirmOne != nil } set: { if !$0 { confirmOne = nil } },
                                titleVisibility: .visible, presenting: confirmOne) { t in
                Button("停止", role: .destructive) { stop([t.toolUseID], all: false) }
            } message: { t in
                Text(t.description_p.isEmpty ? "停了就不能接着跑" : "「\(t.description_p)」停了就不能接着跑")
            }
            .sensoryFeedback(.success, trigger: done)
            .animation(.snappy, value: stopping)
            .animation(.snappy, value: error)
        }
    }

    private func stop(_ ids: [String], all: Bool) {
        guard let model, session.hostStatus != .notRunning, let id = ids.first else { return }
        stopping.formUnion(ids)
        error = nil
        Task {
            let failed = await model.stopBackground(id, all: all)
            if let failed {
                stopping.subtract(ids)
                error = failed
            } else {
                done += 1
            }
        }
    }
}

struct BackgroundTaskRow: View {
    let task: BackgroundTask
    let hostStatus: Bonfire_V1_HostStatus
    var stopping = false

    var body: some View {
        let t = task
        let (symbol, kind): (String, String) = switch t.kind {
        case "shell": ("terminal", "命令")
        case "agent": ("person.2", "子 agent")
        case "monitor": ("dot.radiowaves.left.and.right", "监视")
        default: ("gearshape", t.kind)
        }
        let running = BackgroundTasks.isRunning(t, hostStatus: hostStatus)
        let word = switch t.state {
        case "running": running ? (stopping ? "停止中…" : "在跑") : "状态未知"
        case "completed": "完成"
        case "failed": "失败"
        case "stopped": "停了"
        default: t.state
        }
        let hasTiming = t.startedAtMs > 0 && t.endedAtMs >= t.startedAtMs
        let timing = if running && t.startedAtMs > 0 {
            "已跑 " + elapsed(since: t.startedAtMs)
        } else if !running && hasTiming {
            "用了 " + elapsed(since: t.startedAtMs, now: t.endedAtMs)
        } else {
            ""
        }
        let when = running ? "" : ago(t.endedAtMs)
        let tone: Color = t.state == "failed" ? .danger : .secondary
        VStack(alignment: .leading, spacing: 3) {
            HStack(spacing: 6) {
                Image(systemName: symbol).accessibilityHidden(true)
                Text(t.description_p.isEmpty ? kind : t.description_p).lineLimit(2)
            }
            Text([kind, word, timing, when].filter { !$0.isEmpty }.joined(separator: " · "))
                .font(.footnote).foregroundStyle(tone)
            if !t.summary.isEmpty, !running {
                Text(t.summary).font(.footnote).foregroundStyle(.secondary).lineLimit(2)
            }
        }
        .accessibilityElement(children: .combine)
    }
}

/// The context with a way to compact it, and the accounts' limits.
struct UsagePanel: View {
    let session: SessionSummary
    let usage: AgentUsage?
    /// Starts compacting; it shows in the page's notice line, the panel
    /// goes. None where the environment cannot.
    let onCompact: (() -> Void)?
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        let s = session
        let f = contextFraction(s.contextTokens, s.contextWindow)
        NavigationStack {
            List {
                Section {
                    VStack(alignment: .leading, spacing: 8) {
                        HStack {
                            Text("\(Int((f * 100).rounded()))%").font(.title3.weight(.semibold)).monospacedDigit()
                            Spacer()
                            Text("\(tokens(s.contextTokens)) / \(tokens(s.contextWindow))")
                                .monospacedDigit().foregroundStyle(.secondary)
                        }
                        ProgressView(value: f).tint(MeterLevel(fraction: f).color)
                    }
                    if let onCompact {
                        Button("压缩上下文", systemImage: "arrow.down.right.and.arrow.up.left") {
                            dismiss()
                            onCompact()
                        }
                        .disabled(s.state == .working)
                    }
                } header: {
                    Text("上下文")
                } footer: {
                    if onCompact != nil && s.state == .working { Text("Agent 工作中，做完再压缩") }
                }
                if let usage, !usage.accounts.isEmpty {
                    Section {
                        ForEach(Array(usage.accounts.enumerated()), id: \.offset) { _, a in
                            AccountRow(account: a, current: !a.id.isEmpty && a.id == s.accountID)
                        }
                    } header: {
                        Text("额度")
                    } footer: {
                        if usage.todayCostUsd > 0 || usage.weekCostUsd > 0 {
                            Text("今日 \(money(usage.todayCostUsd)) · 本周 \(money(usage.weekCostUsd))")
                        }
                    }
                }
                if s.costUsd > 0 {
                    LabeledContent("费用", value: money(s.costUsd))
                }
            }
            .navigationTitle(modelName(s.model))
            .navigationBarTitleDisplayMode(.inline)
        }
        .frame(minWidth: 360, idealWidth: 420, minHeight: 520)
    }
}

/// One account: its plan, whether it can be used, and its windows.
struct AccountRow: View {
    let account: Bonfire_V1_Account
    let current: Bool

    var body: some View {
        let a = account
        TimelineView(.everyMinute) { ctx in
            let now = Int64(ctx.date.timeIntervalSince1970 * 1000)
            VStack(alignment: .leading, spacing: 6) {
                HStack(spacing: 6) {
                    Text(accountName(a)).font(.body.weight(.medium))
                    if current { Tag("当前") }
                    Spacer()
                    if let st = accountState(a) {
                        Text(st).font(.caption).foregroundStyle(a.state == "unavailable" ? Color.danger : Color.warning)
                    }
                }
                WindowRows(windows: a.windows, now: now)
            }
            // Unusable: its words a level fainter, not faded (4.5).
            .foregroundStyle(a.state == "unavailable" ? .secondary : .primary)
        }
    }
}

/// An account's windows, "5h ▬▬▬ 62% 11/01 05:40" a line, the columns as
/// wide as their widest cell. At the accessibility text sizes each window
/// takes two lines: the words, then the bar (docs/ui-guidelines.md 3.5).
private struct WindowRows: View {
    let windows: [Quota]
    let now: Int64
    @Environment(\.dynamicTypeSize) private var size

    var body: some View {
        if size.isAccessibilitySize {
            VStack(alignment: .leading, spacing: 8) {
                ForEach(Array(windows.enumerated()), id: \.offset) { _, q in
                    let (used, reset) = figures(q)
                    VStack(alignment: .leading, spacing: 4) {
                        Text([windowName(q), "\(Int(used.rounded()))%", reset].filter { !$0.isEmpty }.joined(separator: " · "))
                            .monospacedDigit()
                        ProgressView(value: min(100, used), total: 100).tint(MeterLevel(percent: used).color)
                    }
                }
            }
            .font(.caption)
        } else {
            // SwiftUI's: Grid alone is the terminal's.
            SwiftUI.Grid(alignment: .leading, horizontalSpacing: 8, verticalSpacing: 6) {
                ForEach(Array(windows.enumerated()), id: \.offset) { _, q in
                    let (used, reset) = figures(q)
                    GridRow {
                        Text(windowName(q)).foregroundStyle(.secondary)
                        ProgressView(value: min(100, used), total: 100).tint(MeterLevel(percent: used).color)
                        Text("\(Int(used.rounded()))%").monospacedDigit().gridColumnAlignment(.trailing)
                        Text(reset).monospacedDigit().foregroundStyle(.secondary).gridColumnAlignment(.trailing)
                    }
                }
            }
            .font(.caption)
        }
    }

    /// How much is used, and when it resets; a window past its reset is empty.
    private func figures(_ q: Quota) -> (Double, String) {
        let over = q.resetsAtMs > 0 && q.resetsAtMs <= now
        return (over ? 0 : q.usedPercent, over ? "" : clock(q.resetsAtMs))
    }
}

/// The context compacted: a quiet line across the turn.
struct CompactionLine: View {
    let compaction: Bonfire_V1_Compaction?

    var body: some View {
        HStack(spacing: 10) {
            Rectangle().fill(.quaternary).frame(height: 1)
            Label(compactionText(compaction), systemImage: "arrow.down.right.and.arrow.up.left")
                .font(.caption).foregroundStyle(.secondary).lineLimit(1).fixedSize()
            Rectangle().fill(.quaternary).frame(height: 1)
        }
        .padding(.vertical, 4)
    }
}

/// What started a turn that was not the user's words, so not a bubble: a
/// scheduled wakeup (Claude's /loop), a background task that ended.
struct OriginLine: View {
    let label: String
    let systemImage: String
    let text: String

    var body: some View {
        VStack(alignment: .leading, spacing: 2) {
            Label(label, systemImage: systemImage).font(.caption.weight(.medium)).foregroundStyle(.secondary)
            if !text.isEmpty {
                Text(text).font(.footnote).foregroundStyle(.secondary).lineLimit(3)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(.vertical, 2)
    }
}

/// Model API errors in a row, in plain words: what went wrong, whether it
/// passes by itself, and the agent's own words on demand
/// (docs/protocol.md §6.8).
struct ApiErrorCard: View {
    let step: Step
    var onRetry: (() -> Void)?
    @State private var raw = false

    var body: some View {
        let e = step.apiError
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 8) {
                Image(systemName: "exclamationmark.triangle.fill").foregroundStyle(e.temporary ? Color.warning : Color.danger)
                Text(apiErrorReason(e)).font(.subheadline.weight(.medium))
                if step.count > 1 { Text("× \(step.count)").font(.caption).foregroundStyle(.secondary) }
                Spacer(minLength: 0)
                Tag(e.temporary ? "临时故障" : "要处理")
            }
            Text(e.gaveUp ? apiErrorHint(e) : "Agent 在自己重试").font(.footnote).foregroundStyle(.secondary)
            if let onRetry {
                Button("重试这一轮", systemImage: "arrow.clockwise", action: onRetry)
                    .buttonStyle(.bordered)
            }
            DisclosureGroup("原文", isExpanded: $raw.animation(.snappy)) {
                Text(step.text).font(.caption.monospaced()).foregroundStyle(.secondary).textSelection(.enabled)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(.top, 4)
            }
            .font(.footnote).foregroundStyle(.secondary)
            .frame(minHeight: 44)
        }
        .padding(12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(Color(uiColor: .secondarySystemBackground), in: .rect(cornerRadius: 14))
    }
}

func apiErrorReason(_ e: Bonfire_V1_ApiError) -> String {
    let code = e.status > 0 ? "（\(e.status)）" : ""
    switch e.kind {
    case "auth": return "登录过期，或者密钥不对"
    case "billing": return "余额或额度不够了"
    case "rate_limit": return "被限流了，或者额度用完了"
    case "overloaded": return "模型那边太忙"
    case "server": return "模型服务出错" + code
    case "network": return "网络不通或者超时"
    case "context": return "上下文太长，装不下了"
    case "request": return "请求被拒绝" + code
    default: return "模型 API 出错" + code
    }
}

func apiErrorHint(_ e: Bonfire_V1_ApiError) -> String {
    switch e.kind {
    case "auth": return "在电脑上重新登录（/login），或者检查网关的密钥。"
    case "billing": return "充值，或者换一个账号。"
    case "rate_limit": return "等一会儿再试；额度用完的话要等重置。"
    case "overloaded", "server": return "多半一会儿就好，可以重试。"
    case "network": return "检查电脑的网络和代理，再重试。"
    case "context": return "压缩一下上下文再继续。"
    default: return "看原文找原因。"
    }
}

// MARK: - Words (docs/ui-polish.md §3)

/// "Opus 5.5 · 1M · xhigh".
func modelLine(_ s: SessionSummary) -> String {
    let m = modelName(s.model)
    return s.effort.isEmpty ? m : "\(m) · \(s.effort)"
}

/// Claude's model ids as it shows them, "claude-opus-5-5[1m]" as
/// "Opus 5.5 · 1M"; other agents' as they are.
func modelName(_ model: String) -> String {
    var m = model
    let long = m.lowercased().hasSuffix("[1m]")
    if long { m = String(m.dropLast(4)) }
    if m.hasPrefix("claude-") {
        let parts = m.dropFirst(7).split(separator: "-").map(String.init)
        // Numbers make the version; a date at the end does not count.
        let version = parts.filter { $0.count < 8 && $0.allSatisfy(\.isNumber) }.joined(separator: ".")
        if let family = parts.first(where: { !$0.allSatisfy(\.isNumber) }) {
            m = family.prefix(1).uppercased() + family.dropFirst() + (version.isEmpty ? "" : " \(version)")
        }
    }
    return long ? "\(m) · 1M" : m
}

/// Whether the effort and model can be changed from here.
func canChangeOptions(_ agent: String) -> Bool { ["claude", "codex", "pi"].contains(agent) }

/// Whether a label from the model list names the session's model: the
/// same, or with its provider in front (Pi's "deepseek/deepseek-flash").
func isCurrentModel(_ label: String, _ model: String) -> Bool {
    !model.isEmpty && (label == model || label.hasSuffix("/" + model))
}

/// The efforts the session's model offers: as its agent told, else all the
/// agent may.
func effortLevels(_ s: SessionSummary) -> [String] {
    s.efforts.isEmpty ? effortLevels(s.agent) : s.efforts
}

/// The permission modes the app switches to, by the agent's names. Those
/// that let everything through are chosen only when a session starts.
func permissionModes(_ agent: String) -> [String] {
    switch agent {
    case "claude": ["default", "acceptEdits", "plan", "auto"]
    case "codex": ["on-request:workspace-write", "on-request:workspace-write:auto_review", "on-request:read-only"]
    default: []
    }
}

/// The permission menu's modes: those switched to, and the mode the session
/// runs in when it is one that lets everything through, ticked (a team's
/// sessions start in it, docs/architecture.md §5.8) though not to be
/// switched back to.
func permissionMenu(_ agent: String, current: String) -> [String] {
    let modes = permissionModes(agent)
    return startOnly(agent, current) ? modes + [current] : modes
}

/// A mode the session runs in that only starting one picks: it lets
/// everything through, and the menu does not switch to it.
func startOnly(_ agent: String, _ mode: String) -> Bool {
    permission(agent, mode)?.loud == true && !permissionModes(agent).contains(mode)
}

/// The efforts each agent offers, as it names them.
func effortLevels(_ agent: String) -> [String] {
    switch agent {
    case "codex": ["low", "medium", "high", "xhigh", "max"]
    case "pi": ["off", "minimal", "low", "medium", "high", "xhigh", "max"]
    default: ["low", "medium", "high", "xhigh", "max"]
    }
}

/// A few words on what an effort costs, under its name in the menu.
func effortHint(_ level: String) -> String? {
    switch level {
    case "off": "不思考"
    case "minimal", "low": "最快"
    case "medium": "快一些"
    case "high": "多数任务够用"
    case "xhigh": "更仔细，也更慢"
    case "max": "很慢，很仔细"
    case "ultra": "最慢最仔细"
    default: nil
    }
}

func effortSymbol(_ level: String) -> String {
    switch level {
    case "off", "minimal", "low": "gauge.with.dots.needle.0percent"
    case "medium": "gauge.with.dots.needle.33percent"
    case "high": "gauge.with.dots.needle.50percent"
    case "xhigh": "gauge.with.dots.needle.67percent"
    default: "gauge.with.dots.needle.100percent"
    }
}

struct Permission {
    let name: String
    let symbol: String
    /// Lets everything through.
    var loud = false
}

/// A permission mode as the agent shows it.
func permission(_ agent: String, _ mode: String) -> Permission? {
    if mode.isEmpty { return nil }
    if agent == "codex" {
        // "<approval>:<sandbox>", with ":auto_review" when Codex reviews
        // approvals itself; its presets' names.
        let parts = mode.split(separator: ":", omittingEmptySubsequences: false).map(String.init)
        switch parts.count > 1 ? parts[1] : "" {
        case "read-only": return Permission(name: "read only", symbol: "eye")
        case "workspace-write" where parts.count > 2 && parts[2] == "auto_review":
            return Permission(name: "approve for me", symbol: "wand.and.stars")
        case "workspace-write": return Permission(name: "ask for approval", symbol: "hand.raised")
        case "danger-full-access": return Permission(name: "full access", symbol: "exclamationmark.shield", loud: true)
        default: return Permission(name: mode, symbol: "shield")
        }
    }
    switch mode {
    case "default": return Permission(name: "manual", symbol: "hand.raised")
    case "acceptEdits", "accept-edits": return Permission(name: "accept edits", symbol: "pencil.and.outline")
    case "plan": return Permission(name: "plan", symbol: "list.bullet.clipboard")
    case "auto": return Permission(name: "auto", symbol: "wand.and.stars")
    case "dontAsk": return Permission(name: "don't ask", symbol: "hand.raised.slash")
    case "bypassPermissions": return Permission(name: "bypass", symbol: "exclamationmark.shield", loud: true)
    default: return Permission(name: mode, symbol: "shield")
    }
}

/// "950", "90.00K", "1.00M".
func tokens(_ n: UInt64) -> String {
    switch n {
    case ..<1000: "\(n)"
    case ..<1_000_000: String(format: "%.2fK", Double(n) / 1000)
    case ..<1_000_000_000: String(format: "%.2fM", Double(n) / 1_000_000)
    default: String(format: "%.2fB", Double(n) / 1_000_000_000)
    }
}

func money(_ usd: Double) -> String { usd > 0 && usd < 0.01 ? "<$0.01" : String(format: "$%.2f", usd) }

/// "11/01 05:40".
func clock(_ ms: Int64) -> String {
    if ms <= 0 { return "" }
    let f = DateFormatter()
    f.dateFormat = "MM/dd HH:mm"
    return f.string(from: Date(timeIntervalSince1970: Double(ms) / 1000))
}

func contextFraction(_ used: UInt64, _ window: UInt64) -> Double {
    window > 0 ? min(1, Double(used) / Double(window)) : 0
}

/// "5h", "7d", "7d Fable".
func windowName(_ q: Quota) -> String {
    let m = q.windowMinutes
    let w = m % 1440 == 0 ? "\(m / 1440)d" : "\(max(1, m / 60))h"
    return q.model.isEmpty ? w : "\(w) \(q.model)"
}

/// "Max", "Pro", "kiro".
func accountName(_ a: Bonfire_V1_Account) -> String {
    let plan = a.plan == "unknown" ? "" : a.plan
    let name = plan.isEmpty ? a.provider : plan.prefix(1).uppercased() + plan.dropFirst()
    return a.provider == "claude" || a.provider.isEmpty || plan.isEmpty ? name : "\(a.provider) \(name)"
}

/// "受限至 11/02 23:59", "不可用"; nil when it can be used.
func accountState(_ a: Bonfire_V1_Account) -> String? {
    switch a.state {
    case "restricted": a.availableAtMs > 0 ? "受限至 \(clock(a.availableAtMs))" : "受限"
    case "unavailable": "不可用"
    default: nil
    }
}

/// "已压缩 · 633.76K → 14.96K · 1 分 51 秒".
func compactionText(_ c: Bonfire_V1_Compaction?) -> String {
    guard let c else { return "已压缩" }
    var s = "已压缩"
    if c.tokensBefore > 0 && c.tokensAfter > 0 {
        s += " · \(tokens(c.tokensBefore)) → \(tokens(c.tokensAfter))"
    } else if c.tokensBefore > 0 {
        s += " · \(tokens(c.tokensBefore))"
    }
    if c.durationMs >= 1000 { s += " · \(duration(c.durationMs))" }
    return s
}

/// The machine's limits at a glance: "Claude 2/6" (accounts that can be
/// used), or an agent's own fullest window, "Codex 7d 39%".
func usageGlance(_ usage: [AgentUsage], now: Int64 = nowMs()) -> String {
    usage.compactMap { u -> String? in
        if u.accounts.count > 1 {
            let ok = u.accounts.filter { $0.state == "available" }.count
            return "\(agentLabel(u.agent)) \(ok)/\(u.accounts.count)"
        }
        let live = u.accounts.flatMap(\.windows).filter { $0.resetsAtMs == 0 || $0.resetsAtMs > now }
        guard let q = live.max(by: { $0.usedPercent < $1.usedPercent }) else { return nil }
        return "\(agentLabel(u.agent)) \(windowName(q)) \(Int(q.usedPercent.rounded()))%"
    }
    .joined(separator: " · ")
}
