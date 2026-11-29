import SwiftUI
import UIKit

/// Owner-only machine plugin management page (docs/layout.md §12.8; ui-guidelines 1.11, 6.5, 6.6).
struct PluginsPage: View {
    let hubs: Hubs
    var initialHubId: String? = nil

    @State private var selectedHubId: String?

    private var eligibleHubs: [Hub] {
        hubs.pluginHub(for: initialHubId).map { [$0] } ?? []
    }

    private var activeHub: Hub? {
        if let id = selectedHubId, let h = eligibleHubs.first(where: { $0.id == id }) { return h }
        return eligibleHubs.first
    }

    var body: some View {
        Group {
            if let hub = activeHub {
                HubPluginsView(
                    hubs: hubs,
                    hub: hub,
                    eligibleHubs: eligibleHubs,
                    selectedHubId: Binding(
                        get: { hub.id },
                        set: { selectedHubId = $0 }
                    )
                )
                .id(hub.id)
            } else {
                ContentUnavailableView(
                    "当前不可管理插件",
                    systemImage: "puzzlepiece.extension",
                    description: Text("只有 owner 设备在支持插件管理的 Firelink 上才能使用这一页。")
                )
                .navigationTitle("插件")
                .navigationBarTitleDisplayMode(.inline)
            }
        }
    }
}

private struct PluginMachineChoice: Identifiable, Equatable {
    let id: String
    let name: String
    let online: Bool
    let chained: Bool
    var isHub: Bool { id == PluginAccess.hubKey }
}

private struct HubPluginsView: View {
    let hubs: Hubs
    let hub: Hub
    let eligibleHubs: [Hub]
    @Binding var selectedHubId: String

    @Environment(\.dynamicTypeSize) private var dynamicType
    @State private var manager: PluginManager
    @State private var following: PluginManager.Following?
    @State private var selectedMachineId: String = ""
    @State private var selectedPluginId: String?
    @State private var refreshing = false
    @State private var pageNotice: (kind: NoticeKind, text: String)?

    // Sheets & confirmations
    @State private var addSourceOpen = false
    @State private var availableSourceName: String?
    @State private var approvalSession: PluginApprovalSession?
    @State private var removingSource: Bonfire_V1_PluginSource?

    init(hubs: Hubs, hub: Hub, eligibleHubs: [Hub], selectedHubId: Binding<String>) {
        self.hubs = hubs
        self.hub = hub
        self.eligibleHubs = eligibleHubs
        _selectedHubId = selectedHubId
        _manager = State(initialValue: PluginManager(hub: hub))
    }

    private var machines: [PluginMachineChoice] {
        var list: [PluginMachineChoice] = []
        if hub.canManageHubPlugins {
            list.append(PluginMachineChoice(
                id: PluginAccess.hubKey,
                name: PluginAccess.firelinkLabel,
                online: isHubOnline,
                chained: false
            ))
        }
        var byID: [String: PluginMachineChoice] = [:]
        for m in hubs.machines(hub, hub.fleet) {
            byID[m.machineID] = PluginMachineChoice(
                id: m.machineID,
                name: m.name.isEmpty ? m.machineID : m.name,
                online: m.online && !(hub.demo ? hub.debugOffline : hub.isStale),
                chained: !m.hubID.isEmpty
            )
        }
        for (id, st) in manager.catalog.machines where byID[id] == nil && id != PluginAccess.hubKey {
            byID[id] = PluginMachineChoice(id: id, name: id, online: st.online, chained: false)
        }
        let rest = byID.values.sorted { a, b in
            if a.online != b.online { return a.online }
            return a.name.localizedStandardCompare(b.name) == .orderedAscending
        }
        return list + rest
    }

    private var activeMachine: PluginMachineChoice? {
        machines.first(where: { $0.id == selectedMachineId }) ?? machines.first
    }

    private var machineState: Bonfire_V1_PluginState? {
        guard let id = activeMachine?.id else { return nil }
        return manager.catalog.state(for: id)
    }

    private var isHubOnline: Bool {
        hub.demo ? !hub.debugOffline : hub.status.isOnline
    }

    private var isMachineOnline: Bool {
        guard let m = activeMachine else { return false }
        if m.isHub { return isHubOnline }
        return m.online && (machineState?.online ?? true)
    }

    private var isMachineSupported: Bool {
        guard let m = activeMachine else { return false }
        if m.isHub { return true }
        return !m.chained && (machineState?.supported ?? true)
    }

    private var canWriteMachine: Bool {
        isHubOnline && isMachineOnline && isMachineSupported
    }

    private var machineNameMap: [String: String] {
        Dictionary(uniqueKeysWithValues: machines.map { ($0.id, $0.name) })
    }

