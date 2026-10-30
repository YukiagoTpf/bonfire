package app.bonfire.ui

import androidx.compose.animation.core.RepeatMode
import androidx.compose.animation.core.animateFloat
import androidx.compose.animation.core.infiniteRepeatable
import androidx.compose.animation.core.rememberInfiniteTransition
import androidx.compose.animation.core.tween
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Add
import androidx.compose.material.icons.filled.MoreVert
import androidx.compose.material.icons.filled.Notifications
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.ExtendedFloatingActionButton
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Scaffold
import androidx.compose.material3.Text
import androidx.compose.material3.TopAppBar
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import app.bonfire.data.HubState
import app.bonfire.data.Hubs
import app.bonfire.data.key
import app.bonfire.net.CloseCode
import app.bonfire.net.HubError
import app.bonfire.net.LinkStatus
import app.bonfire.ui.theme.StateColors
import bonfire.v1.EnvStatus
import bonfire.v1.Interaction
import bonfire.v1.HostStatus
import bonfire.v1.Resolution
import bonfire.v1.SessionState
import bonfire.v1.SessionSummary
import kotlinx.coroutines.delay

/** Opens a session: hub id and session key. */
typealias OpenSession = (String, String) -> Unit

/** A dot in the state's colour; needs you and working breathe. */
@Composable
fun StateDot(state: SessionState, size: Int = 10) {
    val color = StateColors.of(state)
    val alpha = if (StateColors.breathes(state)) {
        val t = rememberInfiniteTransition(label = "breathe")
        t.animateFloat(0.35f, 1f, infiniteRepeatable(tween(1100), RepeatMode.Reverse), label = "alpha").value
    } else 1f
    Box(Modifier.size(size.dp).alpha(alpha).background(color, CircleShape))
}

/** The answer to a card, or why it did not count. */
suspend fun answerCard(hubs: Hubs, hubId: String, ixId: String, r: Resolution): String? = try {
    hubs.resolve(hubId, ixId, r)
    null
} catch (e: HubError) {
    when (e.code) {
        "already_resolved" -> {
            val by = e.detail?.already_resolved?.resolved_by
            if (by?.device_id == "local") "已在电脑上处理" else "已在 ${by?.device_name ?: "别的设备"} 上回答"
        }
        "prompt_changed" -> "屏幕上的内容变了，请看新的卡片"
        "expired" -> "已经过期了"
        "disconnected" -> "没连上 hub"
        else -> e.message ?: e.code
    }
} catch (e: Exception) {
    e.message ?: "出错了"
}

