import SwiftUI

/// Sheet to start a new Fire Keeper session (`StartSession` with `role = .fireKeeper`,
/// docs/layout.md §12.7). Lists only online local `runtime` environments, defaults
/// to Claude, and requires a working directory when the env lacks `ledger` capability.
struct HFireKeeperStartSheet: View {
    let hubs: Hubs
    var spaceId: String? = nil
    var onStarted: () -> Void = {}
    var previous: SessionSummary?

    @Environment(\.dismiss) private var dismiss
    @AppStorage("bonfire.fireKeeper.lastPlace") private var lastPlaceId = ""
    @AppStorage("bonfire.fireKeeper.lastCwd") private var lastCwd = ""

    @State private var selectedPlace: FireKeeperPlace?
    @State private var launchers: [Bonfire_V1_Launcher] = []
    @State private var selectedLauncher = ""
    @State private var loadedPlaceId: String?
    @State private var loadingLaunchers = false
    @State private var launchersError: String?
    @State private var cwd = ""
    @State private var starting = false
    @State private var error: String?
    @State private var choice: Bonfire_V1_FireKeeperSwapHandoff = .wait

    private var places: [FireKeeperPlace] {
        hubs.fireKeeperPlaces(in: spaceId ?? hubs.activeHub?.id).filter { previous == nil || $0.hasSwapCap }
    }

    private func samePlace(_ place: FireKeeperPlace) -> Bool {
        previous?.ref.machineID == place.machineId && previous?.ref.envID == place.envId
    }

    private var busy: Bool {
        guard let previous else { return false }
        let current = hubs.hub(spaceId ?? "")?.fleet.sessions[previous.ref.key] ?? previous
        return current.hostStatus == .working || current.pendingInteractions > 0 || !current.queued.isEmpty || current.compacting
    }

    private var needsCwd: Bool {
        guard let place = selectedPlace else { return false }
        return previous == nil && !place.hasLedgerCap
    }

    private var canSubmit: Bool {
        guard let selectedPlace, places.contains(selectedPlace), loadedPlaceId == selectedPlace.id,
              !selectedLauncher.isEmpty, !loadingLaunchers, !starting else { return false }
        if needsCwd {
            return !cwd.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        }
        return true
    }

