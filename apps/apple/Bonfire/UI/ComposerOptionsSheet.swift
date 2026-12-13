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

    var body: some View {
        NavigationStack {
            List {
                if !ended && caps.send {
                    Section("附件") {
                        attachRow("照片", symbol: BonfireIcon.image.systemName) { pickAttach(.photos) }
                        if CameraPicker.available {
                            attachRow("拍照", symbol: "camera") { pickAttach(.camera) }
                        }
                        attachRow("文件", symbol: BonfireIcon.readFile.systemName) { pickAttach(.files) }
                    }
                    .listRowBackground(Color.surface)
                }

                if let s = session, !chat, !ended {
                    let agentCaps = SessionAgentOptionsCaps.resolve(for: s, in: fleet, envCaps: caps)
                    let showsPicker = agentCaps.liveModelSwitch
                        || !s.model.isEmpty
                        || (agentCaps.liveEffortSwitch && !SessionOptionsRules.availableEfforts(for: s).isEmpty)
                        || (agentCaps.livePermissionSwitch && !agentCaps.permissionModes.isEmpty && !s.permissionMode.isEmpty)

                    if showsPicker {
                        let showsPermPill = SessionOptionsRules.showsStandalonePermissionPill(mode: s.permissionMode, caps: agentCaps)
                        Section("模型、思考强度与权限") {
                            if showsPermPill {
                                HStack(spacing: Space.sm) {
                                    Text(
                                        SessionOptionsRules.modelPillText(
                                            model: s.model,
                                            effort: s.effort,
                                            availableEfforts: SessionOptionsRules.availableEfforts(for: s)
                                        )
                                    )
                                    .font(.dsXsMedium)
                                    .foregroundStyle(Color.textSecondary)
                                    .lineLimit(1)
                                    Spacer(minLength: Space.sm)
                                    SessionPermissionPillButton(session: s, model: model, fleet: fleet, envCaps: caps)
                                        .environment(board)
                                }
                            }
                            SessionOptionsPickerPanel(
                                session: s,
                                model: model,
                                fleet: fleet,
                                envCaps: caps,
                                embedded: true,
                                forceVertical: true
                            )
                            .padding(.vertical, Space.xs)
                        }
                        .listRowBackground(Color.surface)
                    }

                    if ComposerBusyMode.supportsBoth(session: s, fleet: fleet) {
                        Section("发送方式") {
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
                        .listRowBackground(Color.surface)
                    }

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
}
