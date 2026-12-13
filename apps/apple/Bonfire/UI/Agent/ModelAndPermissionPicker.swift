import SwiftUI

// Three-column continuous model / effort / permission picker aligned with
// apps/web/src/screens/session/ModelPill.tsx and docs/design-system.md §6.
// - Regular width (iPad / desktop): 3 columns side by side with vertical dividers.
// - Compact width (iPhone): 3 sections stacked vertically with horizontal dividers.
// - Continuous selection: picking a live model, effort, or permission never closes the picker.
// - While working: model and effort are disabled with a single full-width bottom note
//   「这一轮做完再换」; permission stays interactive.

enum OptionsModelLoadState: Equatable {
    case loading
    case ready([Bonfire_V1_ModelOption])
    case error(String)
}

/// Pure presentation of the 3-column (or vertically stacked) model / effort / permission picker.
struct ThreeColumnOptionsPicker: View {
    let horizontal: Bool
    let canSwitchModel: Bool
    let currentModel: String
    let modelsState: OptionsModelLoadState
    var includeDefaultModelRow: Bool = false
    let showsEffortColumn: Bool
    let efforts: [String]
    let selectedEffort: String
    var includeDefaultEffortRow: Bool = false
    let showsPermissionColumn: Bool
    let permissionModes: [String]
    let selectedPermission: String
    let agentKind: String
    var includeDefaultPermissionRow: Bool = false
    var working: Bool = false
    var pendingModel: String? = nil
    var pendingEffort: String? = nil
    var pendingPermission: String? = nil
    var errorBanner: String? = nil
    var onRetryModels: (() -> Void)? = nil
    let onPickModel: (String) -> Void
    var onRelaunchModel: ((Bonfire_V1_ModelOption) -> Void)? = nil
    let onPickEffort: (String) -> Void
    let onPickPermission: (String) -> Void

    @Environment(\.displayScale) private var displayScale

    private var showBusyNote: Bool {
        SessionOptionsRules.showsBusyNote(
            working: working,
            canSwitchModel: canSwitchModel,
            showsEffortColumn: showsEffortColumn
        )
    }

    var body: some View {
        let hairline = 1 / max(displayScale, 1)
        VStack(alignment: .leading, spacing: Space.md) {
            if let errorBanner, !errorBanner.isEmpty {
                NoticeLine(kind: .error, text: errorBanner)
                    .font(.dsXs)
                    .padding(.horizontal, Space.sm)
            }

            if horizontal {
                HStack(alignment: .top, spacing: Space.lg) {
                    modelColumn
                        .frame(minWidth: 176, alignment: .leading)

                    if showsEffortColumn {
                        Rectangle()
                            .fill(Color.line)
                            .frame(width: hairline)
                        effortColumn
                            .frame(minWidth: 112, alignment: .leading)
                    }

                    if showsPermissionColumn {
                        Rectangle()
                            .fill(Color.line)
                            .frame(width: hairline)
                        permissionColumn
                            .frame(minWidth: 148, alignment: .leading)
                    }
                }
            } else {
                VStack(alignment: .leading, spacing: Space.lg) {
                    modelColumn

                    if showsEffortColumn {
                        Rectangle()
                            .fill(Color.line)
                            .frame(height: hairline)
                        effortColumn
                    }

                    if showsPermissionColumn {
                        Rectangle()
                            .fill(Color.line)
                            .frame(height: hairline)
                        permissionColumn
                    }
                }
            }

            if showBusyNote {
                Rectangle()
                    .fill(Color.line)
                    .frame(height: hairline)
                Text(SessionOptionsRules.busyWaitNote)
                    .font(.dsXs)
                    .foregroundStyle(Color.textTertiary)
                    .padding(.horizontal, Space.md)
                    .accessibilityIdentifier("options.busyNote")
            }
        }
    }

    // MARK: - Model Column