/**
 * The home page: what needs you across all hubs, then every session by
 * machine, in state order. [selected] ("hubId|key") marks the session open
 * beside the list.
 */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun HomeScreen(
    hubs: Hubs, states: List<HubState>, onOpen: OpenSession, onAddHub: () -> Unit, onNewSession: (() -> Unit)?,
    selected: String? = null,
) {
    var menu by remember { mutableStateOf(false) }
    var notifySettings by remember { mutableStateOf(false) }
    // Machines whose ended sessions are unfolded.
    val showEnded = remember { mutableStateMapOf<String, Boolean>() }
    if (notifySettings) NotifySettingsDialog(hubs) { notifySettings = false }
    var now by remember { mutableLongStateOf(System.currentTimeMillis()) }
    LaunchedEffect(Unit) {
        while (true) {
            delay(15_000)
            now = System.currentTimeMillis()
        }
    }
    Scaffold(
        floatingActionButton = {
            if (onNewSession != null) {
                ExtendedFloatingActionButton(onClick = onNewSession, icon = { Icon(Icons.Default.Add, null) }, text = { Text("新建会话") })
            }
        },
        topBar = {
            TopAppBar(
                title = { Text("Bonfire") },
                actions = {
                    IconButton(onClick = { menu = true }) { Icon(Icons.Default.MoreVert, contentDescription = "菜单") }
                    DropdownMenu(expanded = menu, onDismissRequest = { menu = false }) {
                        DropdownMenuItem(
                            text = { Text("添加 hub") }, leadingIcon = { Icon(Icons.Default.Add, null) },
                            onClick = { menu = false; onAddHub() },
                        )
                        DropdownMenuItem(
                            text = { Text("通知") }, leadingIcon = { Icon(Icons.Default.Notifications, null) },
                            onClick = { menu = false; notifySettings = true },
                        )
                        for (h in states) {
                            DropdownMenuItem(
                                text = { Text("移除 ${h.account.hubName.ifBlank { h.account.hubId }}") },
                                onClick = { menu = false; hubs.remove(h.account.hubId) },
                            )
                        }
                    }
                },
            )
        },
    ) { pad ->
        val cards = states.flatMap { h -> h.fleet.pending.map { h to it } }
        val listState = rememberLazyListState()
        // A new card goes on top; the list would otherwise stay anchored on
        // what was first on screen and hide it.
        var seenCards by remember { mutableStateOf(cards.size) }
        LaunchedEffect(cards.size) {
            if (cards.size > seenCards && listState.firstVisibleItemIndex <= 3) listState.animateScrollToItem(0)
            seenCards = cards.size
        }
        Box(Modifier.fillMaxSize().padding(pad), contentAlignment = Alignment.TopCenter) {
            LazyColumn(
                Modifier.widthIn(max = 720.dp).fillMaxWidth(), state = listState,
                contentPadding = PaddingValues(horizontal = 12.dp, vertical = 8.dp),
                verticalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                for (h in states) {
                    hubBanner(h, now)?.let { msg ->
                        item(key = "banner-${h.account.hubId}") {
                            Text(msg, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.error,
                                modifier = Modifier.padding(horizontal = 4.dp))
                        }
                    }
                }
                if (cards.isNotEmpty()) {
                    item(key = "needs-you") { SectionTitle("需要你 · ${cards.size}") }
                    items(cards, key = { (h, ix) -> "ix-${h.account.hubId}-${ix.id}" }) { (h, ix) ->
                        val s = h.fleet.session(ix.session.key())
                        NeedsYouCard(
                            ix = ix,
                            sessionTitle = s?.displayTitle() ?: ix.session?.session_id.orEmpty(),
                            place = h.fleet.machines[ix.session?.machine_id]?.name.orEmpty(),
                            onAnswer = { r -> answerCard(hubs, h.account.hubId, ix.id, r) },
                            onOpen = { onOpen(h.account.hubId, ix.session.key()) },
                        )
                    }
                }
                for (h in states) {
                    val byMachine = h.fleet.sortedSessions().groupBy { it.ref?.machine_id.orEmpty() }
                    val machines = h.fleet.machines.values.sortedWith(compareBy({ !it.online }, { it.name }))
                    for (m in machines) {
                        val sessions = byMachine[m.machine_id].orEmpty()
                        item(key = "m-${h.account.hubId}-${m.machine_id}") {
                            val envs = h.fleet.envs.values.filter { it.machine_id == m.machine_id }
                            MachineHeader(m.name, m.online, envs.map { it.env_id to it.status }, multiHub = states.size > 1, hubName = h.account.hubName)
                        }
                        if (sessions.isEmpty()) {
                            item(key = "m-empty-${h.account.hubId}-${m.machine_id}") {
                                Text("没有会话", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant,
                                    modifier = Modifier.padding(start = 12.dp, bottom = 8.dp))
                            }
                        }
                        // Ended sessions pile up; they wait folded at the bottom.
                        val (ended, running) = sessions.partition { it.host_status == HostStatus.HOST_STATUS_NOT_RUNNING }
                        items(running, key = { "s-${h.account.hubId}-${it.ref.key()}" }) { s ->
                            SessionRow(s, now, selected = selected == "${h.account.hubId}|${s.ref.key()}") { onOpen(h.account.hubId, s.ref.key()) }
                        }
                        if (ended.isNotEmpty()) {
                            val fold = "${h.account.hubId}-${m.machine_id}"
                            val open = showEnded[fold] == true
                            item(key = "ended-$fold") {
                                Text(
                                    (if (open) "▾ " else "▸ ") + "未运行 · ${ended.size}",
                                    style = MaterialTheme.typography.labelLarge, color = MaterialTheme.colorScheme.onSurfaceVariant,
                                    modifier = Modifier.fillMaxWidth().clickable { showEnded[fold] = !open }.padding(horizontal = 12.dp, vertical = 10.dp),
                                )
                            }
                            if (open) {
                                items(ended, key = { "s-${h.account.hubId}-${it.ref.key()}" }) { s ->
                                    SessionRow(s, now, selected = selected == "${h.account.hubId}|${s.ref.key()}") { onOpen(h.account.hubId, s.ref.key()) }
                                }
                            }
                        }
                    }
                }
                if (states.all { it.fleet.machines.isEmpty() }) {
                    item { Text("还没有机器。在电脑上运行 bonfire kindle 把它加进来。", modifier = Modifier.padding(16.dp)) }
                }
            }
        }
    }
}

