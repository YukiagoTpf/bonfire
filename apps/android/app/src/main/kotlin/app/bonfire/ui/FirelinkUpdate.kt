package app.bonfire.ui

import android.content.ClipData
import androidx.compose.animation.Crossfade
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.rounded.Check
import androidx.compose.material.icons.rounded.ContentCopy
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.platform.ClipEntry
import androidx.compose.ui.platform.LocalClipboard
import androidx.compose.ui.platform.LocalHapticFeedback
import androidx.compose.ui.unit.dp
import app.bonfire.data.FIRELINK_UPDATE_COMMAND
import app.bonfire.data.HubState
import app.bonfire.data.label
import app.bonfire.net.LinkStatus
import app.bonfire.ui.theme.Mono
import app.bonfire.ui.theme.Motion
import app.bonfire.ui.theme.Radius
import app.bonfire.ui.theme.Space
import app.bonfire.ui.theme.palette
import bonfire.v1.HubUpdate
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

/**
 * A newer firelink for a hub (docs/protocol.md §3.6): the app cannot update
 * it, so it says what to run on the server, with a copy key. [named] puts the
 * hub's name in the title, for a device paired with several.
 */
@Composable
fun FirelinkUpdateDialog(h: HubState, update: HubUpdate, named: Boolean, onDismiss: () -> Unit) {
    val p = palette
    val running = (h.status as? LinkStatus.Online)?.welcome?.server_version.orEmpty()
    AlertDialog(
        onDismissRequest = onDismiss,
        title = { Text(if (named) "${h.account.hubName.ifBlank { h.account.hubId }} 有新版" else "Firelink 有新版") },
        text = {
            Column(verticalArrangement = Arrangement.spacedBy(Space.m)) {
                if (running.isNotBlank()) Text("当前版本 $running", style = MaterialTheme.typography.bodySmall, color = p.textSecondary)
                Text("新版本 ${update.label()}", style = MaterialTheme.typography.titleSmall)
                Text("在服务器上运行：", style = MaterialTheme.typography.bodyMedium, modifier = Modifier.padding(top = Space.xs))
                CommandLine(FIRELINK_UPDATE_COMMAND, "更新命令")
                Text("核对签名后换上新版并重启 Firelink，App 会自己重连。", style = MaterialTheme.typography.bodySmall, color = p.textSecondary)
            }
        },
        confirmButton = { TextButton(onClick = onDismiss) { Text("好") } },
    )
}

/**
 * A command to run elsewhere: monospace and selectable, a copy key on its
 * right that turns into a check for a moment (docs/ui-guidelines.md 2.2, 3.3).
 */
@Composable
private fun CommandLine(command: String, what: String) {
    val p = palette
    val clipboard = LocalClipboard.current
    val haptics = LocalHapticFeedback.current
    val scope = rememberCoroutineScope()
    var copied by remember { mutableStateOf(false) }
    Row(
        Modifier.fillMaxWidth().clip(RoundedCornerShape(Radius.control)).background(p.well).padding(start = Space.l, end = Space.xs),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        SelectionContainer(Modifier.weight(1f).padding(vertical = Space.m)) { Text(command, style = Mono, color = p.text) }
        IconButton({
            scope.launch {
                clipboard.setClipEntry(ClipEntry(ClipData.newPlainText("Bonfire", command)))
                haptics.performHapticFeedback(HapticFeedbackType.Confirm)
                copied = true
                delay(1_500)
                copied = false
            }
        }) {
            Crossfade(copied, animationSpec = Motion.snappy(), label = "copied") { done ->
                Icon(if (done) Icons.Rounded.Check else Icons.Rounded.ContentCopy, if (done) "已复制$what" else "复制$what",
                    tint = p.textSecondary, modifier = Modifier.size(16.dp))
            }
        }
    }
}
