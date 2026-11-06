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
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.rounded.KeyboardArrowRight
import androidx.compose.material.icons.automirrored.rounded.ArrowForward
import androidx.compose.material.icons.rounded.SubdirectoryArrowRight
import androidx.compose.material.icons.rounded.Groups
import androidx.compose.material.icons.rounded.Alarm
import androidx.compose.material.icons.rounded.ArrowDownward
import androidx.compose.material.icons.rounded.Timelapse
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.SegmentedButton
import androidx.compose.material3.SegmentedButtonDefaults
import androidx.compose.material3.SingleChoiceSegmentedButtonRow
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.onClick
import androidx.compose.ui.semantics.role
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.draw.rotate
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.CircleShape
import app.bonfire.data.askLine
import app.bonfire.ui.theme.Motion
import app.bonfire.ui.theme.text
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import app.bonfire.data.Hubs
import app.bonfire.data.Placed
import app.bonfire.data.attention
import app.bonfire.data.goal
import app.bonfire.data.isLeader
import app.bonfire.data.nowLine
import app.bonfire.data.waitsOnYou
import app.bonfire.ui.theme.Radius
import app.bonfire.ui.theme.Space
import app.bonfire.ui.theme.StatePalette
import app.bonfire.ui.theme.palette
import bonfire.v1.Interaction
import bonfire.v1.Resolution
import bonfire.v1.Turn

/*
 * The session page's brief, its things and conversations, and team (docs/layout.md §11.3).
 */

/**
 * The brief under the title, as a few lines at the top of the page: what it
 * is for, where it stands, and what it asks of you (docs/layout.md §11.3).
 * [ask] is a card passed up to it (a worker's, through its leader), answered
 * right here; [onSeeBelow] scrolls to this session's own card, answered there
 * (docs/ui-guidelines.md 0.4, 1.6).
 */
@Composable
fun BriefHeader(
    p: Placed, ask: Interaction?, own: Interaction?, agent: String, onAnswer: suspend (Interaction, Resolution) -> String?,
    onSeeBelow: (() -> Unit)?, modifier: Modifier = Modifier, hubs: Hubs? = null,
) {
    val pal = palette
    val waits = p.waitsOnYou
    val now = preview(p.s.nowLine())
    val askText = if (waits) p.askLine(ask ?: own, ::askText) else ""
    Column(modifier.fillMaxWidth().padding(horizontal = Space.xs, vertical = Space.xs), verticalArrangement = Arrangement.spacedBy(Space.xxs)) {
        Text(p.s.goal(), style = MaterialTheme.typography.titleMedium, maxLines = 2, overflow = TextOverflow.Ellipsis,
            modifier = Modifier.semantics { heading() })
        if (now.isNotBlank() && now != askText) Text(now, style = MaterialTheme.typography.bodyMedium, color = pal.textSecondary, maxLines = 2, overflow = TextOverflow.Ellipsis)
        val outcome = p.s.brief?.outcome.orEmpty()
        if (outcome.isNotBlank()) Text("结果：$outcome", style = MaterialTheme.typography.bodyMedium, color = pal.textSecondary, maxLines = 2, overflow = TextOverflow.Ellipsis)
        if (askText.isNotBlank()) {
            val below = onSeeBelow.takeIf { own != null && ask == null }
            Row(
                Modifier.fillMaxWidth().heightIn(min = 32.dp).clip(RoundedCornerShape(Radius.control))
                    .then(if (below != null) Modifier.clickable(role = Role.Button, onClickLabel = "看要你定的事", onClick = below) else Modifier),
                verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Space.m),
            ) {
                Box(Modifier.size(7.dp).clip(CircleShape).background(StatePalette.needsYou.dot))
                Text("要你定：$askText", style = MaterialTheme.typography.bodyMedium, color = pal.text, maxLines = 2, overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.weight(1f))
                if (below != null) Row(verticalAlignment = Alignment.CenterVertically) {
                    Text("见下方", style = MaterialTheme.typography.labelMedium, color = pal.textSecondary, maxLines = 1, softWrap = false)
                    Icon(Icons.Rounded.ArrowDownward, null, tint = pal.textSecondary, modifier = Modifier.size(14.dp))
                }
            }
        }
        // The files the question came with, as on its home card.
        if (waits && hubs != null) EscalationFiles(hubs, p)
        // The question passed up: answered here, not on the worker's page.
        if (ask != null) Box(Modifier.padding(top = Space.s)) { InteractionPanel(ask, agent) { r -> onAnswer(ask, r) } }
    }
}

