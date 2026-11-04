package app.bonfire.data

import bonfire.v1.AgentInfo
import bonfire.v1.Env
import bonfire.v1.SessionRef
import bonfire.v1.SessionSummary
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class EnvCapsTest {
    @Test
    fun herdrAndOlderDaemonsDoEverything() {
        assertEquals(EnvCaps.ALL, EnvCaps.of(Env(env_id = "native", host_kind = "herdr")))
        assertEquals(EnvCaps.ALL, EnvCaps.of(Env(env_id = "wsl:Ubuntu")))
        // Not known yet: as before.
        assertEquals(EnvCaps.ALL, EnvCaps.of(null))
    }

    @Test
    fun aPluginDoesWhatItSays() {
        val c = EnvCaps.of(Env(env_id = "plugin:echo", host_kind = "echo", caps = listOf("start", "send", "interrupt")))
        assertTrue(c.start && c.send && c.interrupt)
        assertFalse(c.herdr || c.end || c.terminal || c.options || c.files || c.commands || c.focus)
        // Asleep, or saying nothing: only to read.
        val asleep = EnvCaps.of(Env(env_id = "plugin:echo", host_kind = "plugin"))
        assertFalse(asleep.start || asleep.send || asleep.interrupt)
    }

    @Test
    fun aPluginsClaudeHasOnlyTheActionsItSays() {
        val s = SessionSummary(ref = SessionRef(machine_id = "m1", env_id = "plugin:acme", session_id = "acme:c1"), agent = "claude")
        val herdr = s.copy(ref = SessionRef(machine_id = "m1", env_id = "native", session_id = "claude:a"))
        var f = Fleet(envs = mapOf(
            "m1/plugin:acme" to Env(machine_id = "m1", env_id = "plugin:acme", host_kind = "acme", caps = listOf("send")),
            "m1/native" to Env(machine_id = "m1", env_id = "native", host_kind = "herdr"),
        ))
        assertEquals(emptySet<String>(), f.actions(s))
        assertTrue("rewind" in f.actions(herdr))
        assertTrue(f.caps(s).send && !f.caps(s).terminal)
        assertTrue(f.caps(herdr).terminal)
        f = f.copy(envs = f.envs + ("m1/plugin:acme" to f.envs.getValue("m1/plugin:acme").copy(
            agents = listOf(AgentInfo(kind = "claude", actions = listOf("queue.withdraw"))),
        )))
        assertEquals(setOf("queue.withdraw"), f.actions(s))
    }
}
