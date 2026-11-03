package app.bonfire.ui

import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.rounded.ArrowDropDown
import androidx.compose.material.icons.rounded.AutoAwesome
import androidx.compose.material.icons.rounded.Check
import androidx.compose.material.icons.rounded.Checklist
import androidx.compose.material.icons.rounded.Alarm
import androidx.compose.material.icons.rounded.Compress
import androidx.compose.material.icons.rounded.DoNotTouch
import androidx.compose.material.icons.rounded.EditNote
import androidx.compose.material.icons.rounded.FolderOpen
import androidx.compose.material.icons.rounded.GppMaybe
import androidx.compose.material.icons.rounded.Groups
import androidx.compose.material.icons.rounded.Memory
import androidx.compose.material.icons.rounded.PanTool
import androidx.compose.material.icons.rounded.Psychology
import androidx.compose.material.icons.rounded.Settings
import androidx.compose.material.icons.rounded.Shield
import androidx.compose.material.icons.rounded.Stop
import androidx.compose.material.icons.rounded.Terminal
import androidx.compose.material.icons.rounded.Visibility
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.AssistChip
import androidx.compose.material3.AssistChipDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.rememberModalBottomSheetState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.platform.LocalHapticFeedback
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import app.bonfire.data.SessionModel
import app.bonfire.ui.theme.Space
import app.bonfire.ui.theme.StatePalette
import app.bonfire.ui.theme.palette
import app.bonfire.ui.theme.text
import app.bonfire.ui.theme.tint
import bonfire.v1.Account
import bonfire.v1.AgentUsage
import bonfire.v1.BackgroundTask
import bonfire.v1.Compaction
import bonfire.v1.HostStatus
import bonfire.v1.ModelOption
import bonfire.v1.Quota
import bonfire.v1.SessionState
import bonfire.v1.SessionSummary
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale
import kotlin.math.roundToInt
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

/*
 * A session's settings and use (docs/features.md §3.10), in few words
 * (docs/ui-polish.md §3): above the box, chips for the model, the effort,
 * the permission mode and the context. The effort opens a menu; the model
 * the agent's own list, read on the computer; the context the usage, with
 * a way to compact it.
 */

