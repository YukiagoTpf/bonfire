package app.bonfire.ui

import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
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
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.rounded.KeyboardArrowRight
import androidx.compose.material.icons.rounded.Computer
import androidx.compose.material.icons.rounded.MoreHoriz
import androidx.compose.material.icons.rounded.PushPin
import androidx.compose.material.icons.outlined.PushPin
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.rotate
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import app.bonfire.data.EnvCaps
import app.bonfire.data.HubState
import app.bonfire.data.Placed
import app.bonfire.data.Project
import app.bonfire.data.Projects
import app.bonfire.data.placed
import app.bonfire.net.LinkStatus
import app.bonfire.ui.theme.Motion
import app.bonfire.ui.theme.Mono
import app.bonfire.ui.theme.Space
import app.bonfire.ui.theme.palette
import bonfire.v1.EnvStatus

/** The project list's actions besides opening a project: the search's actions need them. */
class ListActions(
    val onNewSession: ((NewSessionSeed) -> Unit)?,
    val onNotifySettings: () -> Unit,
    val onUpdates: () -> Unit,
    val onAddHub: () -> Unit,
    /** The avatar settings: the mode, the persona pictures (docs/layout.md §5). */
    val onAvatars: () -> Unit,
)

/**
 * The 项目 tab (docs/layout.md §3.2): a search over projects, sessions,
 * machines and actions; then the pinned projects, the latest ones and all
 * of them by name.
 */
@Composable
fun ProjectsScreen(
    live: List<HubState>, pins: Pins, onOpen: OpenSession, onProject: (String) -> Unit, actions: ListActions,
    selected: String?, selectedProject: String? = null,
) {
    val listState = rememberLazyListState()
    val steady = rememberSteady(live, listState)
    val states = steady.states
    val now = rememberNow()
    val p = palette
    var query by rememberSaveable { mutableStateOf("") }
    var showAll by rememberSaveable { mutableStateOf(false) }
    val all = placed(states, now)
    val projects = Projects.group(all)
    val byName = projects.associateBy { it.name }
    val pinned = pins.names.mapNotNull { byName[it] }
    val recent = Projects.recent(projects.filter { it.name !in pins })
    val searching = query.isNotBlank()

    Box(Modifier.fillMaxSize().background(p.page), contentAlignment = Alignment.TopCenter) {
        LazyColumn(
            Modifier.widthIn(max = 720.dp).fillMaxSize().then(steady.watch),
            state = listState,
            contentPadding = PaddingValues(start = Space.xl, end = Space.xl, bottom = Space.xxxl),
        ) {
            item(key = "header") {
                TabHeader("项目", null) {
                    actions.onNewSession?.let { start -> NewSessionButton { start(NewSessionSeed()) } }
                }
            }
            item(key = "search") { SearchField(query, "搜索项目、会话、电脑", Modifier.animateItem()) { query = it } }
            if (searching) {
                // What a search can do besides finding things (docs/ui-polish.md U10).
                val found = searchActions(query, states, actions.onNewSession, actions.onNotifySettings, actions.onUpdates, actions.onAddHub, actions.onAvatars)
                val foundProjects = projects.filter { it.name.contains(query.trim(), ignoreCase = true) }
                val foundSessions = all.filter { matchesQuery(it, query) }
                    .sortedWith(compareBy<Placed> { app.bonfire.data.pageRank(it) }.thenByDescending { it.s.updated_at_ms })
                if (found.isNotEmpty()) {
                    item(key = "actions") {
                        Column(Modifier.animateItem().fillMaxWidth().padding(top = Space.s, bottom = Space.m)) {
                            found.forEachIndexed { i, a -> ActionRow(a.icon, a.title, i == 0, i == found.lastIndex, onClick = a.run) }
                        }
                    }
                }
                if (foundProjects.isNotEmpty()) {
                    item(key = "found-projects") { SectionHeader("项目", Modifier.animateItem()) }
                    projectRows("fp", foundProjects, now, pins, onProject, selectedProject)
                }
                if (foundSessions.isNotEmpty()) {
                    item(key = "found-sessions") { SectionHeader("会话", Modifier.animateItem()) }
                    sessionRows("fs", foundSessions, now, selected, onOpen)
                }
                if (found.isEmpty() && foundProjects.isEmpty() && foundSessions.isEmpty()) {
                    item(key = "no-results") {
                        Text("没有「${query.trim()}」的结果", style = MaterialTheme.typography.bodyMedium, color = p.textSecondary,
                            modifier = Modifier.animateItem().padding(vertical = Space.xxl).fillMaxWidth(), textAlign = TextAlign.Center)
                    }
                }
            } else {
                if (pinned.isNotEmpty()) {
                    item(key = "pinned") { SectionHeader("置顶", Modifier.animateItem()) }
                    projectRows("pin", pinned, now, pins, onProject, selectedProject)
                }
                if (recent.isNotEmpty()) {
                    item(key = "recent") { SectionHeader("最近", Modifier.animateItem()) }
                    projectRows("rec", recent, now, pins, onProject, selectedProject)
                }
                if (projects.isNotEmpty()) {
                    item(key = "all") { FoldHeader("全部 ${projects.size} 个项目", showAll, Modifier.animateItem()) { showAll = !showAll } }
                    if (showAll) projectRows("all", projects, now, pins, onProject, selectedProject)
                } else if (states.any { it.fleet.machines.isNotEmpty() }) {
                    item(key = "none") {
                        Column(
                            Modifier.animateItem().padding(vertical = Space.xxl).fillMaxWidth(),
                            horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(Space.l),
                        ) {
                            Text("没有会话，项目会在会话开过以后出现", style = MaterialTheme.typography.bodyMedium, color = p.textSecondary, textAlign = TextAlign.Center)
                            actions.onNewSession?.let { start -> Capsule("新建会话", { start(NewSessionSeed()) }, emphasized = true) }
                        }
                    }
                }
            }
            item(key = "end") { Spacer(Modifier.navigationBarsPadding()) }
        }
    }
}

