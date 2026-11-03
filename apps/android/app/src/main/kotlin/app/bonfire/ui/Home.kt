package app.bonfire.ui

import android.content.Context
import android.widget.Toast
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.awaitEachGesture
import androidx.compose.foundation.gestures.awaitFirstDown
import androidx.compose.foundation.gestures.detectTapGestures
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.rounded.KeyboardArrowRight
import androidx.compose.material.icons.rounded.Add
import androidx.compose.material.icons.rounded.Check
import androidx.compose.material.icons.rounded.Close
import androidx.compose.material.icons.rounded.Computer
import androidx.compose.material.icons.rounded.Folder
import androidx.compose.material.icons.rounded.Lightbulb
import androidx.compose.material.icons.rounded.Link
import androidx.compose.material.icons.rounded.MoreHoriz
import androidx.compose.material.icons.rounded.Notifications
import androidx.compose.material.icons.rounded.Refresh
import androidx.compose.material.icons.rounded.Remove
import androidx.compose.material.icons.rounded.Search
import androidx.compose.material.icons.rounded.SystemUpdate
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.FilterChip
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.SearchBarDefaults
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.mutableStateListOf
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.rotate
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.input.pointer.PointerEventPass
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import app.bonfire.data.HubState
import app.bonfire.data.Hubs
import app.bonfire.data.buildLine
import app.bonfire.data.isBehind
import app.bonfire.data.key
import app.bonfire.data.refusalText
import app.bonfire.data.shows
import app.bonfire.net.CloseCode
import app.bonfire.net.HubError
import app.bonfire.net.LinkStatus
import app.bonfire.ui.theme.Motion
import app.bonfire.ui.theme.Radius
import app.bonfire.ui.theme.Space
import app.bonfire.ui.theme.StatePalette
import app.bonfire.ui.theme.palette
import app.bonfire.ui.theme.text
import app.bonfire.update.UpdateState
import app.bonfire.update.Updater
import bonfire.v1.EnvStatus
import bonfire.v1.HostStatus
import bonfire.v1.Machine
import bonfire.v1.Refusal
import bonfire.v1.Resolution
import bonfire.v1.SessionState
import bonfire.v1.SessionSummary
import bonfire.v1.ToolKind
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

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
        // Answered by keys on the computer's screen (docs/protocol.md §7.4).
        "refused" -> when (val r = e.detail?.refusal) {
            null -> e.message ?: e.code
            else -> when (r.refusal) {
                Refusal.REFUSAL_NOT_CONFIRMED -> "电脑上的表单和卡片对不上，没交上去。可以再答一次，或者去电脑上答"
                Refusal.REFUSAL_INPUT_DRAFT -> "电脑上有人正在表单里打字"
                else -> refusalText(r)
            }
        }
        "expired" -> "已经过期了"
        "disconnected" -> "没连上 hub"
        else -> e.message ?: e.code
    }
} catch (e: Exception) {
    e.message ?: "出错了"
}

/** Opens a session: hub id, "machine/env/session". */
typealias OpenSession = (String, String) -> Unit

/** Row geometry: the text column starts after the dot. */
private val RowPadH = 16.dp
private val DotColumn = 10.dp
private val TextStart = RowPadH + DotColumn + 12.dp

/**
 * The home page: what needs you across all hubs, then every session by
 * machine, in state order. [selected] ("hubId|key") marks the session open
 * beside the list.
 */
