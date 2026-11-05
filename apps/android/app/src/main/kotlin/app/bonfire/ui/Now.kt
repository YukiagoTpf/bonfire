package app.bonfire.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.grid.GridCells
import androidx.compose.foundation.lazy.grid.GridItemSpan
import androidx.compose.foundation.lazy.grid.LazyGridItemScope
import androidx.compose.foundation.lazy.grid.LazyGridScope
import androidx.compose.foundation.lazy.grid.LazyVerticalGrid
import androidx.compose.foundation.lazy.grid.items
import androidx.compose.foundation.lazy.grid.rememberLazyGridState
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.rounded.Check
import androidx.compose.material.icons.rounded.Computer
import androidx.compose.material.icons.rounded.Folder
import androidx.compose.material.icons.rounded.GridView
import androidx.compose.material.icons.rounded.LocalFireDepartment
import androidx.compose.material.icons.rounded.PushPin
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.SegmentedButton
import androidx.compose.material3.SegmentedButtonDefaults
import androidx.compose.material3.SingleChoiceSegmentedButtonRow
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import app.bonfire.data.Board
import app.bonfire.data.Grouping
import app.bonfire.data.HubState
import app.bonfire.data.Hubs
import app.bonfire.data.Now
import app.bonfire.data.Placed
import app.bonfire.data.TileGroup
import app.bonfire.data.Wall
import app.bonfire.data.key
import app.bonfire.data.placed
import app.bonfire.data.shows
import app.bonfire.net.LinkStatus
import app.bonfire.ui.theme.Motion
import app.bonfire.ui.theme.Space
import app.bonfire.ui.theme.StatePalette
import app.bonfire.ui.theme.palette
import app.bonfire.update.Updater
import bonfire.v1.Interaction
import kotlinx.coroutines.launch

/** The cards of the hubs in reach, the oldest first: the others' cannot be answered (F16). */
fun pendingCards(states: List<HubState>, now: Long): List<Pair<HubState, Interaction>> =
    states.filter { !it.stale(now) }.flatMap { h ->
        h.fleet.pending.filter { states.shows(h, it.session?.machine_id, now) }.map { h to it }
    }.sortedBy { it.second.created_at_ms }

/** How many sessions need you, as the tab's badge and the tile count them. */
fun needsYouCount(states: List<HubState>, now: Long): Int = Now.of(placed(states, now)).needsYou.size

/**
 * How many tiles side by side on a wall [width] wide (docs/layout.md §10.2): on a phone what the user
 * picked; unfolded one more (3–4 by default), each at least [MIN_TILE] wide. At accessibility text
 * sizes one fewer, so that tiles keep room for their words (docs/ui-guidelines.md 3.5).
 */
fun wallColumns(width: Dp, density: Density, large: Boolean = false): Int {
    val n = if (width < 600.dp) density.columns else minOf(density.columns + 1, maxOf(1, (width / MIN_TILE).toInt()))
    return if (large) maxOf(1, n - 1) else n
}

private val MIN_TILE = 150.dp

/**
 * The 现在 tab as mission control (docs/layout.md §10): only what is going
 * on, whatever the machine or hub, as a wall of live tiles or a board by
 * stage. What needs you on top of the wall with its quick answers, then the
 * pinned ones, then what works, finished unseen or waits by machine (or
 * project), and the ones seen lately as capsules. [toTop] changes when
 * something outside the app asks for it (the tile, the widget).
 */
