package app.bonfire.ui

import androidx.compose.animation.core.Animatable
import androidx.compose.animation.core.VectorConverter
import androidx.compose.foundation.background
import androidx.compose.foundation.gestures.awaitEachGesture
import androidx.compose.foundation.gestures.awaitFirstDown
import androidx.compose.foundation.gestures.awaitLongPressOrCancellation
import androidx.compose.foundation.gestures.drag
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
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
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.pager.HorizontalPager
import androidx.compose.foundation.pager.rememberPagerState
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.FilterChip
import androidx.compose.material3.FilterChipDefaults
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.shadow
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Rect
import androidx.compose.ui.graphics.TransformOrigin
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.input.pointer.positionChange
import androidx.compose.ui.layout.boundsInRoot
import androidx.compose.ui.layout.onGloballyPositioned
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalHapticFeedback
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.IntOffset
import androidx.compose.ui.unit.dp
import androidx.compose.ui.zIndex
import app.bonfire.data.Board
import app.bonfire.data.Drop
import app.bonfire.data.Placed
import app.bonfire.data.Stage
import app.bonfire.data.dropOf
import app.bonfire.ui.theme.Motion
import app.bonfire.ui.theme.Space
import app.bonfire.ui.theme.StatePalette
import app.bonfire.ui.theme.palette
import app.bonfire.ui.theme.text
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlin.math.roundToInt

/*
 * The 现在 tab's board (docs/layout.md §10.2): the same tiles in five
 * columns by stage. On a phone one column a screen, swiped through, with
 * the columns' names on top; unfolded, side by side. Only two drags mean
 * something; the others go back and a line under the board says why.
 */

/** The dot of a column's stage: the state's colour; 已看 and 已结束 plain. */
private fun Stage.tone() = when (this) {
    Stage.NEEDS_YOU -> StatePalette.needsYou
    Stage.WORKING -> StatePalette.working
    Stage.UNREAD -> StatePalette.unread
    Stage.SEEN -> StatePalette.idle
    Stage.ENDED -> StatePalette.offline
}

/** A tile being dragged: where it was, how far the finger took it. */
private class Dragged(val p: Placed, val from: Stage, val bounds: Rect, val grab: Offset) {
    val offset = Animatable(Offset.Zero, Offset.VectorConverter)
    val finger: Offset get() = bounds.topLeft + grab + offset.value
}

