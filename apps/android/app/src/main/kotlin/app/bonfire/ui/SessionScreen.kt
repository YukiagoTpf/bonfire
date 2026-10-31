package app.bonfire.ui

import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.animateColorAsState
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.expandVertically
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.shrinkVertically
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.IntrinsicSize
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.rounded.KeyboardArrowRight
import androidx.compose.material.icons.rounded.ArrowUpward
import androidx.compose.material.icons.rounded.Stop
import androidx.compose.material.icons.rounded.Terminal
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshotFlow
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.PathEffect
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.draw.drawWithContent
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.rotate
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.platform.LocalHapticFeedback
import androidx.compose.ui.text.font.FontStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import app.bonfire.data.HubState
import app.bonfire.data.Hubs
import app.bonfire.data.SendOutcome
import app.bonfire.data.SessionModel
import app.bonfire.data.key
import app.bonfire.ui.theme.Mono
import app.bonfire.ui.theme.Motion
import app.bonfire.ui.theme.Radius
import app.bonfire.ui.theme.Space
import app.bonfire.ui.theme.StatePalette
import app.bonfire.ui.theme.palette
import app.bonfire.ui.theme.text
import app.bonfire.ui.theme.tint
import bonfire.v1.HostStatus
import bonfire.v1.Interaction
import bonfire.v1.Item
import bonfire.v1.ItemKind
import bonfire.v1.SessionRef
import bonfire.v1.SessionState
import bonfire.v1.StepKind
import bonfire.v1.Turn
import bonfire.v1.TurnState
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import java.util.UUID

/** "工具 5 · 思考 1 · 4 分 17 秒" (docs/architecture.md §10). */
fun turnStats(t: Turn, liveMs: Long? = null): String {
    val s = t.stats
    return listOfNotNull(
        s?.tools?.takeIf { it > 0 }?.let { "工具 $it" },
        s?.thinking?.takeIf { it > 0 }?.let { "思考 $it" },
        (liveMs ?: s?.duration_ms)?.takeIf { it > 0 }?.let(::duration),
    ).joinToString(" · ")
}

/** Readable width for the conversation, centred on wide screens. */
private val ReadableWidth = 760.dp

/**
 * A session: its turns, the cards waiting in it, and a box to write to the
 * agent (docs/architecture.md §7.3, §7.4).
 */
@Composable
fun SessionScreen(hubs: Hubs, hub: HubState, key: String, onBack: (() -> Unit)?, onTerminal: (() -> Unit)? = null) {
    val summary = hub.fleet.session(key)
    val link = hubs.link(hub.account.hubId) ?: return
    val scope = rememberCoroutineScope()
    val ref = remember(key) {
        val p = key.split("/", limit = 3)
        SessionRef(machine_id = p[0], env_id = p.getOrElse(1) { "" }, session_id = p.getOrElse(2) { "" })
    }
    val model = remember(hub.account.hubId, key) { SessionModel(link, ref, scope) }
    DisposableEffect(model) {
        model.open()
        onDispose { model.close() }
    }
    val view by model.view.collectAsStateWithLifecycle()
    val cards = hub.fleet.pending.filter { it.session.key() == key }
    val state = summary?.state ?: SessionState.SESSION_STATE_UNKNOWN
    val ended = summary?.host_status == HostStatus.HOST_STATUS_NOT_RUNNING
    val p = palette

    // Seen while it finishes in front of the user (docs/architecture.md §6.4).
    LaunchedEffect(state) {
        if (state == SessionState.SESSION_STATE_UNREAD) model.markSeen()
    }

    Column(Modifier.fillMaxSize().background(p.page).imePadding()) {
        PageHeader(
            title = summary?.displayTitle() ?: ref.session_id,
            onBack = onBack,
            subtitle = {
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Space.s)) {
                    StateDot(state, 7.dp)
                    val loud = state == SessionState.SESSION_STATE_NEEDS_YOU
                    Text(
                        stateLabel(state), style = MaterialTheme.typography.labelSmall,
                        color = if (loud) StatePalette.needsYou.text() else p.textSecondary,
                        fontWeight = if (loud) FontWeight.SemiBold else FontWeight.Normal,
                    )
                    Text(
                        listOfNotNull(summary?.agent?.let(::agentLabel), hub.fleet.machines[ref.machine_id]?.name, summary?.workspace_name)
                            .filter { it.isNotBlank() }.joinToString(" · ", prefix = "· "),
                        style = MaterialTheme.typography.labelSmall, color = p.textSecondary, maxLines = 1, overflow = TextOverflow.Ellipsis,
                    )
                }
            },
            actions = {
                if (onTerminal != null && !ended) RoundIcon(Icons.Rounded.Terminal, "终端", onTerminal)
            },
        )
        Box(Modifier.weight(1f).fillMaxWidth(), contentAlignment = Alignment.TopCenter) {
            TurnList(model, view.turns, view.items, view.liveTail, view.hasEarlier, view.loaded, cards, state, summary?.agent.orEmpty(),
                summary?.queued.orEmpty(), onAnswer = { ix, r -> answerCard(hubs, hub.account.hubId, ix.id, r) })
            view.error?.let {
                Text(
                    it, style = MaterialTheme.typography.bodySmall, color = StatePalette.needsYou.text(),
                    modifier = Modifier.padding(Space.l).clip(RoundedCornerShape(Radius.control))
                        .background(StatePalette.needsYou.tint()).padding(horizontal = Space.l, vertical = Space.m),
                )
            }
        }
        Composer(model, working = state == SessionState.SESSION_STATE_WORKING, ended = ended)
    }
}

