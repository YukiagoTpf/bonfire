package app.bonfire.ui

import androidx.compose.foundation.layout.heightIn
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.material3.minimumInteractiveComponentSize
import app.bonfire.ui.theme.LocalReducedMotion
import app.bonfire.data.TurnTools
import android.content.ClipData
import android.content.Intent
import android.os.Build
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.animateContentSize
import androidx.compose.animation.core.LinearEasing
import androidx.compose.animation.core.animateFloat
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.core.infiniteRepeatable
import androidx.compose.animation.core.rememberInfiniteTransition
import androidx.compose.animation.core.tween
import androidx.compose.animation.expandVertically
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.shrinkVertically
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.IntrinsicSize
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.offset
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.rounded.KeyboardArrowRight
import androidx.compose.material.icons.rounded.Build
import androidx.compose.material.icons.rounded.Checklist
import androidx.compose.material.icons.rounded.ContentCopy
import androidx.compose.material.icons.rounded.Description
import androidx.compose.material.icons.rounded.Edit
import androidx.compose.material.icons.rounded.EditNote
import androidx.compose.material.icons.rounded.FormatQuote
import androidx.compose.material.icons.rounded.Groups
import androidx.compose.material.icons.rounded.Info
import androidx.compose.material.icons.rounded.Lightbulb
import androidx.compose.material.icons.rounded.Public
import androidx.compose.material.icons.rounded.Refresh
import androidx.compose.material.icons.rounded.Search
import androidx.compose.material.icons.rounded.Share
import androidx.compose.material.icons.rounded.SmartToy
import androidx.compose.material.icons.rounded.Terminal
import androidx.compose.material.icons.rounded.Warning
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.rotate
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.platform.ClipEntry
import androidx.compose.ui.platform.LocalClipboard
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalHapticFeedback
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontStyle
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import app.bonfire.data.Files
import app.bonfire.data.toAttachment
import app.bonfire.ui.theme.Mono
import app.bonfire.ui.theme.Motion
import app.bonfire.ui.theme.Radius
import app.bonfire.ui.theme.Space
import app.bonfire.ui.theme.StatePalette
import app.bonfire.ui.theme.palette
import app.bonfire.ui.theme.text
import app.bonfire.ui.theme.tint
import bonfire.v1.ApiError
import bonfire.v1.Item
import bonfire.v1.ItemKind
import bonfire.v1.Role
import bonfire.v1.Step
import bonfire.v1.StepKind
import bonfire.v1.ToolKind
import bonfire.v1.Turn
import bonfire.v1.TurnState
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

/*
 * A turn as the agent went through it (docs/features.md §3.8,
 * docs/ui-polish.md U1, U2, U3, U5): every answer in order, the work
 * between two answers folded into one line that opens on its steps, what
 * the agent does right now while it runs, and chips that sum the turn up.
 */

/** A turn's content, in order. */
private sealed interface Segment {
    data class Words(val step: Step) : Segment

    /** The context compacted: a line across the turn. */
    data class Compacted(val step: Step) : Segment

    /** Model API errors in a row: a card (docs/protocol.md §6.8). */
    data class ApiFailure(val step: Step) : Segment

    /** A scheduled wakeup started the turn: a line with what it asked. */
    data class Wakeup(val step: Step) : Segment

    /** A background task's notification started the turn: a line with how it ended. */
    data class Task(val step: Step) : Segment

    /** A message the user sent meanwhile, where the agent took it in. */
    data class Interjection(val text: String, val seq: Long) : Segment

    /**
     * The team's interjections in the user's turn, those in a row as one faint line that opens in place
     * (docs/layout.md §11.3). [at]: where the first came, for the line's key.
     */
    data class Team(val texts: List<String>, val at: Long) : Segment {
        val key get() = "team$at"
    }

    /** Tool calls, thoughts and notices between two answers. */
    data class Work(val steps: List<Step>) : Segment {
        val key get() = "w${steps.first().seq_from}"
        val from get() = steps.first().seq_from
        val to get() = steps.last().seq_to

        /** Holds this item: where a file it sent goes. */
        fun holds(seq: Long) = seq > 0 && seq in from..to
    }
}

/** Whether the hub said where each message taken in midway came. */
private fun placesInterjections(t: Turn) = t.interjections.isNotEmpty() && t.interjection_seqs.size == t.interjections.size

