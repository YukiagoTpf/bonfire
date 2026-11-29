package app.bonfire.ui

import bonfire.v1.Attention
import bonfire.v1.SessionRole
import bonfire.v1.Step
import bonfire.v1.StepKind
import bonfire.v1.ToolKind
import bonfire.v1.Turn
import bonfire.v1.TurnState
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class TurnGroupsTest {
    private val min = 60_000L

    private fun turn(
        id: String, prompt: String = "", answer: String = "", digest: String = "", at: Long = 0, ended: Long = 0,
        notice: String? = null, state: TurnState = TurnState.TURN_STATE_DONE, steps: List<Step> = emptyList(),
    ) = Turn(
        turn_id = id, prompt = prompt, answer = answer, digest = digest, started_at_ms = at, ended_at_ms = ended, state = state,
        steps = listOfNotNull(notice?.let { Step(kind = StepKind.STEP_KIND_NOTICE, label = it, text = "x") }) + steps,
    )

    private fun command(id: String, prompt: String, at: Long = 0) =
        turn(id, prompt, at = at, steps = listOf(Step(kind = StepKind.STEP_KIND_NOTICE, label = "local_command")))

    @Test
    fun causes() {
        assertEquals(Cause.YOU, causeOf(turn("a", "看看为什么慢")))
        assertEquals(Cause.WAKEUP, causeOf(turn("b", notice = "wakeup")))
        assertEquals(Cause.TASK, causeOf(turn("c", notice = "task_notification")))
        assertEquals(Cause.SELF, causeOf(turn("d")))
        // A notice later in the turn does not say what began it.
        val later = turn("e", "改吧", steps = listOf(Step(kind = StepKind.STEP_KIND_TOOLS), Step(kind = StepKind.STEP_KIND_NOTICE, label = "wakeup")))
        assertEquals(Cause.YOU, causeOf(later))
    }

    @Test
    fun commands() {
        assertTrue(isCommandTurn(command("a", "/model opus")))
        assertTrue(isBoundary(command("b", " /clear ")))
        assertTrue(isBoundary(command("c", "/new")))
        assertFalse(isBoundary(command("d", "/compact")))
        // Answered or several lines: words for the agent, not a command.
        assertFalse(isCommandTurn(turn("e", "/review 这个 PR", answer = "看过了")))
        assertFalse(isCommandTurn(turn("f", "/x\n第二行")))
        assertFalse(isCommandTurn(turn("g", "/x", steps = listOf(Step(kind = StepKind.STEP_KIND_TOOLS)))))
    }

    @Test
    fun thingsRunOnFromTheUsersTurn() {
        val turns = listOf(
            turn("1", "导出太慢"), turn("2", notice = "task_notification"),
            turn("3", "那就改吧"), turn("4", notice = "task_notification"), turn("5", notice = "wakeup"),
            command("6", "/model opus"),
            turn("7", "发个预发布"),
        )
        val cs = conversations(turns)
        assertEquals(1, cs.size)
        assertFalse(cs[0].afterBoundary)
        assertEquals(listOf(listOf("1", "2"), listOf("3", "4", "5", "6"), listOf("7")), cs[0].things.map { th -> th.turns.map { it.turn_id } })
        // The command goes along, out of sight.
        assertEquals(listOf("3", "4", "5"), cs[0].things[1].shown.map { it.turn_id })
    }

    @Test
    fun boundariesSplitConversations() {
        val turns = listOf(
            turn("1", "修登录页跳转", at = 10 * min), turn("2", "顺便加测试", at = 20 * min),
            command("c", "/clear", at = 30 * min),
            turn("3", notice = "wakeup", at = 31 * min), turn("4", notice = "task_notification", at = 32 * min),
            turn("5", "导出太慢", at = 40 * min),
        )
        val cs = conversations(turns)
        assertEquals(2, cs.size)
        assertEquals(listOf("1", "2"), cs[0].things.map { it.id })
        assertEquals(10 * min, cs[0].startedAt)
        assertTrue(cs[1].afterBoundary)
        assertEquals(30 * min, cs[1].startedAt)
        // Begun without the user: a thing of their own, titled by what began them.
        assertEquals(listOf(listOf("3", "4"), listOf("5")), cs[1].things.map { th -> th.turns.map { it.turn_id } })
        assertEquals(Cause.WAKEUP, cs[1].things[0].cause)
        assertEquals("定时唤醒", thingTitle(cs[1].things[0]))
    }

    @Test
    fun emptyConversations() {
        assertEquals(emptyList<Conversation>(), conversations(emptyList()))
        // Two clears in a row leave no empty conversation between; one just cleared stays, empty.
        val cs = conversations(listOf(turn("1", "a"), command("c1", "/clear"), command("c2", "/clear"), turn("2", "b"), command("c3", "/reset", at = 5 * min)))
        assertEquals(listOf(1, 1, 0), cs.map { it.things.size })
        assertTrue(cs.last().afterBoundary)
        assertEquals(5 * min, cs.last().startedAt)
        // Commands alone before anything else are not a thing.
        assertEquals(emptyList<Conversation>(), conversations(listOf(command("m", "/model opus"))))
    }

    @Test
    fun titles() {
        assertEquals("导出页的 CSV 太慢", thingTitle(Thing(listOf(turn("1", "x", digest = "导出页的 CSV 太慢 → 是 N+1")))))
        // The old digests start with 你：.
        assertEquals("把 #20 也修了", thingTitle(Thing(listOf(turn("1", "x", digest = "你：把 #20 也修了 → 改了 4 个文件")))))
        // No digest: the first line of what the user said.
        assertEquals("看看为什么", thingTitle(Thing(listOf(turn("1", "\n  看看为什么\n第二行")))))
        assertEquals("后台任务", thingTitle(Thing(listOf(turn("1", notice = "task_notification")))))
    }

    @Test
    fun results() {
        assertEquals("是 N+1：每行单独查一次用户表", turnResult(turn("1", "x", digest = "导出太慢 → 是 N+1：每行单独查一次用户表")))
        assertEquals("改了 4 个文件", turnResult(turn("1", "x", digest = "你：把 #20 也修了 → 改了 4 个文件")))
        // New digests of turns the user did not start say only the result, which may hold an arrow of its own.
        assertEquals("1 万行 41 秒 → 3.2 秒", turnResult(turn("1", notice = "task_notification", digest = "1 万行 41 秒 → 3.2 秒")))
        assertEquals("CI 通过", turnResult(turn("1", notice = "wakeup", digest = "你：CI 通过")))
        // An old digest of such a turn still has both halves.
        assertEquals("审查发现 2 处", turnResult(turn("1", notice = "wakeup", digest = "你：看看审查 → 审查发现 2 处")))
        // A digest without an arrow for the user's turn: all of it.
        assertEquals("改好了", turnResult(turn("1", "x", digest = "改好了")))
    }

    @Test
    fun resultWithoutDigest() {
        val answer = "打了 v0.10.2-rc1，CHANGELOG 也补上了：\n\n- 导出改成批量查\n- 加了 **page**\n\nCI 通过。要推到 main 吗？"
        assertEquals("CI 通过", turnResult(turn("1", "x", answer = answer)))
        assertEquals("从 41 秒降到 3.2 秒", turnResult(turn("1", "x", answer = "从 41 秒降到 3.2 秒. 别的没动")))
        assertEquals("要推到 main 吗？", firstSentence("要推到 main 吗？还有别的"))
        // A code block at the end is not what came of it.
        assertEquals("改好了", turnResult(turn("1", "x", answer = "改好了。\n\n```\nfoo\n\nbar\n```")))
        // Running, no answer yet: what it does now.
        assertEquals("工作中", turnResult(turn("1", "x", state = TurnState.TURN_STATE_RUNNING)))
        assertEquals("改 jp.go", turnResult(turn("1", "x", state = TurnState.TURN_STATE_RUNNING).copy(activity_kind = ToolKind.TOOL_KIND_EDIT, activity = "parser/jp.go")))
        assertEquals("已中断", turnResult(turn("1", "x", state = TurnState.TURN_STATE_INTERRUPTED)))
        assertEquals("", turnResult(turn("1", "x")))
    }

    @Test
    fun freshAndLines() {
        val th = Thing(listOf(
            turn("1", "改吧", digest = "改吧 → 改了 4 个文件", ended = 10 * min),
            turn("2", notice = "task_notification", digest = "审查发现 2 处空指针", ended = 30 * min),
            turn("3", notice = "wakeup", ended = 40 * min),
            turn("4", notice = "wakeup", state = TurnState.TURN_STATE_RUNNING),
        ))
        val lines = resultLines(th, seenAt = 20 * min)
        // The wakeup with nothing to say leaves no line; the running one says it works.
        assertEquals(listOf("改了 4 个文件", "审查发现 2 处空指针", "工作中"), lines.map { it.text })
        assertEquals(listOf(false, true, false), lines.map { it.fresh })
        assertEquals(listOf(Cause.YOU, Cause.TASK, Cause.WAKEUP), lines.map { it.cause })
        assertTrue(resultLines(th, seenAt = 0).none { it.fresh })
    }

    @Test
    fun spans() {
        assertNull(thingSpan(Thing(listOf(turn("1", "x")))))
        assertEquals(10 * min to null, thingSpan(Thing(listOf(turn("1", "x", at = 10 * min)))))
        // The same minute: one time.
        assertEquals(10 * min to null, thingSpan(Thing(listOf(turn("1", "x", at = 10 * min), turn("2", notice = "wakeup", at = 10 * min + 30_000)))))
        assertEquals(10 * min to 50 * min, thingSpan(Thing(listOf(turn("1", "x", at = 10 * min), turn("2", at = 30 * min), turn("3", at = 50 * min)))))
    }

    @Test
    fun theLastTwoThingsStartOpen() {
        val before = listOf(turn("0", "旧的"), command("c", "/clear"))
        val three = before + listOf(turn("1", "导出太慢"), turn("2", notice = "task_notification"), turn("3", "那就改吧"), turn("4", "发个预发布"))
        val cs = conversations(three)
        fun open(id: String, manual: Map<String, Boolean> = emptyMap()) = isThingOpen(id, cs, manual)
        // Each turn of an open thing shows; the thing before the last two, and earlier conversations', start folded.
        assertEquals(setOf("3", "4"), recentThings(cs))
        assertEquals(listOf(false, false, true, true), listOf("0", "1", "3", "4").map { open(it) })
        // The user answers: a new thing; the one that was latest still shows, the third from the end folds.
        val cs2 = conversations(three + turn("5", "推吧"))
        assertEquals(listOf(false, false, true, true), listOf("1", "3", "4", "5").map { isThingOpen(it, cs2, emptyMap()) })
        // Opened or folded by hand: kept, a new thing or not.
        val manual = mapOf("1" to true, "4" to false)
        assertEquals(listOf(true, false, true), listOf("1", "4", "5").map { isThingOpen(it, cs2, manual) })
        // A conversation of one thing: that one.
        assertEquals(setOf("9"), recentThings(conversations(listOf(command("c", "/clear"), turn("9", "只有这件")))))
        assertEquals(emptySet<String>(), recentThings(emptyList()))
    }

    private fun team(id: String, prompt: String, answer: String = "", digest: String = "", ended: Long = 0) =
        turn(id, prompt, answer = answer, digest = digest, ended = ended).copy(from_team = true)

    @Test
    fun theTeamsTurnsRunOnInTheThing() {
        assertEquals(Cause.TEAM, causeOf(team("a", "Worker「查兼容」问：要不要连港股？")))
        // An old hub says nothing: the user's, as before.
        assertEquals(Cause.YOU, causeOf(turn("b", "Worker「查兼容」问：要不要连港股？")))
        val turns = listOf(
            // A leader's first turn is its task: a thing of its own.
            team("1", "你是 Leader。任务：#22 日股题型"), team("2", "Worker「写测试」做完"),
            turn("3", "进度怎么样"), team("4", "Worker「查兼容」问：要不要连港股？"), turn("5", notice = "task_notification"),
            turn("6", "先别管港股"),
        )
        val things = conversations(turns).single().things
        assertEquals(listOf(listOf("1", "2"), listOf("3", "4", "5"), listOf("6")), things.map { th -> th.turns.map { it.turn_id } })
        // Titled by who passed the task down (the brief above has the goal), else what came of its first turn;
        // never the team's words.
        assertEquals("Keeper 派的任务", thingTitle(things[0], teamTitle(SessionRole.SESSION_ROLE_LEADER)))
        assertEquals("Leader 派的任务", teamTitle(SessionRole.SESSION_ROLE_WORKER))
        assertEquals("", teamTitle(SessionRole.SESSION_ROLE_KEEPER))
        assertEquals("", teamTitle(null))
        val first = team("1", "你是 Leader。任务：#22", answer = "定了计划，开了 4 个 Worker。\n\n细节略。", digest = "任务 #22 → 拆成 4 件，开了 4 个 Worker")
        assertEquals("拆成 4 件，开了 4 个 Worker", thingTitle(Thing(listOf(first))))
        assertEquals("细节略", thingTitle(Thing(listOf(first.copy(digest = "")))))
        assertEquals("队伍内部", thingTitle(Thing(listOf(team("1", "任务")))))
        // A thing the user began keeps the user's title.
        assertEquals("进度怎么样", thingTitle(things[1], "Keeper 派的任务"))
    }

    @Test
    fun theTeamsResultIsWhatCameOfIt() {
        // The daemon writes it as the user's: the second half, not the words.
        assertEquals("拿不准，转给你了", turnResult(team("a", "Worker 问港股", digest = "Worker 问港股 → 拿不准，转给你了")))
        assertEquals("拿不准，转给你了", turnResult(team("a", "Worker 问港股", digest = "你：Worker 问港股 → 拿不准，转给你了")))
        // No arrow: all of it.
        assertEquals("转给你了", turnResult(team("a", "Worker 问港股", digest = "转给你了")))
        // No digest: from the answer, not the prompt.
        assertEquals("拿不准", turnResult(team("a", "Worker 问港股", answer = "拿不准。转给你了。")))
        val th = Thing(listOf(turn("1", "进度", answer = "做了一半。"), team("2", "Worker 问", digest = "Worker 问 → 转给你了")))
        assertEquals(listOf(Cause.YOU, Cause.TEAM), resultLines(th, 0).map { it.cause })
    }

    @Test
    fun theTeamsTurnsAreNotNew() {
        val seen = 10 * min
        assertTrue(isFresh(turn("a", "x", ended = 20 * min), seen))
        assertFalse(isFresh(team("b", "Worker 做完", ended = 20 * min), seen))
        // The one the hub counted as new progress (a leader's done turn): the last, while the session is 新进展.
        assertTrue(isFresh(team("c", "Worker 做完", ended = 20 * min), seen, teamNew = "c"))
        val turns = listOf(turn("a", "x"), team("c", "Worker 做完"))
        assertEquals("c", teamNewTurn(Attention.ATTENTION_NEW, turns))
        assertEquals("", teamNewTurn(Attention.ATTENTION_QUIET, turns))
        assertEquals("", teamNewTurn(Attention.ATTENTION_NEW, turns.reversed()))
        assertEquals("", teamNewTurn(null, emptyList()))
    }

    @Test
    fun aRunOfTheTeamsTurnsGathersItsWords() {
        val midway = team("2", "Worker 做完").copy(interjections = listOf("我的话", "Worker 又说"), team_interjections = listOf(1))
        val th = Thing(listOf(
            turn("1", "改吧"), midway, team("3", "Worker 问"), command("c", "/model opus"), team("4", "Leader 说"),
            turn("5", notice = "task_notification"), team("6", "Worker 报告"),
        ))
        // Under the run's first turn, in order, the team's interjections with them; a command does not end a run,
        // a background task does.
        assertEquals(mapOf("2" to listOf("Worker 做完", "Worker 又说", "Worker 问", "Leader 说"), "6" to listOf("Worker 报告")), teamWords(th))
        assertEquals(emptyMap<String, List<String>>(), teamWords(Thing(listOf(turn("1", "改吧")))))
    }

    @Test
    fun theTeamsInterjectionsAndQueue() {
        val t = turn("a", "改吧").copy(interjections = listOf("先别推", "Worker 做完", "Worker 问"), team_interjections = listOf(2, 1, 7))
        assertEquals(listOf(1, 2), teamInterjections(t))
        assertEquals(emptyList<Int>(), teamInterjections(turn("b", "改吧")))
        // The team's line goes where its first is; only the hub's queue (its first 4) can be the team's.
        val q = queue(listOf("我的 1", "Worker 问", "我的 2", "Worker 做完", "app 的"), 4, listOf(1, 3, 4))
        assertEquals(listOf(0, 2, 4), q.mine.map { it.index })
        assertEquals(2, q.team)
        assertEquals(1, q.teamAt)
        assertEquals(Queue(listOf(IndexedValue(0, "我的")), 0, 1), queue(listOf("我的"), 1, emptyList()))
        assertEquals("队伍内部 · 2 条", teamWordsLine(2))
        assertEquals("队伍内部 · 1 条排队", teamQueuedLine(1))
    }
}
