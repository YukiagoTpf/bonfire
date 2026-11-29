package app.bonfire.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.rounded.Assignment
import androidx.compose.material.icons.automirrored.rounded.KeyboardArrowRight
import androidx.compose.material.icons.rounded.QuestionMark
import androidx.compose.material.icons.rounded.Shield
import androidx.compose.material.icons.rounded.Terminal
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.platform.LocalHapticFeedback
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import app.bonfire.ui.theme.Mono
import app.bonfire.ui.theme.Radius
import app.bonfire.ui.theme.Space
import app.bonfire.ui.theme.StatePalette
import app.bonfire.ui.theme.palette
import app.bonfire.ui.theme.text
import app.bonfire.ui.theme.tint
import bonfire.v1.Answer
import bonfire.v1.Answers
import bonfire.v1.DialogChoice
import bonfire.v1.Interaction
import bonfire.v1.InteractionVia
import bonfire.v1.PermissionDecision
import bonfire.v1.PermissionGrant
import bonfire.v1.PermissionRequest
import bonfire.v1.PermissionScope
import bonfire.v1.PlanDecision
import bonfire.v1.PlanMode
import bonfire.v1.Question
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
        val deny = QuickAnswer("拒绝", Resolution(permission = PermissionDecision(allow = false)))
        // What cannot be undone is never allowed in one tap (docs/ui-guidelines.md 6.4).
        if (isDestructive(p)) return listOf(deny)
        // Away from the session page only this once; wider grants are chosen on
        // the session page's full card (docs/ui-guidelines.md 6.4).
        if (!allowsOnceAway(ix)) return emptyList()
        return listOf(
            QuickAnswer("允许", Resolution(permission = PermissionDecision(allow = true, scope = PermissionScope.PERMISSION_SCOPE_ONCE)), primary = true),
            deny,
        )
    }
    ix.plan?.let {
        return listOf(
            QuickAnswer("批准，自动接受编辑", Resolution(plan = PlanDecision(approve = true, mode = PlanMode.PLAN_MODE_ACCEPT_EDITS)), primary = true),
            QuickAnswer("批准，逐个确认", Resolution(plan = PlanDecision(approve = true, mode = PlanMode.PLAN_MODE_DEFAULT))),
        )
    }
    ix.question?.let { q ->
        val only = q.questions.singleOrNull() ?: return emptyList()
        // Options with previews are picked on the session page, where the previews show.
        if (only.multi_select || only.options.any { it.preview.isNotEmpty() }) return emptyList()
        // The recommended one first, as on the session page.
        return only.options.sortedBy { if (isRecommended(it.label)) 0 else 1 }.map { o ->
            // The words go back as they were; only the display changes.
            QuickAnswer(
                displayLabel(o.label), Resolution(answers = Answers(answers = listOf(Answer(question = only.question, selected = listOf(o.label))))),
                primary = isRecommended(o.label),
            )
        }
    }
    ix.dialog?.let { d ->
        return d.options.filter { it.kind != "type_something" }.mapIndexed { i, o ->
            QuickAnswer(o.label, Resolution(dialog = DialogChoice(option_key = o.key, rev = d.rev)), primary = i == 0)
        }
    }
    return emptyList()
}

/**
 * Whether a permission can be allowed just this once. A headless agent's card
 * says so in its options (allow_once); the daemon refuses once on one offering
 * only wider grants (docs/protocol.md §7.2), and a runtime card with no
 * options offers nothing to allow. A card from the screen or a hook says it
 * in its scopes; none said: once.
 */
fun offersOnce(p: PermissionRequest, via: InteractionVia = InteractionVia.INTERACTION_VIA_UNSPECIFIED): Boolean {
    if (p.options.isNotEmpty()) return p.options.any { it.kind == "allow_once" }
    if (via == InteractionVia.INTERACTION_VIA_RUNTIME) return false
    return p.scopes.isEmpty() || PermissionScope.PERMISSION_SCOPE_ONCE in p.scopes
}

/**
 * Whether one tap away from the session page (a brief, a home card) may allow
 * this card: a permission that can be undone and that its agent lets through
 * just this once (docs/ui-guidelines.md 6.4).
 */
fun allowsOnceAway(ix: Interaction): Boolean {
    val p = ix.permission ?: return false
    return !isDestructive(p) && offersOnce(p, ix.via)
}

/**
 * The ways a permission card allows beyond once, each with what it lets
 * through. Uses explicit grants first, then runtime options (allow_session,
 * allow_always), else falls back to scopes (Claude's "this session" comes
 * without a note).
 */
