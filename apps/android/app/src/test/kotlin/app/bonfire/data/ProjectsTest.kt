package app.bonfire.data

import app.bonfire.net.LinkStatus
import bonfire.v1.FleetUpdate
import bonfire.v1.HostStatus
import bonfire.v1.Machine
import bonfire.v1.SessionRef
import bonfire.v1.SessionState
import bonfire.v1.SessionSummary
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class ProjectsTest {
    private fun session(
        id: String, state: SessionState = SessionState.SESSION_STATE_IDLE, updated: Long = 1,
        workspace: String = "", cwd: String = "", machine: String = "m1", avatar: String = "",
    ) = SessionSummary(
        ref = SessionRef(machine_id = machine, env_id = "native", session_id = id), state = state, updated_at_ms = updated,
        workspace_name = workspace, cwd = cwd, repo_avatar = avatar,
    )

    private fun placed(s: SessionSummary, hub: String = "h1", machine: String = "my-mac", stale: Boolean = false) = Placed(hub, s, machine, stale)

    @Test
    fun projectIsTheWorkspaceElseTheDirectory() {
        assertEquals("bonfire", projectName(session("a", workspace = "bonfire", cwd = "/home/me/other")))
        assertEquals("proj", projectName(session("a", cwd = "/home/me/proj/")))
        assertEquals("proj", projectName(session("a", cwd = "C:\\Users\\me\\proj")))
        assertEquals("work", projectName(session("a", workspace = "  work ")))
        assertEquals(OTHER_PROJECT, projectName(session("a")))
    }

    @Test
    fun sameNameMergesAcrossMachinesAndHubs() {
        val all = listOf(
            placed(session("claude:a", workspace = "bonfire", updated = 10), hub = "home", machine = "my-mac"),
            placed(session("codex:b", workspace = "bonfire", updated = 30, machine = "m2"), hub = "work", machine = "my-pc"),
            placed(session("pi:c", cwd = "/srv/bonfire", updated = 20), hub = "home", machine = "my-vps"),
            placed(session("claude:d", workspace = "notes", updated = 5)),
        )
        val projects = Projects.group(all)
        assertEquals(listOf("bonfire", "notes"), projects.map { it.name })
        val bonfire = projects[0]
        assertEquals(3, bonfire.sessions.size)
        // The machine used last comes first; the session used last is where a new one starts.
        assertEquals(listOf("my-pc", "my-vps", "my-mac"), bonfire.machines)
        assertEquals("codex:b", bonfire.latest?.s?.ref?.session_id)
        assertEquals(30L, bonfire.lastActive)
    }

    @Test
    fun namesSortRegardlessOfCase() {
        val all = listOf("zeta", "Alpha", "beta").map { placed(session(it, workspace = it)) }
        assertEquals(listOf("Alpha", "beta", "zeta"), Projects.group(all).map { it.name })
    }

    @Test
    fun recentKeepsTheLatestFew() {
        val all = (1..10).map { placed(session("s$it", workspace = "p$it", updated = it.toLong())) }
        val recent = Projects.recent(Projects.group(all), limit = 3)
        assertEquals(listOf("p10", "p9", "p8"), recent.map { it.name })
    }

    @Test
    fun aProjectsPageGoesByState() {
        val ws = "bonfire"
        val all = listOf(
            placed(session("idle", SessionState.SESSION_STATE_IDLE, 50, ws)),
            placed(session("waiting", SessionState.SESSION_STATE_IDLE, 10, ws).copy(waiting = true)),
            placed(session("working", SessionState.SESSION_STATE_WORKING, 40, ws)),
            placed(session("unread", SessionState.SESSION_STATE_UNREAD, 30, ws)),
            placed(session("needs", SessionState.SESSION_STATE_NEEDS_YOU, 20, ws)),
            placed(session("ended", SessionState.SESSION_STATE_OFFLINE, 60, ws).copy(host_status = HostStatus.HOST_STATUS_NOT_RUNNING)),
        )
        val p = Projects.group(all).single()
        assertEquals(listOf("needs", "unread", "working", "waiting", "idle"), p.running.map { it.s.ref?.session_id })
        assertEquals(listOf("ended"), p.ended.map { it.s.ref?.session_id })
        assertEquals(1, p.needsYou)
        assertEquals(1, p.working)
        assertEquals(1, p.unread)
    }

    @Test
    fun aHubOutOfReachCountsInNoState() {
        val p = Projects.group(listOf(placed(session("a", SessionState.SESSION_STATE_NEEDS_YOU, workspace = "x"), stale = true))).single()
        assertEquals(0, p.needsYou)
        assertEquals(SessionState.SESSION_STATE_UNKNOWN, p.running.single().state)
    }

    @Test
    fun nowShowsWhatGoesOnInOrder() {
        val all = listOf(
            // Working: by when the turn started, not by the last update.
            placed(session("w1", SessionState.SESSION_STATE_WORKING, 900).copy(turn_started_at_ms = 100)),
            placed(session("w2", SessionState.SESSION_STATE_WORKING, 300).copy(turn_started_at_ms = 200)),
            placed(session("u1", SessionState.SESSION_STATE_UNREAD, 5).copy(last_turn_ended_at_ms = 50)),
            placed(session("u2", SessionState.SESSION_STATE_UNREAD, 6).copy(last_turn_ended_at_ms = 60)),
            placed(session("n1", SessionState.SESSION_STATE_NEEDS_YOU, 7)),
            placed(session("z1", SessionState.SESSION_STATE_IDLE, 8).copy(waiting = true)),
            placed(session("idle", SessionState.SESSION_STATE_IDLE, 9)),
            // Out of reach: not known to be doing anything.
            placed(session("far", SessionState.SESSION_STATE_WORKING, 9), hub = "work", stale = true),
            // Ended: not going on.
            placed(session("gone", SessionState.SESSION_STATE_UNREAD, 9).copy(host_status = HostStatus.HOST_STATUS_NOT_RUNNING)),
        )
        val now = Now.of(all)
        assertEquals(listOf("n1"), now.needsYou.map { it.s.ref?.session_id })
        assertEquals(listOf("w2", "w1"), now.working.map { it.s.ref?.session_id })
        assertEquals(listOf("u2", "u1"), now.unread.map { it.s.ref?.session_id })
        assertEquals(listOf("z1"), now.waiting.map { it.s.ref?.session_id })
        assertEquals(listOf("idle"), now.recent.flatMap { it.sessions }.map { it.s.ref?.session_id })
        assertTrue(Now.of(emptyList()).isEmpty)
    }

    @Test
    fun recentAreTheLatestSeen() {
        val seen = (0 until 10).map { i ->
            placed(session("s$i", SessionState.SESSION_STATE_IDLE, 100).copy(last_turn_ended_at_ms = i.toLong()))
        }.toMutableList()
        // No turn ended yet: by its last change.
        seen[0] = placed(session("s0", SessionState.SESSION_STATE_IDLE, 50))
        val now = Now.of(seen + listOf(
            placed(session("ended", SessionState.SESSION_STATE_IDLE, 99).copy(host_status = HostStatus.HOST_STATUS_NOT_RUNNING)),
            placed(session("away", SessionState.SESSION_STATE_IDLE, 99), hub = "work", stale = true),
        ))
        assertEquals(1, now.recent.size)
        assertEquals(listOf("s0", "s9", "s8", "s7", "s6"), now.recent[0].sessions.map { it.s.ref?.session_id })
        assertTrue(now.isEmpty)
    }

    @Test
    fun recentGoBySourceMachine() {
        fun idle(id: String, machine: String, ended: Long, hub: String = "home") = Placed(
            hub, session(id, SessionState.SESSION_STATE_IDLE, 1).copy(
                ref = SessionRef(machine_id = machine, env_id = "native", session_id = id), last_turn_ended_at_ms = ended,
            ), machine,
        )
        // Same machine id on another hub: another machine.
        val now = Now.of(listOf(idle("a", "my-mac", 10), idle("b", "my-box", 30), idle("c", "my-mac", 20), idle("d", "my-mac", 5, hub = "work")))
        assertEquals(listOf("home|my-box", "home|my-mac", "work|my-mac"), now.recent.map { it.key })
        assertEquals(listOf("my-box", "my-mac", "my-mac"), now.recent.map { it.machine })
        assertEquals(listOf("c", "a"), now.recent[1].sessions.map { it.s.ref?.session_id })
    }

    @Test
    fun placedNamesMachinesAndSkipsChainedCopies() {
        val home = HubState(
            HubAccount("https://hub.example.com", "home", "home", "d1", "owner", "t"), LinkStatus.Connecting,
            Fleet().apply(FleetUpdate(rev = 1, full = true,
                machines = listOf(
                    Machine(machine_id = "m1", name = "my-mac"),
                    // The work hub's machine, chained through home.
                    Machine(machine_id = "work:m9", name = "my-pc", hub_id = "work", hub_name = "work"),
                ),
                sessions = listOf(session("claude:a", workspace = "bonfire"), session("codex:b", workspace = "bonfire", machine = "work:m9")),
            )),
        )
        val work = HubState(
            HubAccount("https://work.example.com", "work", "work", "d1", "owner", "t"), LinkStatus.Connecting,
            Fleet().apply(FleetUpdate(rev = 1, full = true,
                machines = listOf(Machine(machine_id = "m9", name = "my-pc")),
                sessions = listOf(session("codex:b", workspace = "bonfire", machine = "m9")),
            )),
        )
        // Work in reach: its machine comes from it, not through home.
        val all = placed(listOf(home, work), now = 0)
        assertEquals(setOf("home|m1/native/claude:a", "work|m9/native/codex:b"), all.map { it.id }.toSet())
        assertEquals(setOf("my-mac", "my-pc"), all.map { it.machine }.toSet())
        assertEquals(listOf("bonfire"), Projects.group(all).map { it.name })
    }

    @Test
    fun faceIsTheLatestSessionWithARepositoryPicture() {
        val all = listOf(
            placed(session("claude:a", workspace = "bonfire", updated = 10, avatar = "aaaa"), hub = "home"),
            // The latest of all, without a picture: not it.
            placed(session("codex:b", workspace = "bonfire", updated = 40), hub = "work"),
            placed(session("pi:c", workspace = "bonfire", updated = 30, avatar = "cccc", machine = "m2"), hub = "work"),
            placed(session("claude:d", workspace = "bonfire", updated = 20, avatar = "dddd")),
        )
        val face = Projects.group(all).single().face
        assertEquals("cccc", face?.s?.repo_avatar)
        // Fetched through the hub that shows it, for that session.
        assertEquals("work", face?.hubId)
        assertEquals("m2/native/pi:c", face?.key)
    }

    @Test
    fun noRepositoryPictureNoFace() {
        val all = listOf(
            placed(session("claude:a", workspace = "notes", updated = 10)),
            placed(session("codex:b", workspace = "notes", updated = 20)),
        )
        assertNull(Projects.group(all).single().face)
        assertNull(Project("empty", emptyList()).face)
    }

    @Test
    fun faceTiesGoTheSameWayEveryTime() {
        val a = placed(session("claude:a", workspace = "w", updated = 5, avatar = "aaaa"))
        val b = placed(session("claude:b", workspace = "w", updated = 5, avatar = "bbbb"))
        assertEquals(Project("w", listOf(a, b)).face, Project("w", listOf(b, a)).face)
    }

    @Test
    fun runningSessionsGoByTheirHostsGroups() {
        fun s(id: String, group: String, state: SessionState = SessionState.SESSION_STATE_IDLE, updated: Long = 1) =
            placed(session(id, state, updated, workspace = "Proj").copy(group = group))
        val p = Project("Proj", listOf(
            s("a", "Claude Agent", updated = 5), s("b", "Issue", SessionState.SESSION_STATE_WORKING),
            s("c", ""), s("d", "Codex", updated = 9), s("e", "Claude Agent", SessionState.SESSION_STATE_NEEDS_YOU),
        ))
        // None first; then the most pressing; then the latest.
        assertEquals(listOf("", "Claude Agent", "Issue", "Codex"), p.groups.map { it.name })
        assertEquals(listOf("e", "a"), p.groups[1].sessions.map { it.s.ref?.session_id })
        assertEquals(listOf(false, true, true, false), p.groups.map { it.active })
    }

    @Test
    fun aGroupGoesOnByItsSubgroups() {
        fun s(id: String, group: String, sub: String, state: SessionState = SessionState.SESSION_STATE_IDLE, updated: Long = 1) =
            placed(session(id, state, updated, workspace = "Acme").copy(group = group, subgroup = sub))
        val p = Project("Acme", listOf(
            s("a", "Team A", "Helper Bot", updated = 5), s("b", "Team A", "Issue", SessionState.SESSION_STATE_WORKING),
            s("c", "Team A", "Helper Bot", updated = 9), s("d", "Team B", ""),
        ))
        val teamA = p.groups.first { it.name == "Team A" }
        assertEquals(listOf("Issue", "Helper Bot"), teamA.subgroups.map { it.name })
        assertEquals(listOf("c", "a"), teamA.subgroups[1].sessions.map { it.s.ref?.session_id })
        // No second level there: none.
        assertTrue(p.groups.first { it.name == "Team B" }.subgroups.isEmpty())
    }
}
