import SwiftUI

/// Which pushes this device wants (docs/architecture.md §9.1).
struct NotifySettingsSheet: View {
    @Bindable var settings: PushSettings
    /// Tells the hubs.
    var onChange: () -> Void

    @Environment(\.openURL) private var openURL

    var body: some View {
        NavigationStack {
            Form {
                if settings.denied {
                    Section {
                        Button("在设置里打开 Bonfire 的通知", systemImage: "bell.slash") {
                            if let u = URL(string: UIApplication.openNotificationSettingsURLString) { openURL(u) }
                        }
                    }
                }
                Section {
                    Toggle("agent 等你回答时", isOn: $settings.cards)
                }
                Section {
                    Picker("一轮做完时", selection: $settings.turnDone) {
                        Text("总是通知").tag(Bonfire_V1_TurnDonePush.always)
                        Text("做了 2 分钟以上的才通知").tag(Bonfire_V1_TurnDonePush.long)
                        Text("不通知").tag(Bonfire_V1_TurnDonePush.never)
                    }
                    .pickerStyle(.inline)
                } footer: {
                    Text("看过的不会再通知；App 开着时也不通知。")
                }
                if settings.turnDone != .never {
                    Section {
                        Toggle("电脑前有人时也通知", isOn: $settings.atComputer)
                    } footer: {
                        Text("关着时，那台电脑的键盘、鼠标 2 分钟内动过，就不通知「做完了」。")
                    }
                }
                // The Live Activity (docs/m4.md): its own switch in Settings.
                Section {
                    Toggle("锁屏和灵动岛上的实时活动", isOn: $settings.liveActivity)
                    if settings.activitiesDenied {
                        Button("在设置里打开 Bonfire 的实时活动", systemImage: "gear") {
                            if let u = URL(string: UIApplication.openSettingsURLString) { openURL(u) }
                        }
                    }
                } footer: {
                    Text("有 agent 工作中或等你时显示几个会话和它们在做什么；都停下几分钟后收起。")
                }
            }
            .navigationTitle("通知")
            .navigationBarTitleDisplayMode(.inline)
            .onChange(of: settings.cards) { onChange() }
            .onChange(of: settings.turnDone) { onChange() }
            .onChange(of: settings.atComputer) { onChange() }
        }
        .presentationDetents([.medium, .large])
    }
}

/// Space management shared by the iPhone drawer and iPad sidebar.
struct FirelinkManagementRows: View {
    let hubs: Hubs
    let hub: Hub

    @Environment(\.appActions) private var actions
    @Environment(\.dynamicTypeSize) private var typeSize
    @State private var confirmingRemoval = false

    var body: some View {
        let several = hubs.hubs.count > 1
        Group {
            if hub.account.role == "owner", let update = hub.firelinkUpdate {
                Button { actions.firelinkUpdate(hub.id) } label: {
                    Label {
                        VStack(alignment: .leading, spacing: 2) {
                            Text("Firelink 有新版")
                            Text(update.line(hub: several ? hub.name : nil))
                                .font(.subheadline)
                                .foregroundStyle(.secondary)
                                .lineLimit(typeSize.isAccessibilitySize ? nil : 1)
                                .truncationMode(.middle)
                        }
                    } icon: {
                        Image(systemName: "arrow.down.circle").foregroundStyle(.secondary)
                    }
                }
            }
            if hub.account.role == "owner", !hub.canInvite, hub.status.isOnline, hub.fleet.machines.isEmpty {
                AddMachineHint(hub: hub)
            }
            Button("移除 Firelink", systemImage: "minus.circle", role: .destructive) {
                confirmingRemoval = true
            }
            .confirmationDialog("移除 \(hub.name)？", isPresented: $confirmingRemoval, titleVisibility: .visible) {
                Button("移除 Firelink", role: .destructive) { hubs.remove(hub.id) }
            } message: {
                Text("这台设备不再连它，也不再收它的通知；要再用得重新配对")
            }
        }
    }
}

