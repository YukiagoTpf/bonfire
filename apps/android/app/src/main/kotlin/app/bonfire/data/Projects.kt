package app.bonfire.data

import bonfire.v1.HostStatus
import bonfire.v1.SessionState
import bonfire.v1.SessionSummary
import java.text.Collator

/*
 * Projects and the "now" view (docs/layout.md §2, §3): the app's lists
 * regroup the hubs' sessions by project, across machines and hubs. Plain
 * data, no UI, so that it can be tested on the JVM.
 */

/**
 * A session and where it runs: its hub, its machine's name, and whether
 * that hub is out of reach (its state is then the cache's, F16).
 */
data class Placed(val hubId: String, val s: SessionSummary, val machine: String, val stale: Boolean = false) {
    /** "hubId|machine/env/session": how the app opens it. */
    val id: String get() = "$hubId|${s.ref.key()}"
    val key: String get() = s.ref.key()
    val project: String get() = projectName(s)
    /** Its state as known here: one of a hub out of reach is not known. */
    val state: SessionState get() = if (stale) SessionState.SESSION_STATE_UNKNOWN else s.state
    /** No longer in its host: only the transcript is left. */
    val ended: Boolean get() = s.host_status == HostStatus.HOST_STATUS_NOT_RUNNING
    /** Idle, but more will come: a timer, a background command (docs/architecture.md §6.3). */
    val waiting: Boolean get() = !stale && s.state == SessionState.SESSION_STATE_IDLE && s.waiting
}

/** The last part of a directory, Windows ones too. */
fun lastPathComponent(path: String): String = path.trim().trimEnd('/', '\\').split('/', '\\').lastOrNull().orEmpty()

/**
 * The project a session belongs to: its herdr workspace; outside one, the
 * last part of its directory (docs/layout.md §2). "其它" when neither says.
 */
fun projectName(s: SessionSummary): String =
    s.workspace_name.trim().ifEmpty { lastPathComponent(s.cwd) }.ifEmpty { OTHER_PROJECT }

const val OTHER_PROJECT = "其它"

/**
 * Where a session goes in a project's list: needs you → unread → working →
 * waiting → idle → unknown → offline (docs/architecture.md §6.3, docs/layout.md §3.3).
 */
fun pageRank(p: Placed): Int = when (p.state) {
    SessionState.SESSION_STATE_NEEDS_YOU -> 0
    SessionState.SESSION_STATE_UNREAD -> 1
    SessionState.SESSION_STATE_WORKING -> 2
    SessionState.SESSION_STATE_IDLE -> if (p.waiting) 3 else 4
    SessionState.SESSION_STATE_UNKNOWN -> 5
    SessionState.SESSION_STATE_OFFLINE -> 6
    else -> 7
}

/**
 * When a session last moved, for ordering within a state: a working one by
 * when its turn started, so it stays put while it works (docs/ui-research.md R8);
 * an unread one by when its turn ended.
 */
fun orderTime(p: Placed): Long = when {
    p.state == SessionState.SESSION_STATE_WORKING && p.s.turn_started_at_ms > 0 -> p.s.turn_started_at_ms
    p.state == SessionState.SESSION_STATE_UNREAD && p.s.last_turn_ended_at_ms > 0 -> p.s.last_turn_ended_at_ms
    else -> p.s.updated_at_ms
}

private val pageOrder = compareBy<Placed> { pageRank(it) }.thenByDescending { orderTime(it) }.thenBy { it.id }

/** One project: its sessions on every machine and hub. */
data class Project(val name: String, val sessions: List<Placed>) {
    /** Those still in their host, in page order. */
    val running: List<Placed> = sessions.filter { !it.ended }.sortedWith(pageOrder)
    /**
     * Its running sessions by what their host files them under
     * (SessionSummary.group, docs/layout.md §6): those under none first, then
     * the group with the most pressing session, then the latest, then by name.
     */
    val groups: List<SessionGroup> = groupsOf(running) { it.s.group }
    /** Those that ended, the latest first. */
    val ended: List<Placed> = sessions.filter { it.ended }.sortedByDescending { it.s.updated_at_ms }
    /** When something last happened in it. */
    val lastActive: Long = sessions.maxOfOrNull { it.s.updated_at_ms } ?: 0
    /** The most recently active session: where a new one starts by default. */
    val latest: Placed? = sessions.maxByOrNull { it.s.updated_at_ms }
    /**
     * Whose repository picture it wears: the most recently active session
     * that has one; none, the folder tile (docs/layout.md §5).
     */
    val face: Placed? = sessions.filter { it.s.repo_avatar.isNotEmpty() }
        .maxWithOrNull(compareBy<Placed> { it.s.updated_at_ms }.thenBy { it.id })
    /** The machines it is on, the most recently used first. */
    val machines: List<String> = sessions.sortedByDescending { it.s.updated_at_ms }.map { it.machine }.filter { it.isNotBlank() }.distinct()
    /** Its directories, the most recently used first. */
    val dirs: List<String> = sessions.sortedByDescending { it.s.updated_at_ms }.map { it.s.cwd }.filter { it.isNotBlank() }.distinct()

    /** How many of its running sessions are in a state; those of a hub out of reach are in none, workers are their leaders'. */
    fun count(state: SessionState): Int = running.count { it.state == state && it.attention != bonfire.v1.Attention.ATTENTION_TEAM }

    val needsYou get() = count(SessionState.SESSION_STATE_NEEDS_YOU)
    val working get() = count(SessionState.SESSION_STATE_WORKING)
    val unread get() = count(SessionState.SESSION_STATE_UNREAD)
}

