package app.bonfire.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.MaterialTheme
import androidx.compose.runtime.Composable
import androidx.compose.runtime.remember
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.takeOrElse
import androidx.compose.ui.layout.AlignmentLine
import androidx.compose.ui.layout.FirstBaseline
import androidx.compose.ui.layout.Layout
import androidx.compose.ui.layout.Placeable
import androidx.compose.ui.layout.layoutId
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Constraints
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.em
import app.bonfire.ui.theme.Mono
import app.bonfire.ui.theme.Radius
import app.bonfire.ui.theme.Space
import app.bonfire.ui.theme.palette
import com.mikepenz.markdown.annotator.annotatorSettings
import com.mikepenz.markdown.compose.components.markdownComponents
import com.mikepenz.markdown.compose.elements.MarkdownCodeBlock
import com.mikepenz.markdown.compose.elements.MarkdownCodeFence
import com.mikepenz.markdown.compose.elements.MarkdownTableBasicText
import com.mikepenz.markdown.m3.Markdown
import com.mikepenz.markdown.m3.markdownColor
import com.mikepenz.markdown.m3.markdownTypography
import org.intellij.markdown.ast.ASTNode
import org.intellij.markdown.flavours.gfm.GFMElementTypes
import org.intellij.markdown.flavours.gfm.GFMTokenTypes

/**
 * An answer or plan in Markdown, on the app's type scale: headings stay
 * near the body size (the library's defaults are display sizes), inline
 * code is the body in monospace on a light well, code blocks are ours
 * ([CodeBlock]).
 */
@Composable
fun MarkdownText(text: String, modifier: Modifier = Modifier, small: Boolean = false, color: Color = Color.Unspecified) {
    val t = MaterialTheme.typography
    val body = if (small) t.bodyMedium else t.bodyLarge
    val p = palette
    Markdown(
        content = CjkEmphasis.fix(text),
        modifier = modifier,
        typography = markdownTypography(
            h1 = t.titleLarge, h2 = t.titleMedium, h3 = t.titleSmall,
            h4 = t.titleSmall, h5 = t.titleSmall, h6 = t.titleSmall,
            text = body, paragraph = body, ordered = body, bullet = body, list = body, quote = body.copy(color = p.textSecondary),
            code = Mono, inlineCode = body.copy(fontFamily = FontFamily.Monospace, fontSize = 0.9.em),
            table = body,
        ),
        colors = markdownColor(text = color.takeOrElse { p.text }, codeBackground = p.well, inlineCodeBackground = p.well, dividerColor = p.separator),
        components = markdownComponents(
            codeFence = { m -> MarkdownCodeFence(m.content, m.node, m.typography.code) { code, language, _ -> CodeBlock(code, language) } },
            codeBlock = { m -> MarkdownCodeBlock(m.content, m.node, m.typography.code) { code, language, _ -> CodeBlock(code, language) } },
            table = { m -> Table(m.content, m.node, m.typography.table) },
        ),
    )
}

/**
 * A table: columns as wide as their text, the text wrapping in its cells
 * when the table must fit the screen, every row as tall as its tallest
 * cell. Only a table too wide even with its wide columns narrowed scrolls
 * sideways. The library's own gives every column the same width and cuts
 * each cell to one line.
 */
@Composable
private fun Table(content: String, node: ASTNode, style: TextStyle) {
    val rows = remember(node) {
        node.children.filter { it.type == GFMElementTypes.HEADER || it.type == GFMElementTypes.ROW }
            .map { r -> r.children.filter { it.type == GFMTokenTypes.CELL } }
    }
    val columns = rows.maxOfOrNull { it.size } ?: 0
    if (columns == 0) return
    val p = palette
    val annotator = annotatorSettings()
    BoxWithConstraints(
        Modifier.fillMaxWidth().clip(RoundedCornerShape(Radius.control)).background(p.well).padding(Space.l),
    ) {
        val room = constraints.maxWidth
        TableGrid(room, columns, Modifier.horizontalScroll(rememberScrollState())) {
            rows.forEachIndexed { i, row ->
                for (c in 0 until columns) {
                    val cell = row.getOrNull(c)
                    if (cell == null) {
                        Spacer(Modifier)
                    } else {
                        MarkdownTableBasicText(
                            content, cell, if (i == 0) style.copy(fontWeight = FontWeight.SemiBold) else style,
                            Int.MAX_VALUE, TextOverflow.Clip, annotator,
                        )
                    }
                }
            }
            HorizontalDivider(Modifier.layoutId(RULE), color = p.separator)
        }
    }
}

private const val RULE = "rule"