/**
 * A worker's top (docs/layout.md §11.3): where it sits, back to its
 * leader, that the user's words cut across the leader's plan, and 接管.
 */
@Composable
fun WorkerBar(p: Placed, leader: Placed?, onLeader: (() -> Unit)?, onTakeOver: (() -> Unit)?, modifier: Modifier = Modifier) {
    val pal = palette
    Column(modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(Space.s)) {
        Row(
            Modifier.fillMaxWidth().clip(RoundedCornerShape(Radius.control))
                .then(if (onLeader != null) Modifier.clickable(role = Role.Button, onClickLabel = "回到 Leader", onClick = onLeader) else Modifier)
                .padding(horizontal = Space.xs, vertical = Space.xs),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Text(crumbs(p, leader), style = MaterialTheme.typography.labelMedium, color = pal.textSecondary, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f))
        }
        if (!p.s.taken_over) {
            Row(
                Modifier.fillMaxWidth().clip(RoundedCornerShape(Radius.card)).background(pal.chip).padding(start = Space.l, end = Space.s, top = Space.s, bottom = Space.s),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Text("这是 Leader 派的 Worker，你说的话会打断它的安排", style = MaterialTheme.typography.bodySmall, color = pal.textSecondary, modifier = Modifier.weight(1f))
                if (onTakeOver != null) {
                    Spacer(Modifier.width(Space.m))
                    Capsule("接管", onTakeOver, emphasized = false, description = "接管这个 Worker")
                }
            }
        }
    }
}

/** Before the first word to a worker not taken over: say what it does (docs/layout.md §11.3). */
@Composable
fun SpeakToWorkerDialog(onTakeOver: (() -> Unit)?, onOnce: () -> Unit, onDismiss: () -> Unit) {
    AlertDialog(
        onDismissRequest = onDismiss,
        title = { Text("跟 Worker 直接说？") },
        text = { Text("它是 Leader 派的，你说的话会打断 Leader 的安排。接管以后它的提问都给你，Leader 会知道。") },
        confirmButton = {
            Row {
                TextButton(onOnce) { Text("只说这一次") }
                if (onTakeOver != null) TextButton(onTakeOver) { Text("接管") }
            }
        },
        dismissButton = { TextButton(onDismiss) { Text("取消") } },
    )
}

/** 对话 | 队伍 N on a leader's page; words only (docs/ui-guidelines.md 1.9). */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun TeamTabs(team: Boolean, workers: Int, onTeam: (Boolean) -> Unit, modifier: Modifier = Modifier) {
    SingleChoiceSegmentedButtonRow(modifier.fillMaxWidth()) {
        listOf(false to "对话", true to if (workers > 0) "队伍 $workers" else "队伍").forEachIndexed { i, (t, name) ->
            SegmentedButton(selected = team == t, onClick = { onTeam(t) }, shape = SegmentedButtonDefaults.itemShape(i, 2), icon = {}) {
                Text(name, maxLines = 1, softWrap = false)
            }
        }
    }
}

/**
 * A leader's team: a small brief per worker, and 解散队伍 at the bottom
 * (docs/layout.md §11.3). [onStop] null: not this device's to do.
 */
@Composable
fun TeamPane(
    workers: List<Placed>, now: Long, selected: String?, onOpen: (Placed) -> Unit, onStop: (() -> Unit)?, modifier: Modifier = Modifier,
    /** Above the workers, scrolling with them: the leader's brief on a narrow page. */
    header: (@Composable () -> Unit)? = null,
) {
    val pal = palette
    LazyColumn(
        modifier.fillMaxSize(), contentPadding = PaddingValues(horizontal = Space.xl, vertical = Space.l),
        verticalArrangement = Arrangement.spacedBy(Space.l),
    ) {
        if (header != null) item("brief") { header() }
        if (workers.isEmpty()) item("none") {
            Text("还没有 Worker", style = MaterialTheme.typography.bodyMedium, color = pal.textSecondary, modifier = Modifier.padding(vertical = Space.xxl))
        }
        items(workers, key = { it.id }) { w ->
            BriefCard(w, preview(w.s.nowLine()), metaLine(w, now, agentLabel(w.s.agent), withState = true), selected = selected == w.id, faceSize = 28.dp) { onOpen(w) }
        }
        if (onStop != null) item("stop") {
            Column(Modifier.fillMaxWidth().padding(top = Space.l), horizontalAlignment = Alignment.CenterHorizontally) {
                TextButton(onStop) { Text("解散队伍", color = pal.danger) }
                Text(
                    "结束 Leader 和 ${workers.size} 个 Worker，改动留在各自的目录里", style = MaterialTheme.typography.bodySmall,
                    color = pal.textSecondary,
                )
            }
        }
    }
}

