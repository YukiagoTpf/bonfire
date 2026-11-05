package app.bonfire.data

import bonfire.v1.BoardColumn
import bonfire.v1.Env

/*
 * A plugin's board (docs/protocol.md §11.11, docs/layout.md §6): its
 * sessions are the cards, each in one of the columns the plugin gives.
 * Plain data, no UI, so that it can be tested on the JVM.
 */

/** The environment capability of a plugin with a board. */
const val BOARD_CAP = "board"

/** One plugin environment with a board, on one hub. */
data class BoardEnv(
    val hubId: String,
    val machineId: String,
    val envId: String,
    val name: String,
    val columns: List<BoardColumn>,
) {
    /** "hubId|machine/env": as [Placed.envKey] names it. */
    val id: String get() = "$hubId|$machineId/$envId"

    companion object {
        /** The boards of all hubs, by name; a machine that shows twice (a chained hub) counts once. */
        fun all(states: List<HubState>, now: Long): List<BoardEnv> = states.flatMap { h ->
            h.fleet.envs.values.filter { it.hasBoard() && states.shows(h, it.machine_id, now) }.map { e ->
                BoardEnv(h.account.hubId, e.machine_id, e.env_id, envName(e), e.board?.columns.orEmpty())
            }
        }.sortedWith(compareBy<BoardEnv> { it.name }.thenBy { it.id })

        fun find(states: List<HubState>, now: Long, id: String): BoardEnv? = all(states, now).firstOrNull { it.id == id }
    }
}

/** The environment says it has a board and gives its columns. */
fun Env.hasBoard(): Boolean = BOARD_CAP in caps && board?.columns?.isNotEmpty() == true

/** A plugin environment's name: what it says, else its id without "plugin:". */
fun envName(e: Env): String = e.name.ifBlank { e.env_id.removePrefix("plugin:") }

/** "hubId|machine/env": the environment a session runs in. */
val Placed.envKey: String get() = "$hubId|${s.ref?.machine_id}/${s.ref?.env_id}"

/** A board on the home page, in one line: "<name>：N 件等你 ›", or "<name>：看板 ›" when none. */
data class BoardLine(val board: BoardEnv, val waiting: Int) {
    val text: String get() = if (waiting > 0) "${board.name}：$waiting 件等你" else "${board.name}：看板"
}

/** A column and the cards in it, in order. */
data class BoardLane(val column: BoardColumn, val cards: List<Placed>) {
    val waiting: Int get() = cards.count { it.waitsOnYou }
}

/** A board as its page shows it: the columns left to right, the groups to filter by. */
data class BoardView(val board: BoardEnv, val lanes: List<BoardLane>, val groups: List<String>) {
    val total: Int get() = lanes.sumOf { it.cards.size }

    companion object {
        /** Cards whose column is none of the board's go into one more column, which takes no cards. */
        const val STRAY = ""

        /**
         * The board's sessions by column; only those in [group] when it is
         * set. In a column: those waiting on you first, then the latest
         * changed (the page says 按更新时间).
         */
        fun of(board: BoardEnv, sessions: List<Placed>, group: String? = null): BoardView {
            val mine = sessions.filter { it.envKey == board.id && !it.stale }
            val groups = mine.map { it.s.group.trim() }.filter { it.isNotEmpty() }.distinct().sorted()
            val shown = if (group == null) mine else mine.filter { it.s.group.trim() == group }
            val ids = board.columns.map { it.id }.toSet()
            val byColumn = shown.groupBy { it.s.board_column }
            val lanes = board.columns.map { c -> BoardLane(c, byColumn[c.id].orEmpty().sortedWith(order)) }
            val strays = shown.filter { it.s.board_column !in ids }
            val extra = if (strays.isEmpty()) emptyList() else listOf(BoardLane(BoardColumn(id = STRAY, name = "没分列"), strays.sortedWith(order)))
            return BoardView(board, lanes + extra, groups)
        }

        private val order = compareBy<Placed> { !it.waitsOnYou }.thenByDescending { it.s.updated_at_ms }.thenBy { it.id }
    }
}

/** A card may go into this column: it takes cards, and the card is not in it already. */
fun BoardColumn.takes(card: Placed): Boolean = droppable && id != BoardView.STRAY && id != card.s.board_column