/** Cells row by row, then the rule under the header; see [fitColumns]. */
@Composable
private fun TableGrid(room: Int, columns: Int, modifier: Modifier, content: @Composable () -> Unit) {
    Layout(content, modifier) { measurables, _ ->
        val cells = measurables.filter { it.layoutId != RULE }
        val gapX = 14.dp.roundToPx()
        val gapY = 7.dp.roundToPx()
        val ideal = IntArray(columns)
        cells.forEachIndexed { k, m -> ideal[k % columns] = maxOf(ideal[k % columns], m.maxIntrinsicWidth(Constraints.Infinity)) }
        val gaps = gapX * (columns - 1)
        val widths = fitColumns(
            ideal, if (room == Constraints.Infinity) Int.MAX_VALUE else room - gaps,
            TableMinColumn.roundToPx(), TableMaxColumn.roundToPx(),
        )
        val placed = cells.mapIndexed { k, m -> m.measure(Constraints(maxWidth = widths[k % columns])) }
        val rows = (cells.size + columns - 1) / columns
        // A row's cells share their first baseline: Latin and Chinese text
        // sit at different heights in their lines.
        fun baseline(pl: Placeable) = pl[FirstBaseline].takeIf { it != AlignmentLine.Unspecified } ?: 0
        val baselines = IntArray(rows)
        placed.forEachIndexed { k, pl -> baselines[k / columns] = maxOf(baselines[k / columns], baseline(pl)) }
        val heights = IntArray(rows)
        placed.forEachIndexed { k, pl ->
            val r = k / columns
            heights[r] = maxOf(heights[r], baselines[r] - baseline(pl) + pl.height)
        }
        val width = widths.sum() + gaps
        val rule = if (rows > 1) measurables.firstOrNull { it.layoutId == RULE }?.measure(Constraints.fixedWidth(width)) else null
        val height = heights.sum() + gapY * (rows - 1) + (rule?.let { it.height + gapY } ?: 0)
        layout(width, height) {
            var y = 0
            for (r in 0 until rows) {
                var x = 0
                for (c in 0 until columns) {
                    placed.getOrNull(r * columns + c)?.let { it.place(x, y + baselines[r] - baseline(it)) }
                    x += widths[c] + gapX
                }
                y += heights[r] + gapY
                if (r == 0 && rule != null) {
                    rule.place(0, y)
                    y += rule.height + gapY
                }
            }
        }
    }
}

private val TableMinColumn = 80.dp
private val TableMaxColumn = 240.dp

/**
 * Column widths for a table given [room]: as wide as their text when that
 * fits; else the narrow columns keep their width and the wide ones share
 * what is left equally. When that would take a column below [min], the
 * table scrolls instead, its columns up to [max] (the same as iOS).
 */
fun fitColumns(ideal: IntArray, room: Int, min: Int, max: Int): IntArray {
    if (ideal.sum() <= room) return ideal.copyOf()
    var left = room
    var wide = ideal.size
    var cap = 0
    for (w in ideal.sorted()) {
        cap = left / wide
        if (w > cap) break
        left -= w
        wide--
    }
    if (cap < min) return IntArray(ideal.size) { minOf(ideal[it], max) }
    return IntArray(ideal.size) { minOf(ideal[it], cap) }
}

/**
 * CommonMark doesn't end bold right after full-width punctuation when text
 * follows (`**注意：**这里`), nor start it right before punctuation that
 * follows text (`这是**「重点」**吗`), and agents writing Chinese do both all
 * the time. A hair space on the outer side of such a delimiter is whitespace
 * to the parser and all but invisible next to full-width punctuation. The
 * same idea as markdown-it's cjk-friendly plugin, without touching the
 * parser (docs/ui-polish.md §4, F1). iOS does the same.
 */
object CjkEmphasis {
    const val HAIR_SPACE = 0x200A

    /** List markers and quote marks in front of a line, which aren't emphasis. */
    private val container = Regex("""^\s*(>\s*)*([*+-]\s+|\d{1,9}[.)]\s+)?""")

    fun fix(text: String): String {
        if ('*' !in text) return text
        val out = mutableListOf<String>()
        // A paragraph's lines go through together, without their list and
        // quote marks: bold may run over a line break.
        val heads = mutableListOf<String>()
        val bodies = mutableListOf<String>()
        fun flush() {
            if (bodies.isEmpty()) return
            span(bodies.joinToString("\n")).split('\n').forEachIndexed { i, b -> out += heads[i] + b }
            heads.clear()
            bodies.clear()
        }
        var fenced = false
        for (l in text.split('\n')) {
            val fence = l.trimStart().startsWith("```")
            if (fence) fenced = !fenced
            if (fence || fenced || l.isBlank()) {
                flush()
                out += l
                continue
            }
            val head = container.find(l)?.value.orEmpty()
            val t = l.trimStart()
            // List items, quotes, headings and table rows start blocks of their own.
            if (head.isNotBlank() || t.startsWith("#") || t.startsWith("|")) flush()
            heads += head
            bodies += l.substring(head.length)
            if (t.startsWith("#") || t.startsWith("|")) flush()
        }
        flush()
        return out.joinToString("\n")
    }

