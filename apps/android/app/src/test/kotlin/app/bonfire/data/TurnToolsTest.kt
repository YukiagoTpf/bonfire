package app.bonfire.data

import bonfire.v1.Item
import bonfire.v1.ItemKind
import bonfire.v1.ToolKind
import org.junit.Assert.assertEquals
import org.junit.Test

class TurnToolsTest {
    @Test
    fun updatesKeepTheFirstPositionAndPairAcrossGroups() {
        val call = Item(kind = ItemKind.ITEM_KIND_TOOL_USE, seq = 1, ts_ms = 1000,
            tool_use_id = "edit", tool_name = "Edit", tool_input = "{}")
        val text = Item(kind = ItemKind.ITEM_KIND_TEXT, seq = 2, text = "Editing")
        val update = Item(kind = ItemKind.ITEM_KIND_TOOL_USE, seq = 3, tool_use_id = "edit",
            tool_kind = ToolKind.TOOL_KIND_EDIT, tool_summary = "Update file",
            file_path = "a.txt", diff = "-old\n+new", lines_added = 1, lines_removed = 1)
        val result = Item(kind = ItemKind.ITEM_KIND_TOOL_RESULT, seq = 4, tool_use_id = "edit",
            diff = "+final", lines_added = 1)

        val tools = TurnTools(listOf(call, text, update, result))
        assertEquals(mapOf(1L to call.copy(tool_kind = ToolKind.TOOL_KIND_EDIT, tool_summary = "Update file",
            file_path = "a.txt", diff = "+final", lines_added = 1)), tools.calls)
        assertEquals(mapOf("edit" to result), tools.results)
    }
}
