package app.bonfire.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.rounded.AutoAwesome
import androidx.compose.material.icons.rounded.Checklist
import androidx.compose.material.icons.rounded.Compress
import androidx.compose.material.icons.rounded.DoNotTouch
import androidx.compose.material.icons.rounded.EditNote
import androidx.compose.material.icons.rounded.FolderOpen
import androidx.compose.material.icons.rounded.GppMaybe
import androidx.compose.material.icons.rounded.PanTool
import androidx.compose.material.icons.rounded.Shield
import androidx.compose.material.icons.rounded.Visibility
import androidx.compose.material3.AssistChip
import androidx.compose.material3.AssistChipDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import app.bonfire.ui.theme.Space
import app.bonfire.ui.theme.StatePalette
import app.bonfire.ui.theme.palette
import app.bonfire.ui.theme.text
import bonfire.v1.Compaction
import bonfire.v1.Quota
import bonfire.v1.SessionSummary
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale
import kotlin.math.roundToInt
import kotlinx.coroutines.delay

/*
 * A session's settings and use, read from its transcript
 * (docs/features.md §3.10): a row of chips above the box with the model and
 * its effort, the permission mode and how full the context is; tapped, a
 * sheet with the context, the account's limits and what the session took.
 */

/** The chips above the box. Nothing until the transcript has said something. */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun ControlBar(session: SessionSummary, quotas: List<Quota>, modifier: Modifier = Modifier) {
    val s = session
    if (s.model.isBlank() && s.context_window == 0L && s.permission_mode.isBlank()) return
    val p = palette
    var open by remember { mutableStateOf(false) }
    val colors = AssistChipDefaults.assistChipColors(containerColor = p.chip, labelColor = p.textSecondary, leadingIconContentColor = p.textSecondary)
    Row(modifier, horizontalArrangement = Arrangement.spacedBy(Space.s), verticalAlignment = Alignment.CenterVertically) {
        if (s.model.isNotBlank()) {
            AssistChip(
                onClick = { open = true }, colors = colors, border = null,
                label = { Text(modelLine(s), maxLines = 1, overflow = TextOverflow.Ellipsis) },
            )
        }
        permission(s.agent, s.permission_mode)?.let { pm ->
            AssistChip(
                onClick = { open = true }, colors = colors, border = null,
                label = { Text(pm.short, maxLines = 1) },
                leadingIcon = { Icon(pm.icon, null, tint = if (pm.loud) p.ember else p.textSecondary, modifier = Modifier.size(16.dp)) },
            )
        }
        if (s.context_window > 0) {
            AssistChip(
                onClick = { open = true }, colors = colors, border = null,
                label = { Text("${percent(contextFraction(s.context_tokens, s.context_window))}%") },
                leadingIcon = { ContextRing(contextFraction(s.context_tokens, s.context_window)) },
            )
        }
    }
    if (open) {
        ModalBottomSheet(onDismissRequest = { open = false }, containerColor = p.card) {
            UsagePanel(s, quotas)
        }
    }
}

/** How full the context is: grey, yellow from 70%, red from 90%. */
@Composable
private fun ContextRing(f: Float) {
    CircularProgressIndicator(
        progress = { f }, modifier = Modifier.size(14.dp), strokeWidth = 2.dp,
        color = contextTone(f), trackColor = palette.separator, strokeCap = StrokeCap.Round,
    )
}

@Composable
private fun contextTone(f: Float): Color = when {
    f >= 0.9f -> StatePalette.needsYou.dot
    f >= 0.7f -> StatePalette.working.dot
    else -> palette.textSecondary
}

/** The context, the account's limits on this computer, the session's own. */
@Composable
private fun UsagePanel(s: SessionSummary, quotas: List<Quota>) {
    val p = palette
    Column(
        Modifier.fillMaxWidth().verticalScroll(rememberScrollState()).navigationBarsPadding()
            .padding(start = Space.xl, end = Space.xl, bottom = Space.xl),
        verticalArrangement = Arrangement.spacedBy(Space.l),
    ) {
        Text("用量", style = MaterialTheme.typography.titleMedium, color = p.text)
        if (s.context_tokens > 0) {
            Section("上下文") {
                Text(contextLine(s), style = MaterialTheme.typography.bodyMedium, color = p.text)
                if (s.context_window > 0) {
                    val f = contextFraction(s.context_tokens, s.context_window)
                    LinearProgressIndicator(progress = { f }, Modifier.fillMaxWidth(), color = contextTone(f), trackColor = p.separator)
                }
            }
        }
        Section("${agentLabel(s.agent)} 的额度") {
            if (quotas.isEmpty()) Text(noQuota(s.agent), style = MaterialTheme.typography.bodyMedium, color = p.textSecondary)
            for (q in quotas.sortedBy { it.window_minutes }) QuotaRow(q)
            quotas.firstOrNull()?.plan?.takeIf { it.isNotBlank() }?.let {
                Text("套餐：$it", style = MaterialTheme.typography.labelSmall, color = p.textTertiary)
            }
        }
        Section("这个会话") {
            if (s.model.isNotBlank()) Fact("模型", modelName(s.model))
            if (s.effort.isNotBlank()) Fact("思考强度", effortName(s.effort))
            permission(s.agent, s.permission_mode)?.let { Fact("权限", it.name) }
            Fact("压缩", if (s.compactions == 0) "还没压缩过" else "${s.compactions} 次")
            if (s.cost_usd > 0) Fact("花费", String.format(Locale.US, "$%.2f", s.cost_usd))
        }
    }
}

