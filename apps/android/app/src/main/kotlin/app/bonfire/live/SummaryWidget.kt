package app.bonfire.live

import android.appwidget.AppWidgetManager
import android.content.ComponentName
import android.content.Context
import android.content.Intent
import androidx.compose.runtime.Composable
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.unit.DpSize
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.glance.GlanceId
import androidx.glance.GlanceModifier
import androidx.glance.GlanceTheme
import androidx.glance.LocalSize
import androidx.glance.action.clickable
import androidx.glance.appwidget.GlanceAppWidget
import androidx.glance.appwidget.GlanceAppWidgetReceiver
import androidx.glance.appwidget.SizeMode
import androidx.glance.appwidget.action.actionStartActivity
import androidx.glance.appwidget.appWidgetBackground
import androidx.glance.appwidget.cornerRadius
import androidx.glance.appwidget.provideContent
import androidx.glance.background
import androidx.glance.color.ColorProvider
import androidx.glance.layout.Alignment
import androidx.glance.layout.Box
import androidx.glance.layout.Column
import androidx.glance.layout.Row
import androidx.glance.layout.Spacer
import androidx.glance.layout.fillMaxSize
import androidx.glance.layout.fillMaxWidth
import androidx.glance.layout.height
import androidx.glance.layout.padding
import androidx.glance.layout.size
import androidx.glance.layout.width
import androidx.glance.text.FontWeight
import androidx.glance.text.Text
import androidx.glance.text.TextStyle
import app.bonfire.BonfireApp
import app.bonfire.MainActivity
import app.bonfire.push.Notifier
import app.bonfire.ui.theme.StatePalette

/**
 * The home-screen widget (docs/m4.md): counts by state and the most
 * pressing sessions, across all hubs, from the summaries the app or its
 * push service saved. A session opens with a tap.
 */
class SummaryWidget : GlanceAppWidget() {
    override val sizeMode = SizeMode.Exact

    override suspend fun provideGlance(context: Context, id: GlanceId) {
        val summaries = Summaries.flow(context)
        provideContent {
            val all by summaries.collectAsState()
            GlanceTheme { Content(context, Overall.of(all.values)) }
        }
    }

    @Composable
    private fun Content(ctx: Context, o: Overall) {
        val size = LocalSize.current
        // The header and padding take 48 dp, each row 28.
        val rows = ((size.height.value - 48) / 28).toInt().coerceIn(0, o.top.size)
        Column(
            GlanceModifier.fillMaxSize().appWidgetBackground().background(GlanceTheme.colors.widgetBackground)
                .cornerRadius(16.dp).padding(horizontal = 14.dp, vertical = 10.dp),
        ) {
            Row(
                GlanceModifier.fillMaxWidth().height(28.dp).clickable(actionStartActivity(home(ctx, o))),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Text("Bonfire", style = TextStyle(fontWeight = FontWeight.Bold, fontSize = 14.sp, color = GlanceTheme.colors.onSurface))
                Spacer(GlanceModifier.defaultWeight())
                Counts(o)
            }
            if (rows == 0 && o.top.isEmpty() && size.height.value >= 80) {
                Text("没有需要你或工作中的会话", style = TextStyle(fontSize = 13.sp, color = GlanceTheme.colors.onSurfaceVariant),
                    modifier = GlanceModifier.padding(top = 8.dp))
            }
            for (e in o.top.take(rows)) Session(ctx, e)
        }
    }

    @Composable
    private fun Counts(o: Overall) {
        if (o.needsYou + o.working + o.unread == 0) {
            Text("都安静", style = TextStyle(fontSize = 13.sp, color = GlanceTheme.colors.onSurfaceVariant))
            return
        }
        for ((n, state) in listOf(o.needsYou to "needs_you", o.working to "working", o.unread to "unread")) {
            if (n == 0) continue
            Spacer(GlanceModifier.width(10.dp))
            Dot(state)
            Spacer(GlanceModifier.width(4.dp))
            Text("$n", style = TextStyle(fontSize = 13.sp, fontWeight = FontWeight.Medium, color = GlanceTheme.colors.onSurface))
        }
    }

    /**
     * One session: the dot, the title, and on the right the machine. As in
     * the app's list, only "needs you" is written out, and finished unseen
     * is bold.
     */
    @Composable
    private fun Session(ctx: Context, e: SummaryEntry) {
        val open = Intent(Intent.ACTION_VIEW, Notifier.warpUri(e.hub, e.session), ctx, MainActivity::class.java)
        Row(
            GlanceModifier.fillMaxWidth().height(28.dp).clickable(actionStartActivity(open)),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Dot(e.state)
            Spacer(GlanceModifier.width(10.dp))
            Text(e.title, maxLines = 1, modifier = GlanceModifier.defaultWeight(), style = TextStyle(
                fontSize = 14.sp, color = GlanceTheme.colors.onSurface,
                fontWeight = if (e.state == "unread") FontWeight.Bold else FontWeight.Normal,
            ))
            Spacer(GlanceModifier.width(8.dp))
            if (e.state == "needs_you") {
                val tone = StatePalette.needsYou
                Text("需要你", maxLines = 1, style = TextStyle(fontSize = 12.sp, fontWeight = FontWeight.Medium,
                    color = ColorProvider(tone.textLight, tone.textDark)))
            } else {
                Text(e.machine, maxLines = 1, style = TextStyle(fontSize = 12.sp, color = GlanceTheme.colors.onSurfaceVariant))
            }
        }
    }

    @Composable
    private fun Dot(state: String) {
        val c = dot(state)
        Box(GlanceModifier.size(8.dp).cornerRadius(4.dp).background(ColorProvider(c, c))) {}
    }

    private fun dot(state: String): Color = when (state) {
        "needs_you" -> StatePalette.needsYou.dot
        "working" -> StatePalette.working.dot
        else -> StatePalette.unread.dot
    }

    /** The app, on what needs you when something does. */
    private fun home(ctx: Context, o: Overall): Intent =
        Intent(Intent.ACTION_VIEW, if (o.needsYou > 0) NEEDS_YOU_URI else HOME_URI, ctx, MainActivity::class.java)

    companion object {
        /** Whether one is on the home screen: the hub then sends summaries. */
        fun placed(ctx: Context) = runCatching {
            AppWidgetManager.getInstance(ctx).getAppWidgetIds(ComponentName(ctx, Receiver::class.java)).isNotEmpty()
        }.getOrDefault(false)
    }

    class Receiver : GlanceAppWidgetReceiver() {
        override val glanceAppWidget: GlanceAppWidget = SummaryWidget()

        // Placed or removed: the hubs learn whether to send summaries.
        override fun onEnabled(context: Context) {
            super.onEnabled(context)
            (context.applicationContext as BonfireApp).hubs.refreshPush()
        }

        override fun onDisabled(context: Context) {
            super.onDisabled(context)
            (context.applicationContext as BonfireApp).hubs.refreshPush()
        }
    }
}