@Composable
fun HomeScreen(
    hubs: Hubs, updater: Updater, live: List<HubState>, onOpen: OpenSession, onAddHub: () -> Unit, onNewSession: ((NewSessionSeed) -> Unit)?,
    selected: String? = null, showFilter: SessionFilter? = null, onFilterShown: () -> Unit = {},
) {
    val listState = rememberLazyListState()
    // Hands on the list: what it showed when a finger came on it holds while the finger is there, while the
    // list still scrolls and for 1.5 seconds after; then what came meanwhile, in one go (docs/ui-research.md R8).
    var touching by remember { mutableStateOf(false) }
    val latest by rememberUpdatedState(live)
    var held by remember { mutableStateOf<List<HubState>?>(null) }
    val busy = touching || listState.isScrollInProgress
    LaunchedEffect(busy) {
        if (busy) {
            if (held == null) held = latest
        } else if (held != null) {
            delay(1_500)
            held = null
        }
    }
    val states = held ?: live
    var now by remember { mutableLongStateOf(System.currentTimeMillis()) }
    LaunchedEffect(Unit) {
        while (true) {
            delay(15_000)
            now = System.currentTimeMillis()
        }
    }
    var notifySettings by remember { mutableStateOf(false) }
    if (notifySettings) NotifySettingsDialog(hubs) { notifySettings = false }
    var updates by remember { mutableStateOf(false) }
    if (updates) UpdateDialog(updater) { updates = false }
    // Machines whose ended sessions are unfolded.
    val showEnded = remember { mutableStateMapOf<String, Boolean>() }
    var filter by rememberSaveable { mutableStateOf(SessionFilter.ALL) }
    var query by rememberSaveable { mutableStateOf("") }
    // Sessions under their herdr workspace (docs/features.md §2.2, docs/ui-polish.md U9), and the folded ones.
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val prefs = remember { context.getSharedPreferences("home", Context.MODE_PRIVATE) }
    var byWorkspace by remember { mutableStateOf(prefs.getBoolean("byWorkspace", false)) }
    val folded = remember { mutableStateListOf(*prefs.getStringSet("foldedWorkspaces", emptySet()).orEmpty().toTypedArray()) }
    fun fold(key: String) {
        if (key in folded) folded.remove(key) else folded.add(key)
        prefs.edit().putStringSet("foldedWorkspaces", folded.toSet()).apply()
    }
    val p = palette
    val allSessions = states.flatMap { it.fleet.sortedSessions() }
    val counts = SessionFilter.entries.associateWith { f ->
        states.sumOf { h -> h.fleet.sessions.values.count { f.matches(it, h.stale(now)) && states.shows(h, it.ref?.machine_id, now) } }
    }

    // Cards of hubs in reach: the others' cannot be answered.
    val cards = states.filter { !it.stale(now) }.flatMap { h ->
        h.fleet.pending.filter { states.shows(h, it.session?.machine_id, now) }.map { h to it }
    }
    // Asked for from outside the app (the widget, the tile): that filter, from the top.
    LaunchedEffect(showFilter) {
        if (showFilter == null) return@LaunchedEffect
        filter = showFilter
        query = ""
        listState.scrollToItem(0)
        onFilterShown()
    }
    // A new card goes on top; the list would otherwise stay anchored on
    // what was first on screen and hide it.
    var seenCards by remember { mutableStateOf(cards.size) }
    LaunchedEffect(cards.size) {
        if (cards.size > seenCards && listState.firstVisibleItemIndex <= 3) listState.animateScrollToItem(0)
        seenCards = cards.size
    }

    Box(Modifier.fillMaxSize().background(p.page), contentAlignment = Alignment.TopCenter) {
        LazyColumn(
            Modifier.widthIn(max = 720.dp).fillMaxSize().pointerInput(Unit) {
                // Watches fingers without taking them: rows and the list still get theirs.
                awaitEachGesture {
                    awaitFirstDown(requireUnconsumed = false, pass = PointerEventPass.Initial)
                    touching = true
                    do {
                        val e = awaitPointerEvent(PointerEventPass.Initial)
                    } while (e.changes.any { it.pressed })
                    touching = false
                }
            },
            state = listState,
            contentPadding = PaddingValues(start = Space.xl, end = Space.xl, bottom = Space.xxxl),
        ) {
            item(key = "header") {
                HomeHeader(states, now, hubs, updater, onAddHub, onNewSession?.let { { it(NewSessionSeed()) } }, onNotifySettings = { notifySettings = true },
                    onUpdates = { updates = true }, byWorkspace = byWorkspace) {
                    byWorkspace = !byWorkspace
                    prefs.edit().putBoolean("byWorkspace", byWorkspace).apply()
                }
            }
            item(key = "update") { UpdateHint(updater, onOpen = { updates = true }, Modifier.animateItem()) }
            for (h in states) {
                hubBanner(h, now)?.let { msg ->
                    item(key = "banner-${h.account.hubId}") { Banner(msg, Modifier.animateItem()) }
                }
            }
            if (allSessions.isNotEmpty()) {
                item(key = "search") { SearchField(query, Modifier.animateItem()) { query = it } }
                item(key = "filters") { Filters(filter, counts, Modifier.animateItem()) { filter = it } }
            }
            // What a search can do besides finding sessions (docs/ui-polish.md U10).
            val actions = searchActions(query, states, onNewSession, onNotifySettings = { notifySettings = true }, onUpdates = { updates = true },
                byWorkspace = byWorkspace, onByWorkspace = {
                    byWorkspace = !byWorkspace
                    prefs.edit().putBoolean("byWorkspace", byWorkspace).apply()
                }, onAddHub = onAddHub)
            if (actions.isNotEmpty()) {
                item(key = "actions") {
                    Column(Modifier.animateItem().fillMaxWidth().padding(bottom = Space.m)) {
                        actions.forEachIndexed { i, a ->
                            Column(Modifier.fillMaxWidth().cardSlice(i == 0, i == actions.lastIndex, p.card).clickable(onClick = a.run)) {
                                if (i > 0) Hairline(start = TextStart)
                                Row(Modifier.padding(horizontal = RowPadH).height(48.dp), verticalAlignment = Alignment.CenterVertically) {
                                    Icon(a.icon, null, tint = p.textSecondary, modifier = Modifier.size(20.dp))
                                    Spacer(Modifier.width(12.dp))
                                    Text(a.title, style = MaterialTheme.typography.bodyLarge)
                                }
                            }
                        }
                    }
                }
            }
            val searching = query.isNotBlank()
            if (searching && actions.isEmpty() && states.none { h -> h.fleet.sessions.values.any { matchesQuery(it, query, h.fleet.machines[it.ref?.machine_id]?.name.orEmpty()) } }) {
                item(key = "no-results") {
                    Text("没有「${query.trim()}」的结果", style = MaterialTheme.typography.bodyMedium, color = p.textSecondary,
                        modifier = Modifier.animateItem().padding(vertical = Space.xxl).fillMaxWidth(), textAlign = TextAlign.Center)
                }
            }
            if (!searching && cards.isNotEmpty() && (filter == SessionFilter.ALL || filter == SessionFilter.NEEDS_YOU)) {
                item(key = "needs-you") {
                    SectionHeader("需要你处理", Modifier.animateItem()) { CountBadge(cards.size, StatePalette.needsYou.dot) }
                }
                items(cards, key = { (h, ix) -> "ix-${h.account.hubId}-${ix.id}" }) { (h, ix) ->
                    val s = h.fleet.session(ix.session.key())
                    NeedsYouCard(
                        ix = ix,
                        agent = s?.agent.orEmpty(),
                        sessionTitle = s?.displayTitle() ?: ix.session?.session_id.orEmpty(),
                        place = h.fleet.machines[ix.session?.machine_id]?.name.orEmpty(),
                        onAnswer = { r -> answerCard(hubs, h.account.hubId, ix.id, r) },
                        onOpen = { onOpen(h.account.hubId, ix.session.key()) },
                        modifier = Modifier.animateItem(fadeInSpec = Motion.smooth(), placementSpec = Motion.smooth(), fadeOutSpec = Motion.snappy())
                            .padding(bottom = Space.m + Space.xxs),
                    )
                }
            }
            for (h in states) {
                val stale = h.stale(now)
                val byMachine = h.fleet.sortedSessions().groupBy { it.ref?.machine_id.orEmpty() }
                // Without those shown from another hub (a chained hub's, docs/architecture.md §11.2).
                val machines = h.fleet.machines.values.filter { states.shows(h, it.machine_id, now) }
                    .sortedWith(compareBy({ !it.online }, { it.name }))
                for (m in machines) {
                    val sessions = byMachine[m.machine_id].orEmpty().filter { filter.matches(it, stale) && matchesQuery(it, query, m.name) }
                    // Filtered or searched, only machines with such sessions show, all of them unfolded.
                    val narrowed = filter != SessionFilter.ALL || searching
                    if (narrowed && sessions.isEmpty()) continue
                    // Ended sessions pile up; they wait folded at the bottom.
                    val (ended, running) = sessions.partition { it.host_status == HostStatus.HOST_STATUS_NOT_RUNNING }
                    val fold = "${h.account.hubId}-${m.machine_id}"
                    val unfolded = showEnded[fold] == true || narrowed
                    item(key = "m-$fold") {
                        val envs = h.fleet.envs.values.filter { it.machine_id == m.machine_id }.map { it.env_id to it.status }
                        val canUpdate = h.account.role == "owner" && !stale && m.online && m.updates_itself && m.latest_build > m.daemon_build
                        MachineHeader(
                            m, envs, running, hub = h.takeIf { states.size > 1 || stale || m.hub_id.isNotEmpty() }, now = now,
                            modifier = Modifier.animateItem(),
                            onReconnect = { hubs.reconnect(h.account.hubId) },
                            onUpdate = if (canUpdate) {
                                { scope.launch { Toast.makeText(context, hubs.updateMachine(h.account.hubId, m.machine_id), Toast.LENGTH_LONG).show() } }
                            } else null,
                        )
                    }
                    if (sessions.isEmpty()) {
                        item(key = "m-empty-$fold") {
                            Text(
                                "没有会话", style = MaterialTheme.typography.bodySmall, color = p.textTertiary,
                                modifier = Modifier.animateItem().fillMaxWidth().cardSlice(true, true, p.card).padding(RowPadH, 14.dp),
                            )
                        }
                    }
                    // The machine's card, row by row: workspace folds and their sessions, or just sessions; then the ended ones.
                    val card = mutableListOf<CardRow>()
                    if (byWorkspace) {
                        for ((ws, list) in running.groupBy { it.workspace_name }) {
                            val key = "${h.account.hubId}|${m.machine_id}|$ws"
                            val open = key !in folded
                            card += CardRow.Workspace(key, ws, list, open)
                            if (open) list.forEach { card += CardRow.Session(it, inWorkspace = true) }
                        }
                    } else {
                        running.forEach { card += CardRow.Session(it) }
                    }
                    if (ended.isNotEmpty() && !narrowed) card += CardRow.Ended
                    if (unfolded) ended.forEach { card.add(card.size - (if (!narrowed) 1 else 0), CardRow.Session(it)) }
                    items(card, key = { r ->
                        when (r) {
                            is CardRow.Session -> "s-${h.account.hubId}-${r.s.ref.key()}"
                            is CardRow.Workspace -> "w-${r.key}"
                            CardRow.Ended -> "ended-$fold"
                        }
                    }) { r ->
                        val i = card.indexOf(r)
                        val first = i == 0
                        val last = i == card.lastIndex
                        when (r) {
                            is CardRow.Session -> SessionRow(
                                r.s, now, first = first, last = last, selected = selected == "${h.account.hubId}|${r.s.ref.key()}",
                                showWorkspace = !r.inWorkspace, stale = stale,
                                modifier = Modifier.animateItem(fadeInSpec = Motion.smooth(), placementSpec = Motion.smooth(), fadeOutSpec = Motion.snappy()),
                            ) { onOpen(h.account.hubId, r.s.ref.key()) }
                            is CardRow.Workspace -> WorkspaceRow(r.name, r.sessions, r.open, first, last, stale, Modifier.animateItem()) { fold(r.key) }
                            CardRow.Ended -> EndedRow(ended.size, unfolded, first = first, modifier = Modifier.animateItem()) { showEnded[fold] = !unfolded }
                        }
                    }
                }
            }
            if (states.all { it.fleet.machines.isEmpty() }) {
                item(key = "empty") {
                    Text(
                        "还没有机器。在电脑上运行 bonfire kindle 把它加进来。", style = MaterialTheme.typography.bodyMedium, color = p.textSecondary,
                        modifier = Modifier.padding(vertical = Space.xxl),
                    )
                }
            }
            item(key = "end") { Spacer(Modifier.navigationBarsPadding()) }
        }
    }
}

