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
/// segmented 「给 Keeper / 自己开」, a target button defaulting to the last used Keeper
/// (scoped per space), multiline composer, and 「发送」. Switching to 「自己开」 embeds
/// `NewSessionSheet` directly with a shared text binding so typed text survives mode switches.
struct DispatchSheet: View {
    static func lastKeeperKey(for hubId: String?) -> String {
        guard let hubId, !hubId.isEmpty else { return "bonfire.dispatch.lastKeeper" }
        return "bonfire.dispatch.lastKeeper.\(hubId)"
    }

    let hubs: Hubs
    var ask: KeeperAsk = KeeperAsk()
    var initialMode: DispatchMode = .keeper
    let onSentKeeper: (_ hubId: String, _ key: String) -> Void
    let onStartSession: (Starting) -> Void

    @Environment(\.dismiss) private var dismiss
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize
    @State private var mode: DispatchMode
    @State private var pickedId: String
    @State private var text = ""
    @State private var busy = false
    @State private var error: String?
    @State private var targetPickerOpen = false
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
        let savedKey = Self.lastKeeperKey(for: ask.at?.hubId ?? hubs.activeHub?.id)
        let savedId = UserDefaults.standard.string(forKey: savedKey) ?? ""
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

    var body: some View {
        // Compute Keeper targets once per render pass and thread them down.
        let allChoices = Self.choices(hubs)
        let selectedChoice = allChoices.first { $0.id == pickedId } ?? allChoices.first

        NavigationStack {
            VStack(spacing: 0) {
                if hubs.canStart {
                    Picker("新建任务方式", selection: $mode) {
                        ForEach(DispatchMode.allCases, id: \.self) { m in
                            Text(m.label).tag(m)
                        }
                    }
                    .pickerStyle(.segmented)
                    .accessibilityIdentifier("dispatch.mode")
                    .padding(.horizontal, Space.xl)
                    .padding(.top, Space.md)
                    .padding(.bottom, Space.sm)
                }

                Group {
                    if mode == .keeper {
                        keeperPane(choices: allChoices, choice: selectedChoice)
                    } else {
                        manualPane(selectedChoice: selectedChoice)
                    }
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .clipped()
            }
            .background(Color.bg.ignoresSafeArea())
            .navigationTitle("新建任务")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("取消", systemImage: "xmark") { dismiss() }
                        .disabled(busy)
                }
            }
            .sheet(isPresented: $targetPickerOpen) {
                targetPickerSheet(choices: allChoices, selectedId: selectedChoice?.id)
            }
        }
        .presentationDetents([.medium, .large])
        .presentationDragIndicator(.visible)
        .interactiveDismissDisabled(busy)
    }

    /// Hosts `NewSessionSheet` in a bounded scroll container so its bottom bar and
    /// accessibility-sized rows never overflow the parent `VStack` into the navigation
    /// bar at medium detents or large Dynamic Type sizes (design-system 7.3).
    private func manualPane(selectedChoice: KeeperMachineChoice?) -> some View {
        GeometryReader { proxy in
            ScrollView {
                NewSessionSheet(
                    hubs: hubs,
                    seed: manualSeed(from: selectedChoice),
                    embedded: true,
                    sharedPrompt: $text,
                    onStart: onStartSession
                )
                .frame(width: proxy.size.width)
                .fixedSize(horizontal: false, vertical: true)
                .frame(minHeight: proxy.size.height, alignment: .bottom)
            }
            .defaultScrollAnchor(.bottom)
            .scrollDismissesKeyboard(.interactively)
        }
    }

    private func keeperPane(choices: [KeeperMachineChoice], choice: KeeperMachineChoice?) -> some View {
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
                                    .lineLimit(dynamicTypeSize.isAccessibilitySize ? 2 : 1)
                                    .multilineTextAlignment(.leading)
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
                        .accessibilityIdentifier("dispatch.target")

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
                            .accessibilityIdentifier("dispatch.prompt")

                        HStack(spacing: Space.md) {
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
                            .accessibilityIdentifier("dispatch.send")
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
        .scrollDismissesKeyboard(.interactively)
        .onAppear {
            if !choices.contains(where: { $0.id == pickedId }) {
                pickedId = KeeperMachineChoices.pick(choices, ask)?.id ?? choices.first?.id ?? ""
            }
        }
    }

    private func targetPickerSheet(choices: [KeeperMachineChoice], selectedId: String?) -> some View {
        NavigationStack {
            List {
                ForEach(choices) { c in
                    Button {
                        pickedId = c.id
                        UserDefaults.standard.set(c.id, forKey: Self.lastKeeperKey(for: c.hubId))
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
                            if c.id == selectedId {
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
        UserDefaults.standard.set(c.id, forKey: Self.lastKeeperKey(for: c.hubId))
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
