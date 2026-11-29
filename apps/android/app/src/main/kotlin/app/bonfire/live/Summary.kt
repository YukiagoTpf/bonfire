package app.bonfire.live

import android.content.Context
import app.bonfire.data.Fleet
import app.bonfire.data.Spaces
import app.bonfire.data.key
import app.bonfire.ui.displayTitle
import app.bonfire.ui.preview
import bonfire.v1.Interaction
import bonfire.v1.InteractionState
import bonfire.v1.SessionState
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import org.json.JSONArray
import org.json.JSONObject

/** One session on the surfaces outside the app (docs/protocol.md §13.4). */
data class SummaryEntry(
    val hub: String,
    /** "machine/env/session". */
    val session: String,
    val title: String,
    val machine: String,
    val agent: String,
    /** "needs_you", "working" or "unread". */
    val state: String,
    /** Ms: needs you since its card; working since its turn began (0: not known); unread since it ended. */
    val since: Long,
    /** The card's question, or the last answer; empty while working. */
    val text: String,
) {
    fun toJson(): JSONObject = JSONObject().put("session", session).put("title", title).put("machine", machine)
        .put("agent", agent).put("state", state).put("since", since).put("text", text)

    companion object {
        fun fromJson(hub: String, o: JSONObject) = SummaryEntry(
            hub, o.optString("session"), o.optString("title"), o.optString("machine"), o.optString("agent"),
            o.optString("state"), o.optLong("since"), o.optString("text"),
        )
    }
}

/**
 * How one hub's sessions stand: built from its fleet while the app is
 * connected, and from its summary pushes when not, by the same rules as
 * the hub (internal/hub/summary.go). [pushes]: the hub sends this phone
 * summaries, so the summary stays good while the app is away.
 */
data class HubSummary(
    val hub: String,
    val rev: Long,
    val needsYou: Int,
    val working: Int,
    val unread: Int,
    val top: List<SummaryEntry>,
    val pushes: Boolean,
) {
    /** The same sessions in the same states, whatever the revision. */
    fun sameAs(o: HubSummary?) = o != null && needsYou == o.needsYou && working == o.working && unread == o.unread && top == o.top

    fun toJson(): JSONObject = JSONObject().put("hub", hub).put("rev", rev).put("needs_you", needsYou)
        .put("working", working).put("unread", unread).put("pushes", pushes)
        .put("top", JSONArray().apply { top.forEach { put(it.toJson()) } })

    companion object {
        const val TOP = 5
        private const val TITLE = 40
        private const val TEXT = 60

        fun fromJson(o: JSONObject): HubSummary {
            val hub = o.getString("hub")
            val arr = o.optJSONArray("top") ?: JSONArray()
            return HubSummary(
                hub, o.optLong("rev"), o.optInt("needs_you"), o.optInt("working"), o.optInt("unread"),
                (0 until arr.length()).map { SummaryEntry.fromJson(hub, arr.getJSONObject(it)) }, o.optBoolean("pushes"),
            )
        }

        /** A summary push's data; null if it is not one. */
        fun fromPush(d: Map<String, String>): HubSummary? {
            val hub = Spaces.pushHubId(d) ?: return null
            if (d["kind"] != "summary") return null
            val arr = runCatching { JSONArray(d["top"] ?: "[]") }.getOrDefault(JSONArray())
            return HubSummary(
                hub, d["rev"]?.toLongOrNull() ?: 0, d["needs_you"]?.toIntOrNull() ?: 0, d["working"]?.toIntOrNull() ?: 0,
                d["unread"]?.toIntOrNull() ?: 0, (0 until arr.length()).map { SummaryEntry.fromJson(hub, arr.getJSONObject(it)) },
                pushes = true,
            )
        }

        fun fromFleet(hub: String, fleet: Fleet, pushes: Boolean): HubSummary {
            // The oldest pending card of each session.
            val cards = fleet.pending.groupBy { it.session.key() }.mapValues { (_, l) -> l.minBy { it.created_at_ms } }
            var needsYou = 0
            var working = 0
            var unread = 0
            val all = fleet.sessions.mapNotNull { (key, s) ->
                val (state, since, text) = when (s.state) {
                    SessionState.SESSION_STATE_NEEDS_YOU -> {
                        needsYou++
                        val c = cards[key]
                        Triple("needs_you", c?.created_at_ms ?: 0L, c?.let { clip(cardText(it), TEXT) }.orEmpty())
                    }
                    SessionState.SESSION_STATE_WORKING -> {
                        working++
                        Triple("working", s.turn_started_at_ms, "")
                    }
                    SessionState.SESSION_STATE_UNREAD -> {
                        unread++
                        Triple("unread", s.last_turn_ended_at_ms, clip(preview(s.last_text), TEXT))
                    }
                    else -> return@mapNotNull null
                }
                val machine = fleet.machines[s.ref?.machine_id]?.name.orEmpty()
                SummaryEntry(hub, key, clip(s.displayTitle(), TITLE), machine, s.agent, state, since, text)
            }
            return HubSummary(hub, fleet.rev, needsYou, working, unread, all.sortedWith(PRESSING).take(TOP), pushes)
        }

        /** What a card asks, in one line, as the hub puts it. */
        private fun cardText(ix: Interaction): String =
            ix.question?.let { q -> q.questions.firstOrNull()?.question.orEmpty() }
                ?: ix.plan?.let { preview(it.plan_markdown) }
                ?: ix.permission?.let { "${it.tool_name}: ${it.summary}" }
                ?: ix.dialog?.question
                ?: ix.title

        private fun clip(s: String, n: Int) = if (s.codePointCount(0, s.length) <= n) s else {
            s.substring(0, s.offsetByCodePoints(0, n - 1)) + "…"
        }
    }
}