/** All, needs you, working, done and unseen, with how many (docs/ui-polish.md U8); an empty kind can't be picked. */
@Composable
private fun Filters(filter: SessionFilter, counts: Map<SessionFilter, Int>, modifier: Modifier = Modifier, onPick: (SessionFilter) -> Unit) {
    // Back to all once the kind picked runs out.
    LaunchedEffect(filter, counts[filter]) { if (filter != SessionFilter.ALL && counts[filter] == 0) onPick(SessionFilter.ALL) }
    Row(
        modifier.fillMaxWidth().horizontalScroll(rememberScrollState()).padding(bottom = Space.s),
        horizontalArrangement = Arrangement.spacedBy(Space.s),
    ) {
        for (f in SessionFilter.entries) {
            val n = counts[f] ?: 0
            FilterChip(
                selected = f == filter, onClick = { onPick(f) },
                enabled = f == SessionFilter.ALL || n > 0 || f == filter,
                label = { Text(if (f == SessionFilter.ALL || n == 0) f.label else "${f.label} $n") },
            )
        }
    }
}

/** The title, how many computers answer, and the page's actions. */
@Composable
private fun HomeHeader(
    states: List<HubState>, now: Long, hubs: Hubs, updater: Updater, onAddHub: () -> Unit, onNewSession: (() -> Unit)?,
    onNotifySettings: () -> Unit, onUpdates: () -> Unit, byWorkspace: Boolean = false, onByWorkspace: () -> Unit = {},
) {
    val p = palette
    var menu by remember { mutableStateOf(false) }
    val machines = states.flatMap { h -> h.fleet.machines.values.filter { states.shows(h, it.machine_id, now) }.map { h to it } }
    // A hub out of reach: whether its machines are on is not known.
    val online = machines.count { (h, m) -> !h.stale(now) && m.online }
    val connected = states.any { it.status is LinkStatus.Online }
    Row(
        Modifier.fillMaxWidth().statusBarsPadding().padding(top = Space.l, bottom = Space.xs),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Column(Modifier.weight(1f).padding(start = Space.xs)) {
            Text("Bonfire", style = MaterialTheme.typography.displaySmall)
            Text(
                when {
                    !connected && states.isNotEmpty() -> if (states.all { it.stale(now) }) "连不上 hub" else "正在连接…"
                    machines.isEmpty() -> "还没有电脑"
                    else -> "$online/${machines.size} 台电脑在线"
                },
                style = MaterialTheme.typography.bodySmall, color = p.textSecondary,
            )
        }
        if (onNewSession != null) RoundIcon(Icons.Rounded.Add, "新建会话", onNewSession)
        Spacer(Modifier.width(Space.m))
        Box {
            RoundIcon(Icons.Rounded.MoreHoriz, "菜单", { menu = true })
            DropdownMenu(expanded = menu, onDismissRequest = { menu = false }) {
                val update by updater.state.collectAsStateWithLifecycle()
                DropdownMenuItem(
                    text = { Text(if (update is UpdateState.Current) "检查更新" else "有新版本") },
                    leadingIcon = { Icon(Icons.Rounded.SystemUpdate, null) },
                    onClick = { menu = false; onUpdates() },
                )
                DropdownMenuItem(text = { Text("通知") }, leadingIcon = { Icon(Icons.Rounded.Notifications, null) },
                    onClick = { menu = false; onNotifySettings() })
                DropdownMenuItem(
                    text = { Text("按工作区分组") }, leadingIcon = { Icon(Icons.Rounded.Folder, null) },
                    trailingIcon = { if (byWorkspace) Icon(Icons.Rounded.Check, "已打开") },
                    onClick = { menu = false; onByWorkspace() },
                )
                DropdownMenuItem(text = { Text("添加 hub") }, leadingIcon = { Icon(Icons.Rounded.Add, null) },
                    onClick = { menu = false; onAddHub() })
                for (h in states) {
                    DropdownMenuItem(
                        text = { Text("移除 ${h.account.hubName.ifBlank { h.account.hubId }}") },
                        leadingIcon = { Icon(Icons.Rounded.Remove, null) },
                        onClick = { menu = false; hubs.remove(h.account.hubId) },
                    )
                }
            }
        }
    }
}

