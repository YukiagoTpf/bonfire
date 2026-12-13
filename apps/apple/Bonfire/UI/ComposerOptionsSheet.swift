import SwiftUI

/// Attachment action picked inside `ComposerOptionsSheet`, executed after the sheet dismisses
/// so system pickers never collide with a presented sheet (docs/ui-guidelines.md 8.3).
enum ComposerAttachAction: Equatable {
    case photos
    case camera
    case files
}

/// Unified 「+」 options sheet for the single-row session composer (docs/design-system.md 6, 7.2):
/// hosts attachments (photos, camera, files) plus model, effort, permission mode, busy-mode,
/// context usage/compaction, and background tasks without cluttering the composer with extra rows.
struct ComposerOptionsSheet: View {
    let session: SessionSummary?
    let usage: AgentUsage?
    let model: SessionModel
    let fleet: Fleet
    let caps: EnvCaps
    let taskStop: TaskStop
    let chat: Bool
    let ended: Bool
    @Binding var busyMode: ComposerBusyMode
    let onAttach: (ComposerAttachAction) -> Void
    let onCompact: () -> Void

    @Environment(\.dismiss) private var dismiss
    @Environment(NoticeBoard.self) private var board
    @State private var changingEffort = false
    @State private var changingPermission = false

    private var canEditOptions: Bool {
        guard let s = session, !chat, !ended else { return false }
        return caps.options && canChangeOptions(s.agent)
    }

    private var working: Bool {
        session?.state == .working
    }

    var body: some View {
        NavigationStack {
            List {
                if !ended && caps.send {
                    Section("附件") {
                        attachRow("照片", symbol: "photo") { pickAttach(.photos) }
                        if CameraPicker.available {
                            attachRow("拍照", symbol: "camera") { pickAttach(.camera) }
                        }
                        attachRow("文件", symbol: "doc") { pickAttach(.files) }
                    }
                    .listRowBackground(Color.surface)
                }

                if let s = session, !chat, !ended {
                    Section("会话设置") {
                        if !s.model.isEmpty {
                            if canEditOptions {
                                NavigationLink {
                                    ModelPanel(session: s, model: model, embedded: true)
                                } label: {
                                    optionRow(title: "模型", symbol: "cpu", value: modelName(s.model))
                                }
                            } else {
                                optionRow(title: "模型", symbol: "cpu", value: modelName(s.model))
                            }
                        }

                        if !s.effort.isEmpty {
                            let levels = effortLevels(s)
                            if canEditOptions && !levels.isEmpty {
                                Picker(selection: Binding(
                                    get: { s.effort },
                                    set: { changeEffort($0) }
                                )) {
                                    ForEach(levels, id: \.self) { level in
                                        Text(level).tag(level)
                                    }
                                } label: {
                                    HStack(spacing: Space.md) {
                                        if changingEffort {
                                            ProgressView().controlSize(.mini).frame(width: 20)
                                        } else {
                                            Image(systemName: effortSymbol(s.effort))
                                                .foregroundStyle(Color.textSecondary)
                                                .frame(width: 20)
                                                .accessibilityHidden(true)
                                        }
                                        Text("思考强度")
                                            .font(.dsBase)
                                            .foregroundStyle(Color.textPrimary)
                                    }
                                }
                                .disabled(working || changingEffort)
                            } else {
                                optionRow(title: "思考强度", symbol: effortSymbol(s.effort), value: s.effort)
                            }
                        }

                        if let p = permission(s.agent, s.permissionMode) {
                            let modes = caps.options ? permissionMenu(s.agent, current: s.permissionMode) : []
                            if !modes.isEmpty {
                                Picker(selection: Binding(
                                    get: { s.permissionMode },
                                    set: { changePermission($0) }
                                )) {
                                    ForEach(modes, id: \.self) { mode in
                                        if let m = permission(s.agent, mode) {
                                            Text(m.name).tag(mode)
                                        }
                                    }
                                } label: {
                                    HStack(spacing: Space.md) {
                                        if changingPermission {
                                            ProgressView().controlSize(.mini).frame(width: 20)
                                        } else {
                                            Image(systemName: p.symbol)
                                                .foregroundStyle(p.loud ? Color.warning : Color.textSecondary)
                                                .frame(width: 20)
                                                .accessibilityHidden(true)
                                        }
                                        Text("权限模式")
                                            .font(.dsBase)
                                            .foregroundStyle(Color.textPrimary)
                                    }
                                }
                                .disabled(working || changingPermission)
                            } else {
                                optionRow(
                                    title: "权限模式",
                                    symbol: p.symbol,
                                    value: p.name,
                                    valueTint: p.loud ? Color.warning : Color.textSecondary
                                )
                            }
                        }

                        if ComposerBusyMode.supportsBoth(session: s, fleet: fleet) {
                            Picker(selection: $busyMode) {
                                ForEach(ComposerBusyMode.allCases) { mode in
                                    Text(mode.title).tag(mode)
                                }
                            } label: {
                                HStack(spacing: Space.md) {
                                    Image(systemName: "clock.arrow.trianglehead.counterclockwise.rotate.90")
                                        .foregroundStyle(Color.textSecondary)
                                        .frame(width: 20)
                                        .accessibilityHidden(true)
                                    Text("忙时发送")
                                        .font(.dsBase)
                                        .foregroundStyle(Color.textPrimary)
                                }
                            }
                        }
                    }
                    .listRowBackground(Color.surface)

                    if s.contextWindow > 0 || !s.background.isEmpty {
                        Section("用量与后台") {
                            if s.contextWindow > 0 {
                                NavigationLink {
                                    UsagePanel(
                                        session: s,
                                        usage: usage,
                                        onCompact: caps.options ? {
                                            dismiss()
                                            onCompact()
                                        } : nil,
                                        embedded: true
                                    )
                                } label: {
                                    HStack(spacing: Space.md) {
                                        Image(systemName: "chart.pie")
                                            .foregroundStyle(Color.textSecondary)
                                            .frame(width: 20)
                                            .accessibilityHidden(true)
                                        Text("上下文与用量")
                                            .font(.dsBase)
                                            .foregroundStyle(Color.textPrimary)
                                        Spacer(minLength: Space.sm)
                                        ContextRingGauge(used: s.contextTokens, window: s.contextWindow)
                                    }
                                }
                            }

                            let runningBg = BackgroundTasks.runningCount(s.background, hostStatus: s.hostStatus)
                            if !s.background.isEmpty && fleet.supportsBackgroundTasks(s) {
                                NavigationLink {
                                    BackgroundPanel(session: s, model: model, taskStop: taskStop, embedded: true)
                                } label: {
                                    optionRow(
                                        title: "后台任务",
                                        symbol: "timer",
                                        value: runningBg > 0 ? "\(runningBg) 个工作中" : "\(s.background.count) 条记录"
                                    )
                                }
                            }
                        }
                        .listRowBackground(Color.surface)
                    }
                }
            }
            .listStyle(.insetGrouped)
            .bonfireTrayBackground()
            .navigationTitle("输入选项")
            .navigationBarTitleDisplayMode(.inline)
        }
        .presentationDetents([.medium, .large])
        .presentationDragIndicator(.visible)
    }

