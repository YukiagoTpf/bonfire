package app.bonfire.ui

import androidx.compose.ui.semantics.Role
import androidx.compose.foundation.selection.toggleable
import androidx.compose.foundation.selection.selectable
import androidx.compose.material.icons.rounded.Preview
import androidx.compose.animation.AnimatedContent
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.animateColorAsState
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.expandVertically
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.shrinkVertically
import androidx.compose.animation.slideInHorizontally
import androidx.compose.animation.togetherWith
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.detectHorizontalDragGestures
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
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
import androidx.compose.material.icons.automirrored.rounded.ArrowBack
import androidx.compose.material.icons.automirrored.rounded.KeyboardArrowRight
import androidx.compose.material.icons.rounded.Check
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateListOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.input.pointer.pointerInput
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
import bonfire.v1.InteractionVia
import bonfire.v1.PermissionDecision
import bonfire.v1.PermissionScope
import bonfire.v1.PlanDecision
import bonfire.v1.PlanMode
import bonfire.v1.Question
import bonfire.v1.Resolution
import kotlinx.coroutines.delay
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
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Space.l)) {
                CardIconTile(ix, 28.dp)
                Text(cardTitle(ix, agent), style = MaterialTheme.typography.titleSmall)
            }
            ix.question?.let { qs -> QuestionsForm(qs.questions, busy) { answer(it) } }
            ix.plan?.let { pl -> PlanForm(pl.plan_markdown, busy) { answer(it) } }
            ix.permission?.let { pm ->
                Text(pm.tool_name, style = MaterialTheme.typography.labelMedium, color = p.textSecondary)
                Text(
                    pm.summary.ifBlank { pm.input }, style = Mono, maxLines = 10, overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.fillMaxWidth().clip(RoundedCornerShape(Radius.control)).background(p.well).padding(Space.m),
                )
                if (pm.reason.isNotBlank()) {
                    Text(pm.reason, style = MaterialTheme.typography.bodySmall, color = p.textSecondary)
                }
                if (pm.input.isNotBlank() && pm.input != pm.summary && pm.summary.isNotBlank()) {
                    Text(
                        pm.input, style = Mono, color = p.textSecondary,
                        modifier = Modifier.heightIn(max = 160.dp).verticalScroll(rememberScrollState()),
                    )
                }
                // Each way to allow on its own row, with what it lets through. 「允许」
                // is only shown when the agent offers once (docs/protocol.md §7.2); what
                // cannot be undone is allowed once at most and takes a yes first
                // (docs/ui-guidelines.md 6.1, 6.4).
                val destructive = isDestructive(pm)
                val once = offersOnce(pm, ix.via)
                val choices = permissionChoices(ix)
                var confirming by remember(ix.id) { mutableStateOf<PermissionChoice?>(null) }
                if (destructive) {
                    NoticeLine(
                        destructiveLine(pm) + if (once) "。允许前会再问一次" else "。这里只能拒绝",
                        NoticeKind.WARNING,
                        filled = false,
                    )
                }
                if (choices.isNotEmpty()) {
                    OptionBox(choices.map { OptionRow(it.label, it.detail) }, picked = emptySet(), enabled = !busy, pick = Pick.ACTION) { i ->
                        val choice = choices[i]
                        if (destructive) {
                            confirming = choice
                        } else {
                            answer(Resolution(permission = PermissionDecision(allow = true, scope = choice.scope, option_id = choice.optionId)))
                        }
                    }
                }
                confirming?.let { choice ->
                    AlertDialog(
                        onDismissRequest = { confirming = null },
                        title = { Text("允许这一步？") },
                        text = {
                            Text(destructiveConfirm(pm))
                        },
                        confirmButton = {
                            DangerButton(if (choice.scope == PermissionScope.PERMISSION_SCOPE_ONCE) "允许这一次" else choice.label, {
                                confirming = null
                                answer(Resolution(permission = PermissionDecision(allow = true, scope = choice.scope, option_id = choice.optionId)))
                            })
                        },
                        dismissButton = { TextButton(onClick = { confirming = null }) { Text("取消") } },
                    )
                }
                // One field for the reason; the button says whether it goes along.
                var reason by remember(ix.id) { mutableStateOf("") }
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Space.m)) {
                    WellField(reason, { reason = it }, "拒绝的理由（可选）", Modifier.weight(1f))
                    Capsule(
                        if (reason.isBlank()) "拒绝这个操作" else "拒绝并说明理由",
                        { answer(Resolution(permission = PermissionDecision(allow = false, message = reason.trim()))) },
                        enabled = !busy,
                    )
                }
            }
            ix.dialog?.let { d ->
                if (d.header_.isNotBlank()) Text(d.header_, style = MaterialTheme.typography.labelMedium, color = p.textSecondary)
                if (d.question.isNotBlank()) Text(d.question, style = MaterialTheme.typography.bodyLarge)
                if (d.detail.isNotBlank()) {
                    Text(
                        d.detail, style = Mono, color = p.textSecondary,
                        modifier = Modifier.fillMaxWidth().heightIn(max = 200.dp).clip(RoundedCornerShape(Radius.control)).background(p.well)
                            .verticalScroll(rememberScrollState()).padding(Space.m),
                    )
                }
                val typeIn = d.options.firstOrNull { it.kind == "type_something" }
                OptionBox(d.options.filter { it.kind != "type_something" }.map { OptionRow(it.label, it.detail) }, picked = emptySet(), enabled = !busy, pick = Pick.ACTION) { i ->
                    val o = d.options.filter { it.kind != "type_something" }[i]
                    answer(Resolution(dialog = DialogChoice(option_key = o.key, rev = d.rev)))
                }
                if (typeIn != null) {
                    var typed by remember(ix.id) { mutableStateOf("") }
                    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Space.m)) {
                        WellField(typed, { typed = it }, typeIn.label, Modifier.weight(1f), secret = d.secret)
                        SendKey("发送回答", enabled = typed.isNotBlank(), busy = busy, quiet = true, onClick = {
                            answer(Resolution(dialog = DialogChoice(option_key = typeIn.key, text = typed, rev = d.rev)))
                        })
                    }
                }
            }
            // A way out, quieter than the answers: a text button in secondary grey (docs/ui-guidelines.md 4.4).
            if (ix.via != InteractionVia.INTERACTION_VIA_RUNTIME) {
                TextButton(
                    { answer(Resolution(hand_back = HandBack())) }, enabled = !busy, contentPadding = PaddingValues(horizontal = Space.xs),
                    colors = ButtonDefaults.textButtonColors(contentColor = p.textSecondary),
                ) { Text("交给电脑处理", style = MaterialTheme.typography.bodySmall) }
            }
            // On the card it was for, which stays as it was to answer again (docs/ui-guidelines.md 5.7).
            AnimatedVisibility(error != null, enter = expandVertically(Motion.snappy()) + fadeIn(), exit = shrinkVertically(Motion.snappy()) + fadeOut()) {
                NoticeLine(error.orEmpty(), NoticeKind.ERROR, filled = false)
            }
        }
    }
}