fun permissionGrants(p: PermissionRequest): List<PermissionGrant> {
    if (p.grants.isNotEmpty()) return p.grants
    if (p.options.isNotEmpty()) {
        return p.options.mapNotNull { o ->
            val scope = when (o.kind) {
                "allow_session" -> PermissionScope.PERMISSION_SCOPE_SESSION
                "allow_always" -> PermissionScope.PERMISSION_SCOPE_ALWAYS
                else -> null
            } ?: return@mapNotNull null
            PermissionGrant(scope = scope, note = o.scope_note, agent_label = o.label, option_id = o.id)
        }
    }
    return buildList {
        if (PermissionScope.PERMISSION_SCOPE_SESSION in p.scopes) add(PermissionGrant(scope = PermissionScope.PERMISSION_SCOPE_SESSION))
        if (PermissionScope.PERMISSION_SCOPE_ALWAYS in p.scopes) add(PermissionGrant(scope = PermissionScope.PERMISSION_SCOPE_ALWAYS))
    }
}

/** One allow choice on the session page's permission card. */
data class PermissionChoice(
    val label: String,
    val detail: String,
    val scope: PermissionScope,
    val optionId: String = "",
)

/**
 * The allow rows on the session page's permission card: 「允许这一次」 (this once)
 * only when offered, then the agent's wider grants with their notes. What
 * cannot be undone allows once at most (docs/ui-guidelines.md 6.4).
 */
fun permissionChoices(ix: Interaction): List<PermissionChoice> {
    val p = ix.permission ?: return emptyList()
    val destructive = isDestructive(p)
    val once = offersOnce(p, ix.via)
    val grants = if (destructive) emptyList() else permissionGrants(p)
    return buildList {
        if (once) add(PermissionChoice(grantLabel(PermissionScope.PERMISSION_SCOPE_ONCE), "", PermissionScope.PERMISSION_SCOPE_ONCE))
        for (g in grants) {
            add(
                PermissionChoice(
                    label = grantLabel(g.scope),
                    detail = g.note.ifBlank { g.agent_label },
                    scope = g.scope,
                    optionId = g.option_id,
                ),
            )
        }
    }
}

/**
 * A permission whose action cannot be undone: the daemon says so for the
 * request (PermissionRequest.destructive), or the agent for an option.
 */
fun isDestructive(p: PermissionRequest): Boolean = p.destructive || p.options.any { it.destructive }

/**
 * The confirm before allowing it: the daemon's reason names the command
 * that counts, which may not be the summary's first line.
 */
fun destructiveConfirm(p: PermissionRequest): String =
    p.destructive_reason.trim().let { if (it.isEmpty()) "「${p.summary.ifBlank { p.tool_name }}」做了就改不回来。" else "$it，做了就改不回来。" }

/** What a destructive permission's card says, with why when the daemon says. */
fun destructiveLine(p: PermissionRequest): String =
    p.destructive_reason.trim().let { if (it.isEmpty()) "这一步改不回来" else "这一步改不回来：$it" }

/** A way to allow on the session card, in our words (docs/ui-guidelines.md 6.4); its note says what it lets through. */
fun grantLabel(scope: PermissionScope) = when (scope) {
    PermissionScope.PERMISSION_SCOPE_ONCE -> "允许这一次"
    PermissionScope.PERMISSION_SCOPE_ALWAYS -> "以后都允许"
    else -> "这个会话里都允许"
}

private const val RECOMMENDED = "(Recommended)"

fun isRecommended(label: String) = RECOMMENDED in label

/** An option as shown: Claude's "(Recommended)" in our words. */
fun displayLabel(label: String) = if (isRecommended(label)) label.replace(RECOMMENDED, "").trim() + "（推荐）" else label

/** The text a card shows: the question, plan, command or dialog. */
fun cardText(ix: Interaction): String = when {
    ix.question != null -> questionsText(ix.question!!.questions)
    ix.plan != null -> ix.plan!!.plan_markdown
    ix.permission != null -> ix.permission!!.let { "${it.tool_name}: ${it.summary}" }
    ix.dialog != null -> ix.dialog!!.let { listOf(it.header_, it.question).filter(String::isNotBlank).joinToString("\n") }
    else -> ix.title
}

/** Several questions: how many and what about, then the first ("3 个问题：骨架 · 项目 · hub"). */
private fun questionsText(qs: List<Question>): String {
    if (qs.size < 2) return qs.firstOrNull()?.question.orEmpty()
    val about = qs.joinToString(" · ") { it.header_.ifBlank { it.question } }
    return "${qs.size} 个问题：$about\n${qs[0].question}"
}