private fun segments(t: Turn): List<Segment> {
    // Folded before turns carried every answer: the work, then the last one.
    if (t.answer.isNotBlank() && t.steps.none { it.kind == StepKind.STEP_KIND_TEXT && it.text.isNotEmpty() }) {
        val work = t.steps.dropLastWhile { it.kind == StepKind.STEP_KIND_TEXT }
        return listOfNotNull(
            work.takeIf { it.isNotEmpty() }?.let { Segment.Work(it) },
            t.answer.takeIf { it.isNotBlank() }?.let {
                Segment.Words(Step(kind = StepKind.STEP_KIND_TEXT, text = it, seq_from = t.seq_to, seq_to = t.seq_to))
            },
        )
    }
    val out = mutableListOf<Segment>()
    var work = mutableListOf<Step>()
    // Messages taken in midway go where they came, when the hub says where
    // (docs/ui-polish.md §4, F7).
    val team = teamInterjections(t)
    val said = ArrayDeque(if (placesInterjections(t)) t.interjections.zip(t.interjection_seqs).withIndex().toList() else emptyList())
    // The user's as bubbles; the team's next to the team's, with nothing between, one line; none in the team's
    // own turn, whose line on top has them (teamWords).
    fun interjection(i: Int, text: String, seq: Long) {
        val last = out.lastOrNull()
        when {
            i !in team -> out += Segment.Interjection(text, seq)
            t.from_team -> {}
            last is Segment.Team -> out[out.lastIndex] = last.copy(texts = last.texts + text)
            else -> out += Segment.Team(listOf(text), seq)
        }
    }
    for (s in t.steps) {
        while (said.isNotEmpty() && said.first().value.second < s.seq_from) {
            if (work.isNotEmpty()) out += Segment.Work(work).also { work = mutableListOf() }
            val (i, w) = said.removeFirst()
            interjection(i, w.first, w.second)
        }
        if (s.kind == StepKind.STEP_KIND_TEXT) {
            // Folded before the hub kept the words: nothing to show.
            if (s.text.isEmpty()) continue
            if (work.isNotEmpty()) out += Segment.Work(work).also { work = mutableListOf() }
            out += Segment.Words(s)
        } else if (s.kind == StepKind.STEP_KIND_NOTICE && s.label == "compacted") {
            if (work.isNotEmpty()) out += Segment.Work(work).also { work = mutableListOf() }
            out += Segment.Compacted(s)
        } else if (s.kind == StepKind.STEP_KIND_NOTICE && s.label == "api_error" && s.api_error != null) {
            if (work.isNotEmpty()) out += Segment.Work(work).also { work = mutableListOf() }
            out += Segment.ApiFailure(s)
        } else if (s.kind == StepKind.STEP_KIND_NOTICE && s.label == "wakeup") {
            if (work.isNotEmpty()) out += Segment.Work(work).also { work = mutableListOf() }
            out += Segment.Wakeup(s)
        } else if (s.kind == StepKind.STEP_KIND_NOTICE && s.label == "task_notification") {
            // Only one that starts a turn is a step; those taken in midway are markers.
            if (work.isNotEmpty()) out += Segment.Work(work).also { work = mutableListOf() }
            out += Segment.Task(s)
        } else {
            work += s
        }
    }
    if (work.isNotEmpty()) out += Segment.Work(work)
    for ((i, w) in said) interjection(i, w.first, w.second)
    return out
}

/**
 * The team's words in place of a bubble: one faint line "队伍内部 · N 条" that opens on them in the secondary
 * colour, and folds again (docs/layout.md §11.3).
 */
@Composable
private fun TeamWords(texts: List<String>, expanded: Boolean, onToggle: () -> Unit) {
    val p = palette
    val chevron by animateFloatAsState(if (expanded) 90f else 0f, Motion.snappy(), label = "chevron")
    Column(Modifier.fillMaxWidth()) {
        Row(
            Modifier.minimumInteractiveComponentSize().clip(RoundedCornerShape(Radius.badge))
                .clickable(onClickLabel = if (expanded) "收起队伍内部的话" else "展开队伍内部的话", onClick = onToggle)
                .semantics { stateDescription = if (expanded) "已展开" else "已收起" }
                .padding(vertical = Space.xs, horizontal = Space.xxs),
            verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Space.s),
        ) {
            // As quiet as a work line: the icons in the faintest colour, the words not, as they can be tapped
            // (docs/ui-guidelines.md 4.4).
            Icon(Icons.Rounded.Groups, null, tint = p.textTertiary, modifier = Modifier.size(14.dp))
            Text(teamWordsLine(texts.size), style = MaterialTheme.typography.labelSmall, color = p.textSecondary, maxLines = 1)
            Icon(Icons.AutoMirrored.Rounded.KeyboardArrowRight, null, tint = p.textTertiary, modifier = Modifier.size(16.dp).rotate(chevron))
        }
        AnimatedVisibility(
            expanded,
            enter = expandVertically(Motion.smooth()) + fadeIn(Motion.smooth()),
            exit = shrinkVertically(Motion.smooth()) + fadeOut(Motion.snappy()),
        ) {
            Row(Modifier.height(IntrinsicSize.Min).padding(start = Space.xs, top = Space.s, bottom = Space.xs)) {
                Box(Modifier.width(2.dp).fillMaxHeight().clip(CircleShape).background(p.separator))
                SelectionContainer {
                    Column(Modifier.padding(start = Space.l), verticalArrangement = Arrangement.spacedBy(Space.s)) {
                        for (text in texts) Text(text.trim(), style = MaterialTheme.typography.bodyMedium, color = p.textSecondary)
                    }
                }
            }
        }
    }
}

/** Tool calls by kind, and thoughts, over some steps. */
private class Tally(steps: List<Step>) {
    val tools = linkedMapOf<ToolKind, Int>()
    var thinking = 0
    var calls = 0

