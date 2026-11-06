package app.bonfire.data

import app.bonfire.net.LinkStatus
import bonfire.v1.Env
import bonfire.v1.HostStatus
import bonfire.v1.Machine
import bonfire.v1.SessionRef
import bonfire.v1.SessionRole
import bonfire.v1.SessionSummary
import bonfire.v1.Welcome
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

/** 跟 Keeper 说's places (docs/layout.md §11.2): never a same-named project on another hub or machine. */
class KeeperTargetsTest {
    private val keeper = SessionRole.SESSION_ROLE_KEEPER
    private val worker = SessionRole.SESSION_ROLE_WORKER

    private fun session(
        id: String, project: String, machine: String, updated: Long, role: SessionRole = SessionRole.SESSION_ROLE_UNSPECIFIED,
        env: String = "native", cwd: String = "/home/me/$project", ended: Boolean = false,
    ) = SessionSummary(
        ref = SessionRef(machine_id = machine, env_id = env, session_id = id), workspace_name = project, cwd = cwd, role = role, updated_at_ms = updated,
        host_status = if (ended) HostStatus.HOST_STATUS_NOT_RUNNING else HostStatus.HOST_STATUS_IDLE,
    )

    private fun hub(
        id: String, name: String, machines: Map<String, String>, sessions: List<SessionSummary>,
        teams: Boolean = true, role: String = "owner", envs: List<Env> = emptyList(),
    ) = HubState(
        HubAccount("https://$id.example.com", id, name, "d1", role, "t"),
        LinkStatus.Online(Welcome(capabilities = if (teams) listOf(TEAMS_CAP) else emptyList())),
        Fleet(
            rev = 1,
            machines = machines.map { (mid, n) -> mid to Machine(machine_id = mid, name = n) }.toMap(),
            envs = envs.associateBy { it.machine_id + "/" + it.env_id },
            sessions = sessions.associateBy { it.ref.key() },
        ),
    )

    // The bug: tidepool on two hubs, the keeper on the other one.
    private val home = hub(
        "home", "Firelink", mapOf("m1" to "mac-mini", "m2" to "dev-box"),
        listOf(
            session("a", "tidepool", "m1", updated = 10),
            session("b", "tidepool", "m2", updated = 20, role = keeper),
            session("c", "notes", "m1", updated = 5),
        ),
    )
    private val work = hub(
        "work", "work", mapOf("w1" to "mac-mini"),
        listOf(
            session("k", "tidepool", "w1", updated = 40, role = keeper),
            session("d", "tidepool", "w1", updated = 30),
        ),
    )

    @Test
    fun aSameNamedProjectIsAPlaceOnEachHubAndMachine() {
        val t = keeperTargets(listOf(home, work), now = 0)
        assertEquals(listOf("work|w1/native|tidepool", "home|m2/native|tidepool", "home|m1/native|tidepool", "home|m1/native|notes"), t.map { it.id })
        assertEquals(
            listOf("tidepool · mac-mini · work", "tidepool · dev-box · Firelink", "tidepool · mac-mini · Firelink", "notes · mac-mini · Firelink"),
            t.map { it.label(manyHubs = true) },
        )
        assertEquals("tidepool · mac-mini", t[2].label(manyHubs = false))
    }

    @Test
    fun aKeeperCountsOnItsOwnHubAndMachineAlone() {
        val t = keeperTargets(listOf(home, work), now = 0).associateBy { it.id }
        // home's mac-mini: the keepers on work's mac-mini and on dev-box are not it.
        val mini = t.getValue("home|m1/native|tidepool")
        assertNull(mini.keeper)
        assertEquals("还没有 Keeper，会在 mac-mini 上开一个", mini.line)
        assertEquals("home|m2/native/b", t.getValue("home|m2/native|tidepool").keeper?.id)
        assertEquals("dev-box 上的 Keeper", t.getValue("home|m2/native|tidepool").line)
        assertEquals("work|w1/native/k", t.getValue("work|w1/native|tidepool").keeper?.id)
    }

