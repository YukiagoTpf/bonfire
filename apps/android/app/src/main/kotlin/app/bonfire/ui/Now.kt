package app.bonfire.ui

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
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyItemScope
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.rounded.KeyboardArrowRight
import androidx.compose.material.icons.rounded.Computer
import androidx.compose.material.icons.rounded.LocalFireDepartment
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import app.bonfire.data.BoardEnv
import app.bonfire.data.BriefGroup
import app.bonfire.data.canInvite
import app.bonfire.data.Home
import app.bonfire.data.HubState
import app.bonfire.data.Hubs
import app.bonfire.data.Placed
import app.bonfire.data.keeperPlace
import app.bonfire.data.escalationFiles
import app.bonfire.data.isLeader
import app.bonfire.data.fireKeeperEntry
import app.bonfire.data.key
import app.bonfire.data.waitsOnYou
import app.bonfire.data.placed
import app.bonfire.data.shows
import app.bonfire.data.visiblePairRequests
import app.bonfire.net.LinkStatus
import app.bonfire.ui.theme.Motion
import app.bonfire.ui.theme.Radius
import app.bonfire.ui.theme.Space
import app.bonfire.ui.theme.palette
import app.bonfire.update.Updater
import bonfire.v1.PairRequest

/** How many things wait on you, as the tab's badge counts them: what 现在 shows as 等你. */
fun needsYouCount(states: List<HubState>, now: Long): Int = homeOf(states, now).waitingCount

/** The home page as it stands: boards' sessions behind a line each (docs/layout.md §6). */
fun homeOf(states: List<HubState>, now: Long): Home = Home.of(placed(states, now), boards = BoardEnv.all(states, now))

/**
 * The 现在 tab (docs/layout.md §11.2): the keepers, the leaders at work by
 * project, and the solo sessions that wait on you or have something new;
 * the rest of the solo ones behind one line. Workers never show here; they
 * are their leader's. [toTop] changes when something outside the app asks
 * for it (the tile, the widget).
 */
