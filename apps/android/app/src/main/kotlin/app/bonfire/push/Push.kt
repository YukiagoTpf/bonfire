package app.bonfire.push

import android.content.Context
import android.util.Log
import androidx.core.app.NotificationManagerCompat
import app.bonfire.live.Live
import bonfire.v1.Envelope
import bonfire.v1.PushPlatform
import bonfire.v1.PushPrefs
import bonfire.v1.RegisterPush
import bonfire.v1.TurnDonePush
import bonfire.v1.UnregisterPush
import com.google.firebase.FirebaseApp
import com.google.firebase.messaging.FirebaseMessaging
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.suspendCancellableCoroutine
import kotlinx.coroutines.withTimeoutOrNull
import kotlin.coroutines.resume

/**
 * Push settings and the FCM token (docs/protocol.md §13.1). Builds without
 * a Firebase project (no google-services.json) have no pushes.
 */
class Push(private val context: Context) {
    private val prefs = context.getSharedPreferences("push", Context.MODE_PRIVATE)

    private val _status = MutableStateFlow("")
    /** How pushes stand, in the user's words, for the settings. */
    val status: StateFlow<String> = _status

    fun report(s: String) {
        _status.value = s
        Log.i(TAG, s)
    }

    /** The app was built with a Firebase project. */
    val available: Boolean get() = FirebaseApp.getApps(context).isNotEmpty()

    /** The system lets the app post notifications. */
    val allowed: Boolean get() = NotificationManagerCompat.from(context).areNotificationsEnabled()

    var turnDone: TurnDonePush
        get() = TurnDonePush.fromValue(prefs.getInt("turn_done", 0)) ?: TurnDonePush.TURN_DONE_PUSH_UNSPECIFIED
        set(v) = prefs.edit().putInt("turn_done", v.value).apply()

    var muteNeedsYou: Boolean
        get() = prefs.getBoolean("mute_needs_you", false)
        set(v) = prefs.edit().putBoolean("mute_needs_you", v).apply()

    /** "Done" even while someone uses the session's computer (docs/architecture.md §9.1). */
    var atComputer: Boolean
        get() = prefs.getBoolean("push_at_computer", false)
        set(v) = prefs.edit().putBoolean("push_at_computer", v).apply()

    /** Whether the app has asked for the notification permission. */
    var asked: Boolean
        get() = prefs.getBoolean("asked", false)
        set(v) = prefs.edit().putBoolean("asked", v).apply()

    fun newToken(token: String) = prefs.edit().putString("token", token).apply()

    private suspend fun token(): String? {
        prefs.getString("token", null)?.let { return it }
        // Needs Google's servers; on networks that block them this fails
        // and the app goes without pushes.
        report("正在向 Google 申请推送 token…")
        var why = "20 秒没有回应"
        val t = withTimeoutOrNull(TOKEN_TIMEOUT) {
            suspendCancellableCoroutine { cont ->
                FirebaseMessaging.getInstance().token.addOnCompleteListener { task ->
                    if (!task.isSuccessful) why = task.exception?.let { it.message ?: it.javaClass.simpleName } ?: "未知原因"
                    cont.resume(if (task.isSuccessful) task.result else null)
                }
            }
        }
        if (t == null) report("拿不到推送 token（$why）。手机要能连上 Google 的服务") else newToken(t)
        return t
    }

    /**
     * What to tell a hub: the token, or to stop. A device with a token
     * counts as able to answer cards, so one whose notifications are off
     * must not keep it (docs/architecture.md §8.2). Null when the token is
     * not known yet.
     */
    suspend fun registration(summary: Boolean = Live.wantsSummaries(context)): Envelope? {
        if (!available || !allowed) {
            report(if (!available) "这个版本没有接 Firebase" else "系统里关了 Bonfire 的通知")
            return Envelope(unregister_push = UnregisterPush())
        }
        val token = token() ?: return null
        return Envelope(register_push = RegisterPush(
            platform = PushPlatform.PUSH_PLATFORM_FCM, token = token, app_id = context.packageName,
            prefs = PushPrefs(turn_done = turnDone, mute_needs_you = muteNeedsYou, summary = summary, push_at_computer = atComputer),
        ))
    }

    private companion object {
        const val TOKEN_TIMEOUT = 20_000L
        const val TAG = "BonfirePush"
    }
}
