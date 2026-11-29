package app.bonfire.ui

import androidx.compose.ui.text.style.TextAlign
import androidx.compose.material.icons.rounded.SmartToy
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.expandVertically
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.shrinkVertically
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.rounded.ArrowDropDown
import androidx.compose.material.icons.rounded.Check
import androidx.compose.material.icons.rounded.Computer
import androidx.compose.material.icons.rounded.CreateNewFolder
import androidx.compose.material.icons.rounded.Folder
import androidx.compose.material.icons.rounded.Keyboard
import androidx.compose.material.icons.rounded.LocalFireDepartment
import androidx.compose.material.icons.rounded.Memory
import androidx.compose.material.icons.rounded.PanTool
import androidx.compose.material.icons.rounded.Psychology
import androidx.compose.material.icons.rounded.UnfoldMore
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.AssistChip
import androidx.compose.material3.AssistChipDefaults
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateListOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.listSaver
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.platform.LocalHapticFeedback
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import app.bonfire.data.EnvCaps
import app.bonfire.data.Files
import app.bonfire.data.HubState
import app.bonfire.data.OutgoingFile
import app.bonfire.data.Hubs
import app.bonfire.data.key
import app.bonfire.data.shows
import app.bonfire.net.HubError
import app.bonfire.net.LinkStatus
import app.bonfire.ui.theme.Motion
import app.bonfire.ui.theme.Radius
import app.bonfire.ui.theme.Space
import app.bonfire.ui.theme.palette
import app.bonfire.ui.theme.text
import bonfire.v1.EnvStatus
import bonfire.v1.Envelope
import bonfire.v1.HostStatus
import bonfire.v1.Launcher
import bonfire.v1.ListLaunchers
import bonfire.v1.ListModels
import bonfire.v1.ModelOption
import bonfire.v1.StartSession
import kotlinx.coroutines.launch

/** What the welcome page starts with picked: from a session's menu, the same machine, project and agent. */
data class NewSessionSeed(
    val hubId: String = "",
    val machineId: String = "",
    val envId: String = "",
    val cwd: String = "",
    val launcher: String = "",
    /** For sessions not started from a launcher: the first launcher of it. */
    val agent: String = "",
    /** The herdr workspace, from a project's page; "": the one named like the directory (docs/layout.md §3.3). */
    val workspace: String = "",
) {
    fun places(hub: String, machine: String, env: String) = hubId == hub && machineId == machine && envId == env

    companion object {
        val Saver = listSaver<NewSessionSeed?, String>(
            save = { s -> s?.let { listOf(it.hubId, it.machineId, it.envId, it.cwd, it.launcher, it.agent, it.workspace) }.orEmpty() },
            restore = { l -> if (l.size == 7) NewSessionSeed(l[0], l[1], l[2], l[3], l[4], l[5], l[6]) else null },
        )
    }
}

/** An environment a session can start in. */
private data class Place(val hub: HubState, val machineId: String, val envId: String, val label: String) {
    val key get() = "${hub.account.hubId}|$machineId|$envId"
}

/**
 * The welcome page (docs/features.md §3.11): a quiet page with, at the
 * bottom, the machine, the project and the agent, and a box for the first
 * message with the model, effort and permissions. Nothing starts until the
 * message goes; leaving before that leaves nothing behind.
 */