    private var modelColumn: some View {
        VStack(alignment: .leading, spacing: Space.xs) {
            columnHeader("模型")

            if !canSwitchModel {
                Text(currentModel.isEmpty ? "默认" : modelName(currentModel))
                    .font(.dsSm)
                    .foregroundStyle(Color.textSecondary)
                    .padding(.horizontal, Space.md)
                    .padding(.vertical, Space.xs)
            } else {
                switch modelsState {
                case .loading:
                    // Calm loading text instead of a continuous spinner (design-system 2.3).
                    Text("正在读模型列表…")
                        .font(.dsXs)
                        .foregroundStyle(Color.textSecondary)
                        .padding(.horizontal, Space.md)
                        .padding(.vertical, Space.md)
                case .error(let msg):
                    NoticeLine(
                        kind: .error,
                        text: msg,
                        action: onRetryModels.map { retry in
                            NoticeAction(label: "重试读模型列表", symbol: BonfireIcon.retry.systemName, run: retry)
                        }
                    )
                    .font(.dsXs)
                    .padding(.horizontal, Space.xs)
                case .ready(let list):
                    if list.isEmpty && !includeDefaultModelRow {
                        Text("没有可换的模型")
                            .font(.dsXs)
                            .foregroundStyle(Color.textSecondary)
                            .padding(.horizontal, Space.md)
                            .padding(.vertical, Space.md)
                    } else {
                        let live = list.filter { !$0.relaunch }
                        let more = list.filter(\.relaunch)
                        let currentLive = live.first { $0.current || isCurrentModel($0.label, currentModel) }?.label ?? currentModel

                        VStack(alignment: .leading, spacing: Space.xxs) {
                            if includeDefaultModelRow {
                                optionButton(
                                    title: "默认",
                                    subtitle: "电脑上的设置",
                                    selected: currentModel.isEmpty,
                                    disabled: working,
                                    busy: false,
                                    warning: false
                                ) {
                                    onPickModel("")
                                }
                            }
                            ForEach(live, id: \.label) { m in
                                let selected = !currentModel.isEmpty
                                    ? (m.label == currentLive || isCurrentModel(m.label, currentModel))
                                    : (m.current && !includeDefaultModelRow)
                                optionButton(
                                    title: modelName(m.label),
                                    subtitle: m.description_p,
                                    selected: selected,
                                    disabled: working || pendingModel != nil,
                                    busy: pendingModel == m.label,
                                    warning: false
                                ) {
                                    onPickModel(m.label)
                                }
                            }
                        }

                        if !more.isEmpty, let onRelaunchModel {
                            Rectangle()
                                .fill(Color.line)
                                .frame(height: 1 / max(displayScale, 1))
                                .padding(.vertical, Space.xs)
                            Text("重开会话才能用")
                                .font(.dsXsMedium)
                                .foregroundStyle(Color.textTertiary)
                                .padding(.horizontal, Space.md)
                                .padding(.bottom, Space.xxs)
                            VStack(alignment: .leading, spacing: Space.xxs) {
                                ForEach(more, id: \.label) { m in
                                    optionButton(
                                        title: modelName(m.label),
                                        subtitle: m.description_p,
                                        selected: false,
                                        disabled: working || pendingModel != nil,
                                        busy: pendingModel == m.label,
                                        warning: false
                                    ) {
                                        onRelaunchModel(m)
                                    }
                                }
                            }
                        }
                    }
                }
            }
        }
    }

    // MARK: - Effort Column

    private var effortColumn: some View {
        VStack(alignment: .leading, spacing: Space.xs) {
            columnHeader("思考强度")
            VStack(alignment: .leading, spacing: Space.xxs) {
                if includeDefaultEffortRow {
                    optionButton(
                        title: "默认",
                        subtitle: "电脑上的设置",
                        selected: selectedEffort.isEmpty,
                        disabled: working || pendingEffort != nil,
                        busy: false,
                        warning: false
                    ) {
                        onPickEffort("")
                    }
                }
                ForEach(efforts, id: \.self) { level in
                    optionButton(
                        title: level,
                        subtitle: "",
                        selected: level == selectedEffort,
                        disabled: working || pendingEffort != nil,
                        busy: pendingEffort == level,
                        warning: false
                    ) {
                        onPickEffort(level)
                    }
                }
            }
        }
    }

    // MARK: - Permission Column