    init {
        for (s in steps) {
            when (s.kind) {
                StepKind.STEP_KIND_TOOLS -> if (s.tools.isEmpty() && s.count > 0) {
                    // From a daemon that does not tell kinds apart.
                    tools[ToolKind.TOOL_KIND_OTHER] = (tools[ToolKind.TOOL_KIND_OTHER] ?: 0) + s.count
                } else {
                    for (c in s.tools) tools[c.kind] = (tools[c.kind] ?: 0) + c.count
                }
                StepKind.STEP_KIND_THINKING -> thinking += s.count
                else -> {}
            }
        }
        calls = tools.values.sum()
    }

    fun has(kind: ToolKind) = (tools[kind] ?: 0) > 0
}

fun toolIcon(kind: ToolKind): ImageVector = when (kind) {
    ToolKind.TOOL_KIND_READ -> Icons.Rounded.Description
    ToolKind.TOOL_KIND_EDIT -> Icons.Rounded.Edit
    ToolKind.TOOL_KIND_RUN -> Icons.Rounded.Terminal
    ToolKind.TOOL_KIND_SEARCH -> Icons.Rounded.Search
    ToolKind.TOOL_KIND_WEB -> Icons.Rounded.Public
    ToolKind.TOOL_KIND_AGENT -> Icons.Rounded.SmartToy
    ToolKind.TOOL_KIND_TASKS -> Icons.Rounded.Checklist
    else -> Icons.Rounded.Build
}

/**
 * One turn. [open] holds which of its work lines are opened (by key) and
 * [loadItems] fetches a range's items for them; [onQuote] puts an answer
 * into the box.
 */
@Composable
fun TurnView(
    t: Turn,
    cwd: String,
    items: Map<Long, Item>,
    open: MutableMap<String, Boolean>,
    loadItems: suspend (Long, Long) -> Unit,
    onQuote: (String) -> Unit,
    live: String = "",
    // Tries the turn again after the agent gave up on a passing error; given for the latest turn only.
    onRetry: (() -> Unit)? = null,
    // The team's words this turn starts a run of (teamWords): one line on top, in place of its prompt.
    teamWords: List<String> = emptyList(),
    // The session is waiting on the user: no activity spinner (docs/ui-guidelines.md 9.7).
    waiting: Boolean = false,
    bubble: @Composable (String, String?, List<bonfire.v1.Attachment>) -> Unit,
) {
    if (isCommand(t)) {
        CommandLine(t, waiting)
        return
    }
    val scope = rememberCoroutineScope()
    val running = t.state == TurnState.TURN_STATE_RUNNING
    val writing = running && live.isNotBlank()
    val segs = remember(t.turn_id, t.rev) { segments(t) }
    val hasOpenWork = segs.any { it is Segment.Work && open[t.turn_id + it.key] == true }
    val tools = remember(items, t.seq_from, t.seq_to, hasOpenWork) {
        TurnTools(if (hasOpenWork) (t.seq_from..t.seq_to).mapNotNull { items[it] } else emptyList())
    }
    val lastWords = segs.indexOfLast { it is Segment.Words }
    val placed = placesInterjections(t)
    fun toggle(w: Segment.Work) {
        val now = open[t.turn_id + w.key] != true
        open[t.turn_id + w.key] = now
        if (now) scope.launch { loadItems(t.seq_from, t.seq_to) }
    }
    // Folded by an older hub, which did not say where they came: the user's as bubbles, then the team's as one
    // line (none in the team's own turn: the line on top has them).
    val team = remember(t.turn_id, t.rev) { teamInterjections(t) }
    @Composable
    fun unplacedSaid() {
        for ((j, text) in t.interjections.withIndex()) if (j !in team) bubble(text, "中途补充", emptyList())
        if (team.isNotEmpty() && !t.from_team) {
            val k = t.turn_id + "team-unplaced"
            TeamWords(team.map { t.interjections[it] }, open[k] == true) { open[k] = open[k] != true }
        }
    }
    Column(verticalArrangement = Arrangement.spacedBy(Space.m)) {
        // The team's prompt is not the user's to see as theirs (docs/layout.md §11.3).
        if (teamWords.isNotEmpty()) {
            val k = t.turn_id + "team"
            TeamWords(teamWords, open[k] == true) { open[k] = open[k] != true }
        } else if (!t.from_team && (t.prompt.isNotBlank() || t.prompt_attachments.isNotEmpty())) bubble(t.prompt, null, t.prompt_attachments)
        segs.forEachIndexed { i, seg ->
            // Folded by an older hub, which did not say where they came:
            // before the last answer, as far as the transcript lets us tell.
            if (i == lastWords && !running && !placed) unplacedSaid()
            when (seg) {
                is Segment.Words -> Words(seg.step, items, last = i == lastWords && !running, onQuote = onQuote) {
                    scope.launch { loadItems(seg.step.seq_from, seg.step.seq_from) }
                }
                is Segment.Work -> {
                    WorkGroup(seg, cwd, items, tools, open[t.turn_id + seg.key] == true, live = running && i == segs.lastIndex, open = open) { toggle(seg) }
                    // What it sent to the phone, where it sent it.
                    val sent = t.shared.filter { seg.holds(it.seq) }
                    if (sent.isNotEmpty()) AttachmentList(sent, end = false)
                }
                is Segment.Compacted -> CompactionLine(seg.step.compaction)
                is Segment.ApiFailure -> {
                    val e = seg.step.api_error
                    val last = i == segs.lastIndex && !running && e?.gave_up == true && e.temporary
                    ApiErrorCard(seg.step, if (last) onRetry else null)
                }
                is Segment.Wakeup -> WakeupLine(seg.step.text)
                is Segment.Task -> TaskLine(seg.step.text)
                is Segment.Interjection -> bubble(seg.text, "中途补充", t.interjection_attachments.filter { it.seq == seg.seq })
                is Segment.Team -> {
                    val k = t.turn_id + seg.key
                    TeamWords(seg.texts, open[k] == true) { open[k] = open[k] != true }
                }
            }
        }
        if ((running || lastWords < 0) && !placed) unplacedSaid()
        // Sent from work this page can't place (folded by an older hub).
        val unplaced = t.shared.filter { a -> segs.none { it is Segment.Work && it.holds(a.seq) } }
        if (unplaced.isNotEmpty()) AttachmentList(unplaced, end = false)
        if (writing) LiveWords(live)
        if (running && !waiting) Activity(t, writing)
        if (t.state == TurnState.TURN_STATE_INTERRUPTED) {
            Text(
                interruptedLine(t),
                style = MaterialTheme.typography.labelSmall.merge(TextStyle(fontFeatureSettings = "tnum")),
                color = palette.textSecondary,
            )
        }
        if (!running) {
            Summary(t, cwd) { kind ->
                // A chip opens the work lines with that kind of call.
                for (seg in segs) {
                    if (seg is Segment.Work && Tally(seg.steps).has(kind) && open[t.turn_id + seg.key] != true) toggle(seg)
                }
            }
        }
    }
}

