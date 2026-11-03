package app.bonfire.ui

import androidx.compose.ui.text.style.TextAlign
import androidx.compose.foundation.background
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
import androidx.compose.material.icons.rounded.Computer
import androidx.compose.material.icons.rounded.LocalFireDepartment
import androidx.compose.material3.Icon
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
import androidx.compose.ui.unit.dp
import app.bonfire.data.HubState
import app.bonfire.data.Hubs
import app.bonfire.data.Now
import app.bonfire.data.Placed
import app.bonfire.data.key
import app.bonfire.data.placed
import app.bonfire.data.shows
import app.bonfire.net.LinkStatus
import app.bonfire.ui.theme.Motion
import app.bonfire.ui.theme.Space
import app.bonfire.ui.theme.StatePalette
import app.bonfire.ui.theme.palette
import app.bonfire.update.Updater
import bonfire.v1.Interaction

/** What needs you in the 现在 tab: a card to answer, or a session needing you that has none here. */
private sealed interface NeedsYouItem {
    data class Card(val h: HubState, val ix: Interaction) : NeedsYouItem
    data class Session(val p: Placed) : NeedsYouItem
}

/** The cards of the hubs in reach, the oldest first: the others' cannot be answered (F16). */
fun pendingCards(states: List<HubState>, now: Long): List<Pair<HubState, Interaction>> =
    states.filter { !it.stale(now) }.flatMap { h ->
        h.fleet.pending.filter { states.shows(h, it.session?.machine_id, now) }.map { h to it }
    }.sortedBy { it.second.created_at_ms }

/** How many sessions need you, as the tab's badge and the tile count them. */
fun needsYouCount(states: List<HubState>, now: Long): Int = Now.of(placed(states, now)).needsYou.size

/**
 * The 现在 tab (docs/layout.md §3.1): only what is going on, whatever the
 * machine or hub. What needs you on top with its quick answers, then what
 * works, what finished unseen, and what waits to wake up; below, the ones
 * seen lately, by machine. [toTop] changes
 * when something outside the app asks for it (the tile, the widget).
 */
@Composable
fun NowScreen(
    hubs: Hubs, updater: Updater, live: List<HubState>, onOpen: OpenSession, selected: String?,
    onNewSession: (() -> Unit)?, onProjects: () -> Unit, onMachines: () -> Unit, onUpdates: () -> Unit,
    toTop: Int = 0,
) {
    val listState = rememberLazyListState()
    val steady = rememberSteady(live, listState)
    val states = steady.states
    val now = rememberNow()
    val p = palette
    val all = placed(states, now)
    val view = Now.of(all)
    val cards = pendingCards(states, now)
    val carded = cards.map { (h, ix) -> "${h.account.hubId}|${ix.session.key()}" }.toSet()
    val needs: List<NeedsYouItem> = cards.map { (h, ix) -> NeedsYouItem.Card(h, ix) } +
        view.needsYou.filter { it.id !in carded }.map { NeedsYouItem.Session(it) }
    LaunchedEffect(toTop) { if (toTop > 0) listState.scrollToItem(0) }
    // A new card goes on top; the list would otherwise stay anchored on what was first on screen and hide it.
    var seenCards by remember { mutableStateOf(cards.size) }
    LaunchedEffect(cards.size) {
        if (cards.size > seenCards && listState.firstVisibleItemIndex <= 3) listState.animateScrollToItem(0)
        seenCards = cards.size
    }
    val connected = states.any { it.status is LinkStatus.Online }
    val subtitle = when {
        !connected && states.none { it.stale(now) } -> "正在连接…"
        else -> stateCounts(view.needsYou.size, view.working.size, view.unread.size)
    }
    // Hubs out of reach (not turned away: those have their banner) and how many machines are missing with them.
    val away = states.filter { it.stale(now) && it.status !is LinkStatus.Rejected }
    val awayMachines = away.sumOf { h -> h.fleet.machines.values.count { states.shows(h, it.machine_id, now) } }

    Box(Modifier.fillMaxSize().background(p.page), contentAlignment = Alignment.TopCenter) {
        LazyColumn(
            Modifier.widthIn(max = 720.dp).fillMaxSize().then(steady.watch),
            state = listState,
            contentPadding = PaddingValues(start = Space.xl, end = Space.xl, bottom = Space.xxxl),
        ) {
            item(key = "header") {
                TabHeader("现在", subtitle) { if (onNewSession != null) NewSessionButton(onNewSession) }
            }
            item(key = "update") { UpdateHint(updater, onOpen = onUpdates, Modifier.animateItem()) }
            for (h in states) {
                hubBanner(h)?.let { msg -> item(key = "banner-${h.account.hubId}") { Banner(msg, Modifier.animateItem()) } }
            }
            if (away.isNotEmpty()) {
                item(key = "away") {
                    val names = away.joinToString("、") { it.account.hubName.ifBlank { it.account.hubId } }
                    val line = if (awayMachines > 0) "$names 连不上，那边 $awayMachines 台电脑的会话没算进来" else "$names 连不上"
                    LinkLine(line, Modifier.animateItem(), onClick = onMachines)
                }
            }
            val noMachines = states.all { it.fleet.machines.isEmpty() }
            val connecting = !connected && states.none { it.stale(now) }
            when {
                noMachines && !connecting -> item(key = "empty") { NoMachines(Modifier.animateItem()) }
                !noMachines && needs.isEmpty() && view.isEmpty -> item(key = "quiet") { Quiet(onNewSession, onProjects, Modifier.animateItem()) }
            }
            if (needs.isNotEmpty()) {
                item(key = "needs-you") {
                    SectionHeader("需要你", Modifier.animateItem()) { CountBadge(needs.size, StatePalette.needsYou.dot) }
                }
                val rows = needs.filterIsInstance<NeedsYouItem.Session>()
                needs.filterIsInstance<NeedsYouItem.Card>().forEachIndexed { i, c ->
                    item(key = "ix-${c.h.account.hubId}-${c.ix.id}") {
                        val h = c.h
                        val ix = c.ix
                        val s = h.fleet.session(ix.session.key())
                        NeedsYouCard(
                            ix = ix,
                            agent = s?.agent.orEmpty(),
                            sessionTitle = s?.displayTitle() ?: ix.session?.session_id.orEmpty(),
                            place = h.fleet.machines[ix.session?.machine_id]?.name.orEmpty(),
                            onAnswer = { r -> answerCard(hubs, h.account.hubId, ix.id, r) },
                            onOpen = { onOpen(h.account.hubId, ix.session.key()) },
                            emphasized = i == 0,
                            modifier = Modifier.animateItem(fadeInSpec = Motion.smooth(), placementSpec = Motion.smooth(), fadeOutSpec = Motion.snappy())
                                .padding(bottom = Space.m + Space.xxs),
                        )
                    }
                }
                sessionRows("n", rows.map { it.p }, now, selected, onOpen, showNeedsYou = false)
            }
            if (view.working.isNotEmpty()) {
                item(key = "working") { SectionHeader("工作中", Modifier.animateItem()) }
                sessionRows("w", view.working, now, selected, onOpen)
            }
            if (view.unread.isNotEmpty()) {
                item(key = "unread") { SectionHeader("完成未看", Modifier.animateItem()) }
                sessionRows("u", view.unread, now, selected, onOpen)
            }
            if (view.waiting.isNotEmpty()) {
                item(key = "waiting") { SectionHeader("待唤醒", Modifier.animateItem()) }
                sessionRows("z", view.waiting, now, selected, onOpen, quiet = true)
            }
            if (view.recent.isNotEmpty()) {
                item(key = "recent") { SectionHeader("最近", Modifier.animateItem()) }
                for (g in view.recent) {
                    item(key = "recent-${g.key}") { MachineLabel(g.machine, Modifier.animateItem()) }
                    sessionRows("r-${g.key}", g.sessions, now, selected, onOpen, showMachine = false)
                }
            }
            val shown = (view.needsYou + view.working + view.unread + view.waiting + view.recent.flatMap { it.sessions }).map { it.id }.toSet()
            if (all.any { it.id !in shown } && !(needs.isEmpty() && view.isEmpty)) {
                item(key = "rest") {
                    LinkLine("其余的会话按项目放在「项目」里", Modifier.animateItem().padding(top = Space.m), onClick = onProjects)
                }
            }
            item(key = "end") { Spacer(Modifier.navigationBarsPadding()) }
        }
    }
}

