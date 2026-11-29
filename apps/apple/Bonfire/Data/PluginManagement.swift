import Foundation
import Observation

// MARK: - Pure plugin access, revision ordering, validation & labels (docs/protocol.md §11.13, docs/layout.md §12.8)

nonisolated enum PluginAccess {
    /// Catalog / request key for Firelink's own plugins (matches hub `hubPluginTarget`).
    static let hubKey = "@hub"
    static let firelinkLabel = "Firelink"

    /// Owner devices on hubs advertising `plugins` capability may manage machine plugins (ui-guidelines 1.11).
    static func canManagePlugins(role: String, capabilities: [String]) -> Bool {
        role == "owner" && capabilities.contains("plugins")
    }

    /// Owner devices that also negotiated `hub_plugins` may manage Firelink itself (protocol §11.14).
    static func canManageHubPlugins(role: String, capabilities: [String]) -> Bool {
        canManagePlugins(role: role, capabilities: capabilities) && capabilities.contains("hub_plugins")
    }

    static func catalogKey(_ state: Bonfire_V1_PluginState) -> String {
        state.hub ? hubKey : state.machineID
    }

    static func fillTarget(_ req: inout Bonfire_V1_PluginRequest, machineID: String) {
        if machineID == hubKey {
            req.machineID = ""
            req.hub = true
        } else {
            req.machineID = machineID
            req.hub = false
        }
    }

    static func sourceLabel(hub: Bool, machineID: String, machineName: String) -> String {
        if hub || machineID == hubKey { return firelinkLabel }
        return machineName.isEmpty ? machineID : machineName
    }
}

/// Per-machine catalog cache with monotonic revision ordering per `machine_id`.
nonisolated struct PluginCatalogState: Equatable {
    private(set) var machines: [String: Bonfire_V1_PluginState] = [:]

    /// Applies an incoming snapshot unless an equal-or-newer revision for the same machine is already held
    /// (drops strictly older snapshots so out-of-order snapshot replies cannot clobber live pushes).
    @discardableResult
    mutating func apply(_ incoming: Bonfire_V1_PluginState) -> Bool {
        let key = PluginAccess.catalogKey(incoming)
        guard !key.isEmpty else { return false }
        if let existing = machines[key],
           existing.revision > 0, incoming.revision > 0,
           incoming.revision < existing.revision
        {
            return false
        }
        machines[key] = incoming
        return true
    }

    func state(for machineID: String) -> Bonfire_V1_PluginState? {
        machines[machineID]
    }
}

/// In-memory pending Firelink tool-call approvals (protocol §11.14). Not persisted.
nonisolated struct HubPluginApprovalStore: Equatable {
    private(set) var items: [Bonfire_V1_HubPluginToolApproval] = []

    @discardableResult
    mutating func apply(_ incoming: Bonfire_V1_HubPluginToolApproval) -> Bool {
        guard !incoming.id.isEmpty else { return false }
        if !incoming.pending {
            let before = items.count
            items.removeAll { $0.id == incoming.id }
            return items.count != before
        }
        if let i = items.firstIndex(where: { $0.id == incoming.id }) {
            items[i] = incoming
            return true
        }
        items.append(incoming)
        return true
    }

    mutating func replaceAll(_ page: [Bonfire_V1_HubPluginToolApproval]) {
        var seen = Set<String>()
        items = page.filter { item in
            item.pending && !item.id.isEmpty && seen.insert(item.id).inserted
        }
    }

    mutating func remove(_ id: String) {
        items.removeAll { $0.id == id }
    }

    static func noticeText(_ items: [Bonfire_V1_HubPluginToolApproval]) -> String? {
        let pending = items.filter(\.pending)
        if pending.isEmpty { return nil }
        if pending.count == 1 {
            let name = pending[0].call.pluginID
            return "Firelink 插件 \(name.isEmpty ? "插件" : name) 要你批准 1 个操作"
        }
        return "Firelink 插件要你批准 \(pending.count) 个操作"
    }

    static func prettyArgs(_ args: [String]) -> String {
        let parsed: [Any] = args.map { raw in
            if let data = raw.data(using: .utf8),
               let obj = try? JSONSerialization.jsonObject(with: data) {
                return obj
            }
            return raw
        }
        if JSONSerialization.isValidJSONObject(parsed),
           let data = try? JSONSerialization.data(withJSONObject: parsed, options: [.prettyPrinted, .sortedKeys]),
           let text = String(data: data, encoding: .utf8) {
            return text
        }
        return "[\n" + args.map { "  \($0)" }.joined(separator: ",\n") + "\n]"
    }
}

nonisolated enum PluginApprovalExpiryReason: Equatable, Sendable {
    case expired
    case changed
}

nonisolated enum PluginApprovalHelper {
    /// Permissions introduced by this install or upgrade (all permissions on install; diff on upgrade).
    static func addedPermissions(_ approval: Bonfire_V1_PluginApproval) -> Set<String> {
        let prev = approval.hasBefore ? Set(approval.before.permissions) : Set<String>()
        return Set(approval.after.permissions.filter { !prev.contains($0) })
    }

    static func isExpired(_ approval: Bonfire_V1_PluginApproval, nowMs: Int64) -> Bool {
        approval.expiresAtMs > 0 && nowMs >= approval.expiresAtMs
    }

    static func shortCommit(_ commit: String) -> String {
        let trimmed = commit.trimmingCharacters(in: .whitespacesAndNewlines)
        if trimmed.isEmpty { return "" }
        return trimmed.count <= 8 ? trimmed : String(trimmed.prefix(8))
    }

    static func shortHash(_ hash: String) -> String {
        let trimmed = hash.trimmingCharacters(in: .whitespacesAndNewlines)
        if trimmed.isEmpty { return "" }
        return trimmed.count <= 16 ? trimmed : String(trimmed.prefix(16))
    }
}

nonisolated struct PluginValidationError: Error, Equatable, LocalizedError {
    let message: String
    var errorDescription: String? { message }
}

