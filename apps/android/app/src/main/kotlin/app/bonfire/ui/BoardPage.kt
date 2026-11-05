package app.bonfire.ui

import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.gestures.detectDragGesturesAfterLongPress
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.IntrinsicSize
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.offset
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.pager.HorizontalPager
import androidx.compose.foundation.pager.rememberPagerState
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.rounded.DriveFileMove
import androidx.compose.material.icons.rounded.ArrowDropDown
import androidx.compose.material.icons.rounded.Check
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.PrimaryScrollableTabRow
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.VerticalDivider
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.shadow
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Rect
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.layout.boundsInRoot
import androidx.compose.ui.layout.onGloballyPositioned
import androidx.compose.ui.layout.positionInRoot
import androidx.compose.ui.semantics.CustomAccessibilityAction
import androidx.compose.ui.semantics.customActions
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.IntOffset
import androidx.compose.ui.unit.dp
import app.bonfire.data.BoardEnv
import app.bonfire.data.BoardLane
import app.bonfire.data.BoardView
import app.bonfire.data.HubState
import app.bonfire.data.Hubs
import app.bonfire.data.Placed
import app.bonfire.data.attention
import app.bonfire.data.goal
import app.bonfire.data.placed
import app.bonfire.data.takes
import app.bonfire.data.waitsOnYou
import app.bonfire.ui.theme.Radius
import app.bonfire.ui.theme.Space
import app.bonfire.ui.theme.StatePalette
import app.bonfire.ui.theme.palette
import bonfire.v1.Attention
import bonfire.v1.BoardColumn
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlin.math.roundToInt
import androidx.compose.material3.Tab as TabItem

/*
 * A plugin's board (docs/layout.md §6, docs/protocol.md §11.11): its
 * sessions as cards in the plugin's columns. Phones show one column a page;
 * wide windows the columns side by side, with the open session on the
 * right. A card moves by its long-press menu, or on wide windows by
 * dragging it; it changes column when the plugin reports it again.
 */

/** Columns side by side are at least this wide. */
private val LaneWidth = 264.dp
private val BAR = 3.dp

/**
 * The board page. [wide]: the columns side by side, and [detail] (the open
 * session) on the right when there is one.
 */
