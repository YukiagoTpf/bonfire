package app.bonfire.ui

import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.Dp
import app.bonfire.data.SpaceTransport
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.heightIn
import androidx.compose.ui.platform.LocalDensity
import android.content.Context
import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.gestures.awaitEachGesture
import androidx.compose.foundation.gestures.awaitFirstDown
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.RowScope
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyListState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.rounded.KeyboardArrowRight
import androidx.compose.material.icons.rounded.Add
import androidx.compose.material.icons.rounded.Close
import androidx.compose.material.icons.rounded.Computer
import androidx.compose.material.icons.rounded.DriveFileRenameOutline
import androidx.compose.material.icons.rounded.Face
import androidx.compose.material.icons.rounded.Rule
import androidx.compose.material.icons.rounded.Notifications
import androidx.compose.material.icons.rounded.PushPin
import androidx.compose.material.icons.rounded.Search
import androidx.compose.material.icons.rounded.SystemUpdate
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.SearchBarDefaults
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.mutableStateListOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.input.pointer.PointerEventPass
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import app.bonfire.data.EnvCaps
import app.bonfire.data.HubState
import app.bonfire.data.Hubs
import app.bonfire.data.Placed
import app.bonfire.data.Project
import app.bonfire.data.refusalText
import app.bonfire.data.shows
import app.bonfire.net.CloseCode
import app.bonfire.net.HubError
import app.bonfire.net.LinkStatus
import app.bonfire.ui.theme.Space
import app.bonfire.ui.theme.StatePalette
import app.bonfire.ui.theme.palette
import app.bonfire.ui.theme.text
import bonfire.v1.EnvStatus
import bonfire.v1.Refusal
import bonfire.v1.Resolution
import bonfire.v1.SessionState
import kotlinx.coroutines.delay

/*
 * What the three tabs share (docs/layout.md §3): session and project rows,
 * the hubs' states, the search, and lists that hold still under a finger.
 */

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
        "prompt_changed" -> "电脑上的提问变了，看新的那个再答"
        // Answered by keys on the computer's screen (docs/protocol.md §7.4).
        "refused" -> when (val r = e.detail?.refusal) {
            null -> e.message ?: e.code
            else -> when (r.refusal) {
                Refusal.REFUSAL_NOT_CONFIRMED -> "电脑上的提问和这里对不上，没交上去。可以再答一次，或者去电脑上答"
                Refusal.REFUSAL_INPUT_DRAFT -> "电脑上有人正在答这个提问，没交上去"
                else -> refusalText(r)
            }
        }
        "expired" -> "这个提问已经过期了"
        "disconnected" -> "没连上 Firelink，没交上去。连上后再答一次"
        else -> "没交上去：" + (e.message ?: e.code)
    }
} catch (e: Exception) {
    "没交上去，再答一次" + (e.message?.let { "（$it）" } ?: "")
}

/** Opens a session: hub id, "machine/env/session". */
typealias OpenSession = (String, String) -> Unit

/** Row geometry: the text column starts after the avatar. */
val RowPadH = 16.dp
private val AvatarColumn = 44.dp
val RowTextStart = RowPadH + AvatarColumn + 12.dp

/**
 * Whether rows are laid out for accessibility text sizes (docs/ui-guidelines.md 3.5): from a font scale
 * of 1.5, the time and the state's dot leave the title's line for the start of the second, and the title
 * may take two lines.
 */
fun stacksRowMeta(fontScale: Float): Boolean = fontScale >= 1.5f

/** [stacksRowMeta] at the current font scale. */
@Composable
fun largeText(): Boolean = stacksRowMeta(LocalDensity.current.fontScale)

/** The time now, a little stale: enough for "5 分钟前" and for when a hub went out of reach. */
@Composable
fun rememberNow(): Long {
    var now by remember { mutableLongStateOf(System.currentTimeMillis()) }
    LaunchedEffect(Unit) {
        while (true) {
            delay(15_000)
            now = System.currentTimeMillis()
        }
    }
    return now
}

/** What a list shows, and the modifier that watches fingers on it. */
class Steady(val states: List<HubState>, val watch: Modifier)

/**
 * Hands on a list: what it showed when a finger came on it holds while the
 * finger is there, while the list still scrolls and for 1.5 seconds after;
 * then what came meanwhile, in one go (docs/ui-research.md R8).
 */
@Composable
fun rememberSteady(live: List<HubState>, listState: LazyListState): Steady = rememberSteady(live, listState.isScrollInProgress)

