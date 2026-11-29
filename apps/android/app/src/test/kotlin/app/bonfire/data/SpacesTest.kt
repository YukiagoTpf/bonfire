package app.bonfire.data

import app.bonfire.net.LinkStatus
import app.bonfire.ui.homeOf
import app.bonfire.ui.needsYouCount
import bonfire.v1.Attention
import bonfire.v1.Board
import bonfire.v1.BoardColumn
import bonfire.v1.Env
import bonfire.v1.Interaction
import bonfire.v1.InteractionState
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
        machines: Map<String, Machine> = mapOf(
            "m1" to Machine(machine_id = "m1", name = "my-mac", online = true),
        ),
    ) = HubState(
        account = HubAccount("https://$id.example.com", id, name, "d1", "owner", "tok"),
        status = status,
        fleet = Fleet(
            rev = 1,
            machines = machines,
            envs = envs.associateBy { "${it.machine_id}/${it.env_id}" },
            sessions = sessions.associateBy { it.ref.key() },
            interactions = interactions.associateBy { it.id },
        ),
        heardAt = heardAt,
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
    }
}
