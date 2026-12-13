import Foundation

/// Role chosen on the welcome sheet (docs/protocol.md §5.12).
enum StartRole: String, Equatable, Hashable, CaseIterable, Sendable {
    case leader
    case session

    var label: String {
        switch self {
        case .leader: "Leader"
        case .session: "会话"
        }
    }

    var symbol: String {
        switch self {
        case .leader: BonfireIcon.leader.systemName
        case .session: "terminal"
        }
    }

    var composerPlaceholder: String {
        switch self {
        case .leader: "说说要做的事，第一句会当成任务标题"
        case .session: "输入首条消息"
        }
    }
}

/// Pure rules for the welcome sheet: capability gating, branch name rule A,
/// main-checkout conflict detection, and StartSession request building
/// (docs/protocol.md §5.12, docs/features.md §3.11).
enum WelcomeStartRules {
    static let maxBranchSlugWords = 3
    static let maxBranchSlugChars = 28
    static let maxEditedBranchChars = 48
    static let maxLeaderTaskTitleChars = 12
    static let defaultBaseBranch = "main"

    static let englishStopwords: Set<String> = [
        "a", "an", "and", "are", "as", "at", "be", "by",
        "for", "from", "in", "into", "is", "it", "of", "on",
        "or", "that", "the", "this", "to", "with",
    ]

    /// Owner on an online hub that announced `user_leaders`.
    static func canUseUserLeaders(isOnline: Bool, role: String, capabilities: [String]) -> Bool {
        isOnline && role == "owner" && capabilities.contains("user_leaders")
    }

    /// Worktree creation requires both hub `user_leaders` and an online env
    /// advertising `worktrees` in `EnvInfo.caps` (docs/protocol.md §2.3, §5.12).
    static func supportsWorktrees(hubHasUserLeaders: Bool, env: Bonfire_V1_Env?) -> Bool {
        guard hubHasUserLeaders, let env else { return false }
        return env.status == .online && env.caps.contains("worktrees")
    }

    /// Heading above the welcome controls.
    static func heading(projectName: String, role: StartRole) -> String {
        let trimmed = projectName.trimmingCharacters(in: .whitespacesAndNewlines)
        if trimmed.isEmpty { return role == .leader ? "新建任务" : "新建会话" }
        return "在 \(trimmed) 里做什么？"
    }

    /// One short explanatory line under the heading.
    static func subtitle(projectName: String, role: StartRole) -> String {
        switch role {
        case .leader:
            let name = projectName.trimmingCharacters(in: .whitespacesAndNewlines)
            let target = name.isEmpty ? "项目" : name
            return "挂在 \(target) Keeper 下，由你直接指挥，可叫 Worker 帮忙"
        case .session:
            return "普通会话，不进队伍"
        }
    }

    /// Generates 4 lowercase hex characters once per draft.
    static func randomHex4() -> String {
        String(format: "%04x", UInt16.random(in: 0...UInt16.max))
    }

    /// Branch name rule A:
    /// - Take the first non-empty line of `prompt`.
    /// - Extract ASCII words (`[a-z0-9]`, lowercased), drop short English stopwords,
    ///   keep up to 3 words, max 28 chars, joined by `-`.
    /// - If none remain, fall back to `leader-<MMDD>-<4 hex>` / `session-<MMDD>-<4 hex>`
    ///   using the draft's pre-generated `fallbackHex`.
    static func branchName(
        prompt: String,
        role: StartRole,
        date: Date = .now,
        timeZone: TimeZone = .current,
        fallbackHex: String
    ) -> String {
        let line = firstNonEmptyLine(prompt)
        let tokens = asciiWords(in: line).filter { !englishStopwords.contains($0) }
        if !tokens.isEmpty {
            var parts: [String] = []
            var length = 0
            for token in tokens.prefix(maxBranchSlugWords) {
                let extra = parts.isEmpty ? token.count : token.count + 1
                if length + extra <= maxBranchSlugChars {
                    parts.append(token)
                    length += extra
                } else if parts.isEmpty {
                    parts.append(String(token.prefix(maxBranchSlugChars)))
                    break
                } else {
                    break
                }
            }
            let joined = parts.joined(separator: "-").trimmingCharacters(in: CharacterSet(charactersIn: "-"))
            if !joined.isEmpty { return joined }
        }
        let prefix = role == .leader ? "leader" : "session"
        return "\(prefix)-\(monthDay(date, timeZone: timeZone))-\(cleanHex4(fallbackHex))"
    }

