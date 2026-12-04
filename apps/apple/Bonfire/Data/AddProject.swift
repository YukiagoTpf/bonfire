import Foundation

/// An online environment eligible to add a project from (`Env.caps` contains `"folders"`,
/// docs/protocol.md §5.9, docs/ledger.md §2).
struct AddProjectPlace: Identifiable, Hashable {
    let hubId: String
    let machineId: String
    let envId: String
    let label: String
    let lastActiveMs: Int64

    var id: String { "\(hubId)|\(machineId)/\(envId)" }
}

/// Pure filter and sort for eligible add-project environments (tested directly in BonfireTests).
/// Clients check only `"folders"` in `Env.caps` regardless of `hostKind`, and require the hub
/// to be online, owner-owned, and advertising `add_project`.
func eligibleAddProjectPlaces(
    hubId: String,
    isOnline: Bool,
    role: String,
    hasAddProject: Bool,
    fleet: Fleet,
    showsMachine: (String) -> Bool = { _ in true }
) -> [AddProjectPlace] {
    guard isOnline, role == "owner", hasAddProject else { return [] }
    return fleet.envs.values
        .filter { env in
            guard env.status == .online, env.caps.contains("folders") else { return false }
            guard showsMachine(env.machineID) else { return false }
            if let machine = fleet.machines[env.machineID], !machine.online { return false }
            return true
        }
        .map { env in
            let machineName = fleet.machines[env.machineID]?.name.trimmingCharacters(in: .whitespaces)
            let host = (machineName?.isEmpty == false ? machineName! : env.machineID)
            let label: String
            if env.envID == "native" {
                label = host
            } else if !env.name.isEmpty {
                label = "\(host) · \(env.name)"
            } else {
                label = "\(host) · \(env.envID)"
            }
            let lastActiveMs = fleet.sessions.values
                .filter { $0.ref.machineID == env.machineID && $0.ref.envID == env.envID }
                .map(\.updatedAtMs)
                .max() ?? 0
            return AddProjectPlace(
                hubId: hubId,
                machineId: env.machineID,
                envId: env.envID,
                label: label,
                lastActiveMs: lastActiveMs
            )
        }
        .sorted { a, b in
            if a.lastActiveMs != b.lastActiveMs { return a.lastActiveMs > b.lastActiveMs }
            let aNative = a.envId == "native"
            let bNative = b.envId == "native"
            if aNative != bNative { return aNative }
            let cmp = a.label.localizedStandardCompare(b.label)
            if cmp != .orderedSame { return cmp == .orderedAscending }
            return a.envId < b.envId
        }
}

/// Path-vs-query detection and subfolder drilling helpers for the 「添加项目」 field.
enum AddProjectQuery {
    /// Text starting with `/`, `~`, `\\`, or a Windows drive letter (`C:`) is treated as a path
    /// for subfolder completion; everything else filters suggestions.
    static func isPath(_ raw: String) -> Bool {
        let s = raw.trimmingCharacters(in: .whitespaces)
        guard !s.isEmpty else { return false }
        if s.hasPrefix("/") || s.hasPrefix("~") || s.hasPrefix("\\") { return true }
        var chars = s.makeIterator()
        guard let first = chars.next(), let second = chars.next() else { return false }
        return first.isASCII && first.isLetter && second == ":"
    }

    /// Appends the matching separator to drill into a folder's children.
    static func drillPath(_ path: String) -> String {
        let trimmed = path.trimmingCharacters(in: .whitespaces)
        guard !trimmed.isEmpty else { return "" }
        if trimmed.hasSuffix("/") || trimmed.hasSuffix("\\") { return trimmed }
        let isWindows = trimmed.contains("\\") || {
            var it = trimmed.makeIterator()
            guard let f = it.next(), let s = it.next() else { return false }
            return f.isASCII && f.isLetter && s == ":"
        }()
        return trimmed + (isWindows ? "\\" : "/")
    }
}

/// Formatting, grouping, and error-mapping helpers for the 「添加项目」 sheet.
enum AddProjectDisplay {
    enum SuggestionGroupKind: String, CaseIterable {
        case running
        case workspace
        case recent
        case scan

        var title: String {
            switch self {
            case .running: "在跑的 agent"
            case .workspace: "herdr 工作区"
            case .recent: "最近"
            case .scan: "其他检出"
            }
        }
    }

    struct SuggestionGroup: Identifiable, Equatable {
        let kind: SuggestionGroupKind
        let folders: [Bonfire_V1_FolderEntry]
        var id: String { kind.rawValue }
        var title: String { kind.title }
    }

