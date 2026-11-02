package app.bonfire.ui

import android.app.NotificationManager
import android.content.Intent
import android.os.Build
import android.provider.Settings
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.selection.toggleable
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.RadioButton
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.unit.dp
import app.bonfire.data.Hubs
import app.bonfire.live.LiveNotification
import bonfire.v1.TurnDonePush

/** Which pushes this phone wants (docs/architecture.md §9.1). */
@Composable
fun NotifySettingsDialog(hubs: Hubs, onDismiss: () -> Unit) {
    val push = hubs.push
    val ctx = LocalContext.current
    var cards by remember { mutableStateOf(!push.muteNeedsYou) }
    var live by remember { mutableStateOf(LiveNotification.enabled(ctx)) }
    // Unspecified is the hub's default: long turns only.
    var turnDone by remember {
        mutableStateOf(push.turnDone.takeIf { it != TurnDonePush.TURN_DONE_PUSH_UNSPECIFIED } ?: TurnDonePush.TURN_DONE_PUSH_LONG)
    }
    var atComputer by remember { mutableStateOf(push.atComputer) }
    val muted = MaterialTheme.colorScheme.onSurfaceVariant

    AlertDialog(
        onDismissRequest = onDismiss,
        confirmButton = { TextButton(onClick = onDismiss) { Text("好") } },
        title = { Text("通知") },
        text = {
            Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                val status by push.status.collectAsState()
                if (status.isNotBlank()) Text(status, style = MaterialTheme.typography.bodySmall, color = muted)
                when {
                    !push.available -> Text("这个版本没有接 Firebase，收不到推送。", color = muted)
                    !push.allowed -> Row(verticalAlignment = Alignment.CenterVertically) {
                        Text("系统里关了 Bonfire 的通知。", color = muted, modifier = Modifier.weight(1f))
                        TextButton(onClick = {
                            ctx.startActivity(Intent(Settings.ACTION_APP_NOTIFICATION_SETTINGS)
                                .putExtra(Settings.EXTRA_APP_PACKAGE, ctx.packageName))
                        }) { Text("去打开") }
                    }
                }
                Row(
                    Modifier.fillMaxWidth().toggleable(cards, role = Role.Switch) {
                        cards = it
                        push.muteNeedsYou = !it
                        hubs.refreshPush()
                    }.padding(vertical = 8.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Text("agent 等你回答时", modifier = Modifier.weight(1f))
                    Switch(checked = cards, onCheckedChange = null)
                }
                Text("一轮做完时", style = MaterialTheme.typography.labelLarge, modifier = Modifier.padding(top = 8.dp))
                for ((v, label) in listOf(
                    TurnDonePush.TURN_DONE_PUSH_ALWAYS to "总是通知",
                    TurnDonePush.TURN_DONE_PUSH_LONG to "做了 2 分钟以上的才通知",
                    TurnDonePush.TURN_DONE_PUSH_NEVER to "不通知",
                )) {
                    Row(
                        Modifier.fillMaxWidth().selectable(turnDone == v, role = Role.RadioButton) {
                            turnDone = v
                            push.turnDone = v
                            hubs.refreshPush()
                        }.padding(vertical = 4.dp),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        RadioButton(selected = turnDone == v, onClick = null)
                        Text(label, modifier = Modifier.padding(start = 12.dp))
                    }
                }
                Text("看过的不会再通知；App 开着时也不通知。", style = MaterialTheme.typography.bodySmall, color = muted,
                    modifier = Modifier.padding(top = 8.dp))
                if (turnDone != TurnDonePush.TURN_DONE_PUSH_NEVER) {
                    Row(
                        Modifier.fillMaxWidth().toggleable(atComputer, role = Role.Switch) {
                            atComputer = it
                            push.atComputer = it
                            hubs.refreshPush()
                        }.padding(top = 8.dp, bottom = 4.dp),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        Text("电脑前有人时也通知", modifier = Modifier.weight(1f))
                        Switch(checked = atComputer, onCheckedChange = null)
                    }
                    Text("关着时，那台电脑的键盘、鼠标 2 分钟内动过，就不通知「做完了」。", style = MaterialTheme.typography.bodySmall, color = muted)
                }
                // One ongoing notification for all sessions (docs/m4.md).
                Row(
                    Modifier.fillMaxWidth().padding(top = 8.dp).toggleable(live, role = Role.Switch) {
                        live = it
                        LiveNotification.setEnabled(ctx, it)
                        hubs.refreshPush()
                    }.padding(vertical = 8.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Text("常驻通知", modifier = Modifier.weight(1f))
                    Switch(checked = live, onCheckedChange = null)
                }
                Text("一直显示哪些在等你、哪些在干活，没事时收起。", style = MaterialTheme.typography.bodySmall, color = muted)
                // Android 16 and later show it in the status bar, unless turned off for the app.
                if (live && Build.VERSION.SDK_INT >= 36 && !ctx.getSystemService(NotificationManager::class.java).canPostPromotedNotifications()) {
                    Row(verticalAlignment = Alignment.CenterVertically) {
                        Text("系统里关了 Bonfire 的实时更新，不会显示在状态栏。", style = MaterialTheme.typography.bodySmall, color = muted,
                            modifier = Modifier.weight(1f))
                        TextButton(onClick = {
                            ctx.startActivity(Intent(Settings.ACTION_APP_NOTIFICATION_PROMOTION_SETTINGS)
                                .putExtra(Settings.EXTRA_APP_PACKAGE, ctx.packageName))
                        }) { Text("去打开") }
                    }
                }
            }
        },
    )
}