/** What needs doing about a hub. One out of reach says so by the dot on its tag (F16). */
private fun hubBanner(h: HubState, now: Long): String? {
    val name = h.account.hubName.ifBlank { h.account.hubId }
    return when (val st = h.status) {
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
private fun Banner(text: String, modifier: Modifier = Modifier) {
    val tone = StatePalette.working
    Text(
        text, style = MaterialTheme.typography.bodySmall, color = tone.text(),
        modifier = modifier.padding(top = Space.m).fillMaxWidth().clip(RoundedCornerShape(12.dp))
            .background(tone.dot.copy(alpha = 0.14f)).padding(horizontal = Space.l, vertical = Space.m + Space.xxs),
    )
}

/** A machine above its card: name, how it is, and what its sessions are doing. */
@Composable
private fun MachineHeader(
    m: Machine, envs: List<Pair<String, EnvStatus>>, running: List<SessionSummary>, hub: HubState?, now: Long, modifier: Modifier = Modifier,
    onReconnect: () -> Unit = {}, onUpdate: (() -> Unit)? = null,
) {
    val p = palette
    // Out of reach, the machine's own state is not known (F16).
    val stale = hub?.stale(now) == true
    val on = m.online && !stale
    // Long press: its bonfire, and updating it now.
    var menu by remember { mutableStateOf(false) }
    Row(
        modifier.fillMaxWidth().pointerInput(Unit) { detectTapGestures(onLongPress = { menu = true }) }
            .padding(start = Space.xs, end = Space.xs, top = Space.xxl, bottom = Space.m),
        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Space.m),
    ) {
        DropdownMenu(menu, onDismissRequest = { menu = false }) {
            DropdownMenuItem(text = { Text(m.buildLine) }, onClick = {}, enabled = false)
            if (onUpdate != null) {
                DropdownMenuItem(
                    text = { Text("更新到 build ${m.latest_build}") },
                    leadingIcon = { Icon(Icons.Rounded.SystemUpdate, null) },
                    onClick = { menu = false; onUpdate() },
                )
            }
        }
        Icon(Icons.Rounded.Computer, null, tint = if (on) p.text else p.textTertiary, modifier = Modifier.size(18.dp))
        Text(m.name, style = MaterialTheme.typography.titleSmall, color = if (on) p.text else p.textSecondary, maxLines = 1)
        // A chained hub's machine wears that hub's name, reached through this one (docs/architecture.md §11.2).
        if (hub != null) HubTag(hub, now, onReconnect, chained = m.hub_name.ifBlank { m.hub_id }.takeIf { m.hub_id.isNotEmpty() })
        if (stale) {
        } else if (!m.online) {
            Tag("离线")
        } else {
            for ((id, st) in envs) {
                val label = if (id == "native") "herdr" else "WSL " + id.removePrefix("wsl:")
                when (st) {
                    EnvStatus.ENV_STATUS_HOST_DOWN -> Tag("$label 没在运行")
                    EnvStatus.ENV_STATUS_SLEEPING -> Tag("$label 休眠")
                    EnvStatus.ENV_STATUS_ERROR -> Tag("$label 出错", color = StatePalette.needsYou.text())
                    else -> if (id != "native") Tag(label)
                }
            }
        }
        if (m.isBehind() && !stale) Tag("旧版", color = StatePalette.working.text())
        // The accounts' limits, the fullest of each agent's.
        usageGlance(m.usage).takeIf { it.isNotEmpty() }?.let {
            // The first to give way.
            Text(it, style = MaterialTheme.typography.labelSmall, color = p.textSecondary, maxLines = 1, overflow = TextOverflow.Ellipsis,
                modifier = Modifier.weight(1f, fill = false))
        }
        Spacer(Modifier.weight(1f))
        // How many need you, work, wait unread: a dot and a number each.
        for (st in listOf(SessionState.SESSION_STATE_NEEDS_YOU, SessionState.SESSION_STATE_WORKING, SessionState.SESSION_STATE_UNREAD)) {
            val n = if (stale) 0 else running.count { it.state == st }
            if (n > 0) {
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Space.xs)) {
                    Box(Modifier.size(7.dp).clip(CircleShape).background(StatePalette.of(st).dot))
                    Text("$n", style = MaterialTheme.typography.labelSmall, color = p.textSecondary)
                }
            }
        }
    }
}