/** Sessions of a project under one group of their host; [name] "" for those under none. In page order. */
data class SessionGroup(val name: String, val sessions: List<Placed>) {
    /**
     * Its sessions by the host's second level (SessionSummary.subgroup), in
     * the same order as groups; empty when none of them has one.
     */
    val subgroups: List<SessionGroup> by lazy {
        if (sessions.all { it.s.subgroup.isBlank() }) emptyList() else groupsOf(sessions) { it.s.subgroup }
    }

    /** Something in it wants a look: it needs you, finished unseen, or works. Such a group opens by itself. */
    val active: Boolean = sessions.any {
        it.state == SessionState.SESSION_STATE_NEEDS_YOU || it.state == SessionState.SESSION_STATE_UNREAD || it.state == SessionState.SESSION_STATE_WORKING
    }
}

/**
 * Sessions (in page order) grouped by [key]: those under none first, then
 * the group with the most pressing session, then the latest, then by name.
 */
fun groupsOf(sessions: List<Placed>, key: (Placed) -> String): List<SessionGroup> =
    sessions.groupBy { key(it).trim() }.map { (g, list) -> SessionGroup(g, list) }
        .sortedWith(compareBy<SessionGroup> { it.name.isNotEmpty() }.thenBy { pageRank(it.sessions.first()) }
            .thenByDescending { g -> g.sessions.maxOf { it.s.updated_at_ms } }.thenBy { it.name })

object Projects {
    /** Groups sessions into projects by name, sorted by name (docs/layout.md §3.2 "全部"). */
    fun group(sessions: List<Placed>, names: Comparator<String> = byName()): List<Project> =
        sessions.groupBy { it.project }.map { (name, list) -> Project(name, list) }.sortedWith(compareBy(names) { it.name })

    /** The projects with something lately, the latest first (docs/layout.md §3.2 "最近"). */
    fun recent(projects: List<Project>, limit: Int = 8): List<Project> =
        projects.filter { it.lastActive > 0 }.sortedByDescending { it.lastActive }.take(limit)

    /** Names the way people read them: case aside, Chinese by its reading where the system knows it. */
    fun byName(): Comparator<String> {
        val c = Collator.getInstance().apply { strength = Collator.SECONDARY }
        return Comparator { a, b -> c.compare(a, b).takeIf { it != 0 } ?: a.compareTo(b) }
    }
}

/**
 * What the 现在 tab shows (docs/layout.md §3.1): only what is going on, from
 * every hub in reach. Sessions of a hub out of reach are left out: what they
 * do now is not known.
 */
data class Now(
    /** Needing you, the longest waiting first. */
    val needsYou: List<Placed>,
    /** Working, the turn started last on top. */
    val working: List<Placed>,
    /** Done and not seen yet, the latest on top. */
    val unread: List<Placed>,
    /** Idle with more to come. */
    val waiting: List<Placed>,
    /**
     * Seen and idle, by machine so where each runs is plain: what was looked
     * at lately and may go on, without a dig through the projects. The
     * machine with the latest finished first; in each, the latest [RECENT].
     */
    val recent: List<MachineSessions> = emptyList(),
) {
    /** Nothing going on; the recent ones do not count. */
    val isEmpty get() = needsYou.isEmpty() && working.isEmpty() && unread.isEmpty() && waiting.isEmpty()

    companion object {
        const val RECENT = 5

        fun of(sessions: List<Placed>): Now {
            val live = sessions.filter { !it.stale && !it.ended }
            fun of(state: SessionState) = live.filter { it.state == state }
            return Now(
                needsYou = of(SessionState.SESSION_STATE_NEEDS_YOU).sortedWith(compareBy<Placed> { it.s.updated_at_ms }.thenBy { it.id }),
                working = of(SessionState.SESSION_STATE_WORKING).sortedWith(compareByDescending<Placed> { orderTime(it) }.thenBy { it.id }),
                unread = of(SessionState.SESSION_STATE_UNREAD).sortedWith(compareByDescending<Placed> { orderTime(it) }.thenBy { it.id }),
                waiting = live.filter { it.waiting }.sortedWith(compareByDescending<Placed> { it.s.updated_at_ms }.thenBy { it.id }),
                recent = of(SessionState.SESSION_STATE_IDLE).filter { !it.waiting }
                    .sortedWith(compareByDescending<Placed> { it.s.last_turn_ended_at_ms.takeIf { t -> t > 0 } ?: it.s.updated_at_ms }.thenBy { it.id })
                    .groupBy { "${it.hubId}|${it.s.ref?.machine_id}" }
                    .map { (key, list) ->
                        MachineSessions(key, list.first().machine.ifEmpty { list.first().s.ref?.machine_id.orEmpty() }, list.take(RECENT))
                    },
            )
        }
    }
}

/** Sessions of one machine, for the recent ones in 现在. [key] is "hub|machine". */
data class MachineSessions(val key: String, val machine: String, val sessions: List<Placed>)

/**
 * Every session the app shows, placed: from each hub, those of the machines
 * shown from it (a chained hub's come once, docs/architecture.md §11.2).
 */
fun placed(states: List<HubState>, now: Long): List<Placed> = states.flatMap { h ->
    val stale = h.stale(now)
    h.fleet.sessions.values.filter { states.shows(h, it.ref?.machine_id, now) }.map { s ->
        Placed(h.account.hubId, s, h.fleet.machines[s.ref?.machine_id]?.name.orEmpty(), stale)
    }
}
