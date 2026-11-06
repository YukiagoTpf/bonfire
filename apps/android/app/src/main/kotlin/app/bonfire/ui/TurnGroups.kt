package app.bonfire.ui

import bonfire.v1.StepKind
import bonfire.v1.ToolKind
import bonfire.v1.Turn
import bonfire.v1.TurnState

/*
 * The session page's turns grouped by what they were for (docs/layout.md
 * §11.3): a thing is a turn the user started and the turns that ran on from
 * it; /clear, /new and /reset start a new conversation. Pure, so tested on
 * the JVM.
 */

/** What started a turn. */
enum class Cause {
    /** The user's words. */
    YOU,

    /** A scheduled wakeup (Claude's /loop, ScheduleWakeup). */
    WAKEUP,

    /** A background task's notification. */
    TASK,

    /** None of these: the agent went on by itself. */
    SELF,

    /** The team put the words in (Turn.from_team): a member's question, a send, the task it started with. */
    TEAM,
}

fun causeOf(t: Turn): Cause {
    val first = t.steps.firstOrNull()?.takeIf { it.kind == StepKind.STEP_KIND_NOTICE }
    return when {
        first?.label == "wakeup" -> Cause.WAKEUP
        first?.label == "task_notification" -> Cause.TASK
        t.from_team -> Cause.TEAM
        t.prompt.isNotBlank() -> Cause.YOU
        else -> Cause.SELF
    }
}

/** A thing begun without the user, titled by what began it. */
fun causeLabel(c: Cause): String = when (c) {
    Cause.YOU -> ""
    Cause.WAKEUP -> "定时唤醒"
    Cause.TASK -> "后台任务"
    Cause.SELF -> "自己接着做"
    Cause.TEAM -> "队伍内部"
}

/** A turn that only ran one of the agent's commands: one line, no answer, no tools. */
fun isCommandTurn(t: Turn): Boolean {
    val p = t.prompt.trim()
    return p.startsWith("/") && '\n' !in p && t.answer.isBlank() && t.steps.all { it.kind == StepKind.STEP_KIND_NOTICE }
}

private val Boundaries = setOf("/clear", "/new", "/reset")

/** A command that starts a new conversation. */
fun isBoundary(t: Turn): Boolean = isCommandTurn(t) && t.prompt.trim().substringBefore(' ') in Boundaries

/**
 * A turn of the user's and the turns that ran on from it, oldest first.
 * [turns] holds the commands run along the way too, shown only when it is
 * opened; [shown] leaves them out. Never without a turn that is not a command.
 */
data class Thing(val turns: List<Turn>) {
    val shown: List<Turn> get() = turns.filterNot(::isCommandTurn)
    val id: String get() = shown.first().turn_id
    val cause: Cause get() = causeOf(shown.first())
}

/**
 * Turns between two boundaries. [startedAt]: when the boundary ran, or the
 * first turn began; [afterBoundary]: a /clear or the like started it.
 */
data class Conversation(val things: List<Thing>, val startedAt: Long, val afterBoundary: Boolean) {
    val id: String get() = things.firstOrNull()?.id ?: "c$startedAt"
}

/**
 * The page's turns (abandoned and unchanged ones already left out), oldest
 * first, as conversations of things. Empty conversations go, except the last:
 * just after a /clear, this one has nothing yet.
 */
fun conversations(turns: List<Turn>): List<Conversation> {
    val out = mutableListOf<Conversation>()
    var things = mutableListOf<Thing>()
    var current = mutableListOf<Turn>()
    // Commands before the first thing of a conversation: they go with it.
    var startedAt = turns.firstOrNull()?.started_at_ms ?: 0
    var afterBoundary = false
    fun closeThing() {
        if (current.any { !isCommandTurn(it) }) things += Thing(current)
        else if (current.isNotEmpty() && things.isNotEmpty()) things[things.lastIndex] = Thing(things.last().turns + current)
        current = mutableListOf()
    }
    fun closeConversation(last: Boolean) {
        closeThing()
        if (things.isNotEmpty() || last) out += Conversation(things, startedAt, afterBoundary)
        things = mutableListOf()
    }
    for (t in turns) {
        when {
            isBoundary(t) -> {
                closeConversation(last = false)
                startedAt = t.started_at_ms
                afterBoundary = true
            }
            isCommandTurn(t) -> current += t
            causeOf(t) == Cause.YOU && current.any { !isCommandTurn(it) } -> {
                closeThing()
                current += t
            }
            else -> current += t
        }
    }
    closeConversation(last = true)
    // Nothing at all: no conversation to show.
    return if (out.size == 1 && out[0].things.isEmpty() && !out[0].afterBoundary) emptyList() else out
}

private const val Arrow = " → "

/** The old digests begin with the user's words: "你：X → Y". */
private fun String.withoutYou() = trim().removePrefix("你：").trim()

/** A digest's halves: what was asked (empty when it says only what came of it) and what came of it. */
private fun digestHalves(t: Turn, cause: Cause): Pair<String, String>? {
    val d = t.digest.trim()
    if (d.isEmpty()) return null
    // A turn not begun by the user says only its outcome, which may hold an arrow itself; an old digest still
    // starts with the user's words. The daemon does not know the team's words from the user's, so their turns'
    // digests may say what was asked too.
    if (cause != Cause.YOU && cause != Cause.TEAM && !d.startsWith("你：")) return "" to d
    val i = d.indexOf(Arrow).takeIf { it >= 0 }
    if (i != null) return d.substring(0, i).withoutYou() to d.substring(i + Arrow.length).trim()
    val j = d.indexOf('→').takeIf { it > 0 } ?: return d.withoutYou() to ""
    return d.substring(0, j).withoutYou() to d.substring(j + 1).trim()
}