/** "18:24", or "11/04 18:24" before today. */
fun turnClock(ms: Long): String {
    val fmt = if (System.currentTimeMillis() - ms < 20 * 60 * 60 * 1000L) "HH:mm" else "MM/dd HH:mm"
    return java.text.SimpleDateFormat(fmt, java.util.Locale.ROOT).format(java.util.Date(ms))
}

/** "14:07", "14:31–15:20": when a thing began, and when its last turn did. */
fun thingClock(th: Thing): String = thingSpan(th)?.let { (from, to) -> turnClock(from) + (to?.let { "–" + turnClock(it) } ?: "") }.orEmpty()

/** Digits all one width, so times line up (docs/layout.md §11.3). */
private val Tabular = TextStyle(fontFeatureSettings = "tnum")

/**
 * A thing on the session page (docs/layout.md §11.3): its title and when,
 * and when folded, a line per turn of what came of it. A tap opens or folds
 * it; it reads as one element (docs/ui-guidelines.md 10.2).
 */
@Composable
fun ThingRow(
    th: Thing, open: Boolean, seenAt: Long, onToggle: () -> Unit, modifier: Modifier = Modifier,
    // The title of a thing the team began (teamTitle); the team's turn the hub counted as new (teamNewTurn).
    team: String = "", teamNew: String = "",
) {
    val pal = palette
    val title = thingTitle(th, team)
    val clock = thingClock(th)
    val lines = resultLines(th, seenAt, teamNew)
    // Large text: the time goes under the title, which may take two lines (docs/ui-guidelines.md 3.5).
    val large = LocalDensity.current.fontScale >= 1.5f
    val label = if (open) "收起这件事" else "展开这件事"
    val spoken = listOf(title).plus(if (open) emptyList() else lines.take(ResultsShown).map { it.text + if (it.fresh) "，新" else "" })
        .plus(listOf(clock).filter { it.isNotEmpty() }).joinToString("，")
    Column(
        modifier.fillMaxWidth().clip(RoundedCornerShape(Radius.control))
            .clickable(role = Role.Button, onClickLabel = label, onClick = onToggle)
            .clearAndSetSemantics {
                contentDescription = spoken
                role = Role.Button
                stateDescription = if (open) "已展开" else "已收起"
                onClick(label) { onToggle(); true }
            }
            .padding(horizontal = Space.xs, vertical = Space.xs),
        verticalArrangement = Arrangement.spacedBy(Space.xs),
    ) {
        Row(verticalAlignment = Alignment.Top) {
            Text(
                title, style = MaterialTheme.typography.bodyLarge, fontWeight = FontWeight.Medium, color = pal.text,
                maxLines = if (large) 2 else 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f),
            )
            if (!large && clock.isNotEmpty()) {
                Spacer(Modifier.width(Space.m))
                Text(clock, style = MaterialTheme.typography.labelMedium.merge(Tabular), color = pal.textSecondary, maxLines = 1,
                    modifier = Modifier.padding(top = Space.xxs))
            }
        }
        if (large && clock.isNotEmpty()) Text(clock, style = MaterialTheme.typography.labelMedium.merge(Tabular), color = pal.textSecondary)
        if (!open) {
            for (l in lines.take(ResultsShown)) ResultRow(l)
            if (lines.size > ResultsShown) {
                Text("还有 ${lines.size - ResultsShown} 条", style = MaterialTheme.typography.labelMedium, color = pal.textSecondary,
                    modifier = Modifier.padding(start = 22.dp))
            }
        }
    }
}

/**
 * What came of one turn: an arrow for the user's, a turned arrow when it went on by itself, the task's, the
 * wakeup's or the team's icon (docs/ui-guidelines.md 1.9).
 */