/** [rememberSteady] for any list (the wall's grid, the board's columns): [scrolling] whether it moves now. */
@Composable
fun rememberSteady(live: List<HubState>, scrolling: Boolean): Steady {
    var touching by remember { mutableStateOf(false) }
    val latest by rememberUpdatedState(live)
    var held by remember { mutableStateOf<List<HubState>?>(null) }
    val busy = touching || scrolling
    LaunchedEffect(busy) {
        if (busy) {
            if (held == null) held = latest
        } else if (held != null) {
            delay(1_500)
            held = null
        }
    }
    val watch = remember {
        Modifier.pointerInput(Unit) {
            // Watches fingers without taking them: rows and the list still get theirs.
            awaitEachGesture {
                awaitFirstDown(requireUnconsumed = false, pass = PointerEventPass.Initial)
                touching = true
                do {
                    val e = awaitPointerEvent(PointerEventPass.Initial)
                } while (e.changes.any { it.pressed })
                touching = false
            }
        }
    }
    return Steady(held ?: live, watch)
}

/** A tab's top: a large title, a line under it, and the tab's actions. */
@Composable
fun TabHeader(title: String, subtitle: String?, modifier: Modifier = Modifier, actions: @Composable RowScope.() -> Unit = {}) {
    Row(
        modifier.fillMaxWidth().statusBarsPadding().padding(top = Space.l, bottom = Space.xs),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Column(Modifier.weight(1f).padding(start = Space.xs)) {
            Text(title, style = MaterialTheme.typography.displaySmall)
            if (!subtitle.isNullOrBlank()) {
                Text(subtitle, style = MaterialTheme.typography.bodySmall, color = palette.textSecondary, maxLines = 2, overflow = TextOverflow.Ellipsis)
            }
        }
        Row(horizontalArrangement = Arrangement.spacedBy(Space.m), verticalAlignment = Alignment.CenterVertically, content = actions)
    }
}

/** "+": a new session, on the tabs that start one (docs/layout.md §3.5). */
@Composable
fun NewSessionButton(onClick: () -> Unit) = RoundIcon(Icons.Rounded.Add, "新建会话", onClick)

/** What doing a session does now, for its row: what it runs, thinking, or waiting; nothing when its hub is out of reach. */
fun doing(p: Placed): String = when {
    p.stale -> ""
    p.state == SessionState.SESSION_STATE_WORKING ->
        if (p.s.activity_since_ms > 0) activityLabel(p.s.activity_kind, p.s.activity) else "思考中"
    p.waiting -> "待唤醒"
    else -> ""
}

/**
 * A row's second line (docs/layout.md §3.1): "项目 · agent · 电脑 · 正在做什么"; without the project or the
 * machine where the page or the group's title says it already (docs/ui-guidelines.md 0.4).
 */
fun rowLine(p: Placed, showProject: Boolean = true, showMachine: Boolean = true): String =
    listOf(if (showProject) p.project else "", agentLabel(p.s.agent), if (showMachine) p.machine else "", doing(p))
        .filter { it.isNotBlank() }.joinToString(" · ")

/**
 * A session in a list: its avatar, its title with the time and the state's
 * dot on the right, and where it is and what it does under it. Only "needs
 * you" is spelled out; unread makes the title bold and shows its last words.
 * quiet: drawn softer (waiting ones on the 现在 tab). A long press changes
 * its avatar, where its hub lets this device (docs/layout.md §5).
 */
