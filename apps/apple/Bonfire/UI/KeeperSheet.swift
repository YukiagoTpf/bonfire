import SwiftUI

/// "跟 Keeper 说" (docs/layout.md §11.2): a project, where to ask it (a
/// hub, a machine, an environment) and a line for its keeper there. The
/// hub starts one there if it has none, then the keeper's conversation
/// opens.
struct KeeperSheet: View {
    let hubs: Hubs
    /// Where the user came from; nothing: the latest active.
    let ask: KeeperAsk
    let onDone: (_ hubId: String, _ key: String) -> Void

    @Environment(\.dismiss) private var dismiss
    /// KeeperMachineChoice.id.
    @State private var picked = ""
    @State private var text = ""
    @State private var busy = false
    @State private var error: String?
    @FocusState private var focused: Bool

    init(hubs: Hubs, ask: KeeperAsk, onDone: @escaping (_ hubId: String, _ key: String) -> Void) {
        self.hubs = hubs
        self.ask = ask
        self.onDone = onDone
        // Picked from the first frame: the pickers never show no choice.
        _picked = State(initialValue: KeeperMachineChoices.pick(Self.choices(hubs), ask)?.id ?? "")
    }

    private static func targets(_ hubs: Hubs) -> [KeeperTarget] {
        let scopeId = AppLayout.current == .h ? hubs.activeHub?.id : nil
        let scoped = scopeId.flatMap { hubs.hub($0).map { [$0] } } ?? hubs.scopedHubs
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

    /// Machine-level choices (spec R2/R3): the KeeperTarget candidates are
    /// projected onto machines, each targeting that machine's runtime env.
    private static func choices(_ hubs: Hubs) -> [KeeperMachineChoice] {
        KeeperMachineChoices.build(from: targets(hubs)) { hubId in
            hubs.hub(hubId)?.fleet ?? Fleet()
        }
    }

    private var choices: [KeeperMachineChoice] { Self.choices(hubs) }

    /// Layout H keeps the shorter 「派活」 title; spec R5 makes the role word
    /// Keeper in every layout (ui-guidelines 11.10 superseded 2026-12-07).
    private var h: Bool { AppLayout.current == .h }
    private var keeperWord: String { "Keeper" }

    var body: some View {
        let choices = choices
        let choice = choices.first { $0.id == picked }
        NavigationStack {
            Form {
                if choices.isEmpty {
                    Section {
                        NoticeLine(kind: .info, text: "还没有能开 \(keeperWord) 的项目。先自己开一个会话，项目就有了").font(.subheadline)
                    }
                } else {
                    Section {
                        Picker("项目", selection: projectBinding(choices)) {
                            ForEach(KeeperMachineChoices.projectNames(choices), id: \.self) { name in
                                Text(name).tag(name)
                            }
                        }
                        // Always shown, to see and change the machine it goes to.
                        Picker("电脑", selection: $picked) {
                            ForEach(choices.filter { $0.project == choice?.project }) { c in
                                // Keep the missing-runtime row selectable to reveal
                                // the R3 notice; the send button stays disabled (review #7).
                                Text(place(c) + (c.runtimeMissing ? "（未启用 runtime）" : ""))
                                    .tag(c.id)
                            }
                        }
                        if let choice {
                            Text(choice.whereLine).font(.footnote).foregroundStyle(.secondary)
                            if choice.runtimeMissing {
                                NoticeLine(kind: .warning, text: MachinePicks.runtimeMissingMessage)
                                    .font(.footnote)
                            }
                        }
                    }
                    Section {
                        TextField(h ? "派活给 \(choice.map { HNames.projectKeeper($0.project) } ?? "Keeper")" : "想让 Keeper 做什么", text: $text, axis: .vertical)
                            .lineLimit(3...8)
                            .focused($focused)
                    }
                }
                if let error {
                    Section { NoticeLine(kind: .error, text: error).font(.subheadline) }
                }
            }
            .navigationTitle(h ? "派活" : "跟 Keeper 说")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("取消", systemImage: "xmark") { dismiss() }.disabled(busy)
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button { send(choice) } label: {
                        if busy { ProgressView() } else { Label("发给 \(h ? choice.map { HNames.projectKeeper($0.project) } ?? "Keeper" : "Keeper")", systemImage: "arrow.up") }
                    }
                    .disabled(busy || choice == nil || choice?.runtimeMissing == true
                             || text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                }
            }
            .onAppear {
                // Fleets that came after the sheet was made.
                if !choices.contains(where: { $0.id == picked }) { picked = KeeperMachineChoices.pick(choices, ask)?.id ?? "" }
                focused = true
            }
        }
        .presentationDetents([.medium, .large])
        .interactiveDismissDisabled(busy)
    }

    /// Another project: where the user came from if it is there too, else
    /// its latest machine.
    private func projectBinding(_ choices: [KeeperMachineChoice]) -> Binding<String> {
        Binding(get: { choices.first { $0.id == picked }?.project ?? "" },
                set: { p in picked = KeeperMachineChoices.pick(choices, KeeperAsk(project: p, at: ask.at))?.id ?? "" })
    }

