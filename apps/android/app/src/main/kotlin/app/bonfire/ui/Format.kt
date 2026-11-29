package app.bonfire.ui

import app.bonfire.data.key
import bonfire.v1.Interaction
import bonfire.v1.SessionState
import bonfire.v1.SessionSummary
import bonfire.v1.ToolKind
import bonfire.v1.Turn
import bonfire.v1.TurnState
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale
import java.util.TimeZone
import java.util.UUID

/** UI words for the unified states (docs/architecture.md §6.3). */
fun stateLabel(s: SessionState): String = when (s) {
    SessionState.SESSION_STATE_NEEDS_YOU -> "等你"
    SessionState.SESSION_STATE_WORKING -> "工作中"
    SessionState.SESSION_STATE_UNREAD -> "新进展"
    SessionState.SESSION_STATE_IDLE -> "已看"
    SessionState.SESSION_STATE_OFFLINE -> "未运行"
    else -> "未知"
}

/** How many need you, work, finished unseen: "1 件等你 · 2 个工作中 · 1 个新进展"; none left out, "" for none at all. */
fun stateCounts(needsYou: Int, working: Int, unread: Int): String =
    listOf(needsYou to "件等你", working to "个工作中", unread to "个新进展")
        .filter { it.first > 0 }.joinToString(" · ") { "${it.first} ${it.second}" }

fun cardKind(ix: Interaction): String = when {
    ix.question != null -> "提问"
    ix.plan != null -> "计划审批"
    ix.permission != null -> "权限确认"
    ix.dialog != null -> "终端对话框"
    else -> "等你"
}

fun agentLabel(agent: String): String = when (agent) {
    "claude" -> "Claude"
    "codex" -> "Codex"
    "pi" -> "Pi"
    "agy" -> "Antigravity CLI"
    else -> agent
}

/** The session's name: its title, else the last part of its directory. */
fun SessionSummary.displayTitle(): String =
    title.ifBlank { cwd.trimEnd('/').substringAfterLast('/').ifBlank { ref?.session_id.orEmpty() } }

/**
 * The agent's own command to resume the session in its directory, to paste
 * into a terminal on the computer (docs/ui-research.md R20); null while the
 * agent has not named its session.
 */
fun SessionSummary.resumeCommand(): String? {
    val sid = ref?.session_id.orEmpty()
    val id = sid.substringAfter(':', "")
    if (id.isEmpty() || id.startsWith("pane-")) return null
    val run = when (agent) {
        "claude" -> "claude --resume $id"
        "codex" -> "codex resume $id"
        "pi" -> "pi --session-id $id"
        "agy" -> {
            if (runCatching { UUID.fromString(id).toString() }.getOrNull() != id) return null
            "agy --conversation $id"
        }
        else -> return null
    }
    return when {
        cwd.isEmpty() -> run
        // A Windows directory: cmd's own way, the default over ssh.
        WindowsDir.containsMatchIn(cwd) -> "cd /d \"$cwd\" && $run"
        else -> "cd ${shellQuote(cwd)} && $run"
    }
}

private val WindowsDir = Regex("^([A-Za-z]:[\\\\/]|\\\\\\\\)")

/** A word for a POSIX shell: as it is when that is safe, else in single quotes. */
fun shellQuote(s: String): String =
    if (s.isNotEmpty() && s.all { (it.isLetterOrDigit() && it.code < 128) || it in "-_./=:,@%+~" }) s
    else "'" + s.replace("'", "'\\''") + "'"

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

/** The last part of a path. */
fun fileName(path: String): String = path.trimEnd('/').substringAfterLast('/').ifBlank { path }

/**
 * What the agent is doing (docs/ui-polish.md U1): a tool call in flight,
 * or, with none, thinking. Prose fields strip Markdown (docs/ui-guidelines.md 9.7).
 */
fun activityLabel(kind: ToolKind, about: String): String = when (kind) {
    ToolKind.TOOL_KIND_UNSPECIFIED -> "思考中"
    ToolKind.TOOL_KIND_READ -> "读 ${fileName(about)}"
    ToolKind.TOOL_KIND_EDIT -> "改 ${fileName(about)}"
    ToolKind.TOOL_KIND_RUN -> "运行 $about"
    ToolKind.TOOL_KIND_SEARCH -> "搜索 $about"
    ToolKind.TOOL_KIND_WEB -> preview(about).let { if (it.isEmpty()) "上网查" else "上网查 $it" }
    ToolKind.TOOL_KIND_AGENT -> preview(about).let { if (it.isEmpty()) "子 agent" else "子 agent：$it" }
    ToolKind.TOOL_KIND_TASKS -> "更新待办"
    else -> preview(about).let { if (it.isEmpty()) "调用工具" else "调用 $it" }
}

/** A queued message's note (docs/ui-guidelines.md 8.13): 「等这轮结束」 alone; 「下一条」「第 2 条」 with more. */
fun queuedLabel(index: Int, count: Int): String = when {
    count <= 1 -> "等这轮结束"
    index == 0 -> "下一条"
    else -> "第 ${index + 1} 条"
}

