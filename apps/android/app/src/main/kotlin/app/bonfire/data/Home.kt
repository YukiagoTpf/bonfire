package app.bonfire.data

import bonfire.v1.Attachment
import bonfire.v1.Attention
import bonfire.v1.Interaction
import bonfire.v1.SessionRole
import bonfire.v1.SessionState
import bonfire.v1.SessionSummary
import app.bonfire.ui.displayTitle

/*
 * The 现在 tab as keepers, leaders and briefs (docs/layout.md §11): not a
 * list of sessions but of work. Plain data, no UI, so that it can be tested
 * on the JVM. Hubs that know nothing of teams and briefs (no "briefs",
 * "teams" in Welcome.capabilities) leave the fields empty; everything here
 * then falls back to the title, last_text and the session's state.
 */

/**
 * Where the session goes on the home page: what the hub says
 * (docs/protocol.md §5.7), else worked out the same way from what an older
 * hub sends. One of a hub out of reach is quiet: what it does now is not known.
 */
val Placed.attention: Attention
    get() {
        if (stale) return Attention.ATTENTION_QUIET
        val a = s.attention
        if (a != Attention.ATTENTION_UNSPECIFIED) return a
        return when {
            s.state == SessionState.SESSION_STATE_NEEDS_YOU || s.escalation != null -> Attention.ATTENTION_WAITING_ON_YOU
            s.role == SessionRole.SESSION_ROLE_WORKER && !s.taken_over -> Attention.ATTENTION_TEAM
            ended || s.archived_at_ms > 0 || s.done_at_ms > 0 -> Attention.ATTENTION_ARCHIVED
            s.muted -> Attention.ATTENTION_QUIET
            s.state == SessionState.SESSION_STATE_WORKING -> Attention.ATTENTION_RUNNING
            s.state == SessionState.SESSION_STATE_UNREAD -> Attention.ATTENTION_NEW
            else -> Attention.ATTENTION_QUIET
        }
    }

val Placed.waitsOnYou: Boolean get() = attention == Attention.ATTENTION_WAITING_ON_YOU
val Placed.role: SessionRole get() = s.role
val Placed.isKeeper: Boolean get() = s.role == SessionRole.SESSION_ROLE_KEEPER
val Placed.isLeader: Boolean get() = s.role == SessionRole.SESSION_ROLE_LEADER
val Placed.isWorker: Boolean get() = s.role == SessionRole.SESSION_ROLE_WORKER
/** On its own: no role in a team ("独行"). A worker the user took over still belongs to its leader. */
val Placed.isSolo: Boolean get() = s.role == SessionRole.SESSION_ROLE_UNSPECIFIED
/** A leader still at it: not done ("熄火"), not archived, not ended. */
val Placed.leaderRunning: Boolean get() = isLeader && s.done_at_ms == 0L && !ended && attention != Attention.ATTENTION_ARCHIVED

/** What it is for, one line: the brief's goal, else the title (docs/protocol.md §5.7). */
fun SessionSummary.goal(): String = brief?.goal?.trim().orEmpty().ifEmpty { displayTitle() }

/** Where it stands, one line: the brief's, else the first line of its last words; "" when neither says. */
fun SessionSummary.nowLine(): String =
    brief?.now?.trim().orEmpty().ifEmpty { last_text.lineSequence().map { it.trim() }.firstOrNull { it.isNotEmpty() }.orEmpty() }

/**
 * What it needs the user to decide, one line: the brief's ask, the
 * escalation ("Leader 求助：…" for a leader's), or the card's own words.
 * "" when nothing is asked.
 */
fun Placed.askLine(card: Interaction?, cardText: (Interaction) -> String = { it.title }): String {
    s.escalation?.text?.trim()?.takeIf { it.isNotEmpty() }?.let { return if (isLeader) "Leader 求助：$it" else it }
    s.brief?.ask?.trim()?.takeIf { it.isNotEmpty() }?.let { return it }
    return card?.let(cardText)?.lineSequence()?.map { it.trim() }?.firstOrNull { it.isNotEmpty() }.orEmpty()
}

/** The files that came with its escalation (docs/protocol.md §5.7); empty when none. */
val Placed.escalationFiles: List<Attachment> get() = s.escalation?.attachments.orEmpty()

/** The session whose machine holds [escalationFiles], to fetch them with: files_from, else this one. */
val Placed.escalationFilesFrom: String get() = (s.escalation?.files_from ?: s.ref).key()

/**
 * The leader who asked first, among [sessions], when it is not this one:
 * a keeper passing a leader's question on. Null when it asked itself.
 */