fun LazyListScope.projectRows(
    section: String, list: List<Project>, now: Long, pins: Pins, onProject: (String) -> Unit, selected: String?, showMachines: Boolean = true,
) {
    itemsIndexed(list, key = { _, pr -> "$section-${pr.name}" }) { i, pr ->
        ProjectRow(
            pr, now, first = i == 0, last = i == list.lastIndex, pinned = pr.name in pins, selected = pr.name == selected, showMachines = showMachines,
            modifier = Modifier.animateItem(fadeInSpec = Motion.smooth(), placementSpec = Motion.smooth(), fadeOutSpec = Motion.snappy()),
            onPin = { pins.toggle(pr.name) },
        ) { onProject(pr.name) }
    }
}

/** A section title that folds what is under it; [inset]: one level in, under another such title. */
@Composable
fun FoldHeader(text: String, open: Boolean, modifier: Modifier = Modifier, inset: Boolean = false, onToggle: () -> Unit) {
    val p = palette
    val turn by animateFloatAsState(if (open) 90f else 0f, Motion.snappy(), label = "chevron")
    Row(
        modifier.fillMaxWidth().padding(top = if (inset) Space.xs else Space.l).clickable(onClick = onToggle)
            .padding(start = if (inset) Space.l else Space.xs, end = Space.xs, top = Space.m, bottom = Space.m),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Text(text, style = MaterialTheme.typography.labelMedium, color = p.textSecondary, modifier = Modifier.weight(1f))
        Icon(Icons.AutoMirrored.Rounded.KeyboardArrowRight, if (open) "收起" else "展开", tint = p.textTertiary,
            modifier = Modifier.size(18.dp).rotate(turn))
    }
}