/** The row above the box. Nothing until the transcript has said something. */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun ControlBar(session: SessionSummary, usage: AgentUsage?, model: SessionModel, modifier: Modifier = Modifier, taskStop: TaskStop = TaskStop.NONE) {
    val s = session
    if (s.model.isBlank() && s.context_window == 0L && s.permission_mode.isBlank()) return
    val p = palette
    val scope = rememberCoroutineScope()
    val haptics = LocalHapticFeedback.current
    var models by remember { mutableStateOf(false) }
    var usageOpen by remember { mutableStateOf(false) }
    var backgroundOpen by remember { mutableStateOf(false) }
    var efforts by remember { mutableStateOf(false) }
    var modesOpen by remember { mutableStateOf(false) }
    var changing by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf<String?>(null) }
    val canChange = canChangeOptions(s.agent)
    val idle = s.state != SessionState.SESSION_STATE_WORKING
    // Background tasks: asked to stop, until the hub says they ended; and those waiting for a yes. The
    // sheet closes before the question opens (docs/ui-guidelines.md 6.1, 8.3).
    var stopping by remember { mutableStateOf(emptySet<String>()) }
    var stopAsk by remember { mutableStateOf<StopAsk?>(null) }
    val backgroundSheet = rememberModalBottomSheetState()

    fun stop(ask: StopAsk) {
        val ids = ask.tasks.map { it.tool_use_id }
        stopping = stopping + ids
        error = null
        scope.launch {
            val failed = model.stopBackground(ids.firstOrNull().orEmpty(), ask.all)
            if (failed != null) {
                stopping = stopping - ids.toSet()
                error = failed
            }
            haptics.performHapticFeedback(if (failed == null) HapticFeedbackType.Confirm else HapticFeedbackType.Reject)
        }
    }

    fun changeMode(mode: String) {
        modesOpen = false
        if (mode == s.permission_mode || changing) return
        changing = true
        error = null
        scope.launch {
            error = model.setOptions(permissionMode = mode)
            changing = false
            haptics.performHapticFeedback(if (error == null) HapticFeedbackType.Confirm else HapticFeedbackType.Reject)
        }
    }

    fun compact() {
        changing = true
        error = null
        scope.launch {
            error = model.compact()
            changing = false
            haptics.performHapticFeedback(if (error == null) HapticFeedbackType.Confirm else HapticFeedbackType.Reject)
        }
    }

    fun change(effort: String) {
        efforts = false
        if (effort == s.effort || changing) return
        changing = true
        error = null
        scope.launch {
            error = model.setOptions(effort = effort)
            changing = false
            haptics.performHapticFeedback(if (error == null) HapticFeedbackType.Confirm else HapticFeedbackType.Reject)
        }
    }

    Column(modifier, verticalArrangement = Arrangement.spacedBy(Space.xs)) {
        AnimatedVisibility(error != null, enter = fadeIn(), exit = fadeOut()) {
            Text(error.orEmpty(), style = MaterialTheme.typography.bodySmall, color = StatePalette.needsYou.text())
        }
        Row(
            Modifier.horizontalScroll(rememberScrollState()),
            horizontalArrangement = Arrangement.spacedBy(Space.s), verticalAlignment = Alignment.CenterVertically,
        ) {
            if (s.model.isNotBlank()) {
                Chip(Icons.Rounded.Memory, modelName(s.model), menu = canChange, enabled = canChange) { models = true }
            }
            if (s.effort.isNotBlank()) {
                Box {
                    Chip(Icons.Rounded.Psychology, s.effort, menu = canChange, enabled = canChange && idle) { efforts = true }
                    DropdownMenu(efforts, onDismissRequest = { efforts = false }, containerColor = p.card) {
                        for (level in effortLevels(s)) {
                            DropdownMenuItem(
                                text = {
                                    Column {
                                        Text(level, style = MaterialTheme.typography.bodyLarge, fontWeight = if (level == s.effort) FontWeight.SemiBold else FontWeight.Normal)
                                        effortHint(level)?.let { Text(it, style = MaterialTheme.typography.bodySmall, color = p.textSecondary) }
                                    }
                                },
                                trailingIcon = { if (level == s.effort) Icon(Icons.Rounded.Check, null, tint = p.ink) },
                                onClick = { change(level) },
                            )
                        }
                    }
                }
            }
            permission(s.agent, s.permission_mode)?.let { pm ->
                val modes = permissionModes(s.agent)
                Box {
                    Chip(pm.icon, pm.name, tint = if (pm.loud) p.ember else null, menu = modes.isNotEmpty() && idle,
                        enabled = modes.isNotEmpty() && idle) { modesOpen = true }
                    DropdownMenu(modesOpen, onDismissRequest = { modesOpen = false }, containerColor = p.card) {
                        for (mode in modes) {
                            val m = permission(s.agent, mode) ?: continue
                            DropdownMenuItem(
                                text = { Text(m.name, fontWeight = if (mode == s.permission_mode) FontWeight.SemiBold else FontWeight.Normal) },
                                leadingIcon = { Icon(m.icon, null) },
                                trailingIcon = { if (mode == s.permission_mode) Icon(Icons.Rounded.Check, null, tint = p.ink) },
                                onClick = { changeMode(mode) },
                            )
                        }
                    }
                }
            }
            if (s.context_window > 0) {
                val f = contextFraction(s.context_tokens, s.context_window)
                AssistChip(
                    onClick = { usageOpen = true }, border = null, shape = CircleShape,
                    colors = AssistChipDefaults.assistChipColors(containerColor = p.chip, labelColor = p.textSecondary),
                    label = {
                        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Space.s)) {
                            Bar(f, contextTone(f), Modifier.width(36.dp))
                            Text("${percent(f)}%")
                        }
                    },
                )
                // Nearly full: compacting is one tap away.
                if (f >= 0.9 && idle) {
                    Chip(Icons.Rounded.Compress, "压缩", tint = StatePalette.needsYou.text(), enabled = !changing) { compact() }
                }
            }
            // What it left running (docs/protocol.md §6.7).
            val running = if (s.host_status == HostStatus.HOST_STATUS_NOT_RUNNING) 0 else s.background.count { it.state == "running" }
            if (running > 0) Chip(Icons.Rounded.Settings, "后台 $running") { backgroundOpen = true }
            if (changing) CircularProgressIndicator(Modifier.size(16.dp), strokeWidth = 2.dp, color = p.textTertiary)
        }
    }
    if (backgroundOpen) {
        ModalBottomSheet(onDismissRequest = { backgroundOpen = false }, sheetState = backgroundSheet, containerColor = p.card) {
            BackgroundPanel(s, taskStop, stopping) { ask ->
                scope.launch { backgroundSheet.hide() }.invokeOnCompletion {
                    backgroundOpen = false
                    stopAsk = ask
                }
            }
        }
    }
    stopAsk?.let { ask ->
        AlertDialog(
            onDismissRequest = { stopAsk = null },
            title = { Text(if (ask.all) "停止全部后台任务？" else "停止这个后台任务？") },
            text = {
                Text(
                    if (ask.all) "Codex 只能一起停止，不能只停一个。" else ask.tasks.firstOrNull()?.let { taskName(it) }.orEmpty(),
                )
            },
            confirmButton = { DangerButton(if (ask.all) "全部停止" else "停止", { stopAsk = null; stop(ask) }) },
            dismissButton = { TextButton({ stopAsk = null }) { Text("取消") } },
        )
    }
    if (models) {
        ModalBottomSheet(onDismissRequest = { models = false }, containerColor = p.card) {
            ModelPanel(s, model) { models = false }
        }
    }
    if (usageOpen) {
        ModalBottomSheet(onDismissRequest = { usageOpen = false }, containerColor = p.card) {
            UsagePanel(s, usage, model) { usageOpen = false }
        }
    }
}

