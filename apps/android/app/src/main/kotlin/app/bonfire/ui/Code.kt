package app.bonfire.ui

import android.content.ClipData
import androidx.compose.animation.Crossfade
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.IntrinsicSize
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.rounded.Check
import androidx.compose.material.icons.rounded.ContentCopy
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.platform.ClipEntry
import androidx.compose.ui.platform.LocalClipboard
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalHapticFeedback
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import app.bonfire.ui.theme.Mono
import app.bonfire.ui.theme.Motion
import app.bonfire.ui.theme.Radius
import app.bonfire.ui.theme.Space
import app.bonfire.ui.theme.palette
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

/*
 * Code as agents show it (docs/ui-polish.md U11): blocks in answers with
 * their language, a copy button and line numbers; changes to files as red
 * and green lines. Both scroll sideways instead of wrapping.
 */

/** A fenced block from an answer. */
@Composable
fun CodeBlock(code: String, language: String?) {
    val p = palette
    val clipboard = LocalClipboard.current
    val haptics = LocalHapticFeedback.current
    val scope = rememberCoroutineScope()
    var copied by remember { mutableStateOf(false) }
    val lines = remember(code) { code.trimEnd('\n').split('\n') }
    val digits = lines.size.toString().length
    Column(Modifier.fillMaxWidth().clip(RoundedCornerShape(Radius.control)).background(p.well)) {
        Row(Modifier.fillMaxWidth().padding(start = Space.m, end = Space.xs), verticalAlignment = Alignment.CenterVertically) {
            Text(language.orEmpty(), style = Mono.copy(fontSize = MaterialTheme.typography.labelSmall.fontSize), color = p.textSecondary)
            Spacer(Modifier.weight(1f))
            Crossfade(copied, animationSpec = Motion.snappy(), label = "copied") { done ->
                Icon(
                    if (done) Icons.Rounded.Check else Icons.Rounded.ContentCopy, "复制", tint = p.textSecondary,
                    modifier = Modifier.clip(CircleShape).clickable {
                        scope.launch {
                            clipboard.setClipEntry(ClipEntry(ClipData.newPlainText("Bonfire", code)))
                            haptics.performHapticFeedback(HapticFeedbackType.Confirm)
                            copied = true
                            delay(1_500)
                            copied = false
                        }
                    }.padding(Space.s).size(16.dp),
                )
            }
        }
        Column(Modifier.horizontalScroll(rememberScrollState()).padding(start = Space.m, end = Space.m, bottom = Space.m)) {
            lines.forEachIndexed { i, l ->
                Row(horizontalArrangement = Arrangement.spacedBy(Space.m)) {
                    if (lines.size > 1) {
                        Text("${i + 1}", style = Mono, color = p.textTertiary, textAlign = TextAlign.End, modifier = Modifier.width((digits * 8).dp))
                    }
                    Text(l.replace("\t", "    "), style = Mono, color = p.text, softWrap = false)
                }
            }
        }
    }
}

/**
 * A change to a file (Item.diff): added lines on green, removed on red,
 * "⋯" where unchanged lines are left out. A long one shows its start until
 * asked for the rest.
 */
@Composable
fun DiffView(diff: String) {
    val p = palette
    val lines = remember(diff) { diff.split('\n') }
    var all by remember { mutableStateOf(false) }
    val shown = if (all) lines else lines.take(60)
    val density = LocalDensity.current
    // Not BoxWithConstraints: the steps around ask for intrinsic sizes.
    var boxWidth by remember { mutableIntStateOf(0) }
    Column(Modifier.fillMaxWidth().clip(RoundedCornerShape(Radius.control)).background(p.well).onSizeChanged { boxWidth = it.width }) {
        Column(Modifier.horizontalScroll(rememberScrollState()).padding(vertical = Space.s)) {
            // Every line as wide as the widest, and the box: the colors reach across.
            Column(Modifier.widthIn(min = with(density) { boxWidth.toDp() }).width(IntrinsicSize.Max)) {
                for (l in shown) DiffLine(l)
            }
        }
        if (lines.size > shown.size) {
            Text(
                "显示全部 ${lines.size} 行", style = MaterialTheme.typography.labelMedium, color = p.ink,
                modifier = Modifier.clickable { all = true }.padding(horizontal = Space.m, vertical = Space.s),
            )
        }
    }
}

private val Added = Color(0xFF2DA44E)
private val Removed = Color(0xFFCF222E)

@Composable
private fun DiffLine(l: String) {
    val p = palette
    if (l.startsWith("@@")) {
        // A hunk header says where; otherwise only that lines are left out.
        val where = l.removePrefix("@@").substringBefore("@@").trim()
        Text(if (where.isEmpty()) "⋯" else "⋯ $where", style = Mono, color = p.textTertiary, softWrap = false,
            modifier = Modifier.padding(horizontal = Space.m, vertical = 2.dp))
        return
    }
    val sign = l.firstOrNull() ?: ' '
    val tint = when (sign) { '+' -> Added; '-' -> Removed; else -> Color.Unspecified }
    Row(
        Modifier.fillMaxWidth().background(if (tint == Color.Unspecified) Color.Transparent else tint.copy(alpha = 0.14f))
            .padding(start = Space.m - 2.dp, end = Space.m),
        horizontalArrangement = Arrangement.spacedBy(Space.s),
    ) {
        Text(when (sign) { '+' -> "+"; '-' -> "−"; else -> " " }, style = Mono, color = if (tint == Color.Unspecified) p.textTertiary else tint)
        Text(l.drop(1).replace("\t", "    "), style = Mono, color = if (sign == ' ') p.textSecondary else p.text, softWrap = false)
    }
}