    var body: some View {
        List {
            if !isHubOnline {
                Section {
                    NoticeLine(kind: .warning, text: "没连上 \(hub.name)，当前只读展示缓存的插件目录。")
                }
            }

            if !hub.pluginApprovals.items.isEmpty {
                Section {
                    ForEach(hub.pluginApprovals.items, id: \.id) { item in
                        HubPluginApprovalCard(hub: hub, approval: item) { text in
                            pageNotice = (.warning, text)
                        }
                    }
                } header: {
                    Text("待批准")
                }
            }

            if eligibleHubs.count > 1 {
                Section {
                    Picker("Firelink", selection: $selectedHubId) {
                        ForEach(eligibleHubs) { h in
                            Text(h.name).tag(h.id)
                        }
                    }
                    .pickerStyle(.segmented)
                }
            }

            if let notice = pageNotice {
                Section {
                    NoticeLine(kind: notice.kind, text: notice.text, action: NoticeAction(label: "关闭提示", symbol: "xmark") {
                        pageNotice = nil
                    })
                }
            }

            if machines.isEmpty {
                Section {
                    ContentUnavailableView(
                        "还没有连上电脑",
                        systemImage: "desktopcomputer",
                        description: Text("先在电脑上配对并启动 bonfire，之后就可以在这里管理插件。")
                    )
                    .listRowBackground(Color.clear)
                }
            } else if let machine = activeMachine {
                machinePickerSection(current: machine)

                if let machine = activeMachine, machine.isHub {
                    if let state = machineState, !state.problems.isEmpty {
                        Section {
                            ForEach(Array(state.problems.enumerated()), id: \.offset) { _, problem in
                                NoticeLine(kind: .warning, text: problem)
                            }
                        }
                    }
                    installedSection(machine: machine, state: machineState)
                    sourcesSection(machine: machine, state: machineState)
                } else if !isMachineOnline {
                    Section {
                        NoticeLine(kind: .info, text: "这台电脑离线了，连上后才能管理插件。")
                    }
                } else if !isMachineSupported {
                    Section {
                        NoticeLine(kind: .info, text: "这台电脑不支持远程管理插件（需升级本机 bonfire，且不支持串联 Firelink 里的电脑）。")
                    }
                } else {
                    if let state = machineState, !state.problems.isEmpty {
                        Section {
                            ForEach(Array(state.problems.enumerated()), id: \.offset) { _, problem in
                                NoticeLine(kind: .warning, text: problem)
                            }
                        }
                    }

                    installedSection(machine: machine, state: machineState)
                    sourcesSection(machine: machine, state: machineState)
                }

                auditSection
            }
        }
        .listStyle(.insetGrouped)
        .navigationTitle("插件")
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .topBarTrailing) {
                if let machine = activeMachine, isMachineOnline, isMachineSupported {
                    Button {
                        Task { await refresh(machine: machine) }
                    } label: {
                        if refreshing {
                            ProgressView().controlSize(.small)
                        } else {
                            Image(systemName: "arrow.clockwise")
                        }
                    }
                    .disabled(refreshing || !isHubOnline)
                    .accessibilityLabel("刷新插件目录")
                }
            }
        }
        .navigationDestination(item: $selectedPluginId) { pluginID in
            if let machine = activeMachine {
                PluginDetailPage(
                    manager: manager,
                    machineID: machine.id,
                    machineName: machine.name,
                    pluginID: pluginID,
                    canWrite: canWriteMachine
                )
            }
        }
        .sheet(isPresented: $addSourceOpen) {
            if let machine = activeMachine {
                PluginAddSourceSheet(manager: manager, machineID: machine.id, canWrite: canWriteMachine) { name in
                    pageNotice = (.success, "已添加来源 \(name)")
                    Task { await manager.loadAuditFirst() }
                }
            }
        }
        .sheet(item: Binding(
            get: { availableSourceName.map { SourceSheetItem(name: $0) } },
            set: { availableSourceName = $0?.name }
        )) { item in
            if let machine = activeMachine {
                PluginAvailableSheet(
                    manager: manager,
                    machineID: machine.id,
                    sourceName: item.name,
                    installedIDs: Set((machineState?.installed ?? []).map(\.manifest.pluginID)),
                    canWrite: canWriteMachine
                ) { outcome in
                    // Close available sheet first before opening approval sheet (ui-guidelines 8.3).
                    availableSourceName = nil
                    switch outcome {
                    case .installed(let id):
                        pageNotice = (.success, "已安装 \(id)")
                        Task { await manager.loadAuditFirst() }
                    case .needsApproval(let session):
                        approvalSession = session
                    }
                }
            }
        }
        .sheet(item: $approvalSession) { session in
            PluginApprovalSheet(
                manager: manager,
                session: session,
                isHubOnline: isHubOnline
            ) { message in
                pageNotice = (.success, message)
                Task { await manager.loadAuditFirst() }
            }
        }
        .alert(
            removingSource.map { "移除来源「\($0.name)」？" } ?? "移除来源？",
            isPresented: Binding(
                get: { removingSource != nil },
                set: { if !$0 { removingSource = nil } }
            ),
            presenting: removingSource
        ) { src in
            Button("取消", role: .cancel) {}
            Button("移除来源", role: .destructive) {
                if let machine = activeMachine {
                    Task { await removeSource(machineID: machine.id, name: src.name) }
                }
            }
        } message: { _ in
            Text("已安装的插件会继续运行，但之后无法再从这个来源升级。")
        }
        .onAppear {
            if following == nil {
                following = PluginManager.Following(manager)
            }
            if selectedMachineId.isEmpty, let first = machines.first {
                selectedMachineId = first.id
            }
            #if DEBUG
            applyDemoLaunchMode()
            #endif
        }
        .onDisappear {
            following = nil
        }
    }

    private func machinePickerSection(current: PluginMachineChoice) -> some View {
        Section {
            if machines.count == 1 {
                HStack(spacing: 10) {
                    Image(systemName: current.isHub ? "flame.fill" : "desktopcomputer")
                        .foregroundStyle(.secondary)
                        .accessibilityHidden(true)
                    Text(current.name)
                        .foregroundStyle(Color.primary)
                    Spacer()
                    StateDot(state: current.online ? .unread : .offline, size: 7)
                        .accessibilityHidden(true)
                    Text(current.online ? "在线" : "离线")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }
                .accessibilityElement(children: .combine)
                .accessibilityLabel("\(current.isHub ? PluginAccess.firelinkLabel : "电脑 \(current.name)")，\(current.online ? "在线" : "离线")")
            } else {
                Picker("选择电脑", selection: Binding(
                    get: { current.id },
                    set: { next in
                        selectedMachineId = next
                        pageNotice = nil
                    }
                )) {
                    ForEach(machines) { m in
                        Text("\(m.name)（\(m.online ? "在线" : "离线")）").tag(m.id)
                    }
                }
            }
        } header: {
            Text("电脑")
        }
    }

    private func installedSection(machine: PluginMachineChoice, state: Bonfire_V1_PluginState?) -> some View {
        Section {
            if let state {
                if state.installed.isEmpty {
                    VStack(alignment: .leading, spacing: 10) {
                        Text(machine.isHub ? "Firelink 还没装插件" : "这台电脑还没装插件")
                            .font(.subheadline.weight(.medium))
                            .foregroundStyle(Color.primary)
                        Text(state.sources.isEmpty ? "先添加一个插件来源，再从来源里浏览并安装插件。" : "可以从下方已配置的来源里浏览并安装插件。")
                            .font(.footnote)
                            .foregroundStyle(.secondary)
                        if let first = state.sources.first {
                            Button("浏览可用插件") { availableSourceName = first.name }
                                .buttonStyle(.bordered)
                                .disabled(!canWriteMachine)
                        } else {
                            Button("添加来源") { addSourceOpen = true }
                                .buttonStyle(.bordered)
                                .disabled(!canWriteMachine)
                        }
                    }
                    .padding(.vertical, 4)
                } else {
                    ForEach(state.installed, id: \.manifest.pluginID) { item in
                        installedPluginRow(item)
                    }
                }
            } else {
                HStack(spacing: 8) {
                    ProgressView().controlSize(.small)
                    Text("正在同步 \(machine.name) 的插件目录…")
                        .font(.subheadline)
                        .foregroundStyle(.secondary)
                }
                .padding(.vertical, 8)
            }
        } header: {
            Text("已安装")
        }
    }

    private func installedPluginRow(_ item: Bonfire_V1_InstalledPlugin) -> some View {
        let m = item.manifest
        let commitShort = PluginApprovalHelper.shortCommit(m.commit)
        let mcpSummary = m.mcpServers
            .map { "\($0.name)（\($0.roles.map(PluginValidation.roleLabel).joined(separator: "、"))）" }
            .joined(separator: " · ")

        return VStack(alignment: .leading, spacing: 8) {
            Button {
                selectedPluginId = m.pluginID
            } label: {
                HStack(alignment: .center, spacing: 10) {
                    Image(systemName: "puzzlepiece.extension")
                        .foregroundStyle(.secondary)
                        .frame(width: 24)
                        .accessibilityHidden(true)
                    VStack(alignment: .leading, spacing: 3) {
                        HStack(spacing: 6) {
                            Text(m.pluginID)
                                .font(.body.monospaced())
                                .foregroundStyle(Color.primary)
                                .lineLimit(1)
                            if !m.version.isEmpty {
                                Tag(m.version)
                            }
                            if !commitShort.isEmpty {
                                Text(commitShort)
                                    .font(.caption.monospaced())
                                    .foregroundStyle(.secondary)
                            }
                        }
                        let metaParts = [
                            m.source.isEmpty ? "" : "来源 \(m.source)",
                            m.provides.isEmpty ? "" : m.provides.map(PluginValidation.provideLabel).joined(separator: "、"),
                        ].filter { !$0.isEmpty }
                        if !metaParts.isEmpty {
                            Text(metaParts.joined(separator: " · "))
                                .font(.caption)
                                .foregroundStyle(.secondary)
                                .lineLimit(2)
                        }
                        if !mcpSummary.isEmpty {
                            Text("MCP：\(mcpSummary)")
                                .font(.caption.monospaced())
                                .foregroundStyle(.secondary)
                                .lineLimit(2)
                        }
                    }
                    Spacer(minLength: 4)
                    Image(systemName: "chevron.right")
                        .font(.footnote.weight(.semibold))
                        .foregroundStyle(.tertiary)
                        .accessibilityHidden(true)
                }
                .contentShape(.rect)
            }
            .buttonStyle(.plain)
            .accessibilityLabel("打开插件 \(m.pluginID)")

            if !item.problems.isEmpty {
                ForEach(Array(item.problems.enumerated()), id: \.offset) { _, problem in
                    NoticeLine(kind: .warning, text: problem)
                }
            }
        }
        .padding(.vertical, 2)
    }

    private func sourcesSection(machine: PluginMachineChoice, state: Bonfire_V1_PluginState?) -> some View {
        Section {
            if let state, !state.sources.isEmpty {
                ForEach(state.sources, id: \.name) { src in
                    sourceRow(src)
                }
            } else {
                Text("还没有配置插件来源。添加来源后就能查看并安装里面的插件。")
                    .font(.subheadline)
                    .foregroundStyle(.secondary)
            }
        } header: {
            HStack {
                Text("来源")
                Spacer()
                Button {
                    addSourceOpen = true
                } label: {
                    HStack(spacing: 4) {
                        Image(systemName: "plus")
                        Text("添加来源")
                    }
                    .font(.footnote)
                }
                .disabled(!canWriteMachine)
            }
        }
    }

    private func sourceRow(_ src: Bonfire_V1_PluginSource) -> some View {
        let trustLabel = src.trust == "pinned" ? "固定提交（\(src.commits.count) 个）" : "每次确认"
        let location = src.kind == "dir" ? src.path : src.url

        return HStack(spacing: 8) {
            Button {
                availableSourceName = src.name
            } label: {
                VStack(alignment: .leading, spacing: 3) {
                    HStack(spacing: 6) {
                        Text(src.name)
                            .font(.body.monospaced())
                            .foregroundStyle(Color.primary)
                        Tag(src.kind == "dir" ? "本机目录" : "git")
                        if src.kind == "git", !src.ref.isEmpty {
                            Text(src.ref)
                                .font(.caption.monospaced())
                                .foregroundStyle(.secondary)
                        }
                        Text(trustLabel)
                            .font(.caption)
                            .foregroundStyle(.secondary)
                    }
                    if !location.isEmpty {
                        Text(location)
                            .font(.caption.monospaced())
                            .foregroundStyle(.secondary)
                            .lineLimit(1)
                            .textSelection(.enabled)
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .contentShape(.rect)
            }
            .buttonStyle(.plain)
            .accessibilityLabel("查看来源 \(src.name) 的可用插件")

            Menu {
                Button {
                    availableSourceName = src.name
                } label: {
                    Label("查看可用插件", systemImage: "puzzlepiece.extension")
                }
                Button(role: .destructive) {
                    removingSource = src
                } label: {
                    Label("移除来源", systemImage: "trash")
                }
                .disabled(!canWriteMachine)
            } label: {
                Image(systemName: "ellipsis.circle")
                    .foregroundStyle(.secondary)
                    .frame(width: 44, height: 44)
                    .contentShape(.rect)
            }
            .accessibilityLabel("来源 \(src.name) 的更多操作")
        }
        .swipeActions(edge: .trailing, allowsFullSwipe: false) {
            if canWriteMachine {
                Button(role: .destructive) {
                    removingSource = src
                } label: {
                    Label("移除来源", systemImage: "trash")
                }
            }
        }
    }

    private var auditSection: some View {
        Section {
            if let err = manager.auditError {
                NoticeLine(kind: .error, text: err, action: NoticeAction(label: "重试加载审计记录") {
                    Task { await manager.loadAuditFirst() }
                })
            }
            if !manager.audit.loaded && manager.loadingAudit {
                HStack(spacing: 8) {
                    ProgressView().controlSize(.small)
                    Text("正在加载审计记录…").font(.subheadline).foregroundStyle(.secondary)
                }
                .padding(.vertical, 4)
            } else if manager.audit.entries.isEmpty {
                Text("还没有插件操作记录。")
                    .font(.subheadline)
                    .foregroundStyle(.secondary)
            } else {
                ForEach(manager.audit.entries, id: \.id) { entry in
                    auditRow(entry)
                }
                if manager.audit.hasMore {
                    Button {
                        Task { await manager.loadAuditMore() }
                    } label: {
                        HStack {
                            Spacer()
                            if manager.loadingMoreAudit {
                                ProgressView().controlSize(.small)
                            } else {
                                Text("加载更多")
                            }
                            Spacer()
                        }
                    }
                    .disabled(manager.loadingMoreAudit || !isHubOnline)
                }
            }
        } header: {
            HStack {
                Text("审计")
                Spacer()
                Button {
                    Task { await manager.loadAuditFirst() }
                } label: {
                    Image(systemName: "arrow.clockwise")
                        .font(.footnote)
                }
                .disabled(manager.loadingAudit || !isHubOnline)
                .accessibilityLabel("刷新审计记录")
            }
        }
    }

    private func auditRow(_ entry: Bonfire_V1_PluginAuditEntry) -> some View {
        let failed = entry.result != "ok" && entry.result != "confirmation_required"
        let sourceName = PluginAccess.sourceLabel(hub: entry.hub, machineID: entry.machineID, machineName: machineNameMap[entry.machineID] ?? "")
        let timeStr = ledgerTimestamp(entry.tsMs)
        let subParts = [
            sourceName.isEmpty ? "" : (entry.hub || entry.machineID == PluginAccess.hubKey ? "来源 \(sourceName)" : "电脑 \(sourceName)"),
            entry.deviceID.isEmpty ? "" : "设备 \(entry.deviceID)",
        ].filter { !$0.isEmpty }

        return VStack(alignment: .leading, spacing: 3) {
            if dynamicType.isAccessibilitySize {
                Text(timeStr)
                    .font(.caption.monospacedDigit())
                    .foregroundStyle(.secondary)
            }
            HStack(alignment: .firstTextBaseline, spacing: 6) {
                Text(PluginValidation.auditActionLabel(entry.action))
                    .font(.subheadline.weight(.medium))
                    .foregroundStyle(Color.primary)
                if !entry.pluginID.isEmpty {
                    Text(entry.pluginID)
                        .font(.caption.monospaced())
                        .foregroundStyle(Color.primary)
                        .lineLimit(1)
                }
                Text(PluginValidation.auditResultLabel(entry.result))
                    .font(.caption)
                    .foregroundStyle(failed ? Color.danger : Color.secondary)
                Spacer(minLength: 4)
                if !dynamicType.isAccessibilitySize {
                    Text(timeStr)
                        .font(.caption.monospacedDigit())
                        .foregroundStyle(.secondary)
                        .fixedSize()
                }
            }
            if !subParts.isEmpty {
                Text(subParts.joined(separator: " · "))
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    .lineLimit(1)
            }
        }
        .padding(.vertical, 2)
    }

    private func refresh(machine: PluginMachineChoice) async {
        refreshing = true
        pageNotice = nil
        defer { refreshing = false }
        if let err = await manager.refreshState(machineID: machine.id) {
            pageNotice = (.error, "没刷新成：\(err)")
        } else {
            pageNotice = (.success, "已刷新 \(machine.name) 的插件目录")
        }
    }

    private func removeSource(machineID: String, name: String) async {
        if let err = await manager.removeSource(machineID: machineID, source: name) {
            pageNotice = (.error, "没移除成：\(err)")
        } else {
            pageNotice = (.success, "已移除来源 \(name)")
            await manager.loadAuditFirst()
        }
    }

    #if DEBUG
    private func applyDemoLaunchMode() {
        guard hub.demo else { return }
        let mode = ProcessInfo.processInfo.environment["BONFIRE_DEMO_PLUGINS"] ?? ""
        switch mode {
        case "preview":
            approvalSession = PluginApprovalSession(
                mode: .install,
                machineID: "my-mac",
                pluginID: "ops-alerts",
                source: "internal",
                approval: DemoPluginStore.sampleInstallApproval(expired: false)
            )
        case "preview-expired":
            approvalSession = PluginApprovalSession(
                mode: .upgrade,
                machineID: "my-mac",
                pluginID: "work-im",
                source: "internal",
                approval: DemoPluginStore.sampleUpgradeApproval(expired: true),
                initialExpiredReason: .expired
            )
        case "detail", "secret", "secret-tls", "remove":
            selectedMachineId = "my-mac"
            selectedPluginId = "work-im"
        case "hub", "hub-secret-tls":
            selectedMachineId = PluginAccess.hubKey
            if mode == "hub-secret-tls" { selectedPluginId = "hub-echo" }
        default:
            break
        }
    }
    #endif
}

private struct SourceSheetItem: Identifiable {
    let name: String
    var id: String { name }
}

/// Fire Keeper / Agents notice that opens the plugin-page card (docs/layout.md 12.8).
struct HubPluginApprovalNoticeButton: View {
    let hub: Hub
    let onOpen: () -> Void

    var body: some View {
        if let text = HubPluginApprovalStore.noticeText(hub.pluginApprovals.items) {
            Button(action: onOpen) {
                NoticeLine(kind: .warning, text: text, goes: true)
            }
            .buttonStyle(.plain)
        }
    }
}

/// Pending Firelink plugin tool call (docs/layout.md 12.8, ui-guidelines 6.7).
private struct HubPluginApprovalCard: View {
    let hub: Hub
    let approval: Bonfire_V1_HubPluginToolApproval
    var onLost: (String) -> Void = { _ in }

    @State private var expanded = true
    @State private var busy = false
    @State private var error: String?

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 8) {
                Text(approval.call.pluginID.isEmpty ? "插件" : approval.call.pluginID)
                    .font(.subheadline.monospaced().weight(.medium))
                    .foregroundStyle(Color.primary)
                Text(approval.call.command.isEmpty ? "工具" : approval.call.command)
                    .font(.caption.monospaced())
                    .foregroundStyle(.secondary)
            }
            if let who = sessionLine {
                Text(who)
                    .font(.caption)
                    .foregroundStyle(.secondary)
            }
            Button(expanded ? "收起参数" : "展开参数") {
                expanded.toggle()
            }
            .font(.caption)
            .buttonStyle(.plain)
            .foregroundStyle(.secondary)
            if expanded {
                ScrollView {
                    Text(HubPluginApprovalStore.prettyArgs(approval.call.args))
                        .font(.system(.footnote, design: .monospaced))
                        .foregroundStyle(Color.primary)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .textSelection(.enabled)
                }
                .frame(maxHeight: 240)
            }
            if let error {
                NoticeLine(kind: .warning, text: error)
            }
            HStack(spacing: 10) {
                if expanded {
                    Button("批准") { Task { await decide(approve: true) } }
                        .buttonStyle(.borderedProminent)
                        .disabled(busy)
                }
                Button("拒绝") { Task { await decide(approve: false) } }
                    .buttonStyle(.bordered)
                    .disabled(busy)
            }
        }
        .padding(.vertical, 4)
    }

    private var sessionLine: String? {
        let key = approval.call.hasSession ? approval.call.session.key : ""
        guard !key.isEmpty, let session = hub.fleet.sessions[key] else {
            return key.isEmpty ? nil : key
        }
        let roleKey: String
        switch session.role {
        case .fireKeeper: roleKey = "fire_keeper"
        case .keeper: roleKey = "keeper"
        case .leader: roleKey = "leader"
        case .worker: roleKey = "worker"
        default: roleKey = "solo"
        }
        let role = PluginValidation.roleLabel(roleKey)
        let title = session.title.isEmpty ? key : session.title
        return "\(role) · \(title)"
    }

    private func decide(approve: Bool) async {
        guard !busy else { return }
        if approve && !expanded { return }
        busy = true
        error = nil
        let message = await hub.decideHubPlugin(id: approval.id, approve: approve)
        if let message {
            error = message
            onLost(message)
        }
        busy = false
    }
}