    private func attachRow(_ title: String, symbol: String, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            HStack(spacing: Space.md) {
                Image(systemName: symbol)
                    .foregroundStyle(Color.textSecondary)
                    .frame(width: 20)
                    .accessibilityHidden(true)
                Text(title)
                    .font(.dsBase)
                    .foregroundStyle(Color.textPrimary)
                Spacer(minLength: 0)
            }
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
    }

    private func optionRow(
        title: String,
        symbol: String,
        value: String,
        valueTint: Color = Color.textSecondary
    ) -> some View {
        HStack(spacing: Space.md) {
            Image(systemName: symbol)
                .foregroundStyle(Color.textSecondary)
                .frame(width: 20)
                .accessibilityHidden(true)
            Text(title)
                .font(.dsBase)
                .foregroundStyle(Color.textPrimary)
            Spacer(minLength: Space.sm)
            Text(value)
                .font(.dsSm)
                .foregroundStyle(valueTint)
                .lineLimit(1)
        }
    }

    private func pickAttach(_ action: ComposerAttachAction) {
        dismiss()
        onAttach(action)
    }

    private func changeEffort(_ level: String) {
        guard let s = session, level != s.effort, !changingEffort else { return }
        changingEffort = true
        board.clear()
        Task {
            let err = await model.setOptions(effort: level)
            changingEffort = false
            if let err { board.fail("没换成思考强度：" + err) }
        }
    }

    private func changePermission(_ mode: String) {
        guard let s = session, mode != s.permissionMode, !changingPermission else { return }
        changingPermission = true
        board.clear()
        Task {
            let err = await model.setOptions(permissionMode: mode)
            changingPermission = false
            if let err { board.fail("没换成权限模式：" + err) }
        }
    }
}