/** The card's headline: who asks, and for what. */
fun cardTitle(ix: Interaction, agent: String): String {
    val who = agentLabel(agent).ifBlank { "agent" }
    return when {
        ix.question != null -> "$who 在问你"
        ix.plan != null -> "计划等你批准"
        ix.permission != null -> if (isDestructive(ix.permission!!)) "$who 请求授权，改不回来" else "$who 请求授权"
        ix.dialog != null -> "$who 等你选择"
        else -> "等你"
    }
}

/** One icon per kind of card. */
fun cardIcon(ix: Interaction): ImageVector = when {
    ix.question != null -> Icons.Rounded.QuestionMark
    ix.plan != null -> Icons.AutoMirrored.Rounded.Assignment
    ix.permission != null -> Icons.Rounded.Shield
    else -> Icons.Rounded.Terminal
}

/** The icon of a card, on a tile of its state's tint. */
@Composable
fun CardIconTile(ix: Interaction, size: Dp = 32.dp) {
    val tone = StatePalette.needsYou
    Box(
        Modifier.size(size).clip(RoundedCornerShape(9.dp)).background(tone.tint()),
        contentAlignment = Alignment.Center,
    ) {
        Icon(cardIcon(ix), null, tint = tone.dot, modifier = Modifier.size(size * 0.56f))
    }
}

/**
 * A "needs you" card with its quick answers (docs/architecture.md §5.6):
 * who asks and where, what they ask, and the answers that fit a tap.
 */
@OptIn(ExperimentalLayoutApi::class)
@Composable
fun NeedsYouCard(
    ix: Interaction,
    agent: String,
    sessionTitle: String,
    place: String,
    onAnswer: suspend (Resolution) -> String?,
    onOpen: () -> Unit,
    modifier: Modifier = Modifier,
    // The top card on 现在: its first answer is the screen's one filled button (docs/ui-guidelines.md 1.6).
    emphasized: Boolean = false,
) {
    var busy by remember(ix.id) { mutableStateOf<String?>(null) }
    var error by remember(ix.id) { mutableStateOf<String?>(null) }
    val scope = rememberCoroutineScope()
    val haptics = LocalHapticFeedback.current
    fun answer(label: String, r: Resolution) {
        busy = label
        error = null
        scope.launch {
            error = onAnswer(r)
            haptics.performHapticFeedback(if (error == null) HapticFeedbackType.Confirm else HapticFeedbackType.Reject)
            busy = null
        }
    }
    val p = palette
    Panel(modifier.fillMaxWidth(), border = StatePalette.needsYou.dot.copy(alpha = 0.28f)) {
        Column(
            Modifier.clickable(onClickLabel = "打开会话", onClick = onOpen).padding(Space.l),
            verticalArrangement = Arrangement.spacedBy(Space.l),
        ) {
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Space.l)) {
                CardIconTile(ix)
                Column(Modifier.weight(1f)) {
                    Text(cardTitle(ix, agent), style = MaterialTheme.typography.titleSmall, maxLines = 1, overflow = TextOverflow.Ellipsis)
                    Text(
                        listOf(sessionTitle, place).filter { it.isNotBlank() }.joinToString(" · "),
                        style = MaterialTheme.typography.bodySmall, color = p.textSecondary, maxLines = 1, overflow = TextOverflow.Ellipsis,
                    )
                }
                Icon(Icons.AutoMirrored.Rounded.KeyboardArrowRight, null, tint = p.textTertiary)
            }
            if (ix.permission != null) {
                Text(
                    cardText(ix), style = Mono, maxLines = 6, overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.fillMaxWidth().clip(RoundedCornerShape(Radius.control)).background(p.well).padding(Space.m),
                )
            } else {
                Text(cardText(ix), style = MaterialTheme.typography.bodyMedium, maxLines = 5, overflow = TextOverflow.Ellipsis)
            }
            val quick = quickAnswers(ix)
            if (quick.isEmpty() && ix.permission != null) {
                // Not one tap from here: answered on the session page's full card (docs/ui-guidelines.md 6.4).
                Capsule("打开会话", onOpen, emphasized = false)
            } else if (quick.isNotEmpty()) {
                FlowRow(horizontalArrangement = Arrangement.spacedBy(Space.m), verticalArrangement = Arrangement.spacedBy(Space.m)) {
                    quick.forEachIndexed { i, q ->
                        Capsule(q.label, { answer(q.label, q.resolution) }, emphasized = emphasized && i == 0 && q.primary, enabled = busy == null, busy = busy == q.label)
                    }
                }
            }
            error?.let { NoticeLine(it, NoticeKind.ERROR, filled = false) }
        }
    }
}