/** One chip in the row: a symbol, a word, and a hint of a menu when it opens one. */
@Composable
private fun Chip(icon: ImageVector, text: String, tint: Color? = null, menu: Boolean = false, enabled: Boolean = true, onClick: () -> Unit) {
    val p = palette
    AssistChip(
        onClick = onClick, enabled = enabled, border = null, shape = CircleShape,
        colors = AssistChipDefaults.assistChipColors(
            containerColor = p.chip, labelColor = tint ?: p.text, leadingIconContentColor = tint ?: p.textSecondary,
            disabledContainerColor = p.chip, disabledLabelColor = tint ?: p.text, disabledLeadingIconContentColor = tint ?: p.textSecondary,
        ),
        label = {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Text(text, maxLines = 1, overflow = TextOverflow.Ellipsis)
                if (menu) Icon(Icons.Rounded.ArrowDropDown, null, tint = p.textTertiary, modifier = Modifier.size(18.dp))
            }
        },
        leadingIcon = { Icon(icon, null, modifier = Modifier.size(16.dp)) },
    )
}

/** A thin bar for a share. */
@Composable
private fun Bar(f: Float, color: Color, modifier: Modifier = Modifier) {
    Box(modifier.height(4.dp).clip(CircleShape).background(palette.separator)) {
        Box(Modifier.fillMaxWidth(f.coerceIn(0.03f, 1f)).height(4.dp).clip(CircleShape).background(color))
    }
}

@Composable
private fun contextTone(f: Float): Color = when {
    f >= 0.9f -> StatePalette.needsYou.dot
    f >= 0.7f -> StatePalette.working.dot
    else -> palette.textSecondary
}

@Composable
private fun quotaTone(percent: Double): Color = when {
    percent >= 95 -> StatePalette.needsYou.dot
    percent >= 80 -> StatePalette.working.dot
    else -> palette.textSecondary
}

