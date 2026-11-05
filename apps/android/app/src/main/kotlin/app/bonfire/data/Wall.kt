package app.bonfire.data

import bonfire.v1.SessionState
import bonfire.v1.SessionSummary
import bonfire.v1.TodoStatus

/*
 * The 现在 tab as mission control (docs/layout.md §10): the same sessions
 * as a wall of tiles, or lined up by stage as a board. Plain data, no UI,
 * so that it can be tested on the JVM.
 */

/** How the wall groups its tiles (docs/layout.md §10.2). By machine unless the user picks otherwise. */
enum class Grouping { MACHINE, PROJECT, NONE }

/** Tiles under one title: a machine ("hub|machine"), a project, or "" for all of them. */
data class TileGroup(val key: String, val title: String, val sessions: List<Placed>)

/**
 * The wall, top to bottom: what needs you, what the user pinned, the rest
 * that goes on (working, unread, waiting) by group, and the ones seen
 * lately as capsules by machine (docs/layout.md §3.1 "最近").
 */
data class Wall(
    val needsYou: List<Placed>,
    val pinned: List<Placed>,
    val groups: List<TileGroup>,
    val recent: List<MachineSessions>,
) {
    val isEmpty get() = needsYou.isEmpty() && pinned.isEmpty() && groups.isEmpty()

    companion object {
        /**
         * [pins]: the ids ("hub|key") pinned on this device, in the order
         * pinned. A pinned session that needs you shows with those that do;
         * ended ones and those of a hub out of reach are left out.
         */
        fun of(sessions: List<Placed>, pins: List<String>, grouping: Grouping): Wall {
            val live = sessions.filter { !it.stale && !it.ended }
            val byId = live.associateBy { it.id }
            val needsYou = live.filter { it.state == SessionState.SESSION_STATE_NEEDS_YOU }
                .sortedWith(compareBy<Placed> { it.s.updated_at_ms }.thenBy { it.id })
            val pinned = pins.mapNotNull { byId[it] }.filter { it.state != SessionState.SESSION_STATE_NEEDS_YOU }
            val pinnedIds = pinned.map { it.id }.toSet()
            val rest = live.filter { it.id !in pinnedIds }
            val going = rest.filter { wallRank(it) != null }
            val groups = when (grouping) {
                Grouping.NONE -> if (going.isEmpty()) emptyList() else listOf(TileGroup("", "", going.sortedWith(tileOrder)))
                Grouping.MACHINE -> going.groupBy { "${it.hubId}|${it.s.ref?.machine_id}" }.map { (k, list) ->
                    TileGroup(k, list.first().machine.ifEmpty { list.first().s.ref?.machine_id.orEmpty() }, list.sortedWith(tileOrder))
                }
                Grouping.PROJECT -> going.groupBy { it.project }.map { (k, list) -> TileGroup(k, k, list.sortedWith(tileOrder)) }
            }.sortedWith(
                compareBy<TileGroup> { g -> g.sessions.minOf { wallRank(it) ?: 9 } }
                    .thenByDescending { g -> g.sessions.maxOf { orderTime(it) } }.thenBy { it.title },
            )
            return Wall(needsYou, pinned, groups, Now.of(rest).recent)
        }
    }
}

/** Where a tile goes in its group: unread, then working, then waiting; null for those not on the wall's groups. */
fun wallRank(p: Placed): Int? = when {
    p.state == SessionState.SESSION_STATE_UNREAD -> 0
    p.state == SessionState.SESSION_STATE_WORKING -> 1
    p.waiting -> 2
    else -> null
}

/** Within a group: by [wallRank], then the latest first (a working one by when its turn started). */
private val tileOrder = compareBy<Placed> { wallRank(it) ?: 9 }.thenByDescending { orderTime(it) }.thenBy { it.id }

/** A column of the board (docs/layout.md §10.2). */
enum class Stage(val title: String) {
    NEEDS_YOU("需要你"), WORKING("工作中"), UNREAD("完成未看"), SEEN("已看"), ENDED("已结束"),
}