    private var permissionColumn: some View {
        VStack(alignment: .leading, spacing: Space.xs) {
            columnHeader("权限模式")
            VStack(alignment: .leading, spacing: Space.xxs) {
                if includeDefaultPermissionRow {
                    optionButton(
                        title: "默认",
                        subtitle: "电脑上的设置",
                        selected: selectedPermission.isEmpty,
                        disabled: pendingPermission != nil,
                        busy: false,
                        warning: false
                    ) {
                        onPickPermission("")
                    }
                }
                ForEach(permissionModes, id: \.self) { mode in
                    let label = permission(agentKind, mode)?.name ?? SessionOptionsRules.permissionModeName(mode)
                    let warn = SessionOptionsRules.isDangerousPermission(mode)
                    optionButton(
                        title: label,
                        subtitle: "",
                        selected: mode == selectedPermission,
                        disabled: pendingPermission != nil,
                        busy: pendingPermission == mode,
                        warning: warn
                    ) {
                        onPickPermission(mode)
                    }
                }
            }
        }
    }

    // MARK: - Helpers

    private func columnHeader(_ title: String) -> some View {
        Text(title)
            .font(.sectionLabel)
            .foregroundStyle(Color.textSecondary)
            .padding(.horizontal, Space.md)
            .padding(.bottom, Space.xxs)
    }

    private func optionButton(
        title: String,
        subtitle: String,
        selected: Bool,
        disabled: Bool,
        busy: Bool,
        warning: Bool,
        action: @escaping () -> Void
    ) -> some View {
        let fg: Color = if disabled {
            Color.textDisabled
        } else if warning {
            Color.warning
        } else {
            Color.textPrimary
        }

        return Button(action: action) {
            HStack(spacing: Space.md) {
                VStack(alignment: .leading, spacing: Space.xxs) {
                    Text(title)
                        .font(selected ? .dsSmMedium : .dsSm)
                        .foregroundStyle(fg)
                        .lineLimit(1)
                    if !subtitle.isEmpty {
                        Text(subtitle)
                            .font(.dsXs)
                            .foregroundStyle(disabled ? Color.textDisabled : Color.textTertiary)
                            .lineLimit(2)
                    }
                }
                Spacer(minLength: Space.sm)
                if busy {
                    ProgressView().controlSize(.mini)
                } else if selected {
                    Image(systemName: BonfireIcon.done.systemName)
                        .font(.dsXsMedium)
                        .foregroundStyle(disabled ? Color.textDisabled : Color.textPrimary)
                        .accessibilityHidden(true)
                }
            }
            .padding(.horizontal, Space.md)
            .padding(.vertical, Space.sm)
            .frame(minHeight: 36, alignment: .leading)
            .background(
                selected ? Color.sunken : Color.clear,
                in: RoundedRectangle(cornerRadius: Radius.control, style: .continuous)
            )
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .disabled(disabled)
        .accessibilityAddTraits(selected ? .isSelected : [])
    }
}

/// Live-session stateful container for the 3-column model / effort / permission picker.
/// Loads models lazily on appear (never on session mount), supports continuous multi-column
/// selection without dismissing, and confirms before relaunching into a gateway model.
struct SessionOptionsPickerPanel: View {
    let session: SessionSummary
    let model: SessionModel
    let fleet: Fleet
    let envCaps: EnvCaps
    var embedded: Bool = false
    var forceVertical: Bool = false
    var preferHorizontal: Bool = false

    @Environment(\.dismiss) private var dismiss
    @Environment(\.horizontalSizeClass) private var sizeClass

    @State private var modelsState: OptionsModelLoadState = .loading
    @State private var selectedModel: String = ""
    @State private var selectedEffort: String = ""
    @State private var selectedPermission: String = ""
    @State private var pendingModel: String? = nil
    @State private var pendingEffort: String? = nil
    @State private var pendingPermission: String? = nil
    @State private var errorBanner: String? = nil
    @State private var relaunching: Bonfire_V1_ModelOption? = nil
    @State private var doneCount = 0

    private var agentCaps: SessionAgentOptionsCaps {
        SessionAgentOptionsCaps.resolve(for: session, in: fleet, envCaps: envCaps)
    }

    private var working: Bool {
        session.state == .working
    }

    private var efforts: [String] {
        SessionOptionsRules.availableEfforts(for: session)
    }

    private var showsEffortColumn: Bool {
        agentCaps.liveEffortSwitch && !efforts.isEmpty
    }

    private var permissionModes: [String] {
        SessionOptionsRules.effectivePermissionModes(for: session, caps: agentCaps)
    }