fun Placed.askedBy(sessions: List<Placed>): Placed? {
    val from = s.escalation?.from ?: return null
    if (from.key() == key) return null
    return sessions.firstOrNull { it.hubId == hubId && it.key == from.key() && it.isLeader }
}

/** One project's keeper and the leaders it opened that still run. */
data class KeeperLine(val keeper: Placed, val leaders: List<Placed>) {
    /** It, or a leader under it, waits on the user. */
    val waiting: Boolean = keeper.waitsOnYou || leaders.any { it.waitsOnYou }
    /** How many of its leaders work now: the hub's count, else those here that do. */
    val working: Int = keeper.s.team?.leaders_working?.toInt()?.takeIf { it > 0 }
        ?: leaders.count { it.state == SessionState.SESSION_STATE_WORKING }
    val busy: Boolean get() = working > 0 || keeper.state == SessionState.SESSION_STATE_WORKING
}

/** Cards under one title on the home page: a project's leaders, or the solo ones waiting or new. */
data class BriefGroup(val key: String, val title: String, val cards: List<Placed>)

data class Home(
    val keepers: List<KeeperLine>,
    /** The solo ones that wait on you, on top as "等你"; empty when none. */
    val waiting: List<Placed>,
    /** Running leaders by project. */
    val leaders: List<BriefGroup>,
    /** The solo ones with something new since last seen. */
    val fresh: List<Placed>,
    /** The rest of the solo ones (working, quiet): behind the "独行 · N 个会话" line, by attention. */
    val solo: List<BriefGroup>,
    /** Plugin boards (docs/protocol.md §11.11): their sessions are not listed here, only a line each. */
    val boards: List<BoardLine> = emptyList(),
) {
    val soloCount: Int get() = solo.sumOf { it.cards.size }
    val isEmpty: Boolean get() = keepers.isEmpty() && waiting.isEmpty() && leaders.isEmpty() && fresh.isEmpty() && boards.isEmpty()
    /** Nothing waits and nothing is new: "都在自己跑，没有等你的". */
    val calm: Boolean get() = waiting.isEmpty() && fresh.isEmpty() && keepers.none { it.waiting } && leaders.none { g -> g.cards.any { it.waitsOnYou } } &&
        boards.none { it.waiting > 0 }

    /** How many things wait on you on this page: keepers, leaders and solo ones. */
    val waitingCount: Int
        get() = keepers.count { it.keeper.waitsOnYou } + leaders.sumOf { g -> g.cards.count { it.waitsOnYou } } + waiting.size +
            boards.sumOf { it.waiting }

    /**
     * The line under the title: "2 个 Keeper · 4 个 Leader 在跑 · 1 件等你"
     * (docs/layout.md §11.2, docs/ui-guidelines.md 11.8). Without a team,
     * how many solo ones work. "" when there is nothing to count.
     */
    fun counts(): String {
        val parts = mutableListOf<String>()
        if (keepers.isNotEmpty()) parts += "${keepers.size} 个 Keeper"
        val leading = leaders.sumOf { it.cards.size }
        if (leading > 0) parts += "$leading 个 Leader 在跑"
        if (keepers.isEmpty() && leading == 0) {
            val working = solo.firstOrNull { it.key == SOLO_RUNNING }?.cards?.size ?: 0
            if (working > 0) parts += "$working 个工作中"
        }
        if (waitingCount > 0) parts += "$waitingCount 件等你"
        return parts.joinToString(" · ")
    }

    companion object {
        /** Cards a project's group shows before "还有 N 个 ›". */
        const val FOLD_AFTER = 4
        const val SOLO_WAITING = "waiting"
        const val SOLO_NEW = "new"
        const val SOLO_RUNNING = "running"
        const val SOLO_QUIET = "quiet"

        /** [boards]: plugin environments with a board; their sessions go behind a line each. */
        fun of(sessions: List<Placed>, names: Comparator<String> = Projects.byName(), boards: List<BoardEnv> = emptyList()): Home {
            val onBoards = boards.map { it.id }.toSet()
            val (carded, listed) = sessions.filter { !it.stale }.partition { it.envKey in onBoards }
            val shown = listed
            val boardLines = boards.map { b -> BoardLine(b, carded.count { it.envKey == b.id && it.waitsOnYou }) }
            val byKey = shown.associateBy { "${it.hubId}|${it.key}" }
            fun parentOf(p: Placed): Placed? = p.s.parent?.let { byKey["${p.hubId}|${it.key()}"] }

            val running = shown.filter { it.leaderRunning }
            val keepers = shown.filter { it.isKeeper && !it.ended && it.attention != Attention.ATTENTION_ARCHIVED }.map { k ->
                KeeperLine(k, running.filter { parentOf(it)?.id == k.id }.sortedWith(cardOrder))
            }.sortedWith(compareBy<KeeperLine> { !it.waiting }.thenBy(names) { it.keeper.project }.thenBy { it.keeper.id })

            val leaders = running.groupBy { it.project }.map { (project, list) -> BriefGroup(project, project, list.sortedWith(cardOrder)) }
                .sortedWith(
                    compareBy<BriefGroup> { g -> g.cards.none { it.waitsOnYou } }
                        .thenByDescending { g -> g.cards.maxOf { orderTime(it) } }.thenBy(names) { it.title },
                )

            val solo = shown.filter { it.isSolo }
            fun soloOf(a: Attention) = solo.filter { it.attention == a }
            val latest = compareByDescending<Placed> { orderTime(it) }.thenBy { it.id }
            return Home(
                keepers = keepers,
                // The longest waiting first, as cards were.
                waiting = soloOf(Attention.ATTENTION_WAITING_ON_YOU).sortedWith(compareBy<Placed> { it.s.updated_at_ms }.thenBy { it.id }),
                leaders = leaders,
                fresh = soloOf(Attention.ATTENTION_NEW).sortedWith(latest),
                solo = listOf(
                    BriefGroup(SOLO_RUNNING, "工作中", soloOf(Attention.ATTENTION_RUNNING).sortedWith(latest)),
                    BriefGroup(SOLO_QUIET, "安静", soloOf(Attention.ATTENTION_QUIET).sortedWith(latest)),
                ).filter { it.cards.isNotEmpty() },
                boards = boardLines,
            )
        }

        /** Within a group: those waiting on you first, then by when they last started work. */
        private val cardOrder = compareBy<Placed> { !it.waitsOnYou }.thenByDescending { orderTime(it) }.thenBy { it.id }
    }
}

