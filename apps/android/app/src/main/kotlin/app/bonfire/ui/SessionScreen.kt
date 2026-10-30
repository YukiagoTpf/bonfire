package app.bonfire.ui

import androidx.compose.animation.AnimatedVisibility
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.ArrowBack
import androidx.compose.material.icons.automirrored.filled.Send
import androidx.compose.material.icons.filled.Stop
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Scaffold
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TopAppBar
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshotFlow
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontStyle
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import app.bonfire.data.HubState
import app.bonfire.data.Hubs
import app.bonfire.data.SendOutcome
import app.bonfire.data.SessionModel
import app.bonfire.data.key
import bonfire.v1.Interaction
import bonfire.v1.Item
import bonfire.v1.ItemKind
import bonfire.v1.SessionRef
import bonfire.v1.SessionState
import bonfire.v1.StepKind
import bonfire.v1.Turn
import bonfire.v1.TurnState
import com.mikepenz.markdown.m3.Markdown
import kotlinx.coroutines.launch
import java.util.UUID

/** "工具 5 · 思考 1 · 4 分 17 秒" (docs/architecture.md §10). */
fun turnStats(t: Turn): String {
    val s = t.stats ?: return ""
    return listOfNotNull(
        if (s.tools > 0) "工具 ${s.tools}" else null,
        if (s.thinking > 0) "思考 ${s.thinking}" else null,
        if (s.duration_ms > 0) duration(s.duration_ms) else null,
    ).joinToString(" · ")
}

/**
 * A session: its turns, the cards waiting in it, and a box to write to the
 * agent (docs/architecture.md §7.3, §7.4).
 */
@OptIn(ExperimentalMaterial3Api::class)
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

    // Seen while it finishes in front of the user (docs/architecture.md §6.4).
    LaunchedEffect(state) {
        if (state == SessionState.SESSION_STATE_UNREAD) model.markSeen()
    }

    Scaffold(
        topBar = {
            TopAppBar(
                navigationIcon = {
                    if (onBack != null) IconButton(onClick = onBack) { Icon(Icons.AutoMirrored.Filled.ArrowBack, "返回") }
                },
                title = {
                    Column {
                        Text(summary?.displayTitle() ?: ref.session_id, maxLines = 1, overflow = TextOverflow.Ellipsis)
                        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                            StateDot(state, 8)
                            Text(
                                listOfNotNull(stateLabel(state), summary?.agent?.let(::agentLabel), hub.fleet.machines[ref.machine_id]?.name, summary?.workspace_name)
                                    .filter { it.isNotBlank() }.joinToString(" · "),
                                style = MaterialTheme.typography.labelMedium, color = MaterialTheme.colorScheme.onSurfaceVariant, maxLines = 1,
                            )
                        }
                    }
                },
                actions = {
                    if (state == SessionState.SESSION_STATE_WORKING || state == SessionState.SESSION_STATE_NEEDS_YOU) {
                        IconButton(onClick = { scope.launch { model.interrupt() } }) { Icon(Icons.Default.Stop, "中断") }
                    }
                    if (onTerminal != null) TextButton(onClick = onTerminal) { Text("终端") }
                },
            )
        },
        bottomBar = {
            Column(Modifier.imePadding().navigationBarsPadding()) {
                MessageBox(model, enabled = summary?.state != SessionState.SESSION_STATE_OFFLINE)
            }
        },
    ) { pad ->
        Box(Modifier.fillMaxSize().padding(pad), contentAlignment = Alignment.TopCenter) {
            TurnList(model, view.turns, view.items, view.liveTail, view.hasEarlier, view.loaded, cards, state,
                onAnswer = { ix, r -> answerCard(hubs, hub.account.hubId, ix.id, r) })
            view.error?.let {
                Text(it, color = MaterialTheme.colorScheme.error, modifier = Modifier.padding(16.dp))
            }
        }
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
    val bottom = cards.lastOrNull()?.id ?: if (live) "live" else turns.lastOrNull()?.turn_id
    LaunchedEffect(bottom) { if (follow) listState.scrollToItem(0) }
    // Newest at the bottom: the list is reversed, so index 0 is the bottom.
    LazyColumn(
        state = listState, reverseLayout = true,
        modifier = Modifier.widthIn(max = 840.dp).fillMaxSize(),
        contentPadding = PaddingValues(12.dp), verticalArrangement = Arrangement.spacedBy(12.dp, Alignment.Bottom),
    ) {
        items(cards.reversed(), key = { "ix-" + it.id }) { ix -> InteractionPanel(ix) { r -> onAnswer(ix, r) } }
        if (live) {
            item(key = "live") {
                Text(liveTail, style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurfaceVariant,
                    maxLines = 12, overflow = TextOverflow.Ellipsis)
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
                !loaded -> Box(Modifier.fillMaxWidth(), contentAlignment = Alignment.Center) { CircularProgressIndicator() }
                hasEarlier && turns.isNotEmpty() -> {
                    LaunchedEffect(turns.firstOrNull()?.turn_id) { model.loadEarlier() }
                    Box(Modifier.fillMaxWidth(), contentAlignment = Alignment.Center) { CircularProgressIndicator(Modifier.padding(8.dp)) }
                }
                turns.isEmpty() -> Text("还没有对话", color = MaterialTheme.colorScheme.onSurfaceVariant)
            }
        }
    }
}