/** Where a project's new session starts: its latest session's machine, directory and workspace, among those that can start one. */
fun projectSeed(project: Project, states: List<HubState>, hubId: String? = null, machineId: String? = null, envId: String? = null): NewSessionSeed? {
    val from = project.sessions.sortedByDescending { it.s.updated_at_ms }.firstOrNull { pl ->
        val h = states.firstOrNull { it.account.hubId == pl.hubId } ?: return@firstOrNull false
        val r = pl.s.ref
        (hubId == null || pl.hubId == hubId) && (machineId == null || r?.machine_id == machineId) && (envId == null || r?.env_id == envId) &&
            h.account.role == "owner" && h.status is LinkStatus.Online &&
            h.fleet.envs["${r?.machine_id}/${r?.env_id}"]?.let { it.status == EnvStatus.ENV_STATUS_ONLINE && EnvCaps.of(it).start } == true
    } ?: return null
    val r = from.s.ref
    return NewSessionSeed(
        hubId = from.hubId, machineId = r?.machine_id.orEmpty(), envId = r?.env_id.orEmpty(), cwd = from.s.cwd,
        workspace = from.s.workspace_name,
    )
}

/**
 * A project's page (docs/layout.md §3.3): where it is, a button to start a
 * session in it, its running sessions by state and, folded, those that ended.
 */