    /// The machine picker's label: the filesystem scope label (machine name,
    /// or "<machine> · WSL…" for a distro), the hub name when several
    /// Firelinks are paired, and the directory only when same-named projects
    /// share a physical machine.
    private func place(_ c: KeeperMachineChoice) -> String {
        var parts = [c.scopeLabel]
        if hubs.hubs.count > 1, let hubName = hubs.hub(c.hubId)?.name, !hubName.isEmpty {
            parts.append(hubName)
        }
        let sameName = choices.filter { $0.project == c.project }
        let dupMachine = sameName.filter { $0.hubId == c.hubId && $0.machineId == c.machineId }.count > 1
        if dupMachine, !c.cwd.isEmpty {
            parts.append(c.cwd)
        }
        return parts.joined(separator: " · ")
    }

    private func send(_ c: KeeperMachineChoice?) {
        guard let c, !c.runtimeMissing, !c.envId.isEmpty else { return }
        busy = true
        error = nil
        let words = text.trimmingCharacters(in: .whitespacesAndNewlines)
        // The came-from directory is used only for the same project (review #4);
        // native and runtime share the filesystem (R1).
        let cwd = c.preferredCwd(ask: ask)
        Task {
            let r = await hubs.askKeeper(c.hubId, project: c.project, projectId: c.projectId,
                                         machineId: c.machineId, envId: c.envId, cwd: cwd, text: words)
            busy = false
            switch r {
            case .success(let key): onDone(c.hubId, key)
            case .failure(let f): error = (h ? "没发出去：" : "没发给 Keeper：") + f.text
            }
        }
    }
}

extension Hubs {
    /// Where a session runs, as a keeper's place says it (docs/layout.md
    /// §11.2): "my-mac", with its environment when not the machine's own
    /// and its hub when more than one is paired.
    func placeName(_ s: HubSession) -> String {
        placeName(hubId: s.hubId, machineId: s.session.ref.machineID, envId: s.session.ref.envID, machine: s.machine)
    }

    func placeName(hubId: String, machineId: String, envId: String, machine: String) -> String {
        let hub = hub(hubId)
        let env = envId == "native" || envId.isEmpty ? nil
            : hub?.fleet.envs(of: machineId).first { $0.envID == envId }.map(envName)
                ?? (envId.hasPrefix("wsl:") ? "WSL " + envId.dropFirst(4) : envId)
        return [machine, env, hubs.count > 1 ? hub?.name : nil].compactMap { $0 }.filter { !$0.isEmpty }
            .joined(separator: " · ")
    }
}

/// The hubs' rules for what leaves the home page (docs/layout.md §11.5,
/// AttentionRules). One section a hub that keeps them.
struct HomeRulesView: View {
    let hubs: Hubs

    var body: some View {
        let ruled = hubs.scopedHubs.filter(\.hasBriefs)
        Form {
            if ruled.isEmpty {
                Section {
                    NoticeLine(kind: .info, text: "Firelink 的版本还没有\(HNames.rules)，升级 Firelink 再来").font(.subheadline)
                }
            }
            ForEach(ruled) { h in HubRules(hubs: hubs, hub: h, named: ruled.count > 1) }
        }
        .navigationTitle(HNames.rules)
    }
}

private struct HubRules: View {
    let hubs: Hubs
    let hub: Hub
    let named: Bool

    @State private var rules: Bonfire_V1_AttentionRules?
    @State private var failed = false
    @State private var error: String?

    private static let hours: [UInt32] = [0, 6, 12, 24, 48, 72, 168]
    private static let minutes: [UInt32] = [0, 5, 10, 30, 60]

    var body: some View {
        Section {
            if let rules {
                Picker("安静多久自动归档", selection: binding(\.archiveIdleHours)) {
                    ForEach(Self.hours, id: \.self) { Text($0 == 0 ? "不归档" : $0 % 24 == 0 ? "\($0 / 24) 天" : "\($0) 小时").tag($0) }
                }
                Toggle("测试和闲聊结束就归档", isOn: binding(\.archiveTests))
                Picker("Worker 的提问多久没人答就给你", selection: binding(\.escalateAfterMinutes)) {
                    ForEach(Self.minutes, id: \.self) { Text($0 == 0 ? "不转给我" : "\($0) 分钟").tag($0) }
                }
                .disabled(!hub.hasTeams)
            } else if failed {
                NoticeLine(kind: .error, text: "没拿到 \(hub.name) 的规则，下拉或回来再试",
                           action: NoticeAction(label: "重试拿规则") { Task { await load() } })
                    .font(.subheadline)
            } else {
                ProgressView().frame(maxWidth: .infinity, minHeight: 88)
            }
            if let error { NoticeLine(kind: .error, text: error).font(.footnote) }
        } header: {
            if named { Text(hub.name) }
        } footer: {
            Text("规则存在 Firelink 上，所有设备、推送和 Telegram 都按它来。")
        }
        .task { await load() }
    }

    private func load() async {
        failed = false
        rules = await hubs.attentionRules(hub.id)
        failed = rules == nil
    }

    private func binding<T>(_ path: WritableKeyPath<Bonfire_V1_AttentionRules, T>) -> Binding<T> {
        Binding(get: { rules![keyPath: path] }, set: { v in
            guard var r = rules else { return }
            let was = r
            r[keyPath: path] = v
            rules = r
            error = nil
            Task {
                if let e = await hubs.setAttentionRules(hub.id, r) {
                    rules = was
                    error = "没改成：\(e)"
                }
            }
        })
    }
}