@Composable
fun NowScreen(
    hubs: Hubs, updater: Updater, live: List<HubState>, onOpen: OpenSession, selected: String?,
    onPlus: (() -> Unit)?, onAskKeeper: (() -> Unit)?, onSolo: () -> Unit, onProjects: () -> Unit, onMachines: () -> Unit,
    onUpdates: () -> Unit, toTop: Int = 0, onBoard: (String) -> Unit = {}, onAddMachine: ((String) -> Unit)? = null,
    onOpenPairRequest: (String, PairRequest, Boolean) -> Unit = { _, _, _ -> },
) {
    val listState = rememberLazyListState()
    val steady = rememberSteady(live, listState)
    val states = steady.states
    val now = rememberNow()
    val p = palette
    val home = homeOf(states, now)
    LaunchedEffect(toTop) { if (toTop > 0) listState.scrollToItem(0) }
    // Something new to wait on goes on top; the list would otherwise stay on what was first on screen and hide it.
    var seenWaiting by rememberSaveable { mutableStateOf(home.waitingCount) }
    LaunchedEffect(home.waitingCount) {
        if (home.waitingCount > seenWaiting && listState.firstVisibleItemIndex <= 3) listState.animateScrollToItem(0)
        seenWaiting = home.waitingCount
    }
    val connected = states.any { it.status is LinkStatus.Online }
    val connecting = !connected && states.none { it.stale(now) }
    val activeHub = states.firstOrNull()
    val awayNotice = app.bonfire.data.Spaces.unreachableNotice(activeHub, now)
    val noMachines = states.all { it.fleet.machines.isEmpty() }
    // Groups the user opened past their first four.
    var unfolded by rememberSaveable { mutableStateOf(setOf<String>()) }
    val open: (Placed) -> Unit = { onOpen(it.hubId, it.key) }

    Box(Modifier.fillMaxSize().background(p.page), contentAlignment = Alignment.TopCenter) {
        LazyColumn(
            // Under the status bar, not behind it: the header's own padding gives way to this one.
            Modifier.widthIn(max = 720.dp).fillMaxSize().statusBarsPadding().then(steady.watch), state = listState,
            contentPadding = PaddingValues(start = Space.xl, end = Space.xl, bottom = Space.xxxl),
            verticalArrangement = Arrangement.spacedBy(Space.l),
        ) {
            item("header") {
                TabHeader("现在", if (connecting) "正在连接…" else home.counts()) { if (onPlus != null) NewSessionButton(onPlus) }
            }
            item("update") { UpdateHint(updater, onOpen = onUpdates, Modifier.animateItem()) }
            for (h in states) {
                hubBanner(h)?.let { msg -> item("banner-${h.account.hubId}") { Banner(msg, Modifier.animateItem()) } }
                for (req in visiblePairRequests(h, now)) {
                    item("pair-req-${h.account.hubId}-${req.request_id}") {
                        PairRequestHomeCard(
                            req = req,
                            onOpen = { limited -> onOpenPairRequest(h.account.hubId, req, limited) },
                            onAnswer = { approve, limited -> hubs.answerPairRequest(h.account.hubId, req.request_id, approve, limited) },
                            modifier = Modifier.animateItem(),
                        )
                    }
                }
                h.fireKeeperEntry()?.let { keeper ->
                    item("fire-keeper-${h.account.hubId}") {
                        MoreLine("Fire Keeper", Modifier.animateItem(), card = true) { onOpen(h.account.hubId, keeper.ref.key()) }
                    }
                }
            }
            if (awayNotice != null && activeHub != null) {
                item("away") {
                    NoticeLine(
                        awayNotice,
                        NoticeKind.WARNING,
                        Modifier.animateItem(),
                        onRetry = { hubs.reconnect(activeHub.account.hubId) },
                        retryLabel = "重连",
                    )
                }
            }
            when {
                noMachines && !connecting -> item("empty") {
                    val inviting = states.firstOrNull { it.canInvite() }
                    NoMachines(Modifier.animateItem(), onAdd = if (inviting != null && onAddMachine != null) ({ onAddMachine(inviting.account.hubId) }) else null)
                }
                !noMachines && home.isEmpty -> item("quiet") { Quiet(home.soloCount > 0, onAskKeeper, onProjects, Modifier.animateItem()) }
            }
            if (home.keepers.isNotEmpty()) {
                item("keepers-h") { GroupTitle("Keeper", Modifier.animateItem()) }
                // Two keepers of the same name (two machines, two Firelinks): each says where it is (docs/layout.md §11.2).
                val twice = home.keepers.groupingBy { it.keeper.project }.eachCount().filterValues { it > 1 }.keys
                val where: (Placed) -> String? = { k -> keeperPlace(k, states).takeIf { k.project in twice } }
                item("keepers") { KeeperPanel(home.keepers, now, selected, open, Modifier.animateItem(), hubs = hubs, where = where) }
            }
            if (home.waiting.isNotEmpty()) {
                item("waiting-h") { GroupTitle("等你", Modifier.animateItem()) }
                briefs("waiting", home.waiting, hubs, states, now, selected, open, withState = false, withProject = true)
            }
            // A board with something waiting on you: up here, with what else waits.
            for (b in home.boards.filter { it.waiting > 0 }) {
                item("board-${b.board.id}") { MoreLine(b.text, Modifier.animateItem(), card = true) { onBoard(b.board.id) } }
            }
            home.leaders.forEachIndexed { i, g ->
                item("g-${g.key}-h") { GroupTitle(g.title, Modifier.animateItem(), trailing = if (i == 0) "在跑的 Leader" else null) }
                val all = g.key in unfolded || g.cards.size <= Home.FOLD_AFTER + 1
                briefs("g-${g.key}", if (all) g.cards else g.cards.take(Home.FOLD_AFTER), hubs, states, now, selected, open)
                if (!all) {
                    item("g-${g.key}-more") {
                        MoreLine("还有 ${g.cards.size - Home.FOLD_AFTER} 个", Modifier.animateItem()) { unfolded = unfolded + g.key }
                    }
                }
            }
            if (home.fresh.isNotEmpty()) {
                item("fresh-h") { GroupTitle("新进展", Modifier.animateItem()) }
                briefs("fresh", home.fresh, hubs, states, now, selected, open, withState = false, withProject = true)
            }
            // A board with nothing waiting: next to the solo ones.
            for (b in home.boards.filter { it.waiting == 0 }) {
                item("board-${b.board.id}") { MoreLine(b.text, Modifier.animateItem().padding(top = Space.m), card = true) { onBoard(b.board.id) } }
            }
            if (home.soloCount > 0) {
                item("solo") {
                    MoreLine("独行 · ${home.soloCount} 个会话", Modifier.animateItem().padding(top = Space.m), card = true, onClick = onSolo)
                }
            }
            item("end") { Spacer(Modifier.navigationBarsPadding()) }
        }
    }
}

