package app.bonfire.push

import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent

/**
 * Shows a push from adb, for trying notifications without FCM:
 *
 *     adb shell am broadcast -a app.bonfire.DEBUG_PUSH -p app.bonfire \
 *       --es kind needs_you --es hub <hub id> --es session <m>/<e>/<s> ...
 *
 * Every string extra becomes a data field (docs/protocol.md §13.3).
 */
class DebugPushReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        val extras = intent.extras ?: return
        val data = extras.keySet().mapNotNull { k -> extras.getString(k)?.let { k to it } }.toMap()
        Notifier.show(context, data)
    }
}
