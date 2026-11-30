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
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import app.bonfire.data.Home
import app.bonfire.data.HubState
import app.bonfire.data.Hubs
import app.bonfire.data.Placed
import app.bonfire.data.ProjectHome
import app.bonfire.data.Projects
import app.bonfire.data.attention
import app.bonfire.data.goal
import app.bonfire.data.isKeeper
import app.bonfire.data.isSolo
import app.bonfire.data.keeperPlace
import app.bonfire.data.leaderRunning
import app.bonfire.data.orderTime
import app.bonfire.data.placed
import app.bonfire.data.teamOf
import app.bonfire.data.waitsOnYou
import app.bonfire.ui.theme.Radius
import app.bonfire.ui.theme.Space
import app.bonfire.ui.theme.palette
import app.bonfire.update.Updater
import app.bonfire.data.BoardEnv
import app.bonfire.data.canInvite
import app.bonfire.data.envKey
import app.bonfire.data.visiblePairRequests
import bonfire.v1.Attention
import bonfire.v1.PairRequest
import app.bonfire.data.fireKeeperEntry
import app.bonfire.data.key

/** One project in the tree: its keepers (one per hub, machine and env), its running leaders, its solo ones that wait or have news. */
data class TreeProject(val name: String, val keepers: List<Placed>, val leaders: List<Placed>, val solo: List<Placed>) {
    val waiting: Boolean get() = keepers.any { it.waitsOnYou } || leaders.any { it.waitsOnYou } || solo.any { it.waitsOnYou }
}

/** The tree (docs/layout.md §11.5): the projects with something on the home page, those waiting on you first. */
fun projectTree(sessions: List<Placed>): List<TreeProject> =
    Projects.group(sessions.filter { !it.stale }).mapNotNull { pr ->
        val keepers = ProjectHome.of(pr.sessions.filter { it.attention != Attention.ATTENTION_ARCHIVED }).keepers
        val leaders = pr.sessions.filter { it.leaderRunning }.sortedWith(compareBy<Placed> { !it.waitsOnYou }.thenByDescending { orderTime(it) })
        val solo = pr.sessions.filter { it.isSolo && (it.attention == Attention.ATTENTION_WAITING_ON_YOU || it.attention == Attention.ATTENTION_NEW) }
        if (keepers.isEmpty() && leaders.isEmpty() && solo.isEmpty()) null
        else TreeProject(pr.name, keepers, leaders, solo) to pr.lastActive
    }.sortedWith(compareBy<Pair<TreeProject, Long>> { !it.first.waiting }.thenByDescending { it.second }).map { it.first }

/**
 * 现在 unfolded (docs/layout.md §11.5): the projects as a tree, project →
 * keeper → running leaders (the open one's workers under it), and the solo
 * ones that wait or have news; the session opens beside it.
 */