@Composable
fun NewSessionScreen(hubs: Hubs, states: List<HubState>, seed: NewSessionSeed, onBack: () -> Unit, onStart: (Starting) -> Unit) {
    val p = palette
    val scope = rememberCoroutineScope()
    val haptics = LocalHapticFeedback.current
    val now = System.currentTimeMillis()
    val places = states.filter { it.status is LinkStatus.Online && it.account.role == "owner" }.flatMap { h ->
        // Only where a session can start: herdr, or a plugin that says it can (docs/protocol.md §11.11).
        h.fleet.envs.values.filter { it.status == EnvStatus.ENV_STATUS_ONLINE && EnvCaps.of(it).start && states.shows(h, it.machine_id, now) }
            .sortedWith(compareBy({ it.machine_id }, { it.env_id }))
            .map { e ->
                val m = h.fleet.machines[e.machine_id]?.name ?: e.machine_id
                Place(h, e.machine_id, e.env_id, if (e.env_id == "native") m else "$m · ${e.env_id}")
            }
    }
    // By key: the fleet behind a place changes all the time.
    var placeKey by remember {
        mutableStateOf((places.firstOrNull { seed.places(it.hub.account.hubId, it.machineId, it.envId) } ?: places.firstOrNull())?.key)
    }
    val place = places.firstOrNull { it.key == placeKey }
    // Directories sessions there used, latest first.
    val recent = place?.let { pl ->
        pl.hub.fleet.sessions.values.filter { it.ref?.machine_id == pl.machineId && it.ref?.env_id == pl.envId && it.cwd.isNotBlank() }
            .sortedByDescending { it.updated_at_ms }.map { it.cwd }.distinct().take(10)
    }.orEmpty()

    var cwd by remember { mutableStateOf(seed.cwd.ifBlank { recent.firstOrNull().orEmpty() }) }
    var launchers by remember { mutableStateOf<List<Launcher>>(emptyList()) }
    var launcher by remember { mutableStateOf<String?>(null) }
    var models by remember { mutableStateOf<List<ModelOption>>(emptyList()) }
    var model by remember { mutableStateOf("") }
    var effort by remember { mutableStateOf("") }
    var mode by remember { mutableStateOf("") }
    var prompt by remember { mutableStateOf("") }
    var busy by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf<String?>(null) }
    var typingDir by remember { mutableStateOf<String?>(null) }
    var typingModel by remember { mutableStateOf<String?>(null) }
    // The herdr workspace to open the tab in; "": the one named like the project, made if missing (docs/features.md §2.2).
    var workspace by remember(placeKey) {
        // A project's own workspace, unless it is named like the directory anyway.
        val ws = seed.workspace.takeIf { place != null && seed.places(place.hub.account.hubId, place.machineId, place.envId) && it != lastComponent(seed.cwd) }
        mutableStateOf(ws.orEmpty())
    }
    var typingWorkspace by remember { mutableStateOf<String?>(null) }
    // Files for the first message, put on the picked computer as soon as picked (docs/features.md §3.11).
    val files = remember { mutableStateListOf<OutgoingFile>() }
    // The computer takes them: an older bonfire would start the session without them.
    var takesFiles by remember { mutableStateOf(false) }
    // The picked computer has no agents to start.
    var noLaunchers by remember { mutableStateOf(false) }
    val feedback = remember { Feedback() }
    // Workspaces with sessions running there.
    val workspaces = place?.let { pl ->
        pl.hub.fleet.sessions.values.filter {
            it.ref?.machine_id == pl.machineId && it.ref?.env_id == pl.envId && it.host_status != HostStatus.HOST_STATUS_NOT_RUNNING && it.workspace_name.isNotBlank()
        }.map { it.workspace_name }.distinct().sorted()
    }.orEmpty()

    val agent = launchers.firstOrNull { it.name == launcher }?.agent.orEmpty()
    val efforts = models.firstOrNull { it.label == model }?.efforts?.ifEmpty { null } ?: effortLevels(agent)
    // The agents are being read: the box keeps the chips' and the add key's places meanwhile, so that it does
    // not jump when they come.
    val readingAgents = place != null && launcher == null && error == null && !noLaunchers
    val canStart = !busy && place != null && launcher != null && cwd.isNotBlank() &&
        (prompt.isNotBlank() || files.isNotEmpty()) && files.all { it.sent != null }

    /** Puts a file on the picked computer, ahead of the first message. */
    fun upload(f: OutgoingFile) {
        f.job?.cancel()
        f.sent = null
        f.error = null
        f.progress = 0f
        val pl = place
        val link = pl?.let { hubs.link(it.hub.account.hubId) }
        if (pl == null || link == null) {
            f.error = "没连上 Firelink"
            return
        }
        f.job = scope.launch {
            try {
                f.sent = Files.uploadForNew(link, "${pl.machineId}/${pl.envId}", f) { f.progress = it }
            } catch (e: kotlinx.coroutines.CancellationException) {
                throw e
            } catch (e: Exception) {
                f.error = e.message ?: "传不上去"
            }
        }
    }

    LaunchedEffect(placeKey) {
        // What went to another computer goes again to this one, once it is known to take files.
        for (f in files) {
            f.job?.cancel()
            f.sent = null
        }
        val pl = place ?: return@LaunchedEffect
        val link = hubs.link(pl.hub.account.hubId) ?: return@LaunchedEffect
        // Another machine: its latest project, unless this is the seed's.
        if (!seed.places(pl.hub.account.hubId, pl.machineId, pl.envId) && cwd !in recent) cwd = recent.firstOrNull().orEmpty()
        val previous = launchers.firstOrNull { it.name == launcher }
        try {
            val reply = link.call(Envelope(list_launchers = ListLaunchers(machine_id = pl.machineId, env_id = pl.envId))).launcher_list
            val list = reply?.launchers.orEmpty()
            launchers = list
            // Keep what was picked when the new machine has it.
            launcher = (list.firstOrNull { it.name == launcher } ?: list.firstOrNull { it.name == seed.launcher }
                ?: list.firstOrNull { it.agent == (previous?.agent ?: seed.agent) } ?: list.firstOrNull())?.name
            error = null
            noLaunchers = list.isEmpty()
            takesFiles = reply?.takes_files == true
            if (takesFiles) {
                files.forEach(::upload)
            } else if (files.isNotEmpty()) {
                files.clear()
                feedback.failed("${pl.label} 上的 bonfire 太旧，带不了文件，已去掉")
            }
        } catch (e: HubError) {
            launchers = emptyList()
            launcher = null
            error = e.message
            noLaunchers = false
            takesFiles = false
            // Not known to take them: kept, with a retry each.
            for (f in files) f.error = "没读到这台电脑"
        }
    }
    // The models the agent offers there; a new agent starts from its own settings.
    LaunchedEffect(placeKey, launcher) {
        models = emptyList()
        model = ""
        effort = ""
        mode = ""
        val pl = place ?: return@LaunchedEffect
        val l = launcher ?: return@LaunchedEffect
        val link = hubs.link(pl.hub.account.hubId) ?: return@LaunchedEffect
        models = try {
            link.call(Envelope(list_models = ListModels(machine_id = pl.machineId, env_id = pl.envId, launcher = l))).model_list?.models.orEmpty()
        } catch (e: HubError) {
            emptyList()
        }
    }

    fun pickModel(m: String) {
        model = m
        val offered = models.firstOrNull { it.label == m }?.efforts?.ifEmpty { null } ?: effortLevels(agent)
        if (effort.isNotEmpty() && effort !in offered) effort = ""
    }

    // The session's page shows at once; it starts there (Starting).
    fun start() {
        val pl = place ?: return
        val l = launcher ?: return
        val req = StartSession(
            machine_id = pl.machineId, env_id = pl.envId, cwd = cwd.trim(), launcher = l, prompt = prompt.trim(),
            model = model, effort = effort, permission_mode = mode, workspace = workspace,
            attachments = files.mapNotNull { it.sent },
        )
        val who = agentLabel(agent).ifBlank { launchers.firstOrNull { it.name == l }?.description?.ifBlank { null } ?: l }
        haptics.performHapticFeedback(HapticFeedbackType.Confirm)
        onStart(Starting(pl.hub.account.hubId, req, who, fileName(req.cwd)))
    }

    Column(Modifier.fillMaxSize().background(p.page).imePadding()) {
        PageHeader(title = "", onBack = if (busy) null else onBack)
        Box(Modifier.weight(1f).fillMaxWidth(), contentAlignment = Alignment.Center) {
            Column(horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(Space.m)) {
                Icon(Icons.Rounded.LocalFireDepartment, null, tint = p.textTertiary, modifier = Modifier.size(48.dp))
                when {
                    busy -> Text("正在启动，可能要几十秒……", style = MaterialTheme.typography.bodyMedium, color = p.textSecondary)
                    places.isEmpty() -> Text(
                        "没有在线的电脑。在电脑上运行 bonfire，或者去「电脑」看看哪台连不上", style = MaterialTheme.typography.bodyMedium,
                        color = p.textSecondary, textAlign = TextAlign.Center, modifier = Modifier.padding(horizontal = Space.xxl),
                    )
                }
            }
        }
        Column(
            Modifier.widthIn(max = 720.dp).fillMaxWidth().align(Alignment.CenterHorizontally)
                .padding(horizontal = Space.l).navigationBarsPadding().padding(bottom = Space.s),
            verticalArrangement = Arrangement.spacedBy(Space.m),
        ) {
            AnimatedVisibility(error != null, enter = fadeIn(), exit = fadeOut()) {
                NoticeLine("没读到这台电脑上的 agent：" + error.orEmpty(), NoticeKind.ERROR)
            }
            FeedbackLine(feedback)
            Column(Modifier.fillMaxWidth().clip(RoundedCornerShape(Radius.panel)).background(p.card)) {
                PickRow(Icons.Rounded.Computer, place?.label ?: "选择电脑", placeholder = place == null, enabled = !busy && places.isNotEmpty()) { close ->
                    for (pl in places) Choice(pl.label, on = pl.key == placeKey) { close(); placeKey = pl.key }
                }
                HorizontalDivider(color = p.separator, modifier = Modifier.padding(start = 54.dp))
                PickRow(
                    Icons.Rounded.Folder, if (cwd.isBlank()) "选择项目" else lastComponent(cwd),
                    detail = cwd.ifBlank { null }?.let { if (workspace.isEmpty()) it else "工作区 $workspace · $it" },
                    placeholder = cwd.isBlank(), enabled = !busy && place != null,
                ) { close ->
                    for (d in recent) Choice(lastComponent(d), d, on = d == cwd) { close(); cwd = d }
                    DropdownMenuItem(
                        text = { Text("输入目录…") }, leadingIcon = { Icon(Icons.Rounded.Keyboard, null) },
                        onClick = { close(); typingDir = cwd },
                    )
                    HorizontalDivider(color = p.separator)
                    Text("放进工作区", style = MaterialTheme.typography.labelMedium, color = p.textSecondary,
                        modifier = Modifier.padding(horizontal = Space.l, vertical = Space.s))
                    Choice("跟项目同名", on = workspace.isEmpty()) { close(); workspace = "" }
                    for (w in workspaces.filter { it != lastComponent(cwd) } + listOfNotNull(workspace.takeIf { it.isNotEmpty() && it !in workspaces })) {
                        Choice(w, on = w == workspace) { close(); workspace = w }
                    }
                    DropdownMenuItem(
                        text = { Text("新的工作区…") }, leadingIcon = { Icon(Icons.Rounded.CreateNewFolder, null) },
                        onClick = { close(); typingWorkspace = "" },
                    )
                }
                HorizontalDivider(color = p.separator, modifier = Modifier.padding(start = 54.dp))
                val l = launchers.firstOrNull { it.name == launcher }
                PickRow(
                    Icons.Rounded.SmartToy, l?.let(::launcherName) ?: if (place == null) "选择 agent" else "正在读这台电脑上的 agent…",
                    placeholder = l == null, enabled = !busy && launchers.isNotEmpty(),
                ) { close ->
                    for (x in launchers) Choice(launcherName(x), on = x.name == launcher) { close(); launcher = x.name }
                }
            }
            if (launcher != null || readingAgents) {
                val chips = !busy && launcher != null
                Row(Modifier.horizontalScroll(rememberScrollState()), horizontalArrangement = Arrangement.spacedBy(Space.s)) {
                    OptionChip(Icons.Rounded.Memory, if (model.isEmpty()) "模型" else modelName(model), chosen = model.isNotEmpty(), enabled = chips) { close ->
                        Choice("默认", "电脑上的设置", on = model.isEmpty()) { close(); pickModel("") }
                        HorizontalDivider(color = p.separator)
                        for (m in models) Choice(modelName(m.label), m.description, on = m.label == model) { close(); pickModel(m.label) }
                        if (model.isNotEmpty() && models.none { it.label == model }) Choice(model, on = true) { close() }
                        DropdownMenuItem(
                            text = { Text("输入名字…") }, leadingIcon = { Icon(Icons.Rounded.Keyboard, null) },
                            onClick = { close(); typingModel = model },
                        )
                    }
                    OptionChip(Icons.Rounded.Psychology, effort.ifEmpty { "强度" }, chosen = effort.isNotEmpty(), enabled = chips) { close ->
                        Choice("默认", "电脑上的设置", on = effort.isEmpty()) { close(); effort = "" }
                        HorizontalDivider(color = p.separator)
                        for (level in efforts) Choice(level, effortHint(level), on = level == effort) { close(); effort = level }
                    }
                    val modes = startPermissionModes(agent, herdr = place?.let { it.hub.fleet.caps(it.machineId, it.envId).herdr } == true)
                    if (modes.isNotEmpty()) {
                        val pm = permission(agent, mode)
                        OptionChip(pm?.icon ?: Icons.Rounded.PanTool, pm?.name ?: "权限", chosen = pm != null, enabled = chips,
                            tint = if (pm?.loud == true) p.warning else null) { close ->
                            Choice("默认", "电脑上的设置", on = mode.isEmpty()) { close(); mode = "" }
                            HorizontalDivider(color = p.separator)
                            for (m in modes) {
                                val x = permission(agent, m) ?: continue
                                Choice(x.name, if (x.loud) "什么都不问" else null, on = m == mode, icon = x.icon) { close(); mode = m }
                            }
                        }
                    }
                }
            }
            AnimatedVisibility(files.isNotEmpty(), enter = expandVertically(Motion.snappy()) + fadeIn(), exit = shrinkVertically(Motion.snappy()) + fadeOut()) {
                OutgoingFiles(files, onRemove = { it.job?.cancel(); files.remove(it) }, onRetry = ::upload, modifier = Modifier.fillMaxWidth())
            }
            Row(horizontalArrangement = Arrangement.spacedBy(Space.m), verticalAlignment = Alignment.Bottom) {
                // Photos, the camera, files: as on the session page, where the computer takes them.
                if (if (launcher == null) readingAgents else takesFiles) {
                    AddFilesKey(
                        enabled = !busy && place != null && launcher != null,
                        onPick = { feedback.clearOutcome(); files += it; upload(it) },
                        onFail = { feedback.failed(it) },
                    )
                }
                Box(
                    Modifier.weight(1f).padding(vertical = Space.xxs).heightIn(min = 44.dp).clip(RoundedCornerShape(Radius.panel)).background(p.card)
                        .padding(horizontal = Space.xl, vertical = Space.m),
                    contentAlignment = Alignment.CenterStart,
                ) {
                    if (prompt.isEmpty()) Text("输入首条消息", style = MaterialTheme.typography.bodyLarge, color = p.textTertiary, maxLines = 1)
                    BasicTextField(
                        value = prompt, onValueChange = { prompt = it }, enabled = !busy,
                        textStyle = MaterialTheme.typography.bodyLarge.copy(color = p.text),
                        cursorBrush = SolidColor(p.text), maxLines = 8,
                        modifier = Modifier.fillMaxWidth().heightIn(max = 180.dp),
                    )
                }
                SendKey("发送首条消息", enabled = canStart, onClick = ::start, busy = busy)
            }
        }
    }

    typingWorkspace?.let { draft ->
        TypeIn("新的工作区", "在电脑上新建一个这个名字的工作区", draft, "名字", onDone = { workspace = it.trim(); typingWorkspace = null }, onDismiss = { typingWorkspace = null })
    }
    typingDir?.let { draft ->
        TypeIn("项目目录", "电脑上的完整路径", draft, "/home/me/project", onDone = { cwd = it.trim(); typingDir = null }, onDismiss = { typingDir = null })
    }
    typingModel?.let { draft ->
        TypeIn("模型", "agent 认得的模型名字", draft, "模型名字", onDone = { pickModel(it.trim()); typingModel = null }, onDismiss = { typingModel = null })
    }
}

