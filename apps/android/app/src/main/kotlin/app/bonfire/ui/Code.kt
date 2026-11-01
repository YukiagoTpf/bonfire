package app.bonfire.ui

import android.content.ClipData
import androidx.activity.compose.BackHandler
import androidx.compose.animation.Crossfade
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.IntrinsicSize
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.systemBarsPadding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.rounded.AddCircleOutline
import androidx.compose.material.icons.rounded.Check
import androidx.compose.material.icons.rounded.ContentCopy
import androidx.compose.material.icons.rounded.Difference
import androidx.compose.material.icons.rounded.DriveFileRenameOutline
import androidx.compose.material.icons.rounded.Refresh
import androidx.compose.material.icons.rounded.RemoveCircleOutline
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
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
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import app.bonfire.data.SessionModel
import app.bonfire.ui.theme.Mono
import app.bonfire.ui.theme.Motion
import app.bonfire.ui.theme.Radius
import app.bonfire.ui.theme.Space
import app.bonfire.ui.theme.palette
import bonfire.v1.ChangeList
import bonfire.v1.ChangedFile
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

/**
 * What the session's directory changed, as git sees it: the files, then
 * each one's diff (docs/features.md §3.6). Full screen; back goes from a
 * file to the list, then out.
 */
@Composable
fun ChangesDialog(model: SessionModel, onClose: () -> Unit) {
    val p = palette
    val scope = rememberCoroutineScope()
    var list by remember { mutableStateOf<ChangeList?>(null) }
    var error by remember { mutableStateOf<String?>(null) }
    var loading by remember { mutableStateOf(false) }
    var open by remember { mutableStateOf<ChangedFile?>(null) }
    fun load() {
        loading = true
        scope.launch {
            val (l, e) = model.listChanges()
            list = l
            error = if (l == null) e ?: "没取到" else null
            loading = false
        }
    }
    LaunchedEffect(Unit) { load() }
    Dialog(onClose, DialogProperties(usePlatformDefaultWidth = false, decorFitsSystemWindows = false)) {
        BackHandler(open != null) { open = null }
        Column(Modifier.fillMaxSize().background(p.page).systemBarsPadding()) {
            val f = open
            PageHeader(title = f?.path?.substringAfterLast('/') ?: "改动", onBack = { if (f != null) open = null else onClose() }) {
                if (f == null) {
                    if (loading) CircularProgressIndicator(Modifier.padding(Space.m).size(20.dp), strokeWidth = 2.dp, color = p.textTertiary)
                    else RoundIcon(Icons.Rounded.Refresh, "刷新", { load() })
                }
            }
            val l = list
            when {
                f != null -> Column(Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(Space.l)) {
                    if (f.diff.isNotEmpty()) DiffView(f.diff)
                    else Note(if (f.binary) "二进制文件" else if (f.status == "deleted") "删掉了" else "太大，没显示")
                }
                error != null -> Note(error.orEmpty())
                l == null -> Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) { CircularProgressIndicator(color = p.textTertiary) }
                l.note.isNotEmpty() -> Note(l.note)
                l.files.isEmpty() -> Note("没有改动")
                else -> LazyColumn(Modifier.fillMaxSize(), contentPadding = PaddingValues(Space.l)) {
                    items(l.files.size) { i ->
                        val file = l.files[i]
                        ChangeRow(file, first = i == 0, last = i == l.files.lastIndex) { open = file }
                    }
                    if (l.more) item {
                        Text("改动的文件太多，只列出前 ${l.files.size} 个", style = MaterialTheme.typography.labelSmall, color = p.textSecondary,
                            modifier = Modifier.padding(Space.m))
                    }
                }
            }
        }
    }
}

@Composable
private fun Note(text: String) {
    Box(Modifier.fillMaxWidth().padding(top = 80.dp), contentAlignment = Alignment.Center) {
        Text(text, style = MaterialTheme.typography.bodyMedium, color = palette.textSecondary)
    }
}

@Composable
private fun ChangeRow(f: ChangedFile, first: Boolean, last: Boolean, onClick: () -> Unit) {
    val p = palette
    val (icon, tint) = when (f.status) {
        "added", "untracked" -> Icons.Rounded.AddCircleOutline to Added
        "deleted" -> Icons.Rounded.RemoveCircleOutline to Removed
        "renamed" -> Icons.Rounded.DriveFileRenameOutline to p.textSecondary
        else -> Icons.Rounded.Difference to p.textSecondary
    }
    Column(Modifier.fillMaxWidth().cardSlice(first, last, p.card).clickable(onClick = onClick)) {
        if (!first) Hairline(start = 52.dp)
        Row(Modifier.padding(horizontal = Space.l, vertical = Space.m), verticalAlignment = Alignment.CenterVertically) {
            Icon(icon, null, tint = tint, modifier = Modifier.size(20.dp))
            Spacer(Modifier.width(Space.m))
            Column(Modifier.weight(1f)) {
                Text(f.path.substringAfterLast('/'), style = Mono, color = p.text, maxLines = 1, overflow = TextOverflow.MiddleEllipsis)
                val dir = f.path.substringBeforeLast('/', "")
                if (dir.isNotEmpty()) Text(dir, style = MaterialTheme.typography.labelSmall, color = p.textSecondary, maxLines = 1, overflow = TextOverflow.StartEllipsis)
            }
            if (f.lines_added + f.lines_removed > 0) {
                Text("+${f.lines_added}", style = MaterialTheme.typography.labelSmall, color = Added)
                Spacer(Modifier.width(Space.xs))
                Text("−${f.lines_removed}", style = MaterialTheme.typography.labelSmall, color = Removed)
            }
        }
    }
}