nonisolated enum PluginValidation {
    static let maxSecretBytes = 64 * 1024
    static let maxConfigBytes = 16 * 1024
    static let defaultAuditLimit: UInt32 = 50

    private static let pluginIDRegex = try! NSRegularExpression(pattern: "^[a-z0-9][a-z0-9-]{0,31}$")
    private static let commitHexRegex = try! NSRegularExpression(pattern: "^(?:[0-9a-f]{40}|[0-9a-f]{64})$")
    private static let scpURLRegex = try! NSRegularExpression(pattern: "^(?:[A-Za-z0-9_][A-Za-z0-9_.-]*@)?[A-Za-z0-9][A-Za-z0-9.-]*:[^:\\s].*$")
    private static let windowsAbsRegex = try! NSRegularExpression(pattern: "^[A-Za-z]:[\\\\/]")

    private static func matches(_ regex: NSRegularExpression, _ value: String) -> Bool {
        let range = NSRange(value.startIndex..<value.endIndex, in: value)
        return regex.firstMatch(in: value, range: range) != nil
    }

    private static func isAbsolutePath(_ path: String) -> Bool {
        path.hasPrefix("/") || matches(windowsAbsRegex, path)
    }

    /// Matches daemon `pluginstore.Setting.validateValue` (internal/pluginstore/manifest.go).
    static func validateSetting(type: String, raw: String) -> Result<String, PluginValidationError> {
        if raw.contains("\0") {
            return .failure(PluginValidationError(message: "不能包含空字符"))
        }
        if raw.utf8.count > maxConfigBytes {
            return .failure(PluginValidationError(message: "内容太长（最多 16 KB）"))
        }
        switch type {
        case "bool":
            guard raw == "true" || raw == "false" else {
                return .failure(PluginValidationError(message: "只能是 true 或 false"))
            }
            return .success(raw)
        case "int":
            let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
            guard let parsed = Int64(trimmed) else {
                return .failure(PluginValidationError(message: "请填写整数"))
            }
            return .success(String(parsed))
        case "path":
            let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
            guard isAbsolutePath(trimmed) else {
                return .failure(PluginValidationError(message: "请填写绝对路径（以 / 或盘符开头）"))
            }
            return .success(trimmed)
        default:
            return .success(raw)
        }
    }

    /// Validates and encodes a write-only secret to UTF-8 Data.
    /// Callers must call `wipeData(&data)` in a `defer` block after sending (ui-guidelines 6.5).
    static func validateSecret(_ raw: String) -> Result<Data, PluginValidationError> {
        var trimmed = raw
        if trimmed.hasSuffix("\n") { trimmed.removeLast() }
        if trimmed.hasSuffix("\r") { trimmed.removeLast() }
        if trimmed.isEmpty {
            return .failure(PluginValidationError(message: "密钥不能为空"))
        }
        if trimmed.contains("\0") {
            return .failure(PluginValidationError(message: "密钥不能包含空字符"))
        }
        var data = Data(trimmed.utf8)
        if data.isEmpty {
            return .failure(PluginValidationError(message: "密钥不能为空"))
        }
        if data.count > maxSecretBytes {
            wipeData(&data)
            return .failure(PluginValidationError(message: "密钥太长（最多 64 KB）"))
        }
        return .success(data)
    }

    /// Overwrites every byte in `data` with zero and releases its storage (ui-guidelines 6.5).
    static func wipeData(_ data: inout Data) {
        if !data.isEmpty {
            data.resetBytes(in: 0..<data.count)
        }
        data.removeAll(keepingCapacity: false)
    }

    /// Validates a `git` or `dir` source matching daemon `Source.Validated`.
    static func validateSource(_ source: Bonfire_V1_PluginSource) -> String? {
        let name = source.name.trimmingCharacters(in: .whitespacesAndNewlines)
        guard matches(pluginIDRegex, name) else {
            return "来源名只能用小写字母、数字和短横线，且以字母或数字开头（最多 32 字）"
        }
        if source.kind == "dir" {
            let dirPath = source.path.trimmingCharacters(in: .whitespacesAndNewlines)
            guard isAbsolutePath(dirPath) else { return "本机目录来源需要填写绝对路径" }
            if dirPath.count > 4096 { return "目录路径太长" }
            return nil
        }
        let rawURL = source.url.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !rawURL.isEmpty else { return "请填写仓库地址" }
        if rawURL.count > 4096 || rawURL.contains("\r") || rawURL.contains("\n") || rawURL.contains("\0") {
            return "仓库地址格式不对"
        }
        guard isValidGitURL(rawURL) else {
            return "仓库地址需要是 https、ssh 或本机绝对路径，且不含密码或查询参数"
        }
        if source.ref.trimmingCharacters(in: .whitespacesAndNewlines).count > 255 {
            return "分支或标签名太长"
        }
        if source.trust == "pinned" {
            if source.commits.isEmpty { return "固定提交模式至少要填一个完整提交号" }
            if source.commits.count > 256 { return "固定提交最多 256 个" }
            for c in source.commits {
                if !matches(commitHexRegex, c) {
                    return "固定提交号必须是 40 位或 64 位小写十六进制哈希"
                }
            }
        }
        return nil
    }

    private static func isValidGitURL(_ raw: String) -> Bool {
        if isAbsolutePath(raw) { return true }
        if !raw.contains("://") { return matches(scpURLRegex, raw) }
        guard let comps = URLComponents(string: raw),
              comps.query == nil,
              comps.fragment == nil,
              let scheme = comps.scheme?.lowercased(),
              let host = comps.host, !host.isEmpty
        else { return false }
        switch scheme {
        case "https", "http":
            return comps.user == nil && comps.password == nil
        case "ssh":
            return comps.password == nil
        default:
            return false
        }
    }

    static func roleLabel(_ role: String) -> String {
        switch role {
        case "fire_keeper": "Fire Keeper"
        case "keeper": "Smith"
        case "leader": "Leader"
        case "worker": "Worker"
        case "solo": "独行"
        default: role
        }
    }

    static func provideLabel(_ provide: String) -> String {
        switch provide {
        case "agent_tools": "agent 工具"
        case "environment": "环境"
        case "agent": "agent 适配"
        case "ledger_source": "账本数据源"
        case "tools": "命令工具"
        case "ui": "界面"
        case "events": "事件订阅"
        case "notify": "通知"
        default: provide
        }
    }

    static func auditActionLabel(_ action: String) -> String {
        switch action {
        case "state": "查看目录"
        case "available": "查看可用插件"
        case "install": "安装"
        case "upgrade": "升级"
        case "remove": "卸载"
        case "set_config": "修改配置"
        case "set_secret": "设置密钥"
        case "add_source": "添加来源"
        case "remove_source": "移除来源"
        default: action
        }
    }

    static func auditResultLabel(_ result: String) -> String {
        switch result {
        case "ok": "成功"
        case "confirmation_required": "等待确认"
        case "forbidden": "无权限"
        case "unsupported": "不支持"
        case "env_offline": "电脑离线"
        case "not_found": "未找到"
        case "invalid": "参数无效"
        case "expired": "确认已过期"
        case "prompt_changed": "内容已变化"
        case "too_large": "超出大小限制"
        case "rate_limited": "待确认过多"
        case "refused": "已拒绝"
        case "internal": "服务出错"
        default: result
        }
    }

    /// Maps hub/daemon error codes into plain Chinese messages (ui-guidelines 5.4, 6.5).
    static func errorMessage(code: String, message: String) -> String {
        if code == "forbidden", message.localizedCaseInsensitiveContains("tls") {
            return "设置密钥需要客户端与电脑都通过 TLS（HTTPS / WSS）连接 Firelink"
        }
        switch code {
        case "forbidden": return "只有 owner 设备可以管理插件"
        case "unsupported": return "这台电脑不支持远程管理插件（需升级本机 bonfire，且不支持串联 Firelink）"
        case "env_offline": return "这台电脑离线了，连上后再试"
        case "not_found": return "找不到这个插件、来源或配置项"
        case "invalid": return "提交的参数有误，请核对后再试"
        case "expired": return "这次确认已过期或已使用，请重新预览"
        case "prompt_changed": return "插件内容或来源已变化，与刚才预览不一致，请重新预览"
        case "too_large": return "内容超出大小限制"
        case "rate_limited": return "待处理的确认太多，稍后再试"
        case "refused": return "电脑拒绝了这项插件操作，请检查来源或本机配置"
        case "disconnected": return "连不上 Firelink，再试一次"
        case "timeout": return "等待电脑回应超时"
        default: return message.isEmpty ? "操作没完成，再试一次" : message
        }
    }
}

