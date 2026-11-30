package app.bonfire.data

import bonfire.v1.Env
import bonfire.v1.EnvStatus
import bonfire.v1.FireKeeperSwapPhase
import bonfire.v1.Launcher
import bonfire.v1.Machine
import bonfire.v1.SessionSummary
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class FireKeeperSwapTest {
    @Test fun onlyLocalCapableRuntimeEnvironmentsAreOffered() {
        val env = Env(machine_id = "local", env_id = "runtime", status = EnvStatus.ENV_STATUS_ONLINE,
            host_kind = "runtime", caps = listOf(FIRE_KEEPER_SWAP_CAP))
        val fleet = Fleet(
            machines = mapOf("remote" to Machine(machine_id = "remote", hub_id = "chained")),
            envs = mapOf(
                "local/runtime" to env,
                "local/old" to env.copy(env_id = "old", caps = emptyList()),
                "local/off" to env.copy(env_id = "off", status = EnvStatus.ENV_STATUS_OFFLINE),
                "remote/runtime" to env.copy(machine_id = "remote"),
            ),
        )
        assertEquals(listOf(env), fleet.fireKeeperSwapEnvs())
    }

    @Test fun offersDifferentAgentFirstAndBlocksOnUncertainLaunch() {
        val previous = SessionSummary(agent = "agy", launcher = "agy-local")
        val launchers = listOf(Launcher(name = "agy-local", agent = "agy"),
            Launcher(name = "agy-other", agent = "agy"), Launcher(name = "claude", agent = "claude"))
        assertEquals(listOf("claude", "agy-other"), fireKeeperSwapLaunchers(launchers, previous, true).map { it.name })
        assertEquals(listOf("claude", "agy-local", "agy-other"), fireKeeperSwapLaunchers(launchers, previous, false).map { it.name })
        assertTrue(FireKeeperSwapPhase.FIRE_KEEPER_SWAP_PHASE_UNKNOWN.blocksSwap())
        assertFalse(FireKeeperSwapPhase.FIRE_KEEPER_SWAP_PHASE_SUCCEEDED.blocksSwap())
    }
}