@Composable
fun NowScreen(
    hubs: Hubs, updater: Updater, live: List<HubState>, prefs: NowPrefs, onOpen: OpenSession, selected: String?,
    onNewSession: (() -> Unit)?, onProjects: () -> Unit, onMachines: () -> Unit, onUpdates: () -> Unit,
    toTop: Int = 0,
) {
    val gridState = rememberLazyGridState()
    val steady = rememberSteady(live, gridState.isScrollInProgress)
    val states = steady.states
    val now = rememberNow()
    val p = palette
    val scope = rememberCoroutineScope()
    val all = placed(states, now)
    val view = Now.of(all)
    val cards = pendingCards(states, now)
    val carded = cards.map { (h, ix) -> "${h.account.hubId}|${ix.session.key()}" }.toSet()
    val wall = Wall.of(all, prefs.pins, prefs.grouping)
    val needsRows = wall.needsYou.filter { it.id !in carded }
    LaunchedEffect(toTop) { if (toTop > 0) gridState.scrollToItem(0) }
    // A new card goes on top; the wall would otherwise stay anchored on what was first on screen and hide it.
    var seenCards by remember { mutableStateOf(cards.size) }
    LaunchedEffect(cards.size) {
        if (cards.size > seenCards && gridState.firstVisibleItemIndex <= 3) gridState.animateScrollToItem(0)
        seenCards = cards.size
    }
    val connected = states.any { it.status is LinkStatus.Online }
    val connecting = !connected && states.none { it.stale(now) }
    val subtitle = if (connecting) "正在连接…" else stateCounts(view.needsYou.size, view.working.size, view.unread.size)
    // Hubs out of reach (not turned away: those have their banner) and how many machines are missing with them.
    val away = states.filter { it.stale(now) && it.status !is LinkStatus.Rejected }
    val awayMachines = away.sumOf { h -> h.fleet.machines.values.count { states.shows(h, it.machine_id, now) } }
    val noMachines = states.all { it.fleet.machines.isEmpty() }

    // What the tiles' menus and the board's drags do. Ending asks first (docs/ui-guidelines.md 6.1).
    val feedback = remember { Feedback() }
    var ending by remember { mutableStateOf<Placed?>(null) }
    fun canEnd(pl: Placed): Boolean {
        val h = states.firstOrNull { it.account.hubId == pl.hubId } ?: return false
        return !pl.ended && (h.account.role == "owner" || h.account.role == "limited") && h.fleet.caps(pl.s).end
    }
    val actions = TileActions(
        pinned = { prefs.pinned(it.id) },
        togglePin = { prefs.togglePin(it.id) },
        markSeen = { pl -> scope.launch { hubs.markSeen(pl.hubId, pl.key)?.let { feedback.failed("没标成看过：$it") } } },
        end = { pl -> if (canEnd(pl)) ({ ending = pl }) else null },
    )
    ending?.let { pl ->
        EndSessionDialog(
            onEnd = { close ->
                ending = null
                val n = feedback.working("正在结束「${pl.s.displayTitle()}」…")
                scope.launch {
                    val err = hubs.endSession(pl.hubId, pl.key, close)
                    if (err == null) feedback.clear(n) else feedback.failed("会话没结束：$err", retry = { ending = pl }, retryLabel = "再结束一次")
                }
            },
            onDismiss = { ending = null },
            title = pl.s.displayTitle(),
        )
    }

    val top: LazyGridScope.() -> Unit = {
        full("header") {
            TabHeader("现在", subtitle) { if (onNewSession != null) NewSessionButton(onNewSession) }
        }
        full("modes") { ModeBar(prefs, Modifier.animateItem()) }
        full("update") { UpdateHint(updater, onOpen = onUpdates, Modifier.animateItem()) }
        for (h in states) {
            hubBanner(h)?.let { msg -> full("banner-${h.account.hubId}") { Banner(msg, Modifier.animateItem()) } }
        }
        if (away.isNotEmpty()) {
            full("away") {
                val names = away.joinToString("、") { it.account.hubName.ifBlank { it.account.hubId } }
                val line = if (awayMachines > 0) "$names 连不上，那边 $awayMachines 台电脑的会话没算进来" else "$names 连不上"
                LinkLine(line, Modifier.animateItem(), onClick = onMachines)
            }
        }
        when {
            noMachines && !connecting -> full("empty") { NoMachines(Modifier.animateItem()) }
            !noMachines && cards.isEmpty() && wall.isEmpty -> full("quiet") { Quiet(onNewSession, onProjects, Modifier.animateItem()) }
        }
    }

    Box(Modifier.fillMaxSize().background(p.page), contentAlignment = Alignment.TopCenter) {
        BoxWithConstraints(Modifier.widthIn(max = 1400.dp).fillMaxSize().then(steady.watch)) {
            val cols = wallColumns(maxWidth - Space.xl * 2, prefs.density, largeText())
            val look = TileLook(prefs.density, prefs.grouping)
            if (prefs.mode == NowMode.BOARD) {
                Column(Modifier.fillMaxSize()) {
                    // The top as on the wall, then the board below it, which scrolls by itself.
                    LazyVerticalGrid(
                        GridCells.Fixed(1), contentPadding = PaddingValues(horizontal = Space.xl), userScrollEnabled = false,
                    ) { top() }
                    BoardView(
                        Board.of(all, now), now, selected, actions,
                        asks = { pl -> cards.firstOrNull { (h, ix) -> h.account.hubId == pl.hubId && ix.session.key() == pl.key }?.second?.let(::cardText) },
                        canEnd = ::canEnd, onOpen = onOpen, onEnd = { ending = it }, onWhy = feedback::info, modifier = Modifier.weight(1f).padding(top = Space.m),
                    )
                }
            } else {
                LazyVerticalGrid(
                    GridCells.Fixed(cols), Modifier.fillMaxSize(), state = gridState,
                    contentPadding = PaddingValues(start = Space.xl, end = Space.xl, bottom = Space.xxxl),
                    horizontalArrangement = Arrangement.spacedBy(Space.m), verticalArrangement = Arrangement.spacedBy(Space.m),
                ) {
                    top()
                    if (cards.isNotEmpty() || needsRows.isNotEmpty()) {
                        full("needs-you") {
                            SectionHeader("需要你", Modifier.animateItem()) { CountBadge(cards.size + needsRows.size, StatePalette.needsYou.dot) }
                        }
                        cards.forEachIndexed { i, (h, ix) ->
                            full("ix-${h.account.hubId}-${ix.id}") {
                                val s = h.fleet.session(ix.session.key())
                                NeedsYouCard(
                                    ix = ix, agent = s?.agent.orEmpty(),
                                    sessionTitle = s?.displayTitle() ?: ix.session?.session_id.orEmpty(),
                                    place = h.fleet.machines[ix.session?.machine_id]?.name.orEmpty(),
                                    onAnswer = { r -> answerCard(hubs, h.account.hubId, ix.id, r) },
                                    onOpen = { onOpen(h.account.hubId, ix.session.key()) },
                                    // The screen's one filled button (docs/ui-guidelines.md 1.6).
                                    emphasized = i == 0,
                                    modifier = Modifier.animateItem(fadeInSpec = Motion.smooth(), placementSpec = Motion.smooth(), fadeOutSpec = Motion.snappy()),
                                )
                            }
                        }
                        // Needing you with no card here (the host says blocked, the card is on its way): a whole row too.
                        for (pl in needsRows) {
                            full("n-${pl.id}") {
                                SessionTile(pl, now, look.copy(density = Density.ONE), actions, tileMod(), selected = selected == pl.id) { onOpen(pl.hubId, pl.key) }
                            }
                        }
                    }
                    if (wall.pinned.isNotEmpty()) {
                        full("pinned") { GroupHeader("置顶", Icons.Rounded.PushPin, Modifier.animateItem()) }
                        tiles("p", wall.pinned, now, look.copy(grouping = Grouping.NONE), actions, selected, onOpen)
                    }
                    for (g in wall.groups) {
                        if (prefs.grouping != Grouping.NONE) {
                            full("g-${g.key}") { GroupHeader(g.title, if (prefs.grouping == Grouping.MACHINE) Icons.Rounded.Computer else Icons.Rounded.Folder, Modifier.animateItem()) }
                        }
                        tiles("g-${g.key}", g.sessions, now, look, actions, selected, onOpen)
                    }
                    if (wall.recent.isNotEmpty()) {
                        full("recent") { SectionHeader("最近", Modifier.animateItem()) }
                        for (m in wall.recent) {
                            full("recent-${m.key}") { RecentRow(m.machine, m.sessions, onOpen, Modifier.animateItem()) }
                        }
                    }
                    val shown = (wall.needsYou + wall.pinned + wall.groups.flatMap { it.sessions } + wall.recent.flatMap { it.sessions }).map { it.id }.toSet()
                    if (all.any { it.id !in shown } && !(cards.isEmpty() && wall.isEmpty)) {
                        full("rest") {
                            LinkLine("其余的会话按项目放在「项目」里", Modifier.animateItem().padding(top = Space.m), onClick = onProjects)
                        }
                    }
                    full("end") { Spacer(Modifier.navigationBarsPadding()) }
                }
            }
        }
        FeedbackLine(feedback, Modifier.align(Alignment.BottomCenter).padding(horizontal = Space.xl, vertical = Space.l).navigationBarsPadding())
    }
}