/** Why a hub is not live, once that has lasted 5 s (docs/protocol.md §3.2). */
private fun hubBanner(h: HubState, now: Long): String? {
    val name = h.account.hubName.ifBlank { h.account.hubId }
    return when (val st = h.status) {
        is LinkStatus.Offline -> if (now - st.since > 5_000) "$name 连不上，显示的是缓存的内容" else null
        is LinkStatus.Rejected -> when (st.code) {
            CloseCode.AUTH -> "$name 不认这台设备了，请重新配对"
            CloseCode.REPLACED -> "$name：这台设备在别处登录了"
            CloseCode.VERSION -> "$name 的版本和 App 不兼容，请升级"
            else -> "$name 拒绝了连接（${st.code}）"
        }
        else -> null
    }
}

@Composable
private fun SectionTitle(text: String) {
    Text(text, style = MaterialTheme.typography.titleSmall, color = MaterialTheme.colorScheme.primary,
        modifier = Modifier.padding(start = 4.dp, top = 8.dp, bottom = 2.dp))
}

@Composable
private fun MachineHeader(name: String, online: Boolean, envs: List<Pair<String, EnvStatus>>, multiHub: Boolean, hubName: String) {
    Column(Modifier.padding(start = 4.dp, top = 12.dp)) {
        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            Box(Modifier.size(8.dp).background(if (online) StateColors.Unread else StateColors.Offline, CircleShape))
            Text(name, style = MaterialTheme.typography.titleMedium)
            if (multiHub) Text(hubName, style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
            val notes = envs.mapNotNull { (id, st) ->
                val label = if (id == "native") "" else id.removePrefix("wsl:") + " "
                when (st) {
                    EnvStatus.ENV_STATUS_HOST_DOWN -> "${label}herdr 没在运行"
                    EnvStatus.ENV_STATUS_SLEEPING -> "${label}休眠"
                    EnvStatus.ENV_STATUS_ERROR -> "${label}出错"
                    else -> null
                }
            }
            if (!online) Text("离线", style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
            else if (notes.isNotEmpty()) Text(notes.joinToString("，"), style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.error)
        }
        HorizontalDivider(Modifier.padding(top = 6.dp))
    }
}

@Composable
fun SessionRow(s: SessionSummary, now: Long, selected: Boolean = false, onClick: () -> Unit) {
    val bg = if (selected) MaterialTheme.colorScheme.secondaryContainer else Color.Transparent
    Row(
        Modifier.fillMaxWidth().clip(RoundedCornerShape(12.dp)).background(bg).clickable(onClick = onClick)
            .padding(horizontal = 8.dp, vertical = 10.dp),
        verticalAlignment = Alignment.Top,
    ) {
        Box(Modifier.padding(top = 6.dp)) { StateDot(s.state) }
        Spacer(Modifier.width(12.dp))
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Text(
                    s.displayTitle(), style = MaterialTheme.typography.bodyLarge, maxLines = 1, overflow = TextOverflow.Ellipsis,
                    fontWeight = if (s.state == SessionState.SESSION_STATE_UNREAD || s.state == SessionState.SESSION_STATE_NEEDS_YOU) FontWeight.SemiBold else FontWeight.Normal,
                    modifier = Modifier.weight(1f, fill = false),
                )
                Spacer(Modifier.width(8.dp))
                Text(ago(s.updated_at_ms, now), style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
            }
            val place = listOf(agentLabel(s.agent), s.workspace_name, stateLabel(s.state) + if (s.pending_interactions > 0) " ${s.pending_interactions}" else "")
                .filter { it.isNotBlank() }.joinToString(" · ")
            Text(place, style = MaterialTheme.typography.labelMedium, color = MaterialTheme.colorScheme.onSurfaceVariant, maxLines = 1)
            if (s.last_text.isNotBlank()) {
                Text(s.last_text, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant,
                    maxLines = 2, overflow = TextOverflow.Ellipsis)
            }
        }
    }
}
