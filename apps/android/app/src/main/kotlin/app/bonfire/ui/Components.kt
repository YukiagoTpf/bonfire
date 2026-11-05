package app.bonfire.ui

import app.bonfire.ui.theme.LocalReducedMotion
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.animation.AnimatedContent
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.animateColorAsState
import androidx.compose.animation.core.LinearEasing
import androidx.compose.animation.core.RepeatMode
import androidx.compose.animation.core.animateFloat
import androidx.compose.animation.core.infiniteRepeatable
import androidx.compose.animation.core.rememberInfiniteTransition
import androidx.compose.animation.core.tween
import androidx.compose.animation.expandVertically
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.shrinkVertically
import androidx.compose.animation.slideInVertically
import androidx.compose.animation.slideOutVertically
import androidx.compose.animation.togetherWith
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.RowScope
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.defaultMinSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.rounded.ArrowBack
import androidx.compose.material.icons.automirrored.rounded.KeyboardArrowRight
import androidx.compose.material.icons.rounded.ArrowUpward
import androidx.compose.material.icons.rounded.Check
import androidx.compose.material.icons.rounded.Close
import androidx.compose.material.icons.rounded.Info
import androidx.compose.material.icons.rounded.Refresh
import androidx.compose.material.icons.rounded.Warning
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.IconButtonDefaults
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.MenuDefaults
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.minimumInteractiveComponentSize
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.Stable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.text.input.VisualTransformation
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import app.bonfire.ui.theme.Motion
import app.bonfire.ui.theme.Radius
import app.bonfire.ui.theme.Space
import app.bonfire.ui.theme.StatePalette
import app.bonfire.ui.theme.palette
import bonfire.v1.SessionState
import kotlinx.coroutines.delay

/**
 * A session's state as a dot. "Needs you" sends out a fading ring once a
 * second, unless the system asks for less motion: then it wears a still
 * ring (docs/ui-guidelines.md 9.2); "working" wears a still halo; the rest
 * are plain (docs/architecture.md §6.3). The ring is drawn, never laid
 * out, so it does not disturb the row around it.
 */
@Composable
fun StateDot(state: SessionState, size: Dp = 10.dp) {
    val color = StatePalette.of(state).dot
    val breathing = state == SessionState.SESSION_STATE_NEEDS_YOU && !LocalReducedMotion.current
    val phase = if (breathing) {
        rememberInfiniteTransition(label = "breath")
            .animateFloat(0f, 1f, infiniteRepeatable(Motion.breath(), RepeatMode.Restart), label = "ring")
    } else {
        null
    }
    Box(
        Modifier.size(size).drawBehind {
            val r = this.size.minDimension / 2
            when {
                phase != null -> {
                    val t = phase.value
                    val ease = 1 - (1 - t) * (1 - t) // ease out
                    drawCircle(color.copy(alpha = 0.6f * (1 - ease)), radius = r * (1 + 1.2f * ease), style = Stroke(1.5.dp.toPx()))
                }
                state == SessionState.SESSION_STATE_WORKING || state == SessionState.SESSION_STATE_NEEDS_YOU ->
                    drawCircle(color.copy(alpha = 0.45f), radius = r * 1.7f, style = Stroke(1.5.dp.toPx()))
            }
            drawCircle(color, radius = r, center = Offset(this.size.width / 2, this.size.height / 2))
        },
    )
}

/**
 * One row's slice of a card that spans several lazy items: the first has
 * the top corners, the last the bottom ones. Each row stays its own item,
 * so rows can move and animate on their own.
 */
fun Modifier.cardSlice(first: Boolean, last: Boolean, color: Color): Modifier {
    val top = if (first) Radius.card else 0.dp
    val bottom = if (last) Radius.card else 0.dp
    return this.clip(RoundedCornerShape(top, top, bottom, bottom)).background(color)
}

/** A whole card around its content. */
@Composable
fun Panel(modifier: Modifier = Modifier, border: Color? = null, content: @Composable () -> Unit) {
    val shape = RoundedCornerShape(Radius.card)
    Box(
        modifier
            .clip(shape)
            .background(palette.card)
            .then(if (border != null) Modifier.border(1.dp, border, shape) else Modifier),
    ) { content() }
}

/** A hairline between rows, starting at the text column. */
@Composable
fun Hairline(start: Dp = 0.dp) {
    Box(Modifier.fillMaxWidth().padding(start = start).height(0.5.dp).background(palette.separator))
}