// MARK: - Plugin Detail Page (config form, write-only secrets, upgrade, uninstall)

struct PluginDetailPage: View {
    let manager: PluginManager
    let machineID: String
    let machineName: String
    let pluginID: String
    let canWrite: Bool

    @Environment(\.dismiss) private var dismiss
    @State private var configOverrides: [String: String] = [:]
    @State private var fieldErrors: [String: String] = [:]
    @State private var savingConfig = false
    @State private var configNotice: (kind: NoticeKind, text: String)?

    @State private var editingSecret: Bonfire_V1_PluginSecret?
    @State private var secretNotice: (kind: NoticeKind, text: String)?

    @State private var upgrading = false
    @State private var lifecycleNotice: (kind: NoticeKind, text: String)?
    @State private var approvalSession: PluginApprovalSession?
    @State private var removeSheetOpen = false

    private var plugin: Bonfire_V1_InstalledPlugin? {
        manager.catalog.state(for: machineID)?.installed.first(where: { $0.manifest.pluginID == pluginID })
    }

    private func serverValue(for setting: Bonfire_V1_PluginSetting) -> String {
        if setting.hasValue { return setting.value }
        if setting.hasDefaultValue { return setting.defaultValue }
        return setting.type == "bool" ? "false" : ""
    }

    private func value(for setting: Bonfire_V1_PluginSetting) -> String {
        configOverrides[setting.name] ?? serverValue(for: setting)
    }

