package app.bonfire.data

import bonfire.v1.SetupCheck

/*
 * How ready a computer is (docs/protocol.md §5.8): what `bonfire doctor`
 * found there, as a checklist. The fixes follow doctor's own, in Chinese.
 */

/** One line of the checklist: [ok] or not; [fix] says what to do when not, "" when nothing need be done. */
data class SetupItem(val name: String, val ok: Boolean, val detail: String, val fix: String = "") {
    /** Counts as not ready: it is not ok and there is something to do. */
    val problem: Boolean get() = !ok && fix.isNotEmpty()
}

/** The agents doctor looks for, as the app names them. */
private fun agentName(name: String): String = when (name) {
    "claude" -> "Claude Code"
    "codex" -> "Codex"
    "pi" -> "Pi"
    "agy" -> "Antigravity CLI"
    else -> name
}

/**
 * The checklist: herdr, then each agent. An agent that is not installed is
 * no problem unless none is: one is enough. One found whose herdr hooks are
 * not in is.
 */
fun SetupCheck.items(): List<SetupItem> {
    val out = mutableListOf<SetupItem>()
    out += when {
        herdr_ok -> SetupItem("herdr", true, herdr_version.ifBlank { "在运行" })
        herdr_version.isBlank() -> SetupItem("herdr", false, "没找到", "装 herdr 0.9.2 以上，再在电脑上运行 bonfire install")
        // New enough, so it is not running; else it is too old (or doctor could not tell its version).
        atLeast(herdr_version, HERDR_MIN) -> SetupItem("herdr", false, "$herdr_version · 没在运行", "在终端里打开 herdr，agent 都在它里面跑")
        else -> SetupItem("herdr", false, herdr_version, "运行 herdr update，升到 0.9.2 以上")
    }
    for (a in agents) {
        val name = agentName(a.name)
        val integration = if (a.name == "agy") "antigravity-cli" else a.name
        out += when {
            !a.found -> SetupItem(name, false, "没装")
            a.hooks_ok -> SetupItem(name, true, a.version.ifBlank { "已装" })
            else -> SetupItem(name, false, a.version.ifBlank { "已装" } + " · herdr 集成没装好", "运行 herdr integration install $integration")
        }
    }
    if (agents.isNotEmpty() && agents.none { it.found }) {
        out += SetupItem("agent", false, "一个都没装", "装 Claude Code、Codex、Pi 或 Antigravity CLI，再在电脑上运行 bonfire install")
    }
    return out
}

/** The oldest herdr bonfire works with (docs/protocol.md §5.8). */
private val HERDR_MIN = listOf(0, 9, 2)

/** "0.9.5" (maybe "herdr 0.9.5-preview") is at least [min]; false when it does not read as a version. */
internal fun atLeast(version: String, min: List<Int>): Boolean {
    val nums = Regex("""(\d+)\.(\d+)\.(\d+)""").find(version)?.groupValues?.drop(1)?.map { it.toInt() } ?: return false
    for (i in min.indices) if (nums[i] != min[i]) return nums[i] > min[i]
    return true
}

/** How many things need doing; 0 when ready. */
fun SetupCheck.problems(): Int = items().count { it.problem }

/** "2 项没就绪", or null when ready. */
fun SetupCheck.problemLine(): String? = problems().takeIf { it > 0 }?.let { "$it 项没就绪" }

/** The hub makes codes for new computers and devices from the app (docs/protocol.md §2.4, §9.7). */
const val INVITES_CAP = "invites"

/** This device may add computers and devices to the hub: an owner, on a hub that says `invites`. */
fun HubState.canInvite(): Boolean =
    account.role == "owner" && INVITES_CAP in (status as? app.bonfire.net.LinkStatus.Online)?.welcome?.capabilities.orEmpty()