    /// Replaces the environment's home folder prefix with `~` on a path boundary.
    static func tildePath(_ path: String, home: String) -> String {
        let cleanHome = home.count > 1 && (home.hasSuffix("/") || home.hasSuffix("\\"))
            ? String(home.dropLast())
            : home
        guard !cleanHome.isEmpty else { return path }
        if path == cleanHome { return "~" }
        if path.hasPrefix(cleanHome + "/") || path.hasPrefix(cleanHome + "\\") {
            return "~" + path.dropFirst(cleanHome.count)
        }
        return path
    }

    /// Groups suggestions in the fixed v2 order, omitting empty groups.
    static func groupSuggestions(_ folders: [Bonfire_V1_FolderEntry]) -> [SuggestionGroup] {
        var buckets: [SuggestionGroupKind: [Bonfire_V1_FolderEntry]] = [:]
        for entry in folders {
            let kind = SuggestionGroupKind(rawValue: entry.source) ?? .scan
            buckets[kind, default: []].append(entry)
        }
        return SuggestionGroupKind.allCases.compactMap { kind in
            guard let list = buckets[kind], !list.isEmpty else { return nil }
            return SuggestionGroup(kind: kind, folders: list)
        }
    }

    /// Remotes that appear in existing projects or multiple times in the offered folders,
    /// used to display 「同一仓库的另一个检出」 on unadded duplicate checkouts.
    static func duplicateRemotes(
        in folders: [Bonfire_V1_FolderEntry],
        existingProjects: [HubProject]
    ) -> Set<String> {
        var existing = Set<String>()
        for p in existingProjects where !p.remote.isEmpty {
            existing.insert(p.remote)
        }
        var counts: [String: Int] = [:]
        for f in folders where !f.remote.isEmpty {
            counts[f.remote, default: 0] += 1
        }
        var dupes = existing
        for (remote, count) in counts where count > 1 {
            dupes.insert(remote)
        }
        return dupes
    }

    /// Summary line under the selected folder before adding.
    static func folderSummary(_ entry: Bonfire_V1_FolderEntry) -> String {
        guard entry.git else { return "不是 git 仓库，按文件夹名建项目" }
        return ["git 检出", entry.branch, entry.remote]
            .filter { !$0.isEmpty }
            .joined(separator: " · ")
    }

    /// Maps hub/link errors for `AddProject` per spec.
    static func errorMessage(_ error: Error) -> (text: String, maybeDone: Bool) {
        guard let e = error as? HubError else {
            return ("没加成：\(plainReason(error) ?? "再试一次")", false)
        }
        if e.inFlight || e.code == "timeout" {
            return ("可能已经加上了，请看看项目列表", true)
        }
        switch e.code {
        case "not_found":
            return ("找不到这个文件夹", false)
        case "forbidden":
            return ("这台电脑的设置不允许用这个文件夹", false)
        case "env_offline":
            return ("这台电脑现在不在线", false)
        case "disconnected":
            return ("没连上 Firelink", false)
        case "unsupported":
            return ("这台电脑或 Firelink 还不支持添加项目", false)
        default:
            let reason = plainReason(e) ?? (e.message.isEmpty ? e.code : e.message)
            return ("没加成：\(reason)", false)
        }
    }

    /// Project names that appear more than once in the visible project list.
    static func duplicateNames(in projects: [Project]) -> Set<String> {
        var counts: [String: Int] = [:]
        for p in projects {
            counts[p.name, default: 0] += 1
        }
        return Set(counts.filter { $0.value > 1 }.keys)
    }

    /// Machine + folder label to tell same-named projects apart in sidebars and lists.
    static func disambiguator(for project: Project, fleet: Fleet?) -> String {
        if let loc = project.hubProject?.locations.first {
            let machineName = fleet?.machines[loc.machineID]?.name.trimmingCharacters(in: .whitespaces)
            let host = (machineName?.isEmpty == false ? machineName! : loc.machineID)
            let dir = lastFolderOrParent(loc.dir)
            return [host, dir].filter { !$0.isEmpty }.joined(separator: " · ")
        }
        let host = project.machines.first ?? ""
        let dir = project.directories.first.map(lastFolderOrParent) ?? ""
        return [host, dir].filter { !$0.isEmpty }.joined(separator: " · ")
    }

    private static func lastFolderOrParent(_ path: String) -> String {
        let parts = path.split(whereSeparator: { $0 == "/" || $0 == "\\" }).map(String.init)
        guard !parts.isEmpty else { return path }
        if parts.count >= 2 {
            return "\(parts[parts.count - 2])/\(parts[parts.count - 1])"
        }
        return parts[0]
    }
}