    private func dirtySettings(in plugin: Bonfire_V1_InstalledPlugin) -> [Bonfire_V1_PluginSetting] {
        plugin.config.filter { value(for: $0) != serverValue(for: $0) }
    }

    var body: some View {
        Group {
            if let plugin {
                detailList(plugin)
            } else {
                ContentUnavailableView("这个插件已不在列表中", systemImage: "puzzlepiece.extension")
            }
        }
        .navigationTitle(pluginID)
        .navigationBarTitleDisplayMode(.inline)
        .sheet(item: Binding(
            get: { editingSecret.map { SecretSheetItem(secret: $0) } },
            set: { editingSecret = $0?.secret }
        )) { item in
            PluginSecretSheet(
                manager: manager,
                machineID: machineID,
                pluginID: pluginID,
                secret: item.secret,
                canWrite: canWrite
            ) { name in
                secretNotice = (.success, "已更新密钥 \(name)")
                Task { await manager.loadAuditFirst() }
            }
        }
        .sheet(item: $approvalSession) { session in
            PluginApprovalSheet(
                manager: manager,
                session: session,
                isHubOnline: canWrite
            ) { message in
                lifecycleNotice = (.success, message)
                Task { await manager.loadAuditFirst() }
            }
        }
        .sheet(isPresented: $removeSheetOpen) {
            PluginRemoveSheet(
                manager: manager,
                machineID: machineID,
                machineName: machineName,
                pluginID: pluginID,
                canWrite: canWrite
            ) {
                Task { await manager.loadAuditFirst() }
                dismiss()
            }
        }
        #if DEBUG
        .onAppear {
            guard manager.hub.demo, let plugin else { return }
            let mode = ProcessInfo.processInfo.environment["BONFIRE_DEMO_PLUGINS"] ?? ""
            if mode == "secret" {
                editingSecret = plugin.secrets.first(where: { !$0.set }) ?? plugin.secrets.first
            } else if mode == "secret-tls" {
                editingSecret = plugin.secrets.first
            } else if mode == "remove" {
                removeSheetOpen = true
            }
        }
        #endif
    }