@Composable
private fun TurnList(
    model: SessionModel,
    turns: List<Turn>,
    items: Map<Long, Item>,
    liveTail: String,
    hasEarlier: Boolean,
    loaded: Boolean,
    cards: List<Interaction>,
    state: SessionState,
    agent: String,
    queued: List<String>,
    onAnswer: suspend (Interaction, bonfire.v1.Resolution) -> String?,
) {
    val scope = rememberCoroutineScope()
    val listState = rememberLazyListState()
    val open = remember { mutableStateMapOf<String, Boolean>() }
    val live = liveTail.isNotBlank() && state == SessionState.SESSION_STATE_WORKING
    // Follow new content while the user is at the bottom: the list keeps its
    // first visible item in place, so anything added below it would stay
    // out of view.
    var follow by remember { mutableStateOf(true) }
    LaunchedEffect(listState) {
        snapshotFlow { listState.isScrollInProgress }.collect { moving ->
            if (!moving) follow = listState.firstVisibleItemIndex == 0 && listState.firstVisibleItemScrollOffset < 48
        }
    }
    val bottom = cards.lastOrNull()?.id ?: queued.lastOrNull()?.let { "q${queued.size}" } ?: if (live) "live" else turns.lastOrNull()?.turn_id
    LaunchedEffect(bottom) { if (follow) listState.scrollToItem(0) }
    // Newest at the bottom: the list is reversed, so index 0 is the bottom.
    LazyColumn(
        state = listState, reverseLayout = true,
        modifier = Modifier.widthIn(max = ReadableWidth).fillMaxSize(),
        contentPadding = PaddingValues(horizontal = Space.xl, vertical = Space.l),
        verticalArrangement = Arrangement.spacedBy(Space.xl, Alignment.Bottom),
    ) {
        items(cards.reversed(), key = { "ix-" + it.id }) { ix ->
            Box(Modifier.animateItem(fadeInSpec = Motion.smooth(), placementSpec = Motion.smooth(), fadeOutSpec = Motion.snappy())) {
                InteractionPanel(ix, agent) { r -> onAnswer(ix, r) }
            }
        }
        // Typed while it works: waiting in the agent's queue (docs/protocol.md §6.5).
        items(queued.reversed().withIndex().toList(), key = { "q-" + it.index }) { (_, q) ->
            Bubble(q, note = "排队中", modifier = Modifier.animateItem())
        }
        if (live) {
            item(key = "live") {
                Text(
                    liveTail, style = MaterialTheme.typography.bodyMedium, color = palette.textSecondary,
                    maxLines = 12, overflow = TextOverflow.Ellipsis, modifier = Modifier.animateItem(),
                )
            }
        }
        items(turns.reversed(), key = { "t-" + it.turn_id }) { t ->
            TurnView(t, items, open[t.turn_id] == true) {
                val now = open[t.turn_id] != true
                open[t.turn_id] = now
                if (now) scope.launch { model.loadItems(t) }
            }
        }
        item(key = "top") {
            when {
                !loaded -> Box(Modifier.fillMaxWidth().padding(Space.xxl), contentAlignment = Alignment.Center) {
                    CircularProgressIndicator(Modifier.size(24.dp), strokeWidth = 2.dp, color = palette.textTertiary)
                }
                hasEarlier && turns.isNotEmpty() -> {
                    LaunchedEffect(turns.firstOrNull()?.turn_id) { model.loadEarlier() }
                    Box(Modifier.fillMaxWidth().padding(Space.m), contentAlignment = Alignment.Center) {
                        CircularProgressIndicator(Modifier.size(18.dp), strokeWidth = 2.dp, color = palette.textTertiary)
                    }
                }
                turns.isEmpty() -> Text("还没有对话", style = MaterialTheme.typography.bodyMedium, color = palette.textTertiary)
            }
        }
    }
}

