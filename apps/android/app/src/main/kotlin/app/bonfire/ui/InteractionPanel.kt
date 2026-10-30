package app.bonfire.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.Card
import androidx.compose.material3.CardDefaults
import androidx.compose.material3.FilterChip
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateListOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.text.input.VisualTransformation
import androidx.compose.ui.unit.dp
import app.bonfire.ui.theme.StateColors
import bonfire.v1.Answer
import bonfire.v1.Answers
import bonfire.v1.DialogChoice
import bonfire.v1.HandBack
import bonfire.v1.Interaction
import bonfire.v1.PermissionDecision
import bonfire.v1.PermissionScope
import bonfire.v1.PlanDecision
import bonfire.v1.PlanMode
import bonfire.v1.Resolution
import bonfire.v1.SessionState
import com.mikepenz.markdown.m3.Markdown
import kotlinx.coroutines.launch

/**
 * A card answered in full on the session page: several questions, multiple
 * choice and own answers, plan feedback, typed dialog answers
 * (docs/protocol.md §7).
 */
@OptIn(ExperimentalLayoutApi::class)
@Composable
fun InteractionPanel(ix: Interaction, onAnswer: suspend (Resolution) -> String?) {
    val scope = rememberCoroutineScope()
    var busy by remember(ix.id) { mutableStateOf(false) }
    var error by remember(ix.id) { mutableStateOf<String?>(null) }
    fun answer(r: Resolution) {
        busy = true
        error = null
        scope.launch {
            error = onAnswer(r)
            busy = false
        }
    }
    Card(
        colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surfaceContainerHigh),
        modifier = Modifier.fillMaxWidth(),
    ) {
        Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                StateDot(SessionState.SESSION_STATE_NEEDS_YOU)
                Text(cardKind(ix), style = MaterialTheme.typography.labelLarge, color = StateColors.NeedsYou)
            }
            ix.question?.let { qs -> QuestionsForm(qs.questions, busy) { answer(it) } }
            ix.plan?.let { p -> PlanForm(p.plan_markdown, busy) { answer(it) } }
            ix.permission?.let { p ->
                Text(p.tool_name, style = MaterialTheme.typography.titleSmall)
                Text(p.summary, fontFamily = FontFamily.Monospace, style = MaterialTheme.typography.bodyMedium)
                if (p.input.isNotBlank() && p.input != p.summary) {
                    Text(
                        p.input, fontFamily = FontFamily.Monospace, style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                        modifier = Modifier.heightIn(max = 160.dp).verticalScroll(rememberScrollState()),
                    )
                }
                var reason by remember(ix.id) { mutableStateOf("") }
                FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    Button(onClick = { answer(Resolution(permission = PermissionDecision(allow = true, scope = PermissionScope.PERMISSION_SCOPE_ONCE))) }, enabled = !busy) { Text("允许") }
                    if (PermissionScope.PERMISSION_SCOPE_SESSION in p.scopes) {
                        OutlinedButton(onClick = { answer(Resolution(permission = PermissionDecision(allow = true, scope = PermissionScope.PERMISSION_SCOPE_SESSION))) }, enabled = !busy) { Text("本会话都允许") }
                    }
                    OutlinedButton(onClick = { answer(Resolution(permission = PermissionDecision(allow = false, message = reason))) }, enabled = !busy) { Text("拒绝") }
                }
                OutlinedTextField(reason, { reason = it }, label = { Text("拒绝的理由（可选）") }, modifier = Modifier.fillMaxWidth())
            }
            ix.dialog?.let { d ->
                if (d.header_.isNotBlank()) Text(d.header_, style = MaterialTheme.typography.titleSmall)
                if (d.question.isNotBlank()) Text(d.question, style = MaterialTheme.typography.bodyLarge)
                if (d.detail.isNotBlank()) {
                    Text(d.detail, fontFamily = FontFamily.Monospace, style = MaterialTheme.typography.bodySmall,
                        modifier = Modifier.heightIn(max = 200.dp).verticalScroll(rememberScrollState()))
                }
                var typed by remember(ix.id) { mutableStateOf("") }
                Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    d.options.forEachIndexed { i, o ->
                        if (o.kind == "type_something") {
                            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                OutlinedTextField(
                                    typed, { typed = it }, label = { Text(o.label) }, modifier = Modifier.weight(1f),
                                    // A password prompt: never shown, never kept.
                                    visualTransformation = if (d.secret) PasswordVisualTransformation() else VisualTransformation.None,
                                )
                                Button(onClick = { answer(Resolution(dialog = DialogChoice(option_key = o.key, text = typed, rev = d.rev))) }, enabled = !busy && typed.isNotBlank()) { Text("发送") }
                            }
                        } else {
                            val r = Resolution(dialog = DialogChoice(option_key = o.key, rev = d.rev))
                            if (i == 0) {
                                Button(onClick = { answer(r) }, enabled = !busy, modifier = Modifier.fillMaxWidth()) { Text(o.label) }
                            } else {
                                OutlinedButton(onClick = { answer(r) }, enabled = !busy, modifier = Modifier.fillMaxWidth()) { Text(o.label) }
                            }
                        }
                    }
                }
            }
            TextButton(
                onClick = { answer(Resolution(hand_back = HandBack())) }, enabled = !busy,
                colors = ButtonDefaults.textButtonColors(contentColor = MaterialTheme.colorScheme.onSurfaceVariant),
            ) { Text("交给电脑处理") }
            error?.let { Text(it, color = MaterialTheme.colorScheme.error, style = MaterialTheme.typography.bodySmall) }
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun QuestionsForm(questions: List<bonfire.v1.Question>, busy: Boolean, onSubmit: (Resolution) -> Unit) {
    val picked = remember(questions) { questions.map { mutableStateListOf<String>() } }
    val texts = remember(questions) { questions.map { mutableStateOf("") } }
    questions.forEachIndexed { i, q ->
        Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
            if (q.header_.isNotBlank()) Text(q.header_, style = MaterialTheme.typography.labelMedium, color = MaterialTheme.colorScheme.onSurfaceVariant)
            Text(q.question, style = MaterialTheme.typography.bodyLarge)
            FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                for (o in q.options) {
                    val on = o.label in picked[i]
                    FilterChip(
                        selected = on,
                        onClick = {
                            if (q.multi_select) {
                                if (on) picked[i].remove(o.label) else picked[i].add(o.label)
                            } else {
                                picked[i].clear()
                                if (!on) picked[i].add(o.label)
                            }
                        },
                        label = { Text(o.label) },
                    )
                }
            }
            q.options.firstOrNull { it.label in picked[i] && it.description.isNotBlank() }?.let {
                Text(it.description, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
            }
            OutlinedTextField(texts[i].value, { texts[i].value = it }, label = { Text("自己写答案（可选）") }, modifier = Modifier.fillMaxWidth())
        }
    }
    val ready = questions.indices.all { picked[it].isNotEmpty() || texts[it].value.isNotBlank() }
    Button(
        onClick = {
            onSubmit(Resolution(answers = Answers(answers = questions.mapIndexed { i, q ->
                Answer(question = q.question, selected = picked[i].toList(), text = texts[i].value)
            })))
        },
        enabled = ready && !busy,
    ) { Text("回答") }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun PlanForm(plan: String, busy: Boolean, onSubmit: (Resolution) -> Unit) {
    Column(Modifier.heightIn(max = 360.dp).verticalScroll(rememberScrollState())) {
        Markdown(plan)
    }
    var feedback by remember(plan) { mutableStateOf("") }
    FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        Button(onClick = { onSubmit(Resolution(plan = PlanDecision(approve = true, mode = PlanMode.PLAN_MODE_ACCEPT_EDITS))) }, enabled = !busy) { Text("批准，自动接受编辑") }
        OutlinedButton(onClick = { onSubmit(Resolution(plan = PlanDecision(approve = true, mode = PlanMode.PLAN_MODE_DEFAULT))) }, enabled = !busy) { Text("批准，逐个确认") }
    }
    OutlinedTextField(feedback, { feedback = it }, label = { Text("打回的意见") }, modifier = Modifier.fillMaxWidth())
    OutlinedButton(onClick = { onSubmit(Resolution(plan = PlanDecision(approve = false, feedback = feedback))) }, enabled = !busy && feedback.isNotBlank()) { Text("打回") }
}