@Composable
fun ProjectPage(
    live: List<HubState>, name: String, pins: Pins, onBack: (() -> Unit)?, onOpen: OpenSession,
    onNewSession: ((NewSessionSeed) -> Unit)?, selected: String?,
) {
    val listState = rememberLazyListState()
    val steady = rememberSteady(live, listState)
    val states = steady.states
    val now = rememberNow()
    val p = palette
    val project = Projects.group(placed(states, now).filter { it.project == name }).firstOrNull()
    var showEnded by rememberSaveable(name) { mutableStateOf(false) }
    // Groups the user opened or folded; the others go by whether something in them is going.
    val folds = remember(name) { mutableStateMapOf<String, Boolean>() }
    var menu by remember { mutableStateOf(false) }
    // Every place it has run that can start a session now, for "在 X 上新建会话".
    val places = project?.sessions.orEmpty().map { Triple(it.hubId, it.s.ref?.machine_id.orEmpty(), it.s.ref?.env_id.orEmpty()) }.distinct()
        .mapNotNull { (hub, m, e) -> project?.let { pr -> projectSeed(pr, states, hub, m, e) }?.let { seed -> seed to placeLabel(states, hub, m, e) } }
    val seed = project?.let { projectSeed(it, states) }

    Column(Modifier.fillMaxSize().background(p.page)) {
        PageHeader(
            title = name, onBack = onBack,
            leading = { ProjectAvatar(name, project?.face, 36.dp) },
            subtitle = {
                val machines = project?.machines.orEmpty()
                if (machines.isNotEmpty()) {
                    Text(machines.joinToString(" · "), style = MaterialTheme.typography.labelSmall, color = p.textSecondary,
                        maxLines = 1, overflow = TextOverflow.Ellipsis)
                }
            },
            actions = {
                val on = name in pins
                RoundIcon(if (on) Icons.Rounded.PushPin else Icons.Outlined.PushPin, if (on) "取消置顶" else "置顶", { pins.toggle(name) },
                    tint = if (on) p.text else p.textSecondary)
                if (onNewSession != null && places.size > 1) Box {
                    RoundIcon(Icons.Rounded.MoreHoriz, "$name 的更多操作", { menu = true })
                    DropdownMenu(menu, onDismissRequest = { menu = false }) {
                        for ((s, label) in places) {
                            DropdownMenuItem(
                                text = { Text("在 $label 上新建会话") }, leadingIcon = { Icon(Icons.Rounded.Computer, null) },
                                onClick = { menu = false; onNewSession(s) },
                            )
                        }
                    }
                }
            },
        )
        Box(Modifier.weight(1f).fillMaxWidth(), contentAlignment = Alignment.TopCenter) {
            LazyColumn(
                Modifier.widthIn(max = 720.dp).fillMaxSize().then(steady.watch),
                state = listState,
                contentPadding = PaddingValues(start = Space.xl, end = Space.xl, bottom = Space.xxxl),
            ) {
                val dirs = project?.dirs.orEmpty()
                if (dirs.isNotEmpty()) {
                    item(key = "dirs") {
                        Column(Modifier.padding(start = Space.xs, top = Space.xs, bottom = Space.s), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                            for (d in dirs.take(3)) Text(d, style = Mono, color = p.textSecondary, maxLines = 1, overflow = TextOverflow.MiddleEllipsis)
                            if (dirs.size > 3) Text("还有 ${dirs.size - 3} 个目录", style = MaterialTheme.typography.labelSmall, color = p.textTertiary)
                        }
                    }
                }
                if (onNewSession != null && seed != null) {
                    item(key = "start") {
                        Row(Modifier.padding(top = Space.m, bottom = Space.xs)) {
                            Capsule("在这个项目里新建会话", { onNewSession(seed) }, emphasized = true)
                        }
                    }
                }
                val running = project?.running.orEmpty()
                val ended = project?.ended.orEmpty()
                if (running.isNotEmpty()) {
                    item(key = "running") { SectionHeader("在跑", Modifier.animateItem()) }
                    // Folded by what their host files them under (a plugin's kinds, docs/layout.md §6); a group
                    // with something going opens by itself, until the user folds it.
                    for (g in project?.groups.orEmpty()) {
                        if (g.name.isEmpty()) {
                            sessionRows("r", g.sessions, now, selected, onOpen, showProject = false)
                            continue
                        }
                        val open = folds[g.name] ?: g.active
                        item(key = "g-${g.name}") {
                            FoldHeader("${g.name} · ${g.sessions.size}", open, Modifier.animateItem()) { folds[g.name] = !open }
                        }
                        if (!open) continue
                        if (g.subgroups.isEmpty()) {
                            sessionRows("r-${g.name}", g.sessions, now, selected, onOpen, showProject = false)
                            continue
                        }
                        // One level more inside (docs/ui-guidelines.md 7.6): indented, folded the same way.
                        for (sub in g.subgroups) {
                            if (sub.name.isEmpty()) {
                                sessionRows("r-${g.name}", sub.sessions, now, selected, onOpen, showProject = false)
                                continue
                            }
                            val key = g.name + "\u0000" + sub.name
                            val subOpen = folds[key] ?: sub.active
                            item(key = "g-$key") {
                                FoldHeader("${sub.name} · ${sub.sessions.size}", subOpen, Modifier.animateItem(), inset = true) { folds[key] = !subOpen }
                            }
                            if (subOpen) sessionRows("r-$key", sub.sessions, now, selected, onOpen, showProject = false)
                        }
                    }
                }
                if (ended.isNotEmpty()) {
                    item(key = "ended") { FoldHeader("已结束 ${ended.size} 个", showEnded, Modifier.animateItem()) { showEnded = !showEnded } }
                    if (showEnded) sessionRows("e", ended, now, selected, onOpen, showProject = false)
                }
                if (project == null) {
                    item(key = "gone") {
                        Text("没有这个项目的会话", style = MaterialTheme.typography.bodyMedium, color = p.textSecondary,
                            modifier = Modifier.padding(vertical = Space.xxl).fillMaxWidth(), textAlign = TextAlign.Center)
                    }
                }
                item(key = "end") { Spacer(Modifier.navigationBarsPadding()) }
            }
        }
    }
}

/** A machine, or one of its environments: "my-mac", "my-pc · wsl:Ubuntu". */
fun placeLabel(states: List<HubState>, hubId: String, machineId: String, envId: String): String {
    val m = states.firstOrNull { it.account.hubId == hubId }?.fleet?.machines?.get(machineId)?.name ?: machineId
    return if (envId == "native" || envId.isEmpty()) m else "$m · $envId"
}