/** One turn: what you said, one line for the work, the answer. */
@Composable
private fun TurnView(t: Turn, items: Map<Long, Item>, expanded: Boolean, onToggle: () -> Unit) {
    val p = palette
    Column(verticalArrangement = Arrangement.spacedBy(Space.m + Space.xxs)) {
        if (t.prompt.isNotBlank()) Bubble(t.prompt)
        val running = t.state == TurnState.TURN_STATE_RUNNING
        if (running || t.steps.size > 1 || t.steps.any { it.kind != StepKind.STEP_KIND_TEXT }) {
            WorkLine(t, running, expanded, onToggle)
        }
        AnimatedVisibility(
            expanded,
            enter = expandVertically(Motion.smooth()) + fadeIn(Motion.smooth()),
            exit = shrinkVertically(Motion.smooth()) + fadeOut(Motion.snappy()),
        ) {
            // The steps along a thin rule.
            Row(Modifier.height(IntrinsicSize.Min).padding(start = Space.xs)) {
                Box(Modifier.width(2.dp).fillMaxHeight().clip(CircleShape).background(p.separator))
                Column(Modifier.padding(start = Space.l), verticalArrangement = Arrangement.spacedBy(Space.m)) {
                    val inTurn = (t.seq_from..t.seq_to).mapNotNull { items[it] }
                    if (inTurn.isEmpty()) CircularProgressIndicator(Modifier.size(16.dp), strokeWidth = 2.dp, color = p.textTertiary)
                    for (it in inTurn) ItemView(it)
                    Text(
                        "收起", style = MaterialTheme.typography.labelSmall, color = p.textTertiary,
                        modifier = Modifier.clip(RoundedCornerShape(Radius.badge)).clickable(onClick = onToggle).padding(vertical = Space.xs),
                    )
                }
            }
        }
        // Sent while it worked and taken in midway.
        for (text in t.interjections) Bubble(text, note = "中途补充")
        if (t.state == TurnState.TURN_STATE_INTERRUPTED) {
            Tag("被中断", color = StatePalette.needsYou.text(), fill = StatePalette.needsYou.tint())
        }
        if (t.answer.isNotBlank()) {
            SelectionContainer { MarkdownText(t.answer) }
        }
    }
}

/**
 * What you said, on the right. A note under it says when it is not a plain
 * prompt: still queued (dashed and faint), or taken in mid-turn.
 */
@Composable
private fun Bubble(text: String, note: String? = null, modifier: Modifier = Modifier) {
    val p = palette
    val waiting = note == "排队中"
    Column(modifier.fillMaxWidth().padding(start = 48.dp), horizontalAlignment = Alignment.End, verticalArrangement = Arrangement.spacedBy(Space.xs)) {
        SelectionContainer {
            Text(
                text, style = MaterialTheme.typography.bodyLarge, maxLines = 30, overflow = TextOverflow.Ellipsis,
                modifier = Modifier.alpha(if (waiting) 0.7f else 1f).clip(RoundedCornerShape(Radius.bubble)).background(p.bubble)
                    .then(if (waiting) Modifier.dashedBorder(p.textTertiary, Radius.bubble) else Modifier)
                    .padding(horizontal = 14.dp, vertical = 10.dp),
            )
        }
        if (note != null) Text(note, style = MaterialTheme.typography.labelSmall, color = p.textSecondary)
    }
}

/** A dashed outline, for things not settled yet. */
private fun Modifier.dashedBorder(color: Color, radius: Dp): Modifier = drawWithContent {
    drawContent()
    val r = radius.toPx()
    drawRoundRect(
        color, style = Stroke(1.dp.toPx(), pathEffect = PathEffect.dashPathEffect(floatArrayOf(4.dp.toPx(), 3.dp.toPx()))),
        cornerRadius = CornerRadius(r, r),
    )
}