/** A turn that only ran a command of the agent's own (/effort, /model, /compact): no model, nothing to read but what it said. */
private fun isCommand(t: Turn) = t.prompt.startsWith("/") && t.answer.isEmpty() && t.steps.all { it.kind == StepKind.STEP_KIND_NOTICE }

/**
 * A command that changed nothing (a picker closed without a choice, as when
 * the app reads the model list): left out of the page.
 */
fun isUnchanged(t: Turn) = isCommand(t) && t.steps.isNotEmpty() && t.steps.all { it.label == "unchanged" }

/** Such a turn as one quiet line: the command and what it said. */
@Composable
private fun CommandLine(t: Turn, waiting: Boolean = false) {
    val p = palette
    val said = t.steps.firstOrNull { it.label != "compacted" && it.text.isNotEmpty() }?.text?.lineSequence()?.first().orEmpty()
    Column(verticalArrangement = Arrangement.spacedBy(Space.xs)) {
        for (s in t.steps) if (s.label == "compacted") CompactionLine(s.compaction)
        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Space.s)) {
            Icon(Icons.Rounded.Terminal, null, tint = p.textTertiary, modifier = Modifier.size(14.dp))
            Text(t.prompt, style = Mono, color = p.textSecondary, maxLines = 1)
            when {
                said.isNotEmpty() -> Text(said, style = MaterialTheme.typography.labelSmall, color = p.textTertiary, maxLines = 1, overflow = TextOverflow.Ellipsis)
                t.state == TurnState.TURN_STATE_RUNNING && !waiting -> CircularProgressIndicator(Modifier.size(12.dp), strokeWidth = 1.5.dp, color = p.textTertiary)
            }
        }
    }
}

/** An answer. A long one shows its first part until asked for the rest. */
@Composable
private fun Words(step: Step, items: Map<Long, Item>, last: Boolean, onQuote: (String) -> Unit, onMore: () -> Unit) {
    val p = palette
    val full = items[step.seq_from]?.text?.takeIf { step.text_full_size > 0 && it.length > step.text.length }
    val text = full ?: step.text
    Column(verticalArrangement = Arrangement.spacedBy(Space.s)) {
        SelectionContainer { MarkdownText(text) }
        if (step.text_full_size > 0 && full == null) TextLink("显示全部", onMore)
        // Images it names show in place; videos and PDFs wait for a tap.
        val named = remember(text) { app.bonfire.data.namedFiles(text) }
        val images = named.filter { Files.mimeOf(it).startsWith("image/") }
        if (images.isNotEmpty()) NamedImages(images)
        if (named.size > images.size) NamedFiles(named - images.toSet())
        val ports = remember(text) { app.bonfire.net.namedPorts(text) }
        if (ports.isNotEmpty()) PortChips(ports)
        if (last) AnswerActions(text, onQuote)
    }
}