/** Where an option's words start: its padding, the numbered circle and the gap after it. */
private val OptionText = Space.l + 24.dp + Space.l

/** What tapping an option does: answers at once, or picks one or several before an answer goes. */
private enum class Pick { ACTION, ONE, SEVERAL }

/** One choice: what it says, an optional line under it, and what choosing it looks like. */
private data class OptionRow(val label: String, val detail: String, val preview: String = "")

/**
 * Choices in one rounded box, each behind a numbered circle as in the
 * terminal; a picked one shows a check. "(Recommended)" becomes a small tag,
 * while the answer keeps the original words. An option with a preview shows
 * it under its row when it is the one previewing.
 */
@Composable
private fun OptionBox(
    options: List<OptionRow>, picked: Set<Int>, enabled: Boolean, pick: Pick,
    // Rows a thumb hits easily: for questions taken one at a time.
    tall: Boolean = false,
    // The option whose preview shows.
    previewing: Int? = null,
    footer: @Composable (() -> Unit)? = null, onPick: (Int) -> Unit,
) {
    val p = palette
    Column(Modifier.fillMaxWidth().clip(RoundedCornerShape(Radius.control)).background(p.well)) {
        options.forEachIndexed { i, o ->
            if (i > 0) Hairline(start = OptionText)
            val on = i in picked
            val circle by animateColorAsState(if (on) p.ink else p.chip, Motion.snappy(), label = "pick")
            Row(
                // A screen reader hears a picked one as picked: a radio button or a check box (10.2).
                Modifier.fillMaxWidth().heightIn(min = if (tall) 56.dp else 48.dp)
                    .then(
                        when (pick) {
                            Pick.ACTION -> Modifier.clickable(enabled = enabled, role = Role.Button) { onPick(i) }
                            Pick.ONE -> Modifier.selectable(on, enabled = enabled, role = Role.RadioButton) { onPick(i) }
                            Pick.SEVERAL -> Modifier.toggleable(on, enabled = enabled, role = Role.Checkbox) { onPick(i) }
                        },
                    )
                    .padding(horizontal = Space.l, vertical = if (tall) Space.l else Space.m),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Box(Modifier.size(24.dp).clip(CircleShape).background(circle), contentAlignment = Alignment.Center) {
                    if (on) {
                        Icon(Icons.Rounded.Check, null, tint = p.onInk, modifier = Modifier.size(15.dp))
                    } else {
                        Text("${i + 1}", style = MaterialTheme.typography.labelSmall, color = p.textSecondary)
                    }
                }
                Spacer(Modifier.width(Space.l))
                Column(Modifier.weight(1f)) {
                    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Space.s)) {
                        val rec = isRecommended(o.label)
                        Text(if (rec) displayLabel(o.label).removeSuffix("（推荐）") else o.label, style = MaterialTheme.typography.bodyMedium, modifier = Modifier.weight(1f, fill = false))
                        if (rec) Tag("推荐", color = p.onInk, fill = p.ink)
                    }
                    if (o.detail.isNotBlank()) Text(o.detail, style = MaterialTheme.typography.bodySmall, color = p.textSecondary)
                }
                if (o.preview.isNotEmpty() && previewing != i) {
                    Icon(Icons.Rounded.Preview, "有预览", tint = p.textTertiary, modifier = Modifier.padding(start = Space.s).size(16.dp))
                }
            }
            AnimatedVisibility(previewing == i && o.preview.isNotEmpty(), enter = expandVertically(Motion.snappy()) + fadeIn(), exit = shrinkVertically(Motion.snappy()) + fadeOut()) {
                PreviewBox(o.preview, Modifier.padding(start = OptionText, end = Space.l, bottom = Space.l))
            }
        }
        footer?.let {
            if (options.isNotEmpty()) Hairline(start = OptionText)
            it()
        }
    }
}

