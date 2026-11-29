package app.bonfire.data

import bonfire.v1.Env
import bonfire.v1.FleetUpdate
import bonfire.v1.Interaction
import bonfire.v1.InteractionState
import bonfire.v1.LinkedSpace
import bonfire.v1.Machine
import bonfire.v1.Persona
import bonfire.v1.SessionRef
import bonfire.v1.SessionState
import bonfire.v1.SessionSummary

/** Capability advertised in ClientHello to receive `FleetUpdate.spaces` (`docs/spaces.md`, `docs/protocol.md §11.7`). */
const val SPACES_CAP = "spaces"

/**
 * Runs an older bonfire than its hub has (docs/architecture.md §14.2). One
 * that updates itself gets 40 minutes first: it checks every half hour.
 */
fun Machine.isBehind(now: Long = System.currentTimeMillis()): Boolean {
    if (daemon_build <= 0 || latest_build <= daemon_build) return false
    return !updates_itself || now - latest_at_ms > 40 * 60 * 1000L
}

/** "bonfire build 139 · Firelink 上有 141" for the machine's menu. */
val Machine.buildLine: String
    get() {
        if (daemon_build <= 0) return "bonfire $daemon_version"
        val line = "bonfire build $daemon_build"
        return if (latest_build > daemon_build) "$line · Firelink 上有 $latest_build" else line
    }

/** "machine/env/session", the key of a session within one hub. */
fun SessionRef?.key(): String = "${this?.machine_id}/${this?.env_id}/${this?.session_id}"

/**
 * A hub's fleet as this app mirrors it: the hub computes everything and the
 * app applies its updates in order (docs/protocol.md §5). Immutable.
 */
