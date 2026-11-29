package app.bonfire.ui

import androidx.compose.animation.animateContentSize
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.material3.TextField
import androidx.compose.material3.TextFieldDefaults
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateListOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.onFocusChanged
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.unit.dp
import app.bonfire.data.BlobSource
import app.bonfire.data.HubState
import app.bonfire.data.Hubs
import app.bonfire.data.SendOutcome
import app.bonfire.data.SessionModel
import app.bonfire.data.SessionView
import app.bonfire.data.key
import app.bonfire.net.HubError
import app.bonfire.ui.theme.Space
import app.bonfire.ui.theme.palette
import app.bonfire.ui.theme.text
import bonfire.v1.Envelope
import bonfire.v1.HostStatus
import bonfire.v1.SessionState
import bonfire.v1.StartSession
import java.util.UUID
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.flow.combine
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.withTimeoutOrNull

/**
 * A session being started (docs/ui-research.md R10): its page shows at once,
 * with the first message, and what is typed meanwhile waits to go after it.
 */
class Starting(val hubId: String, val request: StartSession, val agent: String, val title: String) {
    val id: String = UUID.randomUUID().toString()
    val extra = mutableStateListOf<String>()
    /** In the box, not sent yet: goes on in the session's box, with the keyboard if it had it. */
    var typing by mutableStateOf("")
    var typingFocused by mutableStateOf(false)
    var error by mutableStateOf<String?>(null)

    /**
     * Starts the session; returns its key once its own page has something to show, loaded already, and has sent
     * what was typed meanwhile.
     */
    suspend fun run(hubs: Hubs, scope: CoroutineScope): String? {
        error = null
        val link = hubs.link(hubId) ?: run { error = "没连上 Firelink，连上后再试"; return null }
        val ref = try {
            link.call(Envelope(start_session = request), timeoutMs = 90_000).session_summary?.ref
                ?: run { error = "Firelink 没有回复新会话，看看电脑上的 herdr 再试"; return null }
        } catch (e: HubError) {
            error = e.message
            return null
        }
        val key = ref.key()
        // The tab is open, the agent still starting: its page would stay empty, under a placeholder title, until
        // the first message reaches the transcript. This page stays meanwhile, the session's loading behind it.
        val model = SessionModel(link, ref, scope).also { it.open() }
        withTimeoutOrNull(SETTLE_MS) {
            combine(hubs.hubs, model.view) { states, v -> shows(states.firstOrNull { it.account.hubId == hubId }, key, v) }
                .first { it }
        }
        // Only now: before the agent is up it refuses messages. What it will not take waits in the box.
        val kept = extra.toList().filter { t ->
            when (val r = model.send(t)) {
                SendOutcome.Sent -> false
                is SendOutcome.Failed -> !r.maybeSent
                is SendOutcome.Refused -> true
            }
        }
        val left = kept + listOf(typing.trim()).filter { it.isNotEmpty() }
        if (left.isNotEmpty()) hubs.editDraft(hubId, key, left.joinToString("\n"))
        SessionModel.hand(hubId, key, model, scope, focus = typingFocused)
        return key
    }

    private companion object {
        /** How long this page waits for the session to show something before its own page takes over anyway. */
        const val SETTLE_MS = 45_000L

        /** The session's page has something to show: the first message, a question first (a folder to trust), or the agent gone. */
        fun shows(h: HubState?, key: String, v: SessionView): Boolean {
            val s = h?.fleet?.session(key) ?: return false
            return v.turns.isNotEmpty() || v.error != null || s.state == SessionState.SESSION_STATE_NEEDS_YOU ||
                s.host_status == HostStatus.HOST_STATUS_NOT_RUNNING || h.fleet.pending.any { it.session.key() == key }
        }
    }
}

/**
 * The page of a session being started. Its first message's files come from
 * [blobs]: the hub has them already, so no session is needed to fetch them.
 */
@Composable
fun StartingScreen(starting: Starting, onBack: (() -> Unit)?, onRetry: () -> Unit, blobs: BlobSource? = null) {
    val p = palette
    CompositionLocalProvider(LocalBlobSource provides blobs) {
    Column(Modifier.fillMaxSize().background(p.page).imePadding()) {
        PageHeader(title = starting.title, onBack = onBack)
        LazyColumn(
            Modifier.weight(1f).fillMaxWidth(), reverseLayout = true,
            contentPadding = androidx.compose.foundation.layout.PaddingValues(Space.xl),
            // At the bottom, as on the session's page that takes over.
            verticalArrangement = Arrangement.spacedBy(Space.l, Alignment.Bottom),
        ) {
            itemsIndexed(starting.extra.reversed()) { revIdx, text ->
                val pos = starting.extra.lastIndex - revIdx
                Bubble(text, note = queuedLabel(pos, starting.extra.size), queued = true)
            }
            val first = starting.request
            if (first.prompt.isNotBlank() || first.attachments.isNotEmpty()) item { Bubble(first.prompt, attachments = first.attachments) }
        }
        Column(
            Modifier.fillMaxWidth().navigationBarsPadding().padding(horizontal = Space.xl, vertical = Space.m).animateContentSize(),
            verticalArrangement = Arrangement.spacedBy(Space.m),
        ) {
            val error = starting.error
            if (error != null) {
                // Back leaves; the line only says what did not happen and offers to try again (docs/ui-guidelines.md 5.4).
                NoticeLine("会话没启动：$error", NoticeKind.ERROR, onRetry = onRetry, retryLabel = "再启动一次")
            } else {
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Space.s)) {
                    CircularProgressIndicator(Modifier.size(14.dp), strokeWidth = 2.dp, color = p.textTertiary)
                    Text("正在启动 ${starting.agent}…", style = MaterialTheme.typography.bodyMedium, color = p.textSecondary)
                }
            }
            Row(verticalAlignment = Alignment.Bottom, horizontalArrangement = Arrangement.spacedBy(Space.s)) {
                TextField(
                    starting.typing, { starting.typing = it }, Modifier.weight(1f).onFocusChanged { starting.typingFocused = it.isFocused },
                    placeholder = { Text("先写着，启动好了接着发") }, maxLines = 6,
                    shape = RoundedCornerShape(24.dp),
                    colors = TextFieldDefaults.colors(
                        focusedContainerColor = p.card, unfocusedContainerColor = p.card,
                        focusedIndicatorColor = Color.Transparent, unfocusedIndicatorColor = Color.Transparent,
                    ),
                )
                SendKey("发送消息", enabled = error == null && starting.typing.isNotBlank(), onClick = {
                    val t = starting.typing.trim()
                    if (t.isNotEmpty()) starting.extra.add(t)
                    starting.typing = ""
                })
            }
        }
    }
    }
}
