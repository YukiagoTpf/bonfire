package app.bonfire.ui

import androidx.compose.foundation.layout.widthIn
import androidx.compose.material.icons.rounded.AutoFixHigh
import androidx.compose.material.icons.rounded.Sensors
import androidx.compose.material.icons.rounded.SmartToy
import androidx.compose.material.icons.rounded.Timelapse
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
import androidx.compose.material.icons.rounded.Check
import androidx.compose.material.icons.rounded.Checklist
import androidx.compose.material.icons.rounded.Alarm
import androidx.compose.material.icons.rounded.Compress
import androidx.compose.material.icons.rounded.DoNotTouch
import androidx.compose.material.icons.rounded.EditNote
import androidx.compose.material.icons.rounded.GppMaybe
import androidx.compose.material.icons.rounded.Memory
import androidx.compose.material.icons.rounded.PanTool
import androidx.compose.material.icons.rounded.Psychology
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
import androidx.compose.material3.SheetState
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
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.text.style.LineBreak
import app.bonfire.data.SessionModel
import app.bonfire.ui.theme.Space
import app.bonfire.ui.theme.meterColor
import app.bonfire.ui.theme.palette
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

/**
 * The row above the box. Nothing until the transcript has said something. What a change is doing, and
 * why it did not go through, show in the page's feedback line (docs/ui-polish.md §5); dialogs only ask.
 */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun ControlBar(
    session: SessionSummary, usage: AgentUsage?, model: SessionModel, modifier: Modifier = Modifier, taskStop: TaskStop = TaskStop.NONE,
    /** Its environment takes changes to the settings (docs/protocol.md §11.11); else they only show. */
    canChange: Boolean = true,
    /** Bumped to open the usage sheet from elsewhere (the session page's gauges, docs/layout.md §10.3). */
    openUsage: Int = 0,
) {
    val s = session
    if (s.model.isBlank() && s.context_window == 0L && s.permission_mode.isBlank()) return
    val p = palette
    val scope = rememberCoroutineScope()
    val haptics = LocalHapticFeedback.current
    val feedback = LocalFeedback.current ?: remember { Feedback() }
    var models by remember { mutableStateOf(false) }
    var usageOpen by remember { mutableStateOf(false) }
    LaunchedEffect(openUsage) { if (openUsage > 0) usageOpen = true }
    var backgroundOpen by remember { mutableStateOf(false) }
    var efforts by remember { mutableStateOf(false) }
    var modesOpen by remember { mutableStateOf(false) }
    var changing by remember { mutableStateOf(false) }
    val canChange = canChange && canChangeOptions(s.agent)
    val idle = s.state != SessionState.SESSION_STATE_WORKING
    // Background tasks asked to stop, until the hub says they ended. Questions open once their sheet has
    // closed, never over it (docs/ui-guidelines.md 6.1, 8.3).
    var stopping by remember { mutableStateOf(emptySet<String>()) }
    var stopAsk by remember { mutableStateOf<StopAsk?>(null) }
    var relaunchAsk by remember { mutableStateOf<ModelOption?>(null) }
    val backgroundSheet = rememberModalBottomSheetState()
    val modelSheet = rememberModalBottomSheetState()
    val usageSheet = rememberModalBottomSheetState()

    /** Runs a change with its line: under way, then gone, or what did not go through and a retry. */
    fun run(working: String, failed: String, retry: (() -> Unit)?, how: suspend () -> String?) {
        changing = true
        val n = feedback.working(working)
        scope.launch {
            val err = how()
            changing = false
            if (err == null) feedback.clear(n) else feedback.failed("$failed：$err", retry)
            haptics.performHapticFeedback(if (err == null) HapticFeedbackType.Confirm else HapticFeedbackType.Reject)
        }
    }

    fun stop(ask: StopAsk) {
        val ids = ask.tasks.map { it.tool_use_id }
        stopping = stopping + ids
        run(if (ask.all) "正在停止全部后台任务…" else "正在停止后台任务…", "后台任务没停止", null) {
            model.stopBackground(ids.firstOrNull().orEmpty(), ask.all)?.also { stopping = stopping - ids.toSet() }
        }
    }

    fun changeMode(mode: String) {
        modesOpen = false
        if (mode == s.permission_mode || changing) return
        run("正在换权限模式…", "权限模式没换成", { changeMode(mode) }) { model.setOptions(permissionMode = mode) }
    }

    fun change(effort: String) {
        efforts = false
        if (effort == s.effort || changing) return
        run("正在换强度…", "强度没换成", { change(effort) }) { model.setOptions(effort = effort) }
    }

    fun compact() {
        if (changing) return
        run("正在压缩上下文…", "上下文没压缩", { compact() }) { model.compact() }
    }

    fun relaunch(m: ModelOption) {
        run("正在重开会话，换成 ${modelName(m.label)}…", "会话没重开", { relaunch(m) }) { model.relaunch(s, m.label) }
    }

    Row(
        modifier.horizontalScroll(rememberScrollState()),
        horizontalArrangement = Arrangement.spacedBy(Space.s), verticalAlignment = Alignment.CenterVertically,
    ) {
        if (s.model.isNotBlank()) {
            Chip(Icons.Rounded.Memory, modelName(s.model), "换模型", menu = canChange, enabled = canChange) { models = true }
        }
        if (s.effort.isNotBlank()) {
            Box {
                Chip(Icons.Rounded.Psychology, s.effort, "换强度", menu = canChange, enabled = canChange && idle) { efforts = true }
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
                Chip(pm.icon, pm.name, "换权限模式", tint = if (pm.loud) p.warning else null, menu = canChange && modes.isNotEmpty() && idle,
                    enabled = canChange && modes.isNotEmpty() && idle) { modesOpen = true }
                DropdownMenu(modesOpen, onDismissRequest = { modesOpen = false }, containerColor = p.card) {
                    // The session's own mode is listed and ticked even when it cannot be switched to (bypass, as the
                    // team's sessions start); then a line under the list says where it is picked.
                    for (mode in menuPermissionModes(s.agent, s.permission_mode)) {
                        val m = permission(s.agent, mode) ?: continue
                        DropdownMenuItem(
                            text = { Text(m.name, fontWeight = if (mode == s.permission_mode) FontWeight.SemiBold else FontWeight.Normal) },
                            leadingIcon = { Icon(m.icon, null) },
                            trailingIcon = { if (mode == s.permission_mode) Icon(Icons.Rounded.Check, null, tint = p.ink) },
                            onClick = { changeMode(mode) },
                        )
                    }
                    startOnlyHint(s.agent, s.permission_mode)?.let {
                        // Balanced: in the menu's width, the line otherwise leaves "限）" alone on the last row.
                        Text(it, style = MaterialTheme.typography.bodySmall.copy(lineBreak = BalancedLines), color = p.textSecondary,
                            modifier = Modifier.widthIn(max = 280.dp).padding(horizontal = Space.l, vertical = Space.s))
                    }
                }
            }
        }
        // The context opens the usage, where it can be compacted (docs/ui-polish.md §5).
        if (s.context_window > 0) {
            val f = contextFraction(s.context_tokens, s.context_window)
            AssistChip(
                onClick = { usageOpen = true }, border = null, shape = CircleShape,
                colors = AssistChipDefaults.assistChipColors(containerColor = p.chip, labelColor = p.textSecondary),
                modifier = Modifier.semantics { contentDescription = "看上下文用量"; stateDescription = "${percent(f)}%" },
                label = {
                    Row(
                        Modifier.clearAndSetSemantics {}, verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(Space.s),
                    ) {
                        Bar(f, meterColor(f), Modifier.width(36.dp))
                        Text("${percent(f)}%")
                    }
                },
            )
        }
        // What it left running (docs/protocol.md §6.7).
        val running = if (s.host_status == HostStatus.HOST_STATUS_NOT_RUNNING) 0 else s.background.count { it.state == "running" }
        if (running > 0) Chip(Icons.Rounded.Timelapse, "后台 $running", "看后台任务") { backgroundOpen = true }
    }

    /** Closes a sheet, then does what it asked for: the next one opens on the page, not over the sheet. */
    fun after(sheet: SheetState, close: () -> Unit, then: () -> Unit) {
        scope.launch { sheet.hide() }.invokeOnCompletion {
            close()
            then()
        }
    }
    if (backgroundOpen) {
        ModalBottomSheet(onDismissRequest = { backgroundOpen = false }, sheetState = backgroundSheet, containerColor = p.card) {
            BackgroundPanel(s, taskStop, stopping) { ask -> after(backgroundSheet, { backgroundOpen = false }) { stopAsk = ask } }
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
        ModalBottomSheet(onDismissRequest = { models = false }, sheetState = modelSheet, containerColor = p.card) {
            ModelPanel(s, model, close = { after(modelSheet, { models = false }) {} }) { m ->
                after(modelSheet, { models = false }) { relaunchAsk = m }
            }
        }
    }
    relaunchAsk?.let { m ->
        AlertDialog(
            onDismissRequest = { relaunchAsk = null },
            title = { Text("重开会话换成 ${modelName(m.label)}？") },
            text = { Text("agent 先退出，再带着这个模型接着这段对话") },
            confirmButton = { TextButton({ relaunchAsk = null; relaunch(m) }) { Text("重开会话") } },
            dismissButton = { TextButton({ relaunchAsk = null }) { Text("取消") } },
        )
    }
    if (usageOpen) {
        ModalBottomSheet(onDismissRequest = { usageOpen = false }, sheetState = usageSheet, containerColor = p.card) {
            UsagePanel(s, usage, compacting = changing, onCompact = if (canChange) ({ after(usageSheet, { usageOpen = false }) { compact() } }) else null)
        }
    }
}

/**
 * One chip in the row: a symbol, a word, and a hint of a menu when it opens one. Material's chip takes
 * 48 dp to hit; a screen reader hears what it does and what it is now, "换模型，Opus 5.5" (docs/ui-polish.md §5).
 */
@Composable
private fun Chip(
    icon: ImageVector, text: String, name: String, tint: Color? = null, menu: Boolean = false, enabled: Boolean = true,
    onClick: () -> Unit,
) {
    val p = palette
    AssistChip(
        onClick = onClick, enabled = enabled, border = null, shape = CircleShape,
        modifier = Modifier.semantics { contentDescription = name; stateDescription = text },
        colors = AssistChipDefaults.assistChipColors(
            containerColor = p.chip, labelColor = tint ?: p.text, leadingIconContentColor = tint ?: p.textSecondary,
            disabledContainerColor = p.chip, disabledLabelColor = tint ?: p.text, disabledLeadingIconContentColor = tint ?: p.textSecondary,
        ),
        label = {
            Row(Modifier.clearAndSetSemantics {}, verticalAlignment = Alignment.CenterVertically) {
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

/**
 * The models the agent offers, read from its own list on the computer; the pick is for this session only.
 * One that needs the session started again goes to [onRelaunch], which asks first.
 */
@Composable
private fun ModelPanel(s: SessionSummary, model: SessionModel, close: () -> Unit, onRelaunch: (ModelOption) -> Unit) {
    val p = palette
    val scope = rememberCoroutineScope()
    val haptics = LocalHapticFeedback.current
    var models by remember { mutableStateOf<List<ModelOption>?>(null) }
    var error by remember { mutableStateOf<String?>(null) }
    var pending by remember { mutableStateOf<String?>(null) }
    val busy = s.state == SessionState.SESSION_STATE_WORKING
    LaunchedEffect(Unit) {
        if (busy) return@LaunchedEffect
        val (list, err) = model.listModels()
        models = list
        error = err?.let { "没读到模型列表：$it" }
    }

    fun change(label: String) {
        pending = label
        error = null
        scope.launch {
            val err = model.setOptions(model = label)
            pending = null
            if (err == null) {
                haptics.performHapticFeedback(HapticFeedbackType.Confirm)
                close()
            } else {
                error = "模型没换成：$err"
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
        Text("模型", style = MaterialTheme.typography.titleMedium, color = p.text, modifier = Modifier.padding(horizontal = Space.xl, vertical = Space.s))
        error?.let { NoticeLine(it, NoticeKind.ERROR, Modifier.padding(horizontal = Space.xl), filled = false) }
        when {
            busy -> Text("Agent 工作中，做完再换", style = MaterialTheme.typography.bodyMedium, color = p.textSecondary, modifier = Modifier.padding(horizontal = Space.xl))
            models == null && error == null -> Box(Modifier.fillMaxWidth().padding(Space.xl), contentAlignment = Alignment.Center) {
                CircularProgressIndicator(Modifier.size(22.dp), strokeWidth = 2.dp, color = p.textTertiary)
            }
            else -> {
                val (more, own) = models.orEmpty().partition { it.relaunch }
                for (m in own) ModelRow(m, m.label) { change(m.label) }
                if (more.isNotEmpty()) {
                    Text(
                        "重开会话才能用", style = MaterialTheme.typography.labelMedium, color = p.textSecondary,
                        modifier = Modifier.padding(start = Space.xl, end = Space.xl, top = Space.l, bottom = Space.xs),
                    )
                    for (m in more) ModelRow(m, modelName(m.label)) { onRelaunch(m) }
                }
            }
        }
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
    "agent" -> Icons.Rounded.SmartToy to "子 agent"
    "monitor" -> Icons.Rounded.Sensors to "监视"
    else -> Icons.Rounded.Timelapse to t.kind
}

@Composable
private fun BackgroundRow(t: BackgroundTask, stopping: Boolean = false, action: @Composable () -> Unit = {}) {
    val p = palette
    val (icon, kind) = taskKind(t)
    val state = when (t.state) {
        "running" -> if (stopping) "停止中…" else "在跑"
        "completed" -> "完成"
        "failed" -> "失败"
        "stopped" -> "已停止"
        else -> t.state
    }
    val now = System.currentTimeMillis()
    val whenText = if (t.state == "running") "已跑 " + duration(now - t.started_at_ms) else ago(t.ended_at_ms)
    // Running is said in words; only a failure is coloured, as an error (docs/ui-guidelines.md 4.3).
    val tone = if (t.state == "failed") p.danger else p.textSecondary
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

/** The context and the accounts' limits; compacting is here, as 「压缩上下文」 ([onCompact] closes the sheet first; none where the environment cannot). */
@Composable
private fun UsagePanel(s: SessionSummary, usage: AgentUsage?, compacting: Boolean, onCompact: (() -> Unit)?) {
    val p = palette
    val f = contextFraction(s.context_tokens, s.context_window)
    val busy = s.state == SessionState.SESSION_STATE_WORKING
    Column(
        Modifier.fillMaxWidth().verticalScroll(rememberScrollState()).navigationBarsPadding()
            .padding(start = Space.xl, end = Space.xl, bottom = Space.xl),
        verticalArrangement = Arrangement.spacedBy(Space.l),
    ) {
        Column(verticalArrangement = Arrangement.spacedBy(Space.s)) {
            Text("上下文", style = MaterialTheme.typography.labelMedium, color = p.textSecondary)
            Row(verticalAlignment = Alignment.Bottom) {
                Text("${percent(f)}%", style = MaterialTheme.typography.headlineSmall, color = p.text)
                Spacer(Modifier.weight(1f))
                Text("${tokens(s.context_tokens)} / ${tokens(s.context_window)}", style = MaterialTheme.typography.bodyMedium, color = p.textSecondary)
            }
            LinearProgressIndicator(progress = { f }, Modifier.fillMaxWidth(), color = meterColor(f), trackColor = p.separator)
            if (onCompact != null) OutlinedButton(onClick = onCompact, enabled = !compacting && !busy) {
                Icon(Icons.Rounded.Compress, null, modifier = Modifier.size(18.dp))
                Spacer(Modifier.width(Space.s))
                Text("压缩上下文")
            }
            if (onCompact != null && busy) Text("Agent 工作中，做完再压缩", style = MaterialTheme.typography.labelSmall, color = p.textSecondary)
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
    val large = largeText()
    Column(verticalArrangement = Arrangement.spacedBy(Space.xs)) {
        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Space.s)) {
            Text(accountName(a), style = MaterialTheme.typography.bodyLarge, fontWeight = FontWeight.Medium, color = if (faded) p.textTertiary else p.text)
            if (current) Tag("当前")
            Spacer(Modifier.weight(1f))
            accountState(a)?.let {
                Text(it, style = MaterialTheme.typography.labelSmall, color = if (faded) p.danger else p.warning)
            }
        }
        for (q in a.windows) {
            val over = q.resets_at_ms > 0 && q.resets_at_ms <= now
            val used = if (over) 0.0 else q.used_percent
            val f = (used / 100).toFloat()
            if (large) {
                Column(verticalArrangement = Arrangement.spacedBy(Space.xs)) {
                    Row(horizontalArrangement = Arrangement.spacedBy(Space.s)) {
                        Text(windowName(q), style = MaterialTheme.typography.labelSmall, color = p.textSecondary, modifier = Modifier.weight(1f))
                        Text("${used.roundToInt()}%", style = MaterialTheme.typography.labelSmall, color = p.text)
                    }
                    Bar(f, meterColor(f), Modifier.fillMaxWidth())
                    if (!over) Text(clock(q.resets_at_ms), style = MaterialTheme.typography.labelSmall, color = p.textSecondary)
                }
            } else {
                // Columns at least as wide as their usual words, wider when the words are (3.5).
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Space.s)) {
                    Text(windowName(q), style = MaterialTheme.typography.labelSmall, color = p.textSecondary, modifier = Modifier.widthIn(min = 64.dp))
                    Bar(f, meterColor(f), Modifier.weight(1f))
                    Text("${used.roundToInt()}%", style = MaterialTheme.typography.labelSmall, color = p.text, modifier = Modifier.widthIn(min = 36.dp))
                    Text(if (over) "" else clock(q.resets_at_ms), style = MaterialTheme.typography.labelSmall, color = p.textSecondary,
                        modifier = Modifier.widthIn(min = 80.dp))
                }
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

/** A background task's notification started the turn: as a wakeup's, with the task's icon (docs/ui-guidelines.md 1.9). */
@Composable
fun TaskLine(text: String) {
    val p = palette
    Column(Modifier.fillMaxWidth().padding(vertical = Space.xs), verticalArrangement = Arrangement.spacedBy(2.dp)) {
        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Space.xs)) {
            Icon(Icons.Rounded.Timelapse, null, tint = p.textSecondary, modifier = Modifier.size(14.dp))
            Text("后台任务", style = MaterialTheme.typography.labelMedium, color = p.textSecondary)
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

/**
 * The permission menu's modes: those the app switches to, then the session's own when only a start picks it
 * (bypass, full access: the team's sessions start in them, docs/architecture.md §5.8), ticked though not to
 * be switched back to.
 */
fun menuPermissionModes(agent: String, current: String): List<String> {
    val modes = permissionModes(agent)
    return if (startOnly(agent, current)) modes + current else modes
}

/** A mode that lets everything through and the menu does not switch to: only starting a session picks it. */
fun startOnly(agent: String, mode: String): Boolean =
    permissionModes(agent).isNotEmpty() && permission(agent, mode)?.loud == true && mode !in permissionModes(agent)

/** Under the permission menu while the session runs in such a mode: where it is picked instead; null otherwise. */
fun startOnlyHint(agent: String, current: String): String? =
    if (startOnly(agent, current)) "${permission(agent, current)!!.name} 只能在开会话时选（新建会话里的权限）" else null

/** Lines of about one length, for a short note in a narrow place. */
private val BalancedLines = LineBreak(LineBreak.Strategy.Balanced, LineBreak.Strictness.Strict, LineBreak.WordBreak.Default)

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
            "workspace-write" -> if (parts.getOrNull(2) == "auto_review") Permission("approve for me", Icons.Rounded.AutoFixHigh)
                else Permission("ask for approval", Icons.Rounded.PanTool)
            "danger-full-access" -> Permission("full access", Icons.Rounded.GppMaybe, loud = true)
            else -> Permission(mode, Icons.Rounded.Shield)
        }
    }
    return when (mode) {
        "default" -> Permission("manual", Icons.Rounded.PanTool)
        "acceptEdits", "accept-edits" -> Permission("accept edits", Icons.Rounded.EditNote)
        "plan" -> Permission("plan", Icons.Rounded.Checklist)
        "auto" -> Permission("auto", Icons.Rounded.AutoFixHigh)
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
