package app.bonfire.live

import app.bonfire.data.Fleet
import bonfire.v1.Dialog
import bonfire.v1.FleetUpdate
import bonfire.v1.Interaction
import bonfire.v1.InteractionState
import bonfire.v1.Machine
import bonfire.v1.SessionRef
import bonfire.v1.SessionState
import bonfire.v1.SessionSummary
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class SummaryTest {
    private fun ref(id: String) = SessionRef(machine_id = "m1", env_id = "native", session_id = id)

    @Test
    fun fromFleetRanksLikeTheHub() {
        val fleet = Fleet().apply(FleetUpdate(
            rev = 7, full = true, machines = listOf(Machine(machine_id = "m1", name = "my-mac")),
            sessions = listOf(
                SessionSummary(ref = ref("idle"), state = SessionState.SESSION_STATE_IDLE),
                SessionSummary(ref = ref("w-new"), state = SessionState.SESSION_STATE_WORKING, turn_started_at_ms = 3000),
                SessionSummary(ref = ref("w-old"), state = SessionState.SESSION_STATE_WORKING, turn_started_at_ms = 1000),
                SessionSummary(ref = ref("w-unknown"), state = SessionState.SESSION_STATE_WORKING, cwd = "/home/me/project"),
                SessionSummary(ref = ref("u"), state = SessionState.SESSION_STATE_UNREAD, last_turn_ended_at_ms = 500, last_text = "**All** done"),
                SessionSummary(ref = ref("n"), state = SessionState.SESSION_STATE_NEEDS_YOU, title = "asks", agent = "claude"),
            ),
            interactions = listOf(
                Interaction(id = "later", session = ref("n"), state = InteractionState.INTERACTION_STATE_PENDING, created_at_ms = 900,
                    dialog = Dialog(question = "Second?")),
                Interaction(id = "first", session = ref("n"), state = InteractionState.INTERACTION_STATE_PENDING, created_at_ms = 800,
                    dialog = Dialog(question = "Trust this folder?")),
            ),
        ))
        val s = HubSummary.fromFleet("h1", fleet, pushes = true)
        assertEquals(7L, s.rev)
        assertEquals(listOf(1, 3, 1), listOf(s.needsYou, s.working, s.unread))
        assertEquals(listOf("n", "w-old", "w-new", "w-unknown", "u"), s.top.map { it.session.removePrefix("m1/native/") })
        val n = s.top[0]
        assertEquals(listOf("h1", "needs_you", "Trust this folder?", "my-mac"), listOf(n.hub, n.state, n.text, n.machine))
        assertEquals(800L, n.since)
        assertEquals("project", s.top[3].title)
        assertEquals("All done", s.top[4].text)

        // The same sessions at a later revision show the same.
        assertTrue(s.sameAs(s.copy(rev = 8)))
        assertFalse(s.sameAs(s.copy(working = 2)))
    }

    @Test
    fun overallMergesHubs() {
        fun entry(hub: String, state: String, since: Long) = SummaryEntry(hub, "m/native/$state$since", "t", "", "", state, since, "")
        val a = HubSummary("a", 1, 0, 1, 1, listOf(entry("a", "working", 100), entry("a", "unread", 50)), pushes = true)
        val b = HubSummary("b", 1, 1, 1, 0, listOf(entry("b", "needs_you", 200), entry("b", "working", 50)), pushes = true)
        val o = Overall.of(listOf(a, b))
        assertEquals(listOf(1, 2, 1), listOf(o.needsYou, o.working, o.unread))
        assertEquals(listOf("b" to "needs_you", "b" to "working", "a" to "working", "a" to "unread"), o.top.map { it.hub to it.state })
        assertTrue(o.live)
        assertFalse(Overall.of(listOf(a.copy(working = 0, top = listOf(entry("a", "unread", 50))))).live)
    }

    @Test
    fun stateCountsUseTheStatesWords() {
        // docs/ui-guidelines.md 11.8: the same words as the states, in the same order.
        assertEquals("1 项待处理 · 2 个工作中 · 1 个新进展", stateCounts(1, 2, 1))
        assertEquals("3 个工作中", stateCounts(0, 3, 0))
        assertEquals("2 项待处理 · 5 个新进展", stateCounts(2, 0, 5))
        assertEquals("", stateCounts(0, 0, 0))
    }
}