/** "工具 5 · 思考 1 · 4 分 17 秒 ›", with a live clock while it runs. */
@Composable
private fun WorkLine(t: Turn, running: Boolean, expanded: Boolean, onToggle: () -> Unit) {
    val p = palette
    var now by remember { mutableLongStateOf(System.currentTimeMillis()) }
    if (running) {
        LaunchedEffect(t.turn_id) {
            while (true) {
                now = System.currentTimeMillis()
                delay(1_000)
            }
        }
    }
    val turn by animateFloatAsState(if (expanded) 90f else 0f, Motion.snappy(), label = "chevron")
    Row(
        Modifier.clip(RoundedCornerShape(Radius.badge)).clickable(onClick = onToggle).padding(vertical = Space.xs, horizontal = Space.xxs),
        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Space.s),
    ) {
        if (running) {
            CircularProgressIndicator(Modifier.size(12.dp), strokeWidth = 1.5.dp, color = StatePalette.working.dot)
        }
        val live = if (running && t.started_at_ms > 0) now - t.started_at_ms else null
        Text(
            listOfNotNull(if (running) "工作中" else null, turnStats(t, live).ifBlank { null }).joinToString(" · "),
            style = MaterialTheme.typography.labelSmall, color = p.textSecondary,
        )
        Icon(Icons.AutoMirrored.Rounded.KeyboardArrowRight, null, tint = p.textTertiary, modifier = Modifier.size(16.dp).rotate(turn))
    }
}

/** One transcript item inside an opened turn. */
@Composable
private fun ItemView(it: Item) {
    val p = palette
    val muted = p.textSecondary
    when (it.kind) {
        ItemKind.ITEM_KIND_TEXT -> if (it.role == bonfire.v1.Role.ROLE_USER) {
            Text("你：" + it.text, style = MaterialTheme.typography.bodySmall, maxLines = 6, overflow = TextOverflow.Ellipsis)
        } else {
            Text(it.text, style = MaterialTheme.typography.bodySmall, maxLines = 12, overflow = TextOverflow.Ellipsis)
        }
        ItemKind.ITEM_KIND_THINKING -> Text(it.text.ifBlank { "（思考）" }, style = MaterialTheme.typography.bodySmall,
            fontStyle = FontStyle.Italic, color = muted, maxLines = 6, overflow = TextOverflow.Ellipsis)
        ItemKind.ITEM_KIND_TOOL_USE -> Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
            Text(it.tool_name, style = MaterialTheme.typography.labelMedium, color = p.text)
            if (it.tool_input.isNotBlank()) {
                Text(it.tool_input, style = Mono, color = muted, maxLines = 4, overflow = TextOverflow.Ellipsis)
            }
        }
        ItemKind.ITEM_KIND_TOOL_RESULT -> if (it.text.isNotBlank()) {
            Text(
                it.text, style = Mono, color = if (it.is_error) StatePalette.needsYou.text() else muted,
                maxLines = 8, overflow = TextOverflow.Ellipsis,
                modifier = Modifier.fillMaxWidth().clip(RoundedCornerShape(Radius.control)).background(p.well).padding(Space.m),
            )
        }
        ItemKind.ITEM_KIND_NOTICE -> Text(noticeLabel(it.notice_kind) + if (it.text.isNotBlank()) "：" + it.text else "",
            style = MaterialTheme.typography.labelSmall, color = muted, maxLines = 3, overflow = TextOverflow.Ellipsis)
        ItemKind.ITEM_KIND_IMAGE -> Text("（图片）", style = MaterialTheme.typography.labelSmall, color = muted)
        else -> {}
    }
}

private fun noticeLabel(kind: String) = when (kind) {
    "interrupted" -> "被中断"
    "compacted" -> "上下文已压缩"
    "task_notification" -> "后台任务"
    "api_error" -> "API 出错"
    "local_command" -> "本地命令"
    "away_summary" -> "离开期间"
    else -> kind
}

/**
 * The box to write to the agent, with the refusals explained. The round key
 * sends; with nothing typed while the agent works it stops the agent.
 */
