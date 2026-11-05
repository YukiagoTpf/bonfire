package app.bonfire.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.size
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp
import app.bonfire.data.HubState
import app.bonfire.data.Hubs
import app.bonfire.data.TEAMS_CAP
import app.bonfire.net.LinkStatus
import app.bonfire.ui.theme.Space
import app.bonfire.ui.theme.palette
import bonfire.v1.AttentionRules
import kotlinx.coroutines.launch

/** The hubs whose home page rules this device may see: those that know of teams. */
fun rulesHubs(states: List<HubState>): List<HubState> =
    states.filter { TEAMS_CAP in (it.status as? LinkStatus.Online)?.welcome?.capabilities.orEmpty() }

/**
 * 首页规则 (docs/layout.md §11.5, docs/protocol.md §5.7): when sessions
 * leave the home page on their own, and how long a worker's question waits
 * for its leader. Kept on each hub; only an owner changes them.
 */
@Composable
fun HomeRulesDialog(hubs: Hubs, states: List<HubState>, onDismiss: () -> Unit) {
    val p = palette
    val scope = rememberCoroutineScope()
    val targets = rulesHubs(states)
    var hubId by remember { mutableStateOf(targets.firstOrNull()?.account?.hubId) }
    val h = targets.firstOrNull { it.account.hubId == hubId }
    val owner = h?.account?.role == "owner"
    var rules by remember(hubId) { mutableStateOf<AttentionRules?>(null) }
    var error by remember(hubId) { mutableStateOf<String?>(null) }
    var saving by remember { mutableStateOf(false) }
    LaunchedEffect(hubId) {
        val id = hubId ?: return@LaunchedEffect
        hubs.attentionRules(id).fold({ rules = it }, { error = "没读到首页规则：${it.message.orEmpty()}" })
    }
    fun save(r: AttentionRules) {
        val id = hubId ?: return
        val before = rules
        rules = r
        saving = true
        scope.launch {
            hubs.setAttentionRules(id, r)?.let { rules = before; error = "没改成：$it" }
            saving = false
        }
    }
    AlertDialog(
        onDismissRequest = onDismiss,
        title = { Text("首页规则") },
        text = {
            Column(Modifier.verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(Space.l)) {
                if (targets.isEmpty()) {
                    Text("连着的 Firelink 都还没有这些规则，升级以后才能改", color = p.textSecondary)
                    return@Column
                }
                if (targets.size > 1) {
                    Picker("Firelink", h?.account?.hubName.orEmpty(), targets.map { it.account.hubId to it.account.hubName.ifBlank { it.account.hubId } }) { hubId = it }
                }
                val r = rules
                when {
                    error != null -> NoticeLine(error.orEmpty(), NoticeKind.ERROR, filled = false)
                    r == null -> Box(Modifier.fillMaxWidth().padding(Space.l), contentAlignment = Alignment.Center) {
                        CircularProgressIndicator(Modifier.size(20.dp), strokeWidth = 2.dp, color = p.textTertiary)
                    }
                    else -> {
                        Picker(
                            "安静多久后归档", hoursLabel(r.archive_idle_hours),
                            listOf(0, 6, 12, 24, 48, 72, 168).map { it.toString() to hoursLabel(it) }, enabled = owner && !saving,
                        ) { save(r.copy(archive_idle_hours = it.toInt())) }
                        Row(verticalAlignment = Alignment.CenterVertically) {
                            Column(Modifier.weight(1f)) {
                                Text("测试和闲聊结束就归档", style = MaterialTheme.typography.bodyLarge)
                            }
                            Switch(r.archive_tests, { save(r.copy(archive_tests = it)) }, enabled = owner && !saving)
                        }
                        Picker(
                            "Worker 的提问多久没人答就给你", minutesLabel(r.escalate_after_minutes),
                            listOf(0, 5, 10, 30, 60).map { it.toString() to minutesLabel(it) }, enabled = owner && !saving,
                        ) { save(r.copy(escalate_after_minutes = it.toInt())) }
                        if (!owner) Text("只有这个 Firelink 的主人能改", style = MaterialTheme.typography.bodySmall, color = p.textSecondary)
                    }
                }
            }
        },
        confirmButton = { TextButton(onDismiss) { Text("好") } },
    )
}

private fun hoursLabel(h: Int) = when {
    h == 0 -> "不自动归档"
    h % 24 == 0 -> "${h / 24} 天"
    else -> "$h 小时"
}

private fun minutesLabel(m: Int) = if (m == 0) "一直给 Leader" else "$m 分钟"

/** A row that says its value and opens a menu to pick another. */
@Composable
private fun Picker(title: String, value: String, options: List<Pair<String, String>>, enabled: Boolean = true, onPick: (String) -> Unit) {
    var open by remember { mutableStateOf(false) }
    Row(verticalAlignment = Alignment.CenterVertically) {
        Text(title, style = MaterialTheme.typography.bodyLarge, modifier = Modifier.weight(1f))
        Box {
            TextButton({ open = true }, enabled = enabled) { Text(value, maxLines = 1) }
            DropdownMenu(open, onDismissRequest = { open = false }) {
                for ((k, label) in options) DropdownMenuItem(text = { Text(label) }, onClick = { open = false; onPick(k) })
            }
        }
    }
}
