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
    /// KeeperTarget.id.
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
        _picked = State(initialValue: KeeperTargets.pick(Self.targets(hubs), ask)?.id ?? "")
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

    private var targets: [KeeperTarget] { Self.targets(hubs) }

    /// Layout H keeps the shorter 「派活」 title; spec R5 makes the role word
    /// Keeper in every layout (ui-guidelines 11.10 superseded 2026-12-07).
    private var h: Bool { AppLayout.current == .h }
    private var keeperWord: String { "Keeper" }

    var body: some View {
        let targets = targets
        let target = targets.first { $0.id == picked }
        NavigationStack {
            Form {
                if targets.isEmpty {
                    Section {
                        NoticeLine(kind: .info, text: "还没有能开 \(keeperWord) 的项目。先自己开一个会话，项目就有了").font(.subheadline)
                    }
                } else {
                    Section {
                        Picker("项目", selection: projectBinding(targets)) {
                            ForEach(KeeperTargets.projects(targets), id: \.self) { Text($0).tag($0) }
                        }
                        // Always shown, to see and change where it goes.
                        Picker("电脑", selection: $picked) {
                            ForEach(targets.filter { $0.project == target?.project }) { t in Text(place(t)).tag(t.id) }
                        }
                        if let target {
                            Text(target.whereLine).font(.footnote).foregroundStyle(.secondary)
                        }
                    }
                    Section {
                        TextField(h ? "派活给 \(target.map { HNames.projectKeeper($0.project) } ?? "Keeper")" : "想让 Keeper 做什么", text: $text, axis: .vertical)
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
                    Button { send(target) } label: {
                        if busy { ProgressView() } else { Label("发给 \(h ? target.map { HNames.projectKeeper($0.project) } ?? "Keeper" : "Keeper")", systemImage: "arrow.up") }
                    }
                    .disabled(busy || target == nil || text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                }
            }
            .onAppear {
                // Fleets that came after the sheet was made.
                if !targets.contains(where: { $0.id == picked }) { picked = KeeperTargets.pick(targets, ask)?.id ?? "" }
                focused = true
            }
        }
        .presentationDetents([.medium, .large])
        .interactiveDismissDisabled(busy)
    }

    /// Another project: where the user came from if it is there too, else
    /// its latest.
    private func projectBinding(_ targets: [KeeperTarget]) -> Binding<String> {
        Binding(get: { targets.first { $0.id == picked }?.project ?? "" },
                set: { p in picked = KeeperTargets.pick(targets, KeeperAsk(project: p, at: ask.at))?.id ?? "" })
    }

    private func place(_ t: KeeperTarget) -> String {
        let base = hubs.placeName(hubId: t.hubId, machineId: t.machineId, envId: t.envId, machine: t.machine)
        let dupes = targets.filter { $0.project == t.project && $0.hubId == t.hubId && $0.machineId == t.machineId && $0.envId == t.envId }.count
        if dupes > 1, !t.cwd.isEmpty {
            return "\(base) · \(t.cwd)"
        }
        return base
    }

    private func send(_ t: KeeperTarget?) {
        guard let t else { return }
        busy = true
        error = nil
        let words = text.trimmingCharacters(in: .whitespacesAndNewlines)
        // The directory the user came from, if that is the same project and place.
        let sameProject = ask.projectId.map { !$0.isEmpty && $0 == t.projectId } ?? (ask.project == t.project)
        let from = sameProject ? ask.at.flatMap {
            $0.hubId == t.hubId && $0.machineId == t.machineId && $0.envId == t.envId ? $0.cwd : nil
        } : nil
        let cwd = from.flatMap { $0.isEmpty ? nil : $0 } ?? t.cwd
        Task {
            let r = await hubs.askKeeper(t.hubId, project: t.project, projectId: t.projectId,
                                         machineId: t.machineId, envId: t.envId, cwd: cwd, text: words)
            busy = false
            switch r {
            case .success(let key): onDone(t.hubId, key)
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
