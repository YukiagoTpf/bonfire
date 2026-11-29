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
import androidx.compose.foundation.lazy.items
import app.bonfire.data.EnvCaps
import app.bonfire.data.Hubs
import app.bonfire.data.KeeperFrom
import app.bonfire.data.KeeperLine
import app.bonfire.data.ProjectHome
import app.bonfire.data.groupsOf
import app.bonfire.data.keeperPlace
import app.bonfire.data.keeperTargets
import app.bonfire.data.nowLine
import app.bonfire.data.parentOf
import app.bonfire.data.pickTarget
import app.bonfire.data.teamOf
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
    /** 首页规则 on the hubs (docs/layout.md §11.5). */
    val onHomeRules: () -> Unit = {},
)

/**
 * The 项目 tab (docs/layout.md §3.2): a search over projects, sessions,
 * machines and actions; then the pinned projects, the latest ones and all
 * of them by name.
 */
@Composable
fun ProjectsScreen(
    live: List<HubState>, pins: Pins, onOpen: OpenSession, onProject: (String) -> Unit, actions: ListActions,
    selected: String?, selectedProject: String? = null, onReconnect: ((String) -> Unit)? = null,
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
            val activeHub = states.firstOrNull()
            app.bonfire.data.Spaces.unreachableNotice(activeHub, now)?.let { line ->
                if (activeHub != null) {
                    item(key = "away") {
                        NoticeLine(
                            line,
                            NoticeKind.WARNING,
                            Modifier.animateItem().padding(top = Space.m),
                            onRetry = onReconnect?.let { reconnect -> { reconnect(activeHub.account.hubId) } },
                            retryLabel = "重连",
                        )
                    }
                }
            }
            if (searching) {
                // What a search can do besides finding things (docs/ui-polish.md U10).
                val found = searchActions(query, states, actions.onNewSession, actions.onNotifySettings, actions.onUpdates, actions.onAddHub, actions.onAvatars, actions.onHomeRules)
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
 * A project's page (docs/layout.md §11.4): where it is, its keepers (or
 * 跟 Keeper 说), its running leaders with their workers, the solo sessions
 * by attention and, folded, the finished ones (done leaders, archived).
 * [from]: the machine it was opened from, where 跟 Keeper 说 goes (§11.2);
 * without one, the project's latest place.
 */
@Composable
fun ProjectPage(
    hubs: Hubs, live: List<HubState>, name: String, pins: Pins, onBack: (() -> Unit)?, onOpen: OpenSession,
    onNewSession: ((NewSessionSeed) -> Unit)?, selected: String?, onAskKeeper: ((KeeperFrom) -> Unit)? = null,
    from: KeeperFrom? = null,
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
    val home = ProjectHome.of(project?.sessions.orEmpty())
    val all = project?.sessions.orEmpty()
    // Where 跟 Keeper 说 goes from here: a keeper there is the one; one on another env, machine or hub is not.
    val askFrom = from ?: KeeperFrom(name)
    val targets = keeperTargets(states, now).filter { it.project == name }
    val at = pickTarget(targets, askFrom)
    val ask = onAskKeeper != null && at?.keeper == null
    // From a machine's page, its keepers alone (docs/layout.md §11.4); each says where it is when there are more.
    val keepers = home.keepers.filter { k -> from == null || from.hubId.isEmpty() || (k.hubId == from.hubId && k.s.ref?.machine_id == from.machineId) }
    val where: (Placed) -> String? = { k -> keeperPlace(k, states).takeIf { keepers.size > 1 } }
    // Leaders whose workers are showing.
    val teams = remember(name) { mutableStateMapOf<String, Boolean>() }
    val open: (Placed) -> Unit = { onOpen(it.hubId, it.key) }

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
                // Its keepers, or a word to one that starts it (docs/layout.md §11.4).
                if (keepers.isNotEmpty()) {
                    item(key = "keeper") {
                        KeeperPanel(keepers.map { k -> KeeperLine(k, home.leaders.filter { parentOf(all, it)?.id == k.id }) }, now, selected, open,
                            Modifier.padding(top = Space.m).animateItem(), where = where)
                    }
                }
                if (ask || (onNewSession != null && seed != null)) {
                    item(key = "start") {
                        Row(Modifier.padding(top = Space.m, bottom = Space.xs), horizontalArrangement = Arrangement.spacedBy(Space.m)) {
                            if (ask) Capsule("跟 Keeper 说", { onAskKeeper?.invoke(askFrom) }, emphasized = true)
                            if (onNewSession != null && seed != null) {
                                Capsule(if (ask) "自己开一个会话" else "在这个项目里新建会话", { onNewSession(seed) },
                                    emphasized = !ask)
                            }
                        }
                    }
                }
                if (home.leaders.isNotEmpty()) {
                    item(key = "leaders") { SectionHeader("在跑的 Leader", Modifier.animateItem()) }
                    for (l in home.leaders) {
                        val workers = teamOf(all, l)
                        item(key = "l-${l.id}") {
                            BriefItem(l, hubs, states, now, selected, open, modifier = Modifier.padding(bottom = if (workers.isEmpty()) Space.l else Space.xxs).animateItem())
                        }
                        if (workers.isEmpty()) continue
                        val shown = teams[l.id] == true
                        item(key = "lw-${l.id}") {
                            FoldHeader("${workers.size} 个 Worker", shown, Modifier.animateItem(), inset = true) { teams[l.id] = !shown }
                        }
                        if (shown) {
                            items(workers, key = { "w-${it.id}" }) { w ->
                                BriefCard(w, preview(w.s.nowLine()), metaLine(w, now, agentLabel(w.s.agent)), Modifier.padding(start = Space.xxl, bottom = Space.m).animateItem(),
                                    selected = selected == w.id, faceSize = 28.dp) { open(w) }
                            }
                        }
                    }
                }
                if (home.solo.isNotEmpty()) {
                    item(key = "running") { SectionHeader(if (home.leaders.isEmpty() && keepers.isEmpty()) "在跑" else "独行", Modifier.animateItem()) }
                    // Folded by what their host files them under (a plugin's kinds, docs/layout.md §6); a group
                    // with something going opens by itself, until the user folds it.
                    for (g in groupsOf(home.solo) { it.s.group }) {
                        if (g.name.isEmpty()) {
                            briefRows("r", g.sessions, hubs, states, now, selected, open)
                            continue
                        }
                        val gOpen = folds[g.name] ?: g.active
                        item(key = "g-${g.name}") {
                            FoldHeader("${g.name} · ${g.sessions.size}", gOpen, Modifier.animateItem()) { folds[g.name] = !gOpen }
                        }
                        if (!gOpen) continue
                        if (g.subgroups.isEmpty()) {
                            briefRows("r-${g.name}", g.sessions, hubs, states, now, selected, open)
                            continue
                        }
                        // One level more inside (docs/ui-guidelines.md 7.6): indented, folded the same way.
                        for (sub in g.subgroups) {
                            if (sub.name.isEmpty()) {
                                briefRows("r-${g.name}", sub.sessions, hubs, states, now, selected, open)
                                continue
                            }
                            val key = g.name + "\u0000" + sub.name
                            val subOpen = folds[key] ?: sub.active
                            item(key = "g-$key") {
                                FoldHeader("${sub.name} · ${sub.sessions.size}", subOpen, Modifier.animateItem(), inset = true) { folds[key] = !subOpen }
                            }
                            if (subOpen) briefRows("r-$key", sub.sessions, hubs, states, now, selected, open)
                        }
                    }
                }
                val finished = home.finished
                if (finished.isNotEmpty()) {
                    item(key = "ended") { FoldHeader("已完成 ${finished.size} 个", showEnded, Modifier.animateItem()) { showEnded = !showEnded } }
                    if (showEnded) briefRows("e", finished, hubs, states, now, selected, open)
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

/** Brief cards with room between them, in a list without its own spacing. */
private fun LazyListScope.briefRows(
    section: String, list: List<Placed>, hubs: Hubs, states: List<HubState>, now: Long, selected: String?, onOpen: (Placed) -> Unit,
) {
    items(list, key = { "$section-${it.id}" }) { pl ->
        BriefItem(pl, hubs, states, now, selected, onOpen, modifier = Modifier.padding(bottom = Space.l).animateItem())
    }
}
