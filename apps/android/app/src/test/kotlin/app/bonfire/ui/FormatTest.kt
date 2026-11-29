package app.bonfire.ui

import bonfire.v1.Attention
import bonfire.v1.SessionState
import bonfire.v1.SessionSummary
import bonfire.v1.ToolKind
import bonfire.v1.Turn
import bonfire.v1.TurnState
import java.util.TimeZone
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class FormatTest {
    @Test
    fun stateCountsUseTheStatesWords() {
        // docs/ui-guidelines.md 11.8: the same words as the states, in the same order.
        assertEquals("1 件等你 · 2 个工作中 · 1 个新进展", stateCounts(1, 2, 1))
        assertEquals("3 个工作中", stateCounts(0, 3, 0))
        assertEquals("2 件等你 · 5 个新进展", stateCounts(2, 0, 5))
        assertEquals("", stateCounts(0, 0, 0))
    }

    @Test
    fun rowsStackTheirTimeAtAccessibilitySizes() {
        // docs/ui-guidelines.md 3.5: from a font scale of 1.5 (Android's 200 % is 2.0).
        assertFalse(stacksRowMeta(1f))
        assertFalse(stacksRowMeta(1.3f))
        assertTrue(stacksRowMeta(1.5f))
        assertTrue(stacksRowMeta(2f))
    }

    @Test
    fun activityLabelStripsMarkdownInProseTools() {
        assertEquals("调用 创建 a.txt", activityLabel(ToolKind.TOOL_KIND_OTHER, "# 创建 a.txt"))
        assertEquals("调用 创建 a.txt", activityLabel(ToolKind.TOOL_KIND_OTHER, "> ## **创建** `a.txt`"))
        assertEquals("调用工具", activityLabel(ToolKind.TOOL_KIND_OTHER, ""))
        assertEquals("子 agent：审查 PR", activityLabel(ToolKind.TOOL_KIND_AGENT, "**审查** [PR](https://example.com)"))
        assertEquals("上网查 文档", activityLabel(ToolKind.TOOL_KIND_WEB, "[文档](https://example.com)"))
        // Commands and file paths stay literal.
        assertEquals("运行 ls *.go", activityLabel(ToolKind.TOOL_KIND_RUN, "ls *.go"))
        assertEquals("读 foo_bar.go", activityLabel(ToolKind.TOOL_KIND_READ, "/home/me/foo_bar.go"))
    }

    @Test
    fun queuedAndBusyWordingFollowsGuidelines() {
        // docs/ui-guidelines.md 8.13.
        assertEquals("等这轮结束", queuedLabel(0, 1))
        assertEquals("下一条", queuedLabel(0, 2))
        assertEquals("第 2 条", queuedLabel(1, 2))
        assertEquals("第 3 条", queuedLabel(2, 3))

        assertEquals("等这轮结束再发", sendWhileWorking(null))
        assertEquals("等这轮结束再发", sendWhileWorking(""))
        assertEquals("等这轮结束再发", sendWhileWorking("after_turn"))
        assertEquals("立即发送", sendWhileWorking("steer"))
    }

    @Test
    fun interruptedLineIncludesTimeAndNoticeUsesGuidelinesWording() {
        // docs/ui-guidelines.md 9.7.
        val utc = TimeZone.getTimeZone("UTC")
        // 2026-11-27 14:32:00 UTC.
        val at = 1_795_703_520_000L
        assertEquals("已中断 · 14:32", interruptedLine(Turn(turn_id = "t1", state = TurnState.TURN_STATE_INTERRUPTED, ended_at_ms = at), utc))
        assertEquals("已中断 · 14:32", interruptedLine(Turn(turn_id = "t2", state = TurnState.TURN_STATE_INTERRUPTED, started_at_ms = at), utc))
        assertEquals("已中断", interruptedLine(Turn(turn_id = "t3", state = TurnState.TURN_STATE_INTERRUPTED), utc))
        assertEquals("已中断", noticeLabel("interrupted"))
    }

    @Test
    fun activitySpinnerStopsWhileWaitingOnUser() {
        // docs/ui-guidelines.md 9.7: waiting on the user is not working.
        val working = SessionSummary(state = SessionState.SESSION_STATE_WORKING, attention = Attention.ATTENTION_RUNNING)
        val needsYou = SessionSummary(state = SessionState.SESSION_STATE_NEEDS_YOU)
        val waitingAttention = SessionSummary(state = SessionState.SESSION_STATE_WORKING, attention = Attention.ATTENTION_WAITING_ON_YOU)
        val withPending = SessionSummary(state = SessionState.SESSION_STATE_WORKING, pending_interactions = 1)

        assertTrue(showsActivity(TurnState.TURN_STATE_RUNNING, working, 0))
        assertTrue(showsActivity(TurnState.TURN_STATE_RUNNING, null, 0))
        assertFalse(showsActivity(TurnState.TURN_STATE_DONE, working, 0))
        assertFalse(showsActivity(TurnState.TURN_STATE_RUNNING, working, 1))
        assertFalse(showsActivity(TurnState.TURN_STATE_RUNNING, needsYou, 0))
        assertFalse(showsActivity(TurnState.TURN_STATE_RUNNING, waitingAttention, 0))
        assertFalse(showsActivity(TurnState.TURN_STATE_RUNNING, withPending, 0))
    }
}