    private func detailList(_ plugin: Bonfire_V1_InstalledPlugin) -> some View {
        let m = plugin.manifest
        let commitShort = PluginApprovalHelper.shortCommit(m.commit)
        let dirty = dirtySettings(in: plugin)

        return List {
            if !plugin.problems.isEmpty {
                Section {
                    ForEach(Array(plugin.problems.enumerated()), id: \.offset) { _, problem in
                        NoticeLine(kind: .warning, text: problem)
                    }
                }
            }

            Section("概要") {
                LabeledContent("插件 ID") {
                    Text(m.pluginID).font(.body.monospaced()).textSelection(.enabled)
                }
                if !m.version.isEmpty {
                    LabeledContent("版本") {
                        Text(m.version).font(.body.monospaced())
                    }
                }
                LabeledContent("电脑") {
                    Text(machineName)
                }
                if !m.source.isEmpty {
                    LabeledContent("来源") {
                        Text(m.source).font(.body.monospaced())
                    }
                }
                if !commitShort.isEmpty {
                    LabeledContent("提交") {
                        Text(commitShort).font(.body.monospaced()).textSelection(.enabled)
                    }
                }
                if !m.provides.isEmpty {
                    LabeledContent("扩展点") {
                        Text(m.provides.map(PluginValidation.provideLabel).joined(separator: "、"))
                    }
                }
                if !m.mcpServers.isEmpty {
                    VStack(alignment: .leading, spacing: 6) {
                        Text("MCP 服务").font(.footnote).foregroundStyle(.secondary)
                        ForEach(m.mcpServers, id: \.name) { srv in
                            HStack {
                                Text(srv.name).font(.callout.monospaced())
                                Spacer()
                                Text(srv.roles.map(PluginValidation.roleLabel).joined(separator: "、"))
                                    .font(.caption)
                                    .foregroundStyle(.secondary)
                            }
                        }
                    }
                }
                if !m.permissions.isEmpty {
                    VStack(alignment: .leading, spacing: 6) {
                        Text("已声明权限").font(.footnote).foregroundStyle(.secondary)
                        FlowLayout(spacing: 6) {
                            ForEach(m.permissions, id: \.self) { perm in
                                Tag(perm)
                            }
                        }
                    }
                }
            }

            if !plugin.config.isEmpty {
                Section("配置") {
                    ForEach(plugin.config, id: \.name) { setting in
                        configFieldRow(setting)
                    }
                    if let notice = configNotice {
                        NoticeLine(kind: notice.kind, text: notice.text, action: NoticeAction(label: "关闭提示", symbol: "xmark") {
                            configNotice = nil
                        })
                    }
                    Button {
                        Task { await saveConfig(plugin: plugin) }
                    } label: {
                        HStack {
                            Spacer()
                            if savingConfig {
                                ProgressView().controlSize(.small)
                            } else {
                                Text("保存配置")
                            }
                            Spacer()
                        }
                    }
                    .disabled(!canWrite || savingConfig || dirty.isEmpty)
                }
            }

            if !plugin.secrets.isEmpty {
                Section("密钥（只写）") {
                    ForEach(plugin.secrets, id: \.name) { sec in
                        HStack(spacing: 10) {
                            Image(systemName: "key")
                                .foregroundStyle(.secondary)
                                .accessibilityHidden(true)
                            VStack(alignment: .leading, spacing: 2) {
                                HStack(spacing: 6) {
                                    Text(sec.name).font(.body.monospaced())
                                    Tag(sec.set ? "已设置" : "未设置")
                                }
                                if !sec.description_p.isEmpty {
                                    Text(sec.description_p)
                                        .font(.caption)
                                        .foregroundStyle(.secondary)
                                }
                            }
                            Spacer(minLength: 8)
                            Button(sec.set ? "更换" : "设置") {
                                secretNotice = nil
                                editingSecret = sec
                            }
                            .buttonStyle(.bordered)
                            .controlSize(.small)
                            .disabled(!canWrite)
                        }
                    }
                    if let notice = secretNotice {
                        NoticeLine(kind: notice.kind, text: notice.text, action: NoticeAction(label: "关闭提示", symbol: "xmark") {
                            secretNotice = nil
                        })
                    }
                }
            }

            Section("操作") {
                Button {
                    Task { await runUpgrade() }
                } label: {
                    HStack {
                        Text("升级插件")
                        Spacer()
                        if upgrading {
                            ProgressView().controlSize(.small)
                        }
                    }
                }
                .disabled(!canWrite || upgrading)

                if let notice = lifecycleNotice {
                    NoticeLine(kind: notice.kind, text: notice.text, action: NoticeAction(label: "关闭提示", symbol: "xmark") {
                        lifecycleNotice = nil
                    })
                }

                Button("卸载插件", role: .destructive) {
                    removeSheetOpen = true
                }
                .disabled(!canWrite)
            }
        }
        .listStyle(.insetGrouped)
    }

    @ViewBuilder
    private func configFieldRow(_ setting: Bonfire_V1_PluginSetting) -> some View {
        let currentVal = value(for: setting)
        VStack(alignment: .leading, spacing: 6) {
            if setting.type == "bool" {
                Toggle(isOn: Binding(
                    get: { currentVal == "true" },
                    set: { on in
                        configOverrides[setting.name] = on ? "true" : "false"
                        fieldErrors.removeValue(forKey: setting.name)
                    }
                )) {
                    VStack(alignment: .leading, spacing: 2) {
                        HStack(spacing: 6) {
                            Text(setting.name).font(.callout.monospaced())
                            Tag("bool")
                        }
                        if !setting.description_p.isEmpty {
                            Text(setting.description_p).font(.caption).foregroundStyle(.secondary)
                        }
                    }
                }
                .disabled(!canWrite || savingConfig)
            } else {
                HStack(spacing: 6) {
                    Text(setting.name).font(.callout.monospaced())
                    Tag(setting.type)
                }
                if !setting.description_p.isEmpty {
                    Text(setting.description_p).font(.caption).foregroundStyle(.secondary)
                }
                let placeholder = setting.hasDefaultValue
                    ? "默认 \(setting.defaultValue)"
                    : setting.type == "path" ? "/opt/plugins/example" : setting.type == "int" ? "填写整数" : "填写配置值"
                TextField(placeholder, text: Binding(
                    get: { currentVal },
                    set: { next in
                        configOverrides[setting.name] = next
                        fieldErrors.removeValue(forKey: setting.name)
                    }
                ))
                .font(setting.type == "path" || setting.type == "int" ? .body.monospaced() : .body)
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()
                .keyboardType(setting.type == "int" ? .numbersAndPunctuation : .default)
                .disabled(!canWrite || savingConfig)
            }
            if let err = fieldErrors[setting.name] {
                Text(err).font(.caption).foregroundStyle(Color.danger)
            }
        }
        .padding(.vertical, 2)
    }

    private func saveConfig(plugin: Bonfire_V1_InstalledPlugin) async {
        let dirty = dirtySettings(in: plugin)
        guard !dirty.isEmpty else { return }

        var errors: [String: String] = [:]
        var validated: [(name: String, value: String)] = []
        for s in dirty {
            switch PluginValidation.validateSetting(type: s.type, raw: value(for: s)) {
            case .success(let normalized):
                validated.append((s.name, normalized))
            case .failure(let err):
                errors[s.name] = err.message
            }
        }
        fieldErrors = errors
        guard errors.isEmpty else { return }

        savingConfig = true
        configNotice = nil
        defer { savingConfig = false }

        for item in validated {
            if let err = await manager.setConfig(machineID: machineID, pluginID: pluginID, name: item.name, value: item.value) {
                configNotice = (.error, "没保存成：\(err)")
                return
            }
        }
        configOverrides.removeAll()
        configNotice = (.success, "已保存配置")
        await manager.loadAuditFirst()
    }

