package app.bonfire.ui

import androidx.compose.animation.core.Animatable
import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.rounded.Check
import androidx.compose.material.icons.rounded.DriveFileRenameOutline
import androidx.compose.material.icons.rounded.Face
import androidx.compose.material.icons.rounded.PushPin
import androidx.compose.material.icons.outlined.PushPin
import androidx.compose.material.icons.rounded.Speed
import androidx.compose.material.icons.rounded.StopCircle
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.Icon
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.semantics.CustomAccessibilityAction
import androidx.compose.ui.semantics.customActions
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.unit.dp
import app.bonfire.data.Grouping
import app.bonfire.data.Placed
import app.bonfire.data.hasEdits
import app.bonfire.data.tileLines
import app.bonfire.data.todoProgress
import app.bonfire.ui.theme.LocalReducedMotion
import app.bonfire.ui.theme.Motion
import app.bonfire.ui.theme.Radius
import app.bonfire.ui.theme.Space
import app.bonfire.ui.theme.StatePalette
import app.bonfire.ui.theme.meterColor
import app.bonfire.ui.theme.palette
import app.bonfire.ui.theme.text
import bonfire.v1.SessionState

/*
 * A session as a tile of the 现在 wall and board (docs/layout.md §10.2):
 * who and how it stands on top, what it did lately in the middle, its
 * progress, context, edits and where it is at the bottom.
 */

/**
 * What a tile's menu does to its session; the menu has each where it
 * applies. Changing the avatar and the name come from [LocalAvatarActions]
 * as on the rows. The same items as the long press on the board.
 */
class TileActions(
    val pinned: (Placed) -> Boolean,
    val togglePin: (Placed) -> Unit,
    val markSeen: (Placed) -> Unit,
    /** Asks to end it; null where its environment cannot from the phone. */
    val end: (Placed) -> (() -> Unit)?,
)

/** A tile's look: [density] how much it shows, [grouping] what its group's title says already (docs/ui-guidelines.md 0.4). */
data class TileLook(val density: Density = Density.TWO, val grouping: Grouping = Grouping.MACHINE, val quiet: Boolean = false)

/** A working tile's top line: dim, and lit for a moment when it does something new (docs/layout.md §10.2, ui-guidelines 9.1). */
private const val EMBER_REST = 0.35f