    private var showsPermissionColumn: Bool {
        agentCaps.livePermissionSwitch && !permissionModes.isEmpty && !session.permissionMode.isEmpty
    }

    private var isHorizontal: Bool {
        !forceVertical && (preferHorizontal || sizeClass == .regular)
    }

    private var visibleColumnCount: Int {
        1 + (showsEffortColumn ? 1 : 0) + (showsPermissionColumn ? 1 : 0)
    }

    var body: some View {
        let picker = ThreeColumnOptionsPicker(
            horizontal: isHorizontal,
            canSwitchModel: agentCaps.liveModelSwitch,
            currentModel: selectedModel.isEmpty ? session.model : selectedModel,
            modelsState: modelsState,
            showsEffortColumn: showsEffortColumn,
            efforts: efforts,
            selectedEffort: selectedEffort.isEmpty ? session.effort : selectedEffort,
            showsPermissionColumn: showsPermissionColumn,
            permissionModes: permissionModes,
            selectedPermission: selectedPermission.isEmpty ? session.permissionMode : selectedPermission,
            agentKind: session.agent,
            working: working,
            pendingModel: pendingModel,
            pendingEffort: pendingEffort,
            pendingPermission: pendingPermission,
            errorBanner: errorBanner,
            onRetryModels: { Task { await loadModels() } },
            onPickModel: { pickModel($0) },
            onRelaunchModel: { relaunching = $0 },
            onPickEffort: { pickEffort($0) },
            onPickPermission: { pickPermission($0) }
        )
        .sensoryFeedback(.success, trigger: doneCount)
        .onAppear {
            syncFromSession()
        }
        .onChange(of: session.model) { _, next in
            if pendingModel == nil { selectedModel = next }
        }
        .onChange(of: session.effort) { _, next in
            if pendingEffort == nil { selectedEffort = next }
        }
        .onChange(of: session.permissionMode) { _, next in
            if pendingPermission == nil { selectedPermission = next }
        }
        .task {
            await loadModels()
        }
        .confirmationDialog(
            "重开会话换成 \(relaunching.map { modelName($0.label) } ?? "")？",
            isPresented: Binding(get: { relaunching != nil }, set: { if !$0 { relaunching = nil } }),
            titleVisibility: .visible,
            presenting: relaunching
        ) { m in
            Button("重开") { relaunch(m.label) }
            Button("取消", role: .cancel) {}
        } message: { _ in
            Text("agent 先退出，再带着这个模型接着这段对话。")
        }

        if embedded {
            picker
        } else {
            let horizontalMinWidth: CGFloat = switch visibleColumnCount {
            case 3: 480
            case 2: 340
            default: 220
            }
            let horizontalIdealWidth: CGFloat = switch visibleColumnCount {
            case 3: 540
            case 2: 380
            default: 260
            }
            ScrollView {
                picker
                    .padding(Space.lg)
            }
            .scrollBounceBehavior(.basedOnSize)
            .background(Color.surface)
            .frame(
                minWidth: isHorizontal ? horizontalMinWidth : 280,
                idealWidth: isHorizontal ? horizontalIdealWidth : 340,
                maxWidth: 640,
                minHeight: isHorizontal ? 220 : 280,
                maxHeight: 520
            )
        }
    }

    private func syncFromSession() {
        selectedModel = session.model
        selectedEffort = session.effort
        selectedPermission = session.permissionMode
    }

    private func loadModels() async {
        guard agentCaps.liveModelSwitch else {
            modelsState = .ready([])
            return
        }
        modelsState = .loading
        let (list, err) = await model.listModels()
        if let err {
            modelsState = .error("没读到模型列表：\(err)")
        } else {
            modelsState = .ready(list)
        }
    }

    private func pickModel(_ label: String) {
        guard !working, pendingModel == nil else { return }
        pendingModel = label
        errorBanner = nil
        let previous = selectedModel
        selectedModel = label
        Task {
            let err = await model.setOptions(model: label)
            pendingModel = nil
            if let err {
                selectedModel = previous
                errorBanner = "没换成模型：\(err)"
            } else {
                doneCount += 1
            }
        }
    }

    private func relaunch(_ label: String) {
        guard !working, pendingModel == nil else { return }
        pendingModel = label
        errorBanner = nil
        Task {
            let err = await model.relaunch(session, model: label)
            pendingModel = nil
            if let err {
                errorBanner = "没重开成：\(err)"
            } else {
                doneCount += 1
                dismiss()
            }
        }
    }