/**
 * A hub's name with a dot for its connection: green connected, amber connecting, grey out of reach,
 * red turned away. A tap says what it means (docs/ui-polish.md §4, F16). For a machine of a hub
 * that h chains, that hub's name (chained), with a link mark; the dot is still h's connection.
 */
@Composable
private fun HubTag(h: HubState, now: Long, onReconnect: () -> Unit, chained: String? = null) {
    val p = palette
    var menu by remember { mutableStateOf(false) }
    val via = h.account.hubName.ifBlank { h.account.hubId }
    val name = chained ?: via
    val (dot, line) = when (val st = h.status) {
        is LinkStatus.Online -> StatePalette.unread.dot to "已连接"
        is LinkStatus.Rejected -> StatePalette.needsYou.dot to "被 hub 拒绝了"
        is LinkStatus.Offline -> if (h.stale(now)) {
            StatePalette.offline.dot to (if (h.heardAt > 0) "连不上，显示的是 ${cacheTime(h.heardAt, now)} 的缓存" else "连不上")
        } else {
            StatePalette.working.dot to "正在连接"
        }
        else -> StatePalette.working.dot to "正在连接"
    }
    Box {
        Row(
            Modifier.clip(RoundedCornerShape(Radius.badge)).background(p.chip).clickable { menu = true }
                .padding(horizontal = 6.dp, vertical = 1.dp),
            verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(4.dp),
        ) {
            Box(Modifier.size(6.dp).clip(CircleShape).background(dot))
            if (chained != null) Icon(Icons.Rounded.Link, null, tint = p.textSecondary, modifier = Modifier.size(12.dp))
            Text(name, style = MaterialTheme.typography.labelSmall, color = p.textSecondary, maxLines = 1)
        }
        DropdownMenu(menu, onDismissRequest = { menu = false }) {
            if (chained != null) DropdownMenuItem(text = { Text("经 $via 传火") }, onClick = {}, enabled = false)
            DropdownMenuItem(text = { Text(line) }, onClick = {}, enabled = false)
            if (h.status !is LinkStatus.Online) {
                DropdownMenuItem(
                    text = { Text("重新连接") }, leadingIcon = { Icon(Icons.Rounded.Refresh, null) },
                    onClick = { menu = false; onReconnect() },
                )
            }
        }
    }
}