@OptIn(ExperimentalFoundationApi::class)
@Composable
fun SessionRow(
    p: Placed, now: Long, first: Boolean, last: Boolean, selected: Boolean = false, showProject: Boolean = true,
    quiet: Boolean = false, modifier: Modifier = Modifier,
    // Under a group title that says it already: the machine, 需要你 (docs/ui-guidelines.md 0.4).
    showMachine: Boolean = true, showNeedsYou: Boolean = true,
    onClick: () -> Unit,
) {
    val pal = palette
    val s = p.s
    val state = p.state
    val avatars = LocalAvatarActions.current
    val changeAvatar = avatars?.takeIf { p.hubId in LocalAvatarLook.current.editable }?.let { a -> { a.changeEmoji(p.hubId, p.key) } }
    val rename = avatars?.takeIf { p.hubId in LocalAvatarLook.current.nameable }?.let { a -> { a.rename(p.hubId, p.key) } }
    val hasMenu = changeAvatar != null || rename != null
    var menu by remember { mutableStateOf(false) }
    Column(
        modifier.fillMaxWidth().cardSlice(first, last, if (selected) pal.pressed else pal.card)
            .combinedClickable(
                onClickLabel = "打开会话", onLongClickLabel = if (hasMenu) "会话操作" else null,
                onLongClick = if (hasMenu) ({ menu = true }) else null, onClick = onClick,
            )
            // The dot's colour, in words (docs/ui-guidelines.md 4.3, 10.2).
            .semantics { stateDescription = stateLabel(state) },
    ) {
        if (!first) Hairline(start = RowTextStart)
        Row(Modifier.padding(horizontal = RowPadH, vertical = Space.l), verticalAlignment = Alignment.Top) {
            Box(Modifier.width(AvatarColumn)) {
                SessionFace(p.hubId, s, p.project, if (quiet) 34.dp else 40.dp)
                if (hasMenu) {
                    DropdownMenu(menu, onDismissRequest = { menu = false }) {
                        if (changeAvatar != null) DropdownMenuItem(
                            text = { Text("换头像") }, leadingIcon = { Icon(Icons.Rounded.Face, null) },
                            onClick = { menu = false; changeAvatar() },
                        )
                        if (rename != null) DropdownMenuItem(
                            text = { Text("改名字") }, leadingIcon = { Icon(Icons.Rounded.DriveFileRenameOutline, null) },
                            onClick = { menu = false; rename() },
                        )
                    }
                }
            }
            Spacer(Modifier.width(Space.l))
            val large = largeText()
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(Space.xxs)) {
                Row(verticalAlignment = Alignment.CenterVertically) {
                    // One weight for every title: Chinese shows no step between 600 and 700; the state says unread (3.2).
                    val dim = quiet || state == SessionState.SESSION_STATE_OFFLINE || p.stale
                    Text(
                        s.displayTitle(), style = MaterialTheme.typography.titleSmall,
                        color = if (dim) pal.textSecondary else pal.text,
                        maxLines = if (large) 2 else 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f),
                    )
                    if (!large) {
                        Spacer(Modifier.width(Space.m))
                        Text(ago(s.updated_at_ms, now), style = MaterialTheme.typography.labelSmall, color = pal.textSecondary, maxLines = 1)
                        Spacer(Modifier.width(Space.s))
                        StateDot(state, 8.dp)
                    }
                }
                MetaLine(large, Space.s) {
                    if (large) {
                        StateDot(state, 8.dp)
                        Text(ago(s.updated_at_ms, now), style = MaterialTheme.typography.labelSmall, color = pal.textSecondary, maxLines = 1)
                    }
                    if (state == SessionState.SESSION_STATE_NEEDS_YOU && showNeedsYou) {
                        Text(
                            "等你" + if (s.pending_interactions > 1) " ${s.pending_interactions}" else "",
                            style = MaterialTheme.typography.labelMedium, color = StatePalette.needsYou.text(), maxLines = 1,
                        )
                    }
                    // Being written on some device (docs/architecture.md §8.6).
                    if (!s.draft?.text.isNullOrEmpty()) {
                        Text("草稿", style = MaterialTheme.typography.labelSmall, color = pal.ink, fontWeight = FontWeight.SemiBold, maxLines = 1)
                    }
                    Text(
                        rowLine(p, showProject, showMachine), style = MaterialTheme.typography.labelSmall, color = pal.textSecondary,
                        // Wrapping, it takes a line of its own rather than a share of one.
                        maxLines = if (large) 2 else 1, overflow = TextOverflow.Ellipsis, modifier = if (large) Modifier else Modifier.weight(1f, fill = false),
                    )
                }
                // Done and not seen: how it ended.
                if (state == SessionState.SESSION_STATE_UNREAD && s.last_text.isNotBlank()) {
                    Text(preview(s.last_text), style = MaterialTheme.typography.bodySmall, color = pal.textSecondary, maxLines = 2, overflow = TextOverflow.Ellipsis)
                }
            }
        }
    }
}

/**
 * A row's second line: side by side; at accessibility sizes the parts wrap whole onto further lines
 * rather than squeeze one another (docs/ui-guidelines.md 3.5).
 */
@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun MetaLine(large: Boolean, gap: Dp, content: @Composable RowScope.() -> Unit) {
    if (large) {
        FlowRow(
            horizontalArrangement = Arrangement.spacedBy(gap), verticalArrangement = Arrangement.spacedBy(Space.xxs),
            itemVerticalAlignment = Alignment.CenterVertically,
        ) { content() }
    } else {
        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(gap)) { content() }
    }
}