/// Pure paged audit log state (deduplicated descending row IDs).
nonisolated struct PluginAuditPager: Equatable {
    private(set) var entries: [Bonfire_V1_PluginAuditEntry] = []
    private(set) var nextBeforeID: Int64 = 0
    private(set) var loaded = false

    var hasMore: Bool { nextBeforeID > 0 }

    mutating func applyFirst(_ page: Bonfire_V1_PluginAuditPage) {
        var seen = Set<Int64>()
        entries = page.entries.filter { seen.insert($0.id).inserted }
        nextBeforeID = page.nextBeforeID
        loaded = true
    }

    mutating func append(_ page: Bonfire_V1_PluginAuditPage) {
        var seen = Set(entries.map(\.id))
        for e in page.entries where seen.insert(e.id).inserted {
            entries.append(e)
        }
        nextBeforeID = page.nextBeforeID
        loaded = true
    }
}

// MARK: - Live PluginManager (subscribes `plugins` topic + executes PluginRequest RPCs)

struct PluginApprovalSession: Identifiable, Equatable {
    enum Mode: Equatable {
        case install
        case upgrade
    }

    let mode: Mode
    let machineID: String
    let pluginID: String
    let source: String
    let approval: Bonfire_V1_PluginApproval
    var initialExpiredReason: PluginApprovalExpiryReason? = nil

    var id: String { "\(mode)-\(machineID)-\(pluginID)-\(approval.token)" }
}

enum PluginChangeOutcome {
    case done
    case approval(Bonfire_V1_PluginApproval)
    case expired(PluginApprovalExpiryReason, String)
    case failed(String)
}

@Observable
final class PluginManager {
    private(set) var catalog = PluginCatalogState()
    private(set) var audit = PluginAuditPager()
    private(set) var loadingAudit = false
    private(set) var loadingMoreAudit = false
    private(set) var auditError: String?

    @ObservationIgnored let hub: Hub
    @ObservationIgnored private var subscribed = false
    private static let pluginTimeout: Duration = .seconds(60)
    private static let maybeDoneText = "可能已经生效了，先看插件列表或审计记录"

    final class Following {
        private let task: Task<Void, Never>
        init(_ manager: PluginManager) {
            task = Task { await manager.run() }
        }
        deinit { task.cancel() }
    }

    init(hub: Hub) {
        self.hub = hub
        #if DEBUG
        if hub.demo {
            loadDemo()
        }
        #endif
    }

    func run() async {
        #if DEBUG
        if hub.demo {
            loadDemo()
            return
        }
        #endif
        let events = hub.link.events()
        let statuses = hub.link.statuses()
        let statusTask = Task { [weak self] in
            var wasOnline = false
            for await st in statuses {
                guard let self, !Task.isCancelled else { return }
                if st.isOnline {
                    if !wasOnline {
                        await self.subscribePlugins()
                        await self.loadAuditFirst()
                    }
                    wasOnline = true
                } else {
                    wasOnline = false
                }
            }
        }
        let eventTask = Task { [weak self] in
            for await env in events {
                guard let self, !Task.isCancelled else { return }
                if case .pluginState(let state) = env.body {
                    self.catalog.apply(state)
                }
            }
        }
        await withTaskCancellationHandler {
            await statusTask.value
            eventTask.cancel()
        } onCancel: {
            statusTask.cancel()
            eventTask.cancel()
            Task { @MainActor [weak self] in self?.unsubscribePlugins() }
        }
    }