@Composable
private fun Section(title: String, content: @Composable () -> Unit) {
    Column(verticalArrangement = Arrangement.spacedBy(Space.s)) {
        Text(title, style = MaterialTheme.typography.labelMedium, color = palette.textSecondary)
        content()
    }
}

@Composable
private fun Fact(name: String, value: String) {
    Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
        Text(name, style = MaterialTheme.typography.bodyMedium, color = palette.text)
        Spacer(Modifier.weight(1f))
        Text(value, style = MaterialTheme.typography.bodyMedium, color = palette.textSecondary)
    }
}

/** One limit: how much is used, and when it starts over. */
@Composable
private fun QuotaRow(q: Quota) {
    val p = palette
    var now by remember { mutableLongStateOf(System.currentTimeMillis()) }
    LaunchedEffect(q) {
        while (true) {
            now = System.currentTimeMillis()
            delay(30_000)
        }
    }
    val over = q.resets_at_ms > 0 && q.resets_at_ms <= now
    val used = if (over) 0.0 else q.used_percent
    val tone = quotaTone(used)
    Column(verticalArrangement = Arrangement.spacedBy(Space.xs)) {
        Row(Modifier.fillMaxWidth()) {
            Text(quotaWindow(q.window_minutes), style = MaterialTheme.typography.bodyMedium, color = p.text)
            Spacer(Modifier.weight(1f))
            Text("用了 ${used.roundToInt()}%", style = MaterialTheme.typography.bodyMedium, color = tone ?: p.text)
        }
        LinearProgressIndicator(
            progress = { (used / 100).toFloat().coerceIn(0f, 1f) }, Modifier.fillMaxWidth(),
            color = tone ?: p.textSecondary, trackColor = p.separator,
        )
        Text(
            (if (over) "已经重置" else resetText(q.resets_at_ms, now)) +
                if (!over && now - q.updated_at_ms > 120_000) " · 数据是${ago(q.updated_at_ms, now)}的" else "",
            style = MaterialTheme.typography.labelSmall, color = p.textSecondary,
        )
    }
}

@Composable
private fun quotaTone(percent: Double): Color? = when {
    percent >= 95 -> StatePalette.needsYou.text()
    percent >= 80 -> StatePalette.working.text()
    else -> null
}

/** The context compacted: a quiet line across the turn, with what it took. */
@Composable
fun CompactionLine(c: Compaction?) {
    val p = palette
    Row(Modifier.fillMaxWidth().padding(vertical = Space.xs), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Space.s)) {
        HorizontalDivider(Modifier.weight(1f), color = p.separator)
        Icon(Icons.Rounded.Compress, null, tint = p.textTertiary, modifier = Modifier.size(14.dp))
        Text(compactionText(c), style = MaterialTheme.typography.labelSmall, color = p.textSecondary, maxLines = 1)
        HorizontalDivider(Modifier.weight(1f), color = p.separator)
    }
}

// --- Words

/** "Opus 5.5 · 超高". */
fun modelLine(s: SessionSummary): String =
    if (s.effort.isBlank()) modelName(s.model) else "${modelName(s.model)} · ${effortName(s.effort)}"

/**
 * Claude's model ids as people say them, "claude-opus-5-5[1m]" as
 * "Opus 5.5 · 1M"; other agents' as they are.
 */
fun modelName(model: String): String {
    var m = model
    val long = m.lowercase().endsWith("[1m]")
    if (long) m = m.dropLast(4)
    if (m.startsWith("claude-")) {
        val parts = m.removePrefix("claude-").split("-")
        // Numbers make the version; a date at the end does not count.
        val version = parts.filter { it.length < 8 && it.all(Char::isDigit) }.joinToString(".")
        parts.firstOrNull { !it.all(Char::isDigit) }?.let { family ->
            m = family.replaceFirstChar { it.uppercase() } + if (version.isEmpty()) "" else " $version"
        }
    }
    return if (long) "$m · 1M" else m
}

fun effortName(e: String): String = when (e) {
    "off" -> "不思考"
    "minimal" -> "最低"
    "low" -> "低"
    "medium" -> "中"
    "high" -> "高"
    "xhigh" -> "超高"
    "max" -> "最高"
    else -> e
}