/** How many need you, work, wait unread: a dot and a number each, in the state's colours; none for 0. */
@Composable
fun StateCounts(needsYou: Int, working: Int, unread: Int) {
    // Nothing at all, so that what stands beside it keeps no gap for it.
    if (needsYou <= 0 && working <= 0 && unread <= 0) return
    // Coloured numbers, read out in words (docs/ui-guidelines.md 4.3).
    Row(
        Modifier.clearAndSetSemantics { contentDescription = stateCounts(needsYou, working, unread) },
        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Space.m),
    ) {
        for ((n, tone) in listOf(needsYou to StatePalette.needsYou, working to StatePalette.working, unread to StatePalette.unread)) {
            if (n <= 0) continue
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Space.xs)) {
                Box(Modifier.size(7.dp).clip(CircleShape).background(tone.dot))
                Text("$n", style = MaterialTheme.typography.labelSmall, color = tone.text(), fontWeight = FontWeight.SemiBold)
            }
        }
    }
}

/**
 * A project in a list (docs/layout.md §3.2): its tile, its name and when
 * something last happened; under it how many need you, work, wait unread,
 * the machines it is on and how many sessions it has. A long press pins it.
 */
@OptIn(ExperimentalFoundationApi::class)
@Composable
fun ProjectRow(
    project: Project, now: Long, first: Boolean, last: Boolean, pinned: Boolean, modifier: Modifier = Modifier,
    selected: Boolean = false, showMachines: Boolean = true, onPin: (() -> Unit)? = null, onClick: () -> Unit,
) {
    val pal = palette
    var menu by remember { mutableStateOf(false) }
    Column(
        modifier.fillMaxWidth().cardSlice(first, last, if (selected) pal.pressed else pal.card)
            .combinedClickable(
                onClickLabel = "打开项目", onLongClickLabel = onPin?.let { if (pinned) "取消置顶" else "置顶" },
                onLongClick = onPin?.let { { menu = true } }, onClick = onClick,
            ),
    ) {
        if (!first) Hairline(start = RowTextStart)
        Row(Modifier.padding(horizontal = RowPadH, vertical = Space.l), verticalAlignment = Alignment.CenterVertically) {
            Box(Modifier.width(AvatarColumn)) { ProjectAvatar(project.name, project.face, 40.dp) }
            Spacer(Modifier.width(Space.l))
            val large = largeText()
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(Space.xxs)) {
                Row(verticalAlignment = Alignment.CenterVertically) {
                    Row(Modifier.weight(1f), verticalAlignment = Alignment.CenterVertically) {
                        Text(project.name, style = MaterialTheme.typography.titleSmall, maxLines = if (large) 2 else 1, overflow = TextOverflow.Ellipsis,
                            modifier = Modifier.weight(1f, fill = false))
                        if (pinned) {
                            Spacer(Modifier.width(Space.xs))
                            Icon(Icons.Rounded.PushPin, "已置顶", tint = pal.textTertiary, modifier = Modifier.size(13.dp))
                        }
                    }
                    if (!large) {
                        Spacer(Modifier.width(Space.m))
                        Text(ago(project.lastActive, now), style = MaterialTheme.typography.labelSmall, color = pal.textSecondary, maxLines = 1)
                    }
                }
                MetaLine(large, Space.m) {
                    if (large) Text(ago(project.lastActive, now), style = MaterialTheme.typography.labelSmall, color = pal.textSecondary, maxLines = 1)
                    StateCounts(project.needsYou, project.working, project.unread)
                    Text(
                        ((if (showMachines) project.machines else emptyList()) + "${project.sessions.size} 个会话").joinToString(" · "),
                        style = MaterialTheme.typography.labelSmall, color = pal.textSecondary, maxLines = if (large) 2 else 1,
                        overflow = TextOverflow.Ellipsis, modifier = if (large) Modifier else Modifier.weight(1f, fill = false),
                    )
                }
            }
            Box {
                Icon(Icons.AutoMirrored.Rounded.KeyboardArrowRight, null, tint = pal.textTertiary, modifier = Modifier.size(20.dp))
                if (onPin != null) {
                    DropdownMenu(menu, onDismissRequest = { menu = false }) {
                        DropdownMenuItem(
                            text = { Text(if (pinned) "取消置顶" else "置顶") }, leadingIcon = { Icon(Icons.Rounded.PushPin, null) },
                            onClick = { menu = false; onPin() },
                        )
                    }
                }
            }
        }
    }
}

