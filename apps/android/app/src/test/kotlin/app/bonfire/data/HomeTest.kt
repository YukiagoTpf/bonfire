package app.bonfire.data

import bonfire.v1.Attachment
import bonfire.v1.Attention
import bonfire.v1.Brief
import bonfire.v1.Escalation
import bonfire.v1.HostStatus
import bonfire.v1.SessionRef
import bonfire.v1.SessionRole
import bonfire.v1.SessionState
import bonfire.v1.SessionSummary
import bonfire.v1.TeamCounts
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class HomeTest {
    private fun ref(id: String) = SessionRef(machine_id = "m1", env_id = "native", session_id = id)

    private fun session(
        id: String, state: SessionState = SessionState.SESSION_STATE_IDLE, attention: Attention = Attention.ATTENTION_UNSPECIFIED,
        role: SessionRole = SessionRole.SESSION_ROLE_UNSPECIFIED, parent: String? = null, project: String = "proj",
        updated: Long = 1, started: Long = 0, ended: Boolean = false, done: Long = 0, brief: Brief? = null, team: TeamCounts? = null,
    ) = Placed(
        "h1",
        SessionSummary(
            ref = ref(id), title = id, state = state, attention = attention, role = role, parent = parent?.let(::ref),
            workspace_name = project, updated_at_ms = updated, turn_started_at_ms = started, done_at_ms = done, brief = brief, team = team,
            host_status = if (ended) HostStatus.HOST_STATUS_NOT_RUNNING else HostStatus.HOST_STATUS_IDLE,
        ),
        "my-mac",
    )

    private val working = SessionState.SESSION_STATE_WORKING
    private val needs = SessionState.SESSION_STATE_NEEDS_YOU
    private val keeper = SessionRole.SESSION_ROLE_KEEPER
    private val leader = SessionRole.SESSION_ROLE_LEADER
    private val worker = SessionRole.SESSION_ROLE_WORKER

    @Test
    fun anOlderHubsSessionsFallBackOnTheirState() {
        assertEquals(Attention.ATTENTION_WAITING_ON_YOU, session("a", needs).attention)
        assertEquals(Attention.ATTENTION_RUNNING, session("a", working).attention)
        assertEquals(Attention.ATTENTION_NEW, session("a", SessionState.SESSION_STATE_UNREAD).attention)
        assertEquals(Attention.ATTENTION_QUIET, session("a").attention)
        assertEquals(Attention.ATTENTION_ARCHIVED, session("a", ended = true).attention)
        // A hub out of reach: not known, so not on top.
        assertEquals(Attention.ATTENTION_QUIET, session("a", needs).copy(stale = true).attention)
    }

    @Test
    fun theHubsAttentionWins() {
        assertEquals(Attention.ATTENTION_QUIET, session("a", working, attention = Attention.ATTENTION_QUIET).attention)
    }

    @Test
    fun withoutTeamsEverythingIsSoloWithCardsForWhatWaitsOrIsNew() {
        val home = Home.of(
            listOf(
                session("n", needs, updated = 5), session("u", SessionState.SESSION_STATE_UNREAD),
                session("w", working, started = 3), session("q"), session("e", ended = true),
            ),
        )
        assertTrue(home.keepers.isEmpty())
        assertTrue(home.leaders.isEmpty())
        assertEquals(listOf("n"), home.waiting.map { it.s.title })
        assertEquals(listOf("u"), home.fresh.map { it.s.title })
        assertEquals(listOf("工作中" to listOf("w"), "安静" to listOf("q")), home.solo.map { g -> g.title to g.cards.map { it.s.title } })
        assertEquals(2, home.soloCount)
        assertEquals("1 个工作中 · 1 件等你", home.counts())
        assertFalse(home.calm)
    }

    @Test
    fun keepersLeadersAndWorkers() {
        val all = listOf(
            session("k", role = keeper, attention = Attention.ATTENTION_RUNNING, team = TeamCounts(leaders = 2, leaders_working = 1)),
            session("l1", working, Attention.ATTENTION_RUNNING, leader, parent = "k", started = 10),
            session("l2", needs, Attention.ATTENTION_WAITING_ON_YOU, leader, parent = "k", started = 5),
            session("l3", attention = Attention.ATTENTION_ARCHIVED, role = leader, parent = "k", done = 9),
            session("l4", working, Attention.ATTENTION_RUNNING, leader, project = "other", started = 50),
            session("w1", working, Attention.ATTENTION_TEAM, worker, parent = "l1"),
            session("w2", needs, Attention.ATTENTION_WAITING_ON_YOU, worker, parent = "l1"),
        )
        val home = Home.of(all)
        assertEquals(1, home.keepers.size)
        val k = home.keepers.single()
        assertTrue(k.waiting)
        assertEquals(1, k.working)
        // Waiting first in its group, and the group with something waiting first.
        assertEquals(listOf("proj" to listOf("l2", "l1"), "other" to listOf("l4")), home.leaders.map { g -> g.title to g.cards.map { it.s.title } })
        // Workers never show on the home page, even one waiting.
        assertTrue(home.waiting.isEmpty() && home.solo.isEmpty())
        assertEquals("1 个 Keeper · 3 个 Leader 在跑 · 1 件等你", home.counts())
        assertEquals(listOf("w2", "w1"), teamOf(all, all.first { it.s.title == "l1" }).map { it.s.title })
        assertEquals("l1", parentOf(all, all.first { it.s.title == "w1" })?.s?.title)
    }

    @Test
    fun theLinesFallBackOnTheTitleAndLastWords() {
        val bare = session("t").s.copy(last_text = "\n第一句\n第二句")
        assertEquals("t", bare.goal())
        assertEquals("第一句", bare.nowLine())
        val briefed = bare.copy(brief = Brief(goal = "目标", now = "现在"))
        assertEquals("目标", briefed.goal())
        assertEquals("现在", briefed.nowLine())
        val l = session("l", role = leader).let { it.copy(s = it.s.copy(escalation = Escalation(text = "要不要连港股？"))) }
        assertEquals("Leader 求助：要不要连港股？", l.askLine(null))
    }

    @Test
    fun theProjectPage() {
        val all = listOf(
            session("k", role = keeper),
            session("l1", working, Attention.ATTENTION_RUNNING, leader, parent = "k"),
            session("l2", attention = Attention.ATTENTION_ARCHIVED, role = leader, done = 9),
            session("s1", working), session("s2", needs), session("s3", ended = true),
            session("w", working, Attention.ATTENTION_TEAM, worker, parent = "l1"),
        )
        val p = ProjectHome.of(all)
        assertEquals(listOf("k"), p.keepers.map { it.s.title })
        assertEquals(listOf("l1"), p.leaders.map { it.s.title })
        assertEquals(listOf("s2", "s1"), p.solo.map { it.s.title })
        assertEquals(setOf("l2", "s3"), p.finished.map { it.s.title }.toSet())
    }

    @Test
    fun nothingToDo() {
        val home = Home.of(listOf(session("q")))
        assertFalse(home.isEmpty.not() && home.waiting.isNotEmpty())
        assertTrue(home.calm)
        assertEquals("", home.counts())
    }

    @Test
    fun aQuestionsFilesComeFromFilesFromElseItsOwnSession() {
        val png = Attachment(blob_id = "b1", name = "a.png", mime = "image/png")
        val own = session("l", needs, role = leader).let { it.copy(s = it.s.copy(escalation = Escalation(text = "?", from = ref("l"), attachments = listOf(png)))) }
        assertEquals(listOf(png), own.escalationFiles)
        assertEquals("m1/native/l", own.escalationFilesFrom)
        assertEquals(null, own.askedBy(listOf(own)))

        // A keeper passing a leader's question on: the files are on the leader's machine.
        val l = session("l2", working, role = leader, parent = "k")
        val k = session("k", needs, role = keeper).let {
            it.copy(s = it.s.copy(escalation = Escalation(text = "?", from = ref("l2"), attachments = listOf(png), files_from = ref("l2"))))
        }
        assertEquals("m1/native/l2", k.escalationFilesFrom)
        assertEquals("l2", k.askedBy(listOf(k, l))?.s?.title)
        assertEquals(emptyList<Attachment>(), session("q").escalationFiles)
    }
}
