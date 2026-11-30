package app.bonfire.ui

import androidx.compose.runtime.LaunchedEffect
import androidx.compose.material3.pulltorefresh.PullToRefreshBox
import android.widget.Toast
import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.background
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.rounded.KeyboardArrowRight
import androidx.compose.material.icons.rounded.Add
import androidx.compose.material.icons.rounded.Computer
import androidx.compose.material.icons.rounded.DeleteOutline
import androidx.compose.material.icons.rounded.Face
import androidx.compose.material.icons.rounded.Rule
import androidx.compose.material.icons.rounded.Link
import androidx.compose.material.icons.rounded.MoreHoriz
import androidx.compose.material.icons.rounded.Notifications
import androidx.compose.material.icons.rounded.Refresh
import androidx.compose.material.icons.rounded.SystemUpdate
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.Icon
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
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.compose.material.icons.rounded.Check
import androidx.compose.material.icons.rounded.Devices
import androidx.compose.material.icons.rounded.QrCodeScanner
import androidx.compose.material.icons.rounded.ViewKanban
import androidx.compose.material.icons.rounded.Warning
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.clickable
import app.bonfire.data.BoardLine
import app.bonfire.data.canInvite
import app.bonfire.data.canOfferScanApprove
import app.bonfire.data.firelinkUpdateLine
import app.bonfire.data.firelinkUpdates
import app.bonfire.data.osDisplayName
import app.bonfire.data.problemLine
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import app.bonfire.data.EnvCaps
import app.bonfire.data.HubState
import app.bonfire.data.Hubs
import app.bonfire.data.Projects
import app.bonfire.data.buildLine
import app.bonfire.data.isBehind
import app.bonfire.data.placed
import app.bonfire.data.shows
import app.bonfire.net.LinkStatus
import app.bonfire.ui.theme.Mono
import app.bonfire.ui.theme.Space
import app.bonfire.ui.theme.palette
import app.bonfire.ui.theme.text
import app.bonfire.update.UpdateState
import app.bonfire.update.Updater
import bonfire.v1.Env
import bonfire.v1.EnvStatus
import bonfire.v1.Machine
import bonfire.v1.SessionState
import kotlinx.coroutines.launch

/** "macOS", "Linux", "Windows" for a machine's os. */
fun osName(os: String): String = osDisplayName(os)

/** An environment's name and how it is, when that is worth a word: "WSL Ubuntu 休眠", "herdr 没在运行", "Acme 休眠". */
private fun envLine(e: Env): String? {
    val label = when {
        e.env_id == "native" -> "herdr"
        e.env_id.startsWith("wsl:") -> "WSL " + e.env_id.removePrefix("wsl:")
        // A plugin's: the name it gives, else its own (docs/protocol.md §11.11).
        else -> e.name.ifBlank { e.env_id.removePrefix("plugin:") }
    }
    return when (e.status) {
        EnvStatus.ENV_STATUS_HOST_DOWN -> "$label 没在运行"
        EnvStatus.ENV_STATUS_SLEEPING -> "$label 休眠"
        EnvStatus.ENV_STATUS_ERROR -> "$label 出错" + if (e.error.isNotBlank()) "：${e.error}" else ""
        EnvStatus.ENV_STATUS_ONLINE -> if (e.env_id == "native") null else label
        else -> if (e.env_id == "native") null else "$label 离线"
    }
}

/** Whether a machine can be told to update to its hub's newest bonfire now (docs/architecture.md §14.2). */
private fun canUpdate(h: HubState, m: Machine, now: Long) =
    h.account.role == "owner" && !h.stale(now) && m.online && m.updates_itself && m.latest_build > m.daemon_build

/** Updates a machine; says something only when it did not start: the row shows the new build (docs/ui-guidelines.md 5.6). */
@Composable
private fun rememberUpdate(hubs: Hubs): (String, String) -> Unit {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    return remember(hubs) {
        { hubId, machineId -> scope.launch { hubs.updateMachine(hubId, machineId)?.let { Toast.makeText(context, it, Toast.LENGTH_LONG).show() } } }
    }
}

/**
 * The 电脑 tab (docs/layout.md §3.4): the machines by hub, with how each
 * hub's connection is, and what a machine runs and may use; then managing
 * the app: hubs, notifications, updates.
 */
