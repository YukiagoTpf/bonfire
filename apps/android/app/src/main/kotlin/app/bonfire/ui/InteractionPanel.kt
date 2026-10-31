package app.bonfire.ui

import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.animateColorAsState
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
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.rounded.Check
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateListOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.platform.LocalHapticFeedback
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import app.bonfire.ui.theme.Mono
import app.bonfire.ui.theme.Motion
import app.bonfire.ui.theme.Radius
import app.bonfire.ui.theme.Space
import app.bonfire.ui.theme.StatePalette
import app.bonfire.ui.theme.palette
import app.bonfire.ui.theme.text
import bonfire.v1.Answer
import bonfire.v1.Answers
import bonfire.v1.DialogChoice
import bonfire.v1.HandBack
import bonfire.v1.Interaction
import bonfire.v1.PermissionDecision
import bonfire.v1.PermissionScope
import bonfire.v1.PlanDecision
import bonfire.v1.PlanMode
import bonfire.v1.Question
import bonfire.v1.Resolution
import com.mikepenz.markdown.m3.Markdown
import kotlinx.coroutines.launch

/**
 * A card answered in full on the session page: several questions, multiple
 * choice and own answers, plan feedback, typed dialog answers
 * (docs/protocol.md §7).
 */
@Composable
fun InteractionPanel(ix: Interaction, agent: String, onAnswer: suspend (Resolution) -> String?) {
    val scope = rememberCoroutineScope()
    val haptics = LocalHapticFeedback.current
    var busy by remember(ix.id) { mutableStateOf(false) }
    var error by remember(ix.id) { mutableStateOf<String?>(null) }
    fun answer(r: Resolution) {
        busy = true
        error = null
        scope.launch {
            error = onAnswer(r)
            haptics.performHapticFeedback(if (error == null) HapticFeedbackType.Confirm else HapticFeedbackType.Reject)
            busy = false
        }
    }
    val p = palette
    Panel(Modifier.fillMaxWidth(), border = StatePalette.needsYou.dot.copy(alpha = 0.28f)) {
        Column(Modifier.padding(Space.xl), verticalArrangement = Arrangement.spacedBy(Space.l)) {
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Space.l - Space.xxs)) {
                CardIconTile(ix, 28.dp)
                Text(cardTitle(ix, agent), style = MaterialTheme.typography.titleSmall)
            }
            ix.question?.let { qs -> QuestionsForm(qs.questions, busy) { answer(it) } }
            ix.plan?.let { pl -> PlanForm(pl.plan_markdown, busy) { answer(it) } }
            ix.permission?.let { pm ->
                Text(pm.tool_name, style = MaterialTheme.typography.labelMedium, color = p.textSecondary)
                Text(
                    pm.summary.ifBlank { pm.input }, style = Mono, maxLines = 10, overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.fillMaxWidth().clip(RoundedCornerShape(Radius.control)).background(p.well).padding(Space.m + Space.xxs),
                )
                if (pm.input.isNotBlank() && pm.input != pm.summary && pm.summary.isNotBlank()) {
                    Text(
                        pm.input, style = Mono, color = p.textSecondary,
                        modifier = Modifier.heightIn(max = 160.dp).verticalScroll(rememberScrollState()),
                    )
                }
                var reason by remember(ix.id) { mutableStateOf("") }
                FlowRow(horizontalArrangement = Arrangement.spacedBy(Space.m), verticalArrangement = Arrangement.spacedBy(Space.m)) {
                    Capsule("允许", { answer(Resolution(permission = PermissionDecision(allow = true, scope = PermissionScope.PERMISSION_SCOPE_ONCE))) }, emphasized = true, enabled = !busy)
                    if (PermissionScope.PERMISSION_SCOPE_SESSION in pm.scopes) {
                        Capsule("本会话都允许", { answer(Resolution(permission = PermissionDecision(allow = true, scope = PermissionScope.PERMISSION_SCOPE_SESSION))) }, enabled = !busy)
                    }
                    Capsule("拒绝", { answer(Resolution(permission = PermissionDecision(allow = false, message = reason))) }, enabled = !busy)
                }
                WellField(reason, { reason = it }, "拒绝的理由（可选）", enabled = !busy)
            }
            ix.dialog?.let { d ->
                if (d.header_.isNotBlank()) Text(d.header_, style = MaterialTheme.typography.labelMedium, color = p.textSecondary)
                if (d.question.isNotBlank()) Text(d.question, style = MaterialTheme.typography.bodyLarge)
                if (d.detail.isNotBlank()) {
                    Text(
                        d.detail, style = Mono, color = p.textSecondary,
                        modifier = Modifier.fillMaxWidth().heightIn(max = 200.dp).clip(RoundedCornerShape(Radius.control)).background(p.well)
                            .verticalScroll(rememberScrollState()).padding(Space.m + Space.xxs),
                    )
                }
                val typeIn = d.options.firstOrNull { it.kind == "type_something" }
                OptionBox(d.options.filter { it.kind != "type_something" }.map { OptionRow(it.label, "") }, picked = emptySet(), enabled = !busy) { i ->
                    val o = d.options.filter { it.kind != "type_something" }[i]
                    answer(Resolution(dialog = DialogChoice(option_key = o.key, rev = d.rev)))
                }
                if (typeIn != null) {
                    var typed by remember(ix.id) { mutableStateOf("") }
                    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Space.m)) {
                        WellField(typed, { typed = it }, typeIn.label, Modifier.weight(1f), secret = d.secret, enabled = !busy)
                        Capsule("发送", { answer(Resolution(dialog = DialogChoice(option_key = typeIn.key, text = typed, rev = d.rev))) },
                            emphasized = true, enabled = !busy && typed.isNotBlank())
                    }
                }
            }
            Row(verticalAlignment = Alignment.CenterVertically) {
                Text(
                    "交给电脑处理", style = MaterialTheme.typography.bodySmall, color = p.textTertiary,
                    modifier = Modifier.clip(RoundedCornerShape(Radius.badge)).clickable(enabled = !busy) { answer(Resolution(hand_back = HandBack())) }
                        .padding(vertical = Space.xs),
                )
            }
            AnimatedVisibility(error != null, enter = expandVertically(Motion.snappy()) + fadeIn(), exit = shrinkVertically(Motion.snappy()) + fadeOut()) {
                Text(error.orEmpty(), color = StatePalette.needsYou.text(), style = MaterialTheme.typography.bodySmall)
            }
        }
    }
}