/**
 * A plain row in a card: an icon, a title, maybe a value on the right; tappable. A [subtitle] goes under
 * the title, one line, for what may be too long beside it (a version).
 */
@Composable
fun ActionRow(
    icon: ImageVector, title: String, first: Boolean, last: Boolean, modifier: Modifier = Modifier,
    detail: String? = null, tint: Color? = null, subtitle: String? = null, onClick: () -> Unit,
) {
    val p = palette
    Column(modifier.fillMaxWidth().cardSlice(first, last, p.card).clickable(onClick = onClick)) {
        if (!first) Hairline(start = RowPadH + 32.dp)
        Row(
            Modifier.padding(horizontal = RowPadH, vertical = if (subtitle != null) Space.m else 0.dp).heightIn(min = 48.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Icon(icon, null, tint = tint ?: p.textSecondary, modifier = Modifier.size(20.dp))
            Spacer(Modifier.width(Space.l))
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                Text(title, style = MaterialTheme.typography.bodyLarge, maxLines = 1, overflow = TextOverflow.Ellipsis)
                if (subtitle != null) {
                    Text(subtitle, style = MaterialTheme.typography.labelSmall, color = p.textSecondary, maxLines = 1, overflow = TextOverflow.Ellipsis)
                }
            }
            if (detail != null) Text(detail, style = MaterialTheme.typography.labelSmall, color = p.textSecondary, maxLines = 1)
        }
    }
}

/** A line that leads somewhere else: quiet text and a chevron. */
@Composable
fun LinkLine(text: String, modifier: Modifier = Modifier, color: Color? = null, onClick: () -> Unit) {
    val p = palette
    Row(
        modifier.fillMaxWidth().clip(RoundedCornerShape(12.dp)).clickable(onClick = onClick).padding(horizontal = Space.xs, vertical = Space.l),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Text(text, style = MaterialTheme.typography.bodySmall, color = color ?: p.textSecondary, modifier = Modifier.weight(1f, fill = false))
        Icon(Icons.AutoMirrored.Rounded.KeyboardArrowRight, null, tint = color ?: p.textTertiary, modifier = Modifier.size(16.dp))
    }
}