/** An item across the whole wall. */
private fun LazyGridScope.full(key: String, content: @Composable LazyGridItemScope.() -> Unit) =
    item(key = key, span = { GridItemSpan(maxLineSpan) }, content = content)

@Composable
private fun LazyGridItemScope.tileMod() = Modifier.animateItem(fadeInSpec = Motion.smooth(), placementSpec = Motion.smooth(), fadeOutSpec = Motion.snappy())

/** Tiles, each its own item so it can move on its own. */
private fun LazyGridScope.tiles(
    section: String, list: List<Placed>, now: Long, look: TileLook, actions: TileActions, selected: String?, onOpen: OpenSession,
) {
    items(list, key = { "$section-${it.id}" }) { pl ->
        SessionTile(pl, now, look.copy(quiet = pl.waiting), actions, tileMod(), selected = selected == pl.id) { onOpen(pl.hubId, pl.key) }
    }
}

/** Wall or board, and how the wall shows (docs/layout.md §10.2); all kept on this device. */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun ModeBar(prefs: NowPrefs, modifier: Modifier = Modifier) {
    Row(modifier.fillMaxWidth().padding(top = Space.m, bottom = Space.xs), verticalAlignment = Alignment.CenterVertically) {
        SingleChoiceSegmentedButtonRow {
            // Words only: GridView already means 排列方式 (docs/ui-guidelines.md 1.9).
            listOf(NowMode.WALL to "墙", NowMode.BOARD to "看板").forEachIndexed { i, (m, name) ->
                SegmentedButton(
                    selected = prefs.mode == m, onClick = { prefs.pick(m) }, shape = SegmentedButtonDefaults.itemShape(i, 2),
                    // No check mark: the fill says which; at 200% the mark pushed 看板 onto two lines (3.5).
                    icon = {},
                ) { Text(name, maxLines = 1, softWrap = false) }
            }
        }
        Spacer(Modifier.weight(1f))
        // The board has no groups and no density: nothing to pick there.
        if (prefs.mode == NowMode.WALL) WallOptions(prefs)
    }
}

