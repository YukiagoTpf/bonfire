package app.bonfire.data

import bonfire.v1.HostStatus
import bonfire.v1.SessionRef
import bonfire.v1.SessionState
import bonfire.v1.SessionSummary
import bonfire.v1.TodoItem
import bonfire.v1.TodoStatus
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class WallTest {
    private fun session(
        id: String, state: SessionState = SessionState.SESSION_STATE_IDLE, updated: Long = 1, started: Long = 0,
        workspace: String = "proj", machine: String = "m1", waiting: Boolean = false, ended: Boolean = false,
    ) = SessionSummary(
        ref = SessionRef(machine_id = machine, env_id = "native", session_id = id), state = state, updated_at_ms = updated,
        turn_started_at_ms = started, workspace_name = workspace, waiting = waiting,
        host_status = if (ended) HostStatus.HOST_STATUS_NOT_RUNNING else HostStatus.HOST_STATUS_IDLE,
    )

    private fun placed(s: SessionSummary, hub: String = "h1", machine: String = "my-mac", stale: Boolean = false) = Placed(hub, s, machine, stale)

    private val working = SessionState.SESSION_STATE_WORKING
    private val unread = SessionState.SESSION_STATE_UNREAD
    private val needs = SessionState.SESSION_STATE_NEEDS_YOU

    @Test
    fun wallGroupsByMachineUnreadFirstThenWorkingThenWaiting() {
        val all = listOf(
            placed(session("w1", working, updated = 50, started = 10)),
            placed(session("w2", working, updated = 40, started = 30)),
            placed(session("u1", unread, updated = 20)),
            placed(session("z1", waiting = true, updated = 60)),
            placed(session("x1", working, machine = "m2", started = 5), machine = "my-pc"),
            placed(session("n1", needs, updated = 3)),
            placed(session("i1", updated = 70)),
        )
        val wall = Wall.of(all, pins = emptyList(), grouping = Grouping.MACHINE)
        assertEquals(listOf("n1"), wall.needsYou.map { it.s.ref?.session_id })
        assertEquals(listOf("my-mac", "my-pc"), wall.groups.map { it.title })
        // The turn that started later stays above while both work.
        assertEquals(listOf("u1", "w2", "w1", "z1"), wall.groups[0].sessions.map { it.s.ref?.session_id })
        // Seen and idle: the recent capsules, by machine.
        assertEquals(listOf("i1"), wall.recent.flatMap { it.sessions }.map { it.s.ref?.session_id })
    }

    @Test
    fun pinnedLeaveTheirGroupsInTheOrderPinned() {
        val a = placed(session("a", working, started = 10))
        val b = placed(session("b", updated = 5))
        val c = placed(session("c", working, started = 20))
        val n = placed(session("n", needs))
        val wall = Wall.of(listOf(a, b, c, n), pins = listOf(b.id, a.id, n.id, "h1|gone"), grouping = Grouping.NONE)
        assertEquals(listOf("b", "a"), wall.pinned.map { it.s.ref?.session_id })
        // A pinned one that needs you is with those that do.
        assertEquals(listOf("n"), wall.needsYou.map { it.s.ref?.session_id })
        assertEquals(listOf("c"), wall.groups.single().sessions.map { it.s.ref?.session_id })
        assertTrue(wall.recent.isEmpty())
    }

    @Test
    fun wallGroupsByProjectAndLeavesOutStaleAndEnded() {
        val all = listOf(
            placed(session("a", working, workspace = "web")),
            placed(session("b", unread, workspace = "api")),
            placed(session("c", working, workspace = "web"), stale = true),
            placed(session("d", unread, workspace = "web", ended = true)),
        )
        val wall = Wall.of(all, emptyList(), Grouping.PROJECT)
        // The group with an unread one first.
        assertEquals(listOf("api", "web"), wall.groups.map { it.title })
        assertEquals(1, wall.groups[1].sessions.size)
    }

    @Test
    fun boardColumns() {
        val now = 100_000_000L
        val all = listOf(
            placed(session("n", needs)),
            placed(session("w", working, started = 5)),
            placed(session("z", waiting = true)),
            placed(session("u", unread)),
            placed(session("s")),
            placed(session("e1", ended = true, updated = now - 1000)),
            placed(session("e2", ended = true, updated = now - Board.ENDED_FOR_MS - 1)),
        )
        val b = Board.of(all, now)
        fun ids(s: Stage) = b[s].map { it.s.ref?.session_id }
        assertEquals(listOf("n"), ids(Stage.NEEDS_YOU))
        assertEquals(listOf("w", "z"), ids(Stage.WORKING))
        assertEquals(listOf("u"), ids(Stage.UNREAD))
        assertEquals(listOf("s"), ids(Stage.SEEN))
        // Only those ended in the last day.
        assertEquals(listOf("e1"), ids(Stage.ENDED))
    }

    @Test
    fun endedColumnKeepsTheLatestTwenty() {
        val all = (1..25).map { placed(session("e$it", ended = true, updated = 1000L + it)) }
        val b = Board.of(all, 2000)
        assertEquals(Board.ENDED_MAX, b[Stage.ENDED].size)
        assertEquals("e25", b[Stage.ENDED].first().s.ref?.session_id)
    }

    @Test
    fun onlyTwoDragsCount() {
        val u = placed(session("u", unread))
        val w = placed(session("w", working))
        assertEquals(Drop.MarkSeen, dropOf(u, Stage.UNREAD, Stage.SEEN, canEnd = true))
        assertEquals(Drop.End, dropOf(u, Stage.UNREAD, Stage.ENDED, canEnd = true))
        assertEquals(Drop.Back(null), dropOf(u, Stage.UNREAD, Stage.UNREAD, canEnd = true))
        // Working: not now. Where the phone cannot end it: never.
        assertTrue((dropOf(w, Stage.WORKING, Stage.ENDED, canEnd = true) as Drop.Back).why!!.contains("正在工作"))
        assertTrue((dropOf(u, Stage.UNREAD, Stage.ENDED, canEnd = false) as Drop.Back).why != null)
        assertTrue((dropOf(w, Stage.WORKING, Stage.SEEN, canEnd = true) as Drop.Back).why != null)
        assertTrue((dropOf(u, Stage.UNREAD, Stage.WORKING, canEnd = true) as Drop.Back).why != null)
        assertTrue((dropOf(u, Stage.ENDED, Stage.SEEN, canEnd = true) as Drop.Back).why != null)
    }

    @Test
    fun todoProgressAndTileLines() {
        assertNull(session("a").todoProgress())
        val s = session("a").copy(
            todos = listOf(
                TodoItem("one", TodoStatus.TODO_STATUS_DONE), TodoItem("two", TodoStatus.TODO_STATUS_IN_PROGRESS),
                TodoItem("three", TodoStatus.TODO_STATUS_PENDING),
            ),
            recent = listOf("Read a.go", " ", "Edit b.go", "Bash make test", "done"),
        )
        assertEquals("1/3", s.todoProgress().toString())
        assertEquals(listOf("Edit b.go", "Bash make test", "done"), s.tileLines())
        assertEquals(listOf("done"), s.tileLines(1))
    }
}
