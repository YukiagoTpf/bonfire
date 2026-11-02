package app.bonfire.ui

import androidx.compose.animation.animateContentSize
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.rounded.ArrowUpward
import androidx.compose.material.icons.rounded.Warning
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.FilledIconButton
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButtonDefaults
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TextField
import androidx.compose.material3.TextFieldDefaults
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateListOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.unit.dp
import app.bonfire.data.Hubs
import app.bonfire.data.key
import app.bonfire.net.HubError
import app.bonfire.ui.theme.Space
import app.bonfire.ui.theme.StatePalette
import app.bonfire.ui.theme.palette
import app.bonfire.ui.theme.text
import bonfire.v1.Envelope
import bonfire.v1.SendMessage
import bonfire.v1.StartSession
import java.util.UUID
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.launch

/**
 * A session being started (docs/ui-research.md R10): its page shows at once,
 * with the first message, and what is typed meanwhile waits to go after it.
 */
class Starting(val hubId: String, val request: StartSession, val agent: String, val title: String) {
    val id: String = UUID.randomUUID().toString()
    val extra = mutableStateListOf<String>()
    var error by mutableStateOf<String?>(null)

    /** Starts the session; on success returns its key, and sends what was typed meanwhile. */
    suspend fun run(hubs: Hubs, scope: CoroutineScope): String? {
        val link = hubs.link(hubId) ?: run { error = "没有连上 hub"; return null }
        return try {
            val ref = link.call(Envelope(start_session = request), timeoutMs = 90_000).session_summary?.ref
                ?: run { error = "没启动起来"; return null }
            val queued = extra.toList()
            scope.launch {
                for (t in queued) {
                    runCatching { link.call(Envelope(send_message = SendMessage(session = ref, text = t, client_msg_id = UUID.randomUUID().toString()))) }
                }
            }
            ref.key()
        } catch (e: HubError) {
            error = e.message
            null
        }
    }
}

/** The page of a session being started. */
@Composable
fun StartingScreen(starting: Starting, onBack: (() -> Unit)?, onClose: () -> Unit) {
    val p = palette
    var text by remember { mutableStateOf("") }
    Column(Modifier.fillMaxSize().background(p.page).imePadding()) {
        PageHeader(title = starting.title, onBack = onBack)
        LazyColumn(
            Modifier.weight(1f).fillMaxWidth(), reverseLayout = true,
            contentPadding = androidx.compose.foundation.layout.PaddingValues(Space.xl),
            verticalArrangement = Arrangement.spacedBy(Space.l),
        ) {
            items(starting.extra.reversed()) { Bubble(it, note = "排队中") }
            if (starting.request.prompt.isNotBlank()) item { Bubble(starting.request.prompt) }
        }
        Column(
            Modifier.fillMaxWidth().navigationBarsPadding().padding(horizontal = Space.xl, vertical = Space.m).animateContentSize(),
            verticalArrangement = Arrangement.spacedBy(Space.m),
        ) {
            val error = starting.error
            if (error != null) {
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Space.s)) {
                    Icon(Icons.Rounded.Warning, null, tint = StatePalette.needsYou.text(), modifier = Modifier.size(18.dp))
                    Text(error, style = MaterialTheme.typography.bodyMedium, color = StatePalette.needsYou.text(), modifier = Modifier.weight(1f))
                    TextButton(onClose) { Text("关闭") }
                }
            } else {
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Space.s)) {
                    CircularProgressIndicator(Modifier.size(14.dp), strokeWidth = 2.dp, color = p.textTertiary)
                    Text("正在启动 ${starting.agent}…", style = MaterialTheme.typography.bodyMedium, color = p.textSecondary)
                }
            }
            Row(verticalAlignment = Alignment.Bottom, horizontalArrangement = Arrangement.spacedBy(Space.s)) {
                TextField(
                    text, { text = it }, Modifier.weight(1f), placeholder = { Text("先写着，启动好了接着发") }, maxLines = 6,
                    shape = RoundedCornerShape(24.dp),
                    colors = TextFieldDefaults.colors(
                        focusedContainerColor = p.card, unfocusedContainerColor = p.card,
                        focusedIndicatorColor = Color.Transparent, unfocusedIndicatorColor = Color.Transparent,
                    ),
                )
                FilledIconButton(
                    onClick = {
                        val t = text.trim()
                        if (t.isNotEmpty()) starting.extra.add(t)
                        text = ""
                    },
                    enabled = error == null && text.isNotBlank(), shape = CircleShape,
                    colors = IconButtonDefaults.filledIconButtonColors(containerColor = p.ink),
                ) { Icon(Icons.Rounded.ArrowUpward, "发送") }
                Spacer(Modifier.size(0.dp))
            }
        }
    }
}