    private func runUpgrade() async {
        upgrading = true
        lifecycleNotice = nil
        defer { upgrading = false }

        switch await manager.upgrade(machineID: machineID, pluginID: pluginID) {
        case .done:
            lifecycleNotice = (.success, "已升级到最新版本")
            await manager.loadAuditFirst()
        case .approval(let approval):
            approvalSession = PluginApprovalSession(
                mode: .upgrade,
                machineID: machineID,
                pluginID: pluginID,
                source: plugin?.manifest.source ?? "",
                approval: approval
            )
        case .expired(_, let msg), .failed(let msg):
            lifecycleNotice = (.error, "没升级成：\(msg)")
        }
    }
}

private struct SecretSheetItem: Identifiable {
    let secret: Bonfire_V1_PluginSecret
    var id: String { secret.name }
}

// MARK: - Write-Only Secret Sheet (SecureField, memory wiped, never logged, ui-guidelines 6.5)

private struct PluginSecretSheet: View {
    let manager: PluginManager
    let machineID: String
    let pluginID: String
    let secret: Bonfire_V1_PluginSecret
    let canWrite: Bool
    let onSaved: (String) -> Void

    @Environment(\.dismiss) private var dismiss
    @State private var draft = ""
    @State private var busy = false
    @State private var error: String?

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    HStack {
                        Text(secret.name).font(.body.monospaced())
                        Spacer()
                        Tag(secret.set ? "已设置" : "未设置")
                    }
                    if !secret.description_p.isEmpty {
                        Text(secret.description_p)
                            .font(.footnote)
                            .foregroundStyle(.secondary)
                    }
                }

                Section {
                    SecureField("输入密钥值", text: $draft)
                        .font(.body.monospaced())
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                        .textContentType(.none)
                        .disabled(busy || !canWrite)
                        .onChange(of: draft) { _, _ in
                            error = nil
                        }
                } footer: {
                    Text("保存后不会再次显示，也不会写入本机缓存或日志。")
                }

                if let error {
                    Section {
                        NoticeLine(kind: .error, text: error)
                    }
                }
            }
            .navigationTitle(secret.set ? "更换密钥" : "设置密钥")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("取消") {
                        draft = ""
                        dismiss()
                    }
                    .disabled(busy)
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button {
                        Task { await submit() }
                    } label: {
                        if busy {
                            ProgressView().controlSize(.small)
                        } else {
                            Text("保存密钥")
                        }
                    }
                    .disabled(busy || !canWrite || draft.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                }
            }
        }
        .interactiveDismissDisabled(busy)
        .onDisappear {
            // Wipe in-memory draft on dismissal (ui-guidelines 6.5).
            draft = ""
        }
        #if DEBUG
        .onAppear {
            if ProcessInfo.processInfo.environment["BONFIRE_DEMO_PLUGINS"] == "secret-tls" {
                error = "没设成：\(PluginValidation.errorMessage(code: "forbidden", message: "both plugin secret connections must use TLS"))"
            }
        }
        #endif
    }

    private func submit() async {
        let valueToSend = draft
        // Clear the SecureField immediately before awaiting network round-trip (ui-guidelines 6.5).
        draft = ""
        busy = true
        error = nil
        defer {
            draft = ""
            busy = false
        }
        if let err = await manager.setSecret(machineID: machineID, pluginID: pluginID, name: secret.name, rawSecret: valueToSend) {
            error = "没设成：\(err)"
        } else {
            onSaved(secret.name)
            dismiss()
        }
    }
}

// MARK: - Destructive Uninstall Sheet with Purge Toggle (ui-guidelines 6.1, 6.3)

private struct PluginRemoveSheet: View {
    let manager: PluginManager
    let machineID: String
    let machineName: String
    let pluginID: String
    let canWrite: Bool
    let onRemoved: () -> Void

    @Environment(\.dismiss) private var dismiss
    @State private var purge = false
    @State private var busy = false
    @State private var error: String?

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    Text("确定要从 \(machineName) 卸载 \(pluginID) 吗？卸载后该插件提供的工具与功能会立即停用。")
                        .font(.subheadline)
                        .foregroundStyle(.secondary)
                    Toggle(isOn: $purge) {
                        VStack(alignment: .leading, spacing: 2) {
                            Text("同时删除数据")
                            Text("一并清除配置、密钥和数据，删除后不能恢复。")
                                .font(.caption)
                                .foregroundStyle(.secondary)
                        }
                    }
                    .disabled(busy)
                }

                if let error {
                    Section {
                        NoticeLine(kind: .error, text: error)
                    }
                }

                Section {
                    Button(role: .destructive) {
                        Task { await confirmRemove() }
                    } label: {
                        HStack {
                            Spacer()
                            if busy {
                                ProgressView().controlSize(.small)
                            } else {
                                Text("卸载插件")
                            }
                            Spacer()
                        }
                    }
                    .disabled(busy || !canWrite)
                }
            }
            .navigationTitle("卸载 \(pluginID)")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("取消") { dismiss() }
                        .disabled(busy)
                }
            }
        }
        .interactiveDismissDisabled(busy)
    }

    private func confirmRemove() async {
        busy = true
        error = nil
        defer { busy = false }
        if let err = await manager.remove(machineID: machineID, pluginID: pluginID, purge: purge) {
            error = "没卸载成：\(err)"
        } else {
            onRemoved()
            dismiss()
        }
    }
}

// MARK: - Shared Install / Upgrade Preview Approval Sheet (ui-guidelines 6.3, 6.6)

private struct PluginApprovalSheet: View {
    let manager: PluginManager
    let session: PluginApprovalSession
    let isHubOnline: Bool
    let onCompleted: (String) -> Void

    @Environment(\.dismiss) private var dismiss
    @State private var currentApproval: Bonfire_V1_PluginApproval
    @State private var expiredReason: PluginApprovalExpiryReason?
    @State private var busy: BusyAction?
    @State private var error: String?
    @State private var copiedKind: String?
    @State private var nowMsValue: Int64 = nowMs()

    private enum BusyAction {
        case confirm, rePreview
    }

    init(manager: PluginManager, session: PluginApprovalSession, isHubOnline: Bool, onCompleted: @escaping (String) -> Void) {
        self.manager = manager
        self.session = session
        self.isHubOnline = isHubOnline
        self.onCompleted = onCompleted
        _currentApproval = State(initialValue: session.approval)
        _expiredReason = State(initialValue: session.initialExpiredReason)
    }

    private var staleReason: PluginApprovalExpiryReason? {
        if let expiredReason { return expiredReason }
        if PluginApprovalHelper.isExpired(currentApproval, nowMs: nowMsValue) { return .expired }
        return nil
    }