/** Under an answer: copy, share, quote it in a reply (docs/ui-polish.md U3). */
@Composable
private fun AnswerActions(text: String, onQuote: (String) -> Unit) {
    val p = palette
    val ctx = LocalContext.current
    val clipboard = LocalClipboard.current
    val haptics = LocalHapticFeedback.current
    val scope = rememberCoroutineScope()
    val feedback = LocalFeedback.current
    // Each key keeps its icon small and takes 48 dp to hit (docs/ui-guidelines.md 2.2).
    Row(Modifier.offset(x = -Space.m), verticalAlignment = Alignment.CenterVertically) {
        SmallIconButton(Icons.Rounded.ContentCopy, "复制这段回答", {
            scope.launch {
                clipboard.setClipEntry(ClipEntry(ClipData.newPlainText("Bonfire", text)))
                haptics.performHapticFeedback(HapticFeedbackType.Confirm)
                // Android 13 and later show what was copied themselves (docs/ui-guidelines.md 5.9).
                if (Build.VERSION.SDK_INT < Build.VERSION_CODES.TIRAMISU) feedback?.done("已复制")
            }
        })
        SmallIconButton(Icons.Rounded.Share, "分享这段回答", {
            ctx.startActivity(Intent.createChooser(Intent(Intent.ACTION_SEND).setType("text/plain").putExtra(Intent.EXTRA_TEXT, text), null))
        })
        SmallIconButton(Icons.Rounded.FormatQuote, "引用这段回答", { onQuote(text) })
    }
}

/**
 * The work between two answers: "跑命令 2 · 读文件 5 · 思考 1 · 1 分 3 秒 ›",
 * opening on its steps along a thin rule.
 */
@Composable
private fun WorkGroup(
    w: Segment.Work, cwd: String, items: Map<Long, Item>, tools: TurnTools, expanded: Boolean, live: Boolean,
    // The page's open lines: its tool calls' too, which an update to the turn would otherwise close
    // (docs/ui-research.md R8).
    open: MutableMap<String, Boolean>,
    onToggle: () -> Unit,
) {
    val p = palette
    val tally = remember(w) { Tally(w.steps) }
    val chevron by animateFloatAsState(if (expanded) 90f else 0f, Motion.snappy(), label = "chevron")
    // Steps folded before the hub kept times have none.
    val start = w.steps.first().started_at_ms
    val end = w.steps.last().ended_at_ms
    val ms = if (start > 0 && end > start) end - start else 0
    Column {
        Row(
            Modifier.minimumInteractiveComponentSize().clip(RoundedCornerShape(Radius.badge))
                .clickable(onClickLabel = if (expanded) "收起步骤" else "展开步骤", onClick = onToggle)
                .semantics { stateDescription = if (expanded) "已展开" else "已收起" }
                .padding(vertical = Space.xs, horizontal = Space.xxs),
            verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Space.s),
        ) {
            val first = tally.tools.keys.firstOrNull()
            Icon(
                if (first != null) toolIcon(first) else Icons.Rounded.Lightbulb, null,
                tint = p.textTertiary, modifier = Modifier.size(14.dp),
            )
            Text(
                listOfNotNull(
                    tally.tools.entries.joinToString(" · ") { (k, n) -> "${toolKindName(k)} $n" }.ifBlank { null },
                    tally.thinking.takeIf { it > 0 }?.let { "思考 $it" },
                    w.steps.count { it.kind == StepKind.STEP_KIND_NOTICE }.takeIf { it > 0 }?.let { "提示 $it" },
                ).ifEmpty { listOf("查看步骤") }.plus(listOfNotNull(if (!live && ms >= 1_000) duration(ms) else null)).joinToString(" · "),
                style = MaterialTheme.typography.labelSmall, color = p.textSecondary, maxLines = 2, overflow = TextOverflow.Ellipsis,
            )
            Icon(Icons.AutoMirrored.Rounded.KeyboardArrowRight, null, tint = p.textTertiary, modifier = Modifier.size(16.dp).rotate(chevron))
        }
        AnimatedVisibility(
            expanded,
            enter = expandVertically(Motion.smooth()) + fadeIn(Motion.smooth()),
            exit = shrinkVertically(Motion.smooth()) + fadeOut(Motion.snappy()),
        ) {
            Row(Modifier.height(IntrinsicSize.Min).padding(start = Space.xs, top = Space.s)) {
                Box(Modifier.width(2.dp).fillMaxHeight().clip(CircleShape).background(p.separator))
                Column(Modifier.padding(start = Space.l), verticalArrangement = Arrangement.spacedBy(Space.m)) {
                    val inGroup = (w.from..w.to).mapNotNull { items[it] }
                    if (inGroup.isEmpty()) CircularProgressIndicator(Modifier.size(16.dp), strokeWidth = 2.dp, color = p.textTertiary)
                    // Screenshots it took and images it read: here, not with the answers.
                    val images = inGroup.mapNotNull { it.image?.takeIf { i -> it.kind == ItemKind.ITEM_KIND_IMAGE && i.blob_id.isNotEmpty() }?.toAttachment() }
                    for (it in inGroup) {
                        val call = tools.calls[it.seq]
                        if (call != null) {
                            val k = "call:${call.seq}"
                            ToolCall(call, tools.results[call.tool_use_id], cwd, open[k] == true) { open[k] = open[k] != true }
                        } else if (it.kind == ItemKind.ITEM_KIND_IMAGE && it.image?.blob_id?.isNotEmpty() == true) {
                            BlobImage(it.image!!.toAttachment(), 100.dp, set = images)
                        } else if (it.kind != ItemKind.ITEM_KIND_TOOL_USE &&
                            !(it.kind == ItemKind.ITEM_KIND_TOOL_RESULT && tools.results[it.tool_use_id]?.seq == it.seq)
                        ) {
                            StepItem(it)
                        }
                    }
                }
            }
        }
    }
}