/** The models the agent offers, read from its own list on the computer; the pick is for this session only. */
@Composable
private fun ModelPanel(s: SessionSummary, model: SessionModel, close: () -> Unit) {
    val p = palette
    val scope = rememberCoroutineScope()
    val haptics = LocalHapticFeedback.current
    var models by remember { mutableStateOf<List<ModelOption>?>(null) }
    var error by remember { mutableStateOf<String?>(null) }
    var pending by remember { mutableStateOf<String?>(null) }
    var relaunching by remember { mutableStateOf<ModelOption?>(null) }
    val busy = s.state == SessionState.SESSION_STATE_WORKING
    LaunchedEffect(Unit) {
        if (busy) return@LaunchedEffect
        val (list, err) = model.listModels()
        models = list
        error = err
    }

    fun change(label: String, how: suspend () -> String?) {
        pending = label
        error = null
        scope.launch {
            val err = how()
            pending = null
            if (err == null) {
                haptics.performHapticFeedback(HapticFeedbackType.Confirm)
                close()
            } else {
                error = err
            }
        }
    }

    @Composable
    fun ModelRow(m: ModelOption, title: String, onClick: () -> Unit) {
        Row(
            Modifier.fillMaxWidth().clickable(enabled = pending == null, onClick = onClick).padding(horizontal = Space.xl, vertical = Space.m),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Column(Modifier.weight(1f)) {
                Text(title, style = MaterialTheme.typography.bodyLarge, color = p.text)
                if (m.description.isNotBlank()) Text(m.description, style = MaterialTheme.typography.bodySmall, color = p.textSecondary, maxLines = 2)
            }
            when {
                pending == m.label -> CircularProgressIndicator(Modifier.size(18.dp), strokeWidth = 2.dp, color = p.textTertiary)
                m.current || isCurrentModel(m.label, s.model) -> Icon(Icons.Rounded.Check, null, tint = p.ink)
            }
        }
    }

    Column(Modifier.fillMaxWidth().verticalScroll(rememberScrollState()).navigationBarsPadding().padding(bottom = Space.xl)) {
        Text("Model", style = MaterialTheme.typography.titleMedium, color = p.text, modifier = Modifier.padding(horizontal = Space.xl, vertical = Space.s))
        error?.let { Text(it, style = MaterialTheme.typography.bodyMedium, color = StatePalette.needsYou.text(), modifier = Modifier.padding(horizontal = Space.xl, vertical = Space.s)) }
        when {
            busy -> Text("Agent 工作中，做完再换", style = MaterialTheme.typography.bodyMedium, color = p.textSecondary, modifier = Modifier.padding(horizontal = Space.xl))
            models == null && error == null -> Box(Modifier.fillMaxWidth().padding(Space.xl), contentAlignment = Alignment.Center) {
                CircularProgressIndicator(Modifier.size(22.dp), strokeWidth = 2.dp, color = p.textTertiary)
            }
            else -> {
                val (more, own) = models.orEmpty().partition { it.relaunch }
                for (m in own) ModelRow(m, m.label) { change(m.label) { model.setOptions(model = m.label) } }
                if (more.isNotEmpty()) {
                    Text(
                        "重开会话才能用", style = MaterialTheme.typography.labelMedium, color = p.textSecondary,
                        modifier = Modifier.padding(start = Space.xl, end = Space.xl, top = Space.l, bottom = Space.xs),
                    )
                    for (m in more) ModelRow(m, modelName(m.label)) { relaunching = m }
                }
            }
        }
    }
    relaunching?.let { m ->
        AlertDialog(
            onDismissRequest = { relaunching = null },
            title = { Text("重开会话换成 ${modelName(m.label)}？") },
            text = { Text("agent 先退出，再带着这个模型接着这段对话") },
            confirmButton = {
                TextButton({
                    relaunching = null
                    change(m.label) { model.relaunch(s, m.label) }
                }) { Text("重开") }
            },
            dismissButton = { TextButton({ relaunching = null }) { Text("取消") } },
        )
    }
}

/**
 * How the phone may stop an agent's background tasks (docs/protocol.md §6.7): one at a time (Claude), only all
 * at once (Codex), or not at all.
 */
enum class TaskStop { NONE, EACH, ALL }

/** Background tasks to stop once the user says yes: one, or all of them (Codex). */
private class StopAsk(val tasks: List<BackgroundTask>, val all: Boolean)

/** A background task's name: its description, else its kind. */
private fun taskName(t: BackgroundTask) = t.description.ifBlank { taskKind(t).second }

/**
 * What the agent runs in the background, running ones first. Running ones can be stopped where the agent
 * allows: each on its own (Claude), or all together (Codex); [onStop] asks first.
 */
