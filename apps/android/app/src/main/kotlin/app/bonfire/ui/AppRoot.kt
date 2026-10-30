package app.bonfire.ui

import androidx.activity.compose.BackHandler
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import app.bonfire.data.Hubs
import app.bonfire.net.KindleLink

@Composable
fun AppRoot(hubs: Hubs, kindle: KindleLink?, onKindleHandled: () -> Unit) {
    val states by hubs.hubs.collectAsStateWithLifecycle()
    var adding by rememberSaveable { mutableStateOf(false) }
    var creating by rememberSaveable { mutableStateOf(false) }
    // The open session: "hubId|machine/env/session", and whether its
    // terminal is showing.
    var open by rememberSaveable { mutableStateOf<String?>(null) }
    var terminal by rememberSaveable { mutableStateOf(false) }

    if (states.isEmpty() || adding || kindle != null) {
        PairScreen(
            hubs, kindle,
            onDone = { adding = false; onKindleHandled() },
            onCancel = if (states.isEmpty()) null else ({ adding = false; onKindleHandled() }),
        )
        return
    }
    val openSession: OpenSession = { hubId, key -> open = "$hubId|$key"; creating = false; terminal = false }
    val current = open?.split("|", limit = 2)
    val hub = current?.let { c -> states.firstOrNull { it.account.hubId == c[0] } }
    if (current != null && hub != null) {
        if (terminal) {
            BackHandler { terminal = false }
            TerminalScreen(hubs, hub, current[1], onBack = { terminal = false })
            return
        }
        BackHandler { open = null }
        SessionScreen(hubs, hub, current[1], onBack = { open = null }, onTerminal = { terminal = true })
        return
    }
    val canStart = states.any { it.account.role == "owner" }
    HomeScreen(hubs, states, onOpen = openSession, onAddHub = { adding = true }, onNewSession = if (canStart) ({ creating = true }) else null)
    if (creating) NewSessionDialog(hubs, states, onDismiss = { creating = false }, onStarted = openSession)
}
