package app.bonfire.push

import android.annotation.SuppressLint
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.net.Uri
import android.os.Bundle
import androidx.core.app.NotificationCompat
import androidx.core.app.NotificationManagerCompat
import app.bonfire.MainActivity
import app.bonfire.R
import app.bonfire.data.Fleet
import app.bonfire.data.PairRequestPush
import app.bonfire.data.SpaceWaitingNotification
import app.bonfire.data.Spaces
import app.bonfire.data.parsePairRequestPush
import app.bonfire.live.Live
import app.bonfire.live.LiveNotification
import app.bonfire.ui.agentLabel
import app.bonfire.ui.displayLabel
import app.bonfire.ui.duration
import app.bonfire.ui.theme.Ember
import androidx.compose.ui.graphics.toArgb
import bonfire.v1.Answer
import bonfire.v1.Answers
import bonfire.v1.Attention
import bonfire.v1.DialogChoice
import bonfire.v1.Interaction
import bonfire.v1.InteractionState
import bonfire.v1.PairRequest
import bonfire.v1.PermissionDecision
import bonfire.v1.PermissionScope
import bonfire.v1.Resolution
import bonfire.v1.SessionState
import org.json.JSONArray

/** What a notification button answers. */
data class CardAnswer(
    val hub: String,
    val session: String,
    val ix: String,
    /**
     * question, permission, permission_destructive, permission_open or
     * dialog (docs/protocol.md §13.3).
     */
    val kind: String,
    val key: String,
    val label: String,
    val rev: String,
    val title: String,
) {
    /**
     * The answer, as the card in the app would give it (ui/Cards.kt). A
     * question needs its card for the exact wording; null if it does not
     * fit a button.
     */
    fun resolution(card: Interaction?): Resolution? = when (kind) {
        "permission" -> Resolution(permission = if (key == "allow") {
            PermissionDecision(allow = true, scope = PermissionScope.PERMISSION_SCOPE_ONCE)
        } else {
            PermissionDecision(allow = false)
        })
        // Never allowed from a notification (docs/protocol.md §13.3).
        "permission_destructive" -> if (key == "deny") Resolution(permission = PermissionDecision(allow = false)) else null
        "dialog" -> Resolution(dialog = DialogChoice(option_key = key, rev = rev))
        "question" -> card?.question?.questions?.singleOrNull()?.let { q ->
            Resolution(answers = Answers(answers = listOf(Answer(question = q.question, selected = listOf(key)))))
        }
        else -> null
    }

    fun into(i: Intent): Intent = i
        .putExtra("hub", hub).putExtra("session", session).putExtra("ix", ix).putExtra("kind", kind)
        .putExtra("key", key).putExtra("label", label).putExtra("rev", rev).putExtra("title", title)

    companion object {
        fun from(i: Intent): CardAnswer? {
            fun s(k: String) = i.getStringExtra(k).orEmpty()
            if (s("hub").isEmpty() || s("ix").isEmpty()) return null
            return CardAnswer(s("hub"), s("session"), s("ix"), s("kind"), s("key"), s("label"), s("rev"), s("title"))
        }
    }
}

/**
 * The notifications pushes turn into (docs/protocol.md §13). The hub only
 * sends data; the wording is the app's.
 */
object Notifier {
    private const val NEEDS_YOU = "needs_you"
    private const val TURN_DONE = "turn_done"
    const val UPDATES = "updates"
    private const val EXTRA_HUB = "bonfire.hub"
    /** Android shows three buttons at most. */
    private const val MAX_ACTIONS = 3

    /** False once nothing of ours is showing; saves asking on every update. */
    @Volatile private var maybeShowing = true

    fun channels(ctx: Context) {
        ctx.getSystemService(NotificationManager::class.java).createNotificationChannels(listOf(
            NotificationChannel(NEEDS_YOU, "等你", NotificationManager.IMPORTANCE_HIGH).apply {
                description = "agent 在等你回答"
            },
            NotificationChannel(TURN_DONE, "做完了", NotificationManager.IMPORTANCE_DEFAULT).apply {
                description = "agent 做完了一轮"
            },
            NotificationChannel(UPDATES, "更新", NotificationManager.IMPORTANCE_DEFAULT).apply {
                description = "App 的新版本装好了"
            },
            LiveNotification.channel(),
        ))
    }

