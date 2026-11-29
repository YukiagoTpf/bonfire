package app.bonfire.data

import bonfire.v1.Deleted
import bonfire.v1.FleetUpdate
import bonfire.v1.Interaction
import bonfire.v1.InteractionState
import bonfire.v1.Machine
import bonfire.v1.Persona
import bonfire.v1.SessionRef
import bonfire.v1.SessionState
import bonfire.v1.SessionSummary
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import app.bonfire.ui.resumeCommand
import app.bonfire.ui.startPermissionModes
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
        val agy = s.copy(agent = "agy", ref = s.ref?.copy(session_id = "agy:203b7784-8ad0-4f04-8047-3cd490241b88"))
        assertEquals("cd '/home/me/my proj' && agy --conversation 203b7784-8ad0-4f04-8047-3cd490241b88", agy.resumeCommand())
        assertNull(agy.copy(ref = s.ref?.copy(session_id = "agy:not-a-uuid")).resumeCommand())
        assertEquals(false, Fleet().caps(agy).options)
        assertEquals(listOf("accept-edits", "auto", "plan"), startPermissionModes("agy", herdr = true))
        assertEquals(emptyList<String>(), startPermissionModes("agy"))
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
    fun emojiShowsAtOnceAndGoesBack() {
        val key = "m1/native/claude:a"
        val s = session("claude:a", SessionState.SESSION_STATE_IDLE, 1).copy(emoji = "🚨", agent_emoji = "🚨")
        val f = Fleet().apply(FleetUpdate(rev = 1, full = true, sessions = listOf(s)))

        val mine = f.withEmoji(key, "☕")
        assertEquals("☕", mine.session(key)?.emoji)
        assertEquals(true, mine.session(key)?.emoji_by_user)
        assertEquals("🚨", mine.session(key)?.agent_emoji)
        // Given back: the agents' again.
        val back = mine.withEmoji(key, "")
        assertEquals("🚨", back.session(key)?.emoji)
        assertEquals(false, back.session(key)?.emoji_by_user)

        // Turned down: as before.
        val undone = mine.undoEmoji(key, s, mine.session(key)!!)
        assertEquals("🚨", undone.session(key)?.emoji)
        assertEquals(false, undone.session(key)?.emoji_by_user)
        // Unless the hub sent the session meanwhile: that stands.
        val sent = mine.apply(FleetUpdate(rev = 2, sessions = listOf(s.copy(emoji = "🧩", emoji_by_user = true))))
        assertEquals("🧩", sent.undoEmoji(key, s, mine.session(key)!!).session(key)?.emoji)
        // A session not there: nothing.
        assertEquals(f, f.withEmoji("m1/native/nope", "☕"))
    }

    @Test
    fun titleShowsAtOnceAndGoesBack() {
        val key = "m1/native/claude:a"
        val s = session("claude:a", SessionState.SESSION_STATE_IDLE, 1).copy(title = "guess the teacher", agent_title = "guess the teacher")
        val f = Fleet().apply(FleetUpdate(rev = 1, full = true, sessions = listOf(s)))

        val mine = f.withTitle(key, "deploy the gateway")
        assertEquals("deploy the gateway", mine.session(key)?.title)
        assertEquals(true, mine.session(key)?.title_by_user)
        assertEquals("guess the teacher", mine.session(key)?.agent_title)
        val back = mine.withTitle(key, "")
        assertEquals("guess the teacher", back.session(key)?.title)
        assertEquals(false, back.session(key)?.title_by_user)

        val undone = mine.undoTitle(key, s, mine.session(key)!!)
        assertEquals("guess the teacher", undone.session(key)?.title)
        assertEquals(false, undone.session(key)?.title_by_user)
        val sent = mine.apply(FleetUpdate(rev = 2, sessions = listOf(s.copy(title = "篝火", title_by_user = true))))
        assertEquals("篝火", sent.undoTitle(key, s, mine.session(key)!!).session(key)?.title)
        assertEquals(f, f.withTitle("m1/native/nope", "x"))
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