    /// Sanitizes user-edited branch input into safe ASCII git ref characters.
    static func sanitizeBranchName(_ raw: String) -> String {
        let lower = raw.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        guard !lower.isEmpty else { return "" }
        var out = ""
        var prevDash = false
        var prevSlash = false
        var prevDot = false
        for scalar in lower.unicodeScalars {
            let c = Character(scalar)
            let isAlnum = (scalar.value >= 0x30 && scalar.value <= 0x39)
                || (scalar.value >= 0x61 && scalar.value <= 0x7A)
            if isAlnum || c == "_" {
                out.append(c)
                prevDash = false
                prevSlash = false
                prevDot = false
            } else if c == "/" {
                if !prevSlash { out.append("/") }
                prevSlash = true
                prevDash = false
                prevDot = false
            } else if c == "." {
                if !prevDot { out.append(".") }
                prevDot = true
                prevDash = false
                prevSlash = false
            } else {
                if !prevDash { out.append("-") }
                prevDash = true
                prevSlash = false
                prevDot = false
            }
        }
        let trimChars = CharacterSet(charactersIn: "-/.")
        var cleaned = out.trimmingCharacters(in: trimChars)
        if cleaned.count > maxEditedBranchChars {
            cleaned = String(cleaned.prefix(maxEditedBranchChars)).trimmingCharacters(in: trimChars)
        }
        return cleaned
    }

    /// Directory name under `<repo>/.bonfire/worktrees/<name>`: `/` replaced with `-`
    /// (docs/protocol.md §5.12).
    static func worktreeDirName(for branch: String) -> String {
        branch.replacingOccurrences(of: "/", with: "-")
    }

    /// Preview path `<repo>/.bonfire/worktrees/<name>`, optionally shortening `home` to `~`.
    static func worktreePathPreview(repoRoot: String, branch: String, home: String = "") -> String {
        let base = ProjectRemoval.stripTrailingSeparator(repoRoot)
        let dirName = worktreeDirName(for: branch)
        let full: String
        if base.isEmpty {
            full = ".bonfire/worktrees/\(dirName)"
        } else {
            let sep = isWindowsPath(base) ? "\\" : "/"
            full = "\(base)\(sep).bonfire\(sep)worktrees\(sep)\(dirName)"
        }
        return home.isEmpty ? full : AddProjectDisplay.tildePath(full, home: home)
    }

    /// Leader task title: first non-empty line, at most 12 characters.
    static func taskTitle(from prompt: String) -> String {
        let line = firstNonEmptyLine(prompt)
        guard !line.isEmpty else { return "" }
        return String(line.prefix(maxLeaderTaskTitleChars))
    }

    /// Stable preference key for a project on a hub/machine.
    static func projectKey(
        hubId: String,
        machineId: String,
        envId: String,
        cwd: String,
        projectId: String = ""
    ) -> String {
        let cleanPid = projectId.trimmingCharacters(in: .whitespacesAndNewlines)
        if !cleanPid.isEmpty {
            return "\(hubId)|project:\(cleanPid)"
        }
        let cleanCwd = normalizePath(cwd)
        guard !hubId.isEmpty, !machineId.isEmpty, !cleanCwd.isEmpty else { return "" }
        let fs = MachineFilesystem.key(forEnvID: envId)
        return "\(hubId)|\(machineId)|\(fs)|\(cleanCwd)"
    }

    /// Stable preference key for model/effort per agent + computer.
    static func agentComputerKey(hubId: String, machineId: String, agent: String, launcher: String) -> String {
        let who = agent.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? launcher : agent
        guard !hubId.isEmpty, !machineId.isEmpty, !who.isEmpty else { return "" }
        return "\(hubId)|\(machineId)|\(who.lowercased())"
    }

    /// Finds a running Leader for the same project whose cwd is the main checkout
    /// (not inside `.bonfire/worktrees/` or `.claude/worktrees/` and not attached to a worktree).
    /// Warning condition: Leader role, worktree OFF, and this returns non-nil.
    static func mainCheckoutLeaderConflict(
        sessions: [HubSession],
        hubId: String,
        machineId: String,
        fsKey: String,
        projectId: String,
        mainCwd: String
    ) -> HubSession? {
        let cleanMain = normalizePath(mainCwd)
        let cleanPid = projectId.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !cleanMain.isEmpty || !cleanPid.isEmpty else { return nil }

        return sessions.first { hs in
            let s = hs.session
            guard hs.hubId == hubId,
                  !hs.stale,
                  s.role == .leader,
                  hs.running,
                  !hs.finished,
                  s.doneAtMs == 0,
                  s.archivedAtMs == 0,
                  s.ref.machineID == machineId,
                  MachineFilesystem.key(forEnvID: s.ref.envID) == fsKey
            else { return false }

            // Sessions running in a worktree do not share the main checkout.
            if s.hasWorktree && !s.worktree.dir.isEmpty { return false }
            let sessionCwd = normalizePath(s.cwd)
            if isWorktreePath(sessionCwd) { return false }

            if !cleanPid.isEmpty && !s.projectID.isEmpty {
                guard s.projectID == cleanPid else { return false }
                if cleanMain.isEmpty || sessionCwd.isEmpty { return true }
                return sessionCwd == cleanMain || ProjectRemoval.isSubpath(sessionCwd, root: cleanMain)
            }
            guard !cleanMain.isEmpty, !sessionCwd.isEmpty else { return false }
            return sessionCwd == cleanMain || ProjectRemoval.isSubpath(sessionCwd, root: cleanMain)
        }
    }