@Composable
private fun BackgroundPanel(s: SessionSummary, taskStop: TaskStop, stopping: Set<String>, onStop: (StopAsk) -> Unit) {
    val p = palette
    val running = s.background.filter { it.state == "running" }.reversed()
    val done = s.background.filter { it.state != "running" }.reversed()
    Column(
        Modifier.fillMaxWidth().verticalScroll(rememberScrollState()).navigationBarsPadding()
            .padding(start = Space.xl, end = Space.xl, bottom = Space.xl),
        verticalArrangement = Arrangement.spacedBy(Space.l),
    ) {
        Text("后台任务", style = MaterialTheme.typography.titleMedium, color = p.text)
        if (running.isNotEmpty()) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Text("在跑", style = MaterialTheme.typography.labelMedium, color = p.textSecondary, modifier = Modifier.weight(1f))
                if (taskStop == TaskStop.ALL && running.none { it.tool_use_id in stopping }) {
                    IconButton({ onStop(StopAsk(running, all = true)) }) {
                        Icon(Icons.Rounded.Stop, "停止全部后台任务", tint = p.danger)
                    }
                }
            }
            for (t in running) {
                BackgroundRow(t, stopping = t.tool_use_id in stopping) {
                    if (taskStop == TaskStop.EACH && t.tool_use_id !in stopping) {
                        IconButton({ onStop(StopAsk(listOf(t), all = false)) }) {
                            Icon(Icons.Rounded.Stop, "停止 ${taskName(t)}", tint = p.danger)
                        }
                    }
                }
            }
        }
        if (done.isNotEmpty()) {
            Text("结束了", style = MaterialTheme.typography.labelMedium, color = p.textSecondary)
            for (t in done) BackgroundRow(t)
        }
    }
}

/** A background task's icon and kind. */
private fun taskKind(t: BackgroundTask): Pair<ImageVector, String> = when (t.kind) {
    "shell" -> Icons.Rounded.Terminal to "命令"
    "agent" -> Icons.Rounded.Groups to "子 agent"
    "monitor" -> Icons.Rounded.Visibility to "监视"
    else -> Icons.Rounded.Settings to t.kind
}

@Composable
private fun BackgroundRow(t: BackgroundTask, stopping: Boolean = false, action: @Composable () -> Unit = {}) {
    val p = palette
    val (icon, kind) = taskKind(t)
    val state = when (t.state) {
        "running" -> if (stopping) "停止中…" else "在跑"
        "completed" -> "完成"
        "failed" -> "失败"
        "stopped" -> "停了"
        else -> t.state
    }
    val now = System.currentTimeMillis()
    val whenText = if (t.state == "running") "已跑 " + duration(now - t.started_at_ms) else ago(t.ended_at_ms)
    val tone = when (t.state) {
        "failed" -> StatePalette.needsYou.text()
        "running" -> StatePalette.working.text()
        else -> p.textSecondary
    }
    Row(horizontalArrangement = Arrangement.spacedBy(Space.m), verticalAlignment = Alignment.CenterVertically) {
        Icon(icon, null, tint = p.textSecondary, modifier = Modifier.size(20.dp))
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
            Text(t.description.ifBlank { kind }, style = MaterialTheme.typography.bodyMedium, color = p.text, maxLines = 2, overflow = TextOverflow.Ellipsis)
            Text(listOf(kind, state, whenText).filter { it.isNotBlank() }.joinToString(" · "), style = MaterialTheme.typography.labelMedium, color = tone)
            if (t.summary.isNotBlank() && t.state != "running") {
                Text(t.summary, style = MaterialTheme.typography.labelMedium, color = p.textSecondary, maxLines = 2, overflow = TextOverflow.Ellipsis)
            }
        }
        action()
    }
}

