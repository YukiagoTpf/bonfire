package app.bonfire.ui

import androidx.compose.animation.AnimatedVisibility
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.IntrinsicSize
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxHeight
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
import androidx.compose.material.icons.rounded.ExpandLess
import androidx.compose.material.icons.rounded.ExpandMore
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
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
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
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
import bonfire.v1.TurnState

/*
 * The session page's brief, folded turns and team (docs/layout.md §11.3).
 */

/**
 * The brief under the title: what it is for, where it stands, and what it
 * asks of you; folds to its goal. [ask] is a card passed up to it (a
 * worker's, through its leader), answered right here.
 */
@Composable
fun BriefHeader(
    p: Placed, meta: String, ask: Interaction?, agent: String, onAnswer: suspend (Interaction, Resolution) -> String?,
    modifier: Modifier = Modifier,
) {
    val pal = palette
    var folded by rememberSaveable(p.id) { mutableStateOf(false) }
    val waits = p.waitsOnYou
    val askText = if (waits) secondLine(p, ask).takeIf { it != preview(p.s.nowLine()) }.orEmpty() else ""
    Column(
        modifier.fillMaxWidth().clip(RoundedCornerShape(Radius.brief)).background(pal.card).height(IntrinsicSize.Min),
    ) {
        Row(Modifier.fillMaxWidth().height(IntrinsicSize.Min)) {
            if (waits) Box(Modifier.width(3.dp).fillMaxHeight().background(StatePalette.needsYou.dot))
            Column(Modifier.weight(1f).padding(start = Space.xl, top = Space.l, bottom = Space.l), verticalArrangement = Arrangement.spacedBy(Space.xxs)) {
                Text(p.s.goal(), style = MaterialTheme.typography.titleMedium, maxLines = if (folded) 1 else 2, overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.semantics { heading() })
                AnimatedVisibility(!folded) {
                    Column(verticalArrangement = Arrangement.spacedBy(Space.xxs)) {
                        val now = preview(p.s.nowLine())
                        if (now.isNotBlank()) Text(now, style = MaterialTheme.typography.bodyMedium, color = pal.textSecondary, maxLines = 3, overflow = TextOverflow.Ellipsis)
                        val outcome = p.s.brief?.outcome.orEmpty()
                        if (outcome.isNotBlank()) Text("结果：$outcome", style = MaterialTheme.typography.bodyMedium, color = pal.textSecondary, maxLines = 2, overflow = TextOverflow.Ellipsis)
                        if (askText.isNotBlank()) Text(askText, style = MaterialTheme.typography.bodyMedium, color = pal.text, maxLines = 3, overflow = TextOverflow.Ellipsis)
                        MetaLine(p.dotState, meta)
                    }
                }
            }
            IconButton({ folded = !folded }) {
                Icon(if (folded) Icons.Rounded.ExpandMore else Icons.Rounded.ExpandLess, if (folded) "展开简报" else "收起简报", tint = pal.textTertiary)
            }
        }
        // The question passed up: answered here, not on the worker's page.
        if (ask != null && !folded) {
            Box(Modifier.padding(start = Space.m, end = Space.m, bottom = Space.m)) { InteractionPanel(ask, agent) { r -> onAnswer(ask, r) } }
        }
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
fun TeamPane(workers: List<Placed>, now: Long, selected: String?, onOpen: (Placed) -> Unit, onStop: (() -> Unit)?, modifier: Modifier = Modifier) {
    val pal = palette
    LazyColumn(
        modifier.fillMaxSize(), contentPadding = PaddingValues(horizontal = Space.xl, vertical = Space.l),
        verticalArrangement = Arrangement.spacedBy(Space.l),
    ) {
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

/**
 * A turn folded to one line (docs/layout.md §11.3): its digest, else what
 * you said and the first line of the answer; when it ended.
 */
@Composable
fun DigestRow(t: Turn, onClick: () -> Unit, modifier: Modifier = Modifier) {
    val pal = palette
    val (said, did) = digestParts(t)
    Row(
        modifier.fillMaxWidth().clip(RoundedCornerShape(Radius.control)).clickable(role = Role.Button, onClickLabel = "展开这一轮", onClick = onClick)
            .padding(horizontal = Space.xs, vertical = Space.s),
        verticalAlignment = Alignment.Top,
    ) {
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(Space.xxs)) {
            Text(said, style = MaterialTheme.typography.bodyMedium, color = pal.text, maxLines = 1, overflow = TextOverflow.Ellipsis)
            if (did.isNotBlank()) Text(did, style = MaterialTheme.typography.bodySmall, color = pal.textSecondary, maxLines = 1, overflow = TextOverflow.Ellipsis)
        }
        val at = t.ended_at_ms.takeIf { it > 0 } ?: t.started_at_ms
        if (at > 0) {
            Spacer(Modifier.width(Space.m))
            Text(turnClock(at), style = MaterialTheme.typography.labelSmall, color = pal.textTertiary)
        }
    }
}

/** A turn's digest as two lines: what was asked, and what came of it. */
fun digestParts(t: Turn): Pair<String, String> {
    val d = t.digest.trim()
    if (d.isNotEmpty()) {
        val i = d.indexOf('→')
        return if (i > 0) d.substring(0, i).trim() to d.substring(i + 1).trim() else d to ""
    }
    val said = t.prompt.lineSequence().map { it.trim() }.firstOrNull { it.isNotEmpty() }.orEmpty()
    val did = preview(t.answer).lineSequence().map { it.trim() }.firstOrNull { it.isNotEmpty() }.orEmpty()
    return (if (said.isNotEmpty()) "你：$said" else "这一轮") to did
}

/** "18:24", or "11/04 18:24" before today. */
fun turnClock(ms: Long): String {
    val fmt = if (System.currentTimeMillis() - ms < 20 * 60 * 60 * 1000L) "HH:mm" else "MM/dd HH:mm"
    return java.text.SimpleDateFormat(fmt, java.util.Locale.ROOT).format(java.util.Date(ms))
}

/** The turns that ended since [seenAt]; the block shows when two or more did (docs/layout.md §11.3). */
fun awayTurns(turns: List<Turn>, seenAt: Long): List<Turn> =
    if (seenAt <= 0) emptyList() else turns.filter { it.state != TurnState.TURN_STATE_RUNNING && it.ended_at_ms > seenAt }

/** "2 小时", "40 分钟": how long the user was away. */
fun awayFor(seenAt: Long, now: Long): String {
    val m = ((now - seenAt) / 60_000).coerceAtLeast(1)
    return when {
        m < 60 -> "$m 分钟"
        m < 48 * 60 -> "${m / 60} 小时"
        else -> "${m / 1440} 天"
    }
}

/** "你离开的 2 小时里": the turns run meanwhile, their digests one after another. */
@Composable
fun AwayBlock(turns: List<Turn>, seenAt: Long, now: Long, modifier: Modifier = Modifier) {
    val pal = palette
    Column(
        modifier.fillMaxWidth().clip(RoundedCornerShape(Radius.brief)).background(pal.card).padding(Space.xl),
        verticalArrangement = Arrangement.spacedBy(Space.xs),
    ) {
        Text("你离开的 ${awayFor(seenAt, now)}里", style = MaterialTheme.typography.labelMedium, color = pal.textSecondary)
        Text(
            turns.joinToString("；") { digestParts(it).second.ifEmpty { digestParts(it).first } }, style = MaterialTheme.typography.bodyMedium,
            color = pal.text, maxLines = 4, overflow = TextOverflow.Ellipsis,
        )
    }
}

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