    private func pickEffort(_ level: String) {
        guard !working, pendingEffort == nil else { return }
        let current = selectedEffort.isEmpty ? session.effort : selectedEffort
        guard level != current else { return }
        pendingEffort = level
        errorBanner = nil
        selectedEffort = level
        Task {
            let err = await model.setOptions(effort: level)
            pendingEffort = nil
            if let err {
                selectedEffort = current
                errorBanner = "没换成思考强度：\(err)"
            } else {
                doneCount += 1
            }
        }
    }

    private func pickPermission(_ mode: String) {
        guard pendingPermission == nil else { return }
        let current = selectedPermission.isEmpty ? session.permissionMode : selectedPermission
        guard mode != current else { return }
        pendingPermission = mode
        errorBanner = nil
        selectedPermission = mode
        Task {
            let err = await model.setOptions(permissionMode: mode)
            pendingPermission = nil
            if let err {
                selectedPermission = current
                errorBanner = "没换成权限模式：\(err)"
            } else {
                doneCount += 1
            }
        }
    }
}

/// Compact 「模型 · 强度」 trigger pill opening the continuous 3-column picker
/// (docs/design-system.md 6, apps/web/src/screens/session/ModelPill.tsx).
struct SessionModelPillButton: View {
    let session: SessionSummary
    let model: SessionModel
    let fleet: Fleet
    let envCaps: EnvCaps
    var autoOpenOnAppear: Bool = false

    @Environment(\.displayScale) private var displayScale
    @Environment(\.horizontalSizeClass) private var outerSizeClass
    @State private var open = false

    private var agentCaps: SessionAgentOptionsCaps {
        SessionAgentOptionsCaps.resolve(for: session, in: fleet, envCaps: envCaps)
    }

    private var efforts: [String] {
        SessionOptionsRules.availableEfforts(for: session)
    }

    private var showsEffortColumn: Bool {
        agentCaps.liveEffortSwitch && !efforts.isEmpty
    }

    private var showsPermissionColumn: Bool {
        agentCaps.livePermissionSwitch && !agentCaps.permissionModes.isEmpty && !session.permissionMode.isEmpty
    }

    private var shouldShow: Bool {
        agentCaps.liveModelSwitch || !session.model.isEmpty || showsEffortColumn || showsPermissionColumn
    }

    private var disabled: Bool {
        SessionOptionsRules.triggerDisabled(
            working: session.state == .working,
            showsEffortColumn: showsEffortColumn,
            showsPermissionColumn: showsPermissionColumn
        )
    }

    private var text: String {
        SessionOptionsRules.modelPillText(
            model: session.model,
            effort: session.effort,
            availableEfforts: efforts
        )
    }

    var body: some View {
        if shouldShow {
            let hairline = 1 / max(displayScale, 1)
            Button {
                open = true
            } label: {
                HStack(spacing: Space.xs) {
                    Text(text)
                        .font(.dsXsMedium)
                        .foregroundStyle(disabled ? Color.textDisabled : Color.textSecondary)
                        .lineLimit(1)
                    Image(systemName: BonfireIcon.expand.systemName)
                        .font(.ds2xsMedium)
                        .foregroundStyle(disabled ? Color.textDisabled : Color.textTertiary)
                        .accessibilityHidden(true)
                }
                .padding(.horizontal, Space.md)
                .frame(minHeight: 32)
                .background(Color.surface.opacity(0.85), in: Capsule())
                .overlay {
                    Capsule().strokeBorder(Color.line, lineWidth: hairline)
                }
                .contentShape(.rect)
            }
            .buttonStyle(.plain)
            .disabled(disabled)
            .accessibilityLabel("模型与思考强度：\(text)")
            .accessibilityIdentifier("composer.modelPill")
            .onAppear {
                if autoOpenOnAppear && !open { open = true }
            }
            .popover(isPresented: $open) {
                SessionOptionsPickerPanel(
                    session: session,
                    model: model,
                    fleet: fleet,
                    envCaps: envCaps,
                    preferHorizontal: outerSizeClass == .regular
                )
                .presentationCompactAdaptation(.sheet)
                .presentationDetents([.medium, .large])
                .presentationDragIndicator(.visible)
            }
        }
    }
}

/// Standalone non-default (or locked) permission pill rendered beside `SessionModelPillButton`
/// (`permission` in `design/components.json`, `PermissionPill` in `ModelPill.tsx`, `design-system.md` 6):
/// - Hidden when permission is the agent's default and live-switchable.
/// - Renders in `Color.warning` with a warning-tinted hairline border for dangerous / auto-approve modes.
/// - Interactive `Menu` when `livePermissionSwitch` is true (remains enabled while working); static pill when locked.
struct SessionPermissionPillButton: View {
    let session: SessionSummary
    let model: SessionModel
    let fleet: Fleet
    let envCaps: EnvCaps

