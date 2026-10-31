package app.bonfire.ui

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.width
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.material3.VerticalDivider
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import app.bonfire.data.Hubs
import app.bonfire.net.KindleLink

/** How the window is used (docs/architecture.md §5.6): one pane, or the list beside the session. */
private enum class Panes { ONE, TWO, WIDE }

@Composable
fun AppRoot(
    hubs: Hubs, kindle: KindleLink?, posture: Posture, warp: String?,
    onKindleHandled: () -> Unit, onWarpHandled: () -> Unit,
) {
    val states by hubs.hubs.collectAsStateWithLifecycle()
    var adding by rememberSaveable { mutableStateOf(false) }
    var creating by rememberSaveable { mutableStateOf(false) }
    // The open session: "hubId|machine/env/session", and whether its
    // terminal is showing.
    var open by rememberSaveable { mutableStateOf<String?>(null) }
    var terminal by rememberSaveable { mutableStateOf(false) }
    LaunchedEffect(warp) {
        if (warp == null) return@LaunchedEffect
        open = warp
        terminal = false
        creating = false
        onWarpHandled()
    }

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
    val key = current?.getOrNull(1)
    val canStart = states.any { it.account.role == "owner" }

    BoxWithConstraints(Modifier.fillMaxSize()) {
        // Through LocalDensity, so a display size change (the activity
        // handles it without restarting) lays the panes out again.
        val width = with(LocalDensity.current) { constraints.maxWidth.toDp() }
        val panes = when {
            width < 600.dp -> Panes.ONE
            width < 1000.dp -> Panes.TWO
            else -> Panes.WIDE
        }
        val listWidth = maxOf(320.dp, width * 0.42f)
        // Folded shut: the outer screen starts again from the queue; opened
        // up, the inner screen keeps what the outer one showed.
        var last by rememberSaveable { mutableStateOf(panes) }
        LaunchedEffect(panes) {
            if (last != Panes.ONE && panes == Panes.ONE) {
                open = null
                terminal = false
            }
            last = panes
        }

        val home: @Composable (Modifier) -> Unit = { m ->
            Box(m) {
                HomeScreen(hubs, states, onOpen = openSession, onAddHub = { adding = true },
                    onNewSession = if (canStart) ({ creating = true }) else null,
                    selected = if (panes == Panes.ONE) null else open)
            }
        }

        // The open session, or its terminal once asked for.
        val detail: @Composable (onBack: (() -> Unit)?) -> Unit = { back ->
            when {
                hub == null || key == null -> Placeholder()
                terminal -> {
                    BackHandler { terminal = false }
                    // Half folded: the terminal above the hinge.
                    val split = if (posture.tabletop) with(LocalDensity.current) { posture.hingeTop.toDp() } else null
                    TerminalScreen(hubs, hub, key, onBack = { terminal = false }, split = split)
                }
                else -> {
                    BackHandler { open = null }
                    SessionScreen(hubs, hub, key, onBack = back, onTerminal = { terminal = true })
                }
            }
        }

        if (panes == Panes.ONE) {
            if (hub != null && key != null) detail { open = null } else home(Modifier.fillMaxSize())
        } else {
            // Unfolded: the sessions on the left, the open one on the right
            // (docs/architecture.md §5.6).
            Row(Modifier.fillMaxSize()) {
                home(Modifier.width(if (panes == Panes.WIDE) 400.dp else listWidth).fillMaxHeight())
                VerticalDivider()
                Box(Modifier.weight(1f).fillMaxHeight()) { detail(null) }
            }
        }
    }
    if (creating) NewSessionDialog(hubs, states, onDismiss = { creating = false }, onStarted = openSession)
}

@Composable
private fun Placeholder() {
    Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
        Text("选一个会话", color = MaterialTheme.colorScheme.onSurfaceVariant)
    }
}
