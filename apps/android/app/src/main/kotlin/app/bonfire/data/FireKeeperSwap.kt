package app.bonfire.data

import app.bonfire.net.LinkStatus
import bonfire.v1.Env
import bonfire.v1.EnvStatus
import bonfire.v1.FireKeeperSwapPhase
import bonfire.v1.HostStatus
import bonfire.v1.Launcher
import bonfire.v1.SessionRole
import bonfire.v1.SessionSummary

const val FIRE_KEEPER_SWAP_CAP = "fire_keeper_swap"

fun canRequestFireKeeperSwap(role: String, status: LinkStatus): Boolean =
    role == "owner" && (status as? LinkStatus.Online)?.welcome?.capabilities?.contains(FIRE_KEEPER_SWAP_CAP) == true

val SessionSummary.isFireKeeper: Boolean get() = role == SessionRole.SESSION_ROLE_FIRE_KEEPER

fun HubState.fireKeeperEntry(): SessionSummary? =
    fleet.sessions.values.firstOrNull { it.isFireKeeper && it.host_status != HostStatus.HOST_STATUS_NOT_RUNNING } ?:
        fireKeeperSwap?.request?.previous?.let { fleet.sessions[it.key()] }

fun Fleet.fireKeeperSwapEnvs(): List<Env> = envs.values.filter {
    it.status == EnvStatus.ENV_STATUS_ONLINE && it.host_kind == "runtime" &&
        FIRE_KEEPER_SWAP_CAP in it.caps && machines[it.machine_id]?.hub_id.isNullOrEmpty()
}.sortedWith(compareBy<Env> { it.machine_id }.thenBy { it.env_id })

fun fireKeeperSwapLaunchers(launchers: List<Launcher>, current: SessionSummary, sameEnv: Boolean): List<Launcher> =
    launchers.filter {
        !sameEnv || if (current.launcher.isEmpty()) it.agent != current.agent else it.name != current.launcher
    }.sortedBy { it.agent == current.agent }

fun FireKeeperSwapPhase?.blocksSwap(): Boolean = when (this) {
    FireKeeperSwapPhase.FIRE_KEEPER_SWAP_PHASE_WAITING,
    FireKeeperSwapPhase.FIRE_KEEPER_SWAP_PHASE_HANDOFF,
    FireKeeperSwapPhase.FIRE_KEEPER_SWAP_PHASE_ENDING,
    FireKeeperSwapPhase.FIRE_KEEPER_SWAP_PHASE_STARTING,
    FireKeeperSwapPhase.FIRE_KEEPER_SWAP_PHASE_UNKNOWN -> true
    else -> false
}
