package app.bonfire.term

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class GridTest {
    // A full frame as herdr writes it (render_ansi.rs), then changes.
    private val full = "\u001b[?2026h\u001b[?25l\u001b]8;;\u001b\\\u001b[2J\u001b[1;1H\u001b[0;39;49m> hi" +
        "\u001b[2;1H\u001b[0;1;31;49merr\u001b[0;39;49m ok\u001b[3;1H\u001b[0;38;5;208;48;2;10;20;30m中文\u001b[3;5Hx" +
        "\u001b[0m\u001b[?2026l\u001b[1;5H\u001b[?25h"

    @Test
    fun fullFrame() {
        val g = Grid(10, 3)
        g.feed(full)
        assertEquals("> hi      ", g.rowText(0))
        assertEquals("err ok    ", g.rowText(1))
        assertEquals("中文x     ", g.rowText(2))
        assertTrue(g.style(1, 0).bold)
        assertEquals(1, g.style(1, 0).fg)
        assertEquals(Color.DEFAULT, g.style(1, 4).fg)
        assertEquals(208, g.style(2, 0).fg)
        assertEquals(0x0A141E, Color.toRgb(g.style(2, 0).bg))
        assertEquals("", g.text(2, 1)) // right half of 中
        assertEquals(0, g.cursorRow)
        assertEquals(4, g.cursorCol)
        assertTrue(g.cursorVisible)
    }

    @Test
    fun changesAndLinks() {
        val g = Grid(10, 3)
        g.feed(full)
        g.feed("\u001b[?2026h\u001b[?25l\u001b[1;3H\u001b[0;4:3;39;49m\u001b]8;;https://example.com\u001b\\HI\u001b]8;;\u001b\\\u001b[0m\u001b[?2026l")
        assertEquals("> HI      ", g.rowText(0))
        assertTrue(g.style(0, 2).underline)
        assertEquals("https://example.com", g.link(0, 2))
        assertNull(g.link(0, 4))
        assertFalse(g.cursorVisible)
        // Autowrap is off: text past the edge is dropped.
        g.feed("\u001b[1;9Habcdef")
        assertEquals("> HI    ab", g.rowText(0))
        assertEquals("err ok    ", g.rowText(1))
    }

    @Test
    fun widths() {
        assertEquals(1, CharWidth.of('a'.code))
        assertEquals(2, CharWidth.of('中'.code))
        assertEquals(2, CharWidth.of(0x1F600))
        assertEquals(0, CharWidth.of(0x0301))
        assertEquals(1, CharWidth.of('─'.code))
    }
}
