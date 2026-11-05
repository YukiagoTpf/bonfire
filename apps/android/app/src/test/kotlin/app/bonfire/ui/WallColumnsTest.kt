package app.bonfire.ui

import androidx.compose.ui.unit.dp
import org.junit.Assert.assertEquals
import org.junit.Test

class WallColumnsTest {
    @Test
    fun phonesTakeTheDensityUnfoldedOneMore() {
        assertEquals(2, wallColumns(380.dp, Density.TWO))
        assertEquals(1, wallColumns(380.dp, Density.ONE))
        assertEquals(3, wallColumns(380.dp, Density.THREE))
        // Unfolded: 3 by default, never narrower than a tile.
        assertEquals(3, wallColumns(740.dp, Density.TWO))
        assertEquals(4, wallColumns(740.dp, Density.THREE))
        assertEquals(4, wallColumns(620.dp, Density.THREE))
        // Large text: one fewer, at least one.
        assertEquals(1, wallColumns(380.dp, Density.TWO, large = true))
        assertEquals(1, wallColumns(380.dp, Density.ONE, large = true))
    }

    @Test
    fun tabsOnlyWhereThereIsMoreThanTheConversation() {
        val none = bonfire.v1.SessionSummary()
        assertEquals(listOf(SessionTab.CHAT), sessionTabs(none, files = false))
        assertEquals(listOf(SessionTab.CHAT, SessionTab.EDITS), sessionTabs(none, files = true))
        val withPlan = none.copy(todos = listOf(bonfire.v1.TodoItem("a", bonfire.v1.TodoStatus.TODO_STATUS_PENDING)))
        assertEquals(listOf(SessionTab.CHAT, SessionTab.PLAN, SessionTab.EDITS), sessionTabs(withPlan, files = true))
    }

    @Test
    fun elapsedToTheMinute() {
        assertEquals("不到 1 分钟", elapsed(30_000))
        assertEquals("12 分钟", elapsed(12 * 60_000L + 5_000))
        assertEquals("2 小时 5 分", elapsed((125 * 60_000L)))
    }
}
