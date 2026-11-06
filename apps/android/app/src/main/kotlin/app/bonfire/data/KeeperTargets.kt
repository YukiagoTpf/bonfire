package app.bonfire.data

import app.bonfire.net.LinkStatus
import bonfire.v1.AskKeeper
import bonfire.v1.SessionRole

/*
 * Where 跟 Keeper 说 goes (docs/layout.md §11.2): a project on one hub, one
 * machine and one env. The same name on another hub or machine is another
 * place, never the same one. Plain data, tested on the JVM.
 */

/** The hub knows of keepers and leaders, is in reach, and this device is its owner: AskKeeper works there. */
fun canAskKeeper(h: HubState): Boolean =
    h.account.role == "owner" && TEAMS_CAP in (h.status as? LinkStatus.Online)?.welcome?.capabilities.orEmpty()

/**
 * A project on one hub, machine and env. [keeper] is the project's running
 * keeper on that hub, machine and env, the one the hub sends the words to
 * (docs/protocol.md §5.7); a keeper elsewhere, another env of the same
 * machine too, is not it. [cwd] is where a
 * new one starts: the latest session's there, a leader's or a solo one's
 * before a worker's (those run in worktrees).
 */
data class KeeperTarget(
    val project: String, val hubId: String, val machineId: String, val envId: String,
    /** The machine's name; the env's when not native ("" native); the hub's. */
    val machine: String, val env: String, val hub: String,
    val cwd: String, val face: Placed?, val keeper: Placed?, val lastActive: Long,
) {
    val id: String get() = "$hubId|$machineId/$envId|$project"

    /** "tidepool · my-mac", then the env when not native, then the hub when more than one is paired. */
    fun label(manyHubs: Boolean): String = (listOf(project) + place(manyHubs)).joinToString(" · ")

    /** "my-mac", with the env and hub as in [label]. */
    fun place(manyHubs: Boolean): List<String> = listOfNotNull(machine, env.ifEmpty { null }, hub.takeIf { manyHubs })

    /** What happens to the words: "my-mac 上的 Keeper", or one starts there; "my-mac · plaza" off native. */
    val line: String get() = place(manyHubs = false).joinToString(" · ").let { at -> if (keeper != null) "$at 上的 Keeper" else "还没有 Keeper，会在 $at 上开一个" }

    /** Always with the machine, env and directory: the hub then looks for a keeper there alone. */
    fun ask(text: String): AskKeeper = AskKeeper(project = project, machine_id = machineId, env_id = envId, cwd = cwd, text = text)
}

/** Where a keeper runs: "my-mac", its env's name off native, and its hub's name when more than one is paired. */
fun keeperPlace(k: Placed, states: List<HubState>): String {
    val h = states.firstOrNull { it.account.hubId == k.hubId }
    val m = k.s.ref?.machine_id.orEmpty()
    val e = k.s.ref?.env_id.orEmpty()
    return listOfNotNull(
        k.machine.ifEmpty { m },
        envName(h, m, e).ifEmpty { null },
        h?.account?.let { a -> a.hubName.ifBlank { a.hubId } }?.takeIf { states.size > 1 },
    ).joinToString(" · ")
}

/** An env's name to show: "" for native, else its name, else its id. */
private fun envName(h: HubState?, machineId: String, envId: String): String =
    if (envId == "native" || envId.isEmpty()) "" else h?.fleet?.envs?.get("$machineId/$envId")?.name?.ifBlank { null } ?: envId

/**
 * Where 跟 Keeper 说 was opened from: a project, and the hub, machine and
 * env it was seen on; "" where not known (the "+", a project page that
 * spans hubs or machines).
 */
data class KeeperFrom(val project: String = "", val hubId: String = "", val machineId: String = "", val envId: String = "") {
    /** For rememberSaveable. */
    fun encode(): String = listOf(project, hubId, machineId, envId).joinToString(SEP)

    companion object {
        private const val SEP = "\u001f"

        fun decode(s: String): KeeperFrom = s.split(SEP).let { KeeperFrom(it[0], it.getOrElse(1) { "" }, it.getOrElse(2) { "" }, it.getOrElse(3) { "" }) }

        /** The place of a session: its keeper row's 跟 Keeper 说. */
        fun of(p: Placed): KeeperFrom = KeeperFrom(p.project, p.hubId, p.s.ref?.machine_id.orEmpty(), p.s.ref?.env_id.orEmpty())
    }
}

/**
 * Every place a keeper can be told about: each project on each hub that
 * can (canAskKeeper), machine and env it has sessions on; the latest first.
 */
fun keeperTargets(states: List<HubState>, now: Long): List<KeeperTarget> {
    val ok = states.filter(::canAskKeeper).associateBy { it.account.hubId }
    val all = placed(states, now)
    val faces = Projects.group(all).associate { it.name to it.face }
    val keepers = all.filter { it.isKeeper && !it.ended }
    return all.filter { it.hubId in ok && !it.stale && !it.s.ref?.machine_id.isNullOrEmpty() }
        .groupBy { listOf(it.hubId, it.s.ref?.machine_id.orEmpty(), it.s.ref?.env_id.orEmpty(), it.project) }
        .map { (k, list) ->
            val (hubId, machineId, envId, project) = k
            val h = ok.getValue(hubId)
            val latest = list.maxBy { it.s.updated_at_ms }
            val home = list.filter { it.s.role != SessionRole.SESSION_ROLE_WORKER && it.s.cwd.isNotBlank() }.maxByOrNull { it.s.updated_at_ms }
            KeeperTarget(
                project, hubId, machineId, envId,
                machine = latest.machine.ifEmpty { machineId },
                env = envName(h, machineId, envId),
                hub = h.account.hubName.ifBlank { hubId },
                cwd = (home ?: latest).s.cwd,
                face = faces[project],
                keeper = keepers.filter { it.hubId == hubId && it.s.ref?.machine_id == machineId && it.s.ref?.env_id == envId && it.project == project }
                    .maxByOrNull { it.s.updated_at_ms },
                lastActive = latest.s.updated_at_ms,
            )
        }
        .sortedWith(compareByDescending<KeeperTarget> { it.lastActive }.thenBy { it.id })
}

/**
 * The target to start with. From a machine (a project under it, a keeper
 * row): that hub and machine's, the same env if it has one; none there, none
 * at all: not a same-named project elsewhere, the user picks. From a
 * project alone: its latest place. From nowhere: the latest of all.
 */
fun pickTarget(targets: List<KeeperTarget>, from: KeeperFrom?): KeeperTarget? {
    if (from == null || from.project.isEmpty()) return targets.firstOrNull()
    val same = targets.filter { it.project == from.project }
    if (from.hubId.isEmpty()) return same.firstOrNull() ?: targets.firstOrNull()
    val there = same.filter { it.hubId == from.hubId && (from.machineId.isEmpty() || it.machineId == from.machineId) }
    return there.firstOrNull { it.envId == from.envId } ?: there.firstOrNull()
}

/** The targets to list: the latest [limit], and [picked] where it is not among them. */
fun shownTargets(targets: List<KeeperTarget>, picked: KeeperTarget?, limit: Int = 12): List<KeeperTarget> {
    val top = targets.take(limit)
    return if (picked == null || top.any { it.id == picked.id }) top else top + picked
}