/**
 * What choosing an option looks like, as the agent drew it: monospace, each
 * line kept whole, scrolled sideways when wider than the card.
 */
@Composable
private fun PreviewBox(text: String, modifier: Modifier = Modifier) {
    val p = palette
    Box(modifier.fillMaxWidth().clip(RoundedCornerShape(Radius.control)).background(p.card).horizontalScroll(rememberScrollState())) {
        Text(text, style = Mono, softWrap = false, color = p.text, modifier = Modifier.padding(Space.m))
    }
}

/** Options with previews take no answer of one's own words: words go with the chosen option as a note (docs/protocol.md §7.4). */
private fun notesOnly(q: Question) = !q.multi_select && hasPreviews(q)

private fun hasPreviews(q: Question) = q.options.any { it.preview.isNotEmpty() }

/**
 * Questions one at a time (docs/ui-polish.md U4): a pick on a single choice
 * moves on, "继续" or a swipe otherwise; after the last, a summary to check
 * and submit. One single-choice question is answered by a tap. Options with
 * previews show the picked one's under it, and a pick waits for "继续": the
 * previews are there to compare (F17).
 */
@Composable
private fun QuestionsForm(questions: List<Question>, busy: Boolean, onSubmit: (Resolution) -> Unit) {
    val p = palette
    val scope = rememberCoroutineScope()
    val picked = remember(questions) { questions.map { mutableStateListOf<String>() } }
    val texts = remember(questions) { questions.map { mutableStateOf("") } }
    val writing = remember(questions) { questions.map { mutableStateOf(false) } }
    // Per question, the option (index into its options) whose preview shows; as
    // in the terminal, the first one's at once.
    val peek = remember(questions) { questions.map { q -> mutableStateOf(q.options.indexOfFirst { it.preview.isNotEmpty() }.takeIf { it >= 0 }) } }
    // The question showing; questions.size is the summary.
    var page by remember(questions) { mutableIntStateOf(0) }
    fun resolution() = Resolution(answers = Answers(answers = questions.mapIndexed { i, q ->
        Answer(question = q.question, selected = picked[i].toList(), text = texts[i].value)
    }))
    fun answered(i: Int) = picked[i].isNotEmpty() || (texts[i].value.isNotBlank() && !notesOnly(questions[i]))
    // One single-choice question: a tap answers it.
    val oneTap = questions.size == 1 && !questions[0].multi_select && !hasPreviews(questions[0])
    val paged = questions.size > 1

    if (paged) {
        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Space.s)) {
            if (page > 0) {
                IconButton({ page-- }, enabled = !busy) {
                    Icon(Icons.AutoMirrored.Rounded.ArrowBack, "上一题", modifier = Modifier.size(18.dp))
                }
            }
            // "1/3 · 骨架": where in the questions, and what this one is about.
            Text(
                if (page < questions.size) {
                    "${page + 1}/${questions.size}" + questions[page].header_.takeIf { it.isNotBlank() }?.let { " · $it" }.orEmpty()
                } else {
                    "看一下再提交"
                },
                style = MaterialTheme.typography.labelLarge, color = p.textSecondary, maxLines = 1, overflow = TextOverflow.Ellipsis,
                modifier = Modifier.weight(1f),
            )
        }
        val progress by animateFloatAsState((page + 1f) / (questions.size + 1), Motion.smooth(), label = "progress")
        LinearProgressIndicator({ progress }, Modifier.fillMaxWidth(), color = p.ink, trackColor = p.chip)
    }
    AnimatedContent(
        targetState = page,
        transitionSpec = {
            val forward = targetState > initialState
            (slideInHorizontally(Motion.smooth()) { if (forward) it / 3 else -it / 3 } + fadeIn(Motion.smooth()))
                .togetherWith(fadeOut(Motion.snappy()))
        },
        modifier = Modifier.fillMaxWidth().pointerInput(paged) {
            if (!paged) return@pointerInput
            var dx = 0f
            detectHorizontalDragGestures(onDragStart = { dx = 0f }, onDragEnd = {
                if (dx < -120 && page < questions.size && answered(page)) page++
                if (dx > 120 && page > 0) page--
            }) { _, amount -> dx += amount }
        },
        label = "question",
    ) { i ->
        if (i >= questions.size) {
            Summary(questions, { k -> picked[k].map(::displayLabel) + listOf(texts[k].value.trim()).filter { it.isNotEmpty() } }, enabled = !busy) { page = it }
            return@AnimatedContent
        }
        val q = questions[i]
        Column(verticalArrangement = Arrangement.spacedBy(Space.m)) {
            // Several questions carry the header in the progress line.
            if (q.header_.isNotBlank() && !paged) Text(q.header_, style = MaterialTheme.typography.labelMedium, color = p.textSecondary)
            Text(q.question, style = MaterialTheme.typography.bodyLarge)
            // The recommended one first; the answer keeps the words, not the place.
            val order = q.options.indices.sortedBy { if (isRecommended(q.options[it].label)) 0 else 1 }
            val chosen = order.indices.filter { q.options[order[it]].label in picked[i] }.toSet()
            val previews = hasPreviews(q)
            OptionBox(
                order.map { OptionRow(q.options[it].label, q.options[it].description, q.options[it].preview) }, chosen, enabled = !busy,
                pick = if (q.multi_select) Pick.SEVERAL else Pick.ONE, tall = paged,
                previewing = peek[i].value?.let { order.indexOf(it) }?.takeIf { it >= 0 },
                footer = {
                    // "Something else": a row that turns into a field. With
                    // previews the words are a note on the chosen option.
                    if (writing[i].value) {
                        WellField(texts[i].value, { texts[i].value = it }, if (notesOnly(q)) "备注，跟着选的那项一起发" else "自己写答案", Modifier.padding(Space.s))
                    } else {
                        Text(
                            if (notesOnly(q)) "加一句备注…" else "其他回答…", style = MaterialTheme.typography.bodyMedium, color = p.textSecondary,
                            modifier = Modifier.fillMaxWidth().clickable(enabled = !busy) { writing[i].value = true }
                                .padding(start = OptionText, top = Space.l, bottom = Space.l),
                        )
                    }
                },
            ) { k ->
                val label = q.options[order[k]].label
                if (q.options[order[k]].preview.isNotEmpty()) peek[i].value = order[k]
                if (q.multi_select) {
                    if (label in picked[i]) picked[i].remove(label) else picked[i].add(label)
                } else {
                    picked[i].clear()
                    picked[i].add(label)
                    // With previews a pick shows its preview and waits; so does one with words.
                    if (!previews && texts[i].value.isBlank()) {
                        if (oneTap) {
                            onSubmit(resolution())
                        } else if (paged) {
                            // Let the check show, then move on.
                            scope.launch {
                                delay(250)
                                if (page == i) page = i + 1
                            }
                        }
                    }
                }
            }
        }
    }
    when {
        !paged -> if (!oneTap || texts[0].value.isNotBlank()) {
            Capsule("提交回答", { onSubmit(resolution()) }, enabled = answered(0) && !busy, busy = busy)
        }
        page < questions.size ->
            Capsule(if (page == questions.size - 1) "看一下再提交" else "继续", { page++ }, enabled = answered(page) && !busy)
        else ->
            Capsule("提交回答", { onSubmit(resolution()) }, enabled = questions.indices.all(::answered) && !busy, busy = busy)
    }
}