    @Test
    fun askCarriesTheMachineEnvAndDirectory() {
        val mini = keeperTargets(listOf(home, work), now = 0).first { it.id == "home|m1/native|tidepool" }
        val ask = mini.ask("修一下登录")
        assertEquals("tidepool", ask.project)
        assertEquals("m1", ask.machine_id)
        assertEquals("native", ask.env_id)
        assertEquals("/home/me/tidepool", ask.cwd)
        assertEquals("修一下登录", ask.text)
        assertEquals("home", mini.hubId)
    }

    @Test
    fun fromAMachinePicksThatPlace() {
        val t = keeperTargets(listOf(home, work), now = 0)
        // 电脑 → mac-mini → tidepool on home: home's, though work's is newer and has a keeper.
        assertEquals("home|m1/native|tidepool", pickTarget(t, KeeperFrom("tidepool", "home", "m1"))?.id)
        assertEquals("home|m1/native|tidepool", pickTarget(t, KeeperFrom("tidepool", "home", "m1", "native"))?.id)
        // A keeper row: its own place.
        val k = placed(listOf(home, work), 0).first { it.id == "home|m2/native/b" }
        assertEquals("home|m2/native|tidepool", pickTarget(t, KeeperFrom.of(k))?.id)
        // Nothing of it there: none picked, not the same name elsewhere.
        assertNull(pickTarget(t, KeeperFrom("tidepool", "home", "m9")))
        assertNull(pickTarget(t, KeeperFrom("tidepool", "gone", "m1")))
    }

    @Test
    fun withoutAMachineTheLatest() {
        val t = keeperTargets(listOf(home, work), now = 0)
        // A project page across hubs: the project's latest place, shown and changeable.
        assertEquals("work|w1/native|tidepool", pickTarget(t, KeeperFrom("tidepool"))?.id)
        assertEquals("home|m1/native|notes", pickTarget(t, KeeperFrom("notes"))?.id)
        // The "+", the empty page: the latest of all.
        assertEquals("work|w1/native|tidepool", pickTarget(t, null)?.id)
        assertEquals("work|w1/native|tidepool", pickTarget(t, KeeperFrom())?.id)
    }

    @Test
    fun twoMachinesOfOneHubAndTwoEnvsOfOneMachine() {
        val h = hub(
            "home", "Firelink", mapOf("m1" to "my-mac", "m2" to "my-box"),
            listOf(
                session("a", "bonfire", "m1", updated = 10),
                session("p", "bonfire", "m1", updated = 30, env = "plugin:plaza"),
                session("b", "bonfire", "m2", updated = 20),
                session("k", "bonfire", "m2", updated = 5, role = keeper),
                session("k1", "bonfire", "m1", updated = 3, role = keeper),
            ),
            envs = listOf(Env(machine_id = "m1", env_id = "plugin:plaza", name = "plaza")),
        )
        val t = keeperTargets(listOf(h), now = 0)
        assertEquals(listOf("home|m1/plugin:plaza|bonfire", "home|m2/native|bonfire", "home|m1/native|bonfire"), t.map { it.id })
        // One hub: no hub name; an env that is not native: its name.
        assertEquals(listOf("bonfire · my-mac · plaza", "bonfire · my-box", "bonfire · my-mac"), t.map { it.label(manyHubs = false) })
        // my-box's keeper is not my-mac's; my-mac's native one is not plaza's.
        assertEquals(listOf(null, "home|m2/native/k", "home|m1/native/k1"), t.map { it.keeper?.id })
        assertEquals("还没有 Keeper，会在 my-mac · plaza 上开一个", t[0].line)
        assertEquals("my-mac 上的 Keeper", t[2].line)
        val plaza = t[0].ask("看看看板")
        assertEquals("m1" to "plugin:plaza", plaza.machine_id to plaza.env_id)
        // The project page: a keeper per env too.
        val k1 = placed(listOf(h), 0).first { it.id == "home|m1/native/k1" }
        assertEquals("my-mac", keeperPlace(k1, listOf(h)))
        // From my-mac: native there, though plaza is newer.
        assertEquals("home|m1/native|bonfire", pickTarget(t, KeeperFrom("bonfire", "home", "m1", "native"))?.id)
        // From my-mac, env not known: its latest.
        assertEquals("home|m1/plugin:plaza|bonfire", pickTarget(t, KeeperFrom("bonfire", "home", "m1"))?.id)
    }

