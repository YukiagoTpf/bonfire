package app.bonfire.data

import bonfire.v1.Deleted
import bonfire.v1.FleetUpdate
import bonfire.v1.Interaction
import bonfire.v1.InteractionState
import bonfire.v1.Machine
import bonfire.v1.SessionRef
import bonfire.v1.SessionState
import bonfire.v1.SessionSummary
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import app.bonfire.ui.resumeCommand
import org.junit.Test

class FleetTest {
    private fun session(id: String, state: SessionState, updated: Long) =
        SessionSummary(ref = SessionRef(machine_id = "m1", env_id = "native", session_id = id), state = state, updated_at_ms = updated)

    @Test
    fun appliesUpdatesInOrder() {
        var f = Fleet().apply(FleetUpdate(
            rev = 5, full = true, machines = listOf(Machine(machine_id = "m1", name = "my-mac")),
            sessions = listOf(
                session("claude:a", SessionState.SESSION_STATE_IDLE, 10),
                session("claude:b", SessionState.SESSION_STATE_WORKING, 20),
                session("codex:c", SessionState.SESSION_STATE_NEEDS_YOU, 5),
            ),
            interactions = listOf(Interaction(id = "q1", state = InteractionState.INTERACTION_STATE_PENDING, created_at_ms = 3)),
        ))
        assertEquals(listOf("codex:c", "claude:b", "claude:a"), f.sortedSessions().map { it.ref?.session_id })
        assertEquals(listOf("q1"), f.pending.map { it.id })

        f = f.apply(FleetUpdate(
            rev = 6,
            interactions = listOf(Interaction(id = "q1", state = InteractionState.INTERACTION_STATE_RESOLVED)),
            deleted = listOf(Deleted(kind = "session", key = "m1/native/claude:a")),
        ))
        assertEquals(6L, f.rev)
        assertEquals(0, f.pending.size)
        assertNull(f.session("m1/native/claude:a"))

        // A full update replaces everything.
        f = f.apply(FleetUpdate(rev = 9, full = true))
        assertEquals(0, f.sessions.size)
        assertEquals(9L, f.rev)
    }

    @Test
    fun workingSessionsGoByWhenTheirTurnStarted() {
        // b's turn started last; a was updated last, and stays below it.
        val f = Fleet().apply(FleetUpdate(rev = 1, full = true, sessions = listOf(
            session("claude:a", SessionState.SESSION_STATE_WORKING, 900).copy(turn_started_at_ms = 100),
            session("claude:b", SessionState.SESSION_STATE_WORKING, 300).copy(turn_started_at_ms = 200),
        )))
        assertEquals(listOf("claude:b", "claude:a"), f.sortedSessions().map { it.ref?.session_id })
    }

    @Test
    fun resumeCommands() {
        val s = session("claude:3f2a", SessionState.SESSION_STATE_IDLE, 1).copy(agent = "claude", cwd = "/home/me/my proj")
        assertEquals("cd '/home/me/my proj' && claude --resume 3f2a", s.resumeCommand())
        assertEquals("cd /home/me/proj && codex resume r1", s.copy(agent = "codex", cwd = "/home/me/proj", ref = s.ref?.copy(session_id = "codex:r1")).resumeCommand())
        assertEquals("cd /d \"C:\\Users\\me\\proj\" && pi --session-id p1",
            s.copy(agent = "pi", cwd = "C:\\Users\\me\\proj", ref = s.ref?.copy(session_id = "pi:p1")).resumeCommand())
        assertNull(s.copy(agent = "codex", ref = s.ref?.copy(session_id = "codex:pane-w1:p1")).resumeCommand())
    }

    @Test
    fun cacheRoundTrip() {
        val f = Fleet().apply(FleetUpdate(rev = 3, full = true, sessions = listOf(session("pi:x", SessionState.SESSION_STATE_UNREAD, 1))))
        val back = Fleet().apply(FleetUpdate.ADAPTER.decode(FleetUpdate.ADAPTER.encode(f.toUpdate())))
        assertEquals(f, back)
    }
}