    private func subscribePlugins() async {
        guard hub.canManagePlugins else { return }
        subscribed = true
        do {
            _ = try await hub.link.call(.with { $0.subscribe = .with { $0.topic = "plugins" } })
        } catch {
            // Reconnects will resubscribe automatically.
        }
    }

    private func unsubscribePlugins() {
        guard subscribed else { return }
        subscribed = false
        #if DEBUG
        if hub.demo { return }
        #endif
        hub.link.send(.with { $0.unsubscribe = .with { $0.topic = "plugins" } })
    }

    func refreshState(machineID: String) async -> String? {
        #if DEBUG
        if hub.demo {
            loadDemo()
            return nil
        }
        #endif
        do {
            let reply = try await hub.link.call(.with {
                $0.pluginRequest = .with {
                    PluginAccess.fillTarget(&$0, machineID: machineID)
                    $0.state = Bonfire_V1_PluginGetState()
                }
            }, timeout: Self.pluginTimeout)
            if case .pluginState(let st) = reply.body {
                catalog.apply(st)
            }
            return nil
        } catch {
            return formatError(error, mutates: false)
        }
    }

    func listAvailable(machineID: String, source: String) async -> Result<[Bonfire_V1_PluginManifest], PluginValidationError> {
        #if DEBUG
        if hub.demo {
            return hub.demoPlugins.listAvailable(machineID: machineID, source: source)
        }
        #endif
        do {
            let reply = try await hub.link.call(.with {
                $0.pluginRequest = .with {
                    PluginAccess.fillTarget(&$0, machineID: machineID)
                    $0.available = .with { $0.source = source }
                }
            }, timeout: Self.pluginTimeout)
            guard case .pluginReply(let pr) = reply.body, case .available(let avail)? = pr.result else {
                return .failure(PluginValidationError(message: "Firelink 返回的数据格式不对"))
            }
            return .success(avail.plugins)
        } catch {
            return .failure(PluginValidationError(message: formatError(error, mutates: false)))
        }
    }

    func install(machineID: String, pluginID: String, source: String, token: String = "") async -> PluginChangeOutcome {
        #if DEBUG
        if hub.demo {
            let out = hub.demoPlugins.install(machineID: machineID, pluginID: pluginID, source: source, token: token)
            loadDemo()
            return out
        }
        #endif
        do {
            let reply = try await hub.link.call(.with {
                $0.pluginRequest = .with {
                    PluginAccess.fillTarget(&$0, machineID: machineID)
                    $0.install = .with {
                        $0.pluginID = pluginID
                        $0.source = source
                        $0.confirmationToken = token
                    }
                }
            }, timeout: Self.pluginTimeout)
            guard case .pluginReply(let pr) = reply.body else {
                return .failed("Firelink 返回的数据格式不对")
            }
            if case .approval(let approval)? = pr.result {
                return .approval(approval)
            }
            return .done
        } catch let e as HubError {
            if e.code == "expired" { return .expired(.expired, PluginValidation.errorMessage(code: e.code, message: e.message)) }
            if e.code == "prompt_changed" { return .expired(.changed, PluginValidation.errorMessage(code: e.code, message: e.message)) }
            return .failed(formatError(e, mutates: !token.isEmpty))
        } catch {
            return .failed(formatError(error, mutates: !token.isEmpty))
        }
    }

    func upgrade(machineID: String, pluginID: String, token: String = "") async -> PluginChangeOutcome {
        #if DEBUG
        if hub.demo {
            let out = hub.demoPlugins.upgrade(machineID: machineID, pluginID: pluginID, token: token)
            loadDemo()
            return out
        }
        #endif
        do {
            let reply = try await hub.link.call(.with {
                $0.pluginRequest = .with {
                    PluginAccess.fillTarget(&$0, machineID: machineID)
                    $0.upgrade = .with {
                        $0.pluginID = pluginID
                        $0.confirmationToken = token
                    }
                }
            }, timeout: Self.pluginTimeout)
            guard case .pluginReply(let pr) = reply.body else {
                return .failed("Firelink 返回的数据格式不对")
            }
            if case .approval(let approval)? = pr.result {
                return .approval(approval)
            }
            return .done
        } catch let e as HubError {
            if e.code == "expired" { return .expired(.expired, PluginValidation.errorMessage(code: e.code, message: e.message)) }
            if e.code == "prompt_changed" { return .expired(.changed, PluginValidation.errorMessage(code: e.code, message: e.message)) }
            return .failed(formatError(e, mutates: true))
        } catch {
            return .failed(formatError(error, mutates: true))
        }
    }

    func remove(machineID: String, pluginID: String, purge: Bool) async -> String? {
        #if DEBUG
        if hub.demo {
            let err = hub.demoPlugins.remove(machineID: machineID, pluginID: pluginID, purge: purge)
            loadDemo()
            return err
        }
        #endif
        do {
            _ = try await hub.link.call(.with {
                $0.pluginRequest = .with {
                    PluginAccess.fillTarget(&$0, machineID: machineID)
                    $0.remove = .with { $0.pluginID = pluginID; $0.purge = purge }
                }
            }, timeout: Self.pluginTimeout)
            return nil
        } catch {
            return formatError(error, mutates: true)
        }
    }

    func setConfig(machineID: String, pluginID: String, name: String, value: String) async -> String? {
        #if DEBUG
        if hub.demo {
            let err = hub.demoPlugins.setConfig(machineID: machineID, pluginID: pluginID, name: name, value: value)
            loadDemo()
            return err
        }
        #endif
        do {
            _ = try await hub.link.call(.with {
                $0.pluginRequest = .with {
                    PluginAccess.fillTarget(&$0, machineID: machineID)
                    $0.setConfig = .with { $0.pluginID = pluginID; $0.name = name; $0.value = value }
                }
            }, timeout: Self.pluginTimeout)
            return nil
        } catch {
            return formatError(error, mutates: true)
        }
    }