/** Sessions as one card, row by row; each row its own item so it can move on its own. */
fun LazyListScope.sessionRows(
    section: String, list: List<Placed>, now: Long, selected: String?, onOpen: OpenSession,
    showProject: Boolean = true, quiet: Boolean = false, showMachine: Boolean = true, showNeedsYou: Boolean = true,
) {
    itemsIndexed(list, key = { _, s -> "$section-${s.id}" }) { i, s ->
        SessionRow(
            s, now, first = i == 0, last = i == list.lastIndex, selected = selected == s.id, showProject = showProject, quiet = quiet,
            showMachine = showMachine, showNeedsYou = showNeedsYou,
            modifier = Modifier.animateItem(fadeInSpec = Motion.smooth(), placementSpec = Motion.smooth(), fadeOutSpec = Motion.snappy()),
        ) { onOpen(s.hubId, s.key) }
    }
}

/** Which machine the recent rows under it run on. */
@Composable
private fun MachineLabel(name: String, modifier: Modifier = Modifier) {
    val p = palette
    Row(
        modifier.fillMaxWidth().padding(start = Space.xs, top = Space.s, bottom = Space.s),
        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Space.xs + Space.xxs),
    ) {
        Icon(Icons.Rounded.Computer, null, tint = p.textTertiary, modifier = Modifier.size(14.dp))
        Text(name, style = MaterialTheme.typography.labelMedium, color = p.textSecondary)
    }
}

/** No computer on any hub yet: what to do, which happens on the computer (docs/ui-guidelines.md 5.1). */
@Composable
private fun NoMachines(modifier: Modifier = Modifier) {
    val p = palette
    Column(
        modifier.fillMaxWidth().padding(vertical = Space.xxxl + Space.xxl),
        horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(Space.l),
    ) {
        Icon(Icons.Rounded.Computer, null, tint = p.textTertiary, modifier = Modifier.size(40.dp))
        Text("没有电脑连上来", style = MaterialTheme.typography.bodyMedium, color = p.text)
        Text(
            "在电脑上运行 bonfire kindle，把它加到 hub 上", style = MaterialTheme.typography.bodySmall, color = p.textSecondary,
            textAlign = TextAlign.Center,
        )
    }
}

/** Nothing going on: say so, and where to go from here. */
@Composable
private fun Quiet(onNewSession: (() -> Unit)?, onProjects: () -> Unit, modifier: Modifier = Modifier) {
    val p = palette
    Column(
        modifier.fillMaxWidth().padding(vertical = Space.xxxl + Space.xxl),
        horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(Space.l),
    ) {
        Icon(Icons.Rounded.LocalFireDepartment, null, tint = p.textTertiary, modifier = Modifier.size(40.dp))
        Text("现在没有在跑的", style = MaterialTheme.typography.bodyMedium, color = p.textSecondary)
        Row(horizontalArrangement = Arrangement.spacedBy(Space.m)) {
            if (onNewSession != null) Capsule("新建会话", onNewSession, emphasized = true)
            Capsule("看项目", onProjects)
        }
    }
}