/** A leader's workers (and a keeper's leaders): the sessions whose parent it is, the waiting and working first. */
fun teamOf(sessions: List<Placed>, head: Placed): List<Placed> =
    sessions.filter { it.hubId == head.hubId && it.s.parent?.key() == head.key && !it.ended }
        .sortedWith(compareBy<Placed> { pageRank(it) }.thenByDescending { orderTime(it) }.thenBy { it.id })

/** Who's above it: a worker's leader, a leader's keeper; null for one on its own or when not known here. */
fun parentOf(sessions: List<Placed>, p: Placed): Placed? =
    p.s.parent?.let { ref -> sessions.firstOrNull { it.hubId == p.hubId && it.key == ref.key() } }

/**
 * The project page (docs/layout.md §11.4): its keepers, running leaders,
 * solo ones by attention, and the finished (done leaders, archived ones).
 * Workers go under their leaders. A keeper per hub, machine and env, the
 * latest first: the same name elsewhere has keepers of its own (§11.2).
 */
data class ProjectHome(val keepers: List<Placed>, val leaders: List<Placed>, val solo: List<Placed>, val finished: List<Placed>) {
    companion object {
        fun of(sessions: List<Placed>): ProjectHome {
            val leaders = sessions.filter { it.leaderRunning }
                .sortedWith(compareBy<Placed> { !it.waitsOnYou }.thenByDescending { orderTime(it) }.thenBy { it.id })
            val finished = sessions.filter { !it.isWorker && it.attention == Attention.ATTENTION_ARCHIVED }
                .sortedWith(compareByDescending<Placed> { maxOf(it.s.done_at_ms, it.s.archived_at_ms, it.s.updated_at_ms) }.thenBy { it.id })
            val solo = sessions.filter { it.isSolo && it.attention != Attention.ATTENTION_ARCHIVED }
                .sortedWith(compareBy<Placed> { attentionRank(it.attention) }.thenByDescending { orderTime(it) }.thenBy { it.id })
            val keepers = sessions.filter { it.isKeeper && !it.ended }.groupBy { Triple(it.hubId, it.s.ref?.machine_id, it.s.ref?.env_id) }
                .map { (_, list) -> list.maxBy { it.s.updated_at_ms } }
                .sortedWith(compareByDescending<Placed> { it.s.updated_at_ms }.thenBy { it.id })
            return ProjectHome(keepers, leaders, solo, finished)
        }
    }
}

/** 等你 → 新进展 → 工作中 → 安静 → the rest. */
fun attentionRank(a: Attention): Int = when (a) {
    Attention.ATTENTION_WAITING_ON_YOU -> 0
    Attention.ATTENTION_NEW -> 1
    Attention.ATTENTION_RUNNING -> 2
    Attention.ATTENTION_QUIET -> 3
    else -> 4
}

/** The hub knows of briefs and teams (docs/protocol.md §5.7). */
const val BRIEFS_CAP = "briefs"
const val TEAMS_CAP = "teams"