private fun lastComponent(path: String) = path.trimEnd('/', '\\').split('/', '\\').lastOrNull()?.ifBlank { null } ?: path

private fun launcherName(l: Launcher) = l.description.ifBlank { l.name }

/** The permission modes a session may start in, by the agent's names; unlike switching, these include letting everything through. */
fun startPermissionModes(agent: String, herdr: Boolean = false): List<String> = when (agent) {
    "claude" -> listOf("default", "acceptEdits", "plan", "auto", "bypassPermissions")
    "codex" -> listOf("on-request:read-only", "on-request:workspace-write", "on-request:workspace-write:auto_review", "never:danger-full-access")
    "agy" -> if (herdr) listOf("accept-edits", "auto", "plan") else emptyList()
    else -> emptyList()
}

/** One of the three picks: a symbol, the pick, and ⇕; a menu below it. */
@Composable
private fun PickRow(
    icon: ImageVector, text: String, detail: String? = null, placeholder: Boolean = false, enabled: Boolean = true,
    menu: @Composable ColumnScope.(close: () -> Unit) -> Unit,
) {
    val p = palette
    var open by remember { mutableStateOf(false) }
    Box {
        Row(
            Modifier.fillMaxWidth().clickable(enabled = enabled) { open = true }.padding(horizontal = Space.xl, vertical = Space.l),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Icon(icon, null, tint = p.textSecondary, modifier = Modifier.size(22.dp))
            Spacer(Modifier.width(Space.xl))
            Column(Modifier.weight(1f)) {
                Text(text, style = MaterialTheme.typography.bodyLarge, color = if (placeholder) p.textSecondary else p.text, maxLines = 1, overflow = TextOverflow.Ellipsis)
                detail?.let { Text(it, style = MaterialTheme.typography.bodySmall, color = p.textSecondary, maxLines = 1, overflow = TextOverflow.StartEllipsis) }
            }
            Icon(Icons.Rounded.UnfoldMore, null, tint = p.textTertiary, modifier = Modifier.size(20.dp))
        }
        DropdownMenu(open, onDismissRequest = { open = false }, containerColor = p.card) { menu { open = false } }
    }
}

