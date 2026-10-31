package app.bonfire.ui

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.rounded.Close
import androidx.compose.material.icons.rounded.SystemUpdate
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Icon
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import app.bonfire.ui.theme.Space
import app.bonfire.ui.theme.palette
import app.bonfire.update.UpdateState
import app.bonfire.update.Updater
import app.bonfire.update.release
import java.util.Locale

private fun mb(bytes: Long) = String.format(Locale.ROOT, "%.1f MB", bytes / 1048576.0)

/**
 * The home page's line about a new version (docs/architecture.md §14.3):
 * once per build until opened or closed, and while an update is under way.
 */
@Composable
fun UpdateHint(updater: Updater, onOpen: () -> Unit, modifier: Modifier = Modifier) {
    val state by updater.state.collectAsStateWithLifecycle()
    val hinted by updater.hinted.collectAsStateWithLifecycle()
    val rel = state.release ?: return
    val text = when (val s = state) {
        is UpdateState.Available -> if (hinted == rel.build) return else "有新版本 ${rel.label}"
        is UpdateState.Downloading -> "正在下载新版本 · ${s.done * 100 / rel.size.coerceAtLeast(1)}%"
        is UpdateState.NeedsPermission -> "允许 Bonfire 安装应用后接着更新"
        is UpdateState.Installing -> "正在安装新版本"
        is UpdateState.Failed -> "新版本没装上：${s.message}"
        UpdateState.Current -> return
    }
    val p = palette
    Panel(modifier.padding(top = Space.m).fillMaxWidth()) {
        Row(
            Modifier.clickable { updater.markHinted(rel.build); onOpen() }.padding(start = Space.xl, end = Space.xs).heightIn(min = 48.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Icon(Icons.Rounded.SystemUpdate, null, tint = p.text, modifier = Modifier.size(18.dp))
            Spacer(Modifier.width(Space.l))
            Text(text, style = MaterialTheme.typography.bodyMedium, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f))
            if (state is UpdateState.Available) {
                Text("更新", style = MaterialTheme.typography.labelLarge, color = p.ink, modifier = Modifier.padding(horizontal = Space.m))
                RoundIcon(Icons.Rounded.Close, "不再提示", { updater.markHinted(rel.build) }, size = 36.dp, container = p.card, tint = p.textTertiary)
            } else {
                Spacer(Modifier.width(Space.l))
            }
        }
    }
}

/** The app's version, the one on offer and its download. */
@Composable
fun UpdateDialog(updater: Updater, onDismiss: () -> Unit) {
    val ctx = LocalContext.current
    val state by updater.state.collectAsStateWithLifecycle()
    val checking by updater.checking.collectAsStateWithLifecycle()
    val note by updater.note.collectAsStateWithLifecycle()
    val p = palette
    val rel = state.release

    AlertDialog(
        onDismissRequest = onDismiss,
        title = { Text("更新") },
        text = {
            Column(verticalArrangement = Arrangement.spacedBy(Space.m)) {
                Text("当前版本 ${updater.current}", style = MaterialTheme.typography.bodySmall, color = p.textSecondary)
                if (rel == null) {
                    Text(if (checking) "正在检查…" else note.ifBlank { "已是最新版本" })
                    return@Column
                }
                Text("新版本 ${rel.label} · ${rel.commit} · ${mb(rel.size)}", style = MaterialTheme.typography.titleSmall)
                if (rel.notes.isNotBlank()) {
                    Text(
                        rel.notes, style = MaterialTheme.typography.bodySmall, color = p.textSecondary,
                        modifier = Modifier.heightIn(max = 220.dp).verticalScroll(rememberScrollState()),
                    )
                }
                when (val s = state) {
                    is UpdateState.Downloading -> {
                        LinearProgressIndicator(
                            progress = { s.done.toFloat() / rel.size.coerceAtLeast(1) },
                            modifier = Modifier.fillMaxWidth().padding(top = Space.xs),
                        )
                        Text("${mb(s.done)} / ${mb(rel.size)}", style = MaterialTheme.typography.labelSmall, color = p.textSecondary)
                    }
                    is UpdateState.NeedsPermission -> Text("要先在系统设置里允许 Bonfire 安装应用，回来后会接着装。")
                    is UpdateState.Installing -> Text("已经交给系统安装。装好后 App 会关掉，点通知或图标重新打开。")
                    is UpdateState.Failed -> Text("没装上：${s.message}")
                    else -> {}
                }
            }
        },
        confirmButton = {
            when (state) {
                UpdateState.Current -> TextButton(onClick = { updater.check(force = true) }, enabled = !checking) { Text("检查更新") }
                is UpdateState.Available -> TextButton(onClick = { updater.install() }) { Text("更新") }
                is UpdateState.Downloading -> TextButton(onClick = onDismiss) { Text("后台下载") }
                is UpdateState.NeedsPermission -> TextButton(onClick = { ctx.startActivity(updater.permissionIntent()) }) { Text("去允许") }
                is UpdateState.Installing, is UpdateState.Failed -> TextButton(onClick = { updater.install() }) { Text("重试") }
            }
        },
        dismissButton = {
            if (state is UpdateState.Downloading) {
                TextButton(onClick = { updater.cancel() }) { Text("取消下载") }
            } else {
                TextButton(onClick = onDismiss) { Text("关闭") }
            }
        },
    )
}
