package app.bonfire.data

import bonfire.v1.FleetUpdate
import bonfire.v1.LinkedSpace
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class SpacesTest {
    private class MemoryActiveHubStore(initial: String? = null) : ActiveHubStore {
        private var saved: String? = initial
        override fun load(): String? = saved
        override fun save(hubId: String?) {
            saved = hubId
        }
    }

    private fun fakeHub(
        id: String,
        name: String,
        url: String = "https://$id.example.com",
        pin: String = "",
        relayed: Boolean = false,
    ) = HubState(
        account = HubAccount(url, id, name, "d1", "owner", "tok", pin),
        fleet = Fleet(),
        relayed = relayed,
    )

    @Test
    fun activeSpacePersistsSelectionAndFallsBackToFirstPairedOrNextOnRemoval() {
        val store = MemoryActiveHubStore()
        val first = ActiveSpace(store)
        val order = listOf("personal", "work", "lab")
        val states = listOf(fakeHub("personal", "个人"), fakeHub("work", "公司"), fakeHub("lab", "实验室"))

        // Defaults to the first paired hub and persists it.
        assertEquals("personal", first.reconcile(states))
        assertEquals("personal", store.load())

        // Selecting another hub persists across a fresh ActiveSpace instance.
        first.select("work")
        val reloaded = ActiveSpace(store)
        assertEquals("work", reloaded.resolve(states))

        // Removing the active middle hub falls back to the next hub ("lab").
        assertEquals("lab", reloaded.onRemove("work", order))
        assertEquals("lab", store.load())

        // Removing the active last hub wraps to the first remaining hub ("personal").
        assertEquals("personal", reloaded.onRemove("lab", listOf("personal", "lab")))
        assertEquals("personal", store.load())

        // Removing an inactive hub leaves the active hub untouched.
        reloaded.select("work")
        assertEquals("work", reloaded.onRemove("personal", listOf("personal", "work")))

        // Removing the last remaining hub clears the active hub id.
        assertNull(reloaded.onRemove("work", listOf("work")))
        assertNull(store.load())

        // Unknown persisted id reconciles back to the first paired hub.
        val staleStore = MemoryActiveHubStore("removed-hub")
        val stale = ActiveSpace(staleStore)
        assertEquals("personal", stale.reconcile(states))
        assertEquals("personal", staleStore.load())
    }

    @Test
    fun notificationRoutingPrefersHubIdAndSelectsSpaceBeforeDestination() {
        assertEquals("work", Spaces.pushHubId(mapOf("hub_id" to "work", "hub" to "personal")))
        assertEquals("personal", Spaces.pushHubId(mapOf("hub" to "personal")))
        assertNull(Spaces.pushHubId(mapOf("hub_id" to "  ", "hub" to "")))

        val warpRoute = Spaces.parseNotificationRoute("bonfire://warp/work/m1/native/s1")
        assertEquals(NotificationRoute(hubId = "work", warp = "work|m1/native/s1"), warpRoute)

        val spaceRoute = Spaces.parseNotificationRoute("bonfire://space/work")
        assertEquals(NotificationRoute(hubId = "work", spaceOnly = true), spaceRoute)

        val projectQueryRoute = Spaces.parseNotificationRoute("bonfire://project/bonfire?hub_id=work")
        assertEquals(NotificationRoute(hubId = "work", project = "bonfire"), projectQueryRoute)

        val projectPathRoute = Spaces.parseNotificationRoute("bonfire://project/work/bonfire")
        assertEquals(NotificationRoute(hubId = "work", project = "bonfire"), projectPathRoute)

        val homeRoute = Spaces.parseNotificationRoute("bonfire://home/needs_you", extras = mapOf("hub" to "work"))
        assertEquals(NotificationRoute(hubId = "work", homeTab = true, homeNeedsYou = true), homeRoute)

        val pushExtrasSession = Spaces.parseNotificationRoute(null, extras = mapOf("hub_id" to "work", "session" to "m1/native/s2"))
        assertEquals(NotificationRoute(hubId = "work", warp = "work|m1/native/s2"), pushExtrasSession)

        val legacyExtrasProject = Spaces.parseNotificationRoute(null, extras = mapOf("hub" to "personal", "project_name" to "bonfire"))
        assertEquals(NotificationRoute(hubId = "personal", project = "bonfire"), legacyExtrasProject)

        val spaceWaitingExtras = Spaces.parseNotificationRoute(
            null,
            extras = mapOf(
                "kind" to "space_waiting",
                "hub" to "work",
                "hub_name" to "公司",
                "waiting" to "2",
                "link" to "bonfire://space/work",
            ),
        )
        assertEquals(NotificationRoute(hubId = "work", spaceOnly = true), spaceWaitingExtras)

        val approveRoute = Spaces.parseNotificationRoute("bonfire://approve?hub=https://hub.example.com&req=r1&code=1234")
        assertEquals(
            NotificationRoute(approveLink = ApproveLink("https://hub.example.com", "r1", "1234")),
            approveRoute,
        )

        val pairReqRoute = Spaces.parseNotificationRoute("bonfire://pair-request/work/req-9")
        assertEquals(NotificationRoute(hubId = "work", pairRequest = "req-9"), pairReqRoute)
        assertEquals(NotificationRoute(hubId = "work", pairRequest = "req-9"), Spaces.parseNotificationRoute("bonfire://pair_request/work/req-9"))

        val pairReqExtras = Spaces.parseNotificationRoute(
            null,
            extras = mapOf("kind" to "pair_request", "hub" to "work", "request_id" to "req-10"),
        )
        assertEquals(NotificationRoute(hubId = "work", pairRequest = "req-10"), pairReqExtras)
    }

    @Test
    fun decodesIncrementalLinkedSpaceUpdates() {
        var personalFleet = Fleet().apply(
            FleetUpdate(
                rev = 2,
                full = true,
                spaces = listOf(
                    LinkedSpace(hub_id = "work", name = "公司", waiting = 2, reachable = true, relay = true),
                    LinkedSpace(hub_id = "lab", name = "实验室", waiting = 0, reachable = true, relay = true),
                ),
            ),
        )
        assertEquals(2, personalFleet.spaces["work"]?.waiting)
        // Omitting `spaces` in an incremental update preserves the current copy.
        personalFleet = personalFleet.apply(FleetUpdate(rev = 3))
        assertEquals(2, personalFleet.spaces["work"]?.waiting)

        // Non-empty `spaces` replaces the table; `full = true` with empty clears it.
        val updated = personalFleet.apply(
            FleetUpdate(rev = 4, spaces = listOf(LinkedSpace(hub_id = "work", name = "公司", waiting = 0, reachable = false, relay = false))),
        )
        assertEquals(listOf("work"), updated.spaces.keys.toList())
        assertEquals(0, updated.spaces["work"]?.waiting)
        assertTrue(updated.apply(FleetUpdate(rev = 5, full = true)).spaces.isEmpty())
    }

    @Test
    fun relayRouteUsesCachedDirectHubListingTargetWithRelayTrue() {
        fun withSpaces(h: HubState, vararg spaces: LinkedSpace) = h.copy(
            fleet = h.fleet.apply(FleetUpdate(rev = 2, full = true, spaces = spaces.toList())),
        )

        val workSelf = withSpaces(
            fakeHub("work", "公司"),
            LinkedSpace(hub_id = "work", relay = true, reachable = true),
        )
        val offlineRelay = withSpaces(
            fakeHub("offline", "离线"),
            LinkedSpace(hub_id = "work", relay = true, reachable = true),
        )
        val noRelayFlag = withSpaces(
            fakeHub("norelay", "只推不转"),
            LinkedSpace(hub_id = "work", relay = false, reachable = true, waiting = 1),
        )
        val missingTarget = withSpaces(
            fakeHub("other", "别的"),
            LinkedSpace(hub_id = "lab", relay = true, reachable = true),
        )
        val plaintextHttp = withSpaces(
            fakeHub("plain", "明文", url = "http://plain.example.com:8080"),
            LinkedSpace(hub_id = "work", relay = true, reachable = true),
        )
        val alreadyRelayed = withSpaces(
            fakeHub("hop", "二跳", relayed = true),
            LinkedSpace(hub_id = "work", relay = true, reachable = true),
        )

        // Rejected: self, relay=false, unlisted target, plaintext URL, already relayed.
        assertNull(
            Spaces.relayRoute(
                "work",
                listOf(workSelf, noRelayFlag, missingTarget, plaintextHttp, alreadyRelayed),
            ),
        )

        // A cached fleet works while its relay hub has no page wire.
        assertEquals("offline", Spaces.relayRoute("work", listOf(offlineRelay))?.viaHubId)

        // Prefer reachable=true when multiple relay hubs list the target.
        val unreachedRelay = withSpaces(
            fakeHub("p1", "备选", url = "https://p1.example.com:8443", pin = "sha256:" + "ab".repeat(32)),
            LinkedSpace(hub_id = "work", relay = true, reachable = false),
        )
        val reachedRelay = withSpaces(
            fakeHub("personal", "个人", url = "https://personal.example.com:9443", pin = "sha256:" + "cd".repeat(32)),
            LinkedSpace(hub_id = "work", relay = true, reachable = true),
        )
        val chosen = Spaces.relayRoute(
            "work",
            listOf(workSelf, noRelayFlag, unreachedRelay, reachedRelay),
        )
        assertEquals(
            RelayRoute(
                viaHubId = "personal",
                viaHubName = "个人",
                proxyHost = "personal.example.com",
                proxyPort = 9443,
                proxyPin = "sha256:" + "cd".repeat(32),
                proxyDeviceId = "d1",
                proxyToken = "tok",
            ),
            chosen,
        )

        // Default TLS port 443 when omitted in proxy hub URL.
        val defaultPort = Spaces.relayRoute("work", listOf(withSpaces(fakeHub("personal", "个人"), LinkedSpace(hub_id = "work", relay = true))))
        assertEquals(443, defaultPort?.proxyPort)
    }
}