/** The composer's placeholder and send label while the agent works (docs/ui-guidelines.md 8.13). */
fun sendWhileWorking(busyDefault: String?): String = if (busyDefault == "steer") "立即发送" else "等这轮结束再发"

/** "14:32", 24-hour clock (docs/ui-guidelines.md 11.6). */
fun clock24(ms: Long, zone: TimeZone = TimeZone.getDefault()): String =
    SimpleDateFormat("HH:mm", Locale.ROOT).apply { timeZone = zone }.format(Date(ms))

/** End line of a user-interrupted turn (docs/ui-guidelines.md 9.7): 「已中断 · 14:32」, or 「已中断」 without a time. */
fun interruptedLine(t: Turn, zone: TimeZone = TimeZone.getDefault()): String {
    val at = t.ended_at_ms.takeIf { it > 0 } ?: t.started_at_ms
    return if (at > 0) "已中断 · ${clock24(at, zone)}" else "已中断"
}

/**
 * Pending cards that belong to this session itself (not a Worker's card whose
 * `handled_by` points to its Leader).
 */
fun ownPendingCards(pending: List<Interaction>, sessionKey: String): List<Interaction> =
    pending.filter { it.session.key() == sessionKey }

/**
 * Whether this session itself waits on a pending answer, not working
 * (docs/ui-guidelines.md 9.7). Does not check `attention == WAITING_ON_YOU`,
 * which a Leader gets when a Worker escalates while the Leader's own turn is
 * still running; `pending_interactions` in the hub only counts this session's
 * own pending cards.
 */
fun isWaitingOnUser(session: SessionSummary?, pendingCards: Int): Boolean =
    pendingCards > 0 || session?.state == SessionState.SESSION_STATE_NEEDS_YOU ||
        (session?.pending_interactions ?: 0) > 0

/** Whether a turn shows its live activity line and spinner (docs/ui-guidelines.md 9.7). */
fun showsActivity(turnState: TurnState, session: SessionSummary?, pendingCards: Int): Boolean =
    turnState == TurnState.TURN_STATE_RUNNING && !isWaitingOnUser(session, pendingCards)

/** A kind of tool call, short: "跑命令". */
fun toolKindName(kind: ToolKind): String = when (kind) {
    ToolKind.TOOL_KIND_READ -> "读文件"
    ToolKind.TOOL_KIND_EDIT -> "改代码"
    ToolKind.TOOL_KIND_RUN -> "跑命令"
    ToolKind.TOOL_KIND_SEARCH -> "搜索"
    ToolKind.TOOL_KIND_WEB -> "上网"
    ToolKind.TOOL_KIND_AGENT -> "子 agent"
    ToolKind.TOOL_KIND_TASKS -> "待办"
    else -> "其它工具"
}

/** A turn's calls of one kind, as a chip: "跑了 2 条命令" (docs/ui-polish.md U5). */
fun toolKindChip(kind: ToolKind, n: Int): String = when (kind) {
    ToolKind.TOOL_KIND_READ -> "读了 $n 个文件"
    ToolKind.TOOL_KIND_EDIT -> "改了 $n 处"
    ToolKind.TOOL_KIND_RUN -> "跑了 $n 条命令"
    ToolKind.TOOL_KIND_SEARCH -> "搜了 $n 次"
    ToolKind.TOOL_KIND_WEB -> "上网 $n 次"
    ToolKind.TOOL_KIND_AGENT -> "子 agent $n 个"
    ToolKind.TOOL_KIND_TASKS -> "待办 $n 次"
    else -> "其它工具 $n 次"
}

private val mdLead = Regex("""^(#+|[-*+>]|\d+[.)])\s+""")
private val mdLink = Regex("""!?\[([^\]]*)]\([^)]*\)""")
private val mdMarks = Regex("""\*\*|__|~~|`""")

private fun stripMdLead(line: String): String {
    var s = line
    while (true) {
        val next = mdLead.replace(s, "")
        if (next == s) return s
        s = next
    }
}

/** An agent's last words as one plain paragraph: no Markdown marks, no code blocks, no breaks. */
fun preview(markdown: String): String {
    var fence = false
    return markdown.lineSequence().map { it.trim() }.filter { l ->
        if (l.startsWith("```")) { fence = !fence; false } else !fence && l.isNotEmpty() && l.trim('-', '*', '_', '|', ':', ' ').isNotEmpty()
    }.joinToString(" ") { mdMarks.replace(mdLink.replace(stripMdLead(it), "$1"), "") }
}

/**
 * Where a session runs in herdr: "workspace › tab", the tab only when it
 * has a name of its own rather than a number (docs/features.md §2.2).
 */
fun place(s: SessionSummary): String {
    val tab = s.tab_name.trim()
    if (tab.isEmpty() || tab.all(Char::isDigit) || tab == s.workspace_name) return s.workspace_name
    return if (s.workspace_name.isEmpty()) tab else "${s.workspace_name} › $tab"
}