@OptIn(ExperimentalFoundationApi::class, ExperimentalLayoutApi::class)
@Composable
fun SessionTile(
    p: Placed, now: Long, look: TileLook, actions: TileActions?, modifier: Modifier = Modifier,
    selected: Boolean = false,
    /** What a card asks, for the board's 需要你 column; the tile shows it in place of the recent lines. */
    asks: String? = null,
    /** Long press is the board's to drag: the menu then opens from [menuOpen]. */
    longPress: Boolean = true,
    menuOpen: Boolean = false,
    onMenuDismiss: () -> Unit = {},
    /** Inside the tap, so that it sees the finger first: the board's long press to drag. */
    gesture: Modifier = Modifier,
    onClick: () -> Unit,
) {
    val pal = palette
    val s = p.s
    val state = p.state
    val density = look.density
    val working = state == SessionState.SESSION_STATE_WORKING
    var menu by remember { mutableStateOf(false) }
    val items = tileMenu(p, actions)
    val shape = RoundedCornerShape(Radius.card)
    // The ember: lit when what it did lately changes, then back to rest; still where motion is reduced.
    val reduced = LocalReducedMotion.current
    val ember = remember(p.id) { Animatable(EMBER_REST) }
    var litFor by remember(p.id) { mutableStateOf(s.recent) }
    LaunchedEffect(s.recent) {
        if (s.recent == litFor) return@LaunchedEffect
        litFor = s.recent
        if (!working || reduced) return@LaunchedEffect
        ember.snapTo(1f)
        ember.animateTo(EMBER_REST, Motion.breath())
    }
    val emberColor = StatePalette.working.dot
    Box(modifier) {
        Column(
            Modifier.fillMaxWidth().clip(shape).background(if (selected) pal.pressed else pal.card)
                .then(if (state == SessionState.SESSION_STATE_NEEDS_YOU) Modifier.border(1.dp, StatePalette.needsYou.dot.copy(alpha = 0.5f), shape) else Modifier)
                .then(
                    if (working) Modifier.drawBehind {
                        drawLine(emberColor.copy(alpha = ember.value), Offset(0f, 1.dp.toPx()), Offset(size.width, 1.dp.toPx()), 2.dp.toPx(), StrokeCap.Round)
                    } else Modifier,
                )
                .combinedClickable(
                    onClickLabel = "打开会话",
                    onLongClickLabel = if (longPress && items.isNotEmpty()) "会话操作" else null,
                    onLongClick = if (longPress && items.isNotEmpty()) ({ menu = true }) else null,
                    onClick = onClick,
                )
                .then(gesture)
                .semantics {
                    stateDescription = stateLabel(state)
                    // The menu's items, for those who cannot long press or drag (docs/ui-guidelines.md 10.2).
                    customActions = items.map { CustomAccessibilityAction(it.label) { it.run(); true } }
                }
                .padding(horizontal = Space.l, vertical = if (density == Density.THREE) Space.m else Space.l),
            verticalArrangement = Arrangement.spacedBy(if (density == Density.THREE) Space.s else Space.m),
        ) {
            TileHead(p, now, density, look.quiet)
            if (density != Density.THREE) TileMiddle(p, now, density, asks)
            TileFoot(p, look)
        }
        DropdownMenu(menu || menuOpen, onDismissRequest = { menu = false; onMenuDismiss() }) {
            for (it in items) {
                if (it.danger) {
                    DangerMenuItem(it.label, it.icon, enabled = it.enabled) { menu = false; onMenuDismiss(); it.run() }
                } else {
                    DropdownMenuItem(
                        text = { Text(it.label) }, leadingIcon = { Icon(it.icon, null) },
                        onClick = { menu = false; onMenuDismiss(); it.run() },
                    )
                }
            }
        }
    }
}

/** One item of a tile's menu. */
private class TileItem(val label: String, val icon: androidx.compose.ui.graphics.vector.ImageVector, val danger: Boolean = false, val enabled: Boolean = true, val run: () -> Unit)

/** Pin, seen, rename, avatar, and last (red) end (docs/layout.md §10.2, ui-guidelines 1.5, 7.2). */
@Composable
private fun tileMenu(p: Placed, actions: TileActions?): List<TileItem> {
    val avatars = LocalAvatarActions.current
    val look = LocalAvatarLook.current
    val out = mutableListOf<TileItem>()
    if (actions != null) {
        val pinned = actions.pinned(p)
        out += TileItem(if (pinned) "取消置顶" else "置顶", if (pinned) Icons.Outlined.PushPin else Icons.Rounded.PushPin) { actions.togglePin(p) }
        if (p.state == SessionState.SESSION_STATE_UNREAD) out += TileItem("标为看过", Icons.Rounded.Check) { actions.markSeen(p) }
    }
    if (avatars != null && p.hubId in look.nameable) out += TileItem("改名字", Icons.Rounded.DriveFileRenameOutline) { avatars.rename(p.hubId, p.key) }
    if (avatars != null && p.hubId in look.editable) out += TileItem("换头像", Icons.Rounded.Face) { avatars.changeEmoji(p.hubId, p.key) }
    if (actions != null && !p.ended) {
        actions.end(p)?.let { end ->
            out += TileItem("结束会话", Icons.Rounded.StopCircle, danger = true, enabled = p.state != SessionState.SESSION_STATE_WORKING, run = end)
        }
    }
    return out
}

/**
 * Avatar, title, and the state's dot with the time. No pin mark: pinned
 * tiles stand under 置顶 already (docs/ui-guidelines.md 0.4). At the
 * smallest the title takes two lines, the dot at the end.
 */