/** One choice: what it says, and an optional line under it. */
private data class OptionRow(val label: String, val detail: String)

/**
 * Choices in one rounded box, each behind a numbered circle as in the
 * terminal; a picked one shows a check. "(Recommended)" becomes a small tag,
 * while the answer keeps the original words.
 */
@Composable
private fun OptionBox(options: List<OptionRow>, picked: Set<Int>, enabled: Boolean, footer: @Composable (() -> Unit)? = null, onPick: (Int) -> Unit) {
    val p = palette
    Column(Modifier.fillMaxWidth().clip(RoundedCornerShape(Radius.control)).background(p.well)) {
        options.forEachIndexed { i, o ->
            if (i > 0) Hairline(start = 46.dp)
            val on = i in picked
            val circle by animateColorAsState(if (on) p.ink else p.chip, Motion.snappy(), label = "pick")
            Row(
                Modifier.fillMaxWidth().clickable(enabled = enabled) { onPick(i) }.padding(horizontal = Space.l, vertical = Space.m + Space.xxs),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Box(Modifier.size(24.dp).clip(CircleShape).background(circle), contentAlignment = Alignment.Center) {
                    if (on) {
                        Icon(Icons.Rounded.Check, null, tint = p.onInk, modifier = Modifier.size(15.dp))
                    } else {
                        Text("${i + 1}", style = MaterialTheme.typography.labelSmall, color = p.textSecondary)
                    }
                }
                Spacer(Modifier.width(Space.l - Space.xxs))
                Column(Modifier.weight(1f)) {
                    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Space.s)) {
                        val rec = isRecommended(o.label)
                        Text(if (rec) displayLabel(o.label).removeSuffix("（推荐）") else o.label, style = MaterialTheme.typography.bodyMedium, modifier = Modifier.weight(1f, fill = false))
                        if (rec) Tag("推荐", color = p.onInk, fill = p.ink)
                    }
                    if (o.detail.isNotBlank()) Text(o.detail, style = MaterialTheme.typography.bodySmall, color = p.textSecondary)
                }
            }
        }
        footer?.let {
            if (options.isNotEmpty()) Hairline(start = 46.dp)
            it()
        }
    }
}