/** The board: every stage's sessions, in its column's order. Waiting ones are at the bottom of 工作中. */
data class Board(val columns: Map<Stage, List<Placed>>) {
    operator fun get(stage: Stage): List<Placed> = columns[stage].orEmpty()

    companion object {
        /** How long an ended session stays in 已结束, and how many at most. */
        const val ENDED_FOR_MS = 24 * 60 * 60 * 1000L
        const val ENDED_MAX = 20

        fun of(sessions: List<Placed>, now: Long): Board {
            val shown = sessions.filter { !it.stale }
            val live = shown.filter { !it.ended }
            fun of(state: SessionState) = live.filter { it.state == state }
            val latest = compareByDescending<Placed> { orderTime(it) }.thenBy { it.id }
            return Board(
                mapOf(
                    Stage.NEEDS_YOU to of(SessionState.SESSION_STATE_NEEDS_YOU).sortedWith(compareBy<Placed> { it.s.updated_at_ms }.thenBy { it.id }),
                    Stage.WORKING to of(SessionState.SESSION_STATE_WORKING).sortedWith(latest) +
                        live.filter { it.waiting }.sortedWith(latest),
                    Stage.UNREAD to of(SessionState.SESSION_STATE_UNREAD).sortedWith(latest),
                    Stage.SEEN to of(SessionState.SESSION_STATE_IDLE).filter { !it.waiting }.sortedWith(latest),
                    Stage.ENDED to shown.filter { it.ended && now - it.s.updated_at_ms <= ENDED_FOR_MS }
                        .sortedWith(compareByDescending<Placed> { it.s.updated_at_ms }.thenBy { it.id }).take(ENDED_MAX),
                ),
            )
        }
    }
}

/** What dropping a tile on another column does. */
sealed interface Drop {
    /** 完成未看 → 已看. */
    data object MarkSeen : Drop
    /** Into 已结束: ends the session, once the user confirms. */
    data object End : Drop
    /** Goes back where it was; [why] says so under the board, null when it was dropped where it came from. */
    data class Back(val why: String?) : Drop
}

/**
 * The two drags that mean something (docs/layout.md §10.2); a stage is
 * otherwise the agent's state, not the user's to move. [canEnd]: its
 * environment ends sessions from the phone.
 */
fun dropOf(p: Placed, from: Stage, to: Stage, canEnd: Boolean): Drop = when {
    from == to -> Drop.Back(null)
    from == Stage.ENDED -> Drop.Back("已结束的会话在会话页里恢复")
    to == Stage.ENDED -> when {
        p.state == SessionState.SESSION_STATE_WORKING -> Drop.Back("Agent 正在工作，等这一轮做完再结束")
        !canEnd -> Drop.Back("这个会话不能在手机上结束")
        else -> Drop.End
    }
    to == Stage.SEEN -> if (from == Stage.UNREAD) Drop.MarkSeen else Drop.Back("只有完成未看的能拖到「已看」")
    else -> Drop.Back("阶段跟着 agent 的状态走，只能拖到「已看」或「已结束」")
}

/** How far the agent's to-do list is: done and all; null when it keeps none. */
data class TodoProgress(val done: Int, val total: Int) {
    val fraction: Float get() = if (total == 0) 0f else done.toFloat() / total
    override fun toString() = "$done/$total"
}

fun SessionSummary.todoProgress(): TodoProgress? =
    if (todos.isEmpty()) null else TodoProgress(todos.count { it.status == TodoStatus.TODO_STATUS_DONE }, todos.size)

/** What a tile's middle shows: the last few things done (at most [n]), else the last words, as one line. */
fun SessionSummary.tileLines(n: Int = 3): List<String> =
    recent.map { it.trim() }.filter { it.isNotEmpty() }.takeLast(n)

/** It changed something: files, or lines. */
val SessionSummary.hasEdits: Boolean get() = edited_files > 0 || lines_added > 0 || lines_removed > 0