@Composable
fun MachinesScreen(
    hubs: Hubs, updater: Updater, live: List<HubState>, onMachine: (String, String) -> Unit, actions: ListActions,
    selectedMachine: String? = null, onBoard: (String) -> Unit = {}, onAddMachine: ((String) -> Unit)? = null,
    onAddDevice: ((String) -> Unit)? = null, onScanApprove: (() -> Unit)? = null,
) {
    val listState = rememberLazyListState()
    val steady = rememberSteady(live, listState)
    val states = steady.states
    val now = rememberNow()
    val p = palette
    val update = rememberUpdate(hubs)
    var removing by remember { mutableStateOf<HubState?>(null) }
    removing?.let { h ->
        val name = h.account.hubName.ifBlank { h.account.hubId }
        AlertDialog(
            onDismissRequest = { removing = null },
            title = { Text("移除 $name？") },
            text = { Text("这台设备不再连它，要重新配对才能再连上。") },
            confirmButton = { DangerButton("移除 Firelink", { removing = null; hubs.remove(h.account.hubId) }) },
            dismissButton = { TextButton(onClick = { removing = null }) { Text("取消") } },
        )
    }
    val all = states.flatMap { h -> h.fleet.machines.values.filter { states.shows(h, it.machine_id, now) }.map { h to it } }
    // A hub out of reach: whether its machines are on is not known (F16).
    val online = all.count { (h, m) -> !h.stale(now) && m.online }
    val connected = states.any { it.status is LinkStatus.Online }
    val counts = placed(states, now).filter { !it.ended }.groupBy { "${it.hubId}|${it.s.ref?.machine_id}" }
    val boards = homeOf(states, now).boards.groupBy { "${it.board.hubId}|${it.board.machineId}" }
    // Hubs this device may add computers and devices to (docs/protocol.md §9.7).
    val inviting = states.filter { it.canInvite() }
    var pickHub by remember { mutableStateOf<((String) -> Unit)?>(null) }
    pickHub?.let { go ->
        AlertDialog(
            onDismissRequest = { pickHub = null },
            title = { Text("加到哪个 Firelink？") },
            text = {
                Column {
                    for (h in inviting) {
                        Text(
                            h.account.hubName.ifBlank { h.account.hubId }, style = MaterialTheme.typography.bodyLarge,
                            modifier = Modifier.fillMaxWidth().clickable { pickHub = null; go(h.account.hubId) }.padding(vertical = Space.l),
                        )
                    }
                }
            },
            confirmButton = {},
            dismissButton = { TextButton(onClick = { pickHub = null }) { Text("取消") } },
        )
    }
    val toHub: ((String) -> Unit) -> Unit = { go -> if (inviting.size == 1) go(inviting[0].account.hubId) else pickHub = go }
    val firelinks = states.firelinkUpdates()
    var firelinkOffer by remember { mutableStateOf<String?>(null) }
    firelinks.firstOrNull { (h, _) -> h.account.hubId == firelinkOffer }?.let { (h, up) ->
        FirelinkUpdateDialog(h, up, named = states.size > 1) { firelinkOffer = null }
    }

    // The indicator shows while the pull is under way; the hubs' titles then say how connecting goes.
    var pulling by remember { mutableStateOf(false) }
    LaunchedEffect(pulling) { pulling = false }
    PullToRefreshBox(
        isRefreshing = pulling,
        onRefresh = {
            pulling = true
            for (h in states) if (h.status !is LinkStatus.Online) hubs.reconnect(h.account.hubId)
        },
        modifier = Modifier.fillMaxSize().background(p.page), contentAlignment = Alignment.TopCenter,
    ) {
        LazyColumn(
            Modifier.widthIn(max = 720.dp).fillMaxSize().then(steady.watch),
            state = listState,
            contentPadding = PaddingValues(start = Space.xl, end = Space.xl, bottom = Space.xxxl),
        ) {
            item(key = "header") {
                TabHeader(
                    "电脑",
                    when {
                        !connected && states.none { it.stale(now) } -> "正在连接…"
                        all.isEmpty() -> null
                        else -> "$online/${all.size} 台在线"
                    },
                )
            }
            for (h in states) {
                val machines = h.fleet.machines.values.filter { states.shows(h, it.machine_id, now) }.sortedWith(compareBy({ !it.online }, { it.name }))
                item(key = "hub-${h.account.hubId}") {
                    HubHeader(h, now, small = states.size == 1, Modifier.animateItem(), onReconnect = { hubs.reconnect(h.account.hubId) },
                        onRemove = { removing = h })
                }
                if (machines.isEmpty()) {
                    item(key = "hub-empty-${h.account.hubId}") {
                        if (onAddMachine != null && h.canInvite()) {
                            ActionRow(Icons.Rounded.Add, "添加第一台电脑", first = true, last = true, modifier = Modifier.animateItem()) { onAddMachine(h.account.hubId) }
                        } else {
                            Text(
                                "没有电脑", style = MaterialTheme.typography.bodySmall, color = p.textSecondary,
                                modifier = Modifier.animateItem().fillMaxWidth().cardSlice(true, true, p.card).padding(horizontal = RowPadH, vertical = Space.l),
                            )
                        }
                    }
                }
                itemsIndexed(machines, key = { _, m -> "m-${h.account.hubId}-${m.machine_id}" }) { i, m ->
                    val sessions = counts["${h.account.hubId}|${m.machine_id}"].orEmpty()
                    fun n(st: SessionState) = sessions.count { it.state == st }
                    MachineRow(
                        h, m, h.fleet.envs.values.filter { it.machine_id == m.machine_id }.sortedBy { it.env_id != "native" }, now,
                        needsYou = n(SessionState.SESSION_STATE_NEEDS_YOU), working = n(SessionState.SESSION_STATE_WORKING),
                        unread = n(SessionState.SESSION_STATE_UNREAD),
                        first = i == 0, last = i == machines.lastIndex, selected = selectedMachine == "${h.account.hubId}|${m.machine_id}",
                        modifier = Modifier.animateItem(), boards = boards["${h.account.hubId}|${m.machine_id}"].orEmpty(), onBoard = onBoard,
                        onUpdate = if (canUpdate(h, m, now)) ({ update(h.account.hubId, m.machine_id) }) else null,
                    ) { onMachine(h.account.hubId, m.machine_id) }
                }
            }
            if (all.isEmpty() && states.isNotEmpty()) {
                item(key = "empty") {
                    Text(
                        "还没有电脑。在电脑上运行 bonfire kindle 把它加进来。", style = MaterialTheme.typography.bodyMedium, color = p.textSecondary,
                        modifier = Modifier.padding(vertical = Space.l),
                    )
                }
            }
            // What the old home page's "…" menu held (docs/layout.md §3.5).
            item(key = "manage") { SectionHeader("管理", Modifier.padding(top = Space.l)) }
            item(key = "manage-rows") {
                val u by updater.state.collectAsStateWithLifecycle()
                Column(Modifier.fillMaxWidth()) {
                    val adding = inviting.isNotEmpty() && onAddMachine != null && onAddDevice != null
                    val scanApprove = onScanApprove != null && states.any { it.canOfferScanApprove() }
                    if (adding) {
                        ActionRow(Icons.Rounded.Computer, "添加电脑", first = true, last = false) { toHub(onAddMachine!!) }
                        ActionRow(Icons.Rounded.Devices, "添加设备", first = false, last = false) { toHub(onAddDevice!!) }
                    }
                    if (scanApprove) {
                        ActionRow(Icons.Rounded.QrCodeScanner, "扫码登录电脑", first = !adding, last = false) { onScanApprove() }
                    }
                    ActionRow(Icons.Rounded.Add, "添加 Firelink", first = !adding && !scanApprove, last = false, onClick = actions.onAddHub)
                    ActionRow(Icons.Rounded.Notifications, "通知", first = false, last = false, onClick = actions.onNotifySettings)
                    ActionRow(
                        Icons.Rounded.Face, "头像", first = false, last = false,
                        detail = if (LocalAvatarLook.current.mode == AvatarMode.PERSONA) "人设" else "任务", onClick = actions.onAvatars,
                    )
                    ActionRow(Icons.Rounded.Rule, "首页规则", first = false, last = false, onClick = actions.onHomeRules)
                    ActionRow(
                        Icons.Rounded.SystemUpdate, if (u is UpdateState.Current) "检查更新" else "有新版本", first = false, last = firelinks.isEmpty(),
                        tint = if (u is UpdateState.Current) null else p.ink, onClick = actions.onUpdates,
                    )
                    // A hub with a newer firelink: only the server updates it (docs/protocol.md §3.6).
                    firelinks.forEachIndexed { i, (h, up) ->
                        ActionRow(
                            Icons.Rounded.SystemUpdate, "Firelink 有新版", first = false, last = i == firelinks.lastIndex, tint = p.ink,
                            subtitle = firelinkUpdateLine(h.account.hubName.ifBlank { h.account.hubId }, up, states.size > 1),
                        ) { firelinkOffer = h.account.hubId }
                    }
                }
            }
            item(key = "end") { Spacer(Modifier.navigationBarsPadding()) }
        }
    }
}