@Composable
private fun QuestionsForm(questions: List<Question>, busy: Boolean, onSubmit: (Resolution) -> Unit) {
    val p = palette
    val picked = remember(questions) { questions.map { mutableStateListOf<String>() } }
    val texts = remember(questions) { questions.map { mutableStateOf("") } }
    val writing = remember(questions) { questions.map { mutableStateOf(false) } }
    fun resolution() = Resolution(answers = Answers(answers = questions.mapIndexed { i, q ->
        Answer(question = q.question, selected = picked[i].toList(), text = texts[i].value)
    }))
    // One single-choice question: a tap answers it.
    val oneTap = questions.size == 1 && !questions[0].multi_select
    questions.forEachIndexed { i, q ->
        Column(verticalArrangement = Arrangement.spacedBy(Space.m)) {
            if (q.header_.isNotBlank()) Text(q.header_, style = MaterialTheme.typography.labelMedium, color = p.textSecondary)
            Text(q.question, style = MaterialTheme.typography.bodyLarge)
            val chosen = q.options.indices.filter { q.options[it].label in picked[i] }.toSet()
            OptionBox(
                q.options.map { OptionRow(it.label, it.description) }, chosen, enabled = !busy,
                footer = {
                    // "Something else": a row that turns into a field.
                    if (writing[i].value) {
                        WellField(texts[i].value, { texts[i].value = it }, "自己写答案", Modifier.padding(Space.s), enabled = !busy)
                    } else {
                        Text(
                            "其他回答…", style = MaterialTheme.typography.bodyMedium, color = p.textSecondary,
                            modifier = Modifier.fillMaxWidth().clickable(enabled = !busy) { writing[i].value = true }
                                .padding(start = 46.dp, top = Space.m + Space.xxs, bottom = Space.m + Space.xxs),
                        )
                    }
                },
            ) { k ->
                val label = q.options[k].label
                if (q.multi_select) {
                    if (label in picked[i]) picked[i].remove(label) else picked[i].add(label)
                } else {
                    picked[i].clear()
                    picked[i].add(label)
                    if (oneTap && texts[i].value.isBlank()) onSubmit(resolution())
                }
            }
        }
    }
    val ready = questions.indices.all { picked[it].isNotEmpty() || texts[it].value.isNotBlank() }
    if (!oneTap || texts[0].value.isNotBlank()) {
        Capsule("提交回答", { onSubmit(resolution()) }, emphasized = true, enabled = ready && !busy, busy = busy)
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun PlanForm(plan: String, busy: Boolean, onSubmit: (Resolution) -> Unit) {
    val p = palette
    Column(
        Modifier.fillMaxWidth().heightIn(max = 360.dp).clip(RoundedCornerShape(Radius.control)).background(p.well)
            .verticalScroll(rememberScrollState()).padding(Space.l),
    ) {
        Markdown(plan)
    }
    var feedback by remember(plan) { mutableStateOf("") }
    FlowRow(horizontalArrangement = Arrangement.spacedBy(Space.m), verticalArrangement = Arrangement.spacedBy(Space.m)) {
        Capsule("批准，自动接受编辑", { onSubmit(Resolution(plan = PlanDecision(approve = true, mode = PlanMode.PLAN_MODE_ACCEPT_EDITS))) }, emphasized = true, enabled = !busy)
        Capsule("批准，逐个确认", { onSubmit(Resolution(plan = PlanDecision(approve = true, mode = PlanMode.PLAN_MODE_DEFAULT))) }, enabled = !busy)
    }
    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Space.m)) {
        WellField(feedback, { feedback = it }, "打回的意见", Modifier.weight(1f), enabled = !busy)
        Capsule("打回", { onSubmit(Resolution(plan = PlanDecision(approve = false, feedback = feedback))) }, enabled = !busy && feedback.isNotBlank())
    }
}