    /// Sends a write-only secret over the existing hub connection, wiping the UTF-8 buffer
    /// immediately after sending and never logging the value (ui-guidelines 6.5).
    func setSecret(machineID: String, pluginID: String, name: String, rawSecret: String) async -> String? {
        var bytes: Data
        switch PluginValidation.validateSecret(rawSecret) {
        case .success(let data):
            bytes = data
        case .failure(let err):
            return err.message
        }
        defer { PluginValidation.wipeData(&bytes) }

        #if DEBUG
        if hub.demo {
            let err = hub.demoPlugins.setSecret(machineID: machineID, pluginID: pluginID, name: name, hasBytes: !bytes.isEmpty)
            loadDemo()
            return err
        }
        #endif
        do {
            _ = try await hub.link.call(.with {
                $0.pluginRequest = .with {
                    PluginAccess.fillTarget(&$0, machineID: machineID)
                    $0.setSecret = .with {
                        $0.pluginID = pluginID
                        $0.name = name
                        $0.value = bytes
                    }
                }
            }, timeout: Self.pluginTimeout)
            return nil
        } catch {
            return formatError(error, mutates: true)
        }
    }

    func addSource(machineID: String, source: Bonfire_V1_PluginSource) async -> String? {
        if let err = PluginValidation.validateSource(source) { return err }
        #if DEBUG
        if hub.demo {
            let err = hub.demoPlugins.addSource(machineID: machineID, source: source)
            loadDemo()
            return err
        }
        #endif
        do {
            _ = try await hub.link.call(.with {
                $0.pluginRequest = .with {
                    PluginAccess.fillTarget(&$0, machineID: machineID)
                    $0.addSource = .with { $0.source = source }
                }
            }, timeout: Self.pluginTimeout)
            return nil
        } catch {
            return formatError(error, mutates: true)
        }
    }

    func removeSource(machineID: String, source: String) async -> String? {
        #if DEBUG
        if hub.demo {
            let err = hub.demoPlugins.removeSource(machineID: machineID, source: source)
            loadDemo()
            return err
        }
        #endif
        do {
            _ = try await hub.link.call(.with {
                $0.pluginRequest = .with {
                    PluginAccess.fillTarget(&$0, machineID: machineID)
                    $0.removeSource = .with { $0.source = source }
                }
            }, timeout: Self.pluginTimeout)
            return nil
        } catch {
            return formatError(error, mutates: true)
        }
    }

    func loadAuditFirst() async {
        #if DEBUG
        if hub.demo {
            let page = hub.demoPlugins.auditPage(beforeID: 0, limit: 5)
            audit.applyFirst(page)
            auditError = nil
            return
        }
        #endif
        loadingAudit = true
        auditError = nil
        defer { loadingAudit = false }
        do {
            let reply = try await hub.link.call(.with {
                $0.pluginAudit = .with { $0.beforeID = 0; $0.limit = PluginValidation.defaultAuditLimit }
            }, timeout: Self.pluginTimeout)
            if case .pluginAuditPage(let page) = reply.body {
                audit.applyFirst(page)
            }
        } catch {
            auditError = formatError(error, mutates: false)
        }
    }

    func loadAuditMore() async {
        guard !loadingMoreAudit, audit.hasMore else { return }
        #if DEBUG
        if hub.demo {
            let page = hub.demoPlugins.auditPage(beforeID: audit.nextBeforeID, limit: 5)
            audit.append(page)
            return
        }
        #endif
        loadingMoreAudit = true
        auditError = nil
        defer { loadingMoreAudit = false }
        do {
            let reply = try await hub.link.call(.with {
                $0.pluginAudit = .with { $0.beforeID = audit.nextBeforeID; $0.limit = PluginValidation.defaultAuditLimit }
            }, timeout: Self.pluginTimeout)
            if case .pluginAuditPage(let page) = reply.body {
                audit.append(page)
            }
        } catch {
            auditError = formatError(error, mutates: false)
        }
    }

    private func formatError(_ error: Error, mutates: Bool) -> String {
        if let e = error as? HubError {
            if mutates && (e.detail?.inFlight == true || e.code == "timeout") {
                return Self.maybeDoneText
            }
            return PluginValidation.errorMessage(code: e.code, message: e.message)
        }
        return plainReason(error) ?? "操作没完成，再试一次"
    }

    #if DEBUG
    private func loadDemo() {
        for state in hub.demoPlugins.allStates() {
            catalog.apply(state)
        }
        let page = hub.demoPlugins.auditPage(beforeID: 0, limit: 5)
        audit.applyFirst(page)
    }
    #endif
}

// MARK: - Debug placeholder store (CLAUDE.md: placeholder names only)

#if DEBUG
final class DemoPluginStore {
    private var states: [String: Bonfire_V1_PluginState] = [:]
    private var auditEntries: [Bonfire_V1_PluginAuditEntry] = []
    private var pendingTokens: [String: Bonfire_V1_PluginApproval] = [:]
    private var pendingTools: [Bonfire_V1_HubPluginToolApproval] = []
    private var seq: UInt64 = 10