/** When a cache is from: the time today, else the date too. */
private fun cacheTime(ms: Long, now: Long): String {
    val day = java.text.SimpleDateFormat("yyyyMMdd", java.util.Locale.getDefault())
    val pattern = if (day.format(java.util.Date(ms)) == day.format(java.util.Date(now))) "HH:mm" else "M月d日 HH:mm"
    return java.text.SimpleDateFormat(pattern, java.util.Locale.getDefault()).format(java.util.Date(ms))
}

/**
 * A session in its machine's card: the dot, the title, where it runs and
 * its last words. Only "needs you" is spelled out; the dot says the rest,
 * and unread makes the title bold.
 */
@Composable
fun SessionRow(
    s: SessionSummary, now: Long, first: Boolean, last: Boolean, selected: Boolean = false,
    showWorkspace: Boolean = true, stale: Boolean = false, modifier: Modifier = Modifier, onClick: () -> Unit,
) {
    val p = palette
    // Its hub is out of reach: what it does now is not known (F16).
    val state = if (stale) SessionState.SESSION_STATE_UNKNOWN else s.state
    Column(modifier.fillMaxWidth().cardSlice(first, last, if (selected) p.pressed else p.card).clickable(onClick = onClick)) {
        if (!first) Hairline(start = TextStart)
        Row(Modifier.padding(start = RowPadH, end = RowPadH, top = 12.dp, bottom = 12.dp), verticalAlignment = Alignment.Top) {
            Box(Modifier.padding(top = 6.dp).size(DotColumn), contentAlignment = Alignment.Center) { StateDot(state, 9.dp) }
            Spacer(Modifier.width(12.dp))
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                Row(verticalAlignment = Alignment.CenterVertically) {
                    val loud = state == SessionState.SESSION_STATE_UNREAD || state == SessionState.SESSION_STATE_NEEDS_YOU
                    Text(
                        s.displayTitle(), style = MaterialTheme.typography.titleSmall,
                        fontWeight = if (loud) FontWeight.Bold else FontWeight.Medium,
                        color = if (state == SessionState.SESSION_STATE_OFFLINE || stale) p.textSecondary else p.text,
                        maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f),
                    )
                    Spacer(Modifier.width(Space.m))
                    Text(ago(s.updated_at_ms, now), style = MaterialTheme.typography.labelSmall, color = p.textTertiary)
                }
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Space.s)) {
                    if (state == SessionState.SESSION_STATE_NEEDS_YOU) {
                        Text(
                            "需要你" + if (s.pending_interactions > 1) " ${s.pending_interactions}" else "",
                            style = MaterialTheme.typography.labelMedium, color = StatePalette.needsYou.text(),
                        )
                    }
                    // Being written on some device (docs/architecture.md §8.6).
                    if (!s.draft?.text.isNullOrEmpty()) {
                        Text("草稿", style = MaterialTheme.typography.labelSmall, color = p.ink, fontWeight = FontWeight.SemiBold)
                    }
                    Text(
                        listOf(agentLabel(s.agent), if (showWorkspace) s.workspace_name else "").filter { it.isNotBlank() }.joinToString(" · "),
                        style = MaterialTheme.typography.labelSmall, color = p.textSecondary, maxLines = 1,
                    )
                }
                if (state == SessionState.SESSION_STATE_WORKING && s.activity_since_ms > 0) {
                    // What it does now, in place of what it said last (docs/ui-polish.md U1).
                    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Space.xs)) {
                        Icon(
                            if (s.activity_kind == ToolKind.TOOL_KIND_UNSPECIFIED) Icons.Rounded.Lightbulb else toolIcon(s.activity_kind), null,
                            tint = p.textTertiary, modifier = Modifier.size(13.dp),
                        )
                        Text(activityLabel(s.activity_kind, s.activity), style = MaterialTheme.typography.bodySmall, color = p.textSecondary,
                            maxLines = 1, overflow = TextOverflow.Ellipsis)
                    }
                } else if (s.last_text.isNotBlank()) {
                    Text(preview(s.last_text), style = MaterialTheme.typography.bodySmall, color = p.textSecondary, maxLines = 2, overflow = TextOverflow.Ellipsis)
                }
            }
        }
    }
}