/** A group's title above its card: small, bold, grey. */
@Composable
fun SectionHeader(text: String, modifier: Modifier = Modifier, trailing: @Composable RowScope.() -> Unit = {}) {
    Row(
        modifier.fillMaxWidth().padding(start = Space.xs, end = Space.xs, top = Space.xl, bottom = Space.m),
        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Space.m),
    ) {
        Text(text, style = MaterialTheme.typography.labelMedium, color = palette.textSecondary)
        trailing()
    }
}

/** A count that rolls when it changes. */
@Composable
fun CountBadge(n: Int, color: Color, onColor: Color = Color.White) {
    AnimatedContent(
        targetState = n,
        transitionSpec = {
            val up = targetState > initialState
            (slideInVertically(Motion.snappy()) { if (up) it else -it } + fadeIn(Motion.snappy()))
                .togetherWith(slideOutVertically(Motion.snappy()) { if (up) -it else it } + fadeOut(Motion.snappy()))
        },
        label = "count",
    ) { v ->
        Box(
            Modifier.defaultMinSize(minWidth = 20.dp).height(20.dp).clip(CircleShape).background(color).padding(horizontal = 6.dp),
            contentAlignment = Alignment.Center,
        ) {
            Text(if (v > 99) "99+" else "$v", style = MaterialTheme.typography.labelSmall, color = onColor)
        }
    }
}

/**
 * A pill button: 36 dp to see, 48 dp to hit (docs/ui-guidelines.md 2.1).
 * Emphasized ones are ink; the rest are quiet chips. Busy shows a small
 * spinner over the label, which stays (unseen) to keep the width and the
 * name a screen reader says (1.8). [description] names a key whose label
 * is a symbol ("⌫"); [trailingIcon] follows the label.
 */
@Composable
fun Capsule(
    label: String,
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
    emphasized: Boolean = false,
    enabled: Boolean = true,
    busy: Boolean = false,
    color: Color? = null,
    description: String? = null,
    trailingIcon: ImageVector? = null,
) {
    val p = palette
    val on = enabled || busy
    val bg by animateColorAsState(
        when {
            !on -> p.chip
            color != null -> color
            emphasized -> p.ink
            else -> p.chip
        },
        Motion.snappy(), label = "capsule",
    )
    // Disabled reads as the faintest text, not as a see-through button (4.5).
    val fg = when {
        !on -> p.textTertiary
        emphasized || color != null -> p.onInk
        else -> p.text
    }
    Box(
        modifier
            .minimumInteractiveComponentSize()
            .height(36.dp)
            .clip(CircleShape)
            .background(bg)
            .clickable(enabled = enabled && !busy, role = Role.Button, onClick = onClick)
            .then(if (description != null) Modifier.semantics { contentDescription = description } else Modifier)
            .padding(horizontal = Space.l),
        contentAlignment = Alignment.Center,
    ) {
        Row(
            Modifier.alpha(if (busy) 0f else 1f), verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(Space.xs),
        ) {
            Text(label, style = MaterialTheme.typography.labelLarge, color = fg, maxLines = 1, overflow = TextOverflow.Ellipsis)
            if (trailingIcon != null) Icon(trailingIcon, null, tint = fg, modifier = Modifier.size(16.dp))
        }
        if (busy) CircularProgressIndicator(Modifier.size(16.dp), color = fg, strokeWidth = 2.dp)
    }
}

/**
 * A round icon button on a soft fill: IconButton's 40 dp circle and 48 dp
 * to hit (docs/ui-guidelines.md 2.2).
 */
@Composable
fun RoundIcon(
    icon: ImageVector,
    description: String,
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
    container: Color? = null,
    tint: Color? = null,
    enabled: Boolean = true,
) {
    IconButton(
        onClick, modifier, enabled = enabled,
        colors = IconButtonDefaults.iconButtonColors(containerColor = container ?: palette.card, contentColor = tint ?: palette.text),
    ) {
        Icon(icon, description, modifier = Modifier.size(20.dp))
    }
}

/**
 * A round key beside a text field, as the composer's "+" and send: 44 dp
 * to see, 48 dp to hit, a button to a screen reader (docs/ui-guidelines.md 2.2).
 */
@Composable
fun RoundKey(
    description: String,
    onClick: () -> Unit,
    container: Color,
    modifier: Modifier = Modifier,
    enabled: Boolean = true,
    content: @Composable () -> Unit,
) {
    Box(
        modifier.minimumInteractiveComponentSize().size(44.dp).clip(CircleShape).background(container)
            .clickable(enabled = enabled, role = Role.Button, onClick = onClick)
            .semantics { contentDescription = description },
        contentAlignment = Alignment.Center,
    ) { content() }
}