@Composable
private fun TileHead(p: Placed, now: Long, density: Density, quiet: Boolean) {
    val pal = palette
    val s = p.s
    val large = largeText()
    val face: Dp = when (density) { Density.ONE -> 36.dp; Density.TWO -> 30.dp; Density.THREE -> 22.dp }
    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(if (density == Density.THREE) Space.s else Space.m)) {
        SessionFace(p.hubId, s, p.project, if (quiet) face - 4.dp else face)
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(Space.xxs)) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                val dim = quiet || p.state == SessionState.SESSION_STATE_OFFLINE || p.stale || p.ended
                Text(
                    s.displayTitle(), style = MaterialTheme.typography.titleSmall, color = if (dim) pal.textSecondary else pal.text,
                    maxLines = if (large || density == Density.THREE) 2 else 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f, fill = false),
                )
            }
            if (density != Density.THREE || large) {
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Space.s)) {
                    StateDot(p.state, 7.dp)
                    if (p.state == SessionState.SESSION_STATE_NEEDS_YOU) {
                        Text("需要你", style = MaterialTheme.typography.labelSmall, color = StatePalette.needsYou.text(), maxLines = 1)
                    }
                    Text(ago(s.updated_at_ms, now), style = MaterialTheme.typography.labelSmall, color = pal.textSecondary, maxLines = 1)
                    if (!s.draft?.text.isNullOrEmpty()) Text("草稿", style = MaterialTheme.typography.labelSmall, color = pal.ink, maxLines = 1)
                }
            }
        }
        if (density == Density.THREE && !large) StateDot(p.state, 8.dp)
    }
}

/** The recent lines (monospace, the oldest on top), else the last words; working, what it does now and for how long. */
@Composable
private fun TileMiddle(p: Placed, now: Long, density: Density, asks: String?) {
    val pal = palette
    val s = p.s
    val n = if (density == Density.ONE) 3 else 2
    val lines = s.tileLines(n)
    Column(verticalArrangement = Arrangement.spacedBy(Space.xxs)) {
        when {
            asks != null -> Text(asks, style = MaterialTheme.typography.bodySmall, color = pal.text, maxLines = 3, overflow = TextOverflow.Ellipsis)
            lines.isNotEmpty() -> for (l in lines) {
                Text(
                    l, style = MaterialTheme.typography.labelSmall.copy(fontFamily = FontFamily.Monospace), color = pal.textSecondary,
                    maxLines = 1, overflow = TextOverflow.Ellipsis,
                )
            }
            s.last_text.isNotBlank() -> Text(
                preview(s.last_text), style = MaterialTheme.typography.bodySmall, color = pal.textSecondary,
                maxLines = n, overflow = TextOverflow.Ellipsis,
            )
        }
        val doing = doing(p)
        if (p.state == SessionState.SESSION_STATE_WORKING && doing.isNotEmpty()) {
            val since = if (s.activity_since_ms > 0) s.activity_since_ms else s.turn_started_at_ms
            Text(
                listOfNotNull(doing, since.takeIf { it > 0 }?.let { elapsed(now - it) }).joinToString(" · "),
                style = MaterialTheme.typography.labelSmall, color = StatePalette.working.text(), maxLines = 1, overflow = TextOverflow.Ellipsis,
            )
        }
    }
}

/** "不到 1 分钟", "12 分钟", "2 小时 5 分": how long it has been at it, to the minute the list refreshes by. */
fun elapsed(ms: Long): String {
    val m = ms / 60_000
    return when {
        m < 1 -> "不到 1 分钟"
        m < 60 -> "$m 分钟"
        else -> "${m / 60} 小时 ${m % 60} 分"
    }
}