@Composable
fun BoardPage(
    hubs: Hubs, live: List<HubState>, boardId: String, wide: Boolean, onBack: () -> Unit, onOpen: OpenSession, selected: String?,
    modifier: Modifier = Modifier, detail: (@Composable (Modifier) -> Unit)? = null,
) {
    val steady = rememberSteady(live, false)
    val states = steady.states
    val now = rememberNow()
    val p = palette
    val scope = rememberCoroutineScope()
    val board = BoardEnv.find(states, now, boardId)
    var group by rememberSaveable { mutableStateOf("") }
    val sessions = placed(states, now)
    val view = board?.let { BoardView.of(it, sessions, group.ifEmpty { null }) }
    val all = board?.let { BoardView.of(it, sessions) }
    // Cards on their way to a column: id → column id, until the plugin reports them there.
    val moving = remember { mutableStateMapOf<String, String>() }
    var error by remember { mutableStateOf<String?>(null) }
    var asking by remember { mutableStateOf<Pair<Placed, BoardColumn>?>(null) }
    LaunchedEffect(view) {
        val at = view?.lanes?.flatMap { it.cards }?.associate { it.id to it.s.board_column }.orEmpty()
        moving.keys.toList().forEach { id -> if (at[id] == moving[id]) moving.remove(id) }
    }

    fun move(card: Placed, column: BoardColumn) {
        if (card.id in moving || !column.takes(card)) return
        moving[card.id] = column.id
        error = null
        scope.launch {
            val why = hubs.moveCard(card.hubId, card.key, column.id)
            if (why != null) {
                moving.remove(card.id)
                error = "没移到「${column.name}」：$why"
            } else {
                // The plugin said yes; the card goes when it reports it. If it never does, stop waiting.
                delay(15_000)
                moving.remove(card.id)
            }
        }
    }
    val ask: (Placed, BoardColumn) -> Unit = { c, col -> if (col.confirm) asking = c to col else move(c, col) }

    asking?.let { (card, col) ->
        AlertDialog(
            onDismissRequest = { asking = null },
            title = { Text("移到「${col.name}」？") },
            text = { Text("「${card.s.goal()}」会在 ${board?.name ?: "插件"} 那边改成「${col.name}」。") },
            confirmButton = { TextButton(onClick = { asking = null; move(card, col) }) { Text("移到${col.name}") } },
            dismissButton = { TextButton(onClick = { asking = null }) { Text("取消") } },
        )
    }

    // The open session beside the whole board, from the top, as beside a list.
    Row(modifier.fillMaxSize().background(p.page)) {
    Column(Modifier.weight(1f).fillMaxHeight()) {
        PageHeader(
            title = board?.name ?: "看板", onBack = onBack,
            subtitle = {
                if (all != null) {
                    val machine = states.firstOrNull { it.account.hubId == board.hubId }?.fleet?.machines?.get(board.machineId)?.name.orEmpty()
                    Text(listOf(machine, "${all.total} 件").filter { it.isNotBlank() }.joinToString(" · "),
                        style = MaterialTheme.typography.labelSmall, color = p.textSecondary, maxLines = 1)
                }
            },
        )
        if (board == null || view == null) {
            Text(
                "这个看板不在了", style = MaterialTheme.typography.bodyMedium, color = p.textSecondary,
                modifier = Modifier.fillMaxWidth().padding(vertical = Space.xxxl), textAlign = TextAlign.Center,
            )
            return@Column
        }
        error?.let { NoticeLine(it, NoticeKind.ERROR, Modifier.padding(horizontal = Space.xl, vertical = Space.xs), onDismiss = { error = null }) }
        if (wide) {
            WideBoard(view, all?.groups.orEmpty(), group, { group = it }, moving, now, selected, onOpen, ask, Modifier.weight(1f))
        } else {
            PagedBoard(view, all?.groups.orEmpty(), group, { group = it }, moving, now, onOpen, ask, Modifier.weight(1f))
        }
    }
    if (detail != null) {
        VerticalDivider(color = p.separator)
        detail(Modifier.weight(1.2f).fillMaxHeight())
    }
    }
}

/** "分区：全部 ▾" on the left, how cards are ordered on the right. */
@Composable
private fun FilterBar(groups: List<String>, group: String, onGroup: (String) -> Unit, modifier: Modifier = Modifier) {
    val p = palette
    var open by remember { mutableStateOf(false) }
    Row(modifier.fillMaxWidth().padding(horizontal = Space.xl), verticalAlignment = Alignment.CenterVertically) {
        if (groups.isNotEmpty()) {
            Box {
                Row(
                    Modifier.clip(RoundedCornerShape(Radius.brief)).clickable(onClickLabel = "按分区筛选") { open = true }
                        .padding(vertical = Space.l, horizontal = Space.xs),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Text("分区：${group.ifEmpty { "全部" }}", style = MaterialTheme.typography.labelLarge, color = p.textSecondary)
                    Icon(Icons.Rounded.ArrowDropDown, null, tint = p.textSecondary, modifier = Modifier.size(20.dp))
                }
                DropdownMenu(open, onDismissRequest = { open = false }) {
                    (listOf("") + groups).forEach { g ->
                        DropdownMenuItem(
                            text = { Text(g.ifEmpty { "全部" }) },
                            leadingIcon = { if (g == group) Icon(Icons.Rounded.Check, null) else Spacer(Modifier.size(24.dp)) },
                            onClick = { open = false; onGroup(g) },
                        )
                    }
                }
            }
        }
        Spacer(Modifier.weight(1f))
        Text("按更新时间", style = MaterialTheme.typography.labelMedium, color = p.textTertiary, modifier = Modifier.padding(vertical = Space.l))
    }
}