/// A newer firelink on a hub (docs/protocol.md §3.6). The app only says
/// so: the owner runs the command on the server, which checks the
/// release's signature first.
struct FirelinkUpdateSheet: View {
    let hub: Hub
    /// The app has several hubs: the title says which.
    let several: Bool

    @State private var copied = 0
    @Environment(\.dynamicTypeSize) private var typeSize
    private static let command = "sudo firelink update"

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    if case .online(let w) = hub.status, !w.serverVersion.isEmpty {
                        LabeledContent("当前版本", value: w.serverVersion)
                    }
                    if let u = hub.firelinkUpdate {
                        LabeledContent("新版本", value: u.line())
                    } else {
                        Text("已经是最新版本").foregroundStyle(.secondary)
                    }
                }
                if hub.firelinkUpdate != nil {
                    Section {
                        Text(Self.command)
                            .font(.mono)
                            .textSelection(.enabled)
                            .padding(.vertical, 4)
                            .listRowSeparator(.hidden)
                        Button {
                            UIPasteboard.general.string = Self.command
                            copied += 1
                        } label: {
                            // Shorter in the largest sizes, not wrapped (ui-guidelines 1.7).
                            Label(copied > 0 ? "已复制" : typeSize.isAccessibilitySize ? "复制" : "复制更新命令",
                                  systemImage: copied > 0 ? "checkmark" : "doc.on.doc")
                                .frame(maxWidth: .infinity)
                        }
                        .accessibilityLabel(copied > 0 ? "已复制" : "复制更新命令")
                        .answerStyle(primary: true)
                        .buttonStyle(.borderless)
                        .padding(.bottom, 4)
                    } header: {
                        Text("在服务器上运行")
                    } footer: {
                        Text("核对签名后换上新版并重启 Firelink，App 会自己重连。")
                    }
                }
            }
            .navigationTitle(several ? "\(hub.name) 有新版" : "Firelink 有新版")
            .navigationBarTitleDisplayMode(.inline)
            .sensoryFeedback(.success, trigger: copied)
        }
        .presentationDetents([.medium, .large])
    }
}

/// The app's version and a newer build from a hub, if there is one.
struct UpdateSheet: View {
    let hubs: Hubs
    let updates: Updates

    @State private var installing = false
    @State private var error: String?

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    LabeledContent("当前版本", value: "\(Updates.version)（\(Updates.build)）")
                    if let o = updates.offer {
                        LabeledContent("新版本", value: "\(o.version)（\(o.build)）")
                    }
                }
                if let o = updates.offer {
                    if !o.notes.isEmpty {
                        Section("更新说明") {
                            Text(o.notes).font(.subheadline)
                        }
                    }
                    Section {
                        Button {
                            Task { await install() }
                        } label: {
                            HStack {
                                Text("更新到 \(o.version)")
                                Spacer()
                                if installing { ProgressView() }
                            }
                        }
                        .disabled(installing)
                    } footer: {
                        if let error {
                            Text(error).foregroundStyle(Color.danger)
                        } else {
                            Text("系统会先问一句，装好后 Bonfire 自己重开，配对和设置都在。")
                        }
                    }
                } else {
                    Section {
                        if updates.checking {
                            HStack {
                                Text("正在检查")
                                Spacer()
                                ProgressView()
                            }
                        } else {
                            Text("已经是最新版本").foregroundStyle(.secondary)
                        }
                    }
                }
            }
            .navigationTitle("App 更新")
            .navigationBarTitleDisplayMode(.inline)
            .task { await updates.check(hubs, force: true) }
        }
        .presentationDetents([.medium, .large])
    }

    private func install() async {
        installing = true
        error = nil
        do {
            try await updates.install(hubs)
        } catch {
            self.error = failure("没更新成", error)
        }
        installing = false
    }
}
