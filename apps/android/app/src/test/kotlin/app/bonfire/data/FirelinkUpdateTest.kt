package app.bonfire.data

import app.bonfire.net.LinkStatus
import bonfire.v1.HubUpdate
import bonfire.v1.Welcome
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

/** A newer firelink in the 管理 rows (docs/protocol.md §3.6). */
class FirelinkUpdateTest {
    private fun hub(id: String, name: String, update: HubUpdate?, role: String = "owner") = HubState(
        HubAccount("https://$id.example.com", id, name, "d1", role, "t"), LinkStatus.Online(Welcome(update = update)), Fleet(),
        firelinkUpdate = update.offered(),
    )

    @Test
    fun buildZeroIsNone() {
        assertNull((null as HubUpdate?).offered())
        // An event saying the newer build is gone, or a welcome without one.
        assertNull(HubUpdate(version = "", build = 0).offered())
        assertNull(Welcome().update.offered())
        assertEquals(412L, HubUpdate(version = "0.4.0", build = 412).offered()?.build)
    }

    @Test
    fun line() {
        val u = HubUpdate(version = "0.4.0", build = 412)
        assertEquals("0.4.0（build 412）", firelinkUpdateLine("home", u, severalHubs = false))
        assertEquals("home · 0.4.0（build 412）", firelinkUpdateLine("home", u, severalHubs = true))
        assertEquals("build 412", firelinkUpdateLine("home", HubUpdate(build = 412), severalHubs = false))
    }

    @Test
    fun onlyOwnersAndHubsWithOne() {
        val states = listOf(
            hub("home", "home", HubUpdate(version = "0.4.0", build = 412)),
            hub("work", "work", null),
            hub("lab", "lab", HubUpdate(version = "0.4.0", build = 412), role = "limited"),
            hub("old", "old", HubUpdate(version = "", build = 0)),
        )
        assertEquals(listOf("home"), states.firelinkUpdates().map { it.first.account.hubId })
    }
}