/** Brief cards, each its own item so it can move on its own. */
fun LazyListScope.briefs(
    section: String, list: List<Placed>, hubs: Hubs, states: List<HubState>, now: Long, selected: String?, onOpen: (Placed) -> Unit,
    withState: Boolean = true, withProject: Boolean = false,
) {
    itemsIndexed(list, key = { _, s -> "$section-${s.id}" }) { _, pl ->
        BriefItem(pl, hubs, states, now, selected, onOpen, withState, withProject, briefMotion())
    }
}

@Composable
fun LazyItemScope.briefMotion(): Modifier = Modifier.animateItem(fadeInSpec = Motion.smooth(), placementSpec = Motion.smooth(), fadeOutSpec = Motion.snappy())

/** One brief card with its answer, if it waits on you with a card here. */
@Composable
fun BriefItem(
    pl: Placed, hubs: Hubs, states: List<HubState>, now: Long, selected: String?, onOpen: (Placed) -> Unit,
    withState: Boolean = true, withProject: Boolean = false, modifier: Modifier = Modifier,
) {
    val card = if (pl.waitsOnYou) cardFor(states, pl) else null
    val extra = listOfNotNull(pl.project.takeIf { withProject }, teamLine(pl).takeIf { pl.isLeader && it.isNotEmpty() }).joinToString(" · ")
    BriefCard(
        pl, secondLine(pl, card), metaLine(pl, now, extra, withState), modifier, selected = selected == pl.id,
        answer = card?.let { c -> { AnswerButton(hubs, pl, c) { onOpen(pl) } } },
        below = if (pl.waitsOnYou && pl.escalationFiles.isNotEmpty()) ({ EscalationFiles(hubs, pl) }) else null,
    ) { onOpen(pl) }
}

/** A group's title: 13 sp, secondary (docs/layout.md §11.2); [trailing] a note on its right. */
@Composable
fun GroupTitle(text: String, modifier: Modifier = Modifier, trailing: String? = null) {
    val p = palette
    Row(modifier.fillMaxWidth().padding(start = Space.xs, end = Space.xs, top = Space.l), verticalAlignment = Alignment.CenterVertically) {
        Text(text, style = MaterialTheme.typography.labelLarge, color = p.textSecondary, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f))
        if (trailing != null) Text(trailing, style = MaterialTheme.typography.labelMedium, color = p.textTertiary, maxLines = 1)
    }
}

/** "还有 N 个 ›", "独行 · N 个会话 ›": a line that opens more; on its own card when [card]. */
@Composable
fun MoreLine(text: String, modifier: Modifier = Modifier, card: Boolean = false, onClick: () -> Unit) {
    val p = palette
    Row(
        modifier.fillMaxWidth().clip(RoundedCornerShape(Radius.brief)).background(if (card) p.card else p.page)
            .clickable(role = Role.Button, onClick = onClick).padding(horizontal = Space.xl, vertical = Space.l),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Text(text, style = MaterialTheme.typography.bodyMedium, color = if (card) p.text else p.textSecondary, modifier = Modifier.weight(1f))
        Icon(Icons.AutoMirrored.Rounded.KeyboardArrowRight, null, tint = p.textTertiary)
    }
}

