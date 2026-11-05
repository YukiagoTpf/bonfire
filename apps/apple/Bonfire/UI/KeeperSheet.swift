import SwiftUI

/// "跟 Keeper 说" (docs/layout.md §11.2): a project and a line for its
/// keeper. The hub starts one where the project last ran if it has none,
/// then the keeper's conversation opens.
struct KeeperSheet: View {
    let hubs: Hubs
    /// The project to start on; nil: the latest active.
    let project: String?
    let onDone: (_ hubId: String, _ key: String) -> Void

    @Environment(\.dismiss) private var dismiss
    @State private var picked = ""
    @State private var text = ""
    @State private var busy = false
    @State private var error: String?
    @FocusState private var focused: Bool

    /// Projects of hubs that run teams, the latest active first.
    private var projects: [Project] {
        let steering = Set(hubs.hubs.filter(\.canSteer).map(\.id))
        let listed = hubs.listed().filter { steering.contains($0.hubId) && $0.canStart }
        return Projects.group(listed).filter { !$0.name.isEmpty }.sorted { $0.lastActiveMs > $1.lastActiveMs }
    }

    var body: some View {
        let projects = projects
        NavigationStack {
            Form {
                if projects.isEmpty {
                    Section {
                        NoticeLine(kind: .info, text: "还没有能开 Keeper 的项目。先自己开一个会话，项目就有了").font(.subheadline)
                    }
                } else {
                    Section {
                        Picker("项目", selection: $picked) {
                            ForEach(projects) { p in Text(p.name).tag(p.name) }
                        }
                        if let p = projects.first(where: { $0.name == picked }) {
                            Text(whereLine(p)).font(.footnote).foregroundStyle(.secondary)
                        }
                    }
                    Section {
                        TextField("想让 Keeper 做什么", text: $text, axis: .vertical)
                            .lineLimit(3...8)
                            .focused($focused)
                    }
                }
                if let error {
                    Section { NoticeLine(kind: .error, text: error).font(.subheadline) }
                }
            }
            .navigationTitle("跟 Keeper 说")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("取消", systemImage: "xmark") { dismiss() }.disabled(busy)
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button { send(projects) } label: {
                        if busy { ProgressView() } else { Label("发给 Keeper", systemImage: "arrow.up") }
                    }
                    .disabled(busy || picked.isEmpty || text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                }
            }
            .onAppear {
                if picked.isEmpty { picked = projects.first { $0.name == project }?.name ?? projects.first?.name ?? "" }
                focused = true
            }
        }
        .presentationDetents([.medium, .large])
        .interactiveDismissDisabled(busy)
    }

    /// "my-mac · 已有 Keeper" or where a new one would start.
    private func whereLine(_ p: Project) -> String {
        if let k = p.sessions.first(where: { $0.role == .keeper && $0.running }) {
            return "\(k.machine) 上的 Keeper"
        }
        return p.latest.map { "还没有 Keeper，会在 \($0.machine) 上开一个" } ?? ""
    }

    private func send(_ projects: [Project]) {
        guard let p = projects.first(where: { $0.name == picked }) else { return }
        // Its keeper's place if it has one, else where it last ran.
        let at = p.sessions.first { $0.role == .keeper && $0.running } ?? p.latest
        guard let at else { return }
        busy = true
        error = nil
        let words = text.trimmingCharacters(in: .whitespacesAndNewlines)
        Task {
            let r = await hubs.askKeeper(at.hubId, project: p.name, machineId: at.session.ref.machineID,
                                         envId: at.session.ref.envID, cwd: at.session.cwd, text: words)
            busy = false
            switch r {
            case .success(let key): onDone(at.hubId, key)
            case .failure(let f): error = "没发给 Keeper：\(f.text)"
            }
        }
    }
}

/// The hubs' rules for what leaves the home page (docs/layout.md §11.5,
/// AttentionRules). One section a hub that keeps them.
struct HomeRulesView: View {
    let hubs: Hubs

    var body: some View {
        let ruled = hubs.hubs.filter(\.hasBriefs)
        Form {
            if ruled.isEmpty {
                Section {
                    NoticeLine(kind: .info, text: "Firelink 的版本还没有首页规则，升级 Firelink 再来").font(.subheadline)
                }
            }
            ForEach(ruled) { h in HubRules(hubs: hubs, hub: h, named: ruled.count > 1) }
        }
        .navigationTitle("首页规则")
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