    /// Warning copy shown above the composer when a running Leader already uses the main checkout.
    static func mainCheckoutWarningText(leaderGoal: String) -> String {
        let name = leaderGoal.trimmingCharacters(in: .whitespacesAndNewlines)
        let label = name.isEmpty ? "当前 Leader " : "Leader「\(name)」"
        return "\(label)正在主目录里运行，不开 worktree 会共用同一份文件"
    }

    /// Builds `StartSession` with capability-gated `role`, `taskTitle`, and `worktree`.
    static func buildStartRequest(
        machineId: String,
        envId: String,
        cwd: String,
        launcher: String,
        prompt: String,
        model: String = "",
        effort: String = "",
        permissionMode: String = "",
        workspace: String = "",
        attachments: [Attachment] = [],
        role: StartRole = .session,
        hubHasUserLeaders: Bool = false,
        envSupportsWorktrees: Bool = false,
        worktreeEnabled: Bool = false,
        worktreeBranch: String = "",
        worktreeBase: String = "",
        requestID: String = UUID().uuidString
    ) -> Bonfire_V1_StartSession {
        let trimmedPrompt = prompt.trimmingCharacters(in: .whitespacesAndNewlines)
        let trimmedCwd = cwd.trimmingCharacters(in: .whitespaces)
        return Bonfire_V1_StartSession.with {
            $0.requestID = requestID
            $0.machineID = machineId
            $0.envID = envId
            $0.cwd = trimmedCwd
            $0.launcher = launcher
            $0.prompt = trimmedPrompt
            $0.model = model
            $0.effort = effort
            $0.permissionMode = permissionMode
            $0.workspace = workspace
            $0.attachments = attachments
            if hubHasUserLeaders && role == .leader {
                $0.role = .leader
                $0.taskTitle = taskTitle(from: trimmedPrompt)
            }
            if hubHasUserLeaders && envSupportsWorktrees && worktreeEnabled {
                $0.worktree = .with {
                    $0.branch = worktreeBranch.trimmingCharacters(in: .whitespacesAndNewlines)
                    $0.base = worktreeBase.trimmingCharacters(in: .whitespacesAndNewlines)
                }
            }
        }
    }

    // MARK: - Private helpers

    private static func firstNonEmptyLine(_ text: String) -> String {
        for part in text.split(whereSeparator: \.isNewline) {
            let trimmed = part.trimmingCharacters(in: .whitespaces)
            if !trimmed.isEmpty { return trimmed }
        }
        return ""
    }

    private static func asciiWords(in text: String) -> [String] {
        var words: [String] = []
        var current = ""
        for scalar in text.unicodeScalars {
            let v = scalar.value
            let isUpper = v >= 0x41 && v <= 0x5A
            let isLower = v >= 0x61 && v <= 0x7A
            let isDigit = v >= 0x30 && v <= 0x39
            if isUpper || isLower || isDigit {
                let lowered = isUpper ? UnicodeScalar(v + 32)! : scalar
                current.append(Character(lowered))
            } else if !current.isEmpty {
                words.append(current)
                current = ""
            }
        }
        if !current.isEmpty { words.append(current) }
        return words
    }

    private static func monthDay(_ date: Date, timeZone: TimeZone) -> String {
        var cal = Calendar(identifier: .gregorian)
        cal.timeZone = timeZone
        let m = cal.component(.month, from: date)
        let d = cal.component(.day, from: date)
        return String(format: "%02d%02d", m, d)
    }

    private static func cleanHex4(_ raw: String) -> String {
        let hex = raw.lowercased().filter { ("0"..."9").contains($0) || ("a"..."f").contains($0) }
        if hex.count >= 4 { return String(hex.prefix(4)) }
        return String(repeating: "0", count: 4 - hex.count) + hex
    }

    private static func normalizePath(_ path: String) -> String {
        let trimmed = ProjectRemoval.stripTrailingSeparator(path)
        guard !trimmed.isEmpty else { return "" }
        if isWindowsPath(trimmed) {
            return trimmed.replacingOccurrences(of: "\\", with: "/").lowercased()
        }
        return trimmed
    }

    private static func isWindowsPath(_ path: String) -> Bool {
        if path.contains("\\") { return true }
        var it = path.makeIterator()
        guard let first = it.next(), let second = it.next() else { return false }
        return first.isASCII && first.isLetter && second == ":"
    }