/** A column's name with how many cards it has: "进行中 30". */
private fun laneTitle(l: BoardLane): String = "${l.column.name} ${l.cards.size}"

/** Phones: the columns' names on top, one column a page. */
@Composable
private fun PagedBoard(
    view: BoardView, groups: List<String>, group: String, onGroup: (String) -> Unit, moving: Map<String, String>, now: Long,
    onOpen: OpenSession, ask: (Placed, BoardColumn) -> Unit, modifier: Modifier = Modifier,
) {
    val p = palette
    val scope = rememberCoroutineScope()
    // Where what waits on you is, else the first column with cards.
    val first = rememberSaveable { view.lanes.indexOfFirst { it.waiting > 0 }.takeIf { it >= 0 } ?: view.lanes.indexOfFirst { it.cards.isNotEmpty() }.coerceAtLeast(0) }
    val pager = rememberPagerState(initialPage = first) { view.lanes.size }
    Column(modifier) {
        PrimaryScrollableTabRow(
            selectedTabIndex = pager.currentPage.coerceIn(0, (view.lanes.size - 1).coerceAtLeast(0)),
            edgePadding = Space.xl, containerColor = p.page, contentColor = p.text, divider = {},
        ) {
            view.lanes.forEachIndexed { i, l ->
                TabItem(
                    selected = pager.currentPage == i, onClick = { scope.launch { pager.animateScrollToPage(i) } },
                    text = { Text(laneTitle(l), maxLines = 1) },
                    selectedContentColor = p.text, unselectedContentColor = p.textSecondary,
                )
            }
        }
        FilterBar(groups, group, onGroup)
        HorizontalPager(pager, Modifier.weight(1f).fillMaxWidth(), key = { view.lanes.getOrNull(it)?.column?.id ?: it }) { i ->
            val lane = view.lanes.getOrNull(i) ?: return@HorizontalPager
            LaneList(lane, view, moving, now, null, onOpen, ask, drag = null, Modifier.fillMaxSize())
        }
    }
}

/** A card being dragged across columns, in root coordinates. */
private class Drag {
    var card by mutableStateOf<Placed?>(null)
    var pointer by mutableStateOf(Offset.Zero)
    var grab by mutableStateOf(Offset.Zero)
    val lanes = mutableStateMapOf<String, Rect>()

    /** The column under the pointer. */
    fun over(): String? = lanes.entries.firstOrNull { it.value.contains(pointer) }?.key
}

/** Wide windows: the columns side by side, the open session on the right. */
@Composable
private fun WideBoard(
    view: BoardView, groups: List<String>, group: String, onGroup: (String) -> Unit, moving: Map<String, String>, now: Long,
    selected: String?, onOpen: OpenSession, ask: (Placed, BoardColumn) -> Unit, modifier: Modifier = Modifier,
) {
    val p = palette
    val drag = remember { Drag() }
    var origin by remember { mutableStateOf(Offset.Zero) }
    run {
        BoxWithConstraints(modifier.fillMaxWidth().onGloballyPositioned { origin = it.positionInRoot() }) {
            val n = view.lanes.size.coerceAtLeast(1)
            val laneWidth = maxOf(LaneWidth, (maxWidth - Space.xl * 2 - Space.l * (n - 1)) / n)
            Column(Modifier.fillMaxSize()) {
                FilterBar(groups, group, onGroup)
                Row(
                    Modifier.weight(1f).horizontalScroll(rememberScrollState()).padding(horizontal = Space.xl),
                    horizontalArrangement = Arrangement.spacedBy(Space.l),
                ) {
                    for (lane in view.lanes) {
                        val card = drag.card
                        val dim = card != null && !lane.column.takes(card)
                        val over = card != null && !dim && drag.over() == lane.column.id
                        Column(
                            Modifier.width(laneWidth).fillMaxHeight().alpha(if (dim) 0.4f else 1f)
                                .clip(RoundedCornerShape(Radius.brief)).background(if (over) p.pressed else p.page)
                                .onGloballyPositioned { drag.lanes[lane.column.id] = it.boundsInRoot() },
                        ) {
                            Text(
                                laneTitle(lane), style = MaterialTheme.typography.labelLarge, color = p.textSecondary, maxLines = 1,
                                modifier = Modifier.padding(start = Space.xs, top = Space.s, bottom = Space.m),
                            )
                            LaneList(lane, view, moving, now, selected, onOpen, ask, drag, Modifier.weight(1f), side = true)
                        }
                    }
                }
            }
            // The card under the finger while it is dragged.
            drag.card?.let { c ->
                Box(
                    Modifier.offset { (drag.pointer - drag.grab - origin).let { IntOffset(it.x.roundToInt(), it.y.roundToInt()) } }
                        .width(laneWidth).shadow(8.dp, RoundedCornerShape(Radius.brief)),
                ) {
                    BoardCard(c, now, moving[c.id]?.let { id -> view.lanes.firstOrNull { it.column.id == id }?.column?.name }, selected = false)
                }
            }
        }
    }
}