/**
 * A hub above its machines: its name, a dot and words for its connection,
 * its address; one menu at the end, to reconnect it (first, while it is
 * not connected) or remove it (docs/ui-guidelines.md 1.4). With one hub, smaller.
 */
@Composable
private fun HubHeader(h: HubState, now: Long, small: Boolean, modifier: Modifier = Modifier, onReconnect: () -> Unit, onRemove: () -> Unit) {
    val p = palette
    var menu by remember { mutableStateOf(false) }
    val (dot, line) = hubStatus(h, now)
    Row(
        modifier.fillMaxWidth().padding(start = Space.xs, top = if (small) Space.xl else Space.xxl, bottom = Space.m),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Space.s)) {
                Text(
                    h.account.hubName.ifBlank { h.account.hubId },
                    style = if (small) MaterialTheme.typography.labelMedium else MaterialTheme.typography.titleMedium,
                    color = if (small) p.textSecondary else p.text, maxLines = 1, overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.weight(1f, fill = false),
                )
                Box(Modifier.size(7.dp).clip(CircleShape).background(dot.color()))
            }
            Text(line, style = MaterialTheme.typography.labelSmall, color = p.textSecondary, maxLines = 1, overflow = TextOverflow.Ellipsis)
            Text(hubAddress(h.account.url), style = Mono.copy(fontSize = MaterialTheme.typography.labelSmall.fontSize), color = p.textTertiary,
                maxLines = 1, overflow = TextOverflow.Ellipsis)
        }
        Box {
            RoundIcon(Icons.Rounded.MoreHoriz, "${h.account.hubName.ifBlank { h.account.hubId }} 的更多操作", { menu = true })
            DropdownMenu(menu, onDismissRequest = { menu = false }) {
                if (h.status !is LinkStatus.Online) {
                    DropdownMenuItem(
                        text = { Text("重新连接") }, leadingIcon = { Icon(Icons.Rounded.Refresh, null) },
                        onClick = { menu = false; onReconnect() },
                    )
                }
                DangerMenuItem("移除 Firelink", Icons.Rounded.DeleteOutline) { menu = false; onRemove() }
            }
        }
    }
}

