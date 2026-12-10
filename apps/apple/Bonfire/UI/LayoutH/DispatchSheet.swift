import SwiftUI

/// Mode of the unified Dispatch sheet (docs/design-system.md 7.3).
enum DispatchMode: String, CaseIterable, Hashable {
    case keeper
    case manual

    var label: String {
        switch self {
        case .keeper: "给 Keeper"
        case .manual: "自己开"
        }
    }
}

/// Unified Dispatch sheet (docs/design-system.md 7.3):
/// segmented 「给 Keeper / 自己开」, a target button defaulting to the last used Keeper,
/// multiline composer, and 「发送」. Switching to 「自己开」 embeds `NewSessionSheet`
/// directly so role, agent, worktree, and attachment logic are reused without duplication.
struct DispatchSheet: View {
    private static let lastKeeperKey = "bonfire.dispatch.lastKeeper"

    let hubs: Hubs
    var ask: KeeperAsk = KeeperAsk()
    var initialMode: DispatchMode = .keeper
    let onSentKeeper: (_ hubId: String, _ key: String) -> Void
    let onStartSession: (Starting) -> Void

    @Environment(\.dismiss) private var dismiss
    @State private var mode: DispatchMode
    @State private var pickedId: String
    @State private var text = ""
    @State private var busy = false
    @State private var error: String?
    @State private var targetPickerOpen = false
    @State private var attachHint = false
    @FocusState private var focused: Bool

    init(
        hubs: Hubs,
        ask: KeeperAsk = KeeperAsk(),
        initialMode: DispatchMode = .keeper,
        onSentKeeper: @escaping (_ hubId: String, _ key: String) -> Void,
        onStartSession: @escaping (Starting) -> Void
    ) {
        self.hubs = hubs
        self.ask = ask
        self.initialMode = initialMode
        self.onSentKeeper = onSentKeeper
        self.onStartSession = onStartSession
        let all = Self.choices(hubs)
        let savedId = UserDefaults.standard.string(forKey: Self.lastKeeperKey) ?? ""
        let initial: String = {
            if ask.project != nil || ask.at != nil, let matched = KeeperMachineChoices.pick(all, ask) {
                return matched.id
            }
            if !savedId.isEmpty, all.contains(where: { $0.id == savedId }) {
                return savedId
            }
            return KeeperMachineChoices.pick(all, ask)?.id ?? ""
        }()
        _pickedId = State(initialValue: initial)
        _mode = State(initialValue: all.isEmpty && hubs.canStart ? .manual : initialMode)
    }

    private static func targets(_ hubs: Hubs) -> [KeeperTarget] {
        let scopeId = hubs.activeHub?.id
        let scoped = hubs.scopedHubs
        return KeeperTargets.build(
            hubs.listed(hubId: scopeId),
            projects: hubs.projects(hubId: scopeId),
            steering: Set(scoped.filter(\.canSteer).map(\.id)),
            ledger: Set(scoped.filter { $0.hasLedger || !$0.fleet.projects.isEmpty }.map(\.id)),
            canStartEnv: { hubId, machineId, envId in
                guard let env = hubs.hub(hubId)?.fleet.envs["\(machineId)/\(envId)"] else { return true }
                return EnvCaps(env).start
            }
        )
    }

    private static func choices(_ hubs: Hubs) -> [KeeperMachineChoice] {
        KeeperMachineChoices.build(from: targets(hubs)) { hubId in
            hubs.hub(hubId)?.fleet ?? Fleet()
        }
    }

    private var choices: [KeeperMachineChoice] { Self.choices(hubs) }
    private var selectedChoice: KeeperMachineChoice? { choices.first { $0.id == pickedId } ?? choices.first }

