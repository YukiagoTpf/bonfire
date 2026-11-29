import Foundation

// Words shared by the app and its notification extension.

nonisolated func agentLabel(_ agent: String) -> String {
    switch agent {
    case "claude": "Claude"
    case "codex": "Codex"
    case "pi": "Pi"
    case "agy": "Antigravity CLI"
    default: agent
    }
}

/// "4 分 17 秒".
nonisolated func duration(_ ms: Int64) -> String {
    let s = ms / 1000
    switch s {
    case ..<60: return "\(s) 秒"
    case ..<3600: return "\(s / 60) 分 \(s % 60) 秒"
    default: return "\(s / 3600) 小时 \(s % 3600 / 60) 分"
    }
}

private nonisolated let recommended = "(Recommended)"

nonisolated func isRecommended(_ label: String) -> Bool { label.contains(recommended) }

/// An option as shown: Claude's "(Recommended)" in our words.
nonisolated func displayLabel(_ label: String) -> String {
    isRecommended(label) ? label.replacingOccurrences(of: recommended, with: "").trimmingCharacters(in: .whitespaces) + "（推荐）" : label
}

/// A card's headline by its kind (question, plan, permission, dialog):
/// who asks, and for what.
nonisolated func cardHeadline(_ kind: String, agent: String) -> String {
    let who = agentLabel(agent).isEmpty ? "agent" : agentLabel(agent)
    switch kind {
    case "question": return "\(who) 在问你"
    case "plan": return "计划等你批准"
    case "permission": return "\(who) 请求授权"
    case "permission_destructive": return "\(who) 请求授权，改不回来"
    case "permission_open": return "\(who) 请求授权"
    case "dialog": return "\(who) 等你选择"
    case "form": return "\(who) 等你填写"
    default: return "等你"
    }
}