    @Environment(\.displayScale) private var displayScale
    @Environment(NoticeBoard.self) private var board
    @State private var selectedMode: String = ""
    @State private var pending = false
    @State private var doneCount = 0

    private var agentCaps: SessionAgentOptionsCaps {
        SessionAgentOptionsCaps.resolve(for: session, in: fleet, envCaps: envCaps)
    }

    private var activeMode: String {
        selectedMode.isEmpty ? session.permissionMode : selectedMode
    }

    private var modes: [String] {
        SessionOptionsRules.effectivePermissionModes(for: session, caps: agentCaps)
    }

    private var shouldShow: Bool {
        SessionOptionsRules.showsStandalonePermissionPill(mode: activeMode, caps: agentCaps)
    }

    private var displayName: String {
        permission(session.agent, activeMode)?.name ?? SessionOptionsRules.permissionModeName(activeMode)
    }

    private var isWarning: Bool {
        SessionOptionsRules.isDangerousPermission(activeMode)
    }

    var body: some View {
        if shouldShow {
            let hairline = 1 / max(displayScale, 1)
            let pillBody = HStack(spacing: Space.xs) {
                if pending {
                    ProgressView().controlSize(.mini)
                }
                Text(displayName)
                    .font(.dsXsMedium)
                    .foregroundStyle(isWarning ? Color.warning : Color.textSecondary)
                    .lineLimit(1)
                if agentCaps.livePermissionSwitch {
                    Image(systemName: BonfireIcon.expand.systemName)
                        .font(.ds2xsMedium)
                        .foregroundStyle(isWarning ? Color.warning.opacity(0.8) : Color.textTertiary)
                        .accessibilityHidden(true)
                }
            }
            .padding(.horizontal, Space.md)
            .frame(minHeight: 32)
            .background(Color.surface.opacity(0.85), in: Capsule())
            .overlay {
                Capsule().strokeBorder(isWarning ? Color.warning.opacity(0.6) : Color.line, lineWidth: hairline)
            }
            .contentShape(.rect)

            Group {
                if agentCaps.livePermissionSwitch {
                    Menu {
                        ForEach(modes, id: \.self) { mode in
                            let label = permission(session.agent, mode)?.name ?? SessionOptionsRules.permissionModeName(mode)
                            Button {
                                pick(mode)
                            } label: {
                                if mode == activeMode {
                                    Label(label, systemImage: BonfireIcon.done.systemName)
                                } else {
                                    Text(label)
                                }
                            }
                        }
                    } label: {
                        pillBody
                    }
                    .disabled(pending)
                    .accessibilityLabel("权限模式：\(displayName)")
                    .accessibilityHint("切换权限模式")
                } else {
                    pillBody
                        .accessibilityElement(children: .ignore)
                        .accessibilityLabel("权限模式：\(displayName)（本次会话固定）")
                }
            }
            .accessibilityIdentifier("composer.permissionPill")
            .sensoryFeedback(.success, trigger: doneCount)
            .onAppear {
                selectedMode = session.permissionMode
            }
            .onChange(of: session.permissionMode) { _, next in
                if !pending { selectedMode = next }
            }
        }
    }

    private func pick(_ mode: String) {
        guard !pending, mode != activeMode else { return }
        let previous = selectedMode
        pending = true
        selectedMode = mode
        board.clear()
        Task {
            let err = await model.setOptions(permissionMode: mode)
            pending = false
            if let err {
                selectedMode = previous
                board.fail("没换成权限模式：\(err)")
            } else {
                doneCount += 1
            }
        }
    }
}
