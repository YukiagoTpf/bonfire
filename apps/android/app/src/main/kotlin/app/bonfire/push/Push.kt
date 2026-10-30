package app.bonfire.push

import android.content.Context
import androidx.core.app.NotificationManagerCompat
import bonfire.v1.Envelope
import bonfire.v1.PushPlatform
import bonfire.v1.PushPrefs
import bonfire.v1.RegisterPush
import bonfire.v1.TurnDonePush
import bonfire.v1.UnregisterPush
import com.google.firebase.FirebaseApp
import com.google.firebase.messaging.FirebaseMessaging
import kotlinx.coroutines.suspendCancellableCoroutine
import kotlinx.coroutines.withTimeoutOrNull
import kotlin.coroutines.resume

/**
 * Push settings and the FCM token (docs/protocol.md §13.1). Builds without
 * a Firebase project (no google-services.json) have no pushes.
 */
class Push(private val context: Context) {
    private val prefs = context.getSharedPreferences("push", Context.MODE_PRIVATE)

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

    /** Whether the app has asked for the notification permission. */
    var asked: Boolean
        get() = prefs.getBoolean("asked", false)
        set(v) = prefs.edit().putBoolean("asked", v).apply()

    fun newToken(token: String) = prefs.edit().putString("token", token).apply()

    private suspend fun token(): String? {
        prefs.getString("token", null)?.let { return it }
        // Needs Google's servers; on networks that block them this fails
        // and the app goes without pushes.
        val t = withTimeoutOrNull(TOKEN_TIMEOUT) {
            suspendCancellableCoroutine { cont ->
                FirebaseMessaging.getInstance().token.addOnCompleteListener { task ->
                    cont.resume(if (task.isSuccessful) task.result else null)
                }
            }
        }
        t?.let(::newToken)
        return t
    }

    /**
     * What to tell a hub: the token, or to stop. A device with a token
     * counts as able to answer cards, so one whose notifications are off
     * must not keep it (docs/architecture.md §8.2). Null when the token is
     * not known yet.
     */
    suspend fun registration(): Envelope? {
        if (!available || !allowed) return Envelope(unregister_push = UnregisterPush())
        val token = token() ?: return null
        return Envelope(register_push = RegisterPush(
            platform = PushPlatform.PUSH_PLATFORM_FCM, token = token, app_id = context.packageName,
            prefs = PushPrefs(turn_done = turnDone, mute_needs_you = muteNeedsYou),
        ))
    }

    private companion object {
        const val TOKEN_TIMEOUT = 20_000L
    }
}
