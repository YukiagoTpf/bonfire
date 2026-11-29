import Foundation

/// UI words for the unified states (docs/architecture.md §6.3).
func stateLabel(_ s: SessionState) -> String {
    switch s {
    case .needsYou: HNames.waiting
    case .working: "工作中"
    case .unread: "新进展"
    case .idle: "已看"
    case .offline: "未运行"
    default: "未知"
    }
}

/// The home list's filter by state (docs/ui-polish.md U8).
enum SessionFilter: CaseIterable, Hashable {
    case all, needsYou, working, unread

    var state: SessionState? {
        switch self {
        case .all: nil
        case .needsYou: .needsYou
        case .working: .working
        case .unread: .unread
        }
    }

    var label: String { state.map(stateLabel) ?? "全部" }

    /// A session of a hub out of reach is in no state but "all": its own is
    /// not known (F16).
    func matches(_ s: Bonfire_V1_SessionSummary, stale: Bool = false) -> Bool {
        state.map { !stale && s.state == $0 } ?? true
    }
}

extension Bonfire_V1_SessionSummary {
    /// The session's name: its title, else the last part of its directory.
    var displayTitle: String {
        if !title.trimmingCharacters(in: .whitespaces).isEmpty { return title }
        let last = cwd.split(separator: "/").last.map(String.init) ?? ""
        return last.isEmpty ? ref.sessionID : last
    }
}

extension Bonfire_V1_SessionSummary {
    /// The agent's own command to resume the session in its directory, to
    /// paste into a terminal on the computer (docs/ui-research.md R20); nil
    /// while the agent has not named its session.
    var resumeCommand: String? {
        let id = ref.sessionID.split(separator: ":", maxSplits: 1).last.map(String.init) ?? ""
        guard ref.sessionID.contains(":"), !id.isEmpty, !id.hasPrefix("pane-") else { return nil }
        let run: String
        switch agent {
        case "claude": run = "claude --resume \(id)"
        case "codex": run = "codex resume \(id)"
        case "pi": run = "pi --session-id \(id)"
        case "agy":
            guard UUID(uuidString: id)?.uuidString.lowercased() == id else { return nil }
            run = "agy --conversation \(id)"
        default: return nil
        }
        if cwd.isEmpty { return run }
        // A Windows directory: cmd's own way, the default over ssh.
        if cwd.range(of: #"^([A-Za-z]:[\\/]|\\\\)"#, options: .regularExpression) != nil {
            return "cd /d \"\(cwd)\" && \(run)"
        }
        return "cd \(shellQuote(cwd)) && \(run)"
    }
}

/// A word for a POSIX shell: as it is when that is safe, else in single
/// quotes.
func shellQuote(_ s: String) -> String {
    let safe = CharacterSet.alphanumerics.union(CharacterSet(charactersIn: "-_./=:,@%+~"))
    if !s.isEmpty && s.unicodeScalars.allSatisfy({ $0.isASCII && safe.contains($0) }) { return s }
    return "'" + s.replacingOccurrences(of: "'", with: #"'\''"#) + "'"
}

func nowMs() -> Int64 { Int64(Date().timeIntervalSince1970 * 1000) }

/// "不到 1 分钟", "5 分钟", "2 小时 10 分".
func elapsed(since ms: Int64, now: Int64 = nowMs()) -> String {
    let s = max(0, (now - ms) / 1000)
    switch s {
    case ..<60: return "不到 1 分钟"
    case ..<3600: return "\(s / 60) 分钟"
    default: return "\(s / 3600) 小时 \(s % 3600 / 60) 分"
    }
}

/// "刚刚", "5 分钟前", "3 小时前", "2 天前".
func ago(_ ms: Int64, now: Int64 = nowMs()) -> String {
    if ms <= 0 { return "" }
    let s = (now - ms) / 1000
    switch s {
    case ..<60: return "刚刚"
    case ..<3600: return "\(s / 60) 分钟前"
    case ..<86400: return "\(s / 3600) 小时前"
    default: return "\(s / 86400) 天前"
    }
}

/// A queued message's note (docs/ui-guidelines.md 8.13): 「等这轮结束」
/// alone; 「下一条」「第 2 条」 with more.
func queuedLabel(at index: Int, count: Int) -> String {
    if count <= 1 { return "等这轮结束" }
    return index == 0 ? "下一条" : "第 \(index + 1) 条"
}

/// The composer's placeholder and send label while the agent works
/// (docs/ui-guidelines.md 8.13).
func sendWhileWorking(_ busyDefault: String?) -> String {
    busyDefault == "steer" ? "立即发送" : "等这轮结束再发"
}

/// "14:32", 24-hour clock (docs/ui-guidelines.md 11.6).
func clock24(_ ms: Int64, calendar: Calendar = .current) -> String {
    guard ms > 0 else { return "" }
    let c = calendar.dateComponents([.hour, .minute], from: Date(timeIntervalSince1970: Double(ms) / 1000))
    return String(format: "%02d:%02d", c.hour ?? 0, c.minute ?? 0)
}

/// Ledger timestamp (docs/layout.md §12.7, ui-guidelines.md 11.6):
/// today "HH:mm", earlier "MM/DD HH:mm" in 24-hour clock.
func ledgerTimestamp(_ ms: Int64, now: Int64 = nowMs(), calendar: Calendar = .current) -> String {
    guard ms > 0 else { return "" }
    let date = Date(timeIntervalSince1970: Double(ms) / 1000)
    let ref = Date(timeIntervalSince1970: Double(now) / 1000)
    let c = calendar.dateComponents([.month, .day, .hour, .minute], from: date)
    let hhmm = String(format: "%02d:%02d", c.hour ?? 0, c.minute ?? 0)
    if calendar.isDate(date, inSameDayAs: ref) { return hhmm }
    return String(format: "%02d/%02d %@", c.month ?? 1, c.day ?? 1, hhmm)
}

/// End line of a user-interrupted turn (docs/ui-guidelines.md 9.7):
/// 「已中断 · 14:32」, or 「已中断」 without a time.
func interruptedLine(at ms: Int64, calendar: Calendar = .current) -> String {
    ms > 0 ? "已中断 · \(clock24(ms, calendar: calendar))" : "已中断"
}

func interruptedLine(_ turn: Turn, calendar: Calendar = .current) -> String {
    interruptedLine(at: turn.endedAtMs > 0 ? turn.endedAtMs : turn.startedAtMs, calendar: calendar)
}

/// Pending cards that belong to this session itself (not a Worker's card whose
/// `handledBy` points to its Leader).
func ownPendingCards(_ pending: [Interaction], sessionKey: String) -> [Interaction] {
    pending.filter { $0.session.key == sessionKey }
}

/// Whether this session itself waits on a pending answer, not working
/// (docs/ui-guidelines.md 9.7). Does not check `attention == .waitingOnYou`,
/// which a Leader gets when a Worker escalates while the Leader's own turn is
/// still running; `pendingInteractions` in the hub only counts this session's
/// own pending cards.
func isWaitingOnUser(_ session: SessionSummary?, pendingCards: Int) -> Bool {
    pendingCards > 0 || session?.state == .needsYou || (session?.pendingInteractions ?? 0) > 0
}

/// Whether a turn shows its live activity line and spinner (docs/ui-guidelines.md 9.7).
func showsActivity(turnState: Bonfire_V1_TurnState, session: SessionSummary?, pendingCards: Int) -> Bool {
    turnState == .running && !isWaitingOnUser(session, pendingCards: pendingCards)
}

