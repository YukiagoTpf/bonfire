import Foundation
import SwiftUI
import Testing
@testable import Bonfire

struct MarkdownTests {
    /// The bold parts of a line after the system's parser has read it.
    private func bold(_ s: String) -> [String] {
        let opts = AttributedString.MarkdownParsingOptions(interpretedSyntax: .inlineOnlyPreservingWhitespace)
        guard let a = try? AttributedString(markdown: CJKEmphasis.fix(s), options: opts) else { return [] }
        return a.runs.filter { $0.inlinePresentationIntent?.contains(.stronglyEmphasized) == true }
            .map { String(a[$0.range].characters) }
    }

    @Test func boldNextToFullWidthPunctuation() {
        // As agents write it.
        #expect(bold("**图标：**6 个方向") == ["图标："])
        #expect(bold("**注意：**这里 **还有：**那里") == ["注意：", "还有："])
        #expect(bold("这是**「重点」**吗") == ["「重点」"])
        #expect(bold("他说**“好”**然后") == ["“好”"])
        #expect(bold("**F1（粗体）**没渲染") == ["F1（粗体）"])
        #expect(bold("(**注：**见下)") == ["注："])
        // Over a line break in a paragraph.
        #expect(bold("**图表：见 chart.png\n这是「测试」**结束") == ["图表：见 chart.png\n这是「测试」"])
    }

    @Test func otherTextUntouched() {
        #expect(CJKEmphasis.fix("**中文**中文") == "**中文**中文")
        #expect(CJKEmphasis.fix("5 * 3 * 2") == "5 * 3 * 2")
        #expect(CJKEmphasis.fix("**bold:**text") == "**bold:**text")
        #expect(CJKEmphasis.fix("`**x：**y` 和") == "`**x：**y` 和")
        // The hair space goes outside the bold only.
        #expect(CJKEmphasis.fix("**图标：**6") == "**图标：**\u{200A}6")
    }

    @Test func codeAndTables() {
        let md = "```go\nfunc main() {}\n```\n\n| 文件 | 改动 |\n| --- | ---: |\n| `a|b.go` | +3 −2 |\n\n| not | a table |"
        #expect(MarkdownBlock.parse(md) == [
            .code("func main() {}", language: "go"),
            .table([["文件", "改动"], ["`a|b.go`", "+3 −2"]]),
            .code("| not | a table |", language: ""),
        ])
    }

    @Test func tableColumnsFit() {
        // Room enough: as wide as the text.
        #expect(TableLayout.fit([30, 100], into: 300) == [30, 100])
        // Too wide: the narrow column keeps its width, the wide ones share the rest.
        #expect(TableLayout.fit([30, 400, 600], into: 330) == [30, 150, 150])
        // Never below the floor: such a table scrolls instead.
        #expect(TableLayout.fit([300, 300, 300, 300], into: 200) == [80, 80, 80, 80])
    }

    /// F8: a two-column table with long cells, on a phone, wraps inside the
    /// width rather than piling its rows on each other.
    @MainActor @Test func longTableWrapsOnAPhone() throws {
        let md = """
        | # | 问题 |
        | --- | --- |
        | F8 | iOS 回答里的表格，长的格子文字叠在一起，压到下一行上，看不清楚写的是什么 |
        | F9 | iPhone 经常断连：从外面点进 App 显示断连中，打字时提示连不上 hub，打的字也丢了 |
        """
        let r = ImageRenderer(content: Markdown(text: md).frame(width: 360))
        r.scale = 2
        let img = try #require(r.uiImage)
        #expect(img.size.width == 360)
        // Each long row wraps to several lines.
        #expect(img.size.height > 150)
    }
}