/**
 * One tool call with its result: an icon for its kind, what it is about,
 * how long it took. Opening it shows its input and output.
 */
@Composable
private fun ToolCall(use: Item, result: Item?, cwd: String, open: Boolean, onToggle: () -> Unit) {
    val p = palette
    val failed = result?.is_error == true
    // Commands' output is worth a glance; a file's content is not, nor an
    // edit's "updated successfully" under its diff.
    val showResult = failed || (use.tool_kind == ToolKind.TOOL_KIND_RUN && result != null) || (open && use.diff.isEmpty())
    Column(verticalArrangement = Arrangement.spacedBy(Space.xs)) {
        Row(
            Modifier.fillMaxWidth().heightIn(min = 48.dp).clip(RoundedCornerShape(Radius.badge))
                .clickable(onClickLabel = if (open) "收起这次调用" else "展开这次调用", onClick = onToggle)
                .semantics { stateDescription = if (open) "已展开" else "已收起" }
                .padding(vertical = Space.xxs),
            verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Space.s),
        ) {
            Icon(toolIcon(use.tool_kind), null, tint = p.textSecondary, modifier = Modifier.size(14.dp))
            Text(
                relPath(use.tool_summary.ifBlank { use.file_path }, cwd).ifBlank { use.tool_name }, style = Mono, color = p.text,
                maxLines = if (open) 12 else 2, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f, fill = false),
            )
            if (use.lines_added + use.lines_removed > 0) {
                Text("+${use.lines_added} −${use.lines_removed}", style = MaterialTheme.typography.labelSmall, color = p.textSecondary)
            }
            val ms = if (result != null && result.ts_ms > 0 && use.ts_ms > 0) result.ts_ms - use.ts_ms else 0
            if (ms >= 1_000) Text(duration(ms), style = MaterialTheme.typography.labelSmall, color = p.textTertiary)
        }
        if (open && use.diff.isNotEmpty()) {
            DiffView(use.diff)
        } else if (open && use.tool_input.isNotBlank() && use.tool_input != use.tool_summary) {
            Text(use.tool_input, style = Mono, color = p.textSecondary, maxLines = 12, overflow = TextOverflow.Ellipsis)
        }
        if (showResult && result != null && result.text.isNotBlank()) SelectionContainer {
            Text(
                result.text, style = Mono, color = if (failed) p.danger else p.textSecondary,
                maxLines = if (open) 40 else 6, overflow = TextOverflow.Ellipsis,
                modifier = Modifier.fillMaxWidth().clip(RoundedCornerShape(Radius.control)).background(p.well).padding(Space.m),
            )
        }
    }
}

/** A step that is not a tool call: a thought, a notice, a message, an image. */
@Composable
private fun StepItem(it: Item) {
    val p = palette
    val muted = p.textSecondary
    when (it.kind) {
        ItemKind.ITEM_KIND_TEXT -> Text(
            (if (it.role == Role.ROLE_USER) "你：" else "") + it.text,
            style = MaterialTheme.typography.bodySmall, maxLines = 12, overflow = TextOverflow.Ellipsis,
        )
        ItemKind.ITEM_KIND_THINKING -> Row(horizontalArrangement = Arrangement.spacedBy(Space.s)) {
            Icon(Icons.Rounded.Lightbulb, null, tint = muted, modifier = Modifier.padding(top = 2.dp).size(14.dp))
            Text(it.text.ifBlank { "（思考）" }, style = MaterialTheme.typography.bodySmall, fontStyle = FontStyle.Italic,
                color = muted, maxLines = 6, overflow = TextOverflow.Ellipsis)
        }
        ItemKind.ITEM_KIND_TOOL_RESULT -> if (it.text.isNotBlank()) {
            Text(
                it.text, style = Mono, color = if (it.is_error) p.danger else muted,
                maxLines = 6, overflow = TextOverflow.Ellipsis,
                modifier = Modifier.fillMaxWidth().clip(RoundedCornerShape(Radius.control)).background(p.well).padding(Space.m),
            )
        }
        ItemKind.ITEM_KIND_NOTICE -> Row(horizontalArrangement = Arrangement.spacedBy(Space.s)) {
            Icon(Icons.Rounded.Info, null, tint = muted, modifier = Modifier.padding(top = 1.dp).size(14.dp))
            Text(noticeLabel(it.notice_kind) + if (it.text.isNotBlank()) "：" + it.text else "",
                style = MaterialTheme.typography.labelSmall, color = muted, maxLines = 3, overflow = TextOverflow.Ellipsis)
        }
        ItemKind.ITEM_KIND_IMAGE -> Text("（图片）", style = MaterialTheme.typography.labelSmall, color = muted)
        else -> {}
    }
}

