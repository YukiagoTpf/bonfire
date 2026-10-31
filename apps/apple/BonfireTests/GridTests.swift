import Testing
@testable import Bonfire

struct GridTests {
    @Test func drawsTextAtTheCursor() {
        let g = Grid(cols: 10, rows: 3)
        g.feed("\u{1B}[2;3Hhi\u{1B}[1;1H\u{1B}[1;31mX")
        #expect(g.rowText(1) == "  hi      ")
        #expect(g.text(0, 0) == "X")
        #expect(g.style(0, 0).bold)
        #expect(g.style(0, 0).fg == TermColor.indexed(1))
    }

    @Test func wideCharactersTakeTwoCells() {
        let g = Grid(cols: 6, rows: 1)
        g.feed("中a")
        #expect(g.text(0, 0) == "中")
        #expect(g.text(0, 1) == "")
        #expect(g.text(0, 2) == "a")
        #expect(g.cursorCol == 3)
    }

    @Test func dropsTextPastTheEdge() {
        let g = Grid(cols: 3, rows: 1)
        g.feed("abcdef")
        #expect(g.rowText(0) == "abc")
    }

    @Test func trueColourCursorAndLinks() {
        let g = Grid(cols: 8, rows: 2)
        g.feed("\u{1B}[?25h\u{1B}[38;2;1;2;3m\u{1B}]8;;https://example.com\u{07}L\u{1B}]8;;\u{07}n\u{1B}[K")
        #expect(g.cursorVisible)
        #expect(TermColor.toRGB(g.style(0, 0).fg) == 0x010203)
        #expect(g.link(0, 0) == "https://example.com")
        #expect(g.link(0, 1) == nil)
        g.feed("\u{1B}[2J")
        #expect(g.rowText(0) == "        ")
    }
}