private fun rank(state: String) = when (state) {
    "needs_you" -> 0
    "working" -> 1
    else -> 2
}

/**
 * Most pressing first: needs you (waiting longest first), working (running
 * longest first, unknown starts last), unread (latest first).
 */
val PRESSING: Comparator<SummaryEntry> = Comparator { a, b ->
    val r = rank(a.state).compareTo(rank(b.state))
    when {
        r != 0 -> r
        a.since == b.since -> a.session.compareTo(b.session)
        a.state == "unread" -> b.since.compareTo(a.since)
        a.since == 0L -> 1
        b.since == 0L -> -1
        else -> a.since.compareTo(b.since)
    }
}

/** All hubs together, as the notification, widget and tile show them. */
data class Overall(val needsYou: Int = 0, val working: Int = 0, val unread: Int = 0, val top: List<SummaryEntry> = emptyList()) {
    /** Something needs you or works: the live notification shows. */
    val live get() = needsYou + working > 0

    companion object {
        fun of(hubs: Collection<HubSummary>) = Overall(
            hubs.sumOf { it.needsYou }, hubs.sumOf { it.working }, hubs.sumOf { it.unread },
            hubs.flatMap { it.top }.sortedWith(PRESSING).take(HubSummary.TOP),
        )
    }
}

/**
 * The latest summary of each hub, kept on disk for the widget and tile,
 * which may draw in a process the app has not started.
 */
object Summaries {
    private const val PREFS = "summaries"
    private var loaded: MutableStateFlow<Map<String, HubSummary>>? = null
    /**
     * The latest revision seen of each hub. Kept apart from the flow, so a
     * fleet that moves on without changing the summary redraws nothing.
     */
    private val revs = mutableMapOf<String, Long>()

    @Synchronized
    fun flow(ctx: Context): StateFlow<Map<String, HubSummary>> = loaded ?: MutableStateFlow(load(ctx)).also { loaded = it }

    fun overall(ctx: Context) = Overall.of(flow(ctx).value.values)

    /**
     * Keeps a hub's summary unless it is older than one seen (the fleet and
     * pushes may cross); true if what it shows changed.
     */
    @Synchronized
    fun put(ctx: Context, s: HubSummary): Boolean {
        val f = flow(ctx) as MutableStateFlow
        val old = f.value[s.hub]
        if (s.rev < maxOf(revs[s.hub] ?: 0, old?.rev ?: 0)) return false
        revs[s.hub] = s.rev
        if (s.sameAs(old) && s.pushes == old?.pushes) return false
        f.value = f.value + (s.hub to s)
        prefs(ctx).edit().putString(s.hub, s.toJson().toString()).apply()
        return true
    }

    @Synchronized
    fun forget(ctx: Context, hub: String): Boolean {
        val f = flow(ctx) as MutableStateFlow
        revs.remove(hub)
        if (hub !in f.value) return false
        f.value = f.value - hub
        prefs(ctx).edit().remove(hub).apply()
        return true
    }

    private fun prefs(ctx: Context) = ctx.applicationContext.getSharedPreferences(PREFS, Context.MODE_PRIVATE)

    /**
     * What was saved, but only from hubs that push summaries: the others'
     * are good only while the app is connected to them.
     */
    private fun load(ctx: Context): Map<String, HubSummary> = prefs(ctx).all.mapNotNull { (_, v) ->
        runCatching { HubSummary.fromJson(JSONObject(v as String)) }.getOrNull()?.takeIf { it.pushes }
    }.associateBy { it.hub }
}