/** A permission mode in words; [loud] if it lets everything through. */
data class Permission(val name: String, val short: String, val icon: ImageVector, val loud: Boolean = false)

fun permission(agent: String, mode: String): Permission? {
    if (mode.isBlank()) return null
    if (agent == "codex") {
        return when (mode.substringAfter(':', "")) {
            "read-only" -> Permission("只读", "只读", Icons.Rounded.Visibility)
            "workspace-write" -> Permission("工作区内自动", "自动", Icons.Rounded.FolderOpen)
            "danger-full-access" -> Permission("全部放行", "全放行", Icons.Rounded.GppMaybe, loud = true)
            else -> Permission(mode, mode, Icons.Rounded.Shield)
        }
    }
    return when (mode) {
        "default" -> Permission("每次都问", "每次问", Icons.Rounded.PanTool)
        "acceptEdits" -> Permission("自动改文件", "改文件", Icons.Rounded.EditNote)
        "plan" -> Permission("计划模式", "计划", Icons.Rounded.Checklist)
        "auto" -> Permission("自动", "自动", Icons.Rounded.AutoAwesome)
        "dontAsk" -> Permission("不问，没放行的拒绝", "不问", Icons.Rounded.DoNotTouch)
        "bypassPermissions" -> Permission("全部放行", "全放行", Icons.Rounded.GppMaybe, loud = true)
        else -> Permission(mode, mode, Icons.Rounded.Shield)
    }
}

/** "9000", "1.5 万", "63 万". */
fun tokens(n: Long): String {
    if (n < 10_000) return "$n"
    val w = n / 10_000.0
    return if (w < 10) String.format(Locale.US, "%.1f 万", w) else "${w.roundToInt()} 万"
}

fun contextFraction(used: Long, window: Long): Float =
    if (window > 0) (used.toDouble() / window).coerceAtMost(1.0).toFloat() else 0f

private fun percent(f: Float) = (f * 100).roundToInt()

/** "用了 45% · 9 万 / 20 万". */
fun contextLine(s: SessionSummary): String =
    if (s.context_window <= 0) tokens(s.context_tokens)
    else "用了 ${percent(contextFraction(s.context_tokens, s.context_window))}% · ${tokens(s.context_tokens)} / ${tokens(s.context_window)}"

/** "5 小时窗口", "本周". */
fun quotaWindow(minutes: Int): String = when {
    minutes == 10080 -> "本周"
    minutes == 1440 -> "今天"
    minutes < 1440 -> "${maxOf(1, minutes / 60)} 小时窗口"
    else -> "${minutes / 1440} 天窗口"
}

/** "1 小时 20 分后重置" within a day, else "周三 14:00 重置". */
fun resetText(ms: Long, now: Long = System.currentTimeMillis()): String {
    if (ms <= 0) return ""
    val left = ms - now
    if (left < 86_400_000) {
        val h = left / 3_600_000
        val m = left % 3_600_000 / 60_000
        return if (h > 0) "$h 小时 $m 分后重置" else "${maxOf(1, m)} 分钟后重置"
    }
    return SimpleDateFormat("EEE HH:mm", Locale.CHINA).format(Date(ms)) + " 重置"
}

fun noQuota(agent: String): String = when (agent) {
    "pi" -> "Pi 没有额度，按用量计费"
    "claude" -> "Claude 的额度不在对话记录里，还看不到"
    else -> "这台电脑上还没有它的额度，下次回答以后会有"
}

/** "上下文已压缩（手动）· 42 万 → 1.1 万 · 1 分 55 秒". */
fun compactionText(c: Compaction?): String {
    if (c == null) return "上下文已压缩"
    var s = "上下文已压缩（${if (c.manual) "手动" else "自动"}）"
    if (c.tokens_before > 0 && c.tokens_after > 0) s += " · ${tokens(c.tokens_before)} → ${tokens(c.tokens_after)}"
    else if (c.tokens_before > 0) s += " · 压缩前 ${tokens(c.tokens_before)}"
    if (c.duration_ms >= 1000) s += " · ${duration(c.duration_ms)}"
    return s
}

/** The machine's limits at a glance: each agent's fullest window, "Codex 本周 32%". */
fun quotaGlance(quotas: List<Quota>, now: Long = System.currentTimeMillis()): String =
    listOf("claude", "codex", "pi").mapNotNull { agent ->
        quotas.filter { it.agent == agent && (it.resets_at_ms == 0L || it.resets_at_ms > now) }
            .maxByOrNull { it.used_percent }
            ?.let { "${agentLabel(agent)} ${quotaWindow(it.window_minutes).removeSuffix("窗口")} ${it.used_percent.roundToInt()}%" }
    }.joinToString(" · ")
