package app.bonfire.data

import bonfire.v1.Item
import bonfire.v1.ItemKind
import bonfire.v1.ToolKind

/** Calls and results in a turn, including updates in other work groups. */
internal class TurnTools(items: Iterable<Item>) {
    val calls: Map<Long, Item>
    val results: Map<String, Item>

    init {
        val first = mutableMapOf<String, Long>()
        val calls = mutableMapOf<Long, Item>()
        val results = mutableMapOf<String, Item>()
        for (item in items) {
            val id = item.tool_use_id
            when (item.kind) {
                ItemKind.ITEM_KIND_TOOL_USE -> {
                    val seq = first[id]
                    if (seq != null) {
                        calls[seq] = merge(calls.getValue(seq), item)
                    } else {
                        calls[item.seq] = item
                        if (id.isNotEmpty()) first[id] = item.seq
                    }
                }
                ItemKind.ITEM_KIND_TOOL_RESULT -> if (id.isNotEmpty()) results[id] = item
                else -> Unit
            }
        }
        for ((id, result) in results) {
            val seq = first[id] ?: continue
            calls[seq] = merge(calls.getValue(seq), result)
        }
        this.calls = calls
        this.results = results.filterKeys { it in first }
    }

    private fun merge(call: Item, update: Item): Item {
        val use = update.kind == ItemKind.ITEM_KIND_TOOL_USE
        val hasDiff = update.diff.isNotEmpty() || update.lines_added != 0 || update.lines_removed != 0
        return call.copy(
            tool_name = if (use) update.tool_name.ifEmpty { call.tool_name } else call.tool_name,
            tool_input = if (use) update.tool_input.ifEmpty { call.tool_input } else call.tool_input,
            tool_kind = if (use && update.tool_kind != ToolKind.TOOL_KIND_UNSPECIFIED) update.tool_kind else call.tool_kind,
            tool_summary = if (use) update.tool_summary.ifEmpty { call.tool_summary } else call.tool_summary,
            file_path = update.file_path.ifEmpty { call.file_path },
            diff = if (hasDiff) update.diff else call.diff,
            lines_added = if (hasDiff) update.lines_added else call.lines_added,
            lines_removed = if (hasDiff) update.lines_removed else call.lines_removed,
        )
    }
}
