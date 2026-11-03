package app.bonfire.ui

import androidx.compose.animation.AnimatedContent
import androidx.compose.animation.animateColorAsState
import androidx.compose.animation.core.LinearEasing
import androidx.compose.animation.core.RepeatMode
import androidx.compose.animation.core.animateFloat
import androidx.compose.animation.core.infiniteRepeatable
import androidx.compose.animation.core.rememberInfiniteTransition
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.slideInVertically
import androidx.compose.animation.slideOutVertically
import androidx.compose.animation.togetherWith
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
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
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.MenuDefaults
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.vector.ImageVector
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

/**
 * A session's state as a dot. "Needs you" sends out a fading ring once a
 * second; "working" wears a still halo; the rest are plain
 * (docs/architecture.md §6.3). The ring is drawn, never laid out, so it
 * does not disturb the row around it.
 */
@Composable
fun StateDot(state: SessionState, size: Dp = 10.dp) {
    val color = StatePalette.of(state).dot
    val breathing = state == SessionState.SESSION_STATE_NEEDS_YOU
    val phase = if (breathing) {
        rememberInfiniteTransition(label = "breath")
            .animateFloat(0f, 1f, infiniteRepeatable(tween(1000, easing = LinearEasing), RepeatMode.Restart), label = "ring")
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
                state == SessionState.SESSION_STATE_WORKING ->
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
 * A pill button. Emphasized ones are ink; the rest are quiet chips. Busy
 * shows a small spinner in place of the label.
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
) {
    val p = palette
    val bg by animateColorAsState(
        when {
            color != null -> color
            emphasized -> p.ink
            else -> p.chip
        }.copy(alpha = if (enabled) 1f else 0.5f),
        Motion.snappy(), label = "capsule",
    )
    val fg = if (emphasized || color != null) p.onInk else p.text
    Box(
        modifier
            .height(36.dp)
            .clip(CircleShape)
            .background(bg)
            .clickable(enabled = enabled && !busy, onClick = onClick)
            .padding(horizontal = 14.dp),
        contentAlignment = Alignment.Center,
    ) {
        if (busy) {
            CircularProgressIndicator(Modifier.size(16.dp), color = fg, strokeWidth = 2.dp)
        } else {
            Text(label, style = MaterialTheme.typography.labelLarge, color = fg.copy(alpha = if (enabled) 1f else 0.6f), maxLines = 1, overflow = TextOverflow.Ellipsis)
        }
    }
}

/** A round icon button on a soft fill. */
@Composable
fun RoundIcon(
    icon: ImageVector,
    description: String,
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
    size: Dp = 40.dp,
    container: Color? = null,
    tint: Color? = null,
) {
    Box(
        modifier.size(size).clip(CircleShape).background(container ?: palette.card).clickable(onClick = onClick),
        contentAlignment = Alignment.Center,
    ) {
        Icon(icon, description, tint = tint ?: palette.text, modifier = Modifier.size(size * 0.5f))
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
            Spacer(Modifier.width(Space.m + Space.xxs))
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
        modifier = Modifier.clip(RoundedCornerShape(Radius.badge)).background(fill).padding(horizontal = 6.dp, vertical = 1.dp),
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
) {
    val p = palette
    Box(
        modifier.fillMaxWidth().heightIn(min = 44.dp).clip(RoundedCornerShape(Radius.control)).background(p.well)
            .padding(horizontal = Space.l, vertical = 11.dp),
        contentAlignment = Alignment.CenterStart,
    ) {
        if (value.isEmpty()) Text(placeholder, style = MaterialTheme.typography.bodyMedium, color = p.textTertiary)
        BasicTextField(
            value = value, onValueChange = onChange, enabled = enabled,
            textStyle = MaterialTheme.typography.bodyMedium.copy(color = p.text), cursorBrush = SolidColor(p.text),
            // A password prompt: never shown, never kept.
            visualTransformation = if (secret) PasswordVisualTransformation() else VisualTransformation.None,
            modifier = Modifier.fillMaxWidth(),
        )
    }
}