/** A hub's address as people write it: its host and port. */
fun hubAddress(url: String): String = url.substringAfter("://").trimEnd('/')

/**
 * A machine under its hub: on or off, its name and tags (offline, old
 * bonfire, the chained hub it comes from), its system, build and limits,
 * its environments; on the right how many need you, work, wait unread. A
 * long press shows its build and updates it.
 */
@OptIn(ExperimentalFoundationApi::class)
@Composable
private fun MachineRow(
    h: HubState, m: Machine, envs: List<Env>, now: Long, needsYou: Int, working: Int, unread: Int,
    first: Boolean, last: Boolean, selected: Boolean, modifier: Modifier = Modifier, onUpdate: (() -> Unit)?,
    boards: List<BoardLine> = emptyList(), onBoard: (String) -> Unit = {}, onClick: () -> Unit,
) {
    val p = palette
    val stale = h.stale(now)
    val on = m.online && !stale
    var menu by remember { mutableStateOf(false) }
    Column(
        modifier.fillMaxWidth().cardSlice(first, last, if (selected) p.pressed else p.card)
            .combinedClickable(onClickLabel = "打开电脑", onLongClickLabel = "看 build 和更新", onLongClick = { menu = true }, onClick = onClick),
    ) {
        if (!first) Hairline(start = RowPadH + 32.dp)
        Row(Modifier.padding(start = RowPadH, end = RowPadH - 4.dp, top = 12.dp, bottom = 12.dp), verticalAlignment = Alignment.CenterVertically) {
            Icon(Icons.Rounded.Computer, null, tint = if (on) p.text else p.textTertiary, modifier = Modifier.size(20.dp))
            Spacer(Modifier.width(Space.l))
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Space.s)) {
                    Text(m.name, style = MaterialTheme.typography.titleSmall, color = if (on) p.text else p.textSecondary, maxLines = 1,
                        overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f, fill = false))
                    // A chained hub's machine wears that hub's name, reached through this one (docs/architecture.md §11.2).
                    if (m.hub_id.isNotEmpty()) {
                        Row(verticalAlignment = Alignment.CenterVertically) {
                            Icon(Icons.Rounded.Link, "经 ${h.account.hubName.ifBlank { h.account.hubId }} 传火", tint = p.textSecondary, modifier = Modifier.size(12.dp))
                            Spacer(Modifier.width(2.dp))
                            Text(m.hub_name.ifBlank { m.hub_id }, style = MaterialTheme.typography.labelSmall, color = p.textSecondary, maxLines = 1)
                        }
                    }
                    if (!stale && !m.online) Tag("离线")
                    if (!stale && m.isBehind()) Tag("旧版", color = p.warning)
                }
                val line = listOf(osName(m.os), if (m.daemon_build > 0) "build ${m.daemon_build}" else m.daemon_version, usageGlance(m.usage))
                    .filter { it.isNotBlank() }.joinToString(" · ")
                if (line.isNotEmpty()) Text(line, style = MaterialTheme.typography.labelSmall, color = p.textSecondary, maxLines = 1, overflow = TextOverflow.Ellipsis)
                if (on) {
                    // A board says itself in its own row below (ui-guidelines 0.4).
                    for (e in envs) {
                        if (e.status == EnvStatus.ENV_STATUS_ONLINE && boards.any { b -> b.board.envId == e.env_id }) continue
                        val l = envLine(e) ?: continue
                        Text(l, style = MaterialTheme.typography.labelSmall,
                            color = if (e.status == EnvStatus.ENV_STATUS_ERROR) p.danger else p.textSecondary, maxLines = 1,
                            overflow = TextOverflow.Ellipsis)
                    }
                    // What bonfire doctor found wanting there (docs/protocol.md §5.8); the machine's page has the list.
                    envs.firstOrNull { it.env_id == "native" }?.setup?.problemLine()?.let {
                        Text(it, style = MaterialTheme.typography.labelSmall, color = p.warning, maxLines = 1)
                    }
                }
            }
            if (!stale) StateCounts(needsYou, working, unread)
            Box {
                Icon(Icons.AutoMirrored.Rounded.KeyboardArrowRight, null, tint = p.textTertiary, modifier = Modifier.size(20.dp))
                DropdownMenu(menu, onDismissRequest = { menu = false }) {
                    DropdownMenuItem(text = { Text(m.buildLine) }, onClick = {}, enabled = false)
                    if (onUpdate != null) {
                        DropdownMenuItem(
                            text = { Text("更新到 build ${m.latest_build}") }, leadingIcon = { Icon(Icons.Rounded.SystemUpdate, null) },
                            onClick = { menu = false; onUpdate() },
                        )
                    }
                }
            }
        }
        // A plugin environment's board, under the machine (docs/layout.md §6).
        if (on) for (b in boards) BoardRow(b, indent = 32.dp) { onBoard(b.board.id) }
    }
}