@Composable
private fun UsagePanel(s: SessionSummary, usage: AgentUsage?, model: SessionModel, close: () -> Unit) {
    val p = palette
    val scope = rememberCoroutineScope()
    val haptics = LocalHapticFeedback.current
    var compacting by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf<String?>(null) }
    val f = contextFraction(s.context_tokens, s.context_window)
    val busy = s.state == SessionState.SESSION_STATE_WORKING
    Column(
        Modifier.fillMaxWidth().verticalScroll(rememberScrollState()).navigationBarsPadding()
            .padding(start = Space.xl, end = Space.xl, bottom = Space.xl),
        verticalArrangement = Arrangement.spacedBy(Space.l),
    ) {
        Column(verticalArrangement = Arrangement.spacedBy(Space.s)) {
            Text("Context", style = MaterialTheme.typography.labelMedium, color = p.textSecondary)
            Row(verticalAlignment = Alignment.Bottom) {
                Text("${percent(f)}%", style = MaterialTheme.typography.headlineSmall, color = p.text)
                Spacer(Modifier.weight(1f))
                Text("${tokens(s.context_tokens)} / ${tokens(s.context_window)}", style = MaterialTheme.typography.bodyMedium, color = p.textSecondary)
            }
            LinearProgressIndicator(progress = { f }, Modifier.fillMaxWidth(), color = contextTone(f), trackColor = p.separator)
            OutlinedButton(
                onClick = {
                    compacting = true
                    error = null
                    scope.launch {
                        error = model.compact()
                        compacting = false
                        if (error == null) {
                            haptics.performHapticFeedback(HapticFeedbackType.Confirm)
                            close()
                        }
                    }
                },
                enabled = !compacting && !busy,
            ) {
                Icon(Icons.Rounded.Compress, null, modifier = Modifier.size(18.dp))
                Spacer(Modifier.width(Space.s))
                Text("压缩上下文")
                if (compacting) {
                    Spacer(Modifier.width(Space.s))
                    CircularProgressIndicator(Modifier.size(14.dp), strokeWidth = 2.dp)
                }
            }
            if (busy) Text("Agent 工作中，做完再压缩", style = MaterialTheme.typography.labelSmall, color = p.textSecondary)
            error?.let { Text(it, style = MaterialTheme.typography.bodySmall, color = StatePalette.needsYou.text()) }
        }
        if (usage != null && usage.accounts.isNotEmpty()) {
            Column(verticalArrangement = Arrangement.spacedBy(Space.m)) {
                Text("额度", style = MaterialTheme.typography.labelMedium, color = p.textSecondary)
                usage.accounts.forEachIndexed { i, a ->
                    if (i > 0) HorizontalDivider(color = p.separator)
                    AccountRow(a, current = a.id.isNotEmpty() && a.id == s.account_id)
                }
                if (usage.today_cost_usd > 0 || usage.week_cost_usd > 0) {
                    Text("今日 ${money(usage.today_cost_usd)} · 本周 ${money(usage.week_cost_usd)}", style = MaterialTheme.typography.labelSmall, color = p.textSecondary)
                }
            }
        }
        if (s.cost_usd > 0) {
            Row {
                Text("费用", style = MaterialTheme.typography.bodyMedium, color = p.text)
                Spacer(Modifier.weight(1f))
                Text(money(s.cost_usd), style = MaterialTheme.typography.bodyMedium, color = p.textSecondary)
            }
        }
    }
}

/** One account: its plan, whether it can be used, and its windows. */
@Composable
private fun AccountRow(a: Account, current: Boolean) {
    val p = palette
    var now by remember { mutableLongStateOf(System.currentTimeMillis()) }
    LaunchedEffect(a) {
        while (true) {
            now = System.currentTimeMillis()
            delay(30_000)
        }
    }
    val faded = a.state == "unavailable"
    Column(verticalArrangement = Arrangement.spacedBy(Space.xs)) {
        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Space.s)) {
            Text(accountName(a), style = MaterialTheme.typography.bodyLarge, fontWeight = FontWeight.Medium, color = if (faded) p.textTertiary else p.text)
            if (current) Tag("当前", color = StatePalette.unread.text(), fill = StatePalette.unread.tint())
            Spacer(Modifier.weight(1f))
            accountState(a)?.let {
                Text(it, style = MaterialTheme.typography.labelSmall, color = if (faded) StatePalette.needsYou.text() else StatePalette.working.text())
            }
        }
        for (q in a.windows) {
            val over = q.resets_at_ms > 0 && q.resets_at_ms <= now
            val used = if (over) 0.0 else q.used_percent
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Space.s)) {
                Text(windowName(q), style = MaterialTheme.typography.labelSmall, color = p.textSecondary, modifier = Modifier.width(64.dp))
                Bar((used / 100).toFloat(), quotaTone(used), Modifier.weight(1f))
                Text("${used.roundToInt()}%", style = MaterialTheme.typography.labelSmall, color = p.text, modifier = Modifier.width(36.dp))
                Text(if (over) "" else clock(q.resets_at_ms), style = MaterialTheme.typography.labelSmall, color = p.textSecondary, modifier = Modifier.width(80.dp))
            }
        }
    }
}