/**
 * The send key beside a field: an arrow on ink, faint until there is
 * something to send, a spinner while it goes. Quiet ones sit on a chip:
 * on the session page only the box's own key is filled (docs/ui-guidelines.md 1.6).
 */
@Composable
fun SendKey(description: String, enabled: Boolean, onClick: () -> Unit, modifier: Modifier = Modifier, busy: Boolean = false, quiet: Boolean = false) {
    val p = palette
    val fg = if (quiet) p.text else p.onInk
    RoundKey(
        description, onClick, if (quiet) p.chip else p.ink,
        modifier.alpha(if (enabled || busy) 1f else 0.4f), enabled = enabled && !busy,
    ) {
        if (busy) CircularProgressIndicator(Modifier.size(18.dp), strokeWidth = 2.dp, color = fg)
        else Icon(Icons.Rounded.ArrowUpward, null, tint = fg, modifier = Modifier.size(22.dp))
    }
}

/**
 * A small icon that does something in place (copy, share, quote): the
 * icon stays small, the button around it takes 48 dp (docs/ui-guidelines.md 2.2).
 */
@Composable
fun SmallIconButton(icon: ImageVector, description: String, onClick: () -> Unit, modifier: Modifier = Modifier, tint: Color? = null) {
    IconButton(onClick, modifier) {
        Icon(icon, description, tint = tint ?: palette.textSecondary, modifier = Modifier.size(16.dp))
    }
}

/**
 * A few words that do something in place ("显示全部", "看原文"): a text
 * button, so 48 dp to hit and a button to a screen reader (docs/ui-guidelines.md 2.1).
 */
@Composable
fun TextLink(text: String, onClick: () -> Unit, modifier: Modifier = Modifier, color: Color? = null) {
    TextButton(
        onClick, modifier, contentPadding = PaddingValues(horizontal = Space.xs),
        colors = ButtonDefaults.textButtonColors(contentColor = color ?: palette.ink),
    ) {
        Text(text, style = MaterialTheme.typography.labelMedium)
    }
}

/** What a notice line is about (docs/ui-guidelines.md 5.10). */
enum class NoticeKind { ERROR, WARNING, INFO, PROGRESS, DONE }

/**
 * One line for errors, warnings, hints and what is under way
 * (docs/ui-guidelines.md 5.10): the card's own fill, a small icon (a
 * danger triangle, a warning triangle, a grey info, a spinner), a sentence
 * of up to three lines. At the end, one of: a retry key, a chevron when the
 * line leads elsewhere, or a key to put it away. Inside a card it goes
 * without its fill (2.5). Screen readers hear it when it changes.
 */
@Composable
fun NoticeLine(
    text: String,
    kind: NoticeKind,
    modifier: Modifier = Modifier,
    filled: Boolean = true,
    onRetry: (() -> Unit)? = null,
    retryLabel: String = "重试",
    onClick: (() -> Unit)? = null,
    onDismiss: (() -> Unit)? = null,
) {
    val p = palette
    val tap = when {
        onClick != null -> Modifier.clickable(onClick = onClick)
        // With a retry key at the end, the line itself puts it away.
        onDismiss != null && onRetry != null -> Modifier.clickable(onClickLabel = "关掉提示", onClick = onDismiss)
        else -> Modifier
    }
    val trailing = onRetry != null || onClick != null || onDismiss != null
    Row(
        modifier.fillMaxWidth()
            .then(if (filled) Modifier.clip(RoundedCornerShape(Radius.card)).background(p.card) else Modifier)
            .then(tap)
            .semantics(mergeDescendants = true) { liveRegion = LiveRegionMode.Polite }
            .heightIn(min = 48.dp)
            .padding(start = if (filled) Space.l else 0.dp, end = if (trailing) 0.dp else Space.l, top = Space.xs, bottom = Space.xs),
        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Space.m),
    ) {
        Box(Modifier.size(18.dp), contentAlignment = Alignment.Center) {
            when (kind) {
                NoticeKind.ERROR -> Icon(Icons.Rounded.Warning, "出错", tint = p.danger, modifier = Modifier.size(18.dp))
                NoticeKind.WARNING -> Icon(Icons.Rounded.Warning, "提醒", tint = p.warning, modifier = Modifier.size(18.dp))
                NoticeKind.INFO -> Icon(Icons.Rounded.Info, null, tint = p.textSecondary, modifier = Modifier.size(18.dp))
                NoticeKind.PROGRESS -> CircularProgressIndicator(Modifier.size(16.dp), color = p.textSecondary, strokeWidth = 2.dp)
                NoticeKind.DONE -> Icon(Icons.Rounded.Check, null, tint = p.textSecondary, modifier = Modifier.size(18.dp))
            }
        }
        Text(
            text, style = MaterialTheme.typography.bodySmall, color = p.text, maxLines = 3, overflow = TextOverflow.Ellipsis,
            modifier = Modifier.weight(1f).padding(vertical = Space.xs),
        )
        when {
            onRetry != null -> IconButton(onRetry) { Icon(Icons.Rounded.Refresh, retryLabel, tint = p.textSecondary, modifier = Modifier.size(20.dp)) }
            onClick != null -> Icon(
                Icons.AutoMirrored.Rounded.KeyboardArrowRight, null, tint = p.textTertiary,
                modifier = Modifier.padding(end = Space.m).size(18.dp),
            )
            onDismiss != null -> IconButton(onDismiss) { Icon(Icons.Rounded.Close, "关掉提示", tint = p.textSecondary, modifier = Modifier.size(18.dp)) }
        }
    }
}

