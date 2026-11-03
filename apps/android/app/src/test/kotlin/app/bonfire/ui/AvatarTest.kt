package app.bonfire.ui

import app.bonfire.data.Placed
import bonfire.v1.SessionRef
import bonfire.v1.SessionState
import bonfire.v1.SessionSummary
import bonfire.v1.ToolKind
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

class AvatarTest {
    @Test
    fun monograms() {
        assertEquals("B", monogram("bonfire"))
        assertEquals("D", monogram(".dotfiles"))
        assertEquals("篝", monogram("篝火"))
        assertEquals("7", monogram("_7days"))
        assertEquals("#", monogram("~"))
        assertEquals("#", monogram(""))
    }

    @Test
    fun colourIsStableAndIgnoresCase() {
        assertEquals(avatarColorIndex("bonfire"), avatarColorIndex("Bonfire "))
        // Spread over the palette rather than piled on one colour.
        val used = listOf("bonfire", "notes", "api", "web", "infra", "docs", "game", "blog", "cli", "app").map { avatarColorIndex(it) }.toSet()
        assertTrue(used.size >= 5)
        assertTrue(used.all { it in 0 until 10 })
    }

    @Test
    fun personaByModelElseAgent() {
        assertEquals("Claude", personaFamily("claude-opus-5-5[1m]", "claude"))
        assertEquals("GPT", personaFamily("gpt-5.5-codex", "codex"))
        assertEquals("GPT", personaFamily("o4-mini", "codex"))
        assertEquals("DeepSeek", personaFamily("deepseek/deepseek-v4-pro", "pi"))
        assertEquals("Claude", personaFamily("", "claude"))
        assertEquals("GPT", personaFamily("", "codex"))
        assertEquals("Pi", personaFamily("some-local-model", "pi"))
    }

    @Test
    fun rowLines() {
        val s = SessionSummary(
            ref = SessionRef(machine_id = "m1", env_id = "native", session_id = "claude:a"), agent = "claude", workspace_name = "bonfire",
            state = SessionState.SESSION_STATE_WORKING, activity_kind = ToolKind.TOOL_KIND_RUN, activity = "go test", activity_since_ms = 1,
        )
        val p = Placed("h1", s, "my-mac")
        assertEquals("bonfire · Claude · my-mac · 运行 go test", rowLine(p))
        assertEquals("Claude · my-mac · 运行 go test", rowLine(p, showProject = false))
        // Out of reach: what it does is not known.
        assertEquals("bonfire · Claude · my-mac", rowLine(p.copy(stale = true)))
        val waiting = p.copy(s = s.copy(state = SessionState.SESSION_STATE_IDLE, waiting = true))
        assertEquals("bonfire · Claude · my-mac · 待唤醒", rowLine(waiting))
    }
}