/** The context compacted: a quiet line across the turn. */
@Composable
fun CompactionLine(c: Compaction?) {
    val p = palette
    Row(Modifier.fillMaxWidth().padding(vertical = Space.xs), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Space.s)) {
        HorizontalDivider(Modifier.weight(1f), color = p.separator)
        Icon(Icons.Rounded.Compress, null, tint = p.textTertiary, modifier = Modifier.size(14.dp))
        Text(compactionText(c), style = MaterialTheme.typography.labelSmall, color = p.textSecondary, maxLines = 1)
        HorizontalDivider(Modifier.weight(1f), color = p.separator)
    }
}

/** A scheduled wakeup (Claude's /loop) started the turn: not the user's words, so not a bubble. */
@Composable
fun WakeupLine(text: String) {
    val p = palette
    Column(Modifier.fillMaxWidth().padding(vertical = Space.xs), verticalArrangement = Arrangement.spacedBy(2.dp)) {
        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Space.xs)) {
            Icon(Icons.Rounded.Alarm, null, tint = p.textSecondary, modifier = Modifier.size(14.dp))
            Text("定时唤醒", style = MaterialTheme.typography.labelMedium, color = p.textSecondary)
        }
        if (text.isNotEmpty()) {
            Text(text, style = MaterialTheme.typography.bodySmall, color = p.textSecondary, maxLines = 3, overflow = TextOverflow.Ellipsis)
        }
    }
}

// --- Words (docs/ui-polish.md §3)

/**
 * Claude's model ids as it shows them, "claude-opus-5-5[1m]" as
 * "Opus 5.5 · 1M"; other agents' as they are.
 */
fun modelName(model: String): String {
    var m = model
    val long = m.lowercase().endsWith("[1m]")
    if (long) m = m.dropLast(4)
    if (m.startsWith("claude-")) {
        val parts = m.removePrefix("claude-").split("-")
        // Numbers make the version; a date at the end does not count.
        val version = parts.filter { it.length < 8 && it.all(Char::isDigit) }.joinToString(".")
        parts.firstOrNull { !it.all(Char::isDigit) }?.let { family ->
            m = family.replaceFirstChar { it.uppercase() } + if (version.isEmpty()) "" else " $version"
        }
    }
    return if (long) "$m · 1M" else m
}

/** Whether the effort and model can be changed from here. */
fun canChangeOptions(agent: String) = agent in setOf("claude", "codex", "pi")

/**
 * Whether a label from the model list names the session's model: the same,
 * or with its provider in front (Pi's "deepseek/deepseek-flash").
 */
fun isCurrentModel(label: String, model: String) = model.isNotEmpty() && (label == model || label.endsWith("/$model"))

/** The efforts the session's model offers: as its agent told, else all the agent may. */
fun effortLevels(s: SessionSummary): List<String> = s.efforts.ifEmpty { effortLevels(s.agent) }

/**
 * The permission modes the app switches to, by the agent's names. Those
 * that let everything through are chosen only when a session starts.
 */
fun permissionModes(agent: String): List<String> = when (agent) {
    "claude" -> listOf("default", "acceptEdits", "plan", "auto")
    "codex" -> listOf("on-request:workspace-write", "on-request:workspace-write:auto_review", "on-request:read-only")
    else -> emptyList()
}

/** The efforts each agent offers, as it names them. */
fun effortLevels(agent: String): List<String> = when (agent) {
    "codex" -> listOf("low", "medium", "high", "xhigh", "max")
    "pi" -> listOf("off", "minimal", "low", "medium", "high", "xhigh", "max")
    else -> listOf("low", "medium", "high", "xhigh", "max")
}

/** A few words on what an effort costs, under its name in the menu. */
fun effortHint(level: String): String? = when (level) {
    "off" -> "不思考"
    "minimal", "low" -> "最快"
    "medium" -> "快一些"
    "high" -> "多数任务够用"
    "xhigh" -> "更仔细，也更慢"
    "max" -> "很慢，很仔细"
    "ultra" -> "最慢最仔细"
    else -> null
}

/** A permission mode as the agent shows it; [loud] if it lets everything through. */
data class Permission(val name: String, val icon: ImageVector, val loud: Boolean = false)