@Composable
fun BoardView(
    board: Board, now: Long, selected: String?, actions: TileActions,
    /** What a session's card asks, if one waits: shown on its tile in 需要你. */
    asks: (Placed) -> String?,
    /** Whether a session's environment ends sessions from the phone. */
    canEnd: (Placed) -> Boolean,
    onOpen: OpenSession,
    /** The drag asks to end a session: confirmed first. */
    onEnd: (Placed) -> Unit,
    /** Why a drag went back, for the page's feedback line (docs/ui-guidelines.md 5.10). */
    onWhy: (String) -> Unit,
    modifier: Modifier = Modifier,
) {
    val p = palette
    val scope = rememberCoroutineScope()
    val haptics = LocalHapticFeedback.current
    // Where each column (and on a phone each column's name) is, to drop on.
    val targets = remember { mutableStateMapOf<String, Pair<Stage, Rect>>() }
    var dragged by remember { mutableStateOf<Dragged?>(null) }
    var root by remember { mutableStateOf(Offset.Zero) }
    val overKey: String? = dragged?.let { d -> targets.entries.firstOrNull { it.value.second.contains(d.finger) }?.key }
    val over: Stage? = overKey?.let { targets[it]?.first }
    var menuFor by remember { mutableStateOf<String?>(null) }

    fun drop(d: Dragged) {
        val to = targets.values.firstOrNull { it.second.contains(d.finger) }?.first ?: d.from
        when (val r = dropOf(d.p, d.from, to, canEnd(d.p))) {
            Drop.MarkSeen -> { dragged = null; actions.markSeen(d.p) }
            Drop.End -> { dragged = null; onEnd(d.p) }
            is Drop.Back -> {
                if (r.why != null) {
                    onWhy(r.why)
                    haptics.performHapticFeedback(HapticFeedbackType.Reject)
                }
                scope.launch {
                    d.offset.animateTo(Offset.Zero, Motion.snappy())
                    if (dragged === d) dragged = null
                }
            }
        }
    }

    /** Long press and move to drag; long press and let go for the menu (docs/ui-guidelines.md 7.2). */
    fun Modifier.dragToStage(pl: Placed, from: Stage, bounds: () -> Rect): Modifier = pointerInput(pl.id, from) {
        awaitEachGesture {
            val down = awaitFirstDown(requireUnconsumed = false)
            val long = awaitLongPressOrCancellation(down.id) ?: return@awaitEachGesture
            haptics.performHapticFeedback(HapticFeedbackType.LongPress)
            val d = Dragged(pl, from, bounds(), long.position)
            dragged = d
            var moved = Offset.Zero
            var through = false
            try {
                drag(long.id) { c ->
                    moved += c.positionChange()
                    c.consume()
                    scope.launch { d.offset.snapTo(moved) }
                }
                through = true
            } finally {
                // The tile changed stage or left the screen mid-drag: drop nothing, leave no tile floating.
                if (!through && dragged === d) dragged = null
            }
            // Let go: the tap must not open the session as well.
            currentEvent.changes.forEach { it.consume() }
            if (moved.getDistance() < viewConfiguration.touchSlop) {
                dragged = null
                menuFor = pl.id
            } else {
                drop(d)
            }
        }
    }

    @Composable
    fun Tile(pl: Placed, from: Stage, mod: Modifier = Modifier) {
        var bounds by remember { mutableStateOf(Rect.Zero) }
        val moving = dragged?.p?.id == pl.id
        SessionTile(
            pl, now, TileLook(Density.TWO, quiet = from == Stage.WORKING && pl.waiting), actions,
            modifier = mod.onGloballyPositioned { bounds = it.boundsInRoot() }
                .graphicsLayer { alpha = if (moving) 0.35f else 1f },
            gesture = Modifier.dragToStage(pl, from) { bounds },
            selected = selected == pl.id, asks = if (from == Stage.NEEDS_YOU) asks(pl) else null,
            longPress = false, menuOpen = menuFor == pl.id, onMenuDismiss = { menuFor = null },
        ) { onOpen(pl.hubId, pl.key) }
    }

    @Composable
    fun ColumnHead(stage: Stage, n: Int) {
        Row(
            Modifier.fillMaxWidth().padding(horizontal = Space.xs, vertical = Space.m),
            verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Space.s),
        ) {
            Box(Modifier.size(8.dp).clip(CircleShape).background(stage.tone().dot))
            Text(stage.title, style = MaterialTheme.typography.labelLarge, color = p.text)
            Text("$n", style = MaterialTheme.typography.labelMedium, color = p.textSecondary)
        }
    }

    /** Keeps where [key] is while it is on screen; a column paged away must not catch drops at its old place. */
    @Composable
    fun Modifier.dropTarget(key: String, stage: Stage): Modifier {
        DisposableEffect(key) { onDispose { targets.remove(key) } }
        return onGloballyPositioned { targets[key] = stage to it.boundsInRoot() }
    }

    @Composable
    fun StageColumn(stage: Stage, mod: Modifier, head: Boolean) {
        val list = board[stage]
        val hot = over == stage && dragged?.from != stage
        Column(
            mod.dropTarget("col-$stage", stage)
                .clip(RoundedCornerShape(16.dp)).background(if (hot) p.pressed else androidx.compose.ui.graphics.Color.Transparent),
        ) {
            if (head) ColumnHead(stage, list.size)
            LazyColumn(
                Modifier.fillMaxSize(), contentPadding = PaddingValues(bottom = Space.xxxl),
                verticalArrangement = Arrangement.spacedBy(Space.m),
            ) {
                items(list, key = { it.id }) { pl ->
                    Tile(pl, stage, Modifier.animateItem(fadeInSpec = Motion.smooth(), placementSpec = Motion.smooth(), fadeOutSpec = Motion.snappy()))
                }
            }
        }
    }

    Box(modifier.fillMaxSize().onGloballyPositioned { root = it.boundsInRoot().topLeft }) {
        BoxWithConstraints(Modifier.fillMaxSize()) {
            val wide = maxWidth >= 600.dp
            if (wide) {
                // Unfolded: the columns side by side, scrolled across when they do not fit.
                val colWidth = maxOf(220.dp, (maxWidth - Space.xl * 2 - Space.m * 4) / 5)
                Row(
                    Modifier.fillMaxSize().horizontalScroll(rememberScrollState()).padding(horizontal = Space.xl),
                    horizontalArrangement = Arrangement.spacedBy(Space.m),
                ) {
                    for (st in Stage.entries) StageColumn(st, Modifier.width(colWidth).fillMaxHeight(), head = true)
                }
            } else {
                // A phone: a column a screen, the next one peeking in; the names on top to jump and to drop on.
                val pager = rememberPagerState { Stage.entries.size }
                // Held over a column's name, the board turns to that column, so the tile can go on into it.
                LaunchedEffect(overKey) {
                    val st = overKey?.takeIf { it.startsWith("chip-") }?.let { targets[it]?.first } ?: return@LaunchedEffect
                    delay(500)
                    pager.animateScrollToPage(st.ordinal)
                }
                Column(Modifier.fillMaxSize()) {
                    LazyRow(
                        contentPadding = PaddingValues(horizontal = Space.xl), horizontalArrangement = Arrangement.spacedBy(Space.m),
                    ) {
                        items(Stage.entries, key = { it.name }) { st ->
                            val hot = over == st && dragged?.from != st
                            FilterChip(
                                selected = pager.currentPage == st.ordinal || hot,
                                onClick = { scope.launch { pager.animateScrollToPage(st.ordinal) } },
                                label = { Text("${st.title} ${board[st].size}") },
                                leadingIcon = { Box(Modifier.size(8.dp).clip(CircleShape).background(st.tone().dot)) },
                                shape = CircleShape,
                                colors = FilterChipDefaults.filterChipColors(
                                    containerColor = p.card, selectedContainerColor = if (hot) p.pressed else p.ink,
                                    labelColor = p.text, selectedLabelColor = if (hot) p.text else p.onInk,
                                ),
                                border = null,
                                modifier = Modifier.dropTarget("chip-$st", st),
                            )
                        }
                    }
                    HorizontalPager(
                        pager, Modifier.weight(1f).fillMaxWidth(),
                        contentPadding = PaddingValues(start = Space.xl, end = Space.xxxl + Space.l), pageSpacing = Space.m,
                        // A drag takes the finger; the pager stays where it is meanwhile.
                        userScrollEnabled = dragged == null, key = { Stage.entries[it].name },
                        // All five stay composed: turning to another column mid-drag must not drop the dragged tile's.
                        beyondViewportPageCount = Stage.entries.size,
                    ) { i ->
                        val st = Stage.entries[i]
                        // The names on top say which column it is (docs/ui-guidelines.md 0.4).
                        StageColumn(st, Modifier.fillMaxSize(), head = false)
                    }
                }
            }
        }
        // The tile under the finger, above everything; the one left behind is faint.
        dragged?.let { d ->
            val density = LocalDensity.current
            val at = d.bounds.topLeft - root + d.offset.value
            Box(
                Modifier.zIndex(10f).offset { IntOffset(at.x.roundToInt(), at.y.roundToInt()) }
                    .width(with(density) { d.bounds.width.toDp() })
                    // Smaller around the finger, so what it is dropped on stays in sight.
                    .graphicsLayer {
                        scaleX = 0.7f; scaleY = 0.7f
                        transformOrigin = TransformOrigin(d.grab.x / d.bounds.width.coerceAtLeast(1f), d.grab.y / d.bounds.height.coerceAtLeast(1f))
                    }
                    .shadow(8.dp, RoundedCornerShape(14.dp))
                    .semantics { contentDescription = "正在拖动 ${d.p.s.displayTitle()}" },
            ) {
                SessionTile(d.p, now, TileLook(Density.TWO), null, longPress = false) {}
            }
        }
    }
}