    private fun span(text: String): String {
        val s = text.codePoints().toArray()
        val code = codeSpans(s)
        // Runs of `*` outside code.
        val runs = mutableListOf<IntRange>()
        var i = 0
        while (i < s.size) {
            if (s[i] == '*'.code && !code[i]) {
                var j = i
                while (j < s.size && s[j] == '*'.code) j++
                if (j - i <= 3) runs += i until j
                i = j
            } else i++
        }
        // Pair them as they nest: a run closes the latest open run of its length.
        val open = mutableListOf<IntRange>()
        val before = mutableSetOf<Int>()
        val after = mutableSetOf<Int>()
        fun at(k: Int) = s.getOrNull(k)
        for (r in runs) {
            val k = open.indexOfLast { it.count() == r.count() }
            if (k < 0) { open += r; continue }
            val o = open[k]
            while (open.size > k) open.removeAt(open.size - 1)
            val oa = at(o.first - 1); val ob = at(o.last + 1)
            val ca = at(r.first - 1); val cb = at(r.last + 1)
            // CommonMark's flanking rules, then the CJK cases they reject:
            // punctuation inside the delimiter, text right outside it.
            val opens = !isSpace(ob) && (!isPunct(ob) || isSpace(oa) || isPunct(oa))
            val closes = !isSpace(ca) && (!isPunct(ca) || isSpace(cb) || isPunct(cb))
            val fixOpen = !opens && isPunct(ob) && (isCjk(oa) || isCjk(ob))
            val fixClose = !closes && isPunct(ca) && (isCjk(ca) || isCjk(cb))
            if (!(opens || fixOpen) || !(closes || fixClose)) continue
            if (fixOpen) before += o.first
            if (fixClose) after += r.last + 1
        }
        if (before.isEmpty() && after.isEmpty()) return text
        val out = StringBuilder()
        s.forEachIndexed { k, c ->
            if (k in before || k in after) out.appendCodePoint(HAIR_SPACE)
            out.appendCodePoint(c)
        }
        return out.toString()
    }

    /** Which code points are inside inline code: a run of backticks up to the next run of the same length. */
    private fun codeSpans(s: IntArray): BooleanArray {
        val code = BooleanArray(s.size)
        var i = 0
        while (i < s.size) {
            if (s[i] != '`'.code) { i++; continue }
            var j = i
            while (j < s.size && s[j] == '`'.code) j++
            val n = j - i
            var k = j
            var end = -1
            while (k < s.size) {
                if (s[k] != '`'.code) { k++; continue }
                var m = k
                while (m < s.size && s[m] == '`'.code) m++
                if (m - k == n) { end = m; break }
                k = m
            }
            if (end < 0) { i = j; continue }
            for (x in i until end) code[x] = true
            i = end
        }
        return code
    }

    /** The start and end of a line count as whitespace. */
    private fun isSpace(c: Int?) = c == null || Character.isWhitespace(c) || Character.isSpaceChar(c)

    private fun isPunct(c: Int?) = c != null && when (Character.getType(c).toByte()) {
        Character.CONNECTOR_PUNCTUATION, Character.DASH_PUNCTUATION, Character.START_PUNCTUATION,
        Character.END_PUNCTUATION, Character.INITIAL_QUOTE_PUNCTUATION, Character.FINAL_QUOTE_PUNCTUATION,
        Character.OTHER_PUNCTUATION, Character.MATH_SYMBOL, Character.CURRENCY_SYMBOL,
        Character.MODIFIER_SYMBOL, Character.OTHER_SYMBOL -> true
        else -> false
    }

    /** Han, kana, hangul and the full-width punctuation that goes with them. */
    private fun isCjk(c: Int?) = c != null && (
        c in 0x1100..0x11FF || c in 0x2E80..0x2FFF || c in 0x3000..0x33FF || c in 0x3400..0x4DBF ||
            c in 0x4E00..0x9FFF || c in 0xA960..0xA97F || c in 0xAC00..0xD7FF || c in 0xF900..0xFAFF ||
            c in 0xFE30..0xFE4F || c in 0xFF00..0xFFEF || c in 0x20000..0x3FFFF
        )
}
