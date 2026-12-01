package app.bonfire.live

import bonfire.v1.SessionSummary

internal val EMBER_ARGB = 0xFFE8833A.toInt()

/** How many need you, work, finished unseen: "1 件等你 · 2 个工作中 · 1 个新进展"; none left out, "" for none at all. */
internal fun stateCounts(needsYou: Int, working: Int, unread: Int): String =
    listOf(needsYou to "件等你", working to "个工作中", unread to "个新进展")
        .filter { it.first > 0 }.joinToString(" · ") { "${it.first} ${it.second}" }

internal fun agentLabel(agent: String): String = when (agent) {
    "claude" -> "Claude"
    "codex" -> "Codex"
    "pi" -> "Pi"
    "agy" -> "Antigravity CLI"
    else -> agent
}

/** The session's name: its title, else the last part of its directory. */
internal fun SessionSummary.displayTitle(): String =
    title.ifBlank { cwd.trimEnd('/').substringAfterLast('/').ifBlank { ref?.session_id.orEmpty() } }

/** "4 分 17 秒". */
internal fun duration(ms: Long): String {
    val s = ms / 1000
    return when {
        s < 60 -> "$s 秒"
        s < 3600 -> "${s / 60} 分 ${s % 60} 秒"
        else -> "${s / 3600} 小时 ${s % 3600 / 60} 分"
    }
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
internal fun preview(markdown: String): String {
    var fence = false
    return markdown.lineSequence().map { it.trim() }.filter { l ->
        if (l.startsWith("```")) { fence = !fence; false } else !fence && l.isNotEmpty() && l.trim('-', '*', '_', '|', ':', ' ').isNotEmpty()
    }.joinToString(" ") { mdMarks.replace(mdLink.replace(stripMdLead(it), "$1"), "") }
}

private const val RECOMMENDED = "(Recommended)"

/** An option as shown: Claude's "(Recommended)" in our words. */
internal fun displayLabel(label: String) =
    if (RECOMMENDED in label) label.replace(RECOMMENDED, "").trim() + "（推荐）" else label