/** A board's row: its icon, "<name> 看板", how many wait on you, a chevron; a hairline above unless [first]. */
@Composable
fun BoardRow(b: BoardLine, indent: Dp = 0.dp, first: Boolean = false, onClick: () -> Unit) {
    val p = palette
    if (!first) Hairline(start = RowPadH + indent)
    Row(
        Modifier.fillMaxWidth().clickable(onClickLabel = "打开看板", onClick = onClick).heightIn(min = 48.dp)
            .padding(start = RowPadH + indent, end = RowPadH - 4.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Icon(Icons.Rounded.ViewKanban, null, tint = p.textSecondary, modifier = Modifier.size(18.dp))
        Spacer(Modifier.width(Space.m))
        Text("${b.board.name} 看板", style = MaterialTheme.typography.bodyMedium, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f))
        if (b.waiting > 0) Text("${b.waiting} 件等你", style = MaterialTheme.typography.labelSmall, color = p.textSecondary, maxLines = 1)
        Icon(Icons.AutoMirrored.Rounded.KeyboardArrowRight, null, tint = p.textTertiary, modifier = Modifier.size(20.dp))
    }
}

/**
 * A machine's page (docs/layout.md §3.4): how it is, what it runs and may
 * use, updating it, starting a session on it, and its projects.
 */
