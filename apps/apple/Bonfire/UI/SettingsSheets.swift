import SwiftUI

/// Which pushes this device wants (docs/architecture.md §9.1).
struct NotifySettingsSheet: View {
    @Bindable var settings: PushSettings
    /// Tells the hubs.
    var onChange: () -> Void

    @Environment(\.dismiss) private var dismiss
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
                    Text("有 agent 在干活或等你时显示几个会话和它们在做什么；都停下几分钟后收起。")
                }
            }
            .navigationTitle("通知")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .confirmationAction) {
                    Button("完成", systemImage: "checkmark") { dismiss() }
                }
            }
            .onChange(of: settings.cards) { onChange() }
            .onChange(of: settings.turnDone) { onChange() }
            .onChange(of: settings.atComputer) { onChange() }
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
    @Environment(\.dismiss) private var dismiss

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
                                Text("更新")
                                Spacer()
                                if installing { ProgressView() }
                            }
                        }
                        .disabled(installing)
                    } footer: {
                        if let error {
                            Text(error).foregroundStyle(StateTone.needsYou.text)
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
            .toolbar {
                ToolbarItem(placement: .confirmationAction) {
                    Button("完成", systemImage: "checkmark") { dismiss() }
                }
            }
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
            self.error = error.localizedDescription
        }
        installing = false
    }
}