    var body: some View {
        let added = PluginApprovalHelper.addedPermissions(currentApproval)
        let beforeCommit = currentApproval.hasBefore ? PluginApprovalHelper.shortCommit(currentApproval.before.commit) : ""
        let afterCommit = PluginApprovalHelper.shortCommit(currentApproval.after.commit)

        NavigationStack {
            List {
                Section("变更概要") {
                    LabeledContent("插件 ID") {
                        Text(currentApproval.after.pluginID).font(.body.monospaced())
                    }
                    if !currentApproval.after.source.isEmpty {
                        LabeledContent("来源") {
                            Text(currentApproval.after.source).font(.body.monospaced())
                        }
                    }
                    LabeledContent("版本") {
                        if currentApproval.hasBefore {
                            Text("\(currentApproval.before.version) → \(currentApproval.after.version)")
                                .font(.body.monospaced())
                        } else {
                            Text(currentApproval.after.version)
                                .font(.body.monospaced())
                        }
                    }
                    if !beforeCommit.isEmpty || !afterCommit.isEmpty {
                        LabeledContent("提交") {
                            if !beforeCommit.isEmpty && !afterCommit.isEmpty {
                                Text("\(beforeCommit) → \(afterCommit)").font(.body.monospaced())
                            } else {
                                Text(afterCommit.isEmpty ? beforeCommit : afterCommit).font(.body.monospaced())
                            }
                        }
                    }
                    if !currentApproval.after.provides.isEmpty {
                        LabeledContent("扩展点") {
                            Text(currentApproval.after.provides.map(PluginValidation.provideLabel).joined(separator: "、"))
                        }
                    }
                }

                Section("申请权限") {
                    if currentApproval.after.permissions.isEmpty {
                        Text("不申请额外权限").foregroundStyle(.secondary)
                    } else {
                        ForEach(currentApproval.after.permissions, id: \.self) { perm in
                            HStack {
                                Text(perm)
                                    .font(.callout.monospaced())
                                    .textSelection(.enabled)
                                Spacer()
                                if currentApproval.hasBefore && added.contains(perm) {
                                    Tag("新增", color: Color.warning)
                                }
                            }
                        }
                    }
                }

                if !currentApproval.after.mcpServers.isEmpty {
                    Section("MCP 服务与角色") {
                        ForEach(currentApproval.after.mcpServers, id: \.name) { srv in
                            HStack {
                                Text(srv.name).font(.callout.monospaced())
                                Spacer()
                                Text(srv.roles.map(PluginValidation.roleLabel).joined(separator: "、"))
                                    .font(.caption)
                                    .foregroundStyle(.secondary)
                            }
                        }
                    }
                }

                if !currentApproval.manifestSha256.isEmpty || !currentApproval.packageSha256.isEmpty {
                    Section("校验摘要（SHA-256）") {
                        if !currentApproval.manifestSha256.isEmpty {
                            hashRow(label: "清单", hash: currentApproval.manifestSha256, kind: "manifest")
                        }
                        if !currentApproval.packageSha256.isEmpty {
                            hashRow(label: "安装包", hash: currentApproval.packageSha256, kind: "package")
                        }
                    }
                }

                Section {
                    if let reason = staleReason {
                        NoticeLine(
                            kind: .warning,
                            text: reason == .changed
                                ? "插件内容或来源已变化，与刚才预览不一致。请重新预览后再确认。"
                                : "这次确认令牌已过期（有效期约 2 分钟）。请重新预览后再确认。"
                        )
                    } else {
                        Text("确认令牌约 2 分钟内有效，仅可使用一次。")
                            .font(.footnote)
                            .foregroundStyle(.secondary)
                    }

                    if let error {
                        NoticeLine(kind: .error, text: error)
                    }
                }

                Section {
                    if staleReason != nil {
                        Button {
                            Task { await rePreview() }
                        } label: {
                            HStack {
                                Spacer()
                                if busy == .rePreview {
                                    ProgressView().controlSize(.small)
                                } else {
                                    Text("重新预览").fontWeight(.medium)
                                }
                                Spacer()
                            }
                        }
                        .disabled(busy != nil || !isHubOnline)
                    } else {
                        Button {
                            Task { await confirm() }
                        } label: {
                            HStack {
                                Spacer()
                                if busy == .confirm {
                                    ProgressView().controlSize(.small)
                                } else {
                                    Text(session.mode == .install ? "确认安装" : "确认升级")
                                        .fontWeight(.medium)
                                }
                                Spacer()
                            }
                        }
                        .buttonStyle(.borderedProminent)
                        .tint(.ember)
                        .listRowInsets(EdgeInsets(top: 6, leading: 16, bottom: 6, trailing: 16))
                        .listRowBackground(Color.clear)
                        .disabled(busy != nil || !isHubOnline)
                    }
                }
            }
            .listStyle(.insetGrouped)
            .navigationTitle(session.mode == .install ? "安装预览" : "升级预览")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("取消") { dismiss() }
                        .disabled(busy != nil)
                }
            }
        }
        .interactiveDismissDisabled(busy != nil)
        .task {
            while !Task.isCancelled {
                try? await Task.sleep(for: .seconds(1))
                nowMsValue = nowMs()
            }
        }
    }

    private func hashRow(label: String, hash: String, kind: String) -> some View {
        HStack {
            Text(label).font(.subheadline).foregroundStyle(.secondary)
            Spacer()
            Text(PluginApprovalHelper.shortHash(hash))
                .font(.caption.monospaced())
                .textSelection(.enabled)
            Button {
                UIPasteboard.general.string = hash
                copiedKind = kind
                Task {
                    try? await Task.sleep(for: .seconds(1.8))
                    if copiedKind == kind { copiedKind = nil }
                }
            } label: {
                Image(systemName: copiedKind == kind ? "checkmark" : "doc.on.doc")
                    .foregroundStyle(.secondary)
                    .frame(width: 44, height: 44)
                    .contentShape(.rect)
            }
            .buttonStyle(.plain)
            .accessibilityLabel("复制\(label)哈希")
        }
    }

    private func confirm() async {
        busy = .confirm
        error = nil
        defer { busy = nil }

        let outcome: PluginChangeOutcome
        if session.mode == .install {
            outcome = await manager.install(machineID: session.machineID, pluginID: session.pluginID, source: session.source, token: currentApproval.token)
        } else {
            outcome = await manager.upgrade(machineID: session.machineID, pluginID: session.pluginID, token: currentApproval.token)
        }
        switch outcome {
        case .done:
            onCompleted(session.mode == .install ? "已安装 \(session.pluginID)" : "已升级 \(session.pluginID)")
            dismiss()
        case .approval(let fresh):
            currentApproval = fresh
            expiredReason = nil
        case .expired(let reason, _):
            expiredReason = reason
        case .failed(let msg):
            error = "\(session.mode == .install ? "没安装成" : "没升级成")：\(msg)"
        }
    }

    private func rePreview() async {
        busy = .rePreview
        error = nil
        defer { busy = nil }

        let outcome: PluginChangeOutcome
        if session.mode == .install {
            outcome = await manager.install(machineID: session.machineID, pluginID: session.pluginID, source: session.source)
        } else {
            outcome = await manager.upgrade(machineID: session.machineID, pluginID: session.pluginID)
        }
        switch outcome {
        case .done:
            onCompleted(session.mode == .install ? "已安装 \(session.pluginID)" : "已升级 \(session.pluginID)")
            dismiss()
        case .approval(let fresh):
            currentApproval = fresh
            expiredReason = nil
            nowMsValue = nowMs()
        case .expired(let reason, _):
            expiredReason = reason
        case .failed(let msg):
            error = "没预览成：\(msg)"
        }
    }
}

// MARK: - Add Source Sheet

private struct PluginAddSourceSheet: View {
    let manager: PluginManager
    let machineID: String
    let canWrite: Bool
    let onAdded: (String) -> Void

