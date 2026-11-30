package app.bonfire.data

import app.bonfire.net.LinkStatus
import app.bonfire.ui.homeOf
import app.bonfire.ui.needsYouCount
import bonfire.v1.Attention
import bonfire.v1.Board
import bonfire.v1.BoardColumn
import bonfire.v1.Env
import bonfire.v1.FleetUpdate
import bonfire.v1.Interaction
import bonfire.v1.InteractionState
import bonfire.v1.LinkedSpace
import bonfire.v1.Machine
import bonfire.v1.PermissionRequest
import bonfire.v1.SessionRef
import bonfire.v1.SessionRole
import bonfire.v1.SessionState
import bonfire.v1.SessionSummary
import bonfire.v1.Welcome
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale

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
        sessions: List<SessionSummary> = emptyList(),
        interactions: List<Interaction> = emptyList(),
        envs: List<Env> = emptyList(),
        status: LinkStatus = LinkStatus.Online(Welcome(hub_name = name, capabilities = listOf(BRIEFS_CAP, TEAMS_CAP))),
        heardAt: Long = 10_000L,
        url: String = "https://$id.example.com",
        pin: String = "",
        transport: SpaceTransport = SpaceTransport.Direct,
        machines: Map<String, Machine> = mapOf(
            "m1" to Machine(machine_id = "m1", name = "my-mac", online = true),
        ),
    ) = HubState(
        account = HubAccount(url, id, name, "d1", "owner", "tok", pin),
        status = status,
        fleet = Fleet(
            rev = 1,
            machines = machines,
            envs = envs.associateBy { "${it.machine_id}/${it.env_id}" },
            sessions = sessions.associateBy { it.ref.key() },
            interactions = interactions.associateBy { it.id },
        ),
        heardAt = heardAt,
        transport = transport,
    )

    private fun session(
        id: String,
        project: String,
        waiting: Boolean = false,
        role: SessionRole = SessionRole.SESSION_ROLE_UNSPECIFIED,
        envId: String = "native",
    ) = SessionSummary(
        ref = SessionRef(machine_id = "m1", env_id = envId, session_id = id),
        title = id,
        workspace_name = project,
        role = role,
        state = if (waiting) SessionState.SESSION_STATE_NEEDS_YOU else SessionState.SESSION_STATE_WORKING,
        attention = if (waiting) Attention.ATTENTION_WAITING_ON_YOU else Attention.ATTENTION_RUNNING,
        updated_at_ms = 100L,
    )

    private fun pendingCard(id: String, sessionId: String) = Interaction(
        id = id,
        session = SessionRef(machine_id = "m1", env_id = "native", session_id = sessionId),
        state = InteractionState.INTERACTION_STATE_PENDING,
        permission = PermissionRequest(tool_name = "Bash", summary = "echo ok"),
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
    fun scopingSeparatesSameNamedProjectsBadgesKeepersAndBoardsAcrossHubs() {
        val personal = fakeHub(
            "personal",
            "个人",
            sessions = listOf(
                session("p1", "bonfire", waiting = true),
                session("pk", "bonfire", waiting = false, role = SessionRole.SESSION_ROLE_KEEPER),
            ),
            interactions = listOf(pendingCard("ix-p", "p1")),
        )
        val work = fakeHub(
            "work",
            "公司",
            sessions = listOf(
                session("w1", "bonfire", waiting = true),
                session("w2", "bonfire", waiting = true),
                session("wk", "bonfire", waiting = false, role = SessionRole.SESSION_ROLE_KEEPER),
                session("wb", "bonfire", envId = "plugin:plaza"),
            ),
            interactions = listOf(
                pendingCard("ix-w1", "w1"),
                pendingCard("ix-w2", "w2"),
            ),
            envs = listOf(
                Env(
                    machine_id = "m1",
                    env_id = "plugin:plaza",
                    name = "plaza",
                    host_kind = "plugin",
                    caps = listOf("send", BOARD_CAP),
                    board = Board(listOf(BoardColumn(id = "todo", name = "待处理", droppable = true))),
                ),
            ),
        )
        val all = listOf(personal, work)
        val now = 15_000L

        val personalScoped = Spaces.scope(all, "personal")
        val personalProjects = Projects.group(placed(personalScoped, now))
        assertEquals(listOf("personal|m1/native/p1", "personal|m1/native/pk"),
            personalProjects.single { it.name == "bonfire" }.sessions.map { it.id })
        assertEquals(1, needsYouCount(personalScoped, now))
        assertEquals(1, homeOf(personalScoped, now).waitingCount)
        assertEquals(listOf("personal"), keeperTargets(personalScoped, now).map { it.hubId }.distinct())
        assertTrue(BoardEnv.all(personalScoped, now).isEmpty())

        val workScoped = Spaces.scope(all, "work")
        val workProjects = Projects.group(placed(workScoped, now))
        assertEquals(
            listOf("work|m1/native/w1", "work|m1/native/w2", "work|m1/native/wk", "work|m1/plugin:plaza/wb"),
            workProjects.single { it.name == "bonfire" }.sessions.map { it.id },
        )
        assertEquals(2, needsYouCount(workScoped, now))
        assertEquals(2, homeOf(workScoped, now).waitingCount)
        assertEquals(listOf("work"), keeperTargets(workScoped, now).map { it.hubId }.distinct())
        assertEquals(listOf("work"), BoardEnv.all(workScoped, now).map { it.hubId })
        assertEquals(listOf("work|m1/plugin:plaza"), BoardEnv.all(workScoped, now).map { it.id })
    }

    @Test
    fun switcherHiddenForSingleHubAndRedDotShowsOnlyOtherWaitingHubs() {
        val now = 20_000L
        val personal = fakeHub("personal", "个人", sessions = listOf(session("p1", "bonfire", waiting = true)))
        assertTrue(Spaces.switcher(emptyList(), null, now).isEmpty())
        assertTrue(Spaces.switcher(listOf(personal), "personal", now).isEmpty())

        val workWaiting = fakeHub(
            "work",
            "公司",
            sessions = listOf(session("w1", "repo", waiting = true)),
            interactions = listOf(pendingCard("ix-w", "w1")),
        )
        val labQuiet = fakeHub(
            "lab",
            "实验室",
            sessions = listOf(session("l1", "lab", waiting = false)),
        )
        val items = Spaces.switcher(listOf(personal, workWaiting, labQuiet), activeHubId = "personal", now = now)
        assertEquals(listOf("personal", "work", "lab"), items.map { it.hubId })
        assertTrue(items[0].active)
        assertFalse(items[0].hasWaiting) // active hub never shows an "other space" red dot
        assertFalse(items[1].active)
        assertTrue(items[1].hasWaiting)
        assertFalse(items[2].active)
        assertFalse(items[2].hasWaiting)
    }

    @Test
    fun unreachableNoticeFormatsSpaceNameAndCacheTime() {
        val now = 1_700_000_000_000L
        val sameDayHeard = now - 600_000L
        val olderDayHeard = now - 3 * 24 * 60 * 60_000L
        val offlineStatus = LinkStatus.Offline(since = now - 10_000L, reason = "io")

        val online = fakeHub("personal", "个人", status = LinkStatus.Online(Welcome()), heardAt = sameDayHeard)
        assertNull(Spaces.unreachableNotice(online, now))

        val brieflyOffline = fakeHub("personal", "个人", status = LinkStatus.Offline(since = now - 2_000L, reason = "io"), heardAt = sameDayHeard)
        assertNull(Spaces.unreachableNotice(brieflyOffline, now))

        val rejected = fakeHub("personal", "个人", status = LinkStatus.Rejected(code = 401), heardAt = sameDayHeard)
        assertNull(Spaces.unreachableNotice(rejected, now))

        val cachedSameDay = fakeHub("work", "公司", status = offlineStatus, heardAt = sameDayHeard)
        val expectedHm = SimpleDateFormat("HH:mm", Locale.getDefault()).format(Date(sameDayHeard))
        assertEquals("连不上 公司，显示的是 $expectedHm 的缓存", Spaces.unreachableNotice(cachedSameDay, now))

        val cachedOlderDay = fakeHub("work", "公司", status = offlineStatus, heardAt = olderDayHeard)
        val expectedMdHm = SimpleDateFormat("MM/dd HH:mm", Locale.getDefault()).format(Date(olderDayHeard))
        assertEquals("连不上 公司，显示的是 $expectedMdHm 的缓存", Spaces.unreachableNotice(cachedOlderDay, now))

        val neverHeard = fakeHub("work", "公司", status = offlineStatus, heardAt = 0L)
        assertEquals("连不上 公司，显示的是缓存", Spaces.unreachableNotice(neverHeard, now))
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
    fun linkedSpaceWaitingLightsRedDotAndDecodesIncrementalUpdates() {
        val now = 20_000L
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

        val personal = fakeHub("personal", "个人").copy(fleet = personalFleet)
        val workOffline = fakeHub(
            "work",
            "公司",
            status = LinkStatus.Offline(since = now - 10_000L, reason = "io"),
        )
        val labOffline = fakeHub(
            "lab",
            "实验室",
            status = LinkStatus.Offline(since = now - 10_000L, reason = "io"),
        )

        val items = Spaces.switcher(listOf(personal, workOffline, labOffline), activeHubId = "personal", now = now)
        assertEquals(listOf("personal", "work", "lab"), items.map { it.hubId })
        assertTrue(items[1].hasWaiting)
        assertFalse(items[2].hasWaiting)

        // When target comes online with its own clean fleet, live own fleet wins over stale LinkedSpace waiting.
        val workCleanOnline = fakeHub("work", "公司", transport = SpaceTransport.Relay("personal", "个人"))
        val onlineItems = Spaces.switcher(listOf(personal, workCleanOnline), activeHubId = "work", now = now)
        assertEquals("经个人中转", onlineItems[1].relayDescription)
        assertFalse(onlineItems[1].hasWaiting)

        // When the relaying hub itself is offline, cached LinkedSpace does not raise a red dot.
        val personalOffline = personal.copy(status = LinkStatus.Offline(since = now - 10_000L, reason = "io"))
        val offlineItems = Spaces.switcher(listOf(personalOffline, workOffline), activeHubId = "personal", now = now)
        assertFalse(offlineItems[1].hasWaiting)
        assertNull(onlineItems[0].relayDescription)

        // Non-empty `spaces` replaces the table; `full = true` with empty clears it.
        val updated = personalFleet.apply(
            FleetUpdate(rev = 4, spaces = listOf(LinkedSpace(hub_id = "work", name = "公司", waiting = 0, reachable = false, relay = false))),
        )
        assertEquals(listOf("work"), updated.spaces.keys.toList())
        assertEquals(0, updated.spaces["work"]?.waiting)
        assertTrue(updated.apply(FleetUpdate(rev = 5, full = true)).spaces.isEmpty())
    }

    @Test
    fun relayRouteRequiresOnlineOtherHubListingTargetWithRelayTrue() {
        fun withSpaces(h: HubState, vararg spaces: LinkedSpace) = h.copy(
            fleet = h.fleet.apply(FleetUpdate(rev = 2, full = true, spaces = spaces.toList())),
        )

        val workSelf = withSpaces(
            fakeHub("work", "公司"),
            LinkedSpace(hub_id = "work", relay = true, reachable = true),
        )
        val offlineRelay = withSpaces(
            fakeHub("offline", "离线", status = LinkStatus.Offline(since = 0L, reason = "io")),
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
            fakeHub("hop", "二跳", transport = SpaceTransport.Relay("personal", "个人")),
            LinkedSpace(hub_id = "work", relay = true, reachable = true),
        )

        // Rejected: self, offline hub, relay=false, unlisted target, plaintext URL, already relayed.
        assertNull(
            Spaces.relayRoute(
                "work",
                listOf(workSelf, offlineRelay, noRelayFlag, missingTarget, plaintextHttp, alreadyRelayed),
            ),
        )

        // Selects valid online hub listing target with relay=true and prefers reachable=true.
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
            listOf(workSelf, offlineRelay, noRelayFlag, unreachedRelay, reachedRelay),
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
