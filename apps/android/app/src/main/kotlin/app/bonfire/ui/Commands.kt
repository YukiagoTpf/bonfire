package app.bonfire.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.rounded.InsertDriveFile
import androidx.compose.material.icons.rounded.AutoAwesome
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.produceState
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import app.bonfire.data.SessionModel
import app.bonfire.ui.theme.Mono
import app.bonfire.ui.theme.Radius
import app.bonfire.ui.theme.Space
import app.bonfire.ui.theme.palette
import bonfire.v1.CommandOption
import kotlinx.coroutines.delay

/** A row of the palettes: 48 dp, to hit (docs/ui-guidelines.md 2.1). */
private val RowHeight = 48.dp

/**
 * The agent's slash commands, for a message that starts with "/": those
 * whose name has what follows the slash, starts first; a tap sends one
 * (docs/features.md §3.7). [commands] is null until they come.
 */
@Composable
fun CommandPalette(commands: List<CommandOption>?, query: String, modifier: Modifier = Modifier, onPick: (String) -> Unit) {
    val p = palette
    val q = query.lowercase()
    val list = commands.orEmpty().filter { q.isEmpty() || q in it.name.lowercase() }
        .sortedBy { !it.name.lowercase().startsWith(q) }
    val box = modifier.clip(RoundedCornerShape(Radius.bubble)).background(p.card)
    when {
        commands == null -> Box(box.height(RowHeight), contentAlignment = Alignment.Center) {
            CircularProgressIndicator(Modifier.size(18.dp), strokeWidth = 2.dp, color = p.textTertiary)
        }
        list.isNotEmpty() -> LazyColumn(box.heightIn(max = RowHeight * 6)) {
            items(list, key = { it.name }) { c ->
                Row(
                    Modifier.fillMaxWidth().heightIn(min = RowHeight).clickable { onPick(c.name) }.padding(horizontal = Space.l),
                    verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Space.m),
                ) {
                    Text("/" + c.name, style = Mono, color = p.text, maxLines = 1)
                    Text(
                        c.description, style = MaterialTheme.typography.bodyMedium, color = p.textSecondary,
                        maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f),
                    )
                    if (c.kind == "skill") Icon(Icons.Rounded.AutoAwesome, null, tint = p.textTertiary, modifier = Modifier.size(14.dp))
                }
            }
        }
    }
}

/** Files of the session's directory for an "@" being typed; a tap puts the path in the message (docs/ui-polish.md U7). */
@Composable
fun FilePalette(model: SessionModel, query: String, modifier: Modifier = Modifier, onPick: (String) -> Unit) {
    val p = palette
    val paths by produceState<List<String>?>(null, query) {
        delay(200) // once typing pauses
        value = model.listFiles(query)
    }
    val list = paths
    val box = modifier.clip(RoundedCornerShape(Radius.bubble)).background(p.card)
    when {
        list == null -> Box(box.height(RowHeight), contentAlignment = Alignment.Center) {
            CircularProgressIndicator(Modifier.size(18.dp), strokeWidth = 2.dp, color = p.textTertiary)
        }
        list.isNotEmpty() -> LazyColumn(box.heightIn(max = RowHeight * 6)) {
            items(list, key = { it }) { path ->
                Row(
                    Modifier.fillMaxWidth().heightIn(min = RowHeight).clickable { onPick(path) }.padding(horizontal = Space.l),
                    verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Space.s),
                ) {
                    Icon(Icons.AutoMirrored.Rounded.InsertDriveFile, null, tint = p.textTertiary, modifier = Modifier.size(14.dp))
                    Text(path.substringAfterLast('/'), style = Mono, color = p.text, maxLines = 1)
                    Text(
                        path.substringBeforeLast('/', ""), style = MaterialTheme.typography.labelSmall, color = p.textSecondary,
                        maxLines = 1, overflow = TextOverflow.StartEllipsis, modifier = Modifier.weight(1f),
                    )
                }
            }
        }
    }
}