    private fun cardTag(ix: String) = "i:$ix"
    private fun turnTag(hub: String, session: String) = "t:$hub/$session"
    private fun spaceTag(hub: String) = "s:$hub"
    internal fun pairRequestTag(requestId: String) = "p:$requestId"
    internal fun dismissTag(ix: String): String = if (ix.startsWith("p:")) ix else cardTag(ix)

    /** bonfire://warp/<hub>/<machine>/<env>/<session> */
    fun warpUri(hub: String, session: String): Uri {
        val b = Uri.Builder().scheme("bonfire").authority("warp").appendPath(hub)
        session.split('/', limit = 3).forEach { b.appendPath(it) }
        return b.build()
    }

    /** One push's data, as it arrived. */
    fun show(ctx: Context, d: Map<String, String>) {
        when (d["kind"]) {
            "needs_you" -> card(ctx, d)
            "dismiss" -> d["ix"]?.takeIf { it.isNotBlank() }?.let { NotificationManagerCompat.from(ctx).cancel(dismissTag(it), 0) }
            "turn_done" -> turnDone(ctx, d)
            "plugin" -> plugin(ctx, d)
            "pair_request" -> pairRequest(ctx, d)
            "space_waiting" -> spaceWaiting(ctx, d)
            // Not a notification of its own: the live one, the widget and the tile.
            "summary" -> Live.fromPush(ctx, d)
        }
    }

    internal fun spaceWaitingContent(d: Map<String, String>): SpaceWaitingNotification? =
        Spaces.parseSpaceWaiting(d)

    internal fun pairRequestContent(d: Map<String, String>): PairRequestPush? =
        parsePairRequestPush(d)

    fun cancelPairRequest(ctx: Context, requestId: String) {
        if (requestId.isBlank()) return
        NotificationManagerCompat.from(ctx).cancel(pairRequestTag(requestId), 0)
    }

    private fun pairRequest(ctx: Context, d: Map<String, String>) {
        val info = pairRequestContent(d) ?: return
        val intent = Intent(Intent.ACTION_VIEW, Uri.parse(info.link), ctx, MainActivity::class.java)
            .putExtra("hub_id", info.hubId)
            .putExtra("request_id", info.requestId)
            .putExtra("kind", "pair_request")
        val openIntent = PendingIntent.getActivity(
            ctx,
            "pair_req:${info.hubId}:${info.requestId}".hashCode(),
            intent,
            PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT,
        )
        val b = NotificationCompat.Builder(ctx, NEEDS_YOU)
            .setSmallIcon(R.drawable.ic_notification)
            .setColor(Ember.toArgb())
            .setWhen(d["ts"]?.toLongOrNull() ?: System.currentTimeMillis())
            .setShowWhen(true)
            .setAutoCancel(true)
            .setCategory(NotificationCompat.CATEGORY_REMINDER)
            .setContentTitle(info.title)
            .setContentText(info.text)
            .setStyle(NotificationCompat.BigTextStyle().bigText(info.text))
            .setContentIntent(openIntent)
            .addExtras(Bundle().apply { putString(EXTRA_HUB, info.hubId) })
        if (info.subText.isNotEmpty()) b.setSubText(info.subText)
        post(ctx, pairRequestTag(info.requestId), b)
    }

    private fun spaceWaiting(ctx: Context, d: Map<String, String>) {
        val info = spaceWaitingContent(d) ?: return
        val intent = Intent(Intent.ACTION_VIEW, Uri.parse(info.link), ctx, MainActivity::class.java)
            .putExtra("hub_id", info.hubId)
        val openIntent = PendingIntent.getActivity(
            ctx,
            "space:${info.hubId}".hashCode(),
            intent,
            PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT,
        )
        val b = NotificationCompat.Builder(ctx, NEEDS_YOU)
            .setSmallIcon(R.drawable.ic_notification)
            .setColor(Ember.toArgb())
            .setWhen(d["ts"]?.toLongOrNull() ?: System.currentTimeMillis())
            .setShowWhen(true)
            .setAutoCancel(true)
            .setCategory(NotificationCompat.CATEGORY_REMINDER)
            .setContentTitle(info.title)
            .setContentText(info.text)
            .setStyle(NotificationCompat.BigTextStyle().bigText(info.text))
            .setContentIntent(openIntent)
            .addExtras(Bundle().apply { putString(EXTRA_HUB, info.hubId) })
        post(ctx, spaceTag(info.hubId), b)
    }