fun noticeLabel(kind: String) = when (kind) {
    "interrupted" -> "已中断"
    "compacted" -> "上下文已压缩"
    "task_notification" -> "后台任务"
    "api_error" -> "API 出错"
    "local_command" -> "本地命令"
    "unchanged" -> "未改动"
    "away_summary" -> "离开期间"
    "wakeup" -> "定时唤醒"
    else -> kind
}

/**
 * While the turn runs: what the agent does now and for how long, with a
 * small spinner; still when the system asks for less motion
 * (docs/ui-polish.md U1, docs/ui-guidelines.md 9.1, 9.2).
 */
@Composable
private fun Activity(t: Turn, writing: Boolean) {
    val p = palette
    var now by remember { mutableLongStateOf(System.currentTimeMillis()) }
    LaunchedEffect(t.turn_id) {
        while (true) {
            now = System.currentTimeMillis()
            delay(1_000)
        }
    }
    val since = t.activity_since_ms.takeIf { it > 0 } ?: t.started_at_ms
    val total = if (t.started_at_ms > 0) now - t.started_at_ms else 0
    // Words on screen and no tool running: it writes rather than thinks.
    val words = writing && t.activity_kind == ToolKind.TOOL_KIND_UNSPECIFIED
    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Space.s)) {
        Icon(
            when {
                words -> Icons.Rounded.EditNote
                t.activity_kind == ToolKind.TOOL_KIND_UNSPECIFIED -> Icons.Rounded.Lightbulb
                else -> toolIcon(t.activity_kind)
            },
            null, tint = StatePalette.working.dot, modifier = Modifier.size(14.dp),
        )
        Text(
            (if (words) "正在写" else activityLabel(t.activity_kind, t.activity)) +
                if (since > 0 && now - since >= 1_000) " · ${duration(now - since)}" else "",
            style = MaterialTheme.typography.labelMedium, color = p.textSecondary, maxLines = 1, overflow = TextOverflow.Ellipsis,
            modifier = Modifier.weight(1f, fill = false),
        )
        if (!LocalReducedMotion.current) CircularProgressIndicator(Modifier.size(12.dp), strokeWidth = 1.5.dp, color = p.textTertiary)
        if (total >= 60_000) Text("共 ${duration(total)}", style = MaterialTheme.typography.labelSmall, color = p.textTertiary)
    }
}

/**
 * The answer being written, read off the agent's screen: laid out as an
 * answer, fainter, until the transcript has it (docs/protocol.md §6.4).
 */
@Composable
private fun LiveWords(text: String) {
    MarkdownText(text, Modifier.fillMaxWidth().animateContentSize(Motion.smooth()), color = palette.textSecondary)
}

/**
 * A finished turn summed up in chips: "改了 3 个文件 +42 −7", "跑了 2 条命令",
 * and how long it took (docs/ui-polish.md U5). The edits chip lists the
 * files; the others open the work with that kind of call.
 */
@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun Summary(t: Turn, cwd: String, onKind: (ToolKind) -> Unit) {
    val p = palette
    val tally = remember(t.turn_id, t.rev) { Tally(t.steps) }
    if (tally.calls == 0 && t.edits.isEmpty()) {
        val ms = t.stats?.duration_ms ?: 0
        if (ms >= 60_000) Text(duration(ms), style = MaterialTheme.typography.labelSmall, color = p.textTertiary)
        return
    }
    var files by remember { mutableStateOf(false) }
    Column(verticalArrangement = Arrangement.spacedBy(Space.s)) {
        FlowRow(horizontalArrangement = Arrangement.spacedBy(Space.s), verticalArrangement = Arrangement.spacedBy(Space.s),
            itemVerticalAlignment = Alignment.CenterVertically) {
            if (t.edits.isNotEmpty()) {
                val added = t.edits.sumOf { it.lines_added }
                val removed = t.edits.sumOf { it.lines_removed }
                Chip(Icons.Rounded.Edit, "改了 ${t.edits.size} 个文件 +$added −$removed", files, opens = true) { files = !files }
            }
            for ((kind, n) in tally.tools) {
                if (kind == ToolKind.TOOL_KIND_EDIT && t.edits.isNotEmpty()) continue
                Chip(toolIcon(kind), toolKindChip(kind, n), false) { onKind(kind) }
            }
            t.stats?.duration_ms?.takeIf { it >= 1_000 }?.let {
                Text(duration(it), style = MaterialTheme.typography.labelSmall, color = p.textTertiary)
            }
        }
        AnimatedVisibility(files, enter = expandVertically(Motion.smooth()) + fadeIn(), exit = shrinkVertically(Motion.smooth()) + fadeOut()) {
            Column(
                Modifier.fillMaxWidth().clip(RoundedCornerShape(Radius.control)).background(p.well).padding(Space.m),
                verticalArrangement = Arrangement.spacedBy(Space.xs),
            ) {
                for (e in t.edits) {
                    val path = relPath(e.path, cwd)
                    Row(horizontalArrangement = Arrangement.spacedBy(Space.s), verticalAlignment = Alignment.CenterVertically) {
                        Text(fileName(path), style = Mono, color = p.text, maxLines = 1)
                        Text(path.removeSuffix(fileName(path)).trimEnd('/'), style = MaterialTheme.typography.labelSmall,
                            color = p.textTertiary, maxLines = 1, overflow = TextOverflow.StartEllipsis, modifier = Modifier.weight(1f))
                        Text("+${e.lines_added} −${e.lines_removed}", style = MaterialTheme.typography.labelSmall, color = p.textSecondary)
                    }
                }
            }
        }
    }
}

