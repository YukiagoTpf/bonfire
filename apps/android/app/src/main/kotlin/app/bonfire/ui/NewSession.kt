package app.bonfire.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.FilterChip
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp
import app.bonfire.data.HubState
import app.bonfire.data.Hubs
import app.bonfire.data.key
import app.bonfire.net.HubError
import app.bonfire.net.LinkStatus
import bonfire.v1.EnvStatus
import bonfire.v1.Envelope
import bonfire.v1.Launcher
import bonfire.v1.ListLaunchers
import bonfire.v1.StartSession
import kotlinx.coroutines.launch

/** An environment a session can start in. */
private data class Place(val hub: HubState, val machineId: String, val envId: String, val label: String)

/**
 * Starts a session: machine and environment, launcher (only those set up on
 * that machine), directory, and an optional first message
 * (docs/architecture.md §7.1).
 */
@OptIn(ExperimentalLayoutApi::class)
@Composable
fun NewSessionDialog(hubs: Hubs, states: List<HubState>, onDismiss: () -> Unit, onStarted: OpenSession) {
    val scope = rememberCoroutineScope()
    val places = states.filter { it.status is LinkStatus.Online && it.account.role == "owner" }.flatMap { h ->
        h.fleet.envs.values.filter { it.status == EnvStatus.ENV_STATUS_ONLINE }.map { e ->
            val m = h.fleet.machines[e.machine_id]?.name ?: e.machine_id
            Place(h, e.machine_id, e.env_id, if (e.env_id == "native") m else "$m · ${e.env_id}")
        }
    }
    var place by remember { mutableStateOf(places.firstOrNull()) }
    var launchers by remember { mutableStateOf<List<Launcher>>(emptyList()) }
    var launcher by remember { mutableStateOf<String?>(null) }
    var cwd by remember { mutableStateOf("") }
    var prompt by remember { mutableStateOf("") }
    var busy by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf<String?>(null) }

    LaunchedEffect(place) {
        val p = place ?: return@LaunchedEffect
        launchers = emptyList()
        launcher = null
        val link = hubs.link(p.hub.account.hubId) ?: return@LaunchedEffect
        try {
            launchers = link.call(Envelope(list_launchers = ListLaunchers(machine_id = p.machineId, env_id = p.envId))).launcher_list?.launchers.orEmpty()
            launcher = launchers.firstOrNull()?.name
        } catch (e: HubError) {
            error = e.message
        }
    }
    // Directories recently used on that machine.
    val recent = place?.let { p ->
        p.hub.fleet.sessions.values.filter { it.ref?.machine_id == p.machineId && it.ref?.env_id == p.envId && it.cwd.isNotBlank() }
            .sortedByDescending { it.updated_at_ms }.map { it.cwd }.distinct().take(8)
    }.orEmpty()

    AlertDialog(
        onDismissRequest = { if (!busy) onDismiss() },
        title = { Text("新建会话") },
        text = {
            Column(Modifier.verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                if (places.isEmpty()) Text("没有在线的机器")
                Label("机器")
                FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    for (p in places) FilterChip(selected = p == place, onClick = { place = p }, label = { Text(p.label) })
                }
                Label("启动配置")
                if (place != null && launchers.isEmpty() && error == null) CircularProgressIndicator()
                FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    for (l in launchers) {
                        FilterChip(selected = l.name == launcher, onClick = { launcher = l.name },
                            label = { Text(l.description.ifBlank { l.name }) })
                    }
                }
                Label("目录")
                OutlinedTextField(cwd, { cwd = it }, singleLine = true, placeholder = { Text("/home/me/project") }, modifier = Modifier.fillMaxWidth())
                FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    for (d in recent) FilterChip(selected = d == cwd, onClick = { cwd = d }, label = { Text(d.substringAfterLast('/').ifBlank { d }) })
                }
                OutlinedTextField(prompt, { prompt = it }, label = { Text("第一句话（可选）") }, modifier = Modifier.fillMaxWidth(), maxLines = 6)
                error?.let { Text(it, color = MaterialTheme.colorScheme.error) }
                if (busy) Text("正在启动，可能要几十秒……", style = MaterialTheme.typography.bodySmall)
            }
        },
        confirmButton = {
            TextButton(
                enabled = !busy && place != null && launcher != null && cwd.isNotBlank(),
                onClick = {
                    val p = place ?: return@TextButton
                    val link = hubs.link(p.hub.account.hubId) ?: return@TextButton
                    busy = true
                    error = null
                    scope.launch {
                        try {
                            val s = link.call(Envelope(start_session = StartSession(
                                machine_id = p.machineId, env_id = p.envId, cwd = cwd.trim(), launcher = launcher!!, prompt = prompt.trim(),
                            ))).session_summary
                            onStarted(p.hub.account.hubId, s?.ref.key())
                        } catch (e: HubError) {
                            error = e.message
                        } finally {
                            busy = false
                        }
                    }
                },
            ) { Text("启动") }
        },
        dismissButton = { TextButton(onClick = onDismiss, enabled = !busy) { Text("取消") } },
    )
}

@Composable
private fun Label(text: String) {
    Text(text, style = MaterialTheme.typography.labelLarge, color = MaterialTheme.colorScheme.onSurfaceVariant)
}