    var body: some View {
        NavigationStack {
            VStack(spacing: 0) {
                if hubs.canStart {
                    Picker("派活方式", selection: $mode) {
                        ForEach(DispatchMode.allCases, id: \.self) { m in
                            Text(m.label).tag(m)
                        }
                    }
                    .pickerStyle(.segmented)
                    .padding(.horizontal, Space.xl)
                    .padding(.top, Space.md)
                    .padding(.bottom, Space.sm)
                }

                if mode == .keeper {
                    keeperPane
                } else {
                    NewSessionSheet(
                        hubs: hubs,
                        seed: manualSeed(from: selectedChoice),
                        embedded: true,
                        onStart: onStartSession
                    )
                }
            }
            .background(Color.bg.ignoresSafeArea())
            .navigationTitle("派活")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("取消", systemImage: "xmark") { dismiss() }
                        .disabled(busy)
                }
            }
            .sheet(isPresented: $targetPickerOpen) {
                targetPickerSheet
            }
        }
        .presentationDetents([.medium, .large])
        .presentationDragIndicator(.visible)
        .interactiveDismissDisabled(busy)
    }

    private var keeperPane: some View {
        let choice = selectedChoice
        let recipient = choice.map { HNames.projectKeeper($0.project) } ?? "Keeper"
        let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
        let canSend = !busy && choice != nil && choice?.runtimeMissing == false && !trimmed.isEmpty

        return ScrollView {
            VStack(alignment: .leading, spacing: Space.lg) {
                if choices.isEmpty {
                    NoticeLine(kind: .info, text: "还没有能开 Keeper 的项目。切到「自己开」先开一个会话，项目就有了")
                        .font(.dsBase)
                        .padding(Space.lg)
                        .bonfireCard()
                } else if let choice {
                    VStack(alignment: .leading, spacing: Space.sm) {
                        Button {
                            focused = false
                            targetPickerOpen = true
                        } label: {
                            HStack(spacing: Space.md) {
                                ProjectAvatar(name: choice.project, size: 22)
                                Text("\(choice.project) · \(choice.scopeLabel)")
                                    .font(.dsBaseMedium)
                                    .foregroundStyle(Color.textPrimary)
                                    .lineLimit(1)
                                Image(systemName: "chevron.down")
                                    .font(.dsXsMedium)
                                    .foregroundStyle(Color.textTertiary)
                            }
                            .padding(.horizontal, Space.lg)
                            .padding(.vertical, Space.md)
                            .bonfireCard(cornerRadius: Radius.control)
                        }
                        .buttonStyle(.plain)
                        .accessibilityLabel("选择目标：\(choice.project)，\(choice.scopeLabel)")

                        Text(choice.whereLine)
                            .font(.dsXs)
                            .foregroundStyle(Color.textSecondary)

                        if choice.runtimeMissing {
                            NoticeLine(kind: .warning, text: MachinePicks.runtimeMissingMessage)
                                .font(.dsSm)
                        }
                    }

                    VStack(alignment: .leading, spacing: Space.md) {
                        TextField("交代目标或要查的问题…", text: $text, axis: .vertical)
                            .font(.dsMd)
                            .lineLimit(4...10)
                            .focused($focused)
                            .padding(Space.lg)
                            .bonfireSunken(cornerRadius: Radius.card)

                        HStack(spacing: Space.md) {
                            if hubs.canStart {
                                Button {
                                    attachHint = false
                                    Motion.animate(Motion.snappy) { mode = .manual }
                                } label: {
                                    Image(systemName: "paperclip")
                                        .font(.dsMd)
                                        .foregroundStyle(Color.textSecondary)
                                        .frame(width: 44, height: 44)
                                        .contentShape(.rect)
                                }
                                .buttonStyle(.plain)
                                .accessibilityLabel("添加附件（切换到自己开）")
                            }
                            Spacer(minLength: 0)
                            Button {
                                send(choice)
                            } label: {
                                HStack(spacing: Space.sm) {
                                    if busy {
                                        ProgressView().controlSize(.small)
                                    }
                                    Text("发送").lineLimit(1)
                                }
                                .font(.dsBaseMedium)
                                .foregroundStyle(canSend ? Color.onInk : Color.textSecondary)
                                .padding(.horizontal, Space.sm)
                            }
                            .buttonStyle(.borderedProminent)
                            .buttonBorderShape(.capsule)
                            .tint(.ink)
                            .disabled(!canSend)
                            .accessibilityLabel("发给 \(recipient)")
                        }
                    }
                }

                if let error {
                    NoticeLine(kind: .error, text: error, action: NoticeAction(label: "关掉提示", symbol: "xmark") { self.error = nil })
                        .font(.dsSm)
                }
            }
            .padding(Space.xl)
        }
        .onAppear {
            if !choices.contains(where: { $0.id == pickedId }) {
                pickedId = KeeperMachineChoices.pick(choices, ask)?.id ?? choices.first?.id ?? ""
            }
        }
    }

    private var targetPickerSheet: some View {
        NavigationStack {
            List {
                ForEach(choices) { c in
                    Button {
                        pickedId = c.id
                        UserDefaults.standard.set(c.id, forKey: Self.lastKeeperKey)
                        targetPickerOpen = false
                    } label: {
                        BonfireRow(
                            leadingSlot: .avatarCompact,
                            density: .compact,
                            title: c.project,
                            titleColor: c.runtimeMissing ? .textTertiary : .textPrimary
                        ) {
                            ProjectAvatar(name: c.project, size: RowLeadingSlot.avatarCompact.width)
                        } subtitle: {
                            Text(c.scopeLabel + (c.runtimeMissing ? " · 未启用 runtime" : ""))
                        } trailing: {
                            if c.id == selectedChoice?.id {
                                Image(systemName: "checkmark")
                                    .font(.dsSmMedium)
                                    .foregroundStyle(Color.ink)
                            }
                        }
                    }
                    .buttonStyle(.plain)
                    .listRowBackground(Color.surface)
                }
            }
            .listStyle(.insetGrouped)
            .bonfireTrayBackground()
            .navigationTitle("选择 Keeper")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("关闭", systemImage: "xmark") { targetPickerOpen = false }
                }
            }
        }
        .presentationDetents([.medium, .large])
    }

    private func manualSeed(from choice: KeeperMachineChoice?) -> NewSessionSeed {
        var seed = NewSessionSeed(hubId: hubs.activeHub?.id ?? "")
        if let choice {
            seed.hubId = choice.hubId
            seed.machineId = choice.machineId
            seed.envId = choice.envId
            seed.cwd = choice.preferredCwd(ask: ask)
            seed.projectId = choice.projectId
            seed.projectName = choice.project
        }
        return seed
    }

    private func send(_ c: KeeperMachineChoice) {
        guard !c.runtimeMissing, !c.envId.isEmpty else { return }
        busy = true
        error = nil
        let words = text.trimmingCharacters(in: .whitespacesAndNewlines)
        let cwd = c.preferredCwd(ask: ask)
        UserDefaults.standard.set(c.id, forKey: Self.lastKeeperKey)
        Task {
            let result = await hubs.askKeeper(
                c.hubId,
                project: c.project,
                projectId: c.projectId,
                machineId: c.machineId,
                envId: c.envId,
                cwd: cwd,
                text: words
            )
            busy = false
            switch result {
            case .success(let key):
                onSentKeeper(c.hubId, key)
            case .failure(let f):
                error = "没发出去：" + f.text
            }
        }
    }
}
