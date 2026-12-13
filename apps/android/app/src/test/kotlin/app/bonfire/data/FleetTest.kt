package app.bonfire.data

import bonfire.v1.Deleted
import bonfire.v1.FleetCursor
import bonfire.v1.FleetUpdate
import bonfire.v1.LinkedSpace
import bonfire.v1.Interaction
import bonfire.v1.InteractionState
import bonfire.v1.Machine
import bonfire.v1.Persona
import bonfire.v1.SessionRef
import bonfire.v1.SessionState
import bonfire.v1.SessionSummary
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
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
        assertEquals(setOf("m1/native/claude:a", "m1/native/claude:b", "m1/native/codex:c"), f.sessions.keys)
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
    fun mirrorsPageResumeWithoutLosingUnchangedRows() {
        val base = FleetCursor(seq = 1, epoch = "first")
        val end = FleetCursor(seq = 3, epoch = "last")
        val initial = Fleet().apply(FleetUpdate(
            full = true, cursor = base, spaces = listOf(LinkedSpace(hub_id = "relay")),
            machines = listOf(Machine(machine_id = "m1"), Machine(machine_id = "m2")),
        ))
        val replay = FleetUpdate(
            after_cursor = base, cursor = end, replace_spaces = true,
            replay = listOf(
                FleetUpdate(deleted = listOf(Deleted(kind = "machine", key = "m1"))),
                FleetUpdate(machines = listOf(Machine(machine_id = "m1", name = "new"))),
            ),
        )
        assertEquals(initial, initial.apply(replay.copy(after_cursor = end)))
        val next = initial.apply(replay)
        assertEquals(setOf("m1", "m2"), next.machines.keys)
        assertEquals("new", next.machines["m1"]?.name)
        assertEquals(0, next.spaces.size)
        assertEquals(end, next.cursor)
    }

    @Test
    fun cacheRoundTrip() {
        val f = Fleet().apply(FleetUpdate(
            rev = 3, full = true, sessions = listOf(session("pi:x", SessionState.SESSION_STATE_UNREAD, 1).copy(emoji = "☕", agent_emoji = "☕")),
            personas = listOf(Persona(family = "claude", image_id = "0123456789abcdef0123456789abcdef", mime = "image/webp", size = 9, rev = 3)),
        ))
        val back = Fleet().apply(FleetUpdate.ADAPTER.decode(FleetUpdate.ADAPTER.encode(f.toUpdate())))
        assertEquals(f, back)
        assertEquals("0123456789abcdef0123456789abcdef", back.personas["claude"]?.image_id)
    }

    @Test
    fun personasComeAndGo() {
        var f = Fleet().apply(FleetUpdate(rev = 1, full = true, personas = listOf(
            Persona(family = "claude", image_id = "a", rev = 1), Persona(family = "gpt", image_id = "b", rev = 1),
        )))
        assertEquals(setOf("claude", "gpt"), f.personas.keys)
        // A new picture replaces the old; a deleted family goes.
        f = f.apply(FleetUpdate(
            rev = 2, personas = listOf(Persona(family = "claude", image_id = "c", rev = 2)),
            deleted = listOf(Deleted(kind = "persona", key = "gpt")),
        ))
        assertEquals(mapOf("claude" to "c"), f.personas.mapValues { it.value.image_id })
        // Sessions keep theirs.
        f = f.apply(FleetUpdate(rev = 3, deleted = listOf(Deleted(kind = "session", key = "claude"))))
        assertEquals(setOf("claude"), f.personas.keys)
        f = f.apply(FleetUpdate(rev = 4, full = true))
        assertEquals(0, f.personas.size)
    }

    @Test
    fun cacheFromAnotherBuildAsksForTheWholeFleet() {
        val u = FleetUpdate(rev = 42, full = true, sessions = listOf(session("claude:a", SessionState.SESSION_STATE_IDLE, 1)))
        assertEquals(42L, Fleet.cached(u, "227", 227).rev)
        assertEquals(42L, Fleet.cached(u, "227\n", 227).rev)
        // An older build's cache, or one from before the build was kept.
        val old = Fleet.cached(u, "226", 227)
        assertEquals(0L, old.rev)
        assertEquals(1, old.sessions.size)
        assertEquals(0L, Fleet.cached(u, null, 227).rev)
    }
}
