package app.bonfire.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.Card
import androidx.compose.material3.CardDefaults
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.style.TextOverflow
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
import kotlinx.coroutines.launch

/** A quick answer a card offers in place. */
data class QuickAnswer(val label: String, val resolution: Resolution, val primary: Boolean = false)

/**
 * The answers that fit on a card. Anything that needs typing (free text,
 * multiple choice, plan feedback) happens on the session page.
 */
fun quickAnswers(ix: Interaction): List<QuickAnswer> {
    ix.permission?.let { p ->
        val out = mutableListOf(
            QuickAnswer("允许", Resolution(permission = PermissionDecision(allow = true, scope = PermissionScope.PERMISSION_SCOPE_ONCE)), primary = true),
        )
        if (PermissionScope.PERMISSION_SCOPE_SESSION in p.scopes) {
            out += QuickAnswer("本会话都允许", Resolution(permission = PermissionDecision(allow = true, scope = PermissionScope.PERMISSION_SCOPE_SESSION)))
        }
        out += QuickAnswer("拒绝", Resolution(permission = PermissionDecision(allow = false)))
        return out
    }
    ix.plan?.let {
        return listOf(
            QuickAnswer("批准，自动接受编辑", Resolution(plan = PlanDecision(approve = true, mode = PlanMode.PLAN_MODE_ACCEPT_EDITS)), primary = true),
            QuickAnswer("批准，逐个确认", Resolution(plan = PlanDecision(approve = true, mode = PlanMode.PLAN_MODE_DEFAULT))),
        )
    }
    ix.question?.let { q ->
        val only = q.questions.singleOrNull() ?: return emptyList()
        if (only.multi_select) return emptyList()
        return only.options.map { o ->
            QuickAnswer(o.label, Resolution(answers = Answers(answers = listOf(Answer(question = only.question, selected = listOf(o.label))))))
        }
    }
    ix.dialog?.let { d ->
        return d.options.filter { it.kind != "type_something" }.mapIndexed { i, o ->
            QuickAnswer(o.label, Resolution(dialog = DialogChoice(option_key = o.key, rev = d.rev)), primary = i == 0)
        }
    }
    return emptyList()
}

/** The text a card shows: the question, plan, command or dialog. */
fun cardText(ix: Interaction): String = when {
    ix.question != null -> ix.question!!.questions.joinToString("\n") { it.question }
    ix.plan != null -> ix.plan!!.plan_markdown
    ix.permission != null -> ix.permission!!.let { "${it.tool_name}: ${it.summary}" }
    ix.dialog != null -> ix.dialog!!.let { listOf(it.header_, it.question).filter(String::isNotBlank).joinToString("\n") }
    else -> ix.title
}

/** A "needs you" card with its quick answers (docs/architecture.md §5.6). */
@OptIn(ExperimentalLayoutApi::class)
@Composable
fun NeedsYouCard(
    ix: Interaction,
    sessionTitle: String,
    place: String,
    onAnswer: suspend (Resolution) -> String?,
    onOpen: () -> Unit,
) {
    var busy by remember(ix.id) { mutableStateOf(false) }
    var error by remember(ix.id) { mutableStateOf<String?>(null) }
    val scope = androidx.compose.runtime.rememberCoroutineScope()
    fun answer(r: Resolution) {
        busy = true
        error = null
        scope.launch {
            error = onAnswer(r)
            busy = false
        }
    }
    Card(
        onClick = onOpen,
        colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surfaceContainerHigh),
        modifier = Modifier.fillMaxWidth(),
    ) {
        Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                StateDot(bonfire.v1.SessionState.SESSION_STATE_NEEDS_YOU)
                Text(cardKind(ix), style = MaterialTheme.typography.labelLarge, color = StateColors.NeedsYou)
                Text(
                    "$sessionTitle · $place", style = MaterialTheme.typography.labelMedium,
                    color = MaterialTheme.colorScheme.onSurfaceVariant, maxLines = 1, overflow = TextOverflow.Ellipsis,
                )
            }
            Text(
                cardText(ix), style = MaterialTheme.typography.bodyLarge, maxLines = 8, overflow = TextOverflow.Ellipsis,
                fontFamily = if (ix.permission != null) FontFamily.Monospace else FontFamily.Default,
            )
            FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                for (q in quickAnswers(ix)) {
                    if (q.primary) {
                        Button(onClick = { answer(q.resolution) }, enabled = !busy) { Text(q.label) }
                    } else {
                        OutlinedButton(onClick = { answer(q.resolution) }, enabled = !busy) { Text(q.label) }
                    }
                }
                TextButton(
                    onClick = { answer(Resolution(hand_back = HandBack())) }, enabled = !busy,
                    colors = ButtonDefaults.textButtonColors(contentColor = MaterialTheme.colorScheme.onSurfaceVariant),
                ) { Text("交给电脑") }
            }
            error?.let { Text(it, color = MaterialTheme.colorScheme.error, style = MaterialTheme.typography.bodySmall) }
        }
    }
}
