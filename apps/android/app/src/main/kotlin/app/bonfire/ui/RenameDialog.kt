package app.bonfire.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.text.style.TextOverflow
import app.bonfire.data.HubState
import app.bonfire.net.LinkStatus
import app.bonfire.ui.theme.Space
import app.bonfire.ui.theme.palette
import bonfire.v1.SessionSummary

/** The hub capability for the user's names for sessions (docs/protocol.md §2.4). */
const val TITLES_CAP = "titles"

/** Whether this device may name sessions on a hub: an owner or limited one, on a hub that keeps names. */
fun canRename(h: HubState): Boolean =
    (h.account.role == "owner" || h.account.role == "limited") &&
        TITLES_CAP in (h.status as? LinkStatus.Online)?.welcome?.capabilities.orEmpty()

/** The agent's title, also from a hub that kept it only as the title. */
private fun SessionSummary.agentTitle(): String = if (agent_title.isEmpty() && !title_by_user) title else agent_title

/**
 * Names a session (docs/protocol.md §5.5): the user's own name, which the
 * agent's later titles no longer change, or the agent's title back.
 * [onSave] gets the name, "" for the agent's; unchanged, the dialog just closes.
 */
@Composable
fun RenameDialog(s: SessionSummary, onSave: (String) -> Unit, onDismiss: () -> Unit) {
    val p = palette
    val agent = s.agentTitle()
    val now = if (s.title_by_user) s.title else agent
    var typed by rememberSaveable { mutableStateOf(now) }
    fun save() {
        val t = typed.trim()
        when {
            t == now -> onDismiss()
            t.isEmpty() && !s.title_by_user -> onDismiss()
            else -> onSave(t)
        }
    }
    AlertDialog(
        onDismissRequest = onDismiss,
        title = { Text("改名字") },
        text = {
            Column(verticalArrangement = Arrangement.spacedBy(Space.m)) {
                WellField(typed, { typed = it.replace("\n", " ") }, agent.ifEmpty { "名字" }, onDone = ::save)
                Text("自己起的名字 agent 不再改，几台设备看到的一样。", style = MaterialTheme.typography.bodySmall, color = p.textSecondary)
                if (s.title_by_user && agent.isNotEmpty()) {
                    Text("agent 的标题：$agent", style = MaterialTheme.typography.bodySmall, color = p.textSecondary,
                        maxLines = 2, overflow = TextOverflow.Ellipsis)
                }
            }
        },
        confirmButton = { TextButton(onClick = ::save) { Text("保存") } },
        dismissButton = {
            if (s.title_by_user) {
                TextButton(onClick = { onSave("") }) { Text("用 agent 的标题") }
            } else {
                TextButton(onClick = onDismiss) { Text("取消") }
            }
        },
    )
}