@Composable
private fun ResultRow(l: ResultLine) {
    val pal = palette
    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Space.m)) {
        Icon(
            when (l.cause) {
                Cause.TASK -> Icons.Rounded.Timelapse
                Cause.WAKEUP -> Icons.Rounded.Alarm
                // Went on by itself: not the user's arrow (docs/ui-guidelines.md 1.9).
                Cause.SELF -> Icons.Rounded.SubdirectoryArrowRight
                Cause.TEAM -> Icons.Rounded.Groups
                Cause.YOU -> Icons.AutoMirrored.Rounded.ArrowForward
            },
            null, tint = pal.textTertiary, modifier = Modifier.size(14.dp),
        )
        Text(l.text, style = MaterialTheme.typography.bodyMedium, color = pal.textSecondary, maxLines = 1, overflow = TextOverflow.Ellipsis,
            modifier = Modifier.weight(1f))
        // Ended since the user last looked: 新进展's colour, which means just that (docs/ui-guidelines.md 4.3).
        if (l.fresh) Text("新", style = MaterialTheme.typography.labelSmall, color = StatePalette.unread.text(), maxLines = 1)
    }
}

/**
 * A conversation before a /clear, folded to one line: "之前的对话 · <its
 * first thing> · N 件", when it began; opens in place on its things
 * (docs/ui-guidelines.md 7.6).
 */
@Composable
fun ConversationLine(c: Conversation, open: Boolean, onToggle: () -> Unit, modifier: Modifier = Modifier, team: String = "") {
    val pal = palette
    val turn by animateFloatAsState(if (open) 90f else 0f, Motion.snappy(), label = "chevron")
    val first = c.things.firstOrNull()?.let { thingTitle(it, team) }
    Row(
        modifier.fillMaxWidth().clip(RoundedCornerShape(Radius.brief)).background(pal.card)
            .clickable(role = Role.Button, onClickLabel = if (open) "收起之前的对话" else "展开之前的对话", onClick = onToggle)
            .semantics { stateDescription = if (open) "已展开" else "已收起" }
            .padding(start = Space.xl, end = Space.m, top = Space.l, bottom = Space.l),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Text(
            listOfNotNull("之前的对话", first, "${c.things.size} 件").joinToString(" · "), style = MaterialTheme.typography.bodyMedium,
            color = pal.textSecondary, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f),
        )
        if (c.startedAt > 0) {
            Spacer(Modifier.width(Space.m))
            Text(turnClock(c.startedAt), style = MaterialTheme.typography.labelMedium.merge(Tabular), color = pal.textSecondary, maxLines = 1)
        }
        Icon(Icons.AutoMirrored.Rounded.KeyboardArrowRight, null, tint = pal.textTertiary, modifier = Modifier.size(20.dp).rotate(turn))
    }
}

/** Over this conversation when a /clear began it: "14:06 新对话 · 3 件事". */
fun conversationTitle(c: Conversation): String =
    listOfNotNull(c.startedAt.takeIf { it > 0 }?.let(::turnClock), "新对话").joinToString(" ") + if (c.things.isEmpty()) "" else " · ${c.things.size} 件事"

/** A leader a keeper opened, in the keeper's conversation (docs/layout.md §11.3). */
@Composable
fun LeaderInChat(l: Placed, now: Long, onOpen: () -> Unit, modifier: Modifier = Modifier) {
    BriefCard(l, preview(l.s.nowLine()), metaLine(l, now, teamLine(l)), modifier.padding(end = Space.xxxl), faceSize = 28.dp, onClick = onOpen)
}

/** Which turn each of a keeper's leaders goes after: the last one that names it, else the latest. */
fun leadersByTurn(turns: List<Turn>, leaders: List<Placed>): Map<String, List<Placed>> {
    if (turns.isEmpty()) return emptyMap()
    return leaders.groupBy { l ->
        val names = listOf(l.s.goal(), l.s.title).filter { it.length >= 2 }
        (turns.lastOrNull { t -> names.any { it in t.answer } } ?: turns.last()).turn_id
    }
}

/** A worker's breadcrumb: "<项目> › <Leader 目标> › Worker：<任务>". */
fun crumbs(p: Placed, leader: Placed?): String = listOfNotNull(p.project, leader?.s?.goal(), "Worker：${p.s.goal()}").joinToString(" › ")
