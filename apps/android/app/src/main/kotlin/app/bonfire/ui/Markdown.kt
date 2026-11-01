package app.bonfire.ui

import androidx.compose.material3.MaterialTheme
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.takeOrElse
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.unit.em
import app.bonfire.ui.theme.Mono
import app.bonfire.ui.theme.palette
import com.mikepenz.markdown.compose.components.markdownComponents
import com.mikepenz.markdown.compose.elements.MarkdownCodeBlock
import com.mikepenz.markdown.compose.elements.MarkdownCodeFence
import com.mikepenz.markdown.m3.Markdown
import com.mikepenz.markdown.m3.markdownColor
import com.mikepenz.markdown.m3.markdownTypography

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
        ),
    )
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