    var body: some View {
        NavigationStack {
            Form {
                if let error {
                    Section {
                        NoticeLine(kind: .error, text: error)
                            .font(.footnote)
                    }
                }

                Section {
                    if places.isEmpty {
                        Text("需要一台在线且启用了运行时的电脑才能开启 Fire Keeper。")
                            .font(.subheadline)
                            .foregroundStyle(.secondary)
                    } else {
                        Picker("电脑与环境", selection: $selectedPlace) {
                            ForEach(places) { p in
                                Text(p.label).tag(Optional(p))
                            }
                        }
                    }
                } header: {
                    Text("运行位置").textCase(nil)
                } footer: {
                    if previous != nil, let selectedPlace, !samePlace(selectedPlace) {
                        Text("笔记留在原来的电脑或环境。")
                    } else {
                        Text("只显示在线的本机运行时环境。")
                    }
                }

                if selectedPlace != nil {
                    Section {
                        if loadingLaunchers {
                            HStack(spacing: 8) {
                                ProgressView().controlSize(.small)
                                Text("正在读取可用的 agent…").font(.subheadline).foregroundStyle(.secondary)
                            }
                        } else if let launchersError {
                            NoticeLine(kind: .error, text: launchersError, action: NoticeAction(label: "重试") {
                                Task { await loadLaunchers() }
                            })
                            .font(.footnote)
                        } else if launchers.isEmpty {
                            Text("这台电脑上没有配置可用的 agent。")
                                .font(.subheadline)
                                .foregroundStyle(.secondary)
                        } else {
                            Picker("Agent", selection: $selectedLauncher) {
                                ForEach(launchers, id: \.name) { l in
                                    let label = l.description_p.isEmpty ? l.name : l.description_p
                                    Text(label).tag(l.name)
                                }
                            }
                        }
                    } header: {
                        Text("Agent").textCase(nil)
                    }
                }

                if busy {
                    Section("Fire Keeper 正在工作") {
                        Picker("交接方式", selection: $choice) {
                            Text("等这一轮结束").tag(Bonfire_V1_FireKeeperSwapHandoff.wait)
                            Text("中断后交接").tag(Bonfire_V1_FireKeeperSwapHandoff.interrupt)
                            Text("跳过交接并结束旧会话").tag(Bonfire_V1_FireKeeperSwapHandoff.skip)
                        }
                        .pickerStyle(.inline)
                    }
                }

                if needsCwd {
                    Section {
                        TextField("/home/me/fire-keeper", text: $cwd)
                            .font(.mono)
                            .textInputAutocapitalization(.never)
                            .autocorrectionDisabled()
                    } header: {
                        Text("工作目录（必填）").textCase(nil)
                    } footer: {
                        Text("这台电脑的 daemon 尚未启用默认 Fire Keeper 目录，请填写一个已有目录。")
                    }
                }

                Section {
                    Button {
                        submit()
                    } label: {
                        ZStack {
                            Text(previous == nil ? "开启 Fire Keeper" : "换").opacity(starting ? 0 : 1)
                            if starting { ProgressView().controlSize(.small) }
                        }
                        .frame(maxWidth: .infinity)
                    }
                    .buttonStyle(.borderedProminent)
                    .tint(.ember)
                    .disabled(!canSubmit)
                    .listRowInsets(EdgeInsets())
                    .listRowBackground(Color.clear)
                }
            }
            .navigationTitle(previous == nil ? "开一个 Fire Keeper" : "换 agent")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("取消") { dismiss() }.disabled(starting)
                }
            }
            .onAppear {
                if selectedPlace == nil {
                    selectedPlace = places.first(where: { previous == nil ? $0.id == lastPlaceId : samePlace($0) }) ?? places.first
                }
                if cwd.isEmpty && !lastCwd.isEmpty {
                    cwd = lastCwd
                }
            }
            .task(id: selectedPlace?.id) {
                await loadLaunchers()
            }
        }
        .interactiveDismissDisabled(starting)
    }

    private func loadLaunchers() async {
        guard let place = selectedPlace, let hub = hubs.hub(place.hubId) else {
            launchers = []
            selectedLauncher = ""
            return
        }
        loadingLaunchers = true
        launchersError = nil
        defer {
            if selectedPlace == place && !Task.isCancelled { loadingLaunchers = false }
        }
        #if DEBUG
        if hub.demo {
            let demoLaunchers: [Bonfire_V1_Launcher] = [
                .with { $0.name = "claude"; $0.agent = "claude"; $0.description_p = "Claude Code" },
                .with { $0.name = "codex"; $0.agent = "codex"; $0.description_p = "Codex" },
            ]
            if let previous {
                launchers = fireKeeperSwapLaunchers(demoLaunchers, current: previous, samePlace: samePlace(place))
                selectedLauncher = launchers.first?.name ?? ""
            } else {
                launchers = demoLaunchers
                selectedLauncher = defaultFireKeeperLauncher(demoLaunchers)
            }
            loadedPlaceId = place.id
            return
        }
        #endif
        do {
            let reply = try await hub.link.call(.with {
                $0.listLaunchers = .with { $0.machineID = place.machineId; $0.envID = place.envId }
            })
            if case .launcherList(let list) = reply.body {
                guard !Task.isCancelled, selectedPlace == place else { return }
                if let previous {
                    launchers = fireKeeperSwapLaunchers(list.launchers, current: previous, samePlace: samePlace(place))
                    selectedLauncher = launchers.first?.name ?? ""
                } else {
                    launchers = list.launchers
                    selectedLauncher = defaultFireKeeperLauncher(list.launchers)
                }
                loadedPlaceId = place.id
            }
        } catch {
            guard !Task.isCancelled, selectedPlace == place else { return }
            launchers = []
            selectedLauncher = ""
            loadedPlaceId = nil
            launchersError = ledgerErrorText(error, fallback: "读不到这台电脑上的 agent")
        }
    }

    private func submit() {
        guard canSubmit, let place = selectedPlace else { return }
        let trimmedCwd = needsCwd ? cwd.trimmingCharacters(in: .whitespacesAndNewlines) : ""
        if needsCwd && trimmedCwd.isEmpty {
            error = "请填写工作目录"
            return
        }
        starting = true
        error = nil
        Task {
            if let previous {
                let request = Bonfire_V1_SwapFireKeeper.with {
                    $0.previous = previous.ref
                    $0.machineID = place.machineId
                    $0.envID = place.envId
                    $0.launcher = selectedLauncher
                    $0.handoff = busy ? choice : .wait
                }
                error = await hubs.swapFireKeeper(request, in: place.hubId)
                starting = false
                if error == nil { dismiss() }
                return
            }
            let res = await hubs.startFireKeeper(place.hubId, machineId: place.machineId,
                                                 envId: place.envId, launcher: selectedLauncher, cwd: trimmedCwd)
            starting = false
            if res.conflict {
                // Already running or starting elsewhere: close sheet and show the existing Fire Keeper.
                onStarted()
                dismiss()
                return
            }
            if let err = res.error {
                error = err
                return
            }
            lastPlaceId = place.id
            if !trimmedCwd.isEmpty { lastCwd = trimmedCwd }
            onStarted()
            dismiss()
        }
    }
}

/// Picks the default launcher for Fire Keeper: first Claude launcher, else first available.
func defaultFireKeeperLauncher(_ launchers: [Bonfire_V1_Launcher]) -> String {
    if let claude = launchers.first(where: { $0.agent.lowercased() == "claude" || $0.name.lowercased().contains("claude") }) {
        return claude.name
    }
    return launchers.first?.name ?? ""
}

func fireKeeperSwapLaunchers(_ launchers: [Bonfire_V1_Launcher], current: SessionSummary, samePlace: Bool) -> [Bonfire_V1_Launcher] {
    let eligible = launchers.filter { !samePlace || (current.launcher.isEmpty ? $0.agent != current.agent : $0.name != current.launcher) }
    return eligible.filter { $0.agent != current.agent } + eligible.filter { $0.agent == current.agent }
}
