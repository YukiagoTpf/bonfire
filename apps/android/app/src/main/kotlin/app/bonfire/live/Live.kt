package app.bonfire.live

import android.content.Context
import android.net.Uri
import android.os.Handler
import android.os.Looper
import android.util.Log
import androidx.glance.appwidget.updateAll
import app.bonfire.data.Fleet
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.launch

/** Opens the app's home page; with the path, filtered to what needs you. */
val HOME_URI: Uri = Uri.parse("bonfire://home")
val NEEDS_YOU_URI: Uri = Uri.parse("bonfire://home/needs_you")

/**
 * Keeps the surfaces outside the app in step with the hubs (docs/m4.md):
 * the live notification and the widget; the Quick Settings tile follows
 * [Summaries] itself while it shows. Summaries come from the fleet while
 * the app is connected and from summary pushes when not
 * (docs/protocol.md §13.4).
 *
 * Someone new needing you shows at once; other changes wait 2.5 s for
 * more, as the fleet changes often while agents work (docs/ui-research.md
 * R22). Pushes come coalesced by the hub already and show at once.
 */
object Live {
    private const val TAG = "BonfireLive"
    private const val COALESCE = 2_500L

    private val main = Handler(Looper.getMainLooper())
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Default)
    private var waiting = false
    /** The sessions needing you when the surfaces were last drawn. */
    private var shownNeeds = emptySet<String>()

    /**
     * Whether to ask the hubs for summary pushes: something outside the
     * app shows them.
     */
    fun wantsSummaries(ctx: Context) = LiveNotification.enabled(ctx) || SummaryWidget.placed(ctx) || NeedsYouTile.added(ctx)

    /** A hub's fleet changed while connected. */
    fun fromFleet(ctx: Context, hub: String, fleet: Fleet, pushes: Boolean) {
        if (Summaries.put(ctx, HubSummary.fromFleet(hub, fleet, pushes))) changed(ctx, urgent = false)
    }

    /** A summary push arrived. */
    fun fromPush(ctx: Context, data: Map<String, String>) {
        val s = HubSummary.fromPush(data) ?: return
        if (Summaries.put(ctx, s)) changed(ctx, urgent = true)
    }

    /** A hub was removed, or its summary can no longer be kept up. */
    fun forget(ctx: Context, hub: String) {
        if (Summaries.forget(ctx, hub)) changed(ctx, urgent = true)
    }

    /** Draws everything again now, e.g. after a setting changed. */
    fun refresh(ctx: Context) = changed(ctx, urgent = true)

    @Synchronized
    private fun changed(ctx: Context, urgent: Boolean) {
        val app = ctx.applicationContext
        val needs = needing(Summaries.overall(app))
        if (urgent || (needs - shownNeeds).isNotEmpty()) {
            main.removeCallbacksAndMessages(null)
            waiting = false
            draw(app)
        } else if (!waiting) {
            waiting = true
            main.postDelayed({
                synchronized(this) { waiting = false }
                draw(app)
            }, COALESCE)
        }
    }

    private fun needing(o: Overall) = o.top.filter { it.state == "needs_you" }.map { it.hub + "/" + it.session }.toSet()

    private fun draw(ctx: Context) {
        val o = Summaries.overall(ctx)
        synchronized(this) { shownNeeds = needing(o) }
        LiveNotification.show(ctx, o)
        scope.launch {
            runCatching { SummaryWidget().updateAll(ctx) }.onFailure { Log.w(TAG, "widget update failed", it) }
        }
    }
}