/** 分组 and 密度 in one menu: two small choices that a button each would crowd the bar with (docs/ui-guidelines.md 1.4). */
@Composable
private fun WallOptions(prefs: NowPrefs) {
    var open by remember { mutableStateOf(false) }
    val p = palette
    Box {
        RoundIcon(Icons.Rounded.GridView, "排列方式", { open = true }, container = p.page)
        DropdownMenu(open, onDismissRequest = { open = false }) {
            MenuLabel("分组")
            for ((g, name) in listOf(Grouping.MACHINE to "按电脑", Grouping.PROJECT to "按项目", Grouping.NONE to "不分组")) {
                DropdownMenuItem(
                    text = { Text(name) }, onClick = { prefs.pick(g); open = false },
                    trailingIcon = { if (prefs.grouping == g) Icon(Icons.Rounded.Check, "已选", tint = p.ink) },
                )
            }
            HorizontalDivider(color = p.separator)
            MenuLabel("密度")
            for ((d, name) in listOf(Density.ONE to "大预览", Density.TWO to "标准", Density.THREE to "紧凑")) {
                DropdownMenuItem(
                    text = { Text(name) }, onClick = { prefs.pick(d); open = false },
                    trailingIcon = { if (prefs.density == d) Icon(Icons.Rounded.Check, "已选", tint = p.ink) },
                )
            }
        }
    }
}

@Composable
private fun MenuLabel(text: String) {
    Text(
        text, style = MaterialTheme.typography.labelMedium, color = palette.textSecondary,
        modifier = Modifier.padding(horizontal = Space.l, vertical = Space.s),
    )
}

