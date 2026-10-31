import SwiftUI

/// Starts a session: machine and environment, launcher (only those set up on
/// that machine), directory, and an optional first message
/// (docs/architecture.md §7.1).
struct NewSessionSheet: View {
    let hubs: Hubs
    let onStarted: OpenSession

    /// An environment a session can start in.
    private struct Place: Hashable {
        let hubId: String
        let machineId: String
        let envId: String
        let label: String
    }

    @Environment(\.dismiss) private var dismiss
    @State private var place: Place?
    @State private var launchers: [Bonfire_V1_Launcher] = []
    @State private var launcher: String?
    @State private var cwd = ""
    @State private var prompt = ""
    @State private var busy = false
    @State private var error: String?

    private var places: [Place] {
        hubs.hubs.filter { $0.status.isOnline && $0.account.role == "owner" }.flatMap { h in
            h.fleet.envs.values.filter { $0.status == .online }
                .sorted { ($0.machineID, $0.envID) < ($1.machineID, $1.envID) }
                .map { e in
                    let m = h.fleet.machines[e.machineID]?.name ?? e.machineID
                    return Place(hubId: h.id, machineId: e.machineID, envId: e.envID,
                                 label: e.envID == "native" ? m : "\(m) · \(e.envID)")
                }
        }
    }

    /// Directories recently used there.
    private var recent: [String] {
        guard let p = place, let h = hubs.hub(p.hubId) else { return [] }
        var seen = Set<String>()
        return h.fleet.sessions.values
            .filter { $0.ref.machineID == p.machineId && $0.ref.envID == p.envId && !$0.cwd.isEmpty }
            .sorted { $0.updatedAtMs > $1.updatedAtMs }
            .map(\.cwd)
            .filter { seen.insert($0).inserted }
            .prefix(8).map { $0 }
    }

    var body: some View {
        NavigationStack {
            Form {
                if places.isEmpty {
                    ContentUnavailableView("没有在线的机器", systemImage: "desktopcomputer.trianglebadge.exclamationmark")
                } else {
                    Picker("机器", selection: $place) {
                        ForEach(places, id: \.self) { Text($0.label).tag(Optional($0)) }
                    }
                    Picker("启动配置", selection: $launcher) {
                        if launchers.isEmpty { Text("正在读取…").tag(String?.none) }
                        ForEach(launchers, id: \.name) { l in
                            Text(l.description_p.isEmpty ? l.name : l.description_p).tag(Optional(l.name))
                        }
                    }
                    Section {
                        TextField("/home/me/project", text: $cwd)
                            .font(.mono)
                            .textInputAutocapitalization(.never)
                            .autocorrectionDisabled()
                        if !recent.isEmpty {
                            ScrollView(.horizontal, showsIndicators: false) {
                                HStack(spacing: 8) {
                                    ForEach(recent, id: \.self) { d in
                                        Button(d.split(separator: "/").last.map(String.init) ?? d) { cwd = d }
                                            .answerStyle(primary: d == cwd)
                                            .controlSize(.small)
                                    }
                                }
                            }
                        }
                    } header: {
                        Text("目录")
                    } footer: {
                        if !recent.isEmpty { Text("最近在这台机器上用过的目录") }
                    }
                    Section("第一句话（可选）") {
                        TextField("要它做什么", text: $prompt, axis: .vertical).lineLimit(2...6)
                    }
                }
                if let error {
                    Section { Label(error, systemImage: "exclamationmark.circle.fill").foregroundStyle(StateTone.needsYou.text) }
                }
                if busy {
                    Section { Label("正在启动，可能要几十秒……", systemImage: "hourglass").symbolEffect(.pulse) }
                }
            }
            .navigationTitle("新建会话")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("取消", role: .cancel) { dismiss() }.disabled(busy)
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button("启动", action: start)
                        .disabled(busy || place == nil || launcher == nil || cwd.trimmingCharacters(in: .whitespaces).isEmpty)
                }
            }
            .task(id: place) { await loadLaunchers() }
            .onAppear { if place == nil { place = places.first } }
            .interactiveDismissDisabled(busy)
        }
        .presentationDetents([.medium, .large])
    }

    private func loadLaunchers() async {
        launchers = []
        launcher = nil
        guard let p = place, let link = hubs.hub(p.hubId)?.link else { return }
        do {
            let r = try await link.call(.with { $0.listLaunchers = .with { $0.machineID = p.machineId; $0.envID = p.envId } })
            if case .launcherList(let l) = r.body {
                launchers = l.launchers
                launcher = l.launchers.first?.name
            }
        } catch {
            self.error = error.localizedDescription
        }
    }

    private func start() {
        guard let p = place, let launcher, let link = hubs.hub(p.hubId)?.link else { return }
        busy = true
        error = nil
        Task {
            do {
                let r = try await link.call(.with {
                    $0.startSession = .with {
                        $0.machineID = p.machineId
                        $0.envID = p.envId
                        $0.cwd = cwd.trimmingCharacters(in: .whitespaces)
                        $0.launcher = launcher
                        $0.prompt = prompt.trimmingCharacters(in: .whitespacesAndNewlines)
                    }
                }, timeout: .seconds(90))
                if case .sessionSummary(let s) = r.body { onStarted(p.hubId, s.ref.key) }
            } catch {
                self.error = error.localizedDescription
            }
            busy = false
        }
    }
}