/** One thing a [Feedback] line says; compared by identity, so the same words twice are two notices. */
class Notice(val kind: NoticeKind, val text: String, val retry: (() -> Unit)? = null, val retryLabel: String = "重试")

/**
 * A page's one line of feedback (docs/ui-polish.md §5, 用户定的): what is
 * under way with a spinner, what went through for about 2 seconds, what
 * failed until it is put away or the next thing replaces it. Dialogs stay
 * for questions only.
 */
@Stable
class Feedback {
    var notice by mutableStateOf<Notice?>(null)
        private set

    /** Under way; returns the notice, for [clear] once it is over. */
    fun working(text: String): Notice = Notice(NoticeKind.PROGRESS, text).also { notice = it }

    fun done(text: String) {
        notice = Notice(NoticeKind.DONE, text)
    }

    /** A word on why nothing happened (a drag that went back); goes by itself after a few seconds. */
    fun info(text: String) {
        notice = Notice(NoticeKind.INFO, text)
    }

    fun failed(text: String, retry: (() -> Unit)? = null, retryLabel: String = "重试"): Notice =
        Notice(NoticeKind.ERROR, text, retry, retryLabel).also { notice = it }

    /** Takes [n] away if it still shows; with none, whatever shows. */
    fun clear(n: Notice? = null) {
        if (n == null || notice === n) notice = null
    }

    /** A new attempt: what failed or went through before no longer applies. What is under way stays. */
    fun clearOutcome() {
        if (notice?.kind != NoticeKind.PROGRESS) notice = null
    }
}

/** The session page's feedback, for the parts it holds (the turns, the box, the chips above it). */
val LocalFeedback = staticCompositionLocalOf<Feedback?> { null }

/** Shows a [Feedback]'s notice, sliding in and out; a done one goes after 2 seconds. */
@Composable
fun FeedbackLine(feedback: Feedback, modifier: Modifier = Modifier) {
    val n = feedback.notice
    LaunchedEffect(n) {
        if (n?.kind == NoticeKind.DONE || n?.kind == NoticeKind.INFO) {
            delay(if (n.kind == NoticeKind.DONE) 2_000 else 4_000)
            feedback.clear(n)
        }
    }
    // The last notice, so that it can slide out.
    var shown by remember { mutableStateOf(n) }
    if (n != null) shown = n
    AnimatedVisibility(n != null, modifier, enter = expandVertically(Motion.snappy()) + fadeIn(), exit = shrinkVertically(Motion.snappy()) + fadeOut()) {
        shown?.let { s ->
            NoticeLine(
                s.text, s.kind,
                onRetry = s.retry?.let { r -> { feedback.clear(s); r() } }, retryLabel = s.retryLabel,
                onDismiss = if (s.kind == NoticeKind.ERROR || s.kind == NoticeKind.INFO) ({ feedback.clear(s) }) else null,
            )
        }
    }
}

/**
 * A page's top: back (when there is somewhere to go back to), maybe a
 * picture (an avatar), a title with an optional line under it, and actions
 * on the right.
 */