/** A session a search finds: by its words, or its machine's name. */
private fun matchesQuery(s: SessionSummary, query: String, machine: String): Boolean {
    val q = query.trim()
    return q.isEmpty() || listOf(s.displayTitle(), s.workspace_name, s.cwd, s.last_text, machine).any { it.contains(q, ignoreCase = true) }
}

private class SearchAction(val title: String, val icon: ImageVector, val words: List<String>, val run: () -> Unit)

/** The actions a search finds (docs/ui-polish.md U10). */
private fun searchActions(
    query: String, states: List<HubState>, onNewSession: ((NewSessionSeed) -> Unit)?, onNotifySettings: () -> Unit, onUpdates: () -> Unit,
    byWorkspace: Boolean, onByWorkspace: () -> Unit, onAddHub: () -> Unit,
): List<SearchAction> {
    val q = query.trim().lowercase()
    if (q.isEmpty()) return emptyList()
    val all = mutableListOf<SearchAction>()
    if (onNewSession != null) {
        all += SearchAction("新建会话", Icons.Rounded.Add, listOf("新建", "会话", "new", "start")) { onNewSession(NewSessionSeed()) }
        val now = System.currentTimeMillis()
        for (h in states) {
            if (h.account.role != "owner") continue
            for (e in h.fleet.envs.values) {
                if (e.status != EnvStatus.ENV_STATUS_ONLINE || !states.shows(h, e.machine_id, now)) continue
                val m = h.fleet.machines[e.machine_id]?.name ?: e.machine_id
                val place = if (e.env_id == "native") m else "$m · ${e.env_id}"
                all += SearchAction("在 $place 上新建会话", Icons.Rounded.Computer, listOf(m.lowercase(), e.env_id.lowercase(), "新建")) {
                    onNewSession(NewSessionSeed(hubId = h.account.hubId, machineId = e.machine_id, envId = e.env_id))
                }
            }
        }
    }
    all += SearchAction("通知", Icons.Rounded.Notifications, listOf("通知", "推送", "notify"), onNotifySettings)
    all += SearchAction("检查更新", Icons.Rounded.SystemUpdate, listOf("更新", "版本", "update"), onUpdates)
    all += SearchAction(if (byWorkspace) "不按工作区分组" else "按工作区分组", Icons.Rounded.Folder, listOf("工作区", "分组", "workspace"), onByWorkspace)
    all += SearchAction("添加 hub", Icons.Rounded.Add, listOf("hub", "配对", "添加"), onAddHub)
    return all.filter { a -> q in a.title.lowercase() || a.words.any { q in it || (q.length > 1 && it in q) } }
}