    init() {
        let now = nowMs()
        let emptyMode = ProcessInfo.processInfo.environment["BONFIRE_DEMO_PLUGINS"] == "empty"

        if emptyMode {
            states["my-mac"] = .with {
                $0.machineID = "my-mac"
                $0.revision = 1
                $0.online = true
                $0.supported = true
            }
            states["my-pc"] = .with {
                $0.machineID = "my-pc"
                $0.revision = 1
                $0.online = false
                $0.supported = true
            }
            states[PluginAccess.hubKey] = .with {
                $0.hub = true
                $0.revision = 1
                $0.online = true
                $0.supported = true
            }
        } else {
            states["my-mac"] = .with {
                $0.machineID = "my-mac"
                $0.revision = 4
                $0.online = true
                $0.supported = true
                $0.problems = ["有 1 个插件存在配置或密钥问题"]
                $0.sources = [
                    .with {
                        $0.name = "internal"
                        $0.kind = "git"
                        $0.url = "https://git.example.com/acme/bonfire-extensions.git"
                        $0.ref = "main"
                        $0.trust = "ask"
                    },
                    .with {
                        $0.name = "local-dev"
                        $0.kind = "dir"
                        $0.path = "/home/me/dev-plugins"
                        $0.trust = "ask"
                    },
                ]
                $0.installed = [
                    .with {
                        $0.manifest = .with {
                            $0.pluginID = "work-im"
                            $0.version = "0.2.0"
                            $0.source = "internal"
                            $0.commit = "a1b2c3d4e5f678901234567890abcdef12345678"
                            $0.provides = ["agent_tools"]
                            $0.permissions = ["fleet.read", "network:im.example.com"]
                            $0.mcpServers = [.with { $0.name = "work-im"; $0.roles = ["fire_keeper"] }]
                            $0.description_p = "把工作 IM 接给 Fire Keeper 的 MCP 服务"
                        }
                        $0.config = [
                            .with { $0.name = "client_dir"; $0.type = "path"; $0.description_p = "本机工作 IM 客户端插件目录"; $0.value = "/home/me/work-im-client" },
                            .with { $0.name = "workspace_tag"; $0.type = "string"; $0.description_p = "同步消息时附带的工作区标签"; $0.defaultValue = "default"; $0.value = "ops" },
                            .with { $0.name = "include_threads"; $0.type = "bool"; $0.description_p = "拉取对话时是否包含子讨论串"; $0.defaultValue = "true"; $0.value = "true" },
                            .with { $0.name = "poll_interval_sec"; $0.type = "int"; $0.description_p = "轮询新消息间隔（秒）"; $0.defaultValue = "30"; $0.value = "60" },
                        ]
                        $0.secrets = [
                            .with { $0.name = "AGENT_TOKEN"; $0.description_p = "客户端给 agent 用的访问令牌"; $0.set = true },
                            .with { $0.name = "WEBHOOK_SIGNING_KEY"; $0.description_p = "校验回调签名的密钥"; $0.set = false },
                        ]
                        $0.problems = ["缺少必填密钥 WEBHOOK_SIGNING_KEY", "来源 internal 上次同步超时，请检查网络连接"]
                    },
                    .with {
                        $0.manifest = .with {
                            $0.pluginID = "calendar-brief"
                            $0.version = "0.3.1"
                            $0.source = "internal"
                            $0.commit = "9876543210fedcba0123456789abcdef87654321"
                            $0.provides = ["tools", "ui"]
                            $0.permissions = ["device.calendar.read"]
                            $0.description_p = "汇总当日会议与日程提醒"
                        }
                        $0.config = [
                            .with { $0.name = "lookahead_days"; $0.type = "int"; $0.description_p = "提前查看几天内的日程"; $0.defaultValue = "2"; $0.value = "3" },
                        ]
                    },
                ]
            }
            states["my-pc"] = .with {
                $0.machineID = "my-pc"
                $0.revision = 2
                $0.online = false
                $0.supported = true
            }
            states["legacy-box"] = .with {
                $0.machineID = "legacy-box"
                $0.revision = 1
                $0.online = true
                $0.supported = false
            }
            states[PluginAccess.hubKey] = .with {
                $0.hub = true
                $0.revision = 2
                $0.online = true
                $0.supported = true
                $0.sources = [
                    .with {
                        $0.name = "internal"
                        $0.kind = "git"
                        $0.url = "https://git.example.com/acme/bonfire-extensions.git"
                        $0.ref = "main"
                        $0.trust = "ask"
                    },
                ]
                $0.installed = [
                    .with {
                        $0.manifest = .with {
                            $0.pluginID = "hub-echo"
                            $0.version = "0.1.0"
                            $0.source = "internal"
                            $0.commit = "0123456789abcdef0123456789abcdef01234567"
                            $0.provides = ["agent_tools"]
                            $0.permissions = ["fleet.read"]
                            $0.description_p = "Firelink 上的示例工具插件"
                        }
                        $0.secrets = [
                            .with { $0.name = "ECHO_TOKEN"; $0.description_p = "调用回声接口的密钥"; $0.set = false },
                        ]
                    },
                ]
            }
            pendingTools = [Self.sampleToolApproval()]
        }

        if emptyMode {
            auditEntries = []
        } else {
            auditEntries = [
                .with { $0.id = 108; $0.tsMs = now - 12 * 60_000; $0.deviceID = "owner-iphone"; $0.machineID = "my-mac"; $0.pluginID = "work-im"; $0.action = "set_secret"; $0.result = "ok" },
                .with { $0.id = 107; $0.tsMs = now - 26 * 60_000; $0.deviceID = "owner-iphone"; $0.machineID = "my-mac"; $0.pluginID = "work-im"; $0.action = "set_config"; $0.result = "ok" },
                .with { $0.id = 106; $0.tsMs = now - 45 * 60_000; $0.deviceID = "owner-web"; $0.machineID = "my-mac"; $0.pluginID = "work-im"; $0.action = "install"; $0.result = "ok" },
                .with { $0.id = 105; $0.tsMs = now - 46 * 60_000; $0.deviceID = "owner-web"; $0.machineID = "my-mac"; $0.pluginID = "work-im"; $0.action = "install"; $0.result = "confirmation_required" },
                .with { $0.id = 104; $0.tsMs = now - 180 * 60_000; $0.deviceID = "owner-web"; $0.machineID = "my-mac"; $0.action = "add_source"; $0.result = "ok" },
                .with { $0.id = 103; $0.tsMs = now - 360 * 60_000; $0.deviceID = "owner-mac"; $0.machineID = "my-mac"; $0.pluginID = "calendar-brief"; $0.action = "upgrade"; $0.result = "ok" },
                .with { $0.id = 102; $0.tsMs = now - 720 * 60_000; $0.deviceID = "owner-mac"; $0.machineID = "my-pc"; $0.action = "state"; $0.result = "env_offline" },
                .with { $0.id = 101; $0.tsMs = now - 1080 * 60_000; $0.deviceID = "owner-web"; $0.hub = true; $0.pluginID = "hub-echo"; $0.action = "set_secret"; $0.result = "ok" },
            ]
        }
    }