/** One turn: what the user said, a folded line of steps, the answer. */
@Composable
private fun TurnView(t: Turn, items: Map<Long, Item>, expanded: Boolean, onToggle: () -> Unit) {
    Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
        if (t.prompt.isNotBlank()) {
            Box(Modifier.fillMaxWidth(), contentAlignment = Alignment.CenterEnd) {
                Surface(
                    color = MaterialTheme.colorScheme.primaryContainer, shape = RoundedCornerShape(16.dp),
                    modifier = Modifier.widthIn(max = 560.dp),
                ) {
                    Text(t.prompt, Modifier.padding(horizontal = 14.dp, vertical = 10.dp), maxLines = 30, overflow = TextOverflow.Ellipsis)
                }
            }
        }
        val stats = turnStats(t)
        val running = t.state == TurnState.TURN_STATE_RUNNING
        if (running || t.steps.size > 1 || t.steps.any { it.kind != StepKind.STEP_KIND_TEXT }) {
            Row(
                Modifier.clickable(onClick = onToggle).padding(vertical = 4.dp),
                verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Text(if (expanded) "▾" else "▸", color = MaterialTheme.colorScheme.onSurfaceVariant)
                Text(
                    listOfNotNull(stats.ifBlank { null }, if (running) "进行中" else null,
                        if (t.state == TurnState.TURN_STATE_INTERRUPTED) "被中断" else null).joinToString(" · "),
                    style = MaterialTheme.typography.labelLarge, color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
            }
        }
        AnimatedVisibility(expanded) {
            Column(
                Modifier.fillMaxWidth().background(MaterialTheme.colorScheme.surfaceContainer, RoundedCornerShape(12.dp)).padding(12.dp),
                verticalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                val inTurn = (t.seq_from..t.seq_to).mapNotNull { items[it] }
                if (inTurn.isEmpty()) CircularProgressIndicator(Modifier.padding(4.dp))
                for (it in inTurn) ItemView(it)
            }
        }
        if (t.answer.isNotBlank()) Markdown(t.answer)
    }
}