/** Each question with its answer; a tap goes back to change it. */
@Composable
private fun Summary(questions: List<Question>, answer: (Int) -> List<String>, enabled: Boolean, onEdit: (Int) -> Unit) {
    val p = palette
    Column(Modifier.fillMaxWidth().clip(RoundedCornerShape(Radius.control)).background(p.well)) {
        questions.forEachIndexed { i, q ->
            if (i > 0) Hairline(start = Space.l)
            Row(
                Modifier.fillMaxWidth().clickable(enabled = enabled) { onEdit(i) }.padding(horizontal = Space.l, vertical = Space.l),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(Space.xxs)) {
                    Text(q.header_.ifBlank { q.question }, style = MaterialTheme.typography.bodySmall, color = p.textSecondary, maxLines = 2, overflow = TextOverflow.Ellipsis)
                    Text(answer(i).joinToString("、"), style = MaterialTheme.typography.bodyMedium)
                }
                Icon(Icons.AutoMirrored.Rounded.KeyboardArrowRight, null, tint = p.textTertiary, modifier = Modifier.size(20.dp))
            }
        }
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
        MarkdownText(plan, small = true)
    }
    var feedback by remember(plan) { mutableStateOf("") }
    FlowRow(horizontalArrangement = Arrangement.spacedBy(Space.m), verticalArrangement = Arrangement.spacedBy(Space.m)) {
        Capsule("批准，自动接受编辑", { onSubmit(Resolution(plan = PlanDecision(approve = true, mode = PlanMode.PLAN_MODE_ACCEPT_EDITS))) }, enabled = !busy)
        Capsule("批准，逐个确认", { onSubmit(Resolution(plan = PlanDecision(approve = true, mode = PlanMode.PLAN_MODE_DEFAULT))) }, enabled = !busy)
    }
    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Space.m)) {
        WellField(feedback, { feedback = it }, "打回的意见", Modifier.weight(1f))
        Capsule("打回计划", { onSubmit(Resolution(plan = PlanDecision(approve = false, feedback = feedback))) }, enabled = !busy && feedback.isNotBlank())
    }
}