/** A launch option above the box, with its menu; quiet until something is picked. */
@Composable
private fun OptionChip(
    icon: ImageVector, text: String, chosen: Boolean, enabled: Boolean, tint: Color? = null,
    menu: @Composable ColumnScope.(close: () -> Unit) -> Unit,
) {
    val p = palette
    var open by remember { mutableStateOf(false) }
    val fg = tint ?: if (chosen) p.text else p.textSecondary
    Box {
        AssistChip(
            onClick = { open = true }, enabled = enabled, border = null, shape = CircleShape,
            colors = AssistChipDefaults.assistChipColors(containerColor = p.chip, labelColor = fg, leadingIconContentColor = fg),
            label = {
                Row(verticalAlignment = Alignment.CenterVertically) {
                    Text(text, maxLines = 1, overflow = TextOverflow.Ellipsis)
                    Icon(Icons.Rounded.ArrowDropDown, null, tint = p.textTertiary, modifier = Modifier.size(18.dp))
                }
            },
            leadingIcon = { Icon(icon, null, modifier = Modifier.size(16.dp)) },
        )
        DropdownMenu(open, onDismissRequest = { open = false }, containerColor = p.card) { menu { open = false } }
    }
}

/** An item of a menu, with a line under it; ticked when picked. */
@Composable
private fun Choice(title: String, subtitle: String? = null, on: Boolean, icon: ImageVector? = null, onClick: () -> Unit) {
    val p = palette
    DropdownMenuItem(
        text = {
            Column {
                Text(title, style = MaterialTheme.typography.bodyLarge, fontWeight = if (on) FontWeight.SemiBold else FontWeight.Normal)
                if (!subtitle.isNullOrBlank()) Text(subtitle, style = MaterialTheme.typography.bodySmall, color = p.textSecondary)
            }
        },
        leadingIcon = icon?.let { { Icon(it, null) } },
        trailingIcon = { if (on) Icon(Icons.Rounded.Check, null, tint = p.ink) },
        onClick = onClick,
    )
}

/** A name typed in by hand. */
@Composable
private fun TypeIn(title: String, hint: String, initial: String, placeholder: String, onDone: (String) -> Unit, onDismiss: () -> Unit) {
    var value by remember { mutableStateOf(initial) }
    AlertDialog(
        onDismissRequest = onDismiss,
        title = { Text(title) },
        text = {
            Column(verticalArrangement = Arrangement.spacedBy(Space.m)) {
                Text(hint, style = MaterialTheme.typography.bodyMedium, color = palette.textSecondary)
                WellField(value, { value = it }, placeholder)
            }
        },
        confirmButton = { TextButton(onClick = { onDone(value) }) { Text("好") } },
        dismissButton = { TextButton(onClick = onDismiss) { Text("取消") } },
    )
}
