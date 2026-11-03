package app.bonfire.live

import android.annotation.SuppressLint
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.os.Build
import androidx.core.app.NotificationCompat
import androidx.core.app.NotificationManagerCompat
import app.bonfire.MainActivity
import app.bonfire.R
import app.bonfire.push.Notifier
import app.bonfire.ui.agentLabel
import app.bonfire.ui.theme.Ember
import androidx.compose.ui.graphics.toArgb

/**
 * One ongoing notification for the whole phone (docs/m4.md): what needs
 * you, what works and what finished unseen, the most pressing session on
 * top. Android 16 and later promote it to a Live Update: on the lock
 * screen, at the top of the shade, and as a chip in the status bar; on 17
 * the counts are its metrics. It shows while something needs you or works,
 * and goes when all is quiet.
 */
object LiveNotification {
    const val CHANNEL = "live"
    private const val TAG = "live"
    private const val PREFS = "live"

    fun channel() = NotificationChannel(CHANNEL, "常驻状态", NotificationManager.IMPORTANCE_DEFAULT).apply {
        description = "哪些在等你、哪些在干活，一直显示在通知栏和状态栏"
        // It changes all the time; only the cards' own notifications make a sound.
        setSound(null, null)
        enableVibration(false)
        setShowBadge(false)
    }

    private fun prefs(ctx: Context) = ctx.applicationContext.getSharedPreferences(PREFS, Context.MODE_PRIVATE)

    /** The switch in the notification settings; on unless turned off. */
    fun enabled(ctx: Context) = prefs(ctx).getBoolean("enabled", true)

    fun setEnabled(ctx: Context, on: Boolean) {
        prefs(ctx).edit().putBoolean("enabled", on).putBoolean("dismissed", false).apply()
        Live.refresh(ctx)
    }

    @SuppressLint("MissingPermission") // checked: areNotificationsEnabled
    fun show(ctx: Context, o: Overall) {
        val nm = NotificationManagerCompat.from(ctx)
        val prefs = prefs(ctx)
        if (!o.live || o.top.isEmpty()) {
            // All quiet: the next time something runs it shows again.
            if (prefs.getBoolean("dismissed", false)) prefs.edit().putBoolean("dismissed", false).apply()
            nm.cancel(TAG, 0)
            return
        }
        // Swiped away: not again until all is quiet (a Live Update's rule).
        if (!enabled(ctx) || prefs.getBoolean("dismissed", false) || !nm.areNotificationsEnabled()) {
            nm.cancel(TAG, 0)
            return
        }
        nm.notify(TAG, 0, build(ctx, o))
    }

    private fun build(ctx: Context, o: Overall) = run {
        val head = o.top.first()
        val b = NotificationCompat.Builder(ctx, CHANNEL)
            .setSmallIcon(R.drawable.ic_notification)
            .setColor(Ember.toArgb())
            .setContentTitle(head.title.ifBlank { "Bonfire" })
            .setContentText(headline(head))
            .setOngoing(true)
            .setOnlyAlertOnce(true)
            .setSilent(true)
            .setCategory(NotificationCompat.CATEGORY_STATUS)
            .setRequestPromotedOngoing(true)
            .setContentIntent(open(ctx, head))
            .setDeleteIntent(PendingIntent.getBroadcast(ctx, 0, Intent(ctx, Dismissed::class.java), PendingIntent.FLAG_IMMUTABLE))
            // Locked, with private content hidden: only the counts.
            .setPublicVersion(NotificationCompat.Builder(ctx, CHANNEL)
                .setSmallIcon(R.drawable.ic_notification)
                .setContentTitle("Bonfire")
                .setContentText(counts(o))
                .build())
        // The chip: how many need you; else the working one's clock.
        if (o.needsYou > 0) b.setShortCriticalText("${o.needsYou} 需要你")
        if (head.since > 0 && head.state != "unread") {
            b.setWhen(head.since).setUsesChronometer(true).setShowWhen(true)
        } else {
            b.setShowWhen(false)
        }
        if (Build.VERSION.SDK_INT >= 37) {
            b.setStyle(NotificationCompat.MetricStyle()
                .addMetric(metric(o.needsYou, "需要你", NotificationCompat.SEMANTIC_STYLE_DANGER))
                .addMetric(metric(o.working, "工作中", NotificationCompat.SEMANTIC_STYLE_CAUTION))
                .addMetric(metric(o.unread, "完成未看", NotificationCompat.SEMANTIC_STYLE_SAFE))
                .setCriticalMetric(if (o.needsYou > 0) 0 else NotificationCompat.MetricStyle.METRIC_INDEX_NONE))
        } else {
            b.setSubText(counts(o))
            b.setStyle(NotificationCompat.BigTextStyle().bigText(o.top.joinToString("\n", transform = ::line)))
        }
        b.build()
    }

    /** A count, coloured by its state only when there are some. */
    private fun metric(n: Int, label: String, style: Int) = NotificationCompat.Metric(
        NotificationCompat.Metric.FixedInt(n), label, if (n > 0) style else NotificationCompat.SEMANTIC_STYLE_UNSPECIFIED,
    )

    fun stateLabel(state: String) = when (state) {
        "needs_you" -> "需要你"
        "working" -> "工作中"
        else -> "完成未看"
    }

    /** "1 个需要你 · 2 个在工作 · 3 个做完未看". */
    fun counts(o: Overall) = listOf(o.needsYou to "个需要你", o.working to "个在工作", o.unread to "个做完未看")
        .filter { it.first > 0 }.joinToString(" · ") { "${it.first} ${it.second}" }.ifEmpty { "都安静" }

    /** What the most pressing session is about. */
    private fun headline(e: SummaryEntry) = when (e.state) {
        "needs_you" -> if (e.text.isBlank()) "需要你" else "需要你：${e.text}"
        "working" -> listOf("工作中", agentLabel(e.agent), e.machine).filter { it.isNotBlank() }.joinToString(" · ")
        else -> if (e.text.isBlank()) "做完了" else "做完了：${e.text}"
    }

    /** One session in the expanded list. */
    private fun line(e: SummaryEntry) = listOf(stateLabel(e.state), e.title, e.machine).filter { it.isNotBlank() }.joinToString(" · ")

    /** Opens a session from outside the app. */
    fun open(ctx: Context, e: SummaryEntry): PendingIntent {
        val i = Intent(Intent.ACTION_VIEW, Notifier.warpUri(e.hub, e.session), ctx, MainActivity::class.java)
        return PendingIntent.getActivity(ctx, "live|${e.hub}/${e.session}".hashCode(), i,
            PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT)
    }

    /** The notification was swiped away. */
    class Dismissed : BroadcastReceiver() {
        override fun onReceive(context: Context, intent: Intent) {
            prefs(context).edit().putBoolean("dismissed", true).apply()
        }
    }
}
