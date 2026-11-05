package app.bonfire.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.IntrinsicSize
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.rounded.Check
import androidx.compose.material3.Icon
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.SecondaryTabRow
import androidx.compose.material3.Tab
import androidx.compose.material3.TabRowDefaults
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.role
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import app.bonfire.data.hasEdits
import app.bonfire.data.todoProgress
import app.bonfire.ui.theme.Radius
import app.bonfire.ui.theme.Space
import app.bonfire.ui.theme.meterColor
import app.bonfire.ui.theme.palette
import bonfire.v1.SessionSummary
import bonfire.v1.TodoItem
import bonfire.v1.TodoStatus

/*
 * The session page's gauges and tabs (docs/layout.md §10.3): context,
 * plan, edits and cost under the title; the conversation, the plan and the
 * edits below them.
 */

/** The session page's tabs. 计划 only where the agent keeps a list; 改动 where the environment shows files. */
enum class SessionTab(val title: String) { CHAT("对话"), PLAN("计划"), EDITS("改动") }

/** The tabs a session has: none to pick from when only the conversation is left. */
fun sessionTabs(s: SessionSummary?, files: Boolean): List<SessionTab> = buildList {
    add(SessionTab.CHAT)
    if (s?.todos?.isNotEmpty() == true) add(SessionTab.PLAN)
    if (files) add(SessionTab.EDITS)
}

/**
 * Up to four gauges side by side, each only when it has something to say:
 * context (opens the usage), plan and edits (to their tabs), cost (opens
 * the usage). Nothing at all when none has (docs/ui-guidelines.md 11.1).
 * Two a row at accessibility text sizes (3.5).
 */
@Composable
fun SessionGauges(
    s: SessionSummary, modifier: Modifier = Modifier,
    onContext: (() -> Unit)?, onPlan: (() -> Unit)?, onEdits: (() -> Unit)?,
) {
    val p = palette
    val ctx = if (s.context_window > 0) contextFraction(s.context_tokens, s.context_window) else null
    val todo = s.todoProgress()
    val cells = buildList<@Composable (Modifier) -> Unit> {
        if (ctx != null) add { m ->
            Gauge("上下文", "${(ctx * 100).toInt()}%", m, onContext, "看上下文用量") { Meter(ctx, meterColor(ctx)) }
        }
        if (todo != null) add { m ->
            Gauge("计划", todo.toString(), m, onPlan, "看计划") { Meter(todo.fraction, p.textSecondary) }
        }
        if (s.hasEdits) add { m ->
            Gauge("改动", if (s.edited_files > 0) "${s.edited_files} 个文件" else "", m, onEdits, "看改动") {
                if (s.lines_added > 0 || s.lines_removed > 0) EditCount(s.edited_files, s.lines_added, s.lines_removed)
            }
        }
        if (s.cost_usd > 0) add { m -> Gauge("费用", money(s.cost_usd), m, onContext, "看用量和费用") {} }
    }
    if (cells.isEmpty()) return
    val perRow = if (largeText()) 2 else 4
    // Equal widths, the same height in a row; rows of two at accessibility sizes.
    Column(modifier.fillMaxWidth().padding(horizontal = Space.l), verticalArrangement = Arrangement.spacedBy(Space.m)) {
        for (row in cells.chunked(perRow)) {
            Row(Modifier.fillMaxWidth().height(IntrinsicSize.Min), horizontalArrangement = Arrangement.spacedBy(Space.m)) {
                for (c in row) c(Modifier.weight(1f).fillMaxHeight())
                if (cells.size > perRow) repeat(perRow - row.size) { Spacer(Modifier.weight(1f)) }
            }
        }
    }
}

/** One gauge: a small name, a value, and a bar or the edits under it; tappable where it leads somewhere. */
@Composable
private fun Gauge(name: String, value: String, modifier: Modifier, onClick: (() -> Unit)?, clickLabel: String, under: @Composable () -> Unit) {
    val p = palette
    Column(
        modifier.heightIn(min = 48.dp).clip(RoundedCornerShape(Radius.control)).background(p.card)
            .then(if (onClick != null) Modifier.clickable(onClickLabel = clickLabel, role = Role.Button, onClick = onClick) else Modifier)
            .semantics(mergeDescendants = true) {}
            .padding(horizontal = Space.m, vertical = Space.s),
        verticalArrangement = Arrangement.spacedBy(Space.xxs),
    ) {
        Text(name, style = MaterialTheme.typography.labelSmall, color = p.textSecondary, maxLines = 1)
        if (value.isNotEmpty()) Text(value, style = MaterialTheme.typography.labelLarge, color = p.text, maxLines = 1, overflow = TextOverflow.Ellipsis)
        under()
    }
}