fun permission(agent: String, mode: String): Permission? {
    if (mode.isBlank()) return null
    if (agent == "codex") {
        // "<approval>:<sandbox>", with ":auto_review" when Codex reviews approvals itself; its presets' names.
        val parts = mode.split(':')
        return when (parts.getOrNull(1)) {
            "read-only" -> Permission("read only", Icons.Rounded.Visibility)
            "workspace-write" -> if (parts.getOrNull(2) == "auto_review") Permission("approve for me", Icons.Rounded.AutoAwesome)
                else Permission("ask for approval", Icons.Rounded.PanTool)
            "danger-full-access" -> Permission("full access", Icons.Rounded.GppMaybe, loud = true)
            else -> Permission(mode, Icons.Rounded.Shield)
        }
    }
    return when (mode) {
        "default" -> Permission("manual", Icons.Rounded.PanTool)
        "acceptEdits" -> Permission("accept edits", Icons.Rounded.EditNote)
        "plan" -> Permission("plan", Icons.Rounded.Checklist)
        "auto" -> Permission("auto", Icons.Rounded.AutoAwesome)
        "dontAsk" -> Permission("don't ask", Icons.Rounded.DoNotTouch)
        "bypassPermissions" -> Permission("bypass", Icons.Rounded.GppMaybe, loud = true)
        else -> Permission(mode, Icons.Rounded.Shield)
    }
}

/** "950", "90.00K", "1.00M". */
fun tokens(n: Long): String = when {
    n < 1_000 -> "$n"
    n < 1_000_000 -> String.format(Locale.US, "%.2fK", n / 1_000.0)
    n < 1_000_000_000 -> String.format(Locale.US, "%.2fM", n / 1_000_000.0)
    else -> String.format(Locale.US, "%.2fB", n / 1_000_000_000.0)
}

fun money(usd: Double): String = if (usd > 0 && usd < 0.01) "<$0.01" else String.format(Locale.US, "$%.2f", usd)

/** "11/01 05:40". */
fun clock(ms: Long): String = if (ms <= 0) "" else SimpleDateFormat("MM/dd HH:mm", Locale.US).format(Date(ms))

fun contextFraction(used: Long, window: Long): Float =
    if (window > 0) (used.toDouble() / window).coerceAtMost(1.0).toFloat() else 0f

private fun percent(f: Float) = (f * 100).roundToInt()

/** "5h", "7d", "7d Fable". */
fun windowName(q: Quota): String {
    val m = q.window_minutes
    val w = if (m % 1440 == 0) "${m / 1440}d" else "${maxOf(1, m / 60)}h"
    return if (q.model.isBlank()) w else "$w ${q.model}"
}

/** "Max", "Pro", "kiro". */
fun accountName(a: Account): String {
    val plan = if (a.plan == "unknown") "" else a.plan
    val name = if (plan.isEmpty()) a.provider else plan.replaceFirstChar { it.uppercase() }
    return if (a.provider == "claude" || a.provider.isEmpty() || plan.isEmpty()) name else "${a.provider} $name"
}

/** "受限至 11/02 23:59", "不可用"; null when it can be used. */
fun accountState(a: Account): String? = when (a.state) {
    "restricted" -> if (a.available_at_ms > 0) "受限至 ${clock(a.available_at_ms)}" else "受限"
    "unavailable" -> "不可用"
    else -> null
}

/** "已压缩 · 633.76K → 14.96K · 1 分 51 秒". */
fun compactionText(c: Compaction?): String {
    if (c == null) return "已压缩"
    var s = "已压缩"
    if (c.tokens_before > 0 && c.tokens_after > 0) s += " · ${tokens(c.tokens_before)} → ${tokens(c.tokens_after)}"
    else if (c.tokens_before > 0) s += " · ${tokens(c.tokens_before)}"
    if (c.duration_ms >= 1000) s += " · ${duration(c.duration_ms)}"
    return s
}

/** The machine's limits at a glance: "Claude 2/6" (accounts that can be used), or an agent's own fullest window, "Codex 7d 39%". */
fun usageGlance(usage: List<AgentUsage>, now: Long = System.currentTimeMillis()): String =
    usage.mapNotNull { u ->
        if (u.accounts.size > 1) {
            "${agentLabel(u.agent)} ${u.accounts.count { it.state == "available" }}/${u.accounts.size}"
        } else {
            u.accounts.flatMap { it.windows }.filter { it.resets_at_ms == 0L || it.resets_at_ms > now }
                .maxByOrNull { it.used_percent }
                ?.let { "${agentLabel(u.agent)} ${windowName(it)} ${it.used_percent.roundToInt()}%" }
        }
    }.joinToString(" · ")