/** One transcript item inside an opened turn. */
@Composable
private fun ItemView(it: Item) {
    val muted = MaterialTheme.colorScheme.onSurfaceVariant
    when (it.kind) {
        ItemKind.ITEM_KIND_TEXT -> if (it.role == bonfire.v1.Role.ROLE_USER) {
            Text("你：" + it.text, style = MaterialTheme.typography.bodySmall, maxLines = 6, overflow = TextOverflow.Ellipsis)
        } else {
            Text(it.text, style = MaterialTheme.typography.bodySmall, maxLines = 12, overflow = TextOverflow.Ellipsis)
        }
        ItemKind.ITEM_KIND_THINKING -> Text(it.text.ifBlank { "（思考）" }, style = MaterialTheme.typography.bodySmall,
            fontStyle = FontStyle.Italic, color = muted, maxLines = 6, overflow = TextOverflow.Ellipsis)
        ItemKind.ITEM_KIND_TOOL_USE -> Column {
            Text(it.tool_name, style = MaterialTheme.typography.labelLarge)
            if (it.tool_input.isNotBlank()) {
                Text(it.tool_input, fontFamily = FontFamily.Monospace, style = MaterialTheme.typography.bodySmall,
                    maxLines = 6, overflow = TextOverflow.Ellipsis)
            }
        }
        ItemKind.ITEM_KIND_TOOL_RESULT -> if (it.text.isNotBlank()) {
            Text(it.text, fontFamily = FontFamily.Monospace, style = MaterialTheme.typography.bodySmall,
                color = if (it.is_error) MaterialTheme.colorScheme.error else muted,
                maxLines = 8, overflow = TextOverflow.Ellipsis,
                modifier = Modifier.padding(start = 12.dp))
        }
        ItemKind.ITEM_KIND_NOTICE -> Text(noticeLabel(it.notice_kind) + if (it.text.isNotBlank()) "：" + it.text else "",
            style = MaterialTheme.typography.labelMedium, color = muted, maxLines = 3, overflow = TextOverflow.Ellipsis)
        ItemKind.ITEM_KIND_IMAGE -> Text("（图片）", style = MaterialTheme.typography.labelMedium, color = muted)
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

/** The box to write to the agent, with the refusals explained. */
@Composable
private fun MessageBox(model: SessionModel, enabled: Boolean) {
    val scope = rememberCoroutineScope()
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
                }
                is SendOutcome.Refused -> {
                    if (r.refusal.clearable.isNotEmpty()) draft = r.refusal.draft to r.refusal.clearable
                    note = r.message + if (r.refusal.draft.isNotEmpty() && r.refusal.clearable.isEmpty()) "：「${r.refusal.draft}」" else ""
                }
                is SendOutcome.Failed -> {
                    note = r.message
                    if (r.maybeSent) msgId = UUID.randomUUID().toString()
                }
            }
            sending = false
        }
    }

    Surface(tonalElevation = 3.dp) {
        Column(Modifier.fillMaxWidth().padding(horizontal = 12.dp, vertical = 8.dp)) {
            note?.let { Text(it, color = MaterialTheme.colorScheme.error, style = MaterialTheme.typography.bodySmall) }
            Row(verticalAlignment = Alignment.Bottom) {
                OutlinedTextField(
                    value = text, onValueChange = { text = it },
                    placeholder = { Text(if (enabled) "发给 agent" else "agent 没在运行") },
                    modifier = Modifier.weight(1f).heightIn(max = 200.dp), enabled = enabled && !sending, maxLines = 8,
                )
                IconButton(onClick = { send() }, enabled = enabled && !sending && text.isNotBlank()) {
                    if (sending) CircularProgressIndicator(Modifier.padding(8.dp)) else Icon(Icons.AutoMirrored.Filled.Send, "发送")
                }
            }
        }
    }

    draft?.let { (d, clearable) ->
        AlertDialog(
            onDismissRequest = { draft = null },
            title = { Text("电脑上有没发出去的字") },
            text = {
                Column(Modifier.verticalScroll(rememberScrollState())) {
                    Text("输入框里现在是：")
                    Text(d, fontFamily = FontFamily.Monospace)
                    Text("清空它再发你的消息？")
                }
            },
            confirmButton = { TextButton(onClick = { draft = null; send(clearable) }) { Text("清空并发送") } },
            dismissButton = { TextButton(onClick = { draft = null }) { Text("取消") } },
        )
    }
}
