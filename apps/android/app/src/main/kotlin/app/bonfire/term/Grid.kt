package app.bonfire.term

/**
 * A terminal grid fed with herdr's frames (docs/architecture.md §5.5).
 *
 * herdr redraws its own grid, so frames use only a few sequences: cursor
 * position (CSI H), SGR, clear screen (CSI 2J), synchronized output and
 * cursor visibility (CSI ? 2026/25 h/l), cursor shape (CSI SP q), and OSC
 * 8 links and OSC 52 clipboard writes. Autowrap is off: text past the last
 * column is dropped. Anything else is skipped.
 */
class Grid(cols: Int, rows: Int) {
    var cols = cols
        private set
    var rows = rows
        private set

    /** One cell's text ("" for the right half of a wide character). */
    private var text = Array(cols * rows) { " " }
    private var style = IntArray(cols * rows)
    private var link = arrayOfNulls<String>(cols * rows)

    var cursorRow = 0
        private set
    var cursorCol = 0
        private set
    var cursorVisible = false
        private set

    /** Styles in use; a cell holds an index into this list. */
    private val styles = mutableListOf(Style())
    private val styleIndex = hashMapOf(Style() to 0)

    private var pen = Style()
    private var penId = 0
    private var penLink: String? = null

    fun resize(c: Int, r: Int) {
        if (c == cols && r == rows) return
        cols = c
        rows = r
        text = Array(c * r) { " " }
        style = IntArray(c * r)
        link = arrayOfNulls(c * r)
        cursorRow = 0
        cursorCol = 0
    }

    fun text(row: Int, col: Int): String = text[row * cols + col]
    fun style(row: Int, col: Int): Style = styles[style[row * cols + col]]
    fun link(row: Int, col: Int): String? = link[row * cols + col]

    /** A row as plain text, wide characters once. */
    fun rowText(row: Int): String = buildString { for (c in 0 until cols) append(text[row * cols + c]) }

    private fun clear() {
        text.fill(" ")
        style.fill(0)
        link.fill(null)
    }

    fun feed(data: String) {
        var i = 0
        val n = data.length
        while (i < n) {
            val ch = data[i]
            when {
                ch == '\u001b' && i + 1 < n && data[i + 1] == '[' -> i = csi(data, i + 2)
                ch == '\u001b' && i + 1 < n && data[i + 1] == ']' -> i = osc(data, i + 2)
                ch == '\u001b' -> i += 2
                ch == '\r' -> { cursorCol = 0; i++ }
                ch == '\n' -> { if (cursorRow < rows - 1) cursorRow++; i++ }
                ch < ' ' -> i++
                else -> {
                    // One grapheme: a code point plus any zero-width ones.
                    var end = i + Character.charCount(data.codePointAt(i))
                    while (end < n && data[end] != '\u001b' && CharWidth.of(data.codePointAt(end)) == 0) {
                        end += Character.charCount(data.codePointAt(end))
                    }
                    put(data.substring(i, end), CharWidth.of(data.codePointAt(i)).coerceAtLeast(1))
                    i = end
                }
            }
        }
    }

    private fun put(s: String, width: Int) {
        if (cursorRow !in 0 until rows || cursorCol >= cols) return
        val at = cursorRow * cols + cursorCol
        text[at] = s
        style[at] = penId
        link[at] = penLink
        if (width == 2 && cursorCol + 1 < cols) {
            text[at + 1] = ""
            style[at + 1] = penId
            link[at + 1] = penLink
        }
        cursorCol += width
    }

    /** Parses a CSI sequence starting after "ESC [" and returns the next index. */
    private fun csi(s: String, start: Int): Int {
        var i = start
        val private = i < s.length && s[i] == '?'
        if (private) i++
        val paramStart = i
        while (i < s.length && (s[i] in '0'..'9' || s[i] == ';' || s[i] == ':')) i++
        val params = s.substring(paramStart, i)
        // Intermediate bytes (e.g. the space in "CSI 2 SP q").
        while (i < s.length && s[i] in ' '..'/') i++
        if (i >= s.length) return i
        val final = s[i]
        when {
            private && (final == 'h' || final == 'l') -> {
                if (params.split(';').contains("25")) cursorVisible = final == 'h'
            }
            final == 'H' || final == 'f' -> {
                val p = params.split(';')
                cursorRow = ((p.getOrNull(0)?.toIntOrNull() ?: 1) - 1).coerceIn(0, rows - 1)
                cursorCol = ((p.getOrNull(1)?.toIntOrNull() ?: 1) - 1).coerceIn(0, cols - 1)
            }
            final == 'J' && (params == "2" || params == "3") -> clear()
            final == 'K' -> eraseLine(params)
            final == 'm' -> sgr(params)
        }
        return i + 1
    }

    private fun eraseLine(params: String) {
        val from = if (params == "1" || params == "2") 0 else cursorCol
        val to = if (params == "1") cursorCol else cols - 1
        for (c in from..to.coerceAtMost(cols - 1)) {
            val at = cursorRow * cols + c
            text[at] = " "
            style[at] = penId
            link[at] = null
        }
    }