/** Progress of the to-do list, context, edits and where it is; at the smallest only the progress. */
@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun TileFoot(p: Placed, look: TileLook) {
    val pal = palette
    val s = p.s
    val todo = s.todoProgress()
    val small = look.density == Density.THREE
    if (small) {
        if (todo != null) TodoBar(todo.fraction, Modifier.fillMaxWidth())
        return
    }
    val where = when (look.grouping) {
        Grouping.MACHINE -> p.project
        Grouping.PROJECT -> p.machine
        Grouping.NONE -> listOf(p.project, p.machine).filter { it.isNotBlank() }.joinToString(" · ")
    }
    val ctx = if (s.context_window > 0) contextFraction(s.context_tokens, s.context_window) else null
    if (todo == null && ctx == null && !s.hasEdits && where.isBlank()) return
    val label = MaterialTheme.typography.labelSmall
    Column(verticalArrangement = Arrangement.spacedBy(Space.s)) {
        if (todo != null) {
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Space.m)) {
                TodoBar(todo.fraction, Modifier.weight(1f))
                Text(todo.toString(), style = label, color = pal.textSecondary, maxLines = 1)
            }
        }
        FlowRow(horizontalArrangement = Arrangement.spacedBy(Space.m), verticalArrangement = Arrangement.spacedBy(Space.xxs)) {
            if (ctx != null) {
                Row(
                    Modifier.semantics(mergeDescendants = true) { stateDescription = "上下文 ${(ctx * 100).toInt()}%" },
                    verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Space.xxs),
                ) {
                    // Speed for the context share, same as iOS's gauge (docs/ui-guidelines.md 1.9).
                    // As tall as the label's text, so it grows with the font size (docs/ui-guidelines.md 3.5).
                    Icon(Icons.Rounded.Speed, null, tint = meterColor(ctx), modifier = Modifier.size(with(LocalDensity.current) { label.fontSize.toDp() }))
                    Text("${(ctx * 100).toInt()}%", style = label, color = meterColor(ctx), maxLines = 1)
                }
            }
            if (s.hasEdits) EditCount(s.edited_files, s.lines_added, s.lines_removed)
            if (where.isNotBlank()) Text(where, style = label, color = pal.textSecondary, maxLines = 1, overflow = TextOverflow.Ellipsis)
        }
    }
}

/** A thin bar for how far the to-do list is (docs/ui-guidelines.md 5.8: real progress only). */
@Composable
fun TodoBar(fraction: Float, modifier: Modifier = Modifier) {
    LinearProgressIndicator(
        progress = { fraction }, modifier = modifier.height(3.dp), color = palette.textSecondary, trackColor = palette.separator,
        gapSize = 0.dp, drawStopIndicator = {},
    )
}

/** "+213 −57", or "4 个文件" when no line counts came. */
@Composable
fun EditCount(files: Int, added: Int, removed: Int) {
    val pal = palette
    val label = MaterialTheme.typography.labelSmall
    if (added == 0 && removed == 0) {
        Text("$files 个文件", style = label, color = pal.textSecondary, maxLines = 1)
        return
    }
    Row(
        Modifier.semantics(mergeDescendants = true) { stateDescription = "加 $added 行，删 $removed 行" },
        horizontalArrangement = Arrangement.spacedBy(Space.xs),
    ) {
        Text("+$added", style = label, color = pal.diffAdded, maxLines = 1)
        Text("−$removed", style = label, color = pal.diffRemoved, maxLines = 1)
    }
}

/** A seen session in the wall's 最近: its avatar and title in a capsule; a tap opens it. */
@Composable
fun SessionCapsule(p: Placed, onClick: () -> Unit) {
    val pal = palette
    // 40 dp to see; the rows of capsules stand 8 dp apart, so each takes 48 to hit (docs/ui-guidelines.md 2.1).
    Row(
        Modifier.heightIn(min = 40.dp).clip(RoundedCornerShape(50)).background(pal.card)
            .clickable(onClickLabel = "打开会话", onClick = onClick)
            .padding(start = Space.xs, end = Space.l),
        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Space.s),
    ) {
        SessionFace(p.hubId, p.s, p.project, 30.dp)
        Text(
            p.s.displayTitle(), style = MaterialTheme.typography.labelLarge, color = pal.text, maxLines = 1, overflow = TextOverflow.Ellipsis,
            modifier = Modifier.widthIn(max = 200.dp),
        )
    }
}