    private fun card(ctx: Context, d: Map<String, String>) {
        val hub = Spaces.pushHubId(d) ?: return
        val session = d["session"] ?: return
        val ix = d["ix"] ?: return
        val kind = d["ix_kind"].orEmpty()
        val title = d["title"].orEmpty().ifBlank { "等你" }
        val text = d["text"].orEmpty()
        val b = base(ctx, NEEDS_YOU, hub, session, d)
            .setContentTitle(title)
            .setContentText(text)
            .setStyle(NotificationCompat.BigTextStyle().bigText(text))
            .setCategory(NotificationCompat.CATEGORY_REMINDER)
        for ((key, label) in options(kind, d["options"]).take(MAX_ACTIONS)) {
            val a = CardAnswer(hub, session, ix, kind, key, label, d["rev"].orEmpty(), title)
            val i = a.into(Intent(ctx, AnswerReceiver::class.java))
            b.addAction(0, label, PendingIntent.getBroadcast(ctx, "$ix|$key".hashCode(), i,
                PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT))
        }
        post(ctx, cardTag(ix), b)
        // One notification per session (docs/protocol.md §13.2): the card takes the place of its "done".
        NotificationManagerCompat.from(ctx).cancel(turnTag(hub, session), 0)
    }

    /**
     * The buttons: plans need reading, and typed answers the app. What
     * cannot be undone is never allowed from a notification: only 拒绝.
     */
    internal fun options(kind: String, json: String?): List<Pair<String, String>> = when (kind) {
        "permission" -> listOf("allow" to "允许", "deny" to "拒绝")
        "permission_destructive" -> listOf("deny" to "拒绝")
        // Cannot be allowed just once: answered in the app.
        "permission_open" -> emptyList()
        "question", "dialog" -> runCatching {
            val arr = JSONArray(json ?: "[]")
            (0 until arr.length()).map { arr.getJSONObject(it).let { o -> o.getString("key") to displayLabel(o.getString("label")) } }
        }.getOrDefault(emptyList())
        else -> emptyList()
    }

    private fun turnDone(ctx: Context, d: Map<String, String>) {
        val hub = Spaces.pushHubId(d) ?: return
        val session = d["session"] ?: return
        val text = d["text"].orEmpty()
        val took = d["duration_ms"]?.toLongOrNull()?.let { "，用了 " + duration(it) }.orEmpty()
        val b = base(ctx, TURN_DONE, hub, session, d)
            .setContentTitle(d["title"].orEmpty().ifBlank { "agent" } + " 做完了" + took)
            .setContentText(text)
            .setStyle(NotificationCompat.BigTextStyle().bigText(text))
        post(ctx, turnTag(hub, session), b)
    }

    private fun plugin(ctx: Context, d: Map<String, String>) {
        val hub = Spaces.pushHubId(d) ?: return
        val uri = d["session"]?.let { warpUri(hub, it) } ?: d["project_name"]?.let {
            Uri.Builder().scheme("bonfire").authority("project").appendPath(it).appendQueryParameter("hub_id", hub).build()
        } ?: Uri.Builder().scheme("bonfire").authority("space").appendPath(hub).build()
        val channel = if (d["level"] == "attention") NEEDS_YOU else TURN_DONE
        val text = d["text"].orEmpty()
        val intent = Intent(Intent.ACTION_VIEW, uri, ctx, MainActivity::class.java).putExtra("hub_id", hub)
        val open = PendingIntent.getActivity(ctx, "$hub|$uri".hashCode(), intent,
            PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT)
        val b = base(ctx, channel, hub, d["session"].orEmpty(), d)
            .setContentTitle(d["title"])
            .setContentText(text)
            .setStyle(NotificationCompat.BigTextStyle().bigText(text))
            .setContentIntent(open)
        post(ctx, "p:$hub/${d["session"] ?: d["project"]}", b)
    }

