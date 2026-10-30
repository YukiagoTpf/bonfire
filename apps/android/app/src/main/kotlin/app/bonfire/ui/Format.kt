package app.bonfire.ui

import bonfire.v1.Interaction
import bonfire.v1.SessionState
import bonfire.v1.SessionSummary

/** UI words for the unified states (docs/architecture.md §6.3). */
fun stateLabel(s: SessionState): String = when (s) {
    SessionState.SESSION_STATE_NEEDS_YOU -> "需要你"
    SessionState.SESSION_STATE_WORKING -> "工作中"
    SessionState.SESSION_STATE_UNREAD -> "完成未看"
    SessionState.SESSION_STATE_IDLE -> "已看"
    SessionState.SESSION_STATE_OFFLINE -> "未运行"
    else -> "未知"
}

fun cardKind(ix: Interaction): String = when {
    ix.question != null -> "提问"
    ix.plan != null -> "计划审批"
    ix.permission != null -> "权限确认"
    ix.dialog != null -> "终端对话框"
    else -> "需要你"
}

fun agentLabel(agent: String): String = when (agent) {
    "claude" -> "Claude"
    "codex" -> "Codex"
    "pi" -> "Pi"
    else -> agent
}

/** The session's name: its title, else the last part of its directory. */
fun SessionSummary.displayTitle(): String =
    title.ifBlank { cwd.trimEnd('/').substringAfterLast('/').ifBlank { ref?.session_id.orEmpty() } }

/** "刚刚", "5 分钟前", "3 小时前", "2 天前". */
fun ago(ms: Long, now: Long = System.currentTimeMillis()): String {
    if (ms <= 0) return ""
    val s = (now - ms) / 1000
    return when {
        s < 60 -> "刚刚"
        s < 3600 -> "${s / 60} 分钟前"
        s < 86400 -> "${s / 3600} 小时前"
        else -> "${s / 86400} 天前"
    }
}

/** "4 分 17 秒". */
fun duration(ms: Long): String {
    val s = ms / 1000
    return when {
        s < 60 -> "$s 秒"
        s < 3600 -> "${s / 60} 分 ${s % 60} 秒"
        else -> "${s / 3600} 小时 ${s % 3600 / 60} 分"
    }
}