data class Fleet(
    val rev: Long = 0,
    val machines: Map<String, Machine> = emptyMap(),
    /** By "machine/env". */
    val envs: Map<String, Env> = emptyMap(),
    /** By "machine/env/session". */
    val sessions: Map<String, SessionSummary> = emptyMap(),
    val interactions: Map<String, Interaction> = emptyMap(),
    /** The hub's persona images, by family (docs/protocol.md §5.3). */
    val personas: Map<String, Persona> = emptyMap(),
    /** Other spaces advertised by this hub over relay links (capability `spaces`, keyed by `hub_id`). */
    val spaces: Map<String, LinkedSpace> = emptyMap(),
) {
    fun apply(u: FleetUpdate): Fleet {
        val base = if (u.full) Fleet() else this
        val machines = base.machines.toMutableMap()
        val envs = base.envs.toMutableMap()
        val sessions = base.sessions.toMutableMap()
        val interactions = base.interactions.toMutableMap()
        val personas = base.personas.toMutableMap()
        // Proto contract: non-empty `spaces` replaces the map; omitted on incremental means unchanged.
        val spaces = (if (u.spaces.isNotEmpty()) u.spaces.associateBy { it.hub_id } else base.spaces).toMutableMap()
        u.machines.forEach { machines[it.machine_id] = it }
        u.envs.forEach { envs[it.machine_id + "/" + it.env_id] = it }
        u.sessions.forEach { sessions[it.ref.key()] = it }
        u.interactions.forEach { interactions[it.id] = it }
        u.personas.forEach { personas[it.family] = it }
        for (d in u.deleted) {
            when (d.kind) {
                "machine" -> machines.remove(d.key)
                "env" -> envs.remove(d.key)
                "session" -> sessions.remove(d.key)
                "interaction" -> interactions.remove(d.key)
                "persona" -> personas.remove(d.key)
                "space", "linked_space" -> spaces.remove(d.key)
            }
        }
        return Fleet(maxOf(u.rev, if (u.full) 0 else rev), machines, envs, sessions, interactions, personas, spaces)
    }

    companion object {
        /**
         * The fleet a cache file holds. One another build of the app wrote
         * may lack what this one knows: an older build drops the fields it
         * does not (personas, before 226), and the changes since its rev
         * would never bring them back. Its rev is then 0, so the next
         * subscription takes the whole fleet again (docs/protocol.md §5).
         */
        fun cached(u: FleetUpdate, writtenBy: String?, current: Int): Fleet {
            val f = Fleet().apply(u)
            return if (writtenBy?.trim() == current.toString()) f else f.copy(rev = 0)
        }
    }

    /** The whole fleet as one full update, for the cache. */
    fun toUpdate() = FleetUpdate(
        rev = rev, full = true,
        machines = machines.values.toList(), envs = envs.values.toList(),
        sessions = sessions.values.toList(), interactions = interactions.values.toList(),
        personas = personas.values.toList(),
        spaces = spaces.values.toList(),
    )

    /**
     * As it will be once the hub takes a session's new task emoji
     * (docs/protocol.md §5.2): the user's own; "" gives it back to the agents.
     */
    fun withEmoji(key: String, emoji: String): Fleet {
        val s = sessions[key] ?: return this
        val n = if (emoji.isEmpty()) s.copy(emoji = s.agent_emoji, emoji_by_user = false) else s.copy(emoji = emoji, emoji_by_user = true)
        return copy(sessions = sessions + (key to n))
    }

    /**
     * Back to the emoji it had [before] the hub said no, unless the hub sent
     * the session again meanwhile: that is how it stands now.
     */
    fun undoEmoji(key: String, before: SessionSummary, tried: SessionSummary): Fleet {
        val s = sessions[key] ?: return this
        if (s !== tried) return this
        return copy(sessions = sessions + (key to s.copy(emoji = before.emoji, emoji_by_user = before.emoji_by_user)))
    }

    /**
     * As it will be once the hub takes a session's new name
     * (docs/protocol.md §5.5): the user's own; "" gives it back to the agent's title.
     */
    fun withTitle(key: String, title: String): Fleet {
        val s = sessions[key] ?: return this
        val n = if (title.isEmpty()) s.copy(title = s.agent_title, title_by_user = false) else s.copy(title = title, title_by_user = true)
        return copy(sessions = sessions + (key to n))
    }

    /** Back to the name it had [before] the hub said no, unless the hub sent the session again meanwhile. */
    fun undoTitle(key: String, before: SessionSummary, tried: SessionSummary): Fleet {
        val s = sessions[key] ?: return this
        if (s !== tried) return this
        return copy(sessions = sessions + (key to s.copy(title = before.title, title_by_user = before.title_by_user)))
    }

    /** Cards waiting for someone, oldest first. */
    val pending: List<Interaction>
        get() = interactions.values
            .filter { it.state == InteractionState.INTERACTION_STATE_PENDING }
            .sortedBy { it.created_at_ms }

    /**
     * Sessions in list order (docs/architecture.md §6.3). Working ones go by
     * when their turn started, which stays put while they work
     * (docs/ui-research.md R8).
     */
    fun sortedSessions(): List<SessionSummary> =
        sessions.values.sortedWith(compareBy<SessionSummary> { stateRank(it.state) }.thenByDescending { sortTime(it) })

    fun session(key: String): SessionSummary? = sessions[key]

    /**
     * What the phone may ask of a session's agent beyond messages and keys,
     * as its machine says (AgentInfo.actions, docs/protocol.md §6.5–6.7):
     * "queue.send_now", "rewind", "background.stop", … Older daemons say
     * nothing; Claude then had the queue and going back.
     */
    fun actions(s: SessionSummary): Set<String> {
        val env = envs["${s.ref?.machine_id}/${s.ref?.env_id}"]
        val info = env?.agents?.firstOrNull { it.kind == s.agent }
        if (info != null && info.actions.isNotEmpty()) return info.actions.toSet()
        // A plugin's agent does only what it says, though it be Claude.
        return if (s.agent == "claude" && EnvCaps.of(env).herdr) setOf("queue.send_now", "queue.withdraw", "rewind", "rewind.code") else emptySet()
    }

    /** What the phone may ask of where a session runs (docs/protocol.md §11.11). */
    fun caps(s: SessionSummary): EnvCaps {
        val caps = caps(s.ref?.machine_id.orEmpty(), s.ref?.env_id.orEmpty())
        return if (caps.herdr && s.agent == "agy") caps.copy(options = false, commands = false) else caps
    }

    fun caps(machineId: String, envId: String): EnvCaps = EnvCaps.of(envs["$machineId/$envId"])
}

/** When a working session's turn started (its last update from a hub too old to say); else its last update. */
private fun sortTime(s: SessionSummary): Long =
    if (s.state == SessionState.SESSION_STATE_WORKING && s.turn_started_at_ms > 0) s.turn_started_at_ms else s.updated_at_ms

/** Needs you → unread → working → idle → unknown → offline. */
fun stateRank(s: SessionState): Int = when (s) {
    SessionState.SESSION_STATE_NEEDS_YOU -> 0
    SessionState.SESSION_STATE_UNREAD -> 1
    SessionState.SESSION_STATE_WORKING -> 2
    SessionState.SESSION_STATE_IDLE -> 3
    SessionState.SESSION_STATE_UNKNOWN -> 4
    SessionState.SESSION_STATE_OFFLINE -> 5
    else -> 6
}