    @Test
    fun onlyHubsThatCanAndNoEndedKeepers() {
        val old = hub("old", "old", mapOf("o1" to "pc"), listOf(session("x", "tidepool", "o1", updated = 99)), teams = false)
        val limited = hub("lim", "lim", mapOf("l1" to "pc"), listOf(session("y", "tidepool", "l1", updated = 98)), role = "limited")
        val done = hub("home", "Firelink", mapOf("m1" to "my-mac"), listOf(session("k", "tidepool", "m1", updated = 1, role = keeper, ended = true)))
        val t = keeperTargets(listOf(old, limited, done), now = 0)
        assertEquals(listOf("home|m1/native|tidepool"), t.map { it.id })
        assertNull(t.single().keeper)
    }

    @Test
    fun aNewKeeperStartsWhereTheLatestNonWorkerRan() {
        val h = hub(
            "home", "Firelink", mapOf("m1" to "my-mac"),
            listOf(
                session("l", "bonfire", "m1", updated = 10, cwd = "/home/me/bonfire"),
                session("w", "bonfire", "m1", updated = 20, role = worker, cwd = "/home/me/bonfire/.worktrees/w"),
            ),
        )
        assertEquals("/home/me/bonfire", keeperTargets(listOf(h), now = 0).single().cwd)
    }

    @Test
    fun theListKeepsThePickedOne() {
        val t = keeperTargets(listOf(home, work), now = 0)
        val last = t.last()
        assertEquals(t.take(2) + last, shownTargets(t, last, limit = 2))
        assertEquals(t.take(2), shownTargets(t, t[1], limit = 2))
        assertEquals(t.take(2), shownTargets(t, null, limit = 2))
    }

    @Test
    fun fromSurvivesSaving() {
        val f = KeeperFrom("a|b c", "home", "m1", "plugin:plaza")
        assertEquals(f, KeeperFrom.decode(f.encode()))
        assertEquals(KeeperFrom("tidepool"), KeeperFrom.decode(KeeperFrom("tidepool").encode()))
    }

    @Test
    fun aKeepersPlaceNamesItsEnvOffNative() {
        val h = hub(
            "home", "Firelink", mapOf("m1" to "my-mac"),
            listOf(session("k", "bonfire", "m1", updated = 1, role = keeper, env = "plugin:plaza"), session("n", "bonfire", "m1", updated = 2, role = keeper)),
            envs = listOf(Env(machine_id = "m1", env_id = "plugin:plaza", name = "plaza")),
        )
        val all = placed(listOf(h), 0)
        assertEquals("my-mac · plaza", keeperPlace(all.first { it.id == "home|m1/plugin:plaza/k" }, listOf(h)))
        assertEquals(listOf("home|m1/native/n", "home|m1/plugin:plaza/k"), ProjectHome.of(all).keepers.map { it.id })
    }

    @Test
    fun aKeepersPlaceNamesTheHubWhenThereAreTwo() {
        val k = placed(listOf(home, work), 0).first { it.id == "work|w1/native/k" }
        assertEquals("mac-mini · work", keeperPlace(k, listOf(home, work)))
        assertEquals("mac-mini", keeperPlace(k, listOf(work)))
    }

    @Test
    fun theTreeHasAKeeperPerPlace() {
        val tree = app.bonfire.ui.projectTree(placed(listOf(home, work), 0))
        assertEquals(listOf("work|w1/native/k", "home|m2/native/b"), tree.single { it.name == "tidepool" }.keepers.map { it.id })
    }

    @Test
    fun theProjectPageHasAKeeperPerPlace() {
        val all = placed(listOf(home, work), 0).filter { it.project == "tidepool" }
        assertEquals(listOf("work|w1/native/k", "home|m2/native/b"), ProjectHome.of(all).keepers.map { it.id })
    }
}
