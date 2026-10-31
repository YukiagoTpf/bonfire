import Foundation

/// UI words for the unified states (docs/architecture.md §6.3).
func stateLabel(_ s: SessionState) -> String {
    switch s {
    case .needsYou: "需要你"
    case .working: "工作中"
    case .unread: "完成未看"
    case .idle: "已看"
    case .offline: "未运行"
    default: "未知"
    }
}

func agentLabel(_ agent: String) -> String {
    switch agent {
    case "claude": "Claude"
    case "codex": "Codex"
    case "pi": "Pi"
    default: agent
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

func nowMs() -> Int64 { Int64(Date().timeIntervalSince1970 * 1000) }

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

/// "4 分 17 秒".
func duration(_ ms: Int64) -> String {
    let s = ms / 1000
    switch s {
    case ..<60: return "\(s) 秒"
    case ..<3600: return "\(s / 60) 分 \(s % 60) 秒"
    default: return "\(s / 3600) 小时 \(s % 3600 / 60) 分"
    }
}
