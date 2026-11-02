package app.bonfire.ui

import org.intellij.markdown.MarkdownElementTypes
import org.intellij.markdown.ast.ASTNode
import org.intellij.markdown.flavours.gfm.GFMFlavourDescriptor
import org.intellij.markdown.parser.MarkdownParser
import org.junit.Assert.assertEquals
import org.junit.Test

class MarkdownTest {
    /** The bold parts after the renderer's parser has read the text, without the `**`. */
    private fun bold(text: String): List<String> {
        val s = CjkEmphasis.fix(text)
        val out = mutableListOf<String>()
        fun walk(n: ASTNode) {
            if (n.type == MarkdownElementTypes.STRONG) out += s.substring(n.startOffset + 2, n.endOffset - 2)
            n.children.forEach(::walk)
        }
        walk(MarkdownParser(GFMFlavourDescriptor()).buildMarkdownTreeFromString(s))
        return out
    }

    @Test
    fun boldNextToFullWidthPunctuation() {
        // As agents write it.
        assertEquals(listOf("图标："), bold("**图标：**6 个方向"))
        assertEquals(listOf("注意：", "还有："), bold("**注意：**这里 **还有：**那里"))
        assertEquals(listOf("「重点」"), bold("这是**「重点」**吗"))
        assertEquals(listOf("“好”"), bold("他说**“好”**然后"))
        assertEquals(listOf("F1（粗体）"), bold("**F1（粗体）**没渲染"))
        assertEquals(listOf("注："), bold("- (**注：**见下)"))
        assertEquals(listOf("图标："), bold("> 1. **图标：**6 个"))
        // Over a line break in a paragraph, not from one list item to the next.
        assertEquals(listOf("图表：见 chart.png\n这是「测试」"), bold("**图表：见 chart.png\n这是「测试」**结束"))
        assertEquals(listOf("b：", "c："), bold("- a **b：**x\n- **c：**y"))
    }

    @Test
    fun otherTextUntouched() {
        assertEquals("**中文**中文", CjkEmphasis.fix("**中文**中文"))
        assertEquals("* 5 * 3 * 2", CjkEmphasis.fix("* 5 * 3 * 2"))
        assertEquals("**bold:**text", CjkEmphasis.fix("**bold:**text"))
        assertEquals("`**x：**y` 和", CjkEmphasis.fix("`**x：**y` 和"))
        assertEquals("```\n**x：**y\n```", CjkEmphasis.fix("```\n**x：**y\n```"))
        // The hair space goes outside the bold only.
        assertEquals("**图标：** 6", CjkEmphasis.fix("**图标：**6"))
    }

    @Test
    fun previewIsPlain() {
        val md = "## 结果\n\n**图标：**6 个方向，见 [文档](https://example.com/a)。\n\n```go\nx := 1\n```\n- 跑了 `go test`\n---\n"
        assertEquals("结果 图标：6 个方向，见 文档。 跑了 go test", preview(md))
    }

    @Test
    fun tableColumnsFit() {
        // Room enough: as wide as the text.
        assertEquals(listOf(30, 100), fitColumns(intArrayOf(30, 100), 300, 80, 240).toList())
        // Too wide: the narrow column keeps its width, the wide ones share the rest.
        assertEquals(listOf(30, 150, 150), fitColumns(intArrayOf(30, 400, 600), 330, 80, 240).toList())
        // Would go below the floor: scrolls instead, columns up to the cap.
        assertEquals(listOf(240, 50, 240), fitColumns(intArrayOf(300, 50, 900), 200, 80, 240).toList())
    }
}