@Composable
private fun Composer(model: SessionModel, working: Boolean, ended: Boolean) {
    val p = palette
    val scope = rememberCoroutineScope()
    val haptics = LocalHapticFeedback.current
    var text by rememberSaveable { mutableStateOf("") }
    var sending by remember { mutableStateOf(false) }
    var note by remember { mutableStateOf<String?>(null) }
    var draft by remember { mutableStateOf<Pair<String, String>?>(null) } // draft, clearable
    var msgId by remember { mutableStateOf(UUID.randomUUID().toString()) }

    fun send(clear: String = "") {
        sending = true
        note = null
        scope.launch {
            when (val r = model.send(text, msgId, clear)) {
                SendOutcome.Sent -> {
                    text = ""
                    msgId = UUID.randomUUID().toString()
                    haptics.performHapticFeedback(HapticFeedbackType.Confirm)
                }
                is SendOutcome.Refused -> {
                    if (r.refusal.clearable.isNotEmpty()) draft = r.refusal.draft to r.refusal.clearable
                    note = r.message + if (r.refusal.draft.isNotEmpty() && r.refusal.clearable.isEmpty()) "：「${r.refusal.draft}」" else ""
                    haptics.performHapticFeedback(HapticFeedbackType.Reject)
                }
                is SendOutcome.Failed -> {
                    note = r.message
                    if (r.maybeSent) msgId = UUID.randomUUID().toString()
                    haptics.performHapticFeedback(HapticFeedbackType.Reject)
                }
            }
            sending = false
        }
    }

    val stop = working && text.isBlank()
    val canSend = !sending && text.isNotBlank()
    val keyColor by animateColorAsState(if (stop) StatePalette.needsYou.dot else p.ink, Motion.snappy(), label = "key")
    val keyAlpha by animateFloatAsState(if (stop || canSend || sending) 1f else 0.18f, Motion.snappy(), label = "keyAlpha")

    Column(Modifier.fillMaxWidth().navigationBarsPadding().padding(start = Space.l, end = Space.l, top = Space.xs, bottom = Space.m)) {
        AnimatedVisibility(note != null, enter = expandVertically(Motion.snappy()) + fadeIn(), exit = shrinkVertically(Motion.snappy()) + fadeOut()) {
            Text(
                note.orEmpty(), style = MaterialTheme.typography.bodySmall, color = StatePalette.needsYou.text(),
                modifier = Modifier.padding(start = Space.l, bottom = Space.s),
            )
        }
        Row(
            Modifier.widthIn(max = ReadableWidth).fillMaxWidth().align(Alignment.CenterHorizontally),
            verticalAlignment = Alignment.Bottom, horizontalArrangement = Arrangement.spacedBy(Space.m),
        ) {
            Box(
                Modifier.weight(1f).heightIn(min = 44.dp).clip(RoundedCornerShape(Radius.panel)).background(p.card)
                    .padding(horizontal = Space.xl, vertical = 10.dp),
                contentAlignment = Alignment.CenterStart,
            ) {
                if (text.isEmpty()) {
                    Text(
                        if (ended) "发消息会在电脑上恢复这个会话" else "发给 agent",
                        style = MaterialTheme.typography.bodyLarge, color = p.textTertiary, maxLines = 1, overflow = TextOverflow.Ellipsis,
                    )
                }
                BasicTextField(
                    value = text, onValueChange = { text = it }, enabled = !sending,
                    textStyle = MaterialTheme.typography.bodyLarge.copy(color = p.text),
                    cursorBrush = SolidColor(p.text), maxLines = 8,
                    modifier = Modifier.fillMaxWidth().heightIn(max = 180.dp),
                )
            }
            Box(
                Modifier.size(44.dp).alpha(keyAlpha).clip(CircleShape).background(keyColor)
                    .clickable(enabled = stop || canSend) {
                        if (stop) {
                            haptics.performHapticFeedback(HapticFeedbackType.LongPress)
                            scope.launch { model.interrupt() }
                        } else {
                            send()
                        }
                    },
                contentAlignment = Alignment.Center,
            ) {
                when {
                    sending -> CircularProgressIndicator(Modifier.size(18.dp), strokeWidth = 2.dp, color = p.onInk)
                    stop -> Icon(Icons.Rounded.Stop, "中断", tint = Color.White, modifier = Modifier.size(22.dp))
                    else -> Icon(Icons.Rounded.ArrowUpward, "发送", tint = p.onInk, modifier = Modifier.size(22.dp))
                }
            }
        }
        Spacer(Modifier.height(Space.xxs))
    }

    draft?.let { (d, clearable) ->
        AlertDialog(
            onDismissRequest = { draft = null },
            title = { Text("电脑上有没发出去的字") },
            text = {
                Column(Modifier.verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(Space.m)) {
                    Text("输入框里现在是：")
                    Text(d, style = Mono, modifier = Modifier.fillMaxWidth().clip(RoundedCornerShape(Radius.control)).background(p.well).padding(Space.m))
                    Text("清空它再发你的消息？")
                }
            },
            confirmButton = { TextButton(onClick = { draft = null; send(clearable) }) { Text("清空并发送") } },
            dismissButton = { TextButton(onClick = { draft = null }) { Text("取消") } },
        )
    }
}