/** A group of the wall: what it is grouped by, as an icon and its name. */
@Composable
private fun GroupHeader(title: String, icon: androidx.compose.ui.graphics.vector.ImageVector, modifier: Modifier = Modifier) {
    val p = palette
    Row(
        modifier.fillMaxWidth().padding(start = Space.xs, top = Space.l, bottom = Space.xxs),
        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Space.s),
    ) {
        Icon(icon, null, tint = p.textTertiary, modifier = Modifier.size(14.dp))
        Text(title, style = MaterialTheme.typography.labelMedium, color = p.textSecondary)
    }
}

/** The seen ones of a machine: its name, then their capsules in one row (docs/layout.md §3.1 "最近"). */
@Composable
private fun RecentRow(machine: String, sessions: List<Placed>, onOpen: OpenSession, modifier: Modifier = Modifier) {
    Column(modifier.fillMaxWidth()) {
        MachineLabel(machine)
        LazyRow(horizontalArrangement = Arrangement.spacedBy(Space.m)) {
            items(sessions, key = { it.id }) { pl -> SessionCapsule(pl) { onOpen(pl.hubId, pl.key) } }
        }
    }
}

/** Sessions as one card, row by row; each row its own item so it can move on its own. */
fun LazyListScope.sessionRows(
    section: String, list: List<Placed>, now: Long, selected: String?, onOpen: OpenSession,
    showProject: Boolean = true, quiet: Boolean = false, showMachine: Boolean = true, showNeedsYou: Boolean = true,
) {
    itemsIndexed(list, key = { _, s -> "$section-${s.id}" }) { i, s ->
        SessionRow(
            s, now, first = i == 0, last = i == list.lastIndex, selected = selected == s.id, showProject = showProject, quiet = quiet,
            showMachine = showMachine, showNeedsYou = showNeedsYou,
            modifier = Modifier.animateItem(fadeInSpec = Motion.smooth(), placementSpec = Motion.smooth(), fadeOutSpec = Motion.snappy()),
        ) { onOpen(s.hubId, s.key) }
    }
}

/** Which machine the recent capsules under it run on. */
@Composable
private fun MachineLabel(name: String, modifier: Modifier = Modifier) {
    val p = palette
    Row(
        modifier.fillMaxWidth().padding(start = Space.xs, top = Space.s, bottom = Space.s),
        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Space.xs + Space.xxs),
    ) {
        Icon(Icons.Rounded.Computer, null, tint = p.textTertiary, modifier = Modifier.size(14.dp))
        Text(name, style = MaterialTheme.typography.labelMedium, color = p.textSecondary)
    }
}

/** No computer on any hub yet: what to do, which happens on the computer (docs/ui-guidelines.md 5.1). */
@Composable
private fun NoMachines(modifier: Modifier = Modifier) {
    val p = palette
    Column(
        modifier.fillMaxWidth().padding(vertical = Space.xxxl + Space.xxl),
        horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(Space.l),
    ) {
        Icon(Icons.Rounded.Computer, null, tint = p.textTertiary, modifier = Modifier.size(40.dp))
        Text("没有电脑连上来", style = MaterialTheme.typography.bodyMedium, color = p.text)
        Text(
            "在电脑上运行 bonfire kindle，把它加到 Firelink 上", style = MaterialTheme.typography.bodySmall, color = p.textSecondary,
            textAlign = TextAlign.Center,
        )
    }
}

/** Nothing going on: say so, and where to go from here. */
@Composable
private fun Quiet(onNewSession: (() -> Unit)?, onProjects: () -> Unit, modifier: Modifier = Modifier) {
    val p = palette
    Column(
        modifier.fillMaxWidth().padding(vertical = Space.xxxl + Space.xxl),
        horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(Space.l),
    ) {
        Icon(Icons.Rounded.LocalFireDepartment, null, tint = p.textTertiary, modifier = Modifier.size(40.dp))
        Text("现在没有在跑的", style = MaterialTheme.typography.bodyMedium, color = p.textSecondary)
        Row(horizontalArrangement = Arrangement.spacedBy(Space.m)) {
            if (onNewSession != null) Capsule("新建会话", onNewSession, emphasized = true)
            Capsule("看项目", onProjects)
        }
    }
}
