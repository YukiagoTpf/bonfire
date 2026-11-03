package app.bonfire.live

import android.annotation.SuppressLint
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.graphics.drawable.Icon
import android.os.Build
import android.service.quicksettings.Tile
import android.service.quicksettings.TileService
import app.bonfire.BonfireApp
import app.bonfire.MainActivity
import app.bonfire.R
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.launch

/**
 * The Quick Settings tile (docs/m4.md): how many need you, or all quiet,
 * from the summaries the app or its push service saved. A tap opens the
 * app on what needs you.
 */
class NeedsYouTile : TileService() {
    private var watch: Job? = null

    // The shade is open: follow the summaries until it closes.
    override fun onStartListening() {
        super.onStartListening()
        watch?.cancel()
        watch = CoroutineScope(Dispatchers.Main).launch {
            Summaries.flow(this@NeedsYouTile).collect { show(Overall.of(it.values)) }
        }
    }

    override fun onStopListening() {
        watch?.cancel()
        watch = null
        super.onStopListening()
    }

    private fun show(o: Overall) {
        val tile = qsTile ?: return
        tile.icon = Icon.createWithResource(this, R.drawable.ic_notification)
        if (o.needsYou > 0) {
            tile.state = Tile.STATE_ACTIVE
            tile.label = "${o.needsYou} 个需要你"
            tile.subtitle = o.top.firstOrNull { it.state == "needs_you" }?.title.orEmpty()
        } else {
            tile.state = Tile.STATE_INACTIVE
            tile.label = "Bonfire"
            tile.subtitle = if (o.working > 0) "${o.working} 个工作中" else "都安静"
        }
        tile.updateTile()
    }

    @SuppressLint("StartActivityAndCollapseDeprecated") // the Intent form, below Android 14 only
    override fun onClick() {
        super.onClick()
        val open = Intent(Intent.ACTION_VIEW, NEEDS_YOU_URI, this, MainActivity::class.java)
            .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
        val go = {
            if (Build.VERSION.SDK_INT >= 34) {
                startActivityAndCollapse(PendingIntent.getActivity(this, 0, open, PendingIntent.FLAG_IMMUTABLE))
            } else {
                @Suppress("DEPRECATION")
                startActivityAndCollapse(open)
            }
        }
        if (isLocked) unlockAndRun { go() } else go()
    }

    // In use or not: the hubs learn whether to send summaries.
    override fun onTileAdded() {
        super.onTileAdded()
        setAdded(this, true)
    }

    override fun onTileRemoved() {
        super.onTileRemoved()
        setAdded(this, false)
    }

    companion object {
        private fun prefs(ctx: Context) = ctx.applicationContext.getSharedPreferences("live", Context.MODE_PRIVATE)

        fun added(ctx: Context) = prefs(ctx).getBoolean("tile", false)

        private fun setAdded(ctx: Context, on: Boolean) {
            prefs(ctx).edit().putBoolean("tile", on).apply()
            (ctx.applicationContext as BonfireApp).hubs.refreshPush()
        }
    }
}