    /** Parses an OSC sequence after "ESC ]", up to BEL or ST. */
    private fun osc(s: String, start: Int): Int {
        var i = start
        while (i < s.length) {
            if (s[i] == '\u0007') break
            if (s[i] == '\u001b' && i + 1 < s.length && s[i + 1] == '\\') break
            i++
        }
        val body = s.substring(start, i)
        if (body.startsWith("8;")) {
            val uri = body.substringAfter(';').substringAfter(';')
            penLink = uri.ifEmpty { null }
        }
        return if (i < s.length && s[i] == '\u001b') i + 2 else i + 1
    }

    private fun sgr(params: String) {
        val p = if (params.isEmpty()) listOf("0") else params.split(';')
        var s = pen
        var k = 0
        while (k < p.size) {
            val part = p[k]
            // "4:3" and the like: underline styles.
            val code = part.substringBefore(':').toIntOrNull() ?: 0
            when (code) {
                0 -> s = Style()
                1 -> s = s.copy(bold = true)
                2 -> s = s.copy(dim = true)
                3 -> s = s.copy(italic = true)
                4 -> s = s.copy(underline = part.substringAfter(':', "1") != "0")
                7 -> s = s.copy(inverse = true)
                8 -> s = s.copy(hidden = true)
                9 -> s = s.copy(strike = true)
                22 -> s = s.copy(bold = false, dim = false)
                23 -> s = s.copy(italic = false)
                24 -> s = s.copy(underline = false)
                27 -> s = s.copy(inverse = false)
                in 30..37 -> s = s.copy(fg = Color.indexed(code - 30))
                in 90..97 -> s = s.copy(fg = Color.indexed(code - 90 + 8))
                39 -> s = s.copy(fg = Color.DEFAULT)
                in 40..47 -> s = s.copy(bg = Color.indexed(code - 40))
                in 100..107 -> s = s.copy(bg = Color.indexed(code - 100 + 8))
                49 -> s = s.copy(bg = Color.DEFAULT)
                38, 48 -> {
                    val mode = p.getOrNull(k + 1)?.toIntOrNull()
                    val c = when (mode) {
                        5 -> p.getOrNull(k + 2)?.toIntOrNull()?.let { Color.indexed(it) }.also { k += 2 }
                        2 -> {
                            val r = p.getOrNull(k + 2)?.toIntOrNull() ?: 0
                            val g = p.getOrNull(k + 3)?.toIntOrNull() ?: 0
                            val b = p.getOrNull(k + 4)?.toIntOrNull() ?: 0
                            k += 4
                            Color.rgb(r, g, b)
                        }
                        else -> null
                    }
                    if (c != null) s = if (code == 38) s.copy(fg = c) else s.copy(bg = c)
                }
            }
            k++
        }
        pen = s
        penId = styleIndex.getOrPut(s) { styles.add(s); styles.size - 1 }
    }
}

/** A cell's look. Colours are [Color] values. */
data class Style(
    val fg: Int = Color.DEFAULT,
    val bg: Int = Color.DEFAULT,
    val bold: Boolean = false,
    val dim: Boolean = false,
    val italic: Boolean = false,
    val underline: Boolean = false,
    val inverse: Boolean = false,
    val hidden: Boolean = false,
    val strike: Boolean = false,
)

/**
 * Terminal colours packed in an Int: DEFAULT, an xterm palette index
 * (0–255), or 0xRRGGBB with the RGB flag.
 */
object Color {
    const val DEFAULT = -1
    private const val RGB = 0x1000000

    fun indexed(i: Int): Int = i.coerceIn(0, 255)
    fun rgb(r: Int, g: Int, b: Int): Int = RGB or (r.coerceIn(0, 255) shl 16) or (g.coerceIn(0, 255) shl 8) or b.coerceIn(0, 255)

    /** 0xRRGGBB for a palette or RGB colour; null for DEFAULT. */
    fun toRgb(c: Int): Int? = when {
        c == DEFAULT -> null
        c and RGB != 0 -> c and 0xFFFFFF
        else -> palette(c)
    }

    private val base16 = intArrayOf(
        0x000000, 0xCD3131, 0x0DBC79, 0xE5E510, 0x2472C8, 0xBC3FBC, 0x11A8CD, 0xE5E5E5,
        0x666666, 0xF14C4C, 0x23D18B, 0xF5F543, 0x3B8EEA, 0xD670D6, 0x29B8DB, 0xFFFFFF,
    )

    private fun palette(i: Int): Int = when {
        i < 16 -> base16[i]
        i < 232 -> {
            val n = i - 16
            val steps = intArrayOf(0, 95, 135, 175, 215, 255)
            (steps[n / 36] shl 16) or (steps[n / 6 % 6] shl 8) or steps[n % 6]
        }
        else -> {
            val v = 8 + (i - 232) * 10
            (v shl 16) or (v shl 8) or v
        }
    }
}