/**
 * A thing's title: the first half of its first turn's digest, else the first line of the user's words. One the
 * team began (a leader's or worker's task) takes the brief's [goal], else what came of its first turn: never the
 * team's words.
 */
fun thingTitle(th: Thing, goal: String = ""): String {
    val t = th.shown.first()
    val cause = causeOf(t)
    if (cause == Cause.TEAM) return goal.trim().ifEmpty { turnResult(t) }.ifEmpty { causeLabel(cause) }
    if (cause != Cause.YOU) return causeLabel(cause)
    digestHalves(t, cause)?.first?.takeIf { it.isNotEmpty() }?.let { return it }
    return t.prompt.lineSequence().map { it.trim() }.firstOrNull { it.isNotEmpty() }.orEmpty().withoutYou()
}

/**
 * What came of a turn in a line: the second half of its digest; with none, the
 * first sentence of the answer's last paragraph; while it runs with no answer
 * yet, what it does now.
 */
fun turnResult(t: Turn): String {
    val cause = causeOf(t)
    digestHalves(t, cause)?.let { (asked, got) -> return got.ifEmpty { asked } }
    if (t.answer.isBlank()) {
        if (t.state != TurnState.TURN_STATE_RUNNING) return ""
        return if (t.activity.isBlank() && t.activity_kind == ToolKind.TOOL_KIND_UNSPECIFIED) "工作中" else activityLabel(t.activity_kind, t.activity)
    }
    return firstSentence(lastParagraph(t.answer))
}

/** The last paragraph with words in it, as plain text. */
fun lastParagraph(markdown: String): String {
    // Paragraphs end at a blank line; a code block is not one to read from.
    var fence = false
    val paragraphs = mutableListOf(StringBuilder())
    for (line in markdown.lines()) {
        if (line.trim().startsWith("```")) fence = !fence
        if (!fence && line.isBlank()) paragraphs += StringBuilder() else paragraphs.last().append(line).append('\n')
    }
    return paragraphs.map { preview(it.toString()) }.lastOrNull { it.isNotBlank() }.orEmpty()
}

/** Up to the first full stop, without it; a "." in "3.2" does not end a sentence. */
fun firstSentence(text: String): String {
    val s = text.trim()
    for (i in s.indices) {
        val c = s[i]
        val end = c in "。！？!?" || (c == '.' && (i == s.lastIndex || s[i + 1].isWhitespace()))
        if (end) return s.substring(0, if (c == '。' || c == '.') i else i + 1).trim()
    }
    return s
}

/** A result line under a thing's title. [fresh]: the turn ended after the user last looked. */
data class ResultLine(val turn: Turn, val cause: Cause, val text: String, val fresh: Boolean)

/**
 * Ended after [seenAt] (0: not known, so nothing is new). The team's turns are not new progress
 * (docs/protocol.md §11.12), except the one a leader called done in: it ended after [doneAt].
 */
fun isFresh(t: Turn, seenAt: Long, doneAt: Long = 0): Boolean =
    seenAt > 0 && t.state != TurnState.TURN_STATE_RUNNING && t.ended_at_ms > seenAt && (!t.from_team || (doneAt > 0 && t.ended_at_ms >= doneAt))

/** One line per turn of the thing, in order; turns with nothing to say leave none. */
fun resultLines(th: Thing, seenAt: Long, doneAt: Long = 0): List<ResultLine> = th.shown.mapNotNull { t ->
    turnResult(t).takeIf { it.isNotEmpty() }?.let { ResultLine(t, causeOf(t), it, isFresh(t, seenAt, doneAt)) }
}

/** Which of a turn's interjections the team sent, as indexes into them; out of range ones left out. */
fun teamInterjections(t: Turn): Set<Int> = t.team_interjections.filter { it in t.interjections.indices }.toSet()

/** Which of the hub's queue ([queued], its first [hubQueued] messages) the team sent. */
fun teamQueued(queued: List<String>, hubQueued: Int, team: List<Int>): Set<Int> =
    team.filter { it in 0 until minOf(hubQueued, queued.size) }.toSet()

/** The faint line in place of the team's words (docs/layout.md §11.3). */
fun teamWordsLine(n: Int): String = "队伍内部 · $n 条"

/** The faint line in place of the team's queued messages. */
fun teamQueuedLine(n: Int): String = "队伍内部 · $n 条排队"

/** How many of this conversation's last things start open: the user often has just read and answered one. */
const val RecentOpen = 2

/**
 * Whether each thing shows whole: what the user opened or folded by hand
 * ([manual], by thing id, kept while the page is open), else open for the
 * last [RecentOpen] things of the latest conversation. Earlier conversations'
 * things start folded.
 */
fun isThingOpen(id: String, conversations: List<Conversation>, manual: Map<String, Boolean>): Boolean =
    manual[id] ?: (id in recentThings(conversations))

/** The latest conversation's last [RecentOpen] things, by id. */
fun recentThings(conversations: List<Conversation>): Set<String> =
    conversations.lastOrNull()?.things.orEmpty().takeLast(RecentOpen).map { it.id }.toSet()

/** How many result lines show before "还有 N 条". */
const val ResultsShown = 3

/** When a thing began, and when its last turn began if that was in another minute; null when not known. */
fun thingSpan(th: Thing): Pair<Long, Long?>? {
    val from = th.shown.first().started_at_ms.takeIf { it > 0 } ?: return null
    val to = th.shown.last().started_at_ms.takeIf { th.shown.size > 1 && it > 0 && it / 60_000 != from / 60_000 }
    return from to to
}