@Composable
fun MachinePage(
    hubs: Hubs, live: List<HubState>, hubId: String, machineId: String, pins: Pins, onBack: (() -> Unit)?,
    onProject: (String) -> Unit, onNewSession: ((NewSessionSeed) -> Unit)?, onBoard: (String) -> Unit = {}, onSetup: () -> Unit = {},
) {
    val listState = rememberLazyListState()
    val steady = rememberSteady(live, listState)
    val states = steady.states
    val now = rememberNow()
    val p = palette
    val update = rememberUpdate(hubs)
    val h = states.firstOrNull { it.account.hubId == hubId }
    val m = h?.fleet?.machines?.get(machineId)
    val stale = h?.stale(now) != false
    val on = m?.online == true && !stale
    val envs = h?.fleet?.envs?.values.orEmpty().filter { it.machine_id == machineId }.sortedBy { it.env_id != "native" }
    val sessions = placed(states, now).filter { it.hubId == hubId && it.s.ref?.machine_id == machineId }
    val projects = Projects.recent(Projects.group(sessions), limit = Int.MAX_VALUE)
    val running = sessions.filter { !it.ended }
    fun n(st: SessionState) = running.count { it.state == st }
    // Where a session starts: herdr on the machine itself, else the first environment up.
    val startEnv = envs.firstOrNull { it.status == EnvStatus.ENV_STATUS_ONLINE && EnvCaps.of(it).start }
    val canStart = onNewSession != null && on && startEnv != null && h.account.role == "owner" && h.status is LinkStatus.Online

    Column(Modifier.fillMaxSize().background(p.page)) {
        PageHeader(
            title = m?.name ?: machineId, onBack = onBack,
            subtitle = {
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Space.s)) {
                    // Being on is said in words; the dot is plain, not a session state's colour (docs/ui-guidelines.md 4.3).
                    val (dot, word) = when {
                        stale -> p.textTertiary to "连不上 Firelink"
                        on -> p.text to "在线"
                        else -> p.textTertiary to "离线"
                    }
                    Box(Modifier.size(7.dp).clip(CircleShape).background(dot))
                    Text(listOfNotNull(word, m?.os?.let(::osName)?.takeIf { it.isNotBlank() }, m?.arch?.takeIf { it.isNotBlank() }).joinToString(" · "),
                        style = MaterialTheme.typography.labelSmall, color = p.textSecondary, maxLines = 1)
                }
            },
        )
        Box(Modifier.weight(1f).fillMaxWidth(), contentAlignment = Alignment.TopCenter) {
            LazyColumn(
                Modifier.widthIn(max = 720.dp).fillMaxSize().then(steady.watch),
                state = listState,
                contentPadding = PaddingValues(start = Space.xl, end = Space.xl, bottom = Space.xxxl),
            ) {
                if (h == null || m == null) {
                    item(key = "gone") {
                        Text("没有这台电脑", style = MaterialTheme.typography.bodyMedium, color = p.textSecondary,
                            modifier = Modifier.padding(vertical = Space.xxl).fillMaxWidth(), textAlign = TextAlign.Center)
                    }
                    return@LazyColumn
                }
                item(key = "info") {
                    val rows = buildList {
                        add("bonfire" to m.buildLine.removePrefix("bonfire "))
                        add("Firelink" to (if (m.hub_id.isNotEmpty()) "${m.hub_name.ifBlank { m.hub_id }} · 经 ${h.account.hubName.ifBlank { hubId }} 传火"
                            else h.account.hubName.ifBlank { hubId }))
                        if (on) envs.mapNotNull(::envLine).takeIf { it.isNotEmpty() }?.let { add("环境" to it.joinToString("\n")) }
                        // Each agent's limits on a line of its own.
                        m.usage.map { usageGlance(listOf(it), now) }.filter { it.isNotBlank() }.takeIf { it.isNotEmpty() }
                            ?.let { add("额度" to it.joinToString("\n")) }
                        if (!on && m.last_seen_ms > 0) add("最后在线" to ago(m.last_seen_ms, now))
                    }
                    Column(Modifier.padding(top = Space.s).fillMaxWidth().cardSlice(true, true, p.card)) {
                        rows.forEachIndexed { i, (k, v) ->
                            if (i > 0) Hairline(start = RowPadH)
                            Row(Modifier.padding(horizontal = RowPadH, vertical = 12.dp), verticalAlignment = Alignment.Top) {
                                Text(k, style = MaterialTheme.typography.bodyMedium, color = p.textSecondary, modifier = Modifier.width(88.dp))
                                Text(v, style = MaterialTheme.typography.bodyMedium, maxLines = 6, overflow = TextOverflow.Ellipsis)
                            }
                        }
                    }
                }
                val setup = envs.firstOrNull { it.env_id == "native" }?.setup
                val boards = homeOf(states, now).boards.filter { it.board.hubId == hubId && it.board.machineId == machineId }
                if (setup != null || (on && boards.isNotEmpty())) {
                    item(key = "more") {
                        Column(Modifier.padding(top = Space.l).fillMaxWidth().cardSlice(true, true, p.card)) {
                            if (setup != null) {
                                val bad = setup.problemLine()
                                Row(
                                    Modifier.fillMaxWidth().clickable(onClickLabel = "看就绪情况", onClick = onSetup).heightIn(min = 48.dp)
                                        .padding(start = RowPadH, end = RowPadH - 4.dp),
                                    verticalAlignment = Alignment.CenterVertically,
                                ) {
                                    Icon(if (bad != null) Icons.Rounded.Warning else Icons.Rounded.Check, null,
                                        tint = if (bad != null) p.warning else p.textSecondary, modifier = Modifier.size(18.dp))
                                    Spacer(Modifier.width(Space.m))
                                    Text("就绪情况", style = MaterialTheme.typography.bodyMedium, modifier = Modifier.weight(1f))
                                    Text(bad ?: "都好了", style = MaterialTheme.typography.labelSmall, color = if (bad != null) p.warning else p.textSecondary)
                                    Icon(Icons.AutoMirrored.Rounded.KeyboardArrowRight, null, tint = p.textTertiary, modifier = Modifier.size(20.dp))
                                }
                            }
                            if (on) boards.forEachIndexed { i, b -> BoardRow(b, first = i == 0 && setup == null) { onBoard(b.board.id) } }
                        }
                    }
                }
                if (canUpdate(h, m, now) || canStart) {
                    item(key = "buttons") {
                        Row(Modifier.padding(top = Space.l), horizontalArrangement = Arrangement.spacedBy(Space.m)) {
                            if (canStart) {
                                Capsule("在这台电脑上新建会话", {
                                    onNewSession(NewSessionSeed(hubId = hubId, machineId = machineId, envId = startEnv.env_id))
                                }, emphasized = true)
                            }
                            if (canUpdate(h, m, now)) Capsule("更新到 build ${m.latest_build}", { update(hubId, machineId) })
                        }
                    }
                }
                if (projects.isNotEmpty()) {
                    item(key = "projects") {
                        SectionHeader("项目") { if (!stale) StateCounts(n(SessionState.SESSION_STATE_NEEDS_YOU), n(SessionState.SESSION_STATE_WORKING), n(SessionState.SESSION_STATE_UNREAD)) }
                    }
                }
                projectRows("mp", projects, now, pins, onProject, null, showMachines = false)
                item(key = "end") { Spacer(Modifier.navigationBarsPadding()) }
            }
        }
    }
}