/** The search field over the list. */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun SearchField(query: String, modifier: Modifier = Modifier, onQuery: (String) -> Unit) {
    val p = palette
    SearchBarDefaults.InputField(
        query = query, onQueryChange = onQuery, onSearch = {}, expanded = false, onExpandedChange = {},
        placeholder = { Text("搜索会话") },
        leadingIcon = { Icon(Icons.Rounded.Search, null) },
        trailingIcon = { if (query.isNotEmpty()) Icon(Icons.Rounded.Close, "清除", Modifier.clip(CircleShape).clickable { onQuery("") }) },
        colors = SearchBarDefaults.inputFieldColors(focusedContainerColor = p.card, unfocusedContainerColor = p.card),
        modifier = modifier.fillMaxWidth().padding(bottom = Space.s).clip(CircleShape),
    )
}

/** A row in a machine's card. */
private sealed interface CardRow {
    data class Session(val s: SessionSummary, val inWorkspace: Boolean = false) : CardRow
    data class Workspace(val key: String, val name: String, val sessions: List<SessionSummary>, val open: Boolean) : CardRow
    data object Ended : CardRow
}

/** A workspace's fold in a machine's card: its name, its sessions' dots, how many. */
@Composable
private fun WorkspaceRow(
    name: String, sessions: List<SessionSummary>, open: Boolean, first: Boolean, last: Boolean, stale: Boolean,
    modifier: Modifier = Modifier, onToggle: () -> Unit,
) {
    val p = palette
    val turn by animateFloatAsState(if (open) 90f else 0f, Motion.snappy(), label = "chevron")
    Column(modifier.fillMaxWidth().cardSlice(first, last, p.card).clickable(onClick = onToggle)) {
        if (!first) Hairline(start = TextStart)
        Row(Modifier.padding(start = RowPadH - 4.dp, end = RowPadH).height(44.dp), verticalAlignment = Alignment.CenterVertically) {
            Icon(Icons.AutoMirrored.Rounded.KeyboardArrowRight, null, tint = p.textTertiary, modifier = Modifier.size(18.dp).rotate(turn))
            Spacer(Modifier.width(8.dp))
            Icon(Icons.Rounded.Folder, null, tint = p.textSecondary, modifier = Modifier.size(16.dp))
            Spacer(Modifier.width(6.dp))
            Row(Modifier.weight(1f), verticalAlignment = Alignment.CenterVertically) {
                Text(name.ifBlank { "其它" }, style = MaterialTheme.typography.titleSmall, maxLines = 1, overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.weight(1f, fill = false))
                Spacer(Modifier.width(Space.s))
                Row(horizontalArrangement = Arrangement.spacedBy(3.dp)) { for (s in sessions.take(5)) StateDot(if (stale) SessionState.SESSION_STATE_UNKNOWN else s.state, 6.dp) }
            }
            Text("${sessions.size}", style = MaterialTheme.typography.labelSmall, color = p.textTertiary)
        }
    }
}

/** The fold at the bottom of a card for sessions that no longer run. */
@Composable
private fun EndedRow(count: Int, open: Boolean, first: Boolean, modifier: Modifier = Modifier, onToggle: () -> Unit) {
    val p = palette
    val turn by animateFloatAsState(if (open) 90f else 0f, Motion.snappy(), label = "chevron")
    Column(modifier.fillMaxWidth().cardSlice(first, true, p.card).clickable(onClick = onToggle)) {
        if (!first) Hairline(start = TextStart)
        Row(Modifier.padding(start = RowPadH - 4.dp, end = RowPadH).height(44.dp), verticalAlignment = Alignment.CenterVertically) {
            Icon(Icons.AutoMirrored.Rounded.KeyboardArrowRight, null, tint = p.textTertiary, modifier = Modifier.size(18.dp).rotate(turn))
            Spacer(Modifier.width(8.dp))
            Text(if (open) "收起未运行的会话" else "还有 $count 个未运行", style = MaterialTheme.typography.bodySmall, color = p.textSecondary)
        }
    }
}