    private fun base(ctx: Context, channel: String, hub: String, session: String, d: Map<String, String>) =
        NotificationCompat.Builder(ctx, channel)
            .setSmallIcon(R.drawable.ic_notification)
            .setColor(Ember.toArgb())
            .setSubText(listOf(d["machine"].orEmpty(), d["agent"]?.let(::agentLabel).orEmpty()).filter { it.isNotBlank() }.joinToString(" · "))
            .setWhen(d["ts"]?.toLongOrNull() ?: System.currentTimeMillis())
            .setShowWhen(true)
            .setAutoCancel(true)
            .setContentIntent(open(ctx, hub, session))
            .addExtras(Bundle().apply { putString(EXTRA_HUB, hub) })

    private fun open(ctx: Context, hub: String, session: String): PendingIntent {
        val i = Intent(Intent.ACTION_VIEW, warpUri(hub, session), ctx, MainActivity::class.java).putExtra("hub_id", hub)
        return PendingIntent.getActivity(ctx, "$hub/$session".hashCode(), i,
            PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT)
    }

    @SuppressLint("MissingPermission") // checked: areNotificationsEnabled
    private fun post(ctx: Context, tag: String, b: NotificationCompat.Builder) {
        val nm = NotificationManagerCompat.from(ctx)
        if (!nm.areNotificationsEnabled()) return
        nm.notify(tag, 0, b.build())
        maybeShowing = true
    }

    /** A button was pressed: say so in place of the buttons. */
    fun answering(ctx: Context, a: CardAnswer) {
        val b = base(ctx, NEEDS_YOU, a.hub, a.session, emptyMap())
            .setContentTitle(a.title)
            .setContentText("正在回答「${a.label}」…")
            .setOnlyAlertOnce(true)
            .setProgress(0, 0, true)
        post(ctx, cardTag(a.ix), b)
    }

    /** The answer did not go through; tapping opens the session. */
    fun failed(ctx: Context, a: CardAnswer, why: String) {
        val b = base(ctx, NEEDS_YOU, a.hub, a.session, emptyMap())
            .setContentTitle(a.title)
            .setContentText("「${a.label}」没有生效：$why")
            .setOnlyAlertOnce(true)
        post(ctx, cardTag(a.ix), b)
    }

    fun answered(ctx: Context, a: CardAnswer) = NotificationManagerCompat.from(ctx).cancel(cardTag(a.ix), 0)

    /**
     * Clears what the fleet shows is handled: cards no longer pending,
     * sessions seen or working again. Pushes skip a device in the
     * foreground, so its notifications are cleared here.
     */
    fun sync(
        ctx: Context,
        hub: String,
        fleet: Fleet,
        pairRequests: List<PairRequest> = emptyList(),
        pairRequestsKnown: Boolean = false,
        now: Long = System.currentTimeMillis(),
    ) {
        if (!maybeShowing) return
        val nm = ctx.getSystemService(NotificationManager::class.java)
        val active = nm.activeNotifications
        if (active.isEmpty()) {
            maybeShowing = false
            return
        }
        for (sbn in active) {
            if (sbn.notification.extras.getString(EXTRA_HUB) != hub) continue
            val tag = sbn.tag ?: continue
            val handled = when {
                tag.startsWith("i:") -> fleet.interactions[tag.removePrefix("i:")]?.state != InteractionState.INTERACTION_STATE_PENDING
                tag.startsWith("t:") -> fleet.session(tag.removePrefix("t:$hub/"))?.state.let {
                    it != null && it != SessionState.SESSION_STATE_UNREAD
                }
                tag.startsWith("p:") && !tag.contains('/') -> pairRequestsKnown &&
                    pairRequests.none { it.request_id == tag.removePrefix("p:") && (it.expires_at_ms <= 0L || it.expires_at_ms > now) }
                tag.startsWith("s:") -> fleet.rev > 0 &&
                    fleet.interactions.values.none { it.state == InteractionState.INTERACTION_STATE_PENDING } &&
                    fleet.sessions.values.none {
                        it.state == SessionState.SESSION_STATE_NEEDS_YOU || it.attention == Attention.ATTENTION_WAITING_ON_YOU
                    }
                else -> false
            }
            if (handled) nm.cancel(tag, sbn.id)
        }
    }
}