/** No computer on any hub yet: what to do, which happens on the computer (docs/ui-guidelines.md 5.1). */
@Composable
fun NoMachines(modifier: Modifier = Modifier, onAdd: (() -> Unit)? = null) {
    val p = palette
    Column(
        modifier.fillMaxWidth().padding(vertical = Space.xxxl + Space.xxl),
        horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(Space.l),
    ) {
        Icon(Icons.Rounded.Computer, null, tint = p.textTertiary, modifier = Modifier.size(40.dp))
        Text("没有电脑连上来", style = MaterialTheme.typography.bodyMedium, color = p.text)
        if (onAdd != null) {
            Text(
                "在电脑上贴一行命令，它就连上来了", style = MaterialTheme.typography.bodySmall, color = p.textSecondary,
                textAlign = TextAlign.Center,
            )
            Capsule("添加第一台电脑", onAdd, emphasized = true)
        } else {
            Text(
                "在电脑上运行 bonfire kindle，把它加到 Firelink 上", style = MaterialTheme.typography.bodySmall, color = p.textSecondary,
                textAlign = TextAlign.Center,
            )
        }
    }
}

/** Nothing to look at: say so, and where to go from here (docs/layout.md §11.2). */
@Composable
private fun Quiet(running: Boolean, onAskKeeper: (() -> Unit)?, onProjects: () -> Unit, modifier: Modifier = Modifier) {
    val p = palette
    Column(
        modifier.fillMaxWidth().padding(vertical = Space.xxxl + Space.xxl),
        horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(Space.l),
    ) {
        Icon(Icons.Rounded.LocalFireDepartment, null, tint = p.textTertiary, modifier = Modifier.size(40.dp))
        Text(if (running) "都在自己跑，没有等你的" else "没有等你的", style = MaterialTheme.typography.bodyMedium, color = p.textSecondary)
        Row(horizontalArrangement = Arrangement.spacedBy(Space.m)) {
            if (onAskKeeper != null) Capsule("跟 Keeper 说", onAskKeeper, emphasized = true)
            Capsule("看项目", onProjects)
        }
    }
}

/**
 * The solo sessions (docs/layout.md §11.2 "独行"): those without a team,
 * by attention.
 */
@Composable
fun SoloPage(hubs: Hubs, live: List<HubState>, onBack: () -> Unit, onOpen: OpenSession, selected: String?) {
    val listState = rememberLazyListState()
    val steady = rememberSteady(live, listState)
    val states = steady.states
    val now = rememberNow()
    val home = homeOf(states, now)
    val groups = listOf(BriefGroup(Home.SOLO_WAITING, "等你", home.waiting), BriefGroup(Home.SOLO_NEW, "新进展", home.fresh)) + home.solo
    val open: (Placed) -> Unit = { onOpen(it.hubId, it.key) }
    Column(Modifier.fillMaxSize().background(palette.page)) {
        PageHeader("独行", onBack)
        LazyColumn(
            Modifier.fillMaxSize().then(steady.watch), state = listState,
            contentPadding = PaddingValues(start = Space.xl, end = Space.xl, bottom = Space.xxxl),
            verticalArrangement = Arrangement.spacedBy(Space.l),
        ) {
            for (g in groups.filter { it.cards.isNotEmpty() }) {
                item("${g.key}-h") { GroupTitle(g.title, Modifier.animateItem()) }
                briefs(g.key, g.cards, hubs, states, now, selected, open, withState = false, withProject = true)
            }
            if (groups.all { it.cards.isEmpty() }) {
                item("none") {
                    Text(
                        "没有独行的会话", style = MaterialTheme.typography.bodyMedium, color = palette.textSecondary,
                        modifier = Modifier.fillMaxWidth().padding(vertical = Space.xxxl), textAlign = TextAlign.Center,
                    )
                }
            }
            item("end") { Spacer(Modifier.navigationBarsPadding()) }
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
            showMachine = showMachine, showNeedsYou = showNeedsYou, modifier = briefMotion(),
        ) { onOpen(s.hubId, s.key) }
    }
}