    private static func isWorktreePath(_ normalizedPath: String) -> Bool {
        let lower = normalizedPath.lowercased()
        return lower.contains("/.bonfire/worktrees/") || lower.contains("/.claude/worktrees/")
    }
}

/// Persisted welcome-sheet preferences and per-project drafts:
/// - role per project
/// - worktree on/off per project
/// - model / effort per agent + computer
/// - draft text per project
final class WelcomePrefs {
    struct AgentChoice: Codable, Equatable {
        var model: String = ""
        var effort: String = ""
    }

    private struct Snapshot: Codable {
        var roleByProject: [String: String] = [:]
        var worktreeByProject: [String: Bool] = [:]
        var agentByComputer: [String: AgentChoice] = [:]
        var draftByProject: [String: String] = [:]
        var recentProjects: [String] = []
    }

    static let shared = WelcomePrefs()

    private let defaults: UserDefaults
    private let storageKey: String
    private var snapshot: Snapshot

    init(defaults: UserDefaults = .standard, storageKey: String = "welcomeStartPrefs.v1") {
        self.defaults = defaults
        self.storageKey = storageKey
        if let data = defaults.data(forKey: storageKey),
           let decoded = try? JSONDecoder().decode(Snapshot.self, from: data)
        {
            self.snapshot = decoded
        } else {
            self.snapshot = Snapshot()
        }
    }

    private func persist() {
        if let data = try? JSONEncoder().encode(snapshot) {
            defaults.set(data, forKey: storageKey)
        }
    }

    func role(for projectKey: String) -> StartRole? {
        guard !projectKey.isEmpty, let raw = snapshot.roleByProject[projectKey] else { return nil }
        return StartRole(rawValue: raw)
    }

    func setRole(_ role: StartRole, for projectKey: String) {
        guard !projectKey.isEmpty else { return }
        guard snapshot.roleByProject[projectKey] != role.rawValue else { return }
        snapshot.roleByProject[projectKey] = role.rawValue
        persist()
    }

    func worktreePreference(for projectKey: String) -> Bool? {
        guard !projectKey.isEmpty else { return nil }
        return snapshot.worktreeByProject[projectKey]
    }

    func setWorktree(_ enabled: Bool, for projectKey: String) {
        guard !projectKey.isEmpty else { return }
        guard snapshot.worktreeByProject[projectKey] != enabled else { return }
        snapshot.worktreeByProject[projectKey] = enabled
        persist()
    }

    /// Initial worktree toggle when opening or switching to a project:
    /// non-git is always OFF; otherwise remembered project choice, else ON for Leader / OFF for session.
    func initialWorktree(for projectKey: String, role: StartRole, isGit: Bool) -> Bool {
        guard isGit else { return false }
        if let saved = worktreePreference(for: projectKey) { return saved }
        return role == .leader
    }

    /// Worktree toggle after switching role on the sheet:
    /// non-git is always OFF; switching to session turns OFF; switching to Leader turns ON
    /// unless this project explicitly remembered OFF.
    func worktreeAfterRoleSwitch(for projectKey: String, nextRole: StartRole, isGit: Bool) -> Bool {
        guard isGit else { return false }
        if nextRole == .session { return false }
        if let saved = worktreePreference(for: projectKey) { return saved }
        return true
    }

    func agentChoice(for agentComputerKey: String) -> AgentChoice {
        guard !agentComputerKey.isEmpty else { return AgentChoice() }
        return snapshot.agentByComputer[agentComputerKey] ?? AgentChoice()
    }

    func setAgentChoice(model: String, effort: String, for agentComputerKey: String) {
        guard !agentComputerKey.isEmpty else { return }
        let next = AgentChoice(model: model, effort: effort)
        guard snapshot.agentByComputer[agentComputerKey] != next else { return }
        snapshot.agentByComputer[agentComputerKey] = next
        persist()
    }

    func draft(for projectKey: String) -> String {
        guard !projectKey.isEmpty else { return "" }
        return snapshot.draftByProject[projectKey] ?? ""
    }

    func setDraft(_ text: String, for projectKey: String) {
        guard !projectKey.isEmpty else { return }
        let value: String? = text.isEmpty ? nil : text
        guard snapshot.draftByProject[projectKey] != value else { return }
        snapshot.draftByProject[projectKey] = value
        persist()
    }

    func clearDraft(for projectKey: String) {
        setDraft("", for: projectKey)
    }

    var recentProjects: [String] { snapshot.recentProjects }

    func recordRecentProject(_ projectKey: String) {
        guard !projectKey.isEmpty else { return }
        var next = [projectKey] + snapshot.recentProjects.filter { $0 != projectKey }
        if next.count > 20 { next = Array(next.prefix(20)) }
        guard next != snapshot.recentProjects else { return }
        snapshot.recentProjects = next
        persist()
    }
}