@Composable
private fun Meter(f: Float, color: androidx.compose.ui.graphics.Color) {
    LinearProgressIndicator(
        progress = { f }, Modifier.fillMaxWidth().padding(top = Space.xxs).heightIn(max = 3.dp), color = color, trackColor = palette.separator,
        gapSize = 0.dp, drawStopIndicator = {},
    )
}

/** The tabs under the gauges; nothing when the conversation is the only one. */
@Composable
fun SessionTabs(tabs: List<SessionTab>, selected: SessionTab, onSelect: (SessionTab) -> Unit, modifier: Modifier = Modifier) {
    if (tabs.size < 2) return
    val p = palette
    SecondaryTabRow(
        selectedTabIndex = tabs.indexOf(selected).coerceAtLeast(0), modifier = modifier,
        containerColor = p.page, contentColor = p.text,
        indicator = {
            TabRowDefaults.SecondaryIndicator(Modifier.tabIndicatorOffset(tabs.indexOf(selected).coerceAtLeast(0)), color = p.ink)
        },
        divider = { Box(Modifier.fillMaxWidth().heightIn(max = 0.5.dp).background(p.separator)) },
    ) {
        for (t in tabs) {
            Tab(
                selected = t == selected, onClick = { onSelect(t) },
                text = { Text(t.title, maxLines = 1) }, selectedContentColor = p.text, unselectedContentColor = p.textSecondary,
            )
        }
    }
}

/**
 * The agent's to-do list in its order: done ones ticked and quiet, the one
 * under way on a card, the rest with an empty ring. [header] adds the count
 * and bar on top (the side column; the gauges say it on the tab).
 */
@Composable
fun PlanList(todos: List<TodoItem>, modifier: Modifier = Modifier, header: Boolean = false, scrolls: Boolean = true) {
    val p = palette
    val content: @Composable (Int, TodoItem) -> Unit = { _, t ->
        val doing = t.status == TodoStatus.TODO_STATUS_IN_PROGRESS
        val done = t.status == TodoStatus.TODO_STATUS_DONE
        Row(
            Modifier.fillMaxWidth().clip(RoundedCornerShape(Radius.control)).background(if (doing) p.card else androidx.compose.ui.graphics.Color.Transparent)
                .semantics(mergeDescendants = true) { stateDescription = if (done) "做完" else if (doing) "在做" else "待做" }
                .padding(horizontal = Space.m, vertical = Space.m),
            verticalAlignment = Alignment.Top, horizontalArrangement = Arrangement.spacedBy(Space.m),
        ) {
            Box(Modifier.padding(top = 2.dp).size(18.dp), contentAlignment = Alignment.Center) {
                when {
                    done -> Icon(Icons.Rounded.Check, null, tint = p.textTertiary, modifier = Modifier.size(16.dp))
                    doing -> Box(Modifier.size(10.dp).clip(CircleShape).background(p.ink))
                    else -> Box(Modifier.size(12.dp).clip(CircleShape).background(p.separator))
                }
            }
            Text(
                t.text, style = MaterialTheme.typography.bodyMedium, color = if (done) p.textSecondary else p.text,
                modifier = Modifier.weight(1f),
            )
        }
    }
    val progress = TodoHeader(todos)
    if (scrolls) {
        LazyColumn(modifier.fillMaxSize(), contentPadding = PaddingValues(horizontal = Space.l, vertical = Space.m)) {
            if (header) item { progress() }
            itemsIndexed(todos) { i, t -> content(i, t) }
        }
    } else {
        Column(modifier.padding(horizontal = Space.l, vertical = Space.m)) {
            if (header) progress()
            todos.forEachIndexed { i, t -> content(i, t) }
        }
    }
}

/** "计划 3/6" and its bar. */
private fun TodoHeader(todos: List<TodoItem>): @Composable () -> Unit = {
    val p = palette
    val done = todos.count { it.status == TodoStatus.TODO_STATUS_DONE }
    Column(
        Modifier.fillMaxWidth().padding(horizontal = Space.xs, vertical = Space.s).clearAndSetSemantics { contentDescription = "计划 $done/${todos.size}" },
        verticalArrangement = Arrangement.spacedBy(Space.s),
    ) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Text("计划", style = MaterialTheme.typography.labelMedium, color = p.textSecondary, modifier = Modifier.weight(1f))
            Text("$done/${todos.size}", style = MaterialTheme.typography.labelMedium, color = p.textSecondary)
        }
        TodoBar(if (todos.isEmpty()) 0f else done.toFloat() / todos.size, Modifier.fillMaxWidth())
    }
}