    func pendingToolApprovals() -> [Bonfire_V1_HubPluginToolApproval] { pendingTools }

    func decideTool(id: String, approve: Bool) -> String? {
        let mode = ProcessInfo.processInfo.environment["BONFIRE_DEMO_PLUGIN_DECIDE"] ?? ""
        pendingTools.removeAll { $0.id == id }
        if mode == "lost" { return "已在别的设备上处理" }
        _ = approve
        return nil
    }

    static func sampleToolApproval() -> Bonfire_V1_HubPluginToolApproval {
        .with {
            $0.id = "appr-1"
            $0.pending = true
            $0.expiresAtMs = nowMs() + 120_000
            $0.call = .with {
                $0.pluginID = "hub-echo"
                $0.command = "echo"
                $0.args = [#"{"text":"hello from Fire Keeper","n":2}"#]
                $0.session = .with { $0.machineID = "my-mac"; $0.envID = "native"; $0.sessionID = "claude:super" }
            }
        }
    }

    static func sampleInstallApproval(expired: Bool = false) -> Bonfire_V1_PluginApproval {
        let now = nowMs()
        return .with {
            $0.token = "ABCDEFGHIJKLMNOPQRSTUVWXYZ"
            $0.expiresAtMs = expired ? now - 30_000 : now + 120_000
            $0.after = .with {
                $0.pluginID = "ops-alerts"
                $0.version = "0.4.0"
                $0.source = "internal"
                $0.commit = "deadbeef1234567890abcdef1234567890abcdef"
                $0.provides = ["agent_tools", "notify"]
                $0.permissions = ["fleet.read", "notify", "network:alerts.example.com"]
                $0.mcpServers = [.with { $0.name = "ops-alerts"; $0.roles = ["fire_keeper", "keeper"] }]
                $0.description_p = "把线上告警摘要同步到 Fire Keeper 与项目 Smith"
            }
            $0.manifestSha256 = "11223344556677889900aabbccddeeff11223344556677889900aabbccddeeff"
            $0.packageSha256 = "ffeeddccbbaa00998877665544332211ffeeddccbbaa00998877665544332211"
        }
    }

    static func sampleUpgradeApproval(expired: Bool = false) -> Bonfire_V1_PluginApproval {
        let now = nowMs()
        return .with {
            $0.token = "ZYXWVUTSRQPONMLKJIHGFEDCBA"
            $0.expiresAtMs = expired ? now - 30_000 : now + 120_000
            $0.before = .with {
                $0.pluginID = "work-im"
                $0.version = "0.2.0"
                $0.source = "internal"
                $0.commit = "a1b2c3d4e5f678901234567890abcdef12345678"
                $0.provides = ["agent_tools"]
                $0.permissions = ["fleet.read", "network:im.example.com"]
                $0.mcpServers = [.with { $0.name = "work-im"; $0.roles = ["fire_keeper"] }]
            }
            $0.after = .with {
                $0.pluginID = "work-im"
                $0.version = "0.3.0"
                $0.source = "internal"
                $0.commit = "f0e1d2c3b4a5968778695a4b3c2d1e0f12345678"
                $0.provides = ["agent_tools", "notify"]
                $0.permissions = ["fleet.read", "network:im.example.com", "notify", "ledger.write"]
                $0.mcpServers = [.with { $0.name = "work-im"; $0.roles = ["fire_keeper", "keeper"] }]
            }
            $0.manifestSha256 = "aaaa1111bbbb2222cccc3333dddd4444eeee5555ffff6666aaaa1111bbbb2222"
            $0.packageSha256 = "9999888877776666555544443333222211110000aaaabbbbccccddddeeeeffff"
        }
    }

    func allStates() -> [Bonfire_V1_PluginState] { Array(states.values) }

    func listAvailable(machineID: String, source: String) -> Result<[Bonfire_V1_PluginManifest], PluginValidationError> {
        guard let st = states[machineID], st.online, st.supported else {
            return .failure(PluginValidationError(message: PluginValidation.errorMessage(code: "env_offline", message: "")))
        }
        if source == "local-dev" {
            return .success([
                .with {
                    $0.pluginID = "sandbox-tool"
                    $0.version = "0.1.0"
                    $0.source = "local-dev"
                    $0.provides = ["tools"]
                    $0.permissions = ["fleet.read"]
                    $0.description_p = "本机开发中的工具插件"
                },
            ])
        }
        return .success([
            Self.sampleInstallApproval().after,
            .with {
                $0.pluginID = "work-im"
                $0.version = "0.2.0"
                $0.source = source
                $0.commit = "a1b2c3d4e5f678901234567890abcdef12345678"
                $0.provides = ["agent_tools"]
                $0.mcpServers = [.with { $0.name = "work-im"; $0.roles = ["fire_keeper"] }]
                $0.description_p = "把工作 IM 接给 Fire Keeper 的 MCP 服务"
            },
        ])
    }

    func install(machineID: String, pluginID: String, source: String, token: String) -> PluginChangeOutcome {
        if token.isEmpty {
            seq += 1
            var approval = Self.sampleInstallApproval()
            approval.token = "DEMOPLUGINTOKEN\(String(format: "%011llu", seq))"
            approval.after.pluginID = pluginID
            approval.after.source = source
            pendingTokens[approval.token] = approval
            appendAudit(machineID: machineID, pluginID: pluginID, action: "install", result: "confirmation_required")
            return .approval(approval)
        }
        guard let approved = pendingTokens.removeValue(forKey: token) else {
            return .expired(.expired, PluginValidation.errorMessage(code: "expired", message: ""))
        }
        if var st = states[machineID] {
            st.revision += 1
            if !st.installed.contains(where: { $0.manifest.pluginID == pluginID }) {
                st.installed.append(.with {
                    $0.manifest = approved.after
                    $0.config = [.with { $0.name = "endpoint"; $0.type = "string"; $0.description_p = "服务端点地址"; $0.defaultValue = "https://alerts.example.com" }]
                    $0.secrets = [.with { $0.name = "API_KEY"; $0.description_p = "服务调用密钥"; $0.set = false }]
                })
            }
            states[machineID] = st
        }
        appendAudit(machineID: machineID, pluginID: pluginID, action: "install", result: "ok")
        return .done
    }

    func upgrade(machineID: String, pluginID: String, token: String) -> PluginChangeOutcome {
        if pluginID == "work-im", token.isEmpty {
            seq += 1
            var approval = Self.sampleUpgradeApproval()
            approval.token = "DEMOUPGRADETOKN\(String(format: "%011llu", seq))"
            pendingTokens[approval.token] = approval
            appendAudit(machineID: machineID, pluginID: pluginID, action: "upgrade", result: "confirmation_required")
            return .approval(approval)
        }
        if !token.isEmpty {
            guard let approved = pendingTokens.removeValue(forKey: token) else {
                return .expired(.expired, PluginValidation.errorMessage(code: "expired", message: ""))
            }
            if var st = states[machineID], let idx = st.installed.firstIndex(where: { $0.manifest.pluginID == pluginID }) {
                st.revision += 1
                st.installed[idx].manifest = approved.after
                states[machineID] = st
            }
            appendAudit(machineID: machineID, pluginID: pluginID, action: "upgrade", result: "ok")
            return .done
        }
        if var st = states[machineID], let idx = st.installed.firstIndex(where: { $0.manifest.pluginID == pluginID }) {
            st.revision += 1
            st.installed[idx].manifest.version = "0.3.2"
            states[machineID] = st
        }
        appendAudit(machineID: machineID, pluginID: pluginID, action: "upgrade", result: "ok")
        return .done
    }

    func remove(machineID: String, pluginID: String, purge: Bool) -> String? {
        if var st = states[machineID] {
            st.revision += 1
            st.installed.removeAll { $0.manifest.pluginID == pluginID }
            states[machineID] = st
        }
        appendAudit(machineID: machineID, pluginID: pluginID, action: "remove", result: "ok")
        return nil
    }

    func setConfig(machineID: String, pluginID: String, name: String, value: String) -> String? {
        if var st = states[machineID],
           let pi = st.installed.firstIndex(where: { $0.manifest.pluginID == pluginID }),
           let ci = st.installed[pi].config.firstIndex(where: { $0.name == name })
        {
            st.revision += 1
            st.installed[pi].config[ci].value = value
            states[machineID] = st
        }
        appendAudit(machineID: machineID, pluginID: pluginID, action: "set_config", result: "ok")
        return nil
    }

    func setSecret(machineID: String, pluginID: String, name: String, hasBytes: Bool) -> String? {
        guard hasBytes else { return "密钥不能为空" }
        if ProcessInfo.processInfo.environment["BONFIRE_DEMO_PLUGINS"] == "secret-tls" {
            appendAudit(machineID: machineID, pluginID: pluginID, action: "set_secret", result: "forbidden")
            return PluginValidation.errorMessage(code: "forbidden", message: "both plugin secret connections must use TLS")
        }
        if var st = states[machineID],
           let pi = st.installed.firstIndex(where: { $0.manifest.pluginID == pluginID }),
           let si = st.installed[pi].secrets.firstIndex(where: { $0.name == name })
        {
            st.revision += 1
            st.installed[pi].secrets[si].set = true
            st.installed[pi].problems.removeAll { $0.contains(name) }
            states[machineID] = st
        }
        appendAudit(machineID: machineID, pluginID: pluginID, action: "set_secret", result: "ok")
        return nil
    }

    func addSource(machineID: String, source: Bonfire_V1_PluginSource) -> String? {
        if var st = states[machineID] {
            st.revision += 1
            st.sources.removeAll { $0.name == source.name }
            st.sources.append(source)
            states[machineID] = st
        }
        appendAudit(machineID: machineID, pluginID: "", action: "add_source", result: "ok")
        return nil
    }

    func removeSource(machineID: String, source: String) -> String? {
        if var st = states[machineID] {
            st.revision += 1
            st.sources.removeAll { $0.name == source }
            states[machineID] = st
        }
        appendAudit(machineID: machineID, pluginID: "", action: "remove_source", result: "ok")
        return nil
    }

    func auditPage(beforeID: Int64, limit: Int) -> Bonfire_V1_PluginAuditPage {
        let filtered = beforeID > 0 ? auditEntries.filter { $0.id < beforeID } : auditEntries
        let slice = Array(filtered.prefix(limit))
        let next: Int64 = filtered.count > limit ? (slice.last?.id ?? 0) : 0
        return .with {
            $0.entries = slice
            $0.nextBeforeID = next
        }
    }

    private func appendAudit(machineID: String, pluginID: String, action: String, result: String) {
        let nextID = (auditEntries.first?.id ?? 100) + 1
        auditEntries.insert(.with {
            $0.id = nextID
            $0.tsMs = nowMs()
            $0.deviceID = "owner-iphone"
            if machineID == PluginAccess.hubKey {
                $0.hub = true
            } else {
                $0.machineID = machineID
            }
            $0.pluginID = pluginID
            $0.action = action
            $0.result = result
        }, at: 0)
    }
}
#endif