/** One column's cards; on wide windows each can be dragged. */
@Composable
private fun LaneList(
    lane: BoardLane, view: BoardView, moving: Map<String, String>, now: Long, selected: String?, onOpen: OpenSession,
    ask: (Placed, BoardColumn) -> Unit, drag: Drag?, modifier: Modifier = Modifier, side: Boolean = false,
) {
    val p = palette
    if (lane.cards.isEmpty()) {
        Text(
            "没有", style = MaterialTheme.typography.bodySmall, color = p.textTertiary, textAlign = TextAlign.Center,
            modifier = modifier.fillMaxWidth().padding(vertical = Space.xxxl),
        )
        return
    }
    LazyColumn(
        modifier,
        contentPadding = PaddingValues(start = if (side) 0.dp else Space.xl, end = if (side) 0.dp else Space.xl, top = Space.xs, bottom = Space.xxxl),
        verticalArrangement = Arrangement.spacedBy(Space.m),
    ) {
        items(lane.cards, key = { it.id }) { c ->
            val target = moving[c.id]?.let { id -> view.lanes.firstOrNull { it.column.id == id }?.column?.name }
            MovableCard(c, view, now, target, selected == c.id, drag, onOpen, ask, Modifier.animateItem())
        }
        item("end") { Spacer(Modifier.navigationBarsPadding()) }
    }
}

/** A card with its menu ("移到…"), and on wide windows dragging. */
@OptIn(ExperimentalFoundationApi::class)
@Composable
private fun MovableCard(
    c: Placed, view: BoardView, now: Long, movingTo: String?, selected: Boolean, drag: Drag?, onOpen: OpenSession,
    ask: (Placed, BoardColumn) -> Unit, modifier: Modifier = Modifier,
) {
    var menu by remember { mutableStateOf(false) }
    val columns = view.board.columns
    val targets = columns.filter { it.takes(c) }
    val canMove = movingTo == null && targets.isNotEmpty()
    var origin by remember { mutableStateOf(Offset.Zero) }
    val askNow by rememberUpdatedState(ask)
    val canMoveNow by rememberUpdatedState(canMove)
    val gestures = when {
        drag != null -> Modifier.onGloballyPositioned { origin = it.positionInRoot() }.pointerInput(c.id) {
            var moved = 0f
            detectDragGesturesAfterLongPress(
                onDragStart = { at -> moved = 0f; drag.card = c; drag.grab = at; drag.pointer = origin + at },
                onDrag = { change, by -> change.consume(); moved += by.getDistance(); drag.pointer += by },
                onDragEnd = {
                    val over = drag.over()
                    drag.card = null
                    // Held without moving: the menu, as on phones.
                    if (moved < 24f) menu = true
                    else if (canMoveNow) columns.firstOrNull { it.id == over && it.takes(c) }?.let { askNow(c, it) }
                },
                onDragCancel = { drag.card = null },
            )
        }.clickable(onClickLabel = "打开会话") { onOpen(c.hubId, c.key) }
        else -> Modifier.combinedClickable(
            onClickLabel = "打开会话", onLongClickLabel = "移到别的列", onLongClick = { menu = true },
            onClick = { onOpen(c.hubId, c.key) },
        )
    }
    Box(modifier.alpha(if (drag?.card?.id == c.id) 0.3f else 1f)) {
        BoardCard(
            c, now, movingTo, selected,
            Modifier.then(gestures).semantics {
                customActions = targets.map { col -> CustomAccessibilityAction("移到${col.name}") { if (canMove) ask(c, col); canMove } }
            },
        )
        DropdownMenu(menu, onDismissRequest = { menu = false }) {
            DropdownMenuItem(text = { Text("移到…") }, onClick = {}, enabled = false, leadingIcon = { Icon(Icons.AutoMirrored.Rounded.DriveFileMove, null) })
            for (col in columns) {
                DropdownMenuItem(
                    text = { Text(col.name) }, enabled = canMove && col.takes(c),
                    leadingIcon = { if (col.id == c.s.board_column) Icon(Icons.Rounded.Check, null) else Spacer(Modifier.size(24.dp)) },
                    onClick = { menu = false; ask(c, col) },
                )
            }
            DropdownMenuItem(text = { Text("打开会话") }, onClick = { menu = false; onOpen(c.hubId, c.key) }, leadingIcon = { Spacer(Modifier.size(24.dp)) })
        }
    }
}