@Composable
fun PageHeader(
    title: String,
    onBack: (() -> Unit)?,
    modifier: Modifier = Modifier,
    subtitle: @Composable (() -> Unit)? = null,
    leading: @Composable (() -> Unit)? = null,
    actions: @Composable RowScope.() -> Unit = {},
) {
    Row(
        modifier.fillMaxWidth().statusBarsPadding().padding(horizontal = Space.l, vertical = Space.m),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        if (onBack != null) {
            RoundIcon(Icons.AutoMirrored.Rounded.ArrowBack, "返回", onBack)
            Spacer(Modifier.width(Space.l))
        } else {
            Spacer(Modifier.width(Space.xs))
        }
        if (leading != null) {
            leading()
            Spacer(Modifier.width(Space.m))
        }
        Column(Modifier.weight(1f)) {
            Text(title, style = MaterialTheme.typography.titleMedium, maxLines = 1, overflow = TextOverflow.Ellipsis)
            subtitle?.invoke()
        }
        Row(horizontalArrangement = Arrangement.spacedBy(Space.m), verticalAlignment = Alignment.CenterVertically, content = actions)
    }
}

/** A dialog's confirming button for what cannot be undone: red words, a verb (docs/ui-guidelines.md 6.1). */
@Composable
fun DangerButton(text: String, onClick: () -> Unit, enabled: Boolean = true) {
    TextButton(onClick, enabled = enabled, colors = ButtonDefaults.textButtonColors(contentColor = palette.danger)) { Text(text) }
}

/** A menu's dangerous item: red, and the last one (docs/ui-guidelines.md 1.5). */
@Composable
fun DangerMenuItem(text: String, icon: ImageVector, enabled: Boolean = true, onClick: () -> Unit) {
    val red = palette.danger
    DropdownMenuItem(
        text = { Text(text) }, leadingIcon = { Icon(icon, null) }, enabled = enabled, onClick = onClick,
        colors = MenuDefaults.itemColors(
            textColor = red, leadingIconColor = red,
            disabledTextColor = palette.textTertiary, disabledLeadingIconColor = palette.textTertiary,
        ),
    )
}

/** A small rounded tag. */
@Composable
fun Tag(text: String, color: Color = palette.textSecondary, fill: Color = palette.chip) {
    Text(
        text, style = MaterialTheme.typography.labelSmall, color = color, maxLines = 1,
        modifier = Modifier.clip(RoundedCornerShape(Radius.badge)).background(fill).padding(horizontal = Space.s, vertical = Space.xxs),
    )
}

/** A text field on a soft well, for answers and reasons. */
@Composable
fun WellField(
    value: String,
    onChange: (String) -> Unit,
    placeholder: String,
    modifier: Modifier = Modifier,
    secret: Boolean = false,
    enabled: Boolean = true,
    // The keyboard's own key does what the button beside the field does ("完成" picks the emoji).
    onDone: (() -> Unit)? = null,
) {
    val p = palette
    Box(
        modifier.fillMaxWidth().heightIn(min = 44.dp).clip(RoundedCornerShape(Radius.control)).background(p.well)
            .padding(horizontal = Space.l, vertical = Space.m),
        contentAlignment = Alignment.CenterStart,
    ) {
        if (value.isEmpty()) Text(placeholder, style = MaterialTheme.typography.bodyMedium, color = p.textTertiary)
        BasicTextField(
            value = value, onValueChange = onChange, enabled = enabled,
            textStyle = MaterialTheme.typography.bodyMedium.copy(color = p.text), cursorBrush = SolidColor(p.text),
            // A password prompt: never shown, never kept.
            visualTransformation = if (secret) PasswordVisualTransformation() else VisualTransformation.None,
            singleLine = onDone != null,
            keyboardOptions = if (onDone != null) KeyboardOptions(imeAction = ImeAction.Done) else KeyboardOptions.Default,
            keyboardActions = KeyboardActions(onDone = onDone?.let { { it() } }),
            modifier = Modifier.fillMaxWidth(),
        )
    }
}

/**
 * Asks before ending a session (docs/ui-guidelines.md 6.1): the agent exits
 * on its own; [onEnd] with whether its pane closes too. [title] names it
 * where the session is not the page's own (the 现在 tab).
 */
@Composable
fun EndSessionDialog(onEnd: (closePane: Boolean) -> Unit, onDismiss: () -> Unit, title: String? = null) {
    androidx.compose.material3.AlertDialog(
        onDismissRequest = onDismiss,
        title = { Text(if (title.isNullOrBlank()) "结束会话？" else "结束「$title」？") },
        text = { Text("agent 会正常退出，对话留在已结束里，可以再恢复") },
        confirmButton = {
            Row(horizontalArrangement = Arrangement.spacedBy(Space.xs)) {
                DangerButton("结束", { onEnd(false) })
                DangerButton("结束并关窗格", { onEnd(true) })
            }
        },
        dismissButton = { TextButton(onDismiss) { Text("取消") } },
    )
}