/** A summary chip: 48 dp to hit; the files chip says whether its list is open (docs/ui-guidelines.md 2.1, 10.2). */
@Composable
private fun Chip(icon: ImageVector, label: String, on: Boolean, opens: Boolean = false, onClick: () -> Unit) {
    val p = palette
    Row(
        Modifier.minimumInteractiveComponentSize().clip(RoundedCornerShape(Radius.badge)).background(if (on) p.pressed else p.chip)
            .clickable(onClickLabel = if (opens) (if (on) "收起文件列表" else "展开文件列表") else "展开这类步骤", onClick = onClick)
            .then(if (opens) Modifier.semantics { stateDescription = if (on) "已展开" else "已收起" } else Modifier)
            .padding(horizontal = Space.m, vertical = Space.xs),
        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Space.xs),
    ) {
        Icon(icon, null, tint = p.textSecondary, modifier = Modifier.size(13.dp))
        Text(label, style = MaterialTheme.typography.labelSmall, color = p.textSecondary)
    }
}

/** A path inside the session's directory, relative to it. */
fun relPath(path: String, cwd: String): String {
    val dir = cwd.trimEnd('/')
    return if (dir.isNotEmpty() && path.startsWith("$dir/")) path.removePrefix("$dir/") else path
}

/**
 * Model API errors in a row, in plain words: what went wrong, whether it
 * passes by itself, and the agent's own words on demand (docs/protocol.md §6.8).
 */
@Composable
private fun ApiErrorCard(step: Step, onRetry: (() -> Unit)?) {
    val p = palette
    val e = step.api_error ?: return
    var raw by remember { mutableStateOf(false) }
    // A plain card with a small triangle, not a tinted block: amber when it passes by itself, red when
    // something has to be done (docs/ui-guidelines.md 4.6, 5.10).
    Column(
        Modifier.fillMaxWidth().clip(RoundedCornerShape(Radius.card)).background(p.card).padding(Space.l),
        verticalArrangement = Arrangement.spacedBy(Space.s),
    ) {
        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Space.s)) {
            Icon(Icons.Rounded.Warning, if (e.temporary) "提醒" else "出错", tint = if (e.temporary) p.warning else p.danger, modifier = Modifier.size(18.dp))
            Text(apiErrorReason(e), style = MaterialTheme.typography.titleSmall, color = p.text, modifier = Modifier.weight(1f, fill = false))
            if (step.count > 1) Text("× ${step.count}", style = MaterialTheme.typography.labelMedium, color = p.textSecondary)
            Spacer(Modifier.weight(1f))
            Tag(if (e.temporary) "临时故障" else "要处理")
        }
        Text(if (e.gave_up) apiErrorHint(e) else "Agent 在自己重试", style = MaterialTheme.typography.bodySmall, color = p.textSecondary)
        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Space.m)) {
            if (onRetry != null) {
                OutlinedButton(onRetry, contentPadding = PaddingValues(horizontal = Space.l, vertical = 0.dp)) {
                    Icon(Icons.Rounded.Refresh, null, modifier = Modifier.size(16.dp))
                    Spacer(Modifier.width(Space.xs))
                    Text("重试")
                }
            }
            TextLink(if (raw) "收起原文" else "看原文", { raw = !raw }, color = p.textSecondary)
        }
        if (raw) SelectionContainer {
            Text(step.text, style = MaterialTheme.typography.bodySmall.copy(fontFamily = FontFamily.Monospace), color = p.textSecondary)
        }
    }
}

fun apiErrorReason(e: ApiError): String {
    val code = if (e.status > 0) "（${e.status}）" else ""
    return when (e.kind) {
        "auth" -> "登录过期，或者密钥不对"
        "billing" -> "余额或额度不够了"
        "rate_limit" -> "被限流了，或者额度用完了"
        "overloaded" -> "模型那边太忙"
        "server" -> "模型服务出错$code"
        "network" -> "网络不通或者超时"
        "context" -> "上下文太长，装不下了"
        "request" -> "请求被拒绝$code"
        else -> "模型 API 出错$code"
    }
}

fun apiErrorHint(e: ApiError): String = when (e.kind) {
    "auth" -> "在电脑上重新登录（/login），或者检查网关的密钥。"
    "billing" -> "充值，或者换一个账号。"
    "rate_limit" -> "等一会儿再试；额度用完的话要等重置。"
    "overloaded", "server" -> "多半一会儿就好，可以重试。"
    "network" -> "检查电脑的网络和代理，再重试。"
    "context" -> "压缩一下上下文再继续。"
    else -> "看原文找原因。"
}