/** What needs doing about a hub that turned this device away. One merely out of reach says so elsewhere (F16). */
fun hubBanner(h: HubState): String? {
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

/** What needs doing about a hub, as a warning line (docs/ui-guidelines.md 4.6, 5.10). */
@Composable
fun Banner(text: String, modifier: Modifier = Modifier) {
    NoticeLine(text, NoticeKind.WARNING, modifier.padding(top = Space.m))
}

/** A hub's connection, as a few words and how its dot looks. */
enum class HubLight { CONNECTED, CONNECTING, AWAY, REJECTED }

/**
 * A hub's connection, as a dot and a few words: connected, connecting, out
 * of reach (with when the cache is from), turned away (docs/ui-polish.md §4, F16).
 */
fun hubStatus(h: HubState, now: Long): Pair<HubLight, String> = when (h.status) {
    is LinkStatus.Online -> HubLight.CONNECTED to when (val tr = h.transport) {
        is SpaceTransport.Relay -> "已连接 · ${tr.contentDescription}"
        SpaceTransport.Direct -> "已连接"
    }
    is LinkStatus.Rejected -> HubLight.REJECTED to "被 Firelink 拒绝了"
    is LinkStatus.Offline -> if (h.stale(now)) {
        HubLight.AWAY to (if (h.heardAt > 0) "连不上，显示的是 ${cacheTime(h.heardAt, now)} 的缓存" else "连不上")
    } else {
        HubLight.CONNECTING to "正在连接"
    }
    else -> HubLight.CONNECTING to "正在连接"
}

/**
 * The dot of a hub's connection: plain greys and ink, the words say which; only turned away is red, as an
 * error. Never a session state's colours (docs/ui-guidelines.md 4.3).
 */
@Composable
fun HubLight.color(): Color = when (this) {
    HubLight.CONNECTED -> palette.text
    HubLight.CONNECTING -> palette.textSecondary
    HubLight.AWAY -> palette.textTertiary
    HubLight.REJECTED -> palette.danger
}

/** When a cache is from: the time today, else the date too. */
fun cacheTime(ms: Long, now: Long): String = app.bonfire.data.formatCacheTime(ms, now)

/** The search field. */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun SearchField(query: String, placeholder: String, modifier: Modifier = Modifier, onQuery: (String) -> Unit) {
    val p = palette
    SearchBarDefaults.InputField(
        query = query, onQueryChange = onQuery, onSearch = {}, expanded = false, onExpandedChange = {},
        placeholder = { Text(placeholder, maxLines = 1, overflow = TextOverflow.Ellipsis) },
        leadingIcon = { Icon(Icons.Rounded.Search, null) },
        trailingIcon = { if (query.isNotEmpty()) IconButton({ onQuery("") }) { Icon(Icons.Rounded.Close, "清除搜索") } },
        colors = SearchBarDefaults.inputFieldColors(focusedContainerColor = p.card, unfocusedContainerColor = p.card),
        modifier = modifier.fillMaxWidth().padding(top = Space.s, bottom = Space.s).clip(CircleShape),
    )
}

/** A session a search finds: by its words, its project, or its machine's name. */
fun matchesQuery(p: Placed, query: String): Boolean {
    val q = query.trim()
    return q.isEmpty() || listOf(p.s.displayTitle(), p.project, p.s.workspace_name, p.s.cwd, p.s.last_text, p.machine)
        .any { it.contains(q, ignoreCase = true) }
}

class SearchAction(val title: String, val icon: ImageVector, val words: List<String>, val run: () -> Unit)

/** The actions a search finds (docs/ui-polish.md U10). */
fun searchActions(
    query: String, states: List<HubState>, onNewSession: ((NewSessionSeed) -> Unit)?, onNotifySettings: () -> Unit, onUpdates: () -> Unit,
    onAddHub: () -> Unit, onAvatars: () -> Unit, onHomeRules: () -> Unit = {},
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
                if (e.status != EnvStatus.ENV_STATUS_ONLINE || !EnvCaps.of(e).start || !states.shows(h, e.machine_id, now)) continue
                val m = h.fleet.machines[e.machine_id]?.name ?: e.machine_id
                val place = if (e.env_id == "native") m else "$m · ${e.env_id}"
                all += SearchAction("在 $place 上新建会话", Icons.Rounded.Computer, listOf(m.lowercase(), e.env_id.lowercase(), "新建")) {
                    onNewSession(NewSessionSeed(hubId = h.account.hubId, machineId = e.machine_id, envId = e.env_id))
                }
            }
        }
    }
    all += SearchAction("通知", Icons.Rounded.Notifications, listOf("通知", "推送", "notify"), onNotifySettings)
    all += SearchAction("头像", Icons.Rounded.Face, listOf("头像", "人设", "emoji", "avatar", "persona"), onAvatars)
    all += SearchAction("首页规则", Icons.Rounded.Rule, listOf("首页", "规则", "归档", "Worker", "rules"), onHomeRules)
    all += SearchAction("检查更新", Icons.Rounded.SystemUpdate, listOf("更新", "版本", "update"), onUpdates)
    all += SearchAction("添加 Firelink", Icons.Rounded.Add, listOf("firelink", "hub", "配对", "添加"), onAddHub)
    return all.filter { a -> q in a.title.lowercase() || a.words.any { q in it || (q.length > 1 && it in q) } }
}

/** Projects pinned on this device (docs/layout.md §3.2), in the order pinned. Later the hub keeps them for every device. */
class Pins(context: Context, hubId: String? = null, migrateLegacy: Boolean = false) {
    private val prefs = context.getSharedPreferences("home", Context.MODE_PRIVATE)
    private val key = if (hubId.isNullOrEmpty()) KEY else "$KEY:$hubId"
    val names = mutableStateListOf<String>().apply {
        if (migrateLegacy && key != KEY && !prefs.contains(key) && prefs.contains(KEY)) {
            val legacy = prefs.getString(KEY, "").orEmpty()
            prefs.edit().putString(key, legacy).remove(KEY).apply()
        }
        addAll(prefs.getString(key, "").orEmpty().split('\n').filter { it.isNotEmpty() })
    }

    operator fun contains(name: String) = name in names

    fun toggle(name: String) {
        if (name in names) names.remove(name) else names.add(name)
        prefs.edit().putString(key, names.joinToString("\n")).apply()
    }

    private companion object {
        const val KEY = "pinnedProjects"
    }
}

@Composable
fun rememberPins(hubId: String? = null, migrateLegacy: Boolean = false): Pins {
    val ctx = LocalContext.current
    return remember(hubId) { Pins(ctx.applicationContext, hubId, migrateLegacy) }
}
