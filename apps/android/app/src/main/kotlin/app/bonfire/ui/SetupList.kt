package app.bonfire.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.rounded.Check
import androidx.compose.material.icons.rounded.Close
import androidx.compose.material.icons.rounded.Remove
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import app.bonfire.data.HubState
import app.bonfire.data.SetupItem
import app.bonfire.data.items
import app.bonfire.ui.theme.Mono
import app.bonfire.ui.theme.Space
import app.bonfire.ui.theme.palette
import bonfire.v1.SetupCheck

/*
 * How ready a computer is (docs/protocol.md §5.8): herdr and each agent,
 * ✓ or ✗, and for each ✗ a line on how to fix it.
 */

/** The native environment's setup check of a machine; null when its bonfire does not say (older ones). */
fun setupOf(h: HubState?, machineId: String): SetupCheck? = h?.fleet?.envs?.get("$machineId/native")?.setup

/** The checklist on its card; while there is none yet, a spinner and "正在检查…". */
@Composable
fun SetupList(check: SetupCheck?, modifier: Modifier = Modifier) {
    val p = palette
    Column(modifier.fillMaxWidth().cardSlice(true, true, p.card)) {
        if (check == null) {
            Row(Modifier.padding(horizontal = RowPadH, vertical = Space.l), verticalAlignment = Alignment.CenterVertically) {
                CircularProgressIndicator(Modifier.size(16.dp), strokeWidth = 2.dp, color = p.textSecondary)
                Spacer(Modifier.width(Space.l))
                Text("正在检查这台电脑…", style = MaterialTheme.typography.bodyMedium, color = p.textSecondary)
            }
            return@Column
        }
        check.items().forEachIndexed { i, item ->
            if (i > 0) Hairline(start = RowPadH + 32.dp)
            SetupRow(item)
        }
    }
}

@Composable
private fun SetupRow(item: SetupItem) {
    val p = palette
    val (icon, tint, word) = when {
        item.ok -> Triple(Icons.Rounded.Check, p.text, "好了")
        item.problem -> Triple(Icons.Rounded.Close, p.danger, "没就绪")
        else -> Triple(Icons.Rounded.Remove, p.textTertiary, "没装")
    }
    Row(
        Modifier.fillMaxWidth().padding(horizontal = RowPadH, vertical = Space.l)
            .clearAndSetSemantics { contentDescription = listOf(item.name, word, item.detail, item.fix).filter { it.isNotBlank() }.joinToString("，") },
        verticalAlignment = Alignment.Top,
    ) {
        Icon(icon, null, tint = tint, modifier = Modifier.size(20.dp))
        Spacer(Modifier.width(Space.l))
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(Space.xxs)) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Text(item.name, style = MaterialTheme.typography.bodyLarge, color = if (item.ok || item.problem) p.text else p.textSecondary, modifier = Modifier.weight(1f))
                Text(item.detail, style = MaterialTheme.typography.labelSmall, color = p.textSecondary, maxLines = 1)
            }
            if (item.fix.isNotEmpty()) Text(item.fix, style = MaterialTheme.typography.bodySmall, color = p.textSecondary)
        }
    }
}

/** A computer's checklist on a page of its own, from its page's "2 项没就绪 ›". */
@Composable
fun SetupPage(live: List<HubState>, hubId: String, machineId: String, onBack: () -> Unit) {
    val p = palette
    val h = live.firstOrNull { it.account.hubId == hubId }
    val m = h?.fleet?.machines?.get(machineId)
    val check = setupOf(h, machineId)
    val now = rememberNow()
    Column(Modifier.fillMaxSize().background(p.page)) {
        PageHeader("就绪情况", onBack, subtitle = { m?.let { Text(it.name, style = MaterialTheme.typography.labelSmall, color = p.textSecondary) } })
        LazyColumn(
            Modifier.widthIn(max = 720.dp).fillMaxSize(),
            contentPadding = PaddingValues(start = Space.xl, end = Space.xl, top = Space.s, bottom = Space.xxxl),
            verticalArrangement = Arrangement.spacedBy(Space.l),
        ) {
            if (h == null || m == null) {
                item("gone") {
                    Text("没有这台电脑", style = MaterialTheme.typography.bodyMedium, color = p.textSecondary,
                        modifier = Modifier.fillMaxWidth().padding(vertical = Space.xxl), textAlign = TextAlign.Center)
                }
                return@LazyColumn
            }
            item("list") { SetupList(check) }
            if (check != null && check.checked_at_ms > 0) {
                item("when") {
                    Text(
                        "${ago(check.checked_at_ms, now)}查的，电脑每小时查一次；改好以后在电脑上运行 bonfire doctor 马上再查",
                        style = MaterialTheme.typography.bodySmall, color = p.textSecondary, modifier = Modifier.padding(horizontal = Space.xs),
                    )
                }
            }
            if (check != null && check.notes.isNotEmpty()) {
                item("notes") {
                    Column(Modifier.padding(horizontal = Space.xs), verticalArrangement = Arrangement.spacedBy(Space.xs)) {
                        Text("bonfire doctor 的原话", style = MaterialTheme.typography.labelMedium, color = p.textSecondary)
                        SelectionContainer {
                            Text(check.notes.joinToString("\n"), style = Mono.copy(fontSize = MaterialTheme.typography.labelSmall.fontSize), color = p.textSecondary)
                        }
                    }
                }
            }
            item("end") { Spacer(Modifier.navigationBarsPadding()) }
        }
    }
}