@Composable
fun ProjectTreeScreen(
    hubs: Hubs, updater: Updater, live: List<HubState>, onOpen: OpenSession, selected: String?, onPlus: (() -> Unit)?, onSolo: () -> Unit,
    onUpdates: () -> Unit, modifier: Modifier = Modifier, onBoard: (String) -> Unit = {}, onAddMachine: ((String) -> Unit)? = null,
    onReconnect: ((String) -> Unit)? = null,
    onOpenPairRequest: (String, PairRequest, Boolean) -> Unit = { _, _, _ -> },
) {
    val listState = rememberLazyListState()
    val steady = rememberSteady(live, listState)
    val now = rememberNow()
    val boards = BoardEnv.all(steady.states, now)
    val everything = placed(steady.states, now)
    val home = Home.of(everything, boards = boards)
    // A board's sessions are behind its line (docs/layout.md §6).
    val all = boards.map { it.id }.toSet().let { ids -> everything.filter { it.envKey !in ids } }
    val tree = projectTree(all)
    val noMachines = steady.states.all { it.fleet.machines.isEmpty() }
    val open: (Placed) -> Unit = { onOpen(it.hubId, it.key) }
    LazyColumn(
        modifier.fillMaxSize().background(palette.page).statusBarsPadding().then(steady.watch), state = listState,
        contentPadding = PaddingValues(start = Space.l, end = Space.l, bottom = Space.xxxl),
    ) {
        item("header") { TabHeader("现在", home.counts()) { if (onPlus != null) NewSessionButton(onPlus) } }
        item("update") { UpdateHint(updater, onOpen = onUpdates) }
        for (h in steady.states) {
            hubBanner(h)?.let { msg -> item("banner-${h.account.hubId}") { Banner(msg) } }
            for (req in visiblePairRequests(h, now)) {
                item("pair-req-${h.account.hubId}-${req.request_id}") {
                    PairRequestHomeCard(
                        req = req,
                        onOpen = { limited -> onOpenPairRequest(h.account.hubId, req, limited) },
                        onAnswer = { approve, limited -> hubs.answerPairRequest(h.account.hubId, req.request_id, approve, limited) },
                        modifier = Modifier.padding(top = Space.m, bottom = Space.m),
                    )
                }
            }
            h.fireKeeperEntry()?.let { keeper ->
                item("fire-keeper-${h.account.hubId}") {
                    MoreLine("Fire Keeper", card = true) { onOpen(h.account.hubId, keeper.ref.key()) }
                }
            }
        }
        val activeHub = steady.states.firstOrNull()
        app.bonfire.data.Spaces.unreachableNotice(activeHub, now)?.let { line ->
            if (activeHub != null) {
                item("away") {
                    NoticeLine(
                        line,
                        NoticeKind.WARNING,
                        onRetry = onReconnect?.let { reconnect -> { reconnect(activeHub.account.hubId) } },
                        retryLabel = "重连",
                    )
                }
            }
        }
        if (noMachines) item("empty") {
            val inviting = steady.states.firstOrNull { it.canInvite() }
            NoMachines(onAdd = if (inviting != null && onAddMachine != null) ({ onAddMachine(inviting.account.hubId) }) else null)
        }
        for (b in home.boards.filter { it.waiting > 0 }) {
            item("board-${b.board.id}") { MoreLine(b.text, Modifier.padding(top = Space.m, bottom = Space.l), card = true) { onBoard(b.board.id) } }
        }
        for (pr in tree) {
            item("p-${pr.name}") { GroupTitle(pr.name, Modifier.padding(bottom = Space.s)) }
            item("c-${pr.name}") {
                Column(Modifier.fillMaxWidth().clip(RoundedCornerShape(Radius.brief)).background(palette.card)) {
                    // Several: each with where it is (docs/layout.md §11.5).
                    for (k in pr.keepers) {
                        TreeRow(k, if (pr.keepers.size > 1) "Keeper · ${keeperPlace(k, steady.states)}" else "Keeper", selected == k.id, 0.dp) { open(k) }
                    }
                    for (l in pr.leaders) {
                        TreeRow(l, l.s.goal(), selected == l.id, 0.dp) { open(l) }
                        // The open leader's workers, or those of the leader whose worker is open.
                        val workers = teamOf(all, l)
                        if (selected == l.id || workers.any { it.id == selected }) {
                            for (w in workers) TreeRow(w, w.s.goal(), selected == w.id, Space.xxl) { open(w) }
                        }
                    }
                    for (s in pr.solo) TreeRow(s, s.s.goal(), selected == s.id, 0.dp) { open(s) }
                }
            }
        }
        for (b in home.boards.filter { it.waiting == 0 }) {
            item("board-${b.board.id}") { MoreLine(b.text, Modifier.padding(top = Space.l), card = true) { onBoard(b.board.id) } }
        }
        if (home.soloCount > 0) item("solo") { MoreLine("独行 · ${home.soloCount} 个会话", Modifier.padding(top = Space.l), card = true, onClick = onSolo) }
        if (tree.isEmpty() && !noMachines) item("none") {
            Text("都在自己跑，没有等你的", style = MaterialTheme.typography.bodyMedium, color = palette.textSecondary, modifier = Modifier.padding(Space.xl))
        }
        item("end") { Spacer(Modifier.navigationBarsPadding()) }
    }
}

/** A row of the tree: a small face, a name, the state's dot on the right. */
@Composable
private fun TreeRow(p: Placed, title: String, selected: Boolean, indent: Dp, onClick: () -> Unit) {
    val pal = palette
    Row(
        Modifier.fillMaxWidth().heightIn(min = 48.dp).background(if (selected) pal.pressed else pal.card)
            .clickable(role = Role.Button, onClickLabel = "打开会话", onClick = onClick)
            .semantics(mergeDescendants = true) { stateDescription = p.stateWord }
            .padding(start = Space.l + indent, end = Space.l),
        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Space.m),
    ) {
        if (p.isKeeper) ProjectAvatar(p.project, p.takeIf { it.s.repo_avatar.isNotEmpty() }, 24.dp)
        else Box { SessionFace(p.hubId, p.s, p.project, if (indent > 0.dp) 20.dp else 24.dp) }
        Text(title, style = MaterialTheme.typography.bodyMedium, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f))
        Box(Modifier.width(12.dp), contentAlignment = Alignment.Center) { StateDot(p.dotState, 7.dp) }
    }
}