/**
 * A card, at most three lines (docs/layout.md §11.2): the goal; what it
 * asks when it waits on you, else where it stands when the brief says; its
 * group and when it last moved. One that waits on you has the red bar.
 */
@Composable
private fun BoardCard(c: Placed, now: Long, movingTo: String?, selected: Boolean, modifier: Modifier = Modifier) {
    val p = palette
    val waits = c.waitsOnYou
    val second = when {
        waits -> c.s.brief?.ask?.trim().orEmpty().ifEmpty { c.s.brief?.now?.trim().orEmpty() }
        else -> c.s.brief?.now?.trim().orEmpty()
    }
    val meta = listOfNotNull(
        c.stateWord.takeIf { c.attention != Attention.ATTENTION_QUIET },
        c.s.group.trim().takeIf { it.isNotEmpty() },
        if (movingTo != null) "正在移到「$movingTo」" else ago(c.s.updated_at_ms, now).takeIf { it.isNotBlank() },
    ).joinToString(" · ")
    Row(
        modifier.fillMaxWidth().height(IntrinsicSize.Min).clip(RoundedCornerShape(Radius.brief)).background(if (selected) p.pressed else p.card)
            .semantics(mergeDescendants = true) { stateDescription = c.stateWord },
    ) {
        if (waits) Box(Modifier.width(BAR).fillMaxHeight().background(StatePalette.needsYou.dot))
        Column(
            Modifier.weight(1f).padding(start = Space.xl - (if (waits) BAR else 0.dp), end = Space.xl, top = Space.l, bottom = Space.l),
            verticalArrangement = Arrangement.spacedBy(Space.xxs),
        ) {
            Text(c.s.goal(), style = MaterialTheme.typography.titleSmall, color = p.text, maxLines = if (largeText()) 2 else 1, overflow = TextOverflow.Ellipsis)
            if (second.isNotEmpty()) {
                Text(second, style = MaterialTheme.typography.bodyMedium, color = p.textSecondary, maxLines = 1, overflow = TextOverflow.Ellipsis)
            }
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Space.s)) {
                if (movingTo != null) CircularProgressIndicator(Modifier.size(10.dp), strokeWidth = 1.5.dp, color = p.textSecondary)
                else if (c.attention == Attention.ATTENTION_RUNNING || c.attention == Attention.ATTENTION_NEW) StateDot(c.dotState, 7.dp)
                Text(meta, style = MaterialTheme.typography.bodySmall, color = p.textSecondary, maxLines = 1, overflow = TextOverflow.Ellipsis)
            }
        }
    }
}
