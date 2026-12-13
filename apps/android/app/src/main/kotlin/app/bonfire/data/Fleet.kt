package app.bonfire.data

import bonfire.v1.Env
import bonfire.v1.FleetCursor
import bonfire.v1.FleetUpdate
import bonfire.v1.Interaction
import bonfire.v1.InteractionState
import bonfire.v1.LinkedSpace
import bonfire.v1.Machine
import bonfire.v1.Persona
import bonfire.v1.SessionRef
import bonfire.v1.SessionSummary

/** Capability advertised in ClientHello to receive `FleetUpdate.spaces` (`docs/spaces.md`, `docs/protocol.md §11.7`). */
const val SPACES_CAP = "spaces"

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
    val cursor: FleetCursor? = null,
) {
    fun apply(u: FleetUpdate): Fleet {
        // Web owns gap recovery. Keep the native mirror at the same checkpoint.
        if (!u.full && u.cursor != null && u.after_cursor != cursor) return this
        val base = if (u.full) Fleet() else this
        val machines = base.machines.toMutableMap()
        val envs = base.envs.toMutableMap()
        val sessions = base.sessions.toMutableMap()
        val interactions = base.interactions.toMutableMap()
        val personas = base.personas.toMutableMap()
        val spaces = (if (u.replace_spaces || u.spaces.isNotEmpty()) u.spaces.associateBy { it.hub_id } else base.spaces).toMutableMap()
        for (batch in u.replay + u) {
            batch.machines.forEach { machines[it.machine_id] = it }
            batch.envs.forEach { envs[it.machine_id + "/" + it.env_id] = it }
            batch.sessions.forEach { sessions[it.ref.key()] = it }
            batch.interactions.forEach { interactions[it.id] = it }
            batch.personas.forEach { personas[it.family] = it }
            for (d in batch.deleted) {
                when (d.kind) {
                    "machine" -> machines.remove(d.key)
                    "env" -> envs.remove(d.key)
                    "session" -> sessions.remove(d.key)
                    "interaction" -> interactions.remove(d.key)
                    "persona" -> personas.remove(d.key)
                    "space", "linked_space" -> spaces.remove(d.key)
                }
            }
        }
        return Fleet(maxOf(u.rev, if (u.full) 0 else rev), machines, envs, sessions, interactions, personas, spaces, u.cursor)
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

    /** Cards waiting for someone, oldest first. */
    val pending: List<Interaction>
        get() = interactions.values
            .filter { it.state == InteractionState.INTERACTION_STATE_PENDING }
            .sortedBy { it.created_at_ms }

    fun session(key: String): SessionSummary? = sessions[key]
}
