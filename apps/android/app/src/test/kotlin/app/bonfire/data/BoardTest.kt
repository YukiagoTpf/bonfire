package app.bonfire.data

import app.bonfire.net.LinkStatus
import bonfire.v1.AgentSetup
import bonfire.v1.Attention
import bonfire.v1.Board
import bonfire.v1.BoardColumn
import bonfire.v1.Env
import bonfire.v1.Machine
import bonfire.v1.SessionRef
import bonfire.v1.SessionState
import bonfire.v1.SessionSummary
import bonfire.v1.SetupCheck
import bonfire.v1.Welcome
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class BoardTest {
    private val columns = listOf(
        BoardColumn(id = "todo", name = "待处理", droppable = true),
        BoardColumn(id = "doing", name = "进行中"),
        BoardColumn(id = "review", name = "待审", droppable = true),
        BoardColumn(id = "done", name = "完成", droppable = true, confirm = true, terminal = true),
    )
    private val board = BoardEnv("h1", "m1", "plugin:plaza", "plaza", columns)

    private fun card(id: String, column: String, env: String = "plugin:plaza", group: String = "", updated: Long = 1, waiting: Boolean = false) = Placed(
        "h1",
        SessionSummary(
            ref = SessionRef(machine_id = "m1", env_id = env, session_id = id), title = id, board_column = column, group = group,
            updated_at_ms = updated, workspace_name = "plaza",
            attention = if (waiting) Attention.ATTENTION_WAITING_ON_YOU else Attention.ATTENTION_QUIET,
            state = if (waiting) SessionState.SESSION_STATE_NEEDS_YOU else SessionState.SESSION_STATE_IDLE,
        ),
        "my-mac",
    )

    @Test
    fun cardsGoIntoTheirColumnsWaitingFirstThenLatest() {
        val v = BoardView.of(board, listOf(card("a", "todo", updated = 1), card("b", "todo", updated = 5), card("c", "todo", updated = 2, waiting = true),
            card("d", "done"), card("x", "todo", env = "native")))
        assertEquals(listOf("todo", "doing", "review", "done"), v.lanes.map { it.column.id })
        assertEquals(listOf("c", "b", "a"), v.lanes[0].cards.map { it.s.title })
        assertEquals(1, v.lanes[0].waiting)
        assertEquals(4, v.total)
    }

    @Test
    fun cardsInNoKnownColumnGetOneMoreThatTakesNothing() {
        val v = BoardView.of(board, listOf(card("a", ""), card("b", "gone")))
        val last = v.lanes.last()
        assertEquals(BoardView.STRAY, last.column.id)
        assertEquals(2, last.cards.size)
        assertFalse(last.column.takes(card("c", "todo")))
    }

    @Test
    fun groupsFilter() {
        val all = listOf(card("a", "todo", group = "支付"), card("b", "todo", group = "增长"), card("c", "review", group = "支付"), card("d", "todo"))
        val v = BoardView.of(board, all)
        assertEquals(listOf("增长", "支付"), v.groups)
        val only = BoardView.of(board, all, "支付")
        assertEquals(2, only.total)
        assertEquals(listOf("增长", "支付"), only.groups)
    }

    @Test
    fun onlyDroppableColumnsOtherThanItsOwnTakeACard() {
        val c = card("a", "todo")
        assertFalse(columns[0].takes(c))
        assertFalse(columns[1].takes(c))
        assertTrue(columns[2].takes(c))
        assertTrue(columns[3].takes(c))
    }

    @Test
    fun boardSessionsLeaveTheHomePageForALine() {
        val home = Home.of(
            listOf(card("a", "todo", waiting = true), card("b", "todo", waiting = true), card("c", "done"), card("solo", "", env = "native", waiting = true)),
            boards = listOf(board),
        )
        assertEquals(listOf("solo"), home.waiting.map { it.s.title })
        assertEquals(listOf(2), home.boards.map { it.waiting })
        assertEquals("plaza：2 件等你", home.boards[0].text)
        assertEquals(3, home.waitingCount)
        assertFalse(home.calm)
        val quiet = Home.of(listOf(card("c", "done")), boards = listOf(board))
        assertEquals("plaza：看板", quiet.boards[0].text)
        assertFalse(quiet.isEmpty)
    }

    @Test
    fun boardsAreEnvironmentsThatSayBoardAndGiveColumns() {
        val envs = listOf(
            Env(machine_id = "m1", env_id = "plugin:plaza", name = "plaza", host_kind = "plugin", caps = listOf("send", BOARD_CAP), board = Board(columns)),
            Env(machine_id = "m1", env_id = "plugin:bare", host_kind = "plugin", caps = listOf(BOARD_CAP)),
            Env(machine_id = "m1", env_id = "plugin:nocap", host_kind = "plugin", board = Board(columns)),
            Env(machine_id = "m1", env_id = "native"),
        )
        val fleet = Fleet(machines = mapOf("m1" to Machine(machine_id = "m1", name = "my-mac")), envs = envs.associateBy { "${it.machine_id}/${it.env_id}" })
        val h = HubState(HubAccount("https://hub.example.com", "h1", "Firelink", "d1", "owner", ""), LinkStatus.Online(Welcome()), fleet)
        val all = BoardEnv.all(listOf(h), 0)
        assertEquals(listOf("h1|m1/plugin:plaza"), all.map { it.id })
        assertEquals("plaza", all[0].name)
    }

    @Test
    fun setupChecklist() {
        val ready = SetupCheck(herdr_version = "0.9.5", herdr_ok = true, agents = listOf(AgentSetup("claude", true, "2.1", true), AgentSetup("codex", false)))
        assertEquals(0, ready.problems())
        assertNull(ready.problemLine())
        assertEquals(3, ready.items().size)

        assertTrue(atLeast("herdr 0.9.4-preview", listOf(0, 9, 2)))
        assertFalse(atLeast("0.8.12", listOf(0, 9, 2)))
        assertTrue(SetupCheck(herdr_version = "0.9.5").items()[0].fix.contains("打开 herdr"))
        val bad = SetupCheck(herdr_version = "0.9.1", agents = listOf(AgentSetup("claude", true, "2.1", false), AgentSetup("codex", false)))
        assertEquals("2 项没就绪", bad.problemLine())
        assertTrue(bad.items().first { it.name == "Claude Code" }.fix.contains("herdr integration install claude"))

        val none = SetupCheck(agents = listOf(AgentSetup("claude", false), AgentSetup("pi", false)))
        assertEquals(2, none.problems())
        assertEquals("没找到", none.items().first().detail)
    }
}