    @Environment(\.dismiss) private var dismiss
    @State private var kind = "git"
    @State private var name = ""
    @State private var url = ""
    @State private var path = ""
    @State private var ref = "main"
    @State private var trust = "ask"
    @State private var commitsText = ""
    @State private var busy = false
    @State private var error: String?

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    Picker("来源类型", selection: $kind) {
                        Text("git 仓库").tag("git")
                        Text("本机目录").tag("dir")
                    }
                    .pickerStyle(.segmented)
                    .disabled(busy)
                }

                Section("基本信息") {
                    TextField("名称（如 internal）", text: $name)
                        .font(.body.monospaced())
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                        .disabled(busy)

                    if kind == "git" {
                        TextField("仓库地址（https / ssh）", text: $url)
                            .font(.body.monospaced())
                            .textInputAutocapitalization(.never)
                            .autocorrectionDisabled()
                            .keyboardType(.URL)
                            .disabled(busy)
                        TextField("分支或标签（默认 main）", text: $ref)
                            .font(.body.monospaced())
                            .textInputAutocapitalization(.never)
                            .autocorrectionDisabled()
                            .disabled(busy)
                        Picker("信任策略", selection: $trust) {
                            Text("每次确认").tag("ask")
                            Text("固定提交").tag("pinned")
                        }
                        .disabled(busy)
                        if trust == "pinned" {
                            TextField("完整提交号（每行一个，40 或 64 位）", text: $commitsText, axis: .vertical)
                                .font(.caption.monospaced())
                                .textInputAutocapitalization(.never)
                                .autocorrectionDisabled()
                                .lineLimit(3...6)
                                .disabled(busy)
                        }
                    } else {
                        TextField("本机目录绝对路径（如 /opt/local-plugins）", text: $path)
                            .font(.body.monospaced())
                            .textInputAutocapitalization(.never)
                            .autocorrectionDisabled()
                            .disabled(busy)
                        Text("本机目录来源固定使用每次确认策略。")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                    }
                }

                if let error {
                    Section {
                        NoticeLine(kind: .error, text: error)
                    }
                }
            }
            .navigationTitle("添加来源")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("取消") { dismiss() }
                        .disabled(busy)
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button {
                        Task { await save() }
                    } label: {
                        if busy {
                            ProgressView().controlSize(.small)
                        } else {
                            Text("保存来源")
                        }
                    }
                    .disabled(busy || !canWrite)
                }
            }
        }
        .interactiveDismissDisabled(busy)
    }

    private func save() async {
        let commits = commitsText
            .components(separatedBy: CharacterSet.whitespacesAndNewlines.union(CharacterSet(charactersIn: ",")))
            .map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }
            .filter { !$0.isEmpty }
        let src = Bonfire_V1_PluginSource.with {
            $0.name = name.trimmingCharacters(in: .whitespacesAndNewlines)
            $0.kind = kind
            $0.url = kind == "git" ? url.trimmingCharacters(in: .whitespacesAndNewlines) : ""
            $0.path = kind == "dir" ? path.trimmingCharacters(in: .whitespacesAndNewlines) : ""
            $0.ref = kind == "git" ? (ref.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? "main" : ref.trimmingCharacters(in: .whitespacesAndNewlines)) : ""
            $0.trust = kind == "dir" ? "ask" : trust
            $0.commits = (kind == "git" && trust == "pinned") ? commits : []
        }
        if let err = PluginValidation.validateSource(src) {
            error = err
            return
        }
        busy = true
        error = nil
        defer { busy = false }
        if let err = await manager.addSource(machineID: machineID, source: src) {
            error = "没添加成：\(err)"
        } else {
            onAdded(src.name)
            dismiss()
        }
    }
}

// MARK: - Available Plugins Sheet

private enum AvailableInstallOutcome {
    case installed(String)
    case needsApproval(PluginApprovalSession)
}

private struct PluginAvailableSheet: View {
    let manager: PluginManager
    let machineID: String
    let sourceName: String
    let installedIDs: Set<String>
    let canWrite: Bool
    let onOutcome: (AvailableInstallOutcome) -> Void

    @Environment(\.dismiss) private var dismiss
    @State private var loading = true
    @State private var plugins: [Bonfire_V1_PluginManifest] = []
    @State private var error: String?
    @State private var installingID: String?

    var body: some View {
        NavigationStack {
            List {
                if let error {
                    Section {
                        NoticeLine(kind: .error, text: error, action: NoticeAction(label: "重试拉取可用插件") {
                            Task { await load() }
                        })
                    }
                }
                if loading {
                    HStack(spacing: 8) {
                        ProgressView().controlSize(.small)
                        Text("正在读取可用插件…").foregroundStyle(.secondary)
                    }
                } else if plugins.isEmpty && error == nil {
                    ContentUnavailableView("这个来源里没有可用插件", systemImage: "puzzlepiece.extension")
                } else {
                    ForEach(plugins, id: \.pluginID) { m in
                        candidateRow(m)
                    }
                }
            }
            .listStyle(.insetGrouped)
            .navigationTitle("来源 \(sourceName)")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("关闭") { dismiss() }
                        .disabled(installingID != nil)
                }
            }
        }
        .interactiveDismissDisabled(installingID != nil)
        .task { await load() }
    }

    private func candidateRow(_ m: Bonfire_V1_PluginManifest) -> some View {
        let already = installedIDs.contains(m.pluginID)
        let commitShort = PluginApprovalHelper.shortCommit(m.commit)
        let mcpSummary = m.mcpServers
            .map { "\($0.name)（\($0.roles.map(PluginValidation.roleLabel).joined(separator: "、"))）" }
            .joined(separator: " · ")

        return HStack(alignment: .top, spacing: 10) {
            VStack(alignment: .leading, spacing: 4) {
                HStack(spacing: 6) {
                    Text(m.pluginID).font(.body.monospaced())
                    if !m.version.isEmpty { Tag(m.version) }
                    if !commitShort.isEmpty {
                        Text(commitShort).font(.caption.monospaced()).foregroundStyle(.secondary)
                    }
                }
                if !m.description_p.isEmpty {
                    Text(m.description_p).font(.caption).foregroundStyle(.secondary)
                }
                if !m.provides.isEmpty {
                    Text("扩展点：\(m.provides.map(PluginValidation.provideLabel).joined(separator: "、"))")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }
                if !mcpSummary.isEmpty {
                    Text("MCP：\(mcpSummary)")
                        .font(.caption.monospaced())
                        .foregroundStyle(.secondary)
                }
            }
            Spacer(minLength: 8)
            if already {
                Tag("已安装")
            } else {
                Button {
                    Task { await startInstall(m) }
                } label: {
                    if installingID == m.pluginID {
                        ProgressView().controlSize(.small)
                    } else {
                        Text("安装")
                    }
                }
                .buttonStyle(.bordered)
                .controlSize(.small)
                .disabled(!canWrite || (installingID != nil && installingID != m.pluginID))
            }
        }
        .padding(.vertical, 2)
    }

    private func load() async {
        loading = true
        error = nil
        defer { loading = false }
        switch await manager.listAvailable(machineID: machineID, source: sourceName) {
        case .success(let list):
            plugins = list
        case .failure(let err):
            error = "没拉到可用插件：\(err.message)"
        }
    }

    private func startInstall(_ m: Bonfire_V1_PluginManifest) async {
        installingID = m.pluginID
        error = nil
        defer { installingID = nil }
        switch await manager.install(machineID: machineID, pluginID: m.pluginID, source: sourceName) {
        case .done:
            onOutcome(.installed(m.pluginID))
        case .approval(let approval):
            onOutcome(.needsApproval(PluginApprovalSession(
                mode: .install,
                machineID: machineID,
                pluginID: m.pluginID,
                source: sourceName,
                approval: approval
            )))
        case .expired(_, let msg), .failed(let msg):
            error = "没拉到安装预览：\(msg)"
        }
    }
}
